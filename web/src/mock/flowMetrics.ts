// フローの実績（GET …/flow-metrics）の偽の応答。値は架空のもの。
// 偽のフローの一覧（mock/flows.ts）にあるフロー（tom-standard。複数のバージョンと yaml_only・unknown の版を持つ）と、
// 一覧に無いフロー（ticket・ticket-light。「実績」のタブの表には出ない）の両方の版を持つ。出どころが空の版・値が null の欄も含める
// （後の画面のタスクと、mock モードでの見た目の確かめに使う）。絞り込みは flow だけを効かせ、since・until・repo は応答の filters・period に写すだけ。

import type { ApiClient } from "../api/client.ts";
import type {
  FlowMetricsResponse,
  FlowStep,
  FlowVersion,
} from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const DEFINITIONS: FlowMetricsResponse["definitions"] = {
  completion_rejections: {
    denominator: "対象のタスクの件数",
    numerator: "完了の検証でタスクの単位の判定が「満たしていない」だった回数",
    period: "期間の中に最後の実行が終わったタスク",
  },
  cost: {
    denominator: "対象のタスクの件数",
    numerator:
      "タスクの全部の実行の費用の合計（USD。Codex のレビューの費用は入らない）",
    period: "期間の中に最後の実行が終わったタスク",
  },
  duration_by_step: {
    denominator: "対象のタスクの件数",
    numerator:
      "ステップの名前ごとの、終わったステップの時間の合計（秒。関門は「待ち」、ほかは「作業」）",
    period: "期間の中に最後の実行が終わったタスク",
  },
  duration_total: {
    denominator: "対象のタスクの件数",
    numerator: "最初の実行の開始から最後の実行の終了までの時間（秒）",
    period: "期間の中に最後の実行が終わったタスク",
  },
  human_stops: {
    denominator: "対象のタスクの件数",
    numerator: "タスクに結んだ人の保留の件数",
    period: "期間の中に最後の実行が終わったタスク",
  },
  human_wait: {
    denominator: "対象のタスクの件数",
    numerator:
      "タスクに結んだ人の保留が立ってから答えられるまでの時間の合計（秒）",
    period: "期間の中に最後の実行が終わったタスク",
  },
  outcomes: {
    denominator: "対象のタスクの件数",
    numerator: "最後の実行の終わり方（成功・失敗・取り消し）ごとのタスクの件数",
    period: "期間の中に最後の実行が終わったタスク",
  },
  redelegations: {
    denominator: "対象のタスクの件数",
    numerator: "タスクの実行の件数 − 1",
    period: "期間の中に最後の実行が終わったタスク",
  },
  residual_findings: {
    denominator: "指摘の数を数えられたタスクの件数",
    numerator: "最後の実行の、いちばん後の指摘の数",
    period: "期間の中に最後の実行が終わったタスク",
  },
  rework_count: {
    denominator: "対象のタスクの件数",
    numerator: "同じ名前のステップが 2 回目以降に始まった回数の合計",
    period: "期間の中に最後の実行が終わったタスク",
  },
};

const step = (p: Partial<FlowStep> & { name: string }): FlowStep => ({
  cost_total: 0,
  duration_median: null,
  duration_total: 0,
  effort: [],
  models_used: [],
  outcomes: {},
  runs: 0,
  ...p,
});

interface VersionSeed {
  flow: string;
  hash: string | null;
  kind: "content" | "yaml_only" | "unknown";
  source: string[];
  first: string;
  tasks: number;
  cost: number | null;
  seconds: number | null;
  wait: number | null;
  counts: number | null;
  work: number;
  gate: number;
  outcomes: [number, number, number];
  steps: FlowStep[];
}

const version = (s: VersionSeed): FlowVersion => {
  const n = s.tasks;
  const c = s.counts;
  const count = (total: number) => ({
    mean: c === null ? null : total / n,
    total,
  });
  return {
    content_sha256: s.hash,
    first_seen_at: s.first,
    flow: s.flow,
    hash_kind: s.kind,
    metrics: {
      completion_rejections: count(1),
      cost: {
        mean: s.cost === null ? null : s.cost / n,
        median: s.cost,
        total: s.cost === null ? 0 : s.cost,
        unknown_cost_runs: 0,
      },
      duration_by_step: {
        by_step: Object.fromEntries(
          s.steps.map((x) => [x.name, x.duration_total]),
        ),
        wait: s.gate,
        work: s.work,
      },
      duration_total: {
        mean: s.seconds === null ? null : s.seconds / n,
        median: s.seconds,
        total: s.seconds === null ? 0 : s.seconds,
      },
      human_stops: count(2),
      human_wait: {
        mean: s.wait === null ? null : s.wait / n,
        median: s.wait,
        open_holds: 0,
        total: s.wait === null ? 0 : s.wait,
      },
      outcomes: {
        cancelled: s.outcomes[2],
        failed: s.outcomes[1],
        succeeded: s.outcomes[0],
      },
      redelegations: count(0),
      residual_findings: { mean: null, total: 0, uncounted: n },
      rework_count: count(3),
    },
    mixed_version_task_count: 0,
    source: s.source,
    steps: s.steps,
    task_count: n,
  };
};

