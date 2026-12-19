package core

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// 計画で使うフローの選択（settings set --flow の core）。実ストア・実ファイルで行い、flow list と定義の確かめだけを偽にする。

// 旧い README の例のとおりの宣言: id impl が重い実装（ticket）、id light が標準の実装（ticket-light）を指す。
const planFlowsLegacySrc = `{
  "version": 1,
  "connectors": [
    {
      "id": "flywheel-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [
        {"id": "impl", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
        {"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
      ]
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

type fakeFlowLister struct {
	FlowReadClient
	entries []FlowListEntry
	err     error
}

func (f fakeFlowLister) ListFlows(context.Context, ContractLaunchInput) (FlowListOutput, error) {
	if f.err != nil {
		return FlowListOutput{}, f.err
	}
	return FlowListOutput{Result: RunResultSucceeded, Flows: f.entries}, nil
}

func planFlowRow(name, kind string, ok bool, renamedFrom ...string) FlowListEntry {
	e := FlowListEntry{Name: name, DisplayName: name, Kind: kind, Source: kind, OK: ok, Readable: true, RenamedFrom: renamedFrom}
	if !ok {
		e.Problems = []FlowProblem{{File: name + ".yaml", Message: "定義が壊れています"}}
	}
	return e
}

func planFlowPurpose(e FlowListEntry, purpose string) FlowListEntry {
	e.Purpose = &purpose
	return e
}

// planFlowEntries は組み込みの 2 つ（古い名前つき）・仕様の下書き用・既定ブランチへ入れる用・impl-minimal・自作 2 つ（1 つは壊れている）。
func planFlowEntries() []FlowListEntry {
	std := planFlowRow("impl", "builtin", true, "ticket-light", "ticket-light-v2")
	std.DisplayName = "標準"
	heavy := planFlowRow("impl-heavy", "builtin", true, "ticket", "ticket-v2")
	heavy.DisplayName = "重い"
	return []FlowListEntry{
		planFlowRow("broken-flow", "new", false),
		heavy,
		std,
		planFlowRow("impl-minimal", "builtin", true, "ticket-minimal"),
		planFlowRow("merge-to-default", "builtin", true, "reflect"),
		planFlowRow("my-flow", "new", true),
		planFlowPurpose(planFlowRow("spec-draft-v2", "builtin", true), "spec_draft"),
	}
}

func planFlowsStore(t *testing.T, src string) *Store {
	t.Helper()
	return connectorsEditStore(t, src)
}

func planFlowsInput(flows ...string) PlanFlowsInput {
	return PlanFlowsInput{Flows: flows, Reader: fakeFlowLister{entries: planFlowEntries()}, Contract: okFlows("impl", "impl-heavy", "my-flow", "impl-minimal")}
}

func planFlowsAtt(t *testing.T) Attestation {
	t.Helper()
	return relayedAttestation(t, SettingsAttestationTarget, "会話-1", "標準の実装に固定して")
}

// planFlowSelection は宣言を読み込み、委譲先ごとの計画の候補のフロー（フローの内部の名前の昇順。古い名前は読み替えない）を返す。
func planFlowSelection(t *testing.T, s *Store) map[string][]string {
	t.Helper()
	decl, err := LoadConnectorsDeclaration(s.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, c := range decl.Connectors {
		if c.Form != ConnectorFormFlow {
			continue
		}
		var fl []string
		for _, op := range c.Operations {
			if op.IsPlanCandidate() {
				fl = append(fl, op.Flow)
			}
		}
		slices.Sort(fl)
		out[c.ID] = fl
	}
	return out
}

func planFlowLogs(t *testing.T, s *Store) []Activity {
	t.Helper()
	return fuActs(t, s, "connectors", ActivityActionPlanFlowsEdit)
}

// 古い名前と新しい名前の操作が 1 つの候補にまとまる。外すと操作は消さず plan: false が付き、選び直すと印だけが消えて元の中身に戻る。
func TestSetPlanFlows_OldAndNewNamesAreOneCandidateAndOperationsAreNeverRemoved(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	ctx := context.Background()

	plan, err := s.PlanFlowSelection(ctx, planFlowsInput("impl"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Before, []string{"impl", "impl-heavy"}) || !slices.Equal(plan.After, []string{"impl"}) {
		t.Fatalf("before %v after %v", plan.Before, plan.After)
	}
	var names []string
	for _, c := range plan.Candidates {
		names = append(names, c.Name)
	}
	// 標準・重い・自作（検査を通るもの）。壊れた自作・既定ブランチへ入れるフロー・仕様の下書き用・impl-minimal（操作が指していない）は並ばない。
	if !slices.Equal(names, []string{"impl", "impl-heavy", "my-flow"}) {
		t.Errorf("candidates = %v", names)
	}

	// 標準の実装だけを選ぶ。light（ticket-light＝標準）は残り、impl（ticket＝重い）に印が付き、操作は増えも減りもしない。
	res, err := s.SetPlanFlows(ctx, nil, planFlowsInput("impl"), planFlowsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed {
		t.Fatal("not changed")
	}
	want := strings.Replace(planFlowsLegacySrc, `"flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"}`, `"flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr", "plan": false}`, 1)
	if got := connectorsFileText(t, s); got != want {
		t.Errorf("connectors.json =\n%s\nwant\n%s", got, want)
	}
	if got := planFlowSelection(t, s)["flywheel-flow"]; !slices.Equal(got, []string{"ticket-light"}) {
		t.Errorf("selection = %v", got)
	}

	// 選び直すと、plan のキーだけが消えて元の中身に戻る（古い名前の操作はそのまま）。
	if _, err := s.SetPlanFlows(ctx, nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	if got := connectorsFileText(t, s); got != planFlowsLegacySrc {
		t.Errorf("connectors.json =\n%s\nwant the original", got)
	}
}

// 選択が変わらなければ、何も書かず、作業ログも残さない。古い名前で渡しても同じ。
func TestSetPlanFlows_WritesNothingWhenTheSelectionDoesNotChange(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	for _, flows := range [][]string{{"impl", "impl-heavy"}, {"ticket", "ticket-light"}, {"impl", "ticket-light", "impl-heavy"}} {
		res, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput(flows...), planFlowsAtt(t))
		if err != nil {
			t.Fatalf("%v: %v", flows, err)
		}
		if res.Changed || res.Commit.Outcome != BackupUnchanged {
			t.Errorf("%v: result = %+v", flows, res)
		}
	}
	if got := connectorsFileText(t, s); got != planFlowsLegacySrc {
		t.Errorf("connectors.json changed:\n%s", got)
	}
	if logs := planFlowLogs(t, s); len(logs) != 0 {
		t.Errorf("activities = %+v", logs)
	}
}

// 操作の無いフローを選ぶと、同じ委譲先の標準の実装の最初の操作の属性で末尾に足される。ID が重なれば番号が付く。
func TestSetPlanFlows_AppendsAMissingOperationWithTheSpecifiedAttributesAndID(t *testing.T) {
	t.Parallel()
	src := strings.Replace(planFlowsLegacySrc, `{"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"}`,
		`{"id": "my-flow", "flow": "ticket-light", "interactive": false, "counterpart": "human", "child_may_decide": false, "artifacts": "branch"}`, 1)
	s := planFlowsStore(t, src)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "my-flow"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	decl, err := LoadConnectorsDeclaration(s.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	var ops []ConnectorOperation
	for _, c := range decl.Connectors {
		if c.ID == "flywheel-flow" {
			ops = c.Operations
		}
	}
	if len(ops) != 3 {
		t.Fatalf("operations = %+v", ops)
	}
	// 「my-flow」の ID は、標準の実装を指す既存の操作が使っているので、番号が付く。属性は標準の実装の最初の操作と同じ。
	got := ops[2]
	if got.ID != "my-flow-2" || got.Flow != "my-flow" || got.Interactive || got.Counterpart != CounterpartHuman || got.ChildMayDecide || got.Artifacts != "branch" || got.Plan != nil {
		t.Errorf("appended = %+v", got)
	}
	// ticket（重い）は選ばないので印が付き、ticket-light を指す既存の操作の ID と指すフローは変わらない。
	if ops[0].IsPlanCandidate() || ops[0].Flow != "ticket" || ops[1].ID != "my-flow" || ops[1].Flow != "ticket-light" || !ops[1].IsPlanCandidate() {
		t.Errorf("existing operations = %+v", ops[:2])
	}
}

// 操作が 1 つも無い委譲先は、interactive false・child_may_decide true・artifacts "pr" で足し、counterpart は書かない。
func TestSetPlanFlows_AppendsToAConnectorWithoutOperations(t *testing.T) {
	t.Parallel()
	src := `{
  "version": 1,
  "connectors": [
    {"id": "flywheel-flow", "form": "flow", "permission_mode": "auto"}
  ],
  "repos": []
}
`
	s := planFlowsStore(t, src)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	want := `{
  "version": 1,
  "connectors": [
    {"id": "flywheel-flow", "form": "flow", "permission_mode": "auto", "operations": [{"id": "impl", "flow": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"}, {"id": "impl-heavy", "flow": "impl-heavy", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}
  ],
  "repos": []
}
`
	if got := connectorsFileText(t, s); got != want {
		t.Errorf("connectors.json =\n%s\nwant\n%s", got, want)
	}
}

// 保存できない選択は、宣言・作業ログを変えない（0 個・空の名前・候補に無い名前・既定ブランチへ入れるフロー・検査に落ちるフロー・
// 版の食い違い・form: flow の委譲先が無い）。
func TestSetPlanFlows_RejectsWithoutChangingTheDeclarationOrTheLog(t *testing.T) {
	t.Parallel()
	failing := func(in PlanFlowsInput) PlanFlowsInput {
		in.Contract = okFlows("impl", "impl-heavy") // my-flow は検査に落ちる
		return in
	}
	noFlowConnector := strings.Replace(planFlowsLegacySrc, `"form": "flow"`, `"form": "brief"`, 1)
	noFlowConnector = strings.Replace(noFlowConnector, `"operations": [
        {"id": "impl", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
        {"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
      ]`, `"operations": [{"id": "b", "interactive": false}]`, 1)
	cases := []struct {
		name    string
		src     string
		in      PlanFlowsInput
		wantErr error
	}{
		{"zero flows", planFlowsLegacySrc, planFlowsInput(), ErrValidation},
		{"an empty name", planFlowsLegacySrc, planFlowsInput(""), ErrValidation},
		{"an empty name among others", planFlowsLegacySrc, planFlowsInput("impl", " "), ErrValidation},
		{"a name that is not a candidate", planFlowsLegacySrc, planFlowsInput("no-such-flow"), ErrValidation},
		{"merge-to-default", planFlowsLegacySrc, planFlowsInput("impl", "merge-to-default"), ErrValidation},
		{"its old name", planFlowsLegacySrc, planFlowsInput("reflect"), ErrValidation},
		{"a spec draft flow", planFlowsLegacySrc, planFlowsInput("spec-draft-v2"), ErrValidation},
		{"a broken custom flow", planFlowsLegacySrc, planFlowsInput("broken-flow"), ErrValidation},
		{"a custom flow that fails the check", planFlowsLegacySrc, failing(planFlowsInput("impl", "my-flow")), ErrValidation},
		{"a stale version", planFlowsLegacySrc, func() PlanFlowsInput { in := planFlowsInput("impl"); in.ExpectedVersion = "stale"; return in }(), ErrConflict},
		{"no form flow connector", noFlowConnector, planFlowsInput("impl"), ErrValidation},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := planFlowsStore(t, c.src)
			g := &fakeWorkspaceGit{changed: true, sha: "c0ffee"}
			_, err := s.SetPlanFlows(context.Background(), g, c.in, planFlowsAtt(t))
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("error = %v, want %v", err, c.wantErr)
			}
			if len(g.commitPath) != 0 || g.commitMsg != "" {
				t.Errorf("a commit was made: %v %q", g.commitPath, g.commitMsg)
			}
			if got := connectorsFileText(t, s); got != c.src {
				t.Errorf("connectors.json changed:\n%s", got)
			}
			if logs := planFlowLogs(t, s); len(logs) != 0 {
				t.Errorf("activities = %+v", logs)
			}
		})
	}
}

// 要約を見せた後に宣言が書き換わっていたら、書かずに競合になる。
func TestSetPlanFlows_ConflictsWhenTheDeclarationChangedAfterThePlan(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	in := planFlowsInput("impl")
	plan, err := s.PlanFlowSelection(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	in.ExpectedVersion = plan.Version
	other := strings.Replace(planFlowsLegacySrc, `"id": "light"`, `"id": "lite"`, 1)
	connectorsWrite(t, s, other)
	g := &fakeWorkspaceGit{changed: true, sha: "c0ffee"}
	if _, err := s.SetPlanFlows(context.Background(), g, in, planFlowsAtt(t)); !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if got := connectorsFileText(t, s); got != other {
		t.Errorf("connectors.json changed:\n%s", got)
	}
	if len(g.commitPath) != 0 || g.commitMsg != "" {
		t.Errorf("a commit was made: %v %q", g.commitPath, g.commitMsg)
	}
	if logs := planFlowLogs(t, s); len(logs) != 0 {
		t.Errorf("activities = %+v", logs)
	}
}

func connectorsWrite(t *testing.T, s *Store, src string) {
	t.Helper()
	if err := os.WriteFile(connectorsFilePath(s.Workspace()), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 選択中のフローが後から壊れていても、ほかのフローを足し引きする保存は妨げない。壊れたフローは要約で知らせる。
func TestPlanFlowSelection_ABrokenSelectedFlowDoesNotBlockOtherChanges(t *testing.T) {
	t.Parallel()
	src := strings.Replace(planFlowsLegacySrc, `"flow": "ticket-light"`, `"flow": "broken-flow"`, 1)
	s := planFlowsStore(t, src)
	// broken-flow は選択中（操作が指している）。検査は impl-heavy だけに掛かる（すでに選択中のものは検査しない）。
	in := planFlowsInput("impl-heavy", "broken-flow")
	in.Contract = okFlows("impl-heavy")
	plan, err := s.PlanFlowSelection(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan.Notices, "\n")
	if !strings.Contains(joined, "選択中のフロー『broken-flow』は使えません") || !strings.Contains(joined, "定義が直るまで始まりません") {
		t.Errorf("notices = %q", plan.Notices)
	}
	// 壊れたフローを外す保存もできる（外した後は、その知らせは出ない）。
	out, err := s.SetPlanFlows(context.Background(), nil, func() PlanFlowsInput { x := planFlowsInput("impl-heavy"); x.Contract = okFlows("impl-heavy"); return x }(), planFlowsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(out.Notices, "\n"), "選択中のフロー『broken-flow』は使えません") {
		t.Errorf("notices = %q (the warning stays while the broken flow is still selected before the change)", out.Notices)
	}
}

// 要約の知らせ: 固定・重い実装を外す影響（標準が残る・残らない）・重い実装がもともと選択に無いときは出ない。
func TestPlanFlowSelection_Notices(t *testing.T) {
	t.Parallel()
	const pinned = "これから計画する作業は、すべて『標準の実装』で進みます。"
	const heavyGone = "データの形式の変更や承認の扱いに触る作業も、重い実装では進みません。"
	const when = "次に作る計画から効きます。承認待ち・承認済みの計画と、動いている作業は変わりません。"
	joined := func(t *testing.T, src string, flows ...string) string {
		t.Helper()
		plan, err := planFlowsStore(t, src).PlanFlowSelection(context.Background(), planFlowsInput(flows...))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(plan.Notices, "\n")
	}

	got := joined(t, planFlowsLegacySrc, "impl")
	for _, want := range []string{pinned, heavyGone + "標準の実装で進みます。", when} {
		if !strings.Contains(got, want) {
			t.Errorf("notices lack %q:\n%s", want, got)
		}
	}
	// 標準の実装が選択に残らない: 「選んだフローで進みます。」
	got = joined(t, planFlowsLegacySrc, "my-flow")
	if !strings.Contains(got, heavyGone+"選んだフローで進みます。") || strings.Contains(got, "標準の実装で進みます。") {
		t.Errorf("notices =\n%s", got)
	}
	if !strings.Contains(got, "これから計画する作業は、すべて『my-flow』で進みます。") {
		t.Errorf("notices =\n%s", got)
	}
	// 2 つ以上選ぶときは固定の知らせを出さない。
	if got := joined(t, planFlowsLegacySrc, "impl", "impl-heavy"); strings.Contains(got, "すべて『") {
		t.Errorf("notices =\n%s", got)
	}
	// 重い実装がもともと選択に無いときは、重い実装の知らせを出さない。
	onlyStd := strings.Replace(planFlowsLegacySrc, `"flow": "ticket"`, `"flow": "ticket-light"`, 1)
	if got := joined(t, onlyStd, "impl"); strings.Contains(got, "重い実装") || !strings.Contains(got, pinned) {
		t.Errorf("notices =\n%s", got)
	}
	if got := joined(t, onlyStd, "my-flow"); strings.Contains(got, "重い実装") {
		t.Errorf("notices =\n%s", got)
	}
}

// form: flow の委譲先 2 つに同じ選択が書かれ、plugin の委譲先は変わらない。食い違いは要約に出る。
func TestSetPlanFlows_WritesTheSameSelectionToEveryFlowConnector(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, connectorsEditSrc)
	plan, err := s.PlanFlowSelection(context.Background(), planFlowsInput("impl", "impl-heavy"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Mismatches) != 2 || !strings.Contains(plan.Mismatches[0], "flywheel-flow") || !strings.Contains(strings.Join(plan.Notices, "\n"), "食い違っています") {
		t.Errorf("mismatches = %v notices = %v", plan.Mismatches, plan.Notices)
	}
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	got := planFlowSelection(t, s)
	// 宣言の操作は古い名前のまま（ticket-light・ticket）と、足した操作（impl-heavy・impl）。
	if !slices.Equal(got["flywheel-flow"], []string{"impl-heavy", "ticket-light"}) || !slices.Equal(got["other-flow"], []string{"impl", "ticket"}) {
		t.Errorf("selection = %v", got)
	}
	want := strings.Replace(connectorsEditSrc, `"operations": [
        {"id": "brief", "interactive": false}
      ]`, `"operations": [
        {"id": "brief", "interactive": false}
      ]`, 1)
	if !strings.HasSuffix(connectorsFileText(t, s), want[strings.Index(want, `"id": "direct"`):]) {
		t.Errorf("the connector that is not form: flow changed:\n%s", connectorsFileText(t, s))
	}
	// 保存の後は食い違いが無い。
	plan, err = s.PlanFlowSelection(context.Background(), planFlowsInput("impl", "impl-heavy"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Mismatches) != 0 || plan.Changed {
		t.Errorf("plan = %+v", plan)
	}
}

// 作業ログに、前後の選択と、relayed なら会話の識別・発言の要旨が残る。コミットは connectors.json だけ。コミットできなくても書き換えは残る。
func TestSetPlanFlows_LogsTheBeforeAndAfterAndCommitsOnlyTheDeclaration(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	g := &fakeWorkspaceGit{changed: true, sha: "c0ffee"}
	res, err := s.SetPlanFlows(context.Background(), g, planFlowsInput("impl"), planFlowsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit.Outcome != BackupCommitted || res.Commit.Commit != "c0ffee" {
		t.Errorf("commit = %+v", res.Commit)
	}
	if got := relPaths(t, s.Workspace(), g.commitPath); len(got) != 1 || got[0] != ".flywheel/connectors.json" {
		t.Errorf("committed paths = %v", got)
	}
	logs := planFlowLogs(t, s)
	if len(logs) != 1 {
		t.Fatalf("activities = %+v", logs)
	}
	a := logs[0]
	if a.Actor != "alice" || a.Channel != "cli" || a.Verification != "relayed" {
		t.Errorf("activity = %+v", a)
	}
	for _, want := range []string{`"flows":["impl","impl-heavy"]`, `"flows":["impl"]`, `"relay_session":"会話-1"`, `"relay_quote":"標準の実装に固定して"`} {
		if !strings.Contains(string(a.Before)+string(a.After), want) {
			t.Errorf("activity lacks %s: before %s after %s", want, a.Before, a.After)
		}
	}

	// コミットできなくても、書いた宣言は残る。
	s2 := planFlowsStore(t, planFlowsLegacySrc)
	res, err = s2.SetPlanFlows(context.Background(), &fakeWorkspaceGit{changed: true, commitErr: errors.New("hook refused")}, planFlowsInput("impl"), planFlowsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit.Outcome != BackupFailed || !strings.Contains(connectorsFileText(t, s2), `"plan": false`) {
		t.Errorf("commit = %+v", res.Commit)
	}
}

// 画面の経路の本人確認は受けない（画面から使える行為を増やさない）。
func TestSetPlanFlows_RejectsTheUIChannel(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	att, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "a"}, "", SettingsAttestationTarget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl"), att); !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("error = %v, want ErrVerificationRejected", err)
	}
	if got := connectorsFileText(t, s); got != planFlowsLegacySrc {
		t.Errorf("connectors.json changed:\n%s", got)
	}
}

// 古い名前の操作が選択中として数えられる: 同じ名前の自作のフローが flow list に行を持つときは、読み替えずに自作を指す。
func TestPlanFlowSelection_AnOldNameWithAWorkspaceDefinitionPointsAtTheCustomFlow(t *testing.T) {
	t.Parallel()
	entries := planFlowEntries()
	// ticket-light の自作の定義がある。flow list は impl の renamed_from から ticket-light を外し、自分の行を持つ。
	for i := range entries {
		if entries[i].Name == "impl" {
			entries[i].RenamedFrom = []string{"ticket-light-v2"}
		}
	}
	entries = append(entries, planFlowRow("ticket-light", "new", true))
	s := planFlowsStore(t, planFlowsLegacySrc)
	in := planFlowsInput("ticket-light")
	in.Reader = fakeFlowLister{entries: entries}
	in.Contract = okFlows("ticket-light")
	plan, err := s.PlanFlowSelection(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	// 標準の実装（impl）は、宣言の操作が指していないので、いまの選択は「重い実装」と自作の ticket-light。
	if !slices.Equal(plan.Before, []string{"impl-heavy", "ticket-light"}) || !slices.Equal(plan.After, []string{"ticket-light"}) {
		t.Errorf("before %v after %v", plan.Before, plan.After)
	}
}

// 複数行の書式の操作にも、印が書式を保って付き、選び直すと元のバイトに戻る。
func TestSetPlanFlows_KeepsTheFormatOfMultiLineOperations(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, connectorsEditSrc)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	both := connectorsFileText(t, s)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	got := connectorsFileText(t, s)
	if !strings.Contains(got, `          "artifacts": "pr",
          "plan": false
        }`) {
		t.Errorf("the mark is not in the multi-line format:\n%s", got)
	}
	// 選び直すと、plan のキーだけが消える。
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	if again := connectorsFileText(t, s); again != both {
		t.Errorf("connectors.json =\n%s\nwant\n%s", again, both)
	}
	if got := planFlowSelection(t, s); !slices.Equal(got["flywheel-flow"], []string{"impl-heavy", "ticket-light"}) {
		t.Errorf("selection = %v", got)
	}
}

// add-flow-operation は、同じフローの操作が「計画の候補にしない」になっているために足せないとき、settings set --flow を案内する。
func TestAddFlowOperation_PointsToSettingsSetFlowWhenTheOperationIsOutOfThePlanCandidates(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	before := connectorsFileText(t, s)
	_, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{Connector: "flywheel-flow", Flow: "ticket", Operation: "again", Contract: okFlows("ticket")}, connectorsEditAtt(t))
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "settings set --flow") {
		t.Fatalf("error = %v", err)
	}
	if connectorsFileText(t, s) != before {
		t.Error("connectors.json changed")
	}
}

// 外したフローを既定の操作 ID（フローの名前）で追加し直そうとしても、settings set --flow を案内する。
func TestAddFlowOperation_PointsToSettingsSetFlowEvenWithTheDefaultOperationID(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, planFlowsLegacySrc)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("my-flow"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	// my-flow の操作（id も flow も my-flow）は plan: false。--operation を省くと ID は重なる。
	_, err := s.AddFlowOperation(context.Background(), nil, AddFlowOperationInput{Connector: "flywheel-flow", Flow: "my-flow", Contract: okFlows("my-flow")}, connectorsEditAtt(t))
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "settings set --flow") {
		t.Fatalf("error = %v", err)
	}
}

// 作業ログの前の選択に、委譲先ごとの選択が残る（食い違いを解消した変更を復元できる）。
func TestSetPlanFlows_LogsTheBeforeSelectionOfEachConnector(t *testing.T) {
	t.Parallel()
	s := planFlowsStore(t, connectorsEditSrc)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	logs := planFlowLogs(t, s)
	if len(logs) != 1 || !strings.Contains(string(logs[0].Before), `"flywheel-flow":["impl"]`) || !strings.Contains(string(logs[0].Before), `"other-flow":["impl-heavy"]`) {
		t.Errorf("before = %s", logs[0].Before)
	}
}

// 同じフローを指す古い名前の操作と新しい名前の操作（ticket と impl-heavy）は 1 つの候補にまとまる。
// 外すと両方に plan: false が付いて操作は消えず、選び直すと両方から印が消えて増えない。片方だけ手で外した宣言は選択中と数え、別のフローの変更でその印が保たれる。
func TestSetPlanFlows_SameFlowOperationsUnderOldAndNewNamesAreOneCandidate(t *testing.T) {
	t.Parallel()
	const src = `{
  "version": 1,
  "connectors": [
    {
      "id": "flywheel-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [
        {"id": "std", "flow": "ticket-light"},
        {"id": "heavy-old", "flow": "ticket"},
        {"id": "heavy-new", "flow": "impl-heavy"}
      ]
    }
  ],
  "repos": []
}
`
	s := planFlowsStore(t, src)
	ctx := context.Background()
	plan, err := s.PlanFlowSelection(ctx, planFlowsInput("impl", "impl-heavy"))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, c := range plan.Candidates {
		if c.Name == "impl-heavy" {
			count++
		}
	}
	if count != 1 || !slices.Equal(plan.Before, []string{"impl", "impl-heavy"}) {
		t.Errorf("heavy candidates = %d, before = %v", count, plan.Before)
	}

	// 外す: 両方の操作に plan: false が付き、操作は 3 つのまま。
	if _, err := s.SetPlanFlows(ctx, nil, planFlowsInput("impl"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	decl, err := LoadConnectorsDeclaration(s.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	ops := decl.Connectors[0].Operations
	if len(ops) != 3 || !ops[0].IsPlanCandidate() || ops[1].IsPlanCandidate() || ops[2].IsPlanCandidate() {
		t.Fatalf("operations after removal = %+v", ops)
	}
	if got := strings.Count(connectorsFileText(t, s), `"plan": false`); got != 2 {
		t.Errorf("plan: false count = %d\n%s", got, connectorsFileText(t, s))
	}

	// 選び直す: 両方から印が消え、操作は増えず元の中身に戻る。
	if _, err := s.SetPlanFlows(ctx, nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	if got := connectorsFileText(t, s); got != src {
		t.Errorf("connectors.json =\n%s\nwant the original", got)
	}

	// 片方だけ手で外してある宣言は選択中と数え、別のフロー（標準）を外してもその片方の印は保たれる。
	half := strings.Replace(src, `{"id": "heavy-old", "flow": "ticket"}`, `{"id": "heavy-old", "flow": "ticket", "plan": false}`, 1)
	s2 := planFlowsStore(t, half)
	plan, err = s2.PlanFlowSelection(ctx, planFlowsInput("impl", "impl-heavy"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Before, []string{"impl", "impl-heavy"}) {
		t.Errorf("before with a half-removed pair = %v", plan.Before)
	}
	if _, err := s2.SetPlanFlows(ctx, nil, planFlowsInput("impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	decl, err = LoadConnectorsDeclaration(s2.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	ops = decl.Connectors[0].Operations
	if len(ops) != 3 || ops[0].IsPlanCandidate() || ops[1].IsPlanCandidate() || !ops[2].IsPlanCandidate() {
		t.Errorf("operations = %+v", ops)
	}
}

// form: plugin の委譲先（invocation つき）は、form: flow の委譲先 2 つの選択を書いても変わらない。
func TestSetPlanFlows_DoesNotChangeAPluginConnector(t *testing.T) {
	t.Parallel()
	const pluginPart = `    {
      "id": "plug",
      "form": "plugin",
      "permission_mode": "auto",
      "operations": [
        {"id": "run", "invocation": "/x {issue_number}"}
      ]
    }`
	src := `{
  "version": 1,
  "connectors": [
    {
      "id": "a-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [{"id": "impl", "flow": "ticket-light"}, {"id": "heavy", "flow": "ticket"}]
    },
    {
      "id": "b-flow",
      "form": "flow",
      "permission_mode": "auto",
      "operations": [{"id": "impl", "flow": "ticket-light"}, {"id": "heavy", "flow": "ticket"}]
    },
` + pluginPart + `
  ],
  "repos": []
}
`
	s := planFlowsStore(t, src)
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	got := connectorsFileText(t, s)
	if strings.Count(got, `"plan": false`) != 2 {
		t.Errorf("plan: false count in\n%s", got)
	}
	if !strings.Contains(got, pluginPart) {
		t.Errorf("the plugin connector changed:\n%s", got)
	}
	// 選び直しても plugin の部分は変わらない。
	if _, err := s.SetPlanFlows(context.Background(), nil, planFlowsInput("impl", "impl-heavy"), planFlowsAtt(t)); err != nil {
		t.Fatal(err)
	}
	if got := connectorsFileText(t, s); got != src {
		t.Errorf("connectors.json =\n%s\nwant the original", got)
	}
}
