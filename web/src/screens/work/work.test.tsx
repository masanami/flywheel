import { readFileSync } from "node:fs";
import { join } from "node:path";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type { Progress, TaskActivity } from "../../api/types.gen.ts";
import { stepLabel } from "../../labels.ts";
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
  issue_number: null as number | null,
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
        { id: "C-20", title: "最近の完了 20", cost_usd: 1, done_at: null },
        { id: "C-11", title: "最近の完了 11", cost_usd: 1, done_at: null },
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
    "最近の完了 20",
    "最近の完了 11",
  ]);
});

// #1734・#1752: 区分の見出しと件数の札の色。進行中＝AI の紫、停止＝停止の赤み、あなた待ち＝人の番の橙、
// 順番待ち＝無色、不明＝灰。5 つが互いに見分けられる。ステップの札は前提待ちの青を流用せず無色。
it("区分の見出しと件数の札は区分ごとの色の種類、ステップの札は無色", async () => {
  const root = await open([
    row("C-1", { step: { id: "quality", attempt: 1, other_running_tasks: 0 } }),
    row("C-2", { category: "stopped" }),
    row("C-3", { category: "awaiting_human" }),
    row("C-4", { category: "queued" }),
    row("C-5", null),
  ]);
  await within(root).findByText("課題 C-1");
  const groups = Array.from(root.querySelectorAll("[data-work-category]"));
  const tones = Object.fromEntries(
    groups.map((g) => [
      g.getAttribute("data-work-category"),
      [
        g.querySelector(".work-heading")?.getAttribute("data-tone"),
        g.querySelector(".work-count.tag")?.getAttribute("data-tone"),
      ],
    ]),
  );
  expect(tones).toEqual({
    in_progress: ["ai", "ai"],
    stopped: ["stopped", "stopped"],
    awaiting_human: ["human", "human"],
    queued: ["plain", "plain"],
    unknown: ["unknown", "unknown"],
  });
  for (const step of root.querySelectorAll(".work-step.tag")) {
    expect(step).toHaveAttribute("data-tone", "plain");
  }
});

