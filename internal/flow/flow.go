// Package flow は claude-harness の「フロー（YAML）と、それを進める仕組み」の入口（start・status・resume・approve・cancel と、
// 切り離して進める __run-detached）と、接続契約（版 1）の形の出力を持つ。claude-harness（masanami/claude-harness）の
// main b4d6154 の runtime/internal/cli から写して直したもの。
//
// 置き場は呼び出し元が渡すワークスペース（cli が --workspace から決める）の値だけから決める（HARNESS_* の置き場の環境変数は読まない）: 実行のフォルダは <ws>/.flywheel/flow/runs/<実行の識別>/、
// 資材は <ws>/.flywheel/flow/runtime/<版>/。定義の上書き（.claude-harness/overrides/）は読まない。定義は、ワークスペースの
// <ws>/.flywheel/flows/<名前>.yaml があればそれ（definition.go）、無ければ埋め込んだものを読む。
//
// このパッケージは internal/flow/workflow・runstate・engine・assets と標準ライブラリだけを import する。
// core・ストア・invoker・server・view・adapters・cli は import しない（internal/cli だけがこのパッケージを import する）。
package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 終了コード。契約の面（start・status・resume・cancel）の終了コードは「JSON を出力できたか」が基本で、
// 切り離して進める側に引き渡せなかった start・resume と、始める前の確かめに通らなかった start は 0 でない。
const (
	ExitOK     = 0
	ExitFailed = 1
)

// Env は flow のコマンドが外界から受け取るもの（試験が差し替える）。
type Env struct {
	PrimaryEngine string
	// Workspace はワークスペースの絶対パス（--workspace から直接決める）。
	Workspace string
	Stdout    io.Writer
	Stderr    io.Writer
	Getenv    func(string) string
	Getwd     func() (string, error)
	// LookPath は claude-harness-run の探し方（nil なら Getenv("PATH") の上を探す）。
	LookPath func(string) (string, error)
	// Version は動いている flywheel のバイナリの版（コミット）。資材の展開先の版に使う。
	Version string
}

func (env Env) withDefaults() Env {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.Getwd == nil {
		env.Getwd = os.Getwd
	}
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}
	return env
}

func runsDir(workspace string) string {
	return filepath.Join(workspace, ".flywheel", "flow", "runs")
}

func openRun(env Env, id string) (*runstate.Run, error) {
	return runstate.Open(runsDir(env.Workspace), id)
}

// tools は run を進めるプロセスが起動する外部コマンドを環境変数から決める（空なら PATH のもの）。
// HARNESS_CLAUDE_BIN・HARNESS_GIT_BIN・HARNESS_GH_BIN は試験の偽の実行ファイル専用。
func tools(eng *engine.Engine, env Env, st *runstate.State) {
	eng.ClaudeBin = env.Getenv("HARNESS_CLAUDE_BIN")
	eng.CodexBin = env.Getenv("FLYWHEEL_CODEX_BIN")
	// Codex のステップの子に載せる柵のフックが呼ぶ flywheel 自身（分からなければ空。Codex のステップは柵なしでは起動しない）。
	eng.CodexFenceExe, _ = selfExecutable()
	eng.Workspace = env.Workspace
	eng.PermissionMode = env.Getenv(PermissionModeEnv)
	eng.DelegatedRun = env.Getenv(DelegatedRunPassEnv)
	eng.GitBin = env.Getenv("HARNESS_GIT_BIN")
	eng.GhBin = env.Getenv("HARNESS_GH_BIN")
	eng.FailOnBudget = st.NameOrLineage(failsOnBudget)
}

// failsOnBudget は、フローの名前か系統の名前が name の run を、予算の上限で止まったら失敗で終えるか。下書きづくりと上げる依頼は、呼び出し元が
// 失敗の結果を受けて扱う（上げて続ける道を持たない）。
func failsOnBudget(name string) bool {
	name = currentBuiltinName(name) // 名前を変える前に始めた実行（reflect・reflect-codex）も同じ扱い
	return IsSpecDraftFlow(name) || name == reflectFlowName || name == reflectCodexFlowName
}

// reopen は run を記録した定義で開き直す。ワークスペースの定義で始めた run は、実行のフォルダの写しを読み、
// 写しが始めたときのハッシュのままかも確かめる。
func reopen(run *runstate.Run, st *runstate.State) (*engine.Engine, error) {
	if err := verifyDefinitionCopy(st); err != nil {
		return nil, err
	}
	return engine.Reopen(run, st)
}

