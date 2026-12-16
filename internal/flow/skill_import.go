package flow

// スキルの取り込みの口（flywheel flow skill-import <フロー> <スキルのフォルダー> [--name <名前>] [--json]）。設計は docs/features/flow-skills.md の機能要件 1・2。
//
// フォルダーの形のカスタムのフローの skills/<名前>/ へスキルのフォルダーをコピーし、flow.json の skills にコピー元を記録する。
// 作りかけは <ws>/.flywheel/flow/ の下（flow copy と同じ）へそろえてから rename で置く。書く間は画面の保存と同じ鍵（lockSave）を、空くまで待って取る。
// flow.yaml・prompts/ は書き換えず、Git へコミットせず、スキルの中のスクリプトは動かさない。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// SkillImportOptions は SkillImport に渡すもの。
type SkillImportOptions struct {
	// Flow は取り込む先のフローの名前（フォルダーの形のカスタムのフロー）。
	Flow string
	// Dir はスキルのフォルダー（相対パスなら作業ディレクトリから）。
	Dir string
	// Name はスキルの名前（nil ならコピー元のフォルダーの名前）。
	Name *string
	// JSON は結果を、テキストでなく JSON 1 つにする。
	JSON bool
}

// 知らせの種類（skillNotice.Kind）。動かないおそれの種類は skill_notices.go。
const (
	noticeUpdateUnreachable = "update_unreachable"
)

// skillNotice は取り込みの結果の知らせ 1 件。
type skillNotice struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// File・Line・Match は動かないおそれの知らせの、見つけた場所（スキルのフォルダーからの相対パス・行・見つけた文字列）。更新を知らせられない場所では出ない。
	File  string `json:"file,omitempty"`
	Line  int    `json:"line,omitempty"`
	Match string `json:"match,omitempty"`
	// Guide は直し方の案内。
	Guide string `json:"guide"`
}

// skillImportFile は取り込みでコピーしたファイル 1 件。Path はスキルのフォルダーからの相対パス。
type skillImportFile struct {
	Path       string `json:"path"`
	Executable bool   `json:"executable"`
}

// skillImportDoc は取り込みの結果（テキストと --json が同じ内容を出す）。
type skillImportDoc struct {
	Flow string `json:"flow"`
	Name string `json:"name"`
	// Path は取り込んだ場所（<フロー>/skills/<名前>/ の絶対パス）。
	Path string `json:"path"`
	// Source は記録したコピー元（ホームの下なら ~/ で始める）。
	Source        string            `json:"source"`
	ContentSHA256 string            `json:"content_sha256"`
	Files         []skillImportFile `json:"files"`
	Notices       []skillNotice     `json:"notices"`
	// StepLine はステップに書く 1 行（skills: [<名前>]）。
	StepLine string `json:"step_line"`
	// Cautions は取り込みの後の心得（1 件 1 行）。
	Cautions []string `json:"cautions"`
}

// skillImportCautions は結果に必ず添える心得。
var skillImportCautions = []string{
	"フロー固有の指示は、取り込んだスキルではなくステップの指示文に書く（スキルを書き換えると、コピー元との差分が読みにくくなる）。",
	"スキルの中の秘密の値（隠しファイルを含む）もワークスペースに写り、フローのフォルダーが Git に入ると、コミットに入るおそれがある。",
}

// skillImportWaiting は、取り込みが書く前の確かめを終え、鍵を取りに行く直前に呼ばれる（試験が待ち合わせに使う。本番では空）。
var skillImportWaiting func()

// writeSkillMeta は flow.json を置き換える（試験が書けない場合を起こすために差し替える）。
var writeSkillMeta = replaceFile

// SkillImport はスキルを取り込み、結果を標準出力へ出す。取り込めなければ、フローのフォルダーを変えずに理由を標準エラーへ出して 0 でない終了コードで終わる。
func SkillImport(env Env, o SkillImportOptions) int {
	env = env.withDefaults()
	doc, err := importSkill(env, o)
	if err != nil {
		logf(env.Stderr, "flywheel flow: 取り込まない: %v\n", err)
		return ExitFailed
	}
	if o.JSON {
		return writeReadDoc(env, doc)
	}
	logf(env.Stdout, "%s", doc.text())
	return ExitOK
}

