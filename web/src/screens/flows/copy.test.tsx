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
  FlowListItem,
  FlowListResponse,
} from "../../api/types.gen.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// フローの複製のボタン・知らせ・選べるようにする道の案内。値は架空のもの（フローの名前は実際の名前に似せない）。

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

const BASE = flow({ name: "base-1" });
const BROKEN = flow({
  name: "mine-broken",
  custom: true,
  version: null,
  copyable: false,
  check: {
    error_count: 1,
    problems: [],
    status: "errors",
    unchecked_reason: null,
  },
  usage: { state: "unusable", system_display_name: null },
});
const UNREADABLE = flow({
  name: "mine-unreadable",
  custom: true,
  version: null,
  copyable: false,
});
const PLAIN = flow({ name: "mine-plain", custom: true, version: null });
const PICKED = flow({
  name: "mine-picked",
  custom: true,
  version: null,
  usage: { state: "selectable", system_display_name: null },
});
const COPIED = flow({
  name: "base-1-copy",
  custom: true,
  display_name: "base-1 の表示名 のコピー",
  version: null,
  derived: {
    changed_since_copy: false,
    display_name: "base-1 の表示名",
    found: true,
    hash_short: "a1b2c3d4",
    name: "base-1",
    readable: true,
    version: "3.4.5",
  },
});

const list = (
  flows: FlowListItem[],
  connectors: string[],
): FlowListResponse => ({
  flow_connectors: connectors,
  flows,
  primary_engine: "claude",
});

const copyResult = (
  over: Partial<FlowCopyResponse> = {},
): FlowCopyResponse => ({
  commit: { commit: "abc1234", detail: null, outcome: "committed" },
  display_name: COPIED.display_name,
  name: COPIED.name,
  prompts_copied: 4,
  source: "base-1",
  ...over,
});

const LIST_URL = "/api/v1/workspaces/alpha/flows";
const COPY_URL = (name: string) => `POST ${LIST_URL}/${name}/copy`;

// 一覧の読み取りは、複製の前と後で別の本文を返す（複製の後の読み直しで新しい行が出る）。
async function open(
  hash: string,
  before: FlowListResponse,
  after: FlowListResponse,
  extra: Record<string, unknown> = {},
) {
  let reads = 0;
  window.location.hash = hash;
  const fakes = installFakes({
    ...fixtures(),
    [LIST_URL]: () =>
      new Response(JSON.stringify(reads++ === 0 ? before : after), {
        status: 200,
      }),
    ...extra,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByTestId("flows-screen");
  return fakes;
}

const rowOf = (name: string) => {
  const r = screen
    .getAllByTestId("flow-row")
    .find((x) => x.getAttribute("data-flow") === name);
  if (!r) throw new Error(`行が無い: ${name}`);
  return r;
};
const customRows = () =>
  within(screen.getByTestId("flow-group-custom"))
    .queryAllByTestId("flow-row")
    .map((r) => r.getAttribute("data-flow"));
const posts = (requests: { method: string; url: string }[]) =>
  requests.filter((r) => r.method === "POST");

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-0121f64e・AC-07fb6b51・AC-b2a64edf: 検査を通る定義の行には「複製」を出し、検査を通らない定義と中身を読めないフローの行には出さない", async () => {
  const body = list([BASE, PLAIN, BROKEN, UNREADABLE], []);
  await open("#/a/alpha/flows", body, body);
  await screen.findByTestId("flow-group-custom");
  const has = (n: string) => within(rowOf(n)).queryByTestId("flow-copy");
  expect(has("base-1")).not.toBeNull();
  expect(has("mine-plain")).not.toBeNull();
  expect(has("mine-broken")).toBeNull();
  expect(has("mine-unreadable")).toBeNull();
});

it("AC-a6ecf886・AC-b78ea7d5・AC-fd29966b: 一覧の行の「複製」を押すと、元の内部の名前で複製の API を 1 回呼び、カスタムの欄に新しい行が派生元の表示名と内部の名前つきで出る（元がシステムでも）", async () => {
  const { requests } = await open(
    "#/a/alpha/flows",
    list([PLAIN, BASE], ["tool"]),
    list([COPIED, PLAIN, BASE], ["tool"]),
    { [COPY_URL("base-1")]: copyResult() },
  );
  await screen.findByTestId("flow-group-custom");
  expect(customRows()).toEqual(["mine-plain"]);
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  await waitFor(() =>
    expect(customRows()).toEqual(["base-1-copy", "mine-plain"]),
  );
  expect(posts(requests).map((r) => r.url)).toEqual([
    `${LIST_URL}/base-1/copy`,
  ]);
  const derived = within(rowOf("base-1-copy")).getByTestId("flow-derived");
  expect(derived).toHaveTextContent("base-1 の表示名");
  expect(derived).toHaveTextContent("base-1");
});

