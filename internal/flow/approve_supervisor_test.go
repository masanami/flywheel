package flow

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// heavyDeviationRun は、同梱の impl-heavy の実装が逸脱を返して design-deviation の関門で待つ実行を作る（deviationRun が始める ticket は、
// 試験の間だけ重ねた引退した定義の写しで、delegate_inputs を持たない）。続き（修正・レビュー・コミット）の応答も用意する。
func heavyDeviationRun(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementDeviationV2("範囲を超える"), fixPass(), reviewCleanV2(), commitOK())
	id := f.startV2()
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "approve" {
		t.Fatalf("state %s (%s), want waiting at the approve gate", w.State, w.Summary)
	}
	return f, id
}

// supervisorOpts は ApproveBySupervisorAction へ渡す起動の設定。
func supervisorOpts(id string) ApproveOptions {
	return ApproveOptions{ID: id, PermissionMode: "auto", DelegatedRun: "R-9"}
}

// design-deviation で待つ run の契約の JSON は、requested_action.delegate_inputs に [follow-decision] を持ち、kind・resolvable_by は人あてのまま
// （AC-61567eec・b63ab58f）。
func TestDeviationWaitDeclaresTheDelegatedInput(t *testing.T) {
	t.Parallel()
	f, id := heavyDeviationRun(t)
	ra := f.status(id).RequestedAction
	if ra == nil || len(ra.DelegateInputs) != 1 || ra.DelegateInputs[0] != "follow-decision" {
		t.Fatalf("requested_action = %+v, want delegate_inputs [follow-decision]", ra)
	}
	if ra.Kind != "approve" || ra.ResolvableBy != "terminal" || ra.Decider != "human" {
		t.Errorf("requested_action = %+v, want kind approve, decider human and resolvable_by terminal unchanged", ra)
	}
}

// 定義が delegate_inputs を書いていないゲート（review-human など）の requested_action は、delegate_inputs の欄ごと持たない（AC-d1842a00）。
func TestGateActionOmitsDelegateInputsWhenTheGateHasNone(t *testing.T) {
	t.Parallel()
	w := waitingView{Unit: "main", Gate: "review-human", Type: "input", Decider: "human", RequestedAction: "decide", Inputs: []string{"respond", "abort"}, RequiresTTY: true}
	b, err := json.Marshal(gateAction("run-1", w))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "delegate_inputs") || !strings.Contains(string(b), `"resolvable_by":"terminal"`) {
		t.Errorf("requested_action = %s, want no delegate_inputs key and resolvable_by terminal", b)
	}
	w.DelegateInputs = []string{"respond"}
	b, _ = json.Marshal(gateAction("run-1", w))
	if !strings.Contains(string(b), `"delegate_inputs":["respond"]`) {
		t.Errorf("requested_action = %s, want the delegate_inputs key", b)
	}
}

// SV の答えは、定義が任せた入力に限り、人あての関門を解く。経路は supervisor、添え書きは SV の文、続きは修正のステップ（fix）。
// AC-f25b2e35・922aaf62・f7b95e7a
func TestSupervisorActionResolvesTheDeviationGate(t *testing.T) {
	t.Parallel()
	f, id := heavyDeviationRun(t)
	env, out, errb := f.env()
	code := ApproveBySupervisorAction(env, supervisorOpts(id), &SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "案 A で進める", RecordedAt: time.Now()}, "")
	if code != ExitOK {
		t.Fatalf("code = %d\n%s", code, errb)
	}
	d := decodeDoc(t, out.String())
	if d.GateResolved == nil || !*d.GateResolved {
		t.Fatalf("gate_resolved = %v, want true", d.GateResolved)
	}
	f.reviewWait(id)
	r := f.load(id).Unit(mainUnit).Gates[0].Resolution
	if r == nil || r.Actor != "approve" || r.Channel != "supervisor" || r.Outcome != "follow-decision" || r.Note != "案 A で進める" || r.User != "supervisor_action:7" {
		t.Fatalf("resolution = %+v", r)
	}
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "implement:deviation→design-deviation", "design-deviation:follow-decision→fix")
	if got := f.callStdin(3); !strings.Contains(got, "案 A で進める") {
		t.Errorf("fix was not given the supervisor's note:\n%s", got)
	}
}

