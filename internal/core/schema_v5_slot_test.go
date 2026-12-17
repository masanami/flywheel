package core

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// このファイルは #99（親要件チケット #98 §クリティカル設計決定 1）が足す
// マイグレーション 0005 の受入基準 AC-280・AC-370・AC-371 を検証する: 版 4 の
// ストアを開いたときの版・既存データの保持、slot・run_artifact・run の新しい列、
// スロットごとの run の排他。

func v4OnlyMigrationsForTest(t *testing.T) []store.Migration {
	t.Helper()
	all, err := store.Migrations()
	if err != nil {
		t.Fatalf("store.Migrations(): %v", err)
	}
	var v4 []store.Migration
	for _, m := range all {
		if m.Version <= 4 {
			v4 = append(v4, m)
		}
	}
	if len(v4) != 4 {
		t.Fatalf("v4OnlyMigrationsForTest: found %d migrations with Version <= 4, want 4", len(v4))
	}
	return v4
}

// openSchemaVersion4Fixture は版 4 のストアに、課題・計画・承認・保留（run を
// 参照）・作業ログ（run を参照）・対応の記録・周・run（2 件。1 件は 1 件目を
// 再開したもの）を作り、OpenWorkspace で 0005 まで適用してから返す。
func openSchemaVersion4Fixture(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	mustMkdirAll(t, filepath.Join(dir, flywheelDirName))

	legacy, err := store.Open(storeDBPath(dir), v4OnlyMigrationsForTest(t))
	if err != nil {
		t.Fatalf("store.Open(v4) error = %v", err)
	}
	if err := legacy.Write(context.Background(), func(tx *sql.Tx) error {
		stmts := []string{
			`INSERT INTO challenge (id, title, description, done_criteria, urgency, priority, status, version, reporter, created_at, updated_at)
			 VALUES (1, 'legacy title', 'legacy desc', 'legacy done', 'high', 'P1', 'in_progress', 2, 'alice', '` + fixtureTS + `', '` + fixtureTS + `')`,
			`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (1, 1, 'plan body', '` + fixtureTS + `', 'spec body')`,
			`INSERT INTO operation (id, challenge_id, kind, summary, ref, state, version, created_at)
			 VALUES (1, 1, 'release', 'do the release', 'ref-1', 'pending', 1, '` + fixtureTS + `')`,
			`INSERT INTO approval (id, challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, reason, decided_at)
			 VALUES (1, 1, 1, 'release', 'approved', 1, 'alice', 'cli', 'tty_confirm', NULL, '` + fixtureTS + `')`,
			`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'cli', '` + fixtureTS + `', 5000000)`,
			`INSERT INTO run (id, cycle_id, kind, judgment, challenge_id, challenge_version, plan_version, session_id, pid, host,
				heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, cost_source, output)
			 VALUES (1, 1, 'judgment', 'J1', 1, 2, 1, 'sess-1', 10, 'h', '` + fixtureTS + `', '` + fixtureTS + `', '` + fixtureTS + `',
				'succeeded', 500000, 'judgment', 1234, 'reported', 'out-1')`,
			`INSERT INTO run (id, cycle_id, kind, challenge_id, challenge_version, session_id, resumed_from_run_id, pid, host,
				heartbeat_at, started_at, max_budget_usd, budget_bucket)
			 VALUES (2, 1, 'delegate', 1, 2, 'sess-2', 1, 11, 'h', '` + fixtureTS + `', '` + fixtureTS + `', 900000, 'impl')`,
			`INSERT INTO hold (id, challenge_id, question, from_status, raised_at, run_id)
			 VALUES (1, 1, 'need info?', 'in_progress', '` + fixtureTS + `', 2)`,
			`INSERT INTO activity (id, at, actor, channel, verification, entity, entity_id, action, before, after, run_id)
			 VALUES (1, '` + fixtureTS + `', 'alice', 'cli', 'none', 'challenge', 1, 'create', NULL, '{"status":"unclassified"}', 2)`,
			`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, comments_count, upstream_updated_at, read_comments_count, read_upstream_updated_at, created_at, updated_at)
			 VALUES (1, 's', 'o/r#1', 'https://example.invalid/o/r/1', '2:abc', 'open', 'in_policy', 5, '` + fixtureTS + `', 5, '` + fixtureTS + `', '` + fixtureTS + `', '` + fixtureTS + `')`,
		}
		for _, q := range stmts {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("legacy fixture write error = %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy store: %v", err)
	}

	// 古いストアは開くだけでは移行されない。明示の操作で移行してから開く。
	if _, err := MigrateWorkspace(context.Background(), dir); err != nil {
		t.Fatalf("MigrateWorkspace() error = %v", err)
	}
	s, err := OpenWorkspace(dir)
	if err != nil {
		t.Fatalf("OpenWorkspace() error = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenWorkspace_UpgradesSchemaVersion4StoreToVersion5(t *testing.T) {
	t.Parallel()
	s := openSchemaVersion4Fixture(t)
	ctx := context.Background()

	// AC-370: 版が 5 になる。
	if got, want := schemaVersionForTest(t, s), latestSchemaVersionForTest(t); got != want {
		t.Fatalf("schema version = %d, want %d (AC-370: 版 5 の表は保たれる)", got, want)
	}
	// #143: 既存の承認の行は plan_version が NULL のまま（推測で計画を割り当てない）。
	var total, nonNull int
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*), COUNT(plan_version) FROM approval`).Scan(&total, &nonNull)
	}); err != nil {
		t.Fatal(err)
	}
	if total == 0 || nonNull != 0 {
		t.Fatalf("approval rows = %d, with plan_version = %d, want >0 rows all NULL", total, nonNull)
	}

	// AC-371: 既存の課題・計画・承認・保留・作業ログ・対応の記録・run・周が
	// 件数と内容で保持される。
	detail, err := s.GetChallenge(ctx, "C-1")
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	if detail.Title != "legacy title" || detail.Version != 2 || detail.Status != "in_progress" {
		t.Fatalf("GetChallenge() = %+v (AC-371)", detail)
	}
	if detail.SourceBinding == nil || detail.SourceBinding.ExternalKey != "o/r#1" {
		t.Fatalf("SourceBinding = %+v (AC-371)", detail.SourceBinding)
	}
	if len(detail.Approvals) != 1 || len(detail.Operations) != 1 {
		t.Fatalf("approvals=%d operations=%d, want 1 and 1 (AC-371)", len(detail.Approvals), len(detail.Operations))
	}
	plans := loadTaskPlanRowsForTest(t, s, 1)
	if len(plans) != 1 || plans[0].Body != "plan body" || plans[0].Spec == nil || *plans[0].Spec != "spec body" {
		t.Fatalf("task_plan rows = %+v (AC-371)", plans)
	}
	holds := loadHoldRowsForTest(t, s, 1)
	if len(holds) != 1 || holds[0].Question != "need info?" || holds[0].RunID == nil || *holds[0].RunID != 2 {
		t.Fatalf("hold rows = %+v, want 1 row referencing run 2 (AC-371)", holds)
	}
	if got := loadActivityRunIDForTest(t, s, 1); got == nil || *got != 2 {
		t.Fatalf("activity.run_id = %v, want 2 (AC-371)", got)
	}
	activities, err := s.ListActivities(ctx, stringPtr("C-1"))
	if err != nil || len(activities) != 1 || activities[0].Action != "create" {
		t.Fatalf("activities = %+v err=%v (AC-371)", activities, err)
	}

	r1, err := loadRunForTest(t, s, 1)
	if err != nil || r1 == nil {
		t.Fatalf("loadRun(1) = %v, %v", r1, err)
	}
	if r1.Kind != runKindJudgment || r1.Judgment != judgmentJ1 || r1.ChallengeID != "C-1" || r1.ChallengeVersion != 2 ||
		r1.SessionID != "sess-1" || r1.Result != runResultSucceeded || r1.CostUSD == nil || *r1.CostUSD != 1234 ||
		r1.Output != "out-1" || r1.PlanVersion == nil || *r1.PlanVersion != 1 {
		t.Fatalf("run 1 = %+v (AC-371)", r1)
	}
	if r1.SlotID != nil || r1.Decider != "" || r1.DeciderRow != nil || r1.Repo != "" {
		t.Fatalf("run 1 new columns = %+v, want all NULL", r1)
	}
	r2, err := loadRunForTest(t, s, 2)
	if err != nil || r2 == nil {
		t.Fatalf("loadRun(2) = %v, %v", r2, err)
	}
	if r2.Kind != runKindDelegate || r2.ResumedFromRunID == nil || *r2.ResumedFromRunID != "R-1" || r2.Result != "" || r2.BudgetBucket != budgetBucketImpl {
		t.Fatalf("run 2 = %+v (AC-371)", r2)
	}
	// 24 列すべてを移行前の値と突き合わせる（フィクスチャの値は既定値以外）。
	for id, want := range map[int64]string{
		1: "1|1|judgment|J1|1|2|1|sess-1|0||10|h|" + fixtureTS + "|" + fixtureTS + "|" + fixtureTS + "|succeeded|0|500000|judgment|1234|reported||out-1|",
		2: "2|1|delegate||1|2||sess-2|0|1|11|h|" + fixtureTS + "|" + fixtureTS + "|||0|900000|impl|||||",
	} {
		if got := legacyRunRowStringForTest(t, s, id); got != want {
			t.Fatalf("run %d row = %q, want %q (AC-371)", id, got, want)
		}
	}
	if got := countRowsForTest(t, s, "run"); got != 2 {
		t.Fatalf("run count = %d, want 2", got)
	}
	if got := countRowsForTest(t, s, "cycle"); got != 1 {
		t.Fatalf("cycle count = %d, want 1", got)
	}

	// 作り直した run でも、課題ごとの終了していない run の排他（AC-168）が効く。
	if _, err := insertRunForTest(t, s, 1, validInsertRunInput()); !errors.Is(err, errActiveRunExists) {
		t.Fatalf("insertRun(active challenge) error = %v, want errActiveRunExists", err)
	}
	// 外部キーが有効なまま（孤児の run_id を拒否する）。
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id) VALUES (1, 'q', 'in_progress', ?, 999)`, fixtureTS)
		return err
	}); err == nil {
		t.Fatalf("hold with dangling run_id was accepted, want foreign key failure")
	}
}

