package flow

// 読み取りの口（flywheel flow list・flow show）。出力は JSON だけ。
//
// 読むだけで、ワークスペースの下には何も作らず変えない。検査に使うシステムの資材の展開と、ワークスペースの定義の写しは
// 一時の場所に作り、終わりに消す（flow start・flow check が使う .flywheel/flow/ は触らない）。
// 例外はシステムの指示文で、flow show が返すファイルは終わった後も読める必要があるので、利用者のキャッシュの置き場へ書き出す
// （builtin_cache.go）。
//
// 検査は flow check と同じ。フローの名前は字面のまま扱い、主の AI によるシステムの読み替えをしない。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// builtinDisplayNames は内部の名前と違う表示名を持つシステム。
var builtinDisplayNames = map[string]string{"impl": "標準", "impl-heavy": "重い"}

// builtinDisplayName はシステムの表示名。
func builtinDisplayName(name string) string {
	if n := builtinDisplayNames[name]; n != "" {
		return n
	}
	return name
}

// flowIdentity は flow list の各件と flow show に共通の欄。
type flowIdentity struct {
	Name        string       `json:"name"`
	DisplayName string       `json:"display_name"`
	Source      string       `json:"source"`
	Kind        string       `json:"kind"`
	Layout      string       `json:"layout"`
	Path        string       `json:"path"`
	Description string       `json:"description"`
	DerivedFrom *derivedFrom `json:"derived_from"`
	Lineage     string       `json:"lineage"`
	// UpstreamNewer は、派生元より新しい標準が出ているか（upstream_newer.go）。知らせないものは false。
	UpstreamNewer bool `json:"upstream_newer"`
	// Purpose は用途（PurposeImplement・PurposePromote・PurposeSpecDraft）。系統が組み込みの表に無ければ null。
	Purpose *string `json:"purpose"`
	// Engine は対象の AI（claude・codex）。llm ステップが無い・定義を読めなければ null。
	Engine *string `json:"engine"`
	// Version は、システム（組み込み）のフローが、どの版の flywheel のものか（動いているバイナリの版）。カスタムのフロー・版を
	// 取れないときは null（複製した時点の版は derived_from.flywheel_version にある）。
	Version *string `json:"version"`
}

// listDoc は flow list --json の出力。
type listDoc struct {
	Flows []listEntry `json:"flows"`
}

type listEntry struct {
	flowIdentity
	OK       bool          `json:"ok"`
	Problems []readProblem `json:"problems"`
	// ProblemCount は検査の誤りの件数。検査を行えなかったとき（UncheckedReason がある）は null（理由は誤りの件数に数えない）。
	ProblemCount *int `json:"problem_count"`
	// UncheckedReason は検査を行えなかった理由（行えたなら null）。
	UncheckedReason *string `json:"unchecked_reason"`
	// Readable は定義の構文を読めたか。false なら、ステップも用途の判定に使う AI も読めない。
	Readable      bool   `json:"readable"`
	ContentSHA256 string `json:"content_sha256"`
	SHA256        string `json:"sha256"`
	// SystemDisplayName は、同じ名前のシステム（組み込み）のフローの表示名。システムのフローと、システムを置き換える
	// ワークスペースの定義だけが持ち、ほかは null（置き換えている定義の行でも、置き換えられているシステムの名前を引ける）。
	SystemDisplayName *string `json:"system_display_name"`
	// DerivedState は派生元の記録（derived_from）が指すフローの、いまの状態。記録が無ければ null。found＝あって構文を読める、
	// unreadable＝あるが構文を読めない、not_found＝いまは無い（消された・名前が変わった）。
	DerivedState *string `json:"derived_state"`
	// DerivedChanged は、派生元が複製の後に変わったか（記録のハッシュ derived_from.content_sha256 といまの派生元の content_sha256 の比較）。
	// 記録にハッシュが無い・いまの派生元の content_sha256 を取れない（無い・検査を通らない）ときは null。
	DerivedChanged *bool `json:"derived_changed"`
	// Diff は派生元との差。派生元の記録が無い、またはこの定義自身の構文を読めないときは null。
	Diff *listDiff `json:"diff"`
	// RunsAs は、この名前で始めるときに実際に動く定義の内部の名前。ワークスペースに同じ名前の定義があればその名前、無ければ
	// 主の AI に合わせて読み替えた組み込みの名前（主の AI が codex のときの組み込みなど。読み替え先が組み込みに無ければ自分の名前）。
	// 一覧の名前は字面のままで、読み替えは flow start・flow check と同じ規則（builtinForEngine）。
	RunsAs string `json:"runs_as"`
	// RenamedFrom は、この行のフローへ読み替わる古い名前の一覧（昇順。無ければ []）。読み替えの表（names.go）の写しで、
	// ワークスペースに同じ名前の定義がある古い名前は含まない（その名前は自分の行を持つ）。core は表を持たず、これで古い名前と
	// いまの名前の対応を知る。
	RenamedFrom []string `json:"renamed_from"`
}

