// このファイルは課題ごとの「いまどうなっているか」の区分（Progress）を導く。値は読むたびに導き、ストアへ書かない。
// 表示文は持たず、閉集合のコードだけを返す（表示文と、ステップの識別から画面に出す名前への対応表は UI が持つ）。

package core

import (
	"context"
	"database/sql"
	"time"
)

// ProgressCategory は課題の区分（閉集合）。
type ProgressCategory string

// ProgressCategory の値。
const (
	// ProgressInProgress は進行中。
	ProgressInProgress ProgressCategory = "in_progress"
	// ProgressStopped は、使用量の上限か予算で周が止まっていて、済んでいないタスクがある。
	ProgressStopped ProgressCategory = "stopped"
	// ProgressAwaitingHuman は、横断の待ち（needs_human）に入っている＝あなた待ち。
	ProgressAwaitingHuman ProgressCategory = "awaiting_human"
	// ProgressQueued は、前提の課題が済んでいない・同時に走らせる枠が埋まっている。
	ProgressQueued ProgressCategory = "queued"
	// ProgressUnknown は、状態を読めない（進行中へ倒さない）。
	ProgressUnknown ProgressCategory = "unknown"
)

// ProgressCategoryValues は ProgressCategory の閉集合の写しを返す。
func ProgressCategoryValues() []ProgressCategory {
	return []ProgressCategory{ProgressInProgress, ProgressStopped, ProgressAwaitingHuman, ProgressQueued, ProgressUnknown}
}

// ProgressQueuedReason は区分 queued の理由（閉集合）。
type ProgressQueuedReason string

// ProgressQueuedReason の値。
const (
	QueuedUnmetDependencies ProgressQueuedReason = "unmet_dependencies"
	QueuedSlotsFull         ProgressQueuedReason = "slots_full"
)

// ProgressQueuedReasonValues は ProgressQueuedReason の閉集合の写しを返す。
func ProgressQueuedReasonValues() []ProgressQueuedReason {
	return []ProgressQueuedReason{QueuedUnmetDependencies, QueuedSlotsFull}
}

// ProgressStep は、走っているタスクの今のステップ（契約の実行のステップの記録のまま）。
type ProgressStep struct {
	// ID はステップの識別（contract_run_step.step）。Attempt はそのステップの何回目か。
	ID      string
	Attempt int
	// OtherRunningTasks は、今のステップを持つタスクのほかに、走っているタスクの数。
	OtherRunningTasks int
}

// Progress は課題の区分の導出結果。Category が nil のとき、完了・取り下げ（区分を返さない）か、Planning・AIBlocked（区分に入れない）。
type Progress struct {
	Category *ProgressCategory
	// Planning は未分類・分類済（区分に入れず「AI が計画を作っているもの」に数える）。
	Planning bool
	// AIBlocked は優先度 P4 の課題（区分に入れず「AI からは進めないもの」に数える。判定表の 8 行目）。
	AIBlocked bool
	// AIHandling は、親のエージェントの番・スーパーバイザーが確認中で、AI が対応中の補足を付けること。
	AIHandling bool
	// QueuedReason は Category が queued のときの理由。
	QueuedReason *ProgressQueuedReason
	// StopReason は Category が stopped のときの止まった理由（rate_limited か budget）。
	StopReason *CycleEndReason
	// ResumeAt は使用量の上限が戻る時刻。サイクルや実行の記録に無いので、いまは常に nil。
	ResumeAt *time.Time
	// Step は走っているタスクがあるときの今のステップ（無ければ nil。いちばん最近始まったステップ）。
	Step *ProgressStep
	// TasksDone・TasksTotal は、走っているタスクのある課題の、タスク（取りやめを除く。ツリーに出す版）の済んだ数と全数（HasTasks が偽なら 0）。
	TasksDone, TasksTotal int
	HasTasks              bool
}

// OverviewCycle は Overview に添える、課題の区分の導出に要るサイクルの状況。
type OverviewCycle struct {
	// Running はサイクルの排他ロックが新しいこと（ReadCycleStatus の running と同じ判定）。
	Running bool
	// ActiveRuns・MaxParallelRuns は Running のときの、同時に走らせる数に数える実行の数と上限。
	ActiveRuns, MaxParallelRuns int
	// LastEndReason は個別の操作の周と振り返りの側の周を除いた、終わった最後の周の終わった理由（無ければ nil）。
	LastEndReason *CycleEndReason
}

