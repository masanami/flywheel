package flow

import (
	"fmt"
	"io"

	"github.com/masanami/flywheel/internal/flow/engine"
)

// FenceHookCmd は、Codex のステップの子に載せたフックが呼ぶ内部の入口の名前（flywheel help に出さない）。
const FenceHookCmd = engine.FenceHookCmd

// FenceHookGroup は、その入口を置くコマンドの語（`flywheel flow __codex-fence` の `flow`）。
const FenceHookGroup = engine.FenceHookGroup

// RunFenceHook は、Codex のステップの子に載せたフック（engine.FenceHookCommand）から呼ばれる内部のコマンド
// `flywheel flow __codex-fence [--allow-merge] [--deny-push] [--default-branch <名前>]`。標準入力のフックの入力を読み、gh pr merge か既定ブランチへの
// git push なら終了コード 2（Codex がコマンドを実行しない印）、そうでなければ 0 で終わる。flywheel help に出さない。
//
// ストアも宣言も開かない（標準入力だけを見る）ので、委譲の子の環境（FLYWHEEL_DELEGATED_RUN が設定された環境。フックは子の環境で動く）の
// 拒否より前に扱う。引数が読めない・入力が読めないときは止める（fail-closed）。
func RunFenceHook(args []string, stdin io.Reader, stderr io.Writer) int {
	allowMerge, denyPush, defaultBranch := false, false, ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--allow-merge":
			allowMerge = true
		case "--deny-push":
			denyPush = true
		case "--default-branch":
			if i+1 >= len(args) {
				_, _ = fmt.Fprintln(stderr, "flywheel の柵: --default-branch に値が無い")
				return engine.FenceExitBlocked
			}
			i++
			defaultBranch = args[i]
		default:
			_, _ = fmt.Fprintf(stderr, "flywheel の柵: 未知の引数 %q\n", args[i])
			return engine.FenceExitBlocked
		}
	}
	const limit = 8 << 20
	input, err := io.ReadAll(io.LimitReader(stdin, limit+1))
	if err != nil || len(input) > limit {
		_, _ = fmt.Fprintln(stderr, "flywheel の柵: フックの入力を読めない")
		return engine.FenceExitBlocked
	}
	if blocked, reason := engine.FenceHookDenyPush(input, allowMerge, denyPush, defaultBranch); blocked {
		_, _ = fmt.Fprintln(stderr, reason)
		return engine.FenceExitBlocked
	}
	return 0
}
