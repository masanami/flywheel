package core

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// このファイルは docs/features/before-start-evaluation.md の「2. 変更の記録」を、実ストアで確かめる。
// 試験の名前の AC-xxxx は仕様の受入基準の識別子。

// hashingInvoker は判断の呼び出しの実行者の偽で、指示のハッシュを返す口（JudgmentInstructionHasher）を持つ。
type hashingInvoker struct {
	*capturingInvoker
	mu  sync.Mutex
	sha string
	err error
}

func newHashingInvoker(t *testing.T, sha string) *hashingInvoker {
	t.Helper()
	return &hashingInvoker{capturingInvoker: newCapturingInvoker(j2OutputFor(false, nil)), sha: sha}
}

func (h *hashingInvoker) JudgmentInstructionSHA256(JudgmentPoint) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sha, h.err
}

func (h *hashingInvoker) set(sha string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sha, h.err = sha, err
}

const (
	hashA = "a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0"
	hashB = "b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1"
)

// changeLines は変更の一覧を「対象/種類/パス」の文字列の並びにする。
func changeLines(t *testing.T, s *Store) []string {
	t.Helper()
	cs, err := s.ListInstructionChanges(context.Background())
	if err != nil {
		t.Fatalf("ListInstructionChanges: %v", err)
	}
	out := []string{}
	for _, c := range cs {
		p := ""
		if c.Path != nil {
			p = *c.Path
		}
		out = append(out, string(c.Target)+"/"+string(c.Kind)+"/"+p)
	}
	return out
}

func requireChanges(t *testing.T, s *Store, want ...string) {
	t.Helper()
	got := changeLines(t, s)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("changes = %v, want %v", got, want)
	}
}

func recordRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM instruction_record`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// planOnce は新しい分類済みの課題を 1 件作り、その課題の計画を作る判断点を 1 回呼ぶ。
func planOnce(t *testing.T, f *j2Fixture, inv JudgmentInvoker) {
	t.Helper()
	ch := f.newClassified(t, "plan", "P2")
	res, err := f.run(t, inv, &ch.ID)
	if err != nil {
		t.Fatalf("PlanAutoJ2: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("the judgment did not run: %+v", res)
	}
}

func writePosition(t *testing.T, s *Store, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.Workspace(), rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC-a0891417・AC-f90ea4e4・AC-c5df511d: 計画の AI。同じ中身では増えず、変えると 1 件、元に戻すともう 1 件。最初の記録は並ばない。
// flywheel の分も担当範囲の文書も、同じ呼び出しで確かめる。
func TestInstructionRecord_PlannerChangesAreCountedPerKind(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	inv := newHashingInvoker(t, hashA)

	planOnce(t, f, inv)
	requireChanges(t, f.s) // 最初の記録（flywheel の分と担当範囲の文書）は並ばない
	if n := recordRows(t, f.s); n != 2 {
		t.Fatalf("rows after the first call = %d, want 2", n)
	}
	planOnce(t, f, inv)
	requireChanges(t, f.s)
	if n := recordRows(t, f.s); n != 2 {
		t.Fatalf("rows after an unchanged call = %d, want 2", n)
	}

	writePosition(t, f.s, "position.md", "別の担当範囲")
	planOnce(t, f, inv)
	requireChanges(t, f.s, "planner/user_document/position.md")

	writePosition(t, f.s, "position.md", "UNIQUE-POSITION-MARKER 担当範囲") // 元に戻す
	planOnce(t, f, inv)
	requireChanges(t, f.s, "planner/user_document/position.md", "planner/user_document/position.md")

	inv.set(hashB, nil)
	planOnce(t, f, inv)
	requireChanges(t, f.s, "planner/user_document/position.md", "planner/user_document/position.md", "planner/flywheel_update/")

	inv.set(hashA, nil) // flywheel の指示を元に戻す
	planOnce(t, f, inv)
	if got := changeLines(t, f.s); len(got) != 4 || got[3] != "planner/flywheel_update/" {
		t.Fatalf("changes after reverting the instruction = %v", got)
	}
}

// AC-f90ea4e4: 中身が同じでパスだけが違うときは足さない。
func TestInstructionRecord_PlannerPathOnlyChangeAddsNothing(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	inv := newHashingInvoker(t, hashA)
	planOnce(t, f, inv)
	writePosition(t, f.s, "other.md", "UNIQUE-POSITION-MARKER 担当範囲")
	f.agent.PositionFile = "other.md"
	planOnce(t, f, inv)
	requireChanges(t, f.s)
	if n := recordRows(t, f.s); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
}

// 計画の判断点は、渡したものと同じバイト列からハッシュを取る（呼ばれた入力の区画と同じ中身）。
func TestInstructionRecord_PlannerHashesTheBytesItPassedOn(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	inv := newHashingInvoker(t, hashA)
	planOnce(t, f, inv)
	sec, ok := sectionByLabel(inv.sections(), "ポジション定義")
	if !ok {
		t.Fatal("no position section")
	}
	want := contentSHA256([]byte(sec.Content))
	var got string
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT content_sha256 FROM instruction_record WHERE target = 'planner' AND kind = 'user_document'`).Scan(&got)
	}); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("recorded hash = %s, want the hash of the passed section %s", got, want)
	}
}

