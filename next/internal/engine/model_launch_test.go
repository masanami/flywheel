package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/modelcheck"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 1 つの処理（独立レビュー）を、前に読んだ状態を持つ 2 者が起動しようとする間に、範囲の変更・停止・上限・取り下げ・終わりの知らせが入る。
// どの順でも、いまの委譲を超えて始めず、二重に始めないことを確かめる。範囲は docs/features/model-check.md。

// launchView は、起動しようとする者が前に読んだ状態。
type launchView struct {
	Has     bool
	Ver     int    // 読んだときに、実行が合わせていた委譲の版
	Verdict string // 読んだ状態での判断: may|hold|limit
}

type launching struct {
	Ver, RunVer int // いまの委譲の版と、実行が合わせた版
	Paused      bool
	Out         bool // 取り下げた
	Limit       bool // トークンの上限がある
	Asked       bool // 上限についての未回答の判断がある
	Tries       int
	Live        int    // 動いている処理の数
	Last        string // 最後の試行の結果
	Done        bool   // この処理の結果を得た
	Views       [2]launchView
}

// verdict は、いまの状態で起動してよいか。上限は、使用量を測れなかった処理が 1 つでもあれば、守れるか確かめられない。
func (s launching) verdict() string {
	switch {
	case s.Out || s.RunVer != s.Ver || s.Paused || s.Asked:
		return "hold"
	case s.Limit && s.Tries > s.Live:
		return "limit"
	}
	return "may"
}

type launchRules struct {
	recheck func(launching) string           // 起動の直前の照合
	stale   func(launching, launchView) bool // 読んだ依頼が、いまの範囲のものでないか
	taken   func(launching) bool             // すでに動いているか、結果を得ているか
}

var rightLaunch = launchRules{recheck: launching.verdict, stale: func(s launching, v launchView) bool { return v.Ver != s.RunVer },
	taken: func(s launching) bool { return s.Live > 0 || s.Done }}

