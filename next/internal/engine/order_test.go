package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 依頼を読んでから起動を確定するまでに止められたら、始めない。止めた結果の後に、記録も起動もしない。
func TestStoppedInquiryIsNotRevived(t *testing.T) {
	for _, d := range []domain.Draft{{Kind: domain.OrderResearch, Title: "境界を調べる", Body: "場所"}, {Kind: domain.OrderDocument, Title: "決定", Body: "10 を許可", Reason: "案内と合わせる", Place: domain.PlaceKnowledge}} {
		dir := newModelDir(t)
		check(t, os.MkdirAll(dir, 0o700))
		e := newModelEngine(t, dir, true)
		check(t, e.Store.Write(func(t *store.Tx) error {
			return t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"})
		}))
		w := newService(e.Store)
		r, err := w.Do(work.Action{Action: "order", New: true, Order: &d})
		check(t, err)
		v, err := e.load(r.RunID)
		check(t, err)
		_, err = w.Do(work.Action{Action: "stop-order", ID: r.RunID})
		check(t, err)
		check(t, e.launch(context.Background(), v, job{role: domain.RoleAdvise, slot: "ai", prepare: func(context.Context, *domain.Attempt) error {
			t.Error("止めた後に準備した")
			return nil
		}}))
		if v, err = e.load(r.RunID); err != nil || v.run.Status != domain.Cancelled || len(v.attempts) != 0 {
			t.Errorf("%s: %v %+v %+v", d.Kind, err, v.run, v.attempts)
		}
	}
}

// 業務知識は、同じ名前の別の文書を置き換えない。同じ記録のやり直しでは増えない。
func TestKnowledgeIsNeverReplaced(t *testing.T) {
	e := &Engine{Dir: t.TempDir()}
	d := domain.Draft{Title: "決定", Body: "10 を許可", Reason: "案内と合わせる"}
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)
	r := domain.Run{ID: "E-1", StartedAt: at.UnixMilli()}
	put(t, e.path("knowledge", "decisions", "2026-01-02-E-1.md"), "引き継いだ文書")
	for range 2 {
		name, err := e.writeKnowledge(d, r)
		check(t, err)
		b, err := os.ReadFile(e.path("knowledge", name))
		check(t, err)
		if name != "decisions/2026-01-02-E-1-2.md" || !strings.Contains(string(b), "10 を許可") {
			t.Errorf("%s = %s", name, b)
		}
	}
	old, err := os.ReadFile(e.path("knowledge", "decisions", "2026-01-02-E-1.md"))
	check(t, err)
	if all, err := os.ReadDir(e.path("knowledge", "decisions")); err != nil || len(all) != 2 || string(old) != "引き継いだ文書" {
		t.Errorf("残った文書 = %v %v %s", all, err, old)
	}
}
