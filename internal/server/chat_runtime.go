package server

import (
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
		st, release, le := c.fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		workDir := st.Workspace()
		release()
		provider, ok := c.engine().(core.ChatRuntimeProvider)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "モデル・利用枠の取得に対応していない実行エンジンです")
			return
		}
		info, err := provider.ChatRuntimeInfo(r.Context(), workDir)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "モデル・利用枠を取得できませんでした")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, view.FromChatRuntimeInfo(info))
	}
}
