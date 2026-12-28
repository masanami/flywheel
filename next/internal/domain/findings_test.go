package domain

import (
	"slices"
	"strings"
	"testing"
)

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
		"直ったか不明":         {Finding{State: Unknown}, Call{Action: ActLater}, ActAsk},
		"利用者の先送り":        {harm(TouchLoss), Call{Action: ActLater, By: "user"}, ActLater},
	} {
		if got, why := Settle(c.f, c.c); got != c.want || (got != c.c.Action && why == "") {
			t.Errorf("%s = %s %q", name, got, why)
		}
	}
}

// 受入条件の扱いと、過去の方針で始めた実行の互換性。
func TestSettleAcceptance(t *testing.T) {
	const acc = TouchAcceptance
	list := func(ts ...string) []string { return ts }
	probe := ProbeFinding(Evidence{About: "P", Verdict: Fail, Probes: []Probe{{ID: "V1", Touches: list(acc)}}})
	blocked := ProbeFinding(Evidence{About: "P", Verdict: Unknown, Probes: []Probe{{ID: "V1", Touches: list(acc)}}})
	for name, c := range map[string]struct {
		f              Finding
		action         string
		touches        []string
		v3, v2, strict string
	}{
		"認めて後で直す":       {Finding{Touches: list(acc)}, ActLater, list(acc), ActLater, ActLater, ActNow},
		"見解が違い後で直す":     {Finding{Touches: list(acc)}, ActLater, nil, ActLater, ActLater, ActAsk},
		"対応しない":         {Finding{Touches: list(acc)}, ActNone, nil, ActNone, ActNone, ActAsk},
		"SV だけが認めた":     {Finding{}, ActLater, list(acc), ActLater, ActLater, ActNow},
		"今回直す":          {Finding{Touches: list(acc)}, ActNow, list(acc), ActNow, ActNow, ActNow},
		"決められない":        {Finding{Touches: list(acc)}, Unknown, list(acc), ActAsk, ActAsk, ActAsk},
		"残っている前の指摘":     {Finding{Touches: list(acc), State: StateRemains}, ActLater, list(acc), ActLater, ActLater, ActNow},
		"直ったか不明":        {Finding{Touches: list(acc), State: Unknown}, ActLater, list(acc), ActAsk, ActAsk, ActNow},
		"逸脱が混ざる":        {Finding{Touches: list(acc, TouchPermission)}, ActLater, list(acc), ActLater, ActAsk, ActNow},
		"混入が混ざり対応しない":   {Finding{Touches: list(TouchSecret, acc)}, ActNone, nil, ActNone, ActAsk, ActAsk},
		"SV が消失も認めた":    {Finding{Touches: list(acc)}, ActLater, list(acc, TouchLoss), ActNow, ActNow, ActNow},
		"追加検証の不合格":      {probe, ActLater, nil, ActAsk, ActAsk, ActAsk},
		"不合格で違反を認めた":    {probe, ActLater, list(acc), ActNow, ActNow, ActNow},
		"追加検証を実施できていない": {blocked, ActLater, nil, ActAsk, ActAsk, ActAsk},
	} {
		for rule, want := range map[string]string{JudgeBySV: c.v3, JudgeAcceptance: c.v2, JudgeStrict: c.strict, "": c.strict, "sv-9": c.strict} {
			f, call := c.f, Call{Action: c.action, Reason: "提出版で確認", Touches: slices.Clone(c.touches), By: "sv", Rule: rule}
			got, why := Settle(f, call)
			if got != want || (got != c.action) != (why != "") {
				t.Errorf("%s（%q）= %s %q、期待 %s", name, rule, got, why, want)
			}
			if !slices.Equal(f.Touches, c.f.Touches) || !slices.Equal(call.Touches, c.touches) {
				t.Errorf("%s: 報告を書き換えた", name)
			}
		}
	}
}

