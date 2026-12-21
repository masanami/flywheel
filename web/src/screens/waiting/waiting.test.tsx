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
import type { StatusNeedsHuman } from "../../api/types.gen.ts";
import { ACCEPTED_MS } from "../../parts/decision.ts";
import { buildWaitingRows } from "../../shell/waitingRows.ts";
import {
  FakeEventSource,
  type Recorded,
  emptyStatus,
  fixtures,
  installFakes,
  operationNotice,
} from "../../testing/fakes.ts";

// 枠が自動で送る待ちの知らせを除いて、画面の操作を数える。
const isAction = (r: Recorded) =>
  r.method === "POST" && !r.url.endsWith("/chat/waiting");

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  for (const m of document.head.querySelectorAll("meta[name=flywheel-csrf]"))
    m.remove();
});

const answer = { id: "C-1", title: "回答待ちの課題", status: "awaiting_human" };
const plan = {
  id: "C-2",
  title: "計画の課題",
  status: "awaiting_plan_approval",
};
const question = {
  awaiting_human: true,
  workspace: "alpha",
  challenge_id: "C-1",
  hold_id: "H-1",
  question: "alpha の問い",
  raised_at: "2026-10-12T07:00:00Z",
  task_id: "T-1",
  // 行を開くと答えの欄（選択肢）を描くので、API と同じく選択肢の配列を持たせる。
  options: [],
};
const fleet = (challenges: unknown[]) => ({
  unreadable_workspaces: [],
  workspaces: [
    { name: "alpha", needs_human: { ...emptyStatus.needs_human, challenges } },
    {
      name: "beta",
      needs_human: { ...emptyStatus.needs_human, challenges: [answer] },
    },
  ],
});
const count = () =>
  within(screen.getByRole("navigation", { name: "エージェント" })).getByRole(
    "link",
    { name: /alpha/ },
  );
const heading = () => screen.getByRole("heading", { name: /^あなた待ち/ });
// 受け付けた ✓ を見せ終えるまで、偽のタイマーを進める（偽のタイマーは、その試験が使う間だけ。待ち合わせは実時間でも進む）。
const startFakeTimers = () => vi.useFakeTimers({ shouldAdvanceTime: true });
const afterAccepted = () => act(() => vi.advanceTimersByTimeAsync(ACCEPTED_MS));
// 行の見出し（行そのもの）。押すと開閉するボタンで、題名はリンクではない（#1770）。
const headOf = (row: HTMLElement) =>
  row.querySelector(":scope > .waiting-head") as HTMLElement;
// 見出しに name を含む行を探して、閉じていれば開く。
const openRow = async (name: string) => {
  const row = await waitFor(() => {
    const found = within(screen.getByTestId("waiting-rows"))
      .getAllByRole("listitem")
      .find((r) => headOf(r)?.textContent?.includes(name));
    expect(found).toBeDefined();
    return found as HTMLElement;
  });
  const head = headOf(row);
  if (head.getAttribute("aria-expanded") !== "true") fireEvent.click(head);
  return row;
};

