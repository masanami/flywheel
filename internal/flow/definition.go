package flow

// ワークスペースの定義の探し方・検査・実行のフォルダへの写し。置き方は 2 つで、同じ名前に両方あれば検査の誤り
// （どちらで動くかを黙って選ばない）。
//
//   - ファイルの形: <ws>/.flywheel/flows/<名前>.yaml。指示文は共有の置き場（<ws>/.flywheel/flows/prompts/）に置いたものを
//     先に、無ければシステムのものを使う。
//   - フォルダーの形: <ws>/.flywheel/flows/<名前>/flow.yaml。指示文は <名前>/prompts/ のものだけを使い、共有の置き場へも
//     システムへも落ちない（複製と元が同じ指示文のファイルを指さないため）。表示名と派生元は <名前>/flow.json（flowmeta.go）。
//     <名前>/origin/ は控えで、読まない・写さない。<名前>/agents/ は @名前 が指す定義として使い、写しの agents/ へ写す。
//
// サブエージェントの定義（@名前 が指す agents/<名前>.md）は、ファイルの形は共有の .flywheel/flows/agents/ を先に、無ければシステムの
// agents/、フォルダーの形は <名前>/agents/ だけ（locateAgent）。指示文と同じく、実行の写し（definition/agents/）へ写す（stageAgents）。
//
// ワークスペースの定義は、定義の YAML（写しの中では <名前>.yaml）と、定義が指す指示文と、システムの出力の型（schemas/）・
// システムのスクリプト（scripts/）と、定義が指す利用者のスクリプト（scripts/ の下へ、置き場からの相対パスのまま）を
// 1 つのディレクトリ（写し）に並べ、システムと同じ読み込みと検査（workflow.LoadWithOverrides。上書きは重ねない）にかける。
// 利用者のスクリプトの置き場は、ファイルの形が共有の <ws>/.flywheel/flows/scripts/、フォルダーの形が <名前>/scripts/ だけ
// （共有へは落ちない。user_scripts.go）。出力の型（schemas/）はワークスペースに置けない。
// 検査を通った写しは、そのまま実行のフォルダの definition/ へ移し、実行はその写しを定義の場所として進む。
// システムの定義は、システムの指示文だけを使う（ワークスペースの prompts/ を見ない）。

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 定義の種別（check の kind）。
const (
	kindReplace = "replace" // システムと同じ名前のワークスペースの定義（システムを置き換える）
	kindNew     = "new"     // システムに無い名前のワークスペースの定義
	kindBuiltin = "builtin" // システムの定義
)

// 定義の置き方（definition.Layout と flow.json の derived_from.layout）。
const (
	layoutBuiltin = "builtin"
	layoutFile    = "file"
	layoutFolder  = "folder"
)

// folderDefinitionFile はフォルダーの形の定義のファイルの名前。
const folderDefinitionFile = "flow.yaml"

// ワークスペースの置き場の中の、置けないディレクトリ（出力の型はシステムだけ。利用者のスクリプトの scripts/ は置ける）。
var forbiddenWorkspaceDirs = []string{"schemas"}

// systemAssetDirs は、実行の写しへシステムの資材から丸ごと写すディレクトリ（出力の型とシステムのスクリプト）。
var systemAssetDirs = []string{"schemas", "scripts"}

// isReservedFlowName は、置き場の中で別の意味を持つ名前（共有の指示文・サブエージェントの定義・出力の型・利用者のスクリプトの置き場）か。
// フォルダーの形のフローの名前にできない。
func isReservedFlowName(name string) bool {
	return name == workspacePromptsDir || name == workspaceAgentsDir || name == workspaceScriptsDir || slices.Contains(forbiddenWorkspaceDirs, name)
}

// workspaceAgentsDir は、サブエージェントの定義の置き場（共有は .flywheel/flows/agents/、フォルダーの形は <フロー>/agents/、
// 実行の写しは definition/agents/。どれも定義のディレクトリからの相対）。
const workspaceAgentsDir = "agents"

// workspacePromptsDir は、ワークスペースの定義が指す指示文のうち、ワークスペースに置けるものの置き場（定義のディレクトリからの相対）。
const workspacePromptsDir = "prompts"

// FlowsDir はワークスペースの定義の置き場（<ws>/.flywheel/flows）。
func FlowsDir(workspace string) string {
	return filepath.Join(workspace, ".flywheel", "flows")
}

