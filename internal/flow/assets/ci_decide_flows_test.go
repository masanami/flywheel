package assets_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// docs/features/ci-wait-once-before-main.md の機能要件 1・3-1・4・7（実装のフローの分）の、定義の形の試験。
// 実際にスクリプトを動かして判定を確かめる試験は internal/flow/ci_wait_decide_script_test.go、フローを通して動かす試験は internal/flow/ci_decide_flow_test.go。

var implFlowIDs = []string{"impl", "impl-codex", "impl-heavy", "impl-heavy-codex"}

const ciDecideStep = "ci-decide"

func withText(s *workflow.Step) string { return bindingText(s.With) }

// 4 つの実装のフローのどれでも、PR を出した（opened・updated）直後に、同じ名前の決めるステップを通る。
// 決めるステップの行き先は、待つ作業の ci と、待たない作業のレビュー待ちの 2 つだけで、時間切れ・誤り・型に合わない出力は ci へ進む。
func TestImplFlowsPassTheSameDecideStepRightAfterPublish(t *testing.T) {
	for _, id := range implFlowIDs {
		t.Run(id, func(t *testing.T) {
			wf := parseEmbedded(t, id)
			for _, outcome := range []string{"opened", "updated"} {
				tr := wf.Step("publish").OnFor(outcome)
				if tr == nil || tr.Target != ciDecideStep || bindingText(tr.With) != "head=$steps.publish.head_sha" {
					t.Errorf("publish.%s = %s, want %s with the published head", outcome, transitionText(tr), ciDecideStep)
				}
			}
			s := wf.Step(ciDecideStep)
			if s == nil {
				t.Fatalf("%s has no %s step", id, ciDecideStep)
			}
			if s.Kind != "command" || s.Run != "ci-wait-decide" || s.Output != "schemas/ci-wait-decide.json" || s.OutcomeField != "decision" {
				t.Errorf("%s = kind %s run %s output %s outcome_field %s", ciDecideStep, s.Kind, s.Run, s.Output, s.OutcomeField)
			}
			if got := withText(s); got != "base=$steps.resolve.base,head=$edge.head,uses_integration=$inputs.uses_integration" {
				t.Errorf("%s with = %s", ciDecideStep, got)
			}
			// 行き先は 2 つだけ（ci と、レビュー待ちのゲート）。
			targets := map[string]string{}
			for _, e := range s.On {
				switch {
				case e.T.Kind == workflow.TStep:
					targets[e.Outcome] = e.T.Target
				case e.T.Kind == workflow.TGate:
					targets[e.Outcome] = "gate:" + e.T.Target
				default:
					t.Errorf("%s.%s is %s, want a step or the review gate", ciDecideStep, e.Outcome, e.T.Kind)
				}
			}
			want := map[string]string{"wait": "ci", "skip": "gate:review", "step_timeout": "ci", "step_error": "ci", "invalid_output": "ci"}
			if len(targets) != len(want) {
				t.Errorf("%s transitions = %v, want %v", ciDecideStep, targets, want)
			}
			for o, w := range want {
				if targets[o] != w {
					t.Errorf("%s.%s goes to %q, want %q", ciDecideStep, o, targets[o], w)
				}
			}
			// 待たない理由は、決めるステップの出力の detail がレビュー待ちの詳細に載る（実行の記録に残る）。
			if tr := s.OnFor("skip"); tr == nil || tr.Detail == nil || tr.Detail.Raw != "$steps.ci-decide.detail" {
				t.Errorf("%s.skip = %s, want the review gate with the decide detail", ciDecideStep, transitionText(tr))
			}
			// スクリプトの時間切れ・誤りが長引かない。
			if s.Timeout <= 0 || s.Timeout.Minutes() > 10 {
				t.Errorf("%s timeout = %v", ciDecideStep, s.Timeout)
			}
		})
	}
}

// 決めるステップを通らずに ci へ入るのは、待ちの回し直し（ci-pending の recheck）と、重いフローの付け替え（respond.pushed: ci。別の試験）だけ。
// 4 つの定義とも、ci へ入る遷移を持つステップが同じ。
func TestImplFlowsEnterCIOnlyFromTheDecideStepAndTheRecheck(t *testing.T) {
	for _, id := range implFlowIDs {
		wf := parseEmbedded(t, id)
		var from []string
		for _, s := range wf.Steps {
			for _, e := range s.On {
				for tr := e.T; tr != nil; tr = tr.Exhausted {
					if tr.Target == "ci" {
						from = append(from, s.ID+"."+e.Outcome)
					}
				}
			}
		}
		slices.Sort(from)
		want := []string{"ci-decide.invalid_output", "ci-decide.step_error", "ci-decide.step_timeout", "ci-decide.wait", "ci-pending.recheck"}
		if !slices.Equal(from, want) {
			t.Errorf("%s: ci is entered from %v, want %v", id, from, want)
		}
	}
}

