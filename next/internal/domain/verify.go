package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// 必須の検証（受入テストと独立レビュー）に加える検証を、課題ごとに SV が選ぶ。
// ここで決めるのは、選んだものの結果をどう扱うかだけ。必須の証拠、上限、権限には触れず、足すことしかできない。

// VerifyBySV は、追加する検証を SV が選ぶ方針。開発方法の verify に書き、版に含めて固定する。空なら選ばない。
const VerifyBySV = "sv"

// 追加検証の種類。
const (
	ProbeProperty = "property" // 性質テスト: 入力や通知の順番を機械で作り、どの場合も守る性質を確かめる
	ProbeModel    = "model"    // モデル検査: 小さな状態モデルで操作の順序をたどり、実装と照合する
)

// 選択の結果。合否ではない。
const (
	Chosen = "chosen" // 追加検証を選んだ
	Plain  = "plain"  // 通常の検証で足りる
)

// 選べる数と時間の上限。検証の費用が、課題そのものより大きくならないようにする。
const (
	MaxProbes  = 3
	MaxMinutes = 60
)

// Probe は、SV が選んだ追加検証の 1 つ。結果の証拠にも、実際に動かした内容の写しを残す。
type Probe struct {
	ID        string   `json:"id"` // 選択の中の番号
	Kind      string   `json:"kind"`
	Aim       string   `json:"aim"`       // 確かめる性質
	Why       string   `json:"why"`       // 通常の検証では足りない理由
	Normal    string   `json:"normal"`    // 通常想定する条件
	Assumed   string   `json:"assumed"`   // 耐性試験の仮定。起きると確かめたものではない。無ければ空
	Uncovered string   `json:"uncovered"` // 合格しても未確認のまま残る範囲
	Impact    string   `json:"impact"`    // 性質が破れたときの利用者への影響
	Touches   []string `json:"touches"`   // 通常想定する条件で性質が破れると起きると、選んだときに想定した害
	Minutes   int      `json:"minutes"`   // かけてよい時間
	Command   []string `json:"command"`   // 選択では、対象の版にある検証を使うときだけ。空なら新しく作る
	Proof     string   `json:"proof"`     // 実際に確かめたときだけ出力に現れる文字列
	Blocked   string   `json:"blocked,omitempty"`
	Suite     string   `json:"suite,omitempty"` // 作ったものを固定した写し（Kit.Items だけ）
}

// Kit は、新しく作って固定した追加検証。
type Kit struct {
	About string  `json:"about"` // 対象の選択の証拠
	Round int     `json:"round"`
	Hash  string  `json:"hash"`  // 最後に固定した写し
	Items []Probe `json:"items"` // ID・Suite と、Command・Proof か Blocked だけを使う。作り直すものだけが入れ替わる
}

// ProbeName は種類の名前。
func ProbeName(kind string) string {
	if n, ok := map[string]string{ProbeProperty: "性質テスト", ProbeModel: "モデル検査"}[kind]; ok {
		return n
	}
	return kind
}

// CheckProbes は、SV の選択に、後から追うのに要る根拠が揃っているか。
func CheckProbes(reason string, ps []Probe) error {
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("選んだ理由がありません")
	}
	if len(ps) > MaxProbes {
		return fmt.Errorf("追加検証が %d 件あります（%d 件まで）", len(ps), MaxProbes)
	}
	for i, p := range ps {
		for _, x := range [][2]string{{"確かめる性質", p.Aim}, {"選んだ理由", p.Why}, {"通常想定する条件", p.Normal}, {"未確認の範囲", p.Uncovered}, {"破れたときの影響", p.Impact}} {
			if strings.TrimSpace(x[1]) == "" {
				return fmt.Errorf("%d 件目の追加検証に、%sがありません", i+1, x[0])
			}
		}
		if p.Minutes < 1 || p.Minutes > MaxMinutes {
			return fmt.Errorf("%d 件目の追加検証の時間は 1〜%d 分で指定してください", i+1, MaxMinutes)
		}
		if len(p.Command) > 0 {
			if err := CheckCommand(p); err != nil {
				return fmt.Errorf("%d 件目の追加検証: %w", i+1, err)
			}
		}
	}
	return nil
}

