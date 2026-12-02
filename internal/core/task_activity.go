package core

import (
	"context"
	"database/sql"
	"time"
)

// TaskActivityKind は、タスク（と課題）が「いま実際に動いているか」の区分（閉集合）。進捗（Task.Status・TaskPhase）とは別の軸で、
// 読むたびに既存の記録（契約の実行の最後に確認した時刻・実行の心拍・サイクルのロック）から導き、保存しない。
type TaskActivityKind string

// TaskActivityKind の値。課題へ集約するときの優先はこの並び（動いているものが先）。
const (
	// TaskActivityAIWorking は、委譲先の AI のステップが動いている（最後の確認が新しい）。
	TaskActivityAIWorking TaskActivityKind = "ai_working"
	// TaskActivityMachine は、AI を使わない機械の処理（コマンド・待ち・ステップの間）が動いている（最後の確認が新しい）。
	TaskActivityMachine TaskActivityKind = "machine_processing"
	// TaskActivityAwaitingHuman は、人の回答・承認・判断を待っている（動いていない）。
	TaskActivityAwaitingHuman TaskActivityKind = "awaiting_human"
	// TaskActivityAwaitingResume は、着手済みだが動いておらず、サイクルが動けば続く（再開待ち）。
	TaskActivityAwaitingResume TaskActivityKind = "awaiting_resume"
	// TaskActivityUnconfirmed は、動いているはずの記録はあるが、最後の確認が古く、いまの状態を確かめられない（最後の情報しかない）。
	TaskActivityUnconfirmed TaskActivityKind = "unconfirmed"
)

// TaskActivityKindValues は TaskActivityKind の閉集合（集約の優先順）の写しを返す。
func TaskActivityKindValues() []TaskActivityKind {
	return []TaskActivityKind{
		TaskActivityAIWorking, TaskActivityMachine, TaskActivityAwaitingHuman, TaskActivityUnconfirmed, TaskActivityAwaitingResume,
	}
}

// TaskActivity はタスクの稼働の導出結果。ConfirmedAt は委譲先を最後に確認した時刻（契約の実行の observed_at。委譲先の記録が無ければ nil）。
// CycleRunning はサイクルが動いているか（表示の補足にだけ使い、区分はこの値だけから決めない）。
type TaskActivity struct {
	Kind         TaskActivityKind
	ConfirmedAt  *time.Time
	CycleRunning bool
}

// activityRank は集約の優先（小さいほど優先）。
func activityRank(k TaskActivityKind) int {
	for i, v := range TaskActivityKindValues() {
		if v == k {
			return i
		}
	}
	return len(TaskActivityKindValues())
}

// aggregateActivity はタスクの稼働から課題の稼働を決める（優先順で最も優先の区分。ConfirmedAt はその区分のうち最も新しいもの）。
// 稼働の対象のタスクが無ければ nil。
func aggregateActivity(acts []TaskActivity) *TaskActivity {
	var best *TaskActivity
	for i := range acts {
		a := acts[i]
		switch {
		case best == nil || activityRank(a.Kind) < activityRank(best.Kind):
			c := a
			best = &c
		case a.Kind == best.Kind && a.ConfirmedAt != nil && (best.ConfirmedAt == nil || a.ConfirmedAt.After(*best.ConfirmedAt)):
			t := *a.ConfirmedAt
			best.ConfirmedAt = &t
		}
	}
	return best
}

// taskActivityInput は 1 タスクの導出の材料。
type taskActivityInput struct {
	// ChallengeWaitsHuman は、そのタスクに結び付いた、人の答えを待つ保留があるか（親が直接行う保留は数えない）。
	ChallengeWaitsHuman bool
	// HasRun は最後の契約の実行があるか。以下は HasRun のときだけ意味を持つ。
	HasRun        bool
	RunOpen       bool
	RunState      ContractState
	RequestedKind string
	ObservedAt    time.Time
	// Steps は契約の実行のステップの数、RunningStepKind は動いている（running の）最後のステップの種類（無ければ ""）。
	Steps           int
	RunningStepKind string
	// LiveRun・LiveRunStale は、そのタスクの終わっていない flywheel の run の有無と、その心拍が古いか。
	LiveRun      bool
	LiveRunStale bool
	// LiveRunMachine は、その run が AI を呼ばない run（契約のコマンドの起動）か。
	LiveRunMachine bool
	// LiveRunHeartbeat は、その run の心拍の時刻（LiveRun のときだけ）。
	LiveRunHeartbeat time.Time
	CycleRunning     bool
}