func TestOpenWorkspace_Version5ColumnSetIsFixed(t *testing.T) {
	t.Parallel()
	s := openSchemaVersion4Fixture(t)

	wantRun := []string{
		"id", "cycle_id", "kind", "judgment", "challenge_id", "challenge_version", "plan_version",
		"session_id", "session_id_mismatch", "resumed_from_run_id", "pid", "host", "heartbeat_at",
		"started_at", "ended_at", "result", "rate_limited", "max_budget_usd", "budget_bucket",
		"cost_usd", "cost_source", "reported_total_cost_usd", "output", "error",
		"slot_id", "decider", "decider_row", "repo", "flywheel_version", "task_id", "operation_id", "reflect", "engine", "provider_usage", "observation_unchanged", "contract_run_id",
		"observation_count", "observation_last_run_id", "observation_last_started_at",
	}
	if got := pragmaTableInfoColumnsForTest(t, s, "run"); !stringSlicesEqual(got, wantRun) {
		t.Fatalf("run columns = %v, want %v", got, wantRun)
	}
	wantSlot := []string{"id", "repo", "provider", "path", "state", "run_id", "attention_reason", "attention_at"}
	if got := pragmaTableInfoColumnsForTest(t, s, "slot"); !stringSlicesEqual(got, wantSlot) {
		t.Fatalf("slot columns = %v, want %v", got, wantSlot)
	}
	wantArtifact := []string{"id", "run_id", "kind", "ref", "state", "base", "verified_at", "verified_head_sha", "role"}
	if got := pragmaTableInfoColumnsForTest(t, s, "run_artifact"); !stringSlicesEqual(got, wantArtifact) {
		t.Fatalf("run_artifact columns = %v, want %v", got, wantArtifact)
	}
	tp := pragmaTableInfoColumnsForTest(t, s, "task_plan")
	if !containsString(tp, "impl_budget_usd") || !containsString(tp, "review_budget_usd") {
		t.Fatalf("task_plan columns = %v, want impl_budget_usd and review_budget_usd", tp)
	}
}

