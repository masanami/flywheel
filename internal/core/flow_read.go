package core

// このファイルは、フローの一覧と詳細（画面の API の材料）を読む口を持つ。
//
// core は YAML を読まない。フローの定義の読み取りは同じ実行ファイルの `flow list`・`flow show`（internal/flow の側）で、
// 起動は IF（FlowReadClient。internal/invoker が実装し、internal/cli が組み立てて渡す）を通す。ここでは、その JSON を写した型と、
// 委譲先の宣言（.flywheel/connectors.json）から決める使われ方・派生元の欄・差の一言・条件つきの判定だけを持つ。
// 読むだけで、ストアも宣言も変えない。フローの名前も本数も持たない（システムかどうかは flow list の kind で決める）。

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrFlowReadFailed は、フローの定義を読む口（flow list・flow show）が使えなかった・結果を読めなかったことを表す。
var ErrFlowReadFailed = errors.New("core: the flow definitions could not be read")

// flowReadTimeoutSec は読み取りのコマンド 1 回の上限（秒）。
const flowReadTimeoutSec = 120

// FlowReadClient は core が定義する、フローの定義を読む口の起動の IF（internal/invoker.Launcher が実装する）。
// in.Command は `flow list --workspace <ws>`・`flow show --workspace <ws> <名前>`。終了コードが 0 で標準出力が JSON として
// 読めれば succeeded。
type FlowReadClient interface {
	ListFlows(ctx context.Context, in ContractLaunchInput) (FlowListOutput, error)
	ShowFlow(ctx context.Context, in ContractLaunchInput) (FlowShowOutput, error)
}

// FlowProblem は検査の誤り 1 件。行が無ければ Line は nil。
type FlowProblem struct {
	File    string `json:"file"`
	Line    *int   `json:"line"`
	Message string `json:"message"`
}

// FlowDerivedFrom は派生元の記録（flow list の derived_from）。
type FlowDerivedFrom struct {
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Source          string `json:"source"`
	Layout          string `json:"layout"`
	ContentSHA256   string `json:"content_sha256"`
	Lineage         string `json:"lineage"`
	FlywheelVersion string `json:"flywheel_version"`
	CopiedAt        string `json:"copied_at"`
}

// FlowListDiff は派生元との差（flow list の diff）。State は same・changed・unreadable。
type FlowListDiff struct {
	State   string   `json:"state"`
	Removed []string `json:"removed"`
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
}

// フローの定義の出どころ・種類（flow list の source・kind）と、派生元の状態・差の種類。
const (
	flowKindBuiltin = "builtin"
	flowKindReplace = "replace"

	flowDerivedFound      = "found"
	flowDerivedUnreadable = "unreadable"
	flowDerivedNotFound   = "not_found"

	flowDiffSame       = "same"
	flowDiffChanged    = "changed"
	flowDiffUnreadable = "unreadable"
)

// FlowListEntry は flow list の 1 件（JSON の名前は flow list の出力のとおり）。
type FlowListEntry struct {
	Name              string           `json:"name"`
	DisplayName       string           `json:"display_name"`
	Source            string           `json:"source"`
	Kind              string           `json:"kind"`
	Layout            string           `json:"layout"`
	Path              string           `json:"path"`
	Description       string           `json:"description"`
	DerivedFrom       *FlowDerivedFrom `json:"derived_from"`
	Lineage           string           `json:"lineage"`
	Purpose           *string          `json:"purpose"`
	Engine            *string          `json:"engine"`
	Version           *string          `json:"version"`
	OK                bool             `json:"ok"`
	Problems          []FlowProblem    `json:"problems"`
	ProblemCount      *int             `json:"problem_count"`
	UncheckedReason   *string          `json:"unchecked_reason"`
	Readable          bool             `json:"readable"`
	ContentSHA256     string           `json:"content_sha256"`
	SHA256            string           `json:"sha256"`
	SystemDisplayName *string          `json:"system_display_name"`
	DerivedState      *string          `json:"derived_state"`
	DerivedChanged    *bool            `json:"derived_changed"`
	Diff              *FlowListDiff    `json:"diff"`
	// RunsAs は、この名前で始めるときに実際に動く定義の内部の名前（空なら自分の名前）。
	RunsAs string `json:"runs_as"`
	// RenamedFrom は、この行のフローへ読み替わる古い名前（flow list の renamed_from。読み替えの表は internal/flow だけが持つ）。
	RenamedFrom []string `json:"renamed_from"`
}

