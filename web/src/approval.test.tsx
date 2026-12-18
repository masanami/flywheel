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
import { App } from "./App.tsx";
import type { ApprovalSummary } from "./api/types.gen.ts";
import { FakeEventSource, fixtures, installFakes } from "./testing/fakes.ts";

const meta = () => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok-123";
  document.head.append(m);
};

beforeEach(meta);
afterEach(() => {
  vi.unstubAllGlobals();
  for (const m of document.head.querySelectorAll("meta[name=flywheel-csrf]"))
    m.remove();
  cleanup();
});

const APPROVAL = "/api/v1/workspaces/alpha/challenges/C-1/approval";

function card(state: string, actions: string[], modifiers: string[] = []) {
  return {
    context: null,
    headline: null,
    modifiers,
    next_human_actions: actions,
    state,
  };
}

function challenge(status: string, version = 3) {
  return {
    created_at: "",
    dependencies: [],
    dependents: [],
    description: "説明",
    done_criteria: "完了条件",
    id: "C-1",
    priority: null,
    reporter: "me",
    chat_sessions: [],
    spec_cost_usd: 0,
    spec_draft: null,
    status,
    status_label: "",
    title: "題名",
    updated_at: "",
    urgency: null,
    version,
  };
}

function summary(over: Partial<ApprovalSummary> = {}): {
  approval: ApprovalSummary;
} {
  return {
    approval: {
      challenge_id: "C-1",
      completion_brief: null,
      conditions_after_release: [],
      conditions_after_release_heading: "",
      conflict_fixes: [],
      direct_completion: null,
      done_criteria: "完了条件の本文",
      kind: "completion",
      mergeability_note: "",
      other_pending_operations: [
        { id: "O-2", kind: "delete", summary: "古いデータの削除" },
      ],
      pairs: [],
      provisional_ids: [],
      plan: null,
      spec_draft_answers: [],
      spec_path: null,
      stages: {
        actual: null,
        expected: null,
        figure: null,
        issues: null,
        issues_answer: null,
        non_goals: null,
      },
      releases: [
        {
          approved_with_completion: true,
          excluded_note: null,
          excluded_reason: null,
          head_sha: "abc123def456",
          id: "O-1",
          merge_in: null,
          ref: "refs/pull/9/head",
          summary: "v1.0 を出す",
        },
        {
          approved_with_completion: false,
          excluded_note: null,
          excluded_reason: "not_a_pr_url",
          head_sha: null,
          id: "O-3",
          merge_in: null,
          ref: null,
          summary: "別の release",
        },
      ],
      tasks: [],
      title: "題名",
      uses_integration: null,
      version: 3,
      ...over,
    },
  };
}

function setup(
  state: string,
  actions: string[],
  extra: Record<string, unknown> = {},
  modifiers: string[] = [],
  showOver: Record<string, unknown> = {},
) {
  const f = fixtures();
  const c = card(state, actions, modifiers);
  f["/api/v1/workspaces/alpha/challenges"] = {
    challenges: [{ ...challenge(state), card: c }],
  };
  f["/api/v1/workspaces/alpha/challenges/C-1"] = {
    approvals: [],
    budget: { estimate_usd: null, limit_reason: null, limit_usd: null },
    tasks: [],
    card: c,
    challenge: challenge(state),
    conflict_fixes: [],
    direct_completions: [],
    holds: [],
    observation_groups: [],
    operations: [],
    plans: [],
    runs: [],
    pairs: [],
    source_binding: null,
    request_document: null,
    requirement: null,
    slice_split: null,
    source_children: [],
    supervisor_actions: [],
    supervisor_hands_taken: {},
    stages: {
      actual: null,
      expected: null,
      figure: null,
      issues: null,
      issues_answer: null,
      non_goals: null,
    },
    waiting: { prerequisites: [] },
    tree: {
      budget_usd: null,
      children: [],
      cost_usd: 0,
      dependencies: [],
      id: "C-1",
      next_human_actions: [],
      parent: null,
      status: "in_progress",
      status_label: "進行中",
      tasks: [],
      tasks_done: 0,
      tasks_total: 0,
      title: "t",
      updated_at: "2026-11-01T00:00:00.000Z",
      uses_integration: null,
    },
  };
  Object.assign(
    f["/api/v1/workspaces/alpha/challenges/C-1"] as object,
    showOver,
  );
  return installFakes({ ...f, ...extra });
}

