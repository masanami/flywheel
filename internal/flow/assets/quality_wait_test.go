package assets_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 失敗の待ち（flywheel#1901）を持つシステムの定義: 標準のフロー 6 本と、新しい並びの標準（ticket-v2）、簡易フローの新しい定義（ticket-light-v2）。
var failureWaitFlows = append(slices.Clone(ticketFlows), "impl-heavy", "impl")

// 品質ゲートのステップが落ちた・時間切れになった・結果を返さずに止まったとき、標準のフローは実行を失敗で終わらせず、
// 答える者を問わない待ちで止まる（flywheel#1901）。失敗で終わった実行は続けられず、やり直しは最初のステップからになるため。
func TestTicketFlowsStopAtAWaitWhenTheQualityGateDoesNotPass(t *testing.T) {
	for _, id := range failureWaitFlows {
		wf := parseEmbedded(t, id)
		q := wf.Step("quality")
		if q == nil {
			t.Fatalf("%s has no quality step", id)
		}
		for outcome, gate := range map[string]string{"fail": "quality-failed", "step_timeout": "quality-stalled", "step_error": "quality-stalled"} {
			tr := q.OnFor(outcome)
			if tr == nil || tr.Kind != workflow.TGate || tr.Target != gate {
				t.Errorf("%s: quality.on.%s = %+v, want the wait %s", id, outcome, tr, gate)
			}
		}
		// 落ちた出力の末尾を、待ちの詳細に載せる（答える者が、直しへ回すか回し直すかを読んで決める）。
		if tr := q.OnFor("fail"); tr != nil && (tr.Detail == nil || tr.Detail.Raw != "$steps.quality.failure_excerpt") {
			t.Errorf("%s: quality.on.fail carries detail %+v, want $steps.quality.failure_excerpt", id, tr.Detail)
		}
	}
}

// 待ちは「答える者は問わない」（スーパーバイザーが先に受けて、答えるか上げる）。答えは、落ちたときは fix・rerun・abort、
// 時間切れ・止まったときは rerun・abort（落ちた出力が無いので、直すステップへは回せない）。
func TestQualityWaitsAreAnswerableByAnyoneAndOfferTheHands(t *testing.T) {
	for _, id := range failureWaitFlows {
		wf := parseEmbedded(t, id)
		for gate, inputs := range map[string][]string{"quality-failed": {"fix", "rerun", "abort"}, "quality-stalled": {"rerun", "abort"}} {
			g := wf.Step(gate)
			if g == nil || g.Kind != "gate" {
				t.Fatalf("%s has no wait %s", id, gate)
			}
			if g.GateType != workflow.GateInput || g.Decider != workflow.DeciderAny {
				t.Errorf("%s: %s is %s/%s, want an input wait anyone can answer", id, gate, g.GateType, g.Decider)
			}
			if len(g.GateInputs) != len(inputs) {
				t.Errorf("%s: %s inputs = %v, want %v", id, gate, g.GateInputs, inputs)
				continue
			}
			for i, in := range inputs {
				if g.GateInputs[i] != in {
					t.Errorf("%s: %s inputs = %v, want %v", id, gate, g.GateInputs, inputs)
				}
			}
		}
	}
}

// rerun は品質ゲートのステップだけへ戻る（前のステップは通り直さない）。回数は上限 quality_rerun（2）で数え、尽きたら実行を失敗で終える。
// fix は、落ちた出力を付けて直すステップへ回す（差し戻しの上限 rework で数える）。どの答えも、PR を入れるステップへは進まない。
func TestQualityWaitHandsGoOnlyToTheQualityGateOrTheFixStep(t *testing.T) {
	for _, id := range failureWaitFlows {
		wf := parseEmbedded(t, id)
		if l := wf.Limit("quality_rerun"); l == nil || l.Value != 2 {
			t.Errorf("%s: limits.quality_rerun = %+v, want 2", id, l)
		}
		for _, gate := range []string{"quality-failed", "quality-stalled"} {
			g := wf.Step(gate)
			if g == nil {
				t.Fatalf("%s has no wait %s", id, gate)
			}
			rerun := g.OnFor("rerun")
			if rerun == nil || rerun.Kind != workflow.TGoto || rerun.Target != "quality" || rerun.Limit != "quality_rerun" ||
				rerun.Exhausted == nil || rerun.Exhausted.Kind != workflow.TFail {
				t.Errorf("%s: %s.on.rerun = %+v, want goto quality counted by quality_rerun and failing when exhausted", id, gate, rerun)
			}
			if abort := g.OnFor("abort"); abort == nil || abort.Kind != workflow.TFail {
				t.Errorf("%s: %s.on.abort = %+v, want a fail", id, gate, abort)
			}
		}
		fix := wf.Step("quality-failed").OnFor("fix")
		if fix == nil || fix.Kind != workflow.TGoto || fix.Target != "fix" || fix.Limit != "rework" {
			t.Errorf("%s: quality-failed.on.fix = %+v, want goto fix counted by rework", id, fix)
		}
	}
}

