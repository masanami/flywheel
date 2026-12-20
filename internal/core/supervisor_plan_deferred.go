package core

// このファイルは、任せるモードで SV が大きさ L の計画の承認待ちを承認するときの、受け持たない受入基準（計画の版の記録の deferred_criteria）の扱いを持つ。
// ・起票できる計画かの事前判定（loadPlanDeferral。候補の判定の 1 か所だけが呼ぶ）
// ・判断点の入力の区画（planDeferralSection）
// ・承認と同じトランザクションでの、基準 1 件につき課題 1 件の起票（fileDeferredCriteria）
// 起票した課題は、出どころ followup・followup_of は元の課題・状態 未分類・優先度は承認のときの元の課題の値で、元の課題を前提に持つ。
// 既存の「<元の課題>のフォローアップ」の課題（appendFollowupItems）には足さず、GitHub の Issue は作らない。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// planDeferral は、L の計画の承認で起票する材料（計画の版の記録から読む）。
type planDeferral struct {
	// Path は仕様の文書の場所（acceptance_criteria の path。一覧が無ければ空）。
	Path string
	// Deferred は受け持たない受入基準。deferred_criteria の並びの順。
	Deferred []planDeferredCriterion
	// Scope は source_issue_scope（null・省略は nil）。
	Scope *string
}

// planDeferredCriterion は受け持たない受入基準 1 件。Text は acceptance_criteria の items から識別で引いた基準の文。
type planDeferredCriterion struct {
	ID, Reason, Text string
}

// loadPlanDeferral は計画の記録 spec を読み、起票できる計画なら (材料, true) を、起票できない計画なら (_, false) を返す。誤りは返さない（読めないものは起票できない側に倒す）。
// 起票できないのは次のどれか。
//   - acceptance_criteria があり、根に deferred_criteria の欄が無い（null も無いのと同じに読む）
//   - deferred_criteria の要素の識別が、同じ記録の acceptance_criteria の items に 1 件でも無い
//   - source_issue_scope が partial で、deferred_criteria が無いか空
//
// acceptance_criteria を持たない計画は、1 つ目には当たらない。
func loadPlanDeferral(spec string) (planDeferral, bool) {
	var root struct {
		AcceptanceCriteria json.RawMessage `json:"acceptance_criteria"`
		DeferredCriteria   json.RawMessage `json:"deferred_criteria"`
		SourceIssueScope   *string         `json:"source_issue_scope"`
	}
	if err := json.Unmarshal([]byte(spec), &root); err != nil {
		return planDeferral{}, false
	}
	d := planDeferral{Scope: root.SourceIssueScope}
	criteria, err := loadPlanAcceptanceCriteria(spec)
	if err != nil {
		return planDeferral{}, false
	}
	hasDeferred := root.DeferredCriteria != nil && string(root.DeferredCriteria) != "null"
	if criteria != nil {
		d.Path = criteria.Path
		if !hasDeferred {
			return planDeferral{}, false
		}
	}
	var raw []j2RawDeferred
	if hasDeferred {
		if err := json.Unmarshal(root.DeferredCriteria, &raw); err != nil {
			return planDeferral{}, false
		}
	}
	texts := map[string]string{}
	if criteria != nil {
		for _, it := range criteria.Items {
			texts[it.ID] = it.Text
		}
	}
	for _, r := range raw {
		text, ok := texts[r.ID]
		if !ok {
			return planDeferral{}, false
		}
		d.Deferred = append(d.Deferred, planDeferredCriterion{ID: r.ID, Reason: r.Reason, Text: text})
	}
	if d.Scope != nil && *d.Scope == SourceIssueScopePartial && len(d.Deferred) == 0 {
		return planDeferral{}, false
	}
	return d, true
}

// planDeferralSectionLabel は、L の計画の判断点の入力へ足す区画の名前。
const planDeferralSectionLabel = "受け持たない受入基準と取り込み元の範囲"

