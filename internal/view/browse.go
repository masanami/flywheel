package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは閲覧の API（docs/features/m4-ui-server.md §IF / API「閲覧の API」）が新しく
// 定めた応答の型を持つ。CLI の --json と同じ形の応答は view.go にある。

// Card は課題カードの面。Headline・Context は challenge の列と同じ値。SlotIDs は、スロットごとの直近の run がこの課題の run であるスロットの ID（API 専用。CLI の --json には出さない）。
type Card struct {
	Activity         *TaskActivity `json:"activity"`
	Context          *string       `json:"context"`
	Headline         *string       `json:"headline"`
	Modifiers        []string      `json:"modifiers"`
	NextHumanActions []string      `json:"next_human_actions"`
	Progress         *Progress     `json:"progress"`
	SlotIDs          []string      `json:"slot_ids"`
	State            string        `json:"state"`
}

// FromCard は core.Card を Card へ変換する（空でも `[]`）。
func FromCard(c *core.Card) Card {
	mods := make([]string, 0, len(c.Modifiers))
	for _, m := range c.Modifiers {
		mods = append(mods, string(m))
	}
	acts := make([]string, 0, len(c.NextHumanActions))
	for _, a := range c.NextHumanActions {
		acts = append(acts, string(a))
	}
	return Card{Activity: FromTaskActivity(c.Activity), Context: c.Context, Headline: c.Headline, Modifiers: mods, NextHumanActions: acts, Progress: FromProgress(c.Progress), SlotIDs: append([]string{}, c.SlotIDs...), State: string(c.State)}
}

// ChallengeCard は `GET …/challenges` の要素。Challenge の各キーに card を足した形。
type ChallengeCard struct {
	Card         Card    `json:"card"`
	Context      *string `json:"context"`
	CreatedAt    string  `json:"created_at"`
	Description  string  `json:"description"`
	DoneCriteria string  `json:"done_criteria"`
	// Goals は課題に付いた目標（目標の番号の昇順。取り下げた目標も含む。無ければ []）。
	Goals    []Goal  `json:"goals"`
	Headline *string `json:"headline"`
	ID       string  `json:"id"`
	// IssueNumber は取り込み元の Issue の番号（結び付きの無い課題は null）。
	IssueNumber *int    `json:"issue_number"`
	Priority    *string `json:"priority"`
	Reporter    string  `json:"reporter"`
	Status      string  `json:"status"`
	StatusLabel string  `json:"status_label"`
	Title       string  `json:"title"`
	UpdatedAt   string  `json:"updated_at"`
	Urgency     *string `json:"urgency"`
	Version     int     `json:"version"`
}

// FromChallengeCard は課題とそのカードを ChallengeCard へ変換する。
// issue は取り込み元の Issue の番号（結び付きが無ければ nil）。
func FromChallengeCard(c core.Challenge, card *core.Card, goals []core.Goal, issue *int) ChallengeCard {
	v := FromChallenge(c)
	return ChallengeCard{
		Card: FromCard(card), Context: v.Context, CreatedAt: v.CreatedAt, Description: v.Description, DoneCriteria: v.DoneCriteria,
		Goals: FromGoals(goals), Headline: v.Headline, ID: v.ID, IssueNumber: issue, Priority: v.Priority, Reporter: v.Reporter, Status: v.Status, StatusLabel: v.StatusLabel,
		Title: v.Title, UpdatedAt: v.UpdatedAt, Urgency: v.Urgency, Version: v.Version,
	}
}

// ListCardResponse は `GET …/challenges` の本文。
type ListCardResponse struct {
	Challenges []ChallengeCard `json:"challenges"`
}

