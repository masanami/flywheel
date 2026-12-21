// このファイルは本人確認つきの操作（承認 approve・差し戻し reject・保留への
// 回答 answer＝T5・T6・T12・T13・T15）の公開 API を持つ（Issue #12）。
//
// 機能全体の設計（親要件チケット #4）が定める2段階 API をそのまま実装する:
//
//	① 対象の要約と版を得る（読み取り）  = Prepare*
//	② 版と本人確認の結果を添えて実行する（書き込み） = Execute*
//
// ① と ② の間に対象（課題のフィールド・状態・計画の版）が変われば、② が
// ErrConflict を返す（§クリティカル設計決定1）。CLI は ① の結果を
// /dev/tty に表示し、core.Verify で確認を得てから ② を呼ぶ（internal/cli/
// approval.go）。M4 の UI も同じ2段階を使う想定であり、① の戻り値は
// 構造化データ（要約テキストの整形は呼び出し側の責務）にしている。

package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// loadUnansweredHold は challengeID（内部整数 ID）の開いている保留（回答が無く、閉じていない）のうち
// 最新の 1 件を返す。使うのは取り下げの本人確認の前の要約（PrepareWithdraw）だけ。
// 回答の相手の保留は、これではなく selectAnswerHold が決める（PrepareAnswerWithItems と ExecuteAnswer の両方が
// selectAnswerHold を使い、開いている保留が 2 つ以上なら最新を黙って選ばず --hold を求める。確かめた保留と
// 書き込む保留が同じことは checkAnswerHoldUnchanged が確かめる）。行が無ければ sql.ErrNoRows をそのまま返す
// （呼び出し側が文脈つきのエラーメッセージを組み立てる）。
func loadUnansweredHold(ctx context.Context, tx *sql.Tx, cid int64) (holdID int64, question string, fromStatus Status, raisedAt time.Time, err error) {
	var fs, raisedAtStr string
	if err = tx.QueryRowContext(ctx,
		`SELECT id, question, from_status, raised_at FROM hold WHERE challenge_id = ? AND answer IS NULL AND closed_at IS NULL ORDER BY id DESC LIMIT 1`, cid,
	).Scan(&holdID, &question, &fs, &raisedAtStr); err != nil {
		return 0, "", "", time.Time{}, err
	}
	raisedAt, err = parseTimestamp(raisedAtStr)
	if err != nil {
		return 0, "", "", time.Time{}, err
	}
	return holdID, question, Status(fs), raisedAt, nil
}

// errNoUnansweredHold は、対応待ちの課題に開いている保留が 1 つも無いときの、文脈つきのエラーを組み立てる
// （回答の相手を決める selectAnswerHold〔PrepareAnswerWithItems・ExecuteAnswer の両方が通る〕と、親が直接行う保留の読み〔parent_direct.go〕が使う）。
func errNoUnansweredHold(challengeID string) error {
	return fmt.Errorf("core: challenge %s is awaiting_human but has no unanswered hold", challengeID)
}

// approvalKindForStatus は、課題の現在の状態から承認の種類を決める
// （「approve <課題 ID> は、課題の状態から承認の種類を決める」）。
// 遷移表 T5・T6（計画の承認待ち）／T13・T15（完了確認待ち）の遷移元と一致する
// 状態だけを解決できる。それ以外は ok=false。
func approvalKindForStatus(s Status) (ApprovalKind, bool) {
	switch s {
	case StatusAwaitingPlanApproval:
		return ApprovalKindPlan, true
	case StatusAwaitingCompletionApproval:
		return ApprovalKindCompletion, true
	default:
		return "", false
	}
}

// ApprovalPreview は PrepareApproval・PrepareRejection が返す、approve・reject
// の① （読み取り）の結果。人間向けの要約テキストの整形は呼び出し側
// （internal/cli/approval.go）が行う。
type ApprovalPreview struct {
	ChallengeID string
	Title       string
	Kind        ApprovalKind // ApprovalKindPlan または ApprovalKindCompletion
	Version     int          // 表示時点の課題の版（Execute* の ExpectedVersion にそのまま渡す）

	// StageFields・IssuesAnswer は、表示時点の課題の段階の欄と、論点の保留の回答（無ければ nil）。
	StageFields
	IssuesAnswer *string
	// Pairs は予想と実物を位置で対にしたもの（Pairs の唯一の呼び出し。どちらも NULL なら空）。
	Pairs []StagePair

	// Kind == ApprovalKindPlan のときだけ有効（最新の計画の版と本文）。
	PlanVersion   int
	PlanBody      string
	PlanIssueRepo *string
	// PlanTopics・PlanTasks・PlanUsesIntegration は最新の計画の論点と問い（答えつき）・タスク（前提は計画の中の key）・統合先を使うか。
	// 構造化した出力を持たない計画では、論点・タスクは空で UsesIntegration は nil。
	PlanTopics          []PlanTopicView
	PlanTasks           []PlanTaskView
	PlanUsesIntegration *bool
	// PlanTaskPhases は PlanTasks と同じ順のタスクの表示の区分（承認の前なので next か blocked）。
	PlanTaskPhases []TaskPhase
	// PlanSummary は計画の一言の要約（書かれていない・過去の形の計画では nil）。PlanBudgetUSD は計画の予算の上限
	// （PrepareApprovalFor に宣言を渡したときだけ、宣言のサイズごとの既定も使って決める。決められないとき nil）。
	// 端末の approve の要約と --json はどちらも使わない。
	PlanSummary *string
	// PlanBrief は計画の承認の本文（無ければ nil）。
	PlanBrief *PlanBrief
	// PlanRequestSummary・PlanRequestDifferences は承認を待つ最新の版の依頼の要約と違う点（書かれていなければ nil。違う点が無いと書かれていれば非 nil の空の一覧）。
	// 前の版の値で補わない。端末の approve の要約と --json は使わない（API だけ）。
	PlanRequestSummary     *string
	PlanRequestDifferences []RequestDifference
	PlanBudgetUSD          *float64
	// PlanSourceIssueScope は最新の計画が書いた取り込み元の範囲（"whole"・"partial"。書かなかった・null の計画は nil で、whole と同じに扱う）。
	// HasSourceBinding は課題に取り込み元の対応（source binding）があるか。承認の画面は、対応がある課題にだけ取り込み元の Issue の範囲を出す。
	PlanSourceIssueScope *string
	HasSourceBinding     bool
	// PlanBudgetLimitUSD・PlanBudgetLimitReason は、承認を待っている版の計画の上限（計画が上限を書かなければ見込み PlanBudgetUSD と同じ額。
	// 見込みが決められなければ nil）と、上限が見込みより大きいときだけの上限の理由（同じ額なら nil）。
	PlanBudgetLimitUSD    *float64
	PlanBudgetLimitReason *string

	// Kind == ApprovalKindCompletion のときだけ有効。
	DoneCriteria string
	// AddedTasks は、計画の後に足されたタスク（ID の昇順。完了確認の要約に出す。PrepareApproval でも埋める。計画の承認では空）。
	AddedTasks []AddedTask
	// DirectCompletion は、この完了確認待ちが親が直接行った完了の記録（T17）によるときだけ非 nil。
	// 成果物の参照を完了条件と並べて見せる（完了の検証〈J5〉は通っていない）。
	DirectCompletion *DirectCompletion
	// CompletionBrief は、完了確認待ちへ進めた検証（T8）が書いた完了確認の本文（#1576）。書かれていない・使えない・親が直接
	// 行った完了の記録のときは nil。
	CompletionBrief *CompletionBrief
	// ConditionsAfterRelease は、完了確認待ちへ進めた検証（T8）が「本番反映で満たされる見込み」と
	// 区分した達成条件（#451）。承認で本番反映されると満たされる条件として要約に出す。無ければ nil。
	ConditionsAfterRelease []string
	// MergeabilityUnconfirmed は、完了確認待ちへ進めた検証（T8）が PR のマージ可否を確かめられないまま
	// 進めたとき true。要約に「マージ可否は未確認」と出す。
	MergeabilityUnconfirmed bool
	// PendingReleases は、この完了確認と同時に承認される未承認の release
	// （D12）。PendingOperations の kind==release の部分集合。
	PendingReleases []IrreversibleOperation
	// HasApprovedRelease は、課題に承認済みで未実行の release（state=approved）があるか。あれば、この
	// 操作で本番反映が承認されなくても、その release が走れば ConditionsAfterRelease は満たされうる
	// （判定は isApprovedUnexecutedRelease で、noWaitingRelease と共有する）。
	HasApprovedRelease bool
	// OtherPendingOperations は、この完了確認では承認されない未承認の
	// 不可逆操作（delete・external_send・other。§決定事項の記録 A1）。
	OtherPendingOperations []IrreversibleOperation
	// VerifiedHeadSHAs は PendingReleases の release の ID ごとに、J5 が検証の入力にした
	// 最新の head（latestVerifiedHead）。記録のない release は載せない（承認を止めない）。
	VerifiedHeadSHAs map[string]string
	// ReapprovalForbidden は PendingReleases の release の ID ごとに、承認し直せないか
	// （直前の試行の結果が merged_unapproved か。rejectReapproval と同じ判定）。
	// CLI が release を同時の承認から外す判定（M45H16）に使い、CLI は結果の比較をしない。
	ReapprovalForbidden map[string]bool
	// ReleasesToWithdraw・RunningReleases は、この完了確認待ちを差し戻したときに取り消す未実行の release
	// （承認待ち・承認済み）の ID と、試行が終わっていない（実行中の）ため止めずに残す release の ID
	// （マージされうる）。判定は差し戻しの書き込みと同じ releaseOnCompletionRejection。差し戻しの要約が使う。
	ReleasesToWithdraw []string
	RunningReleases    []string

	// SpecPath・SpecIsDraft・SpecDraftAnswers は、課題の仕様の文書の場所（無ければ nil）・それが下書きか・下書きづくりの記録の
	// 答えと添え書き（記録が無ければ nil）。PrepareApprovalFor で読んだときだけ埋める。
	SpecPath         *string
	SpecIsDraft      bool
	SpecDraftAnswers []SpecDraftAnswer

	// 以下は完了確認の要約を PrepareApprovalFor で読んだときだけ埋める、画面の完了確認の値（要約と同じ
	// 読み取りで読む）。端末の要約（PrepareApproval）は埋めない。
	// CompletionTasks は課題のタスク（ツリーに出す版〔shownPlanVersion〕のタスクと、ほかの版の済みのタスク）。
	CompletionTasks []CompletionTask
	// ConflictFixes は通したコンフリクトの解消（古い順）。
	ConflictFixes []ConflictFixPassed
	// UsesIntegration は課題が統合先を使うか。
	UsesIntegration *bool

	// PendingReviews は、完了確認待ちの課題の未確認の見てほしいもの（ID の昇順）。人が完了を承認すると、これが承認と同じ書き込みで
	// すべて認めた状態になる（経路 invoker の承認は認めない）。② はここで見せた ID の組を ApprovalRequest.ProvisionalIDs で受けて照らす。
	// CorrectionsNotInPlan は、計画にまだ入っていない直し（provisionalCorrectionsNotInPlan）の件数。1 件以上なら完了は成立しない。
	// どちらも完了確認待ちのときだけ読む（計画の承認待ちでは空・0）。
	PendingReviews       []ProvisionalDecision
	CorrectionsNotInPlan int
}

