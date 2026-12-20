package core

// 取り込み元の Issue がある課題の計画が一部だけ（partial）のとき、計画を登録せずに「分けますか」とオーナーに聞く
// （docs/features/partial-source-issue-scope.md の S3「計画が一部だけなら、承認へ進めずに聞く」「回答の後」）。実ストアで確かめる。
// 受入基準（AC-<8 桁>）は各試験の注釈に書く。

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

const (
	planSplitQ1 = "区切り 2「Q-SECOND-SLICE」: 通知の経路を足す"
	planSplitQ2 = "区切り 3「Q-THIRD-SLICE」: 画面の表示を直す"
)

// partialPlan は、最初の区切りだけを扱う（partial）計画に直す mut。question に残りの区切りを 2 件書く。
func partialPlan(mut func(m map[string]any)) func(m map[string]any) {
	return func(m map[string]any) {
		srcTasks(m, "")
		m["source_issue_scope"] = "partial"
		m["question"] = "この計画は区切り 1 だけを扱います。\n" + planSplitQ1 + "\n" + planSplitQ2
		if mut != nil {
			mut(m)
		}
	}
}

func wholePlan(mut func(m map[string]any)) func(m map[string]any) {
	return func(m map[string]any) {
		srcTasks(m, "")
		m["source_issue_scope"] = "whole"
		if mut != nil {
			mut(m)
		}
	}
}

// planVersions は課題の計画の版の数。
func planVersions(t *testing.T, s *Store, id string) int {
	t.Helper()
	cid, _ := parseChallengeID(id)
	var n int
	readForTest(t, s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM task_plan WHERE challenge_id = ?`, cid).Scan(&n)
	})
	return n
}

func countAll(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	readForTest(t, s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
	})
	return n
}

// planSplitHolds は課題の、理由が plan_split の保留（作った順）。理由は保留の行の値。
func planSplitHolds(t *testing.T, s *Store, id string) []Hold {
	t.Helper()
	cid, _ := parseChallengeID(id)
	var ids []int64
	readForTest(t, s, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM hold WHERE challenge_id = ? AND reason = ? ORDER BY id`, cid, string(holdReasonPlanSplit))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n int64
			if err := rows.Scan(&n); err != nil {
				return err
			}
			ids = append(ids, n)
		}
		return rows.Err()
	})
	var out []Hold
	for _, h := range holdsOf(t, s, id) {
		for _, n := range ids {
			if h.HoldID == formatHoldID(n) {
				out = append(out, h)
			}
		}
	}
	return out
}

func answerPlanSplit(t *testing.T, s *Store, id, option string) {
	t.Helper()
	prev, err := s.PrepareAnswerHold(context.Background(), id, "", "", option, false)
	if err != nil {
		t.Fatalf("PrepareAnswerHold(%s): %v", option, err)
	}
	if _, _, err := s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, ExpectedVersion: prev.Version, Option: option},
		verifiedAttestationForTest(t, id)); err != nil {
		t.Fatalf("ExecuteAnswer(%s): %v", option, err)
	}
}

