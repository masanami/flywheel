package flow

// 利用者のスクリプト（ワークスペースの定義の kind: command のステップの run が指す、利用者が置いたスクリプト）の試験。
// 各試験のコメントの AC-… は、docs/features/flow-customization.md の受入基準「利用者のスクリプト（S6）」の識別子。
// 実物の GitHub は呼ばない（偽のプラグイン・一時のリポジトリ・一時のワークスペースだけを使う）。

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// usFlowYAML は、作業ツリーを受け取って（workspace）利用者のスクリプト run を呼ぶ 1 ステップ（notify）だけの定義。
// 終了コード 0 は ok（成功で終わる）、3 は other（失敗で終わる）。
func usFlowYAML(id, run string) string {
	return fmt.Sprintf(`schema: harness.workflow/v1
id: %s
description: 利用者のスクリプトの試験
inputs:
  worktree: { type: string }
limits:
  budget_usd: 5
steps:
  workspace:
    kind: workspace
    action: acquire
    with: { key: us, branch: feature/us, base: main, provided: $inputs.worktree }
    on:
      provided: notify
      created: notify
      reused: notify
      conflict: { fail: worktree_conflict }
  notify:
    kind: command
    run: %s
    with: { greeting: hello, count: 3 }
    exit: { 0: ok, 3: other }
    timeout: 1m
    on:
      ok: { done: notified }
      other: { fail: other_exit }
`, id, run)
}

// usWaitFlowYAML は、利用者のスクリプトを呼ぶ 2 つのステップ（first・second）の間に、人の入力を待つ関門を置いた定義。
func usWaitFlowYAML(id, run string) string {
	return fmt.Sprintf(`schema: harness.workflow/v1
id: %s
description: 利用者のスクリプトの試験（途中で待つ）
inputs:
  worktree: { type: string }
limits:
  budget_usd: 5
steps:
  workspace:
    kind: workspace
    action: acquire
    with: { key: us, branch: feature/us, base: main, provided: $inputs.worktree }
    on:
      provided: first
      created: first
      reused: first
      conflict: { fail: worktree_conflict }
  first:
    kind: command
    run: %s
    exit: { 0: ok }
    timeout: 1m
    on: { ok: wait }
  wait:
    kind: gate
    type: input
    decider: any
    requested_action: go on
    inputs: [go]
    on:
      go: { goto: second }
  second:
    kind: command
    run: %s
    exit: { 0: ok }
    timeout: 1m
    on: { ok: { done: finished } }
`, id, run, run)
}

// usPutFlow は定義を、ファイルの形（layout が file）かフォルダーの形（folder）で置き、スクリプトの置き場を返す。
func (f *fixture) usPutFlow(layout, id, yaml string) (def, scriptsDir string) {
	f.t.Helper()
	if layout == layoutFolder {
		dir := filepath.Join(FlowsDir(f.ws), id)
		writeFile(f.t, filepath.Join(dir, "flow.yaml"), yaml, 0o644)
		return filepath.Join(dir, "flow.yaml"), filepath.Join(dir, "scripts")
	}
	def = filepath.Join(FlowsDir(f.ws), id+".yaml")
	writeFile(f.t, def, yaml, 0o644)
	return def, filepath.Join(FlowsDir(f.ws), "scripts")
}

// usWorktree は、リポジトリの作業ブランチ feature/us の作業ツリーを払い出し、そのパスを返す。
func (f *fixture) usWorktree() string {
	f.t.Helper()
	wt := filepath.Join(f.root, "us-worktree")
	git(f.t, f.repo, "worktree", "add", "-q", "-b", "feature/us", wt, "main")
	resolved, err := filepath.EvalSymlinks(wt)
	if err != nil {
		f.t.Fatal(err)
	}
	return resolved
}

// usStart は id の定義を worktree を渡して始め、契約を返す。
func (f *fixture) usStart(id, worktree string) (contractDoc, int) {
	f.t.Helper()
	env, out, errb := f.env()
	var inputs []string
	if worktree != "" {
		inputs = []string{"worktree=" + worktree}
	}
	code := Start(env, StartOptions{Name: id, Inputs: inputs, PermissionMode: "auto", DelegatedRun: "R-us"})
	if code != ExitOK && out.Len() == 0 {
		f.t.Logf("start stderr: %s", errb)
	}
	return decodeDoc(f.t, out.String()), code
}

// usSystemScript は、検査と実行が使うシステムのスクリプト rel（scripts/ からの相対）の、展開済みのパスを返す。
func (f *fixture) usSystemScript(rel string) string {
	f.t.Helper()
	env, _, _ := f.env()
	layout, err := ensureAssets(env.withDefaults())
	if err != nil {
		f.t.Fatal(err)
	}
	return filepath.Join(layout.WorkflowDir, "scripts", filepath.FromSlash(rel))
}

// usProblemsText は検査の誤りを 1 つの文字列にする。
func usProblemsText(d checkDefinition) string {
	var b strings.Builder
	for _, p := range d.Problems {
		fmt.Fprintf(&b, "%s:%d: %s\n", p.File, p.Line, p.Message)
	}
	return b.String()
}

