package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 目標の足す・直す・取り下げる・一覧と作業ログへの記録（実ストア）。

func goalAdd(t *testing.T, s *Store, statement, due string) *Goal {
	t.Helper()
	g, err := s.AddGoal(context.Background(), GoalInput{Statement: statement, DueDate: due}, relayedAttestation(t, GoalAddAttestationTarget, "sess", "quote"))
	if err != nil {
		t.Fatalf("AddGoal: %v", err)
	}
	return g
}

func goalActivityAfter(t *testing.T, s *Store, action string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, a := range fuActs(t, s, "goal", action) {
		var m map[string]any
		if err := json.Unmarshal(a.After, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestAddGoal_RecordsStatementDueAndActivityWithRelayEvidence(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	g := goalAdd(t, s, "  依存を減らす  ", "2027-03-31")
	if g.ID != "G-1" || g.Statement != "依存を減らす" || g.DueDate == nil || *g.DueDate != "2027-03-31" || g.Status != GoalStatusActive {
		t.Fatalf("goal = %+v", g)
	}
	g2 := goalAdd(t, s, "期限なし", "")
	if g2.ID != "G-2" || g2.DueDate != nil {
		t.Fatalf("goal2 = %+v", g2)
	}
	acts := fuActs(t, s, "goal", ActivityActionGoalAdd)
	if len(acts) != 2 || acts[0].Verification != string(VerificationRelayed) {
		t.Fatalf("activities = %+v", acts)
	}
	after := goalActivityAfter(t, s, ActivityActionGoalAdd)[0]
	if after["statement"] != "依存を減らす" || after["due_date"] != "2027-03-31" || after["relay_session"] != "sess" || after["relay_quote"] != "quote" {
		t.Errorf("after = %v", after)
	}
}

func TestAddGoal_RejectsUnverifiedAndInvalidInputsWithoutWriting(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	ok := relayedAttestation(t, GoalAddAttestationTarget, "sess", "quote")
	if _, err := s.AddGoal(ctx, GoalInput{Statement: "x"}, Attestation{}); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("zero attestation: %v", err)
	}
	if _, err := s.AddGoal(ctx, GoalInput{Statement: "x"}, relayedAttestation(t, "G-1", "s", "q")); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("wrong target: %v", err)
	}
	for name, in := range map[string]GoalInput{
		"empty":     {Statement: "  "},
		"newline":   {Statement: "a\nb"},
		"too long":  {Statement: strings.Repeat("あ", GoalStatementMaxRunes+1)},
		"bad due":   {Statement: "x", DueDate: "2027-02-30"},
		"due shape": {Statement: "x", DueDate: "2027/03/01"},
	} {
		if _, err := s.AddGoal(ctx, in, ok); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: %v, want ErrValidation", name, err)
		}
	}
	if gs, _ := s.ListGoals(ctx, GoalFilter{Status: "all"}); len(gs) != 0 {
		t.Errorf("goals written by rejected calls: %+v", gs)
	}
	if n := len(fuActs(t, s, "goal", ActivityActionGoalAdd)); n != 0 {
		t.Errorf("activities written by rejected calls: %d", n)
	}
}

func TestEditGoal_ChangesOnlyGivenFieldsAndRecordsDiff(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	g := goalAdd(t, s, "元", "2027-01-01")
	att := func() Attestation { return relayedAttestation(t, g.ID, "sess2", "q2") }
	newText, newDue := "直した", "2027-06-30"
	got, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &newText, DueDate: &newDue}, att())
	if err != nil || got.Statement != "直した" || *got.DueDate != "2027-06-30" {
		t.Fatalf("edit = %+v, %v", got, err)
	}
	empty := ""
	got, err = s.EditGoal(ctx, g.ID, GoalEdit{DueDate: &empty}, att())
	if err != nil || got.DueDate != nil || got.Statement != "直した" {
		t.Fatalf("clear due = %+v, %v", got, err)
	}
	// 値の変わらない直しは作業ログを残さない。
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &newText}, att()); err != nil {
		t.Fatal(err)
	}
	afters := goalActivityAfter(t, s, ActivityActionGoalEdit)
	if len(afters) != 2 {
		t.Fatalf("edit activities = %d, want 2 (no-op edit must not be logged)", len(afters))
	}
	if afters[0]["statement"] != "直した" || afters[0]["relay_quote"] != "q2" {
		t.Errorf("after[0] = %v", afters[0])
	}
	if v, present := afters[1]["due_date"]; !present || v != nil {
		t.Errorf("after[1] = %v, want due_date null", afters[1])
	}
	var before map[string]any
	if err := json.Unmarshal(fuActs(t, s, "goal", ActivityActionGoalEdit)[0].Before, &before); err != nil || before["statement"] != "元" || before["due_date"] != "2027-01-01" {
		t.Errorf("before = %v, %v", before, err)
	}
	// エラー。
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{}, att()); !errors.Is(err, ErrValidation) {
		t.Errorf("nothing to edit: %v", err)
	}
	if _, err := s.EditGoal(ctx, "G-9", GoalEdit{Statement: &newText}, relayedAttestation(t, "G-9", "s", "q")); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &newText}, relayedAttestation(t, "G-9", "s", "q")); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("wrong target: %v", err)
	}
}

