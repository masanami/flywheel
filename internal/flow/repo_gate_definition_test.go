package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ticket-v2 の品質ゲート（quality）と CI 待ち（ci）を、プラグインに頼らないスクリプトへ付け替えた定義（S6）の確かめ。

// transitionString は遷移先を比べやすい 1 つの文字列にする。
func transitionString(t *workflow.Transition) string {
	if t == nil {
		return "<nil>"
	}
	var s string
	switch t.Kind {
	case workflow.TStep:
		s = "step:" + t.Target
	case workflow.TGoto:
		s = "goto:" + t.Target
	case workflow.TGate:
		s = "gate:" + t.Target
	case workflow.TFail:
		s = "fail:" + t.Reason
	case workflow.TDone:
		s = "done:" + t.Reason
	case workflow.TRetry:
		s = fmt.Sprintf("retry:%d", t.Retry)
	default:
		s = string(t.Kind)
	}
	if t.Limit != "" {
		s += " limit=" + t.Limit
	}
	if t.Exhausted != nil {
		s += " exhausted=(" + transitionString(t.Exhausted) + ")"
	}
	return s
}

func transitionsOf(step *workflow.Step) map[string]string {
	out := map[string]string{}
	for _, e := range step.On {
		out[e.Outcome] = transitionString(e.T)
	}
	return out
}

