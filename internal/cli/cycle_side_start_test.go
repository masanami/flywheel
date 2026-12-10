package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/server"
)

// 区切り S4e-1: 操作の後の自動の開始と、`cycle` の --side・sides。
// startWorkspace は、計画の側の仕事（未分類の C-1・計画の承認待ちの C-2）と、実行の側の仕事（C-3 の承認済みの release）を持つ。

func approvedForSideTest(t *testing.T, ws string) string {
	t.Helper()
	runJSON(t, ws, "approve", "C-2", "--relayed", "--session", "s", "--quote", "q", "--no-cycle")
	return "C-2"
}

func holdSideRun(t *testing.T, ws string, side core.CycleSide) {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.BeginCycle(t.Context(), core.BeginCycleInput{Trigger: "cron", BudgetUSD: 10, Exclusive: true, Side: side}); err != nil {
		t.Fatal(err)
	}
}

// AC-fdff2908・b65f10cc・8d4b7253 以外の操作の側: 成立した操作の後は、その側だけを 1 回始める。
// AC-cf9d3bfb・b2b46eed・c08a9210・0daf5518・96f0f2a9・19912a0a。
func TestStartsCycle_OnlyTheSideOfTheOperatedChallenge(t *testing.T) {
	parallelTools(t, false)
	relayed := []string{"--relayed", "--session", "s", "--quote", "q"}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, ws string) []string
		side  core.CycleSide
	}{
		{"計画の承認", func(*testing.T, string) []string { return []string{"approve", "C-2"} }, core.CycleSideExec},
		{"計画の差し戻し", func(*testing.T, string) []string { return []string{"reject", "C-2", "--reason", "r"} }, core.CycleSidePlan},
		{"完了確認の差し戻し", func(t *testing.T, ws string) []string {
			id := approvedForSideTest(t, ws)
			runJSON(t, ws, "submit", id)
			runJSON(t, ws, "verify", id, "--result", "met")
			return []string{"reject", id, "--reason", "r"}
		}, core.CycleSideExec},
		// 統合先を使う課題は分類済へ戻って計画を作り直すので、課題がいる計画の側を始める。
		{"統合先を使う課題の完了確認の差し戻し", func(t *testing.T, ws string) []string {
			id := approvedForSideTest(t, ws)
			runJSON(t, ws, "submit", id)
			runJSON(t, ws, "verify", id, "--result", "met")
			coretest.Exec(t, ws, `UPDATE challenge SET uses_integration = 1 WHERE id = ?`, challengeIDToInternalID(t, id))
			return []string{"reject", id, "--reason", "r"}
		}, core.CycleSidePlan},
		{"承認済みの課題の保留への回答", func(t *testing.T, ws string) []string {
			id := approvedForSideTest(t, ws)
			runJSON(t, ws, "hold", id, "--question", "q")
			return []string{"answer", id, "--answer", "a"}
		}, core.CycleSideExec},
		{"作り直しの回答", func(t *testing.T, ws string) []string {
			id := approvedForSideTest(t, ws)
			runJSON(t, ws, "hold", id, "--question", "q")
			return []string{"answer", id, "--answer", "a", "--replan"}
		}, core.CycleSidePlan},
		{"承認待ちの課題の保留への回答", func(t *testing.T, ws string) []string {
			runJSON(t, ws, "hold", "C-2", "--question", "q", "--kind", "parent_direct") // 承認待ちから入れるのは親が直接行う保留だけ
			return []string{"answer", "C-2", "--answer", "a"}
		}, core.CycleSidePlan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := startWorkspace(t)
			args := append(append(tc.setup(t, ws), relayed...), "--workspace", ws, "--json")
			st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

			code, stdout, stderr := runWithStarter(t, st, args...)

			if code != 0 || !slices.Equal(st.sides, []core.CycleSide{tc.side}) {
				t.Fatalf("exit=%d sides=%v want [%s] stderr=%s", code, st.sides, tc.side, stderr)
			}
			if c := decodeCycle(t, stdout); c["side"] != string(tc.side) || c["reason"] != "started" {
				t.Errorf("cycle = %v", c)
			}
		})
	}
}

