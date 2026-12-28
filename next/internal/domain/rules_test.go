package domain

import (
	"slices"
	"strings"
	"testing"
)

func complete() CompletionFacts {
	run := Run{ID: "E", Status: Running, Base: "b", Revision: "r", Delegation: 2, Suite: &Suite{Hash: "s", Expect: "change"}, Refs: []Ref{{Name: "a", Version: "1"}}}
	ev := func(kind, rev, verdict string) Evidence {
		return Evidence{RunID: "E", Kind: kind, Revision: rev, Suite: "s", RefsKey: "a@1;", Delegation: 2, Verdict: verdict, Model: "gpt-5.6", SessionID: "rev"}
	}
	return CompletionFacts{
		Request: Request{Status: Adopted, Delegation: &Delegation{Version: 2}}, Issue: Issue{ID: "I", Status: Running, RunID: "E"}, Run: run,
		Developer: Attempt{ModelActual: "claude-opus-5-6", SessionID: "dev"},
		Evidence:  []Evidence{ev(EvidenceBefore, "b", Fail), ev(EvidenceAfter, "r", Pass), ev(EvidenceReview, "r", Pass)},
	}
}

// 証拠が 1 つでも欠けるか、対象が違えば完了にしない。
func TestMissing(t *testing.T) {
	if m := Missing(complete()); len(m) != 0 {
		t.Fatalf("揃っているのに不足 = %q", m)
	}
	for name, breakIt := range map[string]func(*CompletionFacts){
		"変更前の結果なし":    func(f *CompletionFacts) { f.Evidence = f.Evidence[1:] },
		"変更前から合格":     func(f *CompletionFacts) { f.Evidence[0].Verdict = Pass },
		"受入テストの不合格":   func(f *CompletionFacts) { f.Evidence[1].Verdict = Fail },
		"受入テストの判定不能":  func(f *CompletionFacts) { f.Evidence[1].Verdict = Unknown },
		"別の版の合格":      func(f *CompletionFacts) { f.Evidence[1].Revision = "old" },
		"別のテストの合格":    func(f *CompletionFacts) { f.Evidence[1].Suite = "old" },
		"別の参照での合格":    func(f *CompletionFacts) { f.Evidence[1].RefsKey = "a@0;" },
		"前の委譲での合格":    func(f *CompletionFacts) { f.Evidence[2].Delegation = 1 },
		"レビューなし":      func(f *CompletionFacts) { f.Evidence = f.Evidence[:2] },
		"同じモデルのレビュー":  func(f *CompletionFacts) { f.Evidence[2].Model = "opus" },
		"同じ会話のレビュー":   func(f *CompletionFacts) { f.Evidence[2].SessionID = "dev" },
		"重大な指摘":       func(f *CompletionFacts) { f.Evidence[2].Findings = []Finding{{Severity: "critical"}} },
		"停止中":         func(f *CompletionFacts) { f.Request.Paused = true },
		"見送り済み":       func(f *CompletionFacts) { f.Request.Status = Declined },
		"委譲の変更":       func(f *CompletionFacts) { f.Request.Delegation.Version = 3 },
		"未回答の判断":      func(f *CompletionFacts) { f.Open = []Decision{{Status: Open, IssueID: "I"}} },
		"別の実行に切り替え済み": func(f *CompletionFacts) { f.Issue.RunID = "E-2" },
	} {
		f := complete()
		breakIt(&f)
		if len(Missing(f)) == 0 {
			t.Errorf("%s でも完了になる", name)
		}
	}
	// 変更が要らなかったときは、変更前の合格を認める。
	f := complete()
	f.Run.Revision = "b"
	for i := range f.Evidence {
		f.Evidence[i].Revision, f.Evidence[i].Verdict = "b", Pass
	}
	if m := Missing(f); len(m) != 0 {
		t.Errorf("引き継ぎ = %q", m)
	}
}

