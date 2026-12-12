package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// `flywheel connectors add-flow-operation` を、一時のワークスペース（実物の git・偽のプラグイン・実ストア）で確かめる。
// 実物のワークスペースの宣言は触らない。core の分岐は internal/core/connectors_edit_test.go が持つ。

const connectorsFixtureSrc = `{
  "version": 1,
  "connectors": [
    {
      "id": "flywheel-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [
        {
          "id": "impl",
          "flow": "ticket-light",
          "interactive": false,
          "child_may_decide": true,
          "artifacts": "pr"
        }
      ]
    },
    {
      "id": "direct",
      "form": "brief",
      "permission_mode": "auto",
      "operations": [
        {"id": "brief", "interactive": false}
      ]
    }
  ],
  "repos": []
}
`

// connectorsAddedSrc は connectorsFixtureSrc の flywheel-flow の末尾に操作 id・flow を足した中身。
func connectorsAddedSrc(id, flow string) string {
	return strings.Replace(connectorsFixtureSrc, `          "artifacts": "pr"
        }
      ]`, `          "artifacts": "pr"
        },
        {
          "id": "`+id+`",
          "flow": "`+flow+`"
        }
      ]`, 1)
}

// connectorsFlowSetup は ws に、connectorsFixtureSrc の宣言・検査を通る複製のフロー added-flow と second-flow・検査に落ちる
// フロー broken-flow を置き、偽のプラグインを探索の先頭へ足す。宣言は書いただけで、コミットはしない。
func connectorsFlowSetup(t *testing.T, ws string) {
	t.Helper()
	writeSettingsFile(t, ws, ".flywheel/connectors.json", connectorsFixtureSrc)
	bin := fakeFlowPlugin(t, "5.3.0")
	addToolDir(t, bin)
	env := flowChildEnv(bin)
	for _, name := range []string{"added-flow", "second-flow"} {
		if out, errOut, code := runFlowChild(t, env, ws, "copy", "reflect", "--name", name, "--workspace", ws); code != 0 {
			t.Fatalf("flow copy %s: exit %d\n%s\n%s", name, code, out, errOut)
		}
	}
	writeSettingsFile(t, ws, ".flywheel/flows/broken-flow.yaml", "id: [\n")
}

// connectorsAddSetup は全コマンドの試験の準備: ワークスペース ws を整えて、足すコマンドの引数を返す。
func connectorsAddSetup(t *testing.T, ws string) []string {
	t.Helper()
	writePositionFileForTest(t, ws, "このエージェントの担当範囲")
	writeAgentJSONForTest(t, ws, `{"position_file": "position.md"}`)
	connectorsFlowSetup(t, ws)
	return []string{"connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow"}
}

// connectorsWorkspace は宣言をコミット済みの Git のワークスペースを返す。
func connectorsWorkspace(t *testing.T) string {
	t.Helper()
	ws := backupWorkspace(t)
	connectorsFlowSetup(t, ws)
	backupGit(t, ws, "add", "-f", ".flywheel/connectors.json")
	backupGit(t, ws, "commit", "-q", "-m", "connectors")
	return ws
}

func readConnectorsFile(t *testing.T, ws string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ws, ".flywheel", "connectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func connectorsLogEntries(t *testing.T, ws string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, m := range allActivities(t, ws) {
		if m["entity"] == "connectors" {
			out = append(out, m)
		}
	}
	return out
}

// AC-0c625d46・AC-927f1cfe・AC-2d18b731・AC-f33e198c・AC-b2c41d5b・AC-9bd76851・AC-c782e5ee:
// 操作が末尾に足り（ID は省くとフローの名前）、ほかの値は変わらない。コミットされるのは宣言だけで、push しない。
// 作業ログに委譲先・操作・フローの名前と、--relayed の session・quote が残る。
func TestConnectorsAddFlowOperation_AppendsCommitsOnlyTheDeclarationAndLogsIt(t *testing.T) {
	ws := connectorsWorkspace(t)
	writeSettingsFile(t, ws, "staged.txt", "s")
	backupGit(t, ws, "add", "staged.txt")
	writeSettingsFile(t, ws, "untracked.txt", "u")
	bare := filepath.Join(t.TempDir(), "bare.git")
	backupGit(t, ws, "init", "-q", "--bare", bare)
	backupGit(t, ws, "remote", "add", "origin", bare)

	doc := runJSON(t, ws, "connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow",
		"--relayed", "--session", "会話-7", "--quote", "added-flow を計画で選べるようにして")
	if doc["connector"] != "flywheel-flow" || doc["operation"] != "added-flow" || doc["flow"] != "added-flow" || doc["version"] == "" {
		t.Errorf("doc = %v", doc)
	}
	commit := doc["commit"].(map[string]any)
	if commit["outcome"] != "committed" || commit["commit"] == nil {
		t.Fatalf("commit = %v", commit)
	}

	if got, want := readConnectorsFile(t, ws), connectorsAddedSrc("added-flow", "added-flow"); got != want {
		t.Errorf("connectors.json =\n%s\nwant\n%s", got, want)
	}
	decl, err := core.LoadConnectorsDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range decl.Connectors {
		for _, op := range c.Operations {
			ids = append(ids, c.ID+"/"+op.ID+"="+op.Flow)
		}
	}
	if strings.Join(ids, " ") != "flywheel-flow/impl=ticket-light flywheel-flow/added-flow=added-flow direct/brief=" {
		t.Errorf("operations = %v", ids)
	}

	if got := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); got != ".flywheel/connectors.json" {
		t.Errorf("committed files = %q", got)
	}
	if got := backupGit(t, ws, "status", "--porcelain", "--", "staged.txt", "untracked.txt"); got != "A  staged.txt\n?? untracked.txt" {
		t.Errorf("status = %q", got)
	}
	if got := backupGit(t, bare, "for-each-ref"); got != "" {
		t.Errorf("pushed: %s", got)
	}

	entries := connectorsLogEntries(t, ws)
	if len(entries) != 1 {
		t.Fatalf("log entries = %v", entries)
	}
	m := entries[0]
	after, _ := m["after"].(map[string]any)
	if m["action"] != "connector_operation_add" || m["entity_id"] != "connectors.json" || m["channel"] != "cli" || m["verification"] != "relayed" ||
		after["connector"] != "flywheel-flow" || after["operation"] != "added-flow" || after["flow"] != "added-flow" ||
		after["relay_session"] != "会話-7" || after["relay_quote"] != "added-flow を計画で選べるようにして" {
		t.Errorf("log entry = %v", m)
	}
}

