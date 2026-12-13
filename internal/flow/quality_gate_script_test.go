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

// 偽の quality-check-runner.sh。--lint/--typecheck/--test のコマンドを sh で実行し、runner（claude-harness 5.6.0）と同じ形
// （stderr の区間・stdout の JSON・終了コード）で返す。--<ゲート>-dir があればリポジトリのルートからの相対パスとしてそこへ移って実行し、
// 記録の gates.<名前>.dir に宣言どおりの値を残す（指定の無いゲートは null）。呼ばれたことは、スクリプトの隣の ran に追記する。
// dir の検査は quality-gate.sh 自身が行うので、ここでは行わない（検査の試験は ran が無いことで「ゲートを走らせていない」を確かめる）。
// 自分の PID を環境変数 QG_FAKE_RUNNER_PID でゲートのコマンドへ渡す（runner ごと止める試験が、止める相手を名指しするため）。
const qgFakeRunner = `#!/bin/bash
# bash 3.2（macOS）でも動くよう、連想配列は使わない。
export QG_FAKE_RUNNER_PID=$$
lint_cmd=""; typecheck_cmd=""; test_cmd=""
lint_dir=""; typecheck_dir=""; test_dir=""
lint_has_dir=0; typecheck_has_dir=0; test_has_dir=0
while [ $# -gt 0 ]; do
  case "$1" in
    --lint) lint_cmd="$2"; shift 2 ;;
    --typecheck) typecheck_cmd="$2"; shift 2 ;;
    --test) test_cmd="$2"; shift 2 ;;
    --lint-dir) lint_dir="$2"; lint_has_dir=1; shift 2 ;;
    --typecheck-dir) typecheck_dir="$2"; typecheck_has_dir=1; shift 2 ;;
    --test-dir) test_dir="$2"; test_has_dir=1; shift 2 ;;
    *) shift ;;
  esac
done
echo ran >> "$(dirname "$0")/ran"
if [ -z "$lint_cmd$typecheck_cmd$test_cmd" ]; then
  echo '{"result":"error","gates":{}}'
  exit 3
fi
top="$(git rev-parse --show-toplevel)"
overall=pass
gates="{"
sep=""
for g in lint typecheck test; do
  eval "cmd=\$${g}_cmd; dir=\$${g}_dir; has_dir=\$${g}_has_dir"
  d="null"
  [ "$has_dir" -eq 0 ] || d="\"$dir\""
  if [ -z "$cmd" ]; then
    gates="$gates$sep\"$g\":{\"status\":\"skip\",\"dir\":null}"
    sep=","
    continue
  fi
  echo "--- $g: $cmd ---" >&2
  rc=0
  if [ "$has_dir" -eq 1 ]; then
    echo "--- $g dir: $dir ---" >&2
    (cd -P -- "$top/$dir" && sh -c "$cmd" >&2) || rc=$?
  else
    sh -c "$cmd" >&2 || rc=$?
  fi
  echo "--- $g exit: $rc ---" >&2
  st=pass
  if [ "$rc" -ne 0 ]; then st=fail; overall=fail; fi
  gates="$gates$sep\"$g\":{\"status\":\"$st\",\"dir\":$d}"
  sep=","
done
gates="$gates}"
echo "{\"result\":\"$overall\",\"auto_fix\":{},\"gates\":$gates}"
[ "$overall" = pass ] && exit 0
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
	r.setPluginVersion("5.6.0")
	return r
}

// setPluginVersion はプラグインの plugin.json（<プラグイン>/.claude-plugin/plugin.json。internal/flow/plugin.go の ResolvePlugin と同じ置き場）の版を書く。
func (r *qgRepo) setPluginVersion(v string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.plugin, ".claude-plugin", "plugin.json"), `{"version":"`+v+`"}`, 0o644)
}

// commitFile は作業ツリーにファイルを足して宛先 main へ push する（作業ツリーを clean に保つ）。
func (r *qgRepo) commitFile(rel, content string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.wt, rel), content, 0o644)
	git(r.t, r.wt, "add", ".")
	git(r.t, r.wt, "commit", "-q", "-m", "add "+rel)
	git(r.t, r.wt, "push", "-q", "origin", "HEAD:main")
}

// commitSymlink は作業ツリーにシンボリックリンク rel -> target を足して宛先 main へ push する。
func (r *qgRepo) commitSymlink(rel, target string) {
	r.t.Helper()
	if err := os.Symlink(target, filepath.Join(r.wt, rel)); err != nil {
		r.t.Fatal(err)
	}
	git(r.t, r.wt, "add", ".")
	git(r.t, r.wt, "commit", "-q", "-m", "link "+rel)
	git(r.t, r.wt, "push", "-q", "origin", "HEAD:main")
}

// ranRunner は偽の runner が 1 回でも呼ばれたか。
func (r *qgRepo) ranRunner() bool {
	_, err := os.Stat(filepath.Join(r.plugin, "scripts", "ran"))
	return err == nil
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
		case "HARNESS_HOME_DECLARATIONS_DIR", "HARNESS_RUN_DIR", "HARNESS_WORKSPACE_QUALITY_GATE", "HARNESS_SCRIPTS_DIR", "HARNESS_PLUGIN_VERSION", "HARNESS_PR_BASE", "HOME", "TMPDIR":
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
	Mode        string `json:"mode"`
	CommitSHA   string `json:"commit_sha"`
	Base        string `json:"base"`
	Declaration struct {
		Source string `json:"source"`
		Path   string `json:"path"`
		Ref    string `json:"ref"`
		Commit string `json:"commit"`
		SHA256 string `json:"sha256"`
	} `json:"declaration"`
	Gates *struct {
		Result string `json:"result"`
		Gates  map[string]struct {
			Status string  `json:"status"`
			Dir    *string `json:"dir"`
		} `json:"gates"`
	} `json:"gates"`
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
	t.Parallel()
	r := newQGRepo(t)
	r.writeHome("quality-gate.json", `{"test": "true"}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstdout %s\nstderr %s", res.code, res.doc, res.out, res.errOut)
	}
}

