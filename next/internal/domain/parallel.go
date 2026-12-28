package domain

import (
	"cmp"
	"slices"
	"strings"
)

// 並行している要求との整合。両立するかの意味の判断は SV が計画のときに行い、ここでは、何を照合の対象にするか、
// 矛盾が残る間にどの課題を止めるか、利用者の決定をどう伝えるかだけを決める。

// Parallel は、計画を作るときに照合した、並行する要求の控え。Requests に無い要求は、計画から参照できない。
type Parallel struct {
	Requests []string `json:"requests"`
	Omitted  int      `json:"omitted,omitempty"` // 多すぎて渡さなかった要求の数
}

// Adjustment は、合意と委譲の範囲内で SV が決めた、並行する要求との調整。
type Adjustment struct {
	RequestID string `json:"requestId"`
	Note      string `json:"note"`
}

// Peer は、並行している別の要求と、その終わっていない課題。
type Peer struct {
	Request Request
	Issues  []Issue
}

// Peers は、要求 self の計画で照合する、任されていて終わっていない別の要求。仕事が残っているものを先に、新しいものから並べる。
// 記録だけの要求は何も始めないので、達成か見送りになった要求は並行していないので、含めない。
func Peers(self string, requests []Request, issues []Issue) []Peer {
	var out []Peer
	for _, r := range slices.Backward(requests) {
		if r.ID == self || r.Status != Adopted {
			continue
		}
		p := Peer{Request: r}
		for _, i := range issues {
			if i.RequestID == r.ID && i.Unfinished() {
				p.Issues = append(p.Issues, i)
			}
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b Peer) int { return cmp.Compare(a.idle(), b.idle()) })
	return out
}

func (p Peer) idle() int {
	if len(p.Issues) > 0 || p.Request.Plan && !p.Request.Planned {
		return 0
	}
	return 1
}

func (i Issue) Unfinished() bool { return i.Status == Todo || i.Status == Running }

// 並行する要求との矛盾への回答。SV の案には AnswerAdjust に番号を付ける。
const (
	AnswerAdjust = "adjust-" // この要求の側を、SV の案のとおりに改める
	AnswerRevise = "revise"  // この要求の側を、補足に書いた条件に改める
	AnswerKeep   = "keep"    // この要求の条件を変えずに進める
)

// Unsettled は、課題 i を止めている、並行する要求との矛盾が残っているか。
// 答えの記録が見つからないものは、決まったとはみなさない。
func Unsettled(i Issue, conflicts []Decision) bool {
	return slices.ContainsFunc(i.Conflicts, func(id string) bool {
		return !slices.ContainsFunc(conflicts, func(d Decision) bool { return d.ID == id && d.Status == Answered })
	})
}

// Ruling は、矛盾について利用者が決めたことを、課題の担当と SV へ伝える文章。相手の要求の本文は含めない。
func Ruling(d Decision) string {
	text := d.Question + "\n→ " + OptionLabel(d, d.Answer)
	if n := slices.IndexFunc(d.Options, func(o Option) bool { return o.ID == d.Answer }); n >= 0 && strings.HasPrefix(d.Answer, AnswerAdjust) {
		text += ": " + d.Options[n].Effect
	}
	if d.Note != "" {
		text += "\n利用者の補足: " + d.Note
	}
	return text
}

// ApplyRuling は、答えの出た矛盾 d を、待っていた課題 i に反映する。
// 改められるのは、尋ねた要求の側だけ。その課題には決定を本文と受入条件に加え、開発・受入の評価・レビューの全員に同じ条件を伝える。
// 同じ判断を待っていた相手の側の課題は、待つのをやめるだけで、合意済みの内容を変えない。
func ApplyRuling(i *Issue, d Decision) {
	if i.RequestID != d.RequestID {
		i.Conflicts = slices.DeleteFunc(i.Conflicts, func(id string) bool { return id == d.ID })
		return
	}
	i.Body = strings.TrimSpace(i.Body + "\n\nほかの要求との矛盾について、利用者が決めたこと:\n" + Ruling(d))
	i.Acceptance = strings.TrimSpace(i.Acceptance + "\n\n利用者が決めたこと（上の条件と食い違うときは、こちらを優先する）:\n" + Ruling(d))
}
