// Package engine は実行の管理と自律制御。記録された状態を読み、次に進められるものを 1 段ずつ進める。
//
// 進め方は「いまの状態から次の一手を決める」形にそろえる。イベントの再配送、再起動、定期確認が重なっても、
// 実行権は store の一意な記録で 1 つに限られ、同じ結果は 1 度しか取り込まれない。
package engine

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/talk"
	"github.com/masanami/flywheel/next/internal/work"
)

// mirror は控えの名前。保存先の mirror.git になる。
const mirror = "mirror"

type Engine struct {
	Store   *store.Store
	Git     *gitx.Git
	Repo    gitx.Repo // 編集先。書くのは、利用者が許可した枝への反映（land.go）だけ
	Machine *resource.Machine
	Dir     string // ワークスペースの保存先
	Exe     string // 見張りとして起動する、この実行ファイル
	Demo    bool
	// ChatIdle は、応答の後に次の発言が無い会話を休止するまでの時間。0 なら talk.Idle。
	ChatIdle time.Duration
	// Harness は、名前ごとの起動の設定。無い名前は使えない。
	Harness map[string]harness.Config

	hideMu     sync.Mutex
	hideFailed map[string]hideFailure // 見せない場所を塞げなかった、最後の確認
	Log        *slog.Logger

	mu        sync.Mutex
	busy      map[string]bool
	wg        sync.WaitGroup
	wake      chan struct{}
	refreshed time.Time
	booted    time.Time // この管理側が始まった時刻
	swept     sync.Map  // 片付けまで終わった実行。何度も確かめないために覚える
	checked   sync.Map  // 間隔を空けて行う確認の、最後の時刻
}

func (e *Engine) path(p ...string) string { return filepath.Join(append([]string{e.Dir}, p...)...) }

