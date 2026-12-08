package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルはサイクルの API（docs/features/m4-ui-server.md §IF / API「書き込みの API」）。
// 1 周は server の中では走らせず、自分と同じ実行ファイルの `cycle` を別プロセスとして起動する
// （周の排他・予算・記録は CLI の cycle と同じ経路〔core〕に乗る）。

const (
	// cycleSignalWait は周の開始の合図を待つ最大の時間（本番の値）。
	cycleSignalWait = 3 * time.Second
	// cycleStderrTail はエラーの message に入れる子の標準エラーの末尾の最大バイト数。
	cycleStderrTail = 2048
)

// cycleStartedSuffix は周の開始の合図の行の末尾（CLI の `cycle` が書く「周 <ID> を開始した」）。
const cycleStartedSuffix = "を開始した"

// signalWriter は完結した行のうち、開始の合図の行の形（cycleStartedSuffix で終わる行）を 1 度だけ通知し、
// 以後は読み捨てる Writer。ほかの行は合図にしない。
type signalWriter struct {
	mu     sync.Mutex
	once   sync.Once
	signal chan struct{}
	buf    []byte
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf == nil && len(p) == 0 {
		return 0, nil
	}
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		if strings.HasSuffix(line, cycleStartedSuffix) {
			w.once.Do(func() { close(w.signal) })
		}
	}
	// 改行の無い長い出力で溜め続けない（合図の行は短い）。
	if len(w.buf) > 4096 {
		w.buf = w.buf[len(w.buf)-4096:]
	}
	return len(p), nil
}

// tailWriter は書かれたバイト列の末尾 limit バイトだけを保持する Writer（読み捨てを兼ねる）。
type tailWriter struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.limit {
		w.buf = append([]byte(nil), w.buf[len(w.buf)-w.limit:]...)
	}
	return len(p), nil
}

// String は保持した末尾を、UTF-8 の文字の途中から始まらないよう先頭を詰めて返す。
func (w *tailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	b := w.buf
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return string(b)
}

// CycleLaunch は、サイクルを切り離して始める処理の結果。
// Started は周の開始の合図を見たこと（または合図も終了も無いまま待ち時間が過ぎたこと）、AlreadyRunning は、始めたプロセスが
// 排他で断られたこと（ほかの操作が先に始めた）。どちらも偽なら、プロセスは周を始めずに終了コード 0 で終わった（始めるものが無かった）。
type CycleLaunch struct {
	Started        bool
	AlreadyRunning bool
}

// CycleStarter は workspace で trigger の、側 side のサイクルを切り離して始める処理（StartCycle と同じ形。試験が差し替える）。
type CycleStarter func(workspace, trigger string, side core.CycleSide) (CycleLaunch, error)

// cycleChildExit は、周を始める前に起動した子が 0 以外の終了コードで終わったことを表すエラー。
type cycleChildExit struct {
	code   int
	stderr string
}

func (e *cycleChildExit) Error() string {
	return fmt.Sprintf("サイクルを始める前に、起動したプロセスが終了した（終了コード %d）: %s", e.code, e.stderr)
}

// cycleLockedMarker は、`flywheel cycle` が排他で断られたときに標準エラーへ書く行の、エラーコードの部分
// （internal/cli の CodeLocked。server は cli を import しないので、値をここに写す）。
const cycleLockedMarker = "(locked)"

// StartCycle は workspace のワークスペースで、自分と同じ実行ファイルの `cycle --trigger <trigger> --side <side>` を別プロセスとして起動し、
// 周の開始の合図か子の終了か待ち時間の経過まで待って戻る（サイクルの終わりは待たない）。CLI の操作と server の「サイクルを回す」が共有する。
// 子が排他で断られたときは AlreadyRunning（エラーにしない）。起動できない・ほかの理由で子が 0 以外で終わったときはエラー。
func StartCycle(workspace, trigger string, side core.CycleSide) (CycleLaunch, error) {
	return NewCycleStarter(defaultExecutable)(workspace, trigger, side)
}

// NewCycleStarter は、実行ファイルの解決を差し替えられる StartCycle の形（試験が偽の実行ファイルを渡す）。
func NewCycleStarter(executable func() (string, error)) CycleStarter {
	return NewCycleStarterWait(executable, cycleSignalWait)
}

