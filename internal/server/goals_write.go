package server

import (
	"errors"
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

type goalWriteKind int

const (
	goalWriteAdd goalWriteKind = iota
	goalWriteEdit
	goalWriteWithdraw
)

// goalsWriteHandler は目標を足す・直す・取り下げる POST（…/goals/add・…/goals/{id}/edit・…/goals/{id}/withdraw）。
// 本文は view.GoalAddRequest・GoalEditRequest・GoalWithdrawRequest、成功の本文は view.GoalResponse。
// 規則（文・期限の検査・版の照合・作業ログ）は `flywheel goal add|edit|withdraw` と同じ core の口が持ち、経路 ui・本人確認なし（方式 none）で呼ぶ。
// 版が違えば（別の経路で先に変わっていた）409 で、何も書かない。
func goalsWriteHandler(fleet *Fleet, kind goalWriteKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		var (
			add      view.GoalAddRequest
			edit     view.GoalEditRequest
			withdraw view.GoalWithdrawRequest
		)
		var body any
		switch kind {
		case goalWriteAdd:
			body = &add
		case goalWriteEdit:
			body = &edit
		default:
			body = &withdraw
		}
		if !decodeScreenBody(w, r, body) {
			return
		}
		id := r.PathValue("id")
		if kind != goalWriteAdd && (kind == goalWriteEdit && edit.ExpectedUpdatedAt == "" || kind == goalWriteWithdraw && withdraw.ExpectedUpdatedAt == "") {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "expected_updated_at が必要")
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		target := id
		if kind == goalWriteAdd {
			target = core.GoalAddAttestationTarget
		}
		var (
			g   *core.Goal
			err error
		)
		switch kind {
		case goalWriteAdd:
			in := core.GoalInput{Statement: add.Statement, DueDate: add.DueDate}
			if err = core.PrepareGoalAdd(in); err == nil {
				g, err = verifiedGoalWrite(target, func(att core.Attestation) (*core.Goal, error) { return st.AddGoal(r.Context(), in, att) })
			}
		case goalWriteEdit:
			e := core.GoalEdit{Statement: &edit.Statement, DueDate: &edit.DueDate, ExpectedUpdatedAt: edit.ExpectedUpdatedAt}
			g, err = verifiedGoalWrite(target, func(att core.Attestation) (*core.Goal, error) { return st.EditGoal(r.Context(), id, e, att) })
		default:
			g, err = verifiedGoalWrite(target, func(att core.Attestation) (*core.Goal, error) {
				return st.WithdrawGoalIf(r.Context(), id, withdraw.Reason, withdraw.ExpectedUpdatedAt, att)
			})
		}
		if err != nil {
			if errors.Is(err, core.ErrConflict) {
				writeError(w, http.StatusConflict, CodeConflict, "ほかの経路で先に変わっている。開き直して、最新の内容で操作し直してください")
				return
			}
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromGoalResponse(*g))
	}
}

func verifiedGoalWrite(target string, do func(core.Attestation) (*core.Goal, error)) (*core.Goal, error) {
	att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", target)
	if err != nil {
		return nil, err
	}
	return do(att)
}
