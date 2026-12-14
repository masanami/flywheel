package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは、フローの画面の API（GET /api/v1/workspaces/{name}/flows と .../flows/{flow}）の成功時の形を置く。
// 材料は core.FlowList・core.FlowDetail（core が flow list・flow show の出力と委譲先の宣言から決めたもの）。
// フローの名前と本数は持たない。フィールドはキーの辞書順。

// FlowListResponse は一覧の最上位。PrimaryEngine はワークスペースの主の AI（claude か codex）で、一覧の欄の振り分けに使う。
//
// FlowConnectors は宣言の form: flow の委譲先の ID（宣言の順。読めない宣言では空）。
type FlowListResponse struct {
	FlowConnectors []string       `json:"flow_connectors"`
	Flows          []FlowListItem `json:"flows"`
	PrimaryEngine  string         `json:"primary_engine"`
}

// FlowListItem は一覧の 1 行（詳細の頭にも同じ形で入る）。Custom は、このワークスペースの定義（カスタム）か、システムか。
// Purpose と Engine は、欄の振り分け（デフォルトか、そのほかか）に使う。DiffSummary は系統樹の差の一言（派生元の記録が無ければ null）。
type FlowListItem struct {
	Benchmark   *FlowBenchmark `json:"benchmark"`
	Check       FlowCheck      `json:"check"`
	Copyable    bool           `json:"copyable"`
	Custom      bool           `json:"custom"`
	Derived     *FlowDerived   `json:"derived"`
	Description string         `json:"description"`
	DiffSummary *string        `json:"diff_summary"`
	DisplayName string         `json:"display_name"`
	Engine      *string        `json:"engine"`
	Name        string         `json:"name"`
	Purpose     *string        `json:"purpose"`
	Usage       FlowUsage      `json:"usage"`
	Version     *string        `json:"version"`
}

// FlowBenchmark は短い成績（系統樹のノードと一覧の列）。デフォルトの組でいちばん新しく作ったベンチマークの実行の、そのフローの行から core が決める。
// 無ければ（デフォルトの組で回したことが無い・タスクを実装するフローでない）FlowListItem.Benchmark が null。
// CostPerTrialUSD・DurationSecondsPerTrial は 1 試行あたり（値の記録の無い試行があるときは null）。InProgress は元の実行が終わっていないこと、
// BeforeDefinitionChange は元の行の定義のハッシュがいまの定義のハッシュと違うこと。
type FlowBenchmark struct {
	BeforeDefinitionChange  bool     `json:"before_definition_change"`
	CostPerTrialUSD         *float64 `json:"cost_per_trial_usd"`
	DurationSecondsPerTrial *float64 `json:"duration_seconds_per_trial"`
	InProgress              bool     `json:"in_progress"`
	Passed                  int      `json:"passed"`
	RunID                   string   `json:"run_id"`
	Trials                  int      `json:"trials"`
}

// FlowCheck は定義の検査の結果。Status は pass・errors・unchecked。ErrorCount は errors のときの件数（flow check と同じ数え方）、
// UncheckedReason は unchecked のときの理由。Problems は誤り（ファイルと、行が無ければ null）。
type FlowCheck struct {
	ErrorCount      *int          `json:"error_count"`
	Problems        []FlowProblem `json:"problems"`
	Status          string        `json:"status"`
	UncheckedReason *string       `json:"unchecked_reason"`
}

// FlowProblem は検査の誤り 1 件。
type FlowProblem struct {
	File    string `json:"file"`
	Line    *int   `json:"line"`
	Message string `json:"message"`
}

// FlowDerived は派生元（記録があるときだけ）。Found は派生元がいまあること（読めなくても真）、Readable は構文を読めること。
// HashShort は複製した時点の派生元のハッシュの先頭 8 文字（記録に無ければ null）、ChangedSinceCopy は派生元が複製の後に変わったか
// （判定できなければ null）。Version は派生元がシステムのフローのときのバージョン。
type FlowDerived struct {
	ChangedSinceCopy *bool   `json:"changed_since_copy"`
	DisplayName      string  `json:"display_name"`
	Found            bool    `json:"found"`
	HashShort        *string `json:"hash_short"`
	Name             string  `json:"name"`
	Readable         bool    `json:"readable"`
	Version          *string `json:"version"`
}

// FlowUsage は使われ方。State は in_use・selectable・unusable・none・declaration_unreadable。
// SystemDisplayName は in_use のとき、使われるシステムのフローの表示名。
type FlowUsage struct {
	State             string  `json:"state"`
	SystemDisplayName *string `json:"system_display_name"`
}