// Run は ctx が終わるまで仕事を進める。起動した AI や検査のプロセスは、ここが終わっても動き続ける。
// 会話のプロセスだけは、応答を終えてから休止する。次の発言で続きから開ける。
func (e *Engine) Run(ctx context.Context) {
	e.booted = time.Now()
	e.busy, e.wake = map[string]bool{}, make(chan struct{}, 1)
	e.eachChat(func(dir string) error { return errors.Join(talk.Stay(dir), talk.Use(dir, e.Machine.Home())) })
	defer e.eachChat(talk.Quit)
	defer e.wg.Wait()
	for {
		changed := e.Store.Changed()
		if err := e.tick(ctx); err != nil && ctx.Err() == nil {
			e.Log.Error("進行の確認に失敗しました", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-e.wake:
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// tick は状態を 1 度見渡す。時間のかかる処理は対象ごとに別に進め、独立した仕事を待たせない。
func (e *Engine) tick(ctx context.Context) error {
	if err := e.Store.Consume("supervisor", func(t *store.Tx, ev domain.Event) error {
		return errors.Join(noteAssess(t, ev), reportOrder(t, ev))
	}); err != nil {
		return err
	}
	var requests []domain.Request
	var issues []domain.Issue
	var runs []domain.Run
	var benches []domain.Bench
	err := e.Store.Read(func(t *store.Tx) (err error) {
		if benches, err = store.List[domain.Bench](t); err != nil {
			return err
		}
		if requests, err = store.List[domain.Request](t); err != nil {
			return err
		}
		if issues, err = store.List[domain.Issue](t); err != nil {
			return err
		}
		runs, err = store.List[domain.Run](t)
		return err
	})
	if err != nil {
		return err
	}
	prio := map[string]int{}
	for _, r := range requests {
		prio[r.ID] = r.Priority
	}
	slices.SortStableFunc(issues, func(a, b domain.Issue) int { return cmp.Compare(prio[b.RequestID], prio[a.RequestID]) })
	for _, i := range issues {
		if i.Status == domain.Todo {
			e.spawn(ctx, "start:"+i.ID, func() error { return e.start(i.ID) })
		}
	}
	slices.SortStableFunc(runs, func(a, b domain.Run) int { return cmp.Compare(prio[b.RequestID], prio[a.RequestID]) })
	for _, r := range runs {
		if r.Active() {
			e.spawn(ctx, r.ID, func() error { return e.step(ctx, r.ID) })
		} else {
			e.spawn(ctx, r.ID, func() error { return e.sweep(r.ID) })
		}
	}
	for _, r := range requests {
		if r.Status == domain.Adopted && ((r.Plan && !r.Planned) || r.Assess) {
			e.spawn(ctx, "sv:"+r.ID, func() error { return e.supervise(r.ID) })
		}
	}
	for _, b := range benches {
		if b.Status == domain.BenchRunning {
			e.spawn(ctx, "bench:"+b.ID, func() error { return e.advance(b.ID) })
		}
	}
	if slices.ContainsFunc(requests, func(r domain.Request) bool { return len(r.Held) > 0 }) {
		e.spawn(ctx, "reconsider", e.reconsider)
	}
	if err := e.flow(ctx); err != nil {
		return err
	}
	if time.Since(e.refreshed) > 10*time.Second {
		e.refreshed = time.Now()
		e.spawn(ctx, "refresh", func() error { return e.refresh(ctx) })
	}
	return nil
}

// spawn は、同じ対象の処理を重ねずに別の goroutine で進める。
func (e *Engine) spawn(ctx context.Context, key string, fn func() error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.busy[key] || ctx.Err() != nil {
		return
	}
	e.busy[key] = true
	e.wg.Go(func() {
		defer func() {
			e.mu.Lock()
			delete(e.busy, key)
			e.mu.Unlock()
		}()
		if err := fn(); err != nil && ctx.Err() == nil {
			e.Log.Error("処理に失敗しました。次の確認でやり直します", "target", key, "err", err)
		}
	})
}

// step は 1 つの実行を進める。
func (e *Engine) step(ctx context.Context, id string) error {
	v, err := e.load(id)
	if err != nil || !v.run.Active() {
		return err
	}
	if changed, err := e.collect(v); err != nil || changed {
		return err // 取り込んだ結果は、読み直してから次の判断に使う
	}
	switch v.run.Kind {
	case domain.KindDevelop, domain.KindTrial:
		return e.develop(ctx, v)
	case domain.KindRelease:
		return e.release(ctx, v)
	case domain.KindUpstream:
		return e.upstream(ctx, v)
	case domain.KindReview:
		return e.survey(ctx, v)
	case domain.KindConsult:
		return e.consult(ctx, v)
	}
	return e.advise(ctx, v)
}

// sweep は、終わった・取り下げた実行に残るプロセスを止め、作業場所を片付ける。
func (e *Engine) sweep(id string) error {
	if _, ok := e.swept.Load(id); ok {
		return nil
	}
	v, err := e.load(id)
	if err != nil || v.run.Active() {
		return err
	}
	if live := v.live(); len(live) > 0 {
		if _, err := e.collect(v); err != nil {
			return err
		}
		return e.stop(live)
	}
	if err := removeTree(e.work(id)); err != nil {
		return err
	}
	e.swept.Store(id, true)
	return nil
}

// view は 1 つの実行と、判断に要る周りの事実。
type view struct {
	settings domain.Settings
	req      domain.Request // 相談など、要求の無い実行では空
	issue    domain.Issue
	run      domain.Run
	method   domain.Method
	attempts []domain.Attempt
	evidence []domain.Evidence
	open     []domain.Decision
	spent    []domain.Attempt // 要求全体の試行（上限の照合に使う）
	message  domain.Message   // 相談か、会話から出した依頼の発言
	first    domain.Message   // その会話の最初の発言
	bench    domain.Bench     // 試行のベンチマーク
	revoked  bool             // 試行の題材が要る通信の許可が、いまは無い
}

func (e *Engine) load(id string) (*view, error) {
	v := &view{}
	return v, e.Store.Read(func(t *store.Tx) error { return v.read(t, id) })
}

func (v *view) read(t *store.Tx, id string) error {
	run, err := store.Get[domain.Run](t, id)
	if err != nil {
		return err
	}
	*v = view{run: *run}
	if v.settings, err = t.Settings(); err != nil {
		return err
	}
	if v.trial() {
		if err := v.readTrial(t); err != nil {
			return err
		}
	}
	if v.run.RequestID != "" {
		r, err := store.Get[domain.Request](t, v.run.RequestID)
		if err != nil {
			return err
		}
		v.req = *r
		if v.open, err = work.OpenDecisions(t, r.ID); err != nil {
			return err
		}
		runs, err := store.Under[domain.Run](t, r.ID)
		if err != nil {
			return err
		}
		for _, x := range runs {
			as, err := store.Under[domain.Attempt](t, x.ID)
			if err != nil {
				return err
			}
			if x.Kind != domain.KindConsult {
				v.spent = append(v.spent, as...)
			}
		}
	}
	if v.run.IssueID != "" {
		i, err := store.Get[domain.Issue](t, v.run.IssueID)
		if err != nil {
			return err
		}
		v.issue = *i
	}
	if v.run.MessageID != "" {
		m, err := store.Get[domain.Message](t, v.run.MessageID)
		if err != nil {
			return err
		}
		v.message = *m
		if m, err = store.Get[domain.Message](t, m.Thread()); err != nil {
			return err
		}
		v.first = *m
	}
	if v.run.MethodVersion != "" && !v.trial() {
		m, err := store.Get[domain.Method](t, v.run.MethodVersion)
		if err != nil {
			return err
		}
		v.method = *m
	}
	if v.attempts, err = store.Under[domain.Attempt](t, id); err != nil {
		return err
	}
	v.evidence, err = store.Under[domain.Evidence](t, id)
	return err
}

func (v *view) live() []domain.Attempt {
	return slices.DeleteFunc(slices.Clone(v.attempts), func(a domain.Attempt) bool { return a.Status != domain.AttemptLive })
}

// ask は、この実行についての未回答の判断。
func (v *view) ask() *domain.Decision {
	for i := range v.open {
		if v.open[i].RunID == v.run.ID {
			return &v.open[i]
		}
	}
	return nil
}

// update は、実行を読み直してから fn で変える。fn が false を返せば何もしない。
func (e *Engine) update(id string, fn func(*store.Tx, *view) (bool, error)) error {
	return e.Store.Write(func(t *store.Tx) error {
		v := &view{}
		if err := v.read(t, id); err != nil {
			return err
		}
		if !v.run.Active() {
			return nil
		}
		ok, err := fn(t, v)
		if err != nil || !ok {
			return err
		}
		return store.Update(t, &v.run)
	})
}

// state は、実行の表示上の状態を変える。変わらなければ書かない。担当のある理由は、ほかの担当の理由を残して置き換える。
func (e *Engine) state(id, status, stage string, waits ...domain.Wait) error {
	return e.update(id, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		stage := cmp.Or(stage, r.Stage)
		next := *r
		if len(waits) == 1 && waits[0].Role != "" {
			next.SetWaits(append(r.WaitsBut(waits[0].Role), waits[0]))
		} else {
			next.SetWaits(waits)
		}
		if r.Status == status && r.Stage == stage && r.Wait == next.Wait && r.RetryAt == next.RetryAt && slices.Equal(r.Waiting(), next.Waits) {
			return false, nil
		}
		if status == domain.Paused && r.Status != domain.Paused {
			if err := t.Emit(domain.Event{Kind: "run.stopped", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: cmp.Or(v.issue.Title, v.req.Title)}); err != nil {
				return false, err
			}
		}
		r.Status, r.Stage, r.Wait, r.Waits, r.RetryAt = status, stage, next.Wait, next.Waits, next.RetryAt
		return true, nil
	})
}

func (e *Engine) waiting(v *view, stage string, w domain.Wait) error {
	status := domain.Waiting
	if len(v.live()) > 0 && v.ask() == nil {
		status = domain.Running // ほかの担当は動いている
	}
	return e.state(v.run.ID, status, stage, w)
}

// ---- 着手 ----

// start は、始められる課題の実行権を取る。取れるのは 1 者だけ。
func (e *Engine) start(issueID string) error {
	verdict, name, reason, auto, err := e.judgeStart(issueID)
	if err != nil {
		return err
	}
	if !verdict.OK {
		return e.Store.Write(func(t *store.Tx) error {
			f, err := startFacts(t, issueID)
			if err != nil {
				return err
			}
			now := domain.CanStart(*f)
			if now.NeedsApproval {
				if _, err := work.AskStart(t, f.Request, f.Issue); err != nil {
					return err
				}
			} else if f.Issue.Status == domain.Todo {
				if err := voidStart(t, f); err != nil {
					return err
				}
			}
			if f.Issue.Status != domain.Todo || f.Issue.Wait == now.Wait {
				return nil
			}
			f.Issue.Wait, f.Issue.WaitKind = now.Wait, ""
			return store.Update(t, &f.Issue)
		})
	}
	var pick *domain.MethodPick
	if auto {
		if pick, err = e.pickMethod(issueID); err != nil || pick == nil {
			return err // 選んでいる間は待つ
		}
		name, reason = pick.Method, pickReason(*pick)
	}
	m, err := method.Load(e.path("methods"), name)
	if err != nil {
		return e.issueWait(issueID, err.Error())
	}
	if pick != nil && !pick.Fallback && pick.Version != m.Version {
		return nil // 選んだ後に変わった。次の確認で選び直す
	}
	err = e.Store.Write(func(t *store.Tx) error {
		f, err := startFacts(t, issueID)
		if err != nil || !domain.CanStart(*f).OK {
			return err // 調べている間に停止や取り下げがあった
		}
		if now, _, free := methodFor(*f); free != auto || !auto && now != name {
			return nil // 調べている間に指定が変わった
		}
		if err := errors.Join(voidStart(t, f), recordMethod(t, *m)); err != nil {
			return err
		}
		run := &domain.Run{Kind: domain.KindDevelop, RequestID: f.Request.ID, IssueID: issueID, Status: domain.Running, Stage: "prepare",
			Method: m.Name, MethodVersion: m.Version, MethodReason: reason, Pick: pick, Delegation: f.Request.Delegation.Version,
			Refs: []domain.Ref{}, Submissions: []domain.Submission{}, Choices: []domain.Choice{}, Unconfirmed: []string{}, StartedAt: t.Now(),
			Flow: f.Settings.Integration} // 進め方は、始めたときのもので終わる
		if err := store.Insert(t, run); errors.Is(err, store.ErrExists) {
			return nil
		} else if err != nil {
			return err
		}
		i := f.Issue
		i.Status, i.RunID, i.Wait, i.WaitKind = domain.Running, run.ID, "", ""
		if i.StartedAt == 0 {
			i.StartedAt = t.Now()
		}
		if err := store.Update(t, &i); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "run.started", Actor: "sv", RequestID: run.RequestID, IssueID: i.ID, RunID: run.ID, Text: i.Title})
	})
	return err
}

// voidStart は、設定が変わって承認が要らなくなった判断を片付ける。
func voidStart(t *store.Tx, f *domain.StartFacts) error {
	open, err := work.OpenDecisions(t, f.Request.ID)
	if err != nil || f.Request.Delegation == nil {
		return err
	}
	for _, d := range open {
		if d.Kind == domain.AskStart && d.IssueID == f.Issue.ID {
			if err := work.Void(t, d, "着手の確認が不要になりました"); err != nil {
				return err
			}
		}
	}
	return nil
}

// issueWait は、始められる課題なのに、設定を直すまで着手できない理由を残す。
func (e *Engine) issueWait(id, why string) error {
	return e.Store.Write(func(t *store.Tx) error {
		i, err := store.Get[domain.Issue](t, id)
		if err != nil || (i.Wait == why && i.WaitKind == domain.WaitSetup) || i.Status != domain.Todo {
			return err
		}
		i.Wait, i.WaitKind = why, domain.WaitSetup
		return store.Update(t, i)
	})
}

func (e *Engine) judgeStart(id string) (v domain.StartVerdict, methodName, reason string, auto bool, err error) {
	err = e.Store.Read(func(t *store.Tx) error {
		f, err := startFacts(t, id)
		if err != nil {
			return err
		}
		v = domain.CanStart(*f)
		methodName, reason, auto = methodFor(*f)
		return nil
	})
	return
}

func startFacts(t *store.Tx, id string) (*domain.StartFacts, error) {
	i, err := store.Get[domain.Issue](t, id)
	if err != nil {
		return nil, err
	}
	r, err := store.Get[domain.Request](t, i.RequestID)
	if err != nil {
		return nil, err
	}
	s, err := t.Settings()
	if err != nil {
		return nil, err
	}
	f := &domain.StartFacts{Settings: s, Request: *r, Issue: *i}
	for _, id := range i.DependsOn {
		d, err := store.Get[domain.Issue](t, id)
		if err != nil {
			return nil, err
		}
		f.Deps = append(f.Deps, *d)
	}
	for _, id := range i.Conflicts {
		d, err := store.Get[domain.Decision](t, id)
		if err != nil {
			return nil, err
		}
		f.Conflicts = append(f.Conflicts, *d)
	}
	return f, nil
}

func (e *Engine) loadMethod(name string) (*domain.Method, error) {
	return method.Load(e.path("methods"), name)
}

// recordMethod は、実行で使う開発方法の内容を版ごとに 1 度だけ残す。
func recordMethod(t *store.Tx, m domain.Method) error {
	if _, err := store.Get[domain.Method](t, m.Version); !errors.Is(err, store.ErrNotFound) {
		return err
	}
	m.Recorded = t.Now()
	return store.Insert(t, &m)
}

func removeTree(dir string) error {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// 参照専用にした場所は、書けるように戻さないと消せない。
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
