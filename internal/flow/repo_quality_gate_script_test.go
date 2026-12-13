package flow

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// scripts/repo-quality-gate.sh（ticket-v2 の quality。プラグインに頼らない品質ゲート）を、いまの scripts/quality-gate.sh と同じ宣言・
// 同じ作業ツリーで動かして比べる試験。比べる相手（quality-gate.sh）には、claude-harness 5.6.0（写した元の版）のプラグインの runner を使わせる。
// 実物のプラグインが手元に無い・版が 5.6.0 と違う環境（CI など）では、その比べ方を飛ばし、資材の写しを平らに並べた置き場で比べる方だけを回す。

// pluginScripts は quality-gate.sh・ci-wait-pr.sh に HARNESS_SCRIPTS_DIR として渡す、プラグインの scripts/ の候補。
type pluginScripts struct {
	name string
	dir  string // HARNESS_SCRIPTS_DIR
}

// copiedPluginVersion は scripts/lib/ へ写した元のプラグインの版（internal/flow/README.md の写しの表と同じ）。
// 実物のプラグインとの厳密な突き合わせは、この版のときだけ行う。
const copiedPluginVersion = "5.6.0"

// realPlugin は手元に入っている claude-harness プラグインの scripts/。写した元の版（copiedPluginVersion）と同じでなければ ok は false（理由は reason）。
// 別の版のプラグインは、その版で実行器や許可の一覧が変わっていても、この PR と無関係の試験を落とさないよう、比べる相手に使わない。
func realPlugin() (dir, version, reason string, ok bool) {
	p, err := ResolvePlugin(os.Getenv, nil)
	if err != nil {
		return "", "", "claude-harness プラグインを解決できない: " + err.Error(), false
	}
	if p.Version != copiedPluginVersion {
		return "", p.Version, "手元の claude-harness プラグインは写した元の版 " + copiedPluginVersion + " ではない: " + p.Version, false
	}
	return p.ScriptsDir, p.Version, "", true
}

