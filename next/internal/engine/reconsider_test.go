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

func (b *table) answer(run string, titles ...string) {
	b.Helper()
	next := []map[string]any{}
	for _, x := range titles {
		next = append(next, map[string]any{"title": x, "body": x + "の内容", "size": "S", "why": "残る", "standing": "needed"})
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

// 照合から挙がった案は、確かめ直しでも、任せた範囲の追加として扱う。照合からの新しい案は、これまでどおり加わる。
func TestAssessedProposalMayBeAdded(t *testing.T) {
	b := newTable(t, domain.ScopeIssue)
	b.pause(true)
	b.advise(domain.KindAssess, "A")
	b.write(func(t *store.Tx) error {
		r, err := store.Get[domain.Request](t, b.req)
		if err != nil {
			return err
		}
		r.Delegation.Scope = domain.ScopeRequest // 後から、追加の課題も任せた
		return store.Update(t, r)
	})
	b.pause(false)
	b.advise(domain.KindReconsider, "A")
	b.expect("A", "", "", "")

	b = newTable(t, domain.ScopeRequest)
	b.pause(true)
	b.advise(domain.KindAssess, "B", "C", "D", "E")
	b.expect("B,C,D", "", "", "")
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

// 題名を変えて答えたとき、候補が変わっていなければ尋ねる。候補が変わっていて、どれのことか分からなければ、使わずに確かめ直す。
func TestReconsiderRenamed(t *testing.T) {
	b := newTable(t, domain.ScopeIssue)
	b.pause(true)
	b.advise(domain.KindAssess, "A", "B")
	b.pause(false)
	run := b.begin(domain.KindReconsider)
	b.advise(domain.KindPropose, "A")
	b.reject("A")
	b.answer(run, "A の別名", "B")
	b.expect("", "", "B", "")
	b.advise(domain.KindReconsider, "B の別名", "頼んでいない案")
	b.expect("", "B の別名", "", "") // 新しい案は足さない
}

// AI に頼んだ後で委譲が変わったら、照合でも確かめ直しでも、その答えからは課題を始めずに尋ねる。
// 空きが無くて保留に戻しても、始めてよい案には戻らない。
func TestScopeChangedWhileAsking(t *testing.T) {
	exclude := func(b *table) {
		b.scope(`{"action":"scope","scope":"request","exclusions":"A は本人が採用するまで課題にしない"}`)
	}
	b := newTable(t, domain.ScopeRequest)
	run := b.begin(domain.KindAssess)
	exclude(b)
	b.answer(run, "A")
	b.expect("", "A", "", "")

	for _, paused := range []bool{false, true} {
		b = newTable(t, domain.ScopeIssue)
		b.pause(true)
		b.advise(domain.KindAssess, "A")
		b.scope(`{"action":"scope","scope":"request"}`)
		b.pause(false)
		run = b.begin(domain.KindReconsider)
		exclude(b)
		if paused {
			b.pause(true)
			b.answer(run, "A")
			b.expect("", "", "A", "")
			b.pause(false)
			run = b.begin(domain.KindReconsider)
		}
		b.answer(run, "A")
		b.expect("", "A", "", "")
	}
}

// 確かめ直しの答えの題名が、ほかの保留中の候補や別の答えと重なったら、その答えは使わない。
// 振り返りの案を照合の案として始めず、どちらの候補も元の内容と出どころのまま残す。
func TestReconsiderRenamedToAnother(t *testing.T) {
	mixed := func(low bool, retro ...string) *table {
		b := newTable(t, domain.ScopeIssue)
		b.pause(true)
		b.advise(domain.KindAssess, "D")
		b.advise(domain.KindRetrospect, retro...)
		b.write(func(t *store.Tx) error {
			r, err := store.Get[domain.Request](t, b.req)
			if err != nil {
				return err
			}
			if low {
				r.Held[0].Need = "low"
			}
			return store.Update(t, r)
		})
		b.scope(`{"action":"scope","scope":"request"}`)
		b.pause(false)
		return b
	}
	same := func(b *table, title, from string) {
		t.Helper()
		for _, h := range b.request().Held {
			if h.Title == title && h.Kind == from && h.Body == title+"の内容" {
				return
			}
		}
		t.Errorf("%s が元のまま残っていない: %+v", title, b.request().Held)
	}

	b := mixed(true, "A", "B", "C")
	b.answer(b.begin(domain.KindReconsider), "D", "B", "C") // A を、対象外の D の題名で答えた
	b.expect("", "B,C", "A,D", "")
	same(b, "A", domain.KindRetrospect)
	same(b, "D", domain.KindAssess)
	b.advise(domain.KindReconsider, "A", "D") // 次は両方を確かめ、出どころのとおりに扱う
	b.expect("D", "A,B,C", "", "")

	b = mixed(true, "A", "B", "C")
	b.answer(b.begin(domain.KindReconsider), "D") // 使える答えが無ければ、間を置く
	b.expect("", "", "A,B,C,D", "")
	if b.request().HeldUntil == 0 {
		t.Error("続けて確かめ直す")
	}

	b = mixed(false, "A")
	b.answer(b.begin(domain.KindReconsider), "D", "D") // 同じ回の中で題名が重なった
	b.expect("", "D", "A", "")
	same(b, "A", domain.KindRetrospect)

	b = mixed(false, "A")
	b.advise(domain.KindReconsider, "D") // A が要らないのか、D の題名で書いたのか分からない
	b.expect("", "D", "", "A")
}

// 照合から挙がった候補でも、振り返りが内容を書き直したら尋ねる。
func TestRetrospectRewritesHeld(t *testing.T) {
	b := newTable(t, domain.ScopeIssue)
	b.pause(true)
	b.advise(domain.KindAssess, "A")
	b.advise(domain.KindRetrospect, "A")
	b.scope(`{"action":"scope","scope":"request"}`)
	b.pause(false)
	b.advise(domain.KindReconsider, "A")
	b.expect("", "A", "", "")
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
