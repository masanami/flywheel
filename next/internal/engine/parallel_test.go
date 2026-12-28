package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// plans は、並行する要求を置いた保存先。AI は動かさず、計画の材料と取り込みだけを確かめる。
type plans struct {
	*testing.T
	*store.Store
}

func newPlans(t *testing.T) *plans {
	dir := newModelDir(t)
	check(t, os.MkdirAll(dir, 0o700))
	return &plans{t, newModelEngine(t, dir, true).Store}
}

func (b *plans) write(fn func(*store.Tx) error) { b.Helper(); check(b.T, b.Write(fn)) }

func (b *plans) request(r domain.Request, issues ...domain.Issue) (domain.Request, []domain.Issue) {
	b.Helper()
	if r.Status == "" {
		r.Status = domain.Adopted
	}
	if r.Delegation == nil {
		r.Delegation = &domain.Delegation{Version: 1, Scope: domain.ScopeRequest}
	}
	b.write(func(t *store.Tx) error {
		if err := store.Insert(t, &r); err != nil {
			return err
		}
		for n := range issues {
			issues[n].RequestID = r.ID
			if issues[n].Status == "" {
				issues[n].Status = domain.Todo
			}
			if err := store.Insert(t, &issues[n]); err != nil {
				return err
			}
		}
		return nil
	})
	return r, issues
}

func (b *plans) facts(self string) (text string, seen *domain.Parallel) {
	b.Helper()
	check(b.T, b.Read(func(t *store.Tx) (err error) { text, _, seen, err = peerFacts(t, self); return }))
	return
}

// plan は、AI の答え out を、要求 r の計画として取り込む。
func (b *plans) plan(r domain.Request, seen *domain.Parallel, out string) (why string, issues []domain.Issue) {
	b.Helper()
	check(b.T, harness.ValidateOutput(schema("plan"), json.RawMessage(out)))
	var p planOut
	check(b.T, json.Unmarshal([]byte(out), &p))
	b.write(func(t *store.Tx) error {
		now, err := store.Get[domain.Request](t, r.ID)
		if err != nil {
			return err
		}
		if why, err = addPlanned(t, domain.Run{Parallel: seen}, now, p); err != nil {
			return err
		}
		issues, err = store.Under[domain.Issue](t, r.ID)
		return err
	})
	return
}

func planJSON(deps, parallel string) string {
	return fmt.Sprintf(`{"issues":[{"key":"a","title":"甲","body":"","acceptance":"","size":"S","depends_on":[%s]},{"key":"b","title":"乙","body":"","acceptance":"","size":"S","depends_on":[]}],"conditions":[],"summary":"s","parallel":%s}`, deps, parallel)
}

func conflictJSON(request, issues, asked string) string {
	return fmt.Sprintf(`{"adjustments":[],"conflicts":[{"request":%q,"ours":"無くす","theirs":"残す","why":"同じ行","decide":"どちらか","issues":[%s],"options":[{"label":"分ける","effect":"対象を分ける"}],"recommended":0,"reason":"両立する","asked":%q}]}`, request, issues, asked)
}

