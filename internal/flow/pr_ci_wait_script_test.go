package flow

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// scripts/pr-ci-wait.sh（ticket-v2 の ci。プラグインに頼らない CI 待ち）を、偽の gh と実際の git（bare の origin と作業ツリー）で動かす試験。
// 実物の GitHub は呼ばない。待ちは時計に頼らず、偽の gh が数える gh pr checks の呼び出しの手数で確かめる（POLL_SLEEP_CMD=true で眠らない）。
// いまの scripts/ci-wait-pr.sh（5.6.0 以上のプラグインの ci-wait.sh）と同じ偽の応答で動かして、結果を比べる。

// 偽の gh。FAKE_GH_DIR の下のファイルで応答を決め、呼ばれた引数を gh-calls に 1 行ずつ足す。
//
//	pr view: view.json を返す（view-missing があれば PR が無いときの失敗）
//	pr checks: checks/<呼び出しの番号> を返す（無ければ checks/last）。番号は checks.count
//	run view --json status: runstatus（無ければ completed）／ run view --log-failed: runlog
const ciFakeGH = `#!/bin/bash
d="$FAKE_GH_DIR"
echo "$*" >> "$d/gh-calls"
case "$1 $2" in
  "pr view")
    if [ -e "$d/view-missing" ]; then echo "no pull requests found" >&2; exit 1; fi
    cat "$d/view.json"; exit 0 ;;
  "pr checks")
    n=$(cat "$d/checks.count" 2>/dev/null || echo 0); n=$((n + 1)); echo "$n" > "$d/checks.count"
    f="$d/checks/$n"; [ -f "$f" ] || f="$d/checks/last"
    cat "$f"; exit 0 ;;
  "run view")
    case "$*" in
      *--log-failed*) cat "$d/runlog" 2>/dev/null; exit 0 ;;
      *--json*) if [ -f "$d/runstatus" ]; then cat "$d/runstatus"; else echo completed; fi; exit 0 ;;
    esac ;;
esac
echo "fake gh: unexpected call: $*" >&2
exit 1
`

const (
	ciPass    = `[{"name":"unit","state":"SUCCESS","bucket":"pass","description":"","workflow":"CI","link":"https://github.com/o/r/actions/runs/123/job/9"}]`
	ciFail    = `[{"name":"unit","state":"FAILURE","bucket":"fail","description":"","workflow":"CI","link":"https://github.com/o/r/actions/runs/123/job/9"}]`
	ciPending = `[{"name":"unit","state":"PENDING","bucket":"pending","description":"","workflow":"CI","link":"https://github.com/o/r/actions/runs/123/job/9"}]`
	ciNone    = `[]`
)

type ciRepo struct {
	*qgRepo
	bin, ghDir string
	schema     *workflow.OutputSchema
}

func newCIRepo(t *testing.T) *ciRepo {
	t.Helper()
	r := newQGRepo(t)
	c := &ciRepo{qgRepo: r, bin: filepath.Join(r.root, "fakebin"), ghDir: filepath.Join(r.root, "fake-gh")}
	writeFile(t, filepath.Join(c.bin, "gh"), ciFakeGH, 0o755)
	sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/ci-wait.json"))
	if err != nil {
		t.Fatal(err)
	}
	c.schema = sc
	c.setView()
	return c
}

func (c *ciRepo) setView() {
	c.t.Helper()
	writeFile(c.t, filepath.Join(c.ghDir, "view.json"), `{"number":7,"url":"https://github.com/o/r/pull/7","state":"OPEN"}`, 0o644)
}

// setChecks は gh pr checks の呼び出しごとの応答を並べる（呼び出しの数が並びより多ければ、最後の応答を返し続ける）。
func (c *ciRepo) setChecks(seq ...string) {
	c.t.Helper()
	if err := os.RemoveAll(filepath.Join(c.ghDir, "checks")); err != nil {
		c.t.Fatal(err)
	}
	for i, s := range seq {
		writeFile(c.t, filepath.Join(c.ghDir, "checks", strconv.Itoa(i+1)), s, 0o644)
	}
	writeFile(c.t, filepath.Join(c.ghDir, "checks", "last"), seq[len(seq)-1], 0o644)
}

func (c *ciRepo) reset() {
	c.t.Helper()
	for _, f := range []string{"gh-calls", "checks.count"} {
		if err := os.Remove(filepath.Join(c.ghDir, f)); err != nil && !os.IsNotExist(err) {
			c.t.Fatal(err)
		}
	}
}

