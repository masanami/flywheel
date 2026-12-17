package flow

// 写す口（flywheel flow export）と確かめる口（flywheel flow check）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// Export はシステムのフローの定義の YAML だけを <ws>/.flywheel/flows/<名前>.yaml へ書き出す（指示文は書き出さない。
// 置いていない指示文はシステムの最新を使う）。書き出す先か、同じ名前のフォルダーの形の定義が既にあれば上書きせず、
// システムに無い名前と合わせて 0 でない終了コード。
// 置き場が無ければ作る。書き出したら、その絶対パスを標準出力へ 1 行出す。
func Export(env Env, name string) int {
	env = env.withDefaults()
	if !flowName.MatchString(name) {
		logf(env.Stderr, "flywheel flow: フローの名前 %q は使えない（システムのフローの名前を渡す。例: impl）\n", name)
		return ExitFailed
	}
	selected, err := builtinForEngine(name, env.PrimaryEngine)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	name = selected
	data, err := fs.ReadFile(assets.FS, "workflows/"+name+".yaml")
	if err != nil {
		logf(env.Stderr, "flywheel flow: システムのフローに %q は無い（システム: %s）\n", name, strings.Join(embeddedNames(), "・"))
		return ExitFailed
	}
	if _, folder := workspaceDefinitionPaths(env.Workspace, name); folder != "" {
		logf(env.Stderr, "flywheel flow: %s は既にある。上書きしない（同じ名前にファイルの形を足すと検査を通らない。書き出すなら、先にフォルダーを消すか名前を変える）\n", folder)
		return ExitFailed
	}
	dir := FlowsDir(env.Workspace)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logf(env.Stderr, "flywheel flow: %s を作れない: %v\n", dir, err)
		return ExitFailed
	}
	dst := filepath.Join(dir, name+".yaml")
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		logf(env.Stderr, "flywheel flow: %s は既にある。上書きしない（書き出し直すなら、先に消すか名前を変える）\n", dst)
		return ExitFailed
	}
	if err != nil {
		logf(env.Stderr, "flywheel flow: %s を作れない: %v\n", dst, err)
		return ExitFailed
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		logf(env.Stderr, "flywheel flow: %s へ書けない: %v\n", dst, err)
		return ExitFailed
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dst)
		logf(env.Stderr, "flywheel flow: %s へ書けない: %v\n", dst, err)
		return ExitFailed
	}
	logf(env.Stdout, "%s\n", dst)
	return ExitOK
}

// embeddedNames は埋め込んだフローの名前（昇順）。
func embeddedNames() []string {
	entries, err := fs.ReadDir(assets.FS, "workflows")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".yaml"); ok && e.Type().IsRegular() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// CheckOptions は Check に渡すもの。
type CheckOptions struct {
	// Names は検査する定義の名前（空ならワークスペースの .flywheel/flows/*.yaml と */flow.yaml をすべて）。
	Names []string
	// JSON は標準出力を JSON にする。
	JSON bool
}

// checkDoc は check --json の出力。
type checkDoc struct {
	Definitions []checkDefinition `json:"definitions"`
}

type checkDefinition struct {
	Name     string         `json:"name"`
	Source   string         `json:"source"`
	Kind     string         `json:"kind"`
	Path     string         `json:"path"`
	SHA256   string         `json:"sha256"`
	OK       bool           `json:"ok"`
	Problems []checkProblem `json:"problems"`
	// Notices は誤りではない知らせ（定義の無い @名前・claude へ渡さない frontmatter の鍵）。無ければ空の配列。ok には影響しない。
	Notices []checkProblem `json:"notices"`
	// Description は定義の説明（通らなければ空）。core が、計画を作る判断点の入力の目安にする。
	Description string `json:"description"`
	// Inputs は定義が宣言している入力の名前（宣言の順。通らなければ空の配列）。
	Inputs []string `json:"inputs"`
	// BudgetUSD は定義の limits.budget_usd（通らないか、置いていなければ 0）。core が、ベンチマークの試行の費用の上限を決める。
	BudgetUSD float64 `json:"budget_usd"`
	// upstreamNewer は、派生元より新しい標準が出ているときの派生元の名前（upstream_newer.go）。テキストの出力にだけ使い、JSON には出さない。
	upstreamNewer string
}

