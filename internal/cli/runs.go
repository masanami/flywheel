package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runRuns は `flywheel runs [<C-ID>] [--open]` の実装
// （docs/features/m3-invoker-delegation.md §観測・§IF / API「runs」）。
// core.Store.ListRuns を呼ぶだけで、対象の選び方・回収の規則は core が持つ
// （P2）。
func runRuns(a Args) (any, error) {
	var challengeID *string
	if len(a.Positional) == 1 {
		challengeID = &a.Positional[0]
	}
	runs, err := a.Store.ListRuns(context.Background(), core.RunListOptions{
		ChallengeID: challengeID,
		OpenOnly:    a.Bools["open"],
	})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.RunsResponse{Runs: view.FromRuns(runs)},
		text: runsText(runs),
	}, nil
}

// runsText は --json 無しの runs の表示（形式の安定は保証しない）。変化の無かった状態確認は、委譲ごとの束を 1 行にする
// （束ね方は core.GroupRunObservations。束の行は、束の最後の束の行の位置に置く）。束に入らない印付きの run は、ふつうの行で出す。
func runsText(runs []core.Run) string {
	if len(runs) == 0 {
		return "run はありません\n"
	}
	groups := map[string]core.RunObservationGroup{} // 束の最後の確認の run の ID → 束
	bundled := map[string]bool{}                    // 束に入った run の ID
	for _, g := range core.GroupRunObservations(runs) {
		groups[g.LastRunID] = g
		for _, id := range g.RunIDs {
			bundled[id] = true
		}
	}
	var b strings.Builder
	for _, r := range runs {
		if r.ObservationUnchanged && bundled[r.ID] {
			if g, ok := groups[r.ID]; ok {
				writeObservationGroup(&b, g)
			}
			continue
		}
		result := r.Result
		if result == "" {
			result = "(実行中)"
		}
		fmt.Fprintf(&b, "%s %s %s challenge=%s result=%s rate_limited=%t\n", r.ID, r.Kind, r.Judgment, r.ChallengeID, result, r.RateLimited)
		if r.Error != "" && r.Result != "" && r.Result != core.RunResultSucceeded {
			fmt.Fprintf(&b, "  error: %s\n", errorSummary(r.Error))
		}
	}
	return b.String()
}

// writeObservationGroup は変化の無かった状態確認の束の 1 行。件数を添える。束の行が 2 つ以上なら、最初と最後の束の行の ID を「…」でつなぐ（途中に束に入らない
// run が挟まりうる）。件数が 2 以上なら、最初と最後の確認の時刻の範囲を示す。
func writeObservationGroup(b *strings.Builder, g core.RunObservationGroup) {
	ids, at := g.LastRunID, g.LastAt.UTC().Format(time.RFC3339)
	if g.FirstRunID != g.LastRunID {
		ids = g.FirstRunID + " … " + g.LastRunID
	}
	if g.Count > 1 {
		at = g.FirstAt.UTC().Format(time.RFC3339) + "〜" + at
	}
	fmt.Fprintf(b, "%s（%d 件） contract 状態の確認（変化なし） challenge=%s %s\n", ids, g.Count, g.ChallengeID, at)
}

// runErrorSummaryMax は 1 行の要約（runs の error・status の保留の問い）の最大の長さ（文字数）。
const runErrorSummaryMax = 120

// errorSummary は error の 1 行目を返す。長ければ切って「…」を付ける。
func errorSummary(e string) string {
	return firstLine(e)
}

// firstLine は s の 1 行目を返す。runErrorSummaryMax 文字を超えれば切って「…」を付ける。
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	rs := []rune(strings.TrimSpace(line))
	if len(rs) > runErrorSummaryMax {
		return string(rs[:runErrorSummaryMax]) + "…"
	}
	return string(rs)
}
