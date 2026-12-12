package server

// フローの複製の API（POST /api/v1/workspaces/{name}/flows/{flow}/copy）の試験。複製そのもの（internal/flow）は偽の口
// （core.FlowCopier）で、Git は偽の core.WorkspaceGit。実物の複製・Git・作業ログの組み合わせは internal/cli の試験が持つ。

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

type fakeFlowCopier struct {
	mu    sync.Mutex
	calls []core.ContractLaunchInput
	name  string
	// fail があれば何も作らず、それを結果として返す。
	fail *core.FlowCopyOutput
}

// source は呼ばれたコマンドの末尾（複製の元の名前）。
func source(in core.ContractLaunchInput) string { return in.Command[len(in.Command)-1] }

func (f *fakeFlowCopier) CopyFlow(_ context.Context, in core.ContractLaunchInput) (core.FlowCopyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.fail != nil {
		return *f.fail, nil
	}
	dir := filepath.Join(in.Workspace, ".flywheel", "flows", f.name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return core.FlowCopyOutput{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "flow.yaml"), []byte("id: "+f.name+"\n"), 0o644); err != nil {
		return core.FlowCopyOutput{}, err
	}
	return core.FlowCopyOutput{Result: core.RunResultSucceeded, Name: f.name, DisplayName: source(in) + " のコピー", SourceName: source(in), PromptsCopied: 2}, nil
}

func (f *fakeFlowCopier) called() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// serverGit は偽の WorkspaceGit。コミットの対象を覚え、commitErr があればコミットを失敗させる。
type serverGit struct {
	mu        sync.Mutex
	commits   [][]string
	commitErr error
	calls     int
}

func (g *serverGit) count() { g.mu.Lock(); g.calls++; g.mu.Unlock() }
func (g *serverGit) IsWorkTree(context.Context, string) (bool, error) {
	g.count()
	return true, nil
}
func (g *serverGit) InterruptedState(context.Context, string) (string, error) {
	g.count()
	return "", nil
}
func (g *serverGit) IsIgnored(context.Context, string, string) (bool, error) {
	g.count()
	return false, nil
}
func (g *serverGit) HasChanges(context.Context, string, []string) (bool, error) {
	g.count()
	return true, nil
}
func (g *serverGit) CommitPaths(_ context.Context, _, _ string, paths []string) (string, error) {
	g.count()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.commitErr != nil {
		return "", g.commitErr
	}
	g.commits = append(g.commits, paths)
	return "abc1234", nil
}

const flowCopyPath = "/api/v1/workspaces/w/flows/base/copy"

func flowCopyServer(t *testing.T, c *fakeFlowCopier, g *serverGit) (ws string, port int) {
	t.Helper()
	ws = initWorkspace(t)
	srv, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if c != nil {
		srv.SetFlowCopier(c)
		srv.SetFlowReader(nil, "/opt/flywheel/bin/flywheel") // 複製のコマンドの先頭に置く実行ファイルのパス（読み取りの口と同じ）
	}
	if g != nil {
		srv.SetWorkspaceGit(g)
	}
	return ws, port
}

func flowActivities(t *testing.T, ws string) []core.Activity {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	all, err := st.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []core.Activity
	for _, a := range all {
		if a.Entity == "flow" {
			out = append(out, a)
		}
	}
	return out
}

func flowsDirExists(ws string) bool {
	_, err := os.Stat(filepath.Join(ws, ".flywheel", "flows"))
	return err == nil
}

