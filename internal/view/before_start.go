package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは GET …/before-start-metrics の形（docs/features/before-start-evaluation.md の「API」）を置く。
// 割合と画面の言葉は画面が作る。変更が 1 つも無いときは、changes は空の配列、selected・before・after は null。

// BeforeStartChangeItem はまとめた変更に含まれる変わったもの 1 つ。kind は flywheel_update・user_document・agent_customized、
// target は spec_draft・planner・chat。path は利用者の文書のほかは null。
type BeforeStartChangeItem struct {
	Kind   string  `json:"kind"`
	Path   *string `json:"path"`
	Target string  `json:"target"`
}

// BeforeStartChange は同じ日の変更を 1 つにまとめたもの。date はローカルの日付（YYYY-MM-DD）。
type BeforeStartChange struct {
	Date  string                  `json:"date"`
	Items []BeforeStartChangeItem `json:"items"`
}

// BeforeStartReasons は理由ごとの件数。
type BeforeStartReasons struct {
	HardToUse      int `json:"hard_to_use"`
	NotEnough      int `json:"not_enough"`
	TooMuch        int `json:"too_much"`
	WrongDirection int `json:"wrong_direction"`
}

// BeforeStartReference は参考の数字（docs/features/before-start-evaluation.md の「6. 参考の数字」）。
// どの値も、記録のある課題が無いとき null。費用は USD、待機時間は時間、ほかは回・件・項目の数。割合と画面の言葉は画面が作る。
type BeforeStartReference struct {
	ChatCostUSD            *float64 `json:"chat_cost_usd"`
	CriteriaCount          *float64 `json:"criteria_count"`
	CriteriaPerRequestItem *float64 `json:"criteria_per_request_item"`
	DecisionChanges        *float64 `json:"decision_changes"`
	DraftAndPlanCostUSD    *float64 `json:"draft_and_plan_cost_usd"`
	DraftAttempts          *float64 `json:"draft_attempts"`
	DraftQuestions         *float64 `json:"draft_questions"`
	PlanRejections         *float64 `json:"plan_rejections"`
	Replans                *float64 `json:"replans"`
	RequestDifferences     *float64 `json:"request_differences"`
	WaitHours              *float64 `json:"wait_hours"`
}

// BeforeStartSide は前か後の組の集計。count は組に入った課題の数、answered はいま完了していて答えのある課題の数。
type BeforeStartSide struct {
	Answered int                `json:"answered"`
	Count    int                `json:"count"`
	Fair     int                `json:"fair"`
	Good     int                `json:"good"`
	Poor     int                `json:"poor"`
	Reasons  BeforeStartReasons `json:"reasons"`
	// Reference は参考の数字。
	Reference BeforeStartReference `json:"reference"`
}

// BeforeStartMetricsResponse は GET …/before-start-metrics の成功の本文。changes は新しい順。
type BeforeStartMetricsResponse struct {
	After    *BeforeStartSide    `json:"after"`
	Before   *BeforeStartSide    `json:"before"`
	Changes  []BeforeStartChange `json:"changes"`
	Selected *BeforeStartChange  `json:"selected"`
}

func fromBeforeStartChange(c core.BeforeStartChange) BeforeStartChange {
	items := make([]BeforeStartChangeItem, 0, len(c.Items))
	for _, it := range c.Items {
		items = append(items, BeforeStartChangeItem{Kind: string(it.Kind), Path: it.Path, Target: string(it.Target)})
	}
	return BeforeStartChange{Date: c.Date, Items: items}
}

func fromBeforeStartSide(s *core.BeforeStartSide) *BeforeStartSide {
	if s == nil {
		return nil
	}
	return &BeforeStartSide{
		Answered: s.Answered, Count: s.Count, Fair: s.Fair, Good: s.Good, Poor: s.Poor,
		Reasons: BeforeStartReasons{
			HardToUse:      s.Reasons[core.SurveyReasonHardToUse],
			NotEnough:      s.Reasons[core.SurveyReasonNotEnough],
			TooMuch:        s.Reasons[core.SurveyReasonTooMuch],
			WrongDirection: s.Reasons[core.SurveyReasonWrongDirection],
		},
		Reference: BeforeStartReference{
			ChatCostUSD:            s.Reference[core.ReferenceChatCostUSD],
			CriteriaCount:          s.Reference[core.ReferenceCriteriaCount],
			CriteriaPerRequestItem: s.Reference[core.ReferenceCriteriaPerItem],
			DecisionChanges:        s.Reference[core.ReferenceDecisionChanges],
			DraftAndPlanCostUSD:    s.Reference[core.ReferenceDraftAndPlanCostUSD],
			DraftAttempts:          s.Reference[core.ReferenceDraftAttempts],
			DraftQuestions:         s.Reference[core.ReferenceDraftQuestions],
			PlanRejections:         s.Reference[core.ReferencePlanRejections],
			Replans:                s.Reference[core.ReferenceReplans],
			RequestDifferences:     s.Reference[core.ReferenceRequestDifferences],
			WaitHours:              s.Reference[core.ReferenceWaitHours],
		},
	}
}

// FromBeforeStartMetrics は core の集計を応答の形へ写す。
func FromBeforeStartMetrics(m *core.BeforeStartMetrics) BeforeStartMetricsResponse {
	out := BeforeStartMetricsResponse{Changes: make([]BeforeStartChange, 0, len(m.Changes))}
	for _, c := range m.Changes {
		out.Changes = append(out.Changes, fromBeforeStartChange(c))
	}
	if m.Selected != nil {
		sel := fromBeforeStartChange(*m.Selected)
		out.Selected = &sel
	}
	out.Before = fromBeforeStartSide(m.Before)
	out.After = fromBeforeStartSide(m.After)
	return out
}
