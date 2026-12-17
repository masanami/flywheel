package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/view"
)

// provisionalDecisionsHandler は GET …/provisional-decisions（SV の仮決め。docs/features/supervisor-provisional-decisions.md）。
// 既定は未確認の見てほしいものだけ、?all=true で記録だけのものと確かめ済みを含める全部（区分 review_class で見分ける）。記録した順（古い順）にすべて返し、件数で切らない（知らせの口の直近 20 件とは別の口）。
// 本文は CLI の `flywheel provisional list [--all] --json` と同じ値（view の変換を共有する）。
func provisionalDecisionsHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		all := r.URL.Query().Get("all") == "true"
		ds, err := st.ListProvisionalDecisions(r.Context(), all)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		if all {
			writeJSON(w, http.StatusOK, view.ProvisionalDecisionsAllResponse{ProvisionalDecisions: view.FromProvisionalDecisionsAll(ds)})
			return
		}
		writeJSON(w, http.StatusOK, view.ProvisionalDecisionsResponse{ProvisionalDecisions: view.FromProvisionalDecisions(ds)})
	}
}
