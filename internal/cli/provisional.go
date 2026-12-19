package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは SV の仮決めのコマンド（docs/features/supervisor-provisional-decisions.md の S1）を持つ。
// `flywheel provisional list [--all]` は未確認の見てほしいもの（--all は記録だけのものと確かめ済みを含む全部）を記録した順に返す読み取り。
// 見出し行の末尾が区分（review・record_only）で、要約・理由・ほかの案の行が付く。
// 一覧の --json は、最上位が配列（無ければ空の配列。受入基準のとおり。規約の例外で、topLevelArray で包む）。
// `flywheel provisional confirm <PD-ID>` は未確認の 1 件を認める（本人確認は `flywheel answer` と同じ）。
// `flywheel provisional correct <PD-ID> --text <直しの文>` は未確認の 1 件を直す（S2。本人確認は confirm と同じ。
// 完了した課題は直しの課題を作り、取り下げた課題は記録だけを残す）。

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
		head += "\t" + string(d.ReviewClass)
		b.WriteString(head + "\n")
		b.WriteString("  要約: " + escapeControl(d.Summary) + "\n")
		if d.Reason != "" {
			b.WriteString("  理由: " + escapeControlKeepLines(d.Reason) + "\n")
		}
		for _, alt := range d.Alternatives {
			b.WriteString("  ほかの案: " + escapeControlKeepLines(alt) + "\n")
		}
		for _, q := range d.Questions {
			b.WriteString("  問い: " + escapeControlKeepLines(q) + "\n")
		}
		b.WriteString("  決めたこと: " + escapeControlKeepLines(d.Decision) + "\n")
		for _, x := range d.Basis {
			b.WriteString("  根拠: " + escapeControl(x.Path) + "（" + escapeControl(x.Locator) + "）\n")
		}
		if d.CorrectionText != nil {
			b.WriteString("  直し: " + escapeControlKeepLines(*d.CorrectionText) + "\n")
			if d.CorrectionChallengeID != nil {
				b.WriteString("  直しの課題: " + *d.CorrectionChallengeID + "\n")
			}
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

// runProvisionalCorrect は `flywheel provisional correct <PD-ID> --text <直しの文> [--relayed --session <s> --quote <q>]` の実装。
// 空白だけの文・確かめ済み・直し済み・在らない ID・対応待ち（開いている保留がある）の課題・作業している契約の実行がある課題は、
// 端末で確認を聞く前に誤りにして何も変えない。
func runProvisionalCorrect(a Args) (any, error) {
	id := a.Positional[0]
	text := a.Values["text"]
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	cur, effect, err := a.Store.PrepareProvisionalCorrect(context.Background(), id, text)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "次の仮決めを直します。\n  %s\t%s\t%s\t%s\n", cur.ID, cur.ChallengeID, escapeControl(cur.ChallengeTitle), cur.Kind)
	for _, q := range cur.Questions {
		sb.WriteString("  問い: " + escapeControlKeepLines(q) + "\n")
	}
	sb.WriteString("  決めたこと: " + escapeControlKeepLines(cur.Decision) + "\n")
	sb.WriteString("  直し: " + escapeControlKeepLines(text) + "\n")
	switch effect {
	case core.ProvisionalCorrectionNewChallenge:
		sb.WriteString("  完了した課題なので、新しい課題「" + escapeControl(cur.ChallengeTitle) + "の直し（" + cur.ID + "）」を未分類で作ります（元の課題は変わりません）。\n")
	case core.ProvisionalCorrectionNone:
		sb.WriteString("  取り下げた課題なので、直しの記録だけを残します（課題は変わりません）。\n")
	case core.ProvisionalCorrectionReplan:
		sb.WriteString("  完了していない課題なので、計画を作り直します（計画の承認待ち・進行中・検証中・完了確認待ちの課題は分類済へ戻し、分類済ならそのままにします）。" +
			"待っている計画の承認・完了の確認は、差し戻しの記録を作らずに閉じ、未実行のmain マージは取り下げます。\n")
	}
	att, err := core.Verify(channelFor(a), verifier, sb.String(), id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	d, err := a.Store.CorrectProvisionalDecisionExpecting(context.Background(), id, text, effect, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	line := d.ID + "\t" + string(d.Status)
	if d.CorrectionEffect != nil {
		line += "\t" + string(*d.CorrectionEffect)
	}
	if d.CorrectionChallengeID != nil {
		line += "\t" + *d.CorrectionChallengeID
	}
	return textOutput{json: view.FromProvisionalDecisionWithStatus(*d), text: line + "\n"}, nil
}