// FlowListOutput は flow list 1 回の結果。Result は launch_failed | timed_out | malformed | errored | succeeded のどれか。
type FlowListOutput struct {
	Result       RunResult
	Flows        []FlowListEntry
	ErrorSummary string
}

// FlowShowLimit は定義の上限 1 つ。
type FlowShowLimit struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// FlowShowLimitRef は遷移が指す上限。値は定義が宣言していなければ nil。
type FlowShowLimitRef struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
}

// FlowShowTarget は遷移の行き先（上限が尽きたときの行き先 Exhausted も同じ形）。
type FlowShowTarget struct {
	ToKind    string            `json:"to_kind"`
	To        string            `json:"to"`
	Reason    string            `json:"reason"`
	Limit     *FlowShowLimitRef `json:"limit"`
	Retry     int               `json:"retry"`
	Exhausted *FlowShowTarget   `json:"exhausted"`
}

// FlowShowTransition はステップの結果 1 つ分の遷移。
type FlowShowTransition struct {
	Outcome string `json:"outcome"`
	FlowShowTarget
}

// FlowShowPrompt はステップのプロンプト。Text は全文（読めなければ nil）。
type FlowShowPrompt struct {
	Path   string  `json:"path"`
	File   string  `json:"file"`
	Origin string  `json:"origin"`
	Text   *string `json:"text"`
}

// FlowShowAgent はステップの agent:。
type FlowShowAgent struct {
	Name string `json:"name"`
	File string `json:"file"`
}

// FlowShowSubagent はステップが使うサブエージェント 1 つ。
type FlowShowSubagent struct {
	Name     string  `json:"name"`
	Via      string  `json:"via"`
	WithKey  *string `json:"with_key"`
	File     *string `json:"file"`
	CopyFile *string `json:"copy_file"`
}

// FlowShowStep は flow show のステップ 1 つ。
type FlowShowStep struct {
	ID             string               `json:"id"`
	Kind           string               `json:"kind"`
	Description    string               `json:"description"`
	Engine         string               `json:"engine"`
	Prompt         *FlowShowPrompt      `json:"prompt"`
	Agent          *FlowShowAgent       `json:"agent"`
	SelectValue    string               `json:"select_value"`
	Transitions    []FlowShowTransition `json:"transitions"`
	BudgetUSD      *float64             `json:"budget_usd"`
	Timeout        *string              `json:"timeout"`
	TimeoutSeconds *float64             `json:"timeout_seconds"`
	ContractKind   *string              `json:"contract_kind"`
	Observe        *string              `json:"observe"`
	Run            *string              `json:"run"`
	AllowPRMerge   *bool                `json:"allow_pr_merge"`
	Subagents      []FlowShowSubagent   `json:"subagents"`
}

// FlowShowCheck は flow show の検査の結果。
type FlowShowCheck struct {
	OK       bool          `json:"ok"`
	Problems []FlowProblem `json:"problems"`
}

// FlowShowDoc は flow show の出力。
type FlowShowDoc struct {
	// DefinitionVersion は保存（flow save）へ読んだバージョンとして渡す値。フォルダーの形のワークスペースの定義だけが持つ（ほかは nil）。
	DefinitionVersion *string         `json:"definition_version"`
	Name              string          `json:"name"`
	DisplayName       string          `json:"display_name"`
	Check             FlowShowCheck   `json:"check"`
	Limits            []FlowShowLimit `json:"limits"`
	Steps             []FlowShowStep  `json:"steps"`
}

// FlowShowOutput は flow show 1 回の結果。
type FlowShowOutput struct {
	Result       RunResult
	Doc          *FlowShowDoc
	ErrorSummary string
}

// 使われ方の状態（FlowUsage.State）。
const (
	// FlowUsageInUse は、宣言の操作がシステムの名前で指し、その名前で始めるときに実際に使われる定義。
	FlowUsageInUse = "in_use"
	// FlowUsageSelectable は、宣言の操作がシステムに無い名前で指す定義（計画を作る判断点が選べる）。
	FlowUsageSelectable = "selectable"
	// FlowUsageUnusable は、検査を通らず、委譲を始められない定義。
	FlowUsageUnusable = "unusable"
	// FlowUsageNone は、どの操作も指していない定義。
	FlowUsageNone = "none"
	// FlowUsageDeclarationUnreadable は、委譲先の宣言を読めず、使われ方を決められないこと。
	FlowUsageDeclarationUnreadable = "declaration_unreadable"
)

