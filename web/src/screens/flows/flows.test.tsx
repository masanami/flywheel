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
import type {
  FlowBenchmark,
  FlowDerived,
  FlowListItem,
  FlowListResponse,
} from "../../api/types.gen.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// フローの画面（一覧・系統樹）。値は架空のもの。フローの名前は、実際のフローの名前に似せない（名前で振り分けていないことを確かめる）。

const PASS = {
  error_count: null,
  problems: [],
  status: "pass",
  unchecked_reason: null,
};
const flow = (p: Partial<FlowListItem> & { name: string }): FlowListItem => ({
  benchmark: null,
  check: PASS,
  copyable: true,
  custom: false,
  derived: null,
  description: "",
  diff_summary: null,
  display_name: `${p.name} の表示名`,
  engine: "claude",
  purpose: "implement",
  usage: { state: "none", system_display_name: null },
  version: "3.4.5",
  ...p,
});
const derived = (p: Partial<FlowDerived> & { name: string }): FlowDerived => ({
  changed_since_copy: null,
  display_name: `${p.name} の表示名`,
  found: true,
  hash_short: null,
  readable: true,
  version: null,
  ...p,
});

const SAMPLE: FlowListResponse = {
  flow_connectors: ["tool"],
  primary_engine: "claude",
  flows: [
    flow({
      name: "mine-a",
      custom: true,
      version: null,
      description: "手を入れた形",
      usage: { state: "selectable", system_display_name: null },
      derived: derived({
        name: "base-1",
        version: "3.4.5",
        hash_short: "a1b2c3d4",
        changed_since_copy: true,
      }),
      diff_summary: "外した: step-x",
    }),
    flow({
      name: "mine-b",
      custom: true,
      version: null,
      derived: derived({
        name: "mine-a",
        hash_short: "0f1e2d3c",
        changed_since_copy: false,
      }),
      diff_summary: "差なし",
    }),
    flow({
      name: "mine-c",
      custom: true,
      version: null,
      check: {
        error_count: 2,
        problems: [
          { file: "f.yaml", line: 3, message: "m1" },
          { file: "f.yaml", line: null, message: "m2" },
        ],
        status: "errors",
        unchecked_reason: null,
      },
      usage: { state: "unusable", system_display_name: null },
      derived: derived({ name: "mine-a" }),
      diff_summary: "足した: step-y／変えた: step-z",
    }),
    flow({ name: "mine-d", custom: true, version: null }),
    flow({
      name: "mine-e",
      custom: true,
      version: null,
      derived: derived({
        name: "vanished",
        found: false,
        readable: false,
        hash_short: "99887766",
      }),
      diff_summary: "派生元を読めません",
    }),
    flow({
      name: "mine-f",
      custom: true,
      version: null,
      // 派生元は一覧にあるが、中身を読めない（API は found=true・readable=false で返す）
      derived: derived({ name: "mine-d", readable: false }),
      diff_summary: "派生元を読めません",
      check: {
        error_count: null,
        problems: [],
        status: "unchecked",
        unchecked_reason: "プラグインが見つからない",
      },
    }),
    flow({
      name: "base-1",
      description: "基本の形",
      usage: { state: "in_use", system_display_name: "実行される組み込み" },
    }),
    flow({ name: "base-2" }),
    flow({ name: "base-codex", engine: "codex" }),
    flow({ name: "base-promote", purpose: "promote" }),
    flow({ name: "base-spec", purpose: "spec_draft" }),
  ],
};

// 詳細の API の偽の応答（一覧の行の 1 つ分。ステップは持たず、頭と検査の結果だけ）。一覧に無い名前は not_found。
const detailBodies = (body: FlowListResponse): Record<string, unknown> =>
  Object.fromEntries(
    body.flows.map((f) => [
      `/api/v1/workspaces/alpha/flows/${f.name}`,
      {
        check: f.check,
        flow: f,
        flow_connectors: body.flow_connectors,
        limits: [],
        readable: true,
        steps: [],
      },
    ]),
  );
const notFound = () =>
  new Response(
    JSON.stringify({ error: { code: "not_found", message: "no flow" } }),
    { status: 404 },
  );

