package core

import "strings"

// Verifier は本人確認の方式の実装（docs/features/m1-core.md
// §クリティカル設計決定 1「本人確認の方式は Verifier として実装し、core は
// Verifier が返した結果（本人確認済みの actor・方式）だけを信用する」）。
// M1 は tty_confirm の 1 実装だけを持つ（internal/cli.ttyConfirmVerifier）。
type Verifier interface {
	// Method はこの Verifier が実装する本人確認の方式を返す。
	Method() Verification

	// Confirm は summary を利用者へ示し、対象の ID（expectedID）の完全一致
	// 入力を求める。成立すれば本人確認済みの actor を返す。
	//
	// 契約:
	//   - 成立条件を満たさない環境（例: 端末が無い）なら ErrTTYRequired を返す
	//   - 入力が expectedID と一致しない、または入力の終端（EOF）なら
	//     ErrConfirmationMismatch を返す
	Confirm(summary string, expectedID string) (actor string, err error)

	// Evidence はこの Verifier が持つ会話の手がかりを返す。方式 relayed
	// （(cli, relayed)）では空でない Session・Quote が必須で、Verify が
	// 空の手がかりを verification_rejected で拒否する。他の方式の手がかりは
	// Verify が捨てる（relayed でない記録の relay_* は NULL）。
	Evidence() RelayEvidence
}

// RelayEvidence は対話で受けた操作の会話の手がかり（M4P27）。Session は
// 会話の識別、Quote は発言の要旨。
type RelayEvidence struct {
	Session string
	Quote   string
}

// complete は Session・Quote の両方が空白だけでないかを返す。
func (e RelayEvidence) complete() bool {
	return strings.TrimSpace(e.Session) != "" && strings.TrimSpace(e.Quote) != ""
}

// Attestation は本人確認が成立した結果。core が信用する唯一の情報源であり、
// 呼び出し側が「確認済み」と申告する経路は持たない（承認・作業ログの記録は
// #12 がこれを使う）。フィールドは非公開にしている: 公開フィールドの
// struct だと呼び出し側（internal/cli 等）が Verify を経由せずに
// core.Attestation{...} を直接組み立てられてしまい、「呼び出し側が
// 『確認済み』と申告する経路は持たない」という設計決定を型で強制できない
// （self-review 指摘: 代替案 C の経路を API の形として開いたままにしてしまう）。
// Attestation は core パッケージ内（＝Verify）でしか構築できず、他パッケージは
// Actor()・Channel()・Verification() の読み取り専用アクセサでしか値を
// 取り出せない。
type Attestation struct {
	actor        string
	channel      Channel
	verification Verification
	// target は Confirm に渡された expectedID（本人確認が成立した対象の
	// 表示形 ID）。Execute*（#12）が、要約を表示した対象と書き込み先の対象が
	// 一致することを再検査するために使う（self-review 指摘: actor と
	// 登録簿だけを見る fail-closed 検査は、別の対象向けに成立した
	// Attestation の使い回しを拒否できていなかった）。
	target string
	// evidence は方式 relayed の会話の手がかり。relayed 以外では常にゼロ値
	// （Verify が載せるのは relayed のときだけ）。Execute* は空でないときだけ
	// approval・hold の relay_* と作業ログの after に書く。
	evidence RelayEvidence
	// chat は経路 chat の印（会話の識別）。経路 chat のときだけ非 nil。印の検査と手がかりの
	// 解決は、操作を行う core の処理がトランザクションの中で行う（chat_approval.go）。
	chat *chatMark
}

// currentEvidence は記録へ書く手がかりを返す。経路 chat ではトランザクションの中で解決した値
// （発言の文面・会話の識別）で、解決前は空。それ以外は Verify が載せた値。
func (a Attestation) currentEvidence() RelayEvidence {
	if a.chat != nil {
		return a.chat.resolved.evidence
	}
	return a.evidence
}

// hasEvidence は att が手がかりを持つかを返す。
func (a Attestation) hasEvidence() bool { return a.currentEvidence().complete() }

// relayColumns は approval・hold の relay_session・relay_quote 列へ渡す値を返す。
// 手がかりが無ければ両方 NULL（nil）。
func (a Attestation) relayColumns() (session any, quote any) {
	if !a.hasEvidence() {
		return nil, nil
	}
	e := a.currentEvidence()
	return e.Session, e.Quote
}

// addRelayTo は手がかりがあるときだけ、作業ログの after の最上位に
// relay_session・relay_quote を足す。
func (a Attestation) addRelayTo(after map[string]any) {
	if a.hasEvidence() {
		e := a.currentEvidence()
		after["relay_session"] = e.Session
		after["relay_quote"] = e.Quote
	}
}

// Actor は本人確認が成立した actor を返す。
func (a Attestation) Actor() string { return a.actor }

// Channel は本人確認が成立した経路を返す。
func (a Attestation) Channel() Channel { return a.channel }