// calls は gh の呼び出しのうち、引数の先頭が prefix のものの数。
func (c *ciRepo) calls(prefix string) int {
	b, _ := os.ReadFile(filepath.Join(c.ghDir, "gh-calls"))
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

type ciOut struct {
	stdout, stderr string
	code           int
	checksCalls    int
}

type ciDoc struct {
	CI                string `json:"ci"`
	FailureLogExcerpt string `json:"failure_log_excerpt"`
	PRNumber          *int   `json:"pr_number"`
	PRExists          bool   `json:"pr_exists"`
}

func (o ciOut) doc(t *testing.T) ciDoc {
	t.Helper()
	var d ciDoc
	if err := json.Unmarshal([]byte(o.stdout), &d); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s\nstderr: %s", err, o.stdout, o.stderr)
	}
	return d
}

// run は script（ci-wait-pr.sh か pr-ci-wait.sh）を --pr 7 --base main で動かす。exit 0 なら出力を schemas/ci-wait.json で検証する。
func (c *ciRepo) run(script string, args []string, extra ...string) ciOut {
	c.t.Helper()
	c.reset()
	cmd := exec.Command("bash", append([]string{filepath.Join(c.scripts, script), "--pr", "7", "--base", "main"}, args...)...)
	cmd.Dir = c.wt
	env := c.env(append([]string{"PATH=" + c.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "FAKE_GH_DIR=" + c.ghDir, "POLL_SLEEP_CMD=true"}, extra...)...)
	cmd.Env = env
	o := ciOut{}
	o.stdout, o.stderr, o.code = runCmd(cmd)
	o.checksCalls = c.calls("pr checks")
	if o.code == 0 {
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(o.stdout))
		if err != nil {
			c.t.Fatalf("stdout is not JSON: %v\n%s", err, o.stdout)
		}
		if err := c.schema.Validate(v); err != nil {
			c.t.Fatalf("output does not match schemas/ci-wait.json: %v\n%s", err, o.stdout)
		}
	}
	return o
}

// runNew は pr-ci-wait.sh を、プラグインを指さない環境（HARNESS_SCRIPTS_DIR が実在しない・版が 0.0.0）で動かす。
func (c *ciRepo) runNew(args []string) ciOut {
	return c.run("pr-ci-wait.sh", args, c.noPluginEnv()...)
}

// ciCases は、偽の gh の応答ごとの場合。want は ci-wait-pr.sh と pr-ci-wait.sh が返す ci、checks は gh pr checks を呼ぶ手数。
var ciCases = []struct {
	acs, name  string
	checks     []string
	runLog     string
	args       []string
	want       string
	checkCalls int
}{
	{"AC-2bca612d", "green", []string{ciPass}, "", nil, "green", 1},
	{"AC-6ce051bb", "red-with-log", []string{ciFail}, "FAIL: TestUnit\nthe real failure reason\n", nil, "red", 1},
	{"AC-5cffb2b0", "red-without-log", []string{ciFail}, "", nil, "red_no_log", 1},
	// --timeout 60 --interval 30 は 3 回（60/30+1）取っても終わらなければ timeout。
	{"AC-9d4e20be", "timeout", []string{ciPending}, "", []string{"--timeout", "60", "--interval", "30"}, "timeout", 3},
	// チェックが 0 件のまま 30 秒間隔で 120 秒分（4 回の間）続いたら none。5 回目の取得で確定する。
	{"AC-5551d7b0", "none-after-the-confirmation", []string{ciNone}, "", []string{"--interval", "30"}, "none", 5},
	// チェックが 0 件のあと現れたら、none にせず、現れたチェックの結果を返す。
	{"AC-5551d7b0", "checks-appear-later", []string{ciNone, ciNone, ciPass}, "", []string{"--interval", "30"}, "green", 3},
}

func (c *ciRepo) prepare(checks []string, runLog string) {
	c.t.Helper()
	c.setChecks(checks...)
	_ = os.Remove(filepath.Join(c.ghDir, "runlog"))
	if runLog != "" {
		writeFile(c.t, filepath.Join(c.ghDir, "runlog"), runLog, 0o644)
	}
}

