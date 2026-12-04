package invoker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// InvokeJudgment は core.JudgmentInvoker の実装本体。claude を起動して待ち、
// 応答を core.JudgmentLaunchOutput へ正規化する。規則（対象の選び方・出力の
// 課題への写像・予算の評価等）は一切持たない（§機能全体の設計）。
//
// 戻り値の error は「invoker 自身の予期しない失敗」（出力の保存に使う
// ディレクトリを作れない等）だけに使う。claude 自身の起動失敗・タイムアウト・
// 異常終了・不正な出力は、error ではなく core.JudgmentLaunchOutput.Result で
// 表す（§結果の判別）。
func (l *Launcher) InvokeJudgment(ctx context.Context, in core.JudgmentLaunchInput) (core.JudgmentLaunchOutput, error) {
	if in.Engine == "codex" || (in.Engine == "" && l.Engine() == "codex") {
		return l.invokeCodexJudgment(ctx, in)
	}
	claudePath, lookErr := l.look("claude")
	if lookErr != nil {
		// Available() の事前チェックの後でも、TOCTOU で claude が消えることは
		// ありうる。この場合は起動失敗として run の結果に示す（呼び出し元の
		// RunJudgment は既に①で run を記録済みのため、ここで core.Store の状態を
		// 変えずに終える経路は無い＝launch_failed として③で閉じる）。
		return core.JudgmentLaunchOutput{
			Result:       core.RunResultLaunchFailed,
			ErrorSummary: lookErr.Error(),
		}, nil
	}

	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultInvokeTimeout * time.Second
	}

	// self-review 指摘（round1, code-reviewer/design-reviewer 双方が
	// CONFIRMED）: 以前はここで RunDir をまだ作らずに claude を起動し、
	// 起動後の保存の失敗を launch_failed（費用0・出力破棄）へすり替えて
	// いた。claude が実際に起動・課金された後の保存失敗を launch_failed に
	// すると、§費用の記録の fail-closed 規則（結果のJSONを得られないときは
	// 上限額を消費したとみなす）を回避してしまう。RunDir の作成は「まだ
	// 何も起動していない」時点（＝失敗しても launch_failed が正しい）に
	// 前倒しし、起動後の保存失敗は判別結果を上書きしない。
	if err := os.MkdirAll(in.RunDir, 0o755); err != nil {
		return core.JudgmentLaunchOutput{
			Result:       core.RunResultLaunchFailed,
			ErrorSummary: fmt.Sprintf("invoker: create run dir: %v", err),
		}, nil
	}

	stdin, err := buildJudgmentStdin(in)
	if err != nil {
		return core.JudgmentLaunchOutput{
			Result:       core.RunResultLaunchFailed,
			ErrorSummary: fmt.Sprintf("invoker: build stdin: %v", err),
		}, nil
	}

	args := buildArgs(in)
	workDir := in.WorkDir
	if workDir == "" {
		workDir = in.Workspace
	}
	return finishClaudeRun(ctx, claudePath, workDir, in.Workspace, in.RunDir, args, stdin, timeout, withoutDelegatedMarker(os.Environ()), in.Judgment == core.JudgmentJ5), nil
}

// finishClaudeRun は claude を args・stdin で起動して待ち、応答を
// core.JudgmentLaunchOutput へ正規化して、標準入力・標準出力・標準エラーを runDir へ保存する
// （判断の呼び出しと委譲の起動が共有する）。workDir は子の作業ディレクトリ、workspace は
// .gitignore の保険の更新先。
func finishClaudeRun(ctx context.Context, claudePath, workDir, workspace, runDir string, args []string, stdin []byte, timeout time.Duration, env []string, j5 bool) core.JudgmentLaunchOutput {
	res := runClaude(ctx, claudePath, workDir, args, stdin, timeout, env)

	var launchErr error
	if res.launchFailed {
		launchErr = res.err
	}

	result, resp := classifyOutcome(launchErr, res.timedOut, res.stdout)
	// J5 handles format defects with a bounded corrective request. Recognize
	// Claude's fixed structured-output exhaustion subtype, not free text.
	// Other judgment and delegation classification remains unchanged.
	if j5 && result == core.RunResultErrored && resp != nil && resp.Subtype == subtypeStructuredOutputRetries {
		result = core.RunResultInvalidOutput
	}

	out := core.JudgmentLaunchOutput{Result: result}
	if resp != nil {
		out.SessionIDReturned = resp.SessionID
		out.ReportedTotalCostUSD = resp.TotalCostUSD
		// self-review 指摘（round1, design-reviewer）: 枠超過の判定規則
		// （M3P12「現行quota-check.shの規則をcoreへ移し」）は core.IsRateLimited
		// に置く。invoker はここで得た自由記述（resp.Result）をそのまま渡す
		// だけで、判定の規則自体は持たない。
		out.RateLimited = core.IsRateLimited(resp.Result)
		if result == core.RunResultSucceeded {
			out.StructuredOutput = resp.StructuredOutput
		}
		if resp.IsError {
			out.ErrorSummary = resp.Result
		}
	}
	switch {
	case result == core.RunResultLaunchFailed && launchErr != nil:
		out.ErrorSummary = launchErr.Error()
	case result == core.RunResultTimedOut:
		out.ErrorSummary = fmt.Sprintf("timed out after %s", timeout)
	case result == core.RunResultMalformed:
		out.ErrorSummary = "stdout is not a single JSON object"
	case j5 && result == core.RunResultInvalidOutput && out.ErrorSummary == "":
		if resp != nil && resp.Subtype == subtypeStructuredOutputRetries {
			out.ErrorSummary = "Claude structured output retry limit reached"
		} else {
			out.ErrorSummary = "Claude result has no structured_output"
		}
	}

	// 保存: 標準出力・標準エラー・渡した入力（§invoker の共通の規則）。
	// claude は既に起動（この時点で launch_failed 以外なら課金されうる）
	// しているため、保存の失敗は上で決めた result・費用の材料
	// （ReportedTotalCostUSD・StructuredOutput 等）を一切上書きしない
	// （self-review 指摘 round1: 保存失敗を launch_failed へすり替えると
	// 実行済みの run の費用が0に落ちる）。保存できなかった事実だけを
	// ErrorSummary に付記する（既存のエラー要約があれば残しつつ追記する）。
	if err := saveRunArtifacts(runDir, stdin, res.stdout, res.stderr); err != nil {
		note := fmt.Sprintf("invoker: save run artifacts: %v", err)
		if out.ErrorSummary == "" {
			out.ErrorSummary = note
		} else {
			out.ErrorSummary = out.ErrorSummary + "; " + note
		}
	}
	// .gitignore の更新は付随の記録であり、失敗しても run の判別には
	// 影響させない（ベストエフォート。runs/ の既定はワークスペース初期化
	// 〈core.Init〉の時点で core が書く。ここは.gitignoreが後から
	// 削除された場合の保険）。
	_ = ensureRunsGitignoreEntry(workspace)

	return out
}