func loadTicketV2(t *testing.T) *workflow.Workflow {
	t.Helper()
	wf, err := workflow.Load(abs(t, "assets/files/workflows/impl-heavy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

func assertTransitions(t *testing.T, step *workflow.Step, want map[string]string) {
	t.Helper()
	got := transitionsOf(step)
	for outcome, w := range want {
		if got[outcome] != w {
			t.Errorf("%s: on %s = %q, want %q", step.ID, outcome, got[outcome], w)
		}
	}
	for outcome := range got {
		if _, ok := want[outcome]; !ok {
			t.Errorf("%s: unexpected outcome %s -> %s", step.ID, outcome, got[outcome])
		}
	}
}

// AC-d34df29d・AC-1bdc1a30・AC-c9bb6670・AC-a7e679c9・AC-9aa59272: ticket-v2 の品質ゲートのステップ（id quality）は run: repo-quality-gate で、
// 出力は schemas/quality-gate.json の形（outcome_field は result）。遷移は S6 の変更を含まない main の ticket-v2 と同じ: pass は publish、
// fail は待ち quality-failed（そこで fix を選ぶと、rework の上限まで fix へ。尽きたら quality_gate_red で失敗）、undeclared は quality_gate_undeclared で失敗、
// 時間切れ・結果を返さずに止まったとき（step_timeout・step_error）は待ち quality-stalled（#1901）。
func TestTicketV2QualityStepRunsRepoQualityGateAndKeepsItsTransitions(t *testing.T) {
	t.Parallel()
	step := loadTicketV2(t).Step("quality")
	if step == nil {
		t.Fatal("ticket-v2 has no quality step")
	}
	if step.Kind != "command" || step.Run != "repo-quality-gate" || step.Output != "schemas/quality-gate.json" || step.OutcomeField != "result" {
		t.Fatalf("quality: kind %q run %q output %q outcome_field %q", step.Kind, step.Run, step.Output, step.OutcomeField)
	}
	assertTransitions(t, step, map[string]string{
		"pass":         "step:publish",
		"fail":         "gate:quality-failed",
		"undeclared":   "fail:quality_gate_undeclared",
		"step_timeout": "gate:quality-stalled",
		"step_error":   "gate:quality-stalled",
	})
	failed := loadTicketV2(t).Step("quality-failed")
	if failed == nil {
		t.Fatal("ticket-v2 has no quality-failed gate")
	}
	if got := transitionsOf(failed)["fix"]; got != "goto:fix limit=rework exhausted=(fail:quality_gate_red)" {
		t.Errorf("quality-failed: on fix = %q", got)
	}
	if len(step.With) != 1 || step.With[0].Name != "base" {
		t.Errorf("quality: with = %+v, want only base", step.With)
	}
}

// AC-e757de8c・AC-1e4895ce・AC-cddf4cc8: ticket-v2 の CI 待ちのステップ（id ci）は run: pr-ci-wait で、出力は schemas/ci-wait.json の形（outcome_field は ci）。
// 遷移は S6 の前と同じ（linux-ci へ always を渡すようになった点だけ違う）: green・none・skipped は linux-ci（none は失敗にせず次へ進む）、red は fix、red_no_log は ci-pending、timeout は 1 回待ち直して尽きたら ci-pending。
func TestTicketV2CIStepRunsPRCIWaitAndKeepsItsTransitions(t *testing.T) {
	t.Parallel()
	step := loadTicketV2(t).Step("ci")
	if step == nil {
		t.Fatal("ticket-v2 has no ci step")
	}
	if step.Kind != "command" || step.Run != "pr-ci-wait" || step.Output != "schemas/ci-wait.json" || step.OutcomeField != "ci" {
		t.Fatalf("ci: kind %q run %q output %q outcome_field %q", step.Kind, step.Run, step.Output, step.OutcomeField)
	}
	assertTransitions(t, step, map[string]string{
		"green":      "goto:linux-ci",
		"none":       "goto:linux-ci",
		"skipped":    "goto:linux-ci",
		"red":        "goto:fix limit=rework exhausted=(fail:ci_red)",
		"red_no_log": "gate:ci-pending",
		"timeout":    "retry:1 exhausted=(gate:ci-pending)",
	})
	names := map[string]bool{}
	for _, b := range step.With {
		names[b.Name] = true
	}
	if !names["pr"] || !names["base"] || len(names) != 2 {
		t.Errorf("ci: with = %v, want pr and base", names)
	}
}

// 品質ゲートと CI 待ちの run が指すスクリプトは、システムの scripts/ に在る（定義を読み込んで検査すると通る）。
func TestTicketV2NewScriptsExistInTheSystemScripts(t *testing.T) {
	t.Parallel()
	for _, run := range []string{"repo-quality-gate", "pr-ci-wait"} {
		if _, err := os.Stat(abs(t, "assets/files/workflows/scripts/"+run+".sh")); err != nil {
			t.Errorf("scripts/%s.sh: %v", run, err)
		}
	}
}

// ticket-v2 の #1254 のハッシュ（content_sha256）の材料に、新しい 2 つのスクリプトと、それが呼ぶ・読み込む写し（scripts/lib/ の下）が全部入る。
// 呼び方・読み込み方が $(dirname "$0")/<相対パス>.sh の書き方でなければ、写しはハッシュに入らない。
func TestTicketV2ContentHashCollectsTheCopiesTheNewScriptsUse(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	env = env.withDefaults()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		t.Fatal(err)
	}
	def := loadBuiltinDefinition("impl-heavy", layout.WorkflowDir, plugin.ScriptsDir)
	if !def.ok() {
		t.Fatalf("problems = %v", def.Problems)
	}
	files, err := definitionFiles(def.WF, plugin.ScriptsDir)
	if err != nil {
		t.Fatal(err)
	}
	paths := "," + strings.Join(sortedPaths(files), ",") + ","
	for _, want := range []string{
		"scripts/repo-quality-gate.sh", "scripts/workspace-quality-gate.sh", "scripts/lib/declarations.sh",
		"scripts/lib/quality-check-runner.sh", "scripts/lib/command-spec.sh", "scripts/lib/command-allowlist.sh", "scripts/lib/harness-common.sh",
		"scripts/pr-ci-wait.sh", "scripts/lib/ci-wait.sh", "scripts/lib/ci-trigger.sh",
	} {
		if !strings.Contains(paths, ","+want+",") {
			t.Errorf("the content hash does not cover %s: %s", want, paths)
		}
	}
	for _, notWant := range []string{"scripts/quality-gate.sh", "scripts/ci-wait-pr.sh"} {
		if strings.Contains(paths, ","+notWant+",") {
			t.Errorf("ticket-v2 no longer uses %s, but the content hash covers it: %s", notWant, paths)
		}
	}
}

// AC-b86df614・AC-371e93b6・AC-4b01c6b5: scripts/lib/ の下の quality-check-runner.sh・実行系の許可の一覧（command-allowlist.sh）・ci-wait.sh の写しを
// 1 バイト変えると、ticket-v2 の #1254 のハッシュ（content_sha256）が変わる。写しが読む隣のファイル（command-spec.sh・harness-common.sh・ci-trigger.sh）も同じ。
func TestChangingOneByteOfACopyChangesTicketV2sContentHash(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	env = env.withDefaults()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		t.Fatal(err)
	}
	hashOf := func(dir string) string {
		def := loadBuiltinDefinition("impl-heavy", dir, plugin.ScriptsDir)
		if !def.ok() {
			t.Fatalf("problems = %v", def.Problems)
		}
		h, err := definitionContentHash(def.WF, plugin.ScriptsDir)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	// 展開した資材をまるごと写し、写した側の 1 ファイルだけ 1 バイト足す。
	copyTo := func() string {
		dst := filepath.Join(t.TempDir(), "workflows")
		err := filepath.Walk(layout.WorkflowDir, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(layout.WorkflowDir, p)
			if info.IsDir() {
				return os.MkdirAll(filepath.Join(dst, rel), 0o755)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		return dst
	}
	baseline := hashOf(copyTo())
	if again := hashOf(copyTo()); again != baseline {
		t.Fatalf("the content hash of the same files changed: %s vs %s", baseline, again)
	}
	for _, rel := range []string{
		"scripts/lib/quality-check-runner.sh", "scripts/lib/command-allowlist.sh", "scripts/lib/ci-wait.sh",
		"scripts/lib/command-spec.sh", "scripts/lib/harness-common.sh", "scripts/lib/ci-trigger.sh",
	} {
		t.Run(rel, func(t *testing.T) {
			dst := copyTo()
			p := filepath.Join(dst, filepath.FromSlash(rel))
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, append(b, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := hashOf(dst); got == baseline {
				t.Errorf("adding one byte to %s did not change the content hash", rel)
			}
		})
	}
}

// AC-9f8379a3: ワークスペースの .flywheel/quality-gates.yaml に対象のリポジトリのリストがあるとき、repo-quality-gate のステップを持つ定義の run は
// そのリストを固定する（quality-gate・promotion-gate と同じ）。品質検査のスクリプトを持たない定義（pr-ci-wait だけ）では読まない。
func TestLoadQualityGatesPinsTheWorkspaceListForRepoQualityGate(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(f.ws, qualityGatesPath), "repositories:\n  primary/app:\n    quality: [make strict]\n", 0o644)
	git(t, f.repo, "remote", "set-url", "origin", "https://github.com/primary/app.git")
	with := &workflow.Workflow{Steps: []*workflow.Step{{Kind: "command", Run: "repo-quality-gate"}}}
	profile, err := loadQualityGates(f.ws, f.repo, with)
	if err != nil || profile == nil || profile.Repository != "primary/app" || profile.Quality[0][1] != "strict" {
		t.Fatalf("profile %v, %v", profile, err)
	}
	without := &workflow.Workflow{Steps: []*workflow.Step{{Kind: "command", Run: "pr-ci-wait"}}}
	if profile, err := loadQualityGates(f.ws, f.repo, without); err != nil || profile != nil {
		t.Fatalf("a definition without a quality gate script must not pin the list: %v, %v", profile, err)
	}
}

// AC-a7612fcd・AC-1bdc1a30・AC-c9bb6670: ticket-v2 をレビュー待ちまで進めると、品質ゲートのステップ（quality。repo-quality-gate）の出力が契約の
// quality_gate に写り（回したコミット・結果 pass・ゲートごとの結果）、品質ゲートが通って publish へ、CI 待ち（pr-ci-wait）が green で linux-ci へ進む。
// 偽のプラグインの scripts は使わない（HARNESS_SCRIPTS_DIR の runner・ci-wait.sh を消しても同じ）。
func TestTicketV2QualityGateOutputReachesTheContractWithoutThePlugin(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), claudeStructured(reviewResult("clean"), 0.5), commitOK())
	for _, name := range []string{"quality-check-runner.sh", "ci-wait.sh", "ci-trigger.sh"} {
		if err := os.Remove(filepath.Join(f.plugin, "scripts", name)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	id := f.startV2()
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
	}
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "quality:pass→publish", "ci:green→linux-ci")
	g := w.QualityGate
	if g == nil || g.Result != "pass" || g.CommitSHA == "" || g.Base != "main" {
		t.Fatalf("quality_gate = %+v", g)
	}
	checks := map[string]string{}
	for _, c := range g.Checks {
		checks[c.Name] = c.Status
	}
	if checks["test"] != "pass" || checks["lint"] != "skip" || checks["typecheck"] != "skip" {
		t.Errorf("quality_gate.checks = %v, want the bundled runner's per-gate results (test pass; lint and typecheck skip)", g.Checks)
	}
}
