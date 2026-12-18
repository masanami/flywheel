package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// このファイルは、委譲の失敗の後の扱いを持つ: 前の実行が残した作業の引き継ぎ、失敗の保留の選択肢とその効き目、
// 引き取ったタスクを成果物（PR）つきで済みにする操作。

// 失敗の保留の選択肢の識別。
const (
	failureOptionRedelegate = "redelegate"
	failureOptionReplan     = "replan"
	failureOptionTakeover   = "takeover"
	failureOptionStop       = "stop"
)

// contractRoleWorkTree は、契約の出力の成果物（種類 other）のうち、残っている作業ツリーのパスを表す役割。
const contractRoleWorkTree = "worktree"

// previousWork は、タスクの直前の失敗した契約の実行が残した作業。
type previousWork struct {
	// RunID・State はタスクの最後の契約の実行。
	RunID, State string
	// Branch・WorkTree は、続けて失敗した実行のうち、ブランチを残した最後のものの値（分からなければ空）。
	Branch, WorkTree string
}

// loadPreviousWork はタスクの最後の契約の実行が failed・cancelled のとき、残った作業を読む（そうでなければ nil）。
// ブランチは、成功した実行より後の、続けて失敗した実行をさかのぼって引く（作業ツリーの用意より前で失敗した実行は残さない）。
func loadPreviousWork(ctx context.Context, tx *sql.Tx, cid, taskID int64) (*previousWork, error) {
	rows, err := tx.QueryContext(ctx, `SELECT external_run_id, state, COALESCE(left_branch, ''), COALESCE(left_work_tree, '')
		FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = ? ORDER BY id DESC`, cid, taskID, contractRunKindTask)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out *previousWork
	for rows.Next() {
		var id, state, branch, tree string
		if err := rows.Scan(&id, &state, &branch, &tree); err != nil {
			return nil, err
		}
		if ContractState(state) != ContractStateFailed && ContractState(state) != ContractStateCancelled {
			break
		}
		if out == nil {
			out = &previousWork{RunID: id, State: state}
		}
		if branch != "" {
			out.Branch, out.WorkTree = branch, tree
			break
		}
	}
	return out, rows.Err()
}

// leftDescription は残った作業の場所の文（ブランチが分からなければ空）。
func (p *previousWork) leftDescription() string {
	if p == nil || p.Branch == "" {
		return ""
	}
	s := fmt.Sprintf("ブランチ `%s`", p.Branch)
	if p.WorkTree != "" {
		s += fmt.Sprintf("・作業ツリー `%s`", p.WorkTree)
	}
	return s
}

// recordLeftWork は、failed・cancelled を返した契約の実行が残したブランチと作業ツリーを記録する。
func recordLeftWork(ctx context.Context, tx *sql.Tx, cid int64, st *ContractStatus) error {
	if st.State != ContractStateFailed && st.State != ContractStateCancelled {
		return nil
	}
	var branch, tree string
	for _, a := range st.Artifacts {
		switch {
		case a.Kind == "branch" && a.Role == "":
			branch = a.Ref
		case a.Kind == "other" && a.Role == contractRoleWorkTree:
			tree = a.Ref
		}
	}
	if branch == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE contract_run SET left_branch = ?, left_work_tree = ? WHERE challenge_id = ? AND external_run_id = ?`,
		branch, nullableTextColumn(tree), cid, st.RunID)
	return err
}

// withPreviousRunSection はタスクの文面 doc の後ろに、区画「前の実行と回答」を足す。前の失敗した実行も、
// 最後に成功した実行より後の失敗の保留への回答も無ければ doc のまま。
func withPreviousRunSection(ctx context.Context, tx *sql.Tx, doc string, cid, taskID int64) (string, error) {
	prev, err := loadPreviousWork(ctx, tx, cid, taskID)
	if err != nil {
		return "", err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, answer FROM hold WHERE challenge_id = ? AND task_id = ? AND reason = ? AND answer IS NOT NULL
		AND raised_at >= COALESCE((SELECT MAX(ended_at) FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = ? AND state = ?), '')
		ORDER BY id`, cid, taskID, string(holdReasonContractStopped), cid, taskID, contractRunKindTask, string(ContractStateSucceeded))
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var answers []string
	for rows.Next() {
		var id int64
		var answer string
		if err := rows.Scan(&id, &answer); err != nil {
			return "", err
		}
		answers = append(answers, fmt.Sprintf("### 失敗の問いへの回答（%s）\n\n%s\n", formatHoldID(id), answer))
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if prev == nil && len(answers) == 0 {
		return doc, nil
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(doc, "\n"))
	b.WriteString("\n\n## 前の実行と回答\n\n")
	if prev != nil {
		fmt.Fprintf(&b, "- 前の実行: %s（%s）\n", prev.RunID, prev.State)
		if left := prev.leftDescription(); left != "" {
			fmt.Fprintf(&b, "- 前の実行の作業が残っている: %s。コミット済みの変更と未コミットの直しを引き継いで進める（作り直したり、捨てたりしない）。\n", left)
		}
	}
	if len(answers) > 0 {
		b.WriteString("\n回答が上の文面の指示と食い違うときは、回答に従う。\n\n")
		b.WriteString(strings.Join(answers, "\n"))
	}
	return b.String(), nil
}

