package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// 計画の承認の後にタスクを足す判断にも、変えた後の 1 回の実行の上限と大きさごとの枠を効かせる
// （docs/features/settings-apply-to-running-cycle.md）。実ストアと偽の判断の IF で確かめる。

// expandWithDecl は、始めの宣言 start で足す処理を 1 回呼ぶ。
func (f *paFixture) expandWithDecl(t *testing.T, inv JudgmentInvoker, start *AgentDeclaration) *J2AutoResult {
	t.Helper()
	in := f.input(inv, f.beginCycle(t, 300), nil)
	in.AgentDecl = start
	res, err := f.s.expandAutoJ2(context.Background(), in)
	if err != nil {
		t.Fatalf("expandAutoJ2: %v", err)
	}
	return res
}

func expandAddWith(impl, review float64, afterExpand bool) string {
	return expandAddWithKey("c", impl, review, afterExpand)
}

func expandAddWithKey(key string, impl, review float64, afterExpand bool) string {
	return expandAddOutput(func(ts []map[string]any) {
		ts[0]["key"], ts[0]["title"] = key, "続き "+key
		ts[0]["budget_impl_usd"], ts[0]["budget_review_usd"] = impl, review
		if afterExpand {
			ts[0]["expand_after"] = true
		}
	})
}

const runLimitLine = "1 回の実装の枠として選べる額の上限: "

func TestExpandLive_RunLimitChangedFromTheCycleStartIsUsedForTheInputAndTheCheck(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		start     float64 // サイクルの始めの値
		pinned    float64 // 宣言に置いた値
		impl      float64
		wantAdded bool
	}{
		{"下げた後に、超える枠は足されない", 200, 1.5, 2, false},
		{"下げた後に、ちょうど同じ額は足される", 200, 2, 2, true},
		{"上げた後に、始めの上限を超える枠が足される", 1, 2, 2, true},
		{"上げた後でも、新しい上限を超える枠は足されない", 1, 2, 2.5, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := expandDoneFixture(t)
			start := *f.agent
			start.MaxRunBudgetUSD = c.start
			pinRunLimit(t, f.s, c.pinned)
			inv := &expandRecorder{out: []byte(expandAddWith(c.impl, 0.5, false))}
			f.expandWithDecl(t, inv, &start)
			if inv.count() != 1 {
				t.Fatalf("J2 calls = %d, want 1", inv.count())
			}
			if text := allSectionsText(inv.calls[0].Sections); !strings.Contains(text, runLimitLine+trimFloat(c.pinned)+" USD") {
				t.Errorf("input lacks the pinned limit %v:\n%s", c.pinned, text)
			}
			if got := f.taskByKey(t, "c") != nil; got != c.wantAdded {
				t.Errorf("task c added = %v, want %v", got, c.wantAdded)
			}
			if start.MaxRunBudgetUSD != c.start {
				t.Errorf("the caller's declaration was changed: %v", start.MaxRunBudgetUSD)
			}
		})
	}
}

// 足す判断が動いている間に変えても、その 1 件は始めたときの値で検査され、次の足す判断から新しい値になる。
func TestExpandLive_RunLimitChangedWhileTheJudgmentRunsAppliesFromTheNextOne(t *testing.T) {
	t.Parallel()
	f := expandDoneFixture(t)
	pinRunLimit(t, f.s, 2)
	var texts []string
	inv := &fakeJudgmentInvoker{}
	inv.onInvoke = func(in JudgmentLaunchInput) {
		texts = append(texts, allSectionsText(in.Sections))
		if len(texts) == 1 {
			pinRunLimit(t, f.s, 1.5) // 1 件目の判断が動いている間に変える
			inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(expandAddWith(2, 0.5, true))}
			return
		}
		inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(expandAddWithKey("d", 2, 0.5, false))}
	}
	f.expandWithDecl(t, inv, f.agent)
	if f.taskByKey(t, "c") == nil {
		t.Fatalf("task c was not added: it must be checked against the limit it started with (2)")
	}
	f.setTaskStatus(t, "c", TaskStatusDone)
	f.expandWithDecl(t, inv, f.agent)
	if len(texts) != 2 {
		t.Fatalf("invocations = %d, want 2", len(texts))
	}
	if !strings.Contains(texts[0], runLimitLine+"2 USD") || !strings.Contains(texts[1], runLimitLine+"1.5 USD") {
		t.Errorf("limits in the inputs are wrong:\n%s\n---\n%s", texts[0], texts[1])
	}
	if f.taskByKey(t, "d") != nil {
		t.Errorf("task d (2 > 1.5) was added: the second judgment must use the new limit")
	}
}

// 宣言を読めなくすると、次の足す判断は最後に読めた値を使う。
func TestExpandLive_UnreadableDeclarationKeepsTheLastReadLimit(t *testing.T) {
	t.Parallel()
	f := expandDoneFixture(t)
	pinRunLimit(t, f.s, 2)
	if got := f.s.liveDeclaration(f.agent).MaxRunBudgetUSD; got != 2 { // 読めて、2 を覚える
		t.Fatalf("live limit = %v, want 2", got)
	}
	cyc := f.beginCycle(t, 300) // 宣言が読めるうちに周を始める
	writeAgentJSONAt(t, f.s.Workspace(), `{broken`)
	inv := &expandRecorder{out: []byte(expandAddWith(2.5, 0.5, false))}
	in := f.input(inv, cyc, nil)
	res, err := f.s.expandAutoJ2(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if inv.count() != 1 {
		t.Fatalf("J2 calls = %d, want 1 (result %+v)", inv.count(), res)
	}
	if text := allSectionsText(inv.calls[0].Sections); !strings.Contains(text, runLimitLine+"2 USD") {
		t.Errorf("input lacks the last read limit 2:\n%s", text)
	}
	if f.taskByKey(t, "c") != nil {
		t.Errorf("task c (2.5 > 2) was added: the last read limit was not used")
	}
}

// 枠の記録が無い古いタスクの見込みは、足す処理の始めに読み直した大きさごとの枠で数えられる。
func TestExpandLive_SizeBudgetChangeReachesTheEstimateOfOldTasks(t *testing.T) {
	t.Parallel()
	f := expandDoneFixture(t)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE task SET budget_impl_micros = NULL, budget_review_micros = NULL WHERE challenge_id = ?`, f.cid())
		return err
	})
	pinSizeImpl(t, f.s, 6)
	inv := &expandRecorder{out: []byte(expandAskOutput)}
	f.expandWithDecl(t, inv, f.agent)
	if inv.count() != 1 {
		t.Fatalf("J2 calls = %d, want 1", inv.count())
	}
	// 見込み = 2 タスク × (大きさ M の実装の枠 6 + 既定の確認の枠 30)。古い枠（始めの値）のままなら、この額にならない。
	if text := allSectionsText(inv.calls[0].Sections); !strings.Contains(text, "見込み: 72 USD") {
		t.Errorf("input lacks the estimate 72 USD computed from the new size budget:\n%s", text)
	}
}
