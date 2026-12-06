package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは目標（エージェントごとの文と任意の期限）の JSON の形を持つ。`goal list|add|edit|withdraw --json` が共有する。

// Goal は目標 1 件。due_date（YYYY-MM-DD）・withdraw_reason・withdrawn_at は無ければ null。
type Goal struct {
	CreatedAt      string  `json:"created_at"`
	DueDate        *string `json:"due_date"`
	ID             string  `json:"id"`
	Statement      string  `json:"statement"`
	Status         string  `json:"status"`
	UpdatedAt      string  `json:"updated_at"`
	WithdrawReason *string `json:"withdraw_reason"`
	WithdrawnAt    *string `json:"withdrawn_at"`
}

// GoalResponse は `goal add`・`goal edit`・`goal withdraw` の成功の形。
type GoalResponse struct {
	Goal Goal `json:"goal"`
}

// GoalAddRequest は `POST …/goals/add` の本文。due_date は YYYY-MM-DD で、空は期限なし。成功の本文は GoalResponse。
type GoalAddRequest struct {
	DueDate   string `json:"due_date"`
	Statement string `json:"statement"`
}

// GoalEditRequest は `POST …/goals/{id}/edit` の本文。文と期限の両方を送り（期限の空は期限を外す）、
// expected_updated_at は読んだ時点の目標の updated_at（空では送れない。違えば 409 で上書きしない）。成功の本文は GoalResponse。
type GoalEditRequest struct {
	DueDate           string `json:"due_date"`
	ExpectedUpdatedAt string `json:"expected_updated_at"`
	Statement         string `json:"statement"`
}

// GoalWithdrawRequest は `POST …/goals/{id}/withdraw` の本文。reason は取り下げる理由（空では送れない）、
// expected_updated_at は GoalEditRequest と同じ。成功の本文は GoalResponse。
type GoalWithdrawRequest struct {
	ExpectedUpdatedAt string `json:"expected_updated_at"`
	Reason            string `json:"reason"`
}

// GoalListResponse は `goal list` の成功の形。
type GoalListResponse struct {
	Goals []Goal `json:"goals"`
}

// FromGoal は目標 1 件を変換する。
func FromGoal(g core.Goal) Goal {
	out := Goal{
		CreatedAt: FormatTimestamp(g.CreatedAt), DueDate: g.DueDate, ID: g.ID, Statement: g.Statement,
		Status: string(g.Status), UpdatedAt: FormatTimestamp(g.UpdatedAt), WithdrawReason: g.WithdrawReason,
	}
	if g.WithdrawnAt != nil {
		s := FormatTimestamp(*g.WithdrawnAt)
		out.WithdrawnAt = &s
	}
	return out
}

// FromGoalResponse は目標 1 件を GoalResponse へ変換する。
func FromGoalResponse(g core.Goal) GoalResponse { return GoalResponse{Goal: FromGoal(g)} }

// FromGoalList は目標の一覧を GoalListResponse へ変換する（空でも `[]`）。
func FromGoalList(gs []core.Goal) GoalListResponse {
	out := make([]Goal, 0, len(gs))
	for _, g := range gs {
		out = append(out, FromGoal(g))
	}
	return GoalListResponse{Goals: out}
}

// ChallengeGoalResponse は `goal attach`・`goal detach` の成功の形（付けた・外したつながり）。
type ChallengeGoalResponse struct {
	Attached    bool   `json:"attached"`
	ChallengeID string `json:"challenge_id"`
	GoalID      string `json:"goal_id"`
}

// FromChallengeGoalResponse は付ける（attached=true）・外す（false）の結果を変換する。
func FromChallengeGoalResponse(challengeID, goalID string, attached bool) ChallengeGoalResponse {
	return ChallengeGoalResponse{Attached: attached, ChallengeID: challengeID, GoalID: goalID}
}

// FromGoals は目標の一覧を変換する（空でも `[]`。課題の goals の欄が使う）。
func FromGoals(gs []core.Goal) []Goal {
	out := make([]Goal, 0, len(gs))
	for _, g := range gs {
		out = append(out, FromGoal(g))
	}
	return out
}
