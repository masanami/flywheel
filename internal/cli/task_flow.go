package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runTaskSetFlow は `flywheel task set-flow <T-ID> --operation <操作の id> --reason <理由>` の実装
// （未着手のタスクの操作とフローを付け替える）。① 要約 → core.Verify → ② 実行。対象・検査・記録の規則は core が持つ。
// 本人確認で打ち込む対象はタスクの ID。
func runTaskSetFlow(a Args) (any, error) {
	id, operation, reason := a.Positional[0], a.Values["operation"], a.Values["reason"]
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	conn, err := core.LoadConnectorsDeclaration(a.Store.Workspace())
	if err != nil {
		return nil, mapCoreErr(err)
	}
	preview, err := a.Store.PrepareTaskFlowChange(context.Background(), conn, id, operation, reason)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	att, err := core.Verify(channelFor(a), verifier, taskFlowSummaryText(preview), id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	t, err := a.Store.ChangeTaskFlow(context.Background(), conn, core.TaskFlowChangeRequest{
		TaskID: id, Operation: operation, Reason: reason,
		ExpectedOperation: preview.Operation, ExpectedFlow: preview.PlannedFlow,
	}, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.TaskCompleteResponse{Task: view.FromTasks([]core.Task{*t})[0]},
		text: fmt.Sprintf("タスク %s（%s）の操作を %s、フローを %s にした。\n", t.ID, escapeControl(t.Title), escapeControl(t.Operation), escapeControl(t.PlannedFlow)),
	}, nil
}

// taskFlowSummaryText は task set-flow が確認前に /dev/tty へ表示する要約。
func taskFlowSummaryText(p *core.TaskFlowPreview) string {
	var b strings.Builder
	flow := func(s string) string {
		if s == "" {
			return "（なし）"
		}
		return escapeControl(s)
	}
	fmt.Fprintf(&b, "タスク ID: %s（課題 %s）\n", p.TaskID, p.ChallengeID)
	fmt.Fprintf(&b, "タイトル:  %s\n", escapeControl(p.Title))
	fmt.Fprintf(&b, "操作:      未着手のタスクの操作を %s から %s へ、フローを %s から %s へ付け替える（計画の承認と枠は変えない）\n",
		escapeControl(p.Operation), escapeControl(p.ToOperation), flow(p.PlannedFlow), flow(p.ToFlow))
	fmt.Fprintf(&b, "理由:      %s\n", escapeControl(p.ToReason))
	return b.String()
}
