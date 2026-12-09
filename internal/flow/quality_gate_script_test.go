package flow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// scripts/quality-gate.sh と scripts/lib/declarations.sh を、実際の git（bare の origin と作業ツリー）と偽の runner で直接動かす試験。
// 宣言を 宛先（origin/<base>）→ 利用者の home の順に読むこと（docs/features/home-declarations.md の S1 のうち、スクリプトの層）を固定する。
// lib の試験は、写す元の claude-harness の plugin/scripts/tests/test-declarations.sh と同じ観点の入力を使う。

const qgWorkspaceProfile = `{"repository":"o/r","path":".flywheel/quality-gates.yaml","sha256":"` +
	"0000000000000000000000000000000000000000000000000000000000000001" + `","quality":[["true"]],"promotion":[["true"]]}`

// 偽の quality-check-runner.sh。--test のコマンドを sh で実行し、runner と同じ形（stderr の区間・stdout の JSON・終了コード）で返す。
const qgFakeRunner = `#!/bin/bash
cmd=""
while [ $# -gt 0 ]; do
  case "$1" in
    --test) cmd="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -z "$cmd" ]; then
  echo '{"result":"error","gates":{}}'
  exit 3
fi
echo "--- test: $cmd ---" >&2
rc=0
sh -c "$cmd" >&2 || rc=$?
echo "--- test exit: $rc ---" >&2
if [ "$rc" -eq 0 ]; then
  echo '{"result":"pass","auto_fix":{},"gates":{"test":{"status":"pass"}}}'
  exit 0
fi
echo '{"result":"fail","auto_fix":{},"gates":{"test":{"status":"fail"}}}'
exit 1
`

type qgRepo struct {
	t                  *testing.T
	root, origin, wt   string
	plugin, home, runs string
	scripts, lib       string
	schema             *workflow.OutputSchema
	homeEnvSet         bool
}

// newQGRepo は、origin（bare）と作業ツリー wt（main の先頭）を作り、origin の URL を https://github.com/o/r.git にする
// （実体は insteadOf で bare へ向ける）。宛先 main の宣言は writeBase で足す。
func newQGRepo(t *testing.T) *qgRepo {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &qgRepo{t: t, root: root, homeEnvSet: true}
	r.origin, r.wt = filepath.Join(root, "origin.git"), filepath.Join(root, "wt")
	r.plugin, r.home, r.runs = filepath.Join(root, "plugin"), filepath.Join(root, "home-decl"), filepath.Join(root, "runs")
	r.scripts = abs(t, "assets/files/workflows/scripts")
	r.lib = filepath.Join(r.scripts, "lib", "declarations.sh")
	sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/quality-gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	r.schema = sc
	git(t, root, "init", "-q", "--bare", "-b", "main", r.origin)
	git(t, root, "clone", "-q", r.origin, r.wt)
	writeFile(t, filepath.Join(r.wt, "README.md"), "x\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "init")
	git(t, r.wt, "push", "-q", "origin", "HEAD:main")
	r.setOrigin("https://github.com/o/r.git")
	writeFile(t, filepath.Join(r.plugin, "scripts", "quality-check-runner.sh"), qgFakeRunner, 0o755)
	return r
}

// setOrigin は origin の URL を url にする。ローカルのパス以外は insteadOf で実体の bare へ向ける（fetch が通るように）。
func (r *qgRepo) setOrigin(url string) {
	r.t.Helper()
	if url == "" {
		url = r.origin
	}
	// 前の insteadOf を外す（無ければ git は非 0 で終わるので、結果は見ない）。
	unset := exec.Command("git", "config", "--local", "--unset-all", "url."+r.origin+".insteadOf")
	unset.Dir = r.wt
	_ = unset.Run()
	if url != r.origin {
		git(r.t, r.wt, "config", "--local", "url."+r.origin+".insteadOf", url)
	}
	git(r.t, r.wt, "remote", "set-url", "origin", url)
}

// writeBase は宛先 main の .claude-harness/<name> を足して push する。
func (r *qgRepo) writeBase(name, content string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.wt, ".claude-harness", name), content, 0o644)
	git(r.t, r.wt, "add", ".")
	git(r.t, r.wt, "commit", "-q", "-m", "add "+name)
	git(r.t, r.wt, "push", "-q", "origin", "HEAD:main")
}

