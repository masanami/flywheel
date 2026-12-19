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
import type {
  ApprovalPlan,
  ApprovalSummary,
  PlanQuestion,
  PlanTopic,
} from "../api/types.gen.ts";
import { ChatContext } from "../chat/context.ts";
import { planQuestionDraft } from "../chat/drafts.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { installFakes } from "../testing/fakes.ts";
import {
  PANEL_NOT_AWAITING_TEXT,
  PlanApprovalPanel,
} from "./PlanApprovalPanel.tsx";
import { CONFLICT_TEXT, PLAN_UPDATED_TEXT } from "./usePlanApprove.ts";

// 計画の承認の部品（中身の表示と、版の食い違い・拒否・承認待ちでないときの扱い）。

const APPROVAL = "/api/v1/workspaces/alpha/challenges/C-1/approval";
const APPROVE = "POST /api/v1/workspaces/alpha/challenges/C-1/approve";
const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status });

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.unstubAllGlobals();
  document.head.innerHTML = "";
  cleanup();
});

const plan = (over: Partial<ApprovalPlan> = {}): ApprovalPlan => ({
  body: "過去の形の本文",
  brief: null,
  budget_limit_reason: null,
  budget_limit_usd: 30,
  budget_usd: 30,
  has_source_binding: false,
  request_differences: null,
  request_summary: null,
  source_issue_scope: null,
  summary: "方針の本文",
  tasks: [
    {
      key: "a",
      title: "調べる",
      depends_on: [],
      flow_reason: null,
      planned_flow: null,
      phase: "next",
      source: null,
      budget_impl_usd: null,
      budget_review_usd: null,
    },
  ],
  topics: [],
  uses_integration: null,
  version: 1,
  ...over,
});

const baseQuestion: PlanQuestion = {
  number: 1,
  question: "どちらにしますか。",
  recommended: 2,
  options: [
    { label: "案A", example: null },
    { label: "案B", example: null },
  ],
  answer: null,
};
const topic: PlanTopic = {
  title: "論点の題",
  decision: "**太字**で決めたこと",
  questions: [baseQuestion],
};

const summary = (over: Partial<ApprovalSummary> = {}) => ({
  approval: {
    challenge_id: "C-1",
    kind: "plan",
    plan: plan(),
    spec_draft_answers: [],
    title: "通知の再送",
    version: 7,
    ...over,
  } as ApprovalSummary,
});

function open(approval: unknown, extra: Record<string, unknown> = {}) {
  const f = installFakes({ [APPROVAL]: approval, ...extra });
  const panel = (revision: number) => (
    <PlanApprovalPanel
      live={{ revision: { alpha: revision } } as never}
      agentName="alpha"
      id="C-1"
      proposal={false}
      rejectable
    />
  );
  const r = render(panel(1));
  return { ...f, changed: () => act(() => r.rerender(panel(2))) };
}

const approve = async () =>
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
const posts = (requests: { method: string; body: string | null }[]) =>
  requests.filter((r) => r.method === "POST").map((r) => r.body);

const task = (key: string, flow: string | null = "impl") => ({
  key,
  title: `題 ${key}`,
  depends_on: [],
  flow_reason: null,
  planned_flow: flow,
  phase: "next",
  source: null,
  budget_impl_usd: null,
  budget_review_usd: null,
});

const richPlan = (over: Partial<ApprovalPlan> = {}) =>
  plan({
    request_summary: "依頼の要約の文",
    request_differences: [],
    tasks: [task("a"), task("b"), task("c")],
    budget_limit_usd: 122.5,
    budget_limit_reason: "上限の理由の文",
    budget_usd: 80,
    issue_repo: "o/r",
    has_source_binding: true,
    source_issue_scope: "partial",
    brief: { what: "何をの文", why: "なぜいまの文" },
    topics: [
      {
        ...topic,
        questions: [
          {
            ...baseQuestion,
            options: [
              { label: "案A", example: "A を選ぶと X になる" },
              { label: "案B", example: null },
            ],
          },
          {
            ...baseQuestion,
            number: 2,
            answer: null,
            question: "二つ目の問い。",
          },
        ],
      },
    ],
    ...over,
  });