type checkProblem struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

// Check は定義をシステムと同じ検査にかけ、定義ごとの結果を出す。名前を渡さなければワークスペースの .flywheel/flows/*.yaml と
// */flow.yaml をすべて、渡せばその名前だけを検査する（ワークスペースに置いていない名前はシステムとして検査し、システムにも無ければ通らない）。
// すべて通れば 0、1 つでも通らなければ（検査を行えなかったときも）0 でない終了コード。
func Check(env Env, o CheckOptions) int {
	env = env.withDefaults()
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		logf(env.Stderr, "flywheel flow: 定義を検査できない（検査はプラグインのスクリプトとエージェントの実在も確かめる）: %v\n", err)
		return ExitFailed
	}
	layout, err := ensureAssets(env)
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	names := o.Names
	if len(names) == 0 {
		if names, err = workspaceNames(env.Workspace); err != nil {
			logf(env.Stderr, "flywheel flow: %v\n", err)
			return ExitFailed
		}
	}
	stageParent, err := os.MkdirTemp("", "flywheel-flow-check-")
	if err != nil {
		logf(env.Stderr, "flywheel flow: %v\n", err)
		return ExitFailed
	}
	defer func() { _ = os.RemoveAll(stageParent) }()
	doc := checkDoc{Definitions: []checkDefinition{}}
	allOK := true
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		cd := checkOne(env.Workspace, name, layout.WorkflowDir, plugin.ScriptsDir, stageParent, env.PrimaryEngine)
		allOK = allOK && cd.OK
		doc.Definitions = append(doc.Definitions, cd)
	}
	// 定義が 1 つも無くても、置けないディレクトリがあれば通らない。
	if len(o.Names) == 0 && len(names) == 0 {
		if ps := forbiddenDirProblems(env.Workspace); len(ps) > 0 {
			allOK = false
			for _, p := range ps {
				logf(env.Stderr, "flywheel flow: %s\n", p.String())
			}
		}
	}
	if o.JSON {
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			logf(env.Stderr, "flywheel flow: %v\n", err)
			return ExitFailed
		}
		logf(env.Stdout, "%s\n", b)
	} else {
		writeCheckText(env, doc, len(names) == 0)
	}
	if !allOK {
		return ExitFailed
	}
	return ExitOK
}

// checkOne は名前 1 つを検査する。
func checkOne(workspace, name, builtinDir, scriptsDir, stageParent, provider string) checkDefinition {
	cd := checkDefinition{Name: name, Source: runstate.DefinitionBuiltin, Kind: kindBuiltin, Problems: []checkProblem{}, Notices: []checkProblem{}, Inputs: []string{}}
	if !flowName.MatchString(name) {
		cd.Source, cd.Kind = runstate.DefinitionWorkspace, kindNew
		cd.Path = filepath.Join(FlowsDir(workspace), name+".yaml")
		if file, folder := workspaceDefinitionPaths(workspace, name); file == "" && folder != "" {
			cd.Path = folder
		}
		cd.Problems = append(cd.Problems, checkProblem{File: cd.Path, Message: fmt.Sprintf("フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", name)})
		return cd
	}
	def, err := resolveDefinitionForEngine(workspace, name, builtinDir, scriptsDir, stageParent, provider)
	if errors.Is(err, errNoDefinition) {
		cd.Problems = append(cd.Problems, checkProblem{Message: fmt.Sprintf("フロー %q はワークスペース（%s）にもシステムにも無い", name, FlowsDir(workspace))})
		return cd
	}
	if err != nil {
		cd.Problems = append(cd.Problems, checkProblem{Message: fmt.Sprintf("検査できない: %v", err)})
		return cd
	}
	defer def.cleanup()
	cd.Source, cd.Kind, cd.Path = def.Source, def.Kind, def.Path
	if current, old := renamedFrom(name); old && def.Source == runstate.DefinitionBuiltin {
		cd.Notices = append(cd.Notices, checkProblem{Message: fmt.Sprintf("フローの名前 %q は古い名前。いまの名前 %q のシステムのフローとして読む（宣言の名前は %q へ書き換えられる）", name, current, current)})
	}
	// 検査が途中で止まった定義も、flow list・flow show と同じ条件で flow.json を読んで比べる。
	describeWorkspaceFolder(def, workspace)
	cd.upstreamNewer = upstreamNewerSource(def, builtinDir, scriptsDir, provider, true)
	for _, p := range def.Problems {
		cd.Problems = append(cd.Problems, checkProblem{File: p.File, Line: p.Line, Message: p.Msg})
	}
	if def.ok() {
		agents := checkAgents(def, workspace, builtinDir)
		cd.Problems = append(cd.Problems, agents.Problems...)
		cd.Notices = append(cd.Notices, agents.Notices...)
		cd.Notices = append(cd.Notices, checkSkillNotices(def)...)
	}
	if def.ok() && len(cd.Problems) == 0 {
		cd.OK, cd.SHA256, cd.Description = true, def.SHA256, def.WF.Description
		for _, in := range def.WF.Inputs {
			cd.Inputs = append(cd.Inputs, in.Name)
		}
		if l := def.WF.Limit(workflow.BudgetLimit); l != nil {
			cd.BudgetUSD = l.Value
		}
	}
	return cd
}

