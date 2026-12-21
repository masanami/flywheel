package core

// このファイルは、計画が取り込み元の Issue の一部だけのときの「分けますか」の保留（選択肢と問いの文）を作る。

import (
	"context"
	"database/sql"
	"strings"
)

// 分けるかの保留（plan_split）の選択肢の識別。
const (
	planSplitOptionSplit     = "split"
	planSplitOptionKeepWhole = "keep_whole"
)

// PlanSplitHoldPreamble は分けるかの保留の問いの冒頭の固定の文。
const PlanSplitHoldPreamble = "この計画は、取り込み元の Issue の一部しか扱いません。残りを別の課題に分けますか。分けるときは、対話の欄で伝えてください（対話の欄の AI が、残りの課題を作り、元の Issue を直します）。画面のボタンで選べるのは「分けずに全部をこの課題で扱う」だけです。"

// planSplitHoldOptions は分けるかの保留の選択肢（この並び）。
func planSplitHoldOptions() []HoldOption {
	return []HoldOption{
		{ID: planSplitOptionSplit, Label: "分ける"},
		{ID: planSplitOptionKeepWhole, Label: "分けずに全部をこの課題で扱う"},
	}
}

// planSplitQuestion は分けるかの保留の問い（固定の文＋出力の question。この計画で扱う範囲と残りの区切りの案は question が持つ）。
func planSplitQuestion(question *string) string {
	if question != nil && strings.TrimSpace(*question) != "" {
		return PlanSplitHoldPreamble + "\n\n" + strings.TrimSpace(*question)
	}
	return PlanSplitHoldPreamble
}

// planSplitAnswered は課題に、理由が plan_split で回答が split の保留が 1 件以上あるか（「分ける」と答えた課題か）。新しい列は使わない。
func planSplitAnswered(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM hold WHERE challenge_id = ? AND reason = ? AND answer_option = ?`,
		cid, string(holdReasonPlanSplit), planSplitOptionSplit).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}