// usRecordScript は、呼ばれたときの作業ディレクトリ・引数・環境・読み込んだ隣のスクリプトの値・標準出力と標準エラーを marker へ書くスクリプト。
func usRecordScript(marker, version string) string {
	return fmt.Sprintf(`#!/bin/bash
set -eu
. "$(dirname "$0")/lib/common.sh"
{
  echo "version=%s"
  echo "cwd=$(pwd -P)"
  printf 'args:'; printf ' [%%s]' "$@"; echo
  echo "qg=${HARNESS_WORKSPACE_QUALITY_GATE-UNSET}"
  echo "run_dir=${HARNESS_RUN_DIR-UNSET}"
  echo "common=$COMMON_VALUE"
  echo "self=$0"
} >> %q
echo "stdout-line"
echo "stderr-line" >&2
`, version, marker)
}

// usSetup は ファイルの形・フォルダーの形のどちらでも、run: notify のフローを置き、置き場に notify.sh と lib/common.sh を置く。
func (f *fixture) usSetup(layout, id, marker string) (worktree, scriptsDir string) {
	f.t.Helper()
	_, scriptsDir = f.usPutFlow(layout, id, usFlowYAML(id, "notify"))
	writeFile(f.t, filepath.Join(scriptsDir, "notify.sh"), usRecordScript(marker, "A"), 0o644)
	writeFile(f.t, filepath.Join(scriptsDir, "lib", "common.sh"), "COMMON_VALUE=from-common\n", 0o644)
	return f.usWorktree(), scriptsDir
}

// 置き場の scripts/ があるだけでは、検査も開始も誤りにしない（フォルダーの形は、そのフォルダーの scripts/）。
func TestUserScriptsDirAloneIsNotAnError(t *testing.T) { // AC-a4335872・AC-c33a2109
	t.Parallel()
	for _, layout := range []string{layoutFile, layoutFolder} {
		t.Run(layout, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			var scripts string
			if layout == layoutFile {
				f.placeFlow("hello", "hello")
				scripts = filepath.Join(FlowsDir(f.ws), "scripts")
			} else {
				scripts = filepath.Join(f.folderFlow("hello"), "scripts")
			}
			writeFile(t, filepath.Join(scripts, "unused.sh"), "echo unused\n", 0o644)
			writeFile(t, filepath.Join(scripts, "lib", "unused.sh"), "echo unused\n", 0o644)
			if d := f.checkName("hello"); !d.OK {
				t.Fatalf("check = %s", usProblemsText(d))
			}
			f.respond(1, syncResolved(0.2))
			d, errOut, code := f.startFlow("hello")
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
			}
			f.waitState(*d.RunID, "waiting")
			f.waitRunnerExit(*d.RunID)
		})
	}
}

// ファイルの形は共有の .flywheel/flows/scripts/<名前>.sh を、フォルダーの形はそのフォルダーの scripts/<名前>.sh を、
// 作業ツリーをカレントにして、with の値を --<名前> <値> で渡して実行する。置き場から "$(dirname "$0")/lib/…" で読み込むスクリプトも
// その書き方で読める。環境に HARNESS_WORKSPACE_QUALITY_GATE は無い。標準出力・標準エラーは実行の記録のログに残る。終了コード 0 は表の ok で次へ進む。
func TestUserScriptRunsInTheWorktreeWithArgumentsAndNoQualityGateEnv(t *testing.T) { // AC-c0cd7245・AC-e1c5a97d・AC-d33b2028・AC-20dd2199・AC-050be7ee・AC-87e9c53b・AC-76ab08d3・AC-78a300a0
	t.Parallel()
	for _, layout := range []string{layoutFile, layoutFolder} {
		t.Run(layout, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.setEnv("HARNESS_WORKSPACE_QUALITY_GATE", `{"leak":true}`)
			marker := filepath.Join(f.root, "marker")
			wt, _ := f.usSetup(layout, "us-run", marker)
			if d := f.checkName("us-run"); !d.OK {
				t.Fatalf("check = %s", usProblemsText(d))
			}
			d, code := f.usStart("us-run", wt)
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)", code, d)
			}
			id := *d.RunID
			f.waitState(id, "succeeded")
			f.waitRunnerExit(id)

			got := readText(t, marker)
			copyDir := filepath.Join(runsDir(f.ws), id, runstate.DefinitionDir)
			for _, want := range []string{
				"version=A\n",
				"cwd=" + wt + "\n",
				"args: [--greeting] [hello] [--count] [3]\n",
				"qg=UNSET\n",
				"common=from-common\n",
				"self=" + filepath.Join(copyDir, "scripts", "notify.sh") + "\n",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("the script's record lacks %q:\n%s", want, got)
				}
			}
			if !strings.Contains(got, "run_dir="+filepath.Join(runsDir(f.ws), id)+"\n") {
				t.Errorf("the script did not get HARNESS_RUN_DIR:\n%s", got)
			}
			if out := readText(t, filepath.Join(runsDir(f.ws), id, "logs", "notify.1.stdout")); out != "stdout-line\n" {
				t.Errorf("logs/notify.1.stdout = %q", out)
			}
			if out := readText(t, filepath.Join(runsDir(f.ws), id, "logs", "notify.1.stderr")); out != "stderr-line\n" {
				t.Errorf("logs/notify.1.stderr = %q", out)
			}
		})
	}
}

