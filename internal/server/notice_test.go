package server

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// 判断の操作の応答の知らせ（notice）。文は機能要件 1 の 2 つの表のとおり。実ストアで確かめ、サイクルと main マージの起動は差し替える。

// noticeServer は、サイクルと release だけを流す起動を差し替えた server を立てる。
func noticeServer(t *testing.T, ws string, c *startRecorder, r *releaseRecorder) int {
	t.Helper()
	ln, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	s := newServerWithLauncher(ln, []core.FleetWorkspace{{Name: "w", Path: ws}}, eventsConfig{startRelease: r.start}, c.start)
	errc := make(chan error, 1)
	go func() { errc <- s.Serve() }()
	t.Cleanup(func() {
		_ = s.Shutdown()
		<-errc
	})
	return ln.Addr().(*net.TCPAddr).Port
}

func postNotice(t *testing.T, port int, path, body string) (view.OperationNotice, view.CycleStart) {
	t.Helper()
	code, res := apiPost(t, port, path, body)
	if code != 200 {
		t.Fatalf("POST %s = %d %s", path, code, res)
	}
	var doc struct {
		Notice *view.OperationNotice `json:"notice"`
		Cycle  view.CycleStart       `json:"cycle"`
	}
	if err := json.Unmarshal([]byte(res), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Notice == nil || doc.Notice.Warnings == nil {
		t.Fatalf("notice（warnings は空の配列）が無い: %s", res)
	}
	return *doc.Notice, doc.Cycle
}

func versionBody(t *testing.T, port int) string {
	t.Helper()
	return `{"version":` + strconv.Itoa(currentVersion(t, port)) + `}`
}

func wantNotice(t *testing.T, got view.OperationNotice, done, next, needs string, warnings ...string) {
	t.Helper()
	if warnings == nil {
		warnings = []string{}
	}
	want := view.OperationNotice{Done: done, Next: next, NeedsStart: needs, Warnings: warnings}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("notice = %s\nwant   = %s", g, w)
	}
}

// 計画の承認・提案の採用・完了の承認・完了だけ承認・却下・差し戻し・見送りの文（サイクルを始めたとき）。
func TestNotice_OperationsAfterStartedCycle(t *testing.T) {
	t.Run("計画の承認", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		addExecWork(t, ws)
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の計画を承認しました。", "実装を始めます。", "")
	})
	t.Run("提案の採用", func(t *testing.T) {
		ws := initWorkspace(t)
		proposalFixture(t, ws)
		addExecWork(t, ws)
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の提案を採用しました。", "実装を始めます。", "")
	})
	t.Run("計画の却下", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		addUnclassifiedChallenge(t, ws)
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		n, _ := postNotice(t, port, rejectPath, rejectBodyJSON(currentVersion(t, port), "理由は知らせに出ない"))
		wantNotice(t, n, "「title」の計画を却下しました。", "計画を作り直します。", "")
		if strings.Contains(n.Done+n.Next, "理由は知らせに出ない") {
			t.Error("却下の理由の文を知らせに入れない")
		}
	})
	t.Run("提案の見送り（サイクルは始めない）", func(t *testing.T) {
		ws := initWorkspace(t)
		proposalFixture(t, ws)
		c := &startRecorder{launch: CycleLaunch{Started: true}}
		port := noticeServer(t, ws, c, &releaseRecorder{})
		n, _ := postNotice(t, port, passPath, versionBody(t, port))
		wantNotice(t, n, "「title」の提案を見送りました。", "優先度を P4 に下げて、置いておきます。", "")
		if c.calls != 0 {
			t.Errorf("cycle calls = %d", c.calls)
		}
	})
	t.Run("完了だけ承認", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_completion_approval")
		addOp(t, ws, "release", "rel", strp("v1"))
		addExecWork(t, ws)
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		body := `{"version":` + strconv.Itoa(currentVersion(t, port)) + `,"hold_release":true}`
		n, _ := postNotice(t, port, approvePath, body)
		wantNotice(t, n, "「title」の完了を承認しました。main マージは承認していないので、保留のまま残っています。", "サイクルを始めました。", "")
	})
}

