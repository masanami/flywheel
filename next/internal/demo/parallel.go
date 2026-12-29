package demo

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// 計画の代役。行の題材を 1 行ごとの課題に分け、渡された並行する要求と照らす。
//   - 同じ行を、片方が加えて片方が除くなら、両立しない。
//   - 同じ行を同じように変えるなら、重ねずに相手の課題に任せる。
//   - 同じ文でも、ファイルが違えば両立する。

type peer struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Asked  []string `json:"asked"`
	Ruled  []string `json:"ruled"`
	Issues []struct {
		ID   string `json:"id"`
		Body string `json:"body"`
	} `json:"issues"`
}

type claim struct {
	edit
	issue string // 変える課題。まだ分けていなければ空
}

func (p peer) claims() []claim {
	var out []claim
	take := func(issue, body string) {
		for _, x := range (task{Body: body}).edits() {
			out = append(out, claim{x, issue})
		}
	}
	for _, i := range p.Issues {
		take(i.ID, cmp.Or(i.Body, p.Body))
	}
	if len(p.Issues) == 0 {
		take("", p.Body)
	}
	return out
}

func verb(add bool) string { return map[bool]string{true: "追記", false: "削除"}[add] }

func planLines(t task, es []edit) m {
	issues, conditions, adjusted, conflicts := []m{}, []m{}, []m{}, []m{}
	var shared []string
	for n, x := range es {
		key := fmt.Sprintf("k%d", n+1)
		state := map[bool]string{true: "ある", false: "ない"}[x.add]
		conditions = append(conditions, m{"text": fmt.Sprintf("%s に「%s」の行が%s", x.file, x.line, state), "covered": true})
		left := false
		for _, p := range t.Peers {
			at := slices.IndexFunc(p.claims(), func(c claim) bool { return c.file == x.file && c.line == x.line })
			if at < 0 {
				continue
			}
			c := p.claims()[at]
			if c.add == x.add {
				if c.issue != "" && !left {
					left, shared = true, append(shared, c.issue)
					adjusted = append(adjusted, m{"request": p.ID, "note": fmt.Sprintf("「%s」の%sは「%s」の課題に任せ、重ねません。", x.line, verb(x.add), p.Title)})
				}
				continue
			}
			if len(p.Ruled) > 0 {
				continue // 利用者がすでに決めた
			}
			conflicts = append(conflicts, m{"request": p.ID, "ours": fmt.Sprintf("%s に「%s」の行が%s", x.file, x.line, state), "theirs": fmt.Sprintf("%s に「%s」の行を%sする", c.file, c.line, verb(c.add)),
				"why": "同じファイルの同じ行を、片方は残し、片方は無くします。", "decide": "この行を残すか、無くすか。", "issues": []string{key}, "recommended": 0, "reason": "対象を分ければ、どちらの目的も果たせます。",
				"options": []m{{"label": "対象を分ける", "effect": fmt.Sprintf("[[追記 %s=%s（対象を分ける）]] だけを行い、元の行は変えない。", x.file, x.line)}},
				"asked":   strings.Join(p.Asked[:min(len(p.Asked), 1)], "")})
		}
		if !left {
			issues = append(issues, m{"key": key, "title": fmt.Sprintf("行「%s」を%sする（%s）", x.line, verb(x.add), x.file), "body": fmt.Sprintf("[[%s %s=%s]]", verb(x.add), x.file, x.line),
				"acceptance": fmt.Sprintf("%s に「%s」の行が%s。", x.file, x.line, state), "size": "S", "depends_on": []string{}})
		}
	}
	if len(issues) == 0 { // すべて相手に任せたときも、この要求の条件は確かめる
		x := es[0]
		issues = append(issues, m{"key": "check", "title": "任せた変更を確かめる", "body": fmt.Sprintf("相手の課題の成果で条件を満たすかを確かめる。[[%s %s=%s]]", verb(x.add), x.file, x.line),
			"acceptance": conditions[0]["text"], "size": "S", "depends_on": shared})
	}
	return m{"summary": fmt.Sprintf("課題 %d 件に分けました。", len(issues)), "issues": issues, "conditions": conditions,
		"parallel": m{"adjustments": adjusted, "conflicts": conflicts}}
}
