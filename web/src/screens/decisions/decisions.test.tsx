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
import type { ProvisionalDecisionWithStatus } from "../../api/types.gen.ts";
import {
  FakeEventSource,
  type Recorded,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";
import { installNotification } from "../../testing/notification.ts";

// 「任せた判断」の画面（#/a/<名前>/decisions。仕様 §10・§13）。値は架空のもの。

const LIST = "/api/v1/workspaces/alpha/provisional-decisions?all=true";
const CONFIRM = "POST /api/v1/workspaces/alpha/provisional-decisions/confirm";
const correctUrl = (id: string) =>
  `POST /api/v1/workspaces/alpha/provisional-decisions/${id}/correct`;

const pd = (
  id: string,
  p: Partial<ProvisionalDecisionWithStatus> = {},
): ProvisionalDecisionWithStatus => ({
  alternatives: ["別の案"],
  basis: [],
  by_recommendation: false,
  challenge_id: "C-1",
  challenge_status: "in_progress",
  challenge_title: "予約の一覧を作る",
  confirmed_at: null,
  confirmed_method: null,
  confirmed_quote: null,
  confirmed_route: null,
  confirmed_session: null,
  correction_challenge_id: null,
  correction_effect: null,
  correction_text: null,
  decision: `決めたこと ${id}`,
  id,
  kind: "answer",
  question_index: 0,
  questions: [`問い ${id}`],
  reason: `理由 ${id}`,
  recorded_at: "2026-12-10T01:00:00.000Z",
  review_class: "review",
  status: "pending",
  summary: `要約 ${id}`,
  supervisor_action_id: 1,
  task_id: null,
  ...p,
});

const json = (status: number, body: unknown) => () =>
  new Response(JSON.stringify(body), { status });
const errBody = (code: string, message: string) => ({
  error: { code, message },
});

let requests: Recorded[] = [];
const posts = () => requests.filter((r) => r.method === "POST");
const listReads = () =>
  requests.filter((r) => r.method === "GET" && r.url === LIST);

async function open(
  rows: () => ProvisionalDecisionWithStatus[],
  extra: Record<string, unknown> = {},
  pending = 3,
) {
  window.location.hash = "#/a/alpha/decisions";
  const fakes = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/status": {
      ...emptyStatus,
      provisional_pending: pending,
    },
    [LIST]: () =>
      new Response(JSON.stringify({ provisional_decisions: rows() }), {
        status: 200,
      }),
    ...extra,
  });
  requests = fakes.requests;
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return screen.findByTestId("decisions-screen");
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-dd62a1d4: 上の帯に「任せた判断」と未確認の見てほしいものの件数が出て、押すと一覧が開く。あなた待ちの件数は変わらない", async () => {
  window.location.hash = "#/a/alpha/work";
  const notification = installNotification("granted");
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/status": {
      ...emptyStatus,
      provisional_pending: 3,
    },
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const nav = await screen.findByRole("navigation", { name: "画面" });
  const link = within(nav).getByRole("link", { name: "任せた判断" });
  expect(within(link).getByTestId("top-decisions-count")).toHaveTextContent(
    "3",
  );
  // AC-11a6454d: 見てほしいものがあっても、あなた待ちの件数は出ない（needs_human が空のまま）。
  expect(screen.queryByTestId("top-waiting-count")).toBeNull();
  // ブラウザの通知も出ない（あなた待ちが増えていない）。
  await act(() => new Promise((r) => setTimeout(r, 20)));
  expect(notification.created).toHaveLength(0);
  fireEvent.click(link);
  await waitFor(() => expect(window.location.hash).toBe("#/a/alpha/decisions"));
});

