package assets_test

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// reflect 系の 2 本は、昇格前の検査（promotion-gate）が落ちたとき、実行を失敗で終わらせず、答える者を問わない待ち（promotion-failed）で止める。
// 落ちた出力の末尾は待ちの詳細に載せる。答えは fix（直すステップ promotion-fix へ。上限 promotion_fix）・rerun（検査だけをやり直す。
// 上限 promotion_rerun）・abort（これまでと同じ promotion_gate_red で失敗）。どちらも上限が尽きたら失敗で終える。
// 検査が通ったら、push していないコミット（直した先頭）はここで初めて push し（promotion-push）、レビュー待ちへ進む。
func TestReflectFlowsStopAtAWaitWhenThePromotionGateFails(t *testing.T) {
	for _, id := range []string{"merge-to-default", "merge-to-default-codex"} {
		wf := parseEmbedded(t, id)
		g := wf.Step("promotion-gate")
		if g == nil {
			t.Fatalf("%s has no promotion-gate", id)
		}
		if tr := g.OnFor("fail"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "promotion-failed" || tr.Detail == nil || tr.Detail.Raw != "$steps.promotion-gate.failure_excerpt" {
			t.Errorf("%s: promotion-gate.on.fail = %s, want the wait promotion-failed with the failure excerpt", id, transitionText(tr))
		}
		if got := target(t, wf, "promotion-gate", "pass"); got != "promotion-push" {
			t.Errorf("%s: promotion-gate.on.pass goes to %s, want promotion-push", id, got)
		}
		// 検査の前に push する最初の道（push・land-push）は変えない。
		for _, step := range []string{"push", "land-push"} {
			if tr := wf.Step(step).OnFor("unchanged"); tr == nil || tr.Kind != workflow.TGoto || tr.Target != "promotion-gate" {
				t.Errorf("%s: %s.on.unchanged = %s, want promotion-gate", id, step, transitionText(tr))
			}
		}

		w := wf.Step("promotion-failed")
		if w == nil || w.Kind != "gate" || w.GateType != workflow.GateInput || w.Decider != workflow.DeciderAny {
			t.Fatalf("%s: promotion-failed = %+v, want an input wait anyone can answer", id, w)
		}
		if len(w.GateInputs) != 3 || w.GateInputs[0] != "fix" || w.GateInputs[1] != "rerun" || w.GateInputs[2] != "abort" {
			t.Errorf("%s: promotion-failed inputs = %v, want [fix rerun abort]", id, w.GateInputs)
		}
		for name, want := range map[string]int{"promotion_fix": 2, "promotion_rerun": 2} {
			if l := wf.Limit(name); l == nil || l.Value != float64(want) {
				t.Errorf("%s: limits.%s = %+v, want %d", id, name, l, want)
			}
		}
		fix := w.OnFor("fix")
		if fix == nil || fix.Kind != workflow.TGoto || fix.Target != "promotion-fix" || fix.Limit != "promotion_fix" || bindingText(fix.With) != "failure=$steps.promotion-gate.failure_excerpt,note=$gate.note,note_source=$gate.channel" || !fix.NoteOptional ||
			fix.Exhausted == nil || fix.Exhausted.Kind != workflow.TFail || fix.Exhausted.Reason != "promotion_gate_red" {
			t.Errorf("%s: promotion-failed.on.fix = %s, want goto promotion-fix with the excerpt, counted by promotion_fix, failing promotion_gate_red when exhausted", id, transitionText(fix))
		}
		rerun := w.OnFor("rerun")
		if rerun == nil || rerun.Kind != workflow.TGoto || rerun.Target != "promotion-gate" || rerun.Limit != "promotion_rerun" ||
			rerun.Exhausted == nil || rerun.Exhausted.Kind != workflow.TFail || rerun.Exhausted.Reason != "promotion_gate_rerun_exhausted" {
			t.Errorf("%s: promotion-failed.on.rerun = %s, want goto promotion-gate counted by promotion_rerun, failing when exhausted", id, transitionText(rerun))
		}
		if abort := w.OnFor("abort"); abort == nil || abort.Kind != workflow.TFail || abort.Reason != "promotion_gate_red" {
			t.Errorf("%s: promotion-failed.on.abort = %s, want a fail promotion_gate_red", id, transitionText(abort))
		}

		// 直すステップは push せず（push は検査が通った後の promotion-push だけ）、検査へ戻る。失敗は promotion_gate_red。
		pf := wf.Step("promotion-fix")
		if pf == nil || pf.Kind != "llm" || pf.Output != "schemas/promotion-fix-result.json" || pf.Prompt != "prompts/promotion-fix.md" {
			t.Fatalf("%s: promotion-fix = %+v", id, pf)
		}
		if got := bindingText(pf.With); !strings.Contains(got, "failure=$edge.failure") {
			t.Errorf("%s: promotion-fix.with = %s, want it to pass the failing output as failure=$edge.failure", id, got)
		}
		if tr := pf.OnFor("fixed"); tr == nil || tr.Kind != workflow.TGoto || tr.Target != "promotion-gate" || bindingText(tr.With) != "detail=$steps.promotion-fix.summary" {
			t.Errorf("%s: promotion-fix.on.fixed = %s, want goto promotion-gate", id, transitionText(tr))
		}
		if tr := pf.OnFor("failure"); tr == nil || tr.Kind != workflow.TFail || tr.Reason != "promotion_gate_red" {
			t.Errorf("%s: promotion-fix.on.failure = %s, want a fail promotion_gate_red", id, transitionText(tr))
		}

		push := wf.Step("promotion-push")
		if push == nil || push.Kind != "pull-request" || push.Action != "push" {
			t.Fatalf("%s: promotion-push = %+v", id, push)
		}
		for _, outcome := range []string{"pushed", "unchanged"} {
			if tr := push.OnFor(outcome); tr == nil || tr.Kind != workflow.TStep || tr.Target != "ci-route" {
				t.Errorf("%s: promotion-push.on.%s = %s, want the step ci-route (Linux CI before the review wait; PR runs go straight on to review from there)", id, outcome, transitionText(tr))
			}
		}
		for outcome, reason := range map[string]string{"rejected": "push_rejected", "unavailable": "push_failed"} {
			if tr := push.OnFor(outcome); tr == nil || tr.Kind != workflow.TFail || tr.Reason != reason {
				t.Errorf("%s: promotion-push.on.%s = %s, want a fail %s", id, outcome, transitionText(tr), reason)
			}
		}
		// land が読む検査済みの先頭は、promotion-gate の verified_ref のまま。
		if got := bindingText(wf.Step("land").With); got != "pr=$steps.adopt.pr_number,base=$steps.adopt.base,approved_ref=$edge.approved_ref,verified_ref=$steps.promotion-gate.verified_ref" {
			t.Errorf("%s: land with = %s", id, got)
		}
	}
}