// bundledPluginLike は、資材の scripts/lib/ の写しを 1 つのディレクトリへ平らに並べた「プラグインの scripts/ のような置き場」を作る
// （quality-check-runner.sh・ci-wait.sh・ci-trigger.sh は同じ場所の隣のファイルを読む）。版は 5.6.0 の plugin.json を隣に置く。
func bundledPluginLike(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	scripts := filepath.Join(root, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	src := abs(t, "assets/files/workflows/scripts/lib")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(scripts, e.Name()), string(b), 0o755)
	}
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"version":"5.6.0"}`, 0o644)
	return scripts
}

// pluginSets は比べる相手に渡す置き場。資材の写しを並べた置き場は常に、実物のプラグインは手元にあるときだけ。
func pluginSets(t *testing.T) []pluginScripts {
	t.Helper()
	sets := []pluginScripts{{name: "bundled-copy", dir: bundledPluginLike(t)}}
	if dir, _, reason, ok := realPlugin(); ok {
		sets = append(sets, pluginScripts{name: "plugin", dir: dir})
	} else {
		t.Logf("実物のプラグインとの比べ方は飛ばす: %s", reason)
	}
	return sets
}

// runGate は script（quality-gate.sh か repo-quality-gate.sh）を作業ツリーで動かす。exit 0 のときは出力を schemas/quality-gate.json で検証する。
func (r *qgRepo) runGate(script string, extra ...string) qgResult {
	r.t.Helper()
	cmd := exec.Command("bash", filepath.Join(r.scripts, script), "--base", "main")
	cmd.Dir = r.wt
	cmd.Env = r.env(extra...)
	res := qgResult{}
	res.out, res.errOut, res.code = runCmd(cmd)
	if res.code == 0 {
		if err := json.Unmarshal([]byte(res.out), &res.doc); err != nil {
			r.t.Fatalf("%s: stdout is not JSON: %v\n%s\nstderr: %s", script, err, res.out, res.errOut)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(res.out))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := r.schema.Validate(v); err != nil {
			r.t.Fatalf("%s: output does not match schemas/quality-gate.json: %v\n%s", script, err, res.out)
		}
	}
	return res
}

// noPluginEnv は repo-quality-gate.sh に渡す、プラグインを指さない環境（HARNESS_SCRIPTS_DIR は実在しないディレクトリ・版は 0.0.0）。
func (r *qgRepo) noPluginEnv() []string {
	return []string{"HARNESS_SCRIPTS_DIR=" + filepath.Join(r.root, "no-such-plugin", "scripts"), "HARNESS_PLUGIN_VERSION=0.0.0"}
}

// comparableGate は 2 つの実行の結果のうち、同じでなければならない欄（message は直し方の文言で、プラグインの案内を含むので比べない）。
type comparableGate struct {
	Code        int
	Result      string
	Mode        string
	CommitSHA   string
	Base        string
	Declaration gateDeclaration
	Gates       map[string][2]string // ゲート名 -> {status, dir}
	GatesResult string
	Excerpt     string
}

type gateDeclaration struct{ Source, Path, Ref, Commit, SHA256 string }

func comparableOf(res qgResult) comparableGate {
	c := comparableGate{Code: res.code, Result: res.doc.Result, Mode: res.doc.Mode, CommitSHA: res.doc.CommitSHA, Base: res.doc.Base,
		Declaration: gateDeclaration{res.doc.Declaration.Source, res.doc.Declaration.Path, res.doc.Declaration.Ref, res.doc.Declaration.Commit, res.doc.Declaration.SHA256},
		Excerpt:     res.doc.FailureExcerpt}
	if res.doc.Gates != nil {
		c.GatesResult = res.doc.Gates.Result
		c.Gates = map[string][2]string{}
		for name, g := range res.doc.Gates.Gates {
			dir := "<null>"
			if g.Dir != nil {
				dir = *g.Dir
			}
			c.Gates[name] = [2]string{g.Status, dir}
		}
	}
	return c
}

// gateCases は、宣言（と作業ツリーの準備）ごとの場合。want は quality-gate.sh と repo-quality-gate.sh が返す result。
var gateCases = []struct {
	acs, name, decl, want string
	prepare               func(r *qgRepo)
}{
	{"AC-c92e9ad1", "no-declaration", "", "undeclared", nil},
	{"AC-a50da13b", "bad-shape-wrong-type", `{"lint": 3}`, "undeclared", nil},
	{"AC-a50da13b", "bad-shape-unknown-key", `{"build": "true"}`, "undeclared", nil},
	{"AC-a50da13b", "bad-shape-not-an-object", `["true"]`, "undeclared", nil},
	{"AC-f1a19fd6", "dir-parent", `{"test": {"cmd": "true", "dir": "../outside"}}`, "undeclared", nil},
	{"AC-f1a19fd6", "dir-top-level-absolute", `{"dir": "/", "test": "true"}`, "undeclared", nil},
	{"AC-f1a19fd6", "dir-missing", `{"test": {"cmd": "true", "dir": "no-such-dir"}}`, "undeclared", nil},
	{"AC-b2222bec", "executable-not-allowed", `{"test": "not-in-the-allowlist-xyz run"}`, "undeclared", nil},
	{"AC-b2222bec", "shell-syntax", `{"test": "true && true"}`, "undeclared", nil},
	{"AC-14ddceab", "no-gates", `{}`, "undeclared", nil},
	{"AC-0fcc7646", "failing", `{"lint": "true", "test": "false"}`, "fail", nil},
	{"AC-96f3ef06", "passing", `{"lint": "true", "test": "true"}`, "pass", nil},
	{"AC-96f3ef06", "passing-with-dir", `{"dir": "sub", "test": "true", "lint": {"cmd": "true", "dir": "."}}`, "pass", func(r *qgRepo) { r.commitFile("sub/keep", "x\n") }},
}

// AC-c92e9ad1・AC-a50da13b・AC-f1a19fd6・AC-b2222bec・AC-14ddceab・AC-0fcc7646・AC-96f3ef06・AC-55d774ce:
// 同じ宣言・同じ作業ツリーに対して、repo-quality-gate は、いまの quality-gate（5.6.0 以上のプラグインの runner で動かしたもの）と同じ result・
// 同じ記録（宣言の出どころ・ゲートごとの結果と dir・終了コード）を返す。repo-quality-gate はプラグインを指さない環境（HARNESS_SCRIPTS_DIR が実在しない・版が 0.0.0）で動かす。
func TestRepoQualityGateReturnsWhatQualityGateReturns(t *testing.T) {
	t.Parallel()
	for _, set := range pluginSets(t) {
		for _, tc := range gateCases {
			t.Run(set.name+"/"+tc.name, func(t *testing.T) {
				r := newQGRepo(t)
				if tc.prepare != nil {
					tc.prepare(r)
				}
				if tc.decl != "" {
					r.writeBase("quality-gate.json", tc.decl+"\n")
				}
				old := r.runGate("quality-gate.sh", "HARNESS_SCRIPTS_DIR="+set.dir)
				now := r.runGate("repo-quality-gate.sh", r.noPluginEnv()...)
				if old.code != 0 || old.doc.Result != tc.want {
					t.Fatalf("%s: quality-gate.sh returned %q (exit %d), want %q\n%s\n%s", tc.acs, old.doc.Result, old.code, tc.want, old.out, old.errOut)
				}
				if now.code != 0 || now.doc.Result != tc.want {
					t.Fatalf("%s: repo-quality-gate.sh returned %q (exit %d), want %q\n%s\n%s", tc.acs, now.doc.Result, now.code, tc.want, now.out, now.errOut)
				}
				if a, b := comparableOf(old), comparableOf(now); !reflect.DeepEqual(a, b) {
					t.Fatalf("%s: the two scripts disagree\nquality-gate.sh:      %+v\nrepo-quality-gate.sh: %+v", tc.acs, a, b)
				}
			})
		}
	}
}

// AC-e2557a0e: HARNESS_SCRIPTS_DIR を存在しないディレクトリにしても、repo-quality-gate は宣言のゲートを実行し、ゲートがすべて通れば pass を返す。
// 実行したことは、記録のゲートの結果（lint・test が pass、typecheck が skip）と、ゲートのコマンドが残した印のファイルで確かめる。
func TestRepoQualityGateRunsTheDeclaredGatesWithoutThePlugin(t *testing.T) {
	t.Parallel()
	r := newQGRepo(t)
	r.writeBase("quality-gate.json", `{"lint": "true", "test": "make marker"}`+"\n")
	// 作業ツリーを汚さないよう、印はコミットされない場所（.git の中）へ書く。
	r.commitFile("Makefile", "marker:\n\t@echo ran > \"$$(git rev-parse --git-dir)/gate-ran\"\n")
	res := r.runGate("repo-quality-gate.sh", r.noPluginEnv()...)
	if res.code != 0 || res.doc.Result != "pass" {
		t.Fatalf("code %d doc %+v\nstdout %s\nstderr %s", res.code, res.doc, res.out, res.errOut)
	}
	if res.doc.Gates == nil || res.doc.Gates.Gates["lint"].Status != "pass" || res.doc.Gates.Gates["test"].Status != "pass" || res.doc.Gates.Gates["typecheck"].Status != "skip" {
		t.Fatalf("gates = %+v", res.doc.Gates)
	}
	if _, err := os.Stat(filepath.Join(r.wt, ".git", "gate-ran")); err != nil {
		t.Fatalf("the declared test gate did not run: %v\n%s", err, res.errOut)
	}
}

// AC-6f24efe8: ゲートの dir か最上位の dir を含む宣言を、プラグインの版を読まずに実行する。HARNESS_PLUGIN_VERSION が 5.6.0 未満でも、
// プラグインの plugin.json が 5.5.0 でも undeclared にしない（いまの quality-gate は、同じ条件で undeclared にする）。
func TestRepoQualityGateAcceptsDirWithoutReadingThePluginVersion(t *testing.T) {
	t.Parallel()
	for _, decl := range []string{
		`{"test": {"cmd": "true", "dir": "sub"}}`,
		`{"dir": "sub", "test": "true"}`,
	} {
		t.Run(decl, func(t *testing.T) {
			r := newQGRepo(t)
			r.commitFile("sub/keep", "x\n")
			r.writeBase("quality-gate.json", decl+"\n")
			for _, v := range []string{"5.5.0", "4.9.0", "not-a-version", ""} {
				env := append(r.noPluginEnv(), "HARNESS_PLUGIN_VERSION="+v)
				res := r.runGate("repo-quality-gate.sh", env...)
				if res.code != 0 || res.doc.Result != "pass" {
					t.Fatalf("HARNESS_PLUGIN_VERSION=%q: code %d doc %+v\nstderr %s", v, res.code, res.doc, res.errOut)
				}
				if g := res.doc.Gates.Gates["test"]; g.Dir == nil || *g.Dir != "sub" {
					t.Fatalf("the test gate did not run in sub: %+v", res.doc.Gates.Gates)
				}
			}
			// 比べる相手: いまの quality-gate は、版が 5.6.0 未満のプラグインでは dir のある宣言を undeclared にする。
			set := pluginSets(t)[0]
			old := r.runGate("quality-gate.sh", "HARNESS_SCRIPTS_DIR="+set.dir, "HARNESS_PLUGIN_VERSION=5.5.0")
			if old.code != 0 || old.doc.Result != "undeclared" {
				t.Fatalf("quality-gate.sh with plugin 5.5.0 returned %q (exit %d); the comparison is meaningless", old.doc.Result, old.code)
			}
		})
	}
}

// copyScriptsTree は資材の scripts/ を新しい一時ディレクトリへ写して、その scripts/ のパスを返す（写しを書き換える試験用）。
func copyScriptsTree(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "scripts")
	src := abs(t, "assets/files/workflows/scripts")
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o755)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// AC-b56c5b20: repo-quality-gate が実行を許す実行系の一覧は、資材の写し（scripts/lib/command-allowlist.sh）から読む。
// プラグインの config/command-allowlist.txt を消しても結果は変わらず、写しの一覧を書き換えると結果が変わる。
func TestRepoQualityGateReadsTheAllowlistFromTheBundledCopy(t *testing.T) {
	t.Parallel()
	r := newQGRepo(t)
	r.writeBase("quality-gate.json", `{"test": "false"}`+"\n")

	// プラグインの許可の一覧を持たない置き場（HARNESS_SCRIPTS_DIR）でも、結果は同じ（false は一覧にあり、落ちるので fail）。
	noList := filepath.Join(t.TempDir(), "plugin", "scripts")
	writeFile(t, filepath.Join(noList, "quality-check-runner.sh"), "#!/bin/bash\nexit 99\n", 0o755)
	res := r.runGate("repo-quality-gate.sh", "HARNESS_SCRIPTS_DIR="+noList)
	if res.code != 0 || res.doc.Result != "fail" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	if _, err := os.Stat(filepath.Join(noList, "config", "command-allowlist.txt")); err == nil {
		t.Fatal("the fixture must not have the plugin allowlist")
	}

	// 写しの一覧から false を外すと、同じ宣言が拒否される（undeclared）。
	scripts := copyScriptsTree(t)
	list := filepath.Join(scripts, "lib", "command-allowlist.sh")
	b, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "false" {
			continue
		}
		kept = append(kept, line)
	}
	if len(kept) == len(strings.Split(string(b), "\n")) {
		t.Fatal("the bundled allowlist has no `false` entry; the test needs another executable")
	}
	if err := os.WriteFile(list, []byte(strings.Join(kept, "\n")), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(scripts, "repo-quality-gate.sh"), "--base", "main")
	cmd.Dir = r.wt
	cmd.Env = r.env(r.noPluginEnv()...)
	out, errOut, code := runCmd(cmd)
	var doc qgDoc
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Result != "undeclared" {
		t.Fatalf("an allowlist without false still allowed it: code %d\n%s\n%s", code, out, errOut)
	}

	// 写しの一覧を空にすると、何も実行させない（fail-closed）。
	if err := os.WriteFile(list, []byte("#!/bin/bash\nCMDSPEC_ALLOWLIST=''\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("bash", filepath.Join(scripts, "repo-quality-gate.sh"), "--base", "main")
	cmd.Dir = r.wt
	cmd.Env = r.env(r.noPluginEnv()...)
	out, errOut, code = runCmd(cmd)
	doc = qgDoc{}
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Result != "undeclared" {
		t.Fatalf("an empty allowlist still allowed it: code %d\n%s\n%s", code, out, errOut)
	}
}

// AC-b56c5b20（写しの忠実さ）: 資材の許可の一覧の写しは、手元のプラグイン（写した元の版 5.6.0 のときだけ）の config/command-allowlist.txt と同じ中身。
// 実物のプラグインが無い環境では飛ばす（写した元のコミットは internal/flow/README.md）。
func TestBundledAllowlistIsTheSameAsThePluginsList(t *testing.T) {
	t.Parallel()
	dir, version, reason, ok := realPlugin()
	if !ok {
		t.Skip(reason)
	}
	want, err := os.ReadFile(filepath.Join(dir, "config", "command-allowlist.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-c", `source "$1" && printf '%s' "$CMDSPEC_ALLOWLIST"`, "bash", abs(t, "assets/files/workflows/scripts/lib/command-allowlist.sh")).Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimRight(string(out), "\n") != strings.TrimRight(string(want), "\n") {
		t.Errorf("the bundled allowlist differs from the allowlist of claude-harness %s; if the plugin changed it, copy it again and update internal/flow/README.md", version)
	}
}

// AC-9f8379a3: ワークスペースの .flywheel/quality-gates.yaml に対象のリポジトリのリストがあるとき（HARNESS_WORKSPACE_QUALITY_GATE）、
// repo-quality-gate は宛先・home の宣言があってもそのリストで検査し、記録の declaration.source は workspace になる。
func TestRepoQualityGateRunsTheWorkspaceListAndRecordsSourceWorkspace(t *testing.T) {
	t.Parallel()
	r := newQGRepo(t)
	r.writeBase("quality-gate.json", `{"test": "echo from-base; false"}`+"\n")
	r.writeHome("quality-gate.json", `{"test": "echo from-home; false"}`+"\n")
	res := r.runGate("repo-quality-gate.sh", append(r.noPluginEnv(), "HARNESS_WORKSPACE_QUALITY_GATE="+qgWorkspaceProfile)...)
	d := res.doc.Declaration
	if res.code != 0 || res.doc.Result != "pass" || d.Source != "workspace" || d.Ref != "workspace:o/r" || d.Path != ".flywheel/quality-gates.yaml" {
		t.Fatalf("code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	// 比べる相手（いまの quality-gate）も同じ。
	old := r.runGate("quality-gate.sh", "HARNESS_WORKSPACE_QUALITY_GATE="+qgWorkspaceProfile)
	if a, b := comparableOf(old), comparableOf(res); !reflect.DeepEqual(a, b) {
		t.Fatalf("the two scripts disagree\nquality-gate.sh:      %+v\nrepo-quality-gate.sh: %+v", a, b)
	}
}

// 宣言を読む順（宛先 → home）は quality-gate と同じ（AC-55d774ce）: 宛先に無ければ home を読み、declaration.source は home になる。
func TestRepoQualityGateReadsTheBaseThenTheHomeDeclaration(t *testing.T) {
	t.Parallel()
	r := newQGRepo(t)
	home := r.writeHome("quality-gate.json", `{"test": "true"}`+"\n")
	res := r.runGate("repo-quality-gate.sh", r.noPluginEnv()...)
	if res.code != 0 || res.doc.Result != "pass" || res.doc.Declaration.Source != "home" || res.doc.Declaration.Path != home {
		t.Fatalf("home: code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
	r.writeBase("quality-gate.json", `{"test": "false"}`+"\n")
	res = r.runGate("repo-quality-gate.sh", r.noPluginEnv()...)
	if res.code != 0 || res.doc.Result != "fail" || res.doc.Declaration.Source != "base" {
		t.Fatalf("base: code %d doc %+v\nstderr %s", res.code, res.doc, res.errOut)
	}
}

// AC-e2557a0e の前提: repo-quality-gate.sh と lib/ の写し・pr-ci-wait.sh は、HARNESS_SCRIPTS_DIR とプラグインの版を読まない。
func TestNewScriptsDoNotReadThePluginLocationOrVersion(t *testing.T) {
	t.Parallel()
	for _, rel := range []string{"repo-quality-gate.sh", "pr-ci-wait.sh", "lib/quality-check-runner.sh", "lib/command-spec.sh", "lib/command-allowlist.sh",
		"lib/harness-common.sh", "lib/ci-wait.sh", "lib/ci-trigger.sh"} {
		b, err := os.ReadFile(filepath.Join(abs(t, "assets/files/workflows/scripts"), filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		// 命令として読む書き方（${HARNESS_SCRIPTS_DIR...}・$HARNESS_SCRIPTS_DIR・HARNESS_PLUGIN_VERSION の参照）が無いこと。コメントの説明は数えない。
		for n, line := range strings.Split(string(b), "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "#") {
				continue
			}
			for _, w := range []string{"HARNESS_SCRIPTS_DIR", "HARNESS_PLUGIN_VERSION", ".claude-plugin"} {
				if strings.Contains(code, w) {
					t.Errorf("%s:%d reads %s: %s", rel, n+1, w, code)
				}
			}
		}
	}
}
