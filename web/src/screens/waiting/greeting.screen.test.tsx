import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

const NOW = new Date(2026, 11, 6, 9, 0);
const KEY = "flywheel.lastOpened.alpha";
const plan = {
  id: "C-2",
  title: "計画の課題",
  status: "awaiting_plan_approval",
};
const answer = { id: "C-1", title: "回答の課題", status: "awaiting_human" };

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
  localStorage.clear();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const stamp = (hoursAgo: number, keys: string[]) =>
  localStorage.setItem(
    KEY,
    JSON.stringify({ at: NOW.getTime() - hoursAgo * 3600_000, keys }),
  );

// 7 時間前に開いた後の要約は、その時刻より後に始まった実行だけを問い合わせる（絞るのは API 側）。
const RUNS_SINCE_LAST_OPENED = `/api/v1/workspaces/alpha/runs?since=${encodeURIComponent(
  new Date(NOW.getTime() - 7 * 3600_000).toISOString(),
)}`;

async function open(extra: Record<string, unknown> = {}) {
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": {
      unreadable_workspaces: [],
      workspaces: [
        {
          name: "alpha",
          needs_human: {
            ...emptyStatus.needs_human,
            challenges: [answer, plan],
          },
        },
      ],
    },
    "/api/v1/workspaces/alpha/challenges": {
      challenges: [
        { ...answer, card: { progress: { category: "stopped" } } },
        {
          id: "C-9",
          title: "止まり",
          status: "in_progress",
          card: { progress: { category: "stopped" } },
        },
      ],
    },
    "/api/v1/workspaces/alpha/notices": {
      notices: [
        {
          kind: "released",
          at: new Date(NOW.getTime() - 3600_000).toISOString(),
        },
      ],
    },
    [RUNS_SINCE_LAST_OPENED]: {
      runs: [
        {
          started_at: new Date(NOW.getTime() - 3600_000).toISOString(),
          cost_usd: 1.25,
        },
      ],
    },
    ...extra,
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
}

it("1 時間以上空いたら挨拶と要約を出し、閉じると次に 1 時間以上空くまで出ない", async () => {
  stamp(7, ["answer:C-1"]);
  await open();
  const g = await screen.findByTestId("waiting-greeting");
  expect(g).toHaveTextContent("おはようございます");
  expect(g).toHaveTextContent("7 時間ぶり");
  expect(g).toHaveTextContent("あなた待ちが 1 件増えました");
  expect(g).toHaveTextContent("main マージ 1 件");
  expect(g).toHaveTextContent("停止中 2 件");
  expect(g).toHaveTextContent("この間に使った額 1.25 USD");
  // 開いた時点では更新しない
  expect(JSON.parse(localStorage.getItem(KEY) as string).at).toBe(
    NOW.getTime() - 7 * 3600_000,
  );
  fireEvent.click(screen.getByRole("button", { name: "閉じる" }));
  expect(screen.queryByTestId("waiting-greeting")).toBeNull();
  expect(JSON.parse(localStorage.getItem(KEY) as string).at).toBe(
    NOW.getTime(),
  );
  expect(JSON.parse(localStorage.getItem(KEY) as string).keys).toEqual([
    "answer:C-1",
    "plan:C-2",
  ]); // 並びは識別の昇順
});

it("経過が 1 時間未満なら出さない", async () => {
  stamp(0.5, []);
  await open();
  expect(screen.queryByTestId("waiting-greeting")).toBeNull();
  expect(screen.getByTestId("waiting-screen")).toBeInTheDocument();
});

it("初めて開いた（保存が無い）ときは出さない", async () => {
  await open();
  expect(screen.queryByTestId("waiting-greeting")).toBeNull();
  expect(screen.getByTestId("waiting-screen")).toBeInTheDocument();
});

it("ほかの画面へ移って離れたときも時刻を保存する", async () => {
  stamp(7, []);
  await open();
  expect(JSON.parse(localStorage.getItem(KEY) as string).keys).toEqual([]);
  await act(async () => {
    window.location.hash = "#/a/alpha/work";
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(JSON.parse(localStorage.getItem(KEY) as string).keys).toEqual([
    "answer:C-1",
    "plan:C-2",
  ]);
});

it("画面を離れたとき（タブが隠れたとき・ページを閉じるとき）に時刻と行の識別を保存する", async () => {
  await open();
  expect(localStorage.getItem(KEY)).toBeNull();
  vi.setSystemTime(new Date(NOW.getTime() + 1000));
  vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
  expect(JSON.parse(localStorage.getItem(KEY) as string)).toEqual({
    at: NOW.getTime() + 1000,
    keys: ["answer:C-1", "plan:C-2"],
  });
  localStorage.clear();
  act(() => {
    window.dispatchEvent(new Event("pagehide"));
  });
  expect(localStorage.getItem(KEY)).not.toBeNull();
});

it("ブラウザの保存が使えなくても、見出しも要約も出さず画面は壊れない", async () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new Error("denied");
  });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("denied");
  });
  await open();
  expect(screen.queryByTestId("waiting-greeting")).toBeNull();
  expect(screen.getByTestId("waiting-screen")).toBeInTheDocument();
  act(() => {
    window.dispatchEvent(new Event("pagehide"));
  });
});
