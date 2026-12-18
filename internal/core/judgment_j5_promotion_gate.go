package core

// 課題の単位の確かめ（J5）の入力に、上げる依頼の昇格前の検査（ステップ promotion-gate）の記録を、PR の head と突き合わせて載せる。
//
// 上げるフローは、既定ブランチの取り込みと push の後に統合ブランチの先頭を検査し直し、検査したコミットと結果を契約の出力の
// promotion_gate に返す（contract_run.promotion_gate）。人が PR の本文に書いた記録は、取り込みで先頭が進むと古くなるので、
// こちらの機械の記録を根拠にさせる。PR の head の記録がまだ無い間は、J5 を起動せず、保留も立てずに、次のラウンドへ回す。
// ラウンドの合間の状態の確認で上げる依頼を読み直しても、レビュー待ちのまま head の記録が届いていなければ、待っても届かない
// （上げるフローは、答えを受けるまで検査をし直さない）。このときは main マージの操作を閉じて保留を立てる（flywheel#1961）。
// 閉じた操作の上げる依頼は、次の状態の確認が取り消す（obsoleteContractRun）。回答の後に、上げる依頼を始め直して検査する。
//
// 待たない場合（通常どおり J5 を呼ぶ）。待っても次の記録が来ないか、別の経路が解くもの:
//   - 検査のステップを持たない実行（検査を回さない定義・ほかの委譲先）
//   - 版が空の pass（PR を受けた依頼の素通し。検査をしていない）
//   - 終わった上げる依頼
//   - コンフリクトの PR（コンフリクトによる差し戻しに置き換わり、上げる依頼を始め直す）
//   - open な PR の head が取れない

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// labelPromotionGateSection は昇格前の検査の記録の区画のラベル（指示文はこの名前で区画を指す）。
const labelPromotionGateSection = "昇格前の検査の記録"

// promotionGateStep は昇格前の検査のステップの名前。
const promotionGateStep = "promotion-gate"

// j5PromotionRecord は、確かめる PR の成果物を取り込んだ上げる依頼の、昇格前の検査の記録。
type j5PromotionRecord struct {
	// RowID は上げる依頼の契約の実行の内部 ID。
	RowID int64
	// ExternalRunID は上げる依頼の外部の実行 ID。
	ExternalRunID string
	// PRURL は上げる PR（上げる依頼が結び付く反映の操作の対象）。結び付きが無ければ空。
	PRURL string
	// Open は上げる依頼が終わっていないか。
	Open bool
	// HasStep は、その実行が昇格前の検査を回すか（ステップの記録があるか、記録そのものがある）。
	HasStep bool
	// Record は最後の記録。無ければ（読めなければ）nil。
	Record *ContractPromotionGate
	// Awaited は「昇格前の検査の記録を待っている」印（contract_run.promotion_awaited）。
	Awaited promotionAwait
	// AtReview は、最後に読んだ状態が、レビュー待ちか。
	AtReview bool
}

// promotionAwait は contract_run.promotion_awaited の値。
type promotionAwait int

const (
	promotionNotAwaited promotionAwait = 0
	// promotionAwaited は、確かめが記録を待ち始めた（その後の読み直しは、まだ）。
	promotionAwaited promotionAwait = 1
	// promotionAwaitedReread は、待ち始めた後に上げる依頼を読み直して、まだレビュー待ちだった。
	promotionAwaitedReread promotionAwait = 2
)

// wontArrive は、待っても次の記録が届かないと確かめたか（待ち始めた後に読み直しても、レビュー待ちのまま）。
func (r *j5PromotionRecord) wontArrive() bool {
	return r.AtReview && r.Awaited == promotionAwaitedReread
}

// loadJ5PromotionRecord は、実行 runID（確かめる PR の成果物を取り込んだ実行）が結び付く上げる依頼の記録を読む。上げる依頼に
// 結び付かなければ nil。記録が壊れていれば、記録が無いものとして扱う。
func loadJ5PromotionRecord(ctx context.Context, tx *sql.Tx, runID int64) (*j5PromotionRecord, error) {
	rec := &j5PromotionRecord{}
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT k.id, k.external_run_id, COALESCE(o.ref, ''), k.ended_at IS NULL, k.promotion_gate, k.promotion_awaited,
		k.state = ? AND COALESCE(k.requested_kind, '') = ?
		FROM run r JOIN contract_run k ON k.id = r.contract_run_id LEFT JOIN operation o ON o.id = k.operation_id
		WHERE r.id = ? AND k.kind = ?`, string(ContractStateWaiting), contractRequestedKindReview, runID, contractRunKindReflect).
		Scan(&rec.RowID, &rec.ExternalRunID, &rec.PRURL, &rec.Open, &raw, &rec.Awaited, &rec.AtReview)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM contract_run_step WHERE contract_run_id = ? AND step = ?)`,
		rec.RowID, promotionGateStep).Scan(&rec.HasStep); err != nil {
		return nil, err
	}
	if raw.Valid {
		var g ContractPromotionGate
		if json.Unmarshal([]byte(raw.String), &g) == nil && g.Result != "" {
			rec.Record, rec.HasStep = &g, true
		}
	}
	return rec, nil
}

