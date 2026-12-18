package core

// 動いているサイクルが、自動でサイクルを始めるか（auto_cycle）と自走のモード（autonomy）を、決める時点の宣言で見る
// （docs/features/settings-apply-to-running-cycle.md §自動でサイクルを始めるか・§自走のモード・§宣言を読めないとき）。
// 途中の変更は、偽の判断点・偽の書き出し・偽の委譲先が呼ばれた所で宣言のファイルを書き換えて作る（時計に頼らない）。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

// 宣言を読めなくする 3 通りの壊し方（JSON の途中で切れたもの・cycle_budget_usd が 0・知らないキー）。
var liveBreakages = map[string]string{
	"truncated json":    `{"auto_cycle": `,
	"zero cycle budget": `{"cycle_budget_usd": 0}`,
	"unknown key":       `{"no_such_key": 1}`,
}

// cycleRowCount は、サイクルの記録（周の行）の件数。
func cycleRowCount(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM cycle`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// recordStartedCycle は、本番の配線（CLI が CycleStart を呼んで周を作る）の代わりに、周の行だけを 1 件作る（排他は取らない）。
// 始める処理の差し替えがこれを呼ぶので、始まったかを周の記録の増減で見られる。
func recordStartedCycle(s *Store, side CycleSide) error {
	_, err := s.BeginCycle(context.Background(), BeginCycleInput{Trigger: "continue", BudgetUSD: 300, Side: side})
	return err
}

// --- 自動でサイクルを始めるか: 続きのサイクル ---

// AC-76ab4d6f・AC-22e340ac・AC-970c0777・AC-606596da（続きのサイクル）: サイクルの終わりの、続きを始めるかの決めは、決める直前に読み直した値で行う。
// 「しない」へ変えても残りの仕事は最後まで進んで settled で終わり、続きは始まらない。「する」へ変えれば、いま始められるものがあるときだけ始まる。
// 読めなければ（最後に読めた値が「する」でも）始めず、ContinueErr が ErrConfigInvalid になる。
func TestAutoStartLive_ContinueIsDecidedByTheValueReadWhenDeciding(t *testing.T) {
	t.Parallel()
	type tc struct {
		name         string
		start        bool   // サイクルの始めの値
		during       string // 書き出しの段（終わりの決めの直前）に宣言のファイルへ置く本文
		work         bool   // いま始められるものが残るか
		wantCalls    int
		wantConfigEr bool
	}
	cases := []tc{
		{"turned off during the cycle", true, `{"auto_cycle":false}`, true, 0, false},
		{"stays on", true, `{"auto_cycle":true}`, true, 1, false},
		{"turned on during the cycle", false, `{"auto_cycle":true}`, true, 1, false},
		{"turned on but nothing to start", false, `{"auto_cycle":true}`, false, 0, false},
		{"stays off", false, `{"auto_cycle":false}`, true, 0, false},
	}
	for name, broken := range liveBreakages {
		cases = append(cases, tc{"unreadable after the last readable value was on: " + name, true, broken, true, 0, true})
		cases = append(cases, tc{"unreadable and nothing to start: " + name, true, broken, false, 0, false})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newRoundsFixture(t)
			f.startOut(contractOut(ContractStateRunning, nil, nil))
			f.reads(contractOut(ContractStateRunning, nil, nil), reviewWaitOut())
			f.seedLearnAndImprove(t)
			f.agent.AutoCycle = c.start
			if c.work {
				f.lateWork(t)
			}
			f.wg.changed = true
			prev := f.wg.onCommit
			f.wg.onCommit = func() {
				if prev != nil {
					prev()
				}
				writeAgentJSONAt(t, f.s.Workspace(), c.during)
			}
			p := &continueProbe{}
			in := f.input(f.invoker(t))
			hook := p.hook(f)
			in.Continue = func(ctx context.Context) error {
				if err := hook(ctx); err != nil {
					return err
				}
				return recordStartedCycle(f.s, CycleSideNone)
			}
			startDecl := *f.agent

			res := f.runCycle(t, in)
			if got, want := cycleRowCount(t, f.s), 1+c.wantCalls; got != want {
				t.Errorf("サイクルの記録 = %d 件, want %d（このサイクルと、始めた続き %d 件）", got, want, c.wantCalls)
			}

			if res.Cycle.EndReason != CycleEndSettled {
				t.Fatalf("end_reason = %q, want settled（残りの仕事は最後まで進む）", res.Cycle.EndReason)
			}
			if got := f.status(t, f.cid); got != StatusDone {
				t.Errorf("status = %s, want done（値を変えても、走っているサイクルの仕事は打ち切らない）", got)
			}
			if p.calls != c.wantCalls || res.Continued != (c.wantCalls == 1) {
				t.Errorf("Continue calls = %d, Continued = %v, want %d calls", p.calls, res.Continued, c.wantCalls)
			}
			if c.wantConfigEr != errors.Is(res.ContinueErr, ErrConfigInvalid) {
				t.Errorf("ContinueErr = %v, want ErrConfigInvalid = %v", res.ContinueErr, c.wantConfigEr)
			}
			if !reflect.DeepEqual(*f.agent, startDecl) {
				t.Errorf("サイクルが持つ宣言が書き換わった: %+v", f.agent)
			}
		})
	}
}

// AC-606596da: 壊した後、決める前に直せば、直した値で決まる（直すまでの間に始まらなかったものを、直った後の決めで始める）。
func TestAutoStartLive_RepairedBeforeDecidingStartsAgain(t *testing.T) {
	t.Parallel()
	f := settledFixtureWithLateWork(t)
	prev := f.wg.onCommit
	f.wg.onCommit = func() {
		prev()
		_ = f.s.liveDeclaration(f.agent)
		writeAgentJSONAt(t, f.s.Workspace(), `{"auto_cycle":`)
		writeAgentJSONAt(t, f.s.Workspace(), `{"auto_cycle":true}`)
	}
	p := &continueProbe{}
	in := f.input(f.invoker(t))
	in.Continue = p.hook(f)
	res := f.runCycle(t, in)
	if p.calls != 1 || res.ContinueErr != nil {
		t.Errorf("Continue calls = %d, ContinueErr = %v, want 1 and nil", p.calls, res.ContinueErr)
	}
}

// 宣言のファイルが無いときは、最後に読めた値ではなく既定値（auto_cycle は「する」）で決まる。
func TestAutoStartLive_MissingFileMeansTheDefault(t *testing.T) {
	t.Parallel()
	f := settledFixtureWithLateWork(t)
	f.agent.AutoCycle = false
	prev := f.wg.onCommit
	f.wg.onCommit = func() {
		prev()
		if err := os.Remove(agentFilePath(f.s.Workspace())); err != nil {
			t.Error(err)
		}
	}
	p := &continueProbe{}
	in := f.input(f.invoker(t))
	in.Continue = p.hook(f)
	f.runCycle(t, in)
	if p.calls != 1 {
		t.Errorf("Continue calls = %d, want 1（ファイルが無ければ既定値の「する」）", p.calls)
	}
}

// --- 自動でサイクルを始めるか: 振り返りの側と、振り返りの後の計画の側 ---

// AC-76ab4d6f・AC-22e340ac・AC-606596da（振り返りの側・計画の側）: 振り返りの側の周が、終わりに自分を始め直すか・計画の側を始めるかは、
// 判断点（学び）を呼んでいる間に変えた値で決まる。
func TestAutoStartLive_RetroRestartAndPlanSideFollowTheValueReadWhenDeciding(t *testing.T) {
	t.Parallel()
	type tc struct {
		name    string
		start   bool
		during  string
		warm    bool // 書き換える前に 1 度読ませる（最後に読めた値を作る）
		started bool
	}
	cases := []tc{
		{"turned off while the learn judgment runs", true, `{"auto_cycle":false}`, false, false},
		{"stays on", true, `{"auto_cycle":true}`, false, true},
		{"turned on while the learn judgment runs", false, `{"auto_cycle":true}`, false, true},
	}
	for name, broken := range liveBreakages {
		cases = append(cases, tc{"unreadable: " + name, true, broken, true, false})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newRetroFixture(t)
			f.agent.MemoryDir, f.agent.MemoryDirDeclared = "mem", true
			f.agent.AutoCycle = c.start
			f.followup = []any{map[string]any{"title": "続き", "description": "残った項目"}}
			f.learnable(t, StatusDone)
			newSideUnclassified(t, f.s, "to classify")
			in := f.input(CycleSideRetro)
			var once, change sync.Once
			in.WorkspaceGit = &fakeWorkspaceGit{changed: true, sha: "abc", onCommit: func() {
				once.Do(func() { f.learnable(t, StatusDone) })
			}}
			f.before = func(j JudgmentPoint) {
				if j != JudgmentJ6 {
					return
				}
				change.Do(func() {
					if c.warm {
						f.s.readLiveSettings()
					}
					writeAgentJSONAt(t, f.s.Workspace(), c.during)
				})
			}
			restarted := 0
			var started []CycleSide
			in.Continue = func(context.Context) error { restarted++; return nil }
			in.StartSide = func(_ context.Context, side CycleSide) error {
				started = append(started, side)
				return recordStartedCycle(f.s, side)
			}
			f.run(t, in)
			wantRows := 1
			if c.started {
				wantRows = 2
			}
			if got := cycleRowCount(t, f.s); got != wantRows {
				t.Errorf("サイクルの記録 = %d 件, want %d", got, wantRows)
			}
			if c.started {
				if restarted != 1 || len(started) != 1 || started[0] != CycleSidePlan {
					t.Errorf("restarted = %d, started = %v, want 1 and the plan side", restarted, started)
				}
				return
			}
			if restarted != 0 || len(started) != 0 {
				t.Errorf("restarted = %d, started = %v, want nothing started", restarted, started)
			}
		})
	}
}

// AC-76ab4d6f・AC-22e340ac・AC-606596da（振り返りの側を始める）: 計画の側・実行の側のサイクルの終わりに、振り返りの側を始めるかも、
// 決める直前に読み直した値で見る。
func TestAutoStartLive_RetroSideIsStartedByTheValueReadWhenDeciding(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		start   bool
		during  string
		warm    bool
		started bool
	}{
		{"turned off", true, `{"auto_cycle":false}`, false, false},
		{"turned on", false, `{"auto_cycle":true}`, false, true},
		{"unreadable after the last readable value was on", true, `{"auto_cycle": `, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newRetroFixture(t)
			f.agent.AutoCycle = c.start
			f.learnable(t, StatusDone)
			in := f.input(CycleSideExec)
			var started []CycleSide
			in.StartSide = func(_ context.Context, side CycleSide) error {
				started = append(started, side)
				return recordStartedCycle(f.s, side)
			}
			if c.warm {
				f.s.readLiveSettings()
			}
			writeAgentJSONAt(t, f.s.Workspace(), c.during)
			rows := cycleRowCount(t, f.s)
			if err := f.s.startRetroIfDue(context.Background(), in, false); err != nil {
				t.Fatal(err)
			}
			wantRows := rows
			if c.started {
				wantRows++
			}
			if got := cycleRowCount(t, f.s); got != wantRows {
				t.Errorf("サイクルの記録 = %d 件, want %d", got, wantRows)
			}
			if got := len(started) == 1 && started[0] == CycleSideRetro; got != c.started || (!c.started && len(started) != 0) {
				t.Errorf("started = %v, want the retro side started = %v", started, c.started)
			}
		})
	}
}

// --- 自動でサイクルを始めるか: 計画の承認の後の実行の側 ---

// AC-76ab4d6f・AC-22e340ac・AC-606596da（計画の承認の後の実行の側）。
func TestAutoStartLive_ExecSideAfterThePlanApprovalFollowsTheValueReadWhenDeciding(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		start   bool
		during  string
		warm    bool
		started bool
	}{
		{"turned off", true, `{"autonomy":"delegated","auto_cycle":false}`, false, false},
		{"turned on", false, `{"autonomy":"delegated","auto_cycle":true}`, false, true},
		{"unreadable after the last readable value was on", true, `{"auto_cycle": `, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			f.agent.AutoCycle = c.start
			if err := os.MkdirAll(filepath.Join(f.s.Workspace(), ".flywheel"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.s.Workspace(), ".flywheel", "connectors.json"), []byte(delegateConnectorsJSON), 0o644); err != nil {
				t.Fatal(err)
			}
			f.awaiting(t, "start-exec", paSpec(nil))
			f.approve("ok")
			f.stage(t)
			if c.warm {
				f.s.readLiveSettings()
			}
			writeAgentJSONAt(t, f.s.Workspace(), c.during)
			var started []CycleSide
			in := CycleRunInput{AgentDecl: f.agent, Side: CycleSidePlan, StartSide: func(_ context.Context, side CycleSide) error {
				started = append(started, side)
				return recordStartedCycle(f.s, side)
			}}
			rows := cycleRowCount(t, f.s)
			if err := f.s.startExecAfterPlanApproval(context.Background(), in, f.cycle); err != nil {
				t.Fatal(err)
			}
			wantRows := rows
			if c.started {
				wantRows++
			}
			if got := cycleRowCount(t, f.s); got != wantRows {
				t.Errorf("サイクルの記録 = %d 件, want %d", got, wantRows)
			}
			if got := len(started) == 1 && started[0] == CycleSideExec; got != c.started || (!c.started && len(started) != 0) {
				t.Errorf("started = %v, want the exec side started = %v", started, c.started)
			}
		})
	}
}

// --- 自走のモード: スーパーバイザーの段 ---

// stageAsIs は、f.agent を宣言のファイルへ置かずに、そのままサイクルの始めの宣言として段を回す（途中で書き換えた宣言を上書きしない）。
func (f *svFixture) stageAsIs(t *testing.T) CyclePhaseResult {
	t.Helper()
	res, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.agent, Invoker: f.inv}, f.cycle, nil)
	if err != nil {
		t.Fatalf("superviseStage: %v", err)
	}
	return res
}

// AC-6b707230: 止まり 2 件の 1 件目の判断中に控えめへ変えると、1 件目の結果は使われ、2 件目は判断点を呼ばず、記録も書かず、スーパーバイザー待ちのまま
// 人の番に残る。標準へ戻せば、まだ誰も判断していない 2 件目は再び渡り、人へ上げた 1 件目は渡し直さない。サイクルが持つ宣言は書き換えない。
func TestSuperviseStageLive_CautiousDuringTheFirstJudgmentLeavesTheRestForTheOwner(t *testing.T) {
	t.Parallel()
	f := newSVFixture(t)
	first := f.pendingHold(t, StopKindFactsUnmet)
	second := f.pendingHold(t, StopKindFactsUnmet)
	f.inv.result = svResult(nil) // escalate
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		if len(f.inputs) == 1 {
			writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"cautious"}`)
		}
	}
	before := *f.agent
	writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"standard"}`)

	res := f.stageAsIs(t)

	if len(f.inputs) != 1 || res.SuperviseProcessed != 1 {
		t.Fatalf("SV calls = %d, processed = %d, want 1 and 1", len(f.inputs), res.SuperviseProcessed)
	}
	if r := f.holdRow(t, first); r.state.String != "escalated" || len(f.actions(t, first)) != 1 {
		t.Errorf("first hold = %+v, actions = %d, want the result of the running judgment used", r, len(f.actions(t, first)))
	}
	if r := f.holdRow(t, second); r.state.String != "pending" || len(f.actions(t, second)) != 0 {
		t.Errorf("second hold = %+v, actions = %d, want it left pending with no record", r, len(f.actions(t, second)))
	}
	if !reflect.DeepEqual(*f.agent, before) {
		t.Errorf("サイクルが持つ宣言が書き換わった: %+v", f.agent)
	}

	// 標準へ戻す。人へ上げた 1 件目は渡し直さず、まだ誰も判断していない 2 件目は再び渡る。
	writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"standard"}`)
	f.inv.onInvoke = func(in JudgmentLaunchInput) { f.inputs = append(f.inputs, in) }
	f.stageAsIs(t)
	if len(f.inputs) != 2 || f.holdRow(t, second).state.String != "escalated" || len(f.actions(t, first)) != 1 {
		t.Errorf("SV calls = %d, second = %+v, first actions = %d, want 2 calls, second escalated, first untouched", len(f.inputs), f.holdRow(t, second), len(f.actions(t, first)))
	}
}

