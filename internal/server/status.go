package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// defaultCheckTTL は PR ごとのチェックの取得結果（成功・失敗とも）を保持する時間。
const defaultCheckTTL = 60 * time.Second

// checkIdleFactor は、要求されなくなった PR の項目を捨てるまでの長さ（ttl の倍数）。
const checkIdleFactor = 10

// errCheckPending は、まだ結果を持たない PR を一覧・状況が読んだときに返す（取得に失敗したときと同じく印を付けない）。
var errCheckPending = errors.New("PR のチェックの結果をまだ持っていません")

// checkCache は PR ごとのチェックの取得結果を持つ。持つのはこれだけで、waiting_external の候補は要求ごとに
// core が導き直す。一覧と状況は持っている結果ですぐ返し（60 秒を過ぎた結果も次の返事までは使う）、
// 持っていない・過ぎた PR は裏で聞く（PR ごとに ttl に 1 回まで、同じ PR への問い合わせは同時に 1 つ）。
// 結果が初めて得られたとき・前と変わったときだけ、その PR を待っていたワークスペースへ合図を出す。
type checkCache struct {
	ttl time.Duration
	now func() time.Time
	// publish はワークスペースの名前で変化の合図を出す（Server が hub の publish を入れる。nil なら出さない）。
	publish func(name string)
	// onComplete は問い合わせが 1 件終わるたびに（合図の後で）呼ばれる。試験が待ち合わせに使う。
	onComplete func()

	// newSource は要求ごとの取得の口（既定は gh。組み立てられなければ unavailableCheckSource）。
	newSource func() core.UpstreamCheckSource

	baseCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	entries map[checkKey]*checkEntry
}

type checkKey struct {
	repo   string
	number int
}

type checkEntry struct {
	has      bool // 結果（成功か失敗）を持っている
	at       time.Time
	checks   core.UpstreamPullRequestChecks
	err      error
	flight   *checkFlight        // 問い合わせの最中なら非 nil
	waiters  map[string]struct{} // 結果を待っているワークスペース
	lastUsed time.Time
}

// checkFlight は 1 つの PR への問い合わせ 1 件。終わると done が閉じる。
type checkFlight struct{ done chan struct{} }

func newCheckCache(ttl time.Duration) *checkCache {
	ctx, cancel := context.WithCancel(context.Background())
	return &checkCache{ttl: ttl, now: time.Now, newSource: newGitHubSource, baseCtx: ctx, cancel: cancel, entries: map[checkKey]*checkEntry{}}
}

// close は裏の問い合わせを止め、終わりを待つ。以後は問い合わせを始めない。
func (c *checkCache) close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

// entry は key の項目を返す（無ければ作る）。c.mu を持って呼ぶ。
func (c *checkCache) entry(key checkKey, ws string) *checkEntry {
	now := c.now()
	for k, e := range c.entries { // 使われなくなった項目を捨てる
		if e.flight == nil && now.Sub(e.lastUsed) >= c.ttl*checkIdleFactor {
			delete(c.entries, k)
		}
	}
	e, ok := c.entries[key]
	if !ok {
		e = &checkEntry{waiters: map[string]struct{}{}}
		c.entries[key] = e
	}
	e.lastUsed = now
	e.waiters[ws] = struct{}{}
	return e
}

func (e *checkEntry) fresh(now time.Time, ttl time.Duration) bool {
	return e.has && now.Sub(e.at) < ttl
}

// usableSource は取得の口を作る。組み立てられなければ nil。
func (c *checkCache) usableSource() core.UpstreamCheckSource {
	src := c.newSource()
	if _, failed := src.(unavailableCheckSource); failed {
		return nil
	}
	return src
}

// prefetch は候補のすべての PR の取得を、先頭の結果を待たずに始める（一覧・状況用）。
func (c *checkCache) prefetch(ws string, cands []core.WaitingExternalCandidate) {
	src := c.background(ws)
	for _, cand := range cands {
		for _, pr := range cand.PullRequests() {
			_, _ = src.GetPullRequestChecks(context.Background(), pr.Repo, pr.Number)
		}
	}
}

// background は ws のための、持っている結果ですぐ返す取得の口を返す（一覧・状況用）。
func (c *checkCache) background(ws string) core.UpstreamCheckSource {
	return backgroundChecks{c: c, ws: ws}
}

// request は ws のための、返事を待つ取得の口を返す（課題の詳細用）。
func (c *checkCache) request(ws string) core.UpstreamCheckSource {
	return requestChecks{c: c, ws: ws}
}

type backgroundChecks struct {
	c  *checkCache
	ws string
}