// 複製の API: 複製の口を {flow} で 1 回呼び、応答に新しい内部の名前・表示名・プロンプトの本数・元の名前・コミットの結果（SHA）を返す。
// 表示名・内部の名前は API が決めず（複製の口へ渡さない）、複製の口が付けた値をそのまま返す。複製で書いたフォルダーだけをコミットし、
// 作業ログに元と先の名前を残す。
func TestFlowCopyAPI_CopiesCommitsOnlyTheFolderAndLogsBothNames(t *testing.T) {
	c, g := &fakeFlowCopier{name: "base-copy"}, &serverGit{}
	ws, port := flowCopyServer(t, c, g)
	status, body := apiPost(t, port, flowCopyPath, `{}`)
	if status != http.StatusOK {
		t.Fatalf("POST = %d %s", status, body)
	}
	m := decodeMap(t, body)
	assertKeys(t, "copy", m, "commit", "display_name", "name", "prompts_copied", "source")
	if m["name"] != "base-copy" || m["display_name"] != "base のコピー" || m["prompts_copied"] != float64(2) || m["source"] != "base" {
		t.Errorf("response = %v", m)
	}
	if cm := m["commit"].(map[string]any); cm["outcome"] != "committed" || cm["commit"] != "abc1234" || cm["detail"] != nil {
		t.Errorf("commit = %v", cm)
	}
	if len(c.calls) != 1 || source(c.calls[0]) != "base" || c.calls[0].Workspace != ws {
		t.Errorf("copier calls = %+v", c.calls)
	}
	if want := [][]string{{filepath.Join(ws, ".flywheel", "flows", "base-copy")}}; !reflect.DeepEqual(g.commits, want) {
		t.Errorf("committed = %v, want %v", g.commits, want)
	}
	acts := flowActivities(t, ws)
	if len(acts) != 1 || acts[0].Action != "flow_copy" || acts[0].Channel != "ui" ||
		!strings.Contains(string(acts[0].After), `"from":"base"`) || !strings.Contains(string(acts[0].After), `"to":"base-copy"`) {
		t.Errorf("activities = %+v", acts)
	}
}

// 本文なしでも、`{}` でも同じ。知らない欄・本文の後ろの続きは 400 で、何も書かない。GET など POST 以外は受けない。
func TestFlowCopyAPI_BodyAndMethod(t *testing.T) {
	c, g := &fakeFlowCopier{name: "base-copy"}, &serverGit{}
	ws, port := flowCopyServer(t, c, g)
	for _, bad := range []string{`{"display_name": "x"}`, `{} {}`, `[]`} {
		if status, body := apiPost(t, port, flowCopyPath, bad); status != http.StatusBadRequest || !strings.Contains(body, "validation_failed") {
			t.Errorf("POST %s = %d %s", bad, status, body)
		}
	}
	if code, _ := apiGet(t, port, flowCopyPath); code != http.StatusNotFound {
		t.Errorf("GET = %d, want 404", code)
	}
	if c.called() != 0 || flowsDirExists(ws) || len(flowActivities(t, ws)) != 0 {
		t.Errorf("something was written: calls %d", c.called())
	}
	if status, body := apiPost(t, port, flowCopyPath, ``); status != http.StatusOK {
		t.Errorf("POST with no body = %d %s", status, body)
	}
}

// AC-77afbe8a・AC-dd707522・AC-03719c18: Host・Origin・CSRF のどれを通らない要求でも、複製の口を呼ばず、フォルダー・コミット・作業ログを何も作らない。
func TestFlowCopyAPI_WritesNothingWhenHostOriginOrCSRFIsRejected(t *testing.T) {
	c, g := &fakeFlowCopier{name: "base-copy"}, &serverGit{}
	ws, port := flowCopyServer(t, c, g)
	token, _ := fetchToken(t, port)
	p := strconv.Itoa(port)
	good := "127.0.0.1:" + p
	for name, tc := range map[string]struct{ host, origin string }{
		"Host が違う":      {"evil.example:" + p, ""},
		"Origin が違う":    {good, "http://evil.example"},
		"Origin が null": {good, "null"},
	} {
		if code, body := postWith(t, port, flowCopyPath, token, tc.host, tc.origin); code != http.StatusForbidden || !strings.Contains(body, CodeForbiddenOrigin) {
			t.Errorf("%s: %d %s, want 403 forbidden_origin", name, code, body)
		}
	}
	for name, tc := range map[string][2]string{
		"CSRF なし": {"", ""}, "cookie だけ": {token, ""}, "ヘッダだけ": {"", token}, "ヘッダが違う": {token, "wrong"}, "どちらも違う": {"wrong", "wrong"},
	} {
		if code, body := post(t, port, flowCopyPath, tc[0], tc[1]); code != http.StatusForbidden || !strings.Contains(body, CodeForbiddenOrigin) {
			t.Errorf("%s: %d %s, want 403 forbidden_origin", name, code, body)
		}
	}
	if c.called() != 0 || g.calls != 0 || flowsDirExists(ws) || len(flowActivities(t, ws)) != 0 {
		t.Errorf("something was done: copier %d git %d flows dir %v activities %v", c.called(), g.calls, flowsDirExists(ws), flowActivities(t, ws))
	}
	// 同じ要求が 3 つの検査を通れば、複製される。
	if code, body := postWith(t, port, flowCopyPath, token, good, "http://127.0.0.1:"+p); code != http.StatusOK {
		t.Errorf("a good request = %d %s", code, body)
	}
}

