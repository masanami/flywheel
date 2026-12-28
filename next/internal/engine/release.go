package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// target は、いま出荷候補にするなら何が入るか。
type target struct {
	head  string
	items []domain.CandidateItem
	refs  []domain.Ref
	check domain.CandidateCheck
}

// key は候補の組の値。どれかが変われば別の候補で、前の合格は使えない。
func (x target) key() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%q %t\n", x.head, domain.RefsKey(x.refs), x.check.Command, x.check.Network)
	for _, i := range x.items {
		fmt.Fprintf(h, "%s %s\n", i.Revision, i.Suite)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// intact は、候補に残した内容が識別の値と一致するか。検査の設定を残していなかった頃の記録は一致しない。
func intact(c domain.Candidate) bool {
	return target{head: c.Base, items: c.Issues, refs: c.Refs, check: c.Check}.key() == c.Key
}

func (e *Engine) target(ctx context.Context, pin bool) (*target, error) {
	x := &target{}
	var s domain.Settings
	err := e.Store.Read(func(t *store.Tx) (err error) {
		if s, err = t.Settings(); err != nil {
			return err
		}
		issues, err := store.List[domain.Issue](t)
		if err != nil {
			return err
		}
		slices.SortStableFunc(issues, func(a, b domain.Issue) int { return int(a.EndedAt - b.EndedAt) })
		for _, i := range issues {
			if i.Status != domain.Done || i.Merged {
				continue
			}
			run, err := store.Get[domain.Run](t, i.RunID)
			if err != nil {
				return err
			}
			x.items = append(x.items, domain.CandidateItem{ID: i.ID, Title: i.Title, Revision: i.Revision, Suite: run.Suite.Hash})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	x.check = domain.CandidateCheck{Command: s.FullCheck, Network: s.CheckNetwork}
	if x.head, err = e.head(ctx, s); err != nil {
		return nil, err
	}
	if pin {
		x.refs, err = e.pinRefs(ctx, s)
	} else {
		x.refs, err = e.refVersions(ctx, s)
	}
	return x, err
}

// Candidate は、完了した課題の成果を合わせて出荷候補を固定し、フル検査を始める。
// 同じ組をすでに検査していれば、その候補を返す。
func (e *Engine) Candidate(ctx context.Context, retry bool) (work.Result, error) {
	x, err := e.target(ctx, true)
	if err != nil {
		return work.Result{}, err
	}
	if len(x.items) == 0 {
		return work.Result{}, &work.Error{Status: 409, Msg: "まだ反映していない完了済みの課題がありません"}
	}
	key := x.key()
	same := func(t *store.Tx) (*domain.Candidate, error) {
		all, err := store.List[domain.Candidate](t)
		if err != nil {
			return nil, err
		}
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].Key == key && (all[i].Status != "failed" || !retry) {
				return &all[i], nil
			}
		}
		return nil, nil
	}
	var have *domain.Candidate
	if err := e.Store.Read(func(t *store.Tx) (err error) { have, err = same(t); return }); err != nil {
		return work.Result{}, err
	}
	if have != nil {
		return work.Result{OK: true, ID: have.ID, Already: true}, nil
	}
	var revisions []string
	for _, i := range x.items {
		revisions = append(revisions, i.Revision)
	}
	revision, conflict, err := e.Git.Merge(ctx, mirror, x.head, revisions, "出荷候補")
	if err != nil {
		return work.Result{}, err
	}
	if conflict != nil {
		title := conflict.Commit
		for _, i := range x.items {
			if i.Revision == conflict.Commit {
				title = i.Title
			}
		}
		return work.Result{}, &work.Error{Status: 409, Msg: fmt.Sprintf("「%s」の成果を、ほかの成果や今の枝と合わせられません。競合したファイル: %s。先行課題に指定して依頼し直すと解消できます", title, strings.Join(conflict.Files, "、"))}
	}
	c := domain.Candidate{Key: key, Base: x.head, Revision: revision, Issues: x.items, Refs: x.refs, Check: x.check, Status: "checking"}
	err = e.Store.Write(func(t *store.Tx) error {
		if have, err := same(t); err != nil || have != nil {
			if have != nil {
				c = *have
			}
			return err
		}
		c.CreatedAt = t.Now()
		if err := store.Insert(t, &c); err != nil {
			return err
		}
		run := &domain.Run{Kind: domain.KindRelease, CandidateID: c.ID, Status: domain.Running, Stage: "full", Base: x.head, Revision: revision, Refs: x.refs, StartedAt: t.Now()}
		if err := store.Insert(t, run); err != nil {
			return err
		}
		c.RunID = run.ID
		if err := store.Update(t, &c); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "candidate.created", Actor: "user", RunID: run.ID, Text: fmt.Sprintf("出荷候補 %s（課題 %d 件）", short(revision), len(c.Issues))})
	})
	if errors.Is(err, store.ErrExists) {
		return work.Result{}, &work.Error{Status: 409, Msg: "同じ候補の検査が始まったところです"}
	}
	if err != nil {
		return work.Result{}, err
	}
	return work.Result{OK: true, ID: c.ID}, e.Git.Pin(ctx, mirror, revision, "candidate/"+c.ID)
}

