package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

// 反映の操作に付く問い（操作の問い）: 完了の課題の、承認済みの反映の操作に結び付いた上げる依頼が検査の失敗の待ち（fix・rerun を選べる answer の待ち）に居るとき、
// 承認も課題も変えずに問いを 1 件立て、オーナーの回答（flywheel answer <OP-ID>）を上げる依頼へ返す。実ストアと、上げるフローが出す形の待ちで確かめる。

// gateWait は上げるフローの検査の失敗の待ち（promotion-failed・linux-ci-failed）の契約の出力。形は internal/flow の契約の出力（requested_action の
// kind answer・decider any・options fix/rerun/abort・owner_text）と、待ちの詳細に載る落ちた出力の末尾。
func failedGateWait(gate string, options ...string) ContractLaunchOutput {
	if len(options) == 0 {
		options = []string{"fix", "rerun", "abort"}
	}
	situation := "main に入れる前の検査が落ちたため、取り込みを止めています。"
	if gate == "linux-ci-failed" {
		situation = "main に入れる前の Linux の CI が落ちたため、取り込みを止めています。"
	}
	return contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		st.RequestedAction = &ContractRequestedAction{
			Kind: "answer", Decider: "any", Options: options, RunRecordBasis: true, NoteOptions: []string{"fix"},
			Text: fmt.Sprintf("検査が落ちた [gate %s, unit main]\n--- FAIL: TestSomething\nexit status 1", gate),
			OwnerText: &ContractOwnerText{Situation: situation, Options: map[string]ContractOwnerOption{
				"fix":   {Label: "試験を直す", Effect: "直してから検査をやり直す"},
				"rerun": {Label: "もう一度検査する", Effect: "直さずに回し直す"},
				"abort": {Label: "やめる", Effect: "main に入れるのを中止する"},
			}},
		}
	})
}

// questionFixture は、反映の依頼が始まっている（上げる依頼が契約の実行にある）反映の段の入れ物。
type questionFixture struct{ *reflFixture }

func newQuestionFixture(t *testing.T, gate string) *questionFixture {
	t.Helper()
	f := &questionFixture{newReflFixture(t)}
	f.started(t)
	f.client.queue = nil
	f.client.last = failedGateWait(gate)
	return f
}

type questionCounts struct{ total, open, answered int }

