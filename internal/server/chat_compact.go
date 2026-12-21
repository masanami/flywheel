package server

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは、対話の欄の圧縮（`/compact`。docs/features/chat-session.md の S5「会話を要約して続ける」）の口と、
// 圧縮を実行エンジンへ頼む流れを持つ。圧縮の結果の行は返事の行と同じに扱う: 進行中の扱い・放置の時計・止める・サーバの
// 停止と起動の片付けは返事と同じ流れ（chat_process.go）で、圧縮の間は chatProcess.compacting を立てる。

const (
	// CodeChatNothingToCompact は、圧縮する会話が無い（開いている会話が無い・始まりの行がまだ出ていない）ときのエラーコード（HTTP 409）。
	CodeChatNothingToCompact = "chat_nothing_to_compact"
	// CodeChatCompactUnsupported は、Codex の会話で圧縮を求められたときのエラーコード（HTTP 409）。
	CodeChatCompactUnsupported = "chat_compact_unsupported"

	// chatCompactExitedReason は、圧縮の途中で実行エンジンが終わり、理由が分からないときに結果の行へ残す文。
	chatCompactExitedReason = "実行エンジンが途中で終わりました。"
)

// chatCompactHandler は `POST …/chat/compact`。判定の順は、Codex の会話（409 chat_compact_unsupported）→ 返事か圧縮が
// 進行中・まだ読まれていない追加の指示がある（409）→ 圧縮する会話が無い（409 chat_nothing_to_compact）→ 実行エンジンが
// 無い（503）。どの誤りでも、会話の行と会話の数を変えない。
func chatCompactHandler(c *chatRunner) http.HandlerFunc {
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
		workDir := st.Workspace()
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
		if engine == "codex" {
			writeError(w, http.StatusConflict, CodeChatCompactUnsupported, "Codex の会話では /compact を使えません")
			return
		}
		var req view.ChatCompactRequest
		if !decodeChatBody(r, &req) {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"instructions": <文字列>（省略可）} だけを受け付ける`)
			return
		}
		chat, err := st.ReadChat(r.Context())
		if err != nil {
			writeCoreError(w, err)
			return
		}
		if chat.Session != nil && (chat.Replying || len(chat.Additions) > 0) {
			writeError(w, http.StatusConflict, CodeConflict, core.ErrChatReplying.Error())
			return
		}
		if chat.Session == nil || !chat.Session.EngineStarted {
			writeError(w, http.StatusConflict, CodeChatNothingToCompact, "要約する会話がまだありません")
			return
		}
		inv := c.engine()
		if inv == nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "対話の実行エンジンが組み込まれていない")
			return
		}
		if c.isClosing() {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "サーバを停止している")
			return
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
		turn, err := st.StartChatCompact(r.Context(), req.Instructions)
		if err != nil {
			switch {
			case errors.Is(err, core.ErrChatReplying):
				writeError(w, http.StatusConflict, CodeConflict, err.Error())
			case errors.Is(err, core.ErrChatNothingToCompact):
				writeError(w, http.StatusConflict, CodeChatNothingToCompact, "要約する会話がまだありません")
			default:
				writeCoreError(w, err)
			}
			return
		}
		// deliverCompact は前のプロセスを止めて待つことがあるので、先にストアを返す。
		release()
		if err := c.deliverCompact(a, name, workDir, inv, turn); err != nil {
			// 記録した後なので、結果の行を失敗（会話を続けられなければ session_lost）として終える。
			state, reason := core.ChatStateFailed, err.Error()
			if errors.Is(err, core.ErrChatTranscriptUnavailable) {
				state, reason = core.ChatStateSessionLost, ""
			}
			c.finishCompact(a, name, turn.ResultMessageID, state, nil, reason)
		}
		writeJSON(w, http.StatusOK, view.ChatCompactResponse{ID: turn.ResultMessageID})
	}
}

// deliverCompact は圧縮を実行エンジンへ頼む。同じ会話のプロセスが動いていればそれへ、無ければ --resume で起動して頼む。
// 呼び出し元は a.op を持つ。頼みは待たない（頼めなければプロセスを止め、結果の行はプロセスの終わりで失敗になる）。
func (c *chatRunner) deliverCompact(a *chatAgent, name, workDir string, inv core.ChatConversationInvoker, turn *core.ChatCompactTurn) error {
	a.mu.Lock()
	p := a.proc
	if p != nil && p.engineSession == turn.EngineSession && !p.stopping && !p.exited {
		p.disarmIdleLocked()
		p.replyID, p.lastReplyID = turn.ResultMessageID, turn.ResultMessageID
		p.compacting, p.compactKeep = true, turn.Keep
		// 前の返事を終えたプロセスが、文を読む前に終わりかけていれば、起動し直して 1 回だけ送り直す。
		p.reused, p.gotOutput, p.inv, p.workDir = true, false, inv, workDir
		a.mu.Unlock()
		go sendCompact(p.conv, turn.Keep)
		return nil
	}
	a.mu.Unlock()
	if p != nil {
		ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
		defer cancel()
		if err := c.stopProcess(ctx, a, p); err != nil {
			return err
		}
	}
	np, err := c.start(a, name, workDir, inv, &core.ChatTurn{
		Engine: turn.Engine, SessionID: turn.SessionID, EngineSession: turn.EngineSession, Resume: true,
		Settings: turn.Settings, ReplyMessageID: turn.ResultMessageID,
	}, true, turn.Keep)
	if err != nil {
		return err
	}
	a.mu.Lock()
	np.inv, np.workDir = inv, workDir
	a.mu.Unlock()
	go sendCompact(np.conv, turn.Keep)
	return nil
}

// sendCompact は圧縮を頼む。頼めなかったプロセスは使えないので止める（結果の行はプロセスの終わりで失敗になる）。
func sendCompact(conv core.ChatConversation, keep string) {
	if err := conv.Compact(context.Background(), keep); err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
		defer cancel()
		_ = conv.Stop(ctx)
	}
}