// 実ストアの経路で確かめる、完了の承認・差し戻し・回答の文（表の行ごと）。サイクルと main マージの起動だけを差し替える。
func TestNotice_CompletionApproveWithReleaseThroughHTTP(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	declareRepoOR(t, ws)
	addUnclassifiedChallenge(t, ws)
	dir, _ := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	body := `{"version":` + strconv.Itoa(currentVersion(t, port)) + `,"release_heads":{"OP-1":"abc1"}}`
	n, cyc := postNotice(t, port, approvePath, body)
	if !cyc.Started {
		t.Fatalf("前提: cycle = %+v", cyc)
	}
	wantNotice(t, n, "「title」の完了を承認しました。main マージも承認しました。", "main マージを進めます。", "")
}

func TestNotice_CompletionApproveWithoutRelease(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addExecWork(t, ws)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, cyc := postNotice(t, port, approvePath, versionBody(t, port))
	if !cyc.Started {
		t.Fatalf("前提: cycle = %+v", cyc)
	}
	wantNotice(t, n, "「title」の完了を承認しました。", "サイクルを始めました。", "")
}

func TestNotice_CompletionRejectReturnsToExecSide(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	coretest.InsertApprovedPlan(t, ws, 1, "PLAN-BODY", "")
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_completion_approval")
	addExecWork(t, ws)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, c := postNotice(t, port, rejectPath, rejectBodyJSON(currentVersion(t, port), "直して"))
	if !c.Started || c.Side != string(core.CycleSideExec) {
		t.Fatalf("前提: cycle = %+v（実行の側）", c)
	}
	wantNotice(t, n, "「title」の完了を差し戻しました。", "やり直しを始めます。", "")
}

func TestNotice_CompletionRejectReturnsToPlanSide(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	coretest.InsertApprovedPlan(t, ws, 1, "PLAN-BODY", twoTaskPlanSpec) // uses_integration が真の計画
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_completion_approval")
	addUnclassifiedChallenge(t, ws)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, c := postNotice(t, port, rejectPath, rejectBodyJSON(currentVersion(t, port), "直して"))
	if !c.Started || c.Side != string(core.CycleSidePlan) {
		t.Fatalf("前提: cycle = %+v（計画の側）", c)
	}
	wantNotice(t, n, "「title」の完了を差し戻しました。", "計画を作り直します。", "")
}

// 問いが 1 つの課題に答え、サイクルを始めて残りの問いが無いとき。
func TestNotice_AnswerStartedWithNoRemainingQuestions(t *testing.T) {
	ws := answerWorkspace(t)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	check, _ := readHold(t, port, "H-1")
	n, cyc := postNotice(t, port, holdAnswerPath, mustMarshal(map[string]string{"check": check, "option": "a"}))
	if !cyc.Started {
		t.Fatalf("前提: cycle = %+v", cyc)
	}
	wantNotice(t, n, "「課題 1」の問いに「案 A」で答えました。", "答えを踏まえて、続きを進めます。", "")
}

// 自動で始める設定（既定）で、サイクルがすでに走っている・進められるものが無いときの文。
func TestNotice_AutoCycleOnAlreadyRunning(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	addExecWork(t, ws)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	host, _ := os.Hostname()
	id := coretest.InsertCycle(t, ws, "run", 10_000_000, now)
	coretest.InsertLock(t, ws, id, int64(os.Getpid()), host, now, now)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, cyc := postNotice(t, port, approvePath, versionBody(t, port))
	if cyc.Reason != "already_running" {
		t.Fatalf("前提: cycle = %+v", cyc)
	}
	wantNotice(t, n, "「title」の計画を承認しました。", "走っているサイクルが続きを進めます。", "")
}

func TestNotice_AutoCycleOnNoWork(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, cyc := postNotice(t, port, approvePath, versionBody(t, port))
	if cyc.Reason != "no_work" || cyc.Started {
		t.Fatalf("前提: cycle = %+v", cyc)
	}
	wantNotice(t, n, "「title」の完了を承認しました。", "いま進められるものが無いので、サイクルは始めていません。", "")
}

