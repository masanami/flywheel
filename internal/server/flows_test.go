package server

// フローの一覧と詳細の API（GET /api/v1/workspaces/{name}/flows・.../flows/{flow}）の試験。定義の読み取りは偽の口
// （core.FlowReadClient）で、本物の実行ファイルは起動しない。フローの名前は試験用のもの。

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

type fakeFlowReader struct {
	// whileReading があれば、読み取りの最中（コマンドを起動している間）に呼ぶ。
	whileReading func()
	mu           sync.Mutex
	list         core.FlowListOutput
	show         core.FlowShowOutput
	commands     [][]string
}

func (f *fakeFlowReader) ListFlows(_ context.Context, in core.ContractLaunchInput) (core.FlowListOutput, error) {
	if f.whileReading != nil {
		f.whileReading()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, in.Command)
	return f.list, nil
}

func (f *fakeFlowReader) ShowFlow(_ context.Context, in core.ContractLaunchInput) (core.FlowShowOutput, error) {
	if f.whileReading != nil {
		f.whileReading()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, in.Command)
	return f.show, nil
}

func str(s string) *string { return &s }

const flowsTestExe = "/opt/flywheel/bin/flywheel"

func flowTestListing() core.FlowListOutput {
	zero, two := 0, 2
	return core.FlowListOutput{Result: core.RunResultSucceeded, Flows: []core.FlowListEntry{
		{Name: "base", DisplayName: "基本", Source: "builtin", Kind: "builtin", OK: true, Readable: true, ProblemCount: &zero, Problems: []core.FlowProblem{},
			Purpose: str("implement"), Engine: str("claude"), Version: str("v1"), SystemDisplayName: str("基本"), Description: "説明"},
		{Name: "mine", DisplayName: "自分の", Source: "workspace", Kind: "new", Layout: "folder", OK: true, Readable: true, ProblemCount: &zero, Problems: []core.FlowProblem{},
			DerivedFrom:  &core.FlowDerivedFrom{Name: "base", DisplayName: "基本", ContentSHA256: "0123456789abcdef"},
			DerivedState: str("found"), Diff: &core.FlowListDiff{State: "changed", Removed: []string{"a"}, Added: []string{}, Changed: []string{"b"}}},
		{Name: "bad", DisplayName: "bad", Source: "workspace", Kind: "new", OK: false, Readable: true, ProblemCount: &two,
			Problems: []core.FlowProblem{{File: "bad.yaml", Line: func() *int { n := 3; return &n }(), Message: "x"}, {File: "bad.yaml", Message: "y"}}},
		{Name: "unchecked", DisplayName: "unchecked", Source: "workspace", Kind: "new", OK: false, UncheckedReason: str("プラグインが見つからない"), Problems: []core.FlowProblem{}},
	}}
}

func flowTestShow() core.FlowShowOutput {
	review, run := "review", "quality-gate"
	value := 3.0
	return core.FlowShowOutput{Result: core.RunResultSucceeded, Doc: &core.FlowShowDoc{
		Name: "mine", Check: core.FlowShowCheck{OK: true, Problems: []core.FlowProblem{}},
		Limits: []core.FlowShowLimit{{Name: "loop", Value: 3}},
		Steps: []core.FlowShowStep{
			{ID: "pick", Kind: "select", SelectValue: "$steps.x.y", Transitions: []core.FlowShowTransition{
				{Outcome: "yes", FlowShowTarget: core.FlowShowTarget{ToKind: "step", To: "only-yes"}},
				{Outcome: "no", FlowShowTarget: core.FlowShowTarget{ToKind: "step", To: "check"}}}},
			{ID: "only-yes", Kind: "gate", ContractKind: &review, Transitions: []core.FlowShowTransition{
				{Outcome: "back", FlowShowTarget: core.FlowShowTarget{ToKind: "goto", To: "pick", Limit: &core.FlowShowLimitRef{Name: "loop", Value: &value},
					Exhausted: &core.FlowShowTarget{ToKind: "fail", Reason: "尽きた"}}},
				{Outcome: "go", FlowShowTarget: core.FlowShowTarget{ToKind: "step", To: "check"}}}},
			{ID: "check", Kind: "command", Run: &run},
		}}}
}

func flowsServer(t *testing.T, reader *fakeFlowReader) (ws string, port int) {
	t.Helper()
	ws = initWorkspace(t)
	srv, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if reader != nil {
		srv.SetFlowReader(reader, flowsTestExe)
	}
	return ws, port
}

