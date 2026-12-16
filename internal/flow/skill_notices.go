package flow

// スキルの「そのままでは動かないおそれ」の知らせ（docs/features/flow-skills.md の機能要件 5）。
//
// SKILL.md とスキルの中の Markdown（.md）を読み、仕様の表の 4 種類の書き方だけを、仕様の見つけ方の決まりどおりに見つける。
// 文字列からの推定なので、見落としと誤った知らせがありうる。表に無い書き方は足さない。
// 取り込み（skill-import）と検査（flow check）が同じ関数を使う。

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// 動かないおそれの知らせの種類（skillNotice.Kind）。
const (
	noticeCallsOtherSkill   = "calls_other_skill"
	noticeAsksUser          = "asks_user"
	noticeUsesUncopiedFile  = "uses_uncopied_file"
	noticeAssumesInvocation = "assumes_skill_invocation"
)

// skillBreakageKinds は種類の名前（表示）と案内（仕様の表のとおり）。
var skillBreakageKinds = map[string]struct{ Label, Guide string }{
	noticeCallsOtherSkill: {"ほかのスキルを呼ぶ書き方",
		"呼ばれるスキルも取り込んでステップの skills に並べるか、その手順をステップの指示文に書く"},
	noticeAsksUser: {"途中で人に質問する書き方",
		"フローのステップの中では人が答えない。質問の代わりの決め方を指示文に書くか、フローの人の関門で聞く"},
	noticeUsesUncopiedFile: {"コピーに含まれないファイルを使う書き方",
		"そのファイルが要るかを確かめ、要るならスキルのフォルダーに含めてから取り込む"},
	noticeAssumesInvocation: {"スキルとして呼ばれる前提の書き方",
		"flywheel はスキルをファイルとして読ませるので、展開も適用もされない。必要な値は指示文かステップの設定に書く"},
}

// skillNoticeEstimate は、動かないおそれの知らせがあるときに結果へ添える 1 行。
const skillNoticeEstimate = "動かないおそれの知らせは文字列からの推定で、見落としと誤った知らせがありうる（取り込みは成功している）。"

var (
	reSlashCall    = regexp.MustCompile("(?:^|[\\s`(（])(/[a-z][a-z0-9-]*(?::[a-z][a-z0-9-]*)?)")
	rePluginName   = regexp.MustCompile(`^[a-z][a-z0-9-]*:[a-z][a-z0-9-]*$`)
	reBacktickSpan = regexp.MustCompile("`([^`]+)`")
	reAskUser      = regexp.MustCompile(`(?i)ask the user`)
	reBangCommand  = regexp.MustCompile("!`[^`]+`")
	reMDLinkStart  = regexp.MustCompile(`\[[^\]]*\]\(`)
	reScheme       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	reFMKey        = regexp.MustCompile(`^["']?([A-Za-z][A-Za-z0-9_-]*)["']?[ \t]*:`)
)

var askPhrases = []string{"AskUserQuestion", "ユーザーに確認", "ユーザーに質問"}
var invocationFrontmatterKeys = map[string]bool{"allowed-tools": true, "model": true, "effort": true, "context": true, "agent": true, "hooks": true}

// detectSkillNotices は、スキル（files は collectSkillFiles の結果）の動かないおそれの知らせを、ファイルのパス・行・出てくる順で返す。
// File はスキルのフォルダーからの相対パス。SKILL.md 以外の .md が UTF-8 でなければ、そのファイルは飛ばす。
func detectSkillNotices(files []skillContent) []skillNotice {
	exists := map[string]bool{".": true}
	for _, f := range files {
		for p := f.Rel; p != "." && p != "" && !exists[p]; p = path.Dir(p) {
			exists[p] = true
		}
	}
	sorted := append([]skillContent(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Rel < sorted[j].Rel })
	var out []skillNotice
	for _, f := range sorted {
		if !strings.HasSuffix(f.Rel, ".md") || !utf8.Valid(f.Data) {
			continue
		}
		out = append(out, detectInFile(f, exists)...)
	}
	return out
}

// hit は 1 行の中の 1 件（col は行の中の位置。同じ行の並びを決める）。
type hit struct {
	kind, match string
	col         int
}

