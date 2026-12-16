import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import { CYCLE_END_REASON_CODES, type Notice } from "../api/types.gen.ts";
import { nhBase } from "../testing/agents.tsx";
import { FakeEventSource, fixtures, installFakes } from "../testing/fakes.ts";
import { TOAST_MS, isSticky } from "./Toasts.tsx";

// 画面の隅の知らせ（トースト）。#1563

const cycleEnded = (reason: string, at: string) => ({
  added_count: null,
  at,
  challenge_id: null,
  challenge_title: null,
  cycle_id: "Y-1",
  end_reason: reason,
  kind: "cycle_ended",
  origin: null,
  task_id: null,
  task_title: null,
});

async function openWith(initial: unknown[]) {
  const bodies = fixtures();
  const path = "/api/v1/workspaces/alpha/notices";
  let current = initial;
  let fleet: Record<string, unknown[]> = {};
  bodies[path] = () => new Response(JSON.stringify({ notices: current }));
  bodies["/api/v1/needs-human"] = () =>
    new Response(
      JSON.stringify({
        unreadable_workspaces: [],
        workspaces: ["alpha", "beta"].map((name) => ({
          name,
          needs_human: { ...nhBase, challenges: fleet[name] ?? [] },
        })),
      }),
    );
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes(bodies);
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByRole("heading", { name: /^あなた待ち/ });
  const change = async (next: unknown[]) => {
    current = next;
    await act(async () => {
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      });
    });
  };
  // 横断のあなた待ち（人まで上がった待ち）の計画の承認待ちの課題を、エージェントごとに差し替えて読み直させる。
  const changeFleet = async (next: Record<string, unknown[]>) => {
    fleet = next;
    await act(async () => {
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      });
    });
  };
  return { change, changeFleet, bodies, requests };
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("#1563 条件④: 開いた時点で既にあった知らせはトーストにならない", async () => {
  await openWith([cycleEnded("interrupted", "2026-12-01T00:00:00Z")]);
  await new Promise((r) => setTimeout(r, 50));
  expect(screen.queryByTestId("toast")).toBeNull();
});