// FlowUsage は使われ方。SystemDisplayName は InUse のとき、使われるシステムのフローの表示名。
type FlowUsage struct {
	State             string
	SystemDisplayName string
}

// FlowDerived は派生元の欄（記録があるときだけ）。
type FlowDerived struct {
	// Name は記録にある派生元の内部の名前。DisplayName は、見つかるならいまの表示名、見つからなければ記録の表示名。
	Name        string
	DisplayName string
	// State は found・unreadable・not_found。Found は見つかる（読めなくても）こと。
	State string
	Found bool
	// Version は派生元がシステムのフローのときの、そのバージョン（見つからない・システムでなければ nil）。
	Version *string
	// HashShort は複製した時点の派生元のハッシュの先頭 8 文字（記録に無ければ空）。
	HashShort string
	// Changed は派生元が複製の後に変わったか（判定できなければ nil）。
	Changed *bool
}

// FlowRow は一覧の 1 行（flow list の 1 件と、そこから決める欄）。
type FlowRow struct {
	Entry FlowListEntry
	// Custom はこのワークスペースの定義（カスタム）か。false はシステム。
	Custom bool
	// Copyable は複製できるか（検査を通り、構文を読める）。
	Copyable bool
	Usage    FlowUsage
	Derived  *FlowDerived
	// DiffSummary は系統樹の差の一言（派生元の記録が無ければ空）。
	DiffSummary string
	// Benchmark は短い成績（デフォルトの組で回したことが無い・タスクを実装するフローでない・AttachFlowBenchmarks を通していないときは nil）。
	Benchmark *FlowBenchmarkSummary
}

// FlowList は一覧。PrimaryEngine はワークスペースの主の AI（claude か codex。一覧の欄の振り分けに使う）。
type FlowList struct {
	PrimaryEngine string
	Flows         []FlowRow
	// FlowConnectors は、宣言の form: flow の委譲先の ID（宣言の順。読めない宣言では空）。画面が出す「操作を足すコマンド」の --connector に使う。
	FlowConnectors []string
}

// FlowStepDetail は詳細のステップ 1 つ。
type FlowStepDetail struct {
	FlowShowStep
	// Locked は外せない線（PR・レビュー待ち・マージ）か。品質ゲートは含めない。
	Locked bool
	// QualityGate は品質ゲートのステップか（印は出さない。見分ける材料）。
	QualityGate bool
	// Condition は条件つきのステップの条件の文（無ければ空）。
	Condition string
}

// FlowDetail は 1 つのフローの詳細。Readable が偽なら Steps は空（構文として読めない定義は、検査の結果だけを返す）。
type FlowDetail struct {
	Row      FlowRow
	Check    FlowShowCheck
	Limits   []FlowShowLimit
	Steps    []FlowStepDetail
	Readable bool
	// DefinitionVersion は flow show の definition_version（保存の本文へ入れる。フォルダーの形のワークスペースの定義だけ）。
	DefinitionVersion *string
	// FlowConnectors は一覧と同じ（form: flow の委譲先の ID）。
	FlowConnectors []string
}

// FlowReadTarget は、フローの定義を読むのに要る値（ワークスペースの絶対パスと、自分の実行ファイルのパス）だけを持つ。
// ストアは持たないので、ストアの借りを返した後に読み取りを起動できる（読み取りのコマンドは最大 120 秒かかる）。
type FlowReadTarget struct {
	workspace      string
	flowExecutable string
}

// FlowReadTarget は読み取りに要る値を取り出す。
func (s *Store) FlowReadTarget() FlowReadTarget {
	return FlowReadTarget{workspace: s.workspace, flowExecutable: s.flowExecutable}
}

func (t FlowReadTarget) command(args ...string) ([]string, error) {
	if t.flowExecutable == "" {
		return nil, fmt.Errorf("%w: the executable path for reading flows is not set", ErrFlowReadFailed)
	}
	return append([]string{t.flowExecutable, "flow", args[0], "--workspace", t.workspace}, args[1:]...), nil
}

