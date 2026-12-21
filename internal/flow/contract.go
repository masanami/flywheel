package flow

// 接続契約（版 1）の JSON。start・status・resume・cancel は、run の状態（畳み込んだ状態）を契約の形へ写して、
// 標準出力に 1 つ出す。契約の終了コードは「JSON を出力できたか」だけで、待ち・成功・失敗は state に出る。
// flow・steps は任意の欄（版は 1 のまま）。

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ContractVersion は出力する接続契約の版。
const ContractVersion = 1

// 契約の requested_action.kind と decider。
const (
	actionAnswer  = "answer"
	actionApprove = "approve"
	actionObserve = "observe"
	// actionReview はレビュー待ち（定義の contract_kind: review のゲート）。flow の呼び出し元は、いつも受け付ける。
	actionReview = "review"

	contractHuman  = "human"
	contractParent = "parent"
)

// 契約の artifacts[].kind。
const (
	artifactPR     = "pr"
	artifactBranch = "branch"
	artifactCommit = "commit"
	artifactOther  = "other"
)

// contractDoc は契約の JSON。RunID は run を始められなかったときは null。Artifacts は空でも [] を出す。
type contractDoc struct {
	ContractVersion int              `json:"contract_version"`
	RunID           *string          `json:"run_id"`
	State           string           `json:"state"`
	Summary         string           `json:"summary"`
	RequestedAction *requestedAction `json:"requested_action"`
	Artifacts       []artifact       `json:"artifacts"`
	CostUSD         *float64         `json:"cost_usd"`
	// Facts は任意のキー（名前 → 値。どちらも文字列）。定義が facts を宣言し、値が 1 つでもあるときだけ出す。
	Facts map[string]string `json:"facts,omitempty"`
	// Flow は始めたフローの名前、Steps は単位 main のステップの実行（始まった順）。run を読めたときだけ出し、
	// ステップがまだ無くても Steps は [] を出す。
	Flow  *string         `json:"flow,omitempty"`
	Steps *[]contractStep `json:"steps,omitempty"`
	// Definition は run がどの定義で始まったか（任意の欄。run を読めたときは必ず出す）。
	Definition *contractDefinition `json:"definition,omitempty"`
	// QualityGate は品質ゲートのステップ（id quality）の、最後に出力を返した実行の機械の記録（任意の欄）。
	// そのステップがまだ出力を返していないときは出さない。
	QualityGate *contractQualityGate `json:"quality_gate,omitempty"`
	// LinuxCI は Linux の CI のステップ（id linux-ci）の、最後に出力を返した実行の機械の記録（任意の欄。#1536）。
	// そのステップがまだ出力を返していない（回さない作りのフロー・そこへ進んでいない）ときは出さない。
	LinuxCI *contractLinuxCI `json:"linux_ci,omitempty"`
	// PromotionGate は昇格前の検査のステップ（id promotion-gate）の、最後に出力を返した実行の機械の記録（任意の欄）。
	// そのステップがまだ出力を返していないときは出さない。
	PromotionGate *contractPromotionGate `json:"promotion_gate,omitempty"`
	// Failure は run が失敗で終わったときの理由の詳細（任意の欄）。失敗の識別・直す AI が返した失敗の要約・落ちた検査の出力の末尾。失敗で終わっていないときは出さない。
	Failure *contractFailure `json:"failure,omitempty"`
	// Graph は run が動いた定義のステップと遷移（任意の欄。#1694）。定義を読めない・開始時と違うときは出さない。
	Graph *contractGraph `json:"graph,omitempty"`
	// RunConditions は run がどの条件で回ったか。pull-request のステップの前で止める指定の run だけが出す。
	RunConditions *contractRunConditions `json:"run_conditions,omitempty"`
	// NoteDelivered は、resume が添え書き（--note）を受けたときだけ出す任意の真偽。選んだ入力の遷移が添え書きを次のステップへ渡すなら true、
	// 渡さない（受け付けたが、どのステップにも届かない）なら false。添え書きが無い resume・ほかのコマンドでは出さない。
	NoteDelivered *bool `json:"note_delivered,omitempty"`
	// GateResolved は、flow approve --supervisor-action だけが出す任意の真偽。この呼び出しが関門を解いたなら true、
	// 断った（別の口で先に解かれた・答えが任せられた入力でない等）なら false。返った state だけでは「先に解かれて進んでいた」と
	// 「この口が解いて進んだ」を見分けられないために足した。ほかのコマンドでは出さない。
	GateResolved *bool `json:"gate_resolved,omitempty"`
}

// contractRunConditions は契約の run_conditions（キーは辞書順）。Models・Efforts は解決した変数（名前 → 値）、
// ReworkCount は定義の limits を消費した遷移を通った回数（単位の合計）。ElapsedMS は run を始めてから、最後のステップが
// 終わるか関門が開くまでの時間（時刻を読めなければ null）。Interrupted は、開いている関門が中断（interrupted）であること。
type contractRunConditions struct {
	Efforts       map[string]string `json:"efforts"`
	ElapsedMS     *int64            `json:"elapsed_ms"`
	Interrupted   bool              `json:"interrupted"`
	Models        map[string]string `json:"models"`
	PluginVersion string            `json:"plugin_version"`
	ReworkCount   int               `json:"rework_count"`
}