// readOverviewCycle は読み取りのトランザクションの中でサイクルの状況を読む（書かない）。
func (s *Store) readOverviewCycle(ctx context.Context, tx *sql.Tx, agent *AgentDeclaration) (*OverviewCycle, error) {
	out := &OverviewCycle{}
	// 区分の導出は実装の作業の動きを見るので、振り返りの側の周は数えない。
	locks, err := loadCycleLocks(ctx, tx, []string{cycleLockName, cycleExecLockName, cyclePlanLockName})
	if err != nil {
		return nil, err
	}
	if len(liveLocks(locks, s.currentTime(), s.lockStaleThreshold())) > 0 {
		out.Running = true
		out.MaxParallelRuns = defaultMaxParallelRuns
		if agent != nil && agent.MaxParallelRuns > 0 {
			out.MaxParallelRuns = agent.MaxParallelRuns
		}
		if out.ActiveRuns, err = activeDelegationCount(ctx, tx); err != nil {
			return nil, err
		}
	}
	ended, err := scanOptionalCycle(tx.QueryRowContext(ctx, cycleSelectColumns+` WHERE ended_at IS NOT NULL AND COALESCE(side, '') <> ? AND `+notIndividualOpFilter+` ORDER BY id DESC LIMIT 1`, string(CycleSideRetro)))
	if err != nil {
		return nil, err
	}
	if ended != nil && ended.EndReason != "" {
		er := CycleEndReason(ended.EndReason)
		out.LastEndReason = &er
	}
	return out, nil
}

// progressSource は 1 課題の区分の導出の材料のうち、タスクに関わるもの（ストアから読んだまま）。
type progressSource struct {
	total, done, unfinished int
	// runningTasks は、走っている（契約の実行のステップが running の）着手済みタスクの数。step はいちばん最近始まったステップ（無ければ nil）。
	runningTasks int
	step         *ProgressStep
}

// countShownPlanTasks は課題 cid の、いま表示している計画の版のタスクの数（total は取り消し〔cancelled〕を除く全件、done は done の件数、
// unfinished は total のうち done でないもの）を数える。表示する版が無ければ ok が偽。進みの導出と、問いの用意した文が同じ数え方を使う。
func countShownPlanTasks(ctx context.Context, tx *sql.Tx, cid int64) (total, done int, ok bool, err error) {
	total, done, _, _, ok, err = countShownPlanTasksDetail(ctx, tx, cid)
	return total, done, ok, err
}

