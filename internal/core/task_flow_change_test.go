package core

// このファイルは、未着手のタスクの操作とフローの付け替え（ChangeTaskFlow）を、実ストア・偽の契約のコマンドで確かめる。

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// taskFlowFixture は、flow の形の委譲先に操作 impl（ticket）と light（ticket-light）を持つ宣言と、未着手のタスク 1 個
// （操作 impl・フロー ticket）の進行中の課題を作る。
func taskFlowFixture(t *testing.T) *contractFixture {
	t.Helper()
	js := strings.Replace(flowOneRepoConnectorsJSON(""),
		`"operations": [`, `"operations": [{"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"}, `, 1)
	f := newContractFixtureWith(t, js)
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket', flow_reason = '計画のときの理由'`); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *contractFixture) soleTaskID(t *testing.T) string {
	t.Helper()
	return f.queryString(t, `SELECT 'T-' || id FROM task`).String
}

func (f *contractFixture) changeTaskFlow(t *testing.T, operation, reason string, att Attestation) (*Task, error) {
	t.Helper()
	id := f.soleTaskID(t)
	pre, err := f.s.PrepareTaskFlowChange(context.Background(), f.conn, id, operation, reason)
	if err != nil {
		return nil, err
	}
	return f.s.ChangeTaskFlow(context.Background(), f.conn, TaskFlowChangeRequest{
		TaskID: id, Operation: operation, Reason: reason, ExpectedOperation: pre.Operation, ExpectedFlow: pre.PlannedFlow,
	}, att)
}

func (f *contractFixture) taskFlowLogs(t *testing.T) int64 {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'task_flow'`)
}

// 未着手のタスクは、操作・フロー・理由がそろって変わり、作業ログに前後の値が残る。計画の承認・枠・課題の状態は変わらない。
func TestChangeTaskFlow_PendingTaskChangesAndLogsBeforeAfter(t *testing.T) {
	t.Parallel()
	f := taskFlowFixture(t)
	fixedActor(t, "alice")
	id := f.soleTaskID(t)
	budgets := f.queryString(t, `SELECT COALESCE(budget_impl_micros, -1) || '/' || COALESCE(budget_review_micros, -1) FROM task`).String
	approvals := f.count(t, `SELECT COUNT(*) FROM approval`)
	version := f.count(t, `SELECT version FROM challenge`)

	got, err := f.changeTaskFlow(t, "light", "  小さな変更なので簡易で足りる \n", ttyAttestationForTest(t, id))
	if err != nil {
		t.Fatalf("ChangeTaskFlow() error = %v", err)
	}
	if got.Operation != "light" || got.PlannedFlow != "ticket-light" || got.FlowReason != "小さな変更なので簡易で足りる" || got.Status != TaskStatusPending {
		t.Fatalf("task = %+v", got)
	}
	if b := f.queryString(t, `SELECT COALESCE(budget_impl_micros, -1) || '/' || COALESCE(budget_review_micros, -1) FROM task`).String; b != budgets {
		t.Errorf("budgets = %s, want unchanged %s", b, budgets)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM approval`); n != approvals {
		t.Errorf("approvals = %d, want unchanged %d", n, approvals)
	}
	if st := f.queryString(t, `SELECT status FROM challenge`).String; st != string(StatusInProgress) {
		t.Errorf("challenge status = %s, want in_progress", st)
	}
	if v := f.count(t, `SELECT version FROM challenge`); v != version {
		t.Errorf("challenge version = %d, want unchanged %d", v, version)
	}
	acts := activitiesFor(t, f.s, f.cid)
	last := acts[len(acts)-1]
	if last.Entity != "task" || last.EntityID != id || last.Action != "task_flow" || last.Channel != "cli" || last.Verification != "tty_confirm" || last.Actor != "alice" {
		t.Fatalf("activity = %+v", last)
	}
	for _, want := range []string{`"operation":"impl"`, `"planned_flow":"ticket"`, `"flow_reason":"計画のときの理由"`} {
		if !strings.Contains(string(last.Before), want) {
			t.Errorf("before = %s, want %s", last.Before, want)
		}
	}
	for _, want := range []string{`"operation":"light"`, `"planned_flow":"ticket-light"`, `"flow_reason":"小さな変更なので簡易で足りる"`} {
		if !strings.Contains(string(last.After), want) {
			t.Errorf("after = %s, want %s", last.After, want)
		}
	}
}

// 対話で受けた付け替えは、会話の識別と発言の要旨を作業ログに残す。
func TestChangeTaskFlow_RelayedRecordsEvidence(t *testing.T) {
	t.Parallel()
	f := taskFlowFixture(t)
	att, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationRelayed, actor: "alice", evidence: RelayEvidence{Session: "sess-1", Quote: "簡易へ切り替えて"}}, "s", f.soleTaskID(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.changeTaskFlow(t, "light", "理由", att); err != nil {
		t.Fatal(err)
	}
	acts := activitiesFor(t, f.s, f.cid)
	last := acts[len(acts)-1]
	if last.Verification != "relayed" || !strings.Contains(string(last.After), `"relay_session":"sess-1"`) || !strings.Contains(string(last.After), `"relay_quote":"簡易へ切り替えて"`) {
		t.Errorf("activity = %+v after=%s", last, last.After)
	}
}