// Verification は本人確認が成立した方式を返す。
func (a Attestation) Verification() Verification { return a.verification }

// attestedAction は Attestation で成立させる操作の種類（登録簿の行が受けられる
// 操作の集合の要素。M4P23）。遷移表の Operation とは別に、完了確認を保留の
// 有無で、承認と差し戻しを対象で分けて持つ。
type attestedAction string

const (
	actionApprovePlan           attestedAction = "approve_plan"            // T5
	actionApproveCompletion     attestedAction = "approve_completion"      // T13（本番反映の保留を外す）
	actionApproveCompletionHold attestedAction = "approve_completion_hold" // T14（HoldRelease=true）
	actionReject                attestedAction = "reject"                  // T6・T15
	actionPass                  attestedAction = "pass"                    // T23
	actionAnswer                attestedAction = "answer"                  // T12
	actionAnswerPlan            attestedAction = "answer_plan"             // T19（推奨と同じ答えだけの記録も同じ種類で照らす）
	actionWithdraw              attestedAction = "withdraw"                // T16
	actionBudget                attestedAction = "budget"
	actionOperationApprove      attestedAction = "operation_approve"
	actionOperationReject       attestedAction = "operation_reject"
	actionGoalAdd               attestedAction = "goal_add"
	actionGoalEdit              attestedAction = "goal_edit"
	actionGoalWithdraw          attestedAction = "goal_withdraw"
	actionGoalAttach            attestedAction = "goal_attach"
	actionGoalDetach            attestedAction = "goal_detach"
	actionSettingsEdit          attestedAction = "settings_edit"
	actionFlowCopy              attestedAction = "flow_copy"           // フローの複製（画面の複製の API。CLI の flow copy は core を通らない）
	actionFlowSave              attestedAction = "flow_save"           // フローの保存（画面の保存の API。CLI の flow save は core を通らない）
	actionConnectorsEdit        attestedAction = "connectors_edit"     // 宣言（connectors.json）への操作の追記。画面からは受けない
	actionPriority              attestedAction = "priority"            // 分類した後の優先度の変更（flywheel#1726。画面からは受けない）
	actionTaskFlow              attestedAction = "task_flow"           // 未着手のタスクの操作とフローの付け替え（画面からは受けない）
	actionProvisionalConfirm    attestedAction = "provisional_confirm" // SV の仮決めを認める（回答と同じ本人確認。画面〔経路 ui・方式 none〕からも受ける。経路 invoker は受けない）
	actionProvisionalCorrect    attestedAction = "provisional_correct" // SV の仮決めを直す（認めると同じ本人確認。画面〔経路 ui・方式 none〕からも受ける。承認の扱いへは強めない）
)

// actionForTransition は本人確認つきの遷移（遷移表の RequiresVerification）の
// 行から操作の種類を引く。本人確認つきの行以外は ok=false。
func actionForTransition(tr Transition) (attestedAction, bool) {
	switch tr.ID {
	case "T5":
		return actionApprovePlan, true
	case "T13":
		return actionApproveCompletion, true
	case "T14":
		return actionApproveCompletionHold, true
	case "T6", "T15":
		return actionReject, true
	case "T12":
		return actionAnswer, true
	case "T19":
		return actionAnswerPlan, true
	case "T23":
		return actionPass, true
	case "T16":
		return actionWithdraw, true
	}
	return "", false
}

// verificationRegistryEntry は許可した (Channel, Verification) の組と、その組が
// 受けられる操作の集合。
type verificationRegistryEntry struct {
	Channel      Channel
	Verification Verification
	// anyAction が true なら全操作を受ける。false なら actions だけを受ける。
	anyAction bool
	actions   []attestedAction
}

// verificationRegistry は許可した (経路, 本人確認の方式) の組の登録簿
// （§クリティカル設計決定 1）。データ（テーブル）として持ち、組ごとに受けられる
// 操作の集合を持つ（M4P23。検査は core に置き、server を通らない経路でも範囲が
// 崩れないようにする）。(cli, tty_confirm)・(cli, relayed) は全操作、(ui, none) は計画の承認・
// 保留を外した完了確認（T13。同時に課題の未承認の release を承認する。宣言の chat_approvable_operations が
// release を含むときだけ。transitionGateInTx が照らす）・本番反映の保留つきの完了確認（T14。宣言が release を
// 含まないときに画面が使う）・課題の差し戻し（計画の却下 T6 と完了の差し戻し T15）・提案の見送り（T23）・選ぶだけの回答（経路 ui の回答の限りは checkUIAnswer）・目標を足す／直す／取り下げる・設定の変更（agent.json の 3 欄。費用の上限は上げる・下げるとも受ける）・フローの複製（画面の複製の API。置き場を増やすだけで、宣言は変えない）
// （計画の問いへの答え・予算の増額・不可逆操作の単独の承認と差し戻しは受けない）。
var verificationRegistry = []verificationRegistryEntry{
	{Channel: ChannelCLI, Verification: VerificationTTYConfirm, anyAction: true},
	{Channel: ChannelCLI, Verification: VerificationRelayed, anyAction: true},
	{Channel: ChannelChat, Verification: VerificationRelayed, anyAction: true},
	// 完了の検証の後に core が自分で完了へ進める口（completion_auto.go。flywheel#1975）と、任せるモードでスーパーバイザーが計画を承認する口
	// （supervisor_plan_approval.go の supervisorPlanApprovalAttestation）。公開の入口（Verify）は受けない（経路 invoker を拒否する）。
	{Channel: ChannelInvoker, Verification: VerificationNone, actions: []attestedAction{actionApproveCompletion, actionApprovePlan}},
	{Channel: ChannelUI, Verification: VerificationNone, actions: []attestedAction{actionApprovePlan, actionApproveCompletion, actionApproveCompletionHold, actionReject, actionPass, actionAnswer, actionGoalAdd, actionGoalEdit, actionGoalWithdraw, actionSettingsEdit, actionFlowCopy, actionFlowSave, actionProvisionalConfirm, actionProvisionalCorrect}},
}

