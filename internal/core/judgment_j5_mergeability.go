package core

// このファイルは J5（検証）の「PR のマージ可否」の扱いを持つ。
//
//   - 取得した PR の mergeable・mergeable_state を J5 の区画「PR のマージ可否」へ書く
//   - mergeable が null（GitHub が計算中）の PR は、J5 の起動の前に設定の回数だけ取り直す
//   - コンフリクト（mergeable=false）の open な PR があっても、判定を置き換えない（flywheel#1975。前は core が not_met へ置き換えて差し戻していた。
//     衝突は、入れる所でフローが宛先を取り込んで解く）。過去の置き換えの出力（conflict_overridden_from つき）は、今までどおり差し戻しの
//     上限と発生（verification_not_met）に数えない
//   - なお不明（null）のまま met になった課題は、承認の要約に「マージ可否は未確認」を出す
//
// BEHIND（base に遅れているだけ）はコンフリクトとして扱わない。取得と正規化は adapter が担い、判定は core が持つ。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 完了の検証（J5）を起動する口（`verify --auto`・周の検証の段）が、mergeable が null のときの読み直しの回数と間隔として渡す値。
const (
	J5MergeableRetries  = 2
	J5MergeableInterval = 3 * time.Second
)

// J5 の区画「PR のマージ可否」のラベル。
const labelPullRequestMergeability = "PR のマージ可否"

// MergeabilityUnconfirmedNote は、マージ可否を確かめられないまま完了確認待ちへ進めた課題の承認の要約に出す文。
const MergeabilityUnconfirmedNote = "マージ可否は未確認"

// activityKeyMergeabilityUnconfirmed は T8（verify_met）の作業ログの after に残す、マージ可否が未確認の
// PR の URL の配列のキー。
const activityKeyMergeabilityUnconfirmed = "mergeability_unconfirmed"

// mergeabilityLabels は PR の mergeable・mergeable_state を、区画に書く GitHub の語（MERGEABLE・
// CONFLICTING・UNKNOWN と mergeStateStatus）へ直す。
func mergeabilityLabels(pr UpstreamPullRequestChecks) (mergeable, state string) {
	switch {
	case pr.Mergeable == nil:
		mergeable = "UNKNOWN"
	case *pr.Mergeable:
		mergeable = "MERGEABLE"
	default:
		mergeable = "CONFLICTING"
	}
	state = strings.ToUpper(strings.TrimSpace(pr.MergeableState))
	if state == "" {
		state = "UNKNOWN"
	}
	return mergeable, state
}

// isOpenPR は pr が open か（マージ可否を気にするのは open の PR だけ）。
func isOpenPR(pr UpstreamPullRequestChecks) bool { return pr.State == string(artifactStateOpen) }

// activityKeyConflictOverriddenFrom は、コンフリクトの PR のために core が not_met へ置き換えた判定の、タスクの検証の作業ログの
// after のキー。値は置き換える前の判定。これがある not_met は、達成条件の未達ではない。
const activityKeyConflictOverriddenFrom = "conflict_overridden_from"

// conflictingPullRequests は prs のうち、base とコンフリクトしている（mergeable=false）open な PR。
func conflictingPullRequests(prs []UpstreamPullRequestChecks) []UpstreamPullRequestChecks {
	var out []UpstreamPullRequestChecks
	for _, pr := range prs {
		if isOpenPR(pr) && pr.Mergeable != nil && !*pr.Mergeable {
			out = append(out, pr)
		}
	}
	return out
}

// unconfirmedMergeability は prs のうち、マージ可否を確かめられていない（mergeable が null の）open な PR の URL。
func unconfirmedMergeability(prs []UpstreamPullRequestChecks) []string {
	var out []string
	for _, pr := range prs {
		if isOpenPR(pr) && pr.Mergeable == nil {
			out = append(out, pr.URL)
		}
	}
	return out
}

// formatMergeabilitySection は区画「PR のマージ可否」の本文。open な PR が無ければ "" （区画を入れない）。
func formatMergeabilitySection(prs []UpstreamPullRequestChecks) string {
	var lines []string
	for _, pr := range prs {
		if !isOpenPR(pr) {
			continue
		}
		m, st := mergeabilityLabels(pr)
		line := fmt.Sprintf("PR: %s\nmergeable=%s / mergeStateStatus=%s", pr.URL, m, st)
		if pr.Mergeable == nil {
			line += "\n（GitHub が計算中か取得できず、マージ可否は未確認）"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// refreshUnknownMergeability は mergeable が null の open な PR を、retries 回まで interval を空けて取り直す。
// 取り直しに失敗した PR は、前の値のまま（未確認）にする。retries が 0 以下なら何もしない。
func refreshUnknownMergeability(ctx context.Context, src UpstreamCheckSource, prs []UpstreamPullRequestChecks, retries int, interval time.Duration) []UpstreamPullRequestChecks {
	for n := 0; n < retries && len(unconfirmedMergeability(prs)) > 0; n++ {
		select {
		case <-ctx.Done():
			return prs
		case <-time.After(interval):
		}
		for i, pr := range prs {
			if !isOpenPR(pr) || pr.Mergeable != nil {
				continue
			}
			repo, num, ok := parsePullRequestURL(pr.URL)
			if !ok {
				continue
			}
			if again, err := src.GetPullRequestChecks(ctx, repo, num); err == nil {
				prs[i] = again
			}
		}
	}
	return prs
}

// loadMergeabilityUnconfirmed は課題の最新の T8 の作業ログから、マージ可否が未確認のまま完了確認待ちへ
// 進めたかを返す。読めない値は未確認ではないものとして扱い、承認を止めない。
func loadMergeabilityUnconfirmed(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var after sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT after FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = ? ORDER BY id DESC LIMIT 1`,
		cid, string(OpVerifyMet)).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !after.Valid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(after.String), &m) != nil {
		return false, nil
	}
	var urls []string
	if raw, ok := m[activityKeyMergeabilityUnconfirmed]; !ok || json.Unmarshal(raw, &urls) != nil {
		return false, nil
	}
	return len(urls) > 0, nil
}
