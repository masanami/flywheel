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

// aiStepKinds は、AI を呼ぶステップの種類（契約の実行のステップの kind）。稼働の区分（ai_working か machine_processing か）と、
// 画面に出すステップの種類（TaskDelegateStep.AI）は、ともにこの判定だけで決める。
var aiStepKinds = map[string]bool{"llm": true}

// IsAIStepKind は、契約の実行のステップの種類 kind が AI を呼ぶステップかを返す。
func IsAIStepKind(kind string) bool { return aiStepKinds[kind] }

// taskActivityInput は 1 タスクの導出の材料（ストアから読んだまま。時刻の比較は導出のときに now で行う）。
type taskActivityInput struct {
	// WaitsHuman は、そのタスクに結び付いた、人の答えを待つ保留があるか（親が直接行う保留は数えない）。
	WaitsHuman bool
	// NewerPlanPending は、そのタスクの版（ツリーに出す版）より新しい計画の版があるか。前の版のタスクは続かない
	// （新しい版の承認か差し戻しの扱いを人が決める）ので、再開待ちは人の判断待ちにする。
	NewerPlanPending bool
	// HasRun は最後の契約の実行があるか。以下は HasRun のときだけ意味を持つ。
	HasRun        bool
	RunOpen       bool
	RunState      ContractState
	RequestedKind string
	ObservedAt    time.Time
	// Steps は契約の実行のステップの数、RunningStepKind は動いている（running の）最後のステップの種類（無ければ ""）。
	Steps           int
	RunningStepKind string
	// LiveRun は、そのタスクの終わっていない flywheel の run の有無。
	LiveRun bool
	// LiveRunMachine は、その run が AI を呼ばない run（契約のコマンドの起動）か。
	LiveRunMachine bool
	// LiveRunHeartbeat は、その run の心拍の時刻（LiveRun のときだけ）。古いかは導出のときに now と比べる。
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
		case in.RunState == ContractStateWaiting && in.NewerPlanPending:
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
		case IsAIStepKind(in.RunningStepKind), in.Steps == 0:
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
	case in.LiveRun && now.Sub(in.LiveRunHeartbeat) > stale:
		out.Kind = TaskActivityUnconfirmed
	case in.LiveRun && in.LiveRunMachine:
		out.Kind = TaskActivityMachine
	case in.LiveRun:
		out.Kind = TaskActivityAIWorking
	case in.WaitsHuman, in.NewerPlanPending:
		out.Kind = TaskActivityAwaitingHuman
	default:
		out.Kind = TaskActivityAwaitingResume
	}
	return out
}

// taskActivitySource は 1 課題の稼働の導出の材料（ストアから読んだまま）。カード・ツリー・課題の詳細は、これを読み、
// 呼び出し側が渡す同じ now で Derive・Aggregate を呼ぶ（読んだ時刻と表示の時刻の基準を食い違わせない）。
// 対象は、shownPlanVersion の版（ツリーに出すタスクと同じ版）の着手済み（in_progress・verifying）のタスクだけ。nil は対象が無い。
type taskActivitySource struct {
	inputs map[int64]taskActivityInput
	// lockHeartbeat はサイクルのロックの心拍（ロックが無ければ nil）。
	lockHeartbeat *time.Time
	lockStale     time.Duration
	stale         time.Duration
}

// Derive は now の時点の、タスクの内部 ID をキーにした稼働を返す（nil なら空）。
func (src *taskActivitySource) Derive(now time.Time) map[int64]TaskActivity {
	out := map[int64]TaskActivity{}
	if src == nil {
		return out
	}
	cycle := src.lockHeartbeat != nil && now.Sub(*src.lockHeartbeat) <= src.lockStale
	for tid, in := range src.inputs {
		in.CycleRunning = cycle
		out[tid] = deriveTaskActivity(in, now, src.stale)
	}
	return out
}

