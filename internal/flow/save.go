package flow

// 保存の口（flywheel flow save <名前>）。フォルダーの形のワークスペースの定義（.flywheel/flows/<名前>/flow.yaml と prompts/）の、
// ステップの指示文（プロンプト）と上限（budget_usd・timeout・limits の値）だけを直して書く。標準入力から JSON 1 つ（saveInput）を読む。
//
//   - 書き先は、そのフォルダーの flow.yaml と、ステップの prompt: が指す prompts/ のファイルだけ。prompt: の値・origin/・agents/・
//     flow.json・ほかのフロー・共有の置き場・システムの指示文には書かない。新しいファイルは作らない。
//   - YAML は変えた値の部分だけを置き換える（workflow.SetScalars）。コメント・キーの並び・ほかのステップのバイトは変わらない。
//   - 保存後の中身を置き場の外（<ws>/.flywheel/flow/）にフォルダーの形で並べ、組み込みと同じ検査にかける。通ったときだけ、
//     元のファイルを一時ファイルからの置き換えで書く。誤りの場所は、人が直す元の flow.yaml・prompts/ のパスへ置き換えて返す。
//     いまの定義が検査を通らなくても、保存後の定義が通れば保存できる。
//   - 並びの変更（ステップの追加・削除・on・when）・システムのフロー・1 ファイルの定義・シンボリックリンクを含む道筋・
//     送られたバージョンと違う定義は、何も書かずに断る。中身の変わらない保存は書かずに unchanged を返す。
//
// Git のコミット・作業ログは core が持つ。バージョンの照合は、この口が flock（フォルダーに掛ける）の中で行って競合（終了コード 6）を返す。
// 照合と書き込みを同じ鍵の中に置かないと、照らしてから書くまでの間に別の保存が入るため（仕様の「core がバージョンの照合を持つ」と
// 分担が違う。PR の「仕様への指摘」に書いた）。core は version を読み取りの口（flow show）から取って渡し、競合を 409 へ写す。
// 書き換え前の中身は出力の previous に返す。core が作業ログの失敗でファイルを戻すときの材料になる。
//
// いまの flow.yaml が構文として読めない（workflow.Parse が落ちる）ときは、直しを当てる位置を引けないので断る（終了コード 5）。
// 「いまの定義が検査を通らなくても保存できる」が成り立つのは、構文を読めたうえで、指示文や @名前 の検査が落ちる場合まで
// （これも PR の「仕様への指摘」に書いた）。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 保存できなかったときの終了コード。標準出力には、検査の誤り（ExitSaveProblems）だけ JSON を出す。
// それ以外の理由は標準エラーに出す。ExitFailed は読み書きの失敗など、内部の誤り。
const (
	ExitSaveRefused   = 4 // 本文・対象が保存の規則に合わない（並びの変更・システム・1 ファイルの定義・シンボリックリンクなど）
	ExitSaveProblems  = 5 // 保存後の定義が検査を通らない（標準出力に problems）
	ExitSaveConflict  = 6 // 送られたバージョンが、いまの定義のバージョンと違う
	maxSavePromptSize = 1 << 20
)

// SaveOptions は Save に渡すもの。
type SaveOptions struct {
	// Name は保存するフローの内部の名前。
	Name string
	// Input は標準入力（saveInput の JSON 1 つ）。
	Input io.Reader
}

// saveInput は保存の入力。受け付ける欄だけを持つ（未知の欄は誤り）。
type saveInput struct {
	// Version は読んだときの定義のバージョン（flow show の definition_version）。
	Version string `json:"version"`
	// Steps はステップの名前 → 直し。値が null（外す指定）なら誤り。
	Steps map[string]json.RawMessage `json:"steps"`
	// Limits は limits の名前 → 値。
	// 値が null（外す指定）なら誤り。
	Limits map[string]*float64 `json:"limits"`
}

// saveStepEdit はステップ 1 つの直し。書いた欄だけを直す。
type saveStepEdit struct {
	Prompt    *string  `json:"prompt"`
	BudgetUSD *float64 `json:"budget_usd"`
	Timeout   *string  `json:"timeout"`
}

