package server

// このファイルは、対話の欄の実行エンジンのプロセスの寿命を持つ（docs/features/chat-session.md「会話と Claude Code の
// プロセス」「機能全体の設計」）。起動・発言と確認の答えの送り・休ませる・止める・サーバの停止と起動の片付け。実行エンジンは
// core.ChatConversationInvoker（internal/invoker が実装する）で受け取る。返事の進み・道具の一覧・確認はストアへ書き、
// サーバがストアの外に持つのは、動いているプロセスと、その入出力の管、休ませるための時計だけ。
//
// 排他は 3 つ。chatAgent.op はエージェントごとの操作（発言・止める・新しい会話・続ける・休ませる・サーバの停止）を
// 直列にする。chatAgent.settle は、確認への答え（確かめる・送る・記録する）と返事の終わりの記録を直列にする
// （返事を終えると答えを待つ確認は expired になるので、送ってから記録するまでの間に返事を終えない）。
// chatAgent.mu はプロセスの状態を守る。実行エンジンの途中の分を受ける関数は op を取らず、mu を持ったまま
// プロセスを止めない（止める側は、途中の分を受ける関数がすべて返るのを待つため）。settle を持つ側は op を取らず、
// ストアを借りたまま settle を取らない。

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

const (
	// chatIdleTimeout は、返事が終わってから次の発言が無いプロセスを止めるまでの時間（宣言の項目にしない）。
	chatIdleTimeout = 30 * time.Minute
	// chatStopWait は、プロセスを止めるのを待つ上限。
	chatStopWait = 10 * time.Second
	// chatAnswerWait は、実行エンジンへ答えを書くのを待つ上限。
	chatAnswerWait = 10 * time.Second
	// chatBinPrefix は PATH 用の一時のディレクトリの名前の先頭。後ろに、作ったサーバのプロセス ID と "-" が続く。
	chatBinPrefix = "flywheel-chat-"
	// chatWriteAttempts と chatWriteRetryWait は、書けなかった書き込みをやり直す回数と間。
	chatWriteAttempts  = 5
	chatWriteRetryWait = 100 * time.Millisecond
	// chatBetweenRepliesDenyMessage は、返事の合間に届いた確認を断るときに添える文。
	chatBetweenRepliesDenyMessage = "いまは答えられません。次の返事の中で尋ね直してください。"
)

// errChatAnswerNotSent は、確認への答えを実行エンジンへ送れなかったことを表す。
var errChatAnswerNotSent = errors.New("答えを実行エンジンへ送れなかった")

// chatRunner は欄の実行エンジンのプロセスを管理する。
type chatRunner struct {
	fleet *Fleet

	mu      sync.Mutex
	invoker core.ChatConversationInvoker
	// executable は flywheel の名前で PATH に置くサーバの実行ファイルを返す（テストが差し替える）。
	executable func() (string, error)
	// idle は休ませるまでの時間。afterFunc は休ませるための時計で、返す関数は取り消し（テストが差し替える）。
	idle      time.Duration
	afterFunc func(d time.Duration, f func()) (cancel func())
	// agents はワークスペースの名前ごとの状態。
	agents  map[string]*chatAgent
	closing bool
	// logf はサーバのログ（テストが差し替える）。
	logf func(format string, args ...any)
	// beforeRedeliver は、送り直しが a.op を取る前に呼ぶ（テストが窓に操作を差し込む。nil なら呼ばない）。
	beforeRedeliver func()
}

// chatAgent はエージェント（ワークスペース）1 つの状態。動いているプロセスは高々 1 つ。
type chatAgent struct {
	op     sync.Mutex
	settle sync.Mutex

	mu   sync.Mutex
	proc *chatProcess
}

