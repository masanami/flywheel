package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 画面の更新の仕様「3. 読み取りを軽くする」の続き: 予算切れの判定（一覧・状況・あなた待ちが共通で通る）と、状況の「サイクルを回すと進むもの」の数え
// （接続ツールの宣言あり）は、実行の出力・誤りの列を選ばない。応答の中身は変えない。
//
// 読む必要が残るもの（このテストの場面は、どちらも読む run を置かない）:
//   - 起動の形の判定（decideRework）が、同じ計画の版で結果が succeeded の J5 の run の出力を読む。
//   - 同（j4AnswerPlan）が、結果が succeeded の J4・スーパーバイザーの回答の元の run の出力を読む。
// 委譲の run の出力・誤りは、判定が見ないので読まない。

var lightBudgetNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type lightBudgetScenario struct {
	name string
	// implMicros はタスクの実装枠（USD の 100 万分の 1）。1 USD 以上と未満の両方を置く。
	implMicros int64
	// reconcileRetry が真なら、最後の委譲の run を完了の照合のやり直しの対象にする。
	reconcileRetry bool
}

var lightBudgetScenarios = []lightBudgetScenario{
	{name: "impl_remaining_at_least_one_usd", implMicros: 50_000_000},
	{name: "impl_remaining_below_one_usd", implMicros: 500_000},
	{name: "reconcile_retry_pending", implMicros: 50_000_000, reconcileRetry: true},
}

// lightBudgetRun は run を 1 行足して、終わらせる（出力・誤りに目印を入れる）。planVersion が 0 なら計画の版は付けない。
func lightBudgetRun(t *testing.T, f *delegateFixture, cid int64, kind runKind, j judgmentPoint, planVersion int64, at time.Time, result runResult) int64 {
	t.Helper()
	ended := at.Add(time.Minute)
	id := lightRun(t, f.s, cid, kind, j, 1, at, &ended, result, nil)
	if planVersion != 0 {
		mexec(t, f.s, `UPDATE run SET plan_version = ? WHERE id = ?`, planVersion, id)
	}
	return id
}

