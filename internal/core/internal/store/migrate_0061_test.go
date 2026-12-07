package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// スキーマ版 60 のストアを開くと 0061 が当たり、開いているフォローアップが、元の課題ごとの「<元の課題>のフォローアップ」の課題
// （P4・未分類・元の課題を前提）の本文へ箇条書きで移り、表 followup が消える（flywheel#1669）。
// 移す前の open の項目は、すべて新しい課題の本文に入る（数も合う）。済み・捨てたものは入らない。
func TestMigrations_0061_MovesOpenFollowupsIntoFollowupChallenges(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 60))
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000Z"
	type fu struct {
		challenge any
		title     string
		detail    any
		status    string
		promoted  any // promoted_challenge_id
	}
	followups := []fu{
		{1, "A の一つ目", "説明の 1 行目\r\n説明の 2 行目\r\n", "open", nil},
		{1, "A の済み", nil, "done", nil},
		{1, "A の二つ目", nil, "open", nil},
		{1, "A の捨てた", "x", "dropped", nil},
		{2, "B の一つ目", "B の説明", "open", nil},
		{nil, "課題に属さない", nil, "open", nil},
		{3, "C の済み", nil, "done", nil},
		{1, "A の上げて進めている", nil, "open", 5},  // 上げた先（C-5）が進行中なので移さない
		{1, "A の上げた先が取り下げ", nil, "open", 6}, // 上げた先（C-6）が取り下げなので移す
	}
	err = old.Write(ctx, func(tx *sql.Tx) error {
		for _, title := range []string{"課題 A", "課題 B", "課題 C"} {
			if _, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES (?, 'done', 'alice', ?, ?)`, title, at, at); err != nil {
				return err
			}
		}
		// B には、計画の前の「課題 Bのフォローアップ」の課題が既にある（C-4。そこへ足す）。
		if _, err := tx.Exec(`INSERT INTO challenge (title, description, status, reporter, created_at, updated_at, origin, followup_of) VALUES ('課題 Bのフォローアップ', '既存の本文', 'unclassified', 'alice', ?, ?, 'followup', 'C-2')`, at, at); err != nil {
			return err
		}
		// A には、旧 followup promote が上げた課題が 2 つある（C-5 は進行中・C-6 は取り下げ。題名はフォローアップの題名）。どちらにも足さない。
		for _, st := range []string{"in_progress", "withdrawn"} {
			if _, err := tx.Exec(`INSERT INTO challenge (title, description, status, reporter, created_at, updated_at, origin, followup_of) VALUES ('上げた課題', '', ?, 'alice', ?, ?, 'followup', 'C-1')`, st, at, at); err != nil {
				return err
			}
		}
		for _, f := range followups {
			if _, err := tx.Exec(`INSERT INTO followup (challenge_id, title, detail, source, status, created_at, updated_at, promoted_challenge_id) VALUES (?, ?, ?, 'learn', ?, ?, ?, ?)`,
				f.challenge, f.title, f.detail, f.status, at, at, f.promoted); err != nil {
				return err
			}
		}
		// 出どころ followup の閉じていない足す依頼（見送りで閉じる）と、閉じた足す依頼（そのまま残る）。
		if _, err := tx.Exec(`INSERT INTO task_addition (challenge_id, origin, state, created_at, followup_id, budget_impl_micros) VALUES (1, 'followup', 'pending', ?, 1, 1000000)`, at); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO task_addition (challenge_id, origin, state, created_at, decided_at) VALUES (1, 'followup', 'applied', ?, ?)`, at, at)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var openBefore []string
	if err := old.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT title FROM followup WHERE status = 'open' AND title <> 'A の上げて進めている' ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return err
			}
			openBefore = append(openBefore, s)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, 61))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	if len(tableColumnInfo(t, db, "followup")) != 0 {
		t.Error("followup still exists")
	}
	cols := tableColumnInfo(t, db, "task_addition")
	for _, c := range []string{"followup_id", "budget_impl_micros", "budget_review_micros"} {
		if _, ok := cols[c]; ok {
			t.Errorf("task_addition.%s still exists", c)
		}
	}

	type row struct {
		id                                            int64
		title, desc, priority, status, origin, ofOrig string
		version                                       int
	}
	var moved []row
	var allDesc strings.Builder
	var deps [][2]int64
	var states []string
	var fkProblems int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, title, description, COALESCE(priority, ''), status, origin, COALESCE(followup_of, ''), version FROM challenge WHERE id > 3 ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.title, &r.desc, &r.priority, &r.status, &r.origin, &r.ofOrig, &r.version); err != nil {
				return err
			}
			moved = append(moved, r)
			allDesc.WriteString(r.desc + "\n")
		}
		if err := rows.Close(); err != nil {
			return err
		}
		rows, err = tx.Query(`SELECT challenge_id, depends_on_id FROM challenge_dependency ORDER BY challenge_id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d [2]int64
			if err := rows.Scan(&d[0], &d[1]); err != nil {
				return err
			}
			deps = append(deps, d)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		rows, err = tx.Query(`SELECT state FROM task_addition ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return err
			}
			states = append(states, s)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		rows, err = tx.Query(`PRAGMA foreign_key_check`)
		if err != nil {
			return err
		}
		for rows.Next() {
			fkProblems++
		}
		return rows.Close()
	}); err != nil {
		t.Fatal(err)
	}

	// 移す前の open の項目は、すべて本文に 1 回ずつ入る（項目の数も合う）。済み・捨てたものは入らない。
	bullets := 0
	for _, line := range strings.Split(allDesc.String(), "\n") {
		if strings.HasPrefix(line, "- ") {
			bullets++
		}
	}
	if bullets != len(openBefore) {
		t.Errorf("bullets = %d, want %d (open followups before the migration)", bullets, len(openBefore))
	}
	for _, title := range openBefore {
		if strings.Count(allDesc.String(), "- "+title+"\n") != 1 {
			t.Errorf("open followup %q is not in exactly one body:\n%s", title, allDesc.String())
		}
	}
	for _, title := range []string{"A の済み", "A の捨てた", "C の済み", "A の上げて進めている"} {
		if strings.Contains(allDesc.String(), title) {
			t.Errorf("closed followup %q was moved", title)
		}
	}

	if len(moved) != 5 {
		t.Fatalf("challenges after the originals = %+v, want 5 (B's existing one, the 2 old promoted ones, A's new one, the one without an original)", moved)
	}
	for _, r := range moved {
		if r.title == "上げた課題" && (r.desc != "" || r.version != 1) {
			t.Errorf("an old promoted challenge was appended to: %+v", r)
		}
	}
	byTitle := map[string]row{}
	for _, r := range moved {
		byTitle[r.title] = r
	}
	a := byTitle["課題 Aのフォローアップ"]
	if a.priority != "P4" || a.status != "unclassified" || a.origin != "followup" || a.ofOrig != "C-1" || a.version != 1 {
		t.Errorf("A's follow-up challenge = %+v", a)
	}
	if want := "- A の一つ目\n  説明の 1 行目\n  説明の 2 行目\n- A の二つ目\n- A の上げた先が取り下げ"; a.desc != want {
		t.Errorf("A's body = %q, want %q", a.desc, want)
	}
	b := byTitle["課題 Bのフォローアップ"]
	if want := "既存の本文\n- B の一つ目\n  B の説明"; b.desc != want || b.version != 2 {
		t.Errorf("B's body = %q (version %d), want %q (version 2)", b.desc, b.version, want)
	}
	orphan := byTitle["元の課題の無いフォローアップ"]
	if orphan.desc != "- 課題に属さない" || orphan.priority != "P4" || orphan.origin != "manual" || orphan.ofOrig != "" {
		t.Errorf("the challenge without an original = %+v", orphan)
	}
	// 新しく作った A の課題だけに、元の課題への前提が付く（既にあった B の課題・元の課題の無い課題には付けない）。
	if len(deps) != 1 || deps[0] != [2]int64{a.id, 1} {
		t.Errorf("dependencies = %v, want [[%d 1]]", deps, a.id)
	}
	if len(states) != 2 || states[0] != "declined" || states[1] != "applied" {
		t.Errorf("task_addition states = %v, want [declined applied]", states)
	}
	if fkProblems != 0 {
		t.Errorf("foreign_key_check reported %d problems", fkProblems)
	}

	// 作業ログ: 作った課題 2 件の create・前提 1 件・既存の課題の本文の edit・足す依頼の state を残す。
	var creates, depAdds, edits, addStates int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT
			SUM(entity = 'challenge' AND action = 'create'), SUM(entity = 'challenge' AND action = 'dep_add'),
			SUM(entity = 'challenge' AND action = 'edit'), SUM(entity = 'task_addition' AND action = 'state')
			FROM activity`).Scan(&creates, &depAdds, &edits, &addStates)
	}); err != nil {
		t.Fatal(err)
	}
	if creates != 2 || depAdds != 1 || edits != 1 || addStates != 1 {
		t.Errorf("activities create=%d dep_add=%d edit=%d state=%d, want 2 1 1 1", creates, depAdds, edits, addStates)
	}

	// 新しく作った課題の ID の後ろから、ふつうに採番できる。
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('次', 'unclassified', 'alice', ?, ?)`, at, at)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err == nil && id != 9 {
			t.Errorf("next challenge id = %d, want 9", id)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// 開いているフォローアップが無いストアでは、課題も作業ログも採番の記録も増えない。
func TestMigrations_0061_NoOpenFollowupsAddsNothing(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 60))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 61))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var challenges, activities, seqs int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT (SELECT COUNT(*) FROM challenge), (SELECT COUNT(*) FROM activity),
			(SELECT COUNT(*) FROM sqlite_sequence WHERE name IN ('challenge', 'activity'))`).Scan(&challenges, &activities, &seqs)
	}); err != nil {
		t.Fatal(err)
	}
	if challenges != 0 || activities != 0 || seqs != 0 {
		t.Errorf("challenges=%d activities=%d sequences=%d, want 0 0 0", challenges, activities, seqs)
	}
}

// lastFollowupVersion は表 followup がある最後のスキーマの版。followup の表や列を確かめる過去の版の試験（0027・0035・0037）は、
// ここまでの移行で開く（0061 が表を消すため）。
const lastFollowupVersion = 60

// openUpTo は新しいストアを version までの移行で開く。
func openUpTo(t *testing.T, version int) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "flywheel.db"), migrationsUpTo(t, version))
	if err != nil {
		t.Fatalf("Open(fresh up to %d): %v", version, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
