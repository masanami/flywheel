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
	"slices"
	"strings"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// builtinDisplayNames は内部の名前と違う表示名を持つシステム。
var builtinDisplayNames = map[string]string{"ticket": "標準", "ticket-light": "簡略"}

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
}

// listDoc は flow list --json の出力。
type listDoc struct {
	Flows []listEntry `json:"flows"`
}

type listEntry struct {
	flowIdentity
	OK            bool           `json:"ok"`
	Problems      []checkProblem `json:"problems"`
	ContentSHA256 string         `json:"content_sha256"`
	SHA256        string         `json:"sha256"`
}

// showDoc は flow show --json の出力。
type showDoc struct {
	flowIdentity
	ContentSHA256 string      `json:"content_sha256"`
	SHA256        string      `json:"sha256"`
	Check         showCheck   `json:"check"`
	Limits        []showLimit `json:"limits"`
	Steps         []showStep  `json:"steps"`
}

type showCheck struct {
	OK       bool           `json:"ok"`
	Problems []checkProblem `json:"problems"`
}

type showLimit struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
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
}

type showPrompt struct {
	Path   string `json:"path"`
	File   string `json:"file"`
	Origin string `json:"origin"`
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
	ToKind    string      `json:"to_kind"`
	To        string      `json:"to"`
	Reason    string      `json:"reason"`
	Limit     *showLimit  `json:"limit"`
	Retry     int         `json:"retry"`
	Exhausted *showTarget `json:"exhausted"`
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
	names = append(names, embeddedNames()...)
	slices.Sort(names)
	doc := listDoc{Flows: []listEntry{}}
	for _, name := range slices.Compact(names) {
		d, err := r.load(name)
		if err != nil {
			logf(env.Stderr, "flywheel flow: %v\n", err)
			return ExitFailed
		}
		e := listEntry{flowIdentity: r.identityOf(d), OK: d.ok(), Problems: r.problems(d.Problems)}
		if d.ok() {
			e.Description, e.ContentSHA256, e.SHA256 = d.WF.Description, d.ContentSHA256, d.SHA256
		}
		d.cleanup()
		doc.Flows = append(doc.Flows, e)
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
	doc := showDoc{flowIdentity: r.identityOf(d), Limits: []showLimit{}, Steps: []showStep{}}
	if d.ok() {
		doc.ContentSHA256, doc.SHA256 = d.ContentSHA256, d.SHA256
	}
	problems := d.Problems
	// ステップは検査の結果に依らず、元の定義の構文だけを読んで返す。
	wf, parseProblems := r.parseSource(d)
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
			doc.Limits = append(doc.Limits, showLimit{Name: l.Name, Value: l.Value})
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

func (r *flowReader) identityOf(d *definition) flowIdentity {
	return flowIdentity{Name: d.Name, DisplayName: d.DisplayName, Source: d.Source, Kind: d.Kind, Layout: d.Layout, Path: d.Path,
		DerivedFrom: d.DerivedFrom, Lineage: d.Lineage, UpstreamNewer: upstreamNewerSource(d, r.builtinDir, r.plugin.ScriptsDir, r.env.PrimaryEngine, r.pluginErr == nil) != ""}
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

// load は名前の定義を flow check と同じ検査にかける。検査できなかった理由は定義の Problems に入れる。
// 返す誤りは errNoDefinition だけ。
func (r *flowReader) load(name string) (*definition, error) {
	ws := r.env.Workspace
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
func (r *flowReader) problems(ps workflow.Problems) []checkProblem {
	out := []checkProblem{}
	prefix := r.builtinDir + string(filepath.Separator)
	for _, p := range ps {
		out = append(out, checkProblem{File: strings.TrimPrefix(p.File, prefix), Line: p.Line, Message: strings.ReplaceAll(p.Msg, prefix, "")})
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
	out := showStep{ID: s.ID, Kind: s.Kind, Description: s.Description, Transitions: []showTransition{}}
	if s.Kind == "llm" {
		out.Engine = s.Provider()
		if s.Prompt != "" {
			out.Prompt = r.prompt(d, s.Prompt)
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

func targetOf(wf *workflow.Workflow, t *workflow.Transition) showTarget {
	out := showTarget{ToKind: string(t.Kind), To: t.Target, Reason: t.Reason, Retry: t.Retry}
	if t.Limit != "" && t.Limit != workflow.BudgetLimit { // 予算の上限は出さない
		out.Limit = &showLimit{Name: t.Limit}
		if l := wf.Limit(t.Limit); l != nil { // 宣言の無い上限は検査の誤りで、値は 0
			out.Limit.Value = l.Value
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
	p := &showPrompt{Path: ref, Origin: found.origin, File: found.file}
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
	if r.pluginErr != nil || plugin != workflow.AgentPlugin {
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