func launchModel(vers, tries int, rule launchRules) modelcheck.Model[launching] {
	// launch は、前に読んだ状態で判断してから、いまの状態でもう一度照合する。
	launch := func(s launching, v launchView) (launching, string) {
		verdict := v.Verdict
		if verdict == "may" {
			if rule.stale(s, v) { // 読み直しに任せる
				return s, "held"
			}
			if verdict = rule.recheck(s); verdict == "may" {
				if rule.taken(s) {
					return s, "held"
				}
				s.Tries, s.Live, s.Last = s.Tries+1, s.Live+1, domain.AttemptLive
				return s, "started"
			}
		}
		if verdict == "limit" && !s.Out { // 上限は利用者に尋ねる。ほかの理由は、解けるのを待つ
			s.Asked = true
		}
		return s, "held"
	}
	return modelcheck.Model[launching]{Init: launching{Ver: 1, RunVer: 1}, Max: 200_000,
		Next: func(s launching) (out []modelcheck.Step[launching]) {
			class := fmt.Sprint(s.Paused, s.Out, s.RunVer == s.Ver, s.Limit, s.Asked, s.Live, s.Done)
			add := func(op, reply string, next launching) {
				if next.Tries <= tries {
					out = append(out, modelcheck.Step[launching]{Op: op, Reply: reply, Class: class, Next: next})
				}
			}
			for i, v := range s.Views {
				next := s
				if !v.Has {
					next.Views[i] = launchView{true, s.RunVer, s.verdict()}
					add(fmt.Sprintf("read:%d", i), "", next)
					continue
				}
				class = v.Verdict + fmt.Sprint(v.Ver == s.RunVer, s.Paused, s.Out, s.RunVer == s.Ver, s.Limit, s.Asked, s.Live, s.Done)
				next, reply := launch(s, v)
				next.Views[i] = launchView{}
				add(fmt.Sprintf("launch:%d", i), reply, next)
			}
			if a, b := s.Views[0], s.Views[1]; a.Has && a == b {
				one, first := launch(s, a)
				two, second := launch(one, b)
				two.Views = [2]launchView{}
				add("launch-both", map[bool]string{true: "started", false: "held"}[first == "started" || second == "started"], two)
			}
			if s.Live > 0 {
				for _, r := range []string{domain.AttemptOK, domain.AttemptFailed, domain.AttemptCancelled} {
					next := s
					next.Live, next.Last, next.Done = s.Live-1, r, s.Done || r == domain.AttemptOK
					add("end-"+r, "", next)
				}
			}
			if s.RunVer != s.Ver && !s.Out && !s.Paused {
				next := s
				if s.Live == 0 { // 前の範囲で動いているものが止まってから合わせる
					next.RunVer = s.Ver
				}
				add("realign", "", next)
			}
			next := s
			next.Paused = !s.Paused
			add(map[bool]string{false: "pause", true: "resume"}[s.Paused], "ok", next)
			if s.Out {
				return out
			}
			next = s
			next.Out, next.Asked = true, false
			add("withdraw", "ok", next)
			if s.Asked {
				add("reject", "ok", next)
				next = s
				next.Asked, next.Limit = false, false
				add("approve", "ok", next)
			}
			next = s
			next.Limit, next.Asked = !s.Limit, false
			add(map[bool]string{false: "limit", true: "unlimit"}[s.Limit], "ok", next)
			if s.Ver < vers {
				next = s
				next.Ver, next.Asked = s.Ver+1, false
				add("scope", "ok", next)
			}
			return out
		},
		Check: func(from launching, by modelcheck.Step[launching]) string {
			to := by.Next
			if to.Live > 1 || by.Reply == "started" && from.Done {
				return "同じ処理を二重に始めない"
			}
			if by.Reply == "started" {
				switch {
				case from.Paused || from.Out:
					return "停止中や取り下げた後は始めない"
				case from.Ver != from.RunVer:
					return "いまの委譲に合わせてから始める"
				case from.Asked:
					return "未回答の判断がある間は始めない"
				case from.Limit && from.Tries > 0:
					return "守れるか分からない上限を超えて始めない"
				}
				for i, v := range from.Views {
					if v.Has && !to.Views[i].Has && v.Ver != from.Ver {
						return "前の範囲で読んだ依頼では始めない"
					}
				}
			}
			return ""
		}}
}

// launchSystem は、レビューの直前まで進んだ記録を持つ本物の engine。レビューは起動の記録と枠までを本物で行い、AI の代わりにすぐ終わるコマンドを渡す。
type launchSystem struct {
	*Engine
	work          *work.Service
	req, iss, run string
	views         [2]*view
	ended         []func() error // 取り込んだ結果の再送
}

func startLaunching(t *testing.T) modelcheck.System[launching] {
	dir := newModelDir(t)
	check(t, os.MkdirAll(dir, 0o700))
	x := &launchSystem{Engine: newModelEngine(t, dir, true)}
	x.work = newService(x.Store)
	check(t, x.Store.Write(func(t *store.Tx) error {
		agent := domain.Agent{Harness: "demo", Model: "mock"}
		m := domain.Method{Version: "v", Judge: domain.JudgeBySV, Review: agent}
		q := domain.Request{Status: domain.Adopted, Plan: true, Delegation: &domain.Delegation{Version: 1}}
		if err := errors.Join(store.Insert(t, &m), store.Insert(t, &q)); err != nil {
			return err
		}
		i := domain.Issue{RequestID: q.ID, Status: domain.Running}
		if err := store.Insert(t, &i); err != nil {
			return err
		}
		r := domain.Run{Kind: domain.KindDevelop, RequestID: q.ID, IssueID: i.ID, Status: domain.Running, MethodVersion: "v", Delegation: 1, Base: "base", Revision: "rev"}
		if err := store.Insert(t, &r); err != nil {
			return err
		}
		i.RunID = r.ID
		x.req, x.iss, x.run = q.ID, i.ID, r.ID
		return store.Update(t, &i)
	}))
	return x
}