// homePath は home の宣言の置き場（HARNESS_HOME_DECLARATIONS_DIR の下の o/r）。
func (r *qgRepo) homePath(name string) string { return filepath.Join(r.home, "o", "r", name) }

func (r *qgRepo) writeHome(name, content string) string {
	r.t.Helper()
	p := r.homePath(name)
	writeFile(r.t, p, content, 0o644)
	return p
}

func (r *qgRepo) env(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "HARNESS_HOME_DECLARATIONS_DIR", "HARNESS_RUN_DIR", "HARNESS_WORKSPACE_QUALITY_GATE", "HARNESS_SCRIPTS_DIR", "HOME", "TMPDIR":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, gitIdentity...)
	env = append(env, "HOME="+r.root, "HARNESS_SCRIPTS_DIR="+filepath.Join(r.plugin, "scripts"))
	if r.homeEnvSet {
		env = append(env, "HARNESS_HOME_DECLARATIONS_DIR="+r.home)
	}
	return append(env, extra...)
}

type qgDoc struct {
	Result      string `json:"result"`
	CommitSHA   string `json:"commit_sha"`
	Base        string `json:"base"`
	Declaration struct {
		Source string `json:"source"`
		Path   string `json:"path"`
		Ref    string `json:"ref"`
		Commit string `json:"commit"`
		SHA256 string `json:"sha256"`
	} `json:"declaration"`
	FailureExcerpt string `json:"failure_excerpt"`
	Message        string `json:"message"`
}

type qgResult struct {
	out, errOut string
	code        int
	doc         qgDoc
}

func runCmd(cmd *exec.Cmd) (string, string, int) {
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			panic(err)
		}
		code = ee.ExitCode()
	}
	return out.String(), errb.String(), code
}

// runQG は quality-gate.sh --base main を作業ツリーで動かす。exit 0 のときは stdout の JSON をスキーマで検証する。
func (r *qgRepo) runQG(extra ...string) qgResult {
	r.t.Helper()
	cmd := exec.Command("bash", filepath.Join(r.scripts, "quality-gate.sh"), "--base", "main")
	cmd.Dir = r.wt
	cmd.Env = r.env(extra...)
	res := qgResult{}
	res.out, res.errOut, res.code = runCmd(cmd)
	if res.code == 0 {
		if err := json.Unmarshal([]byte(res.out), &res.doc); err != nil {
			r.t.Fatalf("stdout is not JSON: %v\n%s\nstderr: %s", err, res.out, res.errOut)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(res.out))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := r.schema.Validate(v); err != nil {
			r.t.Fatalf("output does not match schemas/quality-gate.json: %v\n%s", err, res.out)
		}
	}
	return res
}

