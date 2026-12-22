package core

// このファイルは、完了確認で人間が差し戻した理由（遷移 T15）を次の J3・委譲の再開・J5 の入力へ、
// 計画の承認での差し戻しの理由（kind=plan）を次の J2 の入力へ渡すための収集と整形を持つ。
// （完了確認の分の説明:）次の J3・委譲の再開・J5 の
// 入力へ渡すための収集と整形を持つ。理由は approval の行（kind=completion・decision=rejected）の
// reason にあり、`--relayed` で記録した差し戻しでも同じ（relay_quote は会話の手がかりで、理由ではない）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CompletionRejection は完了確認での差し戻し 1 件（人間が書いた理由と、差し戻した日時）。
type CompletionRejection struct {
	DecidedAt time.Time
	Reason    string
}

// loadCompletionRejections は課題の完了確認での差し戻しを、古い順（記録した順）に返す。
// 計画の承認での差し戻し・完了確認は含めない。
func loadCompletionRejections(ctx context.Context, tx *sql.Tx, challengeID int64) ([]CompletionRejection, error) {
	return loadRejectionsOfKind(ctx, tx, challengeID, ApprovalKindCompletion)
}

// loadPlanRejections は課題の計画の承認での差し戻しを、古い順（記録した順）に返す（J2 の入力へ渡す）。
// 完了確認での差し戻し・計画の承認は含めない。
func loadPlanRejections(ctx context.Context, tx *sql.Tx, challengeID int64) ([]CompletionRejection, error) {
	return loadRejectionsOfKind(ctx, tx, challengeID, ApprovalKindPlan)
}

func loadRejectionsOfKind(ctx context.Context, tx *sql.Tx, challengeID int64, kind ApprovalKind) ([]CompletionRejection, error) {
	approvals, err := loadApprovals(ctx, tx, challengeID)
	if err != nil {
		return nil, err
	}
	var out []CompletionRejection
	for _, a := range approvals {
		if a.Kind != kind || a.Decision != ApprovalDecisionRejected || a.Reason == nil {
			continue
		}
		if reason := strings.TrimSpace(*a.Reason); reason != "" {
			out = append(out, CompletionRejection{DecidedAt: a.DecidedAt, Reason: reason})
		}
	}
	return out, nil
}

// CompletionRejectionsSectionLabel は、差し戻しの理由を判断点の入力・委譲の標準入力へ入れるときの区画の名前
// （J3・J5 の指示文がこの名前で区画を指す）。
const CompletionRejectionsSectionLabel = "人間の差し戻し"

// PlanRejectionsSectionLabel は、計画の差し戻しの理由を J2 の入力へ入れるときの区画の名前（J2 の指示文がこの名前で区画を指す）。
const PlanRejectionsSectionLabel = "人間の計画の差し戻し"

// formatCompletionRejectionsSection は差し戻しの理由を、日付つきで古い順のテキストへ整形する。
// 差し戻しが無ければ空文字列を返す（呼び出し側はこの場合に区画を作らない）。
func formatCompletionRejectionsSection(rs []CompletionRejection) string {
	return formatRejectionsWithHeader("人間が成果物を確認して差し戻した理由。元の達成条件に足した、満たすべき条件である。古い順に並べている。"+
		"後の差し戻しが前の差し戻しの方針を置き換えているときは、後のものに従う。", rs)
}

// formatPlanRejectionsSection は計画の差し戻しの理由を、日付つきで古い順のテキストへ整形する。
// 差し戻しが無ければ空文字列を返す（呼び出し側はこの場合に区画を作らない）。
func formatPlanRejectionsSection(rs []CompletionRejection) string {
	return formatPlanRejectionsSectionSince(rs, nil)
}

// 前の計画の版との前後の印（J2 が決め直しの記録を真・偽で書き分けるための入力）。
const (
	afterPrevPlanMark  = "前の計画の版より後"
	beforePrevPlanMark = "前の計画の版より前"
)

// prevPlanMark は at が前の計画の版の作成日時より後か前かの印を返す。前の版が無い（prev が nil）ときは空。
func prevPlanMark(at, prev *time.Time) string {
	if prev == nil || at == nil {
		return ""
	}
	// 同時刻は後に数える（差し戻しは、その計画の作成より前にはならない）。
	if !at.Before(*prev) {
		return afterPrevPlanMark
	}
	return beforePrevPlanMark
}