// showDoc は flow show --json の出力。
type showDoc struct {
	flowIdentity
	ContentSHA256 string      `json:"content_sha256"`
	SHA256        string      `json:"sha256"`
	Check         showCheck   `json:"check"`
	Limits        []showLimit `json:"limits"`
	Steps         []showStep  `json:"steps"`
	// DefinitionVersion は、フォルダーの形のワークスペースの定義のバージョン（flow.yaml と prompts/ の全ファイルの中身から作るハッシュ）。
	// 検査を通らなくても返し、手で変えると変わる。保存（flow save）へ読んだバージョンとして渡す。ほかの定義（1 ファイル・システム）は null。
	DefinitionVersion *string `json:"definition_version"`
	// Skills はフォルダーの形のワークスペースの定義の skills/ にある、実物のフォルダーを持つスキル（名前の昇順。無ければ []）。
	Skills []showSkill `json:"skills"`
}

// noSkillRecord は、flow.json に記録の無いスキル（手で置いたもの）のコピー元の欄の値。
const noSkillRecord = "記録なし"

// showSkill はフローが持つスキル 1 つ。Source は記録したコピー元（記録が無ければ「記録なし」）、ImportedAt は取り込んだ時刻（記録が無ければ null）、
// Used はいずれかのステップが使うか。
type showSkill struct {
	Name       string  `json:"name"`
	Source     string  `json:"source"`
	ImportedAt *string `json:"imported_at"`
	Used       bool    `json:"used"`
}

type showCheck struct {
	OK       bool          `json:"ok"`
	Problems []readProblem `json:"problems"`
}

// readProblem は検査の誤り。行が無い誤りは line が null（ファイルだけ）。
type readProblem struct {
	File    string `json:"file"`
	Line    *int   `json:"line"`
	Message string `json:"message"`
}

type showLimit struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	// UsedBy は、この上限を遷移が数えるステップの名前（定義の順）。直すと、これら全部に効く。
	UsedBy []string `json:"used_by"`
}

// showLimitRef は遷移が指す上限。値は、定義が上限を宣言していなければ null（宣言が無いのは検査の誤り）。
type showLimitRef struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
}

