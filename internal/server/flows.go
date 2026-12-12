package server

import (
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// flowReadTarget はストアの借りの間に、読み取りに要る値（ワークスペースと実行ファイルのパス）だけを取り出して借りを返す。
// 読み取りのコマンドは最大 120 秒かかり、借りを持ったまま待つと、同じワークスペースのほかの要求（ストアを開き直す・閉じる要求を含む）を待たせる
// （gh の取得を借りの外で行うのと同じ）。
func flowReadTarget(w http.ResponseWriter, r *http.Request, fleet *Fleet) (core.FlowReadTarget, bool) {
	st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
	if le != nil {
		writeError(w, le.Status, le.Code, le.Message)
		return core.FlowReadTarget{}, false
	}
	defer release()
	return st.FlowReadTarget(), true
}

// flowsListHandler は GET /api/v1/workspaces/{name}/flows（読み取りだけ）。成功の本文は view.FlowListResponse。
// 定義の読み取りは core の公開 API（ListFlows）が、渡された読み取りの口（reader。internal/cli が組み立てる）を通して行う。
// 読むだけで、ストアも委譲先の宣言も変えない。
func flowsListHandler(fleet *Fleet, reader func() core.FlowReadClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		target, ok := flowReadTarget(w, r, fleet)
		if !ok {
			return
		}
		client := reader()
		if client == nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "フローの定義を読む口が組み込まれていない")
			return
		}
		list, err := target.ListFlows(r.Context(), client)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromFlowList(list))
	}
}

// flowDetailHandler は GET /api/v1/workspaces/{name}/flows/{flow}（読み取りだけ）。成功の本文は view.FlowDetailResponse。
// その名前のフローが無ければ 404。
func flowDetailHandler(fleet *Fleet, reader func() core.FlowReadClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		target, ok := flowReadTarget(w, r, fleet)
		if !ok {
			return
		}
		client := reader()
		if client == nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "フローの定義を読む口が組み込まれていない")
			return
		}
		detail, err := target.ShowFlow(r.Context(), client, r.PathValue("flow"))
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromFlowDetail(detail))
	}
}
