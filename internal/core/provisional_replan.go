package core

// このファイルは、SV の仮決めを直したこと（provisional correct）を、計画を作る判断点（J2）の入力へ渡す区画
// 「仮決めの直し」の組み立てを持つ。直しはオーナーの決定で、課題を分類済へ戻した後の J2 がこの区画を読んで計画を作り直す。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ProvisionalCorrectionSectionLabel は J2 の入力で、仮決めの直しを渡すデータの区画の名前。
const ProvisionalCorrectionSectionLabel = "仮決めの直し"

// provisionalCorrectionNote は区画「仮決めの直し」の材料。
type provisionalCorrectionNote struct {
	// Items は、直した順（直した時刻・ID の昇順）の直された仮決め。
	Items []ProvisionalDecision
	// PlanVersion・PlanBody・Spent は前の計画（無ければ PlanBody が空）。replanNote と同じ意味。
	PlanVersion int
	PlanBody    string
	Spent       bucketSpend
}

// provisionalCorrectionsNotInPlan は、課題の「計画にまだ入っていない直し」を ID の昇順で返す。正本の判定を持つ 1 か所で、
// 計画を作る判断点の区画「仮決めの直し」・人の完了の承認と自動の完了の断り・完了の差し戻し（T15）の行き先が、すべてこれを使う（決定 16）。
// 該当するのは、効果が replan の直し（status が corrected）のうち、直した時刻が最新の計画の作成時刻より後のもの（計画が無ければ全部）。
// 効果が new_challenge・none の直しは数えない。時刻の比べ方は、同時刻の直しを計画に入っている側に数える（`>`）。
func provisionalCorrectionsNotInPlan(ctx context.Context, tx *sql.Tx, challengeID int64) ([]ProvisionalDecision, error) {
	var planCreatedAt string
	err := tx.QueryRowContext(ctx,
		`SELECT created_at FROM task_plan WHERE challenge_id = ? ORDER BY version DESC LIMIT 1`, challengeID).Scan(&planCreatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	where := `WHERE p.challenge_id = ? AND p.status = ? AND p.correction_effect = ?`
	args := []any{challengeID, string(ProvisionalStatusCorrected), string(ProvisionalCorrectionReplan)}
	if err == nil {
		where += ` AND p.confirmed_at > ?`
		args = append(args, planCreatedAt)
	}
	return queryProvisionalDecisions(ctx, tx, where, args...)
}

// loadProvisionalCorrectionNote は、課題の計画にまだ入っていない直し（provisionalCorrectionsNotInPlan）を、直した順に返す。
// 該当が無ければ nil（区画を入れない）。
func loadProvisionalCorrectionNote(ctx context.Context, tx *sql.Tx, challengeID int64) (*provisionalCorrectionNote, error) {
	items, err := provisionalCorrectionsNotInPlan(ctx, tx, challengeID)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	var n provisionalCorrectionNote
	err = tx.QueryRowContext(ctx,
		`SELECT version, body FROM task_plan WHERE challenge_id = ? ORDER BY version DESC LIMIT 1`, challengeID).Scan(&n.PlanVersion, &n.PlanBody)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	hasPlan := err == nil
	// 直した順。時刻はミリ秒精度で同時刻がありうるので、直した操作の作業ログの行の順で並べる。
	order := map[string]int64{}
	rows, err := tx.QueryContext(ctx,
		`SELECT entity_id, MIN(id) FROM activity WHERE entity = 'provisional_decision' AND action = ? GROUP BY entity_id`, ActivityActionProvisionalCorrect)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var eid, aid int64
		if err := rows.Scan(&eid, &aid); err != nil {
			_ = rows.Close()
			return nil, err
		}
		order[formatProvisionalDecisionID(eid)] = aid
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	sort.SliceStable(items, func(i, j int) bool { return order[items[i].ID] < order[items[j].ID] })
	n.Items = items
	if hasPlan {
		if n.Spent, err = loadBucketSpend(ctx, tx, challengeID, int64(n.PlanVersion)); err != nil {
			return nil, err
		}
	} else {
		n.PlanVersion, n.PlanBody = 0, ""
	}
	return &n, nil
}

// signature は直された仮決めの ID の並び（J2 の入力を読んだ後に直しが増えたかを、計画の保存の時点で照合するのに使う）。
func (n *provisionalCorrectionNote) signature() string {
	if n == nil {
		return ""
	}
	ids := make([]string, 0, len(n.Items))
	for _, d := range n.Items {
		ids = append(ids, d.ID)
	}
	return strings.Join(ids, ",")
}

// formatProvisionalCorrectionSectionSince は J2 の入力の区画「仮決めの直し」の本文。各直しが前の計画の版（prev）より後かの印を添える。prev が nil（最初の計画）なら印を付けない。
func formatProvisionalCorrectionSectionSince(n *provisionalCorrectionNote, prev *time.Time) string {
	var b strings.Builder
	b.WriteString("オーナーが、SV（スーパーバイザー）の仮決めを直した。直しはオーナーの決定であり、前の計画・SV が決めたことと食い違う点は直しに従う。" +
		"この課題の計画を、直しに合わせて作り直す。\n")
	for i, d := range n.Items {
		mark := ""
		if m := prevPlanMark(d.ConfirmedAt, prev); m != "" {
			mark = "。直した時期: " + m
		}
		fmt.Fprintf(&b, "\n%d. %s（種類: %s%s）\n", i+1, d.ID, d.Kind, mark)
		b.WriteString("問い:\n" + strings.Join(d.Questions, "\n") + "\n")
		b.WriteString("SV が決めたこと:\n" + d.Decision + "\n")
		text := ""
		if d.CorrectionText != nil {
			text = *d.CorrectionText
		}
		b.WriteString("直しの文:\n" + text + "\n")
	}
	if n.PlanBody != "" {
		b.WriteString("\n前の計画の作業が一部または全部行われていれば、成果物は引き継がれ、新しい計画の達成条件に合わせて直される。\n")
		fmt.Fprintf(&b, "\n前の計画（版 %d）の本文:\n%s\n", n.PlanVersion, n.PlanBody)
		fmt.Fprintf(&b, "\n前の計画の版までに使った費用（新しい計画の枠から引かれる積み上げの額）: 実装枠 %s USD・レビュー対応枠 %s USD\n",
			formatUSDAmount(microsToUSD(n.Spent.Impl)), formatUSDAmount(microsToUSD(n.Spent.Review)))
		b.WriteString("使った費用は計画の版をまたいで積み上がる。タスクが 1 個の計画では、実装枠・レビュー対応枠をそれぞれの使った額を含む上限として書く。\n")
		b.WriteString("統合先を使う課題（タスクが 2 個以上）では、使った費用の合計は課題の見込みに含める。タスクごとの枠には、そのタスクで使う分だけを書き、使った費用の合計を各枠へ重ねて入れない。\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// hasProvisionalReplanCorrection は、課題に、計画を作り直す直し（効果 replan）の仮決めがあるか。
func hasProvisionalReplanCorrection(ctx context.Context, tx *sql.Tx, challengeID int64) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM provisional_decision WHERE challenge_id = ? AND status = ? AND correction_effect = ?`,
		challengeID, string(ProvisionalStatusCorrected), string(ProvisionalCorrectionReplan)).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}