func (x *launchSystem) job() job {
	return job{role: domain.RoleReview, revision: "rev", slot: "ai", prepare: func(context.Context, *domain.Attempt) error { return nil },
		ai: func(*domain.Attempt) (aiCall, error) { return aiCall{prompt: "調べる"}, nil }}
}

func (x *launchSystem) start(views ...*view) (string, error) {
	before, err := x.load(x.run)
	if err != nil {
		return "", err
	}
	errs := make([]error, len(views))
	var wg sync.WaitGroup
	for i, v := range views {
		wg.Go(func() { errs[i] = x.launch(context.Background(), v, x.job()) })
	}
	wg.Wait()
	after, err := x.load(x.run)
	if err = errors.Join(append(errs, err)...); err != nil {
		return "", err
	}
	if len(after.attempts) == len(before.attempts) {
		return "held", nil
	}
	// 試行には、依頼を読んだときの範囲の印が付く。
	if a := after.attempts[len(before.attempts)]; a.Delegation != views[0].run.Delegation {
		return "", fmt.Errorf("範囲 %d で読んだ依頼に、範囲 %d の印が付いた", views[0].run.Delegation, a.Delegation)
	}
	return "started", nil
}

func (x *launchSystem) Do(op string) (out string, err error) {
	name, n, _ := strings.Cut(op, ":")
	i, _ := strconv.Atoi(n)
	a := work.Action{Action: name, ID: x.req}
	switch name {
	case "read":
		x.views[i], err = x.load(x.run)
		return "", err
	case "launch":
		defer func() { x.views[i] = nil }()
		return x.start(x.views[i])
	case "launch-both":
		defer func() { x.views = [2]*view{} }()
		return x.start(x.views[:]...)
	case "end-" + domain.AttemptOK, "end-" + domain.AttemptFailed, "end-" + domain.AttemptCancelled:
		return "", x.end(strings.TrimPrefix(name, "end-"))
	case "realign":
		v, err := x.load(x.run)
		if err != nil {
			return "", err
		}
		return "", x.realign(v)
	case "withdraw":
		a.ID = x.iss
	case "approve", "reject":
		v, err := x.load(x.run)
		if err != nil {
			return "", err
		}
		a = work.Action{Action: "answer", ID: v.ask().ID, Answer: name}
	case "limit", "unlimit":
		limit := int64(len("unlimit") - len(name)) // 上限は 2。無ければ 0
		a.Action, a.TokenLimit = "scope", &limit
	case "scope":
		words := time.Now().String()
		a.Exclusions = &words
	}
	return reply(x.work.Do(a))
}

func (x *launchSystem) end(status string) error {
	v, err := x.load(x.run)
	if err != nil {
		return err
	}
	live := v.live()
	if len(live) != 1 {
		return fmt.Errorf("動いている処理が %d 個ある", len(live))
	}
	res := attempt.Result{Status: map[string]string{domain.AttemptOK: "exited", domain.AttemptFailed: "lost", domain.AttemptCancelled: "cancelled"}[status], EndedAt: time.Now()}
	out := []byte(`{"verdict":"pass","summary":"","findings":[],"unconfirmed":[]}`)
	if err := errors.Join(os.WriteFile(filepath.Join(x.path("attempts", live[0].ID), "0.out"), out, 0o600), x.finish(v, live[0], res)); err != nil {
		return err
	}
	x.ended = append(x.ended, func() error { return x.finish(v, live[0], res) })
	return nil
}

