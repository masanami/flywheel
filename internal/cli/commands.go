package cli

import (
	"fmt"
	"io"
	"os/exec"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/server"
	"github.com/masanami/flywheel/internal/view"
)

// flagDef は 1 つのフラグの宣言。HasValue が true なら値を取るフラグ
// （例: --title <t>）、false なら真偽の切り替えフラグ（例: --stdin）。
type flagDef struct {
	Name     string
	HasValue bool
	Required bool
	// Repeatable が true のフラグは複数回指定でき、指定された順に Args.Multi へ集める
	// （HasValue と併せて使う。Values には最後の値も入る）。
	Repeatable bool
}

// UnlimitedPositional は Command.MaxPositional に置くと、位置引数の個数に上限が無いことを表す。
const UnlimitedPositional = -1

// Command は 1 つの CLI コマンドの宣言的な定義。
// Path はコマンド名のトークン列（`op add` のような複合コマンドは 2 要素）。
// フラグ・位置引数の個数・OneOfGroups（ちょうど 1 つを要求するフラグの組）
// はここに宣言し、Run には規則を書かない（CLI は core の代わりに規則を
// 実装しない。本チケットでは Run は常にスタブ）。
type Command struct {
	Path          []string
	MinPositional int
	// MaxPositional は位置引数の上限。UnlimitedPositional なら上限なし（`dep add` の依存先）。
	MaxPositional int
	Flags         []flagDef
	OneOfGroups   [][]string
	// RequiresStore が true のコマンドは、Run を呼ぶ前に --workspace の解決規則で
	// ワークスペースのストアを開く（internal/core/internal/store の直輸入は
	// Go の internal 規則で禁止されているため、internal/core の公開 API 経由）。
	// 開けなければ Run を呼ばずに store_not_found・store_too_new・store_busy・
	// store_error を返す（init と読み取りを含む全コマンドが対象＝完了条件）。
	// init だけは false にし、自分自身でワークスペースの作成を行う（PD6:
	// init は親へ遡らない。ワークスペースが無くても新規に作るのが init の役目）。
	// ゼロ値は false（ストアを開かない）。テスト専用のアドホックなコマンドは
	// この既定を利用し、ストアの有無に影響されない。
	RequiresStore bool
	// StartsCycle が非 nil のコマンドは、Run が成功した後に、サイクルを始めるかを決めて始める（フラグ --no-cycle を受ける）。
	// 返す値はサイクルの記録の trigger で、空なら始めない。Run が失敗したときは呼ばない。
	StartsCycle func(Args) string
	Run         func(Args) (any, error)
}

// Args はコマンドの Run に渡される、解析済みの引数。
type Args struct {
	Positional []string
	Values     map[string]string
	// Multi は Repeatable なフラグの値を指定順に持つ。
	Multi map[string][]string
	Bools map[string]bool
	Stdin io.Reader
	// Stderr は標準エラー出力（serve の待ち受けの 1 行など、結果とは別に出す表示用）。
	Stderr io.Writer
	// Stdout は標準出力（cycle の周の開始の 1 行など、結果の出力より前に書く表示用）。
	Stdout io.Writer
	// Store は RequiresStore が true のコマンドにだけ設定される、開いた
	// ワークスペースのストア。Run は Close してはならない（呼び出し元の run が
	// 責任を持つ）。
	Store *core.Store
	// Chat は対話の欄の印（環境変数）。印が無ければ nil。経路と方式は channelFor・verifierFor がここから決める。
	Chat *chatMark
	// LookPath は gh・claude・claude-harness-run（flow のプラグインの場所の解決）の実行ファイルの探し方。nil なら exec.LookPath（PATH 上を探す）。
	// テストが、プロセス全体の PATH を書き換えずに偽の gh・claude の場所をテストごとに渡すために使う。
	LookPath func(file string) (string, error)
	// CycleStart は操作が成立した後にサイクルを切り離して始める処理（nil なら始められない扱い〔unavailable〕。
	// 本番の入口の Run が server.StartCycle を渡す。テストが偽の処理を渡して、呼ばれた回数と渡された契機を確かめる）。
	CycleStart server.CycleStarter
	// ReleaseStart は承認の後に、サイクルは始めずに承認した課題の承認済みの release だけを流す処理（auto_cycle が偽のとき。
	// nil なら起動できない扱い。本番の入口の Run が server.StartRelease を渡す）。
	ReleaseStart server.ReleaseStarter
	// ReadVersion は動いているバイナリの版の読み取り。nil なら core.ReadVersion（Issue #593）。
	// テストが、パッケージ変数を差し替えずに、ビルド情報の有り・無しをテストごとに渡すために使う。
	ReadVersion func() (core.VersionInfo, error)
	// Installation is non-nil only for the shared account-wide executable.
	Installation      *core.ManagedInstallation
	InstallationLease *core.InstallationLease
}

