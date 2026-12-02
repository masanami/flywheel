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
	return Card{Activity: FromTaskActivity(c.Activity), Context: c.Context, Headline: c.Headline, Modifiers: mods, NextHumanActions: acts, SlotIDs: append([]string{}, c.SlotIDs...), State: string(c.State)}
}

// ChallengeCard は `GET …/challenges` の要素。Challenge の各キーに card を足した形。
type ChallengeCard struct {
	Card         Card    `json:"card"`
	Context      *string `json:"context"`
	CreatedAt    string  `json:"created_at"`
	Description  string  `json:"description"`
	DoneCriteria string  `json:"done_criteria"`
	Headline     *string `json:"headline"`
	ID           string  `json:"id"`
	Priority     *string `json:"priority"`
	Reporter     string  `json:"reporter"`
	Status       string  `json:"status"`
	StatusLabel  string  `json:"status_label"`
	Title        string  `json:"title"`
	UpdatedAt    string  `json:"updated_at"`
	Urgency      *string `json:"urgency"`
	Version      int     `json:"version"`
}

// FromChallengeCard は課題とそのカードを ChallengeCard へ変換する。
func FromChallengeCard(c core.Challenge, card *core.Card) ChallengeCard {
	v := FromChallenge(c)
	return ChallengeCard{
		Card: FromCard(card), Context: v.Context, CreatedAt: v.CreatedAt, Description: v.Description, DoneCriteria: v.DoneCriteria,
		Headline: v.Headline, ID: v.ID, Priority: v.Priority, Reporter: v.Reporter, Status: v.Status, StatusLabel: v.StatusLabel,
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
	Followups         []Followup            `json:"followups"`
	Holds             []Hold                `json:"holds"`
	IssueLifecycle    *core.IssueLifecycle  `json:"issue_lifecycle,omitempty"`
	ObservationGroups []RunObservationGroup `json:"observation_groups"`
	Operations        []Operation           `json:"operations"`
	Pairs             []StagePair           `json:"pairs"`
	Plans             []PlanDetail          `json:"plans"`
	// Requirement・SliceSplit は ShowResponse と同じ値。
	Requirement    *Requirement   `json:"requirement"`
	Runs           []ShowRun      `json:"runs"`
	SliceSplit     *SliceSplit    `json:"slice_split"`
	SourceBinding  *SourceBinding `json:"source_binding"`
	SourceChildren []SourceChild  `json:"source_children"`
	Stages         Stages         `json:"stages"`
	// SupervisorActions・SupervisorHandsTaken は ShowResponse と同じ値。
	SupervisorActions    []SupervisorAction `json:"supervisor_actions"`
	SupervisorHandsTaken map[string]int     `json:"supervisor_hands_taken"`
	Tasks                []Task             `json:"tasks"`
	Tree                 TreeChallenge      `json:"tree"`
	Waiting              Waiting            `json:"waiting"`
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
	Followups         []Followup            `json:"followups"`
	Holds             []Hold                `json:"holds"`
	ObservationGroups []RunObservationGroup `json:"observation_groups"`
	Operations        []Operation           `json:"operations"`
	Pairs             []StagePair           `json:"pairs"`
	Plans             []PlanDetail          `json:"plans"`
	// Requirement・SliceSplit は ShowResponse と同じ値。
	Requirement    *Requirement   `json:"requirement"`
	Runs           []ShowRun      `json:"runs"`
	SliceSplit     *SliceSplit    `json:"slice_split"`
	SourceBinding  *SourceBinding `json:"source_binding"`
	SourceChildren []SourceChild  `json:"source_children"`
	Stages         Stages         `json:"stages"`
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
		DirectCompletions: s.DirectCompletions, Followups: s.Followups, Holds: s.Holds, ObservationGroups: s.ObservationGroups, Operations: s.Operations, Pairs: s.Pairs, Plans: s.Plans,
		Requirement: s.Requirement, Runs: s.Runs, SliceSplit: s.SliceSplit, SourceBinding: s.SourceBinding, SourceChildren: s.SourceChildren, Stages: s.Stages,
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
		Additions:      FromTaskAdditionsForScreen(d.Additions), Approvals: s.Approvals, Budget: s.Budget, Card: FromCard(card), Challenge: s.Challenge, ConflictFixes: s.ConflictFixes, DirectCompletions: s.DirectCompletions, Followups: s.Followups, Holds: FromHoldsForScreen(d.Holds), ObservationGroups: s.ObservationGroups,
		Operations: s.Operations, Pairs: s.Pairs, Plans: s.Plans, Requirement: s.Requirement, Runs: s.Runs, SliceSplit: s.SliceSplit, SourceBinding: s.SourceBinding, SourceChildren: s.SourceChildren, Stages: s.Stages,
		SupervisorActions: s.SupervisorActions, SupervisorHandsTaken: s.SupervisorHandsTaken,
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
type Question struct {
	ChallengeID string       `json:"challenge_id"`
	Check       string       `json:"check"`
	FromStatus  string       `json:"from_status"`
	HoldID      string       `json:"hold_id"`
	Options     []HoldOption `json:"options"`
	Question    string       `json:"question"`
	RaisedAt    string       `json:"raised_at"`
	RunID       *string      `json:"run_id"`
	Scope       string       `json:"scope"`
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
		ChallengeID: h.ChallengeID, Check: h.Check, FromStatus: string(h.FromStatus), HoldID: h.HoldID, Options: FromHoldOptionsForScreen(h.Options, h.OptionButtons), Question: h.Question,
		RaisedAt: FormatTimestamp(h.RaisedAt), RunID: h.RunID, Scope: h.Scope,
		SupervisorFindings: strOrNil(h.SupervisorFindings), SupervisorRecommendation: strOrNil(h.SupervisorRecommendation),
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
