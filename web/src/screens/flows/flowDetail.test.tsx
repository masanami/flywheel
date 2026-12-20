import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { cleanup } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type {
  BenchmarkRow,
  FlowDetailResponse,
  FlowDetailStep,
  FlowListItem,
  FlowTarget,
  FlowTransition,
} from "../../api/types.gen.ts";
import ticketDetail from "../../mock/fixtures/flow-detail-impl-heavy.json" with {
  type: "json",
};
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// フローの詳細（頭・小さなタブ・グラフ・ステップの中身・外せない線・検査の結果）。値は架空のもの。
// フローとステップの名前は、実際のものに似せない（名前で振り分けていないことを確かめる）。実物の定義の試験だけ、材料の JSON から名前を取る。

const PASS = {
  error_count: null,
  problems: [],
  status: "pass",
  unchecked_reason: null,
};
const row = (p: Partial<FlowListItem> & { name: string }): FlowListItem => ({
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

const target = (
  to: string,
  to_kind: string,
  extra: Partial<FlowTarget> = {},
): FlowTarget => ({
  exhausted: null,
  limit: null,
  reason: "",
  retry: 0,
  to,
  to_kind,
  ...extra,
});
const tr = (
  outcome: string,
  to: string,
  to_kind = "step",
  extra: Partial<FlowTransition> = {},
): FlowTransition => ({ ...target(to, to_kind), outcome, ...extra });
const stop = (outcome: string, reason: string) =>
  tr(outcome, "", "fail", { reason });
const step = (
  p: Partial<FlowDetailStep> & { id: string; kind: string },
): FlowDetailStep => ({
  agent: null,
  allow_pr_merge: null,
  budget_usd: null,
  condition: null,
  contract_kind: null,
  description: "",
  engine: "claude",
  locked: false,
  observe: null,
  prompt: null,
  quality_gate: false,
  run: null,
  select_value: "",
  subagents: [],
  timeout: null,
  timeout_seconds: null,
  transitions: [],
  ...p,
});

// 区分・形・戻り・上限が尽きたとき・条件つき・外せない線・複製の控えを一通り含む定義。
const STEPS: FlowDetailStep[] = [
  step({
    id: "alpha-run",
    kind: "command",
    run: "prep",
    timeout: "2m0s",
    transitions: [tr("ok", "pick"), stop("bad_input", "input_invalid")],
  }),
  step({
    id: "pick",
    kind: "select",
    select_value: "$steps.alpha-run.size",
    transitions: [tr("big", "think"), tr("small", "build")],
  }),
  step({
    id: "think",
    kind: "llm",
    description: "大きいときだけ考える",
    condition: "pick（$steps.alpha-run.size）が big のとき",
    budget_usd: 3,
    timeout: "20m0s",
    prompt: {
      file: "/p/think.md",
      origin: "folder",
      path: "prompts/think.md",
      text: "考えた結果を返す。\n二行目。\n",
    },
    subagents: [
      {
        copy_file: "agents/thinker.md",
        file: "/plugin/agents/thinker.md",
        name: "harness:thinker",
        via: "agent",
        with_key: null,
      },
    ],
    transitions: [tr("ok", "build")],
  }),
  step({
    id: "build",
    kind: "llm",
    budget_usd: 10.5,
    timeout: "1h0m0s",
    prompt: {
      file: "/p/build.md",
      origin: "builtin",
      path: "prompts/build.md",
      text: "作る。",
    },
    subagents: [
      {
        copy_file: null,
        file: null,
        name: "harness:checker",
        via: "with",
        with_key: "reviewers",
      },
    ],
    transitions: [tr("pass", "verify"), stop("failure", "quality_gate")],
  }),
  step({
    id: "verify",
    kind: "command",
    run: "quality-gate",
    quality_gate: true,
    transitions: [
      tr("pass", "send"),
      tr("fail", "build", "goto", {
        limit: { name: "retries", value: 4 },
        exhausted: target("wait-ok", "gate"),
      }),
    ],
  }),
  step({
    id: "send",
    kind: "pull-request",
    locked: true,
    transitions: [tr("opened", "wait-ok")],
  }),
  step({
    id: "wait-ok",
    kind: "gate",
    locked: true,
    contract_kind: "review",
    transitions: [tr("ready", "land"), tr("respond", "fixup")],
  }),
  step({
    id: "fixup",
    kind: "llm",
    allow_pr_merge: true,
    transitions: [tr("pushed", "verify"), tr("no_change", "wait-ok")],
  }),
  step({
    id: "land",
    kind: "gate",
    locked: true,
    observe: "pr-state",
    transitions: [
      tr("merged", "", "done", { reason: "merged" }),
      stop("closed", "pr_closed"),
    ],
  }),
];

const detail = (
  flow: FlowListItem,
  over: Partial<FlowDetailResponse> = {},
): FlowDetailResponse => ({
  check: flow.check,
  definition_version: null,
  flow,
  flow_connectors: [],
  limits: [{ name: "retries", value: 4 }],
  readable: true,
  steps: STEPS,
  ...over,
});

const LIST = { flows: [] as FlowListItem[], primary_engine: "claude" };
const notFound = () =>
  new Response(
    JSON.stringify({ error: { code: "not_found", message: "no flow" } }),
    { status: 404 },
  );

async function openDetail(
  d: FlowDetailResponse | null,
  extra: Record<string, unknown> = {},
) {
  const name = d?.flow.name ?? "gone";
  window.location.hash = `#/a/alpha/flows/${name}`;
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": LIST,
    [`/api/v1/workspaces/alpha/flows/${name}`]: d ?? notFound,
    ...extra,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return screen.findByTestId("flow-detail");
}

const node = (id: string) =>
  screen
    .getAllByTestId("flow-node")
    .find((n) => n.getAttribute("data-step") === id) as HTMLElement;
const pick = (id: string) => {
  fireEvent.click(node(id));
  return screen.getByTestId("flow-step");
};

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

const CUSTOM = row({
  name: "mine-x",
  custom: true,
  version: null,
  usage: { state: "selectable", system_display_name: null },
  derived: {
    changed_since_copy: true,
    display_name: "base-x の表示名",
    found: true,
    hash_short: "a1b2c3d4",
    name: "base-x",
    readable: true,
    version: "3.4.5",
  },
});
const SYSTEM = row({
  name: "base-x",
  usage: { state: "in_use", system_display_name: "実行される組み込み" },
});

it("AC-0debb0e6: 詳細の URL を開くと、一覧を押さずに、その名前のフローの詳細を API から読んで出す", async () => {
  const root = await openDetail(detail(CUSTOM));
  expect(root).toHaveAttribute("data-flow", "mine-x");
  expect(window.location.hash).toBe("#/a/alpha/flows/mine-x");
  expect(screen.getByRole("tab", { name: "詳細" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(vi.mocked(fetch).mock.calls.map(([u]) => String(u))).toContain(
    "/api/v1/workspaces/alpha/flows/mine-x",
  );
  // 一覧の読み取りが終わらなくても詳細は出る（一覧に頼らない）
  expect(await screen.findByTestId("flow-detail-name")).toBeInTheDocument();
});

it("API がその名前を返さない（not_found）ときは、見つからない旨が出て、戻る道は残る", async () => {
  await openDetail(null);
  expect(await screen.findByTestId("flow-detail-missing")).toBeInTheDocument();
  expect(screen.getByTestId("flow-detail-back")).toBeInTheDocument();
});

it("AC-0df922f9・AC-1d00a0dc: 頭に「← 一覧へ戻る」と表示名が出て、戻るを押すと一覧の URL へ戻る", async () => {
  await openDetail(detail(CUSTOM));
  const back = await screen.findByTestId("flow-detail-back");
  expect(back).toHaveTextContent("← 一覧へ戻る");
  expect(back).toHaveAttribute("href", "#/a/alpha/flows");
  expect(screen.getByTestId("flow-detail-name")).toHaveTextContent(
    "mine-x の表示名",
  );
});

it("AC-80fe9345: 頭に札と使われ方が出る（システムは「システム」の札、カスタムには出さない）", async () => {
  await openDetail(detail(SYSTEM));
  const badges = await screen.findByTestId("flow-detail-badges");
  expect(badges).toHaveTextContent("システム");
  expect(badges).toHaveTextContent("使用中");
  expect(badges).toHaveTextContent("実行される組み込み");
});

it("AC-80fe9345: カスタムの頭には、システムの札が無く、使われ方（計画で選べる）が出る", async () => {
  await openDetail(detail(CUSTOM));
  const badges = await screen.findByTestId("flow-detail-badges");
  expect(badges).not.toHaveTextContent("システム");
  expect(badges).toHaveTextContent("計画で選べる");
});

it("AC-b80a7627・AC-9d8fa1a1: 頭に派生元の表示名と内部の名前・複製時点のハッシュ・変わった旨が出て、表示名を押すと派生元の詳細が開く", async () => {
  await openDetail(detail(CUSTOM), {
    "/api/v1/workspaces/alpha/flows/base-x": detail(SYSTEM),
  });
  const derived = await screen.findByTestId("flow-detail-derived");
  expect(derived).toHaveTextContent("base-x の表示名");
  expect(derived).toHaveTextContent("base-x");
  expect(within(derived).getByTestId("flow-derived-hash")).toHaveTextContent(
    "a1b2c3d4",
  );
  expect(derived).toHaveTextContent("派生元は複製の後に変わっています");
  fireEvent.click(
    within(derived).getByRole("link", { name: "base-x の表示名" }),
  );
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/base-x"),
  );
  await waitFor(() =>
    expect(screen.getByTestId("flow-detail")).toHaveAttribute(
      "data-flow",
      "base-x",
    ),
  );
  expect(await screen.findByTestId("flow-detail-name")).toHaveTextContent(
    "base-x の表示名",
  );
});

it("派生元が見つからないときは、リンクにせず、記録にある内部の名前と見つからない旨を出す", async () => {
  const orphan = row({
    name: "mine-y",
    custom: true,
    version: null,
    derived: {
      changed_since_copy: null,
      display_name: "gone-base",
      found: false,
      hash_short: null,
      name: "gone-base",
      readable: false,
      version: null,
    },
  });
  await openDetail(detail(orphan));
  const derived = await screen.findByTestId("flow-detail-derived");
  expect(derived).toHaveTextContent("gone-base");
  expect(derived).toHaveTextContent(
    "見つかりません（消されたか、名前が変わりました）",
  );
  expect(within(derived).queryByRole("link")).toBeNull();
});

it("AC-14b8cd7f・AC-f449e7dc: システムのフローには書き換えられない旨を出し、どのフローにも保存のボタンは置かない", async () => {
  await openDetail(detail(SYSTEM));
  expect(await screen.findByTestId("flow-detail-readonly")).toHaveTextContent(
    "システムのフローは書き換えられません。複製して直します。",
  );
  expect(screen.queryByRole("button", { name: /保存/ })).toBeNull();
  // 複製できるシステムのフローには、詳細の頭に「複製」と「複製して直す」がある（振る舞いは copy.test.tsx・flowEdit.test.tsx）
  expect(screen.getAllByRole("button", { name: /複製/ })).toHaveLength(2);
  expect(screen.queryByTestId("flow-edit-toggle")).toBeNull();
});

it("カスタムのフローには、書き換えられない旨は出さない。派生元の無いシステムのフローは、版を出す", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-detail-name");
  expect(screen.queryByTestId("flow-detail-readonly")).toBeNull();
});

it("派生元の無いシステムのフローの頭には、どの版のフローかを出す", async () => {
  await openDetail(detail(SYSTEM));
  expect(await screen.findByTestId("flow-detail-version")).toHaveTextContent(
    "v3.4.5",
  );
});

it("AC-a4a73f6e・AC-e12d5c76: 小さなタブ「定義 / 実績 / ベンチマーク」があり、既定は「定義」。「ベンチマーク」はまだ無いことを出す", async () => {
  await openDetail(detail(CUSTOM), {
    "/api/v1/workspaces/alpha/benchmark/results?flow=mine-x": {
      cases: [],
      note: "",
      tables: [],
    },
  });
  const tabs = await screen.findAllByRole("tab");
  const sub = tabs.filter((t) => t.id.startsWith("flow-subtab-"));
  expect(sub.map((t) => t.textContent)).toEqual([
    "定義",
    "実績",
    "ベンチマーク",
  ]);
  expect(sub.map((t) => t.getAttribute("aria-selected"))).toEqual([
    "true",
    "false",
    "false",
  ]);
  expect(screen.getByTestId("flow-graph")).toBeInTheDocument();
  fireEvent.click(sub[1] as HTMLElement);
  // 詳細の小さな「実績」には、「着手まで」「実装」の切り替えを置かない。
  expect(screen.queryByTestId("eval-switch")).toBeNull();
  expect(screen.queryByText("着手まで")).toBeNull();
  expect(screen.queryByTestId("flow-stats-none")).toBeNull();
  expect(screen.queryByTestId("flow-graph")).toBeNull();
  fireEvent.click(sub[2] as HTMLElement);
  expect(await screen.findByTestId("flow-detail-bench-none")).toHaveTextContent(
    "このフローのベンチマークは、まだ回していません。",
  );
  fireEvent.click(sub[0] as HTMLElement);
  expect(screen.getByTestId("flow-graph")).toBeInTheDocument();
});

it("AC-ad93b410・AC-2dbb3d19・AC-ff5f6f3d: 「定義」に、ステップごとのノードと結果ごとの矢印のグラフが出て、区分（頼む・機械・待つ）で見分けられ、凡例が出る", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  expect(screen.getAllByTestId("flow-node")).toHaveLength(STEPS.length);
  const cat = (id: string) => node(id).getAttribute("data-category");
  expect(cat("think")).toBe("llm");
  expect(cat("alpha-run")).toBe("machine");
  expect(cat("send")).toBe("machine");
  expect(cat("verify")).toBe("machine");
  expect(cat("wait-ok")).toBe("human");
  expect(screen.getAllByTestId("flow-edge").length).toBeGreaterThan(0);
  const legend = screen.getByTestId("flow-graph-legend");
  expect(legend).toHaveTextContent("エージェントに頼む");
  expect(legend).toHaveTextContent("機械が行う");
  expect(legend).toHaveTextContent("人を待つ");
  expect(legend).toHaveTextContent("条件つき");
});

it("AC-9a91c0dc: 分岐（select）のステップだけを、ひし形のノードで描く", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  const diamonds = screen.getAllByTestId("flow-node-diamond");
  expect(diamonds).toHaveLength(1);
  expect(node("pick").contains(diamonds[0] as Element)).toBe(true);
  expect(within(node("think")).queryByTestId("flow-node-diamond")).toBeNull();
});

it("AC-719da095・AC-68da5f12・AC-e5f7ab23: 戻る矢印に「最大 N 回」（N は limits の値）を添え、上限が尽きたときの行き先も矢印で描く", async () => {
  await openDetail(detail(CUSTOM, { limits: [{ name: "retries", value: 4 }] }));
  await screen.findByTestId("flow-graph");
  const loop = screen
    .getAllByTestId("flow-edge")
    .find((e) => e.getAttribute("data-limit") === "retries") as HTMLElement;
  expect(loop).toHaveAttribute("data-from", "verify");
  expect(loop).toHaveAttribute("data-to", "build");
  expect(within(loop).getByTestId("flow-edge-label")).toHaveTextContent(
    "最大 4 回",
  );
  expect(loop).toHaveAttribute("data-limit-value", "4");
  // 値は定義の limits から来る（別の値でも一致する）
  const exhausted = screen
    .getAllByTestId("flow-edge")
    .filter((e) => e.getAttribute("data-kind") === "exhausted");
  expect(exhausted).toHaveLength(1);
  expect(exhausted[0]).toHaveAttribute("data-from", "verify");
  expect(exhausted[0]).toHaveAttribute("data-to", "wait-ok");
});

it("AC-68da5f12: 矢印の「最大 N 回」は、定義の値が変われば N も変わる", async () => {
  const steps = STEPS.map((s) =>
    s.id === "verify"
      ? {
          ...s,
          transitions: s.transitions.map((t) =>
            t.limit ? { ...t, limit: { name: "retries", value: 9 } } : t,
          ),
        }
      : s,
  );
  await openDetail(detail(CUSTOM, { steps }));
  const loop = (await screen.findAllByTestId("flow-edge")).find(
    (e) => e.getAttribute("data-limit") === "retries",
  ) as HTMLElement;
  expect(within(loop).getByTestId("flow-edge-label")).toHaveTextContent(
    "最大 9 回",
  );
});

it("AC-49293ab5・AC-8d9b07a1: グラフの上には、外す・足す・行き先を変える操作は無く、並びの変更は対話で頼む旨が出る", async () => {
  await openDetail(detail(CUSTOM));
  const graph = await screen.findByTestId("flow-graph");
  expect(screen.getByTestId("flow-graph-note")).toHaveTextContent(
    "並びを変えるときは、対話で頼みます。",
  );
  // グラフの中のボタンは、ステップを押して中身を見るためのノードだけ
  for (const b of within(graph).getAllByRole("button"))
    expect(b).toHaveAttribute("data-step");
  const def = screen.getByTestId("flow-def");
  expect(
    within(def).queryByRole("button", { name: /外す|足す|追加|削除|並べ替/ }),
  ).toBeNull();
  expect(within(def).queryByRole("combobox")).toBeNull();
  expect(within(def).queryByRole("textbox")).toBeNull();
});

it("AC-30184715・AC-3e8fd575・AC-104cd860: ステップを押すと、右に中身が出て、押したステップの種類（区分と YAML の種類）が出る", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  expect(screen.getByTestId("flow-step-hint")).toBeInTheDocument();
  const p = pick("think");
  expect(p).toHaveAttribute("data-step", "think");
  expect(within(p).getByTestId("flow-step-kind")).toHaveTextContent(
    "エージェントに頼む（llm）",
  );
  expect(within(p).getByTestId("flow-step-desc")).toHaveTextContent(
    "大きいときだけ考える",
  );
  expect(node("think")).toHaveAttribute("aria-pressed", "true");
  expect(screen.queryByTestId("flow-step-hint")).toBeNull();
  expect(within(pick("pick")).getByTestId("flow-step-kind")).toHaveTextContent(
    "機械が行う（select）",
  );
  expect(within(pick("land")).getByTestId("flow-step-kind")).toHaveTextContent(
    "人を待つ（gate）",
  );
});

