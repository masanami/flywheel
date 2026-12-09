package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// run の始めの home の宣言の控え（declarations/home.json）と、品質検査のステップの照合を、実の git リポジトリ（偽の origin）・
// 組み込みの scripts/（lib/declarations.sh・quality-gate.sh）・一時ディレクトリの HARNESS_HOME_DECLARATIONS_DIR で通す試験。
// 仕様は docs/features/home-declarations.md の S1「共通: run の始めの控えと照合」。

const homeQualityYAML = `schema: harness.workflow/v1
id: home-quality
steps:
  quality:
    kind: command
    run: quality-gate
    with: { base: main }
    output: schemas/quality-gate.json
    outcome_field: result
    on:
      pass: { done: ok }
      fail: { fail: gate_failed }
      undeclared: { fail: undeclared }
`

const homePromotionYAML = `schema: harness.workflow/v1
id: home-promotion
steps:
  promotion:
    kind: command
    run: promotion-gate
    with: { source: pr, base: main, detail: x }
    output: schemas/promotion-gate.json
    outcome_field: result
    on:
      pass: { done: ok }
      fail: { fail: gate_failed }
`

// 偽の quality-check-runner.sh（--test のコマンドを実行して pass/fail を返す）。
const homeFakeRunner = `#!/bin/bash
cmd=""
while [ $# -gt 0 ]; do
  case "$1" in
    --test) cmd="$2"; shift 2 ;;
    *) shift ;;
  esac
done
[ -n "$cmd" ] || { echo '{"result":"error","gates":{}}'; exit 3; }
rc=0
sh -c "$cmd" >&2 || rc=$?
if [ "$rc" -eq 0 ]; then
  echo '{"result":"pass","auto_fix":{},"gates":{"test":{"status":"pass"}}}'
  exit 0
fi
echo '{"result":"fail","auto_fix":{},"gates":{"test":{"status":"fail"}}}'
exit 1
`

type homeFixture struct {
	t                         *testing.T
	root, origin, wt          string
	home, plugin, wfDir, runs string
}

func hgit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func hwrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// copyTree は src の下をそのまま dst へ写す。
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(filepath.Join(dst, rel), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
		if err != nil {
			return err
		}
		defer func() { _ = out.Close() }()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// newHomeFixture は、origin の URL が https://github.com/o/r.git の作業ツリー（実体は偽の bare）と、組み込みの scripts/・schemas/ を
// 写したワークフローの置き場、偽の runner だけのプラグインの scripts/、一時ディレクトリの home の根（HARNESS_HOME_DECLARATIONS_DIR）を作る。
func newHomeFixture(t *testing.T) *homeFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &homeFixture{t: t, root: root}
	f.origin, f.wt = filepath.Join(root, "origin.git"), filepath.Join(root, "wt")
	f.home, f.plugin, f.wfDir, f.runs = filepath.Join(root, "home-decl"), filepath.Join(root, "plugin"), filepath.Join(root, "wf"), filepath.Join(root, "runs")
	hgit(t, root, "init", "-q", "--bare", "-b", "main", f.origin)
	hgit(t, root, "clone", "-q", f.origin, f.wt)
	hwrite(t, filepath.Join(f.wt, "README.md"), "x\n", 0o644)
	hgit(t, f.wt, "add", ".")
	hgit(t, f.wt, "commit", "-q", "-m", "init")
	hgit(t, f.wt, "push", "-q", "origin", "HEAD:main")
	hgit(t, f.wt, "config", "--local", "url."+f.origin+".insteadOf", "https://github.com/o/r.git")
	hgit(t, f.wt, "remote", "set-url", "origin", "https://github.com/o/r.git")
	hwrite(t, filepath.Join(f.plugin, "scripts", "quality-check-runner.sh"), homeFakeRunner, 0o755)
	assets, err := filepath.Abs("../assets/files/workflows")
	if err != nil {
		t.Fatal(err)
	}
	copyTree(t, filepath.Join(assets, "scripts"), filepath.Join(f.wfDir, "scripts"))
	copyTree(t, filepath.Join(assets, "schemas"), filepath.Join(f.wfDir, "schemas"))
	t.Setenv("HOME", root)
	t.Setenv(HomeDeclarationsEnv, f.home)
	t.Setenv(RunDirEnv, "")
	t.Setenv("HARNESS_WORKSPACE_QUALITY_GATE", "")
	return f
}