async function open(
  hash = "#/a/alpha/flows",
  body: FlowListResponse | null = SAMPLE,
  extra: Record<string, unknown> = {},
) {
  window.location.hash = hash;
  installFakes({
    ...fixtures(),
    ...(body ? { "/api/v1/workspaces/alpha/flows": body } : {}),
    ...(body ? detailBodies(body) : {}),
    "/api/v1/workspaces/alpha/flows/nothing": notFound,
    ...extra,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return screen.findByTestId("flows-screen");
}

const rowsOf = (group: HTMLElement) =>
  within(group).queryAllByTestId("flow-row");
const rowOf = (name: string) => {
  const r = screen
    .getAllByTestId("flow-row")
    .find((x) => x.getAttribute("data-flow") === name);
  if (!r) throw new Error(`行が無い: ${name}`);
  return r;
};
const groupOf = (kind: "custom" | "default" | "others") =>
  screen.getByTestId(`flow-group-${kind}`);

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-56a7fefd: 上の帯の「目標と優先度」と「設定」の間に「フロー」があり、押すと #/a/<名前>/flows の画面が開く", async () => {
  window.location.hash = "#/a/alpha/waiting";
  installFakes({ ...fixtures(), "/api/v1/workspaces/alpha/flows": SAMPLE });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const nav = await screen.findByRole("navigation", { name: "画面" });
  await within(nav).findByText("仕事の状態");
  expect(
    within(nav)
      .getAllByRole("link")
      .map((a) => a.textContent),
  ).toEqual([
    "あなた待ち",
    "仕事の状態",
    "目標と優先度",
    "フロー",
    "設定",
    "任せた判断",
  ]);
  fireEvent.click(within(nav).getByRole("link", { name: "フロー" }));
  await waitFor(() => expect(window.location.hash).toBe("#/a/alpha/flows"));
  expect(await screen.findByTestId("flows-screen")).toBeInTheDocument();
  expect(within(nav).getByRole("link", { name: "フロー" })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

it("AC-dfb922ea・AC-c7c2bc54・AC-56043bcf: タブは 一覧・詳細・実績・ベンチマーク の順で、開いたときは一覧を選び、頭に説明が出る", async () => {
  const root = await open();
  const tabs = within(root).getAllByRole("tab");
  expect(tabs.map((t) => t.textContent)).toEqual([
    "一覧",
    "詳細",
    "実績",
    "ベンチマーク",
  ]);
  expect(tabs.map((t) => t.getAttribute("aria-selected"))).toEqual([
    "true",
    "false",
    "false",
    "false",
  ]);
  expect(within(root).getByTestId("flows-lead")).toHaveTextContent(
    "タスクを実装するフローを選び、直し、結果を見比べます。",
  );
  expect(
    await within(root).findByTestId("flow-group-custom"),
  ).toBeInTheDocument();
});

it("AC-9299940e: 「実績」は実績の表で、「ベンチマーク」はまだ無い文の代わりに 3 つの節が出る", async () => {
  const root = await open("#/a/alpha/flows", SAMPLE, {
    "/api/v1/workspaces/alpha/flow-metrics": {
      definitions: {},
      filters: { flows: [], repos: [] },
      period: { since: null, until: null },
      versions: [],
    },
    "/api/v1/workspaces/alpha/benchmark/sets": { sets: [] },
    "/api/v1/workspaces/alpha/benchmark/runs": { runs: [] },
    "/api/v1/workspaces/alpha/benchmark/results?set=default": {
      cases: [],
      note: "",
      tables: [],
    },
  });
  fireEvent.click(within(root).getByRole("tab", { name: "実績" }));
  expect(
    await within(root).findByTestId("flow-compare-empty"),
  ).toBeInTheDocument();
  expect(window.location.hash).toBe("#/a/alpha/flows?tab=compare");
  expect(within(root).queryByTestId("flow-compare-none")).toBeNull();
  fireEvent.click(within(root).getByRole("tab", { name: "ベンチマーク" }));
  expect(await within(root).findByTestId("flow-bench")).toBeInTheDocument();
  expect(within(root).queryByTestId("flow-bench-none")).toBeNull();
  expect(within(root).queryByTestId("flow-compare-empty")).toBeNull();
});

it("AC-bf3eb13a: フローを選ばずに「詳細」を開くと、一覧か系統樹から選ぶよう促す文が出る", async () => {
  const root = await open();
  fireEvent.click(within(root).getByRole("tab", { name: "詳細" }));
  expect(
    await within(root).findByTestId("flow-detail-empty"),
  ).toHaveTextContent("一覧か系統樹から");
  expect(within(root).getByRole("tab", { name: "詳細" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

it("AC-4617c698: どのタブ（一覧・系統樹・詳細・実績・ベンチマーク）にも、フローを選ぶドロップダウンは無い", async () => {
  const root = await open();
  const noDropdown = () => {
    expect(
      root.querySelectorAll("select, datalist, input:not([type=radio])"),
    ).toHaveLength(0);
    expect(within(root).queryAllByRole("combobox")).toHaveLength(0);
    expect(within(root).queryAllByRole("listbox")).toHaveLength(0);
  };
  await within(root).findByTestId("flow-group-custom");
  noDropdown();
  fireEvent.click(within(root).getByRole("button", { name: "系統樹" }));
  await within(root).findByTestId("flow-tree");
  noDropdown();
  for (const name of ["詳細", "実績", "ベンチマーク"]) {
    fireEvent.click(within(root).getByRole("tab", { name }));
    await waitFor(() =>
      expect(within(root).getByRole("tab", { name })).toHaveAttribute(
        "aria-selected",
        "true",
      ),
    );
    noDropdown();
  }
});

it("AC-f6de6071・用途と対象の AI だけで欄が決まる: カスタムは全部カスタムの欄、デフォルトは主の AI に合う実装のシステムのフローだけ、残りは畳んだ「そのほかのフロー」", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  expect(
    rowsOf(groupOf("custom")).map((r) => r.getAttribute("data-flow")),
  ).toEqual(["mine-a", "mine-b", "mine-c", "mine-d", "mine-e", "mine-f"]);
  expect(
    rowsOf(groupOf("default")).map((r) => r.getAttribute("data-flow")),
  ).toEqual(["base-1", "base-2"]);
  const others = groupOf("others") as HTMLDetailsElement;
  expect(others.open).toBe(false);
  expect(rowsOf(others).map((r) => r.getAttribute("data-flow"))).toEqual([
    "base-codex",
    "base-promote",
    "base-spec",
  ]);
});

it("同じ名前でシステムのフローを置き換えるカスタムは、置き換えの行も文も無い、ふつうのカスタムの行として出る", async () => {
  const body: FlowListResponse = {
    flow_connectors: [],
    primary_engine: "claude",
    flows: [
      flow({ name: "same", custom: true, version: null }),
      flow({ name: "other-sys" }),
    ],
  };
  await open("#/a/alpha/flows", body);
  await screen.findByTestId("flow-group-custom");
  expect(
    rowsOf(groupOf("custom")).map((r) => r.getAttribute("data-flow")),
  ).toEqual(["same"]);
  expect(screen.queryByText(/置き換え/)).toBeNull();
});

it("主の AI が codex のワークスペースでは、同じ材料でもデフォルトに並ぶものが変わる", async () => {
  await open("#/a/alpha/flows", { ...SAMPLE, primary_engine: "codex" });
  await screen.findByTestId("flow-group-custom");
  expect(
    rowsOf(groupOf("default")).map((r) => r.getAttribute("data-flow")),
  ).toEqual(["base-codex"]);
});

it("AC-834f7fa1・AC-803c0e22・AC-d169fbca・AC-96e45f70・AC-4c5574b3: 札・バージョン・表示名・見出しの横の文", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  // デフォルトの行: 「システム」の札とバージョン
  for (const name of ["base-1", "base-2"]) {
    const r = rowOf(name);
    expect(within(r).getByText("システム")).toBeInTheDocument();
    expect(within(r).getByTestId("flow-version")).toHaveTextContent("v3.4.5");
  }
  // 畳んだ欄の行もシステムの札
  expect(
    within(rowOf("base-promote")).getByText("システム"),
  ).toBeInTheDocument();
  // カスタムの欄の行には「システム」も「システム・過去のバージョン」も無い
  expect(within(groupOf("custom")).queryByText(/システム/)).toBeNull();
  // 表示名は API の値
  expect(within(rowOf("mine-a")).getByTestId("flow-name")).toHaveTextContent(
    "mine-a の表示名",
  );
  expect(within(rowOf("base-1")).getByTestId("flow-name")).toHaveTextContent(
    "base-1 の表示名",
  );
  // デフォルトの見出しの横の文
  expect(
    within(groupOf("default")).getByTestId("flow-default-note").textContent,
  ).toBe("システム は書き換えられません。複製して直します。");
  // 見出し
  expect(
    within(groupOf("custom")).getByRole("heading", { name: "カスタム" }),
  ).toBeInTheDocument();
  expect(groupOf("custom")).toHaveTextContent(
    "このエージェント（alpha）のフロー",
  );
  expect(
    within(groupOf("default")).getByRole("heading", { name: "デフォルト" }),
  ).toBeInTheDocument();
  expect(
    within(groupOf("others")).getByRole("heading", {
      name: "そのほかのフロー",
    }),
  ).toBeInTheDocument();
  // 「過去のバージョン」「開発中」は出さない
  expect(screen.queryByText(/過去のバージョン/)).toBeNull();
  expect(screen.queryByText(/開発中/)).toBeNull();
});

it("AC-943b00d8・AC-b3d30d37: 派生元は、表示名と内部の名前（押すと派生元の詳細）。記録が無ければ「—」", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  const a = within(rowOf("mine-a")).getByTestId("flow-derived");
  expect(a).toHaveTextContent("base-1 の表示名");
  expect(within(a).getByText("base-1").tagName).toBe("CODE");
  const link = within(a).getByRole("link", { name: "base-1 の表示名" });
  expect(link).toHaveAttribute("href", "#/a/alpha/flows/base-1");
  expect(within(rowOf("mine-d")).getByTestId("flow-derived").textContent).toBe(
    "—",
  );
});

it("派生元のハッシュ: 記録にあれば 8 文字を出し、派生元が複製の後に変わっていれば一言添える。記録に無ければどちらも出さない", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  const a = within(rowOf("mine-a")).getByTestId("flow-derived");
  expect(within(a).getByTestId("flow-derived-hash").textContent).toBe(
    "a1b2c3d4",
  );
  expect(a).toHaveTextContent("派生元は複製の後に変わっています");
  // 変わっていない
  const b = within(rowOf("mine-b")).getByTestId("flow-derived");
  expect(within(b).getByTestId("flow-derived-hash").textContent).toBe(
    "0f1e2d3c",
  );
  expect(b).not.toHaveTextContent("派生元は複製の後に変わっています");
  // 記録にハッシュが無い
  const c = within(rowOf("mine-c")).getByTestId("flow-derived");
  expect(within(c).queryByTestId("flow-derived-hash")).toBeNull();
  expect(c).not.toHaveTextContent("派生元は複製の後に変わっています");
});

it("派生元が見つからないときは、記録にある内部の名前と「見つかりません（消されたか、名前が変わりました）」を出し、リンクにしない", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  const e = within(rowOf("mine-e")).getByTestId("flow-derived");
  expect(e).toHaveTextContent("vanished");
  expect(e).toHaveTextContent(
    "見つかりません（消されたか、名前が変わりました）",
  );
  expect(within(e).queryByRole("link")).toBeNull();
});

it("使われ方: 使用中（使われる組み込みの名前つき）・計画で選べる・使えない・印なしは「—」・宣言を読めないとき", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  const usage = (n: string) => within(rowOf(n)).getByTestId("flow-usage");
  expect(usage("base-1").textContent).toBe("使用中 実行される組み込み");
  expect(usage("mine-a").textContent).toBe("計画で選べる");
  expect(usage("mine-c").textContent).toBe("使えない");
  expect(usage("base-2").textContent).toBe("—");
  expect(usage("mine-d").textContent).toBe("—");
  expect(screen.getAllByText(/使用中/)).toHaveLength(1);
});

it("委譲先の宣言を読めないときは、使われ方に宣言を読めないことを出し、ほかの欄は出す", async () => {
  const body: FlowListResponse = {
    flow_connectors: [],
    primary_engine: "claude",
    flows: [
      flow({
        name: "mine-a",
        custom: true,
        usage: { state: "declaration_unreadable", system_display_name: null },
      }),
      flow({
        name: "base-1",
        usage: { state: "declaration_unreadable", system_display_name: null },
      }),
    ],
  };
  await open("#/a/alpha/flows", body);
  await screen.findByTestId("flow-group-custom");
  expect(within(rowOf("mine-a")).getByTestId("flow-usage")).toHaveTextContent(
    "宣言を読めません",
  );
  expect(within(rowOf("mine-a")).getByTestId("flow-name")).toHaveTextContent(
    "mine-a の表示名",
  );
  expect(within(rowOf("mine-a")).getByTestId("flow-check")).toHaveTextContent(
    "通過",
  );
  expect(within(rowOf("base-1")).getByTestId("flow-version")).toHaveTextContent(
    "v3.4.5",
  );
});

it("AC-05ce1d6c: 定義の検査は「通過」「誤り N 件」、検査できないときはその理由", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  const check = (n: string) => within(rowOf(n)).getByTestId("flow-check");
  expect(check("mine-a").textContent).toBe("通過");
  expect(check("mine-c").textContent).toBe("誤り 2 件");
  expect(check("mine-f").textContent).toBe(
    "検査できません（プラグインが見つからない）",
  );
  expect(check("base-1").textContent).toBe("通過");
});

it("説明を名前の下に出し、「開く」ボタンは置かず、「操作」の欄には複製できる行にだけ「複製」を置く（複製の振る舞いは copy.test.tsx）", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  expect(
    within(rowOf("mine-a")).getByTestId("flow-description").textContent,
  ).toBe("手を入れた形");
  expect(within(rowOf("mine-d")).queryByTestId("flow-description")).toBeNull();
  expect(screen.queryByRole("button", { name: /開く/ })).toBeNull();
  expect(
    screen.getAllByRole("columnheader", { name: "操作" }).length,
  ).toBeGreaterThan(0);
  for (const cell of screen.getAllByTestId("flow-operation")) {
    expect(cell.textContent === "" || cell.textContent === "複製").toBe(true);
  }
});

