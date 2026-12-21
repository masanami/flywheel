package core

// このファイルは委譲の起動（親要件チケット #98 §J3 ブリーフと委譲の起動・
// §意思決定の主体の判定。決定 M3H4・M3P5・M3P21）の本体 Store.RunDelegation を持つ。
//
// 1 件の流れ:
//
//	① 課題・承認済みの計画・宣言を読み、意思決定者と行を決める（DecideDecider）
//	② J3（課題に固有のブリーフ）を RunJudgment で起動する。上流の本文・コメントは
//	   この直前に取得する（読んだ記録は付けない）
//	③ J3 の出力を検査する。不正なら run を invalid_output にし、委譲は起動しない
//	④ スロットを割り当て、同じトランザクションで委譲の run を記録する（acquireSlot）
//	⑤ トランザクションの外で委譲の子を待つ（heartbeat を更新する）
//	⑥ 結果と費用を記録し、スロットを解放する
//
// 照合（delegate_reconcile.go）はここに含める。結末の課題の状態への写像（#104）と、候補ごとの
// 並行の実行の計画（delegate_plan.go）はここに含めない。固定の節の組み立て（埋め込みの雛形）
// と claude の起動は internal/invoker が持ち、core は DelegationInvoker の IF だけを
// 知る（core は invoker を import しない）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// DelegatedRunEnvVar は、委譲の子の環境に invoker だけが渡す目印の環境変数名。値は委譲する
// run の ID。CLI は、この変数が（空文字でも）設定されている環境からの `help` を除く全コマンドを
// 拒否する。判断 J1〜J5 の起動には渡さない。
const DelegatedRunEnvVar = "FLYWHEEL_DELEGATED_RUN"

// DelegateLaunchInput は Store.RunDelegation が DelegationInvoker へ渡す、委譲の
// 起動 1 回ぶんの情報。ストアのハンドルは含まない。
type DelegateLaunchInput struct {
	// SessionID は、この run が使うセッションの ID（小文字 UUID。core が採番する）。
	SessionID string
	// Workspace はワークスペース（出力の保存の記録に使う）。
	Workspace string
	// RunID はこの委譲の run の ID（"R-7" の形）。invoker が子の環境の目印
	// （DelegatedRunEnvVar）の値にする。
	RunID string
	// WorkDir は委譲の作業ディレクトリ（割り当てたスロットの作業ツリー）。
	WorkDir string
	// RunDir は標準出力・標準エラー・渡した入力の保存先（.flywheel/runs/<run の ID>/）。
	RunDir string
	// OutputSchema は --json-schema に渡す委譲の報告のスキーマ。
	OutputSchema []byte
	// MaxBudgetUSD は --max-budget-usd に渡す上限額（USD）。
	MaxBudgetUSD float64
	// TimeoutSec は 1 回の起動の時間の上限（秒。宣言の timeout_sec.delegate）。
	TimeoutSec int
	// PermissionMode は接続ツールの宣言の権限モード。
	PermissionMode PermissionMode
	// DefaultBranch は割り当てたリポジトリの宣言の既定ブランチ。invoker が子の push の拒否の指定に使う。
	DefaultBranch string
	// Decider・DeciderRow は意思決定者と該当した行（ブリーフの冒頭に書く）。
	Decider    Decider
	DeciderRow int
	// Brief は J3 の出力（課題に固有の部分）。
	Brief string
	// SourceIssueNumber・SourceIssueURL は取り込み元の Issue（対応が無ければ 0・空）。
	// 固定の節が求める `Closes #<Issue 番号>` の番号の出所になる。
	SourceIssueNumber int
	SourceIssueURL    string
	// KeepSourceIssueOpen は、課題の取り込み元の範囲（source_issue_scope）が一部だけ（partial）で、SourceIssueNumber が
	// 課題の取り込み元の Issue の番号と同じとき true。invoker は、固定の節「取り込み元の Issue」に「閉じない」の行を足すかを
	// この値だけで決める（規則は core が持つ）。
	KeepSourceIssueOpen bool
	// Invocation は形態 plugin の操作の invocation の差し込みを埋めた文字列
	// （形態 brief、または invocation が無い操作は空）。
	Invocation string
	// IsResume が true なら、SessionID は再開元のセッションの ID で、`--resume` で起動する
	// （Brief・Invocation・Decider は使わない。固定の文面と ResumeAnswer・ResumeBranch を渡す）。
	IsResume bool
	// ResumeKind は IsResume のとき、渡す固定の文面の種類。
	ResumeKind ResumeKind
	// ResumeAnswer は ResumeKind が answer のときの人間の回答、ResumeQuestion はその保留の問い。
	// ResumeFeedback は ResumeKind が rework のときの J5 の差し戻しの指摘。
	ResumeAnswer   string
	ResumeQuestion string
	ResumeFeedback string
	// ResumeBranch は再開のブリーフに書く、報告のブランチ名（無ければ空）。
	ResumeBranch string
	// HumanRejections は完了確認で人間が差し戻した理由を整形した文（日付つき・古い順）。差し戻しが
	// 無ければ空。新しいセッションの起動（J3 のブリーフの外）にも再開にも、種類に依らず渡す。
	// J3 の出力に任せず、invoker が標準入力へ機械的に差し込む。
	HumanRejections string
	// ResumeProblem は ResumeKind が interrupted で、再開元の run が子の報告の不備
	// （invalid_output）で終わったときの、不備の理由（無ければ空）。
	ResumeProblem string
	// SpecDraft は、下書きをリポジトリへ入れるタスクへ渡す仕様の下書きの全文（ほかのタスクは空）。invoker が標準入力の
	// データの区画（SpecDraftSectionLabel）に入れる。再開の起動にも渡す。
	SpecDraft string
}

// DelegationInvoker は core が定義する、委譲の起動 1 回の実行の IF
// （internal/invoker.Launcher が実装する）。結果の判別・費用の抽出は
// JudgmentInvoker と同じ形（JudgmentLaunchOutput）で返す。
type DelegationInvoker interface {
	InvokeDelegation(ctx context.Context, in DelegateLaunchInput) (JudgmentLaunchOutput, error)
}

// historyReads は起動の履歴を読む範囲。数えるだけ（countOnly）なら出力を絞り、そうでなければ nil（全部読む）。
// 起動するタスクが 1 つに決まっているときは（taskID が 0 でないとき）、そのタスクの履歴だけを必要な分読む。
func (in DelegateInput) historyReads(planVersion int, taskID int64) *historyReads {
	if !in.countOnly {
		return nil
	}
	r := &historyReads{planVersion: int64(planVersion), taskID: taskID}
	if in.AgentDecl != nil {
		r.reworkLimit = in.AgentDecl.ReworkLimit
	}
	return r
}

// DelegateInput は Store.RunDelegation の入力。
type DelegateInput struct {
	// requeuedSpecDrafts は、この呼び出しの状態の確認で下書きづくりの記録を実行待ちへ戻した課題。次の回かサイクルで始める。
	requeuedSpecDrafts map[int64]bool
	// leaveSpecDrafts は、下書きづくりを始めず、下書きの実行も読まない（計画の側の分）。
	leaveSpecDrafts bool
	// countOnly が真なら、サイクルを回すと進むものの数え（runnableDelegationParts）だけが呼んでいる。件数に要らない
	// 実行の出力・誤りの全文を読まない（判定の規則は起動の側と同じ関数）。
	countOnly bool
	// liveConn が真なら、委譲の候補を決めるときとタスクを始めるときに、form: flow の委譲先の操作の並びを読み直す（周の段だけが立てる）。
	liveConn bool
	// ChallengeID が非 nil なら、その課題 1 件だけを対象にする（ID を指定した個別の
	// 操作。状態の条件は適用し、上流の状態による除外は適用しない）。nil なら、
	// 進行中で承認済みの計画を持ち、終了していない run を持たない課題すべてを、
	// 優先度→ID の昇順に処理する。
	ChallengeID *string
	AgentDecl   *AgentDeclaration
	ConnDecl    *ConnectorsDeclaration
	// Judgment は J3 の起動、Delegate は委譲の起動の実行者。
	Judgment JudgmentInvoker
	Delegate DelegationInvoker
	// Contract は form: cli の接続ツールの契約のコマンドの起動。cli 形態の操作の計画の委譲と、終わっていない契約の run の
	// 状態の確認（周の先頭）に使う。nil なら契約の run は読まず、cli 形態の操作の計画は ErrValidation になる。
	Contract ContractClient
	// Upstream は J3 の起動の直前の上流の取得（取り込み元の対応の無い課題では呼ばれない）。
	Upstream UpstreamThreadSource
	// Git はスロットの作業ツリーの検査と払い出しの口。
	Git SlotGit
	// Reconcile は委譲の後の照合が呼ぶ、リモートのブランチと head ブランチの PR の取得
	// （GET だけ）。
	Reconcile UpstreamBranchSource
	// Checks・Compare は、統合先を使う課題のタスクの実行へ「入れてよい」を返す前の確かめに使う上流の取得の口（GET だけ。nil なら確かめられない）。
	Checks  UpstreamCheckSource
	Compare UpstreamCompareSource
	// CycleID はこの操作が属する周（BeginCycle が返した ID）。空は ErrValidation。
	CycleID string
	// Cycle が非 nil なら、枠超過の状態をこの JudgmentCycle と共有する。
	Cycle *JudgmentCycle
}

