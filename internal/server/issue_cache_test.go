package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

const issueListRoute = "repos/o/r/issues?state=open&per_page=100&page=1"

// cachedUpstream は gh auth token が token を返し、o/r の一覧が listBody の偽の gh を PATH に置き、その場所を返す。
func cachedUpstream(t *testing.T, token, listBody string) string {
	t.Helper()
	routes := map[string]string{"auth token": token}
	if listBody != "" {
		routes[issueListRoute] = listBody
	}
	dir, _ := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	return dir
}

// listCalls は偽の gh が Issue の一覧を読まれた回数。
func listCalls(t *testing.T, dir string) int {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	return strings.Count(string(b), "issues?state=open")
}

type ingestableBody struct {
	Ingestable struct {
		Items []struct {
			ExternalKey string `json:"external_key"`
		} `json:"items"`
		Error *string `json:"error"`
	} `json:"ingestable"`
}

func getIngestable(t *testing.T, port int, query string) ingestableBody {
	t.Helper()
	code, body := getPath(t, port, "/api/v1/workspaces/w/status?ingestable=true"+query, "127.0.0.1:"+strconv.Itoa(port), "")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var doc ingestableBody
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func hasKey(doc ingestableBody, key string) bool {
	for _, it := range doc.Ingestable.Items {
		if it.ExternalKey == key {
			return true
		}
	}
	return false
}

// flywheel#1471: 期限内の 2 回目は上流の一覧を読まずに同じ結果を返し、refresh=true は保持を使わずに読み直す。
func TestStatusAPI_1471_IssueListIsReusedAndRefreshRereads(t *testing.T) {
	ws := ingestWorkspace(t)
	dir := cachedUpstream(t, "tok-a", ingestIssue7)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	for i := range 2 {
		if doc := getIngestable(t, port, ""); !hasKey(doc, "o/r#7") || doc.Ingestable.Error != nil {
			t.Fatalf("request %d: ingestable = %+v", i, doc.Ingestable)
		}
	}
	if n := listCalls(t, dir); n != 1 {
		t.Fatalf("list calls after 2 requests = %d, want 1", n)
	}
	if doc := getIngestable(t, port, "&refresh=true"); !hasKey(doc, "o/r#7") {
		t.Fatalf("refresh: ingestable = %+v", doc.Ingestable)
	}
	if n := listCalls(t, dir); n != 2 {
		t.Fatalf("list calls after refresh = %d, want 2", n)
	}
	// 読み直した結果が保持に入る（続く問い合わせは読まない）。
	getIngestable(t, port, "")
	if n := listCalls(t, dir); n != 2 {
		t.Fatalf("list calls after refresh and a plain request = %d, want 2", n)
	}
}

// flywheel#1471: 取り込んだ直後は、保持した一覧からでも取り込んだ Issue が候補に残らない（判定は毎回ストアから）。
// 取り込みの口そのものは保持を通らず上流を読む。
func TestStatusAPI_1471_IngestedIssueLeavesCachedList(t *testing.T) {
	ws := ingestWorkspace(t)
	dir := cachedUpstream(t, "tok-a", ingestIssue7)
	port, _ := recordingServer(t, ws, CycleLaunch{Started: true})

	if doc := getIngestable(t, port, ""); !hasKey(doc, "o/r#7") {
		t.Fatalf("before ingest: %+v", doc.Ingestable)
	}
	if code, body := apiPost(t, port, "/api/v1/workspaces/w/ingest", `{"items":["o/r#7"]}`); code != http.StatusOK {
		t.Fatalf("ingest = %d %s", code, body)
	}
	if n := listCalls(t, dir); n != 2 {
		t.Fatalf("list calls after ingest = %d, want 2 (the ingest reads upstream itself)", n)
	}
	doc := getIngestable(t, port, "")
	if hasKey(doc, "o/r#7") {
		t.Errorf("ingested issue remains ingestable: %+v", doc.Ingestable)
	}
	if n := listCalls(t, dir); n != 2 {
		t.Errorf("list calls after ingest and a plain request = %d, want 2 (cached)", n)
	}
}

// flywheel#1471: gh の認証が変わったら、前の認証で読んだ一覧を使わない。
func TestStatusAPI_1471_AuthSwitchDoesNotReuseList(t *testing.T) {
	ws := ingestWorkspace(t)
	cachedUpstream(t, "tok-a", ingestIssue7)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if doc := getIngestable(t, port, ""); !hasKey(doc, "o/r#7") {
		t.Fatalf("first: %+v", doc.Ingestable)
	}
	dirB := cachedUpstream(t, "tok-b", `[]`)
	doc := getIngestable(t, port, "")
	if hasKey(doc, "o/r#7") {
		t.Errorf("list read with another account was reused: %+v", doc.Ingestable)
	}
	if n := listCalls(t, dirB); n != 1 {
		t.Errorf("list calls with the new account = %d, want 1", n)
	}
}

// flywheel#1471: 取り込み元のリポジトリを変えたら、別のリポジトリの一覧を使わない（鍵にリポジトリを含む）。
func TestStatusAPI_1471_SourceChangeDoesNotReuseList(t *testing.T) {
	ws := ingestWorkspace(t)
	routes := map[string]string{
		"auth token":   "tok-a",
		issueListRoute: ingestIssue7,
		"repos/o/r2/issues?state=open&per_page=100&page=1": `[]`,
	}
	dir, _ := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if doc := getIngestable(t, port, ""); !hasKey(doc, "o/r#7") {
		t.Fatalf("first: %+v", doc.Ingestable)
	}
	other := strings.Replace(ingestableTestSources, `"o/r"`, `"o/r2"`, 1)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "sources.json"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	if doc := getIngestable(t, port, ""); hasKey(doc, "o/r#7") || doc.Ingestable.Error != nil {
		t.Errorf("after the source change: %+v", doc.Ingestable)
	}
}

// flywheel#1471: 認証の印を読めない（gh auth token が失敗する）ときは保持を使わず、毎回上流を読む。
func TestStatusAPI_1471_NoAuthIdentityBypassesCache(t *testing.T) {
	ws := ingestWorkspace(t)
	dir, _ := writeFakeGH(t, map[string]string{issueListRoute: ingestIssue7})
	withGHOnPATH(t, dir)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for range 2 {
		if doc := getIngestable(t, port, ""); !hasKey(doc, "o/r#7") {
			t.Fatalf("ingestable = %+v", doc.Ingestable)
		}
	}
	if n := listCalls(t, dir); n != 2 {
		t.Errorf("list calls without an auth identity = %d, want 2", n)
	}
}

// flywheel#1471: 一覧の取得の失敗は保持せず、error に出す（「取り込めるものが無い」という成功にしない）。
// 次の問い合わせは読み直し、成功すればそれを返す。
func TestStatusAPI_1471_FailureIsNotCachedAndIsReported(t *testing.T) {
	ws := ingestWorkspace(t)
	dir := cachedUpstream(t, "tok-a", "")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	doc := getIngestable(t, port, "")
	if doc.Ingestable.Error == nil || !strings.Contains(*doc.Ingestable.Error, "o/r") || len(doc.Ingestable.Items) != 0 {
		t.Fatalf("failed list = %+v, want an error naming o/r", doc.Ingestable)
	}
	if n := listCalls(t, dir); n != 1 {
		t.Fatalf("list calls = %d, want 1", n)
	}
	cachedUpstream(t, "tok-a", ingestIssue7)
	if doc := getIngestable(t, port, ""); !hasKey(doc, "o/r#7") || doc.Ingestable.Error != nil {
		t.Errorf("after the upstream recovered: %+v", doc.Ingestable)
	}
}

// ttlFlight: 期限内は取得せず、期限が切れたら取得し、失敗は保持しない。
func TestTTLFlight_ExpiryAndErrors(t *testing.T) {
	g := newTTLFlight[int](time.Minute)
	now := time.Unix(1000, 0)
	g.now = func() time.Time { return now }
	calls := 0
	fail := false
	fetch := func(context.Context) (int, error) {
		calls++
		if fail {
			return 0, errors.New("boom")
		}
		return calls, nil
	}
	ctx := context.Background()
	if v, err := g.get(ctx, "k", false, fetch); v != 1 || err != nil {
		t.Fatalf("first = %d %v", v, err)
	}
	now = now.Add(59 * time.Second)
	if v, _ := g.get(ctx, "k", false, fetch); v != 1 || calls != 1 {
		t.Fatalf("within ttl = %d (calls %d), want 1 (1)", v, calls)
	}
	now = now.Add(time.Second)
	if v, _ := g.get(ctx, "k", false, fetch); v != 2 {
		t.Fatalf("after ttl = %d, want 2", v)
	}
	if v, _ := g.get(ctx, "other", false, fetch); v != 3 {
		t.Fatalf("another key = %d, want 3", v)
	}
	fail = true
	if _, err := g.get(ctx, "k", true, fetch); err == nil {
		t.Fatal("refresh failure: want an error")
	}
	// 読み直しの失敗の後は、期限内でも前の値を返さずに読み直す。
	if _, err := g.get(ctx, "k", false, fetch); err == nil || calls != 5 {
		t.Fatalf("after a failed refresh: err = %v calls = %d, want an error and 5 calls", err, calls)
	}
	now = now.Add(2 * time.Minute)
	if _, err := g.get(ctx, "k", false, fetch); err == nil || calls != 6 {
		t.Fatalf("after expiry with a failing upstream: err = %v calls = %d, want an error and 6 calls", err, calls)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.entries) != 0 {
		t.Errorf("expired entries remain: %v", g.entries)
	}
}

// ttlFlight: 同じ鍵の同時の取得は（refresh でも）1 回にまとめ、待っている要求の取り消しは取得を止めない。
func TestTTLFlight_ConcurrentCallsShareOneFetch(t *testing.T) {
	g := newTTLFlight[string](time.Minute)
	const waiters = 5
	var joined sync.WaitGroup
	joined.Add(waiters + 1)
	g.onJoin = joined.Done
	var calls atomic.Int32
	release := make(chan struct{})
	fetch := func(ctx context.Context) (string, error) {
		calls.Add(1)
		<-release
		return "v", ctx.Err()
	}
	// 先頭の要求（取得を始める）は後で取り消す。
	cctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() { _, err := g.get(cctx, "k", false, fetch); first <- err }()
	// 先頭が取得を始めたのを、相乗りが 1 つ起きることで確かめる（これも取り消さない要求）。
	extra := make(chan string, 1)
	go func() {
		for {
			g.mu.Lock()
			_, running := g.calls["k"]
			g.mu.Unlock()
			if running {
				break
			}
			time.Sleep(time.Millisecond)
		}
		v, _ := g.get(context.Background(), "k", true, fetch)
		extra <- v
	}()
	var wg sync.WaitGroup
	results := make([]string, waiters)
	for i := range results {
		wg.Go(func() {
			for {
				g.mu.Lock()
				_, running := g.calls["k"]
				g.mu.Unlock()
				if running {
					break
				}
				time.Sleep(time.Millisecond)
			}
			v, err := g.get(context.Background(), "k", i%2 == 0, fetch)
			if err != nil {
				t.Errorf("get %d: %v", i, err)
			}
			results[i] = v
		})
	}
	joined.Wait()
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled waiter = %v, want context.Canceled", err)
	}
	close(release)
	wg.Wait()
	if v := <-extra; v != "v" {
		t.Errorf("extra = %q, want v", v)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("fetches = %d, want 1", n)
	}
	for i, v := range results {
		if v != "v" {
			t.Errorf("result %d = %q, want v", i, v)
		}
	}
}
