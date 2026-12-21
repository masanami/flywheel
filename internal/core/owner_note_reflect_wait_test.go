package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// 完了の前の「検査の失敗の待ち」（上げる依頼の待ちを写した保留。理由 contract_stopped）への、オーナーの回答も owner_note に入る。
// 待ちへの回答を返すと wait_hold_id は外れるので、保留を立てた run が上げる依頼のもの（run.reflect）かで見分ける。

func TestOwnerNote_AnswersToTheUpRequestWaitHoldsAreCollectedInOrderAndTheTaskRunOnesAreNot(t *testing.T) {
	t.Parallel()
	f := newEndedFixture(t)
	cid := f.cid
	var reflectRun int64
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT id FROM run WHERE challenge_id = ? AND reflect = 1 ORDER BY id LIMIT 1`, cid).Scan(&reflectRun)
	})
	var taskRun int64
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO run (challenge_id, kind, judgment, challenge_version, plan_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, task_id, reflect)
			VALUES (?, 'contract', NULL, 1, 1, 's', 1, 'h', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:01.000Z', 'succeeded', 1000000, 'impl', 0, NULL, 0)`, cid)
		if err != nil {
			return err
		}
		taskRun, err = res.LastInsertId()
		return err
	})
	const opts = `[{"id":"o1","label":"fix","description":""},{"id":"o2","label":"abort","description":""}]`
	insert := func(run int64, question, answer, option, raised, answered string) {
		writeForTest(t, f.s, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, answered_by, reason, answered_channel, answered_verification, run_id, options, answer_option)
				VALUES (?, ?, 'in_progress', ?, ?, ?, 'alice', 'contract_stopped', 'cli', 'tty_confirm', ?, ?, ?)`, cid, question, raised, answer, answered, run, opts, option)
			return err
		})
	}
	insert(reflectRun, "昇格前の検査の待ち", "fix\n上げる前の文 A", "o1", "2026-01-01T00:00:00.000Z", "2026-01-01T00:10:00.000Z")
	insert(taskRun, "タスクの実行の止まり", "fix\nタスクの文 B", "o1", "2026-01-01T00:20:00.000Z", "2026-01-01T00:30:00.000Z")
	insert(reflectRun, "やめた待ち", "abort", "o2", "2026-01-01T00:40:00.000Z", "2026-01-01T00:50:00.000Z")
	insert(reflectRun, "二つ目の待ち", "fix\n上げる前の文 C", "o1", "2026-01-01T01:00:00.000Z", "2026-01-01T01:10:00.000Z")

	f.client.last = realFailedRun(t, "sync_conflict.json", true)
	f.exec(t)
	f.client.echoRunning = true
	f.mustAnswer(t, "retry", "完了の後の文 D")
	if len(f.client.starts) != 2 {
		t.Fatalf("starts = %d, want a restart", len(f.client.starts))
	}
	note := ownerNoteOf(t, f.client.starts[1])
	head, _, _ := strings.Cut(note, "## 参考")
	ia, ic, id := strings.Index(head, "上げる前の文 A"), strings.Index(head, "上げる前の文 C"), strings.Index(head, "完了の後の文 D")
	if ia < 0 || ic < 0 || id < 0 || ia >= ic || ic >= id {
		t.Fatalf("owner section = %q, want A, C, D in this order", head)
	}
	if strings.Contains(note, "タスクの文 B") || strings.Contains(note, "タスクの実行の止まり") {
		t.Fatalf("owner_note has the task run's hold:\n%s", note)
	}
	if strings.Contains(note, "やめた待ち") {
		t.Fatalf("owner_note has the aborted answer:\n%s", note)
	}
	if !strings.Contains(note, "昇格前の検査の待ち") {
		t.Fatalf("owner_note lacks the question of the wait:\n%s", note)
	}
}

// form: cli の接続で、待ちが「直す」の添え書きを受けないとき: 待ちの問いは、文が渡らないことを書く。文つきの「直す」は、何も記録せず理由を返して断る
// （取り消して上げ直しても文は届かない）。回答は記録されず、問いは開いたまま。
func TestOperationQuestion_ACliConnectorRefusesAFixWithTextAndSaysSo(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.client.last.Status.RequestedAction.NoteOptions = nil // 待ちが「直す」の添え書きを受けない
	f.exec(t)
	q := f.lastQuestion(t)
	if !strings.Contains(q.Reason, "form: cli") || !strings.Contains(q.Reason, "渡りません") {
		t.Fatalf("reason = %q, want the notice that the text is not passed", q.Reason)
	}
	if q.Options[0].AcceptsNote {
		t.Fatalf("option %+v accepts a note", q.Options[0])
	}
	_, err := f.answer(t, "fix", "ここを直して")
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "form: cli") {
		t.Fatalf("answer error = %v, want a validation error with the reason", err)
	}
	if got := f.lastQuestion(t); got.Answer != nil || got.ID != q.ID {
		t.Fatalf("question = %+v, want it untouched and unanswered", got)
	}
	if len(f.client.cancels) != 0 || len(f.client.resumes) != 0 || len(f.client.starts) != 1 {
		t.Fatalf("calls: cancels=%v resumes=%v starts=%d, want none beyond the first start", f.client.cancels, f.client.resumes, len(f.client.starts))
	}
	// 文の無い「直す」は、これまでどおり記録して送る。
	if _, err := f.answer(t, "fix", ""); err != nil {
		t.Fatalf("answer without text = %v", err)
	}
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %v, want the plain fix sent", f.client.resumes)
	}
}

// form: cli の「回答を付けて上げ直す」の説明は、文が直す AI へ渡るとは書かない。flow は渡ると書く。
func TestEndedQuestion_TheRetryEffectDoesNotClaimTheTextReachesTheAIForCli(t *testing.T) {
	t.Parallel()
	cli := draftEndedOperationQuestion("sync_conflict", &ContractRunReport{}, &Connector{Form: ConnectorFormCLI})
	flow := draftEndedOperationQuestion("sync_conflict", &ContractRunReport{}, &Connector{Form: ConnectorFormFlow})
	if strings.Contains(cli.options[0].Effect, "直す AI へ渡る") || !strings.Contains(cli.options[0].Effect, "渡らない") {
		t.Fatalf("cli effect = %q", cli.options[0].Effect)
	}
	if !strings.Contains(flow.options[0].Effect, "直す AI へ渡る") {
		t.Fatalf("flow effect = %q", flow.options[0].Effect)
	}
}

// ---- 完了の前: 上げる依頼の待ちへの文つきの「直す」 ----

func newFlowUpFixture(t *testing.T) (*contractFixture, string) {
	t.Helper()
	f, id := newUpFixture(t, flowMultiConnectorsJSON())
	f.s.SetFlowExecutable(flowTestExe)
	return f, id
}

func fixWaitOut(noteOptions []string) ContractLaunchOutput {
	return contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "any", Text: "検査が落ちた promotion-red-output",
			Options: []string{"fix", "rerun"}, NoteOptions: noteOptions}
	})
}

func (f *contractFixture) answerUpWait(t *testing.T, id, option, note string) {
	t.Helper()
	fixedActor(t, "alice")
	ctx := context.Background()
	prev, err := f.s.PrepareAnswerHold(ctx, id, "", note, option, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.ExecuteAnswer(ctx, AnswerRequest{ChallengeID: id, ExpectedVersion: prev.Version, Answer: note, Option: option}, verifiedAttestationForTest(t, id)); err != nil {
		t.Fatal(err)
	}
}

// 受けない待ち（note_options に fix が無い）への文つきの「直す」: resume を呼ばず、依頼を 1 回取り消す。次に始める依頼の owner_note に、問いと回答が入る。
func TestUpRequestWait_AFixWithTextAtAWaitWithoutTheNoteCancelsInsteadOfResumingAndTheNoteReachesTheNextRequest(t *testing.T) {
	t.Parallel()
	f, id := newFlowUpFixture(t)
	f.runDelegationStage(t, nil)
	if len(f.client.starts) != 1 {
		t.Fatalf("starts = %v, want the up request", f.client.starts)
	}
	f.client.echoRunning = false
	f.readWith(t, fixWaitOut(nil))
	f.answerUpWait(t, id, "o1", "テスト X を直して")
	f.client.cancelOut = contractOut(ContractStateCancelled, nil, nil)
	f.readWith(t, fixWaitOut(nil))
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, the text must not be dropped by resuming", f.client.resumes)
	}
	if len(f.client.cancels) != 1 {
		t.Fatalf("cancels = %v, want 1", f.client.cancels)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run WHERE kind = 'reflect' AND external_run_id = 'ext-1' AND ended_at IS NOT NULL`); n != 1 {
		t.Fatal("the cancelled up request is still open")
	}
	// 次の周で、新しい依頼が 1 回だけ始まり、owner_note に問いと回答が入る。
	f.client.startOut = contractOut(ContractStateRunning, nil, nil)
	f.runDelegationStage(t, nil)
	f.runDelegationStage(t, nil)
	if len(f.client.starts) != 2 {
		t.Fatalf("starts = %d, want exactly one new request", len(f.client.starts))
	}
	note := ownerNoteOf(t, f.client.starts[1])
	if !strings.Contains(note, "テスト X を直して") || !strings.Contains(note, "promotion-red-output") {
		t.Fatalf("owner_note = %q, want the text and the question", note)
	}
}

