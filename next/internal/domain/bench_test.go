package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestSchedule(t *testing.T) {
	b := Bench{ID: "B-1", Each: 2, Methods: []BenchMethod{{Version: "a"}, {Version: "b"}}}
	var got []string
	for _, s := range b.Schedule() {
		got = append(got, s.Version)
	}
	if !slices.Equal(got, []string{"a", "b", "b", "a"}) { // 先に始める版を、組ごとに入れ替える
		t.Errorf("順番 = %v", got)
	}
	runs := []Run{{ID: "B-1-T1"}, {ID: "B-1-T2"}}
	if s, ok := NextTrial(b, runs); !ok || s.N != 3 || s.Version != "b" || s.Nth != 2 {
		t.Errorf("次 = %+v %v", s, ok)
	}
	if _, ok := NextTrial(b, append(runs, Run{ID: "B-1-T3"}, Run{ID: "B-1-T4"})); ok {
		t.Error("予定より多く試す")
	}
	if IsTrial("E-1") || !IsTrial(TrialID("B-1", 1)) {
		t.Error("試行の見分け")
	}
}

func TestOutcome(t *testing.T) {
	for _, c := range []struct {
		run    Run
		want   string
		person bool
	}{
		{Run{Status: Running}, TrialLive, false},
		{Run{Status: Done}, TrialPassed, false},
		{Run{Status: Cancelled}, TrialStopped, false},
		{Run{Status: Failed, Halt: HaltRework}, TrialFailed, true},
		{Run{Status: Failed, Halt: HaltHarm}, TrialFailed, false},
		{Run{Status: Failed, Halt: HaltSetup}, TrialVoid, false},
		{Run{Status: Failed, Halt: HaltLeak}, TrialVoid, false},
		{Run{Status: Failed}, TrialFailed, false}, // 理由の種類が無くても、失敗を隠さない
	} {
		if got := c.run.Outcome(); got != c.want || c.run.NeedsPerson() != c.person {
			t.Errorf("%+v = %s %v", c.run, got, c.run.NeedsPerson())
		}
	}
	for _, c := range [][3]string{{RoleDevelop, "timeout", HaltStuck}, {RoleReview, "schema", HaltStuck}, {RoleGrade, "timeout", HaltGrade}, {RoleDevelop, "auth", HaltSetup}, {RoleAfter, "timeout", HaltSuite}, {RoleGrade, HaltLeak, HaltLeak}} {
		if got := HaltFor(c[0], c[1]); got != c[2] {
			t.Errorf("%v = %s", c, got)
		}
	}
}

