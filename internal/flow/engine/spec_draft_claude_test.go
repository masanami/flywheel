package engine

// 下書きづくり spec-draft（主が Claude）の、組み込みの定義そのものを偽の claude・偽の codex で動かす試験。
// 偽が決まった応答を返すだけで、遷移・$edge の受け渡し・読み取り専用の起動・使えないときの代わり・直しの上限は、本番の経路を通る。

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

const (
	codexFail    = "FAIL"  // 起動できない（step_error）
	codexTimeout = "SLEEP" // 返事をしない（step_timeout）
)

func sdChange(section, point string) map[string]any {
	return map[string]any{"section": section, "point": point}
}

func sdUnasked(kind, point string) map[string]any {
	return map[string]any{"kind": kind, "section": "受入基準", "point": point, "note": ""}
}

func sdWrite(started string, changes ...any) map[string]any {
	return map[string]any{"outcome": "ok", "summary": "write", "started_from": started, "changes": append([]any{}, changes...), "unasked": []any{}, "questions": []any{}}
}

// sdFirst は 1 人目の批評の出力。changes・prior_unasked は受け取った値を写す（本物は指示文で写させる）。
func sdFirst(scope string, changes, prior []any, findings ...any) map[string]any {
	return sdFirstQ(scope, changes, prior, nil, findings...)
}

func sdFirstQ(scope string, changes, prior, priorQ []any, findings ...any) map[string]any {
	return map[string]any{"prior_questions": append([]any{}, priorQ...), "outcome": "ok", "summary": "first", "findings": append([]any{}, findings...), "scope": scope,
		"changes": append([]any{}, changes...), "prior_unasked": append([]any{}, prior...)}
}

func sdFinding(problem string) map[string]any {
	return map[string]any{"section": "受入基準", "quote": "q", "problem": problem, "severity": "blocker", "suggested_fix": "分ける"}
}

func sdTriage(outcome, summary string, unasked []any, questions ...any) map[string]any {
	fixes := []string{}
	if outcome == "fix" {
		fixes = []string{"separate the criteria"}
	}
	return map[string]any{"outcome": outcome, "summary": summary, "questions": append([]any{}, questions...), "fixes": fixes, "unasked": append([]any{}, unasked...)}
}

func sdFix(prior []any, changes ...any) map[string]any {
	return sdFixQ(prior, nil, changes...)
}

func sdFixQ(prior, priorQ []any, changes ...any) map[string]any {
	return map[string]any{"prior_questions": append([]any{}, priorQ...), "outcome": "ok", "summary": "fix", "changes": append([]any{}, changes...), "unasked": append([]any{}, prior...)}
}

type sdRun struct {
	st      *runstate.State
	e       *Engine
	claude  string // 偽の claude の作業ディレクトリ（calls/<n>.stdin に指示が残る）
	codex   string // 偽の codex の作業ディレクトリ
	runDir  string
	timeout bool
}

