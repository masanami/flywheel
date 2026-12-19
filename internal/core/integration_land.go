package core

// このファイルは、統合先を使う課題のタスクの実行を、委譲の段の先頭の状態の確認が「統合先へ入れる」まで進める規則を持つ
// （docs/features/core-redesign.md §タスクの検証と、統合先へ入れる）。
//
//   - 検証した中身（verified_ref）を持つタスクの実行がレビュー待ちのとき（landVerifiedReview）: 中身が同じなら、チェックを確かめて
//     commands.resume で「入れてよい」（{choice} が land、{approved_ref} が検証した中身）を返す。「入れてよい」が届いたのに同じ中身が
//     戻れば land_refused の保留。中身が違えば、上流の比較の口で取り込みだけかを見分ける。
//   - succeeded を読んだとき（finishIntegrationLanding）: 成果物が統合先へ入っていて入った中身が land_ref と同じならタスクを済みにする。
//
// 反映の操作は作らず、オーナーの承認も求めない。チェックの分け方・比較の判定は、反映の操作の実行と共用する
// （summarizeChecks・classifyContentMove・approvedHeadChecks）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// integrationTaskRun は row が、統合先を使う課題のタスクの契約の実行か。
func (s *Store) integrationTaskRun(ctx context.Context, row *contractRunRow) (bool, error) {
	if row.Kind != contractRunKindTask || row.TaskID == nil {
		return false, nil
	}
	var integ bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		u, err := challengeUsesIntegration(ctx, tx, row.ChallengeID)
		integ = err == nil && u != nil && *u
		return err
	})
	return integ, classifyReadWriteErr(err)
}

// taskRemoteRepo は、タスクのリポジトリ（宣言の名前）の remote（"<owner>/<name>"）。引けなければ空。
func (s *Store) taskRemoteRepo(ctx context.Context, taskID *int64, decl *ConnectorsDeclaration) (string, error) {
	if taskID == nil || decl == nil {
		return "", nil
	}
	var name string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		qerr := tx.QueryRowContext(ctx, `SELECT repo FROM task WHERE id = ?`, *taskID).Scan(&name)
		if errors.Is(qerr, sql.ErrNoRows) {
			return nil
		}
		return qerr
	})
	if err = classifyReadWriteErr(err); err != nil {
		return "", err
	}
	for i := range decl.Repos {
		if decl.Repos[i].Name == name {
			return decl.Repos[i].Remote, nil
		}
	}
	return "", nil
}

// loadContractRunRow は契約の実行 id の最新の行。
func (s *Store) loadContractRunRow(ctx context.Context, id int64) (*contractRunRow, error) {
	var cur *contractRunRow
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		cur, err = scanContractRun(tx.QueryRowContext(ctx, contractRunSelect+` WHERE id = ?`, id))
		return err
	})
	return cur, classifyReadWriteErr(err)
}

func checksFailedQuestion(runID, ref string) string {
	return fmt.Sprintf("委譲先の実行（%s）の、検証した中身（%s）のチェックに失敗がある。統合先へ入れずに止めた。", runID, ref) +
		"チェックを直してから回答すると、もう一度チェックを確かめて、失敗が無ければ委譲先へ「入れてよい」を返す。終わっていないチェックの終わりは、ふつうは待たない" +
		"（宛先の最新を取り込んだだけで動いた中身で、取り込む前の中身のチェックも失敗しているときと、宛先の保護の決まりが止めている間は、終わるまで待つ）。課題を取り下げることもできる。"
}

// checksNotStartedLimit は、取り込みだけで動いた中身のチェックが 0 件のまま（前の中身にはチェックがあった）待つ時間の上限。
// 超えたら、黙って待ち続けずに保留にする（flywheel#1915）。始まりかけのチェックは、ふつう数分のうちに現れる。
const checksNotStartedLimit = 10 * time.Minute

// チェックが始まらない保留（理由 checks_not_started）の選択肢の識別。
const (
	checksNotStartedOptionRecheck = "recheck"
	checksNotStartedOptionProceed = "proceed"
)

func checksNotStartedQuestion(runID, ref string) string {
	return fmt.Sprintf("委譲先の実行（%s）の、検証した中身（%s）のチェックが、%d 分たっても始まらない。", runID, ref, int(checksNotStartedLimit/time.Minute)) +
		"この中身は、宛先の最新を取り込んだだけで動いた PR の先頭で、取り込む前の先頭のチェックは通っていなかった（失敗していた）。統合先へ入れずに止めた。\n" +
		"チェックを手で起動してから（CI を手動で起動するリポジトリなら、PR のブランチで起動する）「チェックを確かめ直す」を選ぶと、もう一度チェックを確かめる。" +
		"取り込む前の先頭のチェックが失敗しているので、起動したチェックが終わるまで待ち、すべて通れば委譲先へ「入れてよい」を返す（失敗があれば、入れずにもう一度止める）。チェックを回さずに入れてよければ「チェック無しで進める」を選ぶ。課題を取り下げることもできる。"
}

// checksNotStartedOptions は、チェックが始まらない保留の決まった選択肢。
func checksNotStartedOptions() []HoldOption {
	return []HoldOption{
		{ID: checksNotStartedOptionRecheck, Label: "チェックを確かめ直す", Description: fmt.Sprintf("チェックを手で起動した後に選ぶ。もう一度チェックを確かめ、起動したチェックが終わるまで待って、すべて通れば統合先へ入れる（失敗があれば、入れずにもう一度止める。%d 分たっても 0 件のままなら、もう一度この保留になる）。選択肢を選ばず文だけで答えても確かめ直す", int(checksNotStartedLimit/time.Minute))},
		{ID: checksNotStartedOptionProceed, Label: "チェック無しで進める", Description: "この中身に限り、チェックが 0 件のまま統合先へ入れる（「入れてよい」を返す前にチェックが付いたときは、その結果に従う）"},
	}
}

