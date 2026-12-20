package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// gatedSource は取得を gate が開くまで止める偽の口。呼ばれた回数と、渡された ctx を覚える。
type gatedSource struct {
	mu      sync.Mutex
	calls   int
	started chan context.Context // 取得が始まるたびに ctx を送る
	gate    chan struct{}        // 1 つ送るごとに、止まっている取得が 1 件進む
	result  func(n int) (core.UpstreamPullRequestChecks, error)
}

func newGatedSource(result func(n int) (core.UpstreamPullRequestChecks, error)) *gatedSource {
	return &gatedSource{started: make(chan context.Context, 64), gate: make(chan struct{}, 64), result: result}
}

func (g *gatedSource) GetPullRequestChecks(ctx context.Context, _ string, _ int) (core.UpstreamPullRequestChecks, error) {
	g.mu.Lock()
	g.calls++
	n := g.calls
	g.mu.Unlock()
	g.started <- ctx
	select {
	case <-g.gate:
	case <-ctx.Done():
		return core.UpstreamPullRequestChecks{}, ctx.Err()
	}
	return g.result(n)
}

func (g *gatedSource) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// pendingPR は adapter が返す形（core.UpstreamPullRequestChecks）の、完了していないチェックを持つ PR。
// internal/adapters/github の GetPullRequestChecks と同じく、check run は Status が入り、Conclusion は完了後だけ入る。
func pendingPR() core.UpstreamPullRequestChecks {
	return core.UpstreamPullRequestChecks{
		URL: "https://github.com/o/r/pull/1", State: "open", Base: "develop", HeadSHA: "abc1",
		Checks: []core.UpstreamCheck{
			{ID: 1, Name: "build", Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "lint", Status: "in_progress"},
		},
	}
}

func donePR() core.UpstreamPullRequestChecks {
	p := pendingPR()
	p.Checks = []core.UpstreamCheck{
		{ID: 1, Name: "build", Status: "completed", Conclusion: "success"},
		{ID: 2, Name: "lint", Status: "completed", Conclusion: "success"},
	}
	return p
}

type cacheFixture struct {
	s      *Server
	port   int
	src    *gatedSource
	signal <-chan string
	done   chan struct{}
	mu     sync.Mutex
	now    time.Time
}

// newCacheFixture は検証中の課題（o/r の PR #1）を持つワークスペース "w" と、取得を止められる口を差した server を作る。
func newCacheFixture(t *testing.T, result func(n int) (core.UpstreamPullRequestChecks, error)) *cacheFixture {
	t.Helper()
	ws := verifyingWorkspace(t)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	f := &cacheFixture{s: s, port: port, src: newGatedSource(result), done: make(chan struct{}, 64), now: time.Unix(1000, 0)}
	s.checks.now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	s.checks.newSource = func() core.UpstreamCheckSource { return f.src }
	s.checks.onComplete = func() { f.done <- struct{}{} }
	ch, unsubscribe := s.hub.subscribe()
	t.Cleanup(unsubscribe)
	f.signal = ch
	return f
}

func (f *cacheFixture) advance(d time.Duration) { f.mu.Lock(); f.now = f.now.Add(d); f.mu.Unlock() }

// marks は GET …/status の waiting_external の件数（印の数）。
func (f *cacheFixture) marks(t *testing.T) int {
	t.Helper()
	code, body := statusRequest(t, f.port, "w")
	if code != 200 {
		t.Fatalf("status = %d %s", code, body)
	}
	return waitingExternalCount(t, body)
}

func (f *cacheFixture) listMarks(t *testing.T) int {
	t.Helper()
	code, body := getPath(t, f.port, "/api/v1/workspaces/w/challenges", "127.0.0.1:"+strconv.Itoa(f.port), "")
	if code != 200 {
		t.Fatalf("challenges = %d %s", code, body)
	}
	return strings.Count(body, "waiting_ci")
}

func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("待っているものが来ない: %s", what)
		panic("unreachable")
	}
}

func noRecv[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("来てはいけないものが来た: %s", what)
	default:
	}
}

func okResult(pr core.UpstreamPullRequestChecks) func(int) (core.UpstreamPullRequestChecks, error) {
	return func(int) (core.UpstreamPullRequestChecks, error) { return pr, nil }
}

