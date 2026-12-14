package core

// このファイルは、form: flow の委譲先の「人がターミナルで答える関門」を、オーナーの保留への回答で解く経路を持つ。
// 解くのは契約のコマンド（flow approve --owner-hold <保留>）で、関門の入力と添え書きは引数に載せず、そのコマンドが
// LoadOwnerGateAnswer でストアのオーナーの回答から読む（呼び出し元が回答と違う入力を選べないようにする）。
// ターミナルからの flow approve（--owner-hold なし）は、ストアを読まない。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// OwnerGateAnswer は、関門を写した保留へのオーナーの回答。
type OwnerGateAnswer struct {
	HoldID string
	// Input は選んだ関門の入力、Note は回答に添えた文（無ければ空）。
	Input, Note string
	// By は回答した者。
	By string
	// RaisedAt は保留を立てた時刻。
	RaisedAt time.Time
}

// ownerAnswerChannels は、オーナーの回答を受ける経路。判断点（invoker。スーパーバイザーを含む）は入れない。
var ownerAnswerChannels = []Channel{ChannelCLI, ChannelUI, ChannelChat}

// isOwnerGateWait は、求められた操作が、オーナーの保留への回答で解ける関門の待ちか。
func isOwnerGateWait(c *Connector, ra *ContractRequestedAction) bool {
	return c != nil && c.Form == ConnectorFormFlow && ra != nil && ra.Kind == contractRequestedKindApprove && resolvableByTerminal(ra.ResolvableBy)
}

// ownerGateQuestion は、関門の待ちを写す保留の解き方の案内を付けた問い。
func (s *Store) ownerGateQuestion(runID, summary string, ra *ContractRequestedAction) string {
	inputs := strings.Join(ra.Options, "|")
	guide := fmt.Sprintf("この関門に答えられるのはオーナーだけ。次のどちらかで解く。\n"+
		"  (1) この保留に選択肢を選んで回答する（画面か、対話で伝えた回答の記録）。画面の選択ボタンは添え書きなしの回答になる。具体的な指示が要るときは、選ぶ操作と添え書きにする指示を対話で伝えて回答する。回答に添えた文は関門の添え書きになる。次の周で flywheel が関門を解く。\n"+
		"  (2) 自分のターミナルで次のコマンドを実行する（解いた後、この保留には解いたことを回答する）: "+
		"flywheel flow approve --workspace %s --input <%s> [--note <添え書き>] %s",
		shellQuote(s.workspace), inputs, runID)
	return contractWaitingQuestionWith(runID, summary, ra, guide)
}

