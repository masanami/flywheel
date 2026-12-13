package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは `flywheel connectors add-flow-operation` の実装。検査・書き込み・コミット・作業ログは core
// （PlanAddFlowOperation・AddFlowOperation）が持ち、ここは引数の解釈・要約の表示・出力だけを行う。フローの検査は、
// 委譲を始める前の確かめと同じ ContractClient.CheckFlow（invoker の Launcher）を core へ渡して行わせる。確かめは
// settings set と同じ口（verifierFor・core.Verify）を通る。

func runConnectorsAddFlowOperation(a Args) (any, error) {
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	in := core.AddFlowOperationInput{
		Connector: a.Values["connector"],
		Flow:      a.Values["flow"],
		Operation: a.Values["operation"],
		Contract:  invoker.NewLauncherWithLookPath(a.LookPath),
	}
	ctx := context.Background()
	plan, err := a.Store.PlanAddFlowOperation(ctx, in)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	// 要約を見せた後に宣言が変わっていれば書かない。
	in.ExpectedVersion = plan.Version
	var b strings.Builder
	b.WriteString("次の操作を .flywheel/connectors.json に足します。\n")
	fmt.Fprintf(&b, "  委譲先: %s\n", plan.Connector)
	fmt.Fprintf(&b, "  操作の ID: %s\n", plan.Operation)
	fmt.Fprintf(&b, "  フロー: %s\n", plan.Flow)
	b.WriteString("  （その委譲先の操作の末尾に足し、ほかの値は変えない）\n")
	att, err := core.Verify(channelFor(a), verifier, b.String(), core.ConnectorsAttestationTarget)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	res, err := a.Store.AddFlowOperation(ctx, git.NewWorkspace(), in, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromConnectorOperationAdd(*res), text: connectorOperationAddText(*res)}, nil
}

func connectorOperationAddText(r core.AddFlowOperationResult) string {
	text := fmt.Sprintf("足しました: 委譲先 %s の操作 %s（フロー %s）\n", escapeControl(r.Connector), escapeControl(r.Operation), escapeControl(r.Flow))
	return text + commitResultText(r.Commit)
}

// commitResultText は書き換えた宣言のコミットの結果の 1 行。
func commitResultText(c core.BackupResult) string {
	switch c.Outcome {
	case core.BackupCommitted:
		return "コミットしました: " + c.Commit + "\n"
	case core.BackupFailed:
		return "コミットできなかった: " + escapeControl(c.Detail) + "\n"
	default:
		return "コミットしていません（" + string(c.Outcome) + "）。\n"
	}
}