// AC-d1163464: 同じ条件で home の宣言のゲートが落ちると fail。failure_excerpt に落ちたゲートの出力が載る。
func TestQualityGateHomeDeclarationFailsWithExcerpt(t *testing.T) {
	t.Parallel()
	r := newQGRepo(t)
	r.writeHome("quality-gate.json", `{"test": "echo gate-output-from-home; false"}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "fail" || !strings.Contains(res.doc.FailureExcerpt, "gate-output-from-home") {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-6ec2040c: HARNESS_HOME_DECLARATIONS_DIR が無いと、$HOME/.claude-harness/repos/<owner>/<repo>/quality-gate.json から読む。
func TestQualityGateHomeRootDefaultsUnderHOME(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	r := newQGRepo(t)
	res := r.runQG()
	d := res.doc.Declaration
	if res.code != 0 || res.doc.Result != "undeclared" || d.Source != "none" || d.SHA256 != "" || d.Path != ".claude-harness/quality-gate.json" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-673df454: ワークスペースの品質検査が対象なら、宛先と home に宣言があってもそちらで回り、declaration.source は workspace。
func TestQualityGateWorkspaceGateWinsAndRecordsSourceWorkspace(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	r := newQGRepo(t)
	res := r.runQG("HARNESS_HOME_DECLARATIONS_DIR=relative/dir")
	if res.code == 0 || res.out != "" || !strings.Contains(res.errOut, "HARNESS_HOME_DECLARATIONS_DIR must be an absolute path") {
		t.Fatalf("code %d stdout %q stderr %s", res.code, res.out, res.errOut)
	}
}

// ---- ゲートごとの dir と最上位の dir（claude-harness 5.6.0 の #436 と同じ規則） ----

// dirRepo は宛先 main に web/・api/ とその中のファイルがある qgRepo を返す（作業ツリーは clean のまま）。
func newQGDirRepo(t *testing.T) *qgRepo {
	t.Helper()
	r := newQGRepo(t)
	r.commitFile("web/keep.txt", "x\n")
	r.commitFile("api/keep.txt", "x\n")
	return r
}

func (r *qgRepo) gateDir(doc qgDoc, gate string) (string, bool) {
	r.t.Helper()
	if doc.Gates == nil {
		r.t.Fatalf("gates is null: %+v", doc)
	}
	g, ok := doc.Gates.Gates[gate]
	if !ok {
		r.t.Fatalf("no gate %q in the record: %+v", gate, doc.Gates)
	}
	if g.Dir == nil {
		return "", false
	}
	return *g.Dir, true
}

// ゲートのコマンドは、PR の宛先（--base の値）を環境変数 HARNESS_PR_BASE で受け取る（PR を作る前に回るので、
// 宛先で検査の範囲を変えるコマンドは、開いた PR や上流の設定から宛先を読めない）。
func TestQualityGatePassesTheDestinationToTheGateCommands(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "echo pr-base=[$HARNESS_PR_BASE]"}`+"\n")
	res := r.runQG("HARNESS_PR_BASE=stale-value-from-the-caller")
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if want := "pr-base=[main]"; !strings.Contains(res.errOut, want) {
		t.Fatalf("the gate command did not receive the destination (want %q):\n%s", want, res.errOut)
	}
}