// flowName は start に渡せるフローの名前（定義のファイルの名前。パスは受け付けない）。
var flowName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// The logical spec-draft name selects the provider-specific built-in definition.
const (
	SpecDraftFlow      = "spec-draft"
	SpecDraftCodexFlow = "spec-draft-codex"
	// SpecDraftV2Flow は、批評役・直す役を flywheel の定義で @名前 で呼ぶ下書きづくり。core の既定は SpecDraftFlow のまま。
	SpecDraftV2Flow = "spec-draft-v2"
)

// IsSpecDraftFlow identifies the built-in spec-draft variants.
func IsSpecDraftFlow(name string) bool {
	return name == SpecDraftFlow || name == SpecDraftCodexFlow || name == SpecDraftV2Flow
}

// StartOptions は Start に渡すもの。
type StartOptions struct {
	// Name はフローの名前（ワークスペースの .flywheel/flows/<名前>.yaml か <名前>/flow.yaml、または埋め込んだ定義。例: impl）。
	Name string
	// Inputs は --input NAME=VALUE。
	Inputs []string
	// PermissionMode は llm 種類が起動する claude へ --permission-mode で渡すモード（空なら渡さない）。
	PermissionMode string
	// DelegatedRun は --delegated-run の値（委譲する run の ID）。claude の子の環境の FLYWHEEL_DELEGATED_RUN になる。
	DelegatedRun string
	// BudgetUSD は正なら、その実行の limits.budget_usd にする（0 なら定義の値）。受け付けるフローの検査は呼び出し元が行う。
	BudgetUSD float64
	// BudgetCapUSD は正なら、その実行の limits.budget_usd を定義の値より小さい額に絞る（0 なら絞らない）。定義の値より大きい額・
	// 定義に limits.budget_usd が無いフロー・BudgetUSD との併用は、実行を始めない。
	BudgetCapUSD float64
	// StopBeforePullRequest が真なら、遷移で最初に pull-request 種類のステップに入ろうとした所で、そのステップを始めずに
	// 実行を succeeded で終える。
	StopBeforePullRequest bool
}