it("AC-e48aa174: 一覧の下に、計画が大きさで選ぶことと、始めたときの定義で最後まで動くことの注記と、プロンプトごと固定したいときは複製を使う案内が出る", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  const note = screen.getByTestId("flow-list-note");
  expect(note).toHaveTextContent(
    "タスクがどのフローで動くかは、計画が大きさで選びます。走っている実行は、始めたときの定義で最後まで動きます。",
  );
  expect(screen.getByTestId("flow-pin-note")).toHaveTextContent(
    "プロンプトごと固定したいときは複製を使います。",
  );
});

it("AC-c9cee07c: 行の名前を押すと、そのフローの「詳細」のタブが開く（URL にフローを持つ）", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(
    within(rowOf("mine-b")).getByRole("link", { name: "mine-b の表示名" }),
  );
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/mine-b"),
  );
  const detail = await screen.findByTestId("flow-detail");
  expect(detail).toHaveAttribute("data-flow", "mine-b");
  expect(within(detail).getByTestId("flow-detail-name")).toHaveTextContent(
    "mine-b の表示名",
  );
  expect(screen.getByRole("tab", { name: "詳細" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.queryByTestId("flow-group-custom")).toBeNull();
});

it("派生元の表示名を押すと、派生元の詳細が開く", async () => {
  await open();
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(
    within(within(rowOf("mine-b")).getByTestId("flow-derived")).getByRole(
      "link",
    ),
  );
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/mine-a"),
  );
  expect(await screen.findByTestId("flow-detail")).toHaveAttribute(
    "data-flow",
    "mine-a",
  );
});

