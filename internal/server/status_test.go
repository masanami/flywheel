package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは GET /api/v1/workspaces/{name}/status（AC-33・34・38〜44）を、実ストア・
// 偽の gh・実際の HTTP の要求で検証する。`flywheel status --json` との一致は、
// cmd/flywheel をビルドして同じストアに対して実行して比べる（server は cli を import しない）。

var (
	cliBuildOnce sync.Once
	cliBinary    string
	cliBuildErr  error
)

func TestMain(m *testing.M) {
	// 委譲の子（flywheel 自身のリポジトリで make check を回す子）の環境に目印があると、テストが
	// 起動する実バイナリが os.Environ() を引き継いで拒否される。最初に外す（internal/cli の
	// TestMain と同じ前例）。目印の拒否そのものは internal/cli と cmd/flywheel のテストが検査する。
	_ = os.Unsetenv(core.DelegatedRunEnvVar)
	restoreHome := isolateHome()
	code := m.Run()
	restoreHome()
	removeInitTemplate()
	if cliBinary != "" {
		_ = os.RemoveAll(filepath.Dir(cliBinary))
	}
	os.Exit(code)
}

func flywheelBinary(t *testing.T) string {
	t.Helper()
	cliBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "flywheel-server-test-bin")
		if err != nil {
			cliBuildErr = err
			return
		}
		cliBinary = filepath.Join(dir, "flywheel")
		// -buildvcs=false: API を返すのはテストのバイナリ（vcs のビルド情報を持たず binary_commit は "unknown"）
		// なので、比べる CLI も同じくビルド情報なしで作り、status の binary_commit を揃える（Issue #593）。
		cmd := exec.Command("go", "build", "-buildvcs=false", "-o", cliBinary, "github.com/masanami/flywheel/cmd/flywheel")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			cliBuildErr = fmt.Errorf("go build: %w: %s", err, out)
		}
	})
	if cliBuildErr != nil {
		t.Fatal(cliBuildErr)
	}
	return cliBinary
}

func cliStatusJSON(t *testing.T, ws string) string {
	t.Helper()
	cmd := exec.Command(flywheelBinary(t), "status", "--json", "--workspace", ws)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("flywheel status --json: %v (%s)", err, stderr.String())
	}
	return stdout.String()
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("api body is not JSON: %v (%q)", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("cli output is not JSON: %v (%q)", err, want)
	}
	// needs_human.holds（保留の照合の値・選択肢ごとの button）は画面の口だけの値で、CLI の --json には出さない。
	if gm, ok := g.(map[string]any); ok {
		if nh, ok := gm["needs_human"].(map[string]any); ok {
			delete(nh, "holds")
		}
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("api body != cli output\napi: %s\ncli: %s", got, want)
	}
}

// statusRequestIngestable は問い合わせに ingestable=true を付けた状況の API を呼ぶ（本文は同じストアでの
// `flywheel status --json` と同じ。付けないと ingestable は null）。
func statusRequestIngestable(t *testing.T, port int, name string) (int, string) {
	t.Helper()
	return getPath(t, port, "/api/v1/workspaces/"+name+"/status?ingestable=true", "127.0.0.1:"+strconv.Itoa(port), "")
}

func statusRequest(t *testing.T, port int, name string) (int, string) {
	t.Helper()
	return getPath(t, port, "/api/v1/workspaces/"+name+"/status", "127.0.0.1:"+strconv.Itoa(port), "")
}

// assertStatusError は GET …/status が wantStatus・wantCode の失敗を返すことを確かめる。
func assertStatusError(t *testing.T, port int, name string, wantStatus int, wantCode string) {
	t.Helper()
	code, body := statusRequest(t, port, name)
	var doc struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, body)
	}
	if code != wantStatus || doc.Error.Code != wantCode || doc.Error.Message == "" {
		t.Errorf("GET %s/status = %d %s, want %d %s (with a message)", name, code, body, wantStatus, wantCode)
	}
	assertCodeInTable(t, doc.Error.Code)
}

