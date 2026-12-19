package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは SV の仮決めの JSON の形を持つ（docs/features/supervisor-provisional-decisions.md）。
// CLI の `flywheel provisional list --json` と、サーバーの GET /api/v1/workspaces/{name}/provisional-decisions が共有する。

// ProvisionalDecision は未確認の見てほしいものの一覧の要素（既定）。
type ProvisionalDecision struct {
	// Alternatives は選ばなかった案の並び（無ければ空の配列）。
	Alternatives []string          `json:"alternatives"`
	Basis        []SupervisorBasis `json:"basis"`
	// ByRecommendation は、任せるモードで推奨と同じ答えとして、根拠の件数の検査を外して受けた答えの仮決めなら真。
	ByRecommendation bool   `json:"by_recommendation"`
	ChallengeID      string `json:"challenge_id"`
	// ChallengeStatus はその課題のいまの状態。
	ChallengeStatus string `json:"challenge_status"`
	ChallengeTitle  string `json:"challenge_title"`
	Decision        string `json:"decision"`
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	// QuestionIndex は answer では対処の記録の questions の中の順番（0 始まり）。ほかの種類では null。
	QuestionIndex *int `json:"question_index"`
	// Questions は確かめるときに読む、何についての判断かの文の並び。
	Questions []string `json:"questions"`
	// Reason はそう決めた理由（無ければ空文字）。
	Reason     string `json:"reason"`
	RecordedAt string `json:"recorded_at"`
	// ReviewClass は区分。review（見てほしいもの）か record_only（記録だけのもの）。
	ReviewClass string `json:"review_class"`
	// Summary は何をどう決めたかの 1 行。
	Summary string `json:"summary"`
	// SupervisorActionID は元の対処の記録（supervisor_action）の ID。
	SupervisorActionID int64 `json:"supervisor_action_id"`
	// TaskID はタスクを指さない対処では null。
	TaskID *string `json:"task_id"`
}

// ProvisionalDecisionWithStatus は `--all`（確かめ済みを含む）の一覧の要素。ProvisionalDecision のキーに、確かめの状態と確かめた記録が付く
// （未確認では確かめに関する値が null。confirmed_session・confirmed_quote は方式 relayed のときだけ）。
type ProvisionalDecisionWithStatus struct {
	Alternatives     []string          `json:"alternatives"`
	Basis            []SupervisorBasis `json:"basis"`
	ByRecommendation bool              `json:"by_recommendation"`
	ChallengeID      string            `json:"challenge_id"`
	ChallengeStatus  string            `json:"challenge_status"`
	ChallengeTitle   string            `json:"challenge_title"`
	ConfirmedAt      *string           `json:"confirmed_at"`
	ConfirmedMethod  *string           `json:"confirmed_method"`
	ConfirmedQuote   *string           `json:"confirmed_quote"`
	ConfirmedRoute   *string           `json:"confirmed_route"`
	ConfirmedSession *string           `json:"confirmed_session"`
	// CorrectionChallengeID は直しの課題を作ったとき（correction_effect が new_challenge）の課題の ID。直していなければ null。
	CorrectionChallengeID *string `json:"correction_challenge_id"`
	// CorrectionEffect は直した後の操作（replan・new_challenge・none）。直していなければ null。
	CorrectionEffect *string `json:"correction_effect"`
	// CorrectionText は直しの文（入力のまま）。直していなければ null。
	CorrectionText *string  `json:"correction_text"`
	Decision       string   `json:"decision"`
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	QuestionIndex  *int     `json:"question_index"`
	Questions      []string `json:"questions"`
	Reason         string   `json:"reason"`
	RecordedAt     string   `json:"recorded_at"`
	ReviewClass    string   `json:"review_class"`
	// Status は pending（未確認）・confirmed（認めた）・corrected（直した）。
	Status             string  `json:"status"`
	Summary            string  `json:"summary"`
	SupervisorActionID int64   `json:"supervisor_action_id"`
	TaskID             *string `json:"task_id"`
}

// ProvisionalDecisionResponse は `flywheel provisional confirm`・`correct` の成功の形（単一のエンティティは、そのエンティティ名のキーの下に置く）。
type ProvisionalDecisionResponse struct {
	ProvisionalDecision ProvisionalDecisionWithStatus `json:"provisional_decision"`
}

// ProvisionalDecisionsResponse は GET …/provisional-decisions（既定）の本文。
type ProvisionalDecisionsResponse struct {
	ProvisionalDecisions []ProvisionalDecision `json:"provisional_decisions"`
}

// ProvisionalDecisionsAllResponse は GET …/provisional-decisions?all=true の本文。
type ProvisionalDecisionsAllResponse struct {
	ProvisionalDecisions []ProvisionalDecisionWithStatus `json:"provisional_decisions"`
}