// 付け替えた後の委譲は、新しいフローで始まる。
func TestChangeTaskFlow_DelegationStartsWithTheNewFlow(t *testing.T) {
	t.Parallel()
	f := taskFlowFixture(t)
	if _, err := f.changeTaskFlow(t, "light", "理由", ttyAttestationForTest(t, f.soleTaskID(t))); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(f.client.starts) != 1 {
		t.Fatalf("starts = %v, want one", f.client.starts)
	}
	cmd := f.client.starts[0]
	if got := cmd[len(cmd)-1]; got != "ticket-light" {
		t.Errorf("last arg = %q, want ticket-light", got)
	}
}

// 作業中・検証中・済み・取りやめ・引き取り中のタスクは拒み、何も書かない。
func TestChangeTaskFlow_RejectsTasksThatAreNotPending(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]string{
		"in_progress": `UPDATE task SET status = 'in_progress'`,
		"verifying":   `UPDATE task SET status = 'verifying'`,
		"done":        `UPDATE task SET status = 'done'`,
		"cancelled":   `UPDATE task SET status = 'cancelled'`,
		"taken_over":  `UPDATE task SET taken_over_at = '2026-12-13T00:00:00.000Z'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := taskFlowFixture(t)
			if _, err := f.exec(set); err != nil {
				t.Fatal(err)
			}
			id := f.soleTaskID(t)
			if _, err := f.s.PrepareTaskFlowChange(context.Background(), f.conn, id, "light", "理由"); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("Prepare err = %v, want ErrInvalidTransition", err)
			}
			_, err := f.s.ChangeTaskFlow(context.Background(), f.conn, TaskFlowChangeRequest{TaskID: id, Operation: "light", Reason: "理由", ExpectedOperation: "impl", ExpectedFlow: "ticket"}, ttyAttestationForTest(t, id))
			if !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("Change err = %v, want ErrInvalidTransition", err)
			}
			if got := f.queryString(t, `SELECT operation || '/' || planned_flow FROM task`).String; got != "impl/ticket" {
				t.Errorf("task = %s, want unchanged", got)
			}
			if n := f.taskFlowLogs(t); n != 0 {
				t.Errorf("task_flow logs = %d, want 0", n)
			}
		})
	}
}

// 宣言に無い操作・空の理由・無いタスクは拒み、何も書かない。
func TestChangeTaskFlow_RejectsUndeclaredOperationBlankReasonAndUnknownTask(t *testing.T) {
	t.Parallel()
	f := taskFlowFixture(t)
	id := f.soleTaskID(t)
	att := ttyAttestationForTest(t, id)
	if _, err := f.changeTaskFlow(t, "nope", "理由", att); !errors.Is(err, ErrValidation) {
		t.Errorf("undeclared operation err = %v, want ErrValidation", err)
	}
	if _, err := f.changeTaskFlow(t, "light", " \n", att); !errors.Is(err, ErrValidation) {
		t.Errorf("blank reason err = %v, want ErrValidation", err)
	}
	_, err := f.s.ChangeTaskFlow(context.Background(), f.conn, TaskFlowChangeRequest{TaskID: id, Operation: "nope", Reason: "理由", ExpectedOperation: "impl", ExpectedFlow: "ticket"}, att)
	if !errors.Is(err, ErrValidation) {
		t.Errorf("Change undeclared err = %v, want ErrValidation", err)
	}
	if _, err := f.s.PrepareTaskFlowChange(context.Background(), f.conn, "T-999", "light", "理由"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown task err = %v, want ErrNotFound", err)
	}
	if n := f.taskFlowLogs(t); n != 0 {
		t.Errorf("task_flow logs = %d, want 0", n)
	}
}

// 要約の後に値が変わっていれば conflict、対象の違う本人確認・画面の経路は拒む。同じ値への付け替えは何も書かずに成功する。
func TestChangeTaskFlow_ConflictVerificationAndSameValue(t *testing.T) {
	t.Parallel()
	f := taskFlowFixture(t)
	id := f.soleTaskID(t)
	req := TaskFlowChangeRequest{TaskID: id, Operation: "light", Reason: "理由", ExpectedOperation: "impl", ExpectedFlow: "ticket-light"}
	if _, err := f.s.ChangeTaskFlow(context.Background(), f.conn, req, ttyAttestationForTest(t, id)); !errors.Is(err, ErrConflict) {
		t.Errorf("stale expected err = %v, want ErrConflict", err)
	}
	req.ExpectedFlow = "ticket"
	if _, err := f.s.ChangeTaskFlow(context.Background(), f.conn, req, ttyAttestationForTest(t, "T-999")); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("wrong target err = %v, want ErrVerificationRejected", err)
	}
	ui, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "s", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ChangeTaskFlow(context.Background(), f.conn, req, ui); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("ui err = %v, want ErrVerificationRejected", err)
	}
	if got, err := f.changeTaskFlow(t, "impl", "別の理由", ttyAttestationForTest(t, id)); err != nil || got.FlowReason != "計画のときの理由" {
		t.Errorf("same value = %+v, err %v, want unchanged without error", got, err)
	}
	if n := f.taskFlowLogs(t); n != 0 {
		t.Errorf("task_flow logs = %d, want 0", n)
	}
}

// flow の形でない委譲先のタスクは拒む。
func TestChangeTaskFlow_RejectsNonFlowConnector(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	id := f.soleTaskID(t)
	if _, err := f.s.PrepareTaskFlowChange(context.Background(), f.conn, id, "impl", "理由"); !errors.Is(err, ErrValidation) {
		t.Errorf("err = %v, want ErrValidation", err)
	}
}