func TestCanStart(t *testing.T) {
	base := func() StartFacts {
		return StartFacts{Settings: Settings{Mode: "auto"}, Request: Request{Status: Adopted, Delegation: &Delegation{Version: 1}}, Issue: Issue{Status: Todo, DependsOn: []string{"I-1"}},
			Deps: []Issue{{ID: "I-1", Status: Done, Revision: "r"}}}
	}
	if !CanStart(base()).OK {
		t.Fatal("始められるはず")
	}
	for name, c := range map[string]struct {
		edit func(*StartFacts)
		ask  bool
	}{
		"委譲なし":    {func(f *StartFacts) { f.Request.Delegation = nil }, false},
		"先行の未完了":  {func(f *StartFacts) { f.Deps[0].Status = Running }, false},
		"先行の取り下げ": {func(f *StartFacts) { f.Deps[0].Status = Withdrawn }, false},
		"先行の成果なし": {func(f *StartFacts) { f.Deps[0].Revision = "" }, false},
		"先行の不明":   {func(f *StartFacts) { f.Deps = nil }, false},
		"全体の停止":   {func(f *StartFacts) { f.Settings.Paused = true }, false},
		"控えめ":     {func(f *StartFacts) { f.Settings.Mode = "careful" }, true},
		"古い承認": {func(f *StartFacts) {
			f.Request.Delegation.Ask, f.Request.Delegation.Version, f.Issue.Approved = true, 2, 1
		}, true},
		"聞かずに加えた後の除外": {func(f *StartFacts) {
			f.Request.Delegation.Exclusions, f.Request.Plan, f.Issue.Origin, f.Issue.Auto = "x", true, "sv", true
		}, true},
		"承認の後の新しい除外": {func(f *StartFacts) {
			f.Request.Delegation.Exclusions, f.Request.Delegation.Version, f.Issue.Auto, f.Issue.Approved = "x", 3, true, 2
		}, true},
		"印の無い頃に加えた課題": {func(f *StartFacts) { f.Request.Delegation.Exclusions, f.Issue.Origin = "x", "sv" }, true},
	} {
		f := base()
		c.edit(&f)
		if v := CanStart(f); v.OK || v.NeedsApproval != c.ask || v.Wait == "" {
			t.Errorf("%s = %+v", name, v)
		}
	}
}

// 除外事項があっても、頼まれた課題、計画で分けた課題、採用された提案、いまの範囲で承認した課題は、そのまま始める。除外事項が無ければ、聞かずに加えた課題も始める。
func TestExclusionsAskOnlyAdded(t *testing.T) {
	for name, c := range map[string]struct {
		words string
		plan  bool
		issue Issue
	}{
		"頼まれた課題":     {"x", false, Issue{Origin: "user"}},
		"計画で分けた課題":   {"x", true, Issue{Origin: "sv"}},
		"採用された提案":    {"x", false, Issue{Origin: "sv", Approved: 1}},
		"承認した追加の課題":  {"x", true, Issue{Origin: "sv", Auto: true, Approved: 2}},
		"除外事項の無い追加":  {"", true, Issue{Origin: "sv", Auto: true}},
		"空白だけの除外事項":  {" \n", true, Issue{Origin: "sv", Auto: true}},
		"印の無い頃の除外なし": {"", false, Issue{Origin: "sv"}},
	} {
		c.issue.Status = Todo
		f := StartFacts{Settings: Settings{Mode: "auto"}, Request: Request{Status: Adopted, Plan: c.plan, Delegation: &Delegation{Version: 2, Scope: ScopeRequest, Exclusions: c.words}}, Issue: c.issue}
		if v := CanStart(f); !v.OK {
			t.Errorf("%s = %+v", name, v)
		}
	}
}

func TestProtectedPaths(t *testing.T) {
	files := []string{"db/schema.sql", "DB/x", "src/a.go", "docs/deep/b.md", "database/y"}
	for _, c := range []struct {
		pattern string
		want    []string
	}{{"db/**", []string{"db/schema.sql", "DB/x"}}, {"db", []string{"db/schema.sql", "DB/x"}}, {"*.md", []string{"docs/deep/b.md"}}, {"src/*.go", []string{"src/a.go"}}, {"none", nil}} {
		if got := ProtectedHits(files, []string{c.pattern}, nil); !slices.Equal(got, c.want) {
			t.Errorf("%s = %q", c.pattern, got)
		}
	}
	if got := ProtectedHits(files, []string{"db"}, []string{"DB/x"}); !slices.Equal(got, []string{"db/schema.sql"}) {
		t.Errorf("認めた分を除く = %q", got)
	}
}