// chatProcess は動いている会話のプロセス 1 つ。conv と ready を除くフィールドは chatAgent.mu が守る。
type chatProcess struct {
	name string
	// sessionID は会話の行の ID、engineSession は会話の識別。
	sessionID     int64
	engineSession string
	settings      core.ChatSettings
	// conv は ready が閉じた後にだけ読む。起動に失敗したら nil。
	conv  core.ChatConversation
	ready chan struct{}
	// cleanup は PATH の先頭に置いた一時のディレクトリを消す。
	cleanup func()

	// replyID は進行中の返事の行の ID（返事の合間は 0）。
	replyID int64
	// lastReplyID は、このプロセスへ最後に渡した返事の行の ID（返事の合間の断りを記録する行）。
	lastReplyID int64
	// reused は、進行中の返事の発言を、前の返事を終えたプロセスへ送ったか。gotOutput は、その発言の後に実行エンジン
	// の出力の行を 1 行でも読んだか（途中の分にならない行も含む。OutputAfterSend で知る）。どちらでもないまま終わったら、utterance を inv で起動した新しいプロセスへ送り直す。
	reused    bool
	gotOutput bool
	utterance core.ChatUtterance
	inv       core.ChatConversationInvoker
	workDir   string
	// compacting は、進行中の replyID が圧縮（/compact）の結果の行か（chat_compact.go）。compactKeep は、その圧縮の
	// 残してほしいこと（送り直しに使う）。圧縮の間は、道具の行・発言・確認を結果の行へ結び付けない。
	compacting  bool
	compactKeep string
	// stopping は、サーバが自分で止めているか（返事の途中なら stopped にする）。
	stopping bool
	// exited は、プロセスが終わったか。
	exited bool
	// cancelIdle は休ませるための時計の取り消し。idleGeneration は、取り消しに間に合わなかった時計を見分ける。
	cancelIdle     func()
	idleGeneration int
}

func newChatRunner(fleet *Fleet) *chatRunner {
	return &chatRunner{
		fleet:      fleet,
		executable: os.Executable,
		idle:       chatIdleTimeout,
		logf:       log.Printf,
		afterFunc: func(d time.Duration, f func()) func() {
			t := time.AfterFunc(d, f)
			return func() { t.Stop() }
		},
		agents: map[string]*chatAgent{},
	}
}

func (c *chatRunner) engine() core.ChatConversationInvoker {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.invoker
}

func (c *chatRunner) agent(name string) *chatAgent {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.agents[name]
	if a == nil {
		a = &chatAgent{}
		c.agents[name] = a
	}
	return a
}

func (c *chatRunner) isClosing() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closing
}

func (a *chatAgent) current() *chatProcess {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.proc
}

// replying は、返事が進行中のプロセスとその返事の行の ID を返す。無ければ nil。
func (a *chatAgent) replying() (*chatProcess, int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proc == nil || a.proc.replyID == 0 {
		return nil, 0
	}
	return a.proc, a.proc.replyID
}

func (p *chatProcess) disarmIdleLocked() {
	p.idleGeneration++
	if p.cancelIdle != nil {
		p.cancelIdle()
		p.cancelIdle = nil
	}
}

// deliver は発言をプロセスへ送る。同じ会話のプロセスが動いていればそれへ送り、無ければ起動する。呼び出し元は
// a.op を持つ。送りは待たない（送れなければプロセスを止め、返事はプロセスの終わりで failed になる）。
func (c *chatRunner) deliver(a *chatAgent, name, workDir string, inv core.ChatConversationInvoker, turn *core.ChatTurn, u core.ChatUtterance) error {
	a.mu.Lock()
	p := a.proc
	// Removing an override must use a fresh process to respect the workspace's
	// configured defaults. Claude's null flag update restores its own defaults,
	// not necessarily the workspace configuration.
	reset := p != nil && ((p.settings.Model != "" && turn.Settings.Model == "") ||
		(p.settings.Effort != "" && turn.Settings.Effort == ""))
	if p != nil && p.engineSession == turn.EngineSession && !p.stopping && !p.exited && !reset {
		p.settings = turn.Settings
		p.disarmIdleLocked()
		p.replyID, p.lastReplyID = turn.ReplyMessageID, turn.ReplyMessageID
		p.reused, p.gotOutput, p.utterance, p.inv, p.workDir = true, false, u, inv, workDir
		p.compacting, p.compactKeep = false, ""
		a.mu.Unlock()
		go sendUtterance(p.conv, u)
		return nil
	}
	a.mu.Unlock()
	if p != nil {
		// 前の会話のプロセスが残っている。終わるまで次を起動しない。
		ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
		defer cancel()
		if err := c.stopProcess(ctx, a, p); err != nil {
			return err
		}
	}
	p, err := c.start(a, name, workDir, inv, turn, false, "")
	if err != nil {
		return err
	}
	go sendUtterance(p.conv, u)
	return nil
}

// sendUtterance は発言を送る。送れなかったプロセスは使えないので止める（サーバが止めた扱いにしないので、
// 返事はプロセスの終わりで failed になる。サーバが先に止めていれば stopped のまま）。
func sendUtterance(conv core.ChatConversation, u core.ChatUtterance) {
	if err := conv.Send(context.Background(), u); err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
		defer cancel()
		_ = conv.Stop(ctx)
	}
}