func landRefusedQuestion(runID, ref, summary, text string) string {
	q := fmt.Sprintf("委譲先の実行（%s）へ「入れてよい」を返したが、同じ中身（%s）のレビュー待ちが戻った。委譲先は、検証した中身を統合先へ入れなかった。\n委譲先の要約: %s", runID, ref, summary)
	if t := strings.TrimSpace(text); t != "" {
		q += "\n求められた操作: " + t
	}
	return q + "\n原因を直してから回答すると、もう一度「入れてよい」を返す。課題を取り下げることもできる。"
}

// landedStoppedQuestion は、「入れてよい」を返し済みの実行が失敗・取り消しで終わったが、統合先へ入った中身が検証した中身（ref）と違うときの問い。
func landedStoppedQuestion(runID string, state ContractState, ref string) string {
	return fmt.Sprintf("委譲先の実行（%s）が「入れてよい」を受け取った後に、%sした。統合先へ入っているが、入った中身が、検証した中身（%s）と違う。", runID, contractStateWord(state), ref) +
		"入った中身を確かめてから回答すると、このタスクを進行中へ戻して委譲し直す。課題を取り下げることもできる。"
}

func landedEndedQuestion(runID, ref string, otherContent bool) string {
	if otherContent {
		return fmt.Sprintf("委譲先の実行（%s）が「入れてよい」を受け取って終わった（成功）。統合先へ入っているが、入った中身が、検証した中身（%s）と違う。", runID, ref) +
			"入った中身を確かめてから回答すると、このタスクを進行中へ戻して委譲し直す。課題を取り下げることもできる。"
	}
	return fmt.Sprintf("委譲先の実行（%s）が「入れてよい」を受け取って終わった（成功）が、成果物は統合先へ入っていない。", runID) +
		"回答すると、このタスクを進行中へ戻して委譲し直す。課題を取り下げることもできる。"
}

// landVerifiedReview は、統合先を使う課題のタスクの実行が、成果物つきのレビュー待ちを返した（状態の確認の読み rep）とき、
// 検証した中身を持つなら、上の規則で「入れてよい」を返す・保留にする・検証した中身を改める／消す。何も変えないときは rep をそのまま返す。
func (s *Store) landVerifiedReview(ctx context.Context, in ContractPollInput, row *contractRunRow, connector *Connector, binding *sourceBinding, planVersion, cycleID *int64, rep *ContractRunReport) (*ContractRunReport, error) {
	ra := rep.RequestedAction
	if ra == nil || ra.Kind != contractRequestedKindReview || !hasLandOption(ra.Options) {
		return rep, nil
	}
	got, n := reviewContentRefs(rep.Artifacts)
	if n != 1 {
		return rep, nil
	}
	cur, err := s.loadContractRunRow(ctx, row.ID)
	if err != nil || cur.VerifiedRef == "" {
		return rep, err // 検証した中身が無ければ、レビュー待ちでも「入れてよい」を返さない
	}
	scope, err := s.loadReviewIntakeScope(ctx, cur.ChallengeID, cur.ExternalRunID)
	if err != nil {
		return nil, err
	}
	if scope.TaskStatus != TaskStatusVerifying {
		return rep, nil
	}
	if may, err := s.taskMayProceedFor(ctx, cur.ChallengeID, scope.TaskID); err != nil || !may {
		return rep, err // 課題を止める保留・このタスクを止める保留が開いている間は「入れてよい」を返さない
	}
	cur.reqFacts, cur.holdSuccessEnd = connector.RequiredFacts, true
	rs := in.releaseSource()
	// hold は止まり方 kind を渡して保留を立てる（kind が空なら渡さない）。止まり方は理由から導かず、呼び出し元が渡す。
	hold := func(q string, reason holdReason, kind StopKind) (*ContractRunReport, error) {
		var opts HoldOptionsInput
		if kind != "" {
			opts = stopHoldOptions(kind, rs.agent())
		}
		held, err := s.holdContractReviewWith(ctx, rep, q, reason, opts, nil)
		rep.Held = held
		return rep, err
	}
	if got != cur.VerifiedRef {
		moved, err := s.settleMovedContent(ctx, rs, cur, rep, got)
		if err != nil || moved != movedMergeIn {
			return rep, err // コンフリクトの解消あり・検証し直しは、「入れてよい」を返さない
		}
		cur.VerifiedRef, cur.LandRef, cur.LandDelivered = got, "", false
	} else if cur.LandDelivered && cur.LandRef == got {
		return hold(landRefusedQuestion(cur.ExternalRunID, got, rep.Summary, ra.Text), holdReasonLandRefused, "")
	}
	verdict, err := s.checkVerifiedContent(ctx, rs, cur, rep)
	if err != nil {
		return nil, err
	}
	switch verdict {
	case checkVerdictFailed:
		return hold(checksFailedQuestion(cur.ExternalRunID, cur.VerifiedRef), holdReasonChecksFailed, StopKindChecksFailed)
	case checkVerdictNotStarted:
		held, err := s.holdContractReviewWith(ctx, rep, checksNotStartedQuestion(cur.ExternalRunID, cur.VerifiedRef), holdReasonChecksNotStarted,
			HoldOptionsInput{Options: checksNotStartedOptions()}, nil)
		rep.Held = held
		return rep, err
	case checkVerdictWait:
		return rep, nil
	}
	return s.sendLand(ctx, in, cur, connector, binding, planVersion, cycleID, rep)
}

// movedOutcome は settleMovedContent が、中身が動いたことをどう記録したか。
type movedOutcome int

const (
	// movedRecheck は、検証した中身を消した（関係のない変更あり・判定できない。次の J5 が検証し直す）。
	movedRecheck movedOutcome = iota
	// movedMergeIn は、取り込みだけとして検証した中身を改めた（検証し直さない）。
	movedMergeIn
	// movedConflictFix は、コンフリクトの解消ありとして、いまの中身を確かめ待ちの中身に記録した（検証した中身は残す）。
	movedConflictFix
)