// DelegateResult は Store.RunDelegation の出力。Items の Outcome は、委譲の run が
// succeeded のときの報告の結末（completed|questions|blocked）。Status は、照合が課題の
// 状態を変えたときのその状態（変えなければ nil）。
type DelegateResult = JudgmentAutoResult

// errDelegationNotEligible は、スロットを割り当てる直前に読み直した課題が、委譲の
// 対象でなくなっていた（進行中でなくなった）ことを表す。
var errDelegationNotEligible = fmt.Errorf("%w: the challenge is no longer in progress", ErrInvalidTransition)

// approvedPlan は課題の承認済みの計画（最後に承認された版）。HasSpec は構造化した出力
// （J2 の出力）を持つか（人が `plan --file` で登録した計画は持たない）。
type approvedPlan struct {
	Version int
	Body    string
	Spec    string
	HasSpec bool
}

// delegationContext は 1 件の委譲の起動の前に読む、課題と承認済みの計画と宣言の事実。
type delegationContext struct {
	Challenge Challenge
	// Agent は宣言の agent（保留を作るときに宣言の supervisor を見るために持つ。nil は宣言の既定と同じ扱い）。
	Agent *AgentDeclaration
	Plan  approvedPlan
	// Task は起動するタスク（課題の task の行のうち状態が pending か in_progress の、ちょうど 1 個）。
	// 対象のリポジトリと操作・run と保留の task_id・J3 の区画「タスク」はこのタスクのもの。
	Task  Task
	Holds []Hold
	// Rejections は完了確認での差し戻しの理由（古い順。無ければ空）。
	Rejections []CompletionRejection
	Binding    *sourceBinding
	// SourceIssueScope は課題の列 source_issue_scope（承認した計画の値。記録が無ければ nil）。
	SourceIssueScope *string
	// TaskSource は Task の実行へ渡す取り込み元（差し込みの値。決め方は resolveTaskSourceBinding）。渡さないとき nil。
	TaskSource *sourceBinding
	Validated  *j2ValidatedOutput
	Repo       ConnectorRepo
	Connector  Connector
	Operation  ConnectorOperation
	// ImplBudgetMicros は実装の委譲に渡す上限額・予約額（その計画の版の実装枠の残り）。
	// ReviewBudgetMicros はレビュー対応枠の残りで、評価額（実装枠の残りと足した額）にだけ使う。
	ImplBudgetMicros   int64
	ReviewBudgetMicros int64
	Decider            Decider
	DeciderRow         int
	Invocation         string
	// Resume が非 nil なら `--resume` で起動する（J3 は呼ばない）。LimitHit が非 nil なら
	// 連続失敗の上限に達しており、委譲を起動しない。
	Resume   *resumePlan
	LimitHit *failureLimitHit
	// ReworkHit が非 nil なら差し戻しの上限に達しており、委譲を起動しない。
	ReworkHit *reworkLimitHit
	// ResumeBranchPushed は Resume のブランチがリモートにあるか（再開のスロットの選び方に使う）。
	ResumeBranchPushed bool
	// Reopen は、課題が本番反映のやり直しで完了から戻されたあと、まだ委譲していないときの戻した記録（#485）。
	Reopen *reopenNote
	// Follow は再開でない新しい委譲（Resume が nil）が追従する、同じ課題の前の委譲のブランチと
	// スロット（worktree のスロットのときだけ読む。無ければ nil で base へ揃える。#526）。
	Follow *followBranch
	// Previous は、計画を作り直した後の最初の委譲に渡す、前の計画の成果物（接続先の成果物。変更の提案・作業ブランチ）。無ければ nil。
	Previous *previousDeliverable
	// SpecSection は起動するタスクの仕様の文書の節。NeedsSpecDraft は下書きをリポジトリへ入れるタスクか。SpecDraft は
	// 起動するタスクを選ぶときに読み直した下書きの全文。
	SpecSection    specTaskSection
	NeedsSpecDraft bool
	SpecDraft      string
}

// estimateMicros は周の上限の評価額（実装枠の残り ＋ レビュー対応枠の残り）。`--max-budget-usd` と
// 予約額には実装枠の残りだけを使う（ImplBudgetMicros）。
func (dc *delegationContext) estimateMicros() int64 {
	return dc.ImplBudgetMicros + dc.ReviewBudgetMicros
}

// planGap は、承認済みの計画を引けなかった理由（引けたときは空）。
type planGap string

const (
	planGapNone        planGap = ""
	planGapNoApproval  planGap = "no_approval"
	planGapNoVersion   planGap = "no_plan_version"
	planGapPlanMissing planGap = "plan_missing"
	planGapNoSpec      planGap = "no_spec"
)

// lookupApprovedPlan は challengeID の承認済みの計画を、計画の承認が記録した計画の版
// （approval.plan_version。課題の版の target_version ではない）で引く。引けなければ理由を返す
// （推測で計画を割り当てない）。detail は人が読む補足（引けたときは空）。
func lookupApprovedPlan(ctx context.Context, tx *sql.Tx, challengeID int64) (p approvedPlan, gap planGap, detail string, err error) {
	approvals, err := loadApprovals(ctx, tx, challengeID)
	if err != nil {
		return approvedPlan{}, planGapNone, "", err
	}
	var last *Approval
	for i := range approvals {
		if approvals[i].Kind == ApprovalKindPlan && approvals[i].Decision == ApprovalDecisionApproved {
			last = &approvals[i]
		}
	}
	if last == nil {
		return approvedPlan{}, planGapNoApproval, "計画の承認が無い", nil
	}
	if last.PlanVersion == nil || *last.PlanVersion <= 0 {
		return approvedPlan{}, planGapNoVersion, "承認に計画の版が無い（課題の作り直しが必要）", nil
	}
	plans, err := loadPlans(ctx, tx, challengeID)
	if err != nil {
		return approvedPlan{}, planGapNone, "", err
	}
	for _, pl := range plans {
		if pl.Version == *last.PlanVersion {
			ap := approvedPlan{Version: pl.Version, Body: pl.Body}
			if pl.Spec != nil {
				ap.Spec, ap.HasSpec = *pl.Spec, true
			}
			return ap, planGapNone, "", nil
		}
	}
	return approvedPlan{}, planGapPlanMissing, fmt.Sprintf("承認が指す計画の版 %d が無い", *last.PlanVersion), nil
}

// planUnavailableError は、計画の承認が済んでいるのに承認済みの計画を引けないことを表す
// （ErrValidation として扱える。Detail は人が読む理由）。run・verify の個別の操作の
// エラーと、周の not_started の Detail が同じ文言を使う。
type planUnavailableError struct{ Detail string }

func (e *planUnavailableError) Error() string {
	return "core: validation failed: approved plan unavailable: " + e.Detail
}

func (e *planUnavailableError) Is(target error) bool { return target == ErrValidation }

// loadApprovedPlanAnySpec は challengeID の承認済みの計画（計画の承認が記録した計画の版の計画）を、
// 構造化した出力の有無を問わずに返す。承認が無い・計画の版が無い・版の計画が無いときは ok=false。
func loadApprovedPlanAnySpec(ctx context.Context, tx *sql.Tx, challengeID int64) (approvedPlan, bool, error) {
	p, gap, _, err := lookupApprovedPlan(ctx, tx, challengeID)
	if err != nil || gap != planGapNone {
		return approvedPlan{}, false, err
	}
	return p, true, nil
}

// loadApprovedPlan は loadApprovedPlanAnySpec のうち、構造化した出力を持つ計画だけを返す
// （委譲は構造化した出力のない計画を扱えない）。
func loadApprovedPlan(ctx context.Context, tx *sql.Tx, challengeID int64) (approvedPlan, bool, error) {
	p, ok, err := loadApprovedPlanAnySpec(ctx, tx, challengeID)
	if err != nil || !ok || !p.HasSpec {
		return approvedPlan{}, false, err
	}
	return p, true, nil
}

// selectDelegationTargets は ID を省略した `run` の対象の課題の内部整数 ID を、優先度→ID の
// 昇順で返す。対象は進行中で、構造化した出力を持つ承認済みの計画があり、終了していない run を
// 持たず、取り込み元の食い違いで外れない（challengeAutoExclusion。外した課題は skipped に理由つきで
// 返す。#440）課題。
// 計画の承認が済んでいるのに計画を引けない（承認に計画の版が無い・版の計画が無い・構造化した
// 出力が無い）課題は、黙って除外せず skipped に理由つきで返す。
func selectDelegationTargets(ctx context.Context, tx *sql.Tx) (out []int64, skipped []NotStarted, err error) {
	t, err := selectDelegationTargetsFor(ctx, tx, "", nil)
	return t.Targets, t.Skipped, err
}

// delegationTargets は selectDelegationTargetsFor の結果。
type delegationTargets struct {
	// Targets は委譲の対象の課題の内部整数 ID（優先度→ID の昇順）。
	Targets []int64
	// Skipped は対象から外した課題・タスクの、起動しなかった理由。
	Skipped []NotStarted
	// Blocked は進めようが無く、保留にする課題（課題の ID と保留の問い）。
	Blocked []blockedChallenge
}