// AC-aec55a39・AC-d8763bb0・AC-8b1e30f4・AC-a52bb340・AC-28e3d6cb・AC-0bb79db3: 取り込み元の Issue がある課題の partial の計画（大きさ S・M・L、
// 受け持たない基準の有る・無し）は登録されず、分けるかの問い（question の文・選択肢 2 つ・理由 plan_split・止まり方なし）でオーナー待ちになり、
// 課題も Issue も増えない。
func TestPlanSplit_PartialWithASourceAsksInsteadOfRegisteringAPlan(t *testing.T) {
	t.Parallel()
	for _, size := range []string{"S", "M", "L"} {
		t.Run("size "+size, func(t *testing.T) {
			t.Parallel()
			f := newChildPlanFix(t)
			challenges, issues := countAll(t, f.s, "challenge"), countAll(t, f.s, "challenge_issue")
			_, item := f.plan(t, partialPlan(func(m map[string]any) {
				m["size"] = size
				if size != "S" {
					m["expected"] = []any{map[string]any{"kind": "behavior", "scene": "場面", "before": "前", "after": "後"}}
				}
			}))
			if item.Status == nil || *item.Status != string(StatusAwaitingHuman) {
				t.Fatalf("item = %+v, want the challenge to be awaiting_human (AC-aec55a39)", item)
			}
			if n := planVersions(t, f.s, f.ch.ID); n != 0 {
				t.Errorf("plan versions = %d, want 0 (a partial plan is not registered)", n)
			}
			hs := planSplitHolds(t, f.s, f.ch.ID)
			if len(hs) != 1 || !hs[0].Open() {
				t.Fatalf("plan_split holds = %+v, want exactly one open", hs)
			}
			h := hs[0]
			for _, w := range []string{PlanSplitHoldPreamble, planSplitQ1, planSplitQ2} {
				if !strings.Contains(h.Question, w) {
					t.Errorf("question lacks %q (AC-d8763bb0):\n%s", w, h.Question)
				}
			}
			if len(h.Options) != 2 || h.Options[0].ID != "split" || h.Options[0].Label != "分ける" ||
				h.Options[1].ID != "keep_whole" || h.Options[1].Label != "分けずに全部をこの課題で扱う" {
				t.Errorf("options = %+v, want split・keep_whole (AC-8b1e30f4)", h.Options)
			}
			if !h.OptionRequired {
				t.Errorf("option_required = false, want an answer without an option to be refused")
			}
			if h.StopKind != "" || h.SupervisorState != "" {
				t.Errorf("stop_kind = %q, supervisor_state = %q, want both empty so the supervisor is never called (AC-a52bb340)", h.StopKind, h.SupervisorState)
			}
			if got := countAll(t, f.s, "challenge"); got != challenges {
				t.Errorf("challenges = %d, want %d (AC-28e3d6cb)", got, challenges)
			}
			if got := countAll(t, f.s, "challenge_issue"); got != issues {
				t.Errorf("challenge_issue rows = %d, want %d (AC-0bb79db3)", got, issues)
			}
		})
	}
}

// AC-576c232b・AC-8cb6a6e6: 範囲が全部の計画と、取り込み元の対応が無い課題の計画は、分けるかを聞かれずに承認待ちになる。
func TestPlanSplit_WholeAndNoSourceAreNotAsked(t *testing.T) {
	t.Parallel()
	t.Run("whole", func(t *testing.T) {
		t.Parallel()
		f := newChildPlanFix(t)
		_, item := f.plan(t, wholePlan(nil))
		if item.Outcome != "plan" || item.Status == nil || *item.Status != string(StatusAwaitingPlanApproval) {
			t.Fatalf("item = %+v, want a plan awaiting approval", item)
		}
		if hs := planSplitHolds(t, f.s, f.ch.ID); len(hs) != 0 {
			t.Errorf("plan_split holds = %+v, want none", hs)
		}
	})
	t.Run("null", func(t *testing.T) {
		t.Parallel()
		f := newChildPlanFix(t)
		_, item := f.plan(t, wholePlan(func(m map[string]any) { m["source_issue_scope"] = nil }))
		if item.Outcome != "plan" || len(planSplitHolds(t, f.s, f.ch.ID)) != 0 {
			t.Fatalf("item = %+v, want a plan and no question", item)
		}
	})
	t.Run("no source", func(t *testing.T) {
		t.Parallel()
		f := newJ2Fixture(t)
		ch := f.newClassified(t, "no source", "P1")
		res, err := f.run(t, succeededInvoker(j2OutputFor(false, func(m map[string]any) { m["source_issue_scope"] = "partial" })), idPtr(ch.ID))
		if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
			t.Fatalf("plan: %v %+v", err, res)
		}
		if hs := planSplitHolds(t, f.s, ch.ID); len(hs) != 0 {
			t.Errorf("plan_split holds = %+v, want none for a challenge without a source", hs)
		}
		if planVersions(t, f.s, ch.ID) != 1 {
			t.Errorf("plan versions = %d, want 1", planVersions(t, f.s, ch.ID))
		}
	})
}

