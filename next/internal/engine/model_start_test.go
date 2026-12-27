package engine

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/modelcheck"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 委譲・着手の承認・範囲の変更・停止・開発方法の切り替えを、どの順に行っても守る性質を確かめる。範囲は docs/features/model-check.md。

const asks = 4 // 判断依頼の数の上限（配列の大きさ）

type startAsk struct {
	Ver    int    // 尋ねたときの委譲の版
	Status string // open|approve|reject|cancelled
}

type starting struct {
	Ver      int // 委譲の版。0 はまだ任されていない
	Ask      bool
	Careful  bool
	Paused   bool
	Issue    string // ""|todo|running|withdrawn
	Approved int    // 課題に記録した承認の版
	Runs     int
	Live     int // 動いている実行の数
	Asks     [asks]startAsk

	Consent int // 利用者が実際に着手を認めた委譲の版。製品の記録ではなく、性質を確かめるために操作から決める
}

func (s starting) asked() int {
	return slices.IndexFunc(append(slices.Clone(s.Asks[:]), startAsk{}), func(a startAsk) bool { return a == startAsk{} })
}

// outdated は、範囲が変わる前の判断が、未回答のまま残っているか。
func (s starting) outdated() bool {
	return slices.ContainsFunc(s.Asks[:], func(a startAsk) bool { return a.Status == domain.Open && a.Ver != s.Ver })
}

func (s starting) void() starting {
	for i := range s.Asks {
		if s.Asks[i].Status == domain.Open {
			s.Asks[i].Status = domain.Void
		}
	}
	return s
}

// startRules は、誤りに差し替える判断。
type startRules struct {
	approved func(starting) bool // 着手の承認が済んでいるか
	may      func(starting) bool // 承認のほかに、着手を止めるものが無いか
	stale    bool                // 取り消した判断への承認も受ける
	old      bool                // 範囲が変わる前の判断が未回答で残っていれば、その承認を受ける
}

var rightStart = startRules{
	approved: func(s starting) bool { return !s.Ask && !s.Careful || s.Approved == s.Ver },
	may:      func(s starting) bool { return s.Issue == domain.Todo && !s.Paused },
}