// exit の表の、ok 以外の行（3 → other）にも従って次へ進む。出力の JSON は要らない。
func TestUserScriptExitTableDecidesTheNextStep(t *testing.T) { // AC-76ab08d3
	t.Parallel()
	f := newFixture(t, "5.3.0")
	_, scripts := f.usPutFlow(layoutFile, "us-exit", usFlowYAML("us-exit", "notify"))
	writeFile(t, filepath.Join(scripts, "notify.sh"), "#!/bin/bash\nexit 3\n", 0o644)
	d, code := f.usStart("us-exit", f.usWorktree())
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d (%+v)", code, d)
	}
	f.waitRunnerExit(*d.RunID)
	if w := f.status(*d.RunID); w.State != "failed" || !strings.Contains(w.Summary, "other_exit") {
		t.Errorf("status = %s (%s), want failed by other_exit", w.State, w.Summary)
	}
}

// output にシステムの出力の型を書いたステップは、標準出力の JSON をその型で確かめ、合わなければ型に合わない出力にする。
func TestUserScriptOutputIsCheckedAgainstTheSystemSchema(t *testing.T) { // AC-9caec71e
	t.Parallel()
	yaml := func(id string) string {
		return fmt.Sprintf(`schema: harness.workflow/v1
id: %s
description: 出力の型の試験
limits:
  budget_usd: 5
steps:
  notify:
    kind: command
    run: branch
    with: { key: task-1 }
    output: schemas/ticket-light-branch.json
    timeout: 1m
    on:
      ok: { done: branched }
`, id)
	}
	for name, tc := range map[string]struct{ stdout, state, summary string }{
		"valid":   {`{"outcome":"ok","branch":"feature/x"}`, "succeeded", ""},
		"invalid": {`{"outcome":"ok","branch":3}`, "failed", "invalid_output"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			_, scripts := f.usPutFlow(layoutFile, "us-schema", yaml("us-schema"))
			writeFile(t, filepath.Join(scripts, "branch.sh"), "#!/bin/bash\necho '"+tc.stdout+"'\n", 0o644)
			if d := f.checkName("us-schema"); !d.OK {
				t.Fatalf("check = %s", usProblemsText(d))
			}
			d, code := f.usStart("us-schema", "")
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)", code, d)
			}
			f.waitRunnerExit(*d.RunID)
			w := f.status(*d.RunID)
			if w.State != tc.state || !strings.Contains(w.Summary, tc.summary) {
				t.Errorf("status = %s (%s), want %s containing %q", w.State, w.Summary, tc.state, tc.summary)
			}
		})
	}
}

// フォルダーの形の run は、共有の .flywheel/flows/scripts/<名前>.sh にだけあるスクリプトを使わず、検査も開始も通らない。
func TestFolderDefinitionDoesNotFallBackToTheSharedScripts(t *testing.T) { // AC-faddc827
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.usPutFlow(layoutFolder, "us-folder", usFlowYAML("us-folder", "notify"))
	writeFile(t, filepath.Join(FlowsDir(f.ws), "scripts", "notify.sh"), "#!/bin/bash\nexit 0\n", 0o644)
	d := f.checkName("us-folder")
	if d.OK || !strings.Contains(usProblemsText(d), `run "notify"`) {
		t.Errorf("check = ok %v\n%s", d.OK, usProblemsText(d))
	}
	f.assertNotStarted("us-folder", `run "notify"`)
}

// システムの定義の run は、共有の .flywheel/flows/scripts/ に同じ名前のスクリプトがあっても、それを実行しない。
func TestBuiltinDefinitionIgnoresTheWorkspaceScripts(t *testing.T) { // AC-831b0281
	t.Parallel()
	f := newFixture(t, "5.3.0")
	marker := filepath.Join(f.root, "used")
	for _, name := range []string{"resolve-ticket", "ticket-light-branch", "quality-gate", "ci-wait-pr"} {
		writeFile(t, filepath.Join(FlowsDir(f.ws), "scripts", name+".sh"), "#!/bin/bash\necho "+name+" >> "+marker+"\nexit 1\n", 0o644)
	}
	f.runToReview()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a workspace script ran for a built-in definition (%v):\n%s", err, readText(t, marker))
	}
}

// 利用者のスクリプトの名前がシステムのスクリプトと同じとき、検査も開始も通らず、検査は 2 つのファイルのパスを理由に出す。
func TestUserScriptNamedLikeASystemScriptIsRejectedWithBothPaths(t *testing.T) { // AC-d58b7362・AC-a2d62065
	t.Parallel()
	for _, layout := range []string{layoutFile, layoutFolder} {
		t.Run(layout, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			_, scripts := f.usPutFlow(layout, "us-dup", usFlowYAML("us-dup", "ticket-light-branch"))
			user := filepath.Join(scripts, "ticket-light-branch.sh")
			writeFile(t, user, "#!/bin/bash\nexit 0\n", 0o644)
			d := f.checkName("us-dup")
			text := usProblemsText(d)
			system := f.usSystemScript("ticket-light-branch.sh")
			if d.OK || !strings.Contains(text, user) || !strings.Contains(text, system) {
				t.Errorf("check = ok %v, want both %s and %s in the reason\n%s", d.OK, user, system, text)
			}
			f.assertNotStarted("us-dup", user)
		})
	}
}

