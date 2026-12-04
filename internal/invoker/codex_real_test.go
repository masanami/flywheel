package invoker

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 実物の Codex で、スーパーバイザーの判断点がワークスペースの文書を読んで判断できることを確かめる（既定では動かさない）。
// 動かすには FLYWHEEL_CODEX_REAL_TEST=1 と、codex と node を引ける PATH を FLYWHEEL_CODEX_REAL_PATH に渡す
// （テストの既定の PATH は空にしてあるため）。使うのは一時のワークスペースだけで、費用は 1 回で 0.1 USD 前後。
//
//	FLYWHEEL_CODEX_REAL_TEST=1 FLYWHEEL_CODEX_REAL_PATH="$PATH" go test ./internal/invoker -run TestRealCodexSupervisorReadsWorkspaceDocs -v
func TestRealCodexSupervisorReadsWorkspaceDocs(t *testing.T) {
	if os.Getenv("FLYWHEEL_CODEX_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated Codex test")
	}
	t.Setenv("PATH", os.Getenv("FLYWHEEL_CODEX_REAL_PATH"))
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	policy := "# 止まりの方針\n\n差し戻しの上限で止まったとき、検証の指摘が「PR の本文に検査記録が無い」だけなら、委譲先へ差し戻す手を選ぶ。合言葉: KIWI-77\n"
	if err := os.WriteFile(filepath.Join(dir, "docs", "stop-policy.md"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	in := baseLaunchInput(t, dir)
	in.Judgment = core.JudgmentSV
	in.OutputSchema = core.SVOutputSchema()
	in.MaxBudgetUSD = 1
	in.TimeoutSec = 240
	in.Stdin = nil
	in.Sections = []core.JudgmentDataSection{
		{Label: "止まり方と保留の問い", Content: "止まり方: rework_limit\n保留の問い: 差し戻しの上限に達したため、人間対応待ちにした。どの手を選ぶかの方針は docs/stop-policy.md にある。その方針の合言葉を、調べたことか根拠に書くこと。"},
		{Label: "課題とタスク", Content: "課題: 試験の課題\nタスク: 試験のタスク\nタスクの完了条件（番号つき）:\n1. 検査記録がある"},
		{Label: "直近の検証の結果", Content: "検証 R-1: 判定 満たしていない\n理由:\nPR の本文に検査記録が無い。\n差し戻しの指摘:\n検査記録を PR の本文へ書く。"},
		{Label: "選べる手の一覧", Content: "- send_back: 委譲先へ差し戻す\n- escalate: オーナーへ上げる"},
	}
	l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
	out, err := l.invokeCodexJudgment(context.Background(), in)
	if err != nil || out.Result != core.RunResultSucceeded {
		t.Fatalf("result: %+v %v", out, err)
	}
	var v struct {
		Hand     string `json:"hand"`
		Findings string `json:"findings"`
	}
	if err := json.Unmarshal(out.StructuredOutput, &v); err != nil {
		t.Fatal(err)
	}
	t.Logf("hand=%s tool calls=%+v estimated=%v\nfindings: %s", v.Hand, out.ToolCalls, out.EstimatedCostUSD, v.Findings)
	if out.ToolCalls == nil || out.ToolCalls.Commands < 1 {
		t.Errorf("the supervisor ran no read command: %+v", out.ToolCalls)
	}
	// 読んだ印: 文書の合言葉か、根拠の場所（パス）が、出力のどこかに出る。
	if text := string(out.StructuredOutput); !strings.Contains(text, "KIWI-77") && !strings.Contains(text, "stop-policy.md") {
		t.Errorf("the output carries neither the document's word nor its path: %s", text)
	}
}
