package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// 区切り S4b: 操作が成立した後にサイクルを始めるかの判定と、切り離して始める処理（StartCycle の形）。

type startRecorder struct {
	calls    int32
	trigger  string
	launch   CycleLaunch
	err      error
	workPath string
	sides    []core.CycleSide
}

func (r *startRecorder) start(ws, trigger string, side core.CycleSide) (CycleLaunch, error) {
	atomic.AddInt32(&r.calls, 1)
	r.sides = append(r.sides, side)
	r.trigger, r.workPath = trigger, ws
	return r.launch, r.err
}

func openStore(t *testing.T, ws string) *core.Store {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func afterOp(t *testing.T, ws string, noCycle bool, r *startRecorder) view.CycleStart {
	t.Helper()
	return StartCycleAfterOperation(context.Background(), openStore(t, ws), "ingest", "", noCycle, r.start)
}

// AC-74〜78: 始められるものがあれば、始める処理が 1 回呼ばれ、渡すきっかけは操作の名前。結果は started。
func TestStartCycleAfterOperation_StartsOnceWithTheTrigger(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	r := &startRecorder{launch: CycleLaunch{Started: true}}
	got := afterOp(t, ws, false, r)
	if got != (view.CycleStart{Started: true, Reason: "started", Side: "plan"}) {
		t.Fatalf("got %+v", got)
	}
	if r.calls != 1 || r.trigger != "ingest" {
		t.Fatalf("calls=%d trigger=%q", r.calls, r.trigger)
	}
}

// AC-82・AC-83: 始められるものが 0 件 → 呼ばない・no_work。
func TestStartCycleAfterOperation_NoWork(t *testing.T) {
	ws := initWorkspace(t)
	r := &startRecorder{launch: CycleLaunch{Started: true}}
	if got := afterOp(t, ws, false, r); got.Reason != "no_work" || got.Started || r.calls != 0 {
		t.Fatalf("got %+v calls=%d", got, r.calls)
	}
}

// AC-84・AC-85: --no-cycle → 呼ばない・disabled。
func TestStartCycleAfterOperation_NoCycleFlagIsDisabled(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	r := &startRecorder{launch: CycleLaunch{Started: true}}
	if got := afterOp(t, ws, true, r); got.Reason != "disabled" || got.Started || r.calls != 0 {
		t.Fatalf("got %+v calls=%d", got, r.calls)
	}
}

// AC-86・AC-87: 宣言の auto_cycle が偽 → 呼ばない・disabled。
func TestStartCycleAfterOperation_AutoCycleFalseIsDisabled(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	writeAgentAutoCycleFalse(t, ws)
	r := &startRecorder{launch: CycleLaunch{Started: true}}
	if got := afterOp(t, ws, false, r); got.Reason != "disabled" || got.Started || r.calls != 0 {
		t.Fatalf("got %+v calls=%d", got, r.calls)
	}
}

// AC-80・AC-81: 生きている排他がある → 呼ばない・already_running。
func TestStartCycleAfterOperation_LiveLockIsAlreadyRunning(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	st := openStore(t, ws)
	if _, err := st.BeginCycle(context.Background(), core.BeginCycleInput{Trigger: "cron", BudgetUSD: 10, Exclusive: true}); err != nil {
		t.Fatal(err)
	}
	r := &startRecorder{launch: CycleLaunch{Started: true}}
	got := StartCycleAfterOperation(context.Background(), st, "ingest", "", false, r.start)
	if got.Reason != "already_running" || got.Started || r.calls != 0 {
		t.Fatalf("got %+v calls=%d", got, r.calls)
	}
}

// AC-89〜92: 始める処理がエラーを返しても、結果は unavailable（操作の成否には影響しない）。
func TestStartCycleAfterOperation_StarterErrorIsUnavailable(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	r := &startRecorder{err: errors.New("claude not found")}
	if got := afterOp(t, ws, false, r); got.Reason != "unavailable" || got.Started || r.calls != 1 {
		t.Fatalf("got %+v calls=%d", got, r.calls)
	}
	// 始める処理そのものが無い（nil）ときも unavailable。
	if got := StartCycleAfterOperation(context.Background(), openStore(t, ws), "ingest", "", false, nil); got.Reason != "unavailable" {
		t.Fatalf("nil starter: got %+v", got)
	}
}

// AC-93: 始めたプロセスが排他で断られた → already_running。
func TestStartCycleAfterOperation_ChildRefusedByTheLockIsAlreadyRunning(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	r := &startRecorder{launch: CycleLaunch{AlreadyRunning: true}}
	if got := afterOp(t, ws, false, r); got.Reason != "already_running" || got.Started {
		t.Fatalf("got %+v", got)
	}
}

// 子が周を始めずに終了コード 0 で終わった（読んだ後に対象が無くなった）→ no_work。
func TestStartCycleAfterOperation_ChildThatStartedNothingIsNoWork(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	r := &startRecorder{}
	if got := afterOp(t, ws, false, r); got.Reason != "no_work" || got.Started {
		t.Fatalf("got %+v", got)
	}
}

// 切り離して始める処理: 子の標準エラーに locked のコードがあれば AlreadyRunning（エラーにしない）、
// ほかの失敗はエラー、合図があれば Started。引数は `cycle --trigger <t> --workspace <path>`。
func TestNewCycleStarter_MapsTheChildsOutcome(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	cases := []struct {
		name, script string
		want         CycleLaunch
		wantErr      bool
	}{
		{"locked", "echo 'flywheel: another cycle is running (locked)' >&2\nexit 1\n", CycleLaunch{AlreadyRunning: true}, false},
		{"other failure", "echo 'flywheel: boom (config_invalid)' >&2\nexit 2\n", CycleLaunch{}, true},
		{"nothing started", "exit 0\n", CycleLaunch{}, false},
		{"signal", "echo '周 Y-1 を開始した'\nexit 0\n", CycleLaunch{Started: true}, false},
	}
	for _, c := range cases {
		exe := scriptExecutable(t, c.script)
		got, err := NewCycleStarterWait(func() (string, error) { return exe, nil }, testSignalWait)(ws, "approve", core.CycleSideExec)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("%s: got %+v err=%v", c.name, got, err)
		}
	}
	// 実行ファイルを解決できない → エラー。
	if _, err := NewCycleStarter(func() (string, error) { return "", errors.New("no exe") })(ws, "approve", core.CycleSideExec); err == nil {
		t.Error("unresolvable executable must be an error")
	}
}