// blockedChallenge は tasks_blocked の保留にする課題。
type blockedChallenge struct {
	ChallengeID string
	Question    string
}

// selectDelegationTargetsFor は selectDelegationTargets の、委譲先の宣言 conn（nil なら、委譲先の形による判定をしない）を
// 受け取り、進めようが無い課題も返す版。統合先を使う課題は、終わっていない実行をタスクの単位で見る（課題の単位では見ない）。
func selectDelegationTargetsFor(ctx context.Context, tx *sql.Tx, workspace string, conn *ConnectorsDeclaration) (out delegationTargets, err error) {
	// 進行中の課題と、タスクを止める保留だけが開いている対応待ちの課題（保留が結び付くタスク以外を進める）。
	challenges, err := loadChallengesWithProceedableTasks(ctx, tx)
	if err != nil {
		return out, err
	}
	deps, err := evaluateDependencies(ctx, tx)
	if err != nil {
		return out, err
	}
	for _, ch := range challenges {
		cid, ok := parseChallengeID(ch.ID)
		// P4 は自動では委譲しない。計画の承認済みの課題が後から P4 になった場合も止まる
		// （理由を残さず外す。ID を指定した run は通る）。
		if !ok || !cycleScopeAllows(ctx, cid) || priorityStopsAuto(ch.Priority) {
			continue
		}
		integ, err := challengeUsesIntegration(ctx, tx, cid)
		if err != nil {
			return out, err
		}
		if integ == nil || !*integ {
			active, err := challengeHasActiveRun(ctx, tx, cid)
			if err != nil {
				return out, err
			}
			if active {
				continue
			}
		}
		ex, err := challengeAutoExclusion(ctx, tx, cid)
		if err != nil {
			return out, err
		}
		if ex != nil {
			out.Skipped = append(out.Skipped, *ex)
			continue
		}
		p, gap, detail, err := lookupApprovedPlan(ctx, tx, cid)
		if err != nil {
			return out, err
		}
		switch {
		case gap == planGapNoApproval:
			continue
		case gap != planGapNone:
			out.Skipped = append(out.Skipped, NotStarted{ChallengeID: ch.ID, Reason: NotStartedPlanUnavailable, Detail: detail})
			continue
		case !p.HasSpec:
			out.Skipped = append(out.Skipped, NotStarted{ChallengeID: ch.ID, Reason: NotStartedPlanUnavailable,
				Detail: "承認済みの計画に構造化した出力が無い（人が登録した計画は委譲できない）"})
			continue
		}
		if ns := dependencyNotStarted(deps, ch.ID, cid); ns != nil {
			out.Skipped = append(out.Skipped, *ns)
			continue
		}
		// 起動できるタスクと統合先の使用（計画の検査より先。計画の構造化した出力ではなくタスクの行で決める）。
		sel, err := selectLaunchTasks(ctx, tx, workspace, conn, ch.ID, cid)
		if err != nil {
			return out, err
		}
		out.Skipped = append(out.Skipped, sel.NotStarted...)
		if sel.Blocked != "" {
			out.Blocked = append(out.Blocked, blockedChallenge{ChallengeID: ch.ID, Question: sel.Blocked})
			out.Skipped = append(out.Skipped, tasksBlockedNotStarted(ch.ID))
			continue
		}
		if len(sel.Tasks) > 0 {
			out.Targets = append(out.Targets, cid)
		}
	}
	return out, nil
}

// tasksBlockedNotStarted は、進めようが無く保留にした課題の、起動しなかった理由。
func tasksBlockedNotStarted(challengeID string) NotStarted {
	return NotStarted{ChallengeID: challengeID, Reason: NotStartedNoTasks, Detail: "進めるタスクが無いので、課題を保留にした"}
}

// holdTasksBlocked は課題が進行中なら、進めようが無いことを理由（tasks_blocked）に、保留にする（原因の run は無い。
// 保留はどのタスクにも結び付けない）。進行中でなければ何もしない（偽）。
func (s *Store) holdTasksBlocked(ctx context.Context, challengeID, question string) (bool, error) {
	actor, err := s.resolveActor()
	if err != nil {
		return false, err
	}
	_, err = s.runTransition(ctx, runTransitionParams{
		actor: actor, channel: ChannelInvoker, verification: VerificationNone, id: challengeID, op: OpHold, preceding: NoStatus,
	}, func(ctx context.Context, tc *transitionCtx) error {
		if tc.current.Status != StatusInProgress {
			return errReconcileNotEligible
		}
		return s.insertHoldWithOccurrence(ctx, tc, question, holdReasonTasksBlocked, "")
	})
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, errReconcileNotEligible) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// fillInvocation は操作の invocation の差し込み（閉集合の 4 つ）を埋める。
func fillInvocation(invocation string, challengeID string, sb *sourceBinding) (string, error) {
	return fillInvocationWith(invocation, challengeID, sb, false)
}

// fillInvocationWith は fillInvocation の、取り込み元が無いときに取り込み元の差し込みを空の文字列で埋める道（emptySource）を
// 持つ版。取り込み元があるときは emptySource に関わらず、その値を差し込む。
func fillInvocationWith(invocation string, challengeID string, sb *sourceBinding, emptySource bool) (string, error) {
	out := strings.ReplaceAll(invocation, "{challenge_id}", challengeID)
	if invocationNeedsSource(out) {
		if sb == nil {
			if !emptySource {
				return "", fmt.Errorf("%w: the operation needs the source issue but the challenge has none", ErrValidation)
			}
			return strings.NewReplacer("{issue_number}", "", "{issue_url}", "", "{external_key}", "").Replace(out), nil
		}
		_, number, ok := parseExternalKey(sb.ExternalKey)
		if !ok {
			return "", fmt.Errorf("%w: malformed external_key %q", ErrValidation, sb.ExternalKey)
		}
		out = strings.ReplaceAll(out, "{issue_number}", fmt.Sprintf("%d", number))
		out = strings.ReplaceAll(out, "{issue_url}", sb.URL)
		out = strings.ReplaceAll(out, "{external_key}", sb.ExternalKey)
	}
	return out, nil
}

// loadDelegationContext は ch の委譲の前提を読む。承認済みの計画に構造化した出力が無い・
// 宣言と突き合わせて不正なら ErrValidation（人が登録した計画は委譲できない）。
func (s *Store) loadDelegationContext(ctx context.Context, in DelegateInput, ch Challenge) (*delegationContext, error) {
	return s.loadDelegationContextForTask(ctx, in, ch, 0)
}

// loadDelegationContextForTask は loadDelegationContext の、起動するタスク（内部整数 ID）を決める版。taskID が 0 なら、
// 起動できるタスクがちょうど 1 個の課題として、そのタスクを起動する。0 でなければ、そのタスクを起動する
// （課題のタスクで、起動できる状態〔pending・in_progress〕でなければ ErrValidation）。
func (s *Store) loadDelegationContextForTask(ctx context.Context, in DelegateInput, ch Challenge, taskID int64) (*delegationContext, error) {
	return s.loadDelegationContextWith(ctx, in, ch, taskID, true)
}

