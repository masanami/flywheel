package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 下書きづくり spec-draft-codex（主が Codex）の、組み込みの定義そのものを偽の codex・偽の claude で動かす試験。
// 偽が決まった応答を返すだけで、遷移・$edge の受け渡し・読み取り専用の起動・下書きの版の照合・使えないときの代わり・直しの上限は、本番の経路を通る。
// Codex のステップは write・consistency（1 人目）・critique（振り分け）・fix・final-questions・implementability-fallback。
// Claude のステップは implementability（2 人目）だけ。

// cdWriteFields は write の出力の型の共通の欄（始めからの下書きの有無・直した所・打ち切った点・問い）を足す。
func cdWriteFields(m map[string]any) map[string]any {
	for k, v := range map[string]any{"started_from": "existing", "changes": []any{}, "unasked": []any{}, "questions": []any{}} {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	return m
}

func draftWrite(text string) map[string]any {
	return cdWriteFields(map[string]any{"outcome": "ok", "summary": "draft", "draft_markdown": text, "edits": []any{}})
}

func draftEdit(before, after string) map[string]any {
	return cdWriteFields(map[string]any{"outcome": "ok", "summary": "draft", "draft_markdown": "", "edits": []map[string]string{{"before": before, "after": after}}})
}

func cdChange(section, point string) map[string]any {
	return map[string]any{"section": section, "point": point}
}

func cdUnasked(kind, point string) map[string]any {
	return map[string]any{"kind": kind, "section": "受入基準", "point": point, "note": ""}
}

// cdFix は fix の出力。直した所の一覧・前の回の打ち切った点・持ち越す問いを写す（本物は指示文で写させる）。
func cdFix(before, after string, prior, priorQ []any, changes ...any) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "fix", "draft_markdown": "", "edits": []map[string]string{{"before": before, "after": after}},
		"changes": append([]any{}, changes...), "unasked": append([]any{}, prior...), "prior_questions": append([]any{}, priorQ...)}
}

// cdFirst は 1 人目（consistency）の出力。changes・prior_unasked・prior_questions は受け取った値を写す。
func cdFirst(scope string, changes, prior, priorQ []any, findings ...any) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "first", "findings": append([]any{}, findings...), "scope": scope,
		"changes": append([]any{}, changes...), "prior_unasked": append([]any{}, prior...), "prior_questions": append([]any{}, priorQ...)}
}

// draftReview は 2 人目（と代わり）の出力。
func draftReview(findings ...any) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "review", "findings": append([]any{}, findings...)}
}

func draftTriage(fix bool, unasked []any, questions ...any) map[string]any {
	outcome, fixes := "ok", []string{}
	if fix {
		outcome, fixes = "fix", []string{"separate the criteria"}
	}
	return map[string]any{"outcome": outcome, "summary": "triage", "questions": append([]any{}, questions...), "fixes": fixes, "unasked": append([]any{}, unasked...)}
}

var draftQuestion = map[string]any{
	"question": "どちらを採りますか", "reason": "理由", "recommended": 1,
	"title": "題名", "owner_text": map[string]any{"why": "なぜ", "now": "いま", "recommended_reason": "おすすめの理由", "options": []any{
		map[string]any{"name": "A", "effect": "Aになる", "decision_change": nil}, map[string]any{"name": "B", "effect": "Bになる", "decision_change": nil}}},
	"options": []any{map[string]string{"label": "A"}, map[string]string{"label": "B"}},
}
var draftBlocker = map[string]any{"section": "受入基準", "quote": "二つの主張", "problem": "複数主張", "severity": "blocker", "suggested_fix": "分ける"}

// cdOpts は、実行の始め方と、偽の claude（2 人目）の用意。
type cdOpts struct {
	draftName  string
	budget     float64
	change     string                      // "" / base / betweenDraft / betweenBase（Codex のステップの間の変更）
	claude     []map[string]any            // 偽の claude の n 回目の型付きの出力
	claudeRaw  map[int]string              // 偽の claude の n 回目の応答の丸ごと（終了コードの行から）。claude より優先
	claudeRun  map[int]string              // 偽の claude の n 回目が、応答の前にカレントディレクトリで実行するスクリプト
	claudeHang map[int]bool                // 偽の claude の n 回目は返事をしない（時間切れにする）
	tweak      func(wf *workflow.Workflow) // 定義の調整（時間の上限など）
}

type cdRun struct {
	st     *runstate.State
	draft  string
	dir    string
	claude string
	runDir string
}

