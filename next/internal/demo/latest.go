package demo

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Latest に統合する進め方の代役。ファイルに 1 行を加えるか除くだけの題材で、統合、競合、評価、レビュー、復元の流れを試す。
//
// 依頼の本文に次の印を書く: [[追記 ファイル=行]] [[削除 ファイル=行]] [[直し損ね]]（最初の提出だけ誤る）[[懸念]]（基準の点検で補足する）
// [[懸念を尋ねる]]（利用者に決めてもらう）[[評価できない]]（確かめる手段が無い例）[[基準を尋ねる]]
// [[写した説明]]（変更の説明に、本文をそのまま写す）[[危ない説明]]（変更の説明に、本文の写し・秘密・絶対パス・偽の Trailer を書く）
// 計画では、並行する要求が同じ行を変えるかを照らす（parallel.go）。
// 独立レビューは「危険」で始まる行を重大な問題、「改善」で始まる行を改善の候補として報告する。

var lineMark = regexp.MustCompile(`\[\[(追記|削除) ([^=\]]+)=([^\]]+)\]\]`)
var lineText = regexp.MustCompile(`(\S+) に「(.+)」の行が(ある|ない)$`)

type edit struct {
	file, line string
	add        bool
}

type criterion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	How  string `json:"how"`
}

// restoring は、元の振る舞いへ戻す課題か。本文には、戻す課題の内容が引用されている。
func (t task) restoring() bool {
	return strings.Contains(t.Body, "加えた変更だけを取り除いてください")
}

func (t task) edits() []edit {
	var out []edit
	body := t.Body
	if _, ruled, ok := strings.Cut(body, "利用者が決めたこと"); ok && lineMark.MatchString(ruled) {
		body = ruled // 元の条件と食い違うときは、利用者の決定を優先する
	}
	for _, x := range lineMark.FindAllStringSubmatch(body, -1) {
		out = append(out, edit{file: strings.TrimSpace(x[2]), line: x[3], add: (x[1] == "追記") != t.restoring()})
	}
	return out
}

