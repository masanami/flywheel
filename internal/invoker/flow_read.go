package invoker

// このファイルは、フローの一覧と詳細（`flow list`・`flow show <名前>`）の起動を持つ。core.FlowReadClient の実装で、
// 標準出力の JSON を core の型へ写すだけ（使われ方・差の一言・条件つきの判定は core）。実行の記録の置き場には何も書かない。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

var _ core.FlowReadClient = (*Launcher)(nil)

// runFlowRead は読み取りのコマンドを起動し、終了コード 0 のときだけ標準出力を返す。失敗は result と要約で返す。
func (l *Launcher) runFlowRead(ctx context.Context, in core.ContractLaunchInput) (stdout []byte, result core.RunResult, summary string) {
	if len(in.Command) == 0 {
		return nil, core.RunResultLaunchFailed, "invoker: empty flow read command"
	}
	path, lookErr := l.look(in.Command[0])
	if lookErr != nil {
		return nil, core.RunResultLaunchFailed, lookErr.Error()
	}
	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultInvokeTimeout * time.Second
	}
	res := runClaude(ctx, path, in.WorkDir, in.Command[1:], nil, timeout, withoutDelegatedMarker(os.Environ()))
	switch {
	case res.launchFailed:
		return nil, core.RunResultLaunchFailed, res.err.Error()
	case res.timedOut:
		return nil, core.RunResultTimedOut, fmt.Sprintf("timed out after %s", timeout)
	case res.err != nil:
		return nil, core.RunResultErrored, res.err.Error() + stderrTail(res.stderr)
	}
	return res.stdout, core.RunResultSucceeded, ""
}

// decodeSingleJSON は stdout を単一の JSON オブジェクトとして v へ読む。読めなければ false。
func decodeSingleJSON(stdout []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(stdout))
	return dec.Decode(v) == nil && !dec.More()
}

// ListFlows は core.FlowReadClient の実装（`flow list`）。
func (l *Launcher) ListFlows(ctx context.Context, in core.ContractLaunchInput) (core.FlowListOutput, error) {
	stdout, result, summary := l.runFlowRead(ctx, in)
	if result != core.RunResultSucceeded {
		return core.FlowListOutput{Result: result, ErrorSummary: summary}, nil
	}
	var doc struct {
		Flows []core.FlowListEntry `json:"flows"`
	}
	if !decodeSingleJSON(stdout, &doc) || doc.Flows == nil {
		return core.FlowListOutput{Result: core.RunResultMalformed, ErrorSummary: "stdout is not the JSON of the flow list"}, nil
	}
	return core.FlowListOutput{Result: core.RunResultSucceeded, Flows: doc.Flows}, nil
}

// ShowFlow は core.FlowReadClient の実装（`flow show <名前>`）。
func (l *Launcher) ShowFlow(ctx context.Context, in core.ContractLaunchInput) (core.FlowShowOutput, error) {
	stdout, result, summary := l.runFlowRead(ctx, in)
	if result != core.RunResultSucceeded {
		return core.FlowShowOutput{Result: result, ErrorSummary: summary}, nil
	}
	var doc core.FlowShowDoc
	if !decodeSingleJSON(stdout, &doc) || doc.Name == "" {
		return core.FlowShowOutput{Result: core.RunResultMalformed, ErrorSummary: "stdout is not the JSON of the flow show"}, nil
	}
	return core.FlowShowOutput{Result: core.RunResultSucceeded, Doc: &doc}, nil
}
