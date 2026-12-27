package talk

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/resource"
)

const (
	beat      = 100 * time.Millisecond // 受け口・取消・時計を見る間隔
	hangUp    = 3 * time.Second        // 入力を閉じてから、ハーネスが自分で終わるのを待つ上限
	openWait  = 30 * time.Second       // 会話を開く返事を待つ上限
	drainWait = time.Second            // 本体が終わった後、残った出力を読む上限
)

// Main は番人の本体。dir は起動ごとのディレクトリ。
func Main(dir string) int {
	k := &keeper{dir: dir, now: time.Now}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	stop := make(chan struct{})
	go func() {
		for s := range signals {
			if s != syscall.SIGHUP { // 端末が閉じても続ける。PC の終了などでは、ハーネスを片付けて終わる
				close(stop)
				return
			}
		}
	}()
	if err := k.run(stop); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// 1 つの発言の進み方。
const (
	waitSlot   = iota // 送る前に、実行枠を待つ
	opening           // 会話を開いている
	replying          // 応答中
	asking            // 利用者の答えを待つ。枠は返しておく
	waitResume        // 質問が終わり、応答を続けるための実行枠を待つ
)

type current struct {
	Turn
	file   string // 受け口のファイル
	claim  *attempt.Turn
	lease  *resource.Lease
	fleet  string // lease を取った置き場
	phase  int
	taken  bool      // ハーネスが発言を受け取ったと知らせた
	since  time.Time // 会話を開き始めた時刻
	heard  time.Time // 最後に進みがあった時刻
	busy   string    // 実行枠を待っている理由
	ask    *harness.Ask
	asked  string // ハーネスが付けた質問の ID。使い回されることがあるので、外には ask.ID を見せる
	answer map[string]string
}

type keeper struct {
	dir  string // 起動ごとのディレクトリ
	conv string // 会話のディレクトリ
	spec Spec
	now  func() time.Time // 試験で置き換える時計

	s      Session
	c      *child
	t      *current
	rested time.Time // 最後の応答が終わった時刻
}

func (k *keeper) run(stop <-chan struct{}) error {
	k.conv = filepath.Dir(k.dir)
	// 前の番人が片付け終わるまで待つ。同じ会話のハーネスを重ねない。
	held, err := lock(filepath.Join(k.conv, lockFile))
	if err != nil {
		return err
	}
	defer unlock(held)
	if n, err := latest(k.conv); err != nil || process(k.conv, n) != k.dir || exists(k.dir, closedFile) {
		return err
	}
	if n, _ := latest(k.conv); n > 1 {
		if l, _ := read[attempt.Leftover](filepath.Join(process(k.conv, n-1), childFile)); l != nil {
			if err := l.Stop(); err != nil {
				return err
			}
		}
	}
	spec, err := read[Spec](filepath.Join(k.dir, specFile))
	if err != nil {
		return err
	}
	if spec == nil {
		return errors.New("spec.json がありません")
	}
	k.spec, k.spec.Request.Env = *spec, os.Environ()
	if k.s, err = Load(k.conv); err != nil {
		return err
	}
	k.rested = k.now()
	defer k.hangUp()

	tick := time.NewTicker(beat)
	defer tick.Stop()
	for {
		var lines <-chan []byte
		if k.c != nil {
			lines = k.c.lines
		}
		select {
		case <-stop:
			err := k.close()
			k.abort("lost", "終了の合図を受けたため、応答を途中でやめました")
			return err
		case line, ok := <-lines:
			if !ok {
				k.gone()
			} else if err := k.line(line); err != nil {
				k.abort("lost", err.Error())
			}
			continue
		case <-tick.C:
		}
		if !exists(k.conv, sessionFile) && k.s.Launches > 0 {
			k.abort("lost", "保存先が無くなりました")
			return nil
		}
		if k.t != nil {
			k.advance()
			continue
		}
		if err := k.next(); err != nil {
			return err
		}
		if k.t != nil {
			continue
		}
		if exists(k.dir, wantedFile) {
			k.rested = k.now()
			if err := os.Remove(filepath.Join(k.dir, wantedFile)); err != nil {
				return err
			}
		}
		// 動いているのは応答の合間だけなので、時計が進むのも合間だけ。
		if k.c == nil || exists(k.dir, quitFile) || k.now().Sub(k.rested) >= time.Duration(k.spec.IdleMS)*time.Millisecond {
			if ok, err := k.retire(); ok || err != nil {
				return err
			}
		}
	}
}

// next は受け口から次の発言を受け持つ。
func (k *keeper) next() error {
	entries, err := os.ReadDir(filepath.Join(k.dir, inboxDir))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue // 書いている途中
		}
		file := filepath.Join(k.dir, inboxDir, e.Name())
		t, err := read[Turn](file)
		if err != nil {
			return err
		}
		if t == nil {
			continue
		}
		claim, err := attempt.Claim(t.Dir)
		if err != nil {
			return err
		}
		if claim == nil { // もう終わりが決まった発言。送らない
			if err := os.Remove(file); err != nil {
				return err
			}
			continue
		}
		k.t = &current{Turn: *t, file: file, claim: claim, heard: k.now()}
		return nil
	}
	return nil
}

