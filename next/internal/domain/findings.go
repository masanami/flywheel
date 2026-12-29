package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// 独立レビューは見つけた事実を報告し、今回直すかは SV が決める。ここには、その判断をどこまで受け入れるかの規則を置く。

// レビューの指摘への対応を SV が決める方針。開発方法の版に含めて固定し、判断の 1 件ごとに Call.Rule として残す。
// 始まっている実行は、始めたときの方針のまま終わる。空の版（この方針より前に始まった実行）は、レビュー担当の重大判定で差し戻す。
const (
	// JudgeBySV では、独立レビューとの見解の違いだけで利用者に尋ねない。
	JudgeBySV = "sv-3"
	// JudgeAcceptance では、受入条件以外の害の見解が分かれると尋ねる。
	JudgeAcceptance = "sv-2"
	// JudgeStrict は、前の方針。受入条件の不成立も、権限・情報・データの害と同じく、SV だけでは先送りできない。
	JudgeStrict = "sv-1"
)

// 指摘が起こすと確かめた害。重大度ではなく、先送りしてよいかを照合するための事実。
const (
	TouchAcceptance = "acceptance" // 受入条件の結果が得られない
	TouchPermission = "permission" // 委譲や権限の範囲を越える
	TouchSecret     = "secret"     // 秘密など、入ってはいけない情報が混ざる
	TouchLoss       = "loss"       // データが消えるか壊れる
)

// TouchName は害の名前。
func TouchName(t string) string {
	if n, ok := map[string]string{TouchAcceptance: "受入条件を満たさない", TouchPermission: "権限の逸脱", TouchSecret: "情報の混入", TouchLoss: "データの消失"}[t]; ok {
		return n
	}
	return t
}

// 前の版の指摘を、新しい版で確かめ直した結果。
const (
	StateResolved = "resolved"
	StateRemains  = "remains"
)

// 指摘への対応。
const (
	ActNow   = "now"   // 今回直す
	ActLater = "later" // 後続候補に残す
	ActNone  = "none"  // 対応しない（理由は残す）
	ActAsk   = "ask"   // SV だけでは決められない。利用者が決める
)

// Call は、1 つの指摘への対応の判断。
type Call struct {
	ID        string   `json:"id"` // Finding.ID
	Title     string   `json:"title"`
	Action    string   `json:"action"` // SV か利用者の答え: now|later|none|unknown
	Touches   []string `json:"touches,omitempty"`
	Reason    string   `json:"reason"`
	Remaining string   `json:"remaining,omitempty"` // 直さない間に残る影響
	Size      string   `json:"size,omitempty"`
	Same      string   `json:"same,omitempty"` // 同じ問題をすでに残した後続候補か、先に挙がった指摘
	By        string   `json:"by"`             // sv|user
	Outcome   string   `json:"outcome"`        // 規則を当てた後の対応
	Why       string   `json:"why,omitempty"`  // Action のとおりにしなかった、Flywheel の規則による理由。SV の見解ではない
	Rule      string   `json:"rule,omitempty"` // 当てた規則（方針の版）。空なら JudgeStrict
}

