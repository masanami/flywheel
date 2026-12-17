package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは、判断の操作を受け付けたときの応答の知らせ（view.OperationNotice）の文を作る
// （docs/features/operation-feedback.md 機能要件 1・5）。判定と数えはストアを読むので、ワークスペースの借りを返す前に
// probeNotice で行い、サイクルを起動した結果で決まる文は、起動の後に buildNotice で組み立てる。

// noticeOp は知らせの対象の操作。
type noticeOp int

const (
	noticePlanApprove noticeOp = iota
	noticePlanReject
	noticeProposalAdopt
	noticeProposalPass
	noticeCompletionApprove
	noticeCompletionHold
	noticeCompletionReject
	noticeAnswer
)

// 知らせの文（機能要件 1 の 2 つの表）。
const (
	needsStartSetting     = "setting"
	needsStartUnavailable = "unavailable"

	nextRunning         = "走っているサイクルが続きを進めます。"
	nextNoWork          = "いま進められるものが無いので、サイクルは始めていません。"
	nextSetting         = "サイクルを自動で始めない設定なので、この操作だけでは進みません。"
	nextReleaseStarted  = "承認した main マージを始めました。"
	nextUnavailable     = "サイクルを始められませんでした。"
	nextAnswerContinue  = "答えを踏まえて、続きを進めます。"
	nextPassKept        = "優先度を P4 に下げて、置いておきます。"
	releaseFailedPrefix = "承認した main マージを始められませんでした。"
)

// noticeProbe は、ストアを読んで先に決めておく材料。
type noticeProbe struct {
	title string
	// proposal は計画の承認・却下の対象が提案か。
	proposal bool
	// openQuestions は回答の後に残っている、答えも閉じもされていない問いの数（回答のときだけ読む）。
	openQuestions int
	// autoOff は宣言の auto_cycle が偽と分かったこと。autoCycleUnknown は agent.json を読めなかったこと。
	autoOff bool
	// hypothetical は auto_cycle が偽のとき、自動で始める設定だったとしたらどうなるか（hypOK が偽なら判定できなかった）。
	hypothetical core.CycleStartReason
	hypOK        bool
}

// probeNotice は課題 id の題名と、必要な数え・判定を読む。読めないものは、文を作るときに安全な側（題名は課題の ID、
// 自動で始めない設定の判定は進まない知らせ）へ倒れるように残す。trigger が空なら、サイクルに関わらない操作（見送り）。
func probeNotice(ctx context.Context, st *core.Store, id, trigger string, countQuestions bool) noticeProbe {
	p := noticeProbe{title: id}
	if d, err := st.GetChallengeWithoutReap(ctx, id); err == nil && strings.TrimSpace(d.Title) != "" {
		p.title = d.Title
	}
	if countQuestions {
		if n, err := st.CountOpenQuestions(ctx, id); err == nil {
			p.openQuestions = n
		}
	}
	if trigger == "" {
		return p
	}
	agent, err := core.LoadAgentDeclaration(st.Workspace())
	if err != nil || agent.AutoCycle {
		return p
	}
	p.autoOff = true
	// 設定を除いた同じ判定。ほかの宣言の誤りなどで判定できなければ hypOK は偽のまま。
	full, err := core.CheckDeclarations(st.Workspace())
	if err != nil {
		return p
	}
	side, err := st.CycleSideAfterOperation(ctx, trigger, id)
	if err != nil {
		return p
	}
	if side == core.CycleSideNone {
		p.hypothetical, p.hypOK = core.CycleStartNoWork, true
		return p
	}
	if reason, err := st.CheckCycleStartIgnoringAutoCycle(ctx, full, side); err == nil {
		p.hypothetical, p.hypOK = reason, true
	}
	return p
}

// noticeInput は文を作る材料。
type noticeInput struct {
	op    noticeOp
	probe noticeProbe
	cycle view.CycleStart
	// option は回答で選んだ選択肢の語。
	option string
	// releaseApproved は完了の承認で、main マージも同時に承認したか。
	releaseApproved bool
	// runningReleases は完了の差し戻しで止められなかった main マージ。
	runningReleases []string
}

