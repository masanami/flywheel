package core

// このファイルは、すべての側で共有する費用の上限の評価と、止まりの印（周の行の halt_reason・halted_at）を持つ
// （docs/features/core-redesign.md §費用・利用上限・同時に走らせる数）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// cycleBudgetError は、周 cycleID の起動がサイクルの費用の上限を超えること（ErrBudgetExceeded でもある）。課題の枠の不足と違い、
// その周に止まりの印を書く（writeLaunch）。
type cycleBudgetError struct{ cycleID int64 }

func (e *cycleBudgetError) Error() string { return ErrBudgetExceeded.Error() + " (cycle budget)" }

func (e *cycleBudgetError) Unwrap() error { return ErrBudgetExceeded }

// errHaltedByOtherSideBudget・errHaltedByOtherSideRateLimit は、ほかの側の止まりの印で起動しないこと。
// 自分は上限に当たっていないので、自分の周には印を書かない（書くと、印がすべての側の間で引き継がれ続ける）。
var (
	errHaltedByOtherSideBudget    = fmt.Errorf("%w (the other side halted)", ErrBudgetExceeded)
	errHaltedByOtherSideRateLimit = errors.New("core: the other side of the cycle hit the usage limit")
	errRetroBudgetYield           = fmt.Errorf("%w (cycle budget; the retro side does not halt the others)", ErrBudgetExceeded)
)

// errParallelRunsFull は、run を記録する書き込みの中で、同時に走らせる数が達していたこと（スロットの割り当ての中の内部の印）。
var errParallelRunsFull = errors.New("core: the maximum number of parallel runs is reached")

// cycleRefusal は、周の理由（サイクルの費用の上限・ほかの側の利用上限）で起動しなかったエラーを、not_started の理由にする。
func cycleRefusal(err error) (NotStartedReason, bool) {
	switch {
	case errors.Is(err, errHaltedByOtherSideRateLimit):
		return NotStartedRateLimited, true
	case errors.Is(err, ErrBudgetExceeded):
		return NotStartedCycleBudget, true
	}
	return "", false
}

// openSideCycleCond は周（別名 c）が、すべての側で共有する費用の合計に入る周（開いている、側を持つ周）である条件。
const openSideCycleCond = `c.ended_at IS NULL AND c.side IS NOT NULL`

// otherSideSinceCond は周（別名 o）が、周（別名 c）のほかの側の、c の開始以後の止まりの印を持ちうる行である条件。
const otherSideSinceCond = `o.side <> c.side AND o.halted_at >= c.started_at`