// AC-6b707230: スーパーバイザーの段を回すかは、決めるときの値で見る。控えめで始めて途中で標準へ変えれば回り、標準で始めて控えめへ変えれば回らない。
func TestSuperviseStageLive_WhetherToRunTheStageIsDecidedByTheValueReadWhenDeciding(t *testing.T) {
	t.Parallel()
	f := newSVFixture(t)
	f.pendingHold(t, StopKindFactsUnmet)
	f.inv.result = svResult(nil)
	f.agent.Supervisor, f.agent.Autonomy = false, AutonomyCautious // サイクルの始めの値は控えめ
	writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"cautious"}`)
	if res := f.stageAsIs(t); !res.Skipped || len(f.inputs) != 0 {
		t.Fatalf("cautious: skipped = %v, calls = %d, want skipped", res.Skipped, len(f.inputs))
	}
	writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"standard"}`)
	if res := f.stageAsIs(t); res.Skipped || res.SuperviseProcessed != 1 {
		t.Errorf("turned to standard: skipped = %v, processed = %d, want the stage run", res.Skipped, res.SuperviseProcessed)
	}

	g := newSVFixture(t)
	g.pendingHold(t, StopKindFactsUnmet)
	g.inv.result = svResult(nil)
	writeAgentJSONAt(t, g.s.Workspace(), `{"autonomy":"cautious"}`)
	if res := g.stageAsIs(t); !res.Skipped || len(g.inputs) != 0 {
		t.Errorf("standard to cautious: skipped = %v, calls = %d, want skipped", res.Skipped, len(g.inputs))
	}
}

