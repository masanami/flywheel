package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは、要らなくなった読み取りを要求の取り消しで止める振る舞い
// （docs/features/screen-refresh.md「5. 要らなくなった読み取りをやめる」）を実ストアで確かめる。
// 順番はチャネルとロックで作り、時間で判定しない。

// 一覧で課題の途中に取り消すと、残りの課題を読まない。
func TestReadCancel_ListStopsReadingRemainingChallenges(t *testing.T) {
	cs := []core.Challenge{{ID: "C-1"}, {ID: "C-2"}, {ID: "C-3"}, {ID: "C-4"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var read []string
	_, err := loadCardRunsFor(ctx, cs, func(_ context.Context, c core.Challenge) (*core.CardRuns, error) {
		read = append(read, c.ID)
		if c.ID == "C-2" {
			cancel() // 2 件目を読んでいる途中で要求が取り消された
		}
		return &core.CardRuns{}, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if want := []string{"C-1", "C-2"}; !reflect.DeepEqual(read, want) {
		t.Fatalf("read = %v, want %v (取り消しの後の課題は読まない)", read, want)
	}
}

// 要求の文脈が取り消されていれば、Statuses は残りのワークスペースの状態の確認（ストアを開く・版を読む）を始めない。
func TestReadCancel_StatusesDoNotCheckRemainingWorkspaces(t *testing.T) {
	a, b, c := browseWorkspace(t), browseWorkspace(t), browseWorkspace(t)
	s, _ := startFleetServer(t,
		core.FleetWorkspace{Name: "a", Path: a},
		core.FleetWorkspace{Name: "b", Path: b},
		core.FleetWorkspace{Name: "c", Path: c})
	s.fleet.Statuses(context.Background()) // 一度判定して ok にしておく
	for _, p := range []string{b, c} {
		dir := filepath.Join(p, ".flywheel")
		if err := os.Rename(filepath.Join(dir, "flywheel.db"), filepath.Join(dir, "moved.db")); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := s.fleet.Statuses(ctx); len(got) != 0 {
		t.Errorf("Statuses after cancel = %+v, want none checked", got)
	}
	for _, n := range []string{"b", "c"} {
		if st := s.fleet.byName[n].state; st != StateOK {
			t.Errorf("workspace %s state = %q: 取り消しの後に状態の確認を始めた", n, st)
		}
	}
	// 実際のハンドラも、取り消された要求ではストアを読まずに終わる。
	for name, h := range map[string]http.HandlerFunc{"needs-human": needsHumanHandler(s.fleet), "questions": questionsHandler(s.fleet)} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx))
		if rec.Code == http.StatusOK {
			t.Errorf("%s: cancelled request returned 200", name)
		}
	}
	for _, n := range []string{"b", "c"} {
		if st := s.fleet.byName[n].state; st != StateOK {
			t.Errorf("workspace %s state = %q after handlers", n, st)
		}
	}
}

// ワークスペースを 3 つ置き、1 つ目の読み取りが走っている間に取り消すと、2 つ目と 3 つ目を読まない
// （2 つ目と 3 つ目はストアのファイルを動かしてある。借りれば状態が変わるので、読んだかどうかが残る）。
func TestReadCancel_NeedsHumanAndQuestionsDoNotReadRemainingWorkspaces(t *testing.T) {
	type collect func(ctx context.Context, f *Fleet, st []WorkspaceStatus) error
	cases := map[string]struct {
		table string // 1 つ目の読み取りで止める表
		run   collect
	}{
		"needs-human": {"challenge", func(ctx context.Context, f *Fleet, st []WorkspaceStatus) error {
			_, err := collectNeedsHuman(ctx, f, st)
			return err
		}},
		"questions": {"hold", func(ctx context.Context, f *Fleet, st []WorkspaceStatus) error {
			_, err := collectQuestions(ctx, f, st)
			return err
		}},
	}
	for name, tc := range cases {
		run := tc.run
		t.Run(name, func(t *testing.T) {
			a, b, c := browseWorkspace(t), browseWorkspace(t), browseWorkspace(t)
			s, _ := startFleetServer(t,
				core.FleetWorkspace{Name: "a", Path: a},
				core.FleetWorkspace{Name: "b", Path: b},
				core.FleetWorkspace{Name: "c", Path: c})
			statuses := s.fleet.Statuses(context.Background())
			for _, p := range []string{b, c} {
				dir := filepath.Join(p, ".flywheel")
				if err := os.Rename(filepath.Join(dir, "flywheel.db"), filepath.Join(dir, "moved.db")); err != nil {
					t.Fatal(err)
				}
			}
			coretest.InsertHold(t, a, 1, "q", "in_progress", "2026-10-05T00:00:00.000Z", nil) // 止める表に行が無いと、1 行目で止まれない
			hook := coretest.NewSlowTable(t, a, tc.table)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- run(ctx, s.fleet, statuses) }()
			<-hook.Started // 1 つ目の読み取りが走っている
			cancel()
			hook.Release()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			for _, n := range []string{"b", "c"} {
				if got := s.fleet.byName[n].state; got != StateOK {
					t.Errorf("workspace %s state = %q: 取り消しの後に読み始めた（借りて状態を判定し直した）", n, got)
				}
			}
		})
	}
}

// 一覧・状況・あなた待ちの要求を、ストアの読み取りが走っている間に取り消すと、(1) 走っている問い合わせが止まって
// 要求が失敗で終わり、(2) ワークスペースの state は ok のまま、次の needs-human と questions の
// unreadable_workspaces にも入らず、(3) その後の要求が普通に成功する。取り消しは、要求の文脈の取り消しと、
// HTTP の接続のクライアントの側からの切断の両方で確かめる。
func TestReadCancel_RunningQueryStopsAndIsNotAWorkspaceAnomaly(t *testing.T) {
	for _, how := range []string{"context", "disconnect"} {
		for _, endpoint := range []string{"challenges", "status", "needs-human"} {
			t.Run(how+"/"+endpoint, func(t *testing.T) {
				ws := browseWorkspace(t)
				fleet := NewFleet([]core.FleetWorkspace{{Name: "w", Path: ws}})
				t.Cleanup(fleet.Close)
				checks := newCheckCache(defaultCheckTTL)
				handlers := map[string]http.HandlerFunc{
					"challenges":  challengesHandler(fleet, checks, time.Now),
					"status":      statusHandler(fleet, checks, newIssueCache(defaultIssueListTTL)),
					"needs-human": needsHumanHandler(fleet),
					"questions":   questionsHandler(fleet),
				}
				var mu sync.Mutex
				var gotCode int
				var gotCtx context.Context
				handled := make(chan struct{}, 8)
				ctxSeen := make(chan struct{}, 8)
				mux := http.NewServeMux()
				for ep, h := range handlers {
					mux.HandleFunc("/api/v1/workspaces/{name}/"+ep, h)
				}
				mux.HandleFunc("/api/v1/needs-human", handlers["needs-human"])
				mux.HandleFunc("/api/v1/questions", handlers["questions"])
				path := "/api/v1/workspaces/w/" + endpoint
				if endpoint == "needs-human" {
					path = "/api/v1/needs-human"
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					rec := &codeRecorder{ResponseWriter: w}
					mu.Lock()
					gotCtx = r.Context()
					mu.Unlock()
					go func() { <-r.Context().Done(); ctxSeen <- struct{}{} }()
					mux.ServeHTTP(rec, r)
					mu.Lock()
					gotCode = rec.code
					mu.Unlock()
					handled <- struct{}{}
				}))
				t.Cleanup(srv.Close)

				hook := coretest.NewSlowTable(t, ws, "challenge")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				clientDone := make(chan struct{})
				go func() {
					defer close(clientDone)
					if resp, err := http.DefaultClient.Do(req); err == nil {
						_ = resp.Body.Close()
					}
				}()
				<-hook.Started // ストアの読み取りが走っている
				if how == "context" {
					cancel()
				} else {
					srv.CloseClientConnections() // サーバから見て、クライアントが接続を切った
					cancel()
				}
				<-ctxSeen // サーバの要求の文脈が取り消された
				hook.Release()
				<-handled
				<-clientDone
				mu.Lock()
				code, c := gotCode, gotCtx
				mu.Unlock()
				if c.Err() == nil {
					t.Fatal("server-side request context was not cancelled")
				}
				if code == http.StatusOK {
					t.Errorf("%s: cancelled request finished with 200: 走っている問い合わせが止まっていない", endpoint)
				}

				// 取り消しはワークスペースの異常ではない。
				hook.Restore()
				for _, s := range fleet.Statuses(context.Background()) {
					if s.State != StateOK {
						t.Errorf("state = %q, want ok", s.State)
					}
				}
				for _, key := range []string{"needs-human", "questions"} {
					res, err := http.Get(srv.URL + "/api/v1/" + key)
					if err != nil {
						t.Fatal(err)
					}
					body, _ := io.ReadAll(res.Body)
					_ = res.Body.Close()
					if res.StatusCode != http.StatusOK {
						t.Fatalf("%s after cancel: %d %s", key, res.StatusCode, body)
					}
					if got := unreadableOf(t, string(body), key); len(got) != 0 {
						t.Errorf("%s unreadable_workspaces = %v, want empty", key, got)
					}
				}
				// 同じ要求が、その後は普通に成功する。
				res, err := http.Get(srv.URL + path)
				if err != nil {
					t.Fatal(err)
				}
				_ = res.Body.Close()
				if res.StatusCode != http.StatusOK {
					t.Errorf("%s after cancel = %d, want 200", endpoint, res.StatusCode)
				}
			})
		}
	}
}

