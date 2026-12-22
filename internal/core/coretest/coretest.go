// Package coretest はテスト支援専用のヘルパーを持つ。internal/core 配下の
// パッケージ（Go の internal 規則で internal/core からしか import できない
// internal/core/internal/store を含む）だけが持つ知識に、internal/cli の
// テストからアクセスするために存在する。
//
// このパッケージは本番バイナリ（cmd/flywheel）からは import してはならない
// （internal/cli/depcheck_test.go が go list -deps で検査する）。*_test.go
// からだけ import すること。
package coretest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/internal/store"
	_ "modernc.org/sqlite" // HoldRawWriteLock がテスト専用の生の接続を開くために使う
)

func dbPathFor(workspace string) string {
	return filepath.Join(workspace, ".flywheel", "flywheel.db")
}

func openExisting(t *testing.T, workspace string) *store.DB {
	t.Helper()
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatalf("coretest: store.Migrations(): %v", err)
	}
	dbPath := dbPathFor(workspace)
	db, err := store.OpenExisting(dbPath, migrations)
	if err != nil {
		t.Fatalf("coretest: store.OpenExisting(%s): %v", dbPath, err)
	}
	return db
}

// SetStoreVersion は本番 API を経由せず、workspace 配下のストアへ直接
// PRAGMA user_version を書き込む。store_too_new のフィクスチャ（バイナリが
// 知らない将来の版）を作るためだけに使う。ワークスペースには既に
// core.Init 済みのストアがあること。
func SetStoreVersion(t *testing.T, workspace string, version int) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version))
		return err
	}); err != nil {
		t.Fatalf("coretest: SetStoreVersion(%d): %v", version, err)
	}
}

// InsertChallenge はテスト専用のフィクスチャとして課題を 1 件挿入する
// （internal/core の課題 CRUD の公開 API がまだ無い時点のテストが使う）。
func InsertChallenge(t *testing.T, workspace, title string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
			title, "unclassified", "tester", "2026-09-21T00:00:00.000Z", "2026-09-21T00:00:00.000Z",
		)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertChallenge(%q): %v", title, err)
	}
}

// InsertSourceBinding はテスト専用のフィクスチャとして source_binding を 1 件
// 挿入する（#56。internal/cli の show のテストが、まだ結線されていない
// `ingest` コマンド〔#59〕を経由せず、GitHub Issue から取り込まれた課題の形を
// 作るために使う）。challengeID は内部整数 ID（"C-1" なら 1）。
func InsertSourceBinding(t *testing.T, workspace string, challengeID int, sourceID, externalKey, url, fingerprint, upstreamState, policyState, at string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			challengeID, sourceID, externalKey, url, fingerprint, upstreamState, policyState, at, at,
		)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertSourceBinding(challenge_id=%d): %v", challengeID, err)
	}
}

// SetSourceBindingObservation はテスト専用のフィクスチャとして、challengeID の
// 対応（source_binding）の観測値・読んだ時点の値を直接書き換える（#72。
// InsertSourceBinding が既定値（コメント数 0・更新日時未設定）で作った対応に、
// 未読の更新がある状態を作るために使う）。upstreamUpdatedAt・
// readUpstreamUpdatedAt が空文字列なら NULL（未設定）にする。
func SetSourceBindingObservation(t *testing.T, workspace string, challengeID int, commentsCount int, upstreamUpdatedAt string, readCommentsCount int, readUpstreamUpdatedAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`UPDATE source_binding SET comments_count = ?, upstream_updated_at = ?, read_comments_count = ?, read_upstream_updated_at = ? WHERE challenge_id = ?`,
			commentsCount, nullable(upstreamUpdatedAt), readCommentsCount, nullable(readUpstreamUpdatedAt), challengeID,
		)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetSourceBindingObservation(challenge_id=%d): %v", challengeID, err)
	}
}

// SetSourceBindingContentFingerprint は課題（内部整数 ID）の対応の、題名＋本文のハッシュの観測値と
// 既読の時点の値を直接書く（題名・本文が変わった状態を作るために使う）。空文字列は NULL（未観測）にする。
func SetSourceBindingContentFingerprint(t *testing.T, workspace string, challengeID int, contentFingerprint, readContentFingerprint string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`UPDATE source_binding SET content_fingerprint = ?, read_content_fingerprint = ? WHERE challenge_id = ?`,
			nullable(contentFingerprint), nullable(readContentFingerprint), challengeID,
		)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetSourceBindingContentFingerprint(challenge_id=%d): %v", challengeID, err)
	}
}

// SetChallengeStatus は id（内部整数 ID。"C-1" なら 1）の課題の status を直接
// 書き換える。internal/cli のテストが、状態遷移コマンド（#10 で実装）を経由せず
// 完了（done）状態の課題を用意して edit の terminal_state を検証するために使う。
func SetChallengeStatus(t *testing.T, workspace string, id int, status string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE challenge SET status = ? WHERE id = ?", status, id)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetChallengeStatus(%d, %q): %v", id, status, err)
	}
}

// InsertDependency は challenge_dependency の行（from が to に依存する）を、循環の検査を通さず直接挿入する
// （ストアにある循環の表示を検証するため。from・to は内部整数 ID）。
func InsertDependency(t *testing.T, workspace string, from, to int) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO challenge_dependency (challenge_id, depends_on_id, created_at) VALUES (?, ?, '2026-10-24T00:00:00.000Z')`, from, to)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertDependency(%d, %d): %v", from, to, err)
	}
}

// InsertRunInput はテスト専用のフィクスチャとして run を1件挿入するための
// 値（#81。internal/cli の runs コマンドのテストが、まだ結線されていない
// 判断の呼び出し〈#84・#85〉を経由せず、run の一覧の表示を検証するために
// 使う）。EndedAt・Result・CostUSD・CostSource が空文字列/nilなら、その run は
// 終了していない（NULL）ものとして挿入する。金額はUSDの100万分の1を単位と
// する整数（docs/features/m3-invoker-delegation.md §クリティカル設計決定 1）。
type InsertRunInput struct {
	ChallengeID      int    // 内部整数ID（"C-1"なら1）
	CycleID          *int64 // #83。nilならNULL（周の外で記録されたrun）
	Kind             string
	Judgment         string // ""ならNULL（委譲。#81の時点では"judgment"のみ使う）
	ChallengeVersion int
	SessionID        string
	PID              int64
	Host             string
	HeartbeatAt      string
	StartedAt        string
	EndedAt          string
	Result           string
	RateLimited      bool
	MaxBudgetUSD     int64
	BudgetBucket     string
	CostUSD          *int64
	CostSource       string
	Error            string // ""ならNULL
}

// InsertRun は run を1件挿入し、割り当てられた内部整数IDを返す。
func InsertRun(t *testing.T, workspace string, in InsertRunInput) int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()

	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}

	var cycleID any
	if in.CycleID != nil {
		cycleID = *in.CycleID
	}

	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO run (cycle_id, challenge_id, kind, judgment, challenge_version, session_id,
				session_id_mismatch, pid, host, heartbeat_at, started_at, ended_at, result,
				rate_limited, max_budget_usd, budget_bucket, cost_usd, cost_source, error)
			 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			cycleID, in.ChallengeID, in.Kind, nullable(in.Judgment), in.ChallengeVersion, in.SessionID,
			in.PID, in.Host, in.HeartbeatAt, in.StartedAt, nullable(in.EndedAt), nullable(in.Result),
			in.RateLimited, in.MaxBudgetUSD, in.BudgetBucket, in.CostUSD, nullable(in.CostSource), nullable(in.Error),
		)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertRun: %v", err)
	}
	return id
}

// InsertCycle はテスト専用のフィクスチャとして cycle を1件挿入し、割り当て
// られた内部整数IDを返す（#83。internal/cli の runs コマンドのテストが、
// まだ結線されていない `flywheel cycle`〈#86〉を経由せず、cycle_id を持つ
// run の cycle_budget_usd の表示を検証するために使う）。budgetUSDMicros は
// USDの100万分の1を単位とする整数。
func InsertCycle(t *testing.T, workspace, trigger string, budgetUSDMicros int64, startedAt string) int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()

	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO cycle (trigger, started_at, ended_at, result, budget_usd, spent_usd) VALUES (?, ?, NULL, NULL, ?, 0)`,
			trigger, startedAt, budgetUSDMicros,
		)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertCycle: %v", err)
	}
	return id
}

// InsertLock はテスト専用のフィクスチャとして、サイクルの排他ロック（lock 表の
// name="cycle" の行）を、周 holderCycleID（InsertCycle が返した内部整数ID）が
// 保持している状態で挿入する（#86。internal/cli の cycle のテストが、生きている
// 保持者〈自プロセスの pid・現ホスト〉と stale な保持者〈死んだ pid・古い
// heartbeat〉のいずれも、別プロセスを起動せずに作るために使う）。pid・host・
// acquiredAt・heartbeatAt は保持者の記録そのもの（時刻は "2026-09-28T00:00:00.000Z"
// の形式）。
func InsertLock(t *testing.T, workspace string, holderCycleID int64, pid int64, host, acquiredAt, heartbeatAt string) {
	t.Helper()
	InsertNamedLock(t, workspace, "cycle", holderCycleID, pid, host, acquiredAt, heartbeatAt)
}

// InsertNamedLock は InsertLock と同じ形で、名前 name の排他の行を挿入する（側ごとの排他 "cycle_plan"・"cycle_exec" など）。
func InsertNamedLock(t *testing.T, workspace, name string, holderCycleID int64, pid int64, host, acquiredAt, heartbeatAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO lock (name, holder, pid, host, acquired_at, heartbeat_at) VALUES (?, ?, ?, ?, ?, ?)`,
			name, holderCycleID, pid, host, acquiredAt, heartbeatAt,
		)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertNamedLock(%s): %v", name, err)
	}
}

// CycleLockHolder は lock 表の name="cycle" の行の保持者の周の内部整数IDを返す
// （行が無ければ 0, false）。
func CycleLockHolder(t *testing.T, workspace string) (int64, bool) {
	t.Helper()
	return LockHolder(t, workspace, "cycle")
}

// LockHolder は lock 表の名前 name の行の保持者の周の内部整数IDを返す（行が無ければ 0, false）。
func LockHolder(t *testing.T, workspace, name string) (int64, bool) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var holder int64
	found := false
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT holder FROM lock WHERE name = ?`, name).Scan(&holder)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	}); err != nil {
		t.Fatalf("coretest: LockHolder(%s): %v", name, err)
	}
	return holder, found
}

