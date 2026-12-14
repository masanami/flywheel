package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// このファイルは、完了確認（T13）と release の単独の承認の ① で、承認の対象の release ごとに PR の head を
// 取得し、承認の対象にできない release を理由つきで外す判定を持つ。CLI の approve と画面の完了確認
// （server）の両方がこの判定を使い、どの release を同時に承認するかを経路で変えない。
// GitHub は読まない（取得の口は呼び出し元が ReleaseHeadSources で渡す）。

// ReleaseExcludeReason は release を承認の対象から外す理由の名前（閉集合）。
type ReleaseExcludeReason string

// 外す理由の値。説明の文は Description。
const (
	ReleaseExcludeHeadUnavailable      ReleaseExcludeReason = "head_unavailable"
	ReleaseExcludeNotAPRURL            ReleaseExcludeReason = "not_a_pr_url"
	ReleaseExcludeRepoNotDeclared      ReleaseExcludeReason = "repo_not_declared"
	ReleaseExcludeVerifiedHeadMismatch ReleaseExcludeReason = "verified_head_mismatch"
	ReleaseExcludeMergedUnapproved     ReleaseExcludeReason = "merged_unapproved"
	// ReleaseExcludeUINotApprovable は、宣言の chat_approvable_operations が release を含まないので、画面の
	// 完了確認では release を承認しない（本番反映の保留つきの完了確認になる）ことを表す（CLI では使わない）。
	ReleaseExcludeUINotApprovable ReleaseExcludeReason = "ui_not_approvable"
)

// Description は要約に示す、理由の説明の文。
func (r ReleaseExcludeReason) Description() string {
	switch r {
	case ReleaseExcludeHeadUnavailable:
		return "参照の PR の head を GitHub から取得できませんでした"
	case ReleaseExcludeNotAPRURL:
		return "参照が GitHub の PR の URL ではありません"
	case ReleaseExcludeRepoNotDeclared:
		return "参照の PR のリポジトリが connectors.json の repos[].remote にありません"
	case ReleaseExcludeVerifiedHeadMismatch:
		return "検証の後に push されたコミットがあります（取得した head が J5 の検証の head と異なり、既定ブランチの取り込みだけで CI が通っているとは確かめられませんでした）"
	case ReleaseExcludeMergedUnapproved:
		return "承認していない head で既にマージされ、承認を取り消した release です（承認し直せません。差し戻しは reject <OP-ID>）"
	case ReleaseExcludeUINotApprovable:
		return "宣言（agent.json）の chat_approvable_operations に release が無いため、画面からは main マージを承認しません（ターミナルの approve で承認してください）"
	}
	return string(r)
}

// ReleaseDecision は release 1 件の ① の判定。Reason が空なら承認の対象で、Head が承認の記録に残す head。
type ReleaseDecision struct {
	Op     IrreversibleOperation
	Head   string
	Reason ReleaseExcludeReason
	// NoVerifiedHead は承認の対象で、検証の head の記録が無い（比較していない）。
	NoVerifiedHead bool
	// MergeIn は、取得した head が検証の head と異なるが、既定ブランチの取り込みだけで CI が通っていると判定して
	// 承認の対象にしたときの評価。② の core が自分で比較し直して確かめる。
	MergeIn *ReleaseHeadAssessment
	// Undeterminable は、検証の head と異なる head が取り込みだけとも中身の変更とも確かめられず（人間待ち）、人が根拠を見て
	// 承認できるものとして承認の対象にしたときの評価（単独の承認だけ）。
	Undeterminable *ReleaseHeadAssessment
	// Assessment は、検証の head と異なる head を評価した結果（外した理由が verified_head_mismatch のとき。評価できなければ nil）。
	Assessment *ReleaseHeadAssessment
	// FetchedHead は取得した PR の head（取得できなかった・取得していなければ空）。外した release でも入る。
	FetchedHead string
	// Detail は外した理由の根拠（評価の結果。無ければ空）。
	Detail string
}

