// Package runstate は run の永続状態（docs/harness-runtime-design.md §4・§4.6 の F1）を持つ。
//
// run ごとのディレクトリに追記専用の events.jsonl（正本）を置き、状態はその畳み込み（Fold）で
// 再構成する。state.json は畳み込んだ結果の写しで、一時ファイル＋rename で原子的に置き換える。
// 同じ run への書き込みは run ディレクトリ内のロック（mkdir 方式）で直列化する。
package runstate

import "encoding/json"

// Event の種類。
const (
	EvRunStarted      = "run_started"
	EvRoundStarted    = "round_started"
	EvStepStarted     = "step_started"
	EvStepFinished    = "step_finished"
	EvTransition      = "transition"
	EvRunFinished     = "run_finished"
	EvCancelRequested = "cancel_requested"
	EvRunCancelled    = "run_cancelled"
	EvStepSession     = "step_session"
	EvStepProcess     = "step_process"   // llm の子プロセスの PID（session_id を記録した step_started の後に起動するため別に記録する）
	EvGateOpened      = "gate_opened"    // unit がゲートで止まり、ラウンドが閉じた（§4.2）
	EvGateResolved    = "gate_resolved"  // resume / approve がゲートを解決した（actor・channel を残す。§5.3）
	EvRunnerStarted   = "runner_started" // resume / approve が run を進めるプロセスになった（runner の生存確認の対象を替える）
	EvWorkspace       = "workspace"      // unit の作業ツリー（worktree）と PR の記録が変わった（§4.1 Workspace）
	EvBudgetRaised    = "budget_raised"  // 予算の上限の関門で、ステップの上限（と足りなければ実行全体の上限）を上げた
	EvSlotWaiting     = "slot_waiting"   // ステップが枠（slot）の空きを待ち始めた（#1968。待ちはステップの timeout に数えない）
	EvSlotAcquired    = "slot_acquired"  // 待っていた枠が空き、ステップを始められるようになった
)

// Event は events.jsonl の 1 行。Type に対応するペイロードを 1 つだけ持つ。
type Event struct {
	Seq  int    `json:"seq"`
	TS   string `json:"ts"`
	Type string `json:"type"`

	RunStarted      *RunStarted      `json:"run_started,omitempty"`
	RoundStarted    *RoundStarted    `json:"round_started,omitempty"`
	StepStarted     *StepStarted     `json:"step_started,omitempty"`
	StepFinished    *StepFinished    `json:"step_finished,omitempty"`
	Transition      *Transition      `json:"transition,omitempty"`
	RunFinished     *RunFinished     `json:"run_finished,omitempty"`
	CancelRequested *CancelRequested `json:"cancel_requested,omitempty"`
	RunCancelled    *RunCancelled    `json:"run_cancelled,omitempty"`
	StepSession     *StepSession     `json:"step_session,omitempty"`
	StepProcess     *StepProcess     `json:"step_process,omitempty"`
	GateOpened      *GateOpened      `json:"gate_opened,omitempty"`
	GateResolved    *GateResolved    `json:"gate_resolved,omitempty"`
	RunnerStarted   *RunnerStarted   `json:"runner_started,omitempty"`
	Workspace       *WorkspaceEvent  `json:"workspace,omitempty"`
	BudgetRaised    *BudgetRaised    `json:"budget_raised,omitempty"`
	SlotWaiting     *SlotEvent       `json:"slot_waiting,omitempty"`
	SlotAcquired    *SlotEvent       `json:"slot_acquired,omitempty"`
}

// SlotEvent は枠（slot）の待ち始め・待ち明けの記録（#1968）。Slot は枠の名前、Limit は宣言された同時の本数。
type SlotEvent struct {
	Unit  string `json:"unit"`
	Step  string `json:"step"`
	Slot  string `json:"slot"`
	Limit int    `json:"limit"`
}