// 渡すのは、任されていて終わっていない別の要求の、条件と残る課題だけ。会話、実行の結果、終わった要求は渡さない。
func TestPlanSeesOnlyWhatItNeedsAboutParallelRequests(t *testing.T) {
	b := newPlans(t)
	self, _ := b.request(domain.Request{Title: "計画する要求", Plan: true})
	live, is := b.request(domain.Request{Title: "並行", Body: "本文", Acceptance: "合意の条件", Delegation: &domain.Delegation{Version: 1, Exclusions: "課金に触れない"}},
		domain.Issue{Title: "残る課題", Acceptance: "残る条件"}, domain.Issue{Title: "終わった課題", Status: domain.Done})
	b.request(domain.Request{Title: "達成した要求", Status: domain.Achieved})
	b.request(domain.Request{Title: "見送った要求", Status: domain.Declined})
	b.request(domain.Request{Title: "記録だけの要求", Status: domain.Considering})
	b.write(func(t *store.Tx) error {
		run := domain.Run{Kind: domain.KindDevelop, RequestID: live.ID, IssueID: is[0].ID, Status: domain.Running, Summary: "実行の要約", Guidance: []string{"利用者の補足"}}
		return store.Insert(t, &run)
	})
	text, seen := b.facts(self.ID)
	if !slices.Equal(seen.Requests, []string{live.ID}) || seen.Omitted != 0 {
		t.Errorf("照合の対象 = %+v", seen)
	}
	for _, want := range []string{live.ID, "合意の条件", "残る課題", "残る条件", "課金に触れない"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q が無い:\n%s", want, text)
		}
	}
	for _, no := range []string{"計画する要求", "達成した", "見送った", "記録だけ", "終わった課題", "実行の要約", "利用者の補足"} {
		if strings.Contains(text, no) {
			t.Errorf("%q を渡した:\n%s", no, text)
		}
	}
	if _, seen := b.facts(live.ID); !slices.Equal(seen.Requests, []string{self.ID}) {
		t.Errorf("まだ分けていない要求が見えない: %+v", seen)
	}

	for n := range maxPeers + 3 { // 多すぎる分は省き、省いたことを残す
		b.request(domain.Request{Title: fmt.Sprint("並行", n), Body: strings.Repeat("長い本文。", 200)}, domain.Issue{Title: "課題"})
	}
	text, seen = b.facts(self.ID)
	if len(text) > maxPeerFacts+4000 || len(seen.Requests)+seen.Omitted != maxPeers+4 || seen.Omitted == 0 || !strings.Contains(parallelNote(seen, &parallelOut{}), "照合していません") {
		t.Errorf("長さ %d、対象 %+v", len(text), seen)
	}
}

// 計画が指せるのは、照合した要求とその課題だけ。使えない報告では、課題を 1 件も作らない。
func TestPlanMayOnlyPointAtComparedRequests(t *testing.T) {
	b := newPlans(t)
	self, _ := b.request(domain.Request{Title: "計画", Plan: true})
	live, is := b.request(domain.Request{Title: "並行"}, domain.Issue{Title: "課題"})
	past, old := b.request(domain.Request{Title: "過去", Status: domain.Achieved}, domain.Issue{Title: "過去の課題", Status: domain.Done})
	_, seen := b.facts(self.ID)
	none := `{"adjustments":[],"conflicts":[]}`
	for name, out := range map[string]string{
		"照合していない課題": planJSON(`"`+old[0].ID+`"`, none),
		"無い課題":      planJSON(`"I-99"`, none),
		"後の課題":      planJSON(`"b"`, none),
		"過去の要求":     planJSON("", conflictJSON(past.ID, `"a"`, "")),
		"自分":        planJSON("", conflictJSON(self.ID, `"a"`, "")),
		"無い識別子":     planJSON("", conflictJSON(live.ID, `"z"`, "")),
		"無い判断":      planJSON("", conflictJSON(live.ID, `"a"`, "D-9")),
		"説明が無い":     planJSON("", strings.Replace(conflictJSON(live.ID, `"a"`, ""), "どちらか", " ", 1)),
		"調整の相手が無い":  planJSON("", `{"adjustments":[{"request":"R-99","note":"x"}],"conflicts":[]}`),
	} {
		if why, made := b.plan(self, seen, out); why == "" || len(made) != 0 {
			t.Errorf("%s: 理由 %q 課題 %+v", name, why, made)
		}
	}
	if why, made := b.plan(self, seen, planJSON(`"`+is[0].ID+`"`, none)); why != "" || !slices.Equal(made[0].DependsOn, []string{is[0].ID}) {
		t.Errorf("並行する課題を待てない: %q %+v", why, made)
	}
}