// loadDelegationContextWith は loadDelegationContextForTask の本体。checkRunLimit が真のとき、承認済みの計画の実装の枠を
// いまの 1 回の実行の上限と比べ、超えていれば *planRunLimitError を返す。同じ委譲の中で子の問いに答えた後の再開は、
// 動いているタスクの続きなので、偽にして下げた上限で止めない。
func (s *Store) loadDelegationContextWith(ctx context.Context, in DelegateInput, ch Challenge, taskID int64, checkRunLimit bool) (*delegationContext, error) {
	cid, ok := parseChallengeID(ch.ID)
	if !ok {
		return nil, ErrNotFound
	}
	dc := &delegationContext{Challenge: ch, Agent: in.AgentDecl}
	// 枠の決め方と比べに使う宣言は、起動 1 件ごとに読み直した写し。同じ委譲の中の再開（checkRunLimit が偽）は始めの写しのまま。
	decl := in.AgentDecl
	if checkRunLimit {
		decl = s.liveDeclaration(in.AgentDecl)
	}
	var override *planBudgetOverride
	var spend bucketSpend
	var history *launchHistory
	var doneCovers map[string]bool
	var planOK bool
	var unavailable error
	var tasks []Task
	var taskRem bucketRemaining
	var taskRemOK bool
	var limitFacts planRunLimitFacts
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		p, gap, detail, err := lookupApprovedPlan(ctx, tx, cid)
		if err != nil {
			return err
		}
		if gap != planGapNone && gap != planGapNoApproval {
			unavailable = &planUnavailableError{Detail: detail}
		}
		ok := gap == planGapNone && p.HasSpec
		dc.Plan, planOK = p, ok
		if !ok {
			return nil
		}
		if tasks, err = loadTasksToLaunch(ctx, tx, cid, taskID); err != nil {
			return err
		}
		if dc.Holds, err = loadHolds(ctx, tx, cid); err != nil {
			return err
		}
		if dc.Rejections, err = loadCompletionRejections(ctx, tx, cid); err != nil {
			return err
		}
		if dc.Reopen, err = loadReopenNote(ctx, tx, cid); err != nil {
			return err
		}
		if dc.Previous, err = loadPreviousDeliverable(ctx, tx, cid, int64(p.Version)); err != nil {
			return err
		}
		if dc.Binding, err = loadSourceBindingByChallengeID(ctx, tx, cid); err != nil {
			return err
		}
		if dc.SourceIssueScope, err = challengeSourceIssueScope(ctx, tx, cid); err != nil {
			return err
		}
		if len(tasks) == 1 {
			if dc.TaskSource, err = loadTaskSourceBinding(ctx, tx, cid, taskIDPtr(&tasks[0])); err != nil {
				return err
			}
		}
		if override, err = loadPlanBudgetOverride(ctx, tx, cid, int64(p.Version)); err != nil {
			return err
		}
		if spend, err = loadBucketSpend(ctx, tx, cid, int64(p.Version)); err != nil {
			return err
		}
		// 起動するタスクの枠の残りは、そのタスクの枠と、そのタスクが使った額で決める（同じ課題のほかのタスクが使った額は引かない）。
		if len(tasks) == 1 {
			if tid, ok := parseTaskID(tasks[0].ID); ok {
				bs, err := loadTaskBudgets(ctx, tx, cid, decl)
				if err != nil {
					return err
				}
				for _, tb := range bs {
					if tb.TaskID == tid && tb.Known {
						if taskRem, err = taskRemaining(ctx, tx, cid, tb, bs); err != nil {
							return err
						}
						taskRemOK = true
					}
				}
			}
		}
		if limitFacts, err = loadPlanRunLimitFacts(ctx, tx, cid, int64(p.Version)); err != nil {
			return err
		}
		all, err := listTasks(ctx, tx, cid)
		if err != nil {
			return err
		}
		if doneCovers, err = planDoneTaskCovers(ctx, tx, cid, all); err != nil {
			return err
		}
		if len(tasks) == 1 {
			// 壊れた一覧は、下の計画の検査が断る。
			if list, perr := loadPlanAcceptanceCriteria(p.Spec); perr == nil {
				dc.SpecSection = specTaskSectionFor(list, tasks[0], all)
				dc.NeedsSpecDraft = landsSpecDraft(list, tasks[0])
			}
		}
		// 数えるだけの呼び出し（countOnly）は、起動の形の判定が見ない出力・誤りを読まない。
		var historyTask int64
		if len(tasks) == 1 {
			historyTask = taskIntID(&tasks[0])
		}
		history, err = loadLaunchHistoryWith(ctx, tx, cid, in.historyReads(p.Version, historyTask))
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	if !planOK {
		if unavailable != nil {
			return nil, unavailable
		}
		return nil, fmt.Errorf("%w: the challenge has no approved plan with a structured spec", ErrValidation)
	}

	validated, ok := validateJ2Output([]byte(dc.Plan.Spec), j2ValidationContext{Agent: decl, Conn: in.ConnDecl, HasSource: dc.Binding != nil, SkipFlowReason: true, SkipRunLimit: true, RecheckCriteria: true, DoneCovers: doneCovers})
	if !ok || validated.Verdict != J2VerdictPlan {
		return nil, fmt.Errorf("%w: the approved plan does not match the current declarations", ErrValidation)
	}
	// 起動するタスクはちょうど 1 個（タスクを決めない呼び出しは、起動できるタスクがちょうど 1 個の課題）。
	// 対象のリポジトリと操作はタスクの行のもの。
	if len(tasks) != 1 {
		return nil, fmt.Errorf("%w: the challenge does not have exactly one launchable task", ErrValidation)
	}
	task := tasks[0]
	dc.Task = task
	if checkRunLimit {
		// 実装の枠と 1 回の実行の上限の比べ。1 回の実行の上限は、いまの値を読み直す。
		if err := planRunLimitErrorFor(decidePlanRunLimit(limitFacts, validated, decl), taskIntID(&task)); err != nil {
			return nil, err
		}
	}
	history = history.forTask(task.ID) // 失敗・差し戻し・再開の対象は、このタスクのものだけ
	dc.Validated = validated
	repo, connector := in.ConnDecl.findConnectorRepo(task.Repo)
	if repo == nil || connector == nil {
		return nil, fmt.Errorf("%w: unknown repository %q", ErrValidation, task.Repo)
	}
	dc.Repo, dc.Connector = *repo, *connector
	for _, op := range connector.Operations {
		if op.ID == task.Operation {
			dc.Operation = op
		}
	}
	rem := computeBucketRemaining(applyBudgetOverride(validated.ResolvedImplUSD, validated.ResolvedReviewUSD, override), spend)
	if taskRemOK {
		rem = taskRem
	}
	dc.ImplBudgetMicros, dc.ReviewBudgetMicros = rem.Impl, rem.Review
	dc.Decider, dc.DeciderRow = DecideDecider(dc.Operation, task.Repo, validated.CrossRepo, validated.RelatedRepos)
	decision := history.decideLaunchFull(dc.Plan.Version, in.AgentDecl)
	dc.Resume, dc.LimitHit, dc.ReworkHit = decision.Resume, decision.LimitHit, decision.ReworkHit
	// 費用が取れない失敗の後の再開に限り、失敗前の実装枠の残りを上限に 1 回だけ起動を許す。
	// 人間が flywheel budget で枠を置き直して 1 USD 以上が残っているときは、その額に従う。
	// 履歴はタスクの単位に絞ってあるので、再開の許可もタスクごとに判定する（status の予算切れと同じ規則）。
	dc.ImplBudgetMicros = history.effectiveImplBudget(dc.Plan.Version, decision, dc.ImplBudgetMicros)
	// 数えるだけ（countOnly）は、再開元のブランチ・追いかけるブランチが件数に関わらないので、出力を読まない。
	if !in.countOnly && dc.Resume != nil {
		err := s.db.Read(ctx, func(tx *sql.Tx) error {
			b, err := loadRunBranch(ctx, tx, dc.Resume.Target, in.ConnDecl.HumanQuestionKinds, dc.Repo.DefaultBranch)
			dc.Resume.Branch = b
			return err
		})
		if err = classifyReadWriteErr(err); err != nil {
			return nil, err
		}
	} else if !in.countOnly && dc.Repo.Slots.Provider == string(slotProviderWorktree) {
		err := s.db.Read(ctx, func(tx *sql.Tx) error {
			f, err := loadFollowBranch(ctx, tx, history.Runs, in.ConnDecl.HumanQuestionKinds, dc.Repo.DefaultBranch)
			dc.Follow = f
			return err
		})
		if err = classifyReadWriteErr(err); err != nil {
			return nil, err
		}
	}
	if connector.Form == ConnectorFormPlugin {
		inv, err := fillInvocation(dc.Operation.Invocation, ch.ID, dc.TaskSource)
		if err != nil {
			return nil, err
		}
		dc.Invocation = inv
	}
	return dc, nil
}

// prepareJ3 は J3 の入力（データの区画）を組み立てる。取り込み元の対応のある課題では、
// ここ（J3 の起動の直前）で上流の本文・全コメント・参照先を取得する。読んだ記録は付けない
// （J3 の後も課題の読んだ時点の値は変わらない）。取得に失敗したら NotStarted
// （upstream_fetch_failed）を返し、run を作らない。
func (s *Store) prepareJ3(ctx context.Context, in DelegateInput, dc *delegationContext) ([]JudgmentDataSection, *NotStarted, error) {
	ch := dc.Challenge
	urgency, priority := "", ""
	if ch.Urgency != nil {
		urgency = string(*ch.Urgency)
	}
	if ch.Priority != nil {
		priority = string(*ch.Priority)
	}
	criteria, err := loadPlanAcceptanceCriteria(dc.Plan.Spec)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the approved plan spec is malformed", ErrValidation)
	}
	sections := []JudgmentDataSection{
		{Label: "課題", Content: fmt.Sprintf(
			"タイトル: %s\n\n説明:\n%s\n\n達成条件:\n%s\n\n緊急度: %s\n優先度: %s\n起票者: %s",
			ch.Title, ch.Description, ch.DoneCriteria, urgency, priority, ch.Reporter)},
		{Label: "承認済みの計画の本文", Content: dc.Plan.Body},
		{Label: "承認済みの計画の構造化した出力", Content: dc.Plan.Spec},
		{Label: labelTaskSection, Content: formatBriefTaskSection(dc.Task, criteria, dc.SpecSection)},
	}
	if t := formatCompletionRejectionsSection(dc.Rejections); t != "" {
		sections = append(sections, JudgmentDataSection{Label: CompletionRejectionsSectionLabel, Content: t})
	}
	if t := formatHoldsSection(dc.Holds); t != "" {
		sections = append(sections, JudgmentDataSection{Label: "保留の記録", Content: t})
	}
	if dc.Reopen != nil {
		sections = append(sections, JudgmentDataSection{Label: labelReopenReason, Content: formatReopenSection(dc.Reopen, dc.Repo.DefaultBranch)})
	}
	if dc.Previous != nil {
		sections = append(sections, JudgmentDataSection{Label: labelPreviousDeliverable, Content: formatPreviousDeliverableSection(dc.Previous)})
	}
	if t := formatSourceBindingSection(dc.Binding); t != "" {
		sections = append(sections, JudgmentDataSection{Label: "取り込み元の対応", Content: t})
	}
	if dc.Binding != nil {
		repo, number, ok := parseExternalKey(dc.Binding.ExternalKey)
		if !ok {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedUpstreamFetchFailed,
				Detail: fmt.Sprintf("malformed external_key %q", dc.Binding.ExternalKey)}, nil
		}
		uc, err := FetchUpstreamContext(ctx, in.Upstream, repo, number)
		if err != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedUpstreamFetchFailed, Detail: err.Error()}, nil
		}
		sections = append(sections, buildUpstreamInput(uc).Sections...)
	}
	sections = append(sections,
		JudgmentDataSection{Label: "操作", Content: fmt.Sprintf(
			"リポジトリ: %s\n接続ツール: %s（形態: %s）\n操作の識別子: %s",
			dc.Repo.Name, dc.Connector.ID, dc.Connector.Form, dc.Operation.ID)},
		JudgmentDataSection{Label: "意思決定者", Content: fmt.Sprintf("意思決定者: %s\n該当した行: %d", dc.Decider, dc.DeciderRow)},
	)
	sections = append(sections, memoryIndexSections(s.workspace, in.AgentDecl)...)
	return sections, nil, nil
}

