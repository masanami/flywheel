package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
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
		// challenge_id の指定があれば、課題の状態に関わらずその課題の分だけを返す（形の不正な ID は 404。決定 22）。
		var ds []core.ProvisionalDecision
		var err error
		if r.URL.Query().Has("challenge_id") {
			ds, err = st.ListProvisionalDecisionsForChallenge(r.Context(), r.URL.Query().Get("challenge_id"), all)
		} else {
			ds, err = st.ListProvisionalDecisions(r.Context(), all)
		}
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

// provisionalConfirmHandler は POST …/provisional-decisions/confirm（§13）。課題 1 件の、見せた未確認の見てほしいものをまとめて認める。
// 経路 ui・方式 none で記録する。本文は view.ProvisionalConfirmRequest。見せた組が書き込みの時点の組と違えば conflict で、1 件も変えない。
func provisionalConfirmHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		var req view.ProvisionalConfirmRequest
		if !decodeScreenBodyLimit(w, r, &req, maxApproveBody) {
			return
		}
		if req.ChallengeID == "" {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"challenge_id": <課題の ID>, "provisional_ids": [<仮決めの ID>, …]} だけを受け付ける`)
			return
		}
		ctx := r.Context()
		var ds []core.ProvisionalDecision
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", req.ChallengeID)
			if err != nil {
				return err
			}
			ds, err = st.ConfirmChallengeProvisionalDecisions(ctx, req.ChallengeID, req.ProvisionalIDs, att)
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.ProvisionalConfirmResponse{ProvisionalDecisions: view.FromProvisionalDecisionsAll(ds)})
	}
}

// provisionalCorrectHandler は POST …/provisional-decisions/{id}/correct（§13）。未確認の仮決め 1 件を直す（既存の直す操作をそのまま使う）。
// 経路 ui・方式 none。本文は view.ProvisionalCorrectRequest（text は空・空白だけなら断る）。応答は直した後の要素。
func provisionalCorrectHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		var req view.ProvisionalCorrectRequest
		if !decodeScreenBodyLimit(w, r, &req, maxApproveBody) {
			return
		}
		ctx := r.Context()
		id := r.PathValue("id")
		var d *core.ProvisionalDecision
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			// 直せない状態（確かめ済み・対応待ち・作業している実行がある・空の文）は、本人確認の前に同じ誤りで断る。
			cur, effect, err := st.PrepareProvisionalCorrect(ctx, id, req.Text)
			if err != nil {
				return err
			}
			att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", cur.ID)
			if err != nil {
				return err
			}
			d, err = st.CorrectProvisionalDecisionExpecting(ctx, cur.ID, req.Text, effect, att)
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.ProvisionalDecisionResponse{ProvisionalDecision: view.FromProvisionalDecisionWithStatus(*d)})
	}
}
