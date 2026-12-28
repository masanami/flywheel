package engine

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// table は、AI の答えを記録に反映するところだけを、実物の DB で確かめる。
type table struct {
	*testing.T
	e   *Engine
	req string
}

func newTable(t *testing.T, scope string) *table {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "flywheel.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	b := &table{T: t, e: &Engine{Store: st}}
	b.write(func(t *store.Tx) error {
		if err := t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"}); err != nil {
			return err
		}
		r := domain.Request{Title: "要求", Status: domain.Adopted, Delegation: &domain.Delegation{Version: 1, Scope: scope}}
		err := store.Insert(t, &r)
		b.req = r.ID
		return err
	})
	return b
}

func (b *table) write(fn func(*store.Tx) error) {
	b.Helper()
	if err := b.e.Store.Write(fn); err != nil {
		b.Fatal(err)
	}
}

func (b *table) request() (r domain.Request) {
	b.Helper()
	b.write(func(t *store.Tx) error {
		x, err := store.Get[domain.Request](t, b.req)
		if err == nil {
			r = *x
		}
		return err
	})
	return r
}

func (b *table) pause(on bool) {
	b.Helper()
	b.write(func(t *store.Tx) error {
		s, err := t.Settings()
		if err != nil {
			return err
		}
		s.AutoProposals = &domain.AutoProposals{Paused: on, Limit: 5}
		return t.SetSettings(s)
	})
}

// scope は、任せた範囲を利用者の操作で変える。
func (b *table) scope(action string) {
	b.Helper()
	var a work.Action
	if err := json.Unmarshal([]byte(action), &a); err != nil {
		b.Fatal(err)
	}
	a.ID = b.req
	if _, err := (&work.Service{Store: b.e.Store}).Do(a); err != nil {
		b.Fatal(err)
	}
}

// begin は SV の実行を始める。確かめ直しでは、製品と同じ手順で候補を選ぶ。
func (b *table) begin(kind string) string {
	b.Helper()
	if kind == domain.KindReconsider {
		if err := b.e.reconsider(); err != nil {
			b.Fatal(err)
		}
	} else {
		b.write(func(t *store.Tx) error {
			r, err := store.Get[domain.Request](t, b.req)
			if err != nil {
				return err
			}
			return begin(t, kind, r)
		})
	}
	id := ""
	b.write(func(t *store.Tx) error {
		runs, err := store.Under[domain.Run](t, b.req)
		for _, r := range runs {
			if r.Kind == kind && r.Active() {
				id = r.ID
			}
		}
		return err
	})
	if id == "" {
		b.Fatal(kind + " が始まらない")
	}
	return id
}

// answer は、SV の答えを記録に反映する。「2:題名」は候補の番号を、「題名/resolved」は確かめた結果を添えた答え。
func (b *table) answer(run string, titles ...string) {
	b.Helper()
	next := []map[string]any{}
	for _, x := range titles {
		n, standing := 0, "needed"
		if title, s, ok := strings.Cut(x, "/"); ok {
			x, standing = title, s
		}
		if no, title, ok := strings.Cut(x, ":"); ok {
			x, n = title, int(no[0]-'0')
		}
		next = append(next, map[string]any{"title": x, "candidate": n, "body": x + "の内容", "size": "S", "why": "残る", "standing": standing})
	}
	raw, err := json.Marshal(map[string]any{"summary": "", "conditions": []any{}, "next": next})
	if err != nil {
		b.Fatal(err)
	}
	v, err := b.e.load(run)
	if err == nil {
		err = b.e.apply(v, domain.Attempt{Output: raw})
	}
	if err != nil {
		b.Fatal(err)
	}
}

func (b *table) advise(kind string, titles ...string) {
	b.Helper()
	b.answer(b.begin(kind), titles...)
}

func (b *table) reject(title string) {
	b.Helper()
	b.write(func(t *store.Tx) error {
		ds, err := work.OpenDecisions(t, b.req)
		for _, d := range ds {
			if d.Proposal != nil && d.Proposal.Title == title {
				d.Status, d.Answer = domain.Answered, "reject"
				return store.Update(t, &d)
			}
		}
		b.Errorf("%s の提案が無い", title)
		return err
	})
}

