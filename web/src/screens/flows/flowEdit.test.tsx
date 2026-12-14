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
  FlowCopyResponse,
  FlowDetailResponse,
  FlowDetailStep,
  FlowListItem,
  FlowSaveResponse,
  FlowTransition,
} from "../../api/types.gen.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";
import {
  emptyDraft,
  normPath,
  reconcileDraft,
  setBudget,
  setLimit,
  setPrompt,
  subtractSent,
  toRequest,
} from "./editModel.ts";
import { clearDrafts } from "./leaveGuard.ts";

// 詳細の編集（プロンプトと上限）。値は架空のもの（フローとステップの名前は実際のものに似せない）。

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
const tr = (
  outcome: string,
  to: string,
  extra: Partial<FlowTransition> = {},
): FlowTransition => ({
  exhausted: null,
  limit: null,
  outcome,
  reason: "",
  retry: 0,
  to,
  to_kind: "step",
  ...extra,
});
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
const pr = (path: string, text: string) => ({
  file: `/p/${path}`,
  origin: "folder",
  path,
  text,
});
const loop = (name: string, value: number) =>
  tr("fail", "make", {
    to_kind: "goto",
    limit: { name, value },
  });

// llm・command・gate・select・workspace・pull-request を 1 つずつ。make と redo は同じプロンプトを指し、
// check と verify は同じ回数の上限（retries）を数える。fixup は limit: を持たない。
const STEPS: FlowDetailStep[] = [
  step({
    id: "prep",
    kind: "command",
    run: "prep",
    timeout: "2m0s",
    transitions: [tr("ok", "pick")],
  }),
  step({
    id: "pick",
    kind: "select",
    select_value: "$steps.prep.size",
    transitions: [tr("big", "make")],
  }),
  step({ id: "ws", kind: "workspace", transitions: [tr("ok", "make")] }),
  step({
    id: "make",
    kind: "llm",
    budget_usd: 3,
    timeout: "20m0s",
    prompt: pr("prompts/make.md", "作る。\n"),
    transitions: [tr("pass", "check")],
  }),
  step({
    id: "check",
    kind: "command",
    run: "quality-gate",
    quality_gate: true,
    timeout: "30m0s",
    transitions: [tr("pass", "send"), loop("retries", 4)],
  }),
  step({
    id: "redo",
    kind: "llm",
    budget_usd: 5,
    timeout: "10m0s",
    prompt: pr("prompts/make.md", "作る。\n"),
    transitions: [tr("pass", "verify")],
  }),
  step({
    id: "verify",
    kind: "gate",
    contract_kind: "approval",
    transitions: [tr("ok", "send"), loop("retries", 4)],
  }),
  step({
    id: "send",
    kind: "pull-request",
    locked: true,
    transitions: [tr("opened", "fixup")],
  }),
  step({
    id: "fixup",
    kind: "llm",
    budget_usd: 2,
    timeout: "5m0s",
    prompt: pr("prompts/fixup.md", "直す。\n"),
    transitions: [tr("pushed", "check")],
  }),
];

const FOLDER = row({
  name: "mine-x",
  custom: true,
  version: null,
  derived: {
    changed_since_copy: false,
    display_name: "base-x の表示名",
    found: true,
    hash_short: "a1b2c3d4",
    name: "base-x",
    readable: true,
    version: "3.4.5",
  },
});
const SYSTEM = row({ name: "base-x" });
const SINGLE = row({ name: "one-file", custom: true, version: null });
// 組み込みと同じ名前の 1 ファイルの定義（flow export で書き出したもの）。
const EXPORTED = row({ name: "base-x", custom: true, version: null });

const detail = (
  flow: FlowListItem,
  version: string | null,
  over: Partial<FlowDetailResponse> = {},
): FlowDetailResponse => ({
  check: flow.check,
  definition_version: version,
  flow,
  flow_connectors: [],
  limits: [{ name: "retries", value: 4 }],
  readable: true,
  steps: STEPS,
  ...over,
});

