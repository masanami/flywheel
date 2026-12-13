package flow

// 複製したフローで実行を始め、同じステップの結果を入れた元のフローの実行と、公開の出力（実行の記録・契約の出力・
// 起動の引数）を比べる試験。claude・codex・gh は偽物で、実物の PR は作らない。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// replaceWithCopy は、置き場の name を source の複製に置き換える（系統の名前の試験の準備を、複製の口で作る形にする）。
func replaceWithCopy(source, name string) func(*fixture) {
	return func(f *fixture) {
		if err := os.RemoveAll(filepath.Join(FlowsDir(f.ws), name)); err != nil {
			f.t.Fatal(err)
		}
		f.copyFlow(source, name)
	}
}

// AC-1b6460e0・AC-b402221d・AC-20d8a2b9
func TestCopiedCodexTicketReviewMatchesTheSource(t *testing.T) {
	t.Parallel()
	for _, builtin := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(builtin, func(t *testing.T) {
			var originalLineage, copiedLineage string
			var original, copied []reviewStepResult
			t.Run("source", func(t *testing.T) { originalLineage, original = runCodexReview(t, builtin, "", false) })
			t.Run("copy", func(t *testing.T) {
				copiedLineage, copied = runCodexReview(t, "my-codex", builtin, false, replaceWithCopy(builtin, "my-codex"))
			})
			if t.Failed() {
				return
			}
			if originalLineage != builtin || copiedLineage != builtin {
				t.Errorf("lineage: source %q, copy %q; want %q", originalLineage, copiedLineage, builtin)
			}
			// 指摘のまとめが働いた結果どうしを比べていること。
			if outcome, kept := lastReview(t, original); outcome != "findings" || !kept {
				t.Fatalf("the source did not carry the finding: %s %v", outcome, kept)
			}
			if !reflect.DeepEqual(original, copied) {
				t.Errorf("source %+v\ncopy   %+v", original, copied)
			}
		})
	}
}

// AC-072a1afc・AC-20d8a2b9
func TestCopiedSpecDraftCodexContractMatchesTheSource(t *testing.T) {
	t.Parallel()
	var original, copied map[string]any
	run := func(name, derivedOf string, into *map[string]any, setup ...func(*fixture)) func(*testing.T) {
		return func(t *testing.T) {
			r := runCodexDraftFlow(t, name, derivedOf, 0, setup...)
			if got := r.f.recordedLineage(r.id); got != "spec-draft-codex" {
				t.Errorf("lineage = %q", got)
			}
			d := r.contract()
			if d["state"] != "succeeded" || r.draft != "new draft" {
				t.Fatalf("state %v draft %q (%v)", d["state"], r.draft, d["summary"])
			}
			*into = comparableContract(t, d, name)
		}
	}
	t.Run("source", run("spec-draft-codex", "", &original))
	t.Run("copy", run("my-draft", "spec-draft-codex", &copied, replaceWithCopy("spec-draft-codex", "my-draft")))
	if original == nil || copied == nil {
		return
	}
	if !reflect.DeepEqual(original, copied) {
		a, _ := json.MarshalIndent(original, "", " ")
		b, _ := json.MarshalIndent(copied, "", " ")
		t.Errorf("source %s\ncopy %s", a, b)
	}
}

// walked は 1 つの実行がたどった道。
type walked struct {
	lineage string
	started []string // 始めたステップの順
	path    []string // 遷移の順
}

