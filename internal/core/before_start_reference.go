package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// 「着手まで」の参考の数字（docs/features/before-start-evaluation.md の「6. 参考の数字」）。
// 課題ごとに 11 個の値か「記録なし」（nil）を求め、前と後の組ごとに平均か中央値にまとめる。読み取りだけで、ストアを書かない。
// 記録なしの課題はその値の計算に入れず、組の全部が記録なしなら値は nil（0 と見分ける）。

// ReferenceMetric は参考の数字の値の名前。
type ReferenceMetric string

// 参考の数字の 11 個の値（画面の表の順）。
const (
	// ReferenceDecisionChanges は課題にした後の決め直しの回数（平均）。
	ReferenceDecisionChanges ReferenceMetric = "decision_changes"
	// ReferenceChatCostUSD は対話の費用（USD。平均）。
	ReferenceChatCostUSD ReferenceMetric = "chat_cost_usd"
	// ReferenceCriteriaCount は完成の確認項目の数（平均）。
	ReferenceCriteriaCount ReferenceMetric = "criteria_count"
	// ReferenceCriteriaPerItem は依頼 1 項目あたりの確認項目の数（中央値）。
	ReferenceCriteriaPerItem ReferenceMetric = "criteria_per_request_item"
	// ReferenceDraftAttempts は下書きを書いた回数（平均）。
	ReferenceDraftAttempts ReferenceMetric = "draft_attempts"
	// ReferenceDraftQuestions は出た問いの数（平均）。
	ReferenceDraftQuestions ReferenceMetric = "draft_questions"
	// ReferenceRequestDifferences は依頼と違う点の数（平均）。
	ReferenceRequestDifferences ReferenceMetric = "request_differences"
	// ReferenceReplans は計画の作り直しの回数（平均）。
	ReferenceReplans ReferenceMetric = "replans"
	// ReferencePlanRejections はオーナーの差し戻しの回数（平均）。
	ReferencePlanRejections ReferenceMetric = "plan_rejections"
	// ReferenceDraftAndPlanCostUSD は下書きと計画の費用（USD。平均）。
	ReferenceDraftAndPlanCostUSD ReferenceMetric = "draft_and_plan_cost_usd"
	// ReferenceWaitHours は待機時間（時間。中央値）。課題を作ってから計画の版 1 ができるまで。
	ReferenceWaitHours ReferenceMetric = "wait_hours"
)

type referenceDef struct {
	metric ReferenceMetric
	median bool
}

// referenceDefs は 11 個の値と、まとめ方（中央値か、平均か）。
var referenceDefs = []referenceDef{
	{ReferenceDecisionChanges, false},
	{ReferenceChatCostUSD, false},
	{ReferenceCriteriaCount, false},
	{ReferenceCriteriaPerItem, true},
	{ReferenceDraftAttempts, false},
	{ReferenceDraftQuestions, false},
	{ReferenceRequestDifferences, false},
	{ReferenceReplans, false},
	{ReferencePlanRejections, false},
	{ReferenceDraftAndPlanCostUSD, false},
	{ReferenceWaitHours, true},
}

// ReferenceValues は値の名前ごとの数。記録のある課題が無い値は nil。11 個の全部をキーに持つ。
type ReferenceValues map[ReferenceMetric]*float64

func newReferenceValues() ReferenceValues {
	out := make(ReferenceValues, len(referenceDefs))
	for _, d := range referenceDefs {
		out[d.metric] = nil
	}
	return out
}

// aggregateReference は課題ごとの値を、値ごとに平均か中央値にまとめる。nil（記録なし）は数えない。
func aggregateReference(perChallenge []ReferenceValues) ReferenceValues {
	out := newReferenceValues()
	for _, d := range referenceDefs {
		var xs []float64
		for _, pc := range perChallenge {
			if v := pc[d.metric]; v != nil {
				xs = append(xs, *v)
			}
		}
		if len(xs) == 0 {
			continue
		}
		var r float64
		if d.median {
			r = medianOf(xs)
		} else {
			r = meanOf(xs)
		}
		out[d.metric] = &r
	}
	return out
}

