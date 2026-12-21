package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは承認の API（docs/features/m4-ui-server.md §IF / API「書き込みの API」①）の応答の型。
// CLI の approve の要約・--json の形は変えない（core.ApprovalPreview の中身に、release ごとの PR の
// head を足した形）。

// ConditionsOutlook は、完了確認の要約で「本番反映で満たされる見込みの条件」が満たされる見通し。
type ConditionsOutlook int

const (
	// OutlookNotReleasing は、この操作で本番反映が承認されず、待っている本番反映も無い（満たされないまま残る）。
	OutlookNotReleasing ConditionsOutlook = iota
	// OutlookReleasing は、この操作で本番反映（release）が 1 つ以上承認される。
	OutlookReleasing
	// OutlookApprovedRelease は、この操作では承認されないが、承認済みで未実行の release が課題にある
	// （それが走れば満たされる）。
	OutlookApprovedRelease
)

// OutlookFor は、この操作で承認される release があるか（releasing）と、課題に承認済みで未実行の
// release があるか（approvedRelease）から見通しを決める。CLI と API が同じ規則を引く 1 か所。
func OutlookFor(releasing, approvedRelease bool) ConditionsOutlook {
	switch {
	case releasing:
		return OutlookReleasing
	case approvedRelease:
		return OutlookApprovedRelease
	}
	return OutlookNotReleasing
}

// ConditionsAfterReleaseHeading は、完了確認の要約に並べる「本番反映で満たされる見込みの条件」の見出し。
// CLI の approve の要約と API（ApprovalSummary.ConditionsAfterReleaseHeading）と UI の偽のサーバが
// 同じ文言を引く 1 か所。
func ConditionsAfterReleaseHeading(o ConditionsOutlook) string {
	switch o {
	case OutlookReleasing:
		return "承認で main マージされると満たされる条件:"
	case OutlookApprovedRelease:
		return "承認済みの main マージが走れば満たされる条件:"
	}
	return "main マージで満たされる見込みの条件（この操作では main マージが承認されないため、満たされないまま残る）:"
}

// SourceIssueScopeLine は、計画の承認の画面（CLI の要約と web）が取り込み元の対応がある課題に出す 1 行。
// scope は計画の source_issue_scope（"partial" なら一部だけ。"whole"・nil・ほかの値は全部と同じ扱い）。
// 取り込み元の対応が無い課題では呼ばない（行を出さない）。
func SourceIssueScopeLine(scope *string) string {
	if scope != nil && *scope == core.SourceIssueScopePartial {
		return "取り込み元の Issue: 一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）"
	}
	return "取り込み元の Issue: 全部（PR が反映先へ入ると Issue が閉じる）"
}

// ApprovalPlan は計画の承認待ちの要約の計画（最新の版と本文、論点と問い、タスク、統合先を使うか）。
// 構造化した出力を持たない計画では topics・tasks は []、uses_integration は null。
type ApprovalPlan struct {
	Body string `json:"body"`
	// Brief は計画の承認の本文（計画を作る判断点が書いた文。書かれていない計画では null）。表示は文字のまま出す。
	Brief *ApprovalPlanBrief `json:"brief"`
	// BudgetUSD・Summary は `show --plan --json` の plan.budget_usd・plan.summary と同じ値（API だけ。端末の approve の要約と --json には無い）。
	// BudgetLimitUSD は計画の上限（計画が書かなければ見込みと同じ額。見込みが不明なら null）、BudgetLimitReason は上限が見込みより大きいときだけの
	// 上限の理由（同じ額なら null）。budget_usd は見込み。
	BudgetLimitReason *string  `json:"budget_limit_reason"`
	BudgetLimitUSD    *float64 `json:"budget_limit_usd"`
	BudgetUSD         *float64 `json:"budget_usd"`
	// HasSourceBinding は課題に取り込み元の対応（source binding）があるか。画面は、あるときだけ取り込み元の Issue の範囲（source_issue_scope）を出す。
	// SourceIssueScope は計画が書いた取り込み元の範囲（"partial"・"whole"。書かなかった計画は null で、全部と同じ扱い）。
	HasSourceBinding bool    `json:"has_source_binding"`
	IssueRepo        *string `json:"issue_repo,omitempty"`
	// RequestSummary は依頼の要約、RequestDifferences は依頼と違う点の一覧（承認を待つ最新の版の値。提案の計画でも同じ）。
	// 違う点が無いと書かれていれば []、書かれていない（過去の計画・使えない値を捨てた計画）なら request_summary・request_differences とも null。
	RequestDifferences []ApprovalRequestDifference `json:"request_differences" ts:"nullable"`
	RequestSummary     *string                     `json:"request_summary"`
	SourceIssueScope   *string                     `json:"source_issue_scope"`
	Summary            *string                     `json:"summary"`
	Tasks              []ApprovalPlanTask          `json:"tasks"`
	Topics             []PlanTopic                 `json:"topics"`
	UsesIntegration    *bool                       `json:"uses_integration"`
	Version            int                         `json:"version"`
}