// retire は、待っている発言が無ければ受け口を閉じる。渡す側と同じ順番待ちを通るので、閉じた受け口に発言は残らない。
func (k *keeper) retire() (bool, error) {
	gate, err := lock(filepath.Join(k.conv, gateFile))
	if err != nil {
		return false, err
	}
	defer unlock(gate)
	entries, err := os.ReadDir(filepath.Join(k.dir, inboxDir))
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") }) {
		return false, nil
	}
	if k.c != nil && !exists(k.dir, quitFile) && exists(k.dir, wantedFile) {
		return false, nil
	}
	return true, k.close()
}

func (k *keeper) close() error { return os.WriteFile(filepath.Join(k.dir, closedFile), nil, 0o600) }

// advance は受け持った発言を 1 段進める。
func (k *keeper) advance() {
	t := k.t
	if t.claim.Cancelled() {
		k.hangUp()
		k.end("cancelled", harness.Outcome{Error: &harness.Failure{Kind: "cancelled", Message: "取り消しました"}})
		return
	}
	switch t.phase {
	case waitSlot, waitResume:
		l, busy, err := k.acquire(t)
		if err != nil {
			k.abort("other", err.Error())
			return
		}
		if l == nil { // 枠が空くまで待つ。待つ時間は応答の時間に数えない
			if busy != t.busy {
				t.busy = busy
				_ = os.WriteFile(filepath.Join(t.Dir, waitFile), []byte(busy), 0o600)
			}
			return
		}
		if t.busy != "" {
			t.busy = ""
			_ = os.Remove(filepath.Join(t.Dir, waitFile))
		}
		t.lease, t.heard = l, k.now()
		if k.c != nil {
			if err := k.guard(); err != nil {
				k.abort("other", err.Error())
				return
			}
		}
		if t.phase == waitResume {
			t.phase = replying
			if t.ask == nil { // 答える前に取り下げられた
				k.thaw()
				return
			}
			// 答えを使ったことは、伝える前に残す。
			err := errors.Join(os.Remove(filepath.Join(t.Dir, askFile)), os.Rename(filepath.Join(t.Dir, answerFile), filepath.Join(t.Dir, usedFile(t.ask.ID))))
			if err == nil {
				err = k.c.talk.Answer(t.asked, t.answer)
			}
			k.thaw() // 取り下げを疑って止めていたとき
			if t.ask = nil; err != nil {
				k.abort("lost", err.Error())
			}
			return
		}
		if t.Session != "" && (!k.s.Kept || k.s.SessionID != t.Session) || k.s.Launches > 0 && k.s.Conversation != k.spec.Conversation { // 渡された後に、再開に要る情報が変わった
			k.fail("session", "再開に要る情報が残っていません")
			return
		}
		if k.c == nil {
			if err := k.spawn(); err != nil {
				k.abort("spawn", "ハーネスを起動できませんでした: "+err.Error())
				return
			}
			if err := k.guard(); err != nil {
				k.abort("other", err.Error())
				return
			}
		}
		if err := t.claim.By(k.c.group); err != nil {
			k.abort("other", err.Error())
			return
		}
		t.phase, t.since = opening, k.now()
		k.send()
	case opening:
		if k.now().Sub(t.since) > openWait { // ほかの出力が続いていても、延ばさない
			f := k.unopened(&harness.Failure{Kind: "spawn", Message: "ハーネスが会話を開く返事をしませんでした"})
			k.abort(f.Kind, f.Message)
		}
	case replying:
		if d := time.Duration(k.spec.SilenceMS) * time.Millisecond; d > 0 && k.now().Sub(t.heard) > d {
			k.abort("timeout", fmt.Sprintf("ハーネスの出力が %d 分途絶えたため、止めました", int(d.Minutes())))
			return
		}
		if fleet, err := k.fleet(); err == nil && fleet != t.fleet {
			k.move(fleet)
		}
	case asking:
		a, err := read[answer](filepath.Join(t.Dir, answerFile))
		if err == nil && a != nil && a.ID == t.ask.ID {
			t.answer, t.phase = a.Answers, waitResume
		} else if a != nil { // 前の質問への答えが遅れて届いた
			_ = os.Remove(filepath.Join(t.Dir, answerFile))
		}
	}
}

