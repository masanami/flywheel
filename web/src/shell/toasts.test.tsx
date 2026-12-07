import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import { FakeEventSource, fixtures, installFakes } from "../testing/fakes.ts";
import { TOAST_MS } from "./Toasts.tsx";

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
  bodies[path] = () => new Response(JSON.stringify({ notices: current }));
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
  return { change, bodies, requests };
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("#1563 条件④: 開いた時点で既にあった知らせはトーストにならない", async () => {
  await openWith([cycleEnded("error", "2026-12-01T00:00:00Z")]);
  await new Promise((r) => setTimeout(r, 50));
  expect(screen.queryByTestId("toast")).toBeNull();
});

it("#1563 条件②: 異常で終わった知らせは時間が経っても消えず、× で閉じられる", async () => {
  const old = cycleEnded("settled", "2026-12-01T00:00:00Z");
  const { change } = await openWith([old]);
  vi.useFakeTimers({ shouldAdvanceTime: true });
  await change([cycleEnded("error", "2026-12-02T00:00:00Z"), old]);
  const toast = await screen.findByTestId("toast");
  expect(toast.dataset.sticky).toBe("true");
  await act(async () => {
    vi.advanceTimersByTime(TOAST_MS * 5);
  });
  expect(screen.getByTestId("toast")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
  expect(screen.queryByTestId("toast")).toBeNull();
});

it("#1563 条件③: 正常な知らせは数秒で消える", async () => {
  const old = cycleEnded("settled", "2026-12-01T00:00:00Z");
  const { change } = await openWith([old]);
  vi.useFakeTimers({ shouldAdvanceTime: true });
  await change([cycleEnded("settled", "2026-12-02T00:00:00Z"), old]);
  const toast = await screen.findByTestId("toast");
  expect(toast.dataset.sticky).toBe("false");
  await act(async () => {
    vi.advanceTimersByTime(TOAST_MS + 10);
  });
  await waitFor(() => expect(screen.queryByTestId("toast")).toBeNull());
});

const old = cycleEnded("settled", "2026-12-01T00:00:00Z");

async function go(hash: string) {
  await act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

it("#1635: 自動で消さないトーストは、エージェントを切り替えても消えず、戻ると再び出る（自動で消える分は戻らない）", async () => {
  const { change } = await openWith([old]);
  await change([
    cycleEnded("settled", "2026-12-03T00:00:00Z"),
    cycleEnded("error", "2026-12-02T00:00:00Z"),
    old,
  ]);
  await waitFor(() => expect(screen.getAllByTestId("toast")).toHaveLength(2));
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
});

it("#1635: 状態が ok から外れている間は隠し、ok に戻ると自動で消さないトーストが再び出る", async () => {
  const { change, bodies } = await openWith([old]);
  await change([cycleEnded("error", "2026-12-02T00:00:00Z"), old]);
  await screen.findByTestId("toast");
  const setState = async (state: string) => {
    bodies["/api/v1/workspaces"] = {
      workspaces: [{ error: null, name: "alpha", path: "/w/alpha", state }],
    };
    await change([cycleEnded("error", "2026-12-02T00:00:00Z"), old]);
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
  await change([cycleEnded("settled", "2026-12-02T00:00:00Z"), old]);
  await screen.findByTestId("toast");
  expect(reads() - before).toBe(1);
});