func (f *questionFixture) counts(t *testing.T) questionCounts {
	t.Helper()
	var c questionCounts
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(closed_at IS NULL), 0), COALESCE(SUM(answer_option IS NOT NULL), 0) FROM operation_question`).Scan(&c.total, &c.open, &c.answered)
	})
	return c
}

func (f *questionFixture) opID() string { return formatOperationID(f.reflFixture.opID) }

func (f *questionFixture) answer(t *testing.T, option, text string) (*OperationAnswerResult, error) {
	t.Helper()
	att := ttyAttestationForTest(t, f.opID())
	return f.s.ExecuteOperationAnswer(context.Background(), OperationAnswerRequest{OperationID: f.opID(), Option: option, Text: text}, att, f.opts())
}

func (f *questionFixture) mustAnswer(t *testing.T, option, text string) *OperationAnswerResult {
	t.Helper()
	res, err := f.answer(t, option, text)
	if err != nil {
		t.Fatalf("ExecuteOperationAnswer(%s) error = %v", option, err)
	}
	return res
}

func (f *questionFixture) wantApprovedAndDone(t *testing.T) {
	t.Helper()
	st := f.state(t)
	if st.opState != "approved" || st.chStatus != "done" {
		t.Fatalf("operation = %s, challenge = %s, want approved and done", st.opState, st.chStatus)
	}
}

// 完了条件 1: promotion-failed・linux-ci-failed のどちらの待ちでも、反映の段を回すと、承認も課題の完了も保ち、上げる依頼を取り消さず、問いが 1 件だけ立つ。2 回回しても 1 件。
func TestOperationQuestion_AFailedGateWaitRaisesOneQuestionAndKeepsTheApproval(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{"promotion-failed", "linux-ci-failed"} {
		t.Run(gate, func(t *testing.T) {
			t.Parallel()
			f := newQuestionFixture(t, gate)
			for i := 0; i < 2; i++ {
				f.exec(t)
				f.wantApprovedAndDone(t)
			}
			if len(f.client.cancels) != 0 {
				t.Fatalf("cancels = %v, want none", f.client.cancels)
			}
			if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
				t.Fatalf("questions = %+v, want 1 open and unanswered", c)
			}
			var qs []OperationQuestion
			readForTest(t, f.s, func(tx *sql.Tx) (err error) {
				qs, err = listWaitingOperationQuestions(context.Background(), tx)
				return err
			})
			if len(qs) != 1 {
				t.Fatalf("waiting questions = %+v", qs)
			}
			q := qs[0]
			for _, want := range []string{"が落ちたため", "--- FAIL: TestSomething", "[gate " + gate} {
				if !strings.Contains(q.Reason, want) {
					t.Errorf("reason = %q, want it to contain %q", q.Reason, want)
				}
			}
			var ids []string
			for _, o := range q.Options {
				ids = append(ids, o.ID)
			}
			if strings.Join(ids, ",") != "fix,rerun,abort" || q.Options[0].Label != "試験を直す" || q.Options[0].Effect != "直してから検査をやり直す" {
				t.Errorf("options = %+v, want fix/rerun/abort with the owner_text labels (no land)", q.Options)
			}
		})
	}
}

// 完了条件 2: PR のチェックが失敗・未完了・0 件でも待ちへの答えに進む。PR が閉じた・中身が説明のつかない形で変わったときは、待ちに答えず、いまの結果になる。
func TestOperationQuestion_ChecksStateDoesNotMatterButAClosedPullRequestComesFirst(t *testing.T) {
	t.Parallel()
	checks := map[string][]UpstreamCheck{
		"failed":  {{Name: "ci", Status: "completed", Conclusion: "failure"}},
		"pending": {{Name: "ci", Status: "in_progress"}},
		"none":    nil,
	}
	for name, cs := range checks {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newQuestionFixture(t, "promotion-failed")
			f.fake.pr.Checks = cs
			f.exec(t)
			f.wantApprovedAndDone(t)
			if c := f.counts(t); c.open != 1 {
				t.Fatalf("questions = %+v, want 1 open", c)
			}
		})
	}
	t.Run("closed pull request", func(t *testing.T) {
		t.Parallel()
		f := newQuestionFixture(t, "promotion-failed")
		f.fake.pr.State = "closed"
		item := f.one(t)
		if item.Result != ExecutionResultClosed {
			t.Fatalf("result = %s, want closed", item.Result)
		}
		if c := f.counts(t); c.total != 0 {
			t.Fatalf("questions = %+v, want none", c)
		}
	})
	t.Run("head changed in an unexplained way", func(t *testing.T) {
		t.Parallel()
		f := newQuestionFixture(t, "promotion-failed")
		f.fake.pr.HeadSHA = "ffff"
		f.cmp.set(relHead, "ffff", withFiles(ahead(commit("m1", "main", "m0"), commit("ffff", "x", relHead)), UpstreamFile{Filename: "a", Patch: "p"}))
		item := f.one(t)
		if item.Result != ExecutionResultHeadChanged {
			t.Fatalf("result = %s, want head_changed", item.Result)
		}
		if c := f.counts(t); c.total != 0 {
			t.Fatalf("questions = %+v, want none", c)
		}
	})
}

// 完了条件 2: land も fix・rerun も無い待ちは、これまでどおり unsupported。
func TestOperationQuestion_AWaitWithoutFixOrRerunStaysUnsupported(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.client.last = failedGateWait("promotion-failed", "abort")
	if item := f.one(t); item.Result != ExecutionResultUnsupported {
		t.Fatalf("result = %s, want unsupported", item.Result)
	}
	if c := f.counts(t); c.total != 0 {
		t.Fatalf("questions = %+v, want none", c)
	}
}

// 完了条件 4: fix・rerun の回答は、選択と文が 1 回だけ上げる依頼の resume に渡り、問いは閉じる。同じ問いへの 2 回目の回答は断る。
func TestOperationQuestion_FixAndRerunAreReturnedOnceWithTheText(t *testing.T) {
	t.Parallel()
	for _, option := range []string{"fix", "rerun"} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()
			f := newQuestionFixture(t, "linux-ci-failed")
			f.exec(t)
			res := f.mustAnswer(t, option, "テスト X を直して")
			if res.DeliveryError != "" || res.Question.Open() || res.Question.HandedAt == nil || res.Question.ClosedReason != OperationQuestionClosedHanded {
				t.Fatalf("result = %+v, want handed and closed", res)
			}
			if len(f.client.resumes) != 1 {
				t.Fatalf("resumes = %v, want exactly 1", f.client.resumes)
			}
			joined := strings.Join(f.client.resumes[0], " ")
			for _, want := range []string{"--choice " + option, "--note テスト X を直して"} {
				if !strings.Contains(joined, want) {
					t.Errorf("resume = %q, want it to contain %q", joined, want)
				}
			}
			if strings.Contains(joined, "land") {
				t.Errorf("resume = %q, must not return land", joined)
			}
			f.wantApprovedAndDone(t)
			if _, err := f.answer(t, option, ""); err == nil {
				t.Fatal("a second answer was accepted, want an error")
			}
			if len(f.client.resumes) != 1 {
				t.Fatalf("resumes after a second answer = %v, want still 1", f.client.resumes)
			}
		})
	}
}

// 完了条件 4・手順 8: 再開に失敗しても回答は失わず、次の反映の段で送り直し、二重には送らない。
func TestOperationQuestion_AFailedResumeKeepsTheAnswerAndIsSentAgainOnce(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	f.client.resumeOut = ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}
	res := f.mustAnswer(t, "fix", "直して")
	if res.Question.HandedAt != nil || !res.Question.Open() || res.Question.Answer == nil {
		t.Fatalf("question = %+v, want answered, open and not handed", res.Question)
	}
	f.wantApprovedAndDone(t)
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %v, want 1 attempt", f.client.resumes)
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.exec(t)
	if len(f.client.resumes) != 2 {
		t.Fatalf("resumes = %v, want the answer sent again at the next stage", f.client.resumes)
	}
	f.client.last = contractOut(ContractStateRunning, nil, nil)
	f.exec(t)
	f.exec(t)
	if len(f.client.resumes) != 2 {
		t.Fatalf("resumes = %v, want no third send", f.client.resumes)
	}
	if c := f.counts(t); c.open != 0 {
		t.Fatalf("questions = %+v, want closed once handed", c)
	}
}

// 完了条件 4・手順 9: abort は残っている上げる依頼を取り消し、反映の操作を承認待ちへ戻す。課題は完了のまま。
func TestOperationQuestion_AbortCancelsTheRunAndReturnsTheOperationToPending(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	f.client.cancelOut = contractOut(ContractStateCancelled, nil, nil)
	f.mustAnswer(t, "abort", "")
	if len(f.client.cancels) != 1 {
		t.Fatalf("cancels = %v, want 1", f.client.cancels)
	}
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want none", f.client.resumes)
	}
	st := f.state(t)
	if st.opState != "pending" || st.chStatus != "done" {
		t.Fatalf("operation = %s, challenge = %s, want pending and done", st.opState, st.chStatus)
	}
	if c := f.counts(t); c.open != 0 {
		t.Fatalf("questions = %+v, want closed", c)
	}
}

// 手順 9: 取り消しのコマンドが失敗したら、その理由を残し、承認待ちへ戻す。
func TestOperationQuestion_AbortWithAFailingCancelRecordsTheReasonAndStillReturnsToPending(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	f.client.cancelOut = ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "cancel failed"}
	f.mustAnswer(t, "abort", "")
	f.wantOpState(t, "pending")
	if d := f.lastDetail(t); !strings.Contains(d, "could not cancel") {
		t.Fatalf("detail = %q, want the cancel failure kept", d)
	}
}

// 完了条件 4: 知らない選択肢（land・承認を含む）・問いの無い操作・根拠の無い --relayed・対話の印・不正な ID を断る。何も書かず、上げる依頼にも送らない。
func TestOperationQuestion_RefusesUnknownOptionsAndUnverifiedAnswers(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	ctx := context.Background()
	// 問いがまだ無い操作
	if _, err := f.answer(t, "fix", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("answer without a question: error = %v, want ErrNotFound", err)
	}
	f.exec(t)
	for _, option := range []string{"land", "approve", "承認", "nonsense", ""} {
		if _, err := f.answer(t, option, "land"); !errors.Is(err, ErrValidation) {
			t.Fatalf("answer %q: error = %v, want ErrValidation", option, err)
		}
		if _, err := f.s.PrepareOperationAnswer(ctx, f.opID(), option); !errors.Is(err, ErrValidation) {
			t.Fatalf("prepare %q: error = %v, want ErrValidation", option, err)
		}
	}
	if _, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationRelayed, actor: "alice"}, "s", f.opID()); !errors.Is(err, ErrRelayEvidenceMissing) {
		t.Fatalf("relayed without evidence: error = %v, want ErrRelayEvidenceMissing", err)
	}
	if _, err := Verify(ChannelInvoker, &fakeVerifier{method: VerificationNone, actor: "supervisor"}, "s", f.opID()); !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("invoker channel: error = %v, want ErrVerificationRejected", err)
	}
	chat, err := Verify(ChannelChat, NewChatMarkVerifier("session-1"), "s", f.opID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ExecuteOperationAnswer(ctx, OperationAnswerRequest{OperationID: f.opID(), Option: "fix"}, chat, f.opts()); !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("chat mark: error = %v, want ErrVerificationRejected", err)
	}
	if _, err := f.s.ExecuteOperationAnswer(ctx, OperationAnswerRequest{OperationID: f.opID(), Option: "fix"}, Attestation{}, f.opts()); !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("zero attestation: error = %v, want ErrVerificationRejected", err)
	}
	if _, err := f.s.ExecuteOperationAnswer(ctx, OperationAnswerRequest{OperationID: "OP-x", Option: "fix"}, ttyAttestationForTest(t, "OP-x"), f.opts()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("malformed id: error = %v, want ErrNotFound", err)
	}
	if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) || len(f.client.resumes) != 0 {
		t.Fatalf("questions = %+v, resumes = %v, want nothing recorded or sent", c, f.client.resumes)
	}
}

// 完了条件 4: 本人確認が relayed（会話の手がかり付き）なら、答えた者・経路・方式・手がかりを記録する。
func TestOperationQuestion_ARelayedAnswerKeepsTheEvidence(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	att := relayedAttestation(t, f.opID(), "sess-9", "直してと言った")
	f.client.resumeOut = ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "x"} // 記録だけを見る
	res, err := f.s.ExecuteOperationAnswer(context.Background(), OperationAnswerRequest{OperationID: f.opID(), Option: "fix"}, att, f.opts())
	if err != nil {
		t.Fatal(err)
	}
	a := res.Question.Answer
	if a == nil || a.AnsweredBy != "alice" || a.Channel != "cli" || a.Verification != string(VerificationRelayed) ||
		a.RelaySession == nil || *a.RelaySession != "sess-9" || a.RelayQuote == nil || *a.RelayQuote != "直してと言った" {
		t.Fatalf("answer = %+v, want alice/cli/relayed with the evidence", a)
	}
}

// 完了条件 5: 問いが開いている間、land は返らない（待ちに land の選択肢が同居していても）。回答を送り終えた後に待ちが進めば、その待ちに従って進む。
func TestOperationQuestion_NoLandWhileTheQuestionIsOpen(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	// fix・rerun に land が同居した待ち。land は選択肢に入れず、返さない。
	f.client.last = failedGateWait("promotion-failed", "fix", "rerun", "abort", "land")
	for i := 0; i < 3; i++ {
		f.exec(t)
	}
	q := f.mustWaiting(t)
	for _, o := range q.Options {
		if o.ID == "land" || o.ID == "approve" {
			t.Fatalf("options = %+v, want no land or approval", q.Options)
		}
	}
	for _, r := range f.client.resumes {
		if strings.Contains(strings.Join(r, " "), "land") {
			t.Fatalf("resume %v returned land while the question was open", r)
		}
	}
	if _, err := f.answer(t, "land", ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("answering land: error = %v, want ErrValidation", err)
	}
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want none", f.client.resumes)
	}
}

func (f *questionFixture) mustWaiting(t *testing.T) OperationQuestion {
	t.Helper()
	var qs []OperationQuestion
	readForTest(t, f.s, func(tx *sql.Tx) (err error) {
		qs, err = listWaitingOperationQuestions(context.Background(), tx)
		return err
	})
	if len(qs) != 1 {
		t.Fatalf("waiting questions = %+v, want 1", qs)
	}
	return qs[0]
}

// 手順 6: 待ちが外から進んだ・承認が取り消された・課題が完了から戻された（取り下げられた）ときは、開いている問いを閉じる。
func TestOperationQuestion_IsClosedWhenTheWaitMovesOnOrTheApprovalIsGone(t *testing.T) {
	t.Parallel()
	t.Run("the wait moved on", func(t *testing.T) {
		t.Parallel()
		f := newQuestionFixture(t, "promotion-failed")
		f.exec(t)
		f.client.last = contractOut(ContractStateRunning, nil, nil)
		f.exec(t)
		if c := f.counts(t); c.open != 0 || c.total != 1 {
			t.Fatalf("questions = %+v, want closed", c)
		}
		f.wantApprovedAndDone(t)
	})
	t.Run("a new wait of the same run is a new question", func(t *testing.T) {
		t.Parallel()
		f := newQuestionFixture(t, "promotion-failed")
		f.exec(t)
		f.mustAnswer(t, "rerun", "")
		f.client.last = failedGateWait("linux-ci-failed")
		f.exec(t)
		if c := f.counts(t); c.total != 2 || c.open != 1 {
			t.Fatalf("questions = %+v, want the first handed and a new open one", c)
		}
	})
	for name, sqlText := range map[string]string{
		"approval revoked": `UPDATE operation SET state = 'pending' WHERE id = ?`,
		"op closed":        `UPDATE operation SET state = 'closed' WHERE id = ?`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newQuestionFixture(t, "promotion-failed")
			f.exec(t)
			writeForTest(t, f.s, func(tx *sql.Tx) error { _, err := tx.Exec(sqlText, f.reflFixture.opID); return err })
			if _, err := f.s.ExecuteReleases(context.Background(), nil, f.opts()); err != nil {
				t.Fatal(err)
			}
			if c := f.counts(t); c.open != 0 {
				t.Fatalf("questions = %+v, want closed", c)
			}
			if _, err := f.answer(t, "fix", ""); !errors.Is(err, ErrNotFound) {
				t.Fatalf("answer: error = %v, want ErrNotFound", err)
			}
		})
	}
	t.Run("challenge reopened", func(t *testing.T) {
		t.Parallel()
		f := newQuestionFixture(t, "promotion-failed")
		f.exec(t)
		writeForTest(t, f.s, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE challenge SET status = 'in_progress' WHERE id = ?`, f.cid)
			return err
		})
		if w := f.waitingNow(t); len(w) != 0 {
			t.Fatalf("waiting questions = %+v, want none once the challenge is not done", w)
		}
		if _, err := f.s.ExecuteReleases(context.Background(), nil, f.opts()); err != nil {
			t.Fatal(err)
		}
		if c := f.counts(t); c.open != 0 {
			t.Fatalf("questions = %+v, want closed", c)
		}
	})
}

