package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `flywheel settings set` を、実物の git のワークスペースで確かめる。

const settingsSetAgent = "{\n  \"position_file\": \"p.md\",\n  \"cycle_budget_usd\": 100,\n  \"auto_cycle\": true\n}\n"

// settingsWorkspace は agent.json をコミット済みの Git のワークスペースを返す。
func settingsWorkspace(t *testing.T) string {
	t.Helper()
	ws := backupWorkspace(t)
	writeSettingsFile(t, ws, ".flywheel/agent.json", settingsSetAgent)
	backupGit(t, ws, "add", "-f", ".flywheel/agent.json")
	backupGit(t, ws, "commit", "-q", "--allow-empty", "-m", "agent")
	return ws
}

func writeSettingsFile(t *testing.T, ws, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSettingsAgent(t *testing.T, ws string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ws, ".flywheel", "agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSettingsSet_CommitsOnlyTheDeclarationAndDoesNotPush(t *testing.T) {
	ws := settingsWorkspace(t)
	writeSettingsFile(t, ws, "staged.txt", "s")
	backupGit(t, ws, "add", "staged.txt")
	writeSettingsFile(t, ws, "untracked.txt", "u")
	bare := filepath.Join(t.TempDir(), "bare.git")
	backupGit(t, ws, "init", "-q", "--bare", bare)
	backupGit(t, ws, "remote", "add", "origin", bare)

	doc := runJSON(t, ws, "settings", "set", "--cycle-budget-usd", "250", "--auto-cycle", "off",
		"--relayed", "--session", "s", "--quote", "上限を 250 に")
	commit := doc["commit"].(map[string]any)
	if commit["outcome"] != "committed" || commit["commit"] == nil {
		t.Fatalf("commit = %v", commit)
	}
	if got := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); got != ".flywheel/agent.json" {
		t.Errorf("committed files = %q", got)
	}
	if got := backupGit(t, ws, "status", "--porcelain", "--", "staged.txt", "untracked.txt"); got != "A  staged.txt\n?? untracked.txt" {
		t.Errorf("status = %q", got)
	}
	if got := backupGit(t, bare, "for-each-ref"); got != "" {
		t.Errorf("pushed: %s", got)
	}
	want := "{\n  \"position_file\": \"p.md\",\n  \"cycle_budget_usd\": 250,\n  \"auto_cycle\": false\n}\n"
	if got := readSettingsAgent(t, ws); got != want {
		t.Errorf("agent.json = %q", got)
	}
	var found bool
	for _, e := range runJSON(t, ws, "log")["activities"].([]any) {
		m := e.(map[string]any)
		if m["entity"] == "settings" {
			found = true
			after := m["after"].(map[string]any)
			if m["action"] != "settings_edit" || m["channel"] != "cli" || m["verification"] != "relayed" || after["relay_quote"] != "上限を 250 に" {
				t.Errorf("log entry = %v", m)
			}
		}
	}
	if !found {
		t.Error("no settings log entry")
	}
}

