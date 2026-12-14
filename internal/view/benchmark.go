package view

import (
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは `flywheel benchmark start`・`status`・`stop`・`resume` の JSON の形を持つ。

// BenchmarkStartResponse は `benchmark start` の応答。Trials は回す試行の数（フロー × 題材 × 回数）。
type BenchmarkStartResponse struct {
	BudgetUSD float64  `json:"budget_usd"`
	Cases     int      `json:"cases"`
	Flows     []string `json:"flows"`
	ID        string   `json:"id"`
	Repeats   int      `json:"repeats"`
	Set       string   `json:"set"`
	Trials    int      `json:"trials"`
}

// BenchmarkStatusResponse は `benchmark status` の応答。Runs は作った順。
type BenchmarkStatusResponse struct {
	Runs []BenchmarkRunStatus `json:"runs"`
}

// BenchmarkRunStatus はベンチマークの実行 1 つの進み具合。Current はいま回している試行（無ければ null）。
type BenchmarkRunStatus struct {
	BudgetUSD  float64                 `json:"budget_usd"`
	Current    *BenchmarkCurrentTrial  `json:"current"`
	Flows      []BenchmarkFlowProgress `json:"flows"`
	ID         string                  `json:"id"`
	Set        string                  `json:"set"`
	SetVersion string                  `json:"set_version"`
	SpentUSD   float64                 `json:"spent_usd"`
	State      string                  `json:"state"`
	StopReason *string                 `json:"stop_reason"`
	// WaitReason は「サイクル待ち」で待っている理由（cycle_running＝開発のサイクルが動いている）。待っていなければ null。
	WaitReason *string `json:"wait_reason"`
}

// BenchmarkWaitCycleRunning は、開発のサイクルが動いているので待っていることを表す wait_reason の値。
const BenchmarkWaitCycleRunning = "cycle_running"

// BenchmarkCurrentTrial はいま回している題材と、始めてからの経過。
type BenchmarkCurrentTrial struct {
	Case           string `json:"case"`
	ElapsedSeconds int64  `json:"elapsed_seconds"`
	Flow           string `json:"flow"`
	Repeat         int    `json:"repeat"`
}

// BenchmarkFlowProgress はフローごとの終わった試行の数と全部の数。
type BenchmarkFlowProgress struct {
	Finished int    `json:"finished"`
	Flow     string `json:"flow"`
	Total    int    `json:"total"`
}

// FromBenchmarkRun は試行を読んだ実行の、now の時点の進み具合を作る。
func FromBenchmarkRun(r *core.BenchmarkRun, now time.Time) BenchmarkRunStatus {
	out := BenchmarkRunStatus{
		BudgetUSD: r.BudgetUSD, Flows: []BenchmarkFlowProgress{}, ID: r.ID, Set: r.SetName, SetVersion: r.SetVersion,
		SpentUSD: r.SpentUSD, State: string(r.State),
	}
	if r.StopReason != "" {
		v := string(r.StopReason)
		out.StopReason = &v
	}
	if r.State == core.BenchmarkStateWaitingCycle {
		v := BenchmarkWaitCycleRunning
		out.WaitReason = &v
	}
	for _, p := range r.FlowProgress() {
		out.Flows = append(out.Flows, BenchmarkFlowProgress{Finished: p.Finished, Flow: p.Flow, Total: p.Total})
	}
	if t := r.CurrentTrial(); t != nil {
		out.Current = &BenchmarkCurrentTrial{Case: t.CaseID, ElapsedSeconds: max(int64(now.Sub(*t.StartedAt)/time.Second), 0), Flow: t.Flow, Repeat: t.Repeat}
	}
	return out
}

// BenchmarkSetListResponse は題材の組の一覧の API の応答。名前の昇順。
type BenchmarkSetListResponse struct {
	Sets []BenchmarkSetInfo `json:"sets"`
}

// BenchmarkSetInfo は題材の組 1 つ。Cases は題材の数、Repeats は 1 つの題材を 1 つのフローで回す回数。
type BenchmarkSetInfo struct {
	Cases   int    `json:"cases"`
	Name    string `json:"name"`
	Repeats int    `json:"repeats"`
	Version string `json:"version"`
}

// FromBenchmarkSets は core の題材の組の概要を API の形にする。
func FromBenchmarkSets(sets []core.BenchmarkSetSummary) BenchmarkSetListResponse {
	out := BenchmarkSetListResponse{Sets: make([]BenchmarkSetInfo, 0, len(sets))}
	for _, s := range sets {
		out.Sets = append(out.Sets, BenchmarkSetInfo{Cases: s.Cases, Name: s.Name, Repeats: s.Repeats, Version: s.Version})
	}
	return out
}
