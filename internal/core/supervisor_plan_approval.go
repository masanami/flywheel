package core

// このファイルは、任せるモード（agent.json の autonomy が delegated）で、スーパーバイザー（SV）が計画の承認待ちの計画を読み、
// 仮決めで承認するか、オーナーへ上げるかを決める出番（止まり方 plan_approval）を持つ。
// 保留を作らない。対象の選び方（判断点を呼ぶ前に core が判定する）・判断点の呼び出し・承認を書く直前の検査・承認の書き込み・対処の記録を持つ。
// 保留の道（supervisor_stage.go の selectSupervisorTargets から superviseOne まで）は変えない。
//
// 承認は人の計画の承認（T5）と同じ書き込み（ExecuteApproval）で、回答した者 supervisor・経路 invoker・方式 none で残る。
// 本人確認の登録簿の (invoker, none) の行がこの操作を受けるが、公開の入口（Verify）は経路 invoker を受けないので、ここ以外からは成立しない。
// core が検査するのは、モード・大きさ・版・状態だけ。「上げなければならない場合」（範囲・完了条件から外れる等）は SV の指示文の側の規則で、検査にしない。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// supervisorPlanApprovalAttestation は、SV が計画を承認するときの承認の記録の出どころ。
// 経路 invoker・方式 none の組は、登録簿で計画の承認と完了の承認だけを受ける。完了の自動の承認（ワークスペースの行為者）とは、回答した者 supervisor で見分ける。
func supervisorPlanApprovalAttestation(challengeID string) Attestation {
	return Attestation{actor: supervisorActorName, channel: ChannelInvoker, verification: VerificationNone, target: challengeID}
}

// planApprovalTarget は SV の計画の承認の出番の対象 1 件（計画の承認待ちの課題と、承認を待つ版）。
type planApprovalTarget struct {
	ChallengeID int64
	// PlanVersion は承認を待つ計画の版。ChallengeVersion は選んだ時点の課題の版。
	PlanVersion      int64
	ChallengeVersion int64
	Size             string
	// planCreatedAt は承認を待つ計画の版の作成時刻（task_plan.created_at。承認待ちになった順＝古い順の並びに使う。同じ時刻は課題の ID の順）。
	planCreatedAt string
	// ApprovalWatermark は選んだ時点の承認の行の最大の id。これより後にオーナーが同じ課題の計画を承認・却下したかを見る。
	ApprovalWatermark int64
}

// planApprovalSizeOK は大きさが S・M・L か（null・ほかの値は対象外）。
func planApprovalSizeOK(size *string) bool {
	return size != nil && (*size == string(JudgmentSizeS) || *size == string(JudgmentSizeM) || *size == string(JudgmentSizeL))
}

// planApprovalOwnerActed は、課題の計画について、承認の行の id が after より後で、回答した者が supervisor でない承認・却下があるか。
func planApprovalOwnerActed(ctx context.Context, tx *sql.Tx, cid, after int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM approval WHERE challenge_id = ? AND kind = 'plan' AND id > ? AND actor <> ?`, cid, after, supervisorActorName).Scan(&n)
	return n > 0, err
}

// planApprovalOwnerHandled は、オーナー（回答した者が supervisor でない者）が、この課題の前の版を却下したか、作り直しの印つきで保留へ回答したか、仮決めの直しで計画を作り直したか。
func planApprovalOwnerHandled(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM approval WHERE challenge_id = ? AND kind = 'plan' AND decision = 'rejected' AND actor <> ?`, cid, supervisorActorName).Scan(&n); err != nil || n > 0 {
		return n > 0, err
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hold WHERE challenge_id = ? AND replan = 1 AND answer IS NOT NULL AND COALESCE(answered_by, '') <> ?`, cid, supervisorActorName).Scan(&n); err != nil || n > 0 {
		return n > 0, err
	}
	// 仮決めの直し（flywheel provisional correct）で計画を作り直した課題も、オーナーが作り直しを指示した課題。直す操作は本人確認つきで、
	// 人だけが起こせる（SV の手には無い）ので、直した者の照合は要らない。作り直した計画はオーナーの承認を通す。
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM provisional_decision WHERE challenge_id = ? AND status = ? AND correction_effect = ?`,
		cid, string(ProvisionalStatusCorrected), string(ProvisionalCorrectionReplan)).Scan(&n)
	return n > 0, err
}