func (f *questionFixture) waitingNow(t *testing.T) []OperationQuestion {
	t.Helper()
	var qs []OperationQuestion
	readForTest(t, f.s, func(tx *sql.Tx) (err error) {
		qs, err = listWaitingOperationQuestions(context.Background(), tx)
		return err
	})
	return qs
}

// 手順 11: 「直す」と答えた記録を、操作・契約の実行・時刻から引ける。
func TestOperationQuestion_FixAnswersCanBeLookedUp(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	f.mustAnswer(t, "fix", "")
	f.client.last = failedGateWait("promotion-failed")
	f.exec(t)
	f.mustAnswer(t, "rerun", "")
	got, err := f.s.OperationFixAnswers(context.Background(), f.opID())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].OperationID != f.opID() || got[0].ContractRunID == 0 || got[0].AnsweredAt.IsZero() {
		t.Fatalf("fix answers = %+v, want exactly the fix answer", got)
	}
}

// 完了条件 3: status・show に、問い（理由・選択肢）が出て、承認の行には出ず、回答の後に消える。
func TestOperationQuestion_AppearsInOverviewAndShowAndLeavesAfterTheAnswer(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	ctx := context.Background()
	ov, err := f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.OperationQuestions) != 1 || ov.OperationQuestions[0].ChallengeTitle == "" || len(ov.OperationQuestions[0].Options) != 3 {
		t.Fatalf("overview questions = %+v", ov.OperationQuestions)
	}
	for _, op := range ov.NeedsHumanOperations {
		t.Errorf("approval row %+v listed while the operation is approved", op)
	}
	d, err := f.s.GetChallenge(ctx, formatChallengeID(f.cid))
	if err != nil || len(d.OperationQuestions) != 1 {
		t.Fatalf("show challenge: %v, questions = %+v", err, d.OperationQuestions)
	}
	od, err := f.s.GetOperation(ctx, f.opID(), nil)
	if err != nil || len(od.Questions) != 1 {
		t.Fatalf("show operation: %v, questions = %+v", err, od.Questions)
	}
	f.mustAnswer(t, "fix", "x")
	ov, err = f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.OperationQuestions) != 0 {
		t.Fatalf("overview questions = %+v, want none after the answer", ov.OperationQuestions)
	}
	d, _ = f.s.GetChallenge(ctx, formatChallengeID(f.cid))
	if len(d.OperationQuestions) != 1 || d.OperationQuestions[0].Answer == nil || d.OperationQuestions[0].Answer.Option != "fix" {
		t.Fatalf("show after the answer = %+v, want the answer kept", d.OperationQuestions)
	}
}