// AC-6b707230（読めない間）: 宣言を読めない間、止まりの渡し先は最後に読めた値で続き、直せば直した値になる。
func TestSuperviseStageLive_UnreadableKeepsTheLastReadableMode(t *testing.T) {
	t.Parallel()
	for name, broken := range liveBreakages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSVFixture(t)
			f.pendingHold(t, StopKindFactsUnmet)
			f.inv.result = svResult(nil)
			f.agent.Supervisor, f.agent.Autonomy = false, AutonomyCautious // サイクルの始めの値は控えめ
			writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"standard"}`)
			_ = f.s.liveDeclaration(f.agent) // 最後に読めた値は標準
			writeAgentJSONAt(t, f.s.Workspace(), broken)
			if res := f.stageAsIs(t); res.Skipped || res.SuperviseProcessed != 1 {
				t.Fatalf("unreadable: skipped = %v, processed = %d, want the last readable mode (standard) to be used", res.Skipped, res.SuperviseProcessed)
			}
		})
	}
}

// 見送りの上限に達した止まりは、控えめの間は、オーナーへ上げる処理もしない（記録を書き換えない）。
func TestSuperviseStageLive_DeferExhaustedHoldIsNotEscalatedWhileCautious(t *testing.T) {
	t.Parallel()
	f := newSVFixture(t)
	id := f.pendingHold(t, StopKindFactsUnmet)
	f.exec(t, `UPDATE hold SET deferred_count = ?`, supervisorDeferLimit)
	writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"cautious"}`)
	f.stageAsIs(t)
	if r := f.holdRow(t, id); r.state.String != "pending" || len(f.actions(t, id)) != 0 {
		t.Errorf("hold = %+v, actions = %d, want it left untouched while cautious", r, len(f.actions(t, id)))
	}
}