// 4 つの定義から land-ci・sync-ci のステップが無くなり、ci の後は ci-head → linux-ci → レビュー待ちと進む。スクリプト land-ci.sh は、複製したフローのために残す。
func TestImplFlowsNoLongerRunLandCIOrSyncCIButKeepTheScript(t *testing.T) {
	for _, id := range implFlowIDs {
		wf := parseEmbedded(t, id)
		for _, gone := range []string{"land-ci", "sync-ci"} {
			if wf.Step(gone) != nil {
				t.Errorf("%s still has the %s step", id, gone)
			}
		}
		for _, s := range wf.Steps {
			if s.Run == "land-ci" {
				t.Errorf("%s: step %s still runs land-ci", id, s.ID)
			}
			for _, e := range s.On {
				for tr := e.T; tr != nil; tr = tr.Exhausted {
					if tr.Target == "land-ci" || tr.Target == "sync-ci" {
						t.Errorf("%s: %s.%s goes to %s", id, s.ID, e.Outcome, tr.Target)
					}
				}
			}
		}
		for _, o := range []string{"not_needed", "disabled", "skipped_no_ci", "passed", "unverified", "failed_no_log"} {
			if got := target(t, wf, "linux-ci", o); got != "review" {
				t.Errorf("%s: linux-ci.%s goes to %s, want review", id, o, got)
			}
		}
	}
	for _, f := range []string{"workflows/scripts/land-ci.sh", "workflows/schemas/land-ci.json"} {
		if _, err := fs.Stat(assets.FS, f); err != nil {
			t.Errorf("%s must stay for copied flows: %v", f, err)
		}
	}
}

// linux-ci は、ci から ci-head を経て、今の先頭（作業ツリーの HEAD）で回る。publish の head_sha は、取り込んだ先頭を push した道（land-push）で古い。
// 落ちたときの動き（標準は 1 回回し直す・重いフローはすぐ fix）は変わらない。
func TestImplFlowsRunLinuxCIOnTheCurrentHeadAndKeepTheFailureBehaviour(t *testing.T) {
	for _, id := range implFlowIDs {
		wf := parseEmbedded(t, id)
		ci := wf.Step("ci")
		for outcome, with := range map[string]string{"green": `always="false"`, "none": "always=$steps.check-where.ci_always", "skipped": "always=$steps.check-where.ci_always"} {
			if tr := ci.OnFor(outcome); tr == nil || tr.Target != "ci-head" || bindingText(tr.With) != with {
				t.Errorf("%s: ci.%s = %s, want ci-head with %s", id, outcome, transitionText(tr), with)
			}
		}
		head := wf.Step("ci-head")
		if head == nil || head.Run != "ci-head" || head.Output != "schemas/ci-head.json" || withText(head) != "always=$edge.always" {
			t.Fatalf("%s: ci-head = %+v", id, head)
		}
		if tr := head.OnFor("ok"); tr == nil || tr.Target != "linux-ci" || bindingText(tr.With) != "always=$steps.ci-head.always" {
			t.Errorf("%s: ci-head.ok = %s, want linux-ci", id, transitionText(tr))
		}
		if got := withText(wf.Step("linux-ci")); got != "pr=$steps.publish.pr_number,base=$steps.resolve.base,head=$steps.ci-head.head_sha,always=$edge.always" {
			t.Errorf("%s: linux-ci with = %s", id, got)
		}
		failed := wf.Step("linux-ci").OnFor("failed")
		heavy := strings.HasPrefix(id, "impl-heavy")
		switch {
		case heavy && (failed.Kind != workflow.TGoto || failed.Target != "fix" || failed.Limit != "rework"):
			t.Errorf("%s: linux-ci.failed = %s, want goto fix limited by rework (unchanged)", id, transitionText(failed))
		case !heavy && (failed.Kind != workflow.TRetry || failed.Retry != 1 || failed.Exhausted == nil || failed.Exhausted.Target != "linux-ci-red"):
			t.Errorf("%s: linux-ci.failed = %s, want one retry then linux-ci-red (unchanged)", id, transitionText(failed))
		}
	}
}

// land-push で push した先頭は、決めるステップを通る（今の先頭には land-push の head_sha を渡す）。unchanged はこれまでどおりレビュー待ちへ戻る。
// 重いフローは、この道に品質ゲートを足さない。
func TestImplFlowsRouteTheLandPushedHeadThroughTheDecideStep(t *testing.T) {
	for _, id := range implFlowIDs {
		wf := parseEmbedded(t, id)
		pushed := wf.Step("land-push").OnFor("pushed")
		if pushed == nil || pushed.Kind != workflow.TGoto || pushed.Target != ciDecideStep || bindingText(pushed.With) != "head=$steps.land-push.head_sha" {
			t.Errorf("%s: land-push.pushed = %s, want %s with the land-push head", id, transitionText(pushed), ciDecideStep)
		}
		unchanged := wf.Step("land-push").OnFor("unchanged")
		if unchanged == nil || unchanged.Kind != workflow.TGate || unchanged.Target != "review" || unchanged.Detail == nil || unchanged.Detail.Raw != "$steps.land-push.detail" {
			t.Errorf("%s: land-push.unchanged = %s, want the review gate with the land-push detail", id, transitionText(unchanged))
		}
		for _, e := range wf.Step("land-push").On {
			if e.T.Target == "quality" {
				t.Errorf("%s: land-push.%s goes to quality (no gate is added on this path)", id, e.Outcome)
			}
		}
	}
}

