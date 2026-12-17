package core

// このファイルは、1 回の実行の上限（max_run_budget_usd）と大きさごとの枠（size_budgets_usd）が、動いているサイクルの次の起動と
// 次の計画から効くことを、実ストアと一時の置き場の宣言で確かめる
// （docs/features/settings-apply-to-running-cycle.md §承認済みの計画の枠と、1 回の実行の上限・§そのほかの設定）。
// 途中の変更は、偽の委譲先・偽の判断点が呼ばれた所で宣言のファイルを書き換えて作る（時計の待ちには頼らない）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// pinAgentKeys は、宣言のファイルのトップレベルのキーを kv の値にする（ほかの欄はそのまま）。サイクルを止め直さずに設定を変えたのと同じ。
func pinAgentKeys(t *testing.T, ws string, kv map[string]any) {
	t.Helper()
	doc := map[string]any{}
	if data, err := os.ReadFile(agentFilePath(ws)); err == nil {
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil || doc == nil {
			t.Fatalf("agent.json is not readable: %v", err)
		}
	}
	for k, v := range kv {
		doc[k] = v
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentFilePath(ws), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// pinRunLimit は 1 回の実行の上限を usd にする。
func pinRunLimit(t *testing.T, s *Store, usd float64) {
	t.Helper()
	pinAgentKeys(t, s.Workspace(), map[string]any{"max_run_budget_usd": usd})
}

// pinSizeImpl は大きさ M（と S・L）の実装の枠を usd にする。
func pinSizeImpl(t *testing.T, s *Store, usd float64) {
	t.Helper()
	pinAgentKeys(t, s.Workspace(), map[string]any{"size_budgets_usd": map[string]any{
		"S": map[string]any{"impl": usd}, "M": map[string]any{"impl": usd}, "L": map[string]any{"impl": usd}}})
}

func ptrUSD(v float64) *float64 { return &v }

// taskWithImpl は枠の額を書いた計画のタスク（impl が nil なら額を書かない）。
func taskWithImpl(key string, impl *float64) map[string]any {
	m := j2TestTask(key, "main-repo", "impl")
	if impl != nil {
		m["budget_impl_usd"], m["budget_review_usd"] = *impl, 20.0
	}
	return m
}

// planWithTasks は、タスクが tasks の承認済みの計画の構造化した出力。
func planWithTasks(tasks ...map[string]any) string {
	return planSpec(func(m map[string]any) {
		t := make([]any, 0, len(tasks))
		for _, x := range tasks {
			t = append(t, x)
		}
		m["tasks"] = t
		if len(tasks) >= 2 {
			m["uses_integration"] = true
		}
	})
}

// --- 比べる額の決め方（純粋な関数） ---

func TestDecidePlanRunLimit_AmountTable(t *testing.T) {
	t.Parallel()
	const micro = 1_000_000
	i64 := func(usd int64) *int64 { v := usd * micro; return &v }
	spec := func(budgets ...*float64) *j2ValidatedOutput {
		v := &j2ValidatedOutput{Size: JudgmentSizeM}
		for i, b := range budgets {
			v.Tasks = append(v.Tasks, j2Task{Key: string(rune('a' + i)), BudgetImplUSD: b})
		}
		return v
	}
	live := func(limit, sizeM float64) *AgentDeclaration {
		d := defaultAgentDeclaration()
		d.MaxRunBudgetUSD, d.SizeBudgetsUSD.M.Impl = limit, sizeM
		return d
	}
	task := func(id int64, key string, status TaskStatus, rec *int64) planRunLimitTask {
		return planRunLimitTask{ID: id, Key: key, Status: status, ImplMicros: rec}
	}
	for _, tc := range []struct {
		name      string
		facts     planRunLimitFacts
		plan      *j2ValidatedOutput
		limit     float64
		sizeM     float64
		blocked   map[int64]int64 // タスク ID → 超えた枠の額（USD）。ここに無いタスクは始まる
		blockedBy int64           // blocked のうち 1 件を指す（理由の額）
	}{
		// 行 1: 計画に書かれた額。上限と同じ額は始まる・1 小さい上限は始まらない。
		{name: "written 100 limit 100 starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, nil)}}, plan: spec(ptrUSD(100)), limit: 100, sizeM: 50},
		{name: "written 100 limit 99 does not start", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, nil)}}, plan: spec(ptrUSD(100)), limit: 99, sizeM: 50, blocked: map[int64]int64{1: 100}},
		{name: "written 100 limit 80 does not start", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, nil)}}, plan: spec(ptrUSD(100)), limit: 80, sizeM: 50, blocked: map[int64]int64{1: 100}},
		// 行 1 の例: 60 と書いて 120 へ置き直したものは、上限 100 なら始まり 50 なら始まらない（額は書かれた 60）。
		{name: "written 60 replaced to 120 limit 100 starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(120))}, ReplacedTasks: map[int64]bool{1: true}}, plan: spec(ptrUSD(60)), limit: 100, sizeM: 50},
		{name: "written 60 replaced to 120 limit 50 does not start", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(120))}, ReplacedTasks: map[int64]bool{1: true}}, plan: spec(ptrUSD(60)), limit: 50, sizeM: 50, blocked: map[int64]int64{1: 60}},
		{name: "written 100 replaced to 60 limit 80 does not start", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(60))}, ReplacedTasks: map[int64]bool{1: true}}, plan: spec(ptrUSD(100)), limit: 80, sizeM: 50, blocked: map[int64]int64{1: 100}},
		// 行 2: 計画に額が無く、置き直した: 比べずに始まる（タスク指定でも、タスクを指さない古い記録でも）。
		{name: "unwritten replaced task starts under any limit", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(120))}, ReplacedTasks: map[int64]bool{1: true}}, plan: spec(nil), limit: 80, sizeM: 100},
		{name: "unwritten replaced task starts even below the old amount", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(120))}, ReplacedTasks: map[int64]bool{1: true}}, plan: spec(nil), limit: 10, sizeM: 100},
		{name: "unwritten plan-wide replacement starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(120))}, ReplacedPlan: true}, plan: spec(nil), limit: 80, sizeM: 100},
		// 行 3: 記録した額。大きさごとの枠を変えても変わらない。
		{name: "recorded 100 limit 80 does not start though the size budget fell to 60", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(100))}}, plan: spec(nil), limit: 80, sizeM: 60, blocked: map[int64]int64{1: 100}},
		{name: "recorded 100 limit 200 starts though the size budget rose to 250", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(100))}}, plan: spec(nil), limit: 200, sizeM: 250},
		{name: "recorded 100 limit 100 starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(100))}}, plan: spec(nil), limit: 100, sizeM: 10},
		// 行 4: どこにも額が無い古いタスク: その時点の大きさごとの枠。
		{name: "no amount: size budget 100 limit 80 does not start", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, nil)}}, plan: spec(nil), limit: 80, sizeM: 100, blocked: map[int64]int64{1: 100}},
		{name: "no amount: size budget 80 limit 80 starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, nil)}}, plan: spec(nil), limit: 80, sizeM: 80},
		{name: "no amount: size budget 60 limit 80 starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, nil)}}, plan: spec(nil), limit: 80, sizeM: 60},
		// 承認の後に足したタスク（計画の本文に無い key）は、そのタスクだけが始まらない。
		{name: "added task 100 blocks only itself", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(50)), task(2, "added", TaskStatusPending, i64(100))}}, plan: spec(ptrUSD(50)), limit: 80, sizeM: 50, blocked: map[int64]int64{2: 100}},
		// タスクが複数の計画: どれか 1 つが超えれば、計画のタスクは全部始まらない。理由には超えたタスク。
		{name: "two tasks 100 and 50 limit 80: neither starts", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(100)), task(2, "b", TaskStatusPending, i64(50))}}, plan: spec(ptrUSD(100), ptrUSD(50)), limit: 80, sizeM: 50, blocked: map[int64]int64{1: 100, 2: 100}, blockedBy: 100},
		{name: "two tasks 100 and 50 limit 100: both start", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusPending, i64(100)), task(2, "b", TaskStatusPending, i64(50))}}, plan: spec(ptrUSD(100), ptrUSD(50)), limit: 100, sizeM: 50},
		// 済み・取りやめのタスクは数えない。
		{name: "a done task with a written frame over the limit still blocks the rest", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusDone, i64(100)), task(2, "b", TaskStatusPending, i64(50))}}, plan: spec(ptrUSD(100), ptrUSD(50)), limit: 80, sizeM: 50, blocked: map[int64]int64{2: 100}},
		{name: "a done task without a written frame is not counted", facts: planRunLimitFacts{Tasks: []planRunLimitTask{task(1, "a", TaskStatusDone, i64(100)), task(2, "b", TaskStatusPending, i64(50))}}, plan: spec(nil, ptrUSD(50)), limit: 80, sizeM: 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v := decidePlanRunLimit(tc.facts, tc.plan, live(tc.limit, tc.sizeM))
			for _, tk := range tc.facts.Tasks {
				if tk.Status == TaskStatusDone {
					continue // 済みのタスクは始める対象ではない（超えた額を数えるだけ）
				}
				blocks := v.blocksFor(tk.ID)
				want, isBlocked := tc.blocked[tk.ID]
				if isBlocked != (len(blocks) > 0) {
					t.Fatalf("task %d: blocks = %+v, want blocked=%v", tk.ID, blocks, isBlocked)
				}
				if !isBlocked {
					continue
				}
				if tc.blockedBy != 0 {
					want = tc.blockedBy
				}
				found := false
				for _, b := range blocks {
					if microsToUSD(b.FrameMicro) == float64(want) {
						found = true
					}
				}
				if !found {
					t.Errorf("task %d: blocks = %+v, want one with frame %d USD", tk.ID, blocks, want)
				}
			}
		})
	}
}

