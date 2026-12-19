package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// `flywheel settings set --flow` を、一時のワークスペース（実物の git・偽のプラグイン・実ストア・実物の flow list と flow check）で確かめる。
// 実物のワークスペースの設定は触らない。core の分岐は internal/core/plan_flow_selection_set_test.go が持つ。
// 自作の実装用のフロー my-impl は標準の実装（impl）の複製で、検査を通る。宣言は connectorsFixtureSrc（flywheel-flow の操作 impl が ticket-light＝標準の実装を指す）。broken-flow は検査を通らない（connectorsFlowSetup が置く）。

// planFlowCustomFlow は ws に、標準の実装の複製 my-impl（実装用の自作のフロー。検査を通る）を置く。
func planFlowCustomFlow(t *testing.T, ws string) {
	t.Helper()
	bin := fakeFlowPlugin(t, "5.3.0")
	addToolDir(t, bin)
	if out, errOut, code := runFlowChild(t, flowChildEnv(bin), ws, "copy", "impl", "--name", "my-impl", "--workspace", ws); code != 0 {
		t.Fatalf("flow copy impl: exit %d\n%s\n%s", code, out, errOut)
	}
}

func planFlowWorkspace(t *testing.T) string {
	t.Helper()
	ws := connectorsWorkspace(t)
	planFlowCustomFlow(t, ws)
	return ws
}

func planFlowLogEntries(t *testing.T, ws string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range connectorsLogEntries(t, ws) {
		if e["action"] == "plan_flows_edit" {
			out = append(out, e)
		}
	}
	return out
}

func stringList(t *testing.T, v any) []string {
	t.Helper()
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// 選んだ全体が書かれ、作業ログに前後の選択・誰が・経路・会話の識別と発言の要旨が残り、コミットは connectors.json だけで push しない。
func TestSettingsSetFlow_RelayedWritesTheSelectionAndLogsIt(t *testing.T) {
	ws := planFlowWorkspace(t)
	writeSettingsFile(t, ws, "staged.txt", "s")
	backupGit(t, ws, "add", "staged.txt")
	bare := filepath.Join(t.TempDir(), "bare.git")
	backupGit(t, ws, "init", "-q", "--bare", bare)
	backupGit(t, ws, "remote", "add", "origin", bare)

	doc := runJSON(t, ws, "settings", "set", "--flow", "ticket-light", "--flow", "my-impl", "--relayed", "--session", "会話-9", "--quote", "標準と my-impl を選んで")
	if got := stringList(t, doc["before"]); len(got) != 1 || got[0] != "impl" {
		t.Errorf("before = %v", got)
	}
	if got := stringList(t, doc["after"]); strings.Join(got, ",") != "impl,my-impl" {
		t.Errorf("after = %v", got)
	}
	if got := stringList(t, doc["changed"]); len(got) != 1 || got[0] != "connectors.json" {
		t.Errorf("changed = %v", got)
	}
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "committed" || commit["commit"] == nil || doc["version"] == "" {
		t.Errorf("doc = %v", doc)
	}
	if got := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); got != ".flywheel/connectors.json" {
		t.Errorf("committed files = %q", got)
	}
	if got := backupGit(t, ws, "status", "--porcelain", "--", "staged.txt"); got != "A  staged.txt" {
		t.Errorf("status = %q", got)
	}
	if got := backupGit(t, bare, "for-each-ref"); got != "" {
		t.Errorf("pushed: %s", got)
	}
	// 足した操作の属性は、標準の実装を指す最初の操作と同じ。
	want := strings.Replace(connectorsFixtureSrc, `          "artifacts": "pr"
        }
      ]`, `          "artifacts": "pr"
        },
        {
          "id": "my-impl",
          "flow": "my-impl",
          "interactive": false,
          "child_may_decide": true,
          "artifacts": "pr"
        }
      ]`, 1)
	if got := readConnectorsFile(t, ws); got != want {
		t.Errorf("connectors.json =\n%s\nwant\n%s", got, want)
	}
	entries := planFlowLogEntries(t, ws)
	if len(entries) != 1 {
		t.Fatalf("log entries = %v", entries)
	}
	e := entries[0]
	after := e["after"].(map[string]any)
	before := e["before"].(map[string]any)
	if e["channel"] != "cli" || e["verification"] != "relayed" || e["actor"] == "" || after["relay_session"] != "会話-9" || after["relay_quote"] != "標準と my-impl を選んで" ||
		strings.Join(stringList(t, before["flows"]), ",") != "impl" || strings.Join(stringList(t, after["flows"]), ",") != "impl,my-impl" {
		t.Errorf("log entry = %v", e)
	}
}

