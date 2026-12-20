package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func draftWrite(text string) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "draft", "draft_markdown": text, "edits": []any{}}
}

func draftEdit(before, after string) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "draft", "draft_markdown": "", "edits": []map[string]string{{"before": before, "after": after}}}
}

func draftReview(findings ...any) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "review", "findings": append([]any{}, findings...)}
}

func draftTriage(fix bool, questions ...any) map[string]any {
	outcome, fixes := "ok", []string{}
	if fix {
		outcome, fixes = "fix", []string{"separate the criteria"}
	}
	return map[string]any{"outcome": outcome, "summary": "triage", "questions": append([]any{}, questions...), "fixes": fixes}
}

var draftQuestion = map[string]any{
	"question": "どちらを採りますか", "reason": "理由", "recommended": 1,
	"title": "題名", "owner_text": map[string]any{"why": "なぜ", "now": "いま", "recommended_reason": "おすすめの理由", "options": []any{
		map[string]any{"name": "A", "effect": "Aになる", "decision_change": nil}, map[string]any{"name": "B", "effect": "Bになる", "decision_change": nil}}},
	"options": []any{map[string]string{"label": "A"}, map[string]string{"label": "B"}},
}
var draftBlocker = map[string]any{"section": "受入基準", "quote": "二つの主張", "problem": "複数主張", "severity": "blocker", "suggested_fix": "分ける"}

// Exercise the actual embedded workflow through the production runner and
// App Server transport; the fake only supplies deterministic model responses.
// Each invocation must open a new thread with no external tools or write access.
func runCodexDraft(t *testing.T, draftName string, budget float64, answers ...any) (*runstate.State, string) {
	t.Helper()
	return runCodexDraftWithChange(t, draftName, budget, "", answers...)
}