// 承認の記録の無い反映の操作（pending）は、問いの有無によらず main に入らない。
func TestOperationQuestion_APendingOperationIsNeverExecuted(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE operation SET state = 'pending' WHERE id = ?`, f.reflFixture.opID)
		return err
	})
	res, err := f.s.ExecuteReleases(context.Background(), []string{f.opID()}, f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 || len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedNotExecutable {
		t.Fatalf("result = %+v, want not_executable", res)
	}
	for _, r := range f.client.resumes {
		if strings.Contains(strings.Join(r, " "), "land") {
			t.Fatalf("resume %v returned land", r)
		}
	}
}

// 完了条件 6: 前の版（85 とその前）のストアは、移行で表が足されるだけで既存の行は変わらず、問いを持たない。その版の書き出しも読み込める。書き出し→読み込みで問いの全列が往復する。
func TestOperationQuestion_MigrationKeepsExistingRowsAndExportRoundTrips(t *testing.T) {
	for _, from := range []int{82, operationQuestionSchemaVersion - 1} {
		t.Run(fmt.Sprintf("from version %d", from), func(t *testing.T) { testOperationQuestionBeforeMigration(t, from) })
	}
	t.Run("round trip", func(t *testing.T) {
		f := newQuestionFixture(t, "promotion-failed")
		f.exec(t)
		f.client.resumeOut = ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "x"}
		att := relayedAttestation(t, f.opID(), "sess-1", "直して")
		if _, err := f.s.ExecuteOperationAnswer(context.Background(), OperationAnswerRequest{OperationID: f.opID(), Option: "fix", Text: "添え書き"}, att, f.opts()); err != nil {
			t.Fatal(err)
		}
		data := mustExport(t, f.s)
		dst, _ := newWorkspaceStore(t)
		if _, err := dst.Import(context.Background(), data); err != nil {
			t.Fatal(err)
		}
		var a, b []OperationQuestion
		for s, out := range map[*Store]*[]OperationQuestion{f.s: &a, dst: &b} {
			readForTest(t, s, func(tx *sql.Tx) (err error) {
				*out, err = listOperationQuestionsWhere(context.Background(), tx, "1 = 1")
				return err
			})
		}
		if len(a) != 1 || len(b) != 1 || !reflect.DeepEqual(a, b) || b[0].Answer == nil || b[0].Answer.Text != "添え書き" || b[0].Answer.RelayQuote == nil {
			t.Fatalf("questions after the round trip = %+v, want %+v", b, a)
		}
		if again := mustExport(t, dst); string(again) != string(data) {
			t.Error("export of the imported store differs")
		}
	})
}

func testOperationQuestionBeforeMigration(t *testing.T, from int) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	coretest.CreateStoreAtSchema(t, ws, from)
	db, err := store.OpenExisting(storeDBPath(ws), ms[:from])
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000Z"
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('t', 'done', 'tester', '` + at + `', '` + at + `')`,
			`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at) VALUES (1, 'release', 'r', 'o/r#2', 'approved', 2, '` + at + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	data := mustExport(t, &Store{db: db, workspace: ws})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, s *Store) {
		t.Helper()
		var op, version, questions int
		var state string
		readForTest(t, s, func(tx *sql.Tx) error {
			if err := tx.QueryRow(`SELECT COUNT(*), MAX(version), MAX(state) FROM operation`).Scan(&op, &version, &state); err != nil {
				return err
			}
			return tx.QueryRow(`SELECT COUNT(*) FROM operation_question`).Scan(&questions)
		})
		if op != 1 || version != 2 || state != "approved" || questions != 0 {
			t.Fatalf("operations = %d (version %d, state %s), questions = %d, want the row unchanged and no question", op, version, state, questions)
		}
	}
	t.Run("migrate", func(t *testing.T) {
		r, err := MigrateWorkspace(ctx, ws)
		if err != nil || r.FromVersion != from || r.ToVersion < operationQuestionSchemaVersion {
			t.Fatalf("migration %+v: %v", r, err)
		}
		s, err := OpenWorkspace(ws)
		must(t, err)
		defer func() { _ = s.Close() }()
		check(t, s)
	})
	t.Run("import", func(t *testing.T) {
		dst, _ := newWorkspaceStore(t)
		if got, err := dst.Import(ctx, data); err != nil || got != from {
			t.Fatalf("import: version %d, err %v", got, err)
		}
		check(t, dst)
	})
}

