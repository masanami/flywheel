import { act, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type { Progress, TaskActivity } from "../../api/types.gen.ts";
import { isKnownStep, stepLabel } from "../../labels.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

const base: Progress = {
  category: "in_progress",
  ai_blocked: false,
  ai_handling: false,
  planning: false,
  queued_reason: null,
  stop_reason: null,
  resume_at: null,
  tasks_done: null,
  tasks_total: null,
  step: null,
};
const row = (
  id: string,
  progress: Partial<Progress> | null,
  status = "in_progress",
) => ({
  id,
  title: `課題 ${id}`,
  status,
  card: {
    state: status,
    headline: `ひとこと ${id}`,
    modifiers: [] as string[],
    activity: null as TaskActivity | null,
    next_human_actions: [],
    progress: progress === null ? null : { ...base, ...progress },
  },
});

async function open(
  cards: ReturnType<typeof row>[],
  tree: unknown = { challenges: [], recent_done: [] },
  extra: Record<string, unknown> = {},
) {
  window.location.hash = "#/a/alpha/work";
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/challenges": { challenges: cards },
    "/api/v1/workspaces/alpha/tree": tree,
    "/api/v1/workspaces/beta/tree": { challenges: [], recent_done: [] },
    ...extra,
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  return screen.findByTestId("work-screen");
}

afterEach(() => vi.unstubAllGlobals());

it("区分は API の順と値を保ち、欠落・未知の区分は不明、対象外と最近の完了は別掲する", async () => {
  const root = await open(
    [
      row("C-3", { category: "queued" }),
      row("C-2", {}),
      row("C-1", {}),
      row("C-2", {}),
      row("C-4", { category: "stopped" }),
      row("C-5", { category: "awaiting_human" }),
      row("C-6", null),
      row("C-7", { category: "future" }),
      row("C-8", { category: null, planning: true }),
      row("C-9", { category: null, ai_blocked: true }),
      row(
        "C-10",
        { category: "awaiting_human" },
        "awaiting_completion_approval",
      ),
      row("C-11", {}, "done"),
      row("C-12", {}, "withdrawn"),
    ],
    {
      challenges: [],
      recent_done: [
        { id: "C-20", title: "最近の完了 20" },
        { id: "C-11", title: "最近の完了 11" },
      ],
    },
  );
  await within(root).findByText("課題 C-1");
  const groups = root.querySelectorAll("[data-work-category]");
  expect(
    Array.from(groups, (g) => g.getAttribute("data-work-category")),
  ).toEqual(["in_progress", "stopped", "awaiting_human", "queued", "unknown"]);
  expect(
    Array.from(groups, (g) =>
      Array.from(g.querySelectorAll("[data-work-id]"), (r) =>
        r.getAttribute("data-work-id"),
      ),
    ),
  ).toEqual([["C-2", "C-1"], ["C-4"], ["C-5"], ["C-3"], ["C-6", "C-7"]]);
  expect(
    Array.from(groups, (g) => g.querySelector(".work-count")?.textContent),
  ).toEqual(["2", "1", "1", "1", "2"]);
  expect(root).toHaveTextContent("AI が計画を作っているもの 1 件");
  expect(root).toHaveTextContent("完了確認を待っているもの 1 件");
  expect(root).toHaveTextContent("AI からは進めないもの 1 件");
  expect(root).toHaveTextContent("状態を読めません");
  const done = await within(root).findByTestId("work-recent");
  expect(done).toHaveTextContent("完了 2 件");
  expect(Array.from(done.querySelectorAll("a"), (a) => a.textContent)).toEqual([
    "C-20 最近の完了 20",
    "C-11 最近の完了 11",
  ]);
});

it("ステップ・試行・他の実行数・タスク数と停止理由は取得した値だけ出す", async () => {
  const root = await open([
    row("C-1", {
      tasks_done: 2,
      tasks_total: 3,
      step: { id: "quality", attempt: 3, other_running_tasks: 2 },
    }),
    row("C-2", {
      category: "stopped",
      stop_reason: "rate_limited",
      resume_at: "2026-12-06T04:00:00Z",
    }),
    row("C-3", {
      category: "stopped",
      stop_reason: "budget",
      resume_at: "invalid",
    }),
    row("C-4", {
      category: "stopped",
      stop_reason: "future-reason",
      step: { id: "constructor", attempt: 1, other_running_tasks: 0 },
    }),
  ]);
  const first = await within(root).findByRole("link", { name: /課題 C-1/ });
  expect(first).toHaveAttribute("href", "#/a/alpha/challenges/C-1");
  expect(first).toHaveTextContent("品質検査の3回目");
  expect(first).toHaveTextContent("他 2 タスク実行中");
  expect(first).toHaveTextContent("タスク 2 / 3");
  expect(first).toHaveTextContent("ひとこと C-1");
  const second = within(root).getByRole("link", { name: /課題 C-2/ });
  expect(second).toHaveTextContent("使用量の上限");
  expect(second).toHaveTextContent("上限回復（自動再開なし）");
  expect(second.querySelector("time")).toHaveAttribute(
    "datetime",
    "2026-12-06T04:00:00Z",
  );
  const third = within(root).getByRole("link", { name: /課題 C-3/ });
  expect(third).toHaveTextContent("予算");
  expect(third.querySelector("time")).toBeNull();
  expect(third).not.toHaveTextContent("タスク 0");
  const fourth = within(root).getByRole("link", { name: /課題 C-4/ });
  expect(fourth).toHaveTextContent("future-reason");
  expect(fourth).toHaveTextContent("constructor");
  expect(
    root.querySelector("button, input, select, textarea, a details"),
  ).toBeNull();
});

it("最近の完了が読み取れない場合、偽の完了件数を出さない", async () => {
  const root = await open(
    [row("C-1", {})],
    () => new Response("{}", { status: 500 }),
  );
  await within(root).findByRole("alert");
  expect(within(root).queryByTestId("work-recent")).toBeNull();
  expect(await within(root).findByText("課題 C-1")).toBeVisible();
});

it("共有ステップ表は実フローの識別を訳し、未知識別は表示対象の判別とは別に原文を返す", () => {
  const ids = [
    "implement",
    "quality",
    "fix",
    "publish",
    "ci",
    "review",
    "respond",
    "human-merge",
  ];
  expect(ids.map(stepLabel)).toEqual([
    "実装",
    "品質検査",
    "修正",
    "PR作成",
    "CI",
    "レビュー",
    "指摘対応",
    "main マージ待ち",
  ]);
  expect(ids.every(isKnownStep)).toBe(true);
  expect(isKnownStep("constructor")).toBe(false);
  expect(stepLabel("constructor")).toBe("constructor");
  expect(isKnownStep("custom-stage")).toBe(false);
  expect(stepLabel("custom-stage")).toBe("custom-stage");
});

it("エージェント切り替え時に以前の行・最近の完了を見せず、読めない一覧を0件にしない", async () => {
  const root = await open(
    [row("C-1", {})],
    { challenges: [], recent_done: [{ id: "C-9", title: "alpha 完了" }] },
    {
      "/api/v1/workspaces/beta/challenges": () =>
        new Response("{}", { status: 500 }),
    },
  );
  await within(root).findByText("課題 C-1");
  await within(root).findByTestId("work-recent");
  // beta の一覧だけ失敗する。切り替え時にも後から応答が来ても alpha の値を使わない。
  await act(async () => {
    window.location.hash = "#/a/beta/work";
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() => {
    const beta = screen.getByTestId("work-screen");
    expect(beta.querySelector("[data-work-id]")).toBeNull();
    expect(beta.querySelector("[data-work-category]")).toBeNull();
    expect(beta).not.toHaveTextContent("alpha 完了");
    expect(within(beta).getByRole("alert")).toBeVisible();
  });
});

it("不明の理由には確認の途絶と有効な最終確認だけを添え、他のタスクの時刻を理由に流用しない", async () => {
  const lost = row("C-1", { category: "unknown" });
  lost.card.activity = {
    kind: "unconfirmed",
    confirmed_at: "2026-12-06T04:00:00Z",
    cycle_running: true,
  };
  const modifier = row("C-2", { category: "unknown" });
  modifier.card.modifiers = ["unresponsive"];
  modifier.card.activity = {
    kind: "machine_processing",
    confirmed_at: "2026-12-06T04:00:00Z",
    cycle_running: true,
  };
  const root = await open([lost, modifier]);
  const first = await within(root).findByRole("link", { name: /課題 C-1/ });
  expect(first).toHaveTextContent("確認が途絶えた");
  expect(first).toHaveTextContent(/最終確認 \d{2}:\d{2}/);
  const second = within(root).getByRole("link", { name: /課題 C-2/ });
  expect(second).toHaveTextContent("確認が途絶えた");
  expect(second).not.toHaveTextContent("最終確認");
});

it("最近の完了は選択中のエージェントの変化で読み直し、読み取り以外の要求は出さない", async () => {
  window.location.hash = "#/a/alpha/work";
  const tree = "/api/v1/workspaces/alpha/tree";
  let completed = false;
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/challenges": { challenges: [row("C-1", {})] },
    [tree]: () =>
      new Response(
        JSON.stringify({
          challenges: [],
          recent_done: completed ? [{ id: "C-2", title: "完了の課題" }] : [],
        }),
      ),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const recent = await screen.findByTestId("work-recent");
  expect(recent).toHaveTextContent("最近の完了 0 件");
  const reads = () => requests.filter((r) => r.url === tree).length;
  const before = reads();
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "beta",
    }),
  );
  expect(reads()).toBe(before);
  completed = true;
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(recent).toHaveTextContent("最近の完了 1 件"));
  expect(requests.every((r) => r.method === "GET")).toBe(true);
});