// 引数に、操作の名前の trigger とワークスペースが渡る。
func TestNewCycleStarter_PassesTheTriggerAndWorkspace(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	exe, rec := fakeExecutable(t)
	if got, err := NewCycleStarterWait(func() (string, error) { return exe, nil }, testSignalWait)(ws, "ingest", core.CycleSidePlan); err != nil || !got.Started {
		t.Fatalf("got %+v err=%v", got, err)
	}
	args := waitFile(t, rec)
	if want := "cycle --trigger ingest --workspace " + ws; len(args) < len(want) || args[:len(want)] != want {
		t.Errorf("args = %q, want prefix %q", args, want)
	}
}

// go test のバイナリは、サイクルの子として起動しない。
func TestDefaultExecutable_RefusesATestBinary(t *testing.T) {
	if _, err := defaultExecutable(); err == nil {
		t.Fatal("the test binary must not be launched as a cycle child")
	}
}

func writeAgentAutoCycleFalse(t *testing.T, ws string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(`{"position_file":"position.md","auto_cycle":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 画面の「サイクルを回す」も、heartbeat が回収の時間を過ぎた排他は走っていない扱いで、子を起動する（409 にしない）。
func TestCyclePostWithStaleLockStartsTheChild(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	id := coretest.InsertCycle(t, ws, "cron", 10_000_000, "2026-01-01T00:00:00.000Z")
	coretest.InsertLock(t, ws, id, 1, "h", "2026-01-01T00:00:00.000Z", "2026-01-01T00:00:00.000Z")
	port, calls := countingServer(t, ws)
	code, body := apiPost(t, port, cyclePath, "")
	if code != 200 {
		t.Fatalf("POST = %d %s", code, body)
	}
	if n := atomic.LoadInt32(calls); n != 1 {
		t.Errorf("起動が %d 回呼ばれた、want 1", n)
	}
}

// 子が排他で断られたことを見分ける印は、cli の標準エラーの書式（internal/cli の同名の試験が確かめる）と同じ値。
func TestCycleLockedMarkerValue(t *testing.T) {
	if cycleLockedMarker != "(locked)" {
		t.Fatalf("marker = %q", cycleLockedMarker)
	}
}

// 承認済みで未実行の release がある、auto_cycle が偽のワークスペース（connectors.json あり）を作る。
func wsWithApprovedReleaseAutoCycleOff(t *testing.T) string {
	t.Helper()
	ws := initWorkspaceWithWork(t)
	writeAgentAutoCycleFalse(t, ws)
	declareRepoOR(t, ws)
	coretest.InsertApprovedRelease(t, ws, 1, "o/r#1", "abc123", "2026-01-01T00:00:00.000Z")
	return ws
}

// releaseRecorder は release だけを流す起動の呼び出し（回数・課題）を記録する。
type releaseRecorder struct {
	calls     int32
	challenge string
	err       error
}

func (r *releaseRecorder) start(_, challengeID string) error {
	atomic.AddInt32(&r.calls, 1)
	r.challenge = challengeID
	return r.err
}

func afterApprove(t *testing.T, ws, target string, noCycle bool, c *startRecorder, r *releaseRecorder) view.CycleStart {
	t.Helper()
	return StartAfterApprove(context.Background(), openStore(t, ws), target, noCycle, c.start, r.start)
}

// auto_cycle が偽でも、承認の後は承認した課題の承認済みの release だけを流す（サイクルは始めず、reason は disabled のまま）。
// 流したことは cycle.release_only に出る。
func TestStartAfterApprove_RunsOnlyTheApprovedChallengesReleaseWhenAutoCycleIsOff(t *testing.T) {
	ws := wsWithApprovedReleaseAutoCycleOff(t)
	c, r := &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{}
	got := afterApprove(t, ws, "C-1", false, c, r)
	want := view.CycleStart{Started: false, Reason: "disabled", ReleaseOnly: &view.ReleaseOnlyStart{ChallengeID: "C-1", Started: true}}
	if got.Reason != want.Reason || got.Started || got.ReleaseOnly == nil || *got.ReleaseOnly != *want.ReleaseOnly {
		t.Fatalf("got %+v (release_only %+v), want %+v", got, got.ReleaseOnly, want.ReleaseOnly)
	}
	if r.calls != 1 || r.challenge != "C-1" || c.calls != 0 {
		t.Fatalf("release calls=%d challenge=%q, cycle calls=%d", r.calls, r.challenge, c.calls)
	}
}

// 起動に失敗したら、承認は成立したまま、理由を cycle.release_only.error に出す（捨てない）。
func TestStartAfterApprove_ReportsAFailedReleaseStart(t *testing.T) {
	ws := wsWithApprovedReleaseAutoCycleOff(t)
	c, r := &startRecorder{}, &releaseRecorder{err: errors.New("boom")}
	got := afterApprove(t, ws, "C-1", false, c, r)
	if got.Reason != "disabled" || got.ReleaseOnly == nil || got.ReleaseOnly.Started || got.ReleaseOnly.Error != "boom" {
		t.Fatalf("got %+v (release_only %+v)", got, got.ReleaseOnly)
	}
	got = StartAfterApprove(context.Background(), openStore(t, ws), "C-1", false, c.start, nil)
	if got.ReleaseOnly == nil || got.ReleaseOnly.Started || got.ReleaseOnly.Error == "" {
		t.Fatalf("nil starter: got %+v (release_only %+v)", got, got.ReleaseOnly)
	}
}

// --no-cycle・承認以外の操作・承認した課題に流す release が無いときは、release も流さず、release_only も出さない。
func TestStartAfterApprove_ReleaseOnlyIsNotStartedOtherwise(t *testing.T) {
	ws := wsWithApprovedReleaseAutoCycleOff(t)
	c, r := &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{}
	if got := afterApprove(t, ws, "C-1", true, c, r); got.ReleaseOnly != nil {
		t.Fatalf("--no-cycle: got %+v", got.ReleaseOnly)
	}
	if got := StartCycleAfterOperation(context.Background(), openStore(t, ws), "answer", "C-1", false, c.start); got.ReleaseOnly != nil {
		t.Fatalf("answer: got %+v", got.ReleaseOnly)
	}
	if got := afterApprove(t, ws, "C-999", false, c, r); got.ReleaseOnly != nil {
		t.Fatalf("other challenge: got %+v", got.ReleaseOnly)
	}
	if r.calls != 0 || c.calls != 0 {
		t.Fatalf("release calls=%d cycle calls=%d", r.calls, c.calls)
	}
	ws2 := initWorkspaceWithWork(t)
	writeAgentAutoCycleFalse(t, ws2)
	declareRepoOR(t, ws2)
	if got := afterApprove(t, ws2, "C-1", false, c, r); got.ReleaseOnly != nil || r.calls != 0 {
		t.Fatalf("no approved release: got %+v, calls=%d", got.ReleaseOnly, r.calls)
	}
}

// release だけを流す起動は、`op exec --challenge <C-ID>` を起動する（cycle ではない）ので、取り込み・分類・計画・委譲は動かず、
// 他の課題の release にも触れない。
func TestNewReleaseStarter_LaunchesOpExecScopedToTheChallenge(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	exe, rec := fakeExecutable(t)
	if err := NewReleaseStarter(func() (string, error) { return exe, nil })(ws, "C-1"); err != nil {
		t.Fatal(err)
	}
	args := waitFile(t, rec)
	if want := "op exec --challenge C-1 --workspace " + ws; !strings.HasPrefix(args, want) {
		t.Errorf("args = %q, want prefix %q", args, want)
	}
	if err := NewReleaseStarter(func() (string, error) { return "", errors.New("no exe") })(ws, "C-1"); err == nil {
		t.Error("an unresolvable executable must be an error")
	}
}

// 起動の直後に子（op exec）が失敗したら、標準エラーの末尾を添えたエラーを返す（承認の応答の release_only.error に出る）。
func TestNewReleaseStarterWait_ReportsAnImmediateFailure(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	exe := scriptExecutable(t, "echo 'config_invalid: connectors.json の不備' >&2\nexit 3\n")
	// 子が終われば待ちはすぐ返る。上限は、負荷（-race・並列）で子の終わりが遅れても取りこぼさない長さにする。
	const failWait = 60 * time.Second
	err := NewReleaseStarterWait(func() (string, error) { return exe, nil }, failWait, nil)(ws, "C-1")
	if err == nil || !strings.Contains(err.Error(), "config_invalid: connectors.json の不備") {
		t.Fatalf("err = %v, want the child's stderr", err)
	}
	if err := NewReleaseStarterWait(func() (string, error) { return scriptExecutable(t, "exit 0\n"), nil }, failWait, nil)(ws, "C-1"); err != nil {
		t.Fatalf("a child that ended with 0: err = %v", err)
	}
}

// 待ちきれなかった後に子が失敗したら、ログの口に理由を残す（起動は成功として返す）。
func TestNewReleaseStarterWait_LogsALateFailure(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	// 子は、起動の口が返って印のファイルができるまで失敗しない（上限の約 60 秒は止まり続けないためだけ）。
	release := filepath.Join(t.TempDir(), "release")
	exe := scriptExecutable(t, "n=0\nwhile [ ! -e '"+release+"' ]; do n=$((n+1)); [ $n -gt 1200 ] && exit 2; sleep 0.05; done\necho 'merge に失敗' >&2\nexit 1\n")
	logged := make(chan string, 1)
	logf := func(format string, args ...any) { logged <- fmt.Sprintf(format, args...) }
	if err := NewReleaseStarterWait(func() (string, error) { return exe, nil }, 10*time.Millisecond, logf)(ws, "C-1"); err != nil {
		t.Fatalf("err = %v, want a started release", err)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-logged:
		if !strings.Contains(msg, "C-1") || !strings.Contains(msg, "merge に失敗") {
			t.Fatalf("log = %q", msg)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the late failure was not logged")
	}
}

// release だけを流す判定は agent.json だけで auto_cycle を読む（sources.json の誤りで release を止めない）。
func TestStartAfterApprove_RunsTheReleaseEvenIfSourcesJSONIsInvalid(t *testing.T) {
	ws := wsWithApprovedReleaseAutoCycleOff(t)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "sources.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, r := &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{}
	got := afterApprove(t, ws, "C-1", false, c, r)
	if got.ReleaseOnly == nil || !got.ReleaseOnly.Started || r.calls != 1 || c.calls != 0 {
		t.Fatalf("got %+v (release_only %+v), release calls=%d cycle calls=%d", got, got.ReleaseOnly, r.calls, c.calls)
	}
}

// サイクルの排他が生きていても（release の段を持たない `flywheel run` も同じ排他を取る）、承認の後に release だけを流す。
func TestStartAfterApprove_RunsTheReleaseWhileTheExclusiveLockIsHeld(t *testing.T) {
	ws := wsWithApprovedReleaseAutoCycleOff(t)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	id := coretest.InsertCycle(t, ws, "run", 10_000_000, now)
	coretest.InsertLock(t, ws, id, int64(os.Getpid()), host, now, now) // 生きている保持者（自プロセス）
	if st, err := openStore(t, ws).ReadCycleStatus(context.Background()); err != nil || st.State != core.CycleStateRunning {
		t.Fatalf("precondition: cycle status = %+v, %v, want running", st, err)
	}
	c, r := &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{}
	got := afterApprove(t, ws, "C-1", false, c, r)
	if got.ReleaseOnly == nil || !got.ReleaseOnly.Started || r.calls != 1 {
		t.Fatalf("got %+v (release_only %+v), release calls=%d", got, got.ReleaseOnly, r.calls)
	}
}

// 標準エラーの末尾を切り出すときに、途中で切った文字を残さない（エラーの文は正しい UTF-8 のまま）。
// 子の終わりを待つ上限は、負荷の高い間の遅れで切れないよう広く取る（子が終わればすぐ返るので、通常の所要時間は変わらない）。
func TestNewReleaseStarterWait_TailKeepsValidUTF8(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	exe := scriptExecutable(t, "i=0\nwhile [ $i -lt 1500 ]; do printf 'あ' >&2; i=$((i+1)); done\nprintf 'x' >&2\nexit 1\n")
	err := NewReleaseStarterWait(func() (string, error) { return exe, nil }, 60*time.Second, nil)(ws, "C-1")
	if err == nil || !utf8.ValidString(err.Error()) || !strings.HasSuffix(err.Error(), "あx") {
		t.Fatalf("err = %q, want a valid UTF-8 tail", err)
	}
}
