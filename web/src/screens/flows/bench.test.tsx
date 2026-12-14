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
  BenchmarkResultsResponse,
  BenchmarkRow,
  BenchmarkRunStatus,
  FlowListResponse,
} from "../../api/types.gen.ts";
import { POLL_MS } from "../../live/useLive.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 「ベンチマーク」のタブ（見るだけ）。値は架空のもの。題材の数・回数・フローの名前はテストの側で決め、画面に書き込まれていないことを確かめる。

const PASS = {
  error_count: null,
  problems: [],
  status: "pass",
  unchecked_reason: null,
};
const FLOWS: FlowListResponse = {
  flow_connectors: [],
  primary_engine: "claude",
  flows: [
    {
      name: "known-flow",
      benchmark: null,
      display_name: "既知の表示名",
      check: PASS,
      copyable: true,
      custom: false,
      derived: null,
      description: "",
      diff_summary: null,
      engine: "claude",
      purpose: "implement",
      usage: { state: "none", system_display_name: null },
      version: "1.0.0",
    },
  ],
};

const run = (
  p: Partial<BenchmarkRunStatus> & { id: string },
): BenchmarkRunStatus => ({
  budget_usd: 30,
  current: null,
  flows: [],
  set: "default",
  set_version: "v1",
  spent_usd: 4.5,
  state: "running",
  stop_reason: null,
  wait_reason: null,
  ...p,
});
const mean = (
  m: number | null,
  missing = 0,
  range = null as null | { low: number; high: number },
) => ({
  mean: m,
  missing_trials: missing,
  range,
});
const row = (
  p: Partial<BenchmarkRow> & { benchmark_run_id: string },
): BenchmarkRow => ({
  cost_usd: mean(1.5, 0, { low: 1.1, high: 1.9 }),
  cost_usd_per_passed: 2.5,
  definition_sha256: "0123456789abcdef0123",
  definition_source: "builtin",
  duration_seconds: mean(120, 0, { low: 90, high: 150 }),
  duration_seconds_per_passed: 240,
  efforts: { main: ["high"] },
  flow: "known-flow",
  limit_rework_count: mean(1.25, 0, { low: 1, high: 1.5 }),
  models: { main: ["model-q"] },
  passed: 3,
  passed_range: { low: 2, high: 4 },
  run_date: "2026-12-10",
  run_finished: true,
  trials: 4,
  ...p,
});

const URL_SETS = "/api/v1/workspaces/alpha/benchmark/sets";
const URL_RUNS = "/api/v1/workspaces/alpha/benchmark/runs";
const resultsUrl = (set: string) =>
  `/api/v1/workspaces/alpha/benchmark/results?set=${set}`;
const SETS = {
  sets: [
    { cases: 7, name: "default", repeats: 2, version: "v1" },
    { cases: 41, name: "full", repeats: 5, version: "v1" },
  ],
};
const results = (
  tables: BenchmarkResultsResponse["tables"],
  cases: BenchmarkResultsResponse["cases"] = [],
): BenchmarkResultsResponse => ({ cases, note: "費用の注記（架空）", tables });

