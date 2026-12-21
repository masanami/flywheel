package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// beforeStartMetricsHandler は GET /api/v1/workspaces/{name}/before-start-metrics（読み取りだけ。
// docs/features/before-start-evaluation.md の「API」）。問い合わせは change（YYYY-MM-DD。省けば、いちばん新しい変更）だけ。
// 形の違う日付・一覧に無い日付は 400（validation_failed）。ストアを書かず、判断点も claude も起動しない。
func beforeStartMetricsHandler(fleet *Fleet) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, r *http.Request, st *core.Store) {
		change := ""
		if q := r.URL.Query(); q.Has("change") {
			change = q.Get("change")
			if change == "" {
				writeError(w, http.StatusBadRequest, CodeValidationFailed, "change は YYYY-MM-DD の日付で指定してください")
				return
			}
		}
		res, err := st.BeforeStartMetrics(r.Context(), change)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromBeforeStartMetrics(res))
	})
}