func (in noticeInput) done() string {
	x := "「" + in.probe.title + "」"
	switch in.op {
	case noticePlanApprove:
		return x + "の計画を承認しました。"
	case noticePlanReject:
		return x + "の計画を却下しました。"
	case noticeProposalAdopt:
		return x + "の提案を採用しました。"
	case noticeProposalPass:
		return x + "の提案を見送りました。"
	case noticeCompletionApprove:
		if in.releaseApproved {
			return x + "の完了を承認しました。main マージも承認しました。"
		}
		return x + "の完了を承認しました。"
	case noticeCompletionHold:
		return x + "の完了を承認しました。main マージは承認していないので、保留のまま残っています。"
	case noticeCompletionReject:
		return x + "の完了を差し戻しました。"
	default:
		return x + "の問いに「" + in.option + "」で答えました。"
	}
}

// startedNext はサイクルを始めたときの、次にどうなるか。
func (in noticeInput) startedNext() string {
	switch in.op {
	case noticePlanApprove, noticeProposalAdopt:
		return "実装を始めます。"
	case noticePlanReject:
		return "計画を作り直します。"
	case noticeCompletionApprove:
		if in.releaseApproved {
			return "main マージを進めます。"
		}
		return "サイクルを始めました。"
	case noticeCompletionHold:
		return "サイクルを始めました。"
	case noticeCompletionReject:
		if in.cycle.Side == string(core.CycleSidePlan) {
			return "計画を作り直します。"
		}
		return "やり直しを始めます。"
	case noticeAnswer:
		return nextAnswerContinue
	}
	return ""
}

// buildNotice は応答の知らせを組み立てる。
func buildNotice(in noticeInput) view.OperationNotice {
	n := view.OperationNotice{Done: in.done(), Warnings: []string{}}
	if len(in.runningReleases) > 0 {
		n.Warnings = append(n.Warnings, fmt.Sprintf("実行中の main マージ（%s）は止めていないため、マージされることがあります。", strings.Join(in.runningReleases, ", ")))
	}
	if in.op == noticeProposalPass {
		n.Next = nextPassKept
		return n
	}
	// 承認した main マージを始められなかったとき: 理由を警告に入れ、next と needs_start は空にする。
	if r := in.cycle.ReleaseOnly; r != nil && r.ChallengeID != "" && r.Error != "" {
		n.Warnings = append(n.Warnings, releaseFailedPrefix+"（"+r.Error+"）")
		return n
	}
	// 続きを進める文（答えていない問いが残っていれば件数の文に替える）。
	cont := func(text string) string {
		if in.op == noticeAnswer && in.probe.openQuestions > 0 {
			return fmt.Sprintf("この課題には、答えていない問いがあと %d 件あります。", in.probe.openQuestions)
		}
		return text
	}
	// 進まない・始められなかった文は、件数の文の後ろに続ける。
	tail := func(text string) string {
		if in.op == noticeAnswer && in.probe.openQuestions > 0 {
			return cont("") + text
		}
		return text
	}
	// 起動の判定が見た設定に合わせる（判定の後に宣言が変わっても、実際の結果と食い違う案内にしない）。
	autoOff := in.probe.autoOff
	switch core.CycleStartReason(in.cycle.Reason) {
	case core.CycleStartDisabled:
		autoOff = true
	case core.CycleStartStarted, core.CycleStartAlreadyRunning, core.CycleStartNoWork:
		autoOff = false
	}
	if in.cycle.ReleaseOnly != nil {
		autoOff = true
	}
	if autoOff {
		switch {
		case in.cycle.ReleaseOnly != nil && in.cycle.ReleaseOnly.ChallengeID != "":
			n.Next = nextReleaseStarted
		case !in.probe.hypOK || in.cycle.ReleaseOnly != nil: // 判定できない（main マージの有無を調べられなかったときを含む）
			n.Next, n.NeedsStart = tail(nextSetting), needsStartSetting
		case in.probe.hypothetical == core.CycleStartAlreadyRunning:
			n.Next = cont(nextRunning)
		case in.probe.hypothetical == core.CycleStartNoWork:
			n.Next = cont(nextNoWork)
		default:
			n.Next, n.NeedsStart = tail(nextSetting), needsStartSetting
		}
		return n
	}
	switch core.CycleStartReason(in.cycle.Reason) {
	case core.CycleStartStarted:
		if in.op == noticeAnswer {
			n.Next = cont(in.startedNext())
		} else {
			n.Next = in.startedNext()
		}
	case core.CycleStartAlreadyRunning:
		n.Next = cont(nextRunning)
	case core.CycleStartNoWork:
		n.Next = cont(nextNoWork)
	case core.CycleStartUnavailable:
		n.Next, n.NeedsStart = tail(nextUnavailable), needsStartUnavailable
	}
	return n
}