// writeFakeGH は route（引数列の末尾一致）に従って応答し、呼ばれるたびに引数列を記録する
// 偽の gh を dir に置く。どれにも合わない呼び出しは終了コード 1。
func writeFakeGH(t *testing.T, routes map[string]string) (dir string, calls func() int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("動作環境は macOS と Linux のみ（CLAUDE.md）")
	}
	dir = t.TempDir()
	logPath := filepath.Join(dir, "calls.log")
	var b strings.Builder
	b.WriteString("#!/bin/sh\nprintf 'CALL %s\\n' \"$*\" >> '" + logPath + "'\ncase \"$*\" in\n")
	i := 0
	for match, out := range routes {
		fmt.Fprintf(&b, "*'%s')\ncat <<'EOF_%d'\n%s\nEOF_%d\nexit 0\n;;\n", match, i, out, i)
		i++
	}
	b.WriteString("*)\necho 'fake gh: no route' >&2\nexit 1\n;;\nesac\n")
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(b.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, func() int {
		data, err := os.ReadFile(logPath)
		if err != nil {
			return 0
		}
		return strings.Count(string(data), "CALL ")
	}
}

func ghRoutesPending() map[string]string { return ghRoutesPendingFor(1) }

func ghRoutesPendingFor(n int) map[string]string {
	sha := fmt.Sprintf("abc%d", n)
	return map[string]string{
		fmt.Sprintf("repos/o/r/pulls/%d", n):                                    fmt.Sprintf(`{"html_url":"https://github.com/o/r/pull/%d","title":"PR","state":"open","merged_at":null,"base":{"ref":"develop"},"head":{"sha":"%s"}}`, n, sha),
		fmt.Sprintf("repos/o/r/commits/%s/check-runs?page=1&per_page=100", sha): `{"total_count":2,"check_runs":[{"name":"build","status":"completed","conclusion":"success"},{"name":"lint","status":"in_progress","conclusion":null}]}`,
		fmt.Sprintf("repos/o/r/commits/%s/status?page=1&per_page=100", sha):     `{"state":"success","total_count":0,"statuses":[]}`,
	}
}

// ghCallsPerFetch は 1 つの PR のチェックの取得で gh が起動される回数（PR・check-runs・status）。
const ghCallsPerFetch = 3

// verifyingWorkspace は、検証中で o/r の PR #1 を成果物に持つ課題を含む、agent.json つきの
// ワークスペースを作る。
func verifyingWorkspace(t *testing.T) string { return verifyingWorkspaceWithPR(t, 1) }

func verifyingWorkspaceWithPR(t *testing.T, pr int) string {
	t.Helper()
	ws := initWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(`{"position_file": "position.md"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "t", DoneCriteria: "d"})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	cid, err := strconv.Atoi(strings.TrimPrefix(ch.ID, "C-"))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := json.Marshal(map[string]any{
		"verdict": "plan", "summary": "S", "steps": []string{"a", "b"}, "repo": "direct-repo", "operation": "brief-op",
		"size": "M", "done_criteria": "D", "budget_impl_usd": nil, "budget_review_usd": nil, "cross_repo": false,
		"related_repos": []string{}, "question": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	coretest.InsertApprovedPlan(t, ws, cid, "PLAN", string(spec))
	coretest.SetChallengeStatus(t, ws, cid, "verifying")
	runID := coretest.InsertRun(t, ws, coretest.InsertRunInput{
		ChallengeID: cid, Kind: "delegate", ChallengeVersion: 1, SessionID: "22222222-2222-4222-8222-222222222222",
		PID: 1, Host: "h", HeartbeatAt: "2026-10-02T00:00:00.000Z", StartedAt: "2026-10-02T00:00:00.000Z",
		EndedAt: "2026-10-02T00:10:00.000Z", Result: "succeeded", MaxBudgetUSD: 5_000_000, BudgetBucket: "impl",
	})
	coretest.InsertRunArtifact(t, ws, runID, "pr", fmt.Sprintf("https://github.com/o/r/pull/%d", pr), "open", "develop")
	return ws
}

func withGHOnPATH(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func waitingExternalCount(t *testing.T, body string) int {
	t.Helper()
	var doc struct {
		WaitingExternal struct {
			Challenges []json.RawMessage `json:"challenges"`
		} `json:"waiting_external"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return len(doc.WaitingExternal.Challenges)
}

// checksCompletions は、裏の問い合わせが 1 件終わるたびに 1 つ届くチャネルを返す（待ち合わせ用）。
func checksCompletions(s *Server) <-chan struct{} {
	ch := make(chan struct{}, 64)
	s.checks.onComplete = func() { ch <- struct{}{} }
	return ch
}

func awaitCompletion(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatal("裏の問い合わせが終わらない")
	}
}

