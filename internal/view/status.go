package view

import "github.com/masanami/flywheel/internal/core"

// Discrepancy は食い違いの形。
type Discrepancy struct {
	ChallengeID string `json:"challenge_id"`
	// ChallengeIDs は dependency_cycle の輪の課題の ID（昇順）。それ以外の要素では省く。
	ChallengeIDs []string `json:"challenge_ids,omitempty"`
	// CycleOnly は種類が dependency_cycle だけの要素で true（帯の件数・絞り込みに数えない）。それ以外では省く。
	CycleOnly bool     `json:"cycle_only,omitempty"`
	Kinds     []string `json:"kinds"`
	// NotificationOnly は種類が upstream_updated（更新日時だけの変化）だけの要素で true（確認用の通知。判断を待たない）。それ以外では省く。
	NotificationOnly bool `json:"notification_only,omitempty"`
	// OperationID は merged_unapproved の release の ID。上流の食い違いだけの要素では省く。
	OperationID string `json:"operation_id,omitempty"`
	// SourceKey は source_child_closed・source_child_missing の、タスクが対応する取り込み元の子の識別（external_key）。それ以外の要素では省く。
	SourceKey string `json:"source_key,omitempty"`
	// Stalled は待ち始めて 24 時間以上か（WaitStartedAt が null なら false）。
	Stalled bool `json:"stalled"`
	// TaskID は source_child_closed・source_child_missing の、起動しないタスクの ID。それ以外の要素では省く。
	TaskID string `json:"task_id,omitempty"`
	// WaitStartedAt は待ち始めた時刻。上流の食い違い（見つけた時刻の記録が無い）は null。merged_unapproved は対応する release の作成時刻。
	WaitStartedAt *string `json:"wait_started_at"`
}

// Triage は status.needs_human.triage の要素。
type Triage struct {
	ChallengeID string `json:"challenge_id"`
	Reason      string `json:"reason"`
	RunID       string `json:"run_id"`
	// Stalled は待ち始めて 24 時間以上か（WaitStartedAt が null なら false）。
	Stalled bool `json:"stalled"`
	// WaitStartedAt は待ち始めた時刻（課題の作業ログの最後の記録の時刻。近似）。
	WaitStartedAt *string `json:"wait_started_at"`
}

// BudgetExhausted は status.needs_human.budget_exhausted の要素。
type BudgetExhausted struct {
	ChallengeID        string  `json:"challenge_id"`
	ImplRemainingUSD   float64 `json:"impl_remaining_usd"`
	PlanVersion        int     `json:"plan_version"`
	ReviewRemainingUSD float64 `json:"review_remaining_usd"`
	// Stalled は常に false（WaitStartedAt が null）。
	Stalled bool `json:"stalled"`
	// TaskID は実装の枠が尽きたタスク（タスクを持たない過去の課題は null）。
	TaskID *string `json:"task_id"`
	// WaitStartedAt は常に null（枠が尽きた時刻の記録が無い）。
	WaitStartedAt *string `json:"wait_started_at"`
}

// HaltedCycle は status.needs_human.halted_cycles の要素（人の一覧に上がった最新の停止）。
type HaltedCycle struct {
	CycleID string `json:"cycle_id"`
	// EndReason は終わった理由（budget・stalled・error のどれか）。
	EndReason string `json:"end_reason"`
	// Stalled は待ち始めて 24 時間以上か。
	Stalled bool `json:"stalled"`
	// WaitStartedAt は待ち始めた時刻（サイクルの終わった時刻）。
	WaitStartedAt *string `json:"wait_started_at"`
}

// WaitingExternal は status.waiting_external.challenges の要素。
type WaitingExternal struct {
	ChallengeID string `json:"challenge_id"`
	PRURL       string `json:"pr_url"`
}

// Slot は status.needs_human.slots の要素。
type Slot struct {
	Path   string  `json:"path"`
	Repo   string  `json:"repo"`
	RunID  *string `json:"run_id"`
	SlotID string  `json:"slot_id"`
	// Stalled は待ち始めて 24 時間以上か（WaitStartedAt が null なら false）。
	Stalled bool `json:"stalled"`
	// WaitStartedAt は needs_attention に入れた時刻（移行前から needs_attention の行は null）。
	WaitStartedAt *string `json:"wait_started_at"`
}