// markPromotionGateAwaited は、上げる依頼の「昇格前の検査の記録を待っている」印を、待っているなら付け（付いていればそのまま）、待っていないなら外す。
func (s *Store) markPromotionGateAwaited(ctx context.Context, rec *j5PromotionRecord, awaited bool) error {
	if rec == nil {
		return nil
	}
	if awaited == (rec.Awaited != promotionNotAwaited) {
		return nil
	}
	to := promotionNotAwaited
	if awaited {
		to = promotionAwaited
	}
	return classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET promotion_awaited = ? WHERE id = ?`, int(to), rec.RowID)
		return err
	}))
}

// markPromotionGateReread は、記録を待っている上げる依頼 rowID を読み直して、まだレビュー待ちだったことを記録する。
func (s *Store) markPromotionGateReread(ctx context.Context, rowID int64) error {
	return classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET promotion_awaited = ? WHERE id = ? AND promotion_awaited = ?`,
			int(promotionAwaitedReread), rowID, int(promotionAwaited))
		return err
	}))
}

// holdPromotionGateStale は、上げる PR の head の昇格前の検査の記録が、待っても届かない課題を保留にする（1 つの遷移）。main マージの操作を閉じ、
// 回答で戻る先は進行中（上げる依頼を始め直して検査する）。委譲先の実行が止まったときと同じ止まり方なので、先にスーパーバイザーが受ける。
// 課題が検証中でないか、確かめを始めたときと版が違えば何もせず false。
func (s *Store) holdPromotionGateStale(ctx context.Context, in J5AutoInput, ch Challenge, question string) (bool, error) {
	actor, err := s.resolveActor()
	if err != nil {
		return false, err
	}
	_, err = s.runTransition(ctx, runTransitionParams{
		actor: actor, channel: ChannelInvoker, verification: VerificationNone, id: ch.ID, op: OpHold, preceding: NoStatus,
	}, func(ctx context.Context, tc *transitionCtx) error {
		if tc.current.Status != StatusVerifying || tc.current.Version != ch.Version {
			return errReconcileNotEligible
		}
		if err := closeReflectOperations(ctx, tc, tc.id, "", "昇格前の検査の後に PR の先頭が動き、新しい先頭の検査の記録が届かないため、main マージの操作を閉じた"); err != nil {
			return err
		}
		opts := stopHoldOptions(StopKindDelegateStopped, s.liveDeclaration(in.AgentDecl))
		opts.FallbackTitle = "昇格前の検査をやり直すか"
		_, err := s.insertHoldWithOccurrenceIDFrom(ctx, tc, question, holdReasonContractStopped, "", StatusInProgress, opts)
		return err
	})
	if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, errReconcileNotEligible) {
		return false, nil
	}
	return err == nil, err
}

func promotionGateStaleQuestion(pr *UpstreamPullRequestChecks, recorded, runID string) string {
	return fmt.Sprintf("main マージ前の検査が終わった後に、PR（%s）の先頭が動いた。いまの先頭（%s）を検査した記録が無く、待っても届かない（いまの記録: %s。上げる依頼: %s）。\n",
		pr.URL, pr.HeadSHA, recorded, runID) +
		"課題を進行中へ戻して保留にした。main マージの操作は閉じ、上げる依頼は取り消す。回答すると、上げる依頼を始め直し、いまの先頭で検査をやり直す。" +
		"先頭が動いた理由に心当たりが無ければ、PR に足されたコミットを確かめてから回答する。"
}