// 1 つだけ選ぶと固定の知らせが出る。選び直すと元に戻り、選択が変わらなければ何も書かず作業ログも残さない。
func TestSettingsSetFlow_PinningAndNoChange(t *testing.T) {
	ws := planFlowWorkspace(t)
	doc := runJSON(t, ws, "settings", "set", "--flow", "my-impl", "--relayed", "--session", "s", "--quote", "q")
	notices := strings.Join(stringList(t, doc["notices"]), "\n")
	if !strings.Contains(notices, "これから計画する作業は、すべて『標準 のコピー』で進みます。") || !strings.Contains(notices, "次に作る計画から効きます。") {
		t.Errorf("notices = %q", notices)
	}
	// 外した標準の実装の操作は残り、印が付く。
	if got := readConnectorsFile(t, ws); !strings.Contains(got, `"plan": false`) || !strings.Contains(got, `"flow": "ticket-light"`) {
		t.Errorf("connectors.json =\n%s", got)
	}
	head := backupGit(t, ws, "rev-parse", "HEAD")
	written := readConnectorsFile(t, ws)
	doc = runJSON(t, ws, "settings", "set", "--flow", "my-impl", "--relayed", "--session", "s", "--quote", "q")
	if len(doc["changed"].([]any)) != 0 || readConnectorsFile(t, ws) != written || backupGit(t, ws, "rev-parse", "HEAD") != head || len(planFlowLogEntries(t, ws)) != 1 {
		t.Errorf("a no-change run wrote something: %v", doc)
	}
}

// 保存できない選択は、宣言・作業ログ・コミットを変えない。agent.json の欄との同時指定は使い方の誤り。
func TestSettingsSetFlow_RejectedSelectionsLeaveTheDeclarationLogAndGitUnchanged(t *testing.T) {
	ws := planFlowWorkspace(t)
	head := backupGit(t, ws, "rev-parse", "HEAD")
	for name, c := range map[string]struct {
		args []string
		code string
	}{
		"empty value":          {[]string{"--flow", ""}, "validation_failed"},
		"not a candidate":      {[]string{"--flow", "no-such-flow"}, "validation_failed"},
		"merge-to-default":     {[]string{"--flow", "ticket-light", "--flow", "merge-to-default"}, "validation_failed"},
		"its old name":         {[]string{"--flow", "reflect"}, "validation_failed"},
		"broken custom flow":   {[]string{"--flow", "broken-flow"}, "validation_failed"},
		"with an agent.json":   {[]string{"--flow", "impl", "--auto-cycle", "off"}, "usage_error"},
		"with a size budget":   {[]string{"--flow", "impl", "--size-budget", "S.impl=20"}, "usage_error"},
		"with the autonomy":    {[]string{"--flow", "impl", "--autonomy", "standard"}, "usage_error"},
		"with the parallel":    {[]string{"--flow", "impl", "--max-parallel-runs", "2"}, "usage_error"},
		"with the cycle limit": {[]string{"--flow", "impl", "--cycle-budget-usd", "5"}, "usage_error"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runCLIRaw(t, relayedArgs(ws, append([]string{"settings", "set"}, c.args...)...)...)
			if code == 0 || stdout != "" || !strings.Contains(stderr, `"code":"`+c.code+`"`) {
				t.Errorf("exit %d stdout %q stderr %q, want %s", code, stdout, stderr, c.code)
			}
			if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
				t.Errorf("connectors.json changed:\n%s", got)
			}
			if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved: %s", got)
			}
			if entries := planFlowLogEntries(t, ws); len(entries) != 0 {
				t.Errorf("log entries = %v", entries)
			}
		})
	}
}

