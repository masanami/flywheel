package core

import (
	"context"
	"database/sql"
)

// ChallengeSource は待ちの行の課題の出どころ。ストアには持たず、課題の出どころ（challenge.origin）・取り込み元の結び付き
// （source_binding）・要求の記録（requirement.origin）から導く。
type ChallengeSource string

// ChallengeSource の値。
const (
	ChallengeSourceIssue       ChallengeSource = "issue"       // Issue から取り込んだ
	ChallengeSourceChat        ChallengeSource = "chat"        // 対話の欄で頼んだ
	ChallengeSourceFollowup    ChallengeSource = "followup"    // フォローアップから作った
	ChallengeSourceImprovement ChallengeSource = "improvement" // 改修の提案から作った
	ChallengeSourceSplit       ChallengeSource = "split"       // 区切りを分ける回答で作った
	ChallengeSourceManual      ChallengeSource = "manual"      // 上のどれでもない（コマンドで直接作った）
)

// DeriveChallengeSource は出どころを導く規則。課題の出どころが ingest なら issue、followup なら followup、
// 要求の記録の出どころが chat なら chat（後から結び付いた Issue より優先）、improvement・split はそのまま、
// 取り込み元の結び付きか要求の記録の出どころが issue なら issue、どれでもなければ manual。reqOrigin は要求の記録が無ければ空。
func DeriveChallengeSource(origin ChallengeOrigin, hasBinding bool, reqOrigin RequirementOrigin) ChallengeSource {
	switch {
	case origin == ChallengeOriginIngest:
		return ChallengeSourceIssue
	case origin == ChallengeOriginFollowup:
		return ChallengeSourceFollowup
	case reqOrigin == RequirementOriginChat: // 後から Issue を起票して結び付いても、頼んだ場所は対話の欄
		return ChallengeSourceChat
	case origin == ChallengeOriginImprovement:
		return ChallengeSourceImprovement
	case origin == ChallengeOriginSplit:
		return ChallengeSourceSplit
	case hasBinding || reqOrigin == RequirementOriginIssue:
		return ChallengeSourceIssue
	}
	return ChallengeSourceManual
}

// loadChallengeSources は課題の ID ごとの出どころを読む（読み取りのトランザクションの中で呼ぶ）。
func loadChallengeSources(ctx context.Context, tx *sql.Tx, cs []Challenge) (map[string]ChallengeSource, error) {
	out := make(map[string]ChallengeSource, len(cs))
	for _, c := range cs {
		cid, ok := parseChallengeID(c.ID)
		if !ok {
			continue
		}
		var origin string
		var reqOrigin sql.NullString
		var hasBinding bool
		err := tx.QueryRowContext(ctx, `SELECT c.origin, r.origin, EXISTS(SELECT 1 FROM source_binding sb WHERE sb.challenge_id = c.id)
			FROM challenge c LEFT JOIN requirement r ON r.id = c.requirement_id WHERE c.id = ?`, cid).Scan(&origin, &reqOrigin, &hasBinding)
		if err != nil {
			return nil, err
		}
		out[c.ID] = DeriveChallengeSource(ChallengeOrigin(origin), hasBinding, RequirementOrigin(reqOrigin.String))
	}
	return out, nil
}
