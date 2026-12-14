package server

import (
	"io"
	"net/http"
	"strings"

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

// attachFlowBenchmarks は一覧の各行に、core が決めた短い成績を付ける（ストアを読むだけ）。
func attachFlowBenchmarks(w http.ResponseWriter, r *http.Request, fleet *Fleet, list *core.FlowList) bool {
	st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
	if le != nil {
		writeError(w, le.Status, le.Code, le.Message)
		return false
	}
	defer release()
	if err := st.AttachFlowBenchmarks(r.Context(), list); err != nil {
		writeCoreError(w, err)
		return false
	}
	return true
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
		// 短い成績はストアを読むので、読み取りのコマンドの後に、借りを取り直して付ける。
		if !attachFlowBenchmarks(w, r, fleet, list) {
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

// flowCopyHandler は POST /api/v1/workspaces/{name}/flows/{flow}/copy（フローの複製）。本文は空（`{}` か本文なし）、成功の本文は
// view.FlowCopyResponse。複製は core の公開 API（CopyFlow）が、渡された複製の口（copier。internal/cli が組み立てる）を通して行い、
// 設定の書き換えと同じ並び（本文の検査 → ストアの借り → 経路 ui・本人確認なしの確認 → core の書き込み）で呼ぶ。
// Host・Origin・CSRF の検査はルーティングの前の守り（guard・csrfGuard）が行い、通らない要求はここへ来ない。
// 元がシステムでもカスタムでも、置き場はこのワークスペースのカスタム。表示名・内部の名前は渡さず、複製の口が付ける。
// 複製で書いたフォルダーだけをコミットし（push しない）、コミットできなくても複製したファイルは残して応答の commit.outcome=failed で知らせる。
func flowCopyHandler(fleet *Fleet, copier func() core.FlowCopier, git func() core.WorkspaceGit) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		// 本文なしは `{}` と同じ。
		if r.Body == nil || r.ContentLength == 0 {
			r.Body = io.NopCloser(strings.NewReader("{}"))
		}
		var body struct{}
		if !decodeScreenBody(w, r, &body) {
			return
		}
		c := copier()
		if c == nil {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "フローを複製する口が組み込まれていない")
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", core.FlowCopyAttestationTarget)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		res, err := st.CopyFlow(r.Context(), c, git(), r.PathValue("flow"), att)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromFlowCopy(*res))
	}
}