// 利用者のスクリプトから辿る置き場のスクリプトの相対パスがシステムのスクリプト（lib/declarations.sh）と同じとき、検査を通らない。
// 置いていなければ、辿る先はシステムのもの（写しの中の同じ相対パス）で、検査を通る。
func TestUserScriptReachingASystemScriptPathIsRejected(t *testing.T) { // AC-13618ec3
	t.Parallel()
	f := newFixture(t, "5.3.0")
	_, scripts := f.usPutFlow(layoutFile, "us-sib", usFlowYAML("us-sib", "notify"))
	writeFile(t, filepath.Join(scripts, "notify.sh"), "#!/bin/bash\n. \"$(dirname \"$0\")/lib/declarations.sh\"\n", 0o644)
	if d := f.checkName("us-sib"); !d.OK {
		t.Fatalf("without the user's own lib/declarations.sh, check = %s", usProblemsText(d))
	}
	user := filepath.Join(scripts, "lib", "declarations.sh")
	writeFile(t, user, "echo mine\n", 0o644)
	d := f.checkName("us-sib")
	text := usProblemsText(d)
	system := f.usSystemScript("lib/declarations.sh")
	if d.OK || !strings.Contains(text, user) || !strings.Contains(text, system) {
		t.Errorf("check = ok %v, want both %s and %s in the reason\n%s", d.OK, user, system, text)
	}
	f.assertNotStarted("us-sib", user)
}

// 辿る書き方は bash の解決と同じ基準（呼ぶスクリプトのあるディレクトリ）で読む。"$(dirname "$0")/../scripts/lib/declarations.sh" は
// scripts/lib/declarations.sh を指すので、置き場に同じ相対パスのスクリプトがあれば名前の重なりで落ちる。scripts/ の外を指す書き方
// （"$(dirname "$0")/../helpers.sh"）は、実行の時に写しの外を読むので、検査の誤りにする。
func TestUserScriptReferenceIsResolvedLikeBashAndMustStayInScripts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	_, scripts := f.usPutFlow(layoutFile, "us-ref", usFlowYAML("us-ref", "notify"))
	notify := filepath.Join(scripts, "notify.sh")
	writeFile(t, notify, "#!/bin/bash\n. \"$(dirname \"$0\")/../scripts/lib/declarations.sh\"\n", 0o644)
	if d := f.checkName("us-ref"); !d.OK {
		t.Fatalf("a reference to the system script only: %s", usProblemsText(d))
	}
	user := filepath.Join(scripts, "lib", "declarations.sh")
	writeFile(t, user, "echo mine\n", 0o644)
	d := f.checkName("us-ref")
	if text := usProblemsText(d); d.OK || !strings.Contains(text, user) || !strings.Contains(text, f.usSystemScript("lib/declarations.sh")) {
		t.Errorf("the overlap through ../scripts/ was not reported: ok %v\n%s", d.OK, text)
	}

	writeFile(t, notify, "#!/bin/bash\n. \"$(dirname \"$0\")/../helpers.sh\"\n", 0o644)
	if err := os.Remove(user); err != nil {
		t.Fatal(err)
	}
	d = f.checkName("us-ref")
	if text := usProblemsText(d); d.OK || !strings.Contains(text, notify) || !strings.Contains(text, "scripts/ の外") {
		t.Errorf("a reference leaving scripts/ passed the check: ok %v\n%s", d.OK, text)
	}
	f.assertNotStarted("us-ref", "scripts/ の外")
}

// 共有の scripts/ の中のシンボリックリンクは、共有の置き場を読むファイルの形の定義だけを誤りにする。フォルダーの形の定義と、
// システムのフローの複製は、共有の scripts/ の中を読まないので影響を受けない。共有の scripts/ そのものがシンボリックリンクなら、
// どちらも置き場の誤りにする（いまの prompts/ と同じ）。
func TestSharedScriptsContentsOnlyAffectFileFormDefinitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("tom-standard")
	shared := filepath.Join(FlowsDir(f.ws), "scripts")
	writeFile(t, filepath.Join(shared, "ok.sh"), "echo ok\n", 0o644)
	link := filepath.Join(shared, "link.sh")
	if err := os.Symlink(filepath.Join(t.TempDir(), "x.sh"), link); err != nil {
		t.Fatal(err)
	}
	if d := f.checkName("hello"); d.OK || !hasProblem(d, link, "シンボリックリンク") {
		t.Errorf("file form: ok %v\n%s", d.OK, usProblemsText(d))
	}
	if d := f.checkName("tom-standard"); !d.OK {
		t.Errorf("folder form was affected by the shared scripts/: %s", usProblemsText(d))
	}
	if dir := f.copyFlow("ticket-light", "ticket-light-mine"); dir == "" {
		t.Error("copy of a system flow failed")
	}
	f.respond(1, syncResolved(0.2))
	d, errOut, code := f.startFlow("tom-standard")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start of the folder form: exit %d (%+v)\n%s", code, d, errOut)
	}
	f.waitState(*d.RunID, "waiting")
	f.waitRunnerExit(*d.RunID)
}