// expect は、課題になったもの、尋ねているもの、保留しているもの、やめたと記録したものを照らす。
func (b *table) expect(added, open, held, dropped string) {
	b.Helper()
	got := map[string][]string{}
	b.write(func(t *store.Tx) error {
		is, err := store.Under[domain.Issue](t, b.req)
		if err != nil {
			return err
		}
		for _, i := range is {
			got["課題"] = append(got["課題"], i.Title)
		}
		ds, err := work.OpenDecisions(t, b.req)
		if err != nil {
			return err
		}
		for _, d := range ds {
			got["提案"] = append(got["提案"], d.Proposal.Title)
		}
		es, err := t.Events(0, 1000)
		for _, x := range es {
			if x.Kind == "proposal.dropped" {
				got["中止"] = append(got["中止"], x.Text)
			}
		}
		return err
	})
	for _, h := range b.request().Held {
		got["保留"] = append(got["保留"], h.Title)
	}
	for k, want := range map[string]string{"課題": added, "提案": open, "保留": held, "中止": dropped} {
		slices.Sort(got[k])
		if g := strings.Join(got[k], ","); g != want {
			b.Errorf("%s = %q、期待は %q", k, g, want)
		}
	}
}

// 追加の課題を任せていても、振り返りから挙がった案は尋ねる。保留・確かめ直し・もう一度の保留・照合での書き直しを経ても変わらない。
func TestRetrospectProposalIsAlwaysAsked(t *testing.T) {
	b := newTable(t, domain.ScopeRequest)
	b.pause(true)
	b.advise(domain.KindRetrospect, "A")
	b.expect("", "", "A", "")
	b.pause(false)
	run := b.begin(domain.KindReconsider)
	b.pause(true) // 確かめ直しの途中で休止し、保留に戻る
	b.answer(run, "A")
	b.expect("", "", "A", "")
	b.advise(domain.KindAssess, "A") // 照合が、記録にある保留中の案と同じ仕事を挙げる
	b.expect("", "", "A", "")
	b.pause(false)
	b.advise(domain.KindReconsider, "A")
	b.expect("", "A", "", "")
}

// 照合からの新しい案は、これまでどおり 1 回 3 件まで聞かずに加わる。
// 一度保留した案は、後から追加の課題も任せても、確かめ直しでも照合がもう一度挙げても、尋ねるまで始めない。
func TestHeldProposalIsNeverAdded(t *testing.T) {
	b := newTable(t, domain.ScopeRequest)
	b.pause(true)
	b.advise(domain.KindAssess, "B", "C", "D", "E")
	b.expect("B,C,D", "", "", "")

	for _, again := range []string{domain.KindReconsider, domain.KindAssess} {
		for _, scope := range []string{
			`{"action":"scope","scope":"request"}`,
			`{"action":"scope","scope":"request","exclusions":"A は本人の採用まで課題にしない"}`, // 確かめ直しの前に除く
		} {
			b = newTable(t, domain.ScopeIssue)
			b.pause(true)
			b.advise(domain.KindAssess, "A")
			b.scope(scope)
			b.pause(false)
			b.advise(again, "A")
			b.expect("", "A", "", "")
		}
	}
}

// 確かめ直しの間に、頼まれた提案として一部が保留から外れても、残りの候補を失わず、見送った案を始めない。
func TestReconsiderKeepsTheRestWhenOneLeaves(t *testing.T) {
	for _, scope := range []string{domain.ScopeIssue, domain.ScopeRequest} {
		for _, kind := range []string{domain.KindAssess, domain.KindRetrospect} {
			if scope == domain.ScopeRequest && kind == domain.KindAssess {
				continue // 照合からの案は保留を経ずに加わる
			}
			for _, rejected := range []bool{false, true} {
				t.Run(fmt.Sprint(scope, kind, rejected), func(t *testing.T) {
					b := newTable(t, scope)
					b.pause(true)
					b.advise(kind, "A", "B")
					b.pause(false)
					run := b.begin(domain.KindReconsider)
					b.advise(domain.KindPropose, "A")
					open := "A,B"
					if rejected {
						b.reject("A")
						open = "B"
					}
					b.answer(run, "A", "B")
					b.expect("", open, "", "")
				})
			}
		}
	}
}