// RunDelegation は `flywheel run [<C-ID>]` の本体（J3 と委譲の起動）。対象の選び方・J3 の
// 入力・出力の検査・意思決定者の判定・スロットの割り当て・委譲の run の記録は core が持ち、
// 呼び出し元（internal/cli）は宣言の読み込み・invoker と取得と git の組み立て・周の開始と
// 終了だけを行う（P2）。
//
//   - in.ChallengeID が非 nil: 進行中でなければ ErrInvalidTransition、終了していない run が
//     あれば ErrRunInProgress、使えるスロットが無ければ ErrSlotUnavailable、周の上限で起動
//     できなければ ErrBudgetExceeded を返す。
//   - in.ChallengeID が nil: 対象を優先度→ID の昇順に順に処理する。枠超過・周の上限・
//     スロットが無い・上流の取得の失敗で起動しなかった課題は NotStarted へ入れる。
func (s *Store) RunDelegation(ctx context.Context, in DelegateInput) (*DelegateResult, error) {
	if in.AgentDecl == nil || in.ConnDecl == nil || in.Judgment == nil || in.Delegate == nil ||
		in.Upstream == nil || in.Git == nil || in.Reconcile == nil || in.CycleID == "" {
		return nil, ErrValidation
	}
	if in.Cycle != nil && in.Cycle.cycleID != in.CycleID {
		return nil, ErrValidation
	}
	// 個別の委譲（flywheel run）は context に側を持たないので、周の記録の側を読む。ID を省いた実行の側の呼び出しは下書きに
	// 触れない。ID を指定した呼び出しは、オーナーの直接の指示なので絞らない。
	if cycleSideOf(ctx) == CycleSideNone && in.ChallengeID == nil {
		side, err := s.sideOfCycle(ctx, in.CycleID)
		if err != nil {
			return nil, err
		}
		in.leaveSpecDrafts = side == CycleSideExec
	}
	// 終わっていない契約の run（form: cli）の状態を読んで進める。1 件の読みの失敗は run に記録され、委譲は続ける。
	// ストアの失敗は返す。それ以外の失敗は、周を止めずに、その課題の not_started（in_progress）として結果に見えるようにする。
	pollNotStarted, err := s.pollDelegationRuns(ctx, &in)
	if err != nil {
		return nil, err
	}
	// 委譲の前の確かめが通らずに立てた保留を確かめ直し、定義が直っていれば閉じる（閉じた課題・タスクは、この後の選びで委譲を始める）。
	if in.Contract != nil {
		if _, err := s.recheckFlowDefinitionHolds(ctx, in.Contract, in.AgentDecl, in.ConnDecl, in.ChallengeID); err != nil {
			return nil, err
		}
	}
	res, err := s.runDelegationAfterPoll(ctx, in)
	if err != nil {
		return nil, err
	}
	res.NotStarted = append(pollNotStarted, res.NotStarted...)
	return res, nil
}

// pollDelegationRuns は終わっていない契約の run の状態を読んで進め、読めなかったものを not_started にして返す。実行待ちへ戻した
// 下書きづくりは in へ残す。context に周の側があれば、その側が受け持つ実行だけを読む（PollContractRuns）。
func (s *Store) pollDelegationRuns(ctx context.Context, in *DelegateInput) ([]NotStarted, error) {
	if in.Contract == nil {
		return nil, nil
	}
	reports, err := s.PollContractRuns(ctx, ContractPollInput{
		ChallengeID: in.ChallengeID, AgentDecl: in.AgentDecl, ConnDecl: in.ConnDecl, Client: in.Contract, CycleID: in.CycleID, Reconcile: in.Reconcile,
		Judgment: in.Judgment, Cycle: in.Cycle, Checks: in.Checks, Compare: in.Compare, Git: in.Git,
		leaveSpecRuns: in.leaveSpecDrafts,
	})
	if errors.Is(err, ErrStoreError) {
		return nil, err
	}
	var notStarted []NotStarted
	for _, r := range reports {
		if r.requeuedSpecDraft != 0 {
			if in.requeuedSpecDrafts == nil {
				in.requeuedSpecDrafts = map[int64]bool{}
			}
			in.requeuedSpecDrafts[r.requeuedSpecDraft] = true
		}
		if r.Result != RunResultSucceeded && !r.Held {
			notStarted = append(notStarted, NotStarted{ChallengeID: r.ChallengeID, Reason: NotStartedInProgress,
				Detail: fmt.Sprintf("接続ツールの run の状態を読めなかった（失敗の種類: %s。詳細: %s）", r.Result, r.Error)})
		}
	}
	return notStarted, nil
}

// runDelegationAfterPoll は RunDelegation の、契約の run の状態の読みより後の本体。
func (s *Store) runDelegationAfterPoll(ctx context.Context, in DelegateInput) (*DelegateResult, error) {
	if in.liveConn {
		in.ConnDecl = s.liveConnectors(in.ConnDecl)
	}
	// 下書きづくりを始める（承認なし。タスクの起動より先）。ID を指定した呼び出しで対象があれば、ここで終える。
	// 実行の側の周は始めない（計画の側の周が受け持つ）。
	specs, specHandled := &DelegateResult{}, false
	var err error
	if cycleSideOf(ctx) != CycleSideExec && !in.leaveSpecDrafts {
		if specs, specHandled, err = s.startSpecDrafts(ctx, in); err != nil {
			return nil, err
		}
	}
	if in.ChallengeID != nil && specHandled {
		return specs, nil
	}
	// 統合先を使う課題の、全部のタスクが済んだときの上げる依頼を始める（タスクの起動より先。始めた課題は、タスクの起動の対象にならない）。
	reflects, handled, err := s.startIntegrationReflects(ctx, in)
	if err != nil {
		return nil, err
	}
	if in.ChallengeID != nil && handled {
		return reflects, nil
	}
	res, err := s.runDelegationTasks(ctx, in)
	if err != nil {
		return nil, err
	}
	res.Items = append(append(specs.Items, reflects.Items...), res.Items...)
	res.NotStarted = append(append(specs.NotStarted, reflects.NotStarted...), res.NotStarted...)
	return res, nil
}