// 利用者のスクリプトの名前がプラグインのスクリプトと同じとき、検査を通らず、2 つのファイルのパスを出す。
func TestUserScriptNamedLikeAPluginScriptIsRejected(t *testing.T) { // AC-6e653019
	t.Parallel()
	f := newFixture(t, "5.3.0")
	_, scripts := f.usPutFlow(layoutFile, "us-plug", usFlowYAML("us-plug", "ci-wait"))
	user := filepath.Join(scripts, "ci-wait.sh")
	writeFile(t, user, "#!/bin/bash\nexit 0\n", 0o644)
	plugin := filepath.Join(f.plugin, "scripts", "ci-wait.sh")
	d := f.checkName("us-plug")
	if text := usProblemsText(d); d.OK || !strings.Contains(text, user) || !strings.Contains(text, plugin) {
		t.Errorf("check = ok %v\n%s", d.OK, text)
	}
	f.assertNotStarted("us-plug", user, plugin)
	// 置き場に無ければ、プラグインのスクリプトを指すだけで検査を通る（いまと同じ）。
	if err := os.Remove(user); err != nil {
		t.Fatal(err)
	}
	if d := f.checkName("us-plug"); !d.OK {
		t.Errorf("a run naming only the plugin script: %s", usProblemsText(d))
	}
}

// システム・プラグイン・置き場のどこにも無い名前の run は、検査も開始も通らない。
func TestRunNamingNoScriptIsRejected(t *testing.T) { // AC-2873f7c3
	t.Parallel()
	for _, layout := range []string{layoutFile, layoutFolder} {
		t.Run(layout, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.usPutFlow(layout, "us-none", usFlowYAML("us-none", "nowhere"))
			d := f.checkName("us-none")
			if d.OK || !strings.Contains(usProblemsText(d), `run "nowhere"`) {
				t.Errorf("check = ok %v\n%s", d.OK, usProblemsText(d))
			}
			f.assertNotStarted("us-none", `run "nowhere"`)
		})
	}
}