// CheckCommand は、動かしたことを結果から確かめられる指定か。
func CheckCommand(p Probe) error {
	if len(p.Command) == 0 || strings.TrimSpace(p.Command[0]) == "" {
		return fmt.Errorf("コマンドがありません")
	}
	if strings.TrimSpace(p.Proof) == "" {
		return fmt.Errorf("実際に確かめたことを示す出力（proof）の指定がありません")
	}
	return nil
}

// Resolve は、選択と作ったものを合わせ、実際に動かす内容と受入テストとは別に固定した写しの値を返す。
// まだ作っていなければ ok は false。
func (r Run) Resolve(pick Evidence, p Probe) (out Probe, suite string, ok bool) {
	if len(p.Command) > 0 {
		return p, "", true
	}
	if r.Kit == nil || r.Kit.About != pick.ID {
		return p, "", false
	}
	for _, x := range r.Kit.Items {
		if x.ID == p.ID {
			p.Command, p.Proof, p.Blocked = x.Command, x.Proof, x.Blocked
			return p, cmp.Or(x.Suite, r.Kit.Hash), true
		}
	}
	return p, "", false
}

// ProbeResult は、いまの提出版・参照・委譲・選択・作ったものに一致する、追加検証の最新の結果。
func ProbeResult(all []Evidence, r Run, pick Evidence, id string) *Evidence {
	n := slices.IndexFunc(pick.Probes, func(p Probe) bool { return p.ID == id })
	if n < 0 {
		return nil
	}
	_, suite, ok := r.Resolve(pick, pick.Probes[n])
	if !ok {
		return nil
	}
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		if e.Kind == EvidenceProbe && e.RunID == r.ID && e.Revision == r.Revision && e.RefsKey == RefsKey(r.Refs) && e.Delegation == r.Delegation &&
			e.About == pick.ID && e.Suite == suite && len(e.Probes) == 1 && e.Probes[0].ID == id {
			return &e
		}
	}
	return nil
}

// ProbeFailed は、この選択のこの追加検証が、どの提出版かで不合格になったことがあるか。
// あれば作り直さない。作り直した検証の合格では、前の検証が示した反例の解消を確かめられないため。
func ProbeFailed(all []Evidence, pick Evidence, id string) bool {
	return slices.ContainsFunc(all, func(e Evidence) bool {
		return e.Kind == EvidenceProbe && e.About == pick.ID && e.Verdict == Fail && len(e.Probes) == 1 && e.Probes[0].ID == id
	})
}

// ProbeKey は、どの選択のどの追加検証かを示す値。
func ProbeKey(result Evidence) string { return result.About + "/" + result.Probes[0].ID }

// ProbeFinding は、合格しなかった追加検証を、レビューの指摘と同じ判断に渡す形にする。
// 起きたことの扱い（今回直す・後で直す・対応しない・利用者が決める）は、既存の規則のまま変えない。
func ProbeFinding(e Evidence) Finding {
	p := e.Probes[0]
	f := Finding{Probe: ProbeKey(e), Result: e.Verdict, Where: strings.Join(p.Command, " "), Impact: p.Impact, Acceptance: "SV が選んだ追加検証（" + ProbeName(p.Kind) + "）。必須の受入テストとは別の結果",
		Condition: "通常想定する条件: " + p.Normal + "\n耐性試験の仮定（起きると確かめたものではない）: " + orNothing(p.Assumed)}
	if f.Where == "" {
		f.Where = "追加検証 " + p.ID
	}
	f.Basis = e.Summary + "\n" + e.Detail
	if e.Verdict == Fail {
		f.Title, f.Touches, f.Supposed = "追加検証が不合格: "+p.Aim, p.Touches, p.Touches
		return f
	}
	f.Title = "追加検証を実施できていない: " + p.Aim
	if len(p.Touches) > 0 { // 破れると害のある性質が分からないままなので、SV だけでは先送りできない
		f.State, f.Now = Unknown, "追加検証を実施できず、性質が保たれているか分かりません"
	}
	return f
}