// コミットに失敗しても（フックの拒否）書き換えは戻さず、結果に出る。
func TestSettingsSet_CommitFailureKeepsTheWrite(t *testing.T) {
	ws := settingsWorkspace(t)
	hook := filepath.Join(ws, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho refused >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := runJSON(t, ws, "settings", "set", "--max-run-budget-usd", "50", "--relayed", "--session", "s", "--quote", "q")
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "failed" || commit["detail"] == nil {
		t.Errorf("commit = %v", commit)
	}
	if got := readSettingsAgent(t, ws); !strings.Contains(got, `"max_run_budget_usd": 50`) {
		t.Errorf("agent.json = %q", got)
	}
}

func TestSettingsSet_OutsideGitWritesWithoutCommit(t *testing.T) {
	ws := setupWorkspaceWithPosition(t)
	doc := runJSON(t, ws, "settings", "set", "--auto-cycle", "off", "--relayed", "--session", "s", "--quote", "q")
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "not_git" {
		t.Errorf("commit = %v", commit)
	}
}

func TestSettingsSet_RejectsInvalidValuesWithoutWriting(t *testing.T) {
	ws := setupWorkspaceWithPosition(t)
	before := readSettingsAgent(t, ws)
	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"--cycle-budget-usd", "0"}, "validation_failed"},
		{[]string{"--max-run-budget-usd", "abc"}, "validation_failed"},
		{[]string{"--auto-cycle", "yes"}, "validation_failed"},
		{[]string{"--size-budget", "XL.impl=5"}, "validation_failed"},
		{[]string{"--size-budget", "S.plan=5"}, "validation_failed"},
		{[]string{"--size-budget", "S.impl=-1"}, "validation_failed"},
		{[]string{"--size-budget", "S.impl=abc"}, "validation_failed"},
		{[]string{"--size-budget", "S.impl"}, "validation_failed"},
		{[]string{"--size-budget", "S.impl=5", "--size-budget", "S.impl=6"}, "validation_failed"},
		{nil, "usage_error"},
	} {
		_, stdout, stderr := runCLIRaw(t, relayedArgs(ws, append([]string{"settings", "set"}, c.args...)...)...)
		if !strings.Contains(stdout+stderr, c.code) {
			t.Errorf("%v: want %s, got %s%s", c.args, c.code, stdout, stderr)
		}
	}
	if got := readSettingsAgent(t, ws); got != before {
		t.Errorf("agent.json changed: %q", got)
	}
}