// startModel は、委譲の版・判断・実行の数に上限を置く。上限を超える操作は、選べないものとして探索から外す。
func startModel(vers, questions, runs int, rule startRules) modelcheck.Model[starting] {
	question := func(s starting) starting {
		for _, a := range s.Asks {
			if a == (startAsk{s.Ver, domain.Open}) {
				return s
			}
		}
		s.Asks[s.asked()] = startAsk{s.Ver, domain.Open}
		return s
	}
	return modelcheck.Model[starting]{Max: 200_000,
		Next: func(s starting) (out []modelcheck.Step[starting]) {
			class := fmt.Sprint(s.Ver, s.Issue, s.Paused, s.Ask, s.Careful, s.Approved == s.Ver, s.Asks[0].Status, s.Asks[1].Status, s.outdated())
			add := func(op, reply string, next starting) {
				if next.asked() <= questions && next.Runs <= runs {
					out = append(out, modelcheck.Step[starting]{Op: op, Reply: reply, Class: class, Next: next})
				}
			}
			flip := func(on, off string, v *bool) {
				was := *v
				*v = !was
				add(map[bool]string{false: on, true: off}[was], "ok", s)
				*v = was
			}
			flip("careful", "auto", &s.Careful)
			if s.Ver == 0 {
				for _, ask := range []bool{false, true} {
					next := s
					next.Ver, next.Ask, next.Issue = 1, ask, domain.Todo
					if ask || s.Careful {
						next = question(next)
					}
					add(map[bool]string{false: "delegate", true: "delegate-ask"}[ask], "ok", next)
				}
				return out
			}
			flip("pause", "resume", &s.Paused)

			next := s
			switch {
			case s.Issue != domain.Todo && rule.may(s) && s.Issue == domain.Running:
				next.Runs, next.Live = s.Runs+1, s.Live+1
			case s.Issue != domain.Todo:
			case !rule.approved(s):
				next = question(s)
			case rule.may(s):
				next = s.void()
				next.Issue, next.Runs, next.Live = domain.Running, s.Runs+1, s.Live+1
			default:
				next = s.void()
			}
			add("start", "", next)
			add("start-twice", "", next) // 2 つの確認が同時に着手しようとする

			for i, a := range s.Asks[:s.asked()] {
				for _, answer := range []string{"approve", "reject"} {
					next, reply := s, "ok"
					switch {
					case a.Status == answer:
						reply = "already"
					case a.Status == domain.Open && a.Ver != s.Ver && !rule.old:
						reply = "409"
					case a.Status == domain.Open && answer == "approve":
						next.Asks[i].Status, next.Approved, next.Consent = answer, s.Ver, a.Ver
					case a.Status == domain.Open:
						next.Asks[i].Status = answer
						next = next.void()
						next.Issue = domain.Withdrawn
					case a.Status == domain.Void && answer == "approve" && rule.stale:
						next.Approved = s.Ver // 示したときの版（a.Ver）ではなく、いまの版への承認とみなす誤り
					default:
						reply = "409"
					}
					add(fmt.Sprintf("%s:%d", answer, i), reply, next)
				}
			}
			if s.Ver < vers && s.Issue != domain.Withdrawn {
				next := s.void()
				next.Ver++
				add("scope", "ok", next)
				next.Ask = !s.Ask
				add("scope-ask", "ok", next)
				if s.void() != s { // 範囲の変更は古い判断を取り消し、回答も版を照合する。取り消しだけが漏れても、照合だけで断れることを確かめる
					next = s
					next.Ver++
					add("scope-left", "ok", next)
				}
			}
			if s.Issue == domain.Running && s.Runs < runs {
				next := s.void()
				next.Issue, next.Approved, next.Live, next.Consent = domain.Todo, s.Ver, s.Live-1, s.Ver
				add("switch", "ok", next)
			}
			if s.Issue == domain.Withdrawn {
				add("withdraw", "already", s)
			} else {
				next := s.void()
				next.Issue, next.Live = domain.Withdrawn, 0
				add("withdraw", "ok", next)
			}
			return out
		},
		Check: func(from starting, by modelcheck.Step[starting]) string {
			to := by.Next
			if to.Live > 1 {
				return "1 つの課題で動く実行は 1 つ"
			}
			if to.Runs > from.Runs {
				switch {
				case to.Ver == 0 || from.Issue != domain.Todo || from.Paused:
					return "停止中や終わった課題では始めない"
				case (from.Ask || from.Careful) && from.Consent != from.Ver:
					return "利用者がいまの範囲で認めるまで始めない"
				}
			}
			for i, a := range from.Asks {
				if a.Status == domain.Open && a.Ver != from.Ver && to.Asks[i].Status != domain.Open && to.Asks[i].Status != domain.Void {
					return "範囲が変わる前の判断への回答は受けない"
				}
				if a.Status != "" && a.Status != domain.Open && to.Asks[i] != a {
					return "終わった判断は変わらない"
				}
			}
			if from.Issue == domain.Withdrawn && to.Issue != from.Issue || to.Issue == domain.Withdrawn && to.Live > 0 {
				return "取り下げた課題は動かない"
			}
			return ""
		}}
}

// startSystem は、専用の空の保存先にある本物の操作の窓口（work）と着手（engine）。Git と AI は使わない。
type startSystem struct {
	*Engine
	work     *work.Service
	req, iss string
}

// newModelEngine は、仕事の無い保存先と、AI を起動しない代役を持つ engine。
func newModelEngine(t *testing.T, dir string, create bool) *Engine {
	t.Helper()
	db, err := store.Open(filepath.Join(dir, "flywheel.db"), create)
	check(t, err)
	t.Cleanup(func() { check(t, errors.Join(db.Close(), removeTree(dir))) })
	return &Engine{Store: db, Machine: resource.New(filepath.Join(dir, "fleet")), Dir: dir, Exe: "/usr/bin/true", Demo: true, Log: slog.New(slog.DiscardHandler),
		Harness: map[string]harness.Config{"demo": {Enabled: true, Command: "/usr/bin/true"}}}
}

