package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは `flywheel status`（Issue #14）の実コマンドを持つ。区分の判定
// （どの状態の課題・どの状態の不可逆操作がどの区分に属するか）は core.GetOverviewFor
// が行い、ここでは core.Overview を JSON／テキストへ整形するだけ（親要件チケット
// #4「CLI は core の公開 API だけを呼ぶ。区分の判定を internal/cli に書かない」）。

// runStatus は `flywheel status` の実装。読み取り専用（core.GetOverviewFor は状態・
// 作業ログを変えない）。
func runStatus(a Args) (any, error) {
	// 宣言は cycle と同じ読み込み・検査（core.CheckDeclarations）で確かめる。不備なら
	// config_invalid。agent.json はサイズの既定としても使う。
	decl, err := core.CheckDeclarations(a.Store.Workspace())
	if err != nil {
		return nil, mapCoreErr(err)
	}
	ctx := context.Background()
	ov, err := a.Store.GetOverviewFor(ctx, decl)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	// CI の完了を待っている課題は GitHub の現在の状態（GET だけ）から導く。検証中で PR を持つ課題が
	// 無ければ gh は呼ばれない。
	if ov.WaitingExternal, err = a.Store.ListWaitingExternal(ctx, newCheckSource(a.lookPath())); err != nil {
		return nil, mapCoreErr(err)
	}
	ov.BinaryCommit = binaryCommit(a)
	if ov.CycleWork, err = a.Store.CountCycleWorkInWorkspace(ctx, decl); err != nil {
		return nil, mapCoreErr(err)
	}
	if ov.Ingestable, err = statusIngestable(ctx, a); err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.FromOverview(ov),
		text: overviewText(ov),
	}, nil
}

// statusIngestable は取り込めるもの（ingestable）を読む。sources.json が無ければ items は空。上流を読めない
// （gh が無い等）ときは error に理由を入れ、status は失敗にしない。
func statusIngestable(ctx context.Context, a Args) (*core.Ingestable, error) {
	decl, err := core.LoadSourcesDeclaration(a.Store.Workspace())
	if err != nil {
		if errors.Is(err, core.ErrConfigNotFound) {
			return &core.Ingestable{Items: []core.IngestableItem{}}, nil
		}
		return nil, err
	}
	if len(decl.Sources) == 0 { // 取り込み元が無ければ上流の口を組み立てない（API と同じ。gh が無くても error にしない）
		return &core.Ingestable{Items: []core.IngestableItem{}}, nil
	}
	st, err := a.Store.ReadIngestableState(ctx)
	if err != nil {
		return nil, err
	}
	client, cerr := github.New(github.Options{Timeout: ingestGHTimeout, LookPath: a.lookPath()})
	if cerr != nil {
		return core.IngestableUnavailable(cerr), nil
	}
	return core.ResolveIngestable(ctx, st, decl.Sources, client), nil
}

