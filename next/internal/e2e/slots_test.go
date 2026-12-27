package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
)

type slotUse struct {
	By, RunID, Role string
}

type board struct {
	Slots []struct {
		Name    string
		Limit   int
		Holders []slotUse
	}
	Unknown []string
	raw     string
	state
}

func (a *app) board() board {
	a.t.Helper()
	code, b := a.call("GET", "/api/state", nil, nil)
	if code != 200 {
		a.t.Fatalf("state → %d %s", code, b)
	}
	v := board{raw: string(b)}
	must(a.t, json.Unmarshal(b, &v))
	must(a.t, json.Unmarshal(b, &v.state))
	return v
}

func (b board) use(slot string) []slotUse {
	for _, s := range b.Slots {
		if s.Name == slot {
			return s.Holders
		}
	}
	return nil
}

func hold(t *testing.T, a *app, slot string, by resource.Holder) *resource.Lease {
	t.Helper()
	l, why, err := resource.New(filepath.Join(a.root, "fleet")).Hold(slot, by)
	must(t, err)
	if l == nil {
		t.Fatal(why)
	}
	return l
}

// 枠を待つ理由は種類と一緒に記録し、別のワークスペースの名前は漏らさない。枠を読めないときも、仕事は見られる。
func TestHomeKnowsWhyWorkWaits(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.do(h{"action": "slots", "slots": h{"ai": 1, "check": 1}})
	// 保存先の名前も実行の番号も同じ、別のワークスペース。
	ai := hold(t, a, "ai", resource.Holder{Holder: "ws R-1 開発", Owner: "another", Run: "R-1", Role: domain.RoleDevelop})
	check := hold(t, a, "check", resource.Holder{Holder: "secret-project R-7 検査", Owner: "another", Run: "R-7", Role: domain.RoleAfter})
	first := a.do(fix(h{"title": "先"}))
	next := a.do(fix(h{"title": "後", "dependsOn": first.IssueID}))
	waits := func(s state, kind, on string) []string {
		var roles []string
		for _, r := range s.runs(first.IssueID) {
			for _, w := range r.Waits {
				if w.Kind == kind && w.On == on {
					roles = append(roles, w.Role)
				}
			}
		}
		return roles
	}
	// 開発と受入テストの作成は、それぞれに待つ理由を持つ。
	a.until("AI の枠待ち", func(s state) bool { return len(waits(s, domain.WaitSlot, "ai")) == 2 })
	b := a.board()
	if u := b.use("ai"); len(u) != 1 || u[0] != (slotUse{By: "other"}) {
		t.Errorf("AI の枠 = %+v", u)
	}
	if strings.Contains(b.raw, "secret-project") || strings.Contains(b.raw, "R-7") {
		t.Error("別のワークスペースの名前や仕事を渡した")
	}
	if i := b.issue(next.IssueID); i.Status != domain.Todo || len(b.runs(next.IssueID)) != 0 {
		t.Errorf("先行課題を待つはずの課題 = %+v", i)
	}
	must(t, ai.Close())
	s := a.until("テストの枠待ち", func(s state) bool { return len(waits(s, domain.WaitSlot, "check")) == 1 })
	if len(waits(s, domain.WaitSlot, "ai")) > 1 {
		t.Errorf("動き始めた担当の理由が残る: %+v", s.runs(first.IssueID)[0].Waits)
	}
	must(t, check.Close())
	s = a.done(next.IssueID)
	if r := s.runs(first.IssueID)[0]; len(r.Waits) != 0 || r.Wait != "" {
		t.Errorf("終わった実行に理由が残る: %+v", r.Waits)
	}

	slow := a.do(fix(h{"title": "動く", "body": "[[待機]]"}))
	a.until("開発の開始", func(s state) bool { r := s.runs(slow.IssueID); return len(r) == 1 && len(r[0].Active) > 0 })
	b = a.board()
	run := b.runs(slow.IssueID)[0]
	if u := b.use("ai"); len(u) != 1 || u[0].By != "self" || u[0].RunID != run.ID || u[0].Role == "" {
		t.Errorf("自分の枠 = %+v（実行 %s）", u, run.ID)
	}
	a.do(h{"action": "pause"})

	must(t, os.WriteFile(filepath.Join(a.root, "fleet", "machine.json"), []byte("{"), 0o600))
	if b = a.board(); len(b.Unknown) != 1 || b.Unknown[0] != "slots" || len(b.Slots) != 0 || b.issue(slow.IssueID).Title != "動く" {
		t.Errorf("枠を読めないとき = %v %v", b.Unknown, b.Slots)
	}
}