// CycleSidesByTrigger は trigger の周の side の値を ID の昇順で返す（NULL は空文字列）。
func CycleSidesByTrigger(t *testing.T, workspace, trigger string) []string {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var out []string
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT COALESCE(side, '') FROM cycle WHERE trigger = ? ORDER BY id`, trigger)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var side string
			if err := rows.Scan(&side); err != nil {
				return err
			}
			out = append(out, side)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("coretest: CycleSidesByTrigger: %v", err)
	}
	return out
}

// CycleResultOf は周 cycleID（内部整数ID）の result と ended_at が NULL でないかを
// 返す（result が NULL なら ""）。
func CycleResultOf(t *testing.T, workspace string, cycleID int64) (result string, ended bool) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var res, endedAt sql.NullString
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT result, ended_at FROM cycle WHERE id = ?`, cycleID).Scan(&res, &endedAt)
	}); err != nil {
		t.Fatalf("coretest: CycleResultOf: %v", err)
	}
	return res.String, endedAt.Valid
}

// CountChallenges は workspace 配下のストアにある課題の件数を返す。
func CountChallenges(t *testing.T, workspace string) int {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var count int
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT COUNT(*) FROM challenge").Scan(&count)
	}); err != nil {
		t.Fatalf("coretest: CountChallenges: %v", err)
	}
	return count
}

// HoldRawWriteLock は dbPath を生の database/sql 接続で開き（WAL・
// foreign_keys 等は設定しない。store.Open を経由しない）、BEGIN IMMEDIATE の
// トランザクションを stdin が閉じられるまで保持し続ける。
//
// internal/cli の busy テスト（別プロセスが書き込みロックを保持している間の
// store_busy の検証）が、modernc.org/sqlite を直接 import せずに「初めて
// 開かれる（journal_mode がまだ WAL 化されていない）ファイルへ、他プロセスが
// 先に BEGIN IMMEDIATE で書き込みロックを取っている」状況を再現するために使う。
// 標準出力へ "ready\n" を書いた時点でロックを取得済みであることを示す。
// 戻り値はプロセスの終了コードとして使うことを想定する。
func HoldRawWriteLock(dbPath string, stdin io.Reader, stdout, stderr io.Writer) int {
	db, err := sql.Open("sqlite", dbPath+"?_txlock=immediate")
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "coretest.HoldRawWriteLock: open:", err)
		return 1
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)

	tx, err := db.Begin()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "coretest.HoldRawWriteLock: begin immediate:", err)
		return 1
	}

	if _, err := fmt.Fprint(stdout, "ready\n"); err != nil {
		return 1
	}

	// 親プロセスが停止させる（stdin を閉じる）まで、書き込みロックを保持し続ける。
	_, _ = io.Copy(io.Discard, stdin)

	_ = tx.Rollback()
	return 0
}

// InsertSlot はテスト専用のフィクスチャとしてスロットを 1 件挿入し、割り当てられた
// 内部整数 ID を返す（#101。internal/cli の `slot clear`・`status` のテストが、
// git を使わずに needs_attention のスロットを用意するために使う）。state が
// needs_attention のとき reason を attention_reason に入れる（それ以外では無視）。
func InsertSlot(t *testing.T, workspace, repo, provider, path, state, reason string) int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var reasonCol any
	if state == "needs_attention" {
		reasonCol = reason
	}
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO slot (repo, provider, path, state, run_id, attention_reason) VALUES (?, ?, ?, ?, NULL, ?)`,
			repo, provider, path, state, reasonCol)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertSlot: %v", err)
	}
	return id
}

// InsertApprovedPlan はテスト専用のフィクスチャとして、challengeID（内部整数 ID）の課題に
// 計画の版 1（body・spec。spec が空なら構造化した出力の無い計画）と、その版の計画の承認を
// 挿入し、課題を進行中にする（internal/cli の `run` のテストが、本人確認つきの承認を
// 経由せず、委譲の対象の課題を用意するために使う）。
func InsertApprovedPlan(t *testing.T, workspace string, challengeID int, body, spec string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var specCol any
	if spec != "" {
		specCol = spec
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, 1, ?, ?, ?)`,
			challengeID, body, "2026-09-25T00:00:00.000Z", specCol); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, decided_at)
			 VALUES (?, 'plan', 'approved', (SELECT version FROM challenge WHERE id = ?), 1, 'tester', 'cli', 'tty_confirm', ?)`,
			challengeID, challengeID, "2026-09-25T00:00:00.000Z"); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE challenge SET status = 'in_progress', version = version + 1 WHERE id = ?`, challengeID); err != nil {
			return err
		}
		// 計画の承認が行う、構造化した出力のタスクの記録（pending のタスクの行と、統合先を使うか）。
		return insertPlanTasks(tx, challengeID, 1, spec)
	}); err != nil {
		t.Fatalf("coretest: InsertApprovedPlan(%d): %v", challengeID, err)
	}
}

// insertPlanTasks は構造化した出力 spec の tasks から、計画の版 version のタスクの行（状態は pending）と前提の行を作り、
// uses_integration があれば課題へ記録する（計画の承認の記録と同じ内容）。spec が空・タスクを持たない過去の形なら何もしない。
func insertPlanTasks(tx *sql.Tx, challengeID, version int, spec string) error {
	if spec == "" {
		return nil
	}
	var out struct {
		UsesIntegration *bool `json:"uses_integration"`
		Tasks           []struct {
			Key          string   `json:"key"`
			Title        string   `json:"title"`
			Body         string   `json:"body"`
			DoneCriteria string   `json:"done_criteria"`
			NonGoals     []string `json:"non_goals"`
			DependsOn    []string `json:"depends_on"`
			Repo         string   `json:"repo"`
			Operation    string   `json:"operation"`
			Source       string   `json:"source"`
			// 枠のキーを持つタスクは、承認と同じく枠をタスクの記録へ入れる（USD の 100 万分の 1 の単位）。
			BudgetImplUSD   *float64 `json:"budget_impl_usd"`
			BudgetReviewUSD *float64 `json:"budget_review_usd"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(spec), &out); err != nil {
		return nil // 構造化した出力として読めない計画は、タスクを作らない
	}
	const at = "2026-09-25T00:00:00.000Z"
	ids := map[string]int64{}
	for _, tk := range out.Tasks {
		nonGoals, err := json.Marshal(tk.NonGoals)
		if err != nil {
			return err
		}
		var sourceKey any // source を持たないタスクは NULL（承認と同じ）
		if tk.Source != "" {
			sourceKey = tk.Source
		}
		micros := func(usd *float64) any {
			if usd == nil {
				return nil
			}
			return int64(*usd*1e6 + 0.5)
		}
		res, err := tx.Exec(`INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, non_goals, repo, operation, status, source_key, created_at, updated_at, budget_impl_micros, budget_review_micros)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?, ?)`,
			challengeID, version, tk.Key, tk.Title, tk.Body, tk.DoneCriteria, string(nonGoals), tk.Repo, tk.Operation, sourceKey, at, at,
			micros(tk.BudgetImplUSD), micros(tk.BudgetReviewUSD))
		if err != nil {
			return err
		}
		if ids[tk.Key], err = res.LastInsertId(); err != nil {
			return err
		}
	}
	for _, tk := range out.Tasks {
		for _, dep := range tk.DependsOn {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO task_dependency (task_id, depends_on_id) VALUES (?, ?)`, ids[tk.Key], ids[dep]); err != nil {
				return err
			}
		}
	}
	if out.UsesIntegration != nil {
		v := 0
		if *out.UsesIntegration {
			v = 1
		}
		if _, err := tx.Exec(`UPDATE challenge SET uses_integration = ? WHERE id = ?`, v, challengeID); err != nil {
			return err
		}
	}
	return nil
}

// InsertRunArtifact はテスト専用のフィクスチャとして、runID（内部整数 ID）の run の成果物を
// 1 件挿入する（kind は branch | pr | commit。state・base は PR のときだけ。空は NULL）。
// internal/cli の `verify --auto` のテストが、委譲の照合を経由せず、PR を成果物に持つ課題を
// 用意するために使う。
func InsertRunArtifact(t *testing.T, workspace string, runID int64, kind, ref, state, base string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO run_artifact (run_id, kind, ref, state, base, verified_at) VALUES (?, ?, ?, ?, ?, ?)`,
			runID, kind, ref, nullable(state), nullable(base), "2026-10-02T00:00:00.000Z")
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertRunArtifact: %v", err)
	}
}

// SetPlanSpec はテスト専用のフィクスチャとして、課題（内部整数 ID）の計画の版 version に構造化した出力
// （spec）を付ける（人が `plan --file` で登録した計画は spec を持たないため、本物の承認の経路で
// 承認した計画を委譲の対象にするのに使う）。
func SetPlanSpec(t *testing.T, workspace string, challengeID, version int, spec string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE task_plan SET spec = ? WHERE challenge_id = ? AND version = ?`, spec, challengeID, version)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetPlanSpec(%d, %d): %v", challengeID, version, err)
	}
}

// ClearApprovalPlanVersion はテスト専用のフィクスチャとして、課題の承認の計画の版を空にする
// （0006 の前に記録された既存の承認の行を再現する）。
func ClearApprovalPlanVersion(t *testing.T, workspace string, challengeID int) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE approval SET plan_version = NULL WHERE challenge_id = ?`, challengeID)
		return err
	}); err != nil {
		t.Fatalf("coretest: ClearApprovalPlanVersion(%d): %v", challengeID, err)
	}
}

// InsertHold はテスト専用のフィクスチャとして未回答の保留を 1 件挿入する。
// runID が nil なら hold.run_id は NULL。
func InsertHold(t *testing.T, workspace string, challengeID int, question, fromStatus, raisedAt string, runID *int64) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id) VALUES (?, ?, ?, ?, ?)`,
			challengeID, question, fromStatus, raisedAt, runID)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertHold: %v", err)
	}
}

// InsertHoldWithOptions は InsertHold に、選択肢の列（options。JSON の配列の文字列）と、選んだ識別
// （answerOption。空なら NULL で未回答。空でなければ回答済みの保留で、回答の文は answerOption）を足したテスト専用のフィクスチャ。
// optionsJSON が空なら options は NULL。
func InsertHoldWithOptions(t *testing.T, workspace string, challengeID int, question, fromStatus, raisedAt, optionsJSON, answerOption string) {
	t.Helper()
	nullable := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		if answerOption == "" {
			_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, options) VALUES (?, ?, ?, ?, ?)`,
				challengeID, question, fromStatus, raisedAt, nullable(optionsJSON))
			return err
		}
		_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, options, answer, answer_option, answered_at, answered_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'tester')`,
			challengeID, question, fromStatus, raisedAt, nullable(optionsJSON), answerOption, answerOption, raisedAt)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertHoldWithOptions: %v", err)
	}
}