// ゲートの値が {"cmd","dir"} なら、そのディレクトリ（リポジトリのルートからの相対パス）で実行される。
func TestQualityGateRunsAGateInItsDir(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": {"cmd": "echo ran-in@$(pwd -P)", "dir": "web"}}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if want := "ran-in@" + filepath.Join(r.wt, "web"); !strings.Contains(res.errOut, want) {
		t.Fatalf("the test gate did not run in web/ (want %q):\n%s", want, res.errOut)
	}
}

// 最上位の dir は全ゲートの既定で、ゲートの dir が優先される。文字列のゲートも最上位の dir で実行される。
func TestQualityGateTopLevelDirIsTheDefaultAndTheGateDirWins(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"dir": "web",
  "lint": "echo lint@$(pwd -P)",
  "typecheck": {"cmd": "echo typecheck@$(pwd -P)"},
  "test": {"cmd": "echo test@$(pwd -P)", "dir": "api"}}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	for gate, dir := range map[string]string{"lint": "web", "typecheck": "web", "test": "api"} {
		if want := gate + "@" + filepath.Join(r.wt, dir); !strings.Contains(res.errOut, want) {
			t.Errorf("%s did not run in %s (want %q):\n%s", gate, dir, want, res.errOut)
		}
	}
}

// 退行: 文字列だけの宣言は今までどおりルートで実行され、runner へ dir を渡さない（5.6.0 より前の runner が知らない引数のため）。
func TestQualityGateStringDeclarationRunsAtTheRoot(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.setPluginVersion("5.4.0")
	r.writeBase("quality-gate.json", `{"test": "echo at@$(pwd -P)"}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if want := "at@" + r.wt; !strings.Contains(res.errOut, want+"\n") {
		t.Fatalf("the gate did not run at the root (want %q):\n%s", want, res.errOut)
	}
	if strings.Contains(res.errOut, " dir: ") {
		t.Fatalf("a dir was passed to the runner:\n%s", res.errOut)
	}
	if _, has := r.gateDir(res.doc, "test"); has {
		t.Fatalf("the record has a dir for a string-only declaration: %+v", res.doc.Gates)
	}
}

// dir を知らない形（知らないキー・文字列でない dir・cmd の無いオブジェクト）は形の誤りとして undeclared。
func TestQualityGateRejectsMalformedGateObjects(t *testing.T) {
	t.Parallel()
	for name, decl := range map[string]string{
		"unknown key in a gate":    `{"test": {"cmd": "true", "cwd": "web"}}`,
		"gate without cmd":         `{"test": {"dir": "web"}}`,
		"non-string dir in a gate": `{"test": {"cmd": "true", "dir": 1}}`,
		"non-string top-level dir": `{"dir": ["web"], "test": "true"}`,
		"non-string cmd":           `{"test": {"cmd": ["true"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newQGDirRepo(t)
			r.writeBase("quality-gate.json", decl+"\n")
			res := r.runQG()
			if res.code != 0 || res.doc.Result != "undeclared" || !strings.Contains(res.doc.Message, "宣言の形になっていない") || r.ranRunner() {
				t.Fatalf("code %d doc %+v ran=%v\nstderr %s", res.code, res.doc, r.ranRunner(), res.errOut)
			}
		})
	}
}

// 相対パスでないもの・.. を含むもの・実在しないもの・ディレクトリでないもの・リンクで外へ出るものは、理由つきの undeclared。
// 最上位の dir でもゲートの dir でも同じで、ゲートは 1 つも走らない。
func TestQualityGateRejectsUnsafeDirs(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, dir, reason string }{
		{"parent", "../other", "'..' component"},
		{"parent in the middle", "web/../api", "'..' component"},
		{"only parent", "..", "'..' component"},
		{"absolute", "/etc", "not an absolute path"},
		{"tilde", "~/web", "'~'"},
		{"bare tilde", "~", "'~'"},
		{"empty", "", "empty"},
		{"missing", "nowhere", "does not exist or is not a directory"},
		{"a file", "web/keep.txt", "does not exist or is not a directory"},
		{"link outside", "out-link", "outside the repository root"},
		{"link outside through a subpath", "out-link/sub", "outside the repository root"},
	}
	for _, c := range cases {
		for _, where := range []string{"top-level", "gate"} {
			t.Run(c.name+"/"+where, func(t *testing.T) {
				r := newQGDirRepo(t)
				outside := filepath.Join(r.root, "outside")
				writeFile(t, filepath.Join(outside, "sub", "f"), "x", 0o644)
				r.commitSymlink("out-link", outside)
				dirJSON, err := json.Marshal(c.dir)
				if err != nil {
					t.Fatal(err)
				}
				decl := `{"dir": ` + string(dirJSON) + `, "test": "true"}`
				if where == "gate" {
					decl = `{"lint": "true", "test": {"cmd": "true", "dir": ` + string(dirJSON) + `}}`
				}
				r.writeBase("quality-gate.json", decl+"\n")
				res := r.runQG()
				if res.code != 0 || res.doc.Result != "undeclared" || r.ranRunner() {
					t.Fatalf("code %d doc %+v ran=%v\nstderr %s", res.code, res.doc, r.ranRunner(), res.errOut)
				}
				if !strings.Contains(res.doc.Message, c.reason) {
					t.Errorf("message does not name the reason %q:\n%s", c.reason, res.doc.Message)
				}
				if res.doc.Gates != nil {
					t.Errorf("gates should be null when no gate ran: %+v", res.doc.Gates)
				}
			})
		}
	}
}

