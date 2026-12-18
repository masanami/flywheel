package core

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

// bundleRun は束の試験の契約のコマンドの run の素。
type bundleRun struct {
	id          int64 // 0 なら自動採番
	startedAt   string
	marked      bool
	count       int
	lastRunID   int64  // 0 なら NULL
	lastStarted string // "" なら NULL
}

func insertBundleRun(tx *sql.Tx, cid int64, r bundleRun) error {
	var id, lastRun, lastAt any
	if r.id != 0 {
		id = r.id
	}
	if r.lastRunID != 0 {
		lastRun = r.lastRunID
	}
	if r.lastStarted != "" {
		lastAt = r.lastStarted
	}
	count := r.count
	if count == 0 {
		count = 1
	}
	_, err := tx.Exec(`INSERT INTO run (id, kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result,
		max_budget_usd, budget_bucket, cost_usd, observation_unchanged, observation_count, observation_last_run_id, observation_last_started_at)
		VALUES (?, 'contract', ?, 1, 's', 1, 'h', ?, ?, ?, 'succeeded', 1000000, 'impl', 0, ?, ?, ?, ?)`,
		id, cid, r.startedAt, r.startedAt, r.startedAt, r.marked, count, lastRun, lastAt)
	return err
}

func tsAt(minute int) string {
	return formatTimestamp(time.Date(2026, 12, 17, 0, minute, 0, 0, time.UTC))
}