// InsertSpecDraftHold はテスト専用のフィクスチャとして、課題 challengeID に、回答待ちの下書きづくりの記録（実行 1 回。理由 reason・
// 問いの一覧 questionsJSON。空なら NULL）と、その開いている保留（戻り先は分類済。選択肢 optionsJSON。識別の無い回答は断る）を挿入する。
// 課題の状態は変えない。
func InsertSpecDraftHold(t *testing.T, workspace string, challengeID int, reason, questionsJSON, optionsJSON string) {
	t.Helper()
	const at = "2026-11-26T00:00:00.000Z"
	var questions any
	if questionsJSON != "" {
		questions = questionsJSON
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, options, option_required) VALUES (?, '下書きづくりの保留', 'classified', ?, ?, 1)`,
			challengeID, at, optionsJSON)
		if err != nil {
			return err
		}
		holdID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO spec_draft (challenge_id, path, repo, reason, state, attempts, questions, hold_id, hold_reason, created_at, updated_at)
			VALUES (?, ?, 'repo', 'reason', 'awaiting_owner', 1, ?, ?, ?, ?, ?)`,
			challengeID, fmt.Sprintf(".flywheel/specs/c-%d.md", challengeID), questions, holdID, reason, at, at)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertSpecDraftHold: %v", err)
	}
}

// InsertRunningSpecDraft はテスト専用のフィクスチャとして、分類済の課題 challengeID に、下書きづくりの実行を始めた直後の状態
// （下書きづくりの記録は実行中・実行 1 回、終わっていない契約の実行〔kind が spec〕、始める前の元のクローンと要求の文書の控え、
// 下書きのファイル）を作る。終わりの処理が読む前提を置くだけで、終わりの扱い・保留づくりは含まない（呼び出し側が core の口で通す）。
// connectorID・repo は宣言のもの、externalRunID は契約の run の識別。下書きのファイルは draftBody の中身で置く。課題の状態は変えない。
func InsertRunningSpecDraft(t *testing.T, workspace string, challengeID int, connectorID, repo, externalRunID, draftBody string) {
	t.Helper()
	const at = "2026-11-26T00:00:00.000Z"
	runID := InsertRun(t, workspace, InsertRunInput{
		ChallengeID: challengeID, Kind: "contract", ChallengeVersion: 1, SessionID: "s-" + externalRunID, PID: 1, Host: "h",
		HeartbeatAt: at, StartedAt: at, EndedAt: at, Result: "succeeded", BudgetBucket: "spec",
	})
	path := fmt.Sprintf(".flywheel/specs/c-%d.md", challengeID)
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO spec_draft (challenge_id, path, repo, reason, state, attempts, created_at, updated_at)
			VALUES (?, ?, ?, 'reason', 'running', 1, ?, ?)`, challengeID, path, repo, at, at); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, max_budget_usd, started_at, observed_at, kind)
			VALUES (?, ?, ?, ?, 'running', 's', 1000000, ?, ?, 'spec')`, challengeID, connectorID, externalRunID, runID, at, at)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertRunningSpecDraft: %v", err)
	}
	runDir := filepath.Join(workspace, ".flywheel", "runs", fmt.Sprintf("R-%d", runID))
	for name, body := range map[string]string{"repo-status-before.txt": "", "request-document-before.txt": "none"} {
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("coretest: %v", err)
		}
		if err := os.WriteFile(filepath.Join(runDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("coretest: %v", err)
		}
	}
	full := filepath.Join(workspace, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("coretest: %v", err)
	}
	if err := os.WriteFile(full, []byte(draftBody), 0o644); err != nil {
		t.Fatalf("coretest: %v", err)
	}
}

// SetSpecDraftAnswers はテスト専用のフィクスチャとして、課題 challengeID の下書きづくりの記録の答えの一覧を answersJSON にする
// （種類を持たない要素など、core の口が書かない形の記録を作る）。
func SetSpecDraftAnswers(t *testing.T, workspace string, challengeID int, answersJSON string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE spec_draft SET answers = ? WHERE challenge_id = ?`, answersJSON, challengeID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetSpecDraftAnswers: %v", err)
	}
}

// InsertTaskHold はテスト専用のフィクスチャとして、課題 challengeID のタスク（題名 taskTitle）を止める、未回答の保留
// （scope は task。選択肢は optionsJSON。空なら NULL）を挿入し、保留の行の番号を返す。
func InsertTaskHold(t *testing.T, workspace string, challengeID int, taskTitle, question, fromStatus, raisedAt, optionsJSON string) int64 {
	t.Helper()
	var options any
	if optionsJSON != "" {
		options = optionsJSON
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, task_id, scope, options)
			VALUES (?, ?, ?, ?, (SELECT id FROM task WHERE challenge_id = ? AND title = ?), 'task', ?)`,
			challengeID, question, fromStatus, raisedAt, challengeID, taskTitle, options)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertTaskHold: %v", err)
	}
	return id
}

// DumpTables はテスト専用に、tables の全行を ROWID 順の文字列にして返す
// （閲覧だけの経路がストアの行を変えないことの検査に使う）。
func DumpTables(t *testing.T, workspace string, tables ...string) string {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var out strings.Builder
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		for _, tbl := range tables {
			rows, err := tx.Query("SELECT * FROM " + tbl + " ORDER BY ROWID")
			if err != nil {
				return err
			}
			cols, err := rows.Columns()
			if err != nil {
				_ = rows.Close()
				return err
			}
			fmt.Fprintf(&out, "[%s]\n", tbl)
			for rows.Next() {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					_ = rows.Close()
					return err
				}
				fmt.Fprintf(&out, "%v\n", vals)
			}
			err = rows.Err()
			_ = rows.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("coretest: DumpTables: %v", err)
	}
	return out.String()
}

// InsertAnsweredHold はテスト専用のフィクスチャとして回答済みの保留を 1 件挿入する。
func InsertAnsweredHold(t *testing.T, workspace string, challengeID int, question, fromStatus, raisedAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, answered_by) VALUES (?, ?, ?, ?, 'a', ?, 'tester')`,
			challengeID, question, fromStatus, raisedAt, raisedAt)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertAnsweredHold: %v", err)
	}
}

// DropTable は table を削除する。ストアの schema_version は残るので、ワークスペースの state は
// ok のまま、そのテーブルを読む操作だけが失敗する状態を作る（読み取りの部分失敗のテスト用）。
func DropTable(t *testing.T, workspace, table string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("DROP TABLE " + table)
		return err
	}); err != nil {
		t.Fatalf("coretest: DropTable(%q): %v", table, err)
	}
}

// SetRunOutput はテスト専用のフィクスチャとして、runID（内部整数 ID）の run の構造化出力（output 列）を
// 書き込む。J1 の not_mine の判定（status.needs_human.triage に載る）のような、判断の出力に依る状態を
// 実際の `claude` の起動なしで作るために使う。
func SetRunOutput(t *testing.T, workspace string, runID int64, output string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE run SET output = ? WHERE id = ?", output, runID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetRunOutput(%d): %v", runID, err)
	}
}

// SetRunSlot はテスト専用のフィクスチャとして、runID（内部整数 ID）の run を slotID（InsertSlot が返した
// 内部整数 ID）のスロットに結ぶ（run.slot_id。課題のカードの clear_slot の導出が使う結び）。
func SetRunSlot(t *testing.T, workspace string, runID, slotID int64) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE run SET slot_id = ? WHERE id = ?", slotID, runID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetRunSlot(%d, %d): %v", runID, slotID, err)
	}
}

// InsertReleaseOperation はテスト専用のフィクスチャとして、challengeID（内部整数 ID）の課題に
// 種類 release の不可逆操作（参照 ref・状態 state）を 1 件挿入し、その内部整数 ID を返す。
// 承認の記録は作らない（承認済みの release は InsertApprovedRelease）。
func InsertReleaseOperation(t *testing.T, workspace string, challengeID int, ref, state string) int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at)
			 VALUES (?, 'release', 'release', ?, ?, 1, ?)`,
			challengeID, ref, state, "2026-10-22T00:00:00.000Z")
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertReleaseOperation: %v", err)
	}
	return id
}

// InsertReleaseApproval はテスト専用のフィクスチャとして、opID（内部整数 ID）の release に承認の
// 記録（kind=release・decision=approved）を 1 件挿入する。headSHA が空なら head_sha は NULL
// （マイグレーションの前に承認された release と同じ）。decidedAt は RFC3339・UTC・ミリ秒固定。
func InsertReleaseApproval(t *testing.T, workspace string, opID int64, headSHA, decidedAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var head any
	if headSHA != "" {
		head = headSHA
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, decided_at, head_sha)
			 VALUES ((SELECT challenge_id FROM operation WHERE id = ?), ?, 'release', 'approved', 1, 'tester', 'cli', 'tty_confirm', ?, ?)`,
			opID, opID, decidedAt, head)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertReleaseApproval: %v", err)
	}
}

// InsertApprovedRelease はテスト専用のフィクスチャとして、承認済み（state=approved）の release と
// その承認の記録（head_sha つき）を作り、操作の内部整数 ID を返す。版の組は実物の承認と同じ（操作の版 2・承認の target_version 1）。
func InsertApprovedRelease(t *testing.T, workspace string, challengeID int, ref, headSHA, decidedAt string) int64 {
	t.Helper()
	id := InsertReleaseOperation(t, workspace, challengeID, ref, "approved")
	InsertReleaseApproval(t, workspace, id, headSHA, decidedAt)
	// 実物の承認と同じ版の組にする: 承認で操作の版が 1 上がり、承認の行の target_version は承認前の版（1）。
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE operation SET version = 2 WHERE id = ?`, id)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertApprovedRelease: %v", err)
	}
	return id
}

// ExecutionAttempt は InsertOperationExecution が挿入する試行の行。EndedAt と Result がともに空なら終了していない
// 試行（ended_at・result は NULL。片方だけの指定は不可）。空の文字列の項目は NULL になる。
type ExecutionAttempt struct {
	StartedAt    string
	EndedAt      string
	Result       string
	ApprovedHead string
	ObservedHead string
	Detail       string
	PID          int64
	Host         string
}