const base = (name: string) => `/api/v1/workspaces/alpha/flows/${name}`;
const saveResult = (
  over: Partial<FlowSaveResponse> = {},
): FlowSaveResponse => ({
  changes: [{ item: "make.budget_usd", path: null, before: "3", after: "4" }],
  commit: { commit: "abcdef0123456", detail: null, outcome: "committed" },
  unchanged: false,
  version: "v2",
  ...over,
});
const json = (status: number, body: unknown) => () =>
  new Response(JSON.stringify(body), { status });

async function open(
  hash: string,
  routes: Record<string, unknown>,
  confirm: boolean | null = null,
) {
  window.location.hash = hash;
  if (confirm !== null) vi.spyOn(window, "confirm").mockReturnValue(confirm);
  const fakes = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/flows": {
      flow_connectors: [],
      flows: [],
      primary_engine: "claude",
    },
    ...routes,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByTestId("flow-detail-name");
  return fakes;
}
const node = (id: string) =>
  screen
    .getAllByTestId("flow-node")
    .find((n) => n.getAttribute("data-step") === id) as HTMLElement;
const pick = (id: string) => {
  fireEvent.click(node(id));
  return screen.getByTestId("flow-step");
};
const editing = async (id = ""): Promise<HTMLElement> => {
  fireEvent.click(await screen.findByTestId("flow-edit-toggle"));
  return (id ? pick(id) : null) as HTMLElement;
};
const posts = (
  requests: { method: string; url: string; body: string | null }[],
) => requests.filter((r) => r.method === "POST");

beforeEach(() => {
  clearDrafts();
  window.location.hash = "";
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("AC-6c13f4e9: フォルダーの形のカスタムは、見るだけの状態では「保存」が出ず、編集に切り替えると出る", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  expect(screen.queryByTestId("flow-save")).toBeNull();
  expect(screen.queryByRole("button", { name: /保存/ })).toBeNull();
  fireEvent.click(screen.getByTestId("flow-edit-toggle"));
  expect(screen.getByTestId("flow-save")).toBeInTheDocument();
  fireEvent.click(screen.getByTestId("flow-edit-toggle"));
  expect(screen.queryByTestId("flow-save")).toBeNull();
});

it("AC-b7847ad1: llm のステップの上限の欄には、予算と時間の欄が出る", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  const panel = await editing("make");
  const limits = within(panel as HTMLElement).getByTestId("flow-step-limits");
  expect(within(limits).getByTestId("flow-step-budget-input")).toHaveValue("3");
  expect(within(limits).getByTestId("flow-step-timeout-input")).toHaveValue(
    "20m0s",
  );
});

it("AC-4f855ff1: command のステップの上限の欄には、時間の欄だけが出る（遷移に limit: が無いとき）", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  const panel = await editing("prep");
  expect(
    within(panel as HTMLElement).getByTestId("flow-step-timeout-input"),
  ).toHaveValue("2m0s");
  expect(
    within(panel as HTMLElement).queryByTestId("flow-step-budget-input"),
  ).toBeNull();
});

it("AC-74d8880b: gate・select・workspace・pull-request のステップには、予算と時間の欄が出ない", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  await editing();
  for (const id of ["pick", "ws", "send"]) {
    const panel = pick(id);
    expect(within(panel).queryByTestId("flow-step-budget-input")).toBeNull();
    expect(within(panel).queryByTestId("flow-step-timeout-input")).toBeNull();
    expect(within(panel).queryByTestId("flow-step-loop-input")).toBeNull();
  }
});

it("AC-d3ce93b7・AC-ba52b0a4: 遷移が limit: を持つステップには種類によらず回数の欄が出て、持たないステップには出ない", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  await editing();
  // command（check）と gate（verify）の両方に出る
  for (const id of ["check", "verify"]) {
    const panel = pick(id);
    expect(within(panel).getByTestId("flow-step-loop-input")).toHaveValue("4");
  }
  expect(
    within(pick("fixup")).queryByTestId("flow-step-loop-input"),
  ).toBeNull();
  expect(within(pick("make")).queryByTestId("flow-step-loop-input")).toBeNull();
});