// 複数のゲートに dir があるとき全部を検査し、1 つでも外れたらほかのゲートも走らせずに undeclared。
func TestQualityGateChecksEveryDirBeforeRunningAnyGate(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"dir": "web", "lint": {"cmd": "true", "dir": "api"}, "typecheck": "true", "test": {"cmd": "true", "dir": "../x"}}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "undeclared" || r.ranRunner() || !strings.Contains(res.doc.Message, "test の dir") {
		t.Fatalf("code %d doc %+v ran=%v\nstderr %s", res.code, res.doc, r.ranRunner(), res.errOut)
	}
}

// リポジトリの中を指すシンボリックリンクは、解決した先が中なら使える（macOS の /var → /private/var のような場所でも動く）。
func TestQualityGateAcceptsALinkThatStaysInsideTheRepository(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.commitSymlink("web-link", "web")
	r.writeBase("quality-gate.json", `{"test": {"cmd": "echo in@$(pwd -P)", "dir": "web-link"}}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" || !strings.Contains(res.errOut, "in@"+filepath.Join(r.wt, "web")) {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// dir のある宣言は claude-harness プラグイン 5.6.0 以上を求める。足りなければ、要る版と今の版を message に書いた undeclared で、ゲートは走らない。
// dir の無い宣言は、5.6.0 より前でも今までどおり。プラグインの版は HARNESS_PLUGIN_VERSION（runtime が渡す）を先に、無ければ plugin.json から読む。
func TestQualityGateNeedsPlugin560OnlyWhenADirIsDeclared(t *testing.T) {
	t.Parallel()
	topDir := `{"dir": "web", "test": "true"}`
	gateDir := `{"test": {"cmd": "true", "dir": "web"}}`
	plain := `{"test": "true"}`
	cases := []struct {
		name, decl, manifest, env string
		want                      string // pass | undeclared
	}{
		{"gate dir, older plugin", gateDir, "5.5.0", "", "undeclared"},
		{"top-level dir, older plugin", topDir, "5.5.9", "", "undeclared"},
		{"4.9.0 (the lowest supported)", gateDir, "4.9.0", "", "undeclared"},
		{"pre-release of 5.6.0", gateDir, "5.6.0-rc.1", "", "undeclared"},
		{"unreadable version", gateDir, "not-a-version", "", "undeclared"},
		{"gate dir, exactly 5.6.0", gateDir, "5.6.0", "", "pass"},
		{"gate dir, newer plugin", topDir, "5.10.1", "", "pass"},
		{"build metadata is ignored", gateDir, "5.6.0+build.7", "", "pass"},
		{"no dir, older plugin", plain, "5.4.0", "", "pass"},
		{"no dir, lowest supported plugin", plain, "4.9.0", "", "pass"},
		{"env wins over plugin.json (older)", gateDir, "5.6.0", "5.5.0", "undeclared"},
		{"env wins over plugin.json (newer)", gateDir, "5.4.0", "5.6.0", "pass"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newQGDirRepo(t)
			r.setPluginVersion(c.manifest)
			r.writeBase("quality-gate.json", c.decl+"\n")
			var extra []string
			if c.env != "" {
				extra = append(extra, "HARNESS_PLUGIN_VERSION="+c.env)
			}
			res := r.runQG(extra...)
			if res.code != 0 || res.doc.Result != c.want {
				t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
			}
			if c.want == "undeclared" {
				if r.ranRunner() {
					t.Error("a gate ran")
				}
				used := c.manifest
				if c.env != "" {
					used = c.env
				}
				for _, w := range []string{"claude-harness プラグイン 5.6.0 以上", used} {
					if !strings.Contains(res.doc.Message, w) {
						t.Errorf("message does not contain %q:\n%s", w, res.doc.Message)
					}
				}
			}
		})
	}
}

// 版を読めない（plugin.json も HARNESS_PLUGIN_VERSION も無い）とき、dir のある宣言は undeclared（fail-closed）。dir の無い宣言は影響を受けない。
func TestQualityGateWithoutAPluginVersionStopsOnlyDirDeclarations(t *testing.T) {
	t.Parallel()
	for decl, want := range map[string]string{`{"test": {"cmd": "true", "dir": "web"}}`: "undeclared", `{"test": "true"}`: "pass"} {
		r := newQGDirRepo(t)
		if err := os.Remove(filepath.Join(r.plugin, ".claude-plugin", "plugin.json")); err != nil {
			t.Fatal(err)
		}
		r.writeBase("quality-gate.json", decl+"\n")
		res := r.runQG()
		if res.code != 0 || res.doc.Result != want {
			t.Fatalf("%s: code %d doc %+v\nstderr %s", decl, res.code, res.doc, res.errOut)
		}
	}
}

// 記録の gates にゲートごとの dir が残る（宣言のゲートの dir → 最上位の dir → ルートの "."、走らせないゲートは null）。
// 出力は schemas/quality-gate.json の検査を通る（runQG が検証する）。
func TestQualityGateRecordsTheDirOfEachGate(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"lint": "true", "test": {"cmd": "true", "dir": "web"}}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	for gate, want := range map[string]string{"lint": ".", "test": "web"} {
		if got, ok := r.gateDir(res.doc, gate); !ok || got != want {
			t.Errorf("gates.%s.dir = %q (set %v), want %q", gate, got, ok, want)
		}
	}
	if _, ok := r.gateDir(res.doc, "typecheck"); ok {
		t.Errorf("a gate that did not run should have a null dir: %+v", res.doc.Gates)
	}

	r = newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"dir": "api", "test": "true"}`+"\n")
	res = r.runQG()
	if got, ok := r.gateDir(res.doc, "test"); res.doc.Result != "pass" || !ok || got != "api" {
		t.Fatalf("top-level dir is not recorded: %q (set %v) doc %+v", got, ok, res.doc)
	}
}

