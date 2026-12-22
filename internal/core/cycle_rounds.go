package core

// このファイルは、サイクルの回り（進める段を 1 回ずつ通すこと）の繰り返しの制御を持つ（区切り S4a）。
// 回りの中の段は S3d までの 1 回のサイクルと同じ（cycle_run.go の runAdvancePhases）で、ここは、回りの頭の読み直し・
// 回りの終わりの数え（CountRoundWork）・進みの判定・間隔の待ち・歯止め・終わる条件だけを持つ。
//
// 回りごとに作り直すもの: 同じ実行・同じ課題に 1 回だけ触れるための見送り。段の中のそれは、段が呼ばれるたびにストアの状態と
// 段の関数のローカルの値から作り直される（メモリ上に回りをまたいで持つ印は無い）。
// サイクルを通して持つもの: 費用の集計（周の ID で束ねた run の費用。サイクルの費用の上限の評価に入る）と、利用上限の印
// （JudgmentCycle）。ほかの側へ伝える止まりの印は、周の行に持つ（cycle_halt.go）。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"time"
)

// defaultCyclePollInterval は、宣言の cycle_poll_interval_sec が読めないとき（0 以下）に使う間隔。
const defaultCyclePollInterval = time.Duration(defaultCyclePollIntervalSec) * time.Second

// sleepContext は d の間待つ（ctx が取り消されたらその時点で戻り、ctx のエラーを返す）。
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// runRounds は進める段の回りを、終える条件になるまで繰り返す。段ごとの結果を回りをまたいで足し合わせて *phases へ入れる
// （進める段のすべて。skipped の段も含める）。
func (s *Store) runRounds(ctx context.Context, in CycleRunInput, cycleID string, jc *JudgmentCycle, phases *[]CyclePhaseResult, executed *[]ReleaseExecItem, lastScope **cycleScopeSnapshot) (CycleEndReason, error) {
	wait := in.Wait
	if wait == nil {
		wait = s.roundWait
	}
	if wait == nil {
		wait = sleepContext
	}
	interval := time.Duration(in.AgentDecl.CyclePollIntervalSec) * time.Second
	if interval <= 0 {
		interval = defaultCyclePollInterval
	}
	var gov roundGovernor
	baseCtx := ctx
	for round := 1; ; round++ {
		snapshot, err := s.readCycleScope(baseCtx)
		if err != nil {
			return "", err
		}
		*lastScope = snapshot
		ctx = context.WithValue(baseCtx, cycleScopeKey{}, snapshot)
		// 回りの頭で、ストアを読み直す（回りの間に記録された承認・回答・差し戻し・予算の増額・取り込みは、この回りの段が読む）。
		before, err := s.progressFingerprint(ctx)
		if err != nil {
			return "", err
		}
		res, err := s.runAdvancePhases(ctx, in, cycleID, jc, executed)
		if errors.Is(err, errCycleStopRequested) {
			// 段の切れ目で止める指示を読んだ。新しい段へ進まず、通していない段は空の結果で埋めて終える（委譲先の実行は取り消さない）。
			*phases = padAdvancePhases(s.liveInput(in), mergeRoundPhases(*phases, res))
			// 段を 1 つでも通したラウンドは、その結果が phases に入るので rounds に数える。
			if len(res) > 0 {
				if err := s.SetCycleRounds(ctx, cycleID, round); err != nil {
					return "", err
				}
			}
			return CycleEndStopped, nil
		}
		if err != nil {
			return "", err
		}
		*phases = mergeRoundPhases(*phases, res)
		if err := s.SetCycleRounds(ctx, cycleID, round); err != nil {
			return "", err
		}
		// ラウンドの間にできた学べる課題を、このサイクルの終わりまで待たせない（起動の失敗は周を止めない）。
		_ = s.startRetroIfDue(ctx, in, true)
		after, err := s.progressFingerprint(ctx)
		if err != nil {
			return "", err
		}
		progressed := before != after

		// 終わる条件の判定は、足し合わせる前の、この回りの段の結果で行う。
		// 同じ回りで 2 つ以上成り立つときの優先順は error → interrupted → stopped → rate_limited → budget → stalled → settled
		// （error・interrupted は段のエラーとして、この関数の外で決まる）。
		stop, err := s.cycleStopRequested(ctx, cycleID)
		if err != nil {
			return "", err
		}
		// 止まりの印（自分の周と、開始以後のほかの側の周）があれば、この回りで終える。
		haltRate, haltBudget, err := s.cycleHalt(ctx, cycleID)
		if err != nil {
			return "", err
		}
		if reason, ended := roundEndReason(stop, jc.RateLimited() || haltRate, roundHitCycleBudget(res) || haltBudget); ended {
			return reason, nil
		}
		// 数えより先に読む（この後で実行が終わった課題は、数えの「いま始められるもの」に入る）。
		blocked, err := s.planWaitsForExecRun(ctx)
		if err != nil {
			return "", err
		}
		// 数えは、決めるときの値で見る（モードを変えた後の「始められるもの」と、次の回りが合うように）。
		work, err := s.countRoundWork(ctx, s.liveDeclaration(in.AgentDecl), s.liveConnectors(in.ConnDecl), cycleDBIDOf(cycleID))
		if err != nil {
			return "", err
		}
		next, err := s.readCycleScope(baseCtx)
		if err != nil {
			return "", err
		}
		if !maps.Equal(snapshot.ids, next.ids) || (snapshot.ids == nil) != (next.ids == nil) {
			gov.noProgress = 0
			continue
		}
		switch gov.decide(progressed, work, roundWaitsForChecks(res) || blocked) {
		case roundSettled:
			return CycleEndSettled, nil
		case roundStalled:
			return CycleEndStalled, nil
		case roundNext:
			continue // 待たずに次の回りへ
		}
		stopped, err := s.waitBetweenRounds(ctx, cycleID, wait, interval)
		if err != nil {
			return "", err
		}
		if stopped {
			return CycleEndStopped, nil
		}
	}
}

