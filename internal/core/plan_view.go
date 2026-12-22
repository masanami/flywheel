package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// このファイルは、課題の最新の計画を、方針・問いと答え・タスクのツリー・予算・統合先を使うかとして読む口を持つ
// （`flywheel show --plan` と、計画の承認の要約が使う）。読み取りだけで、何も書かない。
//
// 承認の前はタスクの行が無いので、タスクのツリーは計画の構造化した出力（task_plan.spec）から読み、前提は計画の中の
// 識別子（key）で出す。承認の後は同じ計画の版のタスクの行があるので、ID（T-<番号>）と前提のタスクの ID で出す。

// PlanQuestionAnswerView は計画の問いへの答え（同じ問いに複数あれば後の行）。
// Choice・Label は選択肢の答え（Label は選ばれた選択肢のラベル）、Text は文の答え。
type PlanQuestionAnswerView struct {
	Choice      *int64
	Label       *string
	Text        *string
	Recommended bool
}

// PlanQuestionView は計画の問い 1 つ。Number は計画の中の通し番号（1 から。論点をまたいで数える）、
// Recommended は Options の 1 から数えた位置、Answer は答えが記録されていなければ nil。
type PlanQuestionView struct {
	Number      int64
	Question    string
	Options     []StageOption
	Recommended int
	Answer      *PlanQuestionAnswerView
}

// PlanTopicView は計画の論点 1 つ（題名・どう決めたか・問い 0 件以上）。
type PlanTopicView struct {
	Title     string
	Decision  string
	Questions []PlanQuestionView
}

// PlanTaskView は計画のタスク 1 つ。Key は計画の中の識別子。ID・Status は承認の後（タスクの行がある）のときだけ
// 非空。DependsOn の要素は、承認の前は前提のタスクの Key、承認の後は前提のタスクの ID（"T-<n>"）。
type PlanTaskView struct {
	Key       string
	ID        string
	Title     string
	DependsOn []string
	Status    TaskStatus
	// Source は対応する取り込み元の子の external_key（対応しなければ空）。
	Source string
	// BudgetImplUSD・BudgetReviewUSD はタスクの実装の枠・レビュー対応の枠（計画がタスクに枠を書いたときだけ。
	// 承認の後は、`flywheel budget --task` の増額を含む実効値）。書かれていなければ nil。
	BudgetImplUSD   *float64
	BudgetReviewUSD *float64
	// PlannedFlow は計画を検査したときの、選んだ操作の flow（spec の planned_flow。flow の形の操作でなければ空）。
	// 宣言をその後に変えても変わらない。
	PlannedFlow string
	// FlowReason は選んだ理由。承認の前は計画の出力の flow_reason、承認の後はタスクの記録（task.flow_reason）の値。無ければ空。
	FlowReason string
}

// Identifier はタスクを指す識別子（承認の後はタスクの ID、承認の前は key）。
func (t PlanTaskView) Identifier() string {
	if t.ID != "" {
		return t.ID
	}
	return t.Key
}

// PlanView は課題の最新の計画の読み取りの結果。Structured は、計画が構造化した出力（spec）を持つか
// （持たない計画は Body だけが意味を持つ）。Summary・UsesIntegration は計画が書かなかったとき nil。
// BudgetUSD は課題の見込みの額（取りやめでないタスクの枠の合計。済みのタスクを含み、承認の後は増額を含む実効値。枠を書かなかった
// タスクは、計画の額〔宣言のサイズごとの既定〕で埋める）。承認した上限ではない。決められないとき nil。
type PlanView struct {
	IssueRepo   *string
	ChallengeID string
	Title       string
	Status      Status
	Version     int64
	Body        string
	Structured  bool

	Summary *string
	// Brief は計画の承認の本文（書かれていない・使えない・過去の形の計画では nil）。
	Brief *PlanBrief
	// RequestSummary・RequestDifferences は依頼の要約と依頼と違う点（書かれていない・使えない・過去の形の計画では nil。
	// 違う点が無いと書かれた計画は、nil でない空の一覧）。
	RequestSummary     *string
	RequestDifferences []RequestDifference
	// RequestDecisionChanged は、その版の作り直しが要求の文書で決めていたことを変えたか（真・偽。書かれていない・使えない・
	// 要求の文書が無い課題・この欄を持たない過去の形の計画では nil＝記録なし）。
	RequestDecisionChanged *bool
	Expected               []StageExpected
	NonGoals               []string
	Topics                 []PlanTopicView
	Tasks                  []PlanTaskView
	BudgetUSD              *float64 // 実装の枠とレビュー対応の枠の合計（タスクが枠を持つ計画ではタスクの枠の合計）
	UsesIntegration        *bool
	// SourceIssueScope は計画が書いた取り込み元の範囲（"whole"・"partial"。書かなかった・null の計画は nil）。
	SourceIssueScope *string
	// BudgetLimitUSD・BudgetLimitReason は、計画が書いた上限（実装の枠とレビュー対応の枠を足した 1 つの額）と理由。承認を待っている版の値で、
	// 計画が上限を省いたとき nil（上限は見込みと同じ額）。
	BudgetLimitUSD    *float64
	BudgetLimitReason *string
}