it("AC-a6ecf886: 元がカスタムのフローでも、その行の「複製」で同じように複製の API を呼ぶ", async () => {
  const { requests } = await open(
    "#/a/alpha/flows",
    list([PLAIN], []),
    list([PLAIN], []),
    { [COPY_URL("mine-plain")]: copyResult({ source: "mine-plain" }) },
  );
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("mine-plain")).getByTestId("flow-copy"));
  await screen.findByTestId("flow-copy-done");
  expect(posts(requests).map((r) => r.url)).toEqual([
    `${LIST_URL}/mine-plain/copy`,
  ]);
});

it("AC-ac4ce382・AC-2276ab23・AC-ed9b4093・AC-bd6eafbc・AC-3e9c86cf・AC-b6a89815・AC-6b0b9d05: 複製の後の知らせに、「複製しました」・新しい表示名（詳細へのリンク）・プロンプトの本数・置き場所・選ばれない注意・「対話の欄で伝える」が出る。サブエージェントの控えは数えない", async () => {
  await open(
    "#/a/alpha/flows",
    list([BASE], ["tool"]),
    list([COPIED, BASE], ["tool"]),
    { [COPY_URL("base-1")]: copyResult() },
  );
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  const done = await screen.findByTestId("flow-copy-done");
  expect(done).toHaveTextContent(
    "複製しました: 「base-1 の表示名 のコピー」（プロンプト 4 本も一緒に）。置き場所: カスタム（alpha）",
  );
  expect(within(done).getByTestId("flow-copy-link")).toHaveAttribute(
    "href",
    "#/a/alpha/flows/base-1-copy",
  );
  const notice = screen.getByTestId("flow-copy-notice");
  expect(notice).not.toHaveTextContent("サブエージェント");
  expect(
    within(notice).getByTestId("flow-copy-not-selected"),
  ).toHaveTextContent("新しい名前の複製は、そのままではタスクで選ばれません");
  expect(within(notice).queryByTestId("flow-command")).toBeNull();
  expect(notice.textContent).not.toMatch(/flywheel |ターミナル/);
  expect(
    within(notice).getByRole("button", { name: /対話の欄で伝える/ }),
  ).toBeInTheDocument();
});

it("AC-2276ab23: 知らせの新しい表示名を押すと、そのフローの詳細が開く", async () => {
  await open("#/a/alpha/flows", list([BASE], []), list([COPIED, BASE], []), {
    [COPY_URL("base-1")]: copyResult(),
    [`${LIST_URL}/base-1-copy`]: {
      check: PASS,
      flow: COPIED,
      flow_connectors: [],
      limits: [],
      readable: true,
      steps: [],
    },
  });
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  fireEvent.click(await screen.findByTestId("flow-copy-link"));
  await waitFor(() =>
    expect(window.location.hash).toBe("#/a/alpha/flows/base-1-copy"),
  );
  expect(await screen.findByTestId("flow-detail-name")).toHaveTextContent(
    "base-1 の表示名 のコピー",
  );
});

it("AC-177720ce: コミットできなかったときは、複製はできたことと、コミットできなかったことを出し、新しい行も出す", async () => {
  await open("#/a/alpha/flows", list([BASE], []), list([COPIED, BASE], []), {
    [COPY_URL("base-1")]: copyResult({
      commit: { commit: null, detail: "hook が拒否", outcome: "failed" },
    }),
  });
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  const failed = await screen.findByTestId("flow-copy-commit-failed");
  expect(failed).toHaveTextContent(
    "複製はできましたが、コミットできませんでした",
  );
  expect(failed).toHaveTextContent("hook が拒否");
  expect(screen.getByTestId("flow-copy-done")).toHaveTextContent(
    "複製しました",
  );
  await waitFor(() => expect(customRows()).toContain("base-1-copy"));
});

