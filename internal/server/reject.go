package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// rejectHandler は POST …/challenges/{id}/reject（docs/features/m4-ui-server.md §IF / API「書き込みの API」）。
// 計画の承認待ちなら計画の却下、完了確認待ちなら完了の差し戻しを、経路 ui・本人確認 none で理由つきで記録する。
// 本文は view.RejectRequest、成功の本文は view.RejectResponse。対象の状態・版の照合・理由の検査・経路の範囲は core が決める。
// 成立した後に、ターミナルの差し戻しと同じ決まりでサイクルを始める（きっかけは reject）。
func rejectHandler(fleet *Fleet, launch CycleStarter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		// version の省略（0）は、どの課題の版とも一致しないので、conflict ではなく本文の誤りとして断る。
		var req view.RejectRequest
		if !decodeScreenBody(w, r, &req) {
			return
		}
		if req.Version <= 0 {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"version": <整数>, "reason": <文字列>} だけを受け付ける`)
			return
		}
		ctx := r.Context()
		id := r.PathValue("id")
		var (
			c    *core.Challenge
			ap   *core.Approval
			cyc  cycleDecision
			path string
			np   noticeProbe
			kind core.ApprovalKind
		)
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			// 対象の状態が承認待ちでなければ、版の違いより先に invalid_transition で断る（承認の口と同じ順）。
			preview, err := st.PrepareRejection(ctx, id, req.Reason)
			if err != nil {
				return err
			}
			att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", preview.ChallengeID)
			if err != nil {
				return err
			}
			kind = preview.Kind
			c, ap, err = st.ExecuteApproval(ctx, core.ApprovalRequest{
				ChallengeID:     preview.ChallengeID,
				ExpectedVersion: req.Version,
				Decision:        core.ApprovalDecisionRejected,
				Reason:          &req.Reason,
				Agent:           agentDeclOrNil(st),
			}, att)
			if err != nil {
				return err
			}
			// 差し戻しが成立した後にだけ、CLI と同じ決まりでサイクルを始める。
			cyc, path = decideCycleStart(ctx, st, core.CycleTriggerReject, id, false), st.Workspace()
			np = probeNotice(ctx, st, id, core.CycleTriggerReject, false)
			return nil
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		// 子の起動と合図の待ちは、ワークスペースの借りを返した後に行う。
		started := startDecidedCycle(path, core.CycleTriggerReject, cyc, launch)
		op := noticePlanReject
		if kind == core.ApprovalKindCompletion {
			op = noticeCompletionReject
		}
		running := append([]string{}, ap.RunningReleases...)
		writeJSON(w, http.StatusOK, view.RejectResponse{
			Notice:            buildNotice(noticeInput{op: op, probe: np, cycle: started, runningReleases: running}),
			Approval:          view.FromApproval(*ap),
			Challenge:         view.FromChallenge(*c),
			Cycle:             started,
			RunningReleases:   append([]string{}, ap.RunningReleases...),
			WithdrawnReleases: append([]string{}, ap.WithdrawnReleases...),
		})
	}
}