// settleMovedContent は、レビュー待ちの中身 got が検証した中身と違うとき、上流の比較の口で見分けて記録する。取り込みのほかにコミットが
// 足されていればコンフリクトの解消の道に入らない（委譲先の申告は使わない）。
//   - 取り込みだけ: 検証した中身を got に改め（land_ref を消し、land_delivered を偽にする。確かめ待ちの中身も消す）、movedMergeIn を返す
//     （検証し直さない。J5 の対象選びが、同じ周の後の段で中身の識別と検証した中身の違いを見つけないよう、チェックを待つ間も、その場で改める）。
//   - コンフリクトの解消あり: 検証した中身は消さず、got を確かめ待ちの中身に記録し（あれば改める）、land_ref を消し、land_delivered を偽にする。
//     タスクは検証中のまま。movedConflictFix を返す（resume は呼ばない。確かめは J5 が行う）。
//   - 関係のない変更あり・判定できない: 検証した中身と確かめ待ちの中身の両方を消す（land_ref も消し、land_delivered を偽にする）。
//     タスクは検証中のままで、次の J5 が検証し直す。
//
// 確かめ待ちの中身がある間にさらに動いたときも、常に検証した中身からの変わり方で判定し直す。取り込み元のブランチは成果物の宛先（統合先）。
func (s *Store) settleMovedContent(ctx context.Context, rs *contractReleaseSource, cur *contractRunRow, rep *ContractRunReport, got string) (movedOutcome, error) {
	repo, err := s.taskRemoteRepo(ctx, cur.TaskID, rs.Decl)
	if err != nil {
		return movedRecheck, err
	}
	dest, err := s.challengeIntegrationRef(ctx, cur.ChallengeID)
	if err != nil {
		return movedRecheck, err
	}
	if branches, _ := integrationArtifactRefs(rep.Artifacts); dest == "" && len(branches) == 1 {
		dest = branches[0]
	}
	move := contentMoveUndeterminable
	if repo != "" && dest != "" && rs.Compare != nil {
		move = classifyContentMove(ClassifyHeadChange(context.WithoutCancel(ctx), rs.Compare, repo, dest, cur.VerifiedRef, got))
	}
	if move == contentMoveConflictFix && cur.FixPendingRef == got && cur.LandRef == "" && !cur.LandDelivered {
		return movedConflictFix, nil // 確かめ待ちの中身がいまの中身と同じ。列は変えない（無駄な書き込みをしない）
	}
	outcome := movedRecheck
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		outcome = movedRecheck
		var q string
		var args []any
		switch move {
		case contentMoveMergeInOnly:
			q, args = `UPDATE contract_run SET verified_ref = ?, fix_pending_ref = NULL, land_ref = NULL, land_delivered = 0 WHERE id = ? AND verified_ref = ?`, []any{got, cur.ID, cur.VerifiedRef}
		case contentMoveConflictFix:
			q, args = `UPDATE contract_run SET fix_pending_ref = ?, land_ref = NULL, land_delivered = 0 WHERE id = ? AND verified_ref = ?`, []any{got, cur.ID, cur.VerifiedRef}
		default:
			q, args = `UPDATE contract_run SET verified_ref = NULL, fix_pending_ref = NULL, land_ref = NULL, land_delivered = 0 WHERE id = ? AND verified_ref = ?`, []any{cur.ID, cur.VerifiedRef}
		}
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			return err // 別の書き込みが先に変えていたら、この読みでは進めない（検証し直しの扱いのまま）
		}
		switch move {
		case contentMoveMergeInOnly:
			outcome = movedMergeIn
		case contentMoveConflictFix:
			outcome = movedConflictFix
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return movedRecheck, err
	}
	return outcome, nil
}

// checkVerdict は検証した中身のチェックの確かめの結果。
type checkVerdict int

const (
	checkVerdictPass checkVerdict = iota
	checkVerdictFailed
	// checkVerdictWait は、終わっていないチェックがある・確かめられない（何も返さず待つ）。
	checkVerdictWait
	// checkVerdictNotStarted は、取り込みだけで動いた中身のチェックが 0 件のまま、待つ時間の上限を超えた（保留にする）。
	checkVerdictNotStarted
)

// checkVerifiedContent は検証した中身（cur.VerifiedRef）のチェックを、上流の口で確かめる。統合先へ入れる作業は、作業ごとには CI の終わりを
// 待たない（main へ入れる前に 1 回だけ待つ。docs/features/ci-wait-once-before-main.md）。
//   - 失敗がある: checkVerdictFailed（未完了が一緒でも止める）。
//   - 未完了がある: 待たずに進む。ただし GitHub の保護の規則が止めている間（成果物の PR の mergeable_state が blocked・unknown）は待つ
//     （進めても委譲先が断り、失敗の保留になるだけのため）。PR を読めなければ待つ（次の状態の確認でやり直す）。取り込みだけで動いた中身で、
//     取り込む前の中身に失敗があるときも、新しい中身のチェックが終わるまで待つ（earlierContentVerdictWhilePending）。
//   - 0 件: 取り込みだけで動いた後の中身なら、取り込む前の中身（earlierContentVerdict）を根拠にする。
//   - すべて通った: 進む。
func (s *Store) checkVerifiedContent(ctx context.Context, rs *contractReleaseSource, cur *contractRunRow, rep *ContractRunReport) (checkVerdict, error) {
	cs, ok := rs.Checks.(UpstreamCommitChecksSource)
	if !ok {
		return checkVerdictWait, nil
	}
	repo, err := s.taskRemoteRepo(ctx, cur.TaskID, rs.Decl)
	if err != nil || repo == "" {
		return checkVerdictWait, err
	}
	checks, err := cs.GetCommitChecks(context.WithoutCancel(ctx), repo, cur.VerifiedRef)
	if err != nil {
		return checkVerdictWait, nil // 読めなかった。次の状態の確認でやり直す
	}
	switch classifyHeadChecks(checks) {
	case headChecksFailed:
		return checkVerdictFailed, nil
	case headChecksPending:
		if landHeldByProtection(context.WithoutCancel(ctx), rs.Checks, rep.Artifacts, cur.VerifiedRef) {
			return checkVerdictWait, nil
		}
		// 取り込みだけで動いた中身なら、取り込む前の中身に失敗があるときは進めない（その中身が失敗したのに、新しい中身のチェックが未完了だからと
		// 入れない）。取り込む前の中身が未完了か読めないときは、統合先は未完了の終わりを待たない（AC-7c171510）ので進める。
		return s.earlierContentVerdictWhilePending(ctx, rs, cur, repo)
	case headChecksNone:
		return s.earlierContentVerdict(ctx, rs, cur, repo)
	}
	return checkVerdictPass, nil
}