// 計画を作る間に状況が変わったら、いまの記録に合わせる。
func TestPlanFitsWhatChangedWhileItRan(t *testing.T) {
	for name, c := range map[string]struct {
		issues string
		change func(*store.Tx, *domain.Request, *domain.Decision) error
		asked  bool // 相手の側から、すでに尋ねている
		held   int
	}{
		"変わらない":        {issues: `"a"`, held: 1},
		"関わる課題が分からない":  {issues: ``, held: 2},
		"尋ねている判断に合わせる": {issues: `"a"`, asked: true, held: 1},
		"相手を見送った":      {issues: `"a"`, change: func(t *store.Tx, r *domain.Request, _ *domain.Decision) error { return work.Decline(t, r) }},
		"尋ねていた判断に答えた": {issues: `"a"`, asked: true, change: func(t *store.Tx, _ *domain.Request, d *domain.Decision) error {
			d.Status, d.Answer, d.Note = domain.Answered, domain.AnswerKeep, "決めた"
			return store.Update(t, d)
		}},
		"尋ねていた判断が消えた": {issues: `"a"`, asked: true, held: 1, change: func(t *store.Tx, _ *domain.Request, d *domain.Decision) error {
			return work.Void(t, *d, "矛盾に関わる課題が無くなった")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newPlans(t)
			self, _ := b.request(domain.Request{Title: "計画", Plan: true})
			other, _ := b.request(domain.Request{Title: "相手"}, domain.Issue{Title: "課題"})
			var d *domain.Decision
			asked := ""
			if c.asked {
				b.write(func(t *store.Tx) (err error) {
					d, err = work.AskConflict(t, other, self, work.Conflict{Ours: "残す", Theirs: "無くす", Why: "同じ行", Decide: "どちらか", Recommend: -1})
					return err
				})
				asked = d.ID
			}
			text, seen := b.facts(self.ID)
			if c.asked != strings.Contains(text, "回答待ち") {
				t.Errorf("回答待ちの伝え方:\n%s", text)
			}
			if c.change != nil {
				b.write(func(t *store.Tx) error { return c.change(t, &other, d) })
			}
			why, made := b.plan(self, seen, planJSON("", conflictJSON(other.ID, c.issues, asked)))
			if why != "" || len(made) != 2 {
				t.Fatalf("計画 = %q %+v", why, made)
			}
			held := 0
			for _, i := range made {
				held += len(i.Conflicts)
				for _, id := range i.Conflicts {
					check(t, b.Read(func(t *store.Tx) error {
						q, err := store.Get[domain.Decision](t, id)
						if err == nil && (q.Status == domain.Void || !domain.Unsettled(i, []domain.Decision{*q})) {
							err = fmt.Errorf("止める判断 = %+v", q)
						}
						return err
					}))
				}
			}
			if held != c.held || made[0].Body+made[0].Acceptance != "" {
				t.Errorf("止めた課題 %d 件: %+v", held, made)
			}
			var open []domain.Decision
			check(t, b.Read(func(t *store.Tx) (err error) {
				open, err = store.List[domain.Decision](t)
				open = slices.DeleteFunc(open, func(d domain.Decision) bool { return d.Status != domain.Open })
				return err
			}))
			if want := c.held > 0; (len(open) == 1) != want || len(open) > 1 { // 同じ矛盾を二重に尋ねない
				t.Errorf("未回答 = %+v", open)
			}
		})
	}
}

