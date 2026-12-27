package domain

import "testing"

// 害のある問題と、確かめられない問題は、SV の先送りだけでは残らない。
func TestSettle(t *testing.T) {
	harm := func(ts ...string) Finding { return Finding{ID: "F1", Touches: ts} }
	for name, c := range map[string]struct {
		f    Finding
		c    Call
		want string
	}{
		"軽い指摘の先送り":       {harm(), Call{Action: ActLater}, ActLater},
		"軽い指摘でも今回直せる":    {harm(), Call{Action: ActNow}, ActNow},
		"対応しない":          {harm(), Call{Action: ActNone}, ActNone},
		"SV も受入の不成立を認めた": {harm(TouchAcceptance), Call{Action: ActLater, Touches: []string{TouchAcceptance}}, ActNow},
		"SV だけが混入に気付いた":  {harm(), Call{Action: ActLater, Touches: []string{TouchSecret}}, ActNow},
		"消失の見解が分かれた":     {harm(TouchLoss), Call{Action: ActLater}, ActAsk},
		"逸脱を対応しない":       {harm(TouchPermission), Call{Action: ActNone}, ActAsk},
		"判断不能":           {harm(), Call{Action: Unknown}, ActAsk},
		"判断なし":           {harm(), Call{}, ActAsk},
		"直ったか不明":         {Finding{State: Unknown, Was: ActNow}, Call{Action: ActLater}, ActAsk},
		"後回しのまま不明":       {Finding{State: Unknown, Was: ActLater}, Call{Action: ActLater}, ActLater},
		"利用者の先送り":        {harm(TouchLoss), Call{Action: ActLater, By: "user"}, ActLater},
	} {
		if got, why := Settle(c.f, c.c); got != c.want || (got != c.c.Action && why == "") {
			t.Errorf("%s = %s %q", name, got, why)
		}
	}
}

func TestCompletionNeedsJudgement(t *testing.T) {
	with := func(v string, calls ...Call) CompletionFacts {
		f := complete()
		r := &f.Evidence[2]
		r.ID, r.Verdict, r.Findings = "V-3", Found, []Finding{{ID: "F1"}, {ID: "F2"}}
		if v != "" {
			f.Evidence = append(f.Evidence, Evidence{RunID: "E", Kind: EvidenceJudge, Revision: "r", RefsKey: "a@1;", Delegation: 2, About: v, Verdict: Pass, Calls: calls})
		}
		return f
	}
	later, now, none := Call{ID: "F1", Action: ActLater}, Call{ID: "F2", Action: ActNow}, Call{ID: "F2", Action: ActNone}
	if m := Missing(with("V-3", later, none)); len(m) != 0 {
		t.Errorf("後で直すだけなのに不足 = %q", m)
	}
	old := with("V-3", later, none)
	old.Evidence[3].Revision = "old"
	scope := with("V-3", later, none)
	scope.Evidence[3].Delegation = 1
	red := with("V-3", later, none)
	red.Evidence[1].Verdict = Fail
	quiet := with("")
	quiet.Evidence[2].Verdict = Pass // 指摘を残した合格
	same := with("V-3", later, none)
	same.Evidence[2].Model = "opus"
	unsure := with("V-3", later, none)
	unsure.Evidence[2].Verdict = Unknown
	for name, f := range map[string]CompletionFacts{"判断なし": with(""), "今回直す指摘": with("V-3", later, now), "一部だけの判断": with("V-3", later), "別のレビューへの判断": with("V-1", later, none),
		"前の版への判断": old, "前の委譲での判断": scope, "受入不合格の先送り": red, "指摘を隠した合格": quiet, "開発と同じモデル": same, "調べきれないレビュー": unsure} {
		if len(Missing(f)) == 0 {
			t.Errorf("%s でも完了になる", name)
		}
	}
}