// runDelegationTasks は runDelegationAfterPoll の、タスクの起動の部分。
func (s *Store) runDelegationTasks(ctx context.Context, in DelegateInput) (*DelegateResult, error) {
	if in.ChallengeID != nil {
		ch, err := s.loadChallengeForAuto(ctx, *in.ChallengeID)
		if err != nil {
			return nil, err
		}
		cid, _ := parseChallengeID(ch.ID)
		if ch.Status != StatusInProgress {
			// タスクを止める保留だけが開いている課題は、保留が結び付くタスク以外を進める（起動するタスクの選びで外す）。
			var proceedable bool
			if err := s.db.Read(ctx, func(tx *sql.Tx) error {
				var err error
				proceedable = ch.Status == StatusAwaitingHuman
				if proceedable {
					proceedable, err = challengeHasOnlyTaskHolds(ctx, tx, cid)
				}
				return err
			}); err != nil {
				return nil, classifyReadWriteErr(err)
			}
			if !proceedable {
				return nil, ErrInvalidTransition
			}
		}
		var active bool
		err = s.db.Read(ctx, func(tx *sql.Tx) error {
			// 統合先を使う課題は、終わっていない実行をタスクの単位で見る（起動できるタスクを選ぶ所で見る）。
			if integ, err := challengeUsesIntegration(ctx, tx, cid); err != nil || (integ != nil && *integ) {
				return err
			}
			a, err := challengeHasActiveRun(ctx, tx, cid)
			active = a
			return err
		})
		if err = classifyReadWriteErr(err); err != nil {
			return nil, err
		}
		if active {
			return nil, ErrRunInProgress
		}
		// 完了の照合が取得の失敗で終わった課題は、子を起動せず照合だけをやり直す（#487）。
		retries, _, err := s.splitReconcileRetries(ctx, []int64{cid})
		if err != nil {
			return nil, err
		}
		if len(retries) == 1 {
			item, ns, err := s.retryReconciliation(ctx, in, *ch, retries[0])
			if err != nil {
				return nil, err
			}
			res := &DelegateResult{}
			appendDelegateOutcome(res, item, ns)
			return res, nil
		}
		if reason, err := s.ensureChallengeIssue(ctx, in, cid); err != nil {
			return nil, err
		} else if reason != "" {
			return &DelegateResult{NotStarted: []NotStarted{{ChallengeID: ch.ID, Reason: NotStartedIssueCreationPending, Detail: reason}}}, nil
		}
		ch, err = s.loadChallengeForAuto(ctx, *in.ChallengeID)
		if err != nil {
			return nil, err
		}
		return s.runSingleDelegation(ctx, in, *ch)
	}

	var selected delegationTargets
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		selected, err = selectDelegationTargetsFor(ctx, tx, s.workspace, in.ConnDecl)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	targetIDs, skipped := selected.Targets, selected.Skipped
	// 進めようが無い課題は、保留にする（理由 tasks_blocked）。
	for _, b := range selected.Blocked {
		if _, err := s.holdTasksBlocked(ctx, b.ChallengeID, b.Question); err != nil {
			return nil, err
		}
	}
	// 完了の照合が取得の失敗で終わった課題は、委譲の対象から外し、子を起動せず照合だけをやり直す
	// （#487。優先度→ID の順）。
	retries, targetIDs, err := s.splitReconcileRetries(ctx, targetIDs)
	if err != nil {
		return nil, err
	}
	retried := &DelegateResult{}
	for _, p := range retries {
		ch, err := s.loadChallengeForAuto(ctx, formatChallengeID(p.ChallengeID))
		if err != nil {
			return nil, err
		}
		item, ns, err := s.retryReconciliation(ctx, in, *ch, p)
		if err != nil {
			return nil, err
		}
		appendDelegateOutcome(retried, item, ns)
	}
	ready := targetIDs[:0]
	for _, cid := range targetIDs {
		reason, err := s.ensureChallengeIssue(ctx, in, cid)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			skipped = append(skipped, NotStarted{ChallengeID: formatChallengeID(cid), Reason: NotStartedIssueCreationPending, Detail: reason})
			continue
		}
		ready = append(ready, cid)
	}
	targetIDs = ready
	jc := in.Cycle
	if jc == nil {
		jc = NewJudgmentCycle(in.CycleID)
	}
	plan, err := s.planDelegation(ctx, in, targetIDs)
	if err != nil {
		return nil, err
	}
	res, err := s.executePlan(ctx, in, jc, plan)
	if err != nil {
		return nil, err
	}
	res.NotStarted = append(append(append(skipped, retried.NotStarted...), plan.notStarted...), res.NotStarted...)
	res.Items = append(retried.Items, res.Items...)
	return res, nil
}

func appendDelegateOutcome(r *DelegateResult, item *JudgmentAutoItem, notStarted *NotStarted) {
	if notStarted != nil {
		r.NotStarted = append(r.NotStarted, *notStarted)
	}
	if item != nil {
		r.Items = append(r.Items, *item)
	}
}

// delegateOne は課題 1 件の J3 と委譲を実行する。jc が非 nil なら周の枠超過・上限・スロットの
// 不足を NotStarted で返し、nil（ID を指定した個別の操作）ならエラーで返す。item と
// notStarted はどちらか一方だけが非 nil（エラー時は両方 nil）。
func (s *Store) delegateOne(ctx context.Context, in DelegateInput, jc *JudgmentCycle, ch Challenge, run *delegateRun) (*JudgmentAutoItem, *NotStarted, error) {
	// もう片方の側の利用上限の印は、ID を指定した操作でも、起動しなかった理由として返す。
	// 子の問いに答えた後の再開（2 回目以降）は、動いているタスクの続きなので、1 回の実行の上限との比べを掛けない。
	resumed := false
	once := func() (*JudgmentAutoItem, *NotStarted, error) {
		item, ns, err := s.delegateOnce(ctx, in, jc, ch, run, !resumed)
		if errors.Is(err, errHaltedByOtherSideRateLimit) {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedRateLimited}, nil
		}
		// 実装の枠が 1 回の実行の上限を超えて始めないときは、周の中では理由を残す（ID を指定した操作は誤りの文で返す）。
		var rl *planRunLimitError
		if jc != nil && errors.As(err, &rl) {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedPlanUnavailable, Detail: rl.Detail}, nil
		}
		return item, ns, err
	}
	item, ns, err := once()
	// J4 が子の問いに全問答えたら、同じ周で子を再開して回答を渡す（再開の回数の上限は J4 の呼び出しの前に確かめる）。
	for i := 0; i <= j4MaxAnswerResumes && err == nil && ns == nil && item != nil && item.j4Answered; i++ {
		resumed = true
		next, nextNS, nextErr := once()
		if nextErr != nil {
			// 1 回目の起動と J4 の回答は記録済み。再開の失敗で操作全体を失敗にせず、次の起動が同じ回答を渡して再開する。
			item.Note = strings.TrimPrefix(item.Note+"; the resume with the answers failed in this cycle ("+nextErr.Error()+")", "; ")
			return item, nil, nil
		}
		if nextNS != nil {
			// 再開を起動できなかった。回答は記録済みで、次の周の起動が同じ回答を渡して再開する。
			item.Note = strings.TrimPrefix(item.Note+"; the resume with the answers is not started in this cycle ("+string(nextNS.Reason)+")", "; ")
			return item, nil, nil
		}
		if next == nil {
			break
		}
		item = next
	}
	return item, ns, err
}

// delegateOnce は delegateOne の 1 回分（J3 または再開の起動と、結果の記録・照合）。
func (s *Store) delegateOnce(ctx context.Context, in DelegateInput, jc *JudgmentCycle, ch Challenge, run *delegateRun, checkRunLimit bool) (*JudgmentAutoItem, *NotStarted, error) {
	if in.liveConn {
		in.ConnDecl = s.liveConnectors(in.ConnDecl)
	}
	cid, _ := parseChallengeID(ch.ID)
	if !cycleScopeAllows(ctx, cid) {
		return nil, nil, ErrValidation
	}
	if jc != nil && jc.RateLimited() {
		return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedRateLimited}, nil
	}
	dc, err := s.loadDelegationContextWith(ctx, in, ch, run.task(), checkRunLimit)
	if err != nil {
		return nil, nil, err
	}

	if dc.LimitHit != nil {
		return s.holdForFailureLimit(ctx, dc, in.CycleID)
	}
	if dc.ReworkHit != nil {
		return s.holdForReworkLimit(ctx, dc, in.CycleID)
	}

	// 実装枠の残りが起動の最小額に満たなければ、J3 の費用を払う前に起動しない。
	if dc.implBudgetExhausted() {
		if jc != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedRunBudget,
				Detail: budgetShortfallDetail(bucketRemaining{Impl: dc.ImplBudgetMicros, Review: dc.ReviewBudgetMicros})}, nil
		}
		return nil, nil, ErrBudgetExceeded
	}

	// 承認したフロー（planned_flow）があるのに委譲先が flow の形でないときは、形によらず（plugin・brief を含む）起動せず保留にする。
	if dc.Task.PlannedFlow != "" && dc.Connector.Form != ConnectorFormFlow {
		err := s.holdPlannedFlowUnrunnable(ctx, ch.ID, dc.Task, &dc.Connector)
		if jc != nil && errors.Is(err, ErrValidation) {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedPlanUnavailable, Detail: err.Error()}, nil
		}
		return nil, nil, err
	}

	// 下書きをリポジトリへ入れるタスクは、起動するタスクを選ぶときに読み直した全文が無ければ起動しない
	// （選んだ後に下書きが変わり、候補を作り直すときに外れた場合）。
	dc.SpecDraft = run.specDraft()
	if dc.NeedsSpecDraft && dc.SpecDraft == "" {
		n := specDraftNotStarted(ch.ID, dc.Task.ID, "読み直した下書きの全文が無い（起動するタスクを選んだ後に、下書きが変わった）")
		return nil, &n, nil
	}

	// form: cli の接続ツールの操作は、claude の子も J3 も起動せず、契約の start を呼んで実行 ID を記録し、その周の委譲を終える。
	if dc.Connector.UsesContractCommands() {
		// 契約の run もスロットは使わないが、同時委譲数（max_parallel_runs）には数える。
		adm, err := run.admitContract(ctx)
		if err != nil {
			if jc != nil && errors.Is(err, ErrSlotUnavailable) {
				return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedSlotUnavailable}, nil
			}
			return nil, nil, err
		}
		defer adm.finish()
		if checkRunLimit {
			if dc, err = s.reloadAfterAdmit(ctx, in, ch, run, dc); err != nil {
				return nil, nil, err
			}
		}
		return s.delegateViaContract(ctx, in, jc, dc, adm)
	}

	// 同時の起動の上限と使えるスロットの枠。空くまで同じ周の中で待つ（J3 の費用を払う前）。
	adm, err := run.admit(ctx, jc)
	if err != nil {
		if jc != nil && errors.Is(err, ErrSlotUnavailable) {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedSlotUnavailable}, nil
		}
		return nil, nil, err
	}
	defer adm.finish()
	// 枠が空くのを待つ間に 1 回の実行の上限が下がったかもしれないので、許可の後にもう一度読み直して比べる。
	if checkRunLimit {
		if dc, err = s.reloadAfterAdmit(ctx, in, ch, run, dc); err != nil {
			return nil, nil, err
		}
	}
	// 待っている間に別のグループが枠超過を記録したかもしれない（--resume は J3 を呼ばないので、
	// ここで確かめ直す）。
	if jc != nil && jc.RateLimited() {
		return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedRateLimited}, nil
	}

	// J3 と実装枠の両方が周の上限に入らないなら、J3 の費用を払う前に起動しない
	// （最終の評価は、スロットの割り当てと同じトランザクションの中で行う）。
	// `--resume` の再開は J3 を呼ばない（子は前の文脈を持つ）。
	// form: plugin は J3 を呼ばず、タスクの文面をそのまま J3 の出力の区画へ入れる（J3 の費用は掛からない）。
	j3Budget := in.AgentDecl.JudgmentBudgetFor(JudgmentJ3)
	isPlugin := dc.Connector.Form == ConnectorFormPlugin
	if dc.Resume != nil || isPlugin {
		j3Budget = 0
	}
	if err := s.checkCycleBudget(ctx, in.CycleID, j3Budget+microsToUSD(dc.estimateMicros())); err != nil {
		if jc != nil && errors.Is(err, ErrBudgetExceeded) {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedCycleBudget}, nil
		}
		return nil, nil, err
	}
	if dc.Resume != nil {
		return s.launchDelegation(ctx, in, jc, dc, "", adm)
	}
	if isPlugin {
		text, err := s.taskDocumentFor(ctx, dc)
		if err != nil {
			return nil, nil, err
		}
		return s.launchDelegation(ctx, in, jc, dc, text, adm)
	}
	sections, notStarted, err := s.prepareJ3(ctx, in, dc)
	if err != nil || notStarted != nil {
		return nil, notStarted, err
	}

	taskID := taskIntID(&dc.Task)
	runIn := RunJudgmentInput{
		ChallengeID:  ch.ID,
		Judgment:     JudgmentJ3,
		MaxBudgetUSD: j3Budget,
		TimeoutSec:   in.AgentDecl.TimeoutSec.Judgment,
		Sections:     sections,
		OutputSchema: j3OutputSchema(),
		Invoker:      in.Judgment,
		TaskID:       &taskID,
	}
	var j3 *RunJudgmentResult
	if jc != nil {
		j3, notStarted, err = jc.RunJudgment(ctx, s, runIn)
		if err != nil || notStarted != nil {
			return nil, notStarted, err
		}
	} else {
		cycleID := in.CycleID
		runIn.CycleID = &cycleID
		if j3, err = s.RunJudgment(ctx, runIn); err != nil {
			return nil, nil, err
		}
	}
	if j3.Result != RunResultSucceeded {
		return &JudgmentAutoItem{ChallengeID: j3.ChallengeID, RunID: j3.RunID, Result: j3.Result}, nil, nil
	}
	brief, ok := validateJ3Output(j3.StructuredOutput)
	if !ok {
		if err := s.invalidateRunOutput(ctx, j3.RunID); err != nil {
			return nil, nil, err
		}
		return &JudgmentAutoItem{ChallengeID: j3.ChallengeID, RunID: j3.RunID, Result: RunResultInvalidOutput}, nil, nil
	}

	return s.launchDelegation(ctx, in, jc, dc, brief, adm)
}

