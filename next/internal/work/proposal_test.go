package work

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

type desk struct {
	*testing.T
	*store.Store
	w *Service
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "flywheel.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	d := &desk{t, st, &Service{Store: st, HasMethod: func(string) error { return nil }}}
	d.write(func(t *store.Tx) error {
		return t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"}) // 自動提案の設定が増える前の記録
	})
	return d
}

func (d *desk) write(fn func(*store.Tx) error) {
	d.Helper()
	if err := d.Write(fn); err != nil {
		d.Fatal(err)
	}
}

func (d *desk) do(a Action) Result {
	d.Helper()
	r, err := d.w.Do(a)
	if err != nil {
		d.Fatalf("%s: %v", a.Action, err)
	}
	return r
}

// request は、照合の実行がある要求を作る。
func (d *desk) request(title string, priority int) (r domain.Request, run domain.Run) {
	d.Helper()
	d.write(func(t *store.Tx) error {
		r = domain.Request{Title: title, Status: domain.Adopted, Priority: priority, Delegation: &domain.Delegation{Version: 1, Scope: domain.ScopeIssue}}
		if err := store.Insert(t, &r); err != nil {
			return err
		}
		run = domain.Run{Kind: domain.KindAssess, RequestID: r.ID, Status: domain.Running}
		return store.Insert(t, &run)
	})
	return r, run
}

func (d *desk) offer(id string, run domain.Run, title, need string, at int64) (asked *domain.Decision) {
	d.Helper()
	d.write(func(t *store.Tx) error {
		r, err := store.Get[domain.Request](t, id)
		if err != nil {
			return err
		}
		asked, err = Offer(t, r, run, domain.HeldProposal{Proposal: domain.Proposal{Title: title, Size: "S", Standing: domain.StandingNeeded, Need: need}, Kind: run.Kind, At: at}, false)
		return err
	})
	return asked
}

func (d *desk) counts() (open, held int) {
	d.Helper()
	if err := d.Read(func(t *store.Tx) (err error) {
		if open, err = AutoOpen(t); err != nil {
			return err
		}
		rs, err := store.List[domain.Request](t)
		for _, r := range rs {
			held += len(r.Held)
		}
		return err
	}); err != nil {
		d.Fatal(err)
	}
	return open, held
}

// 完了が重なっても上限を超えず、挙がった候補を失わない。
func TestOfferKeepsLimitWhenConcurrent(t *testing.T) {
	d := newDesk(t)
	var wg sync.WaitGroup
	for n := range 8 {
		r, run := d.request(fmt.Sprint("要求 ", n), 0)
		wg.Go(func() {
			for k := range 3 {
				d.offer(r.ID, run, fmt.Sprintf("候補 %d-%d", n, k), "", int64(n*10+k+1))
			}
		})
	}
	wg.Wait()
	if open, held := d.counts(); open != domain.DefaultProposalLimit || held != 24-domain.DefaultProposalLimit {
		t.Errorf("未回答 %d 保留 %d", open, held)
	}
}

// 必須の判断、頼まれた提案、後で直す候補は数えない。上限を下げても未回答は残る。前の版の提案も数える。
func TestLimitCountsOnlyAutoProposals(t *testing.T) {
	d := newDesk(t)
	r, run := d.request("要求", 0)
	p := domain.Proposal{Title: "題", Size: "S"}
	d.write(func(t *store.Tx) error {
		asked := domain.Run{Kind: domain.KindPropose, RequestID: r.ID, Status: domain.Done}
		if err := store.Insert(t, &asked); err != nil {
			return err
		}
		for _, x := range []domain.Decision{
			{Kind: domain.AskQuestion, RequestID: r.ID, RunID: run.ID},
			{Kind: domain.AskProposal, RequestID: r.ID, RunID: asked.ID, Proposal: &p},                      // 前の版で頼んだ提案
			{Kind: domain.AskProposal, RequestID: r.ID, RunID: run.ID, Proposal: &p, Origin: "user"},        // 頼んだ提案
			{Kind: domain.AskProposal, RequestID: r.ID, RunID: run.ID, Proposal: &p, FindingKey: "finding"}, // 指摘から残した候補
			{Kind: domain.AskProposal, RequestID: r.ID, RunID: run.ID, Proposal: &p},                        // 前の版の自動提案
		} {
			if _, err := Ask(t, x); err != nil {
				return err
			}
		}
		return nil
	})
	if open, _ := d.counts(); open != 1 {
		t.Fatalf("自動提案の数 = %d", open)
	}
	for k := range 4 {
		if d.offer(r.ID, run, fmt.Sprint("候補 ", k), "", int64(k+1)) == nil {
			t.Fatal("空きがあるのに保留した")
		}
	}
	two := 2
	d.do(Action{Action: "proposals", Limit: &two})
	if open, held := d.counts(); open != 5 || held != 0 {
		t.Errorf("上限を下げた後 = %d %d", open, held)
	}
	if d.offer(r.ID, run, "超える候補", "", 9) != nil {
		t.Error("上限を超えて尋ねた")
	}
}