func TestSchemaV5_FreshStoreHasSlotTables(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if got, want := schemaVersionForTest(t, s), latestSchemaVersionForTest(t); got != want {
		t.Fatalf("schema version = %d, want %d", got, want)
	}
	if !tableExistsForTest(t, s, "slot") || !tableExistsForTest(t, s, "run_artifact") {
		t.Fatalf("slot and run_artifact tables must exist")
	}
}

// --- slot ---

func insertSlotForTest(t *testing.T, s *Store, in insertSlotInput) (*slotRow, error) {
	t.Helper()
	var out *slotRow
	err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		r, err := insertSlot(context.Background(), tx, in)
		out = r
		return err
	})
	return out, classifyReadWriteErr(err)
}

func validSlotInput() insertSlotInput {
	return insertSlotInput{Repo: "o/r", Provider: slotProviderWorktree, Path: "/tmp/slot-1"}
}

func mustSlotForTest(t *testing.T, s *Store) (*slotRow, int64) {
	t.Helper()
	slot, err := insertSlotForTest(t, s, validSlotInput())
	if err != nil {
		t.Fatalf("insertSlot() error = %v", err)
	}
	id, ok := parseSlotID(slot.ID)
	if !ok {
		t.Fatalf("slot ID %q is not SL-<n>", slot.ID)
	}
	return slot, id
}

func TestInsertSlot_CreatesIdleSlotAndRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	slot, err := insertSlotForTest(t, s, validSlotInput())
	if err != nil {
		t.Fatalf("insertSlot() error = %v", err)
	}
	if slot.ID != "SL-1" || slot.Repo != "o/r" || slot.Provider != slotProviderWorktree || slot.Path != "/tmp/slot-1" ||
		slot.State != slotStateIdle || slot.RunID != nil || slot.AttentionReason != "" {
		t.Fatalf("slot = %+v", slot)
	}
	for name, in := range map[string]insertSlotInput{
		"empty repo":       {Provider: slotProviderClone, Path: "/p"},
		"bad provider":     {Repo: "o/r", Provider: "container", Path: "/p"},
		"empty path":       {Repo: "o/r", Provider: slotProviderClone},
		"empty provider":   {Repo: "o/r", Path: "/p"},
		"uppercase clone":  {Repo: "o/r", Provider: "Clone", Path: "/p"},
		"whitespace":       {Repo: "o/r", Provider: " clone", Path: "/p"},
		"worktree-with-nl": {Repo: "o/r", Provider: "worktree\n", Path: "/p"},
	} {
		if _, err := insertSlotForTest(t, s, in); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s: insertSlot() error = %v, want ErrValidation", name, err)
		}
	}
}

