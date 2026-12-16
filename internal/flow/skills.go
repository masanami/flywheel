package flow

// スキル（フォルダーの形のカスタムのフローの <フロー>/skills/<名前>/。SKILL.md を直下に持つフォルダー）。
// 設計は docs/features/flow-skills.md。
//
// ステップの skills が指すスキルだけを、実行の写し（definition/skills/<名前>/）へ写し、sha256 と content_sha256 の材料に入れる
// （どのステップも指していないスキルは、検査・写し・ハッシュのどれにも入れない）。スキルのファイルの集め方は collectSkillFiles の 1 つで、
// 検査・写し・ハッシュ（と、後の取り込み・複製）が同じ規則で読む。

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// workspaceSkillsDir は、スキルの置き場の名前（フォルダーの形のフローのフォルダーの中と、実行の写しの中）。
const workspaceSkillsDir = "skills"

// skillFile は SKILL.md のファイルの名前。
const skillFile = "SKILL.md"

// maxSkillBytes は、スキル 1 つの全ファイルの合計の上限（10 MiB。ちょうどは通す）。実行のたびに写してハッシュを取るための上限で、
// .git と .DS_Store は数えない。
const maxSkillBytes = 10 << 20

// skillExcluded は、どの深さでも、スキルの写し・ハッシュ・容量の計算から除くファイルとディレクトリの名前
// （Finder が .DS_Store を作っただけで別のバージョンにならないようにする）。
var skillExcluded = map[string]bool{".git": true, ".DS_Store": true}

// skillCopyMode は実行の写しのスキルのファイルの権限（実行権限のあるファイルは 0555、ほかは 0444）。
func skillCopyMode(exec bool) os.FileMode {
	if exec {
		return 0o555
	}
	return 0o444
}

// skillContent はスキルの 1 ファイル。Rel はスキルのフォルダーからのスラッシュ区切りの相対パス。
type skillContent struct {
	Rel  string
	Data []byte
	Exec bool // 所有者・グループ・その他のどれかに実行権限がある
}

// collectSkillFiles はスキルのフォルダー dir の全ファイルを、隠しファイルも含めて集める（相対パスの昇順）。
// どの深さの .git と .DS_Store も除く（容量にも数えない）。シンボリックリンクと通常でないファイル、合計が maxSkillBytes を超える
// ことは、場所を示す誤りにして返す（誤りがあるとき、ファイルは返さない）。dir がシンボリックリンクかディレクトリでなければ誤り。
func collectSkillFiles(dir string) ([]skillContent, workflow.Problems) {
	if ps := dirProblems(dir); len(ps) > 0 {
		return nil, ps
	}
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, workflow.Problems{{File: dir, Msg: "スキルのフォルダーが無い"}}
	}
	if err != nil {
		return nil, workflow.Problems{{File: dir, Msg: fmt.Sprintf("読めない: %v", err)}}
	}
	if !fi.IsDir() {
		return nil, workflow.Problems{{File: dir, Msg: "ディレクトリでない"}}
	}
	type entry struct {
		path, rel string
		exec      bool
	}
	var entries []entry
	var ps workflow.Problems
	var total int64
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			ps = append(ps, workflow.Problem{File: p, Msg: fmt.Sprintf("読めない: %v", err)})
			return nil
		}
		if p == dir {
			return nil
		}
		if skillExcluded[e.Name()] {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			ps = append(ps, workflow.Problem{File: p, Msg: msgSymlink})
		case e.IsDir():
		case !e.Type().IsRegular():
			ps = append(ps, workflow.Problem{File: p, Msg: "通常のファイルでない"})
		default:
			info, err := e.Info()
			if err != nil {
				ps = append(ps, workflow.Problem{File: p, Msg: fmt.Sprintf("読めない: %v", err)})
				return nil
			}
			total += info.Size()
			rel, _ := filepath.Rel(dir, p)
			entries = append(entries, entry{path: p, rel: filepath.ToSlash(rel), exec: info.Mode().Perm()&0o111 != 0})
		}
		return nil
	})
	if len(ps) == 0 && total > maxSkillBytes {
		ps = append(ps, workflow.Problem{File: dir, Msg: fmt.Sprintf("スキルの合計が %d バイトで、上限（%d バイト = 10 MiB）を超える。.git と .DS_Store は数えない。不要なファイルを除く", total, int64(maxSkillBytes))})
	}
	if len(ps) > 0 {
		return nil, ps
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	files := make([]skillContent, 0, len(entries))
	for _, e := range entries {
		b, err := os.ReadFile(e.path)
		if err != nil {
			return nil, workflow.Problems{{File: e.path, Msg: fmt.Sprintf("読めない: %v", err)}}
		}
		files = append(files, skillContent{Rel: e.rel, Data: b, Exec: e.exec})
	}
	return files, nil
}