type showStep struct {
	ID          string           `json:"id"`
	Kind        string           `json:"kind"`
	Description string           `json:"description"`
	Engine      string           `json:"engine"`
	Prompt      *showPrompt      `json:"prompt"`
	Agent       *showAgent       `json:"agent"`
	SelectValue string           `json:"select_value"`
	Transitions []showTransition `json:"transitions"`

	// 以下は定義に書いてあるときだけ値を持ち、書いていなければ null。
	// BudgetUSD はステップの予算の上限（USD）、Timeout は時間の上限（Go の時間の書き方。例: 30m0s）、TimeoutSeconds は同じ値の秒数。
	BudgetUSD      *float64 `json:"budget_usd"`
	Timeout        *string  `json:"timeout"`
	TimeoutSeconds *float64 `json:"timeout_seconds"`
	// ContractKind は gate の contract_kind（review）、Observe は gate の observe（例: pr-state）、Run は command の run
	// （例: quality-gate）、AllowPRMerge は llm の allow_pr_merge。外せない線を見分ける材料で、ステップの種類（kind）と合わせて使う。
	ContractKind *string `json:"contract_kind"`
	Observe      *string `json:"observe"`
	Run          *string `json:"run"`
	AllowPRMerge *bool   `json:"allow_pr_merge"`
	// Subagents はステップの agent: と、入力（with）の文字列に書いた claude-harness:<名前> のサブエージェント（重ねない。agent: が先）。
	Subagents []showSubagent `json:"subagents"`
	// Skills はステップが指すスキルの名前（定義に書いた順。無ければ []）。
	Skills []string `json:"skills"`
}

// showSubagent はステップが使うサブエージェント 1 つ。
type showSubagent struct {
	// Name は claude-harness:<名前>。Via は agent（agent: に書いた）か with（入力に書いた）、WithKey は後者の入力の名前（agent なら null）。
	Name    string  `json:"name"`
	Via     string  `json:"via"`
	WithKey *string `json:"with_key"`
	// File はプラグインの定義の絶対パス（見つからなければ null）。CopyFile はフォルダーの形の定義の agents/ にある控えの絶対パス
	// （控えが無ければ null）。
	File     *string `json:"file"`
	CopyFile *string `json:"copy_file"`
}

type showPrompt struct {
	Path   string `json:"path"`
	File   string `json:"file"`
	Origin string `json:"origin"`
	// Text は指示文の全文（読めなければ null）。
	Text *string `json:"text"`
	// UsedBy は、同じ指示文のファイルを指すこのフローのステップの名前（定義の順。このステップを含む）。直すと、これら全部に効く。
	UsedBy []string `json:"used_by"`
}

type showAgent struct {
	Name string `json:"name"`
	File string `json:"file"`
}

type showTransition struct {
	Outcome string `json:"outcome"`
	showTarget
}

// showTarget は遷移の行き先。exhausted（上限が尽きたときの行き先）も同じ形。
type showTarget struct {
	ToKind    string        `json:"to_kind"`
	To        string        `json:"to"`
	Reason    string        `json:"reason"`
	Limit     *showLimitRef `json:"limit"`
	Retry     int           `json:"retry"`
	Exhausted *showTarget   `json:"exhausted"`
}

// List はシステムとワークスペースのフローの一覧を、内部の名前の昇順に 1 つの名前につき 1 件、JSON で標準出力へ出す。
// 検査を通らない定義があっても、JSON を出せれば 0。ワークスペースを読めなければ、何も出さずに 0 でない終了コード。
func List(env Env) int {
	env = env.withDefaults()
	r, err := newFlowReader(env)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	defer r.close()
	names, err := workspaceNames(env.Workspace)
	if err != nil {
		logf(env.Stderr, "flywheel flow: ワークスペースの定義を読めない: %v\n", err)
		return ExitFailed
	}
	embedded := embeddedNames()
	names = append(names, embedded...)
	slices.Sort(names)
	// 派生元の記録を引くので、全部を読んでから派生元の欄を作る（読んだ定義の写しは、その場で消す）。
	var items []*listedFlow
	byName := map[string]*listedFlow{}
	for _, name := range slices.Compact(names) {
		d, err := r.load(name)
		if err != nil {
			logf(env.Stderr, "flywheel flow: %v\n", err)
			return ExitFailed
		}
		wf, _ := r.parseSource(d)
		e := listEntry{flowIdentity: r.identityOf(d, wf, env.Version), OK: d.ok(), Problems: r.problems(d.Problems), Readable: wf != nil}
		e.RunsAs = r.runsAs(name)
		e.RenamedFrom = r.renamedFrom(name)
		if slices.Contains(embedded, name) {
			e.SystemDisplayName = nonEmpty(builtinDisplayName(name))
		}
		if d.UncheckedReason != "" {
			why := d.UncheckedReason
			e.UncheckedReason = &why
		} else {
			n := len(d.Problems)
			e.ProblemCount = &n
		}
		if d.ok() {
			e.Description, e.ContentSHA256, e.SHA256 = d.WF.Description, d.ContentSHA256, d.SHA256
		}
		d.cleanup()
		it := &listedFlow{entry: e, d: d, wf: wf}
		items = append(items, it)
		byName[name] = it
	}
	doc := listDoc{Flows: []listEntry{}}
	for _, it := range items {
		r.describeDerived(it, byName)
		doc.Flows = append(doc.Flows, it.entry)
	}
	return writeReadDoc(env, doc)
}