async function open() {
  // 課題の詳細は URL のハッシュで開く（#803。前はボードのカードを押して開いていた）。
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  return await screen.findByTestId("challenge-detail");
}

it("AC-207: approve_plan を持つ課題の詳細は、計画を開くまで承認のボタンを出さず、承認の要約を読まない（#811 #1582）", async () => {
  const { requests } = setup("awaiting_plan_approval", ["approve_plan"]);
  const m = await open();
  await within(m).findByTestId("detail-plan-panel-toggle");
  expect(
    within(m).queryByRole("button", { name: /^承認/, hidden: true }),
  ).toBeNull();
  // 詳細を開いただけでは承認の要約を読まない（読むのは、部品を開いたとき）
  expect(requests.some((r) => r.url === APPROVAL)).toBe(false);
});

it("課題の詳細の頭でも、計画の部品を開くと同じ承認ができる（版つきで承認の口を 1 回呼ぶ）", async () => {
  const { requests } = setup("awaiting_plan_approval", ["approve_plan"], {
    [APPROVAL]: summary({
      kind: "plan",
      version: 9,
      plan: {
        body: "本文",
        summary: "方針",
        budget_usd: 1,
        budget_limit_usd: 2,
        brief: null,
        budget_limit_reason: null,
        uses_integration: null,
        issue_repo: null,
        tasks: [],
        topics: [],
        version: 9,
      },
    } as unknown as Partial<ApprovalSummary>),
    "POST /api/v1/workspaces/alpha/challenges/C-1/approve": {
      cycle: { reason: "started", started: true },
    },
  });
  const m = await open();
  fireEvent.click(
    await within(m).findByRole("button", {
      name: "計画を開いて確かめる",
      hidden: true,
    }),
  );
  fireEvent.click(
    await within(m).findByRole("button", { name: "承認", hidden: true }),
  );
  await waitFor(() =>
    expect(requests.filter((r) => r.method === "POST")).toHaveLength(1),
  );
  expect(requests.find((r) => r.method === "POST")?.body).toBe('{"version":9}');
});

it("#1582: 計画の部品に、費用の見込み・上限の理由・Issue の作成先・計画のタスクとフロー・下書きづくりの答えが出る", async () => {
  setup("awaiting_plan_approval", ["approve_plan"], {
    [APPROVAL]: summary({
      kind: "plan",
      plan: {
        body: "本文",
        summary: "方針",
        budget_usd: 1,
        budget_limit_usd: 5,
        budget_limit_reason: "調査が要る",
        uses_integration: null,
        issue_repo: "o/r",
        tasks: [
          {
            key: "a",
            title: "集計を直す",
            depends_on: [],
            planned_flow: "ticket",
            flow_reason: "通常の変更",
          },
        ],
        topics: [],
        version: 3,
      },
      spec_draft_answers: [
        {
          kind: "answer",
          question: "対象はどこまで",
          answer: "今月分",
          by: "owner",
          basis: [],
        },
      ],
    } as unknown as Partial<ApprovalSummary>),
  });
  const m = await open();
  fireEvent.click(await within(m).findByTestId("detail-plan-panel-toggle"));
  const panel = await within(m).findByTestId("plan-panel");
  expect(panel).toHaveTextContent("費用の見込み 1");
  expect(panel).toHaveTextContent("上限の理由: 調査が要る");
  expect(panel).toHaveTextContent("Issue 作成先: o/r");
  expect(within(panel).getByTestId("plan-panel-tasks")).toHaveTextContent(
    "集計を直す",
  );
  expect(within(panel).getByTestId("plan-task-flows")).toHaveTextContent(
    "通常の変更",
  );
  expect(within(panel).getByTestId("plan-task-flow-reason")).toHaveClass(
    "card-detail-multiline",
  );
  expect(
    within(panel).getByTestId("plan-panel-spec-answers"),
  ).toHaveTextContent("今月分");
});