async function openBench(extra: Record<string, unknown> = {}) {
  window.location.hash = "#/a/alpha/flows?tab=bench";
  const fakes = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": FLOWS,
    [URL_SETS]: SETS,
    [URL_RUNS]: { runs: [] },
    [resultsUrl("default")]: results([]),
    [resultsUrl("full")]: results([]),
    ...extra,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const bench = await screen.findByTestId("flow-bench");
  return { bench, fakes };
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("AC-c9d3cd25 AC-49b3f6c1 AC-5c59a7ec AC-a0bb3133: 頭の 2 つの文と、「実行する」「進み具合」「成績」の 3 つの節がこの順に出て、どの文にも「ワークスペース」は出ない", async () => {
  const { bench } = await openBench();
  expect(within(bench).getByTestId("bench-lead-1")).toHaveTextContent(
    "同じ題材を、選んだフローで回して成績を出します。フローを選ぶ目安にします。",
  );
  expect(within(bench).getByTestId("bench-lead-2")).toHaveTextContent(
    "実装とレビューの往復までを回し、PR は出しません。",
  );
  expect(
    within(bench)
      .getAllByRole("heading", { level: 3 })
      .map((h) => h.textContent),
  ).toEqual(["実行する", "進み具合", "成績"]);
  await within(bench).findByTestId("bench-progress-none");
  expect(bench.textContent).not.toContain("ワークスペース");
});

it("AC-7d71cfa6: 「比較」のタブは、ベンチマークのタブを足しても実績が無ければ「まだありません」の文を出す", async () => {
  window.location.hash = "#/a/alpha/flows?tab=compare";
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": FLOWS,
    "/api/v1/workspaces/alpha/flow-metrics": {
      definitions: {},
      filters: { flows: [], repos: [] },
      period: { since: null, until: null },
      versions: [],
    },
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  expect(await screen.findByTestId("flow-compare-empty")).toHaveTextContent(
    "まだありません",
  );
  expect(screen.queryByTestId("flow-bench")).toBeNull();
});

it("AC-ea85854d AC-e7f32030: 「実行する」に「デフォルト」と「フル」があり既定は「デフォルト」。題材の数と回数は API の値で、変えると出る数も変わる", async () => {
  const first = await openBench();
  const sec = within(first.bench).getByTestId("bench-run");
  const sets = await within(sec).findAllByTestId("bench-run-set");
  expect(sets.map((s) => s.textContent?.replace(/\s+/g, ""))).toEqual([
    "デフォルト7題材・2回ずつ",
    "フル41題材・5回ずつ",
  ]);
  expect(within(sets[0] as HTMLElement).getByRole("radio")).toBeChecked();
  expect(within(sets[1] as HTMLElement).getByRole("radio")).not.toBeChecked();
});

it("AC-e7f32030: 題材の組の API の値を変えると、出る数も変わる", async () => {
  const { bench } = await openBench({
    [URL_SETS]: {
      sets: [
        { cases: 3, name: "default", repeats: 9, version: "v1" },
        { cases: 8, name: "full", repeats: 1, version: "v1" },
      ],
    },
  });
  const sets = await within(bench).findAllByTestId("bench-run-set-size");
  expect(sets.map((s) => s.textContent?.trim())).toEqual([
    "3 題材・9 回ずつ",
    "8 題材・1 回ずつ",
  ]);
});

it("AC-9f2a2bb7 AC-9a901dee AC-a633fcb3 AC-40a238a6 AC-7cdc8ab4 AC-301597d9 AC-2287850b AC-c047644b AC-fbcec9b6: 進み具合は 4 つの状態の実行を作った順に出し、終わったものは出さない。理由・費用・いまの試行・フローごとの数と棒を出す", async () => {
  const runs = [
    run({
      id: "BM-1",
      state: "running",
      current: {
        case: "case-z",
        elapsed_seconds: 95,
        flow: "known-flow",
        repeat: 2,
      },
      flows: [
        { flow: "known-flow", finished: 3, total: 8 },
        { flow: "gone-flow", finished: 8, total: 8 },
      ],
    }),
    run({ id: "BM-2", state: "finished" }),
    run({ id: "BM-3", state: "stopped", stop_reason: "budget", set: "full" }),
    run({ id: "BM-4", state: "stopped", stop_reason: "manual" }),
    run({ id: "BM-5", state: "waiting_cycle", wait_reason: "cycle_running" }),
    run({ id: "BM-6", state: "interrupted" }),
  ];
  const { bench } = await openBench({ [URL_RUNS]: { runs } });
  const items = await within(bench).findAllByTestId("bench-run-item");
  expect(items.map((i) => i.getAttribute("data-run"))).toEqual([
    "BM-1",
    "BM-3",
    "BM-4",
    "BM-5",
    "BM-6",
  ]);
  const [a, b, c, d, e] = items as [
    HTMLElement,
    HTMLElement,
    HTMLElement,
    HTMLElement,
    HTMLElement,
  ];
  const q = (el: HTMLElement, id: string) => within(el).getByTestId(id);
  expect(q(a, "bench-run-title")).toHaveTextContent("BM-1・デフォルト");
  expect(q(a, "bench-run-state")).toHaveTextContent("実行中");
  expect(q(b, "bench-run-title")).toHaveTextContent("BM-3・フル");
  expect(q(b, "bench-run-state")).toHaveTextContent("止めてある");
  expect(q(b, "bench-run-stop-reason")).toHaveTextContent("費用の上限");
  expect(q(c, "bench-run-stop-reason")).toHaveTextContent("手で止めた");
  expect(q(d, "bench-run-state")).toHaveTextContent("サイクル待ち");
  expect(q(d, "bench-run-wait-reason")).toHaveTextContent(
    "開発のサイクルが動いている",
  );
  expect(q(e, "bench-run-state")).toHaveTextContent("中断");
  expect(q(a, "bench-run-cost")).toHaveTextContent("費用 4.5 / 30 USD");
  expect(q(a, "bench-run-current")).toHaveTextContent(
    "case-z・既知の表示名・2 回目・経過 1 分",
  );
  const flows = within(a).getAllByTestId("bench-run-flow");
  expect(flows.map((f) => f.getAttribute("data-flow"))).toEqual([
    "known-flow",
    "gone-flow",
  ]);
  expect(
    within(flows[0] as HTMLElement).getByTestId("bench-run-flow-count"),
  ).toHaveTextContent("終わった試行 3 / 8");
  expect(flows[0]).toHaveTextContent("既知の表示名");
  expect(flows[1]).toHaveTextContent("gone-flow");
  const bar = within(flows[0] as HTMLElement).getByTestId("bench-run-flow-bar");
  expect(bar).toHaveAttribute("value", "3");
  expect(bar).toHaveAttribute("max", "8");
  expect(within(b).queryByTestId("bench-run-current")).toBeNull();
});

it("AC-284a6230: 出す実行が無い（終わったものだけ）とき「回しているベンチマークはありません。」を出す", async () => {
  const { bench } = await openBench({
    [URL_RUNS]: { runs: [run({ id: "BM-1", state: "finished" })] },
  });
  expect(
    await within(bench).findByTestId("bench-progress-none"),
  ).toHaveTextContent("回しているベンチマークはありません。");
});

it("AC-bb56764b: タブを開いている間、進み具合の API をもう一度呼び、新しい状態を出す", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  let n = 0;
  const { bench, fakes } = await openBench({
    [URL_RUNS]: () => {
      n += 1;
      return new Response(
        JSON.stringify({
          runs: [
            run({
              id: "BM-1",
              state: n === 1 ? "running" : "stopped",
              stop_reason: n === 1 ? null : "manual",
            }),
          ],
        }),
        { status: 200 },
      );
    },
  });
  await waitFor(() =>
    expect(within(bench).getByTestId("bench-run-state")).toHaveTextContent(
      "実行中",
    ),
  );
  const count = () => fakes.requests.filter((r) => r.url === URL_RUNS).length;
  const before = count();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(POLL_MS);
  });
  await waitFor(() =>
    expect(within(bench).getByTestId("bench-run-state")).toHaveTextContent(
      "止めてある",
    ),
  );
  expect(count()).toBeGreaterThan(before);
});

