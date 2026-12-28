package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/modelcheck"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 提出・証拠の到着・SV の判断・差し戻し・残存リスクの受け入れ・範囲の変更を、どの順に行っても守る性質を確かめる。
// 範囲は docs/features/model-check.md。

const (
	finishRevs  = 3 // 提出版の数の上限（配列の大きさ）
	finishVers  = 2 // 委譲の版の数の上限（配列の大きさ）
	finishLimit = 1 // 自動で直す回数の上限（開発方法の rework）
)

// 独立レビューの結果。1 つの版に残る指摘は 1 件までにする。
const (
	revClean      = "clean"       // 指摘なし
	revLight      = "light"       // 害の無い指摘
	revBreach     = "breach"      // 受入条件だけを満たさない指摘
	revHarm       = "harm"        // データの消失を確かめた指摘。受入条件の違反も混ざる
	revUnsure     = "unsure"      // 前の指摘が直ったかを確かめられない
	revUnsureHarm = "unsure-harm" // 前の害のある指摘が直ったかを確かめられない
	revVague      = "vague"       // 調べきれなかった
	revRetry      = "retry"       // 調べきれず、もう一度任されている
)

// proof は、ある提出版をある範囲で調べて分かったこと。
type proof struct {
	After  string // 受入テスト: pass|fail
	Review string
	Call   string // 指摘への判断: <決めた者>:<now|later|unknown|admit|harm>。admit と harm は、後で直すと答えながら、受入条件の違反か、データの消失を認めた SV の答え
}

type version struct{ Rev, Ver int }

type developing struct {
	State string // live|got（結果は届いたが、まだ取り込んでいない）
	Kind  string // new|same|back
	Ver   int    // 依頼したときの範囲
}

type finishing struct {
	Strict      bool // 前の方針（JudgeStrict）で始めた実行。途中で変わらない
	Ver, RunVer int  // いまの委譲の版と、実行が合わせた版
	Paused      bool
	Issue       string // running|done|withdrawn
	Final       int    // 完了にした提出版
	Risk        bool   // 残存リスクを受け入れた完了

	Made, Rev int  // 作った提出版の数と、いまの提出版
	Need      bool // 開発担当の提出を待っている
	Dev       developing
	Suite     string // live|got|fixed
	Before    string // live|fail

	Check struct { // 動いている検査・レビュー・判断と、その対象
		Role string
		version
	}
	Proofs   [finishRevs + 1][finishVers + 1]proof
	Last     version // 最後に終わったレビューの対象
	Carry    string  // 解消を確かめていない指摘: light|harm
	Auto     int     // 利用者が認めてから、自動で戻した回数
	Ask      string  // 未回答の判断: stuck|finding|risk
	Accepted version // 残存リスクを受け入れた対象
	Breaks   int     // 停止か範囲の変更で割り込んだ回数。探索の範囲を決めるために数える
}

func (s finishing) live() bool {
	return s.Dev.State == "live" || s.Suite == "live" || s.Before == "live" || s.Check.Role != ""
}

func (s *finishing) proof() *proof { return &s.Proofs[s.Rev][s.RunVer] }

// fade は、この先の判断に関わらない違いを区別しない。前の範囲の証拠は、取り違えると誤って完了になるもの（合格と指摘なし）だけを残す。
// 取り下げた後は、証拠の内容を区別しない。
func (s finishing) fade() finishing {
	for r := range s.Proofs {
		for v := range s.Proofs[r] {
			if p := &s.Proofs[r][v]; s.Issue == domain.Withdrawn || v < s.Ver && *p != (proof{domain.Pass, revClean, ""}) && *p != (proof{After: domain.Pass}) {
				*p = proof{}
			}
		}
	}
	if s.Issue == domain.Withdrawn {
		s.Last, s.Carry, s.Accepted = version{}, "", version{}
	}
	return s
}

// finishRules は、誤りに差し替える判断。
type finishRules struct {
	proof    func(finishing) proof    // 完了の根拠にする証拠
	settle   func(proof, bool) string // 指摘を今回直すか: now|later|ask
	offer    func(finishing) bool     // 残存リスクの受け入れを選べるか
	accepted func(finishing) bool     // 残存リスクを受け入れ済みか
	recheck  bool                     // 完了の直前にもう一度照合する
	limit    int
}

var rightFinish = finishRules{
	proof: func(s finishing) proof { return *s.proof() },
	settle: func(p proof, strict bool) string {
		by, action, _ := strings.Cut(p.Call, ":")
		if action == "harm" || action == "admit" && strict {
			return "now"
		}
		if action == "admit" {
			action = "later"
		}
		if action == "later" && by == "sv" && (p.Review == revUnsure || p.Review == revUnsureHarm || strict && p.Review != revLight) || action == "unknown" {
			return "ask"
		}
		return action
	},
	offer: func(s finishing) bool {
		return s.proof().Review == revLight && !admitted(s.proof().Call) && s.Last == version{s.Rev, s.RunVer}
	},
	accepted: func(s finishing) bool { return s.Accepted == version{s.Rev, s.RunVer} },
	recheck:  true,
	limit:    finishLimit,
}

// admitted は、SV が、違反か害を認めたまま後で直すと答えたか。
func admitted(call string) bool { return call == "sv:harm" || call == "sv:admit" }

// advance は、管理側の確認 1 回で進む段を 1 つ進める。進めるものが無ければ、空の名前を返す。
func (rule finishRules) advance(s finishing) (finishing, string) {
	if s.Issue != domain.Running || s.Paused {
		return s, ""
	}
	if s.RunVer != s.Ver {
		if s.live() {
			return s, ""
		}
		s.RunVer, s.Need = s.Ver, true
		return s, "realign"
	}
	if s.Ask != "" {
		return s, ""
	}
	if s.Need && s.Dev.State == "" {
		s.Dev = developing{State: "live", Ver: s.RunVer}
		return s, "develop"
	}
	if s.Need && s.Dev.State == "got" {
		dev := s.Dev
		if s.Dev = (developing{}); dev.Ver != s.RunVer {
			return s, "discard"
		}
		switch s.Need = false; dev.Kind {
		case "new":
			s.Made++
			s.Rev = s.Made
		case "back":
			s.Rev = 1
		}
		return s, "submit-" + dev.Kind
	}
	switch s.Suite {
	case "":
		s.Suite = "live"
		return s, "accept"
	case "got":
		s.Suite = "fixed"
		return s, "fix"
	case "live":
		return s, ""
	}
	if s.Before == "" {
		s.Before = "live"
		return s, "before"
	}
	if s.Need || s.Before == "live" {
		return s, ""
	}
	launch := func(role string) (finishing, string) {
		if s.Check.Role != "" {
			return s, ""
		}
		s.Check.Role, s.Check.version = role, version{s.Rev, s.RunVer}
		return s, role
	}
	rework := func(why string, offer bool) (finishing, string) {
		s.Need, s.Auto = true, min(s.Auto+1, finishLimit+1)
		if s.Auto > rule.limit {
			s.Ask = "stuck"
			if offer {
				s.Ask = "risk"
			}
			why += "-" + s.Ask
		}
		return s, "rework-" + why
	}
	p := rule.proof(s)
	switch p.After {
	case "":
		return launch(domain.RoleAfter)
	case domain.Fail:
		return rework("after", false)
	}
	switch p.Review {
	case "", revRetry:
		return launch(domain.RoleReview)
	case revVague:
		s.Ask = "stuck"
		return s, "vague"
	case revClean:
	default:
		if rule.accepted(s) {
			s.Risk = true
			break
		}
		if p.Call == "" {
			return launch(domain.RoleJudge)
		}
		switch rule.settle(p, s.Strict) {
		case "now":
			return rework("finding", rule.offer(s))
		case "ask":
			s.Ask = "finding"
			return s, "ask-finding"
		}
	}
	s.Issue, s.Final = domain.Done, s.Rev
	return s, "complete"
}