// 理由の文: 枠の額・いまの上限・直し方（上限を戻すか、計画を作り直す）・超えたタスクが出る。
func TestPlanRunLimitBlock_DetailNamesTheFrameTheLimitAndTheRemedy(t *testing.T) {
	t.Parallel()
	d := planRunLimitBlock{TaskID: 7, FrameMicro: 100_000_000, LimitUSD: 80}.Detail()
	for _, want := range []string{
		"実装の枠 100 USD が、いまの 1 回の実行の上限 80 USD を超えているので始めません。上限を 100 USD 以上に戻すか、計画を作り直してください",
		"T-7",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("detail lacks %q:\n%s", want, d)
		}
	}
}

// --- 置き直しの探し方 ---

// 予算の承認の記録のうち、kind が budget・decision が approved・limit_only が 0 のものだけが置き直し。
// タスクを指すものはそのタスク、タスクを指さない古い記録は計画の版が同じものに当たる。課題の上限だけの変更は当たらない。
func TestLoadPlanRunLimitFacts_FindsOnlyTheFrameReplacements(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P2", planSpec(nil))
	cid, _ := parseChallengeID(id)
	tasks := taskRows(t, f.s, cid)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	tid, _ := parseTaskID(tasks[0].ID)
	load := func() planRunLimitFacts {
		var facts planRunLimitFacts
		readForTest(t, f.s, func(tx *sql.Tx) (err error) {
			facts, err = loadPlanRunLimitFacts(context.Background(), tx, cid, 1)
			return err
		})
		return facts
	}
	insert := func(taskID any, version int, limitOnly int) {
		execForTest(t, f.s, `INSERT INTO approval (challenge_id, kind, decision, target_version, actor, channel, verification, decided_at, task_id, limit_only)
			VALUES (?, 'budget', 'approved', ?, 'alice', 'cli', 'tty_confirm', '2026-09-26T00:00:00.000Z', ?, ?)`, cid, version, taskID, limitOnly)
	}
	if got := load(); got.ReplacedPlan || len(got.ReplacedTasks) != 0 {
		t.Fatalf("facts without a budget approval = %+v", got)
	}
	insert(nil, 1, 1) // 課題の上限だけを変えた記録
	insert(nil, 2, 0) // ほかの計画の版を指す、タスクを指さない記録
	if got := load(); got.ReplacedPlan || len(got.ReplacedTasks) != 0 {
		t.Fatalf("facts with a limit-only record and another version's record = %+v", got)
	}
	insert(tid, 1, 0)
	if got := load(); !got.ReplacedTasks[tid] || got.ReplacedPlan {
		t.Fatalf("facts with a task record = %+v", got)
	}
	insert(nil, 1, 0)
	if got := load(); !got.ReplacedPlan {
		t.Fatalf("facts with a version-wide record = %+v", got)
	}
	if len(load().Tasks) != 1 || load().Tasks[0].Key != "t1" {
		t.Errorf("tasks = %+v", load().Tasks)
	}
}