// Aggregate は now の時点の課題の稼働の集約を返す（対象のタスクが無ければ nil）。
func (src *taskActivitySource) Aggregate(now time.Time) *TaskActivity {
	acts := src.Derive(now)
	list := make([]TaskActivity, 0, len(acts))
	for _, a := range acts {
		list = append(list, a)
	}
	return aggregateActivity(list)
}

// activeTasksCTE は稼働の対象のタスク（指定の計画の版の着手済み）。引数は (状態 2 つ, 課題の内部 ID, 計画の版)。
const activeTasksCTE = `WITH active AS (SELECT t.id, t.challenge_id FROM task t
	WHERE t.status IN (?, ?) AND t.challenge_id = ? AND t.plan_version = ?) `

// loadTaskActivitySources は課題 cid の稼働の導出の材料を読む（読むだけ・AI を呼ばない）。問い合わせの数はタスクの数によらず一定。
// 対象のタスクが無ければキーに入れない。
func (s *Store) loadTaskActivitySources(ctx context.Context, tx *sql.Tx, cid int64) (map[int64]*taskActivitySource, error) {
	out := map[int64]*taskActivitySource{}
	version, ok, err := shownPlanVersion(ctx, tx, cid)
	if err != nil || !ok {
		return out, err
	}
	args := func(extra ...any) []any {
		return append([]any{string(TaskStatusInProgress), string(TaskStatusVerifying), cid, version}, extra...)
	}
	var lockHB *time.Time
	// タスクを進めるのは、側を分けない周と実行の側の周。新しい方の heartbeat を使う。
	locks, err := loadCycleLocks(ctx, tx, cycleLockNamesBlocking(CycleSideExec))
	if err != nil {
		return nil, err
	}
	for _, lock := range locks {
		if hb := lock.HeartbeatAt; lockHB == nil || hb.After(*lockHB) {
			lockHB = &hb
		}
	}
	owner := map[int64]int64{} // タスク → 課題
	inputs := map[int64]*taskActivityInput{}
	if err := scanActivityRows(ctx, tx, activeTasksCTE+`SELECT id, challenge_id FROM active ORDER BY id`, args(), func(r *sql.Rows) error {
		var tid, c int64
		if err := r.Scan(&tid, &c); err != nil {
			return err
		}
		owner[tid] = c
		inputs[tid] = &taskActivityInput{}
		if out[c] == nil {
			out[c] = &taskActivitySource{inputs: map[int64]taskActivityInput{}, lockHeartbeat: lockHB, lockStale: s.lockStaleThreshold(), stale: s.effectiveStaleAfter()}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return out, nil
	}
	// 人の答えを待つ保留（親が直接行う保留は数えない）。
	if err := scanActivityRows(ctx, tx, activeTasksCTE+`SELECT DISTINCT h.task_id FROM hold h JOIN active a ON a.id = h.task_id
		WHERE h.answer IS NULL AND h.closed_at IS NULL AND h.kind <> 'parent_direct'`, args(), func(r *sql.Rows) error {
		var tid int64
		if err := r.Scan(&tid); err != nil {
			return err
		}
		inputs[tid].WaitsHuman = true
		return nil
	}); err != nil {
		return nil, err
	}
	// ツリーに出す版より新しい計画の版があれば（作り直しの承認待ち・作り直しの計画の差し戻しの後）、前の版の動いていない
	// タスクは続かない（委譲は承認した版のタスクだけを進め、新しい版を承認すれば取りやめる）ので、人の判断待ちにする。
	latest, _, err := latestPlanVersion(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	if latest > version {
		for _, in := range inputs {
			in.NewerPlanPending = true
		}
	}
	// タスクごとの最後の契約の実行。
	runTask := map[int64]int64{}
	if err := scanActivityRows(ctx, tx, activeTasksCTE+`SELECT cr.task_id, cr.id, cr.state, COALESCE(cr.requested_kind, ''), cr.observed_at, cr.ended_at IS NOT NULL
		FROM contract_run cr JOIN active a ON a.id = cr.task_id AND a.challenge_id = cr.challenge_id
		WHERE cr.kind = ? AND cr.id = (SELECT MAX(c2.id) FROM contract_run c2 WHERE c2.challenge_id = cr.challenge_id AND c2.task_id = cr.task_id AND c2.kind = cr.kind)`,
		args(contractRunKindTask), func(r *sql.Rows) error {
			var tid, rid int64
			var state, reqKind, observed string
			var ended bool
			if err := r.Scan(&tid, &rid, &state, &reqKind, &observed, &ended); err != nil {
				return err
			}
			ot, err := parseTimestamp(observed)
			if err != nil {
				return err
			}
			in := inputs[tid]
			in.HasRun, in.RunOpen, in.RunState, in.RequestedKind, in.ObservedAt = true, !ended, ContractState(state), reqKind, ot
			runTask[rid] = tid
			return nil
		}); err != nil {
		return nil, err
	}
	// 最後の契約の実行のステップ（数と、動いている最後のステップの種類）。
	if len(runTask) > 0 {
		lastSeq := map[int64]int64{}
		if err := scanActivityRows(ctx, tx, activeTasksCTE+`SELECT st.contract_run_id, st.seq, st.kind, st.state FROM contract_run_step st
			JOIN contract_run cr ON cr.id = st.contract_run_id JOIN active a ON a.id = cr.task_id AND a.challenge_id = cr.challenge_id
			WHERE cr.kind = ? AND cr.id = (SELECT MAX(c2.id) FROM contract_run c2 WHERE c2.challenge_id = cr.challenge_id AND c2.task_id = cr.task_id AND c2.kind = cr.kind)`,
			args(contractRunKindTask), func(r *sql.Rows) error {
				var rid, seq int64
				var kind, state string
				if err := r.Scan(&rid, &seq, &kind, &state); err != nil {
					return err
				}
				tid, ok := runTask[rid]
				if !ok {
					return nil
				}
				in := inputs[tid]
				in.Steps++
				if state == "running" {
					if prev, seen := lastSeq[rid]; !seen || seq > prev {
						lastSeq[rid] = seq
						in.RunningStepKind = kind
					}
				}
				return nil
			}); err != nil {
			return nil, err
		}
	}
	// タスクごとの終わっていない最後の flywheel の run。
	if err := scanActivityRows(ctx, tx, activeTasksCTE+`SELECT r.task_id, r.heartbeat_at, r.kind FROM run r JOIN active a ON a.id = r.task_id AND a.challenge_id = r.challenge_id
		WHERE r.ended_at IS NULL AND COALESCE(r.result, '') = '' ORDER BY r.id DESC`, args(), func(r *sql.Rows) error {
		var tid int64
		var hb, kind string
		if err := r.Scan(&tid, &hb, &kind); err != nil {
			return err
		}
		in := inputs[tid]
		if in.LiveRun {
			return nil // 新しい方（id の大きい方）を先に読んでいる
		}
		ht, err := parseTimestamp(hb)
		if err != nil {
			return err
		}
		in.LiveRun, in.LiveRunHeartbeat, in.LiveRunMachine = true, ht, runKind(kind) == runKindContract
		return nil
	}); err != nil {
		return nil, err
	}
	for tid, in := range inputs {
		out[owner[tid]].inputs[tid] = *in
	}
	return out, nil
}

// loadTaskActivitySource は課題 cid の稼働の導出の材料を読む（対象のタスクが無ければ nil）。
func (s *Store) loadTaskActivitySource(ctx context.Context, tx *sql.Tx, cid int64) (*taskActivitySource, error) {
	if cid == 0 {
		return nil, nil
	}
	m, err := s.loadTaskActivitySources(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	return m[cid], nil
}

func scanActivityRows(ctx context.Context, tx *sql.Tx, query string, args []any, each func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