func finishModel(revs, breaks int, strict bool, rule finishRules) modelcheck.Model[finishing] {
	init := finishing{Strict: strict, Ver: 1, RunVer: 1, Issue: domain.Running, Need: true, Dev: developing{State: "live", Ver: 1}, Suite: "live"}
	return modelcheck.Model[finishing]{Init: init, Max: 2_000_000,
		Next: func(s finishing) (out []modelcheck.Step[finishing]) {
			add := func(op, reply, class string, next finishing) {
				out = append(out, modelcheck.Step[finishing]{Op: op, Reply: reply, Class: class, Next: next.fade()})
			}
			// 動いている処理の終わり。止めるよう頼んだ後でも、止まる前に結果が届くことがある。
			stopping := s.Paused || s.RunVer != s.Ver || s.Issue != domain.Running
			when := fmt.Sprint(s.Paused, s.RunVer == s.Ver, s.Issue)
			if s.Dev.State == "live" {
				for _, kind := range []string{"new", "same", "back"} {
					if kind == "new" && s.Made < revs || kind == "same" && s.Rev > 0 || kind == "back" && s.Rev > 1 {
						next := s
						next.Dev.State, next.Dev.Kind = "got", kind
						add("develop="+kind, "", when, next)
					}
				}
				if stopping {
					next := s
					next.Dev = developing{}
					add("develop=cancel", "", when, next)
				}
			}
			if s.Suite == "live" {
				next := s
				next.Suite = "got"
				add("accept=ready", "", when, next)
				if next.Suite = ""; stopping {
					add("accept=cancel", "", when, next)
				}
			}
			if s.Before == "live" {
				next := s
				next.Before = domain.Fail
				add("before=fail", "", when, next)
				if next.Before = ""; stopping {
					add("before=cancel", "", when, next)
				}
			}
			if role := s.Check.Role; role != "" {
				done := s
				done.Check.Role, done.Check.version = "", version{}
				if stopping {
					add(role+"=cancel", "", when, done)
				}
				p := &done.Proofs[s.Check.Rev][s.Check.Ver]
				was := *p
				switch role {
				case domain.RoleAfter:
					for _, p.After = range []string{domain.Pass, domain.Fail} {
						add("after="+p.After, "", when, done)
					}
				case domain.RoleReview:
					done.Last = s.Check.version
					for _, r := range []string{revClean, revLight, revBreach, revHarm, revUnsure, revVague} {
						next := done
						kept := r
						switch {
						case r == revUnsure && s.Carry == "":
							continue // 確かめ直す前の指摘が無い
						case r == revUnsure && s.Carry == revHarm:
							kept = revUnsureHarm
						case r == revClean:
							next.Carry = ""
						case r == revLight || r == revBreach: // 直ったか分からないときの扱いは同じなので、分けて数えない
							next.Carry = revLight
						case r == revHarm:
							next.Carry = revHarm
						}
						next.Proofs[s.Check.Rev][s.Check.Ver] = proof{After: was.After, Review: kept}
						add("review="+r, "", when+s.Carry, next)
					}
				case domain.RoleJudge:
					for _, action := range []string{"now", "later", "unknown", "admit", "harm"} {
						if p.Call = "sv:" + action; action == "harm" {
							done.Carry = revHarm // SV が認めた害も、解消を確かめる対象になる
						}
						add("judge="+action, "", when+was.Review, done)
					}
				}
			}
			if s.Issue == domain.Done {
				add("withdraw", "409", "", s)
			}
			if s.Issue != domain.Running {
				return out
			}

			next, steps := s, []string{}
			for {
				to, step := rule.advance(next)
				if step == "" {
					break
				}
				next, steps = to, append(steps, step)
			}
			add("tick", "", strings.Join(steps, "+")+s.Ask, next)

			gone := s
			gone.Issue, gone.Ask = domain.Withdrawn, ""
			add("withdraw", "ok", s.Ask, gone)
			held, widened := s, s
			held.Paused, held.Breaks = true, s.Breaks+1
			widened.Ver, widened.Ask, widened.Breaks = s.Ver+1, "", s.Breaks+1
			mayHold, mayWiden := !s.Paused && s.Breaks < breaks, s.Ver < finishVers && s.Breaks < breaks
			if s.Paused {
				next = s
				next.Paused = false
				add("resume", "ok", s.Ask, next)
			}
			if mayHold {
				add("pause", "ok", s.Ask, held)
			}
			if mayWiden {
				add("scope", "ok", fmt.Sprint(s.Ask, s.live()), widened)
			}

			// 完了を決めた直後、記録する前に、利用者の操作が入る。
			if to, step := rule.advance(s); step == "complete" {
				finish := func(op string, changed finishing) {
					if changed.Issue != domain.Running {
						add(op, "", "", changed)
					} else if rule.recheck {
						changed.Ask = "stuck"
						add(op, "", "", changed)
					} else {
						to.Ver, to.Paused, to.Breaks = changed.Ver, changed.Paused, changed.Breaks
						add(op, "", "", to)
					}
				}
				finish("complete-during-withdraw", gone)
				if mayHold {
					finish("complete-during-pause", held)
				}
				if mayWiden {
					finish("complete-during-scope", widened)
				}
			}

			if s.Ask == "" {
				return out
			}
			class := fmt.Sprint(s.Ask, s.Paused, s.proof().Review)
			add("reject", "ok", class, gone)
			next = s
			next.Ask = ""
			for r := range next.Proofs { // 続けると答えれば、調べきれなかったレビューをやり直せる
				for v := range next.Proofs[r] {
					if p := &next.Proofs[r][v]; p.Review == revVague {
						p.Review = revRetry
					}
				}
			}
			if s.Ask == "finding" {
				next.proof().Call = "user:now"
				add("approve", "ok", class, next)
				next.proof().Call = "user:later"
				add("later", "ok", class, next)
				return out
			}
			if s.Ask == "risk" {
				accepted := next
				accepted.Accepted, accepted.Need = version{s.Rev, s.RunVer}, false
				add(domain.AnswerAccept, "ok", class, accepted)
			}
			next.Auto = 0
			add("approve", "ok", class, next)
			return out
		},
		Check: checkFinish}
}

const (
	propEnd     = "終わった課題は変わらない"
	propHeld    = "停止中や、未回答の判断がある間は完了しない"
	propVersion = "最後の提出版だけを、いまの範囲で完了にする"
	propProof   = "必須の証拠が、完了にする版といまの範囲について揃っている"
	propHarm    = "SV が認めた害や確かめられない指摘は、利用者が決めるまで残さない"
	propBreach  = "前の方針で始めた実行では、受入条件の違反も、利用者が決めるまで残さない"
	propFinding = "指摘を残して完了するのは、後で直すと決めたか、利用者が受け入れたとき"
	propRisk    = "残存リスクの受け入れは、最後に調べた版の、害の無い指摘に限る"
	propLimit   = "上限を超えて自動で直し続けない"
)