// landHeldByProtection は、統合先へ入れる PR（成果物のうち、head が head のもの。無ければすべての PR）の GitHub の保護の規則が、未完了の
// チェックの終わりを求めて止めているとみなせるか（holdsMergeForChecks）。未完了のチェックがあるときにだけ呼ぶ。読めなければ真（待つ）。
// 成果物に PR が無ければ偽（進む）。
func landHeldByProtection(ctx context.Context, src UpstreamCheckSource, arts []ContractArtifact, head string) bool {
	var urls []string
	for _, a := range arts {
		if a.Kind == string(artifactKindPR) {
			urls = append(urls, a.Ref)
		}
	}
	var held []bool
	for _, u := range urls {
		repo, n, ok := parsePullRequestURL(u)
		if !ok {
			return true
		}
		pr, err := src.GetPullRequestChecks(ctx, repo, n)
		if err != nil {
			return true
		}
		if pr.HeadSHA != head {
			continue
		}
		held = append(held, holdsMergeForChecks(pr.MergeableState))
	}
	for _, h := range held {
		if h {
			return true
		}
	}
	return false
}

// earlierContentVerdict は、検証した中身（cur.VerifiedRef）のチェックが 0 件のときの扱いを決める。前の中身のうち、いまの中身まで
// 衝突の無い取り込みだけで動いたものを新しい順に見る（前の中身は、列を足さずに、このタスクの契約の読みが残した成果物の履歴から引く）。
//   - 取り込みだけで動いた前の中身が無い（検証し直した別の中身だけ・最初の中身）: 何も見ていないのは最初からなので進む。
//   - 前の中身のチェックが読めない・手段が無い: 待つ（10 分の待ちに入らない）。
//   - 失敗している: 始まりかけのチェックを待つ。待つ時間の上限（checksNotStartedLimit）を超えたら checkVerdictNotStarted（unstartedChecksVerdict）。
//   - すべて通っている: 進む。
//   - 未完了: 見終わったら待つ（10 分の待ちに入らない）。
//   - 0 件: さらに前の中身を見る。
func (s *Store) earlierContentVerdict(ctx context.Context, rs *contractReleaseSource, cur *contractRunRow, repo string) (checkVerdict, error) {
	return s.walkEarlierContents(ctx, rs, cur, repo, false)
}

// earlierContentVerdictWhilePending は、検証した中身のチェックが未完了のときの、取り込む前の中身の見方。取り込みだけで動いた前の中身を
// 新しい順に見て、失敗していれば待つ（新しい中身のチェックの結果を見てから決める。進めない）、通っていれば進む、未完了・読めない・
// 手段が無いときは、統合先は未完了の終わりを待たないので進む、0 件ならさらに前の中身を見る。見終わって決まらなければ進む。
func (s *Store) earlierContentVerdictWhilePending(ctx context.Context, rs *contractReleaseSource, cur *contractRunRow, repo string) (checkVerdict, error) {
	return s.walkEarlierContents(ctx, rs, cur, repo, true)
}

