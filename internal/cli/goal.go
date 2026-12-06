package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは `flywheel goal list|add|edit|withdraw` の実装。足す・直す・取り下げるは本人確認つき（端末か --relayed。
// 対話の欄では印）で、要約の組み立てと core の呼び出しだけを行う。検査の規則と作業ログは core が持つ。

// runGoalList は `flywheel goal list [--status active|withdrawn|all]` の実装。既定は active。
func runGoalList(a Args) (any, error) {
	status := "active"
	if v, ok := a.Values["status"]; ok {
		status = strings.TrimSpace(v)
		if status != "all" {
			if _, ok := core.ParseGoalStatus(status); !ok {
				return nil, NewError(CodeUsageError, "--status は active・withdrawn・all のいずれかを指定してください")
			}
		}
	}
	gs, err := a.Store.ListGoals(context.Background(), core.GoalFilter{Status: status})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromGoalList(gs), text: goalListText(gs)}, nil
}

func goalListText(gs []core.Goal) string {
	var b strings.Builder
	for _, g := range gs {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", g.ID, g.Status, goalDueText(g.DueDate), escapeControl(g.Statement))
	}
	return b.String()
}

func goalDueText(d *string) string {
	if d == nil {
		return "期限なし"
	}
	return *d
}

// runGoalAdd は `flywheel goal add --statement <文> [--due <YYYY-MM-DD>] [--relayed …]` の実装。
func runGoalAdd(a Args) (any, error) {
	in := core.GoalInput{Statement: a.Values["statement"], DueDate: a.Values["due"]}
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	if err := core.PrepareGoalAdd(in); err != nil {
		return nil, mapCoreErr(err)
	}
	var b strings.Builder
	b.WriteString("次の目標を足します。\n")
	fmt.Fprintf(&b, "  目標: %s\n", escapeControl(strings.TrimSpace(in.Statement)))
	fmt.Fprintf(&b, "  期限: %s\n", goalDueText(optionalString(in.DueDate)))
	att, err := core.Verify(channelFor(a), verifier, b.String(), core.GoalAddAttestationTarget)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	g, err := a.Store.AddGoal(context.Background(), in, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromGoalResponse(*g), text: g.ID + "\n"}, nil
}

func optionalString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	s = strings.TrimSpace(s)
	return &s
}

// runGoalEdit は `flywheel goal edit <G-ID> [--statement <文>] [--due <YYYY-MM-DD>] [--clear-due] [--relayed …]` の実装。
// 直す項目は 1 つ以上必要（--due と --clear-due は同時に指定できない）。
func runGoalEdit(a Args) (any, error) {
	id := a.Positional[0]
	var e core.GoalEdit
	if v, ok := a.Values["statement"]; ok {
		e.Statement = &v
	}
	_, hasDue := a.Values["due"]
	if hasDue && a.Bools["clear-due"] {
		return nil, NewError(CodeUsageError, "--due と --clear-due は同時に指定できません")
	}
	if hasDue {
		v := a.Values["due"]
		e.DueDate = &v
	} else if a.Bools["clear-due"] {
		empty := ""
		e.DueDate = &empty
	}
	if e.Statement == nil && e.DueDate == nil {
		return nil, NewError(CodeUsageError, "直す項目（--statement・--due・--clear-due）を 1 つ以上指定してください")
	}
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	cur, err := a.Store.PrepareGoalEdit(context.Background(), id, e)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "目標 %s を直します。\n", cur.ID)
	fmt.Fprintf(&b, "  いまの目標: %s\n  いまの期限: %s\n", escapeControl(cur.Statement), goalDueText(cur.DueDate))
	if e.Statement != nil {
		fmt.Fprintf(&b, "  直した後の目標: %s\n", escapeControl(strings.TrimSpace(*e.Statement)))
	}
	if e.DueDate != nil {
		fmt.Fprintf(&b, "  直した後の期限: %s\n", goalDueText(optionalString(*e.DueDate)))
	}
	att, err := core.Verify(channelFor(a), verifier, b.String(), id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	g, err := a.Store.EditGoal(context.Background(), id, e, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromGoalResponse(*g), text: g.ID + "\n"}, nil
}

// runGoalWithdraw は `flywheel goal withdraw <G-ID> --reason <理由> [--relayed …]` の実装。記録は消さない。
func runGoalWithdraw(a Args) (any, error) {
	id := a.Positional[0]
	reason := a.Values["reason"]
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	cur, err := a.Store.PrepareGoalWithdraw(context.Background(), id, reason)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	summary := fmt.Sprintf("次の目標を取り下げます（記録は残ります）。\n  %s\t%s\n理由: %s\n", cur.ID, escapeControl(cur.Statement), escapeControl(reason))
	att, err := core.Verify(channelFor(a), verifier, summary, id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	g, err := a.Store.WithdrawGoal(context.Background(), id, reason, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromGoalResponse(*g), text: g.ID + "\n"}, nil
}

// runGoalLink は `flywheel goal link <C-ID> <G-ID> [--relayed …]`、runGoalUnlink は `flywheel goal unlink <C-ID> <G-ID> [--relayed …]` の実装。
// 課題と目標のつながりを付ける・外す。本人確認の対象は課題の ID。すでに付いている（付いていない）ときは何も書かずに成功する。
func runGoalLink(a Args) (any, error)   { return runGoalLinkOp(a, true) }
func runGoalUnlink(a Args) (any, error) { return runGoalLinkOp(a, false) }

func runGoalLinkOp(a Args, attach bool) (any, error) {
	cid, gid := a.Positional[0], a.Positional[1]
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	title, g, err := a.Store.PrepareChallengeGoal(context.Background(), cid, gid, attach)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	verb := "付けます"
	if !attach {
		verb = "外します"
	}
	summary := fmt.Sprintf("課題 %s（%s）に目標 %s（%s）を%s。\n", cid, escapeControl(title), g.ID, escapeControl(g.Statement), verb)
	att, err := core.Verify(channelFor(a), verifier, summary, cid)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	if attach {
		err = a.Store.AttachGoal(context.Background(), cid, gid, att)
	} else {
		err = a.Store.DetachGoal(context.Background(), cid, gid, att)
	}
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromChallengeGoalResponse(cid, gid, attach), text: cid + "\t" + gid + "\n"}, nil
}