// definition は検査した定義 1 つ。
type definition struct {
	Name   string
	Source string // runstate.DefinitionWorkspace | runstate.DefinitionBuiltin
	Kind   string // kindReplace | kindNew | kindBuiltin
	Layout string // layoutBuiltin | layoutFile | layoutFolder
	// Path はワークスペースの定義の元のファイル（フォルダーの形は flow.yaml。システムは空）。
	Path string
	// DisplayName は表示名（フォルダーの形の flow.json の display_name。無ければ内部の名前）。
	DisplayName string
	// DerivedFrom は派生元（flow.json の derived_from。無ければ nil）。
	DerivedFrom *derivedFrom
	// Lineage は系統の名前（DerivedFrom.Lineage。無ければ内部の名前）。
	Lineage string
	// SkillRecords は取り込んだスキルのコピー元の記録（flow.json の skills。無ければ nil）。
	SkillRecords map[string]skillRecord
	// SHA256 は定義のハッシュ（検査を通らなければ空）。
	SHA256 string
	// ContentSHA256 は版のハッシュ（contentHash。検査を通らなければ空）。
	ContentSHA256 string
	// WorkspacePrompts はワークスペースから写した指示文（定義のディレクトリからの相対。昇順）。
	WorkspacePrompts []string
	// WorkspaceScripts は置き場から写した利用者のスクリプト（定義のディレクトリからの相対。昇順。scripts/ で始まる）。
	WorkspaceScripts []string
	// userScripts は WorkspaceScripts の中身（相対パス → 中身）。flow copy が写す。
	userScripts map[string][]byte
	// WorkspaceSkills は写したスキルのファイル（実行の写しの下の相対パス skills/<名前>/<相対パス>。昇順）。ステップが指すスキルだけが入る。
	WorkspaceSkills []string
	Problems        workflow.Problems
	// UncheckedReason は検査を行えなかった理由（行えたなら空。flow list・flow show の読み取りだけが入れる）。
	UncheckedReason string
	// WF は検査を通った定義（ワークスペースの定義では写しから読んだもの）。
	WF *workflow.Workflow
	// stage はワークスペースの定義の写しのディレクトリ（システムは空）。
	stage string
}

func (d *definition) ok() bool { return len(d.Problems) == 0 && d.WF != nil }

// cleanup は写しを消す（実行のフォルダへ移した後は空振りする）。
func (d *definition) cleanup() {
	if d.stage != "" {
		_ = os.RemoveAll(d.stage)
	}
}

// record は run_started に残す定義の出どころとハッシュと版のハッシュと系統の名前。
func (d *definition) record() *runstate.DefinitionRecord {
	r := &runstate.DefinitionRecord{Source: d.Source, SHA256: d.SHA256, ContentSHA256: d.ContentSHA256, Lineage: d.Lineage}
	if d.Source == runstate.DefinitionWorkspace {
		r.Path, r.WorkspacePrompts, r.WorkspaceScripts = d.Path, d.WorkspacePrompts, d.WorkspaceScripts
		r.WorkspaceSkills = d.WorkspaceSkills
	}
	return r
}

// relocate は写しを実行のフォルダの definition/ へ移し、そこから読み直して検査した定義を返す（engine.StartParams.Relocate）。
func (d *definition) relocate(scriptsDir string) func(runDir string) (*workflow.Workflow, error) {
	return func(runDir string) (*workflow.Workflow, error) {
		dst := filepath.Join(runDir, runstate.DefinitionDir)
		if err := os.Rename(d.stage, dst); err != nil {
			return nil, err
		}
		d.stage = ""
		return workflow.LoadWithOverrides(filepath.Join(dst, d.Name+".yaml"), workflow.Options{ScriptsDir: scriptsDir}, nil)
	}
}

// errNoDefinition は、ワークスペースにもシステムにも、その名前の定義が無いこと。
var errNoDefinition = errors.New("no such flow")

// hasBuiltin はシステムにその名前の定義があるか。
func hasBuiltin(builtinDir, name string) bool {
	fi, err := os.Stat(filepath.Join(builtinDir, name+".yaml"))
	return err == nil && fi.Mode().IsRegular()
}

// workspaceDefinitionPaths はワークスペースのその名前の定義のパスを、ファイルの形とフォルダーの形のそれぞれで返す
// （無いほうは空）。共有の指示文の置き場（prompts/）は、中に flow.yaml があってもフォルダーの形として扱わない。
func workspaceDefinitionPaths(workspace, name string) (file, folder string) {
	exists := func(p string) string {
		if _, err := os.Lstat(p); err != nil {
			return ""
		}
		return p
	}
	file = exists(filepath.Join(FlowsDir(workspace), name+".yaml"))
	if !isReservedFlowName(name) {
		folder = exists(filepath.Join(FlowsDir(workspace), name, folderDefinitionFile))
	}
	return file, folder
}

// hasWorkspaceDefinition はワークスペースにその名前の定義があるか（どちらの形でも）。
func hasWorkspaceDefinition(workspace, name string) bool {
	file, folder := workspaceDefinitionPaths(workspace, name)
	return file != "" || folder != ""
}

// resolveDefinition は名前の定義を探して検査する。ワークスペースに置いてあればそれを、無ければシステムを使う。
// どちらにも無ければ errNoDefinition。検査を通らなければ Problems を持つ definition を返す（誤りは返さない）。
// stageParent はワークスペースの定義の写しを作る場所。
func resolveDefinition(workspace, name, builtinDir, scriptsDir, stageParent string) (*definition, error) {
	if hasWorkspaceDefinition(workspace, name) {
		return loadWorkspaceDefinition(workspace, name, builtinDir, scriptsDir, stageParent)
	}
	if hasBuiltin(builtinDir, name) {
		return loadBuiltinDefinition(name, builtinDir, scriptsDir), nil
	}
	return nil, errNoDefinition
}

