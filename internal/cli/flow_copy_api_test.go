package cli

// 画面の複製の API（POST /api/v1/workspaces/{name}/flows/{flow}/copy）を、本物の複製の口（`flow copy --json` を子として起動する internal/invoker と internal/flow）・本物の Git・実ストアで通しで確かめる。
// 偽の口を使った HTTP の検査（Host・Origin・CSRF・本文）は internal/server の試験が持つ。

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/server"
)

type flowCopyEnv struct {
	t      *testing.T
	ws     string
	remote string
	bin    string
	port   int
	token  string
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = os.Environ() // 本人情報と設定の隔離は startFlowCopyServe がプロセスの環境に置く
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// startFlowCopyServe は Git の作業ツリーにしたワークスペース（最初のコミットは README だけ。origin は bare）と、
// 本物の複製の口・本物の Git の口を組み立てた server を起動する。
func startFlowCopyServe(t *testing.T) *flowCopyEnv {
	t.Helper()
	// アダプターが起動する git もコミットの本人情報を必要とする（CI には無い）。利用者の設定（core.hooksPath など）も取り込まない。
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
	} {
		t.Setenv(k, v)
	}
	e := &flowCopyEnv{t: t, ws: initializedWorkspace(t), remote: filepath.Join(t.TempDir(), "origin.git"), bin: fakeFlowPlugin(t, "5.3.0")}
	gitIn(t, filepath.Dir(e.remote), "init", "-q", "--bare", "-b", "main", e.remote)
	gitIn(t, e.ws, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(e.ws, "README.md"), []byte("ws\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.ws, "add", "README.md")
	gitIn(t, e.ws, "commit", "-q", "-m", "init")
	gitIn(t, e.ws, "remote", "add", "origin", e.remote)
	gitIn(t, e.ws, "push", "-q", "origin", "main")

	ln, err := server.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(ln, []core.FleetWorkspace{{Name: "w", Path: e.ws}})
	// 複製は、この試験のバイナリ自身を `flow copy --json` の子として起動して行う（TestMain が flow の入口を受ける）。プラグインの偽は PATH の先頭に置く。
	t.Setenv("PATH", e.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	srv.SetFlowCopier(invoker.NewLauncherWithLookPath(func(name string) (string, error) { return name, nil }))
	srv.SetFlowSaver(invoker.NewLauncherWithLookPath(func(name string) (string, error) { return name, nil }))
	srv.SetFlowReader(invoker.NewLauncherWithLookPath(func(name string) (string, error) { return name, nil }), os.Args[0])
	srv.SetWorkspaceGit(git.NewWorkspace())
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	t.Cleanup(func() {
		_ = srv.Shutdown()
		<-done
	})
	e.port = ln.Addr().(*net.TCPAddr).Port
	_, page := e.do("GET", "/", "")
	m := regexp.MustCompile(`<meta name="flywheel-csrf" content="([^"]+)" />`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no CSRF value: %q", page)
	}
	e.token = m[1]
	return e
}

func (e *flowCopyEnv) do(method, path, body string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequest(method, "http://127.0.0.1:"+strconv.Itoa(e.port)+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if method == "POST" {
		req.AddCookie(&http.Cookie{Name: "flywheel_csrf_" + strconv.Itoa(e.port), Value: e.token})
		req.Header.Set(server.CSRFHeader, e.token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

type flowCopyReply struct {
	Name          string `json:"name"`
	DisplayName   string `json:"display_name"`
	PromptsCopied int    `json:"prompts_copied"`
	Source        string `json:"source"`
	Commit        struct {
		Commit  *string `json:"commit"`
		Detail  *string `json:"detail"`
		Outcome string  `json:"outcome"`
	} `json:"commit"`
}

// copyOK は {flow} を複製して成功の応答を返す。
func (e *flowCopyEnv) copyOK(source string) flowCopyReply {
	e.t.Helper()
	status, body := e.do("POST", "/api/v1/workspaces/w/flows/"+source+"/copy", `{}`)
	if status != http.StatusOK {
		e.t.Fatalf("copy %s = %d %s", source, status, body)
	}
	var r flowCopyReply
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *flowCopyEnv) flow(args ...string) (string, string, int) {
	e.t.Helper()
	return runFlowChild(e.t, flowChildEnv(e.bin), e.ws, append(args, "--workspace", e.ws)...)
}

// displayNameOf は flow list の、その名前の表示名。
func (e *flowCopyEnv) displayNameOf(name string) string {
	e.t.Helper()
	out, errOut, code := e.flow("list")
	if code != 0 {
		e.t.Fatalf("flow list: %d %s", code, errOut)
	}
	var doc struct {
		Flows []struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		} `json:"flows"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		e.t.Fatal(err)
	}
	for _, f := range doc.Flows {
		if f.Name == name {
			return f.DisplayName
		}
	}
	e.t.Fatalf("flow %s is not listed", name)
	return ""
}

// AC-a6ecf886・AC-d6613d62・AC-870394c8: 元がシステムでもカスタムでも、このワークスペースのカスタム（.flywheel/flows/<新しい名前>/）に
// 複製でき、表示名は「<元の表示名> のコピー」・「… のコピー 2」・「… のコピー 3」と空いている最小の番号になる。
func TestFlowCopyAPI_DisplayNamesAndPlaceForSystemAndCustomSources(t *testing.T) {
	e := startFlowCopyServe(t)
	base := e.displayNameOf("merge-to-default")
	for i, want := range []string{base + " のコピー", base + " のコピー 2", base + " のコピー 3"} {
		r := e.copyOK("merge-to-default")
		if r.DisplayName != want || r.Source != "merge-to-default" || r.PromptsCopied == 0 {
			t.Errorf("copy %d = %+v, want display %q", i+1, r, want)
		}
		wantName := []string{"merge-to-default-copy", "merge-to-default-copy-2", "merge-to-default-copy-3"}[i]
		if r.Name != wantName {
			t.Errorf("copy %d name = %q, want %q", i+1, r.Name, wantName)
		}
		if _, err := os.Stat(filepath.Join(e.ws, ".flywheel", "flows", r.Name, "flow.yaml")); err != nil {
			t.Errorf("%s is not in the workspace's custom flows: %v", r.Name, err)
		}
		if got := e.displayNameOf(r.Name); got != want {
			t.Errorf("flow list display name of %s = %q, want %q", r.Name, got, want)
		}
	}
	// 元がカスタム（上で作ったコピー）でも、同じ置き場へ複製できる。
	r := e.copyOK("merge-to-default-copy")
	if r.Name != "merge-to-default-copy-copy" || r.DisplayName != base+" のコピー のコピー" {
		t.Errorf("copy of a custom flow = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(e.ws, ".flywheel", "flows", "merge-to-default-copy-copy", "flow.json")); err != nil {
		t.Errorf("custom copy: %v", err)
	}
}

// AC-0eb8d426・AC-b8cb0cc3: 複製で書いたフォルダーのファイルだけがコミットされ（追跡していないほかのファイル・ステージ済みのほかのファイルは
// コミットに入らず、ステージ済みはステージ済みのまま）、origin へは push されない。
func TestFlowCopyAPI_CommitsOnlyTheCopiedFolderAndDoesNotPush(t *testing.T) {
	e := startFlowCopyServe(t)
	if err := os.WriteFile(filepath.Join(e.ws, "notes.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, "staged.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.ws, "add", "staged.txt")
	remoteBefore := gitIn(t, e.ws, "ls-remote", "origin")
	localBefore := gitIn(t, e.ws, "rev-parse", "HEAD")

	r := e.copyOK("merge-to-default")
	if r.Commit.Outcome != "committed" || r.Commit.Commit == nil {
		t.Fatalf("commit = %+v", r.Commit)
	}
	if head := gitIn(t, e.ws, "rev-parse", "HEAD"); head == localBefore || !strings.HasPrefix(head, *r.Commit.Commit) {
		t.Errorf("HEAD = %s (before %s), reply commit %v", head, localBefore, *r.Commit.Commit)
	}
	files := strings.Fields(gitIn(t, e.ws, "show", "--name-only", "--format=", "HEAD"))
	if len(files) == 0 {
		t.Fatal("the commit has no files")
	}
	for _, f := range files {
		if !strings.HasPrefix(f, ".flywheel/flows/"+r.Name+"/") {
			t.Errorf("the commit has %s, which is not in the copied folder", f)
		}
	}
	for _, want := range []string{"flow.yaml", "flow.json"} {
		if !slices.Contains(files, ".flywheel/flows/"+r.Name+"/"+want) {
			t.Errorf("the commit lacks %s: %v", want, files)
		}
	}
	if staged := gitIn(t, e.ws, "diff", "--cached", "--name-only"); staged != "staged.txt" {
		t.Errorf("staged after the copy = %q, want only staged.txt", staged)
	}
	if st := gitIn(t, e.ws, "status", "--porcelain", "--", "notes.txt"); st != "?? notes.txt" {
		t.Errorf("notes.txt = %q, want untracked", st)
	}
	if remoteAfter := gitIn(t, e.ws, "ls-remote", "origin"); remoteAfter != remoteBefore {
		t.Errorf("origin changed (pushed):\n%s\n->\n%s", remoteBefore, remoteAfter)
	}
}

// AC-efc9f9cb: 作業ログに、元と先のフローの内部の名前が残る（経路 ui）。
func TestFlowCopyAPI_LogsTheSourceAndTheTargetName(t *testing.T) {
	e := startFlowCopyServe(t)
	r := e.copyOK("merge-to-default")
	doc := runJSON(t, e.ws, "log")
	var found []map[string]any
	entries, _ := doc["activities"].([]any)
	if entries == nil {
		entries, _ = doc["log"].([]any)
	}
	for _, x := range entries {
		m, _ := x.(map[string]any)
		if m["entity"] == "flow" {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		t.Fatalf("flow entries = %v in %v", found, doc)
	}
	a := found[0]
	after, _ := a["after"].(map[string]any)
	if a["action"] != "flow_copy" || a["channel"] != "ui" || after["from"] != "merge-to-default" || after["to"] != r.Name || after["display_name"] != r.DisplayName {
		t.Errorf("entry = %v", a)
	}
}

// AC-107bd328・AC-6f075834: 複製しても委譲先の宣言（connectors.json）は変わらず、できた直後のフローは flow check を通り、
// 作りかけ（.flywheel/flow/.copy-*）は残らない。
func TestFlowCopyAPI_LeavesTheDeclarationAloneAndTheCopyPassesTheCheck(t *testing.T) {
	e := startFlowCopyServe(t)
	decl := filepath.Join(e.ws, ".flywheel", "connectors.json")
	src := `{"version": 1, "human_question_kinds": [], "connectors": [], "repos": []}` + "\n"
	if err := os.WriteFile(decl, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"merge-to-default", "merge-to-default-copy"} {
		r := e.copyOK(source)
		if out, errOut, code := e.flow("check", r.Name); code != 0 {
			t.Errorf("flow check %s = %d\n%s%s", r.Name, code, out, errOut)
		}
	}
	if got, _ := os.ReadFile(decl); string(got) != src {
		t.Errorf("connectors.json changed: %s", got)
	}
	if m, _ := filepath.Glob(filepath.Join(e.ws, ".flywheel", "flow", ".copy-*")); len(m) != 0 {
		t.Errorf("staging left behind: %v", m)
	}
}

// AC-67a10413: Git のフックがコミットを拒んでも、複製したファイルは残り、応答の commit.outcome が failed で理由つき。
// 複製できない元（無い名前）は、何も書かずに誤りを返す。
func TestFlowCopyAPI_KeepsTheFilesWhenTheCommitIsRejectedAndWritesNothingForABadSource(t *testing.T) {
	e := startFlowCopyServe(t)
	hook := filepath.Join(e.ws, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'rejected by the test hook' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	headBefore := gitIn(t, e.ws, "rev-parse", "HEAD")
	r := e.copyOK("merge-to-default")
	if r.Commit.Outcome != "failed" || r.Commit.Detail == nil || !strings.Contains(*r.Commit.Detail, "rejected by the test hook") {
		t.Errorf("commit = %+v", r.Commit)
	}
	if _, err := os.Stat(filepath.Join(e.ws, ".flywheel", "flows", r.Name, "flow.yaml")); err != nil {
		t.Errorf("the copied file is gone: %v", err)
	}
	if head := gitIn(t, e.ws, "rev-parse", "HEAD"); head != headBefore {
		t.Errorf("HEAD moved: %s -> %s", headBefore, head)
	}
	if staged := gitIn(t, e.ws, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("the failed commit left %q staged", staged)
	}

	before := snapshotTree(t, filepath.Join(e.ws, ".flywheel", "flows"))
	status, body := e.do("POST", "/api/v1/workspaces/w/flows/no-such-flow/copy", `{}`)
	if status != http.StatusNotFound || !strings.Contains(body, "no-such-flow") {
		t.Errorf("unknown source = %d %s", status, body)
	}
	if after := snapshotTree(t, filepath.Join(e.ws, ".flywheel", "flows")); !slices.Equal(before, after) {
		t.Errorf("flows changed:\n%v\n->\n%v", before, after)
	}
}

// 同時に 2 回押されても、内部の名前も表示名も重ならない。
func TestFlowCopyAPI_ConcurrentCopiesNeverShareNames(t *testing.T) {
	e := startFlowCopyServe(t)
	const n = 4
	replies := make([]flowCopyReply, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			replies[i] = e.copyOK("merge-to-default")
		}()
	}
	wg.Wait()
	names, displays := map[string]bool{}, map[string]bool{}
	for _, r := range replies {
		names[r.Name], displays[r.DisplayName] = true, true
	}
	if len(names) != n || len(displays) != n {
		t.Errorf("duplicated names: %v / %v", names, displays)
	}
	// どの複製も自分のコミットを 1 つ作る（最初のコミット + n）。
	if count := gitIn(t, e.ws, "rev-list", "--count", "HEAD"); count != strconv.Itoa(1+n) {
		t.Errorf("commits = %s, want %d", count, 1+n)
	}
}

// 主の AI が codex のワークスペースで組み込みの ticket を複製すると、複製される元は impl-heavy-codex になる（古い名前 ticket は impl-heavy へ読み替え、Codex 主体の形を選ぶ。flywheel#1867）。応答の source と作業ログの from は
// 実際に複製した元（派生元の記録 derived_from.name と同じ impl-heavy-codex）で、頼まれた名前 ticket は作業ログの requested に残る。
func TestFlowCopyAPI_NamesTheDefinitionActuallyCopiedWhenThePrimaryEngineIsCodex(t *testing.T) {
	e := startFlowCopyServe(t)
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine": "codex"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := e.copyOK("ticket")
	if r.Source != "impl-heavy-codex" {
		t.Errorf("source = %q, want impl-heavy-codex", r.Source)
	}
	meta, err := os.ReadFile(filepath.Join(e.ws, ".flywheel", "flows", r.Name, "flow.json"))
	if err != nil || !strings.Contains(string(meta), `"name": "impl-heavy-codex"`) {
		t.Errorf("flow.json (%v) does not record impl-heavy-codex: %s", err, meta)
	}
	doc := runJSON(t, e.ws, "log")
	entries, _ := doc["activities"].([]any)
	if entries == nil {
		entries, _ = doc["log"].([]any)
	}
	for _, x := range entries {
		m, _ := x.(map[string]any)
		if m["entity"] != "flow" {
			continue
		}
		after, _ := m["after"].(map[string]any)
		if after["from"] != "impl-heavy-codex" || after["requested"] != "ticket" || after["to"] != r.Name {
			t.Errorf("after = %v", after)
		}
		return
	}
	t.Errorf("no flow entry in %v", doc)
}

// snapshotTree は dir の下のファイルの相対パスと中身の並び（dir が無ければ空）。
func snapshotTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out = append(out, rel+"\x00"+string(b))
		return nil
	})
	return out
}