// planWaitsForExecRun は、計画の側の周が、実行の側の実行が終わるのを待つか。実行の側の周が走っていて、分類済の課題に終わっていない
// 実行（作り直しの前の版の実行と、その状態の確認）があるとき、その課題は区切り分け・計画の対象にならない。ここで終えると、
// 実行が終わっても計画の側を始める契機が無い。「作業中の実行」の数えには足さない（その実行は実行の側の分）。
// 実行の側が走っていなければ、実行を読み進める周が無いので待たない。
func (s *Store) planWaitsForExecRun(ctx context.Context) (bool, error) {
	if cycleSideOf(ctx) != CycleSidePlan {
		return false, nil
	}
	var waits bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		locks, err := loadCycleLocks(ctx, tx, []string{cycleExecLockName})
		if err != nil || len(liveLocks(locks, s.currentTime(), s.lockStaleThreshold())) == 0 {
			return err
		}
		challenges, err := loadChallengesByStatusSorted(ctx, tx, StatusClassified)
		if err != nil {
			return err
		}
		for _, ch := range challenges {
			cid, ok := parseChallengeID(ch.ID)
			if !ok || !cycleScopeAllows(ctx, cid) || priorityStopsAuto(ch.Priority) {
				continue
			}
			if waits, err = challengeHasActiveRun(ctx, tx, cid); err != nil || waits {
				return err
			}
		}
		return nil
	})
	return waits, classifyReadWriteErr(err)
}

// roundEndReason は、この回りの終わりで成り立っている理由（止める指示・利用上限・サイクルの費用の上限）から、終える理由を選ぶ。
// 2 つ以上成り立つときは stopped → rate_limited → budget の順（settled・stalled は、数えの後で決まる）。どれも成り立たなければ ended=false。
func roundEndReason(stop, rateLimited, budget bool) (reason CycleEndReason, ended bool) {
	switch {
	case stop:
		return CycleEndStopped, true
	case rateLimited:
		return CycleEndRateLimited, true
	case budget:
		return CycleEndBudget, true
	}
	return "", false
}

// roundAction は、回りの終わりの数えと進みから決まる、次の動き。
type roundAction int

const (
	// roundSettled は、いま始められるものも作業中の実行も無いので、回りの繰り返しを終える（settled）。
	roundSettled roundAction = iota
	// roundStalled は、作業中の実行が無いまま進みの無い回りが続いたので、回りの繰り返しを終える（stalled）。
	roundStalled
	// roundNext は、待たずに次の回りへ進む。
	roundNext
	// roundWait は、間隔の待ちを 1 回置いてから次の回りへ進む。
	roundWait
)

