package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは SV の仮決めのコマンド（docs/features/supervisor-provisional-decisions.md の S1）を持つ。
// `flywheel provisional list [--all]` は未確認（--all は確かめ済みを含む）を記録した順に返す読み取り。
// 一覧の --json は、最上位が配列（無ければ空の配列。受入基準のとおり。規約の例外で、topLevelArray で包む）。
// `flywheel provisional confirm <PD-ID>` は未確認の 1 件を認める（本人確認は `flywheel answer` と同じ）。

// runProvisionalList は `flywheel provisional list [--all]` の実装。本文は整えずにそのまま出す（制御文字だけは端末を壊さないよう逃がす）。
func runProvisionalList(a Args) (any, error) {
	all := a.Bools["all"]
	ds, err := a.Store.ListProvisionalDecisions(context.Background(), all)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	if all {
		return textOutput{json: topLevelArray{items: view.FromProvisionalDecisionsAll(ds)}, text: provisionalListText(ds, true)}, nil
	}
	return textOutput{json: topLevelArray{items: view.FromProvisionalDecisions(ds)}, text: provisionalListText(ds, false)}, nil
}

func provisionalListText(ds []core.ProvisionalDecision, withStatus bool) string {
	var b strings.Builder
	for _, d := range ds {
		head := fmt.Sprintf("%s\t%s\t%s\t%s", d.ID, d.ChallengeID, escapeControl(d.ChallengeTitle), d.Kind)
		if withStatus {
			head += "\t" + string(d.Status)
		}
		b.WriteString(head + "\n")
		for _, q := range d.Questions {
			b.WriteString("  問い: " + escapeControlKeepLines(q) + "\n")
		}
		b.WriteString("  決めたこと: " + escapeControlKeepLines(d.Decision) + "\n")
		for _, x := range d.Basis {
			b.WriteString("  根拠: " + escapeControl(x.Path) + "（" + escapeControl(x.Locator) + "）\n")
		}
	}
	return b.String()
}

// runProvisionalConfirm は `flywheel provisional confirm <PD-ID> [--relayed --session <s> --quote <q>]` の実装。
// 課題・タスク・委譲・保留の状態は変えない。確かめ済みの仮決めは誤りで、何も変えない。
func runProvisionalConfirm(a Args) (any, error) {
	id := a.Positional[0]
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	cur, err := a.Store.PrepareProvisionalConfirm(context.Background(), id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "次の仮決めを認めます（仕事の状態は変わりません）。\n  %s\t%s\t%s\t%s\n", cur.ID, cur.ChallengeID, escapeControl(cur.ChallengeTitle), cur.Kind)
	for _, q := range cur.Questions {
		sb.WriteString("  問い: " + escapeControlKeepLines(q) + "\n")
	}
	sb.WriteString("  決めたこと: " + escapeControlKeepLines(cur.Decision) + "\n")
	summary := sb.String()
	att, err := core.Verify(channelFor(a), verifier, summary, id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	d, err := a.Store.ConfirmProvisionalDecision(context.Background(), id, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.ProvisionalDecisionResponse{ProvisionalDecision: view.FromProvisionalDecisionWithStatus(*d)}, text: d.ID + "\t" + string(d.Status) + "\n"}, nil
}