// AC-2bca612d・AC-6ce051bb・AC-5cffb2b0・AC-9d4e20be・AC-5551d7b0: pr-ci-wait は、いまの ci-wait-pr（5.6.0 以上のプラグインの ci-wait.sh）と同じ偽の応答に対して、
// 同じ出力（schemas/ci-wait.json の形）・同じ終了コード・同じ gh pr checks の手数で、green・red・red_no_log・timeout・none を返す。
func TestPRCIWaitReturnsWhatCIWaitPRReturns(t *testing.T) {
	t.Parallel()
	for _, set := range pluginSets(t) {
		for _, tc := range ciCases {
			t.Run(set.name+"/"+tc.name, func(t *testing.T) {
				c := newCIRepo(t)
				c.prepare(tc.checks, tc.runLog)
				old := c.run("ci-wait-pr.sh", tc.args, "HARNESS_SCRIPTS_DIR="+set.dir)
				c.prepare(tc.checks, tc.runLog)
				now := c.runNew(tc.args)
				for who, o := range map[string]ciOut{"ci-wait-pr.sh": old, "pr-ci-wait.sh": now} {
					if o.code != 0 || o.doc(t).CI != tc.want {
						t.Fatalf("%s: %s returned %q (exit %d), want %q\n%s\n%s", tc.acs, who, o.doc(t).CI, o.code, tc.want, o.stdout, o.stderr)
					}
					if o.checksCalls != tc.checkCalls {
						t.Errorf("%s: %s called gh pr checks %d times, want %d", tc.acs, who, o.checksCalls, tc.checkCalls)
					}
				}
				if old.stdout != now.stdout {
					t.Errorf("%s: the outputs differ\nci-wait-pr.sh: %s\npr-ci-wait.sh: %s", tc.acs, old.stdout, now.stdout)
				}
				if tc.want == "red" && !strings.Contains(now.doc(t).FailureLogExcerpt, "the real failure reason") {
					t.Errorf("the failure log is missing from the output: %s", now.stdout)
				}
			})
		}
	}
}

// AC-bae8edc2: HARNESS_SCRIPTS_DIR を存在しないディレクトリにしても、pr-ci-wait はチェックが成功した PR で green を返す（プラグインの版も読まない）。
func TestPRCIWaitDoesNotNeedThePlugin(t *testing.T) {
	t.Parallel()
	c := newCIRepo(t)
	c.setChecks(ciPass)
	o := c.runNew(nil)
	if o.code != 0 || o.doc(t).CI != "green" {
		t.Fatalf("exit %d\n%s\n%s", o.code, o.stdout, o.stderr)
	}
	if _, err := os.Stat(filepath.Join(c.root, "no-such-plugin")); err == nil {
		t.Fatal("the fixture must not have a plugin directory")
	}
}

// AC-37ed9433: 宛先の .claude-harness/ci.json が {"trigger": "after-merge"} のとき、pr-ci-wait はチェックを待たずに skipped を返す
// （gh pr checks を 1 回も呼ばない。PR の存在だけを確かめる）。いまの ci-wait-pr と同じ。
func TestPRCIWaitSkipsWhenTheBaseDeclaresAfterMerge(t *testing.T) {
	t.Parallel()
	for _, set := range pluginSets(t) {
		t.Run(set.name, func(t *testing.T) {
			c := newCIRepo(t)
			c.writeBase("ci.json", `{"trigger": "after-merge"}`+"\n")
			c.setChecks(ciPending)
			old := c.run("ci-wait-pr.sh", nil, "HARNESS_SCRIPTS_DIR="+set.dir)
			c.setChecks(ciPending)
			now := c.runNew(nil)
			for who, o := range map[string]ciOut{"ci-wait-pr.sh": old, "pr-ci-wait.sh": now} {
				if o.code != 0 || o.doc(t).CI != "skipped" || o.checksCalls != 0 || c.calls("pr view") != 1 {
					t.Fatalf("%s: exit %d checks %d pr view %d\n%s\n%s", who, o.code, o.checksCalls, c.calls("pr view"), o.stdout, o.stderr)
				}
			}
			if old.stdout != now.stdout {
				t.Errorf("the outputs differ\nci-wait-pr.sh: %s\npr-ci-wait.sh: %s", old.stdout, now.stdout)
			}
		})
	}
}

