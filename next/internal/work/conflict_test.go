package work

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

func (d *desk) all() (rs []domain.Request, is []domain.Issue, ds []domain.Decision) {
	d.Helper()
	if err := d.Read(func(t *store.Tx) (err error) {
		if rs, err = store.List[domain.Request](t); err != nil {
			return err
		}
		if is, err = store.List[domain.Issue](t); err != nil {
			return err
		}
		ds, err = store.List[domain.Decision](t)
		return err
	}); err != nil {
		d.Fatal(err)
	}
	return
}

// clash は、要求 from の issues を止めて、other との矛盾を尋ねる。
func (d *desk) clash(from, other string, issues ...string) (id string) {
	d.Helper()
	d.write(func(t *store.Tx) error {
		r, err := store.Get[domain.Request](t, from)
		if err != nil {
			return err
		}
		o, err := store.Get[domain.Request](t, other)
		if err != nil {
			return err
		}
		q, err := AskConflict(t, *r, *o, Conflict{Ours: "無くす", Theirs: "残す", Why: "同じ行", Decide: "どちらにするか", Adjust: []domain.Option{{Label: "分ける", Effect: "対象を分ける"}}, Holds: issues})
		if err != nil {
			return err
		}
		id = q.ID
		return hold(t, id, issues...)
	})
	return id
}

func hold(t *store.Tx, id string, issues ...string) error {
	for _, x := range issues {
		i, err := store.Get[domain.Issue](t, x)
		if err != nil {
			return err
		}
		i.Conflicts = append(i.Conflicts, id)
		if err := store.Update(t, i); err != nil {
			return err
		}
	}
	return nil
}