// 一覧: フローごとの欄を返す。派生元・差の一言・検査の結果（誤り N 件・検査できない理由）・複製できるか・用途と対象の AI・主の AI。
func TestFlowsListAPI(t *testing.T) {
	r := &fakeFlowReader{list: flowTestListing()}
	_, port := flowsServer(t, r)
	code, body := apiGet(t, port, "/api/v1/workspaces/w/flows")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	doc := decodeMap(t, body)
	if doc["primary_engine"] != "claude" {
		t.Errorf("primary_engine = %v", doc["primary_engine"])
	}
	byName := map[string]map[string]any{}
	for _, f := range doc["flows"].([]any) {
		m := f.(map[string]any)
		byName[m["name"].(string)] = m
	}
	if len(byName) != 4 {
		t.Fatalf("flows = %v", doc["flows"])
	}
	base, mine, bad, unchecked := byName["base"], byName["mine"], byName["bad"], byName["unchecked"]
	if base["custom"] != false || base["purpose"] != "implement" || base["engine"] != "claude" || base["version"] != "v1" || base["copyable"] != true || base["derived"] != nil {
		t.Errorf("base = %v", base)
	}
	if mine["custom"] != true || mine["diff_summary"] != "外した: a／変えた: b" {
		t.Errorf("mine = %v", mine)
	}
	if d := mine["derived"].(map[string]any); d["name"] != "base" || d["display_name"] != "基本" || d["found"] != true || d["hash_short"] != "01234567" || d["readable"] != true {
		t.Errorf("mine derived = %v", d)
	}
	if c := bad["check"].(map[string]any); c["status"] != "errors" || c["error_count"] != float64(2) || len(c["problems"].([]any)) != 2 || bad["copyable"] != false {
		t.Errorf("bad check = %v", bad["check"])
	}
	if c := unchecked["check"].(map[string]any); c["status"] != "unchecked" || c["unchecked_reason"] != "プラグインが見つからない" || c["error_count"] != nil {
		t.Errorf("unchecked check = %v", unchecked["check"])
	}
	// 宣言（connectors.json）が無いワークスペースなので、使われ方は「宣言を読めない」。
	if u := mine["usage"].(map[string]any); u["state"] != "declaration_unreadable" {
		t.Errorf("usage = %v", u)
	}
	// 読み取りの口は、組み立てで渡された実行ファイルの flow list を、このワークスペースへ向けて起動する。
	if len(r.commands) != 1 || r.commands[0][0] != flowsTestExe || strings.Join(r.commands[0][1:3], " ") != "flow list" {
		t.Errorf("commands = %q", r.commands)
	}
}

// 一覧の各件に、core が決めた短い成績（デフォルトの組でいちばん新しい実行の行・途中・定義を変える前）が載る。
// 回したことの無いフロー・フルの組だけで回したフロー・タスクを実装するフローでないフローは null。既存の欄は変わらない。
func TestFlowsListAPI_ShortBenchmark(t *testing.T) {
	listing := flowTestListing()
	listing.Flows[0].SHA256 = strings.Repeat("a", 64)
	r := &fakeFlowReader{list: listing}
	ws, port := flowsServer(t, r)
	// base: デフォルトの組を 2 回回した（古い実行は無視され、新しい実行は途中・定義が違う）。
	coretest.InsertBenchmarkFlowRun(t, ws, "default", "finished", "base", strings.Repeat("a", 64), 5, 0)
	coretest.InsertBenchmarkFlowRun(t, ws, "default", "running", "base", strings.Repeat("b", 64), 2, 1)
	// mine: フルの組だけで回した。
	coretest.InsertBenchmarkFlowRun(t, ws, "full", "finished", "mine", strings.Repeat("c", 64), 1, 0)
	code, body := apiGet(t, port, "/api/v1/workspaces/w/flows")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	byName := map[string]map[string]any{}
	for _, f := range decodeMap(t, body)["flows"].([]any) {
		m := f.(map[string]any)
		byName[m["name"].(string)] = m
	}
	want := map[string]any{
		"before_definition_change":   true,
		"cost_per_trial_usd":         2.0,
		"duration_seconds_per_trial": 60.0,
		"in_progress":                true,
		"passed":                     2.0,
		"run_id":                     "BM-2",
		"trials":                     3.0,
	}
	if got := byName["base"]["benchmark"]; !reflect.DeepEqual(got, want) {
		t.Errorf("base benchmark = %v, want %v", got, want)
	}
	for _, name := range []string{"mine", "bad", "unchecked"} {
		if v, ok := byName[name]["benchmark"]; !ok || v != nil {
			t.Errorf("%s benchmark = %v (present %v), want null", name, v, ok)
		}
	}
	if byName["base"]["display_name"] != "基本" || byName["base"]["purpose"] != "implement" {
		t.Errorf("existing fields changed: %v", byName["base"])
	}
}