// skillMD は files の SKILL.md の中身。無ければ ok は偽。
func skillMD(files []skillContent) ([]byte, bool) {
	for _, f := range files {
		if f.Rel == skillFile {
			return f.Data, true
		}
	}
	return nil, false
}

// loadSkill は base（フローのフォルダー）の skills/<name>/ を集めて、スキルとして使えるかを確かめる
// （フォルダーがある・直下に SKILL.md がある・SKILL.md が空でなく UTF-8 のテキスト）。誤りは元のファイルを指す。
func loadSkill(base, name string) ([]skillContent, workflow.Problems) {
	// skills/ 自体がシンボリックリンクなら、フローの外のスキルを読んでしまうので、中を読まずに誤りにする。
	if ps := dirProblems(filepath.Join(base, workspaceSkillsDir)); len(ps) > 0 {
		return nil, ps
	}
	dir := filepath.Join(base, workspaceSkillsDir, name)
	files, ps := collectSkillFiles(dir)
	if len(ps) > 0 {
		return nil, ps
	}
	md, ok := skillMD(files)
	switch {
	case !ok:
		return nil, workflow.Problems{{File: filepath.Join(dir, skillFile), Msg: "SKILL.md が無い（スキルのフォルダーの直下に置く）"}}
	case len(bytes.TrimSpace(md)) == 0:
		return nil, workflow.Problems{{File: filepath.Join(dir, skillFile), Msg: "SKILL.md が空"}}
	case !utf8.Valid(md):
		return nil, workflow.Problems{{File: filepath.Join(dir, skillFile), Msg: "SKILL.md が UTF-8 のテキストでない"}}
	}
	return files, nil
}

