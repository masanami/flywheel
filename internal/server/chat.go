package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは対話の欄の口のうち、読み取りと、発言・止める・新しい会話（docs/features/chat-session.md
// 「画面・API設計」）。確認への答えは chat_prompts.go、会話の一覧・続ける・全文は chat_sessions.go。会話の
// 実行エンジンのプロセスの寿命は chat_process.go が持つ。

// CodeEngineUnavailable は実行エンジンのコマンドが見つからないときのエラーコード（HTTP 503）。
const CodeEngineUnavailable = "engine_unavailable"

// chatBodyLimit は POST の本文の上限（バイト）。
const chatBodyLimit = 1 << 20

// chatGetHandler は `GET …/chat`。
func chatGetHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		chat, err := st.ReadChat(r.Context())
		if err != nil {
			writeCoreError(w, err)
			return
		}
		limits, engine := chatRateLimits(r.Context(), st, chat)
		resp := view.FromChat(chat, limits)
		if chat.Session == nil {
			// 会話が無いときも、枠を読んだ宣言の実行エンジンを返す（画面が Claude と決めつけない）。
			resp.Engine = engine
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// chatRateLimits は、残してある 5 時間の枠と週の枠を返す。実行エンジンは開いている会話のもの（ReadChat の会話の実行エンジン。
// CurrentChatEngine と同じ値）で、無ければ宣言の Engine()。宣言が読めない・枠を読めないときは空（会話の読み取りを壊さない）。
func chatRateLimits(ctx context.Context, st *core.Store, chat *core.Chat) ([]core.ChatRateLimit, string) {
	engine := ""
	if chat.Session != nil {
		engine = chat.Session.Engine
	}
	if engine == "" {
		decl, err := core.LoadAgentDeclaration(st.Workspace())
		if err != nil {
			return nil, ""
		}
		engine = decl.Engine()
	}
	limits, err := st.ChatRateLimits(ctx, engine)
	if err != nil {
		return nil, engine
	}
	return limits, engine
}

// decodeChatBody は本文の JSON を 1 つだけ読む。知らないキーと、後に続く値は受けない。
func decodeChatBody(r *http.Request, into any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, chatBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return false
	}
	_, err := dec.Token()
	return errors.Is(err, io.EOF)
}

// knownAgent は name のエージェントのストアを借りられるかを確かめ、借りられなければ誤りを返す。ストアはすぐ返す。
//
// 排他の順は chatAgent.op が先で、ストアの貸し出しが後。プロセスを止めて待つ間はストアを借りない（プロセスの
// 終わりの記録もストアを借りるので、間に貸し出しの書き込みの待ちが入ると進まなくなる）。
func (c *chatRunner) knownAgent(w http.ResponseWriter, r *http.Request, name string) bool {
	_, release, le := c.fleet.Acquire(r.Context(), name)
	if le != nil {
		writeError(w, le.Status, le.Code, le.Message)
		return false
	}
	release()
	return true
}