// fail のとき、記録の dir と落ちたゲートの出力（failure_excerpt）がそのまま残る。
func TestQualityGateFailInADirKeepsTheExcerptAndTheRecord(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": {"cmd": "sh -c 'echo broke-in@$(pwd -P); exit 1'", "dir": "web"}}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "fail" || !strings.Contains(res.doc.FailureExcerpt, "broke-in@"+filepath.Join(r.wt, "web")) {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if got, ok := r.gateDir(res.doc, "test"); !ok || got != "web" {
		t.Fatalf("gates.test.dir = %q (set %v)", got, ok)
	}
}

// ---- 回し直し（#1901）: 同じコミットで通らずに終わった後は、宣言の rerun を test の代わりに回す ----

// 最初の実行は test を回す（mode は full）。落ちた後、同じコミットでもう 1 回回すと rerun を回す（mode は rerun）。
// 何を回すかは、前に回したコミットと今のコミットが同じかどうかだけで決まる（呼び出し側は指定しない）。
func TestQualityGateRunsTheRerunCommandAfterAFailureOnTheSameCommit(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "sh -c 'echo ran-test; exit 1'", "rerun": "sh -c 'echo ran-rerun; exit 1'"}`+"\n")
	first := r.runQG()
	if first.code != 0 || first.doc.Result != "fail" || first.doc.Mode != "full" || !strings.Contains(first.errOut, "ran-test") || strings.Contains(first.errOut, "ran-rerun") {
		t.Fatalf("first: code %d doc %+v\nstderr %s", first.code, first.doc, first.errOut)
	}
	second := r.runQG()
	if second.code != 0 || second.doc.Result != "fail" || second.doc.Mode != "rerun" || !strings.Contains(second.errOut, "ran-rerun") || strings.Contains(second.errOut, "ran-test") {
		t.Fatalf("second: code %d doc %+v\nstderr %s", second.code, second.doc, second.errOut)
	}
	// 落ち続けるかぎり、同じコミットでは rerun のまま。
	if third := r.runQG(); third.doc.Mode != "rerun" {
		t.Fatalf("third: doc %+v", third.doc)
	}
}

// コミットが変わったら（直しが入ったら）、前に落ちていても test を回す。
func TestQualityGateRunsTheFullTestAfterTheCommitChanged(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "sh -c 'echo ran-test; exit 1'", "rerun": "sh -c 'echo ran-rerun; exit 1'"}`+"\n")
	if first := r.runQG(); first.doc.Result != "fail" || first.doc.Mode != "full" {
		t.Fatalf("first: doc %+v\nstderr %s", first.doc, first.errOut)
	}
	r.commitFile("web/fixed.txt", "y\n")
	second := r.runQG()
	if second.doc.Result != "fail" || second.doc.Mode != "full" || !strings.Contains(second.errOut, "ran-test") || strings.Contains(second.errOut, "ran-rerun") {
		t.Fatalf("second: doc %+v\nstderr %s", second.doc, second.errOut)
	}
}