// sharedUsageTx は開いているすべての側の周の、使った額（終わった run の費用）と予約額（終わっていない run の上限）の合計を返す。
func sharedUsageTx(ctx context.Context, tx *sql.Tx) (spent, reserved int64, err error) {
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(CASE WHEN r.ended_at IS NULL THEN 0 ELSE r.cost_usd END), 0),
		        COALESCE(SUM(CASE WHEN r.ended_at IS NULL THEN r.max_budget_usd ELSE 0 END), 0)
		   FROM run r JOIN cycle c ON c.id = r.cycle_id
		  WHERE `+openSideCycleCond).Scan(&spent, &reserved)
	return spent, reserved, err
}

// sharedHaltTx はいま効いている止まりの印の理由を返す（無ければ空）。開いている周それぞれについて、自分の行の印と、
// その周の起動を止める印（otherSideHaltTx と同じ範囲）を集め、halted_at が最も新しいものを選ぶ。
func sharedHaltTx(ctx context.Context, tx *sql.Tx) (CycleEndReason, error) {
	var reason string
	err := tx.QueryRowContext(ctx,
		`SELECT o.halt_reason FROM cycle c JOIN cycle o ON o.id = c.id OR (`+otherSideSinceCond+`)
		  WHERE `+openSideCycleCond+` AND o.halt_reason IS NOT NULL
		  ORDER BY o.halted_at DESC, o.id DESC LIMIT 1`).Scan(&reason)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return CycleEndReason(reason), err
}

// evalCycleBudgetTx は、周 cyid（内部整数 ID）に評価額 maxBudgetMicros（USD の 100 万分の 1）の run を起動できるかを、
// tx の中で評価する。run の記録を足すトランザクションと checkCycleBudget（読み取り）が共有する唯一の実装。
//
//   - 周が存在しない・既に終了していれば ErrValidation
//   - ほかの側の、この周の開始以後の止まりの印があれば、印の理由のエラー
//   - 「使った額 ＋ 予約額 ＋ 評価額 ＞ 上限額」なら（上限額は、この書き込みの中で読み直した宣言の cycle_budget_usd。読めなければ最後に読めた額で、
//     周の記録の額が違えば同じ書き込みで合わせる。docs/features/settings-apply-to-running-cycle.md） *cycleBudgetError（等号は起動してよい）。使った額と予約額は、
//     側を持つ周では開いているすべての側の周の合計、側を分けない周（個別の操作）ではその周の分
func (s *Store) evalCycleBudgetTx(ctx context.Context, tx *sql.Tx, cyid, maxBudgetMicros int64) error {
	return s.evalCycleBudget(ctx, tx, cyid, maxBudgetMicros, true)
}

// evalCycleBudget は evalCycleBudgetTx の本体。syncRecord が偽（事前検査）なら、周の記録の額を書かない（読み取りだけ）。
func (s *Store) evalCycleBudget(ctx context.Context, tx *sql.Tx, cyid, maxBudgetMicros int64, syncRecord bool) error {
	cyc, err := loadCycleByID(ctx, tx, cyid)
	if err != nil {
		return err
	}
	if cyc == nil || cyc.EndedAt != nil {
		return ErrValidation
	}
	halt, err := otherSideHaltTx(ctx, tx, cyid)
	if err != nil {
		return err
	}
	switch halt {
	case CycleEndBudget:
		return errHaltedByOtherSideBudget
	case CycleEndRateLimited:
		return errHaltedByOtherSideRateLimit
	}
	// 自分の周に上限到達の印が付いた後は、上限を上げてもその周は新しい起動をしない（次のサイクルから新しい額で判定する）。
	var own sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT halt_reason FROM cycle WHERE id = ?`, cyid).Scan(&own); err != nil {
		return err
	}
	if own.String == string(CycleEndBudget) {
		// 印の時刻を進めるため、自分の上限に当たったときと同じ扱い（writeLaunch が印を書き直す）。
		return &cycleBudgetError{cycleID: cyid}
	}
	var used int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(CASE WHEN r.ended_at IS NULL THEN r.max_budget_usd ELSE r.cost_usd END), 0)
		   FROM run r JOIN cycle c ON c.id = r.cycle_id
		  WHERE c.id = ?1
		     OR (`+openSideCycleCond+` AND (SELECT side FROM cycle WHERE id = ?1) IS NOT NULL)`,
		cyid).Scan(&used); err != nil {
		return err
	}
	var retro, yields bool
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(side, '') = ?2, COALESCE(side, '') = ?2 AND `+notIndividualOpFilter+` FROM cycle WHERE id = ?1`,
		cyid, string(CycleSideRetro)).Scan(&retro, &yields); err != nil {
		return err
	}
	// 振り返りの側のサイクルは上限の際で引く: 呼んだ後にも判断点 1 回の上限額の余りが残るときだけ起動する。個別の
	// learn・improve は人が指定した操作なので、余りは求めない。どちらも、足りなくても止まりの印を書かない
	// （ほかの側の起動を止めない）。
	need := maxBudgetMicros
	if yields {
		need *= 2
	}
	// 比べる額は、この書き込みの中で読み直した宣言の額（読めなければ最後に読めた額。まだ 1 度も読めていなければ周の記録の額）。
	// 周の記録の額が違えば、断るときも含めて同じ書き込みで合わせる（終わりの文の「消費/上限」が、判定と同じ額になる）。
	// 費用の判定より前に書いてよいのは、この額だけ。
	limit := usdToMicros(s.currentCycleBudgetUSD(microsToUSD(cyc.BudgetUSD)))
	if syncRecord && limit != cyc.BudgetUSD {
		if _, err := tx.ExecContext(ctx, `UPDATE cycle SET budget_usd = ?1 WHERE id = ?2`, limit, cyid); err != nil {
			return err
		}
	}
	if used+need <= limit {
		return nil
	}
	if retro {
		return errRetroBudgetYield
	}
	return &cycleBudgetError{cycleID: cyid}
}

