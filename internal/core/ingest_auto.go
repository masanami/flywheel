package core

// このファイルは、AI が取り込み元の Issue を自分で選んで課題にする道を持つ（docs/features/proposal.md）。
// 取り込み元の宣言で auto_ingest を有効にしたものだけが対象で、除くラベルと週あたりの件数で絞る。
// この絞り込みは手動の取り込み（IngestSelected）には当てない。目標による絞り込みは分類の後、計画の関門で当てる
// （課題の向きは分類の判断点が付けるため）。

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

const (
	// activityActionIngestAuto は AI が選んで取り込んだ課題の作業ログ（after は source_id・external_key）。
	// 週の件数と、AI が選んだ提案かの判定はこの記録から読む。
	activityActionIngestAuto = "ingest_auto"
	// autoIngestWindow は週あたりの件数を数える幅。
	autoIngestWindow = 7 * 24 * time.Hour
	// autoIngestCheckInterval は、ほかに進むものが無くても取り込みの確認のために周を始められる間隔。
	autoIngestCheckInterval = time.Hour
)

// autoIngestRemaining は取り込み元 src が、いまから数えた 1 週間にあと何件取り込めるかを返す（無効なら 0）。
func autoIngestRemaining(ctx context.Context, tx *sql.Tx, src SourceEntry, now time.Time) (int, error) {
	if !src.AutoIngest {
		return 0, nil
	}
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND action = ? AND at >= ? AND json_extract(after, '$.source_id') = ?`,
		activityActionIngestAuto, formatTimestamp(now.Add(-autoIngestWindow)), src.ID).Scan(&n)
	return max(src.weeklyLimit()-n, 0), err
}

// autoIngestDue は、取り込みの確認のためだけに周を始めてよいか（件数が残る取り込み元があり、直近の
// autoIngestCheckInterval の間に取り込みの段を持つサイクルが始まっていない）を返す。上流は読まない。
func autoIngestDue(ctx context.Context, tx *sql.Tx, sources []SourceEntry, now time.Time) (bool, error) {
	remaining := 0
	for _, src := range sources {
		n, err := autoIngestRemaining(ctx, tx, src, now)
		if err != nil {
			return false, err
		}
		remaining += n
	}
	if remaining == 0 {
		return false, nil
	}
	// 個別の操作（plan --auto など）が作る周と、実行の側の周は、取り込みの段を持たないので数えない。
	var recent int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cycle WHERE started_at >= ? AND COALESCE(side, '') NOT IN ('`+string(CycleSideExec)+`', '`+string(CycleSideRetro)+`') AND `+notIndividualOpFilter,
		formatTimestamp(now.Add(-autoIngestCheckInterval))).Scan(&recent)
	return recent == 0, err
}

// selectAutoIngest は取り込めるもの cands（1 つの取り込み元の分）の親子の根のうち、除くラベルを持たないものを
// 上流の一覧の順に返す。除くラベルを持つ根は子孫ごと外す（子を根に繰り上げない）。2 つ目の戻り値は、子として記録してよいもの。
func selectAutoIngest(src SourceEntry, cands []IngestCandidate) ([]IngestCandidate, []IngestCandidate) {
	var allowed []IngestCandidate
	byKey := map[string]IngestCandidate{}
	for _, c := range cands {
		if hasAnyLabel(c.Issue.Labels, src.ExcludeLabels) {
			continue
		}
		allowed = append(allowed, c)
		byKey[c.Issue.ExternalKey] = c
	}
	var roots []IngestCandidate
	for _, it := range arrangeIngestable(cands, nil) {
		if c, ok := byKey[it.ExternalKey]; ok {
			roots = append(roots, c)
		}
	}
	return roots, allowed
}

// hasAnyLabel は labels に excluded のどれかがあるか（GitHub のラベル名は大文字小文字を区別しない）。
func hasAnyLabel(labels, excluded []string) bool {
	for _, l := range labels {
		for _, e := range excluded {
			if strings.EqualFold(l, e) {
				return true
			}
		}
	}
	return false
}

