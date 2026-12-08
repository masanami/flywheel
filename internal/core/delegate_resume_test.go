package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// このファイルは #104（親要件チケット #98 §保留と再開・§失敗・差し戻しの上限。
// AC-241〜262・282）の core 側を、実ストア・偽の委譲の IF・偽の SlotGit・偽の gh で検証する。

const resumeConnectorsPatch = `"paths": ["slot1"]}},
    {"name": "sibling"`

// newResumeFixture は main-repo が clone のスロットを 2 本（slot1・slot1b）、wt-repo が
// worktree のスロットを 2 本持つ宣言のフィクスチャ。
func newResumeFixture(t *testing.T) *delegateFixture {
	t.Helper()
	f := newDelegateFixture(t)
	raw := strings.Replace(delegateConnectorsJSON, resumeConnectorsPatch, `"paths": ["slot1", "slot1b"]}},
    {"name": "wt-repo", "remote": "o/w", "default_branch": "main", "connector": "harness", "slots": {"provider": "worktree", "base": "wt-base", "count": 2}},
    {"name": "sibling"`, 1)
	conn, err := parseConnectorsDeclaration([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.validate(); err != nil {
		t.Fatal(err)
	}
	f.conn = conn
	f.git.states[pathOf(f, "slot1b")] = SlotTreeState{Exists: true, PointerOK: true, OriginURL: "https://github.com/o/r.git"}
	f.git.provisioned = SlotTreeState{Exists: true, PointerOK: true, OriginURL: "https://github.com/o/w.git"}
	return f
}

func pathOf(f *delegateFixture, rel string) string { return f.s.Workspace() + "/" + rel }

func questionsOut(branch string) JudgmentLaunchOutput {
	return JudgmentLaunchOutput{Result: RunResultSucceeded, ReportedTotalCostUSD: float64Ptr(2), StructuredOutput: reportJSON(func(m map[string]any) {
		m["outcome"] = "questions"
		m["branch"] = branch
		m["questions"] = []any{
			map[string]any{"kind": "scope", "text": "QUESTION-ONE", "options": []string{"A", "B"}, "recommendation": "A"},
			map[string]any{"kind": "minor", "text": "QUESTION-TWO", "options": []string{}, "recommendation": nil},
		}
	})}
}

func failOut(r RunResult) JudgmentLaunchOutput {
	return JudgmentLaunchOutput{Result: r, ErrorSummary: string(r)}
}

// answerLatestHold は最後の保留に回答し、課題を保留前の状態へ戻す（M1 T12 の結果の写し）。
func (f *delegateFixture) answerLatestHold(t *testing.T, id, answer string) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE hold SET answer = ?, answered_at = ?, answered_by = 'alice'
			WHERE id = (SELECT MAX(id) FROM hold WHERE challenge_id = ?)`, answer, formatTimestamp(time.Now().Add(time.Millisecond)), cid); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE challenge SET status = 'in_progress', version = version + 1 WHERE id = ?`, cid)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *delegateFixture) version(t *testing.T, id string) int { return f.detail(t, id).Version }

func (f *delegateFixture) lastLaunch(t *testing.T) DelegateLaunchInput {
	t.Helper()
	l := f.deleg.launched()
	if len(l) == 0 {
		t.Fatal("no delegation was launched")
	}
	return l[len(l)-1]
}

func (f *delegateFixture) runDelegation(t *testing.T, id string) *DelegateResult {
	t.Helper()
	res, err := f.run(t, &id)
	if err != nil {
		t.Fatalf("RunDelegation: %v", err)
	}
	return res
}

// --- 保留（AC-241・242・282） ---

func TestResume_QuestionsHoldsWithEachQuestionAndTheCauseRun(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.result = questionsOut("feat/x")
	res := f.runDelegation(t, id)

	d := f.detail(t, id)
	if d.Status != StatusAwaitingHuman {
		t.Fatalf("status = %s, want awaiting_human", d.Status)
	}
	q := f.queryString(t, `SELECT question FROM hold WHERE challenge_id = 1`)
	for _, want := range []string{"QUESTION-ONE", "QUESTION-TWO", "[scope]", "A / B"} {
		if !strings.Contains(q, want) {
			t.Errorf("hold question lacks %q:\n%s", want, q)
		}
	}
	runs := f.delegateRuns(t)
	if got := f.queryString(t, `SELECT run_id FROM hold WHERE challenge_id = 1`); got != strings.TrimPrefix(runs[0].ID, "R-") {
		t.Errorf("hold.run_id = %q, want the delegation run %s", got, runs[0].ID)
	}
	if len(res.Items) != 1 || res.Items[0].Outcome != "questions" || res.Items[0].Status == nil || *res.Items[0].Status != string(StatusAwaitingHuman) {
		t.Errorf("items = %+v", res.Items)
	}
}

