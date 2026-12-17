package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// connectors.json への操作の追記（実ストア・実ファイル）。Git の実物でのコミットは internal/cli の試験が持つ。

const connectorsEditSrc = `{
  "version": 1,
  "connectors": [
    {
      "id": "flywheel-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [
        {
          "id": "impl",
          "flow": "ticket-light",
          "interactive": false,
          "child_may_decide": true,
          "artifacts": "pr"
        }
      ],
      "required_facts": {"self_review": ["complete"]}
    },
    {
      "id": "other-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [{"id": "impl", "flow": "ticket"}]
    },
    {
      "id": "direct",
      "form": "brief",
      "permission_mode": "auto",
      "operations": [
        {"id": "brief", "interactive": false}
      ]
    }
  ],
  "repos": []
}
`

func connectorsEditStore(t *testing.T, src string) *Store {
	t.Helper()
	s := newFollowupStore(t)
	s.SetFlowExecutable("/bin/flywheel-under-test") // 偽の ContractClient は起動しない。確かめのコマンドを組み立てるのに要る
	if err := os.WriteFile(connectorsFilePath(s.Workspace()), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return s
}

func connectorsFileText(t *testing.T, s *Store) string {
	t.Helper()
	b, err := os.ReadFile(connectorsFilePath(s.Workspace()))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func connectorsEditAtt(t *testing.T) Attestation {
	t.Helper()
	return relayedAttestation(t, ConnectorsAttestationTarget, "sess", "quote")
}

// fakeConnectorFlowCheck は ContractClient の偽（CheckFlow だけ使う）。check が名前ごとの確かめの結果を返す。
type fakeConnectorFlowCheck struct {
	ContractClient
	check func(name string) (FlowCheckOutput, error)
}

func (f fakeConnectorFlowCheck) CheckFlow(_ context.Context, in ContractLaunchInput) (FlowCheckOutput, error) {
	return f.check(in.Command[len(in.Command)-1])
}

func passingDefinition(name string) FlowCheckOutput {
	return FlowCheckOutput{Result: RunResultSucceeded, Definitions: []FlowCheckDefinition{{Name: name, Source: FlowDefinitionSourceWorkspace, OK: true, SHA256: "abc"}}}
}

// okFlows は、名前が names にあれば通り、無ければ理由つきで落ちる、偽のフローの検査。
func okFlows(names ...string) ContractClient {
	return fakeConnectorFlowCheck{check: func(name string) (FlowCheckOutput, error) {
		for _, n := range names {
			if n == name {
				return passingDefinition(name), nil
			}
		}
		return FlowCheckOutput{Result: RunResultErrored, ErrorSummary: "定義がありません"}, nil
	}}
}

// 操作は、その委譲先の operations の末尾に 1 つだけ足り、ほかの委譲先・操作の値とファイルのほかのバイトは変わらない。
func TestAddFlowOperation_AppendsAtTheEndAndChangesNothingElse(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	res, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{
		Connector: "flywheel-flow", Flow: "my-flow", Contract: okFlows("my-flow"),
	}, connectorsEditAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(connectorsEditSrc, `          "artifacts": "pr"
        }
      ],
      "required_facts"`, `          "artifacts": "pr"
        },
        {
          "id": "my-flow",
          "flow": "my-flow"
        }
      ],
      "required_facts"`, 1)
	if want == connectorsEditSrc {
		t.Fatal("test fixture did not change")
	}
	if got := connectorsFileText(t, s); got != want {
		t.Errorf("connectors.json =\n%s\nwant\n%s", got, want)
	}
	if res.Connector != "flywheel-flow" || res.Operation != "my-flow" || res.Flow != "my-flow" || res.Version != settingsVersion([]byte(want), true) {
		t.Errorf("result = %+v", res)
	}

	decl, err := LoadConnectorsDeclaration(s.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	ops := decl.connectorByID("flywheel-flow").Operations
	if len(ops) != 2 || ops[0].ID != "impl" || ops[0].Flow != "ticket-light" || ops[0].Interactive || !ops[0].ChildMayDecide || ops[0].Artifacts != "pr" ||
		ops[1].ID != "my-flow" || ops[1].Flow != "my-flow" {
		t.Errorf("operations = %+v", ops)
	}
	if other := decl.connectorByID("other-flow").Operations; len(other) != 1 || other[0].Flow != "ticket" {
		t.Errorf("other connector's operations = %+v", other)
	}
}

// --operation を省くと操作の ID はフローの内部の名前。指定すればその ID。
func TestAddFlowOperation_OperationIDDefaultsToTheFlowName(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	for _, c := range []struct{ flow, op, wantOp string }{
		{"flow-a", "", "flow-a"},
		{"flow-b", "custom", "custom"},
	} {
		res, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{
			Connector: "flywheel-flow", Flow: c.flow, Operation: c.op, Contract: okFlows("flow-a", "flow-b"),
		}, connectorsEditAtt(t))
		if err != nil {
			t.Fatal(err)
		}
		if res.Operation != c.wantOp {
			t.Errorf("operation = %q, want %q", res.Operation, c.wantOp)
		}
	}
	decl, err := LoadConnectorsDeclaration(s.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, op := range decl.connectorByID("flywheel-flow").Operations {
		got = append(got, op.ID+"="+op.Flow)
	}
	if strings.Join(got, " ") != "impl=ticket-light flow-a=flow-a custom=flow-b" {
		t.Errorf("operations = %v", got)
	}
}

// 誤りの 6 通り（無い委譲先・form: flow でない委譲先・無い／検査に落ちるフロー・同じ ID・同じフロー）と、使えない名前は、
// 宣言も作業ログも変えない。
func TestAddFlowOperation_ErrorsLeaveTheDeclarationAndTheLogUnchanged(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		in   AddFlowOperationInput
		want error
		msg  string
	}{
		"unknown connector":     {AddFlowOperationInput{Connector: "nope", Flow: "good", Contract: okFlows("good")}, ErrNotFound, "nope"},
		"connector is not flow": {AddFlowOperationInput{Connector: "direct", Flow: "good", Contract: okFlows("good")}, ErrValidation, "form: flow"},
		"missing flow":          {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "missing", Contract: okFlows("good")}, ErrValidation, "定義がありません"},
		"flow fails the check": {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "broken", Contract: fakeConnectorFlowCheck{check: func(name string) (FlowCheckOutput, error) {
			return FlowCheckOutput{Result: RunResultSucceeded, Definitions: []FlowCheckDefinition{{Name: name, Source: FlowDefinitionSourceWorkspace,
				Problems: []FlowCheckProblem{{File: "f.yaml", Line: 3, Message: "壊れています"}}}}}, nil
		}}}, ErrValidation, "f.yaml:3"},
		"same operation ID":      {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "good", Operation: "impl", Contract: okFlows("good")}, ErrValidation, "impl"},
		"same ID as the default": {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "impl", Contract: okFlows("impl")}, ErrValidation, "impl"},
		"same flow":              {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "ticket-light", Contract: okFlows("ticket-light")}, ErrValidation, "ticket-light"},
		"reserved flow name":     {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "reflect", Contract: okFlows("reflect")}, ErrValidation, "reflect"},
		"invalid flow name":      {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "Bad_Name", Contract: okFlows("Bad_Name")}, ErrValidation, "Bad_Name"},
		"blank operation ID":     {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "good", Operation: " ", Contract: okFlows("good")}, ErrValidation, "空"},
		"no flow check":          {AddFlowOperationInput{Connector: "flywheel-flow", Flow: "good"}, ErrValidation, "検査"},
		"empty connector":        {AddFlowOperationInput{Flow: "good", Contract: okFlows("good")}, ErrValidation, "委譲先"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := connectorsEditStore(t, connectorsEditSrc)
			_, err := s.AddFlowOperation(context.Background(), nil, c.in, connectorsEditAtt(t))
			if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("err = %v, want %v containing %q", err, c.want, c.msg)
			}
			if got := connectorsFileText(t, s); got != connectorsEditSrc {
				t.Errorf("connectors.json changed:\n%s", got)
			}
			if acts := fuActs(t, s, "connectors", ActivityActionConnectorOperationAdd); len(acts) != 0 {
				t.Errorf("activities = %+v", acts)
			}
			if _, perr := s.PlanAddFlowOperation(context.Background(), c.in); !errors.Is(perr, c.want) {
				t.Errorf("PlanAddFlowOperation err = %v, want %v", perr, c.want)
			}
		})
	}
}

