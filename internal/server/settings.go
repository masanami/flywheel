package server

import (
	"errors"
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// settingsHandler は GET …/settings（いま効いている設定。成功の本文は view.SettingsResponse）と
// POST …/settings（agent.json の 4 欄の書き換え。本文は view.SettingsUpdateRequest、成功の本文は
// view.SettingsUpdateResponse）。読み書きの規則は core（ReadSettings・UpdateSettings。後者は
// `flywheel settings set` と同じ口で、経路 ui・本人確認なし）が持ち、サーバは許可した欄だけの型へ写す。
// 宣言を読めないときの文は、宣言の中身（URL の認証の部分など）を含まない core の文をそのまま返す。
func settingsHandler(fleet *Fleet, git func() core.WorkspaceGit) http.HandlerFunc {
	read := withStore(fleet, func(w http.ResponseWriter, _ *http.Request, st *core.Store) {
		s, err := st.ReadSettings()
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromSettings(s))
	})
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			read(w, r)
			return
		}
		var body view.SettingsUpdateRequest
		if !decodeScreenBody(w, r, &body) {
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", core.SettingsAttestationTarget)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		var autonomy *core.AutonomyMode
		if body.Autonomy != nil {
			m := core.AutonomyMode(*body.Autonomy)
			autonomy = &m
		}
		res, err := st.UpdateSettings(r.Context(), git(), core.SettingsUpdate{
			Autonomy:        autonomy,
			AutoCycle:       body.AutoCycle,
			CycleBudgetUSD:  body.CycleBudgetUSD,
			MaxRunBudgetUSD: body.MaxRunBudgetUSD,
			ExpectedVersion: body.ExpectedVersion,
		}, att)
		if errors.Is(err, core.ErrConflict) {
			writeError(w, http.StatusConflict, CodeConflict, "ほかの経路で設定が先に変わっている。読み直して、最新の内容で操作し直してください")
			return
		}
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromSettingsUpdate(*res))
	}
}
