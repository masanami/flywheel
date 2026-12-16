package core

// このファイルは、操作（承認・回答など）が成立した後に、サイクルを始めるかどうかの判定（CheckCycleStart）と、
// サイクルを始めたきっかけ（trigger）・始めるかどうかの理由の閉じた一覧を持つ。サイクルを始める処理そのものは
// core の外側（CLI と server）が行う。判定はストアの状態を読んで決める。書くのは、状態を読む ReadCycleStatus が
// 終わりの記録が無いまま止まった周（動いているプロセスが無いもの）を中断で閉じることだけ（対象が無ければ書かない）。

import (
	"context"
	"database/sql"
	"errors"
)

// CycleStartReason は、サイクルを始めた・始めなかった理由（操作の出力の cycle.reason）。
type CycleStartReason string

// CycleStartReason の値。
const (
	CycleStartStarted        CycleStartReason = "started"
	CycleStartAlreadyRunning CycleStartReason = "already_running"
	CycleStartNoWork         CycleStartReason = "no_work"
	CycleStartDisabled       CycleStartReason = "disabled"
	CycleStartUnavailable    CycleStartReason = "unavailable"
)

// CycleStartReasonValues は CycleStartReason の閉集合の全値を返す。
func CycleStartReasonValues() []CycleStartReason {
	return []CycleStartReason{CycleStartStarted, CycleStartAlreadyRunning, CycleStartNoWork, CycleStartDisabled, CycleStartUnavailable}
}

// サイクルの記録の trigger の値のうち、決まった値（`flywheel cycle --trigger` は自由な文字列も受ける）。
const (
	CycleTriggerManual   = "manual"
	CycleTriggerUI       = "ui"
	CycleTriggerApprove  = "approve"
	CycleTriggerReject   = "reject"
	CycleTriggerAnswer   = "answer"
	CycleTriggerBudget   = "budget"
	CycleTriggerIngest   = "ingest"
	CycleTriggerContinue = "continue"
	CycleTriggerWithdraw = "withdraw"
)

// CycleTriggerValues は決まった trigger の全値を返す。
func CycleTriggerValues() []string {
	return []string{
		CycleTriggerManual, CycleTriggerUI, CycleTriggerApprove, CycleTriggerReject, CycleTriggerAnswer,
		CycleTriggerBudget, CycleTriggerIngest, CycleTriggerContinue, CycleTriggerWithdraw,
	}
}

// CountRoundWorkInWorkspace は connectors.json をワークスペースから読んで CountRoundWork を呼ぶ
// （connectors.json が無ければ conn は nil。不備は ErrConfigInvalid）。
func (s *Store) CountRoundWorkInWorkspace(ctx context.Context, agent *AgentDeclaration) (*RoundWork, error) {
	conn, err := LoadConnectorsDeclaration(s.workspace)
	if err != nil {
		if !errors.Is(err, ErrConfigNotFound) {
			return nil, err
		}
		conn = nil
	}
	return s.CountRoundWork(ctx, agent, conn)
}

// CheckCycleStart は、操作が成立した後に、サイクルを始めてよいかを返す（状態を読むだけ。ただし ReadCycleStatus が、
// 止まった周があれば中断で閉じる）。
// 始めてよいときは CycleStartStarted（これから始める、の意味）、そうでなければその理由を返す。
//   - 宣言の auto_cycle が偽 → disabled
//   - 側 side の開始を断る排他（cycleLockNamesBlocking）を、生きている保持者が持っている → already_running（heartbeat が回収の
//     時間を過ぎた排他は、走っていない扱い。始めたサイクルが古い排他を回収する）。side が空（側を分けないサイクル）なら、どの排他も見る
//   - いま始められるもの（CountRoundWork。回りの終わりの数えと同じ。書き出し・片付けは数えず、学びと改修の提案は
//     側 retro のときだけ数える）が 0 → no_work
//
// agent が nil（agent.json が無い）ときは、始められるものが無いので no_work。
func (s *Store) CheckCycleStart(ctx context.Context, agent *AgentDeclaration, side CycleSide) (CycleStartReason, error) {
	if !side.validOrNone() {
		return "", ErrValidation
	}
	if agent != nil && !agent.AutoCycle {
		return CycleStartDisabled, nil
	}
	return s.checkCycleStartIgnoringSetting(ctx, agent, side)
}