it("AC-3cb5c9a7・AC-990378ff・AC-7ddedcbe: プロンプトの全文と出どころが出る（複製したフローのプロンプトは「複製」、組み込みは「システム」）", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  const think = pick("think");
  expect(within(think).getByTestId("flow-step-prompt-text").textContent).toBe(
    "考えた結果を返す。\n二行目。\n",
  );
  expect(
    within(think).getByTestId("flow-step-prompt-origin"),
  ).toHaveTextContent("出どころ: 複製");
  const build = pick("build");
  expect(
    within(build).getByTestId("flow-step-prompt-origin"),
  ).toHaveTextContent("出どころ: システム");
  // プロンプトの無い種類（command）には、プロンプトの行を出さない
  expect(
    within(pick("alpha-run")).queryByTestId("flow-step-prompt"),
  ).toBeNull();
});

it("サブエージェントは名前ごとに「システム（プラグイン）」を出し、複製した控えがあるものにだけ「控えは実行に使われません」を添える。「出どころ: 複製」は出さない", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  const think = within(pick("think")).getByTestId("flow-step-subagents");
  expect(think).toHaveTextContent("harness:thinker");
  expect(think).toHaveTextContent("システム（プラグイン）");
  expect(within(think).getByTestId("flow-subagent-copy")).toHaveTextContent(
    "控えは実行に使われません",
  );
  expect(think).not.toHaveTextContent("出どころ: 複製");
  expect(think).toHaveTextContent("claude-harness のバージョンに従います");
  const build = within(pick("build")).getByTestId("flow-step-subagents");
  expect(build).toHaveTextContent("harness:checker");
  expect(build).toHaveTextContent("システム（プラグイン）");
  expect(within(build).queryByTestId("flow-subagent-copy")).toBeNull();
});