// 2 つの表の文の組み合わせ（側・main マージの承認・警告）を、始めた結果と操作ごとに確かめる。
func TestNotice_TextsByOperationAndState(t *testing.T) {
	probe := noticeProbe{title: "題"}
	started := func(side string) view.CycleStart {
		return view.CycleStart{Reason: "started", Started: true, Side: side}
	}
	reason := func(r string) view.CycleStart { return view.CycleStart{Reason: r} }
	tests := []struct {
		name       string
		in         noticeInput
		done, next string
		needs      string
		warnings   []string
	}{
		{"完了の承認（main マージ同時）", noticeInput{op: noticeCompletionApprove, releaseApproved: true, cycle: started("exec")},
			"「題」の完了を承認しました。main マージも承認しました。", "main マージを進めます。", "", nil},
		{"完了の承認（main マージ無し）", noticeInput{op: noticeCompletionApprove, cycle: started("exec")},
			"「題」の完了を承認しました。", "サイクルを始めました。", "", nil},
		{"完了の差し戻し（計画の側へ戻る）", noticeInput{op: noticeCompletionReject, cycle: started("plan")},
			"「題」の完了を差し戻しました。", "計画を作り直します。", "", nil},
		{"完了の差し戻し（止められなかった main マージ）", noticeInput{op: noticeCompletionReject, cycle: started("exec"), runningReleases: []string{"OP-3", "OP-4"}},
			"「題」の完了を差し戻しました。", "やり直しを始めます。", "",
			[]string{"実行中の main マージ（OP-3, OP-4）は止めていないため、マージされることがあります。"}},
		{"回答", noticeInput{op: noticeAnswer, option: "案 A", cycle: started("exec")},
			"「題」の問いに「案 A」で答えました。", "答えを踏まえて、続きを進めます。", "", nil},
		{"走っている", noticeInput{op: noticeProposalAdopt, cycle: reason("already_running")},
			"「題」の提案を採用しました。", "走っているサイクルが続きを進めます。", "", nil},
		{"進められるものが無い", noticeInput{op: noticePlanReject, cycle: reason("no_work")},
			"「題」の計画を却下しました。", "いま進められるものが無いので、サイクルは始めていません。", "", nil},
		{"始められなかった", noticeInput{op: noticePlanApprove, cycle: reason("unavailable")},
			"「題」の計画を承認しました。", "サイクルを始められませんでした。", "unavailable", nil},
		{"承認した main マージを始められなかった", noticeInput{op: noticePlanApprove, probe: noticeProbe{autoOff: true},
			cycle: view.CycleStart{Reason: "disabled", ReleaseOnly: &view.ReleaseOnlyStart{ChallengeID: "C-1", Error: "起動できない"}}},
			"「題」の計画を承認しました。", "", "", []string{"承認した main マージを始められませんでした。（起動できない）"}},
		{"残りの問い（始めた）", noticeInput{op: noticeAnswer, option: "案 A", cycle: started("exec"), probe: noticeProbe{openQuestions: 2}},
			"「題」の問いに「案 A」で答えました。", "この課題には、答えていない問いがあと 2 件あります。", "", nil},
		{"残りの問い（進まない）", noticeInput{op: noticeAnswer, option: "案 A", cycle: reason("unavailable"), probe: noticeProbe{openQuestions: 1}},
			"「題」の問いに「案 A」で答えました。", "この課題には、答えていない問いがあと 1 件あります。サイクルを始められませんでした。", "unavailable", nil},
		{"残りの問い（設定で進まない）", noticeInput{op: noticeAnswer, option: "案 A", cycle: reason("disabled"),
			probe: noticeProbe{openQuestions: 1, autoOff: true, hypOK: true, hypothetical: core.CycleStartStarted}},
			"「題」の問いに「案 A」で答えました。", "この課題には、答えていない問いがあと 1 件あります。サイクルを自動で始めない設定なので、この操作だけでは進みません。", "setting", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			if in.probe.title == "" {
				in.probe.title = probe.title
			}
			wantNotice(t, buildNotice(in), tc.done, tc.next, tc.needs, tc.warnings...)
		})
	}
}

