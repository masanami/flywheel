package work

import (
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// ベンチマークの開始と停止。どちらも利用者の操作だけで、記録を変える。試行を進めるのと、プロセスを止めるのは engine が行う。

func (w *Service) benchStart(t *store.Tx, a Action) (Result, error) {
	b, err := store.Get[domain.Bench](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if b.Status != domain.BenchReady && b.Status != domain.BenchRunning {
		return Result{}, conflict("終わったベンチマークは再開できません。同じ題材で新しく作ってください")
	}
	open := b.Unaccepted()
	if a.Exposed && len(open) > 0 {
		b.AcceptOpen()
		if err := t.Emit(domain.Event{Kind: "bench.exposed", Actor: "user", Text: b.Title}); err != nil {
			return Result{}, err
		}
	}
	if b.Status == domain.BenchRunning { // 動いている途中で制限できなくなったときの受け入れ
		if !a.Exposed || len(open) == 0 {
			return Result{ID: b.ID, Already: true}, nil
		}
		return Result{ID: b.ID}, store.Update(t, b)
	}
	if left := b.Unaccepted(); len(left) > 0 {
		var why []string
		for _, o := range left {
			why = append(why, o.Harness+": "+o.Why)
		}
		return Result{}, conflict("見せない場所の読み取りを制限できないため、開始を保留しています（%s）。完成版やほかの試行を見られる限界を受け入れるなら、そう選んで開始してください", strings.Join(why, "、"))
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
