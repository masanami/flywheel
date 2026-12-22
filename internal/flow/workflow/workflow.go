// Package workflow は harness のワークフロー定義（式を持たない YAML・docs/harness-runtime-design.md §3.1〜§3.3）の
// 読み込みと静的検証（§6.3）を持つ。
//
// 文法は「書けるものだけを列挙する」形で実装している。未知のキー・参照の文法（§3.3）に無い形・
// 文字列の組み立て（リテラル中の `$`）は、どれも許可リストに無いという理由で拒否される。
// `when:`・`if:` のような条件キーを個別に禁止しているのではなく、許可していないから通らない。
// 個別の名前は、拒否の理由を読み手に伝えるためにだけ持つ（exprKeys）。
package workflow

import (
	"time"
)

// SchemaV1 は本実装が読み込めるワークフローのスキーマ版（§3.1）。
const SchemaV1 = "harness.workflow/v1"

// ReservedOutcomes は runtime が付与する予約値（§3.1）。ステップの出力の enum 値と衝突してはならない。
// `on` に書かれていなければ、既定で run を failed にする（fail-closed）。
var ReservedOutcomes = []string{"step_error", "step_timeout", "invalid_output", "budget_exhausted"}

// IsReserved は outcome が予約値かを返す。
func IsReserved(outcome string) bool {
	for _, r := range ReservedOutcomes {
		if r == outcome {
			return true
		}
	}
	return false
}

// BudgetLimit は unit の累計予算（USD）を置く limits の名前（§4.3）。llm ステップを持つワークフローは必ず定義する。
const BudgetLimit = "budget_usd"

// InterruptedGate は runtime が落ちて running のまま残ったステップ実行を送る組み込みのゲート（§4.5）。
// ステップ id としては使えない。
const InterruptedGate = "interrupted"

// BudgetGate は予算の上限に当たったステップ（ステップの上限・実行全体の上限）を待たせる組み込みのゲート。
const BudgetGate = "budget"

// ゲートの型（§3.2）と決める主体（§5.3）。
const (
	GateInput   = "input"
	GateObserve = "observe"

	DeciderHuman  = "human"
	DeciderParent = "parent"
	DeciderAny    = "any"
)

// ContractKindReview はゲートの contract_kind に書ける唯一の値（§5.6.1・#372）: 成果物（PR 等）を出して、それを見て
// もらう待ち（レビュー待ち）。解決の仕方は answer と同じ（resume --input）なので、answer になるゲート（input 型で
// decider が human でない）にだけ書ける。
const ContractKindReview = "review"

// RefreshPRHead はゲートの refresh に書ける唯一の値（§5.6.2）: 待っている間の PR の先頭を status で取り直す。
const RefreshPRHead = "pr-head"

// RequiresTTY は、ゲートの解決に端末（TTY）が要るかを返す。要るのは input 型かつ decider: human のゲートだけ
// （Q9・N1。observe 型は resume が判断を運ばず、runtime が外部の実状態を確かめるだけなので要求しない）。
func RequiresTTY(gateType, decider string) bool {
	return gateType == GateInput && decider == DeciderHuman
}

// observationInputs は観測が必要とするゲートの with の名前（読み込み時に渡されていることを検査する）。
var observationInputs = map[string][]string{}

// RegisterObservationInputs は観測が必要とする with の名前を登録する。
func RegisterObservationInputs(name string, required ...string) {
	observationInputs[name] = append([]string(nil), required...)
}

// observations は Go に登録された observe 型ゲートの観測（名前 → 返しうる outcome）。
// 観測の実体は engine が持ち、登録は engine.RegisterObserver を通す（読み込み時に outcome の網羅を検査するため）。
var observations = map[string][]string{}

// RegisterObservation は観測の名前と outcome を登録する。
func RegisterObservation(name string, outcomes []string) {
	observations[name] = append([]string(nil), outcomes...)
}

// Observation は登録された観測の outcome を返す。
func Observation(name string) ([]string, bool) {
	o, ok := observations[name]
	return o, ok
}

