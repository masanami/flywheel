package domain

import (
	"slices"
	"strings"
	"testing"
)

// probed は、追加検証を 1 つ選び、提出版で合格した、完了にできる事実。
func probed() CompletionFacts {
	f := complete()
	f.Verify = VerifyBySV
	p := Probe{ID: "V1", Kind: ProbeModel, Aim: "上限を超えない", Normal: "2 者", Impact: "二重に動く", Command: []string{"check"}, Proof: "ok"}
	pick := Evidence{ID: "P", RunID: "E", Kind: EvidencePick, Revision: "b", RefsKey: "a@1;", Delegation: 2, Verdict: Chosen, Probes: []Probe{p}}
	got := Evidence{ID: "G", RunID: "E", Kind: EvidenceProbe, Revision: "r", RefsKey: "a@1;", Delegation: 2, Verdict: Pass, About: "P", Probes: []Probe{p}}
	f.Evidence = append(f.Evidence, pick, got)
	return f
}

func at(f *CompletionFacts, kind string) *Evidence {
	return &f.Evidence[slices.IndexFunc(f.Evidence, func(e Evidence) bool { return e.Kind == kind })]
}

// 選んだ検証の結果が、版・範囲・参照・選択のどれかで食い違うか、合格していなければ、合格として完了にしない。必須の検証は、選択に関わらず要る。
func TestMissingProbes(t *testing.T) {
	if m := Missing(probed()); len(m) != 0 {
		t.Fatalf("揃っているのに不足 = %q", m)
	}
	plain := probed()
	at(&plain, EvidencePick).Probes = nil
	plain.Evidence = plain.Evidence[:len(plain.Evidence)-1]
	if m := Missing(plain); len(m) != 0 {
		t.Errorf("追加検証なしの選択で不足 = %q", m)
	}
	old := complete() // 選び方を持たない版で始めた実行
	if m := Missing(old); len(m) != 0 {
		t.Errorf("以前の実行で不足 = %q", m)
	}
	for name, c := range map[string]struct {
		edit func(*CompletionFacts)
		want string
	}{
		"選択なし":      {func(f *CompletionFacts) { at(f, EvidencePick).Kind = "x" }, "SV の選択"},
		"前の範囲の選択":   {func(f *CompletionFacts) { at(f, EvidencePick).Delegation = 1 }, "SV の選択"},
		"結果なし":      {func(f *CompletionFacts) { at(f, EvidenceProbe).Kind = "x" }, "提出版での追加検証"},
		"別の版の結果":    {func(f *CompletionFacts) { at(f, EvidenceProbe).Revision = "old" }, "提出版での追加検証"},
		"別の参照の結果":   {func(f *CompletionFacts) { at(f, EvidenceProbe).RefsKey = "" }, "提出版での追加検証"},
		"前の範囲の結果":   {func(f *CompletionFacts) { at(f, EvidenceProbe).Delegation = 1 }, "提出版での追加検証"},
		"別の選択の結果":   {func(f *CompletionFacts) { at(f, EvidenceProbe).About = "Q" }, "提出版での追加検証"},
		"別の検証の結果":   {func(f *CompletionFacts) { at(f, EvidenceProbe).Probes = []Probe{{ID: "V2"}} }, "提出版での追加検証"},
		"別の写しの結果":   {func(f *CompletionFacts) { at(f, EvidenceProbe).Suite = "k" }, "提出版での追加検証"},
		"作成の前":      {func(f *CompletionFacts) { at(f, EvidencePick).Probes[0].Command = nil }, "提出版での追加検証"},
		"破れ":        {func(f *CompletionFacts) { at(f, EvidenceProbe).Verdict = Fail }, "扱いの判断"},
		"実施不能":      {func(f *CompletionFacts) { at(f, EvidenceProbe).Verdict = Unknown }, "扱いの判断"},
		"受入テストの不合格": {func(f *CompletionFacts) { at(f, EvidenceAfter).Verdict = Fail }, "受入テストの合格"},
		"レビューなし":    {func(f *CompletionFacts) { at(f, EvidenceReview).Kind = "x" }, "独立レビュー"},
	} {
		f := probed()
		if c.edit(&f); !strings.Contains(strings.Join(Missing(f), "、"), c.want) {
			t.Errorf("%s: 不足 = %q", name, Missing(f))
		}
		if _, blocks := ResidualRisks(f); len(blocks) == 0 {
			t.Errorf("%s: 残存リスクとして受け入れられる", name)
		}
	}
}