// AC-51522019: 取り込み元の Issue がある課題の partial で question が無い・空・空白だけの出力は、不正になる。対応が無い課題では不正にならない。
func TestPlanSplit_PartialNeedsAQuestion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		q    any
		omit bool
	}{{"省略", nil, true}, {"null", nil, false}, {"空文字", "", false}, {"空白だけ", " \n\t ", false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vc := j2TestContext(t, true)
			vc.CheckCriteria = true
			out := j2PlanOutput(partialPlan(func(m map[string]any) {
				if tc.omit {
					delete(m, "question")
				} else {
					m["question"] = tc.q
				}
			}))
			if _, reason := validateJ2OutputReason(out, vc); !strings.Contains(reason, "question") {
				t.Fatalf("reason = %q, want it to say question is needed", reason)
			}
			// 実ストアでも、保留も計画もできず出力の不正になる。
			f := newChildPlanFix(t)
			_, item := f.plan(t, partialPlan(func(m map[string]any) {
				if tc.omit {
					delete(m, "question")
				} else {
					m["question"] = tc.q
				}
			}))
			if item.Result != RunResultInvalidOutput || len(planSplitHolds(t, f.s, f.ch.ID)) != 0 || planVersions(t, f.s, f.ch.ID) != 0 {
				t.Errorf("item = %+v, want invalid_output with no hold and no plan", item)
			}
		})
	}
	t.Run("対応が無い課題", func(t *testing.T) {
		t.Parallel()
		vc := j2TestContext(t, false)
		vc.CheckCriteria = true
		if _, reason := validateJ2OutputReason(j2PlanOutput(forSource(false, func(m map[string]any) { m["source_issue_scope"] = "partial" })), vc); reason != "" {
			t.Fatalf("reason = %q, want valid", reason)
		}
	})
}

// 画面の回答の口（経路 ui）: 判断点の出力から実際に作られた保留の行で、「分ける」は断られ、「分けずに全部をこの課題で扱う」は受け付けられる。
// 分類のときの分けるかの保留の split は、ボタンで選べるまま。
// AC-0a7d0d7f・AC-f5cbfdb0
func TestPlanSplit_TheScreenRefusesSplitAndAcceptsKeepWhole(t *testing.T) {
	t.Parallel()
	f := newChildPlanFix(t)
	f.plan(t, partialPlan(nil))
	h := planSplitHolds(t, f.s, f.ch.ID)[0]
	if _, _, err := uiAnswerHold(t, f.s, f.ch.ID, h, "split", "", false); !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("screen answer split: err = %v, want ErrVerificationRejected", err)
	}
	wantOpenHold(t, f.s, f.ch.ID, len(holdsOf(t, f.s, f.ch.ID))-1)
	ch, _, err := uiAnswerHold(t, f.s, f.ch.ID, h, "keep_whole", "", false)
	if err != nil {
		t.Fatalf("screen answer keep_whole: %v", err)
	}
	if ch.Status != StatusClassified {
		t.Errorf("status = %s, want classified so the next cycle makes the plan again (AC-f5cbfdb0)", ch.Status)
	}
	if got := f.detail(t, f.ch.ID); got.Status != StatusClassified {
		t.Errorf("stored status = %s, want classified", got.Status)
	}
}

func TestPlanSplit_ButtonRuleKeepsTheOldSliceSplitHold(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		reason holdReason
		option string
		want   bool
	}{
		{holdReasonPlanSplit, "split", false},
		{holdReasonPlanSplit, "keep_whole", true},
		{holdReasonNone, sliceSplitOptionSplit, true},
		{holdReasonNone, sliceSplitOptionSingle, true},
	} {
		if got := holdOptionButtonOK(c.reason, c.option); got != c.want {
			t.Errorf("holdOptionButtonOK(%q, %q) = %v, want %v", c.reason, c.option, got, c.want)
		}
	}
	if !holdReasonPlanSplit.persisted() {
		t.Error("plan_split must be written to the hold row")
	}
}

// 識別の無い回答は受けない（選択肢が要る）。
func TestPlanSplit_AnAnswerWithoutAnOptionIsRefused(t *testing.T) {
	t.Parallel()
	f := newChildPlanFix(t)
	f.plan(t, partialPlan(nil))
	if _, err := f.s.PrepareAnswerHold(context.Background(), f.ch.ID, "", "自由記述", "", false); err == nil {
		t.Fatal("PrepareAnswerHold without an option succeeded, want it refused")
	}
}

// planSplitHoldRecord は判断点の入力の区画「保留の記録」の本文。
func planSplitHoldRecord(t *testing.T, launched JudgmentLaunchInput) string {
	t.Helper()
	sec, ok := sectionByLabel(launched.Sections, labelHoldRecord)
	if !ok {
		t.Fatalf("the J2 input has no section %q", labelHoldRecord)
	}
	return sec.Content
}

