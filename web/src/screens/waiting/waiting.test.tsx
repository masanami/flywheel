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
import { buildWaitingRows } from "../../shell/waitingRows.ts";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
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
  await openRow("alpha の問い");
  expect(screen.getByRole("link", { name: "alpha の問い" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1/tasks/T-1",
  );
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
  await openRow("beta の問い");
  expect(
    await screen.findByRole("link", { name: "beta の問い" }),
  ).toHaveAttribute("href", "#/a/beta/challenges/C-1/tasks/T-1");
  expect(heading()).toHaveTextContent("1 件");
  expect(requests.filter((r) => r.method === "POST")).toEqual([]);
});

it("問いが取得できなくても課題を残し、架空の待ち時間を出さない", async () => {
  window.location.hash = "#/a/alpha/waiting";
  installFakes({
    ...fixtures(),
    "/api/v1/needs-human": fleet([
      { ...answer, wait_started_at: "2026-10-12T07:00:00Z" },
    ]),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  expect(heading()).toHaveTextContent("1 件");
  const row = await openRow(answer.title);
  expect(within(row).getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1",
  );
  expect(screen.queryByText(/\d+ (時間|分)待ち/)).toBeNull();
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
  await openRow(question.question);
  expect(screen.getByRole("link", { name: question.question })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1/tasks/T-1",
  );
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
  expect(screen.getByRole("link", { name: "新しい問い" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1/tasks/T-2",
  );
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
    "C-6",
    "C-5",
    "C-4",
    "C-4",
    "C-4",
    "C-4",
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
  // スロットの片付けの行は行き先が無いので、開いた中は相談のボタンだけ（リンクは無い）。
  const slot = await openRow("S-2");
  expect(within(slot).queryByRole("link")).toBeNull();
  fireEvent.click(
    within(slot).getByRole("button", { name: "対話の欄で相談する" }),
  );
  // 片付けの行のボタンは対話の欄を開くだけで、クリックのイベントを書き出し文として渡さない。
  expect(
    screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toHaveValue("");
  expect(requests.filter((r) => r.method === "POST")).toEqual([]);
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
    [APPROVE]: { cycle: { reason: "started", started: true } },
    "/api/v1/workspaces/alpha/challenges/C-3/approval": {
      approval: {
        ...approvalSummary(2).approval,
        challenge_id: "C-3",
        title: "取り込んだ提案",
      },
    },
    "POST /api/v1/workspaces/alpha/challenges/C-3/approve": {
      cycle: { reason: "started", started: true },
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
  // 本文の無い計画では、要旨を先頭に出す
  expect(within(panel).getByTestId("plan-panel-summary")).toHaveTextContent(
    "計画の要旨の文",
  );
  expect(within(panel).queryByTestId("plan-panel-brief")).toBeNull();
  expect(panel).toHaveTextContent("費用の上限 45 USD");
  expect(panel).toHaveTextContent("決めてほしいこと");
  expect(panel).toHaveTextContent("案B 推奨");
  expect(
    within(panel).getByRole("button", { name: "承認" }),
  ).toBeInTheDocument();
  expect(within(panel).queryByRole("button", { name: "採用" })).toBeNull();
  // 計画の論点への答えは画面から受けられないので、対話の欄へつなぐ
  fireEvent.click(
    within(panel).getByRole("button", { name: "対話の欄で答える" }),
  );
  expect(
    screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toBeInTheDocument();
  fireEvent.click(within(panel).getByRole("button", { name: "承認" }));
  await screen.findByTestId("waiting-done");
  expect(screen.getByTestId("waiting-done")).toHaveTextContent(
    "「計画の課題」を承認しました。",
  );
  const post = requests.find((r) => r.url.endsWith("C-2/approve"));
  expect(post?.method).toBe("POST");
  expect(post?.body).toBe('{"version":5}');

  const proposal = await openRow("取り込んだ提案");
  const p = await within(proposal).findByTestId("plan-panel");
  expect(within(p).queryByRole("button", { name: "承認" })).toBeNull();
  fireEvent.click(within(p).getByRole("button", { name: "採用" }));
  await screen.findByText(/「取り込んだ提案」を採用しました。/);
  expect(requests.find((r) => r.url.endsWith("C-3/approve"))?.body).toBe(
    '{"version":2}',
  );
  // 承認の口が返したサイクルの結果も出る
  expect(screen.getByTestId("waiting-done")).toBeInTheDocument();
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
  const row = rows[0] as HTMLElement;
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
  fireEvent.click(await within(row).findByRole("button", { name: "承認" }));
  await within(row).findByText(/計画が変わりました/);
  expect(screen.queryByTestId("waiting-done")).toBeNull();
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  // 読み直した版 6 の要約を読み、次の承認はその版で送られる
  expect(requests.filter((r) => r.url === APPROVAL).length).toBeGreaterThan(1);
  fireEvent.click(within(row).getByRole("button", { name: "承認" }));
  await waitFor(() =>
    expect(requests.filter((r) => r.method === "POST").at(-1)?.body).toBe(
      '{"version":6}',
    ),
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
        JSON.stringify({ cycle: { started: false }, hold: {} }),
      );
    },
    "POST /api/v1/workspaces/alpha/challenges/C-1/holds/H-2/answer": () => {
      qs = [];
      nh = fleet([]);
      return new Response(
        JSON.stringify({ cycle: { started: false }, hold: {} }),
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
  fireEvent.click(
    within(row).getAllByRole("button", { name: "案A" })[0] as HTMLElement,
  );
  fireEvent.click(await within(row).findByTestId("hold-confirm-send"));
  await screen.findByTestId("waiting-done");
  expect(requests.find((r) => r.url.endsWith("H-1/answer"))?.body).toBe(
    '{"option":"a","check":"chk-H-1"}',
  );
  // 残りの問いは行に出続ける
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
  // 全部答え終わって次の読み直しが来たときだけ、行が消える
  await act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(screen.queryByTestId("waiting-rows")).toBeNull());
  expect(screen.getByTestId("waiting-done")).toHaveTextContent("で答えました");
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
  expect(screen.queryByTestId("waiting-done")).toBeNull();
});

it("ボタンで選べる選択肢が無い問いには、ボタンの代わりに「対話の欄で答える」が出て、押すと入力欄へ移る", async () => {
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
    name: "対話の欄で答える",
  });
  expect(chatButtons).toHaveLength(2);
  fireEvent.click(chatButtons[0] as HTMLElement);
  expect(
    screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toBeInTheDocument();
  expect(requests.filter((r) => r.method === "POST")).toEqual([]);
});

it("仕様の下書きの保留（問いが複数）の行には回答のボタンも「対話の欄で答える」も出ず、「問いの詳細を見る」が課題の詳細へ移す。「詳細」のリンクは二重に出ない", async () => {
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
  const link = within(row).getByRole("link", { name: "問いの詳細を見る" });
  expect(link).toHaveAttribute("href", "#/a/alpha/challenges/C-1");
  expect(within(row).queryByRole("link", { name: "詳細" })).toBeNull();
  expect(requests.filter((r) => r.method === "POST")).toEqual([]);
});

it("回数の上限で止まった仕様の下書きの保留（問いが 1 件）の行でも、「いまの下書きで計画へ進む」などのボタンは出ず、「問いの詳細を見る」へ誘導する", async () => {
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
  const link = within(row).getByRole("link", { name: "問いの詳細を見る" });
  expect(link).toHaveAttribute("href", "#/a/alpha/challenges/C-1");
  expect(requests.filter((r) => r.method === "POST")).toEqual([]);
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
        JSON.stringify({ cycle: { started: false }, hold: {} }),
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
  expect(holds[0]).toHaveTextContent("通常の問い");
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
  const posts = requests.filter((r) => r.method === "POST");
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
  const posts = requests.filter((r) => r.method === "POST");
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
  expect(screen.queryByTestId("waiting-done")).toBeNull();
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  fireEvent.click(within(row).getByRole("button", { name: "却下" }));
  await waitFor(() =>
    expect(
      JSON.parse(
        requests.filter((r) => r.method === "POST").at(-1)?.body ?? "",
      ),
    ).toEqual({ version: 6, reason: "理由" }),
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
      if (version === 6) return new Response(JSON.stringify({}));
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
  expect(screen.queryByTestId("waiting-done")).toBeNull();
  fireEvent.click(within(row).getByRole("button", { name: "見送り" }));
  await screen.findByText("「計画の課題」を見送りました。");
  const posts = requests.filter((r) => r.method === "POST");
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
  for (const name of ["何を・どこまで", "なぜいま", "決めてほしいこと"]) {
    expect(within(panel).getByRole("heading", { level: 3, name })).toBeTruthy();
  }
  expect(
    within(panel).queryByRole("heading", {
      level: 4,
      name: "決めてほしいこと",
    }),
  ).toBeNull();
});

it.each([
  ["chat", "承認"],
  ["issue", "採用"],
])(
  "計画の承認の本文は文字のまま、費用の上限・決めてほしいこと・ボタンより先に出る（起票元 %s）",
  async (source, button) => {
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
      [APPROVE]: { cycle: { reason: "started", started: true } },
    });
    render(<App />);
    await act(async () => FakeEventSource.latest.open());
    const row = await openRow("計画の課題");
    const panel = await within(row).findByTestId("plan-panel");
    const brief = within(panel).getByTestId("plan-panel-brief");
    expect(brief).toHaveTextContent("# 見出しではない");
    expect(brief).toHaveTextContent("[リンクではない](https://example.com)");
    expect(brief).toHaveTextContent("いま要るから");
    expect(within(brief).queryByRole("link")).toBeNull();
    expect(
      within(brief).queryByRole("heading", { name: "見出しではない" }),
    ).toBeNull();
    expect(panel).not.toHaveTextContent("計画の要旨の文");
    const order = [
      brief,
      within(panel).getByTestId("plan-panel-budget"),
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
    await screen.findByTestId("waiting-done");
    expect(requests.find((r) => r.url.endsWith("C-2/approve"))?.body).toBe(
      '{"version":5}',
    );
  },
);

it("#1777: 閉じた行に取り込み元の Issue の番号と承認したときの影響の札が出る。値の無い行には出さない", async () => {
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
  expect(within(done).getByTestId("issue-number")).toHaveTextContent("#1472");
  const merge = within(done).getByTestId("impact");
  expect(merge).toHaveTextContent("main マージ");
  expect(merge).toHaveAttribute("data-impact", "main_merge");
  expect(merge).toHaveAttribute("title", "承認すると main へマージする");
  const p = byTitle("計画の課題");
  expect(within(p).getByTestId("issue-number")).toHaveTextContent("#1491");
  expect(within(p).getByTestId("impact")).toHaveTextContent(
    "費用 180 USD まで",
  );
  const none = byTitle("値の無い計画");
  expect(within(none).queryByTestId("issue-number")).toBeNull();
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