it("AC-f5ceee3c: 同じ上限を数える複数のステップがあるとき、上限の欄にそのステップの名前が全部出る", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  await editing();
  const users = within(pick("check")).getByTestId("flow-step-limit-users");
  expect(users).toHaveTextContent("check");
  expect(users).toHaveTextContent("verify");
});

it("AC-4e79303c: 同じプロンプトのファイルを指す複数のステップがあるとき、プロンプトの欄にそのステップの名前が全部出る。1 つだけなら出ない", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  await editing();
  const users = within(pick("make")).getByTestId("flow-step-prompt-users");
  expect(users).toHaveTextContent("make");
  expect(users).toHaveTextContent("redo");
  expect(
    within(pick("fixup")).queryByTestId("flow-step-prompt-users"),
  ).toBeNull();
});

it("AC-a2a290f9・AC-33e46901・AC-8a039dac・AC-331abe31・AC-739658c9・AC-990c0ecd・AC-8dfa2037・AC-328b3f30・AC-95c1da96: 編集の状態でも、直せる欄はプロンプト・予算・時間・回数だけで、種類・通過条件・行き先・条件の文・外せない線・モデル・出力の型・つなぎ・prompt: のパスの欄は無い", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  await editing();
  // 全ステップのうち、最も欄が多い llm（プロンプト・予算・時間）と、回数のあるステップ
  const make = pick("make");
  expect(within(make).getAllByRole("textbox")).toHaveLength(3);
  expect(within(make).queryAllByRole("combobox")).toHaveLength(0);
  expect(within(make).queryAllByRole("checkbox")).toHaveLength(0);
  // 通過条件・行き先・種類・パスは文字のまま（欄ではない）
  expect(
    within(make).getByTestId("flow-step-kind").querySelector("input"),
  ).toBeNull();
  expect(
    within(make).getByTestId("flow-step-stops").querySelector("input"),
  ).toBeNull();
  expect(
    within(make).getByTestId("flow-step-routes").querySelector("input"),
  ).toBeNull();
  expect(
    within(make).getByTestId("flow-step-prompt").querySelector("input"),
  ).toBeNull();
  // 外せない線のステップは、上限の欄も無い
  const send = pick("send");
  expect(within(send).queryAllByRole("textbox")).toHaveLength(0);
  expect(
    within(screen.getByTestId("flow-detail")).queryByText(/モデル|effort/),
  ).toBeNull();
  // 回数のステップ: 回数の欄だけ（+ command の時間）
  expect(within(pick("check")).getAllByRole("textbox")).toHaveLength(2);
  expect(within(pick("verify")).getAllByRole("textbox")).toHaveLength(1);
});

it("AC-f4fc1ca2・AC-7e7b6c37・AC-09e4739b: 保存を押すと変えた項目と「この後に始める委譲から効く…」を出し、保存すると本文を送って、コミットの先頭 7 文字が出る", async () => {
  const { requests } = await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
    [`POST ${base("mine-x")}/save`]: saveResult(),
  });
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "4" },
  });
  fireEvent.change(within(panel).getByTestId("flow-step-prompt-input"), {
    target: { value: "新しい作り方。\n" },
  });
  fireEvent.click(screen.getByTestId("flow-save"));
  const changes = await screen.findByTestId("flow-save-changes");
  expect(within(changes).getByText("make.budget_usd")).toBeInTheDocument();
  expect(within(changes).getByText("make.prompt")).toBeInTheDocument();
  // 同じファイルを指す redo はプロンプトの行を重ねない
  expect(within(changes).queryByText("redo.prompt")).toBeNull();
  expect(screen.getByTestId("flow-save-effect")).toHaveTextContent(
    "この後に始める委譲から効く。走っている実行は始めたときの定義のまま",
  );
  expect(posts(requests)).toHaveLength(0);
  fireEvent.click(screen.getByTestId("flow-save-confirm-ok"));
  expect(await screen.findByTestId("flow-save-commit")).toHaveTextContent(
    "abcdef0",
  );
  expect(screen.getByTestId("flow-save-commit")).not.toHaveTextContent(
    "abcdef01",
  );
  const sent = posts(requests).map((r) => JSON.parse(r.body ?? "{}"));
  expect(sent).toEqual([
    {
      version: "v1",
      steps: {
        make: { budget_usd: 4, prompt: "新しい作り方。\n" },
      },
      limits: {},
    },
  ]);
});