func detectInFile(f skillContent, exists map[string]bool) []skillNotice {
	lines := strings.Split(string(f.Data), "\n")
	fmEnd := -1 // frontmatter の閉じる行の index（無ければ -1）
	if f.Rel == skillFile && len(lines) > 0 && strings.TrimRight(lines[0], " \t\r") == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimRight(lines[i], " \t\r") == "---" {
				fmEnd = i
				break
			}
		}
	}
	var out []skillNotice
	seen := map[string]bool{}
	var fenceCh byte
	fenceLen := 0
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		inFM := fmEnd >= 0 && i <= fmEnd
		fenced := false
		if !inFM {
			switch {
			case fenceLen > 0:
				fenced = true
				if closesFence(line, fenceCh, fenceLen) {
					fenceCh, fenceLen = 0, 0
				}
			default:
				if ch, n := opensFence(line); n > 0 {
					fenceCh, fenceLen, fenced = ch, n, true
				}
			}
		}
		hits := textHits(line)
		if inFM && i > 0 && i < fmEnd {
			if m := reFMKey.FindStringSubmatch(line); m != nil && invocationFrontmatterKeys[m[1]] {
				hits = append(hits, hit{noticeAssumesInvocation, m[1], 0})
			}
		}
		if !fenced {
			hits = append(hits, refHits(line, f.Rel, exists)...)
		}
		sort.SliceStable(hits, func(a, b int) bool { return hits[a].col < hits[b].col })
		for _, h := range hits {
			key := fmt.Sprintf("%d\x00%s\x00%s", i, h.kind, h.match)
			if seen[key] {
				continue
			}
			seen[key] = true
			k := skillBreakageKinds[h.kind]
			out = append(out, skillNotice{
				Kind: h.kind, File: f.Rel, Line: i + 1, Match: h.match, Guide: k.Guide,
				Message: fmt.Sprintf("%s: %s:%d `%s`", k.Label, f.Rel, i+1, h.match),
			})
		}
	}
	return out
}

// opensFence は行がフェンスのコードブロックの開始なら、その文字と長さ（3 以上）を返す。
func opensFence(line string) (byte, int) {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return 0, 0
	}
	n := 0
	for n < len(t) && t[n] == t[0] {
		n++
	}
	if n < 3 || (t[0] == '`' && strings.Contains(t[n:], "`")) {
		return 0, 0
	}
	return t[0], n
}

func closesFence(line string, ch byte, minLen int) bool {
	t := strings.TrimLeft(line, " ")
	n := 0
	for n < len(t) && t[n] == ch {
		n++
	}
	return n >= minLen && strings.TrimSpace(t[n:]) == ""
}

// textHits は、フェンスの内外を問わず見つける書き方（ファイルへの参照以外）。
func textHits(line string) []hit {
	var hs []hit
	for _, m := range reSlashCall.FindAllStringSubmatchIndex(line, -1) {
		s, e := m[2], m[3]
		if e < len(line) && strings.IndexByte("/._0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", line[e]) >= 0 {
			continue
		}
		hs = append(hs, hit{noticeCallsOtherSkill, line[s:e], s})
	}
	for _, m := range reBacktickSpan.FindAllStringSubmatchIndex(line, -1) {
		in := line[m[2]:m[3]]
		if rePluginName.MatchString(in) || in == "Skill" {
			hs = append(hs, hit{noticeCallsOtherSkill, in, m[2]})
		}
	}
	for off := 0; ; {
		i := strings.Index(line[off:], "Skill(")
		if i < 0 {
			break
		}
		hs = append(hs, hit{noticeCallsOtherSkill, "Skill(", off + i})
		off += i + len("Skill(")
	}
	for _, p := range askPhrases {
		for off := 0; ; {
			i := strings.Index(line[off:], p)
			if i < 0 {
				break
			}
			hs = append(hs, hit{noticeAsksUser, p, off + i})
			off += i + len(p)
		}
	}
	for _, m := range reAskUser.FindAllStringIndex(line, -1) {
		hs = append(hs, hit{noticeAsksUser, line[m[0]:m[1]], m[0]})
	}
	for _, lit := range []string{"${CLAUDE_PLUGIN_ROOT}"} {
		for off := 0; ; {
			i := strings.Index(line[off:], lit)
			if i < 0 {
				break
			}
			hs = append(hs, hit{noticeUsesUncopiedFile, lit, off + i})
			off += i + len(lit)
		}
	}
	for _, lit := range []string{"$ARGUMENTS", "${CLAUDE_SKILL_DIR}"} {
		for off := 0; ; {
			i := strings.Index(line[off:], lit)
			if i < 0 {
				break
			}
			hs = append(hs, hit{noticeAssumesInvocation, lit, off + i})
			off += i + len(lit)
		}
	}
	for _, m := range reBangCommand.FindAllStringIndex(line, -1) {
		hs = append(hs, hit{noticeAssumesInvocation, line[m[0]:m[1]], m[0]})
	}
	return hs
}