// BudgetStop は予算の上限の関門が開いた理由。SpentUSD は止まった実行が使った額（起動しなかったら 0）、LimitUSD はその
// ステップのいまの上限、SuggestedUSD は上げる額の案（ステップの新しい上限）、Run* は実行全体の累計と上限。
type BudgetStop struct {
	Step         string  `json:"step"`
	SpentUSD     float64 `json:"spent_usd"`
	LimitUSD     float64 `json:"limit_usd"`
	SuggestedUSD float64 `json:"suggested_usd"`
	RunSpentUSD  float64 `json:"run_spent_usd"`
	RunLimitUSD  float64 `json:"run_limit_usd"`
	// StepCapped は、ステップの上限に当たった（偽なら、実行全体の残りで止まった）。
	StepCapped bool `json:"step_capped,omitempty"`
	// SessionID は止まった実行の会話（起動しなかった・会話が無ければ空）。上げた後は、この会話を引き継ぐ。
	SessionID string `json:"session_id,omitempty"`
}

// BudgetRaised は上限を上げた記録。StepLimitUSD はこの実行の間のステップの新しい上限、RunLimitUSD は実行全体の
// （上げなければ元のままの）上限。
type BudgetRaised struct {
	Unit         string  `json:"unit"`
	Step         string  `json:"step"`
	StepLimitUSD float64 `json:"step_limit_usd"`
	RunLimitUSD  float64 `json:"run_limit_usd"`
}

// WorkflowRef は run が開始時に記録するワークフロー定義の同定情報（§7.3 の再開時照合の材料）。
type WorkflowRef struct {
	ID     string `json:"id"`
	Schema string `json:"schema"`
	Hash   string `json:"hash"`
	Path   string `json:"path"`
}

// 定義の出どころ（DefinitionRecord.Source）。
const (
	DefinitionWorkspace = "workspace"
	DefinitionBuiltin   = "builtin"
)

// DefinitionDir は、ワークスペースの定義で始めた run が、定義と使う資材（指示文・型・スクリプト）の写しを置く
// run ディレクトリの中のディレクトリ。resume はこの写しで定義を組み立て直す。
const DefinitionDir = "definition"

// DefinitionRecord は run がどの定義で始まったか。Source は workspace（ワークスペースの .flywheel/flows/ に置いた定義）か
// builtin（埋め込んだ定義）。SHA256 は定義のハッシュ（ワークスペースの定義は YAML と、ワークスペースに置いた指示文のうち
// 定義が指すもの〔パスと中身〕から作る。システムは YAML の sha256）。Path はワークスペースの定義の元のファイル、
// WorkspacePrompts はワークスペースから写した指示文（定義のディレクトリからの相対パス。昇順）。
// この版より前に始めた run には無い。
// ContentSHA256 は版のハッシュ（YAML・指示文・出力の型・つなぎのスクリプトの中身から作る sha256）。この欄より前に始めた run は空。
// Lineage は系統の名前（システムは自分の名前、flow.json に derived_from.lineage があるフォルダーの形はその値、ほかは内部の名前）。
// この欄より前に始めた run は空。読むときは State.Lineage を使う。
type DefinitionRecord struct {
	Source           string   `json:"source"`
	SHA256           string   `json:"sha256"`
	ContentSHA256    string   `json:"content_sha256,omitempty"`
	Lineage          string   `json:"lineage,omitempty"`
	Path             string   `json:"path,omitempty"`
	WorkspacePrompts []string `json:"workspace_prompts,omitempty"`
	// WorkspaceScripts は置き場から写した利用者のスクリプト（定義のディレクトリからの相対パス。scripts/ で始まる。昇順）。
	// 無ければ（利用者のスクリプトを指さない定義と、この欄より前に始めた run）空。
	WorkspaceScripts []string `json:"workspace_scripts,omitempty"`
	// WorkspaceSkills は写したスキルのファイル（定義のディレクトリからの相対パス。skills/<名前>/<相対パス>。昇順）。ステップの skills が
	// 指すスキルだけが入る。無ければ（スキルを使わない定義と、この欄より前に始めた run）空で、開き直しの照合はいまと同じに扱う。
	WorkspaceSkills []string `json:"workspace_skills,omitempty"`
}

// OverridesDir は run ディレクトリの中で上書きの写しを置くディレクトリ（docs/harness-runtime-overrides.md §7.1）。
const OverridesDir = "overrides"

