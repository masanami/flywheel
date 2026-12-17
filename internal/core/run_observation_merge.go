package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// runLastIDExpr・runLastStartedExpr は、run の行が表す最後の契約のコマンドの ID と始まり（SQL の式）。束の行（変化の無い確認を
// 寄せた行）は最後に寄せた確認のもの、それ以外の行（寄せていない行を含む）は行自身の id・started_at。
// 差し戻しの指摘や添え書きを渡し済みかの判定と、実装枠の打ち切りの判定が、寄せた後も寄せない場合と同じ答えになるよう、
// 「最後の契約のコマンド」を読む所はこの式を使う。
const (
	runLastIDExpr      = `COALESCE(observation_last_run_id, id)`
	runLastStartedExpr = `COALESCE(observation_last_started_at, started_at)`
)

// runReferenceColumns は、run の ID を指す列（テーブル, 列）の全部。run への外部キーを持つ列と、外部キーの無い
// challenge.reconcile_fetch_run_id。これらのどれかが指す行は、束の行へ寄せて消さない（run_observation_merge_test.go が、
// 実物のスキーマの外部キーとこの一覧が食い違わないことを確かめる）。
var runReferenceColumns = [][2]string{
	{"hold", "run_id"},
	{"activity", "run_id"},
	{"slot", "run_id"},
	{"run_artifact", "run_id"},
	{"supervisor_action", "run_id"},
	{"contract_run", "start_run_id"},
	{"run", "resumed_from_run_id"},
	{"occurrence", "cause_run_id"},
	{"occurrence", "run_id"},
	{"occurrence", "classified_run_id"},
	{"challenge", "reconcile_fetch_run_id"},
}

// runReferencedSQL は、run の ID（? 1 つ）が他の記録から指されているかを返す SQL（真なら 1 行を返す）。
func runReferencedSQL() string {
	parts := make([]string, 0, len(runReferenceColumns))
	for _, c := range runReferenceColumns {
		parts = append(parts, "EXISTS (SELECT 1 FROM "+c[0]+" WHERE "+c[1]+" = ?)")
	}
	return "SELECT " + strings.Join(parts, " OR ")
}

// mergeObservationRun は、変化の無かった状態確認の run（runID。確認に続く扱いが済んだ後）を、同じ契約の実行の直前の記録が
// 変化の無い確認の束の行（印つきで cost_source が同じ）なら、その行へ寄せて自分の行を消す（件数・最後の確認の ID・始まり・終わりの更新と
// 削除は 1 つのトランザクション）。ほかの記録が runID を指しているとき・寄せる先が無いときは何もしない（行は残り、件数 1 の
// 束の行として次の確認の寄せる先になる）。寄せたときは、寄せた先の run の ID を返す（寄せなかったときは 0）。
func (s *Store) mergeObservationRun(ctx context.Context, runID int64) (into int64, err error) {
	if runID == 0 {
		return 0, nil
	}
	// 続く扱いが済んだ後の書き込みなので、呼び出し元の ctx の取り消しで途中にしない（取り消されていても行を整える）。
	wctx := context.WithoutCancel(ctx)
	err = s.db.Write(wctx, func(tx *sql.Tx) error {
		into = 0
		var marked bool
		var contractRunID, lastRunID sql.NullInt64
		var count int64
		var costSource, endedAt, lastStartedAt sql.NullString
		var startedAt string
		err := tx.QueryRowContext(wctx, `SELECT observation_unchanged, contract_run_id, cost_source, ended_at, started_at,
			observation_count, observation_last_run_id, observation_last_started_at FROM run WHERE id = ?`, runID).
			Scan(&marked, &contractRunID, &costSource, &endedAt, &startedAt, &count, &lastRunID, &lastStartedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !marked || !contractRunID.Valid || !endedAt.Valid {
			return nil
		}
		var prevID, prevCount int64
		var prevMarked bool
		var prevCost sql.NullString
		err = tx.QueryRowContext(wctx, `SELECT id, observation_unchanged, cost_source, observation_count FROM run
			WHERE contract_run_id = ? AND id < ? ORDER BY id DESC LIMIT 1`, contractRunID.Int64, runID).
			Scan(&prevID, &prevMarked, &prevCost, &prevCount)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !prevMarked || prevCost.Valid != costSource.Valid || prevCost.String != costSource.String {
			return nil
		}
		args := make([]any, len(runReferenceColumns))
		for i := range args {
			args[i] = runID
		}
		var referenced bool
		if err := tx.QueryRowContext(wctx, runReferencedSQL(), args...).Scan(&referenced); err != nil {
			return err
		}
		if referenced {
			return nil
		}
		last, lastAt := runID, startedAt
		if lastRunID.Valid {
			last = lastRunID.Int64
		}
		if lastStartedAt.Valid {
			lastAt = lastStartedAt.String
		}
		if _, err := tx.ExecContext(wctx, `UPDATE run SET observation_count = ?, observation_last_run_id = ?,
			observation_last_started_at = ?, ended_at = ? WHERE id = ?`,
			max(prevCount, 1)+max(count, 1), last, lastAt, endedAt.String, prevID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(wctx, `DELETE FROM run WHERE id = ?`, runID); err != nil {
			return err
		}
		into = prevID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return into, nil
}

// settleObservation は、確認の後始末（続く扱いが済んだ後）として、確認の run（runID。0 は寄せる対象が無い）を束の行へ寄せる。
// 寄せる書き込みが失敗しても、確認の結果は変えない（行は件数 1 の束の行として残る）。報告の run の ID が消した行を指すときは、
// 寄せた先の ID に差し替える。
func (s *Store) settleObservation(ctx context.Context, runID int64, rep *ContractRunReport) {
	if runID == 0 {
		return
	}
	into, err := s.mergeObservationRun(ctx, runID)
	if err != nil || into == 0 || rep == nil {
		return
	}
	if rep.RunID == formatRunID(runID) {
		rep.RunID = formatRunID(into)
	}
}