// builtinForEngine maps a logical default to a versioned definition. Runs store
// the resolved definition path and hash, so changing the setting does not
// change an already-started run.
// 古い名前（names.go）は、いまの名前へ読み替えてから主の AI の版を選ぶ。
func builtinForEngine(name, provider string) (string, error) {
	name = currentBuiltinName(name)
	if provider != "codex" {
		return name, nil
	}
	switch name {
	case "impl":
		return "impl-codex", nil
	case "impl-heavy":
		return "impl-heavy-codex", nil
	case "merge-to-default":
		return "merge-to-default-codex", nil
	case SpecDraftFlow:
		return SpecDraftCodexFlow, nil
	default:
		return name, nil
	}
}
func resolveDefinitionForEngine(workspace, name, builtinDir, scriptsDir, stageParent, provider string) (*definition, error) {
	selected := name
	if !hasWorkspaceDefinition(workspace, name) {
		var err error
		selected, err = builtinForEngine(name, provider)
		if err != nil {
			return nil, err
		}
	}
	d, err := resolveDefinition(workspace, selected, builtinDir, scriptsDir, stageParent)
	if err != nil || !d.ok() || provider != "codex" {
		return d, err
	}
	requireExplicitEngines(d, provider)
	return d, nil
}

// requireExplicitEngines は、Codex のワークスペースで engine の無い llm のステップを誤りにする（検査を通った d にだけ呼ぶ）。
func requireExplicitEngines(d *definition, provider string) {
	if provider != "codex" || !d.ok() {
		return
	}
	// A historical override omitted engine and meant Claude. When switching
	// to Codex, do not silently invoke it; explicit mixed-provider YAML is OK.
	// ワークスペースの定義の d.WF は写しから読むので、誤りは人が直す元のファイルを指す。
	file := d.WF.Path
	if d.Source == runstate.DefinitionWorkspace {
		file = d.Path
	}
	for _, step := range d.WF.Steps {
		if step.Kind == "llm" && step.Engine == "" {
			d.Problems = append(d.Problems, workflow.Problem{File: file, Line: step.Line, Msg: fmt.Sprintf("steps.%s: explicit engine is required in a Codex workspace", step.ID)})
		}
	}
}

// loadBuiltinDefinition はシステムの定義を読んで検査する（いまの start と同じ読み方。上書きは読まない）。
func loadBuiltinDefinition(name, builtinDir, scriptsDir string) *definition {
	d := &definition{Name: name, Source: runstate.DefinitionBuiltin, Kind: kindBuiltin, Layout: layoutBuiltin, DisplayName: name, Lineage: name}
	wf, err := workflow.LoadWithOverrides(filepath.Join(builtinDir, name+".yaml"), workflow.Options{ScriptsDir: scriptsDir}, nil)
	if err != nil {
		d.Problems = asProblems(filepath.Join(builtinDir, name+".yaml"), err)
		return d
	}
	if ps := skillsProblemsForBuiltin(wf); len(ps) > 0 {
		d.Problems = ps
		return d
	}
	content, err := definitionContentHash(wf, scriptsDir)
	if err != nil {
		d.Problems = asProblems(wf.Path, err)
		return d
	}
	d.WF, d.SHA256, d.ContentSHA256 = wf, wf.Hash, content
	return d
}

// msgSymlink は、置き場の中のシンボリックリンクの誤り（置き場の外のファイルを指せ、Git の履歴に残らない中身で動いてしまう）。
const msgSymlink = "シンボリックリンクは置けない（置き場の外のファイルを指せる）。実体のファイル・ディレクトリに置き換える"

// forbiddenDirProblems は、ワークスペースの置き場（.flywheel/flows）や指示文の置き場（prompts/）・定義の置き場（agents/）・共有の利用者の
// スクリプトの置き場（scripts/）がシンボリックリンクかディレクトリでなければ、また置き場に schemas/ があれば、その誤りを返す。共有の scripts/ の
// 中身（ファイル・サブディレクトリ）は、共有の置き場を読むファイルの形の定義を読むときだけ確かめる（loadWorkspaceDefinition）。
// フォルダーの形の定義・システムのフローの複製は、共有の scripts/ の中を読まない。
func forbiddenDirProblems(workspace string) workflow.Problems {
	ps := dirProblems(FlowsDir(workspace))
	ps = append(ps, dirProblems(filepath.Join(FlowsDir(workspace), workspacePromptsDir))...)
	ps = append(ps, dirProblems(filepath.Join(FlowsDir(workspace), workspaceAgentsDir))...)
	ps = append(ps, dirProblems(filepath.Join(FlowsDir(workspace), workspaceScriptsDir))...)
	return append(ps, forbiddenSubdirProblems(FlowsDir(workspace))...)
}

// dirProblems は、p が在るのにシンボリックリンクかディレクトリでなければ、その誤りを返す。
func dirProblems(p string) workflow.Problems {
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
	case fi.Mode()&os.ModeSymlink != 0:
		return workflow.Problems{{File: p, Msg: msgSymlink}}
	case !fi.IsDir():
		return workflow.Problems{{File: p, Msg: "ディレクトリでない"}}
	}
	return nil
}

// forbiddenSubdirProblems は、dir の直下に schemas/ があれば、その誤りを返す。
func forbiddenSubdirProblems(dir string) workflow.Problems {
	var ps workflow.Problems
	for _, n := range forbiddenWorkspaceDirs {
		p := filepath.Join(dir, n)
		if _, err := os.Lstat(p); err == nil {
			ps = append(ps, workflow.Problem{File: p, Msg: fmt.Sprintf("%s/ はワークスペースに置けない（出力の型はシステムのものを名前で指す）。このディレクトリを消す", n)})
		}
	}
	return ps
}

