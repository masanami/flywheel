// このファイルは `flywheel status` の実コマンドが呼ぶ読み取り専用の問い合わせ
// API（GetOverviewFor）を持つ（Issue #14）。区分の判定（どの状態の課題・どの状態の
// 不可逆操作がどの区分に属するか）は core が持ち、internal/cli には持たせない
// （親要件チケット #4 の指示。docs/features/m1-core.md §状況の表示）。
//
// 状態を変えず、作業ログにも書かない（GetChallenge・ListChallenges・
// ListActivities と同じく s.db.Read 経由の読み取りだけで完結する）。

package core

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

// needsHumanStatuses は「人間の操作を待っているもの」に出す課題の状態
// （計画の承認待ち・完了確認待ち・対応待ち）。
var needsHumanStatuses = []Status{
	StatusAwaitingPlanApproval,
	StatusAwaitingCompletionApproval,
	StatusAwaitingHuman,
}

// actionableStatuses は依存の未充足（Overview.UnmetDependencies）を調べる課題の状態
// （未分類・分類済・進行中・検証中。課題の進みの判定が読む）。
var actionableStatuses = []Status{
	StatusUnclassified,
	StatusClassified,
	StatusInProgress,
	StatusVerifying,
}

// Overview は GetOverviewFor の結果（`flywheel status` の3区分）。
type Overview struct {
	FailedIssueClosures []IssueLifecycle
	// CycleWork はサイクルを回すと進むものの数え（呼び出し元が CountCycleWork で入れる。nil は全て 0）。
	CycleWork *CycleWork
	// Ingestable は取り込めるもの（呼び出し元が ResolveIngestable の結果を入れる。nil は読んでいない）。
	Ingestable *Ingestable
	// NeedsHumanChallenges は人の計画の承認待ち・完了確認待ち・回答待ち（id 昇順）。
	// 親や SV の担当でも、P4 以外で期限に達した課題はここに戻す。
	NeedsHumanChallenges []Challenge
	// SupervisorCheckingChallenges は SV 待ちの保留だけが開いている課題と未判断の対象計画のうち、
	// まだ人の待ちに戻していない課題（id 昇順）。
	SupervisorCheckingChallenges []Challenge
	// ProvisionalPending は未確認（pending）の見てほしいもの（review）の SV の仮決めの件数（記録だけのものは数えない。§12）。あなた待ちの数え方には入れない（別の一覧 `provisional list` で読む）。
	ProvisionalPending int
	// OpenHolds は対応待ちの課題の、いま開いている保留（種類を問わない。回答の相手の数え方と同じ）を保留ごとに並べたもの（キーは課題の ID。保留の番号の昇順）。
	// 開いている保留の無い課題は載らない。`status` のテキストの表示と、画面の状況の口（needs_human.holds。オーナー待ちの課題の分だけ）が使う（CLI の --json には出さない）。
	OpenHolds map[string][]OpenHold
	// SpecDrafts は下書きづくりが実行待ち・実行中の、終わっていない課題（課題の番号の昇順）。`status` のテキストの表示だけが使う。
	SpecDrafts []OverviewSpecDraft
	// ParentAgentChallenges は「親のエージェントが動く番」の課題（id 昇順）。状態は対応待ちのままで、
	// いま開いている保留の種類が親が直接行う課題だけ（課題 #452。新しい状態は作らない）。
	ParentAgentChallenges []Challenge
	// OperationQuestions は、承認済みの反映の操作に付いた、オーナーの回答を待っている問い（上げる依頼が検査の失敗の待ちに居る。問いの番号の昇順。
	// 回答を記録した後・承認が取り消された後・課題が完了から戻された後は載らない。承認の行とは別に出す）。
	OperationQuestions []OperationQuestion
	// NeedsHumanOperations は未承認（pending）の不可逆操作（id 昇順）。
	NeedsHumanOperations []IrreversibleOperation
	// ApprovedOperations は承認済み（approved）の不可逆操作（id 昇順）。
	ApprovedOperations []IrreversibleOperation
	// Discrepancies は食い違いのある課題（id 昇順。docs/features/
	// m2-github-issue-ingest.md §食い違いの表示）。種類は DiscrepancyKind の
	// 閉集合（#58 の 3 種類に、#72 が upstream_commented・upstream_updated を
	// 足した）。
	Discrepancies []Discrepancy
	// NeedsHumanTriage は §J1「判定が not_mine で自動の対象から外れている
	// 課題は、status の needs_human.triage に、理由と run の ID つきで出る」
	// の一覧（challenge_id 昇順。#84）。無ければ空スライス（AC「triage の
	// 無いワークスペースでは [] である」）。
	NeedsHumanTriage []TriageItem
	// NeedsHumanSlots は needs_attention のスロット（slot の id 昇順。
	// docs/features/m3-invoker-delegation.md §IF / API の
	// status.needs_human.slots。S2）。無ければ空スライス。
	NeedsHumanSlots []SlotAttention
	// NeedsHumanBudgetExhausted は実装枠の残りが 1 USD 未満の進行中の課題（challenge_id 昇順。
	// status.needs_human.budget_exhausted。S2）。無ければ空スライス。
	NeedsHumanBudgetExhausted []BudgetExhausted
	// NeedsHumanHaltedCycles は最新のサイクルの停止を最大 1 件返す。次のサイクルが始まったら外れる。
	// 費用の上限・進まなくなった・エラーは即時、利用の上限・中断は終了からしきい値に達したときに上げる。
	NeedsHumanHaltedCycles []HaltedCycle
	// NeedsHumanStuck は長引いた検証（課題 ID 順）、本番反映のチェック待ち（操作 ID 順）、
	// 未完了の課題を含む依存の循環（輪の先頭の課題 ID 順）。
	NeedsHumanStuck []Stuck
	// WaitingExternal は CI の完了を待っている検証中の課題（status.waiting_external.challenges。S2）。
	// GetOverviewFor は GitHub を呼ばないため空のまま返し、呼び出し元が ListWaitingExternal の結果を
	// 入れる。
	WaitingExternal []WaitingExternal
	// BinaryCommit は動いているバイナリのコミットの表示（VersionInfo.CommitLabel。Issue #593）。GetOverviewFor は
	// 空のまま返し、呼び出し元（status の CLI・API）が埋める。空なら表示は UnknownBuildValue。
	BinaryCommit string
	// UnmetDependencies は actionableStatuses の課題 ID ごとの、満たされていない依存先（S2。依存先の ID の昇順）。
	// 満たされていない依存先が無い課題はキーを持たない。
	UnmetDependencies map[string][]DependencyView
	// Waiting は横断の待ち（NeedsHuman*・Discrepancies）の各行の、待ち始めた時刻と停滞中か（GetOverviewFor が組み立てる）。
	Waiting OverviewWaiting
	// Sources は NeedsHumanChallenges の課題の ID ごとの出どころ（導出。ストアには持たない）。
	Sources map[string]ChallengeSource
	// Proposals は NeedsHumanChallenges のうち、計画の承認待ちの提案の課題の ID。
	Proposals map[string]bool
	// Impacts は NeedsHumanChallenges のうち、承認したときの影響を導ける課題の影響（導けない課題は載らない）。
	Impacts map[string]ChallengeImpact
	// IssueNumbers は NeedsHumanChallenges の課題の、取り込み元の Issue の番号（結び付きの無い課題は載らない）。
	IssueNumbers map[string]int
	// Cycle は課題の区分（Progress）の導出に要るサイクルの状況（GetOverviewFor が読む。nil は読んでいない）。CLI の --json には出さない。
	Cycle *OverviewCycle
}