// buildJudgmentStdin は標準入力のバイト列を組み立てる（§機能全体の設計
// 「規則は core、入出力は invoker」の決定〈#84〉: 標準入力の組み立て層は
// invoker 側の Launcher.InvokeJudgment に置く）。in.Sections が非空なら、
// in.Judgment が指す判断点の埋め込みの指示文（Instructions）と、
// in.Sections を core.JudgmentDataSection から invoker.DataSection へ写した
// ものを BuildStdin へ渡して組み立てる（code-reviewer 指摘・round1
// CONFIRMED: 以前はコメントが in.SessionID と書いていたが、実装が参照する
// のは in.Judgment である）。in.Sections が空なら（#81 の時点の呼び出し元・
// テストとの互換）in.Stdin をそのまま使う。
func buildJudgmentStdin(in core.JudgmentLaunchInput) ([]byte, error) {
	if len(in.Sections) == 0 {
		return in.Stdin, nil
	}
	instructions, err := Instructions(in.Judgment)
	if err != nil {
		return nil, err
	}
	sections := make([]DataSection, 0, len(in.Sections))
	for _, s := range in.Sections {
		sections = append(sections, DataSection{Label: s.Label, Content: s.Content})
	}
	return BuildStdin(instructions, sections), nil
}

// codexToolNote は、Codex で呼ぶ判断点の標準入力の先頭へ付ける、実行環境の注記。指示文は「読み取りの道具」と書くが、
// Codex には Read・Grep・Glob という名前の道具も、読むための MCP のリソースも無い。この注記が無いと、Codex は存在しない道具を
// MCP のリソースの一覧から探して見つからず、「道具が使えない」として何も調べずに終える。
// 作業ディレクトリは、既定ではワークスペースの根。J5 は PR の head を取り出した一時のディレクトリで動くので（WorkDir）、その言い回しは分ける。
func codexToolNote(workDir string) string {
	where := "作業ディレクトリ（区画が別に述べない限り、ワークスペースの根）"
	if workDir != "" {
		where = "作業ディレクトリ（この判断のために取り出した一時のディレクトリ。ワークスペースの根とは限らず、場所は区画の注記に従う）"
	}
	return "【実行環境の注記】この判断点は読み取り専用の環境で動く。ワークスペースの文書・コードを読むには、" + where + "で、\n" +
		"シェルの読み取りのコマンド（cat・sed -n・head・rg・grep・ls・find など）を実行する。Read・Grep・Glob という名前の道具や、\n" +
		"読むための MCP のリソースは無いので、探さない。書き込み・ネットワーク・コマンドでの変更は失敗する（拒否を含む）。\n" +
		"読むためのコマンドが失敗した（拒否を含む）ときは、その事実（何を読もうとして何が起きたか）を、出力の調べたこと・理由を書く欄に書く。\n\n"
}

// buildCodexJudgmentStdin は buildJudgmentStdin の、Codex 向けの版（指示文の前に codexToolNote を付ける。指示文を持たない互換の経路では付けない）。
func buildCodexJudgmentStdin(in core.JudgmentLaunchInput) ([]byte, error) {
	body, err := buildJudgmentStdin(in)
	if err != nil || len(in.Sections) == 0 {
		return body, err
	}
	return append([]byte(codexToolNote(in.WorkDir)), body...), nil
}

// saveRunArtifacts は runDir（.flywheel/runs/<run の ID>/）を作り、渡した
// 標準入力・受け取った標準出力・標準エラーを保存する
// （§invoker の共通の規則）。
func saveRunArtifacts(runDir string, stdin, stdout, stderr []byte) error {
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	writes := []struct {
		name string
		data []byte
	}{
		{"stdin.txt", stdin},
		{"stdout.json", stdout},
		{"stderr.txt", stderr},
	}
	for _, w := range writes {
		if err := os.WriteFile(filepath.Join(runDir, w.name), w.data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