// 本人確認の対象が違う・版が違う・宣言が読めない・検査を通らないときは、書かない。
func TestAddFlowOperation_RejectsWithoutWriting(t *testing.T) {
	t.Parallel()
	ui, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "a"}, "", ConnectorsAttestationTarget)
	if err != nil {
		t.Fatal(err)
	}
	in := func(version string) AddFlowOperationInput {
		return AddFlowOperationInput{Connector: "flywheel-flow", Flow: "good", Contract: okFlows("good"), ExpectedVersion: version}
	}
	cases := map[string]struct {
		src  string
		in   AddFlowOperationInput
		att  Attestation
		want error
	}{
		"wrong target":      {connectorsEditSrc, in(""), relayedAttestation(t, SettingsAttestationTarget, "s", "q"), ErrVerificationRejected},
		"screen channel":    {connectorsEditSrc, in(""), ui, ErrVerificationRejected},
		"declaration moved": {connectorsEditSrc, in("old"), connectorsEditAtt(t), ErrConflict},
		"invalid current":   {`{"version": 1, "connectors": [{"id": "x", "form": "nope"}], "repos": []}`, in(""), connectorsEditAtt(t), ErrConfigInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := connectorsEditStore(t, c.src)
			if _, err := s.AddFlowOperation(context.Background(), nil, c.in, c.att); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if got := connectorsFileText(t, s); got != c.src {
				t.Errorf("connectors.json changed:\n%s", got)
			}
			if acts := fuActs(t, s, "connectors", ActivityActionConnectorOperationAdd); len(acts) != 0 {
				t.Errorf("activities = %+v", acts)
			}
		})
	}

	t.Run("no declaration", func(t *testing.T) {
		s := newFollowupStore(t)
		if _, err := s.AddFlowOperation(context.Background(), nil, in(""), connectorsEditAtt(t)); !errors.Is(err, ErrConfigNotFound) {
			t.Fatalf("err = %v, want ErrConfigNotFound", err)
		}
		if _, err := os.Stat(connectorsFilePath(s.Workspace())); err == nil {
			t.Error("connectors.json was created")
		}
	})
}