// ShowCardResponse は `GET …/challenges/{id}` の本文。ShowResponse の最上位に card を足した形。
type ShowCardResponse struct {
	Additions         []TaskAddition        `json:"additions"`
	Approvals         []Approval            `json:"approvals"`
	Budget            Budget                `json:"budget"`
	Card              Card                  `json:"card"`
	Challenge         ShowChallenge         `json:"challenge"`
	ConflictFixes     []PassedConflictFix   `json:"conflict_fixes"`
	DirectCompletions []DirectCompletion    `json:"direct_completions"`
	Goals             []Goal                `json:"goals"`
	Holds             []Hold                `json:"holds"`
	IssueLifecycle    *core.IssueLifecycle  `json:"issue_lifecycle,omitempty"`
	ObservationGroups []RunObservationGroup `json:"observation_groups"`
	// OperationQuestions は課題の反映の操作に付いた問いと回答の履歴（ShowResponse と同じ値。無ければキーごと出さない）。
	OperationQuestions []OperationQuestion `json:"operation_questions,omitempty"`
	Operations         []Operation         `json:"operations"`
	Pairs              []StagePair         `json:"pairs"`
	Plans              []PlanDetail        `json:"plans"`
	// RequestDocument・Requirement・SliceSplit は ShowResponse と同じ値。
	RequestDocument *RequestDocument `json:"request_document"`
	Requirement     *Requirement     `json:"requirement"`
	Runs            []ShowRun        `json:"runs"`
	SliceSplit      *SliceSplit      `json:"slice_split"`
	SourceBinding   *SourceBinding   `json:"source_binding"`
	SourceChildren  []SourceChild    `json:"source_children"`
	Stages          Stages           `json:"stages"`
	// SupervisorActions・SupervisorHandsTaken は ShowResponse と同じ値。
	SupervisorActions    []SupervisorAction `json:"supervisor_actions"`
	SupervisorHandsTaken map[string]int     `json:"supervisor_hands_taken"`
	// Survey は完了の承認のアンケートの答え（無ければ null）。ShowResponse と同じ値。
	Survey  *CompletionSurvey `json:"survey"`
	Tasks   []Task            `json:"tasks"`
	Tree    TreeChallenge     `json:"tree"`
	Waiting Waiting           `json:"waiting"`
}

// ApprovedCardResponse は `POST …/challenges/{id}/approve` の本文（cycle を除く）。ShowCardResponse と同じキーと並びで、tree だけが
// null になりうる（承認が確定した後の課題のツリーの読み直しに失敗したとき。画面は次の読み直しでツリーを出す）。
type ApprovedCardResponse struct {
	Additions         []TaskAddition        `json:"additions"`
	Approvals         []Approval            `json:"approvals"`
	Budget            Budget                `json:"budget"`
	Card              Card                  `json:"card"`
	Challenge         ShowChallenge         `json:"challenge"`
	ConflictFixes     []PassedConflictFix   `json:"conflict_fixes"`
	DirectCompletions []DirectCompletion    `json:"direct_completions"`
	Goals             []Goal                `json:"goals"`
	Holds             []Hold                `json:"holds"`
	ObservationGroups []RunObservationGroup `json:"observation_groups"`
	Operations        []Operation           `json:"operations"`
	Pairs             []StagePair           `json:"pairs"`
	Plans             []PlanDetail          `json:"plans"`
	// RequestDocument・Requirement・SliceSplit は ShowResponse と同じ値。
	RequestDocument *RequestDocument `json:"request_document"`
	Requirement     *Requirement     `json:"requirement"`
	Runs            []ShowRun        `json:"runs"`
	SliceSplit      *SliceSplit      `json:"slice_split"`
	SourceBinding   *SourceBinding   `json:"source_binding"`
	SourceChildren  []SourceChild    `json:"source_children"`
	Stages          Stages           `json:"stages"`
	// SupervisorActions・SupervisorHandsTaken は ShowCardResponse と同じ値。
	SupervisorActions    []SupervisorAction `json:"supervisor_actions"`
	SupervisorHandsTaken map[string]int     `json:"supervisor_hands_taken"`
	Tasks                []Task             `json:"tasks"`
	Tree                 *TreeChallenge     `json:"tree"`
	Waiting              Waiting            `json:"waiting"`
}