it("AC-07553b35・AC-efa8c30a・AC-d6b50b4a・AC-3d70e22c: 上限に、予算・時間・戻りの回数（名前と limits の値）を出し、予算は課題と委譲先の宣言の上限で止まる旨を添える。値の無いものは「—」", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  const build = pick("build");
  expect(within(build).getByTestId("flow-step-budget")).toHaveTextContent(
    "$10.5",
  );
  expect(within(build).getByTestId("flow-step-timeout")).toHaveTextContent(
    "1h0m0s",
  );
  expect(within(build).getByTestId("flow-step-loops")).toHaveTextContent("—");
  expect(within(build).getByTestId("flow-budget-note")).toHaveTextContent(
    "予算は課題と委譲先の宣言の上限で止まります。定義の値はそれを超えられません。",
  );
  const verify = pick("verify");
  expect(within(verify).getByTestId("flow-step-budget")).toHaveTextContent("—");
  expect(within(verify).getByTestId("flow-step-timeout")).toHaveTextContent(
    "—",
  );
  expect(within(verify).getByTestId("flow-step-loops")).toHaveTextContent(
    "retries 4 回",
  );
});

it("AC-1f3c180f・AC-71fcb723: 通過条件に止まる結果の名前と理由を、行き先に進む結果ごとの次のステップ（戻り・待ち・終わり・上限が尽きたとき）を並べる", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  const first = pick("alpha-run");
  expect(within(first).getByTestId("flow-step-stops")).toHaveTextContent(
    "bad_input → 失敗: input_invalid",
  );
  expect(within(first).getByTestId("flow-step-routes")).toHaveTextContent(
    "ok → pick",
  );
  // 止まる結果は行き先に並べない
  expect(within(first).getByTestId("flow-step-routes")).not.toHaveTextContent(
    "bad_input",
  );
  const verify = within(pick("verify")).getByTestId("flow-step-routes");
  expect(verify).toHaveTextContent("pass → send");
  expect(verify).toHaveTextContent("fail → build（戻り・最大 4 回）");
  expect(verify).toHaveTextContent("上限が尽きたら → wait-ok（人を待つ）");
  expect(
    within(pick("wait-ok")).getByTestId("flow-step-stops"),
  ).toHaveTextContent("—");
  expect(
    within(pick("land")).getByTestId("flow-step-routes"),
  ).toHaveTextContent("merged → 終わり（merged）");
});