// saveDoc は save の出力（標準出力に JSON 1 つ）。
type saveDoc struct {
	// Unchanged は、中身の変わらない保存（何も書かない）。
	Unchanged bool `json:"unchanged"`
	// Version は保存後のバージョン（unchanged なら送られたバージョンと同じ）。
	Version string `json:"version"`
	// Changes は変えた項目（定義のステップの順→limits の順）。
	Changes []saveChange `json:"changes"`
	// Files は書いたファイルの絶対パス。
	Files []string `json:"files"`
	// Previous は書き換える前の中身（Files と同じ順。JSON では base64）。core が、作業ログの失敗でファイルを戻すのに使う。
	Previous []savedFile `json:"previous"`
}

// savedFile は書いたファイル 1 つの、書き換え前の中身。
type savedFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	// Written は書いた中身の sha256。core が戻すとき、いまの中身がこれと違えば（別の保存が後から入った）戻さない。
	Written string `json:"written_sha256"`
}

// saveChange は変えた項目 1 つ。Item は <ステップ>.prompt・<ステップ>.budget_usd・<ステップ>.timeout・limits.<名前>。
// 上限の Before・After は値の文字列（書いていなければ Before は null）。プロンプトは Path にワークスペースからの相対パス、
// Before・After に中身の sha256（全文は返さない）。
type saveChange struct {
	Item   string  `json:"item"`
	Path   *string `json:"path"`
	Before *string `json:"before"`
	After  *string `json:"after"`
}

// saveError は保存を断った理由。
type saveError struct {
	code     int
	msg      string
	problems []readProblem
}

func (e *saveError) Error() string { return e.msg }

func refused(format string, a ...any) error {
	return &saveError{code: ExitSaveRefused, msg: fmt.Sprintf(format, a...)}
}

// Save は保存を行い、結果の JSON を標準出力へ出す。断ったときは何も書かずに 0 でない終了コード（ExitSave…）で終わる。
func Save(env Env, o SaveOptions) int {
	env = env.withDefaults()
	doc, err := saveFlow(env, o)
	var se *saveError
	switch {
	case errors.As(err, &se):
		if se.code == ExitSaveProblems {
			_ = writeReadDoc(env, struct {
				Problems []readProblem `json:"problems"`
			}{se.problems})
		}
		logf(env.Stderr, "flywheel flow: 保存しない: %s\n", se.msg)
		return se.code
	case err != nil:
		logf(env.Stderr, "flywheel flow: 保存しない: %v\n", err)
		return ExitFailed
	}
	return writeReadDoc(env, doc)
}

// 時間の上限に書ける文字（YAML の値としてそのまま書ける、Go の時間の書き方）。
var reSaveDuration = regexp.MustCompile(`^[0-9a-z.]+$`)

// plannedEdit は 1 つの項目の直し。
type plannedEdit struct {
	change saveChange
	scalar *workflow.ScalarEdit
}