it("区分の見出しの色は状態色の変数で塗り、ステップの札は前提待ちの青を使わない", () => {
  const css = readFileSync(join(import.meta.dirname, "work.css"), "utf8");
  const rule = (selector: string) => {
    const at = css.indexOf(`${selector} {`);
    expect(at, selector).toBeGreaterThanOrEqual(0);
    return css.slice(at, css.indexOf("}", at));
  };
  expect(rule('.work-heading[data-tone="ai"]')).toContain("var(--st-ai)");
  expect(rule('.work-heading[data-tone="human"]')).toContain("var(--st-human)");
  expect(rule('.work-heading[data-tone="stopped"]')).toContain(
    "var(--st-stopped)",
  );
  expect(rule('.work-heading[data-tone="unknown"]')).toContain(
    "var(--st-unknown)",
  );
  expect(rule('.work-heading[data-tone="plain"]')).toContain(
    "var(--board-muted-fg)",
  );
  expect(css).not.toContain("--phase-blocked");
  // 件数の札は黒く塗らず、色の種類（.tag[data-tone]）の色を見せる
  expect(rule(".work-count")).not.toContain("--board-chip-active");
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
  expect(first).toHaveTextContent("品質検査（3 回目）");
  expect(first).toHaveTextContent("ほかに 2 タスクが進行中");
  // #1752: ステップの札と「ほかに n タスクが進行中」は別の要素。後者は札にせず補足の文。
  expect(first.querySelector(".work-step.tag")).toHaveTextContent(
    /^品質検査（3 回目）$/,
  );
  const others = first.querySelector(".work-others");
  expect(others).toHaveTextContent("ほかに 2 タスクが進行中");
  expect(others?.closest(".tag")).toBeNull();
  expect(first).toHaveTextContent("タスク 2 / 3");
  expect(first).toHaveTextContent("ひとこと C-1");
  // #1458 V4: 行は 1 行の並び（番号・題名・最新のひとこと・タスク数・ステップの札・補足）。理由は別の行にせず
  // 最新のひとことの先頭に置き、上限回復の時刻はステップの札の横に置く。
  const classes = (e: Element) =>
    Array.from(e.children, (c) => c.className.replace(/^tag /, ""));
  expect(classes(first)).toEqual([
    "work-id",
    "work-title",
    "work-latest",
    "work-side",
  ]);
  const side = first.querySelector(".work-side");
  expect(side && classes(side)).toEqual([
    "work-tasks",
    "work-step",
    "work-others",
  ]);
  const second = within(root).getByRole("link", { name: /課題 C-2/ });
  expect(second.querySelector(".work-reason")).toBeNull();
  expect(second.querySelector(".work-latest")).toHaveTextContent(
    /^使用量の上限・ひとこと C-2$/,
  );
  const resume = second.querySelector(".work-resume");
  expect(resume?.previousElementSibling).toHaveClass("work-step");
  expect(resume).toHaveTextContent("上限回復（自動再開なし）");
  expect(resume?.querySelector("time")).toHaveAttribute(
    "datetime",
    "2026-12-06T04:00:00Z",
  );
  const third = within(root).getByRole("link", { name: /課題 C-3/ });
  expect(third).toHaveTextContent("予算");
  expect(third.querySelector("time")).toBeNull();
  expect(third.querySelector(".work-resume")).toBeNull();
  expect(third).not.toHaveTextContent("タスク 0");
  const fourth = within(root).getByRole("link", { name: /課題 C-4/ });
  expect(fourth).toHaveTextContent("future-reason");
  expect(fourth).toHaveTextContent("constructor");
  expect(fourth).not.toHaveTextContent("回目");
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

it("共有ステップ表は実フローの識別を訳し、未知識別は原文を返す", () => {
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
  expect(stepLabel("constructor")).toBe("constructor");
  expect(stepLabel("custom-stage")).toBe("custom-stage");
});

it("エージェント切り替え時に以前の行・最近の完了を見せず、読めない一覧を0件にしない", async () => {
  const root = await open(
    [row("C-1", {})],
    {
      challenges: [],
      recent_done: [
        { id: "C-9", title: "alpha 完了", cost_usd: 1, done_at: null },
      ],
    },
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
          recent_done: completed
            ? [{ id: "C-2", title: "完了の課題", cost_usd: 1, done_at: null }]
            : [],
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

// #1458 V4: 試作 v8 の仕事の状態の行（v8.css の .v8-row・.v8-h）。区分の箱（.card）は残す。
it("区分の見出しは語の直後に件数の丸、説明の「?」は見出しの右端に置く", async () => {
  const root = await open([
    row("C-1", {}),
    row("C-2", { category: "stopped" }),
  ]);
  await within(root).findByText("課題 C-1");
  const stopped = root.querySelector('[data-work-category="stopped"]');
  expect(stopped).toHaveClass("card");
  const heading = stopped?.querySelector(".work-heading");
  const label = heading?.firstElementChild;
  expect(label).toHaveClass("work-heading-label");
  expect(label).toHaveTextContent(/^停止1$/);
  expect(label?.lastElementChild).toHaveClass("work-count");
  expect(heading?.lastElementChild).toHaveClass("work-help");
  expect(heading?.querySelector(".work-help summary")).toHaveTextContent(
    /^\?$/,
  );
});

it("行は flex の 1 行で、番号は等幅の小さな灰、題名は太字、最新のひとことは 1 行で省略、ホバーは淡い橙", () => {
  const css = readFileSync(join(import.meta.dirname, "work.css"), "utf8");
  const rule = (selector: string) => {
    const at = css.indexOf(`${selector} {`);
    expect(at, selector).toBeGreaterThanOrEqual(0);
    return css.slice(at, css.indexOf("}", at));
  };
  const rowRule = rule(".work-row");
  expect(rowRule).toContain("display: flex");
  expect(rowRule).toContain("var(--radius-lg)");
  expect(rowRule).not.toContain("border-top");
  expect(rule(".work-row:hover")).toContain("var(--st-human-bg)");
  const id = rule(".work-id");
  expect(id).toContain("monospace");
  expect(id).toContain("var(--text-sm)");
  const title = rule(".work-title");
  expect(title).toContain("font-weight: 700");
  expect(title).toContain("var(--text-base)");
  const latest = rule(".work-latest");
  expect(latest).toContain("var(--text-sm)");
  expect(latest).toContain("text-overflow: ellipsis");
  expect(latest).toContain("white-space: nowrap");
  expect(rule(".work-side")).toContain("margin-inline-start: auto");
  // 件数は丸い塗り。地は区分の色、文字は箱の地の色（ライトでもダークでも読める）
  const count = rule(".work-count");
  expect(count).toContain("var(--radius-pill)");
  expect(count).toContain("var(--work-tone)");
  expect(count).toContain("var(--board-card-bg)");
  expect(rule(".work-help summary")).toContain("var(--radius-round)");
});

it("#1777: 行の番号は取り込み元の Issue の番号（無ければ課題の番号）、最近の完了は完了の日時と使った額を出す", async () => {
  const root = await open(
    [
      { ...row("C-1", {}), issue_number: 1491 },
      { ...row("C-2", {}), issue_number: null },
    ],
    {
      challenges: [],
      recent_done: [
        {
          id: "C-3",
          title: "済んだ課題",
          status: "done",
          cost_usd: 15.3,
          done_at: "2026-12-04T03:00:00.000Z",
        },
        {
          id: "C-4",
          title: "古い課題",
          status: "done",
          cost_usd: 0,
          done_at: null,
        },
      ],
    },
  );
  const ids = [...root.querySelectorAll(".work-row .work-id")].map(
    (e) => e.textContent,
  );
  expect(ids).toEqual(["#1491", "C-2"]);
  const metas = await within(root).findAllByTestId("recent-meta");
  expect(metas[0]?.textContent).toMatch(
    /^12\/04 \d\d:\d\d・使った額 15\.3 USD$/,
  );
  expect(metas[0]?.querySelector("time")?.getAttribute("datetime")).toBe(
    "2026-12-04T03:00:00.000Z",
  );
  // 完了の時刻が記録に無い課題は日時を出さない（更新の時刻などで埋めない）。
  expect(metas[1]?.textContent).toBe("使った額 0 USD");
  expect(within(root).getByRole("link", { name: "済んだ課題" })).toBeTruthy();
});