// InsertOperationExecution はテスト専用のフィクスチャとして、opID（内部整数 ID）の release の
// 実行の試行を 1 件挿入し、その内部整数 ID を返す。Host が空なら "testhost"、PID が 0 なら 1。
func InsertOperationExecution(t *testing.T, workspace string, opID int64, a ExecutionAttempt) int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if (a.EndedAt == "") != (a.Result == "") {
		t.Fatalf("coretest: InsertOperationExecution: EndedAt and Result must be both set or both empty")
	}
	if a.StartedAt == "" {
		t.Fatalf("coretest: InsertOperationExecution: StartedAt is required")
	}
	host, pid := a.Host, a.PID
	if host == "" {
		host = "testhost"
	}
	if pid == 0 {
		pid = 1
	}
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO operation_execution (operation_id, started_at, ended_at, result, approved_head, observed_head, detail, pid, host)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			opID, a.StartedAt, nullable(a.EndedAt), nullable(a.Result), nullable(a.ApprovedHead),
			nullable(a.ObservedHead), nullable(a.Detail), pid, host)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertOperationExecution: %v", err)
	}
	return id
}

// SetRunArtifactVerifiedHead はテスト専用のフィクスチャとして、run の成果物のうち ref が一致する
// 行の verified_head_sha（J5 の met の入力にした head）を設定する。該当する行が無ければ失敗する。
func SetRunArtifactVerifiedHead(t *testing.T, workspace string, runID int64, ref, headSHA string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE run_artifact SET verified_head_sha = ? WHERE run_id = ? AND ref = ?`, headSHA, runID, ref)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("no run_artifact with run_id=%d ref=%q", runID, ref)
		}
		return nil
	}); err != nil {
		t.Fatalf("coretest: SetRunArtifactVerifiedHead: %v", err)
	}
}

// ApprovalHeadSHA はテスト専用のフィクスチャとして、opID（内部整数 ID）の release の承認の記録
// （kind=release・decision=approved）のうち最新の行の head_sha を返す。承認の記録が無ければ
// found=false、head_sha が NULL なら found=true・head=""。
func ApprovalHeadSHA(t *testing.T, workspace string, opID int64) (head string, found bool) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		var h sql.NullString
		err := tx.QueryRow(
			`SELECT head_sha FROM approval WHERE operation_id = ? AND kind = 'release' AND decision = 'approved' ORDER BY id DESC LIMIT 1`, opID).Scan(&h)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found, head = true, h.String
		return nil
	}); err != nil {
		t.Fatalf("coretest: ApprovalHeadSHA: %v", err)
	}
	return head, found
}

// CountReleaseApprovals はテスト専用のフィクスチャとして、kind=release の承認の記録の件数を返す。
func CountReleaseApprovals(t *testing.T, workspace string) int {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var n int
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM approval WHERE kind = 'release'`).Scan(&n)
	}); err != nil {
		t.Fatalf("coretest: CountReleaseApprovals: %v", err)
	}
	return n
}

// CycleTriggers は cycle 表の全行の trigger と lock 表の行数を返す（trigger は ID の昇順）。
func CycleTriggers(t *testing.T, workspace string) (triggers []string, locks int) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT trigger FROM cycle ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return err
			}
			triggers = append(triggers, s)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT COUNT(*) FROM lock`).Scan(&locks)
	}); err != nil {
		t.Fatalf("coretest: CycleTriggers: %v", err)
	}
	return triggers, locks
}

// CycleIDsByTrigger は cycle 表のうち trigger が一致する行の内部整数 ID を昇順に返す。
func CycleIDsByTrigger(t *testing.T, workspace, trigger string) []int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var out []int64
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM cycle WHERE trigger = ? ORDER BY id ASC`, trigger)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n int64
			if err := rows.Scan(&n); err != nil {
				return err
			}
			out = append(out, n)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("coretest: CycleIDsByTrigger: %v", err)
	}
	return out
}

// SetOperationState はテスト専用のフィクスチャとして、opID（内部整数 ID）の不可逆操作の state を
// 書き換える（承認の記録は作らない。端末での承認を経ずに approved の操作を置くため）。
func SetOperationState(t *testing.T, workspace string, opID int64, state string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE operation SET state = ? WHERE id = ?`, state, opID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetOperationState: %v", err)
	}
}

// CountOperationExecutions は operation_execution 表（実行の試行）の行数を返す。
func CountOperationExecutions(t *testing.T, workspace string) int {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var n int
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM operation_execution`).Scan(&n)
	}); err != nil {
		t.Fatalf("coretest: CountOperationExecutions: %v", err)
	}
	return n
}

// FailOccurrenceInserts は、以後 occurrence への INSERT を必ず失敗させる（DB のトリガ）。
// 発生を書く出来事の書き込みが、発生の挿入の失敗で巻き戻ることを検証するためのフィクスチャで、
// 別プロセスで動く CLI のテストからも使える。ワークスペースには Init 済みのストアがあること。
func FailOccurrenceInserts(t *testing.T, workspace string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER coretest_fail_occurrence_insert BEFORE INSERT ON occurrence
			BEGIN SELECT RAISE(ABORT, 'coretest: occurrence insert failed'); END`)
		return err
	}); err != nil {
		t.Fatalf("coretest: FailOccurrenceInserts: %v", err)
	}
}

// CountOccurrences は occurrence の行数を返す。
func CountOccurrences(t *testing.T, workspace string) int {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var n int
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM occurrence`).Scan(&n)
	}); err != nil {
		t.Fatalf("coretest: CountOccurrences: %v", err)
	}
	return n
}

// Exec は workspace のストアへ生の SQL を 1 回書く（metrics のように複数の表の行を組み合わせて
// 読む機能のフィクスチャ用。本番の API が書く行と同じ列を、テストが指定する値で作る）。
func Exec(t *testing.T, workspace, query string, args ...any) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(query, args...)
		return err
	}); err != nil {
		t.Fatalf("coretest: Exec(%q): %v", query, err)
	}
}

// SetChallengeParent は課題 child の親を課題 parent にする行を直接書く（親子の登録口は取り込みだけで、
// 取り込みを通さずに親子のある状態を作りたい試験の足場）。
func SetChallengeParent(t *testing.T, workspace string, child, parent int64) {
	t.Helper()
	Exec(t, workspace, `INSERT INTO challenge_parent (challenge_id, parent_id, created_at) VALUES (?, ?, '2026-11-05T12:00:00.000Z')`, child, parent)
}

// OccurrenceCycleIDs は occurrence の cycle_id を ID の昇順に返す（NULL は 0）。
func OccurrenceCycleIDs(t *testing.T, workspace string) []int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var out []int64
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT COALESCE(cycle_id, 0) FROM occurrence ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n int64
			if err := rows.Scan(&n); err != nil {
				return err
			}
			out = append(out, n)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("coretest: OccurrenceCycleIDs: %v", err)
	}
	return out
}

