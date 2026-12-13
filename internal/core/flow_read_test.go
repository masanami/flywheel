package core

// フローの一覧と詳細の読み取り（flow_read.go）を、実ストアと偽の読み取りの口で確かめる。偽は flow list・flow show の出力の形を
// 返すだけで、本物の実行ファイルを起動しない。フローの名前は試験用のもので、本物の名前に依らない。

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fakeFlowReader struct {
	list     FlowListOutput
	show     FlowShowOutput
	err      error
	commands [][]string
}

func (f *fakeFlowReader) ListFlows(_ context.Context, in ContractLaunchInput) (FlowListOutput, error) {
	f.commands = append(f.commands, in.Command)
	return f.list, f.err
}

func (f *fakeFlowReader) ShowFlow(_ context.Context, in ContractLaunchInput) (FlowShowOutput, error) {
	f.commands = append(f.commands, in.Command)
	return f.show, f.err
}

// flowStore はフローの読み取りの口を使える（実行ファイルのパスを持つ）ワークスペースのストアを返す。
func flowStore(t *testing.T) *Store {
	t.Helper()
	s := newStoreForTest(t)
	s.SetFlowExecutable("/opt/flywheel/bin/flywheel")
	return s
}

// writeFlowConnectors は form: flow の委譲先 1 つ（操作は flows の各名前を指す）を持つ宣言を書く。
func writeFlowConnectors(t *testing.T, ws string, flows ...string) {
	t.Helper()
	var ops []string
	for i, f := range flows {
		ops = append(ops, `{"id": "op`+string(rune('a'+i))+`", "flow": "`+f+`", "interactive": false, "child_may_decide": true, "artifacts": "pr"}`)
	}
	data := `{"version": 1, "human_question_kinds": [],
  "connectors": [{"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [` + strings.Join(ops, ",") + `]}],
  "repos": [{"name": "main-repo", "remote": "o/r", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot1"]}}]}`
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func entry(name, source, kind string, ok bool) FlowListEntry {
	n := 0
	if !ok {
		n = 2
	}
	return FlowListEntry{Name: name, DisplayName: name + "-表示", Source: source, Kind: kind, OK: ok, Readable: true, ProblemCount: &n, Problems: []FlowProblem{}}
}

func usageOf(l *FlowList, name string) FlowUsage {
	for _, r := range l.Flows {
		if r.Entry.Name == name {
			return r.Usage
		}
	}
	return FlowUsage{State: "missing"}
}

func sampleFlows() []FlowListEntry {
	sys := entry("sys", "builtin", "builtin", true)
	sys.SystemDisplayName = sp("系の表示")
	idle := entry("sys-idle", "builtin", "builtin", true)
	idle.SystemDisplayName = sp("待機")
	rep := entry("rep", "workspace", "replace", true) // システムと同じ名前で置き換える定義
	rep.SystemDisplayName = sp("元の表示")
	picked := entry("picked", "workspace", "new", true)
	unreferenced := entry("unreferenced", "workspace", "new", true)
	broken := entry("broken", "workspace", "new", false)
	return []FlowListEntry{broken, idle, picked, rep, sys, unreferenced}
}

// 使われ方: 操作がシステムの名前で指す定義は「使用中」（置き換える定義はその行に出て、システムの表示名を添える）、システムに無い名前で指す定義は
// 「計画で選べる」、どの操作も指さない定義は印なし、検査を通らない定義は（指されていても）「使えない」。
func TestListFlows_UsageFromTheDeclaration(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	writeFlowConnectors(t, s.Workspace(), "sys", "rep", "picked", "broken")
	l, err := s.ListFlows(context.Background(), &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: sampleFlows()}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]FlowUsage{
		"sys":          {State: FlowUsageInUse, SystemDisplayName: "系の表示"},
		"rep":          {State: FlowUsageInUse, SystemDisplayName: "元の表示"},
		"picked":       {State: FlowUsageSelectable},
		"unreferenced": {State: FlowUsageNone},
		"sys-idle":     {State: FlowUsageNone},
		"broken":       {State: FlowUsageUnusable},
	}
	for name, w := range want {
		if got := usageOf(l, name); got != w {
			t.Errorf("%s usage = %+v, want %+v", name, got, w)
		}
	}
}