// 計画の時点の版と同じなら書ける。計画の後に宣言が変われば書かない。
func TestAddFlowOperation_WritesOnlyWhenTheDeclarationIsStillTheOneThatWasPlanned(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	in := AddFlowOperationInput{Connector: "flywheel-flow", Flow: "good", Contract: okFlows("good")}
	plan, err := s.PlanAddFlowOperation(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Connector != "flywheel-flow" || plan.Operation != "good" || plan.Flow != "good" || plan.Version != settingsVersion([]byte(connectorsEditSrc), true) {
		t.Fatalf("plan = %+v", plan)
	}
	if got := connectorsFileText(t, s); got != connectorsEditSrc {
		t.Fatal("PlanAddFlowOperation wrote the declaration")
	}

	changed := connectorsEditSrc + "\n"
	if err := os.WriteFile(connectorsFilePath(s.Workspace()), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	in.ExpectedVersion = plan.Version
	if _, err := s.AddFlowOperation(context.Background(), nil, in, connectorsEditAtt(t)); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if got := connectorsFileText(t, s); got != changed {
		t.Error("connectors.json was written after it changed")
	}

	plan, err = s.PlanAddFlowOperation(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	in.ExpectedVersion = plan.Version
	if _, err := s.AddFlowOperation(context.Background(), nil, in, connectorsEditAtt(t)); err != nil {
		t.Fatal(err)
	}
}

// 作業ログに委譲先・操作・フローの名前を残し、relayed のときは会話の識別と発言の要旨も残す。
func TestAddFlowOperation_RecordsTheOperationInTheWorkLog(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	if _, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{
		Connector: "flywheel-flow", Flow: "my-flow", Operation: "mine", Contract: okFlows("my-flow"),
	}, relayedAttestation(t, ConnectorsAttestationTarget, "会話-1", "my-flow を足して")); err != nil {
		t.Fatal(err)
	}
	acts := fuActs(t, s, "connectors", ActivityActionConnectorOperationAdd)
	if len(acts) != 1 || acts[0].EntityID != "connectors.json" || acts[0].Channel != string(ChannelCLI) || acts[0].Verification != string(VerificationRelayed) {
		t.Fatalf("activities = %+v", acts)
	}
	var after map[string]any
	if err := json.Unmarshal(acts[0].After, &after); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"connector": "flywheel-flow", "operation": "mine", "flow": "my-flow", "relay_session": "会話-1", "relay_quote": "my-flow を足して"}
	if len(after) != len(want) {
		t.Errorf("after = %v, want %v", after, want)
	}
	for k, v := range want {
		if after[k] != v {
			t.Errorf("after[%q] = %v, want %v", k, after[k], v)
		}
	}
}

// 書いた宣言のコミットは、宣言のファイルだけをパス指定で行う（Git へ渡せるのは CommitPaths だけで、push の口は無い）。
// コミットに失敗しても書いた宣言は残り、失敗が結果に出る。git が無いときも同じ。
func TestAddFlowOperation_CommitsOnlyTheDeclarationAndKeepsTheWriteWhenTheCommitFails(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, g WorkspaceGit, flow string) (*Store, *AddFlowOperationResult) {
		t.Helper()
		s := connectorsEditStore(t, connectorsEditSrc)
		res, err := s.AddFlowOperation(context.Background(), g, AddFlowOperationInput{Connector: "flywheel-flow", Flow: flow, Contract: okFlows(flow)}, connectorsEditAtt(t))
		if err != nil {
			t.Fatal(err)
		}
		return s, res
	}

	t.Run("committed", func(t *testing.T) {
		g := &fakeWorkspaceGit{changed: true, sha: "c0ffee"}
		s, res := run(t, g, "my-flow")
		if res.Commit.Outcome != BackupCommitted || res.Commit.Commit != "c0ffee" {
			t.Errorf("commit = %+v", res.Commit)
		}
		if got := relPaths(t, s.Workspace(), g.commitPath); len(got) != 1 || got[0] != ".flywheel/connectors.json" {
			t.Errorf("committed paths = %v", got)
		}
		if !strings.Contains(g.commitMsg, "flywheel-flow") || !strings.Contains(g.commitMsg, "my-flow") {
			t.Errorf("commit message = %q", g.commitMsg)
		}
	})
	t.Run("commit fails", func(t *testing.T) {
		g := &fakeWorkspaceGit{changed: true, commitErr: errors.New("hook refused")}
		s, res := run(t, g, "my-flow")
		if res.Commit.Outcome != BackupFailed || !strings.Contains(res.Commit.Detail, "hook refused") {
			t.Errorf("commit = %+v", res.Commit)
		}
		if got := connectorsFileText(t, s); !strings.Contains(got, `"id": "my-flow"`) {
			t.Errorf("the written declaration was rolled back:\n%s", got)
		}
		if acts := fuActs(t, s, "connectors", ActivityActionConnectorOperationAdd); len(acts) != 1 {
			t.Errorf("activities = %+v", acts)
		}
	})
	t.Run("no git", func(t *testing.T) {
		s, res := run(t, nil, "my-flow")
		if res.Commit.Outcome != BackupFailed {
			t.Errorf("commit = %+v", res.Commit)
		}
		if got := connectorsFileText(t, s); !strings.Contains(got, `"id": "my-flow"`) {
			t.Errorf("connectors.json = %s", got)
		}
	})
}