// --operation を指定すると、その ID の操作が末尾（前に足したものの後ろ）に足る。
func TestConnectorsAddFlowOperation_ExplicitOperationIDIsAppendedAfterTheEarlierOnes(t *testing.T) {
	ws := connectorsWorkspace(t)
	runJSON(t, ws, "connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow", "--relayed", "--session", "s", "--quote", "q")
	doc := runJSON(t, ws, "connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "second-flow", "--operation", "second", "--relayed", "--session", "s", "--quote", "q")
	if doc["operation"] != "second" || doc["flow"] != "second-flow" {
		t.Errorf("doc = %v", doc)
	}
	decl, err := core.LoadConnectorsDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, op := range decl.Connectors[0].Operations {
		ids = append(ids, op.ID+"="+op.Flow)
	}
	if strings.Join(ids, " ") != "impl=ticket-light added-flow=added-flow second=second-flow" {
		t.Errorf("operations = %v", ids)
	}
}

// AC-ed5ebdd7・AC-44d69e71・AC-2e49836a・AC-025eb044・AC-7bff671b・AC-88e60b0b: 誤りの 6 通りは、誤りで終わり、
// 宣言も作業ログもコミットも変えない。
func TestConnectorsAddFlowOperation_ErrorsLeaveTheDeclarationLogAndGitUnchanged(t *testing.T) {
	ws := connectorsWorkspace(t)
	head := backupGit(t, ws, "rev-parse", "HEAD")
	for name, c := range map[string]struct {
		args []string
		code string
		msg  string
	}{
		"unknown connector":     {[]string{"--connector", "nope", "--flow", "added-flow"}, "not_found", "nope"},
		"connector is not flow": {[]string{"--connector", "direct", "--flow", "added-flow"}, "validation_failed", "form: flow"},
		"missing flow":          {[]string{"--connector", "flywheel-flow", "--flow", "no-such-flow"}, "validation_failed", "no-such-flow"},
		"flow fails the check":  {[]string{"--connector", "flywheel-flow", "--flow", "broken-flow"}, "validation_failed", "broken-flow.yaml"},
		"same operation ID":     {[]string{"--connector", "flywheel-flow", "--flow", "added-flow", "--operation", "impl"}, "validation_failed", "impl"},
		"same flow":             {[]string{"--connector", "flywheel-flow", "--flow", "ticket-light"}, "validation_failed", "ticket-light"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runCLIRaw(t, relayedArgs(ws, append([]string{"connectors", "add-flow-operation"}, c.args...)...)...)
			if code == 0 || stdout != "" || !strings.Contains(stderr, `"code":"`+c.code+`"`) || !strings.Contains(stderr, c.msg) {
				t.Errorf("exit %d stdout %q stderr %q, want %s mentioning %q", code, stdout, stderr, c.code, c.msg)
			}
			if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
				t.Errorf("connectors.json changed:\n%s", got)
			}
			if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved: %s", got)
			}
			if entries := connectorsLogEntries(t, ws); len(entries) != 0 {
				t.Errorf("log entries = %v", entries)
			}
		})
	}
}

