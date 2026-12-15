package core

// このファイルは、保留への回答に付ける「範囲が変わる」印（T12・docs/features/m1-core.md §状態機械）の
// 後続の流れを持つ。印の付いた回答は課題を分類済へ戻す（transition.go の IfReplan）。計画を作る判断点（J2）が
// 回答の文と前の計画を読んで計画を作り直し、計画の承認待ちへ進める（初回の計画と同じゲート）。承認の後の委譲は
// 前の計画の成果物（接続先の成果物。変更の提案・作業ブランチ）を引き継ぎ、使った費用は計画の版をまたいで
// 積み上がる（loadBucketSpend）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ReplanSectionLabel は J2 の入力で、計画の作り直しの材料を渡すデータの区画の名前。
// invoker のテストが指示文の区画名と突き合わせるために公開する。
const ReplanSectionLabel = "計画の作り直し"

// labelPreviousDeliverable は J3 の入力で、前の計画の成果物を渡すデータの区画の名前。
const labelPreviousDeliverable = "前の計画の成果物"

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ReplanAllowedFrom は、保留の直前の状態 from の保留へ、印の付いた回答ができるか。
func ReplanAllowedFrom(from Status) bool {
	for _, s := range replanSources {
		if s == from {
			return true
		}
	}
	return false
}

