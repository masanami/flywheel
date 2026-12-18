package flow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// goldenGateActionsFile は、組み込みのフローが「答える者を限らない（decider: any）」関門の待ちに出す requested_action の実物の形。
// core の試験（internal/core/contract_gate_actions_test.go）が同じファイルを読み、説明の保存と上限の呼び出しを確かめる。
// 契約の出し方（gateAction）か core の読み方のどちらかが変わると、どちらかの試験が落ちる。更新は FLYWHEEL_UPDATE_GOLDEN=1。
const goldenGateActionsFile = "testdata/contract-gate-actions.json"

func goldenGateWaitings() map[string]waitingView {
	owner := func(situation string, opts map[string]runstate.OwnerTextOption) *runstate.OwnerText {
		return &runstate.OwnerText{Situation: situation, Options: opts}
	}
	fixRerunAbort := map[string]runstate.OwnerTextOption{
		"fix":   {Label: "直す", Effect: "直してから検査をやり直す"},
		"rerun": {Label: "もう一度検査する", Effect: "直さずに回し直す"},
		"abort": {Label: "やめる", Effect: "この実行を中止する"},
	}
	return map[string]waitingView{
		"promotion-failed": {Unit: "main", Gate: "promotion-failed", Type: workflow.GateInput, Decider: workflow.DeciderAny,
			RequestedAction: "昇格の検査が落ちた", Inputs: []string{"fix", "rerun", "abort"},
			OwnerText: owner("昇格の検査が落ちたため、止めています。", fixRerunAbort), PriorAnswers: map[string]int{"rerun": 1}},
		"quality-failed": {Unit: "main", Gate: "quality-failed", Type: workflow.GateInput, Decider: workflow.DeciderAny,
			RequestedAction: "品質の検査が落ちた", Inputs: []string{"fix", "rerun", "abort"},
			OwnerText: owner("品質の検査が落ちたため、止めています。", fixRerunAbort)},
		"review-continue": {Unit: "main", Gate: "review-continue", Type: workflow.GateInput, Decider: workflow.DeciderAny,
			RequestedAction: "レビュー対応の続きがあります", Inputs: []string{"respond", "abort"}, RunRecordBasis: true,
			OwnerText: owner("レビュー対応が途中です。", map[string]runstate.OwnerTextOption{
				"respond": {Label: "続ける", Effect: "レビュー対応を続ける"},
				"abort":   {Label: "やめる", Effect: "この実行を中止する"},
			})},
	}
}

func TestGateActionAnyDeciderGolden(t *testing.T) {
	t.Parallel()
	got := map[string]*requestedAction{}
	for name, w := range goldenGateWaitings() {
		got[name] = gateAction("run-1", w)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(got); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FLYWHEEL_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(filepath.FromSlash(goldenGateActionsFile), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(filepath.FromSlash(goldenGateActionsFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, buf.Bytes()) {
		t.Errorf("gateAction output differs from %s (update with FLYWHEEL_UPDATE_GOLDEN=1 and check core's contract_gate_actions_test.go):\n%s", goldenGateActionsFile, buf.String())
	}
}