func TestUpdateSlotState_RecordsAttentionReasonAndEnforcesConsistency(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	_, slotID := mustSlotForTest(t, s)
	cid := mustCreateChallengeInternalID(t, s, "c")
	run, err := insertRunForTest(t, s, cid, validInsertRunInput())
	if err != nil {
		t.Fatalf("insertRun: %v", err)
	}
	runID := mustParseRunIDForTest(t, run.ID)

	update := func(state slotState, rid *int64, reason string) (*slotRow, error) {
		var out *slotRow
		err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
			r, err := updateSlotState(context.Background(), tx, slotID, state, rid, reason)
			out = r
			return err
		})
		return out, err
	}

	busy, err := update(slotStateBusy, &runID, "")
	if err != nil || busy.State != slotStateBusy || busy.RunID == nil || *busy.RunID != run.ID {
		t.Fatalf("busy = %+v err=%v", busy, err)
	}
	na, err := update(slotStateNeedsAttention, nil, "uncommitted changes in /tmp/slot-1")
	if err != nil || na.State != slotStateNeedsAttention || na.AttentionReason != "uncommitted changes in /tmp/slot-1" || na.RunID != nil {
		t.Fatalf("needs_attention = %+v err=%v", na, err)
	}
	idle, err := update(slotStateIdle, nil, "")
	if err != nil || idle.State != slotStateIdle || idle.AttentionReason != "" {
		t.Fatalf("idle = %+v err=%v (reason must be cleared)", idle, err)
	}

	for name, c := range map[string]struct {
		state  slotState
		rid    *int64
		reason string
	}{
		"busy without run":           {slotStateBusy, nil, ""},
		"idle with run":              {slotStateIdle, &runID, ""},
		"needs_attention w/o reason": {slotStateNeedsAttention, nil, ""},
		"idle with reason":           {slotStateIdle, nil, "x"},
		"unknown state":              {"broken", nil, ""},
	} {
		if _, err := update(c.state, c.rid, c.reason); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s: error = %v, want ErrValidation", name, err)
		}
	}
}

// AC-280: 1 つのスロットを使う終了していない run を 2 つ書き込もうとするとストアが拒否する。
func TestInsertRun_RejectsSecondActiveRunForSameSlot(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	_, slotID := mustSlotForTest(t, s)
	c1 := mustCreateChallengeInternalID(t, s, "c1")
	c2 := mustCreateChallengeInternalID(t, s, "c2")

	in := validInsertRunInput()
	in.SlotID = &slotID
	first, err := insertRunForTest(t, s, c1, in)
	if err != nil {
		t.Fatalf("insertRun(1回目) error = %v", err)
	}
	if first.SlotID == nil || *first.SlotID != "SL-1" {
		t.Fatalf("run.SlotID = %v, want SL-1", first.SlotID)
	}
	if _, err := insertRunForTest(t, s, c2, in); !errors.Is(err, errActiveSlotRunExists) {
		t.Fatalf("insertRun(2回目・同じスロット) error = %v, want errActiveSlotRunExists (AC-280)", err)
	}
	// スロットを指定しない run や別のスロットの run は妨げない。
	if _, err := insertRunForTest(t, s, c2, validInsertRunInput()); err != nil {
		t.Fatalf("insertRun(スロットなし) error = %v", err)
	}
	// 終了すれば同じスロットを使える。
	if _, err := updateRunEndForTest(t, s, mustParseRunIDForTest(t, first.ID), updateRunEndInput{
		EndedAt: time.Now(), Result: runResultSucceeded,
	}); err != nil {
		t.Fatalf("updateRunEnd: %v", err)
	}
	c3 := mustCreateChallengeInternalID(t, s, "c3")
	if _, err := insertRunForTest(t, s, c3, in); err != nil {
		t.Fatalf("insertRun(終了後の再利用) error = %v", err)
	}
}

// ストア自身（スキーマ）がスロットの排他を拒否する（core の検査を経由しない生の INSERT）。
func TestStore_RawInsertRejectsSecondActiveRunForSameSlot(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	_, slotID := mustSlotForTest(t, s)
	ins := `INSERT INTO run (kind, pid, host, heartbeat_at, started_at, max_budget_usd, budget_bucket, slot_id, repo)
	        VALUES ('predict', 1, 'h', ?, ?, 1, 'predict', ?, 'o/r')`
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(ins, fixtureTS, fixtureTS, slotID)
		return err
	}); err != nil {
		t.Fatalf("first raw insert: %v", err)
	}
	err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(ins, fixtureTS, fixtureTS, slotID)
		return err
	})
	if !store.IsUniqueViolation(err) {
		t.Fatalf("second raw insert error = %v, want unique violation (AC-280)", err)
	}
}