func saveFlow(env Env, o SaveOptions) (saveDoc, error) {
	if !flowName.MatchString(o.Name) {
		return saveDoc{}, refused("フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", o.Name)
	}
	in, steps, err := readSaveInput(o.Input)
	if err != nil {
		return saveDoc{}, err
	}
	ws := env.Workspace
	// 置き場の道筋のシンボリックリンクと、定義の形（フォルダーの形のカスタムのフローだけ保存できる）。
	if err := noSymlinkPath(ws, ".flywheel", "flows", o.Name); err != nil {
		return saveDoc{}, err
	}
	file, folder := workspaceDefinitionPaths(ws, o.Name)
	switch {
	case file != "" && folder != "":
		return saveDoc{}, refused("同じ名前の定義が、ファイルの形とフォルダーの形の両方にある。どちらか片方だけにする")
	case file != "":
		return saveDoc{}, refused("%q は 1 ファイルの定義で、共有のプロンプトを使うので画面では直せない。複製して直す", o.Name)
	case folder == "":
		return saveDoc{}, refused("フロー %q はワークスペースのフォルダーの形の定義でない（システムのフローは直せない。複製して直す）", o.Name)
	}
	dir := filepath.Join(FlowsDir(ws), o.Name)

	unlock, err := lockSave(dir)
	if err != nil {
		return saveDoc{}, err
	}
	defer unlock()

	current, err := folderVersion(dir)
	if err != nil {
		return saveDoc{}, err
	}
	if in.Version != current {
		return saveDoc{}, &saveError{code: ExitSaveConflict, msg: "ほかの経路で定義が先に変わっている。読み直して、最新の内容で操作し直してください"}
	}

	yamlData, found, problem := readWorkspaceFile(dir, folderDefinitionFile)
	if problem != nil {
		return saveDoc{}, refused("%s: %s", problem.File, problem.Msg)
	}
	if !found {
		return saveDoc{}, refused("%s が無い", folder)
	}
	wf, err := workflow.Parse(folder, yamlData)
	if err != nil {
		return saveDoc{}, &saveError{code: ExitSaveProblems, msg: "いまの定義の構文を読めないので、直しを当てられない", problems: readProblems(asProblems(folder, err))}
	}

	plan, newPrompts, err := planSave(dir, wf, in, steps)
	if err != nil {
		return saveDoc{}, err
	}
	if len(plan) == 0 {
		return saveDoc{Unchanged: true, Version: current, Changes: []saveChange{}, Files: []string{}, Previous: []savedFile{}}, nil
	}
	newYAML := yamlData
	var scalars []workflow.ScalarEdit
	for _, p := range plan {
		if p.scalar != nil {
			scalars = append(scalars, *p.scalar)
		}
	}
	if len(scalars) > 0 {
		if newYAML, err = workflow.SetScalars(yamlData, scalars); err != nil {
			return saveDoc{}, refused("定義を書き換えられない: %v", err)
		}
	}

	if err := checkSaved(env, o.Name, dir, newYAML, newPrompts); err != nil {
		return saveDoc{}, err
	}

	files := map[string][]byte{}
	if len(scalars) > 0 {
		files[folderDefinitionFile] = newYAML
	}
	for rel, data := range newPrompts {
		files[rel] = data
	}
	written, previous, err := writeSavedFiles(dir, files)
	if err != nil {
		return saveDoc{}, err
	}
	version, err := folderVersion(dir)
	if err != nil {
		// 書いた後にバージョンを作れなければ、結果を返せない（core が作業ログを残せない）ので、書いたファイルを元へ戻す。
		for _, b := range slices.Backward(previous) {
			_ = replaceFile(b.Path, b.Content, 0o644)
		}
		return saveDoc{}, err
	}
	doc := saveDoc{Version: version, Changes: []saveChange{}, Files: written, Previous: previous}
	for _, p := range plan {
		doc.Changes = append(doc.Changes, p.change)
	}
	return doc, nil
}

