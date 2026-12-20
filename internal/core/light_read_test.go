package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 画面の更新の仕様「3. 読み取りを軽くする」: 一覧・状況・あなた待ち・問いの読み取りは、表示に使わない実行の出力・誤りを選ばず、
// 状況は改修の提案のための指標・過去の改修課題の前後の比較を集計しない。応答の中身は変えない。

const (
	lightOutputMarker = "OUTPUT-MARKER-DO-NOT-READ"
	lightErrorMarker  = "ERROR-MARKER-DO-NOT-READ"
	lightReasonMarker = "TRIAGE-REASON-MUST-APPEAR"
)

var lightNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// lightRun は run を 1 行足す。endedAt が nil なら終わっていない実行。
func lightRun(t *testing.T, s *Store, cid int64, kind runKind, j judgmentPoint, version int64, hb time.Time, endedAt *time.Time, result runResult, slot *int64) int64 {
	t.Helper()
	var id int64
	err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		r, err := insertRun(context.Background(), tx, cid, insertRunInput{Kind: kind, Judgment: j, ChallengeVersion: version,
			SessionID: "55555555-5555-4555-8555-555555555555", PID: 2147483646, Host: cardHost(t), HeartbeatAt: hb, StartedAt: hb,
			MaxBudgetUSD: 1_000_000, BudgetBucket: budgetBucketImpl, SlotID: slot})
		if err != nil {
			return err
		}
		id, _ = parseRunID(r.ID)
		if endedAt != nil {
			_, err = tx.Exec(`UPDATE run SET ended_at = ?, result = ?, output = ?, error = ? WHERE id = ?`,
				formatTimestamp(*endedAt), string(result), lightOutputMarker, lightErrorMarker, id)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type lightFixture struct {
	s      *Store
	agent  *AgentDeclaration
	ids    []string
	triage string
}

// newLightFixture は、終わった実行・走っている実行・心拍の古い実行・スロットの直近の実行・あなた待ちの保留・
// 仕分け待ち・改修の提案の条件（しきい値ちょうど・取り下げあり）を置いたストアを作る。時刻は固定する。
func newLightFixture(t *testing.T) *lightFixture {
	t.Helper()
	fixedActor(t, "alice") // 起票者は実行者のログイン名になるので固定する
	s := newStoreForTest(t)
	s.now = func() time.Time { return lightNow }
	f := &lightFixture{s: s, agent: &AgentDeclaration{ImproveThreshold: 3, FailureLimit: 3}}
	ctx := context.Background()
	mk := func(status Status) int64 {
		c := cardChallenge(t, s, status)
		f.ids = append(f.ids, c.ID)
		return mustParseChallengeID(t, c.ID)
	}
	ended := lightNow.Add(-time.Hour)
	// C-1: 終わった実行 2 件・走っている実行（心拍が新しい）・心拍の古い実行・スロットの直近の実行。
	c1 := mk(StatusInProgress)
	mexec(t, s, `INSERT INTO slot (repo, provider, path, state) VALUES ('r', 'clone', '/a', 'free')`)
	slot := j8MaxID(t, s, "slot")
	lightRun(t, s, c1, runKindDelegate, "", 1, lightNow.Add(-5*time.Hour), &ended, runResultSucceeded, nil)
	lightRun(t, s, c1, runKindDelegate, "", 1, lightNow.Add(-4*time.Hour), &ended, runResultErrored, &slot)
	lightRun(t, s, c1, runKindDelegate, "", 1, lightNow.Add(-time.Minute), nil, "", nil)
	// 心拍の古い走っている実行は別の課題（C-2）に置く。
	c2 := mk(StatusInProgress)
	stale := lightRun(t, s, c2, runKindDelegate, "", 1, lightNow.Add(-2*time.Hour), nil, "", nil)
	// C-3: 終わった実行だけ。
	c3 := mk(StatusVerifying)
	lightRun(t, s, c3, runKindDelegate, "", 1, lightNow.Add(-3*time.Hour), &ended, runResultSucceeded, nil)
	// C-4: あなた待ち（保留）。
	c4 := mk(StatusInProgress)
	raiseHoldFrom(t, s, c4, StatusInProgress)
	// C-5: 仕分け待ち（未分類で、最後に成功した分類が not_mine）。理由は出力から出す。
	c5 := mk(StatusUnclassified)
	var v int
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT version FROM challenge WHERE id = ?`, c5).Scan(&v)
	}); err != nil {
		t.Fatal(err)
	}
	ver := int64(v)
	rid := lightRun(t, s, c5, runKindJudgment, JudgmentJ1, ver, lightNow.Add(-6*time.Hour), &ended, runResultSucceeded, nil)
	mexec(t, s, `UPDATE run SET output = ? WHERE id = ?`, string(j1Output(t, j1RawOutput{Verdict: "not_mine", Reason: lightReasonMarker})), rid)
	f.triage = lightReasonMarker

	// 実行を足すと、心拍の古い走っている実行が回収される。回収の後に、走っている状態へ戻す。
	mexec(t, s, `UPDATE run SET ended_at = NULL, result = NULL WHERE id = ?`, stale)

	// 改修の提案の条件: しきい値（3）ちょうどの組 X、1 つ少ない組 Y、取り下げのある組 Z。
	for i := 0; i < 3; i++ {
		j8Occ(t, s, c1, j8Row{target: "X"})
	}
	for i := 0; i < 2; i++ {
		j8Occ(t, s, c1, j8Row{target: "Y"})
	}
	for i := 0; i < 2; i++ {
		j8Occ(t, s, c1, j8Row{target: "Z"})
	}
	j8Withdrawn(t, s, "prompt", "Z", j8MaxID(t, s, "occurrence"))
	j8InsertImprovement(t, s, "prompt", "X", "in_progress")
	return f
}

// lightSnapshot は 4 つの API（一覧・状況・あなた待ち・問い）の読み取りの結果を 1 つの JSON にする。
func lightSnapshot(t *testing.T, f *lightFixture) string {
	t.Helper()
	ctx := context.Background()
	s := f.s
	cs, err := s.ListChallenges(ctx, ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ov, err := s.GetOverviewFor(ctx, f.agent)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.CountCycleWork(ctx, f.agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cards []*Card
	for _, c := range cs {
		runs, err := s.LoadCardRuns(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		cards = append(cards, runs.Derive(c, ov, lightNow))
	}
	qs, err := s.ListUnansweredHoldsFor(ctx, f.agent)
	if err != nil {
		t.Fatal(err)
	}
	cands, err := s.WaitingExternalCandidates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(map[string]any{"challenges": cs, "cards": cards, "overview": ov, "cycle_work": work, "questions": qs, "waiting_candidates": cands}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), s.Workspace(), "<ws>")
}

// lightScenarios は改修の提案の条件ごとのストア。件数は抑えを除いて X の 3 件と Y の 2 件の合計 5 件（Z は取り下げで抑えられる）。
var lightScenarios = []struct {
	name      string
	threshold int
	mutate    func(t *testing.T, f *lightFixture)
}{
	{"below_threshold_by_one", 6, nil},
	{"exactly_threshold", 5, nil},
	{"failure_limit_reached", 3, func(t *testing.T, f *lightFixture) {
		for i := 0; i < 3; i++ {
			mexec(t, f.s, `INSERT INTO run (kind, judgment, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
				VALUES ('judgment', 'J8', 1, 'h', '2026-12-01T00:00:00.000Z', '2026-12-01T00:00:00.000Z', '2026-12-01T00:00:01.000Z', 'errored', 1, 'judgment')`)
		}
	}},
}

func lightAllSnapshots(t *testing.T) string {
	t.Helper()
	var sb strings.Builder
	for _, sc := range lightScenarios {
		f := newLightFixture(t)
		f.agent.ImproveThreshold = sc.threshold
		if sc.mutate != nil {
			sc.mutate(t, f)
		}
		sb.WriteString("## " + sc.name + "\n" + lightSnapshot(t, f) + "\n")
	}
	return sb.String()
}

// 変更の前に取った応答（testdata/light_read_golden.json）と同じ中身になる。改修の提案の条件（しきい値ちょうど・1 つ少ない・
// 失敗の上限・取り下げ）ごとに比べる。LIGHT_READ_UPDATE=1 で取り直す（変更前のコードで取ること）。
func TestLightRead_ResponsesMatchThePreChangeGolden(t *testing.T) {
	got := lightAllSnapshots(t)
	path := filepath.Join("testdata", "light_read_golden.json")
	if os.Getenv("LIGHT_READ_UPDATE") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("responses differ from the golden taken before the change.\n got: %s\nwant: %s", got, want)
	}
	if !strings.Contains(got, lightReasonMarker) {
		t.Errorf("triage reason must still appear: %s", got)
	}
	for _, m := range []string{lightOutputMarker, lightErrorMarker} {
		if strings.Contains(got, m) {
			t.Errorf("marker %q leaked into a response", m)
		}
	}
}

// 実行の出力・誤りの列を読めなくしても、4 つの読み取りは通る（列を選ばない）。仕分け待ちの理由だけは出力 1 件を読む。
func TestLightRead_DoesNotSelectRunOutputOrError(t *testing.T) {
	f := newLightFixture(t)
	want := lightSnapshot(t, f)
	// 仕分け待ちの理由の 1 件は出力を読むので、出力の列は、仕分け待ちの課題を外してから確かめる。
	mexec(t, f.s, `ALTER TABLE run RENAME COLUMN error TO error_hidden`)
	if got := lightSnapshot(t, f); got != want {
		t.Fatalf("response changed when the error column is unreadable:\n%s", got)
	}
	if !strings.Contains(want, lightReasonMarker) {
		t.Fatalf("triage reason missing: %s", want)
	}
	mexec(t, f.s, `UPDATE challenge SET status = 'classified' WHERE status = 'unclassified'`)
	mexec(t, f.s, `ALTER TABLE run RENAME COLUMN output TO output_hidden`)
	got := lightSnapshot(t, f) // 出力の列が無くても通る。仕分け待ちの理由は出ない（1 件を読む J1 の実行を消したため）
	if strings.Contains(got, lightReasonMarker) {
		t.Fatalf("unexpected triage reason without a triage challenge")
	}
}

// 状況の読み取り（一覧のカード・状況・数え）は指標の集計と過去の改修課題の前後の比較を呼ばず、改修の提案の判断点（ImproveJ8）は呼ぶ。
// 数えるのは集計の関数そのもの（metricsFill・loadJ8Improvements）の入口。
func TestLightRead_StatusDoesNotAggregateMetricsButTheJudgmentDoes(t *testing.T) {
	var calls []string
	j8HeavyReadHook = func(name string) { calls = append(calls, name) }
	t.Cleanup(func() { j8HeavyReadHook = nil })

	f := newLightFixture(t)
	f.agent.ImproveThreshold = 5
	lightSnapshot(t, f) // 一覧・状況・数え・あなた待ち・問い
	work, err := f.s.CountCycleWork(context.Background(), f.agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("status read aggregated %v, want none", calls)
	}
	if work.Stages.Improve != 1 {
		t.Fatalf("improve = %d, want 1", work.Stages.Improve)
	}

	j := newJ8Fixture(t)
	j.occ(t, 10, j8Row{})
	j.auto(t)
	if j.calls != 1 {
		t.Fatalf("judgment calls = %d, want 1", j.calls)
	}
	if fmt.Sprint(calls) != "[metrics improvements]" {
		t.Fatalf("judgment input aggregated %v, want [metrics improvements]", calls)
	}
}

// 改修の提案を始める条件（件数・取り下げ・失敗の上限）は、判断点を呼ぶ側と同じ結果になる。
func TestLightRead_ImproveCountFollowsTheJudgmentRule(t *testing.T) {
	for _, tc := range []struct {
		name      string
		threshold int
		mutate    func(t *testing.T, f *lightFixture)
		want      int
	}{
		{"件数がしきい値ちょうど（抑えを除く 5 件）", 5, nil, 1},
		{"件数がしきい値より 1 つ少ない", 6, nil, 0},
		{"取り下げのある組はしきい値に満たなければ数えない", 3, func(t *testing.T, f *lightFixture) {
			mexec(t, f.s, `UPDATE occurrence SET handled = 1 WHERE target = 'X'`)
		}, 0},
		{"失敗の上限に達している", 3, func(t *testing.T, f *lightFixture) {
			for i := 0; i < 3; i++ {
				mexec(t, f.s, `INSERT INTO run (kind, judgment, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
					VALUES ('judgment', 'J8', 1, 'h', '2026-12-01T00:00:00.000Z', '2026-12-01T00:00:00.000Z', '2026-12-01T00:00:01.000Z', 'errored', 1, 'judgment')`)
			}
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLightFixture(t)
			f.agent.ImproveThreshold = tc.threshold
			if tc.mutate != nil {
				tc.mutate(t, f)
			}
			work, err := f.s.CountCycleWork(context.Background(), f.agent, nil)
			if err != nil {
				t.Fatal(err)
			}
			jc, err := f.s.loadJ8Context(context.Background(), tc.threshold)
			if err != nil {
				t.Fatal(err)
			}
			if work.Stages.Improve != tc.want {
				t.Errorf("improve = %d, want %d (triggering=%d)", work.Stages.Improve, tc.want, jc.Triggering)
			}
		})
	}
}