it("AC-dd62a1d4: 課題ごとに、最も古い未確認が古い順で並び、完了・取り下げの課題の分も出る。読み取りは ?all=true の 1 回だけ", async () => {
  const root = await open(() => [
    pd("PD-1", {
      challenge_id: "C-5",
      challenge_title: "新しい課題",
      recorded_at: "2026-12-12T01:00:00.000Z",
    }),
    pd("PD-2", {
      challenge_id: "C-2",
      challenge_title: "完了した課題",
      challenge_status: "done",
      recorded_at: "2026-12-10T01:00:00.000Z",
    }),
    pd("PD-3", {
      challenge_id: "C-9",
      challenge_title: "取り下げた課題",
      challenge_status: "withdrawn",
      recorded_at: "2026-12-11T01:00:00.000Z",
    }),
    pd("PD-4", {
      challenge_id: "C-5",
      challenge_title: "新しい課題",
      recorded_at: "2026-12-09T01:00:00.000Z",
      status: "confirmed",
    }),
  ]);
  const groups = await within(root).findAllByTestId("decision-group");
  expect(groups.map((g) => g.getAttribute("data-challenge-id"))).toEqual([
    "C-2",
    "C-9",
    "C-5",
  ]);
  expect(
    within(groups[0] as HTMLElement).getByTestId("decision-challenge-status"),
  ).toHaveTextContent("完了");
  expect(
    within(groups[1] as HTMLElement).getByTestId("decision-challenge-status"),
  ).toHaveTextContent("取り下げ");
  // 確かめ済みの行は出ない。
  expect(within(root).queryByText("要約 PD-4")).toBeNull();
  expect(listReads()).toHaveLength(1);
  expect(requests.some((r) => r.url.includes("challenge_id"))).toBe(false);
});

it("AC-465d11ee: 理由・ほかの案の記録が無い仮決めは、開くと記録が無いことが分かる", async () => {
  const root = await open(() => [pd("PD-1", { reason: "", alternatives: [] })]);
  const row = await within(root).findByTestId("decision-row");
  fireEvent.click(within(row).getByRole("button", { name: "PD-1 の中身" }));
  expect(within(row).getByTestId("decision-reason")).toHaveTextContent(
    "理由の記録はありません",
  );
  expect(within(row).getByTestId("decision-alternatives")).toHaveTextContent(
    "ほかの案の記録はありません",
  );
  expect(within(row).getByTestId("decision-questions")).toHaveTextContent(
    "問い PD-1",
  );
  expect(within(row).getByTestId("decision-decision")).toHaveTextContent(
    "決めたこと PD-1",
  );
});

it("AC-303b88b6: 記録だけのものは件数だけが出て、開くと中身が見える。認める・直すは置かない。見てほしいものが無い課題は下にまとまる", async () => {
  const root = await open(() => [
    pd("PD-1"),
    pd("PD-2", { review_class: "record_only", summary: "記録だけ PD-2" }),
    pd("PD-3", {
      challenge_id: "C-7",
      challenge_title: "記録だけの課題",
      review_class: "record_only",
      summary: "記録だけ PD-3",
    }),
  ]);
  const group = await within(root).findByTestId("decision-group");
  const rec = within(group).getByTestId("decision-record-only");
  expect(
    within(rec).getByTestId("decision-record-only-count"),
  ).toHaveTextContent("記録だけのもの: 1 件");
  expect(within(rec).queryByText("記録だけ PD-2")).toBeNull();
  fireEvent.click(within(rec).getByRole("button", { name: "開く" }));
  const row = within(rec).getByTestId("decision-row");
  expect(row).toHaveTextContent("記録だけ PD-2");
  expect(within(row).queryByRole("button", { name: "直す" })).toBeNull();
  // 見てほしいものが無い課題は一覧の下にまとめる。
  const only = within(root).getByTestId("decision-record-only-only");
  expect(
    within(only).getByTestId("decision-record-only-only-count"),
  ).toHaveTextContent("記録だけのもの: 1 件");
  expect(only).not.toHaveTextContent("記録だけの課題");
  fireEvent.click(
    within(only).getAllByRole("button", { name: "開く" })[0] as HTMLElement,
  );
  expect(only).toHaveTextContent("記録だけの課題");
  expect(
    within(root).queryByRole("button", { name: /認める/ })?.textContent,
  ).toBe("残りの 1 件をまとめて認める");
});

it("見てほしいものが 1 件も無ければ「確かめるものはありません」", async () => {
  const root = await open(
    () => [
      pd("PD-1", { status: "confirmed" }),
      pd("PD-2", { review_class: "record_only" }),
    ],
    {},
    0,
  );
  expect(await within(root).findByTestId("decisions-empty")).toHaveTextContent(
    "確かめるものはありません",
  );
  expect(screen.queryByTestId("top-decisions-count")).toBeNull();
});