// failureHold は、失敗の保留（理由 contract_stopped）の問いと止まり方の指定に、残った作業の場所と選択肢を足す。
// 対象は、タスクの委譲の実行の失敗で、そのタスクに終わっていない契約の実行が無いとき。ほかは question・opts のまま。
func failureHold(ctx context.Context, tc *transitionCtx, runID, question string, opts HoldOptionsInput) (string, HoldOptionsInput, error) {
	n, ok := parseRunID(runID)
	if !ok || opts.ChallengeWide || len(opts.Options) > 0 || tc.taskID == nil {
		return question, opts, nil
	}
	var delegation bool
	if err := tc.tx.QueryRowContext(ctx, `SELECT reflect = 0 AND operation_id IS NULL AND budget_bucket <> 'spec' FROM run WHERE id = ?`, n).Scan(&delegation); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return question, opts, nil
		}
		return "", opts, err
	}
	task, err := loadTask(ctx, tc.tx, *tc.taskID)
	if err != nil {
		return "", opts, err
	}
	if !delegation || task.Status == TaskStatusDone || task.Status == TaskStatusCancelled {
		return question, opts, nil
	}
	open, err := taskHasOpenContractRun(ctx, tc.tx, tc.id, *tc.taskID)
	if err != nil || open {
		return question, opts, err
	}
	prev, err := loadPreviousWork(ctx, tc.tx, tc.id, *tc.taskID)
	if err != nil {
		return "", opts, err
	}
	if left := prev.leftDescription(); left != "" {
		question += fmt.Sprintf("\n前の実行の作業が残っている（消していない。未コミットの直しを含みうる）: %s。", left)
	}
	opts.Options = delegationStopOptions(task.ID, "同じタスクを委譲し直す。システムのフローは前の実行のブランチと作業ツリーを引き継ぎ、回答の文は次の実行のタスクの文面に入る")
	return question, opts, nil
}

// delegationStopOptions は、委譲の止まりの保留（失敗の保留と、連続失敗の上限の保留）の決まった選択肢。
// redelegate は「委譲し直す」の説明（委譲の形で、引き継ぐものが違う）。
func delegationStopOptions(taskID, redelegate string) []HoldOption {
	return []HoldOption{
		{ID: failureOptionRedelegate, Label: "委譲し直す", Description: redelegate + "。選択肢を選ばず文だけで答えても委譲し直す"},
		{ID: failureOptionReplan, Label: "計画を作り直す", Description: "回答を入れて計画を作り直し、計画の承認待ちへ戻る"},
		{ID: failureOptionTakeover, Label: "引き取る（委譲し直さない）", Description: fmt.Sprintf("手で仕上げた・仕上げる。このタスクを委譲の対象から外す。PR ができたら `flywheel task mark-done %s --pr <PR の URL>` で済みにする（完了の検証へ進む）", taskID)},
		{ID: failureOptionStop, Label: "やめる", Description: "このタスクを取りやめる（残った作業ツリーとブランチは消さない）"},
	}
}