// 置き場の scripts/ か、その中のファイル・サブディレクトリがシンボリックリンクなら、置き場の外を読まずに検査も開始も誤りにする。
func TestUserScriptsSymlinksAreRejected(t *testing.T) { // AC-a96aca5a・AC-32902ebe
	t.Parallel()
	outside := func(t *testing.T) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "outside")
		writeFile(t, filepath.Join(p, "x.sh"), "echo outside\n", 0o644)
		return p
	}
	cases := map[string]func(t *testing.T, scripts string){
		"directory": func(t *testing.T, scripts string) {
			if err := os.Symlink(outside(t), scripts); err != nil {
				t.Fatal(err)
			}
		},
		"file": func(t *testing.T, scripts string) {
			writeFile(t, filepath.Join(scripts, "ok.sh"), "echo ok\n", 0o644)
			if err := os.Symlink(filepath.Join(outside(t), "x.sh"), filepath.Join(scripts, "link.sh")); err != nil {
				t.Fatal(err)
			}
		},
		"subdirectory": func(t *testing.T, scripts string) {
			writeFile(t, filepath.Join(scripts, "ok.sh"), "echo ok\n", 0o644)
			if err := os.Symlink(outside(t), filepath.Join(scripts, "lib")); err != nil {
				t.Fatal(err)
			}
		},
		"file in a subdirectory": func(t *testing.T, scripts string) {
			writeFile(t, filepath.Join(scripts, "lib", "ok.sh"), "echo ok\n", 0o644)
			if err := os.Symlink(filepath.Join(outside(t), "x.sh"), filepath.Join(scripts, "lib", "link.sh")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for _, layout := range []string{layoutFile, layoutFolder} {
		for name, set := range cases {
			t.Run(layout+"/"+name, func(t *testing.T) {
				f := newFixture(t, "5.3.0")
				var scripts string
				if layout == layoutFile {
					f.placeFlow("hello", "hello")
					scripts = filepath.Join(FlowsDir(f.ws), "scripts")
				} else {
					scripts = filepath.Join(f.folderFlow("hello"), "scripts")
				}
				set(t, scripts)
				d := f.checkName("hello")
				if d.OK || !strings.Contains(usProblemsText(d), "シンボリックリンク") || !strings.Contains(usProblemsText(d), scripts) {
					t.Errorf("check = ok %v\n%s", d.OK, usProblemsText(d))
				}
				f.assertNotStarted("hello", scripts, "シンボリックリンク")
			})
		}
	}
}

// 置き場の scripts/ が通常のディレクトリでない・その中（サブディレクトリを含む）に通常のファイルでないもの（名前付きパイプ）が
// あるときは、検査も開始も誤りにする。
func TestUserScriptsIrregularFilesAreRejected(t *testing.T) { // AC-68b4aa17・AC-598e46ea
	t.Parallel()
	cases := map[string]func(t *testing.T, scripts string){
		"scripts is a regular file": func(t *testing.T, scripts string) {
			writeFile(t, scripts, "not a directory\n", 0o644)
		},
		"a named pipe in scripts": func(t *testing.T, scripts string) {
			writeFile(t, filepath.Join(scripts, "ok.sh"), "echo ok\n", 0o644)
			if err := syscall.Mkfifo(filepath.Join(scripts, "pipe.sh"), 0o644); err != nil {
				t.Skipf("mkfifo: %v", err)
			}
		},
		"a named pipe in a subdirectory": func(t *testing.T, scripts string) {
			writeFile(t, filepath.Join(scripts, "lib", "ok.sh"), "echo ok\n", 0o644)
			if err := syscall.Mkfifo(filepath.Join(scripts, "lib", "pipe.sh"), 0o644); err != nil {
				t.Skipf("mkfifo: %v", err)
			}
		},
	}
	for _, layout := range []string{layoutFile, layoutFolder} {
		for name, set := range cases {
			t.Run(layout+"/"+name, func(t *testing.T) {
				f := newFixture(t, "5.3.0")
				var scripts string
				if layout == layoutFile {
					f.placeFlow("hello", "hello")
					scripts = filepath.Join(FlowsDir(f.ws), "scripts")
				} else {
					scripts = filepath.Join(f.folderFlow("hello"), "scripts")
				}
				set(t, scripts)
				d := f.checkName("hello")
				text := usProblemsText(d)
				irregular := strings.Contains(text, "通常のファイルでない") || strings.Contains(text, "ディレクトリでない")
				if d.OK || !strings.Contains(text, scripts) || !irregular {
					t.Errorf("check = ok %v\n%s", d.OK, text)
				}
				f.assertNotStarted("hello", scripts)
			})
		}
	}
}

// run は kind: command のステップだけが書ける。ほかの種類のステップに書いた定義は、置き場にスクリプトがあっても検査を通らない。
func TestRunOnANonCommandStepIsRejected(t *testing.T) { // AC-fc9cd420
	t.Parallel()
	f := newFixture(t, "5.3.0")
	src := f.placeFlow("hello", "hello")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "scripts", "notify.sh"), "#!/bin/bash\nexit 0\n", 0o644)
	data := readText(t, src)
	writeFile(t, src, strings.Replace(data, "    session: new\n    output: schemas/sync-resolve-result.json\n    budget_usd: 1\n    timeout: 5m\n    on: { resolved: wait",
		"    run: notify\n    session: new\n    output: schemas/sync-resolve-result.json\n    budget_usd: 1\n    timeout: 5m\n    on: { resolved: wait", 1), 0o644)
	d := f.checkName("hello")
	if d.OK || !strings.Contains(usProblemsText(d), `unknown key "run"`) {
		t.Errorf("check = ok %v\n%s", d.OK, usProblemsText(d))
	}
	f.assertNotStarted("hello", `unknown key "run"`)
}

// 利用者のスクリプトを指す定義の sha256 と content_sha256 は、スクリプトの中身を 1 バイト変えると変わる。
// 始め直した委譲の記録（契約の definition）の sha256 も変わる。指さない定義の sha256 は、置き場に別のスクリプトがあっても変わらない。
func TestUserScriptContentsEnterBothHashes(t *testing.T) { // AC-d62f6117・AC-769f74ef・AC-994b510d・AC-8a8dd197
	t.Parallel()
	f := newFixture(t, "5.3.0")
	marker := filepath.Join(f.root, "marker")
	wt, scripts := f.usSetup(layoutFile, "us-hash", marker)
	yaml := []byte(usFlowYAML("us-hash", "notify"))
	script := []byte(usRecordScript(marker, "A"))
	common := []byte("COMMON_VALUE=from-common\n")

	start := func() (sha, content string) {
		t.Helper()
		d, code := f.usStart("us-hash", wt)
		if code != ExitOK || d.RunID == nil || d.Definition == nil {
			t.Fatalf("start exit %d (%+v)", code, d)
		}
		f.waitRunnerExit(*d.RunID)
		return d.Definition.SHA256, contentSHAOf(t, d)
	}
	shaA, contentA := start()
	want := definitionHashWithScripts(yaml, nil, map[string][]byte{"scripts/notify.sh": script, "scripts/lib/common.sh": common})
	if shaA != want {
		t.Errorf("definition sha256 = %s, want %s (YAML + the two scripts)", shaA, want)
	}
	// 検査の結果（flow check の sha256）も同じ値。
	if d := f.checkName("us-hash"); d.SHA256 != shaA {
		t.Errorf("check sha256 = %s, want %s", d.SHA256, shaA)
	}
	// 辿り先の 1 バイトだけ変えても変わる。
	writeFile(t, filepath.Join(scripts, "lib", "common.sh"), "COMMON_VALUE=from-commom\n", 0o644)
	shaB, contentB := start()
	if shaB == shaA || contentB == contentA {
		t.Errorf("changing one byte of the reached script: sha256 %s→%s, content_sha256 %s→%s", shaA, shaB, contentA, contentB)
	}
	// 指す先のスクリプトの 1 バイトでも変わる。
	writeFile(t, filepath.Join(scripts, "notify.sh"), usRecordScript(marker, "B"), 0o644)
	shaC, contentC := start()
	if shaC == shaB || contentC == contentB {
		t.Errorf("changing one byte of the called script: sha256 %s→%s, content_sha256 %s→%s", shaB, shaC, contentB, contentC)
	}
	// 指していないスクリプトを足しても変わらない。
	writeFile(t, filepath.Join(scripts, "other.sh"), "echo other\n", 0o644)
	if shaD, contentD := start(); shaD != shaC || contentD != contentC {
		t.Errorf("an unreferenced script changed the hashes: %s→%s, %s→%s", shaC, shaD, contentC, contentD)
	}
}