// 合格しなかった結果は、レビューの指摘と同じ規則で扱う。
func TestProbeFindingIsSettledLikeOthers(t *testing.T) {
	for _, c := range []struct {
		verdict, action string
		touches         []string
		want            string
	}{
		{Fail, ActLater, nil, ActLater},
		{Fail, ActNone, []string{TouchLoss}, ActAsk},
		{Fail, ActNow, []string{TouchLoss}, ActNow},
		{Unknown, ActLater, nil, ActLater},
		{Unknown, ActLater, []string{TouchLoss}, ActAsk},
	} {
		e := Evidence{About: "P", Verdict: c.verdict, Probes: []Probe{{ID: "V1", Aim: "性質", Normal: "通常", Assumed: "仮定", Impact: "影響", Touches: c.touches}}}
		f := Number(nil, []Finding{ProbeFinding(e)})[0]
		if got, _ := Settle(f, Call{Action: c.action, By: "sv"}); got != c.want || f.ID != "F1" || !strings.Contains(f.Condition, "通常想定する条件: 通常") || !strings.Contains(f.Condition, "ではない）: 仮定") {
			t.Errorf("%+v → %s 指摘 %+v", c, got, f)
		}
	}
}

// 想定した害は、確かめた害と分ける。分けても、SV だけで先送りできる範囲は広がらない。
func TestSupposedHarmIsNotConfirmed(t *testing.T) {
	e := Evidence{About: "P", Verdict: Fail, Probes: []Probe{{ID: "V1", Aim: "性質", Normal: "通常", Impact: "影響", Touches: []string{TouchLoss}}}}
	f := Number(nil, []Finding{ProbeFinding(e)})[0]
	if sure, maybe := f.Harms(); sure != "" || maybe != "データの消失" {
		t.Errorf("確かめた害 %q 想定した害 %q", sure, maybe)
	}
	if got, why := Settle(f, Call{Action: ActNone, By: "sv"}); got != ActAsk || !strings.Contains(why, "どちらの条件での不合格か") {
		t.Errorf("%s %s", got, why)
	}
	known, _ := ProbeChecks([]Finding{f}, []Evidence{e})
	open, _, _ := Recheck([]Finding{f}, known, nil)
	if sure, _ := open[0].Harms(); sure != "" {
		t.Errorf("動かし直しただけで害を確かめたことになった: %+v", open)
	}
	review := Evidence{Kind: EvidenceReview, Findings: open}
	judged := Carried([]Evidence{review, {Kind: EvidenceJudge, Calls: []Call{{ID: f.ID, Outcome: ActNow, Touches: []string{TouchLoss}}}}})
	if sure, maybe := judged[0].Harms(); sure != "データの消失" || maybe != "" {
		t.Errorf("SV が認めた後の害 %q %q", sure, maybe)
	}
	if got, why := Settle(judged[0], Call{Action: ActLater, By: "sv"}); got != ActAsk || strings.Contains(why, "どちらの条件") {
		t.Errorf("認めた害の扱い = %s %s", got, why)
	}
}