// SV が害を認めるかどうかで扱いを変える。見解が分かれても報告と理由は残す。
func TestReviewDisagreement(t *testing.T) {
	for _, harm := range []string{TouchPermission, TouchSecret, TouchLoss} {
		for _, action := range []string{ActLater, ActNone} {
			f := Finding{ID: "F1", Touches: []string{TouchAcceptance, harm}}
			c := Call{ID: f.ID, By: "sv", Action: action, Reason: "提出版では該当の書き込み経路がない", Remaining: "表示の不備", Rule: JudgeBySV, Touches: []string{TouchAcceptance}}
			got, verdict := Judge([]Finding{f}, []Call{c})
			if verdict != Pass || got[0].Outcome != action || got[0].Why != "" || got[0].Reason != c.Reason || f.Touches[1] != harm {
				t.Errorf("見解の相違 %s: %+v %s", harm, got, verdict)
			}
			c.Reason = " "
			if out, _ := Settle(f, c); out != ActAsk {
				t.Errorf("根拠が空のまま%sを見送った", harm)
			}
			c.Reason = "提出版では該当の書き込み経路がない"
			c.Rule = JudgeAcceptance
			if out, _ := Settle(f, c); out != ActAsk {
				t.Errorf("旧版で%sの回答待ちを飛ばした", harm)
			}
			c.Rule = JudgeBySV
			c.Touches = []string{harm}
			if out, _ := Settle(f, c); out != ActNow {
				t.Errorf("SV が認めた%sを残した", harm)
			}
		}
	}
}

