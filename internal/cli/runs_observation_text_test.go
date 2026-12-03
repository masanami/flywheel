package cli

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// obsRun は束ねの試験の契約のコマンドの run。n は ID の番号で、時刻にも使う。
func obsRun(n int, contract int64, marked bool) core.Run {
	return core.Run{
		ID: "R-" + strconv.Itoa(n), Kind: "contract", ChallengeID: "C-1", ContractRunID: &contract,
		ObservationUnchanged: marked, Result: core.RunResultSucceeded,
		StartedAt: time.Date(2026, 12, 3, 0, n, 0, 0, time.UTC),
	}
}

// 変化の無かった状態確認は委譲ごとの 1 行になり、同じ委譲の印の無い run で束が切れる。
func TestRunsText_BundlesUnchangedObservationsPerDelegation(t *testing.T) {
	t.Parallel()
	// 新しい順（ListRuns の並び）。委譲 1 は R-4 の変化で切れ、委譲 2 の確認は間に挟まる。
	got := runsText([]core.Run{
		obsRun(6, 1, true), obsRun(5, 1, true), obsRun(4, 1, false), obsRun(3, 2, true), obsRun(2, 1, true), obsRun(1, 2, true),
	})
	want := "R-5〜R-6 contract 状態の確認（変化なし）2 件 challenge=C-1 2026-12-03T00:05:00Z〜2026-12-03T00:06:00Z\n" +
		"R-4 contract  challenge=C-1 result=succeeded rate_limited=false\n" +
		"R-1〜R-3 contract 状態の確認（変化なし）2 件 challenge=C-1 2026-12-03T00:01:00Z〜2026-12-03T00:03:00Z\n" +
		"R-2 contract 状態の確認（変化なし）1 件 challenge=C-1 2026-12-03T00:02:00Z\n"
	if got != want {
		t.Errorf("runsText =\n%s\nwant\n%s", got, want)
	}
}

// テキストの runs は束ね、--json の runs は印付きの run を 1 件ずつ返す。
func TestRuns_UnchangedObservationsAreBundledOnlyInText(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	id := createForCase(t, ws)
	for range 3 {
		insertRunFixture(t, ws, id, func(in *coretest.InsertRunInput) {
			in.EndedAt, in.Result = "2026-09-28T00:01:00.000Z", "succeeded"
		})
	}
	coretest.Exec(t, ws, `UPDATE run SET kind = 'contract', judgment = NULL, observation_unchanged = 1`)

	code, stdout, stderr := runCLIRaw(t, "runs", id, "--workspace", ws)
	if code != 0 {
		t.Fatalf("runs: exit %d: %s", code, stderr)
	}
	if strings.Count(stdout, "\n") != 1 || !strings.Contains(stdout, "状態の確認（変化なし）3 件") {
		t.Errorf("text runs = %q, want one bundled line of 3", stdout)
	}
	if got := len(runJSON(t, ws, "runs", id)["runs"].([]any)); got != 3 {
		t.Errorf("json runs = %d, want 3", got)
	}
}
