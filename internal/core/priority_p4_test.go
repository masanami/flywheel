package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

// P3・P4 の優先度（#1572）: 並び順、P4 を自動で進めないこと、入力で P3・P4 を受けること。

func setPriorityForTest(t *testing.T, s *Store, id string, priority any) {
	t.Helper()
	cid := mustChallengeInternalID(t, id)
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET priority = ? WHERE id = ?`, priority, cid)
		return err
	}); err != nil {
		t.Fatalf("set priority: %v", err)
	}
}

func newClassifiedForTest(t *testing.T, s *Store, title string) string {
	t.Helper()
	ctx := context.Background()
	ch, err := s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: title, Description: "d", DoneCriteria: "dc"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClassifyChallenge(ctx, ChannelCLI, ch.ID, ClassifyInput{Priority: "P2"}); err != nil {
		t.Fatal(err)
	}
	return ch.ID
}

func TestPriority_ClassifyAndJ1AcceptP3AndP4_RejectP5(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	ch, err := s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClassifyChallenge(ctx, ChannelCLI, ch.ID, ClassifyInput{Priority: "P5"}); err == nil {
		t.Errorf("ClassifyChallenge(P5) succeeded, want ErrValidation")
	}
	if _, ok := validateJ1Output([]byte(`{"verdict":"mine","fits_one_slice":true,"priority":"P5","size":"S","reason":"r","headline":"h","context":"c"}`)); ok {
		t.Errorf("validateJ1Output accepted priority P5")
	}
	for _, p := range []string{"P3", "P4"} {
		out := fmt.Sprintf(`{"verdict":"mine","fits_one_slice":true,"priority":%q,"size":"S","reason":"r","headline":"h","context":"c"}`, p)
		if _, ok := validateJ1Output([]byte(out)); !ok {
			t.Errorf("validateJ1Output rejected priority %s", p)
		}
	}
	var schema struct {
		Properties struct {
			Priority struct {
				Enum []any `json:"enum"`
			} `json:"priority"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(j1OutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	want := []any{"P0", "P1", "P2", "P3", "P4", nil}
	if !reflect.DeepEqual(schema.Properties.Priority.Enum, want) {
		t.Errorf("J1 schema priority enum = %v, want %v", schema.Properties.Priority.Enum, want)
	}
}

// 並び順は P0 → P1 → P2 → 優先度なし → P3 → P4（実ストア）。
func TestPriority_SortOrderWithP3AndP4(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	prios := []any{"P4", "P3", nil, "P2", "P1", "P0", "P3"}
	ids := make([]string, len(prios))
	for i, p := range prios {
		ids[i] = newClassifiedForTest(t, s, fmt.Sprintf("c%d", i))
		setPriorityForTest(t, s, ids[i], p)
	}
	var got []Challenge
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		got, err = loadChallengesByStatusSorted(ctx, tx, StatusClassified)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{ids[5], ids[4], ids[3], ids[2], ids[1], ids[6], ids[0]}
	if fmt.Sprint(challengeIDs(got)) != fmt.Sprint(want) {
		t.Errorf("order = %v, want %v", challengeIDs(got), want)
	}
}

// 値が読める: 古いバイナリ相当（知らない値）でも読み取りは失敗しない。
func TestPriority_StoredNewAndUnknownValuesAreReadable(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	for _, p := range []string{"P3", "P4", "P9"} {
		id := newClassifiedForTest(t, s, "c-"+p)
		setPriorityForTest(t, s, id, p)
		d, err := s.GetChallenge(context.Background(), id)
		if err != nil {
			t.Fatalf("GetChallenge with priority %s: %v", p, err)
		}
		if d.Priority == nil || string(*d.Priority) != p {
			t.Errorf("priority = %v, want %s", d.Priority, p)
		}
	}
}

func readTargets(t *testing.T, s *Store, sel func(context.Context, *sql.Tx) ([]int64, []NotStarted, error)) ([]int64, []NotStarted) {
	t.Helper()
	var ids []int64
	var ex []NotStarted
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		ids, ex, err = sel(context.Background(), tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ids, ex
}

// P4 の課題は計画の段（J2・区切りを分ける J10・下書きづくり）の対象にならない。P4 から上げれば選び直される。
func TestPriority_P4IsNotAutoPlanned_AndRaisingItSelectsItAgain(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	p4 := newClassifiedForTest(t, s, "p4")
	p3 := newClassifiedForTest(t, s, "p3")
	setPriorityForTest(t, s, p4, "P4")
	setPriorityForTest(t, s, p3, "P3")
	c4, c3 := mustChallengeInternalID(t, p4), mustChallengeInternalID(t, p3)

	ids, ex := readTargets(t, s, selectJ2AutoTargetsNoDecl)
	if fmt.Sprint(ids) != fmt.Sprint([]int64{c3}) || len(ex) != 0 {
		t.Errorf("J2 targets = %v excluded = %+v, want only P3", ids, ex)
	}
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		return insertSpecDraft(ctx, tx, c4, SpecDraft{Path: specDraftPathFor(c4), Repo: "r", Reason: "r"}, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	var startable []int64
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		startable, _, err = selectSpecDraftWork(ctx, tx, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(startable, c4) {
		t.Errorf("spec draft work includes P4: %v", startable)
	}
	// 課題を指定したとき（オーナーの直接の指示）は P4 でも選ぶ。
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		startable, _, err = selectSpecDraftWork(ctx, tx, &c4)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(startable, c4) {
		t.Errorf("spec draft with explicit id: startable = %v, want %d", startable, c4)
	}

	// 下書きづくりの途中の課題は計画の対象から別の理由で外れるので、記録を消してから確かめる。
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM spec_draft WHERE challenge_id = ?`, c4)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	setPriorityForTest(t, s, p4, "P1")
	ids, _ = readTargets(t, s, selectJ2AutoTargetsNoDecl)
	if fmt.Sprint(ids) != fmt.Sprint([]int64{c4, c3}) {
		t.Errorf("after raising: J2 targets = %v, want [%d %d]", ids, c4, c3)
	}
}

// 区切りを分ける判断（J10）の対象にも P4 は入らない。
func TestPriority_P4IsNotAutoSplit(t *testing.T) {
	t.Parallel()
	f := newJ10Fixture(t)
	id := f.pending(t)
	cid := mustChallengeInternalID(t, id)
	if ids, _ := readTargets(t, f.s, selectJ10AutoTargets); !slices.Contains(ids, cid) {
		t.Fatalf("J10 targets = %v, want %s while not P4", ids, id)
	}
	setPriorityForTest(t, f.s, id, "P4")
	if ids, _ := readTargets(t, f.s, selectJ10AutoTargets); slices.Contains(ids, cid) {
		t.Errorf("J10 targets = %v include P4 challenge %s", ids, id)
	}
}

// 計画の承認済みの課題が後から P4 になると委譲の対象から外れ、ID を指定した run は進む。P4 から上げれば選び直される。
func TestPriority_P4IsNotAutoDelegated_ExplicitRunAndRaisedProceed(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	a := f.newInProgress(t, "a", "P1", planSpec(nil))
	b := f.newInProgress(t, "b", "P0", planSpec(func(m map[string]any) { m["repo"] = "sibling" }))
	setPriorityForTest(t, f.s, b, "P4") // 承認の後に P4 になった

	ids, skipped := readTargets(t, f.s, selectDelegationTargets)
	if fmt.Sprint(ids) != fmt.Sprint([]int64{mustChallengeInternalID(t, a)}) || len(skipped) != 0 {
		t.Fatalf("targets = %v skipped = %+v, want only %s", ids, skipped, a)
	}

	// ID を省いた run は P4 を起動しない。
	res, err := f.run(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.ChallengeID == b {
			t.Fatalf("P4 challenge %s was delegated by the automatic run", b)
		}
	}

	// ID を指定した run（オーナーの直接の指示）は進める。
	res, err = f.run(t, &b)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ChallengeID != b {
		t.Errorf("explicit run items = %+v, want %s delegated", res.Items, b)
	}
}

func TestPriority_RaisedFromP4IsDelegatedAgain(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	a := f.newInProgress(t, "a", "P2", planSpec(nil))
	setPriorityForTest(t, f.s, a, "P4")
	if ids, _ := readTargets(t, f.s, selectDelegationTargets); len(ids) != 0 {
		t.Fatalf("targets = %v, want none while P4", ids)
	}
	setPriorityForTest(t, f.s, a, "P3")
	if ids, _ := readTargets(t, f.s, selectDelegationTargets); fmt.Sprint(ids) != fmt.Sprint([]int64{mustChallengeInternalID(t, a)}) {
		t.Errorf("targets = %v, want %s after raising to P3", ids, a)
	}
}