func TestInsertRun_DeciderValidation(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	cid := mustCreateChallengeInternalID(t, s, "c")
	row := int64Ptr(3)

	in := validInsertRunInput()
	in.Decider, in.DeciderRow = deciderChild, row
	r, err := insertRunForTest(t, s, cid, in)
	if err != nil {
		t.Fatalf("insertRun() error = %v", err)
	}
	if r.Decider != deciderChild || r.DeciderRow == nil || *r.DeciderRow != 3 {
		t.Fatalf("run = %+v", r)
	}
	for name, mut := range map[string]func(*insertRunInput){
		"decider without row": func(in *insertRunInput) { in.Decider, in.DeciderRow = deciderHuman, nil },
		"row without decider": func(in *insertRunInput) { in.Decider, in.DeciderRow = "", int64Ptr(1) },
		"row 0":               func(in *insertRunInput) { in.Decider, in.DeciderRow = deciderHuman, int64Ptr(0) },
		"row 6":               func(in *insertRunInput) { in.Decider, in.DeciderRow = deciderParent, int64Ptr(6) },
		"unknown decider":     func(in *insertRunInput) { in.Decider, in.DeciderRow = "robot", int64Ptr(1) },
		"predict bucket":      func(in *insertRunInput) { in.BudgetBucket = budgetBucketPredict },
	} {
		bad := validInsertRunInput()
		mut(&bad)
		if _, err := insertRunForTest(t, s, cid, bad); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s: error = %v, want ErrValidation", name, err)
		}
	}
}

func validPredictRunInput() insertRunInput {
	return insertRunInput{
		Kind: runKindPredict, PID: 7, Host: "h",
		HeartbeatAt:  time.Date(2026, 10, 1, 0, 5, 0, 0, time.UTC),
		StartedAt:    time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		MaxBudgetUSD: 100_000, BudgetBucket: budgetBucketPredict,
	}
}