// Show はフロー 1 つの中身（ステップ・行き先・上限・指示文の場所・検査の結果）を JSON で標準出力へ出す。
// 検査を通らなくても、JSON を出せれば 0（構文が読めればステップも返す）。名前がワークスペースにもシステムにも無い・
// 名前の規則に合わないときは、何も出さずに 0 でない終了コード。
func Show(env Env, name string) int {
	env = env.withDefaults()
	if !flowName.MatchString(name) {
		logf(env.Stderr, "flywheel flow: フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）\n", name)
		return ExitFailed
	}
	// 置き場を読めないことを、定義が無いことと取り違えない。
	if _, err := workspaceNames(env.Workspace); err != nil {
		logf(env.Stderr, "flywheel flow: ワークスペースの定義を読めない: %v\n", err)
		return ExitFailed
	}
	r, err := newFlowReader(env)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	defer r.close()
	d, err := r.load(name)
	if errors.Is(err, errNoDefinition) {
		logf(env.Stderr, "flywheel flow: フロー %q はワークスペース（%s）にもシステムにも無い\n", name, FlowsDir(env.Workspace))
		return ExitFailed
	}
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	defer d.cleanup()
	// ステップは検査の結果に依らず、元の定義の構文だけを読んで返す。
	wf, parseProblems := r.parseSource(d)
	doc := showDoc{flowIdentity: r.identityOf(d, wf, env.Version), Limits: []showLimit{}, Steps: []showStep{}, Skills: []showSkill{}}
	if d.ok() {
		doc.ContentSHA256, doc.SHA256 = d.ContentSHA256, d.SHA256
	}
	if d.Source == runstate.DefinitionWorkspace && d.Layout == layoutFolder {
		v, err := folderVersion(filepath.Dir(d.Path))
		if err != nil {
			logf(env.Stderr, "flywheel flow: バージョンを作れないので、definition_version は null にする: %v\n", err)
		} else {
			doc.DefinitionVersion = &v
		}
	}
	if d.Source == runstate.DefinitionWorkspace && d.Layout == layoutFolder {
		doc.Skills = showSkills(filepath.Dir(d.Path), d.SkillRecords, wf)
	}
	problems := d.Problems
	for _, p := range parseProblems {
		if !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
	}
	if wf != nil {
		doc.Description = wf.Description
		for _, l := range wf.Limits {
			if l.Name == workflow.BudgetLimit { // 予算の上限は出さない
				continue
			}
			doc.Limits = append(doc.Limits, showLimit{Name: l.Name, Value: l.Value, UsedBy: limitUsers(wf, l.Name)})
		}
		for _, s := range wf.Steps {
			doc.Steps = append(doc.Steps, r.step(d, wf, s))
		}
	}
	doc.Check = showCheck{OK: d.ok(), Problems: r.problems(problems)}
	return writeReadDoc(env, doc)
}

