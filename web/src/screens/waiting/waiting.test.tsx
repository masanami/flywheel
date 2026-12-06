import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

afterEach(() => vi.unstubAllGlobals());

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
  expect(screen.getByRole("link", { name: answer.title })).toHaveAttribute(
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
  expect(screen.getByRole("link", { name: answer.title })).toHaveAttribute(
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
  expect(
    within(rows)
      .getAllByRole("link")
      .map((l) => l.textContent),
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
  ]);
  expect(rows).toHaveTextContent("S-2");
  expect(rows).toHaveTextContent("S-1");
  expect(rows).not.toHaveTextContent("承認できない操作");
  expect(screen.getByRole("region", { name: /AI が対応中/ })).toHaveTextContent(
    "0 件",
  );
  const buttons = within(rows).getAllByRole("button");
  expect(buttons).toHaveLength(2);
  fireEvent.click(buttons[0] as HTMLButtonElement);
  // 片付けの行のボタンは対話の欄を開くだけで、クリックのイベントを書き出し文として渡さない。
  expect(
    screen.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toHaveValue("");
  expect(requests.filter((r) => r.method === "POST")).toEqual([]);
});

it("計画の承認待ちのうち出どころが issue のものは「提案」で「採用」を出し、それ以外は「計画の承認」のまま", async () => {
  const nh = fleet([
    { ...plan, id: "C-2", source: "issue" },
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
  expect(
    within(rows[0] as HTMLElement).getByRole("link", { name: "採用" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-2/approve-plan");
  expect(within(rows[1] as HTMLElement).queryByText("採用")).toBeNull();
});