// --- 自走のモード: 結果の保留（完了の検証） ---

// AC-6b707230: 完了の検証が「判断できない」とした保留を誰に渡すかは、判断が終わった時点の値で決まる（両方向）。読めなければ最後に読めた値。
func TestAutonomyLive_VerifyUncertainHoldFollowsTheModeReadWhenTheJudgmentEnds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		cautious bool // サイクルの始めの値
		during   string
		warm     bool
		wantStop string
	}{
		{"standard to cautious", false, `{"autonomy":"cautious"}`, false, "verify_uncertain/<null>"},
		{"cautious to standard", true, `{"autonomy":"standard"}`, false, "verify_uncertain/pending"},
		{"unreadable keeps the last readable standard", true, `{"autonomy":"standard"`, true, "verify_uncertain/pending"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newJ5Fixture(t, "impl")
			f.agent.Supervisor = !c.cautious
			f.delegateToVerifying(t, "C-1")
			f.j5.result = j5Out("uncertain", nil, "QUESTION-FOR-HUMAN")
			capture := f.j5.onInvoke
			f.j5.onInvoke = func(in JudgmentLaunchInput) {
				capture(in)
				if c.warm {
					writeAgentJSONAt(t, f.s.Workspace(), `{"autonomy":"standard"}`)
					f.s.readLiveSettings()
				}
				writeAgentJSONAt(t, f.s.Workspace(), c.during)
			}
			if _, err := f.verify(t, nil); err != nil {
				t.Fatal(err)
			}
			wantLastHoldStop(t, f.s, c.wantStop)
		})
	}
}