// 宣言を読めないとき（無い・検査に落ちる）、使われ方は全行「宣言を読めない」で、ほかの欄（検査・複製できるか・誤りの件数）はそのまま返す。
func TestListFlows_UnreadableDeclarationOnlyAffectsTheUsage(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(t *testing.T, ws string){
		"missing": func(*testing.T, string) {},
		"invalid": func(t *testing.T, ws string) {
			if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte(`{"version": 1, "unknown": true}`), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := flowStore(t)
			prepare(t, s.Workspace())
			l, err := s.ListFlows(context.Background(), &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: sampleFlows()}})
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range l.Flows {
				if r.Usage.State != FlowUsageDeclarationUnreadable {
					t.Errorf("%s usage = %+v", r.Entry.Name, r.Usage)
				}
				if r.Entry.Name == "broken" && (r.Copyable || r.Entry.ProblemCount == nil || *r.Entry.ProblemCount != 2) {
					t.Errorf("broken row = %+v", r)
				}
				if r.Entry.Name == "picked" && !r.Copyable {
					t.Errorf("picked is not copyable: %+v", r)
				}
			}
		})
	}
}

// 読み取りのコマンドは、同じ実行ファイルの flow list・flow show を、このワークスペースを --workspace に渡して起動する。
// 主の AI は宣言（agent.json）から返す（宣言が読めなければ claude）。
func TestListFlowsAndShowFlow_Commands(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	r := &fakeFlowReader{
		list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{entry("alpha", "workspace", "new", true)}},
		show: FlowShowOutput{Result: RunResultSucceeded, Doc: &FlowShowDoc{Name: "alpha", Check: FlowShowCheck{OK: true}}},
	}
	l, err := s.ListFlows(context.Background(), r)
	if err != nil || l.PrimaryEngine != "claude" {
		t.Fatalf("list = %+v err %v", l, err)
	}
	if _, err := s.ShowFlow(context.Background(), r, "alpha"); err != nil {
		t.Fatal(err)
	}
	ws := s.Workspace()
	want := [][]string{
		{"/opt/flywheel/bin/flywheel", "flow", "list", "--workspace", ws},
		{"/opt/flywheel/bin/flywheel", "flow", "list", "--workspace", ws},
		{"/opt/flywheel/bin/flywheel", "flow", "show", "--workspace", ws, "alpha"},
	}
	if !reflect.DeepEqual(r.commands, want) {
		t.Errorf("commands = %q\nwant %q", r.commands, want)
	}
}

// 読めなかった（起動できない・失敗・実行ファイルのパスが無い）ときは ErrFlowReadFailed。無い名前の詳細は ErrNotFound。
func TestShowFlow_Failures(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	ok := FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{entry("alpha", "workspace", "new", true)}}
	for name, r := range map[string]*fakeFlowReader{
		"list failed":  {list: FlowListOutput{Result: RunResultErrored, ErrorSummary: "boom"}},
		"launch error": {err: errors.New("no")},
		"show failed":  {list: ok, show: FlowShowOutput{Result: RunResultMalformed}},
	} {
		if _, err := s.ShowFlow(context.Background(), r, "alpha"); !errors.Is(err, ErrFlowReadFailed) {
			t.Errorf("%s: err = %v, want ErrFlowReadFailed", name, err)
		}
	}
	if _, err := s.ShowFlow(context.Background(), &fakeFlowReader{list: ok}, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown name: err = %v, want ErrNotFound", err)
	}
	bare := newStoreForTest(t) // 実行ファイルのパスを渡していない
	if _, err := bare.ListFlows(context.Background(), &fakeFlowReader{list: ok}); !errors.Is(err, ErrFlowReadFailed) {
		t.Errorf("no executable: err = %v, want ErrFlowReadFailed", err)
	}
}