// 見送った仕事は、照合がもう一度挙げても、任せた範囲の追加として始めない。
func TestRejectedProposalIsNotAdded(t *testing.T) {
	b := newTable(t, domain.ScopeRequest)
	b.advise(domain.KindPropose, "A")
	b.reject("A")
	b.advise(domain.KindAssess, "A", "B")
	b.expect("B", "", "", "")
}

// AI に頼んだ後で委譲が変わったら、照合の答えからは課題を始めずに尋ねる。
func TestScopeChangedWhileAsking(t *testing.T) {
	b := newTable(t, domain.ScopeRequest)
	run := b.begin(domain.KindAssess)
	b.scope(`{"action":"scope","exclusions":"A は本人が採用するまで課題にしない"}`)
	b.answer(run, "A")
	b.expect("", "A", "", "")
}

// 除外事項があれば、追加の課題を任せていても、最初の照合から尋ねる。関係の無い案も同じ。無くせば、これまでどおり加わる。
func TestExclusionsMakeAdditionsAsked(t *testing.T) {
	b := newTable(t, domain.ScopeRequest)
	b.scope(`{"action":"scope","exclusions":"追加調査は本人が採用するまで課題にしない"}`)
	b.advise(domain.KindAssess, "追加調査", "関係の無い案")
	b.expect("", "追加調査,関係の無い案", "", "")
	b.write(func(t *store.Tx) error {
		ds, err := work.OpenDecisions(t, b.req)
		for _, d := range ds {
			if !strings.Contains(d.Why, "除外事項があるため") {
				b.Errorf("理由 = %q", d.Why)
			}
		}
		return err
	})
	b.pause(true)
	b.advise(domain.KindAssess, "休止中の案")
	b.expect("", "追加調査,関係の無い案", "休止中の案", "")
	b.scope(`{"action":"scope","exclusions":" "}`)
	b.advise(domain.KindAssess, "B", "C", "D", "E")
	b.expect("B,C,D", "追加調査,関係の無い案", "休止中の案", "")
}

// 聞かずに加えた課題も、始める前に除外事項を書けば、着手前に尋ねる。承認はその範囲にだけ効き、除外事項を消せば尋ねない。
func TestExclusionAddedBeforeStart(t *testing.T) {
	b := newTable(t, domain.ScopeRequest)
	b.advise(domain.KindAssess, "A")
	b.expect("A", "", "", "")
	issue := func() (i domain.Issue) {
		b.write(func(t *store.Tx) error {
			is, err := store.Under[domain.Issue](t, b.req)
			i = is[0]
			return err
		})
		return i
	}
	start := func() *domain.Decision { // 着手を試し、尋ねている判断を返す。始められるなら nil
		t.Helper()
		v, _, _, _, err := b.e.judgeStart(issue().ID)
		if err != nil {
			t.Fatal(err)
		}
		if v.OK {
			return nil
		}
		if err := b.e.start(issue().ID); err != nil {
			t.Fatal(err)
		}
		var ds []domain.Decision
		b.write(func(t *store.Tx) (err error) { ds, err = work.OpenDecisions(t, b.req); return })
		if len(ds) != 1 || ds[0].Kind != domain.AskStart || !strings.Contains(ds[0].Why, "除外事項: 追加調査") || issue().Status != domain.Todo {
			t.Fatalf("判断 = %+v 課題 = %+v", ds, issue())
		}
		return &ds[0]
	}
	if start() != nil {
		t.Fatal("除外事項が無いのに尋ねた")
	}
	b.scope(`{"action":"scope","exclusions":"追加調査は本人が確認するまで着手しない"}`)
	d := start()
	if d == nil {
		t.Fatal("聞かずに始める")
	}
	if _, err := (&work.Service{Store: b.e.Store}).Do(work.Action{Action: "answer", ID: d.ID, Answer: "approve"}); err != nil {
		t.Fatal(err)
	}
	if start() != nil {
		t.Error("承認した後にまた尋ねた")
	}
	b.scope(`{"action":"scope","exclusions":"追加調査は、件数を決めるまで着手しない"}`)
	if start() == nil {
		t.Error("前の範囲での承認で始める")
	}
	b.scope(`{"action":"scope","exclusions":""}`)
	if start() != nil {
		t.Error("除外事項を消しても尋ねる")
	}
}

