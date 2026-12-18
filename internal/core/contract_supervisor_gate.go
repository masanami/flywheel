package core

// このファイルは、任せるモード（autonomy: delegated）で、form: flow の委譲先が「人あてのゲート」のうち定義が delegate_inputs で
// 印した待ち（逸脱の待ち design-deviation・implement-deviation）を、オーナーの保留を作る前に SV が先に受ける経路を持つ。
// SV が任せられた入力（follow-decision）と添え書きで答えたら、契約のコマンド flow approve --supervisor-action <対処の記録の ID> で
// 関門を解く。入力と添え書きは引数に載せず、そのコマンドが LoadSupervisorGateAnswer でストアの対処の記録から読む。
// 答えは、検査を通った後に対処の記録を結果 pending で書き、口が関門を解いたら executed（と仮決め）・断ったら rejected・コマンドが失敗したら failed に書き換える。
// 上げる・判断できない・不正な出力・モードの変化・口の失敗は、flywheel flow approve の解き方の案内つきのオーナーの保留にする。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SupervisorGateAnswer は、任せるモードの SV が人あてのゲートへ答えた対処の記録。
type SupervisorGateAnswer struct {
	// ActionID は対処の記録の ID（10 進の整数）。
	ActionID string
	// Input は選んだ関門の入力、Note は添え書き（SV が書いた指示）。
	Input, Note string
	// RecordedAt は対処の記録を書いた時刻。
	RecordedAt time.Time
}

// delegatesGateToSupervisor は、契約の待ち ra を、オーナーの保留を作る前に SV へ渡すか。
// 人あてのゲートで、定義が任せる入力を 1 つ以上書いていて、SV を呼べて、宣言の効いているモードが delegated のときだけ真。
// ゲートの名前は読まない（requested_action.delegate_inputs の印だけで決める）。
func delegatesGateToSupervisor(c *Connector, ra *ContractRequestedAction, j JudgmentInvoker, decl *AgentDeclaration) bool {
	return isOwnerGateWait(c, ra) && ra.Budget == nil && len(ra.DelegateInputs) > 0 &&
		canRouteToSupervisor(j, decl) && decl.Mode() == AutonomyDelegated
}

