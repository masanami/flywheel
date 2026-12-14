import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type {
  FlowListItem,
  FlowMetricsResponse,
  FlowVersion,
} from "../../api/types.gen.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";
import { METRICS_COLUMNS } from "./metricsTable.tsx";

// 詳細の小さなタブ「実績」。値は架空のもの。

const URL_A = "/api/v1/workspaces/alpha/flow-metrics?flow=flow-a";
const URL_B = "/api/v1/workspaces/alpha/flow-metrics?flow=flow-b";
const DEFS: FlowMetricsResponse["definitions"] = Object.fromEntries(
  [
    "cost",
    "duration_total",
    "human_wait",
    "human_stops",
    "completion_rejections",
    "rework_count",
    "residual_findings",
    "redelegations",
    "duration_by_step",
    "outcomes",
  ].map((k) => [
    k,
    { numerator: `${k} の数え方`, denominator: "d", period: "p" },
  ]),
);

const version = (p: Partial<FlowVersion> = {}): FlowVersion => ({
  content_sha256: "0123456789abcdef0123",
  first_seen_at: "2026-11-01",
  flow: "flow-a",
  hash_kind: "content",
  metrics: {
    completion_rejections: { mean: 0.5, total: 1 },
    cost: { mean: 1.2345, median: 1, total: 2, unknown_cost_runs: 0 },
    duration_by_step: { by_step: {}, wait: 250, work: 120 },
    duration_total: { mean: 125, median: 125, total: 250 },
    human_stops: { mean: 0.5, total: 1 },
    human_wait: { mean: 59.9, median: 59.9, open_holds: 0, total: 120 },
    outcomes: { cancelled: 3, failed: 2, succeeded: 5 },
    redelegations: { mean: 0.5, total: 1 },
    residual_findings: { mean: 0.5, total: 1, uncounted: 0 },
    rework_count: { mean: 0.5, total: 1 },
  },
  mixed_version_task_count: 0,
  source: ["builtin", "workspace"],
  steps: [],
  task_count: 2,
  ...p,
});

const metrics = (versions: FlowVersion[]): FlowMetricsResponse => ({
  definitions: DEFS,
  filters: { flows: [], repos: [] },
  period: { since: null, until: null },
  versions,
});

const listItem = (name: string): FlowListItem => ({
  benchmark: null,
  check: {
    error_count: null,
    problems: [],
    status: "pass",
    unchecked_reason: null,
  },
  copyable: true,
  custom: false,
  derived: null,
  description: "",
  diff_summary: null,
  display_name: `${name} の表示名`,
  engine: "claude",
  name,
  purpose: "implement",
  usage: { state: "none", system_display_name: null },
  version: "1.0.0",
});

const detailOf = (name: string) => ({
  check: {
    error_count: 0,
    problems: [],
    status: "pass",
    unchecked_reason: null,
  },
  flow: listItem(name),
  flow_connectors: [],
  limits: [],
  readable: false,
  steps: [],
});

async function open(
  bodies: Record<string, unknown>,
  flow = "flow-a",
  extra: Record<string, unknown> = {},
) {
  window.location.hash = `#/a/alpha/flows/${flow}`;
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": {
      flow_connectors: [],
      primary_engine: "claude",
      flows: [listItem("flow-a"), listItem("flow-b")],
    },
    "/api/v1/workspaces/alpha/flows/flow-a": detailOf("flow-a"),
    "/api/v1/workspaces/alpha/flows/flow-b": detailOf("flow-b"),
    ...bodies,
    ...extra,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByTestId("flow-detail-name");
  return { requests };
}
const calls = (r: { url: string }[], u: string) =>
  r.filter((x) => x.url === u).length;
const subtab = (name: string) =>
  screen
    .getAllByRole("tab", { name })
    .find((t) => t.id.startsWith("flow-subtab-")) as HTMLElement;

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-80ce81e0・AC-bc4de4c1・AC-5857c588・AC-107e2bfa: 開いただけでは読まず、「実績」で flow だけで 1 回、戻ると 2 回、通し番号では読み直さない", async () => {
  const { requests } = await open({ [URL_A]: metrics([version()]) });
  expect(calls(requests, URL_A)).toBe(0);
  fireEvent.click(subtab("実績"));
  await screen.findByTestId("flow-stats-table");
  expect(calls(requests, URL_A)).toBe(1);
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
  await waitFor(() =>
    expect(
      requests.filter((r) => r.url === "/api/v1/workspaces/alpha/status")
        .length,
    ).toBeGreaterThan(1),
  );
  expect(calls(requests, URL_A)).toBe(1);
  fireEvent.click(subtab("定義"));
  fireEvent.click(subtab("実績"));
  await screen.findByTestId("flow-stats-table");
  expect(calls(requests, URL_A)).toBe(2);
});