// 停止中に除外事項を書き、開発方法も切り替えたとき、まだ何も動かしていない課題を着手済みとみなさない。動かした後なら聞き直さない。
func TestSwitchMethodKeepsQuestion(t *testing.T) {
	for _, begun := range []bool{false, true} {
		b := newTable(t, domain.ScopeRequest)
		b.advise(domain.KindAssess, "A")
		id := ""
		b.write(func(t *store.Tx) error {
			is, err := store.Under[domain.Issue](t, b.req)
			if err != nil {
				return err
			}
			i, run := is[0], domain.Run{Kind: domain.KindDevelop, RequestID: b.req, IssueID: is[0].ID, Status: domain.Running, Delegation: 1}
			if err := store.Insert(t, &run); err != nil {
				return err
			}
			id, i.Status, i.RunID = i.ID, domain.Running, run.ID
			kind := "spawn" // 始められなかった試行だけがある
			if begun {
				kind = ""
			}
			if err := store.Insert(t, &domain.Attempt{RunID: run.ID, Role: domain.RoleDevelop, Try: 1, Status: domain.AttemptCancelled, ErrorKind: kind}); err != nil {
				return err
			}
			return store.Update(t, &i)
		})
		b.scope(`{"action":"scope","exclusions":"追加調査は本人が確認するまで着手しない"}`)
		svc := &work.Service{Store: b.e.Store, HasMethod: func(string) error { return nil }}
		if _, err := svc.Do(work.Action{Action: "switch-method", ID: id, Method: "other"}); err != nil {
			t.Fatal(err)
		}
		if v, _, _, _, err := b.e.judgeStart(id); err != nil || v.NeedsApproval == begun {
			t.Errorf("動かした後 %v = %+v %v", begun, v, err)
		}
	}
}