// lookPathFunc は実行ファイルの探し方（exec.LookPath と同じ形）。
type lookPathFunc = func(file string) (string, error)

// lookPath は a の実行ファイルの探し方（既定は exec.LookPath）。
func (a Args) lookPath() lookPathFunc {
	if a.LookPath != nil {
		return a.LookPath
	}
	return exec.LookPath
}

// readVersion は a のバイナリの版の読み取り（既定は core.ReadVersion）。
func (a Args) readVersion() (core.VersionInfo, error) {
	if a.ReadVersion != nil {
		return a.ReadVersion()
	}
	return core.ReadVersion()
}

// commonFlags はすべてのコマンドに共通のフラグ。
var commonFlags = []flagDef{
	{Name: "workspace", HasValue: true},
	{Name: "json", HasValue: false},
}

// noCycleFlag は StartsCycle を持つコマンドが受ける、サイクルを始めないフラグ。
var noCycleFlag = flagDef{Name: "no-cycle", HasValue: false}

// startsCycle は固定の契機でサイクルを始める StartsCycle。
func startsCycle(trigger string) func(Args) string {
	return func(Args) string { return trigger }
}

// runInit は `flywheel init` の実装。core.Init を呼ぶだけで、遷移や承認の規則は
// 一切持たない（P2・P4）。
func runInit(a Args) (any, error) {
	res, err := core.Init(a.Values["workspace"])
	if err != nil {
		return nil, mapCoreErr(err)
	}
	if a.Installation != nil {
		if err := a.Installation.RegisterWorkspace(res.Workspace); err != nil {
			return nil, NewError(CodeInternalError, err.Error())
		}
	}
	return textOutput{
		json: view.FromInitResult(res),
		text: initText(res),
	}, nil
}

// initText は --json 無しの init の表示（show と同じ「項目: 値」の形）。
func initText(res *core.InitResult) string {
	created := "いいえ（既存のストアをそのまま使います）"
	if res.Created {
		created = "はい"
	}
	settings := "作っていない（既にある .claude/settings.json は読まず、そのままにします）"
	if res.ClaudeSettingsCreated {
		settings = "作った（.claude/settings.json）"
	}
	return fmt.Sprintf("ワークスペース: %s\nストア:         %s\n新規作成:       %s\nClaude Code の設定: %s\n", res.Workspace, res.StorePath, created, settings)
}