// DiscrepancyKind は Discrepancy.Kinds の値（docs/features/
// m2-github-issue-ingest.md §食い違いの表示・§IF / API「`status` と `show` の
// 拡張」の閉集合の部分集合。列挙の順で並べる）。
type DiscrepancyKind string

// DiscrepancyKind の値（仕様の閉集合の順。upstream_commented・upstream_updated
// は 2026-09-26 にオーナー QH10 で足した＝§上流の更新の観測と既読）。
const (
	DiscrepancyKindUpstreamClosed    DiscrepancyKind = "upstream_closed"
	DiscrepancyKindUpstreamMissing   DiscrepancyKind = "upstream_missing"
	DiscrepancyKindOutOfPolicy       DiscrepancyKind = "out_of_policy"
	DiscrepancyKindUpstreamCommented DiscrepancyKind = "upstream_commented"
	// DiscrepancyKindUpstreamUpdated は、更新日時だけが既読の時点と違うこと（コメント数・題名・本文は同じ）。
	// 通知であり、要件の食い違いではない。
	DiscrepancyKindUpstreamUpdated DiscrepancyKind = "upstream_updated"
	// DiscrepancyKindUpstreamContentChanged は、題名または本文が既読の時点から変わったこと。
	DiscrepancyKindUpstreamContentChanged DiscrepancyKind = "upstream_content_changed"
	// DiscrepancyKindMergedUnapproved は、直前の試行の結果が merged_unapproved の
	// release がある（承認なしの本番反映。M3 の検出と同じ事象）。
	DiscrepancyKindMergedUnapproved DiscrepancyKind = "merged_unapproved"
	// DiscrepancyKindDependencyCycle は、ストアの依存の循環に含まれる課題（S2）。
	DiscrepancyKindDependencyCycle DiscrepancyKind = "dependency_cycle"
	// DiscrepancyKindSourceChildClosed は、未着手のタスクが対応する取り込み元の子が上流で閉じたこと（そのタスクは起動しない。#800）。
	// 要素は TaskID・SourceKey を持つ。自動で取りやめにせず、取りやめるか続けるかはオーナーが決める。
	DiscrepancyKindSourceChildClosed DiscrepancyKind = "source_child_closed"
	// DiscrepancyKindSourceChildMissing は、タスクが対応する取り込み元の子が上流で無くなった（または子の記録が無い）こと（#800）。
	DiscrepancyKindSourceChildMissing DiscrepancyKind = "source_child_missing"
)