func (x *launchSystem) See(want launching) (launching, error) {
	for _, again := range x.ended { // 同じ終わりの知らせがもう一度届いても、何も変わらない
		if err := again(); err != nil {
			return want, err
		}
	}
	v, err := x.load(x.run)
	if err != nil {
		return want, err
	}
	s := launching{Ver: v.req.Delegation.Version, RunVer: v.run.Delegation, Paused: v.req.Paused, Out: v.issue.Status == domain.Withdrawn, Limit: v.req.Delegation.TokenLimit > 0,
		Asked: v.ask() != nil, Tries: len(v.attempts), Live: len(v.live()), Done: slices.ContainsFunc(v.evidence, func(e domain.Evidence) bool { return e.Kind == domain.EvidenceReview }), Views: want.Views}
	if s.Tries > 0 {
		s.Last = v.attempts[s.Tries-1].Status
	}
	if len(v.evidence) > 1 || len(v.open) > 1 {
		return s, fmt.Errorf("証拠 %d 件、未回答の判断 %d 件", len(v.evidence), len(v.open))
	}
	return s, nil
}

func launchRun(vers, tries int) modelcheck.Run[launching] {
	return modelcheck.Run[launching]{Model: launchModel(vers, tries, rightLaunch), Start: startLaunching, Key: modelcheck.ByClass[launching], Longest: 100}
}

func TestLaunchModel(t *testing.T) {
	run := launchRun(2, 2)
	if modelcheck.Full() {
		run = launchRun(3, 3)
	} else { // 2 者の番号は区別せず、起動のほかの操作は、処理の進み具合ごとに 1 つずつにする
		run.Key = func(s launching, by modelcheck.Step[launching]) string {
			name, _, _ := strings.Cut(by.Op, ":")
			if strings.HasPrefix(name, "launch") {
				return name + by.Class + by.Reply
			}
			return fmt.Sprint(name, s.Live, s.Done, s.Out, s.Asked)
		}
	}
	run.Goals = map[string]func(launching) bool{
		"失敗した処理をやり直して結果を得る":  func(s launching) bool { return s.Done && s.Tries == 2 },
		"上限を外す答えの後に続ける":      func(s launching) bool { return s.Live == 1 && s.Tries == 2 && !s.Limit },
		"範囲を変えた後に、合わせ直して始める": func(s launching) bool { return s.Live == 1 && s.RunVer == 2 && s.Tries == 1 },
	}
	run.Test(t)
}

func TestLaunchModelCatchesWrongRules(t *testing.T) {
	wrong := func(edit func(*launchRules), breaks string) modelcheck.Wrong[launching] {
		r := rightLaunch
		edit(&r)
		return modelcheck.Wrong[launching]{Model: launchModel(2, 2, r), Breaks: breaks}
	}
	without := func(edit func(*launching)) func(*launchRules) {
		return func(r *launchRules) {
			r.recheck = func(s launching) string { edit(&s); return s.verdict() }
		}
	}
	launchRun(2, 2).Catches(t, map[string]modelcheck.Wrong[launching]{
		"起動の直前に停止を見直さない":      wrong(without(func(s *launching) { s.Paused = false }), "停止中や取り下げた後は始めない"),
		"起動の直前に範囲を見直さない":      wrong(without(func(s *launching) { s.RunVer = s.Ver }), "いまの委譲に合わせてから始める"),
		"起動の直前に上限を見直さない":      wrong(without(func(s *launching) { s.Limit = false }), "守れるか分からない上限を超えて始めない"),
		"読んだ後に合わせ直した範囲を見直さない": wrong(func(r *launchRules) { r.stale = func(launching, launchView) bool { return false } }, "前の範囲で読んだ依頼では始めない"),
		"動いている処理を見直さない":       wrong(func(r *launchRules) { r.taken = func(s launching) bool { return s.Done } }, "同じ処理を二重に始めない"),
		"得た結果を見直さない":          wrong(func(r *launchRules) { r.taken = func(s launching) bool { return s.Live > 0 } }, "同じ処理を二重に始めない"),
	})
}