// overviewText は --json 無しの status の表示。見出し「いま進められること」の下に、あなたを待っているもの
// （承認・回答・そのほかの操作）・取り込めるもの・サイクルを回すと進むもの・オーケストレーターの番・外を
// 待っているもの・承認済みの不可逆操作を出す。区分の判定は core が行う。
func overviewText(ov *core.Overview) string {
	var b strings.Builder
	commit := ov.BinaryCommit
	if commit == "" {
		commit = core.UnknownBuildValue
	}
	fmt.Fprintf(&b, "バイナリのコミット: %s\n", commit)
	fmt.Fprintf(&b, "いま進められること\n")
	for _, st := range ov.FailedIssueClosures {
		fmt.Fprintf(&b, "Issue クローズ失敗: %s %s (%s): %s\n  flywheel close-issue %s\n", st.Target, st.Title, st.URL, st.CloseError, st.Target)
	}

	var approvals, answers []core.Challenge
	for _, c := range ov.NeedsHumanChallenges {
		if c.Status == core.StatusAwaitingHuman {
			answers = append(answers, c)
		} else {
			approvals = append(approvals, c)
		}
	}
	// UI の 3 区分に合わせる: いま承認できない操作は「対応が進行中」、更新日時だけの変化は「確認用の通知」に分ける（#1484）。
	var approvableOps, blockedOps []core.IrreversibleOperation
	for _, op := range ov.NeedsHumanOperations {
		if op.Approvable() {
			approvableOps = append(approvableOps, op)
		} else {
			blockedOps = append(blockedOps, op)
		}
	}
	var discrepancies, notices []core.Discrepancy
	for _, d := range ov.Discrepancies {
		if d.NotificationOnly() {
			notices = append(notices, d)
		} else {
			discrepancies = append(discrepancies, d)
		}
	}
	other := len(approvableOps) + len(ov.NeedsHumanTriage) + len(ov.NeedsHumanSlots) + len(ov.NeedsHumanBudgetExhausted) + len(discrepancies)
	ingestable := 0
	if ov.Ingestable != nil {
		ingestable = len(ov.Ingestable.Items)
	}
	cycleWork := 0
	if ov.CycleWork != nil {
		cycleWork = ov.CycleWork.Total
	}
	// 画面の「何も無い」判定と揃える: 対応が進行中・確認用の通知・外を待っているものがあれば、何も無いとは言わない。
	if len(approvals)+len(answers)+other+ingestable+cycleWork+len(ov.FailedIssueClosures)+len(blockedOps)+len(notices)+len(ov.WaitingExternal)+len(ov.OperationQuestions) == 0 {
		fmt.Fprintf(&b, "いま進められるものはありません\n")
	}

	challengeSection := func(title string, cs []core.Challenge) {
		fmt.Fprintf(&b, "%s:\n", title)
		if len(cs) == 0 {
			fmt.Fprintf(&b, "  (なし)\n")
		}
		for _, c := range cs {
			label, _ := c.Status.Label()
			fmt.Fprintf(&b, "  %s\t%s\t%s\n", c.ID, label, c.Title)
			holds := ov.OpenHolds[c.ID]
			for _, h := range holds {
				title := ""
				if h.TaskTitle != "" {
					title = "\tタスク: " + escapeControl(h.TaskTitle)
				}
				fmt.Fprintf(&b, "    %s%s\n", h.HoldID, title)
				if q := firstLine(h.Question); q != "" {
					fmt.Fprintf(&b, "      問い: %s\n", escapeControl(q))
				}
				writeHoldOptions(&b, h.Options, "      ")
			}
			if len(holds) >= 2 {
				fmt.Fprintf(&b, "    開いている保留が %d 件あります。答える保留を指定してください: flywheel answer %s --hold <H-ID> --answer <回答>\n", len(holds), c.ID)
			}
		}
	}
	challengeSection("あなたの承認を待っているもの", approvals)
	challengeSection("あなたの回答を待っているもの", answers)
	if len(ov.OperationQuestions) > 0 {
		// 承認済みの反映の操作の上げる依頼が、検査の失敗で止まって答えを待っている（承認の行とは別。課題は完了のまま）。
		fmt.Fprintf(&b, "あなたの回答を待っている、上げる途中の問い:\n")
		for _, q := range ov.OperationQuestions {
			fmt.Fprintf(&b, "  %s\t%s\n", q.ChallengeID, escapeControl(q.ChallengeTitle))
			writeOperationQuestion(&b, q, "    ")
		}
	}
	fmt.Fprintf(&b, "スーパーバイザーが確認中: %d 件\n", len(ov.SupervisorCheckingChallenges))
	for _, c := range ov.SupervisorCheckingChallenges {
		label, _ := c.Status.Label()
		fmt.Fprintf(&b, "  %s\t%s\t%s\n", c.ID, label, c.Title)
	}

	if other > 0 {
		fmt.Fprintf(&b, "そのほかの、あなたの操作を待っているもの:\n")
		for _, op := range approvableOps {
			fmt.Fprintf(&b, "  %s\t%s\t%s\t%s%s\n", op.ID, op.ChallengeID, op.Kind, op.Summary, lastAttemptWord(op))
		}
		for _, tr := range ov.NeedsHumanTriage {
			fmt.Fprintf(&b, "  %s\t仕分け\t%s\t%s\n", tr.ChallengeID, tr.RunID, tr.Reason)
		}
		for _, sl := range ov.NeedsHumanSlots {
			fmt.Fprintf(&b, "  %s\t要確認のスロット\t%s\t%s\t%s\n", sl.SlotID, sl.Repo, sl.Path, sl.Reason)
		}
		for _, be := range ov.NeedsHumanBudgetExhausted {
			fmt.Fprintf(&b, "  %s\t予算切れ\t計画 v%d\t実装枠の残り %s USD\tレビュー対応枠の残り %s USD\n",
				be.ChallengeID, be.PlanVersion, strconv.FormatFloat(be.ImplRemainingUSD, 'f', -1, 64), strconv.FormatFloat(be.ReviewRemainingUSD, 'f', -1, 64))
		}
		for _, d := range discrepancies {
			if d.TaskID != "" {
				writeSourceChildDiscrepancy(&b, d)
				continue
			}
			kinds := make([]string, 0, len(d.Kinds))
			for _, k := range d.Kinds {
				kinds = append(kinds, string(k))
			}
			fmt.Fprintf(&b, "  %s\t食い違い\t%s", d.ChallengeID, strings.Join(kinds, ","))
			if d.OperationID != "" {
				fmt.Fprintf(&b, "\t%s", d.OperationID)
			}
			if len(d.ChallengeIDs) > 0 {
				fmt.Fprintf(&b, "\t%s", strings.Join(d.ChallengeIDs, ","))
			}
			b.WriteString("\n")
		}
	}
	if len(blockedOps) > 0 {
		fmt.Fprintf(&b, "対応が進行中（いまは承認できないもの）:\n")
		for _, op := range blockedOps {
			fmt.Fprintf(&b, "  %s\t%s\t%s\t%s\t%s\n", op.ID, op.ChallengeID, op.Kind, op.Summary, approvalBlockedReasonText(op.ApprovalBlockedReason))
		}
	}
	if len(notices) > 0 {
		fmt.Fprintf(&b, "確認用の通知:\n")
		for _, d := range notices {
			fmt.Fprintf(&b, "  %s\t取り込み元が更新されました\n", d.ChallengeID)
		}
	}

	fmt.Fprintf(&b, "取り込めるもの:\n")
	if ov.Ingestable != nil && ov.Ingestable.Error != nil {
		fmt.Fprintf(&b, "  (読めませんでした: %s)\n", *ov.Ingestable.Error)
	}
	if ingestable == 0 && (ov.Ingestable == nil || ov.Ingestable.Error == nil) {
		fmt.Fprintf(&b, "  (なし)\n")
	}
	if ov.Ingestable != nil {
		for _, it := range ov.Ingestable.Items {
			fmt.Fprintf(&b, "  #%d\t%s", it.Number, it.Title)
			if len(it.Children) > 0 {
				fmt.Fprintf(&b, "\t子 %d 件", len(it.Children))
			}
			fmt.Fprintf(&b, "\t%s\n", it.ExternalKey)
		}
	}

	if cycleWork > 0 {
		fmt.Fprintf(&b, "サイクルを回すと進むもの: %d 件\n", cycleWork)
	} else {
		fmt.Fprintf(&b, "サイクルを回すと進むもの: (なし)\n")
	}

	if len(ov.SpecDrafts) > 0 {
		fmt.Fprintf(&b, "下書きづくり:\n")
		for _, d := range ov.SpecDrafts {
			label := d.State.Label()
			if d.EndRecorded {
				label = "終わった（取り込み待ち）"
			}
			if d.Deferred {
				label += "（分類済へ戻ると進む）"
			}
			fmt.Fprintf(&b, "  %s\t%s\t%s\n", d.ChallengeID, label, escapeControl(d.Title))
		}
	}

	challengeSection("オーケストレーターの番", ov.ParentAgentChallenges)

	fmt.Fprintf(&b, "外を待っているもの:\n")
	if len(ov.WaitingExternal) == 0 {
		fmt.Fprintf(&b, "  (なし)\n")
	}
	for _, w := range ov.WaitingExternal {
		fmt.Fprintf(&b, "  %s\tチェックの完了待ち\t%s\n", w.ChallengeID, w.PRURL)
	}

	fmt.Fprintf(&b, "承認済みの不可逆操作:\n")
	if len(ov.ApprovedOperations) == 0 {
		fmt.Fprintf(&b, "  (なし)\n")
	}
	for _, op := range ov.ApprovedOperations {
		fmt.Fprintf(&b, "  %s\t%s\t%s\t%s%s\n", op.ID, op.ChallengeID, op.Kind, op.Summary, lastAttemptWord(op))
	}
	// 未確認の SV の仮決め（あなた待ちではない。確かめるまで残る）。無いときは何も出さない。
	if ov.ProvisionalPending > 0 {
		fmt.Fprintf(&b, "未確認の仮決め: %d 件（flywheel provisional list）\n", ov.ProvisionalPending)
	}
	return b.String()
}

