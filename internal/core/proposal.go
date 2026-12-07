package core

// このファイルは「提案」（AI が人へ持ってくる新しい課題）の判定と、計画を作る前の関門を持つ。
// 要件は docs/features/proposal.md。
//
// 関門は自動の対象（ID を省いた plan --auto・サイクルの計画の段）だけに当てる。ID を指定した計画はオーナーの直接の指示なので
// 通し、その計画は上限に数えない。

import (
	"context"
	"database/sql"
)

// defaultProposalLimit は agent.json の proposal_limit の既定（計画の承認待ちに同時に並べる提案の数）。
const defaultProposalLimit = 5

// activityActionPlanDirect は、提案の課題の計画を、オーナーの直接の指示（ID の指定・手で本文を書いた計画）で作ったことの作業ログ。
// after の plan_version の版は上限に数えず、「提案」とも出さない。AI が作り直した新しい版は、この記録を持たないので元どおり提案。
const activityActionPlanDirect = "plan_direct"

// IsProposalSource は、出どころ src の課題が提案になりうるか（Issue と改修の提案）を返す。
func IsProposalSource(src ChallengeSource) bool {
	return src == ChallengeSourceIssue || src == ChallengeSourceImprovement
}

// proposalFacts は課題 1 件の提案の判定。
type proposalFacts struct {
	// Proposal は提案か。対話の欄で頼んで作った・取り込んだ課題は依頼なので含まない（後から Issue が結び付いても）。
	Proposal bool
	// AISelected は AI が自分で選んだ提案か（改修の提案と、AI が選んで取り込んだ Issue）。
	AISelected bool
}

func loadProposalFacts(ctx context.Context, tx *sql.Tx, cid int64) (proposalFacts, error) {
	var origin string
	var reqOrigin sql.NullString
	var hasBinding, askedInChat, autoIngested bool
	err := tx.QueryRowContext(ctx, `SELECT c.origin, r.origin,
		EXISTS(SELECT 1 FROM source_binding sb WHERE sb.challenge_id = c.id),
		EXISTS(SELECT 1 FROM chat_link cl WHERE cl.challenge_id = c.id AND cl.action IN (?, ?)),
		EXISTS(SELECT 1 FROM activity a WHERE a.entity = 'challenge' AND a.entity_id = c.id AND a.action = ?)
		FROM challenge c LEFT JOIN requirement r ON r.id = c.requirement_id WHERE c.id = ?`,
		string(chatLinkCreate), string(chatLinkIngest), activityActionIngestAuto, cid).Scan(&origin, &reqOrigin, &hasBinding, &askedInChat, &autoIngested)
	if err != nil {
		return proposalFacts{}, err
	}
	src := DeriveChallengeSource(ChallengeOrigin(origin), hasBinding, RequirementOrigin(reqOrigin.String))
	f := proposalFacts{Proposal: IsProposalSource(src) && !askedInChat}
	f.AISelected = f.Proposal && (src == ChallengeSourceImprovement || autoIngested)
	return f, nil
}

// recordPlanDirect は、課題 tc.id が提案なら、いま作った計画の版 version をオーナーの直接の指示の版として作業ログに残す。
func recordPlanDirect(ctx context.Context, tc *transitionCtx, version int) error {
	f, err := loadProposalFacts(ctx, tc.tx, tc.id)
	if err != nil || !f.Proposal {
		return err
	}
	return tc.rec.record("challenge", tc.id, activityActionPlanDirect, nil, map[string]any{"plan_version": version})
}

// latestPlanIsDirect は、課題 cid の最新の計画の版が、オーナーの直接の指示で作った版か（作業ログ plan_direct を持つか）を返す。
func latestPlanIsDirect(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var direct bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM activity a WHERE a.entity = 'challenge' AND a.entity_id = ? AND a.action = ?
		AND json_extract(a.after, '$.plan_version') = (SELECT MAX(p.version) FROM task_plan p WHERE p.challenge_id = ?))`,
		cid, activityActionPlanDirect, cid).Scan(&direct)
	return direct, err
}

// countWaitingProposals は上限に数える提案（計画の承認待ちの提案。オーナーの直接の指示で作った計画の版は除く）の数を返す。
func countWaitingProposals(ctx context.Context, tx *sql.Tx) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.id FROM challenge c WHERE c.status = ? AND NOT EXISTS(
		SELECT 1 FROM activity a WHERE a.entity = 'challenge' AND a.entity_id = c.id AND a.action = ?
		AND json_extract(a.after, '$.plan_version') = (SELECT MAX(p.version) FROM task_plan p WHERE p.challenge_id = c.id))`,
		string(StatusAwaitingPlanApproval), activityActionPlanDirect)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		f, err := loadProposalFacts(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		if f.Proposal {
			n++
		}
	}
	return n, nil
}

// proposalHeldBack は、分類済の課題 cid の計画を自動では作らずに待たせるかを返す。待たせるのは提案だけで、
// ① AI が自分で選んだ提案が、active の目標があるのにどれにも向いていないとき、
// ② 計画の承認待ちの提案が上限に達しているとき。
func proposalHeldBack(ctx context.Context, tx *sql.Tx, cid int64, agent *AgentDeclaration) (bool, error) {
	f, err := loadProposalFacts(ctx, tx, cid)
	if err != nil || !f.Proposal {
		return false, err
	}
	if f.AISelected {
		goals, err := loadActiveGoals(ctx, tx)
		if err != nil {
			return false, err
		}
		if len(goals) > 0 {
			onGoal, err := activeGoalChallengeSet(ctx, tx)
			if err != nil {
				return false, err
			}
			if !onGoal[cid] {
				return true, nil
			}
		}
	}
	limit := defaultProposalLimit
	if agent != nil && agent.ProposalLimit > 0 {
		limit = agent.ProposalLimit
	}
	n, err := countWaitingProposals(ctx, tx)
	return n >= limit, err
}

// loadProposalMarks は cs のうち、計画の承認待ちの提案の課題の ID の集合を返す（状況の応答の「提案か」）。
// 最新の版がオーナーの直接の指示（手で書いた計画・ID の指定）で作られた課題は、依頼なので含めない。
func loadProposalMarks(ctx context.Context, tx *sql.Tx, cs []Challenge) (map[string]bool, error) {
	out := map[string]bool{}
	for _, c := range cs {
		cid, ok := parseChallengeID(c.ID)
		if !ok || c.Status != StatusAwaitingPlanApproval {
			continue
		}
		f, err := loadProposalFacts(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		if !f.Proposal {
			continue
		}
		direct, err := latestPlanIsDirect(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		if !direct {
			out[c.ID] = true
		}
	}
	return out, nil
}