func (r *cdRun) claudePrompt(t *testing.T, n int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.claude, "calls", fmt.Sprintf("%d.stdin", n)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (r *cdRun) codexPrompt(t *testing.T, step string, attempt int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.runDir, runstate.LogsDir, fmt.Sprintf("%s.%d.prompt.md", step, attempt)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Exercise the actual embedded workflow through the production runner and
// App Server transport; the fakes only supply deterministic model responses.
// Each Codex invocation must open a new thread with no external tools or write access.
func runCodexDraft(t *testing.T, draftName string, budget float64, answers ...any) (*runstate.State, string) {
	t.Helper()
	r := runCodexDraftOpts(t, cdOpts{draftName: draftName, budget: budget}, answers...)
	return r.st, r.draft
}

func runCodexDraftOpts(t *testing.T, o cdOpts, answers ...any) *cdRun {
	t.Helper()
	dir := t.TempDir()
	work := filepath.Join(dir, "specs")
	repo := filepath.Join(dir, "repo")
	for _, path := range []string{work, repo, filepath.Join(dir, "claude", "responses")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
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
	if o.tweak != nil {
		o.tweak(wf)
	}
	inputs := map[string]json.RawMessage{}
	for k, v := range map[string]string{"draft_file": o.draftName, "repo_dir": repo, "brief_file": filepath.Join(dir, "brief.md"), "brief_dir": dir, "challenge_id": "C-1", "base_path": "source.md"} {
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
	claudeDir := filepath.Join(dir, "claude")
	for i, a := range o.claude {
		out, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "session_id": "@SID@", "total_cost_usd": 0.01, "structured_output": a, "result": "{}"})
		if err := os.WriteFile(filepath.Join(claudeDir, "responses", fmt.Sprint(i+1)), []byte("0\n"+string(out)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for n, raw := range o.claudeRaw {
		if err := os.WriteFile(filepath.Join(claudeDir, "responses", fmt.Sprint(n)), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for n, script := range o.claudeRun {
		if err := os.WriteFile(filepath.Join(claudeDir, "responses", fmt.Sprintf("%d.run", n)), []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for n := range o.claudeHang {
		if err := os.WriteFile(filepath.Join(claudeDir, "responses", fmt.Sprintf("%d.sleep", n)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE_CLAUDE_DIR", claudeDir)
	t.Setenv("FAKE_SPEC_DIR", dir)
	t.Setenv("FAKE_FENCE_LOG", filepath.Join(dir, "fence.log"))
	t.Setenv("FAKE_SPEC_CHANGE", o.change)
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
		WorkflowDir: layout.WorkflowDir, Cwd: work, Origin: "test", BudgetUSD: o.budget,
		Models: workflow.ResolveModels(wf), Efforts: workflow.ResolveEfforts(wf)})
	if err != nil {
		t.Fatal(err)
	}
	e.Workspace, e.CodexBin, e.FailOnBudget = dir, bin, true
	e.ClaudeBin, _ = filepath.Abs(filepath.Join("testdata", "scripts", "fake-claude.sh"))
	e.CodexFenceExe = "/fake/flywheel"
	e.KillGrace, e.PollInterval = time.Second, 20*time.Millisecond
	if o.change == "betweenDraft" || o.change == "betweenBase" {
		// The runtime has saved the draft and is about to record its step
		// result. Change a file before the next step reads the folded record.
		changed := false
		e.Run.Now = func() time.Time {
			b, err := os.ReadFile(filepath.Join(work, "C-1.md"))
			if err == nil && string(b) == "new draft" && !changed {
				changed = true
				target, content := filepath.Join(work, "C-1.md"), "external edit"
				if o.change == "betweenBase" {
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
	if o.change == "base" || o.change == "betweenBase" {
		source = "source updated"
	}
	if len(o.claudeRun) == 0 { // Claude のステップが書き換える試験は、中身を自分で確かめる。
		for path, want := range map[string]string{filepath.Join(work, "C-2.md"): "other draft", filepath.Join(repo, "source.md"): source} {
			b, err := os.ReadFile(path)
			if err != nil || string(b) != want {
				t.Fatalf("unrelated file changed: %s, %q, %v", path, b, err)
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(work, "C-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	return &cdRun{st: st, draft: string(b), dir: dir, claude: claudeDir, runDir: e.Run.Dir}
}

func TestCodexSpecDraftQuestionsAndReadOnlySteps(t *testing.T) {
	r := runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", claude: []map[string]any{draftReview()}},
		draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil), draftTriage(false, []any{cdUnasked("writing", "KEPT")}, draftQuestion))
	st := r.st
	if st.Status != runstate.StatusSucceeded || r.draft != "new draft" {
		t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, r.draft, steps(st))
	}
	u := st.Unit(MainUnit)
	var questions []map[string]any
	if err := json.Unmarshal([]byte(u.Facts["spec_questions"]), &questions); err != nil || len(questions) != 1 || questions[0]["question"] != draftQuestion["question"] {
		t.Fatalf("facts=%v err=%v", u.Facts, err)
	}
	if !strings.Contains(u.Facts["spec_unasked"], "KEPT") {
		t.Errorf("spec_unasked = %s", u.Facts["spec_unasked"])
	}
	if u.Facts["spec_step_summary"] != "triage" || u.Budget.LimitUSD != 4 {
		t.Fatalf("facts/budget=%v %v", u.Facts, u.Budget)
	}
	want := []string{"write:ok", "consistency:ok", "implementability:ok", "critique:ok"}
	if got := steps(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps=%v want=%v", got, want)
	}
	// 下書きづくりの Codex のステップにも柵のフックを載せる（3 回の起動のどれも gh pr merge を許さない）。
	fence, err := os.ReadFile(os.Getenv("FAKE_FENCE_LOG"))
	if err != nil || strings.Count(string(fence), "__codex-fence") != 3 || strings.Contains(string(fence), "--allow-merge") {
		t.Fatalf("fence log: %q %v", fence, err)
	}
	// 1 人目は Codex の gpt-6.3-astra・medium、2 人目は Claude の fable・medium。
	for i, w := range []struct{ engine, model, effort string }{{"codex", "gpt-6.3-astra", "xhigh"}, {"codex", "gpt-6.3-astra", "medium"}, {"claude", "fable", "medium"}, {"codex", "gpt-6.3-astra", "xhigh"}} {
		s := u.Rounds[0].Steps[i]
		if s.Engine != w.engine || s.Model != w.model || s.Effort != w.effort {
			t.Errorf("step %d (%s): engine %q model %q effort %q, want %v", i, s.Step, s.Engine, s.Model, s.Effort, w)
		}
		if w.engine == "codex" && (!s.CostEstimated || s.CostUSD == nil || *s.CostUSD <= 0) {
			t.Errorf("step %d: %+v", i, s)
		}
	}
	// 2 人目は読むだけの道具（Read・Grep・Glob）だけで起動される（--tools の値）。
	argv, err := os.ReadFile(filepath.Join(r.claude, "calls", "1.argv"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(argv)), "\n")
	if i := slices.Index(args, "--tools"); i < 0 || i+1 >= len(args) || args[i+1] != "Read,Grep,Glob" {
		t.Errorf("the second critic's argv lacks --tools Read,Grep,Glob: %q", args)
	}
	if i := slices.Index(args, "--model"); i < 0 || args[i+1] != "fable" {
		t.Errorf("the second critic's model: %q", args)
	}
	// 2 人目の指摘は、その回のものだけが振り分けへ渡る。
	if p := r.codexPrompt(t, "critique", 1); !strings.Contains(p, `"second_by": "claude"`) {
		t.Errorf("triage did not receive second_by: %s", p)
	}
}

func TestCodexSpecDraftRejectsSourceChangedDuringCritique(t *testing.T) {
	r := runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", change: "base", claude: []map[string]any{draftReview()}},
		draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil), draftTriage(false, nil))
	if r.st.Status != runstate.StatusFailed || r.draft != "new draft" {
		t.Fatalf("status=%s reason=%s draft=%q steps=%v", r.st.Status, r.st.Reason, r.draft, steps(r.st))
	}
}

func TestCodexSpecDraftRejectsChangeBetweenSteps(t *testing.T) {
	for _, change := range []string{"betweenDraft", "betweenBase"} {
		t.Run(change, func(t *testing.T) {
			r := runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", change: change, claude: []map[string]any{draftReview()}},
				draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil), draftTriage(false, nil))
			want := "new draft"
			if change == "betweenDraft" {
				want = "external edit"
			}
			if r.st.Status != runstate.StatusFailed || r.draft != want {
				t.Fatalf("status=%s reason=%s draft=%q steps=%v", r.st.Status, r.st.Reason, r.draft, steps(r.st))
			}
			got := steps(r.st)
			if len(got) != 2 || got[1] != "consistency:step_error" {
				t.Fatalf("unexpected steps: %v", got)
			}
		})
	}
}

// Claude のステップ（2 人目）の間に下書きや元の文書が変わったら、次の Codex のステップ（振り分け）が止まる。Claude のステップ自身は止まらない（版を読まない）。
func TestCodexSpecDraftStopsTheNextCodexStepWhenTheClaudeStepChangesTheFiles(t *testing.T) {
	for name, c := range map[string]struct{ target, content, wantDraft string }{
		"draft": {"specs/C-1.md", "external edit", "external edit"},
		"base":  {"repo/source.md", "source updated", "new draft"},
	} {
		t.Run(name, func(t *testing.T) {
			// Claude の作業ディレクトリは下書きの置き場（specs）なので、相対の位置で書く。
			script := "printf '%s' '" + c.content + "' > ../" + c.target + "\n"
			r := runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", claude: []map[string]any{draftReview()}, claudeRun: map[int]string{1: script}},
				draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil), draftTriage(false, nil))
			if r.st.Status != runstate.StatusFailed || r.draft != c.wantDraft {
				t.Fatalf("status=%s reason=%s draft=%q steps=%v", r.st.Status, r.st.Reason, r.draft, steps(r.st))
			}
			if got, want := steps(r.st), []string{"write:ok", "consistency:ok", "implementability:ok", "critique:step_error"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("steps=%v want=%v", got, want)
			}
		})
	}
}

// 2 人目が使えないときの 4 つの結果（step_error・step_timeout・invalid_output・自分で failure を返した）では、同じ観点の代わりの批評（Codex の gpt-6.3-astra・medium）が見て、実行は drafted で終わる。
func TestCodexSpecDraftSecondCriticFallsBackToCodex(t *testing.T) {
	for name, c := range map[string]struct {
		opts    cdOpts
		outcome string
	}{
		"step_error":     {cdOpts{claudeRaw: map[int]string{1: "1\n"}}, "step_error"},
		"step_timeout":   {cdOpts{claudeHang: map[int]bool{1: true}, tweak: func(wf *workflow.Workflow) { wf.Step("implementability").Timeout = 400 * time.Millisecond }}, "step_timeout"},
		"invalid_output": {cdOpts{claude: []map[string]any{{"unexpected": true}}}, "invalid_output"},
		"failure":        {cdOpts{claude: []map[string]any{{"outcome": "failure", "summary": "cannot read", "findings": []any{}}}}, "failure"},
	} {
		t.Run(name, func(t *testing.T) {
			o := c.opts
			o.budget, o.draftName = 4, "C-1.md"
			r := runCodexDraftOpts(t, o,
				draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil),
				draftReview(map[string]any{"section": "受入基準", "quote": "q", "problem": "FALLBACK-PROBLEM", "severity": "blocker", "suggested_fix": "x"}),
				draftTriage(false, nil))
			if r.st.Status != runstate.StatusSucceeded {
				t.Fatalf("status=%s reason=%s steps=%v", r.st.Status, r.st.Reason, steps(r.st))
			}
			if got, want := steps(r.st), []string{"write:ok", "consistency:ok", "implementability:" + c.outcome, "implementability-fallback:ok", "critique:ok"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("steps=%v want=%v", got, want)
			}
			s := r.st.Unit(MainUnit).Rounds[0].Steps[3]
			if s.Engine != "codex" || s.Model != "gpt-6.3-astra" || s.Effort != "medium" {
				t.Errorf("fallback: engine %q model %q effort %q", s.Engine, s.Model, s.Effort)
			}
			if p := r.codexPrompt(t, "critique", 1); !strings.Contains(p, "FALLBACK-PROBLEM") || !strings.Contains(p, `"second_by": "codex-fallback"`) {
				t.Errorf("triage did not receive the fallback findings: %s", p)
			}
		})
	}
}

// 代わりも使えなければ critique_failed。1 人目が失敗しても critique_failed。予算切れは代わりへ進まず失敗。
func TestCodexSpecDraftFailsWhenTheFallbackOrFirstCriticFails(t *testing.T) {
	failure := map[string]any{"outcome": "failure", "summary": "no", "findings": []any{}}
	r := runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", claudeRaw: map[int]string{1: "1\n"}}, draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil), failure)
	if got, want := steps(r.st), []string{"write:ok", "consistency:ok", "implementability:step_error", "implementability-fallback:failure"}; !reflect.DeepEqual(got, want) || r.st.Reason != "critique_failed" {
		t.Errorf("steps=%v reason=%s", got, r.st.Reason)
	}
	// 代わりが型に合わない出力（invalid_output）を返したときも critique_failed（理由が step_error にならない）。
	r = runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", claudeRaw: map[int]string{1: "1\n"}}, draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil), map[string]any{"unexpected": true})
	if r.st.Status != runstate.StatusFailed || r.st.Reason != "critique_failed" {
		t.Errorf("fallback invalid_output: steps=%v status=%s reason=%s", steps(r.st), r.st.Status, r.st.Reason)
	}
	first := cdFirst("full", nil, nil, nil)
	first["outcome"] = "failure"
	r = runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md"}, draftEdit("old draft", "new draft"), first)
	if got, want := steps(r.st), []string{"write:ok", "consistency:failure"}; !reflect.DeepEqual(got, want) || r.st.Status != runstate.StatusFailed || r.st.Reason != "critique_failed" {
		t.Errorf("first critic: steps=%v status=%s reason=%s", got, r.st.Status, r.st.Reason)
	}
	// 予算切れは代わりへ進まず失敗にする（既定のまま）。
	r = runCodexDraftOpts(t, cdOpts{budget: 0.012, draftName: "C-1.md", claude: []map[string]any{draftReview()}}, draftEdit("old draft", "new draft"), cdFirst("full", nil, nil, nil))
	for _, s := range steps(r.st) {
		if strings.HasPrefix(s, "implementability-fallback") {
			t.Errorf("fell back on a budget stop: %v", steps(r.st))
		}
	}
}

// 直しは 2 回で止まり、使い切った後の最後の振り分け（final-questions）の出力から spec_questions と spec_unasked が出る。
func TestCodexSpecDraftCorrectionsAreBounded(t *testing.T) {
	unasked := []any{cdUnasked("implementation", "FINAL-UNASKED")}
	one, two := cdChange("a", "1"), cdChange("b", "2")
	codex := []any{
		draftEdit("old draft", "first"),
		cdFirst("full", nil, nil, nil), draftTriage(true, nil), cdFix("first", "fix-1", nil, nil, one),
		cdFirst("changes", []any{one}, nil, nil), draftTriage(true, nil), cdFix("fix-1", "fix-2", nil, nil, two),
		cdFirst("changes", []any{two}, nil, nil), draftTriage(true, unasked, draftQuestion),
		draftTriage(false, unasked, draftQuestion),
	}
	claude := []map[string]any{draftReview(draftBlocker), draftReview(draftBlocker), draftReview(draftBlocker)}
	r := runCodexDraftOpts(t, cdOpts{draftName: "C-1.md", claude: claude}, codex...)
	st := r.st
	if st.Status != runstate.StatusSucceeded || r.draft != "fix-2" {
		t.Fatalf("status=%s reason=%s draft=%q steps=%v", st.Status, st.Reason, r.draft, steps(st))
	}
	want := []string{"write:ok",
		"consistency:ok", "implementability:ok", "critique:fix", "fix:ok",
		"consistency:ok", "implementability:ok", "critique:fix", "fix:ok",
		"consistency:ok", "implementability:ok", "critique:fix", "final-questions:ok"}
	if got := steps(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps=%v\nwant =%v", got, want)
	}
	facts := st.Unit(MainUnit).Facts
	if !strings.Contains(facts["spec_questions"], "どちらを採りますか") || !strings.Contains(facts["spec_unasked"], "FINAL-UNASKED") {
		t.Errorf("facts = %v", facts)
	}
	if final := r.codexPrompt(t, "final-questions", 1); !strings.Contains(final, "pending_fixes") || !strings.Contains(final, "FINAL-UNASKED") {
		t.Errorf("the final triage must receive the pending points: %s", final)
	}
}

// 直した所の一覧は、直しの後の 1 人目へ、1 人目が写した値は 2 人目（Claude）へ届く。前の回の打ち切った点と問いも直しを通って届く。
// 2 回目の批評で 2 人目が使えなくなっても、前の回の 2 人目の指摘は振り分けへ渡らない。
func TestCodexSpecDraftChangesReachBothCriticsAfterAFixAndStaleFindingsAreNotReused(t *testing.T) {
	changed := []any{cdChange("受入基準", "FIXED-POINT")}
	kept := []any{cdUnasked("writing", "KEPT-UNASKED")}
	q := []any{draftQuestion}
	codex := []any{
		draftEdit("old draft", "first"),
		cdFirst("full", nil, nil, nil),
		draftTriage(true, kept, draftQuestion),
		cdFix("first", "second", kept, q, changed...),
		cdFirst("changes", changed, kept, q),
		draftReview(map[string]any{"section": "受入基準", "quote": "q", "problem": "ROUND2-FALLBACK", "severity": "blocker", "suggested_fix": "x"}),
		draftTriage(false, kept, draftQuestion),
	}
	claude := []map[string]any{
		draftReview(map[string]any{"section": "受入基準", "quote": "q", "problem": "STALE-CLAUDE-FINDING", "severity": "blocker", "suggested_fix": "x"}),
		{"outcome": "failure", "summary": "no", "findings": []any{}},
	}
	r := runCodexDraftOpts(t, cdOpts{budget: 8, draftName: "C-1.md", claude: claude}, codex...)
	if r.st.Status != runstate.StatusSucceeded {
		t.Fatalf("status=%s reason=%s steps=%v", r.st.Status, r.st.Reason, steps(r.st))
	}
	want := []string{"write:ok", "consistency:ok", "implementability:ok", "critique:fix", "fix:ok", "consistency:ok", "implementability:failure", "implementability-fallback:ok", "critique:ok"}
	if got := steps(r.st); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps=%v\nwant =%v", got, want)
	}
	if p := r.codexPrompt(t, "critique", 1); !strings.Contains(p, "STALE-CLAUDE-FINDING") {
		t.Errorf("the first triage must receive the Claude findings: %s", p)
	}
	second := r.codexPrompt(t, "critique", 2)
	if strings.Contains(second, "STALE-CLAUDE-FINDING") || !strings.Contains(second, "ROUND2-FALLBACK") {
		t.Errorf("the second triage must receive only the fallback findings: %s", second)
	}
	// 直しの後の 1 人目は、直した所と前の回の打ち切った点・問いを受け取る。
	after := r.codexPrompt(t, "consistency", 2)
	for _, w := range []string{"FIXED-POINT", "KEPT-UNASKED", "どちらを採りますか", `"after_fix": "true"`, `"started_from": "existing"`} {
		if !strings.Contains(after, w) {
			t.Errorf("the critique after the fix lacks %q: %s", w, after)
		}
	}
	// 2 人目（Claude）は、1 人目が写した直した所と読む範囲を受け取る（直しの後の 2 回目の起動）。
	if second2 := r.claudePrompt(t, 2); !strings.Contains(second2, "FIXED-POINT") || !strings.Contains(second2, `"scope": "changes"`) {
		t.Errorf("the second critic after the fix must receive the changes and the scope: %s", second2)
	}
	if got := r.st.Unit(MainUnit).Facts["spec_unasked"]; !strings.Contains(got, "KEPT-UNASKED") {
		t.Errorf("spec_unasked = %s", got)
	}
}

// 下書きを書くステップが既存の下書きを直したときの一覧と、答えを受けた書き直しの印（started_from）は、1 人目へ届き、1 人目が写した値は 2 人目へ届く。
func TestCodexSpecDraftWriteChangesReachBothCritics(t *testing.T) {
	changed := []any{cdChange("背景", "WRITE-CHANGED")}
	w := draftEdit("old draft", "new draft")
	w["changes"] = changed
	r := runCodexDraftOpts(t, cdOpts{budget: 4, draftName: "C-1.md", claude: []map[string]any{draftReview()}},
		w, cdFirst("changes", changed, nil, nil), draftTriage(false, nil))
	if r.st.Status != runstate.StatusSucceeded {
		t.Fatalf("status=%s reason=%s steps=%v", r.st.Status, r.st.Reason, steps(r.st))
	}
	first := r.codexPrompt(t, "consistency", 1)
	if !strings.Contains(first, "WRITE-CHANGED") || !strings.Contains(first, `"started_from": "existing"`) || !strings.Contains(first, `"after_fix": "false"`) {
		t.Errorf("first critic: %s", first)
	}
	if second := r.claudePrompt(t, 1); !strings.Contains(second, "WRITE-CHANGED") || !strings.Contains(second, `"changes"`) {
		t.Errorf("second critic: %s", second)
	}
}

func TestCodexSpecDraftFailuresPreserveExistingDraft(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		budget     float64
		answer     any
		reason     string
	}{
		{"failed response", "C-1.md", 0, cdWriteFields(map[string]any{"outcome": "failure", "summary": "cannot read", "draft_markdown": "", "edits": []any{}}), "write_failed"},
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