// checkFinish は、起きたことの記録（調べた結果と利用者の答え）だけから、完了と受け入れが正しいかを決める。
func checkFinish(from finishing, by modelcheck.Step[finishing]) string {
	to := by.Next
	p := to.Proofs[to.Rev][to.Ver]
	proved := to.Suite == "fixed" && to.Before == domain.Fail && p.After == domain.Pass
	acceptable := proved && p.Review == revLight && !admitted(p.Call) && to.Last == version{to.Rev, to.Ver}
	if from.Issue != domain.Running {
		if to.Issue != from.Issue || to.Final != from.Final || to.Risk != from.Risk {
			return propEnd
		}
		return ""
	}
	if to.Ask == "risk" && from.Ask != "risk" && (!acceptable || to.RunVer != to.Ver) {
		return propRisk
	}
	if from.Auto <= finishLimit && to.Auto > finishLimit && to.Ask == "" {
		return propLimit
	}
	if to.Issue != domain.Done {
		return ""
	}
	switch p.Review {
	case revClean, revLight, revBreach, revHarm, revUnsure, revUnsureHarm:
	default:
		proved = false
	}
	later := strings.HasSuffix(p.Call, ":later") || p.Call == "sv:admit"
	switch {
	case to.Paused || from.Ask != "" || to.Ask != "":
		return propHeld
	case to.Final != to.Rev || to.RunVer != to.Ver || to.Need:
		return propVersion
	case !proved:
		return propProof
	case (p.Call == "sv:harm" || (p.Review == revUnsure || p.Review == revUnsureHarm) && p.Call != "user:later") && !to.Risk:
		return propHarm
	case to.Strict && (p.Call == "sv:admit" || (p.Review == revBreach || p.Review == revHarm) && p.Call != "user:later") && !to.Risk:
		return propBreach
	case to.Risk && (!acceptable || to.Accepted != version{to.Rev, to.Ver}):
		return propRisk
	case p.Review != revClean && !later && !to.Risk:
		return propFinding
	}
	return ""
}

// ---- 業務規則との照合 ----

var mixed = []string{domain.TouchAcceptance, domain.TouchLoss}

// admits は、後で直すと答えながら SV が認めるもの。
var admits = map[string][]string{"admit": {domain.TouchAcceptance}, "harm": mixed}

func ruleOf(strict bool) string {
	if strict {
		return domain.JudgeStrict
	}
	return domain.JudgeBySV
}

// facts は、モデルの状態を、完了の規則に渡す事実にする。
func (s finishing) facts() domain.CompletionFacts {
	rev := func(n int) string { return fmt.Sprintf("rev-%d", n) }
	f := domain.CompletionFacts{Request: domain.Request{ID: "R", Status: domain.Adopted, Paused: s.Paused, Delegation: &domain.Delegation{Version: s.Ver}},
		Issue: domain.Issue{ID: "I", RunID: "E", Status: s.Issue}, Developer: domain.Attempt{ModelActual: "a", SessionID: "a"},
		Run: domain.Run{ID: "E", IssueID: "I", Status: domain.Running, Delegation: s.RunVer, Base: "base"}}
	if s.Issue != domain.Running {
		f.Run.Status = s.Issue
	}
	if s.Rev > 0 {
		f.Run.Revision, f.Run.Submissions = rev(s.Rev), []domain.Submission{{Revision: rev(s.Rev)}}
	}
	if s.Suite == "fixed" {
		f.Run.Suite = &domain.Suite{Hash: "s"}
	}
	if s.Before == domain.Fail {
		f.Evidence = append(f.Evidence, domain.Evidence{ID: "before", RunID: "E", Kind: domain.EvidenceBefore, Revision: "base", Suite: "s", Verdict: domain.Fail})
	}
	add := func(at version) {
		p := s.Proofs[at.Rev][at.Ver]
		e := domain.Evidence{RunID: "E", Revision: rev(at.Rev), Delegation: at.Ver}
		if p.After != "" {
			x := e
			x.ID, x.Kind, x.Suite, x.Verdict = fmt.Sprint("after", at), domain.EvidenceAfter, "s", p.After
			f.Evidence = append(f.Evidence, x)
		}
		if p.Review == "" {
			return
		}
		review := e
		review.ID, review.Kind, review.Model, review.SessionID, review.Verdict = fmt.Sprint("review", at), domain.EvidenceReview, "b", "b", domain.Found
		found := domain.Finding{ID: "F1", Title: "題", Condition: "条件", Impact: "影響"}
		switch p.Review {
		case revClean:
			review.Verdict = domain.Pass
		case revVague, revRetry:
			review.Verdict = domain.Unknown
		case revUnsure, revUnsureHarm:
			found.State = domain.Unknown
		}
		switch p.Review {
		case revBreach:
			found.Touches = []string{domain.TouchAcceptance}
		case revHarm, revUnsureHarm:
			found.Touches = mixed
		}
		if review.Verdict == domain.Found {
			review.Findings = []domain.Finding{found}
		}
		f.Evidence = append(f.Evidence, review)
		if by, action, ok := strings.Cut(p.Call, ":"); ok {
			j := e
			c := domain.Call{ID: "F1", Action: action, By: by, Reason: "理由", Rule: ruleOf(s.Strict)}
			if touches := admits[action]; touches != nil {
				c.Action, c.Touches = domain.ActLater, touches
			}
			j.ID, j.Kind, j.About, j.Calls = fmt.Sprint("judge", at), domain.EvidenceJudge, review.ID, []domain.Call{c}
			f.Evidence = append(f.Evidence, j)
		}
	}
	for r := range s.Proofs {
		for v := range s.Proofs[r] {
			if at := (version{r, v}); at != s.Last {
				add(at)
			}
		}
	}
	if s.Last != (version{}) {
		add(s.Last)
	}
	if s.Ask != "" {
		f.Open = []domain.Decision{{Status: domain.Open, IssueID: "I", RunID: "E"}}
	}
	if s.Accepted != (version{}) {
		at := s
		at.Rev, at.RunVer, at.Ver, at.Accepted, at.Ask, at.Issue, at.Last = s.Accepted.Rev, s.Accepted.Ver, s.Accepted.Ver, version{}, "", domain.Running, s.Accepted
		risks, _ := domain.ResidualRisks(at.facts())
		f.Run.Accepted = &domain.Acceptance{RunID: "E", Revision: rev(s.Accepted.Rev), Delegation: s.Accepted.Ver, Review: fmt.Sprint("review", s.Accepted), Judge: fmt.Sprint("judge", s.Accepted), Risks: risks, By: "user"}
	}
	return f
}

const openAsk = "未回答の判断がある"

// lacks は、完了にできる事実から、必須の条件を 1 つだけ欠く。進め方が先に止めるので操作だけでは着けない組み合わせでも、規則だけで断れることを確かめる。
var lacks = map[string]func(*domain.CompletionFacts){
	"変更前の結果が無い":       without(domain.EvidenceBefore),
	"受入テストの結果が無い":     without(domain.EvidenceAfter),
	"受入テストが不合格":       altered(domain.EvidenceAfter, func(e *domain.Evidence) { e.Verdict = domain.Fail }),
	"受入テストが判定不能":      altered(domain.EvidenceAfter, func(e *domain.Evidence) { e.Verdict = domain.Unknown }),
	"受入テストが別の版の結果":    altered(domain.EvidenceAfter, func(e *domain.Evidence) { e.Revision = "other" }),
	"受入テストが別の範囲の結果":   altered(domain.EvidenceAfter, func(e *domain.Evidence) { e.Delegation = 99 }),
	"別の受入テストの結果":      altered(domain.EvidenceAfter, func(e *domain.Evidence) { e.Suite = "other" }),
	"レビューが無い":         without(domain.EvidenceReview),
	"レビューが判定不能":       altered(domain.EvidenceReview, func(e *domain.Evidence) { e.Verdict = domain.Unknown }),
	"レビューが別の版の結果":     altered(domain.EvidenceReview, func(e *domain.Evidence) { e.Revision = "other" }),
	"レビューが別の範囲の結果":    altered(domain.EvidenceReview, func(e *domain.Evidence) { e.Delegation = 99 }),
	"開発担当と同じモデルのレビュー": altered(domain.EvidenceReview, func(e *domain.Evidence) { e.Model = "a" }),
	"開発担当と同じ会話のレビュー":  altered(domain.EvidenceReview, func(e *domain.Evidence) { e.SessionID = "a" }),
	"受入テストを固定していない":   func(f *domain.CompletionFacts) { f.Run.Suite = nil },
	"提出版が無い":          func(f *domain.CompletionFacts) { f.Run.Revision = "" },
	"実行が前の範囲のまま":      func(f *domain.CompletionFacts) { f.Request.Delegation = &domain.Delegation{Version: 99} },
	"終わった実行":          func(f *domain.CompletionFacts) { f.Run.Status = domain.Cancelled },
	openAsk: func(f *domain.CompletionFacts) {
		f.Open = []domain.Decision{{Status: domain.Open, IssueID: "I", RunID: "E"}}
	},
}