// insertLegacyPredictRunTx は、過去の実行の記録として残っている predict の行を、書き込みの検査を通さずに
// 作る（新しく作る経路は無い。読み取り・終わらせる更新が過去の行を受け付けることを確かめるための準備）。
func insertLegacyPredictRunTx(ctx context.Context, tx *sql.Tx, in insertRunInput) (int64, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO run (kind, pid, host, heartbeat_at, started_at, rate_limited, max_budget_usd, budget_bucket, repo)
		 VALUES ('predict', ?, ?, ?, ?, 0, ?, 'predict', 'o/r')`,
		in.PID, in.Host, formatTimestamp(in.HeartbeatAt), formatTimestamp(in.StartedAt), in.MaxBudgetUSD)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func insertLegacyPredictRunForTest(t *testing.T, s *Store) int64 {
	t.Helper()
	var id int64
	err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		var err error
		id, err = insertLegacyPredictRunTx(context.Background(), tx, validPredictRunInput())
		return err
	})
	if err != nil {
		t.Fatalf("insert legacy predict run: %v", err)
	}
	return id
}

// 新しく作る run には、predict・J9・predict の予算の枠を受け付けない。
func TestInsertRun_RejectsPredictJ9AndPredictBucket(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if _, err := insertRunForTest(t, s, 0, validPredictRunInput()); !errors.Is(err, ErrValidation) {
		t.Fatalf("insertRun(predict): error = %v, want ErrValidation", err)
	}
	j9 := validInsertRunInput()
	j9.Kind, j9.Judgment, j9.ChallengeVersion, j9.SessionID, j9.BudgetBucket = runKindJudgment, judgmentJ9, 0, "s", budgetBucketJudgment
	if _, err := insertRunForTest(t, s, 0, j9); !errors.Is(err, ErrValidation) {
		t.Fatalf("insertRun(J9): error = %v, want ErrValidation", err)
	}
	cid := mustCreateChallengeInternalID(t, s, "c")
	bucket := validInsertRunInput()
	bucket.BudgetBucket = budgetBucketPredict
	if _, err := insertRunForTest(t, s, cid, bucket); !errors.Is(err, ErrValidation) {
		t.Fatalf("insertRun(predict bucket): error = %v, want ErrValidation", err)
	}
	// 判断点を呼ぶ口も J9 を受け付ける形では入らない（J8 は通る）。
	j8 := validInsertRunInput()
	j8.Kind, j8.Judgment, j8.ChallengeVersion, j8.SessionID, j8.BudgetBucket = runKindJudgment, judgmentJ8, 0, "s", budgetBucketJudgment
	if _, err := insertRunForTest(t, s, 0, j8); err != nil {
		t.Fatalf("insertRun(J8): %v", err)
	}
}

// 過去の predict の行は読め、終わっていない行を終わらせる更新は、サイクルの後片付けの「中断」（interrupted）だけを受け付ける
// （それ以外の結果・cost_source: delta は受け付けない。出どころ: core の見直しの区切り S1・全体のレビュー）。
func TestLegacyPredictRun_CanBeReadAndFinished(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	end := func(res runResult, src costSource) error {
		id := insertLegacyPredictRunForTest(t, s)
		r, err := loadRunForTest(t, s, id)
		if err != nil || r == nil || r.Kind != runKindPredict || r.BudgetBucket != budgetBucketPredict {
			t.Fatalf("legacy predict run = %+v, err = %v", r, err)
		}
		_, err = updateRunEndForTest(t, s, id, updateRunEndInput{
			EndedAt: time.Now(), Result: res, CostSource: src, CostUSD: int64Ptr(10),
		})
		return err
	}
	if err := end(runResultInterrupted, costSourceReported); err != nil {
		t.Fatalf("predict result interrupted: error = %v", err)
	}
	if err := end(runResultInterrupted, costSourceUnknown); err != nil {
		t.Fatalf("predict unknown cost source: %v", err)
	}
	for _, res := range []runResult{runResultSucceeded, runResultLaunchFailed, runResultTimedOut, runResultMalformed,
		runResultErrored, runResultBudgetExhausted, runResultInvalidOutput} {
		if err := end(res, costSourceReported); !errors.Is(err, ErrValidation) {
			t.Fatalf("predict result %s: error = %v, want ErrValidation", res, err)
		}
	}
	if err := end(runResultInterrupted, costSourceDelta); !errors.Is(err, ErrValidation) {
		t.Fatalf("predict delta cost source: error = %v, want ErrValidation", err)
	}
}

// --- run_artifact ---

func TestRunArtifact_InsertListAndValidation(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	cid := mustCreateChallengeInternalID(t, s, "c")
	run, err := insertRunForTest(t, s, cid, validInsertRunInput())
	if err != nil {
		t.Fatalf("insertRun: %v", err)
	}
	runID := mustParseRunIDForTest(t, run.ID)
	verified := time.Date(2026, 10, 1, 1, 2, 3, 0, time.UTC)

	write := func(in insertRunArtifactInput) (*runArtifactRow, error) {
		var out *runArtifactRow
		err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
			r, err := insertRunArtifact(context.Background(), tx, runID, in)
			out = r
			return err
		})
		return out, err
	}
	pr, err := write(insertRunArtifactInput{Kind: artifactKindPR, Ref: "o/r#5", State: artifactStateOpen, Base: "main", VerifiedAt: &verified})
	if err != nil {
		t.Fatalf("insert pr: %v", err)
	}
	if pr.RunID != run.ID || pr.Kind != artifactKindPR || pr.State != artifactStateOpen || pr.Base != "main" ||
		pr.VerifiedAt == nil || !pr.VerifiedAt.Equal(verified) {
		t.Fatalf("pr = %+v", pr)
	}
	if _, err := write(insertRunArtifactInput{Kind: artifactKindBranch, Ref: "feat/x"}); err != nil {
		t.Fatalf("insert branch: %v", err)
	}
	c, err := write(insertRunArtifactInput{Kind: artifactKindCommit, Ref: "abc123"})
	if err != nil || c.State != "" || c.Base != "" || c.VerifiedAt != nil {
		t.Fatalf("commit = %+v err=%v", c, err)
	}
	for name, in := range map[string]insertRunArtifactInput{
		"bad kind":        {Kind: "tag", Ref: "x"},
		"empty ref":       {Kind: artifactKindBranch},
		"bad pr state":    {Kind: artifactKindPR, Ref: "x", State: "draft"},
		"state on branch": {Kind: artifactKindBranch, Ref: "x", State: artifactStateOpen},
		"state on commit": {Kind: artifactKindCommit, Ref: "x", State: artifactStateMerged},
	} {
		if _, err := write(in); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s: error = %v, want ErrValidation", name, err)
		}
	}

	var list []runArtifactRow
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		var err error
		list, err = listRunArtifacts(context.Background(), tx, runID)
		return err
	}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 3 || list[0].Kind != artifactKindPR || list[1].Kind != artifactKindBranch || list[2].Kind != artifactKindCommit {
		t.Fatalf("list = %+v", list)
	}

	// 存在しない run への成果物は外部キー違反で拒否される。
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := insertRunArtifact(context.Background(), tx, 9999, insertRunArtifactInput{Kind: artifactKindBranch, Ref: "x"})
		return err
	}); err == nil {
		t.Fatalf("artifact for missing run accepted")
	}
}

// M3P11: slot・run_artifact の書き込みは作業ログに載せない。
func TestSlotAndRunArtifactWritesDoNotAppearInActivity(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	cid := mustCreateChallengeInternalID(t, s, "c")
	before := countRowsForTest(t, s, "activity")

	_, slotID := mustSlotForTest(t, s)
	in := validInsertRunInput()
	in.SlotID = &slotID
	run, err := insertRunForTest(t, s, cid, in)
	if err != nil {
		t.Fatalf("insertRun: %v", err)
	}
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := insertRunArtifact(context.Background(), tx, mustParseRunIDForTest(t, run.ID),
			insertRunArtifactInput{Kind: artifactKindBranch, Ref: "b"}); err != nil {
			return err
		}
		_, err := updateSlotState(context.Background(), tx, slotID, slotStateNeedsAttention, nil, "path missing")
		return err
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := countRowsForTest(t, s, "activity"); got != before {
		t.Fatalf("activity rows = %d, want %d (M3P11)", got, before)
	}
}

// --- 計画の枠の上書き ---

func TestPlanBudgetOverride_SetLoadAndClear(t *testing.T) {
	t.Parallel()
	s := openSchemaVersion4Fixture(t)
	ctx := context.Background()

	var o *planBudgetOverride
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		o, err = loadPlanBudgetOverride(ctx, tx, 1, 1)
		return err
	}); err != nil || o == nil || o.ImplBudgetUSD != nil || o.ReviewBudgetUSD != nil {
		t.Fatalf("initial override = %+v err=%v, want empty (既存の計画は上書きなし)", o, err)
	}

	set := func(v planBudgetOverride, ver int64) (bool, error) {
		var ok bool
		err := s.db.Write(ctx, func(tx *sql.Tx) error {
			var err error
			ok, err = setPlanBudgetOverride(ctx, tx, 1, ver, v)
			return err
		})
		return ok, err
	}
	if ok, err := set(planBudgetOverride{ImplBudgetUSD: int64Ptr(12_000_000), ReviewBudgetUSD: int64Ptr(3_000_000)}, 1); err != nil || !ok {
		t.Fatalf("set = %v, %v", ok, err)
	}
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		o, err = loadPlanBudgetOverride(ctx, tx, 1, 1)
		return err
	}); err != nil || o.ImplBudgetUSD == nil || *o.ImplBudgetUSD != 12_000_000 || *o.ReviewBudgetUSD != 3_000_000 {
		t.Fatalf("override = %+v err=%v", o, err)
	}
	if ok, err := set(planBudgetOverride{ImplBudgetUSD: int64Ptr(1)}, 7); err != nil || ok {
		t.Fatalf("set for missing plan version = %v, %v, want false,nil", ok, err)
	}
	if _, err := set(planBudgetOverride{ImplBudgetUSD: int64Ptr(0)}, 1); !errors.Is(err, ErrValidation) {
		t.Fatalf("set(0) error = %v, want ErrValidation", err)
	}
	if ok, err := set(planBudgetOverride{}, 1); err != nil || !ok {
		t.Fatalf("clear = %v, %v", ok, err)
	}
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		o, err = loadPlanBudgetOverride(ctx, tx, 1, 1)
		return err
	}); err != nil || o.ImplBudgetUSD != nil || o.ReviewBudgetUSD != nil {
		t.Fatalf("cleared override = %+v err=%v", o, err)
	}
}

func countRowsForTest(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
	}); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// legacyRunRowStringForTest は 0004 までに存在した run の 24 列を "|" 区切りで返す
// （NULL は空文字）。
func legacyRunRowStringForTest(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var out string
	err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT
			id || '|' || ifnull(cycle_id,'') || '|' || kind || '|' || ifnull(judgment,'') || '|' || ifnull(challenge_id,'') || '|' ||
			ifnull(challenge_version,'') || '|' || ifnull(plan_version,'') || '|' || ifnull(session_id,'') || '|' || session_id_mismatch || '|' ||
			ifnull(resumed_from_run_id,'') || '|' || pid || '|' || host || '|' || heartbeat_at || '|' || started_at || '|' ||
			ifnull(ended_at,'') || '|' || ifnull(result,'') || '|' || rate_limited || '|' || max_budget_usd || '|' || budget_bucket || '|' ||
			ifnull(cost_usd,'') || '|' || ifnull(cost_source,'') || '|' || ifnull(reported_total_cost_usd,'') || '|' ||
			ifnull(output,'') || '|' || ifnull(error,'')
			FROM run WHERE id = ?`, id).Scan(&out)
	})
	if err != nil {
		t.Fatalf("legacyRunRowStringForTest(%d): %v", id, err)
	}
	return out
}