it("AC-5255e996: まとめて認めるは、見せている見てほしいものの ID の組を送り、認めたら読み直す", async () => {
  let rows = [
    pd("PD-1"),
    pd("PD-2"),
    pd("PD-3", { review_class: "record_only" }),
  ];
  const root = await open(() => rows, {
    [CONFIRM]: (rec: Recorded) => {
      rows = rows.map((r) =>
        r.review_class === "review" ? { ...r, status: "confirmed" } : r,
      );
      expect(rec.body).toBeTruthy();
      return new Response(JSON.stringify({ provisional_decisions: [] }), {
        status: 200,
      });
    },
  });
  fireEvent.click(
    await within(root).findByRole("button", {
      name: "残りの 2 件をまとめて認める",
    }),
  );
  await within(root).findByTestId("decisions-empty");
  expect(posts()).toHaveLength(1);
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({
    challenge_id: "C-1",
    provisional_ids: ["PD-1", "PD-2"],
  });
  expect(posts()[0]?.headers["X-Flywheel-CSRF"]).toBeDefined();
});

it("AC-fe99cd5d: 組が違って 409 になったら、読み直して見直してもらい、自動ではやり直さない", async () => {
  let rows = [pd("PD-1")];
  const root = await open(() => rows, {
    [CONFIRM]: () => {
      rows = [pd("PD-1"), pd("PD-2")];
      return new Response(JSON.stringify(errBody("conflict", "変わりました")), {
        status: 409,
      });
    },
  });
  fireEvent.click(
    await within(root).findByRole("button", {
      name: "残りの 1 件をまとめて認める",
    }),
  );
  expect(await within(root).findByTestId("decision-note")).toHaveTextContent(
    "読み直したので",
  );
  await within(root).findByRole("button", {
    name: "残りの 2 件をまとめて認める",
  });
  expect(posts()).toHaveLength(1);
});

it("書きかけの直しがある課題では、まとめて認めるを押せず、理由が出る。消すと押せる", async () => {
  const root = await open(() => [pd("PD-1"), pd("PD-2")]);
  const rows = await within(root).findAllByTestId("decision-row");
  fireEvent.click(
    within(rows[0] as HTMLElement).getByRole("button", { name: "直す" }),
  );
  const area = within(rows[0] as HTMLElement).getByLabelText("直しの文");
  const all = within(root).getByRole("button", {
    name: "残りの 2 件をまとめて認める",
  });
  // 欄を開いただけ（空）では書きかけではない。
  expect(all).toBeEnabled();
  fireEvent.change(area, { target: { value: "こう直したい" } });
  expect(all).toBeDisabled();
  expect(
    within(root).getByTestId("decision-confirm-blocked"),
  ).toHaveTextContent("書きかけの直し");
  fireEvent.change(area, { target: { value: "" } });
  expect(all).toBeEnabled();
});

it("AC-48a420c2: 直しの文を送ると、課題の状態に応じた結果（計画の作り直し・新しい課題・記録だけ）が行に示される", async () => {
  const effects: Record<string, Partial<ProvisionalDecisionWithStatus>> = {
    "PD-1": { correction_effect: "replan" },
    "PD-2": {
      correction_effect: "new_challenge",
      correction_challenge_id: "C-77",
    },
    "PD-3": { correction_effect: "none" },
  };
  const rows = [pd("PD-1"), pd("PD-2"), pd("PD-3")];
  const root = await open(() => rows, {
    ...Object.fromEntries(
      Object.entries(effects).map(([id, e]) => [
        correctUrl(id),
        json(200, {
          provisional_decision: pd(id, {
            ...e,
            status: "corrected",
            correction_text: "直し",
          }),
        }),
      ]),
    ),
  });
  const send = async (id: string) => {
    const row = (await within(root).findAllByTestId("decision-row")).find(
      (r) => r.getAttribute("data-decision-id") === id,
    ) as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "直す" }));
    fireEvent.change(within(row).getByLabelText("直しの文"), {
      target: { value: "直し" },
    });
    fireEvent.click(
      within(row).getByRole("button", { name: "この直しを送る" }),
    );
    return row;
  };
  const r1 = await send("PD-1");
  await waitFor(() =>
    expect(within(r1).getByTestId("decision-outcome")).toHaveTextContent(
      "計画を作り直します",
    ),
  );
  const r2 = await send("PD-2");
  await waitFor(() =>
    expect(within(r2).getByTestId("decision-outcome")).toHaveTextContent(
      "新しい課題 C-77",
    ),
  );
  expect(within(r2).getByRole("link", { name: /C-77/ })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-77",
  );
  const r3 = await send("PD-3");
  await waitFor(() =>
    expect(within(r3).getByTestId("decision-outcome")).toHaveTextContent(
      "記録だけ",
    ),
  );
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({ text: "直し" });
  // 直した行には「直す」が残らない。
  expect(within(r1).queryByRole("button", { name: "直す" })).toBeNull();
});