// launchDelegation はスロットの割り当てと委譲の run の記録（同じトランザクション）・子の起動・
// 結果の記録とスロットの解放を行う。
func (s *Store) launchDelegation(ctx context.Context, in DelegateInput, jc *JudgmentCycle, dc *delegationContext, brief string, adm *admission) (*JudgmentAutoItem, *NotStarted, error) {
	ch := dc.Challenge
	cid, _ := parseChallengeID(ch.ID)
	var sessionID string
	var resumedFrom *int64
	var prevReportedMicros *int64
	if dc.Resume != nil {
		sessionID = dc.Resume.Target.SessionID
		v := runIntID(dc.Resume.Target)
		resumedFrom = &v
		prevReportedMicros = dc.Resume.Target.ReportedTotalCostUSD
		if dc.Resume.Branch != "" && dc.Repo.Slots.Provider != string(slotProviderWorktree) {
			exists, err := in.Reconcile.BranchExists(ctx, dc.Repo.Remote, dc.Resume.Branch)
			dc.ResumeBranchPushed = err == nil && exists
		}
	} else {
		sid, err := newLowercaseUUIDv4()
		if err != nil {
			return nil, nil, fmt.Errorf("%w: generate session id: %w", ErrStoreError, err)
		}
		sessionID = sid
	}
	host, _ := os.Hostname()
	pid := int64(os.Getpid())
	now := s.currentTime()
	var cycleIDInt *int64
	if n, ok := parseCycleID(in.CycleID); ok {
		cycleIDInt = &n
	}
	planVersion := int64(dc.Plan.Version)
	deciderRow := int64(dc.DeciderRow)
	taskID := taskIntID(&dc.Task)

	parallelFull := false
	bind := func(tx *sql.Tx, slotID int64) (int64, error) {
		cur, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return 0, err
		}
		if may, err := taskMayProceed(ctx, tx, cid, taskID); err != nil {
			return 0, err
		} else if !may {
			return 0, errDelegationNotEligible
		}
		// 同時に走らせる数は、run を記録する同じ書き込みの中で確かめる（もう片方の側のプロセスの起動はプロセスの中の予約に無い）。
		running, err := activeDelegationCount(ctx, tx)
		if err != nil {
			return 0, err
		}
		if limit := s.currentMaxParallelRuns(in.AgentDecl.MaxParallelRuns); limit > 0 && running >= limit {
			// ErrSlotUnavailable をそのまま返すと、元のスロットを待つ再開が、空いたままのスロットを取り直し続ける。
			parallelFull = true
			return 0, errParallelRunsFull
		}
		if cycleIDInt != nil {
			if err := s.evalCycleBudgetTx(ctx, tx, *cycleIDInt, dc.estimateMicros()); err != nil {
				return 0, err
			}
		}
		row, err := insertRun(ctx, tx, cid, insertRunInput{
			CycleID: cycleIDInt, Kind: runKindDelegate, ChallengeVersion: int64(cur.Version),
			PlanVersion: &planVersion, SessionID: sessionID, ResumedFromRunID: resumedFrom, PID: pid, Host: host,
			HeartbeatAt: now, StartedAt: now, MaxBudgetUSD: dc.ImplBudgetMicros, BudgetBucket: budgetBucketImpl,
			SlotID: &slotID, Decider: dc.Decider, DeciderRow: &deciderRow,
			TaskID: &taskID, Repo: dc.Task.Repo,
		})
		if err != nil {
			return 0, err
		}
		n, ok := parseRunID(row.ID)
		if !ok {
			return 0, fmt.Errorf("core: malformed run id %q", row.ID)
		}
		// 委譲の起動でタスクを作業中にする（pending のときだけ。再開・やり直しでは変えない。run の記録と同じトランザクション）。
		if err := s.startTaskTx(ctx, tx, taskID, &n); err != nil {
			return 0, err
		}
		return n, nil
	}
	// 型の付いた nil を区間として渡さない（許可が無ければ区間なし）。
	var recording runRecordingSection
	if adm != nil {
		recording = adm
	}
	assignment, err := s.acquireDelegationSlot(ctx, in, dc, bind, recording)
	// run を記録できた場合は、記録の区間の中で許可の数を解放済み。ここは記録できなかった場合の解放。
	adm.markInserted()
	if parallelFull {
		err = ErrSlotUnavailable
	}
	switch {
	case errors.Is(err, ErrSlotUnavailable):
		if jc != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedSlotUnavailable, Detail: slotUnavailableDetail(err)}, nil
		}
		return nil, nil, err
	case errors.Is(err, ErrBudgetExceeded):
		if jc != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedCycleBudget}, nil
		}
		return nil, nil, err
	case errors.Is(err, errActiveRunExists):
		return nil, nil, ErrRunInProgress
	case err != nil:
		return nil, nil, err
	}
	runIDInt, _ := parseRunID(assignment.RunID)
	heldNote := s.recordSlotBranchHeld(assignment)

	launch := DelegateLaunchInput{
		SessionID:      sessionID,
		Workspace:      s.workspace,
		RunID:          assignment.RunID,
		WorkDir:        assignment.Path,
		RunDir:         runDirPath(s.workspace, assignment.RunID),
		OutputSchema:   delegationReportSchema(in.ConnDecl.HumanQuestionKinds),
		MaxBudgetUSD:   microsToUSD(dc.ImplBudgetMicros),
		TimeoutSec:     in.AgentDecl.TimeoutSec.Delegate,
		PermissionMode: dc.Connector.PermissionMode,
		DefaultBranch:  dc.Repo.DefaultBranch,
		Decider:        dc.Decider,
		DeciderRow:     dc.DeciderRow,
		Brief:          brief,
		Invocation:     dc.Invocation,
		SpecDraft:      dc.SpecDraft,

		HumanRejections: formatCompletionRejectionsSection(dc.Rejections),
	}
	if dc.TaskSource != nil {
		if _, n, ok := parseExternalKey(dc.TaskSource.ExternalKey); ok {
			launch.SourceIssueNumber, launch.SourceIssueURL = n, dc.TaskSource.URL
			// 閉じない行を足すのは、範囲が一部だけの課題で、節の番号が課題の取り込み元の Issue と同じときだけ
			// （タスクが対応する取り込み元の子の番号のときは足さない）。
			launch.KeepSourceIssueOpen = dc.SourceIssueScope != nil && *dc.SourceIssueScope == SourceIssueScopePartial &&
				dc.Binding != nil && dc.Binding.ExternalKey == dc.TaskSource.ExternalKey
		}
	}
	if dc.Resume != nil {
		launch.IsResume = true
		launch.ResumeKind = dc.Resume.Kind
		launch.ResumeAnswer = dc.Resume.Answer
		launch.ResumeQuestion = dc.Resume.Question
		launch.ResumeFeedback = dc.Resume.Feedback
		launch.ResumeBranch = dc.Resume.Branch
		if dc.Resume.Kind == ResumeKindInterrupted && dc.Resume.Target.Result == RunResultInvalidOutput &&
			strings.HasPrefix(dc.Resume.Target.Error, invalidReportErrorPrefix) {
			launch.ResumeProblem = strings.TrimPrefix(dc.Resume.Target.Error, invalidReportErrorPrefix)
		}
	}
	output, invokeErr := s.invokeFnWithHeartbeat(ctx, runIDInt, func(ctx context.Context) (JudgmentLaunchOutput, error) {
		return in.Delegate.InvokeDelegation(ctx, launch)
	})

	result, errSummary := output.Result, output.ErrorSummary
	if invokeErr != nil {
		if errSummary == "" {
			errSummary = invokeErr.Error()
		}
		if result == "" {
			result = RunResultLaunchFailed
		}
	}
	if !result.valid() {
		result = RunResultErrored
	}
	if interruptedByCancel(ctx, result, output.ReportedTotalCostUSD) {
		result = RunResultInterrupted
	}
	var report *DelegationReport
	if result == RunResultSucceeded {
		r, reason := checkDelegationReport(output.StructuredOutput, in.ConnDecl.HumanQuestionKinds)
		if reason != "" {
			result = RunResultInvalidOutput
			if errSummary == "" {
				errSummary = invalidReportErrorPrefix + reason
			}
		}
		report = r
	}
	// 照合（launch_failed を除くすべての結果。報告に依らない）。スロットを解放する前に、
	// 作業ツリーの検査と gh の GET を行う。ctx が取り消されても照合する。
	recordCtx := context.WithoutCancel(ctx)
	var recon *reconciliation
	if result != RunResultLaunchFailed {
		recon = s.gatherReconciliation(recordCtx, in, dc, assignment.Path, assignment.BaseBranch, result, report)
	}
	mismatch := output.SessionIDReturned != "" && output.SessionIDReturned != sessionID
	costMicros, costSource := computeRunCost(result, output.ReportedTotalCostUSD, dc.Resume != nil, prevReportedMicros, dc.ImplBudgetMicros)
	var reportedPtr *int64
	if output.ReportedTotalCostUSD != nil {
		v := usdToMicros(*output.ReportedTotalCostUSD)
		reportedPtr = &v
	}

	// 子を起動して費用が発生しうる以上、結果の記録とスロットの解放は ctx の取り消しに
	// 関わらず必ず行う（RunJudgment の③と同じ理由）。
	// 枠超過は、記録の書き込みより前に周へ知らせる。書き込みが終わると（run が終了し、スロットが空くと）待っている別の候補が
	// すぐ許可され、起動の直前に jc.RateLimited() を読むので、後に知らせると、枠超過を記録した周で別の候補が起動してしまう。
	if output.RateLimited && jc != nil {
		jc.rateLimited.Store(true)
	}
	var reaped *runRow
	err = s.mutateSlots(recordCtx, func(tx *sql.Tx) error {
		if output.RateLimited && cycleIDInt != nil {
			if err := s.haltCycleTx(recordCtx, tx, *cycleIDInt, CycleEndRateLimited); err != nil {
				return err
			}
		}
		// 起動の最中に回収（interrupted）された run は上書きせず、割り当て直されたかもしれない
		// スロットも解放しない。
		cur, err := loadRunByID(recordCtx, tx, runIDInt)
		if err != nil {
			return err
		}
		if cur == nil || cur.EndedAt != nil {
			reaped = cur
			return nil
		}
		if mismatch {
			if _, err := tx.ExecContext(recordCtx,
				`UPDATE run SET session_id = ?, session_id_mismatch = 1 WHERE id = ?`, output.SessionIDReturned, runIDInt); err != nil {
				return err
			}
		}
		endedAt := s.currentTime()
		if _, err := updateRunEnd(recordCtx, tx, runIDInt, updateRunEndInput{
			EndedAt: endedAt, Result: result, RateLimited: output.RateLimited,
			CostUSD: &costMicros, CostSource: costSource, ReportedTotalCostUSD: reportedPtr,
			Output: string(output.StructuredOutput), Error: errSummary,
		}); err != nil {
			return err
		}
		// 数える失敗は delegation_failed、budget_exhausted は budget_exhausted の発生を、
		// run の終了と同じトランザクションで作る（枠超過の run は数えない）。
		if kind, ok := delegationEndOccurrenceKind(result, output.RateLimited); ok {
			if err := s.insertOccurrenceRow(tx, occurrenceInput{
				ChallengeID: cid, CycleID: cycleIDInt, CauseRunID: &runIDInt, Kind: kind,
				Ref: OccurrenceRef{RunID: &runIDInt}, Outcome: OccurrenceOutcomeBad, At: endedAt,
			}); err != nil {
				return err
			}
		}
		if recon != nil {
			verifiedAt := s.currentTime()
			for _, a := range recon.artifactInputs(&verifiedAt) {
				if _, err := insertRunArtifact(recordCtx, tx, runIDInt, a); err != nil {
					return err
				}
			}
		}
		sid, _ := parseSlotID(assignment.SlotID)
		if recon != nil && recon.AttentionReason != "" {
			// 未コミットの変更などが残っている作業ツリーは、人が slot clear するまで
			// 次の委譲に割り当てない（変更は消さない）。
			cur, err := loadSlotByID(recordCtx, tx, sid)
			if err != nil {
				return err
			}
			if cur == nil {
				return ErrNotFound
			}
			_, err = updateSlotStateAt(recordCtx, tx, sid, slotStateNeedsAttention, nil, recon.AttentionReason, s.currentTime())
			return err
		}
		return releaseSlot(recordCtx, tx, sid)
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, nil, err
	}
	if reaped != nil {
		// 起動の最中に回収された run は、ストアの記録（interrupted）を結果にする。
		return &JudgmentAutoItem{ChallengeID: ch.ID, RunID: assignment.RunID, Result: reaped.Result}, nil, nil
	}
	item := &JudgmentAutoItem{ChallengeID: ch.ID, RunID: assignment.RunID, Result: result, Note: heldNote}
	if report != nil {
		item.Outcome = string(report.Outcome)
	}
	if recon != nil {
		j4 := &childQuestionEnv{In: in, Cycle: jc, Ctx: ctx}
		status, note, err := s.applyReconciliation(recordCtx, dc, assignment.RunID, recon, result, report, in.CycleID, j4)
		if err != nil {
			return nil, nil, err
		}
		item.j4Answered = j4.Answered
		item.Status = status
		if note != "" {
			item.Note = heldNote + "; " + note
		}
	}
	return item, nil, nil
}