// DiscrepancyKinds は食い違いの種類を文字列の一覧へ変換する（空でも `[]`）。
func DiscrepancyKinds(kinds []core.DiscrepancyKind) []string {
	out := make([]string, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, string(k))
	}
	return out
}

// FromDiscrepancies は食い違いの一覧を変換する。
func FromDiscrepancies(ds []core.Discrepancy, waiting map[string]core.WaitTime) []Discrepancy {
	out := make([]Discrepancy, 0, len(ds))
	for _, d := range ds {
		w := waiting[d.OperationID] // 上流の食い違いだけの要素（OperationID が空）は載っておらず、時刻なし
		out = append(out, Discrepancy{ChallengeID: d.ChallengeID, Kinds: DiscrepancyKinds(d.Kinds), OperationID: d.OperationID, ChallengeIDs: d.ChallengeIDs, CycleOnly: d.CycleOnly(), NotificationOnly: d.NotificationOnly(), SourceKey: d.SourceKey, Stalled: w.Stalled, TaskID: d.TaskID, WaitStartedAt: ts(w.Since)})
	}
	return out
}

// StatusHold は status.needs_human.holds の要素（needs_human.challenges の課題の、いま開いている保留）。status の画面の口
// （FromOverviewForScreen）だけが入れる。CLI の --json と、画面のほかの口（needs-human）には出さない（FromOverview は入れない）。
// check は保留の照合の値、options[].button は選択肢ごとの「ボタンで選べるか」（どちらも core が決めた値）。回答の口へ送る値だけを持ち、
// 問いの文は課題の詳細・questions の口から読む。
type StatusHold struct {
	ChallengeID string       `json:"challenge_id"`
	Check       string       `json:"check"`
	HoldID      string       `json:"hold_id"`
	Options     []HoldOption `json:"options"`
	// TaskTitle は保留が結び付くタスクの題名（結び付かなければ空）。
	TaskTitle string `json:"task_title"`
}

// Stuck は状況と横断の一覧が共有する「止まったまま」の 1 件。
type Stuck struct {
	ChallengeID         string   `json:"challenge_id"`
	ChallengeIDs        []string `json:"challenge_ids,omitempty"`
	ChallengeTitle      string   `json:"challenge_title,omitempty"`
	LastExecutionDetail *string  `json:"last_execution_detail,omitempty"`
	OperationID         string   `json:"operation_id,omitempty"`
	PRURL               *string  `json:"pr_url,omitempty"`
	Reason              string   `json:"reason"`
	Stalled             bool     `json:"stalled"`
	WaitStartedAt       *string  `json:"wait_started_at"`
}

func fromStuck(items []core.Stuck) []Stuck {
	out := make([]Stuck, 0, len(items))
	for _, it := range items {
		row := Stuck{
			ChallengeID: it.ChallengeID, ChallengeIDs: it.ChallengeIDs, ChallengeTitle: it.ChallengeTitle,
			OperationID: it.OperationID, Reason: it.Reason, Stalled: it.Stalled, WaitStartedAt: ts(it.Since),
		}
		switch it.Reason {
		case "verifying":
			row.PRURL = &it.PRURL
		case "release_checks":
			row.LastExecutionDetail = &it.LastExecutionDetail
		}
		out = append(out, row)
	}
	return out
}

// StatusNeedsHuman は status.needs_human。
type StatusNeedsHuman struct {
	BudgetExhausted []BudgetExhausted `json:"budget_exhausted"`
	Challenges      []Challenge       `json:"challenges"`
	Discrepancies   []Discrepancy     `json:"discrepancies"`
	HaltedCycles    []HaltedCycle     `json:"halted_cycles"`
	// Holds は needs_human.challenges の課題の、いま開いている保留（課題の ID・保留の番号の昇順）。status の画面の口だけが入れる。
	// 開いている保留が 0 件のときと、CLI の --json・画面のほかの口では、キーごと省く。
	Holds []StatusHold `json:"holds,omitempty"`
	// OperationQuestions は、承認済みの反映の操作に付いた、オーナーの回答を待っている問い（上げる依頼が検査の失敗の待ちに居る。問いの番号の昇順）。
	// 承認の行（operations）とは別の種類。無ければキーごと出さない。
	OperationQuestions []OperationQuestion `json:"operation_questions,omitempty"`
	Operations         []Operation         `json:"operations"`
	Slots              []Slot              `json:"slots"`
	Stuck              []Stuck             `json:"stuck"`
	Triage             []Triage            `json:"triage"`
}