// FillAllTables はテスト専用のフィクスチャとして、init 済みのワークスペースのストアの、名前が
// sqlite_ で始まらないすべての表に 1 行以上を挿入する（書き出しと再構築の往復の検査用。M5 S1）。
// 外部キーの循環（challenge.issues_hold_id→hold、hold.challenge_id→challenge）と自己参照
// （run.resumed_from_run_id→run）も 1 行ずつ含む。挿入の後に表の一覧を sqlite_master から読み直し、
// 行の無い表が残っていれば失敗する（マイグレーションが表を足したときの更新漏れを検出する）。
func FillAllTables(t *testing.T, workspace string) {
	t.Helper()
	const at = "2026-10-29T00:00:00.000Z"
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		stmts := []struct {
			q    string
			args []any
		}{
			{`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('c1', 'in_progress', 'tester', ?, ?)`, []any{at, at}},
			{`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('c2 "quoted" <&>', 'unclassified', 'tester', ?, ?)`, []any{at, at}},
			{`INSERT INTO requirement (origin, title, external_key, url, origin_challenge_id, evidence_path, created_at, resolved_at)
			  VALUES ('issue', '要求', 'o/r#1', 'https://example.test/1', 1, '.flywheel/requirements/split-C-1.md', ?, ?)`, []any{at, at}},
			{`UPDATE challenge SET requirement_id = 1 WHERE id = 2`, nil},
			{`INSERT INTO cycle_scope(id, selected) VALUES (1, '["C-1"]')`, nil},
			{`INSERT INTO challenge_dependency (challenge_id, depends_on_id, created_at) VALUES (2, 1, ?)`, []any{at}},
			{`INSERT INTO challenge_parent (challenge_id, parent_id, created_at) VALUES (2, 1, ?)`, []any{at}},
			{`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (1, 1, 'plan', ?, '{"size":"M"}')`, []any{at}},
			{`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			  VALUES (1, 'src', 'o/r#1', 'https://example.test/1', 'fp', 'open', 'in_policy', ?, ?)`, []any{at, at}},
			{`INSERT INTO hold (challenge_id, question, from_status, raised_at, options, answer_option, option_required)
			  VALUES (1, 'q', 'verifying', ?, '[{"id":"add","label":"足す","description":"説明"},{"id":"o2","label":"足さない","description":""}]', 'add', 1)`, []any{at}},
			{`INSERT INTO slice_split (challenge_id, state, classify_reason, proposal, evidence_path, requirement_id, hold_id, created_at, updated_at)
			  VALUES (1, 'split', '理由', '{"reason":"r","slices":[],"evidence":[]}', '.flywheel/requirements/split-C-1.md', 1, 1, ?, ?)`, []any{at, at}},
			{`UPDATE challenge SET issues_hold_id = 1 WHERE id = 1`, nil},
			{`INSERT INTO challenge_issue(challenge_id,plan_version,repo,marker,external_key,create_state) VALUES(1,1,'o/r','test-create','o/r#1','done')`, nil},
			{`INSERT INTO requirement_issue(requirement_id,marker) VALUES(1,'test-close')`, nil},
			{`INSERT INTO source_issue_close(challenge_id,external_key,marker) VALUES(1,'o/r#1','test-source-close')`, nil},
			{`INSERT INTO request_document (challenge_id, body, fingerprint, created_at, prototype_name) VALUES (2, '要求の文書', '0000000000000000000000000000000000000000000000000000000000000000', ?, 'notify')`, []any{at}},
			{`INSERT INTO request_document (requirement_id, body, fingerprint, created_at) VALUES (1, '要求の記録の文書', '1111111111111111111111111111111111111111111111111111111111111111', ?)`, []any{at}},
			{`INSERT INTO hold (challenge_id, question, from_status, raised_at, closed_at, kind) VALUES (2, '親が直接行う', 'unclassified', ?, ?, 'parent_direct')`, []any{at, at}},
			{`INSERT INTO direct_completion (challenge_id, hold_id, note, created_at) VALUES (2, 2, '直接行った', ?)`, []any{at}},
			{`INSERT INTO direct_completion_artifact (direct_completion_id, position, ref) VALUES (1, 1, 'https://example.test/result')`, nil},
			{`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at) VALUES (1, 'release', 'release', 'o/r#2', 'approved', 2, ?)`, []any{at}},
			{`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, decided_at)
			  VALUES (1, 1, 'release', 'approved', 1, 'tester', 'cli', 'tty_confirm', ?)`, []any{at}},
			{`INSERT INTO operation_execution (operation_id, started_at, pid, host) VALUES (1, ?, 1, 'testhost')`, []any{at}},
			{`UPDATE approval SET head_sha = 'abc123', merge_in_verified_head = 'def456' WHERE id = 1`, nil},
			{`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at, closed_reason, closed_at) VALUES (1, 'release', 'old release', 'o/r#2', 'closed', 3, ?, 'superseded', ?)`, []any{at, at}},
			{`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at, supersedes_operation_id) VALUES (1, 'release', 'new release', 'o/r#2', 'pending', 1, ?, 2)`, []any{at}},
			{`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, decided_at, superseded_at, superseded_reason)
			  VALUES (1, NULL, 'completion', 'approved', 1, 'tester', 'cli', 'tty_confirm', ?, ?, 'not_mergeable')`, []any{at, at}},
			{`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, decided_at)
			  VALUES (1, NULL, 'completion', 'approved', 5, 'tester', 'cli', 'tty_confirm', ?)`, []any{at}},
			{`UPDATE approval SET superseded_by_approval_id = 3 WHERE id = 2`, nil},
			{`INSERT INTO challenge_reopen (challenge_id, reason, operation_id, new_operation_id, superseded_approval_id, created_at) VALUES (1, 'not_mergeable', 2, 3, 2, ?)`, []any{at}},
			{`INSERT INTO cycle (trigger, started_at, budget_usd, spent_usd) VALUES ('manual', ?, 100000000, 1234567)`, []any{at}},
			{`INSERT INTO lock (name, holder, pid, host, acquired_at, heartbeat_at) VALUES ('cycle', 1, 1, 'testhost', ?, ?)`, []any{at, at}},
			{`INSERT INTO slot (repo, provider, path, state, run_id, attention_reason) VALUES ('o/r', 'local', '/tmp/slot', 'free', NULL, NULL)`, nil},
			{`INSERT INTO run (cycle_id, kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, slot_id)
			  VALUES (1, 'delegation', 1, 1, 's1', 1, 'testhost', ?, ?, ?, 'succeeded', 50000000, 'impl', 9007199254740993, 1)`, []any{at, at, at}},
			{`INSERT INTO run (cycle_id, kind, challenge_id, challenge_version, session_id, resumed_from_run_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
			  VALUES (1, 'delegation', 2, 1, 's1', 1, 1, 'testhost', ?, ?, ?, 'succeeded', 50000000, 'impl')`, []any{at, at, at}},
			{`INSERT INTO run_artifact (run_id, kind, ref, state, base, verified_at) VALUES (1, 'pr', 'o/r#3', 'open', 'main', ?)`, []any{at}},
			{`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at) VALUES (1, 'tool', 'ext-1', 1, 'running', 's', 1500000, 5000000, ?, ?)`, []any{at, at}},
			{`INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at, answer_option, answer_text, answered_at, answered_by, answered_channel, answered_verification, handed_at, closed_at, closed_reason)
			  VALUES (1, 1, '検査が落ちた', '[{"id":"fix","label":"直す","effect":"直す"}]', ?, 'fix', '添え書き', ?, 'tester', 'cli', 'tty', ?, ?, 'handed')`, []any{at, at, at, at}},
			{`INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, non_goals, repo, operation, status, created_at, updated_at)
			  VALUES (1, 1, 'a', 't1 "quoted" <&>', 'body', 'done', '["x"]', 'o/r', 'pull_request', 'pending', ?, ?)`, []any{at, at}},
			{`INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, non_goals, repo, operation, status, created_at, updated_at)
			  VALUES (1, 1, NULL, 't2', 'body', 'done', NULL, 'o/r', 'pull_request', 'done', ?, ?)`, []any{at, at}},
			{`INSERT INTO task_dependency (task_id, depends_on_id) VALUES (2, 1)`, nil},
			{`INSERT INTO plan_answer (challenge_id, plan_version, question_number, choice, text, recommended, actor, channel, verification, relay_session, relay_quote, answered_at)
			  VALUES (1, 1, 1, 2, NULL, 1, 'tester', 'cli', 'tty_confirm', 's', 'q', ?)`, []any{at}},
			{`INSERT INTO plan_answer (challenge_id, plan_version, question_number, choice, text, recommended, actor, channel, verification, relay_session, relay_quote, answered_at)
			  VALUES (1, 1, 2, NULL, '文の答え', 0, 'tester', 'cli', 'tty_confirm', NULL, NULL, ?)`, []any{at}},
			{`INSERT INTO goal (statement, due_date, status, withdraw_reason, created_at, updated_at, withdrawn_at)
			  VALUES ('g1 "quoted"', '2027-03-31', 'active', NULL, ?, ?, NULL)`, []any{at, at}},
			{`INSERT INTO goal (statement, due_date, status, withdraw_reason, created_at, updated_at, withdrawn_at)
			  VALUES ('g2', NULL, 'withdrawn', '要らない', ?, ?, ?)`, []any{at, at, at}},
			{`INSERT INTO challenge_goal (challenge_id, goal_id, created_at) VALUES (1, 1, ?)`, []any{at}},
			{`INSERT INTO challenge_goal (challenge_id, goal_id, created_at) VALUES (1, 2, ?)`, []any{at}},
			{`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at, name) VALUES ('11111111-1111-4111-8111-111111111111', 1, ?, ?, '会話の名前 "quoted"')`, []any{at, at}},
			{`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at) VALUES ('22222222-2222-4222-8222-222222222222', 0, ?, NULL)`, []any{at}},
			{`INSERT INTO chat_message (session_id, role, body, state, cost_usd, viewing_challenge_id, viewing_task_id, viewing_title, activity, created_at, ended_at)
			  VALUES (1, 'owner', '状況を教えて "quoted"', 'done', 0, 'C-1', 'T-1', '見ている題名', '[]', ?, ?)`, []any{at, at}},
			{`INSERT INTO chat_message (session_id, role, body, state, cost_usd, viewing_challenge_id, viewing_task_id, viewing_title, activity, created_at, ended_at)
			  VALUES (1, 'orchestrator', '返事', 'done', 1250000, NULL, NULL, NULL, '[{"command":"flywheel status","ok":true}]', ?, ?)`, []any{at, at}},
			{`INSERT INTO chat_message (session_id, role, body, state, created_at, ended_at) VALUES (1, 'flywheel', '待ちと仮決め', 'done', ?, ?)`, []any{at, at}},
			{`INSERT INTO chat_waiting_notified (waiting_key, message_id, notified_at) VALUES ('["w","plan","C-1"]', 3, ?)`, []any{at}},
			{`INSERT INTO chat_provisional_prompt (message_id) VALUES (3)`, nil},
			{`UPDATE chat_session SET engine_cost_total = 1250000, actual_model = 'm', actual_effort = 'high', context_input_tokens = 10, context_window = 100,
			  usage_measured_at = ?, actual_effort_measured_at = ?, context_measured_at = ? WHERE id = 1`, []any{at, at, at}},
			{`INSERT INTO chat_rate_limit (engine, kind, used_percent, resets_at, measured_at) VALUES ('claude', 'session', 30.5, ?, ?)`, []any{at, at}},
			{`INSERT INTO chat_rate_limit (engine, kind, used_percent, resets_at, measured_at) VALUES ('codex', 'weekly_all', 62, NULL, ?)`, []any{at}},
			{`INSERT INTO instruction_record (target, kind, path, content_sha256, recorded_at) VALUES ('planner', 'flywheel', NULL, '` + strings.Repeat("a", 64) + `', ?)`, []any{at}},
			{`INSERT INTO instruction_record (target, kind, path, content_sha256, recorded_at) VALUES ('chat', 'user_document', 'CLAUDE.md', NULL, ?)`, []any{at}},
			{`INSERT INTO completion_survey (challenge_id, answer, reason, answered_at, updated_at) VALUES (1, 'fair', 'too_much', ?, ?)`, []any{at, at}},
			{`UPDATE chat_message SET charged_challenge_id = 1 WHERE id = 2`, nil},
			{`INSERT INTO chat_prompt (message_id, request_id, kind, tool, target, questions, state, answer, created_at, answered_at, position_body_chars, position_activity_count)
			  VALUES (2, 'req-1', 'question', 'AskUserQuestion', '', '[{"question":"どちら \"q\"","options":[{"label":"A","description":"d"}],"multi_select":false}]', 'answered', '{"answers":{"どちら \"q\"":"A"}}', ?, ?, 2, 1)`, []any{at, at}},
			{`INSERT INTO chat_link (session_id, challenge_id, action, message_id, created_at) VALUES (1, 1, 'create', 2, ?)`, []any{at}},
			{`UPDATE chat_message SET delivery = 'steered' WHERE id = 1`, nil},
			{`INSERT INTO chat_addition (session_id, ref, body, state, viewing_challenge_id, viewing_task_id, viewing_title, created_at)
			  VALUES (2, '33333333-3333-4333-8333-333333333333', '追加の指示 "quoted"', 'queued', 'C-1', NULL, '見ている題名', ?)`, []any{at}},
			{`INSERT INTO source_child (challenge_id, source_id, external_key, parent_external_key, url, title, body, upstream_state, created_at, updated_at)
			  VALUES (1, 'src', 'o/r#9', 'o/r#1', 'https://github.com/o/r/issues/9', 't', 'b', 'open', ?, ?)`, []any{at, at}},
			{`UPDATE task SET source_key = 'o/r#9' WHERE id = 1`, nil},
			{`UPDATE run SET task_id = 1 WHERE id = 1`, nil},
			{`UPDATE run SET operation_id = 1 WHERE id = 2`, nil},
			{`UPDATE contract_run SET task_id = 1 WHERE id = 1`, nil},
			{`UPDATE contract_run SET kind = 'reflect', operation_id = 1, requested_options = '["ready","respond"]', content_ref = 'abc123',
			  facts = '{"k":"v"}', facts_unmet_count = 2, land_ref = 'o/r#3', land_delivered = 1 WHERE id = 1`, nil},
			{`UPDATE run_artifact SET role = 'integration' WHERE id = 1`, nil},
			{`UPDATE hold SET task_id = 2, reason = 'facts_unmet' WHERE id = 1`, nil},
			{`UPDATE challenge SET uses_integration = 1 WHERE id = 1`, nil},
			{`UPDATE task SET budget_impl_micros = 3000000, budget_review_micros = 1500000 WHERE id = 1`, nil},
			{`UPDATE challenge SET integration_ref = 'feat/issue-1' WHERE id = 1`, nil},
			{`UPDATE challenge SET budget_limit_micros = 40000000, budget_limit_reason = '続きを足す分を見込む "quoted"' WHERE id = 1`, nil},
			{`INSERT INTO task_addition (challenge_id, origin, origin_task_id, state, spec, total_after_micros, limit_micros, hold_id, created_at, decided_at)
			  VALUES (1, 'expand', 1, 'applied', '{"tasks":[]}', 9000000, 40000000, 1, ?, ?)`, []any{at, at}},
			// 出どころ followup の過去の足す依頼（flywheel#1669 より前の行。閉じたもの）も往復で残る。
			{`INSERT INTO task_addition (challenge_id, origin, origin_task_id, state, created_at, decided_at)
			  VALUES (1, 'followup', NULL, 'declined', ?, ?)`, []any{at, at}},
			{`UPDATE task SET addition_id = 1, expand_after = 1 WHERE id = 2`, nil},
			{`UPDATE contract_run SET verified_ref = 'deadbeef' WHERE id = 1`, nil},
			{`UPDATE contract_run SET fix_pending_ref = 'pending01', fix_verified_ref = 'verified02', fix_rejected_ref = 'rejected03' WHERE id = 1`, nil},
			{`UPDATE approval SET task_id = 1 WHERE id = 1`, nil},
			{`UPDATE run SET reflect = 1 WHERE id = 2`, nil},
			{`INSERT INTO supervisor_action (cycle_id, challenge_id, task_id, hold_id, run_id, stop_kind, hand, findings, note, basis, conditions, result, reject_reason, created_at)
			  VALUES (1, 1, 1, 1, 1, 'verify_uncertain', 'split_followup', '調べたこと "quoted"', '添え書き', '[{"path":"docs/a.md","locator":"節"}]', '[{"number":1,"text":"条件"}]', 'executed', NULL, ?)`, []any{at}},
			{`INSERT INTO supervisor_action (cycle_id, challenge_id, task_id, hold_id, run_id, stop_kind, hand, findings, note, basis, conditions, result, reject_reason, created_at, questions)
			  VALUES (1, 1, NULL, NULL, NULL, 'child_question', 'answer', '調べたこと', '', '[{"path":"docs/a.md","locator":"節"}]', NULL, 'executed', NULL, ?,
			  '[{"question":"どちらか \"q\"","answer":"A","basis":[{"path":"docs/a.md","locator":"節"}]}]')`, []any{at}},
			{`INSERT INTO supervisor_action (cycle_id, challenge_id, task_id, hold_id, run_id, stop_kind, hand, findings, note, basis, conditions, result, reject_reason, created_at)
			  VALUES (1, 2, NULL, NULL, NULL, 'rework_limit', NULL, '', '', '[]', NULL, 'rejected', 'state_changed', ?)`, []any{at}},
			{`INSERT INTO provisional_decision (challenge_id, task_id, supervisor_action_id, question_index, kind, questions, decision, basis, by_recommendation, recorded_at, status,
			  review_class, summary, reason, alternatives)
			  VALUES (1, NULL, 2, 0, 'answer', '["どちらか \"q\""]', 'A', '[{"path":"docs/a.md","locator":"節"}]', 1, ?, 'pending',
			  'record_only', '要約 "q"', '理由の文', '["別の案"]')`, []any{at}},
			{`INSERT INTO provisional_decision (challenge_id, task_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status,
			  confirmed_at, confirmed_route, confirmed_method, confirmed_session, confirmed_quote, correction)
			  VALUES (1, 1, 1, NULL, 'split_followup', '["条件"]', 'この条件をフォローアップへ回した', '[]', ?, 'confirmed', ?, 'cli', 'relayed', 'sess-1', '認める', NULL)`, []any{at, at}},
			{`INSERT INTO provisional_decision (challenge_id, task_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status,
			  confirmed_at, confirmed_route, confirmed_method, confirmed_session, confirmed_quote, correction, correction_effect, correction_challenge_id)
			  VALUES (1, NULL, 2, 1, 'answer', '["別の問い"]', 'B', '[]', ?, 'corrected', ?, 'cli', 'relayed', 'sess-2', '違う', '正しくは C', 'new_challenge', 2)`, []any{at, at}},
			{`UPDATE hold SET stop_kind = 'verify_uncertain', supervisor_state = 'handled', supervisor_findings = '調べたこと', supervisor_recommendation = '推奨', supervisor_action_id = 1,
			  deferred_cycle_id = 1, deferred_count = 2 WHERE id = 1`, nil},
			{`UPDATE challenge SET reconcile_supervisor_action_id = 1 WHERE id = 1`, nil},
			{`UPDATE task SET verify_not_met_streak = 2 WHERE id = 1`, nil},
			{`UPDATE contract_run SET upstream_unreadable_rounds = 3 WHERE id = 1`, nil},
			{`UPDATE contract_run SET flow = 'ticket' WHERE id = 1`, nil},
			{`UPDATE contract_run SET quality_gate = '{"attempt":1,"base":"main","commands":[{"argv":["make","gate-pr"],"exit_code":0,"status":"pass"}],"commit_sha":"abc123","result":"pass"}' WHERE id = 1`, nil},
			{`UPDATE contract_run SET linux_ci = '{"attempt":1,"commit_sha":"abc123","conclusion":"success","detail":"d","needed":true,"outcome":"passed","run_url":"https://github.com/o/r/actions/runs/1","workflow":"CI"}' WHERE id = 1`, nil},
			{`UPDATE contract_run SET promotion_gate = '{"attempt":1,"commit_sha":"abc123","detail":"d \"q\"","result":"pass"}', promotion_awaited = 1 WHERE id = 1`, nil},
			{`UPDATE contract_run SET definition_graph = '{"steps":[{"id":"implement","kind":"llm"},{"id":"review","kind":"gate"}],"transitions":[{"from":"implement","outcome":"pass","to":"review"}]}' WHERE id = 1`, nil},
			{`UPDATE contract_run SET definition_source = 'workspace', definition_sha256 = '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef', definition_content_sha256 = 'fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210' WHERE id = 1`, nil},
			{`UPDATE task SET planned_flow = 'ticket-light', flow_reason = '小さな変更なので "quoted"' WHERE id = 1`, nil},
			{`INSERT INTO contract_run_step (contract_run_id, seq, step, kind, attempt, state, outcome, started_at, ended_at, cost_usd, cost_unknown, model, models_used, effort, findings_count)
			  VALUES (1, 1, 'analyze', 'agent', 1, 'finished', 'ok', ?, ?, 1234567, 1, 'm1', '["m1","m2"]', 'medium', 2)`, []any{at, at}},
			{`INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after, run_id)
			  VALUES (?, 'tester', 'cli', 'none', 'challenge', 1, 'create', NULL, '{"title":"c1"}', 1)`, []any{at}},
			{`INSERT INTO occurrence (challenge_id, activity_id, kind, outcome, source, created_at) VALUES (1, 1, 'completion_rejected', 'bad', 'core', ?)`, []any{at}},
			{`INSERT INTO spec_draft (challenge_id, path, repo, reason, state, attempts, created_at, updated_at)
			  VALUES (1, '.flywheel/specs/c-1.md', 'o/r', 'why', 'skipped', 1, ?, ?)`, []any{at, at}},
			{`INSERT INTO benchmark_run (flows, set_name, set_version, repeats, budget_usd, spent_usd, state, stop_reason, heartbeat_at, created_at)
			  VALUES ('["ticket"]', 'default', 'v1', 1, 200000000, 1500000, 'stopped', 'manual', ?, ?)`, []any{at, at}},
			{`INSERT INTO benchmark_trial (benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256,
			  result, reason, cost_usd, duration_ms, rework_count, budget_narrowed, models, efforts, plugin_version, flywheel_version, started_at, ended_at)
			  VALUES (1, 1, 'case-a', 1, 'ticket', 'default', 'v1', 'builtin', '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',
			  'failed', '理由 "quoted"', 1500000, 90000, 1, 1, '{"implement":"m1"}', '{"implement":"high"}', '4.9.0', 'abc123', ?, ?)`, []any{at, at}},
			{`INSERT INTO benchmark_trial_step (benchmark_trial_id, seq, step, kind, attempt, state, outcome, started_at, ended_at, cost_usd, cost_unknown, model, models_used, effort, findings_count)
			  VALUES (1, 1, 'implement', 'llm', 1, 'finished', 'pass', ?, ?, 1500000, 0, 'm1', '["m1"]', 'high', 0)`, []any{at, at}},
		}
		for _, s := range stmts {
			if _, err := tx.Exec(s.q, s.args...); err != nil {
				return fmt.Errorf("%s: %w", s.q, err)
			}
		}
		rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
		if err != nil {
			return err
		}
		var names []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				_ = rows.Close()
				return err
			}
			names = append(names, n)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, n := range names {
			var c int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM "` + n + `"`).Scan(&c); err != nil {
				return err
			}
			if c == 0 {
				return fmt.Errorf("table %s has no rows after FillAllTables; add a row for it", n)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("coretest: FillAllTables: %v", err)
	}
}

// QueryRows はテスト専用に、query の結果の全行を返す（値は database/sql が返す型のまま。NULL は nil）。
func QueryRows(t *testing.T, workspace, query string, args ...any) [][]any {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var out [][]any
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(query, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		cols, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return err
			}
			out = append(out, vals)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("coretest: QueryRows(%q): %v", query, err)
	}
	return out
}

// InsertContractRun は終わっていないタスクの契約の実行（contract_run）を 1 件挿入する（開始の run を終わった run として添える）。
// 契約のコマンドを呼ぶ口（完了から戻す前の読みなど）の CLI のテストが、接続ツールの実行を持つ課題を作るために使う。
func InsertContractRun(t *testing.T, workspace string, challengeID int, connectorID, externalRunID, state string) {
	t.Helper()
	runID := InsertRun(t, workspace, InsertRunInput{
		ChallengeID: challengeID, Kind: "contract", ChallengeVersion: 1, SessionID: "s-" + externalRunID, PID: 1, Host: "h",
		HeartbeatAt: "2026-10-22T00:00:00.000Z", StartedAt: "2026-10-22T00:00:00.000Z", EndedAt: "2026-10-22T00:00:01.000Z",
		Result: "succeeded", BudgetBucket: "delegate",
	})
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, max_budget_usd, started_at, observed_at)
			 VALUES (?, ?, ?, ?, ?, 's', 1000000, '2026-10-22T00:00:00.000Z', '2026-10-22T00:00:00.000Z')`,
			challengeID, connectorID, externalRunID, runID, state)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertContractRun: %v", err)
	}
}