it("詳細の URL を開き直すと、同じフローの詳細が開く。API が返さない名前のときは見つからない旨が出る", async () => {
  await open("#/a/alpha/flows/base-2");
  expect(await screen.findByTestId("flow-detail")).toHaveAttribute(
    "data-flow",
    "base-2",
  );
  expect(screen.getByTestId("flow-detail-name")).toHaveTextContent(
    "base-2 の表示名",
  );
  window.location.hash = "#/a/alpha/flows/nothing";
  expect(await screen.findByTestId("flow-detail-missing")).toBeInTheDocument();
});

it("AC-ba9e4856: 一覧タブに「一覧 / 系統樹」の切り替えがあり、既定は「一覧」。系統樹を選ぶと系統樹が出て、一覧へ戻せる", async () => {
  const root = await open();
  await within(root).findByTestId("flow-group-custom");
  const sw = within(root).getByTestId("flow-view-switch");
  expect(
    within(sw)
      .getAllByRole("button")
      .map((b) => [b.textContent, b.getAttribute("aria-pressed")]),
  ).toEqual([
    ["一覧", "true"],
    ["系統樹", "false"],
  ]);
  fireEvent.click(within(sw).getByRole("button", { name: "系統樹" }));
  expect(await within(root).findByTestId("flow-tree")).toBeInTheDocument();
  expect(within(root).queryByTestId("flow-group-custom")).toBeNull();
  fireEvent.click(within(sw).getByRole("button", { name: "一覧" }));
  expect(
    await within(root).findByTestId("flow-group-custom"),
  ).toBeInTheDocument();
});