func newLightBudgetFixture(t *testing.T, sc lightBudgetScenario) *delegateFixture {
	t.Helper()
	f := newDelegateFixture(t)
	f.s.now = func() time.Time { return lightBudgetNow }
	id := f.newInProgress(t, "t", "P1", budgetSpec(50, 30))
	cid := mustParseChallengeID(t, id)
	mexec(t, f.s, `UPDATE task SET budget_impl_micros = ?, budget_review_micros = 30000000, status = 'in_progress' WHERE challenge_id = ?`, sc.implMicros, cid)
	base := lightBudgetNow.Add(-6 * time.Hour)
	// 終わった委譲の run（出力・誤りに目印）と、J5・J4 の run（読まれない結果・計画の版）。
	lightBudgetRun(t, f, cid, runKindDelegate, "", 1, base, runResultErrored)
	last := lightBudgetRun(t, f, cid, runKindDelegate, "", 1, base.Add(time.Hour), runResultSucceeded)
	lightBudgetRun(t, f, cid, runKindJudgment, JudgmentJ5, 1, base.Add(2*time.Hour), runResultErrored)
	lightBudgetRun(t, f, cid, runKindJudgment, JudgmentJ5, 2, base.Add(3*time.Hour), runResultSucceeded) // 別の計画の版
	lightBudgetRun(t, f, cid, runKindJudgment, JudgmentJ4, 1, base.Add(4*time.Hour), runResultErrored)
	if sc.reconcileRetry {
		mexec(t, f.s, `UPDATE challenge SET reconcile_fetch_failures = 1, reconcile_fetch_run_id = ?, reconcile_fetch_branch = 'feat/x' WHERE id = ?`, last, cid)
	}
	// 仕分け待ち（理由は出力 1 件を読む）。
	c := cardChallenge(t, f.s, StatusUnclassified)
	var v int64
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT version FROM challenge WHERE id = ?`, mustParseChallengeID(t, c.ID)).Scan(&v)
	}); err != nil {
		t.Fatal(err)
	}
	rid := lightRun(t, f.s, mustParseChallengeID(t, c.ID), runKindJudgment, JudgmentJ1, v, base, ptrTime(base.Add(time.Minute)), runResultSucceeded, nil)
	mexec(t, f.s, `UPDATE run SET output = ? WHERE id = ?`, string(j1Output(t, j1RawOutput{Verdict: "not_mine", Reason: lightReasonMarker})), rid)
	return f
}

func ptrTime(t time.Time) *time.Time { return &t }

// lightBudgetSnapshot は一覧・状況（予算切れ・数え）・あなた待ち・問いの読み取りの結果を 1 つの JSON にする。
func lightBudgetSnapshot(t *testing.T, f *delegateFixture) string {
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
	work, err := s.CountCycleWork(ctx, f.agent, f.conn)
	if err != nil {
		t.Fatal(err)
	}
	round, err := s.CountRoundWork(ctx, f.agent, f.conn)
	if err != nil {
		t.Fatal(err)
	}
	var exhausted []BudgetExhausted
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		exhausted, err = listBudgetExhausted(ctx, tx, f.agent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	qs, err := s.ListUnansweredHoldsFor(ctx, f.agent)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(map[string]any{"challenges": cs, "overview": ov, "cycle_work": work, "round_work": round, "budget_exhausted": exhausted, "questions": qs}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), s.Workspace(), "<ws>")
}

// 出力・誤りの列を読めなくしても、同じ状態で同じ応答になる（仕分け待ちの理由の出力 1 件を除く）。
func TestLightReadBudget_DoesNotSelectRunOutputOrError(t *testing.T) {
	for _, sc := range lightBudgetScenarios {
		t.Run(sc.name, func(t *testing.T) {
			f := newLightBudgetFixture(t, sc)
			want := lightBudgetSnapshot(t, f)
			if !strings.Contains(want, lightReasonMarker) {
				t.Fatalf("triage reason missing: %s", want)
			}
			mexec(t, f.s, `ALTER TABLE run RENAME COLUMN error TO error_hidden`)
			if got := lightBudgetSnapshot(t, f); got != want {
				t.Fatalf("response changed when the error column is unreadable:\n%s", got)
			}
			// 仕分け待ちを外した同じ状態で、出力の列が読めなくても同じ応答になる（仕分け待ちの理由だけが出力を読む）。
			mexec(t, f.s, `UPDATE challenge SET status = 'classified' WHERE status = 'unclassified'`)
			wantNoTriage := lightBudgetSnapshot(t, f)
			if strings.Contains(wantNoTriage, lightReasonMarker) {
				t.Fatalf("unexpected triage reason without a triage challenge")
			}
			mexec(t, f.s, `ALTER TABLE run RENAME COLUMN output TO output_hidden`)
			if got := lightBudgetSnapshot(t, f); got != wantNoTriage {
				t.Fatalf("response changed when the output column is unreadable:\n%s", got)
			}
		})
	}
}

// 変更の前に取った応答（testdata/light_read_budget_golden.json）と同じ中身になる。LIGHT_READ_UPDATE=1 で取り直す（変更前のコードで取ること）。
func TestLightReadBudget_ResponsesMatchThePreChangeGolden(t *testing.T) {
	var sb strings.Builder
	for _, sc := range lightBudgetScenarios {
		f := newLightBudgetFixture(t, sc)
		sb.WriteString("## " + sc.name + "\n" + lightBudgetSnapshot(t, f) + "\n")
	}
	got := sb.String()
	path := filepath.Join("testdata", "light_read_budget_golden.json")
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
	for _, m := range []string{lightOutputMarker, lightErrorMarker} {
		if strings.Contains(got, m) {
			t.Errorf("marker %q leaked into a response", m)
		}
	}
}