// OverrideRef は run が開始時に読んだ上書き 1 つ。Path は読んだファイルの絶対パス、SHA256 はそのバイト列の sha256、
// Copy は run ディレクトリに置いた写しの相対パス（resume は Path ではなく Copy を読んで SHA256 と照合する。§7.2）。
type OverrideRef struct {
	Layer  string `json:"layer"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Copy   string `json:"copy"`
}

// OverrideChange は上書きで効いた値 1 つ（どの層のどのキーを何から何へ）。
type OverrideChange struct {
	Key   string `json:"key"`
	From  any    `json:"from"`
	To    any    `json:"to"`
	Layer string `json:"layer"`
}

// OverrideRecord は上書きを重ねて始めた run の記録（§7.1）。上書きの無い run では空で、JSON には何も出ない
// （上書きの無い run の記録は従来と同じ形）。EffectiveHash は上書き後の定義を正規化した表現の sha256。
// SkippedSteps は遷移の付け替えでだけ到達できなくなったステップの id（定義の宣言順。§6.2 の規則 5）で、無ければ出さない。
type OverrideRecord struct {
	Overrides     []OverrideRef    `json:"overrides,omitempty"`
	EffectiveHash string           `json:"effective_hash,omitempty"`
	Changes       []OverrideChange `json:"changes,omitempty"`
	SkippedSteps  []string         `json:"skipped_steps,omitempty"`
}

// WorkflowRecord は run_started の workflow: 定義の同定情報に上書きの記録を足したもの（JSON では同じ階層に並ぶ）。
// Hash は上書きがあっても元の定義の YAML の sha256 のまま（§7.1）。
type WorkflowRecord struct {
	WorkflowRef
	OverrideRecord
}

// FactSource は facts の値の出どころ: 段 Step の出力の欄 Field（入れ子のパス）。
type FactSource struct {
	Step  string   `json:"step"`
	Field []string `json:"field"`
	// Array は欄が出力の型で配列であること。値は JSON の文字列にする。偽なら欄は文字列。
	Array bool `json:"array,omitempty"`
}

// RunStarted は run の開始。
type RunStarted struct {
	RunID    string                     `json:"run_id"`
	Workflow WorkflowRecord             `json:"workflow"`
	Inputs   map[string]json.RawMessage `json:"inputs"`
	Limits   map[string]float64         `json:"limits,omitempty"`
	// Facts は定義の最上位の facts の写し（名前 → 段と欄の並び）。畳み込みが step_finished のたびに unit の facts を
	// 更新する材料。この版より前に始めた run には無い（その run は facts を出さない）。
	Facts map[string][]FactSource `json:"facts,omitempty"`
	// ReleaseOn は定義の最上位の release_on の写し（cancelled・failed）。終わりを記録する側が、定義を読み込まずに
	// 「終わる前に、この run が作った作業ツリーを片付けるか」を状態から読む。この版より前に始めた run には無い（片付けない）。
	ReleaseOn []string `json:"release_on,omitempty"`
	// Models は解決したモデルの変数（変数の名前 → 値。定義の models の値）。resume の後も
	// この値を使う。定義が models を持たない run には無い。
	Models map[string]string `json:"models,omitempty"`
	// Efforts は定義の efforts（変数の名前 → effort）。resume の後もこの値を使う。定義が efforts を持たない run には無い。
	Efforts map[string]string `json:"efforts,omitempty"`
	Origin  string            `json:"origin"`
	Cwd     string            `json:"cwd"`
	PID     int               `json:"pid"`
	// PIDStart は PID のプロセスの開始時刻（ProcStart。PID の再利用を見分ける。#347）。この版より前の run には無い。
	PIDStart    string `json:"pid_start,omitempty"`
	ScriptsDir  string `json:"scripts_dir"`
	WorkflowDir string `json:"workflow_dir"`
	// CLIVersion は run を始めた CLI の版、Embedded は定義・スクリプトをその版の展開ディレクトリ（埋め込み）から読んだか
	// （--workflow-dir / --scripts-dir で指した場合は false）。resume で別の版の CLI が続けるときの照合の材料（§7.3・N3）。
	CLIVersion string   `json:"cli_version,omitempty"`
	Embedded   bool     `json:"embedded,omitempty"`
	Units      []string `json:"units"`
	EntryStep  string   `json:"entry_step"`
	// Definition は定義の出どころとハッシュ。この版より前に始めた run には無い。
	Definition *DefinitionRecord `json:"definition,omitempty"`
	// QualityGates は開始時に選んだワークスペースの品質検査。再開しても同じリストを使う。
	QualityGates *QualityGateProfile `json:"quality_gates,omitempty"`
	// StopBeforePullRequest は、pull-request 種類のステップに入る前で run を succeeded で終える指定。指定の無い run には無い。
	StopBeforePullRequest bool `json:"stop_before_pull_request,omitempty"`
	// PluginVersion は始めたときの claude-harness のプラグインの版。StopBeforePullRequest の指定の run だけが持つ。
	PluginVersion string `json:"plugin_version,omitempty"`
}

// QualityGateProfile は対象リポジトリと、検査の宣言の版・コマンドの写し。
type QualityGateProfile struct {
	Repository string     `json:"repository"`
	Path       string     `json:"path"`
	SHA256     string     `json:"sha256"`
	Quality    [][]string `json:"quality"`
	Promotion  [][]string `json:"promotion"`
}

// Trigger はラウンドの開始の契機（§4.1 Round。§5.5 の「中断」と「計画された再開」の区別）。
type Trigger struct {
	Kind  string `json:"kind"`           // start | gate
	Gate  string `json:"gate,omitempty"` // どのゲートを抜けたか
	Input string `json:"input,omitempty"`
	// Interrupted は、このラウンドの間に runner が居なくなったら interrupted ゲートを開かず失敗で終える印（遷移の
	// interrupted: { fail: <理由> } の理由の語。書かない遷移で始まるラウンドには無い）。status は定義を読み込まないので、
	// 状態から読めるようここに残す。
	Interrupted string `json:"interrupted,omitempty"`
}

// RoundStarted はラウンドの開始。
type RoundStarted struct {
	Unit    string  `json:"unit"`
	Round   int     `json:"round"`
	Trigger Trigger `json:"trigger"`
}

// SpecDraftVersion records the contents reviewed by the Codex spec draft run.
// An empty hash means the corresponding file does not exist (new document).
type SpecDraftVersion struct {
	BaseSHA256  string `json:"base_sha256"`
	DraftSHA256 string `json:"draft_sha256"`
}

// StepStarted はステップ実行の開始。PID は子プロセスのプロセスグループの長。
type StepStarted struct {
	Engine    string   `json:"engine,omitempty"`
	Unit      string   `json:"unit"`
	Step      string   `json:"step"`
	Attempt   int      `json:"attempt"`
	PID       int      `json:"pid,omitempty"`
	Argv      []string `json:"argv,omitempty"`
	StdoutLog string   `json:"stdout_log,omitempty"`
	StderrLog string   `json:"stderr_log,omitempty"`

	// llm 種類: 起動前に採番・決定して記録する（runtime が落ちても失われない。§4.4）。
	SessionID        string   `json:"session_id,omitempty"`
	Resume           bool     `json:"resume,omitempty"` // session_id のセッションを --resume で引き継いだ
	BudgetGrantedUSD *float64 `json:"budget_granted_usd,omitempty"`
	PromptLog        string   `json:"prompt_log,omitempty"`
	// Model は claude の --model へ渡した値（ステップが model: $models.<名前> で変数を指すときの解決値。指さなければ空）。
	Model string `json:"model,omitempty"`
	// Effort は claude の --effort へ渡した値（ステップが effort: $efforts.<名前> で変数を指すときの解決値。指さなければ空）。
	Effort string `json:"effort,omitempty"`

	SpecDraftVersion *SpecDraftVersion `json:"spec_draft_version,omitempty"`
}

// StepProcess は llm の子プロセスを起動した記録。PID はプロセスグループの長。
type StepProcess struct {
	Unit    string `json:"unit"`
	Step    string `json:"step"`
	Attempt int    `json:"attempt"`
	PID     int    `json:"pid"`
}

// StepFinished はステップ実行の終了。Cancelled なら outcome は持たない。
type StepFinished struct {
	ProviderUsage string          `json:"provider_usage,omitempty"`
	CostEstimated bool            `json:"cost_estimated,omitempty"`
	Unit          string          `json:"unit"`
	Step          string          `json:"step"`
	Attempt       int             `json:"attempt"`
	Outcome       string          `json:"outcome,omitempty"`
	Reserved      bool            `json:"reserved,omitempty"`
	Output        json.RawMessage `json:"output,omitempty"`
	ExitCode      *int            `json:"exit_code,omitempty"`
	Error         string          `json:"error,omitempty"`
	Cancelled     bool            `json:"cancelled,omitempty"`
	// Interrupted は runner が落ちて running のまま残った実行を、次の status / resume が打ち切った記録（§4.5）。
	Interrupted bool `json:"interrupted,omitempty"`

	// 費用（llm 種類）。CostUSD は unit の累計へ加える額。CostUnknown なら費用が得られず、付与した上限額を
	// 消費したものとして CostUSD に入れている（fail-closed。Q15）。CostReportedUSD は claude が報告した値
	// （--resume ではセッションの累計になる）。
	CostUSD         *float64 `json:"cost_usd,omitempty"`
	CostUnknown     bool     `json:"cost_unknown,omitempty"`
	CostReportedUSD *float64 `json:"cost_reported_usd,omitempty"`
	SessionID       string   `json:"session_id,omitempty"` // claude が結果で報告した session_id
	// ModelsUsed は claude の結果の modelUsage の名前（使ったモデル。辞書順。modelUsage が無ければ空）。
	ModelsUsed []string `json:"models_used,omitempty"`

	SpecDraftVersion *SpecDraftVersion `json:"spec_draft_version,omitempty"`
}

// QuestionTitle は旧記録や型の合わない欄を空として復元する。
type QuestionTitle string

// UnmarshalJSON は文字列以外を読み飛ばし、関門の本文と選択肢の復元を続ける。
func (q *QuestionTitle) UnmarshalJSON(data []byte) error {
	var s string
	_ = json.Unmarshal(data, &s)
	*q = QuestionTitle(s)
	return nil
}

// OwnerText は関門の owner_text（止まった所の文と、渡す値ごとの表示名・選ぶと何が起きるか）を開いた記録へ写したもの。
// 型の合わない記録は、欄が無いものとして読む（UnmarshalJSON が空にして、Valid が偽になる）。
type OwnerText struct {
	Situation string                     `json:"situation"`
	Options   map[string]OwnerTextOption `json:"options"`
}

// OwnerTextOption は owner_text.options の 1 件。
type OwnerTextOption struct {
	Label  string `json:"label"`
	Effect string `json:"effect"`
}

// UnmarshalJSON は型の合わない記録を空（Valid が偽）として復元し、関門の本文と選択肢の復元を続ける。
func (o *OwnerText) UnmarshalJSON(data []byte) error {
	type plain OwnerText
	var p plain
	if err := json.Unmarshal(data, &p); err != nil || p.Situation == "" {
		*o = OwnerText{}
		return nil
	}
	*o = OwnerText(p)
	return nil
}

// Valid は欄として使えるか。situation があり、inputs のすべての値に空でない label・effect があること。
// 満たさない欄は、その欄の全体を無いものとして扱う。
func (o *OwnerText) Valid(inputs []string) bool {
	if o == nil || o.Situation == "" {
		return false
	}
	for _, in := range inputs {
		opt, ok := o.Options[in]
		if !ok || opt.Label == "" || opt.Effect == "" {
			return false
		}
	}
	return true
}

// GateOpened は unit がゲートで止まったこと。Builtin は runtime の組み込みのゲート（interrupted）。
type GateOpened struct {
	QuestionTitle QuestionTitle `json:"question_title,omitempty"`
	// OwnerText は関門の定義の owner_text（無ければ省く）。契約の requested_action.owner_text の元。
	OwnerText       *OwnerText `json:"owner_text,omitempty"`
	Unit            string     `json:"unit"`
	Gate            string     `json:"gate"`
	Type            string     `json:"type"`
	Decider         string     `json:"decider"`
	RequestedAction string     `json:"requested_action"`
	Inputs          []string   `json:"inputs,omitempty"`
	Observe         string     `json:"observe,omitempty"`
	RequiresTTY     bool       `json:"requires_tty"`
	Builtin         bool       `json:"builtin,omitempty"`
	// ContractKind はゲートの定義の contract_kind（§5.6.1・#372。書かれていなければ空）。contract の出力が定義を
	// 読み直さずに kind を決められるよう、開いたときに写しておく。
	ContractKind string `json:"contract_kind,omitempty"`
	// Refresh はゲートの定義の refresh（pr-head。§5.6.2）。status が待っている間に PR の先頭を取り直してよいゲートの印。
	// 開いたときに写すので、定義を読み直さずに（畳み込みの中で）許す場面を決められる。
	Refresh string `json:"refresh,omitempty"`
	// RunRecordBasis はゲートの定義の run_record_basis（真のときだけ true。偽は省く）。契約の出力が requested_action.run_record_basis を
	// 定義を読み直さずに決められるよう、開いたときに写しておく。
	RunRecordBasis bool `json:"run_record_basis,omitempty"`
	// DelegateInputs はゲートの定義の delegate_inputs（任せるモードの SV が先に答えてよい入力。無ければ省く）。
	// flow approve --supervisor-action が、答えがこの中に在るかを定義を読み直さずに照らすため、開いたときに写しておく。
	DelegateInputs []string `json:"delegate_inputs,omitempty"`
	// Detail はゲートへの遷移の detail（参照 1 つ）を解決した文（戻った理由など）。開き直すたびに置き換わる。
	Detail string `json:"detail,omitempty"`
	// Budget は予算の上限の関門だけが持つ、止まった理由。
	Budget *BudgetStop `json:"budget,omitempty"`
}

// GateResolved はゲートの解決。Outcome は input 型なら渡された値、observe 型なら観測の結果。
// Actor は解決したコマンド（resume / approve）、User はそのプロセスの利用者名（ChannelOwnerHold では保留に答えた者）、
// Channel は tty / non-tty / owner-hold。
type GateResolved struct {
	Unit    string `json:"unit"`
	Gate    string `json:"gate"`
	Outcome string `json:"outcome"`
	Note    string `json:"note,omitempty"`
	// ApprovedRef は resume に --approved-ref で添えられた、通した中身の識別（先頭のコミット）。空なら省く。
	ApprovedRef string          `json:"approved_ref,omitempty"`
	Observed    json.RawMessage `json:"observed,omitempty"`
	Actor       string          `json:"actor"`
	User        string          `json:"user,omitempty"`
	Channel     string          `json:"channel"`
	// AnsweredBy は、resume の呼び出し元（core）が、答えた者の記録に基づいて渡した出どころ（ChannelOwnerHold か ChannelSupervisor）。
	// resume の経路（Channel）は non-tty のまま変えず、添え書きの出どころ（$gate.channel）だけがこの値になる。空なら渡されていない
	// （不明）。端末の本人確認（tty）は、この欄では名乗れない。
	AnsweredBy string `json:"answered_by,omitempty"`
}

// ChannelOwnerHold は、flywheel の保留へのオーナーの回答で解決したことを表す経路（approve の役だけが使う）。
// 端末で本人確認した解決（tty）とは分けて記録する。
const ChannelOwnerHold = "owner-hold"

// ChannelSupervisor は、任せるモードの SV の答え（対処の記録）で解決したことを表す経路（approve の役だけが使う）。
const ChannelSupervisor = "supervisor"

// RunnerStarted は run を進めるプロセスが替わったこと（resume / approve・切り離して起動した runner〔detached〕）。
type RunnerStarted struct {
	PID      int    `json:"pid"`
	PIDStart string `json:"pid_start,omitempty"`
	Command  string `json:"command"`
}

// Transition は遷移の決定。Action は step / gate / fail / done（retry は同じステップへの step）。
type Transition struct {
	Unit    string `json:"unit"`
	From    string `json:"from"`
	Outcome string `json:"outcome"`
	Action  string `json:"action"`
	To      string `json:"to,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Limit は数えた limit の名前（数えたときだけ）。Retry は retry を 1 回使ったか。
	Limit string `json:"limit,omitempty"`
	Retry bool   `json:"retry,omitempty"`
	// Exhausted は上限に達して exhausted の遷移を採ったとき、その上限の種類（limit / retry）。
	Exhausted string `json:"exhausted,omitempty"`
	// Default は予約値が on に無く、既定の fail-closed で run を失敗させたとき真。
	Default bool `json:"default,omitempty"`
	// Interrupted は採った goto の interrupted: { fail: <理由> } の理由。次のラウンドの契機（Trigger）へ写す。
	Interrupted string `json:"interrupted,omitempty"`
	// Detail は gate への遷移の detail を解決した文（開くゲートの gate_opened.detail へ写す）。
	Detail string                     `json:"detail,omitempty"`
	Edge   map[string]json.RawMessage `json:"edge,omitempty"`
}