// 差の一言: 差なし・外した・足した・変えた（あるものだけ「／」でつなぐ）・派生元を読めません。派生元の記録が無ければ空。
func TestFlowDiffSummary(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		diff *FlowListDiff
		want string
	}{
		"no record":  {nil, ""},
		"same":       {&FlowListDiff{State: "same"}, "差なし"},
		"removed":    {&FlowListDiff{State: "changed", Removed: []string{"a", "b"}}, "外した: a、b"},
		"added":      {&FlowListDiff{State: "changed", Added: []string{"c"}}, "足した: c"},
		"changed":    {&FlowListDiff{State: "changed", Changed: []string{"d"}}, "変えた: d"},
		"all":        {&FlowListDiff{State: "changed", Removed: []string{"a"}, Added: []string{"c"}, Changed: []string{"d"}}, "外した: a／足した: c／変えた: d"},
		"unreadable": {&FlowListDiff{State: "unreadable"}, "派生元を読めません"},
	} {
		if got := flowDiffSummary(tc.diff); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// 派生元の欄: 見つかれば、いまの表示名とバージョン。見つからなければ、記録の表示名と内部の名前。ハッシュは先頭 8 文字。
func TestListFlows_DerivedColumns(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	base := entry("base", "builtin", "builtin", true)
	base.DisplayName, base.Version = "いまの基本", sp("v1")
	changed := true
	child := entry("child", "workspace", "new", true)
	child.DerivedFrom = &FlowDerivedFrom{Name: "base", DisplayName: "記録の基本", ContentSHA256: "0123456789abcdef"}
	child.DerivedState, child.DerivedChanged = sp("found"), &changed
	child.Diff = &FlowListDiff{State: "changed", Changed: []string{"x"}}
	lost := entry("lost", "workspace", "new", true)
	lost.DerivedFrom = &FlowDerivedFrom{Name: "gone", DisplayName: "消えた"}
	lost.DerivedState = sp("not_found")
	lost.Diff = &FlowListDiff{State: "unreadable"}
	l, err := s.ListFlows(context.Background(), &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{base, child, lost}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]FlowRow{}
	for _, r := range l.Flows {
		rows[r.Entry.Name] = r
	}
	if d := rows["child"].Derived; d == nil || d.Name != "base" || d.DisplayName != "いまの基本" || !d.Found || d.State != "found" ||
		d.Version == nil || *d.Version != "v1" || d.HashShort != "01234567" || d.Changed == nil || !*d.Changed {
		t.Errorf("child derived = %+v", d)
	}
	if rows["child"].DiffSummary != "変えた: x" || !rows["child"].Custom || rows["base"].Custom {
		t.Errorf("child = %+v", rows["child"])
	}
	if d := rows["lost"].Derived; d == nil || d.Name != "gone" || d.DisplayName != "消えた" || d.Found || d.State != "not_found" || d.HashShort != "" {
		t.Errorf("lost derived = %+v", d)
	}
	if rows["lost"].DiffSummary != "派生元を読めません" || rows["base"].Derived != nil || rows["base"].DiffSummary != "" {
		t.Errorf("rows = %+v / %+v", rows["lost"], rows["base"])
	}
}

func transition(outcome, kind, to string) FlowShowTransition {
	return FlowShowTransition{Outcome: outcome, FlowShowTarget: FlowShowTarget{ToKind: kind, To: to}}
}

// 条件つき: 始まりのステップでなく、入る遷移（自分自身からのものを除く）がすべて分岐のステップからであるステップ。条件の文は「または」でつなぐ。
// 通常のステップからも入るステップ・始まりのステップ・自分自身への遷移だけのステップは条件つきにしない。
func TestFlowConditions(t *testing.T) {
	t.Parallel()
	steps := []FlowShowStep{
		{ID: "start", Kind: "llm", Transitions: []FlowShowTransition{transition("ok", "step", "route"), transition("loop", "goto", "start")}},
		{ID: "route", Kind: "select", SelectValue: "$steps.start.target", Transitions: []FlowShowTransition{
			transition("yes", "step", "cond"), transition("maybe", "step", "cond"), transition("no", "step", "plain")}},
		{ID: "cond", Kind: "llm", Transitions: []FlowShowTransition{transition("ok", "step", "plain"), transition("again", "goto", "cond")}},
		{ID: "plain", Kind: "llm", Transitions: []FlowShowTransition{{Outcome: "fail", FlowShowTarget: FlowShowTarget{ToKind: "fail", Reason: "x",
			Exhausted: &FlowShowTarget{ToKind: "goto", To: "tail"}}}}},
		{ID: "tail", Kind: "llm"},
	}
	got := flowConditions(steps)
	want := map[string]string{
		"cond": "route（$steps.start.target）が yes のときまたはroute（$steps.start.target）が maybe のとき",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("conditions = %v\nwant %v", got, want)
	}
}

// 外せない線の印は PR・レビュー待ち・マージの 3 つだけ。品質ゲートと allow_pr_merge の llm は対象外（品質ゲートは別の材料で見分ける）。
func TestFlowStepLockedAndQualityGate(t *testing.T) {
	t.Parallel()
	review, pr, run, yes := "review", "pr-state", "quality-gate", true
	for name, tc := range map[string]struct {
		step         FlowShowStep
		locked, gate bool
	}{
		"pull-request": {FlowShowStep{Kind: "pull-request"}, true, false},
		"review gate":  {FlowShowStep{Kind: "gate", ContractKind: &review}, true, false},
		"merge gate":   {FlowShowStep{Kind: "gate", Observe: &pr}, true, false},
		"plain gate":   {FlowShowStep{Kind: "gate"}, false, false},
		"quality gate": {FlowShowStep{Kind: "command", Run: &run}, false, true},
		"allow merge":  {FlowShowStep{Kind: "llm", AllowPRMerge: &yes}, false, false},
		"review llm":   {FlowShowStep{Kind: "llm", ContractKind: &review}, false, false},
	} {
		if flowStepLocked(tc.step) != tc.locked || flowStepQualityGate(tc.step) != tc.gate {
			t.Errorf("%s: locked %v gate %v", name, flowStepLocked(tc.step), flowStepQualityGate(tc.step))
		}
	}
}

// 構文として読めない定義の詳細は、検査の結果だけ（ステップは空）。
func TestShowFlow_UnreadableDefinitionReturnsOnlyTheCheck(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	e := entry("alpha", "workspace", "new", false)
	e.Readable = false
	e.Problems = []FlowProblem{{File: "f.yaml", Message: "bad"}}
	r := &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{e}}}
	d, err := s.ShowFlow(context.Background(), r, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if d.Readable || len(d.Steps) != 0 || len(d.Check.Problems) != 1 || d.Row.Copyable {
		t.Errorf("detail = %+v", d)
	}
	if len(r.commands) != 1 { // flow list だけ。flow show は起動しない
		t.Errorf("commands = %q, want only the list", r.commands)
	}
}

