package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは、対話の欄で返事が進行中の間に送った発言（追加の指示。flywheel#1475・docs/features/chat-session.md
// 「返事の途中の発言」）を扱う。追加の指示は、まず core に queued で記録し、動いているプロセスへ渡す（Steer）。
// Claude Code は渡した指示を自分で、進行中の返事の途中か返事の後に読む（読んだら AdditionRead）。Codex は進行中の
// ターンへ入れられたらその場で確定し、入れられなければ flywheel が持ち、返事が正常に終わった後に 1 件ずつ送る（drain）。
// 失敗・停止で返事が終わったら、まだ読まれていない分は送らない（core が、送らずに止めた・読まれたか分からない発言にする）。

// chatSteerWait は、追加の指示を実行エンジンへ渡すのを待つ上限。渡す間は op を持つ（止める・新しい会話を待たせる）
// ので短くする。
const chatSteerWait = 10 * time.Second

// addition は追加の指示を記録して、動いているプロセスへ渡す。呼び出し元は a.op を持つ。記録した追加の指示の
// 識別を返す。返事が進行中でなく、まだ読まれていない追加の指示も無ければ core.ErrChatNotReplying（ふつうの発言と
// して送る）。
func (c *chatRunner) addition(ctx context.Context, a *chatAgent, name, text string, viewing *core.ChatViewing) (int64, error) {
	// 圧縮の間は渡さない（a.op を持つので、圧縮はこの間に新しく始まらない。記録の前に見て、記録の後に圧縮が終わっても、
	// 渡さずに drain が次の発言として送る）。
	a.mu.Lock()
	compacting := a.proc != nil && a.proc.compacting
	a.mu.Unlock()
	var ticket *core.ChatAdditionTicket
	var err error
	c.withStore(name, func(st *core.Store) { ticket, err = st.AddChatAddition(ctx, text, viewing) })
	if err == nil && ticket == nil {
		err = errors.New("ストアを借りられない")
	}
	if err != nil {
		return 0, err
	}
	// 先に持っている分があれば、順を守るため渡さずに後ろへ並べる（drain が古い順に送る）。
	queued := 0
	c.withStore(name, func(st *core.Store) { queued, _, _ = st.PendingChatAdditions(ctx) })
	if queued <= 1 && !compacting {
		c.steer(a, name, ticket.Ref, ticket.EngineSession, core.ChatAddition{Ref: ticket.Ref, Text: text, Viewing: ticket.Viewing})
	}
	// 渡せず、返事も進行中でなければ（プロセスが返事の合間に終わった等）、待たせずにここで次の発言として送る。
	c.drainLocked(a, name)
	return ticket.ID, nil
}

// steer は追加の指示を動いているプロセスへ渡し、結果を記録する。呼び出し元は a.op を持つ。その会話のプロセスが
// 動いていなければ渡さない（queued のまま。返事が正常に終われば drain が送り、失敗・停止なら送らずに止める）。
func (c *chatRunner) steer(a *chatAgent, name, ref, engineSession string, add core.ChatAddition) {
	a.mu.Lock()
	p := a.proc
	live := p != nil && p.engineSession == engineSession && !p.stopping && !p.exited && !p.compacting // 圧縮の間は渡さない（終わった後に送る）
	a.mu.Unlock()
	if !live {
		return
	}
	<-p.ready
	if p.conv == nil {
		return
	}
	bg := context.Background()
	// 渡す前に sent にする（渡した後・記録の前に返事が終わっても、渡していないと見せない）。
	if err := c.writeWithRetry(name, func(st *core.Store) error { return st.MarkChatAdditionSent(bg, ref) }); err != nil {
		return // 記録できなければ渡さない（queued のまま）
	}
	ctx, cancel := context.WithTimeout(bg, chatSteerWait)
	defer cancel()
	outcome, err := p.conv.Steer(ctx, add)
	switch {
	case err == nil && outcome == core.ChatSteerApplied:
		_ = c.writeWithRetry(name, func(st *core.Store) error {
			_, err := st.ConsumeChatAddition(bg, ref, core.ChatDeliverySteered)
			return err
		})
	case err == nil:
		// 渡した。読んだら AdditionRead が記録する。
	case errors.Is(err, core.ErrChatSteerUnavailable):
		// 受けられなかった（渡っていない）。返事が正常に終わった後に送るため持っておく。
		_ = c.writeWithRetry(name, func(st *core.Store) error { return st.RequeueChatAddition(bg, ref) })
	default:
		// 渡ったかが分からない。二重に送らないよう、送り直さずに、読まれたか分からない発言にする。
		c.logf("対話の欄: 追加の指示を渡せたか分からない（ワークスペース %s）: %v", name, err)
		_ = c.writeWithRetry(name, func(st *core.Store) error {
			_, err := st.ConsumeChatAddition(bg, ref, core.ChatDeliveryUnknown)
			return err
		})
	}
}