func TestInsertSlot_RejectsSameRepoAndPath(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if _, err := insertSlotForTest(t, s, validSlotInput()); err != nil {
		t.Fatalf("insertSlot() error = %v", err)
	}
	if _, err := insertSlotForTest(t, s, validSlotInput()); !store.IsUniqueViolation(err) {
		t.Fatalf("duplicate (repo, path) error = %v, want unique violation", err)
	}
	other := validSlotInput()
	other.Path = "/tmp/slot-2"
	if _, err := insertSlotForTest(t, s, other); err != nil {
		t.Fatalf("different path error = %v", err)
	}
}

func TestInsertRun_SlotSpecifiedButChallengeCollisionIsChallengeError(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	_, slot1 := mustSlotForTest(t, s)
	other := validSlotInput()
	other.Path = "/tmp/slot-2"
	sl2, err := insertSlotForTest(t, s, other)
	if err != nil {
		t.Fatalf("insertSlot: %v", err)
	}
	slot2, _ := parseSlotID(sl2.ID)
	cid := mustCreateChallengeInternalID(t, s, "c")

	a := validInsertRunInput()
	a.SlotID = &slot1
	if _, err := insertRunForTest(t, s, cid, a); err != nil {
		t.Fatalf("first: %v", err)
	}
	b := validInsertRunInput()
	b.SlotID = &slot2
	if _, err := insertRunForTest(t, s, cid, b); !errors.Is(err, errActiveRunExists) {
		t.Fatalf("same challenge, other slot error = %v, want errActiveRunExists", err)
	}
	c2 := mustCreateChallengeInternalID(t, s, "c2")
	if _, err := insertRunForTest(t, s, c2, b); err != nil {
		t.Fatalf("other challenge, other slot error = %v", err)
	}
}