func TestWithdrawGoal_KeepsTheRecordAndLogsIt(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	g := goalAdd(t, s, "やめる目標", "")
	goalAdd(t, s, "残る目標", "")
	if _, err := s.WithdrawGoal(ctx, g.ID, " ", relayedAttestation(t, g.ID, "s", "q")); !errors.Is(err, ErrValidation) {
		t.Errorf("empty reason: %v", err)
	}
	got, err := s.WithdrawGoal(ctx, g.ID, "方針が変わった", relayedAttestation(t, g.ID, "sess", "quote"))
	if err != nil || got.Status != GoalStatusWithdrawn || got.WithdrawReason == nil || *got.WithdrawReason != "方針が変わった" || got.WithdrawnAt == nil {
		t.Fatalf("withdraw = %+v, %v", got, err)
	}
	// 記録は消えず、既定の一覧（active）からは外れる。
	all, _ := s.ListGoals(ctx, GoalFilter{Status: "all"})
	active, _ := s.ListGoals(ctx, GoalFilter{Status: "active"})
	withdrawn, _ := s.ListGoals(ctx, GoalFilter{Status: "withdrawn"})
	if len(all) != 2 || len(active) != 1 || active[0].ID != "G-2" || len(withdrawn) != 1 || withdrawn[0].ID != "G-1" {
		t.Errorf("all=%d active=%+v withdrawn=%+v", len(all), active, withdrawn)
	}
	after := goalActivityAfter(t, s, ActivityActionGoalWithdraw)
	if len(after) != 1 || after[0]["status"] != "withdrawn" || after[0]["reason"] != "方針が変わった" || after[0]["relay_session"] != "sess" {
		t.Errorf("after = %v", after)
	}
	// 取り下げ済みは、直せず、もう一度取り下げられない。
	txt := "x"
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &txt}, relayedAttestation(t, g.ID, "s", "q")); !errors.Is(err, ErrValidation) {
		t.Errorf("edit withdrawn: %v", err)
	}
	if _, err := s.WithdrawGoal(ctx, g.ID, "r", relayedAttestation(t, g.ID, "s", "q")); !errors.Is(err, ErrValidation) {
		t.Errorf("withdraw twice: %v", err)
	}
}

func TestListGoals_RejectsUnknownStatus(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	if _, err := s.ListGoals(context.Background(), GoalFilter{Status: "bogus"}); !errors.Is(err, ErrValidation) {
		t.Errorf("bogus status: %v", err)
	}
}

// 書き出しと再構築で、目標（取り下げたものを含む）の全列が失われない。
func TestGoals_SurviveExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	src, srcDir := newWorkspaceStore(t)
	g := goalAdd(t, src, "目標 A", "2027-03-31")
	goalAdd(t, src, "目標 B", "")
	if _, err := src.WithdrawGoal(context.Background(), g.ID, "理由", relayedAttestation(t, g.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	dst, dstDir := newWorkspaceStore(t)
	if _, err := dst.Import(context.Background(), mustExport(t, src)); err != nil {
		t.Fatalf("Import: %v", err)
	}
	want := coretest.DumpTables(t, srcDir, "goal")
	if got := coretest.DumpTables(t, dstDir, "goal"); got != want {
		t.Errorf("goal rows differ after the round trip:\nwant:\n%s\ngot:\n%s", want, got)
	}
	gs, err := dst.ListGoals(context.Background(), GoalFilter{Status: "all"})
	if err != nil || len(gs) != 2 || gs[0].Status != GoalStatusWithdrawn {
		t.Errorf("goals after import = %+v, %v", gs, err)
	}
}

func uiGoalAtt(t *testing.T, target string) Attestation {
	t.Helper()
	att, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "s", target)
	if err != nil {
		t.Fatal(err)
	}
	return att
}

