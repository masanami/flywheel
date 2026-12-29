package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
)

const (
	rule    = "承認なしで始める"
	ruleAdd = "[[追記 rules/work.txt=" + rule + "]]"
	ruleDel = "[[削除 rules/work.txt=" + rule + "]]"
)

func (s state) under(request string) (out []domain.Issue) {
	for _, i := range s.Issues {
		if i.RequestID == request {
			out = append(out, i)
		}
	}
	return out
}

// planned は、要求 id の計画ができるまで待つ。
func (a *app) planned(id string) state {
	a.t.Helper()
	return a.until("計画", func(s state) bool { return s.request(id).Planned })
}

// planCalls は、要求 id の計画に使った AI への依頼の数。
func (a *app) planCalls(id string) int {
	a.t.Helper()
	n := 0
	for _, r := range a.state().Activities {
		if r.Kind == domain.KindPlan && r.RequestID == id {
			n += len(a.detail(r.ID).Attempts)
		}
	}
	return n
}

// 並行する要求と両立しない課題だけを止め、どの条件が両立しないかを示して尋ねる。ほかの課題と相手の要求は進み、答えた内容で再開する。
func TestPlanAsksAboutConflictingRequest(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.do(h{"action": "delegate", "title": "承認を省く", "body": ruleAdd, "ask": true, "exclusions": "課金には触れない"}) // 着手の承認を待つので、計画の間は終わらない
	y := a.do(h{"action": "delegate", "title": "事前承認を必須にする", "body": ruleDel + " [[追記 notes/b.txt=別の仕事]]", "plan": true})
	s := a.planned(y.RequestID)
	d := s.open(domain.AskConflict)
	is := s.under(y.RequestID)
	if d == nil || len(is) != 2 {
		t.Fatalf("矛盾を尋ねていない: %+v 課題 %+v", d, is)
	}
	stopped, free := is[0], is[1]
	if d.RequestID != y.RequestID || d.Other != x.RequestID || !slices.Equal(stopped.Conflicts, []string{d.ID}) || len(free.Conflicts) != 0 {
		t.Fatalf("判断 = %+v 課題 = %+v", d, is)
	}
	for _, want := range []string{"承認を省く", "事前承認を必須にする", "の行がない", "の行を追記する", "決める点: この行を残すか、無くすか。"} {
		if !strings.Contains(d.Question+d.Why, want) {
			t.Errorf("判断に %q が無い: %s\n%s", want, d.Question, d.Why)
		}
	}
	if q := s.request(y.RequestID); q.Delegation.Exclusions != "" || q.Delegation.Ask {
		t.Errorf("相手の委譲を引き継いだ: %+v", q.Delegation)
	}

	// 同じ計画の関わらない課題も、相手の要求も、答えを待たずに完了する。
	a.done(free.ID)
	a.do(h{"action": "answer", "id": a.state().open(domain.AskStart).ID, "answer": "approve"})
	s = a.done(x.IssueID)
	if i := s.issue(stopped.ID); i.Status != domain.Todo || len(s.runs(stopped.ID)) != 0 || !strings.Contains(i.Wait, "両立しない") {
		t.Fatalf("答える前に進んだ: %+v", i)
	}
	if s.request(x.RequestID).Status == domain.Adopted {
		s = a.until("相手の要求の達成", func(s state) bool { return s.request(x.RequestID).Status == domain.Achieved })
	}
	if s.request(y.RequestID).Status != domain.Adopted || s.open(domain.AskConflict) == nil {
		t.Fatalf("矛盾が残るのに終えた: %+v", s.request(y.RequestID))
	}

	// 範囲を変えても、矛盾の判断は残る。
	a.do(h{"action": "scope", "id": y.RequestID, "exclusions": "公開はしない"})
	if s = a.state(); s.open(domain.AskConflict) == nil || s.issue(stopped.ID).Status != domain.Todo {
		t.Fatal("範囲の変更で、答えの無いまま矛盾が消えた")
	}
	a.refused(h{"action": "answer", "id": d.ID, "answer": domain.AnswerRevise}, 400)
	a.do(h{"action": "answer", "id": d.ID, "answer": domain.AnswerAdjust + "0", "note": "対象を分けてよい"})
	s = a.done(stopped.ID)
	i := s.issue(stopped.ID)
	if !strings.Contains(i.Body, "対象を分けてよい") || !strings.Contains(i.Acceptance, "こちらを優先する") {
		t.Errorf("決めたことが課題に伝わっていない: %+v", i)
	}
	if got := a.content(s.Latest.Head.Revision, "rules/work.txt"); got != rule+"\n"+rule+"（対象を分ける）" {
		t.Errorf("Latest の内容 = %q", got)
	}
	a.until("要求の達成", func(s state) bool { return s.request(y.RequestID).Status == domain.Achieved })
	if n := a.planCalls(y.RequestID); n != 1 {
		t.Errorf("計画に %d 回依頼した", n)
	}
}