// CheckCycleStartIgnoringAutoCycle は、CheckCycleStart から宣言の auto_cycle の見方だけを除いた判定（読み取りだけ）。
// 「自動で始める設定だったとしたら、サイクルを始めたか」を返す（started・already_running・no_work）。
// CheckCycleStart の返す値と、サイクルを始める条件は変えない。
// 読み取りだけにするため、止まった周を中断で閉じる ReadCycleStatus は呼ばず、排他だけを読む。
func (s *Store) CheckCycleStartIgnoringAutoCycle(ctx context.Context, agent *AgentDeclaration, side CycleSide) (CycleStartReason, error) {
	if !side.validOrNone() {
		return "", ErrValidation
	}
	running := false
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		locks, err := loadCycleLocks(ctx, tx, cycleLockNamesBlocking(side))
		if err != nil {
			return err
		}
		running = len(liveLocks(locks, s.currentTime(), s.lockStaleThreshold())) > 0
		return nil
	}); err != nil {
		return "", classifyReadWriteErr(err)
	}
	return s.startReasonGivenRunning(ctx, agent, side, running)
}

func (s *Store) checkCycleStartIgnoringSetting(ctx context.Context, agent *AgentDeclaration, side CycleSide) (CycleStartReason, error) {
	running, err := s.cycleSideRunning(ctx, side)
	if err != nil {
		return "", err
	}
	return s.startReasonGivenRunning(ctx, agent, side, running)
}

func (s *Store) startReasonGivenRunning(ctx context.Context, agent *AgentDeclaration, side CycleSide, running bool) (CycleStartReason, error) {
	if running {
		return CycleStartAlreadyRunning, nil
	}
	work, err := s.CountRoundWorkInWorkspace(withCycleSide(ctx, side), agent)
	if err != nil {
		return "", err
	}
	if work.Startable == 0 {
		return CycleStartNoWork, nil
	}
	return CycleStartStarted, nil
}

// cycleSideRunning は、側 side の開始を断る排他を、生きている保持者が持っているかを返す。
func (s *Store) cycleSideRunning(ctx context.Context, side CycleSide) (bool, error) {
	// 状態を読むのは、止まった周を中断で閉じるため（走っているかは、側の排他だけで決める）。
	if _, err := s.ReadCycleStatus(ctx); err != nil {
		return false, err
	}
	running := false
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		locks, err := loadCycleLocks(ctx, tx, cycleLockNamesBlocking(side))
		if err != nil {
			return err
		}
		running = len(liveLocks(locks, s.currentTime(), s.lockStaleThreshold())) > 0
		return nil
	}); err != nil {
		return false, classifyReadWriteErr(err)
	}
	return running, nil
}

// CycleSideAfterOperation は、きっかけ trigger の操作（対象 target は "C-<n>" か "OP-<n>"）が成立した後に始める側を返す。
//   - 取り込み → plan。承認（計画・完了と反映・不可逆操作）→ exec
//   - 不可逆操作の差し戻し → exec
//   - 差し戻し・回答・予算の増額 → 操作を記録した後に課題がいる側（done・withdrawn はどちらでもない）
//
// 完了確認の差し戻しは通常 exec。統合先を使う課題は分類済へ戻って計画を作り直すので plan になる（exec に固定すると、
// 実行の側には始めるものが無く、計画の作り直しが自動で始まらない）。
func (s *Store) CycleSideAfterOperation(ctx context.Context, trigger, target string) (CycleSide, error) {
	switch trigger {
	case CycleTriggerIngest:
		return CycleSidePlan, nil
	case CycleTriggerApprove:
		return CycleSideExec, nil
	case CycleTriggerReject, CycleTriggerAnswer, CycleTriggerBudget:
		if _, ok := parseOperationID(target); ok {
			return CycleSideExec, nil
		}
		return s.ChallengeSide(ctx, target)
	}
	return CycleSideNone, ErrValidation
}