// AI のステップ（実装・セルフレビューの指摘を直す・レビュー対応）が時間切れになったとき、標準のフローは実行を失敗で終わらせず、
// 答える者を問わない待ちで止まる。continue は同じステップへ戻り（エンジンが、時間切れになった実行の会話を引き継ぐ）、
// 回数は上限 step_continue（2）で数え、尽きたら実行を失敗で終える（flywheel#1901）。
func TestTicketFlowsStopAtAWaitWhenAnAIStepTimesOut(t *testing.T) {
	for _, id := range failureWaitFlows {
		wf := parseEmbedded(t, id)
		if l := wf.Limit("step_continue"); l == nil || l.Value != 2 {
			t.Errorf("%s: limits.step_continue = %+v, want 2", id, l)
		}
		for _, step := range []string{"implement", "self-review-fix", "respond"} {
			s := wf.Step(step)
			if s == nil {
				t.Fatalf("%s has no %s step", id, step)
			}
			gate := step + "-stalled"
			if tr := s.OnFor("step_timeout"); tr == nil || tr.Kind != workflow.TGate || tr.Target != gate {
				t.Errorf("%s: %s.on.step_timeout = %+v, want the wait %s", id, step, tr, gate)
			}
			g := wf.Step(gate)
			if g == nil || g.Kind != "gate" || g.GateType != workflow.GateInput || g.Decider != workflow.DeciderAny {
				t.Errorf("%s: %s = %+v, want an input wait anyone can answer", id, gate, g)
				continue
			}
			if len(g.GateInputs) != 2 || g.GateInputs[0] != "continue" || g.GateInputs[1] != "abort" {
				t.Errorf("%s: %s inputs = %v, want [continue abort]", id, gate, g.GateInputs)
			}
			c := g.OnFor("continue")
			if c == nil || c.Kind != workflow.TGoto || c.Target != step || c.Limit != "step_continue" || c.Exhausted == nil || c.Exhausted.Kind != workflow.TFail {
				t.Errorf("%s: %s.on.continue = %+v, want goto %s counted by step_continue and failing when exhausted", id, gate, c, step)
			}
			if a := g.OnFor("abort"); a == nil || a.Kind != workflow.TFail {
				t.Errorf("%s: %s.on.abort = %+v, want a fail", id, gate, a)
			}
		}
	}
}

func withNames(bs []*workflow.Binding) map[string]string {
	out := map[string]string{}
	for _, b := range bs {
		if b.Value.Ref != nil {
			out[b.Name] = b.Value.Ref.Raw
		} else {
			out[b.Name] = "literal"
		}
	}
	return out
}

// quality-failed の fix に添えた文（flywheel#1954）は、落ちた出力とともに直すステップの入力に入る。添え書きは任意で、
// 直すステップへ入るほかの道（E2E・CI・Linux の CI・人の指示）は、添え書きの無い（空文字の）入力を渡す。
func TestQualityFailedFixPassesTheNoteToTheFixStep(t *testing.T) {
	for _, id := range failureWaitFlows {
		wf := parseEmbedded(t, id)
		fix := wf.Step("quality-failed").OnFor("fix")
		if fix == nil || !fix.NoteOptional {
			t.Errorf("%s: quality-failed.on.fix = %+v, want an optional note", id, fix)
			continue
		}
		got := withNames(fix.With)
		if got["failure"] != "$steps.quality.failure_excerpt" || got["note"] != "$gate.note" {
			t.Errorf("%s: quality-failed.on.fix.with = %v, want the failure excerpt and $gate.note", id, got)
		}
		if got := withNames(wf.Step("fix").With); got["failure"] != "$edge.failure" || got["note"] != "$edge.note" {
			t.Errorf("%s: fix.with = %v, want failure and note from the incoming edge", id, got)
		}
		// 直すステップへ入るすべての遷移が note を渡す（渡さない道があると、定義の検査で弾かれる）。
		for _, s := range wf.Steps {
			for _, e := range s.On {
				if e.T == nil || e.T.Kind != workflow.TGoto || e.T.Target != "fix" {
					continue
				}
				if _, ok := withNames(e.T.With)["note"]; !ok {
					t.Errorf("%s: %s.on.%s goes to fix without a note", id, s.ID, e.Outcome)
				}
			}
		}
	}
}