// redeliver は、前の返事の後に終わりかけていたプロセス p へ送った発言を、新しいプロセスを起動して送り直す。
// 送り直すのは 1 回だけ（新しいプロセスの終わりは failed になる）。
func (c *chatRunner) redeliver(a *chatAgent, p *chatProcess, replyID int64) {
	if c.beforeRedeliver != nil {
		c.beforeRedeliver()
	}
	a.op.Lock()
	defer a.op.Unlock()
	a.mu.Lock()
	live := a.proc == p && !p.stopping
	u, inv, workDir, settings := p.utterance, p.inv, p.workDir, p.settings
	compact, keep := p.compacting, p.compactKeep
	a.mu.Unlock()
	finish := func(state core.ChatMessageState) {
		c.finishReply(a, p.name, replyID, state, nil)
		a.mu.Lock()
		if a.proc == p {
			a.proc = nil
		}
		a.mu.Unlock()
	}
	if !live || c.isClosing() {
		finish(core.ChatStateStopped)
		return
	}
	var chat *core.Chat
	var err error
	c.withStore(p.name, func(st *core.Store) { chat, err = st.ReadChat(context.Background()) })
	if err != nil || chat == nil || chat.Session == nil || chat.Session.ID != p.sessionID || !chat.Replying {
		finish(core.ChatStateFailed) // 返事がもう終わっていれば、何も変わらない
		return
	}
	a.mu.Lock()
	a.proc = nil
	a.mu.Unlock()
	next, err := c.start(a, p.name, workDir, inv, &core.ChatTurn{
		SessionID: p.sessionID, EngineSession: p.engineSession, Engine: chat.Session.Engine,
		Resume: chat.Session.EngineStarted, Settings: settings, ReplyMessageID: replyID,
	}, compact, keep)
	if err != nil {
		state := core.ChatStateFailed
		if errors.Is(err, core.ErrChatTranscriptUnavailable) {
			state = core.ChatStateSessionLost
		}
		if compact {
			reason := err.Error()
			if state == core.ChatStateSessionLost {
				reason = ""
			}
			c.finishCompact(a, p.name, replyID, state, nil, reason)
			return
		}
		c.finishReply(a, p.name, replyID, state, nil)
		return
	}
	if compact {
		go sendCompact(next.conv, keep)
		return
	}
	go sendUtterance(next.conv, u)
}

// start は会話のプロセスを起動する。呼び出し元は a.op を持ち、動いているプロセスは無い。
func (c *chatRunner) start(a *chatAgent, name, workDir string, inv core.ChatConversationInvoker, turn *core.ChatTurn, compacting bool, keep string) (*chatProcess, error) {
	binDir, cleanup, err := c.prepareChatBin()
	if err != nil {
		return nil, err
	}
	p := &chatProcess{
		name: name, sessionID: turn.SessionID, engineSession: turn.EngineSession, settings: turn.Settings,
		ready: make(chan struct{}), cleanup: cleanup, replyID: turn.ReplyMessageID, lastReplyID: turn.ReplyMessageID,
		compacting: compacting, compactKeep: keep,
	}
	// 途中の分は起動が戻る前にも届きうるので、先に登録する。
	a.mu.Lock()
	a.proc = p
	a.mu.Unlock()
	defer close(p.ready)
	c.recordInstructions(name, inv, turn.Engine)
	conv, err := inv.StartConversation(context.Background(), core.ChatStartInput{
		SessionID: turn.EngineSession,
		Engine:    turn.Engine,
		Resume:    turn.Resume,
		Settings:  turn.Settings,
		WorkDir:   workDir,
		Env:       append(core.ChatSessionMarkEnv(turn.EngineSession), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH")),
	}, c.events(a, p))
	if err != nil {
		a.mu.Lock()
		if a.proc == p {
			a.proc = nil
		}
		a.mu.Unlock()
		cleanup()
		return nil, err
	}
	p.conv = conv
	return p, nil
}

// recordInstructions は、会話のプロセスを起動する直前に、対話の AI への指示（flywheel の分と、実行エンジンが読む指示の文書）の
// 変更を記録する。新しい起動と送り直しの両方が start を通る。動いているプロセスへ発言を送るだけのときは呼ばない。
// ハッシュの取得や記録に失敗しても起動は止めない（記録できなかった変更は、次の起動で改めて見つかる）。
// 書き込みの待ち方は、会話の途中の分の書き込みと同じ（ストアが混んでいるときだけ短く数回やり直す）。
func (c *chatRunner) recordInstructions(name string, inv core.ChatConversationInvoker, engine string) {
	var sha string
	if h, ok := inv.(core.ChatInstructionHasher); ok {
		if v, err := h.ChatInstructionSHA256(); err == nil {
			sha = v
		}
	}
	// 記録の待ちで起動を長く止めない: 別に書き、一定の時間だけ待つ（間に合わなければ起動を先へ進める。記録は後で終わる）。
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.writeWithRetry(name, func(st *core.Store) error {
			return st.RecordChatInstructions(context.Background(), engine, sha)
		})
	}()
	select {
	case <-done:
	case <-time.After(chatRecordWait):
	}
}