func TestGoals_ScreenRouteAddsEditsWithdrawsAndRecordsChannelUI(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	g, err := s.AddGoal(ctx, GoalInput{Statement: "画面から", DueDate: "2027-01-01"}, uiGoalAtt(t, GoalAddAttestationTarget))
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	stmt := "直した"
	g, err = s.EditGoal(ctx, g.ID, GoalEdit{Statement: &stmt, ExpectedUpdatedAt: formatTimestamp(g.UpdatedAt)}, uiGoalAtt(t, g.ID))
	if err != nil || g.Statement != "直した" {
		t.Fatalf("edit: %v %+v", err, g)
	}
	g, err = s.WithdrawGoalIf(ctx, g.ID, "画面から取り下げた", formatTimestamp(g.UpdatedAt), uiGoalAtt(t, g.ID))
	if err != nil || g.Status != GoalStatusWithdrawn {
		t.Fatalf("withdraw: %v %+v", err, g)
	}
	for _, a := range []string{ActivityActionGoalAdd, ActivityActionGoalEdit, ActivityActionGoalWithdraw} {
		acts := fuActs(t, s, "goal", a)
		if len(acts) != 1 || acts[0].Channel != "ui" {
			t.Errorf("%s activities = %+v, want 1 with channel ui", a, acts)
		}
	}
}

func TestGoals_ExpectedUpdatedAtMismatchIsConflictAndWritesNothing(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	g := goalAdd(t, s, "元", "")
	// 読んだ後に別の経路で変わった状況。読んだ版は、いまの版と必ず違う値で表す（同じミリ秒で書いても揺れない）。
	stale := "2000-01-01T00:00:00.000Z"
	other := "別の経路で直した"
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &other}, relayedAttestation(t, g.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	mine := "自分の入力"
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &mine, ExpectedUpdatedAt: stale}, uiGoalAtt(t, g.ID)); !errors.Is(err, ErrConflict) {
		t.Errorf("edit stale: %v, want ErrConflict", err)
	}
	if _, err := s.WithdrawGoalIf(ctx, g.ID, "r", stale, uiGoalAtt(t, g.ID)); !errors.Is(err, ErrConflict) {
		t.Errorf("withdraw stale: %v, want ErrConflict", err)
	}
	gs, _ := s.ListGoals(ctx, GoalFilter{Status: "all"})
	if len(gs) != 1 || gs[0].Statement != other || gs[0].Status != GoalStatusActive {
		t.Errorf("goal overwritten: %+v", gs)
	}
	// 取り下げ済みの目標への照合つきの書き込みも conflict。
	w, err := s.WithdrawGoal(ctx, g.ID, "r", relayedAttestation(t, g.ID, "s", "q"))
	if err != nil {
		t.Fatal(err)
	}
	// 取り下げ後の版（時刻は一致する）でも、状態が active でなければ conflict。
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &mine, ExpectedUpdatedAt: formatTimestamp(w.UpdatedAt)}, uiGoalAtt(t, g.ID)); !errors.Is(err, ErrConflict) {
		t.Errorf("edit withdrawn: %v, want ErrConflict", err)
	}
}

func TestGoals_ScreenRouteRequiresExpectedUpdatedAt(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	g := goalAdd(t, s, "元", "")
	x := "x"
	if _, err := s.EditGoal(ctx, g.ID, GoalEdit{Statement: &x}, uiGoalAtt(t, g.ID)); !errors.Is(err, ErrValidation) {
		t.Errorf("edit without version: %v", err)
	}
	if _, err := s.WithdrawGoalIf(ctx, g.ID, "r", "", uiGoalAtt(t, g.ID)); !errors.Is(err, ErrValidation) {
		t.Errorf("withdraw without version: %v", err)
	}
}