// walkIntoIntegration はシステムの ticket 系の source（copied なら、その複製）を統合ブランチ宛てでレビュー待ちまで進め、
// ready で merge まで進める。どの llm のステップにも gh pr merge の拒否が渡ったことも確かめる。
func walkIntoIntegration(t *testing.T, source string, copied bool) walked {
	t.Helper()
	light := strings.HasPrefix(source, "ticket-light")
	peer := strings.HasSuffix(source, "-claude-review")
	name := source
	if copied {
		name = source + "-copy"
	}
	inputs := []string{"uses_integration=true", "challenge_id=C-1"}

	var f *fixture
	var codex *codexTicketFixture
	var id string
	var mergeReviewCall int // merge-review が何回目の codex の起動か
	approve := func(head string) map[string]any {
		return map[string]any{"outcome": "approve", "summary": "確かめた", "reviewed_head": head}
	}
	place := func() {
		if copied {
			f.copyFlow(source, "")
		}
	}
	start := func(inputs []string) string {
		env, out, errb := f.env()
		code := Start(env, StartOptions{Name: name, Inputs: inputs, PermissionMode: "auto", DelegatedRun: "R-start"})
		d := decodeDoc(t, out.String())
		if code != ExitOK || d.RunID == nil {
			t.Fatalf("start %s: exit %d %s (%s)", name, code, errb.String(), d.Summary)
		}
		return *d.RunID
	}
	switch {
	case !strings.Contains(source, "codex"):
		if light {
			var extra []string
			f, extra = newLightFixture(t)
			inputs = append(extra, inputs...)
		} else {
			f = newFixture(t, "5.3.0")
		}
		place()
		id = start(append([]string{"issue=42"}, inputs...))
	default:
		codex = newCodexTicketFixture(t)
		f = codex.f
		n := 0
		next := func(out map[string]any) { n++; codex.respond(n, out) }
		if light {
			f.branch = "feature/task-12-light"
			next(implementPass)
			next(reviewResult("clean"))
			if peer {
				f.respond(1, claudeStructured(reviewResult("clean"), 0.5))
			}
		} else {
			codex.analyze("no")
			n = 2
			next(ticketReview("clean", ""))
			next(ticketVerifiedReview("clean", ""))
			if peer {
				f.respond(1, claudeStructured(ticketVerifiedReview("clean", ""), 0.5))
			}
		}
		next(ticketCommitPass())
		mergeReviewCall = n + 1
		place()
		id = codex.start(name, inputs...)
	}
	f.reviewWait(id)
	head := f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	if codex != nil {
		codex.respond(mergeReviewCall, approve(head))
	} else {
		f.respond(f.claudeCalls()+1, claudeStructured(approve(head), 0.5))
	}
	f.ghFile("merge.then", prViewJSON("MERGED", head, integrationBase, false))
	f.ready(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)

	f.assertPath(id, "merge-route:integration→merge-review", "merge-review:approve→merge", "merge:landed→cleanup")
	if n := f.merges(); n != 1 {
		t.Errorf("gh pr merge was called %d times, want 1", n)
	}
	ev := f.lightEvents(id)

	// 起動した llm のステップのすべてに拒否が渡る。
	wf := f.load(id)
	def, err := workflow.Parse(wf.Workflow.Path, []byte(readText(t, wf.Workflow.Path)))
	if err != nil {
		t.Fatal(err)
	}
	claudeSteps, codexSteps := 0, 0
	for _, step := range ev.started {
		s := def.Step(step)
		switch {
		case s == nil || s.Kind != "llm":
		case s.Provider() == "codex":
			codexSteps++
		default:
			claudeSteps++
			assertDenied(t, step, f.claudeArgvForStep(id, step), true)
		}
	}
	if got := f.claudeCalls(); got != claudeSteps {
		t.Errorf("claude was started %d times for %d llm steps", got, claudeSteps)
	}
	if codex != nil {
		if codexSteps != mergeReviewCall {
			t.Errorf("codex llm steps = %d, want %d", codexSteps, mergeReviewCall)
		}
		// Codex のステップは、柵が gh pr merge を許さない（--allow-merge を付けない）。
		for n := 1; n <= mergeReviewCall; n++ {
			if args := codex.call(n, "args"); !strings.Contains(args, "__codex-fence") || strings.Contains(args, "--allow-merge") {
				t.Errorf("codex call %d: %s", n, args)
			}
		}
	}
	if claudeSteps+codexSteps == 0 {
		t.Error("no llm step ran")
	}
	return walked{lineage: f.recordedLineage(id), started: ev.started, path: ev.all}
}

// AC-1c4e38a6・AC-28407e98・AC-d082684e・AC-20d8a2b9: システムの ticket 系の複製は、同じステップの結果の並びに対して元と同じ
// ステップを同じ順にたどり、統合ブランチ宛ての実行は merge-review と merge（pull-request の land）を通って入る。
func TestCopiedTicketFlowsWalkTheSameStepsAndLandThroughMergeReview(t *testing.T) {
	t.Parallel()
	for _, source := range builtinTicketFlows {
		t.Run(source, func(t *testing.T) {
			var original, copied walked
			t.Run("source", func(t *testing.T) { original = walkIntoIntegration(t, source, false) })
			t.Run("copy", func(t *testing.T) { copied = walkIntoIntegration(t, source, true) })
			if t.Failed() {
				return
			}
			if copied.lineage != source || original.lineage != source {
				t.Errorf("lineage: source %q, copy %q", original.lineage, copied.lineage)
			}
			if !slices.Equal(original.started, copied.started) {
				t.Errorf("steps:\nsource %v\ncopy   %v", original.started, copied.started)
			}
			if !slices.Equal(original.path, copied.path) {
				t.Errorf("transitions:\nsource %v\ncopy   %v", original.path, copied.path)
			}
		})
	}
}

// AC-1c4e38a6: ワークスペースの定義（ファイルの形）の複製も、元と同じステップを同じ順にたどる。系統の名前は元の名前。
func TestCopiedWorkspaceFlowWalksTheSameSteps(t *testing.T) {
	t.Parallel()
	run := func(name string, copied bool, into *walked) func(*testing.T) {
		return func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.placeFlow("hello", "hello")
			if copied {
				f.copyFlow("hello", name)
			}
			f.respond(1, syncResolved(0.2))
			f.respond(2, syncResolved(0.2))
			d, errOut, code := f.startFlow(name)
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
			}
			f.waitState(*d.RunID, "waiting")
			f.waitRunnerExit(*d.RunID)
			f.resumeGo(*d.RunID)
			f.waitState(*d.RunID, "succeeded")
			f.waitRunnerExit(*d.RunID)
			ev := f.lightEvents(*d.RunID)
			*into = walked{lineage: f.recordedLineage(*d.RunID), started: ev.started, path: ev.all}
		}
	}
	var original, copied walked
	t.Run("source", run("hello", false, &original))
	t.Run("copy", run("my-hello", true, &copied))
	if t.Failed() {
		return
	}
	if !slices.Equal(original.started, []string{"greet", "again"}) {
		t.Fatalf("the source ran %v", original.started)
	}
	if !reflect.DeepEqual(original, copied) {
		t.Errorf("source %+v\ncopy   %+v", original, copied)
	}
}