// planApprovalJudged は、同じ課題の同じ版に、止まり方 plan_approval の対処の記録があるか（結果は問わない）。
func planApprovalJudged(ctx context.Context, tx *sql.Tx, cid, version int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM supervisor_action WHERE challenge_id = ? AND stop_kind = ? AND plan_version = ?`, cid, string(StopKindPlanApproval), version).Scan(&n)
	return n > 0, err
}

// planApprovalFits は、課題 cid の計画の版 version（spec）の見込みと上限が、大きさ size の枠（impl＋review）を超えないか。
// 見込みは、計画全体の額（impl＋review）と、承認の後の課題の見込み（タスクごとの枠の合計。計画の画面と同じ planVersionBudgets・sumTaskBudgets）の両方。
// 計画が上限を書いていれば上限も見る（書いていなければ、承認で見込みが上限として記録される）。見込みを解決できない・枠が無いときは収まらない。
// 比べるのは USD の 100 万分の 1（枠ちょうどは収まる）。
func planApprovalFits(ctx context.Context, tx *sql.Tx, cid, version int64, spec string, size string, decl *AgentDeclaration) (bool, error) {
	impl, review, ok := resolveSpecBudgets(spec, decl)
	if !ok {
		return false, nil
	}
	pair, found := decl.SizeBudgetFor(JudgmentSize(size))
	if !found {
		return false, nil
	}
	frame := usdToMicros(pair.Impl) + usdToMicros(pair.Review)
	if usdToMicros(impl)+usdToMicros(review) > frame {
		return false, nil
	}
	view := parsePlanSpec(&spec)
	if limit := view.BudgetLimitMicros; limit != nil && *limit > frame {
		return false, nil
	}
	// タスクごとの枠の合計（見込み）も枠に収まること。計画全体の額が収まっていても、タスクが枠を大きく書けば承認後の見込みは超える。
	allBudgets, err := loadTaskBudgets(ctx, tx, cid, decl)
	if err != nil {
		return false, err
	}
	override, err := loadPlanBudgetOverride(ctx, tx, cid, version)
	if err != nil {
		return false, err
	}
	def := applyBudgetOverride(impl, review, override)
	frames := make([]planTaskFrame, 0, len(view.Tasks))
	for _, t := range view.Tasks {
		frames = append(frames, planTaskFrame{Impl: t.BudgetImplMicros, Review: t.BudgetReviewMicros})
	}
	est, known := sumTaskBudgets(planVersionBudgets(version, frames, &def, allBudgets))
	if !known {
		return false, nil
	}
	return est.Impl+est.Review <= frame, nil
}

// loadPlanApprovalCandidate は、課題 cid が計画の承認の出番の対象になるかを、状態と計画（承認を待つ版の大きさ・枠）だけで確かめて返す。
// 対象でなければ nil。オーナーが手を入れたか・同じ版を判断したか・モードは見ない（呼び出し側が見る）。
func loadPlanApprovalCandidate(ctx context.Context, tx *sql.Tx, cid int64, decl *AgentDeclaration) (*planApprovalTarget, error) {
	var status string
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT status, version FROM challenge WHERE id = ?`, cid).Scan(&status, &version); err != nil {
		return nil, err
	}
	if Status(status) != StatusAwaitingPlanApproval {
		return nil, nil
	}
	pv, ok, err := latestPlanVersion(ctx, tx, cid)
	if err != nil || !ok {
		return nil, err
	}
	var createdAt string
	var spec sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT created_at, spec FROM task_plan WHERE challenge_id = ? AND version = ?`, cid, pv).Scan(&createdAt, &spec); err != nil {
		return nil, err
	}
	if !spec.Valid {
		return nil, nil
	}
	var f specBudgetFields
	if err := json.Unmarshal([]byte(spec.String), &f); err != nil || !planApprovalSizeOK(f.Size) {
		return nil, nil
	}
	if fits, err := planApprovalFits(ctx, tx, cid, pv, spec.String, *f.Size, decl); err != nil || !fits {
		return nil, err
	}
	// 大きさ L の計画は、承認で残り（受け持たない受入基準）を起票するので、起票できる計画だけを対象にする。起票できない計画は判断点を呼ばず、人の一覧に残す。
	// S/M の計画にはこの判定をしない。出番の選び方・一覧の振り分け・渡す直前の読み直しは、どれもこの関数を通るので、判定はここ 1 か所に持つ。
	if *f.Size == string(JudgmentSizeL) {
		if _, ok := loadPlanDeferral(spec.String); !ok {
			return nil, nil
		}
	}
	return &planApprovalTarget{ChallengeID: cid, PlanVersion: pv, ChallengeVersion: version, Size: *f.Size, planCreatedAt: createdAt}, nil
}

// loadUnjudgedPlanApprovalTarget は、課題 cid が SV の計画の承認の出番の対象で、まだその版を判断していないときの対象を返す（そうでなければ nil）。
// 対象の条件（状態・大きさ・枠・オーナーが手を入れていない・同じ版の plan_approval の対処の記録が無い）の判定をここに 1 つだけ持ち、
// 出番の選び方（selectPlanApprovalTargets）と一覧の振り分け（listPlanApprovalCheckingIDs）が共有する。モードは見ない（呼び出し側が見る）。
func loadUnjudgedPlanApprovalTarget(ctx context.Context, tx *sql.Tx, cid int64, decl *AgentDeclaration) (*planApprovalTarget, error) {
	t, err := loadPlanApprovalCandidate(ctx, tx, cid, decl)
	if err != nil || t == nil {
		return nil, err
	}
	if handled, err := planApprovalOwnerHandled(ctx, tx, cid); err != nil || handled {
		return nil, err
	}
	if judged, err := planApprovalJudged(ctx, tx, cid, t.PlanVersion); err != nil || judged {
		return nil, err
	}
	return t, nil
}

// selectPlanApprovalTargets は、SV の計画の承認の出番の対象を、承認待ちになった古い順に返す。読み取りだけ。判断点を呼ぶ前に core が判定する。
// 条件: モードが任せる（宣言の supervisor は直接読まず、Mode で読む）・計画の承認待ち・承認を待つ版の size が S・M・L・見込みと上限がその大きさの枠に収まる・
// オーナーが前の版を却下も作り直しの印つきの回答もしていない・同じ課題の同じ版の plan_approval の対処の記録が無い。件数の上限は設けない。
func selectPlanApprovalTargets(ctx context.Context, tx *sql.Tx, decl *AgentDeclaration) ([]planApprovalTarget, error) {
	if decl.Mode() != AutonomyDelegated {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.id FROM challenge c WHERE c.status = ?`+cycleScopeWhere(ctx, "c.id")+` ORDER BY c.id ASC`, string(StatusAwaitingPlanApproval))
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
	var out []planApprovalTarget
	for _, id := range ids {
		ok, err := sideAllowsTx(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		t, err := loadUnjudgedPlanApprovalTarget(ctx, tx, id, decl)
		if err != nil {
			return nil, err
		}
		if t == nil {
			continue
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM approval`).Scan(&t.ApprovalWatermark); err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].planCreatedAt != out[j].planCreatedAt {
			return out[i].planCreatedAt < out[j].planCreatedAt
		}
		return out[i].ChallengeID < out[j].ChallengeID
	})
	return out, nil
}

// planApprovalRecheck は、判断の後・書く直前に、対象 t がまだ判断してよい状態かを tx の中で確かめる。
// 返す理由が空でなければ書かない（owner_answered: 判断の間にオーナーが計画を承認・却下した。state_changed: 課題がもう計画の承認待ちでない・
// 計画の版が読んだ版と違う・大きさが S・M・L でない）。空なら、課題の最新の版を返す。
func planApprovalRecheck(ctx context.Context, tx *sql.Tx, t planApprovalTarget) (SupervisorRejectReason, int64, error) {
	if owner, err := planApprovalOwnerActed(ctx, tx, t.ChallengeID, t.ApprovalWatermark); err != nil || owner {
		return RejectOwnerAnswered, 0, err
	}
	var status string
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT status, version FROM challenge WHERE id = ?`, t.ChallengeID).Scan(&status, &version); err != nil {
		return "", 0, err
	}
	if Status(status) != StatusAwaitingPlanApproval {
		return RejectStateChanged, 0, nil
	}
	return planApprovalVersionAndSize(ctx, tx, t, version)
}

// planApprovalVersionAndSize は、最新の計画の版が読んだ版で、その size が S・M・L かを確かめる（課題の版 version はそのまま返す）。
func planApprovalVersionAndSize(ctx context.Context, tx *sql.Tx, t planApprovalTarget, version int64) (SupervisorRejectReason, int64, error) {
	pv, ok, err := latestPlanVersion(ctx, tx, t.ChallengeID)
	if err != nil {
		return "", 0, err
	}
	if !ok || pv != t.PlanVersion {
		return RejectStateChanged, 0, nil
	}
	var spec sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT spec FROM task_plan WHERE challenge_id = ? AND version = ?`, t.ChallengeID, pv).Scan(&spec); err != nil {
		return "", 0, err
	}
	var f specBudgetFields
	if !spec.Valid || json.Unmarshal([]byte(spec.String), &f) != nil || !planApprovalSizeOK(f.Size) {
		return RejectStateChanged, 0, nil
	}
	return "", version, nil
}

// planApprovalStillPending は、対象 t を、1 件ずつ判断点へ渡す直前に読み直す。まだ対象の条件を満たすなら最新の値を返し、満たさなければ nil
// （オーナーが先に承認・却下した・作り直された等。記録は残さない）。
func (s *Store) planApprovalStillPending(ctx context.Context, decl *AgentDeclaration, t planApprovalTarget) (*planApprovalTarget, error) {
	var cur *planApprovalTarget
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		c, err := loadPlanApprovalCandidate(ctx, tx, t.ChallengeID, decl)
		if err != nil || c == nil || c.PlanVersion != t.PlanVersion {
			return err
		}
		if handled, err := planApprovalOwnerHandled(ctx, tx, t.ChallengeID); err != nil || handled {
			return err
		}
		if judged, err := planApprovalJudged(ctx, tx, t.ChallengeID, c.PlanVersion); err != nil || judged {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM approval`).Scan(&c.ApprovalWatermark); err != nil {
			return err
		}
		cur = c
		return nil
	})
	return cur, classifyReadWriteErr(err)
}