// discrepancyKindValues は DiscrepancyKind の閉集合（仕様の列挙の順）。
var discrepancyKindValues = []DiscrepancyKind{
	DiscrepancyKindUpstreamClosed,
	DiscrepancyKindUpstreamMissing,
	DiscrepancyKindOutOfPolicy,
	DiscrepancyKindUpstreamCommented,
	DiscrepancyKindUpstreamUpdated,
	DiscrepancyKindUpstreamContentChanged,
	DiscrepancyKindMergedUnapproved,
	DiscrepancyKindDependencyCycle,
	DiscrepancyKindSourceChildClosed,
	DiscrepancyKindSourceChildMissing,
}

// DiscrepancyKindValues は DiscrepancyKind の閉集合の写しを返す（CLI のテストが
// 仕様の列挙と双方向に照合するため。IngestOutcomeValues と同じ形）。
func DiscrepancyKindValues() []DiscrepancyKind {
	return append([]DiscrepancyKind(nil), discrepancyKindValues...)
}

// Discrepancy は食い違いのある課題 1 件（challenge_id・その種類）。
type Discrepancy struct {
	ChallengeID string
	Kinds       []DiscrepancyKind
	// OperationID は merged_unapproved の release の ID（"OP-<n>"）。上流の食い違いだけの
	// 要素では空。
	OperationID string
	// ChallengeIDs は dependency_cycle の輪の課題の ID（昇順）。それ以外の要素では空。
	ChallengeIDs []string
	// TaskID は source_child_closed・source_child_missing の、起動しないタスクの ID（"T-<n>"）。それ以外の要素では空。
	TaskID string
	// SourceKey は TaskID のタスクが対応する取り込み元の子の識別（external_key）。それ以外の要素では空。
	SourceKey string
	// readBaselineUnknown は、更新日時だけの変化（upstream_updated）を出した要素のうち、既読の題名・本文のハッシュが
	// 無く（移行前からの対応）、題名・本文が変わったかを判別できないもの。NotificationOnly を偽にする（判断待ちに残す）。
	readBaselineUnknown bool
}

// listChallengesInStatuses は statuses のいずれかに一致する課題を id 昇順で返す
// （ListChallenges と異なり、複数状態の OR 条件を1クエリで扱う）。
func listChallengesInStatuses(ctx context.Context, tx *sql.Tx, statuses []Status) ([]Challenge, error) {
	placeholders := make([]string, len(statuses))
	args := make([]any, len(statuses))
	for i, st := range statuses {
		placeholders[i] = "?"
		args[i] = string(st)
	}
	query := challengeSelectColumns + " WHERE status IN (" + strings.Join(placeholders, ",") + ") ORDER BY id ASC"

	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := make([]Challenge, 0)
	for rows.Next() {
		c, err := scanChallengeRow(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *c)
	}
	return result, rows.Err()
}