// loadWorkspaceDefinition はワークスペースの定義を写しへ並べ、システムと同じ読み込みと検査にかける。
func loadWorkspaceDefinition(workspace, name, builtinDir, scriptsDir, stageParent string) (*definition, error) {
	file, folder := workspaceDefinitionPaths(workspace, name)
	src, layout, promptsBase := file, layoutFile, FlowsDir(workspace)
	if file == "" && folder != "" {
		src, layout, promptsBase = folder, layoutFolder, filepath.Dir(folder)
	}
	d := &definition{Name: name, Source: runstate.DefinitionWorkspace, Kind: kindNew, Layout: layout, Path: src, DisplayName: name, Lineage: name}
	if hasBuiltin(builtinDir, name) {
		d.Kind = kindReplace
	}
	if !flowName.MatchString(name) {
		d.Problems = workflow.Problems{{File: src, Msg: fmt.Sprintf("フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", name)}}
		return d, nil
	}
	if file != "" && folder != "" {
		d.Problems = workflow.Problems{{File: file, Msg: fmt.Sprintf("同じ名前の定義が、ファイルの形（%s）とフォルダーの形（%s）の両方にある。どちらか片方だけにする", file, folder)}}
		return d, nil
	}
	ps := forbiddenDirProblems(workspace)
	if len(ps) == 0 && layout == layoutFile {
		// ファイルの形は共有の scripts/ を読むので、その中のシンボリックリンクと通常でないものも誤りにする。
		ps = userScriptsProblems(filepath.Join(FlowsDir(workspace), workspaceScriptsDir))
	}
	if len(ps) > 0 {
		d.Problems = ps
		return d, nil
	}
	if layout == layoutFolder {
		if ps := d.readFolder(FlowsDir(workspace)); len(ps) > 0 {
			d.Problems = ps
			return d, nil
		}
	}
	fi, err := os.Lstat(src)
	if err != nil {
		d.Problems = workflow.Problems{{File: src, Msg: fmt.Sprintf("読めない: %v", err)}}
		return d, nil
	}
	if msg := irregularMsg(fi); msg != "" {
		d.Problems = workflow.Problems{{File: src, Msg: msg}}
		return d, nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		d.Problems = workflow.Problems{{File: src, Msg: fmt.Sprintf("読めない: %v", err)}}
		return d, nil
	}
	// 構文だけ先に読み、指示文の参照を集める（構文の誤りは元のファイルの行で返す）。
	parsed, err := workflow.Parse(src, data)
	if err != nil {
		d.Problems = asProblems(src, err)
		return d, nil
	}
	if ps := allowPRMergeProblems(parsed); len(ps) > 0 {
		d.Problems = ps
		return d, nil
	}
	if err := os.MkdirAll(stageParent, 0o755); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(stageParent, ".definition-"+name+"-")
	if err != nil {
		return nil, err
	}
	d.stage = stage
	if err := os.Chmod(stage, 0o755); err != nil { // MkdirTemp は 0700 で作る
		d.cleanup()
		return nil, err
	}
	prompts, ps, err := stageDefinition(stage, name, data, parsed, layout, promptsBase, builtinDir)
	if err != nil {
		d.cleanup()
		return nil, err
	}
	scripts, scriptProblems := collectUserScripts(parsed, filepath.Join(promptsBase, workspaceScriptsDir), layout, builtinDir, scriptsDir)
	ps = append(ps, scriptProblems...)
	skills, skillProblems := collectStepSkills(parsed, layout, promptsBase)
	ps = append(ps, skillProblems...)
	if len(ps) == 0 {
		for _, rel := range sortedKeys(scripts) {
			if err := writeCopy(filepath.Join(stage, filepath.FromSlash(rel)), scripts[rel], scriptCopyMode); err != nil {
				d.cleanup()
				return nil, err
			}
		}
		if err := stageSkills(stage, skills); err != nil {
			d.cleanup()
			return nil, err
		}
	}
	if len(ps) > 0 {
		d.Problems = ps
		d.cleanup()
		return d, nil
	}
	stageYAML := filepath.Join(stage, name+".yaml")
	wf, err := workflow.LoadWithOverrides(stageYAML, workflow.Options{ScriptsDir: scriptsDir}, nil)
	if err != nil {
		d.Problems = remapProblems(asProblems(stageYAML, err), stageYAML, src, promptsBase, builtinDir, prompts)
		d.cleanup()
		return d, nil
	}
	// @名前 が指すサブエージェントの定義を、写しの agents/ へ並べる（壊れた定義を理由に止めない）。
	if err := stageAgents(stage, wf, layout, promptsBase, builtinDir); err != nil {
		d.cleanup()
		return nil, err
	}
	// 版のハッシュは、実行が読む写しから作る（システムから落ちた指示文も、写しの中の同じ相対パスで入る）。
	if d.ContentSHA256, err = definitionContentHash(wf, scriptsDir); err != nil {
		d.cleanup()
		return nil, err
	}
	d.WF = wf
	d.WorkspacePrompts = sortedKeys(prompts)
	d.WorkspaceScripts, d.userScripts = sortedKeys(scripts), scripts
	d.WorkspaceSkills = skills.paths()
	d.SHA256 = definitionHashWithSkills(data, prompts, scripts, skills.contents())
	return d, nil
}

