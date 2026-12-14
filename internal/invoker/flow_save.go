package invoker

// このファイルは、フローの保存（`flow save --workspace <ws> <名前>`。標準入力に入力の JSON）の起動を持つ。core.FlowSaver の実装で、
// 終了コードと標準出力の JSON を core の型へ写すだけ（バージョンの照合・作業ログ・コミット・誤りの分類は core と起動した側）。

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

var _ core.FlowSaver = (*Launcher)(nil)

// SaveFlow は core.FlowSaver の実装。終了コード 0 のときは標準出力の保存の結果を読み、4（保存の規則に合わない）・5（検査を通らない。
// 標準出力に problems）・6（バージョンの競合）のときは失敗の種類を返す。それ以外の終了・起動の失敗・時間切れは、種類を言えない。
func (l *Launcher) SaveFlow(ctx context.Context, in core.ContractLaunchInput) (core.FlowSaveOutput, error) {
	if len(in.Command) == 0 {
		return core.FlowSaveOutput{Result: core.RunResultLaunchFailed, ErrorSummary: "invoker: empty flow save command"}, nil
	}
	path, lookErr := l.look(in.Command[0])
	if lookErr != nil {
		return core.FlowSaveOutput{Result: core.RunResultLaunchFailed, ErrorSummary: lookErr.Error()}, nil
	}
	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultInvokeTimeout * time.Second
	}
	res := runClaude(ctx, path, in.WorkDir, in.Command[1:], in.Stdin, timeout, withoutDelegatedMarker(os.Environ()))
	switch {
	case res.launchFailed:
		return core.FlowSaveOutput{Result: core.RunResultLaunchFailed, ErrorSummary: res.err.Error()}, nil
	case res.timedOut:
		return core.FlowSaveOutput{Result: core.RunResultTimedOut, ErrorSummary: fmt.Sprintf("timed out after %s", timeout)}, nil
	case res.err != nil:
		out := core.FlowSaveOutput{Result: core.RunResultErrored, ErrorSummary: strings.TrimSpace(string(res.stderr))}
		var exitErr *exec.ExitError
		if errors.As(res.err, &exitErr) {
			switch exitErr.ExitCode() {
			case 4:
				out.FailureKind = core.FlowSaveFailureRefused
			case 5:
				out.FailureKind = core.FlowSaveFailureProblems
				var doc struct {
					Problems []core.FlowProblem `json:"problems"`
				}
				if !decodeSingleJSON(res.stdout, &doc) {
					out.FailureKind = "" // 誤りの一覧を読めないときは、検査の誤りとして返さない
				}
				out.Problems = doc.Problems
			case 6:
				out.FailureKind = core.FlowSaveFailureConflict
			}
		}
		if out.FailureKind == "" || out.ErrorSummary == "" {
			out.FailureKind, out.ErrorSummary = "", res.err.Error()+stderrTail(res.stderr)
		}
		return out, nil
	}
	var doc struct {
		Unchanged bool                  `json:"unchanged"`
		Version   string                `json:"version"`
		Changes   []core.FlowSaveChange `json:"changes"`
		Files     []string              `json:"files"`
		Previous  []core.FlowSavedFile  `json:"previous"`
	}
	if !decodeSingleJSON(res.stdout, &doc) || doc.Version == "" {
		return core.FlowSaveOutput{Result: core.RunResultMalformed, ErrorSummary: "stdout is not the JSON of the flow save" + stderrTail(res.stderr)}, nil
	}
	return core.FlowSaveOutput{Result: core.RunResultSucceeded, Unchanged: doc.Unchanged, Version: doc.Version, Changes: doc.Changes, Files: doc.Files, Previous: doc.Previous}, nil
}