// walkEarlierContents は earlierContentVerdict（pendingNow が偽。新しい中身が 0 件）と earlierContentVerdictWhilePending（真。新しい中身が未完了）の本体。
func (s *Store) walkEarlierContents(ctx context.Context, rs *contractReleaseSource, cur *contractRunRow, repo string, pendingNow bool) (checkVerdict, error) {
	var earlier []string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT a.ref FROM run_artifact a JOIN run r ON r.id = a.run_id
			WHERE r.challenge_id = ? AND r.kind = 'contract' AND COALESCE(r.task_id, 0) = COALESCE(?, 0)
			AND a.kind = 'commit' AND COALESCE(a.role, '') = '' AND a.ref <> ?
			GROUP BY a.ref ORDER BY MAX(a.id) DESC`, cur.ChallengeID, cur.TaskID, cur.VerifiedRef)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var ref string
			if err := rows.Scan(&ref); err != nil {
				return err
			}
			earlier = append(earlier, ref)
		}
		return rows.Err()
	})
	if err = classifyReadWriteErr(err); err != nil {
		return checkVerdictWait, err
	}
	if rs.Compare == nil {
		return checkVerdictPass, nil
	}
	dest, err := s.challengeIntegrationRef(ctx, cur.ChallengeID)
	if err != nil || dest == "" {
		return checkVerdictPass, err
	}
	wctx := context.WithoutCancel(ctx)
	sawPending := false
	for _, p := range earlier {
		if classifyContentMove(ClassifyHeadChange(wctx, rs.Compare, repo, dest, p, cur.VerifiedRef)) != contentMoveMergeInOnly {
			continue // 取り込みだけで動いた前の中身ではない（検証し直した別の中身など）
		}
		// 入れ物は前の中身ごとに作る（1 つを使い回すと、最初に読んだ中身の結果が、ほかの中身の結果として返る。取り込みが 2 回続いたとき、
		// 直前の中身にチェックが無いと、その前の中身にあったチェックを見落とす）。
		st, _ := (&approvedHeadChecks{}).read(wctx, rs.Checks, repo, p)
		if pendingNow {
			switch st {
			case headChecksFailed:
				return checkVerdictWait, nil
			case headChecksPassed, headChecksPending, headChecksUnreadable, headChecksUnsupported:
				return checkVerdictPass, nil
			}
			continue
		}
		switch st {
		case headChecksUnreadable, headChecksUnsupported:
			return checkVerdictWait, nil
		case headChecksFailed:
			return s.unstartedChecksVerdict(ctx, cur)
		case headChecksPassed:
			return checkVerdictPass, nil
		case headChecksPending:
			sawPending = true
		}
	}
	if sawPending {
		return checkVerdictWait, nil
	}
	return checkVerdictPass, nil
}

// unstartedChecksVerdict は、検証した中身（cur.VerifiedRef）のチェックが 0 件で、前の中身にはチェックがあったときの扱いを決める
// （flywheel#1915。手動の起動でしか CI が走らないリポジトリでは、取り込みで動いた先頭のチェックは、誰かが起動するまで始まらない）。
//   - この中身を読んだ後に立った、チェックが始まらない保留（理由 checks_not_started）へ「チェック無しで進める」と答えてあれば、通す。
//   - 待ち始め（この中身を初めて読んだ時刻と、その保留への最後の回答の時刻の遅い方）から checksNotStartedLimit を超えていれば、
//     checkVerdictNotStarted（保留にする）。超えていなければ待つ。
//
// 列は足さない。この中身を初めて読んだ時刻は、契約の読みが残した成果物の記録（run_artifact.verified_at）から、回答は保留の記録から引く。
// 初めて読んだ時刻が引けないときは、待つ（保留にしない）。
func (s *Store) unstartedChecksVerdict(ctx context.Context, cur *contractRunRow) (checkVerdict, error) {
	var seen, raised, answered, option sql.NullString
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT MIN(a.verified_at) FROM run_artifact a JOIN run r ON r.id = a.run_id
			WHERE r.challenge_id = ? AND r.kind = 'contract' AND COALESCE(r.task_id, 0) = COALESCE(?, 0)
			AND a.kind = 'commit' AND COALESCE(a.role, '') = '' AND a.ref = ?`, cur.ChallengeID, cur.TaskID, cur.VerifiedRef).Scan(&seen); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT raised_at, answered_at, answer_option FROM hold
			WHERE challenge_id = ? AND COALESCE(task_id, 0) = COALESCE(?, 0) AND reason = ? AND answered_at IS NOT NULL
			ORDER BY id DESC LIMIT 1`, cur.ChallengeID, cur.TaskID, string(holdReasonChecksNotStarted)).Scan(&raised, &answered, &option)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return checkVerdictWait, err
	}
	since, err := parseTimestamp(seen.String)
	if !seen.Valid || err != nil {
		return checkVerdictWait, nil
	}
	// 前の中身のときの保留への回答は、この中身には使わない（保留が立ったのが、この中身を初めて読むより前）。
	if raisedAt, rerr := parseTimestamp(raised.String); raised.Valid && rerr == nil && !raisedAt.Before(since) {
		if option.String == checksNotStartedOptionProceed {
			return checkVerdictPass, nil
		}
		if answeredAt, aerr := parseTimestamp(answered.String); aerr == nil && answeredAt.After(since) {
			since = answeredAt
		}
	}
	if s.currentTime().Sub(since) >= checksNotStartedLimit {
		return checkVerdictNotStarted, nil
	}
	return checkVerdictWait, nil
}

// sendLand は「入れてよい」を commands.resume で返す。呼ぶ前に通す中身（land_ref）を書き、届いた記録（land_delivered）は resume が
// 成功してから真にする。resume が失敗したときは、保留にせず、次の機会に同じ「入れてよい」を返し直す。
func (s *Store) sendLand(ctx context.Context, in ContractPollInput, cur *contractRunRow, connector *Connector, binding *sourceBinding, planVersion, cycleID *int64, rep *ContractRunReport) (*ContractRunReport, error) {
	command, err := s.contractCommandArgs(connector, contractCmdResume, contractFill{
		ChallengeID: rep.ChallengeID, Source: binding, EmptySource: startTakesTaskFile(connector), RunID: cur.ExternalRunID,
		Answer: contractAnswer{Choice: contractChoiceLand}, ApprovedRef: cur.VerifiedRef,
	})
	if err != nil {
		return nil, err
	}
	// 読んだ後で課題が保留になった・検証した中身が変わったときは、返さない。
	ready := false
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE contract_run SET verified_ref = ?, land_ref = ?, land_delivered = 0 WHERE id = ? AND verified_ref = ?
			AND EXISTS (SELECT 1 FROM challenge c WHERE c.id = contract_run.challenge_id AND `+taskMayProceedSQL("c", "contract_run.task_id")+`)`, cur.VerifiedRef, cur.VerifiedRef, cur.ID, cur.VerifiedRef)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		ready = n == 1
		return err
	}); classifyReadWriteErr(err) != nil {
		return nil, classifyReadWriteErr(err)
	}
	if !ready {
		return rep, nil
	}
	cur.LandRef = cur.VerifiedRef
	rrep, err := s.runExistingContractCommand(ctx, in.Client, in.AgentDecl, existingContractWorkDir(cur, in.WorkDir), cur, "resume", command, planVersion, cycleID, "")
	if err != nil {
		return nil, err
	}
	if rrep.Result != RunResultSucceeded {
		return rrep, nil // 届いたか分からない。届いた記録は付けず、次の機会に返し直す
	}
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET land_delivered = 1 WHERE id = ? AND land_ref = ?`, cur.ID, cur.VerifiedRef)
		return err
	}); classifyReadWriteErr(err) != nil {
		return nil, classifyReadWriteErr(err)
	}
	// 「入れてよい」を受け付けた委譲先は、終わるまで running を返す。すぐ終わって succeeded が返ったときだけ、読んだときと同じに扱う
	// （waiting が返っても、その周では判定しない。同じ中身のレビュー待ちが次の周に戻れば、そこで land_refused になる）。
	if rrep.State == ContractStateSucceeded {
		if err := s.afterContractRead(ctx, rrep, connector, in.releaseSource()); err != nil {
			return nil, err
		}
	}
	return rrep, nil
}

// landedContent は、統合先へ入った中身の確かめの結果。
type landedContent int

const (
	// landedUnreadable は、上流から読めなかった（何も書かず、次の状態の確認でやり直す）。
	landedUnreadable landedContent = iota
	landedNotIn
	landedSameContent
	landedOtherContent
)

// landedContent は arts の pr のうち、branch（統合先）へマージ済みの PR を上流から読み、入っているか・入った中身（PR の head）が
// landRef と同じかを返す。
func (rs *contractReleaseSource) landedContent(ctx context.Context, arts []ContractArtifact, branch, landRef string) landedContent {
	if rs == nil || rs.Reconcile == nil || rs.Checks == nil || branch == "" {
		return landedUnreadable
	}
	for _, a := range arts {
		pr, ok, err := rs.lookupArtifactPR(ctx, a)
		if err != nil {
			return landedUnreadable
		}
		if !ok || pr.State != string(artifactStateMerged) || pr.Base != branch {
			continue
		}
		repo, number, parsed := parseReleasePullRequestRef(pr.URL)
		if !parsed {
			return landedUnreadable
		}
		full, err := rs.Checks.GetPullRequestChecks(ctx, repo, number)
		if err != nil || full.HeadSHA == "" {
			return landedUnreadable
		}
		if full.HeadSHA == landRef {
			return landedSameContent
		}
		return landedOtherContent
	}
	return landedNotIn
}

// finishIntegrationLanding は、「入れてよい」を返し済みのタスクの実行（land_ref がある）の succeeded を読んだとき、成果物を上流から読んで確かめる。
// 入っていて同じ中身ならタスクを済みにし、契約の実行を終わった記録にし、統合先の中身の識別を成果物の記録に残す（課題の状態は変えない）。
// 入っていなければ delegate_ended、中身が違えば merged_unverified で保留にする（タスクは済みにしない。保留にできたら契約の実行を終わった記録にする）。
// 上流から読めなければ、成果物の記録は書かず、読めなかった回りを数える（noteLandUnreadable）。
func (s *Store) finishIntegrationLanding(ctx context.Context, rep *ContractRunReport, rs *contractReleaseSource, cid int64, landRef, recorded string) error {
	scope, err := s.loadReviewIntakeScope(ctx, cid, rep.ExternalRunID)
	if err != nil {
		return err
	}
	if scope.TaskID == nil || scope.TaskStatus == TaskStatusCancelled {
		return s.closeContractRunRow(ctx, cid, rep.ExternalRunID) // 取りやめのタスクの実行の終わりでは保留にしない
	}
	// 記録済みの状態が終わりのとき、読み直した status は成果物を持たないことがある。取り込み済みの成果物で補う
	// （空の一覧で「入っていない」と判定しない）。
	arts, err := s.landingArtifacts(ctx, rep, cid)
	if err != nil {
		return err
	}
	if recorded == "" {
		if branches, _ := integrationArtifactRefs(arts); len(branches) == 1 {
			recorded = branches[0]
		}
	}
	landed := rs.landedContent(context.WithoutCancel(ctx), arts, recorded, landRef)
	if landed == landedUnreadable {
		return s.noteLandUnreadable(ctx, rep, rs, cid)
	}
	if err := s.resetUnreadableRounds(ctx, cid, rep.ExternalRunID); err != nil {
		return err
	}
	switch landed {
	case landedSameContent:
		return s.completeIntegrationLanding(ctx, rep, cid, scope)
	case landedNotIn:
		if rep.State != ContractStateSucceeded {
			return s.stopLandingNotLanded(ctx, rep, cid)
		}
		return s.holdLandedEnd(ctx, rep, cid, landedEndedQuestion(rep.ExternalRunID, landRef, false), holdReasonDelegateEnded, HoldOptionsInput{})
	}
	if rep.State != ContractStateSucceeded {
		return s.holdLandedEnd(ctx, rep, cid, landedStoppedQuestion(rep.ExternalRunID, rep.State, landRef), holdReasonMergedUnverified, HoldOptionsInput{})
	}
	return s.holdLandedEnd(ctx, rep, cid, landedEndedQuestion(rep.ExternalRunID, landRef, true), holdReasonMergedUnverified, HoldOptionsInput{})
}

// stopLandingNotLanded は、「入れてよい」を返し済みの実行が失敗・取り消しで終わり、成果物が統合先へ入っていないとき、いまの失敗の扱い
// （検証した中身と通す中身を無効にし、検証中のタスクを進行中へ戻し、契約の実行を終わった記録にして、課題が進行中なら保留にする）を
// 1 つの書き込みで行う。課題が保留中なら、何も書かず行を開けたまま残す（回答の後の状態の確認が同じ終わりを読み直す）。
func (s *Store) stopLandingNotLanded(ctx context.Context, rep *ContractRunReport, cid int64) error {
	runInt, ok := parseRunID(rep.RunID)
	if !ok {
		return nil
	}
	// end は、通す中身を無効にし、検証中のタスクを進行中へ戻し、契約の実行を終わった記録にする。保留を立てるときは、保留を立てる前に
	// 同じトランザクションで行い（失敗の保留の場所と選択肢は、タスクに終わっていない契約の実行が無いときに足す）、終わりの時刻を
	// これから立てる保留の時刻（tc.nowStr）にする（保留の時刻が終わりの時刻より前になると、保留にし損ねた停止の掃引が、
	// 保留を立てた後の回答の後に、二重の保留を立てる）。
	end := func(ctx context.Context, tx *sql.Tx, endedAt string) error {
		if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET verified_ref = NULL, land_ref = NULL, land_delivered = 0
			WHERE challenge_id = ? AND external_run_id = ?`, cid, rep.ExternalRunID); err != nil {
			return err
		}
		if err := s.reopenVerifyingTaskOfStoppedRun(ctx, tx, contractCall{ChallengeIDInt: cid, RunIDInt: runInt}, rep.ExternalRunID); err != nil {
			return err
		}
		if endedAt == "" {
			return s.endRunAtHold(ctx, tx, cid, rep.ExternalRunID, false)
		}
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET ended_at = ?, fix_pending_ref = NULL, fix_verified_ref = NULL, fix_rejected_ref = NULL
			WHERE challenge_id = ? AND external_run_id = ? AND ended_at IS NULL`, endedAt, cid, rep.ExternalRunID)
		return err
	}
	held, err := s.holdContractReviewWithOptionsReason(ctx, rep, contractStopQuestion(rep.State, rep.ExternalRunID, rep.Summary), holdReasonContractStopped, HoldOptionsInput{},
		func(ctx context.Context, tc *transitionCtx) error { return end(ctx, tc.tx, tc.nowStr) }, nil)
	rep.Held = held
	if err != nil || held {
		return err
	}
	if awaiting, err := s.challengeStatusIs(ctx, cid, StatusAwaitingHuman); err != nil || awaiting {
		return err
	}
	// 保留を立てられない課題（取り下げなど）は、読み直しても同じなので、保留なしで終わった記録にする。
	return classifyReadWriteErr(s.db.Write(context.WithoutCancel(ctx), func(tx *sql.Tx) error { return end(context.WithoutCancel(ctx), tx, "") }))
}

// landingArtifacts は、終わりの確かめに使う成果物。読んだ status の成果物に PR があればそれを使い、無ければ、この契約の実行を始めた
// 後の、同じタスクの契約の読みが取り込み済みの成果物（pr・branch・commit）を引く。
func (s *Store) landingArtifacts(ctx context.Context, rep *ContractRunReport, cid int64) ([]ContractArtifact, error) {
	for _, a := range rep.Artifacts {
		if a.Kind == "pr" {
			return rep.Artifacts, nil
		}
	}
	arts := append([]ContractArtifact(nil), rep.Artifacts...)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT a.kind, a.ref, COALESCE(a.role, '') FROM run_artifact a JOIN run r ON r.id = a.run_id
			JOIN contract_run k ON k.challenge_id = r.challenge_id AND COALESCE(k.task_id, 0) = COALESCE(r.task_id, 0)
			WHERE k.challenge_id = ? AND k.external_run_id = ? AND r.kind = 'contract' AND r.id >= k.start_run_id
			AND a.kind IN ('pr', 'branch', 'commit') GROUP BY a.kind, a.ref, COALESCE(a.role, '') ORDER BY MIN(a.id)`, cid, rep.ExternalRunID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var a ContractArtifact
			if err := rows.Scan(&a.Kind, &a.Ref, &a.Role); err != nil {
				return err
			}
			// 読んだ status の成果物が、記録から作った読み（取り込み済みの成果物）をすでに持つとき、同じものを足さない
			// （足すと、統合先の識別が二重に数えられ、統合先へ入ったかを読めない）。
			if !containsArtifact(arts, a) {
				arts = append(arts, a)
			}
		}
		return rows.Err()
	})
	return arts, classifyReadWriteErr(err)
}