// RunFinished は run の終端（succeeded / failed）。
type RunFinished struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// CancelRequested は cancel の要求（実行中の runner が拾って子プロセスを止める）。
type CancelRequested struct {
	Actor   string `json:"actor"`
	Channel string `json:"channel"`
}

// RunCancelled は停止の記録。
type RunCancelled struct {
	Actor   string `json:"actor"`
	Channel string `json:"channel"`
	Note    string `json:"note,omitempty"`
}

// Workspace の記録の変わり方。
const (
	WorkspaceAcquired = "acquired" // workspace 種類の acquire が作業ツリーを得た（provided / created / reused）
	WorkspaceReleased = "released" // workspace 種類の release が終わった（削除した・残した）
	WorkspacePR       = "pr"       // pull-request 種類が PR を作成・更新した
	WorkspaceHead     = "head"     // 待っている間に外から push された PR の先頭を status が取り直した（実行中の段の外で書く）
	// WorkspaceIntegration は統合ブランチの名前と先頭を記録する（pull-request 種類の ensure-base・sync・land が段の中で、待っている間の取り直し〔RefreshHeads〕が段の外で書く。§5.6.3）。
	WorkspaceIntegration = "integration"
)

// WorkspaceEvent は unit の作業ツリーと PR の記録（§4.1 Workspace）。Action ごとに使うフィールドが違う:
// acquired は RepoRoot〜Created、released は Removed・Detail、pr は PRNumber〜HeadSHA、integration は Branch（統合ブランチの名前）・HeadSHA（その先頭）。
type WorkspaceEvent struct {
	Unit   string `json:"unit"`
	Action string `json:"action"`

	RepoRoot     string `json:"repo_root,omitempty"`
	WorktreePath string `json:"worktree_path,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Base         string `json:"base,omitempty"`
	// ProvidedBy は作業ツリーを用意した主体（runtime / caller）。Created は、この run が作ったか
	// （release が消してよいのは runtime が作ったものだけ。§5.4）。
	ProvidedBy string `json:"provided_by,omitempty"`
	Created    bool   `json:"created,omitempty"`

	Removed bool   `json:"removed,omitempty"`
	Detail  string `json:"detail,omitempty"`

	PRNumber int    `json:"pr_number,omitempty"`
	PRURL    string `json:"pr_url,omitempty"`
	HeadSHA  string `json:"head_sha,omitempty"`
	// HeadOnly は pr の HeadSHA を PR のいまの先頭（Workspace.HeadSHA）にだけ記録し、ラウンドごとの記録（head_sha_by_round）へ
	// 書かない（push・land が書くとき。ラウンドごとの記録は publish だけが書く。§5.6.2）。
	HeadOnly bool `json:"head_only,omitempty"`
	// MergeCommit は land が PR を宛先へ入れた後のコミット（mergeCommit.oid）。
	MergeCommit string `json:"merge_commit,omitempty"`
}

// StepSession records a provider-generated ID before the step starts inference.
type StepSession struct {
	Unit      string `json:"unit"`
	Step      string `json:"step"`
	Attempt   int    `json:"attempt"`
	SessionID string `json:"session_id"`
}
