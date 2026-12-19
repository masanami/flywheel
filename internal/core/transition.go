package core

import "fmt"

// NoStatus は「遷移元が無い」ことを表すセンチネル値（T1: create の遷移元）。
// ParseStatus は空文字列を語彙として解釈しないため、状態語彙9値とは衝突しない。
const NoStatus Status = ""

// Operation は状態機械への操作を識別するトークン。CLI のフラグ表記
// （例: `verify --result met`）とは独立した core 内部の語彙であり、
// 操作の解釈（フラグの解析・閉集合の検査）は CLI 層（後続チケット）が担う。
type Operation string

// 操作トークンの定数。T8〜T10（verify の結果違い）・T13/T14（approve の
// --hold-release 有無）はそれぞれ別のトークンにして、同じ遷移元からでも
// 別の行として引けるようにする。
const (
	OpCreate          Operation = "create"
	OpClassify        Operation = "classify"
	OpPlan            Operation = "plan"
	OpSubmit          Operation = "submit"
	OpVerifyMet       Operation = "verify_met"
	OpVerifyNotMet    Operation = "verify_not_met"
	OpVerifyUncertain Operation = "verify_uncertain"
	OpHold            Operation = "hold"
	OpAnswer          Operation = "answer"
	// OpAnswerPlan は、計画の承認待ちの課題の問いへの答えのうち、推奨と違う選択肢か文の答えを含むもの（T19）。
	// 課題を分類済へ戻し、次の計画の段で計画を作り直させる。推奨と同じ選択肢だけの答えは遷移を起こさない
	// （記録だけを行い、課題の版を 1 つ上げる）。
	OpAnswerPlan         Operation = "answer_plan"
	OpApprove            Operation = "approve"
	OpApproveHoldRelease Operation = "approve_hold_release"
	OpReject             Operation = "reject"
	OpPass               Operation = "pass"
	OpWithdraw           Operation = "withdraw"
	// OpCompleteDirect は、親が直接行った作業を完了として記録する操作（T17）。
	OpCompleteDirect Operation = "complete_direct"
	// OpReopenForRelease は、完了の課題を検証中へ戻す操作（T18）。本番反映のやり直し（マージできない・検証の後に中身が変わった）の場合に限る
	// 専用の書き込み（ReopenChallengeForRelease）だけが使う。CLI の操作には対応しない。
	OpReopenForRelease Operation = "reopen_for_release"
	// OpSupervisorResolve は、スーパーバイザーの手が、スーパーバイザー待ち（supervisor_state が pending）の保留を閉じる操作（T20）。
	// 保留を閉じる手の実行（スーパーバイザーの段）だけが使う。人の回答（OpAnswer。T12）とは別の行で、本人確認を要さない。
	// CLI のコマンド・サーバーの経路には、この操作を起こす口を作らない。
	OpSupervisorResolve Operation = "supervisor_resolve"
	// OpSpecDraftUnhold は、オーナーが仕様の文書の場所を付けた編集が、開いている下書きづくりの保留を回答なしで閉じる操作（T21）。
	// 編集の書き込み（EditChallenge）だけが使う。CLI の操作には対応しない。
	OpSpecDraftUnhold Operation = "spec_draft_unhold"
	// OpFlowDefinitionUnhold は、委譲の前の確かめが通らずに立てた保留（フローの定義が検査を通らない）を、次のサイクルで確かめが
	// 通ったときに core が回答なしで閉じる操作（T22）。委譲の段の確かめ直し（recheckFlowDefinitionHolds）だけが使う。CLI の操作には対応しない。
	OpFlowDefinitionUnhold Operation = "flow_definition_unhold"
	// OpProvisionalCorrect は、完了していない課題（計画の承認待ち・進行中・検証中・完了確認待ち）の SV の仮決めを直したとき、課題を
	// 分類済へ戻す操作（T24）。仮決めの直し（CorrectProvisionalDecisionExpecting）の専用の書き込みだけが使う。CLI の操作の語には対応しない。
	// 値は作業ログ（entity=challenge）の action になる。
	OpProvisionalCorrect Operation = "provisional_correct"
)