it("AC-b5e0a6fb・AC-0e6d3ae8: 条件つきのステップには、ノードと中身に「条件つき」の札と、分岐のステップ名と結果の名前の条件の文を出す", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  expect(node("think")).toHaveAttribute("data-conditional", "true");
  expect(
    within(node("think")).getByTestId("flow-node-caption"),
  ).toHaveTextContent("条件つき");
  expect(node("build")).toHaveAttribute("data-conditional", "false");
  const p = pick("think");
  expect(within(p).getByTestId("flow-step-cond-badge")).toHaveTextContent(
    "条件つき",
  );
  expect(within(p).getByTestId("flow-step-cond")).toHaveTextContent(
    "pick（$steps.alpha-run.size）が big のとき",
  );
  expect(
    within(pick("build")).queryByTestId("flow-step-cond-badge"),
  ).toBeNull();
});

it("AC-399fa996・AC-b9a7b75b・AC-f92e5790・AC-2575a564・AC-3575c97e: 錠の印と「外せない線」の札は、PR・レビュー待ち・マージのステップだけに出て、品質ゲートの command と allow_pr_merge の llm には出ない", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  for (const id of ["send", "wait-ok", "land"]) {
    expect(node(id)).toHaveAttribute("data-locked", "true");
    const cap = within(node(id)).getByTestId("flow-node-caption");
    expect(cap).toHaveTextContent("🔒");
    expect(cap).toHaveTextContent("外せない線");
    expect(
      within(pick(id)).getByTestId("flow-step-locked-badge"),
    ).toHaveTextContent("外せない線");
  }
  for (const id of ["verify", "fixup", "think", "alpha-run", "pick"]) {
    expect(node(id)).toHaveAttribute("data-locked", "false");
    expect(within(node(id)).queryByText(/外せない線|🔒/)).toBeNull();
    const p = pick(id);
    expect(within(p).queryByTestId("flow-step-locked-badge")).toBeNull();
    expect(within(p).queryByTestId("flow-step-locked")).toBeNull();
  }
});