// codeRecorder は書いた状態コードを覚える。
type codeRecorder struct {
	http.ResponseWriter
	code int
}

func (c *codeRecorder) WriteHeader(code int) {
	if c.code == 0 {
		c.code = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *codeRecorder) Write(b []byte) (int, error) {
	if c.code == 0 {
		c.code = http.StatusOK
	}
	return c.ResponseWriter.Write(b)
}

// 課題の詳細が PR のチェックの返事を待つ間に取り消すと、その失敗は保持されず、次の要求は聞き直して
// 「CI の結果待ち」の印を出す。取り消しは、待っていた gh の問い合わせも止める（要求が終わる）。
func TestReadCancel_DetailWaitingForChecksDoesNotCacheCancellation(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	release := filepath.Join(dir, "release")
	orig, err := os.ReadFile(filepath.Join(dir, "gh"))
	if err != nil {
		t.Fatal(err)
	}
	// release のファイルができるまで答えない gh。
	wrapped := strings.Replace(string(orig), "case ", "while [ ! -e '"+release+"' ]; do sleep 0.05; done\ncase ", 1)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(wrapped), 0o755); err != nil {
		t.Fatal(err)
	}
	withGHOnPATH(t, dir)
	s, _ := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	h := challengeHandler(s.fleet, s.checks, s.cfg)

	serve := func(ctx context.Context) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/w/challenges/C-1", nil).WithContext(ctx)
		req.SetPathValue("name", "w")
		req.SetPathValue("id", "C-1")
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}

	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		serve(ctx)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for calls() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("gh was never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel() // gh の返事を待つ間に取り消す
	select {
	case <-finished: // 待っていた問い合わせが止まり、要求が終わる（release は作っていない）
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled request did not finish while gh was still waiting")
	}
	s.checks.mu.Lock()
	for k, e := range s.checks.entries {
		if e.has || e.flight != nil {
			t.Fatalf("checkCache kept a result or a flight for %v after a cancelled request (has=%v)", k, e.has)
		}
	}
	s.checks.mu.Unlock()

	before := calls()
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	rec := serve(context.Background())
	if rec.Code != http.StatusOK {
		t.Fatalf("next request = %d %s", rec.Code, rec.Body.String())
	}
	if calls() <= before {
		t.Errorf("gh calls %d → %d: 次の要求が失敗を使い回して聞き直さなかった", before, calls())
	}
	if !strings.Contains(rec.Body.String(), "waiting_ci") {
		t.Errorf("「CI の結果待ち」の印が無い: %s", rec.Body.String())
	}
}