// TransitionTarget は遷移先の表現。T1〜T11・T13〜T15 は固定の状態を持つが、
// T12（answer）だけは「保留に入る直前の状態」という種別で表す
// （固定の状態ではないため、呼び出し側が直前の状態を渡して解決する）。
type TransitionTarget struct {
	// ReturnToPrecedingHoldStatus が true なら、Fixed は使わず Resolve に
	// 渡された直前状態を遷移先とする（T12 専用）。
	ReturnToPrecedingHoldStatus bool
	// Fixed は ReturnToPrecedingHoldStatus が false のときの固定遷移先。
	Fixed Status
	// IfCompletionDirect は、課題の completion_direct（いまの完了確認待ちが親が直接行った完了〔T17〕で入ったもの
	// であること）が真のときの遷移先。ゼロ値（NoStatus）なら無い（Fixed だけ）。T15（差し戻し）だけが持ち、
	// 親が直接した完了の差し戻しを進行中ではなく「親が直接やる」保留（対応待ち）へ戻す（#481）。
	// 値は遷移のたびに runTransition が書き（T17 で真・ほかで偽）、Resolve は読まない（既存の呼び出し元が見る遷移先は
	// Fixed のまま）。真偽を渡して引くのは ResolveForCompletionDirect。
	IfCompletionDirect Status
	// IfUsesIntegration は、課題が統合先を使う（challenge.uses_integration）ときの遷移先。ゼロ値なら無い。T15（完了の差し戻し）だけが持ち、
	// 統合先を使う課題を、進行中ではなく計画を作り直す道（分類済）へ送る（済みのタスクは残る）。
	IfUsesIntegration Status
	// IfCorrectionsNotInPlan は、課題に計画にまだ入っていない直し（provisionalCorrectionsNotInPlan）が 1 件以上あるときの遷移先。ゼロ値なら無い。
	// T15（完了の差し戻し）だけが持ち、親が直接行った完了か統合先を使うかに関わらず最優先で、計画を作り直す道（分類済）へ送る
	// （新しい保留は立てない。済みのタスクは残る）。
	IfCorrectionsNotInPlan Status
	// IfReplan は、回答に「範囲が変わる」印が付いたとき（runTransitionParams.replan）の遷移先。ゼロ値なら無い。
	// T12（answer）だけが持ち、保留に入る直前の状態へ戻さず、計画を作り直す分類済へ戻す。印の付いた回答は
	// 保留の直前の状態が進行中・検証中（承認済みの計画に基づく作業の途中）のときだけ成立する（ResolveForReplan）。
	IfReplan Status
}

// Resolve は遷移先を確定する。固定遷移先の行では preceding を無視して Fixed を返す。
// T12（ReturnToPrecedingHoldStatus）の行では、preceding が table 上で保留に
// 入り得た状態（HoldEntrySources(table) の要素）でなければエラーを返す
// （fail-closed）。
//
// table を引数で受け取るのは、パッケージ変数 Table を暗黙に読むと、closure.go
// が前提とする「table・vocab を引数で受け取り、合成データに対しても検出ロジックを
// 単体で検査できる」設計と食い違うため。通常の呼び出しは Lookup(from, op)
// （パッケージ変数 Table を対象に引く）で得た Transition に対して
// `tr.Target.Resolve(Table, preceding)` のように同じ Table を渡す。
func (tt TransitionTarget) Resolve(table []Transition, preceding Status) (Status, error) {
	if !tt.ReturnToPrecedingHoldStatus {
		return tt.Fixed, nil
	}
	for _, s := range HoldEntrySources(table) {
		if s == preceding {
			return preceding, nil
		}
	}
	return "", fmt.Errorf("core: %q is not a valid preceding-hold status", preceding)
}

// ResolveForCompletionDirect は Resolve に、課題の completion_direct（IfCompletionDirect の注記を参照）を
// 加えた版。completionDirect が真で IfCompletionDirect を持つ行なら IfCompletionDirect、それ以外は Resolve と同じ。
func (tt TransitionTarget) ResolveForCompletionDirect(table []Transition, preceding Status, completionDirect bool) (Status, error) {
	if completionDirect && tt.IfCompletionDirect != NoStatus {
		return tt.IfCompletionDirect, nil
	}
	return tt.Resolve(table, preceding)
}