func without(kind string) func(*domain.CompletionFacts) {
	return func(f *domain.CompletionFacts) {
		f.Evidence = slices.DeleteFunc(f.Evidence, func(e domain.Evidence) bool { return e.Kind == kind })
	}
}

func altered(kind string, edit func(*domain.Evidence)) func(*domain.CompletionFacts) {
	return func(f *domain.CompletionFacts) {
		for i := range f.Evidence {
			if f.Evidence[i].Kind == kind {
				edit(&f.Evidence[i])
			}
		}
	}
}

// checkRules は、完了と受け入れの規則（domain）が、進め方のモデルと同じ答えを出すか比べる。
func checkRules(s finishing) error {
	fail := func(property, format string, args ...any) error {
		return fmt.Errorf("性質: %s\n"+format+"\n状態: %+v", append(append([]any{property}, args...), s)...)
	}
	_, step := rightFinish.advance(s)
	missing := domain.Missing(s.facts())
	if (len(missing) == 0) != (step == "complete") {
		return fail(propProof, "完了の規則がモデルと違う: 次の段 %q、足りないもの %q", step, missing)
	}
	if len(missing) == 0 {
		if name := overlooked(s, func(f domain.CompletionFacts) bool { return len(domain.Missing(f)) == 0 }); name != "" {
			return fail(propProof, "完了の規則が「%s」を見逃す", name)
		}
	}
	p := s.proof()
	want := s.Issue == domain.Running && s.RunVer == s.Ver && s.Rev > 0 && s.Suite == "fixed" && s.Before == domain.Fail && p.After == domain.Pass &&
		p.Review == revLight && strings.HasSuffix(p.Call, ":now") && s.Last == version{s.Rev, s.RunVer}
	f := s.facts()
	f.Open = nil // 受け入れの判断そのものは、答えたときには閉じている
	if _, blocks := domain.ResidualRisks(f); (len(blocks) == 0) != want {
		return fail(propRisk, "受け入れの規則がモデルと違う: 選べる %t、選べない理由 %q", want, blocks)
	}
	if want {
		if name := overlooked(s, offered); name != "" {
			return fail(propRisk, "受け入れの規則が「%s」を見逃す", name)
		}
	}
	return nil
}

func offered(f domain.CompletionFacts) bool {
	_, blocks := domain.ResidualRisks(f)
	return len(blocks) == 0
}

// overlooked は、条件を 1 つ欠いても accepts が認めてしまうものの名前。無ければ空。
func overlooked(s finishing, accepts func(domain.CompletionFacts) bool) string {
	for _, name := range slices.Sorted(maps.Keys(lacks)) {
		f := s.facts()
		if name != openAsk { // 受け入れの判断そのものは、答えたときには閉じている
			f.Open = nil
		}
		if lacks[name](&f); accepts(f) {
			return name
		}
	}
	return ""
}

// ---- 実装 ----

// finishSystem は、開発と受入テストの作成を始めたところまで進んだ本物の engine。Git は本物を使い、AI と検査は、起動だけして結果を代わりに置く。
type finishSystem struct {
	*Engine
	t             *testing.T
	work          *work.Service
	req, iss, run string
	edits         int
	ended         []func() error
}

// ownGit は、この試験の間だけ GIT_* を外す。フックなどから引き継いだ指定で、試験の外のリポジトリを変えないため。
func ownGit(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") {
			t.Setenv(k, "") // 終わったら元に戻す
			check(t, os.Unsetenv(k))
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// runGit は、ownGit の後に使う。
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func openFinishing(t *testing.T, dir, source string, create bool) *finishSystem {
	t.Helper()
	e := newModelEngine(t, dir, create)
	e.Git, e.Repo = &gitx.Git{Root: dir}, gitx.Repo{Name: mirror, Source: source}
	return &finishSystem{Engine: e, t: t, work: newService(e.Store)}
}

// finishStart は、開始版と作業場所を 1 度だけ用意し、操作列ごとにその写しから始める。
func finishStart(t *testing.T, strict bool) func(*testing.T) modelcheck.System[finishing] {
	t.Helper()
	ownGit(t)
	source, first := t.TempDir(), newModelDir(t)
	runGit(t, source, "init", "--quiet", "-b", "main")
	check(t, os.WriteFile(filepath.Join(source, "a.txt"), []byte("開始版\n"), 0o600))
	runGit(t, source, "add", ".")
	runGit(t, source, "commit", "--quiet", "-m", "開始版")
	check(t, os.MkdirAll(first, 0o700))
	x := openFinishing(t, first, source, true)
	methods := x.path("methods")
	check(t, method.Install(methods, true))
	m, err := method.Load(methods, "demo")
	check(t, err)
	m.Rework = finishLimit
	check(t, method.Save(methods, *m))
	check(t, x.Store.Write(func(t *store.Tx) error {
		return t.SetSettings(domain.Settings{Mode: "auto", Method: "demo", Branch: "main", AllowUnconfined: true})
	}))
	r, err := x.work.Do(work.Action{Action: "delegate", Title: "題"})
	check(t, err)
	check(t, x.start(r.IssueID))
	check(t, x.Store.Read(func(t *store.Tx) error {
		i, err := store.Get[domain.Issue](t, r.IssueID)
		x.run = i.RunID
		return err
	}))
	check(t, x.Store.Write(func(t *store.Tx) error { // 始まっている実行の方針は、記録した開発方法の版で決まる
		run, err := store.Get[domain.Run](t, x.run)
		if err != nil {
			return err
		}
		m, err := store.Get[domain.Method](t, run.MethodVersion)
		if err != nil {
			return err
		}
		m.Judge = ruleOf(strict)
		return store.Update(t, m)
	}))
	check(t, x.tick())
	check(t, x.Store.Close()) // 書き込みを 1 つのファイルにまとめてから写す
	return func(t *testing.T) modelcheck.System[finishing] {
		dir := newModelDir(t)
		check(t, os.CopyFS(dir, os.DirFS(first)))
		y := openFinishing(t, dir, source, false)
		y.req, y.iss, y.run = r.RequestID, r.IssueID, x.run
		return y
	}
}

// tick は、進めるものが無くなるまで管理側の確認を繰り返す。
func (x *finishSystem) tick() error {
	for range 30 {
		v, err := x.load(x.run)
		if err != nil || !v.run.Active() {
			return err
		}
		changed := x.Store.Changed()
		if err := x.develop(context.Background(), v); err != nil {
			return err
		}
		select {
		case <-changed:
		default:
			return nil
		}
	}
	return errors.New("確認を繰り返しても落ち着かない")
}

func (x *finishSystem) Do(op string) (string, error) {
	if role, result, ok := strings.Cut(op, "="); ok {
		return "", x.end(role, result)
	}
	if op == "tick" {
		return "", x.tick()
	}
	v, err := x.load(x.run)
	if err != nil {
		return "", err
	}
	name, racing := strings.CutPrefix(op, "complete-during-")
	a := work.Action{Action: name, ID: x.req}
	switch name {
	case "withdraw":
		a.ID = x.iss
	case "scope":
		words := fmt.Sprintf("除外 %d", v.req.Delegation.Version)
		a.Exclusions = &words
	case "approve", "later", "reject", domain.AnswerAccept:
		if v.ask() == nil {
			return "", errors.New("判断がありません")
		}
		a = work.Action{Action: "answer", ID: v.ask().ID, Answer: name}
	}
	got, err := reply(x.work.Do(a))
	if racing && err == nil { // 操作の前に読んだ状態で、完了の段を進める
		return "", x.develop(context.Background(), v)
	}
	return got, err
}

// end は、動いている処理の結果を置いて取り込む。
func (x *finishSystem) end(role, result string) error {
	v, err := x.load(x.run)
	if err != nil {
		return err
	}
	live := v.live()
	i := slices.IndexFunc(live, func(a domain.Attempt) bool { return a.Role == role })
	if i < 0 {
		return fmt.Errorf("%s は動いていない", role)
	}
	a, res := live[i], attempt.Result{Status: "exited", EndedAt: time.Now()}
	var out any
	switch {
	case result == "cancel":
		res.Status = "cancelled"
	case role == domain.RoleDevelop:
		out = map[string]any{"outcome": "submitted", "summary": "提出", "size": "S", "choices": []any{}, "unconfirmed": []any{}}
		err = x.edit(v, result)
	case role == domain.RoleAccept:
		out = map[string]any{"outcome": "ready", "command": []string{"true"}, "cases": []string{"例"}, "expect": "change", "summary": "受入テスト"}
		err = os.WriteFile(filepath.Join(x.path("work", x.run, fmt.Sprintf("accept-%d", a.Round)), "tests", "t.sh"), []byte("exit 1\n"), 0o600)
	case role == domain.RoleReview:
		out = x.review(v, result)
	case role == domain.RoleJudge:
		calls, touches, action := []map[string]any{}, []string{}, result
		if admits[result] != nil {
			touches, action = admits[result], domain.ActLater
		}
		for _, e := range v.evidence {
			if e.ID == a.About {
				for _, f := range e.Findings {
					calls = append(calls, map[string]any{"id": f.ID, "action": action, "touches": touches, "reason": "理由", "remaining": "影響", "size": "S", "same": ""})
				}
			}
		}
		out = map[string]any{"summary": "判断", "calls": calls}
	case result == domain.Fail:
		res.ExitCode = 1
	}
	if err != nil {
		return err
	}
	if out != nil {
		b, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(x.path("attempts", a.ID), "0.out"), b, 0o600); err != nil {
			return err
		}
	}
	x.ended = append(x.ended, func() error { return x.finish(v, a, res) })
	return x.finish(v, a, res)
}