// AC-38: 本文は同じストアでの flywheel status --json の標準出力と JSON として等しい。
func TestStatusAPI_EqualsCLIStatusJSON(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, _ := writeFakeGH(t, ghRoutesPending())
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	done := checksCompletions(s)
	statusRequest(t, port, "w") // 裏の問い合わせを始めさせ、終わりを待つ
	awaitCompletion(t, done)

	code, body := statusRequestIngestable(t, port, "w")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if n := waitingExternalCount(t, body); n != 1 {
		t.Errorf("waiting_external.challenges = %d, want 1 (the fixture must exercise gh): %s", n, body)
	}
	sameJSON(t, body, cliStatusJSON(t, ws))
	// 状況の API の応答の根に、サイクルを回すと進むものの数え（cycle_work）がある（問い合わせに ingestable=true が無くても。
	// core の見直し S2b・masanami/flywheel#777 の AC-286）。
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		t.Fatal(err)
	}
	if _, ok := root["cycle_work"]; !ok {
		t.Errorf("status API has no cycle_work key: %s", body)
	}
}

// budgetWorkspace は、進行中で承認済みの計画（サイズ M・額は agent.json の既定から引く）を持つ課題
// を含むワークスペース。agent.json の宣言を読めたときだけ needs_human.budget_exhausted に載る
// （実装枠の既定が 0.5 USD で 1 USD 未満のため）。
func budgetWorkspace(t *testing.T) string {
	t.Helper()
	ws := initWorkspace(t)
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "t", DoneCriteria: "d"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	spec := `{"verdict":"plan","summary":"S","steps":["a","b"],"repo":"r","operation":"op","size":"M","done_criteria":"D","budget_impl_usd":null,"budget_review_usd":null,"cross_repo":false,"related_repos":[],"question":null}`
	coretest.InsertApprovedPlan(t, ws, 1, "PLAN", spec)
	coretest.SetChallengeStatus(t, ws, 1, "in_progress")
	writeAgentJSON(t, ws, validAgentJSON)
	return ws
}

const validAgentJSON = `{"position_file":"position.md","size_budgets_usd":{"S":{"impl":0.5,"review":0.5},"M":{"impl":0.5,"review":1},"L":{"impl":0.5,"review":2}}}`

