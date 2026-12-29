package domain

import (
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// world は、版の中身を「どの課題の、何回目の変更が入っているか」で表した模型。規則とは別の数え方で、出荷できる版を決める。
type world struct {
	facts    ReleaseFacts
	contents []map[string]*part // 版ごと。課題 → 入っている変更
	flaws    []*flaw
	log      []string
}

type part struct{ ok, revoked bool }

type flaw struct {
	grave, dismissed bool
	cured            int // この版から後では直っている。0 なら直っていない
	since            int
	part             *part // 問題を持ち込んだ変更
}

func (w *world) head() int { return len(w.facts.Versions) }

func (w *world) say(f string, a ...any) { w.log = append(w.log, fmt.Sprintf(f, a...)) }

func (w *world) add(i Issue) *Issue {
	i.ID, i.Status = fmt.Sprintf("I%d", len(w.facts.Issues)+1), Running
	w.facts.Issues = append(w.facts.Issues, i)
	return &w.facts.Issues[len(w.facts.Issues)-1]
}

func (w *world) integrate(i *Issue) {
	n := w.head() + 1
	now := map[string]*part{}
	if n > 1 {
		maps.Copy(now, w.contents[n-2])
	}
	if i.Restores != "" {
		delete(now, i.Restores)
	}
	now[i.ID] = &part{}
	w.contents = append(w.contents, now)
	w.facts.Versions = append(w.facts.Versions, Version{N: n, IssueID: i.ID, Kind: VersionIssue, Revision: fmt.Sprintf("r%d", n)})
	w.say("版 %d に %s を統合", n, i.ID)
}

func (w *world) last(id string) int {
	for _, v := range slices.Backward(w.facts.Versions) {
		if v.IssueID == id {
			return v.N
		}
	}
	return 0
}

// eligible は、模型から見て版 n を出荷してよいか。
func (w *world) eligible(n int) bool {
	for _, p := range w.contents[n-1] {
		if !p.ok || p.revoked {
			return false
		}
	}
	for _, f := range w.flaws {
		if !f.grave || f.dismissed || n < f.since || f.cured > 0 && n >= f.cured {
			continue
		}
		if !slices.ContainsFunc(slices.Collect(maps.Values(w.contents[n-1])), func(p *part) bool { return p == f.part }) && f.part != nil {
			// 持ち込んだ変更が取り除かれた版では、もう起きない
			if w.removedAccepted(f, n) {
				continue
			}
		}
		return false
	}
	return true
}

func (w *world) removedAccepted(f *flaw, n int) bool {
	id := w.facts.Flaws[slices.Index(w.flaws, f)].IssueID
	return slices.ContainsFunc(w.facts.Issues, func(i Issue) bool {
		return i.Restores == id && i.Status == Done && i.Version >= f.since && i.Version <= n
	})
}

// 統合、合格、差し戻し、取り下げ、復元、重大な問題と修正をどの順に重ねても、出荷に選ぶ版は、
// 合格した変更だけを含み重大な問題の無い、最新の版になる。
func TestPickReleaseMatchesContents(t *testing.T) {
	picked, held, restored, fixed := 0, 0, 0, 0
	for seed := range int64(3000) {
		r := rand.New(rand.NewSource(seed))
		w := &world{}
		for range 14 {
			switch r.Intn(10) {
			case 0, 1:
				w.integrate(w.add(Issue{Title: "新しい課題"}))
			case 2, 3, 4: // 統合した版そのものだけが合格になる
				if len(w.facts.Issues) == 0 {
					continue
				}
				i := &w.facts.Issues[r.Intn(len(w.facts.Issues))]
				if at := w.last(i.ID); i.Status == Running && at > 0 {
					i.Status, i.Version = Done, at
					w.contents[at-1][i.ID].ok = true
					w.say("%s が版 %d で合格", i.ID, at)
					for k, f := range w.facts.Flaws {
						if f.FixID == i.ID && w.flaws[k].cured == 0 {
							w.flaws[k].cured = at
							fixed++
						}
					}
					if i.Restores != "" {
						restored++
					}
				}
			case 5: // 不合格を、後の版で直す
				for k := range w.facts.Issues {
					if i := &w.facts.Issues[k]; i.Status == Running && w.last(i.ID) > 0 && r.Intn(2) == 0 {
						w.integrate(i)
						break
					}
				}
			case 9: // 直す必要が無いと分かり、変更を加えずに、いまの最新の版で合格した
				for k := range w.facts.Issues {
					if i := &w.facts.Issues[k]; i.Status == Running && i.Fixes == "" && i.Restores == "" && w.last(i.ID) > 0 && r.Intn(2) == 0 {
						i.Status, i.Version = Done, w.head()
						w.contents[w.head()-1][i.ID] = &part{ok: true}
						w.say("%s が変更なしで版 %d で合格", i.ID, i.Version)
						break
					}
				}
			case 6:
				for k := range w.facts.Issues {
					if i := &w.facts.Issues[k]; i.Status == Running && i.Restores == "" && r.Intn(3) == 0 {
						i.Status = Withdrawn
						w.say("%s を取り下げ", i.ID)
						break
					}
				}
			case 7: // 元の振る舞いへ戻す
				if len(w.facts.Issues) == 0 {
					continue
				}
				x := w.facts.Issues[r.Intn(len(w.facts.Issues))]
				if w.last(x.ID) == 0 || x.Restores != "" || slices.ContainsFunc(w.facts.Issues, func(i Issue) bool { return i.Restores == x.ID }) ||
					slices.ContainsFunc(w.facts.Flaws, func(f Flaw) bool { return f.FixID == x.ID }) {
					continue
				}
				for k := range w.contents {
					if p := w.contents[k][x.ID]; p != nil {
						p.revoked = true
					}
				}
				y := w.add(Issue{Title: "戻す", Restores: x.ID})
				k := slices.IndexFunc(w.facts.Issues, func(i Issue) bool { return i.ID == x.ID })
				if x.Status != Withdrawn {
					w.facts.Issues[k].Status, w.facts.Issues[k].Version = Todo, 0
				}
				w.say("%s を戻す %s", x.ID, y.ID)
				w.integrate(y)
			case 8:
				if w.head() == 0 {
					continue
				}
				v := w.facts.Versions[r.Intn(w.head())]
				f := &flaw{grave: r.Intn(4) > 0, dismissed: r.Intn(6) == 0, since: v.N, part: w.contents[v.N-1][v.IssueID]}
				x := Flaw{ID: fmt.Sprintf("F%d", len(w.flaws)), Grave: f.grave, Since: v.N, IssueID: v.IssueID, Status: FlawOpen}
				if f.dismissed {
					x.Status = FlawDismissed
				}
				if r.Intn(2) == 0 {
					fix := w.add(Issue{Title: "直す", Fixes: x.ID})
					x.FixID = fix.ID
					w.flaws, w.facts.Flaws = append(w.flaws, f), append(w.facts.Flaws, x)
					w.integrate(fix)
				} else {
					w.flaws, w.facts.Flaws = append(w.flaws, f), append(w.facts.Flaws, x)
				}
				w.say("%s の変更に問題 %s（重大 %t、不問 %t）", v.IssueID, x.ID, f.grave, f.dismissed)
			}
			want := 0
			for n := 1; n <= w.head(); n++ {
				ok := w.eligible(n)
				if got := len(w.facts.Holds(n)) == 0; got != ok {
					t.Fatalf("種 %d: 版 %d の適格 = %t、期待 %t\n%s\n%+v", seed, n, got, ok, strings.Join(w.log, "\n"), w.facts.Holds(n))
				}
				if ok {
					want = n
				}
			}
			after := r.Intn(w.head() + 1)
			n, holds := w.facts.PickRelease(after)
			if want <= after {
				want = 0
			}
			if n != want {
				t.Fatalf("種 %d: 選んだ版 = %d、期待 %d\n%s", seed, n, want, strings.Join(w.log, "\n"))
			}
			if n > 0 {
				picked++
			}
			if n < w.head() && w.head() > after {
				held++
				if len(holds) == 0 {
					t.Fatalf("種 %d: 先頭を選ばない理由がない", seed)
				}
			}
		}
	}
	if picked < 1000 || held < 1000 || restored < 100 || fixed < 100 {
		t.Errorf("確かめた場面が少ない: 選んだ %d 止めた %d 戻した %d 直した %d", picked, held, restored, fixed)
	}
}

// v4 が受入待ちなら v3 を選ぶ。後から直した版で合格しても、直す前の版は選ばない。
func TestPickReleaseWaitsForAcceptance(t *testing.T) {
	v := func(n int, id string) Version { return Version{N: n, IssueID: id} }
	f := ReleaseFacts{Versions: []Version{{N: 1}, v(2, "A"), v(3, "B"), v(4, "C"), v(5, "D")},
		Issues: []Issue{{ID: "A", Status: Done, Version: 2}, {ID: "B", Status: Done, Version: 3}, {ID: "C", Title: "C", Status: Running}, {ID: "D", Status: Done, Version: 5}}}
	if n, h := f.PickRelease(1); n != 3 || len(h) != 1 || h[0].IssueID != "C" {
		t.Errorf("選んだ版 = %d %+v", n, h)
	}
	f.Versions = append(f.Versions, v(6, "C"))
	f.Issues[2].Status, f.Issues[2].Version = Done, 6
	if len(f.Holds(4)) == 0 || len(f.Holds(5)) == 0 {
		t.Error("直す前の版をさかのぼって適格にした")
	}
	if n, _ := f.PickRelease(3); n != 6 {
		t.Errorf("直した後に選んだ版 = %d", n)
	}
	if !f.Blocks("A") || f.Blocks("C") {
		t.Error("後ろの成果を待たせているかの判定が違う")
	}
}

func landFacts() LandFacts {
	return LandFacts{Source: "/repo", Head: "h", Tip: Tip{Revision: "h", From: 1, Same: 1},
		Settings:  Settings{Integration: FlowLatest, Branch: "main", FullCheck: "make test", Reflect: &Reflect{Repo: "/repo", Branch: "main"}},
		Candidate: Candidate{Version: 2, Revision: "r2", Status: "passed", Check: CandidateCheck{Command: "make test"}},
		Release:   ReleaseFacts{Versions: []Version{{N: 1, Revision: "r1"}, {N: 2, Revision: "r2", IssueID: "A"}}, Issues: []Issue{{ID: "A", Status: Done, Version: 2}}}}
}

// 反映の直前の照合は、どの 1 つが欠けても止める。
func TestMayLand(t *testing.T) {
	if why := MayLand(landFacts()); why != "" {
		t.Fatal(why)
	}
	for name, change := range map[string]func(*LandFacts){
		"許可が無い":      func(f *LandFacts) { f.Settings.Reflect = nil },
		"前からの進め方":    func(f *LandFacts) { f.Settings.Integration = "" },
		"別のリポジトリ":    func(f *LandFacts) { f.Settings.Reflect.Repo = "/other" },
		"別の枝の許可":     func(f *LandFacts) { f.Settings.Reflect.Branch = "release" },
		"対象の枝を変えた":   func(f *LandFacts) { f.Settings.Branch = "release" },
		"停止中":        func(f *LandFacts) { f.Settings.Paused = true },
		"検証が終わっていない": func(f *LandFacts) { f.Candidate.Status = "checking" },
		"不合格":        func(f *LandFacts) { f.Candidate.Status = "failed" },
		"版の無い候補":     func(f *LandFacts) { f.Candidate.Version = 0 },
		"回帰テストが無い":   func(f *LandFacts) { f.Candidate.Check.Command = "" },
		"検査の設定が変わった": func(f *LandFacts) { f.Settings.FullCheck = "make other" },
		"参照資料が変わった":  func(f *LandFacts) { f.Refs = "rules@2;" },
		"版の中身が違う":    func(f *LandFacts) { f.Candidate.Revision = "x" },
		"受入が取り消された":  func(f *LandFacts) { f.Release.Issues[0].Status = Todo },
		"重大な問題":      func(f *LandFacts) { f.Release.Flaws = []Flaw{{Grave: true, Since: 2, Status: FlawOpen}} },
		"枝が進んだ":      func(f *LandFacts) { f.Head = "h2" },
		"より新しい内容がある": func(f *LandFacts) { f.Tip.From = 3 },
	} {
		f := landFacts()
		if change(&f); MayLand(f) == "" {
			t.Errorf("%s のに反映を許した", name)
		}
	}
	f := landFacts()
	f.Release.Flaws = []Flaw{{Grave: false, Since: 2, Status: FlawOpen}, {Grave: true, Since: 2, Status: FlawDismissed}}
	if why := MayLand(f); why != "" {
		t.Errorf("重大でない問題で止めた: %s", why)
	}
}

// 検証の始まりは、枝に届けるものが無い版と、いまの検査に合格した版の後。外の変更を取り込んだ版は、未反映の成果を含むなら対象に残る。
func TestCheckedTo(t *testing.T) {
	var f ReleaseFacts
	s := Settings{FullCheck: "new"}.Inputs("")
	cs := []Candidate{{Version: 3, Status: "passed", Check: CandidateCheck{Command: "new"}}, {Version: 5, Status: "passed", Check: CandidateCheck{Command: "old"}}, {Version: 6, Status: "failed", Check: CandidateCheck{Command: "new"}}}
	if n := f.CheckedTo(cs, Tip{From: 1, Same: 1}, s); n != 3 {
		t.Errorf("検査を変えた後 = %d", n)
	}
	if n := f.CheckedTo(cs, Tip{From: 5, Same: 2}, s); n != 4 {
		t.Errorf("外の変更を取り込んだ後 = %d", n)
	}
	if n := f.CheckedTo(cs, Tip{From: 7, Same: 7}, s); n != 7 {
		t.Errorf("枝と同じ版 = %d", n)
	}
	f.Flaws = []Flaw{{ID: "F", Grave: true, Status: FlawOpen, Since: 3}}
	if n := f.CheckedTo(cs, Tip{From: 1, Same: 1}, s); n != 1 {
		t.Errorf("合格した後に止まった版の手前 = %d", n)
	}
	f.Flaws = nil
	cs = []Candidate{{Version: 3, Status: "passed", Check: CandidateCheck{Command: "new"}, Refs: []Ref{{Name: "rules", Version: "1"}}}}
	for refs, want := range map[string]int{"rules@1;": 3, "rules@2;": 1, "": 1} { // 資料を元に戻せば、そのときの合格を使える
		if n := f.CheckedTo(cs, Tip{From: 1, Same: 1}, Settings{FullCheck: "new"}.Inputs(refs)); n != want {
			t.Errorf("参照資料が %q のとき = %d", refs, n)
		}
	}
}

// 前の資料で見つかった不合格は、いまの資料で合格した版の反映を止めない。同じ資料での不合格は止める。
func TestFailureBelongsToItsInputs(t *testing.T) {
	for refs, stops := range map[string]bool{"rules@1;": false, "": true} {
		f := landFacts()
		f.Release.Flaws = []Flaw{{Grave: true, Since: 2, Status: FlawOpen, Check: &CandidateCheck{Command: "make test", Refs: refs}}}
		if why := MayLand(f); (why != "") != stops {
			t.Errorf("%q での不合格: %q", refs, why)
		}
	}
}

// 要求が置き換わったとするには、後から入った課題を示さなければならない。
func TestCheckReplaced(t *testing.T) {
	cs := []Criterion{{ID: "A/C1", Later: []string{"B"}}, {ID: "A/C2", Later: []string{"B"}, Red: true}}
	pass := func(id, by string) []Mark { return []Mark{{ID: id, Verdict: Pass, ReplacedBy: by}} }
	if CheckReplaced(cs, pass("A/C1", "")) != nil || CheckReplaced(cs, pass("A/C2", "B")) != nil || CheckReplaced(cs, []Mark{{ID: "A/C2", Verdict: Fail}}) != nil {
		t.Error("正しい判定を断った")
	}
	if CheckReplaced(cs, pass("A/C1", "Z")) == nil || CheckReplaced(cs, pass("A/C2", "")) == nil {
		t.Error("後から入っていない課題か、落ちたテストの合格を認めた")
	}
}

func TestIntegrationQueue(t *testing.T) {
	runs := []Run{{ID: "R1", Status: Running, Queued: 30, Submitted: 1}, {ID: "R2", Status: Running, Queued: 10, Submitted: 1}, {ID: "R3", Status: Waiting, Queued: 5, Submitted: 1}, {ID: "R6", Status: Running, Queued: 1, Submitted: 1, Round: 1}, {ID: "R4", Status: Done, Queued: 1}, {ID: "R5", Status: Running}}
	held := func(r Run) bool { return r.ID == "R3" }
	if got := NextInQueue(runs, held); got != "R2" {
		t.Errorf("次 = %s", got)
	}
	if got := NextInQueue(runs, func(Run) bool { return true }); got != "" {
		t.Errorf("止めた仕事を選んだ: %s", got)
	}
}

func TestReviewSpan(t *testing.T) {
	vs := []Version{{N: 1}, {N: 2, IssueID: "A"}, {N: 3, IssueID: "B"}, {N: 4, IssueID: "A"}}
	if from, to, ok := ReviewSpan(vs, 0); !ok || from.N != 1 || to.N != 4 {
		t.Errorf("最初 = %d-%d %t", from.N, to.N, ok)
	}
	if from, to, ok := ReviewSpan(vs, 3); !ok || from.N != 3 || to.N != 4 {
		t.Errorf("続き = %d-%d %t", from.N, to.N, ok)
	}
	if _, _, ok := ReviewSpan(vs, 4); ok {
		t.Error("見るものが無いのに始める")
	}
	if a, b := SinceOf(vs, "A", 1, 4), SinceOf(vs, "", 1, 4); a != 2 || b != 2 {
		t.Errorf("影響の始まり = %d %d", a, b)
	}
	if n := SinceOf(vs, "A", 2, 4); n != 4 {
		t.Errorf("範囲の中での始まり = %d", n)
	}
}

// 起きると確かめた権限・情報・データの害は、SV が軽いとしても出荷を止める。想定だけの害と受入条件だけの害では止めない。
func TestGrave(t *testing.T) {
	for _, c := range []struct {
		f    Finding
		s    Sorting
		want bool
	}{
		{Finding{Touches: []string{TouchLoss}}, Sorting{Action: SortNone}, true},
		{Finding{Touches: []string{TouchLoss}, Supposed: []string{TouchLoss}}, Sorting{Action: SortFix}, false},
		{Finding{Touches: []string{TouchAcceptance}}, Sorting{Action: SortFix}, false},
		{Finding{}, Sorting{Action: SortFix, Grave: true}, true},
	} {
		if got := Grave(c.f, c.s); got != c.want {
			t.Errorf("%+v %+v = %t", c.f, c.s, got)
		}
	}
}

func latestFacts() CompletionFacts {
	r := Run{ID: "R", Kind: KindDevelop, Flow: FlowLatest, Status: Running, Submitted: 1, Planned: 1, Revision: "joined", Integrated: &Integrated{Version: 2, Revision: "joined", Round: 1},
		Criteria: []Criterion{{ID: "C1", Text: "必須", Must: true, How: HowRead}, {ID: "C2", Text: "任意", How: HowRead}}}
	return CompletionFacts{Run: r, Developer: Attempt{SessionID: "dev"}, Evidence: []Evidence{{RunID: "R", Kind: EvidenceEvaluate, Suite: "plan:1:", Revision: "joined", RefsKey: RefsKey(nil), Verdict: Pass, SessionID: "eval",
		Marks: []Mark{{ID: "C1", Must: true, Verdict: Pass, How: HowRead, Basis: "読んだ"}, {ID: "C2", Verdict: Unknown, Basis: "見られない"}}}}}
}

// 統合した版での評価が揃ったときだけ完了できる。独立レビューは条件に入らない。
func TestMissingLatest(t *testing.T) {
	if m := missingLatest(latestFacts()); len(m) > 0 {
		t.Fatalf("足りない = %v", m)
	}
	for name, change := range map[string]func(*CompletionFacts){
		"統合していない":        func(f *CompletionFacts) { f.Run.Integrated = nil },
		"前の提出の統合":        func(f *CompletionFacts) { f.Run.Submitted = 2 },
		"基準が無い":          func(f *CompletionFacts) { f.Run.Criteria = nil },
		"懸念への答えが無い":      func(f *CompletionFacts) { f.Run.Concerns = []Concern{{ID: "Q1"}} },
		"受入テストの結果が無い":    func(f *CompletionFacts) { f.Run.Suite = &Suite{Hash: "s"} },
		"評価が無い":          func(f *CompletionFacts) { f.Evidence = nil },
		"作り直す前の確かめ方での評価": func(f *CompletionFacts) { f.Run.Planned = 2 },
		"別の版の評価":         func(f *CompletionFacts) { f.Evidence[0].Revision = "old" },
		"必須が未確認":         func(f *CompletionFacts) { f.Evidence[0].Marks[0].Verdict = Unknown },
		"必須が不合格":         func(f *CompletionFacts) { f.Evidence[0].Marks[0].Verdict = Fail },
		"基準の評価漏れ":        func(f *CompletionFacts) { f.Evidence[0].Marks = f.Evidence[0].Marks[:1] },
		"根拠が無い":          func(f *CompletionFacts) { f.Evidence[0].Marks[0].Basis = " " },
		"開発と同じセッション":     func(f *CompletionFacts) { f.Evidence[0].SessionID = "dev" },
	} {
		f := latestFacts()
		if change(&f); len(missingLatest(f)) == 0 {
			t.Errorf("%s のに完了できる", name)
		}
	}
}

// 並行して進む独立レビューの提案は、元の課題の完了を待たせない。課題そのものへの問いは待たせる。
func TestReviewProposalDoesNotHoldCompletion(t *testing.T) {
	f := latestFacts()
	f.Issue = Issue{ID: "I", Status: Running, RunID: "R"}
	f.Request = Request{Status: Adopted, Delegation: &Delegation{Version: 0}}
	f.Run.Base = "base"
	f.Open = []Decision{{Status: Open, IssueID: "I", Kind: AskProposal, Flaw: "F-1"}}
	if m := Missing(f); len(m) > 0 {
		t.Errorf("レビューの提案で止めた: %v", m)
	}
	f.Open[0].Flaw = ""
	if len(Missing(f)) == 0 {
		t.Error("未回答の判断があるのに完了できる")
	}
}

func TestSortingsNeedReasons(t *testing.T) {
	fs := []Finding{{ID: "F1"}, {ID: "F2"}}
	good := func() []Sorting {
		return []Sorting{{ID: "F1", Action: SortNone, Reason: "違う"}, {ID: "F2", Action: SortFix, Grave: true, Title: "直す", Acceptance: "直る", Reason: "起きる", IssueID: "A"}}
	}
	known := func(id string) bool { return id == "A" }
	if err := CheckSortings(fs, good(), known); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func([]Sorting) []Sorting{
		"漏れ":      func(s []Sorting) []Sorting { return s[:1] },
		"重なり":     func(s []Sorting) []Sorting { return append(s, s[0]) },
		"理由が無い":   func(s []Sorting) []Sorting { s[0].Reason = ""; return s },
		"重大なのに改善": func(s []Sorting) []Sorting { s[1].Action = SortImprove; return s },
		"知らない課題":  func(s []Sorting) []Sorting { s[1].IssueID = "Z"; return s },
	} {
		if CheckSortings(fs, change(good()), known) == nil {
			t.Errorf("%s を受け取った", name)
		}
	}
}
