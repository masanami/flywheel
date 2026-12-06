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
  installFakes(bodies);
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
  return { change };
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