// 確かめ直しの答えは、番号と題名で候補に結び付ける。どの候補への答えか決められないものは使わず、候補を元の内容のまま残す。
func TestMatchHeld(t *testing.T) {
	for _, c := range []struct {
		name                string
		held                string // 確かめ直す候補。4 件目からは対象外
		leaves              string // 答えの前に、頼まれた提案として出て、見送られる候補
		answers             string
		open, keep, dropped string
		wait                bool // 1 件も進まないので、間を空ける
	}{
		{"そのまま", "A,B", "", "A,B", "A,B", "", "", false},
		{"番号つき", "A,B", "", "2:B,1:A", "A,B", "", "", false},
		{"要らないものを書かない", "A,B", "", "B", "B", "", "A", false},
		{"新しい案は足さない", "A,B", "", "A,B,新しい案", "A,B", "", "", false},
		{"言い換え", "A,B", "", "A の別名,B", "A の別名,B", "", "", false},
		{"番号つきの言い換え", "A,B", "", "2:X", "X", "", "A", false},
		{"言い換えと新しい案", "A", "", "X,Y", "", "A", "", true},
		{"言い換えが足りない", "A,B", "", "X", "", "A,B", "", true},
		{"同じ新しい題名", "A,B", "", "X,X", "", "A,B", "", true},
		{"番号つきの同じ新しい題名", "A,B", "", "1:X,2:X", "", "A,B", "", true},
		{"候補の題名が重なる", "A,B,D", "", "D,B,D", "B", "A,D", "", false},
		{"同じ番号", "A,B", "", "1:X,1:Y", "", "A,B", "", true},
		{"片方の番号の取り違え", "A,B", "", "1:A,1:B", "A", "B", "", false},
		{"番号と題名で同じ候補", "A,B", "", "1:X,A", "", "A,B", "", true},
		{"番号と題名の食い違い", "A,B", "", "1:B", "", "A,B", "", true},
		{"無い番号", "A,B", "", "3:A,2:B", "B", "A", "", false},
		{"対象外の候補の題名", "A,B,C,D", "", "D,B,C", "B,C", "A,D", "", false},
		{"対象外の候補の題名だけ", "A,B,C,D", "", "1:D", "", "A,B,C,D", "", true},
		{"空の題名", "A,B", "", "1:,B", "B", "A", "", false},
		{"外れた候補", "A,D", "A", "A,D", "D", "", "", false},
		{"外れた候補の内容が、残りの題名で重なる", "A,D", "A", "D,D", "", "D", "", false},
		{"外れた候補の題名だけ", "A,D", "A", "A", "", "D", "", false},
		{"外れた候補の番号つきの答えだけ", "A,D", "A", "1:A", "", "", "D", false},
		{"外れた候補の言い換え", "A,D", "A", "X,D", "D", "", "", false},
		{"外れた候補かもしれない言い換え", "A,D", "A", "X", "", "D", "", false},
		{"見送った題名への言い換え", "A,B,D", "A", "2:A,3:D", "D", "B", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newTable(t, domain.ScopeIssue)
			b.pause(true)
			held := strings.Split(c.held, ",")
			b.advise(domain.KindRetrospect, held[:min(len(held), 3)]...)
			if len(held) > 3 {
				b.advise(domain.KindAssess, held[3:]...)
				b.write(func(t *store.Tx) error {
					r, err := store.Get[domain.Request](t, b.req)
					if err != nil {
						return err
					}
					r.Held[3].Need = "low"
					return store.Update(t, r)
				})
			}
			b.scope(`{"action":"scope","scope":"request"}`)
			before := b.request().Held
			b.pause(false)
			run := b.begin(domain.KindReconsider)
			if c.leaves != "" {
				b.advise(domain.KindPropose, c.leaves)
				b.reject(c.leaves)
			}
			b.answer(run, strings.Split(c.answers, ",")...)
			b.expect("", c.open, c.keep, c.dropped)
			r := b.request()
			for _, h := range r.Held {
				if !slices.Contains(before, h) {
					t.Errorf("元のまま残っていない: %+v", h)
				}
			}
			if (r.HeldUntil > 0) != c.wait {
				t.Errorf("次に試す時刻 = %d", r.HeldUntil)
			}
		})
	}
}

// 言い換えた題名が、すでにある課題や尋ねている提案と重なったら、黙って捨てず、元の候補を残す。要らないという答えでも同じ。
// 使えない答えがあるので、答えの無かった候補も残す。答えのある候補は進める。
func TestRenamedToExistingWork(t *testing.T) {
	for _, standing := range []string{"needed", "unknown", "resolved", "duplicate", "observe"} {
		for _, existing := range []string{"課題", "提案", "見送り"} {
			for _, c := range []struct {
				answers, open, keep string
				wait                bool
			}{
				{"1:X/" + standing + ",2:B,3:C", "B,C", "A", false},
				{"1:X/" + standing + ",2:B", "B", "A,C", false},
				{"1:X/" + standing + ",2:B/resolved", "", "A,C", false},
				{"1:X/" + standing, "", "A,B,C", true},
				{"X/" + standing + ",C", "C", "A,B", false},
				{"X/" + standing + ",Y,C", "C", "A,B", false}, // 番号が無く、Y がどちらの言い換えか分からない
			} {
				t.Run(existing+c.answers, func(t *testing.T) {
					b := newTable(t, domain.ScopeIssue)
					added, open := "", c.open
					switch existing {
					case "課題":
						added = "X"
						b.write(func(t *store.Tx) error {
							r, err := store.Get[domain.Request](t, b.req)
							if err == nil {
								_, err = work.AddIssue(t, r, domain.Issue{Title: "X", Size: "S"})
							}
							return err
						})
					case "提案":
						open = strings.Trim(open+",X", ",")
						b.advise(domain.KindPropose, "X")
					case "見送り":
						b.advise(domain.KindPropose, "X")
						b.reject("X")
					}
					b.pause(true)
					b.advise(domain.KindRetrospect, "A", "B", "C")
					before := b.request().Held
					b.pause(false)
					b.advise(domain.KindReconsider, strings.Split(c.answers, ",")...)
					dropped := ""
					if strings.Contains(c.answers, "B/resolved") {
						dropped = "B"
					}
					b.expect(added, open, c.keep, dropped)
					r := b.request()
					for _, h := range r.Held {
						if !slices.Contains(before, h) {
							t.Errorf("元のまま残っていない: %+v", h)
						}
					}
					if (r.HeldUntil > 0) != c.wait {
						t.Errorf("次に試す時刻 = %d", r.HeldUntil)
					}
				})
			}
		}
	}
	// 重ならない題名か、元の題名のままなら、要らないという答えを使い、記録に残す。
	b := newTable(t, domain.ScopeIssue)
	b.pause(true)
	b.advise(domain.KindRetrospect, "A", "B")
	b.pause(false)
	b.advise(domain.KindReconsider, "1:Y/resolved", "2:B/duplicate")
	b.expect("", "", "", "A,B")
}