it("AC-f2af2b62: 外せない線のステップの中身に、中身はシステムのもので差し替えられない旨が出る", async () => {
  await openDetail(detail(CUSTOM));
  await screen.findByTestId("flow-graph");
  expect(
    within(pick("send")).getByTestId("flow-step-locked"),
  ).toHaveTextContent("中身はシステムのもので差し替えられません。");
});

it("AC-b8b9a47c・AC-860f526e・AC-e5e2bc80: 右の欄に、PR・レビュー待ち・マージは差し替えられない・既定ブランチへ入るのは完了と反映の承認の後だけ・予算は上限で止まる旨が、ステップを選ぶ前から出る", async () => {
  await openDetail(detail(CUSTOM));
  const explain = await screen.findByTestId("flow-locked-explain");
  expect(explain).toHaveTextContent(
    "PR・レビュー待ち・マージの中身はシステムのもので、差し替えられません。",
  );
  expect(explain).toHaveTextContent(
    "既定ブランチへ入るのは、完了と反映の承認の後だけです。",
  );
  expect(explain).toHaveTextContent(
    "予算は、課題と委譲先の宣言の上限で止まります。",
  );
});

it("AC-80f302ab・AC-e7fe7216: 検査に通った定義の「定義」に、検査の結果（通過）と「用意した入れる道は、人の承認の後だけ」が出て、「直すまで使われません」は出ない", async () => {
  await openDetail(detail(CUSTOM));
  const check = await screen.findByTestId("flow-check-result");
  expect(check).toHaveAttribute("data-status", "pass");
  expect(check).toHaveTextContent("通過");
  expect(within(check).getByTestId("flow-check-route")).toHaveTextContent(
    "用意した入れる道は、人の承認の後だけ",
  );
  expect(within(check).queryByTestId("flow-check-unusable")).toBeNull();
});