// AC-ffcce876・e9799059: 走っているかは、始める側の排他だけで決める。
func TestStartsCycle_RunningIsJudgedPerSide(t *testing.T) {
	parallelTools(t, false)
	for _, tc := range []struct {
		running core.CycleSide
		reason  string
		calls   int
	}{{core.CycleSidePlan, "started", 1}, {core.CycleSideExec, "already_running", 0}} {
		ws := startWorkspace(t)
		holdSideRun(t, ws, tc.running)
		st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

		_, stdout, stderr := runWithStarter(t, st, append(strings.Fields(startArgs), "--workspace", ws, "--json")...)

		if c := decodeCycle(t, stdout); c["reason"] != tc.reason || len(st.calls) != tc.calls {
			t.Errorf("%s running: cycle=%v calls=%v stderr=%s", tc.running, c, st.sides, stderr)
		}
	}
}

// AC-8d4b7253・17474579・20896fb3: 取り込みは計画の側。auto_cycle が偽なら、取り込みも承認もどちらの側も始めない。
func TestStartsCycle_IngestStartsThePlanSideAndAutoCycleOffStartsNothing(t *testing.T) {
	parallelTools(t, false)
	for _, auto := range []bool{true, false} {
		ws := startWorkspace(t)
		writeAgentJSONForTest(t, ws, fmt.Sprintf(`{"position_file": "position.md", "auto_cycle": %v}`, auto))
		writeSourcesDeclaration(t, ws, cycleSourcesJSON)
		issue := marshalFakeGHIssue(t, fakeGHIssue{Number: 1, Title: "i", Body: "b", Repo: "o/r", UpdatedAt: "2026-09-25T09:00:00Z"})
		withFakeGHRoutesOrderedOnPATH(t, []fakeGHRoute{
			fakeGHListRoute("o/r", 1, "["+issue+"]", 0),
			fakeGHGetIssueStatusLineRoute("o/r", 1, "HTTP/2.0 200 OK", issue, 0),
			{match: "repos/o/r/issues/1/comments?per_page=100&page=1", stdout: "[]"},
		}, t.TempDir()+"/order.log")
		st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

		code, stdout, stderr := runWithStarter(t, st, "ingest", "o/r#1", "--workspace", ws, "--json")

		want := []core.CycleSide{core.CycleSidePlan}
		if !auto {
			want = nil
		}
		if code != 0 || !slices.Equal(st.sides, want) || decodeCycle(t, stdout)["side"] != "plan" {
			t.Errorf("auto=%v ingest: exit=%d sides=%v stdout=%s stderr=%s", auto, code, st.sides, stdout, stderr)
		}
		if !auto {
			st = &fakeStarter{launch: server.CycleLaunch{Started: true}}
			code, stdout, stderr := runWithStarter(t, st, append(strings.Fields(startArgs), "--workspace", ws, "--json")...)
			// 承認が成立しなくても始める処理は呼ばれないので、成立と理由も確かめる。
			if code != 0 || decodeCycle(t, stdout)["reason"] != "disabled" || len(st.calls) != 0 {
				t.Errorf("auto_cycle off: approve exit=%d starter=%v stdout=%s stderr=%s", code, st.sides, stdout, stderr)
			}
		}
	}
}

// AC-76ffb177: 完了と反映の承認で課題が done になっても、承認済みの release が残るので実行の側だけが始まる。
// 承認の後の状態（done の課題と承認済みの release だけ）を作り、承認の後の判定を通す。
func TestStartsCycle_CompletionAndReleaseApprovalStartsTheExecSide(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	id := awaitingCompletionWithReleasesForCase(t, ws)
	writeConnectorsJSONForTest(t, ws, releaseConnectorsFixture)
	st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

	code, stdout, stderr := runWithStarter(t, st, "approve", id, "--relayed", "--session", "s", "--quote", "q", "--workspace", ws, "--json")

	if code != 0 || !slices.Equal(st.sides, []core.CycleSide{core.CycleSideExec}) {
		t.Fatalf("exit=%d sides=%v stdout=%s stderr=%s", code, st.sides, stdout, stderr)
	}
	if got := statusOfChallenge(t, ws, id); got != "done" {
		t.Errorf("status = %s, want done", got)
	}
}