const itemOf = (name: string) =>
  screen
    .getAllByTestId("flow-tree-item")
    .find((x) => x.getAttribute("data-flow") === name) as HTMLElement;
const nodeOf = (name: string) =>
  within(itemOf(name)).getAllByTestId("flow-tree-node")[0] as HTMLElement;

async function openTree() {
  await open("#/a/alpha/flows?view=tree");
  await screen.findByTestId("flow-tree");
}

it("AC-4b377c87: 系統樹は、派生元のノードの右に、派生したフローのノードを線でつなぐ（入れ子）", async () => {
  await openTree();
  // base-1 → mine-a → (mine-b, mine-c)
  const base = itemOf("base-1");
  expect(base).toHaveAttribute("data-line", "false");
  const a = within(base)
    .getAllByTestId("flow-tree-item")
    .find((x) => x.getAttribute("data-flow") === "mine-a") as HTMLElement;
  expect(a).toHaveAttribute("data-line", "true");
  const kids = within(a)
    .getAllByTestId("flow-tree-item")
    .map((x) => x.getAttribute("data-flow"));
  expect(kids).toEqual(["mine-b", "mine-c"]);
  expect(itemOf("mine-b")).toHaveAttribute("data-line", "true");
  expect(itemOf("mine-c")).toHaveAttribute("data-line", "true");
});