func TestResume_BlockedHoldsWithTheSummary(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: reportJSON(func(m map[string]any) {
		m["outcome"] = "blocked"
		m["summary"] = "BLOCKED-SUMMARY"
	})}
	f.runDelegation(t, id)
	if f.detail(t, id).Status != StatusAwaitingHuman {
		t.Fatalf("status = %s", f.detail(t, id).Status)
	}
	if q := f.queryString(t, `SELECT question FROM hold WHERE challenge_id = 1`); !strings.Contains(q, "BLOCKED-SUMMARY") {
		t.Errorf("hold question = %q", q)
	}
	wantLastHoldStop(t, f.s, stopNone) // AC-26: blocked は対象にしない
}

// AC-282: questions の後にスロットが idle に戻り、同じ周の別の課題に割り当てられる。
func TestResume_SlotIsIdleAfterQuestionsAndReusedInTheSameCycle(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t) // main-repo のスロットは slot1 の 1 本
	a := f.newInProgress(t, "a", "P1", planSpec(nil))
	b := f.newInProgress(t, "b", "P2", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{questionsOut("feat/a")}
	res, err := f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 || len(res.NotStarted) != 0 {
		t.Fatalf("items=%+v notStarted=%+v, want both launched", res.Items, res.NotStarted)
	}
	if f.detail(t, a).Status != StatusAwaitingHuman {
		t.Errorf("a = %s", f.detail(t, a).Status)
	}
	if got := f.deleg.launched(); len(got) != 2 {
		t.Errorf("launches = %d, want 2 (b took the slot a released)", len(got))
	}
	_ = b
	if st := f.slotStates(t)["slot1"]; st != "idle" {
		t.Errorf("slot1 = %s, want idle", st)
	}
}

// --- 回答の後の再開（AC-243〜245） ---

func TestResume_AnswerResumesTheCauseRunSessionWithoutJ3(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{questionsOut("feat/x")}
	f.runDelegation(t, id)
	first := f.lastLaunch(t)
	f.answerLatestHold(t, id, "ANSWER-FROM-HUMAN")
	j3Before := len(f.j3Inputs)

	f.runDelegation(t, id)
	got := f.lastLaunch(t)
	if !got.IsResume || got.SessionID != first.SessionID || got.ResumeKind != ResumeKindAnswer ||
		got.ResumeAnswer != "ANSWER-FROM-HUMAN" || got.ResumeBranch != "feat/x" {
		t.Errorf("launch = %+v, first session %s", got, first.SessionID)
	}
	if len(f.j3Inputs) != j3Before {
		t.Error("a resume must not call J3")
	}
	runs := f.delegateRuns(t)
	if len(runs) != 2 || runs[1].SessionID != first.SessionID || runs[1].ResumedFromRunID == nil || *runs[1].ResumedFromRunID != runs[0].ID {
		t.Errorf("runs = %+v", runs)
	}
}