it("複製が成功してコミットできたときは、コミットできなかった旨を出さない", async () => {
  await open("#/a/alpha/flows", list([BASE], []), list([COPIED, BASE], []), {
    [COPY_URL("base-1")]: copyResult(),
  });
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  await screen.findByTestId("flow-copy-done");
  expect(screen.queryByTestId("flow-copy-commit-failed")).toBeNull();
});

it("複製そのものが失敗したときは「複製できませんでした」と API が返した理由を出し、カスタムの欄に新しい行を足さず、一覧を読み直さない", async () => {
  const { requests } = await open(
    "#/a/alpha/flows",
    list([BASE], []),
    list([COPIED, BASE], []),
    {
      [COPY_URL("base-1")]: () =>
        new Response(
          JSON.stringify({
            error: { code: "conflict", message: "置き場がふさがっています" },
          }),
          { status: 409 },
        ),
    },
  );
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  const failed = await screen.findByTestId("flow-copy-failed");
  expect(failed).toHaveTextContent("複製できませんでした");
  expect(failed).toHaveTextContent("置き場がふさがっています");
  expect(screen.queryByTestId("flow-copy-done")).toBeNull();
  expect(customRows()).toEqual([]);
  expect(requests.filter((r) => r.url === LIST_URL)).toHaveLength(1);
});

it("AC-531cf23c・AC-9d832f90: 詳細の頭に「複製」があり、押すと複製の API を呼んで知らせを出す。複製できない定義の詳細の頭には出さない", async () => {
  const detail = (f: FlowListItem) => ({
    check: f.check,
    flow: f,
    flow_connectors: ["tool"],
    limits: [],
    readable: true,
    steps: [],
  });
  const { requests } = await open(
    "#/a/alpha/flows/base-1",
    list([BASE], ["tool"]),
    list([COPIED, BASE], ["tool"]),
    {
      [`${LIST_URL}/base-1`]: detail(BASE),
      [COPY_URL("base-1")]: copyResult(),
    },
  );
  const head = await screen.findByTestId("flow-detail-head");
  fireEvent.click(within(head).getByTestId("flow-copy"));
  expect(await screen.findByTestId("flow-copy-done")).toHaveTextContent(
    "複製しました",
  );
  expect(posts(requests).map((r) => r.url)).toEqual([
    `${LIST_URL}/base-1/copy`,
  ]);
});

it("AC-9d832f90: 中身を読めない定義の詳細の頭には「複製」を出さない", async () => {
  await open(
    "#/a/alpha/flows/mine-unreadable",
    list([UNREADABLE], []),
    list([UNREADABLE], []),
    {
      [`${LIST_URL}/mine-unreadable`]: {
        check: UNREADABLE.check,
        flow: UNREADABLE,
        flow_connectors: [],
        limits: [],
        readable: false,
        steps: [],
      },
    },
  );
  await screen.findByTestId("flow-detail-head");
  expect(screen.queryByTestId("flow-copy")).toBeNull();
});

it("AC-c9674517・AC-7ae1e7ba: 使われ方の印の無いカスタムのフローの詳細の頭に「対話の欄で伝える」を出し、押すと表示名入りの下書きが入る。印のあるフローとシステムのフローには出さない", async () => {
  const detail = (f: FlowListItem, connectors: string[]) => ({
    check: f.check,
    flow: f,
    flow_connectors: connectors,
    limits: [],
    readable: true,
    steps: [],
  });
  await open("#/a/alpha/flows/mine-plain", list([], []), list([], []), {
    [`${LIST_URL}/mine-plain`]: detail(PLAIN, ["tool"]),
  });
  const guide = await screen.findByTestId("flow-detail-guide");
  expect(guide.textContent).not.toMatch(/flywheel |ターミナル/);
  expect(within(guide).queryByTestId("flow-command")).toBeNull();
  fireEvent.click(
    within(guide).getByRole("button", { name: /対話の欄で伝える/ }),
  );
  await waitFor(() => expect(box()).toHaveFocus());
  expect(box().value).toBe("「mine-plain の表示名」を計画で選べるようにして");
  document.body.innerHTML = "";
  vi.unstubAllGlobals();

  for (const f of [PICKED, BASE]) {
    await open(`#/a/alpha/flows/${f.name}`, list([], []), list([], []), {
      [`${LIST_URL}/${f.name}`]: detail(f, ["tool"]),
    });
    await screen.findByTestId("flow-detail-head");
    expect(screen.queryByTestId("flow-detail-guide")).toBeNull();
    expect(screen.queryByTestId("flow-tell-chat")).toBeNull();
    document.body.innerHTML = "";
    vi.unstubAllGlobals();
  }
});

