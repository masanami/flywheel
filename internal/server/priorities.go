package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// prioritiesHandler は GET …/priorities（ポジションのファイルの優先度の節。書く口は無い）。成功の本文は view.PrioritiesResponse。
// 節の見つけ方は core（ReadPriorities）が決める。ファイルを読めない・節が無いときも 200 で、state で伝える。
func prioritiesHandler(fleet *Fleet) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, _ *http.Request, st *core.Store) {
		p, err := st.ReadPriorities()
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromPriorities(p))
	})
}