// CycleSideReadiness は、側ごとの「走っているか」と「サイクルを回すと進むものがあるか」。
type CycleSideReadiness struct {
	Side    CycleSide
	Running bool
	HasWork bool
}

// ReadCycleSideReadiness は、側を指定しないサイクルの開始（`flywheel cycle`・画面の「サイクルを回す」）のために、
// 計画の側・実行の側・振り返りの側の順で返す。auto_cycle は見ない（人が明示して始める）。agent が nil（宣言を読めない）なら、
// 数えを当てにせず、どの側も進むものがあるとする（始めた周が宣言の不備を報告する）。
func (s *Store) ReadCycleSideReadiness(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration) ([]CycleSideReadiness, error) {
	var out []CycleSideReadiness
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
		running, err := s.cycleSideRunning(ctx, side)
		if err != nil {
			return nil, err
		}
		r := CycleSideReadiness{Side: side, Running: running, HasWork: true}
		if agent != nil {
			work, err := s.CountCycleWorkForSide(ctx, agent, conn, side)
			if err != nil {
				return nil, err
			}
			r.HasWork = !work.Idle()
		}
		out = append(out, r)
	}
	return out, nil
}

// CheckReleaseOnlyStart は、宣言の auto_cycle が偽のワークスペースで、承認（target は承認した課題の "C-<n>" か不可逆操作の "OP-<n>"）の
// 後に、承認した課題の承認済みの release だけを流すべきかを判定し、流すなら対象の課題の ID（"C-<n>"）を返す（流さないなら空）。
// 状態を読むだけ。
// 流すのは、auto_cycle が偽・connectors.json がある・承認した課題に承認済みで未実行の release が 1 件以上、の
// すべてを満たすときだけ（承認の種類は問わない。計画の承認など、承認済みの release が無い承認では流さない）。
// 取り込み・分類・計画・委譲は動かさない（auto_cycle を偽にする意図は、勝手に新しい作業を始めないこと）。他の課題の release にも触れない。
// サイクルの排他が生きていても流す（同じ排他は release の段を持たない `flywheel run` も取るので、走っているサイクルが拾うとは限らない。
// 流す `op exec` は排他を取らず、試行が終わっていない release は ExecuteReleases が in_progress で飛ばすので、二重には実行しない）。target の形が不正・存在しないときは流さない（承認は既に成立している）。
func (s *Store) CheckReleaseOnlyStart(ctx context.Context, agent *AgentDeclaration, target string) (string, error) {
	if agent == nil || agent.AutoCycle {
		return "", nil
	}
	if _, err := LoadConnectorsDeclaration(s.workspace); err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			return "", nil
		}
		return "", err
	}
	cid, err := s.challengeOfApprovalTarget(ctx, target)
	if err != nil || cid == 0 {
		return "", err
	}
	ids, err := s.listExecutableReleases(ctx, &cid)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return formatChallengeID(cid), nil
}

// challengeOfApprovalTarget は承認の対象（"C-<n>" か "OP-<n>"）の課題の内部 ID を返す。形が不正・存在しないときは 0。
func (s *Store) challengeOfApprovalTarget(ctx context.Context, target string) (int64, error) {
	if n, ok := parseChallengeID(target); ok {
		return n, nil
	}
	oid, ok := parseOperationID(target)
	if !ok {
		return 0, nil
	}
	var cid int64
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		row, err := loadOperationRow(ctx, tx, oid)
		if err != nil {
			return err
		}
		cid = row.ChallengeID
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	if err = classifyReadWriteErr(err); err != nil {
		return 0, err
	}
	return cid, nil
}