// replanSources は、印の付いた回答（IfReplan）が成立する保留の直前の状態。承認済みの計画があり、作り直す
// 対象がある状態に限る。
var replanSources = []Status{StatusInProgress, StatusVerifying}

// ResolveForReplan は印の付いた回答の遷移先を確定する。IfReplan を持たない行・preceding が Resolve の検査に
// 通らない、または replanSources に無いときは、エラーを返す（呼び出し元は ErrValidation に写す）。
func (tt TransitionTarget) ResolveForReplan(table []Transition, preceding Status) (Status, error) {
	if tt.IfReplan == NoStatus {
		return "", fmt.Errorf("core: this transition has no replan target")
	}
	if _, err := tt.Resolve(table, preceding); err != nil {
		return "", err
	}
	for _, s := range replanSources {
		if s == preceding {
			return tt.IfReplan, nil
		}
	}
	return "", fmt.Errorf("core: replan is not allowed for a hold raised from %q", preceding)
}

// Transition は遷移表1行分。ID は docs/features/m1-core.md の表番号（T1〜T24）を指す。
// T11 は遷移元が5つあるため、物理的には ID="T11" の行が5つ存在する。
type Transition struct {
	ID                   string
	From                 Status
	Op                   Operation
	Target               TransitionTarget
	RequiresVerification bool
	// Restricted が true の行は、専用の core の書き込みだけが使う（T18・T20〜T22・T24）。Lookup・OutgoingFrom・IsTerminal には現れず、
	// LookupRestricted だけが引く。通常の操作から見た状態の終端（完了）は変わらない。
	Restricted bool
}