// 受ける待ち（note_options に fix がある）と、文の無い「直す」は、これまでどおり resume で返す。
func TestUpRequestWait_AFixThatTheWaitAcceptsOrWithoutTextIsResumed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		noteOptions []string
		note        string
	}{
		{"待ちが文を受ける", []string{"fix"}, "文つき"},
		{"文の無い直す", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f, id := newFlowUpFixture(t)
			f.runDelegationStage(t, nil)
			f.client.echoRunning = false
			f.readWith(t, fixWaitOut(c.noteOptions))
			f.answerUpWait(t, id, "o1", c.note)
			f.readWith(t, fixWaitOut(c.noteOptions))
			if len(f.client.cancels) != 0 || len(f.client.resumes) != 1 {
				t.Fatalf("cancels = %v, resumes = %v, want the answer resumed", f.client.cancels, f.client.resumes)
			}
		})
	}
}

// 取り消しに失敗したときは、回答を失わない（保留との結び付きを残し、次の確認が取り消しからやり直す）。resume は呼ばない。
func TestUpRequestWait_AFailedCancelKeepsTheAnswerAndTriesAgain(t *testing.T) {
	t.Parallel()
	f, id := newFlowUpFixture(t)
	f.runDelegationStage(t, nil)
	f.client.echoRunning = false
	f.readWith(t, fixWaitOut(nil))
	f.answerUpWait(t, id, "o1", "文")
	f.client.cancelOut = contractOut(ContractStateWaiting, nil, nil) // 取り消せなかった（終わりの状態でない）
	f.readWith(t, fixWaitOut(nil))
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run WHERE kind = 'reflect' AND external_run_id = 'ext-1' AND ended_at IS NOT NULL`); n != 0 {
		t.Fatal("the up request was ended though the cancel did not finish")
	}
	f.client.cancelOut = contractOut(ContractStateCancelled, nil, nil)
	f.readWith(t, fixWaitOut(nil))
	if len(f.client.cancels) != 2 || len(f.client.resumes) != 0 {
		t.Fatalf("cancels = %d, resumes = %d, want the cancel retried and no resume", len(f.client.cancels), len(f.client.resumes))
	}
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run WHERE kind = 'reflect' AND external_run_id = 'ext-1' AND ended_at IS NOT NULL`); n != 1 {
		t.Fatal("the up request is still open after the cancel went through")
	}
}

// form: cli の接続は、取り消して上げ直しても文が届かないので、文つきの「直す」を取り消さず、これまでどおり resume で返す（届かなかった文は残る）。
func TestUpRequestWait_ACliConnectorDoesNotCancelForTheText(t *testing.T) {
	t.Parallel()
	f, id := newUpFixture(t, upConnectorsJSON())
	f.runDelegationStage(t, nil)
	f.client.echoRunning = false
	f.readWith(t, fixWaitOut(nil))
	f.answerUpWait(t, id, "o1", "文")
	f.readWith(t, fixWaitOut(nil))
	if len(f.client.cancels) != 0 || len(f.client.resumes) != 1 {
		t.Fatalf("cancels = %v, resumes = %v, want the answer resumed without a cancel", f.client.cancels, f.client.resumes)
	}
}
