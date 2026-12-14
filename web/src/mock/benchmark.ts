// ベンチマーク（GET …/benchmark/sets・runs・results）の偽の応答。値は架空のもの。
// 読み取りだけ。進み具合は、実行中・サイクル待ち・止めてある・中断・終わったの全部の状態を含める（画面が「終わった」を出さないことの確かめにも使う）。

import type { ApiClient } from "../api/client.ts";
import type {
  BenchmarkResultsResponse,
  BenchmarkRow,
  BenchmarkRunStatus,
  BenchmarkSetInfo,
} from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const SETS: BenchmarkSetInfo[] = [
  { cases: 3, name: "default", repeats: 2, version: "v1" },
  { cases: 12, name: "full", repeats: 3, version: "v1" },
];

const RUNS: BenchmarkRunStatus[] = [
  {
    budget_usd: 30,
    current: {
      case: "case-b",
      elapsed_seconds: 95,
      flow: "ticket",
      repeat: 2,
    },
    flows: [
      { finished: 3, flow: "ticket", total: 6 },
      { finished: 6, flow: "ticket-light", total: 6 },
    ],
    id: "BM-3",
    set: "default",
    set_version: "v1",
    spent_usd: 12.5,
    state: "running",
    stop_reason: null,
    wait_reason: null,
  },
  {
    budget_usd: 20,
    current: null,
    flows: [{ finished: 2, flow: "ticket-light", total: 6 }],
    id: "BM-4",
    set: "default",
    set_version: "v1",
    spent_usd: 20,
    state: "stopped",
    stop_reason: "budget",
    wait_reason: null,
  },
  {
    budget_usd: 50,
    current: null,
    flows: [{ finished: 0, flow: "ticket", total: 36 }],
    id: "BM-5",
    set: "full",
    set_version: "v1",
    spent_usd: 0,
    state: "waiting_cycle",
    stop_reason: null,
    wait_reason: "cycle_running",
  },
  {
    budget_usd: 10,
    current: null,
    flows: [{ finished: 6, flow: "ticket", total: 6 }],
    id: "BM-2",
    set: "default",
    set_version: "v1",
    spent_usd: 9.1,
    state: "finished",
    stop_reason: null,
    wait_reason: null,
  },
];

const mean = (m: number | null, missing = 0) => ({
  mean: m,
  missing_trials: missing,
  range: null,
});

const ROWS: Record<string, BenchmarkRow[]> = {
  "default/v1": [
    {
      benchmark_run_id: "BM-2",
      cost_usd: {
        mean: 1.5,
        missing_trials: 0,
        range: { high: 2, low: 1 },
      },
      cost_usd_per_passed: 1.8,
      definition_sha256: "0123456789abcdef0123",
      definition_source: "builtin",
      duration_seconds: mean(300),
      duration_seconds_per_passed: 360,
      efforts: { default: ["high"] },
      flow: "ticket",
      limit_rework_count: mean(1.5),
      models: { default: ["model-x"] },
      passed: 5,
      passed_range: { high: 6, low: 4 },
      run_date: "2026-12-10",
      run_finished: true,
      trials: 6,
    },
    {
      benchmark_run_id: "BM-3",
      cost_usd: mean(0.9, 1),
      cost_usd_per_passed: null,
      definition_sha256: "fedcba9876543210fedc",
      definition_source: "workspace",
      duration_seconds: mean(200),
      duration_seconds_per_passed: null,
      efforts: { default: ["low"] },
      flow: "old-flow",
      limit_rework_count: mean(0),
      models: { default: ["model-y"] },
      passed: 0,
      passed_range: null,
      run_date: "2026-12-12",
      run_finished: false,
      trials: 1,
    },
  ],
  "default/v0": [
    {
      benchmark_run_id: "BM-1",
      cost_usd: mean(2),
      cost_usd_per_passed: 2.5,
      definition_sha256: "aaaaaaaaaaaaaaaaaaaa",
      definition_source: "builtin",
      duration_seconds: mean(500),
      duration_seconds_per_passed: 600,
      efforts: { default: ["high"] },
      flow: "ticket-light",
      limit_rework_count: mean(2),
      models: { default: ["model-x"] },
      passed: 4,
      passed_range: null,
      run_date: "2026-12-01",
      run_finished: true,
      trials: 5,
    },
  ],
};

const CASES: BenchmarkResultsResponse["cases"] = [
  {
    case_id: "case-a",
    repeat: 1,
    trials: [
      {
        cost_usd: 1.2,
        duration_seconds: 240,
        flow: "ticket",
        limit_rework_count: 1,
        reason: null,
        result: "passed",
      },
      {
        cost_usd: null,
        duration_seconds: null,
        flow: "ticket-light",
        limit_rework_count: null,
        reason: "フローが失敗で止まった",
        result: "failed",
      },
    ],
  },
];

export function benchmarkMock(
  ctx: MockContext,
): Pick<ApiClient, "benchmarkSets" | "benchmarkRuns" | "benchmarkResults"> {
  return {
    async benchmarkSets(name) {
      await ctx.wait();
      ctx.wsOf(name);
      return structuredClone({ sets: SETS });
    },
    async benchmarkRuns(name) {
      await ctx.wait();
      ctx.wsOf(name);
      return structuredClone({ runs: RUNS });
    },
    async benchmarkResults(name, q) {
      await ctx.wait();
      ctx.wsOf(name);
      const tables = Object.entries(ROWS)
        .map(([key, rows]) => {
          const [set_name = "", set_version = ""] = key.split("/");
          return {
            rows: rows.filter(
              (r) => q?.flow === undefined || r.flow === q.flow,
            ),
            set_name,
            set_version,
          };
        })
        .filter(
          (t) =>
            t.rows.length > 0 && (q?.set === undefined || t.set_name === q.set),
        );
      return structuredClone({
        cases: q?.run === undefined ? [] : CASES,
        note: "フローの記録に入らない費用（標準のフローの Codex のレビューなど）は含まない",
        tables,
      });
    },
  };
}
