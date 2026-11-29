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
			src, err := newGitHubIssueSource()
			if err != nil {
				return err
			}
			writer, ok := src.(core.IssueWriter)
			if !ok {
				return core.ErrValidation
			}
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