// FromApprovedChallengeDetailCard は FromChallengeDetailCard の、ツリーが nil でもよい版。
func FromApprovedChallengeDetailCard(d *core.ChallengeDetail, card *core.Card, tree *core.TreeChallenge) ApprovedCardResponse {
	s := FromChallengeDetailCard(d, card, core.TreeChallenge{})
	out := ApprovedCardResponse{
		Additions: s.Additions, Approvals: s.Approvals, Budget: s.Budget, Card: s.Card, Challenge: s.Challenge, ConflictFixes: s.ConflictFixes,
		DirectCompletions: s.DirectCompletions, Goals: s.Goals, Holds: s.Holds, ObservationGroups: s.ObservationGroups, Operations: s.Operations, Pairs: s.Pairs, Plans: s.Plans,
		RequestDocument: s.RequestDocument, Requirement: s.Requirement, Runs: s.Runs, SliceSplit: s.SliceSplit, SourceBinding: s.SourceBinding, SourceChildren: s.SourceChildren, Stages: s.Stages,
		SupervisorActions: s.SupervisorActions, SupervisorHandsTaken: s.SupervisorHandsTaken, Tasks: s.Tasks, Waiting: s.Waiting,
	}
	if tree != nil {
		t := FromTreeChallenge(*tree)
		out.Tree = &t
	}
	return out
}

// WaitingChallenge は待っている相手の課題 1 件（status は課題の状態の値）。
type WaitingChallenge struct {
	ChallengeID string `json:"challenge_id"`
	Status      string `json:"status"`
	Title       string `json:"title"`
}

// Waiting は課題が待っている理由（API 専用。CLI の --json には出さない）。prerequisites はまだ終わっていない前提の課題で、
// ID の数の昇順。無ければ `[]`。
type Waiting struct {
	Prerequisites []WaitingChallenge `json:"prerequisites"`
}

func fromWaitingChallenges(ws []core.WaitingChallenge) []WaitingChallenge {
	out := make([]WaitingChallenge, 0, len(ws))
	for _, w := range ws {
		out = append(out, WaitingChallenge{ChallengeID: w.ChallengeID, Status: string(w.Status), Title: w.Title})
	}
	return out
}

// FromChallengeDetailCard は課題の全体像・そのカード・課題のツリーの要素を ShowCardResponse へ変換する。
func FromChallengeDetailCard(d *core.ChallengeDetail, card *core.Card, tree core.TreeChallenge) ShowCardResponse {
	s := FromChallengeDetail(d)
	return ShowCardResponse{
		IssueLifecycle: s.IssueLifecycle,
		Additions:      FromTaskAdditionsForScreen(d.Additions), Approvals: s.Approvals, Budget: s.Budget, Card: FromCard(card), Challenge: s.Challenge, ConflictFixes: s.ConflictFixes, DirectCompletions: s.DirectCompletions, Goals: s.Goals, Holds: FromHoldsForScreen(d.Holds), ObservationGroups: s.ObservationGroups,
		Operations: s.Operations, OperationQuestions: s.OperationQuestions, Pairs: s.Pairs, Plans: s.Plans, RequestDocument: s.RequestDocument, Requirement: s.Requirement, Runs: s.Runs, SliceSplit: s.SliceSplit, SourceBinding: s.SourceBinding, SourceChildren: s.SourceChildren, Stages: s.Stages,
		SupervisorActions: s.SupervisorActions, SupervisorHandsTaken: s.SupervisorHandsTaken, Survey: s.Survey,
		Tasks:   s.Tasks,
		Tree:    FromTreeChallenge(tree),
		Waiting: Waiting{Prerequisites: fromWaitingChallenges(d.Waiting.Prerequisites)},
	}
}

// WorkspaceNeedsHuman は `GET /api/v1/needs-human` の 1 要素。
type WorkspaceNeedsHuman struct {
	Name       string           `json:"name"`
	NeedsHuman StatusNeedsHuman `json:"needs_human"`
}

// NeedsHumanResponse は `GET /api/v1/needs-human` の本文。
// UnreadableWorkspaces は state が ok と判定されたが、借りる・読むのに失敗して除いたワークスペースの名前。
type NeedsHumanResponse struct {
	UnreadableWorkspaces []string              `json:"unreadable_workspaces"`
	Workspaces           []WorkspaceNeedsHuman `json:"workspaces"`
}

