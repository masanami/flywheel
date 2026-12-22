package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 承認の後の検査の失敗の待ち（fix・rerun を選べる待ち）に、操作の問いを立てる前にスーパーバイザーが先に答える（docs/features/ci-wait-once-before-main.md の S3）。
// 実ストアと、上げるフローが出す形の待ちと、偽の判断の応答で確かめる。

type svReleaseFixture struct {
	*questionFixture
	router *svRouter
	probe  *callbackJudgment
}

func svAnswerJSON(answer, note string) string {
	b, _ := json.Marshal(map[string]any{
		"hand": "answer", "findings": "f", "note": note, "basis": []any{}, "recommendation": "", "options": []any{}, "conditions": []any{},
		"answers": []any{map[string]any{"answer": answer, "basis": []any{map[string]any{"path": "docs/a.md", "locator": "節"}}}},
	})
	return string(b)
}

func newSVReleaseFixture(t *testing.T, gate string, outs ...string) *svReleaseFixture {
	t.Helper()
	f := &svReleaseFixture{questionFixture: newQuestionFixture(t, gate)}
	p := filepath.Join(f.s.Workspace(), "docs", "a.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.agent.Autonomy = AutonomyStandard
	f.agent.JudgmentBudgetUSD = defaultJudgmentBudgetUSD
	c, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "run", BudgetUSD: 100, Exclusive: false})
	if err != nil {
		t.Fatal(err)
	}
	f.cycleID = c.ID
	var jo []JudgmentLaunchOutput
	for _, o := range outs {
		jo = append(jo, svJSON(o))
	}
	f.router = &svRouter{svOut: jo}
	// 問いの時刻（opts.Now）とストアの時計を、同じ進む時計にそろえる（読むたびに 1 ミリ秒進む。対処の記録の時刻は、その後に立てる問いの時刻より前になる）。
	f.s.now = f.tick
	return f
}

// tick は、読むたびに 1 ミリ秒進む時計。
func (f *svReleaseFixture) tick() time.Time {
	f.now = f.now.Add(time.Millisecond)
	return f.now
}

// execSV は判断の応答つきで反映の段を 1 回回す。
func (f *svReleaseFixture) execSV(t *testing.T) {
	t.Helper()
	o := f.opts()
	o.Judgment = f.router
	o.Now = f.tick
	if f.probe != nil {
		o.Judgment = f.probe
	}
	if _, err := f.s.ExecuteReleases(context.Background(), []string{f.opID()}, o); err != nil {
		t.Fatalf("ExecuteReleases() error = %v", err)
	}
	f.now = f.now.Add(time.Second)
}

type svActionRow struct {
	hand, result, op string
}

func (f *svReleaseFixture) actions(t *testing.T) []svActionRow {
	t.Helper()
	var out []svActionRow
	readForTest(t, f.s, func(tx *sql.Tx) error {
		list, err := querySupervisorActions(context.Background(), tx, ``)
		if err != nil {
			return err
		}
		for _, a := range list {
			r := svActionRow{result: string(a.Result)}
			if a.Hand != nil {
				r.hand = string(*a.Hand)
			}
			if a.OperationID != nil {
				r.op = *a.OperationID
			}
			out = append(out, r)
		}
		return nil
	})
	return out
}

func (f *svReleaseFixture) resumeText() string {
	var all []string
	for _, r := range f.client.resumes {
		all = append(all, strings.Join(r, " "))
	}
	return strings.Join(all, "\n")
}