func containsArtifact(arts []ContractArtifact, a ContractArtifact) bool {
	for _, x := range arts {
		if x.Kind == a.Kind && x.Ref == a.Ref && x.Role == a.Role {
			return true
		}
	}
	return false
}

// holdLandedEnd は保留を立て（止まり方は opts で呼び出し元が渡す。「入れてよい」を返した後の終わりは渡さない）、契約の実行を終わった記録にする（同じトランザクション。終わりの記録だけが残らず、開いたまま課題が保留になることが無い）。
func (s *Store) holdLandedEnd(ctx context.Context, rep *ContractRunReport, cid int64, question string, reason holdReason, opts HoldOptionsInput) error {
	held, err := s.holdContractReviewWith(ctx, rep, question, reason, opts, func(ctx context.Context, tx *sql.Tx) error {
		return s.endRunAtHold(ctx, tx, cid, rep.ExternalRunID, true)
	})
	rep.Held = held
	return err
}

// endRunAtHold は契約の実行を終わった記録にする。withHold が真なら、同じトランザクションで立てた課題の最後の保留の時刻
// （それより遅くならない）を終わりの時刻にする。最後の保留は、この実行のタスクを止める保留か、課題を止める保留から選ぶ
// （ほかのタスクを止める保留が開いていても、それを終わりの時刻に使わない）。
func (s *Store) endRunAtHold(ctx context.Context, tx *sql.Tx, cid int64, externalRunID string, withHold bool) error {
	now := formatTimestamp(s.currentTime())
	if withHold {
		var raised sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT raised_at FROM hold WHERE challenge_id = ?
			AND (COALESCE(scope, '') <> 'task' OR task_id = (SELECT task_id FROM contract_run WHERE challenge_id = ? AND external_run_id = ?))
			ORDER BY id DESC LIMIT 1`, cid, cid, externalRunID).Scan(&raised); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if raised.Valid && raised.String < now {
			now = raised.String
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE contract_run SET ended_at = ?, fix_pending_ref = NULL, fix_verified_ref = NULL, fix_rejected_ref = NULL WHERE challenge_id = ? AND external_run_id = ? AND ended_at IS NULL`, now, cid, externalRunID)
	return err
}

