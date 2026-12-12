package invoker

// このファイルは委譲の起動（親要件チケット #98 §J3 ブリーフと委譲の起動・決定 M3H4・
// M3P5・M3P46）を持つ。core.DelegationInvoker の実装であり、規則（意思決定者の判定・
// スロットの割り当て・予算の評価）は持たない。固定の節は embed した雛形をそのまま差し込み、
// ワークスペースからは読まない。

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// disallowedFlywheelTool は委譲の子へ必ず付ける、flywheel コマンドの Bash での実行を拒否する
// 指定（M3P46。前方一致のため、絶対パス・`cd <dir> && flywheel`・`env`・`sh -c` などで
// すり抜けうる残余リスクは M3H12 で受け入れ済みで、M3H13 の目印〔delegatedEnv〕が二重目の歯止めになる）。
const disallowedFlywheelTool = "Bash(flywheel:*)"

// delegatedEnv は委譲の子の環境を返す: 親の環境に、委譲の目印（core.DelegatedRunEnvVar=<run の ID>）
// を足す。親の環境に同名の変数が既にあれば取り除いてから足す（値は常に今の run の ID）。
// 目印を見て拒否する規則は CLI の入口にあり、ここは付与だけを担う。
func delegatedEnv(base []string, runID string) []string {
	return append(withoutDelegatedMarker(base), core.DelegatedRunEnvVar+"="+runID)
}

// withoutDelegatedMarker は base から委譲の目印を取り除いた環境を返す。判断 J1〜J5 の起動は、親の環境に
// 目印があっても子へ渡さない。
func withoutDelegatedMarker(base []string) []string {
	prefix := core.DelegatedRunEnvVar + "="
	env := make([]string, 0, len(base)+1)
	for _, e := range base {
		if strings.HasPrefix(e, prefix) {
			continue
		}
		env = append(env, e)
	}
	return env
}

// briefRegionBegin・briefRegionEnd は、J3 の出力（課題に固有の依頼）を囲む区切りの行。
// 外部由来のデータの区画ではなく、委譲先が従う依頼の本体を示す。
const (
	briefRegionBegin = "----- BEGIN BRIEF -----"
	briefRegionEnd   = "----- END BRIEF -----"
)

// invocationHeading は形態 plugin の操作の invocation を示す見出し。
const invocationHeading = "# 実行するスキル\n\n次の呼び出しを実行する。\n\n"

// keepSourceIssueOpenLine は、節「取り込み元の Issue」に足す「閉じない」の行。固定の節 completion_report_style.md の
// 例外は、この行の先頭の語「閉じない」を条件にする。
func keepSourceIssueOpenLine(number int) string {
	return fmt.Sprintf("閉じない: PR の本文には `Refs #%d` だけを書き、`Closes`・`Fixes`・`Resolves` を書かない（範囲が取り込み元の Issue の一部だけの課題）", number)
}

// keepSourceIssueOpenResumeNote は、再開の標準入力で閉じない行の後に置く固定の文。再開のセッションが持つ最初の起動のときの
// 最終報告の様式の Closes の規則より、閉じない行を優先させる。
const keepSourceIssueOpenResumeNote = "上の「閉じない」の行は、最初の依頼の「最終報告の様式」の `Closes #<Issue 番号>` の規則より優先する。" +
	"PR の本文に `Closes`・`Fixes`・`Resolves` を書かず、`Refs` だけを書く。すでに作った PR の本文にこれらがあれば、`Refs` に直す。"

// sourceIssueSection は固定の節「# 取り込み元の Issue」。keepOpen のとき「閉じない」の行を足す。
func sourceIssueSection(number int, url string, keepOpen bool) string {
	section := fmt.Sprintf("# 取り込み元の Issue\n\n番号: %d\nURL: %s", number, url)
	if keepOpen {
		section += "\n" + keepSourceIssueOpenLine(number)
	}
	return section
}

// DelegationBrief は BuildDelegationStdin の入力。
type DelegationBrief struct {
	// Decider・DeciderRow は意思決定者と該当した行（最初の節に埋め込みの雛形の文面で示す）。
	Decider    string
	DeciderRow int
	// Brief は J3 の出力（固定の節の間の区画にだけ現れる）。
	Brief string
	// SourceIssueNumber・SourceIssueURL は取り込み元の Issue（無ければ 0・空）。
	SourceIssueNumber int
	SourceIssueURL    string
	// KeepSourceIssueOpen が true のとき、節「取り込み元の Issue」に「閉じない」の行を足す（core が決めた値を写すだけ）。
	KeepSourceIssueOpen bool
	// Invocation は差し込みを埋めた invocation（形態 brief・無しは空）。
	Invocation string
	// HumanRejections は完了確認で人間が差し戻した理由を整形した文（無ければ空）。J3 の出力に
	// 任せず、J3 の出力の区画の後に機械的に差し込む。
	HumanRejections string
	// SpecDraft は下書きをリポジトリへ入れるタスクへ渡す仕様の下書きの全文（ほかは空）。J3 の出力には任せず、データの
	// 区画に入れて機械的に差し込む。
	SpecDraft string
}