// 通った後は控えを消すので、同じコミットでもう 1 回回しても test を回す（通った結果に対して「落ちた分だけ」を回さない）。
func TestQualityGateRunsTheFullTestAgainAfterAPass(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "echo ran-test", "rerun": "echo ran-rerun"}`+"\n")
	for i := 0; i < 2; i++ {
		res := r.runQG()
		if res.code != 0 || res.doc.Result != "pass" || res.doc.Mode != "full" || strings.Contains(res.errOut, "ran-rerun") {
			t.Fatalf("run %d: code %d doc %+v\nstderr %s", i, res.code, res.doc, res.errOut)
		}
	}
}

// 落ちた後の回し直しが通ったら、控えを消す（次は test）。
func TestQualityGateAPassingRerunClearsTheRecord(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "sh -c 'echo ran-test; exit 1'", "rerun": "echo ran-rerun"}`+"\n")
	if first := r.runQG(); first.doc.Result != "fail" {
		t.Fatalf("first: doc %+v", first.doc)
	}
	if second := r.runQG(); second.doc.Result != "pass" || second.doc.Mode != "rerun" {
		t.Fatalf("second: doc %+v\nstderr %s", second.doc, second.errOut)
	}
	if third := r.runQG(); third.doc.Mode != "full" || third.doc.Result != "fail" {
		t.Fatalf("third: doc %+v", third.doc)
	}
}