// supervisePlanApprovals は、計画の承認の出番を、承認待ちになった古い順に 1 件ずつ回す（superviseStage が、保留の道の後に呼ぶ）。
// 起動できなかった対象（枠超過・サイクルの費用の上限・利用上限）は、判断できなかった記録を残し、その版は渡し直さない。
func (s *Store) supervisePlanApprovals(ctx context.Context, in CycleRunInput, cycleID string, jc *JudgmentCycle, res *CyclePhaseResult) error {
	var targets []planApprovalTarget
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		// 対象選びの値は、最後に読めた値（標準から任せるへ変えた後に渡るようにする）。読めないときに候補が選ばれても、
		// 1 件ごとの直接の読み込みで止まる。
		targets, err = selectPlanApprovalTargets(ctx, tx, s.liveDeclaration(in.AgentDecl))
		return err
	})); err != nil {
		return err
	}
	for _, t := range targets {
		// 判断点の呼び出しは長いので、1 件ごとに宣言を直接読み直し（最後に読めた値へ置き換えない）、モードが任せるでなくなっていたら
		// （読めなくても）以降の対象は何もせずやめる。この 1 件の枠の判定と判断点の入力は、ここで読んだ 5 つの欄の写しを使う
		// （5 つ以外の欄はサイクルの始めの値のまま。サイクルが持つ宣言は書き換えない）。
		decl, derr := LoadAgentDeclaration(s.Workspace())
		if derr != nil || decl.Mode() != AutonomyDelegated {
			break
		}
		in := in
		in.AgentDecl = liveSettingsOf(decl).overlay(in.AgentDecl)
		cur, err := s.planApprovalStillPending(ctx, in.AgentDecl, t)
		if err != nil {
			return err
		}
		if cur == nil {
			continue // オーナーが先に承認・却下した・作り直された
		}
		r, err := s.supervisePlanApprovalOne(ctx, in, cycleID, jc, *cur)
		if err != nil {
			if errors.Is(err, ErrRunInProgress) || errors.Is(err, ErrConflict) {
				continue // 課題に終わっていない run がある・版が食い違った。記録を残さず、次の回りへ残す
			}
			return fmt.Errorf("supervise plan approval of challenge %d: %w", cur.ChallengeID, err)
		}
		if r.NotStarted != nil {
			res.NotStarted = append(res.NotStarted, *r.NotStarted)
		}
		if r.Judged {
			res.SuperviseProcessed++ // 判断点を呼んだ件だけ数える（呼ばずに記録だけした分は含めない）
		}
		if r.ExecutedHand != "" {
			res.SuperviseHands[r.ExecutedHand]++
		}
	}
	return nil
}