it("AC-c04aa756: 派生元の記録が無い・派生元が見つからないカスタムは、線の無いノード（入れ子にならない）", async () => {
  await openTree();
  for (const n of ["mine-d", "mine-e"]) {
    expect(itemOf(n)).toHaveAttribute("data-line", "false");
    expect(itemOf(n).parentElement?.closest("li")).toBeNull();
  }
});

it("系統樹のノード: 表示名・札・使われ方・派生元の内部の名前・差の一言・誤りの件数", async () => {
  await openTree();
  const a = nodeOf("mine-a");
  expect(a).toHaveTextContent("mine-a の表示名");
  expect(within(a).getByTestId("flow-tree-usage").textContent).toBe(
    "計画で選べる",
  );
  expect(within(a).getByTestId("flow-tree-derived")).toHaveTextContent(
    "base-1",
  );
  expect(within(a).getByTestId("flow-tree-diff").textContent).toBe(
    "派生元との差: 外した: step-x",
  );
  expect(within(a).queryByText("システム")).toBeNull();
  // システムのノードには「システム」の札と、使用中
  const base = nodeOf("base-1");
  expect(within(base).getByText("システム")).toBeInTheDocument();
  expect(within(base).getByTestId("flow-tree-usage").textContent).toBe(
    "使用中 実行される組み込み",
  );
  expect(within(base).queryByTestId("flow-tree-diff")).toBeNull();
  // 差なし・複数の差
  expect(
    within(nodeOf("mine-b")).getByTestId("flow-tree-diff").textContent,
  ).toBe("派生元との差: 差なし");
  expect(
    within(nodeOf("mine-c")).getByTestId("flow-tree-diff").textContent,
  ).toBe("派生元との差: 足した: step-y／変えた: step-z");
});

it("AC-f1602b47: 検査に落ちたフローのノードに「誤り N 件」を出し、通ったノードには出さない", async () => {
  await openTree();
  expect(
    within(nodeOf("mine-c")).getByTestId("flow-tree-errors").textContent,
  ).toBe("誤り 2 件");
  expect(within(nodeOf("mine-a")).queryByTestId("flow-tree-errors")).toBeNull();
  expect(within(nodeOf("base-1")).queryByTestId("flow-tree-errors")).toBeNull();
});

