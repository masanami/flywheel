package core

import (
	"context"
	"database/sql"
)

// TaskBudget はタスク 1 件の枠と使った額（USD）。
type TaskBudget struct {
	TaskID           string
	Status           TaskStatus
	ImplUSD          float64
	ReviewUSD        float64
	SpentUSD         float64
	ImplRemainingUSD float64
	// Known が false のとき、枠を決められなかった（記録の値が空で、見直し前の決め方の値も引けない）。
	Known bool
}

// ChallengeBudget は課題の見込み（取りやめでないタスクの枠の合計）・承認した上限・使った額（取りやめのタスクを含む）。
type ChallengeBudget struct {
	ImplEstimateUSD   float64
	ReviewEstimateUSD float64
	// EstimateKnown が false のとき、見込みを決められなかった（タスクが無い・枠を決められないタスクがある）。
	EstimateKnown bool
	// LimitUSD は課題の上限（実装の枠とレビュー対応の枠を足した 1 つの額）。記録の無い課題は見込みと同じ額。
	// LimitKnown が false のとき（見込みが不明のとき）は決められない。
	LimitUSD   float64
	LimitKnown bool
	// LimitReason は上限の理由（計画の承認で記録した値）。記録が無ければ nil。
	LimitReason    *string
	ImplSpentUSD   float64
	ReviewSpentUSD float64
	Tasks          []TaskBudget
}

// GetChallengeBudget は課題のタスクごとの枠・使った額と、課題の見込み・上限・使った額を返す。agent は枠の記録が空の
// 過去のタスクの、見直し前の決め方の値を引くために使う（nil 可）。本番の読み口（課題の詳細の予算・`flywheel budget` の①・
// 委譲の起動の検査）が使う読み取りの部品（loadTaskBudgets・taskRemaining・challengeBudgetLimit・effectiveBudgetLimit・
// loadChallengeSpent・loadTaskBucketSpend）を、試験が値を突き合わせるために 1 つの読み取りにまとめたもの（本番からは呼ばない）。
func (s *Store) GetChallengeBudget(ctx context.Context, challengeID string, agent *AgentDeclaration) (*ChallengeBudget, error) {
	cid, ok := parseChallengeID(challengeID)
	if !ok {
		return nil, ErrNotFound
	}
	var out ChallengeBudget
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		if _, err := loadChallenge(ctx, tx, cid); err != nil {
			return err
		}
		bs, err := loadTaskBudgets(ctx, tx, cid, agent)
		if err != nil {
			return err
		}
		est, known := sumTaskBudgets(bs)
		if known {
			out.EstimateKnown = true
			out.ImplEstimateUSD, out.ReviewEstimateUSD = microsToUSD(est.Impl), microsToUSD(est.Review)
		}
		recorded, reason, err := challengeBudgetLimit(ctx, tx, cid)
		if err != nil {
			return err
		}
		if lim, ok := effectiveBudgetLimit(est, known, recorded); ok {
			out.LimitKnown, out.LimitUSD = true, microsToUSD(lim)
		}
		if recorded != nil {
			out.LimitReason = reason
		}
		sp, err := loadChallengeSpent(ctx, tx, cid)
		if err != nil {
			return err
		}
		out.ImplSpentUSD, out.ReviewSpentUSD = microsToUSD(sp.Impl), microsToUSD(sp.Review)
		for _, b := range bs {
			tsp, err := loadTaskBucketSpend(ctx, tx, b.TaskID, b.PlanVersion)
			if err != nil {
				return err
			}
			tb := TaskBudget{
				TaskID: formatTaskID(b.TaskID), Status: b.Status, Known: b.Known,
				ImplUSD: microsToUSD(b.Impl), ReviewUSD: microsToUSD(b.Review),
				SpentUSD: microsToUSD(tsp.Impl + tsp.Review),
			}
			if b.Known {
				rem, err := taskRemaining(ctx, tx, cid, b, bs)
				if err != nil {
					return err
				}
				tb.ImplRemainingUSD = microsToUSD(rem.Impl)
			}
			out.Tasks = append(out.Tasks, tb)
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &out, nil
}