func runCodexDraftWithChange(t *testing.T, draftName string, budget float64, change string, answers ...any) (*runstate.State, string) {
	t.Helper()
	dir := t.TempDir()
	work := filepath.Join(dir, "specs")
	repo := filepath.Join(dir, "repo")
	for _, path := range []string{work, repo} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{filepath.Join(work, "C-1.md"): "old draft", filepath.Join(work, "C-2.md"): "other draft", filepath.Join(repo, "source.md"): "source"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	layout, err := assets.Ensure(assets.FS, filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(layout.WorkflowDir, "scripts")
	wf, err := workflow.LoadAndValidate(filepath.Join(layout.WorkflowDir, "spec-draft-codex.yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]json.RawMessage{}
	for k, v := range map[string]string{"draft_file": draftName, "repo_dir": repo, "brief_file": filepath.Join(dir, "brief.md"), "brief_dir": dir, "challenge_id": "C-1", "base_path": "source.md"} {
		inputs[k], _ = json.Marshal(v)
	}
	var responses strings.Builder
	for i, answer := range answers {
		content, _ := json.Marshal(answer)
		msg, _ := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{
			"threadId": fmt.Sprintf("thread-%d", i+1), "turnId": "turn-1",
			"item": map[string]any{"type": "agentMessage", "text": string(content), "phase": "final_answer"},
		}})
		fmt.Fprintln(&responses, string(msg))
	}
	if err := os.WriteFile(filepath.Join(dir, "responses"), []byte(responses.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SPEC_DIR", dir)
	t.Setenv("FAKE_FENCE_LOG", filepath.Join(dir, "fence.log"))
	t.Setenv("FAKE_SPEC_CHANGE", change)
	script := `#!/bin/sh
set -eu
` + fakeCodexHandshake + `
n=0
if test -f "$FAKE_SPEC_DIR/count"; then read -r n < "$FAKE_SPEC_DIR/count"; fi
n=$((n+1))
if test "$n" = 2 && test "$FAKE_SPEC_CHANGE" = base; then
  printf '%s' 'source updated' > "$FAKE_SPEC_DIR/repo/source.md"
fi
printf '%s\n' "$n" > "$FAKE_SPEC_DIR/count"
read -r config
case "$config" in *'"method":"config/read"'*) ;; *) exit 8;; esac
printf '{"id":%s,"result":{"config":{"mcp_servers":{"external":{}}}}}\n' $((2+fence))
read -r thread
case "$thread" in *'"method":"thread/start"'*'"approvalPolicy":"never"'*'"apps":false'*'"multi_agent":false'*'"external":{"enabled":false}'*'"web_search":"disabled"'*'"sandbox":"read-only"'*) ;; *) exit 9;; esac
printf '{"id":%s,"result":{"thread":{"id":"thread-%s"},"model":"gpt-6.2-sol","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}\n' $((3+fence)) "$n"
read -r turn
printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' $((4+fence))
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-%s","turnId":"turn-1","tokenUsage":{"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":1100}}}}\n' "$n"
i=0
while IFS= read -r response; do
  i=$((i+1))
  if test "$i" = "$n"; then printf '%s\n' "$response"; break; fi
done < "$FAKE_SPEC_DIR/responses"
test "$i" = "$n"
printf '{"method":"turn/completed","params":{"threadId":"thread-%s","turn":{"id":"turn-1","status":"completed"}}}\n' "$n"
read -r finish
`
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	e, err := Start(StartParams{RunsDir: filepath.Join(dir, "runs"), WF: wf, Inputs: inputs, ScriptsDir: scripts,
		WorkflowDir: layout.WorkflowDir, Cwd: work, Origin: "test", BudgetUSD: budget,
		Models: workflow.ResolveModels(wf), Efforts: workflow.ResolveEfforts(wf)})
	if err != nil {
		t.Fatal(err)
	}
	e.Workspace, e.CodexBin, e.ClaudeBin, e.FailOnBudget = dir, bin, filepath.Join(dir, "must-not-run-claude"), true
	e.CodexFenceExe = "/fake/flywheel"
	if change == "betweenDraft" || change == "betweenBase" {
		// The runtime has saved the draft and is about to record its step
		// result. Change a file before the next step reads the folded record.
		changed := false
		e.Run.Now = func() time.Time {
			b, err := os.ReadFile(filepath.Join(work, "C-1.md"))
			if err == nil && string(b) == "new draft" && !changed {
				changed = true
				target, content := filepath.Join(work, "C-1.md"), "external edit"
				if change == "betweenBase" {
					target, content = filepath.Join(repo, "source.md"), "source updated"
				}
				if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return time.Now()
		}
	}
	st, err := e.Loop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	source := "source"
	if change == "base" || change == "betweenBase" {
		source = "source updated"
	}
	for path, want := range map[string]string{filepath.Join(work, "C-2.md"): "other draft", filepath.Join(repo, "source.md"): source} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("unrelated file changed: %s, %q, %v", path, b, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(work, "C-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	return st, string(b)
}

func TestCodexSpecDraftQuestionsAndReadOnlySteps(t *testing.T) {
	st, draft := runCodexDraft(t, "C-1.md", 4, draftEdit("old draft", "new draft"), draftReview(), draftReview(), draftReview(), draftTriage(false, draftQuestion))
	if st.Status != runstate.StatusSucceeded || draft != "new draft" {
		t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, draft, steps(st))
	}
	u := st.Unit(MainUnit)
	var questions []map[string]any
	if err := json.Unmarshal([]byte(u.Facts["spec_questions"]), &questions); err != nil || len(questions) != 1 || questions[0]["question"] != draftQuestion["question"] {
		t.Fatalf("facts=%v err=%v", u.Facts, err)
	}
	if u.Facts["spec_step_summary"] != "triage" || u.Budget.LimitUSD != 4 {
		t.Fatalf("facts/budget=%v %v", u.Facts, u.Budget)
	}
	want := []string{"write:ok", "testability:ok", "consistency:ok", "implementability:ok", "critique:ok"}
	if got := steps(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps=%v want=%v", got, want)
	}
	// 下書きづくりの Codex のステップにも柵のフックを載せる（5 回の起動のどれも gh pr merge を許さない）。
	fence, err := os.ReadFile(os.Getenv("FAKE_FENCE_LOG"))
	if err != nil || strings.Count(string(fence), "__codex-fence") != 5 || strings.Contains(string(fence), "--allow-merge") {
		t.Fatalf("fence log: %q %v", fence, err)
	}
	for i, s := range u.Rounds[0].Steps {
		if s.Engine != "codex" || s.SessionID != fmt.Sprintf("thread-%d", i+1) || !s.CostEstimated || s.CostUSD == nil || *s.CostUSD <= 0 {
			t.Fatalf("step %d: %+v", i, s)
		}
	}
}

func TestCodexSpecDraftRejectsSourceChangedDuringCritique(t *testing.T) {
	st, draft := runCodexDraftWithChange(t, "C-1.md", 4, "base", draftEdit("old draft", "new draft"), draftReview(), draftReview(), draftReview(), draftTriage(false))
	if st.Status != runstate.StatusFailed || draft != "new draft" {
		t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, draft, steps(st))
	}
}

func TestCodexSpecDraftRejectsChangeBetweenSteps(t *testing.T) {
	for _, change := range []string{"betweenDraft", "betweenBase"} {
		t.Run(change, func(t *testing.T) {
			st, draft := runCodexDraftWithChange(t, "C-1.md", 4, change, draftEdit("old draft", "new draft"), draftReview(), draftReview(), draftReview(), draftTriage(false))
			want := "new draft"
			if change == "betweenDraft" {
				want = "external edit"
			}
			if st.Status != runstate.StatusFailed || draft != want {
				t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, draft, steps(st))
			}
			got := steps(st)
			if len(got) != 2 || got[1] != "testability:step_error" {
				t.Fatalf("unexpected steps: %v", got)
			}
		})
	}
}

func TestCodexSpecDraftCorrectionsAreBounded(t *testing.T) {
	answers := []any{draftEdit("old draft", "first")}
	for i := 0; i < 3; i++ {
		answers = append(answers, draftReview(draftBlocker), draftReview(), draftReview(), draftTriage(true))
		if i < 2 {
			before := "first"
			if i > 0 {
				before = fmt.Sprintf("fix-%d", i)
			}
			answers = append(answers, draftEdit(before, fmt.Sprintf("fix-%d", i+1)))
		}
	}
	answers = append(answers, draftTriage(false, draftQuestion))
	st, draft := runCodexDraft(t, "C-1.md", 0, answers...)
	if st.Status != runstate.StatusSucceeded || draft != "fix-2" {
		t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, draft, steps(st))
	}
	got := steps(st)
	if len(got) != 16 || got[len(got)-1] != "final-questions:ok" || !strings.Contains(st.Unit(MainUnit).Facts["spec_questions"], "どちらを採りますか") {
		t.Fatalf("steps=%v facts=%v", got, st.Unit(MainUnit).Facts)
	}
}

func TestCodexSpecDraftFailuresPreserveExistingDraft(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		budget     float64
		answer     any
		reason     string
	}{
		{"failed response", "C-1.md", 0, map[string]any{"outcome": "failure", "summary": "cannot read", "draft_markdown": "", "edits": []any{}}, "write_failed"},
		{"invalid output", "C-1.md", 0, map[string]any{"outcome": "ok"}, "invalid_output"},
		{"whole rewrite refused", "C-1.md", 0, draftWrite("new draft"), "step_error"},
		{"missing passage", "C-1.md", 0, draftEdit("not found", "new"), "step_error"},
		{"path escape", "../source.md", 0, draftWrite("bad"), "step_error"},
		{"budget", "C-1.md", 0.001, draftWrite("new"), outcomeBudgetExhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, draft := runCodexDraft(t, tc.file, tc.budget, tc.answer)
			if st.Status != runstate.StatusFailed || st.Reason != tc.reason || draft != "old draft" {
				t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, draft, steps(st))
			}
		})
	}
}