// 名前の規則に合わない定義（一覧には出る）の詳細は、flow show を起動せず（flow show は規則に合わない名前を受けず、-x は引数と取り違えられる）、
// 一覧の行の検査の結果だけを返す。
func TestShowFlow_NameBreakingTheRuleReturnsOnlyTheRowCheck(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	for _, name := range []string{"Bad", "-x"} {
		e := entry(name, "workspace", "new", false)
		e.Problems = []FlowProblem{{File: name + ".yaml", Message: "名前が使えない"}}
		r := &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{e}}}
		d, err := s.ShowFlow(context.Background(), r, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d.Readable || len(d.Steps) != 0 || d.Check.OK || len(d.Check.Problems) != 1 || d.Row.Copyable || len(r.commands) != 1 {
			t.Errorf("%s: detail = %+v commands %q", name, d, r.commands)
		}
	}
}

// 詳細の検査の結果・誤りの件数・複製できるかは、ステップと同じ flow show の結果から決める。一覧の読み取りの後に定義が書き換わって
// 食い違っても、詳細の中では食い違わない（一覧では通過でも、show が誤りを返せば、誤りの件数が出て複製できない）。
func TestShowFlow_CheckComesFromTheSameReadAsTheSteps(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	writeFlowConnectors(t, s.Workspace(), "alpha")
	listed := entry("alpha", "workspace", "new", true) // 一覧の読み取りの時点では通っていた
	r := &fakeFlowReader{
		list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{listed}},
		show: FlowShowOutput{Result: RunResultSucceeded, Doc: &FlowShowDoc{Name: "alpha",
			Check: FlowShowCheck{Problems: []FlowProblem{{File: "a.yaml", Message: "x"}, {File: "a.yaml", Message: "y"}}},
			Steps: []FlowShowStep{{ID: "s"}}}},
	}
	d, err := s.ShowFlow(context.Background(), r, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if d.Row.Entry.OK || d.Row.Copyable || d.Row.Entry.ProblemCount == nil || *d.Row.Entry.ProblemCount != 2 || len(d.Check.Problems) != 2 || d.Row.Usage.State != FlowUsageUnusable {
		t.Errorf("detail = %+v", d.Row)
	}
}