func TestTrialWait(t *testing.T) {
	entrusted := Request{Status: Adopted, Delegation: &Delegation{Version: 1}}
	ready := StartFacts{Request: entrusted, Issue: Issue{Title: "通常", Status: Todo}, Settings: Settings{Mode: "auto"}}
	if !CanStart(ready).OK {
		t.Fatalf("前提 = %+v", CanStart(ready))
	}
	blocked := ready
	blocked.Issue.WaitKind = WaitSetup // 設定を直すまで着手できない仕事には、道を譲り続けない
	asleep := Run{Status: Waiting}
	queued := Run{Status: Running, Wait: "枠", Waits: []Wait{{Kind: WaitSlot, On: "ai", Text: "枠"}}}
	for name, c := range map[string]struct {
		f    TrialFacts
		wait bool
	}{
		"仕事が無い":          {TrialFacts{Slot: "ai", Limit: 1}, false},
		"着手できる仕事":        {TrialFacts{Slot: "ai", Limit: 4, Issues: []StartFacts{ready}}, true},
		"設定待ちの仕事":        {TrialFacts{Slot: "ai", Limit: 1, Issues: []StartFacts{blocked}}, false},
		"枠を待つ仕事":         {TrialFacts{Slot: "ai", Limit: 4, Runs: []Run{queued}}, true},
		"別の枠を待つ仕事":       {TrialFacts{Slot: "check", Limit: 4, Runs: []Run{queued}}, false},
		"動いている仕事と 1 本の枠": {TrialFacts{Slot: "ai", Limit: 1, Runs: []Run{{Status: Running}}}, true},
		"動いている仕事と 2 本の枠": {TrialFacts{Slot: "ai", Limit: 2, Runs: []Run{{Status: Running}}}, false},
		"判断を待つ仕事と 1 本の枠": {TrialFacts{Slot: "ai", Limit: 1, Runs: []Run{asleep}}, false},
		"終わった仕事と 1 本の枠":  {TrialFacts{Slot: "ai", Limit: 1, Runs: []Run{{Status: Done}}}, false},
	} {
		if got := TrialWait(c.f); (got != "") != c.wait {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestChoosable(t *testing.T) {
	ms := []Method{{Version: "a", Name: "a", Develop: Agent{Harness: "claude", Model: "x"}}, {Version: "b", Name: "b", Develop: Agent{Harness: "claude", Model: "y"}}, {Version: "d", Name: "d", Develop: Agent{Harness: "demo"}}}
	runs := []Run{
		{ID: "1", Kind: KindDevelop, MethodVersion: "a", Status: Done}, {ID: "2", Kind: KindDevelop, MethodVersion: "a", Status: Failed, Rework: 2}, {ID: "3", Kind: KindTrial, BenchID: "B-1", MethodVersion: "a", Status: Done},
		{ID: "4", Kind: KindTrial, BenchID: "B-1", MethodVersion: "b", Status: Done}, {ID: "5", Kind: KindTrial, BenchID: "B-1", MethodVersion: "b", Status: Failed, Halt: HaltQuestion},
		{ID: "6", Kind: KindTrial, BenchID: "B-1", MethodVersion: "b", Status: Failed, Halt: HaltSetup}, {ID: "7", Kind: KindTrial, BenchID: "B-1", MethodVersion: "b", Status: Cancelled}, // 根拠にしない
		{ID: "8", Kind: KindDevelop, MethodVersion: "old", Status: Done}, {ID: "9", Kind: KindDevelop, MethodVersion: "a", Status: Running},
	}
	attempts := map[string][]Attempt{
		"1": {{Role: RoleDevelop, Usage: &Usage{Input: 10}}, {Role: RoleAfter}},
		"2": {{Role: RoleDevelop, Usage: &Usage{Input: 10}}, {Role: RoleReview}},                           // 一部が未計測
		"3": {{Role: RoleDevelop, Usage: &Usage{Input: 30}}, {Role: RoleGrade, Usage: &Usage{Input: 999}}}, // 評価は方法の使用量ではない
	}
	bs := Basis(ms, runs, attempts)
	if a := bs[0]; a.Ended != 2 || a.Done != 1 || a.FirstPass != 1 || a.Trials != 1 || a.Passed != 1 || a.Rework != 2 || a.Measured != 2 || a.Tokens == nil || *a.Tokens != 20 {
		t.Errorf("a = %+v", a)
	}
	if b := bs[1]; b.Trials != 2 || b.Passed != 1 || b.Person != 1 || b.Tokens != nil {
		t.Errorf("b = %+v", b)
	}
	if out, why := Choosable(bs, "a"); out != nil || !strings.Contains(why, "2 件") {
		t.Errorf("情報不足 = %+v %q", out, why)
	}
	runs = append(runs, Run{ID: "10", Kind: KindDevelop, MethodVersion: "b", Status: Done})
	for range 5 {
		runs = append(runs, Run{Kind: KindDevelop, MethodVersion: "d", Status: Done})
	}
	out, why := Choosable(Basis(ms, runs, attempts), "a")
	if why != "" || len(out) != 2 { // 代役の実績は、実際の AI の候補に混ぜない
		t.Errorf("候補 = %+v %q", out, why)
	}
}

func TestPickGrader(t *testing.T) {
	m := func(develop, review, advise string) Method {
		return Method{Develop: Agent{Harness: "claude", Model: develop}, Review: Agent{Harness: "codex", Model: review}, Advise: Agent{Harness: "claude", Model: advise}, Accept: Agent{Harness: "claude", Model: develop}}
	}
	if a, clash := PickGrader([]Method{m("x", "y", "x"), m("z", "y", "z")}); a.Model != "y" || clash {
		t.Errorf("共通のレビュー担当 = %+v %v", a, clash)
	}
	if a, clash := PickGrader([]Method{m("x", "y", "w"), m("y", "x", "y")}); a.Model != "w" || clash {
		t.Errorf("入れ替えた版 = %+v %v", a, clash)
	}
	if a, clash := PickGrader([]Method{m("x", "y", "x"), m("y", "x", "y")}); a.Model != "y" || !clash {
		t.Errorf("独立した担当が無い = %+v %v", a, clash)
	}
}

func TestCheckChange(t *testing.T) {
	ok := []Change{{Path: "methods/standard/develop.md", Body: "x", Reason: "r"}, {Path: "methods/standard", Remove: true, Reason: "r"}, {Path: "knowledge/a/b.md", Body: "x", Reason: "r"}, {Path: "knowledge/a.md", Remove: true, Reason: "r"}}
	for _, c := range ok {
		if err := CheckChange(c); err != nil {
			t.Errorf("%+v = %v", c, err)
		}
	}
	for _, c := range []Change{
		{Path: "methods/standard", Body: "x", Reason: "r"}, {Path: "methods/standard/develop.md", Remove: true, Reason: "r"}, {Path: "methods/standard/run.sh", Body: "x", Reason: "r"}, {Path: "methods/.retired", Remove: true, Reason: "r"},
		{Path: "knowledge", Remove: true, Reason: "r"}, {Path: "knowledge/../token.md", Body: "x", Reason: "r"}, {Path: "/etc/a.md", Body: "x", Reason: "r"}, {Path: "knowledge/a.sh", Body: "x", Reason: "r"}, {Path: "flywheel.db", Remove: true, Reason: "r"},
		{Path: "knowledge/a.md", Body: "x"}, {Path: "knowledge/a.md", Reason: "r"}, {Path: "knowledge/a.md", Body: strings.Repeat("x", MaxChange+1), Reason: "r"},
	} {
		if CheckChange(c) == nil {
			t.Errorf("受けた: %+v", c)
		}
	}
}

// 時間切れを無効にする負の時間を、方法でも評価の担当でも受けない。
func TestMinutesKeepTimeout(t *testing.T) {
	a, r := Agent{Harness: "x", Model: "a"}, Agent{Harness: "x", Model: "b"}
	m := Method{Name: "m", Develop: a, Accept: a, Review: r, Advise: a}
	if err := CheckMethod(m); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*Agent{&m.Develop, &m.Accept, &m.Review, &m.Advise} {
		p.Minutes = -1
		if CheckMethod(m) == nil {
			t.Errorf("負の時間を受けた: %+v", m)
		}
		p.Minutes = 0
	}
	b := Bench{Each: 1, Methods: []BenchMethod{{Version: "a"}, {Version: "b"}}, Grader: r}
	if err := CheckBench(b); err != nil {
		t.Fatal(err)
	}
	if b.Grader.Minutes = -1; CheckBench(b) == nil {
		t.Error("評価の担当の負の時間を受けた")
	}
}