it("AC-6f197d7c・AC-cdf37f62: 保存していない直しがあるステップは、グラフのノードと右の欄に印が出る。直していないステップには出ない", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  const panel = await editing("fixup");
  expect(screen.queryAllByTestId("flow-node-dirty")).toHaveLength(0);
  fireEvent.change(within(panel).getByTestId("flow-step-timeout-input"), {
    target: { value: "6m" },
  });
  expect(
    within(node("fixup")).getByTestId("flow-node-dirty"),
  ).toBeInTheDocument();
  expect(node("fixup")).toHaveAttribute("data-dirty", "true");
  expect(node("make")).toHaveAttribute("data-dirty", "false");
  expect(
    within(screen.getByTestId("flow-step")).getByTestId("flow-step-dirty"),
  ).toBeInTheDocument();
  // 別のステップの右の欄には出ない
  expect(within(pick("make")).queryByTestId("flow-step-dirty")).toBeNull();
  // 元の値へ戻すと、印も消える
  pick("fixup");
  fireEvent.change(screen.getByTestId("flow-step-timeout-input"), {
    target: { value: "5m0s" },
  });
  expect(screen.queryAllByTestId("flow-node-dirty")).toHaveLength(0);
});

it("AC-14653595・AC-b46dbeb1: 検査を通らず拒まれたとき、保存の欄にファイル・行・文の一覧が出て、手元の直しは編集の欄に残る", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
    [`POST ${base("mine-x")}/save`]: json(400, {
      error: {
        code: "validation_failed",
        message: "検査を通らない",
        problems: [
          { file: "flows/mine-x/prompts/make.md", line: 3, message: "空です" },
          { file: "flows/mine-x/flow.yaml", line: null, message: "別の誤り" },
        ],
      },
    }),
  });
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-prompt-input"), {
    target: { value: "壊した文" },
  });
  fireEvent.click(screen.getByTestId("flow-save"));
  fireEvent.click(await screen.findByTestId("flow-save-confirm-ok"));
  const list = await screen.findByTestId("flow-save-problems");
  const items = within(list).getAllByTestId("flow-save-problem");
  expect(items).toHaveLength(2);
  expect(items[0]).toHaveTextContent("flows/mine-x/prompts/make.md:3");
  expect(items[0]).toHaveTextContent("空です");
  expect(items[1]).toHaveTextContent("flows/mine-x/flow.yaml");
  expect(screen.getByTestId("flow-step-prompt-input")).toHaveValue("壊した文");
  expect(screen.queryByTestId("flow-save-commit")).toBeNull();
});

it("バージョンが違う（409）と、読み直すよう伝え、手元の直しは残す", async () => {
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
    [`POST ${base("mine-x")}/save`]: json(409, {
      error: { code: "conflict", message: "version mismatch" },
    }),
  });
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "9" },
  });
  fireEvent.click(screen.getByTestId("flow-save"));
  fireEvent.click(await screen.findByTestId("flow-save-confirm-ok"));
  expect(await screen.findByTestId("flow-save-conflict")).toHaveTextContent(
    "読み直して",
  );
  expect(screen.getByTestId("flow-step-budget-input")).toHaveValue("9");
});

it("数として読めない予算は、送らずに保存の欄で知らせる", async () => {
  const { requests } = await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
  });
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "abc" },
  });
  fireEvent.click(screen.getByTestId("flow-save"));
  expect(await screen.findByTestId("flow-save-invalid")).toHaveTextContent(
    "予算",
  );
  expect(posts(requests)).toHaveLength(0);
});