func writeReadDoc(env Env, doc any) int {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	if _, err := fmt.Fprintf(env.Stdout, "%s\n", b); err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	return ExitOK
}

// identityOf は定義の共通の欄。wf は元の定義の構文（読めなければ nil。対象の AI を決める）。version は動いている flywheel の版
// （システムのフローの version になる）。
func (r *flowReader) identityOf(d *definition, wf *workflow.Workflow, version string) flowIdentity {
	var v *string
	if d.Source == runstate.DefinitionBuiltin {
		v = nonEmpty(version)
	}
	return flowIdentity{Version: v, Name: d.Name, DisplayName: d.DisplayName, Source: d.Source, Kind: d.Kind, Layout: d.Layout, Path: d.Path,
		DerivedFrom: d.DerivedFrom, Lineage: d.Lineage, Purpose: purposeOf(d.Lineage), Engine: engineOf(wf),
		UpstreamNewer: upstreamNewerSource(d, r.builtinDir, r.plugin.ScriptsDir, r.env.PrimaryEngine, r.pluginErr == nil) != ""}
}

// flowReader は読み取りの 1 回分。
type flowReader struct {
	env Env
	// tmp は検査のための一時の場所（システムの資材の展開と、定義の写し）。builtinDir はその中のシステムの定義の置き場。
	tmp, builtinDir string
	plugin          Plugin
	// pluginErr はプラグインを解決できなかった理由（解決できれば nil）。解決できないと、どの定義も検査を通らない扱いにする。
	pluginErr error
}

func newFlowReader(env Env) (*flowReader, error) {
	tmp, err := os.MkdirTemp("", "flywheel-flow-read-")
	if err != nil {
		return nil, err
	}
	layout, err := assets.Ensure(assets.FS, filepath.Join(tmp, "runtime"))
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	r := &flowReader{env: env, tmp: tmp, builtinDir: layout.WorkflowDir}
	r.plugin, r.pluginErr = ResolvePlugin(env.Getenv, env.LookPath)
	return r, nil
}

func (r *flowReader) close() { _ = os.RemoveAll(r.tmp) }

// renamedFrom は name へ読み替わる古い名前（ListEntry.RenamedFrom）。ワークスペースに同じ名前の定義がある古い名前は除く。
func (r *flowReader) renamedFrom(name string) []string {
	out := []string{}
	for _, old := range renamedFromNames(name) {
		if !hasWorkspaceDefinition(r.env.Workspace, old) {
			out = append(out, old)
		}
	}
	return out
}

// runsAs は name で始めるときに実際に動く定義の名前（ListEntry.RunsAs）。
func (r *flowReader) runsAs(name string) string {
	if hasWorkspaceDefinition(r.env.Workspace, name) {
		return name
	}
	if selected, err := builtinForEngine(name, r.env.PrimaryEngine); err == nil && hasBuiltin(r.builtinDir, selected) {
		return selected
	}
	return name
}

// load は名前の定義を flow check と同じ検査にかける。検査できなかった理由は定義の Problems に入れる。
// 返す誤りは errNoDefinition だけ。
func (r *flowReader) load(name string) (*definition, error) {
	ws := r.env.Workspace
	if !hasWorkspaceDefinition(ws, name) {
		name = currentBuiltinName(name) // 古い名前は、いまの名前のシステムを読む
	}
	if !hasWorkspaceDefinition(ws, name) && !hasBuiltin(r.builtinDir, name) {
		return nil, errNoDefinition
	}
	if r.pluginErr != nil {
		return r.unchecked(name, fmt.Sprintf("定義を検査できない（検査はプラグインのスクリプトとエージェントの実在も確かめる）: %v", r.pluginErr)), nil
	}
	provider := r.env.PrimaryEngine
	// flow check が主の AI の版へ読み替えるシステムは、字面の定義を読み替えずに検査する。
	if selected, err := builtinForEngine(name, provider); err == nil && selected != name && !hasWorkspaceDefinition(ws, name) {
		provider = ""
	}
	d, err := resolveDefinitionForEngine(ws, name, r.builtinDir, r.plugin.ScriptsDir, r.tmp, provider)
	if err != nil {
		return r.unchecked(name, fmt.Sprintf("検査できない: %v", err)), nil
	}
	r.describe(d)
	return d, nil
}