// refHits はフェンスの外の、Markdown のリンク先とバッククォートで囲んだパスのうち、コピーに含まれないものを返す。
func refHits(line, fileRel string, exists map[string]bool) []hit {
	var hs []hit
	check := func(ref string, col int) {
		if strings.Contains(ref, "${CLAUDE_PLUGIN_ROOT}") {
			return // 文字列の規則で見つける
		}
		if isMissingRef(ref, fileRel, exists) {
			hs = append(hs, hit{noticeUsesUncopiedFile, ref, col})
		}
	}
	for _, m := range reMDLinkStart.FindAllStringIndex(line, -1) {
		if target, col := linkTarget(line, m[1]); target != "" {
			check(target, col)
		}
	}
	for _, m := range reBacktickSpan.FindAllStringSubmatchIndex(line, -1) {
		in := line[m[2]:m[3]]
		if looksLikePath(in) {
			check(in, m[2])
		}
	}
	return hs
}

// looksLikePath は、バッククォートで囲んだ中身 s をパスとみなすか。
func looksLikePath(s string) bool {
	if strings.ContainsAny(s, " \t<>{}*$") {
		return false
	}
	switch {
	case strings.HasPrefix(s, "./"), strings.HasPrefix(s, "../"), strings.HasPrefix(s, "~/"):
		return true
	case strings.HasPrefix(s, "/"), strings.Contains(s, "/"):
		if strings.HasPrefix(s, "/") && strings.Contains(s[1:], "/") {
			return true
		}
		last := s[strings.LastIndex(s, "/")+1:]
		ext := path.Ext(last)
		return len(ext) > 1
	}
	return false
}

// isMissingRef は、参照 ref が（書いてあるファイル fileRel のフォルダーとスキルの直下のどちらを起点にしても）スキルのフォルダーの中に無いか、
// 絶対パス・~/ で始まるか。
func isMissingRef(ref, fileRel string, exists map[string]bool) bool {
	if reScheme.MatchString(ref) {
		return false
	}
	if i := strings.IndexAny(ref, "#?"); i >= 0 {
		ref = ref[:i]
	}
	if ref == "" {
		return false
	}
	if strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "~/") || ref == "~" {
		return true
	}
	for _, base := range []string{path.Dir(fileRel), "."} {
		p := path.Join(base, ref)
		if p == ".." || strings.HasPrefix(p, "../") {
			continue
		}
		if exists[p] {
			return false
		}
	}
	return true
}

// checkSkillNotices は、検査を通った定義 def のステップが指すスキルの、動かないおそれの知らせを返す（flow check の notices）。
// ステップが指さないスキルは見ない。同じスキルを複数のステップが指しても 1 回だけ。場所は、フローのフォルダーの元のファイル。
func checkSkillNotices(def *definition) []checkProblem {
	if def.Layout != layoutFolder || def.Path == "" {
		return nil
	}
	base := filepath.Dir(def.Path)
	var out []checkProblem
	for _, name := range stepSkills(def.WF) {
		dir := filepath.Join(base, workspaceSkillsDir, name)
		files, ps := collectSkillFiles(dir)
		if len(ps) > 0 {
			continue
		}
		for _, n := range detectSkillNotices(files) {
			out = append(out, checkProblem{
				File: filepath.Join(dir, filepath.FromSlash(n.File)), Line: n.Line,
				Message: fmt.Sprintf("スキル %q: %s（推定。案内: %s）", name, n.Message, n.Guide),
			})
		}
	}
	return out
}

// linkTarget は、Markdown のリンクの開き括弧の直後（line[start:]）からリンク先を読む。<...> で囲めば空白を含められ、
// そうでなければ括弧の対応を数えて、空白（タイトルの始まり）か閉じ括弧で終わる。
func linkTarget(line string, start int) (string, int) {
	rest := line[start:]
	if strings.HasPrefix(rest, "<") {
		if end := strings.IndexByte(rest, '>'); end > 0 {
			return rest[1:end], start + 1
		}
		return "", 0
	}
	depth := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return rest[:i], start
			}
			depth--
		case ' ', '\t':
			if depth == 0 {
				return rest[:i], start
			}
		}
	}
	return "", 0
}