// AC-56363db3: 指示のハッシュを取れない・記録に失敗しても、判断点は呼ばれ、課題は記録できたときと同じに進む。
func TestInstructionRecord_PlannerFailuresDoNotStopThePlan(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(t *testing.T, f *j2Fixture, inv *hashingInvoker){
		"hash error":       func(_ *testing.T, _ *j2Fixture, inv *hashingInvoker) { inv.set("", errors.New("boom")) },
		"malformed hash":   func(_ *testing.T, _ *j2Fixture, inv *hashingInvoker) { inv.set("xyz", nil) },
		"position outside": func(_ *testing.T, f *j2Fixture, _ *hashingInvoker) { f.agent.PositionFile = outsidePosition(f) },
		"store failure": func(t *testing.T, f *j2Fixture, _ *hashingInvoker) {
			if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`DROP TABLE instruction_record`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			inv := newHashingInvoker(t, hashA)
			if name == "position outside" {
				// ワークスペースの外の担当範囲の文書でも、読めるので計画は進む（記録だけが失敗する）。
				if err := os.WriteFile(filepath.Join(f.s.Workspace(), outsidePosition(f)), []byte("outside"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			mutate(t, f, inv)
			planOnce(t, f, inv)
			if name != "store failure" {
				// 失敗した種類だけが足されず、残りは記録される。
				if name == "position outside" {
					if n := recordRows(t, f.s); n != 1 {
						t.Fatalf("rows = %d, want only the flywheel row", n)
					}
				} else if n := recordRows(t, f.s); n != 1 {
					t.Fatalf("rows = %d, want only the position row", n)
				}
			}
		})
	}
}

// outsidePosition はワークスペースの外を指す、相対の position_file（読む側は workspace に結んで読む）。
func outsidePosition(f *j2Fixture) string {
	return "../" + filepath.Base(f.s.Workspace()) + "-outside.md"
}

// 担当範囲の文書が読めないときは、いまと同じく計画の AI を呼ぶ前に設定の誤りで止まり、何も記録しない。
func TestInstructionRecord_UnreadablePositionStopsBeforeTheJudgmentAndRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.PositionFile = "missing.md"
	inv := newHashingInvoker(t, hashA)
	ch := f.newClassified(t, "plan", "P2")
	_, err := f.run(t, inv, &ch.ID)
	if !errors.Is(err, ErrConfigInvalid) {
		t.Fatalf("err = %v, want ErrConfigInvalid", err)
	}
	if n := recordRows(t, f.s); n != 0 {
		t.Fatalf("rows = %d, want 0", n)
	}
}

// 起動しない結果で終わる経路（周の予算の不足）では記録しない。
func TestInstructionRecord_NothingIsRecordedWhenTheJudgmentIsNotStarted(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	inv := newHashingInvoker(t, hashA)
	ch := f.newClassified(t, "plan", "P2")
	// 周の上限を使い切っている周で呼ぶ。
	res, err := f.s.PlanAutoJ2(context.Background(), f.input(inv, f.beginCycle(t, 0.0001), &ch.ID))
	if err == nil && len(res.Items) != 0 {
		t.Fatalf("the judgment ran: %+v", res)
	}
	if n := recordRows(t, f.s); n != 0 {
		t.Fatalf("rows = %d, want 0 when the judgment was not started", n)
	}
}

func writeInstructionDoc(t *testing.T, s *Store, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.Workspace(), name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC-620305e7・AC-ea4a0453・AC-c5df511d: 対話の AI。flywheel の分と、実行エンジンが読む指示の文書。文書を作る・消すと 1 件。
func TestInstructionRecord_ChatChangesAreCounted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	rec := func(engine, sha string) {
		t.Helper()
		if err := s.RecordChatInstructions(ctx, engine, sha); err != nil {
			t.Fatalf("RecordChatInstructions: %v", err)
		}
	}

	rec("claude", hashA) // 文書が無い状態の最初の記録
	requireChanges(t, s)
	rec("claude", hashA)
	requireChanges(t, s)

	writeInstructionDoc(t, s, "CLAUDE.md", "one") // 作る
	rec("claude", hashA)
	requireChanges(t, s, "chat/user_document/CLAUDE.md")
	rec("claude", hashA)
	writeInstructionDoc(t, s, "CLAUDE.md", "two") // 変える
	rec("claude", hashA)
	writeInstructionDoc(t, s, "CLAUDE.md", "one") // 戻す
	rec("claude", hashA)
	if got := changeLines(t, s); len(got) != 3 {
		t.Fatalf("changes = %v, want 3", got)
	}
	if err := os.Remove(filepath.Join(s.Workspace(), "CLAUDE.md")); err != nil { // 消す
		t.Fatal(err)
	}
	rec("claude", hashA)
	if got := changeLines(t, s); len(got) != 4 {
		t.Fatalf("changes after removing the document = %v, want 4", got)
	}

	rec("claude", hashB) // flywheel の分
	got := changeLines(t, s)
	if len(got) != 5 || got[4] != "chat/flywheel_update/" {
		t.Fatalf("changes = %v, want the flywheel update last", got)
	}
}

// 対話の AI を切り替えて読む文書が変わり、中身も違えば 1 件。中身が同じなら、文書の名前だけが違っても数えない。
func TestInstructionRecord_ChatEngineSwitchCountsOnlyWhenTheContentDiffers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	writeInstructionDoc(t, s, "CLAUDE.md", "same")
	writeInstructionDoc(t, s, "AGENTS.md", "same")
	for _, e := range []string{"claude", "codex"} {
		if err := s.RecordChatInstructions(ctx, e, hashA); err != nil {
			t.Fatal(err)
		}
	}
	requireChanges(t, s) // 中身が同じなら、名前が違っても数えない

	writeInstructionDoc(t, s, "AGENTS.md", "different")
	if err := s.RecordChatInstructions(ctx, "codex", hashA); err != nil {
		t.Fatal(err)
	}
	requireChanges(t, s, "chat/user_document/AGENTS.md")
	// 空の実行エンジンの名前は Claude Code と同じ（invoker は "codex" のときだけ Codex を起動する）。
	if ChatUserDocumentName("") != "CLAUDE.md" || ChatUserDocumentName("claude") != "CLAUDE.md" || ChatUserDocumentName("codex") != "AGENTS.md" {
		t.Fatal("unexpected user document names")
	}
}

