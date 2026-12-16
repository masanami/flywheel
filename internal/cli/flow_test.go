package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
	"github.com/masanami/flywheel/internal/flow/engine"
)

// flywheel flow（システムのフローの入口）の配線の試験。進め方そのものは internal/flow の試験が持つ。ここは、引数の解釈・
// help の表示・終了コードと標準出力が cli を通って届くことを、この試験のバイナリを子プロセスとして起動して確かめる。
// 子プロセスの環境は、委譲の子の目印（FLYWHEEL_DELEGATED_RUN）を外して明示する（目印の拒否を検査する試験だけが付ける）。

// flowChildEnv は flow を子プロセスで起動するときの環境: 親の環境から目印を外し、PATH の先頭に bin を置く。
func flowChildEnv(bin string, extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == core.DelegatedRunEnvVar || k == "PATH" || k == "FLYWHEEL_WORKSPACE" {
			continue
		}
		env = append(env, kv)
	}
	return append(append(env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH")), extra...)
}

func runFlowChild(t *testing.T, env []string, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"flow"}, args...)...)
	cmd.Env = env
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

// fakeFlowPlugin は、版が version のプラグインを指す claude-harness-run を置いた bin のディレクトリを返す。
func fakeFlowPlugin(t *testing.T, version string) string {
	t.Helper()
	root := t.TempDir()
	plugin := filepath.Join(root, "plugin")
	for p, content := range map[string]string{
		filepath.Join(plugin, ".claude-plugin", "plugin.json"):    fmt.Sprintf(`{"name":"claude-harness","version":%q}`, version),
		filepath.Join(plugin, "agents", "feature-implementer.md"): "---\nname: feature-implementer\ndescription: test double\n---\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\n[ \"$1\" = --plugin-root ] && echo %q\n", plugin)
	if err := os.WriteFile(filepath.Join(bin, "claude-harness-run"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func flowWorkspaceDir(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".flywheel"), 0o755); err != nil {
		t.Fatal(err)
	}
	return ws
}

// AC-47: flywheel help の一覧に flow が「内部向け」の印つきで出る。AC-48: __run-detached は出ない。
func TestHelp_ListsFlowAsInternalAndHidesTheDetachedEntry(t *testing.T) {
	t.Parallel()
	var out, errb bytes.Buffer
	if code := run([]string{"help"}, strings.NewReader(""), &out, &errb, defaultCommands()); code != 0 {
		t.Fatalf("help exit %d: %s", code, errb.String())
	}
	help := out.String()
	for _, sub := range []string{"start", "status", "resume", "approve", "cancel"} {
		found := false
		for _, line := range strings.Split(help, "\n") {
			if strings.HasPrefix(line, "  flow "+sub+" ") || line == "  flow "+sub {
				found = true
				if !strings.Contains(line, "内部向け") {
					t.Errorf("the help line for flow %s lacks the 内部向け mark: %q", sub, line)
				}
			}
		}
		if !found {
			t.Errorf("flywheel help does not list flow %s", sub)
		}
	}
	if strings.Contains(help, "__run-detached") {
		t.Errorf("flywheel help lists __run-detached:\n%s", help)
	}
}

// flow のコマンドは M1 の IF/API の表（defaultCommands）には載せず、別の表から引く。
func TestFlowCommandsAreResolvedOutsideTheIFAPITable(t *testing.T) {
	t.Parallel()
	for _, c := range defaultCommands() {
		if c.Path[0] == "flow" {
			t.Errorf("defaultCommands() has %v; flow commands live in flowCommands()", c.Path)
		}
	}
	var names []string
	for _, c := range flowCommands() {
		names = append(names, strings.Join(c.Path, " "))
		if c.RequiresStore {
			t.Errorf("%v must not use RequiresStore (the paths are decided from --workspace; only approve --owner-hold reads the store itself)", c.Path)
		}
	}
	if got, want := strings.Join(names, ","), "flow start,flow status,flow resume,flow approve,flow cancel,flow export,flow copy,flow skill-import,flow save,flow check,flow list,flow show,flow __run-detached"; got != want {
		t.Errorf("flow commands = %s, want %s", got, want)
	}
}

// AC-34〜36 を cli 経由で: claude-harness-run が PATH に無いとき、実行のフォルダを作らず、0 でない終了コードで終わり、
// 標準エラーにその名前が出る。
func TestFlowStart_WithoutTheLauncherFailsAndCreatesNothing(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	empty := t.TempDir()
	env := flowChildEnv(empty)
	for i, kv := range env { // PATH を空のディレクトリだけにして、本物の claude-harness-run が見つからないようにする
		if strings.HasPrefix(kv, "PATH=") {
			env[i] = "PATH=" + empty
		}
	}
	out, errOut, code := runFlowChild(t, env, t.TempDir(), "start", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1", "--input", "issue=1", "ticket")
	if code == 0 || !strings.Contains(errOut, "claude-harness-run") || out != "" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(ws, ".flywheel", "flow")); !os.IsNotExist(err) {
		t.Errorf(".flywheel/flow was created (stat err: %v)", err)
	}
}

// AC-37〜39 を cli 経由で: 範囲の外の版は、読んだ版と範囲を標準エラーに出して 0 でない終了コードで終わる。
func TestFlowStart_PluginOutOfRangeReportsVersionAndRange(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	bin := fakeFlowPlugin(t, "6.0.0")
	_, errOut, code := runFlowChild(t, flowChildEnv(bin), t.TempDir(), "start", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1", "--input", "issue=1", "ticket")
	if code == 0 {
		t.Fatalf("exit 0, stderr %q", errOut)
	}
	for _, want := range []string{"6.0.0", "4.9.0 以上 6.0.0 未満"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q: %q", want, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, ".flywheel", "flow")); !os.IsNotExist(err) {
		t.Errorf(".flywheel/flow was created (stat err: %v)", err)
	}
}

// start・status・resume・cancel の引数が flow へ届き、契約の JSON が標準出力に出る（AC-14・AC-28）。
// ステップの中身は要らないので、偽の gh を置かず（Issue を読めない resolve で）すぐ failed になる実行で通す。
func TestFlowCommands_ThroughTheCLI(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	bin := fakeFlowPlugin(t, "5.3.0")
	env := flowChildEnv(bin, "FAKE_GH_DIR="+t.TempDir())
	if err := os.Symlink("/usr/bin/false", filepath.Join(bin, "gh")); err != nil {
		t.Skipf("cannot place a failing gh: %v", err)
	}
	// resolve の gh が失敗する → run は failed で終わる

	out, errOut, code := runFlowChild(t, env, t.TempDir(), "start", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1", "--input", "issue=1", "--input", "challenge_id=C-1", "ticket")
	if code != 0 {
		t.Fatalf("start exit %d\n%s\n%s", code, out, errOut)
	}
	var doc struct {
		ContractVersion int     `json:"contract_version"`
		RunID           *string `json:"run_id"`
		State           string  `json:"state"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.ContractVersion != 1 || doc.RunID == nil || *doc.RunID == "" {
		t.Fatalf("start stdout is not a contract JSON: %v\n%s", err, out)
	}
	id := *doc.RunID
	if _, err := os.Stat(filepath.Join(ws, ".flywheel", "flow", "runs", id, "events.jsonl")); err != nil {
		t.Fatalf("the run folder is not under the workspace: %v", err)
	}

	deadline := time.Now().Add(30 * time.Second)
	defer func() { // runner が終わってから一時ディレクトリを消す（runner.log は書き終えた後に閉じる）
		end := time.Now().Add(30 * time.Second)
		for time.Now().Before(end) {
			b, _ := os.ReadFile(filepath.Join(ws, ".flywheel", "flow", "runs", id, "events.jsonl"))
			var pid int
			for _, line := range strings.Split(string(b), "\n") {
				if strings.Contains(line, `"runner_started"`) {
					var ev struct {
						RS struct {
							PID int `json:"pid"`
						} `json:"runner_started"`
					}
					if json.Unmarshal([]byte(line), &ev) == nil {
						pid = ev.RS.PID
					}
				}
			}
			if pid == 0 || syscall.Kill(pid, 0) != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Error("the detached runner did not end")
	}()
	for {
		out, errOut, code = runFlowChild(t, env, t.TempDir(), "status", "--workspace", ws, id)
		if code != 0 {
			t.Fatalf("status exit %d\n%s\n%s", code, out, errOut)
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("status stdout: %v\n%s", err, out)
		}
		if doc.State == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s is %s, want failed", id, doc.State)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 終わった実行への resume・cancel は、状態を変えずに、理由を添えた契約の JSON を返す（フラグは解釈される）。
	out, _, code = runFlowChild(t, env, t.TempDir(), "resume", "--workspace", ws, "--unit", "main", "--input", "land", "--approved-ref", "abc", "--note", "n", "--permission-mode", "auto", "--delegated-run", "R-2", id)
	if code != 0 || !strings.Contains(out, "already ended") {
		t.Errorf("resume of an ended run: exit %d\n%s", code, out)
	}
	out, _, code = runFlowChild(t, env, t.TempDir(), "cancel", "--workspace", ws, id)
	if code != 0 || !strings.Contains(out, "already ended") {
		t.Errorf("cancel of an ended run: exit %d\n%s", code, out)
	}
	// 知らない実行の識別は、failed の契約の JSON（run_id は渡した識別）
	out, _, code = runFlowChild(t, env, t.TempDir(), "status", "--workspace", ws, "no-such-run")
	if code != 0 || !strings.Contains(out, `"no-such-run"`) || !strings.Contains(out, `"state": "failed"`) {
		t.Errorf("status of an unknown run: exit %d\n%s", code, out)
	}
}

// flow のコマンドも、委譲の子の目印のある環境からは実行できない（コマンドの照合より前の検査）。
func TestFlow_IsRejectedFromADelegatedChildEnvironment(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	env := append(flowChildEnv(fakeFlowPlugin(t, "5.3.0")), core.DelegatedRunEnvVar+"=R-9")
	out, errOut, code := runFlowChild(t, env, t.TempDir(), "status", "--workspace", ws, "x")
	if code == 0 || out != "" || !strings.Contains(errOut, core.DelegatedRunEnvVar) {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errOut)
	}
}

// resume の引数（--unit・--input・--note・--approved-ref・--permission-mode）が flow.Resume の引数へ写る。
// 空の文字列の --input・--note も「渡した」ことが伝わる。
func TestFlowResume_MapsEveryFlag(t *testing.T) {
	ws := flowWorkspaceDir(t)
	var got flow.ResumeOptions
	old := flowResume
	flowResume = func(_ flow.Env, o flow.ResumeOptions) int { got = o; return 0 }
	t.Cleanup(func() { flowResume = old })
	var out, errb bytes.Buffer
	args := []string{"flow", "resume", "--workspace", ws, "--unit", "main", "--input", "land", "--note", "", "--approved-ref", "abc123", "--permission-mode", "auto", "--delegated-run", "R-1", "RUN-1"}
	if code := run(args, strings.NewReader(""), &out, &errb, defaultCommands()); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := flow.ResumeOptions{ID: "RUN-1", Unit: "main", Input: "land", HasInput: true, HasNote: true, ApprovedRef: "abc123", PermissionMode: "auto", DelegatedRun: "R-1"}
	if got != want {
		t.Errorf("flow.Resume got %+v, want %+v", got, want)
	}
}

// ワークスペースでない場所（.flywheel が無い）には、実行の置き場を作らずに断る。
func TestFlow_RefusesADirectoryThatIsNotAWorkspace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, errOut, code := runFlowChild(t, flowChildEnv(fakeFlowPlugin(t, "5.3.0")), t.TempDir(), "start", "--workspace", dir, "--permission-mode", "auto", "--delegated-run", "R-1", "--input", "issue=1", "ticket")
	if code == 0 || !strings.Contains(errOut, "ワークスペースではない") {
		t.Fatalf("exit %d stderr %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, ".flywheel")); !os.IsNotExist(err) {
		t.Errorf(".flywheel was created (stat err: %v)", err)
	}
}

// flowRunsDirEntries は <ws>/.flywheel/flow/runs の中の名前の一覧（無ければ空）。
func flowRunsDirEntries(t *testing.T, ws string) []string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Join(ws, ".flywheel", "flow", "runs"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

// AC-41〜45: start は --permission-mode（default・acceptEdits・auto のみ）と --delegated-run を必須で受け、--override を受けない。
// いずれも使い方の誤り（終了コード 2）で、実行のフォルダを作らず、標準出力には何も出さない。
func TestFlowStart_RequiresPermissionModeAndDelegatedRunAndRejectsOverride(t *testing.T) {
	t.Parallel()
	bin := fakeFlowPlugin(t, "5.3.0")
	for _, c := range []struct {
		name string
		args []string
	}{
		{"AC-41 permission-mode 無し", []string{"--delegated-run", "R-1"}},
		{"AC-41 permission-mode が空", []string{"--permission-mode", "", "--delegated-run", "R-1"}},
		{"AC-42 bypassPermissions", []string{"--permission-mode", "bypassPermissions", "--delegated-run", "R-1"}},
		{"AC-42 plan", []string{"--permission-mode", "plan", "--delegated-run", "R-1"}},
		{"AC-42 大文字小文字違い", []string{"--permission-mode", "Auto", "--delegated-run", "R-1"}},
		{"AC-43 delegated-run 無し", []string{"--permission-mode", "auto"}},
		{"AC-43 delegated-run が空", []string{"--permission-mode", "auto", "--delegated-run", ""}},
		{"AC-45 override", []string{"--permission-mode", "auto", "--delegated-run", "R-1", "--override", "x"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ws := flowWorkspaceDir(t)
			args := append([]string{"start", "--workspace", ws, "--input", "issue=1"}, c.args...)
			out, errOut, code := runFlowChild(t, flowChildEnv(bin), t.TempDir(), append(args, "ticket")...)
			if code != 2 || out != "" || !strings.Contains(errOut, "usage_error") {
				t.Fatalf("exit %d stdout %q stderr %q, want a usage error (exit 2)", code, out, errOut)
			}
			if _, err := os.Stat(filepath.Join(ws, ".flywheel", "flow")); !os.IsNotExist(err) {
				t.Errorf(".flywheel/flow was created (stat err: %v)", err)
			}
		})
	}
}

// 3 つの値は受け付ける（使い方の誤りにならない。プラグインが無いので別の理由で終わるが、usage_error ではない）。
func TestFlowStart_AcceptsTheThreePermissionModes(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"default", "acceptEdits", "auto"} {
		ws := flowWorkspaceDir(t)
		_, errOut, code := runFlowChild(t, flowChildEnv(fakeFlowPlugin(t, "6.0.0")), t.TempDir(), "start", "--workspace", ws, "--permission-mode", mode, "--delegated-run", "R-1", "--input", "issue=1", "ticket")
		if code == 2 || strings.Contains(errOut, "usage_error") || !strings.Contains(errOut, "6.0.0") {
			t.Errorf("mode %q: exit %d stderr %q, want the plugin-version refusal (not a usage error)", mode, code, errOut)
		}
	}
}

// AC-44: resume は --permission-mode か --delegated-run が無い（または範囲外）と、実行の記録を変えずに使い方の誤りで終わる。
func TestFlowResume_RequiresPermissionModeAndDelegatedRunAndLeavesTheRunUntouched(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	runDir := filepath.Join(ws, ".flywheel", "flow", "runs", "RUN-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(runDir, "events.jsonl")
	if err := os.WriteFile(events, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := fakeFlowPlugin(t, "5.3.0")
	for _, args := range [][]string{
		{"--delegated-run", "R-1"},
		{"--permission-mode", "auto"},
		{"--permission-mode", "bypassPermissions", "--delegated-run", "R-1"},
	} {
		out, errOut, code := runFlowChild(t, flowChildEnv(bin), t.TempDir(), append([]string{"resume", "--workspace", ws}, append(args, "RUN-1")...)...)
		if code != 2 || out != "" || !strings.Contains(errOut, "usage_error") {
			t.Errorf("%v: exit %d stdout %q stderr %q, want a usage error (exit 2)", args, code, out, errOut)
		}
		if b, _ := os.ReadFile(events); string(b) != "{}\n" {
			t.Errorf("%v: the run record changed: %q", args, b)
		}
	}
}

// AC-53〜56: FLYWHEEL_DELEGATED_RUN のある環境からの flow の全サブコマンド（__run-detached を含む）は、拒否の誤りで終わる。
// start は実行のフォルダを作らず、resume・cancel は実行の記録を変えない。目印はこの試験が明示して付ける。
func TestFlow_EverySubcommandIsRejectedFromAMarkedEnvironment(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	runDir := filepath.Join(ws, ".flywheel", "flow", "runs", "RUN-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(runDir, "events.jsonl")
	if err := os.WriteFile(events, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(flowChildEnv(fakeFlowPlugin(t, "5.3.0")), core.DelegatedRunEnvVar+"=R-9")
	launch := []string{"--permission-mode", "auto", "--delegated-run", "R-1"}
	for _, args := range [][]string{
		append([]string{"start", "--workspace", ws, "--input", "issue=1"}, append(launch, "ticket")...),
		{"status", "--workspace", ws, "RUN-1"},
		append([]string{"resume", "--workspace", ws}, append(launch, "RUN-1")...),
		{"cancel", "--workspace", ws, "RUN-1"},
		{flow.DetachedRunnerCmd, "--workspace", ws, "RUN-1"},
	} {
		out, errOut, code := runFlowChild(t, env, t.TempDir(), args...)
		if code != 1 || out != "" || !strings.Contains(errOut, "verification_rejected") || !strings.Contains(errOut, core.DelegatedRunEnvVar) {
			t.Errorf("%s: exit %d stdout %q stderr %q, want a refusal", args[0], code, out, errOut)
		}
	}
	if got := flowRunsDirEntries(t, ws); len(got) != 1 || got[0] != "RUN-1" {
		t.Errorf("runs dir = %v, want only RUN-1 (start must not create a run folder)", got)
	}
	if b, _ := os.ReadFile(events); string(b) != "{}\n" {
		t.Errorf("the run record changed: %q", b)
	}
}

// flow の engine が claude の子へ足す目印の名前は、cli が拒否に使う core の名前と同じ綴りである
// （internal/flow は core を import できないので、綴りを複製している）。
func TestFlow_EngineMarkerNameMatchesCore(t *testing.T) {
	t.Parallel()
	if engine.DelegatedRunEnv != core.DelegatedRunEnvVar {
		t.Fatalf("engine.DelegatedRunEnv = %q, core.DelegatedRunEnvVar = %q", engine.DelegatedRunEnv, core.DelegatedRunEnvVar)
	}
}

// AC-95・AC-96: start は --model と --effort を受け付けない（使い方の誤り〔終了コード 2〕で、実行のフォルダを作らず、
// 標準出力には何も出さない）。モデルと effort は埋め込んだフローの定義だけで決まる。
func TestFlowStart_RejectsModelAndEffortFlagsWithoutCreatingARun(t *testing.T) {
	t.Parallel()
	bin := fakeFlowPlugin(t, "5.3.0")
	for _, c := range []struct {
		name string
		flag []string
	}{
		{"AC-95 --model", []string{"--model", "main=some-model"}},
		{"AC-96 --effort", []string{"--effort", "high"}},
		{"AC-96 --effort with a variable", []string{"--effort", "main=high"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ws := flowWorkspaceDir(t)
			args := append([]string{"start", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1", "--input", "issue=1"}, c.flag...)
			out, errOut, code := runFlowChild(t, flowChildEnv(bin), t.TempDir(), append(args, "ticket")...)
			if code != 2 || out != "" || !strings.Contains(errOut, "usage_error") || !strings.Contains(errOut, c.flag[0]) {
				t.Fatalf("exit %d stdout %q stderr %q, want a usage error (exit 2) naming %q", code, out, errOut, c.flag[0])
			}
			if names := flowRunsDirEntries(t, ws); len(names) != 0 {
				t.Errorf("a run folder was created: %v", names)
			}
			if _, err := os.Stat(filepath.Join(ws, ".flywheel", "flow")); !os.IsNotExist(err) {
				t.Errorf(".flywheel/flow was created (stat err: %v)", err)
			}
		})
	}
}

// AC-132: resume は --model を受け付けない（使い方の誤りで終わり、実行の記録を変えない）。
func TestFlowResume_RejectsModelFlag(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	runDir := filepath.Join(ws, ".flywheel", "flow", "runs", "RUN-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(runDir, "events.jsonl")
	if err := os.WriteFile(events, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runFlowChild(t, flowChildEnv(fakeFlowPlugin(t, "5.3.0")), t.TempDir(),
		"resume", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1", "--model", "main=x", "RUN-1")
	if code != 2 || out != "" || !strings.Contains(errOut, "usage_error") {
		t.Fatalf("exit %d stdout %q stderr %q, want a usage error (exit 2)", code, out, errOut)
	}
	if b, _ := os.ReadFile(events); string(b) != "{}\n" {
		t.Errorf("the run record changed: %q", b)
	}
}

// flow export と flow check が cli を通って届く: export は書き出した場所を出し、2 度目は上書きせず 0 でない終了コード。
// check --json は約束の形の JSON を出し、終了コードは結果（ok）に合う。壊した定義では 1。
func TestFlowExportAndCheckThroughTheCLI(t *testing.T) {
	bin := fakeFlowPlugin(t, "5.3.0")
	ws := flowWorkspaceDir(t)
	env := flowChildEnv(bin)
	// 古い名前（reflect。flywheel#1867 の前の名前）で書き出しても、いまの名前の定義が書き出される。
	out, errOut, code := runFlowChild(t, env, ws, "export", "--workspace", ws, "reflect")
	dst := filepath.Join(ws, ".flywheel", "flows", "merge-to-default.yaml")
	if code != 0 || strings.TrimSpace(out) != dst {
		t.Fatalf("export: exit %d out %q err %q", code, out, errOut)
	}
	if _, errOut, code := runFlowChild(t, env, ws, "export", "--workspace", ws, "merge-to-default"); code == 0 || !strings.Contains(errOut, "上書きしない") {
		t.Errorf("second export: exit %d err %q", code, errOut)
	}
	out, errOut, code = runFlowChild(t, env, ws, "check", "--json", "--workspace", ws)
	var doc struct {
		Definitions []struct {
			Name, Source, Kind string
			OK                 bool `json:"ok"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Definitions) != 1 {
		t.Fatalf("check --json: %v\n%s\n%s", err, out, errOut)
	}
	if d := doc.Definitions[0]; d.Name != "merge-to-default" || d.Source != "workspace" || d.Kind != "replace" || !d.OK || code != 0 {
		t.Errorf("check: exit %d %+v\n%s", code, d, out)
	}
	if err := os.WriteFile(dst, []byte("id: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, code = runFlowChild(t, env, ws, "check", "--workspace", ws)
	if code != 1 || !strings.Contains(out, "通らなかった") || !strings.Contains(out, dst) {
		t.Errorf("check of a broken definition: exit %d\n%s", code, out)
	}
}