func (b backgroundChecks) GetPullRequestChecks(_ context.Context, repo string, number int) (core.UpstreamPullRequestChecks, error) {
	c := b.c
	key := checkKey{repo, number}
	src := c.usableSource()
	if src == nil { // gh を組み立てられないときは、保持した結果も使わず、印を付けずに返す（保持しない）
		return core.UpstreamPullRequestChecks{}, errCheckPending
	}
	c.mu.Lock()
	e := c.entry(key, b.ws)
	need := e.flight == nil && !c.closed && (!e.has || !e.fresh(c.now(), c.ttl))
	if need {
		f := &checkFlight{done: make(chan struct{})}
		e.flight = f
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			checks, err := src.GetPullRequestChecks(c.baseCtx, repo, number)
			c.complete(key, f, checks, err, c.baseCtx.Err() == nil)
		}()
	}
	has, checks, err := e.has, e.checks, e.err
	c.mu.Unlock()
	if !has {
		return core.UpstreamPullRequestChecks{}, errCheckPending
	}
	return checks, err
}

type requestChecks struct {
	c  *checkCache
	ws string
}

func (r requestChecks) GetPullRequestChecks(ctx context.Context, repo string, number int) (core.UpstreamPullRequestChecks, error) {
	c := r.c
	key := checkKey{repo, number}
	for {
		if c.usableSource() == nil {
			return core.UpstreamPullRequestChecks{}, errCheckPending
		}
		c.mu.Lock()
		e := c.entry(key, r.ws)
		if e.fresh(c.now(), c.ttl) {
			checks, err := e.checks, e.err
			c.mu.Unlock()
			return checks, err
		}
		if f := e.flight; f != nil { // 同じ PR を聞いている最中なら、その結果を待つ（待つのだけをやめられる）
			c.mu.Unlock()
			select {
			case <-f.done:
				continue
			case <-ctx.Done():
				return core.UpstreamPullRequestChecks{}, ctx.Err()
			}
		}
		src := c.usableSource()
		if src == nil || c.closed {
			c.mu.Unlock()
			return core.UpstreamPullRequestChecks{}, errCheckPending
		}
		f := &checkFlight{done: make(chan struct{})}
		e.flight = f
		c.mu.Unlock()
		checks, err := src.GetPullRequestChecks(ctx, repo, number)
		c.complete(key, f, checks, err, ctx.Err() == nil)
		return checks, err // 取り消しによる失敗は complete が保持しない
	}
}

// complete は問い合わせ f の終わりを記録する。store が偽（取り消された）なら結果を保持しない。
// 結果が初めて得られた（成功した）か、前と変わったときは、待っていたワークスペースへ合図を出す。
func (c *checkCache) complete(key checkKey, f *checkFlight, checks core.UpstreamPullRequestChecks, err error, store bool) {
	var notify []string
	c.mu.Lock()
	e := c.entries[key]
	if e != nil && e.flight == f {
		e.flight = nil
		if !store && c.baseCtx.Err() == nil {
			// 詳細の取り消しで止まった問い合わせに、一覧・状況が合流していたかもしれない。待っていた画面へ合図し、
			// 読み直しの中で裏の問い合わせを始め直させる。
			for ws := range e.waiters {
				notify = append(notify, ws)
			}
			e.waiters = map[string]struct{}{}
		}
		if store {
			prevOK := e.has && e.err == nil
			changed := false
			if err == nil {
				changed = !prevOK || !reflect.DeepEqual(e.checks, checks)
			} else {
				changed = prevOK
			}
			e.has, e.at, e.checks, e.err = true, c.now(), checks, err
			if err != nil {
				e.checks = core.UpstreamPullRequestChecks{}
			}
			if changed {
				for ws := range e.waiters {
					notify = append(notify, ws)
				}
				e.waiters = map[string]struct{}{}
			}
		}
	}
	close(f.done)
	c.mu.Unlock()
	if c.publish != nil {
		sort.Strings(notify)
		for _, ws := range notify {
			c.publish(ws)
		}
	}
	if c.onComplete != nil {
		c.onComplete()
	}
}

// newGitHubIssueSource は要求ごとに gh を探して、上流の Issue を読む口を作る。組み立てに失敗したら
// そのエラーを返す（呼び出し元が ingestable の error に入れる）。
func newGitHubIssueSource() (core.UpstreamIssueSource, error) {
	client, err := github.New(github.Options{})
	if err != nil {
		return nil, err
	}
	return client, nil
}

// unavailableCheckSource は gh を組み立てられないときの、取得を常に失敗させる口
// （CLI の newCheckSource と同じ）。
type unavailableCheckSource struct{ err error }