// 完了条件 1・4・5: fix と rerun は、再開が 1 回だけ呼ばれ、問いは立たず、承認も課題の完了も保つ。promotion-failed と linux-ci-failed の両方で確かめる。
// 対処の記録と作業ログに反映の操作の ID が残り、「直す」の記録を反映の操作から読める。操作の問いへの回答は記録されず、land も返らない。
func TestReleaseSupervisor_AnswersFixAndRerunOnceAtBothFailedGates(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{"promotion-failed", "linux-ci-failed"} {
		for _, option := range []string{"fix", "rerun"} {
			t.Run(gate+"/"+option, func(t *testing.T) {
				t.Parallel()
				f := newSVReleaseFixture(t, gate, svAnswerJSON(option, "NOTE-MARKER"))
				f.execSV(t)
				if len(f.client.resumes) != 1 {
					t.Fatalf("resumes = %v, want exactly 1", f.client.resumes)
				}
				joined := f.resumeText()
				if !strings.Contains(joined, "--choice "+option) || strings.Contains(joined, "land") {
					t.Errorf("resume = %q, want the choice %s and no land", joined, option)
				}
				if option == "fix" && !strings.Contains(joined, "--note "+supervisorReleaseNoteHead+"NOTE-MARKER") {
					t.Errorf("resume = %q, want the supervisor's note marked as the supervisor's", joined)
				}
				if option == "rerun" && strings.Contains(joined, "NOTE-MARKER") {
					t.Errorf("resume = %q, the wait takes no note for rerun", joined)
				}
				f.wantApprovedAndDone(t)
				if c := f.counts(t); c.total != 0 {
					t.Fatalf("questions = %+v, want none (the supervisor answered first)", c)
				}
				acts := f.actions(t)
				if len(acts) != 1 || acts[0] != (svActionRow{hand: "answer", result: "executed", op: f.opID()}) {
					t.Fatalf("actions = %+v, want one executed answer carrying %s", acts, f.opID())
				}
				var logged int
				readForTest(t, f.s, func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT COUNT(*) FROM activity WHERE action = ? AND after LIKE ?`, ActivityActionSupervise, `%"operation_id":"`+f.opID()+`"%`).Scan(&logged)
				})
				if logged != 1 {
					t.Errorf("supervise log rows with the operation id = %d, want 1", logged)
				}
				fixes, err := f.s.OperationFixAnswers(context.Background(), f.opID())
				if err != nil {
					t.Fatal(err)
				}
				if option == "fix" && (len(fixes) != 1 || fixes[0].SupervisorActionID == 0) {
					t.Errorf("fix answers = %+v, want the supervisor's answer readable by operation", fixes)
				}
				if option == "rerun" && len(fixes) != 0 {
					t.Errorf("fix answers = %+v, want none for rerun", fixes)
				}
			})
		}
	}
}

// 完了条件 2: 決められない・abort・land・出力の不備・使わない設定では再開せず、理由つきの操作の問いになる（見立てがあれば理由に足す）。
func TestReleaseSupervisor_WhenItCannotAnswerAQuestionIsRaised(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		out        string
		cautious   bool
		resumeFail bool
		wantReason string
		wantCalls  int
	}{
		"escalate":      {out: svEscalateJSON(), wantReason: "FINDINGS-MARKER", wantCalls: 1},
		"abort":         {out: svAnswerJSON("abort", "n"), wantReason: "不備", wantCalls: 1},
		"land":          {out: svAnswerJSON("land", "n"), wantReason: "不備", wantCalls: 1},
		"bad output":    {out: `{"hand":"answer"}`, wantCalls: 1},
		"not enabled":   {out: svAnswerJSON("fix", "n"), cautious: true, wantCalls: 0},
		"resume failed": {out: svAnswerJSON("fix", "n"), resumeFail: true, wantReason: "上げる依頼へ返せなかった", wantCalls: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSVReleaseFixture(t, "promotion-failed", tc.out)
			if tc.cautious {
				f.agent.Autonomy = AutonomyCautious
			}
			wantResumes := 0
			if tc.resumeFail {
				f.client.resumeOut = ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}
				wantResumes = 1
			}
			f.execSV(t)
			if len(f.client.resumes) != wantResumes || len(f.router.svSeen) != tc.wantCalls {
				t.Fatalf("resumes = %v, SV calls = %d, want %d and %d", f.client.resumes, len(f.router.svSeen), wantResumes, tc.wantCalls)
			}
			f.wantApprovedAndDone(t)
			var reason string
			readForTest(t, f.s, func(tx *sql.Tx) error {
				return tx.QueryRow(`SELECT reason FROM operation_question WHERE closed_at IS NULL`).Scan(&reason)
			})
			if !strings.Contains(reason, "--- FAIL: TestSomething") || !strings.Contains(reason, tc.wantReason) {
				t.Errorf("reason = %q, want the failed output and %q", reason, tc.wantReason)
			}
			// 立てた問いは、オーナーが答えるまで待つ（判断の応答を呼び直さず、再開もしない）。
			for i := 0; i < 3; i++ {
				f.execSV(t)
			}
			if len(f.router.svSeen) != tc.wantCalls || len(f.client.resumes) != wantResumes {
				t.Errorf("after more stages: SV calls = %d, resumes = %v, want still %d and %d", len(f.router.svSeen), f.client.resumes, tc.wantCalls, wantResumes)
			}
			if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
				t.Errorf("questions = %+v, want 1 open and unanswered", c)
			}
		})
	}
}

// 完了条件 2: 答えた回数の上限（最後のオーナーの回答より後に 3 回）の境目。2 回なら通り、3 回なら判断の応答を呼ばず、理由に上限を書いた問いになる。
// 操作の問いへのオーナーの回答は「最後のオーナーの回答」に数え、その後はまた通る。承認の前に答えた分も同じ数に入る（同じ課題の対処の記録を数える）。
func TestReleaseSupervisor_AnswerLimitBoundaryAndOwnerAnswerOfAQuestionResetsIt(t *testing.T) {
	t.Parallel()
	seed := func(t *testing.T, f *svReleaseFixture, n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			// 承認の前の待ち（保留を作る前の子の問い）への答え。操作には結び付かない。
			if _, err := f.s.recordSupervisorAction(context.Background(), SupervisorActionInput{
				CycleID: f.cycleID, ChallengeID: formatChallengeID(f.cid), StopKind: StopKindChildQuestion, Hand: HandAnswer, Findings: "f",
				Questions: []SupervisorQuestion{{Question: "q", Answer: "fix"}}, Result: ActionExecuted,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("2 answers: the 3rd goes through", func(t *testing.T) {
		t.Parallel()
		f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
		seed(t, f, 2)
		f.execSV(t)
		if len(f.client.resumes) != 1 || len(f.router.svSeen) != 1 {
			t.Fatalf("resumes = %v, SV calls = %d, want 1 and 1", f.client.resumes, len(f.router.svSeen))
		}
	})
	t.Run("3 answers: a question with the limit notice", func(t *testing.T) {
		t.Parallel()
		f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
		seed(t, f, 3)
		f.execSV(t)
		if len(f.client.resumes) != 0 || len(f.router.svSeen) != 0 {
			t.Fatalf("resumes = %v, SV calls = %d, want none", f.client.resumes, len(f.router.svSeen))
		}
		var reason string
		readForTest(t, f.s, func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT reason FROM operation_question WHERE closed_at IS NULL`).Scan(&reason)
		})
		if !strings.HasPrefix(reason, supervisorAnswerLimitNotice) {
			t.Errorf("reason = %q, want it to start with the limit notice", reason)
		}
		// オーナーが問いに答えると、その後はまた答えられる。
		f.now = f.now.Add(time.Hour)
		f.mustAnswer(t, "rerun", "")
		f.client.last = failedGateWait("promotion-failed", "rerun", "abort")
		f.client.last.Status.RequestedAction.Text = "別の検査が落ちた [gate promotion-failed, unit main]"
		f.router.svOut = []JudgmentLaunchOutput{svJSON(svAnswerJSON("rerun", ""))}
		f.execSV(t)
		if len(f.router.svSeen) != 1 || len(f.client.resumes) != 2 {
			t.Fatalf("SV calls = %d, resumes = %v, want the supervisor to answer after the owner's answer", len(f.router.svSeen), f.client.resumes)
		}
	})
}