it("派生元が見つからないノードは、記録にある内部の名前と見つからない旨を出し、差の一言の代わりに「派生元を読めません」を出す。読めない派生元には線を引いたまま同じ文を出す。記録が無いノードには差の一言も出さない", async () => {
  await openTree();
  const e = nodeOf("mine-e");
  expect(e).toHaveTextContent("vanished");
  expect(e).toHaveTextContent(
    "見つかりません（消されたか、名前が変わりました）",
  );
  expect(within(e).getByTestId("flow-tree-diff").textContent).toBe(
    "派生元を読めません",
  );
  expect(within(e).queryByRole("link")).toBeNull();
  const f = nodeOf("mine-f");
  expect(within(f).getByTestId("flow-tree-diff").textContent).toBe(
    "派生元を読めません",
  );
  // 派生元が一覧にある（読めないだけ）ので、線は引いたまま（mine-d の下に入れ子）
  expect(itemOf("mine-f")).toHaveAttribute("data-line", "true");
  expect(
    within(itemOf("mine-d"))
      .getAllByTestId("flow-tree-item")
      .map((x) => x.getAttribute("data-flow")),
  ).toEqual(["mine-f"]);
  const d = nodeOf("mine-d");
  expect(within(d).queryByTestId("flow-tree-diff")).toBeNull();
  expect(within(d).queryByTestId("flow-tree-derived")).toBeNull();
});

it("AC-1b318041・AC-531467d5・AC-2fe98f1f: 系統樹に、システムとカスタムを見分ける凡例が出て、その横に「数値はベンチマーク（デフォルトの組）の成績です。」が出る", async () => {
  await openTree();
  const legend = screen.getByTestId("flow-legend");
  expect(legend).toHaveTextContent("システム");
  expect(legend).toHaveTextContent("カスタム（alpha）");
  expect(within(legend).getByTestId("flow-legend-bench")).toHaveTextContent(
    "数値はベンチマーク（デフォルトの組）の成績です。",
  );
});

const bench = (p: Partial<FlowBenchmark> = {}): FlowBenchmark => ({
  before_definition_change: false,
  cost_per_trial_usd: 11.4,
  duration_seconds_per_trial: 3120,
  in_progress: false,
  passed: 8,
  run_id: "BM-2",
  trials: 10,
  ...p,
});

// 短い成績の材料: 成績あり（終わった・同じ定義）・途中・定義を変える前・値の記録が無い・成績なし・用途が違うフロー。
const BENCH_SAMPLE: FlowListResponse = {
  ...SAMPLE,
  flows: SAMPLE.flows.map((f) => {
    switch (f.name) {
      case "base-1":
        return { ...f, benchmark: bench() };
      case "base-2":
        return { ...f, benchmark: bench({ in_progress: true }) };
      case "mine-a":
        return { ...f, benchmark: bench({ before_definition_change: true }) };
      case "mine-b":
        return {
          ...f,
          benchmark: bench({
            cost_per_trial_usd: null,
            duration_seconds_per_trial: null,
          }),
        };
      default:
        return f;
    }
  }),
};

it("AC-c8f01d37・AC-ee8c30bb・AC-4d97fc2c・AC-e0b646c1: 系統樹のノードに「通過 n / m」と 1 試行あたりの時間と費用を出し、途中・定義を変える前は印を添える", async () => {
  await open("#/a/alpha/flows?view=tree", BENCH_SAMPLE);
  await screen.findByTestId("flow-tree");
  const line = (n: string) => within(nodeOf(n)).getByTestId("flow-tree-bench");
  expect(line("base-1").textContent).toBe("通過 8 / 10・52 分・11.4 USD");
  expect(line("base-2").textContent).toBe(
    "通過 8 / 10・52 分・11.4 USD（途中）",
  );
  expect(line("mine-a").textContent).toBe(
    "通過 8 / 10・52 分・11.4 USD 定義を変える前",
  );
  expect(line("mine-b").textContent).toBe("通過 8 / 10");
  expect(within(nodeOf("base-1")).queryByTestId("flow-bench-progress")).toBe(
    null,
  );
  expect(
    within(nodeOf("base-1")).queryByTestId("flow-bench-before-change"),
  ).toBe(null);
});