// Start は run を始め、切り離した runner に進めさせて、runner が引き継いだのを確かめてから戻る。
// 標準出力に契約の JSON を 1 つ出す。始める前の確かめ（プラグインの場所と版）に通らなければ、実行のフォルダを作らず、
// 標準エラーに理由を出して 0 でない終了コードで終わる。
func Start(env Env, o StartOptions) int {
	env = env.withDefaults()
	if !flowName.MatchString(o.Name) {
		logf(env.Stderr, "flywheel flow: フローの名前 %q は使えない（定義の名前を渡す。例: impl）\n", o.Name)
		return ExitFailed
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	if err := ensureGitignore(env.Workspace); err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	layout, err := ensureAssets(env)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	// ワークスペースの定義（.flywheel/flows/<名前>.yaml か <名前>/flow.yaml）があればそれを、無ければ埋め込んだ定義を使う（上書き〔.claude-harness/overrides/〕は読まない）。
	def, err := resolveDefinitionForEngine(env.Workspace, o.Name, layout.WorkflowDir, plugin.ScriptsDir, filepath.Join(env.Workspace, ".flywheel", "flow"), env.PrimaryEngine)
	if errors.Is(err, errNoDefinition) {
		return notStarted(env, fmt.Sprintf("flow %q is neither in the workspace (%s) nor embedded", o.Name, FlowsDir(env.Workspace)))
	}
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	defer def.cleanup()
	if !def.ok() {
		return notStarted(env, fmt.Sprintf("workflow is not valid: %v", def.Problems))
	}
	wf := def.WF
	rawInputs, why := keepOpenIssueInputs(wf, o.Name, o.Inputs)
	if why != "" {
		return notStarted(env, why)
	}
	inputs, err := parseInputs(wf, previousBranchInputs(env, wf, o.Name, challengeIssueInputs(env, wf, o.Name, rawInputs)))
	if err != nil {
		return notStarted(env, err.Error())
	}
	budget, err := runBudget(wf, o)
	if err != nil {
		return notStarted(env, err.Error())
	}
	cwd, err := env.Getwd()
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	qualityGates, err := loadQualityGates(env.Workspace, cwd, wf)
	if err != nil {
		return notStarted(env, err.Error())
	}
	params := engine.StartParams{
		RunsDir: runsDir(env.Workspace), WF: wf, Inputs: inputs, ScriptsDir: plugin.ScriptsDir, WorkflowDir: layout.WorkflowDir,
		Cwd: cwd, Origin: "flow", BudgetUSD: budget, StopBeforePullRequest: o.StopBeforePullRequest, CLIVersion: env.Version, Embedded: true, Models: workflow.ResolveModels(wf), Efforts: workflow.ResolveEfforts(wf),
		Definition:   def.record(),
		QualityGates: qualityGates,
	}
	if o.StopBeforePullRequest {
		params.PluginVersion = plugin.Version
	}
	if def.Source == runstate.DefinitionWorkspace {
		// ワークスペースの定義は、検査した写しを実行のフォルダへ移し、その写しを定義の場所として始める（resume も写しで動く）。
		params.WorkflowDir, params.Embedded, params.Relocate = wf.Dir, false, def.relocate(plugin.ScriptsDir)
	}
	eng, err := engine.Start(params)
	var pinErr *engine.HomeDeclarationsError
	if errors.As(err, &pinErr) {
		// home の宣言を控えられない（読めない・根が絶対パスでない等）。run は始めず、理由（lib の標準エラー）を契約に載せる。
		return notStarted(env, pinErr.Error())
	}
	if err != nil {
		logf(env.Stderr, "flywheel flow: cannot start the run: %v\n", err)
		return ExitFailed
	}
	logf(env.Stderr, "flywheel flow: run %s started (%s)\n", eng.Run.ID, eng.Run.Dir)
	if err := saveLaunch(eng.Run, launchSettings{PermissionMode: o.PermissionMode, DelegatedRun: o.DelegatedRun}); err != nil {
		logf(env.Stderr, "flywheel flow: warning: %v\n", err)
	}
	extra := map[string]string{ScriptsDirEnv: plugin.ScriptsDir, PluginVersionEnv: plugin.Version, PermissionModeEnv: o.PermissionMode, DelegatedRunPassEnv: o.DelegatedRun}
	_, derr := detach(env, eng.Run, cwd, extra)
	st, _, lerr := eng.Run.Load()
	if lerr != nil {
		id := eng.Run.ID
		logf(env.Stderr, "flywheel flow: run %s: %v\n", id, errors.Join(derr, lerr))
		return writeContractExit(env, failedDoc(&id, errors.Join(derr, lerr).Error()), ExitFailed)
	}
	if derr != nil {
		logf(env.Stderr, "flywheel flow: run %s: %v\n", eng.Run.ID, derr)
		return writeContractExit(env, contractFromView(newView(st), derr.Error()), ExitFailed)
	}
	return writeContract(env.Stdout, env.Stderr, contractFromView(newView(st), ""))
}

// runBudget は実行の limits.budget_usd に代える額を返す（0 なら定義の値）。BudgetCapUSD は定義の値を絞る向きだけを受ける。
func runBudget(wf *workflow.Workflow, o StartOptions) (float64, error) {
	capUSD := o.BudgetCapUSD
	if capUSD == 0 {
		return o.BudgetUSD, nil
	}
	if !(capUSD > 0) {
		return 0, fmt.Errorf("the budget cap must be a positive amount (got %v)", capUSD)
	}
	if o.BudgetUSD != 0 {
		return 0, errors.New("a budget override and a budget cap cannot be given together")
	}
	for _, l := range wf.Limits {
		if l.Name != workflow.BudgetLimit {
			continue
		}
		if capUSD > l.Value {
			return 0, fmt.Errorf("the budget cap %v is larger than the definition's limits.budget_usd %v", capUSD, l.Value)
		}
		return capUSD, nil
	}
	return 0, fmt.Errorf("workflow %s has no limits.budget_usd for the budget cap to narrow", wf.ID)
}

// notStarted は run を作らずに終わる start の返し方: 理由を標準エラーへ 1 行で出し（人が打ったときに読む）、
// 契約の failed の JSON を標準出力に出す。終了コードは JSON を書ければ 0（呼び出し元は JSON で判断する）。
func notStarted(env Env, why string) int {
	summary := "no run was started: " + why
	// 複数行の理由（定義の誤りの一覧など）は、標準エラーでは 1 行につなぐ。契約の summary は変えない。
	line := strings.Join(strings.FieldsFunc(summary, func(r rune) bool { return r == '\n' || r == '\r' }), "; ")
	logf(env.Stderr, "flywheel flow: %s\n", line)
	return writeContract(env.Stdout, env.Stderr, failedDoc(nil, summary))
}

// writeContractExit は契約の JSON を出し、書けたら want の終了コードで終わる（書けなければ ExitFailed）。
func writeContractExit(env Env, d contractDoc, want int) int {
	if code := writeContract(env.Stdout, env.Stderr, d); code != ExitOK {
		return code
	}
	return want
}

// versionDir は資材の展開先の版の名前。刻印の無いビルド（unknown）と未コミットの変更つきのビルド（+dirty）は、
// 同じ名前で中身の違う写しを上書きしないよう、中身のハッシュを足して分ける。
func versionDir(version, digest string) string {
	if version == "" || version == "unknown" || strings.Contains(version, "+dirty") || strings.Contains(version, "/") {
		v := strings.NewReplacer("/", "_", "+", "-").Replace(version)
		if v == "" {
			v = "unknown"
		}
		return v + "-" + digest[:12]
	}
	return version
}

func ensureAssets(env Env) (assets.Layout, error) {
	if !assets.Available(assets.FS) {
		return assets.Layout{}, assets.ErrNotEmbedded
	}
	digest, err := assets.Digest(assets.FS)
	if err != nil {
		return assets.Layout{}, err
	}
	return assets.Ensure(assets.FS, assets.RuntimeRoot(env.Workspace, versionDir(env.Version, digest)))
}

// ensureGitignore は <ws>/.flywheel/.gitignore が在って flow/ の行が無ければ足す。ファイルが無ければ作らない。
func ensureGitignore(workspace string) error {
	path := filepath.Join(workspace, ".flywheel", ".gitignore")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s を読めない: %w", path, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(line); t == "flow/" || t == "/flow/" || t == "flow" || t == "/flow" {
			return nil
		}
	}
	add := "flow/\n"
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		add = "\n" + add
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("%s を開けない: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(add); err != nil {
		return fmt.Errorf("%s へ書けない: %w", path, err)
	}
	return nil
}