const IMPLEMENT = step({
  cost_total: 2.5,
  duration_median: 420,
  duration_total: 1260,
  effort: ["high"],
  models_used: ["claude-opus-5-5"],
  name: "implement",
  outcomes: { pass: 3 },
  runs: 3,
});
const QUALITY = step({
  cost_total: 0,
  duration_median: 95,
  duration_total: 380,
  name: "quality",
  outcomes: { fail: 1, pass: 3 },
  runs: 4,
});

// 本物の API の並び（フローの名前の昇順、同じ名前の中は最初に見た日の昇順）にそろえる。
const byApiOrder = (a: FlowVersion, b: FlowVersion): number =>
  a.flow === b.flow
    ? a.first_seen_at.localeCompare(b.first_seen_at)
    : a.flow < b.flow
      ? -1
      : 1;

const VERSIONS: FlowVersion[] = [
  version({
    flow: "ticket",
    hash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    kind: "content",
    source: ["builtin", "workspace"],
    first: "2026-11-02",
    tasks: 3,
    cost: 7.5,
    seconds: 5400,
    wait: 600,
    counts: 1,
    work: 1640,
    gate: 300,
    outcomes: [2, 1, 0],
    steps: [IMPLEMENT, QUALITY],
  }),
  version({
    flow: "ticket",
    hash: "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
    kind: "yaml_only",
    source: [],
    first: "2026-10-05",
    tasks: 2,
    cost: 4.1234,
    seconds: 59.9,
    wait: 0,
    counts: 1,
    work: 90,
    gate: 0,
    outcomes: [1, 0, 1],
    steps: [IMPLEMENT],
  }),
  version({
    flow: "ticket-light",
    hash: "aaaaaaaaaaaa1111111111111111111111111111111111111111111111111111",
    kind: "content",
    source: ["builtin"],
    first: "2026-11-20",
    tasks: 4,
    cost: 3,
    seconds: 1800,
    wait: 125,
    counts: 1,
    work: 1200,
    gate: 60,
    outcomes: [4, 0, 0],
    steps: [IMPLEMENT, QUALITY],
  }),
  version({
    flow: "ticket-light",
    hash: null,
    kind: "unknown",
    source: [],
    first: "2026-09-01",
    tasks: 1,
    cost: null,
    seconds: null,
    wait: null,
    counts: null,
    work: 0,
    gate: 0,
    outcomes: [0, 0, 1],
    steps: [],
  }),
  version({
    flow: "tom-standard",
    hash: "bbbbbbbbbbbb2222222222222222222222222222222222222222222222222222",
    kind: "content",
    source: ["workspace"],
    first: "2026-12-01",
    tasks: 2,
    cost: 5,
    seconds: 3600,
    wait: 300,
    counts: 1,
    work: 2400,
    gate: 200,
    outcomes: [2, 0, 0],
    steps: [IMPLEMENT],
  }),
  version({
    flow: "tom-standard",
    hash: "cccccccccccc3333333333333333333333333333333333333333333333333333",
    kind: "yaml_only",
    source: ["workspace"],
    first: "2026-11-10",
    tasks: 1,
    cost: 2,
    seconds: 900,
    wait: 0,
    counts: 1,
    work: 700,
    gate: 100,
    outcomes: [1, 0, 0],
    steps: [IMPLEMENT],
  }),
  version({
    flow: "tom-standard",
    hash: null,
    kind: "unknown",
    source: [],
    first: "2026-10-01",
    tasks: 1,
    cost: null,
    seconds: null,
    wait: null,
    counts: null,
    work: 0,
    gate: 0,
    outcomes: [0, 1, 0],
    steps: [],
  }),
].sort(byApiOrder);

export function flowMetricsMock(
  ctx: MockContext,
): Pick<ApiClient, "flowMetrics"> {
  return {
    async flowMetrics(name, filter): Promise<FlowMetricsResponse> {
      await ctx.wait();
      ctx.wsOf(name);
      const flows = filter?.flow ?? [];
      return structuredClone({
        definitions: DEFINITIONS,
        filters: { flows, repos: filter?.repo ?? [] },
        period: { since: filter?.since ?? null, until: filter?.until ?? null },
        versions: VERSIONS.filter(
          (v) => flows.length === 0 || flows.includes(v.flow),
        ),
      });
    },
  };
}
