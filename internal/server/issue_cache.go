package server

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// defaultIssueListTTL は取り込めるものを出すために読んだ上流の Issue の一覧（と、self_assignees の解決に使う
// ログイン名）を保持する時間（flywheel#1471）。画面の行き来・ワークスペースの切り替えで同じ一覧を読み直さない
// 程度に短くする。期限内でも、画面の「読み直す」（問い合わせの refresh=true）は保持を使わずに読む。
const defaultIssueListTTL = 2 * time.Minute

// issueCache は状況の API の取り込めるもの（表示）のためだけに、上流の取得の結果を保持する。
// 鍵は gh の認証の印（AuthIdentity）とリポジトリで、別のアカウント・リポジトリの結果を使わない。
// 保持するのは成功した結果だけで、失敗は保持しない（次の問い合わせで読み直し、失敗はそのまま error に出る）。
// 「読み直す」の取得が失敗したら、それまでの保持も捨てる。
// 同じ鍵の取得が走っている間に来た問い合わせは、その取得の結果を待って使う（重ねて gh を起動しない）。
// 取り込みの口（POST …/ingest）とサイクルの取り込みはこの保持を通らず、要求ごとに上流を読む。
type issueCache struct {
	lists  *ttlFlight[[]core.UpstreamIssue]
	logins *ttlFlight[string]
}

func newIssueCache(ttl time.Duration) *issueCache {
	return &issueCache{lists: newTTLFlight[[]core.UpstreamIssue](ttl), logins: newTTLFlight[string](ttl)}
}

// authIdentifier は gh の認証の印を返す口（internal/adapters/github の Client が満たす）。
type authIdentifier interface {
	AuthIdentity(ctx context.Context) (string, error)
}

// source は src をこの保持越しに読む口を返す。認証の印を読めないとき（gh が認証されていない等）は、
// どのアカウントの結果か区別できないので保持を使わず src をそのまま返す。refresh なら保持を読まずに
// 上流を読み、その結果で保持を置き換える。
func (c *issueCache) source(ctx context.Context, src core.UpstreamIssueSource, refresh bool) core.UpstreamIssueSource {
	ai, ok := src.(authIdentifier)
	if !ok {
		return src
	}
	id, err := ai.AuthIdentity(ctx)
	if err != nil || id == "" {
		return src
	}
	return cachedIssues{cache: c, src: src, identity: id, refresh: refresh}
}

type cachedIssues struct {
	cache    *issueCache
	src      core.UpstreamIssueSource
	identity string
	refresh  bool
}

func (ci cachedIssues) ListOpenIssues(ctx context.Context, repo string) ([]core.UpstreamIssue, error) {
	key := ci.identity + "\x00" + strings.ToLower(repo)
	issues, err := ci.cache.lists.get(ctx, key, ci.refresh, func(ctx context.Context) ([]core.UpstreamIssue, error) {
		return ci.src.ListOpenIssues(ctx, repo)
	})
	// 呼び出し側が並びを変えても保持に響かないよう、外側の並びは写して返す（要素は読むだけ）。
	return slices.Clone(issues), err
}

// GetIssue は保持しない（取り込めるものの判定は使わない。使う口があっても常に上流を読む）。
func (ci cachedIssues) GetIssue(ctx context.Context, repo string, number int) (core.UpstreamIssue, error) {
	return ci.src.GetIssue(ctx, repo, number)
}

func (ci cachedIssues) CurrentLogin(ctx context.Context) (string, error) {
	return ci.cache.logins.get(ctx, ci.identity, ci.refresh, ci.src.CurrentLogin)
}

// ttlFlight は鍵ごとに、取得した値を ttl だけ保持し、同じ鍵の同時の取得を 1 回にまとめる。
type ttlFlight[V any] struct {
	ttl time.Duration
	now func() time.Time

	mu      sync.Mutex
	entries map[string]ttlEntry[V]
	calls   map[string]*flightCall[V]

	onJoin func() // 試験用: 走っている取得に相乗りしたときに呼ぶ（本番は nil）
}

type ttlEntry[V any] struct {
	at time.Time // 取得を始めた時刻（値はこの時刻より新しくない）
	v  V
}

type flightCall[V any] struct {
	done chan struct{}
	v    V
	err  error
}

func newTTLFlight[V any](ttl time.Duration) *ttlFlight[V] {
	return &ttlFlight[V]{ttl: ttl, now: time.Now, entries: map[string]ttlEntry[V]{}, calls: map[string]*flightCall[V]{}}
}

// get は key の値を返す。refresh でなく期限内の値があればそれを返す。無ければ（refresh なら常に）取得する。
// 同じ鍵の取得がすでに走っていれば、それに相乗りする（refresh でも相乗りする。走っている取得は保持より新しい）。
// 取得は要求の取り消しから切り離して走らせ（相乗りした他の要求のため）、この要求が取り消されたら待つのをやめる。
func (g *ttlFlight[V]) get(ctx context.Context, key string, refresh bool, fetch func(context.Context) (V, error)) (V, error) {
	g.mu.Lock()
	if !refresh {
		if e, ok := g.entries[key]; ok && g.now().Sub(e.at) < g.ttl {
			g.mu.Unlock()
			return e.v, nil
		}
	}
	c, ok := g.calls[key]
	if !ok {
		c = &flightCall[V]{done: make(chan struct{})}
		g.calls[key] = c
		go g.run(context.WithoutCancel(ctx), key, c, g.now(), fetch)
	} else if g.onJoin != nil {
		g.onJoin()
	}
	g.mu.Unlock()
	select {
	case <-c.done:
		return c.v, c.err
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}

func (g *ttlFlight[V]) run(ctx context.Context, key string, c *flightCall[V], started time.Time, fetch func(context.Context) (V, error)) {
	v, err := fetch(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.calls, key)
	now := g.now()
	for k, e := range g.entries { // 期限切れを掃除する（再び要求されない鍵が残り続けないように）
		if now.Sub(e.at) >= g.ttl {
			delete(g.entries, k)
		}
	}
	if err == nil {
		g.entries[key] = ttlEntry[V]{at: started, v: v}
	} else {
		// 読み直しに失敗したら、前に保持した値も捨てる（失敗を見た後に、古い値を新しいものとして出さない）。
		delete(g.entries, key)
	}
	c.v, c.err = v, err
	close(c.done)
}