func (t FlowReadTarget) input(command []string) ContractLaunchInput {
	return ContractLaunchInput{Workspace: t.workspace, WorkDir: t.workspace, Command: command, TimeoutSec: flowReadTimeoutSec}
}

// ListFlows はワークスペースのフローの一覧を返す（読むだけ。ストアも宣言も変えない）。
func (s *Store) ListFlows(ctx context.Context, client FlowReadClient) (*FlowList, error) {
	return s.FlowReadTarget().ListFlows(ctx, client)
}

// ShowFlow はフロー name の詳細を返す。ワークスペースにも組み込みにも無い名前は ErrNotFound。
func (s *Store) ShowFlow(ctx context.Context, client FlowReadClient, name string) (*FlowDetail, error) {
	return s.FlowReadTarget().ShowFlow(ctx, client, name)
}

// ListFlows は Store.ListFlows と同じ。
func (t FlowReadTarget) ListFlows(ctx context.Context, client FlowReadClient) (*FlowList, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: no reader", ErrFlowReadFailed)
	}
	command, err := t.command("list")
	if err != nil {
		return nil, err
	}
	out, err := client.ListFlows(ctx, t.input(command))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFlowReadFailed, err)
	}
	if out.Result != RunResultSucceeded {
		return nil, fmt.Errorf("%w: flow list %s: %s", ErrFlowReadFailed, out.Result, out.ErrorSummary)
	}
	engine := "claude"
	if agent, err := LoadAgentDeclaration(t.workspace); err == nil {
		engine = agent.Engine()
	}
	conn, connErr := LoadConnectorsDeclaration(t.workspace)
	return buildFlowList(out.Flows, engine, conn, connErr), nil
}

// ShowFlow は Store.ShowFlow と同じ。名前の規則に合わない定義と、構文を読めない定義では flow show を起動せず、
// 一覧の行の検査の結果だけを返す（flow show は規則に合わない名前を受けない）。
// 検査の結果・誤りの件数・複製できるかは、ステップと同じ flow show の結果から決める（一覧と詳細を別々に読むので、
// 間に定義が書き換わっても、1 つの詳細の中で食い違わない）。
func (t FlowReadTarget) ShowFlow(ctx context.Context, client FlowReadClient, name string) (*FlowDetail, error) {
	list, err := t.ListFlows(ctx, client)
	if err != nil {
		return nil, err
	}
	var row *FlowRow
	for i := range list.Flows {
		if list.Flows[i].Entry.Name == name {
			row = &list.Flows[i]
		}
	}
	if row == nil {
		return nil, fmt.Errorf("%w: flow %q", ErrNotFound, name)
	}
	if !row.Entry.Readable || !flowOperationNamePattern.MatchString(name) {
		d := rowOnlyDetail(*row)
		d.FlowConnectors = list.FlowConnectors
		return d, nil
	}
	command, err := t.command("show", name)
	if err != nil {
		return nil, err
	}
	out, err := client.ShowFlow(ctx, t.input(command))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFlowReadFailed, err)
	}
	if out.Result != RunResultSucceeded || out.Doc == nil {
		return nil, fmt.Errorf("%w: flow show %s: %s", ErrFlowReadFailed, out.Result, out.ErrorSummary)
	}
	d := buildFlowDetail(*row, out.Doc)
	d.FlowConnectors = list.FlowConnectors
	return d, nil
}

// rowOnlyDetail は、flow show を起動せずに、一覧の行の検査の結果だけで作る詳細（ステップは空）。
func rowOnlyDetail(row FlowRow) *FlowDetail {
	row.Copyable = false
	d := &FlowDetail{Row: row, Check: FlowShowCheck{OK: row.Entry.OK, Problems: row.Entry.Problems}, Limits: []FlowShowLimit{}, Steps: []FlowStepDetail{}}
	if d.Check.Problems == nil {
		d.Check.Problems = []FlowProblem{}
	}
	return d
}