// 残した違反は、報告と見解の両方を記録する。残しても、受入テストの不合格や版の違いは通らず、残存リスクの受け入れも広がらない。
func TestBreaches(t *testing.T) {
	f := limited()
	f.Evidence[2].Findings = []Finding{{ID: "F1", Title: "甲", Condition: "空", Impact: "影響", Touches: []string{TouchAcceptance}}, {ID: "F2", Title: "乙"}, {ID: "F3", Title: "丙", Touches: []string{TouchAcceptance}}, {ID: "F4"}}
	sv := func(id, action string, touches ...string) Call {
		return Call{ID: id, Action: action, Reason: id, Touches: touches, By: "sv", Rule: JudgeBySV}
	}
	f.Evidence[3].Calls = []Call{sv("F1", ActLater), sv("F2", ActLater, TouchAcceptance), sv("F3", ActNone), sv("F4", ActLater)}
	if m := Missing(f); len(m) != 0 {
		t.Fatalf("不足 = %q", m)
	}
	b := Breaches(f.Evidence[2], f.Evidence[3])
	if len(b) != 2 || b[0].ID != "F1" || !b[0].Reported || b[0].Admitted || b[0].Remaining != "影響" || b[0].Revision != "r" || b[0].Judge != "V-4" || b[1].ID != "F2" || b[1].Reported || !b[1].Admitted {
		t.Errorf("残した違反 = %+v", b)
	}
	for name, edit := range map[string]func(*CompletionFacts){
		"受入の不合格": func(f *CompletionFacts) { f.Evidence[1].Verdict = Fail }, "受入の未検証": func(f *CompletionFacts) { f.Evidence[1].Verdict = Unknown },
		"別の版の判断": func(f *CompletionFacts) { f.Evidence[3].Revision = "old" }, "前の方針の判断": func(f *CompletionFacts) { f.Evidence[3].Calls[0].Rule = "" },
	} {
		g := f
		g.Evidence = slices.Clone(f.Evidence)
		g.Evidence[3].Calls = slices.Clone(f.Evidence[3].Calls)
		if edit(&g); len(Missing(g)) == 0 {
			t.Errorf("%s でも完了になる", name)
		}
	}
	f.Evidence[3].Calls[3].Action = ActNow
	if _, blocks := ResidualRisks(f); len(blocks) == 0 {
		t.Error("受入条件の違反が残る版で、残存リスクの受け入れを選べる")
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
	if len(was) != 3 || was[0].ID != "F1" {
		t.Fatalf("残り = %+v", was)
	}
	open, checks, fresh := Recheck(was, map[string]Check{"F1": {State: StateRemains, Basis: "一部は直った"}, "F2": {State: StateResolved, Basis: "直った"}, "F7": {State: StateResolved}}, []Finding{{Title: "e"}})
	if len(fresh) != 1 || len(checks) != 3 || len(open) != 2 || open[0].State != StateRemains || len(open[0].Touches) != 1 || open[1].ID != "F4" || open[1].State != Unknown {
		t.Errorf("確認 = %+v %+v", open, checks)
	}
	log = append(log, Evidence{Kind: EvidenceReview, Checks: checks, Findings: append(open, Number(log, fresh)...)})
	if got := Carried(log); len(got) != 3 || got[2].ID != "F5" {
		t.Errorf("次へ残る指摘 = %+v", got)
	}
}

// 残った問題が新しい指摘として報告されても、元の指摘のまま数える。直ったという答えと食い違えば、残っているとみなす。
func TestReportedAgain(t *testing.T) {
	was := []Finding{{ID: "F1", Title: "甲", Where: "a.py:1"}, {ID: "F2", Title: "乙", Where: "a.py:9"}}
	open, checks, fresh := Recheck(was, map[string]Check{"F1": {State: StateResolved, Basis: "直った"}, "F2": {State: StateResolved, Basis: "直った"}},
		[]Finding{{Title: "丙", Where: "a.py:1"}, {Title: "甲", Where: "a.py:4", Basis: "再現した", Touches: []string{TouchLoss}}})
	if len(open) != 1 || open[0].ID != "F1" || open[0].State != StateRemains || len(open[0].Touches) != 1 || checks[0].State != StateRemains || checks[1].State != StateResolved {
		t.Errorf("残り = %+v %+v", open, checks)
	}
	if len(fresh) != 1 || fresh[0].Title != "丙" {
		t.Errorf("新しい指摘 = %+v", fresh)
	}
}

// 再報告をまとめても、どちらかが報告した害と事実を失わない。条件が違えば、題名が同じでも別の指摘のまま判断する。
func TestMergingKeepsHarm(t *testing.T) {
	was := []Finding{{ID: "F1", Title: "甲", Where: "a.py:1", Condition: "空の 入力", Impact: "元の影響", Touches: []string{TouchLoss, TouchSecret}}}
	same := Finding{Title: "甲", Where: "a.py:4", Condition: "空の\n入力", Impact: "別の書き方の影響", Basis: "見た", Touches: []string{TouchAcceptance}}
	for name, got := range map[string]Check{
		"残る":     {State: StateRemains, Basis: "消えた"},
		"直ったと矛盾": {State: StateResolved, Basis: "直った"},
		"不明":     {State: Unknown, Basis: "動かせない"},
	} {
		open, _, fresh := Recheck(was, map[string]Check{"F1": got}, []Finding{same})
		if len(fresh) != 0 || len(open) != 1 || (open[0].State == Unknown) != (got.State == Unknown) || !slices.Equal(open[0].Touches, []string{TouchLoss, TouchSecret, TouchAcceptance}) {
			t.Fatalf("%s: %+v %+v", name, open, fresh)
		}
		if f := open[0]; f.Impact != "元の影響" || !strings.Contains(f.Now, got.Basis) || !strings.Contains(f.Now, "別の書き方の影響") {
			t.Errorf("%s: 事実を失った %+v", name, f)
		}
		if _, verdict := Judge(open, []Call{{ID: "F1", Action: ActLater}}); verdict == Pass {
			t.Errorf("%s: 害を先送りだけで残した", name)
		}
	}
	if len(was[0].Touches) != 2 {
		t.Errorf("元の記録を書き換えた: %+v", was)
	}
	other := same
	other.Condition = "同時に保存する"
	open, _, fresh := Recheck(was, map[string]Check{"F1": {State: StateRemains, Basis: "消えた"}}, []Finding{other})
	if len(fresh) != 1 || len(open) != 1 || len(open[0].Touches) != 2 {
		t.Errorf("別の問題をまとめた: %+v %+v", open, fresh)
	}
}

// 害を確かめた指摘は、説明の無い「直った」では消えない。害の無い指摘なら消え、説明が無かったことが残る。
func TestResolvedWithHarmNeedsBasis(t *testing.T) {
	for name, c := range map[string]struct {
		touches []string
		got     Check
		state   string
	}{
		"害があり説明なし": {[]string{TouchLoss}, Check{State: StateResolved, Basis: " \n"}, Unknown},
		"害があり説明あり": {[]string{TouchLoss}, Check{State: StateResolved, Basis: "起きない"}, StateResolved},
		"害が無く説明なし": {nil, Check{State: StateResolved}, StateResolved},
		"害が無く不明":   {nil, Check{State: Unknown}, Unknown},
		"害があり残る":   {[]string{TouchLoss}, Check{State: StateRemains}, StateRemains},
		"知らない答え":   {nil, Check{State: "ok", Basis: "直った"}, Unknown},
	} {
		open, checks, _ := Recheck([]Finding{{ID: "F1", Title: "甲", Touches: c.touches}}, map[string]Check{"F1": c.got}, nil)
		if checks[0].State != c.state || (len(open) == 0) != (c.state == StateResolved) || (c.state == StateResolved && checks[0].Basis == "") {
			t.Errorf("%s: %+v %+v", name, open, checks)
		} else if len(open) > 0 && len(open[0].Touches) != len(c.touches) {
			t.Errorf("%s: 害を失った %+v", name, open[0])
		}
	}
	// レビューが挙げず、SV が認めた害も同じに扱う。
	was := Carried([]Evidence{{Kind: EvidenceReview, Findings: []Finding{{ID: "F1"}}}, {Kind: EvidenceJudge, Calls: []Call{{ID: "F1", Outcome: ActNow, Touches: []string{TouchSecret}}}}})
	if open, _, _ := Recheck(was, map[string]Check{"F1": {State: StateResolved}}, nil); len(open) != 1 {
		t.Errorf("SV が認めた害を、説明なしで消した: %+v", was)
	}
}

// 確かめられないという答えは、同じ問題の再報告では解けない。害が無くても、SV の先送りや「対応しない」だけでは合格にしない。
func TestReportDoesNotSettleUnknown(t *testing.T) {
	was := []Finding{{ID: "F2", Title: "乙", Where: "a.py:1", Condition: "空の入力", Impact: "元の影響"}}
	again := Finding{Title: "乙", Where: "a.py:3", Condition: "空の入力", Impact: "いまの影響", Basis: "推測"}
	for name, got := range map[string]map[string]Check{"不明": {"F2": {State: Unknown, Basis: "動かせない"}}, "答えなし": {}} {
		open, checks, fresh := Recheck(was, got, []Finding{again})
		if len(fresh) != 0 || len(open) != 1 || open[0].State != Unknown || checks[0].State != Unknown || open[0].Impact != "元の影響" || !strings.Contains(open[0].Now, "いまの影響") {
			t.Fatalf("%s: %+v %+v %+v", name, open, checks, fresh)
		}
		for _, action := range []string{ActLater, ActNone} {
			if _, verdict := Judge(open, []Call{{ID: "F2", Action: action}}); verdict != Unknown {
				t.Errorf("%s: %s だけで %s になった", name, action, verdict)
			}
		}
	}
}

// 判断規則の版がない旧記録では、再レビューで分かった害は SV の先送りだけでは残らない。「直った」という答えと食い違っても同じ。
func TestHarmFoundOnRecheck(t *testing.T) {
	was := []Finding{{ID: "F1", Title: "甲"}}
	for _, state := range []string{StateRemains, StateResolved, Unknown} {
		open, _, _ := Recheck(was, map[string]Check{"F1": {State: state, Basis: "保存した行が消えた", Touches: []string{TouchLoss}}}, nil)
		if calls, verdict := Judge(open, []Call{{ID: "F1", Action: ActLater}}); len(open) != 1 || verdict != Unknown || calls[0].Outcome != ActAsk {
			t.Errorf("%s: %+v %+v", state, open, calls)
		}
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
	if FindingKey(Finding{Title: "a  b", Where: "x.py:3"}) != FindingKey(Finding{Title: "a b", Where: "x.py:99"}) {
		t.Error("行番号や空白の違いで別の指摘になる")
	}
	if FindingKey(Finding{Title: "a", Where: "x.py", Condition: "-R を指定"}) == FindingKey(Finding{Title: "a", Where: "x.py", Condition: "-r を指定"}) {
		t.Error("大文字と小文字の違う条件を同じ指摘とみなした")
	}
	if FindingKey(Finding{Title: "a", Where: "x.py", Condition: "空"}) == FindingKey(Finding{Title: "a", Where: "x.py", Condition: "長い"}) {
		t.Error("発生条件の違う問題を同じ指摘とみなした")
	}
}
