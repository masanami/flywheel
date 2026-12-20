package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは対話の欄の会話の一覧・閉じた会話の続き・全文の口（docs/features/chat-session.md「画面・API設計」）。
// 全文は、読むたびに実行エンジンの側（core.ChatConversationInvoker）が読み、ストアへ写さない。

// CodeTranscriptUnavailable は会話の全文のファイルが見つからない・読めないときのエラーコード
// （全文の口では HTTP 404、続ける口では 409）。
const CodeTranscriptUnavailable = "transcript_unavailable"

// hasTranscript は、workDir の会話の全文のファイルが見つかるかを返す。実行エンジンが組み込まれていなければ
// 偽（どの会話も「見つからない」として扱う）。ファイルを調べるので遅いことがあり、ストアを借りている間と、書き込みの
// 中では呼ばない。
func (c *chatRunner) hasTranscript(ctx context.Context, workDir, engineSession string) bool {
	inv := c.engine()
	return inv != nil && inv.HasTranscript(ctx, core.ChatTranscriptRef{SessionID: engineSession, WorkDir: workDir})
}

// chatSessionsHandler は `GET …/chat/sessions`。
func chatSessionsHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		st, release, le := c.fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		workDir := st.Workspace()
		sessions, err := st.ListChatSessions(r.Context(), nil)
		release() // 全文のファイルを調べる間は、ストアを借りない
		if err != nil {
			writeCoreError(w, err)
			return
		}
		for i := range sessions {
			sessions[i].TranscriptAvailable = c.hasTranscript(r.Context(), workDir, sessions[i].EngineSession)
		}
		writeJSON(w, http.StatusOK, view.FromChatSessions(sessions))
	}
}

// chatResumeHandler は `POST …/chat/sessions/{id}/resume`。判定の順は core が持つ。成功したら、選んだ会話の
// ものでないプロセスを止める（開いている会話を指したときは、そのプロセスはそのまま）。
func chatResumeHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name, engineSession := r.PathValue("name"), r.PathValue("id")
		if !c.knownAgent(w, r, name) {
			return
		}
		a := c.agent(name)
		a.op.Lock()
		defer a.op.Unlock()
		// 全文のファイルの有無は、書き込みの前に調べる（書き込みのロックを握ったままファイルを調べない）。判定の順は
		// core が持ち、調べた結果はその順で使う。
		st, release, le := c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		workDir := st.Workspace()
		release()
		available := c.hasTranscript(r.Context(), workDir, engineSession)
		st, release, le = c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		release = sync.OnceFunc(release)
		defer release()
		if err := st.ResumeChatSession(r.Context(), engineSession, available); err != nil {
			switch {
			case errors.Is(err, core.ErrChatReplying):
				writeError(w, http.StatusConflict, CodeConflict, err.Error())
			case errors.Is(err, core.ErrChatTranscriptUnavailable):
				writeError(w, http.StatusConflict, CodeTranscriptUnavailable, err.Error())
			default:
				writeCoreError(w, err)
			}
			return
		}
		release() // プロセスの終わりを待つ間は、ストアを借りない
		if p := a.current(); p != nil && p.engineSession != engineSession {
			ctx, cancel := context.WithTimeout(context.Background(), chatStopWait)
			defer cancel()
			// 会話は開き直し終えたので、止め切れなくても成功にする（次の発言の前と、サーバの停止で止め直す）。
			_ = c.stopProcess(ctx, a, p)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeChatNameBody は名前を変える口の本文 {"name": <文字列>} を読む。形が誤っていれば 400 を書いて false を返す。
// 構造体への復号はキーの大文字小文字を区別しないので、キーは map で受けて "name" だけを厳密に確かめる。
func decodeChatNameBody(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req map[string]json.RawMessage
	var name string
	if ok := decodeChatBody(r, &req); !ok || len(req) != 1 || json.Unmarshal(req["name"], &name) != nil || req["name"] == nil || string(req["name"]) == "null" {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"name": <文字列>} だけを受け付ける`)
		return "", false
	}
	return name, true
}

// chatNameHandler は `POST …/chat/name`。まだ記録が無いいまの会話に名前を付ける（開いている会話が無ければ記録を作る。
// 実行エンジンは起動しない。発言の行も作らない）。開いている会話がすでにあれば 409（conflict）。本文と名前の検査は
// chatSessionNameHandler と同じ。宣言が読めないときは発言の口と同じ誤りで断り、会話を作らない。
func chatNameHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name, ok := decodeChatNameBody(w, r)
		if !ok {
			return
		}
		st, release, le := c.fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		decl, err := core.LoadAgentDeclaration(st.Workspace())
		if err != nil {
			writeCoreError(w, err)
			return
		}
		if err := st.NameNewChatSession(r.Context(), name, decl.Engine()); err != nil {
			writeCoreError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// chatSessionNameHandler は `POST …/chat/sessions/{id}/name`。本文は {"name": <文字列>} だけ（無い・文字列でない・知らない
// キーは 400）。名前の検査は core が持つ。プロセスにも返事にも触らないので、返事が進行中でも受ける。
func chatSessionNameHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name, ok := decodeChatNameBody(w, r)
		if !ok {
			return
		}
		st, release, le := c.fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		if err := st.SetChatSessionName(r.Context(), r.PathValue("id"), name); err != nil {
			writeCoreError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// chatTranscriptHandler は `GET …/chat/sessions/{id}/transcript`。読むのは、このエージェントのストアに
// ある会話だけ（実行エンジンは会話の識別でファイルを探すので、ほかの場所の会話を指させない）。
func chatTranscriptHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		engineSession := r.PathValue("id")
		st, release, le := c.fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		release = sync.OnceFunc(release)
		defer release()
		workDir := st.Workspace()
		exists, err := st.ChatSessionExists(r.Context(), engineSession)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		release() // ファイルを読む間は、ストアを借りない
		if !exists {
			writeError(w, http.StatusNotFound, CodeNotFound, "その会話は無い")
			return
		}
		inv := c.engine()
		if inv == nil {
			writeError(w, http.StatusNotFound, CodeTranscriptUnavailable, "対話の実行エンジンが組み込まれていない")
			return
		}
		entries, err := inv.ReadTranscript(r.Context(), core.ChatTranscriptRef{SessionID: engineSession, WorkDir: workDir})
		if err != nil {
			writeError(w, http.StatusNotFound, CodeTranscriptUnavailable, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, view.FromChatTranscript(entries))
	}
}