const T_NEW = {
  set_name: "default",
  set_version: "v2",
  rows: [
    row({ benchmark_run_id: "BM-9" }),
    row({
      benchmark_run_id: "BM-8",
      flow: "gone-flow",
      run_finished: false,
      run_date: "2026-12-12",
    }),
  ],
};
const T_OLD = {
  set_name: "default",
  set_version: "v1",
  rows: [row({ benchmark_run_id: "BM-1", run_date: "2026-11-01" })],
};

it("AC-a3e41730 AC-31efb490 AC-2f862998 AC-8c6e373c: 成績の組の選択は既定が「デフォルト」で、選んだ組だけを版ごとの別の表で出す。無ければ文を出す", async () => {
  const { bench, fakes } = await openBench({
    [resultsUrl("default")]: results([T_NEW, T_OLD]),
  });
  const sec = within(bench).getByTestId("bench-results");
  const radios = within(sec).getAllByRole("radio");
  expect(radios[0]).toBeChecked();
  const tables = await within(sec).findAllByTestId("bench-table");
  expect(tables).toHaveLength(2);
  expect(tables.map((t) => t.getAttribute("data-version"))).toEqual([
    "v2",
    "v1",
  ]);
  expect(
    within(tables[0] as HTMLElement).getByTestId("bench-table-heading"),
  ).toHaveTextContent("v2");
  expect(
    within(tables[1] as HTMLElement).getByTestId("bench-table-heading"),
  ).toHaveTextContent("v1");
  fireEvent.click(radios[1] as HTMLElement);
  expect(
    await within(sec).findByTestId("bench-results-none"),
  ).toHaveTextContent("この組の成績は、まだありません。");
  expect(fakes.requests.some((r) => r.url === resultsUrl("full"))).toBe(true);
});