// chatRecordWait は、指示の変更の記録を起動の前に待つ上限。
const chatRecordWait = 2 * time.Second

// stopProcess はプロセスとその子を止め、終わりが記録されるまで待つ。進行中の返事は stopped になる。呼び出し元は
// a.op を持つ。止められなければ誤りを返し、プロセスは登録したままにする（2 つ目を起動しないため）。
func (c *chatRunner) stopProcess(ctx context.Context, a *chatAgent, p *chatProcess) error {
	a.mu.Lock()
	p.stopping = true
	p.disarmIdleLocked()
	a.mu.Unlock()
	if p.conv != nil {
		if err := p.conv.Stop(ctx); err != nil {
			return err
		}
	}
	a.mu.Lock()
	if a.proc == p {
		a.proc = nil
	}
	a.mu.Unlock()
	return nil
}

// events はプロセス 1 つの途中の分を、ストアへ書く関数にする。実行エンジンはこれらを 1 つずつ呼ぶ。
// 返事の合間に届いた発言と道具の使用は、結び付ける返事が無いので書かない。
func (c *chatRunner) events(a *chatAgent, p *chatProcess) core.ChatConversationEvents {
	bg := context.Background()
	// write は進行中の返事があるときだけ書く。ストアが混んでいる（ErrStoreBusy）ときだけ、短く間を置いてやり直す
	// （ほかの誤りはやり直さない）。実行エンジンは途中の分を 1 つずつ呼ぶので、やり直しの間に次の分は書かれず、
	// 順は崩れない。
	// heard は、発言の後に実行エンジンの出力の行を読んだこと（途中の分を含む）を覚える。
	heard := func() {
		a.mu.Lock()
		p.gotOutput = true
		a.mu.Unlock()
	}
	write := func(fn func(st *core.Store, replyID int64) error) {
		a.mu.Lock()
		p.gotOutput = true
		replyID, compacting := p.replyID, p.compacting
		a.mu.Unlock()
		if replyID == 0 || compacting {
			return // 圧縮の結果の行へは、発言・道具の行を結び付けない
		}
		_ = c.writeWithRetry(p.name, func(st *core.Store) error { return fn(st, replyID) })
	}
	return core.ChatConversationEvents{
		Started: func() {
			heard()
			_ = c.writeWithRetry(p.name, func(st *core.Store) error { return st.MarkChatEngineStarted(bg, p.sessionID) })
		},
		Speech: func(text string) {
			write(func(st *core.Store, id int64) error { return st.AppendChatSpeech(bg, id, text) })
		},
		ToolStarted: func(use core.ChatToolUse) {
			write(func(st *core.Store, id int64) error { return st.StartChatTool(bg, id, use) })
		},
		ToolFinished: func(toolUseID string, ok bool) {
			write(func(st *core.Store, id int64) error { return st.FinishChatTool(bg, id, toolUseID, ok) })
		},
		Prompt: func(req core.ChatPromptRequest) {
			heard()
			c.prompt(a, p, req)
		},
		PromptCancelled: func(requestID string) { c.promptCancelled(a, p, requestID) },
		ReplyEnded: func(end core.ChatReplyEnd) {
			if c.compactNeverRead(a, p, end) {
				return // 圧縮の文が読まれる前に終わった。続く Exited が、起動し直して送り直す
			}
			heard()
			c.replyEnded(a, p, end)
		},
		Exited: func(exit core.ChatExit) { c.exited(a, p, exit) },
		AdditionRead: func(ref string, intoReply bool) {
			heard()
			c.additionRead(a, p, ref, intoReply)
		},
		OutputAfterSend: heard,
	}
}

