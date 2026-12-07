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