it("AC-f188ff81 AC-859e0206 AC-2fb17d0f AC-20ae4725 AC-d297d3c2: 行は実行 × フロー。既知のフローは詳細の「ベンチマーク」へのリンク、無いフローは内部の名前でリンクにしない。回した日と（途中）", async () => {
  const { bench } = await openBench({
    [resultsUrl("default")]: results([T_NEW]),
  });
  const rows = await within(bench).findAllByTestId("bench-row");
  expect(rows).toHaveLength(2);
  const link = within(rows[0] as HTMLElement).getByRole("link", {
    name: "既知の表示名",
  });
  expect(link).toHaveAttribute("href", "#/a/alpha/flows/known-flow?sub=bench");
  expect(
    within(rows[1] as HTMLElement).getByTestId("bench-flow"),
  ).toHaveTextContent("gone-flow");
  expect(within(rows[1] as HTMLElement).queryByRole("link")).toBeNull();
  expect(
    within(rows[0] as HTMLElement).getByTestId("bench-date"),
  ).toHaveTextContent(/^2026-12-10$/);
  expect(
    within(rows[1] as HTMLElement).getByTestId("bench-date"),
  ).toHaveTextContent("2026-12-12（途中）");
});

it("AC-158ca2c0 AC-c36fb44d AC-a46604b3 AC-61417405 AC-4d246760 AC-6d3a5dc8 AC-ebbb7760 AC-057244c4 AC-b3a52ed8 AC-16f13a3d: 通過・1 試行あたりの費用・時間・手戻りと core の幅、通過 1 試行あたりの時間と費用、条件を出す", async () => {
  const { bench } = await openBench({
    [resultsUrl("default")]: results([
      { ...T_OLD, rows: [row({ benchmark_run_id: "BM-1" })] },
    ]),
  });
  const r = await within(bench).findByTestId("bench-row");
  const t = (id: string) => within(r).getByTestId(id);
  expect(t("bench-passed")).toHaveTextContent("3 / 4");
  expect(t("bench-passed")).toHaveTextContent("2〜4");
  expect(t("bench-cost")).toHaveTextContent("1.5 USD");
  expect(t("bench-cost")).toHaveTextContent("1.1 USD〜1.9 USD");
  expect(t("bench-duration")).toHaveTextContent("2 分");
  expect(t("bench-rework")).toHaveTextContent("1.25");
  expect(t("bench-rework")).toHaveTextContent("1〜1.5");
  expect(t("bench-duration-per-passed")).toHaveTextContent("4 分");
  expect(t("bench-cost-per-passed")).toHaveTextContent("2.5 USD");
  expect(t("bench-model")).toHaveTextContent("model-q");
  expect(t("bench-effort")).toHaveTextContent("high");
  expect(t("bench-source")).toHaveTextContent("flywheel の定義");
  expect(t("bench-hash")).toHaveTextContent("0123456789ab");
});

