package core

// このファイルは、承認済みの計画の実装の枠と 1 回の実行の上限（max_run_budget_usd）との比べを持つ
// （docs/features/settings-apply-to-running-cycle.md §上限と比べる額・§承認済みの計画の、起動前の検査）。
// 比べる所は、委譲の候補を集める所（loadPlanCandidates）・起動の直前（loadDelegationContextForTask）・契約のコマンドの
// 作業場所を決める所（contractRepoWorkDir）・枠が空くのを待った後（recheckPlanRunLimit）で、どれもここの関数を通る。
// 新しく作った計画の検査（validateJ2OutputReason）には掛からない。

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// planRunLimitTask は計画の版のタスク 1 件の、比べるために読む事実。
type planRunLimitTask struct {
	ID     int64
	Key    string
	Status TaskStatus
	// ImplMicros は承認のときにタスクへ記録した実装の枠（nil は記録が無い古いタスク）。
	ImplMicros *int64
}

// planRunLimitFacts は課題の、承認済みの計画の版のタスクと、その版で人が枠を置き直したかの事実。
type planRunLimitFacts struct {
	Tasks []planRunLimitTask
	// ReplacedTasks は、予算の承認の記録（kind が budget・decision が approved・limit_only が 0）が指すタスク。
	ReplacedTasks map[int64]bool
	// ReplacedPlan は、タスクを指さない古い予算の承認の記録が、この計画の版を指しているか。
	ReplacedPlan bool
}

// loadPlanRunLimitFacts は課題 cid の計画の版 planVersion のタスクと、枠の置き直しの記録を読む。
// 置き直しの探し方は loadTaskBucketSpend と同じ（タスクを指すもの、タスクを指さない古い記録は計画の版が同じもの。
// 課題の上限だけを変える記録は当たらない）。
func loadPlanRunLimitFacts(ctx context.Context, tx *sql.Tx, cid, planVersion int64) (planRunLimitFacts, error) {
	f := planRunLimitFacts{ReplacedTasks: map[int64]bool{}}
	rows, err := tx.QueryContext(ctx,
		`SELECT id, key, status, budget_impl_micros FROM task WHERE challenge_id = ? AND plan_version = ? ORDER BY id`, cid, planVersion)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var t planRunLimitTask
		var key, status sql.NullString
		var impl sql.NullInt64
		if err := rows.Scan(&t.ID, &key, &status, &impl); err != nil {
			_ = rows.Close()
			return f, err
		}
		t.Key, t.Status = key.String, TaskStatus(status.String)
		if impl.Valid {
			v := impl.Int64
			t.ImplMicros = &v
		}
		f.Tasks = append(f.Tasks, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return f, err
	}
	_ = rows.Close()

	arows, err := tx.QueryContext(ctx,
		`SELECT task_id, target_version FROM approval WHERE challenge_id = ? AND kind = ? AND decision = ? AND limit_only = 0`,
		cid, string(ApprovalKindBudget), string(ApprovalDecisionApproved))
	if err != nil {
		return f, err
	}
	defer func() { _ = arows.Close() }()
	for arows.Next() {
		var taskID, version sql.NullInt64
		if err := arows.Scan(&taskID, &version); err != nil {
			return f, err
		}
		if taskID.Valid {
			f.ReplacedTasks[taskID.Int64] = true
		} else if version.Valid && version.Int64 == planVersion {
			f.ReplacedPlan = true
		}
	}
	return f, arows.Err()
}

// planRunLimitBlock は 1 回の実行の上限を超えたタスク 1 件。
type planRunLimitBlock struct {
	TaskID     int64
	Key        string
	FrameMicro int64
	LimitUSD   float64
}

// planRunLimitDetailPrefix は、始めない理由の文の先頭（理由の種類を見分けるのに使う）。
const planRunLimitDetailPrefix = "実装の枠 "

// Detail は、始めない理由の文（枠の額・いまの上限・直し方・超えたタスク）。
func (b planRunLimitBlock) Detail() string {
	frame := formatUSDAmount(microsToUSD(b.FrameMicro))
	return fmt.Sprintf("実装の枠 %s USD が、いまの 1 回の実行の上限 %s USD を超えているので始めません。上限を %s USD 以上に戻すか、計画を作り直してください（対象のタスク: %s）",
		frame, formatUSDAmount(b.LimitUSD), frame, formatTaskID(b.TaskID))
}

// planRunLimitVerdict は計画の 1 件の、上限を超えたタスクの一覧と、計画のタスクの範囲。
type planRunLimitVerdict struct {
	// planTasks は計画の本文に書かれたタスクのうち、まだ終わっていないもの。1 つでも超えると、全部が始まらない。
	planTasks map[int64]bool
	exceeded  []planRunLimitBlock
}

// blocksFor はタスク taskID を始めない理由（超えたタスク）を返す。始めてよければ nil。
// 計画の本文のタスクは、計画のどれかが超えれば全部が対象。承認の後に足したタスクは、そのタスクが超えたときだけ。
func (v planRunLimitVerdict) blocksFor(taskID int64) []planRunLimitBlock {
	var out []planRunLimitBlock
	for _, b := range v.exceeded {
		if b.TaskID == taskID || (v.planTasks[taskID] && v.planTasks[b.TaskID]) {
			out = append(out, b)
		}
	}
	return out
}