// 書式: 1 行の操作・空の operations・operations の無い委譲先・タブの字下げ・CRLF のいずれも、足した後の宣言が検査を通り、
// 足す場所のほかのバイトは変わらない。
func TestAppendConnectorOperation_KeepsTheSurroundingBytes(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ src, want string }{
		"one-line elements": {
			`{"connectors": [{"id": "c", "form": "flow", "operations": [{"id": "a", "flow": "x"}, {"id": "b", "flow": "y"}]}], "repos": []}`,
			`{"connectors": [{"id": "c", "form": "flow", "operations": [{"id": "a", "flow": "x"}, {"id": "b", "flow": "y"}, {"id": "n", "flow": "nf"}]}], "repos": []}`,
		},
		"compact": {
			`{"connectors":[{"id":"c","form":"flow","operations":[{"id":"a","flow":"x"}]}],"repos":[]}`,
			`{"connectors":[{"id":"c","form":"flow","operations":[{"id":"a","flow":"x"},{"id":"n","flow":"nf"}]}],"repos":[]}`,
		},
		"empty operations": {
			`{"connectors": [{"id": "c", "form": "flow", "operations": []}], "repos": []}`,
			`{"connectors": [{"id": "c", "form": "flow", "operations": [{"id": "n", "flow": "nf"}]}], "repos": []}`,
		},
		"no operations key": {
			`{"connectors": [{"id": "c", "form": "flow"}], "repos": []}`,
			`{"connectors": [{"id": "c", "form": "flow", "operations": [{"id": "n", "flow": "nf"}]}], "repos": []}`,
		},
		"tab indent": {
			"{\n\t\"connectors\": [\n\t\t{\n\t\t\t\"id\": \"c\",\n\t\t\t\"form\": \"flow\",\n\t\t\t\"operations\": [\n\t\t\t\t{\n\t\t\t\t\t\"id\": \"a\",\n\t\t\t\t\t\"flow\": \"x\"\n\t\t\t\t}\n\t\t\t]\n\t\t}\n\t],\n\t\"repos\": []\n}\n",
			"{\n\t\"connectors\": [\n\t\t{\n\t\t\t\"id\": \"c\",\n\t\t\t\"form\": \"flow\",\n\t\t\t\"operations\": [\n\t\t\t\t{\n\t\t\t\t\t\"id\": \"a\",\n\t\t\t\t\t\"flow\": \"x\"\n\t\t\t\t},\n\t\t\t\t{\n\t\t\t\t\t\"id\": \"n\",\n\t\t\t\t\t\"flow\": \"nf\"\n\t\t\t\t}\n\t\t\t]\n\t\t}\n\t],\n\t\"repos\": []\n}\n",
		},
		"strings that look like keys": {
			`{"connectors": [{"id": "c", "form": "flow", "challenge_id_prefix": "\"operations\": [", "operations": [{"id": "a", "flow": "x"}]}], "repos": []}`,
			`{"connectors": [{"id": "c", "form": "flow", "challenge_id_prefix": "\"operations\": [", "operations": [{"id": "a", "flow": "x"}, {"id": "n", "flow": "nf"}]}], "repos": []}`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := appendConnectorOperation([]byte(c.src), "c", "n", "nf")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			if _, err := parseConnectorsDeclaration(got); err != nil {
				t.Errorf("result does not parse: %v", err)
			}
		})
	}

	if _, err := appendConnectorOperation([]byte(`{"connectors": [{"id": "c"}]}`), "missing", "n", "nf"); err == nil {
		t.Error("an unknown connector was accepted")
	}
	if _, err := appendConnectorOperation([]byte(`{}`), "c", "n", "nf"); err == nil {
		t.Error("a declaration without connectors was accepted")
	}
}

