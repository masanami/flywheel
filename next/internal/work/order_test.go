package work

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

func at[T any](d *desk, id string) (out T) {
	d.Helper()
	if err := d.Read(func(t *store.Tx) error {
		v, err := store.Get[T](t, id)
		if err == nil {
			out = *v
		}
		return err
	}); err != nil {
		d.Fatal(err)
	}
	return out
}

func repoDoc(title string) *domain.Draft {
	return &domain.Draft{Kind: domain.OrderDocument, Title: title, Body: "10 件は許可する", Reason: "案内と合わせる", Place: domain.PlaceRepo}
}

// 記録しただけの仕事の文書を採用しても、始まるのはその課題だけ。元の仕事は、任せたときに始まる。
// 任せた後も、残っていた提案に答えられる。
func TestAdoptedDocumentStartsOnlyItsIssue(t *testing.T) {
	for name, plan := range map[string]bool{"課題に分ける仕事": true, "1 件の仕事": false} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			base := d.do(Action{Action: "record", Title: "大きな仕事", Body: "本文", Plan: plan}).RequestID
			var asked []Result
			for _, title := range []string{"文書 1", "文書 2", "文書 3"} {
				asked = append(asked, d.do(Action{Action: "order", Kind: "request", TargetID: base, Order: repoDoc(title)}))
			}
			if why := at[domain.Decision](d, asked[0].DecisionID).Why; !strings.Contains(why, "任せるまで始めません") {
				t.Errorf("判断の説明 = %s", why)
			}
			got := d.do(Action{Action: "answer", ID: asked[0].DecisionID, Answer: "approve"})
			r, i, q := at[domain.Request](d, base), at[domain.Issue](d, got.IssueID), at[domain.Request](d, got.RequestID)
			if r.Status != domain.Considering || r.Delegation != nil || r.Assess {
				t.Errorf("元の仕事 = %+v", r)
			}
			if q.ID == base || q.Status != domain.Adopted || q.Plan || q.Delegation.Scope != domain.ScopeIssue || i.RequestID != q.ID || i.Title != "文書 1" || domain.NeedsApproval(domain.Settings{Mode: "careful"}, q, i) {
				t.Errorf("文書の課題 = %+v %+v", q, i)
			}
			if o := at[domain.Message](d, asked[0].ID).Order; o.RequestID != q.ID || o.IssueID != i.ID {
				t.Errorf("会話の依頼 = %+v", o)
			}
			if again := d.do(Action{Action: "answer", ID: asked[0].DecisionID, Answer: "approve"}); !again.Already || again.IssueID != i.ID || again.RequestID != q.ID {
				t.Errorf("同じ回答 = %+v", again)
			}

			main := d.do(Action{Action: "delegate", ID: base})
			if r = at[domain.Request](d, base); main.Already || r.Status != domain.Adopted || r.Planned || (main.IssueID == "") != plan {
				t.Errorf("任せた後 = %+v %+v", main, r)
			}
			got = d.do(Action{Action: "answer", ID: asked[1].DecisionID, Answer: "approve"})
			if i = at[domain.Issue](d, got.IssueID); i.RequestID != base || i.Approved != r.Delegation.Version {
				t.Errorf("任せた後の採用 = %+v", i)
			}
			d.do(Action{Action: "answer", ID: asked[2].DecisionID, Answer: "reject"})
		})
	}
}

