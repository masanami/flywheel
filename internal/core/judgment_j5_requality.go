package core

// 完了の検証（J5）の前に、PR の先頭が品質ゲートを通らずに動いていたら、J5 を呼ばずに品質ゲートを回し直させる（#1535）。
//
// フローの品質ゲート（ステップ quality）の記録は、PR の先頭と一致する版だけが品質の根拠になる（#1520）。レビュー待ちの間に
// 人が PR のブランチへ push した場合や、統合の取り込みの push で先頭が動いた場合、記録は古い版のままになる。そこで J5 を呼ぶと、
// 古い記録を見て差し戻し（not_met）を返し、差し戻しの上限（agent.ReworkLimit）を 1 回使ってしまう。レビュー対応が変更なしで返れば
// フローの先頭の確かめ（head-check）が品質ゲートを回し直すが（#1528）、それまでに J5 を 1 回むだに呼び、上限を減らす。
//
// ここでは、J5 の入力を作る前に、記録の版が PR の先頭と違うと分かった検証を、J5 を呼ばずに core が not_met の出力で閉じる。
// 出力は通常の J5 の run の経路（run の記録・写像・差し戻しの指摘の配達）を通し、判断の呼び出しの代わりに core が決めた固定の出力を返す
// 実行者（requalityInvoker）を使う。出力には requality の印を付け、差し戻しの上限（decideRework・タスクの検証の連続の数え）と
// 発生（verification_not_met）には数えない（コンフリクトの PR のための置き換えと同じ扱い）。
//
// 置き換えない場合（そのときは通常どおり J5 を呼び、数える。requalityBeforeJ5）:
//   - 同じ（記録の版・PR の先頭）の組の置き換えが、そのタスクにすでに 1 件でもある（品質ゲートが回らないまま同じ状態に戻ってきた。
//     たとえば先頭の確かめを持たないフロー）
//   - 最後の、置き換えでない J5 の run（または回答済みの保留）より後の置き換えが、差し戻しの上限に達している（先頭が動き続けても、
//     人に上がらないまま費用が掛かり続けない。コンフリクトの置き換えの J5 の run も「置き換えでない J5」なので、数えが 0 に戻る）
//   - PR がコンフリクトしている・マージ可否が未判定（コンフリクトによる差し戻しに置き換わるか、取り直した後に決める J5 の経路に任せる）

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// requalityJudgmentBudgetUSD は置き換えの run に置く上限額（USD）。判断の呼び出しは起動しないので費用は 0 で、上限の検査を通すための
// ごく小さい額。
const requalityJudgmentBudgetUSD = 0.000001

// activityKeyRequality は、品質ゲートを回し直させる置き換え（J5 を呼ばずに書いた not_met。検証していない差し戻し）の作業ログの after のキー。
// 値は {record_commit, head}。これがある not_met は、達成条件の未達ではない。
const activityKeyRequality = "requality"

// requalityActivity は作業ログの after に書く、置き換えの印。
func requalityActivity(q J5Requality) map[string]string {
	return map[string]string{"record_commit": q.RecordCommit, "head": q.Head}
}

// labelRequality は置き換えの run に残す入力の区画のラベル。
const labelRequality = "品質ゲートの記録が古い版"

// J5Requality は、品質ゲートの記録の版が PR の先頭と違うために、core が J5 を呼ばずに閉じた検証の印（出力の requality）。
type J5Requality struct {
	// RecordCommit は品質ゲートの記録の版（コミット）、Head は検証する PR の先頭。
	RecordCommit string
	Head         string
}

type j5RawRequality struct {
	RecordCommit string `json:"record_commit"`
	Head         string `json:"head"`
}

// staleQualityHead は、検証するタスクの品質ゲートの記録の版が、検証する PR の先頭と違うか。
// 品質ゲートのステップを持つ実行の、記録がある場合だけ判定する（回さない作りのフロー・記録がまだ無い実行・PR の先頭が取れない・
// 先頭が複数ある場合は、J5 に任せる）。
func staleQualityHead(rec *j5QualityRecord, prs []UpstreamPullRequestChecks) (*J5Requality, bool) {
	if rec == nil || !rec.HasStep || rec.Gate == nil {
		return nil, false
	}
	var heads []string
	for _, pr := range prs {
		if isOpenPR(pr) && pr.HeadSHA != "" {
			heads = append(heads, pr.HeadSHA)
		}
	}
	if len(heads) != 1 || sameCommit(heads[0], rec.Gate.CommitSHA) {
		return nil, false
	}
	return &J5Requality{RecordCommit: rec.Gate.CommitSHA, Head: heads[0]}, true
}

// requalityHistory は、課題 cid のタスク taskID の、検査を通った J5 の run のうち、品質ゲートを回し直させる置き換えの履歴。
type requalityHistory struct {
	// Pairs はこのタスクのすべての置き換えの（記録の版・PR の先頭）の組。
	Pairs []J5Requality
	// SinceCounted は、最後に数えた J5（置き換えでない J5 の run）と、最後の回答済みの保留より後の置き換えの回数。
	SinceCounted int
}