// 重いフローの respond.pushed の候補 ci は残す（付け替えは workflow の試験が、定義の検査を通ることを確かめる）。
func TestHeavyFlowsKeepTheRespondPushedCandidateCI(t *testing.T) {
	for _, id := range []string{"impl-heavy", "impl-heavy-codex"} {
		wf := parseEmbedded(t, id)
		r := wf.Route("respond", "pushed")
		if r == nil || !slices.Equal(r.Candidates, []string{"quality", "ci"}) {
			t.Errorf("%s: respond.pushed route = %+v, want candidates [quality ci]", id, r)
		}
		if got := target(t, wf, "respond", "pushed"); got != "quality" {
			t.Errorf("%s: respond.pushed goes to %s, want quality (unchanged)", id, got)
		}
	}
}

// 変更前の組み込みのフローを複製した定義（testdata/prior-builtin。変更前の 4 つの定義の写し）は、書き換えずに読み込め、
// ci・linux-ci・land-ci・sync-ci を変更前と同じ順に通る。いまの組み込みの定義の値は写して固定しない。
func TestCopiesOfThePriorBuiltinFlowsStillLoadAndKeepTheirStepOrder(t *testing.T) {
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
	for _, id := range implFlowIDs {
		t.Run(id, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "prior-builtin", id+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			// 複製したフローは、組み込みの定義と同じ置き場（指示文・型・スクリプトの相対パス）に置かれる。
			// 複製では、定義の id をファイル名に合わせる（id の行以外は、変更前の定義のまま）。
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
			if wf.Step(ciDecideStep) != nil {
				t.Fatalf("the copy gained %s", ciDecideStep)
			}
			// 変更前の順: publish → ci → linux-ci → sync-ci → review。取り込みの push の後は land-ci → review。
			for _, step := range [][3]string{
				{"publish", "opened", "ci"}, {"publish", "updated", "ci"}, {"ci", "green", "linux-ci"}, {"ci", "none", "linux-ci"}, {"ci", "skipped", "linux-ci"},
				{"linux-ci", "passed", "sync-ci"}, {"linux-ci", "not_needed", "sync-ci"}, {"linux-ci", "unverified", "sync-ci"}, {"land-push", "pushed", "land-ci"},
				{"sync-ci", "started", "review"}, {"sync-ci", "not_needed", "review"},
			} {
				tr := wf.Step(step[0]).OnFor(step[1])
				if tr == nil {
					t.Errorf("%s: %s has no %s transition", id, step[0], step[1])
					continue
				}
				if got := tr.Target; got != step[2] {
					t.Errorf("%s: %s.%s goes to %s, want %s", id, step[0], step[1], got, step[2])
				}
			}
			if tr := wf.Step("land-ci").OnFor("started"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" {
				t.Errorf("%s: land-ci.started = %s, want the review gate", id, transitionText(tr))
			}
			// 複製したフローが使うスクリプトと型は、いまの資材に残っている（結果の種類も増えていない）。
			for _, s := range wf.Steps {
				if s.Kind == "command" {
					if _, err := os.Stat(filepath.Join(l.WorkflowDir, "scripts", s.Run+".sh")); err != nil {
						t.Errorf("%s: step %s runs %s, which is gone: %v", id, s.ID, s.Run, err)
					}
				}
			}
			linux := wf.Step("linux-ci")
			var outcomes []string
			for _, e := range linux.On {
				outcomes = append(outcomes, e.Outcome)
			}
			slices.Sort(outcomes)
			if !slices.Equal(outcomes, []string{"disabled", "failed", "failed_no_log", "not_needed", "passed", "skipped_no_ci", "unverified"}) {
				t.Errorf("%s: linux-ci outcomes = %v", id, outcomes)
			}
		})
	}
	// linux-ci の結果の種類（型）を増やしていない。
	data := readEmbedded(t, "schemas/linux-ci.json")
	for _, o := range []string{"not_needed", "disabled", "skipped_no_ci", "passed", "failed", "failed_no_log", "unverified"} {
		if !strings.Contains(string(data), `"`+o+`"`) {
			t.Errorf("schemas/linux-ci.json lacks %s", o)
		}
	}
	if strings.Contains(string(data), `"enum": ["not_needed", "disabled", "skipped_no_ci", "passed", "failed", "failed_no_log", "unverified", `) {
		t.Error("schemas/linux-ci.json outcome enum grew")
	}
}