// unchecked は検査していない定義を、理由を誤りにして返す。
func (r *flowReader) unchecked(name, why string) *definition {
	d := &definition{Name: name, Source: runstate.DefinitionBuiltin, Kind: kindBuiltin, Layout: layoutBuiltin, DisplayName: name, Lineage: name}
	if file, folder := workspaceDefinitionPaths(r.env.Workspace, name); file != "" || folder != "" {
		d.Source, d.Kind, d.Layout, d.Path = runstate.DefinitionWorkspace, kindNew, layoutFile, file
		if file == "" {
			d.Layout, d.Path = layoutFolder, folder
		}
		if hasBuiltin(r.builtinDir, name) {
			d.Kind = kindReplace
		}
	}
	d.Problems = workflow.Problems{{File: d.Path, Msg: why}}
	d.UncheckedReason = why
	r.describe(d)
	return d
}

// describe は表示名・派生元・系統の名前を、検査の結果に依らず入れる。
func (r *flowReader) describe(d *definition) {
	if d.Source == runstate.DefinitionBuiltin {
		d.DisplayName = builtinDisplayName(d.Name)
		return
	}
	describeWorkspaceFolder(d, r.env.Workspace) // 誤りは検査が返す
}

// problems は検査の誤りを出力の形にする。システムのファイルを指す誤りは、システムの中の相対パスにする
// （検査に使う一時の場所は、終わりに消える）。
func (r *flowReader) problems(ps workflow.Problems) []readProblem {
	out := []readProblem{}
	prefix := r.builtinDir + string(filepath.Separator)
	for _, p := range ps {
		rp := readProblem{File: strings.TrimPrefix(p.File, prefix), Message: strings.ReplaceAll(p.Msg, prefix, "")}
		if p.Line > 0 {
			line := p.Line
			rp.Line = &line
		}
		out = append(out, rp)
	}
	return out
}

// parseSource は定義の元の YAML を構文だけ読む。ワークスペースの定義は、シンボリックリンクをたどらずに読む。
func (r *flowReader) parseSource(d *definition) (*workflow.Workflow, workflow.Problems) {
	path := d.Path
	var data []byte
	if d.Source == runstate.DefinitionBuiltin {
		path = filepath.Join(r.builtinDir, d.Name+".yaml")
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, asProblems(path, err)
		}
		data = b
	} else {
		base := filepath.Join(r.env.Workspace, ".flywheel")
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return nil, asProblems(path, err)
		}
		b, found, problem := readWorkspaceFile(base, rel)
		if problem != nil {
			return nil, workflow.Problems{*problem}
		}
		if !found {
			return nil, workflow.Problems{{File: path, Msg: "読めない"}}
		}
		data = b
	}
	wf, err := workflow.Parse(path, data)
	if err != nil {
		return nil, asProblems(path, err)
	}
	return wf, nil
}

