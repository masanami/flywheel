package core

// このファイルは、フローの短い成績（系統樹のノードと一覧の列。docs/features/flow-screen/flow-screen.md「短い成績」）を決める。
// ストアを読むだけで書かない。材料は、そのフローを回したベンチマークの実行のうち、題材の組が「デフォルト」でいちばん新しく作ったもの
// 1 つの、そのフローの成績の行。組の違う成績は混ぜない。

import "context"

// benchmarkDefaultSetName は短い成績の材料にする題材の組の名前。
const benchmarkDefaultSetName = "default"

// flowPurposeImplement は flow list の purpose のうち、タスクを実装するフロー（ベンチマークで回せるもの）の値。
const flowPurposeImplement = "implement"

// FlowBenchmarkSummary は短い成績。
type FlowBenchmarkSummary struct {
	// RunID は元のベンチマークの実行の識別（BM-<n>）。
	RunID string
	// Passed・Trials は通過した試行の数と、数える試行の数。
	Passed int
	Trials int
	// CostPerTrial（USD）・DurationSecondsPerTrial（秒）は 1 試行あたり。値の記録の無い試行があるときは nil。
	CostPerTrial            *float64
	DurationSecondsPerTrial *float64
	// InProgress は元の実行がまだ終わっていないこと。
	InProgress bool
	// BeforeDefinitionChange は、元の行の定義のハッシュが、いまのそのフローの定義のハッシュと違うこと。
	BeforeDefinitionChange bool
}

// FlowBenchmarkSummaries は、currentHashes（フローの内部の名前 → いまの定義のハッシュ）に載るフローごとの短い成績を返す。
// デフォルトの組で回したことの無いフローは結果に入れない。ストアを書かない。
func (s *Store) FlowBenchmarkSummaries(ctx context.Context, currentHashes map[string]string) (map[string]FlowBenchmarkSummary, error) {
	res, err := s.BenchmarkResults(ctx, BenchmarkResultsOptions{SetName: benchmarkDefaultSetName})
	if err != nil {
		return nil, err
	}
	// 実行の識別は作った順に増える。組の版が違う表をまたぐので、行の識別の番号が最大のものを選ぶ。
	newest := map[string]BenchmarkFlowResult{}
	newestN := map[string]int64{}
	for _, t := range res.Tables {
		for _, row := range t.Rows {
			n, ok := parseBenchmarkRunID(row.RunID)
			if !ok {
				continue
			}
			if n > newestN[row.Flow] {
				newest[row.Flow], newestN[row.Flow] = row, n
			}
		}
	}
	out := map[string]FlowBenchmarkSummary{}
	for flow, current := range currentHashes {
		row, ok := newest[flow]
		if !ok {
			continue
		}
		out[flow] = FlowBenchmarkSummary{
			RunID: row.RunID, Passed: row.Passed, Trials: row.Trials,
			CostPerTrial: row.Cost.Mean, DurationSecondsPerTrial: row.DurationSeconds.Mean,
			InProgress: !row.RunFinished,
			// いまの定義のハッシュを読めないとき（空）は、変わったとは言えないので印を付けない。
			BeforeDefinitionChange: current != "" && row.DefinitionSHA256 != current,
		}
	}
	return out, nil
}

// AttachFlowBenchmarks は一覧の各行の Benchmark に短い成績を入れる（無ければ nil のまま）。
// タスクを実装するフロー（purpose が implement）の行だけが対象で、いまの定義のハッシュは flow list の sha256（flow check の定義のハッシュと同じ値）。
func (s *Store) AttachFlowBenchmarks(ctx context.Context, list *FlowList) error {
	byName := map[string]FlowListEntry{}
	for _, r := range list.Flows {
		byName[r.Entry.Name] = r.Entry
	}
	hashes := map[string]string{}
	for _, r := range list.Flows {
		if r.Entry.Purpose != nil && *r.Entry.Purpose == flowPurposeImplement {
			// 試行に残るのは、その名前で始めるときに実際に動いた定義（主の AI に合わせて読み替えた組み込みなど）のハッシュなので、
			// flow list の runs_as が指す行のハッシュと比べる（字面の名前の行は読み替えない）。
			hash := r.Entry.SHA256
			if run, ok := byName[r.Entry.RunsAs]; ok && r.Entry.RunsAs != "" {
				hash = run.SHA256
			}
			hashes[r.Entry.Name] = hash
		}
	}
	if len(hashes) == 0 {
		return nil
	}
	sums, err := s.FlowBenchmarkSummaries(ctx, hashes)
	if err != nil {
		return err
	}
	for i := range list.Flows {
		name := list.Flows[i].Entry.Name
		if _, ok := hashes[name]; !ok {
			continue
		}
		if sum, ok := sums[name]; ok {
			list.Flows[i].Benchmark = &sum
		}
	}
	return nil
}