// 一覧・状況の読み取りが実際の処理の途中（challenge 表の 1 行目）で止まっている間も、会話の API の読み取り
// （chatGetHandler）と、対話の返事の記録の書き込みは、その終わりを待たずに終わる。確かめた後に止めを解くと、
// 一覧・状況の要求も終わる。順番はチャネルで作り、時間の上限は失敗のときに止まり続けないためだけに使う。
func TestReadsInFlightDoNotBlockChatReadOrReplyWrite(t *testing.T) {
	for _, endpoint := range []string{"challenges", "status"} {
		t.Run(endpoint, func(t *testing.T) {
			ws := browseWorkspace(t)
			fleet := NewFleet([]core.FleetWorkspace{{Name: "w", Path: ws}})
			t.Cleanup(fleet.Close)
			ctx := context.Background()

			st, release, le := fleet.Acquire(ctx, "w")
			if le != nil {
				t.Fatal(le.Message)
			}
			turn, err := st.PostChatMessageWithEngine(ctx, "こんにちは", nil, nil, "claude") // 返事の行（replying）を作っておく
			release()
			if err != nil {
				t.Fatal(err)
			}

			mux := http.NewServeMux()
			mux.HandleFunc("/api/v1/workspaces/{name}/challenges", challengesHandler(fleet, newCheckCache(defaultCheckTTL), time.Now))
			mux.HandleFunc("/api/v1/workspaces/{name}/status", statusHandler(fleet, newCheckCache(defaultCheckTTL), newIssueCache(defaultIssueListTTL)))
			mux.HandleFunc("/api/v1/workspaces/{name}/chat", chatGetHandler(fleet))
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			hook := coretest.NewSlowTable(t, ws, "challenge")
			slowDone := make(chan int, 1)
			go func() {
				res, err := http.Get(srv.URL + "/api/v1/workspaces/w/" + endpoint)
				if err != nil {
					slowDone <- -1
					return
				}
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
				slowDone <- res.StatusCode
			}()
			select {
			case <-hook.Started: // 一覧・状況の読み取りが走っていて、止まっている
			case <-time.After(30 * time.Second):
				t.Fatal("the slow read never started")
			}

			work := make(chan error, 1)
			go func() {
				res, err := http.Get(srv.URL + "/api/v1/workspaces/w/chat") // 会話の API
				if err != nil {
					work <- err
					return
				}
				_ = res.Body.Close()
				if res.StatusCode != http.StatusOK {
					work <- fmt.Errorf("chat GET = %d", res.StatusCode)
					return
				}
				st, release, le := fleet.Acquire(ctx, "w")
				if le != nil {
					work <- errors.New(le.Message)
					return
				}
				defer release()
				work <- st.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, core.ChatStateDone, nil, nil) // 返事の記録の書き込み
			}()
			select {
			case err := <-work:
				if err != nil {
					t.Fatalf("chat read / reply write while %s is blocked: %v", endpoint, err)
				}
			case <-time.After(30 * time.Second): // 失敗のときに止まり続けないための上限。成功の判定には使わない
				hook.Release()
				t.Fatalf("chat read / reply write waited for the in-flight %s read", endpoint)
			}
			select {
			case code := <-slowDone:
				t.Fatalf("%s finished (%d) before the hook was released", endpoint, code)
			default:
			}

			hook.Release()
			select {
			case code := <-slowDone:
				if code != http.StatusOK {
					t.Errorf("%s after release = %d, want 200", endpoint, code)
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("%s did not finish after release", endpoint)
			}
		})
	}
}