// allowPRMergeProblems は、allow_pr_merge を書いたステップごとに、値に依らず誤りを返す（false も誤りにする。書き換え 1 つで
// gh pr merge を許す定義になるため）。掛けるのはワークスペースの定義を読むときだけ。定義の文法はキーを受けたままにし、
// 実行の写しの読み込み（relocate・開き直し）には掛けない（このキーを書いた定義で始めた実行が止まらないようにする）。
func allowPRMergeProblems(wf *workflow.Workflow) workflow.Problems {
	var ps workflow.Problems
	for _, s := range wf.Steps {
		if s.AllowPRMergeSet {
			ps = append(ps, workflow.Problem{File: wf.Path, Line: s.AllowPRMergeLine,
				Msg: fmt.Sprintf("steps.%s: allow_pr_merge はワークスペースの定義に書けない（値が false でも）。この行を消す。PR を入れるのは pull-request の land のステップで行う", s.ID)})
		}
	}
	return ps
}

// readFolder はフォルダーの形の定義のフォルダーを確かめ、flow.json の表示名・派生元・系統の名前を d に入れる。
// フォルダーと prompts/ がシンボリックリンクかディレクトリでない・中に schemas/ がある・scripts/ の中にシンボリックリンクや
// 通常のファイル・ディレクトリでないものがある・flow.json が規則に合わなければ、その誤りを返す。agents/ と origin/ は見ない。
func (d *definition) readFolder(flowsDir string) workflow.Problems {
	dir := filepath.Join(flowsDir, d.Name)
	if ps := dirProblems(dir); len(ps) > 0 {
		return ps // フォルダーがシンボリックリンクなら、中を読まない
	}
	ps := dirProblems(filepath.Join(dir, workspacePromptsDir))
	ps = append(ps, userScriptsProblems(filepath.Join(dir, workspaceScriptsDir))...)
	ps = append(ps, forbiddenSubdirProblems(dir)...)
	meta, metaProblems := readFlowMeta(flowsDir, d.Name)
	if meta.DisplayName != "" {
		d.DisplayName = meta.DisplayName
	}
	d.SkillRecords = meta.Skills
	if d.DerivedFrom = meta.DerivedFrom; d.DerivedFrom != nil && d.DerivedFrom.Lineage != "" {
		d.Lineage = d.DerivedFrom.Lineage
	}
	return append(ps, metaProblems...)
}

// stageDefinition は写しのディレクトリに、定義の YAML（<name>.yaml）・システムの schemas/ と scripts/・定義が指す指示文を並べる
// （利用者のスクリプトは、collectUserScripts が集めて呼び出し元が並べる）。
// 返すのはワークスペースから写した指示文（相対パス → 中身）。指示文は promptsBase の prompts/ の下を探す。
// ファイルの形（promptsBase は置き場）は、無ければシステムを使い、どちらにも無い指示文は写さない（検査が「無い」と返す）。
// フォルダーの形（promptsBase はフォルダー）は、システムへ落ちず、prompts/ の外を指す指示文と無い指示文を誤りにする。
// 指示文の道筋にシンボリックリンクか通常のファイルでないものがあれば、写さずに誤り（Problems）として返す（システムへも落ちない）。
func stageDefinition(stage, name string, data []byte, parsed *workflow.Workflow, layout, promptsBase, builtinDir string) (map[string][]byte, workflow.Problems, error) {
	if err := writeCopy(filepath.Join(stage, name+".yaml"), data, 0o444); err != nil {
		return nil, nil, err
	}
	for _, dir := range systemAssetDirs {
		if err := copyTree(filepath.Join(builtinDir, dir), filepath.Join(stage, dir)); err != nil {
			return nil, nil, err
		}
	}
	var problems workflow.Problems
	fromWorkspace := map[string][]byte{}
	seen := map[string]bool{}
	for _, s := range parsed.Steps {
		if s.Prompt == "" {
			continue
		}
		found := locatePrompt(layout, promptsBase, builtinDir, s.Prompt)
		if found.outside || seen[found.rel] {
			continue // 定義のディレクトリの外を指す指示文は、検査が誤りにする
		}
		seen[found.rel] = true
		switch {
		case found.notUnderPrompts:
			problems = append(problems, workflow.Problem{File: parsed.Path, Line: s.Line,
				Msg: fmt.Sprintf("steps.%s: prompt %q はフォルダーの prompts/ の下を指す", s.ID, s.Prompt)})
		case found.problem != nil:
			problems = append(problems, *found.problem)
		case found.file == "":
			if layout == layoutFolder {
				problems = append(problems, workflow.Problem{File: filepath.Join(promptsBase, found.rel),
					Msg: fmt.Sprintf("steps.%s: 指示文が無い（フォルダーの形の定義は、フォルダーの prompts/ の指示文だけを使う。共有の置き場やシステムは使わない）", s.ID)})
			}
		default:
			if found.origin != originBuiltin {
				fromWorkspace[filepath.ToSlash(found.rel)] = found.data
			}
			if err := writeCopy(filepath.Join(stage, found.rel), found.data, promptCopyMode); err != nil {
				return nil, nil, err
			}
		}
	}
	return fromWorkspace, problems, nil
}

