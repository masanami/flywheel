package server

import (
	"net/http"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// goalsHandler は GET /api/v1/workspaces/{name}/goals[?status=active|withdrawn|all]（読み取りだけ）。
// 成功の本文は view.GoalListResponse（`flywheel goal list --json` と同じ形）。status の既定は active（`goal list` と同じ）。
// 閉集合の判定は core.ListGoals が持つ。空の値は core が「全部」と読むので、CLI の `--status ""` と同じく不正として止める。
func goalsHandler(fleet *Fleet) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, r *http.Request, st *core.Store) {
		q := r.URL.Query()
		status := "active"
		if q.Has("status") {
			status = strings.TrimSpace(q.Get("status"))
			if status == "" {
				writeCoreError(w, core.ErrValidation)
				return
			}
		}
		gs, err := st.ListGoals(r.Context(), core.GoalFilter{Status: status})
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromGoalList(gs))
	})
}