func (d skillImportDoc) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "取り込んだ場所: %s\n", d.Path)
	fmt.Fprintf(&b, "コピー元: %s\n", d.Source)
	fmt.Fprintf(&b, "コピーしたファイル（%d 件）:\n", len(d.Files))
	for _, f := range d.Files {
		if f.Executable {
			fmt.Fprintf(&b, "  %s（実行権限あり）\n", f.Path)
		} else {
			fmt.Fprintf(&b, "  %s\n", f.Path)
		}
	}
	if len(d.Notices) > 0 {
		b.WriteString("知らせ:\n")
		for _, n := range d.Notices {
			fmt.Fprintf(&b, "  [%s] %s\n    案内: %s\n", n.Kind, n.Message, n.Guide)
		}
	}
	fmt.Fprintf(&b, "ステップに書く 1 行:\n  %s\n", d.StepLine)
	for _, c := range d.Cautions {
		fmt.Fprintf(&b, "注意: %s\n", c)
	}
	return b.String()
}

func importSkill(env Env, o SkillImportOptions) (skillImportDoc, error) {
	ws := env.Workspace
	if !flowName.MatchString(o.Flow) {
		return skillImportDoc{}, fmt.Errorf("フローの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ）", o.Flow)
	}
	// 取り込む先は、フォルダーの形のカスタムのフローだけ。
	if err := noSymlinkPath(ws, ".flywheel", "flows", o.Flow); err != nil {
		return skillImportDoc{}, err
	}
	file, folder := workspaceDefinitionPaths(ws, o.Flow)
	switch {
	case file != "" && folder != "":
		return skillImportDoc{}, errors.New("同じ名前の定義が、ファイルの形とフォルダーの形の両方にある。どちらか片方だけにする")
	case file != "":
		return skillImportDoc{}, fmt.Errorf("%q は 1 ファイルの形のフローで、スキルを置けない。flywheel flow copy で複製してから取り込む", o.Flow)
	case folder == "" && slices.Contains(embeddedNames(), o.Flow):
		return skillImportDoc{}, fmt.Errorf("%q は flywheel に付いてくるフロー（システムのフロー）で、スキルを置けない。flywheel flow copy で複製してから取り込む", o.Flow)
	case folder == "":
		return skillImportDoc{}, fmt.Errorf("フロー %q はワークスペースのフォルダーの形の定義でない（%s）", o.Flow, FlowsDir(ws))
	}
	flowDir := filepath.Join(FlowsDir(ws), o.Flow)
	if ps := dirProblems(flowDir); len(ps) > 0 {
		return skillImportDoc{}, problemsError("取り込む先のフローのフォルダーが使えない", ps)
	}

	src, err := absFrom(env, o.Dir)
	if err != nil {
		return skillImportDoc{}, err
	}
	name := filepath.Base(src)
	if o.Name != nil {
		name = *o.Name
	}
	if !flowName.MatchString(name) {
		hint := "合わなければ --name で付ける"
		if o.Name != nil {
			hint = "--name の値を直す"
		}
		return skillImportDoc{}, fmt.Errorf("スキルの名前 %q は使えない（英小文字で始まり、英小文字・数字・- だけ。%s）", name, hint)
	}
	switch fi, err := os.Lstat(src); {
	case errors.Is(err, os.ErrNotExist):
		return skillImportDoc{}, fmt.Errorf("コピー元 %s が無い", src)
	case err != nil:
		return skillImportDoc{}, fmt.Errorf("コピー元 %s を読めない: %w", src, err)
	case !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0:
		return skillImportDoc{}, fmt.Errorf("コピー元 %s がフォルダーでない", src)
	}
	files, ps := collectSkillFiles(src)
	if len(ps) > 0 {
		return skillImportDoc{}, problemsError("コピー元のスキルを取り込めない", ps)
	}
	if _, ok := skillMD(files); !ok {
		return skillImportDoc{}, fmt.Errorf("コピー元 %s の直下に SKILL.md が無い", src)
	}
	material := make([]contentFile, len(files))
	for i, f := range files {
		material[i] = contentFile{Path: f.Rel, Data: f.Data}
	}
	rec := skillRecord{
		Source: shortenHome(env, src), ContentSHA256: contentHash(material),
		ImportedAt: time.Now().UTC().Format(time.RFC3339), FlywheelVersion: env.Version,
	}

	// 作りかけは置き場の外（flow copy と同じ <ws>/.flywheel/flow/）に作る。
	parent := filepath.Join(ws, ".flywheel", "flow")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return skillImportDoc{}, err
	}
	staging, err := os.MkdirTemp(parent, ".skill-import-"+name+"-")
	if err != nil {
		return skillImportDoc{}, err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	built := filepath.Join(staging, name)
	for _, f := range files {
		if err := writeSkillFile(filepath.Join(built, filepath.FromSlash(f.Rel)), f); err != nil {
			return skillImportDoc{}, err
		}
	}

	if skillImportWaiting != nil {
		skillImportWaiting()
	}
	unlock, err := lockSave(flowDir)
	if err != nil {
		return skillImportDoc{}, err
	}
	defer unlock()

	// 以降は鍵を取った後（待っている間にほかの処理が変えた中身を取りこぼさない）。
	skillsDir := filepath.Join(flowDir, workspaceSkillsDir)
	if ps := dirProblems(skillsDir); len(ps) > 0 {
		return skillImportDoc{}, problemsError("取り込む先の skills/ が使えない", ps)
	}
	dst := filepath.Join(skillsDir, name)
	if _, err := os.Lstat(dst); err == nil {
		return skillImportDoc{}, fmt.Errorf("同じ名前のスキル %q が既にある（%s）。上書きしない", name, dst)
	} else if !errors.Is(err, os.ErrNotExist) {
		return skillImportDoc{}, fmt.Errorf("%s を調べられない: %w", dst, err)
	}
	metaPath := filepath.Join(flowDir, flowMetaFile)
	metaOut, metaMode, err := nextFlowMeta(flowDir, name, rec)
	if err != nil {
		return skillImportDoc{}, err
	}

	createdSkills := false
	if _, err := os.Lstat(skillsDir); errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(skillsDir, 0o755); err != nil {
			return skillImportDoc{}, err
		}
		createdSkills = true
	}
	undo := func() {
		_ = os.RemoveAll(dst)
		if createdSkills {
			_ = os.Remove(skillsDir)
		}
	}
	if err := os.Rename(built, dst); err != nil {
		// dst はほかの処理が置いたものかもしれないので消さない（消すのは今回新しく作った skills/ だけ）。
		if createdSkills {
			_ = os.Remove(skillsDir)
		}
		return skillImportDoc{}, fmt.Errorf("%s へ置けない: %w", dst, err)
	}
	if err := writeSkillMeta(metaPath, metaOut, metaMode); err != nil {
		undo()
		return skillImportDoc{}, fmt.Errorf("%s を書けない: %w", metaPath, err)
	}

	doc := skillImportDoc{
		Flow: o.Flow, Name: name, Path: dst, Source: rec.Source, ContentSHA256: rec.ContentSHA256,
		Files: make([]skillImportFile, len(files)), Notices: []skillNotice{},
		StepLine: fmt.Sprintf("skills: [%s]", yamlSkillName(name)), Cautions: skillImportCautions,
	}
	for i, f := range files {
		doc.Files[i] = skillImportFile{Path: f.Rel, Executable: f.Exec}
	}
	if elem := versionLikeElement(src); elem != "" {
		doc.Notices = append(doc.Notices, skillNotice{
			Kind:    noticeUpdateUnreachable,
			Message: fmt.Sprintf("コピー元の場所 %s にバージョンらしい要素 %q を含む。元のスキルが新しくなっても、記録した場所の中身は変わらないので、更新を知らせられない場所である", src, elem),
			Guide:   "バージョンを含まない置き場、またはスキルのあるリポジトリのクローンから取り込む（いまの取り込みは成功し、コピー元も記録した）",
		})
	}
	if found := detectSkillNotices(files); len(found) > 0 {
		doc.Notices = append(doc.Notices, found...)
		doc.Cautions = append(append([]string(nil), doc.Cautions...), skillNoticeEstimate)
	}
	return doc, nil
}