func (f *homeFixture) homeFile(name string) string { return filepath.Join(f.home, "o", "r", name) }

func (f *homeFixture) writeHome(name, content string) {
	f.t.Helper()
	hwrite(f.t, f.homeFile(name), content, 0o644)
}

// workflow は yaml を置き場へ書いて読み込む。
func (f *homeFixture) workflow(name, yaml string) *workflow.Workflow {
	f.t.Helper()
	p := filepath.Join(f.wfDir, name+".yaml")
	hwrite(f.t, p, yaml, 0o644)
	wf, err := workflow.LoadAndValidate(p, workflow.Options{ScriptsDir: filepath.Join(f.plugin, "scripts")})
	if err != nil {
		f.t.Fatal(err)
	}
	return wf
}

func (f *homeFixture) params(wf *workflow.Workflow) StartParams {
	return StartParams{RunsDir: f.runs, WF: wf, ScriptsDir: filepath.Join(f.plugin, "scripts"), WorkflowDir: f.wfDir, Cwd: f.wt, Origin: "test"}
}

// pin は run ディレクトリの declarations/home.json を読む。
type homePin struct {
	Schema string `json:"schema"`
	Root   string `json:"root"`
	Repo   string `json:"repo"`
	Files  map[string]struct {
		Path   *string `json:"path"`
		SHA256 *string `json:"sha256"`
	} `json:"files"`
}

func readPin(t *testing.T, e *Engine) homePin {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.Run.Dir, "declarations", "home.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p homePin
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return p
}

func pinExists(e *Engine) bool {
	_, err := os.Stat(filepath.Join(e.Run.Dir, "declarations", "home.json"))
	return err == nil
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func noRunStarted(t *testing.T, f *homeFixture) {
	t.Helper()
	entries, err := os.ReadDir(f.runs)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("a run directory was left behind: %v", entries)
	}
}

func wantPinError(t *testing.T, err error) *HomeDeclarationsError {
	t.Helper()
	var he *HomeDeclarationsError
	if !errors.As(err, &he) {
		t.Fatalf("Start error = %v, want *HomeDeclarationsError", err)
	}
	return he
}