// workspaceNames はワークスペースの定義の名前（.flywheel/flows/*.yaml と、flow.yaml を持つ */ の名前。重複を除いて昇順）。
// 置き場が無ければ空。置き場がシンボリックリンクのときも中を読み、定義ごとの検査（forbiddenDirProblems）で誤りにする。
func workspaceNames(workspace string) ([]string, error) {
	entries, err := os.ReadDir(FlowsDir(workspace))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		// 通常のファイルでないもの（シンボリックリンク・ディレクトリ）も名前に入れ、検査で誤りにする。
		if n, ok := strings.CutSuffix(e.Name(), ".yaml"); ok {
			names = append(names, n)
		} else if _, folder := workspaceDefinitionPaths(workspace, e.Name()); folder != "" {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

var kindLabels = map[string]string{
	kindReplace: "ワークスペース（システムの置き換え）",
	kindNew:     "ワークスペース（新しい名前）",
	kindBuiltin: "システム",
}

// writeCheckText は check のテキストの出力: 定義ごとに 1 行（名前・種別・結果・ハッシュの先頭 12 文字）と、通らない所を
// 「ファイル:行: 理由」で並べる。
func writeCheckText(env Env, doc checkDoc, none bool) {
	if none {
		logf(env.Stdout, "ワークスペースに定義は無い（%s の *.yaml と */flow.yaml）\n", FlowsDir(env.Workspace))
		return
	}
	for _, d := range doc.Definitions {
		result, hash := "通らなかった", "-"
		if d.OK {
			result = "通った"
			hash = d.SHA256
			if len(hash) > 12 {
				hash = hash[:12]
			}
		}
		line := fmt.Sprintf("%s\t%s\t%s\t%s", d.Name, kindLabels[d.Kind], result, hash)
		if d.upstreamNewer != "" { // 知らせは検査の結果ではない。通る・通らないも終了コードも変えない
			line += fmt.Sprintf("\t派生元より新しい標準が出た（%s）", d.upstreamNewer)
		}
		logf(env.Stdout, "%s\n", line)
		for _, p := range d.Problems {
			switch {
			case p.File == "":
				logf(env.Stdout, "  %s\n", p.Message)
			case p.Line > 0:
				logf(env.Stdout, "  %s:%d: %s\n", p.File, p.Line, p.Message)
			default:
				logf(env.Stdout, "  %s: %s\n", p.File, p.Message)
			}
		}
		if len(d.Notices) > 0 {
			logf(env.Stdout, "  知らせ（誤りではない）:\n")
			for _, n := range d.Notices {
				switch {
				case n.File == "":
					logf(env.Stdout, "    %s\n", n.Message)
				case n.Line > 0:
					logf(env.Stdout, "    %s:%d: %s\n", n.File, n.Line, n.Message)
				default:
					logf(env.Stdout, "    %s: %s\n", n.File, n.Message)
				}
			}
		}
	}
}