// 計画の前に終えた仕事の文書でも、計画は始めない。元の仕事で決めた制限は引き継ぐ。
func TestAdoptedDocumentKeepsTheLimits(t *testing.T) {
	d := newDesk(t)
	never, limit := "外部に書かない", int64(100)
	base := d.do(Action{Action: "delegate", Title: "大きな仕事", Plan: true, Exclusions: &never, Protected: []string{"docs/**"}, TokenLimit: &limit}).RequestID
	d.write(func(t *store.Tx) error {
		r, err := store.Get[domain.Request](t, base)
		if err != nil {
			return err
		}
		r.Status = domain.Achieved
		return store.Update(t, r)
	})
	d.do(Action{Action: "pause", ID: base})
	asked := d.do(Action{Action: "order", Kind: "request", TargetID: base, Order: repoDoc("文書")})
	q := at[domain.Request](d, d.do(Action{Action: "answer", ID: asked.DecisionID, Answer: "approve"}).RequestID)
	if x := q.Delegation; q.ID == base || !q.Paused || x.Exclusions != never || len(x.Protected) != 1 || x.TokenLimit != limit || x.Scope != domain.ScopeIssue {
		t.Errorf("引き継いだ制限 = %+v %+v", q, x)
	}
	if r := at[domain.Request](d, base); r.Status != domain.Achieved {
		t.Errorf("元の仕事 = %+v", r)
	}
}

// 委譲を決めるどの操作の後でも、残っている提案に答えられる。
func TestProposalsFollowEveryDelegation(t *testing.T) {
	d := newDesk(t)
	base := d.do(Action{Action: "record", Title: "仕事"}).RequestID
	ask := func(title string) string {
		var q *domain.Decision
		d.write(func(t *store.Tx) error {
			r, err := store.Get[domain.Request](t, base)
			if err != nil {
				return err
			}
			run := domain.Run{Kind: domain.KindPropose, RequestID: base, Status: domain.Done}
			if err = store.Insert(t, &run); err == nil {
				q, err = Propose(t, *r, run, domain.Proposal{Title: title, Size: "S"}, domain.OriginUser)
			}
			return err
		})
		return q.ID
	}
	first, second, third := ask("案 1"), ask("案 2"), ask("案 3")
	d.do(Action{Action: "answer", ID: first, Answer: "approve"}) // SV の案は、元の仕事を任せる
	d.do(Action{Action: "answer", ID: second, Answer: "approve"})
	d.do(Action{Action: "scope", ID: base, Scope: domain.ScopeRequest})
	d.do(Action{Action: "answer", ID: third, Answer: "reject"})
	d.do(Action{Action: "decline", ID: base})
	again := ask("案 4")
	d.do(Action{Action: "delegate", ID: base}) // 見送りの後に任せ直す
	d.do(Action{Action: "answer", ID: again, Answer: "approve"})
}