// StatusParentAgent は status.parent_agent（親のエージェントが動く番）。状態は対応待ちのままで、
// いま開いている保留の種類が親が直接行う課題。
type StatusParentAgent struct {
	Challenges []Challenge `json:"challenges"`
}

// StatusSupervisorChecking は status.supervisor_checking（スーパーバイザーが確認中の課題。オーナー待ちに入れない）。
// 状態は対応待ちのままで、いま開いている保留がすべてスーパーバイザー待ち（supervisor_state が pending）の課題。
type StatusSupervisorChecking struct {
	Challenges []Challenge `json:"challenges"`
	// Count はスーパーバイザーが確認中の課題の件数（challenges の長さ）。
	Count int `json:"count"`
}

// StatusApproved は status.approved。
type StatusApproved struct {
	Operations []Operation `json:"operations"`
}

// StatusWaitingExternal は status.waiting_external。
type StatusWaitingExternal struct {
	Challenges []WaitingExternal `json:"challenges"`
}

// CycleWorkStages は status.cycle_work.stages（サイクルを回すと進むものの、段ごとの件数）。
type CycleWorkStages struct {
	Classify int `json:"classify"`
	Cleanup  int `json:"cleanup"`
	Improve  int `json:"improve"`
	Learn    int `json:"learn"`
	Plan     int `json:"plan"`
	Release  int `json:"release"`
	Run      int `json:"run"`
	// Settle は解決したが、まだ解決の日時を持たない要求の記録の数。
	Settle int `json:"settle"`
	// Supervise はスーパーバイザー待ちの保留の数（サイクルが走っていない間に残るもの）。
	Supervise int `json:"supervise"`
	Verify    int `json:"verify"`
}

// CycleWork は status.cycle_work。total は stages の値の合計。
type CycleWork struct {
	Stages CycleWorkStages `json:"stages"`
	Total  int             `json:"total"`
}

// FromCycleWork は core.CycleWork を変換する（nil は全て 0）。
func FromCycleWork(w *core.CycleWork) CycleWork {
	if w == nil {
		return CycleWork{}
	}
	st := w.Stages
	return CycleWork{
		Stages: CycleWorkStages{
			Classify: st.Classify, Cleanup: st.Cleanup, Improve: st.Improve, Learn: st.Learn,
			Plan: st.Plan, Release: st.Release, Run: st.Run, Settle: st.Settle, Supervise: st.Supervise, Verify: st.Verify,
		},
		Total: w.Total,
	}
}

// IngestableChild は status.ingestable.items[].children の要素。
type IngestableChild struct {
	ExternalKey       string `json:"external_key"`
	Number            int    `json:"number"`
	ParentExternalKey string `json:"parent_external_key"`
	Title             string `json:"title"`
	URL               string `json:"url"`
}

// IngestableItem は status.ingestable.items の要素（取り込めるものの根）。
type IngestableItem struct {
	Children          []IngestableChild `json:"children"`
	ExternalKey       string            `json:"external_key"`
	Number            int               `json:"number"`
	ParentChallengeID *string           `json:"parent_challenge_id"`
	ParentExternalKey *string           `json:"parent_external_key"`
	Repo              string            `json:"repo"`
	Title             string            `json:"title"`
	URL               string            `json:"url"`
}

// Ingestable は status.ingestable。error は上流を読めなかった理由（読めたときは null）。
type Ingestable struct {
	Error *string          `json:"error"`
	Items []IngestableItem `json:"items"`
}

// FromIngestable は core.Ingestable を変換する（nil は null）。
func FromIngestable(in *core.Ingestable) *Ingestable {
	if in == nil {
		return nil
	}
	items := make([]IngestableItem, 0, len(in.Items))
	for _, it := range in.Items {
		kids := make([]IngestableChild, 0, len(it.Children))
		for _, k := range it.Children {
			kids = append(kids, IngestableChild{ExternalKey: k.ExternalKey, Number: k.Number, ParentExternalKey: k.ParentExternalKey, Title: k.Title, URL: k.URL})
		}
		item := IngestableItem{Children: kids, ExternalKey: it.ExternalKey, Number: it.Number, Repo: it.Repo, Title: it.Title, URL: it.URL}
		if it.ParentExternalKey != "" {
			p := it.ParentExternalKey
			item.ParentExternalKey = &p
		}
		if it.ParentChallengeID != "" {
			p := it.ParentChallengeID
			item.ParentChallengeID = &p
		}
		items = append(items, item)
	}
	return &Ingestable{Error: in.Error, Items: items}
}