// deriveTaskActivity は 1 タスクの稼働を決める純粋な導出。着手済み（in_progress・verifying）のタスクだけに呼ぶ。
// 動いている区分（ai_working・machine_processing）は、最後の確認が stale 以内のときだけ出す。サイクルの稼働だけからは決めない。
func deriveTaskActivity(in taskActivityInput, now time.Time, stale time.Duration) TaskActivity {
	out := TaskActivity{CycleRunning: in.CycleRunning}
	if in.HasRun && in.RunOpen {
		t := in.ObservedAt
		out.ConfirmedAt = &t
		switch {
		case in.RunState == ContractStateWaiting && in.RequestedKind != "":
			out.Kind = TaskActivityAwaitingHuman
			return out
		case in.RunState == ContractStateWaiting:
			out.Kind = TaskActivityAwaitingResume
			return out
		}
		// running（ほかの開いた状態も、動いているとして確認の新しさで決める）。
		if now.Sub(in.ObservedAt) > stale {
			out.Kind = TaskActivityUnconfirmed
			return out
		}
		switch {
		case in.RunningStepKind == "llm", in.Steps == 0:
			out.Kind = TaskActivityAIWorking
		default:
			out.Kind = TaskActivityMachine
		}
		return out
	}
	switch {
	case in.LiveRun:
		t := in.LiveRunHeartbeat
		out.ConfirmedAt = &t
	case in.HasRun:
		t := in.ObservedAt
		out.ConfirmedAt = &t
	}
	switch {
	case in.LiveRun && in.LiveRunStale:
		out.Kind = TaskActivityUnconfirmed
	case in.LiveRun && in.LiveRunMachine:
		out.Kind = TaskActivityMachine
	case in.LiveRun:
		out.Kind = TaskActivityAIWorking
	case in.ChallengeWaitsHuman:
		out.Kind = TaskActivityAwaitingHuman
	default:
		out.Kind = TaskActivityAwaitingResume
	}
	return out
}

// loadTaskActivities は課題 cid の着手済みのタスク（in_progress・verifying）の稼働を、タスクの内部 ID をキーに導く（読むだけ・AI を呼ばない）。
func (s *Store) loadTaskActivities(ctx context.Context, tx *sql.Tx, cid int64, _ Status, now time.Time) (map[int64]TaskActivity, error) {
	out := map[int64]TaskActivity{}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM task WHERE challenge_id = ? AND status IN (?, ?) ORDER BY id`,
		cid, string(TaskStatusInProgress), string(TaskStatusVerifying))
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return out, nil
	}
	cycleRunning := false
	lock, err := loadLockByName(ctx, tx, cycleLockName)
	if err != nil {
		return nil, err
	}
	if lock != nil && now.Sub(lock.HeartbeatAt) <= s.lockStaleThreshold() {
		cycleRunning = true
	}
	stale := s.effectiveStaleAfter()
	for _, tid := range ids {
		in := taskActivityInput{CycleRunning: cycleRunning}
		var held int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM hold WHERE task_id = ? AND answer IS NULL AND closed_at IS NULL AND kind <> 'parent_direct'`, tid).Scan(&held); err != nil {
			return nil, err
		}
		in.ChallengeWaitsHuman = held > 0
		var runID int64
		var state, reqKind, observed string
		var ended bool
		err := tx.QueryRowContext(ctx, `SELECT id, state, COALESCE(requested_kind, ''), observed_at, ended_at IS NOT NULL FROM contract_run
			WHERE challenge_id = ? AND task_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, cid, tid, contractRunKindTask).
			Scan(&runID, &state, &reqKind, &observed, &ended)
		switch err {
		case nil:
			ot, perr := parseTimestamp(observed)
			if perr != nil {
				return nil, perr
			}
			in.HasRun, in.RunOpen, in.RunState, in.RequestedKind, in.ObservedAt = true, !ended, ContractState(state), reqKind, ot
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run_step WHERE contract_run_id = ?`, runID).Scan(&in.Steps); err != nil {
				return nil, err
			}
			var k string
			switch err := tx.QueryRowContext(ctx, `SELECT kind FROM contract_run_step WHERE contract_run_id = ? AND state = 'running' ORDER BY seq DESC LIMIT 1`, runID).Scan(&k); err {
			case nil:
				in.RunningStepKind = k
			case sql.ErrNoRows:
			default:
				return nil, err
			}
		case sql.ErrNoRows:
		default:
			return nil, err
		}
		var hb, runKindStr string
		switch err := tx.QueryRowContext(ctx, `SELECT heartbeat_at, kind FROM run WHERE challenge_id = ? AND task_id = ? AND ended_at IS NULL AND COALESCE(result, '') = ''
			ORDER BY id DESC LIMIT 1`, cid, tid).Scan(&hb, &runKindStr); err {
		case nil:
			ht, perr := parseTimestamp(hb)
			if perr != nil {
				return nil, perr
			}
			in.LiveRunHeartbeat = ht
			in.LiveRun, in.LiveRunStale, in.LiveRunMachine = true, now.Sub(ht) > stale, runKind(runKindStr) == runKindContract
		case sql.ErrNoRows:
		default:
			return nil, err
		}
		out[tid] = deriveTaskActivity(in, now, stale)
	}
	return out, nil
}