// additionRead は、実行エンジンが追加の指示 ref を読んだことを記録する（途中の分を受ける関数。op を取らない）。
// 進行中の返事の途中で読んだなら steered の発言にする。前の返事の後に次の返事として読んだなら、その発言から
// 返事の行を作り、以後の途中の分をその返事へ結び付ける。
func (c *chatRunner) additionRead(a *chatAgent, p *chatProcess, ref string, intoReply bool) {
	bg := context.Background()
	if intoReply {
		_ = c.writeWithRetry(p.name, func(st *core.Store) error {
			_, err := st.ConsumeChatAddition(bg, ref, core.ChatDeliverySteered)
			return err
		})
		return
	}
	var turn *core.ChatTurn
	err := c.writeWithRetry(p.name, func(st *core.Store) error {
		var err error
		turn, err = st.StartChatReplyForAddition(bg, ref)
		return err
	})
	if err != nil || turn == nil {
		// 記録できない返事を実行エンジンに続けさせない（発言も道具の使用も残らない）。止めると、返事の合間の
		// 終わりとして扱われる。途中の分を受ける関数の中からは Stop を呼べないので、別に呼ぶ。
		c.logf("対話の欄: 追加の指示から始まった返事を記録できないので、実行エンジンを止める（ワークスペース %s）: %v", p.name, err)
		go func() {
			<-p.ready
			if p.conv != nil {
				ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
				defer cancel()
				_ = p.conv.Stop(ctx)
			}
		}()
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p.disarmIdleLocked()
	p.replyID, p.lastReplyID = turn.ReplyMessageID, turn.ReplyMessageID
	p.reused, p.gotOutput = false, true
}

// drain は、返事が正常に終わった後・プロセスが返事の合間に終わった後に、flywheel が持っている追加の指示のうち
// 最も古いものを、次の発言として送る（1 件ずつ。次の返事が正常に終われば、また呼ばれる）。
func (c *chatRunner) drain(a *chatAgent, name string) {
	a.op.Lock()
	defer a.op.Unlock()
	c.drainLocked(a, name)
}

// drainLocked は drain の本体。呼び出し元は a.op を持つ。動いているプロセスが無いのに実行エンジンへ渡した指示が
// 残っていれば、もう読まれないので読まれたか分からない発言にする。返事が進行中・渡した指示が残っている・持って
// いる指示が無いときは送らない。
func (c *chatRunner) drainLocked(a *chatAgent, name string) {
	if c.isClosing() {
		return
	}
	queued, sent := 0, 0
	c.withStore(name, func(st *core.Store) { queued, sent, _ = st.PendingChatAdditions(context.Background()) })
	if queued == 0 && sent == 0 {
		return // 書き込みをしない（返事の終わりのたびに呼ぶので）
	}
	if sent > 0 {
		a.mu.Lock()
		p := a.proc
		gone := p == nil || p.exited
		a.mu.Unlock()
		if gone {
			_ = c.writeWithRetry(name, func(st *core.Store) error { return st.SettleSentChatAdditions(context.Background()) })
		}
	}
	inv := c.engine()
	if queued == 0 || inv == nil {
		return
	}
	var (
		turn    *core.ChatTurn
		workDir string
	)
	err := c.writeWithRetry(name, func(st *core.Store) error {
		var err error
		workDir = st.Workspace()
		turn, err = st.StartNextQueuedChatReply(context.Background())
		return err
	})
	if err != nil || turn == nil {
		return
	}
	u := core.ChatUtterance{Text: turn.Text, Viewing: turn.Viewing, Settings: turn.Settings, FlywheelTexts: turn.FlywheelTexts}
	if err := c.deliver(a, name, workDir, inv, turn, u); err != nil {
		state := core.ChatStateFailed
		if errors.Is(err, core.ErrChatTranscriptUnavailable) {
			state = core.ChatStateSessionLost
		}
		c.finishReply(a, name, turn.ReplyMessageID, state, nil)
	}
}

// chatAdditionCancelHandler は `POST …/chat/additions/{id}/cancel`。flywheel が持っている（実行エンジンへ渡して
// いない）追加の指示だけを取り消す。渡した後は 409、無い識別は 404。
func chatAdditionCancelHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name := r.PathValue("name")
		if !c.knownAgent(w, r, name) {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, CodeNotFound, "その送信待ちの指示は無い")
			return
		}
		a := c.agent(name)
		// 渡す（steer）・送る（drain）とぶつからないよう、エージェントの操作として直列にする。
		a.op.Lock()
		defer a.op.Unlock()
		st, release, le := c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		switch err := st.CancelChatAddition(r.Context(), id); {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, core.ErrNotFound):
			writeError(w, http.StatusNotFound, CodeNotFound, "その送信待ちの指示は無い（読まれた・止めた・取り消した後を含む）")
		case errors.Is(err, core.ErrChatAdditionNotQueued):
			writeError(w, http.StatusConflict, CodeConflict, "もう実行エンジンへ渡したので取り消せない")
		default:
			writeCoreError(w, err)
		}
	}
}