// ApprovalRequestDifference は依頼と違う点 1 件（kind は missing・added・ai_decided・hard_to_undo のどれか。表示の言葉は画面が持つ）。
type ApprovalRequestDifference struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ApprovalPlanBrief は計画の承認の本文（what は何を・どこまでやるか、why はなぜいまやるか）。
type ApprovalPlanBrief struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

// ApprovalPlanTask は計画の承認待ちの要約のタスク 1 件。承認の前はタスクの ID が無いので、計画の中の識別子（key）と、
// 前提のタスクの key で出す。planned_flow・flow_reason は、承認の前は計画の出力の記録、承認の後はタスクの記録の値（無ければ null）。budget_impl_usd・budget_review_usd はタスクの枠（計画が書いたときだけ。書いていなければ null）。phase は表示の区分（承認の前なので next か blocked）。source は対応する取り込み元の子の external_key（対応しなければ null）。
type ApprovalPlanTask struct {
	BudgetImplUSD   *float64 `json:"budget_impl_usd"`
	BudgetReviewUSD *float64 `json:"budget_review_usd"`
	DependsOn       []string `json:"depends_on"`
	FlowReason      *string  `json:"flow_reason"`
	Key             string   `json:"key"`
	Phase           string   `json:"phase"`
	PlannedFlow     *string  `json:"planned_flow"`
	Source          *string  `json:"source"`
	Title           string   `json:"title"`
}

// ApprovalRelease は完了確認で扱う未承認の release 1 件。HeadSHA は ref が PR の URL でない・
// 取得に失敗したとき null。
//
// ApprovedWithCompletion は、この完了確認で同時に承認されるか（core.DecideCompletionReleases の判定。CLI の approve と同じ）。
// 承認されないときは ExcludedReason に理由の名前、ExcludedNote に説明の文（根拠があれば続ける）が入る（承認されるときは null）。
// HeadSHA は取得した PR の head（取れなければ null）。② の要求本文の release_heads へ、同時に承認される release は
// この値を、承認されない release は null を返す（② は判定と head の両方が ① と同じかを照らす）。
type ApprovalRelease struct {
	ApprovedWithCompletion bool    `json:"approved_with_completion"`
	ExcludedNote           *string `json:"excluded_note"`
	ExcludedReason         *string `json:"excluded_reason"`
	HeadSHA                *string `json:"head_sha"`
	ID                     string  `json:"id"`
	// MergeIn は、head が検証の head と異なるが既定ブランチの取り込みだけで CI が通っているとして同時に承認する
	// ときの根拠（検証の head・今の head・後から入ったコミット。CLI の要約と同じ中身）。それ以外は null。
	MergeIn *HeadChange `json:"merge_in"`
	Ref     *string     `json:"ref"`
	Summary string      `json:"summary"`
}

// ApprovalOtherOperation は完了確認では承認されない未承認の不可逆操作。
type ApprovalOtherOperation struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
}