// StatusResponse は `status` の成功の形。
type StatusResponse struct {
	Approved StatusApproved `json:"approved"`
	// BinaryCommit は動いているバイナリのコミット（status のテキストの行と同じ値。Issue #593）。
	// ビルド情報が無いときは "unknown"。
	BinaryCommit        string                `json:"binary_commit"`
	CycleWork           CycleWork             `json:"cycle_work"`
	FailedIssueClosures []core.IssueLifecycle `json:"failed_issue_closures,omitempty"`
	// Ingestable は取り込めるもの。状況の API は問い合わせに ingestable=true が付いたときだけ読み、無いときは null。
	Ingestable  *Ingestable       `json:"ingestable"`
	NeedsHuman  StatusNeedsHuman  `json:"needs_human"`
	ParentAgent StatusParentAgent `json:"parent_agent"`
	// ProvisionalPending は未確認の見てほしいものの SV の仮決めの件数（記録だけのものは数えない。無ければ 0）。あなた待ち（needs_human）には数えない。
	ProvisionalPending int                      `json:"provisional_pending"`
	SupervisorChecking StatusSupervisorChecking `json:"supervisor_checking"`
	WaitingExternal    StatusWaitingExternal    `json:"waiting_external"`
}

// FromOverview は core.Overview を StatusResponse へ変換する。
func FromOverview(ov *core.Overview) StatusResponse {
	triage := make([]Triage, 0, len(ov.NeedsHumanTriage))
	for _, it := range ov.NeedsHumanTriage {
		w := ov.Waiting.Triage[it.ChallengeID]
		triage = append(triage, Triage{ChallengeID: it.ChallengeID, Reason: it.Reason, RunID: it.RunID, Stalled: w.Stalled, WaitStartedAt: ts(w.Since)})
	}
	budget := make([]BudgetExhausted, 0, len(ov.NeedsHumanBudgetExhausted))
	for _, it := range ov.NeedsHumanBudgetExhausted {
		var taskID *string
		if it.TaskID != "" {
			id := it.TaskID
			taskID = &id
		}
		budget = append(budget, BudgetExhausted{
			ChallengeID:        it.ChallengeID,
			ImplRemainingUSD:   it.ImplRemainingUSD,
			PlanVersion:        it.PlanVersion,
			ReviewRemainingUSD: it.ReviewRemainingUSD,
			TaskID:             taskID,
		})
	}
	slots := make([]Slot, 0, len(ov.NeedsHumanSlots))
	for _, it := range ov.NeedsHumanSlots {
		w := ov.Waiting.Slots[it.SlotID]
		slots = append(slots, Slot{Path: it.Path, Repo: it.Repo, RunID: it.RunID, SlotID: it.SlotID, Stalled: w.Stalled, WaitStartedAt: ts(w.Since)})
	}
	halted := make([]HaltedCycle, 0, len(ov.NeedsHumanHaltedCycles))
	for _, it := range ov.NeedsHumanHaltedCycles {
		w := ov.Waiting.HaltedCycles[it.CycleID]
		halted = append(halted, HaltedCycle{CycleID: it.CycleID, EndReason: string(it.EndReason), Stalled: w.Stalled, WaitStartedAt: ts(w.Since)})
	}
	waiting := make([]WaitingExternal, 0, len(ov.WaitingExternal))
	for _, it := range ov.WaitingExternal {
		waiting = append(waiting, WaitingExternal{ChallengeID: it.ChallengeID, PRURL: it.PRURL})
	}
	binaryCommit := ov.BinaryCommit
	if binaryCommit == "" {
		binaryCommit = core.UnknownBuildValue
	}
	return StatusResponse{
		FailedIssueClosures: ov.FailedIssueClosures,
		Approved:            StatusApproved{Operations: FromOperations(ov.ApprovedOperations)},
		BinaryCommit:        binaryCommit,
		CycleWork:           FromCycleWork(ov.CycleWork),
		Ingestable:          FromIngestable(ov.Ingestable),
		NeedsHuman: StatusNeedsHuman{
			BudgetExhausted:    budget,
			Challenges:         withChallengeMarks(withChallengeSource(withChallengeWaiting(FromChallenges(ov.NeedsHumanChallenges), ov.Waiting.Challenges), ov.Sources, ov.Proposals), ov.Impacts, ov.IssueNumbers),
			Discrepancies:      FromDiscrepancies(ov.Discrepancies, ov.Waiting.Discrepancies),
			HaltedCycles:       halted,
			OperationQuestions: omitEmptyQuestions(FromOperationQuestions(ov.OperationQuestions)),
			Operations:         withOperationWaiting(FromOperations(ov.NeedsHumanOperations), ov.Waiting.Operations),
			Slots:              slots,
			Stuck:              fromStuck(ov.NeedsHumanStuck),
			Triage:             triage,
		},
		ParentAgent:        StatusParentAgent{Challenges: FromChallenges(ov.ParentAgentChallenges)},
		ProvisionalPending: ov.ProvisionalPending,
		SupervisorChecking: StatusSupervisorChecking{Challenges: FromChallenges(ov.SupervisorCheckingChallenges), Count: len(ov.SupervisorCheckingChallenges)},
		WaitingExternal:    StatusWaitingExternal{Challenges: waiting},
	}
}

