package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// settingsHandler は GET …/settings（いま効いている設定。表示だけで、書く口は無い）。成功の本文は view.SettingsResponse。
// 読み出しと「改修する／Issue を取り込むだけ」の対応は core（ReadSettings）が決め、サーバは許可した欄だけの型へ写す。
// 宣言を読めないときの文は、宣言の中身（URL の認証の部分など）を含まない core の文をそのまま返す。
func settingsHandler(fleet *Fleet) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, _ *http.Request, st *core.Store) {
		s, err := st.ReadSettings()
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromSettings(s))
	})
}