// Settle は、指摘と SV の判断を変えず、開始時の規則で今回の対応を決める。
// 追加検証、未確認の再レビュー、未知の規則には見解の相違による例外を適用しない。
func Settle(f Finding, c Call) (outcome, why string) {
	if c.Action != ActNow && c.Action != ActLater && c.Action != ActNone {
		return ActAsk, "SV が決められない指摘は、利用者が決めるまで完了にしません"
	}
	if c.Action == ActNow || c.By == "user" {
		return c.Action, ""
	}
	if (c.Rule == JudgeBySV || c.Rule == JudgeAcceptance) && f.Probe == "" { // 知らない版には、厳しい方を当てる
		f.Touches, c.Touches = without(f.Touches, []string{TouchAcceptance}), without(c.Touches, []string{TouchAcceptance})
	}
	if len(c.Touches) > 0 {
		return ActNow, "SV が認めた問題（" + touchNames(c.Touches) + "）は先送りできないため、今回直します"
	}
	if len(f.Supposed) > 0 && len(f.Supposed) == len(f.Touches) && f.State != Unknown {
		return ActAsk, "追加検証が不合格です。通常想定する条件で性質が破れたのなら「" + touchNames(f.Supposed) + "」につながりますが、どちらの条件での不合格かは記録だけでは決まらず、SV はこの版でその害を認めていません"
	}
	if len(f.Touches) > len(f.Supposed) {
		if c.Rule == JudgeBySV && f.Probe == "" && f.State != Unknown && c.By == "sv" && strings.TrimSpace(c.Reason) != "" {
			return c.Action, ""
		}
		return ActAsk, "レビューは「" + touchNames(f.Touches) + "」と報告し、SV はそう見ていません。この種の問題は、SV の判断だけでは先送りしません"
	}
	if f.State == Unknown && f.Probe != "" {
		return ActAsk, "追加検証を実施できず、破れると影響の大きい性質を確かめられていません"
	}
	if f.State == Unknown { // 前に後回しにした指摘でも、いまの影響が分からないままでは先送りできない
		return ActAsk, "前の提出版の問題が直ったかを確かめられていません"
	}
	return c.Action, ""
}

// Breach は、受入条件の違反の報告を残したまま、課題を完了にしたことの記録。違反が無くなったことにはしない。
type Breach struct {
	ID        string `json:"id"` // Finding.ID
	Title     string `json:"title"`
	Condition string `json:"condition"`
	Remaining string `json:"remaining"` // 残る影響
	Reported  bool   `json:"reported"`  // 独立レビューが違反と報告した
	Admitted  bool   `json:"admitted"`  // SV も違反と認めた
	Outcome   string `json:"outcome"`   // later|none
	Reason    string `json:"reason"`
	By        string `json:"by"` // 残すと決めた者: sv|user
	Revision  string `json:"revision"`
	Judge     string `json:"judge"` // 判断の証拠
}

// Breaches は、受入条件の違反の報告のうち、直さずに残すもの。
// 対応しないと決めたものは、SV も違反と認めたときだけ数える。事実と違うとされた報告は、判断の証拠にだけ残る。
func Breaches(review, j Evidence) (out []Breach) {
	calls, _ := Judge(review.Findings, j.Calls)
	for i, c := range calls {
		f := review.Findings[i]
		b := Breach{ID: f.ID, Title: f.Title, Condition: f.Condition, Remaining: cmp.Or(c.Remaining, f.Impact), Outcome: c.Outcome, Reason: c.Reason, By: c.By, Revision: j.Revision, Judge: j.ID,
			Reported: f.Probe == "" && slices.Contains(without(f.Touches, f.Supposed), TouchAcceptance), Admitted: slices.Contains(c.Touches, TouchAcceptance)}
		if c.Outcome == ActLater && (b.Reported || b.Admitted) || c.Outcome == ActNone && b.Admitted {
			out = append(out, b)
		}
	}
	return out
}

// Held は、その規則で、SV の判断だけでは先送りできない害の名前。
func Held(rule string) string {
	if rule == JudgeBySV || rule == JudgeAcceptance {
		return touchNames([]string{TouchPermission, TouchSecret, TouchLoss})
	}
	return touchNames([]string{TouchAcceptance, TouchPermission, TouchSecret, TouchLoss})
}

// Harms は、起きると確かめた害と、想定しただけの害の名前。
func (f Finding) Harms() (confirmed, supposed string) {
	return touchNames(without(f.Touches, f.Supposed)), touchNames(f.Supposed)
}

// Confirm は、確かめた害を加える。想定していた害なら、確かめたものとして扱う。
func (f *Finding) Confirm(touches []string) {
	f.Touches, f.Supposed = union(f.Touches, touches), without(f.Supposed, touches)
}

func touchNames(ts []string) string {
	var out []string
	for _, t := range ts {
		out = append(out, TouchName(t))
	}
	return strings.Join(out, "、")
}