// writeSkillFile はスキルの 1 ファイルを、相対パスと中身と実行権限を保って書く（実行権限のあるファイルは 0755、ほかは 0644）。
func writeSkillFile(p string, f skillContent) error {
	mode := os.FileMode(0o644)
	if f.Exec {
		mode = 0o755
	}
	return writeCopy(p, f.Data, mode)
}

// nextFlowMeta は取り込み後の flow.json の中身と権限を作る。無ければ新しく作り（skills だけ）、あれば表示名・複製元・ほかのスキルの記録を残して、
// name の記録を足す（フォルダーの無い、記録だけの同じ名前は置き換える）。読めない・規則に合わなければ誤り。
func nextFlowMeta(flowDir, name string, rec skillRecord) ([]byte, os.FileMode, error) {
	mode := os.FileMode(0o644)
	data, found, problem := readWorkspaceFile(flowDir, flowMetaFile)
	if problem != nil {
		return nil, 0, fmt.Errorf("%s: %s", problem.File, problem.Msg)
	}
	out := struct {
		DisplayName json.RawMessage        `json:"display_name,omitempty"`
		DerivedFrom json.RawMessage        `json:"derived_from,omitempty"`
		Skills      map[string]skillRecord `json:"skills"`
	}{Skills: map[string]skillRecord{}}
	if found {
		meta, msgs := parseFlowMeta(data)
		if len(msgs) > 0 {
			return nil, 0, fmt.Errorf("%s が規則に合わない: %s", filepath.Join(flowDir, flowMetaFile), strings.Join(msgs, "・"))
		}
		var top map[string]json.RawMessage
		_ = json.Unmarshal(data, &top)
		out.DisplayName, out.DerivedFrom = top["display_name"], top["derived_from"]
		for k, v := range meta.Skills {
			out.Skills[k] = v
		}
		if fi, err := os.Lstat(filepath.Join(flowDir, flowMetaFile)); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	out.Skills[name] = rec
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), mode, nil
}