// レビュー指摘: フローが再開を受け付けず同じ待ちに残ったときは、回答を送信済みにせず、次の段で送り直す。
func TestOperationQuestion_ARefusedResumeThatLeavesTheSameWaitIsNotMarkedHanded(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	f.client.resumeOut = failedGateWait("promotion-failed") // 同じ待ちのまま正常に返る
	res := f.mustAnswer(t, "fix", "")
	if res.Question.HandedAt != nil || !res.Question.Open() {
		t.Fatalf("question = %+v, want still open and not handed", res.Question)
	}
	if c := f.counts(t); c.total != 1 {
		t.Fatalf("questions = %+v, want no new question", c)
	}
}

// レビュー指摘: 同じ実行の中で別の検査の待ちに替わったら、古い問いと未送信の回答を流用せず、別の問いにする。
func TestOperationQuestion_AnotherWaitOfTheSameRunIsANewQuestion(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	f.client.resumeOut = failedGateWait("promotion-failed")
	f.mustAnswer(t, "fix", "")
	f.client.last = failedGateWait("linux-ci-failed")
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.exec(t)
	if c := f.counts(t); c.total != 2 || c.open != 1 || c.answered != 1 {
		t.Fatalf("questions = %+v, want the old one closed and a new unanswered one", c)
	}
	for _, r := range f.client.resumes[1:] {
		t.Fatalf("resume %v sent the old answer to the new wait", r)
	}
}