// 完了条件 3: 選べる選択肢は待ちが持つものだけ。承認の前に fix を使い切った待ち（fix が選択肢に無い）では、fix は通らず問いになる。rerun は通る。
func TestReleaseSupervisor_OnlyOffersWhatTheWaitStillHas(t *testing.T) {
	t.Parallel()
	f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
	f.client.last = failedGateWait("promotion-failed", "rerun", "abort")
	f.execSV(t)
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want fix refused when the wait no longer offers it", f.client.resumes)
	}
	if c := f.counts(t); c.open != 1 {
		t.Fatalf("questions = %+v, want 1 open", c)
	}
	g := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("rerun", ""))
	g.client.last = failedGateWait("promotion-failed", "rerun", "abort")
	g.execSV(t)
	if len(g.client.resumes) != 1 || !strings.Contains(g.resumeText(), "--choice rerun") {
		t.Fatalf("resumes = %v, want rerun returned", g.client.resumes)
	}
}

// 完了条件 4・手順 8: 判断の間に承認が取り消された・待ちが進んだなら、答えを捨てて再開しない（対処の記録は rejected）。
func TestReleaseSupervisor_DiscardsTheAnswerWhenTheApprovalOrTheWaitMovedOnDuringJudgment(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T, f *svReleaseFixture){
		"approval withdrawn": func(t *testing.T, f *svReleaseFixture) {
			execForTest(t, f.s, `UPDATE operation SET state = 'pending' WHERE id = ?`, f.reflFixture.opID)
		},
		"wait moved on": func(t *testing.T, f *svReleaseFixture) {
			execForTest(t, f.s, `UPDATE contract_run SET requested_text = '別の待ち' WHERE kind = ?`, contractRunKindReflect)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
			f.probe = &callbackJudgment{inner: f.router, onSV: func() { change(t, f) }}
			f.execSV(t)
			if len(f.client.resumes) != 0 {
				t.Fatalf("resumes = %v, want none", f.client.resumes)
			}
			acts := f.actions(t)
			if len(acts) != 1 || acts[0].result != "rejected" {
				t.Fatalf("actions = %+v, want one rejected answer", acts)
			}
			if name == "approval withdrawn" {
				if c := f.counts(t); c.total != 0 {
					t.Fatalf("questions = %+v, want none after the approval was withdrawn", c)
				}
			}
		})
	}
}

