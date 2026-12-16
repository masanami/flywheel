import type { ReactNode } from "react";
import type { FlowMetricsResponse, FlowVersion } from "../../api/types.gen.ts";
import { formatSeconds } from "../../task/TaskDetail.tsx";
import { formatUsd } from "../../usd.ts";
import {
  METRICS_FLOW_HEAD,
  METRICS_SOURCE_LABELS,
  METRICS_VERSION_UNKNOWN_TEXT,
  METRICS_YAML_ONLY_NOTE,
  NO_VALUE_TEXT,
} from "./words.ts";

// 実績の表の列と値の書き方。上の「実績」のタブの表と、詳細の「実績」のタブのバージョンの表が共有する（仕様 flow-metrics.md の 4-2）。

type Definitions = FlowMetricsResponse["definitions"];

interface Column {
  key: string;
  head: string;
  // 見出しの title に使う definitions の識別子（無ければ title を付けない）。
  definition?: string;
  cell: (v: FlowVersion) => string;
}

const orDash = (n: number | null, f: (n: number) => string): string =>
  n === null ? NO_VALUE_TEXT : f(n);
const seconds = (n: number | null): string => orDash(n, formatSeconds);
const count = (n: number | null): string => orDash(n, (x) => x.toFixed(2));
// 作業・待ちは、合計をタスクの件数で割った平均。件数が 0 なら値を出さない。
const perTask = (total: number, v: FlowVersion): string =>
  v.task_count === 0 ? NO_VALUE_TEXT : formatSeconds(total / v.task_count);

export const sourceText = (source: string[]): string =>
  source.length === 0
    ? NO_VALUE_TEXT
    : source.map((s) => METRICS_SOURCE_LABELS[s] ?? s).join("・");

export function versionHashText(v: FlowVersion): string {
  if (v.hash_kind === "unknown" || v.content_sha256 === null)
    return METRICS_VERSION_UNKNOWN_TEXT;
  const head = v.content_sha256.slice(0, 12);
  return v.hash_kind === "yaml_only" ? `${head}*` : head;
}

// 「フロー」を除いた 17 列。
export const METRICS_COLUMNS: Column[] = [
  { key: "source", head: "出どころ", cell: (v) => sourceText(v.source) },
  { key: "version", head: "バージョン", cell: versionHashText },
  { key: "first-seen", head: "最初に見た日", cell: (v) => v.first_seen_at },
  { key: "tasks", head: "タスク", cell: (v) => String(v.task_count) },
  {
    key: "cost",
    head: "費用",
    definition: "cost",
    cell: (v) =>
      orDash(v.metrics.cost.mean, (n) => formatUsd(n, { dollar: true })),
  },
  {
    key: "duration",
    head: "時間",
    definition: "duration_total",
    cell: (v) => seconds(v.metrics.duration_total.mean),
  },
  {
    key: "human-wait",
    head: "人の待ち",
    definition: "human_wait",
    cell: (v) => seconds(v.metrics.human_wait.mean),
  },
  {
    key: "human-stops",
    head: "人が止めた回数",
    definition: "human_stops",
    cell: (v) => count(v.metrics.human_stops.mean),
  },
  {
    key: "completion-rejections",
    head: "完了の差し戻し",
    definition: "completion_rejections",
    cell: (v) => count(v.metrics.completion_rejections.mean),
  },
  {
    key: "rework",
    head: "手戻り",
    definition: "rework_count",
    cell: (v) => count(v.metrics.rework_count.mean),
  },
  {
    key: "residual-findings",
    head: "残った指摘",
    definition: "residual_findings",
    cell: (v) => count(v.metrics.residual_findings.mean),
  },
  {
    key: "redelegations",
    head: "委譲のやり直し",
    definition: "redelegations",
    cell: (v) => count(v.metrics.redelegations.mean),
  },
  {
    key: "work",
    head: "作業",
    definition: "duration_by_step",
    cell: (v) => perTask(v.metrics.duration_by_step.work, v),
  },
  {
    key: "wait",
    head: "待ち",
    definition: "duration_by_step",
    cell: (v) => perTask(v.metrics.duration_by_step.wait, v),
  },
  {
    key: "succeeded",
    head: "成功",
    definition: "outcomes",
    cell: (v) => String(v.metrics.outcomes.succeeded),
  },
  {
    key: "failed",
    head: "失敗",
    definition: "outcomes",
    cell: (v) => String(v.metrics.outcomes.failed),
  },
  {
    key: "cancelled",
    head: "取り消し",
    definition: "outcomes",
    cell: (v) => String(v.metrics.outcomes.cancelled),
  },
];

// バージョンの表。flowCell を渡すと、先頭に「フロー」の列を足す（上の「実績」のタブ）。
export function MetricsVersionsTable({
  versions,
  definitions,
  flowCell,
  testId,
}: {
  versions: FlowVersion[];
  definitions: Definitions;
  flowCell?: (v: FlowVersion) => ReactNode;
  testId: string;
}) {
  return (
    <>
      <table className="flow-table" data-testid={testId}>
        <thead>
          <tr>
            {flowCell ? <th>{METRICS_FLOW_HEAD}</th> : null}
            {METRICS_COLUMNS.map((c) => (
              <th
                key={c.key}
                data-col={c.key}
                title={
                  c.definition
                    ? definitions[c.definition]?.numerator
                    : undefined
                }
              >
                {c.head}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {versions.map((v, i) => (
            <tr
              // biome-ignore lint/suspicious/noArrayIndexKey: 同じ版が重なっても順序のまま出す
              key={i}
              data-testid="flow-metrics-row"
              data-flow={v.flow}
            >
              {flowCell ? <td data-col="flow">{flowCell(v)}</td> : null}
              {METRICS_COLUMNS.map((c) => (
                <td key={c.key} data-col={c.key}>
                  {c.cell(v)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      {versions.some((v) => v.hash_kind === "yaml_only") ? (
        <p className="screen-note" data-testid="flow-metrics-yaml-note">
          {METRICS_YAML_ONLY_NOTE}
        </p>
      ) : null}
    </>
  );
}