// Table は遷移表 T1〜T24 の正本。docs/features/m1-core.md §状態機械 の
// 遷移表と1対1に対応する（T11 は遷移元5つに展開して5行として持つ）。
// この表に無い（状態, 操作）の組はすべて不可（Lookup が ok=false を返す）。
var Table = []Transition{
	{ID: "T1", From: NoStatus, Op: OpCreate, Target: TransitionTarget{Fixed: StatusUnclassified}},
	{ID: "T2", From: StatusUnclassified, Op: OpClassify, Target: TransitionTarget{Fixed: StatusClassified}},
	{ID: "T3", From: StatusClassified, Op: OpPlan, Target: TransitionTarget{Fixed: StatusAwaitingPlanApproval}},
	{ID: "T4", From: StatusAwaitingPlanApproval, Op: OpPlan, Target: TransitionTarget{Fixed: StatusAwaitingPlanApproval}},
	{ID: "T5", From: StatusAwaitingPlanApproval, Op: OpApprove, Target: TransitionTarget{Fixed: StatusInProgress}, RequiresVerification: true},
	{ID: "T6", From: StatusAwaitingPlanApproval, Op: OpReject, Target: TransitionTarget{Fixed: StatusClassified}, RequiresVerification: true},
	{ID: "T7", From: StatusInProgress, Op: OpSubmit, Target: TransitionTarget{Fixed: StatusVerifying}},
	{ID: "T8", From: StatusVerifying, Op: OpVerifyMet, Target: TransitionTarget{Fixed: StatusAwaitingCompletionApproval}},
	{ID: "T9", From: StatusVerifying, Op: OpVerifyNotMet, Target: TransitionTarget{Fixed: StatusInProgress}},
	{ID: "T10", From: StatusVerifying, Op: OpVerifyUncertain, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	{ID: "T11", From: StatusUnclassified, Op: OpHold, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	{ID: "T11", From: StatusClassified, Op: OpHold, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	// 計画の承認待ちから入れるのは種類が親が直接行う保留だけ（insertHoldKind が検査する。承認待ちの計画は残り、
	// 回答で計画の承認待ちへ戻る。完了確認待ちからは入れない）。
	{ID: "T11", From: StatusAwaitingPlanApproval, Op: OpHold, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	{ID: "T11", From: StatusInProgress, Op: OpHold, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	{ID: "T11", From: StatusVerifying, Op: OpHold, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	// 対応待ちからの行は、保留を課題に重ねる（課題の状態は対応待ちのまま、版は進める）。表はストアを読まない。
	// 重ねられる条件（開いている保留がどれもタスクを止める保留・新しい保留が開いている保留の無い別のタスクを止める保留）は、
	// 保留の行を作る共通の所（insertHoldWithOptions）が同じ書き込みの中で確かめ、満たさなければ ErrInvalidTransition で断る。
	{ID: "T11", From: StatusAwaitingHuman, Op: OpHold, Target: TransitionTarget{Fixed: StatusAwaitingHuman}},
	{ID: "T12", From: StatusAwaitingHuman, Op: OpAnswer, Target: TransitionTarget{ReturnToPrecedingHoldStatus: true, IfReplan: StatusClassified}, RequiresVerification: true},
	{ID: "T13", From: StatusAwaitingCompletionApproval, Op: OpApprove, Target: TransitionTarget{Fixed: StatusDone}, RequiresVerification: true},
	{ID: "T14", From: StatusAwaitingCompletionApproval, Op: OpApproveHoldRelease, Target: TransitionTarget{Fixed: StatusDone}, RequiresVerification: true},
	// T15: 完了の差し戻し。進行中へ戻す。ただし、いまの完了確認待ちが親が直接行った完了（T17）で入ったもの
	// （challenge.completion_direct が真）なら、進行中ではなく対応待ちへ戻し、同じトランザクションで種類が
	// 親が直接行うの保留を新しく立てる（ExecuteApproval。#481）。戻り先が 2 つあるが遷移表の行は 1 つで、
	// 後者は IfCompletionDirect で表す。
	{ID: "T15", From: StatusAwaitingCompletionApproval, Op: OpReject, Target: TransitionTarget{Fixed: StatusInProgress, IfCompletionDirect: StatusAwaitingHuman, IfUsesIntegration: StatusClassified, IfCorrectionsNotInPlan: StatusClassified}, RequiresVerification: true},
	// T16: 取り下げ（docs/features/m4.5-learning-and-self-improvement.md S4。M45H13・M45H28）。
	// 完了以外の 7 状態から取り下げへ。取り下げから出る行は持たない（終端）。
	{ID: "T16", From: StatusUnclassified, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	{ID: "T16", From: StatusClassified, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	{ID: "T16", From: StatusAwaitingPlanApproval, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	{ID: "T16", From: StatusInProgress, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	{ID: "T16", From: StatusVerifying, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	{ID: "T16", From: StatusAwaitingCompletionApproval, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	{ID: "T16", From: StatusAwaitingHuman, Op: OpWithdraw, Target: TransitionTarget{Fixed: StatusWithdrawn}, RequiresVerification: true},
	// T17: 親が直接行った作業の完了の記録（docs/features/m1-core.md §状態機械。課題 #452）。対応待ちから
	// 完了確認待ちへ進む。遷移表の行は状態だけで決まるため、「開いている保留の種類が親が直接行う」ことと
	// 「成果物の参照が 1 件以上」は CompleteDirect が検査する（T12 の戻り先の検査と同じ位置づけ）。
	// 完了確認は T13・T14 のとおり本人確認つきで、この行は本人確認を要さない（submit・hold と同じ、エージェントの記録）。
	{ID: "T17", From: StatusAwaitingHuman, Op: OpCompleteDirect, Target: TransitionTarget{Fixed: StatusAwaitingCompletionApproval}},
	// T18: 本番反映のやり直しで完了の課題を検証中へ戻す（マージできない・検証の後に中身が取り込みだけでは済まない形で変わった）（#485。戻り先は core の見直し S3a で進行中から改めた）。本番反映のやり直し（ReopenChallengeForRelease）
	// だけが使う制限つきの行で、通常の操作の対象にならない。本人確認は要さない（エージェントの記録。戻す理由は
	// 本番反映の結果か、検証の後の中身の変更で、人の承認はやり直しの完了確認で受ける）。
	{ID: "T18", From: StatusDone, Op: OpReopenForRelease, Target: TransitionTarget{Fixed: StatusVerifying}, Restricted: true},
	// T19: 計画の問いへの、推奨と違う（か文の）答え。計画の承認待ちから分類済へ戻して計画を作り直させる
	// （差し戻し T6 と同じ経路）。本人確認つき。
	{ID: "T19", From: StatusAwaitingPlanApproval, Op: OpAnswerPlan, Target: TransitionTarget{Fixed: StatusClassified}, RequiresVerification: true},
	// T20: スーパーバイザーの手が、スーパーバイザー待ちの保留を閉じる。保留に入る直前の状態へ戻す（replan の手は、人の作り直しの回答と
	// 同じ先〔分類済〕）。本人確認は要さない（承認ではない。人の回答 T12 の本人確認つきの行と登録簿は変えない）。制限つきの行で、
	// 通常の操作（Lookup・OutgoingFrom）には現れない。通す実行は、スーパーバイザーの段の手の実行だけ（対象は supervisor_state が pending の保留）。
	{ID: "T20", From: StatusAwaitingHuman, Op: OpSupervisorResolve, Target: TransitionTarget{ReturnToPrecedingHoldStatus: true, IfReplan: StatusClassified}, Restricted: true},
	// T21: 仕様の文書の場所を付けた編集が、開いている下書きづくりの保留を閉じて、分類済へ戻す。本人確認は要さない（edit は
	// 本人確認の無い操作で、回答でも承認でもない）。制限つきの行で、通常の操作には現れない。
	{ID: "T21", From: StatusAwaitingHuman, Op: OpSpecDraftUnhold, Target: TransitionTarget{Fixed: StatusClassified}, Restricted: true},
	// T22: 委譲の前の確かめが通らずに立てた保留を、定義が直って確かめが通ったときに閉じる。保留に入る直前の状態へ戻す（ほかの開いている
	// 保留が残っていれば対応待ちのまま）。本人確認は要さない（回答でも承認でもない）。制限つきの行で、通常の操作には現れない。
	{ID: "T22", From: StatusAwaitingHuman, Op: OpFlowDefinitionUnhold, Target: TransitionTarget{ReturnToPrecedingHoldStatus: true}, Restricted: true},
	// T23: 提案の見送り（#1575。docs/features/proposal-pass.md）。「いまはやらないが、アイデアとして残す」。分類済へ戻し、同じ書き込みで
	// 優先度を P4 にする。本人確認つき。対象を提案に限る検査は ExecutePass が持つ。
	{ID: "T23", From: StatusAwaitingPlanApproval, Op: OpPass, Target: TransitionTarget{Fixed: StatusClassified}, RequiresVerification: true},
	// T24: 完了していない課題の SV の仮決めを直したとき、課題を分類済へ戻して計画を作り直させる（C-159 S2。docs/features/supervisor-provisional-decisions.md の決定 3）。
	// 遷移元は計画の承認待ち・進行中・検証中・完了確認待ちの 4 つ（遷移元ごとに 1 行）。分類済・未分類の課題は遷移させない（行を持たない）。
	// 仮決めの直し（CorrectProvisionalDecisionExpecting）だけが使う制限つきの行で、通常の操作（Lookup・OutgoingFrom）には現れず、
	// 差し戻し（T6・T15）の行は使わない（差し戻しの記録を作らない）。本人確認はこの行では求めない（直す口が仮決めの ID で受ける。
	// 行を本人確認つきにすると、遷移の入口が版・登録簿・経路 chat の印をもう一度照らし、chat の印を二重に使う）。
	{ID: "T24", From: StatusAwaitingPlanApproval, Op: OpProvisionalCorrect, Target: TransitionTarget{Fixed: StatusClassified}, Restricted: true},
	{ID: "T24", From: StatusInProgress, Op: OpProvisionalCorrect, Target: TransitionTarget{Fixed: StatusClassified}, Restricted: true},
	{ID: "T24", From: StatusVerifying, Op: OpProvisionalCorrect, Target: TransitionTarget{Fixed: StatusClassified}, Restricted: true},
	{ID: "T24", From: StatusAwaitingCompletionApproval, Op: OpProvisionalCorrect, Target: TransitionTarget{Fixed: StatusClassified}, Restricted: true},
}

// Lookup は (from, op) から遷移表の行を引く。表に無い組は ok=false を返す
// （表に無い遷移はすべて拒否する＝docs/features/m1-core.md §状態機械）。
func Lookup(from Status, op Operation) (Transition, bool) {
	for _, tr := range Table {
		if tr.From == from && tr.Op == op && !tr.Restricted {
			return tr, true
		}
	}
	return Transition{}, false
}

// LookupRestricted は (from, op) から制限つきの行（T18・T20〜T22・T24）を引く。通常の行は返さない。
func LookupRestricted(from Status, op Operation) (Transition, bool) {
	for _, tr := range Table {
		if tr.From == from && tr.Op == op && tr.Restricted {
			return tr, true
		}
	}
	return Transition{}, false
}

// OutgoingFrom は table の中で from を遷移元に持つ行（制限つきの行を除く）をすべて返す。
// AC-27（完了から出る遷移が無いこと）の検査や、将来の invalid_transition /
// terminal_state の判定（後続チケット）に使う。
func OutgoingFrom(table []Transition, from Status) []Transition {
	var out []Transition
	for _, tr := range table {
		if tr.From == from && !tr.Restricted {
			out = append(out, tr)
		}
	}
	return out
}

// HoldEntrySources は table の中で対応待ちへ遷移する行（T10・T11 相当）の
// 遷移元の集合を返す。T12（answer）の Resolve が妥当性検査に使う。
// From が NoStatus（T1 のような「遷移元が無い」行）の場合は対象から除く
// （fail-closed。T1 が誤って対応待ちを Target にする壊れたデータでも、
// 「遷移元なし」を保留の戻り先として受理しないようにする）。
func HoldEntrySources(table []Transition) []Status {
	seen := map[Status]bool{}
	var out []Status
	for _, tr := range table {
		if tr.From == NoStatus {
			continue
		}
		if tr.Target.ReturnToPrecedingHoldStatus {
			continue
		}
		if tr.Target.Fixed != StatusAwaitingHuman {
			continue
		}
		// 対応待ちから対応待ちへの行（T11 の保留を重ねる行）は、対応待ちへ入る道ではない。
		if tr.From == StatusAwaitingHuman {
			continue
		}
		if seen[tr.From] {
			continue
		}
		seen[tr.From] = true
		out = append(out, tr.From)
	}
	return out
}

// IsTerminal は、s が vocab に含まれる既知の状態であり、かつ table に s から
// 出る遷移が1つも無いことを返す（AC-27 相当。「完了」のような終端状態の判定を、
// 呼び出し側〈#10 の CLI 層〉に invalid_transition / terminal_state の
// 振り分けとして書かせず core 側に置く）。vocab に無い状態（破損したストアの値など）は fail-closed で
// false を返す（true にすると、未知状態がすべて「完了と同じ終端」として
// 扱われてしまう）。
func IsTerminal(table []Transition, vocab []StatusVocabEntry, s Status) bool {
	known := false
	for _, e := range vocab {
		if e.Code == s {
			known = true
			break
		}
	}
	if !known {
		return false
	}
	return len(OutgoingFrom(table, s)) == 0
}

// OperationForVerify は VerifyResult に対応する Operation（T8〜T10 のいずれか）を返す
// （設計書 §8.2 の写像）。CLI 層（#10）が `verify --result` の値から遷移表を
// 引く際、判断値と操作トークンの対応を core の外へ書かせないための変換点。
func OperationForVerify(r VerifyResult) (Operation, bool) {
	switch r {
	case VerifyResultMet:
		return OpVerifyMet, true
	case VerifyResultNotMet:
		return OpVerifyNotMet, true
	case VerifyResultUncertain:
		return OpVerifyUncertain, true
	default:
		return "", false
	}
}

// OperationForApprove は `approve`（holdRelease=false）/ `approve --hold-release`
// （holdRelease=true）に対応する Operation を返す。holdRelease=false は
// OpApprove（計画の承認待ちからは T5、完了確認待ちからは T13 として Lookup で
// 引ける）、holdRelease=true は OpApproveHoldRelease（完了確認待ちからは T14
// として引けるが、計画の承認待ちや不可逆操作の ID にはそもそも表に行が無い）を返す。
//
// --hold-release が計画の承認待ちの課題・不可逆操作の ID に指定された場合の
// usage_error（docs/features/m1-core.md §承認・§受入基準「不可逆操作と D12」）は、
// 遷移表の検査（Lookup の ok=false）では表現できない CLI 入力規則であり、core
// はその判定を担わない。CLI 層（#10）が、対象の種別・現在の状態を見て
// usage_error を判定してから core を呼ぶこと。
func OperationForApprove(holdRelease bool) Operation {
	if holdRelease {
		return OpApproveHoldRelease
	}
	return OpApprove
}
