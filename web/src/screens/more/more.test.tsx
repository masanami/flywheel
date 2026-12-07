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

it("走っていないとき、状態・使った額（前のサイクルの費用の合計）・最後に終わった理由を出す", async () => {
  const { root } = await open({
    [`${P}/cycle`]: cycleBody({
      costs: [
        { cost_usd: 1.5, kind: "run", role: null },
        { cost_usd: 2, kind: "judgment", role: "j1" },
      ],
      last_end_reason: "budget",
      last_ended_at: "2026-10-17T01:00:00Z",
      last_started_at: "2026-10-17T00:50:00Z",
    }),
  });
  await waitFor(() =>
    expect(within(root).getByTestId("more-cycle-spent")).toHaveTextContent(
      "3.5 USD",
    ),
  );
  expect(within(root).getByTestId("cycle-state")).toHaveAttribute(
    "data-cycle-state",
    "idle",
  );
  expect(
    within(root).getByTestId("more-cycle-end-reason"),
  ).not.toHaveTextContent("まだありません");
});

it("走っているとき、使った額はこのサイクルの費用になり、「サイクルを止める」を押すと止める口へ送る", async () => {
  let stopped = false;
  const { root, requests } = await open({
    [`${P}/cycle`]: () =>
      new Response(
        JSON.stringify(
          cycleBody({
            state: "running",
            running: { ...RUNNING, stop_requested: stopped },
          }),
        ),
      ),
    [`POST ${P}/cycle/stop`]: () => {
      stopped = true;
      return new Response(
        JSON.stringify({ cycle_id: "Y-1", requested: true, running: true }),
      );
    },
  });
  await waitFor(() =>
    expect(within(root).getByTestId("more-cycle-spent")).toHaveTextContent(
      "6.5 USD",
    ),
  );
  fireEvent.click(
    await within(root).findByRole("button", { name: "サイクルを止める" }),
  );
  expect(
    await within(root).findByTestId("cycle-stop-requested"),
  ).toBeInTheDocument();
  expect(requests.some((r) => r.url === `${P}/cycle/stop`)).toBe(true);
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