// chatMessagesHandler は `POST …/chat/messages`。
func chatMessagesHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name := r.PathValue("name")
		if !c.knownAgent(w, r, name) {
			return
		}

		var req view.ChatPostRequest
		if ok := decodeChatBody(r, &req); !ok || strings.TrimSpace(req.Text) == "" {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"text": <空でない文字列>, "viewing": {"challenge_id", "task_id"}（省略可）} だけを受け付ける`)
			return
		}
		inv := c.engine()
		if inv == nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "対話の実行エンジンが組み込まれていない")
			return
		}
		a := c.agent(name)
		a.op.Lock()
		defer a.op.Unlock()
		if c.isClosing() {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "サーバを停止している")
			return
		}
		st, release, le := c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		release = sync.OnceFunc(release)
		defer release()
		workDir := st.Workspace()
		// 宣言が読めない（無くした項目が残っている場合を含む）まま欄を動かさない。起動したままのプロセスが
		// あっても、発言のたびに確かめる。
		decl, err := core.LoadAgentDeclaration(workDir)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		engine := decl.Engine()
		if current, err := st.CurrentChatEngine(r.Context()); err != nil {
			writeCoreError(w, err)
			return
		} else if current != "" {
			engine = current
		}
		var availableErr error
		if provider, ok := inv.(interface {
			AvailableForEngine(context.Context, string) error
		}); ok {
			availableErr = provider.AvailableForEngine(r.Context(), engine)
		} else {
			availableErr = inv.Available(r.Context())
		}
		if availableErr != nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, availableErr.Error())
			return
		}
		var viewing *core.ChatViewing
		if req.Viewing != nil {
			viewing = &core.ChatViewing{ChallengeID: req.Viewing.ChallengeID, TaskID: req.Viewing.TaskID}
		}
		var settings *core.ChatSettings
		if req.Settings != nil {
			settings = &core.ChatSettings{Model: req.Settings.Model, Effort: req.Settings.Effort}
		}
		turn, err := st.PostChatMessageWithEngine(r.Context(), req.Text, viewing, settings, decl.Engine())
		if errors.Is(err, core.ErrChatReplying) {
			// 返事が進行中（か、まだ読まれていない追加の指示がある）。追加の指示として受ける（設定は変えない）。
			release()
			id, aerr := c.addition(r.Context(), a, name, req.Text, viewing)
			if aerr == nil {
				writeJSON(w, http.StatusOK, view.ChatPostResponse{AdditionID: &id})
				return
			}
			if !errors.Is(aerr, core.ErrChatNotReplying) {
				writeCoreError(w, aerr)
				return
			}
			// 確かめる間に返事が終わった。ふつうの発言として受け直す。
			var le *LookupError
			st, release, le = c.fleet.Acquire(r.Context(), name)
			if le != nil {
				writeError(w, le.Status, le.Code, le.Message)
				return
			}
			release = sync.OnceFunc(release)
			defer release()
			turn, err = st.PostChatMessageWithEngine(r.Context(), req.Text, viewing, settings, decl.Engine())
		}
		if err != nil {
			if errors.Is(err, core.ErrChatReplying) {
				writeError(w, http.StatusConflict, CodeConflict, err.Error())
				return
			}
			writeCoreError(w, err)
			return
		}
		// deliver は前のプロセスを止めて待つことがあるので、先にストアを返す。
		release()
		if err := c.deliver(a, name, workDir, inv, turn, core.ChatUtterance{Text: req.Text, Viewing: turn.Viewing, Settings: turn.Settings, FlywheelTexts: turn.FlywheelTexts}); err != nil {
			// Available の後・起動の前に実行エンジンが使えなくなったときは、記録した発言を取り消して、使えない旨を
			// 伝える（取り消せなければ、返事を失敗として終える）。
			if errors.Is(err, core.ErrChatEngineNotFound) {
				if cerr := c.writeWithRetry(name, func(st *core.Store) error { return st.CancelChatTurn(context.Background(), turn) }); cerr != nil {
					c.logf("対話の欄: 起動できなかった発言を取り消せない（ワークスペース %s）: %v", name, cerr)
					c.finishReply(a, name, turn.ReplyMessageID, core.ChatStateFailed, nil)
				}
				writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, err.Error())
				return
			}
			// ほかの理由は、発言を記録した後なので、返事を失敗として終える。
			state := core.ChatStateFailed
			if errors.Is(err, core.ErrChatTranscriptUnavailable) {
				state = core.ChatStateSessionLost
			}
			c.finishReply(a, name, turn.ReplyMessageID, state, nil)
		}
		writeJSON(w, http.StatusOK, view.ChatPostResponse{ID: turn.OwnerMessageID})
	}
}

// chatStopHandler は `POST …/chat/stop`。進行中の返事があれば、プロセスとその子を止めて返事を stopped にする。
// 無ければ何も変えずに成功を返す（動いているプロセスも止めない）。
func chatStopHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name := r.PathValue("name")
		if !c.knownAgent(w, r, name) {
			return
		}
		a := c.agent(name)
		a.op.Lock()
		defer a.op.Unlock()
		if p, replyID := a.replying(); p != nil {
			ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
			defer cancel()
			if err := c.stopProcess(ctx, a, p); err != nil {
				// 止め切れなくても、行は止めた状態にする（終わっていれば何も変わらない）。
				c.finishReply(a, name, replyID, core.ChatStateStopped, nil)
				writeError(w, http.StatusInternalServerError, CodeInternalError, "実行エンジンを止められない: "+err.Error())
				return
			}
			// プロセスが終わり、発言を送り直す前の返事は、終わりを記録する者がいないので、ここで止めた状態にする。
			c.finishReply(a, name, replyID, core.ChatStateStopped, nil)
			// 止める直前に返事が正常に終わっていると、上は何も変えず、持っている追加の指示が次の発言として送られうる
			// （drain が op を待っている）。止めたので、まだ読まれていない分は送らない。
			_ = c.writeWithRetry(name, func(st *core.Store) error { return st.SettleChatAdditions(context.Background()) })
		} else {
			// このサーバが持つ返事が無いのに、ストアが進行中のままなら（終わりを書けなかった等）、行の側を止める。
			// 返事の合間に、まだ読まれていない追加の指示が残っていれば（実行エンジンが次の返事として読む前など）、
			// プロセスを止めて、送らずに止めた・読まれたか分からない発言にする。
			var pending bool
			c.withStore(name, func(st *core.Store) {
				if chat, err := st.ReadChat(r.Context()); err == nil {
					pending = chat.Replying || len(chat.Additions) > 0
				}
			})
			if pending {
				if p := a.current(); p != nil {
					ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
					defer cancel()
					_ = c.stopProcess(ctx, a, p)
				}
				a.settle.Lock()
				defer a.settle.Unlock()
				c.withStore(name, func(st *core.Store) { _, _ = st.StopInterruptedChatReplies(r.Context()) })
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// chatNewHandler は `POST …/chat/new`。いまの会話を閉じて、そのプロセスを止める。返事が進行中なら 409 で、
// 会話もプロセスも変えない。
func chatNewHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name := r.PathValue("name")
		if !c.knownAgent(w, r, name) {
			return
		}
		a := c.agent(name)
		a.op.Lock()
		defer a.op.Unlock()
		st, release, le := c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		release = sync.OnceFunc(release)
		defer release()
		if err := st.CloseChat(r.Context()); err != nil {
			if errors.Is(err, core.ErrChatReplying) {
				writeError(w, http.StatusConflict, CodeConflict, err.Error())
				return
			}
			writeCoreError(w, err)
			return
		}
		release() // プロセスの終わりを待つ間は、ストアを借りない
		if p := a.current(); p != nil {
			ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
			defer cancel()
			// 会話は閉じ終えたので、止め切れなくても成功にする（次の発言の前と、サーバの停止で止め直す）。
			_ = c.stopProcess(ctx, a, p)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