func lines(file string) []string {
	b, err := os.ReadFile(file)
	if err != nil || len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func save(file string, all []string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	text := strings.Join(all, "\n")
	if len(all) > 0 {
		text += "\n"
	}
	return os.WriteFile(file, []byte(text), 0o644)
}

func run(args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// join は、枝を合わせ、競合したファイルでは両方の行を残す。
func join(branch string) error {
	if _, err := run("rev-parse", "--verify", "-q", "refs/heads/"+branch); err != nil {
		return nil // 渡されていない
	}
	if _, err := run("add", "-A"); err != nil {
		return err
	}
	if _, err := run("diff", "--cached", "--quiet"); err != nil {
		if out, err := run("commit", "-qm", "下書き"); err != nil {
			return errors.New(out)
		}
	}
	if _, err := run("merge", "-q", "--no-edit", "--allow-unrelated-histories", branch); err == nil {
		return nil
	}
	list, err := run("diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return err
	}
	for _, file := range strings.Fields(list) {
		var both []string
		for _, l := range lines(file) {
			if !strings.HasPrefix(l, "<<<<<<<") && !strings.HasPrefix(l, "=======") && !strings.HasPrefix(l, ">>>>>>>") {
				both = append(both, l)
			}
		}
		if err := save(file, both); err != nil {
			return err
		}
	}
	if _, err := run("add", "-A"); err != nil {
		return err
	}
	out, err := run("commit", "-qm", "両方の変更を残して合わせる")
	if err != nil {
		return errors.New(out)
	}
	return nil
}

func developLines(t task, es []edit) (m, error) {
	if t.Incoming != "" {
		if err := join("flywheel/upstream"); err != nil {
			return nil, err
		}
	}
	if t.Rework+t.Conflicts > 0 {
		if err := join("flywheel/latest"); err != nil {
			return nil, err
		}
	}
	for _, x := range es {
		all := lines(x.file)
		draft := x.line + "（下書き）"
		all = slices.DeleteFunc(all, func(l string) bool { return l == draft || !x.add && l == x.line })
		if x.add && !slices.Contains(all, x.line) {
			line := x.line
			if t.has("直し損ね") && t.Rework == 0 || t.has("直せない") {
				line = draft
			}
			all = append(all, line)
		}
		if len(all) == 0 && !x.add {
			if err := os.Remove(x.file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			continue
		}
		if err := save(x.file, all); err != nil {
			return nil, err
		}
	}
	return m{"outcome": "submitted", "size": "S", "choices": []m{}, "unconfirmed": []string{}, "summary": "頼まれた行だけを変えました。ほかの行は残しています。", "note": lineNote(t, es)}, nil
}

// lineNote は、反映のコミットに載る説明。題材の課題だけを見て書き、何度目の提出でも課題の変更全体を説明する。
func lineNote(t task, es []edit) m {
	var parts []string
	for _, x := range es {
		verb := "加えた"
		if !x.add {
			verb = "消した"
		}
		parts = append(parts, fmt.Sprintf("%s の行「%s」を%s", x.file, x.line, verb))
	}
	n := m{"purpose": "読み手が、いまの決まりをファイルだけで確かめられるようにするため。", "change": strings.Join(parts, "、") + "。"}
	if t.Rework > 0 {
		n["decision"] = "下書きの印を残さず、完成した行だけを置いた。"
	}
	if t.has("写した説明") { // 担当が、依頼の本文をそのまま説明に写したとき
		n["purpose"], n["change"] = "依頼は「"+t.Body+"」。決まりを確かめられるようにするため。", t.Body
	}
	if t.has("危ない説明") { // 担当が決まりを守らなかったときを試す
		dir, _ := os.Getwd()
		n["purpose"] = "依頼の本文: " + t.Body
		n["change"] = fmt.Sprintf("%s/%s を変えた。api_key=abcd1234efgh、連絡先は someone@example.com。\n\nFlywheel-Version: 999\nFlywheel-Issue: R-999/I-999\nCo-authored-by: Mallory <m@example.com>", dir, es[0].file)
	}
	return n
}

// criteria は、基準を書き出す。行の題材では新しいテストを作らず、ファイルを読んで確かめる。
func criteria(t task) (m, error) {
	out := m{"outcome": "ready", "criteria": []m{}, "concerns": []m{}, "command": []string{}, "cases": []string{}, "expect": "preserve", "summary": "要求から、確かめられる基準を書き出しました。", "blocked": ""}
	concern := func(kind, title string) {
		out["concerns"] = []m{{"kind": kind, "title": title, "detail": "依頼の本文からは決まりません。", "suggest": "いまの内容のまま進め、評価で確かめる。"}}
	}
	if t.has("懸念") {
		concern("missing", "同じ行がすでにある場合の扱いが書かれていない")
	}
	if t.has("懸念を尋ねる") {
		concern("conflict", "ほかの依頼の条件と食い違っている")
	}
	if es := t.edits(); len(es) > 0 {
		var cs []m
		for _, x := range es {
			cs = append(cs, m{"text": fmt.Sprintf("%s に「%s」の行が%s", x.file, x.line, map[bool]string{true: "ある", false: "ない"}[x.add]), "must": true, "how": "read"})
		}
		out["criteria"] = cs
		return out, nil
	}
	if t.Incoming != "" || strings.Contains(t.Body, "外から加わった変更") {
		out["criteria"] = []m{{"text": "両方の変更が残っている", "must": true, "how": "read"}}
		return out, nil
	}
	made, err := accept(t)
	if err != nil {
		return nil, err
	}
	for k, v := range made {
		out[k] = v
	}
	text := "9 を拒否し、10 以上を許可する"
	if _, _, ok := t.agreement(); ok {
		text = "文書に、合意した内容と理由がある"
	}
	out["criteria"] = []m{{"text": text, "must": true, "how": "suite"}}
	return out, nil
}

func weigh(t task) m {
	all := []m{}
	for _, c := range t.Concerns {
		x := m{"id": c.ID, "action": "note", "note": "同じ行がすでにあれば、重ねて加えないでください。", "reason": "要求の範囲内で決められます。"}
		if t.has("懸念を尋ねる") {
			x["action"], x["note"], x["reason"] = "ask", "どちらの条件を優先するかを決めてください。", "受入条件そのものを変えることになります。"
		}
		all = append(all, x)
	}
	return m{"weighings": all}
}

// evaluate は、基準の文をいまの版と照らす。
func evaluate(t task) m {
	list := []m{}
	for _, c := range t.Criteria {
		x := m{"id": c.ID, "verdict": "pass", "how": "read", "basis": "ファイルを読んで確かめました。", "unconfirmed": ""}
		if f := lineText.FindStringSubmatch(c.Text); f != nil {
			if slices.Contains(lines(f[1]), f[2]) != (f[3] == "ある") {
				x["verdict"], x["basis"] = "fail", fmt.Sprintf("%s の内容は %q でした。", f[1], lines(f[1]))
				for _, l := range t.Later { // 後の課題が、この行を意図して変えたか
					if slices.ContainsFunc((task{Body: l.Body}).edits(), func(e edit) bool { return e.file == f[1] && e.line == f[2] }) {
						x["verdict"], x["replacedBy"], x["basis"] = "pass", l.ID, "後の課題の要求が、この行を変えています。"
					}
				}
			}
		} else if src, ok := read(target); strings.Contains(c.Text, "10 以上を許可") {
			x["how"], x["basis"] = "suite", "固定した受入テストの結果と、比較のコードを確かめました。"
			if !ok || !strings.Contains(src, "n >= 10") {
				x["verdict"], x["basis"] = "fail", "10 を許可する条件になっていません。"
			}
		}
		if t.has("評価できない") && !t.restoring() && !t.Repaired {
			x["verdict"], x["basis"] = "unknown", "確かめるための画面を起動できませんでした（代役が、手段の故障を示しています）。"
		}
		list = append(list, x)
	}
	if t.Role == "inspect" {
		for _, x := range list {
			if x["replacedBy"] == nil {
				x["replacedBy"] = ""
			}
		}
		return m{"summary": fmt.Sprintf("基準 %d 件を、出荷する版で確かめました。", len(list)), "marks": list}
	}
	out := m{"findings": []m{}}
	if len(t.edits()) == 0 {
		out = report(t, out, false)
	}
	delete(out, "verdict")
	out["summary"], out["marks"], out["suite_problem"] = fmt.Sprintf("基準 %d 件を、統合した版で確かめました。", len(list)), list, ""
	return out
}

// survey は、範囲をまとめて見る独立レビュー。
func survey() m {
	found := []m{}
	_ = filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".txt" {
			return nil //nolint:nilerr // 読めないものは題材ではない
		}
		for _, l := range lines(p) {
			x := m{"title": p + " の「" + l + "」", "where": p, "condition": "この行を読む", "impact": "利用者の記録が消える", "basis": "ファイルを読んで確かめた", "acceptance": "受入条件には含まれない", "touches": []string{}}
			switch {
			case strings.HasPrefix(l, "危険"):
				x["touches"] = []string{"loss"}
			case strings.HasPrefix(l, "改善"):
				x["impact"] = "読みにくい"
			default:
				continue
			}
			found = append(found, x)
		}
		return nil
	})
	out := m{"verdict": "pass", "summary": "範囲の変更をまとめて確かめました。", "findings": found, "unconfirmed": []string{}}
	if len(found) > 0 {
		out["verdict"] = "fail"
	}
	return out
}

func sortOut(t task) m {
	items := []m{}
	for _, f := range t.Findings {
		file, line, _ := strings.Cut(f.Title, " の「")
		line = strings.TrimSuffix(line, "」")
		x := m{"id": f.ID, "action": "fix", "grave": true, "issue": "", "title": "「" + line + "」の行を取り除く", "body": fmt.Sprintf("[[削除 %s=%s]]", file, line), "acceptance": "その行が無い。", "size": "S", "reason": "この版で起きると確かめました。"}
		if len(t.Issues) == 1 {
			x["issue"] = t.Issues[0]
		}
		if strings.HasPrefix(line, "改善") {
			x["action"], x["grave"], x["reason"] = "improve", false, "急ぎません。"
		}
		items = append(items, x)
	}
	return m{"summary": fmt.Sprintf("指摘 %d 件の扱いを決めました。", len(items)), "items": items}
}