const BAD = row({
  name: "mine-z",
  custom: true,
  version: null,
  check: {
    error_count: 2,
    problems: [
      { file: "flows/mine-z/flow.yaml", line: 12, message: "未定義の行き先" },
      { file: "flows/mine-z/flow.yaml", line: null, message: "上限が無い" },
    ],
    status: "errors",
    unchecked_reason: null,
  },
  usage: { state: "unusable", system_display_name: null },
});

it("AC-d1a8b578・AC-da06f6ca・AC-be781803・AC-7c0665fb: 検査に落ちても構文として読める定義は、誤りをファイルと行つき（行が無ければファイルだけ）で並べ、「直すまで使われません」を添え、グラフも出す", async () => {
  await openDetail(detail(BAD));
  const check = await screen.findByTestId("flow-check-result");
  expect(check).toHaveAttribute("data-status", "errors");
  expect(check).toHaveTextContent("誤り 2 件");
  const where = within(check)
    .getAllByTestId("flow-check-where")
    .map((e) => e.textContent);
  expect(where).toEqual([
    "flows/mine-z/flow.yaml:12",
    "flows/mine-z/flow.yaml",
  ]);
  const items = within(check).getAllByTestId("flow-check-problem");
  expect(items[0]).toHaveTextContent("未定義の行き先");
  expect(items[1]).toHaveTextContent("上限が無い");
  expect(within(check).getByTestId("flow-check-unusable")).toHaveTextContent(
    "直すまで使われません",
  );
  expect(within(check).getByTestId("flow-check-route")).toBeInTheDocument();
  expect(screen.getByTestId("flow-graph")).toBeInTheDocument();
  expect(screen.getAllByTestId("flow-node")).toHaveLength(STEPS.length);
});

it("AC-e4f70113: 構文として読めない定義は、グラフもステップの中身も出さず、検査の結果だけを出す", async () => {
  await openDetail(detail(BAD, { readable: false, steps: [], limits: [] }));
  const check = await screen.findByTestId("flow-check-result");
  expect(check).toHaveTextContent("誤り 2 件");
  expect(within(check).getByTestId("flow-check-unusable")).toHaveTextContent(
    "直すまで使われません",
  );
  expect(
    within(check).getByTestId("flow-check-unreadable"),
  ).toBeInTheDocument();
  expect(within(check).getByTestId("flow-check-route")).toBeInTheDocument();
  expect(screen.queryByTestId("flow-graph")).toBeNull();
  expect(screen.queryByTestId("flow-step-hint")).toBeNull();
  expect(screen.queryByTestId("flow-graph-legend")).toBeNull();
  expect(screen.queryByTestId("flow-locked-explain")).toBeNull();
});