// inputChallengeIssue は、課題の取り込み元の Issue を渡す入力の名前（core が、統合先を使う課題の開始と反映の依頼にだけ渡す）。
const inputChallengeIssue = "challenge_issue"

const inputPreviousBranch = "previous_branch"

// inputKeepOpenIssue は、PR の本文で Closes を書かず Refs で参照するだけにする Issue（範囲が一部だけの課題の取り込み元）の番号を渡す入力の名前。
const inputKeepOpenIssue = "keep_open_issue"

// keepOpenIssueInputs は、名前 name の定義 wf を始める --input のうち、keep_open_issue の扱いを決める。値のある keep_open_issue を渡されたのに
// 定義がその入力を宣言していないときは、始めない理由を返す（読み飛ばすと、取り込み元の Issue を閉じる PR ができる。challenge_issue とは違う）。
// 値が空の keep_open_issue（NAME=）は「無い」入力なので、宣言が無くても読み飛ばして始める。
func keepOpenIssueInputs(wf *workflow.Workflow, name string, raw []string) ([]string, string) {
	if wf.Input(inputKeepOpenIssue) != nil {
		return raw, ""
	}
	var rest []string
	for _, kv := range raw {
		if v, ok := strings.CutPrefix(kv, inputKeepOpenIssue+"="); ok {
			if v != "" {
				return nil, fmt.Sprintf("定義 %s は入力 %s を宣言していないので、始めない（宣言なしに始めると、取り込み元の Issue を閉じる PR ができる）。定義の inputs に `%s: { type: integer }` を足し、resolve（impl 系）か links と open（merge-to-default 系）へ渡す", name, inputKeepOpenIssue, inputKeepOpenIssue)
			}
			continue
		}
		rest = append(rest, kv)
	}
	return rest, ""
}

// reflectFlowName は、統合ブランチを既定ブランチへ入れるフローの名前（flywheel#1867 の前は reflect）。
const reflectFlowName = "merge-to-default"

// reflectCodexFlowName は、その Codex 主体の形（flywheel#1867 の前は reflect-codex）。
const reflectCodexFlowName = "merge-to-default-codex"