// by は、枠の使い手の説明。
func (t *current) by() resource.Holder {
	return resource.Holder{Holder: t.Holder, Owner: t.Owner, Run: t.Run, Role: domain.RoleAdvise}
}

// guard は、いまの実行枠をハーネスにも結び付ける。発言や答えを伝える前に行う。
func (k *keeper) guard() error { return k.t.lease.Guard(k.c.alive) }

// acquire は実行枠を取る。まだ送っていない発言は、待つ間に分かった利用制限が解けるまで送らない。
func (k *keeper) acquire(t *current) (*resource.Lease, string, error) {
	fleet, err := k.fleet()
	if err != nil {
		return nil, "", err
	}
	t.fleet = fleet
	m := resource.New(fleet)
	if t.phase == waitSlot {
		if l, err := m.Blocked(k.spec.Request.Harness); err != nil || l != nil {
			return nil, k.spec.Request.Harness + " の利用制限が解けるのを待っています", err
		}
	}
	return m.Hold(k.spec.Slot, t.by())
}

// fleet は、いまの実行枠の置き場。
func (k *keeper) fleet() (string, error) {
	v, err := read[string](filepath.Join(k.conv, fleetFile))
	if err != nil {
		return "", err
	}
	if v == nil || *v == "" {
		return "", errors.New("実行枠の置き場が分かりません")
	}
	return *v, nil
}

// move は、応答の途中で実行枠の置き場が変わったときに、新しい置き場の枠へ移る。空いていなければ、空くまで応答を止めておく。
func (k *keeper) move(fleet string) {
	t := k.t
	l, _, err := resource.New(fleet).Hold(k.spec.Slot, t.by())
	if err != nil {
		return // 置き場を読めない間は、いまの枠のままにして次に試す
	}
	if l == nil {
		if err := k.freeze(); err != nil {
			k.abort("lost", err.Error())
			return
		}
		t.free()
		t.phase = waitResume
		return
	}
	t.free()
	t.lease, t.fleet = l, fleet
	if err := k.guard(); err != nil {
		k.abort("other", err.Error())
	}
}

// send は、会話が開いていれば発言を 1 度だけ送る。
func (k *keeper) send() {
	t := k.t
	if t == nil || t.phase != opening || !k.c.ready {
		return
	}
	// 会話が開くのを待つ間に実行枠の置き場が変わっていたら、渡す前に、いまの置き場で枠を取り直す。
	if fleet, err := k.fleet(); err != nil || fleet != t.fleet {
		t.free()
		t.phase = waitSlot
		return
	}
	// 届いたのに返事を受け取れないことがある。識別子は渡す前に残し、次は別の会話を始めずに、同じ会話の再開を試す。
	if err := k.keep(); err != nil {
		k.abort("other", err.Error())
		return
	}
	t.phase, t.heard = replying, k.now()
	if err := k.c.talk.Send(t.Prompt, t.Task); err != nil {
		k.abort("lost", err.Error())
	}
}

