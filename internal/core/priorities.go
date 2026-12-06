package core

import (
	"io"
	"os"
	"strings"
)

// 「目標と優先度」の画面（GET …/priorities）が読む、ポジションのファイルの優先度の節の読み出し。
// 優先度の定義の正本はポジションのファイル（agent.json の position_file）で、ここは節を抜き出して返すだけ。

// PrioritiesState は読み出しの結果。
type PrioritiesState string

const (
	// PrioritiesOK は優先度の節が見つかり、中身がある。
	PrioritiesOK PrioritiesState = "ok"
	// PrioritiesNoSection はファイルは読めたが、優先度の節が無い（見出しが無い・中身が空）。
	PrioritiesNoSection PrioritiesState = "no_section"
	// PrioritiesUnreadable はポジションのファイルを読めない（宣言が無い・ファイルが無い・ワークスペースの外・agent.json が読めない等）。
	PrioritiesUnreadable PrioritiesState = "unreadable"
)

// PrioritiesHeadingWord は優先度の節の見出しが含む語。
const PrioritiesHeadingWord = "優先度"

// maxPositionFileBytes はポジションのファイルとして読む上限。超えたら読めないものとして扱う。
const maxPositionFileBytes = 1 << 20

// PositionPriorities はポジションのファイルの優先度の節。Heading は見出しの文（# を除く）、Body は節の中身（Markdown。
// 制御文字は見える形へ置き換え済み）。State が ok 以外のとき、どちらも空。
type PositionPriorities struct {
	State   PrioritiesState
	Heading string
	Body    string
}

// ReadPriorities は agent.json の position_file が指すファイルから優先度の節を読む。節は、見出し（# の 1〜6 個）の
// 文に「優先度」を含む最初のもの（コードのフェンスの中の行は見出しに数えない）から、次の同じかより浅い見出しの手前まで
// （より深い見出しは節の中に含める）。読めない・節が無い・節が空は、誤りにせず State で返す（画面を壊さない）。
// 失敗の詳細（パス・OS の文）は返さない。ストアには書かない。
func (s *Store) ReadPriorities() (PositionPriorities, error) {
	unreadable := PositionPriorities{State: PrioritiesUnreadable}
	base := s.Workspace()
	decl, err := LoadAgentDeclaration(base)
	if err != nil || decl.PositionFile == "" {
		return unreadable, nil
	}
	// 場所の検査（リンクをたどってもワークスペースの外へ出ない）→ 通常のファイルか（FIFO などは開くと止まる）→ 開く、の順。
	resolved, err := resolveSpecPath(base, decl.PositionFile)
	if err != nil {
		return unreadable, nil
	}
	if fi, err := os.Stat(resolved); err != nil || !fi.Mode().IsRegular() {
		return unreadable, nil
	}
	f, err := os.Open(resolved)
	if err != nil {
		return unreadable, nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxPositionFileBytes+1))
	if err != nil || len(data) > maxPositionFileBytes {
		return unreadable, nil
	}
	heading, body := extractPrioritiesSection(string(data))
	if body == "" {
		return PositionPriorities{State: PrioritiesNoSection}, nil
	}
	return PositionPriorities{
		State:   PrioritiesOK,
		Heading: EscapeControl(heading, false),
		Body:    EscapeControl(body, true),
	}, nil
}

// extractPrioritiesSection は Markdown から優先度の節の見出しと中身（前後の空行を除いたもの）を返す。見つからなければ空。
func extractPrioritiesSection(md string) (heading, body string) {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	start, level := -1, 0
	var fence string
	var out []string
	for i, line := range lines {
		if f := fenceMarker(line); f != "" {
			if fence == "" {
				fence = f
			} else if strings.HasPrefix(f, fence[:1]) && len(f) >= len(fence) {
				fence = ""
			}
			if start >= 0 {
				out = append(out, line)
			}
			continue
		}
		if fence == "" {
			if lv, text, ok := atxHeading(line); ok {
				if start >= 0 && lv <= level {
					break
				}
				if start < 0 && strings.Contains(text, PrioritiesHeadingWord) {
					start, level, heading = i, lv, text
					continue
				}
			}
		}
		if start >= 0 {
			out = append(out, line)
		}
	}
	if start < 0 {
		return "", ""
	}
	return heading, strings.TrimSpace(strings.Join(out, "\n"))
}

// fenceMarker はコードのフェンスの行なら、その記号の並び（``` か ~~~）を返す。違えば空。
func fenceMarker(line string) string {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 {
		return ""
	}
	for _, c := range []string{"`", "~"} {
		n := len(t) - len(strings.TrimLeft(t, c))
		if n >= 3 {
			return t[:n]
		}
	}
	return ""
}

// atxHeading は「# 見出し」の形の行なら、段（1〜6）と見出しの文を返す。
func atxHeading(line string) (int, string, bool) {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 {
		return 0, "", false
	}
	n := len(t) - len(strings.TrimLeft(t, "#"))
	if n < 1 || n > 6 || len(t) == n || (t[n] != ' ' && t[n] != '\t') {
		return 0, "", false
	}
	text := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t[n:]), "#"))
	return n, text, true
}