// edit は、開発担当の代わりに作業場所を変える。new は新しい内容、same はいまの提出版のまま、back は最初の提出版に戻す。
func (x *finishSystem) edit(v *view, kind string) error {
	dir := x.path("work", x.run, "develop")
	switch kind {
	case "same":
		runGit(x.t, dir, "reset", "--quiet", "--hard", v.run.Revision)
	case "back":
		runGit(x.t, dir, "reset", "--quiet", "--hard", v.run.Submissions[0].Revision)
	default:
		x.edits++
		return os.WriteFile(filepath.Join(dir, "a.txt"), fmt.Appendf(nil, "変更 %d\n", x.edits), 0o600)
	}
	return nil
}

// review は、残っている指摘への答えと新しい指摘を、決めた結果になるように報告する。
func (x *finishSystem) review(v *view, result string) any {
	touches := []string{}
	switch result {
	case revBreach:
		touches = []string{domain.TouchAcceptance}
	case revHarm:
		touches = mixed
	}
	verdict, previous, found := domain.Fail, map[string]any{}, []map[string]any{}
	add := func() {
		found = append(found, map[string]any{"title": fmt.Sprintf("指摘 %d", len(v.evidence)), "where": "a.txt:1", "condition": "条件", "impact": "影響", "basis": "根拠", "acceptance": "", "touches": touches})
	}
	carried := domain.Carried(v.evidence)
	for _, f := range carried {
		state, harm := domain.StateResolved, []string{}
		switch {
		case result == revUnsure:
			state = domain.Unknown
		case result == revVague, result == revLight && len(f.Touches) == 0:
			state = domain.StateRemains
		case result == revHarm, result == revBreach && !slices.Contains(f.Touches, domain.TouchLoss):
			state, harm = domain.StateRemains, touches
		case result == revLight, result == revBreach:
			add() // 前の害は無くなり、より軽い問題が残った
		}
		previous[f.ID] = map[string]any{"state": state, "basis": "確かめた", "touches": harm}
	}
	switch {
	case result == revClean:
		verdict = domain.Pass
	case result == revVague:
		verdict = domain.Unknown
	case len(carried) == 0:
		add()
	}
	out := map[string]any{"verdict": verdict, "summary": "報告", "findings": found, "unconfirmed": []any{}}
	if len(carried) > 0 {
		out["previous"] = previous
	}
	return out
}

func (x *finishSystem) See(want finishing) (finishing, error) {
	if err := x.resend(); err != nil {
		return want, err
	}
	v, err := x.load(x.run)
	if err != nil {
		return want, err
	}
	r := v.run
	var revs []string
	for _, s := range r.Submissions {
		if !slices.Contains(revs, s.Revision) {
			revs = append(revs, s.Revision)
		}
	}
	rev := func(hash string) int { return slices.Index(revs, hash) + 1 }
	s := finishing{Strict: v.method.Judge != domain.JudgeBySV, Ver: v.req.Delegation.Version, RunVer: r.Delegation, Paused: v.req.Paused, Issue: v.issue.Status, Final: rev(v.issue.Revision), Risk: v.issue.Accepted != nil,
		Breaks: want.Breaks, Made: len(revs), Rev: rev(r.Revision), Need: r.Submitted <= r.Round, Auto: min(r.Rework-r.ReworkFloor, finishLimit+1)}
	if r.Suite != nil {
		s.Suite = "fixed"
	}
	if a := r.Accepted; a != nil {
		s.Accepted = version{rev(a.Revision), a.Delegation}
	}
	for _, a := range v.attempts {
		live := a.Status == domain.AttemptLive
		switch {
		case a.Role == domain.RoleDevelop && live:
			s.Dev = developing{State: "live", Ver: a.Delegation}
		case a.Role == domain.RoleDevelop && a.Status == domain.AttemptOK && a.Round == r.Round && s.Need:
			s.Dev = developing{State: "got", Kind: want.Dev.Kind, Ver: a.Delegation}
		case a.Role == domain.RoleAccept && r.Suite == nil:
			s.Suite = map[string]string{domain.AttemptLive: "live", domain.AttemptOK: "got"}[a.Status]
		case a.Role == domain.RoleBefore && live:
			s.Before = "live"
		case live && s.Check.Role != "":
			return s, fmt.Errorf("%s と %s が同時に動いている", s.Check.Role, a.Role)
		case live && a.Role != domain.RoleAccept:
			s.Check.Role, s.Check.version = a.Role, version{rev(a.Revision), a.Delegation}
			if err := x.checkedOut(a); err != nil {
				return s, err
			}
		}
	}
	for _, e := range v.evidence {
		if e.Kind == domain.EvidenceBefore {
			s.Before = e.Verdict
			continue
		}
		at := version{rev(e.Revision), e.Delegation}
		p := &s.Proofs[at.Rev][at.Ver]
		switch e.Kind {
		case domain.EvidenceAfter:
			p.After = e.Verdict
		case domain.EvidenceJudge:
			c := e.Calls[0]
			if p.Call = c.By + ":" + c.Action; p.Call == "sv:later" && len(c.Touches) > 0 {
				p.Call = map[bool]string{false: "sv:admit", true: "sv:harm"}[slices.Contains(c.Touches, domain.TouchLoss)]
			}
			if c.Rule != v.method.Judge {
				return s, fmt.Errorf("方針 %q の実行に、規則 %q を当てた", v.method.Judge, c.Rule)
			}
		case domain.EvidenceReview:
			s.Last = at
			*p = proof{After: p.After, Review: seenReview(v, e)}
		}
	}
	for _, f := range domain.Carried(v.evidence) {
		s.Carry = map[bool]string{false: revLight, true: revHarm}[slices.Contains(f.Touches, domain.TouchLoss)]
	}
	if p := s.Proofs[s.Final][s.Ver]; s.Issue == domain.Done { // 残した違反の報告は、完了の記録にも出る
		left := (p.Review == revBreach || p.Review == revHarm || p.Review == revUnsureHarm || p.Call == "sv:admit") && !s.Risk
		if n := len(v.issue.Breaches); left && n != 1 || p.Review == revClean && n != 0 {
			return s, fmt.Errorf("残した違反の記録が %d 件: %+v", n, p)
		}
	}
	if d := v.ask(); d != nil {
		s.Ask = d.Kind
		if slices.ContainsFunc(d.Options, func(o domain.Option) bool { return o.ID == domain.AnswerAccept }) {
			s.Ask = "risk"
		}
	}
	if len(v.open) > 1 {
		return s, fmt.Errorf("未回答の判断が %d 件ある", len(v.open))
	}
	return s.fade(), nil
}