// registryAllows は (ch, v) の組が登録簿にあるかを判定する。
func registryAllows(ch Channel, v Verification) bool {
	for _, e := range verificationRegistry {
		if e.Channel == ch && e.Verification == v {
			return true
		}
	}
	return false
}

// registryPermits は (ch, v) の組が登録簿にあり、かつ操作 act を受けられるかを
// 判定する。
func registryPermits(ch Channel, v Verification, act attestedAction) bool {
	for _, e := range verificationRegistry {
		if e.Channel != ch || e.Verification != v {
			continue
		}
		if e.anyAction {
			return true
		}
		for _, a := range e.actions {
			if a == act {
				return true
			}
		}
		return false
	}
	return false
}

// Verify は本人確認つきの操作の入口（§クリティカル設計決定 1）。
//
// verifier が nil なら（呼び出し側の誤り）状態を変えず ErrVerificationRejected
// を返す（fail-closed。self-review 指摘: 公開 API が nil Verifier で panic
// しないようにする）。
//
// 方式が relayed で会話の手がかり（session・quote）のどちらかが空白なら、Confirm を
// 呼ばず ErrRelayEvidenceMissing を返す（errors.Is(err, ErrVerificationRejected) も真）。
//
// まず (ch, verifier.Method()) が登録簿に無ければ ErrVerificationRejected を
// 返し、verifier.Confirm を一切呼ばない（状態を変えない・端末にも触れない）。
// 経路が chat のときは、verifier が NewChatMarkVerifier の返した値でなければ拒否する（逆に、その値は
// chat 以外の経路では拒否する）。印（会話の識別）が空でないことだけを見て、印の中身の検査は操作を行う core の処理が
// トランザクションの中で行う。
//
// 登録簿にあれば verifier.Confirm(summary, expectedID) を呼び、エラーは
// そのまま返す。成立すれば Attestation を返す。
func Verify(ch Channel, verifier Verifier, summary, expectedID string) (Attestation, error) {
	if verifier == nil {
		return Attestation{}, ErrVerificationRejected
	}

	method := verifier.Method()
	// 経路 invoker の組は、core が自分で完了へ進めるときだけのもの（completion_auto.go）。外から成立させない。
	if ch == ChannelInvoker || !registryAllows(ch, method) {
		return Attestation{}, ErrVerificationRejected
	}
	if _, isMark := verifier.(*chatMarkVerifier); isMark != (ch == ChannelChat) {
		return Attestation{}, ErrVerificationRejected
	}

	// 手がかりは relayed のときだけ載せる。手がかりの無い relayed は
	// Confirm にも触れず何も書かずに拒否する。経路 chat の記録の手がかりは、操作を行う core の処理が
	// 印の検査の後にストアから作るので、ここでは印が空でないことだけを見る。
	var evidence RelayEvidence
	var chat *chatMark
	switch {
	case ch == ChannelChat:
		chat = &chatMark{session: verifier.Evidence().Session}
		if !chat.complete() {
			return Attestation{}, ErrRelayEvidenceMissing
		}
	case method == VerificationRelayed:
		evidence = verifier.Evidence()
		if !evidence.complete() {
			return Attestation{}, ErrRelayEvidenceMissing
		}
	}

	actor, err := verifier.Confirm(summary, expectedID)
	if err != nil {
		return Attestation{}, err
	}
	return Attestation{actor: actor, channel: ch, verification: method, target: expectedID, evidence: evidence, chat: chat}, nil
}

// relayPtrs は返す Approval・Hold に載せる会話の手がかり（relayed のときだけ非 nil）。
func (a Attestation) relayPtrs() (session *string, quote *string) {
	if a.hasEvidence() {
		e := a.currentEvidence()
		s, q := e.Session, e.Quote
		return &s, &q
	}
	return nil, nil
}