// roundGovernor は、回りの終わりの数えと進みから、次の動きを決める。歯止め（進みの無い回りの連続の数）を持つ。
type roundGovernor struct {
	// noProgress は、作業中の実行が無いまま、いま始められるものがあって進みの無かった回りの連続の数。
	noProgress int
}

// decide は、回りの終わりの数え w と、その回りに進みがあったか（progressed）から、次の動きを返す。
//   - いま始められるもの 0・作業中の実行 0 → roundSettled
//   - いま始められるもの 1 以上・進み有り → roundNext（連続の数は 0 に戻る）
//   - いま始められるもの 0・作業中の実行 1 以上 → roundWait（作業中の実行を読み直すだけの回り。連続の数は 0 に戻る）
//   - いま始められるもの 1 以上・進み無し・作業中の実行 1 以上 → roundWait（連続の数は 0 に戻る）
//   - 作業中の実行が 0 でも、チェック待ちがあれば、作業中の実行が 1 以上のときと同じ
//   - いま始められるもの 1 以上・進み無し・作業中の実行 0 → 連続の数を 1 足し、3 に達したら roundStalled、達しなければ roundWait
//
// checkWait は、この回りの段の結果にチェック待ち（roundWaitsForChecks）があること。チェック待ちは作業中の実行と同じ扱いにする
// （待ち続け、進みの無い回りの連続の数に数えず、settled にも stalled にもしない）。
func (g *roundGovernor) decide(progressed bool, w *RoundWork, checkWait bool) roundAction {
	waiting := w.Active > 0 || checkWait
	switch {
	case w.Startable == 0 && !waiting:
		return roundSettled
	case w.Startable > 0 && progressed:
		g.noProgress = 0
		return roundNext
	case w.Startable == 0 || waiting:
		g.noProgress = 0
		return roundWait
	}
	g.noProgress++
	if g.noProgress >= cycleStalledRounds {
		return roundStalled
	}
	return roundWait
}

// cycleStopPollStep は、間隔の待ちを区切って止める指示を読む長さの上限。
const cycleStopPollStep = 5 * time.Second

// errCycleStopRequested は、段の切れ目で止める指示を読んだことを runAdvancePhases が呼び出し元へ知らせる内部の印。
var errCycleStopRequested = errors.New("core: stop requested")

