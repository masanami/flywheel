package core

import (
	"strings"
	"testing"
)

func svRunWith(output string, tc *JudgmentToolCalls) *RunJudgmentResult {
	return &RunJudgmentResult{Result: RunResultSucceeded, StructuredOutput: []byte(output), ToolCalls: tc}
}

// オーナーへ上げる調べたことの末尾に、実行基盤が数えた道具の呼び出しが残る（判断点が「使えなかった」と書いても、実際に何を呼んだかが分かる）。
func TestInspectSupervisorOutput_EscalateKeepsTheMeasuredToolCalls(t *testing.T) {
	t.Parallel()
	offered := SupervisorHandsFor(StopKindReworkLimit)
	out, flaw := inspectSupervisorOutput(svRunWith(svEscalateJSON(), &JudgmentToolCalls{Commands: 0, Other: 2, Failed: 0, Declined: 1}), offered)
	if flaw != nil {
		t.Fatalf("flaw: %+v", flaw)
	}
	if !strings.HasPrefix(out.Findings, "FINDINGS-MARKER") || !strings.Contains(out.Findings, "【実行基盤の計測】判断点が呼んだ道具: コマンドの実行 0 件・それ以外 2 件（失敗 0 件。拒否を含む。うち拒否 1 件）。") {
		t.Errorf("findings = %q", out.Findings)
	}
}

// 数えない基盤（nil）では何も足さない。上げる以外の手の findings にも足さない（委譲先へ返す回答の文に入るため）。
func TestInspectSupervisorOutput_NoToolCallsNoteWhenUnmeasuredOrNotEscalating(t *testing.T) {
	t.Parallel()
	offered := SupervisorHandsFor(StopKindReworkLimit)
	out, flaw := inspectSupervisorOutput(svRunWith(svEscalateJSON(), nil), offered)
	if flaw != nil || out.Findings != "FINDINGS-MARKER" {
		t.Errorf("unmeasured: findings = %q, flaw = %+v", out.Findings, flaw)
	}
	sendBack := `{"hand":"send_back","findings":"FINDINGS-MARKER","note":"直す","basis":[],"recommendation":"","options":[],"conditions":[],"answers":[]}`
	out, flaw = inspectSupervisorOutput(svRunWith(sendBack, &JudgmentToolCalls{Commands: 3}), offered)
	if flaw != nil || out.Findings != "FINDINGS-MARKER" {
		t.Errorf("send_back: findings = %q, flaw = %+v", out.Findings, flaw)
	}
}