// 完了条件 1: 取得を止めたまま一覧と状況が返る。結果が無ければ印なし、60 秒を過ぎた結果があればその印が出る。
func TestCheckCache_ReturnsWithoutWaitingForGitHub(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))

	if got := f.marks(t); got != 0 {
		t.Errorf("結果が無いとき status の印 = %d, want 0", got)
	}
	recv(t, f.src.started, "取得の開始")
	if got := f.listMarks(t); got != 0 { // 取得は止まったまま
		t.Errorf("結果が無いとき一覧の印 = %d, want 0", got)
	}

	f.src.gate <- struct{}{}
	recv(t, f.done, "取得の終わり")
	if got := f.marks(t); got != 1 {
		t.Fatalf("結果を得た後の status の印 = %d, want 1", got)
	}

	f.advance(defaultCheckTTL + time.Second) // 60 秒を過ぎた結果
	if got := f.marks(t); got != 1 {
		t.Errorf("過ぎた結果の status の印 = %d, want 1（次の返事までは使う）", got)
	}
	recv(t, f.src.started, "取り直しの開始") // 取得は止めたまま
	if got := f.listMarks(t); got != 1 {
		t.Errorf("過ぎた結果の一覧の印 = %d, want 1", got)
	}
}

// 完了条件 2・5: 止めた取得を進めると合図が 1 回出て、次の状況に新しい印が出る（adapter が返す形で、付く・消える）。
// 前と同じ中身の返事では合図が出ない。
func TestCheckCache_SignalsOnlyWhenResultChanges(t *testing.T) {
	results := []core.UpstreamPullRequestChecks{pendingPR(), pendingPR(), donePR()}
	f := newCacheFixture(t, func(n int) (core.UpstreamPullRequestChecks, error) { return results[n-1], nil })

	f.marks(t)
	recv(t, f.src.started, "1 回目の開始")
	noRecv(t, f.signal, "取得が終わる前の合図")
	f.src.gate <- struct{}{}
	if name := recv(t, f.signal, "初めて得た結果の合図"); name != "w" {
		t.Errorf("合図のワークスペース = %q, want w", name)
	}
	recv(t, f.done, "1 回目の終わり")
	noRecv(t, f.signal, "合図は 1 回だけ")
	if got := f.marks(t); got != 1 {
		t.Fatalf("印 = %d, want 1（CI の結果待ち）", got)
	}

	f.advance(defaultCheckTTL + time.Second)
	f.marks(t) // 取り直しを始めさせる（前と同じ中身が返る）
	recv(t, f.src.started, "2 回目の開始")
	f.src.gate <- struct{}{}
	recv(t, f.done, "2 回目の終わり")
	noRecv(t, f.signal, "同じ中身では合図を出さない")

	f.advance(defaultCheckTTL + time.Second)
	f.marks(t)
	recv(t, f.src.started, "3 回目の開始")
	f.src.gate <- struct{}{}
	recv(t, f.signal, "中身が変わったときの合図")
	recv(t, f.done, "3 回目の終わり")
	if got := f.marks(t); got != 0 {
		t.Errorf("チェックが完了した後の印 = %d, want 0", got)
	}
}

// 完了条件 3: 取得を止めている間に何回読んでも、同じ PR への問い合わせは 1 つ。60 秒の内は聞き直さない。失敗も同じ。
func TestCheckCache_OneQueryPerPRWithinTTL(t *testing.T) {
	for name, result := range map[string]func(int) (core.UpstreamPullRequestChecks, error){
		"success": okResult(pendingPR()),
		"failure": func(int) (core.UpstreamPullRequestChecks, error) {
			return core.UpstreamPullRequestChecks{}, errors.New("gh failed")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCacheFixture(t, result)
			for i := 0; i < 5; i++ {
				f.marks(t)
				f.listMarks(t)
			}
			recv(t, f.src.started, "取得の開始")
			if got := f.src.callCount(); got != 1 {
				t.Fatalf("止めている間の問い合わせ = %d, want 1", got)
			}
			f.src.gate <- struct{}{}
			recv(t, f.done, "取得の終わり")
			f.advance(defaultCheckTTL - time.Second)
			for i := 0; i < 5; i++ {
				f.marks(t)
			}
			if got := f.src.callCount(); got != 1 {
				t.Errorf("60 秒の内の問い合わせ = %d, want 1", got)
			}
		})
	}
}

