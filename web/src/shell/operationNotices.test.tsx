import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { type ReactNode, useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { OperationNotice } from "../api/types.gen.ts";
import { useHoldAnswer } from "../parts/HoldOptions.tsx";
import { installFakes } from "../testing/fakes.ts";
import { Toasts } from "./Toasts.tsx";
import {
  OPERATION_TOAST_MS,
  OperationNoticesProvider,
  useOperationNotices,
} from "./operationNotices.tsx";

// 判断の操作の知らせ（右下）。docs/features/operation-feedback.md 機能要件 4・5。

const notice = (over: Partial<OperationNotice> = {}): OperationNotice => ({
  done: "「X」の計画を承認しました。",
  next: "実装を始めます。",
  needs_start: "",
  warnings: [],
  ...over,
});
const SETTING =
  "サイクルを自動で始めない設定なので、この操作だけでは進みません。";
const setting = (title: string, over: Partial<OperationNotice> = {}) =>
  notice({
    done: `「${title}」の計画を承認しました。`,
    next: SETTING,
    needs_start: "setting",
    ...over,
  });

let reports: ReturnType<typeof useOperationNotices> | null = null;
function Probe() {
  reports = useOperationNotices();
  return null;
}
const report = (agent: string, n: OperationNotice) =>
  act(() => reports?.report(agent, n));

function mount(extra?: ReactNode) {
  return render(
    <OperationNoticesProvider>
      <Probe />
      <Toasts agentName="alpha" waitingAdded={null} />
      {extra}
    </OperationNoticesProvider>,
  );
}
const texts = () =>
  screen.queryAllByTestId("operation-text").map((e) => e.textContent);

beforeEach(() => {
  vi.useFakeTimers();
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  reports = null;
  for (const m of document.head.querySelectorAll("meta[name=flywheel-csrf]"))
    m.remove();
});

it("受け付けた知らせは「何をどうしたか」と「次にどうなるか」をつなげて出し、6 秒で消える（AC-4cf79300・AC-935698c4）", async () => {
  mount();
  await report("alpha", notice());
  expect(texts()).toEqual(["「X」の計画を承認しました。実装を始めます。"]);
  expect(screen.getByTestId("toast").dataset.sticky).toBe("false");
  act(() => vi.advanceTimersByTime(OPERATION_TOAST_MS - 1));
  expect(texts()).toHaveLength(1);
  act(() => vi.advanceTimersByTime(1));
  expect(texts()).toHaveLength(0);
});

it("続けて操作すると、操作ごとに 1 つずつ出る", async () => {
  mount();
  await report("alpha", notice({ done: "「A」の計画を承認しました。" }));
  await report("alpha", notice({ done: "「B」の計画を却下しました。" }));
  expect(texts()).toEqual([
    "「A」の計画を承認しました。実装を始めます。",
    "「B」の計画を却下しました。実装を始めます。",
  ]);
});

it("警告があれば閉じるまで残り、× で閉じられる（AC-efc69da7・AC-2e168a88）", async () => {
  mount();
  await report(
    "alpha",
    notice({
      done: "「X」の完了を差し戻しました。",
      next: "",
      warnings: ["実行中の main マージ（OP-3）は止めていません。"],
    }),
  );
  expect(screen.getByTestId("operation-warning")).toHaveTextContent("OP-3");
  const toast = screen.getByTestId("toast");
  expect(toast.dataset.sticky).toBe("true");
  act(() => vi.advanceTimersByTime(OPERATION_TOAST_MS * 10));
  expect(screen.getByTestId("toast")).toBeInTheDocument();
  fireEvent.click(within(toast).getByRole("button", { name: "閉じる" }));
  expect(screen.queryByTestId("toast")).toBeNull();
});

it("進まない知らせは、ボタンと設定の画面へのリンクを持ち、閉じるまで残る（AC-9d751dc5・AC-25f7abc9）", async () => {
  mount();
  await report("alpha", setting("X"));
  expect(texts()).toEqual([`「X」の計画を承認しました。${SETTING}`]);
  expect(screen.getByTestId("toast").dataset.sticky).toBe("true");
  expect(
    screen.getByRole("button", { name: "サイクルを回す" }),
  ).toBeInTheDocument();
  expect(screen.getByTestId("operation-settings-link")).toHaveAttribute(
    "href",
    "#/a/alpha/settings",
  );
  act(() => vi.advanceTimersByTime(OPERATION_TOAST_MS * 10));
  expect(texts()).toHaveLength(1);
});

it("進まない知らせはエージェントごとに 1 つにまとまり、最新の文と「ほか N 件」になる。×で閉じると数えを捨てる（AC-21168945・AC-afeedc26）", async () => {
  mount();
  await report("alpha", setting("A"));
  expect(screen.queryByTestId("operation-more")).toBeNull();
  await report("alpha", setting("B"));
  await report("alpha", setting("C"));
  expect(texts()).toEqual([`「C」の計画を承認しました。${SETTING}`]);
  expect(screen.getByTestId("operation-more")).toHaveTextContent("ほか 2 件");
  // 別のエージェントは別の知らせ
  await report("beta", setting("D"));
  expect(screen.getAllByTestId("toast")).toHaveLength(2);
  expect(
    screen
      .getAllByTestId("operation-settings-link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["#/a/alpha/settings", "#/a/beta/settings"]);
  fireEvent.click(
    within(screen.getAllByTestId("toast")[0] as HTMLElement).getByRole(
      "button",
      { name: "閉じる" },
    ),
  );
  await report("alpha", setting("E"));
  const alpha = screen
    .getAllByTestId("toast")
    .find((t) => t.textContent?.includes("「E」"));
  expect(alpha).toBeDefined();
  expect(
    within(alpha as HTMLElement).queryByTestId("operation-more"),
  ).toBeNull();
});

it("まとめる間も、警告の文は消さずに残る", async () => {
  mount();
  await report("alpha", setting("A", { warnings: ["警告 1"] }));
  await report("alpha", setting("B", { warnings: ["警告 2"] }));
  expect(
    screen.getAllByTestId("operation-warning").map((w) => w.textContent),
  ).toEqual(["警告 1", "警告 2"]);
});

it("サイクルを始められなかった知らせ（unavailable）はボタンを持ち、設定へのリンクは出さず、まとめない", async () => {
  mount();
  const unavailable = (title: string) =>
    notice({
      done: `「${title}」の計画を承認しました。`,
      next: "サイクルを始められませんでした。",
      needs_start: "unavailable",
    });
  await report("alpha", unavailable("A"));
  await report("alpha", unavailable("B"));
  expect(screen.getAllByTestId("toast")).toHaveLength(2);
  expect(
    screen.getAllByRole("button", { name: "サイクルを回す" }),
  ).toHaveLength(2);
  expect(screen.queryByTestId("operation-settings-link")).toBeNull();
  expect(screen.queryByTestId("operation-more")).toBeNull();
  for (const t of screen.getAllByTestId("toast"))
    expect(t.dataset.sticky).toBe("true");
});

function startFakes(res: () => Response) {
  return installFakes({ "POST /api/v1/workspaces/alpha/cycle": res });
}
const started = {
  cycle: { reason: "started", started: true },
  sides: [{ side: "plan", cycle: { reason: "started", started: true } }],
};

it("「サイクルを回す」は押している間「送っています」になり、始まったら同じ知らせが「サイクルを始めました。」に替わって 6 秒で消える（AC-9e6d2992）", async () => {
  let resolve: (r: Response) => void = () => {};
  const { requests } = startFakes(
    () =>
      new Promise<Response>((r) => {
        resolve = r;
      }) as unknown as Response,
  );
  mount();
  await report("alpha", setting("X"));
  fireEvent.click(screen.getByRole("button", { name: "サイクルを回す" }));
  const busy = screen.getByRole("button", { name: "送っています" });
  expect(busy).toBeDisabled();
  fireEvent.click(busy);
  await act(async () => resolve(Response.json(started)));
  expect(texts()).toEqual(["サイクルを始めました。"]);
  expect(screen.queryByTestId("operation-start")).toBeNull();
  expect(screen.queryByTestId("operation-settings-link")).toBeNull();
  expect(
    requests.filter((r) => r.url === "/api/v1/workspaces/alpha/cycle"),
  ).toHaveLength(1);
  act(() => vi.advanceTimersByTime(OPERATION_TOAST_MS));
  expect(texts()).toHaveLength(0);
});

it("操作をしたエージェントのサイクルを始める", async () => {
  const { requests } = installFakes({
    "POST /api/v1/workspaces/beta/cycle": started,
  });
  mount();
  await report("beta", setting("X"));
  fireEvent.click(screen.getByRole("button", { name: "サイクルを回す" }));
  await act(async () => {});
  expect(requests.map((r) => r.url)).toEqual(["/api/v1/workspaces/beta/cycle"]);
});

it("始められなかったときは理由を同じ知らせに出し、もう一度押せる（AC-7e198491）", async () => {
  let fail = true;
  startFakes(() =>
    fail
      ? Response.json(
          {
            error: { code: "cycle_start_failed", message: "設定を読めません" },
          },
          { status: 500 },
        )
      : Response.json(started),
  );
  mount();
  await report("alpha", setting("X"));
  fireEvent.click(screen.getByRole("button", { name: "サイクルを回す" }));
  await act(async () => {});
  const error = screen.getByTestId("operation-error");
  expect(error).toHaveTextContent("サイクルを始められませんでした。");
  expect(error).toHaveTextContent("設定を読めません");
  expect(screen.getAllByTestId("toast")).toHaveLength(1);
  act(() => vi.advanceTimersByTime(OPERATION_TOAST_MS * 5));
  expect(screen.getByTestId("toast")).toBeInTheDocument();
  fail = false;
  fireEvent.click(screen.getByRole("button", { name: "サイクルを回す" }));
  await act(async () => {});
  expect(texts()).toEqual(["サイクルを始めました。"]);
});

it.each([
  [
    "すでに走っている",
    {
      cycle: { reason: "already_running", started: false },
      sides: [
        { side: "plan", cycle: { reason: "already_running", started: false } },
      ],
    },
    "走っているサイクルが続きを進めます。",
  ],
  [
    "進められるものが無い",
    { cycle: { reason: "no_work", started: false }, sides: [] },
    "いま進められるものが無いので、サイクルは始めていません。",
  ],
])(
  "「サイクルを回す」の結果が「%s」のときは、その場合の文に替えて 6 秒で消す",
  async (_, body, text) => {
    startFakes(() => Response.json(body));
    mount();
    await report("alpha", setting("X"));
    fireEvent.click(screen.getByRole("button", { name: "サイクルを回す" }));
    await act(async () => {});
    expect(texts()).toEqual([text]);
    act(() => vi.advanceTimersByTime(OPERATION_TOAST_MS));
    expect(texts()).toHaveLength(0);
  },
);

it("押した部品が応答の前に外れても、受け付けた知らせは出る（問いへの回答）", async () => {
  let resolve: (r: Response) => void = () => {};
  installFakes({
    "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-1/answer": () =>
      new Promise<Response>((r) => {
        resolve = r;
      }) as unknown as Response,
  });
  function Answerer() {
    const state = useHoldAnswer("alpha", "C-1", () => {});
    return (
      <button type="button" onClick={() => void state.answer("H-1", "a", "c")}>
        答える
      </button>
    );
  }
  function Screen() {
    const [shown, setShown] = useState(true);
    return (
      <>
        {shown ? <Answerer /> : <p>別の画面</p>}
        <button type="button" onClick={() => setShown(false)}>
          移る
        </button>
      </>
    );
  }
  mount(<Screen />);
  fireEvent.click(screen.getByRole("button", { name: "答える" }));
  fireEvent.click(screen.getByRole("button", { name: "移る" }));
  expect(screen.getByText("別の画面")).toBeInTheDocument();
  await act(async () =>
    resolve(
      Response.json({
        cycle: { reason: "started", started: true },
        hold: {},
        notice: notice({
          done: "「X」の問いに「案A」で答えました。",
          next: "答えを踏まえて、続きを進めます。",
        }),
      }),
    ),
  );
  expect(texts()).toEqual([
    "「X」の問いに「案A」で答えました。答えを踏まえて、続きを進めます。",
  ]);
});

it("開始を求めている間に新しい操作がまとまったら、開始の結果で消さず、ボタンを残す", async () => {
  let resolve: (r: Response) => void = () => {};
  startFakes(
    () =>
      new Promise<Response>((r) => {
        resolve = r;
      }) as unknown as Response,
  );
  mount();
  await report("alpha", setting("A"));
  fireEvent.click(screen.getByRole("button", { name: "サイクルを回す" }));
  await report("alpha", setting("B"));
  await act(async () => resolve(Response.json(started)));
  expect(texts()).toEqual([`「B」の計画を承認しました。${SETTING}`]);
  expect(screen.getByRole("button", { name: "サイクルを回す" })).toBeEnabled();
  expect(screen.getByTestId("operation-agent")).toHaveTextContent("alpha");
});

// AC-5b0a8f74: 操作の知らせは、操作をしたタブにだけ出る（状態はそのタブのメモリにだけある）。
// 別のタブは、独立した 2 つの Provider と Toasts で表す。
it("AC-5b0a8f74: 片方の画面で操作の知らせを出しても、もう片方の画面には出ない", () => {
  let a: ReturnType<typeof useOperationNotices> | null = null;
  let b: ReturnType<typeof useOperationNotices> | null = null;
  const ProbeA = () => {
    a = useOperationNotices();
    return null;
  };
  const ProbeB = () => {
    b = useOperationNotices();
    return null;
  };
  render(
    <>
      <div data-testid="tab-a">
        <OperationNoticesProvider>
          <ProbeA />
          <Toasts agentName="alpha" waitingAdded={null} />
        </OperationNoticesProvider>
      </div>
      <div data-testid="tab-b">
        <OperationNoticesProvider>
          <ProbeB />
          <Toasts agentName="alpha" waitingAdded={null} />
        </OperationNoticesProvider>
      </div>
    </>,
  );
  act(() => a?.report("alpha", notice()));
  expect(
    within(screen.getByTestId("tab-a")).getAllByTestId("operation-text"),
  ).toHaveLength(1);
  expect(
    within(screen.getByTestId("tab-b")).queryByTestId("operation-text"),
  ).toBeNull();
  expect(b).not.toBeNull();
});