it("AC-153040fd: 保存していない直しがあるまま別のフローへ移ろうとすると確かめ、捨てないを選ぶと移らない。捨てるを選ぶと移る", async () => {
  await open(
    "#/a/alpha/flows/mine-x",
    {
      [base("mine-x")]: detail(FOLDER, "v1"),
      [base("base-x")]: detail(SYSTEM, null),
    },
    false,
  );
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "9" },
  });
  const link = screen.getByTestId("flow-detail-derived").querySelector("a");
  expect(link).not.toBeNull();
  fireEvent.click(link as HTMLElement);
  expect(window.confirm).toHaveBeenCalledTimes(1);
  expect(window.location.hash).toBe("#/a/alpha/flows/mine-x");
  expect(screen.getByTestId("flow-step-budget-input")).toHaveValue("9");
  vi.mocked(window.confirm).mockReturnValue(true);
  // jsdom はリンクの既定の移動を行うので、捨てるを選べば URL が変わる
  fireEvent.click(link as HTMLElement);
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/base-x"),
  );
});

it("直しが無いときは、別のフローへ移るのに確かめない", async () => {
  await open(
    "#/a/alpha/flows/mine-x",
    {
      [base("mine-x")]: detail(FOLDER, "v1"),
      [base("base-x")]: detail(SYSTEM, null),
    },
    false,
  );
  await editing("make");
  const link = screen.getByTestId("flow-detail-derived").querySelector("a");
  fireEvent.click(link as HTMLElement);
  expect(window.confirm).not.toHaveBeenCalled();
});

it("AC-4710a170・AC-27a50c07・AC-9c8fdbd0: システムのフローの詳細には、編集の切り替えも「保存」も出ず、「複製して直す」が出る", async () => {
  await open("#/a/alpha/flows/base-x", {
    [base("base-x")]: detail(SYSTEM, null),
  });
  expect(screen.queryByTestId("flow-edit-toggle")).toBeNull();
  expect(screen.queryByTestId("flow-save")).toBeNull();
  expect(screen.getByTestId("flow-copy-to-edit")).toHaveTextContent(
    "複製して直す",
  );
  expect(screen.queryByTestId("flow-detail-single-file")).toBeNull();
});

it("AC-472bd2bd・AC-66973712・AC-5c617404・AC-47fde958: 1 ファイルの定義の詳細には、編集の切り替えも「保存」も出ず、「複製して直す」と共有のプロンプトを使う旨の文が出る", async () => {
  await open("#/a/alpha/flows/one-file", {
    [base("one-file")]: detail(SINGLE, null),
  });
  expect(screen.queryByTestId("flow-edit-toggle")).toBeNull();
  expect(screen.queryByTestId("flow-save")).toBeNull();
  expect(screen.getByTestId("flow-copy-to-edit")).toBeInTheDocument();
  expect(screen.getByTestId("flow-detail-single-file")).toHaveTextContent(
    "共有のプロンプトを使うため、画面では直せません",
  );
  pick("make");
  expect(screen.queryByTestId("flow-step-prompt-input")).toBeNull();
});

it("AC-a22a90b6・AC-96451153・AC-61d9bf0d: 組み込みと同じ名前の 1 ファイルの定義にも、編集の切り替えと「保存」は出ず、「複製して直す」が出る", async () => {
  await open("#/a/alpha/flows/base-x", {
    [base("base-x")]: detail(EXPORTED, null),
  });
  expect(screen.queryByTestId("flow-edit-toggle")).toBeNull();
  expect(screen.queryByTestId("flow-save")).toBeNull();
  expect(screen.getByTestId("flow-copy-to-edit")).toBeInTheDocument();
});