func runConditionsOf(st *runstate.State) *contractRunConditions {
	if !st.StopBeforePullRequest {
		return nil
	}
	c := &contractRunConditions{Efforts: map[string]string{}, Models: map[string]string{}, PluginVersion: st.PluginVersion}
	maps.Copy(c.Efforts, st.Efforts)
	maps.Copy(c.Models, st.Models)
	last := ""
	reached := time.Time{}
	reach := func(ts string) {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil && t.After(reached) {
			reached, last = t, ts
		}
	}
	for _, u := range st.Units {
		for _, n := range u.LimitsUsed {
			c.ReworkCount += n
		}
		for _, r := range u.Rounds {
			for _, x := range r.Steps {
				reach(x.FinishedAt)
			}
		}
		if g := u.Gate; g != nil && !runstate.Terminal(st.Status) {
			reach(g.OpenedAt)
			c.Interrupted = c.Interrupted || g.Gate == workflow.InterruptedGate
		}
	}
	if created, err := time.Parse(time.RFC3339Nano, st.CreatedAt); err == nil && last != "" {
		ms := max(reached.Sub(created).Milliseconds(), 0)
		c.ElapsedMS = &ms
	}
	return c
}

// qualityStepID は、品質ゲートを回すステップの id（システムのフローと、それと同じ形のワークスペースの定義が使う名前）。
const qualityStepID = "quality"

// contractQualityGate は契約の quality_gate: 品質ゲートのステップの出力（scripts/quality-gate.sh の出力。型は
// schemas/quality-gate.json）のうち、完了の確かめに要る欄。自己申告ではなく、ステップが記録した値をそのまま写す。
// Result は pass | fail | undeclared、CommitSHA は品質ゲートを回したコミット、Commands は回したコマンド、Checks は検査の runner が返したゲートごとの結果（どちらも無ければ []）。
// Attempt はそのステップの実行の回数（記録の attempt）。
type contractQualityGate struct {
	Attempt   int                   `json:"attempt"`
	Base      string                `json:"base"`
	Checks    []contractGateCheck   `json:"checks"`
	Commands  []contractGateCommand `json:"commands"`
	CommitSHA string                `json:"commit_sha"`
	Result    string                `json:"result"`
}

// contractGateCommand は quality_gate.commands の要素: 回したコマンドの引数の配列・結果（pass | fail など）・終了コード（無ければ null）。
type contractGateCommand struct {
	Argv     []string `json:"argv"`
	ExitCode *int     `json:"exit_code"`
	Status   string   `json:"status"`
}

// contractGateCheck は quality_gate.checks の要素: ゲートの名前（lint・typecheck・test など）と結果（pass | fail | skip）。
// 既定の検査の runner（quality-check-runner.sh）は、コマンドの一覧でなく、ゲートごとの結果を返す。
type contractGateCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// qualityGateOf は単位 main の全ラウンドから、品質ゲートのステップが最後に終わった実行を探し、その出力を契約の形へ写す。
// 最後の実行の出力が読めない（出力が無い・result か commit_sha が文字列でない）ときは、前の実行へ遡らず nil（古い版の結果を、
// 最後の版の結果として出さない）。実行がまだ終わっていなければ、その実行は数えない。見つからなければ nil。
func qualityGateOf(st *runstate.State) *contractQualityGate {
	u := st.Unit(mainUnit)
	if u == nil {
		return nil
	}
	var last *runstate.StepExecution
	for _, r := range u.Rounds {
		for _, x := range r.Steps {
			if x.Step == qualityStepID && x.FinishedAt != "" && (last == nil || x.Seq > last.Seq) {
				last = x
			}
		}
	}
	if last == nil || len(last.Output) == 0 {
		return nil
	}
	return decodeQualityGate(last)
}

// decodeQualityGate は品質ゲートのステップの 1 回の実行の出力を契約の形へ写す。result と commit_sha が空でない文字列でなければ nil。
// gates は、コマンドの一覧（commands）か、runner のゲートごとの結果（gates.gates の名前 → status）を読む。
func decodeQualityGate(x *runstate.StepExecution) *contractQualityGate {
	var o struct {
		Result    *string `json:"result"`
		CommitSHA *string `json:"commit_sha"`
		Base      string  `json:"base"`
		Gates     *struct {
			Commands []struct {
				Argv     []string `json:"argv"`
				Status   string   `json:"status"`
				ExitCode *int     `json:"exit_code"`
			} `json:"commands"`
			Gates map[string]json.RawMessage `json:"gates"`
		} `json:"gates"`
	}
	if json.Unmarshal(x.Output, &o) != nil || o.Result == nil || o.CommitSHA == nil || *o.Result == "" || *o.CommitSHA == "" {
		return nil
	}
	g := &contractQualityGate{Attempt: x.Attempt, Base: o.Base, CommitSHA: *o.CommitSHA, Result: *o.Result,
		Commands: []contractGateCommand{}, Checks: []contractGateCheck{}}
	if o.Gates != nil {
		for _, c := range o.Gates.Commands {
			argv := c.Argv
			if argv == nil {
				argv = []string{}
			}
			g.Commands = append(g.Commands, contractGateCommand{Argv: argv, ExitCode: c.ExitCode, Status: c.Status})
		}
		names := make([]string, 0, len(o.Gates.Gates))
		for n := range o.Gates.Gates {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			var one struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(o.Gates.Gates[n], &one) == nil && one.Status != "" {
				g.Checks = append(g.Checks, contractGateCheck{Name: n, Status: one.Status})
			}
		}
	}
	return g
}