// dependencyNotStarted は cid の依存先に満たされていないものがあれば、起動しない理由
// （dependency。detail は満たされていない依存先の ID を昇順に "," で連ねた文字列）を返す。
// 満たされていれば nil。
func dependencyNotStarted(eval *dependencyEvaluation, challengeID string, cid int64) *NotStarted {
	var unmet []string
	for _, d := range eval.Dependencies[cid] {
		if !d.Met {
			unmet = append(unmet, formatChallengeID(d.DependsOn))
		}
	}
	if len(unmet) == 0 {
		return nil
	}
	return &NotStarted{ChallengeID: challengeID, Reason: NotStartedDependency, Detail: strings.Join(unmet, ",")}
}

// implBudgetExhausted は実装枠の残りが起動の最小額に満たないか（起動しなかった理由 run_budget）。
// 委譲の段（delegateOnce）と、サイクルを回すと進むものの数え（countRunnableDelegations）が、同じ判定を使う。
func (dc *delegationContext) implBudgetExhausted() bool {
	return dc.ImplBudgetMicros < minImplLaunchMicros
}

// taskDocumentFor は委譲の前提 dc の、起動するタスクの文面を読んで組み立てる。
func (s *Store) taskDocumentFor(ctx context.Context, dc *delegationContext) (string, error) {
	cid, _ := parseChallengeID(dc.Challenge.ID)
	var text string
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		text, err = loadTaskDocument(ctx, tx, cid, dc.Plan, dc.Task)
		return err
	})
	return text, classifyReadWriteErr(err)
}
