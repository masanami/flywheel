import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type {
  BeforeStartChange,
  BeforeStartMetricsResponse,
  BeforeStartSide,
} from "../../api/types.gen.ts";
import { LOADING_TEXT } from "../../labels.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 上のタブ「実績」の中の「着手まで」（docs/features/before-start-evaluation.md の「3.」「5.」）。値は架空のもの。

const URL_BS = "/api/v1/workspaces/alpha/before-start-metrics";
const URL_FLOWS = "/api/v1/workspaces/alpha/flows";
const URL_METRICS = "/api/v1/workspaces/alpha/flow-metrics";

const side = (
  count: number,
  good = 0,
  fair = 0,
  poor = 0,
  reasons: Partial<BeforeStartSide["reasons"]> = {},
): BeforeStartSide => ({
  answered: good + fair + poor,
  count,
  fair,
  good,
  poor,
  reasons: {
    hard_to_use: 0,
    not_enough: 0,
    too_much: 0,
    wrong_direction: 0,
    ...reasons,
  },
});

const change = (
  date: string,
  items: BeforeStartChange["items"] = [
    { kind: "flywheel_update", path: null, target: "planner" },
  ],
): BeforeStartChange => ({ date, items });

const CHANGES = [
  change("2026-12-19", [
    { kind: "flywheel_update", path: null, target: "planner" },
    { kind: "user_document", path: "CLAUDE.md", target: "chat" },
  ]),
  change("2026-12-12", [
    { kind: "user_document", path: "positions/harness.md", target: "planner" },
  ]),
  change("2026-12-03", [
    { kind: "agent_customized", path: null, target: "spec_draft" },
  ]),
];

const response = (
  selected: number,
  before: BeforeStartSide,
  after: BeforeStartSide,
): BeforeStartMetricsResponse => ({
  after,
  before,
  changes: CHANGES,
  selected: CHANGES[selected] ?? null,
});

const EMPTY: BeforeStartMetricsResponse = {
  after: null,
  before: null,
  changes: [],
  selected: null,
};

const FLOWS = { flow_connectors: [], primary_engine: "claude", flows: [] };
const METRICS = {
  definitions: {},
  filters: { flows: [], repos: [] },
  period: { since: null, until: null },
  versions: [],
};