// shellQuote は v を、シェルへそのまま貼れる 1 つの引数にする（必要なときだけ単一引用符で囲む）。
func shellQuote(v string) string {
	safe := func(r rune) bool {
		return r == '/' || r == '.' || r == '-' || r == '_' || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9')
	}
	if v != "" && strings.IndexFunc(v, func(r rune) bool { return !safe(r) }) < 0 {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// ownerGateInput は回答から関門の入力と添え書きを決める。入力にするのは、選んだ選択肢の見出しか、回答の文の全体が
// 関門の選択肢（inputs）の 1 つと同じ場合だけで、それ以外の自由な文からは決めない。
func ownerGateInput(answer string, chosen *string, opts []HoldOption, inputs []string) (input, note string, ok bool) {
	if chosen == nil {
		input = strings.TrimSpace(answer)
		return input, "", slices.Contains(inputs, input)
	}
	if label, note, found := splitChosenAnswer(answer, *chosen, opts); found {
		return label, note, slices.Contains(inputs, label)
	}
	return "", "", false
}

// splitChosenAnswer は、選択肢を選んだ回答の文（見出し・改行・添え書き。composeHoldAnswer が組む）を、選んだ選択肢（識別 chosen）の
// 見出しと、見出しを除いた残り（前後の空白を除く）の添え書きに分ける。識別が選択肢に無ければ found は偽。
func splitChosenAnswer(answer, chosen string, opts []HoldOption) (label, note string, found bool) {
	for _, o := range opts {
		if o.ID == chosen {
			return o.Label, strings.TrimSpace(strings.TrimPrefix(answer, o.Label)), true
		}
	}
	return "", "", false
}

// splitHoldAnswer は、保留の回答の文 answer を、resume へ渡す答えにする。選択肢を選んだ回答（chosen が記録されている）は、選んだ
// 選択肢の見出しを Choice、残りを Note に分ける（人がターミナルで答える関門の経路と同じ分け方）。選択肢を選ばない回答（文だけ）は、
// 文の全体を Choice にする。
func splitHoldAnswer(answer string, chosen, rawOpts sql.NullString) (contractAnswer, error) {
	if !chosen.Valid || chosen.String == "" {
		return contractAnswer{Choice: answer}, nil
	}
	var rp *string
	if rawOpts.Valid {
		rp = &rawOpts.String
	}
	opts, err := parseHoldOptions(rp)
	if err != nil {
		return contractAnswer{}, err
	}
	if label, note, found := splitChosenAnswer(answer, chosen.String, opts); found {
		return contractAnswer{Choice: label, Note: note}, nil
	}
	return contractAnswer{Choice: answer}, nil
}

// LoadOwnerGateAnswer は、契約の実行 externalRunID の関門の待ちに結び付いた保留 holdID への、オーナーの回答を読む。
// 結び付いた回答済みの保留が無い（別の実行・未回答・渡し終えた回答）か、そのタスクを進めてよくないときは ErrNotFound、回答はあるが関門の回答にできない
// （オーナーの経路でない・計画の作り直し・選択肢を選んでいない）ときは ErrVerificationRejected。何も書かない。
func (s *Store) LoadOwnerGateAnswer(ctx context.Context, holdID, externalRunID string) (*OwnerGateAnswer, error) {
	hid, ok := parseHoldID(holdID)
	if !ok {
		return nil, ErrNotFound
	}
	var out *OwnerGateAnswer
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var raisedAt string
		var answer, by, channel, chosen, rawOpts, rawInputs, kind, resolvable sql.NullString
		var replan sql.NullInt64
		err := tx.QueryRowContext(ctx,
			`SELECT h.raised_at, h.answer, h.answered_by, h.answered_channel, h.answer_option, h.options, h.replan,
				k.requested_options, k.requested_kind, k.requested_resolvable_by
			 FROM contract_run k JOIN hold h ON h.id = k.wait_hold_id JOIN challenge c ON c.id = k.challenge_id
			 WHERE h.id = ? AND k.external_run_id = ? AND k.state = 'waiting' AND k.ended_at IS NULL
				AND `+taskMayProceedSQL("c", "k.task_id")+` AND h.answered_at IS NOT NULL`, hid, externalRunID).
			Scan(&raisedAt, &answer, &by, &channel, &chosen, &rawOpts, &replan, &rawInputs, &kind, &resolvable)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if kind.String != contractRequestedKindApprove || !resolvableByTerminal(resolvable.String) {
			return fmt.Errorf("%w: the run is not waiting at a gate decided by a human", ErrVerificationRejected)
		}
		if !slices.Contains(ownerAnswerChannels, Channel(channel.String)) || by.String == supervisorActorName || replan.Int64 != 0 {
			return fmt.Errorf("%w: the hold was not answered by the owner for this gate", ErrVerificationRejected)
		}
		var inputs []string
		if rawInputs.Valid {
			if err := json.Unmarshal([]byte(rawInputs.String), &inputs); err != nil {
				return err
			}
		}
		var rp, cp *string
		if rawOpts.Valid {
			rp = &rawOpts.String
		}
		if chosen.Valid {
			cp = &chosen.String
		}
		opts, err := parseHoldOptions(rp)
		if err != nil {
			return err
		}
		input, note, ok := ownerGateInput(answer.String, cp, opts, inputs)
		if !ok {
			return fmt.Errorf("%w: the answer does not choose one of the gate's options", ErrVerificationRejected)
		}
		at, err := parseTimestamp(raisedAt)
		if err != nil {
			return err
		}
		out = &OwnerGateAnswer{HoldID: formatHoldID(hid), Input: input, Note: note, By: by.String, RaisedAt: at}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// pendingOwnerGate は、契約の実行 row の関門の待ちに、関門を解けるオーナーの回答が返っていて、そのタスクを進めてよいとき、
// 回答した保留の内部整数 ID を返す（無ければ 0）。何も書かない。
func (s *Store) pendingOwnerGate(ctx context.Context, row *contractRunRow, connector *Connector) (int64, error) {
	if row.State != ContractStateWaiting || !isOwnerGateWait(connector, &ContractRequestedAction{Kind: row.RequestedKind, ResolvableBy: row.RequestedResolvableBy}) {
		return 0, nil
	}
	var holdID int64
	proceed := false
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT h.id FROM contract_run k JOIN hold h ON h.id = k.wait_hold_id
			 WHERE k.id = ? AND h.answered_at IS NOT NULL`, row.ID).Scan(&holdID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		proceed, err = s.rowMayProceed(ctx, tx, row)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil || !proceed {
		return 0, err
	}
	switch _, err := s.LoadOwnerGateAnswer(ctx, formatHoldID(holdID), row.ExternalRunID); {
	case err == nil:
		return holdID, nil
	case errors.Is(err, ErrVerificationRejected), errors.Is(err, ErrNotFound):
		return 0, nil // 関門の回答にできない回答は、状態の確認で読み直す扱いにする
	default:
		return 0, err
	}
}

// resolveOwnerGate は、保留 holdID のオーナーの回答で関門を解くコマンドを 1 回呼び、返った状態を写す。コマンドが回答を
// 読めるよう、結び付き（wait_hold_id）は呼んだ後に外す。外す前に止まって次の周が呼び直しても、関門を解くコマンドは
// 保留より後に開いた関門と開いていない関門を解かないので、同じ回答が 2 回効くことはない。関門が開いたままなら、
// 返った要約（解けなかった理由を含む）で改めて保留を立てる。
func (s *Store) resolveOwnerGate(ctx context.Context, in ContractPollInput, row *contractRunRow, connector *Connector, binding *sourceBinding, planVersion, cycleID *int64, holdID int64) (*ContractRunReport, error) {
	challengeID := formatChallengeID(row.ChallengeID)
	command, err := s.contractCommandArgs(connector, contractCmdApprove, contractFill{ChallengeID: challengeID, EmptySource: true,
		RunID: row.ExternalRunID, OwnerHold: formatHoldID(holdID)})
	if err != nil {
		return nil, err
	}
	workDir := existingContractWorkDir(row, in.WorkDir)
	rep, err := s.runExistingContractCommand(ctx, in.Client, in.AgentDecl, workDir, row, string(contractCmdApprove), command, planVersion, cycleID, "")
	if err != nil {
		return nil, err
	}
	unlinkCtx := context.WithoutCancel(ctx) // 呼んだ後の記録は、周が止められても行う
	if err := s.db.Write(unlinkCtx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(unlinkCtx, `UPDATE contract_run SET wait_hold_id = NULL WHERE id = ? AND wait_hold_id = ?`, row.ID, holdID)
		return err
	}); err != nil {
		return nil, classifyReadWriteErr(err)
	}
	if rep.Result != RunResultSucceeded {
		held, err := s.holdReclaimedContractStart(ctx, rep.RunID, rep.ChallengeID, contractResumeFailedQuestion(row.ExternalRunID, rep.Result, rep.Error), in.AgentDecl)
		rep.Held = held
		return rep, err
	}
	if err := s.afterContractRead(ctx, rep, connector, in.releaseSource()); err != nil {
		return nil, err
	}
	if !rep.State.Terminal() && !rep.Held {
		latest := *row
		latest.State, latest.Summary, latest.CostMicros = rep.State, rep.Summary, usdToMicros(rep.CostTotalUSD)
		if err := s.cancelOverBudget(ctx, in, &latest, connector, binding, planVersion, cycleID, rep); err != nil {
			return nil, err
		}
	}
	return rep, nil
}