// 件数 1・2・300 の束の行で、show の束と runs の JSON の元の値が、束の行の件数の合計と最初・最後の確認の時刻になる。
// 費用の出所だけが違う束の行 2 つは、表示の束 1 つになる（AC-4f552c5a・AC-f1ce73a5）。
func TestObservationBundle_ShowAndRunsReadCountsAndTimes(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	cid := mustCreateChallengeInternalID(t, s, "bundle")
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		for _, r := range []bundleRun{
			{id: 1, startedAt: tsAt(0), marked: true},                                                      // 件数 1（既存の印付きの行と同じ）
			{id: 2, startedAt: tsAt(1), marked: true, count: 2, lastRunID: 5, lastStarted: tsAt(4)},        // 件数 2
			{id: 10, startedAt: tsAt(10), marked: true, count: 300, lastRunID: 400, lastStarted: tsAt(50)}, // 件数 300
			{id: 11, startedAt: tsAt(60), marked: false, count: 1},                                         // 変化のあった呼び出し
			{id: 12, startedAt: tsAt(70), marked: true, count: 3, lastRunID: 20, lastStarted: tsAt(80)},    // 2 つ目の束
		} {
			if err := insertBundleRun(tx, cid, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetChallenge(context.Background(), formatChallengeID(cid))
	if err != nil {
		t.Fatal(err)
	}
	// 件数 1・2・300・3 の束の行 4 つは、結び付きの記録が無い過去の行と同じく 1 つの表示の束になる。
	if len(d.ObservationGroups) != 1 {
		t.Fatalf("groups = %+v, want 1", d.ObservationGroups)
	}
	g := d.ObservationGroups[0]
	if g.Count != 1+2+300+3 || g.FirstRunID != "R-1" || g.LastRunID != "R-12" || !g.FirstAt.Equal(mustTS(t, tsAt(0))) || !g.LastAt.Equal(mustTS(t, tsAt(80))) {
		t.Errorf("group = %+v, want count 306 R-1…R-12 %s〜%s", g, tsAt(0), tsAt(80))
	}
	if len(d.Runs) != 1 || d.Runs[0].ID != "R-11" {
		t.Errorf("runs = %+v, want only the change R-11", d.Runs)
	}
	// 束を開いた中は、束の行の古い順のまま（件数・最後の確認の時刻を持つ）。
	runs, err := s.ListRuns(context.Background(), RunListOptions{
		ChallengeID:      bundlePtr(formatChallengeID(cid)),
		ObservationGroup: &RunObservationRange{FirstRunID: "R-1", LastRunID: "R-10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]any{}
	for _, r := range runs {
		got[r.ID] = [2]any{r.ObservationCount, r.ObservationLastStartedAt.UTC().Format(time.RFC3339)}
	}
	want := map[string][2]any{
		"R-1":  {1, mustTS(t, tsAt(0)).Format(time.RFC3339)},
		"R-2":  {2, mustTS(t, tsAt(4)).Format(time.RFC3339)},
		"R-10": {300, mustTS(t, tsAt(50)).Format(time.RFC3339)},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("bundle rows = %v, want %v", got, want)
	}
}

func mustTS(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := parseTimestamp(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// 実行の一覧は、束の行を最後の確認の始まり、ほかの行を自身の始まりに置いて新しい順に並べる。
// 委譲 A の途中で別の実行 B が終わり A の確認が続いたとき A が上に出る。A の最後の確認より後に始まった C は A より上に出る。
// 同じ時刻は、最後の確認の ID の大きい方が先。件数の上限もこの並びで切る（AC-6dac3e0a）。
func TestObservationBundle_ListRunsOrdersByLastObservation(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	cid := mustCreateChallengeInternalID(t, s, "order")
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		for _, r := range []bundleRun{
			{id: 1, startedAt: tsAt(0), marked: true, count: 5, lastRunID: 30, lastStarted: tsAt(30)}, // A: 最初の確認は最も古いが、最後の確認は 30 分
			{id: 2, startedAt: tsAt(10)}, // B
			{id: 3, startedAt: tsAt(40)}, // C: A の最後の確認より後
			{id: 4, startedAt: tsAt(30)}, // D: A の最後の確認と同じ時刻。最後の確認の ID は 4 < 30 なので A が先
			{id: 40, startedAt: tsAt(20), marked: true, count: 2, lastRunID: 41, lastStarted: tsAt(25)},
			{id: 50, startedAt: tsAt(25)}, // E: 40 の最後の確認と同じ時刻で、ID が 50 > 41 なので E が先
		} {
			if err := insertBundleRun(tx, cid, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ids := func(opt RunListOptions) string {
		opt.ChallengeID = bundlePtr(formatChallengeID(cid))
		runs, err := s.ListRuns(context.Background(), opt)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range runs {
			out = append(out, r.ID)
		}
		return strings.Join(out, " ")
	}
	if got, want := ids(RunListOptions{}), "R-3 R-1 R-4 R-50 R-40 R-2"; got != want {
		t.Errorf("order = %s, want %s", got, want)
	}
	if got, want := ids(RunListOptions{Limit: 2}), "R-3 R-1"; got != want {
		t.Errorf("limited = %s, want %s (the limit cuts in the same order)", got, want)
	}
	// since を最初と最後の確認の間にすると、束の行が返る。最後の確認より後にすると返らない。
	since := mustTS(t, tsAt(5))
	if got, want := ids(RunListOptions{Since: &since}), "R-3 R-1 R-4 R-50 R-40 R-2"; got != want {
		t.Errorf("since between first and last = %s, want %s (the bundle row R-1 is included)", got, want)
	}
	since = mustTS(t, tsAt(30))
	if got, want := ids(RunListOptions{Since: &since}), "R-3"; got != want {
		t.Errorf("since at the last observation = %s, want %s (not strictly after)", got, want)
	}
}

// 列を足す前の版（78）のストアに印付きの行と変化ありの行を置き、移行の前後で run の行数・足した 3 列を除く全列の値・
// 束の件数と時刻が一致する。足した 3 列は、件数 1・NULL・NULL（AC-eca4a913・AC-8e5ae5d3）。
func TestObservationBundle_MigrationKeepsExistingRows(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	const from = observationBundleSchemaVersion - 1
	coretest.CreateStoreAtSchema(t, ws, from)
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenExisting(storeDBPath(ws), ms[:from])
	if err != nil {
		t.Fatal(err)
	}
	seedLegacyBundleRuns(t, db)
	oldCols := runColumnsExcept(t, db)
	before := dumpRunRows(t, db, oldCols)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := MigrateWorkspace(ctx, ws)
	if err != nil || r.FromVersion != from || r.ToVersion < observationBundleSchemaVersion {
		t.Fatalf("migration %+v: %v", r, err)
	}
	s, err := OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	after := dumpRunRows(t, s.db, oldCols)
	if before != after {
		t.Errorf("run rows changed by the migration\nbefore:\n%s\nafter:\n%s", before, after)
	}
	newCols := dumpRunRows(t, s.db, []string{"observation_count", "observation_last_run_id", "observation_last_started_at"})
	for _, line := range strings.Split(strings.TrimSpace(newCols), "\n") {
		if line != "1|NULL|NULL" {
			t.Errorf("added columns = %q, want 1|NULL|NULL", line)
		}
	}
	assertLegacyGroup(t, s)
}

// seedLegacyBundleRuns は、課題 1 件に、印付きの確認 3 行と変化のあった呼び出し 1 行（契約の実行に結び付けない）を置く。
func seedLegacyBundleRuns(t *testing.T, db *store.DB) {
	t.Helper()
	err := db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('c', 'unclassified', 'alice', '2026-09-21T00:00:00.000Z', '2026-09-21T00:00:00.000Z')`); err != nil {
			return err
		}
		for _, q := range []struct {
			id      int
			at      string
			marked  int
			outputs string
		}{{1, tsAt(1), 1, ""}, {2, tsAt(2), 1, ""}, {3, tsAt(3), 0, `{"state":"running"}`}, {4, tsAt(4), 1, ""}} {
			if _, err := tx.Exec(`INSERT INTO run (id, kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result,
				max_budget_usd, budget_bucket, cost_usd, observation_unchanged, output)
				VALUES (?, 'contract', 1, 1, 's', 1, 'h', ?, ?, ?, 'succeeded', 1000000, 'impl', 0, ?, ?)`, q.id, q.at, q.at, q.at, q.marked, q.outputs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// assertLegacyGroup は seedLegacyBundleRuns の束が、件数 3・最初 R-1・最後 R-4 で読めることを確かめる。
func assertLegacyGroup(t *testing.T, s *Store) {
	t.Helper()
	d, err := s.GetChallenge(context.Background(), "C-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ObservationGroups) != 1 {
		t.Fatalf("groups = %+v, want 1", d.ObservationGroups)
	}
	g := d.ObservationGroups[0]
	if g.Count != 3 || g.FirstRunID != "R-1" || g.LastRunID != "R-4" || !g.FirstAt.Equal(mustTS(t, tsAt(1))) || !g.LastAt.Equal(mustTS(t, tsAt(4))) {
		t.Errorf("group = %+v, want count 3 R-1…R-4 %s〜%s", g, tsAt(1), tsAt(4))
	}
	if len(d.Runs) != 1 || d.Runs[0].ID != "R-3" {
		t.Errorf("runs = %+v, want only R-3 (the change)", d.Runs)
	}
}

func runColumnsExcept(t *testing.T, db *store.DB) []string {
	t.Helper()
	var cols []string
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name FROM pragma_table_info('run') ORDER BY cid`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return err
			}
			cols = append(cols, c)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return cols
}

func dumpRunRows(t *testing.T, db *store.DB, cols []string) string {
	t.Helper()
	var b strings.Builder
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		q := "SELECT " + strings.Join(cols, ", ") + " FROM run ORDER BY id"
		rows, err := tx.Query(q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return err
			}
			parts := make([]string, len(vals))
			for i, v := range vals {
				if v == nil {
					parts[i] = "NULL"
				} else {
					parts[i] = fmt.Sprint(v)
				}
			}
			b.WriteString(strings.Join(parts, "|") + "\n")
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// 列を足す前の版の書き出し（直前の 78 と、いま取り込める最も古い 65）を取り込める。無い列は件数 1・NULL で補い、
// 取り込んだ後の束の件数と時刻が元と一致する（AC-c0ea4990）。
func TestObservationBundle_LegacyExportsStillImport(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []int{65, observationBundleSchemaVersion - 1} {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			ws := t.TempDir()
			coretest.CreateStoreAtSchema(t, ws, v)
			db, err := store.OpenExisting(storeDBPath(ws), ms[:v])
			if err != nil {
				t.Fatal(err)
			}
			seedLegacyBundleRuns(t, db)
			data := mustExport(t, &Store{db: db, workspace: ws})
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("observation_count")) {
				t.Fatalf("the version %d export already has observation_count", v)
			}
			dst, _ := newWorkspaceStore(t)
			if got, err := dst.Import(ctx, data); err != nil || got != v {
				t.Fatalf("import: version %d, err %v", got, err)
			}
			assertLegacyGroup(t, dst)
			if got := dumpRunRows(t, dst.db, []string{"observation_count", "observation_last_run_id", "observation_last_started_at"}); got != strings.Repeat("1|NULL|NULL\n", 4) {
				t.Errorf("filled columns = %q, want four rows of 1|NULL|NULL", got)
			}
		})
	}
}

// 束の行を持つストアの書き出しは、取り込んだ後の書き出しとバイト単位で一致し、件数と最後の確認の時刻が元と一致する（AC-710f3445）。
func TestObservationBundle_ExportRoundTripIsByteIdentical(t *testing.T) {
	ctx := context.Background()
	src, _ := newWorkspaceStore(t)
	cid := mustCreateChallengeInternalID(t, src, "roundtrip")
	if err := src.db.Write(ctx, func(tx *sql.Tx) error {
		for _, r := range []bundleRun{
			{id: 1, startedAt: tsAt(0), marked: true, count: 300, lastRunID: 900, lastStarted: tsAt(55)},
			{id: 2, startedAt: tsAt(56), marked: false},
			{id: 3, startedAt: tsAt(57), marked: true},
		} {
			if err := insertBundleRun(tx, cid, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	data := mustExport(t, src)
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatal(err)
	}
	if again := mustExport(t, dst); !bytes.Equal(data, again) {
		t.Errorf("export after import differs from the original export")
	}
	d, err := dst.GetChallenge(ctx, formatChallengeID(cid))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ObservationGroups) != 1 || d.ObservationGroups[0].Count != 301 || !d.ObservationGroups[0].LastAt.Equal(mustTS(t, tsAt(57))) {
		t.Errorf("groups = %+v, want count 301 (300 + 1) ending at %s", d.ObservationGroups, tsAt(57))
	}
	rows, err := dst.ListRuns(ctx, RunListOptions{ChallengeID: bundlePtr(formatChallengeID(cid)), ObservationGroup: &RunObservationRange{FirstRunID: "R-1", LastRunID: "R-3"}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("bundle rows = %v, err %v, want 2", rows, err)
	}
	for _, r := range rows {
		if r.ID == "R-3" {
			continue
		}
		if r.ObservationCount != 300 || !r.ObservationLastStartedAt.Equal(mustTS(t, tsAt(55))) || r.ObservationLastRunID != "R-900" {
			t.Errorf("R-1 = count %d last %s %v, want 300 / R-900 / %s", r.ObservationCount, r.ObservationLastRunID, r.ObservationLastStartedAt, tsAt(55))
		}
	}
}

func bundlePtr[T any](v T) *T { return &v }

// 費用の出所だけが違う束の行 2 つは表示の束 1 つになり、件数は足される。委譲ごとの表示の束は、最後の確認の始まりが新しい順に並ぶ
// （最初の確認が古い束でも、確認が続いていれば上に出る）（AC-4f552c5a・AC-6dac3e0a）。
func TestObservationBundle_ShowGroupsPerDelegationAreOrderedByLastObservation(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	startRun := f.count(t, `SELECT start_run_id FROM contract_run`)
	cr1 := f.count(t, `SELECT id FROM contract_run`)
	cr2 := f.insertRow(t, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd,
		started_at, observed_at, ended_at, task_id) SELECT challenge_id, connector_id, 'ext-2', start_run_id, 'succeeded', summary, 0, max_budget_usd, started_at, observed_at, observed_at, task_id
		FROM contract_run WHERE id = ?`, cr1)
	at := func(minute int) time.Time { return time.Date(2026, 12, 1, 0, minute, 0, 0, time.UTC) }
	bundle := func(cr int64, startMin, count, lastMin int, source string) int64 {
		id := f.cloneContractRun(t, startRun, cr, true, at(startMin))
		if _, err := f.exec(`UPDATE run SET observation_count = ?, observation_last_run_id = ?, observation_last_started_at = ?, cost_source = ? WHERE id = ?`,
			count, id+1000, formatTimestamp(at(lastMin)), source, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a1 := bundle(cr1, 0, 100, 50, "reported")  // 委譲 1: 最初の確認は最も古いが、最後の確認は 50 分
	a2 := bundle(cr1, 51, 20, 60, "estimated") // 費用の出所だけが違う束の行
	b1 := bundle(cr2, 10, 5, 40, "reported")   // 委譲 2: 最初の確認は後だが、最後の確認は 40 分
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ObservationGroups) != 2 {
		t.Fatalf("groups = %+v, want 2 (one per delegation)", d.ObservationGroups)
	}
	g0, g1 := d.ObservationGroups[0], d.ObservationGroups[1]
	if g0.Count != 120 || g0.FirstRunID != formatRunID(a1) || g0.LastRunID != formatRunID(a2) || !g0.FirstAt.Equal(at(0)) || !g0.LastAt.Equal(at(60)) {
		t.Errorf("first group = %+v, want count 120 %s…%s %v〜%v", g0, formatRunID(a1), formatRunID(a2), at(0), at(60))
	}
	if g1.Count != 5 || g1.FirstRunID != formatRunID(b1) || !g1.LastAt.Equal(at(40)) {
		t.Errorf("second group = %+v, want count 5 %s ending %v", g1, formatRunID(b1), at(40))
	}
}

// 学びの判断点の入力で、まとめた行の件数は、束の行の件数を足して数える（束の行 1 つが 300 件を表すとき、その 1 行だけでも 300 件）。
func TestObservationBundle_J6InputCountsBundleRowCounts(t *testing.T) {
	t.Parallel()
	zero := int64(0)
	row := func(id string, count int64) runRow {
		return runRow{ID: id, Kind: runKindContract, Result: runResultSucceeded, CostUSD: &zero, ObservationUnchanged: true, ObservationCount: count}
	}
	runs := func(rs ...runRow) string {
		sections := prepareJ6(&j6Context{Challenge: Challenge{ID: "C-1"}, Runs: rs}, "")
		for _, s := range sections {
			if s.Label == "実行の一覧と委譲の報告" {
				return s.Content
			}
		}
		t.Fatal("no run section")
		return ""
	}
	if got := runs(row("R-1", 300)); !strings.Contains(got, "件数: 300 /") {
		t.Errorf("one bundle row of 300 = %q, want 件数: 300", got)
	}
	if got := runs(row("R-1", 300), row("R-9", 1), row("R-10", 2)); !strings.Contains(got, "件数: 303 /") || !strings.Contains(got, "ID の範囲: R-1〜R-10") {
		t.Errorf("three bundle rows = %q, want 件数: 303 and R-1〜R-10", got)
	}
}