// 書く先がシンボリックリンクなら、リンクを置き換えず指す先を書き換える。
func TestAddFlowOperation_WritesThroughASymlink(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	link := connectorsFilePath(s.Workspace())
	target := filepath.Join(t.TempDir(), "real.json")
	if err := os.Rename(link, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks are not available")
	}
	if _, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{Connector: "flywheel-flow", Flow: "my-flow", Contract: okFlows("my-flow")}, connectorsEditAtt(t)); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symlink was replaced: %v", err)
	}
	if b, err := os.ReadFile(target); err != nil || !strings.Contains(string(b), `"id": "my-flow"`) {
		t.Errorf("target = %s (%v)", b, err)
	}
}

// フローの検査は書き込みのトランザクションの外で 1 回だけ走る: AddFlowOperation の中でストアの書き込みの鍵を
// 持ったまま検査しない（検査の最中に別の書き込みが通る）。
func TestAddFlowOperation_RunsTheFlowCheckOnceOutsideTheWriteTransaction(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	calls := 0
	check := fakeConnectorFlowCheck{check: func(name string) (FlowCheckOutput, error) {
		calls++
		// 検査の最中に、別の書き込み（作業ログの追加を伴う課題の作成）が通る＝鍵を持っていない。
		if _, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "during the check"}); err != nil {
			t.Errorf("a write during the flow check failed: %v", err)
		}
		return passingDefinition(name), nil
	}}
	if _, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{Connector: "flywheel-flow", Flow: "my-flow", Contract: check}, connectorsEditAtt(t)); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("the flow check ran %d times, want 1", calls)
	}
}