// FromNeedsHuman は status の needs_human の部分だけを取り出す。
func FromNeedsHuman(ov *core.Overview) StatusNeedsHuman {
	return FromOverview(ov).NeedsHuman
}

// Question は `GET /api/v1/questions` の 1 要素（未回答の保留 1 件につき 1 件）。hold_id は保留の ID（H-<番号>）、scope は止める範囲（task か challenge）。task_id は保留が付いているタスクの ID（無ければ null）。
//
// check・options は、画面のボタンで答えるための値（Hold の同名の欄と同じ。選択肢が無い問いの options は空の配列）。
// supervisor_findings・supervisor_recommendation は、スーパーバイザーがオーナーへ上げた問いの、調べたことと推奨（無ければ null）。
// spec_draft_questions は、仕様の下書きの保留のうち理由が問い・回数の上限のもの（課題の詳細で答える保留）のときだけ入る、下書きの記録に残っている問いの数（ほかの保留は null）。null でないことが下書きの保留の印。
type Question struct {
	AwaitingHuman bool   `json:"awaiting_human"`
	ChallengeID   string `json:"challenge_id"`
	Check         string `json:"check"`
	// Explanation は問いの説明（問いと同じ書き込みで保存したもの）。説明を持たない問い（この機能の前の問い・対象外の問い）は欄ごと出さない。
	Explanation   *HoldExplanation `json:"explanation,omitempty"`
	FromStatus    string           `json:"from_status"`
	HoldID        string           `json:"hold_id"`
	Options       []HoldOption     `json:"options"`
	Question      string           `json:"question"`
	QuestionTitle *string          `json:"question_title"`
	RaisedAt      string           `json:"raised_at"`
	RunID         *string          `json:"run_id"`
	Scope         string           `json:"scope"`
	// SpecDraftQuestions は、仕様の下書きの保留のうち理由が問い・回数の上限のもの（課題の詳細で答える保留）のときだけ入る、記録に残っている問いの数。ほかの保留は null。
	SpecDraftQuestions *int `json:"spec_draft_questions"`
	// SpecQuestions は、説明を持つ（新しい見せ方の）下書きの問いの保留のときだけ入る、問いの一覧（課題の詳細の spec_draft.questions と同じ形。どの問いにも全文を入れ、題名・読む文・使わなかった理由は無ければ null）。説明の無い保留は null。
	SpecQuestions *[]SpecDraftQuestion `json:"spec_questions"`
	// SupervisorFindings・SupervisorRecommendation は、スーパーバイザーがオーナーへ上げたときに残した、調べたことと推奨。
	SupervisorFindings       *string `json:"supervisor_findings"`
	SupervisorRecommendation *string `json:"supervisor_recommendation"`
	TaskID                   *string `json:"task_id"`
	Title                    string  `json:"title"`
	Workspace                string  `json:"workspace"`
}

// QuestionsResponse は `GET /api/v1/questions` の本文。
// UnreadableWorkspaces は state が ok と判定されたが、借りる・読むのに失敗して除いたワークスペースの名前。
type QuestionsResponse struct {
	Questions            []Question `json:"questions"`
	UnreadableWorkspaces []string   `json:"unreadable_workspaces"`
}

// FromUnansweredHold は未回答の保留を、ワークスペース名つきの Question へ変換する。
func FromUnansweredHold(workspace string, h core.UnansweredHold) Question {
	return Question{
		AwaitingHuman: h.AwaitingHuman, QuestionTitle: h.QuestionTitle,
		ChallengeID: h.ChallengeID, Check: h.Check, Explanation: FromHoldExplanation(h.Explanation), FromStatus: string(h.FromStatus), HoldID: h.HoldID, Options: FromHoldOptionsForScreen(h.Options, h.OptionButtons), Question: h.Question,
		RaisedAt: FormatTimestamp(h.RaisedAt), RunID: h.RunID, Scope: h.Scope,
		SupervisorFindings: strOrNil(h.SupervisorFindings), SupervisorRecommendation: strOrNil(h.SupervisorRecommendation),
		SpecDraftQuestions: h.SpecDraftQuestions, SpecQuestions: fromSpecQuestionList(h.SpecDraftQuestionList),
		TaskID: h.TaskID, Title: h.Title, Workspace: workspace,
	}
}