// ProvisionalIDs は、この要約が見せた未確認の見てほしいものの ID（"PD-<n>"）の組（無ければ空のスライス）。
// 完了の承認の ② へ ApprovalRequest.ProvisionalIDs として渡す。
func (p *ApprovalPreview) ProvisionalIDs() []string {
	ids := make([]string, 0, len(p.PendingReviews))
	for _, d := range p.PendingReviews {
		ids = append(ids, d.ID)
	}
	return ids
}

// CheckApprovable は、この要約の課題の完了を人が承認できないとき（計画にまだ入っていない直しが残っているとき）の誤りを返す
// （ExecuteApproval が断る誤りと同じ）。承認できれば nil。CLI は端末を開く前に、API は上流の取得より前に、自動の完了は書き込みの前に呼ぶ。
func (p *ApprovalPreview) CheckApprovable() error {
	if p.Kind == ApprovalKindCompletion && p.CorrectionsNotInPlan > 0 {
		return errCorrectionsNotInPlan(p.CorrectionsNotInPlan)
	}
	return nil
}

// errCorrectionsNotInPlan は、計画にまだ入っていない直しが n 件残っているので完了を承認できない誤り（ErrInvalidTransition を包む。
// API の応答にそのまま出るので、コマンドの案内は書かない）。
func errCorrectionsNotInPlan(n int) error {
	return fmt.Errorf("%w: 計画にまだ入っていない直しが %d 件あるので、完了を承認できません。差し戻すと、直しを入れて計画を作り直せます（課題と仮決めは変えていません）",
		ErrInvalidTransition, n)
}

// errProvisionalSetChanged は、完了の承認の ② の時点の未確認の見てほしいものの組が、要約が見せた組と違う誤り（ErrConflict を包む）。
func errProvisionalSetChanged() error {
	return fmt.Errorf("%w: 代わりに決めたことが、要約を見せた後に変わりました。要約を読み直して、もう一度確かめてください（何も変えていません）", ErrConflict)
}

// CompletionTask は画面の完了確認に並べるタスク 1 件。計画を作り直した課題では、前の版のタスクも課題のタスクに入るので、
// 木（ツリーに出す版）にあるものに加えて、前の版の済みのタスク（課題の上限の枠に数え、反映するものの一部）だけを並べる。
// 前の版の未完・取りやめのタスクは並べない。
type CompletionTask struct {
	ID              string
	Title           string
	Phase           TaskPhase
	SpentUSD        float64
	BudgetImplUSD   float64
	BudgetReviewUSD float64
}

func loadCompletionScreen(ctx context.Context, tx *sql.Tx, cid int64, agent *AgentDeclaration, p *ApprovalPreview) error {
	tasks, err := listTasks(ctx, tx, cid)
	if err != nil {
		return err
	}
	if err := fillTaskBudgets(ctx, tx, cid, tasks, agent); err != nil {
		return err
	}
	sh, err := loadTreeShared(ctx, tx)
	if err != nil {
		return err
	}
	var n TreeChallenge
	if err := fillTreeTasks(ctx, tx, cid, agent, sh, &n); err != nil {
		return err
	}
	phaseByID := map[string]TaskPhase{}
	for _, tt := range n.Tasks {
		if tt.ID != nil {
			phaseByID[*tt.ID] = tt.Phase
		}
	}
	p.CompletionTasks = []CompletionTask{}
	for _, t := range tasks {
		ct := CompletionTask{ID: t.ID, Title: t.Title, SpentUSD: t.SpentUSD, BudgetImplUSD: t.BudgetImplUSD, BudgetReviewUSD: t.BudgetReviewUSD}
		if ph, ok := phaseByID[t.ID]; ok {
			ct.Phase = ph
		} else if t.Status == TaskStatusDone {
			ct.Phase = TaskPhaseDone
		} else {
			continue
		}
		p.CompletionTasks = append(p.CompletionTasks, ct)
	}
	if p.ConflictFixes, err = loadConflictFixes(ctx, tx, cid); err != nil {
		return err
	}
	if p.UsesIntegration, err = challengeUsesIntegration(ctx, tx, cid); err != nil {
		return err
	}
	return nil
}

// approvesPendingReleases は D12 の規則の正本: 「その操作が、対象の課題の
// 未承認の release を同じトランザクションで承認するか」。ExecuteApproval の
// 実挙動と、①の要約が見せる分類（ApprovalPreview.ReleaseEffect）が同じ
// 述語を使うことで、要約と実際の結果が食い違わないようにする
// （self-review 指摘: 以前は要約が --hold-release・reject でも「同時に承認
// される release」として一覧を出しており、本人確認の要約＝人間が承認判断の
// 根拠にする唯一のテキスト〔H9〕が事実と異なっていた）。
func approvesPendingReleases(kind ApprovalKind, decision ApprovalDecision, holdRelease bool) bool {
	return decision == ApprovalDecisionApproved && kind == ApprovalKindCompletion && !holdRelease
}

// ReleaseEffect は「この approve／reject を成立させたとき、その課題の未承認の
// 不可逆操作がどうなるか」を表す（要約テキストの組み立てに使う）。
type ReleaseEffect struct {
	// Approved は、この操作と同時に承認される不可逆操作（D12 の release）。
	Approved []IrreversibleOperation
	// NotApproved は、この操作では承認されず未承認のまま残る不可逆操作。
	NotApproved []IrreversibleOperation
}

// ReleaseEffect は、decision・holdRelease を指定したときの不可逆操作への影響を
// 返す（D12・A1）。完了確認（holdRelease==false）なら未承認の release だけが
// Approved、それ以外（--hold-release＝T14・差し戻し・計画の承認）は未承認の
// 不可逆操作がすべて NotApproved になる。
func (p *ApprovalPreview) ReleaseEffect(decision ApprovalDecision, holdRelease bool) ReleaseEffect {
	if approvesPendingReleases(p.Kind, decision, holdRelease) {
		return ReleaseEffect{Approved: p.PendingReleases, NotApproved: p.OtherPendingOperations}
	}
	notApproved := make([]IrreversibleOperation, 0, len(p.PendingReleases)+len(p.OtherPendingOperations))
	notApproved = append(notApproved, p.PendingReleases...)
	notApproved = append(notApproved, p.OtherPendingOperations...)
	return ReleaseEffect{NotApproved: notApproved}
}