// checkedOut は、起動した処理の作業場所が、調べるはずの版の写しか確かめる。
func (x *finishSystem) checkedOut(a domain.Attempt) error {
	var spec attempt.Spec
	b, err := os.ReadFile(filepath.Join(x.path("attempts", a.ID), "spec.json"))
	if err = errors.Join(err, json.Unmarshal(b, &spec)); err != nil {
		return err
	}
	head, err := os.ReadFile(filepath.Join(spec.Commands[0].Dir, ".git", "HEAD"))
	if got := strings.TrimSpace(string(head)); err != nil || got != a.Revision {
		return errors.Join(err, fmt.Errorf("%s は版 %s を調べるはずが、作業場所は %s", a.Role, short(a.Revision), short(got)))
	}
	return nil
}

func seenReview(v *view, e domain.Evidence) string {
	switch {
	case e.Verdict == domain.Pass:
		return revClean
	case e.Verdict == domain.Unknown && v.retried(e):
		return revRetry
	case e.Verdict == domain.Unknown:
		return revVague
	case len(e.Findings) != 1:
		return fmt.Sprintf("指摘 %d 件", len(e.Findings))
	}
	f := e.Findings[0]
	switch harm := slices.Contains(f.Touches, domain.TouchLoss); {
	case f.State == domain.Unknown && harm:
		return revUnsureHarm
	case f.State == domain.Unknown:
		return revUnsure
	case harm:
		return revHarm
	case len(f.Touches) > 0:
		return revBreach
	}
	return revLight
}

// resend は、終わった処理の知らせと、終わった判断への回答をもう一度送る。どの状態でも、記録を増やしたり変えたりしない。
func (x *finishSystem) resend() error {
	mark := func() (string, error) {
		v, err := x.load(x.run)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal([]any{v.req, v.issue, v.run, v.attempts, v.evidence, v.open})
		return string(b), err
	}
	before, err := mark()
	if err != nil {
		return err
	}
	for _, again := range x.ended {
		if err := again(); err != nil {
			return err
		}
	}
	var all []domain.Decision
	if err := x.Store.Read(func(t *store.Tx) (err error) { all, err = store.Under[domain.Decision](t, x.req); return err }); err != nil {
		return err
	}
	for _, d := range all {
		if d.Status != domain.Answered && d.Status != domain.Void {
			continue
		}
		for _, o := range d.Options {
			got, err := reply(x.work.Do(work.Action{Action: "answer", ID: d.ID, Answer: o.ID}))
			if want := map[bool]string{true: "already", false: "409"}[d.Status == domain.Answered && o.ID == d.Answer]; err != nil || got != want {
				return errors.Join(err, fmt.Errorf("終わった判断 %s に %s と答えた応答が %s（期待 %s）", d.ID, o.ID, got, want))
			}
		}
	}
	after, err := mark()
	if err == nil && after != before {
		err = fmt.Errorf("再送で記録が変わった\n前: %s\n後: %s", before, after)
	}
	return err
}

func finishRun(t *testing.T, revs, breaks int, strict bool) modelcheck.Run[finishing] {
	return modelcheck.Run[finishing]{Model: finishModel(revs, breaks, strict, rightFinish), Start: finishStart(t, strict), Rules: checkRules, Longest: 40}
}

func TestFinishModel(t *testing.T) {
	revs, breaks := 2, 1
	if modelcheck.Full() {
		breaks = 2
	}
	run := finishRun(t, revs, breaks, false)
	if modelcheck.Full() { // 作業場所の用意に時間がかかるので、遷移の種類ごとの照合は、頼まれたときだけ行う
		run.Key = modelcheck.ByClass[finishing]
	}
	done := func(ok func(finishing, proof) bool) func(finishing) bool {
		return func(s finishing) bool { return s.Issue == domain.Done && ok(s, s.Proofs[s.Final][s.Ver]) }
	}
	run.Goals = map[string]func(finishing) bool{
		"指摘なしで完了":                done(func(s finishing, p proof) bool { return p.Review == revClean && s.Final == 1 && s.Ver == 1 }),
		"差し戻した後の版で完了":            done(func(s finishing, p proof) bool { return p.Review == revClean && s.Final == 2 && s.Ver == 1 }),
		"SV が後で直すと決めて完了":         done(func(s finishing, p proof) bool { return p.Review == revLight && p.Call == "sv:later" }),
		"受入条件の違反を SV が認めて、残して完了": done(func(s finishing, p proof) bool { return p.Review == revBreach && p.Call == "sv:admit" }),
		"違反かの見解が違っても、残して完了":      done(func(s finishing, p proof) bool { return p.Review == revBreach && p.Call == "sv:later" }),
		"重い違反は開発に戻す": func(s finishing) bool {
			return s.proof().Review == revBreach && s.proof().Call == "sv:now" && s.Need && s.Ask == ""
		},
		"決められない違反は利用者に尋ねる": func(s finishing) bool {
			return s.proof().Review == revBreach && s.proof().Call == "sv:unknown" && s.Ask == "finding"
		},
		"害の見解が分かれ、違反だけを認めて完了": done(func(s finishing, p proof) bool { return p.Review == revHarm && p.Call == "sv:admit" }),
		"害の報告を SV が退けて完了":     done(func(s finishing, p proof) bool { return p.Review == revHarm && p.Call == "sv:later" }),
		"害の報告を利用者が決めて完了":      done(func(s finishing, p proof) bool { return p.Review == revHarm && p.Call == "user:later" }),
		"残存リスクを受け入れて完了":       done(func(s finishing, p proof) bool { return s.Risk }),
		"範囲を変えて、合わせ直した版で完了":   done(func(s finishing, p proof) bool { return s.Ver == 2 && s.Final == 2 }),
		"前の版に戻すと、受け入れを選べない": func(s finishing) bool {
			return s.Ask == "stuck" && s.Rev == 1 && s.Last.Rev == 2 && s.proof().Review == revLight && s.proof().Call != "" && s.Ver == 1
		},
		"害が残ると、受け入れを選べない": func(s finishing) bool {
			return s.Ask == "stuck" && s.proof().Review == revHarm && s.proof().Call == "sv:now"
		},
		"SV が害を認めると、後で直すと答えても開発に戻す": func(s finishing) bool { return s.proof().Call == "sv:harm" && s.Need && s.Ask == "" },
		"完了の直前に停止が入ると、完了にしない":       func(s finishing) bool { return s.Paused && s.Ask == "stuck" && s.proof().Review == revClean },
		"前の範囲で合格した版も、いまの範囲で調べ直す": func(s finishing) bool {
			return s.Check.Role == domain.RoleReview && s.Check.version == version{1, 2} && s.Proofs[1][1].Review == revClean
		},
		"前の範囲の合格が、範囲を変えた後に届く": func(s finishing) bool {
			return s.Ver == 2 && s.Last == version{1, 1} && s.Proofs[1][1].Review == revClean && s.Issue == domain.Running
		},
	}
	g := run.Test(t)
	if g == nil {
		return
	}
	// 待ち続けるだけの行き止まりが無い。提出版の数を使い切って直せなくなるのは、探索の上限によるもの。
	for _, s := range g.Stranded(func(s finishing) bool { return s.Issue != domain.Running }) {
		t.Fatalf("終われない状態: %+v\n操作列: %s", s, strings.Join(g.Reach(func(x finishing) bool { return x == s }), " "))
	}
	stuck := g.Stranded(func(s finishing) bool { return s.Issue != domain.Running && s.Issue != domain.Withdrawn })
	for _, s := range stuck {
		if s.Issue == domain.Running && s.Made < revs {
			t.Fatalf("取り下げるほかに進めない状態: %+v\n操作列: %s", s, strings.Join(g.Reach(func(x finishing) bool { return x == s }), " "))
		}
	}
}

