import type { FlowBenchmark, FlowListItem } from "../../api/types.gen.ts";
import { formatUsd } from "../../usd.ts";
import { PURPOSE_IMPLEMENT } from "./model.ts";
import {
  BENCH_BEFORE_CHANGE_TEXT,
  BENCH_IN_PROGRESS_TEXT,
  BENCH_NONE_CELL,
  BENCH_NOT_RUN_TEXT,
  benchDurationText,
  benchPassedText,
} from "./words.ts";

// 短い成績の中身（「通過 8 / 10・52 分・11.4 USD」。値の記録が無いものは省く）。決めるのは core で、ここは出すだけ。
export function benchShortText(b: FlowBenchmark): string {
  const parts = [benchPassedText(b.passed, b.trials)];
  if (b.duration_seconds_per_trial !== null)
    parts.push(benchDurationText(b.duration_seconds_per_trial));
  if (b.cost_per_trial_usd !== null)
    parts.push(formatUsd(b.cost_per_trial_usd));
  return parts.join("・");
}

function BenchShort({ bench }: { bench: FlowBenchmark }) {
  return (
    <>
      <span data-testid="flow-bench-score">{benchShortText(bench)}</span>
      {bench.in_progress ? (
        <span data-testid="flow-bench-progress">{BENCH_IN_PROGRESS_TEXT}</span>
      ) : null}
      {bench.before_definition_change ? (
        <>
          {" "}
          <span className="hint" data-testid="flow-bench-before-change">
            {BENCH_BEFORE_CHANGE_TEXT}
          </span>
        </>
      ) : null}
    </>
  );
}

// 系統樹のノードの 1 行。タスクを実装するフローでなければ何も出さない。
export function TreeBench({ flow }: { flow: FlowListItem }) {
  if (flow.purpose !== PURPOSE_IMPLEMENT) return null;
  return (
    <span className="flow-tline" data-testid="flow-tree-bench">
      {flow.benchmark === null ? (
        BENCH_NOT_RUN_TEXT
      ) : (
        <BenchShort bench={flow.benchmark} />
      )}
    </span>
  );
}

// 一覧の列の中身。成績が無い・タスクを実装するフローでないときは「—」。
export function ListBench({ flow }: { flow: FlowListItem }) {
  if (flow.purpose !== PURPOSE_IMPLEMENT || flow.benchmark === null)
    return <>{BENCH_NONE_CELL}</>;
  return <BenchShort bench={flow.benchmark} />;
}
