package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
)

// 目標に向いた課題を、同じ優先度の中でだけ先にする（優先度を飛び越えない）ことの試験（実ストア）。

// 並べ順の 1 か所目: サイクルが対象の課題を選ぶ並び（loadChallengesByStatusSorted）。
func TestLoadChallengesByStatusSorted_SamePriorityGoalFirst_PriorityNeverCrossed(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	mk := func(title, prio string) string {
		ch, err := s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClassifyChallenge(ctx, ChannelCLI, ch.ID, ClassifyInput{Priority: prio}); err != nil {
			t.Fatal(err)
		}
		return ch.ID
	}
	p1off := mk("p1-off", "P1")
	p1on := mk("p1-on", "P1")
	p0off := mk("p0-off", "P0")
	p2on := mk("p2-on", "P2")
	p1wd := mk("p1-withdrawn-goal", "P1")
	g := goalAdd(t, s, "目標", "")
	gw := goalAdd(t, s, "取り下げる目標", "")
	attach(t, s, p1on, g.ID)
	attach(t, s, p2on, g.ID)
	attach(t, s, p1wd, gw.ID)
	if _, err := s.WithdrawGoal(ctx, gw.ID, "r", relayedAttestation(t, gw.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}

	var got []Challenge
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		got, err = loadChallengesByStatusSorted(ctx, tx, StatusClassified)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// P0 が先（目標なしでも）。P1 の中は目標に向いた課題が先、取り下げた目標だけの課題は向いていない扱い（ID 昇順）。P2 は最後。
	want := []string{p0off, p1on, p1off, p1wd, p2on}
	if g := challengeIDs(got); !reflect.DeepEqual(g, want) {
		t.Errorf("order = %v, want %v", g, want)
	}
}

// 並べ順の 2 か所目: 委譲の候補の順位（planCandidate の比べ方）。
func TestPlanCandidate_SamePriorityGoalFirst_PriorityNeverCrossed(t *testing.T) {
	t.Parallel()
	cs := []planCandidate{
		{ID: "off-p1", Rank: 1, OffGoal: true, Seq: 1},
		{ID: "on-p1", Rank: 1, Seq: 2},
		{ID: "off-p0", Rank: 0, OffGoal: true, Seq: 3},
		{ID: "on-p2", Rank: 2, Seq: 4},
	}
	sortCandidates(cs)
	var got []string
	for _, c := range cs {
		got = append(got, c.ID)
	}
	if want := []string{"off-p0", "on-p1", "off-p1", "on-p2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// 2 か所目（実ストア）: 計画の候補が、目標のつながりを読んで同じ優先度の中で目標に向いた課題を先にする。
func TestPlanDelegation_SamePriorityGoalFirst(t *testing.T) {
	t.Parallel()
	f := newMultiFixture(t, 4)
	off := f.newMulti(t, "off", "P1", true, multiTask{key: "a"})
	on := f.newMulti(t, "on", "P1", true, multiTask{key: "a"})
	p0 := f.newMulti(t, "p0", "P0", true, multiTask{key: "a"})
	wd := f.newMulti(t, "withdrawn", "P1", true, multiTask{key: "a"})
	g := goalAdd(t, f.s, "目標", "")
	gw := goalAdd(t, f.s, "取り下げる目標", "")
	attach(t, f.s, on, g.ID)
	attach(t, f.s, wd, gw.ID)
	if _, err := f.s.WithdrawGoal(context.Background(), gw.ID, "r", relayedAttestation(t, gw.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	in := f.input(f.cycle(t, 300), nil)
	var picked delegationTargets
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		picked, err = selectDelegationTargetsFor(context.Background(), tx, "", f.conn)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := f.s.planDelegation(context.Background(), in, picked.Targets)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, pc := range plan.candidates {
		got = append(got, pc.Cand.ID)
	}
	if want := []string{p0, on, off, wd}; !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %v, want %v", got, want)
	}
}

// 並べ順の 3 か所目: 委譲の枠の待ち（schedWaiter）。
func TestSchedWaiter_SamePriorityGoalFirst_PriorityNeverCrossed(t *testing.T) {
	t.Parallel()
	st := newStoreForTest(t)
	pinMaxParallel(t, st, 1)
	sch := newDelegationScheduler(st, DelegateInput{AgentDecl: &AgentDeclaration{MaxParallelRuns: 1}})
	repo := ConnectorRepo{Name: "r"}
	ws := map[string]*schedWaiter{
		"off-p1": sch.newWaiter(repo, planCandidate{Rank: 1, OffGoal: true, Seq: 1}),
		"on-p1":  sch.newWaiter(repo, planCandidate{Rank: 1, Seq: 2}),
		"off-p0": sch.newWaiter(repo, planCandidate{Rank: 0, OffGoal: true, Seq: 3}),
		"on-p2":  sch.newWaiter(repo, planCandidate{Rank: 2, Seq: 4}),
	}
	for _, k := range []string{"off-p1", "on-p2", "on-p1", "off-p0"} {
		sch.enqueue(ws[k])
	}
	var got []string
	for _, w := range sch.waiters {
		for k, v := range ws {
			if v == w {
				got = append(got, k)
			}
		}
	}
	if want := []string{"off-p0", "on-p1", "off-p1", "on-p2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("waiters = %v, want %v", got, want)
	}
}

// --- J1 の出力の形と記録 ---

func TestJ1OutputSchema_HasGoalIDs(t *testing.T) {
	t.Parallel()
	var decoded map[string]any
	if err := json.Unmarshal(j1OutputSchema(), &decoded); err != nil {
		t.Fatal(err)
	}
	props := decoded["properties"].(map[string]any)
	g, ok := props["goal_ids"].(map[string]any)
	if !ok {
		t.Fatalf("goal_ids missing: %v", props)
	}
	if !reflect.DeepEqual(g["type"], []any{"array", "null"}) {
		t.Errorf("goal_ids type = %v", g["type"])
	}
	if req, _ := decoded["required"].([]any); len(req) != 2 {
		t.Errorf("required = %v, want only verdict and reason", req)
	}
}

func TestValidateJ1Output_GoalIDs(t *testing.T) {
	t.Parallel()
	base := j1RawOutput{Verdict: "mine", FitsOneSlice: boolPtr(true), Priority: strPtr("P1"), Reason: "r", Headline: strPtr("h"), Context: strPtr("c")}
	good := base
	good.GoalIDs = []string{"G-2", "G-2", "G-1"}
	v, ok := validateJ1Output(j1Output(t, good))
	if !ok || !reflect.DeepEqual(v.GoalIDs, []string{"G-2", "G-1"}) {
		t.Errorf("ok=%v GoalIDs=%v, want deduped [G-2 G-1]", ok, v)
	}
	bad := base
	bad.GoalIDs = []string{"goal-1"}
	if _, ok := validateJ1Output(j1Output(t, bad)); ok {
		t.Error("want ok=false for a malformed goal id")
	}
	if v, ok := validateJ1Output(j1Output(t, base)); !ok || len(v.GoalIDs) != 0 {
		t.Error("goal_ids is optional")
	}
}

func classifyWithGoals(t *testing.T, s *Store, ids ...string) string {
	t.Helper()
	decl := newAgentDeclForJ1Test(t, s, "pos")
	ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return classifyExistingWithGoals(t, s, decl, ch.ID, ids...)
}

func classifyExistingWithGoals(t *testing.T, s *Store, decl *AgentDeclaration, id string, ids ...string) string {
	t.Helper()
	inv := succeededInvoker(j1Output(t, j1RawOutput{Verdict: "mine", FitsOneSlice: boolPtr(true), Priority: strPtr("P1"), Reason: "r", Headline: strPtr("h"), Context: strPtr("c"), GoalIDs: ids}))
	if _, err := s.ClassifyAutoJ1(context.Background(), J1AutoInput{ChallengeID: &id, AgentDecl: decl, Invoker: inv, CycleID: beginJ1Cycle(t, s, 300)}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestClassifyAutoJ1_Mine_RecordsGoalsAndLogsThem(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	g1 := goalAdd(t, s, "目標 1", "")
	goalAdd(t, s, "目標 2", "")
	gw := goalAdd(t, s, "取り下げ", "")
	if _, err := s.WithdrawGoal(context.Background(), gw.ID, "r", relayedAttestation(t, gw.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	id := classifyWithGoals(t, s, g1.ID, gw.ID, "G-99")
	if got := goalIDsOf(t, s, id); !reflect.DeepEqual(got, []string{g1.ID}) {
		t.Errorf("goals = %v, want only the active existing goal %v", got, g1.ID)
	}
	acts := fuActs(t, s, "challenge", ActivityActionChallengeGoalAttach)
	if len(acts) != 1 || acts[0].Channel != string(ChannelInvoker) {
		t.Fatalf("activities = %+v, want one invoker attach", acts)
	}
	if m := linkActs(t, s, ActivityActionChallengeGoalAttach)[0]; m["goal_id"] != g1.ID {
		t.Errorf("after = %v, want goal_id %s", m, g1.ID)
	}
}

func TestClassifyAutoJ1_DoesNotOverrideOwnersGoals(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	decl := newAgentDeclForJ1Test(t, s, "pos")
	g1 := goalAdd(t, s, "目標 1", "")
	g2 := goalAdd(t, s, "目標 2", "")
	ch, err := s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	// オーナーが付けて外した（付け替えた）後は、J1 は何も付けない。
	attach(t, s, ch.ID, g1.ID)
	if err := s.DetachGoal(ctx, ch.ID, g1.ID, relayedAttestation(t, ch.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	classifyExistingWithGoals(t, s, decl, ch.ID, g2.ID)
	if after, err := s.GetChallenge(ctx, ch.ID); err != nil || after.Status != StatusClassified {
		t.Fatalf("status = %v, err = %v, want classified", after, err)
	}
	if got := goalIDsOf(t, s, ch.ID); len(got) != 0 {
		t.Errorf("goals = %v, want none (the owner's choice stands)", got)
	}
}
