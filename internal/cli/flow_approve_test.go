package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
)

// flywheel flow approve の配線の試験。実行は、人が決める関門だけを持つワークスペースの定義で作る（claude を起動せずに
// 関門で待つ）。関門を解く規則そのものは internal/flow の試験が持つ。

// 最初の段は関門にできないので、偽のプラグインのスクリプトを呼ぶ段から関門へ進む（出力の型はシステムのものを借りる）。
const humanGateOnlyFlow = `schema: harness.workflow/v1
id: gate-only
steps:
  enter:
    kind: command
    run: enter-gate
    output: schemas/quality-gate.json
    outcome_field: result
    on: { pass: design-deviation, fail: design-deviation, undeclared: design-deviation }
  design-deviation:
    kind: gate
    type: input
    decider: human
    requested_action: decide the deviation
    inputs: [follow-decision, abort]
    on:
      follow-decision: { done: followed }
      abort: { fail: aborted_by_human }
`

const enterGateScript = `#!/bin/bash
printf '%s\n' '{"result":"pass","commit_sha":"","base":"","declaration":{"source":"none","path":"","ref":"","commit":"","sha256":""},"gates":null,"failure_excerpt":"","message":""}'
`

// startHumanGateRun は、人の関門で待つ実行を作り、ワークスペース・子の環境・実行の識別を返す。
func startHumanGateRun(t *testing.T) (ws string, env []string, id string) {
	t.Helper()
	ws = flowWorkspaceDir(t)
	if err := os.MkdirAll(filepath.Join(ws, ".flywheel", "flows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "flows", "gate-only.yaml"), []byte(humanGateOnlyFlow), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := fakeFlowPlugin(t, "5.3.0")
	script := filepath.Join(filepath.Dir(bin), "plugin", "scripts", "enter-gate.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(enterGateScript), 0o755); err != nil {
		t.Fatal(err)
	}
	env = flowChildEnv(bin)
	out, errOut, code := runFlowChild(t, env, t.TempDir(), "start", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1", "gate-only")
	if code != 0 {
		t.Fatalf("start exit %d\n%s\n%s", code, out, errOut)
	}
	entries, err := os.ReadDir(filepath.Join(ws, ".flywheel", "flow", "runs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("runs = %v err = %v\n%s\n%s", entries, err, out, errOut)
	}
	id = entries[0].Name()
	deadline := time.Now().Add(30 * time.Second)
	for {
		out, _, _ = runFlowChild(t, env, t.TempDir(), "status", "--workspace", ws, id)
		if strings.Contains(out, `"state": "waiting"`) {
			return ws, env, id
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run did not wait at the gate:\n%s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func flowEvents(t *testing.T, ws, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ws, ".flywheel", "flow", "runs", id, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 端末が無ければ tty_required で断り、何も記録しない。resume もこの関門を解かず、flywheel の口を案内する。
func TestFlowApprove_RefusesWithoutATerminal(t *testing.T) {
	t.Parallel()
	ws, env, id := startHumanGateRun(t)
	before := flowEvents(t, ws, id)
	_, errOut, code := runFlowChild(t, env, t.TempDir(), "approve", "--json", "--workspace", ws, "--unit", "main", "--input", "abort", id)
	if code == 0 || !strings.Contains(errOut, string(CodeTTYRequired)) {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	out, errOut, _ := runFlowChild(t, env, t.TempDir(), "resume", "--workspace", ws, "--input", "abort", "--permission-mode", "auto", "--delegated-run", "R-2", id)
	if !strings.Contains(errOut, "flywheel flow approve --workspace <workspace> --unit main --input <follow-decision|abort>") || strings.Contains(out+errOut, "harness approve") {
		t.Errorf("resume: %s\n%s", errOut, out)
	}
	if got := flowEvents(t, ws, id); got != before {
		t.Errorf("a refused approval changed the record:\n%s", got[len(before):])
	}
}

// approveInPTY は flow approve を、疑似端末を制御端末と標準入力にした子プロセスで実行し、typed を打ち込む。
func approveInPTY(t *testing.T, env []string, typed string, args ...string) (stdout, stderr, shown string, code int) {
	t.Helper()
	cmd, out, errb := newChildCmd(append([]string{"flow", "approve"}, args...))
	cmd.Env = env
	master, err := pty.StartWithAttrs(cmd, nil, &syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		t.Fatalf("pty.StartWithAttrs: %v", err)
	}
	defer func() { _ = master.Close() }()
	drain := startPTYDrain(master)
	if _, err := master.Write([]byte(typed + "\n")); err != nil {
		t.Fatalf("write to master: %v", err)
	}
	code = waitChild(t, cmd, 60*time.Second)
	shown = drain.waitDone(5 * time.Second)
	return out.String(), errb.String(), shown, code
}

func withoutEnv(env []string, key string) []string {
	var out []string
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != key {
			out = append(out, kv)
		}
	}
	return out
}

// 端末で実行の識別を打ち込むと、関門が approve の役・経路 tty で解ける。
func TestFlowApprove_FromATerminalResolvesTheGate(t *testing.T) {
	t.Parallel()
	ws, env, id := startHumanGateRun(t)
	env = withoutEnv(env, claudeCodeEnvVar)
	stdout, stderr, shown, code := approveInPTY(t, env, id, "--workspace", ws, "--unit", "main", "--input", "follow-decision", "--note", "keep\x1b[2J", id)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s\n%s", code, stdout, stderr, shown)
	}
	for _, want := range []string{"design-deviation", "follow-decision", id} {
		if !strings.Contains(shown, want) {
			t.Errorf("the terminal did not show %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "\x1b[2J") {
		t.Error("a control character reached the terminal")
	}
	if !strings.Contains(stdout, `"state": "succeeded"`) {
		t.Errorf("stdout = %s", stdout)
	}
	ev := flowEvents(t, ws, id)
	for _, want := range []string{`"type":"gate_resolved"`, `"actor":"approve"`, `"channel":"tty"`} {
		if !strings.Contains(ev, want) {
			t.Errorf("the record lacks %s:\n%s", want, ev)
		}
	}
}

// 打ち込んだ識別が違う・Claude Code の中（CLAUDECODE がある）なら、何も記録しない。
func TestFlowApprove_TerminalConfirmationFailures(t *testing.T) {
	t.Parallel()
	ws, env, id := startHumanGateRun(t)
	before := flowEvents(t, ws, id)
	for name, c := range map[string]struct {
		env   []string
		typed string
		want  ErrorCode
	}{
		"mismatch":   {withoutEnv(env, claudeCodeEnvVar), "y", CodeConfirmationMismatch},
		"claudecode": {append(withoutEnv(env, claudeCodeEnvVar), claudeCodeEnvVar+"=1"), id, CodeTTYRequired},
	} {
		_, stderr, _, code := approveInPTY(t, c.env, c.typed, "--json", "--workspace", ws, "--input", "abort", id)
		if code == 0 || !strings.Contains(stderr, string(c.want)) {
			t.Errorf("%s: exit %d: %s", name, code, stderr)
		}
	}
	if got := flowEvents(t, ws, id); got != before {
		t.Errorf("a refused approval changed the record:\n%s", got[len(before):])
	}
}

// --owner-hold は、入力をストアのオーナーの回答から読んで flow へ渡す。
func TestFlowApproveOwnerHold_PassesTheAnswerReadFromTheStore(t *testing.T) {
	ws := flowWorkspaceDir(t)
	var gotOpts flow.ApproveOptions
	var gotAns flow.OwnerAnswer
	raised := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	oldRead, oldApprove := readOwnerGateAnswer, flowApproveByOwnerAnswer
	readOwnerGateAnswer = func(_ context.Context, gotWS, hold, run string) (*core.OwnerGateAnswer, error) {
		if gotWS != ws || hold != "H-7" || run != "RUN-1" {
			t.Errorf("read(%q, %q, %q)", gotWS, hold, run)
		}
		return &core.OwnerGateAnswer{HoldID: "H-7", Input: "abort", Note: "n", By: "owner", RaisedAt: raised}, nil
	}
	flowApproveByOwnerAnswer = func(_ flow.Env, o flow.ApproveOptions, a flow.OwnerAnswer) int { gotOpts, gotAns = o, a; return 0 }
	t.Cleanup(func() { readOwnerGateAnswer, flowApproveByOwnerAnswer = oldRead, oldApprove })
	var out, errb bytes.Buffer
	// core が組み立てる引数の並び（contract_command.go の approve）。
	args := []string{"flow", "approve", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-5", "--owner-hold", "H-7", "RUN-1"}
	if code := run(args, strings.NewReader(""), &out, &errb, defaultCommands()); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if gotOpts.ID != "RUN-1" || gotOpts.PermissionMode != "auto" || gotOpts.DelegatedRun != "R-5" || gotOpts.HasInput || gotOpts.Confirm != nil {
		t.Errorf("options = %+v", gotOpts)
	}
	if want := (flow.OwnerAnswer{HoldID: "H-7", Input: "abort", Note: "n", By: "owner", RaisedAt: raised}); gotAns != want {
		t.Errorf("answer = %+v, want %+v", gotAns, want)
	}
}

// --owner-hold は、記録された回答が無ければ関門を解かない。入力を引数で指定することもできない。
func TestFlowApproveOwnerHold_CannotBeUsedWithoutARecordedAnswer(t *testing.T) {
	t.Parallel()
	ws, env, id := startHumanGateRun(t)
	copyInitTemplate(t, ws) // Init 済みの雛形の複製（flywheel#1534）
	before := flowEvents(t, ws, id)
	base := []string{"approve", "--json", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-5", "--owner-hold", "H-1"}
	_, errOut, code := runFlowChild(t, env, t.TempDir(), append(base, id)...)
	if code == 0 || !strings.Contains(errOut, string(CodeNotFound)) {
		t.Errorf("exit %d: %s", code, errOut)
	}
	_, errOut, code = runFlowChild(t, env, t.TempDir(), append(base, "--input", "abort", id)...)
	if code == 0 || !strings.Contains(errOut, string(CodeUsageError)) {
		t.Errorf("exit %d: %s", code, errOut)
	}
	if got := flowEvents(t, ws, id); got != before {
		t.Errorf("the record changed:\n%s", got[len(before):])
	}
}

// --supervisor-action は、入力をストアの SV の答え（対処の記録）から読んで flow へ渡す。
func TestFlowApproveSupervisorAction_PassesTheAnswerReadFromTheStore(t *testing.T) {
	ws := flowWorkspaceDir(t)
	var gotOpts flow.ApproveOptions
	var gotAns *flow.SupervisorGateAnswer
	var gotRefusal string
	recorded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	oldRead, oldApprove := readSupervisorGateAnswer, flowApproveBySupervisorAction
	readSupervisorGateAnswer = func(_ context.Context, gotWS, action, run string) (*core.SupervisorGateAnswer, error) {
		if gotWS != ws || action != "7" || run != "RUN-1" {
			t.Errorf("read(%q, %q, %q)", gotWS, action, run)
		}
		return &core.SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "進める", RecordedAt: recorded}, nil
	}
	flowApproveBySupervisorAction = func(_ flow.Env, o flow.ApproveOptions, a *flow.SupervisorGateAnswer, refusal string) int {
		gotOpts, gotAns, gotRefusal = o, a, refusal
		return 0
	}
	t.Cleanup(func() { readSupervisorGateAnswer, flowApproveBySupervisorAction = oldRead, oldApprove })
	var out, errb bytes.Buffer
	// core が組み立てる引数の並び（contract_command.go の approve）。
	args := []string{"flow", "approve", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-5", "--supervisor-action", "7", "RUN-1"}
	if code := run(args, strings.NewReader(""), &out, &errb, defaultCommands()); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if gotOpts.ID != "RUN-1" || gotOpts.PermissionMode != "auto" || gotOpts.DelegatedRun != "R-5" || gotOpts.HasInput || gotOpts.Confirm != nil || gotRefusal != "" {
		t.Errorf("options = %+v refusal = %q", gotOpts, gotRefusal)
	}
	if want := (flow.SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "進める", RecordedAt: recorded}); gotAns == nil || *gotAns != want {
		t.Errorf("answer = %+v, want %+v", gotAns, want)
	}
}

// ストアが答えを断った（在らない ID・別の run の待ち・手や結果が合わない・モードの変化）ときは、コマンドの失敗ではなく、関門を解かない断りとして flow へ渡す。
// それ以外の読み取りの失敗は、コマンドの失敗にする。
func TestFlowApproveSupervisorAction_StoreRefusalsBecomeRefusalsNotFailures(t *testing.T) {
	ws := flowWorkspaceDir(t)
	oldRead, oldApprove := readSupervisorGateAnswer, flowApproveBySupervisorAction
	t.Cleanup(func() { readSupervisorGateAnswer, flowApproveBySupervisorAction = oldRead, oldApprove })
	for name, c := range map[string]struct {
		err         error
		wantRefusal bool
	}{
		"not found":         {core.ErrNotFound, true},
		"verification":      {core.ErrVerificationRejected, true},
		"wrapped rejection": {fmt.Errorf("%w: the supervisor action is not pending", core.ErrVerificationRejected), true},
		"store failure":     {errors.New("disk is gone"), false},
	} {
		t.Run(name, func(t *testing.T) {
			called, gotRefusal := false, ""
			var gotAns *flow.SupervisorGateAnswer
			readSupervisorGateAnswer = func(context.Context, string, string, string) (*core.SupervisorGateAnswer, error) { return nil, c.err }
			flowApproveBySupervisorAction = func(_ flow.Env, _ flow.ApproveOptions, a *flow.SupervisorGateAnswer, refusal string) int {
				called, gotAns, gotRefusal = true, a, refusal
				return 0
			}
			var out, errb bytes.Buffer
			args := []string{"flow", "approve", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-5", "--supervisor-action", "9", "RUN-1"}
			code := run(args, strings.NewReader(""), &out, &errb, defaultCommands())
			if c.wantRefusal {
				if code != 0 || !called || gotAns != nil || !strings.Contains(gotRefusal, c.err.Error()) {
					t.Errorf("exit %d called %v answer %+v refusal %q, want a refusal passed to flow", code, called, gotAns, gotRefusal)
				}
				return
			}
			if code == 0 || called {
				t.Errorf("exit %d called %v, want a command failure without calling flow", code, called)
			}
		})
	}
}

// --supervisor-action は、--owner-hold・--unit・--input・--note と一緒に指定できない。
func TestFlowApproveSupervisorAction_RejectsMixedFlags(t *testing.T) {
	ws := flowWorkspaceDir(t)
	oldRead := readSupervisorGateAnswer
	readSupervisorGateAnswer = func(context.Context, string, string, string) (*core.SupervisorGateAnswer, error) {
		t.Error("the store must not be read for a usage error")
		return nil, core.ErrNotFound
	}
	t.Cleanup(func() { readSupervisorGateAnswer = oldRead })
	for _, extra := range [][]string{{"--owner-hold", "H-1"}, {"--unit", "main"}, {"--input", "abort"}, {"--note", "x"}} {
		var out, errb bytes.Buffer
		args := append([]string{"flow", "approve", "--json", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-5", "--supervisor-action", "9"}, extra...)
		args = append(args, "RUN-1")
		if code := run(args, strings.NewReader(""), &out, &errb, defaultCommands()); code == 0 || !strings.Contains(errb.String()+out.String(), string(CodeUsageError)) {
			t.Errorf("%v: exit %d out %q err %q, want a usage error", extra, code, out.String(), errb.String())
		}
	}
}

// 実ストアで、記録の無い ID を指すと、関門を解かず、run の記録は変わらない（契約の JSON に gate_resolved: false を出して 0 で終わる）。
func TestFlowApproveSupervisorAction_UnknownRecordLeavesTheRunAlone(t *testing.T) {
	t.Parallel()
	ws, env, id := startHumanGateRun(t)
	copyInitTemplate(t, ws) // Init 済みの雛形の複製（flywheel#1534）
	before := flowEvents(t, ws, id)
	base := []string{"approve", "--json", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-5", "--supervisor-action", "999", id}
	stdout, errOut, code := runFlowChild(t, env, t.TempDir(), base...)
	if code != 0 || !strings.Contains(stdout, `"gate_resolved": false`) || !strings.Contains(stdout, `"state": "waiting"`) {
		t.Errorf("exit %d stdout %s stderr %s", code, stdout, errOut)
	}
	if got := flowEvents(t, ws, id); got != before {
		t.Errorf("the record changed:\n%s", got[len(before):])
	}
}