// loop は Engine を進めて終端の状態を返す。
func (f *homeFixture) loop(e *Engine) *runstate.State {
	f.t.Helper()
	e.KillGrace, e.PollInterval = time.Second, 20*time.Millisecond
	st, err := e.Loop(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func firstStepError(t *testing.T, st *runstate.State) string {
	t.Helper()
	x := st.Unit(MainUnit).Rounds[0].Steps[0]
	if x.Outcome != "step_error" || st.Status != runstate.StatusFailed {
		t.Fatalf("status = %s (%s); step = %+v; want a step_error", st.Status, st.Reason, x)
	}
	return x.Error
}

// AC-875d92c7: 品質検査のステップを持つ run を（ワークスペースの品質検査の対象でないリポジトリで）始めると、最初のステップが動く前に、
// declarations/home.json（schema harness.home-declarations/v1。3 つの宣言の絶対パスと sha256、無い宣言は null）ができる。
func TestStartPinsHomeDeclarationsForQualityGate(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e, err := Start(f.params(f.workflow("home-quality", homeQualityYAML)))
	if err != nil {
		t.Fatal(err)
	}
	// Loop の前（最初のステップの子が動く前）に在る。
	st, _, err := e.Run.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Unit(MainUnit).Rounds[0].Steps) != 0 {
		t.Fatalf("a step already ran: %+v", st.Unit(MainUnit).Rounds[0].Steps)
	}
	pin := readPin(t, e)
	if pin.Schema != "harness.home-declarations/v1" || pin.Root != f.home || pin.Repo != "o/r" {
		t.Fatalf("pin = %+v", pin)
	}
	q := pin.Files["quality-gate.json"]
	if q.Path == nil || *q.Path != f.homeFile("quality-gate.json") || !filepath.IsAbs(*q.Path) || q.SHA256 == nil || *q.SHA256 != sha(`{"test":"true"}`) {
		t.Fatalf("quality-gate.json entry = %+v", q)
	}
	for _, name := range []string{"ci.json", "promotion-gate.json"} {
		got, ok := pin.Files[name]
		if !ok || got.SHA256 != nil {
			t.Fatalf("%s entry = %+v (present %v), want a null sha256", name, got, ok)
		}
	}
}

// AC-d4cb5cce: 品質検査のステップが無く、上げる前の検査（promotion-gate）のステップを持つ run でも、declarations/home.json ができる。
func TestStartPinsHomeDeclarationsForPromotionGateOnly(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	wf := f.workflow("home-promotion", homePromotionYAML)
	for _, s := range wf.Steps {
		if s.Run == "quality-gate" {
			t.Fatal("the fixture workflow must not have a quality-gate step")
		}
	}
	e, err := Start(f.params(wf))
	if err != nil {
		t.Fatal(err)
	}
	if pin := readPin(t, e); pin.Schema != "harness.home-declarations/v1" || pin.Files["quality-gate.json"].SHA256 == nil {
		t.Fatalf("pin = %+v", pin)
	}
}

// emitWorkflow は品質検査・上げる前の検査のステップを持たない定義（emit）。
func emitWorkflow(t *testing.T) *workflow.Workflow {
	t.Helper()
	wf, err := workflow.LoadAndValidate(testdata(t, "workflows", "emit.yaml"), workflow.Options{ScriptsDir: testdata(t, "scripts")})
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

// AC-25925476: 品質検査も上げる前の検査のステップも持たない定義の run では、declarations/home.json が作られない
// （home の宣言が読めなくても止まらない）。
func TestStartDoesNotPinWithoutGateSteps(t *testing.T) {
	f := newHomeFixture(t)
	hwrite(t, filepath.Join(f.home, "o", "r", "quality-gate.json", "x"), "", 0o644) // 宣言がディレクトリ（読めない）
	p := f.params(emitWorkflow(t))
	p.ScriptsDir, p.WorkflowDir = testdata(t, "scripts"), testdata(t, "workflows")
	e, err := Start(p)
	if err != nil {
		t.Fatalf("a run without gate steps must start even if a home declaration is unreadable: %v", err)
	}
	if pinExists(e) {
		t.Fatal("declarations/home.json was created for a definition without gate steps")
	}
}

func workspaceProfile() *runstate.QualityGateProfile {
	return &runstate.QualityGateProfile{Repository: "o/r", Path: ".flywheel/quality-gates.yaml", SHA256: strings.Repeat("0", 63) + "1",
		Quality: [][]string{{"true"}}, Promotion: [][]string{{"true"}}}
}

// AC-0d2a1b3d: ワークスペースの品質検査が対象のリポジトリ（StartParams.QualityGates が在る）では、品質検査のステップを持つ run でも
// declarations/home.json が作られない。
func TestStartDoesNotPinForWorkspaceQualityGates(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	p := f.params(f.workflow("home-quality", homeQualityYAML))
	p.QualityGates = workspaceProfile()
	e, err := Start(p)
	if err != nil {
		t.Fatal(err)
	}
	if pinExists(e) {
		t.Fatal("declarations/home.json was created for a workspace quality gate run")
	}
}

// AC-8797a6da: ワークスペースの品質検査が対象のリポジトリでは、home に読めない宣言があっても、品質検査のステップを持つ run は始まる。
func TestStartIgnoresUnreadableHomeDeclarationForWorkspaceQualityGates(t *testing.T) {
	f := newHomeFixture(t)
	hwrite(t, filepath.Join(f.homeFile("quality-gate.json"), "x"), "", 0o644)
	p := f.params(f.workflow("home-quality", homeQualityYAML))
	p.QualityGates = workspaceProfile()
	if _, err := Start(p); err != nil {
		t.Fatalf("a workspace quality gate run must start even if a home declaration is unreadable: %v", err)
	}
}

// unreadableHome は home の宣言 name をディレクトリにして（読めない宣言にして）、そのパスを返す。
func (f *homeFixture) unreadableHome(name string) string {
	f.t.Helper()
	hwrite(f.t, filepath.Join(f.homeFile(name), "x"), "", 0o644)
	return f.homeFile(name)
}

// AC-3bd9c9ec・AC-6ec94667: 対象でないリポジトリで home に読めない宣言があると、品質検査のステップを持つ run は始まらずに誤りで終わり、
// 理由にその宣言の絶対パスが含まれる。宛先に宣言が在っても同じ（run の途中で宛先が進むと変わりうるため）。
func TestStartFailsWhenAHomeDeclarationIsUnreadable_QualityGate(t *testing.T) {
	for _, withBase := range []bool{false, true} {
		name := "no declaration at the base"
		if withBase {
			name = "declaration at the base"
		}
		t.Run(name, func(t *testing.T) {
			f := newHomeFixture(t)
			path := f.unreadableHome("quality-gate.json")
			if withBase {
				hwrite(t, filepath.Join(f.wt, ".claude-harness", "quality-gate.json"), `{"test":"true"}`, 0o644)
				hgit(t, f.wt, "add", ".")
				hgit(t, f.wt, "commit", "-q", "-m", "base declaration")
				hgit(t, f.wt, "push", "-q", "origin", "HEAD:main")
			}
			_, err := Start(f.params(f.workflow("home-quality", homeQualityYAML)))
			he := wantPinError(t, err)
			if !strings.Contains(he.Error(), path) || !filepath.IsAbs(path) {
				t.Fatalf("the reason must name the unreadable declaration %s: %v", path, he)
			}
			noRunStarted(t, f)
		})
	}
}

// AC-b63e1d5e: 対象でないリポジトリで home に読めない宣言があると、上げる前の検査のステップを持つ run も始まらずに誤りで終わる。
func TestStartFailsWhenAHomeDeclarationIsUnreadable_PromotionGate(t *testing.T) {
	f := newHomeFixture(t)
	path := f.unreadableHome("quality-gate.json")
	_, err := Start(f.params(f.workflow("home-promotion", homePromotionYAML)))
	if he := wantPinError(t, err); !strings.Contains(he.Error(), path) {
		t.Fatalf("the reason must name %s: %v", path, he)
	}
	noRunStarted(t, f)
}

// AC-08ae05e8・AC-d4ec1841・AC-a6baac29: HARNESS_HOME_DECLARATIONS_DIR が絶対パスでないと、対象でないリポジトリで、品質検査のステップを持つ run も
// 上げる前の検査のステップを持つ run も始まらずに誤りで終わり、理由に HARNESS_HOME_DECLARATIONS_DIR が絶対パスでないことが含まれる。
func TestStartFailsWhenTheHomeRootIsNotAbsolute(t *testing.T) {
	for name, yaml := range map[string]string{"home-quality": homeQualityYAML, "home-promotion": homePromotionYAML} {
		t.Run(name, func(t *testing.T) {
			f := newHomeFixture(t)
			t.Setenv(HomeDeclarationsEnv, "relative/home")
			_, err := Start(f.params(f.workflow(name, yaml)))
			he := wantPinError(t, err)
			if !strings.Contains(he.Error(), HomeDeclarationsEnv) || !strings.Contains(he.Error(), "absolute path") {
				t.Fatalf("the reason must say that %s is not an absolute path: %v", HomeDeclarationsEnv, he)
			}
			noRunStarted(t, f)
		})
	}
}

// start は Start を通して、home の宣言を変えるための準備を済ませた Engine を返す。
func (f *homeFixture) start() *Engine {
	f.t.Helper()
	e, err := Start(f.params(f.workflow("home-quality", homeQualityYAML)))
	if err != nil {
		f.t.Fatal(err)
	}
	return e
}

// 対照: home を変えなければ、品質検査のステップは home の宣言で回って pass し、記録の declaration が source: home になる。
func TestQualityGateStepUsesTheHomeDeclarationWhenUnchanged(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e := f.start()
	st := f.loop(e)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	var out struct {
		Declaration struct{ Source, Path, SHA256 string }
	}
	if err := json.Unmarshal(st.Unit(MainUnit).Outputs["quality"], &out); err != nil {
		t.Fatal(err)
	}
	if out.Declaration.Source != "home" || out.Declaration.Path != f.homeFile("quality-gate.json") || out.Declaration.SHA256 != sha(`{"test":"true"}`) {
		t.Fatalf("declaration = %+v", out.Declaration)
	}
}

// AC-d5e14504: run を始めた後に home の quality-gate.json の中身を変えると、次の品質検査のステップは宣言を使わずに step_error で止まり、
// 理由に「run の途中で home の宣言が変わった」旨が残る。
func TestQualityGateStepStopsWhenTheHomeDeclarationChanged(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e := f.start()
	f.writeHome("quality-gate.json", `{"test":"false"}`) // 中身が違えば、どちらの向きでも止まる
	assertStoppedForChangedDeclaration(t, f, e)
}

// AC-66eb8c7a: run を始めたときに home に無かった quality-gate.json を run の途中で置くと、次の品質検査のステップは step_error で止まる。
func TestQualityGateStepStopsWhenAHomeDeclarationAppeared(t *testing.T) {
	f := newHomeFixture(t)
	e := f.start()
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	assertStoppedForChangedDeclaration(t, f, e)
}

// AC-5709e50a: run を始めたときに home に在った quality-gate.json を run の途中で消すと、次の品質検査のステップは step_error で止まる。
func TestQualityGateStepStopsWhenAHomeDeclarationWasRemoved(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e := f.start()
	if err := os.Remove(f.homeFile("quality-gate.json")); err != nil {
		t.Fatal(err)
	}
	assertStoppedForChangedDeclaration(t, f, e)
}

func assertStoppedForChangedDeclaration(t *testing.T, f *homeFixture, e *Engine) {
	t.Helper()
	msg := firstStepError(t, f.loop(e))
	if !strings.Contains(msg, "changed during the run") {
		t.Fatalf("the step error must say that the home declaration changed during the run: %q", msg)
	}
	st, _, err := e.Run.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.Unit(MainUnit).Outputs["quality"] != nil {
		t.Fatal("a stopped step must not leave an output that carries the changed declaration's result")
	}
}

// AC-fe2ebcf5: declarations/home.json の無い run（前の版で始めた run）を再開すると、最初に home を見た品質検査のステップが控えを作り、
// そのステップは home の宣言で回る。
func TestQualityGateStepCreatesThePinWhenTheRunHasNone(t *testing.T) {
	f := newHomeFixture(t)
	f.writeHome("quality-gate.json", `{"test":"true"}`)
	e := f.start()
	if err := os.RemoveAll(filepath.Join(e.Run.Dir, "declarations")); err != nil { // 前の版で始めた run は控えを持たない
		t.Fatal(err)
	}
	// 再開する側（別の Engine）が、記録から run を開き直して進める。
	run, err := runstate.Open(f.runs, e.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	resumed := &Engine{WF: e.WF, Run: run, ScriptsDir: e.ScriptsDir, Cwd: e.Cwd}
	st := f.loop(resumed)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	pin := readPin(t, resumed)
	if q := pin.Files["quality-gate.json"]; q.SHA256 == nil || *q.SHA256 != sha(`{"test":"true"}`) {
		t.Fatalf("the step must have created the pin from the home declaration: %+v", pin)
	}
	var out struct{ Declaration struct{ Source string } }
	if err := json.Unmarshal(st.Unit(MainUnit).Outputs["quality"], &out); err != nil || out.Declaration.Source != "home" {
		t.Fatalf("the step must run with the home declaration: %s (%v)", st.Unit(MainUnit).Outputs["quality"], err)
	}
}