func (r *flowReader) step(d *definition, wf *workflow.Workflow, s *workflow.Step) showStep {
	out := showStep{ID: s.ID, Kind: s.Kind, Description: s.Description, Transitions: []showTransition{}, Subagents: r.subagents(d, s), Skills: []string{}}
	if s.Kind == "llm" {
		out.Skills = append(out.Skills, s.Skills...)
	}
	if s.BudgetUSD > 0 {
		v := s.BudgetUSD
		out.BudgetUSD = &v
	}
	if s.Timeout > 0 {
		t, secs := s.Timeout.String(), s.Timeout.Seconds()
		out.Timeout, out.TimeoutSeconds = &t, &secs
	}
	out.ContractKind, out.Observe, out.Run = nonEmpty(s.ContractKind), nonEmpty(s.Observe), nonEmpty(s.Run)
	if s.Kind == "llm" && s.AllowPRMergeSet {
		v := s.AllowPRMerge
		out.AllowPRMerge = &v
	}
	if s.Kind == "llm" {
		out.Engine = s.Provider()
		if s.Prompt != "" {
			out.Prompt = r.prompt(d, s.Prompt)
			out.Prompt.UsedBy = promptUsers(wf, s.Prompt)
		}
		if s.Agent != "" {
			out.Agent = &showAgent{Name: s.Agent, File: r.agentFile(s.Agent)}
		}
	}
	if s.Kind == "select" && s.Value != nil {
		out.SelectValue = s.Value.Raw
	}
	for _, on := range s.On {
		out.Transitions = append(out.Transitions, showTransition{Outcome: on.Outcome, showTarget: targetOf(wf, on.T)})
	}
	return out
}

// agentNameRe はサブエージェントの名前（claude-harness:<名前> の <名前>）の規則（agent: の値と同じ）。入力（with）の文字列から
// 取った名前にも当て、合わなければ定義のファイルを探さない（agents/ の外のパスを指させない）。
var agentNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// nonEmpty は空文字なら nil（定義に書いていない）を返す。
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// subagents はステップが使う claude-harness:<名前> のサブエージェント。agent: が先で、入力（with）の文字列に書いたものが続く
// （カンマ区切りで複数書ける。同じ名前は重ねない）。
func (r *flowReader) subagents(d *definition, s *workflow.Step) []showSubagent {
	out := []showSubagent{}
	seen := map[string]bool{}
	add := func(name, via string, withKey *string) {
		if seen[name] {
			return
		}
		seen[name] = true
		sub := showSubagent{Name: name, Via: via, WithKey: withKey, File: nonEmpty(r.agentFile(name))}
		if via == "agent" {
			sub.CopyFile = nonEmpty(r.agentCopyFile(d, name))
		}
		out = append(out, sub)
	}
	if s.Agent != "" {
		add(s.Agent, "agent", nil)
	}
	for _, b := range s.With {
		lit, ok := b.Value.Literal.(string)
		if !ok {
			continue
		}
		for _, part := range strings.Split(lit, ",") {
			if part = strings.TrimSpace(part); strings.HasPrefix(part, workflow.AgentPlugin+":") && len(part) > len(workflow.AgentPlugin)+1 {
				key := b.Name
				add(part, "with", &key)
			}
		}
	}
	return out
}

// agentCopyFile はフォルダーの形の定義の agents/ にある、サブエージェントの定義の控えの絶対パス。控えが無ければ空。
func (r *flowReader) agentCopyFile(d *definition, agent string) string {
	if d.Layout != layoutFolder {
		return ""
	}
	_, name, _ := strings.Cut(agent, ":")
	if !agentNameRe.MatchString(name) {
		return ""
	}
	p, err := filepath.Abs(filepath.Join(filepath.Dir(d.Path), agentCopiesDir, name+".md"))
	if err != nil {
		return ""
	}
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return p
}

// promptUsers は、ref と同じ指示文のファイル（パスの正規形が同じ）を指す llm のステップの名前（定義の順）。
func promptUsers(wf *workflow.Workflow, ref string) []string {
	users := []string{}
	for _, s := range wf.Steps {
		if s.Kind == "llm" && s.Prompt != "" && filepath.Clean(s.Prompt) == filepath.Clean(ref) {
			users = append(users, s.ID)
		}
	}
	return users
}

// limitUsers は、遷移が limit: で name の上限を数えるステップの名前（定義の順）。
func limitUsers(wf *workflow.Workflow, name string) []string {
	users := []string{}
	for _, s := range wf.Steps {
		for _, on := range s.On {
			if on.T != nil && on.T.Limit == name {
				users = append(users, s.ID)
				break
			}
		}
	}
	return users
}