// ProvisionalConfirmRequest は POST …/provisional-decisions/confirm の本文（課題の ID と、見せた仮決めの ID の組）。
type ProvisionalConfirmRequest struct {
	ChallengeID    string   `json:"challenge_id"`
	ProvisionalIDs []string `json:"provisional_ids"`
}

// ProvisionalConfirmResponse は POST …/provisional-decisions/confirm の成功の本文（認めた後の要素を ID の順に）。
type ProvisionalConfirmResponse struct {
	ProvisionalDecisions []ProvisionalDecisionWithStatus `json:"provisional_decisions"`
}

// ProvisionalCorrectRequest は POST …/provisional-decisions/{id}/correct の本文（直しの文）。
type ProvisionalCorrectRequest struct {
	Text string `json:"text"`
}

func provisionalBasis(in []core.SupervisorBasis) []SupervisorBasis {
	out := make([]SupervisorBasis, 0, len(in))
	for _, b := range in {
		out = append(out, SupervisorBasis{Locator: b.Locator, Path: b.Path})
	}
	return out
}

func provisionalQuestions(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// FromProvisionalDecision は仮決め 1 件を、既定の一覧の要素へ変換する。
func FromProvisionalDecision(d core.ProvisionalDecision) ProvisionalDecision {
	return ProvisionalDecision{
		Alternatives: provisionalQuestions(d.Alternatives),
		Basis:        provisionalBasis(d.Basis), ByRecommendation: d.ByRecommendation, ChallengeID: d.ChallengeID, ChallengeStatus: string(d.ChallengeStatus),
		ChallengeTitle: d.ChallengeTitle, Decision: d.Decision, ID: d.ID,
		Kind: string(d.Kind), QuestionIndex: d.QuestionIndex, Questions: provisionalQuestions(d.Questions), Reason: d.Reason,
		RecordedAt: FormatTimestamp(d.RecordedAt), ReviewClass: string(d.ReviewClass), Summary: d.Summary, SupervisorActionID: d.SupervisorActionID, TaskID: d.TaskID,
	}
}

// FromProvisionalDecisionWithStatus は仮決め 1 件を、`--all` の一覧の要素へ変換する。
func FromProvisionalDecisionWithStatus(d core.ProvisionalDecision) ProvisionalDecisionWithStatus {
	var at *string
	if d.ConfirmedAt != nil {
		v := FormatTimestamp(*d.ConfirmedAt)
		at = &v
	}
	var effect *string
	if d.CorrectionEffect != nil {
		v := string(*d.CorrectionEffect)
		effect = &v
	}
	return ProvisionalDecisionWithStatus{
		Alternatives: provisionalQuestions(d.Alternatives),
		Basis:        provisionalBasis(d.Basis), ByRecommendation: d.ByRecommendation, ChallengeID: d.ChallengeID, ChallengeStatus: string(d.ChallengeStatus), ChallengeTitle: d.ChallengeTitle,
		ConfirmedAt: at, ConfirmedMethod: d.ConfirmedMethod, ConfirmedQuote: d.ConfirmedQuote, ConfirmedRoute: d.ConfirmedRoute, ConfirmedSession: d.ConfirmedSession,
		CorrectionChallengeID: d.CorrectionChallengeID, CorrectionEffect: effect, CorrectionText: d.CorrectionText,
		Decision: d.Decision, ID: d.ID, Kind: string(d.Kind), QuestionIndex: d.QuestionIndex, Questions: provisionalQuestions(d.Questions), Reason: d.Reason,
		RecordedAt: FormatTimestamp(d.RecordedAt), ReviewClass: string(d.ReviewClass), Status: string(d.Status), Summary: d.Summary, SupervisorActionID: d.SupervisorActionID, TaskID: d.TaskID,
	}
}

// FromProvisionalDecisions は既定の一覧を変換する（無ければ空の配列）。CLI と API はこの関数だけを使う（同じ値を保つ要）。
func FromProvisionalDecisions(ds []core.ProvisionalDecision) []ProvisionalDecision {
	out := make([]ProvisionalDecision, 0, len(ds))
	for _, d := range ds {
		out = append(out, FromProvisionalDecision(d))
	}
	return out
}

// FromProvisionalDecisionsAll は `--all` の一覧を変換する（無ければ空の配列）。
func FromProvisionalDecisionsAll(ds []core.ProvisionalDecision) []ProvisionalDecisionWithStatus {
	out := make([]ProvisionalDecisionWithStatus, 0, len(ds))
	for _, d := range ds {
		out = append(out, FromProvisionalDecisionWithStatus(d))
	}
	return out
}