// 利用者のスクリプトを指さない定義の sha256 は、置き場にスクリプトがあるかに依らず、S6 の前と同じ（YAML と指示文だけから作る）。
func TestDefinitionWithoutUserScriptsKeepsItsHash(t *testing.T) { // AC-8a8dd197
	t.Parallel()
	f := newFixture(t, "5.3.0")
	src := f.placeFlow("hello", "hello")
	yaml, prompt := []byte(readText(t, src)), []byte(readText(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md")))
	want := definitionHash(yaml, map[string][]byte{"prompts/hello.md": prompt})
	if got := f.checkName("hello").SHA256; got != want {
		t.Fatalf("sha256 = %s, want %s", got, want)
	}
	writeFile(t, filepath.Join(FlowsDir(f.ws), "scripts", "unused.sh"), "echo unused\n", 0o644)
	if got := f.checkName("hello").SHA256; got != want {
		t.Errorf("with an unreferenced shared script, sha256 = %s, want %s", got, want)
	}
	if got := definitionHashWithScripts(yaml, map[string][]byte{"prompts/hello.md": prompt}, nil); got != want {
		t.Errorf("definitionHashWithScripts without scripts = %s, want %s", got, want)
	}
}

// 実行を始めた後に利用者のスクリプトを書き換えても、その実行は始めたときの写しを実行する。
func TestRunKeepsUsingTheScriptCopyMadeAtStart(t *testing.T) { // AC-c5587056
	t.Parallel()
	f := newFixture(t, "5.3.0")
	marker := filepath.Join(f.root, "marker")
	_, scripts := f.usPutFlow(layoutFile, "us-copy", usWaitFlowYAML("us-copy", "notify"))
	writeFile(t, filepath.Join(scripts, "notify.sh"), usRecordScript(marker, "A"), 0o644)
	writeFile(t, filepath.Join(scripts, "lib", "common.sh"), "COMMON_VALUE=from-common\n", 0o644)
	d, code := f.usStart("us-copy", f.usWorktree())
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d (%+v)", code, d)
	}
	id := *d.RunID
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)

	writeFile(t, filepath.Join(scripts, "notify.sh"), usRecordScript(marker, "CHANGED"), 0o644)
	writeFile(t, filepath.Join(scripts, "lib", "common.sh"), "COMMON_VALUE=changed\n", 0o644)
	env, out, errb := f.env()
	if code := Resume(env, ResumeOptions{ID: id, Input: "go", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-us"}); code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errb)
	}
	if r := decodeDoc(t, out.String()); r.Definition == nil || r.Definition.SHA256 != d.Definition.SHA256 {
		t.Errorf("resume: definition = %+v, want sha256 %s", r.Definition, d.Definition.SHA256)
	}
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	got := readText(t, marker)
	if strings.Count(got, "version=A\n") != 2 || strings.Contains(got, "CHANGED") || strings.Contains(got, "common=changed") {
		t.Errorf("the second step did not run the copy made at start:\n%s", got)
	}
}

// 実行のフォルダの写しの利用者のスクリプトが始めたときから変わっていれば、resume は開き直さず waiting にして
// 「changed since the run started」を summary に含める。写しのスクリプトが消えていても開き直さない。
func TestResumeRefusesATamperedScriptCopy(t *testing.T) { // AC-5e2896e1
	t.Parallel()
	for _, tamper := range []string{"rewrite", "remove"} {
		t.Run(tamper, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			marker := filepath.Join(f.root, "marker")
			_, scripts := f.usPutFlow(layoutFile, "us-tamper", usWaitFlowYAML("us-tamper", "notify"))
			writeFile(t, filepath.Join(scripts, "notify.sh"), usRecordScript(marker, "A"), 0o644)
			writeFile(t, filepath.Join(scripts, "lib", "common.sh"), "COMMON_VALUE=from-common\n", 0o644)
			d, code := f.usStart("us-tamper", f.usWorktree())
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)", code, d)
			}
			id := *d.RunID
			f.waitState(id, "waiting")
			f.waitRunnerExit(id)
			if err := verifyDefinitionCopy(f.load(id)); err != nil {
				t.Fatalf("verifyDefinitionCopy of an untouched copy = %v", err)
			}

			p := filepath.Join(runsDir(f.ws), id, runstate.DefinitionDir, "scripts", "lib", "common.sh")
			if err := os.Chmod(p, 0o644); err != nil {
				t.Fatal(err)
			}
			want := "changed since the run started"
			if tamper == "rewrite" {
				writeFile(t, p, "COMMON_VALUE=tampered\n", 0o644)
			} else {
				want = "cannot read the copy of the workspace script scripts/lib/common.sh"
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
			}
			if err := verifyDefinitionCopy(f.load(id)); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("verifyDefinitionCopy = %v, want %q", err, want)
			}
			env, out, _ := f.env()
			Resume(env, ResumeOptions{ID: id, Input: "go", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-us"})
			if r := decodeDoc(t, out.String()); r.State != "waiting" || !strings.Contains(r.Summary, want) {
				t.Errorf("resume with a tampered script copy: %+v", r)
			}
			if got := readText(t, marker); strings.Count(got, "version=A\n") != 1 {
				t.Errorf("the run went on with a tampered copy:\n%s", got)
			}
		})
	}
}