// loadRequalityHistory は requalityHistory を読む。
func loadRequalityHistory(ctx context.Context, tx *sql.Tx, cid, taskID int64) (*requalityHistory, error) {
	lastHold, err := loadJudgmentLimitLastHold(ctx, tx, cid, JudgmentJ5, &taskID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM run WHERE challenge_id = ? AND task_id = ? AND kind = 'judgment' AND judgment = 'J5' AND result = ? ORDER BY id ASC`,
		cid, taskID, string(RunResultSucceeded))
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	h := &requalityHistory{}
	for _, id := range ids {
		r, err := loadRunByID(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if r == nil {
			continue
		}
		v, ok := validateJ5Output([]byte(r.Output))
		if !ok {
			continue
		}
		if v.Requality == nil {
			h.SinceCounted = 0
			continue
		}
		h.Pairs = append(h.Pairs, *v.Requality)
		if lastHold != nil && holdIsAfterRun(*lastHold, *r) {
			continue
		}
		h.SinceCounted++
	}
	return h, nil
}

// requalityOutputMarker は、置き換えの出力（requalityOutput）に必ずある文字列。連続失敗の数え（Go の isRequalityOutput と、
// SQL の LIKE）は、どちらもこの文字列の一致で見分ける。履歴（loadRequalityHistory）だけは、組を読むために JSON を解釈する。
const requalityOutputMarker = `"requality":{`

// isRequalityOutput は、J5 の run の出力が、品質ゲートを回し直させる置き換えか（連続失敗の数えが飛ばす）。
func isRequalityOutput(output string) bool {
	return strings.Contains(output, requalityOutputMarker)
}

// requalityBeforeJ5 は、J5 を呼ぶ前に、品質ゲートを回し直させる置き換えにするかを決める。置き換えるなら印を返す。
// 置き換えない場合:
//   - PR がコンフリクトしている（J5 を呼び、コンフリクトによる差し戻しに置き換える。指摘を矛盾させない）
//   - PR のマージ可否が未判定（mergeable が null。push の直後に多い）。コンフリクトでないと言い切れないので、J5 の経路に任せる
//     （verifyTarget が、古い記録のときは判定の前に取り直すので、取り直しても未判定のままのときだけ）
//   - このタスクに、同じ（記録の版・PR の先頭）の組の置き換えがすでにある（品質ゲートが回らないまま戻ってきた）
//   - 最後に数えた J5（または回答済みの保留）より後の置き換えが、差し戻しの上限（reworkLimit）に達している
//     （先頭が動き続けても、人に上がらないまま費用が掛かり続けない）
func (s *Store) requalityBeforeJ5(ctx context.Context, vc *j5Context, prs []UpstreamPullRequestChecks, reworkLimit int) (*J5Requality, error) {
	q, ok := staleQualityHead(vc.Quality, prs)
	if !ok || vc.Task == nil || len(conflictingPullRequests(prs)) > 0 || len(unconfirmedMergeability(prs)) > 0 {
		return nil, nil
	}
	cid, ok := parseChallengeID(vc.Challenge.ID)
	if !ok {
		return nil, nil
	}
	var h *requalityHistory
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		h, err = loadRequalityHistory(ctx, tx, cid, taskIntID(vc.Task))
		return err
	}); err != nil {
		return nil, classifyReadWriteErr(err)
	}
	for _, p := range h.Pairs {
		if sameCommit(p.RecordCommit, q.RecordCommit) && sameCommit(p.Head, q.Head) {
			return nil, nil
		}
	}
	if reworkLimit > 0 && h.SinceCounted >= reworkLimit {
		return nil, nil
	}
	return q, nil
}

// requalityReason は置き換えの出力の reason。
func requalityReason(q J5Requality) string {
	return fmt.Sprintf("品質ゲートの記録の版（%s）が、検証する PR の先頭（%s）と一致しない。この先頭の品質ゲートの記録は無いので、検証の前に品質ゲートを回し直す"+
		"（完了の検証は呼んでいない。達成条件を満たしていないと判定したわけではなく、差し戻しの上限には数えない）", q.RecordCommit, q.Head)
}

// requalityFeedback は置き換えの出力の feedback（差し戻しの指摘。レビュー待ちの run のレビュー対応へ添え書きとして届く）。
func requalityFeedback(q J5Requality) string {
	return fmt.Sprintf("PR の先頭（%s）は、品質ゲートを回した版（%s）と一致しない（人の push・宛先の取り込みで動いたか、先頭の読み取りが遅れている）。"+
		"この差し戻しは、コードや試験の変更を求めていない。この先頭の品質ゲートは、このレビュー対応が終わった後に、フローが品質ゲートのステップで回して記録する"+
		"ので、この段で検査を実行し直さなくてよい。PR の新しいレビューコメントと、先頭の変更に未対応の指摘があれば対応する。なければコミットを足さず、"+
		"確かめた先頭と、この差し戻しが品質ゲートの回し直しだけを求めていることを根拠にして、変更なしで返す。", q.Head, q.RecordCommit)
}

// requalityOutput は置き換えの not_met の出力（J5 の出力の形。requality の印つき）。
func requalityOutput(q J5Requality) ([]byte, error) {
	return json.Marshal(map[string]any{
		"verdict":   string(J5VerdictNotMet),
		"reason":    requalityReason(q),
		"feedback":  requalityFeedback(q),
		"requality": j5RawRequality(q),
	})
}

// requalityInvoker は、判断の呼び出しを起動せず、core が決めた固定の出力を返す実行者（費用は 0）。
type requalityInvoker struct{ output []byte }

func (requalityInvoker) Available(context.Context) error { return nil }

func (r requalityInvoker) InvokeJudgment(context.Context, JudgmentLaunchInput) (JudgmentLaunchOutput, error) {
	zero := 0.0
	return JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: r.output, ReportedTotalCostUSD: &zero}, nil
}

// uncounted は、この not_met の出力が、差し戻しの上限と発生（verification_not_met）に数えない置き換え
// （コンフリクトの PR のため、または品質ゲートの回し直しのため）か。
func (v *j5ValidatedOutput) uncounted() bool {
	return v.ConflictOverriddenFrom != "" || v.Requality != nil
}