// answerLines は区画の「回答: 」で始まる行の、「回答: 」より後ろ（問いの固定の文や選択肢の一覧に含まれる語では当たらないようにする）。
func answerLines(section string) []string {
	var out []string
	for _, l := range strings.Split(section, "\n") {
		if rest, ok := strings.CutPrefix(l, "回答: "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// AC-f5cbfdb0・AC-4f70e4b7: 回答の後、計画が作り直される（判断点の入力の区画「保留の記録」に、問いと選んだ選択肢の回答が入る）。
// 作り直した計画がまた partial なら、承認待ちにならず、もう一度聞かれる。
func TestPlanSplit_AfterAnAnswerAPartialPlanIsAskedAgain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ opt, label, other string }{
		{"split", "分ける", "分けずに全部をこの課題で扱う"},
		{"keep_whole", "分けずに全部をこの課題で扱う", "分ける"},
	} {
		t.Run(tc.opt, func(t *testing.T) {
			t.Parallel()
			f := newChildPlanFix(t)
			f.plan(t, partialPlan(nil))
			// 回答の前の入力には、回答が入らない（未回答の保留は区画に出ないか、回答が「(未回答)」）。
			answerPlanSplit(t, f.s, f.ch.ID, tc.opt)
			launched, item := f.plan(t, partialPlan(nil))
			sec := planSplitHoldRecord(t, launched)
			if !strings.Contains(sec, "問い: "+PlanSplitHoldPreamble) || !strings.Contains(sec, planSplitQ1) {
				t.Errorf("the hold record lacks the question:\n%s", sec)
			}
			answers := answerLines(sec)
			if len(answers) != 1 || answers[0] != tc.label || strings.Contains(answers[0], tc.other) {
				t.Errorf("answers in the hold record = %q, want exactly [%q]", answers, tc.label)
			}
			if item.Status == nil || *item.Status != string(StatusAwaitingHuman) || planVersions(t, f.s, f.ch.ID) != 0 {
				t.Fatalf("item = %+v, want awaiting_human and no plan (AC-4f70e4b7)", item)
			}
			if hs := planSplitHolds(t, f.s, f.ch.ID); len(hs) != 2 || !hs[1].Open() {
				t.Fatalf("plan_split holds = %+v, want 2 with the second open", hs)
			}
		})
	}
}

// AC-eb9ccafc・AC-9a64862e: 大きさ M・L で partial かつ予想も空なら、予想ではなく分けるかが先に聞かれる。答えた後の whole の計画の予想が空なら、予想について聞かれる。
func TestPlanSplit_IsAskedBeforeAnEmptyExpectation(t *testing.T) {
	t.Parallel()
	for _, size := range []string{"M", "L"} {
		t.Run("size "+size, func(t *testing.T) {
			t.Parallel()
			f := newChildPlanFix(t)
			f.plan(t, partialPlan(func(m map[string]any) { m["size"], m["expected"] = size, nil }))
			hs := planSplitHolds(t, f.s, f.ch.ID)
			if len(hs) != 1 || strings.Contains(hs[0].Question, ExpectedEmptyHoldPreamble) {
				t.Fatalf("holds = %+v, want only the split question (no expectation question)", hs)
			}
			for _, h := range holdsOf(t, f.s, f.ch.ID) {
				if strings.Contains(h.Question, ExpectedEmptyHoldPreamble) {
					t.Errorf("an expectation question was made: %s", h.Question)
				}
			}
			answerPlanSplit(t, f.s, f.ch.ID, "keep_whole")
			_, item := f.plan(t, wholePlan(func(m map[string]any) { m["size"], m["expected"] = size, nil }))
			if item.Status == nil || *item.Status != string(StatusAwaitingHuman) || planVersions(t, f.s, f.ch.ID) != 0 {
				t.Fatalf("item = %+v, want the expectation question and no plan", item)
			}
			var found bool
			for _, h := range holdsOf(t, f.s, f.ch.ID) {
				if strings.Contains(h.Question, ExpectedEmptyHoldPreamble) && h.Open() {
					found = true
				}
			}
			if !found {
				t.Error("no open expectation question after the whole plan with an empty expectation")
			}
		})
	}
}

// AC-71f176b2・AC-7c7cda61: 受け持たない基準がある whole の計画は、「分ける」と答えた課題でだけ通る（「分けずに全部」と答えた課題・聞かれていない課題では不正）。
func TestPlanSplit_DeferredCriteriaWithWholeIsAcceptedOnlyAfterSplit(t *testing.T) {
	t.Parallel()
	t.Run("split", func(t *testing.T) {
		t.Parallel()
		f := newChildPlanFix(t)
		f.plan(t, partialPlan(nil))
		answerPlanSplit(t, f.s, f.ch.ID, "split")
		f.planWithCriteriaWhole(t, true)
	})
	t.Run("keep_whole", func(t *testing.T) {
		t.Parallel()
		f := newChildPlanFix(t)
		f.plan(t, partialPlan(nil))
		answerPlanSplit(t, f.s, f.ch.ID, "keep_whole")
		f.planWithCriteriaWhole(t, false)
	})
	t.Run("not asked", func(t *testing.T) {
		t.Parallel()
		f := newChildPlanFix(t)
		f.planWithCriteriaWhole(t, false)
	})
}

// planWithCriteriaWhole は、仕様の文書（受入基準 3 件）を持つ課題に、受け持たない基準が 1 件ある whole の計画を出す。
func (f *childPlanFix) planWithCriteriaWhole(t *testing.T, wantPlan bool) {
	t.Helper()
	writeWorkspaceFile(t, f.s.workspace, criteriaDocPath, covDoc)
	f.setSpec(t, f.ch.ID, criteriaDocPath)
	_, item := f.plan(t, deferredScopePlan(withScope("whole", false)))
	registered := item.Outcome == "plan" && item.Status != nil && *item.Status == string(StatusAwaitingPlanApproval)
	if registered != wantPlan {
		t.Fatalf("item = %+v, want plan awaiting approval = %v", item, wantPlan)
	}
	if !wantPlan && item.Result != RunResultInvalidOutput {
		t.Errorf("result = %s, want invalid_output", item.Result)
	}
}

// 分けた後の検査の本体: 検査は受け持たない基準がある whole の計画を、SplitAnswered のときだけ受け付ける。
func TestPlanSplit_ValidationHonoursTheSplitAnswer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		hasSource     bool
		splitAnswered bool
		valid         bool
	}{
		{"分ける", true, true, true},
		{"分けていない", true, false, false},
		{"対応が無い", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vc := j2TestContext(t, tc.hasSource)
			vc.CheckCriteria, vc.Criteria = true, covCriteria()
			vc.SplitAnswered = tc.splitAnswered
			_, reason := validateJ2OutputReason(j2PlanOutput(deferredScopePlan(withScope("whole", false))), vc)
			if tc.valid != (reason == "") {
				t.Fatalf("reason = %q, want valid=%v", reason, tc.valid)
			}
		})
	}
}

