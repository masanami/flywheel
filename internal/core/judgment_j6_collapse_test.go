package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// 費用 0 の契約の実行を大量に持つ課題でも、J6 の入力の実行の一覧は委譲・判断点・失敗の件数と
// 種別と結果の組の数に収まり、作業ログの before・after は上限で切れる（実ストア）。
func TestLearnJ6_Input_CollapsesZeroCostRunsAndCapsActivityValues(t *testing.T) {
	t.Parallel()
	d := newDelegateFixture(t)
	f := newJ6FixtureOn(t, d.s)
	c := d.newInProgress(t, "collapse", "P1", planSpec(nil))
	cid := mustCID(t, c)
	now := formatTimestamp(time.Now())

	const contractRuns = 1100
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		ins := func(kind, judgment, result string, cost any, output string) error {
			var j any
			if judgment != "" {
				j = judgment
			}
			_, err := tx.Exec(`INSERT INTO run (challenge_id, kind, judgment, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, output)
				VALUES (?, ?, ?, 1, 's', 1, 'h', ?, ?, ?, ?, 1000000, 'impl', ?, ?)`, cid, kind, j, now, now, now, result, cost, output)
			return err
		}
		for i := 0; i < contractRuns; i++ {
			var cost any
			if i%2 == 0 {
				cost = 0
			}
			if err := ins("contract", "", "succeeded", cost, ""); err != nil {
				return err
			}
		}
		for i := 0; i < 3; i++ {
			if err := ins("delegate", "", "succeeded", 0, `{"assumptions":["DELEGATE-REPORT"]}`); err != nil {
				return err
			}
		}
		if err := ins("judgment", "J5", "succeeded", 0, ""); err != nil {
			return err
		}
		if err := ins("contract", "", "errored", 0, ""); err != nil {
			return err
		}
		return ins("contract", "", "succeeded", 500000, "") // 費用が 0 でない
	}); err != nil {
		t.Fatal(err)
	}

	long := strings.Repeat("あ", 400) // 1200 バイト
	short := "in_progress"
	f.exec(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after) VALUES (?, 'a', 'cli', 'none', 'challenge', ?, 'edit', ?, ?)`, now, cid, long, short)
	d.setStatus(t, c, "done")
	f.occ(t, c, "completion_approved", "good", nil)
	f.mustLearn(t, nil)

	in := f.inputs[0]
	runs := f.section(t, in, "実行の一覧と委譲の報告")
	lines := 0
	for _, l := range strings.Split(runs, "\n") {
		if strings.HasPrefix(l, "- ") {
			lines++
		}
	}
	// 委譲 3 + 判断点 1 + 失敗 1 + 費用が 0 でない 1 + まとめた行 1（契約の succeeded）。
	if lines != 7 {
		t.Errorf("run lines = %d, want 7:\n%s", lines, runs)
	}
	if n := strings.Count(runs, "DELEGATE-REPORT"); n != 3 {
		t.Errorf("delegate reports = %d, want 3", n)
	}
	if n := strings.Count(runs, "結果: errored"); n != 1 {
		t.Errorf("errored rows = %d, want 1", n)
	}
	if !strings.Contains(runs, "まとめた行 / 種別: contract / 結果: succeeded / 件数: 1100 / ID の範囲: R-") {
		t.Errorf("no collapsed row:\n%s", runs)
	}
	// まとめた行は末尾にある。
	if last := runs[strings.LastIndex(runs, "\n- ")+1:]; !strings.HasPrefix(last, "- まとめた行") {
		t.Errorf("last row = %q", last)
	}

	act := f.section(t, in, "作業ログ")
	if !utf8.ValidString(act) {
		t.Error("activity section is not valid UTF-8")
	}
	if !strings.Contains(act, "バイト省略）") || strings.Contains(act, long) {
		t.Errorf("long before not capped:\n%s", act)
	}
	if !strings.Contains(act, "after: "+short) {
		t.Errorf("short value changed:\n%s", act)
	}
}

func TestJ6ActivityValue(t *testing.T) {
	t.Parallel()
	if got := j6ActivityValue("a\n  b"); got != "a b" {
		t.Errorf("got %q", got)
	}
	exact := strings.Repeat("x", maxJ6ActivityValueBytes)
	if got := j6ActivityValue(exact); got != exact {
		t.Error("value at the limit changed")
	}
	got := j6ActivityValue(strings.Repeat("あ", 300)) // 900 バイト。512 は文字の途中（170 文字 = 510）
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "（390 バイト省略）") {
		t.Errorf("got %q", got)
	}
}

func TestJ6Collapsible(t *testing.T) {
	t.Parallel()
	zero, one := int64(0), int64(1)
	cases := []struct {
		r    runRow
		want bool
	}{
		{runRow{Kind: runKindContract, Result: runResultSucceeded}, true},
		{runRow{Kind: runKindContract, Result: runResultSucceeded, CostUSD: &zero}, true},
		{runRow{Kind: runKindContract, Result: runResultSucceeded, CostUSD: &one}, false},
		{runRow{Kind: runKindContract, Result: runResultErrored}, false},
		{runRow{Kind: runKindContract, Result: runResultBudgetExhausted}, false},
		{runRow{Kind: runKindContract}, false},
		{runRow{Kind: runKindDelegate, Result: runResultSucceeded}, false},
		{runRow{Kind: runKindJudgment, Result: runResultSucceeded}, false},
	}
	for i, c := range cases {
		if got := j6Collapsible(c.r); got != c.want {
			t.Errorf("case %d = %v", i, got)
		}
	}
}