// AC-08030378: 文書が読めない（ディレクトリになっている）ときは「無い」と混ぜず、何も足さずに誤りを返す。flywheel の分は記録する。
func TestInstructionRecord_UnreadableUserDocumentIsAFailureNotAbsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	writeInstructionDoc(t, s, "CLAUDE.md", "one")
	if err := s.RecordChatInstructions(ctx, "claude", hashA); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Workspace(), "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.Workspace(), "CLAUDE.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := recordRows(t, s)
	err := s.RecordChatInstructions(ctx, "claude", hashB)
	if err == nil {
		t.Fatal("want an error for an unreadable document")
	}
	if strings.Contains(err.Error(), s.Workspace()) {
		t.Fatalf("the error contains the absolute path: %v", err)
	}
	if n := recordRows(t, s); n != before+1 { // flywheel の分だけが足される
		t.Fatalf("rows = %d, want %d", n, before+1)
	}
	requireChanges(t, s, "chat/flywheel_update/")
}

// 同時に呼ばれても、同じ中身の記録を重ねない（比べるのと足すのが 1 つの書き込み）。
func TestInstructionRecord_ConcurrentCallsDoNotDuplicate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	writeInstructionDoc(t, s, "CLAUDE.md", "one")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.RecordChatInstructions(ctx, "claude", hashA)
		}()
	}
	wg.Wait()
	if n := recordRows(t, s); n != 2 {
		t.Fatalf("rows = %d, want 2 (one per kind)", n)
	}
}