// 出荷検証は、ほかの課題の記録がどれだけ長くても、対象の版と結果が残る。課題も、どの版で終わったかは全部残る。
func TestVerifiedKeepsReleaseChecks(t *testing.T) {
	b := newTable(t, domain.ScopeIssue)
	long := strings.Repeat("長い記録", 400)
	b.write(func(t *store.Tx) error {
		other := domain.Request{Title: "ほか", Status: domain.Adopted}
		if err := store.Insert(t, &other); err != nil {
			return err
		}
		var in []domain.CandidateItem
		for n := range 20 {
			run := domain.Run{Kind: domain.KindDevelop, RequestID: other.ID, Status: domain.Done, Suite: &domain.Suite{Cases: []string{long}}, Unconfirmed: []string{long, long, long, long, long, long}}
			i := domain.Issue{RequestID: other.ID, Title: fmt.Sprintf("課題%02d", n), Status: domain.Done, Revision: fmt.Sprintf("aaaaaa%02dffff", n), EndedAt: int64(n + 1)}
			if err := store.Insert(t, &i); err != nil {
				return err
			}
			run.IssueID = i.ID
			if err := store.Insert(t, &run); err != nil {
				return err
			}
			i.RunID = run.ID
			if err := store.Update(t, &i); err != nil {
				return err
			}
			in = append(in, domain.CandidateItem{ID: i.ID, Title: long, Revision: i.Revision})
		}
		for n := range 6 {
			run := domain.Run{Kind: domain.KindRelease, Status: domain.Done, Summary: fmt.Sprint("出荷の結果 ", n, long)}
			if err := store.Insert(t, &run); err != nil {
				return err
			}
			if err := store.Insert(t, &domain.Candidate{Key: fmt.Sprint(n), RunID: run.ID, Revision: fmt.Sprintf("bbbbbb%02dffff", n), Issues: in, Status: "passed"}); err != nil {
				return err
			}
		}
		return nil
	})
	text := ""
	b.write(func(t *store.Tx) (err error) { text, err = verified(t, &view{req: domain.Request{ID: b.req}}); return })
	for n := 1; n < 6; n++ {
		if !strings.Contains(text, fmt.Sprintf("対象の版 bbbbbb%02d", n)) || !strings.Contains(text, fmt.Sprint("出荷の結果 ", n)) {
			t.Errorf("出荷検証 %d が無い", n)
		}
	}
	for n := range 20 {
		if !strings.Contains(text, fmt.Sprintf("対象の版 aaaaaa%02d", n)) {
			t.Errorf("課題 %d の版が無い", n)
		}
	}
	if len(text) > 40_000 || !strings.Contains(text, "省き") {
		t.Errorf("長さ = %d", len(text))
	}
}