// prepareApproval は PrepareApproval・PrepareRejection が共有する読み取り。
// 課題が存在しない／ID の形式が不正なら ErrNotFound、完了なら
// ErrTerminalState、計画の承認待ち・完了確認待ちのいずれでもなければ
// ErrInvalidTransition（Lookup(current.Status, OpApprove/OpReject) の定義域と
// 一致する。T5・T6・T13・T15 以外の（状態, 操作）の組は遷移表に無い）。
func (s *Store) prepareApproval(ctx context.Context, id string, agent *AgentDeclaration, withScreen bool) (*ApprovalPreview, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}

	var preview ApprovalPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if IsTerminal(Table, StatusVocabulary, current.Status) {
			return ErrTerminalState
		}
		kind, ok := approvalKindForStatus(current.Status)
		if !ok {
			return ErrInvalidTransition
		}

		preview = ApprovalPreview{
			ChallengeID:  current.ID,
			Title:        current.Title,
			Kind:         kind,
			Version:      current.Version,
			DoneCriteria: current.DoneCriteria,
			StageFields:  current.StageFields,
			Pairs:        Pairs(current.Expected, current.Actual),
		}
		answer, err := loadIssuesAnswer(ctx, tx, cid, current.IssuesHoldID)
		if err != nil {
			return err
		}
		preview.IssuesAnswer = answer
		if withScreen {
			// 要約と同じ読み取りで読む。
			preview.SpecPath, preview.SpecIsDraft = current.SpecPath, current.SpecIsDraft()
			draft, err := loadSpecDraft(ctx, tx, cid)
			if err != nil {
				return err
			}
			if draft != nil {
				preview.SpecDraftAnswers = draft.Answers
			}
		}

		if kind == ApprovalKindPlan {
			sb, err := loadSourceBindingByChallengeID(ctx, tx, cid)
			if err != nil {
				return err
			}
			preview.HasSourceBinding = sb != nil
			var version int
			var body string
			err = tx.QueryRowContext(ctx,
				`SELECT version, body FROM task_plan WHERE challenge_id = ? ORDER BY version DESC LIMIT 1`, cid,
			).Scan(&version, &body)
			switch {
			case err == nil:
				preview.PlanVersion = version
				preview.PlanBody = body
				// 予算の上限は、宣言が渡されたとき（API）だけ決める。端末の要約は予算の上限を出さない。
				pv, err := loadPlanView(ctx, tx, cid, agent)
				if err != nil {
					return err
				}
				if pv != nil {
					preview.PlanTopics, preview.PlanTasks, preview.PlanUsesIntegration = pv.Topics, pv.Tasks, pv.UsesIntegration
					preview.PlanIssueRepo = pv.IssueRepo
					preview.PlanBrief = pv.Brief
					preview.PlanRequestSummary, preview.PlanRequestDifferences = pv.RequestSummary, pv.RequestDifferences
					preview.PlanSourceIssueScope = pv.SourceIssueScope
					preview.PlanTaskPhases, preview.PlanSummary, preview.PlanBudgetUSD = planTaskPhases(pv.Tasks), pv.Summary, pv.BudgetUSD
					if pv.BudgetUSD != nil {
						_, lim, reason := planBudgetLimit(pv)
						preview.PlanBudgetLimitUSD, preview.PlanBudgetLimitReason = &lim, reason
					}
				}
			case errors.Is(err, sql.ErrNoRows):
				// 計画の承認待ちなのに計画行が無い状態は本来到達しない
				// （PlanChallenge が常に計画を登録してから遷移する）。以前は
				// ここで 0 件のまま preview を返しており、結果として
				// 「計画 v0:」＋空本文の要約のまま承認が成立してしまう
				// fail-open だった（self-review 指摘。PrepareAnswerWithItems が同種の
				// 不変条件破れをエラーにしているのと非対称だった）。
				// PrepareAnswerWithItems と同じ規律でエラーにする。
				return fmt.Errorf("core: challenge %s is awaiting_plan_approval but has no plan", current.ID)
			default:
				return err
			}
		}

		if kind == ApprovalKindCompletion {
			if preview.AddedTasks, err = listAddedTasks(ctx, tx, cid, ""); err != nil {
				return err
			}
			// 人が完了を承認すると認めるものと、完了を止める直し。② が同じ関数で読み直して照らす。
			if preview.PendingReviews, err = pendingReviewDecisions(ctx, tx, cid); err != nil {
				return err
			}
			corrections, err := provisionalCorrectionsNotInPlan(ctx, tx, cid)
			if err != nil {
				return err
			}
			preview.CorrectionsNotInPlan = len(corrections)
			if withScreen {
				// 画面の完了確認が使う値は、要約と同じ読み取り（同じトランザクション）で読む。
				// 別の読み取りにすると、間に課題が動いたとき要約と食い違う。
				if err := loadCompletionScreen(ctx, tx, cid, agent, &preview); err != nil {
					return err
				}
			}
			dc, err := loadCurrentDirectCompletion(ctx, tx, cid)
			if err != nil {
				return err
			}
			preview.DirectCompletion = dc
			if dc == nil {
				// 直接の完了の記録は検証を通っていないので、前の検証の本文を出さない。
				if preview.CompletionBrief, err = loadCompletionBrief(ctx, tx, cid); err != nil {
					return err
				}
			}
			conds, err := loadConditionsAfterRelease(ctx, tx, cid)
			if err != nil {
				return err
			}
			preview.ConditionsAfterRelease = conds
			if preview.MergeabilityUnconfirmed, err = loadMergeabilityUnconfirmed(ctx, tx, cid); err != nil {
				return err
			}
			// 完了確認の要約は、同時に承認される release と、同時には承認
			// されない不可逆操作の一覧を含む（D12・A1）。
			ops, err := loadOperations(ctx, tx, cid)
			if err != nil {
				return err
			}
			now := s.currentTime()
			for _, op := range ops {
				if isApprovedUnexecutedRelease(op) {
					preview.HasApprovedRelease = true
				}
				if op.Kind == OperationKindRelease && (op.State == OperationStatePending || op.State == OperationStateApproved) {
					if oid, ok := parseOperationID(op.ID); ok {
						action, _, err := releaseOnCompletionRejection(ctx, tx, oid, now)
						if err != nil {
							return err
						}
						switch action {
						case rejectReleaseWithdraw:
							preview.ReleasesToWithdraw = append(preview.ReleasesToWithdraw, op.ID)
						case rejectReleaseRunning:
							preview.RunningReleases = append(preview.RunningReleases, op.ID)
						}
					}
				}
				if op.State != OperationStatePending {
					continue
				}
				if op.Kind == OperationKindRelease {
					preview.PendingReleases = append(preview.PendingReleases, op)
					head, err := latestVerifiedHead(ctx, tx, op.Ref)
					if err != nil {
						return err
					}
					if head != nil {
						if preview.VerifiedHeadSHAs == nil {
							preview.VerifiedHeadSHAs = map[string]string{}
						}
						preview.VerifiedHeadSHAs[op.ID] = *head
					}
					if oid, ok := parseOperationID(op.ID); ok {
						forbidden, err := reapprovalForbidden(ctx, tx, oid)
						if err != nil {
							return err
						}
						if preview.ReapprovalForbidden == nil {
							preview.ReapprovalForbidden = map[string]bool{}
						}
						preview.ReapprovalForbidden[op.ID] = forbidden
					}
				} else {
					preview.OtherPendingOperations = append(preview.OtherPendingOperations, op)
				}
			}
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// activityKeyConditionsAfterRelease は、T8（verify_met）の作業ログの after に残す「本番反映で
// 満たされる見込み」の達成条件の配列のキー（#451）。
const activityKeyConditionsAfterRelease = "conditions_after_release"

// loadConditionsAfterRelease は課題の最新の T8（verify_met）の作業ログから、本番反映で満たされる
// 見込みの達成条件を返す。完了確認待ちへ入る遷移は T8 だけなので、最新の T8 がいまの完了確認待ちを
// 作った検証である。キーが無い（区分の無い出力・人が進めた検証）なら nil。表示のためだけの値なので、
// 読めない値（取り込んだ・手で直した行など）は無いものとして扱い、承認・差し戻しを止めない。
func loadConditionsAfterRelease(ctx context.Context, tx *sql.Tx, cid int64) ([]string, error) {
	var after sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT after FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = ? ORDER BY id DESC LIMIT 1`,
		cid, string(OpVerifyMet)).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !after.Valid {
		return nil, nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(after.String), &m) != nil {
		return nil, nil
	}
	raw, ok := m[activityKeyConditionsAfterRelease]
	if !ok {
		return nil, nil
	}
	var conds []string
	if json.Unmarshal(raw, &conds) != nil {
		return nil, nil
	}
	if len(conds) == 0 {
		return nil, nil
	}
	return conds, nil
}

// PrepareApproval は approve の①（読み取り）。
func (s *Store) PrepareApproval(ctx context.Context, id string) (*ApprovalPreview, error) {
	return s.prepareApproval(ctx, id, nil, false)
}

// PrepareApprovalFor は PrepareApproval に、計画の予算の上限をサイズごとの既定から決めるための宣言を渡す版
// （API の承認の要約が使う。仕様の文書の値と、完了確認待ちなら画面の完了確認の値も、同じ読み取りで読む。agent が nil でも読む）。
func (s *Store) PrepareApprovalFor(ctx context.Context, id string, agent *AgentDeclaration) (*ApprovalPreview, error) {
	return s.prepareApproval(ctx, id, agent, true)
}

// PrepareRejection は reject の①（読み取り）。reason が
// strings.TrimSpace で空なら、端末を開く前に ErrValidation で拒否する
// （「差し戻しは理由を必須とする」。AC-48）。戻り値の形は PrepareApproval と
// 同じで、理由は呼び出し側が保持する。
//
// 差し戻しは release を承認しない（D12 の一括承認は完了確認にだけ伴う）
// ため、完了確認待ちの課題への差し戻しでは ReleaseEffect は未承認の不可逆
// 操作をすべて「同時には承認されない」側に分類する（要約と実挙動を一致させる
// ため）。これは「差し戻しの要約は、対応する承認の要約と同じ内容に、入力
// された理由を加えたもの」という規則の例外として仕様に明記済み
// （docs/features/m1-core.md の §承認・受入基準 41。Issue #40）。
func (s *Store) PrepareRejection(ctx context.Context, id string, reason string) (*ApprovalPreview, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, ErrValidation
	}
	return s.prepareApproval(ctx, id, nil, false)
}

// AnswerPreview は PrepareAnswerHold（と PrepareAnswerWithItems）が返す、answer の①（読み取り）の結果。
type AnswerPreview struct {
	ChallengeID string
	Title       string
	Question    string
	Answer      string // 入力された回答をそのまま返す（要約の組み立てに使う）
	// HoldID・TaskTitle は答える保留の ID（H-<番号>）と、結び付くタスクの題名（結び付かなければ空）。
	HoldID     string
	TaskTitle  string
	Version    int    // 表示時点の課題の版（ExecuteAnswer の ExpectedVersion にそのまま渡す）
	FromStatus Status // 回答が成立したときに戻る状態（保留に入る直前の状態）
	// Option・OptionLabel は選択肢で答えるときの、選んだ識別と、解決した見出し（選んでいなければ空）。
	// Answer は入力された回答の文（選択肢で答えるときは添え書き。無ければ空）。
	Option      string
	OptionLabel string
	// AnswerText は保留に記録する回答の文（composeHoldAnswer の組み立て。選ばないときは Answer と同じ）。
	// Options・OptionRequired はその保留の選択肢の並びと「識別の無い回答を断る」印。
	AnswerText     string
	Options        []HoldOption
	OptionRequired bool
	// SpecHoldReason は答える保留が下書きづくりの保留のときの理由（そうでなければ空）、SpecQuestions はその記録の残った問い。
	// SpecAnswers は選択肢 answer で答えるときに記録する、問いごとの答え（添え書きは含めない）。
	SpecHoldReason SpecDraftHoldReason
	SpecQuestions  []SpecDraftQuestion
	SpecAnswers    []SpecDraftAnswer
}

// PrepareAnswerHold は answer の①（読み取り）。答える保留（hold。H-<番号>。空なら、開いている保留が 1 つのときだけその保留）と、選ぶ選択肢の識別（option。空なら選ばない）を取る。
// option が空でないときは answer が空でもよく（見出しが回答の文になる）、返す値の OptionLabel に解決した見出しが入る。保留の選択肢に無い識別・選択肢を持たない保留への識別・
// 識別の無い回答を断る印のある保留への識別の無い回答・識別と replan の併用は、何も書かず ErrValidation（本人確認の前に断る）。
// 開いている保留が 2 つ以上で hold が空・hold がその課題の開いている保留でない・H-<番号>の形でないときは、何も書かず ErrValidation
// （2 つ以上のときの誤りの文に、開いている保留の ID・タスクの題名・問いの先頭を出す）。
func (s *Store) PrepareAnswerHold(ctx context.Context, id string, hold string, answer string, option string, replan bool) (*AnswerPreview, error) {
	return s.PrepareAnswerWithItems(ctx, id, hold, answer, option, replan, nil)
}

// PrepareAnswerWithItems は PrepareAnswerHold に、下書きの問いの保留への問いごとの答え（items。無ければ nil）を足した版。
// 下書きづくりの保留では、選択肢と items も検査する（proceed は下書きを読む）。items があるのに答える相手が下書きの問いの保留でない
// （課題が無い・対応待ちでない・保留を決められないときを含む）なら ErrSpecAnswersNotAccepted で、その訳の誤りも errors.Is で見分けられる。
func (s *Store) PrepareAnswerWithItems(ctx context.Context, id string, hold string, answer string, option string, replan bool, items []PlanAnswerItem) (*AnswerPreview, error) {
	// notAccepted は、保留を決める前の誤りを、items があるときだけ「問いごとの答えを受けられない」にも見分けられるようにする。
	notAccepted := func(err error) error {
		if len(items) == 0 {
			return err
		}
		return fmt.Errorf("%w: %w", ErrSpecAnswersNotAccepted, err)
	}
	if option != "" && replan {
		return nil, fmt.Errorf("%w: --option and --replan cannot be combined", ErrValidation)
	}
	if option == "" && strings.TrimSpace(answer) == "" && !replan {
		return nil, ErrValidation // --replan だけの回答は、保留の選択肢を読んでから断る（選択肢の一覧を誤りの文に出す）
	}

	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, notAccepted(ErrNotFound)
	}

	var preview AnswerPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		current, err := loadChallenge(ctx, tx, cid)
		if errors.Is(err, ErrNotFound) {
			return notAccepted(err)
		}
		if err != nil {
			return err
		}
		if IsTerminal(Table, StatusVocabulary, current.Status) {
			return notAccepted(ErrTerminalState)
		}
		if current.Status != StatusAwaitingHuman {
			return notAccepted(ErrInvalidTransition)
		}

		holdID, question, fromStatus, _, taskTitle, err := selectAnswerHold(ctx, tx, cid, current.ID, hold)
		if errors.Is(err, ErrValidation) {
			return notAccepted(err)
		}
		if err != nil {
			return err
		}
		spec, err := specDraftOfHold(ctx, tx, cid, holdID)
		if err != nil {
			return err
		}
		opts, required, err := loadHoldOptionsOf(ctx, tx, holdID)
		if err != nil {
			return err
		}
		// 選択肢の検査より先に断る（問いの保留でない相手には、どの選択肢でも同じ誤りを返す）。
		if err := requireSpecQuestionHold(spec, opts, items); err != nil {
			return err
		}
		composed, err := s.composeHoldAnswer(spec, opts, required, option, answer, items)
		if err != nil {
			return err
		}
		label := ""
		if composed.Chosen != nil {
			label = composed.Chosen.Label
		}

		preview = AnswerPreview{
			Option:         option,
			OptionLabel:    label,
			AnswerText:     composed.Text,
			Options:        opts,
			OptionRequired: required,
			ChallengeID:    current.ID,
			Title:          current.Title,
			HoldID:         formatHoldID(holdID),
			TaskTitle:      taskTitle,
			Question:       question,
			Answer:         answer,
			Version:        current.Version,
			FromStatus:     fromStatus,
		}
		if spec != nil {
			preview.SpecHoldReason, preview.SpecQuestions, preview.SpecAnswers = *spec.HoldReason, spec.Questions, composed.Spec.Answers
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// ApprovalRequest は ExecuteApproval の入力（approve・reject 共通。②
// ＝書き込み）。Decision が ApprovalDecisionRejected のときだけ Reason が
// 必須（非 nil かつ trim 非空）。ApprovalDecisionApproved のときは Reason は
// nil であること。HoldRelease は Decision==ApprovalDecisionApproved かつ対象が
// 完了確認待ち（T14）のときだけ true にできる（それ以外は CLI が usage_error で
// 先に拒否する＝core.OperationForApprove のコメント）。
type ApprovalRequest struct {
	ChallengeID     string
	ExpectedVersion int
	Decision        ApprovalDecision
	HoldRelease     bool
	Reason          *string
	// RejectedFields は課題の差し戻しでずれた欄（RejectedField の閉集合の値。重複は 1 つにし、
	// 閉集合の順に記録する）。差し戻し以外・閉集合の外の値は ErrValidation。
	RejectedFields []string

	// ReleaseHeads と ExcludedReleaseIDs は、完了確認（HoldRelease==false）で同時に承認する
	// release の ID と ① で取った head の組（Operation.ID と HeadSHA だけを使う）と、① が外した
	// release の ID。2 つの和集合が ② の時点の未承認の release の全体と一致しない入力・head が空の組・
	// 承認する組の head が最新の検証の head（記録があるとき）と異なる入力は、何も書かず ErrConflict。
	// 外した release は pending のまま残る。head は ② で取り直さず、承認の記録の head_sha にそのまま残す。
	// 完了確認以外（計画・差し戻し・HoldRelease）では使わない。
	ReleaseHeads       []ReleaseHead
	ExcludedReleaseIDs []string
	// HeadSources は、承認する組の head が検証の head と異なるとき、core が自分で比較して「既定ブランチの取り込みだけで
	// CI が通っている」ことを確かめるための取得の口。CLI の判定の申告は使わない。口が無い・確かめられない組は ErrConflict。
	HeadSources ReleaseHeadSources
	// Agent は、計画の承認で、枠のキーを持たない 1 個のタスクの枠を見直し前の決め方（サイズごとの既定）で決めるための宣言
	// （nil 可。nil のときそのタスクの枠は空のまま残り、読むときに見直し前の決め方の値になる）。計画の承認以外では使わない。
	Agent *AgentDeclaration

	// ProvisionalIDs は、完了の承認（T13・T14）で ① が見せた未確認の見てほしいものの ID の組（ApprovalPreview.ProvisionalIDs）。
	// ② の時点の組と（順序を問わず）一致しなければ、何も書かず ErrConflict。nil は空の組と同じで、組の無い要求は未確認の見てほしいものが
	// 無い課題でだけ受ける。経路 invoker の完了の承認・計画の承認・差し戻しでは照らさない（渡されても無視する）。
	ProvisionalIDs []string

	// inTx は、計画の承認（Decision==Approved で対象が計画の承認待ち）のとき、承認の書き込みの最後に、同じトランザクションの中で呼ぶ非公開の口。
	// 承認した計画の版を渡す。誤りを返すと、承認ごと巻き戻る。core の外からは設定できない（スーパーバイザーの計画の承認の出番が、直前の検査と対処の記録を
	// 承認と同じ書き込みにするために使う。nil なら何もしない）。
	inTx func(ctx context.Context, tc *transitionCtx, planVersion int64) error
}

// ExecuteApproval は approve（T5・T13・T14）・reject（T6・T15）の②（書き込み）。
// 確認が成立した（att が有効な）ことと、表示時点の版（ExpectedVersion）が
// まだ最新であることを条件に、承認の記録・遷移・作業ログを 1 つの
// トランザクションで行う。版が変わっていれば ErrConflict。
//
// D12: 完了確認（T13。Decision==Approved かつ HoldRelease==false）は、
// 同じトランザクションでその課題の未承認の release をすべて自動承認する
// （承認の記録・作業ログのエントリは、完了確認そのものとは別に、release
// ごとに1件ずつ残る）。HoldRelease==true（T14）では release を一切承認せず
// 未承認のまま残す。
func (s *Store) ExecuteApproval(ctx context.Context, req ApprovalRequest, att Attestation) (*Challenge, *Approval, error) {
	switch req.Decision {
	case ApprovalDecisionApproved:
		if req.Reason != nil {
			return nil, nil, ErrValidation
		}
	case ApprovalDecisionRejected:
		if req.Reason == nil || strings.TrimSpace(*req.Reason) == "" {
			return nil, nil, ErrValidation
		}
		if req.HoldRelease {
			return nil, nil, ErrValidation
		}
	default:
		return nil, nil, ErrValidation
	}

	rejectedFields, ok := NormalizeRejectedFields(req.RejectedFields)
	if !ok || (len(rejectedFields) > 0 && req.Decision != ApprovalDecisionRejected) {
		return nil, nil, ErrValidation
	}
	var rejectedFieldsVal any
	var rejectedFieldsOut []string
	if len(rejectedFields) > 0 {
		for _, f := range rejectedFields {
			rejectedFieldsOut = append(rejectedFieldsOut, string(f))
		}
		b, err := json.Marshal(rejectedFieldsOut)
		if err != nil {
			return nil, nil, err
		}
		rejectedFieldsVal = string(b)
	}

	if req.Decision == ApprovalDecisionRejected && !attestationPermits(att, req.ChallengeID, actionReject) {
		return nil, nil, ErrVerificationRejected
	}

	op := OpReject
	if req.Decision == ApprovalDecisionApproved {
		op = OperationForApprove(req.HoldRelease)
	}

	// 検証の head と異なる head の承認は、core が自分で比較して確かめる（取得はトランザクションの外）。
	var assessed map[int64]*ReleaseHeadAssessment
	if req.Decision == ApprovalDecisionApproved && !req.HoldRelease && len(req.ReleaseHeads) > 0 {
		heads := make(map[int64]string, len(req.ReleaseHeads))
		for _, rh := range req.ReleaseHeads {
			oid, ok := parseOperationID(rh.Operation.ID)
			if !ok || rh.HeadSHA == nil {
				continue
			}
			heads[oid] = strings.TrimSpace(*rh.HeadSHA)
		}
		var err error
		if assessed, err = s.assessHeadsForApproval(ctx, heads, req.HeadSources); err != nil {
			return nil, nil, err
		}
	}

	var approvalOut Approval
	apply := func(ctx context.Context, tc *transitionCtx) error {
		kind, ok := approvalKindForStatus(tc.current.Status)
		if !ok {
			// Lookup(current.Status, op) がここまでに成功しているため、
			// current.Status は必ず承認待ちの2状態のいずれか
			// （runTransition の判定順を参照）。到達しないはずの
			// fail-closed な防御。
			return fmt.Errorf("core: cannot determine approval kind for status %q", tc.current.Status)
		}

		// 人の完了の承認（T13・T14）は、計画にまだ入っていない直しが残っていれば断る（自動の完了も同じ。決定 16）。経路 invoker の承認は
		// 仮決めに触れず、見せた組も照らさない（決定 17）。人の承認は、見せた組と今の組が違えば断る（決定 15・22）。
		var confirmReviews []ProvisionalDecision
		if kind == ApprovalKindCompletion && req.Decision == ApprovalDecisionApproved {
			corrections, err := provisionalCorrectionsNotInPlan(ctx, tc.tx, tc.id)
			if err != nil {
				return err
			}
			if len(corrections) > 0 {
				return errCorrectionsNotInPlan(len(corrections))
			}
			if att.Channel() != ChannelInvoker {
				if confirmReviews, err = pendingReviewDecisions(ctx, tc.tx, tc.id); err != nil {
					return err
				}
				if !sameIDSet(confirmReviews, req.ProvisionalIDs) {
					return errProvisionalSetChanged()
				}
			}
		}

		var reasonVal any
		if req.Decision == ApprovalDecisionRejected {
			reasonVal = *req.Reason
		}

		// 計画の承認は、要約に表示した計画の版（この時点の最新の計画。版が変われば
		// 課題の版も進み ErrConflict になるので、Prepare が見せた版と同じ）も記録する。
		// 委譲は target_version（課題の版）ではなくこの値で計画を引く。
		var planVersionVal any
		var planVersionOut *int
		if kind == ApprovalKindPlan && req.Decision == ApprovalDecisionApproved {
			var pv sql.NullInt64
			if err := tc.tx.QueryRowContext(ctx,
				`SELECT MAX(version) FROM task_plan WHERE challenge_id = ?`, tc.id).Scan(&pv); err != nil {
				return err
			}
			if !pv.Valid {
				return fmt.Errorf("core: challenge %s is awaiting_plan_approval but has no plan", tc.current.ID)
			}
			planVersionVal = pv.Int64
			v := int(pv.Int64)
			planVersionOut = &v
		}

		relaySession, relayQuote := att.relayColumns()
		approvalRes, err := tc.tx.ExecContext(ctx,
			`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, plan_version, actor, channel, verification, reason, decided_at, relay_session, relay_quote, rejected_fields)
			 VALUES (?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			tc.id, string(kind), string(req.Decision), tc.current.Version, planVersionVal, att.Actor(), string(att.Channel()), string(att.Verification()), reasonVal, tc.nowStr, relaySession, relayQuote, rejectedFieldsVal,
		)
		if err != nil {
			return err
		}
		approvalRowID, err := approvalRes.LastInsertId()
		if err != nil {
			return err
		}
		if err := s.recordApprovalOccurrence(ctx, tc, kind, req.Decision, approvalRowID); err != nil {
			return err
		}
		// 人の完了の承認は、見せた未確認の見てほしいものを、承認と同じ書き込みで同じ時刻・経路・方式で認める。
		for _, d := range confirmReviews {
			n, _ := parseProvisionalDecisionID(d.ID)
			d := d
			if err := confirmProvisionalInTx(ctx, tc.tx, tc.rec, att, &d, n, map[string]any{"completion_approval": formatApprovalID(approvalRowID)}); err != nil {
				return err
			}
		}
		// 計画の承認は、答えの無い問いへの推奨の記録・タスクの行の作成・統合先を使うかの記録を、同じトランザクションで行う。
		if kind == ApprovalKindPlan && req.Decision == ApprovalDecisionApproved && planVersionOut != nil {
			if err := onPlanApproved(ctx, tc, att, int64(*planVersionOut), req.Agent); err != nil {
				return err
			}
			if req.inTx != nil {
				if err := req.inTx(ctx, tc, int64(*planVersionOut)); err != nil {
					return err
				}
			}
		}
		// 本番反映のやり直し（#485）で置き換えられた前の完了確認に、この承認を結ぶ。
		if kind == ApprovalKindCompletion && req.Decision == ApprovalDecisionApproved {
			if err := linkSupersededApprovals(ctx, tc.tx, tc.id, approvalRowID); err != nil {
				return err
			}
			// 課題が完了になるので、終わっていないタスク（オーケストレーターが直接行った完了を承認したときに残る）を取りやめる。
			if err := cancelUnfinishedTasks(ctx, tc.tx, tc.rec, tc.id); err != nil {
				return err
			}
		}

		tc.after["approval_kind"] = string(kind)
		tc.after["decision"] = string(req.Decision)
		tc.after["target_version"] = tc.current.Version
		att.addRelayTo(tc.after)
		if req.Decision == ApprovalDecisionRejected {
			tc.after["reason"] = *req.Reason
		}
		if rejectedFieldsOut != nil {
			tc.after["rejected_fields"] = rejectedFieldsOut
		}

		approvalOut = Approval{
			ID:            formatApprovalID(approvalRowID),
			Kind:          kind,
			Decision:      req.Decision,
			OperationID:   nil,
			TargetVersion: tc.current.Version,
			PlanVersion:   planVersionOut,
			Actor:         att.Actor(),
			Channel:       string(att.Channel()),
			Verification:  string(att.Verification()),
			Reason:        req.Reason,
			DecidedAt:     tc.now,

			RejectedFields: rejectedFieldsOut,
		}
		approvalOut.RelaySession, approvalOut.RelayQuote = att.relayPtrs()

		// 親が直接した完了の差し戻し（T15 の戻り先が対応待ち）は、「親が直接やる」保留を立てて戻す。
		// 問いの文は差し戻しの理由（#481）。
		if req.Decision == ApprovalDecisionRejected && tc.target == StatusAwaitingHuman {
			if err := raiseParentDirectHoldOnReject(ctx, tc, *req.Reason); err != nil {
				return err
			}
		}

		// 完了の差し戻しは、その課題の未実行の release を同じトランザクションで取り消す。
		if kind == ApprovalKindCompletion && req.Decision == ApprovalDecisionRejected {
			// 課題が進行中へ戻るとき、承認済みの計画の版の done のタスクを in_progress にする。
			// オーケストレーターの直接の完了の差し戻し（保留へ戻る）ではタスクの状態を変えない。
			// 統合先を使う課題は、計画を作り直す道へ送られ（分類済へ戻る）、タスクを済みのまま残す。
			if tc.target == StatusInProgress {
				if err := reopenDoneTasks(ctx, tc.tx, tc.rec, tc.id); err != nil {
					return err
				}
			}
			withdrawn, running, err := withdrawUnexecutedReleases(ctx, tc, releaseWithdrawReasonCompletionRejected)
			if err != nil {
				return err
			}
			approvalOut.WithdrawnReleases, approvalOut.RunningReleases = withdrawn, running
			if len(withdrawn) > 0 {
				tc.after["withdrawn_releases"] = withdrawn
			}
			if len(running) > 0 {
				tc.after["running_releases"] = running
			}
		}

		// D12: 完了確認（HoldRelease==false）は、同じトランザクションで
		// その課題の未承認の release をすべて自動承認する。完了確認と
		// release ごとの承認は、それぞれ別の approval 行・別の作業ログの
		// エントリとして残る（この if の外で1件だけ積んだ上の approvalOut・
		// activity とは別に、release の数だけ積む）。T14（HoldRelease==true）・
		// 計画の承認（kind==ApprovalKindPlan）・reject では行わない。
		if approvesPendingReleases(kind, req.Decision, req.HoldRelease) {
			if err := autoApproveReleases(ctx, tc, att, req, assessed); err != nil {
				return err
			}
		}
		return nil
	}

	c, err := s.verifiedTransition(ctx, att, req.ChallengeID, req.ExpectedVersion, op, NoStatus, nil, apply)
	if err != nil {
		return nil, nil, err
	}
	return c, &approvalOut, nil
}