// AC-28e3d6cb・AC-0bb79db3: 分けるかを聞いた課題では、問いを作った直後・それぞれの回答の直後・作り直した計画を人が承認した直後のどの時点でも、
// 課題の数と challenge_issue の行（Issue の作成の記録）が増えない。
func TestPlanSplit_NothingIsCreatedAtAnyStep(t *testing.T) {
	t.Parallel()
	for _, opt := range []string{"split", "keep_whole"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			f := newChildPlanFix(t)
			challenges, issues := countAll(t, f.s, "challenge"), countAll(t, f.s, "challenge_issue")
			same := func(step string) {
				t.Helper()
				if c, i := countAll(t, f.s, "challenge"), countAll(t, f.s, "challenge_issue"); c != challenges || i != issues {
					t.Errorf("%s: challenges %d→%d, challenge_issue %d→%d, want no change", step, challenges, c, issues, i)
				}
			}
			f.plan(t, partialPlan(nil))
			same("after the question")
			answerPlanSplit(t, f.s, f.ch.ID, opt)
			same("after the answer")
			f.plan(t, wholePlan(nil))
			if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
				t.Fatalf("approve: %v", err)
			}
			same("after the owner approved the replanned plan")
		})
	}
}

// AC-a52bb340: 慎重・標準・任せるのどのモードでも、次のサイクルの監督役の段は判断点を呼ばず、分けるかの問いは開いたまま「あなたを待っているもの」に出る。
func TestPlanSplit_TheNextCycleNeverCallsTheSupervisorInAnyMode(t *testing.T) {
	t.Parallel()
	for _, mode := range []AutonomyMode{AutonomyCautious, AutonomyStandard, AutonomyDelegated} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			f := newChildPlanFix(t)
			f.plan(t, partialPlan(nil))
			f.agent.Supervisor, f.agent.Autonomy = true, mode
			calls := 0
			inv := &fakeJudgmentInvoker{onInvoke: func(JudgmentLaunchInput) { calls++ }}
			if _, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.pinned(), Invoker: inv}, f.beginCycle(t, 100), nil); err != nil {
				t.Fatalf("superviseStage: %v", err)
			}
			if calls != 0 {
				t.Errorf("the supervisor was called %d times, want 0", calls)
			}
			hs := planSplitHolds(t, f.s, f.ch.ID)
			if len(hs) != 1 || !hs[0].Open() {
				t.Fatalf("plan_split holds = %+v, want one open", hs)
			}
			list, err := f.s.ListUnansweredHoldsFor(context.Background(), f.pinned())
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, u := range list {
				if u.HoldID == hs[0].HoldID && u.AwaitingHuman {
					found = true
				}
			}
			if !found {
				t.Errorf("the question is not listed as waiting for the owner: %+v", list)
			}
		})
	}
}