func cycleSideRows(t *testing.T, ws string) []string {
	t.Helper()
	var out []string
	for _, r := range coretest.QueryRows(t, ws, `SELECT trigger || ':' || COALESCE(side, '') FROM cycle ORDER BY side, id`) {
		out = append(out, fmt.Sprint(r[0]))
	}
	return out
}

// seedLearnWork は、振り返りの側の仕事（done の課題の、原因が未分類の発生＝学びの対象）を置く。
func seedLearnWork(t *testing.T, ws string) {
	t.Helper()
	id := createTitled(t, ws, "learn-work")
	setChallengeStatusForTest(t, ws, id, "done")
	n := challengeIDToInternalID(t, id)
	coretest.Exec(t, ws, `INSERT INTO occurrence (challenge_id, kind, activity_id, outcome, source, created_at)
		VALUES (?, 'completion_rejected', (SELECT MAX(id) FROM activity), 'bad', 'core', '2026-01-01T00:00:00.000Z')`, n)
}

type sidesDoc struct {
	Cycle  map[string]any `json:"cycle"`
	Phases []any          `json:"phases"`
	Sides  []struct {
		Cycle  map[string]any `json:"cycle"`
		Phases []any          `json:"phases"`
		Side   string         `json:"side"`
	} `json:"sides"`
}

func runSidesCycle(t *testing.T, ws string, args ...string) (int, sidesDoc, string) {
	t.Helper()
	code, stdout, stderr := runWithStarter(t, &fakeStarter{}, append(append([]string{"cycle"}, args...), "--workspace", ws, "--json")...)
	var doc sidesDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("exit=%d stdout=%q stderr=%q: %v", code, stdout, stderr, err)
	}
	return code, doc, stderr
}

func (d sidesDoc) names() []string {
	out := []string{}
	for _, s := range d.Sides {
		out = append(out, s.Side)
	}
	return out
}

// AC-c53c3b44・eb134d06: --side はその側の周を 1 つだけ記録する。
func TestCycleSide_RecordsOneCycleOfThatSide(t *testing.T) {
	parallelTools(t, false)
	for _, side := range []string{"plan", "exec", "retro"} {
		ws := setupWorkspaceWithPosition(t)
		createTitled(t, ws, "work")
		seedExecWork(t, ws)
		seedLearnWork(t, ws)
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")

		code, doc, stderr := runSidesCycle(t, ws, "--side", side)

		if code != 0 || doc.Cycle["side"] != side || doc.Sides != nil {
			t.Errorf("--side %s: exit=%d cycle=%v sides=%v stderr=%s", side, code, doc.Cycle, doc.Sides, stderr)
		}
		if got := cycleSideRows(t, ws); !slices.Equal(got, []string{"manual:" + side}) {
			t.Errorf("--side %s: rows = %v", side, got)
		}
	}
}

// AC-0ffc00fb・76de57ce: 知らない側と、委譲の子の環境からの起動は断り、周を記録しない。
func TestCycleSide_RefusesUnknownSideAndDelegatedChild(t *testing.T) {
	ws := startWorkspace(t)
	for _, args := range [][]string{{"cycle", "--side", "other"}, {"cycle", "--side", "other", "--detach"}} {
		st := &fakeStarter{}
		if code, _, _ := runWithStarter(t, st, append(args, "--workspace", ws, "--json")...); code == 0 || len(st.calls) != 0 {
			t.Errorf("%v: exit=%d calls=%v", args, code, st.calls)
		}
	}
	t.Setenv("FLYWHEEL_DELEGATED_RUN", "R-1")
	// claude を置かないなど別の理由でも 0 でなく終わるので、拒否の誤りであることを確かめる。
	code, _, stderr := runWithStarter(t, &fakeStarter{}, "cycle", "--side", "exec", "--workspace", ws, "--json")
	if code == 0 || !strings.Contains(stderr, string(CodeVerificationRejected)) || !strings.Contains(stderr, core.DelegatedRunEnvVar) {
		t.Errorf("delegated child: exit=%d stderr=%s, want the delegated refusal", code, stderr)
	}
	if got := cycleSideRows(t, ws); len(got) != 0 {
		t.Errorf("cycle rows = %v, want none", got)
	}
}