it("AC-51aa2bd2: 画面に、委譲先の宣言を書き換える操作（ボタン）を置かない。複製の API のほかに書き込みは呼ばない", async () => {
  const { requests } = await open(
    "#/a/alpha/flows",
    list([BASE, PLAIN], ["tool"]),
    list([COPIED, BASE, PLAIN], ["tool"]),
    { [COPY_URL("base-1")]: copyResult() },
  );
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  await screen.findByTestId("flow-copy-done");
  const labels = screen.getAllByRole("button").map((b) => b.textContent ?? "");
  for (const l of labels) {
    expect(l).not.toMatch(/宣言|操作を足|選べるように|add-flow-operation/);
  }
  expect(posts(requests).map((r) => r.url)).toEqual([
    `${LIST_URL}/base-1/copy`,
  ]);
});

it("コミットしなかった結果（除外・Git の作業ツリーではない）も、コミットされたと読めないように知らせる", async () => {
  for (const [outcome, text] of [
    ["ignored", "Git の除外の対象なので、コミットしていません"],
    ["not_git", "Git の作業ツリーではないので、コミットしていません"],
  ] as const) {
    await open("#/a/alpha/flows", list([BASE], []), list([COPIED, BASE], []), {
      [COPY_URL("base-1")]: copyResult({
        commit: { commit: null, detail: null, outcome },
      }),
    });
    await screen.findByTestId("flow-group-custom");
    fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
    expect(
      await screen.findByTestId("flow-copy-commit-failed"),
    ).toHaveTextContent(text);
    document.body.innerHTML = "";
    vi.unstubAllGlobals();
  }
});

const box = () =>
  screen.getByRole("textbox", {
    name: "オーケストレーターへの文",
  }) as HTMLTextAreaElement;
const noticeButton = () =>
  within(screen.getByTestId("flow-copy-notice")).getByRole("button", {
    name: /対話の欄で伝える/,
  });

async function copiedNotice() {
  const fakes = await open(
    "#/a/alpha/flows",
    list([BASE], []),
    list([COPIED, BASE], []),
    { [COPY_URL("base-1")]: copyResult() },
  );
  await screen.findByTestId("flow-group-custom");
  fireEvent.click(within(rowOf("base-1")).getByTestId("flow-copy"));
  await screen.findByTestId("flow-copy-done");
  return fakes;
}

it("AC-7ae1e7ba・AC-d1cfdcab・AC-4cb35088: 複製の後の知らせの「対話の欄で伝える」を押すと、表示名入りの下書きが入力欄に入ってフォーカスが移り、何も送信されない", async () => {
  const { requests } = await copiedNotice();
  const before = requests.length;
  fireEvent.click(noticeButton());
  await waitFor(() => expect(box()).toHaveFocus());
  expect(box().value).toBe(
    "「base-1 の表示名 のコピー」を計画で選べるようにして",
  );
  // 押しただけでは、書き込み（POST など）も会話の作成も送信も起きない
  expect(posts(requests.slice(before))).toEqual([]);
  expect(requests.slice(before).filter((r) => r.method !== "GET")).toEqual([]);
});

it("AC-8e958483・AC-2f128e60: 書きかけの文は残して改行して下書きを足し、末尾に同じ下書きがあれば重ねない", async () => {
  await copiedNotice();
  fireEvent.change(box(), { target: { value: "書きかけ" } });
  fireEvent.click(noticeButton());
  const draft = "「base-1 の表示名 のコピー」を計画で選べるようにして";
  expect(box().value).toBe(`書きかけ\n${draft}`);
  fireEvent.click(noticeButton());
  expect(box().value).toBe(`書きかけ\n${draft}`);
});

it("AC-d1cfdcab: たたんだ対話の欄は、「対話の欄で伝える」で開く", async () => {
  await copiedNotice();
  fireEvent.click(screen.getByRole("button", { name: "対話の欄をたたむ" }));
  fireEvent.click(noticeButton());
  await waitFor(() => expect(box()).toHaveFocus());
  expect(box().value).toBe(
    "「base-1 の表示名 のコピー」を計画で選べるようにして",
  );
});