// --- 起動の前の検査（RunDelegation） ---

func notStartedOf(res *DelegateResult, id string) []NotStarted {
	var out []NotStarted
	for _, ns := range res.NotStarted {
		if ns.ChallengeID == id {
			out = append(out, ns)
		}
	}
	return out
}

// 枠 100 USD の承認済みの計画は、始まる前に上限を 80・99 に下げると始まらず（実行が記録されず）、100（ちょうど同じ）なら始まる。
// 始めない理由は plan_unavailable で、枠の額・いまの上限・直し方が detail に出る。上限を枠以上に戻せば、同じ課題が始まる。
func TestRunDelegation_FrameAboveTheLoweredRunLimitIsNotStarted(t *testing.T) {
	t.Parallel()
	for _, limit := range []float64{80, 99} {
		f := newDelegateFixture(t)
		id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
		pinRunLimit(t, f.s, limit)
		res, err := f.run(t, nil)
		if err != nil {
			t.Fatalf("limit %v: RunDelegation: %v", limit, err)
		}
		ns := notStartedOf(res, id)
		if len(ns) != 1 || ns[0].Reason != NotStartedPlanUnavailable {
			t.Fatalf("limit %v: not_started = %+v, want exactly one plan_unavailable", limit, res.NotStarted)
		}
		for _, want := range []string{"実装の枠 100 USD", "いまの 1 回の実行の上限 " + trimFloat(limit) + " USD", "上限を 100 USD 以上に戻すか、計画を作り直してください"} {
			if !strings.Contains(ns[0].Detail, want) {
				t.Errorf("limit %v: detail lacks %q: %s", limit, want, ns[0].Detail)
			}
		}
		if len(f.delegateRuns(t)) != 0 || len(f.deleg.launched()) != 0 {
			t.Errorf("limit %v: a run was recorded or launched", limit)
		}
		// 課題を指定した実行の誤りの文にも同じ内容が出る。
		_, err = f.s.RunDelegation(context.Background(), f.input(f.cycle(t, 300), &id))
		if err == nil || !strings.Contains(err.Error(), "上限を 100 USD 以上に戻すか、計画を作り直してください") {
			t.Errorf("limit %v: explicit run error = %v, want the remedy text", limit, err)
		}
		// サイクルを止め直さなくても、上限を枠以上に戻せば始まる。
		pinRunLimit(t, f.s, 100)
		res, err = f.run(t, nil)
		if err != nil || len(res.Items) != 1 || len(notStartedOf(res, id)) != 0 {
			t.Fatalf("limit %v: after restoring: res = %+v err = %v, want one started item", limit, res, err)
		}
	}
	f := newDelegateFixture(t)
	f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
	pinRunLimit(t, f.s, 100)
	if res, err := f.run(t, nil); err != nil || len(res.Items) != 1 {
		t.Fatalf("limit exactly the frame: res = %+v err = %v, want it to start", res, err)
	}
}