it("AC-7cba367a: 直せない状態で断られたら、理由が行に出て、書いた文は残る。409 は読み直す（自動のやり直しは無い）", async () => {
  const root = await open(
    () => [pd("PD-1", { challenge_status: "awaiting_human" })],
    {
      [correctUrl("PD-1")]: json(
        409,
        errBody(
          "invalid_transition",
          "C-1 は対応待ちです。先に保留へ答えてください",
        ),
      ),
    },
  );
  const row = await within(root).findByTestId("decision-row");
  fireEvent.click(within(row).getByRole("button", { name: "直す" }));
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "書いた直し" },
  });
  const before = listReads().length;
  fireEvent.click(within(row).getByRole("button", { name: "この直しを送る" }));
  expect(await within(row).findByTestId("decision-error")).toHaveTextContent(
    "先に保留へ答えてください",
  );
  expect(within(row).getByLabelText("直しの文")).toHaveValue("書いた直し");
  await waitFor(() => expect(listReads().length).toBeGreaterThan(before));
  expect(posts()).toHaveLength(1);
});

it("AC-7cba367a: 作業している契約の実行があって 400 validation_failed で断られたら、理由が行に出て、書いた文は残り、自動で再送しない", async () => {
  const root = await open(() => [pd("PD-1")], {
    [correctUrl("PD-1")]: json(
      400,
      errBody(
        "validation_failed",
        "C-1 は契約の実行が作業中です。終わってから直してください",
      ),
    ),
  });
  const row = await within(root).findByTestId("decision-row");
  fireEvent.click(within(row).getByRole("button", { name: "直す" }));
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "書いた直し" },
  });
  fireEvent.click(within(row).getByRole("button", { name: "この直しを送る" }));
  expect(await within(row).findByTestId("decision-error")).toHaveTextContent(
    "契約の実行が作業中です",
  );
  expect(within(row).getByLabelText("直しの文")).toHaveValue("書いた直し");
  // 少し待っても、要求は 1 回のまま。
  await act(async () => {
    await new Promise((r) => setTimeout(r, 50));
  });
  expect(posts()).toHaveLength(1);
});

it("AC-7cba367a: 別の場所で先に確かめられていて 409 になっても、読み直しで行は消えず、断りの理由と書いた文が残る", async () => {
  let rows = [pd("PD-1")];
  const root = await open(() => rows, {
    [correctUrl("PD-1")]: () => {
      // 断った後の読み直しでは、すでに確かめ済みになっている。
      rows = [pd("PD-1", { status: "confirmed" })];
      return json(
        409,
        errBody("invalid_transition", "PD-1 はすでに確かめ済みです"),
      )();
    },
  });
  const row = await within(root).findByTestId("decision-row");
  fireEvent.click(within(row).getByRole("button", { name: "直す" }));
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "書いた直し" },
  });
  const before = listReads().length;
  fireEvent.click(within(row).getByRole("button", { name: "この直しを送る" }));
  await waitFor(() => expect(listReads().length).toBeGreaterThan(before));
  const kept = await within(root).findByTestId("decision-row");
  expect(within(kept).getByTestId("decision-error")).toHaveTextContent(
    "すでに確かめ済みです",
  );
  expect(within(kept).getByLabelText("直しの文")).toHaveValue("書いた直し");
  expect(posts()).toHaveLength(1);
});

it("AC-11a6454d: 開いた後に見てほしいものが増えても、あなた待ちの件数とブラウザの通知は変わらない", async () => {
  window.location.hash = "#/a/alpha/work";
  const notification = installNotification("granted");
  let pending = 0;
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/status": () =>
      new Response(
        JSON.stringify({ ...emptyStatus, provisional_pending: pending }),
        { status: 200 },
      ),
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const nav = await screen.findByRole("navigation", { name: "画面" });
  expect(screen.queryByTestId("top-waiting-count")).toBeNull();
  // 初回の取得の後に、仮決めだけが増える。
  pending = 3;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() =>
    expect(
      within(within(nav).getByRole("link", { name: "任せた判断" })).getByTestId(
        "top-decisions-count",
      ),
    ).toHaveTextContent("3"),
  );
  expect(screen.queryByTestId("top-waiting-count")).toBeNull();
  expect(notification.created).toHaveLength(0);
});
