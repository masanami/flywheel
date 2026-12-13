package assets_test

import (
	"testing"
	"time"
)

// 品質ゲート（make gate-pr など）は、機械が少し混むだけで 30 分近くかかる（flywheel#1878 の実測: 約 29 分）。
// 品質ゲートのステップと、作業の中で品質ゲートを回す実装・セルフレビューの指摘を直すステップの時間切れは、
// その分の余裕を持つ（時間切れは実行を失敗で終わらせ、人のやり直しの判断を増やす）。
func TestTicketFlowsGiveGateRunningStepsRoomForASlowQualityGate(t *testing.T) {
	want := map[string]time.Duration{
		"quality":         60 * time.Minute,
		"implement":       150 * time.Minute,
		"self-review-fix": 90 * time.Minute,
	}
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		for step, min := range want {
			s := wf.Step(step)
			if s == nil {
				t.Fatalf("%s has no %s step", id, step)
			}
			if s.Timeout < min {
				t.Errorf("%s: %s timeout = %v, want at least %v", id, step, s.Timeout, min)
			}
		}
	}
}