// 前の指摘は、解消を確かめるまで残る。報告に無いことを解消とみなさない。
func TestCarriedFindings(t *testing.T) {
	first := Evidence{Kind: EvidenceReview, Findings: Number(nil, []Finding{{ID: "F9", Title: "a", Touches: []string{TouchLoss}}, {Title: "b"}, {Title: "c"}, {Title: "d"}})}
	calls, verdict := Judge(first.Findings, []Call{{ID: "F1", Action: ActNow}, {ID: "F2", Action: ActLater}, {ID: "F3", Action: ActNone}, {ID: "F4", Action: ActNow}})
	if verdict != Fail {
		t.Fatalf("判定 = %s", verdict)
	}
	log := []Evidence{{Kind: EvidenceReview, Findings: []Finding{{Severity: "critical", Title: "以前の形"}}}, first, {Kind: EvidenceJudge, Calls: calls}}
	was := Carried(log)
	if len(was) != 3 || was[0].ID != "F1" || was[0].Was != ActNow || was[1].Was != ActLater {
		t.Fatalf("残り = %+v", was)
	}
	open, checks, fresh := Recheck(was, map[string]Check{"F1": {State: StateRemains, Basis: "一部は直った"}, "F2": {State: StateResolved}, "F7": {State: StateResolved}}, []Finding{{Title: "e"}})
	if len(fresh) != 1 || len(checks) != 3 || len(open) != 2 || open[0].State != StateRemains || len(open[0].Touches) != 0 || open[1].ID != "F4" || open[1].State != Unknown {
		t.Errorf("確認 = %+v %+v", open, checks)
	}
	log = append(log, Evidence{Kind: EvidenceReview, Checks: checks, Findings: append(open, Number(log, fresh)...)})
	if got := Carried(log); len(got) != 3 || got[2].ID != "F5" {
		t.Errorf("次へ残る指摘 = %+v", got)
	}
}

// 残った問題が新しい指摘として報告されても、元の指摘のまま数える。直ったという答えと食い違えば、残っているとみなす。
func TestReportedAgain(t *testing.T) {
	was := []Finding{{ID: "F1", Title: "甲", Where: "a.py:1", Was: ActNow}, {ID: "F2", Title: "乙", Where: "a.py:9", Was: ActLater}}
	open, checks, fresh := Recheck(was, map[string]Check{"F1": {State: StateResolved, Basis: "直った"}, "F2": {State: StateResolved}},
		[]Finding{{Title: "丙", Where: "a.py:1"}, {Title: "甲", Where: "a.py:4", Basis: "再現した", Touches: []string{TouchLoss}}})
	if len(open) != 1 || open[0].ID != "F1" || open[0].Was != ActNow || open[0].State != StateRemains || len(open[0].Touches) != 1 || checks[0].State != StateRemains || checks[1].State != StateResolved {
		t.Errorf("残り = %+v %+v", open, checks)
	}
	if len(fresh) != 1 || fresh[0].Title != "丙" {
		t.Errorf("新しい指摘 = %+v", fresh)
	}
}

func TestCheckCalls(t *testing.T) {
	fs := []Finding{{ID: "F1"}, {ID: "F2"}}
	ok := func(id string) Call { return Call{ID: id, Action: ActLater, Reason: "x", Remaining: "y"} }
	if err := CheckCalls(fs, []Call{ok("F2"), ok("F1")}); err != nil {
		t.Error(err)
	}
	bare, silent := ok("F1"), ok("F1")
	bare.Reason, silent.Remaining = " ", ""
	for name, cs := range map[string][]Call{"抜け": {ok("F1")}, "重なり": {ok("F1"), ok("F1"), ok("F2")}, "知らない指摘": {ok("F1"), ok("F2"), ok("F3")}, "理由なし": {bare, ok("F2")}, "残る影響なし": {silent, ok("F2")}} {
		if CheckCalls(fs, cs) == nil {
			t.Errorf("%s を受け入れた", name)
		}
	}
	if FindingKey(Finding{Title: "A  b", Where: "x.py:3"}) != FindingKey(Finding{Title: "a b", Where: "x.py:99"}) {
		t.Error("行番号や空白の違いで別の指摘になる")
	}
}
