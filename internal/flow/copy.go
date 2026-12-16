package flow

// 複製の口（flywheel flow copy）。システムかワークスペースのフローを、別の名前のフォルダーの形でワークスペースへ写す。
//
//	<ws>/.flywheel/flows/<新しい名前>/
//	  flow.yaml   元の定義の最上位の id だけを新しい名前にしたもの
//	  prompts/    定義が指すすべての指示文（元が実際に読むもの。同じ相対パス）
//	  agents/     agent が指すサブエージェントの定義の控え（agent を持つステップがあるときだけ）
//	  flow.json   表示名と派生元
//	  origin/     複製した時点の元の定義・指示文・サブエージェントの定義の控え
//
// 作りかけは置き場の外（<ws>/.flywheel/flow/）に作り、検査を通ってから置き場へ移す。途中で失敗しても置き場には何も残らない。
// 置いたファイルを Git へコミットしない。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// フォルダーの形の定義の中の、控えのディレクトリ（検査・実行・版のハッシュに使わない）。
const (
	agentCopiesDir = "agents"
	originDir      = "origin"
)

// CopyOptions は Copy に渡すもの。
type CopyOptions struct {
	// Source は複製の元の名前。委譲と同じ探し方（ワークスペースが先、無ければシステム）で解決する。
	Source string
	// Name は新しい内部の名前（nil なら <Source>-copy・-copy-2… の、使われていない最初のもの）。
	Name *string
	// DisplayName は新しい表示名（nil なら「<元の表示名> のコピー」・「… のコピー 2」… の、重ならない最初のもの）。
	DisplayName *string
	// JSON は標準出力を、できたフォルダーの絶対パスの 1 行でなく、複製の結果の JSON 1 つにする。
	JSON bool
}

// ErrCopySourceMissing は、複製の元がワークスペースにも組み込みにも無いこと。ErrCopyRefused は、元が複製できないこと
// （名前が規則に合わない・検査に落ちる・中身を読めない）。どちらも何も書かずに終わる。errors.Is で見分ける（文面は変えない）。
var (
	ErrCopySourceMissing = errors.New("flow: the copy source does not exist")
	ErrCopyRefused       = errors.New("flow: the copy source cannot be copied")
)

// kindError は文面を変えずに、種類（ErrCopy…）を errors.Is で見分けられるようにする。
type kindError struct{ kind, err error }

func (e kindError) Error() string   { return e.err.Error() }
func (e kindError) Unwrap() []error { return []error{e.err, e.kind} }

// copyLocks は、同じプロセスの中で、同じワークスペースの複製を 1 つずつにする鍵（ワークスペースの絶対パスごと）。内部の名前・表示名の番号を数えてから
// 置き場へ移すまでの間に、ほかの複製が同じ番号を取らないようにする。
var copyLocks sync.Map