// 空きがあっても、先に尋ねる保留中の候補があれば、新しい候補は順番を待つ。進められない候補のためには待たせない。
func TestOfferKeepsOrder(t *testing.T) {
	d := newDesk(t)
	yes, no := true, false
	high, highRun := d.request("優先", 2)
	low, lowRun := d.request("普通", 0)
	d.do(Action{Action: "proposals", Paused: &yes})
	d.offer(high.ID, highRun, "先に挙がった", "", 1)
	d.do(Action{Action: "proposals", Paused: &no})
	if d.offer(low.ID, lowRun, "後から", "high", 2) != nil {
		t.Error("優先度の高い要求の候補を追い越した")
	}
	if d.offer(high.ID, highRun, "もっと要る", "high", 3) == nil {
		t.Error("必要性の高い候補を待たせた")
	}
	d.write(func(t *store.Tx) error { // 優先の要求を停止すると、確かめ直せない
		r, err := store.Get[domain.Request](t, high.ID)
		if err != nil {
			return err
		}
		r.Paused = true
		return store.Update(t, r)
	})
	if d.offer(low.ID, lowRun, "要る", "high", 1) == nil {
		t.Error("進められない候補のために待たせた")
	}
}

func TestProposalSettings(t *testing.T) {
	d := newDesk(t)
	yes, zero, nine := true, 0, 9
	for _, a := range []Action{{Action: "proposals"}, {Action: "proposals", Limit: &zero}} {
		var e *Error
		if _, err := d.w.Do(a); !errors.As(err, &e) || e.Status != 400 {
			t.Errorf("%+v → %v", a, err)
		}
	}
	d.do(Action{Action: "proposals", Key: "k", Paused: &yes, Limit: &nine})
	if r := d.do(Action{Action: "proposals", Key: "k", Paused: &yes, Limit: &nine}); !r.Already {
		t.Error("同じ操作を 2 度行った")
	}
	var s domain.Settings
	read := func() domain.AutoProposals {
		if err := d.Read(func(t *store.Tx) (err error) { s, err = t.Settings(); return }); err != nil {
			t.Fatal(err)
		}
		return s.Auto()
	}
	if a := read(); !a.Paused || a.Limit != 9 {
		t.Fatalf("設定 = %+v", a)
	}
	old := s
	old.AutoProposals = nil // この項目を知らない画面からの保存
	d.do(Action{Action: "settings", Settings: &old})
	if a := read(); !a.Paused || a.Limit != 9 {
		t.Errorf("省いた保存で変わった = %+v", a)
	}
	s.AutoProposals = &domain.AutoProposals{Limit: 3}
	d.do(Action{Action: "settings", Settings: &s})
	if a := read(); a.Paused || a.Limit != 3 {
		t.Errorf("設定画面からの保存 = %+v", a)
	}
}

// 何枚の画面が同時に受け持とうとしても、1 件を知らせるのは 1 枚だけ。知らせても判断は未回答のまま。
func TestNotifyIsClaimedOnce(t *testing.T) {
	d := newDesk(t)
	r, run := d.request("要求", 0)
	var ids []string
	d.write(func(t *store.Tx) error {
		for range 3 {
			x, err := Ask(t, domain.Decision{Kind: domain.AskQuestion, RequestID: r.ID, RunID: run.ID})
			if err != nil {
				return err
			}
			ids = append(ids, x.ID)
		}
		return nil
	})
	var mu sync.Mutex
	var wg sync.WaitGroup
	got := map[string]int{}
	for range 6 {
		wg.Go(func() {
			out, err := d.w.Do(Action{Action: "notify", IDs: ids})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			}
			for _, id := range out.Claimed {
				got[id]++
			}
		})
	}
	wg.Wait()
	if len(got) != 3 || got[ids[0]] != 1 || got[ids[1]] != 1 || got[ids[2]] != 1 {
		t.Errorf("受け持ち = %v", got)
	}
	if err := d.Read(func(tx *store.Tx) error {
		for _, id := range ids {
			x, err := store.Get[domain.Decision](tx, id)
			if err != nil {
				return err
			}
			if x.Status != domain.Open || x.Answer != "" || x.NotifiedAt == 0 {
				t.Errorf("知らせた判断 = %+v", x)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// 返事が届かずに同じ鍵で送り直した画面には、同じ受け持ちを返す。
	d.write(func(t *store.Tx) error {
		x, err := Ask(t, domain.Decision{Kind: domain.AskQuestion, RequestID: r.ID, RunID: run.ID})
		ids = []string{x.ID}
		return err
	})
	for range 2 {
		if out := d.do(Action{Action: "notify", Key: "n", IDs: ids}); len(out.Claimed) != 1 {
			t.Errorf("送り直し = %+v", out)
		}
	}
}
