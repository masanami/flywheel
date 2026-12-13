package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// run: repo-quality-gate（プラグインに頼らない品質ゲート。ticket-v2 の quality）のステップを、quality-gate と同じ扱いにする試験。
// home の宣言の控え（declarations/home.json）と、ワークスペースの品質検査のリスト（HARNESS_WORKSPACE_QUALITY_GATE）の受け渡し。
// システムの scripts/（lib/ の写しを含む）・実の git リポジトリ（偽の origin）・一時ディレクトリの HARNESS_HOME_DECLARATIONS_DIR で通す。
// 偽のプラグインの runner（homeFakeRunner）は、使われれば出力の gates に lint・typecheck が無いことで分かる（写しの runner は 3 つのゲートすべてを出す）。

var repoQualityYAML = strings.Replace(strings.Replace(homeQualityYAML, "id: home-quality", "id: repo-quality", 1), "run: quality-gate", "run: repo-quality-gate", 1)

// AC-e5aaa668: run が repo-quality-gate のステップを持つ定義の実行は、最初のステップの前に、home の宣言の控え（declarations/home.json）を作る。
func TestStartPinsHomeDeclarationsForRepoQualityGate(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	wf := f.workflow("repo-quality", repoQualityYAML)
	if wf.Step("quality").Run != "repo-quality-gate" {
		t.Fatalf("the fixture step runs %q", wf.Step("quality").Run)
	}
	e, err := Start(f.params(wf))
	if err != nil {
		t.Fatal(err)
	}
	st, _, err := e.Run.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Unit(MainUnit).Rounds[0].Steps) != 0 {
		t.Fatalf("a step already ran: %+v", st.Unit(MainUnit).Rounds[0].Steps)
	}
	pin := readPin(t, e)
	q := pin.Files["quality-gate.json"]
	if pin.Schema != "harness.home-declarations/v1" || pin.Repo != "o/r" || q.Path == nil || *q.Path != f.homeFile("quality-gate.json") || q.SHA256 == nil || *q.SHA256 != sha(`{"test":"true"}`) {
		t.Fatalf("pin = %+v", pin)
	}
}

// 控えを作れない（home の宣言が読めない）run は、repo-quality-gate のステップを持つ定義でも始まらずに誤りで終わる（quality-gate と同じ fail-closed）。
func TestStartFailsWhenAHomeDeclarationIsUnreadable_RepoQualityGate(t *testing.T) {
	f := newHomeFixture(t)
	path := f.unreadableHome("quality-gate.json")
	_, err := Start(f.params(f.workflow("repo-quality", repoQualityYAML)))
	if he := wantPinError(t, err); !strings.Contains(he.Error(), path) {
		t.Fatalf("the reason must name %s: %v", path, he)
	}
	noRunStarted(t, f)
}

// ワークスペースの品質検査が対象のリポジトリ（StartParams.QualityGates が在る）では、repo-quality-gate のステップを持つ run でも控えは作られない（quality-gate と同じ）。
func TestStartDoesNotPinForWorkspaceQualityGates_RepoQualityGate(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	p := f.params(f.workflow("repo-quality", repoQualityYAML))
	p.QualityGates = workspaceProfile()
	e, err := Start(p)
	if err != nil {
		t.Fatal(err)
	}
	if pinExists(e) {
		t.Fatal("declarations/home.json was created for a workspace quality gate run")
	}
}

type repoQualityOutput struct {
	Result      string
	Declaration struct{ Source, Ref, Path, SHA256 string }
	Gates       *struct {
		Gates map[string]struct{ Status string }
	}
}

func repoQualityOutputOf(t *testing.T, st *runstate.State) repoQualityOutput {
	t.Helper()
	var out repoQualityOutput
	raw := st.Unit(MainUnit).Outputs["quality"]
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return out
}

// repo-quality-gate のステップは、偽のプラグインの runner ではなく資材の写しの runner で回り（HARNESS_SCRIPTS_DIR を読まない）、
// 宣言は home から読む（宛先に無いとき）。home を変えなければ pass し、記録の declaration が source: home になる。
func TestRepoQualityGateStepRunsTheBundledRunnerWithTheHomeDeclaration(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e, err := Start(f.params(f.workflow("repo-quality", repoQualityYAML)))
	if err != nil {
		t.Fatal(err)
	}
	st := f.loop(e)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	out := repoQualityOutputOf(t, st)
	if out.Result != "pass" || out.Declaration.Source != "home" || out.Declaration.Path != f.homeFile("quality-gate.json") {
		t.Fatalf("output = %+v", out)
	}
	if out.Gates == nil || out.Gates.Gates["lint"].Status != "skip" || out.Gates.Gates["test"].Status != "pass" {
		t.Fatalf("the bundled runner was not used (gates = %+v)", out.Gates)
	}
}

// home の宣言が run の始めから変わると、repo-quality-gate のステップも宣言を使わずに step_error で止まる（quality-gate と同じ照合）。
func TestRepoQualityGateStepStopsWhenTheHomeDeclarationChanged(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e, err := Start(f.params(f.workflow("repo-quality", repoQualityYAML)))
	if err != nil {
		t.Fatal(err)
	}
	f.writeHome("quality-gate.json", `{"test":"false"}`)
	assertStoppedForChangedDeclaration(t, f, e)
}

// AC-9f8379a3: ワークスペースの品質検査のリスト（StartParams.QualityGates）が在る run では、repo-quality-gate のステップへ環境変数
// HARNESS_WORKSPACE_QUALITY_GATE でそのリストが渡り、ステップはリストで検査して、記録の declaration.source は workspace になる。
// home に宣言があっても（読めなくても）使わない。
func TestRepoQualityGateStepRunsTheWorkspaceListAndRecordsSourceWorkspace(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"false"}`)
	p := f.params(f.workflow("repo-quality", repoQualityYAML))
	p.QualityGates = workspaceProfile()
	e, err := Start(p)
	if err != nil {
		t.Fatal(err)
	}
	st := f.loop(e)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	out := repoQualityOutputOf(t, st)
	if out.Result != "pass" || out.Declaration.Source != "workspace" || out.Declaration.Ref != "workspace:o/r" || out.Declaration.Path != ".flywheel/quality-gates.yaml" {
		t.Fatalf("output = %+v", out)
	}
}

// RunsQualityGateScript は、ワークスペースの品質検査を読むシステムのスクリプト（quality-gate・promotion-gate・repo-quality-gate）だけを真にする。
// ci-wait-pr・pr-ci-wait など、品質検査のリストを使わないスクリプトには渡さない。
func TestRunsQualityGateScriptIsOnlyTheQualityGateScripts(t *testing.T) {
	for run, want := range map[string]bool{
		"quality-gate": true, "promotion-gate": true, "repo-quality-gate": true,
		"ci-wait-pr": false, "pr-ci-wait": false, "linux-ci": false, "head-check": false, "resolve-ticket": false, "workspace-quality-gate": false, "": false,
	} {
		if got := RunsQualityGateScript(run); got != want {
			t.Errorf("RunsQualityGateScript(%q) = %v, want %v", run, got, want)
		}
	}
}
