package cli

// 画面の保存の API（POST /api/v1/workspaces/{name}/flows/{flow}/save）を、本物の保存の口（`flow save` を子として起動する internal/invoker と
// internal/flow）・本物の Git・実ストアで通しで確かめる。Host・Origin・CSRF の検査は internal/server の試験が持つ。

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

type saveReply struct {
	Unchanged bool   `json:"unchanged"`
	Version   string `json:"version"`
	Changes   []struct {
		Item   string  `json:"item"`
		Path   *string `json:"path"`
		Before *string `json:"before"`
		After  *string `json:"after"`
	} `json:"changes"`
	Commit struct {
		Commit  *string `json:"commit"`
		Detail  *string `json:"detail"`
		Outcome string  `json:"outcome"`
	} `json:"commit"`
}

type savedFlow struct {
	name    string
	dir     string
	step    string // プロンプトのあるステップ
	prompt  string // そのプロンプトのファイル（絶対パス）
	version string
}

// copiedFlow は reflect を複製し、プロンプトのあるステップと読んだバージョンを返す。
func (e *flowCopyEnv) copiedFlow() *savedFlow {
	e.t.Helper()
	r := e.copyOK("reflect")
	f := &savedFlow{name: r.Name, dir: filepath.Join(e.ws, ".flywheel", "flows", r.Name)}
	out, errOut, code := e.flow("show", r.Name)
	var show struct {
		Version string `json:"definition_version"`
		Steps   []struct {
			ID     string `json:"id"`
			Prompt *struct {
				Path string `json:"path"`
			} `json:"prompt"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil || code != 0 {
		e.t.Fatalf("show: %d %v %s", code, err, errOut)
	}
	for _, s := range show.Steps {
		if s.Prompt != nil {
			f.step, f.prompt = s.ID, filepath.Join(f.dir, filepath.FromSlash(s.Prompt.Path))
			break
		}
	}
	f.version = show.Version
	if f.step == "" || f.version == "" {
		e.t.Fatalf("no llm step or version:\n%s", out)
	}
	return f
}

// copiedVersion は flow show の definition_version。
func (e *flowCopyEnv) copiedVersion(f *savedFlow) string {
	e.t.Helper()
	out, errOut, code := e.flow("show", f.name)
	var show struct {
		Version string `json:"definition_version"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil || code != 0 {
		e.t.Fatalf("show: %d %v %s", code, err, errOut)
	}
	return show.Version
}

func (e *flowCopyEnv) save(name, body string) (int, string) {
	e.t.Helper()
	return e.do("POST", "/api/v1/workspaces/w/flows/"+name+"/save", body)
}

func (e *flowCopyEnv) saveOK(f *savedFlow, body string) saveReply {
	e.t.Helper()
	status, out := e.save(f.name, body)
	if status != http.StatusOK {
		e.t.Fatalf("save = %d %s", status, out)
	}
	var r saveReply
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *flowCopyEnv) flowLogEntries(action string) []map[string]any {
	e.t.Helper()
	doc := runJSON(e.t, e.ws, "log")
	entries, _ := doc["activities"].([]any)
	if entries == nil {
		entries, _ = doc["log"].([]any)
	}
	var found []map[string]any
	for _, x := range entries {
		if m, _ := x.(map[string]any); m["entity"] == "flow" && m["action"] == action {
			found = append(found, m)
		}
	}
	return found
}

func (e *flowCopyEnv) commitCount() int {
	e.t.Helper()
	return len(strings.Fields(gitIn(e.t, e.ws, "rev-list", "HEAD")))
}

// 本文: 読んだバージョン + プロンプト + ステップの上限。
func saveBody(f *savedFlow, step map[string]any, limits map[string]any) string {
	b := map[string]any{"version": f.version}
	if step != nil {
		b["steps"] = map[string]any{f.step: step}
	}
	if limits != nil {
		b["limits"] = limits
	}
	out, _ := json.Marshal(b)
	return string(out)
}

// AC-56482712・AC-7020e8d6・AC-25a61392・AC-0fc3a59a・AC-04d4b2bd・AC-b6145ef9・AC-ed2a960f・AC-a75fe7ac・AC-53b928c9・AC-15eb1f3a・AC-e26121d6・AC-cfae9071・
// AC-3c925534・AC-3cd15289・AC-a09ac4bf・AC-59c96338: 1 回の保存で複数を直すと、直した全部が書かれ、作業ログは 1 件・コミットは 1 つ増え、
// コミットは書いたファイルだけ（オーナーのほかの変更を含まない・push しない）。作業ログは flow_edit で、上限の前後・プロンプトのパスとハッシュを持ち全文を持たない。
func TestFlowSaveAPI_SavesSeveralItemsInOneLogEntryAndOneCommitOfOnlyTheWrittenFiles(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	if err := os.WriteFile(filepath.Join(e.ws, "notes.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, "staged.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.ws, "add", "staged.txt")
	remoteBefore := gitIn(t, e.ws, "ls-remote", "origin")
	logBefore := len(e.flowLogEntries("flow_edit"))
	other := e.copyOK("reflect").Name
	otherDir := filepath.Join(e.ws, ".flywheel", "flows", other)
	otherBefore := snapshotTree(t, otherDir)
	commitsBefore := e.commitCount()

	const text = "SAVED PROMPT TEXT UNIQUE-9f3\n"
	r := e.saveOK(f, saveBody(f, map[string]any{"prompt": text, "budget_usd": 7.5}, nil))

	if got, _ := os.ReadFile(f.prompt); string(got) != text {
		t.Errorf("prompt = %q", got)
	}
	yaml, _ := os.ReadFile(filepath.Join(f.dir, "flow.yaml"))
	if !strings.Contains(string(yaml), "budget_usd: 7.5") {
		t.Errorf("flow.yaml lacks the new budget:\n%s", yaml)
	}
	if r.Unchanged || r.Version == f.version || len(r.Changes) != 2 || r.Commit.Outcome != "committed" || r.Commit.Commit == nil {
		t.Fatalf("reply = %+v", r)
	}
	if e.commitCount() != commitsBefore+1 {
		t.Errorf("commits %d -> %d, want +1", commitsBefore, e.commitCount())
	}
	if head := gitIn(t, e.ws, "rev-parse", "HEAD"); !strings.HasPrefix(head, *r.Commit.Commit) {
		t.Errorf("HEAD %s, reply %s", head, *r.Commit.Commit)
	}
	if msg := gitIn(t, e.ws, "log", "-1", "--format=%s"); msg != "chore(flywheel): flow "+f.name+" "+f.step+".prompt "+f.step+".budget_usd" {
		t.Errorf("message = %q", msg)
	}
	files := strings.Fields(gitIn(t, e.ws, "show", "--name-only", "--format=", "HEAD"))
	want := []string{".flywheel/flows/" + f.name + "/flow.yaml"}
	rel, _ := filepath.Rel(e.ws, f.prompt)
	want = append(want, filepath.ToSlash(rel))
	slices.Sort(want)
	slices.Sort(files)
	if !slices.Equal(files, want) {
		t.Errorf("committed %v, want %v", files, want)
	}
	if staged := gitIn(t, e.ws, "diff", "--cached", "--name-only"); staged != "staged.txt" {
		t.Errorf("staged = %q", staged)
	}
	if st := gitIn(t, e.ws, "status", "--porcelain", "--", "notes.txt"); st != "?? notes.txt" {
		t.Errorf("notes.txt = %q", st)
	}
	if after := gitIn(t, e.ws, "ls-remote", "origin"); after != remoteBefore {
		t.Errorf("pushed: %s -> %s", remoteBefore, after)
	}
	if !slices.Equal(otherBefore, snapshotTree(t, otherDir)) {
		t.Error("another flow changed")
	}

	entries := e.flowLogEntries("flow_edit")
	if len(entries) != logBefore+1 {
		t.Fatalf("flow_edit entries %d -> %d", logBefore, len(entries))
	}
	a := entries[len(entries)-1]
	b, _ := json.Marshal(a)
	after, _ := a["after"].(map[string]any)
	before, _ := a["before"].(map[string]any)
	if a["channel"] != "ui" || after["flow"] != f.name || before["flow"] != f.name {
		t.Errorf("entry = %s", b)
	}
	if strings.Contains(string(b), "UNIQUE-9f3") {
		t.Errorf("the log has the prompt text: %s", b)
	}
	p, _ := after[f.step+".prompt"].(map[string]any)
	pb, _ := before[f.step+".prompt"].(map[string]any)
	if p["path"] != filepath.ToSlash(rel) || len(p["sha256"].(string)) != 64 || pb["sha256"] == p["sha256"] {
		t.Errorf("prompt entry = %v / %v", pb, p)
	}
	if after[f.step+".budget_usd"] != "7.5" || before[f.step+".budget_usd"] == nil {
		t.Errorf("budget entry = %v / %v", before, after)
	}
}

// promptSteps は複製したフローのプロンプトのあるステップ（id → プロンプトのファイルの絶対パス）を、定義の順に返す。
func (e *flowCopyEnv) promptSteps(f *savedFlow) (ids []string, paths map[string]string) {
	e.t.Helper()
	out, errOut, code := e.flow("show", f.name)
	var show struct {
		Steps []struct {
			ID     string `json:"id"`
			Prompt *struct {
				Path string `json:"path"`
			} `json:"prompt"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil || code != 0 {
		e.t.Fatalf("show: %d %v %s", code, err, errOut)
	}
	paths = map[string]string{}
	for _, s := range show.Steps {
		if s.Prompt != nil {
			ids = append(ids, s.ID)
			paths[s.ID] = filepath.Join(f.dir, filepath.FromSlash(s.Prompt.Path))
		}
	}
	return ids, paths
}

// AC-56482712・AC-7020e8d6・AC-25a61392: 1 回の保存で複数のステップ（プロンプトを持つ 2 つのステップのプロンプトと上限、limits の値）を直すと、
// 直した全部のファイルと値が書かれ、作業ログ flow_edit はちょうど 1 件・コミットはちょうど 1 つ増え、コミットは書いたファイルだけで、
// メッセージは変えた全項目を並べた形になる。
func TestFlowSaveAPI_SavesSeveralStepsInOneLogEntryAndOneCommit(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	ids, paths := e.promptSteps(f)
	if len(ids) < 2 {
		t.Fatalf("the copied flow has %d prompt steps, want at least 2", len(ids))
	}
	s1, s2 := ids[0], ids[1]
	logBefore := len(e.flowLogEntries("flow_edit"))
	commitsBefore := e.commitCount()

	const t1, t2 = "STEP ONE PROMPT UNIQUE-a1\n", "STEP TWO PROMPT UNIQUE-b2\n"
	body, _ := json.Marshal(map[string]any{
		"version": f.version,
		"steps": map[string]any{
			s1: map[string]any{"prompt": t1, "budget_usd": 7.5},
			s2: map[string]any{"prompt": t2, "timeout": "37m"},
		},
		"limits": map[string]any{"open_pr": 4},
	})
	r := e.saveOK(f, string(body))

	for id, want := range map[string]string{s1: t1, s2: t2} {
		if got, _ := os.ReadFile(paths[id]); string(got) != want {
			t.Errorf("prompt of %s = %q", id, got)
		}
	}
	yaml, _ := os.ReadFile(filepath.Join(f.dir, "flow.yaml"))
	for _, want := range []string{"budget_usd: 7.5", "open_pr: 4"} {
		if !strings.Contains(string(yaml), want) {
			t.Errorf("flow.yaml lacks %q:\n%s", want, yaml)
		}
	}
	items := []string{s1 + ".prompt", s1 + ".budget_usd", s2 + ".prompt", s2 + ".timeout", "limits.open_pr"}
	if r.Unchanged || r.Commit.Outcome != "committed" || r.Commit.Commit == nil || len(r.Changes) != len(items) {
		t.Fatalf("reply = %+v", r)
	}
	if e.commitCount() != commitsBefore+1 {
		t.Errorf("commits %d -> %d, want +1", commitsBefore, e.commitCount())
	}
	var wantFiles []string
	wantFiles = append(wantFiles, ".flywheel/flows/"+f.name+"/flow.yaml")
	for _, id := range []string{s1, s2} {
		rel, _ := filepath.Rel(e.ws, paths[id])
		wantFiles = append(wantFiles, filepath.ToSlash(rel))
	}
	files := strings.Fields(gitIn(t, e.ws, "show", "--name-only", "--format=", "HEAD"))
	slices.Sort(wantFiles)
	slices.Sort(files)
	if !slices.Equal(files, wantFiles) {
		t.Errorf("committed %v, want %v", files, wantFiles)
	}
	msg := gitIn(t, e.ws, "log", "-1", "--format=%s")
	if !strings.HasPrefix(msg, "chore(flywheel): flow "+f.name+" ") {
		t.Errorf("message = %q", msg)
	}
	for _, it := range items {
		if !strings.Contains(msg, it) {
			t.Errorf("message %q lacks the item %s", msg, it)
		}
	}

	entries := e.flowLogEntries("flow_edit")
	if len(entries) != logBefore+1 {
		t.Fatalf("flow_edit entries %d -> %d", logBefore, len(entries))
	}
	a := entries[len(entries)-1]
	raw, _ := json.Marshal(a)
	after, _ := a["after"].(map[string]any)
	before, _ := a["before"].(map[string]any)
	if strings.Contains(string(raw), "UNIQUE-a1") || strings.Contains(string(raw), "UNIQUE-b2") {
		t.Errorf("the log has the prompt text: %s", raw)
	}
	for _, it := range items {
		if after[it] == nil || before[it] == nil {
			t.Errorf("log item %s: before %v after %v", it, before[it], after[it])
		}
	}
	if after[s1+".budget_usd"] != "7.5" || after[s2+".timeout"] != "37m0s" || after["limits.open_pr"] != "4" {
		t.Errorf("log after = %v", after)
	}
}

// AC-80f79cd2・AC-0705c785・AC-41eb9e20・AC-379ad4af: 中身の変わらない保存は、ファイルを書かず、作業ログもコミットも増やさず、commit は unchanged。
func TestFlowSaveAPI_AnUnchangedSaveWritesNothing(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	cur, _ := os.ReadFile(f.prompt)
	commits, logs := e.commitCount(), len(e.flowLogEntries("flow_edit"))
	before := snapshotTree(t, f.dir)
	r := e.saveOK(f, saveBody(f, map[string]any{"prompt": string(cur)}, nil))
	if !r.Unchanged || r.Commit.Outcome != "unchanged" || r.Version != f.version {
		t.Errorf("reply = %+v", r)
	}
	if e.commitCount() != commits || len(e.flowLogEntries("flow_edit")) != logs || !slices.Equal(before, snapshotTree(t, f.dir)) {
		t.Error("an unchanged save wrote something")
	}
}

// AC-5ec8cf95: バージョンが違えば、何も書かずに 409。
func TestFlowSaveAPI_AStaleVersionIsAConflict(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	commits, logs, before := e.commitCount(), len(e.flowLogEntries("flow_edit")), snapshotTree(t, f.dir)
	f.version = "stale"
	status, body := e.save(f.name, saveBody(f, map[string]any{"prompt": "X\n"}, nil))
	if status != http.StatusConflict || !strings.Contains(body, `"conflict"`) {
		t.Errorf("= %d %s", status, body)
	}
	if e.commitCount() != commits || len(e.flowLogEntries("flow_edit")) != logs || !slices.Equal(before, snapshotTree(t, f.dir)) {
		t.Error("a conflicting save wrote something")
	}
}

// AC-ceacdd6e・AC-dd1b0477・AC-6fc8f3b9・AC-4aabcc95・AC-651865dd・AC-37f8bce8・AC-70d99f81: 並びの変更・受け付けない欄・システムのフロー・
// 1 ファイルの定義への保存は、何も書かずに 400。
func TestFlowSaveAPI_RefusalsAre400AndWriteNothing(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	single := filepath.Join(e.ws, ".flywheel", "flows", "single.yaml")
	if err := os.WriteFile(single, []byte("schema: harness.workflow/v1\nid: single\nsteps: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commits, logs := e.commitCount(), len(e.flowLogEntries("flow_edit"))
	before := snapshotTree(t, filepath.Join(e.ws, ".flywheel"))
	v := `"version":"` + f.version + `"`
	cases := map[string]struct{ flow, body string }{
		"a step that is not in the definition": {f.name, `{` + v + `,"steps":{"no-such-step":{"prompt":"x"}}}`},
		"a removed step (null)":                {f.name, `{` + v + `,"steps":{"` + f.step + `":null}}`},
		"on":                                   {f.name, `{` + v + `,"steps":{"` + f.step + `":{"on":{"resolved":"done"}}}}`},
		"when":                                 {f.name, `{` + v + `,"steps":{"` + f.step + `":{"when":"x"}}}`},
		"an unknown top-level field":           {f.name, `{` + v + `,"display_name":"x"}`},
		"a null limit":                         {f.name, `{` + v + `,"limits":{"rework":null}}`},
		"the system flow":                      {"ticket", `{` + v + `,"steps":{"` + f.step + `":{"prompt":"x"}}}`},
		"a single-file definition":             {"single", `{` + v + `,"steps":{}}`},
	}
	for name, c := range cases {
		if status, body := e.save(c.flow, c.body); status != http.StatusBadRequest || !strings.Contains(body, "validation_failed") {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	if e.commitCount() != commits || len(e.flowLogEntries("flow_edit")) != logs || !slices.Equal(before, snapshotTree(t, filepath.Join(e.ws, ".flywheel"))) {
		t.Error("a refused save wrote something")
	}
}

// AC-cde11fff・AC-8b7cf03f・AC-da81c580・AC-95891b4b・AC-38e0de9c: 保存した後の定義が検査を通らないときは、何も書かず 400 で、本文に誤りの一覧（ファイル・行・文）。
func TestFlowSaveAPI_ADefinitionThatFailsTheCheckIsNotSavedAndTheProblemsAreReturned(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	// @big が指すサブエージェントの定義が上限を超えると、検査の誤りになる（定義を置くとバージョンが変わるので読み直す）。
	if err := os.MkdirAll(filepath.Join(f.dir, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "agents", "big.md"), []byte("---\nname: big\ndescription: d\n---\n"+strings.Repeat("a", workflow.AgentsArgMaxLen)), 0o644); err != nil {
		t.Fatal(err)
	}
	f.version = e.copiedVersion(f)
	commits, logs, before := e.commitCount(), len(e.flowLogEntries("flow_edit")), snapshotTree(t, f.dir)
	status, body := e.save(f.name, saveBody(f, map[string]any{"prompt": "@big を呼ぶ\n"}, nil))
	if status != http.StatusBadRequest {
		t.Fatalf("= %d %s", status, body)
	}
	var doc struct {
		Error struct {
			Code     string `json:"code"`
			Problems []struct {
				File    string `json:"file"`
				Line    *int   `json:"line"`
				Message string `json:"message"`
			} `json:"problems"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil || doc.Error.Code != "validation_failed" || len(doc.Error.Problems) == 0 {
		t.Fatalf("body = %s (%v)", body, err)
	}
	if p := doc.Error.Problems[0]; p.File == "" || p.Message == "" || !strings.Contains(p.File, f.name) || strings.Contains(p.File, ".save-") {
		t.Errorf("problem = %+v", p)
	}
	if e.commitCount() != commits || len(e.flowLogEntries("flow_edit")) != logs || !slices.Equal(before, snapshotTree(t, f.dir)) {
		t.Error("a failing definition was saved")
	}
	// 検査を通らない以外の 400 には problems の欄が無い。
	_, other := e.save(f.name, `{"version":"x","bogus":1}`)
	if strings.Contains(other, "problems") {
		t.Errorf("a non-check 400 has problems: %s", other)
	}
}

// AC-28e7a667・AC-4c120523・AC-7b48570a・AC-2e38431c・AC-77da1d20・AC-5cc03c77・AC-ed65bf87・AC-c1de086d・AC-bf3774f5・AC-a5e55c5e・AC-7a4e06e4・AC-e599f7b7:
// コミットできない・しない場合も、ファイルは保存され、commit の欄が理由を言う。
func TestFlowSaveAPI_TheFilesAreSavedWhenTheCommitCannotBeMade(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(e *flowCopyEnv)
		outcome string
		detail  string
	}{
		{"not a git work tree", func(e *flowCopyEnv) { _ = os.Rename(filepath.Join(e.ws, ".git"), filepath.Join(e.ws, ".git-off")) }, "not_git", ""},
		{"ignored", func(e *flowCopyEnv) {
			// 追跡しているファイルは除外に当たらないので、追跡を外してから除外する。
			gitIn(e.t, e.ws, "rm", "-r", "-q", "--cached", ".flywheel/flows")
			gitIn(e.t, e.ws, "commit", "-q", "-m", "untrack")
			_ = os.WriteFile(filepath.Join(e.ws, ".gitignore"), []byte(".flywheel/flows/\n"), 0o644)
		}, "ignored", ""},
		{"detached HEAD", func(e *flowCopyEnv) { gitIn(e.t, e.ws, "checkout", "-q", "--detach") }, "failed", "detached"},
		{"in the middle of a rebase", func(e *flowCopyEnv) { _ = os.MkdirAll(filepath.Join(e.ws, ".git", "rebase-merge"), 0o755) }, "failed", "rebase"},
		{"in the middle of a merge", func(e *flowCopyEnv) {
			_ = os.WriteFile(filepath.Join(e.ws, ".git", "MERGE_HEAD"), []byte(gitIn(e.t, e.ws, "rev-parse", "HEAD")+"\n"), 0o644)
		}, "failed", "merge"},
		{"a hook that rejects the commit", func(e *flowCopyEnv) {
			_ = os.WriteFile(filepath.Join(e.ws, ".git", "hooks", "pre-commit"), []byte("#!/bin/sh\necho 'rejected by the test hook' >&2\nexit 1\n"), 0o755)
		}, "failed", "rejected by the test hook"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := startFlowCopyServe(t)
			f := e.copiedFlow()
			c.prepare(e)
			r := e.saveOK(f, saveBody(f, map[string]any{"prompt": "KEPT\n"}, nil))
			if got, _ := os.ReadFile(f.prompt); string(got) != "KEPT\n" {
				t.Errorf("prompt = %q", got)
			}
			if r.Commit.Outcome != c.outcome || (c.detail != "" && (r.Commit.Detail == nil || !strings.Contains(strings.ToLower(*r.Commit.Detail), c.detail))) {
				t.Errorf("commit = %+v", r.Commit)
			}
		})
	}
}

// AC-756338c9: 置き場のパスの途中にシンボリックリンクがあれば、何も書かずに 400。
func TestFlowSaveAPI_ASymlinkInThePathIsRefused(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	target := filepath.Join(e.ws, "elsewhere")
	if err := os.Rename(f.dir, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.dir); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, target)
	status, body := e.save(f.name, saveBody(f, map[string]any{"prompt": "X\n"}, nil))
	if status != http.StatusBadRequest || !slices.Equal(before, snapshotTree(t, target)) {
		t.Errorf("= %d %s", status, body)
	}
}

// 詳細の API が返す definition_version を、そのまま保存の version に使える（画面は詳細だけから保存する）。
func TestFlowSaveAPI_TheDetailCarriesTheVersionToSave(t *testing.T) {
	e := startFlowCopyServe(t)
	f := e.copiedFlow()
	status, body := e.do("GET", "/api/v1/workspaces/w/flows/"+f.name, "")
	var d struct {
		Version *string `json:"definition_version"`
	}
	if err := json.Unmarshal([]byte(body), &d); err != nil || status != http.StatusOK || d.Version == nil || *d.Version != f.version {
		t.Fatalf("detail = %d %s", status, body)
	}
}