// 計画に額が無く、置き直しも無いタスクは、承認のときにタスクへ記録した額と上限の比べで決まり、大きさごとの枠を変えても変わらない。
// 記録も無い古いタスクは、その時点の大きさごとの枠と比べ、上限以下ならその枠で始まる。置き直したタスクは上限と比べずに始まる。
func TestRunDelegation_FrameSourceWithoutAnAmountInThePlan(t *testing.T) {
	t.Parallel()
	setRecord := func(f *delegateFixture, id string, usd any) {
		cid, _ := parseChallengeID(id)
		execForTest(t, f.s, `UPDATE task SET budget_impl_micros = ? WHERE challenge_id = ?`, usd, cid)
	}
	t.Run("recorded amount is compared; the size budget is not", func(t *testing.T) {
		t.Parallel()
		f := newDelegateFixture(t)
		id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", nil)))
		setRecord(f, id, 100_000_000)
		pinAgentKeys(t, f.s.Workspace(), map[string]any{"max_run_budget_usd": 80})
		pinSizeImpl(t, f.s, 60) // 大きさごとの枠を一緒に下げても、記録した 100 USD で比べる
		res, err := f.run(t, nil)
		if err != nil {
			t.Fatal(err)
		}
		ns := notStartedOf(res, id)
		if len(ns) != 1 || ns[0].Reason != NotStartedPlanUnavailable || !strings.Contains(ns[0].Detail, "実装の枠 100 USD") {
			t.Fatalf("not_started = %+v, want plan_unavailable with the recorded 100 USD", res.NotStarted)
		}
		// 大きさごとの枠を上げただけでは、記録した枠 100 は上限 200 の下で始まる。
		pinRunLimit(t, f.s, 200)
		pinSizeImpl(t, f.s, 250)
		if res, err = f.run(t, nil); err != nil || len(res.Items) != 1 {
			t.Fatalf("res = %+v err = %v, want the recorded 100 USD to start under limit 200", res, err)
		}
	})
	t.Run("no record: the size budget at that time is compared", func(t *testing.T) {
		t.Parallel()
		f := newDelegateFixture(t)
		id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", nil)))
		setRecord(f, id, nil)
		pinSizeImpl(t, f.s, 100)
		pinRunLimit(t, f.s, 80)
		res, err := f.run(t, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ns := notStartedOf(res, id); len(ns) != 1 || !strings.Contains(ns[0].Detail, "実装の枠 100 USD") {
			t.Fatalf("not_started = %+v, want the size budget 100 USD as the frame", res.NotStarted)
		}
		pinSizeImpl(t, f.s, 80) // 上限と同じ額なら始まる
		if res, err = f.run(t, nil); err != nil || len(res.Items) != 1 {
			t.Fatalf("res = %+v err = %v, want frame 80 under limit 80 to start", res, err)
		}
	})
	t.Run("a replaced frame starts without the comparison and the budget follows it", func(t *testing.T) {
		t.Parallel()
		f := newDelegateFixture(t)
		id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", nil)))
		cid, _ := parseChallengeID(id)
		setRecord(f, id, 120_000_000) // 承認のとき 100 だった枠を、人が 120 へ置き直した後
		tid, _ := parseTaskID(taskRows(t, f.s, cid)[0].ID)
		execForTest(t, f.s, `INSERT INTO approval (challenge_id, kind, decision, target_version, actor, channel, verification, decided_at, task_id, limit_only)
			VALUES (?, 'budget', 'approved', 1, 'alice', 'cli', 'tty_confirm', '2026-09-26T00:00:00.000Z', ?, 0)`, cid, tid)
		pinRunLimit(t, f.s, 80)
		res, err := f.run(t, nil)
		if err != nil || len(res.Items) != 1 || len(notStartedOf(res, id)) != 0 {
			t.Fatalf("res = %+v err = %v, want the replaced task to start under limit 80", res, err)
		}
		// 課題の上限だけを変える記録（limit_only）は置き直しに当たらない。
	})
}

// 承認の後に足したタスクが上限を超えたときは、そのタスクだけが始まらない。計画のほかのタスクは始まる。
// 計画のタスクが複数あり 1 つが超えると、どれも始まらず、理由には超えたタスクが出る（ほかの課題のタスクは始まる）。
// 統合先を使う課題のタスクは契約の形（form: cli）の委譲先だけが起動できるので、その形の接続ツールで確かめる。
func TestRunDelegation_AddedTaskAndMultiTaskPlans(t *testing.T) {
	t.Parallel()
	started := func(t *testing.T, f *contractFixture) (map[string]int, []NotStarted) {
		f.client.uniqueRunIDs = true // 複数のタスクの実行が同じ外部の実行 ID を持たないようにする
		in := f.input(f.cycle(t, 300), nil)
		in.Contract = f.client
		res, err := f.s.RunDelegation(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, it := range res.Items {
			out[it.ChallengeID]++
		}
		return out, res.NotStarted
	}
	t.Run("an added task over the limit is dropped alone", func(t *testing.T) {
		t.Parallel()
		f := newContractFixtureWith(t, contractConnectorsJSON)
		id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(50)), taskWithImpl("t2", ptrUSD(50))))
		cid, _ := parseChallengeID(id)
		// 計画の承認の後に足したタスク（計画の本文に無い key）。枠 100 USD。
		execForTest(t, f.s, `INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, repo, operation, status, created_at, updated_at, budget_impl_micros, budget_review_micros)
			VALUES (?, 1, 'added', 'added', 'b', 'd', 'main-repo', 'impl', 'pending', '2026-09-26T00:00:00.000Z', '2026-09-26T00:00:00.000Z', 100000000, 20000000)`, cid)
		pinRunLimit(t, f.s, 80)
		got, notStarted := started(t, f)
		// 1 課題で同時に進めるのは 1 件なので、始まるのは元の計画のタスクの 1 件で、足した 100 USD のタスクではない。
		if got[id] != 1 {
			t.Fatalf("started tasks of the challenge = %d, want one of the original tasks", got[id])
		}
		if n := f.count(t, `SELECT COUNT(*) FROM contract_run c JOIN task k ON k.id = c.task_id WHERE k.challenge_id = `+strconv.FormatInt(cid, 10)+` AND k.key = 'added'`); n != 0 {
			t.Fatalf("the added task was started")
		}
		var ns []NotStarted
		for _, n := range notStartedOf(&DelegateResult{NotStarted: notStarted}, id) {
			if n.Reason == NotStartedPlanUnavailable {
				ns = append(ns, n)
			}
		}
		if len(ns) != 1 || !strings.Contains(ns[0].Detail, "実装の枠 100 USD") {
			t.Fatalf("not_started = %+v, want one plan_unavailable naming the added 100 USD task", notStarted)
		}
	})
	t.Run("one task over the limit stops every task of the plan and other challenges go on", func(t *testing.T) {
		t.Parallel()
		f := newContractFixtureWith(t, contractConnectorsJSON)
		two := f.newInProgress(t, "two", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100)), taskWithImpl("t2", ptrUSD(50))))
		other := f.newInProgress(t, "other", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(30))))
		pinRunLimit(t, f.s, 80)
		got, notStarted := started(t, f)
		if got[two] != 0 || got[other] != 1 {
			t.Fatalf("started = %v, want no task of %s and the task of %s", got, two, other)
		}
		ns := notStartedOf(&DelegateResult{NotStarted: notStarted}, two)
		if len(ns) != 1 || ns[0].Reason != NotStartedPlanUnavailable || !strings.Contains(ns[0].Detail, "実装の枠 100 USD") || strings.Contains(ns[0].Detail, "実装の枠 50 USD") {
			t.Fatalf("not_started = %+v, want one reason naming only the 100 USD task", notStarted)
		}
		// 上限を 100 へ戻せば、止めていた計画のタスクが候補に載る（サイクルを止め直さなくてよい）。
		pinRunLimit(t, f.s, 100)
		twoID, _ := parseChallengeID(two)
		ones, ok, reason, err := f.s.loadPlanCandidates(context.Background(), f.input(f.cycle(t, 300), nil), twoID)
		if err != nil || !ok || len(ones) != 2 {
			t.Fatalf("after restoring the limit: ones = %d ok = %v reason = %q err = %v, want both tasks of %s", len(ones), ok, reason, err, two)
		}
	})
}