// cycleStopRequested は、サイクルの記録に止める指示（stop_requested_at）が入っているかを読む。
func (s *Store) cycleStopRequested(ctx context.Context, cycleID string) (bool, error) {
	id, ok := parseCycleID(cycleID)
	if !ok {
		return false, ErrNotFound
	}
	var requested bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT stop_requested_at IS NOT NULL FROM cycle WHERE id = ?`, id).Scan(&requested)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err = classifyReadWriteErr(err); err != nil {
		return false, err
	}
	return requested, nil
}

// waitBetweenRounds は間隔 d の待ちを置く。待ちは長くても cycleStopPollStep ごとに区切り、区切りごとにロックの heartbeat を更新して
// 止める指示を読む（読んだら待ちを打ち切り、stopped=true を返す）。ロックを失っていた（別のサイクルが回収した）ときは、
// 回りの繰り返しを続けず、ErrLockLost で終える（失ったまま段を重ねると、回収した側のサイクルと並んで動く）。
func (s *Store) waitBetweenRounds(ctx context.Context, cycleID string, wait func(context.Context, time.Duration) error, d time.Duration) (stopped bool, _ error) {
	if err := s.HeartbeatCycleLock(ctx, cycleID); errors.Is(err, ErrLockLost) {
		return false, err
	}
	for remaining := d; remaining > 0; {
		step := min(remaining, cycleStopPollStep)
		err := wait(ctx, step)
		// 待ちの間に ctx が取り消されても、周を閉じる側がロックを扱う。更新は取り消しに依存させない。
		if hbErr := s.HeartbeatCycleLock(context.WithoutCancel(ctx), cycleID); errors.Is(hbErr, ErrLockLost) {
			return false, hbErr
		}
		if err != nil {
			return false, err
		}
		remaining -= step
		stop, err := s.cycleStopRequested(ctx, cycleID)
		if err != nil {
			return false, err
		}
		if stop {
			return true, nil
		}
	}
	return false, nil
}

// padAdvancePhases は、回りの途中で止めて通さなかった進める段を、空の結果で埋める（出力の phases は進める段のすべてを常に持つ）。
func padAdvancePhases(in CycleRunInput, acc []CyclePhaseResult) []CyclePhaseResult {
	order := advancePhaseOrderFor(in.Side)
	for i := len(acc); i < len(order); i++ {
		p := order[i]
		r := CyclePhaseResult{Phase: p, Skipped: advancePhaseSkipped(in, p)}
		if p == CyclePhaseRelease {
			r.ReleaseItems = []ReleaseExecItem{}
		}
		acc = append(acc, r)
	}
	return acc
}

// advancePhaseOrderFor は、側 side の周が通す進める段を、通す順に返す（空は側を分けない周で、全部の段）。
func advancePhaseOrderFor(side CycleSide) []CyclePhase {
	switch side {
	case CycleSidePlan:
		return []CyclePhase{CyclePhaseIngest, CyclePhaseClassify, CyclePhasePlan, CyclePhaseSupervise}
	case CycleSideExec:
		return []CyclePhase{CyclePhaseRelease, CyclePhaseSettle, CyclePhaseRun, CyclePhaseVerify, CyclePhaseSupervise}
	case CycleSideRetro:
		return []CyclePhase{CyclePhaseLearn, CyclePhaseImprove}
	}
	return []CyclePhase{CyclePhaseRelease, CyclePhaseSettle, CyclePhaseIngest, CyclePhaseClassify, CyclePhasePlan, CyclePhaseRun, CyclePhaseVerify, CyclePhaseSupervise}
}

// roundHitCycleBudget は、この回りの段の結果に、起動しなかった理由がサイクルの費用の上限（cycle_budget）のものが 1 件でもあるか。
// 課題の枠（run_budget）は含めない。
func roundHitCycleBudget(round []CyclePhaseResult) bool {
	for _, p := range round {
		for _, ns := range p.NotStarted {
			if ns.Reason == NotStartedCycleBudget {
				return true
			}
		}
	}
	return false
}

// roundWaitsForChecks は、この回りの段の結果に、チェックが終わっていないための待ちが 1 件でもあるか
// （release の段の items の waiting_checks、または完了の検証が見送った waiting_external）。回りの終わりの数えの中で上流は読み直さない。
// チェックの失敗（checks_failed）と、待っても解けない待ち（WaitNotResolving。承認した head のチェックが読めない・読む手段が無い waiting_checks と、
// 昇格前の検査の記録を待つ waiting_external）は含めない。
func roundWaitsForChecks(round []CyclePhaseResult) bool {
	for _, p := range round {
		for _, it := range p.ReleaseItems {
			if it.Result == ExecutionResultWaitingChecks && !it.WaitNotResolving {
				return true
			}
		}
		for _, ns := range p.NotStarted {
			if ns.Reason == NotStartedWaitingExternal && !ns.WaitNotResolving {
				return true
			}
		}
	}
	return false
}

// mergeRoundPhases は、回りの段の結果を足し合わせる。段ごとに 1 要素のまま（対象の一覧と起動しなかったものの一覧は連結し、
// 1 つだけの値〔取り込みの結果・書き出しの結果など〕は最後の回りのもの）。
func mergeRoundPhases(acc, round []CyclePhaseResult) []CyclePhaseResult {
	if len(acc) == 0 {
		return append([]CyclePhaseResult{}, round...)
	}
	for i := range round {
		a, r := &acc[i], round[i]
		// 段を 1 回でも回した回りがあれば、飛ばした段にしない（自走のモードは回りの途中で変わりうる。
		// 処理した件数と手が、飛ばした段の表示に隠れないようにする）。
		a.Skipped = a.Skipped && r.Skipped
		if r.Ingest != nil {
			a.Ingest = r.Ingest
		}
		a.Items = append(a.Items, r.Items...)
		a.ResolvedRequirements = append(a.ResolvedRequirements, r.ResolvedRequirements...)
		a.NotStarted = append(a.NotStarted, r.NotStarted...)
		a.ReleaseItems = append(a.ReleaseItems, r.ReleaseItems...)
		a.ReleaseTidied = append(a.ReleaseTidied, r.ReleaseTidied...)
		a.ImproveItems = append(a.ImproveItems, r.ImproveItems...)
		a.SuperviseProcessed += r.SuperviseProcessed
		for h, n := range r.SuperviseHands {
			if a.SuperviseHands == nil {
				a.SuperviseHands = map[SupervisorHand]int{}
			}
			a.SuperviseHands[h] += n
		}
	}
	return acc
}

// progressFingerprint は「進み」の判定に使う、ストアの状態のハッシュを返す。回りの前と後でハッシュが変わったことを、進みとする。
// 見るのは、課題の状態・タスクの進み・契約の実行の記録した状態（終わったかどうかを含む）と「入れてよい」を返した印・
// 不可逆操作の状態・保留の開閉・区切りを分ける記録の状態。失敗や見送りの記録（実行の記録・作業ログ）は見ない（増えただけの回りは、進みに数えない）。
func (s *Store) progressFingerprint(ctx context.Context) (string, error) {
	h := sha256.New()
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		// 周の側があれば、その側の分だけを見る（ほかの側の進みを、この側の進みに数えない）。owner は行の持ち主の課題の ID
		// （0 は課題で絞らない）、only はその表を受け持つ側（空は両側）。
		queries := []struct {
			only CycleSide
			sql  string
		}{
			{"", `SELECT 'c', id, status, id FROM challenge ORDER BY id`},
			{"", `SELECT 't', id, status, challenge_id FROM task ORDER BY id`},
			{"", `SELECT 'k', id, state || '|' || COALESCE(ended_at, '') || '|' || land_delivered || '|' || COALESCE(land_ref, '') || '|' || COALESCE(requested_kind, '') || '|' || COALESCE(wait_hold_id, '') || '|' || COALESCE(verified_ref, '') || '|' || COALESCE(fix_verified_ref, '') || '|' || COALESCE(fix_pending_ref, '') || '|' || held_success, 0 FROM contract_run WHERE 1=1` + runSideCond(ctx, `(kind = 'spec')`) + ` ORDER BY id`},
			{CycleSideExec, `SELECT 'o', id, state, 0 FROM operation ORDER BY id`},
			{"", `SELECT 'h', id, COALESCE(answered_at, '') || '|' || COALESCE(closed_at, ''), challenge_id FROM hold ORDER BY id`},
			{CycleSidePlan, `SELECT 's', challenge_id, state, 0 FROM slice_split ORDER BY challenge_id`},
			{CycleSideExec, `SELECT 'ci', challenge_id, create_state || '|' || create_failures || '|' || close_state || '|' || close_failures, 0 FROM challenge_issue ORDER BY challenge_id`},
			{CycleSideExec, `SELECT 'si', challenge_id, close_state || '|' || close_failures, 0 FROM source_issue_close ORDER BY challenge_id`},
			{CycleSideExec, `SELECT 'oq', id, COALESCE(answer_option, '') || '|' || COALESCE(closed_at, ''), operation_id FROM operation_question ORDER BY id`},
			{CycleSideExec, `SELECT 'ri', requirement_id, close_state || '|' || close_failures, 0 FROM requirement_issue ORDER BY requirement_id`},
		}
		type row struct {
			kind, v   string
			id, owner int64
		}
		side := cycleSideOf(ctx)
		mine := map[int64]bool{} // 課題ごとの受け持ちの判定は 1 回にする
		for _, q := range queries {
			if side != CycleSideNone && q.only != CycleSideNone && q.only != side {
				continue
			}
			rs, err := tx.QueryContext(ctx, q.sql)
			if err != nil {
				return err
			}
			var rows []row
			for rs.Next() {
				var r row
				if err := rs.Scan(&r.kind, &r.id, &r.v, &r.owner); err != nil {
					_ = rs.Close()
					return err
				}
				rows = append(rows, r)
			}
			if err := rs.Err(); err != nil {
				_ = rs.Close()
				return err
			}
			_ = rs.Close()
			for _, r := range rows {
				if r.owner != 0 {
					ok, seen := mine[r.owner]
					if !seen {
						var err error
						if ok, err = sideAllowsTx(ctx, tx, r.owner); err != nil {
							return err
						}
						mine[r.owner] = ok
					}
					if !ok {
						continue
					}
				}
				_, _ = fmt.Fprintf(h, "%s:%d:%s\n", r.kind, r.id, r.v)
			}
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