// agentIrregularSuffix は、普通のファイルでない定義（シンボリックリンク・ディレクトリなど）を写さずに、名前と当たった条件を
// 残すファイルの名前の末尾（写しの agents/<名前>.md.irregular）。定義の名前の規則に . は無いので、定義のファイルとは取り違えない。
const agentIrregularSuffix = ".irregular"

// 写しの側の約束なので、エンジンは同じ値の定数を持つ（internal/flow/engine/agents.go の agentIrregularSuffix）。

// locatedAgent はサブエージェントの定義の参照 1 つを探した結果。
type locatedAgent struct {
	file string // 読んだファイルのパス（読めなければ空）
	data []byte
	// problem は、置き場に置けないもの（シンボリックリンク・通常のファイルでない・読めない）があること。
	problem *workflow.Problem
}

// locateAgent は @名前 が指す、ワークスペースの定義のフローの定義を探す。実行の写し（stageAgents）の唯一の探し方で、指示文の
// locatePrompt と同じ考え方: ファイルの形は agentsBase（共有の置き場）の agents/ を先に、無ければ builtinDir の agents/、
// フォルダーの形は agentsBase（フォルダー）の agents/ だけ（共有にもシステムにも落ちない）。置けないものがあれば、システムへ落ちない。
// システムの定義のフロー（組み込み）はここを通らない: 写しを作らず、エンジンがシステムの資材の agents/ を直接読む
// （ワークスペースの agents/ は見ない）。
func locateAgent(layout, agentsBase, builtinDir, name string) locatedAgent {
	rel := filepath.Join(workspaceAgentsDir, name+".md")
	data, found, problem := readWorkspaceFile(agentsBase, rel)
	if found {
		return locatedAgent{file: filepath.Join(agentsBase, rel), data: data}
	}
	if problem != nil {
		return locatedAgent{problem: problem}
	}
	if layout == layoutFolder {
		return locatedAgent{}
	}
	p := filepath.Join(builtinDir, rel)
	if data, ok := readRegular(p); ok {
		return locatedAgent{file: p, data: data}
	}
	return locatedAgent{}
}

// stageAgents は、wf の Claude のステップの @名前 が指す定義を、写しの agents/<名前>.md へ写す。定義の無い名前は写さない
// （起動のときの知らせになる）。普通のファイルでない定義は中身を写さず、名前と当たった条件を agents/<名前>.md.irregular に残す。
// 中身の誤り（YAML・name・description）はここでは見ない（起動のときと検査が同じ関数で確かめる）。
func stageAgents(stage string, wf *workflow.Workflow, layout, agentsBase, builtinDir string) error {
	for _, name := range mentionedAgents(wf) {
		found := locateAgent(layout, agentsBase, builtinDir, name)
		target := filepath.Join(stage, workspaceAgentsDir, name+".md")
		switch {
		case found.problem != nil:
			note := fmt.Sprintf("agent definition %q: cannot be used (%s: %s)\n", name, found.problem.File, found.problem.Msg)
			if err := writeCopy(target+agentIrregularSuffix, []byte(note), 0o444); err != nil {
				return err
			}
		case found.file != "":
			if err := writeCopy(target, found.data, 0o444); err != nil {
				return err
			}
		}
	}
	return nil
}

