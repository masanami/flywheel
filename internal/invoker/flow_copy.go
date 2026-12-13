package invoker

// このファイルは、フローの複製（`flow copy --workspace <ws> --json <名前>`）の起動を持つ。core.FlowCopier の実装で、
// 標準出力の JSON を core の型へ写すだけ（作業ログ・コミット・誤りの分類は core）。複製そのもの（置き場・名前・表示名・派生元の記録）は
// 起動した側のコマンドが決め、ここでは決めない。実行の記録の置き場には何も書かない。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

var _ core.FlowCopier = (*Launcher)(nil)

// CopyFlow は core.FlowCopier の実装。終了コードが 0 のときは標準出力の複製の結果を読み、3（元が無い）・4（元が複製できない）のときは
// 標準エラーを理由にして失敗の種類を返す。それ以外の終了・起動の失敗・時間切れは、種類を言えないので errored・launch_failed・timed_out にする。
func (l *Launcher) CopyFlow(ctx context.Context, in core.ContractLaunchInput) (core.FlowCopyOutput, error) {
	if len(in.Command) == 0 {
		return core.FlowCopyOutput{Result: core.RunResultLaunchFailed, ErrorSummary: "invoker: empty flow copy command"}, nil
	}
	path, lookErr := l.look(in.Command[0])
	if lookErr != nil {
		return core.FlowCopyOutput{Result: core.RunResultLaunchFailed, ErrorSummary: lookErr.Error()}, nil
	}
	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultInvokeTimeout * time.Second
	}
	res := runClaude(ctx, path, in.WorkDir, in.Command[1:], nil, timeout, withoutDelegatedMarker(os.Environ()))
	switch {
	case res.launchFailed:
		return core.FlowCopyOutput{Result: core.RunResultLaunchFailed, ErrorSummary: res.err.Error()}, nil
	case res.timedOut:
		return core.FlowCopyOutput{Result: core.RunResultTimedOut, ErrorSummary: fmt.Sprintf("timed out after %s", timeout)}, nil
	case res.err != nil:
		// 失敗の種類は終了コード（3＝元が無い・4＝元が複製できない・1＝そのほか）で、理由は標準エラーの末尾。
		out := core.FlowCopyOutput{Result: core.RunResultErrored, ErrorSummary: strings.TrimSpace(string(res.stderr))}
		var exitErr *exec.ExitError
		if errors.As(res.err, &exitErr) {
			switch exitErr.ExitCode() {
			case 3:
				out.FailureKind = core.FlowCopyFailureSourceMissing
			case 4:
				out.FailureKind = core.FlowCopyFailureRefused
			}
		}
		if out.FailureKind == "" || out.ErrorSummary == "" {
			out.FailureKind, out.ErrorSummary = "", res.err.Error()+stderrTail(res.stderr)
		}
		return out, nil
	}
	var doc struct {
		Name          string `json:"name"`
		DisplayName   string `json:"display_name"`
		SourceName    string `json:"source_name"`
		PromptsCopied int    `json:"prompts_copied"`
	}
	if !decodeSingleJSON(res.stdout, &doc) || doc.Name == "" || doc.DisplayName == "" {
		return core.FlowCopyOutput{Result: core.RunResultMalformed, ErrorSummary: "stdout is not the JSON of the flow copy" + stderrTail(res.stderr)}, nil
	}
	return core.FlowCopyOutput{Result: core.RunResultSucceeded, Name: doc.Name, DisplayName: doc.DisplayName, SourceName: doc.SourceName, PromptsCopied: doc.PromptsCopied}, nil
}
