package flow

// 埋め込んだ定義 spec-draft を偽の claude で実行し、契約の出力の facts を確かめる。
// 仕組みの試験（spec_draft_test.go）は代わりの定義を差し込むので、定義の facts はここで確かめる。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// runEmbeddedSpecDraft は定義 spec-draft を始め、state で終わった実行の契約の出力を返す。
// answers は起動の順の、claude の型付きの出力。Codex は使えない環境なので、2 人目は代わりの批評（Claude）に代わる。
// 順は write → 1 人目の批評 → 代わりの批評 → 振り分け。
func runEmbeddedSpecDraft(t *testing.T, state string, answers ...any) contractDoc {
	t.Helper()
	f := &specFixture{fixture: newFixture(t, "5.3.0")}
	f.dir = filepath.Join(f.ws, ".flywheel", "specs")
	briefDir := filepath.Join(f.ws, ".flywheel", "briefs")
	for _, dir := range []string{f.dir, briefDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.setToolEnv("GIT_CEILING_DIRECTORIES", f.root)
	// 本物の codex を起動しない: 起動できない偽（2 人目は代わりの批評に代わる）。
	f.installCodex("#!/bin/sh\nexit 7\n")
	for i, a := range answers {
		f.respond(i+1, claudeStructured(a, 1))
	}
	d := f.specCall(func(env Env) int {
		return Start(env, StartOptions{Name: SpecDraftFlow, PermissionMode: "auto", DelegatedRun: "R-1", Inputs: []string{
			"draft_file=C-1.md", "brief_file=" + filepath.Join(briefDir, "C-1.md"), "brief_dir=" + briefDir,
			"repo_dir=" + f.ws, "challenge_id=C-1",
		}})
	})
	if d.RunID == nil {
		t.Fatalf("start doc %+v", d)
	}
	return f.finished(*d.RunID, state)
}

func specWriteAnswer(outcome, summary string) map[string]any {
	return map[string]any{"outcome": outcome, "summary": summary, "started_from": "new", "changes": []any{}, "unasked": []any{}, "questions": []any{}}
}

func specFirstAnswer(outcome, summary string) map[string]any {
	return map[string]any{"outcome": outcome, "summary": summary, "findings": []any{}, "scope": "full", "changes": []any{}, "prior_unasked": []any{}, "prior_questions": []any{}}
}

func specSecondAnswer(summary string) map[string]any {
	return map[string]any{"outcome": "ok", "summary": summary, "findings": []any{}}
}

func specTriageAnswer(summary string, questions ...any) map[string]any {
	return map[string]any{"outcome": "ok", "summary": summary, "questions": append([]any{}, questions...), "fixes": []any{}, "unasked": []any{}}
}

func assertStepSummaryFact(t *testing.T, d contractDoc, want string) {
	t.Helper()
	if got, ok := d.Facts["spec_step_summary"]; !ok || got != want {
		t.Fatalf("facts = %v, want spec_step_summary %q (%s)", d.Facts, want, d.Summary)
	}
}

// S2b-2 の AC-380
func TestSpecDraftStepSummaryFactIsWriteSummaryWhenWriteFails(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: パッケージの変数（assets.FS）を差し替える準備を使う。
	assertStepSummaryFact(t, runEmbeddedSpecDraft(t, "failed", specWriteAnswer("failure", "X")), "X")
}

// S2b-2 の AC-381
func TestSpecDraftStepSummaryFactIsCritiqueSummaryWhenCritiqueFails(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: パッケージの変数（assets.FS）を差し替える準備を使う。
	d := runEmbeddedSpecDraft(t, "failed", specWriteAnswer("ok", "X"), specFirstAnswer("failure", "Y"))
	assertStepSummaryFact(t, d, "Y")
}

// S2b-2 の AC-382: 最後に成功して終わった振り分けのステップの要約になる。
func TestSpecDraftStepSummaryFactIsTriageSummaryWhenAllSucceed(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: パッケージの変数（assets.FS）を差し替える準備を使う。
	d := runEmbeddedSpecDraft(t, "succeeded", specWriteAnswer("ok", "X"), specFirstAnswer("ok", "F"), specSecondAnswer("S"), specTriageAnswer("Y"))
	assertStepSummaryFact(t, d, "Y")
}

// S2b-2 の AC-383: spec_questions は、問いの配列の JSON の文字列のまま。spec_unasked は空の配列。
func TestSpecDraftSpecQuestionsFactIsUnchanged(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: パッケージの変数（assets.FS）を差し替える準備を使う。
	question := map[string]any{
		"question": "どうするか", "options": []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}},
		"recommended": 1, "reason": "理由",
	}
	d := runEmbeddedSpecDraft(t, "succeeded", specWriteAnswer("ok", "X"), specFirstAnswer("ok", "F"), specSecondAnswer("S"), specTriageAnswer("Y", question))
	// キーの順は偽の claude の応答（encoding/json が辞書順に書く）のまま。
	const want = `[{"options":[{"label":"A"},{"label":"B"}],"question":"どうするか","reason":"理由","recommended":1}]`
	if got := d.Facts["spec_questions"]; got != want {
		t.Fatalf("spec_questions = %s, want %s (%s)", got, want, d.Summary)
	}
	if got := d.Facts["spec_unasked"]; got != "[]" {
		t.Fatalf("spec_unasked = %s, want []", got)
	}
}

// The digest belongs to the runtime, not a model's structured output.
func TestCodexSpecDraftVersionFacts(t *testing.T) {
	t.Parallel()
	u := &runstate.Unit{Key: mainUnit, Status: runstate.StatusSucceeded, Facts: map[string]string{
		"spec_base_sha256": "model base", "spec_draft_sha256": "model draft", "spec_questions": "[]",
	}}
	st := &runstate.State{RunID: "r1", Status: runstate.StatusSucceeded, Workflow: runstate.WorkflowRef{ID: SpecDraftCodexFlow}, Units: []*runstate.Unit{u}}
	d := contractFromView(newView(st), "")
	if _, ok := d.Facts["spec_base_sha256"]; ok {
		t.Fatal("unverified model base version leaked into contract")
	}
	if _, ok := d.Facts["spec_draft_sha256"]; ok {
		t.Fatal("unverified model draft version leaked into contract")
	}
	u.SpecDraftVersion = &runstate.SpecDraftVersion{BaseSHA256: "verified base", DraftSHA256: "verified draft"}
	d = contractFromView(newView(st), "")
	if d.Facts["spec_base_sha256"] != "verified base" || d.Facts["spec_draft_sha256"] != "verified draft" || d.Facts["spec_questions"] != "[]" {
		t.Fatalf("facts = %v", d.Facts)
	}
}