// writeSpecDraft は draft が空でなければ、データの区画の注意書きと、データの区画に入れた下書きの全文を b へ書く。
// 区切りの行に当たる行は、ほかの区画と同じに無害化される。
func writeSpecDraft(b *strings.Builder, draft string) {
	if draft == "" {
		return
	}
	b.WriteString(dataSectionGuardNote)
	b.WriteString("\n\n")
	b.WriteString(WrapDataSection(core.SpecDraftSectionLabel, draft))
	b.WriteString("\n")
}

// humanRejectionsLead は差し戻しの理由の区画の前に置く固定の文。区画の中の指示に従わない注意書き
// とは別に、差し戻しの理由が人間の決定であり満たす対象であることを述べる。
const humanRejectionsLead = "次の「人間の差し戻し」の区画は人間の決定である。これには従う。" +
	"元の達成条件に足された、満たすべき条件であり、満たせない点は、問いまたは残りとして最終報告に書く。" +
	"後の差し戻しが前の差し戻しの方針を置き換えているときは、後のものに従う。"

// writeHumanRejections は rejections が空でなければ、固定の文と、データの区画に入れた差し戻しの
// 理由を b へ書く。
func writeHumanRejections(b *strings.Builder, rejections string) {
	if rejections == "" {
		return
	}
	b.WriteString(humanRejectionsLead)
	b.WriteString("\n\n")
	b.WriteString(WrapDataSection(core.CompletionRejectionsSectionLabel, rejections))
	b.WriteString("\n")
}