it("#1563 条件②: 異常で終わった知らせは時間が経っても消えず、× で閉じられる", async () => {
  const old = cycleEnded("settled", "2026-12-01T00:00:00Z");
  const { change } = await openWith([old]);
  vi.useFakeTimers({ shouldAdvanceTime: true });
  await change([cycleEnded("interrupted", "2026-12-02T00:00:00Z"), old]);
  const toast = await screen.findByTestId("toast");
  expect(toast.dataset.sticky).toBe("true");
  await act(async () => {
    vi.advanceTimersByTime(TOAST_MS * 5);
  });
  expect(screen.getByTestId("toast")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
  expect(screen.queryByTestId("toast")).toBeNull();
});

const old = cycleEnded("settled", "2026-12-01T00:00:00Z");

async function go(hash: string) {
  await act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

const plan = (id: string, title: string) => ({
  id,
  status: "awaiting_plan_approval",
  status_label: "計画の承認待ち",
  title,
});

// S2: 人まで上がった待ちの増加はトーストになる。見ていないエージェントの分も出て、TOAST_MS で消える。
it("S2: 別のエージェントの待ちが増えると、見ていなくてもトーストが出て、TOAST_MS で消える。文と行き先は通知と同じ", async () => {
  const { changeFleet } = await openWith([old]);
  vi.useFakeTimers({ shouldAdvanceTime: true });
  await changeFleet({ beta: [plan("C-7", "ベータの課題")] });
  const toast = await screen.findByTestId("toast");
  expect(toast.dataset.sticky).toBe("false");
  expect(toast).toHaveTextContent("あなた待ち: 計画の承認");
  expect(toast).toHaveTextContent("ベータの課題");
  expect(toast).toHaveTextContent("beta");
  expect(within(toast).getByRole("link")).toHaveAttribute(
    "href",
    "#/a/beta/challenges/C-7",
  );
  await act(async () => {
    vi.advanceTimersByTime(TOAST_MS - 1000);
  });
  expect(screen.getByTestId("toast")).toBeInTheDocument();
  await act(async () => {
    vi.advanceTimersByTime(1100);
  });
  await waitFor(() => expect(screen.queryByTestId("toast")).toBeNull());
});

it("S2: 変わらない読み直しではトーストが出ない。1 回の読み直しで 2 件増えると、トーストは 1 つで件数を含む", async () => {
  const { changeFleet } = await openWith([old]);
  await changeFleet({ alpha: [plan("C-1", "一つ目")] });
  await screen.findByTestId("toast");
  fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
  await changeFleet({ alpha: [plan("C-1", "一つ目")] });
  expect(screen.queryByTestId("toast")).toBeNull();
  await changeFleet({
    alpha: [plan("C-1", "一つ目"), plan("C-2", "二つ目")],
    beta: [plan("C-3", "三つ目")],
  });
  const toasts = await screen.findAllByTestId("toast");
  expect(toasts).toHaveLength(1);
  expect(toasts[0]).toHaveTextContent("あなた待ちが 2 件増えました");
});

it("S2: 待ちのトーストは、エージェントを切り替えても消えず、TOAST_MS で消える", async () => {
  const { changeFleet } = await openWith([old]);
  vi.useFakeTimers({ shouldAdvanceTime: true });
  await changeFleet({ beta: [plan("C-7", "ベータの課題")] });
  await screen.findByTestId("toast");
  await go("#/a/beta/waiting");
  expect(screen.getByTestId("toast")).toBeInTheDocument();
  await act(async () => {
    vi.advanceTimersByTime(TOAST_MS + 10);
  });
  await waitFor(() => expect(screen.queryByTestId("toast")).toBeNull());
});

// S2: 進みの知らせ（タスクの追加・main マージ・ふつうに終わったサイクル・supervisor_escalated）はトーストにしない。
it.each([
  ["task_added", { kind: "task_added", challenge_id: "C-1", added_count: 2 }],
  ["released", { kind: "released", challenge_id: "C-1" }],
  [
    "supervisor_escalated",
    { kind: "supervisor_escalated", challenge_id: "C-1" },
  ],
  ["cycle_ended（settled）", { kind: "cycle_ended", end_reason: "settled" }],
  ["cycle_ended（stopped）", { kind: "cycle_ended", end_reason: "stopped" }],
])("S2: %s の知らせはトーストにならない", async (_, partial) => {
  const { change } = await openWith([old]);
  const extra = { ...cycleEnded("", "2026-12-02T00:00:00Z"), ...partial };
  await change([extra, old]);
  // 続けて止まったサイクルの知らせを足し、それだけがトーストになる（読み直しが届いていることの確認）
  await change([cycleEnded("interrupted", "2026-12-03T00:00:00Z"), extra, old]);
  const toasts = await screen.findAllByTestId("toast");
  expect(toasts).toHaveLength(1);
  expect(toasts[0]?.dataset.sticky).toBe("true");
});

it.each(["rate_limited", "interrupted"])(
  "%s: #1635: 止まったサイクルのトーストは、別のエージェントを見ている間は隠れ、戻ると再び出る。閉じると戻らない",
  async (reason) => {
    const { change } = await openWith([old]);
    await change([cycleEnded(reason, "2026-12-02T00:00:00Z"), old]);
    await screen.findByTestId("toast");
    await go("#/a/beta/waiting");
    expect(screen.queryByTestId("toast")).toBeNull();
    await go("#/a/alpha/waiting");
    const back = await screen.findAllByTestId("toast");
    expect(back).toHaveLength(1);
    expect(back[0]?.dataset.sticky).toBe("true");
    fireEvent.click(back[0]?.querySelector("button") as HTMLButtonElement);
    await go("#/a/beta/waiting");
    await go("#/a/alpha/waiting");
    expect(screen.queryByTestId("toast")).toBeNull();
  },
);

it("#1635: 状態が ok から外れている間は隠し、ok に戻ると自動で消さないトーストが再び出る", async () => {
  const { change, bodies } = await openWith([old]);
  await change([cycleEnded("interrupted", "2026-12-02T00:00:00Z"), old]);
  await screen.findByTestId("toast");
  const setState = async (state: string) => {
    bodies["/api/v1/workspaces"] = {
      workspaces: [{ error: null, name: "alpha", path: "/w/alpha", state }],
    };
    await change([cycleEnded("interrupted", "2026-12-02T00:00:00Z"), old]);
  };
  await setState("error");
  await waitFor(() => expect(screen.queryByTestId("toast")).toBeNull());
  await setState("ok");
  expect(await screen.findByTestId("toast")).toBeInTheDocument();
});

it("#1635: 知らせは、1 回の変化で 1 回だけ読む（トースト・対話の欄・あなた待ちの冒頭で共有する）", async () => {
  const { change, requests } = await openWith([old]);
  await go("#/a/alpha/waiting");
  await screen.findByRole("heading", { level: 2, name: /^あなた待ち/ });
  const reads = () =>
    requests.filter((r) => r.url === "/api/v1/workspaces/alpha/notices").length;
  const before = reads();
  await change([cycleEnded("interrupted", "2026-12-02T00:00:00Z"), old]);
  await screen.findByTestId("toast");
  expect(reads() - before).toBe(1);
});

// #1771: 知らせは対話の欄に積まず、試作 v8 の .st-toast の形で、画面の右下（対話の欄の手前）に出す。
it("#1771: トーストは「知らせ」の札・閉じるボタン・読み上げ（aria-live）を持ち、本文の列の右下（対話の欄の手前）に出る", async () => {
  const { change } = await openWith([old]);
  await change([cycleEnded("interrupted", "2026-12-02T00:00:00Z"), old]);
  const toast = await screen.findByTestId("toast");
  const list = screen.getByTestId("toasts");
  expect(list).toHaveAttribute("aria-live", "polite");
  expect(toast).toHaveTextContent(/^知らせ/);
  expect(toast).toHaveTextContent("サイクルが終わりました（中断された）。");
  expect(within(toast).getByRole("button", { name: "閉じる" })).toBeVisible();
  // 本文の列の中に置き、対話の欄に重ならない
  expect(list.closest(".shell-column")).not.toBeNull();
  expect(screen.getByTestId("chat-panel")).not.toContainElement(list);
  const css = readFileSync(
    join(import.meta.dirname, "../screens/shell/shell.css"),
    "utf8",
  );
  const rule = (selector: string) => {
    const at = css.indexOf(`\n${selector} {`);
    return at < 0 ? "" : css.slice(at, css.indexOf("}", at));
  };
  expect(rule(".toasts")).toMatch(/position:\s*absolute/);
  expect(rule(".toasts")).toMatch(/right:\s*var\(--space-5\)/);
  expect(rule(".toasts")).toMatch(/bottom:\s*var\(--space-5\)/);
  expect(rule(".toast")).toMatch(/border-radius:\s*var\(--radius-lg\)/);
  expect(rule(".toast")).toMatch(/border:\s*1px solid var\(--board-border\)/);
  expect(rule(".toast")).toMatch(/font-size:\s*var\(--text-md\)/);
});

// #1776（オーナーの決定 2026-12-08）: サイクルが止まった知らせ（費用の上限・利用の上限・進まなくなった・エラー・中断）は
// 閉じるまで残す。ふつうに終わった知らせ（進められるものが無くなった・止めた）は数秒で消える。
it("#1776・S3: 閉じるまで残すのは、人の一覧に上がらない止まり（利用の上限・中断）だけ", () => {
  const sticky = Object.fromEntries(
    CYCLE_END_REASON_CODES.map((r) => [
      r,
      isSticky(cycleEnded(r, "2026-12-02T00:00:00Z") as Notice),
    ]),
  );
  expect(sticky).toEqual({
    settled: false,
    budget: false,
    stopped: false,
    rate_limited: true,
    stalled: false,
    error: false,
    interrupted: true,
  });
});

it.each(["rate_limited", "interrupted"])(
  "%s: #1776: 止まった知らせは時間が経っても消えず、× で閉じられる",
  async (reason) => {
    const old = cycleEnded("settled", "2026-12-01T00:00:00Z");
    const { change } = await openWith([old]);
    vi.useFakeTimers({ shouldAdvanceTime: true });
    await change([cycleEnded(reason, "2026-12-02T00:00:00Z"), old]);
    const toast = await screen.findByTestId("toast");
    expect(toast.dataset.sticky).toBe("true");
    await act(async () => {
      vi.advanceTimersByTime(TOAST_MS * 5);
    });
    expect(screen.getByTestId("toast")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
    expect(screen.queryByTestId("toast")).toBeNull();
  },
);