// DecideReleases は ops（release）それぞれについて、外す理由か承認する head を決める。
// 判定の順は 直前の試行の結果が merged_unapproved か → PR の URL か → リポジトリが宣言（ws の connectors.json）にあるか →
// head の取得 → 検証の head との比較。verified は release の ID から最新の検証の head を返す（記録なしは ok=false）。
// mergedUnapproved は release の ID について、直前の試行の結果が merged_unapproved かを返す。allowHuman は単独の承認で、
// 取り込みだけか判定できない（人間待ち）の head を、人が根拠を見て承認できるものとして対象にするか。
func DecideReleases(ctx context.Context, ws string, src ReleaseHeadSources, ops []IrreversibleOperation, verified func(id string) (string, bool), mergedUnapproved func(id string) bool, allowHuman bool) ([]ReleaseDecision, error) {
	decl, err := LoadConnectorsDeclaration(ws)
	switch {
	case err == nil:
	case errors.Is(err, ErrConfigNotFound):
		// 宣言が無ければ、どのリポジトリも宣言に無い。
		decl = nil
	default:
		return nil, err
	}
	return decideReleases(ctx, decl, src, ops, verified, mergedUnapproved, allowHuman), nil
}

// decideReleases は DecideReleases の本体。decl は読み込み済みの宣言（nil なら、どのリポジトリも宣言に無い）。
func decideReleases(ctx context.Context, decl *ConnectorsDeclaration, src ReleaseHeadSources, ops []IrreversibleOperation, verified func(id string) (string, bool), mergedUnapproved func(id string) bool, allowHuman bool) []ReleaseDecision {
	declared := map[string]bool{}
	if decl != nil {
		for _, r := range decl.Repos {
			declared[strings.ToLower(r.Remote)] = true
		}
	}

	out := make([]ReleaseDecision, len(ops))
	var fetchOps []IrreversibleOperation
	var fetchIdx []int
	for i, op := range ops {
		out[i].Op = op
		if mergedUnapproved(op.ID) {
			out[i].Reason = ReleaseExcludeMergedUnapproved
			continue
		}
		if op.Ref == nil {
			out[i].Reason = ReleaseExcludeNotAPRURL
			continue
		}
		repo, _, ok := ParseReleasePullRequestRef(*op.Ref)
		switch {
		case !ok:
			out[i].Reason = ReleaseExcludeNotAPRURL
		case !declared[strings.ToLower(repo)]:
			out[i].Reason = ReleaseExcludeRepoNotDeclared
		default:
			fetchOps = append(fetchOps, op)
			fetchIdx = append(fetchIdx, i)
		}
	}
	if len(fetchOps) > 0 {
		heads := ResolveReleaseHeads(ctx, fetchOps, src.Checks)
		for j, h := range heads {
			i := fetchIdx[j]
			if h.HeadSHA == nil {
				out[i].Reason = ReleaseExcludeHeadUnavailable
				continue
			}
			out[i].Head = *h.HeadSHA
			out[i].FetchedHead = *h.HeadSHA
			v, ok := verified(out[i].Op.ID)
			if !ok {
				out[i].NoVerifiedHead = true
				continue
			}
			if v != out[i].Head {
				assessVerifiedHeadMismatch(ctx, src, &out[i], v, allowHuman)
			}
		}
	}
	return out
}

// DecideCompletionReleases は完了確認（保留なし）の ① の判定。p.PendingReleases が無ければ nil。
func DecideCompletionReleases(ctx context.Context, ws string, src ReleaseHeadSources, p *ApprovalPreview) ([]ReleaseDecision, error) {
	if len(p.PendingReleases) == 0 {
		return nil, nil
	}
	verified, forbidden := completionReleaseLookups(p)
	return DecideReleases(ctx, ws, src, p.PendingReleases, verified, forbidden, false)
}

// completionReleaseLookups は、完了確認の要約 p から、release の ID ごとの検証の head と、承認し直せないかを引く口を作る。
func completionReleaseLookups(p *ApprovalPreview) (verified func(id string) (string, bool), forbidden func(id string) bool) {
	return func(id string) (string, bool) {
			v, ok := p.VerifiedHeadSHAs[id]
			return v, ok
		}, func(id string) bool {
			return p.ReapprovalForbidden[id]
		}
}

