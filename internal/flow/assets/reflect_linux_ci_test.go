package assets_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ci-wait-once-before-main（S1）: 上げるフロー 2 本は、promotion-push の後・レビュー待ちの前に、main に入れる前の Linux の CI（linux-ci）を置く。
// 統合ブランチの名前を受けた依頼（adopt の source が integration）だけが通り、PR の URL を受けた依頼は、いまの順のままレビュー待ちへ進む。
func TestReflectFlowsRunLinuxCIOnlyForAnIntegrationBranch(t *testing.T) {
	for _, id := range []string{"merge-to-default", "merge-to-default-codex"} {
		wf := parseEmbedded(t, id)
		route := wf.Step("ci-route")
		if route == nil || route.Kind != "select" || route.Value == nil || route.Value.Raw != "$steps.adopt.source" {
			t.Fatalf("%s: ci-route = %+v, want a select on $steps.adopt.source", id, route)
		}
		if tr := route.OnFor("integration"); tr == nil || tr.Kind != workflow.TStep || tr.Target != "merge-only" {
			t.Errorf("%s: ci-route.integration = %s, want merge-only", id, transitionText(tr))
		}
		// PR の URL を受けた依頼は linux-ci を通らず、昇格前の検査の説明を添えてレビュー待ちへ。
		if tr := route.OnFor("pr"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" || tr.Detail == nil || tr.Detail.Raw != "$steps.promotion-gate.message" {
			t.Errorf("%s: ci-route.pr = %s, want the review wait with the promotion gate message", id, transitionText(tr))
		}

		// 衝突の無い取り込みだけなら linux-ci を通らずレビュー待ちへ。見分けられない・判定が失敗したときは linux-ci へ。
		mo := wf.Step("merge-only")
		if mo == nil || mo.Kind != "command" || mo.Run != "merge-only-check" || mo.Output != "schemas/merge-only-check.json" || mo.OutcomeField != "outcome" {
			t.Fatalf("%s: merge-only = %+v", id, mo)
		}
		if got := bindingText(mo.With); got != "head=$steps.promotion-push.head_sha,base=$steps.adopt.base" {
			t.Errorf("%s: merge-only with = %s", id, got)
		}
		if tr := mo.OnFor("merge_only"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" {
			t.Errorf("%s: merge-only.merge_only = %s, want the review wait", id, transitionText(tr))
		}
		for _, o := range []string{"not_merge_only", "unknown", "step_timeout", "step_error", "invalid_output"} {
			if tr := mo.OnFor(o); tr == nil || tr.Kind != workflow.TStep || tr.Target != "linux-ci" {
				t.Errorf("%s: merge-only.%s = %s, want linux-ci", id, o, transitionText(tr))
			}
		}

		// linux-ci: 渡す先頭は promotion-push の後の先頭、base は main、branch は統合ブランチ。時間の上限は実装のフローと同じ 75 分。
		ci := wf.Step("linux-ci")
		if ci == nil || ci.Kind != "command" || ci.Run != "linux-ci" || ci.Output != "schemas/linux-ci.json" || ci.OutcomeField != "outcome" {
			t.Fatalf("%s: linux-ci = %+v", id, ci)
		}
		if got := bindingText(ci.With); got != "pr=$steps.adopt.pr_number,base=$steps.adopt.base,head=$steps.promotion-push.head_sha,branch=$steps.adopt.branch" {
			t.Errorf("%s: linux-ci with = %s", id, got)
		}
		if ci.Timeout.Minutes() != 75 {
			t.Errorf("%s: linux-ci timeout = %v, want 75m", id, ci.Timeout)
		}
		for _, o := range []string{"not_needed", "disabled", "skipped_no_ci", "passed", "unverified", "failed_no_log"} {
			if tr := ci.OnFor(o); tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" || tr.Detail == nil || tr.Detail.Raw != "$steps.promotion-gate.message" {
				t.Errorf("%s: linux-ci.%s = %s, want the review wait with the promotion gate message", id, o, transitionText(tr))
			}
		}
		// failed は機械で回し直さず、選ぶ待ちへ。詳細は失敗したログの末尾。
		if tr := ci.OnFor("failed"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "linux-ci-failed" || tr.Detail == nil || tr.Detail.Raw != "$steps.linux-ci.failure_log_excerpt" {
			t.Errorf("%s: linux-ci.failed = %s, want the wait linux-ci-failed with the failure log", id, transitionText(tr))
		}

		w := wf.Step("linux-ci-failed")
		if w == nil || w.Kind != "gate" || w.GateType != workflow.GateInput || w.Decider != workflow.DeciderAny || !w.RunRecordBasis {
			t.Fatalf("%s: linux-ci-failed = %+v, want an input wait anyone can answer with run_record_basis", id, w)
		}
		if len(w.GateInputs) != 3 || w.GateInputs[0] != "fix" || w.GateInputs[1] != "rerun" || w.GateInputs[2] != "abort" {
			t.Errorf("%s: linux-ci-failed inputs = %v", id, w.GateInputs)
		}
		if w.OwnerText == nil {
			t.Errorf("%s: linux-ci-failed has no owner_text", id)
		}
		fix := w.OnFor("fix")
		if fix == nil || fix.Kind != workflow.TGoto || fix.Target != "promotion-fix" || fix.Limit != "promotion_fix" || bindingText(fix.With) != "failure=$steps.linux-ci.failure_log_excerpt,note=$gate.note,note_source=$gate.channel" || !fix.NoteOptional ||
			fix.Exhausted == nil || fix.Exhausted.Kind != workflow.TFail || fix.Exhausted.Reason != "linux_ci_red" {
			t.Errorf("%s: linux-ci-failed.fix = %s", id, transitionText(fix))
		}
		rerun := w.OnFor("rerun")
		if rerun == nil || rerun.Kind != workflow.TGoto || rerun.Target != "linux-ci" || rerun.Limit != "linux_ci_rerun" ||
			rerun.Exhausted == nil || rerun.Exhausted.Kind != workflow.TFail || rerun.Exhausted.Reason != "linux_ci_rerun_exhausted" {
			t.Errorf("%s: linux-ci-failed.rerun = %s", id, transitionText(rerun))
		}
		if abort := w.OnFor("abort"); abort == nil || abort.Kind != workflow.TFail || abort.Reason != "linux_ci_red" {
			t.Errorf("%s: linux-ci-failed.abort = %s, want a fail linux_ci_red", id, transitionText(abort))
		}
		if l := wf.Limit("linux_ci_rerun"); l == nil || l.Value != 2 {
			t.Errorf("%s: limits.linux_ci_rerun = %+v, want 2", id, l)
		}
		if l := wf.Limit("promotion_fix"); l == nil || l.Value != 2 {
			t.Errorf("%s: limits.promotion_fix = %+v, want 2 (shared with the promotion gate fix)", id, l)
		}
		// 直した後は promotion-gate → promotion-push → linux-ci と進む（直すステップの行き先は検査）。
		if tr := wf.Step("promotion-fix").OnFor("fixed"); tr == nil || tr.Target != "promotion-gate" {
			t.Errorf("%s: promotion-fix.fixed = %s, want promotion-gate", id, transitionText(tr))
		}
		// land-ci のステップは無く、スクリプトは残っている。
		if wf.Step("land-ci") != nil {
			t.Errorf("%s still has a land-ci step", id)
		}
	}
	if _, err := os.Stat(filepath.Join("files", "workflows", "scripts", "land-ci.sh")); err != nil {
		t.Errorf("scripts/land-ci.sh is gone: %v", err)
	}
}
func TestCopiesOfThePriorReflectFlowsStillLoadAndKeepTheirStepOrder(t *testing.T) {
	root := filepath.Join(t.TempDir(), "runtime", "test")
	l, err := assets.Ensure(assets.FS, root)
	if err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(t.TempDir(), "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agents, "feature-implementer.md"), []byte("---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	workflow.RegisterObservation("pr-state", []string{"merged", "open", "closed"})
	workflow.RegisterObservationInputs("pr-state", "pr")
	for _, id := range []string{"merge-to-default", "merge-to-default-codex"} {
		t.Run(id, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "prior-builtin", id+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			copyID := "copy-of-" + id
			text := strings.Replace(string(data), "\nid: "+id+"\n", "\nid: "+copyID+"\n", 1)
			if text == string(data) {
				t.Fatalf("testdata/prior-builtin/%s.yaml has no id line", id)
			}
			copyPath := filepath.Join(l.WorkflowDir, copyID+".yaml")
			if err := os.WriteFile(copyPath, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			wf, err := workflow.LoadAndValidate(copyPath, workflow.Options{ScriptsDir: filepath.Join(l.WorkflowDir, "scripts"), AgentsDir: agents})
			if err != nil {
				t.Fatalf("the copy of the prior %s must load unchanged: %v", id, err)
			}
			if wf.Step("linux-ci") != nil || wf.Step("ci-route") != nil {
				t.Fatalf("the copy gained a linux-ci or ci-route step")
			}
			if got := target(t, wf, "land-push", "pushed"); got != "land-ci" {
				t.Errorf("land-push.pushed goes to %s, want land-ci", got)
			}
			for _, o := range []string{"started", "not_needed", "disabled", "unverified", "step_timeout", "step_error", "invalid_output"} {
				if tr := wf.Step("land-ci").OnFor(o); tr == nil || tr.Kind != workflow.TGoto || tr.Target != "promotion-gate" {
					t.Errorf("land-ci.%s = %s, want promotion-gate", o, transitionText(tr))
				}
			}
			for _, o := range []string{"pushed", "unchanged"} {
				if tr := wf.Step("promotion-push").OnFor(o); tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" {
					t.Errorf("promotion-push.%s = %s, want the review wait", o, transitionText(tr))
				}
			}
			if _, err := os.Stat(filepath.Join(l.WorkflowDir, "scripts", "land-ci.sh")); err != nil {
				t.Errorf("scripts/land-ci.sh is gone: %v", err)
			}
		})
	}
}