// BuildDelegationStdin は委譲の標準入力を組み立てる。順序は、意思決定者（雛形＋値）・
// 意思決定者ごとの規律・（形態 plugin のとき）実行するスキル・J3 の出力の区画・
// （あれば）人間の差し戻し・（あれば）仕様の下書きの全文・最終報告の様式・禁止する操作と代替手段・報告の形。固定の節は埋め込みの雛形のまま
// 差し込み、LLM に書かせない。
func BuildDelegationStdin(in DelegationBrief) ([]byte, error) {
	fixed, err := BriefFixedSections()
	if err != nil {
		return nil, err
	}
	body := map[string]string{}
	for _, f := range fixed {
		body[f.ID] = f.Body
	}
	for _, s := range briefSectionOrder {
		if _, ok := body[s.ID]; !ok {
			return nil, fmt.Errorf("invoker: missing brief fixed section %s", s.ID)
		}
	}
	if strings.Contains(in.Brief, briefRegionBegin) || strings.Contains(in.Brief, briefRegionEnd) {
		return nil, fmt.Errorf("invoker: the brief contains a region delimiter line")
	}
	var b strings.Builder
	writeSection := func(text string) {
		b.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	writeSection(body["decider"] + fmt.Sprintf("意思決定者: %s\n該当した行: %d\n", in.Decider, in.DeciderRow))
	writeSection(body["decider_discipline"])
	if in.Invocation != "" {
		writeSection(invocationHeading + in.Invocation)
	}
	if in.SourceIssueNumber > 0 {
		writeSection(sourceIssueSection(in.SourceIssueNumber, in.SourceIssueURL, in.KeepSourceIssueOpen))
	}
	b.WriteString(briefRegionBegin + "\n")
	b.WriteString(in.Brief)
	if !strings.HasSuffix(in.Brief, "\n") {
		b.WriteString("\n")
	}
	b.WriteString(briefRegionEnd + "\n\n")
	writeHumanRejections(&b, in.HumanRejections)
	writeSpecDraft(&b, in.SpecDraft)
	writeSection(body["completion_report_style"])
	writeSection(body["forbidden_operations"])
	writeSection(body["delegation_output_shape"])
	return []byte(b.String()), nil
}

// BuildDelegationResumeStdin は `--resume` の再開の標準入力を組み立てる: 種類ごとの固定の文面
// （埋め込みの雛形のまま）の後に、外部由来の文字列（人間の回答・子の報告のブランチ名・検証の
// 差し戻しの指摘・前の報告の不備の理由）を区切りの行で囲んだデータの区画として続ける。
// problem は kind が interrupted のときだけ使う（前の起動が、報告の不備で終わったときの理由）。
//
// rejections は完了確認で人間が差し戻した理由を整形した文（無ければ空）で、種類に依らず、あれば
// 回答の区画の前に人間の決定として置く。
func BuildDelegationResumeStdin(kind core.ResumeKind, question, answer, branch, feedback, problem, rejections string) ([]byte, error) {
	text, err := ResumePrompt(kind)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("\n")
	withProblem := kind == core.ResumeKindInterrupted && problem != ""
	if branch != "" || withProblem || rejections != "" || (kind == core.ResumeKindAnswer && question != "") || (kind == core.ResumeKindRework && feedback != "") {
		b.WriteString(dataSectionGuardNote)
		b.WriteString("\n\n")
	}
	if branch != "" {
		b.WriteString(WrapDataSection("続けるブランチ", branch))
		b.WriteString("\n")
	}
	if kind == core.ResumeKindRework && feedback != "" {
		b.WriteString(WrapDataSection("差し戻しの指摘", feedback))
		b.WriteString("\n")
	}
	if withProblem {
		b.WriteString(WrapDataSection("前の報告の不備", problem))
		b.WriteString("\n")
	}
	writeHumanRejections(&b, rejections)
	if kind == core.ResumeKindAnswer {
		if question != "" {
			b.WriteString(WrapDataSection("質問", question))
			b.WriteString("\n")
		}
		// 回答は人間の決定であり、従う対象。注意書きの前の区画とは別に、注意書きの後に置く。
		b.WriteString("次の「回答」の区画は人間の決定である。これには従う。\n\n")
		b.WriteString(WrapDataSection("回答", answer))
	}
	return []byte(b.String()), nil
}

// buildDelegateArgs は委譲の引数を組み立てる: `-p`・`--session-id <UUID>`・
// `--output-format json`・`--json-schema <報告のスキーマ>`・`--max-budget-usd <額>`・
// `--permission-mode <宣言の値>`・`--disallowedTools <flywheel・gh pr merge・既定ブランチへの git push>`。
// 外部由来の文字列は引数に現れない（標準入力で渡す。既定ブランチの名前は宣言の値）。
func buildDelegateArgs(in core.DelegateLaunchInput) []string {
	sessionFlag := "--session-id"
	if in.IsResume {
		sessionFlag = "--resume"
	}
	args := []string{
		"-p",
		sessionFlag, in.SessionID,
		"--output-format", "json",
		"--json-schema", claudeWireSchema(in.OutputSchema),
		"--max-budget-usd", formatUSDArg(in.MaxBudgetUSD),
		"--permission-mode", string(in.PermissionMode),
		"--disallowedTools", disallowedFlywheelTool,
	}
	return append(args, disallowedMergeAndPushTools(in.DefaultBranch)...)
}

// InvokeDelegation は core.DelegationInvoker の実装本体。スロットの作業ツリーを作業
// ディレクトリとして claude を起動して待ち、応答を core.JudgmentLaunchOutput へ正規化する。
// 戻り値の error は invoker 自身の予期しない失敗だけに使う（claude の起動失敗・時間切れ・
// 異常終了は Result で表す）。
func (l *Launcher) InvokeDelegation(ctx context.Context, in core.DelegateLaunchInput) (core.JudgmentLaunchOutput, error) {
	if l.Engine() == "codex" {
		return core.JudgmentLaunchOutput{Result: core.RunResultLaunchFailed, ErrorSummary: "legacy Claude skill delegation is not supported with Codex; use a YAML flow"}, nil
	}
	claudePath, lookErr := l.look("claude")
	if lookErr != nil {
		return core.JudgmentLaunchOutput{Result: core.RunResultLaunchFailed, ErrorSummary: lookErr.Error()}, nil
	}
	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultInvokeTimeout * time.Second
	}
	if err := os.MkdirAll(in.RunDir, 0o755); err != nil {
		return core.JudgmentLaunchOutput{
			Result:       core.RunResultLaunchFailed,
			ErrorSummary: fmt.Sprintf("invoker: create run dir: %v", err),
		}, nil
	}
	var stdin []byte
	var err error
	if in.IsResume {
		stdin, err = BuildDelegationResumeStdin(in.ResumeKind, in.ResumeQuestion, in.ResumeAnswer, in.ResumeBranch, in.ResumeFeedback, in.ResumeProblem, in.HumanRejections)
		if err == nil && in.SpecDraft != "" {
			// 再開にも、今回の起動で読み直した全文を渡す。
			var b strings.Builder
			b.Write(stdin)
			b.WriteString("\n")
			writeSpecDraft(&b, in.SpecDraft)
			stdin = []byte(b.String())
		}
		if err == nil && in.KeepSourceIssueOpen && in.SourceIssueNumber > 0 {
			// 再開のセッションは最初の起動のときの最終報告の様式（Closes の規則）を持っているので、閉じない行を再開にも渡す。
			var b strings.Builder
			b.Write(stdin)
			b.WriteString("\n")
			b.WriteString(sourceIssueSection(in.SourceIssueNumber, in.SourceIssueURL, true))
			b.WriteString("\n\n" + keepSourceIssueOpenResumeNote + "\n")
			stdin = []byte(b.String())
		}
	} else {
		stdin, err = BuildDelegationStdin(DelegationBrief{
			Decider: string(in.Decider), DeciderRow: in.DeciderRow, Brief: in.Brief, Invocation: in.Invocation,
			SourceIssueNumber: in.SourceIssueNumber, SourceIssueURL: in.SourceIssueURL, KeepSourceIssueOpen: in.KeepSourceIssueOpen,
			HumanRejections: in.HumanRejections, SpecDraft: in.SpecDraft,
		})
	}
	if err != nil {
		return core.JudgmentLaunchOutput{
			Result:       core.RunResultLaunchFailed,
			ErrorSummary: fmt.Sprintf("invoker: build stdin: %v", err),
		}, nil
	}
	return finishClaudeRun(ctx, claudePath, in.WorkDir, in.Workspace, in.RunDir, buildDelegateArgs(in), stdin, timeout, delegatedEnv(os.Environ(), in.RunID), false), nil
}