// otherSideHaltTx は、周 cyid の開始以後に書かれた、ほかの側の止まりの印の理由を返す（複数あれば最も新しいもの。
// 無ければ空）。印を書いた周が開いているか終わったかは問わない。側を分けない周は常に空。
func otherSideHaltTx(ctx context.Context, tx *sql.Tx, cyid int64) (CycleEndReason, error) {
	var reason string
	err := tx.QueryRowContext(ctx,
		`SELECT o.halt_reason FROM cycle c JOIN cycle o ON `+otherSideSinceCond+`
		  WHERE c.id = ? AND o.halt_reason IS NOT NULL
		  ORDER BY o.halted_at DESC, o.id DESC LIMIT 1`, cyid).Scan(&reason)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return CycleEndReason(reason), err
}

// haltCycleTx は周 cyid の行に止まりの印を書く（側を分けない周には書かない）。時刻は当たるたびに進める（最初の時刻を残すと、
// その後に始まったほかの側が、後の当たりで止まらない）。理由は利用上限を残す（終わった理由の優先順と同じ）。
func (s *Store) haltCycleTx(ctx context.Context, tx *sql.Tx, cyid int64, reason CycleEndReason) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE cycle SET halt_reason = CASE WHEN halt_reason = ?4 THEN halt_reason ELSE ?1 END, halted_at = ?2
		  WHERE id = ?3 AND side IS NOT NULL`,
		string(reason), formatTimestamp(s.currentTime()), cyid, string(CycleEndRateLimited))
	return err
}

// writeLaunch は起動の書き込み fn を 1 つのトランザクションで行う。fn が自分の周の費用の上限で断ったら、同じ書き込みで
// 止まりの印をコミットしてから、その拒否を返す（別の書き込みにすると、ほかの側がその間に起動できる）。
// fn は、費用の評価より前に何も書かないこと（拒否でもコミットするため）。印を書けなければ、拒否ではなくそのエラーを返す
// （拒否にすると、呼び出し元が起動しなかった理由に変えて、失敗が消える）。
func (s *Store) writeLaunch(ctx context.Context, fn func(tx *sql.Tx) error) error {
	var refused error
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		err := fn(tx)
		var over *cycleBudgetError
		if errors.As(err, &over) {
			refused = err
			return s.haltCycleTx(ctx, tx, over.cycleID, CycleEndBudget)
		}
		if errors.Is(err, errRetroBudgetYield) {
			// 振り返りの側は止まりの印を書かない。周の記録の額の合わせ（evalCycleBudgetTx）だけを残す。
			refused = err
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	return refused
}

// haltedEndReason は、終わりの段を通した後の終わった理由を返す。回りの後に止まりの印が書かれていれば（終わりの段の起動は
// 印で断られる）、印の理由にする。settled のままだと、自動の続きが印より後の周を始めて起動を続ける。
func (s *Store) haltedEndReason(ctx context.Context, cycleID string, reason CycleEndReason) (CycleEndReason, error) {
	rateLimited, budget, err := s.cycleHalt(ctx, cycleID)
	if err != nil {
		return "", err
	}
	if halted, ok := roundEndReason(false, rateLimited, budget); ok {
		return halted, nil
	}
	return reason, nil
}

// cycleHalt は、周 cycleID を終える理由になる止まりの印（自分の印と、ほかの側の開始以後の印）の有無を返す。
func (s *Store) cycleHalt(ctx context.Context, cycleID string) (rateLimited, budget bool, _ error) {
	cyid, ok := parseCycleID(cycleID)
	if !ok {
		return false, false, ErrNotFound
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var own string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(halt_reason, '') FROM cycle WHERE id = ?`, cyid).Scan(&own); err != nil {
			return err
		}
		other, err := otherSideHaltTx(ctx, tx, cyid)
		if err != nil {
			return err
		}
		for _, r := range []CycleEndReason{CycleEndReason(own), other} {
			rateLimited = rateLimited || r == CycleEndRateLimited
			budget = budget || r == CycleEndBudget
		}
		return nil
	})
	return rateLimited, budget, classifyReadWriteErr(err)
}
