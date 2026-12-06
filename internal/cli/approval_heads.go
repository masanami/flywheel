package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは approve の ① で、承認の対象の release ごとの判定（core.DecideReleases。CLI と画面の完了の承認が
// 共用する）を呼び、要約の行と JSON の形へ写す。

// releaseDecision・excludeReason は core の判定の型の別名（判定は core が持つ）。
type (
	releaseDecision = core.ReleaseDecision
	excludeReason   = core.ReleaseExcludeReason
)

const reasonVerifiedHeadMismatch = core.ReleaseExcludeVerifiedHeadMismatch

// resolveReleaseDecisions は core.DecideReleases を CLI の取得の口で呼ぶ。
func resolveReleaseDecisions(ctx context.Context, lp lookPathFunc, ws string, ops []core.IrreversibleOperation, verified func(id string) (string, bool), mergedUnapproved func(id string) bool, allowHuman bool) ([]releaseDecision, error) {
	src := core.ReleaseHeadSources{Checks: newCheckSource(lp), Compare: newCompareSource(lp)}
	ds, err := core.DecideReleases(ctx, ws, src, ops, verified, mergedUnapproved, allowHuman)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return ds, nil
}

func includedReleases(ds []releaseDecision) []releaseDecision {
	return core.IncludedReleaseDecisions(ds)
}

func excludedReleases(ds []releaseDecision) []releaseDecision {
	return core.ExcludedReleaseDecisions(ds)
}

// coreReleaseHeads は承認する組を core.ApprovalRequest.ReleaseHeads の形にする。
func coreReleaseHeads(ds []releaseDecision) []core.ReleaseHead { return core.ReleaseHeadsOf(ds) }

func excludedIDs(ds []releaseDecision) []string { return core.ExcludedReleaseIDsOf(ds) }

