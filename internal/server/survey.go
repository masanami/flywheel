package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// surveyHandler は POST …/challenges/{id}/survey（完了の承認のアンケートの答え。docs/features/before-start-evaluation.md「1. アンケート」）。
// 本文は view.SurveyRequest、成功の本文は view.SurveyResponse。経路は ui で、追加の本人確認は無い。
// 値の誤りは 400（validation_failed）、課題が無ければ 404、完了確認待ちと完了のほかの状態は invalid_transition。
// 答えは課題の行・状態・版を変えないので、サイクルは始めず、知らせも付けない。
func surveyHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		var req view.SurveyRequest
		if !decodeScreenBody(w, r, &req) {
			return
		}
		var reason *core.SurveyReason
		if req.Reason != nil {
			v := core.SurveyReason(*req.Reason)
			reason = &v
		}
		var saved *core.CompletionSurvey
		err := readForCards(r.Context(), fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			saved, err = st.SaveCompletionSurvey(r.Context(), r.PathValue("id"), core.SurveyAnswer(req.Answer), reason)
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.SurveyResponse{Survey: *view.FromCompletionSurvey(saved)})
	}
}
