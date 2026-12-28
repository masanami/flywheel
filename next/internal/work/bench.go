package work

import (
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// ベンチマークの開始と停止。どちらも利用者の操作だけで、記録を変える。試行を進めるのと、プロセスを止めるのは engine が行う。

func (w *Service) benchStart(t *store.Tx, a Action) (Result, error) {
	b, err := store.Get[domain.Bench](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	switch b.Status {
	case domain.BenchRunning:
		return Result{ID: b.ID, Already: true}, nil
	case domain.BenchReady:
	default:
		return Result{}, conflict("終わったベンチマークは再開できません。同じ題材で新しく作ってください")
	}
	b.Status, b.StartedAt = domain.BenchRunning, t.Now()
	if err := store.Update(t, b); err != nil {
		return Result{}, err
	}
	return Result{ID: b.ID}, t.Emit(domain.Event{Kind: "bench.started", Actor: "user", Text: b.Title})
}

func (w *Service) benchStop(t *store.Tx, a Action) (Result, error) {
	b, err := store.Get[domain.Bench](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if b.Status == domain.BenchStopped || b.Status == domain.BenchDone {
		return Result{ID: b.ID, Already: true}, nil
	}
	return Result{ID: b.ID}, StopBench(t, *b, "user", "利用者が止めました")
}

// StopBench はベンチマークを終わらせる。動いている試行は止めたものとして残り、続きからは始めない。
func StopBench(t *store.Tx, b domain.Bench, actor, reason string) error {
	runs, err := store.Under[domain.Run](t, b.ID)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if err := endRun(t, r.ID, domain.Cancelled, "ベンチマークを止めました: "+reason); err != nil {
			return err
		}
	}
	b.Status, b.Reason, b.Wait, b.EndedAt = domain.BenchStopped, reason, "", t.Now()
	if err := store.Update(t, &b); err != nil {
		return err
	}
	return t.Emit(domain.Event{Kind: "bench.stopped", Actor: actor, Text: b.Title})
}
