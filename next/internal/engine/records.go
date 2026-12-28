package engine

import (
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	screen "github.com/masanami/flywheel/next/internal/view"
)

// Records は、一貫した時点の全部の記録を読む。画面と、改善の相談に渡す集計に使う。
func (e *Engine) Records() (r *screen.Records, err error) {
	err = e.Store.Read(func(t *store.Tx) error {
		r, err = allRecords(t)
		return err
	})
	return r, err
}

func allRecords(t *store.Tx) (*screen.Records, error) {
	r := &screen.Records{Now: time.Now().UnixMilli()}
	var err error
	get := func(fn func() error) {
		if err == nil {
			err = fn()
		}
	}
	get(func() (e error) { r.Settings, e = t.Settings(); return })
	get(func() (e error) { r.Requests, e = store.List[domain.Request](t); return })
	get(func() (e error) { r.Issues, e = store.List[domain.Issue](t); return })
	get(func() (e error) { r.Runs, e = store.List[domain.Run](t); return })
	get(func() (e error) { r.Attempts, e = store.List[domain.Attempt](t); return })
	get(func() (e error) { r.Evidence, e = store.List[domain.Evidence](t); return })
	get(func() (e error) { r.Decisions, e = store.List[domain.Decision](t); return })
	get(func() (e error) { r.Candidates, e = store.List[domain.Candidate](t); return })
	get(func() (e error) { r.Messages, e = store.List[domain.Message](t); return })
	get(func() (e error) { r.Methods, e = store.List[domain.Method](t); return })
	get(func() (e error) { r.Benches, e = store.List[domain.Bench](t); return })
	get(func() (e error) { r.Versions, e = store.List[domain.Version](t); return })
	get(func() (e error) { r.Flaws, e = store.List[domain.Flaw](t); return })
	get(func() (e error) { r.Landings, e = store.List[domain.Landing](t); return })
	get(func() (e error) { r.Tip, e = readMeta[domain.Tip](t, metaTip); return })
	get(func() (e error) { r.Refs, e = readMeta[domain.RefsSeen](t, metaRefs); return })
	get(func() (e error) { r.Incoming, e = readMeta[domain.Incoming](t, metaIncoming); return })
	get(func() (e error) { r.Events, e = t.Recent(200); return })
	get(func() (e error) { r.Since, e = t.Events(r.Settings.Seen, 0); return })
	get(func() (e error) { r.LastSeq, e = t.LastSeq(); return })
	return r, err
}