func orNothing(s string) string {
	if strings.TrimSpace(s) == "" {
		return "なし"
	}
	return s
}

// Renew は、前の版の追加検証の指摘のうち、新しい提出版でも合格しなかったものを、その版の結果に合わせる。
// 前の反例と同じとは限らないので、前の版で確かめた害は、この版で確かめ直すまで想定した害に戻す。害そのものは消さず、SV だけで先送りできるようにはしない。
func Renew(carried []Finding, results []Evidence) []Finding {
	out := slices.Clone(carried)
	for i := range out {
		f := &out[i]
		for _, e := range results {
			if f.Probe != ProbeKey(e) || e.Verdict == Pass {
				continue
			}
			f.Supposed = slices.Clone(f.Touches)
			if e.Verdict == f.Result {
				f.Basis = e.Summary + "\n" + e.Detail
			}
		}
	}
	return out
}

// ProbeChecks は、前の版の追加検証の指摘が、この版で動かした結果からどうなったか。レビュー担当の答えではなく、結果だけで決める。
// fresh は、この版で新しく分かった、合格しなかった結果。
func ProbeChecks(carried []Finding, results []Evidence) (known map[string]Check, fresh []Finding) {
	known = map[string]Check{}
	for _, e := range results {
		p, seen := e.Probes[0], false
		for _, f := range carried {
			if f.Probe != ProbeKey(e) {
				continue
			}
			c := Check{Basis: "追加検証「" + p.Aim + "」を提出版で実施しました。" + e.Summary + "\n" + e.Detail}
			switch {
			case e.Verdict == Pass, e.Verdict == Fail && f.Result == Unknown: // 実施できるようになった。不合格は、別の指摘にする
				c.State, c.Basis = StateResolved, "追加検証「"+p.Aim+"」を提出版で実施しました。"+e.Summary
			case e.Verdict == Fail:
				c.State, seen = StateRemains, true // 想定した害は、元の指摘に残っている
				c.Basis = "追加検証「" + p.Aim + "」は、この提出版でも不合格でした。反例が前の版と同じとは限りません。この版の出力で確かめてください。\n" + e.Detail
			case f.Result == Unknown && len(p.Touches) == 0:
				c.State, seen = StateRemains, true
			default:
				c.State, seen = Unknown, true
			}
			known[f.ID] = c
		}
		if e.Verdict != Pass && !seen {
			fresh = append(fresh, ProbeFinding(e))
		}
	}
	return known, fresh
}

// missingProbes は、SV の選んだ追加検証について、完了に足りないもの。合格しなかった結果は、指摘として判断に渡っていなければならない。
func missingProbes(f CompletionFacts) (out []string) {
	if f.Verify == "" {
		return nil
	}
	pick := Find(f.Evidence, f.Run, EvidencePick)
	if pick == nil {
		return []string{"追加検証を使うかの SV の選択"}
	}
	review := Find(f.Evidence, f.Run, f.Run.Verifier())
	for _, p := range pick.Probes {
		e := ProbeResult(f.Evidence, f.Run, *pick, p.ID)
		switch {
		case e == nil:
			out = append(out, "提出版での追加検証「"+p.Aim+"」の結果")
		case e.Verdict != Pass && review != nil && !slices.ContainsFunc(review.Findings, func(x Finding) bool { return x.ID != "" && x.Probe == ProbeKey(*e) }):
			out = append(out, "合格していない追加検証「"+p.Aim+"」の扱いの判断")
		}
	}
	return out
}