// AC-522bcce2・48f14026・e7f4fa85・cae4c2e7: 両側を 1 つのプロセスで並べて回し、両側が終わってから終える。
func TestCycle_RunsBothSidesSideBySide(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	createTitled(t, ws, "work")
	seedExecWork(t, ws)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")

	code, doc, stderr := runSidesCycle(t, ws)

	if code != 0 || !slices.Equal(doc.names(), []string{"plan", "exec"}) {
		t.Fatalf("exit=%d sides=%v stderr=%s", code, doc.names(), stderr)
	}
	for _, s := range doc.Sides {
		if s.Cycle["side"] != s.Side || len(s.Phases) == 0 {
			t.Errorf("element = %+v", s)
		}
	}
	if doc.Cycle["side"] != "exec" || fmt.Sprint(doc.Phases) != fmt.Sprint(doc.Sides[1].Phases) {
		t.Errorf("top = %v %v", doc.Cycle, doc.Phases)
	}
	r := coretest.QueryRows(t, ws, `SELECT COUNT(*), SUM(p.started_at <= e.ended_at AND e.started_at <= p.ended_at)
		FROM cycle p JOIN cycle e ON p.side = 'plan' AND e.side = 'exec'`)[0]
	if fmt.Sprint(r[0], r[1]) != "1 1" {
		t.Errorf("pairs/overlapping = %v, want one overlapping pair with both ended", r)
	}
}

