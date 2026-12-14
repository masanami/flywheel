package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは、ベンチマークを読むだけの API を持つ（S4。始める・止める・再開は持たない）。
// どれもストアを書かない。ストアの借りは読み取りの間だけ（withStore）で、題材の組の一覧は、ワークスペースの確認のためだけに借りる。

// benchmarkSetsHandler は GET /api/v1/workspaces/{name}/benchmark/sets。成功の本文は view.BenchmarkSetListResponse
// （組ごとに名前・版・題材の数・回数。名前の昇順）。
func benchmarkSetsHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		// 借りは確認のためだけで、応答の前に返す。
		if _, err := readBenchmark(r, fleet, func(*core.Store) (struct{}, error) { return struct{}{}, nil }); err != nil {
			writeBenchmarkError(w, err)
			return
		}
		sets, err := core.ListBuiltinBenchmarkSets()
		if err != nil {
			writeBenchmarkError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromBenchmarkSets(sets))
	}
}

// benchmarkRunsHandler は GET /api/v1/workspaces/{name}/benchmark/runs。成功の本文は view.BenchmarkStatusResponse
// （`flywheel benchmark status --json` と同じ値。作った順）。
func benchmarkRunsHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		res, err := readBenchmark(r, fleet, func(st *core.Store) (view.BenchmarkStatusResponse, error) {
			res := view.BenchmarkStatusResponse{Runs: []view.BenchmarkRunStatus{}}
			runs, err := st.ListBenchmarkRuns(r.Context())
			if err != nil {
				return res, err
			}
			for _, run := range runs {
				full, err := st.GetBenchmarkRun(r.Context(), run.ID)
				if err != nil {
					return res, err
				}
				res.Runs = append(res.Runs, view.FromBenchmarkRun(full, time.Now()))
			}
			return res, nil
		})
		if err != nil {
			writeBenchmarkError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// writeBenchmarkError は借りられなかった誤り（LookupError）をその状態で、それ以外を core の誤りとして返す。
func writeBenchmarkError(w http.ResponseWriter, err error) {
	var le *LookupError
	if errors.As(err, &le) {
		writeError(w, le.Status, le.Code, le.Message)
		return
	}
	writeCoreError(w, err)
}

// readBenchmark はストアの借りの間に fn で読み、借りを返してから値を返す（応答の送信の間は借りを持たない）。
func readBenchmark[T any](r *http.Request, fleet *Fleet, fn func(st *core.Store) (T, error)) (T, error) {
	var zero T
	st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
	if le != nil {
		return zero, le
	}
	defer release()
	return fn(st)
}

// benchmarkResultsHandler は GET /api/v1/workspaces/{name}/benchmark/results?set=&run=&flow=。成功の本文は
// view.BenchmarkResultsResponse（`flywheel benchmark results --json` と同じ値）。set は題材の組の名前、run はベンチマークの
// 実行の識別（BM-<n>。指定すると題材ごとの結果も返す）、flow はフローの内部の名前（そのフローの行だけ。絞るのは core）。
// 指定した run が無ければ 404。set は default か full だけ。
func benchmarkResultsHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		q := r.URL.Query()
		opt := core.BenchmarkResultsOptions{SetName: q.Get("set"), RunID: q.Get("run"), Flow: q.Get("flow")}
		if q.Has("set") && opt.SetName != "default" && opt.SetName != "full" {
			writeError(w, http.StatusBadRequest, CodeUsageError, "set は default か full を指定してください")
			return
		}
		if q.Has("run") && opt.RunID == "" {
			writeError(w, http.StatusNotFound, CodeNotFound, `ベンチマークの実行 "" はありません`)
			return
		}
		res, err := readBenchmark(r, fleet, func(st *core.Store) (view.BenchmarkResultsResponse, error) {
			rs, err := st.BenchmarkResults(r.Context(), opt)
			if err != nil {
				return view.BenchmarkResultsResponse{}, err
			}
			return view.FromBenchmarkResults(rs), nil
		})
		if err != nil {
			writeBenchmarkError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}