// buildFlowList は flow list の各件から、一覧の行を作る。conn・connErr は委譲先の宣言（読めなければ connErr）。
func buildFlowList(entries []FlowListEntry, primaryEngine string, conn *ConnectorsDeclaration, connErr error) *FlowList {
	byName := map[string]*FlowListEntry{}
	for i := range entries {
		byName[entries[i].Name] = &entries[i]
	}
	// 操作が指す名前ごとに、その名前で始めるときに実際に動く定義（RunsAs）を決める。システムの名前（kind が builtin か replace）で指す操作は、
	// 動く定義を「使用中」にする（主の AI に合わせて読み替えた組み込みなど、字面の名前の行とは違うことがある）。
	// システムに無い名前（kind が new）で指す操作は、その定義を「計画で選べる」にする。
	inUse, selectable := map[string]bool{}, map[string]bool{}
	if connErr == nil && conn != nil {
		for _, c := range conn.Connectors {
			if c.Form != ConnectorFormFlow {
				continue
			}
			for _, op := range c.Operations {
				if !op.IsPlanCandidate() {
					continue // 計画の候補にしない操作（plan: false）は「使用中」「計画で選べる」を付けない
				}
				e := byName[op.Flow]
				switch {
				case e == nil:
				case e.Kind == flowKindBuiltin || e.Kind == flowKindReplace:
					target := e.RunsAs
					if target == "" {
						target = e.Name
					}
					inUse[target] = true
				default:
					selectable[e.Name] = true
				}
			}
		}
	}
	list := &FlowList{PrimaryEngine: primaryEngine, Flows: make([]FlowRow, 0, len(entries)), FlowConnectors: []string{}}
	if connErr == nil && conn != nil {
		for _, c := range conn.Connectors {
			if c.Form == ConnectorFormFlow {
				list.FlowConnectors = append(list.FlowConnectors, c.ID)
			}
		}
	}
	for _, e := range entries {
		row := FlowRow{Entry: e, Custom: e.Source != flowKindBuiltin, Copyable: e.OK && e.Readable}
		row.Usage = flowUsage(e, inUse, selectable, connErr != nil)
		if from := e.DerivedFrom; from != nil {
			row.Derived = flowDerived(e, from, byName)
		}
		row.DiffSummary = flowDiffSummary(e.Diff)
		list.Flows = append(list.Flows, row)
	}
	return list
}

// flowUsage は行の使われ方を決める。読めない宣言は全行を「宣言を読めない」にする。そうでなければ、検査を通らない定義は「使えない」、
// 動く定義として操作が指す行（inUse）は「使用中」、システムに無い名前で操作が指す行（selectable）は「計画で選べる」、ほかは印なし。
// 「使用中」には、使われるシステムのフローの表示名を添える。
func flowUsage(e FlowListEntry, inUse, selectable map[string]bool, declarationUnreadable bool) FlowUsage {
	switch {
	case declarationUnreadable:
		return FlowUsage{State: FlowUsageDeclarationUnreadable}
	case !e.OK:
		return FlowUsage{State: FlowUsageUnusable}
	case inUse[e.Name]:
		u := FlowUsage{State: FlowUsageInUse}
		if e.SystemDisplayName != nil {
			u.SystemDisplayName = *e.SystemDisplayName
		}
		return u
	case selectable[e.Name]:
		return FlowUsage{State: FlowUsageSelectable}
	}
	return FlowUsage{State: FlowUsageNone}
}

func flowDerived(e FlowListEntry, from *FlowDerivedFrom, byName map[string]*FlowListEntry) *FlowDerived {
	d := &FlowDerived{Name: from.Name, DisplayName: from.DisplayName, State: flowDerivedNotFound, Changed: e.DerivedChanged}
	if e.DerivedState != nil {
		d.State = *e.DerivedState
	}
	d.Found = d.State != flowDerivedNotFound
	if src := byName[from.Name]; src != nil && d.Found {
		d.DisplayName = src.DisplayName
		d.Version = src.Version
	}
	if len(from.ContentSHA256) >= 8 {
		d.HashShort = from.ContentSHA256[:8]
	}
	return d
}

// flowDiffSummary は系統樹の差の一言。差なし・「外した: …」「足した: …」「変えた: …」をあるものだけ「／」でつなぐ・派生元を読めません。
// 派生元の記録が無ければ空。
func flowDiffSummary(d *FlowListDiff) string {
	switch {
	case d == nil:
		return ""
	case d.State == flowDiffUnreadable:
		return "派生元を読めません"
	case d.State == flowDiffSame:
		return "差なし"
	}
	var parts []string
	for _, p := range []struct {
		label string
		ids   []string
	}{{"外した", d.Removed}, {"足した", d.Added}, {"変えた", d.Changed}} {
		if len(p.ids) > 0 {
			parts = append(parts, p.label+": "+strings.Join(p.ids, "、"))
		}
	}
	return strings.Join(parts, "／")
}