func (k *keeper) line(line []byte) error {
	if k.t != nil {
		k.t.heard = k.now()
	}
	events, err := k.c.talk.Line(line)
	if err != nil {
		return err
	}
	for _, e := range events {
		switch {
		case len(e.Quota) > 0:
			k.measure(e.Quota)
		case e.Opened != "":
			k.c.ready, k.s.SessionID = true, e.Opened
			if err := k.save(); err != nil {
				return err
			}
			k.send()
		case e.Kept:
			if k.t != nil && k.t.phase > opening {
				k.t.taken = true
			}
			if err := k.keep(); err != nil {
				return err
			}
		case (e.Early || e.Ask != nil) && (k.t == nil || k.t.phase <= opening):
			// 発言を渡す前の質問は受け付けない。答えると、確かめていない会話を進めたり、待っている発言を渡し損ねたりする。
			k.c.group.Kill()
			if k.c.ready {
				k.hangUp() // 待っている発言は、枠を取ってから、再開を確かめ直して渡す
			} else {
				f := k.unopened(&harness.Failure{Kind: "spawn", Message: "発言を渡す前に、開いた会話が動き始めました"})
				k.abort(f.Kind, f.Message)
			}
			return nil
		case e.Ask != nil && k.t.ask != nil: // 同時には 1 つしか尋ねない
			if err := k.c.talk.Answer(e.Ask.ID, nil); err != nil {
				return err
			}
		case e.Ask != nil:
			k.t.ask, k.t.asked, k.t.phase = e.Ask, e.Ask.ID, asking
			e.Ask.ID = harness.NewSessionID()
			if err := write(filepath.Join(k.t.Dir, askFile), e.Ask); err != nil {
				return err
			}
			k.t.free() // 人を待つ間、ほかの相談を止めない
			k.thaw()   // 止める前に尋ねていた質問。答えるまで進まず、取り下げを知らせられるようにする
		case e.Unasked != "" && k.t != nil && k.t.ask != nil && k.t.asked == e.Unasked:
			// ハーネスは答えを待たずに進み始める。枠を取り直すまでは止めておく。
			k.t.ask, k.t.phase = nil, waitResume
			if err := k.freeze(); err != nil {
				return err
			}
			_ = os.Remove(filepath.Join(k.t.Dir, askFile))
			_ = os.Remove(filepath.Join(k.t.Dir, answerFile))
		case e.Doubted != "" && k.t != nil && k.t.ask != nil && k.t.asked == e.Doubted:
			// 質問は残す。本当に取り下げられていたら枠の無いまま進むので、答えて枠を取り直すまで止めておく。
			if err := k.freeze(); err != nil {
				return err
			}
		case e.Done != nil:
			if !k.c.ready {
				if e.Done.Error == nil {
					e.Done.Error = &harness.Failure{Kind: "other", Message: "会話を開く前に、応答の終わりが届きました"}
				}
				e.Done.Error = k.unopened(e.Done.Error)
			}
			f := e.Done.Error
			astray := f != nil && (f.Kind == "session" || f.Kind == harness.Strayed)
			if k.c.ready && !astray && (k.t == nil || k.t.phase <= opening) {
				continue // どの発言への応答でもない
			}
			over := astray || !k.c.ready
			if astray && f.Kind == harness.Strayed {
				k.c.group.Kill() // 別の会話での処理を、これ以上進ませない
			}
			if over {
				k.hangUp()
			}
			if k.t != nil {
				k.end("exited", *e.Done)
			} else if astray { // 応答の合間に分かった。次の発言は、再開から確かめ直す
				k.s.Lost = f.Message
				if err := k.save(); err != nil {
					return err
				}
			}
			if over {
				return nil
			}
		}
	}
	return nil
}

// measure は、ハーネスが知らせた契約枠を PC 全体の記録に残す。残せなくても会話は続ける。
func (k *keeper) measure(ws []harness.Window) {
	fleet, err := k.fleet()
	if err == nil {
		var out []resource.Window
		for _, w := range ws {
			out = append(out, resource.Window{Name: w.Name, Minutes: w.Minutes, Used: w.Used, ResetsAt: w.ResetsAt, At: k.now().UTC()})
		}
		err = resource.New(fleet).Measure(k.spec.Request.Harness, ws[0].Source, out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "契約枠を記録できません:", err)
	}
}