// Judge は、指摘ごとの判断に規則を当て、全体の判定を返す。
// Fail は今回直す指摘があること、Unknown は利用者の判断が要ること、Pass は今回直す指摘が無いこと。
// 判断の無い指摘は、判断できていないものとして扱う。
func Judge(fs []Finding, calls []Call) ([]Call, string) {
	out, verdict := []Call{}, Pass
	for _, f := range fs {
		c := Call{ID: f.ID, By: "sv"}
		if i := slices.IndexFunc(calls, func(c Call) bool { return c.ID == f.ID }); i >= 0 {
			c = calls[i]
		}
		c.Title = f.Title
		c.Outcome, c.Why = Settle(f, c)
		switch {
		case c.Outcome == ActNow:
			verdict = Fail
		case c.Outcome == ActAsk && verdict == Pass:
			verdict = Unknown
		}
		out = append(out, c)
	}
	return out, verdict
}

// CheckCalls は、SV の答えがすべての指摘に 1 つずつ、根拠を添えて対応しているか。
func CheckCalls(fs []Finding, calls []Call) error {
	seen := map[string]bool{}
	for _, c := range calls {
		switch {
		case !slices.ContainsFunc(fs, func(f Finding) bool { return f.ID == c.ID }):
			return fmt.Errorf("指摘 %q はありません", c.ID)
		case seen[c.ID]:
			return fmt.Errorf("指摘 %s への判断が重なっています", c.ID)
		case strings.TrimSpace(c.Reason) == "":
			return fmt.Errorf("指摘 %s への判断に理由がありません", c.ID)
		case c.Action == ActLater && strings.TrimSpace(c.Remaining) == "":
			return fmt.Errorf("後で直す指摘 %s に、残る影響がありません", c.ID)
		}
		seen[c.ID] = true
	}
	for _, f := range fs {
		if !seen[f.ID] {
			return fmt.Errorf("指摘 %s への判断がありません", f.ID)
		}
	}
	return nil
}

// Check は、前の版の指摘を新しい版で確かめた結果。
type Check struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	State string `json:"state"` // resolved|remains|unknown
	Basis string `json:"basis"`

	Touches []string `json:"touches,omitempty"` // この版でも起きると確かめた害
}

// Carried は、これまでの版で見つかり、まだ解消を確かめていない指摘。対応しないと決めたものは除く。
func Carried(evidence []Evidence) []Finding {
	var out []Finding
	at := func(id string) int { return slices.IndexFunc(out, func(f Finding) bool { return f.ID == id }) }
	for _, e := range evidence {
		switch e.Kind {
		case EvidenceReview, EvidenceEvaluate:
			for _, c := range e.Checks {
				if i := at(c.ID); i >= 0 && c.State == StateResolved {
					out = slices.Delete(out, i, i+1)
				}
			}
			for _, f := range e.Findings {
				if f.ID == "" {
					continue // 重大判定で差し戻していた頃の指摘
				}
				if i := at(f.ID); i >= 0 {
					out[i] = f
				} else {
					out = append(out, f)
				}
			}
		case EvidenceJudge:
			for _, c := range e.Calls {
				if i := at(c.ID); i >= 0 && c.Outcome == ActNone {
					out = slices.Delete(out, i, i+1)
				} else if i >= 0 {
					out[i].Confirm(c.Touches) // SV が認めた害も、解消を確かめる対象になる
				}
			}
		}
	}
	return out
}

