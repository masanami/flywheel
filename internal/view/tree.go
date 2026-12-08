package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは課題のツリー（`GET /api/v1/workspaces/{name}/tree` と、課題の詳細の API の根の tree）の応答の型を持つ。
// API 専用で、CLI の --json には出さない。表示の区分（phase）・タスクの進み・費用・予算は core が決めた値。

// TreeTask は課題のツリーのタスク 1 件。progress は表示の区分（phase）が running のタスクの細かい進み（TaskProgress の値。ほかは null）。id・status は、ツリーに出す版（承認済みの版。承認の前は最新の版）が承認済みのときだけ（承認の前は null。計画の作り直しの承認待ちの間は承認済みの前の版のタスクなので非 null）。depends_on は、承認の後でも
// 前提のタスクの計画の中の識別子（key）。
type TreeTask struct {
	Activity  *TaskActivity `json:"activity"`
	CostUSD   float64       `json:"cost_usd"`
	DependsOn []string      `json:"depends_on"`
	ID        *string       `json:"id"`
	Key       string        `json:"key"`
	Phase     string        `json:"phase"`
	Progress  *string       `json:"progress"`
	Status    *string       `json:"status"`
	Title     string        `json:"title"`
}

// TreeDependency は課題の前提の課題 1 件。
type TreeDependency struct {
	ChallengeID string `json:"challenge_id"`
	Satisfied   bool   `json:"satisfied"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Title       string `json:"title"`
}

// TreeRelative は親か子の課題 1 件。
type TreeRelative struct {
	ChallengeID string `json:"challenge_id"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Title       string `json:"title"`
}

// TreeChallenge は課題のツリーの課題 1 件。next_human_actions は課題の一覧の card.next_human_actions と同じ値。
// progress は統合先を使う課題の細かい進み（ChallengeProgress の値。ほかは null）。
// budget_usd は予算の見込み（決められないとき・計画が無いとき null）。計画の承認待ちのときは承認を待つ最新の版の（`show --plan --json` の
// plan.budget_usd と同じ値）、ほかはツリーに出す版（tasks と同じ版）の見込み。
type TreeChallenge struct {
	Activity     *TaskActivity    `json:"activity"`
	BudgetUSD    *float64         `json:"budget_usd"`
	Children     []TreeRelative   `json:"children"`
	CostUSD      float64          `json:"cost_usd"`
	Dependencies []TreeDependency `json:"dependencies"`
	// DoneAt は完了の課題が完了になった時刻（作業ログの記録が無い課題・完了でない課題は null）。
	DoneAt *string `json:"done_at"`
	ID     string  `json:"id"`
	// IssueNumber は取り込み元の Issue の番号（結び付きの無い課題は null）。
	IssueNumber      *int          `json:"issue_number"`
	NextHumanActions []string      `json:"next_human_actions"`
	Parent           *TreeRelative `json:"parent"`
	Progress         *string       `json:"progress"`
	Status           string        `json:"status"`
	StatusLabel      string        `json:"status_label"`
	Tasks            []TreeTask    `json:"tasks"`
	TasksDone        int           `json:"tasks_done"`
	TasksTotal       int           `json:"tasks_total"`
	Title            string        `json:"title"`
	UpdatedAt        string        `json:"updated_at"`
	UsesIntegration  *bool         `json:"uses_integration"`
}

// TreeResponse は `GET …/tree` の本文。
type TreeResponse struct {
	Challenges []TreeChallenge `json:"challenges"`
	RecentDone []TreeChallenge `json:"recent_done"`
}

func statusLabel(s core.Status) string {
	label, _ := s.Label()
	return label
}

// FromTreeChallenge は core の課題のツリーの要素を変換する（空でも `[]`）。
func FromTreeChallenge(c core.TreeChallenge) TreeChallenge {
	acts := make([]string, 0, len(c.NextHumanActions))
	for _, a := range c.NextHumanActions {
		acts = append(acts, string(a))
	}
	tasks := make([]TreeTask, 0, len(c.Tasks))
	for _, t := range c.Tasks {
		tt := TreeTask{CostUSD: t.CostUSD, DependsOn: append([]string{}, t.DependsOn...), ID: t.ID, Key: t.Key, Phase: string(t.Phase), Title: t.Title, Activity: FromTaskActivity(t.Activity)}
		if t.Status != nil {
			s := string(*t.Status)
			tt.Status = &s
		}
		if t.Progress != nil {
			pr := string(*t.Progress)
			tt.Progress = &pr
		}
		tasks = append(tasks, tt)
	}
	deps := make([]TreeDependency, 0, len(c.Dependencies))
	for _, d := range c.Dependencies {
		deps = append(deps, TreeDependency{ChallengeID: d.ChallengeID, Satisfied: d.Satisfied, Status: string(d.Status), StatusLabel: statusLabel(d.Status), Title: d.Title})
	}
	rel := func(r core.TreeRelative) TreeRelative {
		return TreeRelative{ChallengeID: r.ChallengeID, Status: string(r.Status), StatusLabel: statusLabel(r.Status), Title: r.Title}
	}
	var progress *string
	if c.Progress != nil {
		pr := string(*c.Progress)
		progress = &pr
	}
	var parent *TreeRelative
	if c.Parent != nil {
		p := rel(*c.Parent)
		parent = &p
	}
	kids := make([]TreeRelative, 0, len(c.Children))
	for _, k := range c.Children {
		kids = append(kids, rel(k))
	}
	return TreeChallenge{
		Activity: FromTaskActivity(c.Activity), BudgetUSD: c.BudgetUSD, Children: kids, CostUSD: c.CostUSD, Dependencies: deps, DoneAt: ts(c.DoneAt), ID: c.ID, IssueNumber: c.IssueNumber,
		NextHumanActions: acts, Parent: parent, Progress: progress, Status: string(c.Status), StatusLabel: statusLabel(c.Status), Tasks: tasks,
		TasksDone: c.TasksDone, TasksTotal: c.TasksTotal, Title: c.Title, UpdatedAt: FormatTimestamp(c.UpdatedAt), UsesIntegration: c.UsesIntegration,
	}
}

// FromChallengeTree は core の課題のツリーを応答の型へ変換する。
func FromChallengeTree(t *core.ChallengeTree) TreeResponse {
	out := TreeResponse{Challenges: make([]TreeChallenge, 0, len(t.Challenges)), RecentDone: make([]TreeChallenge, 0, len(t.RecentDone))}
	for _, c := range t.Challenges {
		out.Challenges = append(out.Challenges, FromTreeChallenge(c))
	}
	for _, c := range t.RecentDone {
		out.RecentDone = append(out.RecentDone, FromTreeChallenge(c))
	}
	return out
}