// 完了条件 4: 上げる依頼を返せなかったときは、対処の記録を failed にして、理由つきの操作の問いにする。
func TestReleaseSupervisor_AResumeFailureBecomesAQuestion(t *testing.T) {
	t.Parallel()
	f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
	f.client.resumeOut = ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}
	f.execSV(t)
	acts := f.actions(t)
	if len(acts) != 1 || acts[0].result != "failed" {
		t.Fatalf("actions = %+v, want one failed answer", acts)
	}
	var reason string
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT reason FROM operation_question WHERE closed_at IS NULL`).Scan(&reason)
	})
	if !strings.Contains(reason, "上げる依頼へ返せなかった") {
		t.Errorf("reason = %q, want the delivery failure", reason)
	}
	f.wantApprovedAndDone(t)
}

// 完了条件 4: 反映の操作に結び付かない呼び出し（Operation が 0）は、完了の課題ではこれまでどおり入口を通さず、判断の応答を呼ばない。
func TestReleaseSupervisor_OtherDoneChallengesDoNotEnterTheSupervisorStage(t *testing.T) {
	t.Parallel()
	f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
	route, err := f.s.routeChildQuestions(context.Background(), childRouteParams{
		Decl: f.agent, Judgment: f.router, CycleID: f.cycleID, ChallengeID: f.cid, Question: "q",
		Questions: []ChildQuestion{{Question: "q", Options: []string{"fix", "rerun"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if route.Answered || route.Escalation != nil || len(f.router.svSeen) != 0 {
		t.Fatalf("route = %+v, SV calls = %d, want the stage not entered for a done challenge without an operation", route, len(f.router.svSeen))
	}
}

// op exec のように判断を呼べない経路が先に問いを立てても、その後の周（判断を呼べる）でスーパーバイザーが先に答え、先の問いは閉じる。
func TestReleaseSupervisor_ALaterCycleAnswersAQuestionRaisedWithoutJudgment(t *testing.T) {
	t.Parallel()
	f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
	o := f.opts()
	if _, err := f.s.ExecuteReleases(context.Background(), []string{f.opID()}, o); err != nil {
		t.Fatal(err)
	}
	if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
		t.Fatalf("questions = %+v, want 1 open", c)
	}
	f.execSV(t)
	if len(f.client.resumes) != 1 || f.counts(t).open != 0 {
		t.Fatalf("resumes = %v, questions = %+v, want the supervisor to answer and close the question", f.client.resumes, f.counts(t))
	}
}

// 前の別の待ちへの対処の記録を、いまの待ちを判断した記録と取り違えない。判断の機会が無いまま（op exec）立てた問いは、後の周で先に答えてよい。
func TestReleaseSupervisor_AnEarlierWaitsRecordDoesNotCountForALaterQuestion(t *testing.T) {
	t.Parallel()
	f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("fix", "n"))
	f.execSV(t) // 待ち A に「直す」と答えた。
	if len(f.client.resumes) != 1 || len(f.router.svSeen) != 1 {
		t.Fatalf("resumes = %v, SV calls = %d, want 1 and 1", f.client.resumes, len(f.router.svSeen))
	}
	// 上げる依頼が別の待ち B に進み、判断を呼べない経路（op exec）で問いが立つ。
	f.client.last = failedGateWait("promotion-failed", "fix", "rerun", "abort")
	f.client.last.Status.RequestedAction.Text = "別の検査が落ちた [gate promotion-failed, unit main]"
	o := f.opts()
	o.Now = f.tick
	if _, err := f.s.ExecuteReleases(context.Background(), []string{f.opID()}, o); err != nil {
		t.Fatal(err)
	}
	if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
		t.Fatalf("questions = %+v, want 1 open", c)
	}
	f.router.svOut = []JudgmentLaunchOutput{svJSON(svEscalateJSON())}
	f.execSV(t) // 判断を呼べる周: 先に判断する（待ち A の記録に惑わされない）。
	if len(f.router.svSeen) != 2 {
		t.Fatalf("SV calls = %d, want the supervisor to judge wait B once", len(f.router.svSeen))
	}
	f.execSV(t)
	f.execSV(t)
	if len(f.router.svSeen) != 2 || len(f.client.resumes) != 1 {
		t.Fatalf("SV calls = %d, resumes = %v, want 2 and 1 (no judgment after wait B was judged)", len(f.router.svSeen), f.client.resumes)
	}
}

// 手順 8: 先に立った問いをスーパーバイザーが判断している間にオーナーが答えたら、スーパーバイザーの答えを捨て、オーナーの回答をそのとおりに処理する。
func TestReleaseSupervisor_OwnerAnswerDuringJudgmentWinsOverTheSupervisor(t *testing.T) {
	t.Parallel()
	for _, option := range []string{"fix", "abort"} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()
			f := newSVReleaseFixture(t, "promotion-failed", svAnswerJSON("rerun", ""))
			o := f.opts()
			o.Now = f.tick
			if _, err := f.s.ExecuteReleases(context.Background(), []string{f.opID()}, o); err != nil { // 判断を呼べない経路で問いが立つ。
				t.Fatal(err)
			}
			if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
				t.Fatalf("questions = %+v, want 1 open", c)
			}
			f.probe = &callbackJudgment{inner: f.router, onSV: func() {
				execForTest(t, f.s, `UPDATE operation_question SET answer_option = ?, answer_text = '', answered_at = ?, answered_by = 'alice', answered_channel = 'cli', answered_verification = 'tty' WHERE closed_at IS NULL`,
					option, formatTimestamp(f.now))
			}}
			f.execSV(t)
			acts := f.actions(t)
			if len(acts) != 1 || acts[0].result != "rejected" {
				t.Fatalf("actions = %+v, want the supervisor's answer rejected", acts)
			}
			joined := f.resumeText()
			if strings.Contains(joined, "rerun") {
				t.Fatalf("resumes = %q, the supervisor's answer must not be sent", joined)
			}
			if option == "fix" {
				if len(f.client.resumes) != 1 || !strings.Contains(joined, "--choice fix") {
					t.Fatalf("resumes = %q, want the owner's answer fix sent once", joined)
				}
				var reason string
				readForTest(t, f.s, func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT closed_reason FROM operation_question`).Scan(&reason)
				})
				if reason != OperationQuestionClosedHanded {
					t.Errorf("closed_reason = %q, want %q", reason, OperationQuestionClosedHanded)
				}
				return
			}
			if len(f.client.resumes) != 0 {
				t.Fatalf("resumes = %q, want none for abort", joined)
			}
			var closed string
			readForTest(t, f.s, func(tx *sql.Tx) error {
				return tx.QueryRow(`SELECT COALESCE(closed_reason, '') FROM operation_question`).Scan(&closed)
			})
			if closed == OperationQuestionClosedAdvanced {
				t.Errorf("closed_reason = %q, the owner's abort must not be closed as advanced", closed)
			}
		})
	}
}