// 重なる作業は相手の課題に任せ、その成果を使う課題だけが待つ。両立する仕事には、判断も待ち合わせも加えない。
func TestPlanSharesWorkWithParallelRequests(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.do(h{"action": "delegate", "title": "承認を省く", "body": ruleAdd, "ask": true})
	part := a.do(h{"action": "delegate", "title": "一部が重なる", "body": ruleAdd + " [[追記 notes/a.txt=別の仕事]]", "plan": true})
	apart := a.do(h{"action": "delegate", "title": "対象が違う", "body": "[[削除 rules/billing.txt=" + rule + "]]", "plan": true})
	a.planned(part.RequestID)
	s := a.planned(apart.RequestID)

	is := s.under(part.RequestID)
	if q := s.request(part.RequestID); len(is) != 1 || strings.Contains(is[0].Body, rule) || len(is[0].DependsOn) != 0 || len(q.Adjusted) != 1 || q.Adjusted[0].RequestID != x.RequestID {
		t.Fatalf("重なりの扱い = %+v 課題 %+v", q.Adjusted, is)
	}
	if other := s.under(apart.RequestID); len(other) != 1 || len(other[0].DependsOn)+len(other[0].Conflicts) != 0 {
		t.Fatalf("対象の違う仕事を止めた: %+v", other)
	}
	a.done(is[0].ID)
	s = a.done(s.under(apart.RequestID)[0].ID)
	if s.open(domain.AskConflict) != nil || s.issue(x.IssueID).Status != domain.Todo {
		t.Fatalf("両立する仕事に判断を求めたか、相手を始めた: %+v", s.Decisions)
	}

	// すべてが重なる要求は、相手の成果を待ってから、自分の条件を確かめる。
	whole := a.do(h{"action": "delegate", "title": "すべて重なる", "body": ruleAdd, "plan": true})
	s = a.planned(whole.RequestID)
	check := s.under(whole.RequestID)
	if len(check) != 1 || !slices.Equal(check[0].DependsOn, []string{x.IssueID}) {
		t.Fatalf("依存 = %+v", check)
	}
	time.Sleep(time.Second)
	if s = a.state(); len(s.runs(check[0].ID)) != 0 {
		t.Fatal("相手の成果を待たずに始めた")
	}
	a.do(h{"action": "answer", "id": s.open(domain.AskStart).ID, "answer": "approve"})
	s = a.done(check[0].ID)
	if s.issue(x.IssueID).Status != domain.Done || a.content(s.Latest.Head.Revision, "rules/work.txt") != rule {
		t.Errorf("内容 = %q", a.content(s.Latest.Head.Revision, "rules/work.txt"))
	}
	for _, id := range []string{part.RequestID, apart.RequestID, whole.RequestID} {
		if n := a.planCalls(id); n != 1 {
			t.Errorf("%s の計画に %d 回依頼した", id, n)
		}
	}
}

// 続けて任せた 2 件の計画が重なっても、後から記録を読んだ側が相手を見つけ、少なくとも片方は答えるまで始めない。
func TestPlansStartedTogetherStillFindTheConflict(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.do(h{"action": "delegate", "title": "承認を省く", "body": ruleAdd, "plan": true})
	y := a.do(h{"action": "delegate", "title": "事前承認を必須にする", "body": ruleDel, "plan": true})
	a.planned(x.RequestID)
	s := a.planned(y.RequestID)
	d := s.open(domain.AskConflict)
	if d == nil {
		t.Fatalf("どちらの計画も矛盾を見つけていない: %+v", s.Requests)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	// 唯一の課題を見送った要求は終わる。成果が無いので、相手の側からも尋ねていれば、その判断も消えて進む。
	s = a.done(s.under(d.Other)[0].ID)
	if q := s.open(domain.AskConflict); q != nil || s.request(d.RequestID).Status != domain.Declined {
		t.Errorf("見送った後に残った判断 = %+v", q)
	}
}

// 2 つの計画が同じ判断を待っても、答えで改まるのは尋ねた側だけ。相手は元の条件のまま、もう一度尋ねずに終わる。
func TestSharedDecisionLeavesTheOtherSideAlone(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	a.do(h{"action": "pause"})
	x := a.do(h{"action": "delegate", "title": "事前承認を必須にする", "body": ruleDel + " [[追記 notes/x.txt=関わらない]]", "plan": true})
	a.do(h{"action": "pause", "id": x.RequestID})
	y := a.do(h{"action": "delegate", "title": "承認を省く", "body": ruleAdd, "plan": true})
	a.do(h{"action": "resume"})
	s := a.planned(y.RequestID)
	d := s.open(domain.AskConflict)
	if d == nil || d.RequestID != y.RequestID || s.request(x.RequestID).Planned {
		t.Fatalf("先の計画だけが尋ねるはず: %+v", d)
	}
	a.do(h{"action": "resume", "id": x.RequestID})
	s = a.planned(x.RequestID)
	theirs := s.under(x.RequestID)
	if len(theirs) != 2 || !slices.Equal(theirs[0].Conflicts, []string{d.ID}) || len(theirs[1].Conflicts) != 0 {
		t.Fatalf("同じ判断を待っていない: %+v", theirs)
	}
	s = a.done(theirs[1].ID)
	if len(s.runs(theirs[0].ID)) != 0 {
		t.Fatal("答える前に始めた")
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": domain.AnswerAdjust + "0", "note": "対象を分けてよい"})
	a.done(theirs[0].ID)
	s = a.done(s.under(y.RequestID)[0].ID)
	if i := s.issue(theirs[0].ID); i.Body != theirs[0].Body || i.Acceptance != theirs[0].Acceptance {
		t.Errorf("相手の課題が変わった: %+v", i)
	}
	if i := s.under(y.RequestID)[0]; !strings.Contains(i.Acceptance, "対象を分けてよい") {
		t.Errorf("尋ねた側に伝わっていない: %+v", i)
	}
	if got := a.content(s.Latest.Head.Revision, "rules/work.txt"); got != rule+"（対象を分ける）" {
		t.Errorf("Latest の内容 = %q", got)
	}
	n := 0
	for _, q := range s.Decisions {
		if q.Kind == domain.AskConflict {
			n++
		}
	}
	if n != 1 || a.planCalls(x.RequestID) != 1 {
		t.Errorf("矛盾を %d 回尋ね、計画に %d 回依頼した", n, a.planCalls(x.RequestID))
	}
}