// --- 自走のモード: 契約の実行の問い ---

// AC-6b707230: 契約の実行が出した問いを誰に渡すかは、状態の確認 1 件ごとに読み直した値で決まる（両方向）。
func TestAutonomyLive_ContractQuestionFollowsTheModeReadForEachPoll(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		startCaut   bool
		file        string
		wantSVCalls int
		wantSVState bool
	}{
		{"standard to cautious", false, `{"autonomy":"cautious"}`, 0, false},
		{"cautious to standard", true, `{"autonomy":"standard"}`, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := contractSVFixture(t, contractConnectorsJSON)
			f.agent.Supervisor = !tc.startCaut
			f.waitFor(t, ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "Q"})
			writeAgentJSONAt(t, f.s.Workspace(), tc.file)
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("A|docs/a.md"))}}
			reps, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client,
				CycleID: f.cycle(t, 300), Reconcile: f.branches, Judgment: r})
			if err != nil || len(reps) != 1 {
				t.Fatalf("poll = %+v, %v", reps, err)
			}
			if len(r.svSeen) != tc.wantSVCalls {
				t.Errorf("SV calls = %d, want %d", len(r.svSeen), tc.wantSVCalls)
			}
			if !tc.wantSVState {
				if f.queryString(t, `SELECT supervisor_state FROM hold`).Valid || !reps[0].Held {
					t.Errorf("want a hold left for the owner (supervisor_state NULL), reports = %+v", reps)
				}
			}
		})
	}
}