// closeContractRunRow は課題 cid の契約の実行 externalRunID を、終わった記録にする。
func (s *Store) closeContractRunRow(ctx context.Context, cid int64, externalRunID string) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET ended_at = ?, fix_pending_ref = NULL, fix_verified_ref = NULL, fix_rejected_ref = NULL WHERE challenge_id = ? AND external_run_id = ? AND ended_at IS NULL`,
			formatTimestamp(s.currentTime()), cid, externalRunID)
		return err
	})
	return classifyReadWriteErr(err)
}

// completeIntegrationLanding はタスクを済みにし、契約の実行を終わった記録にし、出力の統合先の中身の識別（役割が統合先の commit）を、
// この読みの run の成果物に残す（同じトランザクション）。
func (s *Store) completeIntegrationLanding(ctx context.Context, rep *ContractRunReport, cid int64, scope reviewIntakeScope) error {
	runInt, ok := parseRunID(rep.RunID)
	if !ok {
		return nil
	}
	actor, err := s.resolveActor()
	if err != nil {
		return err
	}
	wctx := context.WithoutCancel(ctx)
	return s.mutateAsRun(wctx, actor, ChannelInvoker, VerificationNone, &runInt, func(tx *sql.Tx, rec *activityRecorder) error {
		ctx := wctx
		res, err := tx.ExecContext(ctx, `UPDATE contract_run SET ended_at = ?, fix_pending_ref = NULL, fix_verified_ref = NULL, fix_rejected_ref = NULL WHERE challenge_id = ? AND external_run_id = ? AND ended_at IS NULL`,
			formatTimestamp(s.currentTime()), cid, rep.ExternalRunID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil // 別の周が先に終えた
		}
		if _, err := setTaskStatus(ctx, tx, rec, *scope.TaskID, TaskStatusDone); err != nil {
			return err
		}
		verifiedAt := s.currentTime()
		for _, a := range rep.Artifacts {
			if a.Kind != "commit" || a.Role != contractRoleIntegration {
				continue
			}
			var have int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run_artifact WHERE run_id = ? AND kind = 'commit' AND ref = ? AND role = ?`,
				runInt, a.Ref, a.Role).Scan(&have); err != nil {
				return err
			}
			if have > 0 {
				continue
			}
			if _, err := insertRunArtifact(ctx, tx, runInt, insertRunArtifactInput{Kind: artifactKindCommit, Ref: a.Ref, Role: a.Role, VerifiedAt: &verifiedAt}); err != nil {
				return err
			}
		}
		return nil
	})
}