// challengeIssueInputs は、名前 name の定義 wf を始める --input のうち、challenge_issue をそのまま渡すかを決める。
// タスクのフローは challenge_issue があると取り込み元を Refs で書き、閉じる行を昇格の PR（reflect）に任せる。ワークスペースの reflect が
// この入力を宣言していないと閉じる行を誰も書かないので、タスクのフローにも渡さない。渡さないとき・定義が宣言していなくて読み飛ばすときは、
// 標準エラーに理由を出す。
func challengeIssueInputs(env Env, wf *workflow.Workflow, name string, raw []string) []string {
	var rest []string
	given := false
	for _, kv := range raw {
		if v, ok := strings.CutPrefix(kv, inputChallengeIssue+"="); ok {
			given = given || v != ""
			continue
		}
		rest = append(rest, kv)
	}
	if !given {
		return raw
	}
	if wf.Input(inputChallengeIssue) == nil {
		logf(env.Stderr, "flywheel flow: 定義 %s は入力 %s を宣言していないので読み飛ばす（昇格の PR に取り込み元の Closes を書くには、定義を直す）\n", name, inputChallengeIssue)
		return raw
	}
	if currentBuiltinName(name) != reflectFlowName && !reflectDeclaresChallengeIssue(env.Workspace) {
		logf(env.Stderr, "flywheel flow: ワークスペースの定義 %s が入力 %s を宣言していない（か読めない）ので、%s にも渡さない（昇格の PR に取り込み元の Closes を書くには、%s の定義を直す）\n", reflectFlowName, inputChallengeIssue, name, reflectFlowName)
		return rest
	}
	return raw
}

// previousBranchInputs は、定義が入力 previous_branch を宣言していないとき（ワークスペースの定義）、その --input を読み飛ばして理由を出す。
func previousBranchInputs(env Env, wf *workflow.Workflow, name string, raw []string) []string {
	if wf.Input(inputPreviousBranch) != nil {
		return raw
	}
	var rest []string
	for _, kv := range raw {
		if strings.HasPrefix(kv, inputPreviousBranch+"=") {
			logf(env.Stderr, "flywheel flow: 定義 %s は入力 %s を宣言していないので読み飛ばす（前の実行の作業を引き継ぐには、定義を直す）\n", name, inputPreviousBranch)
			continue
		}
		rest = append(rest, kv)
	}
	return rest
}

// reflectDeclaresChallengeIssue は、reflect の定義が入力 challenge_issue を宣言しているか。ワークスペースに置いていなければシステムで、宣言している。
func reflectDeclaresChallengeIssue(workspace string) bool {
	file, folder := workspaceDefinitionPaths(workspace, reflectFlowName)
	if file == "" && folder == "" {
		return true
	}
	if file != "" && folder != "" {
		return false // 両方ある定義は検査を通らず、どちらでも始まらない
	}
	path := file + folder // どちらか片方だけが空でない
	rel, err := filepath.Rel(FlowsDir(workspace), path)
	if err != nil {
		return false
	}
	data, found, problem := readWorkspaceFile(FlowsDir(workspace), rel)
	if !found || problem != nil {
		return false
	}
	wf, err := workflow.Parse(path, data)
	return err == nil && wf.Input(inputChallengeIssue) != nil
}

// parseInputs は --input NAME=VALUE を宣言された型で読む。integer・string はそのまま、array・object は JSON で渡す。
// 値が空の文字列（NAME=）は型を見る前に読み飛ばし、入力が無いものとして扱う。
func parseInputs(wf *workflow.Workflow, raw []string) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	seen := map[string]bool{} // 同じ名前を 2 度渡す誤りは、空の値でも数える
	for _, kv := range raw {
		name, val, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, fmt.Errorf("--input %q must be NAME=VALUE", kv)
		}
		in := wf.Input(name)
		if in == nil && name == inputChallengeIssue {
			// 後から足した入力。宣言していない定義（足す前に書き出したワークスペースの定義）も、足す前と同じに始められる。
			continue
		}
		if in == nil {
			return nil, fmt.Errorf("input %q is not declared by workflow %s", name, wf.ID)
		}
		if seen[name] {
			return nil, fmt.Errorf("input %q given twice", name)
		}
		seen[name] = true
		if val == "" {
			// 値が空の文字列の入力は、型に関わらず「無い」と読む（呼び出し元の差し込みが空になる場合。run_started.inputs に入れない）。
			continue
		}
		var v any
		switch in.Type.Name {
		case "string":
			v = val
		case "integer":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("input %q must be an integer", name)
			}
			v = n
		default:
			dec := json.NewDecoder(strings.NewReader(val))
			dec.UseNumber()
			if err := dec.Decode(&v); err != nil {
				return nil, fmt.Errorf("input %q must be JSON of type %s", name, in.Type)
			}
			if err := checkType(v, in.Type); err != nil {
				return nil, fmt.Errorf("input %q: %w", name, err)
			}
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out[name] = b
	}
	for _, in := range wf.Inputs {
		if _, ok := out[in.Name]; in.Required && !ok {
			return nil, fmt.Errorf("input %q is required (--input %s=...)", in.Name, in.Name)
		}
	}
	return out, nil
}