// 候補を集めた後、起動の直前に上限が下がって枠を超えたときは、理由を残さず読み飛ばさず、plan_unavailable の理由として返す。
func TestExecutePlan_LimitLoweredAfterCollectingIsReportedNotSkipped(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
	in := f.input(f.cycle(t, 300), nil)
	plan, err := f.s.planDelegation(context.Background(), in, []int64{mustChallengeID(t, id)})
	if err != nil || len(plan.candidates) != 1 || len(plan.notStarted) != 0 {
		t.Fatalf("plan = %+v err = %v, want one candidate collected", plan, err)
	}
	pinRunLimit(t, f.s, 80) // 集めた後、起動の前
	res, err := f.s.executePlan(context.Background(), in, nil, plan)
	if err != nil {
		t.Fatal(err)
	}
	ns := notStartedOf(res, id)
	if len(res.Items) != 0 || len(ns) != 1 || ns[0].Reason != NotStartedPlanUnavailable || !strings.Contains(ns[0].Detail, "上限を 100 USD 以上に戻すか、計画を作り直してください") {
		t.Fatalf("result = %+v, want one plan_unavailable reason and no start", res)
	}
	if len(f.delegateRuns(t)) != 0 {
		t.Error("a run was recorded")
	}
}

// 枠が空くのを待っている間に上限が下がったら、許可の後の読み直しで始まらず、理由が 1 件出る。先に動いていたタスクは最後まで進む。
func TestRunDelegation_LimitLoweredWhileWaitingForASlot(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	// 同じスロット（slot1）を使う 2 課題。先の課題が動いている間、後の課題が枠を待つ。
	first := f.newInProgress(t, "first", "P1", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
	second := f.newInProgress(t, "second", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
	f.deleg.onInvoke = func(DelegateLaunchInput) { pinRunLimit(t, f.s, 80) }
	res, err := f.run(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ChallengeID != first || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("items = %+v, want only the first challenge, run to the end", res.Items)
	}
	ns := notStartedOf(res, second)
	if len(ns) != 1 || ns[0].Reason != NotStartedPlanUnavailable || !strings.Contains(ns[0].Detail, "いまの 1 回の実行の上限 80 USD") {
		t.Fatalf("not_started = %+v, want one plan_unavailable reason for the waiting challenge", res.NotStarted)
	}
	if got := len(f.deleg.launched()); got != 1 {
		t.Errorf("launches = %d, want 1 (the waiting one is not started)", got)
	}
}

// 子の問いに答えた後の、同じ委譲の中の再開は、動いているタスクの続きなので、途中で下げた上限で止めない。
func TestRunDelegation_ResumeAfterAnswerIsNotStoppedByALoweredLimit(t *testing.T) {
	t.Parallel()
	f := childReportFixture(t)
	id := f.newInProgress(t, "t", "P1", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
	f.deleg.queue = []JudgmentLaunchOutput{minorQuestionsOut(), {Result: RunResultSucceeded, StructuredOutput: reportJSON(nil), ReportedTotalCostUSD: float64Ptr(1)}}
	n := 0
	f.deleg.onInvoke = func(DelegateLaunchInput) {
		if n++; n == 1 {
			pinRunLimit(t, f.s, 80) // 最初の起動の後、答えを渡して再開する前に下げる
		}
	}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("B|docs/a.md", "ANSWER-TWO|docs/a.md"))}}
	f.runWithSV(t, r, id)
	launches := f.deleg.launched()
	if len(launches) != 2 || !launches[1].IsResume {
		t.Fatalf("launches = %d (%+v), want the first launch and a resume under the lowered limit", len(launches), launches)
	}
}