it("AC-d9d20d23・AC-5f1c82ad: 別のフローへ移ると前のフローの実績を出さず、移った先の名前で読む", async () => {
  const { requests } = await open({
    [URL_A]: metrics([version()]),
    [URL_B]: metrics([version({ flow: "flow-b", task_count: 7 })]),
  });
  fireEvent.click(subtab("実績"));
  await screen.findByTestId("flow-stats-table");
  await act(async () => {
    window.location.hash = "#/a/alpha/flows/flow-b";
  });
  await waitFor(() =>
    expect(screen.getByTestId("flow-detail-name")).toHaveTextContent(
      "flow-b の表示名",
    ),
  );
  expect(screen.queryByTestId("flow-stats-table")).toBeNull();
  expect(calls(requests, URL_B)).toBe(0);
  fireEvent.click(subtab("実績"));
  const t = await screen.findByTestId("flow-stats-table");
  expect(calls(requests, URL_B)).toBe(1);
  expect(within(t).getByText("7")).toBeInTheDocument();
});

it("AC-4fb20b5a・AC-fce5081e: 絞り込みの操作も「まだありません。」の文も出ない", async () => {
  await open({ [URL_A]: metrics([version()]) });
  fireEvent.click(subtab("実績"));
  const panel = await screen.findByTestId("flow-stats");
  expect(panel.querySelectorAll("select, input, datalist")).toHaveLength(0);
  expect(screen.queryByTestId("flow-stats-none")).toBeNull();
  expect(screen.getByTestId("flow-subpanel").textContent).not.toContain(
    "「実績」は、まだありません。",
  );
});

it("AC-7b5289e5・AC-934030cd・AC-f2d09cbf〜: バージョンの表は versions の並びで 17 列、見出しの title は definitions の numerator", async () => {
  await open({
    [URL_A]: metrics([
      version({ task_count: 11 }),
      version({ task_count: 22, content_sha256: "ffffffffffff0000" }),
    ]),
  });
  fireEvent.click(subtab("実績"));
  const t = await screen.findByTestId("flow-stats-table");
  const heads = within(t).getAllByRole("columnheader");
  expect(heads.map((h) => h.textContent)).toEqual([
    "出どころ",
    "バージョン",
    "最初に見た日",
    "タスク",
    "費用",
    "時間",
    "人の待ち",
    "人が止めた回数",
    "完了の差し戻し",
    "手戻り",
    "残った指摘",
    "委譲のやり直し",
    "作業",
    "待ち",
    "成功",
    "失敗",
    "取り消し",
  ]);
  expect(heads).toHaveLength(METRICS_COLUMNS.length);
  const byHead = (h: string) =>
    heads.find((x) => x.textContent === h) as HTMLElement;
  expect(byHead("費用")).toHaveAttribute("title", "cost の数え方");
  expect(byHead("時間")).toHaveAttribute("title", "duration_total の数え方");
  expect(byHead("取り消し")).toHaveAttribute("title", "outcomes の数え方");
  expect(byHead("作業")).toHaveAttribute("title", "duration_by_step の数え方");
  expect(byHead("出どころ")).not.toHaveAttribute("title");
  const rows = screen.getAllByTestId("flow-metrics-row");
  expect(
    rows.map((r) => r.querySelector('[data-col="tasks"]')?.textContent),
  ).toEqual(["11", "22"]);
  const first = rows[0] as HTMLElement;
  const col = (c: string) =>
    first.querySelector(`[data-col="${c}"]`)?.textContent;
  expect(col("source")).toBe("flywheel の定義・このエージェントの定義");
  expect(col("version")).toBe("0123456789ab");
  expect(col("first-seen")).toBe("2026-11-01");
  expect(col("duration")).toBe("2 分");
});

it("AC-adf39c3e: yaml_only の版があるときだけ注記を出す", async () => {
  await open({ [URL_A]: metrics([version()]) });
  fireEvent.click(subtab("実績"));
  await screen.findByTestId("flow-stats-table");
  expect(screen.queryByTestId("flow-metrics-yaml-note")).toBeNull();
});