// prompt は確認を受ける。進行中の返事があれば、答えを待つ確認として記録する。返事の合間なら、断る答えを返して、
// 確認が届いた時点で最後だった返事の行に断った確認として記録する（記録するまでの間に次の返事の行ができても、
// そちらには付けない）。
func (c *chatRunner) prompt(a *chatAgent, p *chatProcess, req core.ChatPromptRequest) {
	a.mu.Lock()
	replyID, lastReplyID, compacting := p.replyID, p.lastReplyID, p.compacting
	a.mu.Unlock()
	if compacting && replyID != 0 {
		// 圧縮の間は答えを待たせない（要約が終わると答えられない）。返事の合間と同じ文で断り、結果の行に付ける。
		lastReplyID = replyID
	} else if replyID != 0 {
		err := c.writeWithRetry(p.name, func(st *core.Store) error {
			_, err := st.RecordChatPrompt(context.Background(), replyID, req)
			return err
		})
		if err != nil {
			// 記録できない確認には画面から答えられないので、断って実行エンジンを待たせない。
			if derr := deny(p, req); derr != nil {
				// 断ることもできなければ、返事が進行中のまま残らないようにプロセスを止める（返事は failed になる）。
				// 途中の分を受ける関数の中からは Stop を呼べないので、別に呼ぶ。
				go func() {
					<-p.ready
					if p.conv != nil {
						ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
						defer cancel()
						_ = p.conv.Stop(ctx)
					}
				}()
			}
		}
		return
	}
	if err := deny(p, req); err != nil {
		return // 送れなかった答えは記録しない
	}
	_ = c.writeWithRetry(p.name, func(st *core.Store) error {
		return st.RecordDeniedChatPrompt(context.Background(), lastReplyID, req, chatBetweenRepliesDenyMessage)
	})
}

// promptCancelled は、実行エンジンが取り下げた確認 1 件だけを expired にする（ほかの確認は答えを待ったまま）。
// 返事の合間に届いた確認は断って記録済みなので、何も変えない。
func (c *chatRunner) promptCancelled(a *chatAgent, p *chatProcess, requestID string) {
	a.mu.Lock()
	replyID, compacting := p.replyID, p.compacting
	a.mu.Unlock()
	if replyID == 0 || compacting {
		return
	}
	_ = c.writeWithRetry(p.name, func(st *core.Store) error {
		_, err := st.ExpireChatPromptByRequest(context.Background(), replyID, requestID)
		return err
	})
}

func deny(p *chatProcess, req core.ChatPromptRequest) error {
	return answerEngine(p, req.RequestID, core.ChatPromptAnswer{Decision: core.ChatDecisionDeny, Message: chatBetweenRepliesDenyMessage})
}

// answerEngine は確認への答えをプロセスへ送る。
func answerEngine(p *chatProcess, requestID string, answer core.ChatPromptAnswer) error {
	<-p.ready
	if p.conv == nil {
		return errors.New("実行エンジンを起動できていない")
	}
	// 書き込みの途中で取り消すとプロセスが止まるので、要求の ctx は使わない。
	ctx, cancel := context.WithTimeout(context.Background(), chatAnswerWait)
	defer cancel()
	return p.conv.Answer(ctx, requestID, answer)
}

// answerPrompt は確認への答えを受ける。答えを待っていて形が合うことを core で確かめ、先に実行エンジンへ送り、
// 送れたら記録する。送れなければ、その返事の答えを待つ確認を expired にして errChatAnswerNotSent を返す
// （答えは記録しない）。ほかの誤りは core の誤り。プロセスを待つ間は、ストアを借りない。
func (c *chatRunner) answerPrompt(ctx context.Context, a *chatAgent, name string, promptID int64, answer core.ChatPromptAnswer) error {
	a.settle.Lock()
	defer a.settle.Unlock()
	st, release, le := c.fleet.Acquire(ctx, name)
	if le != nil {
		return le
	}
	prompt, err := st.CheckChatPromptAnswer(ctx, promptID, answer)
	release()
	if err != nil {
		return err
	}

	var (
		// expire は答えを送れなかったときに expired にする確認を選ぶ。プロセスが動いていなければ、その返事の
		// どの確認も答えられないので返事の分すべて。動いていて送れなかっただけなら、その 1 件だけ（ほかの確認は、
		// プロセスが動いている間は答えられる。プロセスが終わっていれば、返事の終わりの処理が残りを expired にする）。
		expire  func(st *core.Store) error
		sendErr error
	)
	p, replyID := a.replying()
	if p == nil || replyID != prompt.MessageID {
		sendErr = errors.New("確認を求めたプロセスが動いていない")
		expire = func(st *core.Store) error {
			_, err := st.ExpireChatReplyPrompts(context.Background(), prompt.MessageID)
			return err
		}
	} else if sendErr = answerEngine(p, prompt.RequestID, answer); sendErr != nil {
		expire = func(st *core.Store) error {
			_, err := st.ExpireChatPromptByRequest(context.Background(), prompt.MessageID, prompt.RequestID)
			return err
		}
	}
	if sendErr != nil {
		if werr := c.writeWithRetry(name, expire); werr != nil {
			return werr
		}
		return fmt.Errorf("%w: %s", errChatAnswerNotSent, sendErr.Error())
	}
	return c.writeWithRetry(name, func(st *core.Store) error {
		_, err := st.AnswerChatPrompt(context.Background(), promptID, answer)
		return err
	})
}