// どの順番で答え、見送り、取り下げ、範囲の変更が起きても、答えの無い矛盾に関わる課題は始まらず、
// 答える先の無い矛盾で止まり続ける課題も無く、関わらない課題は止まらない。
func TestConflictsUnderAnyOrder(t *testing.T) {
	for seed := range int64(60) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewSource(seed)) //nolint:gosec // 再現できる順番が要る
			d := newDesk(t)
			var log []string
			touched := map[string]bool{} // 一度でも矛盾に関わった課題
			ruled := map[string][]string{}
			var reqs []string
			for n := range 3 {
				r := d.do(Action{Action: "delegate", Title: fmt.Sprintf("要求%d", n), Body: "元の内容"})
				reqs = append(reqs, r.RequestID)
				d.write(func(t *store.Tx) error {
					q, err := store.Get[domain.Request](t, r.RequestID)
					if err != nil {
						return err
					}
					_, err = AddIssue(t, q, domain.Issue{Title: "二つ目", Origin: "sv"})
					return err
				})
			}
			for range 25 {
				rs, is, ds := d.all()
				var todo []domain.Issue
				for _, i := range is {
					if i.Status == domain.Todo {
						todo = append(todo, i)
					}
				}
				pick := reqs[random.Intn(len(reqs))]
				a := Action{}
				switch random.Intn(8) {
				case 0, 1: // 矛盾が見つかる。同じ判断を、相手の側の課題も待つことがある
					other := reqs[random.Intn(len(reqs))]
					var mine, theirs []string
					for _, i := range todo {
						if i.RequestID == pick && random.Intn(2) == 0 {
							mine = append(mine, i.ID)
						} else if i.RequestID == other && random.Intn(3) == 0 {
							theirs = append(theirs, i.ID)
						}
					}
					if other == pick || len(mine) == 0 {
						continue
					}
					id := d.clash(pick, other, mine...)
					d.write(func(t *store.Tx) error { return hold(t, id, theirs...) })
					for _, x := range append(mine, theirs...) {
						touched[x] = true
					}
					log = append(log, fmt.Sprintf("%s が %v と %v を止める", id, mine, theirs))
				case 2, 3:
					open := slices.DeleteFunc(ds, func(x domain.Decision) bool { return x.Status != domain.Open })
					if len(open) == 0 {
						continue
					}
					x := open[random.Intn(len(open))]
					a = Action{Action: "answer", ID: x.ID, Answer: x.Options[random.Intn(len(x.Options))].ID, Note: "決めた " + x.ID}
					for _, i := range todo {
						if slices.Contains(i.Conflicts, x.ID) && i.RequestID == x.RequestID {
							ruled[i.ID] = append(ruled[i.ID], a.Note)
						}
					}
				case 4:
					if len(todo) > 0 {
						a = Action{Action: "withdraw", ID: todo[random.Intn(len(todo))].ID}
					}
				case 5:
					a = Action{Action: "decline", ID: pick}
				case 6:
					text := fmt.Sprint("除外 ", random.Int())
					a = Action{Action: "scope", ID: pick, Exclusions: &text}
				case 7: // 課題が終わる
					for _, i := range todo {
						if len(i.Conflicts) == 0 && random.Intn(2) == 0 {
							d.write(func(t *store.Tx) error {
								i.Status, i.Revision = domain.Done, "r"
								return store.Update(t, &i)
							})
							log = append(log, i.ID+" の完了")
							break
						}
					}
				}
				if a.Action != "" {
					_, err := d.w.Do(a)
					log = append(log, fmt.Sprintf("%s %s %s → %v", a.Action, a.ID, a.Answer, err))
				}

				rs, is, ds = d.all()
				for _, i := range is {
					if i.Status != domain.Todo {
						continue
					}
					at := slices.IndexFunc(rs, func(r domain.Request) bool { return r.ID == i.RequestID })
					f := domain.StartFacts{Settings: domain.Settings{Mode: "auto"}, Request: rs[at], Issue: i}
					open := false
					for _, x := range ds {
						if slices.Contains(i.Conflicts, x.ID) {
							f.Conflicts = append(f.Conflicts, x)
							open = open || x.Status == domain.Open
							if x.Status == domain.Void {
								t.Fatalf("取り消した矛盾 %s が %s を止め続けている\n%s", x.ID, i.ID, strings.Join(log, "\n"))
							}
						}
					}
					// 除外事項を書いた後は、ほかの理由で着手の承認が要ることがある。矛盾が残る間は、その承認も尋ねない。
					if v := domain.CanStart(f); (v.OK || v.NeedsApproval) == open {
						t.Fatalf("%s: 答えの無い矛盾 %t、着手の可否 %+v\n%s", i.ID, open, v, strings.Join(log, "\n"))
					}
					if !touched[i.ID] && (len(i.Conflicts) > 0 || i.Body != "元の内容" && i.Body != "") {
						t.Fatalf("関わらない課題が変わった: %+v\n%s", i, strings.Join(log, "\n"))
					}
					for _, x := range ds { // 相手の側だけに決めたことは、同じ判断を待っていた課題にも移らない
						if note := "決めた " + x.ID; x.RequestID != i.RequestID && slices.Contains(strings.Split(i.Body+"\n"+i.Acceptance, "\n"), "利用者の補足: "+note) {
							t.Fatalf("%s に、別の要求への %q が移った\n%s", i.ID, note, strings.Join(log, "\n"))
						}
					}
					for _, note := range ruled[i.ID] {
						if !strings.Contains(i.Body, note) || !strings.Contains(i.Acceptance, note) {
							t.Fatalf("%s に %q が伝わっていない\n%s", i.ID, note, strings.Join(log, "\n"))
						}
					}
				}
				for _, x := range ds { // 尋ねた側の要求が終わったのに、答えを求め続けない
					at := slices.IndexFunc(rs, func(r domain.Request) bool { return r.ID == x.RequestID })
					if x.Status == domain.Open && rs[at].Status == domain.Declined {
						t.Fatalf("見送った要求の判断 %s が残っている\n%s", x.ID, strings.Join(log, "\n"))
					}
				}
			}
		})
	}
}

// 相手の要求を見送ると、成果が無ければ矛盾は無くなり、成果が残っていれば答えを待つ。
func TestDecliningTheOtherRequest(t *testing.T) {
	for _, done := range []bool{false, true} {
		d := newDesk(t)
		x := d.do(Action{Action: "delegate", Title: "相手"})
		y := d.do(Action{Action: "delegate", Title: "こちら"})
		id := d.clash(y.RequestID, x.RequestID, y.IssueID)
		if done {
			d.write(func(t *store.Tx) error {
				i, err := store.Get[domain.Issue](t, x.IssueID)
				if err != nil {
					return err
				}
				i.Status, i.Revision = domain.Done, "r"
				return store.Update(t, i)
			})
		}
		d.do(Action{Action: "decline", ID: x.RequestID})
		_, is, ds := d.all()
		held := len(is[1].Conflicts) > 0
		if at := slices.IndexFunc(ds, func(q domain.Decision) bool { return q.ID == id }); (ds[at].Status == domain.Open) != done || held != done {
			t.Errorf("成果あり=%t: 判断 %s、課題を止めている=%t", done, ds[at].Status, held)
		}
	}
}