// writerOf は f の偽の上流を土台にした、Issue の書き込みの偽（作成・コメント・クローズの呼び出しを数える）。
func (f *childPlanFix) writerOf() *issueWriterFake {
	return &issueWriterFake{fakeUpstreamThreads: f.upstream}
}

// planVia は plan と同じく J2 を 1 回走らせるが、上流に w（Issue の書き込みができる偽）を渡す。
func (f *childPlanFix) planVia(t *testing.T, w *issueWriterFake, mut func(m map[string]any)) J2AutoItem {
	t.Helper()
	in := f.input(succeededInvoker(j2OutputFor(true, mut)), f.beginCycle(t, 300), idPtr(f.ch.ID))
	in.Upstream = w
	res, err := f.s.PlanAutoJ2(context.Background(), in)
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("PlanAutoJ2: %v %+v", err, res)
	}
	return res.Items[0]
}

// AC-28e3d6cb・AC-0bb79db3: 分けるかを聞いた課題では、問いの直後・回答の直後・作り直した計画を人が承認した直後のどの時点でも、
// 課題の数が増えず、Issue の作成（IssueWriter.CreateIssue）も呼ばれない。「分ける」と答え、受け持たない受入基準がある大きさ L の whole の計画を含む。
func TestPlanSplit_NoIssueIsCreatedAtAnyStep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, opt string
		deferred  bool
	}{
		{"split・受け持たない基準がある L の whole", "split", true},
		{"split・whole", "split", false},
		{"keep_whole", "keep_whole", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newChildPlanFix(t)
			w := f.writerOf()
			challenges, issues := countAll(t, f.s, "challenge"), countAll(t, f.s, "challenge_issue")
			same := func(step string) {
				t.Helper()
				if c, i := countAll(t, f.s, "challenge"), countAll(t, f.s, "challenge_issue"); c != challenges || i != issues {
					t.Errorf("%s: challenges %d→%d, challenge_issue %d→%d, want no change", step, challenges, c, issues, i)
				}
				if w.creates != 0 || w.posts != 0 || w.closes != 0 {
					t.Errorf("%s: creates=%d posts=%d closes=%d, want no write to the upstream", step, w.creates, w.posts, w.closes)
				}
			}
			if item := f.planVia(t, w, partialPlan(nil)); item.Status == nil || *item.Status != string(StatusAwaitingHuman) {
				t.Fatalf("item = %+v, want the question", item)
			}
			same("after the question")
			answerPlanSplit(t, f.s, f.ch.ID, tc.opt)
			same("after the answer")
			var item J2AutoItem
			if tc.deferred {
				writeWorkspaceFile(t, f.s.workspace, criteriaDocPath, covDoc)
				f.setSpec(t, f.ch.ID, criteriaDocPath)
				item = f.planVia(t, w, func(m map[string]any) {
					deferredScopePlan(withScope("whole", false))(m)
					m["size"] = "L"
					m["expected"] = []any{map[string]any{"kind": "behavior", "scene": "場面", "before": "前", "after": "後"}}
				})
			} else {
				item = f.planVia(t, w, wholePlan(nil))
			}
			if item.Outcome != "plan" || item.Status == nil || *item.Status != string(StatusAwaitingPlanApproval) {
				t.Fatalf("item = %+v, want the replanned plan awaiting approval", item)
			}
			same("after the replan")
			if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
				t.Fatalf("approve: %v", err)
			}
			same("after the owner approved the replanned plan")
		})
	}
}