func TestSettingsSet_SizeBudgetWritesAndLogs(t *testing.T) {
	ws := settingsWorkspace(t)
	doc := runJSON(t, ws, "settings", "set", "--size-budget", "S.impl=20", "--size-budget", "L.review=45",
		"--relayed", "--session", "s", "--quote", "S の実装の枠を 20 USD にして")
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "committed" {
		t.Fatalf("commit = %v", commit)
	}
	want := "{\n  \"position_file\": \"p.md\",\n  \"cycle_budget_usd\": 100,\n  \"auto_cycle\": true,\n  \"size_budgets_usd\": {\"S\": {\"impl\": 20}, \"L\": {\"review\": 45}}\n}\n"
	if got := readSettingsAgent(t, ws); got != want {
		t.Errorf("agent.json = %q", got)
	}
	changed := strings.Trim(strings.ReplaceAll(strings.Join(anyStrings(doc["changed"]), " "), "\n", ""), " ")
	if changed != "size_budgets_usd.S.impl size_budgets_usd.L.review" {
		t.Errorf("changed = %q", changed)
	}
	var found bool
	for _, e := range runJSON(t, ws, "log")["activities"].([]any) {
		m := e.(map[string]any)
		if m["entity"] == "settings" {
			found = true
			after := m["after"].(map[string]any)
			if after["size_budgets_usd.S.impl"] != 20.0 || after["size_budgets_usd.L.review"] != 45.0 {
				t.Errorf("log entry = %v", m)
			}
		}
	}
	if !found {
		t.Error("no settings log entry")
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// --autonomy（自走のモード）。本人確認は --relayed で通す（端末の本人確認の経路は他の欄と同じ口）。

func settingsActivities(t *testing.T, ws string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range runJSON(t, ws, "log")["activities"].([]any) {
		if m := e.(map[string]any); m["entity"] == "settings" {
			out = append(out, m)
		}
	}
	return out
}

func setAutonomy(t *testing.T, ws, mode string) map[string]any {
	t.Helper()
	return runJSON(t, ws, "settings", "set", "--autonomy", mode, "--relayed", "--session", "conv-1", "--quote", "控えめにして")
}

// AC-6935dcfe・AC-81e21691・AC-672afc24・AC-744f46c9・AC-3214a142: autonomy だけで通り、欄を足し、ほかのキーは変えず、supervisor が無ければ足さない。
func TestSettingsSet_AutonomyAddsTheFieldOnly(t *testing.T) {
	ws := settingsWorkspace(t)
	doc := setAutonomy(t, ws, "cautious")
	want := "{\n  \"position_file\": \"p.md\",\n  \"cycle_budget_usd\": 100,\n  \"auto_cycle\": true,\n  \"autonomy\": \"cautious\"\n}\n"
	if got := readSettingsAgent(t, ws); got != want {
		t.Errorf("agent.json = %q, want %q", got, want)
	}
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "committed" {
		t.Errorf("commit = %v", commit)
	}
}

// AC-b08207d2・AC-ad010bb4・AC-df178be9: 任せるを書け、supervisor が書いてあれば食い違わない値へ差し替える。
func TestSettingsSet_AutonomyAlignsSupervisor(t *testing.T) {
	ws := settingsWorkspace(t)
	writeSettingsFile(t, ws, ".flywheel/agent.json", "{\n  \"position_file\": \"p.md\",\n  \"supervisor\": true\n}\n")
	setAutonomy(t, ws, "cautious")
	if got := readSettingsAgent(t, ws); !strings.Contains(got, `"supervisor": false`) || !strings.Contains(got, `"autonomy": "cautious"`) {
		t.Errorf("agent.json = %q", got)
	}
	setAutonomy(t, ws, "delegated")
	if got := readSettingsAgent(t, ws); !strings.Contains(got, `"supervisor": true`) || !strings.Contains(got, `"autonomy": "delegated"`) {
		t.Errorf("agent.json = %q", got)
	}
}

// AC-dcaecdec・AC-f9a7d66a・AC-8a167575・AC-936c9c08・AC-30feed20: 作業ログに settings_edit の 1 件が残り、前の値は読み替えた標準、会話の識別と要旨が残り、flywheel log で読める。
func TestSettingsSet_AutonomyIsLogged(t *testing.T) {
	ws := settingsWorkspace(t)
	writeSettingsFile(t, ws, ".flywheel/agent.json", "{\n  \"position_file\": \"p.md\",\n  \"supervisor\": true\n}\n")
	setAutonomy(t, ws, "cautious")
	acts := settingsActivities(t, ws)
	if len(acts) != 1 || acts[0]["action"] != "settings_edit" {
		t.Fatalf("settings activities = %v", acts)
	}
	before, after := acts[0]["before"].(map[string]any), acts[0]["after"].(map[string]any)
	if before["autonomy"] != "standard" || after["autonomy"] != "cautious" || before["supervisor"] != true || after["supervisor"] != false {
		t.Errorf("before = %v after = %v", before, after)
	}
	if after["relay_session"] != "conv-1" || after["relay_quote"] != "控えめにして" {
		t.Errorf("after = %v, want the relayed session and quote", after)
	}
	if text := runText(t, ws, "log"); !strings.Contains(text, "settings_edit") || !strings.Contains(text, "cautious") || !strings.Contains(text, `"autonomy":"standard"`) {
		t.Errorf("flywheel log = %q, want the settings_edit with autonomy", text)
	}
}

// AC-d0216d4e: すでに明示した同じ値なら changed は空で、agent.json も作業ログも変わらない。
func TestSettingsSet_AutonomySameValueChangesNothing(t *testing.T) {
	ws := settingsWorkspace(t)
	setAutonomy(t, ws, "cautious")
	before, n := readSettingsAgent(t, ws), len(settingsActivities(t, ws))
	doc := setAutonomy(t, ws, "cautious")
	if changed, _ := doc["changed"].([]any); len(changed) != 0 {
		t.Errorf("changed = %v", changed)
	}
	if readSettingsAgent(t, ws) != before || len(settingsActivities(t, ws)) != n {
		t.Error("agent.json か作業ログが変わった")
	}
}

// AC-066d9829: 受け付けない値は validation_failed で、agent.json も作業ログも変えない。
func TestSettingsSet_AutonomyRejectsAnUnknownValue(t *testing.T) {
	ws := settingsWorkspace(t)
	before := readSettingsAgent(t, ws)
	_, stdout, stderr := runCLIRaw(t, relayedArgs(ws, "settings", "set", "--autonomy", "bold")...)
	if !strings.Contains(stdout+stderr, "validation_failed") {
		t.Errorf("output = %s%s, want validation_failed", stdout, stderr)
	}
	if readSettingsAgent(t, ws) != before || len(settingsActivities(t, ws)) != 0 {
		t.Error("agent.json か作業ログが変わった")
	}
}

// AC-d0c50aff: --help に --autonomy と受け付ける値が出る。
func TestSettingsSet_HelpListsAutonomy(t *testing.T) {
	_, stdout, _ := runCLIRaw(t, "settings", "set", "--help")
	for _, want := range []string{"--autonomy", "cautious", "standard", "delegated"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("--help lacks %q:\n%s", want, stdout)
		}
	}
}

// AC-6935dcfe（端末の本人確認）: 疑似端末を制御端末にして `settings set --autonomy` を起動し、確認の入力（対象 settings）を書くと、
// 要約にモードの変更が出て、agent.json の autonomy が書き換わり、作業ログの本人確認は tty_confirm になる。
func TestSettingsSet_AutonomyWithTerminalConfirmation(t *testing.T) {
	ws := settingsWorkspace(t)
	code, ptyOutput, stdout, stderr := runConfirmedChild(t, []string{"settings", "set", "--workspace", ws, "--json", "--autonomy", "cautious"}, "settings")
	if code != 0 {
		t.Fatalf("exit=%d, want 0 (stdout=%q stderr=%q pty=%q)", code, stdout, stderr, ptyOutput)
	}
	if !strings.Contains(ptyOutput, "自走のモード: 標準（standard） → 控えめ（cautious）") || !strings.Contains(ptyOutput, confirmPrompt("settings")) {
		t.Errorf("pty output = %q, want the summary of the mode change and the confirmation prompt", ptyOutput)
	}
	if got := readSettingsAgent(t, ws); !strings.Contains(got, `"autonomy": "cautious"`) {
		t.Errorf("agent.json = %q, want autonomy cautious", got)
	}
	acts := settingsActivities(t, ws)
	if len(acts) != 1 || acts[0]["verification"] != "tty_confirm" {
		t.Fatalf("log entries = %v, want one settings_edit confirmed on the terminal", acts)
	}
	if before, after := acts[0]["before"].(map[string]any), acts[0]["after"].(map[string]any); before["autonomy"] != "standard" || after["autonomy"] != "cautious" {
		t.Errorf("before = %v after = %v", before, after)
	}
}

// --max-parallel-runs（同時に動かす数）。

// AC-9784e8ad: 1 以上の整数でない値は、正しい --cycle-budget-usd と一緒でも validation_failed で、宣言も作業ログも変わらない。
// 1・4 は通る（境界）。
func TestSettingsSet_MaxParallelRunsRejectsNonPositiveIntegersWithoutWriting(t *testing.T) {
	ws := settingsWorkspace(t)
	before := readSettingsAgent(t, ws)
	for _, v := range []string{"0", "-1", "1.5", "abc"} {
		_, stdout, stderr := runCLIRaw(t, relayedArgs(ws, "settings", "set", "--cycle-budget-usd", "150", "--max-parallel-runs="+v)...)
		if !strings.Contains(stdout+stderr, "validation_failed") {
			t.Errorf("%s: want validation_failed, got %s%s", v, stdout, stderr)
		}
	}
	if readSettingsAgent(t, ws) != before || len(settingsActivities(t, ws)) != 0 {
		t.Error("agent.json か作業ログが変わった")
	}
	for _, v := range []string{"1", "4"} {
		doc := runJSON(t, ws, "settings", "set", "--max-parallel-runs", v, "--relayed", "--session", "s", "--quote", "q")
		if ch := doc["changed"].([]any); len(ch) != 1 || ch[0] != "max_parallel_runs" {
			t.Errorf("%s: changed = %v", v, ch)
		}
	}
}

// AC-9d830996・AC-899d8021・AC-a3d5e145・AC-c09f3503・AC-d249018a・AC-8f46d3fc:
// 欄の無い宣言へ 2 を指定すると足して作業ログに 2 → 2 を残し、続けて同じ値を指定しても何も変わらない。
// 4 へ変えると、ほかのバイトは変えず、作業ログに会話の識別と発言の要旨が残る。
func TestSettingsSet_MaxParallelRunsWritesRecordsAndSameValueIsNoOp(t *testing.T) {
	ws := settingsWorkspace(t)
	args := []string{"settings", "set", "--max-parallel-runs", "2", "--relayed", "--session", "conv-9", "--quote", "2 のままで明示して"}
	if ch := runJSON(t, ws, args...)["changed"].([]any); len(ch) != 1 || ch[0] != "max_parallel_runs" {
		t.Fatalf("changed = %v", ch)
	}
	want := "{\n  \"position_file\": \"p.md\",\n  \"cycle_budget_usd\": 100,\n  \"auto_cycle\": true,\n  \"max_parallel_runs\": 2\n}\n"
	if got := readSettingsAgent(t, ws); got != want {
		t.Errorf("agent.json = %q", got)
	}
	acts := settingsActivities(t, ws)
	if len(acts) != 1 {
		t.Fatalf("log entries = %v", acts)
	}
	if b, a := acts[0]["before"].(map[string]any), acts[0]["after"].(map[string]any); b["max_parallel_runs"] != float64(2) || a["max_parallel_runs"] != float64(2) {
		t.Errorf("before = %v after = %v", b, a)
	}
	if ch := runJSON(t, ws, args...)["changed"].([]any); len(ch) != 0 || readSettingsAgent(t, ws) != want || len(settingsActivities(t, ws)) != 1 {
		t.Errorf("同じ値の指定で何かが変わった: %v", ch)
	}
	runJSON(t, ws, "settings", "set", "--max-parallel-runs", "4", "--relayed", "--session", "conv-9", "--quote", "4 に下げる")
	if got := readSettingsAgent(t, ws); got != strings.Replace(want, "\"max_parallel_runs\": 2", "\"max_parallel_runs\": 4", 1) {
		t.Errorf("agent.json = %q", got)
	}
	acts = settingsActivities(t, ws)
	if len(acts) != 2 {
		t.Fatalf("log entries = %v", acts)
	}
	last := acts[len(acts)-1]
	after := last["after"].(map[string]any)
	if after["max_parallel_runs"] != float64(4) || after["relay_session"] != "conv-9" || after["relay_quote"] != "4 に下げる" {
		t.Errorf("after = %v", after)
	}
}

// AC-cdec3c75（要約に前後の値）: 端末の本人確認の要約に「同時に動かす数: 8 → 4」が出て、宣言が 4 になる。
func TestSettingsSet_MaxParallelRunsSummaryShowsBeforeAndAfter(t *testing.T) {
	ws := settingsWorkspace(t)
	runJSON(t, ws, "settings", "set", "--max-parallel-runs", "8", "--relayed", "--session", "s", "--quote", "q")
	code, ptyOutput, stdout, stderr := runConfirmedChild(t, []string{"settings", "set", "--workspace", ws, "--json", "--max-parallel-runs", "4"}, "settings")
	if code != 0 {
		t.Fatalf("exit=%d (stdout=%q stderr=%q pty=%q)", code, stdout, stderr, ptyOutput)
	}
	if !strings.Contains(ptyOutput, "同時に動かす数: 8 → 4") {
		t.Errorf("pty output = %q", ptyOutput)
	}
	if got := readSettingsAgent(t, ws); !strings.Contains(got, `"max_parallel_runs": 4`) {
		t.Errorf("agent.json = %q", got)
	}
}

// AC-e5c06fea: ヘルプの settings set の行に --max-parallel-runs が出る。
func TestSettingsSet_HelpListsMaxParallelRuns(t *testing.T) {
	_, stdout, _ := runCLIRaw(t, "settings", "set", "--help")
	if !strings.Contains(stdout, "--max-parallel-runs") {
		t.Errorf("--help lacks --max-parallel-runs:\n%s", stdout)
	}
}