async function open(
  bodies: Record<string, unknown>,
  hash = "#/a/alpha/flows?tab=compare",
) {
  window.location.hash = hash;
  const { requests } = installFakes({
    ...fixtures(),
    [URL_FLOWS]: FLOWS,
    [URL_METRICS]: METRICS,
    ...bodies,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return { requests, root: await screen.findByTestId("flows-screen") };
}
const bsCalls = (r: { url: string }[]) =>
  r.filter((x) => x.url.startsWith(URL_BS)).length;
const switchButtons = (root: HTMLElement) =>
  within(within(root).getByTestId("eval-switch")).getAllByRole("button");

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("AC-a5cb2f6a・AC-1855a913・AC-00d5f8dd: 「着手まで」「実装」の順で並び、?tab=compare だけでは「実装」が開き、実績の表がそのまま出る", async () => {
  const { root } = await open({ [URL_BS]: response(0, side(1), side(1)) });
  const buttons = switchButtons(root);
  expect(buttons.map((b) => b.textContent)).toEqual(["着手まで", "実装"]);
  expect(buttons.map((b) => b.getAttribute("aria-pressed"))).toEqual([
    "false",
    "true",
  ]);
  await within(root).findByTestId("flow-compare-empty");
  expect(within(root).queryByTestId("before-start")).toBeNull();
});

it("AC-d13a7609: 「着手まで」を選ぶと URL の問い合わせに残り、読み直しても開き、「実装」へ戻すと問い合わせから消える", async () => {
  const { root } = await open({ [URL_BS]: response(0, side(1), side(1)) });
  fireEvent.click(within(root).getByRole("button", { name: "着手まで" }));
  await within(root).findByTestId("before-start");
  expect(window.location.hash).toContain("tab=compare");
  expect(window.location.hash).toContain("eval=before-start");
  cleanup();
  vi.unstubAllGlobals();
  // 画面を読み直す
  const again = await open(
    { [URL_BS]: response(0, side(1), side(1)) },
    window.location.hash,
  );
  await within(again.root).findByTestId("before-start");
  fireEvent.click(within(again.root).getByRole("button", { name: "実装" }));
  await within(again.root).findByTestId("flow-compare-empty");
  expect(window.location.hash).not.toContain("eval=");
});

it("知らない値は「実装」として扱う", async () => {
  const { root } = await open(
    { [URL_BS]: response(0, side(1), side(1)) },
    "#/a/alpha/flows?tab=compare&eval=whatever",
  );
  await within(root).findByTestId("flow-compare-empty");
  expect(within(root).queryByTestId("before-start")).toBeNull();
});

it("AC-9aa4d5a8・AC-471b13e8・AC-f66b197e・AC-208ee272・AC-f0037856: 選ぶ欄は新しい順で、日付と何を変えたかを出し、はじめはいちばん新しい変更を選ぶ", async () => {
  const { root } = await open(
    { [URL_BS]: response(0, side(1), side(1)) },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const select = (await within(root).findByTestId(
    "before-start-select",
  )) as HTMLSelectElement;
  expect([...select.options].map((o) => o.textContent)).toEqual([
    "2026-12-19　計画の AI への指示（flywheel の更新）・対話の AI への指示（CLAUDE.md）",
    "2026-12-12　計画の AI への指示（positions/harness.md）",
    "2026-12-03　仕様の下書きのやり方（このエージェントで変えたもの）",
  ]);
  expect(select.value).toBe("2026-12-19");
  expect(within(root).getByRole("heading", { level: 3 }).textContent).toBe(
    "この変更の前と後を比べる",
  );
  expect(root.textContent).not.toContain("ワークスペース");
});

it("AC-be66b0ea・AC-d9ebc373・AC-29ebc09b: 件数が 9 件の側にだけ「件数が少なめ」が出て、10 件の側には出ない", async () => {
  const { root } = await open(
    { [URL_BS]: response(0, side(9), side(10)) },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  await within(root).findByTestId("before-start-counts");
  expect(
    within(root).getByTestId("before-start-count-before").textContent,
  ).toContain("9 件");
  expect(
    within(root).getByTestId("before-start-count-after").textContent,
  ).toContain("10 件");
  expect(within(root).getByTestId("before-start-few-before").textContent).toBe(
    " 件数が少なめ",
  );
  expect(within(root).queryByTestId("before-start-few-after")).toBeNull();
});

it("AC-1c424326・AC-23eeb68f・AC-c5c5cb8a・AC-00f37aa8: 3 件ずつの答えは各 33%、答えが 0 件の側は「—」。答えた件数と理由ごとの件数も出る", async () => {
  const { root } = await open(
    {
      [URL_BS]: response(
        0,
        side(12, 1, 1, 1, { too_much: 2, hard_to_use: 1 }),
        side(12),
      ),
    },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const table = await within(root).findByTestId("before-start-table");
  const cells = (id: string) =>
    [...within(table).getByTestId(id).querySelectorAll("td")].map(
      (c) => c.textContent,
    );
  expect(cells("before-start-row-good")).toEqual(["1 件（33%）", "0 件（—）"]);
  expect(cells("before-start-row-fair")).toEqual(["1 件（33%）", "0 件（—）"]);
  expect(cells("before-start-row-poor")).toEqual(["1 件（33%）", "0 件（—）"]);
  expect(cells("before-start-row-answered")).toEqual(["3 件", "0 件"]);
  expect(cells("before-start-row-reason-too_much")).toEqual(["2 件", "0 件"]);
  expect(cells("before-start-row-reason-not_enough")).toEqual(["0 件", "0 件"]);
  expect(cells("before-start-row-reason-wrong_direction")).toEqual([
    "0 件",
    "0 件",
  ]);
  expect(cells("before-start-row-reason-hard_to_use")).toEqual([
    "1 件",
    "0 件",
  ]);
  // 0 件の側は「0%」ではない。良い・悪いの色や総合の点数は出さない。
  expect(table.textContent).not.toContain("0%");
  expect(table.querySelector("[style], .good, .bad")).toBeNull();
});

it("AC-1c424326: 割合は答えた課題の数を分母に四捨五入する（5 件中 3 件は 60%、答え 6 件中 5 件は 83%）", async () => {
  const { root } = await open(
    { [URL_BS]: response(0, side(24, 3, 2, 0), side(8, 5, 1, 0)) },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const table = await within(root).findByTestId("before-start-table");
  const row = (id: string) =>
    [...within(table).getByTestId(id).querySelectorAll("td")].map(
      (c) => c.textContent,
    );
  expect(row("before-start-row-good")).toEqual(["3 件（60%）", "5 件（83%）"]);
  expect(row("before-start-row-poor")).toEqual(["0 件（0%）", "0 件（0%）"]);
});

it("AC-05722b17: 変更が 1 つも無いときは、表を出さず文だけを出す", async () => {
  const { root } = await open(
    { [URL_BS]: EMPTY },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const p = await within(root).findByTestId("before-start-empty");
  expect(p.textContent).toBe("比べられる変更は、まだありません。");
  expect(within(root).queryByTestId("before-start-table")).toBeNull();
  expect(within(root).queryByTestId("before-start-select")).toBeNull();
});

it("読むのは開いたときと選び直したときだけ。選び直すと、その日付で読み、ストアの変化では読み直さない", async () => {
  const { requests, root } = await open(
    {
      [URL_BS]: response(0, side(1), side(1)),
      [`${URL_BS}?change=2026-12-12`]: response(1, side(2), side(3)),
    },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const select = (await within(root).findByTestId(
    "before-start-select",
  )) as HTMLSelectElement;
  expect(bsCalls(requests)).toBe(1);
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
  await waitFor(() =>
    expect(
      requests.filter((r) => r.url === "/api/v1/workspaces/alpha/status")
        .length,
    ).toBeGreaterThan(1),
  );
  expect(bsCalls(requests)).toBe(1);
  fireEvent.change(select, { target: { value: "2026-12-12" } });
  await waitFor(() =>
    expect(
      within(root).getByTestId("before-start-count-before").textContent,
    ).toContain("2 件"),
  );
  expect(requests.map((r) => r.url)).toContain(`${URL_BS}?change=2026-12-12`);
  expect(bsCalls(requests)).toBe(2);
});

it("選び直して応答が届くまでは、前の変更の集計を残さず読み込み中を出し、届いたら選んだ変更の集計を出す", async () => {
  let release: () => void = () => {};
  const late = new Promise<void>((r) => {
    release = r;
  });
  const { root } = await open(
    {
      [URL_BS]: response(0, side(1), side(1)),
      [`${URL_BS}?change=2026-12-12`]: () =>
        late.then(
          () => new Response(JSON.stringify(response(1, side(7), side(8)))),
        ) as unknown as Response,
    },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const select = (await within(root).findByTestId(
    "before-start-select",
  )) as HTMLSelectElement;
  fireEvent.change(select, { target: { value: "2026-12-12" } });
  expect(within(root).queryByTestId("before-start-table")).toBeNull();
  expect(within(root).queryByTestId("before-start-counts")).toBeNull();
  expect(within(root).getByText(LOADING_TEXT, { exact: false })).toBeTruthy();
  await act(async () => {
    release();
    await late;
  });
  await waitFor(() =>
    expect(
      within(root).getByTestId("before-start-count-before").textContent,
    ).toContain("7 件"),
  );
  expect(
    (within(root).getByTestId("before-start-select") as HTMLSelectElement)
      .value,
  ).toBe("2026-12-12");
});