// AC-28e3d6cb・AC-0bb79db3: 「分ける」と答えた課題の、受け持たない受入基準がある大きさ L の whole の計画を、スーパーバイザーが承認した直後も、課題が増えない。
func TestPlanSplit_TheSupervisorApprovalAfterSplitCreatesNoChallenge(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-split-answered", paLFileable(func(m map[string]any) { m["source_issue_scope"] = "whole" }))
	f.setPriority(t, id, "P2")
	f.bindSource(t, id)
	cid, _ := parseChallengeID(id)
	f.exec(t, `INSERT INTO hold (challenge_id, question, from_status, raised_at, reason, answer, answered_at, answered_by)
		VALUES (?, 'q', 'classified', '2026-11-26T00:00:00.000Z', ?, 'split', '2026-11-26T00:01:00.000Z', 'alice')`, cid, string(holdReasonPlanSplit))
	before := f.countRows(t, `SELECT COUNT(*) FROM challenge`)
	f.wantCalledAndApproved(t, id)
	if got := f.countRows(t, `SELECT COUNT(*) FROM challenge`); got != before {
		t.Errorf("challenges %d→%d after the supervisor approved, want no change", before, got)
	}
	if got := f.followups(t, id); len(got) != 0 {
		t.Errorf("followups = %+v, want none", got)
	}
}

// 受け持たない受入基準がある partial の計画（仕様の文書を持つ課題）は、登録されず、分けるかの問いになる。
// AC-aec55a39・AC-d8763bb0・AC-28e3d6cb・AC-0bb79db3
func TestPlanSplit_PartialWithDeferredCriteriaAsksInsteadOfRegisteringAPlan(t *testing.T) {
	t.Parallel()
	f := newChildPlanFix(t)
	writeWorkspaceFile(t, f.s.workspace, criteriaDocPath, covDoc)
	f.setSpec(t, f.ch.ID, criteriaDocPath)
	challenges, issues := countAll(t, f.s, "challenge"), countAll(t, f.s, "challenge_issue")
	_, item := f.plan(t, deferredScopePlan(withScope("partial", false)))
	if item.Status == nil || *item.Status != string(StatusAwaitingHuman) || planVersions(t, f.s, f.ch.ID) != 0 {
		t.Fatalf("item = %+v, want awaiting_human and no plan", item)
	}
	hs := planSplitHolds(t, f.s, f.ch.ID)
	if len(hs) != 1 || !hs[0].Open() || !strings.Contains(hs[0].Question, PlanSplitHoldPreamble) || !strings.Contains(hs[0].Question, "後の段") {
		t.Fatalf("plan_split holds = %+v, want one open question that carries the remaining slice", hs)
	}
	if countAll(t, f.s, "challenge") != challenges || countAll(t, f.s, "challenge_issue") != issues {
		t.Errorf("a challenge or an issue was created")
	}
}

// AC-f6d0e7ff: 続きのタスクを足す計画（expandAutoJ2）は、取り込み元の対応がある課題でも分けるかを聞かず、タスクが足され、課題はオーナー待ちにならない。
func TestPlanSplit_ExpandForAChallengeWithASourceIsNotAsked(t *testing.T) {
	t.Parallel()
	f := expandDoneFixture(t)
	f.bind(t, &Challenge{ID: f.id}, 7, simpleThread("UP-BODY"))
	res := f.expand(t, &expandRecorder{out: []byte(expandAddOutput(nil))})
	if len(res.Items) != 1 || res.Items[0].Outcome != "add" || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("items = %+v, want add", res.Items)
	}
	if f.taskByKey(t, "c") == nil {
		t.Error("the task c was not added")
	}
	if hs := planSplitHolds(t, f.s, f.id); len(hs) != 0 {
		t.Errorf("plan_split holds = %+v, want none", hs)
	}
	if st := f.detail(t, f.id).Status; st != StatusInProgress {
		t.Errorf("status = %s, want in_progress (not waiting for the owner)", st)
	}
}