// 相対のパスで表せない文書（ワークスペースの外）は記録の失敗にし、絶対のパスを残さない。
func TestInstructionRecord_PathOutsideTheWorkspaceIsAFailure(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	for _, p := range []string{"../x.md", filepath.Join(filepath.Dir(s.Workspace()), "x.md"), "", "."} {
		if err := s.recordUserDocument(context.Background(), InstructionTargetPlanner, p, &[]byte{'x'}); err == nil {
			t.Errorf("path %q: want an error", p)
		}
	}
	if n := recordRows(t, s); n != 0 {
		t.Fatalf("rows = %d, want 0", n)
	}
	// ワークスペースの中を絶対のパスで指しても、相対のパスで残る。
	abs := filepath.Join(s.Workspace(), "positions", "harness.md")
	if err := s.recordUserDocument(context.Background(), InstructionTargetPlanner, abs, &[]byte{'x'}); err != nil {
		t.Fatal(err)
	}
	var path string
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT path FROM instruction_record`).Scan(&path)
	}); err != nil {
		t.Fatal(err)
	}
	if path != "positions/harness.md" {
		t.Fatalf("path = %q", path)
	}
}

// AC-c7724e49・AC-145c95f8: 目印の文を入れた 2 つの文書を記録させ、目印を変えてもう一度記録させる。変更の記録の行と、ストアの書き出しの全文に、
// 前と後の目印も、2 つの文書の絶対のパスも無い。変更の記録は書き出しと読み込みで元に戻る。
func TestInstructionRecord_ExportHasNeitherMarkersNorAbsolutePaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newJ2Fixture(t)
	inv := newHashingInvoker(t, hashA)
	const markerBefore, markerAfter = "SECRET-MARKER-BEFORE-7f3a", "SECRET-MARKER-AFTER-91cd"
	writePosition(t, f.s, "position.md", markerBefore)
	writeInstructionDoc(t, f.s, "CLAUDE.md", markerBefore)
	record := func() {
		planOnce(t, f, inv)
		if err := f.s.RecordChatInstructions(ctx, "claude", hashA); err != nil {
			t.Fatal(err)
		}
	}
	record()
	writePosition(t, f.s, "position.md", markerAfter)
	writeInstructionDoc(t, f.s, "CLAUDE.md", markerAfter)
	record()
	requireChanges(t, f.s, "planner/user_document/position.md", "chat/user_document/CLAUDE.md")

	data := mustExport(t, f.s)
	for _, forbidden := range []string{markerBefore, markerAfter, f.s.Workspace(), filepath.Join(f.s.Workspace(), "position.md"), filepath.Join(f.s.Workspace(), "CLAUDE.md")} {
		if bytes.Contains(data, []byte(forbidden)) {
			t.Errorf("the export contains %q", forbidden)
		}
	}
	var rows []string
	if err := f.s.db.Read(ctx, func(tx *sql.Tx) error {
		rs, err := tx.Query(`SELECT target || '|' || kind || '|' || COALESCE(path, '') || '|' || COALESCE(content_sha256, '') || '|' || recorded_at FROM instruction_record ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rs.Close() }()
		for rs.Next() {
			var r string
			if err := rs.Scan(&r); err != nil {
				return err
			}
			rows = append(rows, r)
		}
		return rs.Err()
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if strings.Contains(r, "MARKER") || strings.Contains(r, f.s.Workspace()) {
			t.Errorf("row %q has a marker or an absolute path", r)
		}
	}
	if len(rows) != 6 { // 計画の flywheel 1・担当範囲の文書 2・対話の flywheel 1・指示の文書 2
		t.Fatalf("rows = %d, want 6", len(rows))
	}

	// 読み込むと元と同じ並びに戻る。
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got, want := changeLines(t, dst), changeLines(t, f.s); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("changes after import = %v, want %v", got, want)
	}
	if again := mustExport(t, dst); !bytes.Equal(again, data) {
		t.Error("export of the imported store differs from the imported file")
	}
}

