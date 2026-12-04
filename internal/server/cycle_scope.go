package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

func cycleScopeHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		var scope *core.CycleScope
		var err error
		if r.Method == http.MethodPost {
			var req view.CycleScopeRequest
			if !decodeScreenBody(w, r, &req) {
				return
			}
			scope, err = st.SetCycleScope(r.Context(), req.Selected, req.Clear)
		} else {
			scope, err = st.ReadCycleScope(r.Context())
		}
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromCycleScope(scope))
	}
}