// レビュー指摘: 「やめる」は、待ちが外から進んでいても、上流を読めなくても、取り消して承認待ちへ戻す。
func TestOperationQuestion_AbortSurvivesAMovedWaitAndAnUpstreamFailure(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	// 回答を記録した直後に、上流が読めない・待ちが進んだ状態にする。
	f.fake.getErr = errors.New("github down")
	f.client.last = contractOut(ContractStateRunning, nil, nil)
	f.client.cancelOut = contractOut(ContractStateCancelled, nil, nil)
	f.mustAnswer(t, "abort", "")
	st := f.state(t)
	if st.opState != "pending" || st.chStatus != "done" || len(f.client.cancels) != 1 {
		t.Fatalf("operation = %s, challenge = %s, cancels = %v, want pending, done and 1 cancel", st.opState, st.chStatus, f.client.cancels)
	}
}

// レビュー指摘: 本人確認で示した問いと違う問いには、回答を記録しない。
func TestOperationQuestion_AnAnswerForAnotherQuestionIsRefused(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	f.exec(t)
	p, err := f.s.PrepareOperationAnswer(context.Background(), f.opID(), "fix")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.ExecuteOperationAnswer(context.Background(), OperationAnswerRequest{OperationID: f.opID(), Option: "fix", QuestionID: p.QuestionID + 1},
		ttyAttestationForTest(t, f.opID()), f.opts())
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if c := f.counts(t); c.answered != 0 {
		t.Fatalf("questions = %+v, want none answered", c)
	}
}

// レビュー指摘: 回数を使い切った選択肢は、選ぶと失敗で終わる旨の説明にする。
func TestOperationQuestion_ExhaustedOptionsCarryTheWarning(t *testing.T) {
	t.Parallel()
	ra := ContractRequestedAction{Kind: "answer", Options: []string{"fix", "rerun", "abort"}, OwnerText: &ContractOwnerText{Options: map[string]ContractOwnerOption{
		"fix": {Label: "直す", Effect: "e", Exhausted: exhaustedFail}}}}
	d := draftOperationQuestion(&ra, true)
	if d.options[0].Effect != exhaustedFailEffect {
		t.Fatalf("effect = %q, want the exhausted warning", d.options[0].Effect)
	}
}