// InsertReflectContractRun は終わっていない反映の依頼（kind が reflect の contract_run。task_id は NULL）を、反映の操作 opID（内部整数 ID）に
// 結び付けて 1 件挿入する。反映の依頼を取り消す口（完了から戻す前の取り消しなど）の CLI のテストが使う。
func InsertReflectContractRun(t *testing.T, workspace string, challengeID int, opID int64, connectorID, externalRunID, state string) {
	t.Helper()
	InsertContractRun(t, workspace, challengeID, connectorID, externalRunID, state)
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE contract_run SET kind = 'reflect', operation_id = ?, task_id = NULL WHERE external_run_id = ?`, opID, externalRunID)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertReflectContractRun: %v", err)
	}
}

// InsertTaskContractRun は終わっていないタスクの契約の実行を、課題 challengeID のタスク taskKey に結び付けて 1 件挿入する
// （統合先を使う課題の、タスクごとの実行。同じ課題でもタスクが違えば、終わっていない実行を複数持てる）。
func InsertTaskContractRun(t *testing.T, workspace string, challengeID int, taskKey, connectorID, externalRunID, state string) {
	t.Helper()
	InsertContractRun(t, workspace, challengeID, connectorID, externalRunID, state)
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE contract_run SET task_id = (SELECT id FROM task WHERE challenge_id = ? AND key = ?) WHERE external_run_id = ?`, challengeID, taskKey, externalRunID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fmt.Errorf("no contract run %s", externalRunID)
		}
		return nil
	}); err != nil {
		t.Fatalf("coretest: InsertTaskContractRun: %v", err)
	}
}