it("AC-fe197cad・AC-30184715: 実物の標準の定義（ステップが 30 を超える）の詳細で、全ステップのノードが畳まれずに出て、どのステップも押して中身を出せる。名前は材料から取る", async () => {
  const real = ticketDetail as unknown as FlowDetailResponse;
  expect(real.steps.length).toBeGreaterThan(30);
  await openDetail(real);
  await screen.findByTestId("flow-graph");
  // ノードの並びは段の順（宣言の順とは限らない）。全部が 1 つずつ出ていることを確かめる。
  const ids = real.steps.map((s) => s.id);
  expect(
    screen
      .getAllByTestId("flow-node")
      .map((n) => n.getAttribute("data-step"))
      .sort(),
  ).toEqual([...ids].sort());
  for (const s of real.steps) {
    const p = pick(s.id);
    expect(p).toHaveAttribute("data-step", s.id);
    expect(within(p).getByTestId("flow-step-kind")).toHaveTextContent(
      `（${s.kind}）`,
    );
    // 外せない線の印は、API が返した locked と一致する
    expect(node(s.id)).toHaveAttribute(
      "data-locked",
      s.locked ? "true" : "false",
    );
    // 条件つきの文は、API が返した文のまま
    if (s.condition)
      expect(within(p).getByTestId("flow-step-cond")).toHaveTextContent(
        s.condition,
      );
  }
  // 戻りの矢印の「最大 N 回」は、定義の limits の値
  const limits = new Map(real.limits.map((l) => [l.name, l.value]));
  const loops = screen
    .getAllByTestId("flow-edge")
    .filter((e) => e.getAttribute("data-limit") !== null);
  expect(loops.length).toBeGreaterThan(0);
  for (const e of loops)
    expect(within(e).getByTestId("flow-edge-label")).toHaveTextContent(
      `最大 ${limits.get(e.getAttribute("data-limit") ?? "")} 回`,
    );
  // 分岐は分岐のステップの数だけひし形
  expect(screen.getAllByTestId("flow-node-diamond")).toHaveLength(
    real.steps.filter((s) => s.kind === "select").length,
  );
});

// ---- 詳細の小さなタブ「ベンチマーク」 ----
const mean = (
  m: number | null,
  range: { low: number; high: number } | null,
) => ({
  mean: m,
  missing_trials: 0,
  range,
});
const benchRow = (
  p: Partial<BenchmarkRow> & { benchmark_run_id: string; flow: string },
): BenchmarkRow => ({
  cost_usd: mean(1.5, { low: 1.1, high: 1.9 }),
  cost_usd_per_passed: 2.5,
  definition_sha256: "0123456789abcdef0123",
  definition_source: "builtin",
  duration_seconds: mean(120, { low: 90, high: 150 }),
  duration_seconds_per_passed: 240,
  efforts: { main: ["high"] },
  limit_rework_count: mean(1.25, { low: 1, high: 1.5 }),
  models: { main: ["model-q"] },
  passed: 3,
  passed_range: { low: 2, high: 4 },
  run_date: "2026-12-10",
  run_finished: true,
  trials: 4,
  ...p,
});
const BENCH_ROWS = {
  "default/v1": [
    benchRow({ benchmark_run_id: "BM-1", flow: "mine-x" }),
    benchRow({ benchmark_run_id: "BM-2", flow: "other-flow", passed: 1 }),
  ],
  "full/v2": [
    benchRow({
      benchmark_run_id: "BM-3",
      flow: "mine-x",
      run_finished: false,
      passed: 5,
      trials: 9,
    }),
  ],
};
const tablesFor = (flow: string | null) =>
  Object.entries(BENCH_ROWS)
    .map(([k, rows]) => {
      const [set_name = "", set_version = ""] = k.split("/");
      return {
        rows: rows.filter((r) => flow === null || r.flow === flow),
        set_name,
        set_version,
      };
    })
    .filter((t) => t.rows.length > 0);
const RESULTS = (flow: string | null) => ({
  cases: [],
  note: "費用の注記（架空）",
  tables: tablesFor(flow),
});
const BENCH_URL = "/api/v1/workspaces/alpha/benchmark/results";
const CELLS = [
  "bench-passed",
  "bench-cost",
  "bench-duration",
  "bench-rework",
  "bench-duration-per-passed",
  "bench-cost-per-passed",
  "bench-condition",
] as const;

async function openBenchSub(
  d: FlowDetailResponse,
  extra: Record<string, unknown> = {},
) {
  await openDetail(d, extra);
  const tabs = await screen.findAllByRole("tab");
  const sub = tabs.find((t) => t.id === "flow-subtab-bench") as HTMLElement;
  fireEvent.click(sub);
}