// contractRunWorkingTx は、課題に「作業している契約の実行」があるかを、呼び出し側の書き込み（読み取り）のトランザクションの中で返す。
// 人の作り直しの回答（ExecuteAnswer の replan の検査）・スーパーバイザーの手 replan を事前に外す判定・手の実行の断り（rejected）が共有する。
//
// 作業している契約の実行は、開いていて最後に読んだ状態が running のタスクの実行（「入れてよい」を返して委譲先が受け取った実行は、終わるか
// レビュー待ちへ戻るまで running を返すので含まれる。保留の間の成功が未処理のものも含む）と、「入れてよい」を返そうとして届いたか分からない実行
// （通す中身があり、届いた記録が無く、最後に読んだ状態が終わりでない。委譲先が入れている最中かもしれない。次の状態の確認で決まれば解ける）。
// あるときは、動いている作業が作り直す前の計画のまま進む・検証中へ進むので、計画の作り直しは成立させない。
// 届いた記録のあるレビュー待ち（land_refused）・問い待ちのタスクの実行、終わりを読んだ実行と、上げる依頼は、作り直した計画の承認の後に
// 取り消すので、あっても受ける。
func contractRunWorkingTx(ctx context.Context, tx *sql.Tx, challengeID int64) (bool, error) {
	var working int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run WHERE challenge_id = ? AND kind = ? AND (
		(ended_at IS NULL AND state = ?)
		OR (ended_at IS NULL AND COALESCE(land_ref, '') <> '' AND land_delivered = 0 AND state NOT IN (?, ?, ?))
		OR held_success = 1)`,
		challengeID, contractRunKindTask, string(ContractStateRunning),
		string(ContractStateSucceeded), string(ContractStateFailed), string(ContractStateCancelled)).Scan(&working); err != nil {
		return false, err
	}
	return working > 0, nil
}

// replanNote は計画の作り直しの材料。
type replanNote struct {
	// Question・Answer は、印の付いた最後の回答の保留の問いと回答。
	Question string
	Answer   string
	// Reason は、その保留の理由（holdReason の値。無ければ空）。
	Reason string
	// PlanVersion・PlanBody は、課題の最新の計画の版と本文（前の計画）。
	PlanVersion int
	PlanBody    string
	// PlanCreatedAt は最新の計画の作成時刻（回答より後の計画は、回答を踏まえて作り直した計画）。
	PlanCreatedAt string
	// AnsweredAt は回答の時刻。
	AnsweredAt string
	// Spent は、前の計画の版までに使った枠ごとの費用（積み上げの対象の額。loadBucketSpend）。
	Spent bucketSpend
}

// loadReplanNote は、課題に印の付いた回答済みの保留があるとき、その最後のものと最新の計画を返す。無ければ nil。
func loadReplanNote(ctx context.Context, tx *sql.Tx, challengeID int64) (*replanNote, error) {
	var n replanNote
	var answeredAt string
	err := tx.QueryRowContext(ctx,
		`SELECT question, answer, answered_at, COALESCE(reason, '') FROM hold WHERE challenge_id = ? AND replan = 1 AND answer IS NOT NULL ORDER BY id DESC LIMIT 1`,
		challengeID).Scan(&n.Question, &n.Answer, &answeredAt, &n.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var planCreatedAt string
	err = tx.QueryRowContext(ctx,
		`SELECT version, body, created_at FROM task_plan WHERE challenge_id = ? ORDER BY version DESC LIMIT 1`, challengeID).Scan(&n.PlanVersion, &n.PlanBody, &planCreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		n.AnsweredAt = answeredAt
		return &n, nil
	}
	if err != nil {
		return nil, err
	}
	n.PlanCreatedAt = planCreatedAt
	n.AnsweredAt = answeredAt
	if n.Spent, err = loadBucketSpend(ctx, tx, challengeID, int64(n.PlanVersion)); err != nil {
		return nil, err
	}
	return &n, nil
}

// ChallengeCheckFindingsSectionLabel は、課題の単位の確かめ（J5）が満たしていないとした保留への、計画を作り直す回答の後の J2 の入力で、
// その確かめの指摘を渡すデータの区画の名前（J2 の指示文がこの名前で区画を指す）。
const ChallengeCheckFindingsSectionLabel = "課題の単位の確かめの指摘"

// DoneTasksSectionLabel は、統合先へ入った済みのタスクを J2 の入力へ渡すデータの区画の名前（J2 の指示文がこの名前で区画を指す）。
const DoneTasksSectionLabel = "済みのタスク"

// formatChallengeCheckFindingsSection は、課題の単位の確かめが満たしていないとした保留の問い（J5 の理由と指摘を含む）の、J2 の入力の区画の本文。
func formatChallengeCheckFindingsSection(n *replanNote) string {
	return "課題の単位の確かめ（統合先に集めた全体を、課題の完了条件で確かめた結果）が満たしていないとし、人間が計画を作り直す回答をした。" +
		"次の計画は、この指摘を直すタスクを、足りない分として出す。\n\n" + strings.TrimSpace(n.Question)
}

// formatDoneTasksSection は J2 の入力の区画「済みのタスク」の本文（題名と完了条件。済みのタスクが無ければ空）。
// 区画「受入基準」を入れるとき（criteria が非 nil）は、タスクごとに、受け持つ識別のうちその区画にあるものの件数を足す。
func formatDoneTasksSection(done []Task, criteria *planAcceptanceCriteria) string {
	if len(done) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("統合先へ入った済みのタスク。やり直さず、新しい計画には入れない（足りない分のタスクだけを出す）。新しい計画の統合先を使うかは、真にする。\n")
	for i, t := range done {
		fmt.Fprintf(&b, "\n%d. %s\n   完了条件: %s", i+1, oneLine(t.Title), oneLine(t.DoneCriteria))
		if criteria != nil {
			fmt.Fprintf(&b, "\n   受け持ち済みの受入基準: %d 件", countListedCriteria(*criteria, t.Covers))
		}
	}
	return b.String()
}

// countListedCriteria は一覧 list の基準のうち、受け持ち covers にあるものの件数を返す。
func countListedCriteria(list planAcceptanceCriteria, covers []string) int {
	own := make(map[string]bool, len(covers))
	for _, id := range covers {
		own[id] = true
	}
	n := 0
	for _, c := range list.Items {
		if own[c.ID] {
			n++
		}
	}
	return n
}

// formatReplanSection は J2 の入力の区画「計画の作り直し」の本文。
func formatReplanSection(n *replanNote) string {
	var b strings.Builder
	b.WriteString("人間が保留への回答で、範囲・方針・達成条件が変わると印を付けた。この課題の計画を、回答に合わせて作り直す。\n")
	b.WriteString("回答は人間の決定であり、前の計画と食い違う点は回答に従う。前の計画の作業はすでに一部または全部が行われている（成果物は引き継がれ、新しい計画の達成条件に合わせて直される）。\n\n")
	b.WriteString("保留の問い:\n" + n.Question + "\n\n")
	b.WriteString("回答:\n" + n.Answer + "\n")
	if n.PlanBody != "" {
		fmt.Fprintf(&b, "\n前の計画（版 %d）の本文:\n%s\n", n.PlanVersion, n.PlanBody)
		fmt.Fprintf(&b, "\n前の計画の版までに使った費用（新しい計画の枠から引かれる積み上げの額）: 実装枠 %s USD・レビュー対応枠 %s USD\n",
			formatUSDAmount(microsToUSD(n.Spent.Impl)), formatUSDAmount(microsToUSD(n.Spent.Review)))
		b.WriteString("使った費用は計画の版をまたいで積み上がる。タスクが 1 個の計画では、実装枠・レビュー対応枠をそれぞれの使った額を含む上限として書く。\n")
		b.WriteString("統合先を使う課題（タスクが 2 個以上）では、使った費用の合計は課題の見込みに含める。タスクごとの枠には、そのタスクで使う分だけを書き、使った費用の合計を各枠へ重ねて入れない。\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// previousDeliverable は前の計画の成果物（接続先の成果物。種類の値〔run_artifact.kind〕と参照の組）。
type previousDeliverable struct {
	Items []deliverableItem
}

// deliverableItem は成果物 1 件（Kind は成果物の種類の値そのまま）。
type deliverableItem struct {
	Kind string
	Ref  string
}

func (d *previousDeliverable) empty() bool { return len(d.Items) == 0 }

// loadPreviousDeliverable は、課題に印の付いた回答があり、いまの計画の版（planVersion）の委譲の run がまだ
// 無いとき、それより前の版の委譲の run の成果物（変更の提案・作業ブランチ）を返す。該当しなければ nil。
func loadPreviousDeliverable(ctx context.Context, tx *sql.Tx, challengeID, planVersion int64) (*previousDeliverable, error) {
	note, err := loadReplanNote(ctx, tx, challengeID)
	if err != nil {
		return nil, err
	}
	if note == nil {
		// 回答の印が無くても、仮決めの直しで分類済へ戻した課題は、回答の後と同じく前の計画の成果物を引き継ぐ。
		if ok, err := hasProvisionalReplanCorrection(ctx, tx, challengeID); err != nil || !ok {
			return nil, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM run WHERE challenge_id = ? AND kind IN ('delegate', 'contract') AND operation_id IS NULL AND plan_version = ?`,
		challengeID, planVersion).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT a.kind, a.ref FROM run_artifact a JOIN run r ON r.id = a.run_id
		 WHERE r.challenge_id = ? AND r.kind IN ('delegate', 'contract') AND r.operation_id IS NULL AND r.plan_version < ? AND a.kind IN (?, ?)
		 ORDER BY a.id ASC`, challengeID, planVersion, string(artifactKindPR), string(artifactKindBranch))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	d := &previousDeliverable{}
	seen := map[string]bool{}
	for rows.Next() {
		var kind, ref string
		if err := rows.Scan(&kind, &ref); err != nil {
			return nil, err
		}
		if seen[kind+"\x00"+ref] {
			continue
		}
		seen[kind+"\x00"+ref] = true
		d.Items = append(d.Items, deliverableItem{Kind: kind, Ref: ref})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if d.empty() {
		return nil, nil
	}
	return d, nil
}

// formatPreviousDeliverableSection は J3 の入力の区画「前の計画の成果物」の本文。
func formatPreviousDeliverableSection(d *previousDeliverable) string {
	var b strings.Builder
	b.WriteString("この課題は計画を作り直して承認を受けた。前の計画の作業の成果物が残っている。\n")
	for _, it := range d.Items {
		b.WriteString(it.Kind + ": " + it.Ref + "\n")
	}
	b.WriteString("やること: 新しい計画の達成条件に合わせて、この区画の成果物（同じ変更の提案・同じ作業ブランチ）を直す。新しい変更の提案・新しい作業ブランチを作らない。")
	return b.String()
}