func TestResume_HumanHoldAndJudgmentHoldStartANewSession(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"human_hold", "j5_uncertain_hold"} {
		t.Run(name, func(t *testing.T) {
			f := newResumeFixture(t)
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored)}
			f.runDelegation(t, id)
			first := f.lastLaunch(t)
			if name == "human_hold" {
				if _, err := f.s.HoldChallenge(context.Background(), ChannelCLI, id, HoldInput{Question: "why?"}); err != nil {
					t.Fatal(err)
				}
			} else {
				// J5 が検証中で uncertain を返した保留（原因の run は後から作られた判断の run）。
				cid, _ := parseChallengeID(id)
				err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
					now := time.Now()
					r, err := insertRun(context.Background(), tx, cid, insertRunInput{Kind: runKindJudgment, Judgment: "J5", ChallengeVersion: 1,
						SessionID: "33333333-3333-4333-8333-333333333333", PID: 1, Host: "h", HeartbeatAt: now, StartedAt: now, MaxBudgetUSD: 1, BudgetBucket: budgetBucketJudgment})
					if err != nil {
						return err
					}
					n, _ := parseRunID(r.ID)
					if _, err := tx.Exec(`UPDATE run SET result = 'succeeded', ended_at = ? WHERE id = ?`, formatTimestamp(now), n); err != nil {
						return err
					}
					if _, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id) VALUES (?, 'q', 'in_progress', ?, ?)`, cid, formatTimestamp(now), n); err != nil {
						return err
					}
					_, err = tx.Exec(`UPDATE challenge SET status = 'awaiting_human' WHERE id = ?`, cid)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			f.answerLatestHold(t, id, "ans")
			f.topUpImplBudget(t, id)
			f.runDelegation(t, id)
			got := f.lastLaunch(t)
			if got.IsResume || got.SessionID == first.SessionID {
				t.Errorf("launch = resume %v session %s (first %s), want a new session", got.IsResume, got.SessionID, first.SessionID)
			}
		})
	}
}

// --- 再開のスロット（AC-246〜251） ---

func (f *delegateFixture) repo(t *testing.T, name string) ConnectorRepo {
	t.Helper()
	r, _ := f.conn.findConnectorRepo(name)
	if r == nil {
		t.Fatalf("no repo %s", name)
	}
	return *r
}

// occupy は repo の path のスロットを assignSlot で割り当て済み（使用中）にして、その割り当てを返す。
func (f *delegateFixture) occupy(t *testing.T, repo, slotRel string) *SlotAssignment {
	t.Helper()
	ctx := context.Background()
	r := f.repo(t, repo)
	if err := f.s.EnsureSlots(ctx, r); err != nil {
		t.Fatal(err)
	}
	slots, _ := f.s.ListSlots(ctx)
	for _, sl := range slots {
		if strings.HasSuffix(sl.Path, "/"+slotRel) {
			var row *slotRow
			_ = f.s.db.Read(ctx, func(tx *sql.Tx) error {
				id, _ := parseSlotID(sl.ID)
				row, _ = loadSlotByID(ctx, tx, id)
				return nil
			})
			a, err := f.s.assignSlot(ctx, *row, bindRunForTest(ctx), nil)
			if err != nil || a == nil {
				t.Fatalf("assignSlot(%s) = %v, %v", sl.ID, a, err)
			}
			return a
		}
	}
	t.Fatalf("no slot %s", slotRel)
	return nil
}

func (f *delegateFixture) slotOfLastRun(t *testing.T) string {
	t.Helper()
	runs := f.delegateRuns(t)
	return *runs[len(runs)-1].SlotID
}

func (f *delegateFixture) questionAndAnswer(t *testing.T, id, branch string) {
	t.Helper()
	f.deleg.queue = []JudgmentLaunchOutput{questionsOut(branch)}
	f.runDelegation(t, id)
	f.answerLatestHold(t, id, "ANS")
}

func TestResume_Clone_PushedBranchUsesAnotherSlotWhenTheOriginalIsBusy(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.branches.branches["feat/x"] = true
	f.questionAndAnswer(t, id, "feat/x")
	original := f.slotOfLastRun(t)
	other := f.occupy(t, "main-repo", "slot1")
	if other.SlotID != original {
		t.Fatalf("setup: occupied %s, original %s", other.SlotID, original)
	}
	f.runDelegation(t, id)
	if got := f.slotOfLastRun(t); got == original {
		t.Errorf("resume used the busy original slot %s", got)
	}
	if got := f.lastLaunch(t); !got.IsResume || got.ResumeBranch != "feat/x" || !strings.HasSuffix(got.WorkDir, "slot1b") {
		t.Errorf("launch = %+v", got)
	}
}

func TestResume_Clone_UnpushedBranchUsesTheOriginalSlotWhenIdle(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.questionAndAnswer(t, id, "feat/x") // リモートに無い
	original := f.slotOfLastRun(t)
	f.runDelegation(t, id)
	if got := f.slotOfLastRun(t); got != original {
		t.Errorf("slot = %s, want the original %s", got, original)
	}
}

func TestResume_Clone_UnpushedBranchWithBusyOriginalIsSlotUnavailable(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.questionAndAnswer(t, id, "feat/x")
	f.occupy(t, "main-repo", "slot1")
	before, runsBefore := f.version(t, id), len(f.delegateRuns(t))
	launchesBefore := len(f.deleg.launched())

	res, err := f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedSlotUnavailable || res.NotStarted[0].ChallengeID != id {
		t.Fatalf("notStarted = %+v", res.NotStarted)
	}
	if f.version(t, id) != before || len(f.delegateRuns(t)) != runsBefore || len(f.deleg.launched()) != launchesBefore {
		t.Error("state, runs or launches changed")
	}
	if f.detail(t, id).Status != StatusInProgress {
		t.Errorf("status = %s", f.detail(t, id).Status)
	}
}

func (f *delegateFixture) worktreeChallenge(t *testing.T) string {
	t.Helper()
	return f.newInProgress(t, "w", "P1", planSpec(func(m map[string]any) { m["repo"] = "wt-repo" }))
}

func TestResume_Worktree_IdleOriginalIsUsedEvenWhenPushedAndOthersAreIdle(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.worktreeChallenge(t)
	f.branches.branches["feat/w"] = true
	f.questionAndAnswer(t, id, "feat/w")
	original := f.slotOfLastRun(t)
	f.runDelegation(t, id)
	if got := f.slotOfLastRun(t); got != original {
		t.Errorf("slot = %s, want the original %s", got, original)
	}
	if got := f.lastLaunch(t); !got.IsResume {
		t.Error("not a resume")
	}
}

func TestResume_Worktree_NeedsAttentionOriginalIsSlotUnavailable(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.worktreeChallenge(t)
	f.branches.branches["feat/w"] = true
	f.questionAndAnswer(t, id, "feat/w")
	original := f.slotOfLastRun(t)
	sid, _ := parseSlotID(original)
	if err := f.s.mutateSlots(context.Background(), func(tx *sql.Tx) error {
		_, err := updateSlotState(context.Background(), tx, sid, slotStateNeedsAttention, nil, "dirty")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	launches := len(f.deleg.launched())
	res, err := f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedSlotUnavailable || len(f.deleg.launched()) != launches {
		t.Errorf("notStarted = %+v, launches %d→%d", res.NotStarted, launches, len(f.deleg.launched()))
	}
}

func TestResume_Worktree_BusyOriginalWaitsInTheSameCycle(t *testing.T) {
	old := slotWaitInterval
	slotWaitInterval = 10 * time.Millisecond
	t.Cleanup(func() { slotWaitInterval = old })

	f := newResumeFixture(t)
	id := f.worktreeChallenge(t)
	f.questionAndAnswer(t, id, "feat/w")
	original := f.slotOfLastRun(t)
	busy := f.occupy(t, "wt-repo", original)
	if busy.SlotID != original {
		t.Fatalf("setup: %s vs %s", busy.SlotID, original)
	}

	var wg sync.WaitGroup
	var res *DelegateResult
	var err error
	in := f.input(f.cycle(t, 300), nil)
	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err = f.s.RunDelegation(context.Background(), in)
	}()
	time.Sleep(150 * time.Millisecond)
	if n := len(f.deleg.launched()); n != 1 {
		t.Fatalf("launches while waiting = %d, want 1 (the first run only)", n)
	}
	releaseForTest(t, f.s, busy)
	wg.Wait()
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if got := f.slotOfLastRun(t); got != original {
		t.Errorf("slot = %s, want %s", got, original)
	}
}

// --- 失敗の結果と再開（AC-252〜255） ---

func TestResume_FailedResultsKeepStateAndResumeTheSameSessionNextCycle(t *testing.T) {
	t.Parallel()
	for _, r := range []RunResult{RunResultErrored, RunResultMalformed, RunResultInvalidOutput, RunResultTimedOut, RunResultInterrupted} {
		t.Run(string(r), func(t *testing.T) {
			f := newResumeFixture(t)
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			v := f.version(t, id)
			f.deleg.queue = []JudgmentLaunchOutput{failOut(r)}
			f.runDelegation(t, id)
			first := f.lastLaunch(t)
			if f.detail(t, id).Status != StatusInProgress || f.version(t, id) != v {
				t.Fatalf("status/version changed: %s v%d→v%d", f.detail(t, id).Status, v, f.version(t, id))
			}
			f.runDelegation(t, id)
			got := f.lastLaunch(t)
			if !got.IsResume || got.SessionID != first.SessionID || got.ResumeKind != ResumeKindInterrupted {
				t.Errorf("launch = %+v, want resume of %s (interrupted)", got, first.SessionID)
			}
		})
	}
}

func TestResume_LaunchFailedKeepsStateAndRepeatsTheSameForm(t *testing.T) {
	t.Parallel()
	t.Run("new session", func(t *testing.T) {
		f := newResumeFixture(t)
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		v := f.version(t, id)
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultLaunchFailed)}
		f.runDelegation(t, id)
		first := f.lastLaunch(t)
		if f.detail(t, id).Status != StatusInProgress || f.version(t, id) != v {
			t.Fatal("state changed")
		}
		f.runDelegation(t, id)
		got := f.lastLaunch(t)
		if got.IsResume || got.SessionID == first.SessionID || got.Brief == "" {
			t.Errorf("launch = %+v, want a fresh session with a brief", got)
		}
	})
	t.Run("answer resume", func(t *testing.T) {
		f := newResumeFixture(t)
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.questionAndAnswer(t, id, "feat/x")
		first := f.lastLaunch(t)
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultLaunchFailed)}
		f.runDelegation(t, id)
		f.runDelegation(t, id)
		got := f.lastLaunch(t)
		if !got.IsResume || got.SessionID != first.SessionID || got.ResumeKind != ResumeKindAnswer || got.ResumeAnswer != "ANS" {
			t.Errorf("launch = %+v, want the same answer resume", got)
		}
	})
	t.Run("interrupted resume", func(t *testing.T) {
		f := newResumeFixture(t)
		f.agent.FailureLimit = 3
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), failOut(RunResultLaunchFailed)}
		f.runDelegation(t, id)
		first := f.lastLaunch(t)
		f.runDelegation(t, id) // resume → launch_failed
		f.runDelegation(t, id)
		got := f.lastLaunch(t)
		if !got.IsResume || got.SessionID != first.SessionID || got.ResumeKind != ResumeKindInterrupted {
			t.Errorf("launch = %+v", got)
		}
	})
}

// --- 連続失敗の上限（AC-256〜262） ---

func TestFailureLimit_ReachedHoldsWithKindAndCountAndReportsNotStarted(t *testing.T) {
	t.Parallel()
	for _, results := range [][]RunResult{
		{RunResultLaunchFailed, RunResultLaunchFailed},
		{RunResultErrored, RunResultMalformed},
		{RunResultInvalidOutput, RunResultTimedOut},
		{RunResultInterrupted, RunResultLaunchFailed},
	} {
		t.Run(string(results[0])+"+"+string(results[1]), func(t *testing.T) {
			f := newResumeFixture(t)
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			f.deleg.queue = []JudgmentLaunchOutput{failOut(results[0]), failOut(results[1])}
			f.runDelegation(t, id)
			f.runDelegation(t, id)
			launches := len(f.deleg.launched())

			res, err := f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), nil))
			if err != nil {
				t.Fatal(err)
			}
			if len(f.deleg.launched()) != launches {
				t.Error("a delegation was launched at the limit")
			}
			if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedFailureLimit || res.NotStarted[0].ChallengeID != id {
				t.Fatalf("notStarted = %+v", res.NotStarted)
			}
			if f.detail(t, id).Status != StatusAwaitingHuman {
				t.Errorf("status = %s", f.detail(t, id).Status)
			}
			q := f.queryString(t, `SELECT question FROM hold WHERE challenge_id = 1`)
			if !strings.Contains(q, "連続失敗") || !strings.Contains(q, "回数: 2") || !strings.Contains(q, "上限: 2") {
				t.Errorf("hold question = %q", q)
			}
			// AC-5: 委譲の連続の失敗の上限の保留の止まり方は delegate_stopped（スーパーバイザー待ち）。AC-6 の judgment_failed とは別。
			wantLastHoldStop(t, f.s, "delegate_stopped/pending")
		})
	}
}

func TestFailureLimit_NotReachedLaunchesAgain(t *testing.T) {
	t.Parallel()
	t.Run("limit 3 with two failures", func(t *testing.T) {
		f := newResumeFixture(t)
		f.agent.FailureLimit = 3
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), failOut(RunResultErrored)}
		f.runDelegation(t, id)
		f.runDelegation(t, id)
		n := len(f.deleg.launched())
		f.topUpImplBudget(t, id)
		f.runDelegation(t, id)
		if len(f.deleg.launched()) != n+1 {
			t.Error("the third launch did not happen")
		}
	})
	t.Run("failure, success(questions), failure is not two in a row", func(t *testing.T) {
		f := newResumeFixture(t)
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), questionsOut("feat/x"), failOut(RunResultErrored)}
		f.runDelegation(t, id) // 失敗
		f.runDelegation(t, id) // questions（resume）
		f.answerLatestHold(t, id, "ANS")
		f.topUpImplBudget(t, id)
		f.runDelegation(t, id) // 失敗
		n := len(f.deleg.launched())
		f.topUpImplBudget(t, id)
		res := f.runDelegation(t, id)
		if len(f.deleg.launched()) != n+1 || len(res.NotStarted) != 0 {
			t.Errorf("launches %d→%d, notStarted %+v", n, len(f.deleg.launched()), res.NotStarted)
		}
	})
}

func TestFailureLimit_PreviousPlanVersionAndRateLimitedRunsAreNotCounted(t *testing.T) {
	t.Parallel()
	t.Run("previous plan version", func(t *testing.T) {
		f := newResumeFixture(t)
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), failOut(RunResultErrored)}
		f.runDelegation(t, id)
		f.runDelegation(t, id)
		// 計画の版を 2 に進める（旧版の run は数えない）。
		cid, _ := parseChallengeID(id)
		if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) SELECT challenge_id, 2, body, created_at, spec FROM task_plan WHERE challenge_id = ? AND version = 1`, cid); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, decided_at)
				VALUES (?, 'plan', 'approved', 2, 2, 'alice', 'cli', 'tty_confirm', '2026-09-26T00:00:00.000Z')`, cid)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		seedPlanTasks(t, f.s, cid, 2)
		n := len(f.deleg.launched())
		res := f.runDelegation(t, id)
		if len(f.deleg.launched()) != n+1 || len(res.NotStarted) != 0 {
			t.Errorf("launches %d→%d, notStarted %+v", n, len(f.deleg.launched()), res.NotStarted)
		}
		if last := f.lastLaunch(t); last.IsResume {
			t.Error("a new plan version starts a new session")
		}
	})
	t.Run("rate limited run", func(t *testing.T) {
		f := newResumeFixture(t)
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		limited := failOut(RunResultErrored)
		limited.RateLimited = true
		f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), limited}
		f.runDelegation(t, id)
		f.runDelegation(t, id)
		n := len(f.deleg.launched())
		f.topUpImplBudget(t, id)
		res, err := f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), &id))
		if err != nil {
			t.Fatal(err)
		}
		if len(f.deleg.launched()) != n+1 || len(res.NotStarted) != 0 {
			t.Errorf("launches %d→%d, notStarted %+v", n, len(f.deleg.launched()), res.NotStarted)
		}
	})
}

func TestFailureLimit_AnswerRestartsTheCount(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), failOut(RunResultErrored)}
	f.runDelegation(t, id)
	f.runDelegation(t, id)
	f.runDelegation(t, id) // 上限を検出して対応待ち
	if f.detail(t, id).Status != StatusAwaitingHuman {
		t.Fatalf("status = %s", f.detail(t, id).Status)
	}
	f.answerLatestHold(t, id, "keep going")
	f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored)} // 回答の後の 1 回目の失敗
	n := len(f.deleg.launched())
	f.topUpImplBudget(t, id)
	res := f.runDelegation(t, id)
	if len(f.deleg.launched()) != n+1 || len(res.NotStarted) != 0 {
		t.Fatalf("launches %d→%d, notStarted %+v", n, len(f.deleg.launched()), res.NotStarted)
	}
	got := f.lastLaunch(t)
	if !got.IsResume || got.ResumeKind != ResumeKindAnswer || got.ResumeAnswer != "keep going" {
		t.Errorf("launch = %+v, want the answer resume of the last failed session", got)
	}
	// 回答の後に 1 回失敗しただけでは、再び上限にならない。
	n = len(f.deleg.launched())
	f.topUpImplBudget(t, id)
	f.runDelegation(t, id)
	if len(f.deleg.launched()) != n+1 {
		t.Error("one failure after the answer must not hit the limit")
	}
}

func TestResume_ErrorsFromBranchLookupDoNotBlockResume(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.questionAndAnswer(t, id, "feat/x")
	f.branches.err = errors.New("gh down")
	f.runDelegation(t, id) // 未 push 扱い。元のスロットが idle なので起動する
	if got := f.lastLaunch(t); !got.IsResume {
		t.Error("not a resume")
	}
}

// 連続失敗の数え方の単体検査: 失敗 → 成功 → 失敗 は連続して 2 回と数えない（成功が連続を切る）。
func TestDecideLaunch_ASuccessBreaksTheRunOfFailures(t *testing.T) {
	t.Parallel()
	pv := int64(1)
	mk := func(id string, r RunResult) runRow {
		return runRow{ID: id, Kind: runKindDelegate, SessionID: "s-" + id, Result: r, PlanVersion: &pv, StartedAt: time.Now()}
	}
	h := &launchHistory{Runs: []runRow{mk("R-1", RunResultErrored), mk("R-2", RunResultSucceeded), mk("R-3", RunResultErrored)}}
	if _, limit := h.decideLaunch(1, 2); limit != nil {
		t.Errorf("limit = %+v, want none", limit)
	}
	h = &launchHistory{Runs: []runRow{mk("R-1", RunResultSucceeded), mk("R-2", RunResultErrored), mk("R-3", RunResultErrored)}}
	if _, limit := h.decideLaunch(1, 2); limit == nil || limit.Count != 2 {
		t.Errorf("limit = %+v, want count 2", limit)
	}
}

// 既定ブランチは子が作ったブランチではない: 再開のブランチ名にしない。
func TestResume_DefaultBranchIsNotPassedAsTheBranchToContinue(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.setSlotBranch("main")
	f.branches.branches["main"] = true
	f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored)}
	f.runDelegation(t, id)
	f.runDelegation(t, id)
	if got := f.lastLaunch(t); !got.IsResume || got.ResumeBranch != "" {
		t.Errorf("launch = %+v, want a resume with no branch", got)
	}
}

// 回答を渡す再開は、保留の問いも渡す（子が出した問いでない保留への回答でも意味が通る）。
func TestResume_AnswerResumeCarriesTheHoldQuestion(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{questionsOut("feat/x")}
	f.runDelegation(t, id)
	f.answerLatestHold(t, id, "ANS")
	f.runDelegation(t, id)
	if got := f.lastLaunch(t); !strings.Contains(got.ResumeQuestion, "QUESTION-ONE") {
		t.Errorf("ResumeQuestion = %q", got.ResumeQuestion)
	}
}

// 中断の後の再開は、クローンでもブランチが push 済みでも元のスロットだけを使う。
func TestResume_InterruptedUsesOnlyTheOriginalSlot(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.branches.branches["feat/x"] = true
	f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored)}
	f.setSlotBranch("feat/x")
	f.runDelegation(t, id)
	f.occupy(t, "main-repo", "slot1")
	res, err := f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedSlotUnavailable {
		t.Errorf("notStarted = %+v", res.NotStarted)
	}
}

// topUpImplBudget は、費用が取れない失敗が続いて実装枠が尽きた後に、人間が flywheel budget で
// 枠を増やしたことを表す（実装枠の残りを 50 USD に置き換える。計画の版の枠の上書きで行う）。
// 費用不明の失敗の後の再開 1 回は枠が尽きても働く（budget_test.go が検証する）ので、
// それを超えて続けて起動するテストだけが使う。
func (f *delegateFixture) topUpImplBudget(t *testing.T, id string) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		plan, ok, err := loadApprovedPlan(context.Background(), tx, cid)
		if err != nil || !ok {
			return err
		}
		sp, err := loadBucketSpend(context.Background(), tx, cid, int64(plan.Version))
		if err != nil {
			return err
		}
		impl := sp.Impl + 50_000_000
		prev, err := loadPlanBudgetOverride(context.Background(), tx, cid, int64(plan.Version))
		if err != nil {
			return err
		}
		o := planBudgetOverride{ImplBudgetUSD: &impl}
		if prev != nil {
			o.ReviewBudgetUSD = prev.ReviewBudgetUSD
		}
		_, err = setPlanBudgetOverride(context.Background(), tx, cid, int64(plan.Version), o)
		return err
	})
	if err != nil {
		t.Fatalf("top up: %v", err)
	}
}

// 元のスロットの行が idle のまま宣言から外れた再開（取得は ErrSlotUnavailable を返し続ける）は、
// 待ちループで空回りせず、有限回の取り直しの後に slot_unavailable になる。
func TestResume_Worktree_IdleOriginalDroppedFromDeclarationIsSlotUnavailable(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.worktreeChallenge(t)
	f.questionAndAnswer(t, id, "feat/w")
	original := f.slotOfLastRun(t)
	if st := f.slotStates(t); st[original] != "idle" && len(st) == 0 {
		t.Fatalf("setup: slot states = %v", st)
	}
	for i := range f.conn.Repos {
		if f.conn.Repos[i].Name == "wt-repo" {
			f.conn.Repos[i].Slots.Count = 0 // 先頭の 0 本だけが候補 ＝ 元の行は宣言から外れる
		}
	}
	launches := len(f.deleg.launched())
	done := make(chan struct{})
	var res *DelegateResult
	var err error
	go func() {
		defer close(done)
		res, err = f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), nil))
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("RunDelegation did not return: the wait loop is spinning")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedSlotUnavailable || len(f.deleg.launched()) != launches {
		t.Errorf("notStarted = %+v, launches %d→%d", res.NotStarted, launches, len(f.deleg.launched()))
	}
}

// あるタスクの委譲の失敗は、同じ課題の別のタスクの連続失敗の数に入らない（タスクの単位に絞る）。
func TestLaunchHistoryForTask_FailuresOfAnotherTaskDoNotCount(t *testing.T) {
	t.Parallel()
	pv := int64(1)
	mk := func(id, task string, r RunResult) runRow {
		tk := task
		return runRow{ID: id, Kind: runKindDelegate, SessionID: "s-" + id, Result: r, PlanVersion: &pv, StartedAt: time.Now(), TaskID: &tk}
	}
	h := &launchHistory{Runs: []runRow{mk("R-1", "T-1", RunResultErrored), mk("R-2", "T-2", RunResultErrored), mk("R-3", "T-1", RunResultErrored)}}
	if _, limit := h.forTask("T-2").decideLaunch(1, 2); limit != nil {
		t.Errorf("T-2 limit = %+v, want none (only 1 own failure)", limit)
	}
	_, limit := h.forTask("T-1").decideLaunch(1, 2)
	if limit == nil || limit.Count != 2 || limit.Last.ID != "R-3" {
		t.Errorf("T-1 limit = %+v, want count 2 ending at R-3", limit)
	}
	// 別のタスクの run へは再開しない。
	if resume, _ := h.forTask("T-2").decideLaunch(1, 5); resume == nil || resume.Target.ID != "R-2" {
		t.Errorf("T-2 resume = %+v, want the session of R-2", resume)
	}
	// タスクに結び付かない run は、どのタスクにも残す（タスクが 1 個の課題の動きは変わらない）。
	h2 := &launchHistory{Runs: []runRow{{ID: "R-1", Kind: runKindDelegate, SessionID: "s", Result: RunResultErrored, PlanVersion: &pv, StartedAt: time.Now()}}}
	if len(h2.forTask("T-1").Runs) != 1 {
		t.Error("a run without a task must stay in every task's history")
	}
}

// あるタスクへの差し戻し（J5 の not_met）は、同じ課題の別のタスクの差し戻しの数に入らない。
func TestLaunchHistoryForTask_ReworksOfAnotherTaskDoNotCount(t *testing.T) {
	t.Parallel()
	pv := int64(1)
	notMet := `{"verdict":"not_met","reason":"r","feedback":"fix"}`
	mkV := func(id, task string) runRow {
		tk := task
		return runRow{ID: id, Kind: runKindJudgment, Judgment: "J5", Result: RunResultSucceeded, PlanVersion: &pv, TaskID: &tk, StartedAt: time.Now(), Output: notMet}
	}
	h := &launchHistory{Verifications: []runRow{mkV("R-1", "T-1"), mkV("R-2", "T-2"), mkV("R-3", "T-1")}}
	if _, hit := h.forTask("T-2").decideRework(1, 2); hit != nil {
		t.Errorf("T-2 hit = %+v, want none (only 1 own rework)", hit)
	}
	if _, hit := h.forTask("T-1").decideRework(1, 2); hit == nil || hit.Count != 2 {
		t.Errorf("T-1 hit = %+v, want count 2", hit)
	}
}

// 別のタスクの run を原因とする保留は、このタスクの履歴に入らない。
func TestLaunchHistoryForTask_HoldOfAnotherTaskIsExcluded(t *testing.T) {
	t.Parallel()
	pv := int64(1)
	t1, t2 := "T-1", "T-2"
	r1 := int64(1)
	ans := "go"
	h := &launchHistory{
		Runs: []runRow{
			{ID: "R-1", Kind: runKindDelegate, SessionID: "s1", Result: RunResultSucceeded, PlanVersion: &pv, TaskID: &t1, StartedAt: time.Now()},
			{ID: "R-2", Kind: runKindDelegate, SessionID: "s2", Result: RunResultErrored, PlanVersion: &pv, TaskID: &t2, StartedAt: time.Now()},
		},
		Holds: []holdRef{{ID: 1, RunID: &r1, Answer: &ans, RaisedAt: time.Now()}, {ID: 2, Answer: &ans, RaisedAt: time.Now()}},
	}
	if got := h.forTask("T-2").Holds; len(got) != 1 || got[0].ID != 2 {
		t.Errorf("T-2 holds = %+v, want only the challenge-level hold", got)
	}
	// 保留自身のタスクが別のものなら、原因の run が履歴に無くても外す（契約の run を原因とする保留など）。
	h.Holds = append(h.Holds, holdRef{ID: 3, Answer: &ans, RaisedAt: time.Now(), TaskID: &t1})
	if got := h.forTask("T-2").Holds; len(got) != 1 {
		t.Errorf("T-2 holds = %+v, want the hold of T-1 excluded", got)
	}
	h.Holds = h.Holds[:2]
	if got := h.forTask("T-1").Holds; len(got) != 2 {
		t.Errorf("T-1 holds = %d, want 2", len(got))
	}
}
