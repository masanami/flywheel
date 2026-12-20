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

// BeforeStartSide は前か後の組の集計。count は組に入った課題の数、answered はいま完了していて答えのある課題の数。
type BeforeStartSide struct {
	Answered int                `json:"answered"`
	Count    int                `json:"count"`
	Fair     int                `json:"fair"`
	Good     int                `json:"good"`
	Poor     int                `json:"poor"`
	Reasons  BeforeStartReasons `json:"reasons"`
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