// 端末での確かめ: 要約にいまの選択・新しい選択・候補・知らせを示し、対象の語（settings）を打ち込めば書き、違う語なら書かない。
// 作業ログの経路は tty_confirm。
func TestSettingsSetFlow_ShowsTheSummaryAndWritesOnlyAfterTheTerminalConfirmation(t *testing.T) {
	ws := planFlowWorkspace(t)
	args := []string{"settings", "set", "--flow", "my-impl", "--workspace", ws, "--json"}
	code, pty, _, stderr := runConfirmedChild(t, args, "wrong")
	if code == 0 || !strings.Contains(stderr, "confirmation_mismatch") {
		t.Errorf("wrong confirmation: exit %d stderr %q", code, stderr)
	}
	for _, want := range []string{"いまの選択", "新しい選択", "選べるフロー", "my-impl", "これから計画する作業は、すべて『標準 のコピー』で進みます。"} {
		if !strings.Contains(pty, want) {
			t.Errorf("the summary lacks %q:\n%s", want, pty)
		}
	}
	if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
		t.Fatalf("connectors.json changed after a wrong confirmation:\n%s", got)
	}
	code, _, stdout, stderr := runConfirmedChild(t, args, "settings")
	if code != 0 {
		t.Fatalf("confirmed: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	entries := planFlowLogEntries(t, ws)
	if len(entries) != 1 || entries[0]["verification"] != "tty_confirm" {
		t.Fatalf("log entries = %v", entries)
	}
	e := entries[0]
	if e["channel"] != "cli" || e["actor"] == "" || e["actor"] == nil {
		t.Errorf("log entry = %v", e)
	}
	if got := strings.Join(stringList(t, e["before"].(map[string]any)["flows"]), ","); got != "impl" {
		t.Errorf("before.flows = %q", got)
	}
	if got := strings.Join(stringList(t, e["after"].(map[string]any)["flows"]), ","); got != "my-impl" {
		t.Errorf("after.flows = %q", got)
	}
	if got := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); got != ".flywheel/connectors.json" {
		t.Errorf("committed files = %q", got)
	}
	if got := readConnectorsFile(t, ws); !strings.Contains(got, `"id": "my-impl"`) {
		t.Errorf("connectors.json =\n%s", got)
	}
}

// 本人確認が無い（端末でも --relayed でもない）ときは書かない。
func TestSettingsSetFlow_WritesNothingWithoutConfirmation(t *testing.T) {
	ws := planFlowWorkspace(t)
	code, stdout, stderr := runCLIRaw(t, "settings", "set", "--flow", "my-impl", "--workspace", ws, "--json")
	if code == 0 || stdout != "" || !strings.Contains(stderr, `"code":"tty_required"`) {
		t.Errorf("exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	if got := readConnectorsFile(t, ws); got != connectorsFixtureSrc {
		t.Errorf("connectors.json changed:\n%s", got)
	}
}

// Git の作業ツリーでないワークスペースでも、宣言は書かれる（コミットはしない）。
func TestSettingsSetFlow_OutsideGitWritesWithoutCommit(t *testing.T) {
	ws := setupWorkspaceWithPosition(t)
	connectorsFlowSetup(t, ws)
	planFlowCustomFlow(t, ws)
	doc := runJSON(t, ws, "settings", "set", "--flow", "my-impl", "--relayed", "--session", "s", "--quote", "q")
	if commit := doc["commit"].(map[string]any); commit["outcome"] != "not_git" {
		t.Errorf("commit = %v", commit)
	}
	if got := readConnectorsFile(t, ws); !strings.Contains(got, `"id": "my-impl"`) || !strings.Contains(got, `"plan": false`) {
		t.Errorf("connectors.json =\n%s", got)
	}
}

// help に --flow が載る。
func TestSettingsSetFlow_HelpListsTheFlag(t *testing.T) {
	code, stdout, stderr := runCLIRaw(t, "help")
	if code != 0 || !strings.Contains(stdout, "[--flow <フローの内部の名前>]...") {
		t.Errorf("help: exit %d stderr %q", code, stderr)
	}
}