// resumeIntegrationTaskAfterAnswer は、統合先へ入れる間の保留（checks_failed・checks_not_started・land_refused・delegate_ended・merged_unverified。
// どれもタスクに結び付く）への回答で課題が進行中へ戻るとき、そのタスクの、終わっていない契約の実行の通す中身（land_ref）を消し、
// 届いた記録（land_delivered）を偽にする（検証した中身は残す。次の状態の確認が、決まりどおりに進め直す）。ほかのタスクの実行と、
// 反映の依頼の記録は変えない。delegate_ended・merged_unverified では、タスクの契約の実行がもう終わっているなら、タスクを進行中へ戻す
// （次の委譲の段が委譲し直す）。
func resumeIntegrationTaskAfterAnswer(ctx context.Context, tc *transitionCtx, reason holdReason, taskID int64) error {
	switch reason {
	case holdReasonChecksFailed, holdReasonChecksNotStarted, holdReasonLandRefused, holdReasonDelegateEnded, holdReasonMergedUnverified:
	default:
		return nil
	}
	if _, err := tc.tx.ExecContext(ctx, `UPDATE contract_run SET land_ref = NULL, land_delivered = 0
		WHERE challenge_id = ? AND task_id = ? AND kind = 'task' AND ended_at IS NULL AND state NOT IN ('failed', 'cancelled')`, tc.id, taskID); err != nil {
		return err
	}
	if reason != holdReasonDelegateEnded && reason != holdReasonMergedUnverified {
		return nil
	}
	var open int
	if err := tc.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = 'task' AND ended_at IS NULL`,
		tc.id, taskID).Scan(&open); err != nil || open > 0 {
		return err
	}
	var st string
	if err := tc.tx.QueryRowContext(ctx, `SELECT status FROM task WHERE id = ?`, taskID).Scan(&st); err != nil {
		return err
	}
	if TaskStatus(st) == TaskStatusDone || TaskStatus(st) == TaskStatusCancelled {
		return nil
	}
	_, err := setTaskStatus(ctx, tc.tx, tc.rec, taskID, TaskStatusInProgress)
	return err
}

// upstreamUnreadableLimit は、「入れてよい」を返した実行について、上流を読めない回りが続いたら止める回数。
const upstreamUnreadableLimit = 3

// resetUnreadableRounds は、上流を読めた回りで、読めなかった回りの数えを 0 に戻す（0 のときは何も書かない）。
func (s *Store) resetUnreadableRounds(ctx context.Context, cid int64, externalRunID string) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET upstream_unreadable_rounds = 0
			WHERE challenge_id = ? AND external_run_id = ? AND upstream_unreadable_rounds <> 0`, cid, externalRunID)
		return err
	})
	return classifyReadWriteErr(err)
}

// noteLandUnreadable は、「入れてよい」を返した実行の、上流を読めなかった回りを数える。3 回続いたら、止まり方 upstream_unreadable の保留
// （宣言の supervisor が真ならスーパーバイザー待ち）を、数えの書き込みと同じ書き込みで立てる。実行は取り消さず、契約の実行の行も終わりにしない
// （次の状態の確認が読み直す）。保留ができたら数えを 0 に戻す（保留への回答の後の回りをすぐ上限にしないため）。
// 課題が進行中でないとき（保留中など）は、数えない。
func (s *Store) noteLandUnreadable(ctx context.Context, rep *ContractRunReport, rs *contractReleaseSource, cid int64) error {
	bump := func(tx *sql.Tx) (int, error) {
		if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET upstream_unreadable_rounds = upstream_unreadable_rounds + 1
			WHERE challenge_id = ? AND external_run_id = ?`, cid, rep.ExternalRunID); err != nil {
			return 0, err
		}
		var n int
		err := tx.QueryRowContext(ctx, `SELECT upstream_unreadable_rounds FROM contract_run WHERE challenge_id = ? AND external_run_id = ?`, cid, rep.ExternalRunID).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return n, err
	}
	// 課題が進行中でない間（保留中など）の回りは数えない（保留への回答の後の最初の回りで、すぐ上限にならないため）。
	runTask, err := s.contractRunTaskIDFor(ctx, cid, rep.ExternalRunID)
	if err != nil {
		return err
	}
	if may, err := s.taskMayProceedFor(ctx, cid, runTask); err != nil || !may {
		return err
	}
	var rounds int
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT upstream_unreadable_rounds FROM contract_run WHERE challenge_id = ? AND external_run_id = ?`, cid, rep.ExternalRunID).Scan(&rounds)
	}); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return classifyReadWriteErr(err)
	}
	if rounds+1 < upstreamUnreadableLimit {
		return classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error { _, err := bump(tx); return err }))
	}
	question := fmt.Sprintf("統合先へ入れてよいと返した実行 %s について、上流を読めないラウンドが %d 回続いた。統合先へ入ったかを確かめられていない（実行は取り消していない）。",
		rep.ExternalRunID, upstreamUnreadableLimit)
	held, err := s.holdContractReviewWithOptions(ctx, rep, question, HoldOptionsInput{StopKind: StopKindUpstreamUnreadable, SupervisorEnabled: rs != nil && rs.Supervisor},
		func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE contract_run SET upstream_unreadable_rounds = 0 WHERE challenge_id = ? AND external_run_id = ?`, cid, rep.ExternalRunID)
			return err
		})
	if err != nil {
		return err
	}
	rep.Held = held
	return nil
}