// 記録の時刻は、ストアの時計の時刻（使い始めた時刻）。変更の一覧の並びは時刻の古い順。
func TestInstructionRecord_ChangesAreOrderedByTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	rec := func(sha string) {
		if err := s.RecordChatInstructions(ctx, "claude", sha); err != nil {
			t.Fatal(err)
		}
	}
	rec(hashA)
	clock = clock.Add(24 * time.Hour)
	rec(hashB)
	clock = clock.Add(24 * time.Hour)
	writeInstructionDoc(t, s, "CLAUDE.md", "x")
	rec(hashB)
	cs, err := s.ListInstructionChanges(ctx)
	if err != nil || len(cs) != 2 {
		t.Fatalf("changes = %+v, err = %v", cs, err)
	}
	if cs[0].Kind != InstructionKindFlywheelUpdate || cs[1].Kind != InstructionKindUserDocument || cs[0].At >= cs[1].At {
		t.Fatalf("changes = %+v", cs)
	}
}

// --- 仕様の下書きのやり方（下書きづくりの実行の記録から求める） ---

type specRunSeed struct {
	flow, source, sha, content string
	at                         string
}

// seedSpecRuns は下書きづくり（contract_run の kind = 'spec'）の実行の行を、実際に記録する経路（writeContractFlowAndSteps）で足す。
func seedSpecRuns(t *testing.T, runs []specRunSeed) *Store {
	t.Helper()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i, r := range runs {
		err := f.s.db.Write(ctx, func(tx *sql.Tx) error {
			res, err := tx.Exec(`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at, kind, ended_at)
				SELECT challenge_id, connector_id, 'spec-' || ?, start_run_id, 'succeeded', 's', 0, max_budget_usd, ?, ?, 'spec', ? FROM contract_run WHERE kind = 'task' LIMIT 1`,
				i, r.at, r.at, r.at)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			st := &ContractStatus{}
			if r.flow != "" {
				fl := r.flow
				st.Flow = &fl
			}
			if r.source != "" {
				st.Definition = &ContractDefinition{Source: r.source, SHA256: r.sha, ContentSHA256: r.content}
			}
			return writeContractFlowAndSteps(ctx, tx, id, st)
		})
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	return f.s
}

// AC-21495d2e: 全部の中身のハッシュが違う組・YAML だけのハッシュが違う組・片方にしか無い組・フローの名前や出どころが変わった組。
func TestInstructionRecord_SpecDraftChangesComeFromTheRunRecords(t *testing.T) {
	t.Parallel()
	h := func(c string) string { return strings.Repeat(c, 64) }
	const flow = "spec-draft"
	for _, tc := range []struct {
		name string
		runs []specRunSeed
		want []string
	}{
		{"same hashes", []specRunSeed{{flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("1"), h("a"), "2026-12-02T00:00:00.000Z"}}, nil},
		{"content hash differs (flywheel update)", []specRunSeed{{flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("1"), h("b"), "2026-12-02T00:00:00.000Z"}}, []string{"spec_draft/flywheel_update/"}},
		{"only the yaml hash is on both", []specRunSeed{{flow, "builtin", h("1"), "", "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("2"), h("b"), "2026-12-02T00:00:00.000Z"}}, []string{"spec_draft/flywheel_update/"}},
		{"only the yaml hash is on both and equal", []specRunSeed{{flow, "builtin", h("1"), "", "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("1"), h("b"), "2026-12-02T00:00:00.000Z"}}, nil},
		{"the content hash is on one side only and the yaml hash is equal", []specRunSeed{{flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("1"), "", "2026-12-02T00:00:00.000Z"}}, nil},
		{"no definition on one side is not comparable", []specRunSeed{{flow, "", "", "", "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("2"), h("b"), "2026-12-02T00:00:00.000Z"}}, nil},
		{"the flow name changed", []specRunSeed{{flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {"my-draft", "builtin", h("2"), h("b"), "2026-12-02T00:00:00.000Z"}}, []string{"spec_draft/agent_customized/"}},
		{"the source changed", []specRunSeed{{flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {flow, "workspace", h("2"), h("b"), "2026-12-02T00:00:00.000Z"}}, []string{"spec_draft/agent_customized/"}},
		{"both from the workspace", []specRunSeed{{flow, "workspace", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {flow, "workspace", h("2"), h("b"), "2026-12-02T00:00:00.000Z"}}, []string{"spec_draft/agent_customized/"}},
		{"ordered by start time, not by row id", []specRunSeed{{flow, "builtin", h("2"), h("b"), "2026-12-05T00:00:00.000Z"}, {flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}}, []string{"spec_draft/flywheel_update/"}},
		{"three runs: a change and a revert", []specRunSeed{{flow, "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"}, {flow, "builtin", h("2"), h("b"), "2026-12-02T00:00:00.000Z"}, {flow, "builtin", h("1"), h("a"), "2026-12-03T00:00:00.000Z"}}, []string{"spec_draft/flywheel_update/", "spec_draft/flywheel_update/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := seedSpecRuns(t, tc.runs)
			requireChanges(t, s, tc.want...)
		})
	}
}

// 時刻の同じ変更は、対象の順（仕様の下書き・計画・対話）に並べる。3 つの対象の変更が 1 つの並びで返る。
func TestInstructionRecord_AllThreeTargetsComeInOneList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := func(c string) string { return strings.Repeat(c, 64) }
	s := seedSpecRuns(t, []specRunSeed{
		{"spec-draft", "builtin", h("1"), h("a"), "2026-12-01T00:00:00.000Z"},
		{"spec-draft", "builtin", h("1"), h("b"), "2026-12-03T00:00:00.000Z"},
	})
	clock := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	for _, sha := range []string{hashA, hashB} {
		if err := s.RecordChatInstructions(ctx, "claude", sha); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(48 * time.Hour)
	}
	requireChanges(t, s, "spec_draft/flywheel_update/", "chat/flywheel_update/")
	before := mustExport(t, s)
	_, _ = s.ListInstructionChanges(ctx)
	if !bytes.Equal(before, mustExport(t, s)) {
		t.Fatal("reading the changes wrote to the store")
	}
}

// ワークスペースの外を指すリンクと、名前付きパイプ（開くと待ち続ける）は、記録の失敗にして何も足さず、待たない。
func TestInstructionRecord_SymlinkOutsideAndFifoAreFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Workspace(), "CLAUDE.md")); err != nil {
		t.Skip("symlink is not available")
	}
	if err := s.RecordChatInstructions(ctx, "claude", ""); err == nil {
		t.Fatal("a link to outside the workspace must be a failure")
	}
	if n := recordRows(t, s); n != 0 {
		t.Fatalf("rows = %d, want 0", n)
	}
	if err := os.Remove(filepath.Join(s.Workspace(), "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(s.Workspace(), "CLAUDE.md"), 0o644); err != nil {
		t.Skip("mkfifo is not available")
	}
	if err := s.RecordChatInstructions(ctx, "claude", ""); err == nil {
		t.Fatal("a fifo must be a failure")
	}
	if n := recordRows(t, s); n != 0 {
		t.Fatalf("rows = %d, want 0", n)
	}
}