// isDelegationStopHold は、保留 holdID が委譲の止まりの保留か（理由 contract_stopped、または止まり方 delegate_stopped。
// 連続失敗の上限の保留は理由を持たないので、止まり方で見る）。
func isDelegationStopHold(ctx context.Context, tx *sql.Tx, holdID int64) (bool, error) {
	var reason, kind sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT reason, stop_kind FROM hold WHERE id = ?`, holdID).Scan(&reason, &kind); err != nil {
		return false, err
	}
	return holdReason(reason.String) == holdReasonContractStopped || StopKind(kind.String) == StopKindDelegateStopped, nil
}

// keepDelegationStopOptions は、スーパーバイザーが上げる保留 holdID が「引き取る」を持つ委譲の止まりの保留なら、選択肢を
// 置き換えず、スーパーバイザーの案を推奨の文へ移す。案の見出しを選択肢にすると、core は意味を読めないので、「引き取る」という
// 案を選んでも委譲が再開する。
func keepDelegationStopOptions(ctx context.Context, tx *sql.Tx, holdID int64, e supervisorEscalation) (supervisorEscalation, error) {
	if !e.ReplaceOptions {
		return e, nil
	}
	stop, err := isDelegationStopHold(ctx, tx, holdID)
	if err != nil || !stop {
		return e, err
	}
	current, _, err := loadHoldOptionsOf(ctx, tx, holdID)
	if err != nil || !slices.ContainsFunc(current, func(o HoldOption) bool { return o.ID == failureOptionTakeover }) {
		return e, err
	}
	var b strings.Builder
	b.WriteString(e.Recommendation)
	b.WriteString("\nスーパーバイザーの案（選択肢にはしていない。採るときは、近い選択肢を選んで添え書きに書く）:")
	for _, o := range e.Options {
		b.WriteString("\n- " + o.Label)
		if o.Description != "" {
			b.WriteString(": " + o.Description)
		}
	}
	e.Recommendation, e.ReplaceOptions, e.Options = b.String(), false, nil
	return e, nil
}

// applyFailureAnswer は、失敗の保留で選んだ識別のうち、タスクを変えるもの（引き取る・やめる）を回答と同じ書き込みの中で行う。
// 委譲し直すは何も変えず（次の委譲が起動する）、計画を作り直すは回答の印 replan が行う。
func applyFailureAnswer(ctx context.Context, tc *transitionCtx, taskID int64, option string) error {
	switch option {
	case failureOptionTakeover:
		if _, err := tc.tx.ExecContext(ctx, `UPDATE task SET taken_over_at = ?, updated_at = ? WHERE id = ? AND status NOT IN (?, ?)`,
			tc.nowStr, tc.nowStr, taskID, string(TaskStatusDone), string(TaskStatusCancelled)); err != nil {
			return err
		}
		tc.after["taken_over_task"] = formatTaskID(taskID)
	case failureOptionStop:
		if _, err := setTaskStatus(ctx, tc.tx, tc.rec, taskID, TaskStatusCancelled); err != nil {
			return err
		}
		tc.after["cancelled_task"] = formatTaskID(taskID)
	}
	return nil
}

// ActivityActionTaskComplete は作業ログ（entity=task）の action。引き取ったタスクを成果物つきで済みにしたときに残す。
const ActivityActionTaskComplete = "task_complete"

// CompleteTakenOverTask は、引き取り中のタスク 1 つを、成果物の PR を記録して済みにする。課題の完了の検証は飛ばさない:
// 統合先を使う課題は、全部のタスクが済んだ後の上げる依頼と検証がいつもどおり進む。統合先を使わない課題は、未完のタスクが
// 残らなければ、タスクを（手の submit と同じく）検証中にして、同じ書き込みで課題を検証中へ進める（そのときは課題が進行中でなければならない。
// タスクは完了の検証が満たすと済みになり、満たさなければ進行中へ戻る）。
// 統合先を使う課題では、PR が課題の統合先（challenge.integration_ref）へマージ済みかを prs で上流から読んで確かめ、
// マージ済みでなければ済みにしない（統合先が記録されていない・まだマージされていない PR は ErrInvalidTransition、
// 宛先〔base〕が違う PR は ErrValidation、上流を読めなければ ErrUpstreamFetchFailed。どれも何も書かない）。
// 統合先を使わない課題では prs を使わない（nil でよい）。
// 引き取り中でないタスク・終わった課題は ErrInvalidTransition、PR の URL の形でない prURL は ErrValidation。
func (s *Store) CompleteTakenOverTask(ctx context.Context, ch Channel, id, prURL string, prs UpstreamBranchSource) (*Task, error) {
	tid, ok := parseTaskID(id)
	if !ok {
		return nil, ErrNotFound
	}
	prURL = strings.TrimSpace(prURL)
	if _, _, ok := parsePullRequestURL(prURL); !ok || strings.ContainsAny(prURL, " \r\n") {
		return nil, fmt.Errorf("%w: --pr must be a pull request URL (https://github.com/<owner>/<repo>/pull/<number>)", ErrValidation)
	}

	// check は対象を読み、済みにできるかを確かめて、同じ書き込みで課題を検証中へ進めるかを返す。
	check := func(ctx context.Context, tx *sql.Tx) (cid int64, submit bool, err error) {
		var status string
		var takenOver sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT challenge_id, status, taken_over_at FROM task WHERE id = ?`, tid).Scan(&cid, &status, &takenOver); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, false, ErrNotFound
			}
			return 0, false, err
		}
		if !takenOver.Valid || TaskStatus(status) == TaskStatusDone || TaskStatus(status) == TaskStatusCancelled {
			return 0, false, fmt.Errorf("%w: the task %s is not taken over", ErrInvalidTransition, id)
		}
		c, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return 0, false, err
		}
		if c.Status != StatusInProgress && c.Status != StatusAwaitingHuman {
			return 0, false, ErrInvalidTransition
		}
		integ, err := challengeUsesIntegration(ctx, tx, cid)
		if err != nil || (integ != nil && *integ) {
			return cid, false, err
		}
		var unfinished int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM task WHERE challenge_id = ? AND id <> ? AND status NOT IN (?, ?)`,
			cid, tid, string(TaskStatusDone), string(TaskStatusCancelled)).Scan(&unfinished); err != nil {
			return 0, false, err
		}
		if unfinished > 0 {
			return cid, false, nil
		}
		if c.Status != StatusInProgress {
			return 0, false, fmt.Errorf("%w: answer the open hold of %s first", ErrInvalidTransition, c.ID)
		}
		return cid, true, nil
	}
	// complete は成果物を記録してタスクを済みにする。成果物は、課題の最後の委譲の実行に残す（完了の検証が読む実行）。
	// 変化の無かった確認の印付きの行は、課題の詳細から束に隠れ、出力も空なので選ばない（開始の行は印が付かないので、必ず残る）。
	complete := func(ctx context.Context, tx *sql.Tx, rec *activityRecorder, cid int64, to TaskStatus) error {
		runID, err := loadTakenOverTaskCompletionRunID(ctx, tx, cid, tid, id)
		if err != nil {
			return err
		}
		if _, err := insertRunArtifact(ctx, tx, runID, insertRunArtifactInput{Kind: artifactKindPR, Ref: prURL}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE task SET taken_over_at = NULL WHERE id = ?`, tid); err != nil {
			return err
		}
		if _, err := setTaskStatus(ctx, tx, rec, tid, to); err != nil {
			return err
		}
		return rec.record("task", tid, ActivityActionTaskComplete, nil, map[string]any{"pr": prURL})
	}

	var cid int64
	var submit bool
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		cid, submit, err = check(ctx, tx)
		return err
	})); err != nil {
		return nil, err
	}
	if err := s.checkTakenOverPRLanded(ctx, cid, prURL, prs); err != nil {
		return nil, err
	}
	var err error
	if submit {
		_, err = s.transition(ctx, ch, formatChallengeID(cid), OpSubmit, func(ctx context.Context, tc *transitionCtx) error {
			if _, again, err := check(ctx, tc.tx); err != nil {
				return err
			} else if !again {
				return ErrConflict
			}
			tc.after["completed_task"] = id
			return complete(ctx, tc.tx, tc.rec, cid, TaskStatusVerifying)
		})
	} else {
		err = classifyReadWriteErr(s.mutate(ctx, ch, func(tx *sql.Tx, rec *activityRecorder) error {
			if _, again, err := check(ctx, tx); err != nil {
				return err
			} else if again {
				return ErrConflict
			}
			return complete(ctx, tx, rec, cid, TaskStatusDone)
		}))
	}
	if err != nil {
		return nil, err
	}
	var out *Task
	err = classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		out, err = loadTask(ctx, tx, tid)
		return err
	}))
	return out, err
}