// readSaveInput は標準入力の JSON を、未知の欄・本文の後ろの続き・外す指定（null のステップ）を断って読む。
func readSaveInput(r io.Reader) (saveInput, map[string]saveStepEdit, error) {
	var in saveInput
	if r == nil {
		return in, nil, refused("入力が無い")
	}
	dec := json.NewDecoder(io.LimitReader(r, 64<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, nil, refused("入力が正しい形でない: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return in, nil, refused("入力の後ろに続きがある")
	}
	steps := map[string]saveStepEdit{}
	for id, raw := range in.Steps {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return in, nil, refused("ステップ %q は null（外す指定）。並びは直せない", id)
		}
		var e saveStepEdit
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(&e); err != nil {
			return in, nil, refused("ステップ %q の直しが正しい形でない（直せるのは prompt・budget_usd・timeout だけ）: %v", id, err)
		}
		steps[id] = e
	}
	return in, steps, nil
}

// planSave は入力を定義に照らし、実際に変わる項目（定義の順）と、書き換える指示文（prompts/ の相対パス → 新しい中身）を返す。
func planSave(dir string, wf *workflow.Workflow, in saveInput, edits map[string]saveStepEdit) ([]plannedEdit, map[string][]byte, error) {
	known := map[string]*workflow.Step{}
	for _, s := range wf.Steps {
		known[s.ID] = s
	}
	for id := range edits {
		if known[id] == nil {
			return nil, nil, refused("ステップ %q は定義に無い（ステップは足せない）", id)
		}
	}
	sent, cur := map[string][]byte{}, map[string][]byte{}
	var plan []plannedEdit
	str := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, s := range wf.Steps {
		e, ok := edits[s.ID]
		if !ok {
			continue
		}
		if e.Prompt != nil {
			change, err := planPrompt(dir, s, *e.Prompt, sent, cur)
			if err != nil {
				return nil, nil, err
			}
			if change != nil {
				plan = append(plan, plannedEdit{change: *change})
			}
		}
		if e.BudgetUSD != nil {
			v := *e.BudgetUSD
			switch {
			case s.Kind != "llm":
				return nil, nil, refused("ステップ %q（%s）は budget_usd を持たない", s.ID, s.Kind)
			case !(v > 0) || math.IsInf(v, 0) || math.IsNaN(v):
				return nil, nil, refused("ステップ %q の budget_usd は 0 より大きい数にする", s.ID)
			case s.BudgetUSD == 0:
				return nil, nil, refused("ステップ %q は budget_usd を書いていないので、直せない（値の書き換えだけ行う）", s.ID)
			case v != s.BudgetUSD:
				plan = append(plan, plannedEdit{
					change: saveChange{Item: s.ID + ".budget_usd", Before: strPtr(str(s.BudgetUSD)), After: strPtr(str(v))},
					scalar: &workflow.ScalarEdit{Path: []string{"steps", s.ID, "budget_usd"}, Value: str(v)},
				})
			}
		}
		if e.Timeout != nil {
			d, err := time.ParseDuration(*e.Timeout)
			switch {
			case s.Kind != "llm" && s.Kind != "command":
				return nil, nil, refused("ステップ %q（%s）は timeout を持たない", s.ID, s.Kind)
			case err != nil || d <= 0 || !reSaveDuration.MatchString(*e.Timeout):
				return nil, nil, refused("ステップ %q の timeout %q は 90s・30m のような 0 より長い時間にする", s.ID, *e.Timeout)
			case s.Timeout == 0:
				return nil, nil, refused("ステップ %q は timeout を書いていないので、直せない（値の書き換えだけ行う）", s.ID)
			case d != s.Timeout:
				plan = append(plan, plannedEdit{
					change: saveChange{Item: s.ID + ".timeout", Before: strPtr(s.Timeout.String()), After: strPtr(d.String())},
					scalar: &workflow.ScalarEdit{Path: []string{"steps", s.ID, "timeout"}, Value: *e.Timeout},
				})
			}
		}
	}
	for name, p := range in.Limits {
		if p == nil {
			return nil, nil, refused("limits.%s は null（外す指定）。上限は外せない", name)
		}
	}
	for _, l := range wf.Limits {
		p, ok := in.Limits[l.Name]
		if !ok {
			continue
		}
		v := *p
		switch {
		case l.Name == workflow.BudgetLimit:
			return nil, nil, refused("limits.%s はフロー全体の予算で、直せない", l.Name)
		case v < 0 || math.IsInf(v, 0) || math.IsNaN(v) || (l.Integer && v != math.Trunc(v)):
			return nil, nil, refused("limits.%s は 0 以上の数（整数の上限は整数）にする", l.Name)
		case v != l.Value:
			text := str(v)
			plan = append(plan, plannedEdit{
				change: saveChange{Item: "limits." + l.Name, Before: strPtr(str(l.Value)), After: strPtr(text)},
				scalar: &workflow.ScalarEdit{Path: []string{"limits", l.Name}, Value: text},
			})
		}
	}
	for name := range in.Limits {
		if wf.Limit(name) == nil {
			return nil, nil, refused("limits.%s は定義に無い", name)
		}
	}
	newPrompts := map[string][]byte{}
	for rel, text := range sent {
		if !bytes.Equal(text, cur[rel]) {
			newPrompts[rel] = text
		}
	}
	return plan, newPrompts, nil
}

func strPtr(s string) *string { return &s }

// planPrompt はステップの指示文の直し 1 つを確かめ、sent（送られた文。指示文の相対パス → 文）と cur（いまの中身）へ入れる。
// いまの中身と違うときだけ、変更の記録を返す。同じファイルを指す複数のステップへ違う文は送れない。
func planPrompt(dir string, s *workflow.Step, text string, sent, cur map[string][]byte) (*saveChange, error) {
	if s.Kind != "llm" || s.Prompt == "" {
		return nil, refused("ステップ %q は指示文（prompt）を持たない", s.ID)
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, refused("ステップ %q の指示文が UTF-8 のテキストでない", s.ID)
	}
	if len(text) > maxSavePromptSize {
		return nil, refused("ステップ %q の指示文が大きすぎる（上限 %d バイト）", s.ID, maxSavePromptSize)
	}
	found := locatePrompt(layoutFolder, dir, "", s.Prompt)
	switch {
	case found.outside:
		return nil, refused("ステップ %q の prompt %q はフォルダーの外を指す", s.ID, s.Prompt)
	case found.notUnderPrompts:
		return nil, refused("ステップ %q の prompt %q はフォルダーの prompts/ の下を指さない", s.ID, s.Prompt)
	case found.problem != nil:
		return nil, refused("%s: %s", found.problem.File, found.problem.Msg)
	case found.file == "":
		return nil, refused("ステップ %q の指示文 %s が無い（新しいファイルは作らない）", s.ID, found.rel)
	}
	rel := filepath.ToSlash(found.rel)
	if prev, ok := sent[rel]; ok && prev != nil && !bytes.Equal(prev, []byte(text)) {
		return nil, refused("%s は複数のステップが指すのに、違う文が送られた", rel)
	}
	sent[rel], cur[rel] = []byte(text), found.data
	if bytes.Equal(found.data, []byte(text)) {
		return nil, nil
	}
	return &saveChange{
		Item: s.ID + ".prompt", Path: strPtr(filepath.ToSlash(filepath.Join(".flywheel", "flows", filepath.Base(dir), found.rel))),
		Before: strPtr(sha256Hex(found.data)), After: strPtr(sha256Hex([]byte(text))),
	}, nil
}

// checkSaved は保存後の中身を置き場の外（<ws>/.flywheel/flow/）にフォルダーの形で並べ、組み込みと同じ検査にかける。
// 通らなければ、誤りの場所を元のファイルのパスへ置き換えた誤りを返す。
func checkSaved(env Env, name, dir string, yamlData []byte, prompts map[string][]byte) error {
	ws := env.Workspace
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		return fmt.Errorf("定義を検査できない（検査はプラグインのスクリプトとエージェントの実在も確かめる）: %w", err)
	}
	tmp, err := os.MkdirTemp("", "flywheel-flow-save-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	layout, err := assets.Ensure(assets.FS, filepath.Join(tmp, "runtime"))
	if err != nil {
		return err
	}
	parent := filepath.Join(ws, ".flywheel", "flow")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".save-"+name+"-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	built := filepath.Join(FlowsDir(staging), name)
	if err := copyFlowFolder(dir, built); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(built, folderDefinitionFile), yamlData, 0o644); err != nil {
		return err
	}
	for rel, data := range prompts {
		if err := os.WriteFile(filepath.Join(built, filepath.FromSlash(rel)), data, 0o644); err != nil {
			return err
		}
	}
	d, err := resolveDefinitionForEngine(staging, name, layout.WorkflowDir, plugin.ScriptsDir, tmp, env.PrimaryEngine)
	if err != nil {
		return err
	}
	defer d.cleanup()
	problems := slices.Clone(d.Problems)
	if d.ok() {
		// flow check と同じく、@名前 が指すサブエージェントの定義の中身と長さも確かめる（知らせは検査の結果に入れない）。
		for _, p := range checkAgents(d, staging, layout.WorkflowDir).Problems {
			problems = append(problems, workflow.Problem{File: p.File, Line: p.Line, Msg: p.Message})
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return &saveError{code: ExitSaveProblems, msg: "保存後の定義が検査を通らない", problems: readProblems(remapSaveProblems(problems, staging, ws, layout.WorkflowDir))}
}

// remapSaveProblems は検査の誤りの場所を、一時の場所のパスから元のファイルのパスへ置き換える（システムの資材のパスは相対にする）。
func remapSaveProblems(ps workflow.Problems, staging, ws, builtinDir string) workflow.Problems {
	out := make(workflow.Problems, 0, len(ps))
	for _, p := range ps {
		p.File = strings.Replace(p.File, staging, ws, 1)
		p.Msg = strings.ReplaceAll(p.Msg, staging, ws)
		p.File = strings.TrimPrefix(p.File, builtinDir+string(filepath.Separator))
		p.Msg = strings.ReplaceAll(p.Msg, builtinDir+string(filepath.Separator), "")
		out = append(out, p)
	}
	return out
}

func readProblems(ps workflow.Problems) []readProblem {
	out := []readProblem{}
	for _, p := range ps {
		rp := readProblem{File: p.File, Message: p.Msg}
		if p.Line > 0 {
			line := p.Line
			rp.Line = &line
		}
		out = append(out, rp)
	}
	return out
}

// copyFlowFolder はフローのフォルダー（origin/ を除く）を dst へ写す。シンボリックリンクと通常でないものは、検査と同じく誤りにする。
func copyFlowFolder(src, dst string) error {
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == originDir && e.IsDir() {
			return filepath.SkipDir
		}
		if msg := irregularMsgOf(e); msg != "" {
			return &saveError{code: ExitSaveProblems, msg: "保存後の定義が検査を通らない",
				problems: []readProblem{{File: p, Message: msg}}}
		}
		target := filepath.Join(dst, rel)
		if e.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func irregularMsgOf(e fs.DirEntry) string {
	switch {
	case e.Type()&fs.ModeSymlink != 0:
		return msgSymlink
	case !e.IsDir() && !e.Type().IsRegular():
		return "通常のファイルでない"
	}
	return ""
}

// writeSavedFiles はフォルダー dir の下の files（dir からの相対パス → 中身）を、一時ファイルへ書いてから置き換える。
// 途中で失敗したら、置き換え済みのファイルを元の中身へ戻す。書いたファイルの絶対パスを返す。
func writeSavedFiles(dir string, files map[string][]byte) ([]string, []savedFile, error) {
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	slices.Sort(rels)
	type backup struct {
		path string
		data []byte
		mode os.FileMode
	}
	var done []backup
	restore := func() {
		for _, b := range slices.Backward(done) {
			_ = replaceFile(b.path, b.data, b.mode)
		}
	}
	var written []string
	var previous []savedFile
	for _, rel := range rels {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		fi, err := os.Lstat(p)
		if err != nil {
			restore()
			return nil, nil, err
		}
		if msg := irregularMsg(fi); msg != "" {
			restore()
			return nil, nil, refused("%s: %s", p, msg)
		}
		old, err := os.ReadFile(p)
		if err != nil {
			restore()
			return nil, nil, err
		}
		if err := replaceFile(p, files[rel], fi.Mode().Perm()); err != nil {
			restore()
			return nil, nil, err
		}
		done = append(done, backup{p, old, fi.Mode().Perm()})
		written = append(written, p)
		previous = append(previous, savedFile{Path: p, Content: old, Written: sha256Hex(files[rel])})
	}
	return written, previous, nil
}

// replaceFile は p を、同じディレクトリの一時ファイルから置き換える（途中で落ちても、半分だけ書けたファイルを残さない）。
func replaceFile(p string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".save-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, mode)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// noSymlinkPath は ws の下の parts の道筋（先頭から 1 つずつ）にシンボリックリンクがあれば誤りにする。無い部分は見ない。
func noSymlinkPath(ws string, parts ...string) error {
	cur := ws
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return refused("%s: %s", cur, msgSymlink)
		}
	}
	return nil
}

// lockSave はそのフローのフォルダーの保存を 1 つずつにする鍵（プロセスをまたぐ flock。フォルダーそのものに掛けるので、ワークスペースに
// 鍵のファイルを作らない）。バージョンを照らしてから書くまでの間に、ほかの保存が入らない。
func lockSave(dir string) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// folderVersion はフォルダーの形の定義のバージョン: flow.yaml と prompts/ の下の全部のファイルの、パスと中身から作るハッシュ。
// 定義が検査を通らなくても作る（検査の結果の sha256 は通らないと空になる）。シンボリックリンクはたどらず、リンク先の文字を材料にする。
func folderVersion(dir string) (string, error) {
	var files []contentFile
	add := func(p, rel string) error {
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			files = append(files, contentFile{rel, []byte("symlink:" + target)})
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			files = append(files, contentFile{rel, b})
		case !fi.IsDir():
			files = append(files, contentFile{rel, []byte("irregular:" + fi.Mode().String())})
		}
		return nil
	}
	if err := add(filepath.Join(dir, folderDefinitionFile), folderDefinitionFile); err != nil {
		return "", err
	}
	promptsDir := filepath.Join(dir, workspacePromptsDir)
	if fi, err := os.Lstat(promptsDir); err == nil && fi.IsDir() {
		err := filepath.WalkDir(promptsDir, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			return add(p, filepath.ToSlash(rel))
		})
		if err != nil {
			return "", err
		}
	} else if err == nil {
		files = append(files, contentFile{workspacePromptsDir, []byte("not-a-directory")})
	}
	return contentHash(files), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
