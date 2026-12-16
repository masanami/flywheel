import {
  act,
  cleanup,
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
import { LOADING_TEXT } from "../../labels.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 上のタブの「実績」（内部の値は compare。実績の表）。値は架空のもの。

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
const other: FlowListItem = {
  ...listed,
  display_name: "ほかのフロー",
  name: "other",
};
const FLOWS = {
  flow_connectors: [],
  primary_engine: "claude",
  flows: [listed, other],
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
  fireEvent.click(tabCompare(root));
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
    version({ flow: "other" }),
    version({ flow: "known" }),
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
  ).toEqual(["other", "known"]);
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

const tabCompare = (root: HTMLElement) =>
  root.querySelector("#flow-tab-compare") as HTMLElement;
const hasRow = (root: HTMLElement) =>
  [...root.querySelectorAll('[data-testid="flow-metrics-row"]')].map((r) =>
    r.getAttribute("data-flow"),
  );
const NONE_NOW = "いまあるフローで終わったタスクの実績は、まだありません。";
const asError = () =>
  new Response(JSON.stringify({ error: { code: "x", message: "m" } }), {
    status: 500,
  });

it("AC-269faae3・AC-ea1b54d7・AC-9438290a: 一覧にあるフローの版だけを、古い版（yaml_only・unknown）も残して versions の並びのまま出し、表示名は詳細へのリンクになる", async () => {
  const { root } = await open([
    version({ hash_kind: "yaml_only" }), // 1 known
    version({ flow: "gone" }), // 2 gone
    version({ hash_kind: "unknown", content_sha256: null }), // 3 known
    version({ first_seen_at: "2026-01-01" }), // 4 known（古い）
    version({ first_seen_at: "2026-12-01" }), // 5 known（新しい）
    version({ flow: "other" }), // 6 other
  ]);
  await within(root).findByTestId("flow-compare-table");
  expect(hasRow(root)).toEqual(["known", "known", "known", "known", "other"]);
  expect(
    [...root.querySelectorAll('tbody td[data-col="version"]')].map(
      (c) => c.textContent,
    ),
  ).toEqual([
    "0123456789ab*",
    "不明",
    "0123456789ab",
    "0123456789ab",
    "0123456789ab",
  ]);
  expect(
    [...root.querySelectorAll('tbody td[data-col="first-seen"]')]
      .slice(2)
      .map((c) => c.textContent),
  ).toEqual(["2026-01-01", "2026-12-01", "2026-11-01"]);
  const cells = [...root.querySelectorAll('tbody td[data-col="flow"]')];
  expect(
    within(cells[0] as HTMLElement).getByRole("link", { name: "既知のフロー" }),
  ).toHaveAttribute("href", "#/a/alpha/flows/known");
  expect(
    within(cells[4] as HTMLElement).getByRole("link", { name: "ほかのフロー" }),
  ).toHaveAttribute("href", "#/a/alpha/flows/other");
});

it("AC-269faae3: 照らすのは内部の名前だけ。検査・欄・使われ方が違っても出て、表示名が同じでも名前が違えば出ない", async () => {
  const variants: FlowListItem[] = [
    {
      ...other,
      check: { ...listed.check, status: "fail" },
    },
    { ...other, custom: false, purpose: "promote" },
    {
      ...other,
      custom: true,
      usage: { state: "none", system_display_name: null },
    },
  ];
  for (const v of variants) {
    window.location.hash = "";
    const { root } = await open([version({ flow: "other" })], "compare", {
      ...FLOWS,
      flows: [listed, v],
    });
    await within(root).findByTestId("flow-compare-table");
    expect(hasRow(root)).toEqual(["other"]);
    cleanup();
  }
  // 表示名が版の flow と同じでも、内部の名前が違うフローしか無ければ出ない
  const { root } = await open([version({ flow: "same-looking" })], "compare", {
    ...FLOWS,
    flows: [{ ...listed, name: "different", display_name: "same-looking" }],
  });
  expect(
    await within(root).findByTestId("flow-compare-empty"),
  ).toHaveTextContent(NONE_NOW);
  expect(within(root).queryByTestId("flow-compare-table")).toBeNull();
});

it("AC-04c0e5cb: versions が一覧に無いフローの版だけなら、表を出さず「いまあるフローで…」を出す", async () => {
  const { root } = await open([version({ flow: "gone" })]);
  expect(
    await within(root).findByTestId("flow-compare-empty"),
  ).toHaveTextContent(NONE_NOW);
  expect(within(root).queryByTestId("flow-compare-table")).toBeNull();
});

it("AC-88bea84f: * の注記は、表に出した行に yaml_only があるときだけ出る", async () => {
  const gone = await open([
    version({ flow: "gone", hash_kind: "yaml_only" }),
    version(),
  ]);
  await within(gone.root).findByTestId("flow-compare-table");
  expect(within(gone.root).queryByTestId("flow-metrics-yaml-note")).toBeNull();
  cleanup();
  window.location.hash = "";
  const known = await open([
    version({ flow: "gone", hash_kind: "yaml_only" }),
    version({ hash_kind: "yaml_only" }),
  ]);
  await within(known.root).findByTestId("flow-compare-table");
  expect(
    within(known.root).getAllByTestId("flow-metrics-yaml-note"),
  ).toHaveLength(1);
});

it("AC-d5a6cc87: 一覧を読んでいる間は表を出さず Loading を出し、読めると一覧にあるフローの行だけの表に変わる", async () => {
  let release: (r: Response) => void = () => {};
  const pending = new Promise<Response>((res) => {
    release = res;
  });
  window.location.hash = "#/a/alpha/flows?tab=compare";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": () => pending,
    [URL_METRICS]: metrics([version(), version({ flow: "gone" })]),
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const root = await screen.findByTestId("flows-screen");
  await waitFor(() =>
    expect(within(root).queryByTestId("flow-compare-table")).toBeNull(),
  );
  await waitFor(() => expect(metricsCalls(requests)).toBe(1));
  // 実績の応答が画面に反映され終わるまで待つ（一覧は保留のまま）
  await act(async () => {
    await new Promise<void>((res) => setTimeout(res, 0));
  });
  const panel = within(root).getByTestId("flow-panel");
  expect(within(panel).getByText(LOADING_TEXT)).toBeInTheDocument();
  expect(within(root).queryByTestId("flow-compare-table")).toBeNull();
  expect(within(root).queryByTestId("flow-metrics-row")).toBeNull();
  expect(within(root).queryByRole("alert")).toBeNull();
  await act(async () => {
    release(
      new Response(JSON.stringify(FLOWS), {
        headers: { "content-type": "application/json" },
        status: 200,
      }),
    );
  });
  await within(root).findByTestId("flow-compare-table");
  expect(within(root).queryByText(LOADING_TEXT)).toBeNull();
  expect(hasRow(root)).toEqual(["known"]);
});

it("AC-abc593af: 一覧の API が誤りを返したら、表を出さず ErrorText を出す", async () => {
  const { root } = await open([version()], "compare", asError);
  expect(
    await within(root).findByTestId("flow-compare-flows-error"),
  ).toHaveAttribute("role", "alert");
  expect(within(root).queryByTestId("flow-compare-table")).toBeNull();
});

it("AC-aad4bd21・AC-13c8ea2b: ?tab=compare で「実績」のタブが開き、押すと URL は ?tab=compare になる", async () => {
  const { root } = await open([version()]);
  const tab = tabCompare(root);
  expect(tab).toHaveTextContent("実績");
  expect(tab).toHaveAttribute("aria-selected", "true");
  expect(within(root).queryByRole("tab", { name: "比較" })).toBeNull();
  fireEvent.click(within(root).getByRole("tab", { name: "一覧" }));
  await within(root).findByTestId("flow-group-default");
  fireEvent.click(tabCompare(root));
  await within(root).findByTestId("flow-compare-table");
  expect(window.location.hash).toBe("#/a/alpha/flows?tab=compare");
});

it("AC-ebe8a39b: versions が空なら表を出さず、まだ無い旨を出す", async () => {
  const { root } = await open([]);
  expect(
    await within(root).findByTestId("flow-compare-empty"),
  ).toHaveTextContent(/^終わったタスクの実績は、まだありません。$/);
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