// 完了条件 4: 一覧・状況の要求を取り消しても裏の問い合わせは続き、サーバを終えると止まる。
func TestCheckCache_BackgroundQuerySurvivesRequestCancelAndStopsOnClose(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))
	reqCtx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(reqCtx, "GET", "http://127.0.0.1:"+strconv.Itoa(f.port)+"/api/v1/workspaces/w/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
	cancel()
	ctx := recv(t, f.src.started, "取得の開始")
	if ctx.Err() != nil {
		t.Fatalf("要求を取り消したら裏の問い合わせまで止まった: %v", ctx.Err())
	}
	f.src.gate <- struct{}{}
	recv(t, f.done, "取り消した後も問い合わせが終わる")
	if got := f.marks(t); got != 1 {
		t.Errorf("結果が保持されていない: 印 = %d", got)
	}

	f.advance(defaultCheckTTL + time.Second)
	f.marks(t)
	ctx = recv(t, f.src.started, "取り直しの開始")
	f.s.checks.close() // サーバが終わるとき
	if ctx.Err() == nil {
		t.Errorf("close の後も裏の問い合わせが止まっていない")
	}
}

// 完了条件 4: 課題の詳細が裏の問い合わせと重なっても、同じ PR への問い合わせは増えない。
// 詳細は裏の結果を待ち、取り消されたら待つのだけをやめる（問い合わせは続く）。
func TestCheckCache_DetailJoinsBackgroundQuery(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))
	f.marks(t) // 裏の問い合わせを始める
	recv(t, f.src.started, "取得の開始")

	detail := func(ctx context.Context) (int, error) {
		src := f.s.checks.request("w")
		prs, err := src.GetPullRequestChecks(ctx, "o/r", 1)
		_ = prs
		return len(prs.Checks), err
	}
	got := make(chan error, 1)
	go func() { _, err := detail(context.Background()); got <- err }()
	cctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan error, 1)
	go func() { _, err := detail(cctx); cancelled <- err }()
	cancel()
	if err := recv(t, cancelled, "取り消した詳細"); !errors.Is(err, context.Canceled) {
		t.Errorf("取り消した詳細の結果 = %v, want context.Canceled", err)
	}
	noRecv(t, got, "裏の問い合わせが終わる前の詳細")
	f.src.gate <- struct{}{}
	if err := recv(t, got, "裏の結果を待った詳細"); err != nil {
		t.Errorf("詳細 = %v", err)
	}
	if n := f.src.callCount(); n != 1 {
		t.Errorf("問い合わせ = %d, want 1（重ねない）", n)
	}
}

// 完了条件 4: 詳細が自分で聞いている間に取り消されたら、問い合わせも止めて保持しない。
func TestCheckCache_DetailOwnQueryCancelledIsNotKept(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := f.s.checks.request("w").GetPullRequestChecks(ctx, "o/r", 1)
		errc <- err
	}()
	recv(t, f.src.started, "詳細の問い合わせの開始")
	cancel()
	if err := recv(t, errc, "取り消された詳細"); err == nil {
		t.Fatal("取り消されたのに成功した")
	}
	// 失敗として保持されていれば、次の読み取りは問い合わせを始めない。
	f.marks(t)
	recv(t, f.src.started, "保持されていないので、次の読み取りが裏で聞く")
	if n := f.src.callCount(); n != 2 {
		t.Errorf("問い合わせ = %d, want 2", n)
	}
}

// 完了条件 6: 使われなくなった PR の項目が残り続けない。
func TestCheckCache_UnusedEntriesAreDropped(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))
	f.marks(t)
	recv(t, f.src.started, "取得の開始")
	f.src.gate <- struct{}{}
	recv(t, f.done, "取得の終わり")

	c := f.s.checks
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n != 1 {
		t.Fatalf("項目 = %d, want 1", n)
	}
	f.advance(defaultCheckTTL*checkIdleFactor + time.Second)
	// 別の PR が読まれたときに、使われなくなった項目を片付ける。
	_, _ = c.background("w").GetPullRequestChecks(context.Background(), "o/r", 2)
	recv(t, f.src.started, "別の PR の取得の開始")
	c.mu.Lock()
	_, kept := c.entries[checkKey{"o/r", 1}]
	c.mu.Unlock()
	if kept {
		t.Errorf("使われなくなった PR の項目が残っている")
	}
}

