package server

import (
	"github.com/masanami/flywheel/internal/core"
	"net/http"
)

func issueCloseHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		var status *core.IssueLifecycle
		err := readForCards(r.Context(), fleet, r.PathValue("name"), func(st *core.Store) error {
			src, _ := newGitHubIssueSource()
			writer, _ := src.(core.IssueWriter)
			var err error
			status, err = st.RetryIssueClose(r.Context(), writer, r.PathValue("id"))
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	}
}