// FlowDetailResponse は詳細。Readable が偽（構文として読めない定義）なら Steps は空で、Check だけが中身。
type FlowDetailResponse struct {
	Check             FlowCheck        `json:"check"`
	DefinitionVersion *string          `json:"definition_version"`
	Flow              FlowListItem     `json:"flow"`
	FlowConnectors    []string         `json:"flow_connectors"`
	Limits            []FlowLimit      `json:"limits"`
	Readable          bool             `json:"readable"`
	Steps             []FlowDetailStep `json:"steps"`
}

// FlowLimit は定義の上限 1 つ。
type FlowLimit struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// FlowDetailStep は詳細のステップ 1 つ。Locked は外せない線（PR・レビュー待ち・マージ。品質ゲートは含めない）、QualityGate は品質ゲート、
// Condition は条件つきのステップの条件の文（無ければ null）。
type FlowDetailStep struct {
	Agent          *FlowAgent       `json:"agent"`
	AllowPRMerge   *bool            `json:"allow_pr_merge"`
	BudgetUSD      *float64         `json:"budget_usd"`
	Condition      *string          `json:"condition"`
	ContractKind   *string          `json:"contract_kind"`
	Description    string           `json:"description"`
	Engine         string           `json:"engine"`
	ID             string           `json:"id"`
	Kind           string           `json:"kind"`
	Locked         bool             `json:"locked"`
	Observe        *string          `json:"observe"`
	Prompt         *FlowPrompt      `json:"prompt"`
	QualityGate    bool             `json:"quality_gate"`
	Run            *string          `json:"run"`
	SelectValue    string           `json:"select_value"`
	Subagents      []FlowSubagent   `json:"subagents"`
	Timeout        *string          `json:"timeout"`
	TimeoutSeconds *float64         `json:"timeout_seconds"`
	Transitions    []FlowTransition `json:"transitions"`
}

// FlowPrompt はステップのプロンプト（Text は全文。読めなければ null）。Origin は出どころ。
type FlowPrompt struct {
	File   string  `json:"file"`
	Origin string  `json:"origin"`
	Path   string  `json:"path"`
	Text   *string `json:"text"`
}

// FlowAgent はステップの agent:。
type FlowAgent struct {
	File string `json:"file"`
	Name string `json:"name"`
}

// FlowSubagent はステップが使うサブエージェント 1 つ。Via は agent（agent: に書いた）か with（入力に書いた）。
type FlowSubagent struct {
	CopyFile *string `json:"copy_file"`
	File     *string `json:"file"`
	Name     string  `json:"name"`
	Via      string  `json:"via"`
	WithKey  *string `json:"with_key"`
}

// FlowTransition はステップの結果 1 つ分の遷移。ToKind は step・goto・gate・fail・done・retry。
type FlowTransition struct {
	Exhausted *FlowTarget   `json:"exhausted"`
	Limit     *FlowLimitRef `json:"limit"`
	Outcome   string        `json:"outcome"`
	Reason    string        `json:"reason"`
	Retry     int           `json:"retry"`
	To        string        `json:"to"`
	ToKind    string        `json:"to_kind"`
}

// FlowTarget は上限が尽きたときの行き先。
type FlowTarget struct {
	Exhausted *FlowTarget   `json:"exhausted"`
	Limit     *FlowLimitRef `json:"limit"`
	Reason    string        `json:"reason"`
	Retry     int           `json:"retry"`
	To        string        `json:"to"`
	ToKind    string        `json:"to_kind"`
}

// FlowLimitRef は遷移が指す上限（値は、定義が宣言していなければ null）。
type FlowLimitRef struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
}

// FromFlowList は core の一覧を API の形にする。
func FromFlowList(l *core.FlowList) FlowListResponse {
	out := FlowListResponse{FlowConnectors: connectorIDs(l.FlowConnectors), Flows: []FlowListItem{}, PrimaryEngine: l.PrimaryEngine}
	for _, r := range l.Flows {
		out.Flows = append(out.Flows, flowListItem(r))
	}
	return out
}

// FromFlowDetail は core の詳細を API の形にする。
func FromFlowDetail(d *core.FlowDetail) FlowDetailResponse {
	item := flowListItem(d.Row)
	out := FlowDetailResponse{Check: item.Check, Flow: item, FlowConnectors: connectorIDs(d.FlowConnectors), Limits: []FlowLimit{}, Readable: d.Readable, Steps: []FlowDetailStep{}, DefinitionVersion: d.DefinitionVersion}
	for _, l := range d.Limits {
		out.Limits = append(out.Limits, FlowLimit{Name: l.Name, Value: l.Value})
	}
	for _, s := range d.Steps {
		out.Steps = append(out.Steps, flowDetailStep(s))
	}
	return out
}