// Workflow は読み込んだワークフロー定義。Steps の先頭が開始ステップ。
type Workflow struct {
	Schema      string
	ID          string
	Description string
	Inputs      []*Input
	Limits      []*Limit
	// Facts は最上位の facts（名前 → 参照の並び）。接続契約の facts に出す値の宣言（docs/harness-runtime-design.md §5.6.2）。
	Facts []*FactDecl
	// ReleaseOn は最上位の release_on（cancelled・failed）。その終わり方をするとき、終わりを書く前に、この run が作った作業ツリーを
	// 片付ける（docs/harness-runtime-design.md §5.6.2）。succeeded は書けない（入れた後の片付けは cleanup の段が行う）。
	ReleaseOn []string
	// Models は最上位の models（変数の名前 → 既定のモデルの名前）。llm ステップの model が $models.<名前> で指す。
	Models []*ModelVar
	// Efforts は最上位の efforts（変数の名前 → effort）。llm ステップの effort が $efforts.<名前> で指す。
	Efforts []*EffortVar
	Steps   []*Step
	// Routes は overridable.routes（docs/harness-runtime-overrides.md §5.2）。上書きで付け替えてよい遷移と候補。
	Routes []*RouteDecl
	// Skips は overridable.skips（§5.2・§6.2 の規則 6）。付け替えで省いてよいと定義が明示した、fail へ落ちうるステップ。
	Skips     []string
	SkipsLine int

	// Path は読み込んだ YAML のパス、Dir は output 等の相対パスの起点、Hash は YAML のバイト列の sha256。
	Path string
	Dir  string
	Hash string

	// 上書き（docs/harness-runtime-overrides.md）を重ねた定義だけが持つ。Hash は元の定義のまま変えず（§7.1）、
	// Overrides は重ねた順（層の順）、Changes は効いた値、EffectiveHash は上書き後の定義を正規化した表現の sha256。
	// SkippedSteps は付け替えでだけ開始ステップから到達できなくなったステップ（宣言順。§6.2 の規則 5）。
	Overrides     []*Override
	Changes       []Change
	EffectiveHash string
	SkippedSteps  []string
}