// gone は、ハーネスが自分から終わったときの後始末。
func (k *keeper) gone() {
	c := k.c
	k.hangUp()
	if k.t != nil {
		f := harness.TalkExit(c.stderr(), k.now())
		if !c.ready {
			f = k.unopened(f)
			f.Message = strings.Replace(f.Message, "応答の途中で", "会話を開く前に", 1)
		}
		k.end("exited", harness.Outcome{Error: f})
	}
}

// unopened は、会話が開く前の失敗 f を分ける。保存された会話なら、理由によらず再開の失敗にする。
func (k *keeper) unopened(f *harness.Failure) *harness.Failure {
	if k.s.Kept && f.Kind != "usage_limit" && f.Kind != "auth" {
		f.Kind = "session"
	}
	return f
}

// abort は、ハーネスを止めてから発言を終わらせる。実行枠を返した後まで、処理を残さない。
func (k *keeper) abort(kind, message string) {
	k.hangUp()
	k.fail(kind, message)
}

func (k *keeper) fail(kind, message string) {
	if k.t != nil {
		k.end("exited", harness.Outcome{Error: &harness.Failure{Kind: kind, Message: message}})
	}
}

// end は発言の結果を残す。会話の情報を先に書き、結果を見た管理側が古い情報を読まないようにする。
func (k *keeper) end(status string, o harness.Outcome) {
	t := k.t
	k.t = nil
	k.thaw()
	if o.SessionID = ""; k.s.Kept || o.Error == nil { // 保存された会話の識別子だけを、発言の記録に残す
		o.SessionID = k.s.SessionID
	}
	if f := o.Error; f != nil && t.phase <= opening && f.Kind == harness.Strayed {
		f.Kind = "session" // 前の応答の後で分かった。この発言は、まだ送っていない
	} else if f != nil && t.phase <= opening && !slices.Contains([]string{"session", "usage_limit", "auth"}, f.Kind) {
		f.Kind = "spawn" // まだ送っていない。届いたかもしれない失敗と分ける
	} else if f != nil && f.Kind == "session" && t.taken {
		f.Kind = "lost" // 受け取った後の失敗は、実行していないと言い切れない
	}
	if o.Error == nil {
		k.s.Lost, k.s.Kept = "", true
		if k.s.Facts == nil {
			k.s.Facts = map[string]string{}
		}
		maps.Copy(k.s.Facts, t.Facts)
	} else if o.Error.Kind == "session" || o.Error.Kind == harness.Strayed {
		k.s.Lost = o.Error.Message
	}
	if o.CostUSD != nil {
		k.s.CostUSD += *o.CostUSD
	}
	t.free()
	reason := ""
	if o.Error != nil {
		reason = o.Error.Message
	}
	err := errors.Join(k.save(), write(filepath.Join(t.Dir, outcomeFile), o))
	_ = os.Remove(filepath.Join(t.Dir, askFile))
	if err = errors.Join(err, t.claim.Finish(status, reason), os.Remove(t.file)); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	k.rested = k.now()
}