// NewCycleStarterWait は、合図を待つ時間も渡せる版。
func NewCycleStarterWait(executable func() (string, error), signalWait time.Duration) CycleStarter {
	return func(workspace, trigger string, side core.CycleSide) (CycleLaunch, error) {
		l, err := launchCycle(executable, signalWait, workspace, trigger, side)
		var ce *cycleChildExit
		if errors.As(err, &ce) && strings.Contains(ce.stderr, cycleLockedMarker) {
			return CycleLaunch{AlreadyRunning: true}, nil
		}
		return l, err
	}
}

// defaultExecutable は自分自身の実行ファイル。go test のバイナリ（名前が .test で終わる）は、サイクルの子として起動すると
// テストを再帰的に走らせてしまうので、起動できないものとして扱う。
func defaultExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved // 欄のプロセスごとの一時のシンボリックリンクを、サイクルの子（長く走り、次のサイクルも起動する）の実行ファイルにしない。
	}
	if strings.HasSuffix(filepath.Base(exe), ".test") {
		return "", fmt.Errorf("テストのバイナリ（%s）はサイクルの子として起動できない", exe)
	}
	return exe, nil
}

// envWithoutChatMark は環境から対話の欄の印を除く。承認などを欄から実行した後に始めるサイクルの子は、欄の返事の一部ではなく、
// 印を引き継ぐと、子の `cycle` が欄の一覧の検査で断られて始まらない。印の検査は、親のコマンドが済ませている。
func envWithoutChatMark(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, core.ChatEnvSession+"=") || strings.HasPrefix(kv, core.ChatEnvMessage+"=") || strings.HasPrefix(kv, core.ChatEnvTools+"=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func launchCycle(executable func() (string, error), signalWait time.Duration, workspacePath, trigger string, side core.CycleSide) (CycleLaunch, error) {
	exe, err := executable()
	if err != nil {
		return CycleLaunch{}, fmt.Errorf("サイクルを起動できない: %w", err)
	}
	args := []string{"cycle", "--trigger", trigger, "--workspace", workspacePath}
	if side != core.CycleSideNone {
		args = append(args, "--side", string(side))
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = workspacePath
	cmd.Env = envWithoutChatMark(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out := &signalWriter{signal: make(chan struct{})}
	errTail := &tailWriter{limit: cycleStderrTail}
	cmd.Stdout, cmd.Stderr = out, errTail
	if err := cmd.Start(); err != nil {
		return CycleLaunch{}, fmt.Errorf("サイクルを起動できない: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(signalWait)
	defer timer.Stop()
	select {
	case <-out.signal:
		return CycleLaunch{Started: true}, nil
	case werr := <-done:
		// Wait は出力の複写の終了後に返るので、合図が先に届いていればここで見える。
		select {
		case <-out.signal:
			return CycleLaunch{Started: true}, nil
		default:
		}
		code := 0
		var ee *exec.ExitError
		if errors.As(werr, &ee) {
			code = ee.ExitCode()
		} else if werr != nil {
			code = -1
		}
		if code == 0 {
			return CycleLaunch{}, nil // 合図の前に終了コード 0 で終わった（サイクルを始めなかった）。
		}
		return CycleLaunch{}, &cycleChildExit{code: code, stderr: errTail.String()}
	case <-timer.C:
		return CycleLaunch{Started: true}, nil // 合図も終了も無い。子は止めない（Wait は goroutine が回収する）。
	}
}

// ReleaseStarter は workspace で、課題 challengeID（"C-<n>"）の承認済みの release だけを流す処理を切り離して起動する（終わりは待たない）。
// サイクルを始める CycleStarter とは別の口にして、サイクルの起動と取り違えないようにする（試験が差し替える）。
type ReleaseStarter func(workspace, challengeID string) error

// releaseFailWait は、release だけを流す子を起動した後に、直後の失敗（宣言の誤り・引数の誤りなど）を拾うために待つ最大の時間。
// release の実行そのものは長くかかりうるので、終わりは待たない（承認の応答を遅らせすぎない短い時間にする）。
const releaseFailWait = time.Second

// StartRelease は自分と同じ実行ファイルの `op exec --challenge <C-ID>` を切り離して起動する（その課題の承認済みの release の実行だけ。
// 取り込み・分類・計画・委譲はせず、他の課題の承認待ちの release の片付けもしない）。起動の直後（releaseFailWait 以内）に子が 0 以外で
// 終わったら、標準エラーの末尾を添えたエラーを返す。待ちきれなかった後の失敗は、親が生きていればログ（log.Printf。serve ならサーバのログ）に残す
// （CLI の approve は先に終わるので残らない。release の試行の結果は子の op exec がストアに残す）。
func StartRelease(workspace, challengeID string) error {
	return NewReleaseStarterWait(defaultExecutable, releaseFailWait, log.Printf)(workspace, challengeID)
}

// NewReleaseStarter は、実行ファイルの解決を差し替えられる StartRelease の形（試験が偽の実行ファイルを渡す）。
func NewReleaseStarter(executable func() (string, error)) ReleaseStarter {
	return NewReleaseStarterWait(executable, releaseFailWait, log.Printf)
}

// NewReleaseStarterWait は、直後の失敗を待つ時間と、待ちきれなかった後の失敗を残すログの口も渡せる版（logf が nil なら残さない）。
func NewReleaseStarterWait(executable func() (string, error), failWait time.Duration, logf func(format string, args ...any)) ReleaseStarter {
	return func(workspacePath, challengeID string) error {
		if challengeID == "" {
			return errors.New("流す課題が指定されていない")
		}
		exe, err := executable()
		if err != nil {
			return fmt.Errorf("release の実行を起動できない: %w", err)
		}
		// 標準エラーは管ではなく、名前を消した一時のファイルへ書かせる（親が先に終わっても、子が SIGPIPE で release の途中に死なない。
		// ファイルは開いている間だけ残り、親と子の両方が閉じれば消える）。
		errFile, err := os.CreateTemp("", "flywheel-op-exec-*.stderr")
		if err != nil {
			return fmt.Errorf("release の実行を起動できない: %w", err)
		}
		_ = os.Remove(errFile.Name())
		cmd := exec.Command(exe, "op", "exec", "--challenge", challengeID, "--workspace", workspacePath)
		cmd.Dir = workspacePath
		cmd.Env = envWithoutChatMark(os.Environ())
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stderr = errFile // 標準出力は /dev/null のまま
		if err := cmd.Start(); err != nil {
			_ = errFile.Close()
			return fmt.Errorf("release の実行を起動できない: %w", err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		failure := func(werr error) error {
			if werr == nil {
				return nil
			}
			return fmt.Errorf("release の実行が失敗した（%w）: %s", werr, fileTail(errFile, cycleStderrTail))
		}
		timer := time.NewTimer(failWait)
		defer timer.Stop()
		select {
		case werr := <-done:
			defer func() { _ = errFile.Close() }()
			return failure(werr)
		case <-timer.C:
			go func() {
				defer func() { _ = errFile.Close() }()
				if ferr := failure(<-done); ferr != nil && logf != nil {
					logf("%s の %s: %v", workspacePath, challengeID, ferr)
				}
			}()
			return nil
		}
	}
}

// fileTail は f の末尾の最大 limit バイトを、前後の空白を除いて返す。
func fileTail(f *os.File, limit int64) string {
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	off := fi.Size() - limit
	if off < 0 {
		off = 0
	}
	buf := make([]byte, fi.Size()-off)
	n, _ := f.ReadAt(buf, off)
	b := buf[:n]
	for off > 0 && len(b) > 0 && !utf8.RuneStart(b[0]) { // 途中で切った文字の残りを落とす（tailWriter と同じ）
		b = b[1:]
	}
	return strings.TrimSpace(string(b))
}

// StartCycleAfterOperation は、操作（reject・answer など。target は操作した課題の "C-<n>" か "OP-<n>"。取り込みは空）が成立した後に、
// 操作した課題がいる側のサイクルを始めるかを決めて、始める。
// 操作が成立していないときは呼ばない（本人確認の失敗・版の食い違いのときは、呼び出し側が呼ばない）。
// 理由の決め方: noCycle（--no-cycle）か宣言の auto_cycle が偽なら disabled、その側の排他が生きていれば already_running
// （古い排他は走っていない扱い）、その側にいま始められるものが無い（課題がどちらの側にも居ないときを含む）なら no_work。
// 始めるときは start をその側で 1 回呼び、エラー・start が nil のときは unavailable、子が排他で断られたら already_running。
// 操作そのものの成否には影響しない（呼び出し側は、返り値で終了コードを変えない）。
func StartCycleAfterOperation(ctx context.Context, st *core.Store, trigger, target string, noCycle bool, start CycleStarter) view.CycleStart {
	return startDecidedCycle(st.Workspace(), trigger, decideCycleStart(ctx, st, trigger, target, noCycle), start)
}

// StartAfterApprove は、承認（target は承認した "C-<n>" か "OP-<n>"）が成立した後の StartCycleAfterOperation（きっかけは approve）。
// 決まりは StartCycleAfterOperation と同じで、加えて、サイクルを自動で始めない宣言（auto_cycle が偽）のときに、承認した課題に承認済みで
// 未実行の release があれば、サイクルは始めずに、その課題の release だけを release で流す（cycle.reason は disabled のまま。
// 流そうとした結果は cycle.release_only に出す）。--no-cycle のときは何も流さない。承認の成否には影響しない。
func StartAfterApprove(ctx context.Context, st *core.Store, target string, noCycle bool, start CycleStarter, release ReleaseStarter) view.CycleStart {
	return startApproveDecision(st.Workspace(), decideApproveStart(ctx, st, target, noCycle), start, release)
}

// approveDecision は承認の後の判定。release が nil でなければ、サイクルは始めず（reason は disabled のまま）、
// release の課題の release だけを流す（判定で読めなかったときは、release.Error に理由を入れて流さない）。
type approveDecision struct {
	cycle   cycleDecision
	release *view.ReleaseOnlyStart
}

// decideApproveStart は承認の後の判定（子は起動しない）。サイクルを自動で始めない宣言（auto_cycle が偽）のときは、
// 承認した課題に承認済みで未実行の release があれば、その課題の release だけを流す。--no-cycle のときは何も始めない。
func decideApproveStart(ctx context.Context, st *core.Store, target string, noCycle bool) approveDecision {
	disabled := cycleDecision{side: core.CycleSideExec, reason: core.CycleStartDisabled}
	if noCycle {
		return approveDecision{cycle: disabled}
	}
	// auto_cycle が偽かは agent.json だけで決める（sources.json など、release に使わない宣言の誤りで release を止めない）。
	agent, err := core.LoadAgentDeclaration(st.Workspace())
	if err != nil || agent.AutoCycle {
		return approveDecision{cycle: decideCycleStart(ctx, st, core.CycleTriggerApprove, target, noCycle)}
	}
	d := approveDecision{cycle: disabled}
	cid, err := st.CheckReleaseOnlyStart(ctx, agent, target)
	switch {
	case err != nil:
		d.release = &view.ReleaseOnlyStart{Error: "承認済みの release を流すかを判定できない: " + err.Error()}
	case cid != "":
		d.release = &view.ReleaseOnlyStart{ChallengeID: cid}
	}
	return d
}

// startApproveDecision は decideApproveStart の判定を実行する（ストアを使わない。画面の口はワークスペースの借りを返してから呼ぶ）。
// release だけを流す場合も、返す reason は disabled のまま（サイクルは始めていない）。起動できたかは release_only に出す。
func startApproveDecision(workspace string, d approveDecision, start CycleStarter, release ReleaseStarter) view.CycleStart {
	if d.release != nil {
		out := d.cycle.view()
		r := *d.release
		switch {
		case r.Error != "":
		case release == nil:
			r.Error = "release の実行を起動できない: 起動の手段が無い"
		default:
			if err := release(workspace, r.ChallengeID); err != nil {
				r.Error = err.Error()
			} else {
				r.Started = true
			}
		}
		out.ReleaseOnly = &r
		return out
	}
	return startDecidedCycle(workspace, core.CycleTriggerApprove, d.cycle, start)
}

// cycleDecision は、操作の後に始める側と、始めるかどうかの判定。
type cycleDecision struct {
	side   core.CycleSide
	reason core.CycleStartReason
	// retro は、操作した課題の側とは別に、振り返りの側も始めるか（操作の出力には出さない）。
	retro bool
}

// retroDueAfterOperation は、操作 trigger の後に振り返りの側を始める番かを core に尋ねる（判定できなければ偽）。
func retroDueAfterOperation(ctx context.Context, st *core.Store, trigger string) bool {
	agent, err := core.CheckDeclarations(st.Workspace())
	if err != nil {
		return false
	}
	due, err := st.RetroDueAfterOperation(ctx, agent, trigger)
	return err == nil && due
}

// StartRetroAfterOperation は、操作 trigger が成立した後に、番なら振り返りの側を始める。起動の失敗は操作の成否に影響しない。
func StartRetroAfterOperation(ctx context.Context, st *core.Store, trigger string, start CycleStarter) {
	if start != nil && retroDueAfterOperation(ctx, st, trigger) {
		_, _ = start(st.Workspace(), trigger, core.CycleSideRetro)
	}
}

func (d cycleDecision) view() view.CycleStart {
	out := view.FromCycleStartReason(d.reason)
	out.Side = string(d.side)
	return out
}

// decideCycleStart は、始める側と、始めるかどうかの判定だけを行う（子は起動しない）。始めてよいときは started を返す。
// 判定はストアの状態を読んで決め、書くのは core の ReadCycleStatus が止まった周を中断で閉じることだけ（対象が無ければ書かない）。
func decideCycleStart(ctx context.Context, st *core.Store, trigger, target string, noCycle bool) (d cycleDecision) {
	if !noCycle {
		defer func() { d.retro = retroDueAfterOperation(ctx, st, trigger) }()
	}
	side, sideErr := st.CycleSideAfterOperation(ctx, trigger, target)
	d = cycleDecision{side: side, reason: core.CycleStartDisabled}
	if noCycle {
		return d
	}
	d.reason = core.CycleStartUnavailable
	agent, err := core.CheckDeclarations(st.Workspace())
	if err != nil || sideErr != nil {
		return d
	}
	if side == core.CycleSideNone {
		// どちらの側も受け持たない課題（done・withdrawn）の後は、始めない。
		d.reason = core.CycleStartNoWork
		if agent != nil && !agent.AutoCycle {
			d.reason = core.CycleStartDisabled
		}
		return d
	}
	if reason, err := st.CheckCycleStart(ctx, agent, side); err == nil {
		d.reason = reason
	}
	return d
}

// startDecidedCycle は、判定が済んだ後に切り離して始める（ストアを使わない。画面の口はワークスペースの借りを返してから呼ぶ）。
func startDecidedCycle(workspace, trigger string, d cycleDecision, start CycleStarter) view.CycleStart {
	if d.retro && start != nil {
		defer func() { _, _ = start(workspace, trigger, core.CycleSideRetro) }()
	}
	if d.reason != core.CycleStartStarted {
		return d.view()
	}
	d.reason = core.CycleStartUnavailable
	if start != nil {
		if l, err := start(workspace, trigger, d.side); err == nil {
			d.reason = launchReason(l)
		}
	}
	return d.view()
}

// launchReason は、切り離して始めた結果を理由にする。
func launchReason(l CycleLaunch) core.CycleStartReason {
	switch {
	case l.AlreadyRunning:
		return core.CycleStartAlreadyRunning
	case !l.Started:
		return core.CycleStartNoWork
	}
	return core.CycleStartStarted
}

// ReadSideReadiness は、側を指定しないサイクルの開始のために、側ごとの「走っているか」と「進むものがあるか」を読む。
// 宣言を読めない・数えに失敗したときは数えを当てにせず、走っていない側を始める（子が不備を報告する）。
func ReadSideReadiness(ctx context.Context, st *core.Store) ([]core.CycleSideReadiness, error) {
	agent, err := core.CheckDeclarations(st.Workspace())
	if err != nil {
		agent = nil
	}
	conn, err := core.LoadConnectorsDeclaration(st.Workspace())
	if err != nil {
		conn = nil
	}
	if agent != nil {
		if out, err := st.ReadCycleSideReadiness(ctx, agent, conn); err == nil {
			return out, nil
		}
	}
	return st.ReadCycleSideReadiness(ctx, nil, nil)
}

// StartSideCycles は、走っていなくて進むものがある側ごとに start を 1 回呼ぶ（ストアを使わない）。走っている側は呼ばずに
// already_running の要素にし、進むものが無い側は要素にしない。起動に失敗したらエラーを返す（先に始めた側があれば、
// エラーの文言に示す。呼び出し元はエラーのとき sides を出力しないため）。
func StartSideCycles(workspace, trigger string, sides []core.CycleSideReadiness, start CycleStarter) (view.CycleStarted, error) {
	out := view.CycleStarted{Cycle: view.FromCycleStartReason(core.CycleStartNoWork), Sides: []view.CycleSideStart{}}
	for _, s := range sides {
		d := cycleDecision{side: s.Side, reason: core.CycleStartAlreadyRunning}
		if !s.Running {
			if !s.HasWork {
				continue
			}
			if start == nil {
				return out, errors.New("サイクルを切り離して始める処理が無い")
			}
			l, err := start(workspace, trigger, s.Side)
			if err != nil {
				for _, started := range out.Sides {
					if started.Cycle.Started {
						err = fmt.Errorf("%w（%s の側のサイクルは始めた）", err, started.Side)
					}
				}
				return out, fmt.Errorf("%s の側を始められない: %w", s.Side, err)
			}
			if d.reason = launchReason(l); d.reason == core.CycleStartNoWork {
				continue
			}
		}
		out.Sides = append(out.Sides, view.CycleSideStart{Cycle: d.view(), Side: string(s.Side)})
	}
	// sides は計画の側・実行の側・振り返りの側の順。トップの値は実行の側（無ければ計画の側）で、振り返りの側は入れない。
	for _, s := range out.Sides {
		if s.Side != string(core.CycleSideRetro) {
			out.Cycle = s.Cycle
		}
	}
	return out, nil
}

// cycleHandler は {name} のワークスペースの GET（状態）と POST（1 周の起動）。
func cycleHandler(fleet *Fleet, launch CycleStarter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			cycleStatusHandler(fleet, w, r)
		case http.MethodPost:
			cycleStartHandler(fleet, launch, w, r)
		default:
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		}
	}
}

func cycleStatusHandler(fleet *Fleet, w http.ResponseWriter, r *http.Request) {
	st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
	if le != nil {
		writeError(w, le.Status, le.Code, le.Message)
		return
	}
	defer release()
	cs, err := st.ReadCycleStatus(r.Context())
	if err != nil {
		writeCoreError(w, err)
		return
	}
	ins, err := st.ReadCycleInsights(r.Context())
	if err != nil {
		writeCoreError(w, err)
		return
	}
	costs := make([]view.CycleCost, 0, len(ins.Costs))
	for _, c := range ins.Costs {
		var role *string
		if c.Judgment != "" {
			j := string(c.Judgment)
			role = &j
		}
		costs = append(costs, view.CycleCost{CostUSD: float64(c.SpentMicros) / 1e6, Kind: string(c.Kind), Role: role})
	}
	writeJSON(w, http.StatusOK, view.NewCycleScreen(view.FromCycleStatus(cs), costs))
}

// cycleStartHandler は「サイクルを回す」。進むものがある側ごとに切り離して始める（`cycle --detach` と同じ決まりと形）。
// 走っている側は already_running の要素にして、もう片方の側だけを始める。きっかけは ui。
// 人が明示して始める操作なので、auto_cycle は見ず、数えは CLI の cycle と同じ（学び・改修の提案などだけが残るときと、
// 自動の取り込みの確認だけのときも始める）。
func cycleStartHandler(fleet *Fleet, launch CycleStarter, w http.ResponseWriter, r *http.Request) {
	st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
	if le != nil {
		writeError(w, le.Status, le.Code, le.Message)
		return
	}
	sides, err := ReadSideReadiness(r.Context(), st)
	path := st.Workspace()
	release()
	if err != nil {
		writeCoreError(w, err)
		return
	}
	// 子の起動と合図の待ちは、ワークスペースの借りを返した後に行う。
	out, err := StartSideCycles(path, core.CycleTriggerUI, sides, launch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