// フローの検査は、委譲を始める前の確かめと同じ ContractClient.CheckFlow へ、同じ形のコマンド（自分の実行ファイルの
// `flow check --workspace <ws> --json <名前>`）を渡して行う。確かめを実行できない（起動できない）ときは書かない。
func TestAddFlowOperation_ChecksTheFlowThroughTheContractClientCheckFlow(t *testing.T) {
	t.Parallel()
	s := connectorsEditStore(t, connectorsEditSrc)
	var got []string
	client := fakeConnectorFlowCheck{check: nil}
	client.check = func(name string) (FlowCheckOutput, error) { return passingDefinition(name), nil }
	recording := recordingFlowCheck{ContractClient: client, command: &got}
	if _, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{Connector: "flywheel-flow", Flow: "my-flow", Contract: recording}, connectorsEditAtt(t)); err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/flywheel-under-test", "flow", "check", "--workspace", s.Workspace(), "--json", "--primary-engine", "claude", "my-flow"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("flow check command = %q, want %q", got, want)
	}

	// 確かめを起動できないときは、通ったことにせず書かない。
	before := connectorsFileText(t, s)
	unavailable := fakeConnectorFlowCheck{check: func(string) (FlowCheckOutput, error) {
		return FlowCheckOutput{Result: RunResultLaunchFailed, ErrorSummary: "no such file"}, nil
	}}
	_, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{Connector: "flywheel-flow", Flow: "other-flow-x", Contract: unavailable}, connectorsEditAtt(t))
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("err = %v, want ErrValidation containing the launch failure", err)
	}
	if connectorsFileText(t, s) != before {
		t.Error("the declaration changed although the flow check could not run")
	}
}

type recordingFlowCheck struct {
	ContractClient
	command *[]string
}

func (r recordingFlowCheck) CheckFlow(ctx context.Context, in ContractLaunchInput) (FlowCheckOutput, error) {
	*r.command = append([]string(nil), in.Command...)
	return r.ContractClient.CheckFlow(ctx, in)
}