// formatPlanRejectionsSectionSince は formatPlanRejectionsSection に、各差し戻しが前の計画の版（prev）より後かの印を添える。
// prev が nil（最初の計画）なら印を付けない。
func formatPlanRejectionsSectionSince(rs []CompletionRejection, prev *time.Time) string {
	header := "人間が計画を確認して差し戻した理由。次の計画が満たすべき条件である。古い順に並べている。" +
		"後の差し戻しが前の差し戻しの方針を置き換えているときは、後のものに従う。"
	if prev != nil {
		header += "各項目の日付の後ろの印は、前の計画の版の作成より後か前かを示す。"
	}
	return formatRejectionsWithMarks(header, rs, prev)
}

func formatRejectionsWithHeader(header string, rs []CompletionRejection) string {
	return formatRejectionsWithMarks(header, rs, nil)
}

func formatRejectionsWithMarks(header string, rs []CompletionRejection, prev *time.Time) string {
	if len(rs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(header)
	for i, r := range rs {
		mark := ""
		if m := prevPlanMark(&r.DecidedAt, prev); m != "" {
			mark = "（" + m + "）"
		}
		fmt.Fprintf(&b, "\n\n%d. %s%s\n%s", i+1, r.DecidedAt.UTC().Format("2006-01-02"), mark, r.Reason)
	}
	return b.String()
}

// completionRejectionsForReplan は、計画を作り直す J2 の入力へ渡す完了の差し戻しの理由（古い順）と、済みのタスクを残す道かどうか。
type completionRejectionsForReplan struct {
	Items []CompletionRejection
	// KeepsDoneTasks は統合先を使う課題か。済みのタスクをやり直さず、足りない分のタスクだけを出す（統合先を使わない課題の
	// 直しによる作り直しは、直しに合わせて計画を作り直すので、この文を入れない）。
	KeepsDoneTasks bool
}

// loadCompletionRejectionsForReplan は、完了の差し戻しが計画を作り直す道（分類済）へ送った課題の、最新の計画の承認より後の完了の差し戻し
// （古い順）を返す（J2 の入力へ渡す）。計画を作り直す道へ送るのは、統合先を使う課題と、計画にまだ入っていない直しが残る課題
// （hasProvisionalReplanCorrection）。どちらでもない課題・最新の計画より前の差し戻しは、返さない。
func loadCompletionRejectionsForReplan(ctx context.Context, tx *sql.Tx, challengeID int64) (completionRejectionsForReplan, error) {
	var out completionRejectionsForReplan
	integ, err := challengeUsesIntegration(ctx, tx, challengeID)
	if err != nil {
		return out, err
	}
	out.KeepsDoneTasks = integ != nil && *integ
	if !out.KeepsDoneTasks {
		has, err := hasProvisionalReplanCorrection(ctx, tx, challengeID)
		if err != nil || !has {
			return out, err
		}
	}
	rs, err := loadCompletionRejections(ctx, tx, challengeID)
	if err != nil || len(rs) == 0 {
		return out, err
	}
	var planAt sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT MAX(decided_at) FROM approval WHERE challenge_id = ? AND kind = ? AND decision = ?`, challengeID, string(ApprovalKindPlan), string(ApprovalDecisionApproved)).Scan(&planAt); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if !planAt.Valid {
		out.Items = rs
		return out, nil
	}
	at, err := parseTimestamp(planAt.String)
	if err != nil {
		return out, err
	}
	for _, r := range rs {
		if r.DecidedAt.After(at) {
			out.Items = append(out.Items, r)
		}
	}
	return out, nil
}

// CompletionRejectionsForReplanSectionLabel は、完了の差し戻しの理由を J2 の入力へ入れるときの区画の名前（J2 の指示文がこの名前で区画を指す）。
const CompletionRejectionsForReplanSectionLabel = "人間の成果物の差し戻し"

// formatCompletionRejectionsForReplanSectionSince は、計画を作り直す J2 の入力の、完了の差し戻しの理由の区画の本文（差し戻しが無ければ空）。各差し戻しが前の計画の版（prev）より後かの印を添える。prev が nil なら印を付けない。
func formatCompletionRejectionsForReplanSectionSince(r completionRejectionsForReplan, prev *time.Time) string {
	keep := ""
	if r.KeepsDoneTasks {
		keep = "済みのタスクはやり直さず、足りない分のタスクだけを出す。"
	}
	header := "人間が完了確認で差し戻した理由。次の計画が満たすべき条件である。" + keep + "古い順に並べている。" +
		"後の差し戻しが前の差し戻しの方針を置き換えているときは、後のものに従う。"
	if prev != nil {
		header += "各項目の日付の後ろの印は、前の計画の版の作成より後か前かを示す。"
	}
	return formatRejectionsWithMarks(header, r.Items, prev)
}