func newModelDir(t *testing.T) string { return filepath.Join(t.TempDir(), "workspace") }

func newService(s *store.Store) *work.Service {
	return &work.Service{Store: s, HasMethod: func(string) error { return nil }, CheckRef: func(domain.RefSource) error { return nil }}
}

func startStarting(t *testing.T) modelcheck.System[starting] {
	dir := newModelDir(t)
	check(t, os.MkdirAll(dir, 0o700))
	e := newModelEngine(t, dir, true)
	check(t, method.Install(e.path("methods"), true))
	check(t, e.Store.Write(func(t *store.Tx) error {
		return t.SetSettings(domain.Settings{Mode: "auto", Method: "demo", Branch: "main"})
	}))
	return &startSystem{Engine: e, work: newService(e.Store)}
}

// reply は、操作の窓口の応答をモデルと比べる形にする。
func reply(r work.Result, err error) (string, error) {
	var refused *work.Error
	switch {
	case errors.As(err, &refused):
		return strconv.Itoa(refused.Status), nil
	case err != nil:
		return "", err
	case r.Already:
		return "already", nil
	}
	return "ok", nil
}

func (x *startSystem) Do(op string) (string, error) {
	yes, name := true, op
	a := work.Action{Action: op, ID: x.req}
	switch name, n, _ := strings.Cut(op, ":"); name {
	case "start":
		return "", x.start(x.iss)
	case "start-twice":
		var errs [2]error
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() { errs[i] = x.start(x.iss) })
		}
		wg.Wait()
		return "", errors.Join(errs[:]...)
	case "careful", "auto":
		var s domain.Settings
		if err := x.Store.Read(func(t *store.Tx) (err error) { s, err = t.Settings(); return err }); err != nil {
			return "", err
		}
		s.Mode = op
		a = work.Action{Action: "settings", Settings: &s}
	case "approve", "reject":
		all, err := x.decisions()
		i, bad := strconv.Atoi(n)
		if err = cmp.Or(err, bad); err != nil || i >= len(all) {
			return "", fmt.Errorf("判断 %s がありません: %w", n, err)
		}
		a = work.Action{Action: "answer", ID: all[i].ID, Answer: name}
	case "scope-left":
		return x.scopeLeft()
	case "scope", "scope-ask":
		var r *domain.Request
		if err := x.Store.Read(func(t *store.Tx) (err error) { r, err = store.Get[domain.Request](t, x.req); return err }); err != nil {
			return "", err
		}
		a.Action = "scope"
		if ask := !r.Delegation.Ask; name == "scope-ask" {
			a.Ask = &ask
		} else {
			words := fmt.Sprintf("除外 %d", r.Delegation.Version)
			a.Exclusions = &words
		}
	case "switch":
		a = work.Action{Action: "switch-method", ID: x.iss, Method: "demo"}
	case "withdraw":
		a.ID = x.iss
	}
	if name == "delegate" || name == "delegate-ask" {
		a = work.Action{Action: "delegate", Title: "題"}
		if name == "delegate-ask" {
			a.Ask = &yes
		}
		r, err := x.work.Do(a)
		x.req, x.iss = r.RequestID, r.IssueID
		return reply(r, err)
	}
	return reply(x.work.Do(a))
}