// writeWithRetry はストアを借りて書く。ほかの書き込みとぶつかったとき（ErrStoreBusy）だけ、短く間を置いて数回
// やり直す。ほかの誤りと、ストアを借りられない誤りは、やり直さずに返す。
func (c *chatRunner) writeWithRetry(name string, fn func(st *core.Store) error) error {
	var err error
	for attempt := 0; attempt < chatWriteAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(chatWriteRetryWait)
		}
		st, release, le := c.fleet.Acquire(context.Background(), name)
		if le != nil {
			return le
		}
		err = fn(st)
		release()
		if !errors.Is(err, core.ErrStoreBusy) {
			return err
		}
	}
	return err
}

// replyEnded は返事の終わりを記録し、休ませるための時計を始める。
func (c *chatRunner) replyEnded(a *chatAgent, p *chatProcess, end core.ChatReplyEnd) {
	a.mu.Lock()
	replyID, stopping, compacting := p.replyID, p.stopping, p.compacting
	a.mu.Unlock()
	if replyID == 0 {
		return
	}
	state := end.State
	if !validEndState(state) {
		state = core.ChatStateFailed
	}
	// サーバが止めている間に届いた終わりは、失敗にしない。
	if stopping && state != core.ChatStateSessionLost && state != core.ChatStateDone {
		state = core.ChatStateStopped
	}
	total := end.CostTotalUSD
	if total != nil && *total < 0 {
		total = nil
	}
	if compacting {
		// 止めた圧縮の費用は 0。失敗・利用上限の理由は結果の行の本文に残す。実測値は記録しない。
		reason := end.ErrorSummary
		if state == core.ChatStateStopped {
			total, reason = nil, ""
		}
		c.finishCompact(a, p.name, replyID, state, total, reason)
	} else {
		c.finishReplyWithUsage(a, p.name, replyID, state, total, end.Usage)
	}

	if state == core.ChatStateDone {
		// flywheel が持っている追加の指示があれば、次の発言として送る（op を取るので別に呼ぶ）。
		go c.drain(a, p.name)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if p.replyID != replyID {
		return // 次の発言をもう受けた
	}
	p.replyID, p.compacting, p.compactKeep = 0, false, ""
	if p.stopping || p.exited {
		return
	}
	// 続けられなかった会話は閉じたので、そのプロセスはすぐに止める。ほかは放置の時間の後に止める。
	wait := c.idle
	if state == core.ChatStateSessionLost {
		wait = 0
	}
	p.disarmIdleLocked()
	generation := p.idleGeneration
	p.cancelIdle = c.afterFunc(wait, func() { c.rest(a, p, generation) })
}

// exited はプロセスの終わり。返事の途中なら failed（サーバが止めた分は stopped）にする。返事の合間の終わりは
// 何も記録しない。ただし、前の返事を終えたプロセスへ発言を送った後、途中の分が何も届かないまま終わったときは、
// 発言が読まれる前に終わりかけていたとみなし、返事を失敗にせず新しいプロセスへ送り直す。
func (c *chatRunner) exited(a *chatAgent, p *chatProcess, exit core.ChatExit) {
	closing := c.isClosing()
	a.mu.Lock()
	replyID, stopping, compacting := p.replyID, p.stopping, p.compacting
	p.exited = true
	p.disarmIdleLocked()
	resend := replyID != 0 && !stopping && !closing && p.reused && !p.gotOutput
	a.mu.Unlock()
	if resend {
		p.cleanup()
		// 途中の分を受ける関数の中では op を取らない。p は登録したままにして、送り直す側が置き換える。
		go c.redeliver(a, p, replyID)
		return
	}
	if replyID != 0 {
		state := core.ChatStateFailed
		if stopping {
			state = core.ChatStateStopped
		}
		if compacting {
			reason := ""
			if state == core.ChatStateFailed {
				reason = exit.ErrorSummary
				if strings.TrimSpace(reason) == "" {
					reason = chatCompactExitedReason
				}
			}
			c.finishCompact(a, p.name, replyID, state, nil, reason)
		} else {
			c.finishReply(a, p.name, replyID, state, nil)
		}
	} else if !closing {
		// 返事の合間に終わった。渡して、まだ読まれていない追加の指示は、もう読まれないので、読まれたか分からない
		// 発言にする。flywheel が持っている分は、次の発言として送る。
		// 発言と重ならないよう、op を持つ drain が数え直して記録する（途中の分を受ける関数の中では op を取らない）。
		defer func() { go c.drain(a, p.name) }()
	}
	p.cleanup()
	// 終わりを記録してから返事の行を手放して外す（記録の前に手放すと、サーバの停止が記録を待たずにストアを閉じる。
	// 外した後は、次の発言が新しいプロセスを起動する）。
	a.mu.Lock()
	if p.replyID == replyID {
		p.replyID, p.compacting, p.compactKeep = 0, false, ""
	}
	if a.proc == p {
		a.proc = nil
	}
	a.mu.Unlock()
}

// rest は放置されたプロセスを止める（会話は閉じない）。
func (c *chatRunner) rest(a *chatAgent, p *chatProcess, generation int) {
	a.op.Lock()
	defer a.op.Unlock()
	a.mu.Lock()
	due := a.proc == p && p.idleGeneration == generation && p.replyID == 0
	a.mu.Unlock()
	if !due || c.isClosing() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
	defer cancel()
	_ = c.stopProcess(ctx, a, p)
}

// finishReply は返事の終わりを記録する。記録に失敗すると返事の行が replying のまま残り、次の発言も「新しい会話」も
// 409 になるので、短く間を置いて数回やり直す（それでも書けなければ、stop が行の側から止められる）。
func (c *chatRunner) finishReply(a *chatAgent, name string, replyID int64, state core.ChatMessageState, total *float64) {
	c.finishReplyWithUsage(a, name, replyID, state, total, nil)
}

func (c *chatRunner) finishReplyWithUsage(a *chatAgent, name string, replyID int64, state core.ChatMessageState, total *float64, usage *core.ChatUsage) {
	a.settle.Lock()
	defer a.settle.Unlock()
	for attempt := 0; attempt < chatWriteAttempts; attempt++ {
		done := false
		c.withStore(name, func(st *core.Store) {
			err := st.FinishChatReplyWithUsage(context.Background(), replyID, state, total, usage)
			done = err == nil || errors.Is(err, core.ErrValidation) || errors.Is(err, core.ErrNotFound)
		})
		if done {
			return
		}
		time.Sleep(chatWriteRetryWait)
	}
}

// compactNeverRead は、前の返事を終えたプロセスへ頼んだ圧縮が、出力を 1 行も返さないまま失敗で終わった（文が読まれる前に
// プロセスが終わった。実行エンジンは Exited より先にこの終わりを渡す）かを返す。真なら、終わりを記録せず Exited の送り直しへ任せる。
func (c *chatRunner) compactNeverRead(a *chatAgent, p *chatProcess, end core.ChatReplyEnd) bool {
	closing := c.isClosing()
	a.mu.Lock()
	defer a.mu.Unlock()
	return p.compacting && p.replyID != 0 && p.reused && !p.gotOutput && !p.stopping && !p.exited &&
		end.State == core.ChatStateFailed && !closing
}

// finishCompact は圧縮の結果の行の終わりを記録する（finishReplyWithUsage と同じやり直し）。reason は結果の行の本文。
func (c *chatRunner) finishCompact(a *chatAgent, name string, resultID int64, state core.ChatMessageState, total *float64, reason string) {
	a.settle.Lock()
	defer a.settle.Unlock()
	for attempt := 0; attempt < chatWriteAttempts; attempt++ {
		done := false
		c.withStore(name, func(st *core.Store) {
			err := st.FinishChatCompact(context.Background(), resultID, state, total, reason)
			done = err == nil || errors.Is(err, core.ErrValidation) || errors.Is(err, core.ErrNotFound)
		})
		if done {
			return
		}
		time.Sleep(chatWriteRetryWait)
	}
}

func validEndState(s core.ChatMessageState) bool {
	for _, v := range core.ChatEndStates() {
		if v == s {
			return true
		}
	}
	return false
}

// recoverInterrupted は起動のとき、すべてのワークスペースのストアを 1 回ずつ見て、進行中のまま残った返事を
// stopped に、答えを待ったまま残った確認を expired にする。ストアの無い（開けない）ワークスペースは、作らずに
// 飛ばす。ストアは Fleet を通さず、見るだけ開いてすぐ閉じる（対象が無ければ書かず、-wal・-shm も残さない）。
func (c *chatRunner) recoverInterrupted(ctx context.Context) {
	for _, e := range c.fleet.entries {
		st, err := core.OpenWorkspace(e.path)
		if err != nil {
			continue
		}
		if found, err := st.HasInterruptedChat(ctx); err == nil && found {
			_, _ = st.StopInterruptedChatReplies(ctx)
		}
		_ = st.Close()
	}
}

// stopAll はすべてのプロセスを止め、終わりが記録されるまで待つ（進行中の返事は stopped、答えを待つ確認は
// expired になる）。以後は新しい発言を受けない。
func (c *chatRunner) stopAll() {
	c.mu.Lock()
	c.closing = true
	agents := make([]*chatAgent, 0, len(c.agents))
	for _, a := range c.agents {
		agents = append(agents, a)
	}
	c.mu.Unlock()
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.op.Lock()
			defer a.op.Unlock()
			// 返事の行は止める前に控える（止めた後は、発言を送り直す前の返事の終わりを記録する者がいない）。
			rp, replyID := a.replying()
			if p := a.current(); p != nil {
				ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				defer cancel()
				_ = c.stopProcess(ctx, a, p)
			}
			if replyID != 0 {
				c.finishReply(a, rp.name, replyID, core.ChatStateStopped, nil)
			}
		}()
	}
	// 実行エンジンが応じなくても、Shutdown を縛らない（待ちの上限は Shutdown と同じ）。
	waited := make(chan struct{})
	go func() { wg.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(shutdownTimeout):
	}
	// 実行エンジンの出力を読み切るまでの時間は、この待ちより長くなりうる。終わりがまだ記録されていない返事は、
	// ストアを閉じる前にここで stopped にする。
	for _, a := range agents {
		a.mu.Lock()
		p := a.proc
		var replyID int64
		if p != nil {
			p.stopping = true
			replyID = p.replyID
		}
		a.mu.Unlock()
		if replyID != 0 {
			c.finishReply(a, p.name, replyID, core.ChatStateStopped, nil)
		}
	}
}