func TestLimitDoesNotAssumeZero(t *testing.T) {
	r := Request{Status: Adopted, Delegation: &Delegation{TokenLimit: 100}}
	ask := func(as ...Attempt) string { s, _ := MayAdvise(Settings{}, r, as); return s }
	used := func(n int64) Attempt { return Attempt{Role: RoleDevelop, Status: AttemptOK, Usage: &Usage{Input: n}} }
	if ask(used(99)) != "" || !strings.Contains(ask(used(60), used(40)), "達しました") {
		t.Error("上限の計算")
	}
	if !strings.Contains(ask(Attempt{Role: RoleReview, Status: AttemptOK}), "計測できない") {
		t.Error("未計測をゼロとみなした")
	}
	if ask(Attempt{Role: RoleReview, Status: AttemptCancelled, ErrorKind: "interrupted"}) != "" {
		t.Error("始まらなかった処理を未計測に数えた")
	}
}

func TestSameModel(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"opus", "claude-opus-5-6", true}, {"claude-opus-5-6[1m]", "claude-opus-5-6-20261101", true}, {"claude-opus-5-6", "claude-sonnet-5-6", false}, {"gpt-5.6", "claude-opus-5-6", false}} {
		if SameModel(c.a, c.b) != c.want {
			t.Errorf("%s / %s", c.a, c.b)
		}
	}
}

// 照合の途中で加わった課題があれば、それが終わっていても、その照合の結果は使わない。
func TestAssessStale(t *testing.T) {
	r := Run{StartedAt: 100}
	seen := []Issue{{Status: Done, EndedAt: 100}, {Status: Withdrawn, EndedAt: 90}}
	if AssessStale(r, seen) {
		t.Error("照合に入っている課題だけなのに使わない")
	}
	for _, i := range []Issue{{Status: Todo}, {Status: Running}, {Status: Done, EndedAt: 101}, {Status: Withdrawn, EndedAt: 101}} {
		if !AssessStale(r, append([]Issue{i}, seen...)) {
			t.Errorf("加わった課題を見落とした: %+v", i)
		}
	}
}

func TestAssess(t *testing.T) {
	one := []Issue{{Status: Done}}
	for name, c := range map[string]struct {
		f    AssessFacts
		want string
	}{
		"1 件の完了":  {AssessFacts{Issues: one}, AssessReuse},
		"未確認が残る":  {AssessFacts{Issues: one, Unconfirmed: []string{"x"}}, AssessReview},
		"大きな要求":   {AssessFacts{Request: Request{Plan: true}, Issues: one}, AssessReview},
		"残りの課題":   {AssessFacts{Issues: []Issue{{Status: Done}, {Status: Todo}}}, AssessWait},
		"取り下げだけ":  {AssessFacts{Issues: []Issue{{Status: Withdrawn}}}, AssessNone},
		"答え待ちの提案": {AssessFacts{Issues: one, Open: []Decision{{Status: Open}}}, AssessWait},
	} {
		if got := Assess(c.f); got != c.want {
			t.Errorf("%s = %s", name, got)
		}
	}
	if AllMet(nil) || AllMet([]Condition{{Status: "met"}, {Status: Unknown}}) {
		t.Error("未確認を達成にした")
	}
}

// 保護対象の許可は、認めたときの委譲でだけ効く。
func TestAllowedOnlyInItsDelegation(t *testing.T) {
	r := Run{Delegation: 1}
	r.Allow([]string{"LOCKED.md"}, 1)
	r.Allow([]string{"db/a.sql"}, 1)
	if got := r.AllowedNow(); !slices.Equal(got, []string{"LOCKED.md", "db/a.sql"}) {
		t.Errorf("同じ委譲での許可 = %q", got)
	}
	r.Delegation = 2
	if got := r.AllowedNow(); len(got) != 0 {
		t.Errorf("前の委譲の許可が残った: %q", got)
	}
	r.Allow([]string{"db/b.sql"}, 2)
	if got := r.AllowedNow(); !slices.Equal(got, []string{"db/b.sql"}) {
		t.Errorf("新しい委譲での許可 = %q", got)
	}
	if got := (Run{Delegation: 2, Allowed: []string{"LOCKED.md"}}).AllowedNow(); len(got) != 0 {
		t.Errorf("委譲の分からない古い許可を使った: %q", got)
	}
}