it("AC-3eb68cb4 AC-0c256dd9 AC-dde4a65d: 「ベンチマーク」の小さなタブは、そのフローの行だけを題材の組と版ごとに分けて出し、flow で絞って API を呼び、検定の語を出さない", async () => {
  await openBenchSub(detail(CUSTOM), {
    [`${BENCH_URL}?flow=mine-x`]: RESULTS("mine-x"),
  });
  const root = await screen.findByTestId("flow-detail-bench");
  expect(screen.queryByTestId("flow-detail-bench-none")).toBeNull();
  const tables = within(root).getAllByTestId("bench-table");
  expect(
    tables.map((t) => [
      t.getAttribute("data-set"),
      t.getAttribute("data-version"),
    ]),
  ).toEqual([
    ["default", "v1"],
    ["full", "v2"],
  ]);
  const rows = within(root).getAllByTestId("bench-row");
  expect(rows.map((r) => r.getAttribute("data-flow"))).toEqual([
    "mine-x",
    "mine-x",
  ]);
  expect(within(root).queryByTestId("bench-flow")).toBeNull();
  expect(vi.mocked(fetch).mock.calls.map(([u]) => String(u))).toContain(
    `${BENCH_URL}?flow=mine-x`,
  );
  for (const w of ["有意", "検定", "差があるとは言えない"])
    expect(root.textContent).not.toContain(w);
});

it("AC-36824676 AC-46ca1ffb AC-2e825d8d AC-06ccf0cb AC-8ee0b53f AC-1ee742a5 AC-4435275b: 小さなタブの行の通過・費用・時間・手戻り・幅・通過 1 試行あたり・条件は、「ベンチマーク」のタブの表と同じ", async () => {
  await openBenchSub(detail(CUSTOM), {
    [`${BENCH_URL}?flow=mine-x`]: RESULTS("mine-x"),
  });
  const root = await screen.findByTestId("flow-detail-bench");
  const grab = (el: HTMLElement) =>
    getAllCells(el).map((r) => CELLS.map((c) => r.get(c)));
  const detailCells = grab(root);
  expect(detailCells).toHaveLength(2);
  cleanup();
  window.location.hash = "#/a/alpha/flows?tab=bench";
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": LIST,
    "/api/v1/workspaces/alpha/benchmark/sets": { sets: [] },
    "/api/v1/workspaces/alpha/benchmark/runs": { runs: [] },
    [`${BENCH_URL}?set=default`]: {
      ...RESULTS("mine-x"),
      tables: RESULTS("mine-x").tables.filter((t) => t.set_name === "default"),
    },
    [`${BENCH_URL}?set=full`]: {
      ...RESULTS("mine-x"),
      tables: RESULTS("mine-x").tables.filter((t) => t.set_name === "full"),
    },
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const tab = await screen.findByTestId("flow-bench");
  await within(tab).findAllByTestId("bench-row");
  const tabDefault = grab(tab);
  fireEvent.click(within(tab).getAllByRole("radio")[3] as HTMLElement);
  await waitFor(() =>
    expect(
      within(tab)
        .getAllByTestId("bench-table")
        .map((t) => t.getAttribute("data-set")),
    ).toEqual(["full"]),
  );
  expect([...tabDefault, ...grab(tab)]).toEqual(detailCells);
});

function getAllCells(el: HTMLElement): Map<string, string>[] {
  return within(el)
    .getAllByTestId("bench-row")
    .map(
      (r) =>
        new Map(
          CELLS.map((c) => [c, within(r).getByTestId(c).textContent ?? ""]),
        ),
    );
}

it("成績が無いフローは「まだ回していません。」だけを出し、導線は出さない", async () => {
  await openBenchSub(detail(CUSTOM), {
    [`${BENCH_URL}?flow=mine-x`]: { cases: [], note: "", tables: [] },
  });
  expect(await screen.findByTestId("flow-detail-bench-none")).toHaveTextContent(
    "このフローのベンチマークは、まだ回していません。",
  );
  expect(screen.queryByText(/ほかのフローと比べる/)).toBeNull();
});

it("AC-fca2d923: 用途が「タスクを実装するフロー」でないフローは、回せないことを出し、成績の API を呼ばず、「ほかのフローと比べる・回す →」を出さない", async () => {
  await openBenchSub(detail({ ...CUSTOM, purpose: "promote" } as FlowListItem));
  expect(
    await screen.findByTestId("flow-detail-bench-not-runnable"),
  ).toHaveTextContent(
    "このフローは、ベンチマークで回せません（タスクを実装するフローだけを回せます）。",
  );
  expect(screen.queryByText(/ほかのフローと比べる/)).toBeNull();
  expect(
    vi
      .mocked(fetch)
      .mock.calls.map(([u]) => String(u))
      .some((u) => u.includes("/benchmark/results")),
  ).toBe(false);
});

it("AC-0c256dd9: 小さなタブで「題材ごと」を開いても、flow で絞って読む", async () => {
  await openBenchSub(detail(CUSTOM), {
    [`${BENCH_URL}?flow=mine-x`]: RESULTS("mine-x"),
    [`${BENCH_URL}?run=BM-1&flow=mine-x`]: {
      cases: [],
      note: "",
      tables: [],
    },
  });
  const root = await screen.findByTestId("flow-detail-bench");
  fireEvent.click(
    within(root).getAllByTestId("bench-cases-toggle")[0] as HTMLElement,
  );
  await screen.findByText("題材ごとの結果は、まだありません。");
  expect(vi.mocked(fetch).mock.calls.map(([u]) => String(u))).toContain(
    `${BENCH_URL}?run=BM-1&flow=mine-x`,
  );
});