// 直すステップの指示文は、落ちた出力に加えて、オーナーの添え書き（inputs.note）を読む。
func TestFixPromptsReadTheOwnersNote(t *testing.T) {
	for _, id := range failureWaitFlows {
		wf := parseEmbedded(t, id)
		s := embeddedPrompt(t, strings.TrimPrefix(wf.Step("fix").Prompt, "prompts/"))
		if !strings.Contains(s, "inputs.note") || !strings.Contains(s, "inputs.failure") {
			t.Errorf("%s: the fix prompt %s does not read inputs.note together with inputs.failure", id, wf.Step("fix").Prompt)
		}
	}
}

// AC-7b5c9448・AC-f4c4a8c1（S3 で印を足した 4 定義で、印を足す前と同じことを確かめる）: abort は実行の失敗（quality-failed は quality_gate_red、
// quality-stalled は quality_gate_stalled）、fix の上限 rework は 3、rerun の上限 quality_rerun は 2 つの待ちを合わせて 2。
// 答える者・選択肢・fix と rerun の行き先は TestQualityWaitsAreAnswerableByAnyoneAndOfferTheHands・TestQualityWaitHandsGoOnlyToTheQualityGateOrTheFixStep が見る。
func TestQualityWaitAbortReasonsAndLimitsAreUnchangedByTheRunRecordBasis(t *testing.T) {
	for _, id := range []string{"impl", "impl-codex", "impl-heavy", "impl-heavy-codex"} {
		wf := parseEmbedded(t, id)
		for gate, reason := range map[string]string{"quality-failed": "quality_gate_red", "quality-stalled": "quality_gate_stalled"} {
			g := wf.Step(gate)
			if g == nil {
				t.Fatalf("%s has no wait %s", id, gate)
			}
			wantInputs := []string{"fix", "rerun", "abort"}
			if gate == "quality-stalled" {
				wantInputs = []string{"rerun", "abort"}
			}
			if g.Kind != "gate" || g.GateType != workflow.GateInput || g.Decider != workflow.DeciderAny || !slices.Equal(g.GateInputs, wantInputs) {
				t.Errorf("%s: %s = %s/%s/%s inputs %v, want gate/input/any inputs %v", id, gate, g.Kind, g.GateType, g.Decider, g.GateInputs, wantInputs)
			}
			if rr := g.OnFor("rerun"); rr == nil || rr.Kind != workflow.TGoto || rr.Target != "quality" || rr.Limit != "quality_rerun" {
				t.Errorf("%s: %s.rerun = %+v, want goto quality counted by quality_rerun", id, gate, rr)
			}
			if ab := g.OnFor("abort"); ab == nil || ab.Kind != workflow.TFail || ab.Reason != reason {
				t.Errorf("%s: %s.abort = %+v, want fail %s", id, gate, ab, reason)
			}
			if !g.RunRecordBasis {
				t.Errorf("%s: %s lacks run_record_basis", id, gate)
			}
		}
		if l := wf.Limit("rework"); l == nil || l.Value != 3 {
			t.Errorf("%s: limits.rework = %+v, want 3", id, l)
		}
		if l := wf.Limit("quality_rerun"); l == nil || l.Value != 2 {
			t.Errorf("%s: limits.quality_rerun = %+v, want 2", id, l)
		}
		if fix := wf.Step("quality-failed").OnFor("fix"); fix == nil || fix.Kind != workflow.TGoto || fix.Target != "fix" || fix.Limit != "rework" || fix.Exhausted == nil || fix.Exhausted.Reason != "quality_gate_red" {
			t.Errorf("%s: quality-failed.fix exhausted = %+v, want fail quality_gate_red", id, fix)
		}
	}
}