func (r *sdRun) claudePrompt(t *testing.T, n int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.claude, "calls", fmt.Sprintf("%d.stdin", n)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (r *sdRun) codexPrompt(t *testing.T, step string, attempt int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.runDir, runstate.LogsDir, fmt.Sprintf("%s.%d.prompt.md", step, attempt)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// runSpecDraft は spec-draft を、claude の応答の列と codex の応答の列で最後まで動かす。
// claude の応答は Claude のステップが起動した順、codex の応答は Codex のステップが起動した順。
func runSpecDraft(t *testing.T, budget float64, claude []map[string]any, codex []any) *sdRun {
	t.Helper()
	dir := t.TempDir()
	work, repo := filepath.Join(dir, "specs"), filepath.Join(dir, "repo")
	for _, p := range []string{work, repo, filepath.Join(dir, "claude", "responses"), filepath.Join(dir, "codex")} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	layout, err := assets.Ensure(assets.FS, filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(layout.WorkflowDir, "scripts")
	wf, err := workflow.LoadAndValidate(filepath.Join(layout.WorkflowDir, "spec-draft.yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	r := &sdRun{claude: filepath.Join(dir, "claude"), codex: filepath.Join(dir, "codex")}
	for _, a := range codex {
		if a == codexTimeout {
			wf.Step("critique-codex").Timeout = 400 * time.Millisecond
			r.timeout = true
		}
	}
	for i, a := range claude {
		out, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "session_id": "@SID@", "total_cost_usd": 0.01, "structured_output": a, "result": "{}"})
		if err := os.WriteFile(filepath.Join(r.claude, "responses", fmt.Sprint(i+1)), []byte("0\n"+string(out)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var responses strings.Builder
	for i, a := range codex {
		if s, ok := a.(string); ok {
			fmt.Fprintln(&responses, s)
			continue
		}
		content, _ := json.Marshal(a)
		msg, _ := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{
			"threadId": fmt.Sprintf("thread-%d", i+1), "turnId": "turn-1",
			"item": map[string]any{"type": "agentMessage", "text": string(content), "phase": "final_answer"},
		}})
		fmt.Fprintln(&responses, string(msg))
	}
	if err := os.WriteFile(filepath.Join(r.codex, "responses"), []byte(responses.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE_DIR", r.claude)
	t.Setenv("FAKE_SPEC_DIR", r.codex)
	script := `#!/bin/sh
set -eu
` + fakeCodexHandshake + `
n=0
if test -f "$FAKE_SPEC_DIR/count"; then read -r n < "$FAKE_SPEC_DIR/count"; fi
n=$((n+1))
printf '%s\n' "$n" > "$FAKE_SPEC_DIR/count"
line=$(sed -n "${n}p" "$FAKE_SPEC_DIR/responses")
if test "$line" = ` + codexFail + `; then exit 7; fi
read -r config
printf '{"id":%s,"result":{"config":{"mcp_servers":{"external":{}}}}}\n' $((2+fence))
read -r thread
case "$thread" in *'"method":"thread/start"'*'"approvalPolicy":"never"'*'"apps":false'*'"multi_agent":false'*'"external":{"enabled":false}'*'"web_search":"disabled"'*'"sandbox":"read-only"'*) ;; *) exit 9;; esac
printf '{"id":%s,"result":{"thread":{"id":"thread-%s"},"model":"gpt-6.3-astra","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}\n' $((3+fence)) "$n"
read -r turn
printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' $((4+fence))
if test "$line" = ` + codexTimeout + `; then sleep 30; exit 0; fi
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-%s","turnId":"turn-1","tokenUsage":{"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":1100}}}}\n' "$n"
printf '%s\n' "$line"
printf '{"method":"turn/completed","params":{"threadId":"thread-%s","turn":{"id":"turn-1","status":"completed"}}}\n' "$n"
read -r finish
`
	bin := filepath.Join(dir, "codex-bin")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	inputs := map[string]json.RawMessage{}
	for k, v := range map[string]string{"draft_file": "C-1.md", "repo_dir": repo, "brief_file": filepath.Join(dir, "brief.md"), "brief_dir": dir, "challenge_id": "C-1"} {
		inputs[k], _ = json.Marshal(v)
	}
	e, err := Start(StartParams{RunsDir: filepath.Join(dir, "runs"), WF: wf, Inputs: inputs, ScriptsDir: scripts,
		WorkflowDir: layout.WorkflowDir, Cwd: work, Origin: "test", BudgetUSD: budget,
		Models: workflow.ResolveModels(wf), Efforts: workflow.ResolveEfforts(wf)})
	if err != nil {
		t.Fatal(err)
	}
	e.Workspace, e.CodexBin, e.ClaudeBin, e.FailOnBudget = dir, bin, filepath.Join("testdata", "scripts", "fake-claude.sh"), true
	e.ClaudeBin, _ = filepath.Abs(e.ClaudeBin)
	e.CodexFenceExe = "/fake/flywheel"
	e.KillGrace, e.PollInterval = time.Second, 20*time.Millisecond
	st, err := e.Loop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r.st, r.e, r.runDir = st, e, e.Run.Dir
	return r
}

func wantSteps(t *testing.T, r *sdRun, want ...string) {
	t.Helper()
	if got := steps(r.st); !reflect.DeepEqual(got, want) {
		t.Fatalf("status=%s reason=%s\nsteps=%v\nwant =%v", r.st.Status, r.st.Reason, got, want)
	}
}

// 2 人目が使えないときの 4 つの結果（step_error・step_timeout・invalid_output・自分で failure を返した）と、Codex が読み取り専用で起動されること。
func TestSpecDraftSecondCriticFallsBackToClaudeAndStaysReadOnly(t *testing.T) {
	for name, c := range map[string]struct {
		codex   any
		outcome string
	}{
		"step_error":     {codexFail, "step_error"},
		"step_timeout":   {codexTimeout, "step_timeout"},
		"invalid_output": {map[string]any{"unexpected": true}, "invalid_output"},
		"failure":        {map[string]any{"outcome": "failure", "summary": "cannot read", "findings": []any{}}, "failure"},
	} {
		t.Run(name, func(t *testing.T) {
			r := runSpecDraft(t, 4,
				[]map[string]any{sdWrite("new"), sdFirst("full", nil, nil), {"outcome": "ok", "summary": "fallback", "findings": []any{sdFinding("FALLBACK-PROBLEM")}}, sdTriage("ok", "done", nil)},
				[]any{c.codex})
			if r.st.Status != runstate.StatusSucceeded {
				t.Fatalf("status=%s reason=%s steps=%v", r.st.Status, r.st.Reason, steps(r.st))
			}
			wantSteps(t, r, "write:ok", "critique-claude:ok", "critique-codex:"+c.outcome, "critique-fallback:ok", "triage:ok")
			if !strings.Contains(r.claudePrompt(t, 4), "FALLBACK-PROBLEM") {
				t.Errorf("triage did not receive the fallback findings: %s", r.claudePrompt(t, 4))
			}
			if got := r.st.Unit(MainUnit).Facts["spec_step_summary"]; got != "done" {
				t.Errorf("spec_step_summary = %q, want the last triage summary", got)
			}
		})
	}
}

// 代わりも使えず 1 人目も失敗したときは critique_failed。予算切れは代わりへ進まず失敗。
func TestSpecDraftFailsWhenTheFallbackOrFirstCriticFails(t *testing.T) {
	failure := map[string]any{"outcome": "failure", "summary": "no", "findings": []any{}}
	r := runSpecDraft(t, 4, []map[string]any{sdWrite("new"), sdFirst("full", nil, nil), failure}, []any{codexFail})
	wantSteps(t, r, "write:ok", "critique-claude:ok", "critique-codex:step_error", "critique-fallback:failure")
	if r.st.Status != runstate.StatusFailed || r.st.Reason != "critique_failed" {
		t.Errorf("status=%s reason=%s, want failed critique_failed", r.st.Status, r.st.Reason)
	}
	r = runSpecDraft(t, 4, []map[string]any{sdWrite("new"), {"outcome": "failure", "summary": "no", "findings": []any{}, "scope": "full", "changes": []any{}, "prior_unasked": []any{}, "prior_questions": []any{}}}, nil)
	if r.st.Status != runstate.StatusFailed || r.st.Reason != "critique_failed" {
		t.Errorf("first critic failure: status=%s reason=%s", r.st.Status, r.st.Reason)
	}
}

// 2 回目の批評で Codex が使えなくなっても、前の回の Codex の指摘は振り分けへ渡らない。直した所の一覧は次の批評（1 人目・2 人目）へ届く。
func TestSpecDraftSecondRoundDoesNotReuseStaleCodexFindingsAndPassesChanges(t *testing.T) {
	changed := []any{sdChange("受入基準", "FIXED-POINT")}
	r := runSpecDraft(t, 6,
		[]map[string]any{
			sdWrite("new"),
			sdFirst("full", nil, nil),
			sdTriage("fix", "round1", []any{sdUnasked("writing", "KEPT-UNASKED")}),
			sdFix([]any{sdUnasked("writing", "KEPT-UNASKED")}, changed...),
			sdFirst("changes", changed, []any{sdUnasked("writing", "KEPT-UNASKED")}),
			{"outcome": "ok", "summary": "fallback", "findings": []any{sdFinding("ROUND2-FALLBACK")}},
			sdTriage("ok", "round2", []any{sdUnasked("writing", "KEPT-UNASKED")}),
		},
		[]any{
			map[string]any{"outcome": "ok", "summary": "codex", "findings": []any{sdFinding("STALE-CODEX-FINDING")}},
			codexFail,
		})
	wantSteps(t, r, "write:ok", "critique-claude:ok", "critique-codex:ok", "triage:fix", "fix:ok", "critique-claude:ok", "critique-codex:step_error", "critique-fallback:ok", "triage:ok")
	if r.st.Status != runstate.StatusSucceeded {
		t.Fatalf("status=%s reason=%s", r.st.Status, r.st.Reason)
	}
	// 1 回目の振り分け（Claude の 3 回目の起動）は Codex の指摘を受け取る。2 回目（7 回目の起動）は受け取らない。
	if !strings.Contains(r.claudePrompt(t, 3), "STALE-CODEX-FINDING") {
		t.Error("the first triage must receive the Codex findings")
	}
	second := r.claudePrompt(t, 7)
	if strings.Contains(second, "STALE-CODEX-FINDING") || !strings.Contains(second, "ROUND2-FALLBACK") {
		t.Errorf("the second triage must receive only the fallback findings: %s", second)
	}
	// 直した所の一覧は、直しの後の 1 人目の批評へ届く。前の回の打ち切った点も直しを通って届く。
	after := r.claudePrompt(t, 5)
	if !strings.Contains(after, "FIXED-POINT") || !strings.Contains(after, "KEPT-UNASKED") || !strings.Contains(after, `"after_fix"`) {
		t.Errorf("the critique after the fix must receive the changes: %s", after)
	}
	if got := r.st.Unit(MainUnit).Facts["spec_unasked"]; !strings.Contains(got, "KEPT-UNASKED") {
		t.Errorf("spec_unasked = %s", got)
	}
}

// 下書きを書くステップが既存の下書きを直したときの一覧は、1 人目の批評へ、1 人目が写した値は 2 人目へ届く。
func TestSpecDraftWriteChangesReachBothCritics(t *testing.T) {
	changed := []any{sdChange("背景", "WRITE-CHANGED")}
	r := runSpecDraft(t, 4,
		[]map[string]any{sdWrite("existing", changed...), sdFirst("changes", changed, nil), sdTriage("ok", "done", nil)},
		[]any{map[string]any{"outcome": "ok", "summary": "codex", "findings": []any{}}})
	wantSteps(t, r, "write:ok", "critique-claude:ok", "critique-codex:ok", "triage:ok")
	first := r.claudePrompt(t, 2)
	if !strings.Contains(first, "WRITE-CHANGED") || !strings.Contains(first, `"existing"`) {
		t.Errorf("first critic: %s", first)
	}
	if second := r.codexPrompt(t, "critique-codex", 1); !strings.Contains(second, "WRITE-CHANGED") || !strings.Contains(second, `"changes"`) {
		t.Errorf("second critic: %s", second)
	}
}

// 直しは 2 回で止まり、使い切った後の最後の振り分けの出力から spec_questions と spec_unasked が出る。
func TestSpecDraftStopsAfterTwoFixesAndFinalTriageReportsQuestionsAndUnasked(t *testing.T) {
	codexOK := map[string]any{"outcome": "ok", "summary": "codex", "findings": []any{sdFinding("x")}}
	question := map[string]any{"question": "どちらを採りますか", "reason": "理由", "recommended": 1,
		"title": draftQuestion["title"], "owner_text": draftQuestion["owner_text"],
		"options": []any{map[string]string{"label": "A"}, map[string]string{"label": "B"}}}
	unasked := []any{sdUnasked("implementation", "FINAL-UNASKED")}
	r := runSpecDraft(t, 8,
		[]map[string]any{
			sdWrite("new"),
			sdFirst("full", nil, nil), sdTriage("fix", "t1", nil), sdFix(nil, sdChange("a", "1")),
			sdFirst("changes", []any{sdChange("a", "1")}, nil), sdTriage("fix", "t2", nil), sdFix(nil, sdChange("b", "2")),
			sdFirst("changes", []any{sdChange("b", "2")}, nil), sdTriage("fix", "t3", unasked, question),
			sdTriage("ok", "final", unasked, question),
		},
		[]any{codexOK, codexOK, codexOK})
	wantSteps(t, r, "write:ok",
		"critique-claude:ok", "critique-codex:ok", "triage:fix", "fix:ok",
		"critique-claude:ok", "critique-codex:ok", "triage:fix", "fix:ok",
		"critique-claude:ok", "critique-codex:ok", "triage:fix", "triage-final:ok")
	if r.st.Status != runstate.StatusSucceeded {
		t.Fatalf("status=%s reason=%s", r.st.Status, r.st.Reason)
	}
	facts := r.st.Unit(MainUnit).Facts
	if !strings.Contains(facts["spec_questions"], "どちらを採りますか") || !strings.Contains(facts["spec_unasked"], "FINAL-UNASKED") {
		t.Errorf("facts = %v", facts)
	}
	final := r.claudePrompt(t, 10)
	if !strings.Contains(final, "pending_fixes") || !strings.Contains(final, "FINAL-UNASKED") {
		t.Errorf("the final triage must receive the pending points: %s", final)
	}
}

// 直しと同時に出た問いは、直しと次の批評を通って次の振り分けへ届く（消えない）。
func TestSpecDraftCarriesQuestionsAcrossAFix(t *testing.T) {
	q := []any{map[string]any{"question": "CARRIED-QUESTION", "reason": "r", "recommended": 1,
		"title": draftQuestion["title"], "owner_text": draftQuestion["owner_text"],
		"options": []any{map[string]string{"label": "A"}, map[string]string{"label": "B"}}}}
	ok := map[string]any{"outcome": "ok", "summary": "codex", "findings": []any{}}
	r := runSpecDraft(t, 6,
		[]map[string]any{
			sdWrite("new"),
			sdFirst("full", nil, nil), sdTriage("fix", "t1", nil, q...), sdFixQ(nil, q, sdChange("a", "1")),
			sdFirstQ("changes", []any{sdChange("a", "1")}, nil, q), sdTriage("ok", "t2", nil, q...),
		},
		[]any{ok, ok})
	wantSteps(t, r, "write:ok", "critique-claude:ok", "critique-codex:ok", "triage:fix", "fix:ok", "critique-claude:ok", "critique-codex:ok", "triage:ok")
	if !strings.Contains(r.claudePrompt(t, 4), "CARRIED-QUESTION") || !strings.Contains(r.claudePrompt(t, 5), "CARRIED-QUESTION") || !strings.Contains(r.claudePrompt(t, 6), "CARRIED-QUESTION") {
		t.Error("the pending question must reach fix, the next critique and the next triage")
	}
	// 題名と読む文も落ちずに、最後の出力まで届く。
	facts := r.st.Unit(MainUnit).Facts
	if !strings.Contains(facts["spec_questions"], `"owner_text"`) || !strings.Contains(r.claudePrompt(t, 6), "おすすめの理由") {
		t.Errorf("the title and owner_text must survive the fix: %s", facts["spec_questions"])
	}
}

// 1 人目の批評は、新しい下書きでは after_fix=false・started_from=new（全体を読む側）を受け取る。
func TestSpecDraftFirstCriticReceivesTheScopeInputs(t *testing.T) {
	ok := map[string]any{"outcome": "ok", "summary": "codex", "findings": []any{}}
	r := runSpecDraft(t, 4, []map[string]any{sdWrite("new"), sdFirst("full", nil, nil), sdTriage("ok", "d", nil)}, []any{ok})
	p := r.claudePrompt(t, 2)
	if !strings.Contains(p, `"after_fix": "false"`) || !strings.Contains(p, `"started_from": "new"`) {
		t.Errorf("first critic inputs: %s", p)
	}
}