// withStore はバックグラウンドの書き込みのためにストアを借りる（借りられなければ何もしない）。
func (c *chatRunner) withStore(name string, fn func(st *core.Store)) {
	st, release, le := c.fleet.Acquire(context.Background(), name)
	if le != nil {
		return
	}
	defer release()
	fn(st)
}

// prepareChatBin は一時のディレクトリを作り、flywheel の名前でサーバの実行ファイルへのシンボリックリンクを置く。
// 戻り値は、そのディレクトリと、消す関数。
func (c *chatRunner) prepareChatBin() (string, func(), error) {
	exe, err := c.executable()
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", chatBinPrefix+strconv.Itoa(os.Getpid())+"-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { _ = os.RemoveAll(dir) }
	if err := os.Symlink(exe, filepath.Join(dir, "flywheel")); err != nil {
		remove()
		return "", nil, err
	}
	return dir, remove, nil
}

// removeStaleChatBins は、強制終了したサーバが残した PATH 用の一時のディレクトリを消す起動の片付け。消すのは、
// 名前のプロセス ID のプロセスがもう無いものだけ（動いているほかのサーバの分は残す）。
func removeStaleChatBins() {
	tmp := os.TempDir()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), chatBinPrefix)
		if !ok || !e.IsDir() {
			continue
		}
		owner, _, ok := strings.Cut(rest, "-")
		pid, err := strconv.Atoi(owner)
		if !ok || err != nil || pid <= 0 {
			continue
		}
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			_ = os.RemoveAll(filepath.Join(tmp, e.Name()))
		}
	}
}