// mentionedAgents は、wf の Claude の llm ステップの指示文が @名前 で指す名前（出てきた順・重複なし）。Codex のステップは使わない。
func mentionedAgents(wf *workflow.Workflow) []string {
	var names []string
	seen := map[string]bool{}
	for _, s := range wf.Steps {
		if s.Kind != "llm" || s.Provider() == "codex" {
			continue
		}
		for _, name := range s.Mentions {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	return names
}

// usedAgentDefinition は、実行が @名前 で使う定義（定義のルート wf.Dir の agents/<名前>.md。ワークスペースの定義は写しに、
// システムの定義は資材にある）の中身。無い・普通のファイルでなければ ok は偽。
func usedAgentDefinition(wf *workflow.Workflow, name string) ([]byte, bool) {
	return readRegular(filepath.Join(wf.Dir, workspaceAgentsDir, name+".md"))
}

// 指示文の出どころ（flow show の prompt.origin）。
const (
	originFolder          = "folder"           // フォルダーの形の定義の prompts/
	originWorkspaceShared = "workspace_shared" // 共有の .flywheel/flows/prompts/
	originBuiltin         = "builtin"          // システム
)

// locatedPrompt は定義の prompt の参照 1 つを探した結果。
type locatedPrompt struct {
	rel    string // 定義のディレクトリからの相対パス
	origin string // origin*
	// file は読んだファイルのパスで、data はその中身。読めなければ file は空。
	file string
	data []byte
	// outside は定義のディレクトリの外を指すこと、notUnderPrompts はフォルダーの形で prompts/ の外を指すこと、
	// problem は置き場に置けないもの（シンボリックリンクなど）があること。
	outside, notUnderPrompts bool
	problem                  *workflow.Problem
}

// locatePrompt は指示文を探す。実行の写し（stageDefinition）と flow show が同じ順で探すための、唯一の場所。
// layout がシステムなら builtinDir だけ、ファイルの形は promptsBase（置き場）の prompts/ を先に、無ければ builtinDir、
// フォルダーの形は promptsBase（フォルダー）の prompts/ だけを見る。置けないものがあれば、システムへ落ちない。
func locatePrompt(layout, promptsBase, builtinDir, ref string) locatedPrompt {
	l := locatedPrompt{rel: filepath.Clean(ref), origin: originBuiltin}
	if layout == layoutFolder {
		l.origin = originFolder
	}
	if filepath.IsAbs(l.rel) || l.rel == ".." || strings.HasPrefix(l.rel, ".."+string(filepath.Separator)) {
		l.outside = true
		return l
	}
	underPrompts := strings.HasPrefix(l.rel, workspacePromptsDir+string(filepath.Separator))
	if layout == layoutFolder && !underPrompts {
		l.notUnderPrompts = true
		return l
	}
	if layout != layoutBuiltin && underPrompts {
		data, found, problem := readWorkspaceFile(promptsBase, l.rel)
		if found || problem != nil {
			if layout == layoutFile {
				l.origin = originWorkspaceShared
			}
			if found {
				l.file, l.data = filepath.Join(promptsBase, l.rel), data
			}
			l.problem = problem
			return l
		}
	}
	if layout == layoutFolder {
		return l
	}
	p := filepath.Join(builtinDir, l.rel)
	if data, ok := readRegular(p); ok {
		l.file, l.data = p, data
	}
	return l
}

// readWorkspaceFile は置き場（base）の下の rel を、シンボリックリンクをたどらずに読む。道筋のどこかが無ければ found は false。
// 道筋にシンボリックリンクがあるか、通常のファイルでなければ、その誤りを返す。
func readWorkspaceFile(base, rel string) (data []byte, found bool, problem *workflow.Problem) {
	parts := strings.Split(rel, string(filepath.Separator))
	cur := base
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, &workflow.Problem{File: cur, Msg: fmt.Sprintf("読めない: %v", err)}
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, false, &workflow.Problem{File: cur, Msg: msgSymlink}
		}
		if i < len(parts)-1 {
			if !fi.IsDir() {
				return nil, false, &workflow.Problem{File: cur, Msg: "ディレクトリでない"}
			}
			continue
		}
		if msg := irregularMsg(fi); msg != "" {
			return nil, false, &workflow.Problem{File: cur, Msg: msg}
		}
	}
	b, err := os.ReadFile(cur)
	if err != nil {
		return nil, false, &workflow.Problem{File: cur, Msg: fmt.Sprintf("読めない: %v", err)}
	}
	return b, true, nil
}

// irregularMsg は、Lstat の結果がシンボリックリンクか通常のファイルでなければ、その理由を返す（通常のファイルなら空）。
func irregularMsg(fi os.FileInfo) string {
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		return msgSymlink
	case !fi.Mode().IsRegular():
		return "通常のファイルでない"
	}
	return ""
}

// definitionHash はワークスペースの定義のハッシュ: YAML の中身と、ワークスペースから写した指示文（パスと中身。パスの昇順）を
// まとめた sha256。利用者のスクリプトを指さない定義は、これと definitionHashWithScripts が同じ値になる。
func definitionHash(yaml []byte, prompts map[string][]byte) string {
	return definitionHashWithScripts(yaml, prompts, nil)
}

// definitionHashWithScripts は definitionHash に、置き場から写した利用者のスクリプト（パスと中身。パスの昇順）を、指示文の後に
// 足したもの。スクリプトが無ければ definitionHash と同じバイト列から作る。
func definitionHashWithScripts(yaml []byte, prompts, scripts map[string][]byte) string {
	return definitionHashWithSkills(yaml, prompts, scripts, nil)
}

// definitionHashWithSkills は definitionHashWithScripts に、ステップが指すスキルの全ファイル（実行の写しの下の相対パス
// skills/<名前>/<相対パス> と中身。パスの昇順）を、スクリプトの後に足したもの。スキルが無ければ definitionHashWithScripts と同じ
// バイト列から作る（スキルを使わない定義の値は変えない）。実行権限は入れない。
func definitionHashWithSkills(yaml []byte, prompts, scripts, skills map[string][]byte) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "workflow\x00%d\x00", len(yaml))
	h.Write(yaml)
	for _, p := range sortedKeys(prompts) {
		b := prompts[p]
		_, _ = fmt.Fprintf(h, "\x00prompt\x00%s\x00%d\x00", p, len(b))
		h.Write(b)
	}
	for _, p := range sortedKeys(scripts) {
		b := scripts[p]
		_, _ = fmt.Fprintf(h, "\x00script\x00%s\x00%d\x00", p, len(b))
		h.Write(b)
	}
	for _, p := range sortedKeys(skills) {
		b := skills[p]
		_, _ = fmt.Fprintf(h, "\x00skill\x00%s\x00%d\x00", p, len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// verifyDefinitionCopy は、ワークスペースの定義で始めた run の写し（YAML と、ワークスペースから写した指示文・利用者のスクリプト）が、
// 始めたときのハッシュのままかを確かめる（手で書き換えた写しで黙って続けない）。システムと、この版より前の run は確かめない。
func verifyDefinitionCopy(st *runstate.State) error {
	rec := st.Definition
	if rec == nil || rec.Source != runstate.DefinitionWorkspace {
		return nil
	}
	data, err := os.ReadFile(st.Workflow.Path)
	if err != nil {
		return fmt.Errorf("cannot read the copy of the workspace workflow the run started with: %w", err)
	}
	prompts := map[string][]byte{}
	for _, p := range rec.WorkspacePrompts {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(st.Workflow.Path), filepath.FromSlash(p)))
		if err != nil {
			return fmt.Errorf("cannot read the copy of the workspace prompt %s the run started with: %w", p, err)
		}
		prompts[p] = b
	}
	scripts := map[string][]byte{}
	for _, p := range rec.WorkspaceScripts {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(st.Workflow.Path), filepath.FromSlash(p)))
		if err != nil {
			return fmt.Errorf("cannot read the copy of the workspace script %s the run started with: %w", p, err)
		}
		scripts[p] = b
	}
	skills, err := readSkillCopy(filepath.Dir(st.Workflow.Path), rec.WorkspaceSkills)
	if err != nil {
		return err
	}
	if got := definitionHashWithSkills(data, prompts, scripts, skills); got != rec.SHA256 {
		return fmt.Errorf("the copy of the workspace workflow %s changed since the run started (sha256 %s, now %s); the run is not continued with a different definition",
			filepath.Dir(st.Workflow.Path), rec.SHA256, got)
	}
	return nil
}