// planRunLimitDetail は blocks の理由の文（超えたタスクごとの文を「／」でつなぐ）。
func planRunLimitDetail(blocks []planRunLimitBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		parts = append(parts, b.Detail())
	}
	return strings.Join(parts, "／")
}

// planRunLimitError は、承認済みの計画の実装の枠が 1 回の実行の上限を超えて始めないことを表す
// （ErrValidation として扱える。Detail は人が読む理由で、周の not_started の plan_unavailable の detail と同じ文）。
type planRunLimitError struct{ Detail string }

func (e *planRunLimitError) Error() string {
	return "core: validation failed: approved plan unavailable: " + e.Detail
}

func (e *planRunLimitError) Is(target error) bool { return target == ErrValidation }

// decidePlanRunLimit は計画 validated のタスクごとに「上限と比べる額」を決め、live の 1 回の実行の上限を超えるものを返す。
// 額は、上から順に当てはまる行で決める。
//  1. 計画に実装の枠の額が書かれている: その額（置き直していても変わらない）。
//  2. 計画に額が無く、いまの計画の版で人が枠を置き直した: 比べない。
//  3. 計画に額が無く、置き直しも無く、承認のときにタスクへ記録した額がある: 記録した額。
//  4. どこにも額が無い: いまの大きさごとの枠。
//
// 上限と同じ額は超えない。
func decidePlanRunLimit(f planRunLimitFacts, validated *j2ValidatedOutput, live *AgentDeclaration) planRunLimitVerdict {
	if live == nil {
		live = defaultAgentDeclaration()
	}
	limit := usdToMicros(live.MaxRunBudgetUSD)
	specTasks := map[string]j2Task{}
	for _, t := range validated.Tasks {
		specTasks[t.Key] = t
	}
	v := planRunLimitVerdict{planTasks: map[int64]bool{}}
	for _, t := range f.Tasks {
		st, inPlan := specTasks[t.Key]
		inPlan = inPlan && t.Key != ""
		// 済み・取りやめのタスクも、計画に額が書かれていれば数える（計画の全体に掛かるため、書かれた枠の 1 つが超えれば、
		// 残りの未着手のタスクも始めない）。額が書かれていない済みのタスクは数えない。
		if (t.Status == TaskStatusDone || t.Status == TaskStatusCancelled) && (!inPlan || (st.BudgetImplUSD == nil && validated.BudgetImplUSD == nil)) {
			continue
		}
		if inPlan {
			v.planTasks[t.ID] = true
		}
		var frame int64
		switch {
		case inPlan && st.BudgetImplUSD != nil:
			frame = usdToMicros(*st.BudgetImplUSD)
		case inPlan && validated.BudgetImplUSD != nil:
			frame = usdToMicros(*validated.BudgetImplUSD)
		case f.ReplacedTasks[t.ID] || f.ReplacedPlan:
			continue
		case t.ImplMicros != nil:
			frame = *t.ImplMicros
		default:
			pair, ok := live.SizeBudgetFor(validated.Size)
			if !ok {
				continue
			}
			frame = usdToMicros(pair.Impl)
		}
		if frame > limit {
			v.exceeded = append(v.exceeded, planRunLimitBlock{TaskID: t.ID, Key: t.Key, FrameMicro: frame, LimitUSD: live.MaxRunBudgetUSD})
		}
	}
	return v
}

// reloadAfterAdmit は、子を起動する委譲が枠の空きを待った後（許可の後）に、委譲の前提を読み直して返す
// （待つ間に変わった 1 回の実行の上限・大きさごとの枠を、比べと渡す枠の額の両方に効かせる）。超えていれば *planRunLimitError を返す。
func (s *Store) reloadAfterAdmit(ctx context.Context, in DelegateInput, ch Challenge, run *delegateRun, old *delegationContext) (*delegationContext, error) {
	dc, err := s.loadDelegationContextWith(ctx, in, ch, run.task(), true)
	if err != nil {
		return nil, err
	}
	dc.SpecDraft = old.SpecDraft
	return dc, nil
}

// planRunLimitErrorFor は verdict がタスク taskID を始めないなら *planRunLimitError を、始めてよければ nil を返す。
func planRunLimitErrorFor(v planRunLimitVerdict, taskID int64) error {
	if blocks := v.blocksFor(taskID); len(blocks) > 0 {
		return &planRunLimitError{Detail: planRunLimitDetail(blocks)}
	}
	return nil
}

// dedupePlanRunLimitBlocks は、同じタスクを重ねて数えた blocks（計画のタスクが複数あるとき）を 1 件ずつにする。
func dedupePlanRunLimitBlocks(blocks []planRunLimitBlock) []planRunLimitBlock {
	seen := map[int64]bool{}
	out := make([]planRunLimitBlock, 0, len(blocks))
	for _, b := range blocks {
		if !seen[b.TaskID] {
			seen[b.TaskID] = true
			out = append(out, b)
		}
	}
	return out
}