// ingestAutoSelected はサイクルの取り込みの段で、auto_ingest の取り込み元の Issue を週の残りの件数まで課題にし、
// 作ったものを result に created として足す。対象を絞ったサイクルでは、範囲の外の課題を増やさないので何もしない。
func (s *Store) ingestAutoSelected(ctx context.Context, ch Channel, sources []SourceEntry, upstream UpstreamIssueSource, result *IngestResult) error {
	if cycleScopeRestricted(ctx) {
		return nil
	}
	var enabled []SourceEntry
	var taken map[string]bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		for _, src := range sources {
			n, err := autoIngestRemaining(ctx, tx, src, s.currentTime())
			if err != nil {
				return err
			}
			if n > 0 {
				enabled = append(enabled, src)
			}
		}
		var err error
		taken, err = loadTakenExternalKeys(ctx, tx)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil || len(enabled) == 0 {
		return err
	}
	// 一覧を読めなかったリポジトリは、追従の結果（result）がすでに失敗として示す。
	scan, err := scanIngestable(ctx, taken, enabled, upstream)
	if err != nil {
		return err
	}
	actor, err := s.resolveActor()
	if err != nil {
		return err
	}
	for _, src := range enabled {
		var cands []IngestCandidate
		for _, c := range scan.Candidates {
			if c.Source.ID == src.ID {
				cands = append(cands, c)
			}
		}
		roots, allowed := selectAutoIngest(src, cands)
		if len(roots) == 0 {
			continue
		}
		var made []IngestItemResult
		err := s.mutateAs(ctx, actor, ch, VerificationNone, func(tx *sql.Tx, rec *activityRecorder) error {
			made = made[:0]
			remaining, err := autoIngestRemaining(ctx, tx, src, rec.at)
			if err != nil {
				return err
			}
			taken, err := loadTakenExternalKeys(ctx, tx)
			if err != nil {
				return err
			}
			for _, c := range roots {
				if len(made) >= remaining {
					break
				}
				// 親がすでに課題（かその子）の Issue は進行中の仕事の一部なので、別の提案にしない。
				if issueTaken(taken, c.Issue) || taken[c.Issue.ParentExternalKey] {
					continue
				}
				sb, err := insertIngestedChallenge(ctx, tx, rec, c.Source, c.Issue)
				if err != nil {
					return err
				}
				cid, ok := parseChallengeID(sb.ChallengeID)
				if !ok {
					return ErrValidation
				}
				taken[c.Issue.ExternalKey] = true
				for _, kid := range planSourceChildren(c, allowed) {
					if issueTaken(taken, kid.cand.Issue) {
						continue
					}
					if err := insertSourceChild(ctx, tx, rec.at, cid, kid.cand.Source.ID, kid.cand.Issue, kid.parentKey); err != nil {
						return err
					}
					taken[kid.cand.Issue.ExternalKey] = true
				}
				if err := rec.record("challenge", cid, activityActionIngestAuto, nil, map[string]any{"source_id": src.ID, "external_key": sb.ExternalKey}); err != nil {
					return err
				}
				made = append(made, ingestItemFromBinding(sb, IngestOutcomeCreated))
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, m := range made {
			addIngestItem(result, src.ID, m)
		}
	}
	return nil
}

// addIngestItem は result の取り込み元 sourceID の、item のリポジトリの要素に item を足す。
func addIngestItem(result *IngestResult, sourceID string, item IngestItemResult) {
	repo, _, ok := splitExternalKey(item.ExternalKey)
	if !ok {
		return
	}
	for i := range result.Sources {
		if result.Sources[i].ID != sourceID {
			continue
		}
		for j := range result.Sources[i].Repos {
			if rr := &result.Sources[i].Repos[j]; strings.EqualFold(rr.Repo, repo) {
				rr.Items = append(rr.Items, item)
				return
			}
		}
	}
}