// ApprovalSummary は承認の①の要約。Plan は計画の承認待ちのときだけ、DoneCriteria は完了確認待ちの
// ときだけ非 null。完了確認は同時に Releases のうち approved_with_completion の release（PR と、その最新のコミット head）を承認する。
//
// ConditionsAfterRelease は、完了確認待ちへ進めた検証が「本番反映で満たされる見込み」と区分した条件
// （無い・完了確認待ち以外は空配列）。ConditionsAfterReleaseHeading はその見出しで、同時に承認される
// release（判定で外れなかったもの）があれば「承認で本番反映されると満たされる」側、無ければ承認済みで未実行の release の有無で決まる文言。
//
// ConflictFixes・Tasks・UsesIntegration は画面の完了確認が使う値で、完了確認待ちのときだけ中身が入る
// （それ以外は空配列か null）。要約と同じ読み取りで返すので、画面は課題の詳細を別に読んで版を見比べなくてよい。
type ApprovalSummary struct {
	ChallengeID string `json:"challenge_id"`
	// CompletionBrief は完了の検証が書いた完了確認の本文と推奨。無ければ null（画面は規則の本文を出す）。
	CompletionBrief               *CompletionBrief    `json:"completion_brief"`
	ConditionsAfterRelease        []string            `json:"conditions_after_release"`
	ConditionsAfterReleaseHeading string              `json:"conditions_after_release_heading"`
	ConflictFixes                 []PassedConflictFix `json:"conflict_fixes"`
	// DirectCompletion は、この完了確認待ちが親が直接行った完了の記録によるときだけ非 null（成果物の参照を
	// 完了条件と並べて見せる。完了の検証は通っていない）。
	DirectCompletion *DirectCompletion `json:"direct_completion"`
	DoneCriteria     *string           `json:"done_criteria"`
	Kind             string            `json:"kind"`
	// MergeabilityNote は、検証が PR のマージ可否を確かめられないまま完了確認待ちへ進めたときだけ
	// core.MergeabilityUnconfirmedNote（「マージ可否は未確認」）。それ以外は ""。CLI の要約の「PR のマージ可否」の行と同じ。
	MergeabilityNote       string                   `json:"mergeability_note"`
	OtherPendingOperations []ApprovalOtherOperation `json:"other_pending_operations"`
	Pairs                  []StagePair              `json:"pairs"`
	Plan                   *ApprovalPlan            `json:"plan"`
	// ProvisionalIDs は、完了確認待ちで、人が承認すると認めたことになる監督役の見てほしいもの（仮決め）の ID（"PD-<n>"）の組
	// （無ければ空の配列。計画の承認待ちでも空）。行の中身は載せない。② の要求本文の provisional_ids へ、見せた組をそのまま返す
	// （② の時点の組と違えば conflict）。
	ProvisionalIDs []string          `json:"provisional_ids"`
	Releases       []ApprovalRelease `json:"releases"`
	// SpecDraftAnswers は下書きづくりの記録の答えと添え書き（課題の詳細の spec_draft.answers と同じ要素。記録が無ければ []）。
	// SpecPath は仕様の文書の場所（無ければ null）。
	SpecDraftAnswers []SpecDraftAnswer        `json:"spec_draft_answers"`
	SpecPath         *string                  `json:"spec_path"`
	Stages           Stages                   `json:"stages"`
	Tasks            []ApprovalCompletionTask `json:"tasks"`
	Title            string                   `json:"title"`
	UsesIntegration  *bool                    `json:"uses_integration"`
	Version          int                      `json:"version"`
}

// CompletionBrief は完了確認の本文（何を変えたか・何をどう確かめたか・残した点）と推奨（approve か check）とその理由。
type CompletionBrief struct {
	Changes              string  `json:"changes"`
	Recommendation       string  `json:"recommendation"`
	RecommendationReason string  `json:"recommendation_reason"`
	Remaining            *string `json:"remaining"`
	Verification         string  `json:"verification"`
}

// AddedTask は計画の後に足されたタスク 1 件（課題・題名・出どころ）。完了確認の要約と cycle の出力が使う。
type AddedTask struct {
	ChallengeID string `json:"challenge_id"`
	Origin      string `json:"origin"`
	TaskID      string `json:"task_id"`
	Title       string `json:"title"`
}

// FromAddedTasks は足されたタスクの一覧を変換する（空でも `[]`）。
func FromAddedTasks(ts []core.AddedTask) []AddedTask {
	out := make([]AddedTask, 0, len(ts))
	for _, t := range ts {
		out = append(out, AddedTask{ChallengeID: t.ChallengeID, Origin: string(t.Origin), TaskID: t.TaskID, Title: t.Title})
	}
	return out
}

// ApprovalCompletionTask は画面の完了確認に並べるタスク 1 件（core.CompletionTask）。Phase はタスクの表示の区分（ツリーと同じ値）。
type ApprovalCompletionTask struct {
	BudgetUSD float64 `json:"budget_usd"` // 実装の枠とレビュー対応の枠の合計
	ID        string  `json:"id"`
	Phase     string  `json:"phase"`
	SpentUSD  float64 `json:"spent_usd"`
	Title     string  `json:"title"`
}

// ApprovalSummaryResponse は `GET …/challenges/{id}/approval` の本文。
type ApprovalSummaryResponse struct {
	Approval ApprovalSummary `json:"approval"`
}