// planApprovalOneResult は計画の承認の出番 1 件の結果。Recorded は対処の記録を 1 件残したか。Judged は判断点を呼んだか
// （利用上限・費用の上限で起動できず、呼ばずに失敗の記録だけを残した分は false）。
type planApprovalOneResult struct {
	NotStarted   *NotStarted
	Recorded     bool
	Judged       bool
	ExecutedHand SupervisorHand
}

// supervisePlanApprovalOne は対象 1 件について、判断点を呼び・結果を確かめ・承認するか上げるかを実行する。
func (s *Store) supervisePlanApprovalOne(ctx context.Context, in CycleRunInput, cycleID string, jc *JudgmentCycle, t planApprovalTarget) (planApprovalOneResult, error) {
	req := supervisorHandRequest{CycleID: cycleID, Target: supervisorTarget{ChallengeID: t.ChallengeID, StopKind: StopKindPlanApproval}, Decl: in.AgentDecl,
		LogExtra: map[string]any{"plan_version": t.PlanVersion}}
	notStarted := &NotStarted{ChallengeID: formatChallengeID(t.ChallengeID), Reason: NotStartedRateLimited}
	if jc != nil && jc.RateLimited() {
		// 利用上限に当たっている。判断点を呼ばず、判断できなかった記録を残す（保留の道とは違い、その版は渡し直さない）。
		return planApprovalOneResult{NotStarted: notStarted, Recorded: true}, s.recordPlanApprovalFailure(ctx, req, t, "利用上限で判断できなかった")
	}
	offered := SupervisorHandsFor(StopKindPlanApproval)
	sections, err := s.buildPlanApprovalSections(ctx, in.AgentDecl, t, offered)
	if err != nil {
		return planApprovalOneResult{}, err
	}
	call, err := s.invokeSupervisorJudgment(ctx, in.AgentDecl, in.Invoker, cycleID, jc, t.ChallengeID, nil, sections, offered)
	if err != nil {
		return planApprovalOneResult{}, err
	}
	if call.NotStarted != nil {
		// サイクルの費用の上限・他方の利用上限で起動できなかった。判断できなかった記録を残す。
		return planApprovalOneResult{NotStarted: call.NotStarted, Recorded: true}, s.recordPlanApprovalFailure(ctx, req, t, "判断点を起動できなかった（"+string(call.NotStarted.Reason)+"）")
	}
	req.RunID = call.Run.RunID
	// ここから先は判断点を呼んだ後（件数に数える）。
	judged := func(r planApprovalOneResult, err error) (planApprovalOneResult, error) {
		r.Judged = true
		return r, err
	}
	if call.Run.RateLimited {
		return judged(planApprovalOneResult{NotStarted: notStarted, Recorded: true}, s.recordPlanApprovalFailure(ctx, req, t, "利用上限で判断できなかった"))
	}
	out, bad := s.verifyPlanApprovalResult(ctx, call)
	if bad != "" {
		// 判断の間にオーナーが計画を承認・却下していたら、失敗として上げずに、結果を捨てる（owner_answered）。
		var owner bool
		if err := s.db.Read(ctx, func(tx *sql.Tx) error {
			var e error
			owner, e = planApprovalOwnerActed(ctx, tx, t.ChallengeID, t.ApprovalWatermark)
			return e
		}); err != nil {
			return planApprovalOneResult{}, classifyReadWriteErr(err)
		}
		if owner {
			return judged(planApprovalOneResult{Recorded: true}, s.recordPlanApprovalRejected(ctx, req, t, SupervisorHand(""), RejectOwnerAnswered))
		}
		return judged(planApprovalOneResult{Recorded: true}, s.recordPlanApprovalFailure(ctx, req, t, bad))
	}
	req.Output = *out
	if out.Hand == HandEscalate {
		return judged(s.escalatePlanApproval(ctx, req, t))
	}
	return judged(s.approvePlan(ctx, req, t))
}