func checkType(v any, t *workflow.Type) error {
	switch t.Name {
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Errorf("want string")
		}
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("want integer")
		}
		if _, err := n.Int64(); err != nil {
			return fmt.Errorf("want integer")
		}
	case "object":
		if _, ok := v.(map[string]any); !ok {
			return fmt.Errorf("want object")
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("want array")
		}
		if t.Items != nil {
			for _, it := range arr {
				if err := checkType(it, t.Items); err != nil {
					return fmt.Errorf("array item: %w", err)
				}
			}
		}
	}
	return nil
}

// Status は run の状態を契約の JSON で出す。runner が落ちて running のまま残ったステップ実行は interrupted にして、
// rerun か abort の待ちにする（子プロセスが残っていれば触らない）。run を読めなければ、渡された識別で failed を出す。
func Status(env Env, id string) int {
	env = env.withDefaults()
	run, err := openRun(env, id)
	if err != nil {
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	st, _, err := run.Load()
	if err != nil {
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	if !runstate.Terminal(st.Status) {
		if next, err := engine.Interrupt(run); err != nil {
			logf(env.Stderr, "flywheel flow: warning: cannot record the interruption: %v\n", err)
		} else {
			st = next
		}
		// pr-head のゲートで待っている unit の PR の先頭を取り直す（読めなければ記録のまま）。
		st = engine.RefreshHeads(context.Background(), run, st, env.Getenv("HARNESS_GH_BIN"), env.Getenv("HARNESS_GIT_BIN"), st.Cwd, env.Stderr)
	}
	d := contractFromView(newView(st), "")
	// 待っている run は、いまのプラグインでは resume できない（無い・版が範囲の外）なら、ゲートの操作ではなく
	// 「人が直してから確かめ直す」を出す（ゲートの操作を出すと、呼び出し元は同じ resume を繰り返して同じ拒否に当たり続ける）。
	if st.Status == runstate.StatusWaiting {
		if _, perr := ResolvePlugin(env.Getenv, env.LookPath); perr != nil {
			d.RequestedAction = blockedAction(st.RunID, perr.Error())
		}
	}
	return writeContract(env.Stdout, env.Stderr, d)
}

// ResumeOptions は Resume に渡すもの。
type ResumeOptions struct {
	ID          string
	Unit        string
	Input       string
	HasInput    bool
	Note        string
	HasNote     bool
	ApprovedRef string
	// AnsweredBy は、呼び出し元（core）が答えた者の記録に基づいて渡す、添え書きの出どころ（空・owner-hold・supervisor）。
	// 空は不明で、いまと同じく non-tty として扱う。resume の経路の記録は変えない。
	AnsweredBy string
	// PermissionMode は、切り離した runner が起動する claude へ --permission-mode で渡すモード（空なら環境変数の値）。
	PermissionMode string
	// DelegatedRun は、切り離した runner が起動する claude の環境の FLYWHEEL_DELEGATED_RUN にする値（空なら環境変数の値）。
	DelegatedRun string
}

// Resume はゲートの解決（入力の検証・観測・記録）をこのプロセスで行い（拒否はその場で返す。状態は変えない）、その後の
// 進行を切り離した runner に渡してすぐ戻る。標準出力に、そのときの状態を契約の JSON で出す。
func Resume(env Env, o ResumeOptions) int {
	env = env.withDefaults()
	id := o.ID
	plugin, perr := ResolvePlugin(env.Getenv, env.LookPath)
	run, err := openRun(env, id)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	// noteDelivered は、添え書きが付いた resume で、選んだ入力が添え書きを次のステップへ渡すか（付いていなければ nil）。
	var noteDelivered *bool
	// out は状態を読み直して契約の JSON を出す（note は進めなかった理由）。
	out := func(note string, code int) int {
		st, _, lerr := run.Load()
		if lerr != nil {
			return writeContract(env.Stdout, env.Stderr, failedDoc(&id, lerr.Error()))
		}
		d := contractFromView(newView(st), note)
		d.NoteDelivered = noteDelivered
		if code == ExitOK && perr != nil && !runstate.Terminal(st.Status) {
			d.RequestedAction = blockedAction(id, perr.Error())
		}
		return writeContractExit(env, d, code)
	}
	if perr != nil {
		// プラグインを使えない（無い・版が範囲の外）: 何も記録せず、続けられない理由と現在地を返す。
		logf(env.Stderr, "flywheel flow: %v\n", perr)
		return out(perr.Error(), ExitOK)
	}
	st, _, err := run.Load()
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	if runstate.Terminal(st.Status) {
		msg := fmt.Sprintf("run %s already ended as %s; nothing to resume", st.RunID, st.Status)
		logf(env.Stderr, "flywheel flow: %s\n", msg)
		return out(msg, ExitOK)
	}
	// 同じ run を 2 つのプロセスが進めない（切り離した runner が進めている run を横から進めない）。
	// ゲートを解く前にこのロックを取る: 別の runner が持っていれば、何も記録せずにここで拒否する。
	lock, err := run.RunnerLock()
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return out(err.Error(), ExitOK)
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			lock()
		}
	}
	defer unlock()
	// runner が落ちていれば、残った子プロセスを止め、実行中だったステップを interrupted にする（自動で再実行しない）。
	engine.StopOrphans(st, 5*time.Second)
	if st, err = engine.Interrupt(run); err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return out(err.Error(), ExitOK)
	}
	eng, err := reopen(run, st)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return out(err.Error(), ExitOK)
	}
	tools(eng, env, st)
	if o.PermissionMode != "" {
		eng.PermissionMode = o.PermissionMode
	}
	if o.DelegatedRun != "" {
		eng.DelegatedRun = o.DelegatedRun
	}
	req := engine.Resolution{
		Unit: o.Unit, Input: o.Input, HasInput: o.HasInput, Note: o.Note, HasNote: o.HasNote,
		ApprovedRef: o.ApprovedRef, Actor: "resume", User: env.Getenv("USER"), Channel: "non-tty",
		AnsweredBy: o.AnsweredBy,
	}
	if _, err := eng.CheckResolution(st, req); err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return out(err.Error(), ExitOK)
	}
	if o.HasNote && strings.TrimSpace(o.Note) != "" {
		if u, perr := engine.PickUnit(st, o.Unit); perr == nil {
			v := eng.NoteDelivered(u, o.Input)
			noteDelivered = &v
		}
	}
	launch := launchSettings{PermissionMode: o.PermissionMode, DelegatedRun: o.DelegatedRun}
	return advance(env, run, eng, req, plugin, launch, unlock, out, nil)
}