// 宣言に rerun が無ければ、落ちた後も test を回す（いままでどおり）。
func TestQualityGateWithoutARerunDeclarationAlwaysRunsTheTest(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "sh -c 'echo ran-test; exit 1'"}`+"\n")
	for i := 0; i < 2; i++ {
		if res := r.runQG(); res.doc.Result != "fail" || res.doc.Mode != "full" || !strings.Contains(res.errOut, "ran-test") {
			t.Fatalf("run %d: doc %+v\nstderr %s", i, res.doc, res.errOut)
		}
	}
}

// 途中で止められた（時間切れで止められたのと同じ。結果を返していない）後も、同じコミットなら rerun を回す。
func TestQualityGateRunsTheRerunCommandAfterAnInterruptedRun(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	// test は runner を途中で止める（runner は結果を返さず、1・3・4 のどれでもない終了コードで終わる）: スクリプトは結果を返さずに非 0 で終わる。
	// 止める相手は、偽の runner が渡す PID で名指しする。$PPID は使わない: runner は test を sh -c で起動するので、その sh が
	// 自分を test のコマンドに置き換えるか（macOS の sh＝bash）、子として起動するか（Linux の sh＝dash）で $PPID の指す相手が変わり、
	// dash では間の sh だけが止まって runner は「test が落ちた」という結果を返す。
	r.writeBase("quality-gate.json", `{"test": "sh -c 'echo ran-test; kill -9 \"$QG_FAKE_RUNNER_PID\"'", "rerun": "echo ran-rerun"}`+"\n")
	first := r.runQG()
	if first.code == 0 || !strings.Contains(first.errOut, "ran-test") {
		t.Fatalf("first: the interrupted run returned a result: code %d doc %+v\nstderr %s", first.code, first.doc, first.errOut)
	}
	second := r.runQG()
	if second.code != 0 || second.doc.Result != "pass" || second.doc.Mode != "rerun" || !strings.Contains(second.errOut, "ran-rerun") {
		t.Fatalf("second: code %d doc %+v\nstderr %s", second.code, second.doc, second.errOut)
	}
}

// rerun の値の形は test と同じ（文字列か {"cmd","dir"}）。形が違えば、どのゲートも走らせずに undeclared。
func TestQualityGateRejectsAMalformedRerun(t *testing.T) {
	t.Parallel()
	r := newQGDirRepo(t)
	r.writeBase("quality-gate.json", `{"test": "echo ran-test", "rerun": 1}`+"\n")
	res := r.runQG()
	if res.code != 0 || res.doc.Result != "undeclared" || r.ranRunner() {
		t.Fatalf("code %d doc %+v ran=%v\nstderr %s", res.code, res.doc, r.ranRunner(), res.errOut)
	}
}
