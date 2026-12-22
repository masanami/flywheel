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
  BeforeStartReference,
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

const NO_REFERENCE: BeforeStartReference = {
  chat_cost_usd: null,
  criteria_count: null,
  criteria_per_request_item: null,
  decision_changes: null,
  draft_and_plan_cost_usd: null,
  draft_attempts: null,
  draft_questions: null,
  plan_rejections: null,
  replans: null,
  request_differences: null,
  wait_hours: null,
};

const side = (
  count: number,
  good = 0,
  fair = 0,
  poor = 0,
  reasons: Partial<BeforeStartSide["reasons"]> = {},
  reference: Partial<BeforeStartReference> = {},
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
  reference: { ...NO_REFERENCE, ...reference },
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

// ---- 参考の数字（S2）----

const refCells = (root: HTMLElement, key: string) =>
  [
    ...within(root)
      .getByTestId(`before-start-reference-${key}`)
      .querySelectorAll("td"),
  ].map((c) => c.textContent);

async function openReference(
  before: Partial<BeforeStartReference>,
  after: Partial<BeforeStartReference>,
) {
  const { root } = await open(
    {
      [URL_BS]: response(
        0,
        side(12, 0, 0, 0, {}, before),
        side(12, 0, 0, 0, {}, after),
      ),
    },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  const table = await within(root).findByTestId("before-start-reference-table");
  return { root, table };
}

it("参考の数字: アンケートの表の下に 11 行が、要求・仕様の下書き・計画・全体の順で、前・後・変化の列で並ぶ", async () => {
  const { root, table } = await openReference(
    { replans: 1.2, wait_hours: 5 },
    { replans: 0.8, wait_hours: 6 },
  );
  const survey = within(root).getByTestId("before-start-table");
  expect(
    survey.compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  expect(within(root).getByText("参考の数字")).toBeTruthy();
  const keys = [...table.querySelectorAll("tr[data-testid]")].map((r) =>
    r.getAttribute("data-testid"),
  );
  expect(keys).toEqual(
    [
      "decision_changes",
      "chat_cost_usd",
      "criteria_count",
      "criteria_per_request_item",
      "draft_attempts",
      "draft_questions",
      "request_differences",
      "replans",
      "plan_rejections",
      "draft_and_plan_cost_usd",
      "wait_hours",
    ].map((k) => `before-start-reference-${k}`),
  );
  const groups = [...table.querySelectorAll("tbody th[scope=rowgroup]")].map(
    (h) => h.textContent,
  );
  expect(groups).toEqual(["要求", "仕様の下書き", "計画", "全体"]);
  expect(
    [...table.querySelectorAll("thead th")].map((h) => h.textContent),
  ).toEqual(["", "前", "後", "変化"]);
  expect(refCells(table, "replans")).toEqual(["1.2 回", "0.8 回", "↓33%"]);
  expect(refCells(table, "wait_hours")).toEqual([
    "5.0 時間",
    "6.0 時間",
    "↑20%",
  ]);
});

it("参考の数字: 「—」と 0 が見分けられ、変化は増えた・減った・変化なし・前が 0 の場合が決まりどおりに出る", async () => {
  const { table } = await openReference(
    {
      decision_changes: 0,
      draft_attempts: 0,
      draft_questions: 2,
      plan_rejections: 0,
      replans: 4,
      request_differences: 3,
      criteria_count: null,
    },
    {
      decision_changes: 0,
      draft_attempts: 2,
      draft_questions: null,
      plan_rejections: 1,
      replans: 6,
      request_differences: 1,
      criteria_count: 5,
    },
  );
  // 0 は「0.0 回」、記録なしは「—」。
  expect(refCells(table, "decision_changes")).toEqual([
    "0.0 回",
    "0.0 回",
    "変化なし",
  ]);
  expect(refCells(table, "chat_cost_usd")).toEqual(["—", "—", "—"]);
  expect(refCells(table, "criteria_count")).toEqual(["—", "5.0 件", "—"]);
  expect(refCells(table, "draft_questions")).toEqual(["2.0 件", "—", "—"]);
  // 前が 0 で後が 0 でない → 割合は「—」。
  expect(refCells(table, "draft_attempts")).toEqual(["0.0 回", "2.0 回", "—"]);
  expect(refCells(table, "plan_rejections")).toEqual(["0.0 回", "1.0 回", "—"]);
  expect(refCells(table, "replans")).toEqual(["4.0 回", "6.0 回", "↑50%"]);
  expect(refCells(table, "request_differences")).toEqual([
    "3.0 件",
    "1.0 件",
    "↓67%",
  ]);
  // 矢印は、読み上げの道具にも増えた・減ったが伝わる。
  const up = within(table)
    .getByTestId("before-start-reference-replans")
    .querySelector("[role=img]");
  expect(up?.getAttribute("aria-label")).toBe("増えた");
  const down = within(table)
    .getByTestId("before-start-reference-request_differences")
    .querySelector("[role=img]");
  expect(down?.getAttribute("aria-label")).toBe("減った");
});

it("参考の数字: 添える文と、待機時間に含むものの説明が出て、良い・悪いの色の指定は付かない", async () => {
  const { root, table } = await openReference({}, {});
  expect(
    within(root).getByTestId("before-start-reference-note").textContent,
  ).toBe(
    "課題の難しさでも変わるので、良し悪しはアンケートと合わせて見てください",
  );
  expect(
    within(table).getByTestId("before-start-reference-wait-note").textContent,
  ).toContain("オーナーの返事を待った時間や、PC が止まっていた時間も含みます");
  expect(table.querySelector("[style], [class]")).toBeNull();
});

it("参考の数字: 変更が 1 つも無いときは、参考の数字も出さない", async () => {
  const { root } = await open(
    { [URL_BS]: EMPTY },
    "#/a/alpha/flows?tab=compare&eval=before-start",
  );
  await within(root).findByTestId("before-start-empty");
  expect(within(root).queryByTestId("before-start-reference-table")).toBeNull();
});

it("参考の数字: 浮動小数の誤差があっても割合は四捨五入どおり（0.8 → 0.9 は ↑13%）", async () => {
  const { table } = await openReference({ replans: 0.8 }, { replans: 0.9 });
  expect(refCells(table, "replans")).toEqual(["0.8 回", "0.9 回", "↑13%"]);
});