func writeAgentJSON(t *testing.T, ws, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func budgetExhaustedCount(t *testing.T, body string) int {
	t.Helper()
	var doc struct {
		NeedsHuman struct {
			BudgetExhausted []json.RawMessage `json:"budget_exhausted"`
		} `json:"needs_human"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return len(doc.NeedsHuman.BudgetExhausted)
}

// AC-38a: agent.json が読めないときも CLI と同じ（config_invalid。宣言の検査は core.CheckDeclarations）。
// 読めるときは本文が CLI と JSON として等しく、宣言を読めるときだけ budget_exhausted に載る課題を含む。
func TestStatusAPI_UnreadableAgentJSONEqualsCLI(t *testing.T) {
	ws := budgetWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	code, body := statusRequestIngestable(t, port, "w")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if n := budgetExhaustedCount(t, body); n != 1 {
		t.Fatalf("with a readable agent.json: budget_exhausted = %d, want 1 (the fixture must depend on the declaration): %s", n, body)
	}
	sameJSON(t, body, cliStatusJSON(t, ws))

	writeAgentJSON(t, ws, `{broken`)
	code, body = statusRequest(t, port, "w")
	if code != http.StatusInternalServerError || errCode(t, body) != "config_invalid" {
		t.Fatalf("status = %d, body = %s, want 500 config_invalid", code, body)
	}
}

// AC-44a: 遅い gh の取得の間、ストアの読み取りの借りを持たない（状態更新の Lock が待たされない）。
func TestStatusAPI_DoesNotHoldStoreLeaseWhileFetchingChecks(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	// 偽の gh を、release ファイルができるまで待つものに差し替える。
	release := filepath.Join(dir, "release")
	orig, err := os.ReadFile(filepath.Join(dir, "gh"))
	if err != nil {
		t.Fatal(err)
	}
	wrapped := strings.Replace(string(orig), "case ", "while [ ! -e '"+release+"' ]; do sleep 0.05; done\ncase ", 1)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(wrapped), 0o755); err != nil {
		t.Fatal(err)
	}
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if e := stateOf(t, port, "w"); e.State != StateOK {
		t.Fatalf("state = %q", e.State)
	}

	type result struct {
		code int
		body string
	}
	done := make(chan result, 1)
	go func() {
		code, body := statusRequest(t, port, "w")
		done <- result{code, body}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for calls() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("gh was never started")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// gh が止まっている間に、ストアの状態更新（Lock）を要する変化を起こして借りに行く。
	dbDir := filepath.Join(ws, ".flywheel")
	if err := os.Rename(filepath.Join(dbDir, "flywheel.db"), filepath.Join(dbDir, "moved.db")); err != nil {
		t.Fatal(err)
	}
	acquired := make(chan struct{})
	go func() {
		if _, rel, le := s.fleet.Acquire(context.Background(), "w"); le == nil {
			rel()
		}
		close(acquired)
	}()
	select {
	case <-acquired:
	case <-time.After(5 * time.Second):
		t.Error("state update was blocked while the status request waited for gh")
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.code != http.StatusOK {
			t.Errorf("status = %d, body = %s", r.code, r.body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("status request did not finish")
	}
}

// AC-39: PATH に gh が無くても 200 で、本文は同じ環境の flywheel status --json と等しい。
func TestStatusAPI_WithoutGHIs200AndEqualsCLI(t *testing.T) {
	ws := verifyingWorkspace(t)
	flywheelBinary(t)             // PATH を差し替える前にビルドしておく
	t.Setenv("PATH", t.TempDir()) // gh も何も無い
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	code, body := statusRequestIngestable(t, port, "w")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if n := waitingExternalCount(t, body); n != 0 {
		t.Errorf("waiting_external.challenges = %d, want 0 without gh", n)
	}
	sameJSON(t, body, cliStatusJSON(t, ws))
}

// AC-40: 保持の時間内の 2 回目の要求は gh を起動しない。
func TestStatusAPI_CachesChecksWithinTTL(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	s.checks.now = func() time.Time { return time.Unix(1000, 0) }
	done := checksCompletions(s)
	statusRequest(t, port, "w")
	awaitCompletion(t, done)

	for i := 0; i < 3; i++ {
		if code, body := statusRequest(t, port, "w"); code != http.StatusOK || waitingExternalCount(t, body) != 1 {
			t.Fatalf("request %d: %d %s", i, code, body)
		}
	}
	if got := calls(); got != ghCallsPerFetch {
		t.Errorf("gh calls = %d, want %d (one fetch for three requests)", got, ghCallsPerFetch)
	}
}

// AC-41: 検証中の PR を持つ 2 つのワークスペースを交互に 2 回ずつ呼ぶと、gh の起動は
// ワークスペースごとに 1 回ずつ（PR ごとの保持）。
func TestStatusAPI_TwoWorkspacesAlternatingFetchOncePerWorkspace(t *testing.T) {
	a, b := verifyingWorkspaceWithPR(t, 1), verifyingWorkspaceWithPR(t, 2)
	routes := ghRoutesPendingFor(1)
	for k, v := range ghRoutesPendingFor(2) {
		routes[k] = v
	}
	dir, calls := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "a", Path: a}, core.FleetWorkspace{Name: "b", Path: b})
	s.checks.now = func() time.Time { return time.Unix(1000, 0) }
	done := checksCompletions(s)
	for _, name := range []string{"a", "b"} {
		statusRequest(t, port, name)
		awaitCompletion(t, done)
	}

	for i := 0; i < 2; i++ {
		for _, name := range []string{"a", "b"} {
			if code, body := statusRequest(t, port, name); code != http.StatusOK || waitingExternalCount(t, body) != 1 {
				t.Fatalf("round %d %s: %d %s", i, name, code, body)
			}
		}
	}
	if got := calls(); got != 2*ghCallsPerFetch {
		t.Errorf("gh calls = %d, want %d (one fetch per workspace)", got, 2*ghCallsPerFetch)
	}
}

// AC-42: 保持の時間が過ぎると取り直す。時間は取得した時刻から数える。
func TestStatusAPI_RefetchesAfterTTL(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	s.checks.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	done := checksCompletions(s)

	statusRequest(t, port, "w")
	awaitCompletion(t, done)
	advance(defaultCheckTTL - time.Second)
	statusRequest(t, port, "w")
	if got := calls(); got != ghCallsPerFetch {
		t.Fatalf("gh calls = %d before expiry, want %d", got, ghCallsPerFetch)
	}
	advance(2 * time.Second) // 取得から ttl を超えた
	// 過ぎた結果も次の返事までは使う（印が出たまま）。取り直しは裏で始まる。
	if _, body := statusRequest(t, port, "w"); waitingExternalCount(t, body) != 1 {
		t.Errorf("expired result must still be served: %s", body)
	}
	awaitCompletion(t, done)
	if got := calls(); got != 2*ghCallsPerFetch {
		t.Errorf("gh calls = %d after expiry, want %d", got, 2*ghCallsPerFetch)
	}
	// 取り直した時刻から数え直す（直後は保持される）。
	statusRequest(t, port, "w")
	if got := calls(); got != 2*ghCallsPerFetch {
		t.Errorf("gh calls = %d, want still %d", got, 2*ghCallsPerFetch)
	}
}

// AC-43: 取得の失敗も保持し、失敗の間は waiting_external に載せないまま 200 を返す。
func TestStatusAPI_FailedFetchIsCachedToo(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, map[string]string{}) // すべての呼び出しが失敗
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	s.checks.now = func() time.Time { return time.Unix(1000, 0) }
	done := checksCompletions(s)
	statusRequest(t, port, "w")
	awaitCompletion(t, done)

	for i := 0; i < 3; i++ {
		code, body := statusRequest(t, port, "w")
		if code != http.StatusOK || waitingExternalCount(t, body) != 0 {
			t.Fatalf("request %d: %d %s", i, code, body)
		}
	}
	if got := calls(); got != 1 {
		t.Errorf("gh calls = %d, want 1 (the failure is held)", got)
	}
}

// AC-42: 保持の時間は server の内部の設定で、短くすれば実時間で失効する。
func TestStatusAPI_ShortTTLExpiresInRealTime(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	s.checks.ttl = 20 * time.Millisecond
	done := checksCompletions(s)

	statusRequest(t, port, "w")
	awaitCompletion(t, done)
	time.Sleep(60 * time.Millisecond)
	statusRequest(t, port, "w")
	awaitCompletion(t, done)
	if got := calls(); got != 2*ghCallsPerFetch {
		t.Errorf("gh calls = %d, want %d", got, 2*ghCallsPerFetch)
	}
}

// AC-44: 候補は要求ごとに導き直す。検証中でなくなった課題は、保持が残っていても載らない。
func TestStatusAPI_CandidatesAreRederivedPerRequest(t *testing.T) {
	ws := verifyingWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	s.checks.now = func() time.Time { return time.Unix(1000, 0) }
	done := checksCompletions(s)
	statusRequest(t, port, "w")
	awaitCompletion(t, done)

	if _, body := statusRequest(t, port, "w"); waitingExternalCount(t, body) != 1 {
		t.Fatalf("first request: %s", body)
	}
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_plan_approval")
	code, body := statusRequest(t, port, "w")
	if code != http.StatusOK || waitingExternalCount(t, body) != 0 {
		t.Errorf("after leaving verifying: %d %s, want 200 with no waiting_external", code, body)
	}
	if got := calls(); got != ghCallsPerFetch {
		t.Errorf("gh calls = %d, want %d", got, ghCallsPerFetch)
	}
}

// 検証中の課題が無ければ、どの要求でも gh を起動しない（SSE の観測に当たる読み取りを含む）。
func TestStatusAPI_NoVerifyingChallengeNeverCallsGH(t *testing.T) {
	ws := initWorkspace(t)
	dir, calls := writeFakeGH(t, ghRoutesPending())
	withGHOnPATH(t, dir)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	statusRequest(t, port, "w")
	listWorkspaces(t, port)
	if got := calls(); got != 0 {
		t.Errorf("gh calls = %d, want 0", got)
	}
}

// AC-34: fleet に無い名前は 404・not_found。
func TestStatusAPI_UnknownWorkspaceIs404(t *testing.T) {
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: initWorkspace(t)})
	assertStatusError(t, port, "nope", http.StatusNotFound, CodeNotFound)
}

// AC-33: ok でないワークスペースは、その state と同じエラーコードと写像した状態コードで返る。
func TestStatusAPI_NotOKWorkspaceReturnsItsStateCode(t *testing.T) {
	tooNew := initWorkspace(t)
	coretest.SetStoreVersion(t, tooNew, latestVersion(t)+1)
	bad := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bad, ".flywheel"), 0o755); err != nil {
		t.Fatal(err)
	}
	junk := "this is not an sqlite database, just text padding it out to be long enough to look like a header"
	if err := os.WriteFile(filepath.Join(bad, ".flywheel", "flywheel.db"), []byte(junk), 0o600); err != nil {
		t.Fatal(err)
	}
	_, port := startFleetServer(t,
		core.FleetWorkspace{Name: "missing", Path: t.TempDir()},
		core.FleetWorkspace{Name: "new", Path: tooNew},
		core.FleetWorkspace{Name: "bad", Path: bad})
	assertStatusError(t, port, "missing", http.StatusNotFound, CodeStoreNotFound)
	assertStatusError(t, port, "new", http.StatusServiceUnavailable, CodeStoreTooNew)
	assertStatusError(t, port, "bad", http.StatusServiceUnavailable, CodeStoreError)
}

func TestStatusAPI_NonGETIs404(t *testing.T) {
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: initWorkspace(t)})
	token, _ := fetchToken(t, port)
	if code, _ := post(t, port, "/api/v1/workspaces/w/status", token, token); code != http.StatusNotFound {
		t.Errorf("POST status = %d, want 404", code)
	}
}

// エラーコードから HTTP の状態コードへの写像（閉集合。以降の全 API が共有する）。
func TestErrorStatusTable(t *testing.T) {
	want := map[string]int{
		CodeNotFound: 404, CodeStoreNotFound: 404,
		CodeValidationFailed: 400, CodeUsageError: 400,
		CodeInvalidTransition: 409, CodeTerminalState: 409, CodeConflict: 409, CodeLocked: 409,
		CodeVerificationRejected: 403, CodeConfirmationMismatch: 403,
		CodeStoreTooNew: 503, CodeStoreBusy: 503, CodeStoreError: 503,
		CodeInternalError: 500, "something_else": 500,
	}
	for code, status := range want {
		if got := errorStatus(code); got != status {
			t.Errorf("errorStatus(%q) = %d, want %d", code, got, status)
		}
	}
}

// allowedAPIErrorCodes is the public HTTP error code contract, independent of documentation formatting.
func allowedAPIErrorCodes() map[string]bool {
	return map[string]bool{
		"not_found": true, "store_not_found": true, "validation_failed": true, "usage_error": true,
		"invalid_transition": true, "terminal_state": true, "conflict": true, "locked": true,
		"verification_rejected": true, "confirmation_mismatch": true, "store_too_new": true, "store_too_old": true,
		"store_busy": true, "store_error": true, "upstream_unavailable": true, "engine_unavailable": true,
		"transcript_unavailable": true, "config_invalid": true, "internal_error": true, "forbidden_origin": true,
	}
}

// assertCodeInTable は失敗の code が §IF / API の表の閉集合に入ることを確かめる（AC-51）。
func assertCodeInTable(t *testing.T, code string) {
	t.Helper()
	if !allowedAPIErrorCodes()[code] {
		t.Errorf("error code %q is not in the public API error code contract", code)
	}
}

// AC-51: 表に無い CLI のコードに当たる core のエラーは、API では internal_error（500）で返る。
func TestAPICodeForCoreErr_OnlyTableCodes(t *testing.T) {
	sentinels := []error{
		core.ErrStoreNotFound, core.ErrStoreTooNew, core.ErrStoreBusy, core.ErrStoreError, core.ErrNotFound,
		core.ErrValidation, core.ErrTerminalState, core.ErrInvalidTransition, core.ErrConflict,
		core.ErrActorUnavailable, core.ErrTTYRequired, core.ErrConfirmationMismatch, core.ErrVerificationRejected,
		core.ErrConfigNotFound, core.ErrConfigInvalid, core.ErrLocked, core.ErrRunInProgress,
		core.ErrBudgetExceeded, core.ErrSlotUnavailable, fmt.Errorf("unexpected"),
	}
	for _, e := range sentinels {
		code := apiCodeForCoreErr(fmt.Errorf("wrapped: %w", e))
		assertCodeInTable(t, code)
		rec := httptest.NewRecorder()
		writeCoreError(rec, fmt.Errorf("wrapped: %w", e))
		var doc struct {
			Error struct{ Code string } `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc.Error.Code != code {
			t.Errorf("%v: body code = %q (%v), want %q", e, doc.Error.Code, err, code)
		}
		if code == CodeInternalError && rec.Code != http.StatusInternalServerError {
			t.Errorf("%v: status = %d, want 500", e, rec.Code)
		}
	}
	if got := apiCodeForCoreErr(core.ErrConfigInvalid); got != CodeConfigInvalid {
		t.Errorf("ErrConfigInvalid: %q, want config_invalid", got)
	}
	for _, e := range []error{core.ErrTTYRequired, core.ErrConfigNotFound, core.ErrRunInProgress, core.ErrBudgetExceeded, core.ErrSlotUnavailable} {
		if got := apiCodeForCoreErr(e); got != CodeInternalError {
			t.Errorf("%v: %q, want internal_error", e, got)
		}
	}
}

func TestCodeForCoreErr(t *testing.T) {
	cases := map[string]error{
		CodeStoreNotFound:        core.ErrStoreNotFound,
		CodeStoreTooNew:          core.ErrStoreTooNew,
		CodeStoreBusy:            core.ErrStoreBusy,
		CodeStoreError:           core.ErrStoreError,
		CodeNotFound:             core.ErrNotFound,
		CodeValidationFailed:     core.ErrValidation,
		CodeTerminalState:        core.ErrTerminalState,
		CodeInvalidTransition:    core.ErrInvalidTransition,
		CodeConflict:             core.ErrConflict,
		CodeConfirmationMismatch: core.ErrConfirmationMismatch,
		CodeVerificationRejected: core.ErrVerificationRejected,
		CodeLocked:               core.ErrLocked,
		CodeInternalError:        fmt.Errorf("unexpected"),
	}
	for want, err := range cases {
		if got := CodeForCoreErr(fmt.Errorf("wrapped: %w", err)); got != want {
			t.Errorf("CodeForCoreErr(%v) = %q, want %q", err, got, want)
		}
	}
}

const ingestableTestSources = `{"version":1,"sources":[{"id":"s","type":"github-issue","repos":["o/r"],"self_assignees":["me"]}]}`

// AC-283・AC-284・AC-285（#779）: 問い合わせに ingestable=true が無いとき、ingestable は null（AC-283）で、上流の Issue の一覧を
// 読まず（AC-284）、cycle_work のキーはある。followups のキーは無い（flywheel#1669 で外した）。
func TestStatusAPI_AC283_AC284_AC285_IngestableIsNullAndUpstreamNotReadWithoutQuery(t *testing.T) {
	ws := verifyingWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "sources.json"), []byte(ingestableTestSources), 0o644); err != nil {
		t.Fatal(err)
	}
	routes := ghRoutesPending()
	routes["repos/o/r/issues?state=open&per_page=100&page=1"] = `[]`
	dir, _ := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	code, body := getPath(t, port, "/api/v1/workspaces/w/status", "127.0.0.1:"+strconv.Itoa(port), "")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		t.Fatal(err)
	}
	if string(root["ingestable"]) != "null" {
		t.Errorf("ingestable = %s, want null", root["ingestable"])
	}
	if _, ok := root["cycle_work"]; !ok {
		t.Errorf("status API has no cycle_work key: %s", body)
	}
	if _, ok := root["followups"]; ok {
		t.Errorf("status API still has the followups key: %s", body)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	if strings.Contains(string(log), "issues?state=open") {
		t.Errorf("upstream issue list was read without ingestable=true: %s", log)
	}
}

// AC-287（#779）: ingestable=true を付けると上流の Issue の一覧を読み、本文は同じストアでの `flywheel status --json` と同じ。
func TestStatusAPI_AC287_IngestableTrueReadsUpstreamAndEqualsCLI(t *testing.T) {
	ws := verifyingWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "sources.json"), []byte(ingestableTestSources), 0o644); err != nil {
		t.Fatal(err)
	}
	routes := ghRoutesPending()
	routes["repos/o/r/issues?state=open&per_page=100&page=1"] = `[{"number":7,"title":"取り込める","body":"","user":{"login":"me"},"assignees":[],"labels":[],"state":"open","html_url":"https://github.com/o/r/issues/7","repository_url":"https://api.github.com/repos/o/r","comments":0,"updated_at":"2026-01-01T00:00:00Z"}]`
	dir, _ := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	s, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	done := checksCompletions(s)
	statusRequest(t, port, "w")
	awaitCompletion(t, done)

	code, body := statusRequestIngestable(t, port, "w")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, `"external_key":"o/r#7"`) {
		t.Errorf("ingestable lacks o/r#7: %s", body)
	}
	sameJSON(t, body, cliStatusJSON(t, ws))
}