func countShownPlanTasksDetail(ctx context.Context, tx *sql.Tx, cid int64) (total, done, unfinished int, version int64, ok bool, err error) {
	version, ok, err = shownPlanVersion(ctx, tx, cid)
	if err != nil || !ok {
		return 0, 0, 0, 0, false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT status, COUNT(*) FROM task WHERE challenge_id = ? AND plan_version = ? GROUP BY status`, cid, version)
	if err != nil {
		return 0, 0, 0, 0, false, err
	}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			_ = rows.Close()
			return 0, 0, 0, 0, false, err
		}
		switch TaskStatus(st) {
		case TaskStatusCancelled:
		case TaskStatusDone:
			total += n
			done += n
		default:
			total += n
			unfinished += n
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, 0, 0, 0, false, err
	}
	_ = rows.Close()
	return total, done, unfinished, version, true, nil
}

func (s *Store) loadProgressSource(ctx context.Context, tx *sql.Tx, cid int64) (*progressSource, error) {
	total, done, unfinished, version, ok, err := countShownPlanTasksDetail(ctx, tx, cid)
	if err != nil || !ok {
		return nil, err
	}
	src := &progressSource{total: total, done: done, unfinished: unfinished}
	srows, err := tx.QueryContext(ctx, `SELECT cr.task_id, st.step, st.attempt FROM contract_run_step st
		JOIN contract_run cr ON cr.id = st.contract_run_id JOIN task t ON t.id = cr.task_id AND t.challenge_id = cr.challenge_id
		WHERE cr.challenge_id = ? AND cr.kind = ? AND cr.ended_at IS NULL AND st.state = 'running'
		  AND t.plan_version = ? AND t.status IN (?, ?)
		ORDER BY st.started_at DESC, st.id DESC`, cid, contractRunKindTask, version, string(TaskStatusInProgress), string(TaskStatusVerifying))
	if err != nil {
		return nil, err
	}
	defer func() { _ = srows.Close() }()
	seen := map[int64]bool{}
	for srows.Next() {
		var tid int64
		var step string
		var attempt int
		if err := srows.Scan(&tid, &step, &attempt); err != nil {
			return nil, err
		}
		if src.step == nil {
			src.step = &ProgressStep{ID: step, Attempt: attempt}
		}
		seen[tid] = true
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	src.runningTasks = len(seen)
	if src.step != nil {
		src.step.OtherRunningTasks = len(seen) - 1
	}
	return src, nil
}

// deriveProgress は課題の区分を、判定表を上から順に当てて導く純粋な導出（ストアに触れない）。card は deriveCard の結果、
// src は nil でもよい（タスクの材料が無い）。
func deriveProgress(c Challenge, card *Card, st *Overview, src *progressSource) *Progress {
	p := &Progress{}
	if c.Status == StatusDone || c.Status == StatusWithdrawn {
		return p
	}
	if st == nil {
		st = &Overview{}
	}
	set := func(cat ProgressCategory) *Progress { p.Category = &cat; return p }
	has := func(m CardModifier) bool {
		for _, x := range card.Modifiers {
			if x == m {
				return true
			}
		}
		return false
	}
	taskRunning := card.Activity != nil && (card.Activity.Kind == TaskActivityAIWorking || card.Activity.Kind == TaskActivityMachine)
	if src != nil && (taskRunning || src.runningTasks > 0) && src.total > 0 {
		p.HasTasks, p.TasksDone, p.TasksTotal = true, src.done, src.total
		p.Step = src.step
	}

	// 1. 状態を読めない。
	if has(CardModifierUnresponsive) || (card.Activity != nil && card.Activity.Kind == TaskActivityUnconfirmed) {
		return set(ProgressUnknown)
	}
	// 2. 横断の待ち（needs_human）に入っている。
	if inNeedsHuman(c.ID, card, st) {
		return set(ProgressAwaitingHuman)
	}
	// 3. 親のエージェントの番・スーパーバイザーが確認中。
	for _, x := range st.ParentAgentChallenges {
		if x.ID == c.ID {
			p.AIHandling = true
			return set(ProgressInProgress)
		}
	}
	for _, x := range st.SupervisorCheckingChallenges {
		if x.ID == c.ID {
			p.AIHandling = true
			return set(ProgressInProgress)
		}
	}
	// 4. サイクルが走っておらず、使用量の上限か予算で終わっていて、済んでいないタスクがある。
	cyc := st.Cycle
	if cyc != nil && !cyc.Running && cyc.LastEndReason != nil && src != nil && src.unfinished > 0 &&
		(*cyc.LastEndReason == CycleEndRateLimited || *cyc.LastEndReason == CycleEndBudget) {
		r := *cyc.LastEndReason
		p.StopReason = &r
		return set(ProgressStopped)
	}
	// 5. タスクが走っている・CI の結果待ち・検証中。
	if taskRunning || has(CardModifierRunning) || has(CardModifierWaitingCI) || c.Status == StatusVerifying {
		return set(ProgressInProgress)
	}
	// 8. 優先度 P4 は AI からは進めない。順番待ちにも「AI が計画を作っている」にも入れないので、7・6 より前で採る
	// （走っている実行・検証・CI 待ち〔1〜5〕は止めないので、それらの後）。
	if priorityStopsAuto(c.Priority) {
		p.AIBlocked = true
		return p
	}
	// 6. 未分類・分類済は区分に入れない。
	if c.Status == StatusUnclassified || c.Status == StatusClassified {
		p.Planning = true
		return p
	}
	// 7. 前提の課題が済んでいない・同時に走らせる枠が埋まっている。
	if len(st.UnmetDependencies[c.ID]) > 0 {
		r := QueuedUnmetDependencies
		p.QueuedReason = &r
		return set(ProgressQueued)
	}
	if cyc != nil && cyc.Running && cyc.MaxParallelRuns > 0 && cyc.ActiveRuns >= cyc.MaxParallelRuns {
		r := QueuedSlotsFull
		p.QueuedReason = &r
		return set(ProgressQueued)
	}
	// 着手済み（in_progress）で、いま走っていないだけ。次の周で進むので進行中。
	return set(ProgressInProgress)
}

// inNeedsHuman は課題が横断の待ち（status.needs_human）に入っているかを返す。入れないもの（いま承認できない不可逆な操作・
// 通知だけの食い違い・循環だけの食い違い）はカードの導出と同じ規則で除く。
func inNeedsHuman(id string, card *Card, st *Overview) bool {
	for _, c := range st.NeedsHumanChallenges {
		if c.ID == id {
			return true
		}
	}
	// 対応待ち・承認待ち以外の待ち（振り分け・予算・不可逆な操作・食い違い・スロット）はカードの操作と同じ導出。
	for _, a := range card.NextHumanActions {
		switch a {
		case CardActionTriage, CardActionIncreaseBudget, CardActionApproveOperation, CardActionReviewDiscrepancy, CardActionClearSlot:
			return true
		}
	}
	return false
}