const CHAT_BOX = "オーケストレーターへの文";
const TELL = "対話の欄で伝える";
const noGuide = (m: HTMLElement) => {
  expect(
    within(m).queryByRole("region", { name: "承認方法の案内", hidden: true }),
  ).toBeNull();
  expect(m.textContent).not.toContain("flywheel ");
  expect(m.textContent).not.toContain("ターミナル");
};

const pendingOp = (id: string, summary: string, kind = "delete") => ({
  approvable: true,
  approval_blocked_reason: null,
  approved_head: null,
  challenge_id: "C-1",
  closed_at: null,
  closed_reason: null,
  consecutive_failures: 0,
  created_at: "",
  executed_at: null,
  id,
  kind,
  last_execution_detail: null,
  last_execution_result: null,
  merge_commit: null,
  ref: null,
  state: "pending",
  summary,
  superseded_by: null,
  supersedes: null,
  version: 1,
  waiting_since: null,
});

it("AC-214: 計画の承認（出どころが分からない間）には、コマンドの案内も「対話の欄で伝える」も出ない", async () => {
  setup("awaiting_plan_approval", ["approve_plan"]);
  const m = await open();
  await within(m).findByTestId("detail-plan-panel-toggle");
  noGuide(m);
  expect(
    within(m).queryByRole("button", { name: TELL, hidden: true }),
  ).toBeNull();
});

it("AC-215: 完了の承認は、いまのボタンだけで、コマンドの案内も「対話の欄で伝える」も出ない", async () => {
  setup("awaiting_completion_approval", ["approve_completion"], {
    [APPROVAL]: summary(),
  });
  const m = await open();
  await within(m).findByTestId("detail-waiting");
  noGuide(m);
  expect(within(m).queryByTestId("budget-tell")).toBeNull();
  expect(
    within(m).queryByRole("button", { name: TELL, hidden: true }),
  ).toBeNull();
});

it("AC-216: 承認待ちの不可逆操作は、操作ごとに種類・要約と「対話の欄で伝える」が出て、押すと要約と ID の入った下書きが入り、承認するかは空いている", async () => {
  setup("in_progress", ["approve_operation"], {}, [], {
    operations: [
      pendingOp("O-7", "古いデータの削除"),
      pendingOp("O-8", "通知を送る", "external_send"),
    ],
  });
  const m = await open();
  const rows = await within(m).findAllByTestId("detail-operation");
  expect(rows).toHaveLength(2);
  expect(rows[0]).toHaveTextContent("削除");
  expect(rows[0]).toHaveTextContent("古いデータの削除");
  expect(rows[1]).toHaveTextContent("外部送信");
  noGuide(m);
  fireEvent.click(
    within(rows[1] as HTMLElement).getByRole("button", {
      name: /対話の欄で伝える/,
    }),
  );
  await waitFor(() =>
    expect(screen.getByRole("textbox", { name: CHAT_BOX })).toHaveValue(
      "「題名」の操作「通知を送る」（O-8）について答えます。\n承認するか: ",
    ),
  );
  // 操作だけを承認するボタンは作らない。
  expect(
    within(m).queryByRole("button", { name: /承認/, hidden: true }),
  ).toBeNull();
});

it("AC-217: 予算を使い切った課題の詳細に「対話の欄で伝える」が出て、押すと増やす額の欄の入った下書きが入る", async () => {
  setup("in_progress", ["increase_budget"]);
  const m = await open();
  noGuide(m);
  fireEvent.click(await within(m).findByTestId("budget-tell"));
  await waitFor(() =>
    expect(screen.getByRole("textbox", { name: CHAT_BOX })).toHaveValue(
      "「題名」の予算の枠を増やします。\n増やす額（USD）: ",
    ),
  );
});

it.each(["triage", "review_discrepancy", "clear_slot"])(
  "AC-218: %s だけなら対話の案内は出ない",
  async (code) => {
    setup("in_progress", [code]);
    const m = await open();
    await within(m).findByTestId("detail-waiting");
    noGuide(m);
    expect(
      within(m).queryByRole("button", { name: TELL, hidden: true }),
    ).toBeNull();
  },
);