// planApprovalActionInput は計画の承認の出番の対処の記録の入力（保留・タスクを指さず、計画の版を持つ）。
func planApprovalActionInput(req supervisorHandRequest, t planApprovalTarget, hand SupervisorHand, findings, note string, basis []SupervisorBasis,
	recommendation string, result SupervisorActionResult, reject SupervisorRejectReason) SupervisorActionInput {
	v := t.PlanVersion
	return SupervisorActionInput{
		CycleID: req.CycleID, ChallengeID: formatChallengeID(t.ChallengeID), RunID: req.RunID, StopKind: StopKindPlanApproval, Hand: hand,
		Findings: findings, Note: note, Basis: basis, Result: result, RejectReason: reject, PlanVersion: &v, Recommendation: recommendation,
	}
}

// recordPlanApprovalFailure は、判断できなかった・出力に不備があったときの対処の記録（failed。手は無し）と作業ログを書く。承認はしない。
func (s *Store) recordPlanApprovalFailure(ctx context.Context, req supervisorHandRequest, t planApprovalTarget, reason string) error {
	return classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := s.writeSupervisorAction(ctx, tx, req, planApprovalActionInput(req, t, "", reason, "", nil, "", ActionFailed, ""))
		return err
	}))
}

// recordPlanApprovalRejected は、判断の後に状態が変わっていて手を実行しなかった対処の記録（rejected）と作業ログを書く。
func (s *Store) recordPlanApprovalRejected(ctx context.Context, req supervisorHandRequest, t planApprovalTarget, hand SupervisorHand, reason SupervisorRejectReason) error {
	o := req.Output
	return classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := s.writeSupervisorAction(ctx, tx, req, planApprovalActionInput(req, t, hand, o.Findings, o.Note, o.Basis, "", ActionRejected, reason))
		return err
	}))
}

// escalatePlanApproval は、オーナーへ上げる対処の記録（executed・escalate。推奨つき）と作業ログを書く。課題の状態は変えない（計画の承認待ちのまま）。
// 書く直前に、オーナーが先に承認・却下していないか・計画の版が変わっていないかを同じ書き込みの中で確かめる（外れたら rejected）。
func (s *Store) escalatePlanApproval(ctx context.Context, req supervisorHandRequest, t planApprovalTarget) (planApprovalOneResult, error) {
	o := req.Output
	var reason SupervisorRejectReason
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if reason, _, err = planApprovalRecheck(ctx, tx, t); err != nil || reason != "" {
			if err == nil {
				return errSupervisorNotExecuted
			}
			return err
		}
		_, err = s.writeSupervisorAction(ctx, tx, req, planApprovalActionInput(req, t, HandEscalate, o.Findings, o.Note, o.Basis, o.Recommendation, ActionExecuted, ""))
		return err
	})
	if errors.Is(err, errSupervisorNotExecuted) {
		return planApprovalOneResult{Recorded: true}, s.recordPlanApprovalRejected(ctx, req, t, HandEscalate, reason)
	}
	if err != nil {
		return planApprovalOneResult{}, classifyReadWriteErr(err)
	}
	return planApprovalOneResult{Recorded: true, ExecutedHand: HandEscalate}, nil
}