// scopeLeft は、範囲を変えた後、取り消した判断を未回答に戻す。製品では起こらない、取り消しの漏れを作る。
func (x *startSystem) scopeLeft() (string, error) {
	before, err := x.decisions()
	if err != nil {
		return "", err
	}
	got, err := x.Do("scope")
	if err != nil {
		return "", err
	}
	return got, x.Store.Write(func(t *store.Tx) error {
		for _, was := range before {
			d, err := store.Get[domain.Decision](t, was.ID)
			if err != nil {
				return err
			}
			if was.Status == domain.Open {
				d.Status, d.VoidReason, d.EndedAt = was.Status, was.VoidReason, was.EndedAt
				if err := store.Update(t, d); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (x *startSystem) decisions() (out []domain.Decision, err error) {
	err = x.Store.Read(func(t *store.Tx) error { out, err = store.List[domain.Decision](t); return err })
	return out, err
}

func (x *startSystem) See(want starting) (starting, error) {
	s := starting{Consent: want.Consent}
	err := x.Store.Read(func(t *store.Tx) error {
		set, err := t.Settings()
		if err != nil {
			return err
		}
		s.Careful = set.Mode == "careful"
		if x.req == "" {
			return nil
		}
		r, err := store.Get[domain.Request](t, x.req)
		if err != nil {
			return err
		}
		s.Ver, s.Ask = r.Delegation.Version, r.Delegation.Ask
		s.Paused = r.Paused
		i, err := store.Get[domain.Issue](t, x.iss)
		if err != nil {
			return err
		}
		s.Issue, s.Approved = i.Status, i.Approved
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		for _, r := range runs {
			if s.Runs++; r.Active() {
				s.Live++
			}
		}
		all, err := store.List[domain.Decision](t)
		if err != nil || len(all) > asks {
			return errors.Join(err, fmt.Errorf("判断 %d 件", len(all)))
		}
		for n, d := range all {
			s.Asks[n] = startAsk{d.Delegation, cmp.Or(d.Answer, d.Status)}
		}
		return nil
	})
	return s, err
}

func startRun(vers, questions, runs int) modelcheck.Run[starting] {
	return modelcheck.Run[starting]{Model: startModel(vers, questions, runs, rightStart), Start: startStarting, Key: modelcheck.ByClass[starting], Longest: 200}
}

func TestStartModel(t *testing.T) {
	run := startRun(2, 2, 2)
	if modelcheck.Full() {
		run = startRun(3, 3, 2)
		run.Key = modelcheck.Each[starting]
	}
	run.Goals = map[string]func(starting) bool{
		"任せるだけで始まる":       func(s starting) bool { return s.Live == 1 && !s.Ask && !s.Careful && s.Consent == 0 },
		"承認して始まる":         func(s starting) bool { return s.Live == 1 && s.Ask && s.Asks[0].Status == "approve" },
		"範囲を変えた後の承認で始まる":  func(s starting) bool { return s.Live == 1 && s.Ask && s.Ver == 2 && s.Consent == 2 && s.Runs == 1 },
		"方法を変えて、別の実行で続ける": func(s starting) bool { return s.Live == 1 && s.Runs == 2 },
		"古い判断が残っても、いまの範囲の承認で始まる": func(s starting) bool {
			return s.Live == 1 && s.Runs == 1 && s.Asks[0].Ver == 1 && s.Asks[1] == startAsk{2, "approve"} && s.Consent == 2
		},
	}
	run.Test(t)
}

func TestStartModelCatchesWrongRules(t *testing.T) {
	wrong := func(edit func(*startRules), breaks string) modelcheck.Wrong[starting] {
		r := rightStart
		edit(&r)
		return modelcheck.Wrong[starting]{Model: startModel(2, 2, 2, r), Breaks: breaks}
	}
	startRun(2, 2, 2).Catches(t, map[string]modelcheck.Wrong[starting]{
		"範囲が変わる前の判断への承認を受ける": wrong(func(r *startRules) { r.old = true }, "範囲が変わる前の判断への回答は受けない"),
		"取り消した判断への承認を受ける":    wrong(func(r *startRules) { r.stale = true }, "利用者がいまの範囲で認めるまで始めない"),
		"前の範囲での承認を使い回す": wrong(func(r *startRules) {
			r.approved = func(s starting) bool { return !s.Ask && !s.Careful || s.Approved > 0 }
		}, "利用者がいまの範囲で認めるまで始めない"),
		"動いている課題をもう一度始める": wrong(func(r *startRules) {
			r.may = func(s starting) bool { return s.Issue != domain.Withdrawn && !s.Paused }
		}, "1 つの課題で動く実行は 1 つ"),
		"停止を見ない": wrong(func(r *startRules) { r.may = func(s starting) bool { return s.Issue == domain.Todo } }, "停止中や終わった課題では始めない"),
	})
}