// absFrom は p を絶対パスにする（相対なら作業ディレクトリから。整理する。シンボリックリンクはたどらない）。
func absFrom(env Env, p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("スキルのフォルダーが空")
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	wd, err := env.Getwd()
	if err != nil {
		return "", fmt.Errorf("作業ディレクトリを決められない: %w", err)
	}
	return filepath.Join(wd, p), nil
}

// shortenHome は、abs がホームの下なら先頭を ~/ にする（利用者の名前を残さない）。ホームの外は絶対パスのまま。
func shortenHome(env Env, abs string) string {
	home := env.Getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		return abs
	}
	rel, err := filepath.Rel(filepath.Clean(home), abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return abs
	}
	return "~/" + filepath.ToSlash(rel)
}

// reVersionTail は、バージョンらしい並び: 先頭の v は付いてもよい、点で区切った 2 つ以上の数字の並び、後ろに -rc.1 や +build の形が付いてもよい。
var reVersionTail = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+)+(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?(\+[0-9A-Za-z.]+)?$`)

// versionLikeElement は、絶対パス abs の要素のうち、バージョンらしいものの最初（無ければ空）。要素の全体か、-・_・@ の後ろの末尾が
// reVersionTail に合う（5.6.0・v1.2・tool-5.6.0 は当たり、v2・skills-2 は当たらない）。
func versionLikeElement(abs string) string {
	for _, elem := range strings.Split(filepath.ToSlash(abs), "/") {
		for i := 0; i < len(elem); i++ {
			if (i == 0 || strings.ContainsRune("-_@", rune(elem[i-1]))) && reVersionTail.MatchString(elem[i:]) {
				return elem
			}
		}
	}
	return ""
}

// collectAllSkills はフローのフォルダー flowDir の skills/ の全部（どのステップも使わないものを含む）を集める。
// 返す Rel は flowDir からの相対パス（skills/<名前>/<相対パス>）。skills/ が無ければ空。シンボリックリンクと通常でないもの、
// skills/ の直下のフォルダーでないものは誤り（複製を断る）。.git と .DS_Store は除く。
func collectAllSkills(flowDir string) ([]skillContent, error) {
	root := filepath.Join(flowDir, workspaceSkillsDir)
	_, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s を調べられない: %w", root, err)
	}
	if ps := dirProblems(root); len(ps) > 0 {
		return nil, problemsError("skills/ を写せない", ps)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("%s を読めない: %w", root, err)
	}
	var out []skillContent
	for _, e := range entries {
		if skillExcluded[e.Name()] {
			continue
		}
		p := filepath.Join(root, e.Name())
		if !e.IsDir() {
			msg := irregularMsgOf(e)
			if msg == "" {
				msg = "skills/ の直下にはスキルのフォルダーだけを置く"
			}
			return nil, problemsError("skills/ を写せない", workflow.Problems{{File: p, Msg: msg}})
		}
		files, ps := collectSkillFiles(p)
		if len(ps) > 0 {
			return nil, problemsError("skills/ を写せない", ps)
		}
		for _, f := range files {
			f.Rel = workspaceSkillsDir + "/" + e.Name() + "/" + f.Rel
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}

// yamlSkillName は、ステップの skills に書く名前。YAML で文字列以外（真偽値・null）に読まれうる名前は引用符で囲む。
func yamlSkillName(name string) string {
	switch name {
	case "true", "false", "null", "yes", "no", "on", "off", "y", "n":
		return `"` + name + `"`
	}
	return name
}