// approvePlan は approve_plan を実行する。承認を書く直前に、モードがまだ任せる（宣言を読み直す）・課題がまだ計画の承認待ちで読んだ版と同じ・
// size が S・M・L かを照らし、外れたら承認せず rejected・state_changed。判断の間にオーナーが承認・却下していたら owner_answered。
// 通れば人の計画の承認（T5）と同じ書き込みを、回答した者 supervisor・経路 invoker・方式 none で行い、対処の記録（executed）を同じトランザクションで書く。
func (s *Store) approvePlan(ctx context.Context, req supervisorHandRequest, t planApprovalTarget) (planApprovalOneResult, error) {
	o := req.Output
	rejected := func(reason SupervisorRejectReason) (planApprovalOneResult, error) {
		return planApprovalOneResult{Recorded: true}, s.recordPlanApprovalRejected(ctx, req, t, HandApprovePlan, reason)
	}
	// 判断の間にモードが変わりうるので、宣言をディスクから読み直す（読めなければ、止める側に倒す）。承認の書き込みの中でも読み直す（下の inTx）。
	decl, err := LoadAgentDeclaration(s.Workspace())
	if err != nil || decl.Mode() != AutonomyDelegated {
		return rejected(RejectStateChanged)
	}
	var reason SupervisorRejectReason
	var version int64
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var e error
		reason, version, e = planApprovalRecheck(ctx, tx, t)
		return e
	}); err != nil {
		return planApprovalOneResult{}, classifyReadWriteErr(err)
	}
	if reason != "" {
		return rejected(reason)
	}
	// 枠は、承認の直前に読んだ宣言（decl）の大きさごとの枠に収まること。判断の間に枠を下げたら承認しない。
	if fits, err := s.planApprovalStillFits(ctx, t, decl); err != nil {
		return planApprovalOneResult{}, err
	} else if !fits {
		return rejected(RejectStateChanged)
	}
	id := formatChallengeID(t.ChallengeID)
	_, _, err = s.ExecuteApproval(ctx, ApprovalRequest{
		ChallengeID: id, ExpectedVersion: int(version), Decision: ApprovalDecisionApproved, Agent: decl,
		inTx: func(ctx context.Context, tc *transitionCtx, planVersion int64) error {
			// 承認と同じトランザクションの中で、承認する版が読んだ版であること・size が S・M・L であることをもう一度照らし、残りを起票し（L だけ）、対処の記録を書く。
			if planVersion != t.PlanVersion {
				return errSupervisorNotExecuted
			}
			// モードの確認は、書き込みの中でもう一度行う。設定の変更（UpdateSettings）は agent.json を書き込みの中で書くので、
			// ここで読むと、その書き込みと直列になる（外で読んだ後・書く前にモードが変わった承認を残さない）。
			cur, e := LoadAgentDeclaration(s.Workspace())
			if e != nil || cur.Mode() != AutonomyDelegated {
				return errSupervisorNotExecuted
			}
			// 大きさごとの枠も、この書き込みの中で読んだ値に収まること（外で読んだ後・書く前に枠を下げた承認を残さない）。
			if fits, err := planApprovalStillFitsTx(ctx, tc.tx, t, cur); err != nil {
				return err
			} else if !fits {
				return errSupervisorNotExecuted
			}
			if r, _, err := planApprovalVersionAndSize(ctx, tc.tx, t, version); err != nil || r != "" {
				if err == nil {
					return errSupervisorNotExecuted
				}
				return err
			}
			// 残りの起票（L だけ。S/M は起票しない）。誤りなら承認・対処の記録・仮決めを書かずに巻き戻す（外で失敗の記録を別に残す）。
			filed := []string{}
			if t.Size == string(JudgmentSizeL) {
				var err error
				if filed, err = s.fileDeferredCriteria(ctx, tc, planVersion); err != nil {
					return &planApprovalFilingError{err: err}
				}
			}
			actionID, err := s.writeSupervisorAction(ctx, tc.tx, req, planApprovalActionInput(req, t, HandApprovePlan, o.Findings, o.Note, o.Basis, "", ActionExecuted, ""))
			if err != nil {
				return err
			}
			// 仮決めの記録は対処の記録と同じトランザクションで書く（起票した課題の ID を作った順に渡す）。
			return recordProvisionalDecisions(ctx, tc.tx, actionID, provisionalRecordOptions{Approval: &provisionalApproval{Size: t.Size, FiledChallengeIDs: filed}})
		},
	}, supervisorPlanApprovalAttestation(id))
	var filingErr *planApprovalFilingError
	switch {
	case err == nil:
		return planApprovalOneResult{Recorded: true, ExecutedHand: HandApprovePlan}, nil
	case errors.As(err, &filingErr):
		// 残りを起票できなかった。承認・仮決め・起票した課題は巻き戻っている。失敗の記録を別に残し、その版は SV へ渡し直さない（課題は人の一覧に入る）。
		if errors.Is(filingErr.err, context.Canceled) || errors.Is(filingErr.err, context.DeadlineExceeded) {
			return planApprovalOneResult{}, filingErr.err
		}
		return planApprovalOneResult{Recorded: true}, s.recordPlanApprovalFailure(ctx, req, t, "残りを起票できなかった（"+filingErr.err.Error()+"）")
	case errors.Is(err, errSupervisorNotExecuted):
		return rejected(RejectStateChanged)
	case errors.Is(err, ErrConflict), errors.Is(err, ErrInvalidTransition), errors.Is(err, ErrTerminalState):
		// 版が進んだ・課題が計画の承認待ちでなくなった。オーナーの承認・却下ならそう記録し、そうでなければ状態の変化とする。
		var owner bool
		if e := s.db.Read(ctx, func(tx *sql.Tx) error {
			var e error
			owner, e = planApprovalOwnerActed(ctx, tx, t.ChallengeID, t.ApprovalWatermark)
			return e
		}); e != nil {
			return planApprovalOneResult{}, classifyReadWriteErr(e)
		}
		if owner {
			return rejected(RejectOwnerAnswered)
		}
		return rejected(RejectStateChanged)
	}
	return planApprovalOneResult{}, err
}