func targetOf(wf *workflow.Workflow, t *workflow.Transition) showTarget {
	out := showTarget{ToKind: string(t.Kind), To: t.Target, Reason: t.Reason, Retry: t.Retry}
	if t.Limit != "" && t.Limit != workflow.BudgetLimit { // 予算の上限は出さない
		out.Limit = &showLimitRef{Name: t.Limit}
		if l := wf.Limit(t.Limit); l != nil { // 宣言の無い上限は検査の誤りで、値は null
			v := l.Value
			out.Limit.Value = &v
		}
	}
	if t.Exhausted != nil {
		e := targetOf(wf, t.Exhausted)
		out.Exhausted = &e
	}
	return out
}

// prompt は指示文を、実行の写しを作るときと同じ順（locatePrompt）で探す。見つからない・用意できないときは File は空。
// システムの指示文は、終わった後も読める写しのパスを返す。
func (r *flowReader) prompt(d *definition, ref string) *showPrompt {
	promptsBase := FlowsDir(r.env.Workspace)
	if d.Layout == layoutFolder {
		promptsBase = filepath.Dir(d.Path)
	}
	found := locatePrompt(d.Layout, promptsBase, r.builtinDir, ref)
	p := &showPrompt{Path: ref, Origin: found.origin, File: found.file, UsedBy: []string{}}
	if found.file != "" {
		text := string(found.data)
		p.Text = &text
	}
	if found.origin != originBuiltin || found.file == "" {
		return p
	}
	file, err := cacheBuiltinPrompt(r.env, found.rel, found.data)
	if err != nil {
		logf(r.env.Stderr, "flywheel flow: システムの指示文 %s を書き出せないので、file は空にする: %v\n", ref, err)
	}
	p.File = file
	return p
}

// agentFile は agent（claude-harness:<名前>）が指すプラグインの定義の絶対パス。実行に使うもので、フォルダーの agents/ は
// 見ない。プラグインを解決できない・定義が無いときは空。
func (r *flowReader) agentFile(agent string) string {
	plugin, name, _ := strings.Cut(agent, ":")
	if r.pluginErr != nil || plugin != workflow.AgentPlugin || !agentNameRe.MatchString(name) {
		return ""
	}
	p, err := filepath.Abs(filepath.Join(r.plugin.AgentsDir, name+".md"))
	if err != nil {
		return ""
	}
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return p
}

// showSkills はフローのフォルダー dir の skills/ の、実物のフォルダーを持つスキルを名前の昇順で返す（記録だけが残り、フォルダーの無いものは出さない）。
// 記録の無いスキルは、コピー元を「記録なし」・取り込んだ時刻を null にする。wf が nil（構文を読めない）なら、どれも used は false。
func showSkills(dir string, records map[string]skillRecord, wf *workflow.Workflow) []showSkill {
	out := []showSkill{}
	root := filepath.Join(dir, workspaceSkillsDir)
	if fi, err := os.Lstat(root); err != nil || !fi.IsDir() {
		return out // 無い・シンボリックリンク・ディレクトリでない
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	used := map[string]bool{}
	if wf != nil {
		for _, s := range wf.Steps {
			if s.Kind == "llm" {
				for _, n := range s.Skills {
					used[n] = true
				}
			}
		}
	}
	for _, e := range entries { // ReadDir は名前の昇順
		if !e.IsDir() || skillExcluded[e.Name()] {
			continue
		}
		sk := showSkill{Name: e.Name(), Source: noSkillRecord, Used: used[e.Name()]}
		if rec, ok := records[e.Name()]; ok {
			sk.Source = rec.Source
			if rec.ImportedAt != "" {
				t := rec.ImportedAt
				sk.ImportedAt = &t
			}
		}
		out = append(out, sk)
	}
	return out
}