// FromOverviewForScreen は FromOverview に、画面のボタンで答えるための保留の値（照合の値・選択肢ごとの button）を足す。
// 載せるのは needs_human.challenges の課題（オーナー待ち）の保留だけ。親のエージェントが動く番・スーパーバイザーが確認中の課題は
// needs_human の外の区画なので、その保留は載せない（ターミナルの status の表示と同じ範囲）。
func FromOverviewForScreen(ov *core.Overview) StatusResponse {
	out := FromOverview(ov)
	var holds []StatusHold
	for _, c := range ov.NeedsHumanChallenges {
		for _, h := range ov.OpenHolds[c.ID] {
			holds = append(holds, StatusHold{ChallengeID: c.ID, Check: h.Check, HoldID: h.HoldID, Options: FromHoldOptionsForScreen(h.Options, h.OptionButtons), TaskTitle: h.TaskTitle})
		}
	}
	out.NeedsHuman.Holds = holds
	return out
}

// withChallengeWaiting は横断の待ちの課題の行に、待ち始めた時刻と停滞中かを足す。
func withChallengeWaiting(cs []Challenge, waiting map[string]core.WaitTime) []Challenge {
	for i := range cs {
		w := waiting[cs[i].ID]
		cs[i].WaitStartedAt, cs[i].Stalled = ts(w.Since), w.Stalled
	}
	return cs
}

// withChallengeSource は横断の待ちの課題の行に、core が導いた出どころを足す。
func withChallengeSource(cs []Challenge, sources map[string]core.ChallengeSource, proposals map[string]bool) []Challenge {
	for i := range cs {
		cs[i].Source = string(sources[cs[i].ID])
		cs[i].Proposal = proposals[cs[i].ID]
	}
	return cs
}

// withOperationWaiting は横断の待ちの不可逆な操作の行に、待ち始めた時刻と停滞中かを足す。
func withOperationWaiting(ops []Operation, waiting map[string]core.WaitTime) []Operation {
	for i := range ops {
		w := waiting[ops[i].ID]
		ops[i].WaitStartedAt, ops[i].Stalled = ts(w.Since), w.Stalled
	}
	return ops
}

// withChallengeMarks は横断の待ちの課題の行に、承認したときの影響と取り込み元の Issue の番号を足す（導けない課題には足さない）。
func withChallengeMarks(cs []Challenge, impacts map[string]core.ChallengeImpact, issues map[string]int) []Challenge {
	for i := range cs {
		if im, ok := impacts[cs[i].ID]; ok {
			cs[i].Impact = &ChallengeImpact{BudgetLimitUSD: im.BudgetLimitUSD, MainMerge: im.MainMerge}
		}
		if n, ok := issues[cs[i].ID]; ok {
			cs[i].IssueNumber = &n
		}
	}
	return cs
}
