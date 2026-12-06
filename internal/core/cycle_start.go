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
	CycleTriggerManual          = "manual"
	CycleTriggerUI              = "ui"
	CycleTriggerApprove         = "approve"
	CycleTriggerReject          = "reject"
	CycleTriggerAnswer          = "answer"
	CycleTriggerBudget          = "budget"
	CycleTriggerIngest          = "ingest"
	CycleTriggerFollowupPromote = "followup_promote"
	CycleTriggerContinue        = "continue"
)

// CycleTriggerValues は決まった trigger の全値を返す。
func CycleTriggerValues() []string {
	return []string{
		CycleTriggerManual, CycleTriggerUI, CycleTriggerApprove, CycleTriggerReject, CycleTriggerAnswer,
		CycleTriggerBudget, CycleTriggerIngest, CycleTriggerFollowupPromote, CycleTriggerContinue,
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
//   - サイクルの排他を、生きている保持者が持っている → already_running（heartbeat が回収の時間を過ぎた排他は、走っていない扱い。
//     始めたサイクルが古い排他を回収する）
//   - いま始められるもの（CountRoundWork。回りの終わりの数えと同じ。学び・改修の提案・書き出し・片付けは数えない）が 0 → no_work
//
// agent が nil（agent.json が無い）ときは、始められるものが無いので no_work。
func (s *Store) CheckCycleStart(ctx context.Context, agent *AgentDeclaration) (CycleStartReason, error) {
	if agent != nil && !agent.AutoCycle {
		return CycleStartDisabled, nil
	}
	st, err := s.ReadCycleStatus(ctx)
	if err != nil {
		return "", err
	}
	if st.State == CycleStateRunning {
		return CycleStartAlreadyRunning, nil
	}
	work, err := s.CountRoundWorkInWorkspace(ctx, agent)
	if err != nil {
		return "", err
	}
	if work.Startable == 0 {
		return CycleStartNoWork, nil
	}
	return CycleStartStarted, nil
}

// CheckReleaseOnlyStart は、宣言の auto_cycle が偽のワークスペースで、承認（target は承認した課題の "C-<n>" か不可逆操作の "OP-<n>"）の
// 後に、承認した課題の承認済みの release だけを流すべきかを判定し、流すなら対象の課題の ID（"C-<n>"）を返す（流さないなら空）。
// 状態を読むだけ（ただし ReadCycleStatus が、止まった周があれば中断で閉じる）。
// 流すのは、auto_cycle が偽・connectors.json がある・サイクルが走っていない・承認した課題に承認済みで未実行の release が 1 件以上、の
// すべてを満たすときだけ（承認の種類は問わない。計画の承認など、承認済みの release が無い承認では流さない）。
// 取り込み・分類・計画・委譲は動かさない（auto_cycle を偽にする意図は、勝手に新しい作業を始めないこと）。他の課題の release にも触れない。
// 走っているサイクルは、自分の release の段で拾う。target の形が不正・存在しないときは流さない（承認は既に成立している）。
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
	st, err := s.ReadCycleStatus(ctx)
	if err != nil {
		return "", err
	}
	if st.State == CycleStateRunning {
		return "", nil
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