// GetPlanView は課題の最新の計画を読む。課題が無ければ ErrNotFound、計画が無ければ ErrValidation。
// agent は、計画が額を書いていない枠をサイズごとの既定から決めるための宣言（nil 可。nil で既定が要るときは、
// 見込みを決められないものとして BudgetUSD を nil にする）。
func (s *Store) GetPlanView(ctx context.Context, id string, agent *AgentDeclaration) (*PlanView, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	var out *PlanView
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		c, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		pv, err := loadPlanView(ctx, tx, cid, agent)
		if err != nil {
			return err
		}
		if pv == nil {
			return ErrValidation
		}
		pv.ChallengeID, pv.Title, pv.Status = c.ID, c.Title, c.Status
		out = pv
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// planTopicViews は計画の論点（J2 の出力 topics）に、その版の回答の記録（plan_answer）を付けた形を返す。
// 論点が無ければ nil。承認の要約・`show --plan`・課題の詳細（show）が同じ形を返すための共通の読み方。
func planTopicViews(ctx context.Context, tx *sql.Tx, cid, version int64, topics []j2RawTopic) ([]PlanTopicView, error) {
	answers, err := listPlanAnswers(ctx, tx, cid, version)
	if err != nil {
		return nil, err
	}
	byNumber := make(map[int64]PlanAnswer, len(answers))
	for _, a := range answers {
		byNumber[a.QuestionNumber] = a
	}
	var out []PlanTopicView
	var n int64
	for _, t := range topics {
		tv := PlanTopicView{Title: t.Title, Decision: t.Decision, Questions: []PlanQuestionView{}}
		for _, q := range t.Questions {
			n++
			qv := PlanQuestionView{Number: n, Question: q.Question, Options: q.Options, Recommended: q.Recommended}
			if a, ok := byNumber[n]; ok {
				qv.Answer = planAnswerView(a, q.Options)
			}
			tv.Questions = append(tv.Questions, qv)
		}
		out = append(out, tv)
	}
	return out, nil
}

// loadPlanTopicViews は課題 cid の版 version の計画の論点を回答つきで読む。構造化していない計画（spec が無い・読めない）は nil。
func loadPlanTopicViews(ctx context.Context, tx *sql.Tx, cid, version int64, spec *string) ([]PlanTopicView, error) {
	if spec == nil || strings.TrimSpace(*spec) == "" {
		return nil, nil
	}
	var raw j2RawOutput
	if json.Unmarshal([]byte(*spec), &raw) != nil {
		return nil, nil
	}
	return planTopicViews(ctx, tx, cid, version, raw.Topics)
}

// loadPlanView は課題の最新の計画を読む。計画が無ければ nil（エラーにしない）。ChallengeID・Title・Status は埋めない。
// agent は見込みをサイズごとの既定から決めるための宣言（nil 可）。
func loadPlanView(ctx context.Context, tx *sql.Tx, cid int64, agent *AgentDeclaration) (*PlanView, error) {
	latest, ok, err := latestPlanVersion(ctx, tx, cid)
	if err != nil || !ok {
		return nil, err
	}
	return loadPlanViewVersion(ctx, tx, cid, latest, agent)
}

// loadPlanViewVersion は課題 cid の版 version の計画を loadPlanView と同じ形で読む（その版が無ければ nil）。
func loadPlanViewVersion(ctx context.Context, tx *sql.Tx, cid, version int64, agent *AgentDeclaration) (*PlanView, error) {
	var (
		body      string
		spec      sql.NullString
		issueRepo sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT body, spec, issue_repo FROM task_plan WHERE challenge_id = ? AND version = ?`, cid, version).Scan(&body, &spec, &issueRepo)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pv := &PlanView{Version: version, Body: body}
	if issueRepo.Valid {
		pv.IssueRepo = &issueRepo.String
	}
	var raw j2RawOutput
	if spec.Valid && strings.TrimSpace(spec.String) != "" && json.Unmarshal([]byte(spec.String), &raw) == nil {
		pv.Structured = true
	}
	if !pv.Structured {
		return pv, nil
	}

	pv.Summary = raw.Summary
	pv.Brief = parsePlanBrief(raw.ApprovalBrief)
	pv.RequestSummary = parseRequestSummary(raw.RequestSummary)
	pv.RequestDifferences = parseRequestDifferences(raw.RequestDifferences)
	pv.RequestDecisionChanged = parseRequestDecisionChanged(raw.RequestDecisionChanged)
	pv.Expected = raw.Expected
	pv.NonGoals = raw.NonGoals
	pv.UsesIntegration = raw.UsesIntegration
	pv.SourceIssueScope = raw.SourceIssueScope
	// 見込みは、承認の後の課題の見込み（sumTaskBudgets）と同じ関数で数える。計画が書いた額・無い枠は計画の額（宣言のサイズごとの既定。
	// その版に `flywheel budget` の増額があれば、置き換えた額）で埋め、前の版の済みのタスクの枠を足す（planVersionBudgets）。
	allBudgets, err := loadTaskBudgets(ctx, tx, cid, agent)
	if err != nil {
		return nil, err
	}
	var def *planBudgets // 計画の額（枠を書かなかったタスクを埋める。承認の後の fillSoleTaskBudgets・legacyPlanBudgets と同じ値）
	if implUSD, reviewUSD, ok := resolveSpecBudgets(spec.String, agent); ok {
		override, err := loadPlanBudgetOverride(ctx, tx, cid, version)
		if err != nil {
			return nil, err
		}
		b := applyBudgetOverride(implUSD, reviewUSD, override)
		def = &b
	}
	frames := make([]planTaskFrame, 0, len(raw.Tasks))
	for _, t := range raw.Tasks {
		frames = append(frames, planTaskFrame{Impl: taskBudgetMicros(t.BudgetImplUSD), Review: taskBudgetMicros(t.BudgetReviewUSD)})
	}
	if est, ok := sumTaskBudgets(planVersionBudgets(version, frames, def, allBudgets)); ok {
		sum := microsToUSD(est.Impl + est.Review)
		pv.BudgetUSD = &sum
	}
	if lim := parsePlanSpec(&spec.String); lim.BudgetLimitMicros != nil {
		v := microsToUSD(*lim.BudgetLimitMicros)
		pv.BudgetLimitUSD, pv.BudgetLimitReason = &v, lim.BudgetLimitReason
	}
	soleFrame := def

	topics, err := planTopicViews(ctx, tx, cid, version, raw.Topics)
	if err != nil {
		return nil, err
	}
	pv.Topics = topics

	// 承認の後は、同じ計画の版のタスクの行がある。key で突き合わせ、ID・前提のタスクの ID・状態で出す。
	rows, err := listTasks(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	byKey := map[string]Task{}
	for _, t := range rows {
		if t.PlanVersion == version && t.Key != "" {
			byKey[t.Key] = t
		}
	}
	effective := map[string]taskBudget{}
	for _, b := range allBudgets {
		effective[formatTaskID(b.TaskID)] = b
	}
	// planned_flow は検査のときに core が spec へ足した欄で、モデルの出力の型（j2RawTask）には無い。別に読む。
	var planned struct {
		Tasks []struct {
			PlannedFlow string `json:"planned_flow"`
		} `json:"tasks"`
	}
	_ = json.Unmarshal([]byte(spec.String), &planned)
	for i, t := range raw.Tasks {
		tv := PlanTaskView{Key: t.Key, Title: t.Title, Source: t.Source, DependsOn: append([]string{}, t.DependsOn...)}
		if t.BudgetImplUSD != nil && t.BudgetReviewUSD != nil {
			impl, review := *t.BudgetImplUSD, *t.BudgetReviewUSD
			tv.BudgetImplUSD, tv.BudgetReviewUSD = &impl, &review
		}
		if i < len(planned.Tasks) {
			tv.PlannedFlow = planned.Tasks[i].PlannedFlow
		}
		if tv.PlannedFlow != "" && t.FlowReason != nil {
			tv.FlowReason = *t.FlowReason
		}
		if row, ok := byKey[t.Key]; ok {
			tv.ID, tv.Status = row.ID, row.Status
			tv.DependsOn = append([]string{}, row.DependsOn...)
			// 承認の後は、タスクの記録の値（宣言をその後に変えても変わらない）。
			tv.PlannedFlow, tv.FlowReason = row.PlannedFlow, row.FlowReason
			if eb, ok := effective[row.ID]; ok && eb.Known {
				// 承認の後は、タスクの記録の値（`flywheel budget --task` の置き換えを含む）。計画が片方しか書かなかった枠も、記録の値で出す。
				impl, review := microsToUSD(eb.Impl), microsToUSD(eb.Review)
				tv.BudgetImplUSD, tv.BudgetReviewUSD = &impl, &review
			}
		}
		if len(raw.Tasks) == 1 && tv.BudgetImplUSD == nil && soleFrame != nil {
			// 承認の前の要約は、承認でタスクへ記録される枠（fillSoleTaskBudgets）と同じに、書いた枠はそのまま、書かなかった側だけ既定で埋める。
			implM, reviewM := soleTaskFrames(taskBudgetMicros(t.BudgetImplUSD), taskBudgetMicros(t.BudgetReviewUSD), *soleFrame)
			impl, review := microsToUSD(implM), microsToUSD(reviewM)
			tv.BudgetImplUSD, tv.BudgetReviewUSD = &impl, &review
		}
		pv.Tasks = append(pv.Tasks, tv)
	}
	return pv, nil
}

func planAnswerView(a PlanAnswer, options []StageOption) *PlanQuestionAnswerView {
	v := &PlanQuestionAnswerView{Choice: a.Choice, Text: a.Text, Recommended: a.Recommended}
	if a.Choice != nil && *a.Choice >= 1 && *a.Choice <= int64(len(options)) {
		label := options[*a.Choice-1].Label
		v.Label = &label
	}
	return v
}