func TestOpenWorkspace_Version5KeepsCycleAndLockColumns(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if got := pragmaTableInfoColumnsForTest(t, s, "cycle"); !stringSlicesEqual(got,
		[]string{"id", "trigger", "started_at", "ended_at", "result", "budget_usd", "spent_usd", "end_reason", "rounds", "stop_requested_at", "pid", "host", "side", "halt_reason", "halted_at"}) {
		t.Fatalf("cycle columns = %v", got)
	}
	if got := pragmaTableInfoColumnsForTest(t, s, "lock"); !stringSlicesEqual(got,
		[]string{"name", "holder", "pid", "host", "acquired_at", "heartbeat_at"}) {
		t.Fatalf("lock columns = %v", got)
	}
}

// #143: 0006 は approval に計画の版の列（plan_version。NULL 可）を足す。
func TestSchemaV6_ApprovalHasNullablePlanVersionColumn(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if cols := pragmaTableInfoColumnsForTest(t, s, "approval"); !containsString(cols, "plan_version") || !containsString(cols, "target_version") {
		t.Fatalf("approval columns = %v, want plan_version and target_version", cols)
	}
}

// 過去の predict・J9 の行は、一覧・費用の集計・書き出し→再構築で、別の値へ書き換わらずに通る。
func TestLegacyPredictAndJ9Rows_SurviveListMetricsAndExportImport(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	insertLegacyPredictRunForTest(t, s)
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		now := formatTimestamp(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
		_, err := tx.ExecContext(ctx,
			`INSERT INTO run (kind, judgment, session_id, pid, host, heartbeat_at, started_at, ended_at, result, rate_limited, max_budget_usd, budget_bucket, cost_usd, cost_source)
			 VALUES ('judgment', 'J9', 's', 1, 'h', ?, ?, ?, 'succeeded', 0, 500000, 'judgment', 1000, 'reported')`, now, now, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check := func(name string, st *Store) {
		runs, err := st.ListRunsWithoutReap(ctx, RunListOptions{})
		if err != nil {
			t.Fatalf("%s: list: %v", name, err)
		}
		var predict, j9 bool
		for _, r := range runs {
			predict = predict || r.Kind == runKindPredict
			j9 = j9 || (r.Kind == runKindJudgment && r.Judgment == judgmentJ9)
		}
		if len(runs) != 2 || !predict || !j9 {
			t.Fatalf("%s: runs = %+v, want the predict run and the J9 run unchanged", name, runs)
		}
		if _, err := st.Metrics(ctx, MetricsOptions{}); err != nil {
			t.Fatalf("%s: metrics: %v", name, err)
		}
		// 値は別の値へ書き換わらない（生の行で確かめる）。
		var bucket, repo string
		if err := st.db.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT budget_bucket, repo FROM run WHERE kind = 'predict'`).Scan(&bucket, &repo)
		}); err != nil || bucket != "predict" || repo != "o/r" {
			t.Fatalf("%s: predict row bucket=%q repo=%q err=%v", name, bucket, repo, err)
		}
		var cost int64
		var result, src string
		if err := st.db.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT cost_usd, result, cost_source FROM run WHERE judgment = 'J9'`).Scan(&cost, &result, &src)
		}); err != nil || cost != 1000 || result != "succeeded" || src != "reported" {
			t.Fatalf("%s: J9 row cost=%d result=%q src=%q err=%v", name, cost, result, src, err)
		}
	}
	check("source", s)
	data, _, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := newStoreForTest(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("import: %v", err)
	}
	check("imported", dst)
}