// 前の版が保存した枠待ちの文章は、枠を読めずに更新されない間も、別のワークスペースの名前を渡さない。
func TestHomeHidesUsersInOldWaits(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.do(h{"action": "slots", "slots": h{"ai": 1}})
	hold(t, a, "ai", resource.Holder{Holder: "secret-project R-7 開発"})
	r := a.do(fix(h{}))
	a.until("枠待ち", func(s state) bool { x := s.runs(r.IssueID); return len(x) == 1 && x[0].Wait != "" })
	must(t, os.WriteFile(filepath.Join(a.root, "fleet", "machine.json"), []byte("{"), 0o600))
	a.edit(func(tx *store.Tx) error {
		runs, err := store.List[domain.Run](tx)
		if err != nil {
			return err
		}
		runs[0].Wait, runs[0].Waits = "PC 全体の枠 ai（1 本）が空くのを待っています。使用中: secret-project R-7 開発", nil
		return store.Update(tx, &runs[0])
	})
	b := a.board()
	run := b.runs(r.IssueID)[0]
	if run.Wait != "PC 全体の枠 ai（1 本）が空くのを待っています" {
		t.Errorf("待つ理由 = %q", run.Wait)
	}
	_, one := a.call("GET", "/api/run?id="+run.ID, nil, nil)
	if all := b.raw + string(one); strings.Contains(all, "secret-project") || strings.Contains(all, "R-7") {
		t.Error("別のワークスペースの名前や仕事を渡した")
	}
}

// 相談が待つ理由は、枠待ちと利用制限を見分けられる。質問の間は枠を返す。
func TestHomeKnowsWhyConsultationWaits(t *testing.T) {
	t.Parallel()
	_, args := stubs(t)
	a := start(t, args...)
	a.do(h{"action": "slots", "slots": h{"chat": 1}})
	other := hold(t, a, "chat", resource.Holder{Holder: "secret-project R-7 相談", Owner: "another", Run: "R-7", Role: domain.RoleAdvise})
	id := a.say(h{"text": "[[確認]]"}).ConversationID
	if c := a.waitChat("枠待ち", id, func(c chat) bool { return c.Wait != "" }); c.WaitKind != domain.WaitSlot {
		t.Errorf("枠待ち = %+v", c)
	}
	if b := a.board(); strings.Contains(b.raw, "secret-project") || strings.Contains(b.raw, "R-7") {
		t.Error("別のワークスペースの名前や仕事を渡した")
	}
	fleet, until := resource.New(filepath.Join(a.root, "fleet")), time.Now().Add(time.Hour)
	for _, name := range []string{"claude", "codex"} {
		must(t, fleet.Block(name, "上限", &until))
	}
	if c := a.waitChat("利用制限", id, func(c chat) bool { return c.WaitKind == domain.WaitLimit }); c.WaitOn == "" || !strings.HasPrefix(c.Wait, c.WaitOn) {
		t.Errorf("利用制限 = %+v", c)
	}
	for _, name := range []string{"claude", "codex"} {
		must(t, fleet.Unblock(name))
	}
	must(t, other.Close())
	if c := a.waitChat("質問", id, func(c chat) bool { return c.Ask != nil }); c.Wait != "" || c.WaitKind != "" {
		t.Errorf("質問の間 = %+v", c)
	}
	if u := a.board().use("chat"); len(u) != 0 {
		t.Errorf("質問の間の枠 = %+v", u)
	}
}

// 着手の確認を待つ課題に続く課題があるとき、理由は「この課題だけが待つ」と言わない。前の版が出した確認でも同じ。
func TestStartReasonAgreesWithFollowers(t *testing.T) {
	t.Parallel()
	a := start(t)
	first := a.do(fix(h{"title": "先", "ask": true}))
	next := a.do(fix(h{"title": "後", "dependsOn": first.IssueID}))
	d := a.until("着手の確認", func(s state) bool { return s.open(domain.AskStart) != nil }).open(domain.AskStart)
	want := "依頼のときに、着手前の確認を求められています。"
	if d.IssueID != first.IssueID || d.Why != want {
		t.Errorf("確認 = %+v", d)
	}
	a.edit(func(tx *store.Tx) error {
		old, err := store.Get[domain.Decision](tx, d.ID)
		if err != nil {
			return err
		}
		old.Why += "この課題だけが待っています。ほかの仕事は続きます。"
		return store.Update(tx, old)
	})
	if s := a.state(); s.open(domain.AskStart).Why != want || s.issue(next.IssueID).Status != domain.Todo {
		t.Errorf("前の版の確認 = %+v", s.open(domain.AskStart))
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "approve"})
	a.done(next.IssueID)
}
