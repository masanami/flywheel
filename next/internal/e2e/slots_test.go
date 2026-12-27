package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/resource"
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