// buildFlowDetail は詳細を作る。検査の結果・誤りの件数・複製できるか・構文を読めるかは、ステップと同じ flow show の結果から決める
// （一覧の行は、使われ方と派生元の欄だけを使う）。検査を行えなかったとき（行の unchecked_reason）は、その理由を残す。
func buildFlowDetail(row FlowRow, doc *FlowShowDoc) *FlowDetail {
	d := &FlowDetail{Row: row, Check: doc.Check, Limits: doc.Limits, Readable: len(doc.Steps) > 0, DefinitionVersion: doc.DefinitionVersion}
	if d.Check.Problems == nil {
		d.Check.Problems = []FlowProblem{}
	}
	if d.Limits == nil {
		d.Limits = []FlowShowLimit{}
	}
	e := &d.Row.Entry
	e.OK, e.Readable, e.Problems = doc.Check.OK, d.Readable, d.Check.Problems
	if e.UncheckedReason == nil {
		n := len(d.Check.Problems)
		e.ProblemCount = &n
	}
	d.Row.Copyable = e.OK && e.Readable
	if !e.OK && (d.Row.Usage.State == FlowUsageInUse || d.Row.Usage.State == FlowUsageSelectable || d.Row.Usage.State == FlowUsageNone) {
		d.Row.Usage = FlowUsage{State: FlowUsageUnusable}
	}
	d.Steps = []FlowStepDetail{}
	conditions := flowConditions(doc.Steps)
	for _, s := range doc.Steps {
		d.Steps = append(d.Steps, FlowStepDetail{
			FlowShowStep: s, Locked: flowStepLocked(s), QualityGate: flowStepQualityGate(s), Condition: conditions[s.ID],
		})
	}
	return d
}

// flowStepLocked は外せない線（PR・レビュー待ち・マージ）のステップか: pull-request のステップ・contract_kind が review の gate・
// observe が pr-state の gate。品質ゲートは含めない。allow_pr_merge の llm は対象外。
func flowStepLocked(s FlowShowStep) bool {
	switch s.Kind {
	case "pull-request":
		return true
	case "gate":
		return (s.ContractKind != nil && *s.ContractKind == "review") || (s.Observe != nil && *s.Observe == "pr-state")
	}
	return false
}

// flowStepQualityGate は品質ゲートのステップ（command で run が quality-gate）か。
func flowStepQualityGate(s FlowShowStep) bool {
	return s.Kind == "command" && s.Run != nil && *s.Run == "quality-gate"
}

// flowConditions は、始まりのステップでなく、入る遷移（そのステップ自身からのものを除く）がすべて分岐（select）のステップからである
// ステップの、条件の文を返す（「<分岐のステップ名>（<value の参照>）が <結果の名前> のとき」を「または」でつなぐ）。
func flowConditions(steps []FlowShowStep) map[string]string {
	type incoming struct {
		sentences []string
		nonSelect bool
	}
	in := map[string]*incoming{}
	var visit func(from FlowShowStep, outcome string, t FlowShowTarget)
	visit = func(from FlowShowStep, outcome string, t FlowShowTarget) {
		if (t.ToKind == "step" || t.ToKind == "goto" || t.ToKind == "gate") && t.To != "" && t.To != from.ID {
			x := in[t.To]
			if x == nil {
				x = &incoming{}
				in[t.To] = x
			}
			if from.Kind != "select" {
				x.nonSelect = true
			} else {
				s := fmt.Sprintf("%s（%s）が %s のとき", from.ID, from.SelectValue, outcome)
				seen := false
				for _, have := range x.sentences {
					seen = seen || have == s
				}
				if !seen {
					x.sentences = append(x.sentences, s)
				}
			}
		}
		if t.Exhausted != nil {
			visit(from, outcome, *t.Exhausted)
		}
	}
	for _, s := range steps {
		for _, tr := range s.Transitions {
			visit(s, tr.Outcome, tr.FlowShowTarget)
		}
	}
	out := map[string]string{}
	for i, s := range steps {
		if x := in[s.ID]; i > 0 && x != nil && !x.nonSelect && len(x.sentences) > 0 {
			out[s.ID] = strings.Join(x.sentences, "または")
		}
	}
	return out
}