// 主の AI が codex のとき、操作がシステムの名前で指すと、その名前で始めるときに実際に動く定義（読み替えた組み込み）の行が「使用中」になる。
// 字面の名前の行は使われないので印なし。動く定義が検査を通らなければ、その行が「使えない」。ワークスペースに同じ名前の定義があれば、それが動く。
func TestListFlows_UsageFollowsTheDefinitionThatActuallyRuns(t *testing.T) {
	t.Parallel()
	mk := func(name, runsAs string, ok bool) FlowListEntry {
		e := entry(name, "builtin", "builtin", ok)
		e.RunsAs, e.SystemDisplayName = runsAs, sp(name+"-系")
		return e
	}
	s := flowStore(t)
	writeFlowConnectors(t, s.Workspace(), "sys")
	r := &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{mk("sys", "sys-codex", true), mk("sys-codex", "sys-codex", true)}}}
	l, err := s.ListFlows(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if got := usageOf(l, "sys"); got.State != FlowUsageNone {
		t.Errorf("literal row usage = %+v, want none", got)
	}
	if got := usageOf(l, "sys-codex"); got.State != FlowUsageInUse || got.SystemDisplayName != "sys-codex-系" {
		t.Errorf("running row usage = %+v", got)
	}
	r.list.Flows = []FlowListEntry{mk("sys", "sys-codex", true), mk("sys-codex", "sys-codex", false)}
	l, _ = s.ListFlows(context.Background(), r)
	if got := usageOf(l, "sys-codex"); got.State != FlowUsageUnusable {
		t.Errorf("broken running row usage = %+v, want unusable", got)
	}
	// ワークスペースの置き換えがあるとき（RunsAs が自分の名前）は、その行が使われる。
	rep := entry("sys", "workspace", "replace", true)
	rep.RunsAs, rep.SystemDisplayName = "sys", sp("sys-系")
	r.list.Flows = []FlowListEntry{rep, mk("sys-codex", "sys-codex", true)}
	l, _ = s.ListFlows(context.Background(), r)
	if got := usageOf(l, "sys"); got.State != FlowUsageInUse {
		t.Errorf("replacing row usage = %+v, want in_use", got)
	}
	if got := usageOf(l, "sys-codex"); got.State != FlowUsageNone {
		t.Errorf("unused codex row usage = %+v, want none", got)
	}
}

// 読むだけ: 一覧と詳細を呼んでも、ストアの全状態（課題・タスク・作業ログ）と委譲先の宣言は変わらない。
func TestListAndShowFlows_DoNotChangeTheStoreOrTheDeclaration(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	writeFlowConnectors(t, s.Workspace(), "picked")
	declPath := filepath.Join(s.Workspace(), ".flywheel", "connectors.json")
	declBefore, err := os.ReadFile(declPath)
	if err != nil {
		t.Fatal(err)
	}
	storeBefore, _, err := s.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeFlowReader{
		list: FlowListOutput{Result: RunResultSucceeded, Flows: sampleFlows()},
		show: FlowShowOutput{Result: RunResultSucceeded, Doc: &FlowShowDoc{Name: "picked", Check: FlowShowCheck{OK: true}}},
	}
	for i := 0; i < 2; i++ {
		if _, err := s.ListFlows(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ShowFlow(context.Background(), r, "picked"); err != nil {
			t.Fatal(err)
		}
	}
	declAfter, _ := os.ReadFile(declPath)
	storeAfter, _, err := s.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(declBefore, declAfter) {
		t.Errorf("connectors.json changed")
	}
	if !bytes.Equal(storeBefore, storeAfter) {
		t.Errorf("the store changed")
	}
}

// 画面が出すコマンドの --connector の材料: 宣言の form: flow の委譲先の ID を、一覧にも詳細にも載せる。読めない宣言では空（nil にしない）。
func TestListFlows_FlowConnectorsFromTheDeclaration(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	reader := &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: sampleFlows()}}
	l, err := s.ListFlows(context.Background(), reader)
	if err != nil {
		t.Fatal(err)
	}
	if l.FlowConnectors == nil || len(l.FlowConnectors) != 0 {
		t.Errorf("no declaration: FlowConnectors = %#v, want empty non-nil", l.FlowConnectors)
	}
	writeFlowConnectors(t, s.Workspace(), "sys")
	l, err = s.ListFlows(context.Background(), reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.FlowConnectors) != 1 || l.FlowConnectors[0] != "tool" {
		t.Errorf("FlowConnectors = %#v, want [tool]", l.FlowConnectors)
	}
}