// --- 起動・判断のときに読み直す（上げる依頼・反映の依頼・仕様の下書き・計画） ---

// 仕様の下書きに渡す上限額は、直前に変えた 1 回の実行の上限と専用の上限の小さい方になる。
func TestStartSpecDraft_BudgetFollowsTheRunLimitChangedJustBefore(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		declared *float64
		limit    float64
		want     string
	}{
		"limit below the dedicated one": {float64Ptr(8), 5, "5"},
		"limit above the dedicated one": {float64Ptr(8), 100, "8"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSDSFixture(t)
			f.flowConnector().SpecDraftBudgetUSD = tc.declared
			f.record(t, "x", SpecDraft{})
			pinRunLimit(t, f.s, tc.limit) // サイクルの始めの値（f.agent）とは別の値を、起動の直前に置く
			f.delegate(t, 100)
			command := f.client.starts[0]
			if got := command[indexOf(command, "--budget-usd")+1]; got != tc.want {
				t.Fatalf("--budget-usd = %s, want %s", got, tc.want)
			}
		})
	}
}

func indexOf(ss []string, v string) int {
	for i, s := range ss {
		if s == v {
			return i
		}
	}
	return -1
}

// 反映の依頼に渡す上限額は、直前に変えた 1 回の実行の上限になる。
func TestExecuteReleases_ReflectBudgetFollowsTheRunLimitChangedJustBefore(t *testing.T) {
	t.Parallel()
	f := newReflFixture(t)
	pinRunLimit(t, f.s, 33) // f.agent の始めの値は 5
	f.started(t)
	var got int64
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT max_budget_usd FROM run WHERE reflect = 1 ORDER BY id DESC LIMIT 1`).Scan(&got)
	})
	if got != usdToMicros(33) {
		t.Fatalf("reflect run max_budget_usd = %d, want %d", got, usdToMicros(33))
	}
}

// 次に作る計画は、新しい値で入力が組み立てられ、検査される。計画を作っている途中で変えても、その計画は作り始めたときの値で検査され、
// 次の課題の入力と検査は新しい値になる。
func TestPlanAutoJ2_RunLimitIsReadPerChallenge(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	first := f.newClassified(t, "first", "P1")
	second := f.newClassified(t, "second", "P2")
	var texts []string
	inv := &fakeJudgmentInvoker{}
	inv.onInvoke = func(in JudgmentLaunchInput) {
		texts = append(texts, allSectionsText(in.Sections))
		if len(texts) == 1 {
			pinRunLimit(t, f.s, 10) // 1 件目の判断が動いている間に変える
		}
		inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded,
			StructuredOutput: j2OutputFor(false, func(m map[string]any) { m["budget_impl_usd"] = 25; m["budget_review_usd"] = 10 })}
	}
	pinRunLimit(t, f.s, 60) // サイクルの始めの値（200）とは別の値。次に作る計画は、この値で作られる
	res, err := f.run(t, inv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 {
		t.Fatalf("invocations = %d, want 2", len(texts))
	}
	if !strings.Contains(texts[0], "1 回の実装の枠として選べる額の上限: 60 USD") {
		t.Errorf("first input lacks the new limit 60:\n%s", texts[0])
	}
	if !strings.Contains(texts[1], "1 回の実装の枠として選べる額の上限: 10 USD") {
		t.Errorf("second input lacks the changed limit 10:\n%s", texts[1])
	}
	byID := map[string]J2AutoItem{}
	for _, it := range res.Items {
		byID[it.ChallengeID] = it
	}
	if r := byID[first.ID].Result; r != RunResultSucceeded {
		t.Errorf("first plan result = %s, want it checked against the limit it started with (60)", r)
	}
	if r := byID[second.ID].Result; r == RunResultSucceeded {
		t.Errorf("second plan result = %s, want it rejected against the new limit 10", r)
	}
}

// 大きさごとの枠も計画ごとに読み直す: 次に作る計画の入力に新しい枠が出て、枠の額を書かない計画は新しい枠で検査される。
func TestPlanAutoJ2_SizeBudgetsAreReadPerChallenge(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "sized", "P1")
	pinRunLimit(t, f.s, 40)
	pinSizeImpl(t, f.s, 45) // 大きさ S の枠 45 は上限 40 を超える
	var text string
	inv := &fakeJudgmentInvoker{}
	inv.onInvoke = func(in JudgmentLaunchInput) { text = allSectionsText(in.Sections) }
	inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: j2OutputFor(false, nil)}
	res, err := f.run(t, inv, idPtr(ch.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "45") {
		t.Errorf("input does not show the new size budget 45:\n%s", text)
	}
	if len(res.Items) != 1 || res.Items[0].Result == RunResultSucceeded {
		t.Fatalf("items = %+v, want the plan without an amount rejected (frame 45 > limit 40)", res.Items)
	}
}

// 大きさごとの枠を計画を作っている途中で変えても、その計画は作り始めたときの枠で検査され、次の課題の入力と検査は新しい枠になる。
// 枠の額を書かない出力にして、検査に使われるのが大きさごとの枠であることを確かめる。
func TestPlanAutoJ2_SizeBudgetsChangedMidPlanApplyFromTheNextChallenge(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	first := f.newClassified(t, "first", "P1")
	second := f.newClassified(t, "second", "P2")
	pinRunLimit(t, f.s, 40)
	pinSizeImpl(t, f.s, 33) // 始めの枠は上限以下
	var texts []string
	inv := &fakeJudgmentInvoker{}
	inv.onInvoke = func(in JudgmentLaunchInput) {
		texts = append(texts, allSectionsText(in.Sections))
		if len(texts) == 1 {
			pinSizeImpl(t, f.s, 47) // 1 件目の判断が動いている間に、上限より大きい枠へ変える
		}
		inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: j2OutputFor(false, nil)}
	}
	res, err := f.run(t, inv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 {
		t.Fatalf("invocations = %d, want 2", len(texts))
	}
	if !strings.Contains(texts[0], "33") || strings.Contains(texts[0], "47") {
		t.Errorf("first input must show the previous size budget 33 only:\n%s", texts[0])
	}
	if !strings.Contains(texts[1], "47") {
		t.Errorf("second input lacks the changed size budget 47:\n%s", texts[1])
	}
	byID := map[string]J2AutoItem{}
	for _, it := range res.Items {
		byID[it.ChallengeID] = it
	}
	if r := byID[first.ID].Result; r != RunResultSucceeded {
		t.Errorf("first plan result = %s, want it checked against the frame it started with (33 <= 40)", r)
	}
	if r := byID[second.ID].Result; r == RunResultSucceeded {
		t.Errorf("second plan result = %s, want it rejected against the new frame 47 > limit 40", r)
	}
}