// writeSourceChildDiscrepancy は、タスクが対応する取り込み元の子が上流で閉じた・無くなった行（#800）と、オーナーが対処に使う
// 既存の操作の案内を書く。タスクは自動で取りやめにせず待たせているので、取りやめるか続けるかはオーナーが決める。
func writeSourceChildDiscrepancy(b *strings.Builder, d core.Discrepancy) {
	word := "上流で子が無くなった"
	if len(d.Kinds) > 0 && d.Kinds[0] == core.DiscrepancyKindSourceChildClosed {
		word = "上流で子が閉じた"
	}
	kinds := make([]string, 0, len(d.Kinds))
	for _, k := range d.Kinds {
		kinds = append(kinds, string(k))
	}
	fmt.Fprintf(b, "  %s\t食い違い\t%s\tタスク %s\t%s: %s\n", d.ChallengeID, strings.Join(kinds, ","), d.TaskID, word, escapeControl(d.SourceKey))
	fmt.Fprintf(b, "    続けるなら: 上流で子を開き直してから flywheel ingest\n")
	fmt.Fprintf(b, "    タスクを外すなら: 保留への回答で計画を作り直す（flywheel answer %s --answer <回答> --replan。保留が無ければ先に flywheel hold %s --question <問い>）\n", d.ChallengeID, d.ChallengeID)
	fmt.Fprintf(b, "    課題ごとやめるなら: flywheel withdraw %s --reason <理由>\n", d.ChallengeID)
}