// AC-6b707230: 委譲先の子が問いを返して終わったとき、その問いを誰に渡すかは、委譲が終わった時点の値で決まる（長い委譲の前の値ではない。両方向）。
func TestAutonomyLive_ChildQuestionFollowsTheModeReadWhenTheDelegationEnds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		cautious  bool
		during    string
		wantCalls int
	}{
		{"standard to cautious while the child runs", false, `{"autonomy":"cautious"}`, 0},
		{"cautious to standard while the child runs", true, `{"autonomy":"standard"}`, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := childReportFixture(t)
			f.agent.Supervisor = !c.cautious
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			f.deleg.result = minorQuestionsOut()
			f.deleg.onInvoke = func(DelegateLaunchInput) { writeAgentJSONAt(t, f.s.Workspace(), c.during) }
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
			f.runWithSV(t, r, id)
			if len(r.svSeen) != c.wantCalls {
				t.Errorf("SV calls = %d, want %d", len(r.svSeen), c.wantCalls)
			}
			if c.wantCalls == 0 && f.holdCount(t) != 1 {
				t.Errorf("holds = %d, want 1 (the owner's)", f.holdCount(t))
			}
		})
	}
}

// AC-6b707230: 委譲の連続の失敗の上限に達した保留を誰に渡すかは、その保留を作る時点（入力を組み立てた後）の値で決まる（両方向）。
func TestAutonomyLive_DelegationFailureLimitHoldFollowsTheModeReadWhenHolding(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		cautious bool
		file     string
		want     string
	}{
		{"cautious to standard", true, `{"autonomy":"standard"}`, "delegate_stopped/pending"},
		{"standard to cautious", false, `{"autonomy":"cautious"}`, "delegate_stopped/<null>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newResumeFixture(t)
			f.agent.Supervisor = !c.cautious
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), failOut(RunResultErrored)}
			f.runDelegation(t, id)
			f.runDelegation(t, id)
			in := f.input(f.cycle(t, 300), nil)
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			if _, err := f.s.RunDelegation(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			wantLastHoldStop(t, f.s, c.want)
		})
	}
}