// advance は、ランナーのロックを持つ呼び出し元の代わりに、ゲートを解決し（拒否はその場で返す。状態は変えない）、その後の
// 進行を launch の起動の設定で切り離した runner に渡す。out は状態を読み直して契約の JSON を出し、code を返す。
// onResolved（nil でよい）は、ゲートの解決を記録できた直後に 1 回呼ぶ。
func advance(env Env, run *runstate.Run, eng *engine.Engine, req engine.Resolution, plugin Plugin, launch launchSettings,
	unlock func(), out func(note string, code int) int, onResolved func()) int {
	ctx, stop := signalContext()
	defer stop()
	st, err := eng.ResolveGate(ctx, req)
	if err != nil {
		var ref *engine.RefusedError
		if errors.As(err, &ref) {
			logf(env.Stderr, "flywheel flow: %v\n", err)
			return out(err.Error(), ExitOK)
		}
		msg := fmt.Sprintf("run %s stopped with an internal error: %v", run.ID, err)
		logf(env.Stderr, "flywheel flow: %s\n", msg)
		return out(msg, ExitFailed)
	}
	if onResolved != nil {
		onResolved() // ゲートの解決は記録済み。この後の続きの切り離しの失敗は、解決を取り消さない
	}
	if err := saveLaunch(run, launch); err != nil {
		logf(env.Stderr, "flywheel flow: warning: %v\n", err)
	}
	if st.Status != runstate.StatusRunning {
		return out("", ExitOK)
	}
	unlock()
	// runner の作業ディレクトリは、呼び出し元のもの（run を始めたディレクトリはステップが使う。eng.Cwd）。
	cwd, err := env.Getwd()
	if err != nil {
		cwd = eng.Cwd
	}
	extra := map[string]string{ScriptsDirEnv: plugin.ScriptsDir, PluginVersionEnv: plugin.Version, PermissionModeEnv: launch.PermissionMode, DelegatedRunPassEnv: launch.DelegatedRun}
	if _, err := detach(env, run, cwd, extra); err != nil {
		logf(env.Stderr, "flywheel flow: run %s: %v\n", run.ID, err)
		// 印（interrupted）のあるラウンドは、runner の居ない running のまま返さず、その場で失敗で終える。印の無い
		// ラウンドは AbandonMarked が何も記録せず、そのときの状態（running）を返して、次の status・resume に任せる。
		_, _ = engine.AbandonMarked(run)
		return out(err.Error(), ExitFailed)
	}
	return out("", ExitOK)
}