// approvalBlockedReasonText は、いま承認できない操作の理由の文（UI の文言と揃える）。
func approvalBlockedReasonText(r core.ApprovalBlockedReason) string {
	switch r {
	case core.ApprovalBlockedBeforeCompletion:
		return "完了確認の後に承認できます"
	case core.ApprovalBlockedMergedUnapproved:
		return "承認なしでmain マージされた後のため、承認し直せません"
	}
	return "いまは承認できません"
}

// lastAttemptWord は反映の操作の最後の試行の結果の語を、状況の行の末尾へ足す文字列（試行が無ければ空）にする。
func lastAttemptWord(op core.IrreversibleOperation) string {
	if op.Kind != core.OperationKindRelease || op.LastExecutionResult == nil {
		return ""
	}
	word := fmt.Sprintf("\t最後の試行: %s（%s）", *op.LastExecutionResult, lastAttemptLabel(op))
	// 失敗の上限（limit_reached）で取り消して承認待ちへ戻った操作だけ、人が一覧だけで理由を読めるよう、記録した詳細を足す
	// （画面の待ちの行と同じ範囲。委譲先の書いた理由など、ほかの結果の詳細は課題の詳細〔flywheel show〕に出し、状況には結果の語だけを出す）。
	if op.State == core.OperationStatePending && *op.LastExecutionResult == core.ExecutionResultLimitReached &&
		op.LastExecutionDetail != nil && *op.LastExecutionDetail != "" {
		word += "\t理由: " + escapeControl(*op.LastExecutionDetail)
	}
	return word
}

// checksNotStartedLabel は、取り込みで動いた先頭のチェックが、上限を超えても始まらない待ち（flywheel#1922）の語。
// チェックの完了を待っているのではなく、人がチェックを起動するのを待っていることを書く。
const checksNotStartedLabel = "取り込みで動いた先頭のチェックが始まっていない。PR のブランチで CI を手で起動すると、通った後に承認し直さずに進む"

// lastAttemptLabel は反映の操作の最後の試行の結果の語（チェックが始まらない待ちは、その旨の語）。
func lastAttemptLabel(op core.IrreversibleOperation) string {
	if core.ReleaseChecksNotStarted(op) {
		return checksNotStartedLabel
	}
	return view.ExecutionResultLabel(*op.LastExecutionResult)
}