// LoadSupervisorGateAnswer は、契約の実行 externalRunID の関門の待ちに結び付いた対処の記録 actionID の答えを読む。何も書かない。
// 記録が無い・別の実行の待ちに結び付く（待ちでない・そのタスクを進めてよくない）ときは ErrNotFound、記録はあるが関門を解く答えにできない
// （手が answer でない・結果が pending でない・子の問いの答えでない・答えが 1 件でない・求めが人あての関門でない・モードが delegated でない）ときは ErrVerificationRejected。
// 答えが待っているゲートの delegate_inputs の中か・ゲートが記録より前に開いたかは、ゲートの定義を持つ flow 側が照らす。
func (s *Store) LoadSupervisorGateAnswer(ctx context.Context, actionID, externalRunID string) (*SupervisorGateAnswer, error) {
	id, err := strconv.ParseInt(actionID, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != actionID {
		return nil, ErrNotFound
	}
	var out *SupervisorGateAnswer
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		list, err := querySupervisorActions(ctx, tx, `WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if len(list) != 1 {
			return ErrNotFound
		}
		a := list[0]
		cid, ok := parseChallengeID(a.ChallengeID)
		if !ok {
			return ErrNotFound
		}
		var taskID any
		if a.TaskID != nil {
			n, ok := parseTaskID(*a.TaskID)
			if !ok {
				return ErrNotFound
			}
			taskID = n
		}
		var kind, resolvable sql.NullString
		err = tx.QueryRowContext(ctx,
			`SELECT k.requested_kind, k.requested_resolvable_by
			 FROM contract_run k JOIN challenge c ON c.id = k.challenge_id
			 WHERE k.challenge_id = ? AND k.task_id IS ? AND k.external_run_id = ? AND k.state = 'waiting' AND k.ended_at IS NULL
				AND `+taskMayProceedSQL("c", "k.task_id"), cid, taskID, externalRunID).Scan(&kind, &resolvable)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case kind.String != contractRequestedKindApprove || !resolvableByTerminal(resolvable.String):
			return fmt.Errorf("%w: the run is not waiting at a gate decided by a human", ErrVerificationRejected)
		case a.Hand == nil || *a.Hand != HandAnswer || a.StopKind != StopKindChildQuestion:
			return fmt.Errorf("%w: the supervisor action is not an answer to a question", ErrVerificationRejected)
		case a.Result != ActionPending:
			return fmt.Errorf("%w: the supervisor action is not pending (it is %s)", ErrVerificationRejected, a.Result)
		case len(a.Questions) != 1:
			return fmt.Errorf("%w: the supervisor action does not answer exactly one question", ErrVerificationRejected)
		}
		out = &SupervisorGateAnswer{ActionID: actionID, Input: a.Questions[0].Answer, Note: a.Note, RecordedAt: a.CreatedAt}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	// モードは宣言（agent.json）が持つ。任せるモードでなくなっていたら、SV の答えでは解かない。
	decl, err := LoadAgentDeclaration(s.workspace)
	if err != nil {
		return nil, err
	}
	if decl.Mode() != AutonomyDelegated {
		return nil, fmt.Errorf("%w: the autonomy mode is no longer delegated", ErrVerificationRejected)
	}
	return out, nil
}

// answerDelegatedGate は、契約の run が人あてのゲートで待っていて、定義が任せた入力を持つ待ち（delegatesGateToSupervisor）のとき、
// 判断点 SV を呼ぶ。答えたら関門を解くコマンドを 1 回呼び、保留は作らない。上げる・判断できない・不正な出力・再開の上限・口の失敗は、
// flywheel flow approve の解き方の案内つきのオーナーの保留（止まり方 child_question）にする。
func (s *Store) answerDelegatedGate(ctx context.Context, in ContractPollInput, row *contractRunRow, connector *Connector, _ *sourceBinding, planVersion, cycleID *int64, rep *ContractRunReport) (*ContractRunReport, error) {
	if ok, err := s.taskMayProceedFor(ctx, row.ChallengeID, row.TaskID); err != nil || !ok {
		return rep, err
	}
	ra := rep.RequestedAction
	text := strings.TrimSpace(ra.Text)
	if text == "" {
		text = strings.TrimSpace(rep.Summary)
	}
	svQuestion := contractWaitingQuestionWith(rep.ExternalRunID, rep.Summary, ra,
		"この関門は人あてだが、任せるモードでは、任せられた入力（"+strings.Join(ra.DelegateInputs, "・")+"）に限り、先に答えてよい。")
	holdQuestion := s.ownerGateQuestion(rep.ExternalRunID, rep.Summary, ra)
	route, err := s.routeChildQuestions(ctx, childRouteParams{
		Decl: in.AgentDecl, Judgment: in.Judgment, CycleID: in.CycleID, Cycle: in.Cycle,
		ChallengeID: row.ChallengeID, TaskID: row.TaskID, Question: svQuestion,
		Questions:    []ChildQuestion{{Question: text, Options: ra.Options}},
		RunRecordDir: contractWaitRunRecordDir(connector, ra, rep.ExternalRunID), DelegateInputs: ra.DelegateInputs,
		TargetBase: targetBaseOfWorkDir(s.workspace, in.ConnDecl, row.WorkDir),
	})
	if err != nil {
		return nil, err
	}
	if !route.Answered {
		held, err := s.holdContractWaitEscalated(ctx, rep, formatChildQuestionHoldReason(route.Reason, holdQuestion), route.Escalation, preparedReasonOfRoute(route))
		rep.Held = held
		return rep, err
	}
	done := context.WithoutCancel(ctx) // 呼んだ後の記録は、周が止められても行う
	finish := func(result SupervisorActionResult, reason SupervisorRejectReason) error {
		_, err := s.finishSupervisorGateAction(done, route.ActionID, result, reason)
		return err
	}
	command, err := s.contractCommandArgs(connector, contractCmdApprove, contractFill{ChallengeID: formatChallengeID(row.ChallengeID), EmptySource: true,
		RunID: rep.ExternalRunID, SupervisorAction: strconv.FormatInt(route.ActionID, 10), GateOpenedAt: ra.GateOpenedAt})
	if err != nil {
		if ferr := finish(ActionFailed, ""); ferr != nil {
			return nil, ferr
		}
		return nil, err
	}
	latest := *row
	latest.State, latest.Summary, latest.CostMicros = rep.State, rep.Summary, usdToMicros(rep.CostTotalUSD)
	latest.RequestedKind, latest.RequestedDecider, latest.RequestedText = ra.Kind, ra.Decider, ra.Text
	rrep, err := s.runExistingContractCommand(ctx, in.Client, in.AgentDecl, existingContractWorkDir(row, in.WorkDir), &latest, "approve", command, planVersion, cycleID, "")
	if err != nil {
		if ferr := finish(ActionFailed, ""); ferr != nil {
			return nil, ferr
		}
		return nil, err
	}
	if rrep.Result != RunResultSucceeded || rrep.GateResolved == nil {
		// コマンドの失敗（出力に gate_resolved が無いときは、解けたと確かめられないので、失敗と同じに扱う）。
		if err := finish(ActionFailed, ""); err != nil {
			return nil, err
		}
		reason := rrep.Error
		if rrep.Result == RunResultSucceeded {
			reason = "the output has no gate_resolved"
		}
		// 関門を解くコマンドが失敗した。関門が解けたかは分からないので、解けていなければ、flywheel flow approve の解き方の案内つきの
		// オーナーの保留にする（判断した待ちに結び付くので、オーナーの回答で --owner-hold が関門を解ける。解けていれば、その回答は断られる）。
		held, err := s.holdContractWait(ctx, rep, formatChildQuestionHoldReason(delegatedGateCommandFailedReason(row.ExternalRunID, rrep.Result, reason),
			s.ownerGateQuestion(rep.ExternalRunID, rep.Summary, ra)))
		rrep.Held = held
		return rrep, err
	}
	if *rrep.GateResolved {
		if err := finish(ActionExecuted, ""); err != nil {
			return nil, err
		}
		if err := s.afterContractRead(ctx, rrep, connector, in.releaseSource()); err != nil {
			return nil, err
		}
		return rrep, nil
	}
	// 口が関門を解かなかった（モードが変わった・別の口で先に解かれた・記録より後に開いた関門など）。
	if err := finish(ActionRejected, RejectStateChanged); err != nil {
		return nil, err
	}
	if rrep.State == ContractStateWaiting && isOwnerGateWait(connector, rrep.RequestedAction) && sameGateWait(ra, rrep.RequestedAction) {
		// 判断した関門のまま、まだ待っている。口の要約（解けなかった理由）を先頭に付けた、いまの人あての保留にする。
		held, err := s.holdContractWait(ctx, rrep, formatChildQuestionHoldReason(rrep.Summary, s.ownerGateQuestion(rrep.ExternalRunID, rrep.Summary, rrep.RequestedAction)))
		rrep.Held = held
		return rrep, err
	}
	// 先に解かれて進んだ・終わった、または別の関門に替わった。ここでは保留を作らず、読んだ状態を課題へ写す
	// （別の関門は、任せる入力を持つなら次の周で SV が受け、持たなければここでオーナーの保留になる）。
	if err := s.afterContractRead(ctx, rrep, connector, in.releaseSource()); err != nil {
		return nil, err
	}
	return rrep, nil
}

// sameGateWait は、関門を解くコマンドの後に読んだ待ち after が、SV が判断した待ち before と同じ関門か（開いた時刻まで同じ）。
func sameGateWait(before, after *ContractRequestedAction) bool {
	return before != nil && after != nil && before.Kind == after.Kind && before.Decider == after.Decider &&
		before.Text == after.Text && before.ResolvableBy == after.ResolvableBy &&
		slices.Equal(before.DelegateInputs, after.DelegateInputs) && before.GateOpenedAt == after.GateOpenedAt
}

// delegatedGateCommandFailedReason は、SV の答えで関門を解くコマンドが失敗したときの、保留の問いの先頭に付ける理由。
func delegatedGateCommandFailedReason(externalRunID string, result RunResult, detail string) string {
	q := fmt.Sprintf("スーパーバイザーの答えで関門を解くコマンド（flow approve --supervisor-action。run: %s）が失敗した（失敗の種類: %s", externalRunID, result)
	if detail != "" {
		q += "。詳細: " + detail
	}
	return q + "）。関門が解けたかは分からない。自動ではやり直さない。"
}