// flow copy は、元が指す利用者のスクリプト（指す先から辿るものを含む）だけを、新しいフォルダーの scripts/ と origin/scripts/ へ、
// 同じ相対パス・同じバイト列で写す。複製した直後のフローは flow check を通り、同じように動く。
func TestFlowCopyCopiesTheUserScripts(t *testing.T) { // AC-f1795ed4・AC-ac334b24・AC-bac42e17
	t.Parallel()
	for _, layout := range []string{layoutFile, layoutFolder} {
		t.Run(layout, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			marker := filepath.Join(f.root, "marker")
			wt, scripts := f.usSetup(layout, "us-orig", marker)
			// 指していないスクリプトは写さない。バイト列は改行の無い終わり・NUL・日本語を含めて同じに写る。
			writeFile(t, filepath.Join(scripts, "unused.sh"), "echo unused\n", 0o644)
			writeFile(t, filepath.Join(scripts, "lib", "common.sh"), "COMMON_VALUE=\"日本語\"\x00\n# 改行なし", 0o644)
			dir := f.copyFlow("us-orig", "us-copied")
			for _, base := range []string{dir, filepath.Join(dir, "origin")} {
				for _, rel := range []string{"scripts/notify.sh", "scripts/lib/common.sh"} {
					got, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(rel)))
					if err != nil {
						t.Fatalf("%s: %v", filepath.Join(base, rel), err)
					}
					orig, err := os.ReadFile(filepath.Join(scripts, filepath.FromSlash(strings.TrimPrefix(rel, "scripts/"))))
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, orig) {
						t.Errorf("%s differs from the original", filepath.Join(base, rel))
					}
				}
				if _, err := os.Lstat(filepath.Join(base, "scripts", "unused.sh")); !os.IsNotExist(err) {
					t.Errorf("%s/scripts/unused.sh was copied (%v)", base, err)
				}
			}
			if d := f.checkName("us-copied"); !d.OK {
				t.Fatalf("check of the copy = %s", usProblemsText(d))
			}
			// 複製も同じに動く（元のスクリプトを消しても、複製は自分の scripts/ を使う）。
			if err := os.RemoveAll(scripts); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "scripts", "lib", "common.sh"), "COMMON_VALUE=copy\n", 0o644)
			d, code := f.usStart("us-copied", wt)
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start of the copy exit %d (%+v)", code, d)
			}
			f.waitState(*d.RunID, "succeeded")
			f.waitRunnerExit(*d.RunID)
			if got := readText(t, marker); !strings.Contains(got, "common=copy\n") {
				t.Errorf("the copy did not run its own scripts:\n%s", got)
			}
		})
	}
}

// システムのフローを複製しても、新しいフォルダーに scripts/ はできない（システムのスクリプトは名前で指す）。置き場にスクリプトがあっても同じ。
func TestFlowCopyOfABuiltinMakesNoScriptsDir(t *testing.T) { // AC-5c90813a
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "scripts", "shared.sh"), "echo shared\n", 0o644)
	for _, source := range []string{"ticket-light", "impl-heavy"} {
		dir := f.copyFlow(source, source+"-mine")
		for _, p := range []string{filepath.Join(dir, "scripts"), filepath.Join(dir, "origin", "scripts")} {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Errorf("copy of %s: %s exists (%v)", source, p, err)
			}
		}
		if d := f.checkName(source + "-mine"); !d.OK {
			t.Errorf("check of the copy of %s = %s", source, usProblemsText(d))
		}
	}
}

// 名前の重なりで落ちる元は複製できない（複製が検査を通らない元を写さない）。
func TestFlowCopyRefusesASourceWithAScriptNameClash(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	_, scripts := f.usPutFlow(layoutFile, "us-clash", usFlowYAML("us-clash", "ticket-light-branch"))
	writeFile(t, filepath.Join(scripts, "ticket-light-branch.sh"), "#!/bin/bash\nexit 0\n", 0o644)
	before := f.flowsSnapshot()
	_, errOut, code := f.copyWith(CopyOptions{Source: "us-clash"})
	if code == ExitOK || !strings.Contains(errOut, filepath.Join(scripts, "ticket-light-branch.sh")) {
		t.Errorf("copy exit %d\n%s", code, errOut)
	}
	f.assertNothingCopied(before)
}