// planDeferralSection は、L の計画の判断点の入力へ足す区画（受け持たない受入基準と、取り込み元の範囲）を組み立てる。
// noFile が真なら、承認しても起票しない（planFilesDeferred が偽。取り込み元の対応がある課題の whole の計画）。
func planDeferralSection(d planDeferral, noFile bool) JudgmentDataSection {
	var b strings.Builder
	switch {
	case d.Scope == nil:
		b.WriteString("取り込み元の範囲: 記録なし\n")
	case *d.Scope == SourceIssueScopePartial:
		b.WriteString("取り込み元の範囲: partial（計画は取り込み元の要求の一部だけを範囲にする）\n")
	default:
		fmt.Fprintf(&b, "取り込み元の範囲: %s（計画が終われば取り込み元の要求はすべて満たされる）\n", *d.Scope)
	}
	if len(d.Deferred) == 0 {
		b.WriteString("受け持たない受入基準: 無い（承認しても起票する課題は無い）")
		return JudgmentDataSection{Label: planDeferralSectionLabel, Content: b.String()}
	}
	if noFile {
		fmt.Fprintf(&b, "受け持たない受入基準: %d 件。取り込み元の Issue がある課題の範囲が全部の計画なので、承認しても課題として起票しない（残りの課題はオーナーが分けるときに作ってある）。\n", len(d.Deferred))
	} else {
		fmt.Fprintf(&b, "受け持たない受入基準: %d 件。承認すると、これらは課題として起票される。\n", len(d.Deferred))
	}
	for _, c := range d.Deferred {
		fmt.Fprintf(&b, "- %s: %s\n  理由: %s\n", c.ID, c.Text, c.Reason)
	}
	return JudgmentDataSection{Label: planDeferralSectionLabel, Content: strings.TrimRight(b.String(), "\n")}
}

// planFilesDeferred は、承認する計画が受け持たない受入基準を課題として起票するか。取り込み元の対応がある課題の範囲が全部（whole・null・省略）の計画は起票しない
// （分けるかをオーナーに聞いて残りの課題を作ってあり、起票すると同じ中身の課題が二重にできる）。取り込み元の対応が無い課題と、
// 一部だけ（partial）の計画（S3 より前から承認待ちだったもの）は今のまま起票する。
func planFilesDeferred(d planDeferral, hasSource bool) bool {
	return !hasSource || (d.Scope != nil && *d.Scope == SourceIssueScopePartial)
}

// planApprovalFilingError は、承認と同じトランザクションの中の残りの起票が誤りで終わったこと。承認・executed の対処の記録・仮決めを書かずに巻き戻す印。
type planApprovalFilingError struct{ err error }

func (e *planApprovalFilingError) Error() string { return "file deferred criteria: " + e.err.Error() }
func (e *planApprovalFilingError) Unwrap() error { return e.err }

// deferredChallengeBody は、受け持たない受入基準 1 件の課題の本文。基準の文・識別・計画の理由・元の課題の ID と計画の版・仕様の文書の場所。
func deferredChallengeBody(c planDeferredCriterion, origID string, planVersion int64, path string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(c.Text))
	fmt.Fprintf(&b, "\n\n- 基準の識別: %s\n- 計画で受け持たない理由: %s\n- 元の課題: %s（計画の版 %d）", c.ID, c.Reason, origID, planVersion)
	if strings.TrimSpace(path) != "" {
		fmt.Fprintf(&b, "\n- 仕様の文書: %s", path)
	}
	return b.String()
}

// fileDeferredCriteria は、承認する計画の版 planVersion が受け持たない受入基準を、基準 1 件につき課題 1 件として tc の書き込みの中で起票し、
// 作った課題の ID（"C-<n>"）を作った順（deferred_criteria の並び）で返す。起票できない計画・題名が不正な基準は誤り。
func (s *Store) fileDeferredCriteria(ctx context.Context, tc *transitionCtx, planVersion int64) ([]string, error) {
	var spec sql.NullString
	if err := tc.tx.QueryRowContext(ctx, `SELECT spec FROM task_plan WHERE challenge_id = ? AND version = ?`, tc.id, planVersion).Scan(&spec); err != nil {
		return nil, err
	}
	d, ok := loadPlanDeferral(spec.String)
	if !spec.Valid || !ok {
		return nil, fmt.Errorf("the plan version %d cannot be filed: %w", planVersion, ErrValidation)
	}
	filed := []string{}
	sb, err := loadSourceBindingByChallengeID(ctx, tc.tx, tc.id)
	if err != nil {
		return nil, err
	}
	if !planFilesDeferred(d, sb != nil) {
		return filed, nil
	}
	for _, c := range d.Deferred {
		if s.fileDeferredFault != nil {
			if err := s.fileDeferredFault(tc.tx, c.ID); err != nil {
				return nil, err
			}
		}
		cid, err := createDeferredCriterionChallenge(ctx, tc.tx, tc.rec, tc.current, c.Text, deferredChallengeBody(c, tc.current.ID, planVersion, d.Path))
		if err != nil {
			return nil, err
		}
		filed = append(filed, formatChallengeID(cid))
	}
	return filed, nil
}