// planApprovalStillFits は、対象 t の計画の見込みと上限が、decl の大きさごとの枠に収まるか（承認の直前の読み込みの値で見る）。
func (s *Store) planApprovalStillFits(ctx context.Context, t planApprovalTarget, decl *AgentDeclaration) (bool, error) {
	var fits bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var e error
		fits, e = planApprovalStillFitsTx(ctx, tx, t, decl)
		return e
	})
	return fits, classifyReadWriteErr(err)
}

// planApprovalStillFitsTx は planApprovalStillFits の tx の中の分（承認の書き込みの中でも同じ判定を使う）。
// planApprovalVersionAndSize には入れない（上げる手 escalatePlanApproval も通り、上げるのに枠の条件は要らない）。
func planApprovalStillFitsTx(ctx context.Context, tx *sql.Tx, t planApprovalTarget, decl *AgentDeclaration) (bool, error) {
	var spec sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT spec FROM task_plan WHERE challenge_id = ? AND version = ?`, t.ChallengeID, t.PlanVersion).Scan(&spec); err != nil {
		return false, err
	}
	if !spec.Valid {
		return false, nil
	}
	return planApprovalFits(ctx, tx, t.ChallengeID, t.PlanVersion, spec.String, t.Size, decl)
}

// buildPlanApprovalSections は計画の承認の出番の判断点 SV の入力（データの区画）を組み立てる。読み取りだけ。
func (s *Store) buildPlanApprovalSections(ctx context.Context, decl *AgentDeclaration, t planApprovalTarget, offered []SupervisorHand) ([]JudgmentDataSection, error) {
	var sections []JudgmentDataSection
	err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
		ch, err := loadChallenge(ctx, tx, t.ChallengeID)
		if err != nil {
			return err
		}
		sections = append(sections, JudgmentDataSection{Label: "止まり方と計画の承認待ち",
			Content: fmt.Sprintf("止まり方: %s\n計画の承認待ち（版 %d。大きさ %s）", StopKindPlanApproval, t.PlanVersion, t.Size)})

		var b strings.Builder
		fmt.Fprintf(&b, "課題: %s\n", ch.Title)
		if strings.TrimSpace(ch.Description) != "" {
			fmt.Fprintf(&b, "課題の本文:\n%s\n", ch.Description)
		}
		if ch.SpecPath != nil && strings.TrimSpace(*ch.SpecPath) != "" {
			fmt.Fprintf(&b, "仕様の文書: %s\n", *ch.SpecPath)
		}
		fmt.Fprintf(&b, "課題の完了条件（番号つき）:\n%s", numberedLines(ch.DoneCriteria))
		sections = append(sections, JudgmentDataSection{Label: "課題", Content: b.String()})

		var body string
		var spec sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT body, spec FROM task_plan WHERE challenge_id = ? AND version = ?`, t.ChallengeID, t.PlanVersion).Scan(&body, &spec); err != nil {
			return err
		}
		if strings.TrimSpace(body) != "" {
			sections = append(sections, JudgmentDataSection{Label: "計画の方針", Content: body})
		}
		view := parsePlanSpec(&spec.String)
		impl, review, _ := resolveSpecBudgets(spec.String, decl)
		pair, _ := decl.SizeBudgetFor(JudgmentSize(t.Size))
		var pb strings.Builder
		fmt.Fprintf(&pb, "大きさ: %s\n見込み: 実装 %.2f USD＋レビュー対応 %.2f USD\nその大きさの枠: 実装 %.2f USD＋レビュー対応 %.2f USD\n", t.Size, impl, review, pair.Impl, pair.Review)
		if view.BudgetLimitMicros != nil {
			fmt.Fprintf(&pb, "計画の上限: %.2f USD", float64(*view.BudgetLimitMicros)/1e6)
			if view.BudgetLimitReason != nil {
				fmt.Fprintf(&pb, "（理由: %s）", *view.BudgetLimitReason)
			}
			pb.WriteString("\n")
		}
		if view.UsesIntegration != nil {
			fmt.Fprintf(&pb, "統合先を使うか: %v\n", *view.UsesIntegration)
		}
		sections = append(sections, JudgmentDataSection{Label: "計画の大きさと予算", Content: strings.TrimRight(pb.String(), "\n")})

		var tb strings.Builder
		for i, task := range view.Tasks {
			fmt.Fprintf(&tb, "%d. %s", i+1, task.Title)
			if task.Operation != "" {
				fmt.Fprintf(&tb, "（操作 %s）", task.Operation)
			}
			if task.PlannedFlow != "" {
				fmt.Fprintf(&tb, "（フロー %s）", task.PlannedFlow)
			}
			if len(task.DependsOn) > 0 {
				fmt.Fprintf(&tb, "（依存 %s）", strings.Join(task.DependsOn, "、"))
			}
			tb.WriteString("\n")
			if strings.TrimSpace(task.Body) != "" {
				fmt.Fprintf(&tb, "   本文:\n%s\n", indentLines(task.Body, "   "))
			}
			if len(task.NonGoals) > 0 {
				tb.WriteString("   やらないこと:\n")
				for _, g := range task.NonGoals {
					fmt.Fprintf(&tb, "   - %s\n", g)
				}
			}
			if strings.TrimSpace(task.DoneCriteria) != "" {
				fmt.Fprintf(&tb, "   完了条件:\n%s\n", indentLines(numberedLines(task.DoneCriteria), "   "))
			}
		}
		if tb.Len() > 0 {
			sections = append(sections, JudgmentDataSection{Label: "計画のタスク", Content: strings.TrimRight(tb.String(), "\n")})
		}

		if len(view.Questions) > 0 {
			answers, err := listPlanAnswers(ctx, tx, t.ChallengeID, t.PlanVersion)
			if err != nil {
				return err
			}
			answered := map[int64]PlanAnswer{}
			for _, a := range answers {
				answered[a.QuestionNumber] = a
			}
			var qb strings.Builder
			for _, q := range view.Questions {
				fmt.Fprintf(&qb, "Q%d. %s\n", q.Number, q.Text)
				for i, o := range q.Options {
					mark := ""
					if i+1 == q.Recommended {
						mark = "（推奨）"
					}
					fmt.Fprintf(&qb, "   %d. %s%s\n", i+1, o.Label, mark)
				}
				if a, ok := answered[q.Number]; ok {
					fmt.Fprintf(&qb, "   答え済み（回答した者 %s）\n", a.Actor)
				} else {
					qb.WriteString("   答えなし（承認すると、推奨の選択肢が答えとして記録される）\n")
				}
			}
			sections = append(sections, JudgmentDataSection{Label: "計画の問い", Content: strings.TrimRight(qb.String(), "\n")})
		}

		// 大きさ L の計画だけ、承認で起票される受け持たない受入基準と取り込み元の範囲の区画を足す。
		if t.Size == string(JudgmentSizeL) {
			if d, ok := loadPlanDeferral(spec.String); ok {
				sb, err := loadSourceBindingByChallengeID(ctx, tx, t.ChallengeID)
				if err != nil {
					return err
				}
				sections = append(sections, planDeferralSection(d, !planFilesDeferred(d, sb != nil)))
			}
		}

		actions, err := querySupervisorActions(ctx, tx, `WHERE challenge_id = ? AND stop_kind = ?`, t.ChallengeID, string(StopKindPlanApproval))
		if err != nil {
			return err
		}
		if len(actions) > 0 {
			sections = append(sections, JudgmentDataSection{Label: "これまでの対処の記録", Content: formatSupervisorActions(actions)})
		}
		var hb strings.Builder
		for _, h := range offered {
			fmt.Fprintf(&hb, "- %s: %s\n", h, supervisorHandDescription(StopKindPlanApproval, h))
		}
		sections = append(sections, JudgmentDataSection{Label: "選べる手の一覧", Content: strings.TrimRight(hb.String(), "\n")})
		return nil
	}))
	if err != nil {
		return nil, err
	}
	return append(sections, memoryIndexSections(s.workspace, decl)...), nil
}

