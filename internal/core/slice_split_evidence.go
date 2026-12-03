package core

// このファイルは、分ける案の証跡のファイルの形と、書く先を確かめて書く処理を持つ。

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	errRequirementEvidenceNotDirectory = errors.New("the requirement evidence directory is not a directory")
	errRequirementEvidenceTargetLink   = errors.New("the evidence target is a symbolic link or not a regular file")
)

// sliceSplitEvidencePath は課題 cid を分ける案の証跡の場所（ワークスペースから見た相対のパス）。
func sliceSplitEvidencePath(cid int64) string {
	return requirementEvidenceDir + "/split-" + formatChallengeID(cid) + ".md"
}

// sliceSplitEvidenceContent は分ける案の証跡のファイルの中身。title・url は元の課題の題名と元の Issue の URL。
// 理由・要旨・範囲は改行を残し（sliceTextLines）、ほかの判断点が書いた値は 1 行にする。
func sliceSplitEvidenceContent(title, url, createdAt string, p sliceSplitProposal) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n- 元の Issue: %s\n- 作った日時: %s\n\n## 分ける理由\n%s\n\n## 区切りの案\n",
		oneLine(title), url, createdAt, strings.Join(sliceTextLines(p.Reason), "\n"))
	for i, sl := range p.Slices {
		deps := sliceNumbers(sl.DependsOn, ", ")
		if deps == "" {
			deps = j10NoValue
		}
		fmt.Fprintf(&b, "### %d. %s\n- 一言で: %s\n- 位置づけ: %s\n%s\n%s\n- リポジトリ: %s\n- 前に済ませる区切り: %s\n\n",
			i+1, oneLine(sl.Title), oneLine(sl.Headline), oneLine(sl.Context),
			sliceTextField("- 要旨:", "  ", sl.Summary), sliceTextField("- 範囲:", "  ", sl.Scope), sl.Repo, deps)
	}
	b.WriteString("## 調べた根拠\n")
	for _, e := range p.Evidence {
		fmt.Fprintf(&b, "- %s（%s）\n", oneLine(e.Path), oneLine(e.Note))
	}
	return b.String()
}

// markdownBlockOpener は、行の字下げと箇条書き・引用の印（1 つめ）と、その後が見出し（# が 1〜6 個の後に空白か行末）・
// 下線の見出し・コードの囲み・HTML を始める形（< の後に英字・/・!・?）・水平線（***・___・* * * など）・GFM の表の
// 区切り行（2 つめ）。「#1415」「<= 10」のような、ブロックを始めない形は含めない。
var markdownBlockOpener = regexp.MustCompile(`^(\s*(?:(?:[-*+]|\d+[.)]|>)\s+)*)(` +
	`#{1,6}(?:[ \t]|$)|<[A-Za-z/!?]|` + "```" + `|~~~|` +
	`(?:\*[ \t]*){3,}$|(?:_[ \t]*){3,}$|(?:-[ \t]*){3,}$|` +
	`\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)+\|?[ \t]*$|\|[ \t]*:?-+:?[ \t]*\|?[ \t]*$|` +
	`=+$|-+$)`)

// sliceTextBreaks は改行として扱う文字を \n にそろえる。
var sliceTextBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// sliceTextLines は判断点が書いた文を、改行を残した行の並びにする。前後の空の行は除き、続く空の行は 1 つにする。
// 見出しなどを始める形の行には \ を足し、証跡と問いの文の組み立てを崩させない。
func sliceTextLines(s string) []string {
	var out []string
	blank := false
	for _, line := range strings.Split(sliceTextBreaks.Replace(s), "\n") {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if line == "" {
			blank = len(out) > 0
			continue
		}
		if blank {
			out = append(out, "")
			blank = false
		}
		if m := markdownBlockOpener.FindStringSubmatchIndex(line); m != nil {
			line = line[:m[3]] + `\` + line[m[3]:]
		}
		out = append(out, line)
	}
	return out
}

// sliceTextField は項目 label の値 value を書く。1 行なら label の後に続け、2 行以上なら次の行から indent で字下げして並べる。
func sliceTextField(label, indent, value string) string {
	lines := sliceTextLines(value)
	if len(lines) == 1 {
		return label + " " + oneLine(value)
	}
	out := label
	for _, l := range lines {
		if l != "" {
			l = indent + l
		}
		out += "\n" + l
	}
	return out
}

// sliceNumbers は区切りの番号を sep でつなぐ。
func sliceNumbers(numbers []int, sep string) string {
	out := make([]string, len(numbers))
	for i, n := range numbers {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, sep)
}

// writeRequirementEvidence は証跡の置き場の直下の場所 evidencePath に content を書く（.gitignore に requirements/ の行が
// 無ければ先に足す）。書くのは、置き場の実体がワークスペースの実体の .flywheel/ の下のディレクトリで（無ければ作る）、
// 書く先のリンクをたどった先が置き場の実体の中にあり、書く先が無いか通常のファイルのときだけ。
// 別名のファイルへ書いてから置き換えるので、確かめた後に書く先がリンクに変わっても、リンクの先は書き換わらない。
func (s *Store) writeRequirementEvidence(evidencePath, content string) (err error) {
	base, err := flywheelPlacement(s.workspace, requirementEvidenceDir, errRequirementEvidenceOutside)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	if info, err := os.Lstat(base); err != nil {
		return err
	} else if !info.IsDir() {
		return errRequirementEvidenceNotDirectory
	}
	name := path.Base(evidencePath)
	resolved, err := followPath(base, name)
	if err != nil {
		return err
	}
	if resolved == base || !pathInside(base, resolved) {
		return errRequirementEvidenceOutside
	}
	dest := filepath.Join(base, name)
	switch info, err := os.Lstat(dest); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return errRequirementEvidenceTargetLink
	}
	if err := ensureGitignoreDir(s.workspace, path.Base(requirementEvidenceDir)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(base, ".evidence-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, werr := tmp.WriteString(content)
	if err := errors.Join(werr, tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}