// defaultCommands は docs/features/m1-core.md §IF / API の全コマンドを登録する。
// この表に無いコマンドは足さない。init・version 以外はすべて
// RequiresStore: true（完了条件「init と読み取りを含むすべてのコマンドを
// store_too_new で拒否する」の対象。init 自身は自分でワークスペースを作る
// ため false。version はバイナリの版を読むだけで、版の食い違うストアでも動く）。
func defaultCommands() []Command {
	return []Command{
		{
			Path: []string{"init"},
			Run:  runInit,
		},
		{
			Path:          []string{"create"},
			RequiresStore: true,
			Flags: []flagDef{
				{Name: "title", HasValue: true, Required: true},
				{Name: "description", HasValue: true},
				{Name: "done-criteria", HasValue: true},
				{Name: "urgency", HasValue: true},
				{Name: "spec", HasValue: true},
				{Name: "spec-base", HasValue: true},
				{Name: "requirement", HasValue: true},
				{Name: "request-file", HasValue: true},
			},
			Run: runCreate,
		},
		{
			Path:          []string{"requirement", "create"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "title", HasValue: true, Required: true}, {Name: "request-file", HasValue: true}},
			Run:           runRequirementCreate,
		},
		{
			Path:          []string{"close-issue"},
			RequiresStore: true, MinPositional: 1, MaxPositional: 1, Run: runCloseIssue,
		},
		{
			Path:          []string{"show"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         []flagDef{{Name: "plan", HasValue: false}},
			Run:           runShow,
		},
		{
			Path:          []string{"list"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "status", HasValue: true}},
			Run:           runList,
		},
		{
			Path:          []string{"edit"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags: []flagDef{
				{Name: "title", HasValue: true},
				{Name: "description", HasValue: true},
				{Name: "done-criteria", HasValue: true},
				{Name: "urgency", HasValue: true},
				{Name: "headline", HasValue: true},
				{Name: "context", HasValue: true},
				{Name: "expected", HasValue: true},
				{Name: "actual", HasValue: true},
				{Name: "non-goals", HasValue: true},
				{Name: "figure", HasValue: true},
				{Name: "spec", HasValue: true},
				{Name: "spec-base", HasValue: true},
			},
			Run: runEdit,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」
			// （#84）が `--auto [<C-ID>]` を足す。`--auto` と `--priority` は
			// OneOfGroups でちょうど1つを要求する（同時指定・両方省略は
			// usage_error）。位置引数の数（0〜1）は「--auto は ID を省略
			// できる・--priority は ID が必須」という条件付きの規則になり
			// 宣言的な MinPositional では表せないため、runClassify が
			// --priority のときだけ位置引数の有無を検査する。
			Path:          []string{"classify"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Flags: []flagDef{
				{Name: "priority", HasValue: true},
				{Name: "auto", HasValue: false},
			},
			OneOfGroups: [][]string{{"priority", "auto"}},
			Run:         runClassify,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」（#85）が
			// `--auto [<C-ID>]` を足す。`--auto`・`--file`・`--stdin` は OneOfGroups で
			// ちょうど 1 つを要求する（同時指定・すべて省略は usage_error）。位置
			// 引数の数（0〜1）は「--auto は ID を省略できる・--file／--stdin は ID が
			// 必須」という条件付きの規則になり宣言的な MinPositional では表せない
			// ため、runPlan が --file／--stdin のときだけ位置引数の有無を検査する
			// （classify と同じ形）。
			Path:          []string{"plan"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Flags: []flagDef{
				{Name: "file", HasValue: true},
				{Name: "stdin", HasValue: false},
				{Name: "auto", HasValue: false},
			},
			OneOfGroups: [][]string{{"file", "stdin", "auto"}},
			Run:         runPlan,
		},
		{
			Path:          []string{"submit"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Run:           runSubmit,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」（S2）が
			// `--auto [<C-ID>]` を足す。`--auto` と `--result` は OneOfGroups でちょうど
			// 1 つを要求する（同時指定・両方省略は usage_error）。位置引数の数（0〜1）は
			// 「--auto は ID を省略できる・--result は ID が必須」という条件付きの規則に
			// なるため、runVerify が --result のときだけ位置引数の有無を検査する
			// （classify と同じ形）。
			Path:          []string{"verify"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Flags: []flagDef{
				{Name: "result", HasValue: true},
				// --question は T10 (verify --result uncertain) にだけ要るが、
				// 省略は validation_failed（usage_error ではない）にすると仕様で
				// 決まっているため、ここでは必須フラグにしない。
				{Name: "question", HasValue: true},
				{Name: "question-title", HasValue: true},
				{Name: "auto", HasValue: false},
			},
			OneOfGroups: [][]string{{"result", "auto"}},
			Run:         runVerify,
		},
		{
			Path:          []string{"hold"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			// --question の省略も validation_failed（usage_error ではない）。--kind の省略は人の対応を待つ保留
			// （human）で、閉集合外の値は validation_failed。
			Flags: []flagDef{{Name: "question", HasValue: true}, {Name: "question-title", HasValue: true}, {Name: "kind", HasValue: true}},
			Run:   runHold,
		},
		{
			// 親が直接行った作業を完了として記録する（課題 #452。T17）。種類が親が直接行う（parent_direct）の
			// 保留にある課題だけに使える。--artifact（成果物の参照）は 1 件以上必須で複数回指定できる。
			// 本人確認は求めない（承認は approve で行う）。
			Path:          []string{"complete-direct"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags: []flagDef{
				{Name: "artifact", HasValue: true, Required: true, Repeatable: true},
				{Name: "note", HasValue: true},
			},
			Run: runCompleteDirect,
		},
		{
			// 引き取り中のタスク 1 つを、成果物の PR を記録して済みにする。課題の完了の検証は飛ばさない。本人確認は求めない。
			Path:          []string{"task", "mark-done"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         []flagDef{{Name: "pr", HasValue: true, Required: true}},
			Run:           runTaskComplete,
		},
		{
			// 未着手のタスクの操作とフローを付け替える（計画の承認・タスクの枠は変えない）。本人確認つき。サイクルは始めない。
			Path:          []string{"task", "set-flow"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "operation", HasValue: true, Required: true}, {Name: "reason", HasValue: true, Required: true}}, relayedFlags()...),
			Run:           runTaskSetFlow,
		},
		{
			Path:          []string{"answer"},
			StartsCycle:   startsCycle(core.CycleTriggerAnswer),
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			// --answer（保留への回答）と --choice・--text（計画の承認待ちの問いへの答え。--option があれば下書きの問いへの答え）の
			// 組み合わせは runAnswer が検査する。
			Flags: append([]flagDef{
				{Name: "answer", HasValue: true}, {Name: "replan", HasValue: false}, {Name: "option", HasValue: true}, {Name: "hold", HasValue: true},
				{Name: "choice", HasValue: true, Repeatable: true}, {Name: "text", HasValue: true, Repeatable: true},
			}, relayedFlags()...),
			Run: runAnswer,
		},
		{
			// 課題の取り下げ（docs/features/m4.5-learning-and-self-improvement.md S4。M45H28）。
			// 本人確認つき（端末か --relayed）。UI には口を置かない。--reason の空は runWithdraw が usage_error にする。
			Path:          []string{"withdraw"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "reason", HasValue: true, Required: true}}, relayedFlags()...),
			Run:           runWithdraw,
		},
		{
			Path:          []string{"approve"},
			StartsCycle:   startsCycle(core.CycleTriggerApprove),
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "hold-release", HasValue: false}, {Name: "reopen", HasValue: false}}, relayedFlags()...),
			Run:           runApprove,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」（S2）。本人確認つき。
			Path:          []string{"budget"},
			StartsCycle:   startsCycle(core.CycleTriggerBudget),
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags: append([]flagDef{
				{Name: "impl-usd", HasValue: true},
				{Name: "review-usd", HasValue: true},
				{Name: "task", HasValue: true},
				{Name: "limit", HasValue: true},
			}, relayedFlags()...),
			Run: runBudget,
		},
		{
			Path:          []string{"reject"},
			StartsCycle:   startsCycle(core.CycleTriggerReject),
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags: append([]flagDef{
				{Name: "reason", HasValue: true, Required: true},
				{Name: "field", HasValue: true, Repeatable: true},
			}, relayedFlags()...),
			Run: runReject,
		},
		{
			// 提案の見送り（docs/features/proposal-pass.md。T23）。本人確認つき。進める仕事が増えないので、サイクルは始めない。
			Path:          []string{"pass"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "reason", HasValue: true}}, relayedFlags()...),
			Run:           runPass,
		},
		{
			// 分類した後の課題の優先度を変える（flywheel#1726。docs/features/proposal-pass.md 区切り 2）。本人確認つき。
			// 未分類の課題は classify（T2）で付ける。サイクルは始めない（走っているサイクルは次の回りで読み直す）。
			Path:          []string{"priority"},
			RequiresStore: true,
			MinPositional: 2,
			MaxPositional: 2,
			Flags:         relayedFlags(),
			Run:           runPriority,
		},
		{
			Path:          []string{"op", "add"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags: []flagDef{
				{Name: "kind", HasValue: true, Required: true},
				{Name: "summary", HasValue: true, Required: true},
				{Name: "ref", HasValue: true},
			},
			Run: runOpAdd,
		},
		{
			// 承認済みで未実行の release の実行（docs/features/m4.5-learning-and-self-improvement.md
			// §承認済みの release の実行）。承認を作らないので端末での確認を求めない。
			Path:          []string{"op", "exec"},
			RequiresStore: true,
			MaxPositional: 1,
			// --challenge は、その課題の承認済みで未実行の release だけを実行する（承認待ちの release の片付けはしない）。
			// 承認の後に release だけを流す起動（auto_cycle が偽のとき）が使う。
			Flags: []flagDef{{Name: "challenge", HasValue: true}},
			Run:   runOpExec,
		},
		{
			// 課題どうしの依存を足す・外す（docs/features/m4.5-learning-and-self-improvement.md
			// §課題どうしの依存）。本人確認は求めない（edit と同じ扱い）。
			Path:          []string{"dep", "add"},
			RequiresStore: true,
			MinPositional: 2,
			MaxPositional: UnlimitedPositional,
			Run:           runDepAdd,
		},
		{
			Path:          []string{"dep", "rm"},
			RequiresStore: true,
			MinPositional: 2,
			MaxPositional: UnlimitedPositional,
			Run:           runDepRm,
		},
		{
			// 取り込み元の Issue の無い課題を、あとから GitHub Issue に紐づける・外す（docs/features/
			// m2-github-issue-ingest.md §課題と Issue の紐づけ）。承認も本人確認も要らない（edit と同じ扱い）。
			Path:          []string{"bind"},
			RequiresStore: true,
			MinPositional: 2,
			MaxPositional: 2,
			Run:           runBind,
		},
		{
			Path:          []string{"unbind"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Run:           runUnbind,
		},
		{
			// 動いているバイナリのコミットとストアのスキーマの版。ストアを開かない（版の食い違うストア＝
			// store_too_new でも、ワークスペースの外でも、バイナリの版を読めるようにするため）。
			Path: []string{"version"},
			Run:  runVersion,
		},
		{
			Path:  []string{"update"},
			Flags: []flagDef{{Name: "check", HasValue: false}, {Name: "version", HasValue: true}, {Name: "download-to", HasValue: true}, {Name: "forget-workspace", HasValue: true}},
			Run:   runUpdate,
		},
		{
			// agent.json の許可した欄を書き換える。本人確認つき（端末か --relayed）。
			Path:          []string{"settings", "set"},
			RequiresStore: true,
			Flags:         append([]flagDef{{Name: "auto-cycle", HasValue: true}, {Name: "cycle-budget-usd", HasValue: true}, {Name: "max-run-budget-usd", HasValue: true}, {Name: "max-parallel-runs", HasValue: true}, {Name: "size-budget", HasValue: true, Repeatable: true}, {Name: "autonomy", HasValue: true}, {Name: "flow", HasValue: true, Repeatable: true}}, relayedFlags()...),
			Run:           runSettingsSet,
		},
		{
			// 宣言（connectors.json）の form: flow の委譲先へ、フローを動かす操作を末尾に 1 つ足す。本人確認つき（端末か --relayed）。
			Path:          []string{"connectors", "add-flow-operation"},
			RequiresStore: true,
			Flags:         append([]flagDef{{Name: "connector", HasValue: true, Required: true}, {Name: "flow", HasValue: true, Required: true}, {Name: "operation", HasValue: true}}, relayedFlags()...),
			Run:           runConnectorsAddFlowOperation,
		},
		{
			// 目標の一覧（読み取りだけ。既定は active）。
			Path:          []string{"goal", "list"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "status", HasValue: true}},
			Run:           runGoalList,
		},
		{
			// 目標を足す。本人確認つき（端末か --relayed）。
			Path:          []string{"goal", "add"},
			RequiresStore: true,
			Flags:         append([]flagDef{{Name: "statement", HasValue: true, Required: true}, {Name: "due", HasValue: true}}, relayedFlags()...),
			Run:           runGoalAdd,
		},
		{
			// 目標の文・期限を直す。本人確認つき（端末か --relayed）。
			Path:          []string{"goal", "edit"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "statement", HasValue: true}, {Name: "due", HasValue: true}, {Name: "clear-due", HasValue: false}}, relayedFlags()...),
			Run:           runGoalEdit,
		},
		{
			// 目標を取り下げる（記録は残す）。本人確認つき（端末か --relayed）。
			Path:          []string{"goal", "withdraw"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "reason", HasValue: true, Required: true}}, relayedFlags()...),
			Run:           runGoalWithdraw,
		},
		{
			// SV の仮決めの一覧（読み取りだけ。既定は未確認の見てほしいもの。--all で記録だけのものと確かめ済みを含む全部）。
			Path:          []string{"provisional", "list"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "all", HasValue: false}},
			Run:           runProvisionalList,
		},
		{
			// SV の仮決めを 1 件認める。本人確認つき（端末か --relayed。`answer` と同じ）。
			Path:          []string{"provisional", "confirm"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         relayedFlags(),
			Run:           runProvisionalConfirm,
		},
		{
			// SV の仮決めを 1 件直す。本人確認つき（端末か --relayed。`provisional confirm` と同じ）。
			Path:          []string{"provisional", "correct"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Flags:         append([]flagDef{{Name: "text", HasValue: true, Required: true}}, relayedFlags()...),
			Run:           runProvisionalCorrect,
		},
		{
			// 課題に目標を付ける。本人確認つき（端末か --relayed）。取り下げた目標は付けられない。
			Path:          []string{"goal", "link"},
			RequiresStore: true,
			MinPositional: 2,
			MaxPositional: 2,
			Flags:         relayedFlags(),
			Run:           runGoalLink,
		},
		{
			// 課題から目標を外す。本人確認つき（端末か --relayed）。
			Path:          []string{"goal", "unlink"},
			RequiresStore: true,
			MinPositional: 2,
			MaxPositional: 2,
			Flags:         relayedFlags(),
			Run:           runGoalUnlink,
		},
		{
			Path:          []string{"status"},
			RequiresStore: true,
			Run:           runStatus,
		},
		{
			Path:          []string{"log"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Run:           runLog,
		},
		{
			// Issue #54: 宣言の読み込み・--source の絞り込み・config_*/store_too_new
			// の写像だけを行う（取り込みの本体は #59）。--dry-run は S2 のため
			// ここでは足さない。
			// 引数が無ければ取り込み済みの追従だけ（新しい課題は作らない）。
			// `<指定>...`（`<owner>/<repo>#<番号>` か番号）は選んだ Issue だけを課題にする。
			Path:          []string{"ingest"},
			StartsCycle:   ingestStartsCycle,
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: UnlimitedPositional,
			Flags:         []flagDef{{Name: "source", HasValue: true}},
			Run:           runIngest,
		},
		{
			// docs/features/m2-github-issue-ingest.md §IF / API「`flywheel mark-read
			// <C-ID>`」（#72）。ネットワークへ接続しない（core.MarkRead は `gh` を
			// 呼ばない＝QH13）。
			Path:          []string{"mark-read"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Run:           runMarkRead,
		},
		{
			// docs/features/m3-invoker-delegation.md §観測・§IF / API「runs」
			// （#81）。`<C-ID>` は省略できる（全件）。
			Path:          []string{"runs"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Flags:         []flagDef{{Name: "open", HasValue: false}},
			Run:           runRuns,
		},
		{
			// docs/features/m4.5-learning-and-self-improvement.md §効果の測定（S3）。読み取りだけで、
			// 判断点も claude も起動しない。
			// --compare <C-ID>（S4）は --since・--until と同時に指定できない（run の中の usage_error）。
			Path:          []string{"metrics"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "since", HasValue: true}, {Name: "until", HasValue: true}, {Name: "compare", HasValue: true}},
			Run:           runMetrics,
		},
		{
			// docs/features/flow-metrics.md の S1。metrics と同じく読み取りだけで、判断点も claude も起動しない。
			Path:          []string{"metrics", "flows"},
			RequiresStore: true,
			Flags: []flagDef{
				{Name: "since", HasValue: true}, {Name: "until", HasValue: true},
				{Name: "repo", HasValue: true, Repeatable: true}, {Name: "flow", HasValue: true, Repeatable: true},
			},
			Run: runMetricsFlows,
		},
		{
			// docs/features/benchmark.md の「CLI（S1）」の results。読み取りだけ。
			Path:          []string{"benchmark", "results"},
			RequiresStore: true,
			MaxPositional: 1,
			Flags:         []flagDef{{Name: "set", HasValue: true}},
			Run:           runBenchmarkResults,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」（#86）。位置引数は
			// 取らない。`--trigger` の省略は manual（runCycle）。
			Path:          []string{"cycle"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "trigger", HasValue: true}, {Name: "detach", HasValue: false}, {Name: "side", HasValue: true}},
			Run:           runCycle,
		},
		{
			// docs/features/core-redesign.md §走っているサイクルを見る・止める（S4a）。状態を読む（止まった周があれば core が中断で閉じる。作業ログには載せない）。本人確認は求めない。
			Path:          []string{"cycle", "status"},
			RequiresStore: true,
			Run:           runCycleStatus,
		},
		{
			// 同上。走っているサイクルの記録に止める指示（stop_requested_at）を書く。本人確認は求めない
			// （止めても、取り消せない操作は起きない）。
			Path:          []string{"cycle", "stop"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "side", HasValue: true}},
			Run:           runCycleStop,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」（S2。#102）。
			// `<C-ID>` は省略できる（進行中で承認済みの計画を持つ課題すべて）。
			Path:          []string{"run"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Run:           runRun,
		},
		{
			// docs/features/m4.5-learning-and-self-improvement.md §IF / API（S3）。
			// `<C-ID>` は省略できる（未分類の発生を持つ完了・対応待ちの課題すべて）。
			Path:          []string{"learn"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 1,
			Run:           runLearn,
		},
		{
			// docs/features/m4.5-learning-and-self-improvement.md §IF / API（S4）。位置引数も必須のフラグも無い。
			// 承認を作らないので端末は求めない。
			Path:          []string{"improve"},
			RequiresStore: true,
			MinPositional: 0,
			MaxPositional: 0,
			Run:           runImprove,
		},
		{
			// docs/features/m5-tom-migration-and-switchover.md §書き出し（S1）。ストアを読むだけ。
			Path:          []string{"export"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "out", HasValue: true, Required: true}},
			Run:           runExport,
		},
		{
			// 同 §再構築（S1）。行の無いストアへ書き出しを読み込む（作業ログには載せない）。
			Path:          []string{"import"},
			RequiresStore: true,
			Flags:         []flagDef{{Name: "in", HasValue: true, Required: true}},
			Run:           runImport,
		},
		{
			// docs/features/m3-invoker-delegation.md §IF / API「CLI」（S2）。本人確認も
			// 端末も要らない単発の操作（作業ログには載せない）。
			Path:          []string{"slot", "clear"},
			RequiresStore: true,
			MinPositional: 1,
			MaxPositional: 1,
			Run:           runSlotClear,
		},
		{
			// docs/features/m4-ui-server.md §IF / API「flywheel serve の引数」（S1）。
			// ストアは Run の前には開かない（fleet のワークスペースは server が要求ごとに
			// 開く）。bind 先を変える引数は持たない。
			Path:          []string{"serve"},
			RequiresStore: false,
			Flags:         []flagDef{{Name: "port", HasValue: true}, {Name: "fleet", HasValue: true}},
			Run:           runServe,
		},
	}
}
