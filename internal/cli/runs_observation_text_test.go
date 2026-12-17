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
	want := "R-5 … R-6（2 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:05:00Z〜2026-12-03T00:06:00Z\n" +
		"R-4 contract  challenge=C-1 result=succeeded rate_limited=false\n" +
		"R-1 … R-3（2 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:01:00Z〜2026-12-03T00:03:00Z\n" +
		"R-2（1 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:02:00Z\n"
	if got != want {
		t.Errorf("runsText =\n%s\nwant\n%s", got, want)
	}
}

// 2 つの課題の印付きの確認は、同じ委譲の番号でも混ざらず、課題ごとの束になる。
func TestRunsText_DoesNotMixChallenges(t *testing.T) {
	t.Parallel()
	other := func(r core.Run) core.Run { r.ChallengeID = "C-2"; return r }
	got := runsText([]core.Run{obsRun(4, 1, true), other(obsRun(3, 1, true)), obsRun(2, 1, true), other(obsRun(1, 1, true))})
	want := "R-2 … R-4（2 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:02:00Z〜2026-12-03T00:04:00Z\n" +
		"R-1 … R-3（2 件） contract 状態の確認（変化なし） challenge=C-2 2026-12-03T00:01:00Z〜2026-12-03T00:03:00Z\n"
	if got != want {
		t.Errorf("runsText =\n%s\nwant\n%s", got, want)
	}
}

// 束に入らない印付きの run（契約のコマンドでない run）は、黙って消さずにふつうの行で出す。
func TestRunsText_ShowsMarkedRunsOutsideBundles(t *testing.T) {
	t.Parallel()
	stray := obsRun(2, 1, true)
	stray.Kind, stray.ContractRunID = "judgment", nil
	got := runsText([]core.Run{obsRun(3, 1, true), stray, obsRun(1, 1, true)})
	want := "R-1 … R-3（2 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:01:00Z〜2026-12-03T00:03:00Z\n" +
		"R-2 judgment  challenge=C-1 result=succeeded rate_limited=false\n"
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
	if strings.Count(stdout, "\n") != 1 || !strings.Contains(stdout, "（3 件） contract 状態の確認（変化なし）") {
		t.Errorf("text runs = %q, want one bundled line of 3", stdout)
	}
	if got := len(runJSON(t, ws, "runs", id)["runs"].([]any)); got != 3 {
		t.Errorf("json runs = %d, want 3", got)
	}
}

// 束の行 1 つが 120 件を表すときは「R-1（120 件）」と最初〜最後の時刻を 1 行で出す。束の行が 2 つ以上なら「R-1 … R-9（121 件）」の形にし、
// 束の行 2 つ以上を表す 1 行は最後の束の行の位置に置く（AC-48036d48）。
func TestRunsText_BundleRowsShowCountsAndTimeRanges(t *testing.T) {
	t.Parallel()
	bundle := func(n, count int, lastMin int) core.Run {
		r := obsRun(n, 1, true)
		last := time.Date(2026, 12, 3, 0, lastMin, 0, 0, time.UTC)
		r.ObservationCount, r.ObservationLastRunID, r.ObservationLastStartedAt = count, "R-"+strconv.Itoa(n+100), &last
		return r
	}
	got := runsText([]core.Run{bundle(1, 120, 30)})
	want := "R-1（120 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:01:00Z〜2026-12-03T00:30:00Z\n"
	if got != want {
		t.Errorf("one bundle row =\n%s\nwant\n%s", got, want)
	}
	// 新しい順（最後の確認の始まり）: 別の委譲の変化 R-5 は束を切らず、束の最後の確認より後に出る。束の行 R-9（1 件）と R-1（120 件）は 1 つの表示の束で、R-9 の位置に出る。
	got = runsText([]core.Run{obsRun(5, 2, false), bundle(9, 1, 9), bundle(1, 120, 3)})
	want = "R-5 contract  challenge=C-1 result=succeeded rate_limited=false\n" +
		"R-1 … R-9（121 件） contract 状態の確認（変化なし） challenge=C-1 2026-12-03T00:01:00Z〜2026-12-03T00:09:00Z\n"
	if got != want {
		t.Errorf("two bundle rows =\n%s\nwant\n%s", got, want)
	}
}