it("AC-adf39c3e: yaml_only の版があれば注記が 1 行出る", async () => {
  await open({ [URL_A]: metrics([version({ hash_kind: "yaml_only" })]) });
  fireEvent.click(subtab("実績"));
  await screen.findByTestId("flow-stats-table");
  expect(screen.getAllByTestId("flow-metrics-yaml-note")).toHaveLength(1);
});

it("AC-f062c67c・AC-f1c17ed9・AC-346509fb・AC-694b98b5・AC-bf1a6f16・AC-754cfebb: 版ごとの見出しとステップの表", async () => {
  await open({
    [URL_A]: metrics([
      version({
        steps: [
          {
            name: "build",
            runs: 4,
            outcomes: { pass: 3, fail: 1 },
            duration_total: 90,
            duration_median: 30,
            cost_total: 1.5,
            models_used: ["m1", "m2"],
            effort: [],
          },
          {
            name: "wait",
            runs: 1,
            outcomes: {},
            duration_total: 5,
            duration_median: null,
            cost_total: 0,
            models_used: [],
            effort: ["high"],
          },
        ],
      }),
      version({
        hash_kind: "unknown",
        content_sha256: null,
        first_seen_at: "2026-12-01",
      }),
    ]),
  });
  fireEvent.click(subtab("実績"));
  await screen.findByTestId("flow-stats-table");
  const heads = screen.getAllByTestId("flow-stats-version-head");
  expect(heads.map((h) => h.textContent)).toEqual([
    "バージョン 0123456789ab（最初に見た日 2026-11-01）",
    "バージョン 不明（最初に見た日 2026-12-01）",
  ]);
  const tables = screen.getAllByTestId("flow-stats-steps");
  expect(tables).toHaveLength(2);
  expect(
    within(tables[0] as HTMLElement)
      .getAllByRole("columnheader")
      .map((h) => h.textContent),
  ).toEqual([
    "ステップ",
    "回数",
    "結果",
    "時間（合計）",
    "時間（中央値）",
    "費用（合計）",
    "モデル",
    "effort",
  ]);
  const rows = within(tables[0] as HTMLElement).getAllByTestId(
    "flow-stats-step-row",
  );
  const cells = (r: HTMLElement) =>
    within(r)
      .getAllByRole("cell")
      .map((c) => c.textContent);
  expect(cells(rows[0] as HTMLElement)).toEqual([
    "build",
    "4",
    "fail 1・pass 3",
    "1 分",
    "30 秒",
    "$1.50",
    "m1・m2",
    "—",
  ]);
  expect(cells(rows[1] as HTMLElement)).toEqual([
    "wait",
    "1",
    "—",
    "5 秒",
    "—",
    "$0.00",
    "—",
    "high",
  ]);
});

it("AC-195984bd AC-015ccb5a: versions が空なら表を出さず空の文を出す", async () => {
  await open({ [URL_A]: metrics([]) });
  fireEvent.click(subtab("実績"));
  expect(await screen.findByTestId("flow-stats-empty")).toHaveTextContent(
    "このフローで終わったタスクの実績は、まだありません。",
  );
  expect(screen.queryByTestId("flow-stats-table")).toBeNull();
});

it("AC-f67194ab・AC-2db2de35: 「ベンチマーク」は成績が無ければ回していない旨の文、「定義」は変わらない", async () => {
  await open({ [URL_A]: metrics([]) }, "flow-a", {
    "/api/v1/workspaces/alpha/benchmark/results?flow=flow-a": {
      cases: [],
      note: "",
      tables: [],
    },
  });
  fireEvent.click(subtab("ベンチマーク"));
  expect(await screen.findByTestId("flow-detail-bench-none")).toHaveTextContent(
    "このフローのベンチマークは、まだ回していません。",
  );
  fireEvent.click(subtab("定義"));
  expect(screen.getByTestId("flow-def")).toBeInTheDocument();
});

it("AC-120b3215: 足した文言に「ワークスペース」の語を含まない", async () => {
  const w = await import("./words.ts");
  const texts = [
    w.STATS_NONE_FLOW_TEXT,
    w.STATS_VERSION_UNKNOWN_HEAD,
    ...w.STEP_TABLE_HEADS,
  ];
  for (const t of texts) expect(t).not.toContain("ワークスペース");
});