it("AC-cdeb8508・AC-b2470e56: 「複製して直す」を押すと複製の API を呼び、複製した先の詳細が、選んでいたステップのまま編集の状態で開く", async () => {
  const copied = row({
    name: "base-x-copy",
    custom: true,
    version: null,
    display_name: "base-x の表示名 のコピー",
    derived: FOLDER.derived,
  });
  const result: FlowCopyResponse = {
    commit: { commit: "abc1234", detail: null, outcome: "committed" },
    display_name: copied.display_name,
    name: copied.name,
    prompts_copied: 2,
    source: "base-x",
  };
  const { requests } = await open("#/a/alpha/flows/base-x", {
    [base("base-x")]: detail(SYSTEM, null),
    [`POST ${base("base-x")}/copy`]: result,
    [base("base-x-copy")]: detail(copied, "v1"),
  });
  pick("make");
  fireEvent.click(screen.getByTestId("flow-copy-to-edit"));
  await waitFor(() =>
    expect(window.location.hash).toContain("#/a/alpha/flows/base-x-copy"),
  );
  expect(posts(requests).map((r) => r.url)).toEqual([`${base("base-x")}/copy`]);
  const panel = await screen.findByTestId("flow-step");
  expect(panel).toHaveAttribute("data-step", "make");
  expect(
    within(panel).getByTestId("flow-step-prompt-input"),
  ).toBeInTheDocument();
  expect(screen.getByTestId("flow-save")).toBeInTheDocument();
  expect(screen.getByTestId("flow-detail-name")).toHaveTextContent(
    "base-x の表示名 のコピー",
  );
});

// ---- 手元の直しの材料（editModel）----

const D = detail(FOLDER, "v1");
const find = (id: string) => D.steps.find((s) => s.id === id) as FlowDetailStep;

it("editModel: 共有のプロンプトは、どちらのステップから直しても両方に入り、元の文へ戻すと直しが消える。本文には同じ文を 1 回だけ入れる", () => {
  let d = setPrompt(D, emptyDraft(), find("make"), "新");
  expect(Object.keys(d.steps).sort()).toEqual(["make", "redo"]);
  const body = toRequest(D, d);
  expect(body.ok && Object.keys(body.body.steps)).toEqual(["make"]);
  d = setPrompt(D, d, find("redo"), "作る。\n");
  expect(d).toEqual(emptyDraft());
});

it("editModel: 上限は元の値に戻すと直しが消え、本文には数と時間だけが入り、読めない値は断る", () => {
  let d = setBudget(emptyDraft(), find("make"), "4.5");
  d = setLimit(D, d, "retries", "6");
  const ok = toRequest(D, d);
  expect(ok).toEqual({
    ok: true,
    body: {
      version: "v1",
      steps: { make: { budget_usd: 4.5 } },
      limits: { retries: 6 },
    },
  });
  expect(toRequest(D, setBudget(emptyDraft(), find("make"), "0")).ok).toBe(
    false,
  );
  expect(toRequest(D, setLimit(D, emptyDraft(), "retries", "x")).ok).toBe(
    false,
  );
  expect(setBudget(d, find("make"), "3").steps).toEqual({});
  expect(setLimit(D, d, "retries", "4").limits).toEqual({});
});

it("送った後に打ち足した直しは、保存の成功で消えない（送った分だけ外す）", async () => {
  let release: (r: Response) => void = () => {};
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1"),
    [`POST ${base("mine-x")}/save`]: () =>
      new Promise<Response>((r) => {
        release = r;
      }) as unknown as Response,
  });
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "4" },
  });
  fireEvent.click(screen.getByTestId("flow-save"));
  fireEvent.click(await screen.findByTestId("flow-save-confirm-ok"));
  fireEvent.change(screen.getByTestId("flow-step-timeout-input"), {
    target: { value: "30m" },
  });
  await act(async () => {
    release(
      new Response(JSON.stringify(saveResult({ version: "v1" })), {
        status: 200,
      }),
    );
  });
  await screen.findByTestId("flow-save-commit");
  expect(screen.getByTestId("flow-step-timeout-input")).toHaveValue("30m");
});