// 前の版で確かめた害は、新しい版の不合格や実施不能だけでは、その版で確かめたことにならない。先送りできるようにもならない。
func TestRenewedProbeFindingForgetsProof(t *testing.T) {
	result := func(verdict, detail string) Evidence {
		return Evidence{About: "P", Verdict: verdict, Detail: detail, Probes: []Probe{{ID: "V1", Aim: "性質"}}}
	}
	f := ProbeFinding(result(Fail, "前の反例"))
	f.ID = "F1"
	f.Confirm([]string{TouchLoss}) // 選んだときには想定していなかった害を、前の版で SV が認めた
	other := Finding{ID: "F2", Touches: []string{TouchSecret}}
	for _, now := range []Evidence{result(Fail, "別の反例"), result(Unknown, "")} {
		carried := []Finding{f, other}
		known, fresh := ProbeChecks(carried, []Evidence{now})
		open, _, _ := Recheck(Renew(carried, []Evidence{now}), known, nil)
		if sure, maybe := open[0].Harms(); sure != "" || maybe != "データの消失" || len(fresh) != 0 {
			t.Errorf("%s: 確かめた害 %q 想定した害 %q", now.Verdict, sure, maybe)
		}
		if now.Verdict == Fail && (!strings.Contains(open[0].Basis, "別の反例") || strings.Contains(open[0].Basis+open[0].Now, "前の反例")) {
			t.Errorf("根拠 = %q %q", open[0].Basis, open[0].Now)
		}
		if got, _ := Settle(open[0], Call{Action: ActLater, By: "sv"}); got != ActAsk {
			t.Errorf("%s: SV だけで先送りできる", now.Verdict)
		}
		if sure, _ := open[1].Harms(); sure != "情報の混入" { // レビュー担当の指摘の扱いは変えない
			t.Errorf("レビューの害 = %q", sure)
		}
		if sure, _ := carried[0].Harms(); sure != "データの消失" {
			t.Errorf("前の版の記録を書き換えた: %q", sure)
		}
	}
}

// 前の版の結果は、新しい版で動かした結果だけで見直す。
func TestProbeChecks(t *testing.T) {
	result := func(v string, touches ...string) Evidence {
		return Evidence{About: "P", Verdict: v, Probes: []Probe{{ID: "V1", Aim: "性質", Touches: touches}}}
	}
	for name, c := range map[string]struct {
		before, now Evidence
		state       string
		fresh       int
	}{
		"直った":        {result(Fail), result(Pass), StateResolved, 0},
		"まだ破れる":      {result(Fail), result(Fail), StateRemains, 0},
		"破れた後に実施不能":  {result(Fail), result(Unknown), Unknown, 0},
		"実施不能のまま":    {result(Unknown), result(Unknown), StateRemains, 0},
		"害のある性質が不明":  {result(Unknown, TouchLoss), result(Unknown, TouchLoss), Unknown, 0},
		"実施したら破れていた": {result(Unknown), result(Fail), StateResolved, 1},
	} {
		f := ProbeFinding(c.before)
		f.ID = "F1"
		known, fresh := ProbeChecks([]Finding{f, {ID: "F2"}}, []Evidence{c.now})
		if len(known) != 1 || known["F1"].State != c.state || len(fresh) != c.fresh {
			t.Errorf("%s: %+v 新しい指摘 %d 件", name, known, len(fresh))
		}
	}
	other := ProbeFinding(result(Fail))
	other.ID, other.Probe = "F1", "Q/V1" // 選び直す前の結果は、レビュー担当が確かめる
	if known, fresh := ProbeChecks([]Finding{other}, []Evidence{result(Pass)}); len(known)+len(fresh) != 0 {
		t.Errorf("別の選択の結果で解消した: %+v", known)
	}
}

func TestCheckProbes(t *testing.T) {
	good := Probe{Aim: "a", Why: "w", Normal: "n", Uncovered: "u", Impact: "i", Minutes: 1, Command: []string{"go"}, Proof: "p"}
	if err := CheckProbes("理由", []Probe{good}); err != nil {
		t.Error(err)
	}
	if err := CheckProbes("理由", nil); err != nil {
		t.Error(err)
	}
	for name, edit := range map[string]func(*Probe){
		"性質": func(p *Probe) { p.Aim = "" }, "通常の条件": func(p *Probe) { p.Normal = " " }, "未確認": func(p *Probe) { p.Uncovered = "" }, "影響": func(p *Probe) { p.Impact = "" },
		"時間なし": func(p *Probe) { p.Minutes = 0 }, "長すぎる": func(p *Probe) { p.Minutes = 61 }, "確かめた印": func(p *Probe) { p.Proof = "" }, "空のコマンド": func(p *Probe) { p.Command = []string{""} },
	} {
		p := good
		if edit(&p); CheckProbes("理由", []Probe{p}) == nil {
			t.Errorf("%s が無くても通る", name)
		}
	}
	if CheckProbes("", nil) == nil || CheckProbes("理由", slices.Repeat([]Probe{good}, MaxProbes+1)) == nil {
		t.Error("理由なしか、多すぎる選択が通る")
	}
}