// 完了条件 5: 実際の adapter（偽の gh）が返す形で、印が付き、チェックが完了すると消える。
func TestCheckCache_AdapterShapeMarkAppearsAndDisappears(t *testing.T) {
	ws := verifyingWorkspace(t)
	pending, _ := writeFakeGH(t, ghRoutesPending())
	doneRoutes := ghRoutesPending()
	for k := range doneRoutes {
		if strings.Contains(k, "check-runs") {
			doneRoutes[k] = `{"total_count":1,"check_runs":[{"name":"build","status":"completed","conclusion":"success"}]}`
		}
	}
	completed, _ := writeFakeGH(t, doneRoutes)
	withGHOnPATH(t, pending)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	var mu sync.Mutex
	now := time.Unix(1000, 0)
	s.checks.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	done := checksCompletions(s)
	sig, unsub := s.hub.subscribe()
	defer unsub()

	statusRequest(t, port, "w")
	awaitCompletion(t, done)
	recv(t, sig, "印が付くときの合図")
	if _, body := statusRequest(t, port, "w"); waitingExternalCount(t, body) != 1 {
		t.Fatalf("印が付かない: %s", body)
	}
	if n := strings.Count(listBody(t, port), "waiting_ci"); n != 1 {
		t.Fatalf("一覧に印が付かない: %d", n)
	}

	withGHOnPATH(t, completed)
	mu.Lock()
	now = now.Add(defaultCheckTTL + time.Second)
	mu.Unlock()
	statusRequest(t, port, "w")
	awaitCompletion(t, done)
	recv(t, sig, "印が消えるときの合図")
	if _, body := statusRequest(t, port, "w"); waitingExternalCount(t, body) != 0 {
		t.Errorf("印が消えない: %s", body)
	}
	if n := strings.Count(listBody(t, port), "waiting_ci"); n != 0 {
		t.Errorf("一覧の印が消えない: %d", n)
	}
}

func listBody(t *testing.T, port int) string {
	t.Helper()
	code, body := getPath(t, port, "/api/v1/workspaces/w/challenges", "127.0.0.1:"+strconv.Itoa(port), "")
	if code != 200 {
		t.Fatalf("challenges = %d %s", code, body)
	}
	return body
}

// gh を組み立てられなくなったら、保持した結果があっても印を付けずに返す。
func TestCheckCache_UnavailableGHDropsMarks(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))
	f.marks(t)
	recv(t, f.src.started, "取得の開始")
	f.src.gate <- struct{}{}
	recv(t, f.done, "取得の終わり")
	if got := f.marks(t); got != 1 {
		t.Fatalf("印 = %d, want 1", got)
	}
	f.s.checks.newSource = func() core.UpstreamCheckSource { return unavailableCheckSource{err: errors.New("no gh")} }
	if got := f.marks(t); got != 0 {
		t.Errorf("gh が無いときの status の印 = %d, want 0", got)
	}
	if got := f.listMarks(t); got != 0 {
		t.Errorf("gh が無いときの一覧の印 = %d, want 0", got)
	}
}

// 詳細が始めた問い合わせが取り消されたら、待っていた画面へ合図し、次の読み取りが裏で聞き直す。
func TestCheckCache_DetailCancelSignalsAndBackgroundRestarts(t *testing.T) {
	f := newCacheFixture(t, okResult(pendingPR()))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := f.s.checks.request("w").GetPullRequestChecks(ctx, "o/r", 1)
		errc <- err
	}()
	recv(t, f.src.started, "詳細の問い合わせの開始")
	f.marks(t) // 詳細の問い合わせの最中に合流する（始めない）
	cancel()
	_ = recv(t, errc, "取り消された詳細")
	if name := recv(t, f.signal, "取り消しの合図"); name != "w" {
		t.Errorf("合図 = %q", name)
	}
	f.marks(t)
	recv(t, f.src.started, "裏の問い合わせが始め直される")
}
