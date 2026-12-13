package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// このファイルは、計画を承認した後に、未着手のタスクの操作とフローを付け替える操作（`flywheel task set-flow`）を持つ。
// 対象は未着手（pending）で引き取り中でないタスクだけ（作業中・検証中・済み・取りやめ・引き取り中は ErrInvalidTransition）。
// 操作は、そのタスクのリポジトリの委譲先（flow の形）の宣言にある操作の id だけで、計画の検査と同じ関数
// （checkOperationLaunchable・checkJ2FlowReason）で確かめ、フローは宣言のその操作の flow にする。
// タスクの行の operation・planned_flow・flow_reason をそろえて書き換える（委譲はタスクの行の値で始まる）。
// 計画の版の中身（task_plan.spec）・計画の承認・課題の状態と版・タスクの枠は変えない（範囲と達成条件を変えないため）。
// 本人確認つき（端末か、対話で受けたことの記録〔--relayed〕、対話の欄の印）で、画面（経路 ui）からは受けない。
// 作業ログ（entity=task・action=task_flow）に前後の値と、対話で受けたときは会話の手がかりを残す。同じ値への変更は何も書かない。

// ActivityActionTaskFlow は、未着手のタスクの操作とフローを付け替えた記録の作業ログの action。
const ActivityActionTaskFlow = "task_flow"

// TaskFlowPreview は PrepareTaskFlowChange が返す、付け替えの①（読み取り）の結果。
type TaskFlowPreview struct {
	TaskID      string
	ChallengeID string
	Title       string
	Repo        string
	// Operation・PlannedFlow・FlowReason はいまの値（ChangeTaskFlow の Expected… にそのまま渡す）。
	Operation   string
	PlannedFlow string
	FlowReason  string
	// ToOperation・ToFlow・ToReason は付け替えた後の値（理由は前後の空白を除いた値）。
	ToOperation string
	ToFlow      string
	ToReason    string
}

// TaskFlowChangeRequest は ChangeTaskFlow の入力。ExpectedOperation・ExpectedFlow は要約を見せた時点の値で、
// 書き込みの時に違っていれば ErrConflict。
type TaskFlowChangeRequest struct {
	TaskID            string
	Operation         string
	Reason            string
	ExpectedOperation string
	ExpectedFlow      string
}

// taskFlowChange は、付け替えの検査の結果（いまのタスクと、付け替えた後のフロー・理由）。
type taskFlowChange struct {
	task   *Task
	cid    int64
	flow   string
	reason string
}

// resolveTaskFlowChange は、タスク tid の操作を operation へ付け替えられるかを tx の中で確かめ、付け替えた後のフローを返す。
func resolveTaskFlowChange(ctx context.Context, tx *sql.Tx, conn *ConnectorsDeclaration, tid int64, operation, reason string) (taskFlowChange, error) {
	task, err := loadTask(ctx, tx, tid)
	if err != nil {
		return taskFlowChange{}, err
	}
	if task.Status != TaskStatusPending || task.TakenOver {
		return taskFlowChange{}, fmt.Errorf("%w: the flow of the task %s can be changed only while it is pending (status %s)", ErrInvalidTransition, task.ID, task.Status)
	}
	if conn == nil {
		return taskFlowChange{}, fmt.Errorf("%w: connectors declaration is required", ErrValidation)
	}
	repo, connector := conn.findConnectorRepo(task.Repo)
	if repo == nil || connector == nil {
		return taskFlowChange{}, fmt.Errorf("%w: the repo %q of the task %s is not declared", ErrValidation, task.Repo, task.ID)
	}
	if connector.Form != ConnectorFormFlow {
		return taskFlowChange{}, fmt.Errorf("%w: the connector %q of the repo %q is not a flow form", ErrValidation, connector.ID, task.Repo)
	}
	var op *ConnectorOperation
	for i := range connector.Operations {
		if connector.Operations[i].ID == operation {
			op = &connector.Operations[i]
			break
		}
	}
	if op == nil {
		return taskFlowChange{}, fmt.Errorf("%w: operation %q is not declared for the repo %q", ErrValidation, operation, task.Repo)
	}
	cid, ok := parseChallengeID(task.ChallengeID)
	if !ok {
		return taskFlowChange{}, ErrNotFound
	}
	binding, err := loadSourceBindingByChallengeID(ctx, tx, cid)
	if err != nil {
		return taskFlowChange{}, err
	}
	if err := checkOperationLaunchable(connector, op, binding != nil); err != nil {
		return taskFlowChange{}, err
	}
	flow, _, msg := checkJ2FlowReason(connector, op, &reason)
	if msg != "" {
		return taskFlowChange{}, fmt.Errorf("%w: %s", ErrValidation, strings.Replace(msg, "flow_reason", "reason", 1))
	}
	return taskFlowChange{task: task, cid: cid, flow: flow, reason: strings.TrimSpace(reason)}, nil
}