// shortHead は head の先頭 12 文字。
func shortHead(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// writeReleaseHeadLines は完了の承認の要約へ、承認の対象の release ごとの head（短縮形・完全形）と、
// 外した release の理由（名前と説明の文）を書く。
func writeReleaseHeadLines(b *strings.Builder, ds []releaseDecision) {
	for _, d := range includedReleases(ds) {
		// 完全形は他の文字の無い単独の行に置く（コピー・ダブルクリックで SHA だけを取れるように）。
		fmt.Fprintf(b, "  %s の head（短縮形 %s。完全形は次の行）\n", d.Op.ID, shortHead(d.Head))
		fmt.Fprintf(b, "%s\n", d.Head)
		if d.NoVerifiedHead {
			b.WriteString("  ※検証の head の記録が無いため、比較していません\n")
		}
		if d.MergeIn != nil {
			writeHeadChangeLines(b, "  ", d.MergeIn)
		}
	}
	for _, d := range excludedReleases(ds) {
		fmt.Fprintf(b, "  %s は同時に承認されません（未承認のまま残ります）: %s（%s）\n", d.Op.ID, d.Reason, d.Reason.Description())
		if d.Detail != "" {
			fmt.Fprintf(b, "    根拠: %s\n", escapeControl(d.Detail))
		}
	}
}

// completionReleaseDecisions は完了の承認（--hold-release なし）の ① の判定。承認の対象の release が
// 無ければ nil。
func completionReleaseDecisions(ctx context.Context, a Args, p *core.ApprovalPreview) ([]releaseDecision, error) {
	if len(p.PendingReleases) == 0 {
		return nil, nil
	}
	return resolveReleaseDecisions(ctx, a.lookPath(), a.Store.Workspace(), p.PendingReleases, func(id string) (string, bool) {
		v, ok := p.VerifiedHeadSHAs[id]
		return v, ok
	}, func(id string) bool {
		return p.ReapprovalForbidden[id]
	}, false)
}

// operationReleaseDecision は release の単独の承認の ① の判定。外す理由があれば upstream_unavailable
// （終了コード 1。詳細に理由の名前）。release 以外では nil を返す。
func operationReleaseDecision(ctx context.Context, a Args, p *core.OperationApprovalPreview) (*releaseDecision, error) {
	if p.Kind != core.OperationKindRelease {
		return nil, nil
	}
	op := core.IrreversibleOperation{ID: p.OperationID, Kind: p.Kind, Summary: p.Summary, Ref: p.Ref}
	ds, err := resolveReleaseDecisions(ctx, a.lookPath(), a.Store.Workspace(), []core.IrreversibleOperation{op}, func(string) (string, bool) {
		if p.VerifiedHeadSHA == nil {
			return "", false
		}
		return *p.VerifiedHeadSHA, true
	}, func(string) bool {
		// 単独の承認の merged_unapproved は core が ① で拒否する（rejectReapproval）。
		return false
	}, true)
	if err != nil {
		return nil, err
	}
	d := ds[0]
	if d.Reason != "" {
		// 課題が完了で、検証の後に取り込み以外の変更が入った（または履歴が書き換わった）release は、承認できないだけでなく、
		// 課題を検証中へ戻して検証し直す道がある（#485）。戻すかの判定は core が自分で比較して行う（AssessReleaseReopen）。
		// ここは core に「戻すべきか」を聞いて、戻すと答えられたときに戻す入口を呼ぶだけ。
		// 欄からは戻さない（戻す書き込みは core が欄の印の検査と発言の記録を持たない）。理由の案内だけを返す。
		if d.Reason == reasonVerifiedHeadMismatch && p.ChallengeStatus == core.StatusDone && a.Chat == nil {
			src := headSources(a)
			as, err := a.Store.AssessReleaseReopen(ctx, p.OperationID, src)
			if err != nil {
				return nil, mapCoreErr(err)
			}
			if as.Verdict == core.ReleaseReopenRequired {
				res, err := a.Store.ReopenChallengeForRelease(ctx, core.ChannelCLI, core.ReopenForReleaseInput{OperationID: p.OperationID, Reason: core.ReopenReasonContentChanged, Sources: src, ContractSources: reopenContractSources(a)})
				if err != nil {
					return nil, mapCoreErr(err)
				}
				if res.Reopened {
					return nil, newReleaseNotApprovableError(fmt.Sprintf(
						"%s を承認の対象にできません: %s（%s）。課題 %s を完了から検証中へ戻し、本番反映を %s に置き換えました（%s は取り下げました）。"+
							"検証をやり直し、完了の承認で %s を承認してください",
						p.OperationID, d.Reason, d.Detail, res.ChallengeID, res.NewOperationID, res.ClosedOperationID, res.NewOperationID))
				}
			}
		}
		msg := fmt.Sprintf("%s を承認の対象にできません: %s（%s）", p.OperationID, d.Reason, d.Reason.Description())
		if a.Chat != nil && d.Reason == reasonVerifiedHeadMismatch && p.ChallengeStatus == core.StatusDone {
			msg += "。課題を検証中へ戻す操作は対話の欄からは行えません。ターミナルで同じ承認を実行してください"
		}
		if d.Detail != "" {
			msg += "。根拠: " + d.Detail
		}
		return nil, newReleaseNotApprovableError(msg)
	}
	return &d, nil
}

// headSources は core が release の head を自分で評価するための取得の口（比較の結果は core が確かめる）。
func headSources(a Args) core.ReleaseHeadSources {
	return core.ReleaseHeadSources{Checks: newCheckSource(a.lookPath()), Compare: newCompareSource(a.lookPath())}
}

func operationHeadLines(d *releaseDecision, chat bool) string {
	if d == nil {
		return ""
	}
	var b strings.Builder
	// 完全形は他の文字の無い単独の行に置く。
	fmt.Fprintf(&b, "head:         %s（短縮形。完全形は次の行）\n", shortHead(d.Head))
	fmt.Fprintf(&b, "%s\n", d.Head)
	if d.NoVerifiedHead {
		b.WriteString("              ※検証の head の記録が無いため、比較していません\n")
	}
	if d.MergeIn != nil {
		writeHeadChangeLines(&b, "              ", d.MergeIn)
	}
	if d.Undeterminable != nil {
		writeHeadChangeLines(&b, "              ", d.Undeterminable)
		if chat {
			b.WriteString("              ※承認すると、取り込みだけと確かめないまま、この head を承認します。承認せず課題を検証中へ戻して検証し直すなら、この確認を中止して、ターミナルで行ってください（対話の欄からは戻せません）\n")
		} else {
			fmt.Fprintf(&b, "              ※承認すると、取り込みだけと確かめないまま、この head を承認します。承認せず課題を検証中へ戻して検証し直すなら、この確認を中止して approve %s --reopen を実行してください\n", d.Op.ID)
		}
	}
	return b.String()
}

// writeHeadChangeLines は、検証の後に動いた release の head の評価を要約へ書く: 検証の head・今の head・
// 判定・後から入ったコミットの一覧・取り込みのマージが直した差分。
func writeHeadChangeLines(b *strings.Builder, indent string, a *core.ReleaseHeadAssessment) {
	switch a.Change.Kind {
	case core.HeadChangeMergeInOnly:
		ci := "今の head の CI は通っています"
		if !a.ChecksPassed {
			ci = "今の head の CI は通っていません"
		}
		fmt.Fprintf(b, "%s※検証の後に、既定ブランチの取り込みだけが入っています（%s）。検証の head と異なる head を承認します\n", indent, ci)
	case core.HeadChangeContentChanged:
		fmt.Fprintf(b, "%s※検証の後に、取り込み以外の変更が入っています（%s）\n", indent, escapeControl(a.Change.Detail))
	default:
		fmt.Fprintf(b, "%s※検証の後に head が動きましたが、取り込みだけか判定できませんでした（%s）\n", indent, escapeControl(a.Change.Detail))
	}
	fmt.Fprintf(b, "%s検証の head: %s（短縮形。完全形は次の行）\n%s\n", indent, shortHead(a.VerifiedHead), a.VerifiedHead)
	fmt.Fprintf(b, "%s今の head:   %s\n", indent, shortHead(a.HeadSHA))
	if len(a.Change.Commits) > 0 {
		fmt.Fprintf(b, "%s検証の後に入ったコミット（%d 件）:\n", indent, len(a.Change.Commits))
		for _, c := range a.Change.Commits {
			fmt.Fprintf(b, "%s  - %s [%s] %s\n", indent, shortHead(c.SHA), commitRoleLabel(c.Role), escapeControl(c.Subject))
		}
	}
	for _, fix := range a.Change.ConflictFixes {
		if len(fix.Files) == 0 {
			fmt.Fprintf(b, "%s取り込みのマージ %s: 検証した版と既定ブランチ側の両方と異なるファイルはありません（コンフリクトを直した差分なし）\n", indent, shortHead(fix.MergeCommit))
			continue
		}
		fmt.Fprintf(b, "%s取り込みのマージ %s が、検証した版と既定ブランチ側の両方と異なる形にしたファイル（コンフリクトを直した差分。検証した版からの差分）:\n", indent, shortHead(fix.MergeCommit))
		for _, f := range fix.Files {
			fmt.Fprintf(b, "%s  ファイル: %s\n", indent, escapeControl(f.Filename))
			if f.PatchUnavailable {
				fmt.Fprintf(b, "%s    （上流が差分を返しませんでした。GitHub の比較で確かめてください）\n", indent)
				continue
			}
			b.WriteString(indentLines(escapeControlKeepLines(f.Patch), indent+"    "))
			if !strings.HasSuffix(f.Patch, "\n") {
				b.WriteString("\n")
			}
		}
	}
}

// commitRoleLabel は検証の後に入ったコミットの役割の表示名。
func commitRoleLabel(r core.CommitRole) string {
	switch r {
	case core.CommitRoleMergeIn:
		return "取り込みのマージ"
	case core.CommitRoleDefaultBranch:
		return "既定ブランチ側"
	case core.CommitRolePRChange:
		return "PR 側の変更"
	}
	return string(r)
}

func releaseViews(ds []releaseDecision) (approved []view.ApprovedRelease, excluded []view.ExcludedRelease) {
	for _, d := range includedReleases(ds) {
		ar := view.ApprovedRelease{OperationID: d.Op.ID, HeadSHA: d.Head}
		if d.MergeIn != nil {
			hc := view.FromReleaseHeadAssessment(d.MergeIn)
			ar.MergeIn = &hc
		}
		approved = append(approved, ar)
	}
	for _, d := range excludedReleases(ds) {
		excluded = append(excluded, view.ExcludedRelease{OperationID: d.Op.ID, Reason: string(d.Reason), Detail: d.Detail})
	}
	return approved, excluded
}