func lockCopy(workspace string) (unlock func()) {
	v, _ := copyLocks.LoadOrStore(filepath.Clean(workspace), &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// copyDoc は copy --json の出力。
type copyDoc struct {
	// Name は新しい内部の名前、DisplayName は新しい表示名、Path はできたフォルダーの絶対パス。
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Path        string `json:"path"`
	// PromptsCopied は写した指示文の本数（サブエージェントの控えは数えない）。
	PromptsCopied int `json:"prompts_copied"`
	// SourceName は実際に複製した元の定義の内部の名前（派生元の記録 derived_from.name と同じ）。主の AI が codex のワークスペースでは、
	// 組み込みの impl-heavy を複製すると impl-heavy-codex になるので、頼まれた名前と違うことがある。
	SourceName string `json:"source_name"`
}

// 複製できなかったときの終了コード（標準出力には何も出さず、理由は標準エラーに出す）。元が無い・元が複製できないは、画面の複製の API が
// 失敗の種類を見分けるために分ける。それ以外の失敗は ExitFailed。
const (
	ExitCopySourceMissing = 3
	ExitCopyRefused       = 4
)

func copyExitCode(err error) int {
	switch {
	case errors.Is(err, ErrCopySourceMissing):
		return ExitCopySourceMissing
	case errors.Is(err, ErrCopyRefused):
		return ExitCopyRefused
	}
	return ExitFailed
}

// writeCopiedFile は複製の 1 ファイルを書く（試験が途中の失敗を起こすために差し替える）。
var writeCopiedFile = writeCopy

// Copy はフローを複製し、できたフォルダーの絶対パスを標準出力へ 1 行出す（o.JSON なら複製の結果の JSON 1 つ）。
// 複製できなければ、何も作らずに理由を標準エラーへ出して 0 でない終了コードで終わる。
func Copy(env Env, o CopyOptions) int {
	env = env.withDefaults()
	res, err := copyFlow(env, o)
	if err != nil {
		logf(env.Stderr, "flywheel flow: 複製しない: %v\n", err)
		return copyExitCode(err)
	}
	if o.JSON {
		return writeReadDoc(env, res)
	}
	logf(env.Stdout, "%s\n", res.Path)
	return ExitOK
}

func copyFlow(env Env, o CopyOptions) (copyDoc, error) {
	defer lockCopy(env.Workspace)()
	if !flowName.MatchString(o.Source) {
		return copyDoc{}, kindError{ErrCopyRefused, fmt.Errorf("フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", o.Source)}
	}
	if o.DisplayName != nil {
		if msg := newDisplayNameMsg(*o.DisplayName); msg != "" {
			return copyDoc{}, errors.New("--display-name: " + msg)
		}
	}
	// 置き場に置けないものがあると、複製が検査を通らない。置き場がシンボリックリンクなら、その先へ書かない。
	if ps := forbiddenDirProblems(env.Workspace); len(ps) > 0 {
		return copyDoc{}, problemsError("置き場が検査を通らない", ps)
	}
	// 元がフォルダーの形のワークスペースの定義なら、記録と skills/ を同じ時点で読むため、取り込みと同じ鍵を取る。
	if _, folder := workspaceDefinitionPaths(env.Workspace, o.Source); folder != "" {
		unlock, err := lockSave(filepath.Dir(folder))
		if err != nil {
			return copyDoc{}, err
		}
		defer unlock()
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		return copyDoc{}, fmt.Errorf("定義を検査できない（検査はプラグインのスクリプトとエージェントの実在も確かめる）: %w", err)
	}
	tmp, err := os.MkdirTemp("", "flywheel-flow-copy-")
	if err != nil {
		return copyDoc{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	layout, err := assets.Ensure(assets.FS, filepath.Join(tmp, "runtime"))
	if err != nil {
		return copyDoc{}, err
	}

	source, err := resolveDefinitionForEngine(env.Workspace, o.Source, layout.WorkflowDir, plugin.ScriptsDir, tmp, env.PrimaryEngine)
	if errors.Is(err, errNoDefinition) {
		return copyDoc{}, kindError{ErrCopySourceMissing, fmt.Errorf("フロー %q はワークスペース（%s）にもシステムにも無い", o.Source, FlowsDir(env.Workspace))}
	}
	if err != nil {
		return copyDoc{}, err
	}
	defer source.cleanup()
	if !source.ok() {
		return copyDoc{}, kindError{ErrCopyRefused, problemsError(fmt.Sprintf("元のフロー %q が検査を通らない", o.Source), source.Problems)}
	}
	if source.Source == runstate.DefinitionBuiltin {
		source.DisplayName = builtinDisplayName(source.Name)
	}

	name, err := newFlowName(env.Workspace, layout.WorkflowDir, o)
	if err != nil {
		return copyDoc{}, err
	}
	displayName, err := newDisplayName(env.Workspace, source.DisplayName, o.DisplayName)
	if err != nil {
		return copyDoc{}, err
	}
	files, execs, err := copiedFiles(source, plugin, name, flowMetaDoc{DisplayName: displayName, DerivedFrom: derivedFrom{
		Name: source.Name, DisplayName: source.DisplayName, Source: source.Source, Layout: source.Layout,
		ContentSHA256: source.ContentSHA256, Lineage: source.Lineage,
		FlywheelVersion: env.Version, CopiedAt: time.Now().UTC().Format(time.RFC3339),
	}, Skills: source.SkillRecords})
	if err != nil {
		return copyDoc{}, err
	}

	// 作りかけは、置き場と同じファイルシステムの、置き場の外に作る（置き場へは rename で移す）。
	parent := filepath.Join(env.Workspace, ".flywheel", "flow")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return copyDoc{}, err
	}
	staging, err := os.MkdirTemp(parent, ".copy-"+name+"-")
	if err != nil {
		return copyDoc{}, err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	// staging を仮のワークスペースにして、置く前の中身をそのまま検査する。
	built := filepath.Join(FlowsDir(staging), name)
	if err := writeFlowFolder(built, files, execs); err != nil {
		return copyDoc{}, err
	}
	checked, err := resolveDefinitionForEngine(staging, name, layout.WorkflowDir, plugin.ScriptsDir, tmp, env.PrimaryEngine)
	if err != nil {
		return copyDoc{}, err
	}
	defer checked.cleanup()
	if !checked.ok() {
		return copyDoc{}, problemsError("複製が検査を通らない（元の指示文は prompts/ の下に置く）", checked.Problems)
	}

	if err := os.MkdirAll(FlowsDir(env.Workspace), 0o755); err != nil {
		return copyDoc{}, err
	}
	switch used, err := flowNameInUse(env.Workspace, layout.WorkflowDir, name); {
	case err != nil:
		return copyDoc{}, err
	case used:
		return copyDoc{}, fmt.Errorf("名前 %q は使われている。上書きしない", name)
	}
	dst := filepath.Join(FlowsDir(env.Workspace), name)
	if err := os.Rename(built, dst); err != nil {
		return copyDoc{}, fmt.Errorf("%s へ置けない: %w", dst, err)
	}
	return copyDoc{Name: name, DisplayName: displayName, Path: dst, PromptsCopied: promptCount(files), SourceName: source.Name}, nil
}

// promptCount は複製のフォルダーに置く指示文（prompts/ の下のファイル）の本数。origin/ の控えは数えない。
func promptCount(files map[string][]byte) int {
	n := 0
	for rel := range files {
		if strings.HasPrefix(rel, workspacePromptsDir+"/") {
			n++
		}
	}
	return n
}

func problemsError(head string, ps workflow.Problems) error {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = "  " + p.String()
	}
	return fmt.Errorf("%s:\n%s", head, strings.Join(lines, "\n"))
}

// flowNameInUse は、内部の名前 name がシステムかワークスペースで使われているか。定義でないもの（flow.yaml の無い
// フォルダーなど）があるだけでも、上書きしないので使われている扱いにする。調べられなければ誤り。
func flowNameInUse(workspace, builtinDir, name string) (bool, error) {
	if hasBuiltin(builtinDir, name) {
		return true, nil
	}
	for _, p := range []string{filepath.Join(FlowsDir(workspace), name), filepath.Join(FlowsDir(workspace), name+".yaml")} {
		_, err := os.Lstat(p)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("名前 %q が使われているかを調べられない: %w", name, err)
		}
	}
	return false, nil
}

// newFlowName は複製の内部の名前を決める。
func newFlowName(workspace, builtinDir string, o CopyOptions) (string, error) {
	if o.Name != nil {
		name := *o.Name
		switch {
		case !flowName.MatchString(name):
			return "", fmt.Errorf("--name: フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", name)
		case isReservedFlowName(name):
			return "", fmt.Errorf("--name: %q は置き場で別の意味を持つので、フローの名前にできない", name)
		}
		used, err := flowNameInUse(workspace, builtinDir, name)
		if err != nil {
			return "", err
		}
		if used {
			return "", fmt.Errorf("--name: 名前 %q は使われている。上書きしない", name)
		}
		return name, nil
	}
	name := o.Source + "-copy"
	for n := 2; ; n++ {
		used, err := flowNameInUse(workspace, builtinDir, name)
		if err != nil || !used {
			return name, err
		}
		name = fmt.Sprintf("%s-copy-%d", o.Source, n)
	}
}

// newDisplayNameMsg は表示名が規則に合わなければ、その理由を返す。UTF-8 でない値は、flow.json に書くと別の文字に変わる。
func newDisplayNameMsg(s string) string {
	if !utf8.ValidString(s) {
		return "display_name が UTF-8 でない"
	}
	return displayNameMsg(s)
}

// takenDisplayNames はいまあるフロー（flow list と同じく 1 つの名前に 1 件）の表示名。
func takenDisplayNames(workspace string) (map[string]bool, error) {
	names, err := workspaceNames(workspace)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, name := range names {
		d := &definition{Name: name, DisplayName: name}
		if file, folder := workspaceDefinitionPaths(workspace, name); file == "" && folder != "" {
			_ = d.readFolder(FlowsDir(workspace)) // 検査を通らない定義も、読めた表示名は使われている
		}
		taken[d.DisplayName] = true
	}
	for _, name := range embeddedNames() {
		if !slices.Contains(names, name) {
			taken[builtinDisplayName(name)] = true
		}
	}
	return taken, nil
}

// newDisplayName は複製の表示名を決める。given は --display-name（nil なら元の表示名から作る）。
func newDisplayName(workspace, source string, given *string) (string, error) {
	taken, err := takenDisplayNames(workspace)
	if err != nil {
		return "", err
	}
	if given != nil {
		if taken[*given] {
			return "", fmt.Errorf("--display-name: 表示名 %q はほかのフローが使っている", *given)
		}
		return *given, nil
	}
	base := source + " のコピー"
	name := base
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s %d", base, n)
	}
	if msg := newDisplayNameMsg(name); msg != "" {
		return "", fmt.Errorf("元の表示名から作る表示名が使えない（%s）。--display-name で指定する", msg)
	}
	return name, nil
}

// flowMetaDoc は複製の口が書く flow.json。
type flowMetaDoc struct {
	DisplayName string      `json:"display_name"`
	DerivedFrom derivedFrom `json:"derived_from"`
	// Skills は元の flow.json の取り込んだスキルの記録（そのまま写す。無ければ書かない）。
	Skills map[string]skillRecord `json:"skills,omitempty"`
}

// copiedFiles は複製のフォルダーに置くファイル（フォルダーからのスラッシュ区切りの相対パス → 中身）と、実行権限を付けるファイルの相対パスの集合。
// 定義と指示文は、元を検査して版のハッシュを作ったときに読んだもの（source.WF のディレクトリ）から読む。
// 元がフォルダーの形のワークスペースの定義なら、skills/ の全部（どのステップも使わないものを含む）を実行権限ごと写す（origin/ には入れない）。
func copiedFiles(source *definition, plugin Plugin, name string, meta flowMetaDoc) (map[string][]byte, map[string]bool, error) {
	original, err := os.ReadFile(source.WF.Path)
	if err != nil {
		return nil, nil, fmt.Errorf("元の定義を読めない: %w", err)
	}
	rewritten, err := workflow.ReplaceID(original, name)
	if err != nil {
		return nil, nil, fmt.Errorf("元の定義の id を書き換えられない: %w", err)
	}
	var metaJSON bytes.Buffer
	enc := json.NewEncoder(&metaJSON)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		return nil, nil, err
	}
	files := map[string][]byte{
		folderDefinitionFile:                   rewritten,
		flowMetaFile:                           metaJSON.Bytes(),
		originDir + "/" + folderDefinitionFile: original,
	}
	// add は元から写すファイルを、フォルダーと origin/ の同じ相対パスに置く。
	add := func(rel, from string) error {
		data, err := os.ReadFile(from)
		if err != nil {
			return fmt.Errorf("%s を読めない: %w", rel, err)
		}
		files[rel], files[originDir+"/"+rel] = data, data
		return nil
	}
	execs := map[string]bool{}
	if source.Source == runstate.DefinitionWorkspace && source.Layout == layoutFolder && source.Path != "" {
		sks, err := collectAllSkills(filepath.Dir(source.Path))
		if err != nil {
			return nil, nil, kindError{ErrCopyRefused, err}
		}
		for _, f := range sks {
			files[f.Rel] = f.Data
			execs[f.Rel] = f.Exec
		}
	}
	mentioned := mentionedAgents(source.WF)
	// 元が利用者のスクリプトを指すときは、そのスクリプト（指す先から辿るものを含む）を同じ相対パスで写す（システムのスクリプトは写さない）。
	for rel, data := range source.userScripts {
		files[rel], files[originDir+"/"+rel] = data, data
	}
	for _, s := range source.WF.Steps {
		if s.Prompt != "" {
			rel := filepath.Clean(s.Prompt)
			if err := add(filepath.ToSlash(rel), filepath.Join(source.WF.Dir, rel)); err != nil {
				return nil, nil, err
			}
		}
		if s.Agent != "" {
			// 検査を通った定義の agent は、このプラグインの定義だけを指す。
			_, agent, _ := strings.Cut(s.Agent, ":")
			if slices.Contains(mentioned, agent) {
				continue // @名前 でも指す名前は、下で元が @名前 に使う定義だけを置く（無ければ置かない）
			}
			if err := add(agentCopiesDir+"/"+agent+".md", filepath.Join(plugin.AgentsDir, agent+".md")); err != nil {
				return nil, nil, err
			}
		}
	}
	// @名前 が指す定義のうち、元が実行に使うものを写す（agent: の控えと同じ名前なら、こちらが勝つ）。定義の無い名前は写さない。
	for _, name := range mentioned {
		if data, ok := usedAgentDefinition(source.WF, name); ok {
			rel := agentCopiesDir + "/" + name + ".md"
			files[rel], files[originDir+"/"+rel] = data, data
		}
	}
	return files, execs, nil
}

// writeFlowFolder は dir に files を書く。指示文が 1 つも無くても prompts/ は作る。
// execs の相対パスのファイルは、実行権限を付ける（スキルのスクリプト）。
func writeFlowFolder(dir string, files map[string][]byte, execs map[string]bool) error {
	for _, d := range []string{workspacePromptsDir, originDir} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return err
		}
	}
	for _, rel := range sortedKeys(files) {
		mode := promptCopyMode
		if execs[rel] {
			mode = promptCopyMode | 0o111
		}
		if err := writeCopiedFile(filepath.Join(dir, filepath.FromSlash(rel)), files[rel], mode); err != nil {
			return err
		}
	}
	return nil
}