// 2 つの計画が同じ判断を待つとき、どの答えでも、2 つ目の計画の取り込みの前後どちらで答えても、改まるのは尋ねた側の関わる課題だけ。
// 答える前は双方の関わる課題だけが待ち、答えた後はどちらも待たず、もう一度尋ねない。
func TestAnswerChangesOnlyTheAskingSide(t *testing.T) {
	const note = "試験環境の通知だけ残す"
	plan := func(parallel string) string {
		return strings.ReplaceAll(planJSON("", parallel), `"body":"","acceptance":""`, `"body":"元の本文","acceptance":"元の条件"`)
	}
	for _, answer := range []string{domain.AnswerAdjust + "0", domain.AnswerRevise, domain.AnswerKeep, "reject"} {
		for _, early := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/取り込みの前=%t", answer, early), func(t *testing.T) {
				b := newPlans(t)
				x, _ := b.request(domain.Request{Title: "保存", Plan: true})
				y, _ := b.request(domain.Request{Title: "削除", Plan: true, Delegation: &domain.Delegation{Version: 3, Scope: domain.ScopeRequest, Exclusions: "課金"}})
				_, seen := b.facts(x.ID)
				why, mine := b.plan(x, seen, plan(conflictJSON(y.ID, `"a"`, "")))
				if why != "" || len(mine) != 2 || len(mine[0].Conflicts) != 1 {
					t.Fatal(why, mine)
				}
				id := mine[0].Conflicts[0]
				_, seen = b.facts(y.ID)
				// can は、課題を始めてよいか。
				can := func(i domain.Issue) (ok bool) {
					check(t, b.Read(func(t *store.Tx) error {
						r, err := store.Get[domain.Request](t, i.RequestID)
						if err != nil {
							return err
						}
						f := domain.StartFacts{Settings: domain.Settings{Mode: "auto"}, Request: *r, Issue: i}
						for _, id := range i.Conflicts {
							d, err := store.Get[domain.Decision](t, id)
							if err != nil {
								return err
							}
							f.Conflicts = append(f.Conflicts, *d)
						}
						v := domain.CanStart(f)
						ok = v.OK || v.NeedsApproval
						return nil
					}))
					return ok
				}
				under := func(id string) (is []domain.Issue) {
					check(t, b.Read(func(t *store.Tx) (err error) { is, err = store.Under[domain.Issue](t, id); return }))
					return is
				}
				reply := func() {
					w := work.Service{Store: b.Store}
					_, err := w.Do(work.Action{Action: "answer", ID: id, Answer: answer, Note: note})
					check(t, err)
				}
				if early {
					reply()
				}
				why, theirs := b.plan(y, seen, plan(conflictJSON(x.ID, `"a"`, id)))
				if why != "" || len(theirs) != 2 {
					t.Fatal(why, theirs)
				}
				if !early {
					if can(under(x.ID)[0]) || can(theirs[0]) || !can(under(x.ID)[1]) || !can(theirs[1]) {
						t.Error("答える前に待つのは、双方の関わる課題だけのはず")
					}
					reply()
				}
				mine, theirs = under(x.ID), under(y.ID)
				for _, i := range append(theirs, mine[1]) {
					if i.Body != "元の本文" || i.Acceptance != "元の条件" || i.Status != domain.Todo || !can(i) {
						t.Errorf("答えの対象でない課題が変わったか、待っている: %+v", i)
					}
				}
				if answer == "reject" {
					if mine[0].Status != domain.Withdrawn {
						t.Errorf("見送っていない: %+v", mine[0])
					}
				} else if !can(mine[0]) || !strings.Contains(mine[0].Body, note) || !strings.Contains(mine[0].Acceptance, note) {
					t.Errorf("尋ねた側に伝わっていない: %+v", mine[0])
				}
				check(t, b.Read(func(t *store.Tx) error {
					r, err := store.Get[domain.Request](t, y.ID)
					if err != nil || !reflect.DeepEqual(r.Delegation, y.Delegation) {
						return fmt.Errorf("相手の委譲 = %+v %w", r.Delegation, err)
					}
					ds, err := store.List[domain.Decision](t)
					if len(ds) != 1 || ds[0].Status != domain.Answered || !early && !strings.Contains(ds[0].Impact, "「削除」の「甲」も答えを待ちます") {
						return fmt.Errorf("判断 = %+v %w", ds, err)
					}
					return err
				}))
				// 後の計画にも、どちらの側に決めたことかを区別して渡す。
				for self, want := range map[string]string{x.ID: "これから計画する要求 " + x.ID + " の側だけに", y.ID: "この抜粋の要求 " + x.ID + " の側だけに"} {
					if text, _ := b.facts(self); !strings.Contains(text, want) {
						t.Errorf("%s へ渡す記録に %q が無い:\n%s", self, want, text)
					}
				}
			})
		}
	}
}