// TaskAdditionRow は InsertTaskAddition の入力（足す依頼 1 行）。0・空の欄は NULL（State は空なら pending、Origin は空なら expand）。
type TaskAdditionRow struct {
	ChallengeID      int
	Origin           string
	OriginTaskID     int
	State            string
	Spec             string
	TotalAfterMicros int64
	LimitMicros      int64
	HoldID           int64
	// DecidedAt は閉じた日時。空なら NULL。
	DecidedAt string
}

// InsertTaskAddition はテスト専用のフィクスチャとして、足す依頼（task_addition）を 1 行直接置き、内部整数 ID を返す
// （後続のタスクが、前段の成果〔足す依頼を作る処理〕が無くても、足す依頼を置いて確かめるための道具。作業ログは残さない）。
func InsertTaskAddition(t *testing.T, workspace string, r TaskAdditionRow) int64 {
	t.Helper()
	if r.Origin == "" {
		r.Origin = "expand"
	}
	if r.State == "" {
		r.State = "pending"
	}
	nullInt := func(n int64) any {
		if n == 0 {
			return nil
		}
		return n
	}
	nullStr := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	const at = "2026-11-22T00:00:00.000Z"
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO task_addition (challenge_id, origin, origin_task_id, state, spec, total_after_micros, limit_micros, hold_id, created_at, decided_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ChallengeID, r.Origin, nullInt(int64(r.OriginTaskID)), r.State, nullStr(r.Spec), nullInt(r.TotalAfterMicros), nullInt(r.LimitMicros), nullInt(r.HoldID), at, nullStr(r.DecidedAt))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertTaskAddition: %v", err)
	}
	return id
}

// InsertTaskAdditionHold はテスト専用のフィクスチャとして、足す依頼 additionID から立つ未回答の保留（理由 reason。
// `task_add_over_limit`・`task_add_question` を想定するが、値は検査しない）を 1 件置き、足す依頼の hold_id をその保留に結び付け、
// 保留の内部整数 ID を返す。optionsJSON が空でなければ選択肢つきの問い（回答に選択肢の識別を要する）にする。
// 保留の遷移・回答は本番の処理（T11・T12）が行うので、課題の状態は変えない。
func InsertTaskAdditionHold(t *testing.T, workspace string, additionID int64, reason, question, fromStatus, optionsJSON string) int64 {
	t.Helper()
	const at = "2026-11-22T00:00:00.000Z"
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var holdID int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		var cid int64
		if err := tx.QueryRow(`SELECT challenge_id FROM task_addition WHERE id = ?`, additionID).Scan(&cid); err != nil {
			return err
		}
		var options any
		required := 0
		if optionsJSON != "" {
			options, required = optionsJSON, 1
		}
		res, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, reason, options, option_required) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			cid, question, fromStatus, at, reason, options, required)
		if err != nil {
			return err
		}
		if holdID, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE task_addition SET hold_id = ? WHERE id = ?`, holdID, additionID)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertTaskAdditionHold: %v", err)
	}
	return holdID
}

// SetChallengeBudgetLimit はテスト専用のフィクスチャとして、課題の上限（USD の 100 万分の 1）と理由を直接書く（理由が空なら NULL）。
func SetChallengeBudgetLimit(t *testing.T, workspace string, challengeID int, limitMicros int64, reason string) {
	t.Helper()
	var reasonCol any
	if reason != "" {
		reasonCol = reason
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET budget_limit_micros = ?, budget_limit_reason = ? WHERE id = ?`, limitMicros, reasonCol, challengeID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetChallengeBudgetLimit: %v", err)
	}
}

// SetTaskExpandAfter はテスト専用のフィクスチャとして、タスクの「続きを決めるタスク」の印（expand_after）を直接書く。
func SetTaskExpandAfter(t *testing.T, workspace string, taskID int, expandAfter bool) {
	t.Helper()
	v := 0
	if expandAfter {
		v = 1
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE task SET expand_after = ? WHERE id = ?`, v, taskID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetTaskExpandAfter: %v", err)
	}
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// InsertSupervisorHold はテスト専用のフィクスチャとして、止まり方（stopKind）とスーパーバイザーの状態（state）を持つ
// 未回答の保留を 1 件挿入する。stopKind・state・findings・recommendation は、空なら NULL（止まり方を渡さずに作った保留）。
// 作った保留の ID（hold.id）を返す。
func InsertSupervisorHold(t *testing.T, workspace string, challengeID int, question, fromStatus, raisedAt, stopKind, state, findings, recommendation string) int64 {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, stop_kind, supervisor_state, supervisor_findings, supervisor_recommendation) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			challengeID, question, fromStatus, raisedAt, nullIfEmpty(stopKind), nullIfEmpty(state), nullIfEmpty(findings), nullIfEmpty(recommendation))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertSupervisorHold: %v", err)
	}
	return id
}

// InsertSupervisorActionWithQuestions は InsertSupervisorAction と同じ行に、答えた子の問い（questions の列。JSON）を持たせて挿入する
// （子の問いに答えた手 answer の記録。basis は問いごとの根拠ではなく対処の記録の根拠の列で、空の配列）。
func InsertSupervisorActionWithQuestions(t *testing.T, workspace string, cycleID int64, challengeID int, result, questionsJSON, createdAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at, questions) VALUES (?, ?, 'child_question', 'answer', '', '', '[]', ?, ?, ?)`,
			cycleID, challengeID, result, createdAt, questionsJSON)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertSupervisorActionWithQuestions: %v", err)
	}
}

// SeedProvisionalDecision はテスト専用のフィクスチャとして、SV の仮決めを 1 件、対処の記録（手 answer・結果 executed）とともに挿入し、
// 仮決めの表示用の ID（"PD-<n>"）を返す。kind は answer・proceed・split_followup・replan。answer 以外は question_index を持たない。
// 記録の経路そのもの（core が書く行）は core の試験で確かめる。ここは CLI・サーバーの試験の種まきだけに使う。
func SeedProvisionalDecision(t *testing.T, workspace string, cycleID int64, challengeID int, kind, questionsJSON, decision, createdAt string) string {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var pd int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at) VALUES (?, ?, 'child_question', 'answer', '', '', '[]', 'executed', ?)`,
			cycleID, challengeID, createdAt)
		if err != nil {
			return err
		}
		actionID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		var idx any
		if kind == "answer" {
			idx = 0
		}
		res, err = tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status)
			VALUES (?, ?, ?, ?, ?, ?, '[]', ?, 'pending')`, challengeID, actionID, idx, kind, questionsJSON, decision, createdAt)
		if err != nil {
			return err
		}
		pd, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatalf("coretest: SeedProvisionalDecision: %v", err)
	}
	return fmt.Sprintf("PD-%d", pd)
}

// InsertSupervisorAction はテスト専用のフィクスチャとして、対処の記録を 1 件挿入する（cycleID は InsertCycle が返した内部整数 ID。
// hand が空なら NULL〔判断できなかった〕）。根拠は空の配列。
func InsertSupervisorAction(t *testing.T, workspace string, cycleID int64, challengeID int, stopKind, hand, result, findings, createdAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at) VALUES (?, ?, ?, ?, ?, '', '[]', ?, ?)`,
			cycleID, challengeID, stopKind, nullIfEmpty(hand), findings, result, createdAt)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertSupervisorAction: %v", err)
	}
}

// ResolveRequirement は要求の記録 id に解決の日時を直接書く（解決済みの要求のフィクスチャ）。
func ResolveRequirement(t *testing.T, workspace string, id int, at string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE requirement SET resolved_at = ? WHERE id = ?`, at, id)
		return err
	}); err != nil {
		t.Fatalf("coretest: resolve requirement: %v", err)
	}
}