// stepSkills は、定義 wf のステップが指すスキルの名前（出てきた順・重複なし）。Codex のステップは対応していない（検査が誤りにする）
// ので数えない。
func stepSkills(wf *workflow.Workflow) []string {
	var names []string
	seen := map[string]bool{}
	for _, s := range wf.Steps {
		if s.Kind != "llm" || s.Provider() == "codex" {
			continue
		}
		for _, n := range s.Skills {
			if !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	return names
}

// stagedSkills は collectStepSkills の結果。Files は名前ごとのスキルの全ファイル。
type stagedSkills struct {
	Names []string
	Files map[string][]skillContent
}

// paths は実行の写しの下の相対パス（skills/<名前>/<相対パス>）の昇順の一覧。
func (s stagedSkills) paths() []string {
	var out []string
	for _, n := range s.Names {
		for _, f := range s.Files[n] {
			out = append(out, skillPath(n, f.Rel))
		}
	}
	sort.Strings(out)
	return out
}

// contents は skills/<名前>/<相対パス> → 中身（sha256 の材料）。
func (s stagedSkills) contents() map[string][]byte {
	if len(s.Names) == 0 {
		return nil
	}
	m := map[string][]byte{}
	for _, n := range s.Names {
		for _, f := range s.Files[n] {
			m[skillPath(n, f.Rel)] = f.Data
		}
	}
	return m
}

func skillPath(name, rel string) string {
	return workspaceSkillsDir + "/" + name + "/" + rel
}

// collectStepSkills は、ワークスペースの定義 parsed の llm ステップ（claude を主体にするもの）が指すスキルを、フローのフォルダー base から
// 集める。フォルダーの形でなければ、skills を書いたステップごとに誤りにする（1 ファイルの形に skills の置き場は無い）。
// 誤りの場所は、定義の元のファイル（parsed.Path）の行と、スキルのファイル。
func collectStepSkills(parsed *workflow.Workflow, layout, base string) (stagedSkills, workflow.Problems) {
	out := stagedSkills{Files: map[string][]skillContent{}}
	var ps workflow.Problems
	for _, s := range parsed.Steps {
		if s.Kind != "llm" || len(s.Skills) == 0 {
			continue
		}
		if layout != layoutFolder {
			ps = append(ps, workflow.Problem{File: parsed.Path, Line: s.Line,
				Msg: fmt.Sprintf("steps.%s: skills は、フォルダーの形のフロー（.flywheel/flows/<名前>/flow.yaml）だけに書ける。1 ファイルの形のフローにはスキルの置き場が無い", s.ID)})
			continue
		}
		if s.Provider() == "codex" {
			continue // Codex のステップは、定義の検査（workflow）が誤りにする
		}
		for _, name := range s.Skills {
			if _, done := out.Files[name]; done {
				continue
			}
			files, sps := loadSkill(base, name)
			if len(sps) > 0 {
				for _, p := range sps {
					p.Msg = fmt.Sprintf("steps.%s の skills %q: %s", s.ID, name, p.Msg)
					ps = append(ps, p)
				}
				out.Files[name] = nil
				continue
			}
			out.Names = append(out.Names, name)
			out.Files[name] = files
		}
	}
	return out, ps
}

// stageSkills は、写しのディレクトリ stage の skills/<名前>/ へ、集めたスキルのファイルを並べる（実行権限のあるファイルは 0555、ほかは 0444）。
func stageSkills(stage string, sk stagedSkills) error {
	for _, n := range sk.Names {
		for _, f := range sk.Files[n] {
			if err := writeCopy(filepath.Join(stage, filepath.FromSlash(skillPath(n, f.Rel))), f.Data, skillCopyMode(f.Exec)); err != nil {
				return err
			}
		}
	}
	return nil
}

// skillsProblemsForBuiltin は、システムの定義の llm ステップに skills があれば、その誤りを返す（システムのフローはスキルを使わない）。
func skillsProblemsForBuiltin(wf *workflow.Workflow) workflow.Problems {
	var ps workflow.Problems
	for _, s := range wf.Steps {
		if len(s.Skills) > 0 {
			ps = append(ps, workflow.Problem{File: wf.Path, Line: s.Line,
				Msg: fmt.Sprintf("steps.%s: skills は flywheel に付いてくるフローの定義に書けない（スキルを使えるのは、フォルダーの形のカスタムのフローだけ）", s.ID)})
		}
	}
	return ps
}

// definitionSkillFiles は、定義 wf（定義のルート wf.Dir）のステップが指すスキルの全ファイルを、材料（skills/<名前>/<相対パス>）にする。
// 複数のステップが同じスキルを指しても 1 回だけ。実行権限は入れない。
func definitionSkillFiles(wf *workflow.Workflow) ([]contentFile, error) {
	var out []contentFile
	for _, name := range stepSkills(wf) {
		files, ps := collectSkillFiles(filepath.Join(wf.Dir, workspaceSkillsDir, name))
		if len(ps) > 0 {
			return nil, fmt.Errorf("スキル %s を読めない: %s", name, strings.TrimSpace(ps.Error()))
		}
		for _, f := range files {
			out = append(out, contentFile{Path: skillPath(name, f.Rel), Data: f.Data})
		}
	}
	return out, nil
}