// PrepareTaskFlowChange は付け替えの①（読み取り）。タスクが無ければ ErrNotFound、未着手でなければ ErrInvalidTransition、
// 宣言に無い操作・flow の形でない委譲先・空の理由は ErrValidation。
func (s *Store) PrepareTaskFlowChange(ctx context.Context, conn *ConnectorsDeclaration, id, operation, reason string) (*TaskFlowPreview, error) {
	tid, ok := parseTaskID(id)
	if !ok {
		return nil, ErrNotFound
	}
	var preview TaskFlowPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		ch, err := resolveTaskFlowChange(ctx, tx, conn, tid, operation, reason)
		if err != nil {
			return err
		}
		preview = TaskFlowPreview{
			TaskID: ch.task.ID, ChallengeID: ch.task.ChallengeID, Title: ch.task.Title, Repo: ch.task.Repo,
			Operation: ch.task.Operation, PlannedFlow: ch.task.PlannedFlow, FlowReason: ch.task.FlowReason,
			ToOperation: operation, ToFlow: ch.flow, ToReason: ch.reason,
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// ChangeTaskFlow は付け替えの②（書き込み）。タスクの行の operation・planned_flow・flow_reason と作業ログを 1 つの
// トランザクションで書く。要約を見せた後に操作かフローが変わっていれば ErrConflict、本人確認が対象（タスクの ID）と合わないか
// 画面の経路なら ErrVerificationRejected。どの誤りでも何も書かない。同じ操作・同じフローへの付け替えは何も書かずに成功する。
func (s *Store) ChangeTaskFlow(ctx context.Context, conn *ConnectorsDeclaration, req TaskFlowChangeRequest, att Attestation) (*Task, error) {
	if !attestationPermits(att, req.TaskID, actionTaskFlow) {
		return nil, ErrVerificationRejected
	}
	tid, ok := parseTaskID(req.TaskID)
	if !ok {
		return nil, ErrNotFound
	}
	var out *Task
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionTaskFlow, ""); err != nil {
			return err
		}
		ch, err := resolveTaskFlowChange(ctx, tx, conn, tid, req.Operation, req.Reason)
		if err != nil {
			return err
		}
		cur := ch.task
		if cur.Operation != req.ExpectedOperation || cur.PlannedFlow != req.ExpectedFlow {
			return ErrConflict
		}
		if cur.Operation == req.Operation && cur.PlannedFlow == ch.flow {
			out = cur
			return nil
		}
		nowStr := formatTimestamp(rec.at)
		plannedFlow, flowReason := plannedFlowColumns(ch.flow, ch.reason)
		res, err := tx.ExecContext(ctx,
			`UPDATE task SET operation = ?, planned_flow = ?, flow_reason = ?, updated_at = ? WHERE id = ? AND status = ? AND taken_over_at IS NULL`,
			req.Operation, plannedFlow, flowReason, nowStr, tid, string(TaskStatusPending))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrConflict
		}
		before := map[string]any{"operation": cur.Operation, "planned_flow": nullableTextColumn(cur.PlannedFlow), "flow_reason": nullableTextColumn(cur.FlowReason)}
		after := map[string]any{"operation": req.Operation, "planned_flow": plannedFlow, "flow_reason": flowReason}
		att.addRelayTo(after)
		if err := rec.record("task", tid, ActivityActionTaskFlow, before, after); err != nil {
			return err
		}
		if err := linkChatOperation(ctx, tx, att, ch.cid, chatLinkTaskFlow, nowStr); err != nil {
			return err
		}
		out, err = loadTask(ctx, tx, tid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
