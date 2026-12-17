package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// passHandler は POST …/challenges/{id}/pass（docs/features/m4-ui-server.md §IF / API「書き込みの API」）。提案の見送りを、経路 ui・
// 本人確認 none で記録する。本文は view.PassRequest、成功の本文は view.PassResponse。対象の状態と出どころ・版の照合・経路の範囲は
// core が決める。進める仕事が増えないので、サイクルは始めない。
func passHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		// version の省略（0）は、どの課題の版とも一致しないので、conflict ではなく本文の誤りとして断る。
		var req view.PassRequest
		if !decodeScreenBody(w, r, &req) {
			return
		}
		if req.Version <= 0 {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"version": <整数>, "reason": <文字列。省略可>} だけを受け付ける`)
			return
		}
		ctx := r.Context()
		id := r.PathValue("id")
		var (
			c  *core.Challenge
			ap *core.Approval
			np noticeProbe
		)
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			// 対象の状態が違えば、版の違いより先に invalid_transition で断る（承認の口と同じ順）。
			preview, err := st.PreparePass(ctx, id)
			if err != nil {
				return err
			}
			att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", preview.ChallengeID)
			if err != nil {
				return err
			}
			c, ap, err = st.ExecutePass(ctx, core.PassRequest{ChallengeID: preview.ChallengeID, ExpectedVersion: req.Version, Reason: req.Reason}, att)
			if err != nil {
				return err
			}
			np = probeNotice(ctx, st, id, "", false)
			return nil
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.PassResponse{
			Approval: view.FromApproval(*ap), Challenge: view.FromChallenge(*c),
			Notice: buildNotice(noticeInput{op: noticeProposalPass, probe: np}),
		})
	}
}
