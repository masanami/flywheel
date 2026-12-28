package domain

import (
	"encoding/json"
	"testing"
)

func TestAutoProposalSettings(t *testing.T) {
	var old Settings // 設定が増える前の記録
	if err := json.Unmarshal([]byte(`{"revision":3,"mode":"auto"}`), &old); err != nil {
		t.Fatal(err)
	}
	if a := old.Auto(); a.Paused || a.Limit != 5 {
		t.Errorf("前の記録の設定 = %+v", a)
	}
	for n, ok := range map[int]bool{-1: false, 0: false, 1: true, 5: true, MaxProposalLimit: true, MaxProposalLimit + 1: false} {
		if (CheckProposalLimit(n) == nil) != ok {
			t.Errorf("上限 %d = %v", n, CheckProposalLimit(n))
		}
	}
	for _, c := range []struct {
		a          AutoProposals
		open, want int
	}{{AutoProposals{Limit: 5}, 0, 5}, {AutoProposals{Limit: 5}, 5, 0}, {AutoProposals{Limit: 2}, 5, 0}, {AutoProposals{Paused: true, Limit: 5}, 0, 0}} {
		if got := Room(c.a, c.open); got != c.want {
			t.Errorf("空き %+v 未回答 %d = %d", c.a, c.open, got)
		}
	}
}

func TestProposalOrigin(t *testing.T) {
	for name, c := range map[string]struct {
		d    Decision
		run  string
		want string
	}{
		"前の版の照合からの提案":  {Decision{Kind: AskProposal}, KindAssess, OriginSV},
		"前の版の、頼んだ提案":   {Decision{Kind: AskProposal}, KindPropose, OriginUser},
		"前の版の振り返りから":   {Decision{Kind: AskProposal}, KindRetrospect, OriginSV},
		"記した出どころを優先":   {Decision{Kind: AskProposal, Origin: OriginUser}, KindAssess, OriginUser},
		"後で直す候補":       {Decision{Kind: AskProposal, FindingKey: "k"}, KindDevelop, ""},
		"必須の判断":        {Decision{Kind: AskQuestion}, KindDevelop, ""},
		"実行の分からない古い提案": {Decision{Kind: AskProposal}, "", OriginSV},
	} {
		if got := ProposalOrigin(c.d, c.run); got != c.want {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func heldOf(title, need string, at int64) HeldProposal {
	return HeldProposal{Proposal: Proposal{Title: title, Need: need}, At: at}
}

func TestHeldOrder(t *testing.T) {
	ready := func(Request) bool { return true }
	low := Request{ID: "R-1", Priority: 0, Held: []HeldProposal{heldOf("必要", "high", 1)}}
	high := Request{ID: "R-2", Priority: 2, Held: []HeldProposal{heldOf("低い", "low", 9)}}
	if got := NextHeld([]Request{low, high}, ready); got != 1 {
		t.Errorf("要求の優先度が先: %d", got)
	}
	a := Request{ID: "R-3", Held: []HeldProposal{heldOf("普通", "", 1), heldOf("要る", "high", 8)}}
	b := Request{ID: "R-4", Held: []HeldProposal{heldOf("普通", "normal", 2)}}
	if got := NextHeld([]Request{b, a}, ready); got != 1 {
		t.Errorf("同じ優先度なら必要性が先: %d", got)
	}
	old, young := Request{ID: "R-5", Held: []HeldProposal{heldOf("古い", "", 1)}}, Request{ID: "R-6", Held: []HeldProposal{heldOf("新しい", "", 2)}}
	if got := NextHeld([]Request{young, old}, ready); got != 1 {
		t.Errorf("同じ必要性なら古い順: %d", got)
	}
	if got := NextHeld([]Request{high, low}, func(r Request) bool { return r.ID != "R-2" }); got != 1 {
		t.Errorf("進められない要求が、ほかを待たせた: %d", got)
	}
	if NextHeld([]Request{{ID: "R-7"}}, ready) != -1 {
		t.Error("候補の無い要求を選んだ")
	}
	if Precedes(old, old.Held[0], old, old.Held[0]) {
		t.Error("同じ候補どうしに前後がある")
	}
}

func TestHeldWait(t *testing.T) {
	ok := HeldFacts{Request: Request{Status: Adopted, Delegation: &Delegation{Version: 1}}, Room: 1, Now: 10}
	if why := HeldWait(ok); why != "" {
		t.Errorf("待つ理由が無い = %q", why)
	}
	for name, change := range map[string]func(*HeldFacts){
		"休止":     func(f *HeldFacts) { f.Settings.AutoProposals = &AutoProposals{Paused: true, Limit: 5} },
		"全体の停止":  func(f *HeldFacts) { f.Settings.Paused = true },
		"仕事の停止":  func(f *HeldFacts) { f.Request.Paused = true },
		"空きが無い":  func(f *HeldFacts) { f.Room = 0 },
		"見送った要求": func(f *HeldFacts) { f.Request.Status = Declined },
		"失敗の直後":  func(f *HeldFacts) { f.Request.HeldUntil = 11 },
		"使用量の上限": func(f *HeldFacts) {
			f.Request.Delegation = &Delegation{Version: 1, TokenLimit: 1}
			f.Attempts = []Attempt{{Role: RoleDevelop, Status: AttemptOK}}
		},
	} {
		f := ok
		change(&f)
		if HeldWait(f) == "" {
			t.Errorf("%s: 待たずに進める", name)
		}
	}
	ok.Request.Status = Achieved // 達成した仕事の振り返りからの候補
	if why := HeldWait(ok); why != "" {
		t.Errorf("達成した仕事 = %q", why)
	}
}
