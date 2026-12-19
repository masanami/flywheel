package core

// このファイルは、完了の検証（J5）が「満たした」とした課題を、人の承認を待たずに完了へ進める口を持つ（flywheel#1975）。
//
// オーナーの決定（2026-12-14）: main へ入れる所は、機械の検査が通りレビューに重い指摘が無ければ人の承認なしで入れ、入れた後に知らせる。
// 完了の承認は省く。止める所は、本番へ届くバイナリの切り替えに寄せる。
//
// 行うことは、人が完了確認を承認したとき（T13）と同じ書き込み（ExecuteApproval）。課題を完了にし、その課題の main マージ（release）を、
// 検証した中身で承認済みにする。入れる操作そのもの（チェックの確かめ・委譲先への「入れてよい」・入った中身の照らし合わせ）は、今までどおり
// 反映の段が行う。承認の記録の経路は invoker・本人確認の方式は none で残る（人の承認と見分けられる）。
//
// 進めない（今までどおり完了確認待ちに残し、人の承認を待つ）とき:
//   - main マージのうち 1 件でも、検証した中身で承認できないものがある（先頭を読めない・宣言に無いリポジトリ・検証の後に中身が変わった・
//     承認し直せない）。一部だけを承認しない
//   - main マージに、検証した中身の記録が無い（何を確かめたかを照らせない）
//   - 計画にまだ入っていない直し（仮決めの直しのうち、計画を作り直す効果で、最新の計画より後のもの）が残っている。人の承認と同じく
//     完了を成立させず、人の確認に残す（差し戻せば計画を作り直せる）
//   - 書き込みが通らない（確かめた後に課題が動いた等）
//
// main マージ以外の不可逆操作（削除・外部への送信・その他）は承認しない（今までどおり、承認待ちのまま残る）。
// 未確認の見てほしいもの（仮決め）は、あっても止めない。経路 invoker の承認は仮決めの状態を変えず、一覧に未確認のまま残す（決定 17）。

import (
	"context"
	"errors"
)

// autoCompletionAttestation は、完了の検証の後に core が自分で完了へ進めるときの、承認の記録の出どころ。
// 経路 invoker・方式 none の組は、登録簿で「保留を外した完了確認」だけを受ける。公開の入口（Verify）はこの組を受けない。
func autoCompletionAttestation(actor, challengeID string) Attestation {
	return Attestation{actor: actor, channel: ChannelInvoker, verification: VerificationNone, target: challengeID}
}

// completeAfterVerification は、完了確認待ちの課題 id を、人の承認を待たずに完了へ進める。進めたら true。
// conn は検証の段が読んだ宣言（connectors.json）。進めない条件に当たったときは、何も書かず false（エラーにしない。課題は完了確認待ちのまま残る）。
func (s *Store) completeAfterVerification(ctx context.Context, id string, src ReleaseHeadSources, agent *AgentDeclaration, conn *ConnectorsDeclaration) (bool, error) {
	p, err := s.PrepareApproval(ctx, id)
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if p.Kind != ApprovalKindCompletion || p.CheckApprovable() != nil {
		return false, nil
	}
	// どの main マージを承認するかの決め方は、人の完了確認と同じ（リポジトリが宣言にあるかは、検証の段が読んだ宣言 conn で見る）。
	var ds []ReleaseDecision
	if len(p.PendingReleases) > 0 {
		verified, forbidden := completionReleaseLookups(p)
		ds = decideReleases(ctx, conn, src, p.PendingReleases, verified, forbidden, false)
	}
	for _, d := range ds {
		if d.Reason != "" || d.NoVerifiedHead {
			return false, nil
		}
	}
	actor, err := s.resolveActor()
	if err != nil {
		return false, err
	}
	_, _, err = s.ExecuteApproval(ctx, ApprovalRequest{
		ChallengeID:     p.ChallengeID,
		ExpectedVersion: p.Version,
		Decision:        ApprovalDecisionApproved,
		ReleaseHeads:    ReleaseHeadsOf(ds),
		HeadSources:     src,
		Agent:           agent,
	}, autoCompletionAttestation(actor, p.ChallengeID))
	if err != nil {
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrVerificationRejected) || errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