// 解けない答えは、状態を変えず、gate_resolved: false の契約の JSON を出して 0 で終わる。
// 答えが任せた入力でない（AC-af79ff15）・記録より後に開いた関門（AC-651b009c）・ストアの読み取りが断った（在らない ID・手が answer でない・pending でない・
// 別の run の待ち・モードの変化。AC-6934e158・5f259b56・6b514036・211efe24・4a01cd40）。
func TestSupervisorActionRefusesWithoutChangingTheRun(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		ans     *SupervisorGateAnswer
		refusal string
		want    string
	}{
		{"an input that is not delegated", &SupervisorGateAnswer{ActionID: "7", Input: "abort", Note: "止める", RecordedAt: time.Now()}, "", "does not delegate input"},
		{"an input the gate does not have", &SupervisorGateAnswer{ActionID: "7", Input: "nope", Note: "x", RecordedAt: time.Now()}, "", "does not accept"},
		{"a gate opened after the record", &SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "進める", RecordedAt: time.Now().Add(-time.Hour)}, "", "opened after"},
		{"the store refused the record", nil, "core: not found", "core: not found"},
		{"the mode changed", nil, "the autonomy mode is no longer delegated", "no longer delegated"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, id := heavyDeviationRun(t)
			before := f.eventsSize(id)
			env, out, _ := f.env()
			code := ApproveBySupervisorAction(env, supervisorOpts(id), c.ans, c.refusal)
			d := decodeDoc(t, out.String())
			if code != ExitOK || d.State != "waiting" || d.GateResolved == nil || *d.GateResolved || !strings.Contains(d.Summary, c.want) || f.eventsSize(id) != before {
				t.Fatalf("code = %d doc = %+v (events %d → %d), want a refusal containing %q", code, d, before, f.eventsSize(id), c.want)
			}
		})
	}
}

// 関門が先に別の口で解かれていたとき（run が進んでいる）は、答えの記録より後に新しい関門が開くので、解かない（AC-18b31072）。
func TestSupervisorActionDoesNotResolveAGateResolvedFirst(t *testing.T) {
	t.Parallel()
	f, id := heavyDeviationRun(t)
	recorded := time.Now()
	env, _, errb := f.env()
	code, err := Approve(env, ApproveOptions{ID: id, Input: "follow-decision", HasInput: true, Note: "端末から", HasNote: true,
		PermissionMode: "auto", DelegatedRun: "R-9", Confirm: confirmAs("alice")})
	if err != nil || code != ExitOK {
		t.Fatalf("approve = %d, %v\n%s", code, err, errb.String())
	}
	f.reviewWait(id)
	before := f.eventsSize(id)
	env2, out, _ := f.env()
	code = ApproveBySupervisorAction(env2, supervisorOpts(id), &SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "遅れた答え", RecordedAt: recorded}, "")
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.GateResolved == nil || *d.GateResolved || f.eventsSize(id) != before {
		t.Fatalf("code = %d doc = %+v, want a refusal that leaves the run as it was", code, d)
	}
}

// ゲートが delegate_inputs を持たないとき（定義が書いていない・この版より前に開いた関門）は、関門を解かず、状態を変えない（AC-28228dd2）。
func TestSupervisorActionDoesNotResolveAGateWithoutDelegateInputs(t *testing.T) {
	t.Parallel()
	f, id := heavyDeviationRun(t)
	p := filepath.Join(runsDir(f.ws), id, "events.jsonl")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	stripped := strings.ReplaceAll(string(b), `,"delegate_inputs":["follow-decision"]`, "")
	if stripped == string(b) {
		t.Fatal("the opened gate event does not carry delegate_inputs")
	}
	if err := os.WriteFile(p, []byte(stripped), 0o644); err != nil {
		t.Fatal(err)
	}
	before := f.eventsSize(id)
	env, out, _ := f.env()
	code := ApproveBySupervisorAction(env, supervisorOpts(id), &SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "進める", RecordedAt: time.Now()}, "")
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.State != "waiting" || d.GateResolved == nil || *d.GateResolved || !strings.Contains(d.Summary, "does not delegate") || f.eventsSize(id) != before {
		t.Fatalf("code = %d doc = %+v", code, d)
	}
	if d.RequestedAction != nil && len(d.RequestedAction.DelegateInputs) != 0 {
		t.Errorf("requested_action.delegate_inputs = %v, want none for an opened gate without the declaration", d.RequestedAction.DelegateInputs)
	}
}