// blockedAction は、このプラグインの版・場所では run を続けられないときの requested_action。state は run の状態のまま、
// ゲートの操作の代わりに「人が直してから確かめ直す」を出す（ゲートの操作を出すと、呼び出し元は同じ resume を繰り返して
// 同じ拒否に当たり続ける）。
func blockedAction(runID, why string) *requestedAction {
	return &requestedAction{Kind: actionObserve, Decider: contractHuman, Text: fmt.Sprintf(
		"this flywheel cannot go on with run %s: %s. A person fixes that outside the contract; then check again with "+
			"flywheel flow status --workspace <workspace> %s and follow the requested_action it returns",
		runID, why, runID)}
}

// cancel の待ち時間。runner は子プロセスへ SIGTERM を送り、猶予（5 秒）内に終わらなければ SIGKILL を送る。
var cancelWait = 20 * time.Second

// Cancel は run を止める: 子プロセスを止めて停止を記録する。標準出力に、そのときの状態を契約の JSON で出す。
func Cancel(env Env, id string) int {
	env = env.withDefaults()
	run, err := openRun(env, id)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	out := func(note string) int {
		st, _, lerr := run.Load()
		if lerr != nil {
			return writeContract(env.Stdout, env.Stderr, failedDoc(&id, lerr.Error()))
		}
		return writeContract(env.Stdout, env.Stderr, contractFromView(newView(st), note))
	}
	fail := func(format string, args ...any) int {
		msg := fmt.Sprintf(format, args...)
		logf(env.Stderr, "flywheel flow: %s\n", msg)
		return out(msg)
	}
	st, _, err := run.Load()
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return writeContract(env.Stdout, env.Stderr, failedDoc(&id, err.Error()))
	}
	switch st.Status {
	case runstate.StatusCancelled:
		return out("")
	case runstate.StatusSucceeded, runstate.StatusFailed:
		return fail("run %s already ended as %s; nothing to cancel", st.RunID, st.Status)
	}
	const channel = "non-tty"
	if _, err := run.Append(runstate.Event{Type: runstate.EvCancelRequested, CancelRequested: &runstate.CancelRequested{Actor: "cli", Channel: channel}}); err != nil {
		return fail("cannot record the cancel request: %v", err)
	}
	if err := os.WriteFile(filepath.Join(run.Dir, runstate.CancelFile), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return fail("%v", err)
	}
	deadline := time.Now().Add(cancelWait)
	for {
		st, _, err = run.Load()
		if err != nil {
			return fail("%v", err)
		}
		if runstate.Terminal(st.Status) {
			break
		}
		if st.Status == runstate.StatusWaiting || !runstate.RunnerAlive(st) {
			// runner が居ない（待ちで止まっている run、または落ちた run）。子プロセスが残っていれば止め、停止を自分で記録する。
			// 待機中の run の PID は終わった runner のもので、別のプロセスに再利用されていても待たない。
			for _, u := range st.Units {
				if x := u.Running(); x != nil {
					engine.StopOrphan(x.PID, 5*time.Second)
				}
			}
			if _, err := engine.AppendEnding(run, func(cur *runstate.State) ([]runstate.Event, error) {
				if runstate.Terminal(cur.Status) {
					return nil, nil
				}
				return engine.CancelEvents(cur, "cli", channel, "runner was not alive; stopped by cancel"), nil
			}); err != nil {
				// runner が同時に終えた等。読み直して終端なら良い。
				if st2, _, lerr := run.Load(); lerr == nil && runstate.Terminal(st2.Status) {
					break
				}
				return fail("cannot record the stop: %v", err)
			}
			continue
		}
		if time.Now().After(deadline) {
			return fail("run %s did not stop within %s (runner pid %d is alive); the cancel request stays recorded", st.RunID, cancelWait, st.PID)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st.Status != runstate.StatusCancelled {
		return fail("run %s ended as %s before the cancel took effect", st.RunID, st.Status)
	}
	return out("")
}
