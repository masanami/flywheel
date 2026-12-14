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

// 「比較」のタブ（実績の表）。値は架空のもの。

const URL_METRICS = "/api/v1/workspaces/alpha/flow-metrics";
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
  flow: "known",
  hash_kind: "content",
  metrics: {
    completion_rejections: { mean: 0.5, total: 1 },
    cost: { mean: 1.2345, median: 1, total: 2, unknown_cost_runs: 0 },
    duration_by_step: { by_step: {}, wait: 250, work: 59.9 * 2 },
    duration_total: { mean: 125, median: 125, total: 250 },
    human_stops: { mean: 0.5, total: 1 },
    human_wait: { mean: 59.9, median: 59.9, open_holds: 0, total: 120 },
    outcomes: { cancelled: 3, failed: 2, succeeded: 5 },
    redelegations: { mean: 0.5, total: 1 },
    residual_findings: { mean: 0.5, total: 1, uncounted: 0 },
    rework_count: { mean: 0.5, total: 1 },
  },
  mixed_version_task_count: 0,
  source: ["builtin"],
  steps: [],
  task_count: 2,
  ...p,
});
const nullMetrics = (): FlowVersion["metrics"] => ({
  completion_rejections: { mean: null, total: 0 },
  cost: { mean: null, median: null, total: 0, unknown_cost_runs: 0 },
  duration_by_step: { by_step: {}, wait: 0, work: 0 },
  duration_total: { mean: null, median: null, total: 0 },
  human_stops: { mean: null, total: 0 },
  human_wait: { mean: null, median: null, open_holds: 0, total: 0 },
  outcomes: { cancelled: 0, failed: 0, succeeded: 0 },
  redelegations: { mean: null, total: 0 },
  residual_findings: { mean: null, total: 0, uncounted: 0 },
  rework_count: { mean: null, total: 0 },
});

const listed: FlowListItem = {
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
  display_name: "既知のフロー",
  engine: "claude",
  name: "known",
  purpose: "implement",
  usage: { state: "none", system_display_name: null },
  version: "1.0.0",
};
const FLOWS = {
  flow_connectors: [],
  primary_engine: "claude",
  flows: [listed],
};

const metrics = (versions: FlowVersion[]): FlowMetricsResponse => ({
  definitions: DEFS,
  filters: { flows: [], repos: [] },
  period: { since: null, until: null },
  versions,
});

async function open(
  versions: FlowVersion[] | (() => Response),
  tab = "compare",
  flows: unknown = FLOWS,
) {
  window.location.hash = `#/a/alpha/flows?tab=${tab}`;
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": flows,
    [URL_METRICS]: Array.isArray(versions) ? metrics(versions) : versions,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return { requests, root: await screen.findByTestId("flows-screen") };
}
const metricsCalls = (r: { url: string }[]) =>
  r.filter((x) => x.url === URL_METRICS).length;

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-82aa999f・AC-9bd614c7・AC-c857dea5: 開くと問い合わせなしで 1 回読み、別のタブから戻るともう 1 回読み、通し番号が進んでも読み直さない", async () => {
  const { requests, root } = await open([version()]);
  await within(root).findByTestId("flow-compare-table");
  expect(requests.map((r) => r.url)).toContain(URL_METRICS);
  expect(metricsCalls(requests)).toBe(1);
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
  // 通し番号が進んだ（ほかの読み取りが走った）後も、実績は読み直さない
  await waitFor(() =>
    expect(
      requests.filter((r) => r.url === "/api/v1/workspaces/alpha/status")
        .length,
    ).toBeGreaterThan(1),
  );
  expect(metricsCalls(requests)).toBe(1);
  fireEvent.click(within(root).getByRole("tab", { name: "一覧" }));
  await within(root).findByTestId("flow-group-default");
  expect(within(root).queryByTestId("flow-compare-table")).toBeNull();
  fireEvent.click(within(root).getByRole("tab", { name: "比較" }));
  await within(root).findByTestId("flow-compare-table");
  expect(metricsCalls(requests)).toBe(2);
});