// FromApprovalPreview は core.ApprovalPreview と release ごとの判定（core.DecideCompletionReleases。
// p.PendingReleases と同じ順序・件数。画面は宣言で release を承認しないときに core.ExcludeAllReleases をかけた判定）を
// ApprovalSummaryResponse へ変換する。
func FromApprovalPreview(p *core.ApprovalPreview, decisions []core.ReleaseDecision) ApprovalSummaryResponse {
	s := ApprovalSummary{
		ChallengeID:            p.ChallengeID,
		ConditionsAfterRelease: append([]string{}, p.ConditionsAfterRelease...),
		Kind:                   string(p.Kind),
		OtherPendingOperations: make([]ApprovalOtherOperation, 0, len(p.OtherPendingOperations)),
		Pairs:                  FromPairs(p.Pairs),
		ProvisionalIDs:         p.ProvisionalIDs(),
		Releases:               make([]ApprovalRelease, 0, len(decisions)),
		SpecDraftAnswers:       fromSpecDraftAnswers(p.SpecDraftAnswers),
		SpecPath:               p.SpecPath,
		Stages:                 FromStages(p.StageFields, p.IssuesAnswer),
		Tasks:                  make([]ApprovalCompletionTask, 0, len(p.CompletionTasks)),
		Title:                  p.Title,
		Version:                p.Version,
		ConflictFixes:          FromConflictFixes(p.ConflictFixes),
		UsesIntegration:        p.UsesIntegration,
	}
	for _, t := range p.CompletionTasks {
		s.Tasks = append(s.Tasks, ApprovalCompletionTask{BudgetUSD: t.BudgetImplUSD + t.BudgetReviewUSD, ID: t.ID, Phase: string(t.Phase), SpentUSD: t.SpentUSD, Title: t.Title})
	}
	// 完了確認は、判定（decisions）で承認の対象になった release を同時に承認する。
	releasing := p.Kind == core.ApprovalKindCompletion && len(core.IncludedReleaseDecisions(decisions)) > 0
	s.ConditionsAfterReleaseHeading = ConditionsAfterReleaseHeading(OutlookFor(releasing, p.HasApprovedRelease))
	switch p.Kind {
	case core.ApprovalKindPlan:
		tasks := make([]ApprovalPlanTask, 0, len(p.PlanTasks))
		for i, t := range p.PlanTasks {
			phase := ""
			if i < len(p.PlanTaskPhases) {
				phase = string(p.PlanTaskPhases[i])
			}
			tasks = append(tasks, ApprovalPlanTask{BudgetImplUSD: t.BudgetImplUSD, BudgetReviewUSD: t.BudgetReviewUSD, DependsOn: append([]string{}, t.DependsOn...), FlowReason: strOrNil(t.FlowReason), Key: t.Key, Phase: phase, PlannedFlow: strOrNil(t.PlannedFlow), Source: strOrNil(t.Source), Title: t.Title})
		}
		s.Plan = &ApprovalPlan{IssueRepo: p.PlanIssueRepo, Body: p.PlanBody, BudgetLimitReason: p.PlanBudgetLimitReason, BudgetLimitUSD: p.PlanBudgetLimitUSD, BudgetUSD: p.PlanBudgetUSD, HasSourceBinding: p.HasSourceBinding, SourceIssueScope: p.PlanSourceIssueScope, Summary: p.PlanSummary, Tasks: tasks, Topics: FromPlanTopics(p.PlanTopics), UsesIntegration: p.PlanUsesIntegration, Version: p.PlanVersion}
		s.Plan.RequestSummary = p.PlanRequestSummary
		// nil（書かれていない）は null、空の一覧（違う点が無い）は [] で返す。
		if p.PlanRequestDifferences != nil {
			s.Plan.RequestDifferences = make([]ApprovalRequestDifference, 0, len(p.PlanRequestDifferences))
			for _, d := range p.PlanRequestDifferences {
				s.Plan.RequestDifferences = append(s.Plan.RequestDifferences, ApprovalRequestDifference{Kind: d.Kind, Text: d.Text})
			}
		}
		if b := p.PlanBrief; b != nil {
			s.Plan.Brief = &ApprovalPlanBrief{What: b.What, Why: b.Why}
		}
	case core.ApprovalKindCompletion:
		dc := p.DoneCriteria
		s.DoneCriteria = &dc
		if p.MergeabilityUnconfirmed {
			s.MergeabilityNote = core.MergeabilityUnconfirmedNote
		}
		if b := p.CompletionBrief; b != nil {
			s.CompletionBrief = &CompletionBrief{Changes: b.Changes, Recommendation: string(b.Recommendation), RecommendationReason: b.RecommendationReason, Remaining: b.Remaining, Verification: b.Verification}
		}
		if p.DirectCompletion != nil {
			d := FromDirectCompletion(*p.DirectCompletion)
			s.DirectCompletion = &d
		}
	}
	for _, d := range decisions {
		r := ApprovalRelease{ApprovedWithCompletion: d.Reason == "", ID: d.Op.ID, Ref: d.Op.Ref, Summary: d.Op.Summary}
		if d.FetchedHead != "" {
			h := d.FetchedHead
			r.HeadSHA = &h
		}
		if d.MergeIn != nil {
			hc := FromReleaseHeadAssessment(d.MergeIn)
			r.MergeIn = &hc
		}
		if d.Reason != "" {
			name, note := string(d.Reason), d.Reason.Description()
			if d.Detail != "" {
				note += "。根拠: " + d.Detail
			}
			r.ExcludedReason, r.ExcludedNote = &name, &note
		}
		s.Releases = append(s.Releases, r)
	}
	for _, op := range p.OtherPendingOperations {
		s.OtherPendingOperations = append(s.OtherPendingOperations, ApprovalOtherOperation{ID: op.ID, Kind: string(op.Kind), Summary: op.Summary})
	}
	return ApprovalSummaryResponse{Approval: s}
}