// 詳細: 一覧の行と同じ形の flow に、検査の結果・上限・ステップ（行き先・外せない線・品質ゲート・条件つき）が付く。
func TestFlowDetailAPI(t *testing.T) {
	r := &fakeFlowReader{list: flowTestListing(), show: flowTestShow()}
	_, port := flowsServer(t, r)
	code, body := apiGet(t, port, "/api/v1/workspaces/w/flows/mine")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	doc := decodeMap(t, body)
	if doc["readable"] != true || doc["flow"].(map[string]any)["name"] != "mine" || doc["check"].(map[string]any)["status"] != "pass" {
		t.Errorf("doc = %v", doc)
	}
	steps := map[string]map[string]any{}
	for _, s := range doc["steps"].([]any) {
		m := s.(map[string]any)
		steps[m["id"].(string)] = m
	}
	if steps["only-yes"]["locked"] != true || steps["only-yes"]["condition"] != "pick（$steps.x.y）が yes のとき" || steps["only-yes"]["quality_gate"] != false {
		t.Errorf("only-yes = %v", steps["only-yes"])
	}
	if steps["check"]["locked"] != false || steps["check"]["quality_gate"] != true || steps["check"]["condition"] != nil {
		t.Errorf("check = %v", steps["check"])
	}
	tr := steps["only-yes"]["transitions"].([]any)[0].(map[string]any)
	if lim := tr["limit"].(map[string]any); lim["name"] != "loop" || lim["value"] != float64(3) || tr["exhausted"].(map[string]any)["reason"] != "尽きた" {
		t.Errorf("transition = %v", tr)
	}
	if limits := doc["limits"].([]any); len(limits) != 1 {
		t.Errorf("limits = %v", limits)
	}
}

// 無い名前の詳細は 404。読み取りの口が組み込まれていなければ 503。GET 以外は受けない。
func TestFlowsAPI_Errors(t *testing.T) {
	r := &fakeFlowReader{list: flowTestListing(), show: flowTestShow()}
	_, port := flowsServer(t, r)
	if code, body := apiGet(t, port, "/api/v1/workspaces/w/flows/nope"); code != http.StatusNotFound || !strings.Contains(body, "not_found") {
		t.Errorf("unknown flow = %d %s", code, body)
	}
	if code, _ := apiGet(t, port, "/api/v1/workspaces/nope/flows"); code != http.StatusNotFound {
		t.Errorf("unknown workspace = %d", code)
	}
	failing := &fakeFlowReader{list: core.FlowListOutput{Result: core.RunResultErrored, ErrorSummary: "boom"}}
	_, port2 := flowsServer(t, failing)
	if code, body := apiGet(t, port2, "/api/v1/workspaces/w/flows"); code != http.StatusInternalServerError || !strings.Contains(body, "internal_error") {
		t.Errorf("failed read = %d %s", code, body)
	}
	_, port3 := flowsServer(t, nil)
	if code, body := apiGet(t, port3, "/api/v1/workspaces/w/flows"); code != http.StatusServiceUnavailable || !strings.Contains(body, "engine_unavailable") {
		t.Errorf("no reader = %d %s", code, body)
	}
}

// 読むだけ: 一覧と詳細を呼んでも、ストアの全状態（課題・タスク・作業ログ）と委譲先の宣言は変わらない。
func TestFlowsAPI_DoNotChangeTheStoreOrTheDeclaration(t *testing.T) {
	r := &fakeFlowReader{list: flowTestListing(), show: flowTestShow()}
	ws, port := flowsServer(t, r)
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "t", DoneCriteria: "d"}); err != nil {
		t.Fatal(err)
	}
	decl := filepath.Join(ws, ".flywheel", "connectors.json")
	if err := os.WriteFile(decl, []byte(`{"version": 1, "human_question_kinds": [], "connectors": [], "repos": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	declBefore, _ := os.ReadFile(decl)
	before, _, err := st.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		for _, p := range []string{"/api/v1/workspaces/w/flows", "/api/v1/workspaces/w/flows/mine"} {
			if code, body := apiGet(t, port, p); code != http.StatusOK {
				t.Fatalf("%s = %d %s", p, code, body)
			}
		}
	}
	after, _, err := st.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	declAfter, _ := os.ReadFile(decl)
	_ = st.Close()
	if !bytes.Equal(before, after) {
		t.Errorf("the store changed")
	}
	if !bytes.Equal(declBefore, declAfter) {
		t.Errorf("connectors.json changed")
	}
}

// 定義を読む間（読み取りのコマンドが動いている間）は、ワークスペースのストアの借りを持たない
// （持つと、ストアを開き直す・閉じる要求が待ち、同じワークスペースのほかの要求を待たせる）。
func TestFlowsAPI_DoNotHoldTheStoreLeaseWhileReading(t *testing.T) {
	var held []string
	var srv *Server
	r := &fakeFlowReader{list: flowTestListing(), show: flowTestShow()}
	r.whileReading = func() {
		e := srv.fleet.byName["w"]
		if !e.mu.TryLock() { // 借り（RLock）が残っていれば取れない
			held = append(held, "lease held")
			return
		}
		e.mu.Unlock()
	}
	ws := initWorkspace(t)
	var port int
	srv, port = startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	srv.SetFlowReader(r, flowsTestExe)
	for _, p := range []string{"/api/v1/workspaces/w/flows", "/api/v1/workspaces/w/flows/mine"} {
		if code, body := apiGet(t, port, p); code != http.StatusOK {
			t.Fatalf("%s = %d %s", p, code, body)
		}
	}
	if len(held) != 0 {
		t.Errorf("the store lease was held while reading: %v", held)
	}
}