// AC-67a10413: コミットできなかったとき（フックの拒否など）、複製したファイルは残り、応答は 200 で commit.outcome が failed・理由つき。
func TestFlowCopyAPI_KeepsTheCopyAndSaysSoWhenTheCommitFails(t *testing.T) {
	c, g := &fakeFlowCopier{name: "base-copy"}, &serverGit{commitErr: errors.New("pre-commit hook rejected")}
	ws, port := flowCopyServer(t, c, g)
	status, body := apiPost(t, port, flowCopyPath, `{}`)
	if status != http.StatusOK {
		t.Fatalf("POST = %d %s", status, body)
	}
	m := decodeMap(t, body)
	cm := m["commit"].(map[string]any)
	if cm["outcome"] != "failed" || cm["commit"] != nil || !strings.Contains(cm["detail"].(string), "pre-commit hook rejected") {
		t.Errorf("commit = %v", cm)
	}
	if m["name"] != "base-copy" {
		t.Errorf("response = %v", m)
	}
	if _, err := os.Stat(filepath.Join(ws, ".flywheel", "flows", "base-copy", "flow.yaml")); err != nil {
		t.Errorf("the copied file is gone: %v", err)
	}
	if len(flowActivities(t, ws)) != 1 {
		t.Errorf("activities = %v", flowActivities(t, ws))
	}
}

// 複製そのものが失敗したときは、複製の口が返した理由を応答に入れ、何も書かない（作業ログもコミットも無い）。元が無ければ 404、
// 複製できない元（検査に落ちる等）は 400、そのほかは 500。複製の口が組み込まれていなければ 503。
func TestFlowCopyAPI_SaysWhyWhenTheCopyFailsAndWritesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		kind   string
		reason string
		status int
		code   string
	}{
		"元が無い":    {core.FlowCopyFailureSourceMissing, "フロー \"base\" はワークスペースにも組み込みにも無い", http.StatusNotFound, "not_found"},
		"複製できない元": {core.FlowCopyFailureRefused, "元のフロー \"base\" が検査を通らない: prompts/x.md", http.StatusBadRequest, "validation_failed"},
		"そのほかの失敗": {"", "disk full", http.StatusInternalServerError, "internal_error"},
	} {
		fail := &core.FlowCopyOutput{Result: core.RunResultErrored, FailureKind: tc.kind, ErrorSummary: tc.reason}
		c, g := &fakeFlowCopier{name: "base-copy", fail: fail}, &serverGit{}
		ws, port := flowCopyServer(t, c, g)
		status, body := apiPost(t, port, flowCopyPath, `{}`)
		if status != tc.status || !strings.Contains(body, tc.code) {
			t.Errorf("%s: %d %s, want %d %s", name, status, body, tc.status, tc.code)
		}
		if !strings.Contains(body, strings.ReplaceAll(strings.ReplaceAll(tc.reason, `\`, `\\`), `"`, `\"`)) {
			t.Errorf("%s: the reason %q is missing from %s", name, tc.reason, body)
		}
		if g.calls != 0 || flowsDirExists(ws) || len(flowActivities(t, ws)) != 0 {
			t.Errorf("%s: something was written", name)
		}
	}
	ws, port := flowCopyServer(t, nil, &serverGit{})
	if status, body := apiPost(t, port, flowCopyPath, `{}`); status != http.StatusServiceUnavailable || !strings.Contains(body, "engine_unavailable") {
		t.Errorf("no copier = %d %s", status, body)
	}
	if flowsDirExists(ws) {
		t.Error("flows dir created")
	}
}