// AC-970c0777・完了条件 2（後半）: 回りの途中（委譲先の状態を読み直す待ちの所。まだ検証などが残る時点）で auto_cycle を変えても、残りの仕事は
// 最後まで進んで done・settled で終わる。「しない」へ変えれば続きの周は増えず、「する」へ変えれば増える。
func TestAutoStartLive_ChangingItBetweenRoundsKeepsTheRemainingWorkGoing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		start     bool
		during    string
		wantCycle int
	}{
		{"turned off between rounds", true, `{"auto_cycle":false}`, 1},
		{"turned on between rounds", false, `{"auto_cycle":true}`, 2},
		{"unchanged on", true, `{"auto_cycle":true}`, 2},
		{"unchanged off", false, `{"auto_cycle":false}`, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newRoundsFixture(t)
			f.startOut(contractOut(ContractStateRunning, nil, nil))
			f.reads(contractOut(ContractStateRunning, nil, nil), reviewWaitOut())
			f.seedLearnAndImprove(t)
			f.lateWork(t) // 終わりに、いま始められるものが残る
			f.agent.AutoCycle = c.start
			f.onWait = func(ctx context.Context, n int) error {
				if n == 1 {
					// 検証がまだ残っている時点（最初の待ち）で変える。
					if st := f.status(t, f.cid); st == StatusDone {
						t.Errorf("the work was already done at the first wait; the change would not be mid-run")
					}
					writeAgentJSONAt(t, f.s.Workspace(), c.during)
				}
				return ctx.Err()
			}
			in := f.input(f.invoker(t))
			in.Continue = func(context.Context) error { return recordStartedCycle(f.s, CycleSideNone) }

			res := f.runCycle(t, in)

			if res.Cycle.EndReason != CycleEndSettled || f.status(t, f.cid) != StatusDone {
				t.Errorf("end_reason = %q, status = %s, want settled and done（途中で変えても、残りの仕事は最後まで進む）", res.Cycle.EndReason, f.status(t, f.cid))
			}
			if got := cycleRowCount(t, f.s); got != c.wantCycle {
				t.Errorf("サイクルの記録 = %d 件, want %d", got, c.wantCycle)
			}
		})
	}
}

// AC-6b707230: 回りをまたいでモードを変えると、段を処理した回りの件数と手は、後の回りで段が飛ばされても、飛ばした段の表示に隠れない。
// 標準で始めて途中で控えめへ変えても、控えめで始めて途中で標準へ変えても、段は「飛ばした」ではなく、処理した件数が出る。
func TestSuperviseStageLive_ChangingTheModeBetweenRoundsKeepsTheProcessedCount(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		start, after string
	}{
		{"standard then cautious", `{"autonomy":"standard"}`, `{"autonomy":"cautious"}`},
		{"cautious then standard", `{"autonomy":"cautious"}`, `{"autonomy":"standard"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newRoundsFixture(t)
			f.startOut(contractOut(ContractStateRunning, nil, nil))
			f.reads(contractOut(ContractStateRunning, nil, nil), reviewWaitOut())
			if _, err := holdViaEntrance(t, f.s, StatusVerifying, HoldKindHuman, HoldOptionsInput{StopKind: StopKindFactsUnmet, SupervisorEnabled: true}); err != nil {
				t.Fatal(err)
			}
			base := f.invoker(t)
			inv := &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
				if c.Judgment == JudgmentSV {
					f.mu.Lock()
					f.judged = append(f.judged, c.Judgment)
					f.mu.Unlock()
					return svResult(nil)
				}
				return base.handle(c)
			}}
			f.onWait = func(ctx context.Context, n int) error {
				if n == 1 {
					writeAgentJSONAt(t, f.s.Workspace(), c.after)
				}
				return ctx.Err()
			}
			in := f.input(inv)
			writeAgentJSONAt(t, f.s.Workspace(), c.start) // f.input が置いた値を、この試験の始めの値にする
			res := f.runCycle(t, in)
			var sup *CyclePhaseResult
			for i := range res.Phases {
				if res.Phases[i].Phase == CyclePhaseSupervise {
					sup = &res.Phases[i]
				}
			}
			if sup == nil {
				t.Fatal("スーパーバイザーの段が結果に無い")
			}
			if sup.SuperviseProcessed != 1 || sup.Skipped {
				t.Errorf("supervise = skipped %v, processed %d, hands %v, want not skipped and 1 processed", sup.Skipped, sup.SuperviseProcessed, sup.SuperviseHands)
			}
		})
	}
}

// 回りの段の結果を足し合わせるとき、段を 1 回でも回していれば飛ばした段にしない（順番を問わない）。両方飛ばしたときだけ飛ばした段のまま。
func TestMergeRoundPhases_SkippedOnlyWhenEveryRoundSkipped(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ first, second, want bool }{
		{false, true, false}, {true, false, false}, {false, false, false}, {true, true, true},
	} {
		got := mergeRoundPhases(
			[]CyclePhaseResult{{Phase: CyclePhaseSupervise, Skipped: c.first, SuperviseProcessed: 1}},
			[]CyclePhaseResult{{Phase: CyclePhaseSupervise, Skipped: c.second}})
		if got[0].Skipped != c.want || got[0].SuperviseProcessed != 1 {
			t.Errorf("skipped %v then %v: skipped = %v, processed = %d, want %v and 1", c.first, c.second, got[0].Skipped, got[0].SuperviseProcessed, c.want)
		}
	}
}
