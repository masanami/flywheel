package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// このファイルは #1435 の E2E: `flywheel run`（周）が本物の `flywheel flow start` を起動し、人が決める関門の待ちを保留に写し、
// 保留への回答（または端末の `flow approve`）で関門が解けるまでを、実ストアと実プロセスの flow で通す。偽にするのは
// プラグインの場所を返す claude-harness-run と、周が見る外部（claude・gh）だけ。flow の定義は、claude を起動せずに
// 関門で待つワークスペースの定義。契約のコマンドは、この試験のバイナリ自身を flow のコマンドとして起動する（TestMain）。

const ownerGateConnectorsFixture = `{
  "version": 1,
  "human_question_kinds": [],
  "connectors": [
    {"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
      {"id": "gate-op", "flow": "gate-only", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
    ]}
  ],
  "repos": [
    {"name": "direct-repo", "remote": "o/direct", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot-d"]}}
  ]
}`

type ownerGateE2E struct {
	ws, id, flowRun string
	env             []string // flow を子プロセスで起動するときの環境
}

// startOwnerGateDelegation は、承認済みの計画を持つ課題を `run` で委譲し、flow の実行が関門で待ち、次の `run` が
// それを保留に写すところまで進める。
func startOwnerGateDelegation(t *testing.T) *ownerGateE2E {
	t.Helper()
	ws := setupWorkspaceWithPosition(t)
	writeConnectorsJSONForTest(t, ws, ownerGateConnectorsFixture)
	slotClone(t, filepath.Join(ws, "slot-d"), "git@github.com:o/direct.git")

	// core が起動する start は、タスクの入力を渡すので、定義はそれを受ける。
	definition := strings.Replace(humanGateOnlyFlow, "id: gate-only\n", `id: gate-only
inputs:
  issue: { type: string }
  task_file: { type: string }
  task_id: { type: string }
  uses_integration: { type: string }
  challenge_id: { type: string }
`, 1)
	if err := os.MkdirAll(filepath.Join(ws, ".flywheel", "flows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "flows", "gate-only.yaml"), []byte(definition), 0o644); err != nil {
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
	env := flowChildEnv(bin)
	putRoutedFakeClaudeOnPATH(t, nil, "") // 判断点（スーパーバイザーを含む）が呼ばれても本物は起動しない
	withFakeGHRoutesOnPATH(t, nil)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	id := newInProgressForRun(t, ws, func(m map[string]any) { m["operation"] = "gate-op" })
	first := runJSON(t, ws, "run")
	entries, err := os.ReadDir(filepath.Join(ws, ".flywheel", "flow", "runs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("run did not start one flow run: %v %v\n%v", entries, err, first)
	}
	f := &ownerGateE2E{ws: ws, id: id, flowRun: entries[0].Name(), env: env}
	f.waitFlow(t, "waiting")
	runJSON(t, ws, "run")
	return f
}

func (f *ownerGateE2E) waitFlow(t *testing.T, state string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		out, errOut, _ := runFlowChild(t, f.env, f.ws, "status", "--workspace", f.ws, f.flowRun)
		if strings.Contains(out, `"state": "`+state+`"`) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the flow run did not become %s:\n%s\n%s", state, out, errOut)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (f *ownerGateE2E) holds(t *testing.T) []map[string]any {
	t.Helper()
	raw, _ := runJSON(t, f.ws, "show", f.id)["holds"].([]any)
	var out []map[string]any
	for _, h := range raw {
		out = append(out, h.(map[string]any))
	}
	return out
}

func (f *ownerGateE2E) openHold(t *testing.T) map[string]any {
	t.Helper()
	var open []map[string]any
	for _, h := range f.holds(t) {
		if h["answered_at"] == nil {
			open = append(open, h)
		}
	}
	if len(open) != 1 {
		t.Fatalf("open holds = %v, want one", open)
	}
	return open[0]
}

func (f *ownerGateE2E) answer(t *testing.T, args ...string) {
	t.Helper()
	runJSON(t, f.ws, append(append([]string{"answer", f.id}, args...), "--relayed", "--session", "sess-e2e", "--quote", "オーナーの発言", "--no-cycle")...)
}

// 正常系: 関門の保留は解くコマンドを示し、対話で伝えた回答（--relayed）を記録すると、次の周が関門を解く。
func TestE2E_OwnerGate_RelayedAnswerResolvesTheGateInTheNextRun(t *testing.T) {
	f := startOwnerGateDelegation(t)
	q, _ := f.openHold(t)["question"].(string)
	for _, want := range []string{"flywheel flow approve --workspace ", "--input <follow-decision|abort>", f.flowRun, "オーナーだけ"} {
		if !strings.Contains(q, want) {
			t.Errorf("the hold question lacks %q:\n%s", want, q)
		}
	}
	if strings.Contains(q, "harness approve") {
		t.Errorf("the hold question points to harness approve:\n%s", q)
	}
	if strings.Contains(flowEvents(t, f.ws, f.flowRun), `"type":"gate_resolved"`) {
		t.Fatal("the gate was resolved before the owner answered")
	}

	f.answer(t, "--option", "o1") // follow-decision
	runJSON(t, f.ws, "run")

	f.waitFlow(t, "succeeded")
	ev := flowEvents(t, f.ws, f.flowRun)
	for _, want := range []string{`"outcome":"follow-decision"`, `"actor":"approve"`, `"channel":"owner-hold"`} {
		if !strings.Contains(ev, want) {
			t.Errorf("the record lacks %s:\n%s", want, ev)
		}
	}
	if n := strings.Count(ev, `"type":"gate_resolved"`); n != 1 {
		t.Errorf("gate_resolved = %d, want 1", n)
	}
}

// 異常系: 選択肢を選んでいない回答では関門は解けず、記録は変わらない。次の周はもう一度オーナーに問う。その保留に
// 選択肢で答えれば解ける。
func TestE2E_OwnerGate_FreeTextAnswerDoesNotResolveAndAsksAgain(t *testing.T) {
	f := startOwnerGateDelegation(t)
	first := f.openHold(t)["hold_id"]
	f.answer(t, "--answer", "あとで確かめる")
	runJSON(t, f.ws, "run")

	if ev := flowEvents(t, f.ws, f.flowRun); strings.Contains(ev, `"type":"gate_resolved"`) {
		t.Fatalf("a free text answer resolved the gate:\n%s", ev)
	}
	second := f.openHold(t)["hold_id"]
	if second == first {
		t.Fatalf("hold = %v, want a new one", second)
	}

	f.answer(t, "--option", "o2") // abort
	runJSON(t, f.ws, "run")
	f.waitFlow(t, "failed")
	if ev := flowEvents(t, f.ws, f.flowRun); !strings.Contains(ev, `"outcome":"abort"`) || !strings.Contains(ev, `"channel":"owner-hold"`) {
		t.Errorf("record:\n%s", ev)
	}
}

// エッジ: オーナーが先に端末の flow approve で解いてから保留へ答えても、関門は 2 回解かれず、次の周は終わりを読む。
func TestE2E_OwnerGate_TerminalApproveThenAnswerIsNotAppliedTwice(t *testing.T) {
	f := startOwnerGateDelegation(t)
	stdout, stderr, shown, code := approveInPTY(t, withoutEnv(f.env, claudeCodeEnvVar), f.flowRun,
		"--workspace", f.ws, "--input", "follow-decision", f.flowRun)
	if code != 0 {
		t.Fatalf("flow approve exit %d\n%s\n%s\n%s", code, stdout, stderr, shown)
	}
	f.waitFlow(t, "succeeded")

	f.answer(t, "--option", "o1")
	runJSON(t, f.ws, "run")

	ev := flowEvents(t, f.ws, f.flowRun)
	if n := strings.Count(ev, `"type":"gate_resolved"`); n != 1 || !strings.Contains(ev, `"channel":"tty"`) || strings.Contains(ev, `"channel":"owner-hold"`) {
		t.Errorf("gate_resolved = %d, want only the terminal one:\n%s", n, ev)
	}
}