func (t *current) free() {
	if t.lease != nil {
		if err := t.lease.Release(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		t.lease = nil
	}
}

// keep は、いまの識別子を、必ず再開する会話のものとして残す。
func (k *keeper) keep() error {
	if k.s.Kept {
		return nil
	}
	k.s.Kept = true
	if err := k.save(); err != nil {
		k.s.Kept = false
		return err
	}
	return nil
}

func (k *keeper) save() error {
	k.s.Conversation = k.spec.Conversation
	return write(filepath.Join(k.conv, sessionFile), k.s)
}

// ---- ハーネスのプロセス ----

type child struct {
	group  *attempt.Group
	leash  *leash
	talk   harness.Talk
	ready  bool // 発言を送れる
	paused bool // 枠を待つ間、止めている
	lines  chan []byte
	in     *os.File
	queue  chan []byte
	quit   chan struct{}
	errs   string
	alive  string // ハーネスが動く間ロックされているファイル
}

// Write はハーネスへの 1 行を預ける。相手が読まなくても、番人は止まらない。
func (c *child) Write(b []byte) (int, error) {
	select {
	case c.queue <- slices.Clone(b):
		return len(b), nil
	default:
		return 0, errors.New("ハーネスが入力を読みません")
	}
}

func (c *child) stderr() string {
	f, err := os.Open(c.errs)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	return string(b)
}

func (k *keeper) freeze() error {
	k.c.paused = true
	return k.c.group.Pause()
}

func (k *keeper) thaw() {
	if k.c != nil && k.c.paused {
		k.c.paused = false
		_ = k.c.group.Resume()
	}
}

// spawn はハーネスを起動する。保存された会話があれば、必ずその識別子で再開する。
func (k *keeper) spawn() error {
	req := k.spec.Request
	k.s.Harness, k.s.Model, k.s.Effort, k.s.Refs = req.Harness, req.Model, req.Effort, k.spec.Refs
	k.s.Method, k.s.MethodVersion = k.spec.Method, k.spec.MethodVersion
	if !k.s.Kept {
		k.s.SessionID = ""
		if req.Harness != "codex" { // Codex は自分で識別子を決める
			k.s.SessionID = harness.NewSessionID()
		}
	}
	req.Dir, req.SessionID, req.Resume, req.SessionCostUSD = k.dir, k.s.SessionID, k.s.Kept, k.s.CostUSD
	argv, env, err := harness.TalkCommand(req)
	if err != nil {
		return err
	}
	k.s.Launches++
	if err := k.save(); err != nil {
		return err
	}
	c := &child{lines: make(chan []byte), queue: make(chan []byte, 64), quit: make(chan struct{}), errs: filepath.Join(k.dir, stderrFile),
		alive: filepath.Join(k.dir, aliveFile+strconv.Itoa(k.s.Launches))}
	stderr, err := os.OpenFile(c.errs, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = stderr.Close() }()
	inR, inW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = inR.Close() }()
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inW.Close()
		return err
	}
	defer func() { _ = outW.Close() }()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = req.WorkDir, env, inR, outW, stderr
	alive, err := lock(c.alive)
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return err
	}
	defer func() { _ = alive.Close() }() // 渡した子だけが持ち続ける
	cmd.ExtraFiles = []*os.File{alive}
	if c.group, err = attempt.Spawn(cmd); err != nil {
		_, _ = inW.Close(), outR.Close()
		return err
	}
	c.in, k.c = inW, c
	go c.feed()
	go c.read(outR)
	left := c.group.Leftover()
	if err := write(filepath.Join(k.dir, childFile), left); err != nil {
		return err
	}
	if c.leash, err = tie(left, inW); err != nil { // 発言を渡す前に付ける
		return err
	}
	if c.talk, err = harness.NewTalk(req, c, c.stderr); err != nil {
		return err
	}
	c.ready, err = c.talk.Open()
	return err
}

func (c *child) feed() {
	defer func() { _ = c.in.Close() }()
	for {
		select {
		case b := <-c.queue:
			if _, err := c.in.Write(b); err != nil {
				return // 終わりは read が知らせる
			}
		case <-c.quit:
			return
		}
	}
}

func (c *child) read(out *os.File) {
	defer close(c.lines)
	defer func() { _ = out.Close() }()
	go func() { // 残った子孫が出力を開いたままでも、本体が終わったら読むのをやめる
		<-c.group.Done()
		_ = out.SetReadDeadline(time.Now().Add(drainWait))
	}()
	r := bufio.NewReaderSize(out, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			select {
			case c.lines <- line:
			case <-c.quit:
				return
			}
		}
		if err != nil {
			<-c.group.Done()
			return
		}
	}
}

// hangUp はハーネスを休止する。まず入力を閉じて会話を保存する間を与え、それでも残るものを止める。
// 実行枠を返した応答の途中（答えや枠を待つ間）では、少しでも進ませないよう、すぐに止める。
func (k *keeper) hangUp() {
	c := k.c
	if c == nil {
		return
	}
	if t := k.t; t != nil && t.phase >= asking && t.lease == nil {
		c.group.Kill() // 入力を閉じるより先に止める
	}
	k.thaw()
	k.c = nil
	if c.leash != nil {
		c.leash.untie() // 入力の口を持っているので、先に放す
	}
	close(c.quit)
	c.group.Watch()
	select {
	case <-c.group.Done():
	case <-time.After(hangUp):
	}
	c.group.Stop()
	_ = c.in.Close()
	_ = os.Remove(filepath.Join(k.dir, childFile))
}
