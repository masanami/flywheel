package cli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
)

// このファイルは `flywheel flow`（start・status・resume・approve・cancel・export・copy・check・list・show と、切り離して進める内部の入口 __run-detached）の
// 配線を持つ。進め方・契約の JSON の組み立てはすべて internal/flow にあり、ここは引数を渡して終了コードを返すだけ。
// システムのフローは内部向けのコマンドで、flywheel help には「内部向け」の印つきで出す（__run-detached は出さない）。

// rawExit は、コマンドが標準出力・標準エラーへ自分で書き終えたことと、終了コードを表す Run の戻り値。
// 契約の JSON は 1 つの文書をそのまま標準出力へ出すので、共通の `{ok...}` の包みや `--json` の切り替えを通さない。
type rawExit struct{ code int }

// flowWorkspace は --workspace の値から直接ワークスペースの絶対パスを決める（無ければ FLYWHEEL_WORKSPACE、
// それも無ければカレントディレクトリ。親へは遡らない）。
func flowWorkspace(a Args) (string, error) {
	ws := a.Values["workspace"]
	if ws == "" {
		ws = os.Getenv("FLYWHEEL_WORKSPACE")
	}
	if ws == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		ws = wd
	}
	return filepath.Abs(ws)
}

// flowWorkspaceCheck はワークスペースが在る（<ws>/.flywheel が在る）ことを確かめる。無い場所に実行の置き場を作らない。
func flowWorkspaceCheck(ws string) *Error {
	if fi, err := os.Stat(filepath.Join(ws, ".flywheel")); err != nil || !fi.IsDir() {
		return NewError(CodeStoreNotFound, fmt.Sprintf("%s はワークスペースではない（.flywheel が無い）。--workspace で指定するか、flywheel init を先に実行する", ws))
	}
	return nil
}

func flowEnv(a Args) (flow.Env, *Error) {
	ws, err := flowWorkspace(a)
	if err != nil {
		return flow.Env{}, NewError(CodeInternalError, fmt.Sprintf("ワークスペースを決められない: %v", err))
	}
	if cerr := flowWorkspaceCheck(ws); cerr != nil {
		return flow.Env{}, cerr
	}
	return flow.Env{
		Workspace: ws, Stdout: a.Stdout, Stderr: a.Stderr, Getenv: os.Getenv, Getwd: os.Getwd,
		LookPath: a.LookPath, Version: binaryCommit(a),
	}, nil
}

// flowLaunchFlags は start・resume が必須で受ける --permission-mode（default・acceptEdits・auto のみ）と --delegated-run を検査する。
// 欠落・範囲外は使い方の誤り（実行の記録に触れる前に返す）。
func flowLaunchFlags(a Args) (mode, delegated string, err *Error) {
	mode, hasMode := a.Values["permission-mode"]
	if !hasMode || mode == "" {
		return "", "", NewError(CodeUsageError, "--permission-mode は必須です（default・acceptEdits・auto のいずれか）")
	}
	if err := flowPermissionModeValue(mode); err != nil {
		return "", "", err
	}
	delegated = a.Values["delegated-run"]
	if delegated == "" {
		return "", "", NewError(CodeUsageError, "--delegated-run は必須です（委譲する run の ID）")
	}
	return mode, delegated, nil
}

// flowPermissionModeValue は --permission-mode の値が受け付ける 3 つのどれかかを検査する。
func flowPermissionModeValue(mode string) *Error {
	if !slices.Contains([]string{string(core.PermissionModeDefault), string(core.PermissionModeAcceptEdits), string(core.PermissionModeAuto)}, mode) {
		return NewError(CodeUsageError, fmt.Sprintf("--permission-mode は default・acceptEdits・auto のいずれかを指定してください: %q", mode))
	}
	return nil
}