// AC-f9cd4af9: ターミナルでの確かめも --relayed の記録も無いとき、宣言は変わらない。--relayed でも session・quote が欠ければ書かない。
func TestConnectorsAddFlowOperation_WritesNothingWithoutConfirmationOrARelayedRecord(t *testing.T) {
	ws := connectorsWorkspace(t)
	head := backupGit(t, ws, "rev-parse", "HEAD")
	base := []string{"connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow", "--workspace", ws, "--json"}
	for name, c := range map[string]struct {
		extra []string
		code  string
	}{
		"no confirmation":           {nil, "tty_required"},
		"relayed without a session": {[]string{"--relayed", "--quote", "q"}, "usage_error"},
		"relayed without a quote":   {[]string{"--relayed", "--session", "s"}, "usage_error"},
		"session without relayed":   {[]string{"--session", "s", "--quote", "q"}, "usage_error"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runCLIRaw(t, append(append([]string{}, base...), c.extra...)...)
			if code == 0 || stdout != "" || !strings.Contains(stderr, `"code":"`+c.code+`"`) {
				t.Errorf("exit %d stdout %q stderr %q, want %s", code, stdout, stderr, c.code)
			}
			if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
				t.Errorf("connectors.json changed:\n%s", got)
			}
			if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved: %s", got)
			}
			if entries := connectorsLogEntries(t, ws); len(entries) != 0 {
				t.Errorf("log entries = %v", entries)
			}
		})
	}
}

// 端末での確かめ: 書く前に変える中身の要約を端末へ示す。対象の語（connectors）を打ち込めば書き、違う語なら書かない。
func TestConnectorsAddFlowOperation_ShowsTheSummaryAndWritesOnlyAfterTheTerminalConfirmation(t *testing.T) {
	ws := connectorsWorkspace(t)
	args := []string{"connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow", "--operation", "mine", "--workspace", ws, "--json"}

	code, pty, _, stderr := runConfirmedChild(t, args, "wrong")
	if code == 0 || !strings.Contains(stderr, "confirmation_mismatch") {
		t.Errorf("wrong confirmation: exit %d stderr %q", code, stderr)
	}
	for _, want := range []string{"flywheel-flow", "mine", "added-flow"} {
		if !strings.Contains(pty, want) {
			t.Errorf("the summary lacks %q:\n%s", want, pty)
		}
	}
	if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
		t.Fatalf("connectors.json changed after a wrong confirmation:\n%s", got)
	}

	code, _, stdout, stderr := runConfirmedChild(t, args, "connectors")
	if code != 0 {
		t.Fatalf("confirmed: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	if got, want := readConnectorsFile(t, ws), connectorsAddedSrc("mine", "added-flow"); got != want {
		t.Errorf("connectors.json =\n%s\nwant\n%s", got, want)
	}
	if entries := connectorsLogEntries(t, ws); len(entries) != 1 || entries[0]["verification"] != "tty_confirm" {
		t.Errorf("log entries = %v", entries)
	}
}

// AC-ba0115ff: コミットできなかったとき（フックの拒否）、書いた宣言は残り、コミットできなかったことを出す。
func TestConnectorsAddFlowOperation_CommitFailureKeepsTheWriteAndReportsIt(t *testing.T) {
	ws := connectorsWorkspace(t)
	hook := filepath.Join(ws, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho refused >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLIRaw(t, "connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow",
		"--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
	if code != 0 || !strings.Contains(stdout, "コミットできなかった") {
		t.Errorf("text: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	if got, want := readConnectorsFile(t, ws), connectorsAddedSrc("added-flow", "added-flow"); got != want {
		t.Errorf("connectors.json = %q", got)
	}

	doc := runJSON(t, ws, "connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "second-flow", "--relayed", "--session", "s", "--quote", "q")
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "failed" || commit["detail"] == nil {
		t.Errorf("commit = %v", commit)
	}
	if entries := connectorsLogEntries(t, ws); len(entries) != 2 {
		t.Errorf("log entries = %v", entries)
	}
}

// Git の作業ツリーでないワークスペースでも、宣言は書かれる（コミットはしない）。
func TestConnectorsAddFlowOperation_OutsideGitWritesWithoutCommit(t *testing.T) {
	ws := setupWorkspaceWithPosition(t)
	connectorsFlowSetup(t, ws)
	doc := runJSON(t, ws, "connectors", "add-flow-operation", "--connector", "flywheel-flow", "--flow", "added-flow", "--relayed", "--session", "s", "--quote", "q")
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "not_git" {
		t.Errorf("commit = %v", commit)
	}
	if got, want := readConnectorsFile(t, ws), connectorsAddedSrc("added-flow", "added-flow"); got != want {
		t.Errorf("connectors.json = %q", got)
	}
}

// 使い方: --connector と --flow が無ければ使い方の誤りで、宣言は変わらない。help に載る。
func TestConnectorsAddFlowOperation_UsageAndHelp(t *testing.T) {
	ws := connectorsWorkspace(t)
	for _, args := range [][]string{
		{"connectors", "add-flow-operation", "--flow", "added-flow"},
		{"connectors", "add-flow-operation", "--connector", "flywheel-flow"},
	} {
		code, stdout, stderr := runCLIRaw(t, relayedArgs(ws, args...)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "usage_error") {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, stdout, stderr)
		}
	}
	if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
		t.Errorf("connectors.json changed:\n%s", got)
	}

	code, stdout, stderr := runCLIRaw(t, "help")
	if code != 0 || !strings.Contains(stdout, "connectors add-flow-operation --connector") {
		t.Errorf("help: exit %d stderr %q\n%s", code, stderr, stdout)
	}
}