it("AC-6bd9b125 AC-904548de AC-83bd0581: 試行が 2 未満の行は幅を出さない。記録の無い試行がある値は「—」と数、通過 0 の行の通過 1 試行あたりは「—」", async () => {
  const one = row({
    benchmark_run_id: "BM-1",
    trials: 1,
    passed: 0,
    passed_range: null,
    cost_usd: mean(null, 1),
    cost_usd_per_passed: null,
    duration_seconds: mean(30),
    duration_seconds_per_passed: null,
    limit_rework_count: mean(0),
  });
  const { bench } = await openBench({
    [resultsUrl("default")]: results([{ ...T_OLD, rows: [one] }]),
  });
  const r = await within(bench).findByTestId("bench-row");
  expect(within(r).queryAllByTestId("bench-range")).toHaveLength(0);
  expect(within(r).getByTestId("bench-cost")).toHaveTextContent("—");
  expect(within(r).getByTestId("bench-missing")).toHaveTextContent(
    "記録なし 1 試行",
  );
  expect(within(r).getByTestId("bench-duration-per-passed")).toHaveTextContent(
    /^—$/,
  );
  expect(within(r).getByTestId("bench-cost-per-passed")).toHaveTextContent(
    /^—$/,
  );
});

it("AC-643518c7 AC-d423696b AC-dde4a65d: 表の下に 3 つの注記を出し、検定の語は出さない", async () => {
  const { bench } = await openBench({
    [resultsUrl("default")]: results([T_OLD]),
  });
  await within(bench).findByTestId("bench-table");
  expect(within(bench).getByTestId("bench-note-cost")).toHaveTextContent(
    "費用の注記（架空）",
  );
  expect(within(bench).getByTestId("bench-note-range")).toHaveTextContent(
    "幅は、もう一度回したときに入りそうな範囲です。",
  );
  expect(within(bench).getByTestId("bench-note-per-passed")).toHaveTextContent(
    "通過 1 試行あたりは、時間と費用の合計を、通過した試行の数で割った値です。",
  );
  for (const w of ["有意", "検定", "差があるとは言えない"])
    expect(bench.textContent).not.toContain(w);
});

it("AC-c53edb33 AC-07b2e778: 「題材ごと」を押すと、その実行の題材 × 何回目の行を cases のとおりに出す", async () => {
  const cases = [
    {
      case_id: "case-a",
      repeat: 1,
      trials: [
        {
          flow: "known-flow",
          result: "passed",
          reason: null,
          cost_usd: 0.5,
          duration_seconds: 30,
          limit_rework_count: 1,
        },
        {
          flow: "other",
          result: "failed",
          reason: "フローが失敗で止まった",
          cost_usd: null,
          duration_seconds: null,
          limit_rework_count: null,
        },
      ],
    },
    {
      case_id: "case-b",
      repeat: 2,
      trials: [
        {
          flow: "known-flow",
          result: "cancelled",
          reason: null,
          cost_usd: 0,
          duration_seconds: 5,
          limit_rework_count: 0,
        },
      ],
    },
  ];
  const { bench, fakes } = await openBench({
    [resultsUrl("default")]: results([T_OLD]),
    "/api/v1/workspaces/alpha/benchmark/results?run=BM-1": results([], cases),
  });
  fireEvent.click(await within(bench).findByTestId("bench-cases-toggle"));
  const got = await within(bench).findAllByTestId("bench-case");
  expect(
    got.map((c) => [
      c.getAttribute("data-case"),
      c.getAttribute("data-repeat"),
    ]),
  ).toEqual([
    ["case-a", "1"],
    ["case-b", "2"],
  ]);
  const trials = within(got[0] as HTMLElement).getAllByTestId("bench-trial");
  expect(trials.map((t) => t.getAttribute("data-result"))).toEqual([
    "passed",
    "failed",
  ]);
  expect(trials[0]).toHaveTextContent("通過");
  expect(trials[1]).toHaveTextContent("未通過（フローが失敗で止まった）");
  expect(
    within(got[1] as HTMLElement).getByTestId("bench-trial"),
  ).toHaveTextContent("取り消し");
  expect(fakes.requests.some((r) => r.url.endsWith("results?run=BM-1"))).toBe(
    true,
  );
});
