import { act, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import { resetReadLimiter } from "../../api/client.ts";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 「CI の結果待ち」の印（状況の waiting_external。画面では「AI が対応中」の「CI の完了待ち」）が、合図の後の読み直しで、
// リロードせずに付く・消える（AC-3434714c。docs/features/screen-refresh.md）。
// サーバは、GitHub の返事が来て PR のチェックの結果が変わると、変化の合図を出す。画面から見ると、その合図の後の
// 状況の読み取りが、別の中身を返す。ここでは、その読み取りの中身を差し替えて確かめる。

beforeEach(() => {
  window.location.hash = "#/a/alpha/waiting";
  resetReadLimiter(1000);
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const ciRegion = () => screen.queryByRole("region", { name: /AI が対応中/ });
const ciMark = () => {
  const region = ciRegion();
  return region ? within(region).queryByText("CI の完了待ち") : null;
};

it("AC-3434714c: 合図の後の読み直しで、「CI の結果待ち」の印が付き、消え、また付く（リロードしない）", async () => {
  let waitingExternal: { challenge_id: string }[] = [];
  let statusReads = 0;
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": {
      unreadable_workspaces: [],
      workspaces: [{ name: "alpha", needs_human: emptyStatus.needs_human }],
    },
    "/api/v1/workspaces/alpha/status": () => {
      statusReads++;
      return Response.json({
        ...emptyStatus,
        waiting_external: { challenges: waitingExternal },
      });
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  await waitFor(() => expect(statusReads).toBeGreaterThan(0));
  // 結果をまだ持っていない（印を付けない）状態で出ている
  expect(ciMark()).toBeNull();

  const signal = () =>
    act(async () =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );

  // 1. GitHub の返事が来て、検証中の課題が CI の結果待ちになった → 合図 → 印が付く
  waitingExternal = [{ challenge_id: "C-8" }];
  const before1 = statusReads;
  await signal();
  await waitFor(() => expect(ciMark()).not.toBeNull());
  expect(statusReads).toBeGreaterThan(before1);
  expect(within(ciRegion() as HTMLElement).getByRole("link")).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-8",
  );

  // 2. CI が終わって結果が変わった → 合図 → 印が消える
  waitingExternal = [];
  const before2 = statusReads;
  await signal();
  await waitFor(() => expect(ciMark()).toBeNull());
  expect(statusReads).toBeGreaterThan(before2);

  // 3. 別の課題が結果待ちになった → 合図 → また付く
  waitingExternal = [{ challenge_id: "C-9" }];
  await signal();
  await waitFor(() => expect(ciMark()).not.toBeNull());
  expect(within(ciRegion() as HTMLElement).getByRole("link")).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-9",
  );
});