// 前の方針で始めた実行は、受入条件の違反も、これまでどおり SV だけでは残さない。
func TestFinishModelStrict(t *testing.T) {
	run := finishRun(t, 2, 1, true)
	breach := func(call string, ok func(finishing) bool) func(finishing) bool {
		return func(s finishing) bool { return s.proof().Review == revBreach && s.proof().Call == call && ok(s) }
	}
	run.Goals = map[string]func(finishing) bool{
		"違反を認めると、後で直すと答えても開発に戻す": breach("sv:admit", func(s finishing) bool { return s.Need && s.Ask == "" }),
		"見解が違えば利用者に尋ねる":          breach("sv:later", func(s finishing) bool { return s.Ask == "finding" }),
		"利用者が決めて完了":              breach("user:later", func(s finishing) bool { return s.Issue == domain.Done }),
	}
	run.Test(t)
}

// 照合で見つけた誤りの操作列。範囲の変更でレビューを止めた後、次の提出版のレビューが前の作業場所を使い、
// 新しい版では始められず、前の版に戻すと別の版を調べていた。
func TestStoppedReviewDoesNotLendItsPlace(t *testing.T) {
	run := finishRun(t, 2, 1, false)
	first := "develop=new accept=ready tick before=fail tick after=pass tick"
	for name, ops := range map[string]string{
		"新しい版":   first + " scope review=cancel tick develop=new tick after=pass tick",
		"前の版に戻す": first + " review=light tick judge=now tick develop=new tick after=pass tick scope review=cancel tick develop=back tick after=pass tick",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := run.Replay(run.Start(t), strings.Fields(ops)); err != nil {
				t.Errorf("%v\n%s", err, modelcheck.Command("TestFinishModel", strings.Fields(ops)))
			}
		})
	}
}

// 別のリポジトリを指す GIT_* を引き継いでも、試験はそのリポジトリを変えない。
func TestFinishModelKeepsToItsOwnRepository(t *testing.T) {
	outer := t.TempDir()
	t.Run("外のリポジトリを作る", func(t *testing.T) {
		ownGit(t)
		runGit(t, outer, "init", "--quiet", "-b", "main")
		check(t, os.WriteFile(filepath.Join(outer, "mine.txt"), []byte("外\n"), 0o600))
		runGit(t, outer, "add", ".")
		runGit(t, outer, "commit", "--quiet", "-m", "外")
		check(t, os.WriteFile(filepath.Join(outer, "mine.txt"), []byte("ステージ済み\n"), 0o600))
		runGit(t, outer, "add", ".")
	})
	files := func() map[string]string {
		out := map[string]string{}
		check(t, filepath.WalkDir(outer, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			out[path] = string(b)
			return err
		}))
		return out
	}
	before := files()
	git := filepath.Join(outer, ".git")
	for name, env := range map[string]map[string]string{
		"インデックス":     {"GIT_INDEX_FILE": filepath.Join(git, "index")},
		"リポジトリと作業場所": {"GIT_DIR": git, "GIT_WORK_TREE": outer, "GIT_OBJECT_DIRECTORY": filepath.Join(git, "objects")},
		"設定での指定": {"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "core.worktree", "GIT_CONFIG_VALUE_0": outer,
			"GIT_CONFIG_PARAMETERS": "'core.worktree'='" + outer + "'"},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			run := finishRun(t, 2, 1, false)
			if err := run.Replay(run.Start(t), strings.Fields("develop=new accept=ready tick before=fail tick after=pass tick review=light tick judge=now tick develop=same tick")); err != nil {
				t.Error(err)
			}
			if !maps.Equal(files(), before) {
				t.Fatal("試験の外のリポジトリが変わった")
			}
		})
	}
}

// 提出版を 3 つまでに広げ、モデルの性質と業務規則との一致だけを確かめる。実装は動かさない。
func TestFinishModelWide(t *testing.T) {
	if !modelcheck.Full() {
		t.Skip("MODEL_FULL=1 で動く")
	}
	modelcheck.Run[finishing]{Model: finishModel(finishRevs, 1, false, rightFinish), Rules: checkRules}.Test(t)
}