// sameIDSet は、仮決めの一覧 ds の ID の集合と、ids（要求の組。順序・nil を問わない）が一致するか。重複・知らない ID・過不足は不一致。
func sameIDSet(ds []ProvisionalDecision, ids []string) bool {
	if len(ds) != len(ids) {
		return false
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	if len(want) != len(ds) {
		return false
	}
	for _, d := range ds {
		if !want[d.ID] {
			return false
		}
	}
	return true
}

// recordApprovalOccurrence は計画・完了確認と差し戻しの発生を、承認の行と同じ
// トランザクションの中で 1 行作る。種類は承認の種類（kind）と決定で決め、
// rejected_fields の有無では決めない。参照はその承認の行（完了確認は kind=completion の行。
// release ごとの承認の行ではない）。周は作らない経路なので NULL。計画の承認は発生を作らない。
func (s *Store) recordApprovalOccurrence(ctx context.Context, tc *transitionCtx, kind ApprovalKind, decision ApprovalDecision, approvalRowID int64) error {
	var occKind OccurrenceKind
	outcome := OccurrenceOutcomeBad
	switch {
	case kind == ApprovalKindPlan && decision == ApprovalDecisionRejected:
		occKind = OccurrenceKindPlanRejected
	case kind == ApprovalKindCompletion && decision == ApprovalDecisionRejected:
		occKind = OccurrenceKindCompletionRejected
	case kind == ApprovalKindCompletion && decision == ApprovalDecisionApproved:
		occKind = OccurrenceKindCompletionApproved
		good, err := completionApprovedIsGood(ctx, tc.tx, tc.id)
		if err != nil {
			return err
		}
		if good {
			outcome = OccurrenceOutcomeGood
		}
	default:
		return nil
	}
	return s.insertOccurrenceRow(tc.tx, occurrenceInput{
		ChallengeID: tc.id,
		Kind:        occKind,
		Ref:         OccurrenceRef{ApprovalID: &approvalRowID},
		Outcome:     outcome,
		At:          tc.now,
	})
}

// completionApprovedIsGood は M45H21 の規則。その課題の最新の計画の承認の行より後に
// completion_rejected と verification_not_met の発生が無ければ true。差し戻しの行は
// plan_version を持たないので、区切りは承認の行の id（completion_rejected）と日時
// （verification_not_met。参照が承認の行とは限らない）で取る。計画の承認の行が無ければ全体を見る。
func completionApprovedIsGood(ctx context.Context, tx *sql.Tx, challengeID int64) (bool, error) {
	var planID sql.NullInt64
	var planAt sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT id, decided_at FROM approval WHERE challenge_id = ? AND kind = ? AND decision = ? ORDER BY id DESC LIMIT 1`,
		challengeID, string(ApprovalKindPlan), string(ApprovalDecisionApproved)).Scan(&planID, &planAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM occurrence
		  WHERE challenge_id = ?
		    AND ((kind = ? AND approval_id > ?) OR (kind = ? AND created_at >= ?))`,
		challengeID,
		string(OccurrenceKindCompletionRejected), planID.Int64,
		string(OccurrenceKindVerificationNotMet), planAt.String,
	).Scan(&n); err != nil {
		return false, err
	}
	return n == 0, nil
}