// assessVerifiedHeadMismatch は、取得した head が検証の head（verified）と異なる release を評価する。
// 既定ブランチの取り込みだけで今の head の CI が通っていれば、評価した head を承認の対象にする（MergeIn）。
// そうでなければ外す。ただし allowHuman で、判定できない理由が人間待ちのときは承認の対象にする（Undeterminable）。
// どちらも core が ② で自分で比較し直して確かめる。ここでの判定は表示と、確かめる入力の組み立てにだけ使う。
func assessVerifiedHeadMismatch(ctx context.Context, src ReleaseHeadSources, d *ReleaseDecision, verified string, allowHuman bool) {
	a, err := AssessReleaseHead(ctx, src.Checks, src.Compare, *d.Op.Ref, verified)
	switch {
	case err != nil:
		d.Reason = ReleaseExcludeVerifiedHeadMismatch
		d.Detail = "検証の head と今の head の違いを調べられませんでした: " + err.Error()
	case a.HeadSHA == verified:
		// 取得し直す間に head が検証の head へ戻った。通常の承認。
		d.Head = verified
		d.FetchedHead = verified
	case a.MergeInApprovable():
		d.Head = a.HeadSHA
		d.FetchedHead = a.HeadSHA
		d.MergeIn = a
	case allowHuman && a.AcceptableByHuman():
		d.Head = a.HeadSHA
		d.FetchedHead = a.HeadSHA
		d.Undeterminable = a
	default:
		d.Reason = ReleaseExcludeVerifiedHeadMismatch
		d.Assessment = a
		d.Detail = describeHeadAssessment(a)
	}
}

// describeHeadAssessment は、検証の head と異なる head を承認の対象にできない根拠を 1 文で返す。
func describeHeadAssessment(a *ReleaseHeadAssessment) string {
	switch a.Change.Kind {
	case HeadChangeContentChanged:
		return "取り込み以外のコミットが入っています（" + a.Change.Detail + "）"
	case HeadChangeMergeInOnly:
		return fmt.Sprintf("既定ブランチの取り込みだけですが、今の head の CI が通っていません（チェック %d 件）", a.ChecksCount)
	default:
		return "取り込みだけか判定できませんでした（" + a.Change.Detail + "）"
	}
}

// ExcludeAllReleases は decisions のうち承認の対象のものを、理由 r で外した写しを返す（画面の承認で
// 宣言が release の承認を許さないとき）。
func ExcludeAllReleases(ds []ReleaseDecision, r ReleaseExcludeReason) []ReleaseDecision {
	out := make([]ReleaseDecision, len(ds))
	for i, d := range ds {
		if d.Reason == "" {
			d.Reason = r
			d.MergeIn, d.Undeterminable = nil, nil
		}
		out[i] = d
	}
	return out
}

// IncludedReleaseDecisions は承認の対象の判定だけを返す。
func IncludedReleaseDecisions(ds []ReleaseDecision) []ReleaseDecision {
	var out []ReleaseDecision
	for _, d := range ds {
		if d.Reason == "" {
			out = append(out, d)
		}
	}
	return out
}

// ExcludedReleaseDecisions は外した判定だけを返す。
func ExcludedReleaseDecisions(ds []ReleaseDecision) []ReleaseDecision {
	var out []ReleaseDecision
	for _, d := range ds {
		if d.Reason != "" {
			out = append(out, d)
		}
	}
	return out
}

// ReleaseHeadsOf は承認する組を ApprovalRequest.ReleaseHeads の形にする。
func ReleaseHeadsOf(ds []ReleaseDecision) []ReleaseHead {
	var out []ReleaseHead
	for _, d := range IncludedReleaseDecisions(ds) {
		h := d.Head
		out = append(out, ReleaseHead{Operation: d.Op, HeadSHA: &h})
	}
	return out
}

// ExcludedReleaseIDsOf は外した release の ID を ApprovalRequest.ExcludedReleaseIDs の形にする。
func ExcludedReleaseIDsOf(ds []ReleaseDecision) []string {
	var out []string
	for _, d := range ExcludedReleaseDecisions(ds) {
		out = append(out, d.Op.ID)
	}
	return out
}

// UIReleaseApprovable は、画面（経路 ui）の完了確認が release を同時に承認してよいか（宣言の
// chat_approvable_operations が release を含むか）を返す。宣言を読めなければ誤り。
func UIReleaseApprovable(ws string) (bool, error) {
	decl, err := LoadAgentDeclaration(ws)
	if err != nil {
		return false, err
	}
	return decl.ChatCanApprove(OperationKindRelease), nil
}