it("ブラウザの戻る・進む（ハッシュの変更）で別のフローへ移ると確かめ、捨てないなら元へ戻り、直しも残る", async () => {
  await open(
    "#/a/alpha/flows/mine-x",
    {
      [base("mine-x")]: detail(FOLDER, "v1"),
      [base("base-x")]: detail(SYSTEM, null),
    },
    false,
  );
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "9" },
  });
  window.location.hash = "#/a/alpha/flows/base-x";
  await waitFor(() => expect(window.confirm).toHaveBeenCalledTimes(1));
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/mine-x"),
  );
  await waitFor(() =>
    expect(screen.getByTestId("flow-step-budget-input")).toHaveValue("9"),
  );
});

it("読み直しに失敗しても、手元の直しを持つ画面は残り、失敗を知らせる", async () => {
  let reads = 0;
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: () =>
      reads++ === 0
        ? new Response(JSON.stringify(detail(FOLDER, "v1")), { status: 200 })
        : new Response("{}", { status: 500 }),
    [`POST ${base("mine-x")}/save`]: json(409, {
      error: { code: "conflict", message: "x" },
    }),
  });
  const panel = await editing("make");
  fireEvent.change(within(panel).getByTestId("flow-step-budget-input"), {
    target: { value: "9" },
  });
  fireEvent.click(screen.getByTestId("flow-save"));
  fireEvent.click(await screen.findByTestId("flow-save-confirm-ok"));
  fireEvent.click(await screen.findByRole("button", { name: "読み直す" }));
  expect(
    await screen.findByTestId("flow-detail-reload-error"),
  ).toBeInTheDocument();
  expect(screen.getByTestId("flow-step-budget-input")).toHaveValue("9");
});

it("上限を書いていない llm・command のステップにも欄は出るが、書き込めない", async () => {
  const steps = STEPS.map((s) =>
    s.id === "make" ? { ...s, budget_usd: null, timeout: null } : s,
  );
  await open("#/a/alpha/flows/mine-x", {
    [base("mine-x")]: detail(FOLDER, "v1", { steps }),
  });
  const panel = await editing("make");
  expect(within(panel).getByTestId("flow-step-budget-input")).toBeDisabled();
  expect(within(panel).getByTestId("flow-step-timeout-input")).toBeDisabled();
  expect(within(panel).getAllByTestId("flow-step-unwritten")).toHaveLength(2);
});

it("editModel: ./ や .. を含む別表記のパスも同じファイルとして共有に数える", () => {
  expect(normPath("./prompts//a.md")).toBe("prompts/a.md");
  expect(normPath("prompts/x/../a.md")).toBe("prompts/a.md");
  const steps = STEPS.map((s) =>
    s.id === "redo" && s.prompt
      ? { ...s, prompt: { ...s.prompt, path: "./prompts/make.md" } }
      : s,
  );
  const d = detail(FOLDER, "v1", { steps });
  const make = d.steps.find((s) => s.id === "make") as FlowDetailStep;
  const next = setPrompt(d, emptyDraft(), make, "新");
  expect(Object.keys(next.steps).sort()).toEqual(["make", "redo"]);
});

it("editModel: 読み直しでプロンプトの指す先が変わったステップの直しは外し、送った分だけを引く", () => {
  const draft = setPrompt(D, emptyDraft(), find("make"), "新");
  const moved = detail(FOLDER, "v2", {
    steps: STEPS.map((s) =>
      s.id === "make" && s.prompt
        ? { ...s, prompt: { ...s.prompt, path: "prompts/other.md" } }
        : s,
    ),
  });
  const r = reconcileDraft(moved, draft);
  expect(r.dropped).toEqual(["make"]);
  expect(r.draft.steps.make).toBeUndefined();
  const both = setBudget(draft, find("make"), "7");
  const rest = subtractSent(setBudget(both, find("make"), "8"), both);
  expect(rest.steps.make).toEqual({ budget_usd: "8" });
});