// autoApproveReleases は tc.id の課題が持つ未承認（state="pending"）の
// release をすべて承認する（D12）。呼び出し元（ExecuteApproval の apply）と
// 同じトランザクション・同じ nowStr（decided_at・activity.at）を使う。
// release ごとに: (1) operation.state を "approved" にし version を1増やす、
// (2) approval 行を1件（operation_id・kind=release つき）記録する、
// (3) 作業ログへ entity="operation" のエントリを1件記録する。
//
// 承認する release は req.ReleaseHeads の組だけで、req の組と外した release（req.ExcludedReleaseIDs）の
// 和集合が未承認の release の全体と一致しなければ、何も書かず ErrConflict を返す（外した release は
// pending のまま残る）。承認する組に、直前の試行の結果が merged_unapproved の release が入っていれば、
// 何も書かず ReapprovalForbiddenError（verification_rejected）を返す。
func autoApproveReleases(ctx context.Context, tc *transitionCtx, att Attestation, req ApprovalRequest, assessed map[int64]*ReleaseHeadAssessment) error {
	rows, err := tc.tx.QueryContext(ctx,
		`SELECT id, version, ref FROM operation WHERE challenge_id = ? AND kind = ? AND state = ? ORDER BY id ASC`,
		tc.id, string(OperationKindRelease), string(OperationStatePending),
	)
	if err != nil {
		return err
	}
	type pendingRelease struct {
		id      int64
		version int
		ref     *string
	}
	var pending []pendingRelease
	for rows.Next() {
		var p pendingRelease
		var ref sql.NullString
		if err := rows.Scan(&p.id, &p.version, &ref); err != nil {
			_ = rows.Close()
			return err
		}
		if ref.Valid {
			v := ref.String
			p.ref = &v
		}
		pending = append(pending, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	// 入力の検査。承認する組（head つき）と外した release が互いに素で、和集合が未承認の
	// release の全体と一致すること。
	pendingIDs := make(map[int64]bool, len(pending))
	for _, p := range pending {
		pendingIDs[p.id] = true
	}
	seen := make(map[int64]bool, len(pending))
	heads := make(map[int64]string, len(req.ReleaseHeads))
	for _, rh := range req.ReleaseHeads {
		oid, ok := parseOperationID(rh.Operation.ID)
		if !ok || !pendingIDs[oid] || seen[oid] {
			return ErrConflict
		}
		seen[oid] = true
		if rh.HeadSHA == nil || strings.TrimSpace(*rh.HeadSHA) == "" {
			return ErrConflict
		}
		heads[oid] = strings.TrimSpace(*rh.HeadSHA)
	}
	for _, id := range req.ExcludedReleaseIDs {
		oid, ok := parseOperationID(id)
		if !ok || !pendingIDs[oid] || seen[oid] {
			return ErrConflict
		}
		seen[oid] = true
	}
	if len(seen) != len(pending) {
		return ErrConflict
	}
	recordMergeIn := make(map[int64]string, len(pending))
	for _, p := range pending {
		head, approve := heads[p.id]
		if !approve {
			continue
		}
		// 直前の試行の結果が merged_unapproved の release は、CLI の判定に関わらず承認しない
		// （M45H16。--relayed の経路でも同じ）。承認する組に入っていたら何も書かず終える。
		if err := rejectReapproval(ctx, tc.tx, p.id); err != nil {
			return err
		}
		verified, err := latestVerifiedHead(ctx, tc.tx, p.ref)
		if err != nil {
			return err
		}
		ok, record, _ := releaseHeadVerdict(verified, head, assessed[p.id], false)
		if !ok {
			return ErrConflict
		}
		if record {
			recordMergeIn[p.id] = *verified
		}
	}

	for _, p := range pending {
		head, approve := heads[p.id]
		if !approve {
			continue
		}
		// 書き込みの形（operation の更新・approval 行・作業ログのエントリ）は
		// 単独の承認と同じ実装を共有する（operation.go の
		// approveOperationInTx。self-review 指摘）。課題の版はこの経路では
		// 増やさない（完了の遷移そのものが 1 回だけ +1 する）。
		if _, _, err := approveOperationInTx(ctx, tc.tx, tc.rec, operationApprovalWrite{
			opID:        p.id,
			challengeID: tc.id,
			version:     p.version,
			decision:    ApprovalDecisionApproved,
			att:         att,
			nowStr:      tc.nowStr,
			headSHA:     head,
			mergeInHead: recordMergeIn[p.id],
		}); err != nil {
			return err
		}
	}
	return nil
}

// AnswerRequest は ExecuteAnswer の入力（②＝書き込み）。
type AnswerRequest struct {
	ChallengeID     string
	ExpectedVersion int
	Answer          string
	// Replan は回答に付ける「範囲が変わる」印。真なら、委譲を再開せず、課題を計画の作り直し（分類済）へ戻す。
	// 保留の直前の状態が進行中・検証中でなければ ErrValidation（何も書かない）。
	Replan bool
	// Option は回答で選ぶ選択肢の識別（空なら選ばない）。空でなければ Answer は添え書き（空でもよい）で、回答の文は選んだ選択肢の
	// 見出し（添え書きがあれば「見出し・改行・添え書き」）。保留の選択肢から解決し直して記録する（answer_option）。
	// 保留に無い識別・選択肢を持たない保留への識別・Replan との併用・識別の無い回答を断る印のある保留への識別の無い回答は、
	// ErrValidation（何も書かない）。
	Option string
	// HoldID は答える保留（H-<番号>。確かめたときと同じ保留）。HoldQuestion・HoldOptions・HoldOptionRequired は確かめたときの保留の問いと選択肢。
	// HoldID が空でなければ、課題の版（ExpectedVersion）ではなく保留で照合する（開いたままで、問いと選択肢が同じなら通す。閉じていた・変わっていたら ErrConflict）。
	// 空のときは、開いている保留が 1 つなら課題の版で照合し、2 つ以上は ErrValidation。
	HoldID             string
	HoldQuestion       string
	HoldOptions        []HoldOption
	HoldOptionRequired bool
	// Agent・Conn は、足す依頼の保留で保存した出力を検査するとき、および Codex の仕様下書きの明示承認で元文書を確かめる宣言
	// （nil なら core が作業ディレクトリの宣言を読む）。
	Agent *AgentDeclaration
	Conn  *ConnectorsDeclaration
	// Items は下書きの問いの保留への問いごとの答え。選択肢 answer と一緒のときだけ受ける（ほかの保留・選択肢と一緒なら ErrValidation）。
	// 答えの無い問いには、推奨を答えたことになる。
	Items []PlanAnswerItem
	// HoldCheck は、画面が読んだときの保留の照合の値（Hold.Check）。経路 ui の回答では必須で、書き込みの中でいまの値と同じことを確かめる
	// （違えば ErrConflict）。経路 ui の回答は HoldID も必須。ほかの経路は使わない。
	HoldCheck string
}

// ExecuteAnswer は answer（T12）の②（書き込み）。「保留に入る直前の状態」は
// 版が一致していることを確認した直後、このトランザクションの中で改めて
// 「その時点で未回答の保留」を読んで決める（PrepareAnswerWithItems と同じクエリ）。
// ExpectedVersion が一致していれば、Prepare の時点から保留の集合は変わって
// いない（保留を増減させる操作は必ず課題の版も進めるため）ので、この
// 再読み込みは Prepare が見たのと同じ行を指す。
func (s *Store) ExecuteAnswer(ctx context.Context, req AnswerRequest, att Attestation) (*Challenge, *Hold, error) {
	if req.Option == "" && strings.TrimSpace(req.Answer) == "" && !req.Replan {
		return nil, nil, ErrValidation // --replan だけの回答は、保留の選択肢を読んでから断る（resolveAnswerOption）
	}
	if req.Option != "" && req.Replan {
		return nil, nil, fmt.Errorf("%w: --option and --replan cannot be combined", ErrValidation)
	}

	if !attestationPermits(att, req.ChallengeID, actionAnswer) {
		return nil, nil, ErrVerificationRejected
	}
	// 足す依頼の保留の問いの出し直しは遷移の前に書くので、問いごとの答えと一緒にできない選択肢は先に断る。
	if len(req.Items) > 0 && req.Option == taskAddOptionAdd {
		return nil, nil, fmt.Errorf("%w: %w", ErrValidation, ErrSpecAnswersNotAccepted)
	}

	answerText := req.Answer
	var chosenOption *string
	var holdOut Hold
	var holdID int64
	var holdReasonValue holdReason
	var holdTaskID sql.NullInt64
	// replan は計画を作り直す回答か（--replan、または足す依頼の保留で選んだ「計画を作り直す」）。
	replan := req.Replan
	// spec は答える保留が下書きづくりの保留のときの記録、specReply は記録に足す中身。
	var spec *SpecDraft
	var specReply specDraftReply
	// sliceSplit は答える保留が分けるかの保留のときの、区切りを分ける記録。
	var sliceSplit *sliceSplitAnswer

	resolvePreceding := func(ctx context.Context, tx *sql.Tx, cid int64, current *Challenge) (Status, error) {
		id, question, fromStatus, raisedAt, _, err := selectAnswerHold(ctx, tx, cid, current.ID, req.HoldID)
		if err != nil {
			return "", err
		}
		holdID = id
		spec, err = specDraftOfHold(ctx, tx, cid, id)
		if err != nil {
			return "", err
		}
		if sliceSplit, err = loadSliceSplitAnswer(ctx, tx, cid, id); err != nil {
			return "", err
		}
		opts, required, err := loadHoldOptionsOf(ctx, tx, id)
		if err != nil {
			return "", err
		}
		if err := requireSpecQuestionHold(spec, opts, req.Items); err != nil {
			return "", err
		}
		// 書き込みの前に確かめる。確かめ（PrepareAnswerWithItems…）を通らない画面の回答も、ここで断る。
		composed, err := s.composeHoldAnswer(spec, opts, required, req.Option, req.Answer, req.Items)
		if err != nil {
			return "", err
		}
		answerText, specReply = composed.Text, composed.Spec
		if composed.Chosen != nil {
			chosenOption = &composed.Chosen.ID
		}
		replan = req.Replan || isTaskAdditionReplanChoice(ctx, tx, id, chosenOption) || isFailureReplanChoice(ctx, tx, id, chosenOption)
		if replan {
			if err := checkReplanAllowed(ctx, tx, cid); err != nil {
				return "", err
			}
		}
		var runID sql.NullInt64
		var kind string
		var reason, scope sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT run_id, kind, reason, task_id, scope FROM hold WHERE id = ?`, id).Scan(&runID, &kind, &reason, &holdTaskID, &scope); err != nil {
			return "", err
		}
		holdReasonValue = holdReason(reason.String)
		// 返す保留には、回答した保留の ID・止める範囲・結び付くタスクを入れる（この 3 つは保留の一覧の読みと同じ値。止まり方・スーパーバイザーの欄は入れない）。
		holdOut = Hold{HoldID: formatHoldID(id), Scope: HoldScope(scope.String), Kind: HoldKind(kind), Question: question, FromStatus: fromStatus, RaisedAt: raisedAt, Options: opts, OptionRequired: required}
		if holdTaskID.Valid {
			v := formatTaskID(holdTaskID.Int64)
			holdOut.TaskID = &v
		}
		if runID.Valid {
			v := formatRunID(runID.Int64)
			holdOut.RunID = &v
		}
		return fromStatus, nil
	}

	apply := func(ctx context.Context, tc *transitionCtx) error {
		relaySession, relayQuote := att.relayColumns()
		// 選ばれた識別を読む使う側は、回答を記録する前（保留がまだ開いている間）に呼ぶ。開いている保留の書き換え（editHoldText）が使える。
		if chosenOption != nil && s.answerOptionUse != nil {
			if err := s.answerOptionUse(ctx, tc, holdID, *chosenOption); err != nil {
				return err
			}
		}
		if chosenOption != nil && holdReasonValue == holdReasonTaskAddOverLimit {
			if err := applyTaskAdditionAnswer(ctx, tc, att, s.answerDecls(req), holdID, *chosenOption); err != nil {
				return err
			}
		}
		if chosenOption != nil {
			if err := applyIssueCreationAnswer(ctx, tc, holdID, *chosenOption); err != nil {
				return err
			}
		}
		if err := writeHoldAnswer(ctx, tc, holdAnswerWrite{
			HoldID: holdID, Answer: answerText, By: att.Actor(), Channel: att.Channel(), Verification: att.Verification(),
			RelaySession: relaySession, RelayQuote: relayQuote, Replan: replan, Option: chosenOption,
			Reason: holdReasonValue, TaskID: holdTaskID,
		}); err != nil {
			return err
		}
		if spec != nil {
			if specDraftEndsWithBase(spec, *chosenOption) {
				var err error
				specReply.BaseSHA256, err = s.ownerSpecDraftBaseVersion(ctx, tc.tx, tc.id, spec, req)
				if err != nil {
					return err
				}
			}
			if err := applySpecDraftAnswer(ctx, tc, spec, *chosenOption, specReply); err != nil {
				return err
			}
		}
		if sliceSplit != nil && chosenOption != nil && *chosenOption == sliceSplitOptionSingle {
			if err := applySliceSplitSingle(ctx, tc, att); err != nil {
				return err
			}
		}

		// S3（Issue #39）: 未設定（保留の answer が無い）から値が入るので、
		// before にそのキーを null で載せる（plan の plan_version・classify の
		// priority・edit の urgency とそろえる）。
		if chosenOption != nil && holdTaskID.Valid {
			stop, err := isDelegationStopHold(ctx, tc.tx, holdID)
			if err != nil {
				return err
			}
			if stop {
				if err := applyFailureAnswer(ctx, tc, holdTaskID.Int64, *chosenOption); err != nil {
					return err
				}
			}
		}
		tc.before["answer"] = nil
		tc.after["answer"] = answerText
		tc.after["hold_id"] = formatHoldID(holdID)
		if chosenOption != nil {
			tc.after["answer_option"] = *chosenOption
		}
		if len(specReply.Changed) > 0 {
			tc.after["changed_questions"] = specReply.Changed
		}
		if replan {
			tc.after["replan"] = true
		}
		att.addRelayTo(tc.after)

		answer := answerText
		holdOut.AnswerOption = chosenOption
		answeredAt := tc.now
		answeredBy := att.Actor()
		holdOut.Answer = &answer
		holdOut.AnsweredAt = &answeredAt
		holdOut.AnsweredBy = &answeredBy
		ch, ver := string(att.Channel()), string(att.Verification())
		holdOut.AnsweredChannel, holdOut.AnsweredVerification = &ch, &ver
		holdOut.RelaySession, holdOut.RelayQuote = att.relayPtrs()
		holdOut.Replan = replan
		return nil
	}

	p, err := verifiedTransitionParams(att, req.ChallengeID, req.ExpectedVersion, OpAnswer, NoStatus, resolvePreceding, req.Replan, func() bool { return replan })
	if err != nil {
		return nil, nil, err
	}
	uiAnswer := att.channel == ChannelUI
	if uiAnswer {
		// 経路 ui の回答の限りと保留の照合は、下の書き込みの中で先に確かめる（保留の照合は checkUIAnswer が行うので、遷移の入口では行わない）。
		p.holdCheck = func(context.Context, *sql.Tx, int64) error { return nil }
	} else if req.HoldID != "" {
		p.holdCheck = func(ctx context.Context, tx *sql.Tx, cid int64) error {
			return checkAnswerHoldUnchanged(ctx, tx, cid, req.HoldID, req.HoldQuestion, req.HoldOptions, req.HoldOptionRequired)
		}
	}
	cid, ok := parseChallengeID(req.ChallengeID)
	if !ok {
		return nil, nil, ErrNotFound
	}
	// split の回答は元の課題を取り下げるので、取り下げと同じく、異常終了した委譲の run を先に回収する。
	if req.Option == sliceSplitOptionSplit {
		if err := s.ReapInterruptedRuns(ctx); err != nil {
			return nil, nil, err
		}
	}
	var c *Challenge
	err = s.mutateAsRun(ctx, p.actor, p.channel, p.verification, p.runID, func(tx *sql.Tx, rec *activityRecorder) error {
		if uiAnswer {
			if err := checkUIAnswer(ctx, tx, cid, req); err != nil {
				return err
			}
		}
		// 足す依頼の保留に「足す」で答えるときは、回答を成立させる前に、足した後の見込みを計算し直す。選択肢の説明の額と違えば、
		// 回答を成立させず、成功の書き込みとして問いを出し直す（エラーで巻き戻さない）。
		if req.Option == taskAddOptionAdd {
			reissuedHoldID, err := s.reissueOverLimitQuestion(ctx, tx, rec, p, cid, req)
			if err != nil {
				return err
			}
			if reissuedHoldID != 0 {
				var err error
				c, holdOut, err = loadReissuedHold(ctx, tx, cid, reissuedHoldID)
				return err
			}
		}
		var err error
		c, err = s.transitionInTx(ctx, tx, rec, p, cid, apply)
		if err == nil && sliceSplit != nil && chosenOption != nil && *chosenOption == sliceSplitOptionSplit {
			c, err = s.applySliceSplit(ctx, tx, rec, p, c, sliceSplit)
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	// 下書きは、省く書き込みが成立した後に消す（消せなくても回答は成立している）。
	if spec != nil && chosenOption != nil && *chosenOption == specDraftOptionSkip {
		s.discardSpecDraft(ctx, cid, att.Actor())
	}
	if sliceSplit != nil && chosenOption != nil {
		switch *chosenOption {
		case sliceSplitOptionSingle:
			s.discardRequirementEvidence(ctx, sliceSplit.evidencePath, "challenge", cid, att.Actor())
		case sliceSplitOptionSplit:
			// 元の課題は取り下げになったので、取り下げの遷移（runTransition）と同じ下書きの後始末をする。
			s.cleanupSpecDraft(ctx, cid, att.Actor())
			s.discardWithdrawnSpecDraft(ctx, cid, att.Actor())
		}
	}
	return c, &holdOut, nil
}

// releaseWithdrawReasonCompletionRejected は、完了の差し戻しで未実行の release を取り消すときの作業ログの理由の文。
const releaseWithdrawReasonCompletionRejected = "課題の完了が差し戻されたため、未実行のmain マージを取り消した"

// withdrawUnexecutedReleases は完了の差し戻し・仮決めの直し（reason が作業ログの理由の文）と同じトランザクションで、tc.id の課題の未実行の release
// （承認待ち・承認済み）を closed（理由 challenge_rejected）にし、作業ログへ理由つきで残す。差し戻した
// 課題を直して再び完了を承認すると新しい release が立つので、取り消した行は履歴として残す。
// 試行が終わっていない（マージを依頼している最中の）release は止めず、running として返す。
func withdrawUnexecutedReleases(ctx context.Context, tc *transitionCtx, reason string) (withdrawn, running []string, err error) {
	rows, err := tc.tx.QueryContext(ctx,
		`SELECT id, version, state FROM operation WHERE challenge_id = ? AND kind = ? AND state IN (?, ?) ORDER BY id ASC`,
		tc.id, string(OperationKindRelease), string(OperationStatePending), string(OperationStateApproved))
	if err != nil {
		return nil, nil, err
	}
	type target struct {
		id      int64
		version int
		state   string
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.version, &t.state); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	for _, t := range targets {
		action, stale, err := releaseOnCompletionRejection(ctx, tc.tx, t.id, tc.now)
		if err != nil {
			return nil, nil, err
		}
		switch action {
		case rejectReleaseKeep:
			continue
		case rejectReleaseRunning:
			running = append(running, formatOperationID(t.id))
			continue
		}
		if stale != nil {
			// 止まった試行は取り下げ（withdraw）・`op exec` の再実行と同じく interrupted として閉じてから行を閉じる。
			if err := closeOperationExecution(ctx, tc.tx, stale.ID, closeOperationExecutionInput{EndedAt: tc.now, Result: ExecutionResultInterrupted}); err != nil {
				return nil, nil, err
			}
		}
		res, err := tc.tx.ExecContext(ctx,
			`UPDATE operation SET state = ?, version = ?, closed_reason = ?, closed_at = ? WHERE id = ? AND version = ? AND state = ?`,
			string(OperationStateClosed), t.version+1, string(ClosedReasonChallengeRejected), tc.nowStr, t.id, t.version, t.state)
		if err != nil {
			return nil, nil, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, nil, err
		} else if n != 1 {
			return nil, nil, fmt.Errorf("core: reject completion: expected to close operation %s, updated %d rows", formatOperationID(t.id), n)
		}
		if err := tc.rec.record("operation", t.id, ActivityActionOpClose,
			map[string]any{"state": t.state},
			map[string]any{"state": string(OperationStateClosed), "version": t.version + 1, "closed_reason": string(ClosedReasonChallengeRejected),
				"reason": reason}); err != nil {
			return nil, nil, err
		}
		withdrawn = append(withdrawn, formatOperationID(t.id))
	}
	return withdrawn, running, nil
}

// rejectReleaseAction は完了の差し戻しで未実行の release 1 件をどう扱うか。
type rejectReleaseAction int

const (
	// rejectReleaseWithdraw は取り消す（closed・challenge_rejected）。
	rejectReleaseWithdraw rejectReleaseAction = iota
	// rejectReleaseRunning は試行が終わっていない（止まっていない）ので止めずに残す（マージされうる）。
	rejectReleaseRunning
	// rejectReleaseKeep は直前の試行が merged_unapproved で、本番反映の片付け（release_tidy）に任せて触らない。
	rejectReleaseKeep
)

// releaseOnCompletionRejection は完了の差し戻しでの未実行の release（opID）の扱いを決める規則の正本。
// 差し戻しの要約（prepareApproval）と差し戻しの書き込み（withdrawUnexecutedReleases）が共有する。
// 取り消す release に止まった（stale の）試行があれば、それを stale で返す（書き込み側が interrupted として閉じる）。
func releaseOnCompletionRejection(ctx context.Context, tx *sql.Tx, opID int64, now time.Time) (rejectReleaseAction, *operationExecutionRow, error) {
	last, err := latestOperationExecution(ctx, tx, opID)
	if err != nil {
		return 0, nil, err
	}
	stale := false
	if last != nil && last.open() {
		stale = releaseAttemptStale(last, now)
	}
	switch {
	case last == nil:
		return rejectReleaseWithdraw, nil, nil
	case last.Result == ExecutionResultMergedUnapproved:
		return rejectReleaseKeep, nil, nil
	case !last.open():
		return rejectReleaseWithdraw, nil, nil
	case !stale:
		return rejectReleaseRunning, nil, nil
	default:
		return rejectReleaseWithdraw, last, nil
	}
}