func flowListItem(r core.FlowRow) FlowListItem {
	e := r.Entry
	item := FlowListItem{
		Check: flowCheck(e), Copyable: r.Copyable, Custom: r.Custom, Description: e.Description, DisplayName: e.DisplayName,
		Engine: e.Engine, Name: e.Name, Purpose: e.Purpose, Usage: FlowUsage{State: r.Usage.State}, Version: e.Version,
	}
	if b := r.Benchmark; b != nil {
		item.Benchmark = &FlowBenchmark{
			BeforeDefinitionChange: b.BeforeDefinitionChange, CostPerTrialUSD: b.CostPerTrial, DurationSecondsPerTrial: b.DurationSecondsPerTrial,
			InProgress: b.InProgress, Passed: b.Passed, RunID: b.RunID, Trials: b.Trials,
		}
	}
	if r.Usage.SystemDisplayName != "" {
		s := r.Usage.SystemDisplayName
		item.Usage.SystemDisplayName = &s
	}
	if r.DiffSummary != "" {
		s := r.DiffSummary
		item.DiffSummary = &s
	}
	if d := r.Derived; d != nil {
		fd := &FlowDerived{ChangedSinceCopy: d.Changed, DisplayName: d.DisplayName, Found: d.Found, Name: d.Name, Readable: d.State == "found", Version: d.Version}
		if d.HashShort != "" {
			h := d.HashShort
			fd.HashShort = &h
		}
		item.Derived = fd
	}
	return item
}

func flowCheck(e core.FlowListEntry) FlowCheck {
	c := FlowCheck{Problems: flowProblems(e.Problems), Status: "pass"}
	switch {
	case e.UncheckedReason != nil:
		c.Status, c.UncheckedReason = "unchecked", e.UncheckedReason
	case !e.OK:
		c.Status = "errors"
		if e.ProblemCount != nil {
			n := *e.ProblemCount
			c.ErrorCount = &n
		}
	}
	return c
}

func flowProblems(ps []core.FlowProblem) []FlowProblem {
	out := []FlowProblem{}
	for _, p := range ps {
		out = append(out, FlowProblem{File: p.File, Line: p.Line, Message: p.Message})
	}
	return out
}

func flowDetailStep(s core.FlowStepDetail) FlowDetailStep {
	out := FlowDetailStep{
		AllowPRMerge: s.AllowPRMerge, BudgetUSD: s.BudgetUSD, ContractKind: s.ContractKind, Description: s.Description, Engine: s.Engine,
		ID: s.ID, Kind: s.Kind, Locked: s.Locked, Observe: s.Observe, QualityGate: s.QualityGate, Run: s.Run, SelectValue: s.SelectValue,
		Subagents: []FlowSubagent{}, Timeout: s.Timeout, TimeoutSeconds: s.TimeoutSeconds, Transitions: []FlowTransition{},
	}
	if s.Condition != "" {
		c := s.Condition
		out.Condition = &c
	}
	if s.Prompt != nil {
		out.Prompt = &FlowPrompt{File: s.Prompt.File, Origin: s.Prompt.Origin, Path: s.Prompt.Path, Text: s.Prompt.Text}
	}
	if s.Agent != nil {
		out.Agent = &FlowAgent{File: s.Agent.File, Name: s.Agent.Name}
	}
	for _, sub := range s.Subagents {
		out.Subagents = append(out.Subagents, FlowSubagent{CopyFile: sub.CopyFile, File: sub.File, Name: sub.Name, Via: sub.Via, WithKey: sub.WithKey})
	}
	for _, t := range s.Transitions {
		out.Transitions = append(out.Transitions, FlowTransition{
			Exhausted: flowTarget(t.Exhausted), Limit: flowLimitRef(t.Limit), Outcome: t.Outcome, Reason: t.Reason, Retry: t.Retry, To: t.To, ToKind: t.ToKind,
		})
	}
	return out
}

func flowTarget(t *core.FlowShowTarget) *FlowTarget {
	if t == nil {
		return nil
	}
	return &FlowTarget{Exhausted: flowTarget(t.Exhausted), Limit: flowLimitRef(t.Limit), Reason: t.Reason, Retry: t.Retry, To: t.To, ToKind: t.ToKind}
}

func flowLimitRef(l *core.FlowShowLimitRef) *FlowLimitRef {
	if l == nil {
		return nil
	}
	return &FlowLimitRef{Name: l.Name, Value: l.Value}
}

func connectorIDs(ids []string) []string {
	return append([]string{}, ids...)
}
