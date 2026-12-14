package server

import (
	"fmt"
	"net/http"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// flowMetricsHandler は GET /api/v1/workspaces/{name}/flow-metrics（読み取りだけ）。
// 成功の本文は view.FlowMetricsResponse（`flywheel metrics flows --json` と同じ形）。
// 問い合わせは since・until（YYYY-MM-DD。ローカルの日付）・repo（繰り返し可）・flow（繰り返し可）だけで、ほかのキーは読まない。
// 集計の時刻はサーバーの時計の値で、問い合わせでは指定できない。ストアを書かず、判断点も claude も起動しない
// （docs/features/flow-metrics.md の「4-1. 実績の API」）。
func flowMetricsHandler(fleet *Fleet, now func() time.Time) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, r *http.Request, st *core.Store) {
		opt, msg := parseFlowMetricsQuery(r)
		if msg != "" {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, msg)
			return
		}
		res, err := st.FlowMetrics(r.Context(), opt, now())
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromFlowMetrics(res))
	})
}

// parseFlowMetricsQuery は問い合わせを集計の絞り込みへ読む。誤りがあれば、その理由（空でない文）を返す。
// repo・flow の空の値は「絞り込みなし」と読み違えないよう誤りにする。
func parseFlowMetricsQuery(r *http.Request) (core.FlowMetricsOptions, string) {
	q := r.URL.Query()
	var opt core.FlowMetricsOptions
	for _, f := range []struct {
		name string
		dst  **time.Time
	}{{"since", &opt.Since}, {"until", &opt.Until}} {
		if !q.Has(f.name) {
			continue
		}
		v := q.Get(f.name)
		d, err := time.ParseInLocation(core.MetricsDateLayout, v, time.Local)
		if err != nil {
			return opt, fmt.Sprintf("%s は YYYY-MM-DD の日付で指定してください: %q", f.name, v)
		}
		*f.dst = &d
	}
	if opt.Since != nil && opt.Until != nil && opt.Since.After(*opt.Until) {
		return opt, fmt.Sprintf("since は until 以前の日付を指定してください: %q は %q より後です", q.Get("since"), q.Get("until"))
	}
	for _, f := range []struct {
		name string
		dst  *[]string
	}{{"repo", &opt.Repos}, {"flow", &opt.Flows}} {
		for _, v := range q[f.name] {
			if v == "" {
				return opt, fmt.Sprintf("%s の値が空です", f.name)
			}
			*f.dst = append(*f.dst, v)
		}
	}
	return opt, ""
}