// 題名が読めないときは課題の ID を使う。
func TestNotice_FallsBackToTheChallengeID(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	p := probeNotice(context.Background(), openStore(t, ws), "C-99", core.CycleTriggerApprove, false)
	if p.title != "C-99" {
		t.Errorf("title = %q", p.title)
	}
}

// 問いが 3 つの課題の 1 つに答えると「あと 2 件」、最後の 1 つに答えると件数の文が出ない。
func TestNotice_RemainingQuestionsCount(t *testing.T) {
	ws := initWorkspace(t)
	st := openStore(t, ws)
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "課題", DoneCriteria: "完了"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	coretest.InsertApprovedPlan(t, ws, 1, "PLAN-BODY", twoTaskPlanSpec)
	coretest.InsertTaskHold(t, ws, 1, "a", "a への問い", "in_progress", "2026-11-22T00:00:00.000Z", answerOptsJSON)
	coretest.InsertTaskHold(t, ws, 1, "b", "b への問い", "in_progress", "2026-11-22T00:00:01.000Z", answerOptsJSON)
	coretest.InsertHoldWithOptions(t, ws, 1, "課題全体への問い", "in_progress", "2026-11-22T00:00:02.000Z", answerOptsJSON, "")
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_human")
	port, _ := recordingServer(t, ws, CycleLaunch{Started: true})
	var lastNext string
	for i, hid := range []string{"H-1", "H-2", "H-3"} {
		check, _ := readHold(t, port, hid)
		n, _ := postNotice(t, port, "/api/v1/workspaces/w/challenges/C-1/holds/"+hid+"/answer", mustMarshal(map[string]string{"check": check, "option": "a"}))
		lastNext = n.Next
		switch i {
		case 0:
			if want := "この課題には、答えていない問いがあと 2 件あります。"; n.Next != want {
				t.Errorf("1 件目 next = %q", n.Next)
			}
		case 1:
			if want := "この課題には、答えていない問いがあと 1 件あります。"; n.Next != want {
				t.Errorf("2 件目 next = %q", n.Next)
			}
		}
		if n.Done != "「課題」の問いに「案 A」で答えました。" {
			t.Errorf("done = %q", n.Done)
		}
	}
	if strings.Contains(lastNext, "答えていない問い") {
		t.Errorf("最後の問いで件数の文が出た: %q", lastNext)
	}
}

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// 自動で始めない設定の 5 つの場合（進められる・走っている・進められるものが無い・承認済みの main マージがある・判定の読み取りに失敗）。
func TestNotice_AutoCycleOffCases(t *testing.T) {
	const settingText = "サイクルを自動で始めない設定なので、この操作だけでは進みません。"
	t.Run("進められるものがある", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		addExecWork(t, ws)
		writeAgentAutoCycleFalse(t, ws)
		c := &startRecorder{launch: CycleLaunch{Started: true}}
		port := noticeServer(t, ws, c, &releaseRecorder{})
		n, cyc := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の計画を承認しました。", settingText, "setting")
		if cyc.Reason != "disabled" || c.calls != 0 {
			t.Errorf("cycle = %+v calls=%d（reason と起動は変えない）", cyc, c.calls)
		}
	})
	t.Run("走っている", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		addExecWork(t, ws)
		writeAgentAutoCycleFalse(t, ws)
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		host, _ := os.Hostname()
		id := coretest.InsertCycle(t, ws, "run", 10_000_000, now)
		coretest.InsertLock(t, ws, id, int64(os.Getpid()), host, now, now)
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の計画を承認しました。", "走っているサイクルが続きを進めます。", "")
	})
	t.Run("進められるものが無い", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_completion_approval")
		addOp(t, ws, "release", "rel", strp("v1"))
		writeAgentAutoCycleFalse(t, ws)
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の完了を承認しました。", "いま進められるものが無いので、サイクルは始めていません。", "")
	})
	t.Run("承認済みの main マージがある", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		writeAgentAutoCycleFalse(t, ws)
		declareRepoOR(t, ws)
		coretest.InsertApprovedRelease(t, ws, 1, "o/r#1", "abc123", "2026-01-01T00:00:00.000Z")
		r := &releaseRecorder{}
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, r)
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の計画を承認しました。", "承認した main マージを始めました。", "")
		if r.calls != 1 {
			t.Errorf("release calls = %d", r.calls)
		}
	})
	t.Run("承認した main マージを始められなかった", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		writeAgentAutoCycleFalse(t, ws)
		declareRepoOR(t, ws)
		coretest.InsertApprovedRelease(t, ws, 1, "o/r#1", "abc123", "2026-01-01T00:00:00.000Z")
		port := noticeServer(t, ws, &startRecorder{}, &releaseRecorder{err: errTest("起動の手段が壊れている")})
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の計画を承認しました。", "", "", "承認した main マージを始められませんでした。（起動の手段が壊れている）")
	})
	t.Run("判定の読み取りに失敗（回答の後に sources.json が誤り）", func(t *testing.T) {
		ws := answerWorkspace(t)
		writeAgentAutoCycleFalse(t, ws)
		if err := os.WriteFile(filepath.Join(ws, ".flywheel", "sources.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		check, _ := readHold(t, port, "H-1")
		n, cyc := postNotice(t, port, holdAnswerPath, mustMarshal(map[string]string{"check": check, "option": "a"}))
		if cyc.Reason != "unavailable" {
			t.Fatalf("前提: cycle.reason = %q", cyc.Reason)
		}
		wantNotice(t, n, "「課題 1」の問いに「案 A」で答えました。", settingText, "setting")
	})
	t.Run("承認の後に main マージの有無を調べられない", func(t *testing.T) {
		ws := initWorkspace(t)
		approvalFixture(t, ws, "awaiting_plan_approval")
		writeAgentAutoCycleFalse(t, ws)
		if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		n, _ := postNotice(t, port, approvePath, versionBody(t, port))
		wantNotice(t, n, "「title」の計画を承認しました。", settingText, "setting")
	})
	t.Run("auto_cycle が真なら setting にならない", func(t *testing.T) {
		ws := answerWorkspace(t)
		if err := os.WriteFile(filepath.Join(ws, ".flywheel", "sources.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
		check, _ := readHold(t, port, "H-1")
		n, _ := postNotice(t, port, holdAnswerPath, mustMarshal(map[string]string{"check": check, "option": "a"}))
		wantNotice(t, n, "「課題 1」の問いに「案 A」で答えました。", "サイクルを始められませんでした。", "unavailable")
	})
}

// 自動で始める設定で、サイクルの起動を失敗させる。
func TestNotice_LaunchFailureIsUnavailable(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	addExecWork(t, ws)
	port := noticeServer(t, ws, &startRecorder{err: errTest("起動できない")}, &releaseRecorder{})
	n, _ := postNotice(t, port, approvePath, versionBody(t, port))
	wantNotice(t, n, "「title」の計画を承認しました。", "サイクルを始められませんでした。", "unavailable")
}

type errTest string

func (e errTest) Error() string { return string(e) }

// 完了の差し戻しで、実行中のため止められなかった main マージの警告が、実ストアの経路で warnings に入る。
func TestNotice_RejectCompletionWarnsAboutARunningRelease(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	declareRepoOR(t, ws)
	opID := coretest.InsertApprovedRelease(t, ws, 1, "o/r#1", "abc123", "2026-01-01T00:00:00.000Z")
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	coretest.InsertOperationExecution(t, ws, opID, coretest.ExecutionAttempt{
		StartedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), ApprovedHead: "abc123", PID: int64(os.Getpid()), Host: host,
	})
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, _ := postNotice(t, port, rejectPath, rejectBodyJSON(currentVersion(t, port), "直して"))
	if len(n.Warnings) != 1 || !strings.Contains(n.Warnings[0], "OP-"+strconv.FormatInt(opID, 10)) || !strings.Contains(n.Warnings[0], "マージされることがあります") {
		t.Errorf("warnings = %v", n.Warnings)
	}
	if n.Done != "「title」の完了を差し戻しました。" {
		t.Errorf("done = %q", n.Done)
	}
}