func TestDraftSnapshotRefusesLinksAndConcurrentEdits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "target.md")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	if d, err := snapshotDraft(dir, json.RawMessage(`"link.md"`)); err == nil {
		_ = d.root.Close()
		t.Fatal("symlink accepted")
	}
	d, err := snapshotDraft(dir, json.RawMessage(`"target.md"`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.root.Close() }()
	if err := os.WriteFile(path, []byte("concurrent edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.save(json.RawMessage(`{"draft_markdown":"","edits":[{"before":"keep","after":"overwrite"}]}`)); err == nil {
		t.Fatal("concurrent edit overwritten")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "concurrent edit" {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestDraftSnapshotPreservesLargeOriginalAndAppliesAllOrNothing(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	original := strings.Repeat("unchanged\n", 35000) + "unique passage\n" + "overlap aaa\n"
	path := filepath.Join(repo, "source.md")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "C-1.md")
	d, err := snapshotDraft(dir, json.RawMessage(`"C-1.md"`))
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	rawRepo, _ := json.Marshal(repo)
	if err := d.snapshotBase(rawRepo, json.RawMessage(`"source.md"`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"edits":[{"before":"unique passage","after":"replaced"},{"before":"absent","after":"broken"}]}`,
		`{"edits":[{"before":"aa","after":"oops"}]}`,
	} {
		if err := d.save(json.RawMessage(bad)); err == nil {
			t.Fatal("invalid/ambiguous edit accepted")
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("partial draft written: %v", err)
		}
	}
	if err := d.save(json.RawMessage(`{"edits":[{"before":"unique passage","after":"changed"}]}`)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != strings.Replace(original, "unique passage", "changed", 1) {
		t.Fatalf("edited large source not preserved: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != original {
		t.Fatalf("source was changed: %v", err)
	}
}

func TestDraftSnapshotNewDocumentAndNoPartialChangesToExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.md")
	d, err := snapshotDraft(dir, json.RawMessage(`"new.md"`))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.save(json.RawMessage(`{"draft_markdown":"new document","edits":[]}`)); err != nil {
		t.Fatal(err)
	}
	d.close()
	d, err = snapshotDraft(dir, json.RawMessage(`"new.md"`))
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err := d.save(json.RawMessage(`{"edits":[{"before":"new","after":"old"},{"before":"absent","after":"bad"}]}`)); err == nil {
		t.Fatal("invalid edit accepted")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "new document" {
		t.Fatalf("partial changes to existing draft: %q, %v", b, err)
	}
}