// 文書化で除いた文字は、発言・依頼の控え・操作の記録・出来事のどれにも残らない。確認だけで終わっても同じ。再送は同じ操作のまま。
func TestDocumentLeavesNoSecretInTheRecords(t *testing.T) {
	const token, mail = "ghp_abcdefghijklmnop0123", "tanaka@example.com"
	text := "鍵の決定\n合意: 鍵 " + token + " は使わない\n理由: " + mail + " の依頼"
	for _, place := range []string{domain.PlaceKnowledge, domain.PlaceRepo} {
		d := newDesk(t)
		clean := func(when string) {
			t.Helper()
			var all []any
			if err := d.Read(func(t *store.Tx) error {
				ms, err := store.List[domain.Message](t)
				if err != nil {
					return err
				}
				es, err := t.Events(0, 1000)
				if err != nil {
					return err
				}
				all = append(all, ms, es)
				for _, key := range []string{"k1", "k2", "k3"} {
					req, res, err := t.Command(key)
					if err != nil {
						return err
					}
					all = append(all, req, res)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(all)
			if err != nil {
				t.Fatal(err)
			}
			for _, no := range []string{token, mail} {
				if strings.Contains(string(b), no) {
					t.Errorf("%s: %s に %q が残った:\n%s", place, when, no, b)
				}
			}
			if strings.Contains(string(b), "は使わない") != (when != "確認の後") {
				t.Errorf("%s: %s の記録 = %s", place, when, b)
			}
		}
		ask := Action{Action: "order", Key: "k1", New: true, Text: text, Order: &domain.Draft{Kind: domain.OrderDocument, Place: place}}
		first := d.do(ask)
		if first.Confirm == nil || strings.Contains(first.Confirm.Order.Body, token) {
			t.Fatalf("確認 = %+v", first)
		}
		clean("確認の後")
		if again := d.do(ask); again.OK || !again.Already || again.Confirm == nil || !again.Confirm.Order.Same(first.Confirm.Order) || len(again.Confirm.Doubts) != len(first.Confirm.Doubts) {
			t.Errorf("確認の再送 = %+v", again)
		}
		sure := ask
		sure.Key, sure.Confirmed, sure.Order = "k2", true, &first.Confirm.Order
		done := d.do(sure)
		if m := at[domain.Message](d, done.ID); !done.OK || !strings.Contains(m.Text, "鍵の決定") {
			t.Errorf("登録 = %+v %+v", done, m)
		}
		clean("登録の後")
		if again := d.do(sure); !again.Already || again.ID != done.ID {
			t.Errorf("再送 = %+v", again)
		}
		sure.Text += "\n別の内容"
		if _, err := d.w.Do(sure); err == nil {
			t.Error("同じ鍵の別の依頼を受けた")
		}
		if again := d.do(ask); again.Confirm == nil || again.OK { // 登録した後に届いた、最初の送信の再送
			t.Errorf("遅れて届いた再送 = %+v", again)
		}
		// 除く前の内容を、確認を飛ばして直接送っても残らない。
		d.do(Action{Action: "order", Key: "k3", New: true, Confirmed: true, Text: text, Order: &domain.Draft{Kind: domain.OrderDocument, Title: "直接 " + token, Body: "鍵は使わない " + token, Reason: mail + " の依頼", Place: place}})
		clean("直接送った後")
	}
}

// 追加の課題まで任せて達成した仕事でも、会話から頼んだ文書の採用では再開しない。
func TestAdoptedDocumentLeavesAchievedWorkClosed(t *testing.T) {
	d := newDesk(t)
	base := d.do(Action{Action: "delegate", Title: "終えた仕事", Scope: domain.ScopeRequest})
	d.write(func(t *store.Tx) error {
		i, err := store.Get[domain.Issue](t, base.IssueID)
		if err != nil {
			return err
		}
		i.Status = domain.Done
		return store.Update(t, i)
	})
	d.do(Action{Action: "achieve", ID: base.RequestID})
	asked := d.do(Action{Action: "order", Kind: "request", TargetID: base.RequestID, Order: repoDoc("文書")})
	if why := at[domain.Decision](d, asked.DecisionID).Why; !strings.Contains(why, "再開しません") {
		t.Errorf("判断の説明 = %s", why)
	}
	got := d.do(Action{Action: "answer", ID: asked.DecisionID, Answer: "approve"})
	r, q := at[domain.Request](d, base.RequestID), at[domain.Request](d, got.RequestID)
	if r.Status != domain.Achieved || q.ID == r.ID || q.Delegation.Scope != domain.ScopeIssue || domain.MayAdd(domain.Settings{Mode: "auto"}, q) || domain.MayAdd(domain.Settings{Mode: "auto"}, r) {
		t.Errorf("元の仕事 %+v 文書の仕事 %+v", r, q)
	}
}

// 仕事を見送ると、その仕事の会話から頼んで終わっていない調査と記録も止め、会話に返す。ほかの仕事と、見送った後に頼み直した調査は続く。
func TestDeclineStopsItsInquiries(t *testing.T) {
	d := newDesk(t)
	base, other := d.do(Action{Action: "delegate", Title: "見送る仕事"}), d.do(Action{Action: "delegate", Title: "続ける仕事"})
	research := &domain.Draft{Kind: domain.OrderResearch, Title: "境界を調べる", Body: "場所"}
	note := &domain.Draft{Kind: domain.OrderDocument, Title: "決定", Body: "10 件は許可する", Reason: "案内と合わせる", Place: domain.PlaceKnowledge}
	a := d.do(Action{Action: "order", Kind: "request", TargetID: base.RequestID, Order: research})
	b := d.do(Action{Action: "order", Kind: "issue", TargetID: base.IssueID, Order: note})
	c := d.do(Action{Action: "order", Kind: "request", TargetID: other.RequestID, Confirmed: true, Order: research})
	d.do(Action{Action: "decline", ID: base.RequestID})
	after := d.do(Action{Action: "order", Kind: "request", TargetID: base.RequestID, Confirmed: true, Order: research})
	for _, x := range []struct {
		r    Result
		want string
	}{{a, domain.Cancelled}, {b, domain.Cancelled}, {c, domain.Running}, {after, domain.Running}} {
		var told []domain.Message
		d.write(func(t *store.Tx) error {
			all, err := store.List[domain.Message](t)
			for _, m := range all {
				if m.Report != nil && m.Report.Order == x.r.ID {
					told = append(told, m)
				}
			}
			return err
		})
		if run := at[domain.Run](d, x.r.RunID); run.Status != x.want {
			t.Errorf("%s = %+v", x.r.RunID, run)
		}
		if stopped := x.want == domain.Cancelled; stopped != (len(told) == 1) || stopped && (told[0].Report.Status != domain.Cancelled || !strings.Contains(told[0].Text, "見送った")) {
			t.Errorf("%s の知らせ = %+v", x.r.RunID, told)
		}
	}
}

// 除外事項のある仕事の会話から業務知識に残すときは、その内容を示して確かめる。ほかの仕事や全体の会話では尋ねない。
func TestKnowledgeAsksAboutExclusions(t *testing.T) {
	d := newDesk(t)
	never, other := "料金には触れない", "文書は変えない"
	base := d.do(Action{Action: "delegate", Title: "除外のある仕事", Exclusions: &never})
	free := d.do(Action{Action: "delegate", Title: "除外の無い仕事"})
	order := func(title, kind, target string) Action {
		return Action{Action: "order", Kind: kind, TargetID: target, Order: &domain.Draft{Kind: domain.OrderDocument, Title: title, Body: "10 件は許可する", Reason: "案内と合わせる", Place: domain.PlaceKnowledge}}
	}
	for i, a := range []Action{order("課題", "issue", base.IssueID), order("仕事", "request", base.RequestID)} {
		c := d.do(a).Confirm
		if c == nil || c.Exclusions != never || !strings.Contains(strings.Join(c.Doubts, ""), never) {
			t.Fatalf("%d: 確認 = %+v", i, c)
		}
		a.Confirmed, a.Checked = true, &c.Exclusions
		if r := d.do(a); r.RunID == "" || at[domain.Message](d, r.ID).Order.Checked != never {
			t.Errorf("%d: 確かめた後 = %+v", i, r)
		}
	}
	for _, a := range []Action{order("別の仕事", "request", free.RequestID), order("全体", "", "")} {
		if r := d.do(a); r.Confirm != nil {
			t.Errorf("関係の無い依頼 = %+v", r.Confirm)
		}
	}
	// 見た除外事項を送らなければ、ほかの点を確かめた印があっても、確かめたことにしない。
	blind := order("見ていない", "request", base.RequestID)
	blind.Confirmed = true
	empty := ""
	for _, seen := range []*string{nil, &empty} {
		blind.Checked = seen
		if c := d.do(blind).Confirm; c == nil || c.Exclusions != never {
			t.Errorf("見ていない除外事項 = %+v", c)
		}
	}
	late := order("途中で決まった", "request", free.RequestID) // 除外事項の無いうちに確認を受けた依頼
	late.Confirmed = true
	d.do(Action{Action: "scope", ID: free.RequestID, Exclusions: &other})
	if c := d.do(late).Confirm; c == nil || c.Exclusions != other {
		t.Errorf("確認の後に加わった除外事項 = %+v", c)
	}
	// 確かめている間に除外事項が変わったら、見ていない内容を確かめたことにしない。
	a := order("変わった後", "request", base.RequestID)
	seen := d.do(a).Confirm.Exclusions
	d.do(Action{Action: "scope", ID: base.RequestID, Exclusions: &other})
	a.Confirmed, a.Checked = true, &seen
	if c := d.do(a).Confirm; c == nil || c.Exclusions != other {
		t.Errorf("変わった除外事項 = %+v", c)
	}
}