// release は、固定した候補に、含まれる課題の受入テストと設定した検査をまとめて掛ける。
func (e *Engine) release(ctx context.Context, v *view) error {
	if held, err := e.hold(v); held || err != nil {
		return err
	}
	var c *domain.Candidate
	suites := map[string]domain.Suite{}
	err := e.Store.Read(func(t *store.Tx) (err error) {
		if c, err = store.Get[domain.Candidate](t, v.run.CandidateID); err != nil {
			return err
		}
		for _, item := range c.Issues {
			i, err := store.Get[domain.Issue](t, item.ID)
			if err != nil {
				return err
			}
			run, err := store.Get[domain.Run](t, i.RunID)
			if err != nil {
				return err
			}
			suites[item.ID] = *run.Suite
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 結果が出ていても、何を検査したか確かめられなければ合格にしない。
	if !intact(*c) {
		return e.stuck(v, domain.RoleFull, "この候補は、どの設定で検査するものか確かめられません", "検査の設定の記録が識別の値と一致しません。候補を作り直してください。", nil)
	}
	if ev := domain.Find(v.evidence, v.run, domain.EvidenceFull); ev != nil {
		return e.settleCandidate(v, *ev)
	}
	_, err = e.ensure(ctx, v, e.fullJob(v, *c, suites))
	return err
}

// fullJob は、候補に固定した内容での検査。
func (e *Engine) fullJob(v *view, c domain.Candidate, suites map[string]domain.Suite) job {
	full := c.Check.Command
	return job{role: domain.RoleFull, round: count(v.evidence, domain.EvidenceFull), revision: c.Revision, slot: "heavy",
		prepare: func(ctx context.Context, a *domain.Attempt) error {
			for n, i := range c.Issues {
				if err := e.checkout(ctx, v.run.ID, a.ID, n, c.Revision, i.Suite); err != nil {
					return err
				}
			}
			if full == "" {
				return nil
			}
			return e.checkout(ctx, v.run.ID, a.ID, len(c.Issues), c.Revision, "")
		},
		commands: func(now domain.Settings, a *domain.Attempt) (attempt.Spec, error) {
			if c.Check.Network && !now.CheckNetwork {
				return attempt.Spec{}, refusal("この候補は外部への通信を許した検査として作られましたが、いまの設定では許されていません。候補を作り直してください。")
			}
			s := attempt.Spec{Env: e.checkEnv(v.run.ID), TimeoutS: 60 * 60}
			for n, i := range c.Issues {
				s.Commands = append(s.Commands, e.checkCommand(c.Check.Network, v.run.ID, a.ID, n, i.Suite, suites[i.ID].Command, c.Refs, "受入テスト: "+i.Title))
			}
			if full != "" {
				s.Commands = append(s.Commands, e.checkCommand(c.Check.Network, v.run.ID, a.ID, len(c.Issues), "", []string{"/bin/sh", "-c", full}, c.Refs, "設定した検査: "+full))
			}
			return s, nil
		}}
}

func (e *Engine) settleCandidate(v *view, ev domain.Evidence) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		c, err := store.Get[domain.Candidate](t, v.run.CandidateID)
		if err != nil {
			return false, err
		}
		c.Status, v.run.Status = "passed", domain.Done
		if ev.Verdict != domain.Pass {
			c.Status, v.run.Status = "failed", domain.Failed
		}
		c.EndedAt, v.run.EndedAt, v.run.Summary, v.run.Stage, v.run.Wait = t.Now(), t.Now(), ev.Summary, domain.Done, ""
		if err := store.Update(t, c); err != nil {
			return false, err
		}
		return true, t.Emit(domain.Event{Kind: "candidate." + c.Status, RunID: v.run.ID, Text: "出荷候補 " + short(c.Revision) + ": " + firstLine(ev.Summary)})
	})
}

// refresh は、元のリポジトリの動きを見て、反映済みの課題と古くなった候補を見分ける。
func (e *Engine) refresh(ctx context.Context) error {
	var issues []domain.Issue
	var candidates []domain.Candidate
	err := e.Store.Read(func(t *store.Tx) (err error) {
		if issues, err = store.List[domain.Issue](t); err != nil {
			return err
		}
		candidates, err = store.List[domain.Candidate](t)
		return err
	})
	if err != nil {
		return err
	}
	issues = slices.DeleteFunc(issues, func(i domain.Issue) bool { return i.Status != domain.Done || i.Merged })
	if len(issues) == 0 && len(candidates) == 0 {
		return nil
	}
	x, err := e.target(ctx, false)
	if err != nil {
		return err
	}
	for _, i := range issues {
		in, err := e.Git.Contains(ctx, mirror, x.head, i.Revision)
		if err != nil {
			return err
		}
		if !in {
			continue
		}
		if err := e.Store.Write(func(t *store.Tx) error {
			i.Merged = true
			if err := store.Update(t, &i); err != nil {
				return err
			}
			return t.Emit(domain.Event{Kind: "issue.merged", RequestID: i.RequestID, IssueID: i.ID, Text: i.Title})
		}); err != nil {
			return err
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	c := candidates[len(candidates)-1]
	published, err := e.Git.Contains(ctx, mirror, x.head, c.Revision)
	if err != nil {
		return err
	}
	stale := ""
	switch {
	case published || x.key() == c.Key:
	case x.head != c.Base:
		stale = "元の枝が進みました"
	case domain.RefsKey(x.refs) != domain.RefsKey(c.Refs):
		stale = "参照の版が変わりました"
	case len(x.items) != len(c.Issues):
		stale = "完了した課題が増えました"
	case !intact(c):
		stale = "どの設定で検査したか確かめられません"
	default:
		stale = "検査の内容が変わりました"
	}
	if stale == c.Stale && published == c.Published {
		return nil
	}
	return e.Store.Write(func(t *store.Tx) error {
		now, err := store.Get[domain.Candidate](t, c.ID)
		if err != nil {
			return err
		}
		now.Stale, now.Published = stale, published
		return store.Update(t, now)
	})
}