// readSkillCopy は、実行の写し（dir）のスキルのファイル paths（skills/<名前>/<相対パス>）を読む。写しに記録に無いファイルが足されて
// いても、欠けていても、始めたときと違う中身として断る。記録に欄の無い（スキルを使わない・この欄より前の）実行は何も読まない。
func readSkillCopy(dir string, paths []string) (map[string][]byte, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out := map[string][]byte{}
	names := map[string]bool{}
	for _, p := range paths {
		full := filepath.Join(dir, filepath.FromSlash(p))
		// 名前付きパイプなどを開いて止まらないよう、読む前に通常のファイルかを確かめる。
		if fi, err := os.Lstat(full); err == nil && !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("the copy of the workspace skill file %s changed since the run started (not a regular file)", p)
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("cannot read the copy of the workspace skill file %s the run started with: %w", p, err)
		}
		out[p] = b
		if parts := strings.SplitN(p, "/", 3); len(parts) == 3 {
			names[parts[1]] = true
		}
	}
	recorded := map[string]bool{}
	for _, p := range paths {
		recorded[p] = true
	}
	for name := range names {
		files, ps := collectSkillFiles(filepath.Join(dir, workspaceSkillsDir, name))
		if len(ps) > 0 {
			return nil, fmt.Errorf("cannot read the copy of the workspace skill %s the run started with: %s", name, strings.TrimSpace(ps.Error()))
		}
		for _, f := range files {
			if p := skillPath(name, f.Rel); !recorded[p] {
				return nil, fmt.Errorf("the copy of the workspace skill %s changed since the run started (an unrecorded file %s was added)", name, p)
			}
		}
	}
	return out, nil
}

// asProblems は読み込みの誤りを Problems にする（Problems でなければ file の 1 件にする）。
func asProblems(file string, err error) workflow.Problems {
	var ps workflow.Problems
	if errors.As(err, &ps) {
		return ps
	}
	return workflow.Problems{{File: file, Msg: err.Error()}}
}

// remapProblems は写しのパスで出た誤りを、人が直す元のファイルのパスへ置き換える（定義の YAML はワークスペースの元のファイル、
// ワークスペースから写した指示文は promptsBase の下のもの、ほかはシステムのもの）。
func remapProblems(ps workflow.Problems, stageYAML, src, promptsBase, builtinDir string, fromWorkspace map[string][]byte) workflow.Problems {
	stage := filepath.Dir(stageYAML)
	out := make(workflow.Problems, 0, len(ps))
	for _, p := range ps {
		rel, err := filepath.Rel(stage, p.File)
		switch {
		case err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)):
		case p.File == stageYAML:
			p.File = src
		case fromWorkspace[filepath.ToSlash(rel)] != nil:
			p.File = filepath.Join(promptsBase, rel)
		default:
			p.File = filepath.Join(builtinDir, rel)
		}
		p.Msg = strings.ReplaceAll(p.Msg, stage+string(filepath.Separator), "")
		out = append(out, p)
	}
	return out
}

func readRegular(p string) ([]byte, bool) {
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	b, err := os.ReadFile(p)
	return b, err == nil
}

// promptCopyMode は写した指示文の権限（所有者が書ける。定義の YAML・schemas/・scripts/ の写しと展開した元は読み取り専用）。
const promptCopyMode os.FileMode = 0o644

// scriptCopyMode は写した利用者のスクリプトの権限（システムのスクリプトの写しと同じ。読み取り専用で、実行できる）。
const scriptCopyMode os.FileMode = 0o555

// writeCopy は写しのファイルを mode で新しく作る。
func writeCopy(p string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(p, mode) // umask に左右されない権限にする
}

// copyTree は src の下の通常ファイルを dst へ写す（*.sh は実行可能、ほかは読み取り専用）。src が無ければ何もしない。
func copyTree(src, dst string) error {
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(src, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if e.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !e.Type().IsRegular() {
			return nil
		}
		mode := os.FileMode(0o444)
		if filepath.Ext(p) == ".sh" {
			mode = 0o555
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
