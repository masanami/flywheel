package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// challengeIDPattern は課題 ID の表示形の閉集合（"C-<正の整数>"）。先頭 0 や
// 負・0 は許さない（"C-0"・"C-01" は不一致）。
var challengeIDPattern = regexp.MustCompile(`^C-[1-9][0-9]*$`)

func formatChallengeID(id int64) string { return fmt.Sprintf("C-%d", id) }
func formatOperationID(id int64) string { return fmt.Sprintf("OP-%d", id) }

// parseChallengeID は s を課題の内部整数 ID として解釈する。形式不正
// （閉集合 ^C-[1-9][0-9]*$ に不一致）は ok=false を返す。呼び出し側はこれを
// 「存在しない ID」と同じ扱いにする（ErrNotFound。fail-closed）。
func parseChallengeID(s string) (int64, bool) {
	if !challengeIDPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "C-"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// Challenge は課題（§データモデル challenge）。
type Challenge struct {
	ID           string // "C-<n>"
	Title        string
	Description  string
	DoneCriteria string
	Urgency      *Urgency
	Priority     *Priority
	Status       Status
	Version      int
	Reporter     string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	// SpecPath は仕様の文書の場所（ワークスペースから見た相対のパス。challenge.spec_path）。無ければ nil。
	SpecPath *string
	// SpecBasePath は下書きが丸ごと置き換える元の文書の場所（リポジトリの中の相対のパス。challenge.spec_base_path）。無ければ nil。
	SpecBasePath *string
	// StageFields は「一言で」「位置づけ」と段階の欄（S4。NULL は nil）。
	StageFields
}

// Plan は計画の 1 版（§データモデル task_plan）。
type Plan struct {
	Version   int
	Body      string
	CreatedAt time.Time
	// Spec は J2 の構造化した出力の JSON（task_plan.spec。#85）。人が
	// `plan --file`／`--stdin` で登録した計画は nil。
	Spec *string
}

// Approval は承認・差し戻しの 1 件（§データモデル approval）。#9 は書き込まない
// （読み取りだけ実装する）。
type Approval struct {
	// ID は承認の行の ID（"AP-<n>"）。読み取りの経路（loadApprovals）が埋める。
	ID            string
	Kind          ApprovalKind
	Decision      ApprovalDecision
	OperationID   *string // "OP-<n>"（nil 可）
	TargetVersion int
	// PlanVersion は計画の承認が指す計画の版（task_plan.version）。計画の承認以外・計画の版を
	// 記録しない既存の承認の行は nil。TargetVersion（課題の版）とは別の値。
	PlanVersion  *int
	Actor        string
	Channel      string
	Verification string
	Reason       *string
	DecidedAt    time.Time
	// RelaySession・RelayQuote は方式 relayed の記録の会話の手がかり（M4P24）。
	// relayed 以外は nil。
	RelaySession *string
	RelayQuote   *string
	// RejectedFields は課題の差し戻しでずれた欄（閉集合の順）。指定の無い差し戻しと承認は nil。
	RejectedFields []string
	// MergeInVerifiedHead は release を、検証の head から「既定ブランチを取り込んだだけ」と判定して承認したときの
	// 検証の head（承認の ① で CLI が判定し、② の core が検査した）。それ以外の承認は nil。
	MergeInVerifiedHead *string
	// SupersededAt・SupersededReason は、完了確認が本番反映のやり直しで置き換えられた日時と理由
	// （ReopenReason の値）。有効な承認は nil。SupersededBy は置き換えた次の完了確認の ID（"AP-<n>"）で、
	// 次の完了確認が成立するまで nil。
	SupersededAt     *time.Time
	SupersededReason *string
	SupersededBy     *string
	// WithdrawnReleases・RunningReleases は完了の差し戻し（ExecuteApproval）の結果だけが埋める。
	// 前者は取り消した（closed にした）未実行の release の ID、後者は実行中（試行が終わっていない）のため
	// 取り消さなかった release の ID（マージされうる）。どちらも読み取りの経路では埋めない。
	WithdrawnReleases []string
	RunningReleases   []string
}

// Hold は保留の 1 件（§データモデル hold）。#9 は書き込まない（読み取りだけ実装する）。
type Hold struct {
	// HoldID は保留の表示用の ID（"H-<番号>"。保留の行の番号から作る。閉じた保留・過去の保留も同じ形）。
	HoldID string
	// Scope は保留の止める範囲（hold.scope の値。タスクを止める保留は HoldScopeTask、課題を止める保留は空）。表示の語は ScopeLabel。
	Scope HoldScope
	// Kind は保留の種類（0014。既存の行は human）。
	Kind       HoldKind
	Question   string
	FromStatus Status
	RaisedAt   time.Time
	Answer     *string
	AnsweredAt *time.Time
	AnsweredBy *string
	RunID      *string // 保留の原因の run の ID（"R-<n>"）。無ければ nil
	// TaskID は保留が結び付くタスクの ID（"T-<n>"。0026）。課題の単位の保留と過去の行は nil。
	TaskID *string
	// AnsweredChannel・AnsweredVerification は回答の経路と本人確認の方式。未回答・
	// 記録の無い既存の行は nil。RelaySession・RelayQuote は方式 relayed の回答の
	// 会話の手がかり（M4P24）。relayed 以外は nil。
	AnsweredChannel      *string
	AnsweredVerification *string
	RelaySession         *string
	RelayQuote           *string
	// ClosedAt は保留を閉じた日時（回答なしで閉じた分〔課題の取り下げ・M45H29〕と、課題の完了・取り下げで閉じた回答済みの分）。
	// 閉じていなければ nil。Answer が nil でも ClosedAt が非 nil の保留は、開いている保留ではない。
	ClosedAt *time.Time
	// ClosedReason は保留を閉じた理由（課題の完了・取り下げで閉じた分。無ければ空）。
	ClosedReason string
	// Replan は回答に付いた「範囲が変わる」印（T12）。真なら、その回答は委譲を再開せず、課題を計画の
	// 作り直し（分類済）へ戻した。回答の無い保留・印の無い回答は偽。
	Replan bool
	// Options は保留の選択肢の並び（無ければ nil。0 件以上。識別は保留の中で重ならない）。AnswerOption は回答で選んだ
	// 選択肢の識別（選んでいなければ nil）。OptionRequired は「識別の無い回答を断る」印。
	Options        []HoldOption
	AnswerOption   *string
	OptionRequired bool
	// StopKind は保留を作る呼び出し元が渡した止まり方（渡されなければ空）。SupervisorState はスーパーバイザーの処理の状態
	// （対象にしない保留は空）。SupervisorFindings・SupervisorRecommendation は、オーナーへ上げたときに残した調べたことと推奨（無ければ空）。
	StopKind                 StopKind
	SupervisorState          SupervisorState
	SupervisorFindings       string
	SupervisorRecommendation string
	// Explanation は問いの説明（hold.explanation。問いと同じ書き込みで保存した分だけ。無ければ nil）。
	Explanation *HoldExplanation
	// NoteUndelivered は、回答で選択肢に添えた文が、委譲先のどのステップにも届かなかったこと（選んだ選択肢が添え書きを受け取らない）。
	// 文は作業ログ（entity=hold）に残っている。保存する値ではなく、作業ログから読む。
	NoteUndelivered bool
	// Reissued は、回答の処理（ExecuteAnswer）が回答を成立させず、問いを出し直したことを表す（足す依頼の保留で、計算し直した額が選択肢 add の説明の額と違った）。
	// 真のとき、保留は開いたままで、Question・Options は新しい額に書き換わっている。保存する値ではない。
	Reissued bool
	// Check は保留の照合の値（問いの文と選択肢から作る。保存しない）。OptionButtons は Options と同じ並びの、選択肢ごとの「画面のボタンで選べるか」
	// （保留の理由と選択肢の識別だけで決める）。どちらも読み出した保留にだけ入る。
	Check         string
	OptionButtons []bool
}

// ScopeLabel は止める範囲の表示の語（task か challenge）。
func (h Hold) ScopeLabel() string { return holdScopeLabel(h.Scope) }

// Open は保留がまだ開いている（回答も閉じる操作も無い）かを返す。
func (h Hold) Open() bool { return h.Answer == nil && h.ClosedAt == nil }

// IrreversibleOperation は不可逆操作の 1 件（§データモデル operation。core 内部の
// Operation 型（状態機械の操作トークン。transition.go）と名前が衝突するため
// IrreversibleOperation とする）。#9 は書き込まない（読み取りだけ実装する）。
type IrreversibleOperation struct {
	ID          string // "OP-<n>"
	ChallengeID string // "C-<n>"
	Kind        OperationKind
	Summary     string
	Ref         *string
	State       OperationState
	Version     int
	CreatedAt   time.Time

	// 以下は実行の表示用（docs/features/m4.5-learning-and-self-improvement.md S1
	// 「show・status の不可逆操作の要素に足すキー」）。読み取りの経路
	// （loadOperations・listOperationsInState）が埋める。それ以外の経路の戻り値では
	// 既定値（nil・0）のままである。

	// ApprovedHead は最新の承認の記録の head_sha。承認が無い・head が無ければ nil。
	ApprovedHead *string
	// ExecutedAt は実行済みにした日時。実行済みでなければ nil。
	ExecutedAt *time.Time
	// MergeCommit はマージのコミット SHA。無ければ nil。
	MergeCommit *string
	// LastExecutionResult は直前の試行（id が最大の行）の結果。試行が無い・終了していなければ nil。
	LastExecutionResult *ExecutionResult
	// LastExecutionDetail は直前の試行の詳細（limit_reached の理由の文など）。試行が無い・終了していない・詳細が空なら nil。
	// show のテキストの表示だけが読む（JSON のキーには出さない）。
	LastExecutionDetail *string
	// ConsecutiveFailures は連続の回数（consecutiveFailures の導出）。
	ConsecutiveFailures int
	// WaitingSince は最新の承認の後の最初の試行の開始日時。承認済み（approved）の間だけ値を持つ。
	WaitingSince *time.Time

	// 以下は本番反映のやり直し・片付け（#485）の表示用。

	// ClosedReason・ClosedAt は state が closed の操作の、閉じた理由と日時。closed でなければ nil。
	ClosedReason *ClosedReason
	ClosedAt     *time.Time
	// SupersedesOperationID はこの操作が置き換える古い操作の ID（"OP-<n>"）。無ければ nil。
	SupersedesOperationID *string
	// SupersededByOperationID はこの操作を置き換えた新しい操作の ID（"OP-<n>"）。読み取りの経路
	// （loadOperations・listOperationsInState）が埋める。無ければ nil。
	SupersededByOperationID *string
	// VerifiedHeadSHA は承認待ち（pending）の release の参照が指す PR について、J5 が検証の入力にした最新の head
	// （latestVerifiedHead）。承認待ちでない・記録なしは nil。CLI の show が PR の今の head との違いを調べるのに使う。
	VerifiedHeadSHA *string
	// ApprovalBlockedReason は承認待ち（pending）の操作が、いま承認できない理由（ApprovalBlocked* の値）。
	// 承認できる・承認待ちでないなら空。承認の事前確認（承認し直しの禁止）と同じ判定を使い、
	// 承認の条件そのものは変えない。
	ApprovalBlockedReason ApprovalBlockedReason
}

// ApprovalBlockedReason は承認待ちの不可逆操作が、いま承認できない理由の閉集合。
type ApprovalBlockedReason string

// ApprovalBlockedReason の値。
const (
	// ApprovalBlockedMergedUnapproved は、直前の試行の結果が merged_unapproved で、承認し直せない。
	ApprovalBlockedMergedUnapproved ApprovalBlockedReason = "merged_unapproved"
	// ApprovalBlockedBeforeCompletion は、本番反映（release）の課題がまだ完了確認待ちに達していない
	// （未分類〜検証中。検証が済んでいない）。
	ApprovalBlockedBeforeCompletion ApprovalBlockedReason = "before_completion"
)

// Approvable は、承認待ちの操作がいま承認できるか返す（承認待ちでなければ false）。
func (o IrreversibleOperation) Approvable() bool {
	return o.State == OperationStatePending && o.ApprovalBlockedReason == ""
}

// ChallengeDetail は show が返す課題の全体像（人間記入欄・状態に加え、計画の
// 全版・承認と差し戻しの記録・保留の記録・不可逆操作・GitHub Issue との対応）。
type ChallengeDetail struct {
	IssueLifecycle *IssueLifecycle
	Challenge
	Plans []Plan
	// Survey は完了の承認のアンケートの答え（無ければ nil。docs/features/before-start-evaluation.md「1. アンケート」）。
	Survey *CompletionSurvey
	// PlanTopics は計画の版ごとの論点に回答の記録（plan_answer）を付けたもの（Plan.Spec は J2 の出力そのままで回答を含まない）。
	// 構造化していない計画・論点が無い計画の版は載せない。
	PlanTopics map[int][]PlanTopicView
	// PlanBriefs・PlanTasks は計画の版ごとの承認の本文（検査を通ったものだけ）とタスク（loadPlanViewVersion と同じ読み方）。
	// 構造化していない計画の版は載せない。PlanTasks の前提は、承認の前の版は計画の中の識別子（key）、承認の後の版はタスクの ID。
	PlanBriefs map[int]*PlanBrief
	PlanTasks  map[int][]PlanTaskView
	Approvals  []Approval
	Holds      []Hold
	// DirectCompletions は親が直接行った完了の記録（古い順。無ければ空のスライス）。1 件以上あることが「親が直接行った」印。
	DirectCompletions []DirectCompletion
	Operations        []IrreversibleOperation
	// OperationQuestions は課題の反映の操作に付いた問い（閉じたものも含む。問いの番号の昇順。無ければ空のスライス）。
	OperationQuestions []OperationQuestion
	// SourceBinding は課題と上流の GitHub Issue の対応（#56。
	// docs/features/m2-github-issue-ingest.md §IF / API「`show` の拡張」）。
	// 対応が無ければ nil（`create` で作った課題・スキーマ版 1 から上げたストアの
	// 既存の課題。AC-48・AC-103）。
	SourceBinding *SourceBinding
	// SourceChildren は課題の取り込み元の子（記録した順。無ければ空のスライス）。
	SourceChildren []SourceChild
	// Runs は課題の run の一覧（新しい順・最大 100 件。上限は S3d で 20 から上げた。
	// docs/features/core-redesign.md「S3d で入れた要件（出荷済み）」の「タスクの詳細」）。
	// 無ければ空スライス（nil でない）。
	Runs []Run
	// ObservationGroups は、変化の無かった状態確認（印付きの run。Runs には入れない）を委譲ごとに束ねたもの（新しい順。無ければ空スライス）。
	ObservationGroups []RunObservationGroup
	// IssuesAnswer は IssuesHoldID の保留の回答。論点が無い・未回答なら nil。
	IssuesAnswer *string
	// Dependencies は課題の依存先（依存先の ID の昇順。S2）、Dependents はこの課題に依存する課題の ID（昇順）。
	// 無ければ空スライス（nil でない）。
	Dependencies []DependencyView
	Dependents   []string
	// Waiting は課題が待っている理由（まだ終わっていない前提の課題）。
	// ボードの詳細（API）だけが読む。
	Waiting WaitingReasons
	// FollowupOf はJ6 のフォローアップで起票した課題の元の課題の ID（challenge.followup_of。S3。applyJ6 が設定）。無ければ nil。
	FollowupOf *string
	// Improvement は改修課題（origin=improvement）の改修の鍵。改修課題でなければ nil。
	Improvement *ImprovementKey
	// Tasks は課題のタスク（ID の昇順。前提のタスクの ID つき）。無ければ空のスライス（nil でない）。
	Tasks []Task
	// UsesIntegration は課題が統合先を使うか（challenge.uses_integration）。未決か過去の課題は nil。
	UsesIntegration *bool
	// SourceIssueScope は計画の欄「取り込み元の範囲」を承認のときに記録した値（"whole"・"partial"）。記録が無い課題は nil。
	SourceIssueScope *string
	// Additions は課題の足す依頼（ID の昇順。閉じたものも含む。無ければ空のスライス。nil でない）。
	Additions []TaskAddition
	// AddedTasks は計画の後に足されたタスク（ID の昇順。無ければ空のスライス。nil でない）。
	AddedTasks []AddedTask
	// Budget は課題の予算（見込み・上限・上限の理由）。計画の承認待ちの課題は、承認を待っている版の計画の値。
	Budget ChallengeDetailBudget
	// IntegrationRef は課題に記録した統合先の識別（challenge.integration_ref）。記録が無ければ nil。
	IntegrationRef *string
	// Goals は課題に付いた目標（目標の番号の昇順。取り下げた目標も含む。無ければ空のスライス。nil でない）。
	Goals []Goal
	// ConflictFixes は通したコンフリクトの解消（古い順。無ければ空のスライス。nil でない）。作業ログの conflict_fix_passed から読む。
	ConflictFixes []ConflictFixPassed
	// SupervisorActions は課題の対処の記録（古い順。無ければ空のスライス。nil でない）。
	SupervisorActions []SupervisorAction
	// SupervisorHandsTaken は打った手の件数（結果が executed の対処の記録を、手ごとに数えた値。failed・rejected は入れない。無ければ空の写像）。
	SupervisorHandsTaken map[SupervisorHand]int
	// SupervisorQuestions はスーパーバイザーが答えた子の問い（結果が executed の対処の記録の questions。古い順。無ければ空のスライス）。
	SupervisorQuestions []SupervisorQuestion
	// SpecCostUSD は仕様づくりの費用（対話の欄の返事のうちこの課題に数えた分と、下書きづくりの実行の費用の合計）。課題の予算には数えない。
	SpecCostUSD float64
	// ChatSessions は課題に紐づいた会話（無ければ空）。
	ChatSessions []ChallengeChatSession
	// SpecDraft は下書きづくりの記録（無ければ nil）。
	SpecDraft *SpecDraft
	// SpecRounds は下書きづくりの実行ごとの、問いにしなかった点と 2 人目の批評の記録（古い順。記録のある実行だけ。無ければ空のスライス。nil でない）。
	SpecRounds []SpecDraftRound
	// Requirement は課題が指す要求の記録、指していなければ課題を元の課題とする記録（どちらも無ければ nil）。
	Requirement *RequirementDetail
	// RequestDocument は課題が読む要求の文書（解決の順は loadRequestDocument。無ければ nil）。
	RequestDocument *RequestDocument
	// SliceSplit は区切りを分ける記録（無ければ nil）。
	SliceSplit *SliceSplit
}

// ChallengeChatSession は課題に紐づいた対話の欄の会話。
type ChallengeChatSession struct {
	// EngineSession は会話の識別。
	EngineSession string
	StartedAt     time.Time
	// FirstMessage は最初のオーナーの発言の先頭（ChatSessionSummary.FirstMessage と同じ形）。
	FirstMessage string
	// CostUSD はこの課題に数えた費用。
	CostUSD float64
}

// ChallengeDetailBudget は課題の詳細の予算。EstimateUSD は見込み（取りやめでないタスクの枠の合計）、LimitUSD は上限
// （記録が無い課題は見込みと同じ額）、LimitReason は計画の承認で記録した上限の理由。見込みが不明の課題は EstimateUSD・LimitUSD が nil。
type ChallengeDetailBudget struct {
	EstimateUSD *float64
	LimitUSD    *float64
	LimitReason *string
}

// ImprovementKey は改修課題の鍵（challenge.improvement_layer・improvement_target。マイグレーション 0012）。
type ImprovementKey struct {
	Layer  string
	Target string
}

// CreateInput は CreateChallenge の入力。
type CreateInput struct {
	Title        string
	Description  string
	DoneCriteria string
	Urgency      *string // nil なら未指定
	// Spec は仕様の文書の場所。空なら場所を持たない。
	Spec string
	// SpecBase は置き換える元の文書の場所。空なら場所を持たない。
	SpecBase string
	// Requirement は作る課題が指す要求の記録の ID（"RQ-<n>"）。nil なら指さない。無い記録・解決済みの記録は
	// ErrValidation で、課題を作らない。
	Requirement *string
	// RequestFile は要求の文書にするファイルのパス（ワークスペースからの相対か絶対）。nil なら要求の文書を持たせない。
	// core がファイルを 1 回読んで検査し（外れれば ErrValidation で何も書かない）、本文を課題の要求の文書にする。
	// Requirement と同時には指定できない（ErrValidation）。
	RequestFile *string
	// Chat は対話の欄の印。nil でなければ、書き込みの中で印を検査し（通らなければ ErrChatMarkInvalid で何も書かない）、
	// 作った課題を印の会話に紐づける。
	Chat *ChatSessionMark
}

// EditInput は EditChallenge の入力。nil のフィールドは「指定なし（変更しない）」
// を表す。
type EditInput struct {
	Title        *string
	Description  *string
	DoneCriteria *string
	Urgency      *string
	// Spec は仕様の文書の場所。空文字は NULL にする。
	Spec *string
	// SpecBase は置き換える元の文書の場所。空文字は NULL にする。
	SpecBase *string
	// SpecDraftCancel は、Spec で場所を付けるときに終わっていない下書きづくりの実行を取り消す材料（宣言と契約のコマンドの
	// 起動の口。ChallengeID と WorkDir は使わない）を組み立てる。取り消す実行があるときだけ呼ぶ。nil なら取り消せないので、
	// 取り消す実行がある編集は ErrConflict。
	SpecDraftCancel func() (ContractCancelInput, error)
	// Headline・Context・Figure は文字列、Expected・Actual・NonGoals は JSON の配列の
	// 文字列（欄の形は stages.go）。空文字は NULL にする。
	Headline *string
	Context  *string
	Expected *string
	Actual   *string
	NonGoals *string
	Figure   *string
}

// ListOptions は ListChallenges の絞り込み条件。
type ListOptions struct {
	Status *string // nil なら絞り込まない
}

const challengeSelectColumns = `SELECT id, title, description, done_criteria, urgency, priority, status, version, reporter, created_at, updated_at, headline, context, issues, issues_hold_id, expected, actual, non_goals, figure, spec_path, spec_base_path FROM challenge`

// rowScanner は *sql.Row と *sql.Rows の両方が満たすインタフェース。
type rowScanner interface {
	Scan(dest ...any) error
}

// scanChallengeRow は 1 行を Challenge へ変換する。行が無ければ（sql.ErrNoRows）
// ErrNotFound を返す。
func scanChallengeRow(scanner rowScanner) (*Challenge, error) {
	var (
		id                                                 int64
		title, description, doneCriteria, status, reporter string
		createdAtStr, updatedAtStr                         string
		urgency, priority                                  sql.NullString
		version                                            int
		stages                                             stageScan
		specPath, specBasePath                             sql.NullString
	)
	dests := append([]any{&id, &title, &description, &doneCriteria, &urgency, &priority, &status, &version, &reporter, &createdAtStr, &updatedAtStr}, stages.dests()...)
	dests = append(dests, &specPath, &specBasePath)
	if err := scanner.Scan(dests...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	c := &Challenge{
		ID:           formatChallengeID(id),
		Title:        title,
		Description:  description,
		DoneCriteria: doneCriteria,
		Status:       Status(status),
		Version:      version,
		Reporter:     reporter,
		SpecPath:     nullStr(specPath),
		SpecBasePath: nullStr(specBasePath),
	}
	if urgency.Valid {
		u := Urgency(urgency.String)
		c.Urgency = &u
	}
	if priority.Valid {
		p := Priority(priority.String)
		c.Priority = &p
	}
	sf, err := stages.fields()
	if err != nil {
		return nil, err
	}
	c.StageFields = sf
	createdAt, err := parseTimestamp(createdAtStr)
	if err != nil {
		return nil, err
	}
	updatedAt, err := parseTimestamp(updatedAtStr)
	if err != nil {
		return nil, err
	}
	c.CreatedAt = createdAt
	c.UpdatedAt = updatedAt
	return c, nil
}

// loadChallenge は id の課題を tx から読む。無ければ ErrNotFound。
func loadChallenge(ctx context.Context, tx *sql.Tx, id int64) (*Challenge, error) {
	row := tx.QueryRowContext(ctx, challengeSelectColumns+" WHERE id = ?", id)
	return scanChallengeRow(row)
}

func loadPlans(ctx context.Context, tx *sql.Tx, challengeID int64) ([]Plan, error) {
	rows, err := tx.QueryContext(ctx, `SELECT version, body, created_at, spec FROM task_plan WHERE challenge_id = ? ORDER BY version ASC`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	plans := make([]Plan, 0)
	for rows.Next() {
		var p Plan
		var createdAtStr string
		var spec sql.NullString
		if err := rows.Scan(&p.Version, &p.Body, &createdAtStr, &spec); err != nil {
			return nil, err
		}
		createdAt, err := parseTimestamp(createdAtStr)
		if err != nil {
			return nil, err
		}
		p.CreatedAt = createdAt
		if spec.Valid {
			v := spec.String
			p.Spec = &v
		}
		plans = append(plans, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return plans, nil
}

// formatApprovalID は承認の行の内部整数 ID を表示形（"AP-<n>"）にする。
func formatApprovalID(id int64) string { return fmt.Sprintf("AP-%d", id) }

func loadApprovals(ctx context.Context, tx *sql.Tx, challengeID int64) ([]Approval, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, operation_id, kind, decision, target_version, plan_version, actor, channel, verification, reason, decided_at, relay_session, relay_quote, rejected_fields,
		        merge_in_verified_head, superseded_at, superseded_reason, superseded_by_approval_id
		 FROM approval WHERE challenge_id = ? ORDER BY id ASC`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	approvals := make([]Approval, 0)
	for rows.Next() {
		var (
			id             int64
			opID           sql.NullInt64
			planVersion    sql.NullInt64
			kind, decision string
			reason         sql.NullString
			relaySession   sql.NullString
			relayQuote     sql.NullString
			rejectedFields sql.NullString
			mergeInHead    sql.NullString
			supersededAt   sql.NullString
			supersededWhy  sql.NullString
			supersededBy   sql.NullInt64
			decidedAtStr   string
			a              Approval
		)
		if err := rows.Scan(&id, &opID, &kind, &decision, &a.TargetVersion, &planVersion, &a.Actor, &a.Channel, &a.Verification, &reason, &decidedAtStr, &relaySession, &relayQuote, &rejectedFields,
			&mergeInHead, &supersededAt, &supersededWhy, &supersededBy); err != nil {
			return nil, err
		}
		a.ID = formatApprovalID(id)
		a.Kind = ApprovalKind(kind)
		a.Decision = ApprovalDecision(decision)
		if opID.Valid {
			s := formatOperationID(opID.Int64)
			a.OperationID = &s
		}
		if planVersion.Valid {
			v := int(planVersion.Int64)
			a.PlanVersion = &v
		}
		if reason.Valid {
			r := reason.String
			a.Reason = &r
		}
		a.RelaySession = nullStr(relaySession)
		a.RelayQuote = nullStr(relayQuote)
		a.MergeInVerifiedHead = nullStr(mergeInHead)
		a.SupersededReason = nullStr(supersededWhy)
		if supersededAt.Valid {
			t, err := parseTimestamp(supersededAt.String)
			if err != nil {
				return nil, err
			}
			a.SupersededAt = &t
		}
		if supersededBy.Valid {
			v := formatApprovalID(supersededBy.Int64)
			a.SupersededBy = &v
		}
		if rejectedFields.Valid {
			if err := json.Unmarshal([]byte(rejectedFields.String), &a.RejectedFields); err != nil {
				return nil, fmt.Errorf("core: decode approval.rejected_fields: %w", err)
			}
		}
		decidedAt, err := parseTimestamp(decidedAtStr)
		if err != nil {
			return nil, err
		}
		a.DecidedAt = decidedAt
		approvals = append(approvals, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return approvals, nil
}

func loadHolds(ctx context.Context, tx *sql.Tx, challengeID int64) ([]Hold, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, scope, question, from_status, raised_at, answer, answered_at, answered_by, run_id,
		        answered_channel, answered_verification, relay_session, relay_quote, closed_at, kind, replan, task_id, options, answer_option, option_required,
		        stop_kind, supervisor_state, supervisor_findings, supervisor_recommendation, reason, closed_reason, explanation,
		        (SELECT s.hold_reason FROM spec_draft s WHERE s.hold_id = hold.id), (SELECT s.questions FROM spec_draft s WHERE s.hold_id = hold.id)
		 FROM hold WHERE challenge_id = ? ORDER BY id ASC`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	holds := make([]Hold, 0)
	for rows.Next() {
		var (
			fromStatus                        string
			raisedAtStr                       string
			answer, answeredAtStr, answeredBy sql.NullString
			runID                             sql.NullInt64
			ansChannel, ansVerif, relSess     sql.NullString
			relQuote, closedAtStr             sql.NullString
			kind                              string
			replan                            int
			taskID                            sql.NullInt64
			optionsJSON, answerOption         sql.NullString
			optionRequired                    int
			stopKind, supState                sql.NullString
			supFindings, supRecommendation    sql.NullString
			reason, closedReason              sql.NullString
			explanation                       sql.NullString
			draftReason, draftQuestions       sql.NullString
			h                                 Hold
			rowID                             int64
			scope                             sql.NullString
		)
		if err := rows.Scan(&rowID, &scope, &h.Question, &fromStatus, &raisedAtStr, &answer, &answeredAtStr, &answeredBy, &runID, &ansChannel, &ansVerif, &relSess, &relQuote, &closedAtStr, &kind, &replan, &taskID, &optionsJSON, &answerOption, &optionRequired, &stopKind, &supState, &supFindings, &supRecommendation, &reason, &closedReason, &explanation, &draftReason, &draftQuestions); err != nil {
			return nil, err
		}
		h.HoldID = formatHoldID(rowID)
		h.ClosedReason = closedReason.String
		h.Scope = HoldScope(scope.String)
		if optionsJSON.Valid {
			opts, err := parseHoldOptions(&optionsJSON.String)
			if err != nil {
				return nil, err
			}
			h.Options = opts
		}
		if answerOption.Valid {
			v := answerOption.String
			h.AnswerOption = &v
		}
		h.OptionRequired = optionRequired == 1
		specQs, err := specQuestionsForCheck(draftReason, draftQuestions, h.Options)
		if err != nil {
			return nil, err
		}
		h.Check = holdCheckValueWithQuestions(h.Question, h.Options, h.OptionRequired, specQs)
		h.OptionButtons = holdOptionButtons(holdButtonReason(reason.String, stopKind.String), h.Options)
		h.StopKind = StopKind(stopKind.String)
		h.SupervisorState = SupervisorState(supState.String)
		h.SupervisorFindings = supFindings.String
		h.SupervisorRecommendation = supRecommendation.String
		if h.Explanation, err = parseHoldExplanation(explanation); err != nil {
			return nil, err
		}
		if taskID.Valid {
			v := formatTaskID(taskID.Int64)
			h.TaskID = &v
		}
		h.Replan = replan == 1
		h.Kind = HoldKind(kind)
		if runID.Valid {
			v := formatRunID(runID.Int64)
			h.RunID = &v
		}
		h.FromStatus = Status(fromStatus)
		raisedAt, err := parseTimestamp(raisedAtStr)
		if err != nil {
			return nil, err
		}
		h.RaisedAt = raisedAt
		if answer.Valid {
			v := answer.String
			h.Answer = &v
		}
		if answeredAtStr.Valid {
			t, err := parseTimestamp(answeredAtStr.String)
			if err != nil {
				return nil, err
			}
			h.AnsweredAt = &t
		}
		if answeredBy.Valid {
			v := answeredBy.String
			h.AnsweredBy = &v
		}
		h.AnsweredChannel = nullStr(ansChannel)
		h.AnsweredVerification = nullStr(ansVerif)
		h.RelaySession = nullStr(relSess)
		h.RelayQuote = nullStr(relQuote)
		if closedAtStr.Valid {
			t, err := parseTimestamp(closedAtStr.String)
			if err != nil {
				return nil, err
			}
			h.ClosedAt = &t
		}
		holds = append(holds, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	undelivered, err := loadUndeliveredNoteHolds(ctx, tx, challengeID)
	if err != nil {
		return nil, err
	}
	for i := range holds {
		if id, ok := parseHoldID(holds[i].HoldID); ok {
			holds[i].NoteUndelivered = undelivered[id]
		}
	}
	return holds, nil
}

// loadIssuesAnswer は論点を出した保留（holdID）の回答の文を返す。参照が無い・未回答・
// 保留が見つからなければ nil（回答の正本は hold.answer）。
func loadIssuesAnswer(ctx context.Context, tx *sql.Tx, challengeID int64, holdID *int64) (*string, error) {
	if holdID == nil {
		return nil, nil
	}
	var answer sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT answer FROM hold WHERE id = ? AND challenge_id = ?`, *holdID, challengeID).Scan(&answer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return nullStr(answer), nil
}

// operationSelectColumns は operation テーブルの全カラムを select する共通の頭部。
// loadOperations（1課題に従属する一覧）・listOperationsInState（overview.go。
// ストア全体を状態で絞る一覧）が共有する（self-review 指摘: 以前は行の変換
// （Scan・created_at のパース・Ref の NULL 処理・IrreversibleOperation の組み立て）が
// 2箇所にほぼ同じ内容で複製されており、operation にカラムが増えたとき片方だけ
// 直し忘れるおそれがあった）。
const operationSelectColumns = `SELECT id, challenge_id, kind, summary, ref, state, version, created_at, executed_at, merge_commit, closed_reason, closed_at, supersedes_operation_id FROM operation`

// scanOperationRow は operationSelectColumns の1行を IrreversibleOperation へ変換する。
func scanOperationRow(scanner rowScanner) (*IrreversibleOperation, error) {
	var (
		id, challengeID int64
		kind, summary   string
		ref             sql.NullString
		state           string
		version         int
		createdAtStr    string
		executedAtStr   sql.NullString
		mergeCommit     sql.NullString
		closedReason    sql.NullString
		closedAtStr     sql.NullString
		supersedes      sql.NullInt64
	)
	if err := scanner.Scan(&id, &challengeID, &kind, &summary, &ref, &state, &version, &createdAtStr, &executedAtStr, &mergeCommit, &closedReason, &closedAtStr, &supersedes); err != nil {
		return nil, err
	}
	createdAt, err := parseTimestamp(createdAtStr)
	if err != nil {
		return nil, err
	}
	op := &IrreversibleOperation{
		ID:          formatOperationID(id),
		ChallengeID: formatChallengeID(challengeID),
		Kind:        OperationKind(kind),
		Summary:     summary,
		State:       OperationState(state),
		Version:     version,
		CreatedAt:   createdAt,
	}
	if ref.Valid {
		v := ref.String
		op.Ref = &v
	}
	if executedAtStr.Valid {
		t, err := parseTimestamp(executedAtStr.String)
		if err != nil {
			return nil, err
		}
		op.ExecutedAt = &t
	}
	if mergeCommit.Valid {
		v := mergeCommit.String
		op.MergeCommit = &v
	}
	if closedReason.Valid {
		v := ClosedReason(closedReason.String)
		op.ClosedReason = &v
	}
	if closedAtStr.Valid {
		t, err := parseTimestamp(closedAtStr.String)
		if err != nil {
			return nil, err
		}
		op.ClosedAt = &t
	}
	if supersedes.Valid {
		v := formatOperationID(supersedes.Int64)
		op.SupersedesOperationID = &v
	}
	return op, nil
}

func loadOperations(ctx context.Context, tx *sql.Tx, challengeID int64) ([]IrreversibleOperation, error) {
	rows, err := tx.QueryContext(ctx, operationSelectColumns+` WHERE challenge_id = ? ORDER BY id ASC`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	ops := make([]IrreversibleOperation, 0)
	for rows.Next() {
		op, err := scanOperationRow(rows)
		if err != nil {
			return nil, err
		}
		ops = append(ops, *op)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := fillOperationExecutionInfo(ctx, tx, ops); err != nil {
		return nil, err
	}
	return ops, nil
}

// nullableUrgency は u を any 値（string または NULL 相当の nil）にする。
// SQL のバインド値にも、作業ログ before/after の JSON に載せる値にも使う
// （レビュー指摘: 元は同一本体の関数が nullableUrgency／urgencyDiffValue の
// 2つに分かれており、呼び分けの根拠が無い状態で重複していた）。
func nullableUrgency(u *Urgency) any {
	if u == nil {
		return nil
	}
	return string(*u)
}

func urgencyEqual(a, b *Urgency) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// nullablePriority は nullableUrgency と同じ規則で p を any 値にする
// （#10 の classify が優先度を設定するようになったため、SQL のバインド値にも
// 作業ログ before/after の JSON にも使う）。
func nullablePriority(p *Priority) any {
	if p == nil {
		return nil
	}
	return string(*p)
}

// insertChallengeRow は課題を状態 未分類・版 1 で 1 行 INSERT し、割り当てられた
// id と、実際に永続化されたタイムスタンプ（formatTimestamp → parseTimestamp を
// 往復させ常にミリ秒精度に丸めたもの。以後 GetChallenge 等でストアから再読込した
// 値と time.Time.Equal で一致させるため）を返す。CreateChallenge（起票者=actor）と
// Ingest の課題作成（起票者=Issue の作成者の login。#56）が共有する。
//
// origin は課題の出どころ（ChallengeOrigin*）で必須。followupOf は元の課題の ID
// （"C-n"）で、フォローアップの課題だけが値を持つ（nil なら NULL）。
func insertChallengeRow(ctx context.Context, tx *sql.Tx, at time.Time, title, description, doneCriteria string, urgency *Urgency, reporter string, origin ChallengeOrigin, followupOf *string, improvement *ImprovementKey) (id int64, now time.Time, err error) {
	origin, ok := ParseChallengeOrigin(string(origin))
	if !ok {
		return 0, time.Time{}, fmt.Errorf("insert challenge: invalid origin %q", origin)
	}
	if (origin == ChallengeOriginFollowup) != (followupOf != nil) {
		return 0, time.Time{}, fmt.Errorf("insert challenge: followup_of must be set exactly for origin followup")
	}
	if (origin == ChallengeOriginImprovement) != (improvement != nil) {
		return 0, time.Time{}, fmt.Errorf("insert challenge: improvement key must be set exactly for origin improvement: %w", ErrValidation)
	}
	if improvement != nil && (strings.TrimSpace(improvement.Layer) == "" || strings.TrimSpace(improvement.Target) == "") {
		return 0, time.Time{}, fmt.Errorf("insert challenge: improvement layer and target must not be empty: %w", ErrValidation)
	}
	var impLayer, impTarget any
	if improvement != nil {
		impLayer, impTarget = improvement.Layer, improvement.Target
	}
	nowStr := formatTimestamp(at)
	now, err = parseTimestamp(nowStr)
	if err != nil {
		return 0, time.Time{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO challenge (title, description, done_criteria, urgency, status, version, reporter, created_at, updated_at, origin, followup_of, improvement_layer, improvement_target)
		 VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
		title, description, doneCriteria, nullableUrgency(urgency), string(StatusUnclassified), reporter, nowStr, nowStr, string(origin), nullableString(followupOf), impLayer, impTarget,
	)
	if err != nil {
		return 0, time.Time{}, err
	}
	id, err = res.LastInsertId()
	if err != nil {
		return 0, time.Time{}, err
	}
	return id, now, nil
}

// createdChallengeAfter は課題を作ったときの作業ログの after（人間記入欄＋
// 状態 未分類＋起票者の 6 キー。M1 の create の after と同じ形で version は
// 載せない）を組み立てる。CreateChallenge の create と Ingest の ingest_create
// が共有する作成専用の形で、更新（edit・ingest_update）の after には使わない。
func createdChallengeAfter(title, description, doneCriteria string, urgency *Urgency, reporter string) map[string]any {
	return map[string]any{
		"title":         title,
		"description":   description,
		"done_criteria": doneCriteria,
		"urgency":       nullableUrgency(urgency),
		"status":        string(StatusUnclassified),
		"reporter":      reporter,
	}
}

// CreateChallenge は課題を状態 unclassified で作る（T1）。タイトルは
// strings.TrimSpace が空なら ErrValidation（値はそのまま保存し正規化しない）。
// 緊急度は指定時のみ閉集合を検査する。起票者（reporter）は actor と同じ値。
func (s *Store) CreateChallenge(ctx context.Context, ch Channel, in CreateInput) (*Challenge, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, ErrValidation
	}

	var urgency *Urgency
	if in.Urgency != nil {
		u, ok := ParseUrgency(*in.Urgency)
		if !ok {
			return nil, ErrValidation
		}
		urgency = &u
	}
	specPath, err := specPathValue(s.Workspace(), in.Spec)
	if err != nil {
		return nil, err
	}
	specBasePath, err := specBasePathValue(in.SpecBase)
	if err != nil {
		return nil, err
	}
	var requestDoc *requestDocumentBody
	if in.RequestFile != nil {
		if in.Requirement != nil {
			return nil, fmt.Errorf("%w: --request-file and --requirement cannot be given together", ErrValidation)
		}
		if requestDoc, err = readRequestFile(s.Workspace(), *in.RequestFile); err != nil {
			return nil, err
		}
	}

	var result *Challenge
	err = s.mutate(ctx, ch, func(tx *sql.Tx, rec *activityRecorder) error {
		var chat resolvedChatMark
		if in.Chat != nil {
			var err error
			if chat, err = resolveChatMark(ctx, tx, in.Chat.Session); err != nil {
				return err
			}
		}
		var requirementID *int64
		if in.Requirement != nil {
			rid, err := openRequirementID(ctx, tx, *in.Requirement)
			if err != nil {
				return err
			}
			requirementID = &rid
		}
		id, now, err := insertChallengeRow(ctx, tx, rec.at, in.Title, in.Description, in.DoneCriteria, urgency, rec.actor, ChallengeOriginManual, nil, nil)
		if err != nil {
			return err
		}

		after := createdChallengeAfter(in.Title, in.Description, in.DoneCriteria, urgency, rec.actor)
		if specPath != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE challenge SET spec_path = ? WHERE id = ?`, *specPath, id); err != nil {
				return err
			}
			after["spec_path"] = *specPath
		}
		if specBasePath != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE challenge SET spec_base_path = ? WHERE id = ?`, *specBasePath, id); err != nil {
				return err
			}
			after["spec_base_path"] = *specBasePath
		}
		if requirementID != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE challenge SET requirement_id = ? WHERE id = ?`, *requirementID, id); err != nil {
				return err
			}
			after["requirement_id"] = formatRequirementID(*requirementID)
		}
		if requestDoc != nil {
			if err := insertRequestDocument(ctx, tx, rec.at, id, 0, requestDoc); err != nil {
				return err
			}
			after["request_document_sha256"] = requestDoc.fingerprint
		}
		if err := rec.record("challenge", id, "create", nil, after); err != nil {
			return err
		}
		if in.Chat != nil {
			if err := linkChatChallenge(ctx, tx, chat, id, chatLinkCreate, formatTimestamp(rec.at)); err != nil {
				return err
			}
		}

		result = &Challenge{
			ID:           formatChallengeID(id),
			Title:        in.Title,
			Description:  in.Description,
			DoneCriteria: in.DoneCriteria,
			Urgency:      urgency,
			Status:       StatusUnclassified,
			Version:      1,
			Reporter:     rec.actor,
			CreatedAt:    now,
			UpdatedAt:    now,
			SpecPath:     specPath,
			SpecBasePath: specBasePath,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// GetChallenge は課題の全体像（人間記入欄・状態・計画の全版・承認と差し戻しの
// 記録・保留の記録・不可逆操作・GitHub Issue との対応・run の一覧〈新しい順・最大 100 件〉）を返す。
// id の形式が不正、または存在しなければ ErrNotFound。
//
// run の一覧は ListRuns と同じく、先に中断した run を interrupted で閉じる（書き込みを
// 伴いうる。§invoker の共通の規則「次にストアを開いた flywheel のコマンドがその run を
// interrupted で終了させる」）。課題の詳細と run の一覧は別々のトランザクションで読む
// （同じ時点の値である保証は無い）。
func (s *Store) GetChallenge(ctx context.Context, id string) (*ChallengeDetail, error) {
	return s.getChallenge(ctx, id, true)
}

// GetChallengeWithoutReap は GetChallenge と同じ形を返すが、run の一覧を読む前に
// 中断した run を回収しない（閲覧だけの経路。M4P12）。
func (s *Store) GetChallengeWithoutReap(ctx context.Context, id string) (*ChallengeDetail, error) {
	return s.getChallenge(ctx, id, false)
}

func (s *Store) getChallenge(ctx context.Context, id string, reap bool) (*ChallengeDetail, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}

	var detail ChallengeDetail
	// 宣言を読めなくても動かす（枠の記録が空の過去のタスクの枠だけが引けなくなる）。
	agent, _ := LoadAgentDeclaration(s.Workspace())
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		c, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.Challenge = *c

		plans, err := loadPlans(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.Plans = plans
		detail.PlanTopics = map[int][]PlanTopicView{}
		detail.PlanBriefs = map[int]*PlanBrief{}
		detail.PlanTasks = map[int][]PlanTaskView{}
		for _, p := range plans {
			pv, err := loadPlanViewVersion(ctx, tx, cid, int64(p.Version), agent)
			if err != nil {
				return err
			}
			if pv != nil && pv.Structured {
				if pv.Brief != nil {
					detail.PlanBriefs[p.Version] = pv.Brief
				}
				if len(pv.Tasks) > 0 {
					detail.PlanTasks[p.Version] = pv.Tasks
				}
			}
			topics, err := loadPlanTopicViews(ctx, tx, cid, int64(p.Version), p.Spec)
			if err != nil {
				return err
			}
			if len(topics) > 0 {
				detail.PlanTopics[p.Version] = topics
			}
		}

		if detail.Survey, err = loadCompletionSurvey(ctx, tx, cid); err != nil {
			return err
		}

		approvals, err := loadApprovals(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.Approvals = approvals

		holds, err := loadHolds(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.Holds = holds

		detail.DirectCompletions, err = loadDirectCompletions(ctx, tx, cid)
		if err != nil {
			return err
		}

		operations, err := loadOperations(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.Operations = operations
		if detail.OperationQuestions, err = listOperationQuestionsOfChallenge(ctx, tx, cid); err != nil {
			return err
		}

		sb, err := loadSourceBindingByChallengeID(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.SourceBinding = sb.toPublic()
		if detail.SourceChildren, err = loadSourceChildren(ctx, tx, cid); err != nil {
			return err
		}

		answer, err := loadIssuesAnswer(ctx, tx, cid, c.IssuesHoldID)
		if err != nil {
			return err
		}
		detail.IssuesAnswer = answer

		eval, err := evaluateDependencies(ctx, tx)
		if err != nil {
			return err
		}
		detail.Dependencies, err = dependencyViews(ctx, tx, eval, cid)
		if err != nil {
			return err
		}
		detail.Dependents, err = loadDependents(ctx, tx, cid)
		if err != nil {
			return err
		}
		detail.Waiting, err = loadWaitingReasons(ctx, tx, cid, c.Status, eval)
		if err != nil {
			return err
		}
		if detail.Tasks, err = listTasks(ctx, tx, cid); err != nil {
			return err
		}
		if err := fillTaskBudgets(ctx, tx, cid, detail.Tasks, agent); err != nil {
			return err
		}
		if err := fillTaskAdded(ctx, tx, cid, detail.Tasks); err != nil {
			return err
		}
		if detail.Additions, err = listTaskAdditions(ctx, tx, cid); err != nil {
			return err
		}
		if detail.AddedTasks, err = listAddedTasks(ctx, tx, cid, ""); err != nil {
			return err
		}
		if detail.UsesIntegration, err = challengeUsesIntegration(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SourceIssueScope, err = challengeSourceIssueScope(ctx, tx, cid); err != nil {
			return err
		}
		if detail.Budget, err = loadChallengeDetailBudget(ctx, tx, cid, c.Status, agent); err != nil {
			return err
		}
		if err := fillTaskDetails(ctx, tx, cid, detail.Tasks, detail.UsesIntegration); err != nil {
			return err
		}
		src, err := s.loadTaskActivitySource(ctx, tx, cid)
		if err != nil {
			return err
		}
		acts := src.Derive(s.currentTime())
		for i := range detail.Tasks {
			if a, ok := acts[taskIntID(&detail.Tasks[i])]; ok {
				detail.Tasks[i].Activity = &a
			}
		}
		var integRef sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT integration_ref FROM challenge WHERE id = ?`, cid).Scan(&integRef); err != nil {
			return err
		}
		if integRef.Valid && integRef.String != "" {
			v := integRef.String
			detail.IntegrationRef = &v
		}
		if detail.ConflictFixes, err = loadConflictFixes(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SupervisorActions, err = querySupervisorActions(ctx, tx, `WHERE challenge_id = ?`, cid); err != nil {
			return err
		}
		if detail.SupervisorQuestions, err = executedSupervisorQuestions(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SupervisorHandsTaken, err = countExecutedSupervisorHands(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SpecDraft, err = loadSpecDraft(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SpecRounds, err = loadSpecDraftRounds(ctx, tx, cid); err != nil {
			return err
		}
		if detail.IssueLifecycle, err = loadIssueLifecycle(ctx, tx, cid, false); err != nil {
			return err
		}
		if detail.Requirement, err = loadChallengeRequirement(ctx, tx, cid); err != nil {
			return err
		}
		if detail.RequestDocument, err = loadRequestDocument(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SliceSplit, err = loadSliceSplit(ctx, tx, cid); err != nil {
			return err
		}
		if detail.SpecCostUSD, detail.ChatSessions, err = loadChallengeSpec(ctx, tx, cid); err != nil {
			return err
		}
		if detail.Goals, err = loadChallengeGoals(ctx, tx, cid); err != nil {
			return err
		}
		var followupOf, impLayer, impTarget sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT followup_of, improvement_layer, improvement_target FROM challenge WHERE id = ?`, cid).Scan(&followupOf, &impLayer, &impTarget); err != nil {
			return err
		}
		if impLayer.Valid && impTarget.Valid {
			detail.Improvement = &ImprovementKey{Layer: impLayer.String, Target: impTarget.String}
		}
		if followupOf.Valid {
			v := followupOf.String
			detail.FollowupOf = &v
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	// run の一覧は、ListRuns と同じく先に中断した run を回収してから読む
	// （`runs` と `show` で同じ run が同じ結果に見える）。run の一覧と変化の無かった確認の束は 1 つの読み取りで揃える
	// （別々に読むと、間に確認が入って束の件数と一覧の run が食い違う）。
	if reap {
		if err := s.ReapInterruptedRuns(ctx); err != nil {
			return nil, err
		}
	}
	var runs []Run
	var groups []RunObservationGroup
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		runs, err = listRunsTx(ctx, tx, RunListOptions{ChallengeID: &id, Limit: showRunsLimit, ExcludeObservationUnchanged: true}, &cid)
		if err != nil {
			return err
		}
		if runs == nil {
			runs = []Run{}
		}
		if err := fillRunFixPending(ctx, tx, cid, runs); err != nil {
			return err
		}
		groups, err = loadRunObservationGroups(ctx, tx, cid)
		return err
	}); err != nil {
		return nil, classifyReadWriteErr(err)
	}
	detail.Runs = runs
	detail.ObservationGroups = groups
	// 試作のファイルの有無は、読み取りのトランザクションの外で、読むたびに確かめる（ストアには書かない）。
	detail.RequestDocument.fillPrototype(s.Workspace())
	return &detail, nil
}

// ListChallenges は課題の一覧を id 昇順で返す。opt.Status が指定されていれば、
// その状態（コードまたは表示名。ParseStatus と同じ規則）の課題だけに絞る。
// 閉集合外の値は ErrValidation。
func (s *Store) ListChallenges(ctx context.Context, opt ListOptions) ([]Challenge, error) {
	var status *Status
	if opt.Status != nil {
		st, ok := ParseStatus(*opt.Status)
		if !ok {
			return nil, ErrValidation
		}
		status = &st
	}

	var result []Challenge
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		result, err = listChallengesTx(ctx, tx, status)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return result, nil
}

// listChallengesTx は ListChallenges の読み取り（読み取りのトランザクションの中で呼ぶ）。無ければ空で nil ではない。
func listChallengesTx(ctx context.Context, tx *sql.Tx, status *Status) ([]Challenge, error) {
	query := challengeSelectColumns
	var args []any
	if status != nil {
		query += " WHERE status = ?"
		args = append(args, string(*status))
	}
	query += " ORDER BY id ASC"

	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := []Challenge{}
	for rows.Next() {
		c, err := scanChallengeRow(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *c)
	}
	return result, rows.Err()
}

// EditChallenge は人間記入欄（タイトル・説明・完了条件・緊急度）を変更する。
// 判定順は 入力の検証（ErrValidation）→ 存在（ErrNotFound）→ done なら
// ErrTerminalState → 差分計算。差分が無ければ何も書かず（version・updated_at・
// 作業ログを変えず）現在値を返す。差分があれば version を 1 増やし、
// UPDATE … WHERE id=? AND version=? の楽観ロックで書き込む。
func (s *Store) EditChallenge(ctx context.Context, ch Channel, id string, in EditInput) (*Challenge, error) {
	// タイトルは必須（§課題の起票・参照・編集）。create と同じ規則（trim して空なら
	// ErrValidation。値そのものは正規化しない）を edit にも適用する。AC の文言は
	// create を対象に書かれているが、「タイトルは必須」は課題の人間記入欄全体に
	// かかる不変条件であり、edit だけこれを回避できると create の検証と矛盾する
	// （レビュー指摘。空タイトルの課題が生まれてしまう）。
	if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
		return nil, ErrValidation
	}

	var newUrgency *Urgency
	if in.Urgency != nil {
		u, ok := ParseUrgency(*in.Urgency)
		if !ok {
			return nil, ErrValidation
		}
		newUrgency = &u
	}

	patch, err := in.stagePatch()
	if err != nil {
		return nil, ErrValidation
	}

	var newSpec *string
	if in.Spec != nil {
		if newSpec, err = specPathValue(s.Workspace(), *in.Spec); err != nil {
			return nil, err
		}
	}

	var newSpecBase *string
	if in.SpecBase != nil {
		if newSpecBase, err = specBasePathValue(*in.SpecBase); err != nil {
			return nil, err
		}
	}

	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}

	// 場所を付けるときは、下書きづくりを止める。取り消しは、何かを書く前に行う。
	attaching := newSpec != nil
	if attaching {
		if err := s.cancelSpecDraftRunsBeforeEdit(ctx, cid, in.SpecDraftCancel); err != nil {
			return nil, err
		}
	}

	var result *Challenge
	var actor string
	discardDraft := false
	err = s.mutate(ctx, ch, func(tx *sql.Tx, rec *activityRecorder) error {
		actor = rec.actor
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		// 終端状態の判定は遷移表（transition.go の IsTerminal）に委ねる。
		// StatusDone を直書きすると、終端状態が増えたとき（H6「取り下げ」＝S2 予定）に
		// edit の拒否だけが遷移表の更新から取り残される（レビュー指摘）。
		if IsTerminal(Table, StatusVocabulary, current.Status) {
			return ErrTerminalState
		}

		before := map[string]any{}
		after := map[string]any{}

		newTitle := current.Title
		if in.Title != nil && *in.Title != current.Title {
			before["title"] = current.Title
			after["title"] = *in.Title
			newTitle = *in.Title
		}
		newDescription := current.Description
		if in.Description != nil && *in.Description != current.Description {
			before["description"] = current.Description
			after["description"] = *in.Description
			newDescription = *in.Description
		}
		newDoneCriteria := current.DoneCriteria
		if in.DoneCriteria != nil && *in.DoneCriteria != current.DoneCriteria {
			before["done_criteria"] = current.DoneCriteria
			after["done_criteria"] = *in.DoneCriteria
			newDoneCriteria = *in.DoneCriteria
		}
		newUrgencyValue := current.Urgency
		if in.Urgency != nil && !urgencyEqual(current.Urgency, newUrgency) {
			before["urgency"] = nullableUrgency(current.Urgency)
			after["urgency"] = nullableUrgency(newUrgency)
			newUrgencyValue = newUrgency
		}

		newSpecPath := current.SpecPath
		if in.Spec != nil && !reflect.DeepEqual(current.SpecPath, newSpec) {
			before["spec_path"] = nullableString(current.SpecPath)
			after["spec_path"] = nullableString(newSpec)
			newSpecPath = newSpec
		}
		newSpecBasePath := current.SpecBasePath
		if in.SpecBase != nil && !reflect.DeepEqual(current.SpecBasePath, newSpecBase) {
			before["spec_base_path"] = nullableString(current.SpecBasePath)
			after["spec_base_path"] = nullableString(newSpecBase)
			newSpecBasePath = newSpecBase
		}

		newStage := current.applyPatch(patch, before, after)

		var draft *SpecDraft
		if in.Spec != nil {
			if draft, err = loadSpecDraft(ctx, tx, cid); err != nil {
				return err
			}
		}
		skipDraft := attaching && draft != nil && draft.State.blocksPlanning()
		if skipDraft {
			if err := requireNoOpenSpecDraftRun(ctx, tx, cid); err != nil {
				return err
			}
		}
		// 記録の下書きは、記録を省くときと、済んだ記録の課題の場所を変える・外すときに、外したか、付けた場所が下書きと違えば消す。
		if draft != nil && (skipDraft || (draft.State == SpecDraftStateDone && !reflect.DeepEqual(current.SpecPath, newSpec))) {
			discardDraft = newSpec == nil || !sameSpecFile(s.workspace, draft.Path, *newSpec)
		}

		if len(after) == 0 && !skipDraft {
			result = current
			return nil
		}

		newVersion := current.Version + 1
		nowStr := formatTimestamp(rec.at)
		now, err := parseTimestamp(nowStr)
		if err != nil {
			return err
		}
		stageArgs, err := newStage.args()
		if err != nil {
			return err
		}
		args := append([]any{newTitle, newDescription, newDoneCriteria, nullableUrgency(newUrgencyValue), newVersion, nowStr}, stageArgs...)
		args = append(args, nullableString(newSpecPath), nullableString(newSpecBasePath), cid, current.Version)
		res, err := tx.ExecContext(ctx,
			`UPDATE challenge SET title = ?, description = ?, done_criteria = ?, urgency = ?, version = ?, updated_at = ?, `+stageUpdateSQL+`, spec_path = ?, spec_base_path = ?
			 WHERE id = ? AND version = ?`,
			args...,
		)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return fmt.Errorf("core: edit challenge %s: expected to update 1 row, updated %d", id, affected)
		}

		after["version"] = newVersion
		if err := rec.record("challenge", cid, "edit", before, after); err != nil {
			return err
		}

		result = &Challenge{
			ID:           formatChallengeID(cid),
			Title:        newTitle,
			Description:  newDescription,
			DoneCriteria: newDoneCriteria,
			Urgency:      newUrgencyValue,
			Priority:     current.Priority,
			Status:       current.Status,
			Version:      newVersion,
			Reporter:     current.Reporter,
			CreatedAt:    current.CreatedAt,
			UpdatedAt:    now,
			StageFields:  newStage,
			SpecPath:     newSpecPath,
			SpecBasePath: newSpecBasePath,
		}
		if skipDraft {
			if err := s.skipSpecDraftByEdit(ctx, tx, rec, ch, cid, draft); err != nil {
				return err
			}
			// 保留を閉じると、状態と版がもう一度変わる。
			if result, err = loadChallenge(ctx, tx, cid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if discardDraft {
		s.discardSpecDraft(ctx, cid, actor)
	}
	return result, nil
}

// stagePatch は EditInput の段階の欄を検査して StagePatch にする。形に合わない値は
// ErrValidation を包んだエラー。nil の欄は変えない、空文字は NULL。
func (in EditInput) stagePatch() (StagePatch, error) {
	var p StagePatch
	if in.Headline != nil {
		v, err := NormalizeEditText(*in.Headline, CheckHeadline)
		if err != nil {
			return p, err
		}
		p.Headline = StageSet(v)
	}
	if in.Context != nil {
		v, err := NormalizeEditText(*in.Context, CheckContext)
		if err != nil {
			return p, err
		}
		p.Context = StageSet(v)
	}
	if in.Figure != nil {
		v, err := NormalizeEditText(*in.Figure, CheckFigure)
		if err != nil {
			return p, err
		}
		p.Figure = StageSet(v)
	}
	if in.Expected != nil {
		v, err := parseEditJSON(*in.Expected, ParseExpectedJSON)
		if err != nil {
			return p, err
		}
		p.Expected = StageSet(v)
	}
	if in.Actual != nil {
		v, err := parseEditJSON(*in.Actual, ParseActualJSON)
		if err != nil {
			return p, err
		}
		p.Actual = StageSet(v)
	}
	if in.NonGoals != nil {
		v, err := parseEditJSON(*in.NonGoals, ParseNonGoalsJSON)
		if err != nil {
			return p, err
		}
		p.NonGoals = StageSet(v)
	}
	return p, nil
}

// parseEditJSON は edit の JSON の欄を解釈する。空文字は NULL（nil）。
func parseEditJSON[T any](text string, parse func(string) ([]T, error)) ([]T, error) {
	if text == "" {
		return nil, nil
	}
	return parse(text)
}

// nullStr は NULL 可の文字列列を *string へ写す（NULL は nil）。
func nullStr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

// nullableString は s が nil なら SQL の NULL、そうでなければ値を返す。
func nullableString(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