// listOperationsInState は state に一致する不可逆操作を、課題をまたいで id 昇順で
// 返す（loadOperations は1課題に従属する一覧を返すのに対し、こちらはストア全体を
// 対象にする）。行の変換は challenge.go の operationSelectColumns・scanOperationRow を
// 共有する。
func listOperationsInState(ctx context.Context, tx *sql.Tx, state OperationState) ([]IrreversibleOperation, error) {
	rows, err := tx.QueryContext(ctx, operationSelectColumns+` WHERE state = ? ORDER BY id ASC`, string(state))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := make([]IrreversibleOperation, 0)
	for rows.Next() {
		op, err := scanOperationRow(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *op)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := fillOperationExecutionInfo(ctx, tx, result); err != nil {
		return nil, err
	}
	return result, nil
}

// unreadKinds は観測値と読んだ時点の値から未読の更新の種類を導く
// （§上流の更新の観測と既読「未読の更新は、記録から導き、別に保存しない」）。
// ingest の結果（IngestItemResult.Unread）と status の discrepancyKinds が
// 同じ判定を共有する（§IF / API「`unread` は…`status` の `kinds` と同じ判定」）。
//
//   - upstream_commented: 観測値のコメント数が読んだ時点のコメント数より大きい
//     （`>`。コメントの削除による件数の減少では出さない）
//   - upstream_content_changed: 題名＋本文のハッシュが、読んだ時点のハッシュと違う。どちらかが
//     未観測（""）のときは出さない（観測が済むまで、変化として扱わない）
//   - upstream_updated: 観測値の更新日時が読んだ時点の更新日時と違う（`!=`。前後は比べない）
//     うえで、上の 2 つが無いとき（更新日時だけの変化）。どちらも "" なら「まだ観測していない」
//     ことを表し、0003 の前に作られた対応が初めて観測値を得るまでは差が生じない
//     （§クリティカル設計決定 1）
func unreadKinds(commentsCount, readCommentsCount int, upstreamUpdatedAt, readUpstreamUpdatedAt, contentFP, readContentFP string) []DiscrepancyKind {
	var kinds []DiscrepancyKind
	if commentsCount > readCommentsCount {
		kinds = append(kinds, DiscrepancyKindUpstreamCommented)
	}
	if contentFP != "" && readContentFP != "" && contentFP != readContentFP {
		kinds = append(kinds, DiscrepancyKindUpstreamContentChanged)
	}
	if len(kinds) == 0 && upstreamUpdatedAt != readUpstreamUpdatedAt {
		kinds = append(kinds, DiscrepancyKindUpstreamUpdated)
	}
	return kinds
}

// discrepancyKinds は、対応 1 件の上流の状態・ポリシーの状態・観測値と読んだ
// 時点の値から食い違いの種類を導く（§食い違いの表示「食い違いは記録から導き、
// 別に保存しない」）。
func discrepancyKinds(upstream upstreamState, policy policyState, commentsCount, readCommentsCount int, upstreamUpdatedAt, readUpstreamUpdatedAt, contentFP, readContentFP string) []DiscrepancyKind {
	var kinds []DiscrepancyKind
	if upstream == upstreamStateClosed {
		kinds = append(kinds, DiscrepancyKindUpstreamClosed)
	}
	if upstream == upstreamStateMissing {
		kinds = append(kinds, DiscrepancyKindUpstreamMissing)
	}
	if policy == policyStateOutOfPolicy {
		kinds = append(kinds, DiscrepancyKindOutOfPolicy)
	}
	kinds = append(kinds, unreadKinds(commentsCount, readCommentsCount, upstreamUpdatedAt, readUpstreamUpdatedAt, contentFP, readContentFP)...)
	return kinds
}

// listDiscrepancies は完了していない課題のうち、対応がある（source_binding を
// 持つ）ものを challenge.id 昇順に読み、discrepancyKinds が非空を返すものだけを
// Discrepancy として返す（§食い違いの表示）。対応の無い課題（`create` で作った
// 課題）は source_binding が無いので対象にならない。
func listDiscrepancies(ctx context.Context, tx *sql.Tx) ([]Discrepancy, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT c.id, c.status, sb.upstream_state, sb.policy_state,
		       sb.comments_count, sb.upstream_updated_at, sb.read_comments_count, sb.read_upstream_updated_at,
		       sb.content_fingerprint, sb.read_content_fingerprint
		FROM source_binding sb
		JOIN challenge c ON c.id = sb.challenge_id
		ORDER BY c.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := make([]Discrepancy, 0)
	for rows.Next() {
		var id int64
		var status, upstream, policy string
		var commentsCount, readCommentsCount int
		var upstreamUpdatedAt, readUpstreamUpdatedAt, contentFP, readContentFP sql.NullString
		if err := rows.Scan(&id, &status, &upstream, &policy, &commentsCount, &upstreamUpdatedAt, &readCommentsCount, &readUpstreamUpdatedAt, &contentFP, &readContentFP); err != nil {
			return nil, err
		}
		if IsTerminal(Table, StatusVocabulary, Status(status)) {
			continue
		}
		kinds := discrepancyKinds(upstreamState(upstream), policyState(policy), commentsCount, readCommentsCount, upstreamUpdatedAt.String, readUpstreamUpdatedAt.String, contentFP.String, readContentFP.String)
		if len(kinds) == 0 {
			continue
		}
		result = append(result, Discrepancy{
			ChallengeID:         formatChallengeID(id),
			Kinds:               kinds,
			readBaselineUnknown: readContentFP.String == "" && slices.Contains(kinds, DiscrepancyKindUpstreamUpdated),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result, err = addMergedUnapproved(ctx, tx, result)
	if err != nil {
		return nil, err
	}
	if result, err = addDependencyCycles(ctx, tx, result); err != nil {
		return nil, err
	}
	return addSourceChildDiscrepancies(ctx, tx, result)
}

// addSourceChildDiscrepancies は、完了していない課題の起動できる状態（未着手・作業中）のタスクのうち、対応する取り込み元の子のために
// 起動しないもの（委譲の段と同じ判定 taskUpstreamExclusion）を、タスクごとに 1 要素ずつ足す（#800）。種類は
// source_child_closed・source_child_missing。同じ課題のほかの要素とは合わせない（要素ごとにタスクを持つ）。結果は課題 ID の昇順、
// 同じ課題の中では既存の要素の後にタスク ID の昇順。
func addSourceChildDiscrepancies(ctx context.Context, tx *sql.Tx, result []Discrepancy) ([]Discrepancy, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT c.id, c.status FROM task t JOIN challenge c ON c.id = t.challenge_id
		WHERE COALESCE(t.source_key, '') <> '' AND t.status IN (?, ?) AND t.taken_over_at IS NULL
		ORDER BY c.id ASC`, string(TaskStatusPending), string(TaskStatusInProgress))
	if err != nil {
		return nil, err
	}
	var cids []int64
	for rows.Next() {
		var cid int64
		var status string
		if err := rows.Scan(&cid, &status); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if !IsTerminal(Table, StatusVocabulary, Status(status)) {
			cids = append(cids, cid)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if len(cids) == 0 {
		return result, nil
	}
	for _, cid := range cids {
		tasks, err := listTasks(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		challengeID := formatChallengeID(cid)
		for i := range tasks {
			t := &tasks[i]
			if t.SourceKey == "" || t.TakenOver || !isLaunchableTaskStatus(t.Status) {
				continue
			}
			ns, err := taskUpstreamExclusion(ctx, tx, challengeID, cid, t)
			if err != nil {
				return nil, err
			}
			if ns == nil {
				continue
			}
			kind := DiscrepancyKindSourceChildMissing
			if ns.Reason == NotStartedUpstreamClosed {
				kind = DiscrepancyKindSourceChildClosed
			}
			result = append(result, Discrepancy{ChallengeID: challengeID, Kinds: []DiscrepancyKind{kind}, TaskID: t.ID, SourceKey: t.SourceKey})
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, _ := parseChallengeID(result[i].ChallengeID)
		b, _ := parseChallengeID(result[j].ChallengeID)
		return a < b
	})
	return result, nil
}

// addDependencyCycles は循環に含まれる課題を食い違いに足す。課題に既に要素があれば、その先頭の要素の
// kinds の末尾に dependency_cycle を足して ChallengeIDs を持たせ、無ければ新しい要素を足す。
// 課題が完了していても出す。結果は課題 ID の昇順。
func addDependencyCycles(ctx context.Context, tx *sql.Tx, result []Discrepancy) ([]Discrepancy, error) {
	cycles, err := dependencyCycleDiscrepancies(ctx, tx)
	if err != nil {
		return nil, err
	}
	if len(cycles) == 0 {
		return result, nil
	}
	for _, c := range cycles {
		merged := false
		for i := range result {
			if result[i].ChallengeID == c.ChallengeID {
				result[i].Kinds = append(result[i].Kinds, DiscrepancyKindDependencyCycle)
				result[i].ChallengeIDs = c.ChallengeIDs
				merged = true
				break
			}
		}
		if !merged {
			result = append(result, c)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, _ := parseChallengeID(result[i].ChallengeID)
		b, _ := parseChallengeID(result[j].ChallengeID)
		return a < b
	})
	return result, nil
}

// addMergedUnapproved は、直前の試行（operation_execution で id が最大の行）の結果が
// merged_unapproved で、取り消されて pending に戻っている release を食い違いに足す。
// 課題に上流の食い違いの要素があれば、その kinds の末尾に足して operation_id を持たせる。
// 同じ課題に該当する release がほかにもあれば、その分は kinds が merged_unapproved だけの
// 要素を足す。課題が完了していても出す（承認なしの反映は完了後も人が見る）。結果は課題 ID
// の昇順、同じ課題の中では操作 ID の昇順。
func addMergedUnapproved(ctx context.Context, tx *sql.Tx, result []Discrepancy) ([]Discrepancy, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT o.challenge_id, o.id FROM operation o
		WHERE o.kind = ? AND o.state = ?
		  AND (SELECT e.result FROM operation_execution e WHERE e.operation_id = o.id ORDER BY e.id DESC LIMIT 1) = ?
		ORDER BY o.challenge_id ASC, o.id ASC`,
		string(OperationKindRelease), string(OperationStatePending), string(ExecutionResultMergedUnapproved))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid, oid int64
		if err := rows.Scan(&cid, &oid); err != nil {
			return nil, err
		}
		cidStr, opStr := formatChallengeID(cid), formatOperationID(oid)
		merged := false
		for i := range result {
			if result[i].ChallengeID == cidStr && result[i].OperationID == "" {
				result[i].Kinds = append(result[i].Kinds, DiscrepancyKindMergedUnapproved)
				result[i].OperationID = opStr
				merged = true
				break
			}
		}
		if !merged {
			result = append(result, Discrepancy{ChallengeID: cidStr, Kinds: []DiscrepancyKind{DiscrepancyKindMergedUnapproved}, OperationID: opStr})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, _ := parseChallengeID(result[i].ChallengeID)
		b, _ := parseChallengeID(result[j].ChallengeID)
		return a < b
	})
	return result, nil
}

// listUnmetDependencies は課題ごとに、依存の評価（#325）で満たされていない依存先を返す。
func listUnmetDependencies(ctx context.Context, tx *sql.Tx, challenges []Challenge) (map[string][]DependencyView, error) {
	out := map[string][]DependencyView{}
	if len(challenges) == 0 {
		return out, nil
	}
	eval, err := evaluateDependencies(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, c := range challenges {
		cid, ok := parseChallengeID(c.ID)
		if !ok {
			continue
		}
		views, err := dependencyViews(ctx, tx, eval, cid)
		if err != nil {
			return nil, err
		}
		for _, v := range views {
			if !v.Satisfied {
				out[c.ID] = append(out[c.ID], v)
			}
		}
	}
	return out, nil
}

// GetOverviewFor は `flywheel status` の本体。課題を「人間の操作を待っているもの」
// （計画の承認待ち・完了確認待ち・対応待ち）と「システムが次に進められるもの」
// （未分類・分類済・進行中・検証中）に、不可逆操作を「未承認（pending）」と
// 「承認済み（approved）」に分ける。完了（done）の課題と差し戻し済み（rejected）の
// 不可逆操作はどちらの結果にも含めない（docs/features/m1-core.md §状況の表示）。
//
// 読み取り専用: 状態・版・作業ログを一切変えない（s.db.Read を使い、mutate は
// 呼ばない）。agent は計画の枠の額を引く宣言（サイズの既定。nil 可）。agent が nil のときの
// needs_human.budget_exhausted は、計画の出力が枠の額を明記する課題だけを判定できる。
func (s *Store) GetOverviewFor(ctx context.Context, agent *AgentDeclaration) (*Overview, error) {
	var result *Overview
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		if result, err = overviewTx(ctx, tx, agent, s.currentTime(), defaultWaitingThresholds()); err != nil {
			return err
		}
		result.Cycle, err = s.readOverviewCycle(ctx, tx, agent)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return result, nil
}

// waitingThresholds は時間の経過で人の一覧へ上げるまでの長さ。停滞中の印（StalledAfter）とは別に判定する。
type waitingThresholds struct {
	supervisor    time.Duration // SV 待ちの保留と未判断の計画
	parentHold    time.Duration
	verifying     time.Duration
	releaseChecks time.Duration
	haltedCycle   time.Duration // 利用の上限と中断
}

// 読み取りごとに値で渡し、道ごとの変更がほかの読み取りに影響しないようにする。
func defaultWaitingThresholds() waitingThresholds {
	return waitingThresholds{
		supervisor:    2 * time.Hour,
		parentHold:    2 * time.Hour,
		verifying:     2 * time.Hour,
		releaseChecks: 2 * time.Hour,
		haltedCycle:   2 * time.Hour,
	}
}

// overviewTx は GetOverviewFor の読み取り（読み取りのトランザクションの中で呼ぶ）。
func overviewTx(ctx context.Context, tx *sql.Tx, agent *AgentDeclaration, now time.Time, thresholds waitingThresholds) (*Overview, error) {
	result := Overview{WaitingExternal: []WaitingExternal{}}
	var issueErr error
	result.FailedIssueClosures, issueErr = failedIssueClosures(ctx, tx)
	if issueErr != nil {
		return nil, issueErr
	}
	humanChallenges, err := listChallengesInStatuses(ctx, tx, needsHumanStatuses)
	if err != nil {
		return nil, err
	}
	openHolds, err := listOpenHolds(ctx, tx)
	if err != nil {
		return nil, err
	}
	result.OpenHolds = openHolds
	plans, err := listPlanApprovalCheckingIDs(ctx, tx, agent)
	if err != nil {
		return nil, err
	}
	result.NeedsHumanChallenges = make([]Challenge, 0, len(humanChallenges))
	result.SupervisorCheckingChallenges = make([]Challenge, 0)
	result.ParentAgentChallenges = make([]Challenge, 0)
	agentSince := map[string]*time.Time{}
	for _, c := range humanChallenges {
		since, parent := holdWaitingSince(openHolds[c.ID], supervisorEnabled(agent))
		if plans[c.ID] {
			since, err = challengeWaitingSince(ctx, tx, c)
			if err != nil {
				return nil, err
			}
		}
		if since != nil {
			limit := thresholds.supervisor
			if parent {
				limit = thresholds.parentHold
			}
			if priorityStopsAuto(c.Priority) || now.Sub(*since) < limit {
				if parent {
					result.ParentAgentChallenges = append(result.ParentAgentChallenges, c)
				} else {
					result.SupervisorCheckingChallenges = append(result.SupervisorCheckingChallenges, c)
				}
				continue
			}
			agentSince[c.ID] = since
		}
		result.NeedsHumanChallenges = append(result.NeedsHumanChallenges, c)
	}

	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM provisional_decision p WHERE `+reviewPendingCondition).Scan(&result.ProvisionalPending); err != nil {
		return nil, err
	}

	if result.Sources, err = loadChallengeSources(ctx, tx, result.NeedsHumanChallenges); err != nil {
		return nil, err
	}
	if result.Proposals, err = loadProposalMarks(ctx, tx, result.NeedsHumanChallenges); err != nil {
		return nil, err
	}
	if result.Impacts, err = loadChallengeImpacts(ctx, tx, result.NeedsHumanChallenges, agent); err != nil {
		return nil, err
	}
	issues, err := loadIssueNumbers(ctx, tx)
	if err != nil {
		return nil, err
	}
	result.IssueNumbers = map[string]int{}
	for _, c := range result.NeedsHumanChallenges {
		if n, ok := issues[c.ID]; ok {
			result.IssueNumbers[c.ID] = n
		}
	}

	result.SpecDrafts, err = listOverviewSpecDrafts(ctx, tx)
	if err != nil {
		return nil, err
	}

	actionable, err := listChallengesInStatuses(ctx, tx, actionableStatuses)
	if err != nil {
		return nil, err
	}

	unmet, err := listUnmetDependencies(ctx, tx, actionable)
	if err != nil {
		return nil, err
	}
	result.UnmetDependencies = unmet

	pendingOps, err := listOperationsInState(ctx, tx, OperationStatePending)
	if err != nil {
		return nil, err
	}
	result.NeedsHumanOperations = pendingOps

	if result.OperationQuestions, err = listWaitingOperationQuestions(ctx, tx); err != nil {
		return nil, err
	}

	approvedOps, err := listOperationsInState(ctx, tx, OperationStateApproved)
	if err != nil {
		return nil, err
	}
	result.ApprovedOperations = approvedOps

	result.NeedsHumanStuck, err = listStuck(ctx, tx, actionable, approvedOps, now, thresholds)
	if err != nil {
		return nil, err
	}

	discrepancies, err := listDiscrepancies(ctx, tx)
	if err != nil {
		return nil, err
	}
	result.Discrepancies = discrepancies
	result.NeedsHumanStuck = append(result.NeedsHumanStuck, stuckDependencyCycles(discrepancies, actionable, humanChallenges)...)

	triage, err := listJ1Triage(ctx, tx)
	if err != nil {
		return nil, err
	}
	result.NeedsHumanTriage = triage

	slots, err := listSlotsNeedingAttention(ctx, tx)
	if err != nil {
		return nil, err
	}
	result.NeedsHumanSlots = slots

	exhausted, err := listBudgetExhausted(ctx, tx, agent)
	if err != nil {
		return nil, err
	}
	result.NeedsHumanBudgetExhausted = exhausted

	if result.NeedsHumanHaltedCycles, err = listHaltedCycles(ctx, tx, now, thresholds); err != nil {
		return nil, err
	}

	if result.Waiting, err = buildOverviewWaiting(ctx, tx, &result, now, agentSince); err != nil {
		return nil, err
	}
	return &result, nil
}

// OpenHold は対応待ちの課題のいま開いている保留 1 件（`status` の表示用）。TaskTitle は保留が結び付くタスクの題名（結び付かなければ空）。
// Options は保留の選択肢（無ければ nil）。
type OpenHold struct {
	// 振り分け用。画面の応答には含めない。
	kind     HoldKind
	scope    HoldScope
	pending  bool
	raisedAt time.Time

	HoldID    string
	TaskTitle string
	// Question は保留の問いの文の全体。
	Question string
	Options  []HoldOption
	// Check・OptionButtons は、画面のボタンで答えるための値（Hold の同名の欄と同じ）。
	Check         string
	OptionButtons []bool
}

// listOpenHolds は対応待ちの課題の、いま開いている保留（種類を問わない）を、課題の ID ごとに保留の番号の昇順で返す。
func listOpenHolds(ctx context.Context, tx *sql.Tx) (map[string][]OpenHold, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT h.challenge_id, h.id, h.options, COALESCE(t.title, ''), h.question, h.option_required, h.reason, h.stop_kind,
 h.kind, COALESCE(h.scope,''), COALESCE(h.supervisor_state,'') = ?, h.raised_at, s.hold_reason, s.questions
		 FROM hold h JOIN challenge c ON c.id = h.challenge_id LEFT JOIN task t ON t.id = h.task_id LEFT JOIN spec_draft s ON s.hold_id = h.id
		 WHERE c.status = ? AND h.answer IS NULL AND h.closed_at IS NULL 
		 ORDER BY h.id ASC`, string(SupervisorStatePending), string(StatusAwaitingHuman))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]OpenHold{}
	for rows.Next() {
		var (
			cid, hid         int64
			raw              sql.NullString
			question, raised string
			optReq           int
			reason           sql.NullString
			stopKind         sql.NullString
			draftReason      sql.NullString
			draftQs          sql.NullString
			h                OpenHold
		)
		if err := rows.Scan(&cid, &hid, &raw, &h.TaskTitle, &question, &optReq, &reason, &stopKind, &h.kind, &h.scope, &h.pending, &raised, &draftReason, &draftQs); err != nil {
			return nil, err
		}
		h.raisedAt, err = parseTimestamp(raised)
		if err != nil {
			return nil, err
		}
		h.HoldID = formatHoldID(hid)
		h.Question = question
		if raw.Valid {
			opts, err := parseHoldOptions(&raw.String)
			if err != nil {
				return nil, err
			}
			if len(opts) > 0 {
				h.Options = opts
			}
		}
		specQs, err := specQuestionsForCheck(draftReason, draftQs, h.Options)
		if err != nil {
			return nil, err
		}
		h.Check = holdCheckValueWithQuestions(question, h.Options, optReq == 1, specQs)
		h.OptionButtons = holdOptionButtons(holdButtonReason(reason.String, stopKind.String), h.Options)
		key := formatChallengeID(cid)
		out[key] = append(out[key], h)
	}
	return out, rows.Err()
}

// holdWaitingSince は ID 昇順の未回答・未閉鎖の保留から、親または SV の待ちの起点を返す。
// 親は最新の課題単位の保留で判定する。SV は全件 pending のときだけ最古の時刻を使う。
func holdWaitingSince(holds []OpenHold, supervisor bool) (since *time.Time, parent bool) {
	for i := len(holds) - 1; i >= 0; i-- {
		h := &holds[i]
		if h.scope == HoldScopeTask {
			continue
		}
		if h.kind == HoldKindParentDirect {
			return &h.raisedAt, true
		}
		break
	}
	if !supervisor {
		return nil, false
	}
	for i := range holds {
		h := &holds[i]
		if !h.pending {
			return nil, false
		}
		if since == nil || h.raisedAt.Before(*since) {
			since = &h.raisedAt
		}
	}
	return since, false
}

// listPlanApprovalCheckingIDs は、SV がまだ判断していない、計画の承認待ちの課題の ID を返す（supervisor_checking に分ける分）。
// モードが任せる・宣言の auto_cycle が真・承認を待つ版が SV の出番の対象の条件を満たし、その版の plan_approval の対処の記録が無い間だけ。
// 対象の条件は loadUnjudgedPlanApprovalTarget（T2 の出番の選び方と共有）で判定する。auto_cycle が偽なら、SV が呼ばれる段が回らないので空。
// 上げた（escalate）・判断できなかった（failed。費用の上限・枠超過・利用上限・失敗）記録がある版は含めず、needs_human に残る。
func listPlanApprovalCheckingIDs(ctx context.Context, tx *sql.Tx, agent *AgentDeclaration) (map[string]bool, error) {
	out := map[string]bool{}
	if agent == nil || agent.Mode() != AutonomyDelegated || !agent.AutoCycle {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM challenge WHERE status = ? ORDER BY id ASC`, string(StatusAwaitingPlanApproval))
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
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for _, id := range ids {
		t, err := loadUnjudgedPlanApprovalTarget(ctx, tx, id, agent)
		if err != nil {
			return nil, err
		}
		if t != nil {
			out[formatChallengeID(id)] = true
		}
	}
	return out, nil
}

// OverviewSpecDraft は下書きづくりが実行待ち・実行中の課題 1 件（`status` の表示用）。
type OverviewSpecDraft struct {
	ChallengeID string
	Title       string
	State       SpecDraftState
	// EndRecorded は、実行の終わり（成功・失敗・取り消し）を記録済みで、終わった後の処理（取り込み）を待っているか。
	EndRecorded bool
	// Deferred は、課題が分類済でないため、分類済へ戻るまで進まないか。
	Deferred bool
}

// listOverviewSpecDrafts は下書きづくりの記録が実行待ちか実行中の、終わっていない（完了・取り下げでない）課題を返す。
func listOverviewSpecDrafts(ctx context.Context, tx *sql.Tx) ([]OverviewSpecDraft, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT c.id, c.title, s.state, c.status,
		   EXISTS (SELECT 1 FROM contract_run r WHERE r.challenge_id = c.id AND r.kind = 'spec' AND r.ended_at IS NULL
		     AND r.state IN ('succeeded', 'failed', 'cancelled'))
		 FROM spec_draft s JOIN challenge c ON c.id = s.challenge_id
		 WHERE s.state IN (?, ?) AND c.status NOT IN (?, ?)
		 ORDER BY c.id ASC`, string(SpecDraftStatePending), string(SpecDraftStateRunning), string(StatusDone), string(StatusWithdrawn))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []OverviewSpecDraft
	for rows.Next() {
		var (
			cid                  int64
			title, state, status string
			ended                bool
		)
		if err := rows.Scan(&cid, &title, &state, &status, &ended); err != nil {
			return nil, err
		}
		out = append(out, OverviewSpecDraft{
			ChallengeID: formatChallengeID(cid), Title: title, State: SpecDraftState(state),
			EndRecorded: SpecDraftState(state) == SpecDraftStateRunning && ended,
			Deferred:    Status(status) != StatusClassified,
		})
	}
	return out, rows.Err()
}

// HaltedCycle は、人の一覧に上がる止まったサイクル。
type HaltedCycle struct {
	CycleID   string
	EndReason CycleEndReason
	EndedAt   time.Time
}

// listHaltedCycles は個別の操作の周を除いた最新の 1 件だけを見る。未終了や通常終了でも以前の停止には戻らない。
func listHaltedCycles(ctx context.Context, tx *sql.Tx, now time.Time, thresholds waitingThresholds) ([]HaltedCycle, error) {
	out := []HaltedCycle{}
	var (
		id     int64
		ended  sql.NullString
		reason sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT id, ended_at, end_reason FROM cycle WHERE `+notIndividualOpFilter+` ORDER BY id DESC LIMIT 1`).Scan(&id, &ended, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if !ended.Valid || !reason.Valid {
		return out, nil
	}
	at, err := parseTimestamp(ended.String)
	if err != nil {
		return nil, err
	}
	endReason := CycleEndReason(reason.String)
	switch endReason {
	case CycleEndBudget, CycleEndStalled, CycleEndError:
	// 直ちに上げる。
	case CycleEndRateLimited, CycleEndInterrupted:
		if now.Sub(at) < thresholds.haltedCycle {
			return out, nil
		}
	default:
		return out, nil
	}
	return append(out, HaltedCycle{CycleID: formatCycleID(id), EndReason: endReason, EndedAt: at}), nil
}
