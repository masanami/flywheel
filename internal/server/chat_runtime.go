package server

import (
	"context"
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// chatRuntimeHandler is an explicit information refresh, separate from chat history and polling.
func chatRuntimeHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name := r.PathValue("name")
		st, release, le := c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		workDir := st.Workspace()
		current, readErr := st.CurrentChatEngine(r.Context())
		release()
		if readErr != nil {
			writeCoreError(w, readErr)
			return
		}
		decl, err := core.LoadAgentDeclaration(workDir)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		engine := decl.Engine()
		if current != "" {
			engine = current
		}
		provider, ok := c.engine().(core.ChatRuntimeProvider)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "モデル・利用枠の取得に対応していない実行エンジンです")
			return
		}
		var info core.ChatRuntimeInfo
		if p, ok := c.engine().(interface {
			ChatRuntimeInfoForEngine(context.Context, string, string) (core.ChatRuntimeInfo, error)
		}); ok {
			info, err = p.ChatRuntimeInfoForEngine(r.Context(), workDir, engine)
		} else {
			info, err = provider.ChatRuntimeInfo(r.Context(), workDir)
		}
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "モデル・利用枠を取得できませんでした")
			return
		}
		// 取り直しの間（最大 30 秒）はストアを借りない。成功してから残し、残せなくても取れた値は返す。
		info.RateLimits = c.recordChatRateLimits(name, engine, info.RateLimits)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, view.FromChatRuntimeInfo(info))
	}
}

// recordChatRateLimits は取り直しで返った枠を残し、返った枠と残してある値を合わせた一覧を返す。返らなかった 5 時間の枠と
// 週の枠は残してある値で埋まる。残す書き込みに失敗したときは、残してある値だけを読み直して合わせる（それも読めなければ
// 残してある値は無いものとして、返った値だけを返す）。応答を誤りにしない。
func (c *chatRunner) recordChatRateLimits(name, engine string, returned []core.ChatRateLimit) []core.ChatRateLimit {
	var stored []core.ChatRateLimit
	err := c.writeWithRetry(name, func(st *core.Store) error {
		var err error
		stored, err = st.RecordChatRateLimits(context.Background(), engine, returned)
		return err
	})
	if err != nil {
		stored = nil
		c.withStore(name, func(st *core.Store) {
			if got, err := st.ChatRateLimits(context.Background(), engine); err == nil {
				stored = got
			}
		})
	}
	return core.MergeChatRateLimits(stored, returned)
}