it("AC-4aa45cd7・AC-da7aa3fd: 成績の無いタスクを実装するフローのノードに「ベンチマークはまだ回していません」を出し、用途が違うフローのノードには何も出さない", async () => {
  await open("#/a/alpha/flows?view=tree", BENCH_SAMPLE);
  await screen.findByTestId("flow-tree");
  expect(
    within(nodeOf("mine-c")).getByTestId("flow-tree-bench").textContent,
  ).toBe("ベンチマークはまだ回していません");
  expect(within(nodeOf("base-promote")).queryByTestId("flow-tree-bench")).toBe(
    null,
  );
  expect(within(nodeOf("base-spec")).queryByTestId("flow-tree-bench")).toBe(
    null,
  );
});

it("AC-1fc3e2a8・AC-4c2b21df・AC-8c0d505b: 一覧の 3 つの欄の「ベンチマーク（デフォルトの組）」の列は、定義の検査と操作の間にあり、系統樹と同じ短い成績か「—」を出す", async () => {
  await open("#/a/alpha/flows", BENCH_SAMPLE);
  await screen.findByTestId("flow-group-custom");
  for (const kind of ["custom", "default", "others"] as const) {
    const group = groupOf(kind);
    const heads = [...group.querySelectorAll("th")].map((h) => h.textContent);
    const i = heads.indexOf("ベンチマーク（デフォルトの組）");
    expect(i).toBeGreaterThan(-1);
    expect(heads[i - 1]).toBe("定義の検査");
    expect(heads[i + 1]).toBe("操作");
  }
  const cell = (n: string) => within(rowOf(n)).getByTestId("flow-bench");
  expect(cell("base-1").textContent).toBe("通過 8 / 10・52 分・11.4 USD");
  expect(cell("base-2").textContent).toBe(
    "通過 8 / 10・52 分・11.4 USD（途中）",
  );
  expect(cell("mine-a").textContent).toBe(
    "通過 8 / 10・52 分・11.4 USD 定義を変える前",
  );
  expect(cell("mine-c").textContent).toBe("—");
  expect(cell("base-promote").textContent).toBe("—");
});

it("AC-dde4a65d: 系統樹と一覧のどこにも「有意」「検定」「差があるとは言えない」を出さない", async () => {
  await open("#/a/alpha/flows", BENCH_SAMPLE);
  await screen.findByTestId("flow-group-custom");
  const forbidden = /有意|検定|差があるとは言えない/;
  expect(screen.getByTestId("flows-screen").textContent).not.toMatch(forbidden);
  fireEvent.click(screen.getByRole("button", { name: "系統樹" }));
  await screen.findByTestId("flow-tree");
  expect(screen.getByTestId("flows-screen").textContent).not.toMatch(forbidden);
});

it("AC-8d1eeb14: 系統樹のノードを押すと、そのフローの詳細が開く", async () => {
  await openTree();
  fireEvent.click(nodeOf("mine-c"));
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/mine-c"),
  );
  expect(await screen.findByTestId("flow-detail")).toHaveAttribute(
    "data-flow",
    "mine-c",
  );
});

it("一覧が読めないときは、誤りを出して画面の枠は残る", async () => {
  const root = await open("#/a/alpha/flows", null);
  expect(await within(root).findByTestId("flows-error")).toBeInTheDocument();
  expect(within(root).getAllByRole("tab")).toHaveLength(4);
});

it("ストアの変化の合図（workspace_changed）では、重い一覧の読み取りを繰り返さない", async () => {
  const root = await open();
  await within(root).findByTestId("flow-group-custom");
  const flowReads = () =>
    vi
      .mocked(fetch)
      .mock.calls.filter(([u]) => String(u).endsWith("/alpha/flows")).length;
  expect(flowReads()).toBe(1);
  // 合図の後に、ほかの読み取り（目標など）が読み直されるまで待ってから数える
  const before = vi.mocked(fetch).mock.calls.length;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() =>
    expect(vi.mocked(fetch).mock.calls.length).toBeGreaterThan(before),
  );
  expect(flowReads()).toBe(1);
  expect(within(root).getByTestId("flow-group-custom")).toBeInTheDocument();
});
