// このファイルは不可逆操作（operation）の登録 `op add` と、単独の承認・
// 差し戻し（`approve <OP-ID>` / `reject <OP-ID> --reason`）の公開 API を持つ
// （Issue #13）。完了の承認（T13）が未承認の release を同じトランザクションで
// 一括承認する D12 のロジックは internal/core/approval.go に置く（承認の
// 種類ごとの分岐は approve <C-ID> の①②の枠組みに属するため）。
//
// 単独の承認・差し戻しも、本人確認つきの操作の2段階 API（① Prepare*＝読み取り、
// ② Execute*＝書き込み）に従う。① と ② の間に対象（不可逆操作の版）が変われば
// ② が ErrConflict を返す。

package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// operationIDPattern は不可逆操作 ID の表示形の閉集合（"OP-<正の整数>"）。
// challengeIDPattern（challenge.go）と同じ規則（先頭 0・負・0 は不一致）。
var operationIDPattern = regexp.MustCompile(`^OP-[1-9][0-9]*$`)

// parseOperationID は s を不可逆操作の内部整数 ID として解釈する。形式不正は
// ok=false を返す（呼び出し側はこれを「存在しない ID」と同じ扱いにする。
// fail-closed）。
func parseOperationID(s string) (int64, bool) {
	if !operationIDPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "OP-"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// OperationInput は CreateOperation の入力。
type OperationInput struct {
	ChallengeID string
	Kind        string
	Summary     string
	Ref         *string
}

func nullableRef(r *string) any {
	if r == nil {
		return nil
	}
	return *r
}

// CreateOperation は不可逆操作を未承認（state="pending"）の状態で課題に登録する
// （`op add`）。Kind が閉集合外、または Summary が strings.TrimSpace で空なら
// ErrValidation（トランザクションを開く前に判定）。課題が存在しなければ
// ErrNotFound、完了していれば ErrTerminalState。登録は課題の版を1増やす
// （親要件チケット #4 §アーキテクチャ決定: 「未承認の不可逆操作の集合の変化を
// 課題の版の比較で検出するため」）。
func (s *Store) CreateOperation(ctx context.Context, ch Channel, in OperationInput) (*IrreversibleOperation, error) {
	return s.createOperation(ctx, ch, nil, false, in)
}

// errOperationDuplicate は createOperation が skipDuplicate で、同じ課題に同じ種類・
// 同じ参照の不可逆操作が既にあったことを表す内部の sentinel（何も書かない）。
var errOperationDuplicate = errors.New("core: an operation with the same kind and ref already exists")

// createOperation は CreateOperation の本体。runID が非 nil なら作業ログの run_id に
// その run を書く（委譲の照合が経路 invoker で登録する）。skipDuplicate なら、同じ課題に
// 同じ種類・同じ参照の操作が既にあるとき（参照が無い入力では判定しない）、同じトランザク
// ションの中で errOperationDuplicate を返して何も書かない。
func (s *Store) createOperation(ctx context.Context, ch Channel, runID *int64, skipDuplicate bool, in OperationInput) (*IrreversibleOperation, error) {
	kind, ok := ParseOperationKind(in.Kind)
	if !ok {
		return nil, ErrValidation
	}
	if strings.TrimSpace(in.Summary) == "" {
		return nil, ErrValidation
	}
	cid, ok := parseChallengeID(in.ChallengeID)
	if !ok {
		return nil, ErrNotFound
	}

	actor, err := s.resolveActor()
	if err != nil {
		return nil, err
	}
	var result *IrreversibleOperation
	err = s.mutateAsRun(ctx, actor, ch, VerificationNone, runID, func(tx *sql.Tx, rec *activityRecorder) error {
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if IsTerminal(Table, StatusVocabulary, current.Status) {
			return ErrTerminalState
		}
		if skipDuplicate && in.Ref != nil {
			var n int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM operation WHERE challenge_id = ? AND kind = ? AND ref = ? AND NOT (state = ? AND closed_reason = ?)`,
				cid, string(kind), *in.Ref, string(OperationStateClosed), string(ClosedReasonChallengeRejected)).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return errOperationDuplicate
			}
		}

		nowStr := formatTimestamp(rec.at)
		now, err := parseTimestamp(nowStr)
		if err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx,
			`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at) VALUES (?, ?, ?, ?, ?, 1, ?)`,
			cid, string(kind), in.Summary, nullableRef(in.Ref), string(OperationStatePending), nowStr,
		)
		if err != nil {
			return err
		}
		opID, err := res.LastInsertId()
		if err != nil {
			return err
		}

		after := map[string]any{
			"operation_id": formatOperationID(opID),
			"kind":         string(kind),
			"summary":      in.Summary,
			"ref":          nullableRef(in.Ref),
			"state":        string(OperationStatePending),
		}
		if err := rec.record("operation", opID, "op_add", nil, after); err != nil {
			return err
		}

		// 課題の版を1増やし、その変化を課題のエントリ（action=op_add）として残す。
		if err := bumpChallengeVersionForOperation(ctx, tx, rec, cid, current.Version, opID, "op_add", nowStr, Attestation{}); err != nil {
			return err
		}

		result = &IrreversibleOperation{
			ID:          formatOperationID(opID),
			ChallengeID: current.ID,
			Kind:        kind,
			Summary:     in.Summary,
			Ref:         in.Ref,
			State:       OperationStatePending,
			Version:     1,
			CreatedAt:   now,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// OperationApprovalPreview は PrepareOperationApproval・PrepareOperationRejection
// が返す、不可逆操作の単独の承認・差し戻しの①（読み取り）の結果。要約テキストの
// 整形は呼び出し側（internal/cli/approval.go）が行う。
type OperationApprovalPreview struct {
	OperationID     string
	ChallengeID     string
	ChallengeTitle  string
	ChallengeStatus Status
	Kind            OperationKind
	Summary         string
	Ref             *string
	Version         int // 表示時点の不可逆操作の版（Execute* の ExpectedVersion にそのまま渡す）
	// ChallengeVersion は表示時点の課題の版（Execute* の
	// ExpectedChallengeVersion にそのまま渡す）。要約は課題の ID・タイトル・
	// 状態も見せるため、①②の間に課題が変われば ② を ErrConflict にする
	// （self-review 指摘。不可逆操作の版だけでは、要約に出した課題側の変化
	// ── T15 の差し戻しや edit ── を検出できず、人間が見た前提が崩れたまま
	// 本番反映の承認が成立しうる）。`op add`・不可逆操作の承認・差し戻しが
	// 課題の版を 1 増やす設計（親 #4 §アーキテクチャ決定）とも整合する。
	ChallengeVersion int
	// VerifiedHeadSHA は、この操作（release）の参照が指す PR について J5 が検証の入力に
	// した最新の head。nil は記録なし（承認を止めない）。release 以外では常に nil。
	VerifiedHeadSHA *string
}

// operationRow は operation テーブルの1行分の内部表現（読み取り専用の走査に使う）。
type operationRow struct {
	ID          int64
	ChallengeID int64
	Kind        string
	Summary     string
	Ref         sql.NullString
	State       OperationState
	Version     int
	CreatedAt   string // formatTimestamp 済みの文字列のまま保持し、呼び出し側で parseTimestamp する
}

func loadOperationRow(ctx context.Context, tx *sql.Tx, id int64) (*operationRow, error) {
	row := operationRow{ID: id}
	err := tx.QueryRowContext(ctx,
		`SELECT challenge_id, kind, summary, ref, state, version, created_at FROM operation WHERE id = ?`, id,
	).Scan(&row.ChallengeID, &row.Kind, &row.Summary, &row.Ref, &row.State, &row.Version, &row.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &row, nil
}

// prepareOperationApproval は PrepareOperationApproval・PrepareOperationRejection が
// 共有する読み取り。不可逆操作が存在しなければ ErrNotFound。既に承認・差し戻し済み
// （state != "pending"）なら ErrInvalidTransition（fail-closed。二重の承認・差し戻しを
// 防ぐ）。
//
// forApproval が true（承認の①）のときは、直前の試行の結果が merged_unapproved の
// release を ReapprovalForbiddenError で、完了確認待ちより前の release を ApprovalNotYetError で拒否する（差し戻しの①は通す）。
func (s *Store) prepareOperationApproval(ctx context.Context, id string, forApproval bool) (*OperationApprovalPreview, error) {
	oid, ok := parseOperationID(id)
	if !ok {
		return nil, ErrNotFound
	}

	var preview OperationApprovalPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		row, err := loadOperationRow(ctx, tx, oid)
		if err != nil {
			return err
		}
		if row.State != OperationStatePending {
			return ErrInvalidTransition
		}
		if forApproval {
			if err := rejectUnapprovable(ctx, tx, oid, OperationKind(row.Kind), row.ChallengeID); err != nil {
				return err
			}
		}
		challenge, err := loadChallenge(ctx, tx, row.ChallengeID)
		if err != nil {
			return err
		}

		preview = OperationApprovalPreview{
			OperationID:      formatOperationID(oid),
			ChallengeID:      challenge.ID,
			ChallengeTitle:   challenge.Title,
			ChallengeStatus:  challenge.Status,
			Kind:             OperationKind(row.Kind),
			Summary:          row.Summary,
			Version:          row.Version,
			ChallengeVersion: challenge.Version,
		}
		if row.Ref.Valid {
			v := row.Ref.String
			preview.Ref = &v
		}
		if preview.Kind == OperationKindRelease {
			if preview.VerifiedHeadSHA, err = latestVerifiedHead(ctx, tx, preview.Ref); err != nil {
				return err
			}
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// rejectReapproval は、opID の直前の試行（operation_execution で id が最大の行）の結果が
// merged_unapproved なら ReapprovalForbiddenError を返す。
func rejectReapproval(ctx context.Context, tx *sql.Tx, opID int64) error {
	forbidden, err := reapprovalForbidden(ctx, tx, opID)
	if err != nil {
		return err
	}
	if forbidden {
		return &ReapprovalForbiddenError{OperationID: formatOperationID(opID)}
	}
	return nil
}

// reapprovalForbidden は「承認し直せない」判定の正本: opID の直前の試行の結果が merged_unapproved か。
// rejectReapproval と、承認の ① が release ごとに返す ApprovalPreview.ReapprovalForbidden が使う。
func reapprovalForbidden(ctx context.Context, tx *sql.Tx, opID int64) (bool, error) {
	last, err := latestOperationExecution(ctx, tx, opID)
	if err != nil {
		return false, err
	}
	return last != nil && last.Result == ExecutionResultMergedUnapproved, nil
}

// PrepareOperationApproval は `approve <OP-ID>` の①（読み取り）。
func (s *Store) PrepareOperationApproval(ctx context.Context, id string) (*OperationApprovalPreview, error) {
	return s.prepareOperationApproval(ctx, id, true)
}

// PrepareOperationRejection は `reject <OP-ID> --reason <r>` の①（読み取り）。
// reason が strings.TrimSpace で空なら、端末を開く前に ErrValidation で拒否する
// （PrepareRejection と同じ規律）。
func (s *Store) PrepareOperationRejection(ctx context.Context, id string, reason string) (*OperationApprovalPreview, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, ErrValidation
	}
	return s.prepareOperationApproval(ctx, id, false)
}

// OperationApprovalRequest は ExecuteOperationApproval の入力（②＝書き込み）。
// Decision が ApprovalDecisionRejected のときだけ Reason が必須。
type OperationApprovalRequest struct {
	OperationID string
	// ExpectedVersion・ExpectedChallengeVersion は①が見せた時点の
	// 不可逆操作の版・課題の版。どちらかが変わっていれば ErrConflict。
	ExpectedVersion          int
	ExpectedChallengeVersion int
	Decision                 ApprovalDecision
	Reason                   *string
	// HeadSHA は承認の① で取った PR の head。release の承認では必須で、空なら ErrConflict。
	// ② で取り直さず、承認の記録の head_sha にそのまま残す。差し戻しと release 以外では使わない。
	HeadSHA string
	// HeadSources は、HeadSHA が最新の検証の head と異なるとき、core が自分で比較して「既定ブランチの取り込みだけで
	// CI が通っている」ことを確かめるための取得の口。CLI の判定の申告は使わない。口が無い・確かめられないときは ErrConflict。
	HeadSources ReleaseHeadSources
	// AcceptUndeterminable は、取り込みだけとも中身の変更とも確かめられない（比較の打ち切り等。人間待ち）head を、
	// 人が根拠を見て承認する選択。core が自分の評価でも人間待ちと確かめたときだけ有効で、根拠を作業ログに残す。
	AcceptUndeterminable bool
}

// ExecuteOperationApproval は `approve <OP-ID>` / `reject <OP-ID> --reason` の
// ②（書き込み）。確認が成立した（att が有効な）ことと、表示時点の不可逆操作の版
// （ExpectedVersion）がまだ最新であることを条件に、承認・差し戻しの記録と
// 不可逆操作の状態変更、課題の版の1増加、作業ログへの記録を1つのトランザクションで
// 行う。版が変わっていれば ErrConflict。課題が完了（done）した後でも実行できる
// （保留した本番反映のため。terminal_state の判定はしない）。
func (s *Store) ExecuteOperationApproval(ctx context.Context, req OperationApprovalRequest, att Attestation) (*IrreversibleOperation, *Approval, error) {
	switch req.Decision {
	case ApprovalDecisionApproved:
		if req.Reason != nil {
			return nil, nil, ErrValidation
		}
	case ApprovalDecisionRejected:
		if req.Reason == nil || strings.TrimSpace(*req.Reason) == "" {
			return nil, nil, ErrValidation
		}
	default:
		return nil, nil, ErrValidation
	}

	act := actionOperationApprove
	if req.Decision == ApprovalDecisionRejected {
		act = actionOperationReject
	}
	if !attestationPermits(att, req.OperationID, act) {
		return nil, nil, ErrVerificationRejected
	}
	oid, ok := parseOperationID(req.OperationID)
	if !ok {
		return nil, nil, ErrNotFound
	}

	var assessed map[int64]*ReleaseHeadAssessment
	if req.Decision == ApprovalDecisionApproved && strings.TrimSpace(req.HeadSHA) != "" {
		var err error
		if assessed, err = s.assessHeadsForApproval(ctx, map[int64]string{oid: strings.TrimSpace(req.HeadSHA)}, req.HeadSources); err != nil {
			return nil, nil, err
		}
	}

	var opOut IrreversibleOperation
	var approvalOut Approval
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		row, err := loadOperationRow(ctx, tx, oid)
		if err != nil {
			return err
		}
		if err := s.chatGate(ctx, tx, att, act, OperationKind(row.Kind)); err != nil {
			return err
		}
		if row.State != OperationStatePending {
			return ErrInvalidTransition
		}
		if req.Decision == ApprovalDecisionApproved {
			if err := rejectUnapprovable(ctx, tx, oid, OperationKind(row.Kind), row.ChallengeID); err != nil {
				return err
			}
		}
		if row.Version != req.ExpectedVersion {
			return ErrConflict
		}

		// release の承認は、① で取った head を必須とし、J5 が検証した最新の head（記録があれば）と
		// 一致しなければ承認しない。
		headSHA, mergeInHead, undeterminable := "", "", ""
		if req.Decision == ApprovalDecisionApproved && OperationKind(row.Kind) == OperationKindRelease {
			headSHA = strings.TrimSpace(req.HeadSHA)
			if headSHA == "" {
				return ErrConflict
			}
			var ref *string
			if row.Ref.Valid {
				ref = &row.Ref.String
			}
			verified, err := latestVerifiedHead(ctx, tx, ref)
			if err != nil {
				return err
			}
			ok, record, undet := releaseHeadVerdict(verified, headSHA, assessed[oid], req.AcceptUndeterminable)
			if !ok {
				return ErrConflict
			}
			undeterminable = undet
			if record {
				mergeInHead = *verified
			}
		}

		challenge, err := loadChallenge(ctx, tx, row.ChallengeID)
		if err != nil {
			return err
		}
		// 要約は課題の ID・タイトル・状態も見せるため、①②の間に課題が
		// 変わっていれば承認を成立させない（self-review 指摘。仕様
		// §承認「要約を表示してから確認が入力されるまでの間に、対象
		// （課題のフィールド・状態・計画の版・その課題の未承認の不可逆操作の
		// 集合）が変わっていれば、承認を成立させない」）。
		if challenge.Version != req.ExpectedChallengeVersion {
			return ErrConflict
		}

		nowStr := formatTimestamp(rec.at)
		now, err := parseTimestamp(nowStr)
		if err != nil {
			return err
		}

		newState, approvalRowID, err := approveOperationInTx(ctx, tx, rec, operationApprovalWrite{
			opID:                   oid,
			challengeID:            row.ChallengeID,
			version:                row.Version,
			decision:               req.Decision,
			reason:                 req.Reason,
			att:                    att,
			nowStr:                 nowStr,
			headSHA:                headSHA,
			mergeInHead:            mergeInHead,
			undeterminableAccepted: undeterminable,
		})
		if err != nil {
			return err
		}

		// 不可逆操作の承認・差し戻しでも課題の版を1増やす（親要件チケット #4
		// §アーキテクチャ決定）。これにより、完了の承認の要約表示後・確認前に
		// 別プロセスが対象の release を先に承認した場合、その完了の承認の
		// ExpectedVersion 比較が ErrConflict を検出できる。action は
		// entity="challenge" の approve/reject（課題そのものの承認・差し戻し。
		// approval_kind を持つ）と紛れないよう op_approve／op_reject を使う。
		challengeAction := "op_reject"
		if req.Decision == ApprovalDecisionApproved {
			challengeAction = "op_approve"
		}
		if err := bumpChallengeVersionForOperation(ctx, tx, rec, row.ChallengeID, challenge.Version, oid, challengeAction, nowStr, att); err != nil {
			return err
		}
		linkAction := chatLinkReject
		if req.Decision == ApprovalDecisionApproved {
			linkAction = chatLinkApprove
		}
		if err := linkChatOperation(ctx, tx, att, row.ChallengeID, linkAction, nowStr); err != nil {
			return err
		}

		createdAt, err := parseTimestamp(row.CreatedAt)
		if err != nil {
			return err
		}
		opOut = IrreversibleOperation{
			ID:          formatOperationID(oid),
			ChallengeID: formatChallengeID(row.ChallengeID),
			Kind:        OperationKind(row.Kind),
			Summary:     row.Summary,
			State:       newState,
			Version:     row.Version + 1,
			CreatedAt:   createdAt,
		}
		if row.Ref.Valid {
			v := row.Ref.String
			opOut.Ref = &v
		}

		opIDStr := formatOperationID(oid)
		approvalOut = Approval{
			ID:            formatApprovalID(approvalRowID),
			Kind:          ApprovalKindRelease,
			Decision:      req.Decision,
			OperationID:   &opIDStr,
			TargetVersion: row.Version,
			Actor:         att.Actor(),
			Channel:       string(att.Channel()),
			Verification:  string(att.Verification()),
			Reason:        req.Reason,
			DecidedAt:     now,
		}
		approvalOut.RelaySession, approvalOut.RelayQuote = att.relayPtrs()
		if mergeInHead != "" {
			v := mergeInHead
			approvalOut.MergeInVerifiedHead = &v
		}
		// 応答の操作も show・status と同じ形の値にする（承認の記録は書き込み済み）。
		one := []IrreversibleOperation{opOut}
		if err := fillOperationExecutionInfo(ctx, tx, one); err != nil {
			return err
		}
		opOut = one[0]
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// 差し戻した操作は実行しないので、完了した課題の下書きは、まだ実行していない最後の 1 件なら消す。
	if req.Decision == ApprovalDecisionRejected {
		cid, _ := parseChallengeID(opOut.ChallengeID)
		s.cleanupSpecDraft(ctx, cid, att.actor)
	}
	return &opOut, &approvalOut, nil
}

// bumpChallengeVersionForOperation は、不可逆操作の登録・単独の承認・差し戻しに
// 伴って課題の版を1増やし（currentVersion を条件にした楽観ロック）、その変化を
// 同じトランザクションで課題のエントリ（entity="challenge"）として作業ログへ残す
// （S2〔Issue #39〕）。版の増分とエントリの記録をこの1か所で対にし、片方だけを
// 書く経路を作らない（エントリが無いと log <C-ID> で課題の版が飛んで見える）。
// before は null（変わった項目は版だけで、版は before に載せない＝S1）、after は
// 新しい課題の版と、原因になった不可逆操作への参照（operation_id）を持つ。
// D12 の一括承認は、完了の承認の遷移が版の増分と記録を行うため、これを呼ばない。
func bumpChallengeVersionForOperation(ctx context.Context, tx *sql.Tx, rec *activityRecorder, challengeID int64, currentVersion int, opID int64, action string, nowStr string, att Attestation) error {
	newVersion := currentVersion + 1
	res, err := tx.ExecContext(ctx,
		`UPDATE challenge SET version = ?, updated_at = ? WHERE id = ? AND version = ?`,
		newVersion, nowStr, challengeID, currentVersion,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return fmt.Errorf("core: %s for operation %s: expected to bump challenge %s version, updated %d rows", action, formatOperationID(opID), formatChallengeID(challengeID), affected)
	}
	after := map[string]any{
		"version":      newVersion,
		"operation_id": formatOperationID(opID),
	}
	att.addRelayTo(after)
	return rec.record("challenge", challengeID, action, nil, after)
}

// operationApprovalWrite は approveOperationInTx の入力（不可逆操作 1 件分の
// 承認・差し戻し）。
type operationApprovalWrite struct {
	opID        int64
	challengeID int64
	version     int // 更新前の不可逆操作の版（approval.target_version・楽観ロックの条件）
	decision    ApprovalDecision
	reason      *string // 差し戻しのときだけ非 nil
	att         Attestation
	nowStr      string // 呼び出し元のトランザクションと共有する日時
	// headSHA は承認の記録の head_sha に残す、承認の ① で取った PR の head。空なら NULL
	// （release 以外の操作・差し戻し）。
	headSHA string
	// mergeInHead は、取り込みだけと判定して承認したときの検証の head（承認の記録の merge_in_verified_head）。
	// 空なら NULL。
	mergeInHead string
	// undeterminableAccepted は、人間待ち（取り込みだけとも中身の変更とも確かめられない）の head を人が承認したときの、
	// 判定できなかった理由。作業ログの after に残す。空なら残さない。
	undeterminableAccepted string
}

// approveOperationInTx は不可逆操作 1 件について、呼び出し元のトランザクション内で
// (1) operation の state と version の更新、(2) approval 行（種類は操作の種類に
// かかわらず ApprovalKindRelease・対象の operation_id つき＝H2・H5）の記録、
// (3) 作業ログへの entity="operation" のエントリの記録、を行い、新しい状態を返す。
//
// 単独の承認・差し戻し（ExecuteOperationApproval）と D12 の一括承認
// （approval.go の autoApproveReleases）が共有する唯一の実装である
// （self-review 指摘: 以前は同じ 3 つの書き込みが 2 箇所に別実装で存在し、
// 片方だけを直すと経路によって記録の形がずれる状態だった）。課題の版の増分は
// 呼び出し元が行う（単独の経路は 1 件ごとに bumpChallengeVersionForOperation で
// +1 と課題のエントリの記録を対で行い、D12 は遷移が 1 回だけ +1 して記録する）。
func approveOperationInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, w operationApprovalWrite) (OperationState, int64, error) {
	newState, ok := operationStateForDecision(w.decision)
	if !ok {
		return "", 0, ErrValidation
	}
	newVersion := w.version + 1

	ores, err := tx.ExecContext(ctx,
		`UPDATE operation SET state = ?, version = ? WHERE id = ? AND version = ?`,
		string(newState), newVersion, w.opID, w.version,
	)
	if err != nil {
		return "", 0, err
	}
	oaffected, err := ores.RowsAffected()
	if err != nil {
		return "", 0, err
	}
	if oaffected != 1 {
		return "", 0, fmt.Errorf("core: %s operation %s: expected to update 1 row, updated %d", w.decision, formatOperationID(w.opID), oaffected)
	}

	var reasonVal any
	if w.decision == ApprovalDecisionRejected {
		if w.reason == nil {
			return "", 0, ErrValidation
		}
		reasonVal = *w.reason
	}
	relaySession, relayQuote := w.att.relayColumns()
	ares, err := tx.ExecContext(ctx,
		`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, reason, decided_at, relay_session, relay_quote, head_sha, merge_in_verified_head)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.challengeID, w.opID, string(ApprovalKindRelease), string(w.decision), w.version,
		w.att.Actor(), string(w.att.Channel()), string(w.att.Verification()), reasonVal, w.nowStr, relaySession, relayQuote,
		nullableTextColumn(w.headSHA), nullableTextColumn(w.mergeInHead),
	)
	if err != nil {
		return "", 0, err
	}
	approvalID, err := ares.LastInsertId()
	if err != nil {
		return "", 0, err
	}

	before := map[string]any{"state": string(OperationStatePending)}
	after := map[string]any{"state": string(newState), "version": newVersion}
	if w.decision == ApprovalDecisionRejected {
		after["reason"] = *w.reason
	}
	if w.undeterminableAccepted != "" {
		after["undeterminable_head_accepted"] = w.undeterminableAccepted
	}
	if w.mergeInHead != "" {
		after["merge_in_verified_head"] = w.mergeInHead
	}
	w.att.addRelayTo(after)
	// action は decision の値（approved/rejected）ではなく、challenge
	// エンティティの作業ログと同じ動詞形（approve/reject。transition.go の
	// OpApprove/OpReject と同じ文字列）を使う（log の action 語彙を
	// エンティティ間で揃えるため）。
	action := string(OpReject)
	if w.decision == ApprovalDecisionApproved {
		action = string(OpApprove)
	}
	if err := rec.record("operation", w.opID, action, before, after); err != nil {
		return "", 0, err
	}
	return newState, approvalID, nil
}