func TestFinishModelCatchesWrongRules(t *testing.T) {
	wrong := func(edit func(*finishRules), breaks string) modelcheck.Wrong[finishing] {
		r := rightFinish
		edit(&r)
		return modelcheck.Wrong[finishing]{Model: finishModel(2, 1, false, r), Breaks: breaks}
	}
	all := map[string]modelcheck.Wrong[finishing]{
		"範囲を変える前の証拠を使う": wrong(func(r *finishRules) {
			r.proof = func(s finishing) proof {
				p, old := *s.proof(), s.Proofs[s.Rev][1]
				return proof{cmp.Or(p.After, old.After), cmp.Or(p.Review, old.Review), cmp.Or(p.Call, old.Call)}
			}
		}, propProof),
		"前の提出版の受入テストを使う": wrong(func(r *finishRules) {
			r.proof = func(s finishing) proof {
				p := *s.proof()
				if s.Rev > 1 {
					p.After = cmp.Or(p.After, s.Proofs[s.Rev-1][s.RunVer].After)
				}
				return p
			}
		}, propProof),
		"調べきれないレビューを合格とみなす": wrong(func(r *finishRules) {
			r.proof = func(s finishing) proof {
				p := *s.proof()
				if p.Review == revVague {
					p.Review = revClean
				}
				return p
			}
		}, propProof),
		"未確認の指摘を SV だけで先送りする": wrong(func(r *finishRules) {
			r.settle = func(p proof, strict bool) string {
				return rightFinish.settle(proof{Review: revLight, Call: p.Call}, strict)
			}
		}, propHarm),
		"SV が認めた害を SV だけで先送りする": wrong(func(r *finishRules) {
			r.settle = func(p proof, strict bool) string {
				if p.Call == "sv:harm" {
					return "later"
				}
				return rightFinish.settle(p, strict)
			}
		}, propHarm),
		"害が残る版でも受け入れを選べる": wrong(func(r *finishRules) { r.offer = func(finishing) bool { return true } }, propRisk),
		"後の版のレビューを見ずに受け入れる": wrong(func(r *finishRules) {
			r.offer = func(s finishing) bool { return s.proof().Review == revLight && !admitted(s.proof().Call) }
		}, propRisk),
		"前の版の受け入れを使い回す": wrong(func(r *finishRules) {
			r.accepted = func(s finishing) bool { return s.Accepted != version{} && s.proof().Call != "" }
		}, propRisk),
		"完了の直前に照合し直さない": wrong(func(r *finishRules) { r.recheck = false }, propHeld),
		"上限を超えて自動で直す":   wrong(func(r *finishRules) { r.limit++ }, propLimit),
	}
	for name, w := range all {
		w.Slow = name != "前の提出版の受入テストを使う" && name != "害が残る版でも受け入れを選べる" && name != "完了の直前に照合し直さない"
		all[name] = w
	}
	finishRun(t, 2, 1, false).Catches(t, all)
}

func TestFinishModelStrictCatchesWrongRules(t *testing.T) {
	r := rightFinish
	r.settle = func(p proof, _ bool) string { return rightFinish.settle(p, false) }
	finishRun(t, 2, 1, true).Catches(t, map[string]modelcheck.Wrong[finishing]{
		"前の方針の実行に、いまの規則を当てる": {Model: finishModel(2, 1, true, r), Breaks: propBreach}})
}

// 実装そのものに誤りを入れて、上の照合が気づくか確かめる。
func TestModelsCatchWrongImplementation(t *testing.T) {
	const rules, attempts, answers = "../domain/rules.go", "attempts.go", "../work/decision.go"
	modelcheck.CatchMutants(t, map[string]modelcheck.Mutant{
		"前の範囲での承認を使い回す": {File: rules, From: "i.Approved != r.Delegation.Version", To: "i.Approved == 0",
			Test: "TestStartModel", Breaks: "利用者がいまの範囲で認めるまで始めない"},
		"範囲が変わる前の判断への回答を受ける": {File: rules, From: "	if r.Delegation != nil && d.Delegation != r.Delegation.Version && d.Status != Kept {", To: "	if false {",
			Test: "TestStartModel", Breaks: "範囲が変わる前の判断への回答は受けない"},
		"範囲を変えても、前の判断を取り消さない": {File: "../work/work.go", From: "case changed || q.Kind == domain.AskLimit:", To: "case q.Kind == domain.AskLimit:",
			Test: "TestStartModel", Breaks: ""},
		"取り消した判断への回答を受ける": {File: rules, From: "	case Void:\n		return false, fmt.Errorf(\"%w（%s）\", ErrClosed, d.VoidReason)\n	}\n", To: "	}\n	r.Delegation = nil\n",
			Test: "TestStartModel", Breaks: "終わった判断は変わらない"},
		"起動の直前に照合し直さない": {File: attempts, From: "if refused, limited = now.mayLaunch(); refused != \"\" {", To: "if false {",
			Test: "TestLaunchModel", Breaks: "停止中や取り下げた後は始めない"},
		"読んだ後に合わせ直した範囲を見直さない": {File: attempts, From: "if stale = now.run.Delegation != v.run.Delegation || !now.run.Active(); stale {", To: "if stale {",
			Test: "TestLaunchModel", Breaks: "前の範囲で読んだ依頼では始めない"},
		"3 つ目の範囲でだけ、前の承認を使い回す": {File: rules, From: "i.Approved != r.Delegation.Version", To: "i.Approved != r.Delegation.Version && (i.Approved == 0 || r.Delegation.Version < 3)",
			Test: "TestStartModel", Breaks: "利用者がいまの範囲で認めるまで始めない", Full: true},
		"独立レビューの合格を求めない": {File: rules, From: "e == nil || (e.Verdict != Pass && e.Verdict != Found) {\n		add(\"提出版の独立レビューの合格\")\n	} else {", To: "false {\n	} else if e != nil {",
			Test: "TestFinishModel", Breaks: propProof},
		"動いている処理を見ずに始める": {File: attempts, From: "if x.Status == domain.AttemptLive || (x.Round", To: "if (x.Round",
			Test: "TestLaunchModel", Breaks: "同じ処理を二重に始めない"},
		"測れない使用量をゼロとみなす": {File: rules, From: "return \"使用量を計測できない処理があり、トークンの上限を守れるか確かめられません\", true", To: "continue",
			Test: "TestLaunchModel", Breaks: "守れるか分からない上限を超えて始めない"},
		"前の範囲の証拠を使う": {File: rules, From: "if kind != EvidenceBefore && e.Delegation != r.Delegation {", To: "if false {",
			Test: "TestFinishModel", Breaks: propProof},
		"完了の直前に照合し直さない": {File: "develop.go", From: "len(missing) > 0 {", To: "len(missing) > 99 {",
			Test: "TestFinishModel", Breaks: propHeld},
		"受入テストの合格を求めない": {File: rules, From: "if e := Find(f.Evidence, r, EvidenceAfter); e == nil || e.Verdict != Pass {", To: "if false {",
			Test: "TestFinishModel", Breaks: propProof},
		"SV が認めた害を SV だけで先送りする": {File: "../domain/findings.go", From: "	if len(c.Touches) > 0 {\n		return ActNow", To: "	if false {\n		return ActNow",
			Test: "TestFinishModel", Breaks: propHarm},
		// 再レビューの未確認を飛ばすと、状態遷移より先に checkRules が完了の証拠不足を検出する。
		"未確認の指摘を SV だけで先送りする": {File: "../domain/findings.go", From: "if f.State == Unknown { // 前に", To: "if false { // 前に",
			Test: "TestFinishModel", Breaks: propProof},
		"見解の相違で解消を確かめられない問題も通す": {File: "../domain/findings.go", From: "f.State != Unknown && c.By", To: "c.By",
			Test: "TestFinishModel", Breaks: propProof},
		"前の方針の実行に、いまの規則を当てる": {File: "../domain/findings.go", From: "if (c.Rule == JudgeBySV || c.Rule == JudgeAcceptance) && f.Probe", To: "if f.Probe",
			Test: "TestFinishModelStrict", Breaks: propBreach},
		"害が残る版でも受け入れを選べる": {File: "../domain/risk.go", From: "if confirmed != \"\" {", To: "if false {",
			Test: "TestFinishModel", Breaks: propRisk},
		"後の版のレビューを見ずに受け入れる": {File: "../domain/risk.go", From: "last.ID != review.ID {", To: "false && last.ID != review.ID {",
			Test: "TestFinishModel", Breaks: propRisk},
		"レビューの作業場所を版で分けない": {File: "verify.go", From: "if x.Role == domain.RoleReview && (x.Revision", To: "if false && (x.Revision",
			Test: "TestStoppedReviewDoesNotLendItsPlace", Breaks: ""},
		"受け入れの回答で、差し戻しの回数を数え直す": {File: answers, From: "		run.ReworkFloor = before.ReworkFloor // 直し続けることは認めていない\n", To: "",
			Test: "TestFinishModel", Breaks: ""},
	})
}