it("AC-f291475a・AC-2ea6a63b: 絞り込みの操作も「まだ無い」の文も出ない", async () => {
  const { root } = await open([version()]);
  await within(root).findByTestId("flow-compare-table");
  expect(root.querySelectorAll("select, input, datalist")).toHaveLength(0);
  expect(within(root).queryByTestId("flow-compare-none")).toBeNull();
  expect(root.textContent).not.toContain("後の区切りで足します");
});

it("AC-4f3aefd8・AC-33704cc1: 行は versions の並びのまま、列の見出しは仕様の順", async () => {
  const { root } = await open([
    version({ flow: "zeta" }),
    version({ flow: "alpha-x" }),
  ]);
  await within(root).findByTestId("flow-compare-table");
  expect(
    within(root)
      .getAllByRole("columnheader")
      .map((h) => h.textContent),
  ).toEqual([
    "フロー",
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
  expect(
    within(root)
      .getAllByTestId("flow-metrics-row")
      .map((r) => r.getAttribute("data-flow")),
  ).toEqual(["zeta", "alpha-x"]);
});

it("AC-7931ec63 ほか: 指標の見出しに definitions の numerator が title として付く（作業・待ちは duration_by_step、成功・失敗・取り消しは outcomes）", async () => {
  const { root } = await open([version()]);
  await within(root).findByTestId("flow-compare-table");
  const title = (name: string) =>
    within(root).getByRole("columnheader", { name }).getAttribute("title");
  const expected: Record<string, string> = {
    費用: "cost",
    時間: "duration_total",
    人の待ち: "human_wait",
    人が止めた回数: "human_stops",
    完了の差し戻し: "completion_rejections",
    手戻り: "rework_count",
    残った指摘: "residual_findings",
    委譲のやり直し: "redelegations",
    作業: "duration_by_step",
    待ち: "duration_by_step",
    成功: "outcomes",
    失敗: "outcomes",
    取り消し: "outcomes",
  };
  for (const [head, key] of Object.entries(expected))
    expect(title(head)).toBe(`${key} の数え方`);
  for (const head of [
    "フロー",
    "出どころ",
    "バージョン",
    "最初に見た日",
    "タスク",
  ])
    expect(
      within(root).getByRole("columnheader", { name: head }),
    ).not.toHaveAttribute("title");
});

it("各列の値と書き方: 費用は $ と小数 2 桁、時間は秒・分に切り捨て、平均は小数 2 桁、作業・待ちは task_count で割る、件数はそのまま", async () => {
  const { root } = await open([version()]);
  await within(root).findByTestId("flow-compare-table");
  const cell = (col: string) =>
    root.querySelector(`tbody td[data-col="${col}"]`)?.textContent;
  expect(cell("cost")).toBe("$1.23");
  expect(cell("duration")).toBe("2 分");
  expect(cell("human-wait")).toBe("59 秒");
  expect(cell("human-stops")).toBe("0.50");
  expect(cell("completion-rejections")).toBe("0.50");
  expect(cell("rework")).toBe("0.50");
  expect(cell("residual-findings")).toBe("0.50");
  expect(cell("redelegations")).toBe("0.50");
  expect(cell("work")).toBe("59 秒"); // 119.8 / 2 = 59.9
  expect(cell("wait")).toBe("2 分"); // 250 / 2 = 125
  expect(cell("tasks")).toBe("2");
  expect(cell("first-seen")).toBe("2026-11-01");
  expect(cell("succeeded")).toBe("5");
  expect(cell("failed")).toBe("2");
  expect(cell("cancelled")).toBe("3");
});

it("AC-017fca6e: null の値は「—」。task_count が 0 の作業・待ちも「—」", async () => {
  const { root } = await open([
    version({ metrics: nullMetrics(), task_count: 0, source: [] }),
  ]);
  await within(root).findByTestId("flow-compare-table");
  for (const col of [
    "cost",
    "duration",
    "human-wait",
    "human-stops",
    "completion-rejections",
    "rework",
    "residual-findings",
    "redelegations",
    "work",
    "wait",
    "source",
  ])
    expect(root.querySelector(`tbody td[data-col="${col}"]`)?.textContent).toBe(
      "—",
    );
});

it("AC-04bc0a3b・AC-efb7ab76: 出どころは言い換えて「・」でつなぎ、空は「—」", async () => {
  const { root } = await open([
    version({ source: ["builtin"] }),
    version({ source: ["workspace"] }),
    version({ source: ["builtin", "workspace"] }),
    version({ source: [] }),
  ]);
  await within(root).findByTestId("flow-compare-table");
  expect(
    [...root.querySelectorAll('tbody td[data-col="source"]')].map(
      (c) => c.textContent,
    ),
  ).toEqual([
    "flywheel の定義",
    "このエージェントの定義",
    "flywheel の定義・このエージェントの定義",
    "—",
  ]);
});

it("AC-566a4eec・AC-39530e12・AC-239a7d62・AC-0d6c7989: バージョンは先頭 12 文字、yaml_only は * 付き、unknown は「不明」。注記は yaml_only があるときだけ", async () => {
  const { root } = await open([
    version(),
    version({ hash_kind: "yaml_only" }),
    version({ hash_kind: "unknown", content_sha256: null }),
  ]);
  await within(root).findByTestId("flow-compare-table");
  expect(
    [...root.querySelectorAll('tbody td[data-col="version"]')].map(
      (c) => c.textContent,
    ),
  ).toEqual(["0123456789ab", "0123456789ab*", "不明"]);
  expect(within(root).getByTestId("flow-metrics-yaml-note")).toHaveTextContent(
    "* は、YAML だけから作ったハッシュのバージョンです",
  );
});

it("AC-0d6c7989: yaml_only の版が無ければ注記は出ない", async () => {
  const { root } = await open([version()]);
  await within(root).findByTestId("flow-compare-table");
  expect(within(root).queryByTestId("flow-metrics-yaml-note")).toBeNull();
});

it("AC-e27965b7・AC-95f8f5ec: 一覧にあるフローは表示名の詳細へのリンク、無いフローは flow をリンクにせず出す", async () => {
  const { root } = await open([version(), version({ flow: "gone" })]);
  await within(root).findByTestId("flow-compare-table");
  const cells = [...root.querySelectorAll('tbody td[data-col="flow"]')];
  const link = await within(cells[0] as HTMLElement).findByRole("link", {
    name: "既知のフロー",
  });
  expect(link).toHaveAttribute("href", "#/a/alpha/flows/known");
  expect(within(cells[1] as HTMLElement).queryByRole("link")).toBeNull();
  expect(cells[1]?.textContent).toBe("gone");
});

it("AC-95f8f5ec: フローの一覧を読めなくても、フローをリンクにせず出す", async () => {
  const { root } = await open(
    [version()],
    "compare",
    () =>
      new Response(JSON.stringify({ error: { code: "x", message: "m" } }), {
        status: 500,
      }),
  );
  await within(root).findByTestId("flow-compare-table");
  const cell = root.querySelector('tbody td[data-col="flow"]') as HTMLElement;
  expect(within(cell).queryByRole("link")).toBeNull();
  expect(cell.textContent).toBe("known");
});

it("AC-ebe8a39b: versions が空なら表を出さず、まだ無い旨を出す", async () => {
  const { root } = await open([]);
  expect(
    await within(root).findByTestId("flow-compare-empty"),
  ).toHaveTextContent("終わったタスクの実績は、まだありません。");
  expect(within(root).queryByTestId("flow-compare-table")).toBeNull();
});

it("AC-dd672407: API が誤りを返したら ErrorText を出す", async () => {
  const { root } = await open(
    () =>
      new Response(
        JSON.stringify({ error: { code: "x", message: "壊れた" } }),
        {
          status: 500,
        },
      ),
  );
  expect(await within(root).findByRole("alert")).toBeInTheDocument();
});

it("AC-120b3215: 実績の表の文言に「ワークスペース」の語を含まない", async () => {
  const words = await import("./words.ts");
  const texts = Object.entries(words)
    .filter(([k]) => k.startsWith("METRICS_"))
    .map(([, v]) => JSON.stringify(v));
  expect(texts.length).toBeGreaterThan(0);
  for (const t of texts) expect(t).not.toContain("ワークスペース");
});