// AC-1463e7bf・AC-a2c301d4: 題名の繰り返しも、決めるのに要らない情報も出さず、1 行の文 → 決めてほしいこと → ボタンとリンクの順で出る。
it("AC-1463e7bf・AC-a2c301d4: あなた待ちの要約は、1 行の文・決めてほしいこと・ボタンとリンクの順で、決めるのに要らない情報は出さない", async () => {
  installFakes({
    [APPROVAL]: summary({
      plan: richPlan(),
      spec_draft_answers: [
        {
          answered_by: "supervisor",
          question: "下書きの問い",
          answer: "答え",
        },
      ] as never,
    }),
  });
  render(
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      proposal={false}
      rejectable
      detailHref="#/detail"
    />,
  );
  const panel = await screen.findByTestId("plan-panel");
  const order = [
    "plan-panel-request-summary",
    "plan-panel-differences",
    "plan-panel-scale-line",
    "plan-panel-topics",
    "plan-panel-approve",
    "plan-panel-detail-link",
  ].map((t) => within(panel).getByTestId(t));
  for (let i = 1; i < order.length; i++)
    expect(
      order[i - 1]?.compareDocumentPosition(order[i] as Node) ?? 0,
    ).toBeGreaterThanOrEqual(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(order[2]).toHaveTextContent(
    "3 件の作業・すべて標準の実装・上限 122.5 USD",
  );
  expect(within(panel).queryByTestId("plan-panel-start-line")).toBeNull();
  expect(order[5]).toHaveAttribute("href", "#/detail");
  expect(panel).not.toHaveTextContent("通知の再送");
  for (const t of [
    "plan-panel-tasks",
    "plan-panel-brief",
    "plan-panel-summary",
    "plan-panel-budget",
    "plan-panel-estimate",
    "plan-panel-limit-reason",
    "plan-panel-issue-repo",
    "plan-panel-source-scope",
    "plan-panel-spec-answers",
    "plan-panel-why",
    "task-box",
  ])
    expect(within(panel).queryByTestId(t)).toBeNull();
  for (const w of [
    "何をの文",
    "なぜいまの文",
    "上限の理由の文",
    "o/r",
    "下書きの問い",
    "決めたこと",
    "計画を見る",
  ])
    expect(panel).not.toHaveTextContent(w);
  expect(within(panel).getAllByRole("link")).toHaveLength(1);
});

// AC-3ea6253b・AC-6894af8c: 答えが要る問いだけを、選択肢・おすすめの印・選ぶとどうなるかと出す。example が空なら行を出さない。
it("AC-3ea6253b・AC-6894af8c: 答えの無い問いだけが選択肢・おすすめ・選ぶとどうなるかと出て、「おすすめのまま承認」と「対話の欄で答える」と案内が出る", async () => {
  const answered: PlanTopic = {
    title: "済み",
    decision: "決め済み",
    questions: [
      {
        ...baseQuestion,
        number: 9,
        question: "答え済みの問い。",
        answer: { choice: 1, label: "案A", recommended: true, text: null },
      },
    ],
  };
  open(
    summary({
      plan: richPlan({ topics: [...richPlan().topics, answered] }),
    }),
  );
  const topics = await screen.findByTestId("plan-panel-topics");
  const qs = within(topics).getAllByTestId("plan-question");
  expect(qs).toHaveLength(2);
  expect(topics).not.toHaveTextContent("答え済みの問い");
  expect(topics).not.toHaveTextContent("決め済み");
  expect(topics).not.toHaveTextContent("太字");
  const first = qs[0] as HTMLElement;
  expect(first).toHaveTextContent("A を選ぶと X になる");
  const examples = first.querySelectorAll(".plan-option-example");
  expect(examples).toHaveLength(1);
  expect((examples[0] as HTMLElement).textContent?.trim()).toBe(
    "A を選ぶと X になる",
  );
  expect(first.querySelector('[data-recommended="true"]')).toHaveTextContent(
    "案B",
  );
  expect(topics.querySelector("input, button, a")).toBeNull();
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(
    "おすすめのまま承認",
  );
  expect(screen.getByTestId("answer-in-chat")).toHaveTextContent(
    "対話の欄で答える",
  );
  expect(screen.getByTestId("plan-panel-replan-note")).toHaveTextContent(
    "おすすめと違う答えにすると、計画を作り直してから、もう一度承認をお願いします。",
  );
});

it("AC-3ea6253b・AC-6894af8c: 答えが要る問いが無いと「答えが要る問いはありません。」と「承認」だけで、「対話の欄で答える」も案内も出ない", async () => {
  open(summary({ plan: richPlan({ topics: [] }) }));
  await screen.findByTestId("plan-panel-scale-line");
  expect(screen.queryByTestId("open-questions-none")).toBeNull();
  expect(screen.getByTestId("plan-panel")).not.toHaveTextContent(
    "答えが要る問いはありません。",
  );
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(/^承認$/);
  expect(screen.queryByTestId("answer-in-chat")).toBeNull();
  expect(screen.queryByTestId("plan-panel-replan-note")).toBeNull();
});

it("全部答え済みの計画は、答え済みの問いの文を出さず「承認」だけで、承認は版だけを送る", async () => {
  const answered = plan({
    topics: [
      {
        ...topic,
        questions: [
          { ...baseQuestion, answer: 1 },
          {
            ...baseQuestion,
            number: 2,
            question: "二つ目の答え済みの問い。",
            answer: 2,
          },
        ] as never,
      },
    ],
  });
  const { requests } = open(summary({ plan: answered }), {
    [APPROVE]: { cycle: { reason: "started", started: true } },
  });
  await screen.findByTestId("plan-panel-scale-line");
  expect(screen.queryByTestId("open-questions-none")).toBeNull();
  expect(screen.getByTestId("plan-panel")).not.toHaveTextContent(
    "答えが要る問いはありません。",
  );
  const panel = screen.getByTestId("plan-panel");
  expect(panel).not.toHaveTextContent("どちらにしますか。");
  expect(panel).not.toHaveTextContent("二つ目の答え済みの問い。");
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(/^承認$/);
  expect(panel).not.toHaveTextContent("おすすめのまま承認");
  expect(screen.queryByTestId("answer-in-chat")).toBeNull();
  expect(screen.queryByTestId("plan-panel-replan-note")).toBeNull();
  await approve();
  await waitFor(() => expect(posts(requests)).toEqual(['{"version":7}']));
});

it("決定済みの論点だけの計画は、論点の題名と決めたことを出さず「承認」だけが出る", async () => {
  open(
    summary({
      plan: plan({
        topics: [
          {
            title: "決定済みの論点の題",
            decision: "決めたことの文章",
            questions: [],
          },
        ],
      }),
    }),
  );
  await screen.findByTestId("plan-panel-scale-line");
  expect(screen.queryByTestId("open-questions-none")).toBeNull();
  expect(screen.getByTestId("plan-panel")).not.toHaveTextContent(
    "答えが要る問いはありません。",
  );
  const panel = screen.getByTestId("plan-panel");
  expect(panel).not.toHaveTextContent("決定済みの論点の題");
  expect(panel).not.toHaveTextContent("決めたことの文章");
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(/^承認$/);
});

// AC-453ce1fc: 「おすすめのまま承認」は、いまの承認と同じ内容（版だけ）を送る。
it("AC-453ce1fc: 「おすすめのまま承認」は版だけを承認の口へ送る", async () => {
  const { requests } = open(summary({ plan: richPlan() }), {
    [APPROVE]: { cycle: { reason: "started", started: true } },
  });
  await approve();
  await waitFor(() => expect(posts(requests)).toEqual(['{"version":7}']));
});

it("AC-0f8aef61: 「対話の欄で答える」は対話の欄を開いて計画の問いへの答えの下書きを入れ、送信しない", async () => {
  const openAndFocus = vi.fn();
  installFakes({ [APPROVAL]: summary({ plan: richPlan() }) });
  render(
    <ChatContext.Provider value={{ openAndFocus, reportTask: () => {} }}>
      <PlanApprovalPanel
        live={{ revision: { alpha: 1 } } as never}
        agentName="alpha"
        id="C-1"
        proposal={false}
        rejectable
      />
    </ChatContext.Provider>,
  );
  fireEvent.click(await screen.findByTestId("answer-in-chat"));
  expect(openAndFocus).toHaveBeenCalledWith(
    planQuestionDraft("通知の再送", "C-1"),
  );
});

// AC-9d7311e0・AC-dc107f1e・AC-5b112bdd: 提案の行。
it("AC-9d7311e0・AC-dc107f1e・AC-5b112bdd: 提案の行は「採用すると、…」の後に「なぜいま」（本文があるときだけ）が出て、ボタンはいまのまま", async () => {
  const f = (p: ApprovalPlan) =>
    installFakes({ [APPROVAL]: summary({ plan: p }) });
  const view = () =>
    render(
      <PlanApprovalPanel
        live={{ revision: { alpha: 1 } } as never}
        agentName="alpha"
        id="C-1"
        proposal
        rejectable
      />,
    );
  f(richPlan());
  view();
  const line = await screen.findByTestId("plan-panel-start-line");
  expect(line).toHaveTextContent(
    "採用すると、3 件の作業（すべて標準の実装）を、上限 122.5 USD で始めます。",
  );
  expect(screen.getByTestId("plan-panel-why")).toHaveTextContent(
    "なぜいまの文",
  );
  expect(
    line.compareDocumentPosition(screen.getByTestId("plan-panel-why")) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(/^採用$/);
  expect(screen.getByTestId("answer-in-chat")).toHaveTextContent(
    /^対話の欄で伝える$/,
  );
  expect(screen.getByTestId("pass-control")).toBeInTheDocument();
  expect(screen.queryByTestId("plan-panel-replan-note")).toBeNull();
  cleanup();
  f(richPlan({ brief: null, topics: [] }));
  view();
  await screen.findByTestId("plan-panel-start-line");
  expect(screen.queryByTestId("plan-panel-why")).toBeNull();
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(/^採用$/);
  expect(screen.queryByTestId("answer-in-chat")).toBeNull();
});

it("AC-51f8e944: 詳細ページの判断の箱（box）は、決めてほしいことの件数とボタンだけを出し、詳細へのリンクは出さない", async () => {
  installFakes({ [APPROVAL]: summary({ plan: richPlan() }) });
  render(
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      variant="box"
      detailHref="#/detail"
      proposal={false}
      rejectable
    />,
  );
  expect(
    await screen.findByTestId("plan-panel-question-count"),
  ).toHaveTextContent("決めてほしいこと 2 件");
  expect(screen.queryByTestId("plan-panel-start-line")).toBeNull();
  expect(screen.queryByTestId("plan-panel-topics")).toBeNull();
  expect(screen.queryByRole("link")).toBeNull();
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(
    "おすすめのまま承認",
  );
  cleanup();
  installFakes({ [APPROVAL]: summary({ plan: richPlan({ topics: [] }) }) });
  render(
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      variant="box"
      proposal={false}
      rejectable
    />,
  );
  expect(
    await screen.findByTestId("plan-panel-question-count"),
  ).toHaveTextContent("答えが要る問いはありません。");
});

it("#798: 読み直しで計画の版が変わると知らせが出て、押すと新しい版を送って知らせは消える", async () => {
  let version = 7;
  const { requests, changed } = open(() => json(200, summary({ version })), {
    [APPROVE]: { cycle: { reason: "started", started: true } },
  });
  await screen.findByTestId("plan-panel-approve");
  changed();
  await waitFor(() => expect(requests).toHaveLength(2));
  expect(screen.queryByTestId("plan-updated")).toBeNull();
  cleanup();
  version = 7;
  const second = open(() => json(200, summary({ version })), {
    [APPROVE]: { cycle: { reason: "started", started: true } },
  });
  await screen.findByTestId("plan-panel-approve");
  version = 8;
  second.changed();
  expect(await screen.findByTestId("plan-updated")).toHaveTextContent(
    PLAN_UPDATED_TEXT,
  );
  await approve();
  await waitFor(() =>
    expect(posts(second.requests)).toEqual(['{"version":8}']),
  );
  expect(screen.queryByTestId("plan-updated")).toBeNull();
});

it("AC-342・AC-343 #811: conflict で失敗すると、計画が変わった旨が出て、要約を読み直す。自動では送り直さない", async () => {
  const { requests } = open(summary(), {
    [APPROVE]: () => json(409, { error: { code: "conflict", message: "x" } }),
  });
  await approve();
  expect(await screen.findByText(CONFLICT_TEXT)).toBeInTheDocument();
  await waitFor(() =>
    expect(requests.filter((r) => r.url === APPROVAL)).toHaveLength(2),
  );
  expect(posts(requests)).toHaveLength(1);
});

it.each([
  ["403 forbidden_origin", 403, "forbidden_origin", RELOAD_TEXT],
  ["403 だけ", 403, "something", RELOAD_TEXT],
  ["forbidden_origin だけ", 400, "forbidden_origin", RELOAD_TEXT],
  ["ほかの誤り", 500, "internal_error", "拒否"],
])(
  "#811: 承認が %s で拒まれたら理由を出し、再送しない",
  async (_n, status, code, text) => {
    const { requests } = open(summary(), {
      [APPROVE]: () => json(status, { error: { code, message: "拒否" } }),
    });
    await approve();
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(posts(requests)).toHaveLength(1);
  },
);

it.each([
  ["kind が plan でない", summary({ kind: "none" })],
  [
    "要約が invalid_transition",
    () => json(409, { error: { code: "invalid_transition", message: "x" } }),
  ],
  [
    "要約が terminal_state",
    () =>
      json(409, {
        error: { code: "terminal_state", message: "core: terminal state" },
      }),
  ],
])(
  "AC-348・AC-349 #811: %s ときは、承認待ちでない旨を出す",
  async (_n, approval) => {
    open(approval);
    expect(await screen.findByTestId("panel-not-awaiting")).toHaveTextContent(
      PANEL_NOT_AWAITING_TEXT,
    );
    expect(screen.queryByRole("button")).toBeNull();
    expect(document.body.textContent).not.toContain("terminal state");
  },
);

it.each(["terminal_state", "invalid_transition"])(
  "#811: 承認の口が %s を返すと、承認待ちでない旨に替わり、内部の英語の文は出ない",
  async (code) => {
    open(summary(), {
      [APPROVE]: () =>
        json(409, { error: { code, message: "core: internal words" } }),
    });
    await approve();
    expect(await screen.findByTestId("panel-not-awaiting")).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("internal words");
  },
);

// #1761: 計画の「承認」は主のボタン（丸く、人の番の橙の塗り）。
it("計画の「承認」は主のボタンの印を持つ", async () => {
  open(summary());
  expect(await screen.findByTestId("plan-panel-approve")).toHaveClass(
    "primary",
  );
});

it("詳細ページが読んだ計画の版と承認の要約の版が違うとき、箱は更新の知らせを出して承認を止める", async () => {
  installFakes({ [APPROVAL]: summary({ plan: richPlan() }) });
  const view = (readVersion: number) => (
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      variant="box"
      readVersion={readVersion}
      proposal={false}
      rejectable
    />
  );
  render(view(0));
  expect(await screen.findByTestId("plan-stale")).toHaveTextContent(
    PLAN_UPDATED_TEXT,
  );
  expect(screen.getByTestId("plan-panel-approve")).toBeDisabled();
  cleanup();
  render(view(1));
  await screen.findByTestId("plan-panel-approve");
  expect(screen.queryByTestId("plan-stale")).toBeNull();
  expect(screen.getByTestId("plan-panel-approve")).toBeEnabled();
});

it("承認の要約が読めないとき、要約の行は詳細ページへのリンクを残す", async () => {
  installFakes({
    [APPROVAL]: () =>
      json(500, { error: { code: "internal_error", message: "x" } }),
  });
  render(
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      proposal={false}
      rejectable
      detailHref="#/detail"
    />,
  );
  expect(await screen.findByTestId("plan-panel-detail-link")).toHaveAttribute(
    "href",
    "#/detail",
  );
});

// AC-41815a2f・AC-231971d7・AC-fb1b499e・AC-639132f3・AC-531accb5: 違う点の 3 つの場合（0 件・1 件以上・書かれていない）の文・件数・札・囲みの色。
const DIFFS = [
  { kind: "missing", text: "CI の失敗の通知は入らない" },
  { kind: "added", text: "設定の移行が増えた" },
  { kind: "ai_decided", text: "再送は 5 回までにした" },
  { kind: "hard_to_undo", text: "列の型を変える" },
];

async function openDiff(over: Partial<ApprovalPlan>) {
  installFakes({ [APPROVAL]: summary({ plan: richPlan(over) }) });
  render(
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      proposal={false}
      rejectable
    />,
  );
  return screen.findByTestId("plan-panel-differences");
}

it("AC-51f8e944: 詳細ページの判断の箱（box）は、要約・違う点が書かれた計画でも、要約・違う点の囲み・規模の 1 行を出さない（問いあり・問いなし）", async () => {
  for (const topics of [undefined, [] as PlanTopic[]]) {
    installFakes({
      [APPROVAL]: summary({
        plan: richPlan({
          request_differences: DIFFS,
          ...(topics ? { topics } : {}),
        }),
      }),
    });
    render(
      <PlanApprovalPanel
        live={{ revision: { alpha: 1 } } as never}
        agentName="alpha"
        id="C-1"
        variant="box"
        proposal={false}
        rejectable
      />,
    );
    const count = await screen.findByTestId("plan-panel-question-count");
    if (topics) {
      expect(count).toHaveTextContent("答えが要る問いはありません。");
    } else {
      expect(count).toHaveTextContent("決めてほしいこと 2 件");
    }
    expect(screen.queryByTestId("plan-panel-request-summary")).toBeNull();
    expect(screen.queryByTestId("plan-panel-differences")).toBeNull();
    expect(screen.queryByTestId("plan-panel-scale-line")).toBeNull();
    const panel = screen.getByTestId("plan-panel");
    expect(panel).not.toHaveTextContent("依頼の要約の文");
    expect(panel).not.toHaveTextContent("依頼と違う点が");
    expect(panel).not.toHaveTextContent("設定の移行が増えた");
    cleanup();
  }
});

it("AC-231971d7・AC-531accb5: 違う点が 0 件なら「依頼どおりの計画です」を落ち着いた色で出す", async () => {
  const box = await openDiff({ request_differences: [] });
  expect(box).toHaveTextContent("依頼どおりの計画です");
  expect(box).toHaveClass("plan-differences-calm");
  expect(box).not.toHaveClass("plan-differences-attention");
  expect(box).not.toHaveTextContent("確かめられていません");
});

it("AC-fb1b499e・AC-531accb5: 違う点が 1 件以上なら、件数と全部の札つきの行を書かれた順に、目立つ色で出す", async () => {
  const box = await openDiff({ request_differences: DIFFS });
  expect(box).toHaveTextContent("依頼と違う点が 4 件あります");
  expect(box).toHaveClass("plan-differences-attention");
  expect(box).not.toHaveTextContent("依頼どおりの計画です");
  const rows = within(box).getAllByTestId("plan-panel-difference");
  expect(rows.map((r) => r.textContent)).toEqual([
    "入らない: CI の失敗の通知は入らない",
    "増えた: 設定の移行が増えた",
    "AI が決めた: 再送は 5 回までにした",
    "戻しにくい: 列の型を変える",
  ]);
});

it("AC-639132f3・AC-531accb5: 違う点が書かれていない（null）なら、確かめられていない旨を目立つ色で出し、「依頼どおり」とは出さない", async () => {
  const box = await openDiff({ request_differences: null });
  expect(box).toHaveTextContent(
    "依頼との違いは確かめられていません。詳細ページを見てください。",
  );
  expect(box).toHaveClass("plan-differences-attention");
  expect(box).not.toHaveTextContent("依頼どおりの計画です");
  expect(box).not.toHaveTextContent("件あります");
});

it("AC-451079a4: 依頼の要約が null なら、要約の所に何も出ず、要旨や本文で代えない", async () => {
  await openDiff({
    request_summary: null,
    brief: { what: "何を", why: "なぜ" },
  });
  expect(screen.queryByTestId("plan-panel-request-summary")).toBeNull();
  const panel = screen.getByTestId("plan-panel");
  expect(panel).not.toHaveTextContent("方針の本文");
  expect(panel).not.toHaveTextContent("何を");
});

it("AC-3059e0eb: 要約と違う点の文の Markdown・HTML の記号は文字のまま出る", async () => {
  const box = await openDiff({
    request_summary: "**太字** <b>タグ</b> `code`",
    request_differences: [
      { kind: "added", text: "# 見出し <i>斜体</i> [a](b)" },
    ],
  });
  expect(screen.getByTestId("plan-panel-request-summary").textContent).toBe(
    "**太字** <b>タグ</b> `code`",
  );
  expect(box.querySelector("b, i, a, code, h1")?.tagName).toBe("B");
  expect(box.querySelectorAll("i, a, h1")).toHaveLength(0);
  expect(within(box).getByTestId("plan-panel-difference").textContent).toBe(
    "増えた: # 見出し <i>斜体</i> [a](b)",
  );
});

it("AC-ab13e592: 答えが要る問いが無い計画では、見出しも「答えが要る問いはありません。」も出ない", async () => {
  await openDiff({ topics: [] });
  const panel = screen.getByTestId("plan-panel");
  expect(panel).not.toHaveTextContent("決めてほしいこと");
  expect(panel).not.toHaveTextContent("答えが要る問いはありません。");
  expect(screen.queryByTestId("plan-panel-topics")).toBeNull();
});

it.each([
  ["null", null],
  ["0 件", []],
  ["1 件以上", DIFFS],
])(
  "AC-72860965・AC-741f8655: 違う点が %s でも、ボタンの言葉と送る内容（承認・却下・対話の欄の下書き）は変わらない",
  async (_n, diffs) => {
    const REJECT = "POST /api/v1/workspaces/alpha/challenges/C-1/reject";
    for (const topics of [[], richPlan().topics]) {
      for (const action of ["approve", "reject", "chat"] as const) {
        if (action === "chat" && topics.length === 0) continue;
        const openAndFocus = vi.fn();
        const f = installFakes({
          [APPROVAL]: summary({
            plan: richPlan({ request_differences: diffs, topics }),
          }),
          [APPROVE]: json(200, { ok: true }),
          [REJECT]: json(200, { ok: true }),
        });
        render(
          <ChatContext.Provider value={{ openAndFocus, reportTask: () => {} }}>
            <PlanApprovalPanel
              live={{ revision: { alpha: 1 } } as never}
              agentName="alpha"
              id="C-1"
              proposal={false}
              rejectable
            />
          </ChatContext.Provider>,
        );
        const btn = await screen.findByTestId("plan-panel-approve");
        expect(btn).toHaveTextContent(
          topics.length === 0 ? /^承認$/ : /^おすすめのまま承認$/,
        );
        const chat = screen.queryByTestId("answer-in-chat");
        expect(chat !== null).toBe(topics.length > 0);
        if (chat) expect(chat).toHaveTextContent(/^対話の欄で答える$/);
        const rejectBtn = within(
          screen.getByTestId("reject-control"),
        ).getByRole("button", { name: "却下" });
        if (action === "approve") {
          fireEvent.click(btn);
          await waitFor(() => expect(posts(f.requests)).toHaveLength(1));
          expect(JSON.parse(posts(f.requests)[0] ?? "{}")).toEqual({
            version: 7,
          });
        } else if (action === "reject") {
          fireEvent.change(screen.getByLabelText("却下の理由"), {
            target: { value: "理由の文" },
          });
          fireEvent.click(rejectBtn);
          await waitFor(() => expect(posts(f.requests)).toHaveLength(1));
          expect(f.requests.find((r) => r.method === "POST")?.url).toMatch(
            /\/reject$/,
          );
          expect(JSON.parse(posts(f.requests)[0] ?? "{}")).toEqual({
            reason: "理由の文",
            version: 7,
          });
        } else {
          fireEvent.click(chat as HTMLElement);
          expect(openAndFocus).toHaveBeenCalledWith(
            planQuestionDraft("通知の再送", "C-1"),
          );
          expect(posts(f.requests)).toHaveLength(0);
        }
        cleanup();
      }
    }
  },
);

it("AC-5c974af7: 提案の行には、違う点が書かれた計画でも、要約・違う点の囲み・規模の 1 行が出ない", async () => {
  installFakes({
    [APPROVAL]: summary({ plan: richPlan({ request_differences: DIFFS }) }),
  });
  render(
    <PlanApprovalPanel
      live={{ revision: { alpha: 1 } } as never}
      agentName="alpha"
      id="C-1"
      proposal
      rejectable
    />,
  );
  await screen.findByTestId("plan-panel-start-line");
  for (const t of [
    "plan-panel-request-summary",
    "plan-panel-differences",
    "plan-panel-scale-line",
  ])
    expect(screen.queryByTestId(t)).toBeNull();
});