// Recheck は、前の指摘のうち新しい版にも残るもの（確かめられなかったものを含む）と、確かめた結果を返す。
//
//   - 答えの無い指摘は、解消したとみなさない。
//   - 害を確かめた指摘は、解消したという答えに説明が無ければ、解消したとみなさない。害の無い指摘は SV の判断だけでも残せるので、
//     解消を確かめたという答えだけで足り、説明が無かったことを記録に残す。
//   - 同じ問題が found に改めて報告されていれば、元の指摘にまとめる。解消したという答えとは食い違うので、残っているとみなす。
//     確かめられないという答えは、推測でも書ける再報告では解けないので、そのまま残す。
//   - 直ったという答えでも、この版で起きる害が挙がっていれば、残っているとみなす。
//   - 残る指摘では、この版で新しく分かった害を加え、前に確かめた害も残っているものとして扱う。レビューが害を減らすには、解消したと答えて、残りを新しい指摘にする。
//
// fresh は、まとめたものを除いた新しい指摘。
func Recheck(carried []Finding, got map[string]Check, found []Finding) (open []Finding, checks []Check, fresh []Finding) {
	fresh = slices.Clone(found)
	for _, f := range carried {
		c, ok := got[f.ID]
		if !ok {
			c = Check{State: Unknown, Basis: "レビューの報告にありませんでした"}
		}
		c.ID, c.Title = f.ID, f.Title
		c.Basis = strings.TrimSpace(c.Basis)
		switch {
		case c.State == StateResolved && len(c.Touches) > 0:
			c.State, c.Basis = StateRemains, "直ったという答えですが、この版でも害が起きると報告されています。"+c.Basis
		case c.State == StateResolved && c.Basis == "" && len(f.Touches) > 0:
			c.State, c.Basis = Unknown, "直ったという答えですが、確かめ方の説明がありません"
		case c.State == StateResolved && c.Basis == "":
			c.Basis = "レビュー担当は解消を確かめたと答えました（説明はありません）"
		case c.State != StateResolved && c.State != StateRemains:
			c.State = Unknown
		}
		f.Confirm(c.Touches) // 前は分からなかった害も、ここから先送りできなくなる
		fresh = slices.DeleteFunc(fresh, func(x Finding) bool {
			if FindingKey(x) != FindingKey(f) {
				return false
			}
			if c.State == StateResolved {
				c.State = StateRemains
			}
			f.Confirm(x.Touches)
			c.Basis += fmt.Sprintf("\nこの版でも同じ問題が報告されました（%s）。影響: %s 根拠: %s 受入条件との関係: %s", x.Where, x.Impact, x.Basis, x.Acceptance)
			return true
		})
		checks = append(checks, c)
		if c.State != StateResolved {
			f.State, f.Now = c.State, c.Basis
			open = append(open, f)
		}
	}
	return open, checks, fresh
}

// without は、a から b にあるものを除く。
func without(a, b []string) (out []string) {
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// Number は、新しい指摘に、この実行の中で重ならない ID を付ける。
func Number(evidence []Evidence, fs []Finding) []Finding {
	last := 0
	for _, e := range evidence {
		for _, f := range e.Findings {
			if n, err := strconv.Atoi(strings.TrimPrefix(f.ID, "F")); err == nil {
				last = max(last, n)
			}
		}
	}
	out := []Finding{}
	for i, f := range fs {
		f.ID = "F" + strconv.Itoa(last+i+1)
		if f.Probe == "" { // 新しい指摘に、前の版からの続きの印は付かない。追加検証の結果だけは、実施できなかったことを残す
			f.State, f.Now = "", ""
		}
		out = append(out, f)
	}
	return out
}

// Judged は、レビューの指摘がすべて片付いているか。版・委譲・参照の一致は Find が見る。
func Judged(all []Evidence, r Run, review Evidence) bool {
	if review.Verdict == Pass && !slices.ContainsFunc(review.Findings, func(f Finding) bool { return f.ID != "" }) {
		return true
	}
	j := JudgeOf(all, r, review)
	if j == nil {
		return false
	}
	_, verdict := Judge(review.Findings, j.Calls)
	return verdict == Pass
}

// JudgeOf は、そのレビューの指摘への最新の判断。別のレビューへの判断は使わない。
func JudgeOf(all []Evidence, r Run, review Evidence) *Evidence {
	if j := Find(all, r, EvidenceJudge); j != nil && j.About == review.ID {
		return j
	}
	return nil
}

// FindingKey は、別の実行でも同じ指摘だと分かる値。行番号と、空白の数や改行の違いだけを無視する。
// 発生条件や大文字と小文字の違い（-R と -r など）は、別の問題かもしれないので分ける。言い回しだけの違いは SV が見分ける（Call.Same）。
func FindingKey(f Finding) string {
	where, _, _ := strings.Cut(f.Where, ":")
	var parts []string
	for _, s := range []string{where, f.Title, f.Condition} {
		parts = append(parts, strings.Join(strings.Fields(s), " "))
	}
	return strings.Join(parts, "\n")
}