it("横断の待ちを正本に、問いと AI の区分を合成し、再取得と相手の切り替えでも件数が一致する", async () => {
  let nh = fleet([answer, plan]);
  const responses = {
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        question,
        { ...question, workspace: "beta", question: "beta の問い" },
        { ...question, challenge_id: "C-3", question: "確認中の問い" },
      ],
      unreadable_workspaces: [],
    },
    "/api/v1/workspaces/alpha/status": {
      ...emptyStatus,
      parent_agent: { challenges: [plan, { id: "C-4", title: "親の番" }] },
      supervisor_checking: {
        challenges: [{ id: "C-3", title: "確認中の課題" }],
        count: 1,
      },
    },
  };
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes(responses);
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  expect(heading()).toHaveTextContent("2 件");
  expect(count()).toHaveTextContent("2");
  // 題名はリンクにしない。問いへは開いた中のリンクで行く（#1770）
  expect(screen.queryByRole("link", { name: "alpha の問い" })).toBeNull();
  await openRow("タスク T-1 の問い");
  expect(screen.getByText("alpha の問い")).toBeVisible();
  expect(
    screen.getByRole("link", { name: "タスク T-1 の詳細" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-1/tasks/T-1");
  expect(screen.queryByText("beta の問い")).toBeNull();
  expect(screen.queryByText("確認中の問い")).toBeNull();
  const ai = screen.getByRole("region", { name: /AI が対応中/ });
  expect(
    within(ai)
      .getAllByRole("link")
      .map((l) => l.getAttribute("href")),
  ).toEqual(["#/a/alpha/challenges/C-4", "#/a/alpha/challenges/C-3"]);
  nh = fleet([answer]);
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  expect(heading()).toHaveTextContent("1 件");
  expect(count()).toHaveTextContent("1");
  fireEvent.click(
    within(screen.getByRole("navigation", { name: "エージェント" })).getByRole(
      "link",
      { name: /beta/ },
    ),
  );
  await waitFor(() => expect(window.location.hash).toContain("/beta/"));
  await openRow("タスク T-1 の問い");
  await screen.findByText("beta の問い");
  expect(
    await screen.findByRole("link", { name: "タスク T-1 の詳細" }),
  ).toHaveAttribute("href", "#/a/beta/challenges/C-1/tasks/T-1");
  expect(heading()).toHaveTextContent("1 件");
  expect(requests.filter(isAction)).toEqual([]);
});

it("問いが取得できなくても課題を残し、架空の待ち時間を出さない", async () => {
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/questions": () => new Response("{}", { status: 500 }),
    "/api/v1/needs-human": fleet([
      { ...challenge, wait_started_at: "2026-10-12T07:00:00Z" },
    ]),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  expect(heading()).toHaveTextContent("1 件");
  const row = await openRow(challenge.title);
  expect(headOf(row).querySelector(".waiting-title")?.textContent).toBe(
    challenge.title,
  );
  expect(within(row).getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1",
  );
  expect(screen.queryByText(/\d+ (時間|分)待ち/)).toBeNull();
  expect(row.querySelector(".waiting-body button")).toBeNull();
  expect(headOf(row)).not.toHaveTextContent("ほか");
});

it("問いの再取得に失敗したら古い問いを捨て、課題へのリンクを残し、成功後は新しい問いを表示する", async () => {
  let fail = false;
  let currentQuestion = question;
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": fleet([answer]),
    "/api/v1/questions": () =>
      fail
        ? new Response("{}", { status: 500 })
        : new Response(
            JSON.stringify({
              questions: [currentQuestion],
              unreadable_workspaces: [],
            }),
          ),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  await openRow("タスク T-1 の問い");
  expect(
    screen.getByRole("link", { name: "タスク T-1 の詳細" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-1/tasks/T-1");
  expect(screen.getByTestId("question-waited")).toBeInTheDocument();

  const refresh = async () => {
    await act(async () =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
  };
  fail = true;
  await refresh();
  expect(heading()).toHaveTextContent("1 件");
  expect(within(count()).getByTestId("waiting-count")).toHaveTextContent("1");
  expect(screen.queryByText(question.question)).toBeNull();
  expect(screen.queryByTestId("question-waited")).toBeNull();
  const row = await openRow(answer.title);
  expect(within(row).getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1",
  );

  fail = false;
  currentQuestion = {
    ...question,
    hold_id: "H-2",
    question: "新しい問い",
    task_id: "T-2",
  };
  await refresh();
  expect(heading()).toHaveTextContent("1 件");
  expect(within(count()).getByTestId("waiting-count")).toHaveTextContent("1");
  expect(screen.queryByText(question.question)).toBeNull();
  expect(
    screen.getByRole("link", { name: "タスク T-2 の詳細" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-1/tasks/T-2");
  expect(screen.getByTestId("question-waited")).toBeInTheDocument();
});

it("判断待ちの読み込み中・失敗・0件を区別する", async () => {
  let fail = true;
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () =>
      fail
        ? new Response("{}", { status: 500 })
        : new Response(JSON.stringify(fleet([]))),
  });
  render(<App />);
  await screen.findByText("読み込んでいます");
  await act(async () => FakeEventSource.latest.open());
  expect(heading()).not.toHaveTextContent("0 件");
  expect(screen.getByTestId("waiting-screen")).toHaveTextContent("読めません");
  fail = false;
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  expect(heading()).toHaveTextContent("0 件");
  expect(
    screen.getByText("あなたを待っているものはありません。"),
  ).toBeInTheDocument();
});

it("同じ種類の API 順を維持し、食い違いは課題単位、予算・分類・スロットは要素単位で数える", async () => {
  const nh = {
    ...emptyStatus.needs_human,
    challenges: [
      { ...plan, id: "C-20", title: "先の計画" },
      { ...plan, id: "C-8", title: "後の計画" },
    ],
    operations: [
      { id: "O-9", challenge_id: "C-9", summary: "先の操作", approvable: true },
      { id: "O-1", challenge_id: "C-1", summary: "後の操作", approvable: true },
      {
        id: "O-2",
        challenge_id: "C-2",
        summary: "承認できない操作",
        approvable: false,
      },
    ],
    discrepancies: [
      { challenge_id: "C-6", kinds: ["upstream_closed"] },
      {
        challenge_id: "C-3",
        kinds: ["upstream_updated"],
        notification_only: true,
      },
      { challenge_id: "C-2", kinds: ["dependency_cycle"], cycle_only: true },
      { challenge_id: "C-6", kinds: ["out_of_policy"] },
      { challenge_id: "C-5", kinds: ["upstream_commented"] },
    ],
    budget_exhausted: [
      { challenge_id: "C-4", task_id: "T-1" },
      { challenge_id: "C-4", task_id: "T-2" },
    ],
    triage: [
      { challenge_id: "C-4", run_id: "R-2", reason: "先の分類" },
      { challenge_id: "C-4", run_id: "R-1", reason: "後の分類" },
    ],
    slots: [
      { slot_id: "S-2", repo: "example/repo" },
      { slot_id: "S-1", repo: "example/repo" },
    ],
  };
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": {
      workspaces: [{ name: "alpha", needs_human: nh }],
      unreadable_workspaces: [],
    },
    "/api/v1/workspaces/alpha/status": {
      ...emptyStatus,
      parent_agent: {
        challenges: [
          { id: "C-4", title: "予算と分類の課題" },
          { id: "C-99", title: "スロット関連の課題" },
        ],
      },
    },
    "/api/v1/workspaces/alpha/challenges": {
      challenges: [
        {
          id: "C-99",
          title: "スロット関連の課題",
          card: { slot_ids: ["S-2"] },
        },
      ],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const rows = screen.getByTestId("waiting-rows");
  expect(heading()).toHaveTextContent("12 件");
  expect(within(count()).getByTestId("waiting-count")).toHaveTextContent("12");
  // 閉じた行の題名は太字の文字で、リンクを持たない（#1770）
  expect(within(rows).queryAllByRole("link")).toHaveLength(0);
  expect(
    [
      ...rows.querySelectorAll(":scope > li > .waiting-head .waiting-title"),
    ].map((t) => t.textContent),
  ).toEqual([
    "先の計画",
    "後の計画",
    "先の操作",
    "後の操作",
    // 題名が引けず課題の番号が題名になる行は、先頭の番号だけで、題名の欄は出さない。
    "S-2",
    "S-1",
  ]);
  // 開いた中に、課題の詳細へのリンク（「詳細」）が出る
  for (const [name, id] of [
    ["先の操作", "C-9"],
    ["C-6", "C-6"],
  ] as const) {
    const r = await openRow(name);
    expect(within(r).getByRole("link", { name: "詳細" })).toHaveAttribute(
      "href",
      `#/a/alpha/challenges/${id}`,
    );
  }
  expect(rows).toHaveTextContent("S-2");
  expect(rows).toHaveTextContent("S-1");
  expect(rows).not.toHaveTextContent("承認できない操作");
  expect(screen.getByRole("region", { name: /AI が対応中/ })).toHaveTextContent(
    "0 件",
  );
  // スロットの片付けの行は行き先が無いので、開いた中は「対話の欄で伝える」だけ（リンクは無い）。
  const slot = await openRow("S-2");
  expect(within(slot).queryByRole("link")).toBeNull();
  fireEvent.click(
    within(slot).getByRole("button", { name: "対話の欄で伝える" }),
  );
  // 行の題名の入った下書きが入る（送信はしない）。
  const slotBox = screen.getByRole("textbox", {
    name: "オーケストレーターへの文",
  }) as HTMLTextAreaElement;
  expect(slotBox.value).toMatch(
    /^「.*S-2.*」の作業場所の片付けについて伝えます。\n内容: $/,
  );
  expect(requests.filter(isAction)).toEqual([]);
});

const approvalSummary = (version: number) => ({
  approval: {
    kind: "plan",
    challenge_id: "C-2",
    title: "計画の課題",
    version,
    spec_path: null,
    spec_draft_answers: [],
    stages: {
      actual: null,
      expected: null,
      figure: null,
      issues: null,
      issues_answer: null,
      non_goals: null,
    },
    plan: {
      body: "本文",
      brief: null,
      summary: "計画の要旨の文",
      budget_usd: 30,
      budget_limit_usd: 45,
      budget_limit_reason: null,
      uses_integration: null,
      issue_repo: null,
      tasks: [],
      version,
      topics: [
        {
          title: "論点の題",
          decision: "決めたこと",
          questions: [
            {
              number: 1,
              question: "どちらにしますか。",
              recommended: 2,
              options: [
                { label: "案A", example: null },
                { label: "案B", example: null },
              ],
              answer: null,
            },
          ],
        },
      ],
    },
  },
});
const APPROVAL = "/api/v1/workspaces/alpha/challenges/C-2/approval";
const APPROVE = "POST /api/v1/workspaces/alpha/challenges/C-2/approve";

it("計画の承認の行を開くと要旨・費用の上限・決めてほしいこと（推奨つき）が出て、「承認」で版つきの承認が記録される。提案の行は「採用」の語で出る", async () => {
  const nh = fleet([
    { ...plan, id: "C-2", source: "chat" },
    {
      ...plan,
      id: "C-3",
      title: "取り込んだ提案",
      source: "issue",
      proposal: true,
    },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: approvalSummary(5),
    [APPROVE]: {
      cycle: { reason: "started", started: true },
      notice: operationNotice(
        "「計画の課題」の計画を承認しました。",
        "実装を始めます。",
      ),
    },
    "/api/v1/workspaces/alpha/challenges/C-3/approval": {
      approval: {
        ...approvalSummary(2).approval,
        challenge_id: "C-3",
        title: "取り込んだ提案",
      },
    },
    "POST /api/v1/workspaces/alpha/challenges/C-3/approve": {
      cycle: { reason: "started", started: true },
      notice: operationNotice(
        "「取り込んだ提案」の提案を採用しました。",
        "実装を始めます。",
      ),
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const rows = within(screen.getByTestId("waiting-rows")).getAllByRole(
    "listitem",
  );
  // 開くまでは中身を読まず、ボタンも無い
  expect(requests.some((r) => r.url === APPROVAL)).toBe(false);
  expect(screen.queryByRole("button", { name: "承認" })).toBeNull();
  const plan2 = await openRow("計画の課題");
  const panel = await within(plan2).findByTestId("plan-panel");
  // 要約は、規模の 1 行と決めてほしいこととボタンだけ（要旨・費用の上限・本文は詳細ページで読む）
  expect(within(panel).getByTestId("plan-panel-scale-line")).toHaveTextContent(
    "上限 45 USD",
  );
  expect(within(panel).queryByTestId("plan-panel-start-line")).toBeNull();
  expect(within(panel).queryByTestId("plan-panel-summary")).toBeNull();
  expect(within(panel).queryByTestId("plan-panel-brief")).toBeNull();
  expect(within(panel).queryByTestId("plan-panel-budget")).toBeNull();
  expect(panel).toHaveTextContent("決めてほしいこと");
  expect(panel).toHaveTextContent("案B 推奨");
  expect(
    within(panel).getByRole("button", { name: "おすすめのまま承認" }),
  ).toBeInTheDocument();
  expect(within(panel).queryByRole("button", { name: "採用" })).toBeNull();
  // 詳細ページへのリンクは 1 つだけ（「計画を見る」と「詳細」を 1 つにまとめた）
  expect(within(plan2).getAllByRole("link", { name: "詳細" })).toHaveLength(1);
  expect(within(plan2).queryByRole("link", { name: "計画を見る" })).toBeNull();
  // 計画の論点への答えは画面から受けられないので、対話の欄へつなぐ（課題の題名と計画の問いへの答えの下書き）
  fireEvent.click(
    within(panel).getByRole("button", { name: "対話の欄で答える" }),
  );
  expect(
    screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toHaveValue("「計画の課題」の計画の問いに答えます。\n答え: ");
  fireEvent.click(
    within(panel).getByRole("button", { name: "おすすめのまま承認" }),
  );
  await screen.findByTestId("operation-text");
  expect(screen.getByTestId("operation-text")).toHaveTextContent(
    "「計画の課題」の計画を承認しました。実装を始めます。",
  );
  const post = requests.find((r) => r.url.endsWith("C-2/approve"));
  expect(post?.method).toBe("POST");
  expect(post?.body).toBe('{"version":5}');

  const proposal = await openRow("取り込んだ提案");
  const p = await within(proposal).findByTestId("plan-panel");
  expect(within(p).queryByRole("button", { name: /承認/ })).toBeNull();
  fireEvent.click(within(p).getByRole("button", { name: "採用" }));
  await screen.findByText(/「取り込んだ提案」の提案を採用しました。/);
  expect(requests.find((r) => r.url.endsWith("C-3/approve"))?.body).toBe(
    '{"version":2}',
  );
  // 操作ごとに 1 つずつ出る
  expect(screen.getAllByTestId("operation-text")).toHaveLength(2);
});

it("提案の行の種類の語は「提案」、それ以外の計画の承認は「計画の承認」のまま", async () => {
  const nh = fleet([
    { ...plan, id: "C-2", source: "issue", proposal: true },
    { ...plan, id: "C-3", title: "対話で頼んだ計画", source: "chat" },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const rows = within(screen.getByTestId("waiting-rows")).getAllByRole(
    "listitem",
  );
  expect(
    rows.map((r) => r.querySelector(".waiting-kind")?.textContent),
  ).toEqual(["提案", "計画の承認"]);
  // 種類の語は札の部品で出し、計画の承認は AI の色の種類
  expect(
    rows.map((r) =>
      r.querySelector(".waiting-kind.tag")?.getAttribute("data-tone"),
    ),
  ).toEqual(["plain", "ai"]);
});

// #1734・#1752: 完了確認は問いと見分けるため専用の色（青み）。緑（動いている）は実際に動いているときだけ。
it("区分の札は 完了確認＝専用の色、問い＝人の番、計画の承認＝AI、提案＝無色 で、動いている（緑）は使わない", async () => {
  const nh = fleet([
    {
      id: "C-4",
      title: "完了確認の課題",
      status: "awaiting_completion_approval",
    },
    answer,
    { ...plan, id: "C-2", source: "chat" },
    {
      ...plan,
      id: "C-3",
      title: "取り込んだ提案",
      source: "issue",
      proposal: true,
    },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const rows = within(screen.getByTestId("waiting-rows")).getAllByRole(
    "listitem",
  );
  const tones = Object.fromEntries(
    rows.map((r) => {
      const tag = r.querySelector(".waiting-kind.tag");
      return [tag?.textContent, tag?.getAttribute("data-tone")];
    }),
  );
  expect(tones).toEqual({
    完了確認: "confirm",
    問い: "human",
    計画の承認: "ai",
    提案: "plain",
  });
  // #1762: 種類の札は塗りの形（試作 v8）
  for (const r of rows)
    expect(r.querySelector(".waiting-kind.tag")).toHaveAttribute(
      "data-fill",
      "true",
    );
});

// #1770: 行そのもの（見出し）を押すと開閉する。見出しはボタンの役割で aria-expanded を持ち、題名はリンクにしない。
it("あなた待ちの行は、見出しを押すと開閉し、題名はリンクでなく、開いた中に「詳細」のリンクが出る", async () => {
  const nh = fleet([
    {
      id: "C-4",
      title: "完了確認の課題",
      status: "awaiting_completion_approval",
    },
    { ...plan, id: "C-2", source: "chat" },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const rows = within(screen.getByTestId("waiting-rows")).getAllByRole(
    "listitem",
  );
  expect(rows).toHaveLength(2);
  // 見出しの下の 1 行の説明（試作 v8 の .st-lead）
  expect(screen.getByText(/行を押すと中身と推奨が出て/)).toHaveClass(
    "screen-lead",
  );
  // 「開く」のボタンはもう無い。見出しそのものが開閉のボタン。
  expect(screen.queryByRole("button", { name: "開く" })).toBeNull();
  for (const r of rows) {
    const head = headOf(r);
    expect(head.tagName).toBe("BUTTON");
    expect(head).toHaveAttribute("aria-expanded", "false");
    expect(within(head).queryByRole("link")).toBeNull();
    expect(head.querySelector(".waiting-title")?.tagName).toBe("SPAN");
    expect(within(r).queryByRole("link", { name: "詳細" })).toBeNull();
  }
  const row = rows.find((r) =>
    r.textContent?.includes("完了確認の課題"),
  ) as HTMLElement;
  const head = headOf(row);
  expect(head).toHaveAccessibleName(/完了確認の課題/);
  fireEvent.click(head);
  expect(head).toHaveAttribute("aria-expanded", "true");
  const body = document.getElementById(
    head.getAttribute("aria-controls") ?? "",
  );
  expect(row).toContainElement(body);
  expect(within(row).getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-4",
  );
  expect(row).toHaveAttribute("data-open", "true");
  fireEvent.click(head);
  expect(head).toHaveAttribute("aria-expanded", "false");
  expect(within(row).queryByRole("link", { name: "詳細" })).toBeNull();
  expect(row).not.toHaveAttribute("data-open");
});

it("承認の版が変わっていたら承認せずに知らせ、読み直した計画を出す", async () => {
  const nh = fleet([{ ...plan, id: "C-2", source: "chat" }]);
  window.location.hash = "#/a/alpha/waiting";
  let version = 5;
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: () => new Response(JSON.stringify(approvalSummary(version))),
    [APPROVE]: () => {
      version = 6;
      return new Response(
        JSON.stringify({ error: { code: "conflict", message: "版が違う" } }),
        { status: 409 },
      );
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("計画の課題");
  fireEvent.click(
    await within(row).findByRole("button", { name: "おすすめのまま承認" }),
  );
  await within(row).findByText(/計画が変わりました/);
  expect(screen.queryByTestId("operation-text")).toBeNull();
  expect(requests.filter(isAction)).toHaveLength(1);
  // 読み直した版 6 の要約を読み、次の承認はその版で送られる
  expect(requests.filter((r) => r.url === APPROVAL).length).toBeGreaterThan(1);
  fireEvent.click(
    within(row).getByRole("button", { name: "おすすめのまま承認" }),
  );
  await waitFor(() =>
    expect(requests.filter(isAction).at(-1)?.body).toBe('{"version":6}'),
  );
});

const q = (hold: string, over: Record<string, unknown> = {}) => ({
  ...question,
  hold_id: hold,
  question: `問い ${hold}`,
  check: `chk-${hold}`,
  options: [
    { id: "a", label: "案A", description: "", button: true },
    { id: "b", label: "案B", description: "", button: false },
  ],
  from_status: "awaiting_human",
  run_id: null,
  scope: "challenge",
  supervisor_findings: null,
  supervisor_recommendation: null,
  title: "t",
  ...over,
});

it("問いの行を開くと、ボタンで選べる選択肢だけがボタンになり、答えても残りの問いが行に出て、全部答えたときだけ消える", async () => {
  let qs = [q("H-1"), q("H-2")];
  let nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": () =>
      new Response(
        JSON.stringify({ questions: qs, unreadable_workspaces: [] }),
      ),
    "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-1/answer": () => {
      qs = qs.filter((x) => x.hold_id !== "H-1");
      return new Response(
        JSON.stringify({
          cycle: { started: false },
          hold: {},
          notice: operationNotice(
            "「回答待ちの課題」の問いに「案A」で答えました。",
          ),
        }),
      );
    },
    "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-2/answer": () => {
      qs = [];
      nh = fleet([]);
      return new Response(
        JSON.stringify({
          cycle: { started: false },
          hold: {},
          notice: operationNotice(
            "「回答待ちの課題」の問いに「案A」で答えました。",
          ),
        }),
      );
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  // ボタンで選べる選択肢だけがボタン。選べない選択肢には「対話で伝えてください」
  expect(within(row).getAllByTestId("hold-option-button")).toHaveLength(2);
  expect(within(row).getAllByTestId("hold-option-conversation")).toHaveLength(
    2,
  );
  startFakeTimers();
  fireEvent.click(
    within(row).getAllByRole("button", { name: "案A" })[0] as HTMLElement,
  );
  fireEvent.click(await within(row).findByTestId("hold-confirm-send"));
  await screen.findByTestId("operation-text");
  expect(requests.find((r) => r.url.endsWith("H-1/answer"))?.body).toBe(
    '{"option":"a","check":"chk-H-1"}',
  );
  // 答えた問いは ✓ を 2 秒見せ、その間も残りの問いに続けて答えられる。2 秒の後に、答えた問いだけが外れる
  expect(within(row).getByTestId("decision-accepted")).toBeVisible();
  expect(within(row).getByText("問い H-1")).toBeVisible();
  await afterAccepted();
  await waitFor(() =>
    expect(within(row).getAllByTestId("hold-option-button")).toHaveLength(1),
  );
  expect(within(row).queryByText("問い H-1")).toBeNull();
  expect(screen.getByTestId("waiting-rows")).toContainElement(row);
  fireEvent.click(within(row).getByRole("button", { name: "案A" }));
  fireEvent.click(await within(row).findByTestId("hold-confirm-send"));
  await waitFor(() =>
    expect(requests.some((r) => r.url.endsWith("H-2/answer"))).toBe(true),
  );
  // 全部答え終わって、✓ を見せ終えたときだけ、行が消える
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  expect(screen.getByTestId("waiting-rows")).toContainElement(row);
  await afterAccepted();
  await waitFor(() => expect(screen.queryByTestId("waiting-rows")).toBeNull());
  expect(screen.getAllByTestId("operation-text")).toHaveLength(2);
  expect(screen.getAllByTestId("operation-text")[1]).toHaveTextContent(
    "で答えました",
  );
});

it("照合が古くて回答が 409 のときは記録せず、読み直しを促す", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": { questions: [q("H-1")], unreadable_workspaces: [] },
    "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-1/answer": () =>
      new Response(
        JSON.stringify({ error: { code: "hold_changed", message: "x" } }),
        {
          status: 409,
        },
      ),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  fireEvent.click(within(row).getByRole("button", { name: "案A" }));
  fireEvent.click(await within(row).findByTestId("hold-confirm-send"));
  await within(row).findByTestId("hold-changed");
  expect(screen.queryByTestId("operation-text")).toBeNull();
});

it("ボタンで選べる選択肢が無い問いには、ボタンの代わりに「対話の欄で伝える」が出て、押すと入力欄へ移る", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        q("H-1", { options: [], check: "" }),
        q("H-2", {
          options: [{ id: "b", label: "案B", description: "", button: false }],
        }),
      ],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  expect(within(row).queryByTestId("hold-option-button")).toBeNull();
  const chatButtons = within(row).getAllByRole("button", {
    name: /^対話の欄で伝える/,
  });
  expect(chatButtons).toHaveLength(2);
  fireEvent.click(chatButtons[0] as HTMLElement);
  expect(
    (
      screen.getByRole("textbox", {
        name: "オーケストレーターへの文",
      }) as HTMLTextAreaElement
    ).value,
  ).toContain("（H-1）に答えます。\n答え: ");
  expect(requests.filter(isAction)).toEqual([]);
});

it("仕様の下書きの保留（問いが複数）の行には回答のボタンも「対話の欄で伝える」も出ず、「詳細」が課題の詳細へ移す。「詳細」のリンクは二重に出ない", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        q("H-1", {
          question: "仕様の下書きに、決めないと進まない問いが 4 件残りました。",
          options: [
            {
              id: "answer",
              label: "推奨のまま進める",
              description: "",
              button: true,
            },
            {
              id: "skip",
              label: "仕様の文書なしで計画する",
              description: "",
              button: true,
            },
          ],
          spec_draft_questions: 4,
        }),
      ],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  expect(within(row).queryByTestId("hold-option-button")).toBeNull();
  expect(within(row).queryByTestId("hold-options")).toBeNull();
  expect(
    within(row).queryByRole("button", { name: "対話の欄で答える" }),
  ).toBeNull();
  expect(within(row).getByTestId("spec-draft-pointer")).toHaveTextContent(
    "問いが 4 件残っています",
  );
  const link = within(row).getByRole("link", { name: "詳細" });
  expect(link).toHaveAttribute("href", "#/a/alpha/challenges/C-1");
  expect(within(row).getAllByRole("link", { name: "詳細" })).toHaveLength(1);
  expect(requests.filter(isAction)).toEqual([]);
});

it("回数の上限で止まった仕様の下書きの保留（問いが 1 件）の行でも、「いまの下書きで計画へ進む」などのボタンは出ず、「詳細」へ誘導する", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        q("H-1", {
          question:
            "仕様の下書きづくりが回数の上限に達しました。問いが 1 件残っています。",
          options: [
            {
              id: "proceed",
              label: "いまの下書きで計画へ進む",
              description: "",
              button: true,
            },
            {
              id: "skip",
              label: "仕様の文書なしで計画する",
              description: "",
              button: true,
            },
          ],
          spec_draft_questions: 1,
        }),
      ],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  expect(within(row).queryByTestId("hold-option-button")).toBeNull();
  expect(within(row).queryByTestId("hold-options")).toBeNull();
  expect(
    within(row).queryByRole("button", { name: "いまの下書きで計画へ進む" }),
  ).toBeNull();
  expect(
    within(row).queryByRole("button", { name: "仕様の文書なしで計画する" }),
  ).toBeNull();
  expect(within(row).getByTestId("spec-draft-pointer")).toHaveTextContent(
    "問いが 1 件残っています",
  );
  const link = within(row).getByRole("link", { name: "詳細" });
  expect(link).toHaveAttribute("href", "#/a/alpha/challenges/C-1");
  expect(requests.filter(isAction)).toEqual([]);
});

it("仕様の下書きの保留と通常の選択肢つきの問いが並ぶ行では、下書きの保留だけが誘導に替わり、通常の問いは行の中のボタンで答えられる", async () => {
  let qs = [
    q("H-1", { spec_draft_questions: 2, question: "仕様の下書きの問い" }),
    q("H-2", { spec_draft_questions: null, question: "通常の問い" }),
  ];
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": () =>
      new Response(
        JSON.stringify({ questions: qs, unreadable_workspaces: [] }),
      ),
    "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-2/answer": () => {
      qs = qs.filter((x) => x.hold_id !== "H-2");
      return new Response(
        JSON.stringify({
          cycle: { started: false },
          hold: {},
          notice: operationNotice(
            "「回答待ちの課題」の問いに「案A」で答えました。",
          ),
        }),
      );
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  expect(within(row).getByTestId("spec-draft-pointer")).toBeInTheDocument();
  // 通常の問いのボタンだけが出る（下書きの保留の「案A」は出ない）
  const holds = within(row).getAllByTestId("now-answer-hold");
  expect(holds).toHaveLength(1);
  expect(holds[0]).toHaveAttribute("data-hold", "H-2");
  expect(within(row).getByText("通常の問い")).toBeVisible();
  fireEvent.click(within(row).getByRole("button", { name: "案A" }));
  fireEvent.click(await within(row).findByTestId("hold-confirm-send"));
  await waitFor(() =>
    expect(requests.some((r) => r.url.endsWith("H-2/answer"))).toBe(true),
  );
  expect(requests.some((r) => r.url.endsWith("H-1/answer"))).toBe(false);
});

it("通常の選択肢つきの問いの行では、選択肢の名前がボタンに 1 回だけ出て、その場で答えられる", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": { questions: [q("H-1")], unreadable_workspaces: [] },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  expect(within(row).queryByTestId("spec-draft-pointer")).toBeNull();
  const button = within(row).getByTestId("hold-option-button");
  expect(button).toHaveTextContent("案A");
  expect(within(row).getAllByText("案A")).toHaveLength(1);
});

const REJECT = "POST /api/v1/workspaces/alpha/challenges/C-2/reject";
const rejected = {
  cycle: { reason: "started", started: true },
  notice: operationNotice("「計画の課題」の計画を却下しました。"),
  running_releases: [],
  withdrawn_releases: [],
};

it("#1574: 計画の承認の行の「却下」は理由が空の間は押せず、版と理由を送る。提案の行には「却下」が出ない", async () => {
  const nh = fleet([
    { ...plan, id: "C-2", source: "chat" },
    {
      ...plan,
      id: "C-3",
      title: "取り込んだ提案",
      source: "issue",
      proposal: true,
    },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: approvalSummary(5),
    [REJECT]: rejected,
    "/api/v1/workspaces/alpha/challenges/C-3/approval": approvalSummary(2),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const proposal = await openRow("取り込んだ提案");
  const p = await within(proposal).findByTestId("plan-panel");
  expect(within(p).queryByRole("button", { name: "却下" })).toBeNull();

  const row = await openRow("計画の課題");
  const button = await within(row).findByRole("button", { name: "却下" });
  const reason = within(row).getByRole("textbox", { name: "却下の理由" });
  expect(button).toBeDisabled();
  fireEvent.change(reason, { target: { value: "  \n " } });
  expect(button).toBeDisabled();
  fireEvent.change(reason, { target: { value: "範囲が広すぎる" } });
  fireEvent.click(button);
  await screen.findByText("「計画の課題」の計画を却下しました。");
  const posts = requests.filter(isAction);
  expect(posts).toHaveLength(1);
  expect(posts[0]?.url).toBe("/api/v1/workspaces/alpha/challenges/C-2/reject");
  expect(JSON.parse(posts[0]?.body ?? "")).toEqual({
    version: 5,
    reason: "範囲が広すぎる",
  });
});

it("#1649: 改修の提案の行には「採用」「見送り」に加えて「却下」が出て、理由と版を送って却下できる。Issue から来た提案には出ない", async () => {
  const nh = fleet([
    {
      ...plan,
      id: "C-2",
      title: "改修の提案",
      source: "improvement",
      proposal: true,
    },
    {
      ...plan,
      id: "C-3",
      title: "取り込んだ提案",
      source: "issue",
      proposal: true,
    },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: approvalSummary(5),
    [REJECT]: rejected,
    "/api/v1/workspaces/alpha/challenges/C-3/approval": approvalSummary(2),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const issue = await openRow("取り込んだ提案");
  const ip = await within(issue).findByTestId("plan-panel");
  expect(within(ip).getByRole("button", { name: "採用" })).toBeInTheDocument();
  expect(within(ip).queryByRole("button", { name: "却下" })).toBeNull();

  const row = await openRow("改修の提案");
  const panel = await within(row).findByTestId("plan-panel");
  expect(
    within(panel).getByRole("button", { name: "採用" }),
  ).toBeInTheDocument();
  expect(
    within(panel).getByRole("button", { name: "見送り" }),
  ).toBeInTheDocument();
  const button = within(panel).getByRole("button", { name: "却下" });
  const reason = within(panel).getByRole("textbox", { name: "却下の理由" });
  expect(button).toBeDisabled();
  fireEvent.change(reason, { target: { value: "もう要らない" } });
  fireEvent.click(button);
  await screen.findByText("「計画の課題」の計画を却下しました。");
  const posts = requests.filter(isAction);
  expect(posts).toHaveLength(1);
  expect(posts[0]?.url).toBe("/api/v1/workspaces/alpha/challenges/C-2/reject");
  expect(JSON.parse(posts[0]?.body ?? "")).toEqual({
    version: 5,
    reason: "もう要らない",
  });
});

it("#1574: 却下の版が変わっていたら記録せずに知らせ、理由を残して読み直した版で押し直せる", async () => {
  const nh = fleet([{ ...plan, id: "C-2", source: "chat" }]);
  window.location.hash = "#/a/alpha/waiting";
  let version = 5;
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: () => new Response(JSON.stringify(approvalSummary(version))),
    [REJECT]: () => {
      version = 6;
      return new Response(
        JSON.stringify({ error: { code: "conflict", message: "版が違う" } }),
        { status: 409 },
      );
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("計画の課題");
  fireEvent.change(
    await within(row).findByRole("textbox", { name: "却下の理由" }),
    { target: { value: "理由" } },
  );
  fireEvent.click(within(row).getByRole("button", { name: "却下" }));
  await within(row).findByText(/もう一度却下してください/);
  expect(screen.queryByTestId("operation-text")).toBeNull();
  expect(requests.filter(isAction)).toHaveLength(1);
  fireEvent.click(within(row).getByRole("button", { name: "却下" }));
  await waitFor(() =>
    expect(JSON.parse(requests.filter(isAction).at(-1)?.body ?? "")).toEqual({
      version: 6,
      reason: "理由",
    }),
  );
});

it("#1582: 停滞中の印・まだ承認できない操作と理由・CI の完了待ち・クローズに失敗した Issue を出す", async () => {
  const stalledPlan = {
    ...plan,
    stalled: true,
    wait_started_at: "2026-10-01T00:00:00Z",
  };
  const nh = {
    ...emptyStatus.needs_human,
    challenges: [stalledPlan],
    operations: [
      {
        id: "OP-1",
        challenge_id: "C-9",
        summary: "main へ上げる",
        approvable: false,
        approval_blocked_reason: "before_completion",
        stalled: false,
        wait_started_at: null,
      },
    ],
  };
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": {
      unreadable_workspaces: [],
      workspaces: [{ name: "alpha", needs_human: nh }],
    },
    "/api/v1/workspaces/alpha/status": {
      ...emptyStatus,
      waiting_external: { challenges: [{ challenge_id: "C-8" }] },
      failed_issue_closures: [
        {
          target: "C-7",
          title: "閉じられない Issue",
          repo: "o/r",
          url: null,
          create_state: null,
          create_error: null,
          create_failures: 0,
          close_state: "pending",
          close_error: "権限がありません",
          close_failures: 1,
        },
      ],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  expect(await screen.findByTestId("stalled-mark")).toHaveTextContent("停滞中");
  const blocked = screen.getByTestId("blocked-operations");
  expect(blocked).toHaveTextContent("main へ上げる");
  expect(blocked).toHaveTextContent("完了確認の後に承認できます。");
  const ai = screen.getByRole("region", { name: /AI が対応中/ });
  expect(ai).toHaveTextContent("CI の完了待ち");
  expect(within(ai).getByRole("link")).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-8",
  );
  expect(
    screen.getByRole("button", { name: "クローズを再試行" }),
  ).toBeInTheDocument();
});

it("#1635: 同じ課題の予算の行は、タスクごとに別の鍵を持つ（並びの番号を使わない）", () => {
  const rows = buildWaitingRows(
    { name: "alpha" },
    {
      ...emptyStatus.needs_human,
      budget_exhausted: [
        { challenge_id: "C-4", task_id: "T-1" },
        { challenge_id: "C-4", task_id: "T-2" },
      ],
    } as unknown as StatusNeedsHuman,
    [],
    (id) => id,
  );
  expect(rows.map((r) => r.key)).toEqual(["budget:C-4:T-1", "budget:C-4:T-2"]);
});

it("#1575: 提案の行の「見送り」は理由なしで押せ、版と理由を送る。版が変わっていたら知らせて読み直した版で押し直せる。計画の承認の行には出ない", async () => {
  const PASS = "POST /api/v1/workspaces/alpha/challenges/C-2/pass";
  const nh = fleet([
    {
      ...plan,
      id: "C-2",
      title: "取り込んだ提案",
      source: "issue",
      proposal: true,
    },
    { ...plan, id: "C-3", source: "chat" },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  let version = 5;
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: () => new Response(JSON.stringify(approvalSummary(version))),
    "/api/v1/workspaces/alpha/challenges/C-3/approval": approvalSummary(2),
    [PASS]: () => {
      if (version === 6)
        return new Response(
          JSON.stringify({
            notice: operationNotice("「計画の課題」を見送りました。"),
          }),
        );
      version = 6;
      return new Response(
        JSON.stringify({ error: { code: "conflict", message: "版が違う" } }),
        { status: 409 },
      );
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const other = await openRow("計画の課題");
  await within(other).findByTestId("plan-panel");
  expect(within(other).queryByRole("button", { name: "見送り" })).toBeNull();

  const row = await openRow("取り込んだ提案");
  const button = await within(row).findByRole("button", { name: "見送り" });
  expect(button).toBeEnabled();
  fireEvent.click(button);
  await within(row).findByText(/もう一度見送ってください/);
  expect(screen.queryByTestId("operation-text")).toBeNull();
  fireEvent.click(within(row).getByRole("button", { name: "見送り" }));
  await screen.findByText("「計画の課題」を見送りました。");
  const posts = requests.filter(isAction);
  expect(posts.map((r) => JSON.parse(r.body ?? ""))).toEqual([
    { version: 5, reason: "" },
    { version: 6, reason: "" },
  ]);
});

// flywheel#1577: 計画の承認の本文があれば、本文 → 費用の上限 → 決めてほしいこと → ボタンの順に出し、方針は出さない。
const briefSummary = (version: number) => {
  const base = approvalSummary(version).approval;
  return {
    approval: {
      ...base,
      plan: {
        ...base.plan,
        brief: {
          what: "# 見出しではない\n[リンクではない](https://example.com)",
          why: "いま要るから",
        },
      },
    },
  };
};

// flywheel#1730: あなた待ちの行は画面の見出し（h2）の直下に並ぶので、開いた中身の見出しは h3 にする（課題の詳細では h4 のまま）。
it("#1730: 開いた計画の承認の見出しは h2 の直下の h3 になる", async () => {
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () =>
      new Response(JSON.stringify(fleet([{ ...plan, source: "chat" }]))),
    [APPROVAL]: briefSummary(5),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("計画の課題");
  const panel = await within(row).findByTestId("plan-panel");
  expect(
    within(panel).getByRole("heading", { level: 3, name: "決めてほしいこと" }),
  ).toBeTruthy();
  expect(
    within(panel).queryByRole("heading", {
      level: 4,
      name: "決めてほしいこと",
    }),
  ).toBeNull();
});

it.each([
  ["chat", "おすすめのまま承認", "承認すると、"],
  ["issue", "採用", "採用すると、"],
])(
  "計画の承認の要約は、1 行の文・決めてほしいこと・ボタンの順で、本文・費用・要旨は出さない（起票元 %s）。提案だけ「なぜいま」が 1 行の文の後に出る",
  async (source, button, head) => {
    window.location.hash = "#/a/alpha/waiting";
    const { requests } = installFakes({
      ...fixtures(),
      "/api/v1/needs-human": () =>
        new Response(
          JSON.stringify(
            fleet([
              { ...plan, id: "C-2", source, proposal: source === "issue" },
            ]),
          ),
        ),
      [APPROVAL]: briefSummary(5),
      [APPROVE]: {
        cycle: { reason: "started", started: true },
        notice: operationNotice(
          "「計画の課題」の計画を承認しました。",
          "実装を始めます。",
        ),
      },
    });
    render(<App />);
    await act(async () => FakeEventSource.latest.open());
    const row = await openRow("計画の課題");
    const panel = await within(row).findByTestId("plan-panel");
    const proposal = source === "issue";
    const line = within(panel).getByTestId(
      proposal ? "plan-panel-start-line" : "plan-panel-scale-line",
    );
    if (proposal) expect(line).toHaveTextContent(head);
    else {
      expect(within(panel).queryByTestId("plan-panel-start-line")).toBeNull();
      expect(line).toHaveTextContent(/上限/);
    }
    expect(within(panel).queryByTestId("plan-panel-brief")).toBeNull();
    expect(within(panel).queryByTestId("plan-panel-budget")).toBeNull();
    expect(panel).not.toHaveTextContent("計画の要旨の文");
    expect(panel).not.toHaveTextContent("# 見出しではない");
    const why = within(panel).queryByTestId("plan-panel-why");
    if (source === "issue") {
      // 本文は文字のまま出す（Markdown にしない）
      expect(why).toHaveTextContent("いま要るから");
    } else {
      expect(why).toBeNull();
    }
    const order = [
      line,
      ...(why ? [why] : []),
      within(panel).getByTestId("plan-panel-topics"),
      within(panel).getByRole("button", { name: button }),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(
        (order[i - 1] as Node).compareDocumentPosition(order[i] as Node) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }
    fireEvent.click(within(panel).getByRole("button", { name: button }));
    await screen.findByTestId("operation-text");
    expect(requests.find((r) => r.url.endsWith("C-2/approve"))?.body).toBe(
      '{"version":5}',
    );
  },
);

it("#1777: 閉じた行に課題の番号（C-xxx。Issue の番号は出さない）と承認したときの影響の札が出る。値の無い行には出さない", async () => {
  const nh = fleet([
    {
      id: "C-4",
      title: "完了確認の課題",
      status: "awaiting_completion_approval",
      issue_number: 1472,
      impact: { main_merge: true },
    },
    {
      ...plan,
      id: "C-2",
      issue_number: 1491,
      impact: { budget_limit_usd: 180 },
    },
    { ...plan, id: "C-5", title: "値の無い計画" },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const heads = within(screen.getByTestId("waiting-rows"))
    .getAllByRole("listitem")
    .map(headOf);
  const byTitle = (t: string) =>
    heads.find((h) => h.textContent?.includes(t)) as HTMLElement;
  const done = byTitle("完了確認の課題");
  expect(within(done).getByTestId("waiting-id")).toHaveTextContent("C-4");
  const merge = within(done).getByTestId("impact");
  expect(merge).toHaveTextContent("main マージ");
  expect(merge).toHaveAttribute("data-impact", "main_merge");
  expect(merge).toHaveAttribute("title", "承認すると main へマージする");
  const p = byTitle("計画の課題");
  expect(within(p).getByTestId("waiting-id")).toHaveTextContent("C-2");
  expect(p).not.toHaveTextContent("#1491");
  expect(within(p).getByTestId("impact")).toHaveTextContent(
    "費用 180 USD まで",
  );
  const none = byTitle("値の無い計画");
  expect(within(none).getByTestId("waiting-id")).toHaveTextContent("C-5");
  expect(within(none).getAllByText(/C-5/)).toHaveLength(1);
  expect(within(none).queryByTestId("impact")).toBeNull();
});

it("失敗の上限で取り消した入れる操作は、畳んだままの見出しに印が出る。ほかの操作の行には出ない", async () => {
  const nh = {
    ...emptyStatus.needs_human,
    operations: [
      {
        id: "OP-1",
        challenge_id: "C-9",
        summary: "main へ上げる",
        approvable: true,
        last_execution_result: "limit_reached",
        last_execution_detail:
          "checks_failed (OP-1); failed checks: e2e-real (failure)",
      },
      {
        id: "OP-2",
        challenge_id: "C-8",
        summary: "別の操作",
        approvable: true,
        last_execution_result: "head_changed",
        last_execution_detail: null,
      },
    ],
  };
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": {
      unreadable_workspaces: [],
      workspaces: [{ name: "alpha", needs_human: nh }],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const rows = within(await screen.findByTestId("waiting-rows")).getAllByRole(
    "listitem",
  );
  const marked = rows.filter((r) => within(r).queryByTestId("row-mark"));
  expect(marked).toHaveLength(1);
  const head = headOf(marked[0] as HTMLElement);
  expect(head).toHaveAttribute("aria-expanded", "false");
  expect(within(head).getByTestId("row-mark")).toHaveTextContent(
    "失敗の上限で取り消し",
  );
  expect(head).toHaveTextContent("main へ上げる");
});

const challenge = { ...answer, title: "画面の情報を整理する" };
const prefix = `${"長い共通の背景です。".repeat(10)}\n\n`;
const example = (n: number) => ({
  ...q(`H-${n}`),
  spec_draft_questions: null,
  task_id: `T-${6 + n}`,
  check: `chk-${n}`,
  question_title: n === 1 ? "お知らせを表示するか" : "履歴を保存するか",
  question:
    prefix + (n === 1 ? "表示時間は数秒です。" : "履歴は翌日も読めます。"),
  raised_at: new Date(Date.now() - (n === 1 ? 30 : 5) * 60000).toISOString(),
  options: (n === 1 ? ["はい", "いいえ"] : ["いいえ", "はい"]).map(
    (label, i) => ({
      label,
      id: `o${i + 1}`,
      description: i === 0 ? label : "別の案",
      button: true,
    }),
  ),
  supervisor_findings: n === 1 ? "短時間でも気付けた" : "翌日も読めた",
  supervisor_recommendation:
    n === 1 ? "はい。見落としを防ぐため" : "いいえ。記録を残さないため",
});
const endpoint = (id: string) =>
  `/api/v1/workspaces/alpha/challenges/C-1/holds/${id}/answer`;
async function showQuestions(questions: unknown[], title = challenge.title) {
  window.location.hash = "#/a/alpha/waiting";
  const data = {
    questions,
    fail: false,
    status: 200,
    pending: null as Promise<Response> | null,
    posting: null as Promise<Response> | null,
  };
  const post = () =>
    data.posting ??
    Response.json(
      {
        cycle: { started: false },
        hold: {},
        notice: operationNotice(
          "「回答待ちの課題」の問いに「案A」で答えました。",
        ),
      },
      { status: data.status },
    );
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": fleet([{ ...challenge, title }]),
    "/api/v1/questions": () =>
      data.pending ??
      (data.fail
        ? new Response("{}", { status: 500 })
        : Response.json({
            questions: data.questions,
            unreadable_workspaces: [],
          })),
    [`POST ${endpoint("H-1")}`]: post,
    [`POST ${endpoint("H-2")}`]: post,
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = screen
    .getByTestId("waiting-rows")
    .querySelector(".waiting-row") as HTMLElement;
  const refresh = () =>
    act(async () =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
  const group = (id: string) =>
    within(
      row.querySelector(
        `.waiting-questions > [data-hold="${id}"]`,
      ) as HTMLElement,
    );
  return {
    row,
    group,
    data,
    refresh,
    posts: () => requests.filter(isAction),
  };
}

it.each([true, false])(
  "人待ちの本文・判断材料・回答欄をAPI順で同じ保留にまとめる（先頭の人待ち %s）",
  async (first) => {
    const a = { ...example(1), awaiting_human: first };
    const b = { ...example(2), supervisor_findings: null };
    const { row, group } = await showQuestions([a, b]);
    expect(heading()).toHaveTextContent(/1 件$/);
    expect(screen.getByTestId("top-waiting-count").textContent).toBe("1");
    expect(within(count()).getByTestId("waiting-count")).toHaveTextContent("1");
    expect(headOf(row).querySelector(".waiting-title")?.textContent).toBe(
      first ? a.question_title : b.question_title,
    );
    expect(headOf(row)).toHaveTextContent(first ? "30 分待ち" : "5 分待ち");
    expect(row.textContent?.includes("ほか 1 件の問い")).toBe(first);
    expect(row.textContent).not.toMatch(
      /背景|数秒|読めます|はい|いいえ|気付けた/,
    );
    expect(row.querySelector("a,.waiting-body")).toBeNull();
    fireEvent.click(headOf(row));
    const visible = first ? [a, b] : [b];
    expect(
      Array.from(
        row.querySelectorAll(".waiting-question-body"),
        (p) => p.textContent,
      ),
    ).toEqual(visible.map((h) => h.question));
    expect(
      within(row)
        .getAllByTestId("now-answer-hold")
        .map((el) => el.dataset.hold),
    ).toEqual(visible.map((h) => h.hold_id));
    for (const h of visible) {
      const g = group(h.hold_id);
      expect(g.getByTestId("question-waited")).toHaveTextContent(
        h === a ? "30 分待ち" : "5 分待ち",
      );
      const block = row.querySelector(
        `.waiting-questions > [data-hold="${h.hold_id}"]`,
      );
      const other = h === a ? b : a;
      expect(block?.textContent?.split(h.question)).toHaveLength(2);
      expect(block?.textContent).not.toContain(
        other.question.slice(prefix.length),
      );
      expect(block?.textContent).not.toContain(other.supervisor_recommendation);
      if (first)
        expect(g.getByRole("heading", { level: 3 }).textContent).toBe(
          h.question_title,
        );
      expect(g.getByText(h.supervisor_recommendation)).toBeVisible();
      for (const o of h.options) {
        const item = block?.querySelector(`[data-option="${o.id}"]`);
        expect(item?.textContent).toBe(
          o.label + (o.label === o.description ? "" : o.description),
        );
      }
      expect(Boolean(g.queryByText(a.supervisor_findings))).toBe(h === a);
      expect(
        g.getAllByTestId("hold-option-button").map((el) => el.textContent),
      ).toEqual(h.options.map((o) => o.label));
      expect(
        g.getByRole("link", { name: `タスク ${h.task_id} の詳細` }),
      ).toHaveAttribute("href", `#/a/alpha/challenges/C-1/tasks/${h.task_id}`);
    }
    for (const el of row.querySelectorAll(".waiting-question-body")) {
      expect(el.closest("a,[role=link]")).toBeNull();
      expect(el.querySelector("a,[role=link]")).toBeNull();
    }
    expect(
      row.querySelectorAll('a[href="#/a/alpha/challenges/C-1"]'),
    ).toHaveLength(1);
    expect(within(row).getByRole("link", { name: "詳細" })).toHaveAttribute(
      "href",
      "#/a/alpha/challenges/C-1",
    );
  },
);

it.each([
  ["通常", "H-1", "はい", "o1", "chk-1"],
  ["通常", "H-2", "はい", "o2", "chk-2"],
  ["旧形式", "H-1", "はい", "o1", "chk-1"],
  ["一部選択不可", "H-2", "いいえ", "o1", "chk-2"],
  ["下書き混在", "H-1", "はい", "o1", "chk-1"],
])(
  "同名の選択肢でも確認した保留だけに送る（%s %s %s）",
  async (mode, id, label, option, check) => {
    const a = example(1);
    const b = example(2);
    if (mode === "一部選択不可")
      for (const o of b.options) o.button = o.label !== "はい";
    const draft = { ...q("H-3"), spec_draft_questions: 2 };
    const { row, group, posts, data } = await showQuestions(
      mode === "下書き混在"
        ? [draft, a]
        : [mode === "旧形式" ? { ...a, question_title: null } : a, b],
    );
    expect(headOf(row)).toHaveTextContent("ほか 1 件の問い");
    fireEvent.click(headOf(row));
    if (mode === "旧形式")
      expect(row.textContent?.split(a.question)).toHaveLength(2);
    if (mode === "下書き混在") {
      expect(group("H-3").queryByRole("button")).toBeNull();
      expect(
        group("H-1").getByRole("button", { name: "いいえ" }),
      ).toBeEnabled();
    }
    expect(group("H-1").getByRole("button", { name: "はい" })).toBeEnabled();
    expect(group("H-1").getByRole("link")).toHaveAttribute(
      "href",
      "#/a/alpha/challenges/C-1/tasks/T-7",
    );
    if (mode === "一部選択不可")
      expect(group("H-2").queryByRole("button", { name: "はい" })).toBeNull();
    const g = group(id);
    fireEvent.click(g.getByRole("button", { name: label }));
    expect(posts()).toHaveLength(0);
    data.questions = [id === "H-1" ? b : a];
    const send = g.getByTestId("hold-confirm-send");
    startFakeTimers();
    await act(async () => {
      fireEvent.click(send);
    });
    expect(posts()).toHaveLength(1);
    expect(posts()[0]?.url).toBe(endpoint(id));
    expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({ option, check });
    expect(screen.getByTestId("operation-text")).toHaveTextContent(
      "の問いに「",
    );
    // 答えた問いは ✓ を見せている間、同じ場所に残る。2 秒の後に、答えた問いだけが外れる
    expect(row.querySelector(`[data-hold="${id}"]`)).not.toBeNull();
    expect(within(row).getByTestId("decision-accepted")).toBeVisible();
    await afterAccepted();
    expect(headOf(row)).not.toHaveTextContent("ほか");
    expect(headOf(row)).toHaveTextContent(
      id === "H-1" ? b.question_title : a.question_title,
    );
    expect(row.querySelector(`[data-hold="${id}"]`)).toBeNull();
    expect(row.textContent).not.toContain(
      id === "H-1" ? a.question : b.question,
    );
  },
);

it.each(["全体", "回答後", "409", "空", "対象外"])(
  "再取得で対象がなくなれば課題名と詳細だけを残す（%s）",
  async (mode) => {
    const qs = [
      example(1),
      { ...example(2), supervisor_recommendation: "はい。履歴を残すため" },
      {
        ...q("H-3"),
        task_id: null,
        question_title: "配色をどうするか",
        question: "背景色の指定がありません。",
        options: [],
      },
    ];
    const { row, group, data, refresh } = await showQuestions(qs);
    fireEvent.click(headOf(row));
    expect(headOf(row)).toHaveTextContent("ほか 2 件の問い");
    expect(headOf(row)).toHaveTextContent("30 分待ち");
    for (const h of qs) {
      const g = group(h.hold_id);
      expect(g.getByTestId("question-waited")).toBeVisible();
      for (const o of h.options)
        expect(g.getByRole("button", { name: o.label })).toBeVisible();
      if (h.task_id)
        expect(g.getByRole("link")).toHaveAttribute(
          "href",
          `#/a/alpha/challenges/C-1/tasks/${h.task_id}`,
        );
      else expect(g.queryByRole("link")).toBeNull();
      expect(row.textContent).toContain(h.question);
      expect(row.textContent).toContain(h.question_title);
    }
    expect(group("H-3").getByTestId("answer-in-chat")).toBeVisible();
    expect(row.querySelectorAll("a")).toHaveLength(3);
    expect(row).toHaveTextContent("翌日も読めた");
    expect(row).toHaveTextContent("はい。履歴を残すため");
    fireEvent.click(group("H-2").getByRole("button", { name: "はい" }));
    expect(group("H-2").getByTestId("hold-confirm")).toBeVisible();
    let finishOld: ((response: Response) => void) | undefined;
    if (mode === "409") {
      data.pending = new Promise((resolve) => {
        finishOld = resolve;
      });
      await refresh();
      data.pending = null;
    }
    data.fail = !["空", "対象外"].includes(mode);
    data.questions =
      mode === "空" ? [] : qs.map((h) => ({ ...h, awaiting_human: false }));
    if (mode === "回答後" || mode === "409") {
      data.status = mode === "409" ? 409 : 200;
      startFakeTimers();
      fireEvent.click(group("H-1").getByRole("button", { name: "はい" }));
      await act(async () => {
        fireEvent.click(group("H-1").getByTestId("hold-confirm-send"));
      });
      if (mode === "回答後") await afterAccepted();
    } else await refresh();
    if (finishOld) {
      // 先に始めた読み取りが終わってから、予約の読み取りが走る（同時には走らない）。
      const finish = finishOld;
      await act(async () =>
        finish(Response.json({ questions: qs, unreadable_workspaces: [] })),
      );
      await waitFor(() =>
        expect(row.querySelector(".waiting-questions")).toBeNull(),
      );
    }
    if (mode === "回答後") {
      // 答えた後に問いの読み直しが失敗しても、答えていない問い（H-2・H-3）が残る行は出し続け、答えた問いは出さない
      const kept = screen
        .getByTestId("waiting-rows")
        .querySelector(".waiting-row") as HTMLElement;
      expect(kept.textContent).toContain(example(2).question_title);
      expect(kept.textContent).toContain("配色をどうするか");
      expect(kept.textContent).not.toContain(example(1).question_title);
      data.fail = false;
      data.questions = [example(2)];
      await refresh();
      const again = screen
        .getByTestId("waiting-rows")
        .querySelector(".waiting-row") as HTMLElement;
      expect(again).toHaveTextContent(example(2).question_title);
      if (headOf(again).getAttribute("aria-expanded") !== "true")
        fireEvent.click(headOf(again));
      expect(again.textContent).toContain(example(2).question);
      expect(again.textContent).not.toContain("背景色の指定がありません。");
      expect(again.textContent).not.toContain(example(1).question);
      return;
    }
    expect(headOf(row).querySelector(".waiting-title")?.textContent).toBe(
      challenge.title,
    );
    expect(row.textContent).not.toMatch(
      /分待ち|時間待ち|対話の欄で答える|この内容で答える/,
    );
    expect(within(row).getByRole("link")).toHaveTextContent("詳細");
    expect(
      row.querySelector(
        ".waiting-questions,.waiting-time,.waiting-body button",
      ),
    ).toBeNull();
    expect(row.textContent).not.toMatch(
      /ほか|気付けた|読めた|履歴を残すため|はい|いいえ/,
    );
    for (const h of qs) {
      expect(row.textContent).not.toContain(h.question);
      expect(row.textContent).not.toContain(h.question_title);
    }
    expect(within(row).getByRole("link")).toHaveAttribute(
      "href",
      "#/a/alpha/challenges/C-1",
    );
    data.fail = false;
    data.questions = [example(2)];
    await refresh();
    expect(row.textContent).toContain(example(2).question);
    expect(row.textContent).not.toContain("背景色の指定がありません。");
    expect(row.textContent).not.toContain(example(1).question);
  },
);

it("同じ見出しは展開内でタスクと保留を区別し、保留消失と照合値変更で確認を破棄する", async () => {
  const a = example(1);
  const b = { ...a, hold_id: "H-2" };
  const { row, group, data, refresh, posts } = await showQuestions(
    [a, { ...b, task_id: "T-8" }],
    a.question_title,
  );
  expect(headOf(row).textContent?.split(a.question_title)).toHaveLength(2);
  expect(headOf(row).textContent).not.toMatch(/T-|H-/);
  fireEvent.click(headOf(row));
  expect(group("H-1").getByRole("heading", { level: 3 })).toHaveTextContent(
    "T-7",
  );
  expect(group("H-2").getByRole("heading", { level: 3 })).toHaveTextContent(
    "T-8",
  );
  data.questions = [a, b, { ...a, hold_id: "H-3", task_id: "T-8" }];
  await refresh();
  expect(group("H-1").getByRole("heading", { level: 3 })).toHaveTextContent(
    /T-7.*H-1/,
  );
  expect(group("H-2").getByRole("heading", { level: 3 })).toHaveTextContent(
    /T-7.*H-2/,
  );
  expect(group("H-3").getByRole("heading", { level: 3 })).toHaveTextContent(
    "T-8",
  );
  for (const [id, next] of [
    ["H-1", [b]],
    ["H-2", [{ ...b, check: "chk-3" }]],
  ] as const) {
    fireEvent.click(group(id).getByRole("button", { name: "はい" }));
    expect(screen.getByTestId("hold-confirm")).toBeVisible();
    data.questions = [...next];
    await refresh();
    expect(screen.queryByTestId("hold-confirm")).toBeNull();
  }
  expect(row.textContent?.split(a.question_title)).toHaveLength(2);
  expect(posts()).toHaveLength(0);
});

it("同じIDと照合値でもワークスペースをまたいで確認しない", async () => {
  const a = example(1);
  const { row, group, posts } = await showQuestions([
    a,
    { ...a, workspace: "beta", question: "別の本文" },
  ]);
  fireEvent.click(headOf(row));
  fireEvent.click(group("H-1").getByRole("button", { name: "はい" }));
  expect(screen.getByTestId("hold-confirm")).toBeVisible();
  expect(row).not.toHaveTextContent("別の本文");
  fireEvent.click(
    within(screen.getByRole("navigation", { name: "エージェント" })).getByRole(
      "link",
      { name: /beta/ },
    ),
  );
  await waitFor(() => expect(window.location.hash).toContain("/beta/"));
  await openRow(a.question_title);
  await screen.findByText("別の本文");
  expect(screen.queryByTestId("hold-confirm")).toBeNull();
  expect(posts()).toHaveLength(0);
});

it("409で照合値を読み直し、再選択と再確認を待つ", async () => {
  const a = example(1);
  const { row, data, posts } = await showQuestions([a]);
  fireEvent.click(headOf(row));
  data.status = 409;
  data.questions = [{ ...a, check: "chk-3", question: "変更後" }];
  const choose = () =>
    fireEvent.click(within(row).getByRole("button", { name: "はい" }));
  choose();
  fireEvent.click(screen.getByTestId("hold-confirm-send"));
  await screen.findByText("変更後");
  expect(screen.getByTestId("hold-changed")).toHaveTextContent(
    "問いか選択肢が変わっていました",
  );
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({
    option: "o1",
    check: "chk-1",
  });
  expect(screen.queryByTestId("operation-text")).toBeNull();
  expect(screen.queryByTestId("hold-confirm")).toBeNull();
  choose();
  expect(posts()).toHaveLength(1);
  data.status = 200;
  await act(async () => {
    fireEvent.click(screen.getByTestId("hold-confirm-send"));
  });
  expect(posts()).toHaveLength(2);
  expect(JSON.parse(posts()[1]?.body ?? "{}")).toEqual({
    option: "o1",
    check: "chk-3",
  });
});

it("照合値とbuttonの両方が有効なときだけ押せ、ほかの選択肢にも説明と対話の案内が残る", async () => {
  const b = example(2);
  const { row, group, data, refresh } = await showQuestions([example(1), b]);
  fireEvent.click(headOf(row));
  for (const check of [undefined, null, "", 123]) {
    data.questions = [example(1), { ...b, check }];
    await refresh();
    for (const name of ["はい", "いいえ"])
      expect(group("H-1").getByRole("button", { name })).toBeEnabled();
    const g = group("H-2");
    expect(g.queryByTestId("hold-option-button")).toBeNull();
    for (const name of ["はい", "いいえ"])
      expect(g.getByText(name).closest("li")).toHaveTextContent(
        "対話で伝えてください",
      );
    expect(g.getByText("別の案")).toBeVisible();
    expect(g.getByText("いいえ")).toBeVisible();
    fireEvent.click(g.getByTestId("answer-in-chat"));
    await waitFor(() =>
      expect(
        screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
      ).toHaveFocus(),
    );
  }
  const a = example(1);
  for (const button of [undefined, null, false]) {
    data.questions = [
      {
        ...a,
        options: a.options.map((o) => ({
          ...o,
          button: o.label === "はい" ? true : button,
        })),
      },
    ];
    await refresh();
    expect(group("H-1").getByTestId("hold-option-button")).toHaveTextContent(
      "はい",
    );
    expect(
      group("H-1").getByText("対話で伝えてください").closest("li"),
    ).toHaveTextContent("いいえ");
    data.questions = [
      { ...a, options: a.options.map((o) => ({ ...o, button })) },
    ];
    await refresh();
    expect(group("H-1").queryByTestId("hold-option-button")).toBeNull();
    fireEvent.click(group("H-1").getByTestId("answer-in-chat"));
    await waitFor(() =>
      expect(
        screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
      ).toHaveFocus(),
    );
  }
});

it("下書きの0件と2件は詳細へ案内し、失敗の保留は行内で再試行できる", async () => {
  const { row, group } = await showQuestions([
    q("H-3", { spec_draft_questions: 0 }),
    q("H-4", { spec_draft_questions: 2 }),
    q("H-5", {
      spec_draft_questions: null,
      options: [
        { label: "やり直す", button: true, id: "retry", description: "" },
      ],
    }),
  ]);
  fireEvent.click(headOf(row));
  expect(within(row).getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1",
  );
  expect(
    row.querySelectorAll('a[href="#/a/alpha/challenges/C-1"]'),
  ).toHaveLength(1);
  for (const id of ["H-3", "H-4"]) {
    expect(group(id).queryByRole("button")).toBeNull();
    expect(group(id).getByTestId("spec-draft-pointer")).toHaveTextContent(
      /詳細.*個別の設問と推奨を読み、保留単位で答えてください/,
    );
  }
  expect(group("H-3").getByTestId("spec-draft-pointer")).not.toHaveTextContent(
    "件",
  );
  expect(group("H-4").getByTestId("spec-draft-pointer")).toHaveTextContent(
    "2 件",
  );
  expect(group("H-5").getByRole("button", { name: "やり直す" })).toBeEnabled();
});

it.each([
  "要約: 表示と保存の判断が必要\n1. [scope] 表示時間を決めてください\n   選択肢: 数秒表示する / 表示しない\n   推奨: 数秒表示する。すぐ気付けるため\n2. [minor] 履歴の扱いを決めてください\n   選択肢: 履歴を残す / 破棄する\n   推奨: 履歴を残す。翌日も確認できるため",
  "分ける理由\n画面と保存処理を独立に出荷できるため\n推奨：この案で分ける",
])(
  "報告と分割案の推奨を本文のまま1回表示し、回答を推定しない（%s）",
  async (question) => {
    const { row, group } = await showQuestions([
      q("H-1", {
        question,
        question_title: question.startsWith("要約")
          ? "表示時間を決めるか（ほか1問）"
          : "この課題を複数の課題に分けるか",
        options: [],
        task_id: "T-7",
      }),
    ]);
    expect(headOf(row)).not.toHaveTextContent("ほか 1 件の問い");
    fireEvent.click(headOf(row));
    expect(row.querySelector(".waiting-question-body")?.textContent).toBe(
      question,
    );
    for (const line of question.split("\n"))
      expect(row.textContent?.split(line)).toHaveLength(2);
    expect(group("H-1").queryByTestId("hold-supervisor")).toBeNull();
    expect(group("H-1").getByRole("button")).toHaveTextContent(
      "対話の欄で伝える",
    );
    expect(
      group("H-1").getByRole("link", { name: "タスク T-7 の詳細" }),
    ).toHaveAttribute("href", "#/a/alpha/challenges/C-1/tasks/T-7");
    fireEvent.click(group("H-1").getByTestId("answer-in-chat"));
    await waitFor(() =>
      expect(
        screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
      ).toHaveFocus(),
    );
    // 見出し（question_title）があるので、問いの呼び名はその見出し。タスクの問いの形で、保留の ID が入る。
    const heading = question.startsWith("要約")
      ? "表示時間を決めるか（ほか1問）"
      : "この課題を複数の課題に分けるか";
    expect(
      (
        screen.getByRole("textbox", {
          name: "オーケストレーターへの文",
        }) as HTMLTextAreaElement
      ).value,
    ).toContain(
      `のタスク「T-7」の問い「${heading}」（H-1）に答えます。\n答え: `,
    );
  },
);

it("先頭の代替見出しにIDを重ねず、保留の減少で残数を更新する", async () => {
  const a = {
    ...example(1),
    question_title: null,
    supervisor_recommendation: "はい",
  };
  const { row, group, data, refresh, posts } = await showQuestions([
    a,
    { ...a, hold_id: "H-3" },
    example(2),
  ]);
  expect(headOf(row)).toHaveTextContent("ほか 2 件の問い");
  fireEvent.click(headOf(row));
  expect(
    group("H-1").getByRole("heading", { level: 3 }).textContent?.split("T-7"),
  ).toHaveLength(2);
  expect(group("H-1").getByRole("region", { name: "推奨" }).textContent).toBe(
    "推奨はい",
  );
  data.questions = [a, example(2)];
  await refresh();
  expect(headOf(row)).toHaveTextContent("ほか 1 件の問い");
  expect(
    within(row)
      .getAllByRole("heading", { level: 3 })
      .map((h) => h.textContent),
  ).toEqual(["タスク T-7 の問い", "履歴を保存するか"]);
  fireEvent.click(group("H-2").getByRole("button", { name: "はい" }));
  expect(group("H-2").getByTestId("hold-confirm")).toBeVisible();
  data.questions = [a];
  await refresh();
  expect(group("H-1").getByRole("button", { name: "はい" })).toBeVisible();
  expect(row.querySelector("[role=alertdialog]")).toBeNull();
  expect(posts()).toHaveLength(0);
});

it.each([200, 409])(
  "回答中は二重送信せず、読み直し失敗後に古い全体更新で復活しない（%s）",
  async (status) => {
    const qs = [example(1), example(2)];
    const { row, group, data, refresh, posts } = await showQuestions(qs);
    fireEvent.click(headOf(row));
    let finish!: (r: Response) => void;
    data.pending = new Promise((resolve) => {
      finish = resolve;
    });
    await refresh();
    data.pending = null;
    let reply!: (r: Response) => void;
    data.posting = new Promise((resolve) => {
      reply = resolve;
    });
    startFakeTimers();
    fireEvent.click(group("H-1").getByRole("button", { name: "はい" }));
    const send = screen.getByTestId("hold-confirm-send");
    act(() => {
      fireEvent.click(send);
      fireEvent.click(send);
    });
    const button = group("H-1").getByRole("button", { name: "はい" });
    expect(button).toBeDisabled();
    fireEvent.click(button);
    fireEvent.click(headOf(row));
    fireEvent.click(headOf(row));
    expect(group("H-1").getByRole("button", { name: "はい" })).toBeDisabled();
    expect(posts()).toHaveLength(1);
    data.fail = true;
    await act(async () =>
      reply(
        Response.json(
          { hold: {}, cycle: {}, notice: operationNotice("答えました。") },
          { status },
        ),
      ),
    );
    // 受け付けた問いは ✓ を見せ終えるまで残る（409 は受け付けていない）
    if (status === 200) {
      await afterAccepted();
      // 答えた後の問いの読み直しが失敗したままでも、答えていない問い（H-2）が残る行は出し続け、古い一覧が遅れて届いても答えた問いは戻らない
      const kept = () =>
        screen
          .getByTestId("waiting-rows")
          .querySelector(".waiting-row") as HTMLElement;
      expect(kept().textContent).toContain(example(2).question_title);
      expect(kept().textContent).not.toContain(example(1).question_title);
      await act(async () =>
        finish(Response.json({ questions: qs, unreadable_workspaces: [] })),
      );
      expect(kept().textContent).toContain(example(2).question_title);
      expect(kept().textContent).not.toContain(example(1).question_title);
      expect(posts()).toHaveLength(1);
      return;
    }
    await act(async () =>
      finish(Response.json({ questions: qs, unreadable_workspaces: [] })),
    );
    await waitFor(() =>
      expect(row.querySelector(".waiting-questions")).toBeNull(),
    );
    expect(headOf(row)).toHaveTextContent(challenge.title);
    expect(within(row).getByRole("link")).toHaveTextContent("詳細");
    expect(posts()).toHaveLength(1);
  },
);

it.each([challenge.title, example(1).question_title])(
  "単問は閉じると見出しと課題名だけになり、開くと本文を1回読める（%s）",
  async (title) => {
    const a = example(1);
    const { row } = await showQuestions([a], title);
    expect(headOf(row).querySelector(".waiting-title")).toHaveTextContent(
      a.question_title,
    );
    if (title === challenge.title)
      expect(headOf(row).querySelector(".waiting-sub")).toHaveTextContent(
        challenge.title,
      );
    expect(row.textContent).not.toMatch(
      /背景|数秒|気付けた|見落とし|はい|いいえ/,
    );
    expect(row.querySelector("a,.waiting-body")).toBeNull();
    fireEvent.click(headOf(row));
    expect(row.textContent?.split(a.question_title)).toHaveLength(2);
    expect(row.textContent?.split(a.question)).toHaveLength(2);
    expect(within(row).getByTestId("question-waited")).toHaveTextContent(
      "30 分待ち",
    );
    expect(
      within(row)
        .getAllByTestId("hold-option-button")
        .map((b) => b.textContent),
    ).toEqual(["はい", "いいえ"]);
  },
);

it("問いだけを読み直した後でも、進行中の課題一覧から外れた行は消える", async () => {
  window.location.hash = "#/a/alpha/waiting";
  let resolve!: (r: Response) => void;
  const pending = new Promise<Response>((done) => {
    resolve = done;
  });
  let initial = true;
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () =>
      initial
        ? Response.json(fleet([challenge]))
        : pending.then((r) => r.clone()),
    "/api/v1/questions": { questions: [example(1)], unreadable_workspaces: [] },
    [`POST ${endpoint("H-1")}`]: {
      hold: {},
      cycle: {},
      notice: operationNotice("答えました。"),
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow(example(1).question_title);
  initial = false;
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  startFakeTimers();
  fireEvent.click(within(row).getByRole("button", { name: "はい" }));
  fireEvent.click(screen.getByTestId("hold-confirm-send"));
  await screen.findByTestId("operation-text");
  await act(async () => resolve(Response.json(fleet([]))));
  await afterAccepted();
  expect(screen.queryByTestId("waiting-rows")).toBeNull();
  expect(heading()).toHaveTextContent("0 件");
});

it.each([
  ["全体（H-1のみ）", true, true],
  ["全体", true, true],
  ["全体", false, true],
  ["回答後", false, true],
  ["回答後", true, false],
] as const)(
  "回答前後の取得が逆順に完了しても後発の表示を保つ（先発%s 成功%s 後発成功%s）",
  async (first, oldOK, newOK) => {
    const a = example(1);
    const b = example(2);
    const { row, group, data, refresh } = await showQuestions([a, b]);
    fireEvent.click(headOf(row));
    const answerFirst = async () => {
      startFakeTimers();
      fireEvent.click(group("H-1").getByRole("button", { name: "はい" }));
      await act(async () => {
        fireEvent.click(group("H-1").getByTestId("hold-confirm-send"));
      });
      await afterAccepted();
    };
    let finish!: (r: Response) => void;
    data.pending = new Promise((resolve) => {
      finish = resolve;
    });
    if (first.startsWith("全体")) await refresh();
    else await answerFirst();
    data.pending = null;
    data.fail = !newOK;
    data.questions = [b];
    if (first.startsWith("全体")) await answerFirst();
    else await refresh();
    const check = () => {
      if (!newOK) {
        // 後発の問いの読み直しが失敗したままでも、答えていない問い（b）が残る行は出し続け、答えた問い（a）は出さない
        const kept = screen
          .getByTestId("waiting-rows")
          .querySelector(".waiting-row") as HTMLElement;
        // 回答の後に始めた読み取りが成功済みなら、判断した行の印は外れている。
        // その後の失敗では、最後に読めた一覧の問いは使わず、答えた問いも出さない。
        if (!(first === "回答後" && oldOK))
          expect(kept.textContent).toContain(b.question_title);
        expect(kept.textContent).not.toContain(a.question_title);
        return;
      }
      expect(headOf(row).querySelector(".waiting-title")?.textContent).toBe(
        newOK ? b.question_title : challenge.title,
      );
      expect(
        Array.from(
          row.querySelectorAll(".waiting-question-body"),
          (el) => el.textContent,
        ),
      ).toEqual(newOK ? [b.question] : []);
    };
    await act(async () =>
      finish(
        oldOK
          ? Response.json({
              // 回答の後に始めた読み取りは、答えた問い（a）を含まない回答後の中身を返す。
              questions:
                first === "全体（H-1のみ）"
                  ? [a]
                  : first === "回答後"
                    ? [b]
                    : [a, b],
              unreadable_workspaces: [],
            })
          : new Response("{}", { status: 500 }),
      ),
    );
    // 先発の結果の後に、予約の読み取り（後発）の結果へ変わる。
    await waitFor(check);
  },
);

it.each([
  ["2 つの問いの 1 つに答える", [example(1), example(2)], 1],
  ["問いが 1 つだけ", [example(1)], 0],
] as const)(
  "答えた後に問いの読み直しだけが失敗したとき、答えていない問いが残る行だけ出し・数える（%s）",
  async (_name, qs, remaining) => {
    const { row, group, data } = await showQuestions([...qs]);
    fireEvent.click(headOf(row));
    const tabCount = () =>
      screen.queryByTestId("top-waiting-count")?.textContent ?? "";
    data.fail = true;
    startFakeTimers();
    fireEvent.click(group("H-1").getByRole("button", { name: "はい" }));
    await act(async () => {
      fireEvent.click(group("H-1").getByTestId("hold-confirm-send"));
    });
    if (remaining > 0) {
      // ✓ の間: 答えた問いは ✓ のまま残り、答えていない問いも消えない
      expect(row.querySelector('[data-hold="H-1"]')).not.toBeNull();
      expect(row.querySelector('[data-hold="H-2"]')).not.toBeNull();
    }
    await afterAccepted();
    if (remaining === 0) {
      expect(screen.queryByTestId("waiting-rows")).toBeNull();
      expect(heading()).toHaveTextContent("0 件");
      expect(tabCount()).toBe("");
      return;
    }
    const kept = screen
      .getByTestId("waiting-rows")
      .querySelector(".waiting-row") as HTMLElement;
    expect(kept.querySelector('[data-hold="H-1"]')).toBeNull();
    expect(kept.querySelector('[data-hold="H-2"]')).not.toBeNull();
    expect(kept.textContent).not.toContain(example(1).question_title);
    expect(heading()).toHaveTextContent("1 件");
    expect(tabCount()).toBe("1");
  },
);

it("あなた待ちは種類をまたいで新しい順に並び、開いている間は表示済みの順を動かさず、閉じると並び直す", async () => {
  let nh = fleet([
    {
      id: "C-4",
      title: "古い完了確認",
      status: "awaiting_completion_approval",
      wait_started_at: "2026-10-10T00:00:00Z",
    },
    { ...plan, wait_started_at: "2026-10-12T08:55:00Z" },
  ]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const titles = () =>
    within(screen.getByTestId("waiting-rows"))
      .getAllByRole("listitem")
      .map((r) => r.querySelector(".waiting-title")?.textContent);
  // 種類の順（完了確認が先）ではなく、新しい順
  expect(titles()).toEqual(["計画の課題", "古い完了確認"]);
  await openRow("古い完了確認");
  nh = fleet([
    {
      id: "C-4",
      title: "古い完了確認",
      status: "awaiting_completion_approval",
      wait_started_at: "2026-10-12T08:59:00Z",
    },
    { ...plan, wait_started_at: "2026-10-12T08:55:00Z" },
    {
      id: "C-9",
      title: "いま増えた承認",
      status: "awaiting_plan_approval",
      wait_started_at: "2026-10-12T08:58:00Z",
    },
  ]);
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  // 開いている間: 既存の 2 件は元の順のまま、新しい 1 件は時刻に合う位置へ
  await waitFor(() => expect(titles()).toHaveLength(3));
  expect(titles()).toEqual(["いま増えた承認", "計画の課題", "古い完了確認"]);
  fireEvent.click(headOf(await openRow("古い完了確認")));
  await waitFor(() =>
    expect(titles()).toEqual(["古い完了確認", "いま増えた承認", "計画の課題"]),
  );
});

it("#2109: 題名が引けず課題の番号が題名になる行でも、番号は 1 回だけ出る", async () => {
  const nh = {
    ...emptyStatus.needs_human,
    budget_exhausted: [{ challenge_id: "C-6", task_id: "T-1" }],
  };
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": {
      workspaces: [{ name: "alpha", needs_human: nh }],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await screen.findByTestId("waiting-id");
  expect(row).toHaveTextContent("C-6");
  const li = row.closest("li") as HTMLElement;
  expect(li.textContent?.match(/C-6/g)).toHaveLength(1);
});

it("「AI が対応中」の行の番号は、Issue の番号を持つ課題でも C-xxx で出て、#<番号> は出ない", async () => {
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(fleet([plan]))),
    "/api/v1/workspaces/alpha/status": {
      ...emptyStatus,
      parent_agent: { challenges: [{ id: "C-4", title: "親の番" }] },
    },
    "/api/v1/workspaces/alpha/challenges": {
      challenges: [{ id: "C-4", title: "親の番", issue_number: 1491 }],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const ai = await screen.findByRole("region", { name: /AI が対応中/ });
  const id = await within(ai).findByTestId("waiting-id");
  expect(id).toHaveTextContent("C-4");
  expect(ai).not.toHaveTextContent("#1491");
});

const specExplanation = {
  version: 1,
  source: "prepared",
  prepared_reason: "用意した文を出しています",
  title: "取り消しの範囲（ほか1問）",
  happened: "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。",
  assessment: "",
  recommendation: null,
  options: [
    { id: "answer", label: "推奨のまま進める", effect: "答えを入れて進めます" },
  ],
};
const specQuestion = (n: number, owner: boolean) => ({
  title: `題名 ${n}`,
  question: `全文の問い ${n}`,
  options: [{ label: `全文の案 ${n}-A` }, { label: `全文の案 ${n}-B` }],
  recommended: 1,
  reason: `全文の理由 ${n}`,
  owner_text_unused_reason: owner ? null : "読む文が無い",
  owner_text: owner
    ? {
        why: `なぜ ${n}`,
        now: `いま ${n}`,
        recommended_reason: `おすすめの理由 ${n}`,
        options: [
          { name: `案 ${n}-A`, effect: `結果 ${n}-A`, decision_change: null },
          { name: `案 ${n}-B`, effect: `結果 ${n}-B`, decision_change: null },
        ],
      }
    : null,
});

it("説明を持つ仕様の下書きの保留は、行を開くだけで問いの中身が読め、同じ行の通常の問いは今の見せ方のまま", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        q("H-1", {
          question:
            "仕様の下書きに、決めないと進まない問いが 2 件残りました。下書き: .flywheel/specs/c-1.md",
          question_title: "取り消しの範囲（ほか1問）",
          explanation: specExplanation,
          spec_draft_questions: 2,
          spec_questions: [specQuestion(1, true), specQuestion(2, false)],
          options: [
            {
              id: "answer",
              label: "推奨のまま進める",
              description: "",
              button: true,
            },
          ],
        }),
        q("H-2", { spec_draft_questions: null, spec_questions: null }),
      ],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  expect(spec).toHaveTextContent(
    "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。",
  );
  const items = within(spec).getAllByTestId("spec-hold-question");
  expect(
    within(items[0] as HTMLElement).getByTestId("spec-hold-why"),
  ).toHaveTextContent("なぜ 1");
  expect(
    within(items[1] as HTMLElement).getByTestId("spec-hold-full-question"),
  ).toHaveTextContent("全文の問い 2");
  // 下書きの場所と保留の番号は、閉じた「詳しい記録」の外に出ない
  expect(within(spec).queryByTestId("explained-record-body")).toBeNull();
  expect(spec.textContent).not.toContain(".flywheel/specs/c-1.md");
  // 詳細へ案内する文と、ほかの保留向けの部品には流れない
  expect(within(row).queryByTestId("spec-draft-pointer")).toBeNull();
  expect(within(row).queryByTestId("explained-hold")).toBeNull();
  // 答えるボタンは、問いごとに選んで答える 2 つ（すべておすすめ・選んだ答え）。保留のほかの選択肢は無い
  expect(within(spec).getByTestId("spec-answer-all")).toBeVisible();
  expect(within(spec).getByTestId("spec-answer-selected")).toBeDisabled();
  expect(within(spec).queryByTestId("hold-option-button")).toBeNull();
  // 同じ行の通常の問いはそのまま
  expect(within(row).getByText("問い H-2")).toBeVisible();
});

it.each([1, 2, 10])(
  "説明を持つ下書きの保留（問い %i 件）の行は、開くだけで全部の問いが番号順に読め、同名の通常の問いがあっても保留の番号は詳しい記録の外に出ない",
  async (n) => {
    const nh = fleet([answer]);
    window.location.hash = "#/a/alpha/waiting";
    const heading =
      n === 1 ? "題名" : "題名（ほか%d問）".replace("%d", String(n - 1));
    installFakes({
      ...fixtures(),
      "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
      "/api/v1/questions": {
        questions: [
          q("H-1", {
            question: "下書き: .flywheel/specs/c-1.md",
            question_title: heading,
            title: heading,
            task_id: null,
            explanation: { ...specExplanation, title: heading },
            spec_draft_questions: n,
            spec_questions: Array.from({ length: n }, (_, i) =>
              specQuestion(i + 1, true),
            ),
            options: [
              {
                id: "answer",
                label: "推奨のまま進める",
                description: "",
                button: true,
              },
            ],
          }),
          q("H-2", {
            question_title: heading,
            title: heading,
            task_id: null,
            spec_draft_questions: null,
            spec_questions: null,
          }),
        ],
        unreadable_workspaces: [],
      },
    });
    render(<App />);
    await act(async () => FakeEventSource.latest.open());
    const row = await openRow("回答待ちの課題");
    const spec = within(row).getByTestId("spec-hold");
    expect(
      within(spec)
        .getAllByTestId("spec-hold-question")
        .map((e) => e.getAttribute("data-number")),
    ).toEqual(Array.from({ length: n }, (_, i) => String(i + 1)));
    const li = spec.closest("li") as HTMLElement;
    expect(
      within(li).getAllByRole("heading", { level: 3 })[0],
    ).toHaveTextContent(heading);
    expect(
      within(li).getAllByRole("heading", { level: 3 })[0]?.textContent,
    ).not.toContain("H-1");
    expect(spec.textContent).not.toContain("H-1");
  },
);

// 保存された見出しの決まり（docs/features/spec-draft-questions.md 要件 3）の 5 つの場合。画面は保存された見出しをそのまま同じ文で出す。
const FIXED_SPEC_HEADING = "仕様の下書きに残った問いにどう答えるか";
const HEADING_CASES: [string, string][] = [
  ["1 件", "取り消しの範囲"],
  ["複数件", "取り消しの範囲（ほか2問）"],
  ["1 件目の題名が無い", FIXED_SPEC_HEADING],
  ["全体が 60 字ちょうど", `${"あ".repeat(54)}（ほか1問）`],
  ["1 字超過", FIXED_SPEC_HEADING],
];

const headingHold = (heading: string, id = "H-1") =>
  q(id, {
    question: "下書き: .flywheel/specs/c-1.md",
    question_title: heading,
    title: heading,
    task_id: null,
    explanation: { ...specExplanation, title: heading },
    spec_draft_questions: 1,
    spec_questions: [specQuestion(1, true)],
    options: [
      {
        id: "answer",
        label: "推奨のまま進める",
        description: "",
        button: true,
      },
    ],
  });

it.each(HEADING_CASES)(
  "下書きの保留が 1 つだけの行（%s）は、閉じた行の見出しに保存された見出しがそのまま同じ文で出る",
  async (_name, heading) => {
    const nh = fleet([answer]);
    window.location.hash = "#/a/alpha/waiting";
    installFakes({
      ...fixtures(),
      "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
      "/api/v1/questions": {
        questions: [headingHold(heading)],
        unreadable_workspaces: [],
      },
    });
    render(<App />);
    await act(async () => FakeEventSource.latest.open());
    const rows = await screen.findByTestId("waiting-rows");
    const head = await waitFor(() => {
      const found = within(rows)
        .getAllByRole("listitem")
        .map((r) => headOf(r))
        .find((h) => h?.getAttribute("aria-expanded") === "false");
      expect(found).toBeDefined();
      return found as HTMLElement;
    });
    // 閉じたまま（行を開く前）に、切られずに全部読める
    expect(head.textContent).toContain(heading);
  },
);

it.each(HEADING_CASES)(
  "同じ行に問いが 2 つ以上あるとき（%s）、開いた中の下書きの保留の見出しに保存された見出しがそのまま同じ文で出る",
  async (_name, heading) => {
    const nh = fleet([answer]);
    window.location.hash = "#/a/alpha/waiting";
    installFakes({
      ...fixtures(),
      "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
      "/api/v1/questions": {
        questions: [
          headingHold(heading),
          q("H-2", {
            question_title: "別の問い",
            title: "別の問い",
            task_id: null,
            spec_draft_questions: null,
            spec_questions: null,
          }),
        ],
        unreadable_workspaces: [],
      },
    });
    render(<App />);
    await act(async () => FakeEventSource.latest.open());
    const row = await openRow("回答待ちの課題");
    const spec = within(row).getByTestId("spec-hold");
    const li = spec.closest("li") as HTMLElement;
    expect(
      within(li).getAllByRole("heading", { level: 3 })[0]?.textContent,
    ).toBe(heading);
  },
);

// ---- 問いごとに選んで送る（docs/features/spec-draft-questions.md 要件 4）----

const specOptions = ["answer", "proceed", "skip"].map((id) => ({
  id,
  label: id,
  description: "",
  button: true,
}));
const selectHold = (check: string, questions: unknown[]) =>
  q("H-1", {
    question: "下書き: .flywheel/specs/c-1.md",
    question_title: "題名 1",
    title: "題名 1",
    task_id: null,
    check,
    explanation: specExplanation,
    spec_draft_questions: questions.length,
    spec_questions: questions,
    options: specOptions,
  });
const specAnswerPath =
  "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-1/answer";
const answered = () =>
  new Response(
    JSON.stringify({
      cycle: { started: false },
      hold: {},
      notice: operationNotice("答えました。"),
    }),
  );
const answerPosts = (requests: Recorded[]) =>
  requests.filter((r) => r.method === "POST" && r.url.endsWith("H-1/answer"));

it("1 問だけ選び直して「選んだ答えで進める」を押すと、全問の番号を入れた 1 回の要求になり、続けて押しても 1 回だけ送られる", async () => {
  let held = true;
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": () =>
      new Response(
        JSON.stringify({
          questions: held
            ? [
                selectHold("c1", [
                  specQuestion(1, true),
                  specQuestion(2, false),
                ]),
              ]
            : [],
          unreadable_workspaces: [],
        }),
      ),
    [specAnswerPath]: () => {
      held = false;
      return answered();
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  const radios = () =>
    within(spec).getAllByTestId("spec-hold-choice") as HTMLInputElement[];
  // おすすめは recommended=1（1 番目）。2 問目を 2 番目へ選び直す。
  expect(radios().map((r) => r.checked)).toEqual([true, false, true, false]);
  fireEvent.click(radios()[3] as HTMLElement);
  fireEvent.click(within(spec).getByTestId("spec-answer-selected"));
  const send = within(spec).getByTestId("hold-confirm-send");
  fireEvent.click(send);
  fireEvent.click(send);
  fireEvent.click(send);
  await waitFor(() => expect(answerPosts(requests)).toHaveLength(1));
  expect(JSON.parse(answerPosts(requests)[0]?.body ?? "{}")).toEqual({
    option: "answer",
    check: "c1",
    items: [
      { question: 1, choice: 1 },
      { question: 2, choice: 2 },
    ],
  });
});

it("選び直した後に「すべておすすめで進める」を押すと、全問のおすすめの番号を 1 回送る", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        selectHold("c1", [specQuestion(1, true), specQuestion(2, true)]),
      ],
      unreadable_workspaces: [],
    },
    [specAnswerPath]: answered,
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  fireEvent.click(
    within(spec).getAllByTestId("spec-hold-choice")[1] as HTMLElement,
  );
  fireEvent.click(within(spec).getByTestId("spec-answer-all"));
  expect(within(spec).getByTestId("spec-confirm-discard")).toBeInTheDocument();
  fireEvent.click(within(spec).getByTestId("hold-confirm-send"));
  await waitFor(() => expect(answerPosts(requests)).toHaveLength(1));
  expect(JSON.parse(answerPosts(requests)[0]?.body ?? "{}")).toEqual({
    option: "answer",
    check: "c1",
    items: [
      { question: 1, choice: 1 },
      { question: 2, choice: 1 },
    ],
  });
});

it("送ったときに問いが変わっていた（409）なら、画面を読み直し、問いが変わったことが出て、選んだ答えはおすすめへ戻る", async () => {
  let check = "c1";
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": () =>
      new Response(
        JSON.stringify({
          questions: [
            selectHold(check, [specQuestion(1, true), specQuestion(2, true)]),
          ],
          unreadable_workspaces: [],
        }),
      ),
    [specAnswerPath]: () => {
      check = "c2"; // 送っている間に問いの中身が変わった
      return new Response(
        JSON.stringify({ error: { code: "conflict", message: "changed" } }),
        { status: 409 },
      );
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  fireEvent.click(
    within(spec).getAllByTestId("spec-hold-choice")[1] as HTMLElement,
  );
  fireEvent.click(within(spec).getByTestId("spec-answer-selected"));
  const before = requests.filter((r) =>
    r.url.endsWith("/api/v1/questions"),
  ).length;
  fireEvent.click(within(spec).getByTestId("hold-confirm-send"));
  expect(await within(row).findByTestId("hold-changed")).toHaveTextContent(
    "問いか選択肢が変わっていました",
  );
  await waitFor(() =>
    expect(
      requests.filter((r) => r.url.endsWith("/api/v1/questions")).length,
    ).toBeGreaterThan(before),
  );
  expect(answerPosts(requests)).toHaveLength(1);
  // 読み直した問いはおすすめへ戻り、戻したことが出る
  await waitFor(() =>
    expect(
      (
        within(row).getAllByTestId("spec-hold-choice") as HTMLInputElement[]
      ).map((r) => r.checked),
    ).toEqual([true, false, true, false]),
  );
  expect(within(row).getByTestId("spec-selection-reset")).toHaveTextContent(
    "問いが変わったので、選んだ答えをおすすめに戻しました",
  );
});

it("残った問いの全部が全文で出る場合も、行の中で選んで 1 回で送れる", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        selectHold("c1", [specQuestion(1, false), specQuestion(2, false)]),
      ],
      unreadable_workspaces: [],
    },
    [specAnswerPath]: answered,
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  fireEvent.click(
    within(spec).getAllByTestId("spec-hold-choice")[1] as HTMLElement,
  );
  fireEvent.click(within(spec).getByTestId("spec-answer-selected"));
  fireEvent.click(within(spec).getByTestId("hold-confirm-send"));
  await waitFor(() => expect(answerPosts(requests)).toHaveLength(1));
  expect(JSON.parse(answerPosts(requests)[0]?.body ?? "{}").items).toEqual([
    { question: 1, choice: 2 },
    { question: 2, choice: 1 },
  ]);
});

it("「対話の欄で答える」は、いま選んでいる答えの下書きを入れ、送信はしない", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        selectHold("c1", [specQuestion(1, true), specQuestion(2, false)]),
      ],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  fireEvent.click(
    within(spec).getAllByTestId("spec-hold-choice")[1] as HTMLElement,
  );
  expect(within(spec).getByTestId("spec-answer-guide")).toHaveTextContent(
    "選択肢に無い答えが 1 件でもあるときは、すべての答えを対話の欄でまとめて伝えます。",
  );
  // 問いごとに選べる保留のボタンの名前は「対話の欄で答える」（前からある保留の「対話の欄で伝える」ではない）
  expect(within(spec).getByTestId("spec-draft-tell").textContent).toBe(
    "対話の欄で答える",
  );
  expect(
    within(spec).getByRole("button", {
      name: "対話の欄で答える（仕様の下書きの問いについて）",
    }),
  ).toBe(within(spec).getByTestId("spec-draft-tell"));
  expect(within(spec).queryByText("対話の欄で伝える")).toBeNull();
  fireEvent.click(within(spec).getByTestId("spec-draft-tell"));
  const box = (await screen.findByRole("textbox", {
    name: "オーケストレーターへの文",
  })) as HTMLTextAreaElement;
  await waitFor(() =>
    expect(box.value).toContain(
      "Q1 題名 1: 選択肢 2 案 1-B\nQ2 題名 2: 選択肢 1 全文の案 2-A",
    ),
  );
  expect(requests.filter(isAction)).toHaveLength(0);
});

// 選んだ答えは、別のエージェント・別の画面へ移ると引き継がない（要件 4「選択の保ち方」、AC-394725ca）。
const twoAgentsWithSameHold = () => {
  const both = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(both)),
    "/api/v1/questions": {
      questions: [
        // 同じ課題・同じ保留の ID・同じ照合の値を、別のエージェントも持つ
        selectHold("same-check", [
          specQuestion(1, true),
          specQuestion(2, true),
        ]),
        {
          ...selectHold("same-check", [
            specQuestion(1, true),
            specQuestion(2, true),
          ]),
          workspace: "beta",
        },
      ],
      unreadable_workspaces: [],
    },
  });
};
const choiceChecks = (row: HTMLElement) =>
  (within(row).getAllByTestId("spec-hold-choice") as HTMLInputElement[]).map(
    (r) => r.checked,
  );

it("別のエージェントへ切り替えると、同じ保留の ID・同じ照合の値でも、選び直した答えは引き継がれずおすすめが選ばれている", async () => {
  twoAgentsWithSameHold();
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  expect(choiceChecks(spec)).toEqual([true, false, true, false]);
  fireEvent.click(
    within(spec).getAllByTestId("spec-hold-choice")[1] as HTMLElement,
  );
  // 切り替える前に、おすすめと違う答えが実際に選ばれている
  expect(choiceChecks(spec)).toEqual([false, true, true, false]);
  fireEvent.click(
    within(screen.getByRole("navigation", { name: "エージェント" })).getByRole(
      "link",
      { name: /beta/ },
    ),
  );
  await waitFor(() => expect(window.location.hash).toContain("/a/beta/"));
  const betaRow = await openRow("回答待ちの課題");
  expect(choiceChecks(within(betaRow).getByTestId("spec-hold"))).toEqual([
    true,
    false,
    true,
    false,
  ]);
  // 戻っても、元のエージェントの選び直しは残っていない
  fireEvent.click(
    within(screen.getByRole("navigation", { name: "エージェント" })).getByRole(
      "link",
      { name: /alpha/ },
    ),
  );
  await waitFor(() => expect(window.location.hash).toContain("/a/alpha/"));
  const back = await openRow("回答待ちの課題");
  expect(choiceChecks(within(back).getByTestId("spec-hold"))).toEqual([
    true,
    false,
    true,
    false,
  ]);
});

it("「あなた待ち」で選び直した後、別の画面へ移って戻ると、おすすめに戻っている", async () => {
  twoAgentsWithSameHold();
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  fireEvent.click(
    within(spec).getAllByTestId("spec-hold-choice")[3] as HTMLElement,
  );
  expect(choiceChecks(spec)).toEqual([true, false, false, true]);
  act(() => {
    window.location.hash = "#/a/alpha/challenges";
  });
  await waitFor(() => expect(screen.queryByTestId("waiting-rows")).toBeNull());
  act(() => {
    window.location.hash = "#/a/alpha/waiting";
  });
  const again = await openRow("回答待ちの課題");
  expect(choiceChecks(within(again).getByTestId("spec-hold"))).toEqual([
    true,
    false,
    true,
    false,
  ]);
});

it("選び直していない（おすすめのまま）でも「対話の欄で答える」は全問の下書きを入れ、書きかけの文は残して後ろに足し、送信はしない", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [
        selectHold("c1", [specQuestion(1, true), specQuestion(2, false)]),
      ],
      unreadable_workspaces: [],
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  const tell = within(spec).getByTestId("spec-draft-tell");
  fireEvent.click(tell);
  const box = (await screen.findByRole("textbox", {
    name: "オーケストレーターへの文",
  })) as HTMLTextAreaElement;
  await waitFor(() =>
    expect(box.value).toContain(
      "Q1 題名 1: 選択肢 1 案 1-A\nQ2 題名 2: 選択肢 1 全文の案 2-A",
    ),
  );
  fireEvent.change(box, { target: { value: "書きかけの文" } });
  fireEvent.click(tell);
  await waitFor(() =>
    expect(box.value).toMatch(
      /^書きかけの文\n.*Q1 題名 1: 選択肢 1 案 1-A\nQ2 題名 2: 選択肢 1 全文の案 2-A/s,
    ),
  );
  expect(requests.filter(isAction)).toHaveLength(0);
});

// ---- 回数の上限に達した後の保留（core が保存する実際の文）----

const LIMIT_HAPPENED =
  "下書きづくりの回数の上限に達しました。次の 2 件に答えると、いまの下書きと答えを合わせて計画へ進みます。下書きは書き直しません。";
const LIMIT_ANSWER_EFFECT =
  "問いに、選んだ答え（選ばなければおすすめ）のとおり答えます。下書きは書き直さず、いまの下書きと答えを合わせて計画へ進みます";
const NORMAL_ANSWER_EFFECT =
  "問いに、おすすめのとおり答えます。答えを入れて仕様の下書きを書き直し、計画へ進みます";
const limitExplanation = {
  ...specExplanation,
  happened: LIMIT_HAPPENED,
  options: [
    { id: "answer", label: "問いに答える", effect: LIMIT_ANSWER_EFFECT },
    {
      id: "skip",
      label: "仕様の文書なしで計画する",
      effect: "仕様の文書を使わずに、計画を作ります",
    },
  ],
};
const limitHold = (explanation: unknown, ids: string[]) => ({
  ...selectHold("c1", [specQuestion(1, true), specQuestion(2, true)]),
  explanation,
  options: ids.map((id) => ({ id, label: id, description: "", button: true })),
});

it("回数の上限の保留（answer・skip）は「あなた待ち」でも、問いの中身が読め、「いまの下書きで計画へ進む」が出ず、選び直した答えが 1 回で送られる", async () => {
  const nh = fleet([answer]);
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    "/api/v1/questions": {
      questions: [limitHold(limitExplanation, ["answer", "skip"])],
      unreadable_workspaces: [],
    },
    [specAnswerPath]: answered,
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const row = await openRow("回答待ちの課題");
  const spec = within(row).getByTestId("spec-hold");
  expect(within(spec).getByTestId("spec-hold-happened").textContent).toBe(
    LIMIT_HAPPENED,
  );
  const items = within(spec).getAllByTestId("spec-hold-question");
  expect(items).toHaveLength(2);
  expect(
    within(items[0] as HTMLElement).getByTestId("spec-hold-title"),
  ).toHaveTextContent("1. 題名 1");
  expect(
    within(items[0] as HTMLElement).getByTestId("spec-hold-why"),
  ).toHaveTextContent("なぜ 1");
  expect(
    within(items[1] as HTMLElement).getByTestId("spec-hold-now"),
  ).toHaveTextContent("いま 2");
  expect(within(spec).queryByText("いまの下書きで計画へ進む")).toBeNull();
  expect(within(spec).queryByText("proceed")).toBeNull();
  const radios = within(spec).getAllByTestId(
    "spec-hold-choice",
  ) as HTMLInputElement[];
  fireEvent.click(radios[3] as HTMLElement);
  fireEvent.click(within(spec).getByTestId("spec-answer-selected"));
  const send = within(spec).getByTestId("hold-confirm-send");
  fireEvent.click(send);
  fireEvent.click(send);
  await waitFor(() => expect(answerPosts(requests)).toHaveLength(1));
  expect(JSON.parse(answerPosts(requests)[0]?.body ?? "{}")).toEqual({
    option: "answer",
    check: "c1",
    items: [
      { question: 1, choice: 1 },
      { question: 2, choice: 2 },
    ],
  });
});

it.each([
  [
    "上限に達していない保留",
    {
      ...specExplanation,
      options: [
        {
          id: "answer",
          label: "推奨のまま進める",
          effect: NORMAL_ANSWER_EFFECT,
        },
      ],
    },
    "答えを入れて仕様の下書きを書き直し、計画へ進みます",
  ],
  [
    "回数の上限の保留",
    limitExplanation,
    "下書きは書き直さず、いまの下書きと答えを合わせて計画へ進みます",
  ],
])(
  "答えるボタンの下の説明は、%s でもそのボタンの答え方とその後だけで、ほかのボタンの答え方が混ざらない",
  async (_name, explanation, after) => {
    const nh = fleet([answer]);
    window.location.hash = "#/a/alpha/waiting";
    installFakes({
      ...fixtures(),
      "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
      "/api/v1/questions": {
        questions: [limitHold(explanation, ["answer", "skip"])],
        unreadable_workspaces: [],
      },
    });
    render(<App />);
    await act(async () => FakeEventSource.latest.open());
    const row = await openRow("回答待ちの課題");
    const spec = within(row).getByTestId("spec-hold");
    const notes = within(spec)
      .getByTestId("spec-answer-buttons")
      .querySelectorAll(".hold-option-note");
    expect([...notes].map((n) => n.textContent)).toEqual([
      `どの問いもおすすめで答えます。${after}`,
      `問いごとに選んだ答えで答えます。${after}`,
    ]);
  },
);

// AC-51f8e944: 依頼の要約・違う点の囲み・規模の 1 行は計画の承認の行だけ。問い・完了確認（main マージの承認）の行には出ない。
it("AC-51f8e944: 問い・完了確認（main マージ）の行を開いても、違う点が書かれた計画の値を応答に持たせても、依頼の要約・違う点の囲み・規模の 1 行は出ない", async () => {
  const withDiff = (id: string, title: string) => {
    const base = approvalSummary(5).approval;
    return {
      approval: {
        ...base,
        challenge_id: id,
        title,
        plan: {
          ...base.plan,
          request_summary: "依頼の要約の文",
          request_differences: [
            { kind: "added", text: "設定の移行が増えた" },
            { kind: "ai_decided", text: "再送は 5 回までにした" },
          ],
        },
      },
    };
  };
  const done = {
    id: "C-4",
    title: "完了確認の課題",
    status: "awaiting_completion_approval",
    impact: { main_merge: true },
  };
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": fleet([answer, done]),
    "/api/v1/questions": () =>
      new Response(
        JSON.stringify({ questions: [q("H-1")], unreadable_workspaces: [] }),
      ),
    "/api/v1/workspaces/alpha/challenges/C-1/approval": withDiff(
      "C-1",
      "回答待ちの課題",
    ),
    "/api/v1/workspaces/alpha/challenges/C-4/approval": withDiff(
      "C-4",
      "完了確認の課題",
    ),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  for (const name of ["回答待ちの課題", "完了確認の課題"]) {
    const row = await openRow(name);
    // 開いた中身が描き終わるのを待ってから見る。
    await within(row).findByRole("link", { name: "詳細" });
    expect(within(row).queryByTestId("plan-panel-request-summary")).toBeNull();
    expect(within(row).queryByTestId("plan-panel-differences")).toBeNull();
    expect(within(row).queryByTestId("plan-panel-scale-line")).toBeNull();
    expect(row).not.toHaveTextContent("依頼の要約の文");
    expect(row).not.toHaveTextContent("依頼と違う点が");
    expect(row).not.toHaveTextContent("設定の移行が増えた");
  }
});