// flowBudgetCapFlag は start の --budget-cap-usd を検査して返す（無ければ 0＝絞らない）。定義の値との大小は flow が確かめる。
func flowBudgetCapFlag(a Args) (float64, *Error) {
	raw, ok := a.Values["budget-cap-usd"]
	if !ok {
		return 0, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(v > 0) || math.IsInf(v, 0) {
		return 0, NewError(CodeUsageError, fmt.Sprintf("--budget-cap-usd は正の数を指定してください: %q", raw))
	}
	return v, nil
}

// flowBudgetFlag は start の --budget-usd を検査して返す（無ければ 0＝定義の値）。受け付けるのは仕様の下書きフローだけで、
// 正の有限の数でなければ使い方の誤り。
func flowBudgetFlag(a Args) (float64, *Error) {
	raw, ok := a.Values["budget-usd"]
	if !ok {
		return 0, nil
	}
	if !flow.IsSpecDraftFlow(a.Positional[0]) {
		return 0, NewError(CodeUsageError, "--budget-usd は仕様の下書きフローだけ指定できます")
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(v > 0) || math.IsInf(v, 0) {
		return 0, NewError(CodeUsageError, fmt.Sprintf("--budget-usd は正の数を指定してください: %q", raw))
	}
	return v, nil
}

// flowPrimaryEngineFlag は --primary-engine（core が渡す、サイクルの始めに読んだ主の AI）を検査して返す（無ければ空）。
// 宣言が受け付ける値（claude・codex）以外は使い方の誤り。
func flowPrimaryEngineFlag(a Args) (string, *Error) {
	v, ok := a.Values["primary-engine"]
	if !ok {
		return "", nil
	}
	if v != "claude" && v != "codex" {
		return "", NewError(CodeUsageError, fmt.Sprintf("--primary-engine は claude か codex を指定してください: %q", v))
	}
	return v, nil
}

// flowPrimaryEngine は主の AI を宣言から読む。宣言を読めない（config_invalid）ときだけ、渡された値 fallback があればそれを使う。
// fallback が無ければ、いまどおり config_invalid の誤りを返す。
func flowPrimaryEngine(workspace, fallback string) (string, error) {
	decl, err := core.LoadAgentDeclaration(workspace)
	if err != nil {
		if fallback != "" && errors.Is(err, core.ErrConfigInvalid) {
			return fallback, nil
		}
		return "", mapCoreErr(err)
	}
	return decl.Engine(), nil
}

// flowStart は flow.Start（試験が引数の写しを確かめるために差し替える）。
var flowStart = flow.Start

func runFlowStart(a Args) (any, error) {
	mode, delegated, uerr := flowLaunchFlags(a)
	if uerr != nil {
		return nil, uerr
	}
	budget, uerr := flowBudgetFlag(a)
	if uerr != nil {
		return nil, uerr
	}
	budgetCap, uerr := flowBudgetCapFlag(a)
	if uerr != nil {
		return nil, uerr
	}
	fallback, uerr := flowPrimaryEngineFlag(a)
	if uerr != nil {
		return nil, uerr
	}
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	engine, err := flowPrimaryEngine(env.Workspace, fallback)
	if err != nil {
		return nil, err
	}
	env.PrimaryEngine = engine
	return rawExit{flowStart(env, flow.StartOptions{Name: a.Positional[0], Inputs: a.Multi["input"], PermissionMode: mode, DelegatedRun: delegated, BudgetUSD: budget, BudgetCapUSD: budgetCap, StopBeforePullRequest: a.Bools["stop-before-pull-request"]})}, nil
}

func runFlowStatus(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	return rawExit{flow.Status(env, a.Positional[0])}, nil
}

// flowResume は flow.Resume（試験が引数の写しを確かめるために差し替える）。
var flowResume = flow.Resume

func runFlowResume(a Args) (any, error) {
	mode, delegated, uerr := flowLaunchFlags(a)
	if uerr != nil {
		return nil, uerr
	}
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	o := flow.ResumeOptions{ID: a.Positional[0], Unit: a.Values["unit"], ApprovedRef: a.Values["approved-ref"], AnsweredBy: a.Values["answered-by"], PermissionMode: mode, DelegatedRun: delegated}
	_, o.HasInput = a.Values["input"]
	o.Input = a.Values["input"]
	_, o.HasNote = a.Values["note"]
	o.Note = a.Values["note"]
	return rawExit{flowResume(env, o)}, nil
}

// flowApprove・flowApproveByOwnerAnswer・flowApproveBySupervisorAction は flow の approve の 3 つの口、readOwnerGateAnswer・
// readSupervisorGateAnswer はストアのオーナーの回答・SV の答え（対処の記録）の読み取り（試験が引数の写しを確かめるために差し替える）。
var (
	flowApprove                   = flow.Approve
	flowApproveByOwnerAnswer      = flow.ApproveByOwnerAnswer
	flowApproveBySupervisorAction = flow.ApproveBySupervisorAction
	readOwnerGateAnswer           = loadOwnerGateAnswer
	readSupervisorGateAnswer      = loadSupervisorGateAnswer
)

// loadSupervisorGateAnswer はワークスペースのストアを開いて、SV が答えた対処の記録を読み、閉じる。
func loadSupervisorGateAnswer(ctx context.Context, workspace, actionID, runID string) (*core.SupervisorGateAnswer, error) {
	store, err := core.OpenWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.LoadSupervisorGateAnswer(ctx, actionID, runID)
}

// loadOwnerGateAnswer はワークスペースのストアを開いて、保留へのオーナーの回答を読み、閉じる。
func loadOwnerGateAnswer(ctx context.Context, workspace, holdID, runID string) (*core.OwnerGateAnswer, error) {
	store, err := core.OpenWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.LoadOwnerGateAnswer(ctx, holdID, runID)
}

// runFlowApprove は人が決める関門を解く。--owner-hold・--supervisor-action が無ければ端末で本人確認する（端末が無ければ断る）。
// --owner-hold・--supervisor-action は core が呼ぶ経路で、関門の入力と添え書きは引数で受けず、ストアに記録されたその保留への
// オーナーの回答・SV の答えの対処の記録から読む（--supervisor-action は、定義が任せた入力に限り関門を解く）。
func runFlowApprove(a Args) (any, error) {
	input, hasInput := a.Values["input"]
	note, hasNote := a.Values["note"]
	o := flow.ApproveOptions{ID: a.Positional[0], Unit: a.Values["unit"], Input: input, HasInput: hasInput, Note: note, HasNote: hasNote,
		PermissionMode: a.Values["permission-mode"], DelegatedRun: a.Values["delegated-run"]}
	hold, ownerHold := a.Values["owner-hold"]
	action, supervisorAction := a.Values["supervisor-action"]
	_, gateOpenedGiven := a.Values["gate-opened-at"]
	if supervisorAction {
		// SV が見た関門が開いた時刻（契約の requested_action.gate_opened_at）。空なら関門の同一性は照らさない。
		o.GateOpenedAt = a.Values["gate-opened-at"]
		if ownerHold || hasInput || hasNote || o.Unit != "" {
			return nil, NewError(CodeUsageError, "--supervisor-action は --owner-hold・--unit・--input・--note と一緒に指定できません（値は SV の答えの記録から読みます）")
		}
		if _, _, uerr := flowLaunchFlags(a); uerr != nil {
			return nil, uerr
		}
	} else if ownerHold {
		if hasInput || hasNote || o.Unit != "" || gateOpenedGiven {
			return nil, NewError(CodeUsageError, "--owner-hold は --unit・--input・--note・--gate-opened-at と一緒に指定できません（値は保留への回答から読みます）")
		}
		if _, _, uerr := flowLaunchFlags(a); uerr != nil {
			return nil, uerr
		}
	} else if _, given := a.Values["permission-mode"]; given {
		if uerr := flowPermissionModeValue(o.PermissionMode); uerr != nil {
			return nil, uerr
		}
	}
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	if supervisorAction {
		ans, err := readSupervisorGateAnswer(context.Background(), env.Workspace, action, o.ID)
		switch {
		case err == nil:
			return rawExit{flowApproveBySupervisorAction(env, o, &flow.SupervisorGateAnswer{ActionID: ans.ActionID, Input: ans.Input, Note: ans.Note, RecordedAt: ans.RecordedAt}, "")}, nil
		case errors.Is(err, core.ErrNotFound), errors.Is(err, core.ErrVerificationRejected):
			// 在らない ID・別の run の待ち・pending でない記録・モードの変化は、コマンドの失敗でなく、関門を解かない断りにする。
			return rawExit{flowApproveBySupervisorAction(env, o, nil, err.Error())}, nil
		default:
			return nil, mapCoreErr(err)
		}
	}
	if ownerHold {
		ans, err := readOwnerGateAnswer(context.Background(), env.Workspace, hold, o.ID)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		return rawExit{flowApproveByOwnerAnswer(env, o, flow.OwnerAnswer{HoldID: ans.HoldID, Input: ans.Input, Note: ans.Note, By: ans.By, RaisedAt: ans.RaisedAt})}, nil
	}
	verifier := newTTYConfirmVerifier(a.Stdin)
	o.Confirm = func(summary, expected string) (string, error) {
		// 要約は委譲先が書いた文を含むので、端末へ出す前に制御文字を見える形にする。
		return verifier.Confirm(core.EscapeControl(summary, true), expected)
	}
	code, err := flowApprove(env, o)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return rawExit{code}, nil
}

func runFlowCancel(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	return rawExit{flow.Cancel(env, a.Positional[0])}, nil
}

func runFlowExport(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	decl, err := core.LoadAgentDeclaration(env.Workspace)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	env.PrimaryEngine = decl.Engine()
	return rawExit{flow.Export(env, a.Positional[0])}, nil
}

// runFlowCopy は複製の口。--name・--display-name は、空の値でも指定されたものとして渡す（省いたときは任せる）。
// --json なら標準出力を、できたフォルダーのパスの 1 行でなく複製の結果の JSON 1 つにする。
func runFlowCopy(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	decl, err := core.LoadAgentDeclaration(env.Workspace)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	env.PrimaryEngine = decl.Engine()
	o := flow.CopyOptions{Source: a.Positional[0], JSON: a.Bools["json"]}
	if v, ok := a.Values["name"]; ok {
		o.Name = &v
	}
	if v, ok := a.Values["display-name"]; ok {
		o.DisplayName = &v
	}
	return rawExit{flow.Copy(env, o)}, nil
}

// runFlowSkillImport は取り込みの口。--name は空の値でも指定されたものとして渡す（省いたときはフォルダーの名前）。
func runFlowSkillImport(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	o := flow.SkillImportOptions{Flow: a.Positional[0], Dir: a.Positional[1], JSON: a.Bools["json"]}
	if v, ok := a.Values["name"]; ok {
		o.Name = &v
	}
	return rawExit{flow.SkillImport(env, o)}, nil
}

// runFlowSave は保存の口。標準入力から JSON 1 つ（バージョン・ステップごとの直し・limits の直し）を読む。
func runFlowSave(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	decl, err := core.LoadAgentDeclaration(env.Workspace)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	env.PrimaryEngine = decl.Engine()
	return rawExit{flow.Save(env, flow.SaveOptions{Name: a.Positional[0], Input: a.Stdin})}, nil
}

func runFlowCheck(a Args) (any, error) {
	fallback, uerr := flowPrimaryEngineFlag(a)
	if uerr != nil {
		return nil, uerr
	}
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	engine, err := flowPrimaryEngine(env.Workspace, fallback)
	if err != nil {
		return nil, err
	}
	env.PrimaryEngine = engine
	return rawExit{flow.Check(env, flow.CheckOptions{Names: a.Positional, JSON: a.Bools["json"]})}, nil
}

// flowReadEnv は読み取りの口（list・show）の Env。主の AI は検査に使う（名前の読み替えはしない）。
// 出力は JSON だけなので、--json の有無で切り替えない。
func flowReadEnv(a Args) (flow.Env, *Error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return flow.Env{}, cerr
	}
	decl, err := core.LoadAgentDeclaration(env.Workspace)
	if err != nil {
		return flow.Env{}, mapCoreErr(err)
	}
	env.PrimaryEngine = decl.Engine()
	return env, nil
}

func runFlowList(a Args) (any, error) {
	env, cerr := flowReadEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	return rawExit{flow.List(env)}, nil
}

func runFlowShow(a Args) (any, error) {
	env, cerr := flowReadEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	return rawExit{flow.Show(env, a.Positional[0])}, nil
}

func runFlowRunDetached(a Args) (any, error) {
	env, cerr := flowEnv(a)
	if cerr != nil {
		return nil, cerr
	}
	return rawExit{flow.RunDetached(env, a.Positional[0])}, nil
}

// flowCommands は flow のコマンドの登録。いずれも実行の置き場は --workspace から直接決め、ストアを開くのは
// approve の --owner-hold・--supervisor-action（保留への回答・SV の答えの読み取り）だけ。
func flowCommands() []Command {
	return []Command{
		{
			Path: []string{"flow", "start"}, MinPositional: 1, MaxPositional: 1,
			Flags: []flagDef{
				{Name: "input", HasValue: true, Repeatable: true},
				// 権限モードと、委譲の子の目印に使う run の ID。必須化と使い道は後続のタスクが足す（いまは受けるだけ）。
				{Name: "permission-mode", HasValue: true},
				{Name: "delegated-run", HasValue: true},
				{Name: "budget-usd", HasValue: true},
				// 定義の limits.budget_usd を、それ以下の額に絞る（ベンチマークの試行が、実行の残りの額で付ける）。
				{Name: "budget-cap-usd", HasValue: true},
				// 最初に入ろうとする pull-request のステップの前で実行を終える（ベンチマークの試行が付ける）。
				{Name: "stop-before-pull-request", HasValue: false},
				// core がサイクルの始めに読んだ主の AI。宣言を読めないときだけ使う（宣言を読めるときは宣言の値）。
				{Name: "primary-engine", HasValue: true},
			},
			Run: runFlowStart,
		},
		{Path: []string{"flow", "status"}, MinPositional: 1, MaxPositional: 1, Run: runFlowStatus},
		{
			Path: []string{"flow", "resume"}, MinPositional: 1, MaxPositional: 1,
			Flags: []flagDef{
				{Name: "unit", HasValue: true}, {Name: "input", HasValue: true}, {Name: "note", HasValue: true},
				{Name: "approved-ref", HasValue: true}, {Name: "answered-by", HasValue: true},
				{Name: "permission-mode", HasValue: true}, {Name: "delegated-run", HasValue: true},
			},
			Run: runFlowResume,
		},
		{
			Path: []string{"flow", "approve"}, MinPositional: 1, MaxPositional: 1,
			Flags: []flagDef{
				{Name: "unit", HasValue: true}, {Name: "input", HasValue: true}, {Name: "note", HasValue: true},
				{Name: "permission-mode", HasValue: true}, {Name: "delegated-run", HasValue: true}, {Name: "owner-hold", HasValue: true},
				{Name: "supervisor-action", HasValue: true}, {Name: "gate-opened-at", HasValue: true},
			},
			Run: runFlowApprove,
		},
		{Path: []string{"flow", "cancel"}, MinPositional: 1, MaxPositional: 1, Run: runFlowCancel},
		// 写す口・複製の口・確かめる口（ワークスペースの定義 .flywheel/flows/<名前>.yaml と <名前>/flow.yaml）。
		{Path: []string{"flow", "export"}, MinPositional: 1, MaxPositional: 1, Run: runFlowExport},
		{
			Path: []string{"flow", "copy"}, MinPositional: 1, MaxPositional: 1,
			Flags: []flagDef{{Name: "name", HasValue: true}, {Name: "display-name", HasValue: true}},
			Run:   runFlowCopy,
		},
		{
			Path: []string{"flow", "skill-import"}, MinPositional: 2, MaxPositional: 2,
			Flags: []flagDef{{Name: "name", HasValue: true}},
			Run:   runFlowSkillImport,
		},
		{Path: []string{"flow", "save"}, MinPositional: 1, MaxPositional: 1, Run: runFlowSave},
		{
			Path: []string{"flow", "check"}, MinPositional: 0, MaxPositional: UnlimitedPositional,
			Flags: []flagDef{{Name: "primary-engine", HasValue: true}},
			Run:   runFlowCheck,
		},
		// 読み取りの口。ストアを開かず、ワークスペースに何も書かない。
		{Path: []string{"flow", "list"}, MinPositional: 0, MaxPositional: 0, Run: runFlowList},
		{Path: []string{"flow", "show"}, MinPositional: 1, MaxPositional: 1, Run: runFlowShow},
		{Path: []string{"flow", flow.DetachedRunnerCmd}, MinPositional: 1, MaxPositional: 1, Run: runFlowRunDetached},
	}
}