func meanOf(xs []float64) float64 {
	var sum float64
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

// medianOf は中央値。件数が偶数なら中央の 2 つの平均。xs は空でない。
func medianOf(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// countRequestDocumentItems は要求の文書の箇条書きの数。行頭（字下げを含む）が「- 」「* 」「+ 」「1. 」の形の行を 1 項目と数える。
// 入れ子も数え、コードの囲み（``` か ~~~）の中と表の行（先頭が「|」）は数えない。
func countRequestDocumentItems(body string) int {
	n := 0
	var fence string // 開いている囲みの記号（`` か ~）と長さ
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if fence != "" {
			// 閉じる囲みは、同じ記号で、開いた囲み以上の長さで、記号だけの行。
			if run := fenceRun(trimmed); run != "" && run[0] == fence[0] && len(run) >= len(fence) && strings.Trim(trimmed, run[:1]+" \t") == "" {
				fence = ""
			}
			continue
		}
		if run := fenceRun(trimmed); run != "" {
			fence = run
			continue
		}
		if strings.HasPrefix(trimmed, "|") {
			continue
		}
		if isBulletLine(trimmed) {
			n++
		}
	}
	return n
}

// fenceRun は、行頭が 3 つ以上並んだ ` か ~ ならその並び、そうでなければ空文字列。
func fenceRun(trimmed string) string {
	if trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return ""
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == trimmed[0] {
		n++
	}
	if n < 3 {
		return ""
	}
	return trimmed[:n]
}

// isBulletLine は、字下げを除いた行が箇条書きの形（「- 」「* 」「+ 」「<数字>. 」）で始まるか。
func isBulletLine(s string) bool {
	if len(s) >= 2 && (s[0] == '-' || s[0] == '*' || s[0] == '+') && s[1] == ' ' {
		return true
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i > 0 && len(s) >= i+2 && s[i] == '.' && s[i+1] == ' '
}

func refValue(v float64) *float64 { return &v }

// loadReferenceValues は課題 cid の 11 個の値を、記録のあるものだけ埋めて返す。課題は計画の版 1 を持つこと。
func loadReferenceValues(ctx context.Context, tx *sql.Tx, cid int64, chat map[int64]int64) (ReferenceValues, error) {
	out := newReferenceValues()

	// 計画の版。
	type planRow struct {
		spec      string
		createdAt string
	}
	var plans []planRow
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(spec, ''), created_at FROM task_plan WHERE challenge_id = ? ORDER BY version`, cid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p planRow
		if err := rows.Scan(&p.spec, &p.createdAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		plans = append(plans, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if len(plans) == 0 {
		return out, nil
	}
	latest := plans[len(plans)-1]
	out[ReferenceReplans] = refValue(float64(len(plans) - 1))

	// 決め直し: 「変えた」と書かれた版の数。記録なしの版が 1 つでもあれば記録なし。
	changed, known := 0, true
	for _, p := range plans {
		var raw j2RawOutput
		if strings.TrimSpace(p.spec) == "" || json.Unmarshal([]byte(p.spec), &raw) != nil {
			known = false
			break
		}
		dc := parseRequestDecisionChanged(raw.RequestDecisionChanged)
		if dc == nil {
			known = false
			break
		}
		if *dc {
			changed++
		}
	}
	if known {
		out[ReferenceDecisionChanges] = refValue(float64(changed))
	}

	// いちばん新しい版の確認項目の数と違う点の数。
	var latestRaw j2RawOutput
	if strings.TrimSpace(latest.spec) != "" && json.Unmarshal([]byte(latest.spec), &latestRaw) == nil {
		if diffs := parseRequestDifferences(latestRaw.RequestDifferences); diffs != nil {
			out[ReferenceRequestDifferences] = refValue(float64(len(diffs)))
		}
	}
	var criteriaCount *int
	if list, err := loadPlanAcceptanceCriteria(latest.spec); err == nil && list != nil {
		n := len(list.Items)
		criteriaCount = &n
		out[ReferenceCriteriaCount] = refValue(float64(n))
	}
	if criteriaCount != nil {
		doc, err := loadRequestDocument(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		if doc != nil {
			if items := countRequestDocumentItems(doc.Body); items > 0 {
				out[ReferenceCriteriaPerItem] = refValue(float64(*criteriaCount) / float64(items))
			}
		}
	}

	// 待機時間。
	var challengeCreated string
	if err := tx.QueryRowContext(ctx, `SELECT created_at FROM challenge WHERE id = ?`, cid).Scan(&challengeCreated); err != nil {
		return nil, err
	}
	if from, err := parseTimestamp(challengeCreated); err == nil {
		if to, err := parseTimestamp(plans[0].createdAt); err == nil {
			out[ReferenceWaitHours] = refValue(to.Sub(from).Hours())
		}
	}

	// 対話の費用（1 件も振り分けられていなければ記録なし。chat は課題ごとの費用の合計を一括で集計したもの）。
	if micros, ok := chat[cid]; ok {
		out[ReferenceChatCostUSD] = refValue(microsToUSD(micros))
	}

	// 下書きづくりの記録（無ければ記録なし）。
	draft, err := loadSpecDraft(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	if draft != nil {
		out[ReferenceDraftAttempts] = refValue(float64(draft.Attempts))
		seen := map[string]bool{}
		for _, a := range draft.Answers {
			if a.Kind == SpecDraftAnswerKindAnswer {
				seen[a.Question] = true
			}
		}
		for _, q := range draft.Questions {
			seen[q.Question] = true
		}
		out[ReferenceDraftQuestions] = refValue(float64(len(seen)))
	}

	// オーナーの差し戻し（スーパーバイザーが差し戻す経路があれば除く）。
	var rejected int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM approval WHERE challenge_id = ? AND kind = ? AND decision = ? AND actor <> ?`,
		cid, string(ApprovalKindPlan), string(ApprovalDecisionRejected), supervisorActorName).Scan(&rejected); err != nil {
		return nil, err
	}
	out[ReferencePlanRejections] = refValue(float64(rejected))

	// 下書きと計画の費用。費用の分からない計画の実行があれば記録なし。
	// 下書きづくりは、費用不明のステップ（contract_run_step.cost_unknown）を持つ実行があれば不明。
	// 計画は、費用が無い、または出所が不明（上限額での計上）の実行があれば不明。
	var specMicros, planMicros int64
	var specUnknown, planUnknown int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost_usd), 0),
		COALESCE(SUM(EXISTS (SELECT 1 FROM contract_run_step st WHERE st.contract_run_id = contract_run.id AND st.cost_unknown = 1)), 0)
		FROM contract_run WHERE challenge_id = ? AND kind = ?`, cid, contractRunKindSpec).Scan(&specMicros, &specUnknown); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost_usd IS NULL OR cost_source = ?), 0), COALESCE(SUM(cost_usd), 0) FROM run WHERE challenge_id = ? AND kind = ? AND judgment = ?`,
		string(CostSourceUnknown), cid, string(runKindJudgment), string(judgmentJ2)).Scan(&planUnknown, &planMicros); err != nil {
		return nil, err
	}
	if specUnknown == 0 && planUnknown == 0 {
		out[ReferenceDraftAndPlanCostUSD] = refValue(microsToUSD(specMicros + planMicros))
	}
	return out, nil
}

// loadReferenceForChallenges は課題 ids それぞれの値を読む。
func loadReferenceForChallenges(ctx context.Context, tx *sql.Tx, ids []int64) ([]ReferenceValues, error) {
	chat := map[int64]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT charged_challenge_id, COALESCE(SUM(cost_usd), 0) FROM chat_message WHERE charged_challenge_id IS NOT NULL GROUP BY charged_challenge_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var cid, micros int64
		if err := rows.Scan(&cid, &micros); err != nil {
			_ = rows.Close()
			return nil, err
		}
		chat[cid] = micros
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	out := make([]ReferenceValues, 0, len(ids))
	for _, id := range ids {
		v, err := loadReferenceValues(ctx, tx, id, chat)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if v == nil {
			v = newReferenceValues()
		}
		out = append(out, v)
	}
	return out, nil
}