// AC-f128cb89・AC-55d774ce: 宛先の .claude-harness/ci.json が無い・per-push・宣言の形でないとき、pr-ci-wait はチェックを待つ
// （gh pr checks を呼び、チェックの結果を返す）。いまの ci-wait-pr と同じ。home に after-merge の宣言があっても、宛先に宣言が無ければ home を読む（home が after-merge なら skipped）。
func TestPRCIWaitWaitsForTheChecksUnlessTheDeclarationIsAfterMerge(t *testing.T) {
	t.Parallel()
	for _, set := range pluginSets(t) {
		for _, decl := range []string{"", `{"trigger": "per-push"}`, `{}`, `{"trigger": "weekly"}`, `["after-merge"]`, `{"trigger": "after-merge"`, `not json`} {
			t.Run(set.name+"/"+decl, func(t *testing.T) {
				c := newCIRepo(t)
				if decl != "" {
					c.writeBase("ci.json", decl+"\n")
				}
				c.setChecks(ciPass)
				old := c.run("ci-wait-pr.sh", nil, "HARNESS_SCRIPTS_DIR="+set.dir)
				c.setChecks(ciPass)
				now := c.runNew(nil)
				for who, o := range map[string]ciOut{"ci-wait-pr.sh": old, "pr-ci-wait.sh": now} {
					if o.code != 0 || o.doc(t).CI != "green" || o.checksCalls != 1 {
						t.Fatalf("%s: exit %d checks %d\n%s\n%s", who, o.code, o.checksCalls, o.stdout, o.stderr)
					}
				}
				if old.stdout != now.stdout {
					t.Errorf("the outputs differ\nci-wait-pr.sh: %s\npr-ci-wait.sh: %s", old.stdout, now.stdout)
				}
			})
		}
	}
}

// AC-55d774ce: 宛先に宣言が無いとき、利用者の home の ci.json を読む（読む順は宛先 → home。いまの ci-wait-pr と同じ）。
func TestPRCIWaitReadsTheHomeDeclarationWhenTheBaseHasNone(t *testing.T) {
	t.Parallel()
	c := newCIRepo(t)
	c.writeHome("ci.json", `{"trigger": "after-merge"}`+"\n")
	c.setChecks(ciPending)
	o := c.runNew(nil)
	if o.code != 0 || o.doc(t).CI != "skipped" || o.checksCalls != 0 {
		t.Fatalf("home after-merge: exit %d checks %d\n%s\n%s", o.code, o.checksCalls, o.stdout, o.stderr)
	}
	// 宛先に宣言（per-push）が在れば、home の after-merge は読まない。
	c.writeBase("ci.json", `{"trigger": "per-push"}`+"\n")
	c.setChecks(ciPass)
	o = c.runNew(nil)
	if o.code != 0 || o.doc(t).CI != "green" || o.checksCalls != 1 {
		t.Fatalf("base per-push: exit %d checks %d\n%s\n%s", o.code, o.checksCalls, o.stdout, o.stderr)
	}
}

// AC-b3f096e0: PR が見つからないとき、pr-ci-wait は none を返さず、0 でない終了コードで終わる（ステップの誤りになる）。
// 宣言が after-merge のときも、待つときも同じ。いまの ci-wait-pr と同じ。
func TestPRCIWaitFailsWhenThePRIsNotFound(t *testing.T) {
	t.Parallel()
	for _, set := range pluginSets(t) {
		for _, decl := range []string{"", `{"trigger": "after-merge"}`} {
			t.Run(set.name+"/"+decl, func(t *testing.T) {
				c := newCIRepo(t)
				if decl != "" {
					c.writeBase("ci.json", decl+"\n")
				}
				c.setChecks(ciNone)
				writeFile(t, filepath.Join(c.ghDir, "view-missing"), "", 0o644)
				old := c.run("ci-wait-pr.sh", nil, "HARNESS_SCRIPTS_DIR="+set.dir)
				now := c.runNew(nil)
				for who, o := range map[string]ciOut{"ci-wait-pr.sh": old, "pr-ci-wait.sh": now} {
					if o.code == 0 || strings.Contains(o.stdout, `"none"`) || o.checksCalls != 0 {
						t.Fatalf("%s: exit %d checks %d\n%s\n%s", who, o.code, o.checksCalls, o.stdout, o.stderr)
					}
				}
			})
		}
	}
}

// 入力の誤りは 2 で終わる（--pr が正の整数でない・知らない引数）。いまの ci-wait-pr と同じ。
func TestPRCIWaitRejectsBadArguments(t *testing.T) {
	t.Parallel()
	c := newCIRepo(t)
	for _, args := range [][]string{{"--pr", "0"}, {"--pr", "x"}, {"--bogus", "1"}} {
		cmd := exec.Command("bash", append([]string{filepath.Join(c.scripts, "pr-ci-wait.sh")}, args...)...)
		cmd.Dir = c.wt
		cmd.Env = c.env(c.noPluginEnv()...)
		if _, _, code := runCmd(cmd); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
