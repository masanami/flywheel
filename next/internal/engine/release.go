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
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// target は、いま出荷候補にするなら何が入るか。
type target struct {
	head  string
	items []domain.CandidateItem
	refs  []domain.Ref
	check domain.CandidateCheck

	version int // 固定する Latest の版。0 なら、成果を集めて作る
}

// key は候補の組の値。どれかが変われば別の候補で、前の合格は使えない。
func (x target) key() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%q %t\n", x.head, domain.RefsKey(x.refs), x.check.Command, x.check.Network)
	for _, i := range x.items {
		fmt.Fprintf(h, "%s %s\n", i.Revision, i.Suite)
	}
	if x.version > 0 {
		fmt.Fprintf(h, "version %d\n", x.version)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// intact は、候補に残した内容が識別の値と一致するか。検査の設定を残していなかった頃の記録は一致しない。
func intact(c domain.Candidate) bool {
	return target{head: c.Base, items: c.Issues, refs: c.Refs, check: c.Check, version: c.Version}.key() == c.Key
}

func (e *Engine) target(ctx context.Context, pin bool) (*target, error) {
	x := &target{}
	var s domain.Settings
	if err := e.Store.Read(func(t *store.Tx) (err error) { s, err = t.Settings(); return }); err != nil {
		return nil, err
	}
	var err error
	if x.head, err = e.head(ctx, s); err != nil {
		return nil, err
	}
	// 反映済みかを先に確かめる。履歴を変えて公開された成果を、もう一度合わせない。
	if err := e.stands(ctx, x.head); err != nil {
		return nil, err
	}
	err = e.Store.Read(func(t *store.Tx) (err error) {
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
			item := domain.CandidateItem{ID: i.ID, Title: i.Title, Revision: i.Revision, RunID: run.ID}
			if run.Suite != nil {
				item.Suite = run.Suite.Hash
			}
			x.items = append(x.items, item)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	x.check = domain.CandidateCheck{Command: s.FullCheck, Network: s.CheckNetwork}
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
	var flow string
	if err := e.Store.Read(func(t *store.Tx) error { s, err := t.Settings(); flow = s.Integration; return err }); err != nil {
		return work.Result{}, err
	}
	if flow == domain.FlowLatest {
		return e.choose(ctx, true, retry)
	}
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
	var ids []string
	for _, i := range x.items {
		ids = append(ids, i.ID)
	}
	revision, err := e.combine(ctx, x.head, ids, "出荷候補")
	var held unsure
	var clash clashed
	switch {
	case errors.As(err, &held):
		return work.Result{}, &work.Error{Status: 409, Msg: held.Error()}
	case errors.As(err, &clash):
		return work.Result{}, &work.Error{Status: 409, Msg: fmt.Sprintf("「%s」の成果を、ほかの成果や今の枝と合わせられません。競合したファイル: %s。先行課題に指定して依頼し直すと解消できます", clash.issue.Title, strings.Join(clash.files, "、"))}
	case err != nil:
		return work.Result{}, err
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
			id := item.RunID
			if id == "" { // 実行を残していなかった頃の候補
				i, err := store.Get[domain.Issue](t, item.ID)
				if err != nil {
					return err
				}
				id = i.RunID
			}
			run, err := store.Get[domain.Run](t, id)
			if err != nil {
				return err
			}
			if run.Suite != nil {
				suites[item.ID] = *run.Suite
			}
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
	full := domain.Find(v.evidence, v.run, domain.EvidenceFull)
	if full == nil {
		_, err = e.ensure(ctx, v, e.fullJob(v, *c, suites))
		return err
	}
	failed, replaceable := failedSuites(*c, *full)
	if c.Version == 0 || full.Verdict != domain.Pass && !replaceable {
		return e.settleCandidate(v, *full)
	}
	left, done, err := e.inspect(ctx, v, *c, failed)
	if err != nil || !done {
		return err
	}
	if left != nil && (left.Verdict != domain.Pass || full.Verdict != domain.Pass) {
		return e.settleCandidate(v, *left)
	}
	return e.settleCandidate(v, *full)
}

// failedSuites は、この版で固定した受入テストに落ちた課題。製品の回帰テストは通り、落ちた課題のどれにも後から入った課題があるときだけ、
// 要求が置き換わったのかを確かめる余地がある。
func failedSuites(c domain.Candidate, full domain.Evidence) (ids []string, replaceable bool) {
	if full.Verdict != domain.Fail {
		return nil, false
	}
	n := 0
	for _, i := range c.Issues {
		if i.Suite == "" {
			continue
		}
		if n >= len(full.Exits) {
			return nil, false
		}
		if full.Exits[n] != 0 {
			if ids = append(ids, i.ID); !slices.ContainsFunc(c.Issues, func(x domain.CandidateItem) bool { return x.Version > i.Version }) {
				return ids, false
			}
		}
		n++
	}
	for _, code := range full.Exits[n:] {
		if code != 0 {
			return ids, false
		}
	}
	return ids, len(ids) > 0
}

// fullJob は、候補に固定した内容での検査。
func (e *Engine) fullJob(v *view, c domain.Candidate, suites map[string]domain.Suite) job {
	full := c.Check.Command
	return job{role: domain.RoleFull, round: count(v.evidence, domain.EvidenceFull), revision: c.Revision, slot: "heavy",
		prepare: func(ctx context.Context, a *domain.Attempt) error {
			for n, i := range c.Issues {
				if i.Suite == "" {
					continue
				}
				if err := e.checkout(ctx, v.run.ID, a.ID, n, c.Revision, i.Suite); err != nil {
					return err
				}
			}
			if full == "" && slices.ContainsFunc(c.Issues, func(i domain.CandidateItem) bool { return i.Suite != "" }) {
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
				if i.Suite == "" {
					continue
				}
				s.Commands = append(s.Commands, e.checkCommand(c.Check.Network, v.run.ID, a.ID, n, i.Suite, suites[i.ID].Command, c.Refs, "受入テスト: "+i.Title))
			}
			if full != "" {
				s.Commands = append(s.Commands, e.checkCommand(c.Check.Network, v.run.ID, a.ID, len(c.Issues), "", []string{"/bin/sh", "-c", full}, c.Refs, "設定した検査: "+full))
			}
			if len(s.Commands) == 0 { // 自動の検査が 1 つも無い。通ったことにはせず、何も動かしていないことを残す
				s.Commands = append(s.Commands, e.checkCommand(false, v.run.ID, a.ID, len(c.Issues), "", []string{"/bin/sh", "-c", "echo '受入テストもフル検査も設定されていません。基準の確認だけで判定します。'"}, c.Refs, "自動の検査はありません"))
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
		if c.Version > 0 {
			if err := settleRelease(t, v, *c, ev); err != nil {
				return false, err
			}
		}
		return true, t.Emit(domain.Event{Kind: "candidate." + c.Status, RunID: v.run.ID, Text: "出荷候補 " + short(c.Revision) + ": " + firstLine(ev.Summary)})
	})
}

// refresh は、元のリポジトリの動きを見て、反映済みの課題と古くなった候補を見分ける。
// Latest に統合する進め方では、follow が同じ照合を行う。
func (e *Engine) refresh(ctx context.Context) error {
	var issues []domain.Issue
	var candidates []domain.Candidate
	var flow string
	err := e.Store.Read(func(t *store.Tx) (err error) {
		s, err := t.Settings()
		if err != nil {
			return err
		}
		flow = s.Integration
		if issues, err = store.List[domain.Issue](t); err != nil {
			return err
		}
		candidates, err = store.List[domain.Candidate](t)
		return err
	})
	if err != nil || flow == domain.FlowLatest {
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
	if len(candidates) == 0 {
		return nil
	}
	c := candidates[len(candidates)-1]
	r, err := e.Git.Reflected(ctx, mirror, x.head, c.Revision)
	if err != nil {
		return err
	}
	published := r.State == gitx.StandHistory || r.State == gitx.StandContent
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

// settleRelease は、不合格だった版の問題を記録し、直す課題につなぐ。検査そのものが動かなかったときは、製品の問題にしない。
// その問題を含む版か、後の版が検証に合格したら、前の検証が残した問題は片付いたものとする。
func settleRelease(t *store.Tx, v *view, c domain.Candidate, ev domain.Evidence) error {
	flaws, err := store.List[domain.Flaw](t)
	if err != nil {
		return err
	}
	if ev.Verdict == domain.Pass {
		for _, x := range flaws {
			if x.Status == domain.FlawOpen && x.Check != nil && x.Since <= c.Version {
				x.Status, x.Note, x.ClosedAt = domain.FlawDismissed, fmt.Sprintf("版 %d がいまの検査に合格しました（%s）", c.Version, c.ID), t.Now()
				if err := store.Update(t, &x); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if ev.Verdict != domain.Fail {
		return nil
	}
	inputs := c.Inputs()
	for _, x := range flaws { // 直している間に、同じ検査の不合格の課題を増やさない
		if x.Status == domain.FlawOpen && x.Check != nil && x.Since <= c.Version {
			x.Seen, x.Check = max(x.Seen, c.Version), &inputs
			if x.FixID != "" {
				if fix, err := store.Get[domain.Issue](t, x.FixID); err != nil {
					return err
				} else if fix.Status == domain.Done || fix.Status == domain.Withdrawn {
					continue // 直したはずの版でまた落ちた。新しい問題として残す
				}
			}
			return store.Update(t, &x)
		}
	}
	owner := ""
	failed, _ := failedSuites(c, ev)
	for _, i := range c.Issues { // 自分の受入テストか基準が落ちた課題があれば、それを元の課題とみなす
		if slices.Contains(failed, i.ID) || slices.ContainsFunc(ev.Marks, func(m domain.Mark) bool { return m.Verdict == domain.Fail && strings.HasPrefix(m.ID, i.ID+"/") }) {
			owner = i.ID
		}
	}
	if owner == "" && len(c.Issues) == 1 {
		owner = c.Issues[0].ID
	}
	from := 0
	for _, i := range c.Issues {
		if owner == "" || i.ID == owner {
			from = max(from, i.Version)
		}
	}
	x := domain.Flaw{RunID: v.run.ID, Action: domain.SortFix, Grave: true, Actual: true, Since: max(1, min(from, c.Version)), Seen: c.Version, IssueID: owner, Size: "S", Status: domain.FlawOpen, Check: &inputs, At: t.Now(),
		Reason: "出荷の検証に合格していない版は出荷できないため、直します",
		Finding: domain.Finding{ID: "F1", Title: fmt.Sprintf("版 %d が出荷の検証に合格しない", c.Version), Where: "出荷の検証 " + c.ID, Condition: "検査のコマンド: " + orNone(c.Check.Command) + "。含む課題の受入テストと基準",
			Impact: "この版と後の版を出荷できません", Basis: clip(ev.Summary+"\n"+ev.Detail, 8000), Acceptance: "出荷の検証"}}
	return raise(t, v, &x, domain.Proposal{Title: fmt.Sprintf("版 %d の出荷の検証の不合格を直す", c.Version),
		Acceptance: "出荷の検証で不合格だった検査が合格する。ほかの課題の成果は保たれている。", Size: "S", Why: x.Reason}, c.Version)
}