// RunReport は run の報告のうち人間が読む 2 つ。
type RunReport struct {
	Assumptions []string `json:"assumptions"`
	RunID       string   `json:"run_id"`
	Unverified  []string `json:"unverified"`
}

// RunReportResponse は `GET …/runs/{id}/report` の本文。
type RunReportResponse struct {
	Report RunReport `json:"report"`
}

// FromRunReport は core.RunReport を RunReportResponse へ変換する。
func FromRunReport(r *core.RunReport) RunReportResponse {
	a, u := r.Assumptions, r.Unverified
	if a == nil {
		a = []string{}
	}
	if u == nil {
		u = []string{}
	}
	return RunReportResponse{Report: RunReport{Assumptions: a, RunID: r.RunID, Unverified: u}}
}

// Progress は課題の区分（進行中・停止・あなた待ち・順番待ち・不明）と、走っているタスクの今のステップ・止まった理由。
// category は ProgressCategory の値（in_progress・stopped・awaiting_human・queued・unknown）。完了・取り下げの課題と、
// 区分に入れない課題（planning が true の、AI が計画を作っているもの。ai_blocked が true の、優先度 P4 で AI からは進めないもの）は null。ai_handling は「AI が対応中」の補足。
// queued_reason は queued のときの理由（unmet_dependencies・slots_full）、stop_reason は stopped のときの理由（rate_limited・budget）、
// resume_at は使用量の上限が戻る時刻（記録から読めたときだけ。いまは常に null）。step は走っているタスクの今のステップの識別
// （画面に出す名前への対応表は画面の側。走っているタスクが無ければ null）。tasks_done・tasks_total は走っているタスクのある課題の
// タスクの済んだ数と全数（無ければ null）。
type Progress struct {
	AIBlocked    bool          `json:"ai_blocked"`
	AIHandling   bool          `json:"ai_handling"`
	Category     *string       `json:"category"`
	Planning     bool          `json:"planning"`
	QueuedReason *string       `json:"queued_reason"`
	ResumeAt     *string       `json:"resume_at"`
	Step         *ProgressStep `json:"step"`
	StopReason   *string       `json:"stop_reason"`
	TasksDone    *int          `json:"tasks_done"`
	TasksTotal   *int          `json:"tasks_total"`
}

// ProgressStep は走っているタスクの今のステップ。other_running_tasks は、そのほかに走っているタスクの数。
type ProgressStep struct {
	Attempt           int    `json:"attempt"`
	ID                string `json:"id"`
	OtherRunningTasks int    `json:"other_running_tasks"`
}

// FromProgress は core.Progress を Progress へ変換する（nil は nil）。
func FromProgress(p *core.Progress) *Progress {
	if p == nil {
		return nil
	}
	out := &Progress{AIBlocked: p.AIBlocked, AIHandling: p.AIHandling, Planning: p.Planning, ResumeAt: ts(p.ResumeAt)}
	if p.Category != nil {
		c := string(*p.Category)
		out.Category = &c
	}
	if p.QueuedReason != nil {
		r := string(*p.QueuedReason)
		out.QueuedReason = &r
	}
	if p.StopReason != nil {
		r := string(*p.StopReason)
		out.StopReason = &r
	}
	if p.Step != nil {
		out.Step = &ProgressStep{Attempt: p.Step.Attempt, ID: p.Step.ID, OtherRunningTasks: p.Step.OtherRunningTasks}
	}
	if p.HasTasks {
		d, t := p.TasksDone, p.TasksTotal
		out.TasksDone, out.TasksTotal = &d, &t
	}
	return out
}

// fromSpecQuestionList は、問いの保留の問いの一覧を変換する（説明の無い保留の nil は null のまま。空でない一覧だけが入る）。
func fromSpecQuestionList(qs []core.SpecDraftQuestion) *[]SpecDraftQuestion {
	if qs == nil {
		return nil
	}
	out := fromSpecDraftQuestions(qs)
	return &out
}