// checkTakenOverPRLanded は、統合先を使う課題 cid のタスク tid を済みにする PR（prURL）が、課題の統合先へマージ済みかを確かめる
// （統合先を使わない課題では何もしない）。上流の読みは書き込みの外で行う。
func (s *Store) checkTakenOverPRLanded(ctx context.Context, cid int64, prURL string, prs UpstreamBranchSource) error {
	var integ *bool
	var ref sql.NullString
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		if integ, err = challengeUsesIntegration(ctx, tx, cid); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT integration_ref FROM challenge WHERE id = ?`, cid).Scan(&ref)
	})); err != nil {
		return err
	}
	if integ == nil || !*integ {
		return nil
	}
	if ref.String == "" {
		return fmt.Errorf("%w: この課題は統合ブランチを使うが、統合ブランチがまだ記録されていないので、PR が統合ブランチへマージ済みかを確かめられない", ErrInvalidTransition)
	}
	repo, number, _ := parsePullRequestURL(prURL)
	if prs == nil {
		return fmt.Errorf("%w: PR を上流から読む口が無い", ErrUpstreamFetchFailed)
	}
	pr, err := prs.GetPullRequest(context.WithoutCancel(ctx), repo, number)
	if err != nil {
		return fmt.Errorf("%w: PR（%s）を上流から読めなかった: %w", ErrUpstreamFetchFailed, prURL, err)
	}
	if pr.Base != ref.String {
		return fmt.Errorf("%w: PR の宛先（%s）がこの課題の統合ブランチ（%s）と違う", ErrValidation, pr.Base, ref.String)
	}
	if pr.State != "merged" {
		return fmt.Errorf("%w: PR がまだ統合ブランチ（%s）へマージされていない（状態: %s）。マージしてから済みにする", ErrInvalidTransition, ref.String, pr.State)
	}
	return nil
}

// isFailureReplanChoice は、選んだ識別が失敗の保留の「計画を作り直す」か。
func isFailureReplanChoice(ctx context.Context, tx *sql.Tx, holdID int64, chosen *string) bool {
	if chosen == nil || *chosen != failureOptionReplan {
		return false
	}
	stop, err := isDelegationStopHold(ctx, tx, holdID)
	return err == nil && stop
}

// loadTakenOverTaskCompletionRunID は、引き取ったタスクの完了が PR の成果物を付ける実行（課題の最後の委譲の実行のうち、そのタスクのものを優先する）。
// 変化の無かった確認の印付きの行（束の行を含む）は選ばないので、確認をまとめる前と後で選ばれる実行は変わらない。
func loadTakenOverTaskCompletionRunID(ctx context.Context, tx *sql.Tx, cid, tid int64, taskLabel string) (int64, error) {
	var runID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM run WHERE challenge_id = ? AND kind IN (?, ?) AND operation_id IS NULL AND budget_bucket <> 'spec' AND observation_unchanged = 0
		ORDER BY (task_id IS ?) DESC, id DESC LIMIT 1`, cid, string(runKindDelegate), string(runKindContract), tid).Scan(&runID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("%w: the task %s has no delegation run", ErrInvalidTransition, taskLabel)
		}
		return 0, err
	}
	return runID, nil
}
