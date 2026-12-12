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
  PlanTopic,
} from "../api/types.gen.ts";
import { BUDGET_UNSET_TEXT, RELOAD_TEXT } from "../labels.ts";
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

const topic: PlanTopic = {
  title: "論点の題",
  decision: "**太字**で決めたこと",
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

it("AC-314 #811: 上限と見込みが無いときは「未設定」を出し、上限の理由の行は出さない", async () => {
  open(summary({ plan: plan({ budget_limit_usd: null, budget_usd: null }) }));
  expect(await screen.findByTestId("plan-panel-budget")).toHaveTextContent(
    BUDGET_UNSET_TEXT,
  );
  expect(screen.getByTestId("plan-panel-estimate")).toHaveTextContent(
    BUDGET_UNSET_TEXT,
  );
  expect(screen.queryByTestId("plan-panel-limit-reason")).toBeNull();
});

// AC-742cd1bd: 偽のデータで source_issue_scope が "partial" の計画を表示すると、「一部だけ」の文を出す。
it("AC-742cd1bd: 取り込み元の対応がある課題で source_issue_scope が partial の計画には、「一部だけ（PR は Refs で…）」の文を出す", async () => {
  open(
    summary({
      plan: plan({ has_source_binding: true, source_issue_scope: "partial" }),
    }),
  );
  const line = await screen.findByTestId("plan-panel-source-scope");
  expect(line).toHaveTextContent(
    "取り込み元の Issue: 一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）",
  );
  expect(line).not.toHaveTextContent("全部");
});

it.each([
  ["whole", "whole" as const],
  ["null", null],
])(
  "取り込み元の対応がある課題で source_issue_scope が %s の計画には、「全部」の文を出す",
  async (_n, scope) => {
    open(
      summary({
        plan: plan({ has_source_binding: true, source_issue_scope: scope }),
      }),
    );
    expect(
      await screen.findByTestId("plan-panel-source-scope"),
    ).toHaveTextContent(
      "取り込み元の Issue: 全部（PR が反映先へ入ると Issue が閉じる）",
    );
  },
);

it("取り込み元の対応が無い課題では、partial の計画でも取り込み元の Issue の文を出さない", async () => {
  open(
    summary({
      plan: plan({ has_source_binding: false, source_issue_scope: "partial" }),
    }),
  );
  await screen.findByTestId("plan-panel-budget");
  expect(screen.queryByTestId("plan-panel-source-scope")).toBeNull();
});

it("AC-324・AC-332 #811: 承認の前のタスクの箱はリンクでなく、問いに選べる入力の要素は無い。論点の太字は強調になる", async () => {
  open(summary({ plan: plan({ topics: [topic] }) }));
  const topics = await screen.findByTestId("plan-panel-topics");
  expect(within(topics).getByText("太字").tagName).toBe("STRONG");
  expect(topics).toHaveTextContent("どちらにしますか。");
  expect(topics).toHaveTextContent("案A");
  expect(topics.querySelector("input")).toBeNull();
  expect(screen.getByTestId("task-box").tagName).not.toBe("A");
});

it("AC-350 #811: 要旨の無い過去の形の計画では、計画の本文を出し、「承認」も出る", async () => {
  open(summary({ plan: plan({ summary: null, tasks: [] }) }));
  expect(await screen.findByTestId("plan-panel-summary")).toHaveTextContent(
    "過去の形の本文",
  );
  expect(screen.getByTestId("plan-panel-approve")).toBeEnabled();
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