func fileSHA(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// AC-365df8fc: 宛先にも ワークスペースの品質検査にも宣言が無く、home に通るゲートを置くと pass。
func TestQualityGateHomeDeclarationPasses(t *testing.T) {
	r := newQGRepo(t)
	r.writeHome("quality-gate.json", `{"test": "true"}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstdout %s\nstderr %s", res.code, res.doc, res.out, res.errOut)
	}
}

// AC-d1163464: 同じ条件で home の宣言のゲートが落ちると fail。failure_excerpt に落ちたゲートの出力が載る。
func TestQualityGateHomeDeclarationFailsWithExcerpt(t *testing.T) {
	r := newQGRepo(t)
	r.writeHome("quality-gate.json", `{"test": "echo gate-output-from-home; false"}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "fail" || !strings.Contains(res.doc.FailureExcerpt, "gate-output-from-home") {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-6ec2040c: HARNESS_HOME_DECLARATIONS_DIR が無いと、$HOME/.claude-harness/repos/<owner>/<repo>/quality-gate.json から読む。
func TestQualityGateHomeRootDefaultsUnderHOME(t *testing.T) {
	r := newQGRepo(t)
	r.homeEnvSet = false
	p := filepath.Join(r.root, ".claude-harness", "repos", "o", "r", "quality-gate.json")
	writeFile(t, p, `{"test": "true"}`+"\n", 0o644)
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" || res.doc.Declaration.Source != "home" || res.doc.Declaration.Path != p {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-02c2cb9c: <owner>/<repo> は origin の URL から求める。https の形と scp の形で同じ home の宣言が読まれる。
func TestQualityGateRepoSlugFromHTTPSAndSCPForms(t *testing.T) {
	for _, url := range []string{"https://github.com/o/r.git", "git@github.com:o/r.git"} {
		t.Run(url, func(t *testing.T) {
			r := newQGRepo(t)
			r.setOrigin(url)
			p := r.writeHome("quality-gate.json", `{"test": "true"}`+"\n")
			res := r.runQG()
			if res.code != 0 || res.doc.Result != "pass" || res.doc.Declaration.Source != "home" || res.doc.Declaration.Path != p {
				t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
			}
		})
	}
}

// AC-1e9e869f: origin がローカルのパスのリポジトリでは home を見ず、宛先に宣言が無ければ undeclared。
func TestQualityGateLocalPathOriginDoesNotReadHome(t *testing.T) {
	r := newQGRepo(t)
	r.setOrigin("")
	// どの <owner>/<repo> に当たっても拾わないよう、home の根の下のあらゆる置き場に宣言を置く。
	for _, slug := range []string{"o/r", "origin.git", filepath.Base(r.root) + "/origin.git", "repo"} {
		writeFile(t, filepath.Join(r.home, slug, "quality-gate.json"), `{"test": "true"}`+"\n", 0o644)
	}
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "undeclared" || res.doc.Declaration.Source != "none" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-3a0ce775: 宛先と home の両方に宣言があると、宛先の宣言が使われ、declaration.source が base になる。
func TestQualityGatePrefersTheBaseDeclarationOverHome(t *testing.T) {
	r := newQGRepo(t)
	r.writeBase("quality-gate.json", `{"test": "echo from-base"}`+"\n")
	r.writeHome("quality-gate.json", `{"test": "echo from-home; false"}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" || res.doc.Declaration.Source != "base" || res.doc.Declaration.Path != ".claude-harness/quality-gate.json" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if strings.Contains(res.errOut, "from-home") {
		t.Fatalf("the home declaration ran:\n%s", res.errOut)
	}
}

// AC-8e43e40e: 宛先に宣言があり home の宣言が壊れた JSON でも、宛先の宣言で回り、home を理由に止まらない。
func TestQualityGateBrokenHomeDeclarationDoesNotStopWhenBaseHasOne(t *testing.T) {
	r := newQGRepo(t)
	r.writeBase("quality-gate.json", `{"test": "true"}`+"\n")
	r.writeHome("quality-gate.json", `{not json`)
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" || res.doc.Declaration.Source != "base" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-d97d402b: 宛先にも home にも宣言が無いと undeclared。message に home の置き場と「home に置いて新しい run を始める」旨が載る。
func TestQualityGateUndeclaredMessageNamesHomeLocation(t *testing.T) {
	r := newQGRepo(t)
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "undeclared" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	for _, want := range []string{r.homePath("quality-gate.json"), "に置いて新しい run を始める", "home", "宛先"} {
		if !strings.Contains(res.doc.Message, want) {
			t.Errorf("message does not contain %q:\n%s", want, res.doc.Message)
		}
	}
}

// AC-c3fcfed5: home から読んだとき、declaration は source home・path は home の宣言の絶対パス・sha256 は home の宣言の sha256。
// ref と commit は宛先の版のまま。
func TestQualityGateRecordsTheHomeDeclaration(t *testing.T) {
	r := newQGRepo(t)
	p := r.writeHome("quality-gate.json", `{"test": "true"}`+"\n")
	res := r.runQG()
	d := res.doc.Declaration
	if res.code != 0 || res.doc.Result != "pass" || d.Source != "home" || d.Path != p || !filepath.IsAbs(d.Path) || d.SHA256 != fileSHA(t, p) {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if d.Ref != "origin/main" || d.Commit != git(t, r.wt, "rev-parse", "origin/main") {
		t.Fatalf("ref/commit should stay the base's: %+v", d)
	}
}

// AC-b4c12e00: どちらにも無いとき、declaration.source は none で sha256 は空文字。path はリポジトリの中のパス。
func TestQualityGateRecordsSourceNoneWhenNeitherHasOne(t *testing.T) {
	r := newQGRepo(t)
	res := r.runQG()
	d := res.doc.Declaration
	if res.code != 0 || res.doc.Result != "undeclared" || d.Source != "none" || d.SHA256 != "" || d.Path != ".claude-harness/quality-gate.json" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-673df454: ワークスペースの品質検査が対象なら、宛先と home に宣言があってもそちらで回り、declaration.source は workspace。
func TestQualityGateWorkspaceGateWinsAndRecordsSourceWorkspace(t *testing.T) {
	r := newQGRepo(t)
	r.writeBase("quality-gate.json", `{"test": "echo from-base; false"}`+"\n")
	r.writeHome("quality-gate.json", `{"test": "echo from-home; false"}`+"\n")
	res := r.runQG("HARNESS_WORKSPACE_QUALITY_GATE=" + qgWorkspaceProfile)
	d := res.doc.Declaration
	if res.code != 0 || res.doc.Result != "pass" || d.Source != "workspace" || d.Ref != "workspace:o/r" || d.Path != ".flywheel/quality-gates.yaml" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

func validateQG(t *testing.T, sc *workflow.OutputSchema, doc map[string]any) error {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return sc.Validate(v)
}

func qgSchemaDoc(declaration map[string]any) map[string]any {
	return map[string]any{
		"result": "pass", "commit_sha": "c", "base": "main", "declaration": declaration,
		"gates": nil, "failure_excerpt": "", "message": "",
	}
}

func qgDeclaration(source any) map[string]any {
	d := map[string]any{"path": ".claude-harness/quality-gate.json", "ref": "origin/main", "commit": "c", "sha256": ""}
	if source != nil {
		d["source"] = source
	}
	return d
}

// AC-3578bfa5: スキーマは declaration に source が無い出力を拒む。
func TestQualityGateSchemaRejectsMissingSource(t *testing.T) {
	sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/quality-gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateQG(t, sc, qgSchemaDoc(qgDeclaration("base"))); err != nil {
		t.Fatalf("a document with source must be accepted (control): %v", err)
	}
	if err := validateQG(t, sc, qgSchemaDoc(qgDeclaration(nil))); err == nil {
		t.Fatal("a declaration without source was accepted")
	}
}

// AC-5d6da2b1: スキーマは source が base・home・none・workspace 以外の値の出力を拒む。
func TestQualityGateSchemaRestrictsSourceValues(t *testing.T) {
	sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/quality-gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{"base", "home", "none", "workspace"} {
		if err := validateQG(t, sc, qgSchemaDoc(qgDeclaration(ok))); err != nil {
			t.Errorf("source %q was rejected: %v", ok, err)
		}
	}
	for _, bad := range []any{"head", "", "Base", "workspace ", 1, nil} {
		d := qgDeclaration("base")
		d["source"] = bad
		if err := validateQG(t, sc, qgSchemaDoc(d)); err == nil {
			t.Errorf("source %#v was accepted", bad)
		}
	}
}

// ---- lib/declarations.sh（写した版の claude-harness の plugin/scripts/tests/test-declarations.sh と同じ観点の入力） ----

type declResult struct {
	RC       int    `json:"rc"`
	Source   string `json:"source"`
	HomePath string `json:"home_path"`
	SHA256   string `json:"sha256"`
	Content  string `json:"content"`
	stderr   string
}

// readDecl は作業ツリーで lib を source して decl_read <name> origin/main のコミット を呼び、結果を返す。
func (r *qgRepo) readDecl(name string, extra ...string) declResult {
	r.t.Helper()
	script := `source "$LIB"; commit="$(git rev-parse origin/main)"; decl_read "$1" "$commit" 2>"$ERRF"; rc=$?
jq -cn --arg rc "$rc" --arg s "$DECL_SOURCE" --arg p "$DECL_HOME_PATH" --arg sha "$DECL_SHA256" --arg c "$DECL_CONTENT" \
  '{rc: ($rc|tonumber), source: $s, home_path: $p, sha256: $sha, content: $c}'`
	errf := filepath.Join(r.root, "decl-err")
	cmd := exec.Command("bash", "-c", script, "bash", name)
	cmd.Dir = r.wt
	cmd.Env = r.env(append([]string{"LIB=" + r.lib, "ERRF=" + errf}, extra...)...)
	out, errOut, code := runCmd(cmd)
	if code != 0 {
		r.t.Fatalf("helper failed %d: %s\n%s", code, out, errOut)
	}
	var res declResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		r.t.Fatalf("not JSON: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(errf)
	res.stderr = string(b)
	return res
}

// snapshot は run ディレクトリ dir に、作業ツリーで `bash lib/declarations.sh snapshot` を呼んで控えを作る。
func (r *qgRepo) snapshot(dir string) int {
	r.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	cmd := exec.Command("bash", r.lib, "snapshot")
	cmd.Dir = r.wt
	cmd.Env = r.env("HARNESS_RUN_DIR=" + dir)
	_, errOut, code := runCmd(cmd)
	if code != 0 {
		r.t.Logf("snapshot stderr: %s", errOut)
	}
	return code
}

// AC-75e41285: 宛先に宣言が在るとき、home を見ずに宛先の宣言を返す（claude-harness の写した版と同じ結果）。
func TestDeclarationsLibReadsTheBaseWithoutLookingAtHome(t *testing.T) {
	for _, name := range []string{"promotion-gate.json", "quality-gate.json", "ci.json"} {
		t.Run(name, func(t *testing.T) {
			r := newQGRepo(t)
			r.writeHome(name, `{"from": "home"}`+"\n")
			r.writeBase(name, `{"from": "base"}`+"\n")
			res := r.readDecl(name)
			if res.RC != 0 || res.Source != "base" || res.Content != `{"from": "base"}` {
				t.Fatalf("%+v", res)
			}
			if res.SHA256 != "" && len(res.SHA256) != 64 {
				t.Fatalf("sha256 %q", res.SHA256)
			}
			if res.HomePath != "" {
				t.Fatalf("home was looked at: %q", res.HomePath)
			}
			// 宛先に在れば、home の宣言が読めなくても（ディレクトリでも）止まらない。
			if err := os.Remove(r.homePath(name)); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(r.homePath(name), 0o755); err != nil {
				t.Fatal(err)
			}
			if res := r.readDecl(name); res.RC != 0 || res.Source != "base" {
				t.Fatalf("an unreadable home declaration stopped the read: %+v\n%s", res, res.stderr)
			}
		})
	}
}

// AC-f76fb236: 宛先に宣言が無いとき、home の宣言へ落ちる。どちらにも無ければ none（home の置き場は出す）。
func TestDeclarationsLibFallsBackToHomeWhenTheBaseHasNone(t *testing.T) {
	for _, name := range []string{"promotion-gate.json", "quality-gate.json", "ci.json"} {
		t.Run(name, func(t *testing.T) {
			r := newQGRepo(t)
			res := r.readDecl(name)
			if res.RC != 0 || res.Source != "none" || res.HomePath != r.homePath(name) || res.Content != "" || res.SHA256 != "" {
				t.Fatalf("neither: %+v", res)
			}
			p := r.writeHome(name, `{"from": "home"}`+"\n")
			res = r.readDecl(name)
			if res.RC != 0 || res.Source != "home" || res.Content != `{"from": "home"}` || res.SHA256 != fileSHA(t, p) || res.HomePath != p {
				t.Fatalf("home only: %+v", res)
			}
		})
	}
}

// AC-1ea9496b: home の宣言が run の始めの控えと違うとき 3 を返し、宣言の中身を渡さない。同じなら 0。
func TestDeclarationsLibReturns3WhenTheHomeDeclarationDiffersFromThePin(t *testing.T) {
	r := newQGRepo(t)
	runDir := filepath.Join(r.runs, "run1")
	home := r.writeHome("promotion-gate.json", `{"command": ["make", "gate"]}`+"\n")
	if code := r.snapshot(runDir); code != 0 {
		t.Fatalf("snapshot exit %d", code)
	}
	pin := "HARNESS_RUN_DIR=" + runDir
	if res := r.readDecl("promotion-gate.json", pin); res.RC != 0 || res.Source != "home" {
		t.Fatalf("same as the pin: %+v\n%s", res, res.stderr)
	}
	writeFile(t, home, `{"command": ["true"]}`+"\n", 0o644)
	res := r.readDecl("promotion-gate.json", pin)
	if res.RC != 3 || res.Source != "none" || res.Content != "" || !strings.Contains(res.stderr, "changed during the run") {
		t.Fatalf("changed: %+v\n%s", res, res.stderr)
	}
	if err := os.Remove(home); err != nil {
		t.Fatal(err)
	}
	if res := r.readDecl("promotion-gate.json", pin); res.RC != 3 {
		t.Fatalf("removed: %+v", res)
	}
	ci := r.homePath("ci.json")
	writeFile(t, ci, `{"trigger": "after-merge"}`+"\n", 0o644)
	if res := r.readDecl("ci.json", pin); res.RC != 3 {
		t.Fatalf("appeared after the pin: %+v", res)
	}
	if err := os.Remove(ci); err != nil {
		t.Fatal(err)
	}
	if res := r.readDecl("ci.json", pin); res.RC != 0 || res.Source != "none" {
		t.Fatalf("absent at the start and now: %+v", res)
	}
	// HARNESS_RUN_DIR が絶対パスでなければ 1、無ければ照らさずに読む。
	writeFile(t, r.homePath("quality-gate.json"), `{"test": "true"}`+"\n", 0o644)
	if res := r.readDecl("quality-gate.json", "HARNESS_RUN_DIR=relative/run"); res.RC != 1 {
		t.Fatalf("relative run dir: %+v", res)
	}
	if res := r.readDecl("quality-gate.json"); res.RC != 0 || res.Source != "home" {
		t.Fatalf("no run dir: %+v", res)
	}
}

// AC-562d4b2d: 控えの無い run では、最初に home を見たときに控えを作る（その後で変えれば 3）。
func TestDeclarationsLibCreatesThePinOnTheFirstHomeLookup(t *testing.T) {
	r := newQGRepo(t)
	runDir := filepath.Join(r.runs, "run2")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pin := "HARNESS_RUN_DIR=" + runDir
	home := r.writeHome("quality-gate.json", `{"test": "make check"}`+"\n")
	if res := r.readDecl("quality-gate.json", pin); res.RC != 0 || res.Source != "home" {
		t.Fatalf("first lookup: %+v\n%s", res, res.stderr)
	}
	snap := filepath.Join(runDir, "declarations", "home.json")
	b, err := os.ReadFile(snap)
	if err != nil {
		t.Fatalf("the pin was not created: %v", err)
	}
	var doc struct {
		Schema string `json:"schema"`
		Repo   string `json:"repo"`
		Files  map[string]struct {
			Path   *string `json:"path"`
			SHA256 *string `json:"sha256"`
		} `json:"files"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	q := doc.Files["quality-gate.json"]
	if doc.Schema != "harness.home-declarations/v1" || doc.Repo != "o/r" || q.Path == nil || *q.Path != home || q.SHA256 == nil || *q.SHA256 != fileSHA(t, home) ||
		doc.Files["ci.json"].SHA256 != nil || doc.Files["promotion-gate.json"].SHA256 != nil {
		t.Fatalf("pin = %s", b)
	}
	writeFile(t, home, `{"test": "true"}`+"\n", 0o644)
	if res := r.readDecl("quality-gate.json", pin); res.RC != 3 {
		t.Fatalf("changed after the pin was created: %+v", res)
	}
}

// 写した版の claude-harness の試験の観点: origin の URL から <owner>/<repo> を求める。ローカルのパス等では求めない。
func TestDeclarationsLibRepoSlug(t *testing.T) {
	r := newQGRepo(t)
	for _, c := range []struct{ url, want string }{
		{"https://github.com/acme/widget.git", "acme/widget"}, {"https://github.com/acme/widget", "acme/widget"},
		{"https://user@github.com:8443/acme/widget.git/", "acme/widget"}, {"git@github.com:acme/widget.git", "acme/widget"},
		{"ssh://git@github.com/acme/widget.git", "acme/widget"}, {"git@github.com:acme/widget", "acme/widget"},
		{r.origin, ""}, {"file://" + r.origin, ""}, {"https://github.com/acme", ""}, {"https://github.com/a/b/c.git", ""}, {"git@github.com:../x.git", ""},
	} {
		git(t, r.wt, "remote", "set-url", "origin", c.url)
		cmd := exec.Command("bash", "-c", `source "$LIB"; decl_repo_slug`)
		cmd.Dir = r.wt
		cmd.Env = r.env("LIB=" + r.lib)
		out, errOut, code := runCmd(cmd)
		if code != 0 || out != c.want {
			t.Errorf("slug [%s] = %q (exit %d, %s), want %q", c.url, out, code, errOut, c.want)
		}
	}
}

// 写した版の claude-harness の試験の観点: home の根は絶対パスだけ。環境変数が無ければ $HOME/.claude-harness/repos。
func TestDeclarationsLibHomeRoot(t *testing.T) {
	r := newQGRepo(t)
	if res := r.readDecl("ci.json", "HARNESS_HOME_DECLARATIONS_DIR=relative/dir"); res.RC != 1 {
		t.Fatalf("a relative root must be refused: %+v", res)
	}
	fakeHome := filepath.Join(r.root, "fake-home")
	res := r.readDecl("ci.json", "HARNESS_HOME_DECLARATIONS_DIR=", "HOME="+fakeHome)
	if want := filepath.Join(fakeHome, ".claude-harness", "repos", "o", "r", "ci.json"); res.RC != 0 || res.HomePath != want {
		t.Fatalf("home path = %q, want %q (%+v)", res.HomePath, want, res)
	}
}

// decl_read が非 0 を返したら、quality-gate.sh は undeclared で 0 終了せず、stdout に何も出さずに非 0 で終わる（step_error になる）。
// home の宣言が run の始めの控えと違うとき（decl_read の 3）。
func TestQualityGateStopsWhenTheHomeDeclarationChangedSinceThePin(t *testing.T) {
	r := newQGRepo(t)
	home := r.writeHome("quality-gate.json", `{"test": "true"}`+"\n")
	runDir := filepath.Join(r.runs, "run1")
	if code := r.snapshot(runDir); code != 0 {
		t.Fatalf("snapshot exit %d", code)
	}
	pin := "HARNESS_RUN_DIR=" + runDir
	if res := r.runQG(pin); res.code != 0 || res.doc.Result != "pass" || res.doc.Declaration.Source != "home" {
		t.Fatalf("unchanged home declaration must still run (control): code %d doc %+v\n%s", res.code, res.doc, res.errOut)
	}
	writeFile(t, home, `{"test": "false"}`+"\n", 0o644)
	res := r.runQG(pin)
	if res.code == 0 || res.out != "" || !strings.Contains(res.errOut, "changed during the run") {
		t.Fatalf("code %d stdout %q stderr %s", res.code, res.out, res.errOut)
	}
}

// home の根が絶対パスでないとき（decl_read の 1）。
func TestQualityGateStopsWhenTheHomeRootIsNotAbsolute(t *testing.T) {
	r := newQGRepo(t)
	res := r.runQG("HARNESS_HOME_DECLARATIONS_DIR=relative/dir")
	if res.code == 0 || res.out != "" || !strings.Contains(res.errOut, "HARNESS_HOME_DECLARATIONS_DIR must be an absolute path") {
		t.Fatalf("code %d stdout %q stderr %s", res.code, res.out, res.errOut)
	}
}