// Step は id でステップを引く。無ければ nil。
func (w *Workflow) Step(id string) *Step {
	for _, s := range w.Steps {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// Input は id で入力を引く。無ければ nil。
func (w *Workflow) Input(name string) *Input {
	for _, in := range w.Inputs {
		if in.Name == name {
			return in
		}
	}
	return nil
}

// Model は名前でモデルの変数を引く。無ければ nil。
func (w *Workflow) Model(name string) *ModelVar {
	for _, m := range w.Models {
		if m.Name == name {
			return m
		}
	}
	return nil
}

// ModelVar は models の 1 行: 変数の名前と既定の値（空でない文字列）。
type ModelVar struct {
	Name  string
	Value string
	Line  int
}

// ResolveModels は定義の models を、変数の名前 → モデルの名前の写像にする。定義が models を持たなければ nil を返す。
// モデルは定義の値だけで決まる（flow start の引数・宣言では差し替えない）。
func ResolveModels(wf *Workflow) map[string]string {
	if len(wf.Models) == 0 {
		return nil
	}
	out := make(map[string]string, len(wf.Models))
	for _, m := range wf.Models {
		out[m.Name] = m.Value
	}
	return out
}

// Effort は名前で effort の変数を引く。無ければ nil。
func (w *Workflow) Effort(name string) *EffortVar {
	for _, e := range w.Efforts {
		if e.Name == name {
			return e
		}
	}
	return nil
}

// EffortVar は efforts の 1 行: 変数の名前と値（EffortValues のどれか）。
type EffortVar struct {
	Name  string
	Value string
	Line  int
}

// EffortValues は efforts の値に書ける 5 つの effort（claude の --effort が受ける値）。
var EffortValues = []string{"low", "medium", "high", "xhigh", "max"}

// ResolveEfforts は定義の efforts を、変数の名前 → effort の写像にする。定義が efforts を持たなければ nil を返す。
func ResolveEfforts(wf *Workflow) map[string]string {
	if len(wf.Efforts) == 0 {
		return nil
	}
	out := make(map[string]string, len(wf.Efforts))
	for _, e := range wf.Efforts {
		out[e.Name] = e.Value
	}
	return out
}

// ModelRefPrefix は llm ステップの model に書ける参照の接頭辞（$models.<名前>）。
const ModelRefPrefix = "$models."

// EffortRefPrefix は llm ステップの effort に書ける参照の接頭辞（$efforts.<名前>）。
const EffortRefPrefix = "$efforts."

// FactDecl は facts の 1 行。Refs は $steps.<段>.<欄> だけ（読み込みで、段が在り、欄が出力スキーマの文字列か配列であることを検査する）。
type FactDecl struct {
	Name string
	Refs []*Ref
	Line int
}

// Limit は名前で上限値を引く。無ければ nil。
func (w *Workflow) Limit(name string) *Limit {
	for _, l := range w.Limits {
		if l.Name == name {
			return l
		}
	}
	return nil
}

// Type は入力・参照の値の型。Items は array のときだけ持つ。
type Type struct {
	Name  string // integer | string | array | object（出力スキーマ由来では number | boolean もありうる）
	Items *Type
}

func (t *Type) String() string {
	if t == nil {
		return "unknown"
	}
	if t.Name == "array" && t.Items != nil {
		return "array<" + t.Items.String() + ">"
	}
	return t.Name
}

// Equal は 2 つの型が同じかを返す。
func (t *Type) Equal(o *Type) bool {
	if t == nil || o == nil {
		return t == o
	}
	if t.Name != o.Name {
		return false
	}
	if t.Items == nil || o.Items == nil {
		return t.Items == o.Items
	}
	return t.Items.Equal(o.Items)
}

// Input は run の入力の宣言。
type Input struct {
	Name     string
	Type     *Type
	Required bool
	Line     int
}

// Limit は名前付きの整数・金額リテラル。
type Limit struct {
	Name    string
	Value   float64
	Integer bool
	Line    int
}

// Step は 1 ステップの定義。種類ごとのフィールドは使う種類だけが埋める。
type Step struct {
	ID          string
	Kind        string
	Description string
	Line        int
	With        []*Binding
	On          []*OnEntry

	// command 種類（§3.2）
	Run          string
	Output       string // ワークフローのディレクトリからの相対パス
	OutcomeField string // 既定 "outcome"
	Exit         []*ExitEntry
	Timeout      time.Duration
	// Slot は slot: <名前>（#1968）。command と llm のステップに書ける。同じ名前の枠のステップは、宛先のリポジトリの宣言
	// （.claude-harness/slots.json）が決めた本数までしか、機械の全体で同時に動かない。宣言に本数が無ければ制限しない。
	// 書かなければ空（command のステップは、宣言の commands が run の名前で枠を割り当てることがある）。
	Slot string

	// llm 種類（§3.2・§4.3・§4.4）
	Engine string // 空は Claude。
	Prompt string // ワークフローのディレクトリからの相対パス
	// Mentions は指示文の本文から AgentMentions で拾った @名前 の名前（最初に現れた順。重複なし）。読み込みの検査で入れる。
	// Codex を主体にするステップ・llm でないステップは空（拾わない）。
	Mentions []string
	Agent    string // claude-harness:<エージェント名>（--agent へ渡す）
	// AddDirs は claude の --add-dir へ渡すフォルダ（作業ディレクトリの外のファイルを読ませる。§5.6.2）。
	// 値は参照かリテラルの文字列。解決した値が空の文字列なら渡さない。
	AddDirs []*Binding
	// Tools は llm ステップが使える組み込みの道具の名前。nil なら絞らない（起動の引数に --tools を足さない）。
	Tools []string
	// Skills は llm ステップが使う、フローのフォルダーの skills/<名前>/ のスキルの名前（定義に書いた順。重複なし）。nil なら使わない。
	// 書けるのはフォルダーの形のワークスペースの定義の claude を主体にするステップだけ（検査は internal/flow が行う）。
	Skills []string
	// Model は model: $models.<名前> の <名前>（モデルの変数。書かなければ空で、claude に --model を渡さない）。
	Model string
	// Effort は effort: $efforts.<名前> の <名前>（effort の変数。書かなければ空で、claude に --effort を渡さない）。
	Effort string
	// PinEffort は pin_effort: true（#1279）。Claude のステップで effort を指すときだけ書ける。
	// true なら claude の子の環境の CLAUDE_CODE_EFFORT_LEVEL に effort の値を入れ、スキルやサブエージェントの後もその値で走らせる。
	// 書かなければ入れない（レビュアーなどを起動するステップは、エージェントやスキルの定義の effort に任せる）。
	PinEffort bool
	// ReadOnly は read_only: true。llm のステップにだけ書ける。true ならエンジンが起動の前と出力を受けた後の作業ツリーの状態
	// （git status --porcelain に相当する一覧）を比べ、違えばエージェントの出力に関わらずステップを失敗にする。
	ReadOnly bool
	// AllowPRMerge は allow_pr_merge: true（#1282）。llm のステップにだけ書ける。true なら claude に gh pr merge の拒否を渡さない
	// （既定ブランチへの git push の拒否は渡す）。AllowPRMergeSet はキーを書いたか（移行の間の扱いを決めるのに使う）、
	// AllowPRMergeLine はキーの行。文法はキーを受けるが、ワークスペースの定義に書くと internal/flow の検査が誤りにする
	// （このキーで動くのは、書いた定義の写しで始めた実行だけ）。
	AllowPRMerge     bool
	AllowPRMergeSet  bool
	AllowPRMergeLine int
	Session          string  // new | continue
	SessionFrom      string  // continue:<step> の <step>
	BudgetUSD        float64 // --max-budget-usd の上限（残予算と小さいほうを付与する）

	// gate 種類（§3.2・§5.2・§5.3）
	GateType        string // input | observe
	Decider         string // human | parent | any
	RequestedAction string
	QuestionTitle   string
	// OwnerText は関門の owner_text（任意。止まった所の文と、渡す値ごとの表示名・選ぶと何が起きるか）。書かなければ nil。
	// 書けるのは type: input の関門だけで、中身の検査は validate が行う。OwnerTextLine は owner_text のキーの行。
	OwnerText     *OwnerText
	OwnerTextLine int
	GateInputs    []string // input 型: resume で受け付ける値（そのまま outcome になる）
	Observe       string   // observe 型: 登録された観測の名前
	// ContractKind は接続契約で見せる requested_action.kind（§5.6.1・#372）。書けるのは ContractKindReview だけで、
	// 書かなければ空（ゲートの型 × decider の対応表のまま）。runtime はゲート名でなく、この宣言で kind を決める。
	ContractKind string
	// Refresh はゲートで待っている間に取り直すもの（§5.6.2）。書けるのは RefreshPRHead だけで、input 型のゲートにだけ書ける。
	// 書かなければ空。status は、この印のあるゲートで待っている unit の PR の先頭を gh で読み直す。
	Refresh string
	// RunRecordBasis はゲートの run_record_basis: true。この待ちでは、スーパーバイザーが「待ちを出した実行の記録」を根拠に示してよい、という印
	// （既定は偽）。契約の requested_action に run_record_basis: true として出る。書けるのは、答える者が人に限らない input 型のゲート
	// （decider が parent・any）だけ。人あて（human）のゲートと observe 型のゲートに書いた定義は、定義の検査が断る。
	RunRecordBasis bool
	// DelegateInputs はゲートの delegate_inputs。任せるモードの SV が先に答えてよい入力の並び（既定は空）。契約の requested_action に
	// delegate_inputs として出る。書けるのは decider: human・type: input のゲートで、要素はそのゲートの inputs に在り、遷移が fail でない入力だけ。
	DelegateInputs []string

	// select 種類（§3.2・Q12）: 参照 1 つ。その enum 値がそのまま outcome になる（読み込み時に SelectOutcomes へ解決する）
	Value          *Ref
	SelectOutcomes []string

	// workspace 種類（§3.2・§5.4）: acquire | release
	Action string

	// 読み込み時に解決するもの
	OutputSchema *OutputSchema
}

// Outcomes はステップが返しうる outcome（予約値を除く）を宣言順に返す。
func (s *Step) Outcomes() []string {
	if s.Kind == "select" {
		return s.SelectOutcomes
	}
	if s.Kind == "gate" {
		if s.GateType == GateObserve {
			o, _ := Observation(s.Observe)
			return o
		}
		return s.GateInputs
	}
	if len(s.Exit) > 0 {
		var out []string
		seen := map[string]bool{}
		for _, e := range s.Exit {
			if !seen[e.Outcome] {
				seen[e.Outcome] = true
				out = append(out, e.Outcome)
			}
		}
		return out
	}
	if s.OutputSchema != nil {
		return s.OutputSchema.OutcomeEnum
	}
	return nil
}

// OnFor は outcome に対応する遷移を返す。無ければ nil。
func (s *Step) OnFor(outcome string) *Transition {
	for _, e := range s.On {
		if e.Outcome == outcome {
			return e.T
		}
	}
	return nil
}

// ExitEntry は `exit:` の終了コード表の 1 行。
type ExitEntry struct {
	Code    int
	Outcome string
	Line    int
}

// Binding は `with` の 1 項目（名前 → 参照 1 つ、またはリテラル）。
type Binding struct {
	Name  string
	Value Value
	Line  int
}

// Value は参照 1 つ、またはリテラル（string / int64）のどちらか。
type Value struct {
	Ref     *Ref
	Literal any
}

// RefKind は参照の 4 形（§3.3）。
type RefKind string

// 参照の 4 形の値。
const (
	RefInputs RefKind = "inputs"
	RefSteps  RefKind = "steps"
	RefEdge   RefKind = "edge"
	RefGate   RefKind = "gate"
)

// Ref は参照 1 つ。Name は inputs / edge の名前、Step と Path は steps の参照先。
type Ref struct {
	Kind RefKind
	Name string
	Step string
	Path []string
	Raw  string
}

// OnEntry は `on` の 1 行（outcome の値 → 遷移先）。
type OnEntry struct {
	Outcome string
	T       *Transition
	Line    int
}

// TransitionKind は遷移先の形（§3.1）。
type TransitionKind string

// 遷移先の形の値。
const (
	TStep  TransitionKind = "step"
	TGoto  TransitionKind = "goto"
	TGate  TransitionKind = "gate"
	TFail  TransitionKind = "fail"
	TDone  TransitionKind = "done"
	TRetry TransitionKind = "retry"
)

// Transition は遷移先。Target は step / goto / gate の行き先、Reason は fail / done の理由。
// NoteOptional は goto の `note: optional`（#377）: with が $gate.note を渡す遷移で、resume に --note が無ければ
// 拒否せず空文字を渡す。書かない遷移は --note を必須にする（§3.3）。
type Transition struct {
	Kind         TransitionKind
	Target       string
	Reason       string
	With         []*Binding
	Limit        string
	Retry        int
	Exhausted    *Transition
	NoteOptional bool
	// Detail は gate の遷移の detail（参照 1 つ）。開くゲートに添える、戻った理由などの文（gate_opened.detail）。
	Detail *Ref
	// Interrupted は goto の interrupted: { fail: <理由> }。input 型のゲートから出る goto だけが書ける。この遷移で始まる
	// ラウンドの間に runner が居なくなったら、interrupted ゲートを開かず、この理由で run を失敗で終える。
	Interrupted string
	Line        int
}

// $gate の参照の名前（resume で添えられた値）。
const (
	GateNote        = "note"
	GateApprovedRef = "approved_ref"
	// GateChannel は、ゲートを解決した経路（tty / non-tty / owner-hold / supervisor。記録の GateResolved.Channel）。添え書きの出どころを次のステップへ渡す。
	GateChannel = "channel"
)

// NoteOptionalValue は遷移の note に書ける唯一の値。
const NoteOptionalValue = "optional"

// Provider is the AI engine this step uses. Older definitions are Claude.
func (s *Step) Provider() string {
	if s.Engine == "codex" {
		return "codex"
	}
	return "claude"
}

// owner_text の長さの上限（Unicode のコードポイントの数）。
const (
	OwnerTextSituationMax = 120
	OwnerTextLabelMax     = 30
	OwnerTextEffectMax    = 80
)

// OwnerText は関門の owner_text。Options は書いた順。
type OwnerText struct {
	Situation string
	Options   []*OwnerOption
}

// OwnerOption は owner_text.options の 1 件（Value は関門の inputs の値）。
type OwnerOption struct {
	Value  string
	Label  string
	Effect string
	Line   int
}

// Option は渡す値の項目を返す。無ければ nil。
func (o *OwnerText) Option(value string) *OwnerOption {
	if o == nil {
		return nil
	}
	for _, x := range o.Options {
		if x.Value == value {
			return x
		}
	}
	return nil
}