// indentLines は text の各行の先頭へ prefix を付ける。
func indentLines(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// startExecAfterPlanApproval は、計画の側の周で SV が計画を承認した（approve_plan を実行した）ときに、承認した課題のタスクを起動する
// 実行の側の周を、周の排他を放した後に切り離して始める。人の承認（承認の口）は実行の側の周を始めるが、SV の承認は計画の側の周の
// 中で書かれ、実行の側の周が止まっていると、作ったタスクが待ちのまま残るため。auto_cycle が偽・始める口が無い・始められない（走っている・
// 進むものが無い）ときは始めない。auto_cycle は始めるかを決める直前に読み直した値で見る。起動の失敗は周の成否を変えない。
func (s *Store) startExecAfterPlanApproval(ctx context.Context, in CycleRunInput, cycleID string) error {
	if in.StartSide == nil || in.Side != CycleSidePlan {
		return nil
	}
	// 始めるかは、決める直前に読み直した値で見る。宣言を読めなければ、最後に読めた値が「する」でも始めない。
	decl, fresh := s.startDeclaration(in.AgentDecl)
	if !fresh || !decl.AutoCycle {
		return nil
	}
	var approved bool
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM supervisor_action WHERE cycle_id = ? AND stop_kind = ? AND hand = ? AND result = ?)`,
			cycleDBIDOf(cycleID), string(StopKindPlanApproval), string(HandApprovePlan), string(ActionExecuted)).Scan(&approved)
	}); err != nil {
		return classifyReadWriteErr(err)
	}
	if !approved {
		return nil
	}
	reason, err := s.CheckCycleStart(ctx, decl, CycleSideExec)
	if err != nil || reason != CycleStartStarted {
		return err
	}
	return in.StartSide(ctx, CycleSideExec)
}