// contractDefinition は契約の definition: 定義の出どころ（workspace・builtin）と定義のハッシュと版のハッシュ。
// content_sha256 は任意の欄で、始まりの記録にハッシュの無い run では出さない（始めたときの中身を確かめられないので、後から作らない）。
type contractDefinition struct {
	Source        string `json:"source"`
	SHA256        string `json:"sha256"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
}

// definitionOf は run の定義の出どころとハッシュ。記録の無い（この版より前に始めた）run は、埋め込んだ定義で始めたものとして
// YAML の sha256 を出す。
func definitionOf(st *runstate.State) *contractDefinition {
	if r := st.Definition; r != nil {
		return &contractDefinition{Source: r.Source, SHA256: r.SHA256, ContentSHA256: r.ContentSHA256}
	}
	return &contractDefinition{Source: runstate.DefinitionBuiltin, SHA256: st.Workflow.Hash}
}

// contractStep は steps の要素（ステップ 1 回ぶん。キーは辞書順）。Seq は step_started の記録の通し番号。
// Effort は変数を指したステップの解決値（claude の --effort に付けた値。指さなければ null）、Model は変数を指したステップの解決値（claude の --model に付けた値。指さなければ null）、ModelsUsed は claude の結果の
// modelUsage の名前（無ければ []）。
type contractStep struct {
	Engine        string   `json:"engine,omitempty"`
	ProviderUsage string   `json:"provider_usage,omitempty"`
	CostEstimated bool     `json:"cost_estimated,omitempty"`
	Attempt       int      `json:"attempt"`
	CostUnknown   bool     `json:"cost_unknown"`
	CostUSD       *float64 `json:"cost_usd"`
	EndedAt       *string  `json:"ended_at"`
	Effort        *string  `json:"effort"`
	// FindingsCount は、終わったステップの出力が指摘の一覧（最上位の配列 findings）を持てばその件数（持たなければ null）。
	FindingsCount *int     `json:"findings_count"`
	Kind          string   `json:"kind"`
	Model         *string  `json:"model"`
	ModelsUsed    []string `json:"models_used"`
	Outcome       *string  `json:"outcome"`
	Seq           int      `json:"seq"`
	StartedAt     string   `json:"started_at"`
	State         string   `json:"state"`
	Step          string   `json:"step"`
}

// mainUnit は steps の対象の単位の名前。
const mainUnit = engine.MainUnit

// requestedAction は契約の requested_action。ResolvableBy は resume では解けない端末が要るゲートにだけ terminal を出す
// （無ければ answer として扱う）。Options はゲートが受け付ける選択肢を定義の順に出す（選択肢の無い待ちでは出さない）。
type requestedAction struct {
	QuestionTitle string   `json:"question_title,omitempty"`
	Kind          string   `json:"kind"`
	Decider       string   `json:"decider"`
	Text          string   `json:"text"`
	ResolvableBy  string   `json:"resolvable_by,omitempty"`
	Options       []string `json:"options,omitempty"`
	// RunRecordBasis は、定義が run_record_basis: true と書いたゲートの待ちにだけ出す（真のときだけ true。偽・ゲートでない待ちでは欄ごと出さない）。
	// 答える者（スーパーバイザー）が、この待ちを出した実行の記録を根拠に示してよい印。
	RunRecordBasis bool `json:"run_record_basis,omitempty"`
	// DelegateInputs は、定義が delegate_inputs を書いた人あてのゲートの待ちにだけ出す（無ければ欄ごと出さない）。
	// 任せるモードの SV が先に答えてよい入力。kind・decider・resolvable_by は人あて（approve・human・terminal）のまま。
	DelegateInputs []string `json:"delegate_inputs,omitempty"`
	// GateOpenedAt は、delegate_inputs を持つ待ちにだけ出す、そのゲートが開いた時刻（実行の記録の gate_opened の時刻そのまま）。
	// 任せるモードの SV が見た関門を、flow approve --supervisor-action が照らして同じ関門だけを解くための印。
	GateOpenedAt string `json:"gate_opened_at,omitempty"`
	// Budget は予算の上限の関門の止まった理由（ほかの待ちでは出さない）。
	Budget *contractBudget `json:"budget,omitempty"`
	// OwnerText は、定義が owner_text を書いた（処理の中断は runtime が入れる）答える者を限らない入力型の関門の待ちにだけ出す任意の欄。
	// 版は 1 のまま。予算の関門・観測の待ち・端末で解く待ちには出さない。
	OwnerText *contractOwnerText `json:"owner_text,omitempty"`
	// PriorAnswers は、同じ実行・同じ unit の同じ関門に前に答えた値ごとの回数（監督役と人は区別しない）。0 件なら欄ごと出さない。
	PriorAnswers map[string]int `json:"prior_answers,omitempty"`
	// NoteOptions は、入力型の関門の待ちの選択肢のうち、添え書き（resume の --note）を次のステップへ渡すもの（options の部分集合）。
	// 1 つも無い・定義を読めない待ちでは欄ごと出さない（欄が無いときは、どの選択肢も添え書きを受けると確かめられない）。
	NoteOptions []string `json:"note_options,omitempty"`
}

// contractOwnerText は requested_action.owner_text。options のキーは渡す値。
type contractOwnerText struct {
	Situation string                         `json:"situation"`
	Options   map[string]contractOwnerOption `json:"options"`
}

type contractOwnerOption struct {
	Label  string `json:"label"`
	Effect string `json:"effect"`
	// Exhausted は、選べる回数を使い切った選択肢にだけ入れる行き先: fail（失敗で終わる）か gate（別の関門へ進む）。
	Exhausted string `json:"exhausted,omitempty"`
}

// 選択肢の使い切ったときの行き先（contractOwnerOption.Exhausted）。
const (
	exhaustedFail = "fail"
	exhaustedGate = "gate"
)

// contractBudget は requested_action.budget。上げるときは、answer の raise の添え書きに新しいステップの上限を付ける。
type contractBudget struct {
	Step         string  `json:"step"`
	SpentUSD     float64 `json:"spent_usd"`
	LimitUSD     float64 `json:"limit_usd"`
	SuggestedUSD float64 `json:"suggested_usd"`
	RunSpentUSD  float64 `json:"run_spent_usd"`
	RunLimitUSD  float64 `json:"run_limit_usd"`
	// StepCapped が真なら、新しいステップの上限は limit_usd を超える必要がある。
	StepCapped bool `json:"step_capped"`
}

const resolvableTerminal = "terminal"

type artifact struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	// Role は、PR・作業ブランチ・commit 以外の役目を持つ要素の印。integration は、統合先を使う run の統合ブランチとその先頭。
	Role string `json:"role,omitempty"`
}

const roleIntegration = "integration"

// roleWorktree は、残っている作業ツリーのパス（種類 other の成果物）の役割。
const roleWorktree = "worktree"

// waitingView は待っているゲート 1 つ。
type waitingView struct {
	QuestionTitle   string
	Unit            string
	Gate            string
	Type            string
	Decider         string
	RequestedAction string
	Inputs          []string
	RequiresTTY     bool
	ContractKind    string
	RunRecordBasis  bool
	DelegateInputs  []string
	OpenedAt        string
	Detail          string
	Budget          *runstate.BudgetStop
	// OwnerText は開いた記録の owner_text（型が合わなければ nil）。Exhausted は渡す値 → 使い切ったときの行き先（使い切っていなければ無い）。
	OwnerText    *runstate.OwnerText
	Exhausted    map[string]string
	PriorAnswers map[string]int
	// NoteOptions は、選ぶと添え書きが次のステップへ渡る選択肢（定義を読めなければ無い）。
	NoteOptions []string
}

// runView は契約へ写す元: 畳み込んだ状態に、待っているゲートと runner の生死を添える。
type runView struct {
	State *runstate.State
	// RunnerAlive は running の run についてだけ入る（runner が居なければ、誰も進めていない）。
	RunnerAlive *bool
	Waiting     []waitingView
	// Kinds は定義のステップ id → 種類（定義を読めなければ空。steps の kind は空になる）。
	Kinds map[string]string
	// WF は run が動いた定義（構文だけ読み、開始時のハッシュと照合したもの。読めなければ nil）。
	WF *workflow.Workflow
}

func newView(st *runstate.State) *runView {
	wf := startedWorkflow(st.Workflow.Path, st.Workflow.Hash)
	v := &runView{State: st, Kinds: stepKinds(wf), WF: wf}
	if st.Status == runstate.StatusRunning {
		alive := runstate.RunnerAlive(st)
		v.RunnerAlive = &alive
	}
	if !runstate.Terminal(st.Status) {
		for _, u := range st.Units {
			if u.Gate != nil {
				g := u.Gate
				v.Waiting = append(v.Waiting, waitingView{Unit: u.Key, Gate: g.Gate, Type: g.Type, Decider: g.Decider,
					RequestedAction: g.RequestedAction, QuestionTitle: string(g.QuestionTitle), Inputs: g.Inputs, RequiresTTY: g.RequiresTTY, ContractKind: g.ContractKind, RunRecordBasis: g.RunRecordBasis, DelegateInputs: g.DelegateInputs, OpenedAt: g.OpenedAt, Detail: g.Detail, Budget: g.Budget,
					OwnerText: validOwnerText(g.OwnerText, g.Inputs), Exhausted: exhaustedOptions(st, u, g, wf), PriorAnswers: u.ResolvedCounts(g.Gate), NoteOptions: noteOptions(g, wf)})
			}
		}
	}
	return v
}

// validOwnerText は使える owner_text だけを返す（欄の無い古い記録や型の合わない記録は nil＝欄が無いものとして読む）。
func validOwnerText(ot *runstate.OwnerText, inputs []string) *runstate.OwnerText {
	if !ot.Valid(inputs) {
		return nil
	}
	return ot
}

// noteOptions は、待っているゲートの選択肢のうち、選ぶと添え書きが次のステップへ渡るものを返す（渡し方の判定は engine.NoteDelivered と同じ）。
// 入力型でない・定義を読めない・組み込みの関門・渡すものが無いときは nil。
func noteOptions(g *runstate.Gate, wf *workflow.Workflow) []string {
	if wf == nil || g.Type != workflow.GateInput || g.Builtin {
		return nil
	}
	step := wf.Step(g.Gate)
	if step == nil {
		return nil
	}
	var out []string
	for _, in := range g.Inputs {
		if engine.PassesNote(step.OnFor(in)) {
			out = append(out, in)
		}
	}
	return out
}

// exhaustedOptions は、待っているゲートの選択肢のうち、選ぶと回数を使い切っていて失敗か別のゲートへ進むものを返す
// （渡す値 → fail | gate）。行き先は定義の on の limit・exhausted と、その unit が使った回数から求める。使った回数の数えは
// 遷移の判定（engine.resolve）と同じ State.LimitExhausted を使う。定義を読めない・使い切っていなければ無い。
func exhaustedOptions(st *runstate.State, u *runstate.Unit, g *runstate.Gate, wf *workflow.Workflow) map[string]string {
	if wf == nil || g.Type != workflow.GateInput {
		return nil
	}
	step := wf.Step(g.Gate)
	if step == nil {
		return nil
	}
	var out map[string]string
	for _, in := range g.Inputs {
		t := step.OnFor(in)
		if t == nil || t.Kind != workflow.TGoto || t.Limit == "" || t.Exhausted == nil || !st.LimitExhausted(u, t.Limit) {
			continue
		}
		var dest string
		switch t.Exhausted.Kind {
		case workflow.TFail:
			dest = exhaustedFail
		case workflow.TGate:
			dest = exhaustedGate
		default:
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[in] = dest
	}
	return out
}

// contractOwnerTextOf は待ちの owner_text を契約の形にする（使い切った選択肢にだけ exhausted を入れる）。無ければ nil。
func contractOwnerTextOf(w waitingView) *contractOwnerText {
	if w.OwnerText == nil {
		return nil
	}
	out := &contractOwnerText{Situation: w.OwnerText.Situation, Options: make(map[string]contractOwnerOption, len(w.OwnerText.Options))}
	for k, o := range w.OwnerText.Options {
		out.Options[k] = contractOwnerOption{Label: o.Label, Effect: o.Effect, Exhausted: w.Exhausted[k]}
	}
	return out
}

// writeContract は JSON を 1 つ出力する。書けなかったときだけ非 0（1）で終わる。
func writeContract(stdout, stderr io.Writer, d contractDoc) int {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "flywheel flow: 契約の JSON を組み立てられない: %v\n", err)
		return ExitFailed
	}
	if _, err := stdout.Write(append(b, '\n')); err != nil {
		_, _ = fmt.Fprintf(stderr, "flywheel flow: 契約の JSON を書けない: %v\n", err)
		return ExitFailed
	}
	return ExitOK
}

// failedDoc は run の状態を読めないときの failed。費用は分からないので null。
func failedDoc(runID *string, why string) contractDoc {
	if why == "" {
		why = "the command failed"
	}
	return contractDoc{ContractVersion: ContractVersion, RunID: runID, State: runstate.StatusFailed, Summary: why, Artifacts: []artifact{}}
}

// contractFromView は run の状態を契約へ写す。note はコマンドが失敗で終わった理由（resume の拒否等）。
// state は run の汎用状態そのもの: コマンドが失敗しても run の状態は変わっていないので、failed にしない。
func contractFromView(v *runView, note string) contractDoc {
	st := v.State
	id := st.RunID
	d := contractDoc{ContractVersion: ContractVersion, RunID: &id, State: st.Status, Artifacts: artifacts(st)}
	cost, unknown := runCost(st)
	d.CostUSD = &cost
	for _, u := range st.Units {
		for k, val := range u.Facts {
			if d.Facts == nil {
				d.Facts = map[string]string{}
			}
			d.Facts[k] = val
		}
	}
	// These facts are from the runtime's version record, never model output.
	if st.NameOrLineage(func(name string) bool { return name == SpecDraftCodexFlow }) {
		delete(d.Facts, "spec_base_sha256")
		delete(d.Facts, "spec_draft_sha256")
		if u := st.Unit(mainUnit); u != nil && u.SpecDraftVersion != nil {
			if d.Facts == nil {
				d.Facts = map[string]string{}
			}
			d.Facts["spec_base_sha256"] = u.SpecDraftVersion.BaseSHA256
			d.Facts["spec_draft_sha256"] = u.SpecDraftVersion.DraftSHA256
		}
	}
	if !runstate.Terminal(st.Status) {
		d.RequestedAction = pickAction(st.RunID, v.Waiting)
	}
	d.Summary = summarize(v, unknown, note)
	flow := st.Workflow.ID
	d.Flow = &flow
	steps := contractSteps(v)
	d.Steps = &steps
	d.Definition = definitionOf(st)
	d.QualityGate = qualityGateOf(st)
	d.LinuxCI = linuxCIOf(st)
	d.PromotionGate = promotionGateOf(st)
	d.Failure = failureOf(st)
	d.Graph = graphOf(v.WF)
	d.RunConditions = runConditionsOf(st)
	return d
}

// startedWorkflow は記録したパスの定義を構文だけ読み、開始時のハッシュと照合して返す。読めない・違う定義なら nil。
func startedWorkflow(path, hash string) *workflow.Workflow {
	if path == "" {
		return nil
	}
	wf, err := workflow.Load(path)
	if err != nil || wf.Hash != hash {
		// 読めない・開始時と違う定義（ハッシュが合わない）からは何も引かない。
		return nil
	}
	return wf
}

// stepKinds は定義のステップ id → 種類。定義が無ければ nil。
func stepKinds(wf *workflow.Workflow) map[string]string {
	if wf == nil {
		return nil
	}
	kinds := make(map[string]string, len(wf.Steps))
	for _, s := range wf.Steps {
		kinds[s.ID] = s.Kind
	}
	return kinds
}

// contractSteps は単位 main の全ラウンドのステップの実行を、始まった記録の通し番号の順に写す。
// cost_usd は、そのステップが終わった記録の「実行の累計へ加えた額」（終わっていない・費用を持たない実行は null）。
func contractSteps(v *runView) []contractStep {
	out := []contractStep{}
	u := v.State.Unit(mainUnit)
	if u == nil {
		return out
	}
	for _, r := range u.Rounds {
		for _, x := range r.Steps {
			cs := contractStep{Engine: x.Engine, ProviderUsage: x.ProviderUsage, CostEstimated: x.CostEstimated, Attempt: x.Attempt, CostUnknown: x.CostUnknown, CostUSD: x.CostUSD, Kind: v.Kinds[x.Step],
				ModelsUsed: []string{}, Seq: x.Seq, StartedAt: x.StartedAt, State: x.Status, Step: x.Step}
			if x.Effort != "" {
				e := x.Effort
				cs.Effort = &e
			}
			if x.Model != "" {
				m := x.Model
				cs.Model = &m
			}
			if len(x.ModelsUsed) > 0 {
				cs.ModelsUsed = append(cs.ModelsUsed, x.ModelsUsed...)
			}
			if x.FinishedAt != "" {
				t := x.FinishedAt
				cs.EndedAt = &t
			}
			if x.Outcome != "" {
				o := x.Outcome
				cs.Outcome = &o
			}
			cs.FindingsCount = findingsCount(x.Output)
			out = append(out, cs)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// findingsCount は、ステップの出力が最上位に配列 findings を持てばその件数を返す（無い・配列でなければ nil）。
// レビューのステップ（self-review）の指摘の数を、ステップの記録に出すためのもの。
func findingsCount(output json.RawMessage) *int {
	if len(output) == 0 {
		return nil
	}
	var o struct {
		Findings *[]json.RawMessage `json:"findings"`
	}
	if json.Unmarshal(output, &o) != nil || o.Findings == nil {
		return nil
	}
	n := len(*o.Findings)
	return &n
}

// summarize は人が読む 1 行の要約。
func summarize(v *runView, unknownCost int, note string) string {
	st := v.State
	s := fmt.Sprintf("workflow %s: %s", st.Workflow.ID, st.Status)
	switch {
	case st.Reason != "":
		s += " (" + st.Reason + ")"
	case st.Status == runstate.StatusWaiting && len(v.Waiting) > 0:
		w := v.Waiting[0]
		s += fmt.Sprintf(" at gate %s (unit %s)", w.Gate, w.Unit)
	case st.Status == runstate.StatusRunning && len(st.Units) > 0 && st.Units[0].SlotWait != nil:
		w := st.Units[0].SlotWait
		s += fmt.Sprintf(" (unit %s queued for slot %s before step %s; up to %d at a time on this machine, waiting since %s)", st.Units[0].Key, w.Slot, w.Step, w.Limit, w.Since)
	case st.Status == runstate.StatusRunning && len(st.Units) > 0 && st.Units[0].CurrentStep != "":
		s += fmt.Sprintf(" (unit %s at step %s)", st.Units[0].Key, st.Units[0].CurrentStep)
	}
	if v.RunnerAlive != nil && !*v.RunnerAlive {
		s += fmt.Sprintf("; the runner (pid %d) is not alive, so nothing is advancing this run until status or resume", st.PID)
	}
	if unknownCost > 0 {
		s += fmt.Sprintf("; cost_usd includes conservative charges for %d launch(es) whose actual cost could not be confirmed, at least the limits granted to them (fail-closed)", unknownCost)
	}
	if note != "" {
		s += "; " + note
	}
	if st.Status == runstate.StatusWaiting && len(v.Waiting) > 0 && v.Waiting[0].Detail != "" {
		s += "; detail: " + v.Waiting[0].Detail
	}
	return s
}

// runCost は run の累計費用（unit の累計の和）と、実費を確定できず保守的に計上した実行の数。
// 付与した上限額以上で計上されているため（fail-closed）、その額のまま出す。
func runCost(st *runstate.State) (float64, int) {
	var cost float64
	unknown := 0
	for _, u := range st.Units {
		if u.Budget != nil {
			cost += u.Budget.SpentUSD
			unknown += u.Budget.UnknownCostCount
		}
	}
	return cost, unknown
}

// artifacts は unit ごとの PR・ブランチ・commit。
func artifacts(st *runstate.State) []artifact {
	out := []artifact{}
	for _, u := range st.Units {
		ws := u.Workspace
		if ws == nil {
			continue
		}
		switch {
		case ws.PRURL != "":
			out = append(out, artifact{Kind: artifactPR, Ref: ws.PRURL})
		case ws.PRNumber > 0:
			out = append(out, artifact{Kind: artifactPR, Ref: "#" + strconv.Itoa(ws.PRNumber)})
		}
		if ws.Branch != "" {
			out = append(out, artifact{Kind: artifactBranch, Ref: ws.Branch})
		}
		// 終わっていない後始末の作業ツリー（失敗・中止で残ったもの）。呼び出し元が引き継ぎと問いに使う。
		if (st.Status == runstate.StatusFailed || st.Status == runstate.StatusCancelled) && ws.WorktreePath != "" && !ws.Released {
			out = append(out, artifact{Kind: artifactOther, Ref: ws.WorktreePath, Role: roleWorktree})
		}
		if sha := commitRef(ws); sha != "" {
			out = append(out, artifact{Kind: artifactCommit, Ref: sha})
		}
		// 統合ブランチ（名前と先頭は一緒に書かれるので、いつも 1 つずつ出る）。role の無い commit の数には数えない。
		if ws.IntegrationBranch != "" && ws.IntegrationHead != "" {
			out = append(out, artifact{Kind: artifactBranch, Ref: ws.IntegrationBranch, Role: roleIntegration},
				artifact{Kind: artifactCommit, Ref: ws.IntegrationHead, Role: roleIntegration})
		}
	}
	return out
}

// commitRef は成果物の commit の識別: 宛先へ入れて終わった run は入れた後のコミット、そうでなければ PR のいまの先頭。
func commitRef(ws *runstate.Workspace) string {
	switch {
	case ws.MergeCommit != "":
		return ws.MergeCommit
	case ws.HeadSHA != "":
		return ws.HeadSHA
	}
	return lastHead(ws.HeadSHAs)
}

// lastHead は最も新しいラウンドで push した head（キーはラウンド番号）。
func lastHead(heads map[string]string) string {
	best, sha := -1, ""
	for k, v := range heads {
		if n, err := strconv.Atoi(k); err == nil && n > best {
			best, sha = n, v
		}
	}
	return sha
}

// gateAction はゲート 1 つを requested_action へ写す。
//
//	input × human（TTY を要求する）  → approve / human   人が端末（flywheel flow approve）から解決する（resolvable_by: terminal）
//	input × parent・any               → answer  / parent  呼び出し元が flywheel flow resume --input で答える
//	observe × human                   → observe / human   人が外部で操作する（例: マージ）。その後 resume で観測し直す
//	observe × parent・any             → observe / parent  外部の状態が変わるのを待つ。resume で観測し直す
//
// answer になるゲートのうち、定義に contract_kind: review と書かれたもの（ゲート名では決めない）は kind を review にする。
// decider・text・解決の仕方は answer と同じ。options は input 型のゲートにだけ、ゲートの inputs を入れる。
// 定義が run_record_basis: true と書いたゲート（answer・review になるものだけ。人あて・observe には書けない）は、requested_action に
// run_record_basis: true を出す。偽のゲートでは欄を出さない。
func gateAction(runID string, w waitingView) *requestedAction {
	title := w.QuestionTitle
	// 詳細や操作案内を付ける前の本文の丸写しも除く。
	if strings.TrimSpace(title) == strings.TrimSpace(w.RequestedAction) {
		title = ""
	}
	decider := contractParent
	if w.Decider == workflow.DeciderHuman {
		decider = contractHuman
	}
	where := fmt.Sprintf("gate %s, unit %s", w.Gate, w.Unit)
	lead := w.RequestedAction
	if detail := strings.TrimSpace(w.Detail); detail != "" && w.RequiresTTY {
		// 人への判断依頼では、当該遷移の報告を先に見せる。引用して、報告内の案と定義の
		// 操作（inputs）の一覧を区別する。報告から選択肢や解き方を決めることはしない。
		detail = strings.ReplaceAll(strings.ReplaceAll(detail, "\r\n", "\n"), "\r", "\n")
		quoted := "> " + strings.ReplaceAll(detail, "\n", "\n> ")
		lead = "判断に必要な報告（報告中の案は実際に選べる操作とは別です）:\n\n" + quoted + "\n\n" + lead
	} else if !w.RequiresTTY && w.Detail != "" {
		// 人への判断依頼でない場合は、従来どおり戻った理由を固定の文の後ろに足す。
		lead += " Detail: " + w.Detail
	}
	switch {
	case w.Type == workflow.GateObserve:
		return &requestedAction{QuestionTitle: title, Kind: actionObserve, Decider: decider, Text: fmt.Sprintf(
			"%s [%s]. Then resume re-checks the state: flywheel flow resume --workspace <workspace> --unit %s %s", lead, where, w.Unit, runID)}
	case w.RequiresTTY:
		return &requestedAction{QuestionTitle: title, Kind: actionApprove, Decider: contractHuman, ResolvableBy: resolvableTerminal, Options: options(w.Inputs), DelegateInputs: options(w.DelegateInputs), GateOpenedAt: delegateOpenedAt(w), Text: fmt.Sprintf(
			"%s\n\n操作の詳細: [%s; choices: %s]. A person resolves it from a terminal: flywheel flow approve --workspace <workspace> --unit %s --input <%s> [--note <text>] %s ; flywheel flow resume does not resolve it",
			lead, where, strings.Join(w.Inputs, "|"), w.Unit, strings.Join(w.Inputs, "|"), runID)}
	}
	kind := actionAnswer
	if w.ContractKind == workflow.ContractKindReview {
		kind = actionReview
	}
	var budget *contractBudget
	runRecordBasis := w.RunRecordBasis
	if b := w.Budget; b != nil {
		budget = &contractBudget{Step: b.Step, SpentUSD: b.SpentUSD, LimitUSD: b.LimitUSD, SuggestedUSD: b.SuggestedUSD,
			RunSpentUSD: b.RunSpentUSD, RunLimitUSD: b.RunLimitUSD, StepCapped: b.StepCapped}
		decider = contractParent
		runRecordBasis = false // 予算の関門は定義のゲートではない（印を持たない）
	}
	act := &requestedAction{QuestionTitle: title, Kind: kind, Decider: decider, Options: options(w.Inputs), RunRecordBasis: runRecordBasis, Budget: budget, Text: fmt.Sprintf(
		"%s [%s; choices: %s]", lead, where, strings.Join(w.Inputs, "|"))}
	if budget == nil {
		// 予算の関門には足さない。owner_text・prior_answers は、定義の関門と処理の中断の関門の入力型の待ちだけ。
		act.OwnerText = contractOwnerTextOf(w)
		act.PriorAnswers = w.PriorAnswers
		act.NoteOptions = w.NoteOptions
	}
	return act
}

// options は requested_action.options の値: ゲートの inputs の写し。空なら nil にして項目を省く。
func options(inputs []string) []string {
	if len(inputs) == 0 {
		return nil
	}
	return append([]string(nil), inputs...)
}

// actionRank は pickAction の順位（小さいほど先に選ぶ）: 人の承認 → 呼び出し元が答えるもの → レビュー → 観測。
var actionRank = map[string]int{actionApprove: 0, actionAnswer: 1, actionReview: 2, actionObserve: 3}

// pickAction は待っているゲートから 1 つを選ぶ（契約の requested_action は 1 つ）。同じ順位なら unit の順。
// ほかにも待っている unit があれば text に数を添える（fan-out の run。現行のフローの unit は 1 つ）。
func pickAction(runID string, ws []waitingView) *requestedAction {
	if len(ws) == 0 {
		return nil
	}
	acts := make([]*requestedAction, len(ws))
	for i, w := range ws {
		acts[i] = gateAction(runID, w)
	}
	order := make([]int, len(ws))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return actionRank[acts[order[a]].Kind] < actionRank[acts[order[b]].Kind] })
	a := acts[order[0]]
	if n := len(ws) - 1; n > 0 {
		a.Text += fmt.Sprintf(" (%d other unit(s) also wait at gates; see flywheel flow status %s)", n, runID)
	}
	return a
}

// delegateOpenedAt は、任せる入力を持つ人あてのゲートの待ちが開いた時刻（持たない待ちは空で、欄ごと出さない）。
func delegateOpenedAt(w waitingView) string {
	if len(w.DelegateInputs) == 0 {
		return ""
	}
	return w.OpenedAt
}