func (u unavailableCheckSource) GetPullRequestChecks(context.Context, string, int) (core.UpstreamPullRequestChecks, error) {
	return core.UpstreamPullRequestChecks{}, fmt.Errorf("上流を取得できません: %w", u.err)
}

// newGitHubSource は要求ごとに gh を探して取得の口を作る。組み立てに失敗（ErrGHNotFound を含む）
// してもエラーにはせず、取得を常に失敗させる口を返す。
func newGitHubSource() core.UpstreamCheckSource {
	client, err := github.New(github.Options{})
	if err != nil {
		return unavailableCheckSource{err: err}
	}
	return client
}

// statusHandler は GET /api/v1/workspaces/{name}/status。本文は
// `flywheel status --json` と同じ形（internal/view の型）。ingestable は問い合わせに `ingestable=true` が
// 付いたときだけ上流を読んで返し、無いときは null（上流の Issue の一覧を読まない）。上流の一覧は issues で
// 短時間保持し（flywheel#1471）、`refresh=true` が付いたら保持を使わずに読み直す。取り込めるものの判定
// （課題になっている・子の記録）は保持した一覧に対して毎回ストアから読み直して行う。
func statusHandler(fleet *Fleet, checks *checkCache, issues *issueCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		q := r.URL.Query()
		var ing *ingestableRead
		if q.Get("ingestable") == "true" {
			ing = &ingestableRead{cache: issues, refresh: q.Get("refresh") == "true"}
		}
		ov, err := statusOverview(r.Context(), fleet, r.PathValue("name"), checks, ing)
		if err != nil {
			var le *LookupError
			if errors.As(err, &le) {
				writeError(w, le.Status, le.Code, le.Message)
				return
			}
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromOverviewForScreen(ov))
	}
}

// statusOverview は status の Overview を返す。ストアの読み取りの借りを持つのは、ストアを読む間
// （基本の Overview と waiting_external の候補の導出）だけで、gh によるチェックの取得は借りを
// 返した後に行う（遅い gh が、ストアの状態更新の Lock を待たせないように）。
// ingestableRead は状況の API で取り込めるものを読むときの指定（nil なら読まない）。
type ingestableRead struct {
	cache   *issueCache
	refresh bool // 保持を使わずに上流を読み直す（画面の「読み直す」）
}

func statusOverview(ctx context.Context, fleet *Fleet, name string, checks *checkCache, ing *ingestableRead) (*core.Overview, error) {
	withIngestable := ing != nil
	st, release, le := fleet.Acquire(ctx, name)
	if le != nil {
		return nil, le
	}
	var ingState *core.IngestableState
	var ingSources []core.SourceEntry
	ov, cands, err := func() (*core.Overview, []core.WaitingExternalCandidate, error) {
		defer release()
		// status は CLI と同じ宣言の検査をし、不備なら config_invalid で終わる。
		agent, err := core.CheckDeclarations(st.Workspace())
		if err != nil {
			return nil, nil, err
		}
		ov, err := baseOverview(ctx, st)
		if err != nil {
			return nil, nil, err
		}
		if ov.CycleWork, err = st.CountCycleWorkInWorkspace(ctx, agent); err != nil {
			return nil, nil, err
		}
		if withIngestable {
			// 取り込めるものの判定に要るストアの記録は、借りている間に読む（上流は借りを返した後に読む）。
			switch decl, err := core.LoadSourcesDeclaration(st.Workspace()); {
			case err == nil:
				ingSources = decl.Sources
			case errors.Is(err, core.ErrConfigNotFound):
			default:
				return nil, nil, err
			}
			if ingState, err = st.ReadIngestableState(ctx); err != nil {
				return nil, nil, err
			}
		}
		cands, err := st.WaitingExternalCandidates(ctx)
		return ov, cands, err
	}()
	if err != nil {
		return nil, err
	}
	if withIngestable {
		ov.Ingestable = &core.Ingestable{Items: []core.IngestableItem{}}
		if len(ingSources) > 0 {
			if src, serr := newGitHubIssueSource(); serr != nil {
				ov.Ingestable = core.IngestableUnavailable(serr)
			} else {
				ov.Ingestable = core.ResolveIngestable(ctx, ingState, ingSources, ing.cache.source(ctx, src, ing.refresh))
			}
		}
	}
	checks.prefetch(name, cands)
	ov.WaitingExternal = core.ResolveWaitingExternal(ctx, cands, checks.background(name))
	// 動いているバイナリのコミット（`flywheel status --json` と同じ値。Issue #593）。読めなければ空のまま
	// で、view が "unknown" にする。
	if v, err := core.ReadVersion(); err == nil {
		ov.BinaryCommit = v.CommitLabel()
	}
	return ov, nil
}