// promotionGateAwaited は、契約の実行 rowID に「昇格前の検査の記録を待っている」印があるか。
func (s *Store) promotionGateAwaited(ctx context.Context, rowID int64) (bool, error) {
	var awaited bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT promotion_awaited <> 0 FROM contract_run WHERE id = ?`, rowID).Scan(&awaited)
	})
	return awaited, classifyReadWriteErr(err)
}

// passThrough は、検査をせずに通した記録（版が空の pass）か。
func (r *j5PromotionRecord) passThrough() bool {
	return r.Record != nil && r.Record.Result == "pass" && r.Record.CommitSHA == ""
}

// promotionPR は prs のうちの、open で head の取れている上げる PR（無ければ nil）。ほかの PR の head は記録と突き合わせない。
func (r *j5PromotionRecord) promotionPR(prs []UpstreamPullRequestChecks) *UpstreamPullRequestChecks {
	repo, number, ok := parsePullRequestURL(r.PRURL)
	if !ok {
		return nil
	}
	for i, pr := range prs {
		if !isOpenPR(pr) || pr.HeadSHA == "" {
			continue
		}
		if rp, n, ok := parsePullRequestURL(pr.URL); ok && n == number && strings.EqualFold(rp, repo) {
			return &prs[i]
		}
	}
	return nil
}

// matches は、記録の版が pr の head と一致するか。
func (r *j5PromotionRecord) matches(pr *UpstreamPullRequestChecks) bool {
	return r.Record != nil && sameCommit(pr.HeadSHA, r.Record.CommitSHA)
}

// promotionGateWait は、PR の head の昇格前の検査が通った記録を待つために J5 を起動しないとき、その見送りを返す（待たないなら nil）。
// 待っても記録が届かないと確かめたとき（wontArrive）は、保留の問いも返す（届きうる間は空）。
func promotionGateWait(challengeID string, rec *j5PromotionRecord, prs []UpstreamPullRequestChecks) (ns *NotStarted, staleQuestion string) {
	if rec == nil || !rec.Open || !rec.HasStep || rec.passThrough() || len(conflictingPullRequests(prs)) > 0 {
		return nil, ""
	}
	pr := rec.promotionPR(prs)
	if pr == nil || (rec.matches(pr) && rec.Record.Result == "pass") {
		return nil, ""
	}
	recorded := "記録なし"
	if g := rec.Record; g != nil {
		recorded = fmt.Sprintf("%s（版: %s）", g.Result, g.CommitSHA)
	}
	// 待ち始めたばかりの間と、上げるフローが動いている間は、サイクルのラウンドを続ける（次のラウンドの状態の確認が読み直す）。
	// 待ち始めた後の読み直しができていないときは、ラウンドを続ける理由にしない（WaitNotResolving）。
	ns = &NotStarted{ChallengeID: challengeID, Reason: NotStartedWaitingExternal, WaitNotResolving: rec.AtReview && rec.Awaited != promotionNotAwaited,
		Detail: fmt.Sprintf("%s の head（%s）で通った昇格前の検査の記録を待つ（いまの記録: %s。上げる依頼: %s）", pr.URL, pr.HeadSHA, recorded, rec.ExternalRunID)}
	if rec.wontArrive() {
		staleQuestion = promotionGateStaleQuestion(pr, recorded, rec.ExternalRunID)
	}
	return ns, staleQuestion
}

// formatPromotionGateSection は区画「昇格前の検査の記録」の本文（載せる記録が無ければ空）。
func formatPromotionGateSection(rec *j5PromotionRecord, prs []UpstreamPullRequestChecks) string {
	if rec == nil || rec.Record == nil || rec.passThrough() {
		return ""
	}
	g := rec.Record
	var b strings.Builder
	b.WriteString("上げるフローが統合ブランチの先頭で回した昇格前の検査の記録（フローの実行が記録した機械の記録。自己申告ではない）。" +
		"PR の本文に人が書いたゲートの記録は読んでよいが、この記録と食い違うときは、この記録を優先する。\n")
	fmt.Fprintf(&b, "- 結果: %s\n- 検査した版（コミット）: %s\n", g.Result, g.CommitSHA)
	if d := strings.TrimSpace(g.Detail); d != "" {
		b.WriteString("- 検査の説明: " + strings.ReplaceAll(d, "\n", " ") + "\n")
	}
	pr := rec.promotionPR(prs)
	switch {
	case pr == nil:
		b.WriteString("- 検証する版との照合: open な PR の head が取れていないため、この記録の版が検証する版か確かめられない。")
	case rec.matches(pr) && g.Result == "pass":
		b.WriteString("- 検証する版との照合: PR の head と一致する。検証する版で昇格前の検査は通った（統合ブランチの全体の検査の条件の根拠にしてよい）。")
	case rec.matches(pr):
		b.WriteString("- 検証する版との照合: PR の head と一致する。検証する版で昇格前の検査は通っていない。")
	default:
		fmt.Fprintf(&b, "- 検証する版との照合: PR の head（%s）と一致しない。この記録は検証する版の根拠にならない。", pr.HeadSHA)
	}
	return b.String()
}