// AC-3356af21・2d0ace31: 計画の側がストアの失敗で終わっても、実行の側が終わるのを待ってから、0 でない終了コードで終える。
func TestCycle_OneSideFailingWaitsForTheOtherAndExitsNonZero(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	createTitled(t, ws, "work")
	seedExecWork(t, ws)
	coretest.Exec(t, ws, `CREATE TRIGGER fail_plan BEFORE INSERT ON run
		WHEN (SELECT side FROM cycle WHERE id = NEW.cycle_id) = 'plan' BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	// 順番は待ち合わせで作る: 計画の側は claude を起動する前に失敗するので、claude を呼ぶのは実行の側だけ。
	// その偽の claude は、計画の側の周の終わりを確かめて印のファイルを作るまで終わらない。
	gate := newReleaseGate(t)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{{Match: "", Tag: "held", Stdout: "{}", WaitFirst: gate}}, "")

	type result struct {
		code           int
		stdout, stderr string
	}
	done := make(chan result, 1)
	go func() {
		code, stdout, stderr := runWithStarter(t, &fakeStarter{}, "cycle", "--workspace", ws, "--json")
		done <- result{code, stdout, stderr}
	}()
	// 途中の t.Fatal でも、cycle の goroutine を残さない。
	finished := false
	t.Cleanup(func() {
		if !finished {
			gate.open(t)
			<-done
		}
	})
	deadline := time.Now().Add(60 * time.Second)
	for len(coretest.QueryRows(t, ws, `SELECT 1 FROM cycle WHERE side = 'plan' AND ended_at IS NOT NULL`)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the plan side did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	gate.open(t)
	res := <-done
	finished = true
	code, stderr := res.code, res.stderr
	var doc sidesDoc
	if err := json.Unmarshal([]byte(res.stdout), &doc); err != nil {
		t.Fatalf("exit=%d stdout=%q stderr=%q: %v", code, res.stdout, stderr, err)
	}

	if code == 0 || !strings.Contains(stderr, `"error"`) {
		t.Fatalf("exit=%d stderr=%s, want a failure", code, stderr)
	}
	if !slices.Equal(doc.names(), []string{"plan", "exec"}) || doc.Cycle["side"] != "exec" {
		t.Errorf("sides = %v top = %v", doc.names(), doc.Cycle)
	}
	r := coretest.QueryRows(t, ws, `SELECT p.ended_at < e.ended_at, p.result FROM cycle p JOIN cycle e ON p.side = 'plan' AND e.side = 'exec'`)
	if len(r) != 1 || fmt.Sprintf("%v %v", r[0][0], r[0][1]) != "1 aborted" {
		t.Errorf("plan ended first/result = %v, want the aborted plan side to end before the exec side ended", r)
	}
}

// AC-55abe070・344f98dd・7a7021a7: 走らせる側が 1 つなら、回すのはその側だけで、トップもその側。走っている側は始めず、
// sides に already_running の要素（phases を持たない）として入れる。進むものの数えが 0 でも、排他が生きていれば走っている側。
func TestCycle_SingleRunnableSide(t *testing.T) {
	parallelTools(t, false)
	for _, tc := range []struct {
		name        string
		execRunning bool
		execWork    bool
		sides       []string // "側:reason"（回した側は "側:ran"）
	}{
		{"実行の側が走っていない", false, false, []string{"plan:ran"}},
		{"実行の側が走っていて進むものがある", true, true, []string{"plan:ran", "exec:already_running"}},
		{"実行の側が走っていて数えが 0", true, false, []string{"plan:ran", "exec:already_running"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := setupWorkspaceWithPosition(t)
			createTitled(t, ws, "work")
			if tc.execWork {
				seedExecWork(t, ws)
			}
			if tc.execRunning {
				holdSideRun(t, ws, core.CycleSideExec)
			}
			putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")

			code, doc, stderr := runSidesCycle(t, ws)

			got := []string{}
			for _, s := range doc.Sides {
				if s.Cycle["reason"] == nil {
					got = append(got, s.Side+":ran")
					if s.Cycle["side"] != s.Side || s.Phases == nil {
						t.Errorf("ran element = %+v, want the cycle of that side with phases", s)
					}
					continue
				}
				got = append(got, fmt.Sprint(s.Side, ":", s.Cycle["reason"]))
				if s.Cycle["side"] != s.Side || s.Cycle["started"] != false || s.Phases != nil {
					t.Errorf("already_running element = %+v, want {side, cycle:{reason, started:false, side}} without phases", s)
				}
			}
			if code != 0 || !slices.Equal(got, tc.sides) || doc.Cycle["side"] != "plan" || doc.Cycle["reason"] != nil || doc.Phases == nil {
				t.Errorf("exit=%d sides=%v top=%v stderr=%s", code, got, doc.Cycle, stderr)
			}
			if got := coretest.QueryRows(t, ws, `SELECT COUNT(*) FROM cycle WHERE trigger = 'manual'`)[0][0]; fmt.Sprint(got) != "1" {
				t.Errorf("recorded cycles = %v, want 1", got)
			}
		})
	}
}

// 走らせる側が無く、走っている側（進むものの数えが 0 を含む）だけがあるときは、sides を出さずに locked のエラー。
func TestCycle_OnlyRunningSidesIsLocked(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	holdSideRun(t, ws, core.CycleSideExec)
	putRoutedFakeClaudeOnPATH(t, nil, "")

	requireJSONErrorEnvelope(t, []string{"cycle", "--workspace", ws}, 1, CodeLocked)
	if got := coretest.QueryRows(t, ws, `SELECT COUNT(*) FROM cycle WHERE trigger = 'manual'`)[0][0]; fmt.Sprint(got) != "0" {
		t.Errorf("recorded cycles = %v, want 0", got)
	}
}

// AC-313b81ef・2acf9476・38e45629・2a741d64・dd9b37e5・51e194c8: --detach は進むものがある側ごとに始め、走っている側は already_running。
func TestCycleDetach_PerSide(t *testing.T) {
	parallelTools(t, false)
	for _, tc := range []struct {
		name    string
		ws      func(t *testing.T) string
		running core.CycleSide
		started []core.CycleSide
		sides   []string // "側:reason"
		top     string
	}{
		{"両側", startWorkspace, "", []core.CycleSide{"plan", "exec"}, []string{"plan:started", "exec:started"}, "exec:started"},
		{"実行の側が走っている", startWorkspace, "exec", []core.CycleSide{"plan"}, []string{"plan:started", "exec:already_running"}, "exec:already_running"},
		{"実行の側が走っていて数えが 0", func(t *testing.T) string {
			ws := setupWorkspaceWithPosition(t)
			createTitled(t, ws, "work")
			return ws
		}, "exec", []core.CycleSide{"plan"}, []string{"plan:started", "exec:already_running"}, "exec:already_running"},
		{"計画の側だけ", func(t *testing.T) string {
			ws := setupWorkspaceWithPosition(t)
			createTitled(t, ws, "work")
			return ws
		}, "", []core.CycleSide{"plan"}, []string{"plan:started"}, "plan:started"},
		{"どちらも無い", setupWorkspaceWithPosition, "", nil, []string{}, "<nil>:no_work"},
		{"3 つの側", startAndLearnWorkspace, "", []core.CycleSide{"plan", "exec", "retro"}, []string{"plan:started", "exec:started", "retro:started"}, "exec:started"},
		{"振り返りの側が走っている", startAndLearnWorkspace, "retro", []core.CycleSide{"plan", "exec"}, []string{"plan:started", "exec:started", "retro:already_running"}, "exec:started"},
		{"振り返りの側だけ", func(t *testing.T) string {
			ws := setupWorkspaceWithPosition(t)
			seedLearnWork(t, ws)
			return ws
		}, "", []core.CycleSide{"retro"}, []string{"retro:started"}, "<nil>:no_work"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := tc.ws(t)
			if tc.running != "" {
				holdSideRun(t, ws, tc.running)
			}
			st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

			code, doc, stderr := runSidesCycleWith(t, st, ws)

			got := []string{}
			for _, s := range doc.Sides {
				got = append(got, fmt.Sprint(s.Side, ":", s.Cycle["reason"]))
				if s.Cycle["side"] != s.Side || s.Cycle["started"] != (s.Cycle["reason"] == "started") || s.Phases != nil {
					t.Errorf("element = %+v", s)
				}
			}
			if code != 0 || !slices.Equal(st.sides, tc.started) || !slices.Equal(got, tc.sides) {
				t.Fatalf("exit=%d starter=%v sides=%v stderr=%s", code, st.sides, got, stderr)
			}
			if top := fmt.Sprint(doc.Cycle["side"], ":", doc.Cycle["reason"]); top != tc.top {
				t.Errorf("top = %s, want %s", top, tc.top)
			}
		})
	}
}

// startAndLearnWorkspace は、3 つの側のどれにも始められるものがあるワークスペース。
func startAndLearnWorkspace(t *testing.T) string {
	t.Helper()
	ws := startWorkspace(t)
	seedLearnWork(t, ws)
	return ws
}

// --detach --side retro は、ほかの側に始められるものがあっても、振り返りの側だけを 1 回始める。
func TestCycleDetach_RetroSideOnly(t *testing.T) {
	parallelTools(t, false)
	ws := startAndLearnWorkspace(t)
	st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

	code, stdout, stderr := runWithStarter(t, st, "cycle", "--side", "retro", "--detach", "--workspace", ws, "--json")

	if code != 0 || !slices.Equal(st.sides, []core.CycleSide{core.CycleSideRetro}) {
		t.Fatalf("exit=%d starter=%v stderr=%s", code, st.sides, stderr)
	}
	if c := decodeCycle(t, stdout); c["side"] != "retro" || c["reason"] != "started" {
		t.Errorf("cycle = %v", c)
	}
}

// 側を付けない cycle は振り返りの側も回し、sides の 3 つ目に入れる。トップの cycle・phases には振り返りの側の値を入れない。
func TestCycle_RetroSideIsListedLastAndKeptOutOfTheTop(t *testing.T) {
	parallelTools(t, false)
	for _, tc := range []struct {
		name  string
		other bool // 計画の側と実行の側にも仕事を置く
		sides []string
	}{
		{"3 つの側", true, []string{"plan", "exec", "retro"}},
		{"振り返りの側だけ", false, []string{"retro"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := setupWorkspaceWithPosition(t)
			if tc.other {
				createTitled(t, ws, "work")
				seedExecWork(t, ws)
			}
			seedLearnWork(t, ws)
			putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")

			code, doc, stderr := runSidesCycle(t, ws)

			if code != 0 || !slices.Equal(doc.names(), tc.sides) {
				t.Fatalf("exit=%d sides=%v stderr=%s", code, doc.names(), stderr)
			}
			if last := doc.Sides[len(doc.Sides)-1]; last.Cycle["side"] != "retro" || len(last.Phases) == 0 {
				t.Errorf("retro element = %+v", last)
			}
			if tc.other {
				if doc.Cycle["side"] != "exec" || fmt.Sprint(doc.Phases) != fmt.Sprint(doc.Sides[1].Phases) {
					t.Errorf("top = %v %v, want the exec side", doc.Cycle, doc.Phases)
				}
			} else if doc.Cycle != nil || len(doc.Phases) != 0 {
				t.Errorf("top = %v %v, want no retro values", doc.Cycle, doc.Phases)
			}
		})
	}
}

func runSidesCycleWith(t *testing.T, st *fakeStarter, ws string) (int, sidesDoc, string) {
	t.Helper()
	code, stdout, stderr := runWithStarter(t, st, "cycle", "--detach", "--workspace", ws, "--json")
	var doc sidesDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("exit=%d stdout=%q stderr=%q: %v", code, stdout, stderr, err)
	}
	return code, doc, stderr
}

// 排他を取らない個別の操作の周にも側を記録する（classify --auto・plan --auto は plan、ほかは exec）。
func TestIndividualOperations_RecordTheSide(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	writeConnectorsJSONForTest(t, ws, releaseConnectorsFixture)
	putRoutedFakeClaudeOnPATH(t, nil, "")
	for _, args := range [][]string{{"classify", "--auto"}, {"plan", "--auto"}, {"verify", "--auto"}, {"improve"}, {"learn"}, {"op", "exec"}} {
		runJSON(t, ws, args...)
	}
	want := []string{"verify --auto:exec", "op exec:exec", "classify --auto:plan", "plan --auto:plan", "improve:retro", "learn:retro"}
	if got := cycleSideRows(t, ws); !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

// AC-3c11d5cd: 計画の側のサイクルが終わったとき、実行の側にだけ始められるものがあれば、何も始めない。
func TestCycle_PlanSideDoesNotContinueForExecSideWork(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	seedExecRelease(t, ws)
	createTitled(t, ws, "work")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P4")}, "")
	st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

	code, stdout, stderr := runWithStarter(t, st, "cycle", "--side", "plan", "--workspace", ws, "--json")

	if code != 0 || decodeCycle(t, stdout)["end_reason"] != "settled" || len(st.calls) != 0 {
		t.Fatalf("exit=%d calls=%v stdout=%s stderr=%s", code, st.sides, stdout, stderr)
	}
}

// 両側が失敗したときも、実行の側の実行済みの release はエラーの文言に残る。
func TestCycleSidesOutput_KeepsExecutedReleasesWhenBothSidesFail(t *testing.T) {
	t.Parallel()
	partial := &core.PartialReleaseError{Err: core.ErrStoreError, Items: []core.ReleaseExecItem{{OperationID: "OP-7", MergeCommit: "abc123"}}}

	_, err := cycleSidesOutput([]sideOutcome{{side: core.CycleSidePlan, err: core.ErrStoreError}, {side: core.CycleSideExec, err: partial}})

	if err == nil || !strings.Contains(err.Error(), "OP-7") || !strings.Contains(err.Error(), "abc123") {
		t.Fatalf("err = %v, want the executed release", err)
	}
}