// ChallengeOrigin は課題 id の出どころ（challenge.origin。公開の読み取りが無い列）を返す。
func ChallengeOrigin(t *testing.T, workspace string, id int) string {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var origin string
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT origin FROM challenge WHERE id = ?`, id).Scan(&origin)
	}); err != nil {
		t.Fatalf("coretest: challenge origin: %v", err)
	}
	return origin
}

// InsertSliceSplitHold はテスト専用のフィクスチャとして、課題 challengeID（内部整数 ID）を、区切り 2 つ（2 は 1 の後）の分ける案の
// 分けるかの保留で待つ取り込んだ課題にする: 取り込み元の対応（externalKey）・優先度 P1・選択肢 split と single の保留・
// 状態 awaiting_owner の区切りを分ける記録。保留はこの関数が作る。証跡のファイルは作らない。
func InsertSliceSplitHold(t *testing.T, workspace string, challengeID int, externalKey string) {
	t.Helper()
	const at = "2026-11-28T00:00:00.000Z"
	InsertSourceBinding(t, workspace, challengeID, "src", externalKey, "https://github.com/o/app/issues/1", "fp", "open", "in_policy", at)
	InsertHoldWithOptions(t, workspace, challengeID, "分けますか", "classified", at,
		`[{"id":"split","label":"この案で分ける","description":""},{"id":"single","label":"分けずに 1 つの課題で進める","description":""}]`, "")
	Exec(t, workspace, `UPDATE challenge SET status = 'awaiting_human', priority = 'P1', origin = 'ingest' WHERE id = ?`, challengeID)
	proposal := `{"reason":"r","slices":[` +
		`{"title":"区切り A","headline":"h","context":"c","summary":"s","scope":"sc","repo":"app","depends_on":[]},` +
		`{"title":"区切り B","headline":"h","context":"c","summary":"s","scope":"sc","repo":"app","depends_on":[1]}],"evidence":[]}`
	Exec(t, workspace, `INSERT INTO slice_split (challenge_id, state, classify_reason, proposal, evidence_path, hold_id, created_at, updated_at)
		SELECT ?, 'awaiting_owner', 'r', ?, ?, MAX(id), ?, ? FROM hold WHERE challenge_id = ?`,
		challengeID, proposal, fmt.Sprintf(".flywheel/requirements/split-C-%d.md", challengeID), at, at, challengeID)
}

// CloseOperation はテスト専用のフィクスチャとして、opID（内部整数 ID）の不可逆操作を理由 reason で閉じた状態にする。
func CloseOperation(t *testing.T, workspace string, opID int64, reason, closedAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE operation SET state = 'closed', closed_reason = ?, closed_at = ? WHERE id = ?`, reason, closedAt, opID)
		return err
	}); err != nil {
		t.Fatalf("coretest: CloseOperation: %v", err)
	}
}

// InsertBenchmarkFlowRun はテスト専用のフィクスチャとして、題材の組 set のベンチマークの実行（状態 state。finished か running）を 1 件と、
// フロー flow の通過した試行 passed 件・未通過の試行 failed 件（どれも 1 件あたり費用 2 USD・時間 60 秒・定義のハッシュ sha）を置き、実行の識別の番号を返す。
func InsertBenchmarkFlowRun(t *testing.T, workspace, set, state, flow, sha string, passed, failed int) int64 {
	t.Helper()
	const at = "2026-12-11T03:00:00.000Z"
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO benchmark_run (flows, set_name, set_version, repeats, budget_usd, state, heartbeat_at, created_at)
			VALUES (?, ?, 'v1', 1, 200000000, ?, ?, ?)`, `["`+flow+`"]`, set, state, at, at)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for i := 0; i < passed+failed; i++ {
			result := "passed"
			if i >= passed {
				result = "failed"
			}
			if _, err := tx.Exec(`INSERT INTO benchmark_trial (benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256,
				result, cost_usd, duration_ms, rework_count, models, efforts)
				VALUES (?, ?, ?, 1, ?, ?, 'v1', 'builtin', ?, ?, 2000000, 60000, 0, '{}', '{}')`, id, i+1, fmt.Sprintf("case-%d", i), flow, set, sha, result); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("coretest: InsertBenchmarkFlowRun: %v", err)
	}
	return id
}

// BenchmarkTrialFixture は InsertBenchmarkRun が置く試行 1 つ（コンテナの実行環境なしで成績の読み取りを試すための記録）。
// Result が空なら結果なし。CostUSDMicros・DurationMS・ReworkCount が負なら記録なし（NULL）。
type BenchmarkTrialFixture struct {
	CaseID         string
	Repeat         int
	Flow           string
	Result         string
	CostUSDMicros  int64
	DurationMS     int64
	ReworkCount    int64
	DefinitionHash string
}

// InsertBenchmarkRun はテスト専用のフィクスチャとして、ベンチマークの実行 1 つと試行を挿入し、実行の識別（BM-<n>）を返す。
// state は stored の状態（finished など）。heartbeat は挿入した時刻なので、running は読む側で中断にならない。
func InsertBenchmarkRun(t *testing.T, workspace string, flows []string, setName, setVersion, state string, trials []BenchmarkTrialFixture) string {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	flowsJSON, err := json.Marshal(flows)
	if err != nil {
		t.Fatal(err)
	}
	nullable := func(v int64) any {
		if v < 0 {
			return nil
		}
		return v
	}
	var id int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO benchmark_run (flows, set_name, set_version, repeats, budget_usd, spent_usd, state, stop_reason, heartbeat_at, created_at)
			VALUES (?, ?, ?, 1, 100000000, 0, ?, NULL, ?, ?)`, string(flowsJSON), setName, setVersion, state, at, at)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for i, tr := range trials {
			hash := tr.DefinitionHash
			if hash == "" {
				hash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
			}
			var result any
			if tr.Result != "" {
				result = tr.Result
			}
			if _, err := tx.Exec(`INSERT INTO benchmark_trial (benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256,
				result, reason, cost_usd, duration_ms, rework_count, budget_narrowed, models, efforts, plugin_version, flywheel_version, started_at, ended_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, 'builtin', ?, ?, NULL, ?, ?, ?, 0, '{"implement":"m1"}', '{"implement":"high"}', '4.9.0', 'abc123', ?, ?)`,
				id, i+1, tr.CaseID, tr.Repeat, tr.Flow, setName, setVersion, hash, result,
				nullable(tr.CostUSDMicros), nullable(tr.DurationMS), nullable(tr.ReworkCount), at, at); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("coretest: InsertBenchmarkRun: %v", err)
	}
	return fmt.Sprintf("BM-%d", id)
}

// InsertPlanAwaitingApproval はテスト専用のフィクスチャとして、課題（内部整数 ID）に計画の版 1（body・spec）だけを挿入し、
// 課題を計画の承認待ちにする（承認の行は作らない。承認待ちの課題を横断のあなた待ちの API で読むテストが使う）。
func InsertPlanAwaitingApproval(t *testing.T, workspace string, challengeID int, body, spec string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, 1, ?, ?, ?)`,
			challengeID, body, "2026-09-25T00:00:00.000Z", spec); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE challenge SET status = 'awaiting_plan_approval', version = version + 1 WHERE id = ?`, challengeID)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertPlanAwaitingApproval(%d): %v", challengeID, err)
	}
}

// SetProvisionalReviewClass はテスト専用のフィクスチャとして、仮決め pdID（"PD-<n>"）の区分（review・record_only）と、行ごとの表示の値
// （要約・理由・ほかの案の JSON。空文字は NULL）を書き換える。CLI・サーバーの試験が、区分ごとの一覧と件数を作るために使う
// （記録の経路そのもの〔区分を決める規則〕は core の試験で確かめる）。
func SetProvisionalReviewClass(t *testing.T, workspace, pdID, class, summary, reason, alternativesJSON string) {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimPrefix(pdID, "PD-"))
	if err != nil {
		t.Fatalf("coretest: SetProvisionalReviewClass(%q): %v", pdID, err)
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE provisional_decision SET review_class = ?, summary = ?, reason = ?, alternatives = ? WHERE id = ?`,
			class, nullIfEmpty(summary), nullIfEmpty(reason), nullIfEmpty(alternativesJSON), n)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetProvisionalReviewClass(%s): %v", pdID, err)
	}
}

// SetHoldExplanation はテスト専用のフィクスチャとして、課題 challengeID の保留の説明（hold.explanation の JSON）を書き込む。
func SetHoldExplanation(t *testing.T, workspace string, challengeID int, explanationJSON string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE hold SET explanation = ? WHERE challenge_id = ?`, explanationJSON, challengeID)
		return err
	}); err != nil {
		t.Fatalf("coretest: SetHoldExplanation: %v", err)
	}
}

// InsertOperationQuestion はテスト専用のフィクスチャとして、課題 challengeID（既に作ってある）を完了にし、承認済みの反映の操作 1 件
// （操作の番号は返す）と、その上げる依頼の契約の実行・回答待ちの操作の問い 1 件（reason・optionsJSON〔空なら 直す・やり直す・やめる〕）を挿入する。
func InsertOperationQuestion(t *testing.T, workspace string, challengeID int, reason, optionsJSON string) (operationID string) {
	t.Helper()
	const at = "2026-12-01T00:00:00.000Z"
	if optionsJSON == "" {
		optionsJSON = `[{"id":"fix","label":"直す","effect":"落ちた検査を直してから上げ直す"},{"id":"rerun","label":"やり直す","effect":"直さずにもう一度検査する"},{"id":"abort","label":"やめる","effect":"main に入れるのを中止する"}]`
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var opID int64
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE challenge SET status = 'done' WHERE id = ?`, challengeID); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at) VALUES (?, 'release', 'release', 'o/r#2', 'approved', 2, ?)`, challengeID, at)
		if err != nil {
			return err
		}
		if opID, err = res.LastInsertId(); err != nil {
			return err
		}
		cyc, err := tx.Exec(`INSERT INTO cycle (trigger, started_at, budget_usd, spent_usd) VALUES ('manual', ?, 100000000, 0)`, at)
		if err != nil {
			return err
		}
		cycID, err := cyc.LastInsertId()
		if err != nil {
			return err
		}
		run, err := tx.Exec(`INSERT INTO run (cycle_id, kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
			VALUES (?, 'delegation', ?, 1, 's1', 1, 'testhost', ?, ?, ?, 'succeeded', 50000000, 'impl')`, cycID, challengeID, at, at, at)
		if err != nil {
			return err
		}
		runID, err := run.LastInsertId()
		if err != nil {
			return err
		}
		cr, err := tx.Exec(`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at) VALUES (?, 'tool', 'ext-1', ?, 'waiting', 's', 0, 5000000, ?, ?)`, challengeID, runID, at, at)
		if err != nil {
			return err
		}
		crID, err := cr.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at) VALUES (?, ?, ?, ?, ?)`, opID, crID, reason, optionsJSON, at)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertOperationQuestion: %v", err)
	}
	return fmt.Sprintf("OP-%d", opID)
}

// InsertInstructionRecord は instruction_record の行（target は planner か chat、kind は flywheel か user_document）を直接挿入する。
// 変更の一覧を読む口の試験で、記録の時刻を決めて並べるために使う。path は flywheel の分では空にする。
func InsertInstructionRecord(t *testing.T, workspace, target, kind, path, sha, recordedAt string) {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	var pathCol any
	if path != "" {
		pathCol = path
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO instruction_record (target, kind, path, content_sha256, recorded_at) VALUES (?, ?, ?, ?, ?)`,
			target, kind, pathCol, sha, recordedAt)
		return err
	}); err != nil {
		t.Fatalf("coretest: InsertInstructionRecord(%s/%s): %v", target, kind, err)
	}
}
