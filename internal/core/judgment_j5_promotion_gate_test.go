package core

// このファイルは、課題の単位の確かめ（J5）が、上げる依頼の昇格前の検査（promotion-gate）の記録を、PR の head と突き合わせて読むことを、
// 実ストア・偽の判断の呼び出し・偽の契約のコマンドで固定する。

import (
	"errors"
	"strings"
	"testing"
)

const (
	promoHeadA = "aaaaaaaa11111111aaaaaaaa11111111aaaaaaaa"
	promoHeadB = "bbbbbbbb22222222bbbbbbbb22222222bbbbbbbb"
)

// promoStatus は、読みの出力に、ステップの記録（withStep なら promotion-gate を含む）と promotion_gate を入れる。
func promoStatus(withStep bool, rec *ContractPromotionGate) func(*ContractStatus) {
	return func(st *ContractStatus) {
		st.Steps = []ContractStep{{Seq: 1, Step: "push", Kind: "pull-request", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:00:00Z", ModelsUsed: []string{}}}
		if withStep {
			st.Steps = append(st.Steps, ContractStep{Seq: 2, Step: "promotion-gate", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:01:00Z", ModelsUsed: []string{}})
		}
		st.PromotionGate = rec
	}
}

// newPromoFixture は、課題を検証中にした読みが、promotion_gate を返し、PR の head が head の場面。
func newPromoFixture(t *testing.T, withStep bool, rec *ContractPromotionGate, head string) *chkFixture {
	t.Helper()
	f := newChkFixtureStatus(t, promoStatus(withStep, rec))
	f.setHead(head)
	return f
}

// promoRead は、次の状態の確認（レビュー待ち）を 1 回行う。
func (f *chkFixture) promoRead(t *testing.T, rec *ContractPromotionGate) {
	t.Helper()
	out := upReviewOut([]string{"respond", "land"}, upArtsOK...)
	promoStatus(true, rec)(out.Status)
	f.readWith(t, out)
}

func (f *chkFixture) setHead(head string) {
	pc := f.j5.checks.prs["o/r#7"]
	pc.HeadSHA = head
	f.j5.checks.prs["o/r#7"] = pc
}

func promoPass(head string) *ContractPromotionGate {
	return &ContractPromotionGate{Attempt: 1, CommitSHA: head, Result: "pass", Detail: "昇格前のフル検査が通過した"}
}

// assertWaits は、確かめが J5 を起動せず、保留を立てず、課題を検証中のまま次へ回したことを確かめる。
func (f *chkFixture) assertWaits(t *testing.T) {
	t.Helper()
	calls := len(f.j5.j5Inputs)
	holds := f.count(t, `SELECT COUNT(*) FROM hold`)
	res := f.verify(t)
	if len(f.j5.j5Inputs) != calls {
		t.Fatalf("J5 was invoked, want a wait: %s", f.lastInput(t))
	}
	if len(res.Items) != 0 || len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedWaitingExternal {
		t.Fatalf("result = %+v, want one waiting_external", res)
	}
	// 待ち始めた回りでサイクルを終えず、次の回りの状態の確認で読み直す。
	if !roundWaitsForChecks([]CyclePhaseResult{{NotStarted: res.NotStarted}}) {
		t.Error("the first wait ends the cycle rounds, want it counted as a check wait so that the next round re-reads the request")
	}
	if !strings.Contains(res.NotStarted[0].Detail, upPRURL) || !strings.Contains(res.NotStarted[0].Detail, "ext-1") {
		t.Errorf("detail = %q, want the PR and the external run", res.NotStarted[0].Detail)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM hold`); n != holds {
		t.Errorf("holds = %d, want %d (no new hold)", n, holds)
	}
	if got := f.statusOf(t, f.id); got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
}

// 先頭 A で通った記録 → 取り込みで先頭が B → 古い記録として待つ → B の記録が通る → その記録で確かめる。
func TestChallengeCheck_PromotionGateRecordOfAnOldHeadWaitsAndTheRecordOfTheNewHeadIsRead(t *testing.T) {
	t.Parallel()
	f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadA)
	f.setHead(promoHeadB) // 取り込みと push で先頭が進んだ
	f.assertWaits(t)

	// 待っている間は、検証中でも上げる依頼を読み直して、新しい記録を受け取る。
	ops := f.count(t, `SELECT COUNT(*) FROM operation`)
	f.promoRead(t, promoPass(promoHeadB))
	f.verify(t)
	if n := f.count(t, `SELECT COUNT(*) FROM operation`); n != ops {
		t.Errorf("operations = %d, want %d (the re-read must not add a release operation)", n, ops)
	}
	if n := f.count(t, `SELECT promotion_awaited FROM contract_run WHERE kind = 'reflect'`); n != 0 {
		t.Errorf("promotion_awaited = %d, want 0 after the check ran", n)
	}
	in := f.lastInput(t)
	for _, want := range []string{labelPromotionGateSection, "結果: pass", "検査した版（コミット）: " + promoHeadB, "昇格前の検査は通った", "この記録を優先する"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, promoHeadA) {
		t.Errorf("input has the old record:\n%s", in)
	}
	if got := f.statusOf(t, f.id); got != StatusAwaitingCompletionApproval {
		t.Errorf("status = %s, want awaiting_completion_approval", got)
	}
}

// 検査のステップがあるのに記録が無い・記録の版が空でない形で読めない・結果が pass でないときは、待つ。
func TestChallengeCheck_PromotionGateWithoutAPassingRecordOfTheHeadWaits(t *testing.T) {
	t.Parallel()
	for name, rec := range map[string]*ContractPromotionGate{
		"no record":           nil,
		"failed on the head":  {Attempt: 1, CommitSHA: promoHeadA, Result: "fail"},
		"unknown result":      {Attempt: 1, CommitSHA: promoHeadA, Result: "???"},
		"failed without head": {Attempt: 1, Result: "fail"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPromoFixture(t, true, rec, promoHeadA)
			f.assertWaits(t)
		})
	}
}

// 記録を待たない場合: 検査のステップが無い実行・PR を受けた依頼の素通し（版が空の pass）・終わった上げる依頼（次の記録が来ない）・
// コンフリクトの PR（差し戻しに置き換わり、上げる依頼を始め直す）。
func TestChallengeCheck_PromotionGateDoesNotWaitWhenNoNextRecordCanCome(t *testing.T) {
	t.Parallel()
	conflict := false
	for name, tc := range map[string]struct {
		withStep bool
		rec      *ContractPromotionGate
		setup    func(*testing.T, *chkFixture)
		section  string // 区画に含まれる文（空なら区画が無い）
	}{
		"no promotion-gate step":     {},
		"pass-through of a PR input": {withStep: true, rec: &ContractPromotionGate{Attempt: 1, Result: "pass"}},
		"ended request": {withStep: true, rec: promoPass(promoHeadB), section: "一致しない",
			setup: func(t *testing.T, f *chkFixture) {
				f.sqlExec(t, `UPDATE contract_run SET ended_at = observed_at, state = 'cancelled' WHERE kind = 'reflect'`)
			}},
		"merged PR": {withStep: true, rec: promoPass(promoHeadB), section: "head が取れていない",
			setup: func(_ *testing.T, f *chkFixture) {
				pc := f.j5.checks.prs["o/r#7"]
				pc.State = "merged"
				f.j5.checks.prs["o/r#7"] = pc
			}},
		"conflicting PR": {withStep: true, rec: promoPass(promoHeadB), section: "一致しない",
			setup: func(_ *testing.T, f *chkFixture) {
				pc := f.j5.checks.prs["o/r#7"]
				pc.Mergeable = &conflict
				f.j5.checks.prs["o/r#7"] = pc
			}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPromoFixture(t, tc.withStep, tc.rec, promoHeadA)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			f.verify(t)
			in := f.lastInput(t)
			if tc.section == "" {
				if strings.Contains(in, labelPromotionGateSection) {
					t.Errorf("input has the section, want none:\n%s", in)
				}
			} else if !strings.Contains(in, tc.section) {
				t.Errorf("input lacks %q:\n%s", tc.section, in)
			}
		})
	}
}

// 待っている間に上げる依頼が終わったら（取り消し・検査の失敗）、これまでどおりの終わりの扱い（保留）になる。
func TestChallengeCheck_PromotionGateAnEndedRequestIsReadWhileWaiting(t *testing.T) {
	t.Parallel()
	f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadB)
	statuses := len(f.client.statuses)
	f.runDelegationStage(t, nil)
	if len(f.client.statuses) != statuses {
		t.Fatalf("the review-waiting request of a verifying challenge was read before the check waited")
	}
	f.assertWaits(t)
	f.readWith(t, contractOut(ContractStateFailed, nil, nil))
	if reason, _, _, _ := f.hold(t); reason != string(holdReasonReflectFailed) {
		t.Errorf("hold reason = %q, want %s", reason, holdReasonReflectFailed)
	}
}

// PR の成果物を取り込んだ実行でない、ほかの契約の実行の記録は使わない。後の読みに promotion_gate が無くても、前の記録は消さない。
func TestChallengeCheck_PromotionGateRecordIsKeptAndTakenFromTheReflectRunOfThePR(t *testing.T) {
	t.Parallel()
	f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadB)
	f.assertWaits(t)
	f.promoRead(t, nil)
	f.setHead(promoHeadA)
	f.sqlExec(t, `UPDATE contract_run SET promotion_gate = '{"attempt":1,"commit_sha":"`+promoHeadB+`","result":"pass","detail":""}' WHERE kind <> 'reflect'`)
	f.verify(t)
	in := f.lastInput(t)
	if !strings.Contains(in, "検査した版（コミット）: "+promoHeadA) || strings.Contains(in, "検査した版（コミット）: "+promoHeadB) {
		t.Errorf("input must have only the record of the reflect run:\n%s", in)
	}
}

// 上げる PR でない open な PR の head が古い記録と一致しても、上げる PR の head の記録にはしない。
func TestPromotionGate_OnlyTheHeadOfThePromotionPRIsCompared(t *testing.T) {
	t.Parallel()
	rec := &j5PromotionRecord{Open: true, HasStep: true, PRURL: upPRURL, Record: promoPass(promoHeadA)}
	prs := []UpstreamPullRequestChecks{
		{URL: upPRURL, State: "open", HeadSHA: promoHeadB},
		{URL: "https://github.com/o/r/pull/8", State: "open", HeadSHA: promoHeadA},
	}
	ns, question := promotionGateWait("C-1", rec, prs)
	if ns == nil || question != "" || !strings.Contains(ns.Detail, upPRURL) || strings.Contains(ns.Detail, promoHeadA+"）で通った") {
		t.Fatalf("wait = %+v, want a wait for the head of the promotion PR", ns)
	}
	if got := formatPromotionGateSection(rec, prs); !strings.Contains(got, "一致しない") || strings.Contains(got, "根拠にしてよい") {
		t.Errorf("section = %q, want it not to match", got)
	}
}

// 待ち始めた後に上げる依頼を読み直しても、レビュー待ちのまま先頭の記録が届いていなければ、黙って待ち続けず、操作を閉じて保留にする。
// 残った上げる依頼は次の状態の確認が取り消し、回答の後に始め直す（flywheel#1961）。
func TestChallengeCheck_PromotionGateThatWontArriveHoldsAndRestartsAfterTheAnswer(t *testing.T) {
	t.Parallel()
	f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadB)
	f.assertWaits(t)

	// 読み直す前にもう一度確かめても、保留にしない（届くかどうかは、まだ分からない）。読めないまま回りを続ける理由にもしない。
	res := f.verify(t)
	if n := f.count(t, `SELECT COUNT(*) FROM hold`); n != 0 {
		t.Fatalf("holds = %d before the re-read, want 0", n)
	}
	if roundWaitsForChecks([]CyclePhaseResult{{NotStarted: res.NotStarted}}) {
		t.Error("a wait without a re-read keeps the rounds running")
	}

	f.promoRead(t, promoPass(promoHeadA))
	calls := len(f.j5.j5Inputs)
	f.verify(t)
	if len(f.j5.j5Inputs) != calls {
		t.Error("J5 was invoked on a head without a passing record")
	}
	reason, from, task, question := f.hold(t)
	if reason != string(holdReasonContractStopped) || from != string(StatusInProgress) || task.Valid {
		t.Errorf("hold = %q from %q task %v, want contract_stopped from in_progress without a task", reason, from, task)
	}
	for _, want := range []string{upPRURL, promoHeadB, promoHeadA, "検査をやり直す"} {
		if !strings.Contains(question, want) {
			t.Errorf("question lacks %q: %s", want, question)
		}
	}
	if n := f.count(t, `SELECT COUNT(*) FROM hold WHERE stop_kind = ? AND supervisor_state = ?`, string(StopKindDelegateStopped), string(SupervisorStatePending)); n != 1 {
		t.Errorf("holds for the supervisor = %d, want 1", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM operation WHERE state = ? AND closed_reason = ?`, string(OperationStateClosed), string(ClosedReasonSuperseded)); n != 1 {
		t.Errorf("closed release operations = %d, want 1", n)
	}

	f.client.cancelOut = contractOut(ContractStateCancelled, nil, nil)
	f.runDelegationStage(t, nil)
	if len(f.client.cancels) != 1 || !f.reflectEnded(t) {
		t.Fatalf("cancels = %v, ended = %v; want the stale request cancelled by the next read", f.client.cancels, f.reflectEnded(t))
	}
	if n := len(f.reflectStarts()); n != 1 {
		t.Errorf("commands.reflect calls = %d before the answer, want 1", n)
	}
	f.answerLatestHold(t, f.id, "やり直す")
	f.runDelegationStage(t, nil)
	if n := len(f.reflectStarts()); n != 2 {
		t.Errorf("commands.reflect calls = %d after the answer, want 2 (the request starts over and checks the new head)", n)
	}
}

// 待っている間に上げるフローが動いていれば（検査の途中など）、読み直しても保留にせず待つ。
func TestChallengeCheck_PromotionGateKeepsWaitingWhileTheRequestRuns(t *testing.T) {
	t.Parallel()
	f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadB)
	f.assertWaits(t)
	f.readWith(t, contractOut(ContractStateRunning, nil, nil))
	if n := f.count(t, `SELECT promotion_awaited FROM contract_run WHERE kind = 'reflect'`); n != int(promotionAwaited) {
		t.Errorf("promotion_awaited = %d after a running read, want %d (no re-read at the review yet)", n, promotionAwaited)
	}
	f.promoRead(t, promoPass(promoHeadB))
	f.verify(t)
	if got := f.statusOf(t, f.id); got != StatusAwaitingCompletionApproval {
		t.Errorf("status = %s, want awaiting_completion_approval", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM hold`); n != 0 {
		t.Errorf("holds = %d, want 0", n)
	}
}

// ci-wait-once-before-main（S1）: 昇格前の検査が済んだ後、上げるフローは main へ入れる前の Linux の CI を待つ（実行は running）。落ちたときは、
// 「直す・回し直す・やめる」を選ぶ待ち（requested の種類は answer。レビュー待ちではない）で止まる。どちらの間も、課題の単位の確かめは、
// 検査の後に続く Linux の CI の待ちを「記録が届かない」と取り違えず、保留を立てず、上げる依頼を取り消さない。
func TestChallengeCheck_PromotionGateDoesNotMistakeTheLinuxCIWaitForARecordThatWontArrive(t *testing.T) {
	t.Parallel()
	linuxCIStep := ContractStep{Seq: 3, Step: "linux-ci", Kind: "command", Attempt: 1, State: "running", StartedAt: "2026-12-01T00:02:00Z", ModelsUsed: []string{}}
	// 検査の記録は古い先頭 A のもの、PR の head は B（検査の後の push で動いた）。待つ間に何度読み直しても、保留にしない。
	f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadB)
	f.assertWaits(t)

	running := contractOut(ContractStateRunning, nil, func(st *ContractStatus) {
		promoStatus(true, promoPass(promoHeadA))(st)
		st.Steps = append(st.Steps, linuxCIStep)
		st.Artifacts = upArtsOK
	})
	failedWait := contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		promoStatus(true, promoPass(promoHeadA))(st)
		linuxCIStep.State = "finished"
		st.Steps = append(st.Steps, linuxCIStep)
		st.Artifacts = upArtsOK
		st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "any", Text: "Linux の CI が落ちた", Options: []string{"fix", "rerun", "abort"}}
	})
	for i, out := range []ContractLaunchOutput{running, running, failedWait, failedWait, running} {
		f.readWith(t, out)
		calls := len(f.j5.j5Inputs)
		// 上げる依頼が動いている間は、確かめは始まらない（ErrRunInProgress。呼び出し側は次の回りへ回す）。始められるときも、待つ側に立つ。
		if _, err := f.j5.verify(t, &f.id); err != nil && !errors.Is(err, ErrRunInProgress) {
			t.Fatalf("read %d: VerifyAutoJ5: %v", i, err)
		}
		if len(f.j5.j5Inputs) != calls {
			t.Fatalf("read %d: J5 was invoked while the Linux CI wait is in progress: %s", i, f.lastInput(t))
		}
		if n := f.count(t, `SELECT COUNT(*) FROM hold`); n != 0 {
			t.Fatalf("read %d: holds = %d, want 0 (the Linux CI wait is not a record that won't arrive)", i, n)
		}
		if n := f.count(t, `SELECT COUNT(*) FROM operation WHERE state = ? AND closed_reason = ?`, string(OperationStateClosed), string(ClosedReasonSuperseded)); n != 0 {
			t.Fatalf("read %d: closed release operations = %d, want 0", i, n)
		}
	}
	if got := f.statusOf(t, f.id); got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
	if f.reflectEnded(t) {
		t.Error("the reflect request was ended while it waits for the Linux CI")
	}
}
