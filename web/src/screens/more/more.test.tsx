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
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";
import { MORE_LEAD } from "./words.ts";

// 「その他」の画面: サイクルの状態と操作・手動の取り込み・いまの画面への行き先。値は架空のもの。

const P = "/api/v1/workspaces/alpha";

const RUNNING = {
  active_runs: 1,
  budget_usd: 20,
  max_parallel_runs: 3,
  rounds: 2,
  spent_usd: 6.5,
  started_at: "2026-10-17T02:00:00Z",
  stop_requested: false,
  trigger: "ui",
  watching: [],
};

const cycleBody = (over: Record<string, unknown> = {}) => ({
  costs: [],
  last_end_reason: null,
  last_ended_at: null,
  last_result: null,
  last_started_at: null,
  running: null,
  state: "idle",
  ...over,
});

const ingestItem = {
  children: [],
  external_key: "o/r#7",
  number: 7,
  parent_challenge_id: null,
  parent_external_key: null,
  repo: "o/r",
  title: "取り込み元 7",
  url: "https://example.invalid/7",
};

async function open(extra: Record<string, unknown> = {}) {
  window.location.hash = "#/a/alpha/other";
  const f = installFakes({
    ...fixtures(),
    [`${P}/cycle`]: cycleBody(),
    [`${P}/status?ingestable=true`]: {
      ...emptyStatus,
      ingestable: { error: null, items: [ingestItem] },
    },
    ...extra,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const root = await screen.findByTestId("more-screen");
  return { root, ...f };
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("冒頭に、日常では使わない画面である旨を出す", async () => {
  const { root } = await open();
  expect(within(root).getByTestId("more-lead")).toHaveTextContent(MORE_LEAD);
});

const idleSide = (side: string, over: Record<string, unknown> = {}) => ({
  last_end_reason: null,
  last_ended_at: null,
  last_result: null,
  last_spent_usd: 0,
  last_started_at: null,
  running: null,
  side,
  state: "idle",
  ...over,
});

const budget = (over: Record<string, unknown> = {}) => ({
  halted_by: null,
  limit_usd: 300,
  reserved_usd: 0,
  spent_usd: 0,
  ...over,
});

const sideRow = (root: HTMLElement, side: string) =>
  within(root).getByTestId(`cycle-side-${side}`);

it("S4e-2: 走っていないとき、計画の側・実行の側の行に、状態・使った額（最後に終わったサイクルの額）・最後に終わった理由を出し、止めるボタンは出さない", async () => {
  const { root } = await open({
    [`${P}/cycle`]: cycleBody({
      shared_budget: budget(),
      sides: [
        idleSide("plan"),
        idleSide("exec", {
          last_end_reason: "budget",
          last_ended_at: "2026-10-17T01:00:00Z",
          last_spent_usd: 3.5,
        }),
      ],
    }),
  });
  await waitFor(() =>
    expect(sideRow(root, "exec")).toHaveTextContent("3.5 USD"),
  );
  const plan = sideRow(root, "plan");
  const exec = sideRow(root, "exec");
  expect(within(plan).getByRole("rowheader")).toHaveTextContent("計画の側");
  expect(within(exec).getByRole("rowheader")).toHaveTextContent("実行の側");
  expect(within(plan).getByTestId("cycle-side-state")).toHaveTextContent(
    "走っていない",
  );
  expect(within(plan).getByTestId("cycle-side-spent")).toHaveTextContent(
    "0 USD",
  );
  expect(within(plan).getByTestId("cycle-side-end-reason")).toHaveTextContent(
    "まだありません",
  );
  expect(within(exec).getByTestId("cycle-side-end-reason")).toHaveTextContent(
    "費用の上限に達した",
  );
  expect(within(root).queryByRole("button", { name: /を止める$/ })).toBeNull();
  // 走っている側が無いときは、共有の上限の額だけを出す。
  expect(within(root).getByTestId("cycle-shared-budget")).toHaveTextContent(
    "300 USD",
  );
  expect(within(root).getByTestId("cycle-shared-budget")).not.toHaveTextContent(
    "/",
  );
  expect(within(root).queryByTestId("cycle-halted")).toBeNull();
});

it("S4e-2: 走っている側の行だけに止めるボタンが出て、押すとその側を指定して止める口へ送り、その側に止める指示を出した旨が出る", async () => {
  let stopped = false;
  const { root, requests } = await open({
    [`${P}/cycle`]: () =>
      new Response(
        JSON.stringify(
          cycleBody({
            state: "running",
            running: { ...RUNNING, stop_requested: stopped },
            shared_budget: budget({ spent_usd: 7.75, reserved_usd: 0.5 }),
            sides: [
              idleSide("plan", {
                state: "running",
                running: { ...RUNNING, spent_usd: 1.25 },
                last_spent_usd: 9,
              }),
              idleSide("exec", {
                state: "running",
                running: { ...RUNNING, stop_requested: stopped },
              }),
            ],
          }),
        ),
      ),
    [`POST ${P}/cycle/stop`]: () => {
      stopped = true;
      return new Response(
        JSON.stringify({ cycle_id: "Y-2", requested: true, running: true }),
      );
    },
  });
  await waitFor(() =>
    expect(
      within(sideRow(root, "exec")).getByTestId("cycle-side-spent"),
    ).toHaveTextContent("6.5 USD"),
  );
  // 走っている側の使った額は、いまのサイクルの額（最後に終わった額ではない）。
  expect(
    within(sideRow(root, "plan")).getByTestId("cycle-side-spent"),
  ).toHaveTextContent("1.25 USD");
  expect(
    within(sideRow(root, "plan")).getByTestId("cycle-side-state"),
  ).toHaveTextContent("実行中");
  // 共有の上限: 開いている側の合計と上限、予約があれば予約も出す。
  const shared = within(root).getByTestId("cycle-shared-budget");
  expect(shared).toHaveTextContent("7.75 / 300 USD");
  expect(shared).toHaveTextContent("予約 0.5 USD");
  expect(root).toHaveTextContent("費用の上限（すべての側で共有）");
  fireEvent.click(
    within(sideRow(root, "exec")).getByRole("button", {
      name: "実行の側を止める",
    }),
  );
  expect(
    await within(sideRow(root, "exec")).findByTestId("cycle-stop-requested"),
  ).toBeInTheDocument();
  const stop = requests.find((r) => r.url === `${P}/cycle/stop`);
  expect(stop?.body).toBe(JSON.stringify({ side: "exec" }));
  // もう片方の側の止めるボタンは残る。
  expect(
    within(sideRow(root, "plan")).getByRole("button", {
      name: "計画の側を止める",
    }),
  ).toBeEnabled();
});

it("S4e-2: 共有の上限に当たった印があれば、その理由と、どの側も新しく始めない旨を出す", async () => {
  const { root } = await open({
    [`${P}/cycle`]: cycleBody({
      shared_budget: budget({ halted_by: "rate_limited" }),
      sides: [idleSide("plan"), idleSide("exec"), idleSide("retro")],
    }),
  });
  expect(await within(root).findByTestId("cycle-halted")).toHaveTextContent(
    "利用上限に達したため、どの側も新しい実行を始めません",
  );
});

const sideRowIds = (root: HTMLElement) =>
  within(root)
    .getAllByTestId(/^cycle-side-(plan|exec|retro)$/)
    .map((el) => el.getAttribute("data-testid"));

it("振り返り: 計画の側・実行の側の下に 3 行目を出し、状態・最後に終わったサイクルの額と理由を出して、走っていなければ止めるボタンは出さない", async () => {
  const { root } = await open({
    [`${P}/cycle`]: cycleBody({
      shared_budget: budget(),
      sides: [
        idleSide("plan"),
        idleSide("exec"),
        idleSide("retro", {
          last_end_reason: "settled",
          last_ended_at: "2026-10-17T01:00:00Z",
          last_spent_usd: 2.5,
        }),
      ],
    }),
  });
  await waitFor(() =>
    expect(sideRow(root, "retro")).toHaveTextContent("2.5 USD"),
  );
  expect(sideRowIds(root)).toEqual([
    "cycle-side-plan",
    "cycle-side-exec",
    "cycle-side-retro",
  ]);
  const retro = sideRow(root, "retro");
  expect(within(retro).getByRole("rowheader")).toHaveTextContent(
    "振り返りの側",
  );
  expect(within(retro).getByTestId("cycle-side-state")).toHaveTextContent(
    "走っていない",
  );
  expect(within(retro).getByTestId("cycle-side-end-reason")).toHaveTextContent(
    "進められるものが無くなった",
  );
  expect(within(retro).queryByRole("button")).toBeNull();
});

it("振り返り: 走っている間は止めるボタンが出て、押すと振り返りの側だけを指定して止める口へ送る。共有の上限は API の合計をそのまま出す", async () => {
  let stopped = false;
  const running = (spent: number, over: Record<string, unknown> = {}) => ({
    state: "running",
    running: { ...RUNNING, spent_usd: spent, ...over },
  });
  const { root, requests } = await open({
    [`${P}/cycle`]: () =>
      new Response(
        JSON.stringify(
          cycleBody({
            state: "running",
            running: RUNNING,
            // 画面が側の額を足し直していないことを見るため、側の合計（8.5）と違う値にする。
            shared_budget: budget({ spent_usd: 9.1 }),
            sides: [
              idleSide("plan", running(1.25)),
              idleSide("exec", running(6.5)),
              idleSide("retro", {
                ...running(0.75, { stop_requested: stopped }),
                last_spent_usd: 9,
              }),
            ],
          }),
        ),
      ),
    [`POST ${P}/cycle/stop`]: () => {
      stopped = true;
      return new Response(
        JSON.stringify({ cycle_id: "Y-3", requested: true, running: true }),
      );
    },
  });
  await waitFor(() =>
    expect(
      within(sideRow(root, "retro")).getByTestId("cycle-side-spent"),
    ).toHaveTextContent("0.75 USD"),
  );
  expect(within(root).getByTestId("cycle-shared-budget")).toHaveTextContent(
    "9.1 / 300 USD",
  );
  fireEvent.click(
    within(sideRow(root, "retro")).getByRole("button", {
      name: "振り返りの側を止める",
    }),
  );
  expect(
    await within(sideRow(root, "retro")).findByTestId("cycle-stop-requested"),
  ).toBeInTheDocument();
  expect(
    requests.filter((r) => r.url === `${P}/cycle/stop`).map((r) => r.body),
  ).toEqual([JSON.stringify({ side: "retro" })]);
  for (const [side, name] of [
    ["plan", "計画の側を止める"],
    ["exec", "実行の側を止める"],
  ] as const) {
    expect(
      within(sideRow(root, side)).getByRole("button", { name }),
    ).toBeEnabled();
  }
});

it("振り返り: API に振り返りの側の要素が無い（古いサーバ）ときは、3 行目を出さない", async () => {
  const { root } = await open({
    [`${P}/cycle`]: cycleBody({
      shared_budget: budget(),
      sides: [idleSide("plan"), idleSide("exec")],
    }),
  });
  await within(root).findByTestId("cycle-shared-budget");
  expect(sideRowIds(root)).toEqual(["cycle-side-plan", "cycle-side-exec"]);
});

it("「サイクルを回す」は、進められるものがあり走っていないときだけ押せて、押すとサイクルを始める口へ送る", async () => {
  const withWork = {
    ...emptyStatus,
    cycle_work: { ...emptyStatus.cycle_work, total: 2 },
  };
  const { root, requests } = await open({
    [`${P}/status`]: withWork,
    [`POST ${P}/cycle`]: {
      cycle: { reason: "started", side: "plan", started: true },
      sides: [
        {
          cycle: { reason: "started", side: "plan", started: true },
          side: "plan",
        },
      ],
    },
  });
  const btn = await within(root).findByRole("button", {
    name: "サイクルを回す",
  });
  await waitFor(() => expect(btn).toBeEnabled());
  fireEvent.click(btn);
  expect(await within(root).findByText("サイクルを始めました。")).toBeTruthy();
  expect(
    requests.some((r) => r.method === "POST" && r.url === `${P}/cycle`),
  ).toBe(true);
});

it("進められるものが無いとき、「サイクルを回す」は押せない", async () => {
  const { root } = await open();
  expect(
    await within(root).findByRole("button", { name: "サイクルを回す" }),
  ).toBeDisabled();
});

it("取り込める Issue の一覧が出て、選んで「取り込む」と取り込みの口へ送り、一覧を読み直す", async () => {
  const { root, requests } = await open({
    [`POST ${P}/ingest`]: {
      cycle: { reason: "started", started: true },
      ingested: [{ challenge_id: "C-77", children: 0, external_key: "o/r#7" }],
      list_failed_repos: [],
      unresolved_sources: [],
    },
  });
  await within(root).findByTestId("ingestable-list");
  fireEvent.click(
    within(root).getByRole("checkbox", { name: "取り込む: 取り込み元 7" }),
  );
  fireEvent.click(within(root).getByTestId("ingest-button"));
  const done = await within(root).findByTestId("ingest-done");
  expect(
    within(done).getByRole("link", { name: "取り込み元 7" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-77");
  const ingestCalls = () =>
    requests.filter((r) => r.url.includes("ingestable=true"));
  await waitFor(() => expect(ingestCalls()).toHaveLength(2));
  fireEvent.click(within(root).getByRole("button", { name: "読み直す" }));
  await waitFor(() => expect(ingestCalls()).toHaveLength(3));
});

it("「すべて」への行き先がある（消した古い画面への行き先は無い）", async () => {
  const { root } = await open();
  const nav = within(root).getByRole("navigation", { name: "ほかの画面" });
  expect(
    within(nav)
      .getAllByRole("link")
      .map((a) => [a.textContent, a.getAttribute("href")]),
  ).toEqual([["すべて", "#/all"]]);
});

// #1776: 試作 v8（more.html）に寄せる。題名は「その他・手動の操作」、サイクルの側は 1 つの表
// （列: 側・状態・受け持つもの・使った額・最後に終わった理由・止める）。
it("#1776: 題名は「その他・手動の操作」で、サイクルの側を 1 つの表に並べる", async () => {
  const { root } = await open({
    [`${P}/cycle`]: cycleBody({
      state: "running",
      running: RUNNING,
      shared_budget: budget(),
      sides: [
        idleSide("plan", { state: "running", running: RUNNING }),
        idleSide("exec", {
          last_end_reason: "budget",
          last_ended_at: "2026-10-17T01:00:00Z",
        }),
        idleSide("retro", { state: "stale" }),
      ],
    }),
  });
  expect(
    within(root).getByRole("heading", { level: 2, name: "その他・手動の操作" }),
  ).toBeInTheDocument();
  const table = await within(root).findByRole("table", {
    name: "サイクルの状態",
  });
  expect(
    within(table)
      .getAllByRole("columnheader")
      .map((h) => h.textContent),
  ).toEqual([
    "側",
    "状態",
    "受け持つもの",
    "使った額",
    "最後に終わった理由",
    "止める",
  ]);
  expect(
    within(table)
      .getAllByRole("rowheader")
      .map((h) => h.textContent),
  ).toEqual(["計画の側", "実行の側", "振り返りの側"]);
  expect(sideRow(root, "plan").tagName).toBe("TR");
  expect(sideRow(root, "plan")).toHaveTextContent("取り込み・分類・計画");
  expect(sideRow(root, "exec")).toHaveTextContent(
    "委譲・完了の検証・main へのマージ",
  );
  expect(sideRow(root, "retro")).toHaveTextContent("学び・改修の提案");
  // 状態は札（Tag）。走っている側は動いている色、止まっているかもしれない側は誤りの色。
  const state = (side: string) =>
    within(sideRow(root, side)).getByTestId("cycle-side-state");
  expect(state("plan")).toHaveClass("tag");
  expect(state("plan").dataset.tone).toBe("live");
  expect(state("exec").dataset.tone).toBe("plain");
  expect(state("retro").dataset.tone).toBe("error");
  // 最後に終わった時刻は When（time 要素）で添える。
  const ended = within(sideRow(root, "exec"))
    .getByTestId("cycle-side-end-reason")
    .querySelector("time");
  expect(ended?.getAttribute("datetime")).toBe("2026-10-17T01:00:00Z");
  // 止めるボタンの見える字は「止める」、読み上げの名前は「<側>を止める」。
  const stop = within(sideRow(root, "plan")).getByRole("button", {
    name: "計画の側を止める",
  });
  expect(stop).toHaveTextContent(/^止める$/);
  expect(table.closest(".table-scroll")).not.toBeNull();
});