// 解けるゲートが人あてでない（端末で解くゲートでない）ときは、解かない。
func TestSupervisorActionDoesNotResolveAnAnswerGate(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	before := f.eventsSize(id)
	env, out, _ := f.env()
	code := ApproveBySupervisorAction(env, supervisorOpts(id), &SupervisorGateAnswer{ActionID: "7", Input: "respond", Note: "x", RecordedAt: time.Now()}, "")
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.State != "waiting" || d.GateResolved == nil || *d.GateResolved || f.eventsSize(id) != before {
		t.Fatalf("code = %d doc = %+v", code, d)
	}
}

// 契約の requested_action は、任せる入力を持つ待ちが開いた時刻（gate_opened_at。実行の記録の gate_opened の時刻）を出す。持たないゲートは出さない。
func TestDeviationWaitDeclaresWhenTheGateOpened(t *testing.T) {
	t.Parallel()
	f, id := heavyDeviationRun(t)
	ra := f.status(id).RequestedAction
	g := f.load(id).Unit(mainUnit).Gate
	if ra == nil || g == nil || ra.GateOpenedAt == "" || ra.GateOpenedAt != g.OpenedAt {
		t.Fatalf("requested_action = %+v gate = %+v, want gate_opened_at to be the time the gate opened", ra, g)
	}
	b, _ := json.Marshal(gateAction("run-1", waitingView{Unit: "main", Gate: "review-human", Type: "input", Decider: "human", Inputs: []string{"respond"}, RequiresTTY: true, OpenedAt: "2026-12-15T00:00:00Z"}))
	if strings.Contains(string(b), "gate_opened_at") {
		t.Errorf("requested_action = %s, want no gate_opened_at for a gate that delegates nothing", b)
	}
}

// SV が見た関門（gate_opened_at）と、いま待っている関門が同じときだけ解く。別の関門（同じ名前で開き直した関門を含む）に替わっていたら、解かない。
func TestSupervisorActionResolvesOnlyTheGateTheSupervisorSaw(t *testing.T) {
	t.Parallel()
	f, id := heavyDeviationRun(t)
	opened := f.status(id).RequestedAction.GateOpenedAt
	ans := &SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "進める", RecordedAt: time.Now()}

	before := f.eventsSize(id)
	o := supervisorOpts(id)
	o.GateOpenedAt = "2000-01-01T00:00:00Z"
	env, out, _ := f.env()
	code := ApproveBySupervisorAction(env, o, ans, "")
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.State != "waiting" || d.GateResolved == nil || *d.GateResolved || !strings.Contains(d.Summary, "not the gate the supervisor looked at") || f.eventsSize(id) != before {
		t.Fatalf("code = %d doc = %+v, want a refusal that leaves the run as it was", code, d)
	}

	o.GateOpenedAt = opened
	env2, out2, errb := f.env()
	if code = ApproveBySupervisorAction(env2, o, ans, ""); code != ExitOK {
		t.Fatalf("code = %d\n%s", code, errb)
	}
	if d := decodeDoc(t, out2.String()); d.GateResolved == nil || !*d.GateResolved {
		t.Fatalf("gate_resolved = %v, want true for the gate the supervisor saw", d.GateResolved)
	}
	// 解いた後は切り離した runner が続き（fix・レビュー）を進めて偽の claude を呼ぶので、runner が終わってレビューの待ちに着くまで待ってから
	// 試験を終える（終わった後に偽の claude が calls へ書くと、TempDir の後始末と競合する）。
	f.reviewWait(id)
}

// 関門の解決を記録した後に、続きを切り離せなかったときも、解けたと出し、終了コードは 0（答えが効いたことを呼び出し元が見失わない）。
func TestSupervisorActionReportsResolvedEvenIfTheRunnerCannotBeDetached(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: パッケージの変数（selfExecutable）を差し替える。
	f, id := heavyDeviationRun(t)
	oldExe := selfExecutable
	selfExecutable = func() (string, error) { return "", errors.New("no executable") }
	t.Cleanup(func() { selfExecutable = oldExe })
	env, out, _ := f.env()
	code := ApproveBySupervisorAction(env, supervisorOpts(id), &SupervisorGateAnswer{ActionID: "7", Input: "follow-decision", Note: "進める", RecordedAt: time.Now()}, "")
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.GateResolved == nil || !*d.GateResolved {
		t.Fatalf("code = %d doc = %+v, want gate_resolved true with exit 0", code, d)
	}
	g := f.load(id).Unit(mainUnit).Gates
	if len(g) == 0 || g[0].Resolution == nil || g[0].Resolution.Channel != "supervisor" {
		t.Fatalf("gates = %+v, want the gate resolved over the supervisor channel", g)
	}
}
