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
import { App } from "../App.tsx";
import type {
  Approval,
  Hold,
  ShowCardResponse,
  ShowRun,
  SupervisorAction,
  Task,
  TreeTask,
} from "../api/types.gen.ts";
import { STEP_LABELS } from "../labels.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
  operationNotice,
} from "../testing/fakes.ts";

// タスクの詳細の画面（#810）。完了条件の 1 つずつを、名前の AC-<番号> が直接確かめる。
// ブラウザの試験（AC-426・AC-432）は web/e2e/task.spec.ts にある。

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
  cleanup();
});

const BASE = "/api/v1/workspaces/alpha";

const T = (id: string, p: Partial<Task> = {}): Task => ({
  activity: null,
  added: null,
  covers: [],
  lands_spec: false,
  taken_over: false,
  flow_reason: null,
  planned_flow: null,
  body: "",
  budget_impl_usd: 0,
  budget_review_usd: 0,
  artifacts: [],
  delegate: null,
  facts: {},
  land_wait: null,
  landing: null,
  verification: null,
  depends_on: [],
  done_criteria: "",
  id,
  non_goals: [],
  operation: "",
  plan_version: 1,
  repo: "",
  source_key: null,
  spent_usd: 0,
  status: "in_progress",
  title: `題名 ${id}`,
  ...p,
});

const N = (id: string, p: Partial<TreeTask> = {}): TreeTask => ({
  activity: null,
  cost_usd: 0,
  depends_on: [],
  id,
  key: `k-${id}`,
  phase: "running",
  progress: null,
  status: null,
  title: `題名 ${id}`,
  ...p,
});

let holdSeq = 0;
const hold = (p: Partial<Hold> = {}): Hold => ({
  hold_id: `H-${++holdSeq}`,
  scope: "challenge",
  answer: null,
  answer_option: null,
  answered_at: null,
  answered_by: null,
  answered_channel: null,
  answered_verification: null,
  closed_at: null,
  from_status: "in_progress",
  from_status_label: "進行中",
  kind: "human",
  options: [],
  question: "どちらにしますか",
  raised_at: "2026-11-01T00:00:00Z",
  relay_quote: null,
  relay_session: null,
  replan: false,
  note_undelivered: false,
  run_id: null,
  stop_kind: null,
  supervisor_findings: null,
  supervisor_recommendation: null,
  supervisor_state: null,
  task_id: "T-2",
  ...p,
});

const run = (id: string, p: Partial<ShowRun> = {}): ShowRun => ({
  challenge_id: "C-1",
  cost_source: "reported",
  cost_usd: 1.5,
  cycle_budget_usd: null,
  cycle_id: null,
  ended_at: null,
  error: null,
  fix_pending_ref: null,
  flywheel_version: null,
  id,
  judgment: null,
  kind: "delegate",
  max_budget_usd: 10,
  rate_limited: false,
  result: null,
  session_id: null,
  started_at: "2026-11-01T10:00:00Z",
  task_id: "T-2",
  ...p,
});

interface Over {
  tasks?: Task[];
  nodes?: TreeTask[];
  holds?: Hold[];
  runs?: ShowRun[];
  observation_groups?: ShowCardResponse["observation_groups"];
  source_children?: ShowCardResponse["source_children"];
}

function show(o: Over = {}): ShowCardResponse {
  return {
    additions: [],
    approvals: [],
    budget: { estimate_usd: null, limit_reason: null, limit_usd: null },
    card: {
      activity: null,
      context: null,
      headline: null,
      modifiers: [],
      next_human_actions: [],
      progress: null,
      slot_ids: [],
      state: "in_progress",
    },
    challenge: {
      chat_sessions: [],
      spec_cost_usd: 0,
      spec_draft: null,
      spec_rounds: [],
      spec_base_path: null,
      spec_is_draft: false,
      spec_path: null,
      context: null,
      created_at: "2026-01-01T00:00:00Z",
      dependencies: [],
      dependents: [],
      description: "",
      done_criteria: "",
      followup_of: null,
      headline: null,
      id: "C-1",
      improvement: null,
      integration_ref: null,
      priority: null,
      reporter: "me",
      source_issue_scope: null,
      status: "in_progress",
      status_label: "進行中",
      title: "請求の集計を直す",
      updated_at: "2026-01-01T00:00:00Z",
      urgency: null,
      uses_integration: null,
      version: 3,
    },
    conflict_fixes: [],
    direct_completions: [],
    goals: [],
    holds: o.holds ?? [],
    observation_groups: o.observation_groups ?? [],
    operations: [],
    pairs: [],
    plans: [],
    runs: o.runs ?? [],
    source_binding: null,
    request_document: null,
    requirement: null,
    slice_split: null,
    source_children: o.source_children ?? [],
    supervisor_actions: [],
    supervisor_hands_taken: {},
    survey: null,
    stages: {
      actual: null,
      expected: null,
      figure: null,
      issues: null,
      issues_answer: null,
      non_goals: null,
    },
    tasks: o.tasks ?? [T("T-2")],
    waiting: { prerequisites: [] },
    tree: {
      activity: null,
      budget_usd: null,
      children: [],
      cost_usd: 0,
      dependencies: [],
      done_at: null,
      id: "C-1",
      issue_number: null,
      next_human_actions: [],
      parent: null,
      progress: null,
      status: "in_progress",
      status_label: "進行中",
      tasks: o.nodes ?? [N("T-2")],
      tasks_done: 0,
      tasks_total: 1,
      title: "請求の集計を直す",
      updated_at: "2026-11-01T00:00:00.000Z",
      uses_integration: null,
    },
  };
}

async function open(
  detail: ShowCardResponse,
  opts: { hash?: string; extra?: Record<string, unknown> } = {},
) {
  window.location.hash = opts.hash ?? "#/a/alpha/challenges/C-1/tasks/T-2";
  const ctx = installFakes({
    ...fixtures(),
    [`${BASE}/challenges`]: {
      challenges: [{ ...detail.challenge, card: detail.card }],
    },
    [`${BASE}/challenges/C-1`]: detail,
    ...opts.extra,
  });
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const root = await screen.findByTestId("task-detail");
  return { root, ...ctx };
}

it("AC-92 #810: タスクの詳細の画面では、上の帯の「仕事の状態」に選んでいる印が付く", async () => {
  await open(show());
  const nav = screen.getByRole("navigation", { name: "画面" });
  expect(
    within(nav)
      .getByRole("link", { name: "仕事の状態" })
      .getAttribute("aria-current"),
  ).toBe("page");
  expect(
    within(nav)
      .getByRole("link", { name: "あなた待ち" })
      .getAttribute("aria-current"),
  ).toBeNull();
});

it("AC-108 #810: その課題に無いタスクを指す URL では、「見つかりません」と「あなた待ち」へのリンクが出る", async () => {
  window.location.hash = "#/a/alpha/challenges/C-1/tasks/T-99";
  installFakes({
    ...fixtures(),
    [`${BASE}/challenges/C-1`]: show(),
  });
  render(<App />);
  act(() => FakeEventSource.latest.open());
  expect((await screen.findByRole("alert")).textContent).toContain(
    "見つかりません",
  );
  expect(
    screen.getByRole("link", { name: "「あなた待ち」へ" }).getAttribute("href"),
  ).toBe("#/a/alpha/waiting");
  expect(screen.queryByTestId("task-detail")).toBeNull();
});

it("AC-285 #810: 「仕事の状態」へのリンクと、その課題の詳細へのリンク（課題の題名）が出る", async () => {
  const { root } = await open(show());
  const crumb = within(within(root).getByTestId("task-crumb"));
  expect(
    crumb.getByRole("link", { name: "仕事の状態" }).getAttribute("href"),
  ).toBe("#/a/alpha/work");
  expect(
    crumb.getByRole("link", { name: "請求の集計を直す" }).getAttribute("href"),
  ).toBe("#/a/alpha/challenges/C-1");
});

it("AC-286 #810: タスクの題名と、表示の区分の語が出る", async () => {
  const { root } = await open(
    show({
      tasks: [T("T-2", { title: "集計を書き直す" })],
      nodes: [N("T-2", { title: "集計を書き直す", phase: "next" })],
    }),
  );
  expect(
    within(root).getByRole("heading", { name: "集計を書き直す" }),
  ).toBeTruthy();
  expect(within(root).getByTestId("task-phase").textContent).toBe("次に実行");
});

it("AC-287 #810: 前提のタスクの題名が、そのタスクの詳細へのリンクとして出る", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-1", { title: "仕様を書く" }),
        T("T-2", { depends_on: ["T-1"] }),
      ],
      nodes: [N("T-1", { phase: "done" }), N("T-2", { depends_on: ["k-T-1"] })],
    }),
  );
  const pre = within(within(root).getByTestId("task-prerequisites"));
  expect(
    pre.getByRole("link", { name: "仕様を書く" }).getAttribute("href"),
  ).toBe("#/a/alpha/challenges/C-1/tasks/T-1");
});

it("AC-288 #810: このタスクを前提にしているタスクの題名が、「この後」にそのタスクの詳細へのリンクとして出る", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-2"),
        T("T-3", { title: "結合を確かめる", depends_on: ["T-2"] }),
      ],
      nodes: [N("T-2"), N("T-3", { phase: "blocked" })],
    }),
  );
  const after = within(within(root).getByTestId("task-dependents"));
  expect(
    after.getByRole("link", { name: "結合を確かめる" }).getAttribute("href"),
  ).toBe("#/a/alpha/challenges/C-1/tasks/T-3");
  expect(within(root).getByText("この後")).toBeTruthy();
});

it("AC-289 #810: tree のそのタスクの cost_usd が出る", async () => {
  const { root } = await open(show({ nodes: [N("T-2", { cost_usd: 3.2 })] }));
  expect(within(root).getByTestId("task-cost").textContent).toBe("3.2");
});

it("AC-290 #810: body が Markdown として整って出る（- で始まる行が箇条書きの要素になる）", async () => {
  const { root } = await open(
    show({
      tasks: [T("T-2", { body: "手順:\n\n- 表を作る\n- 件数を数える" })],
    }),
  );
  const items = within(within(root).getByTestId("task-body")).getAllByRole(
    "listitem",
  );
  expect(items.map((i) => i.textContent)).toEqual(["表を作る", "件数を数える"]);
});

it("AC-291 #810: done_criteria が Markdown として整って出る", async () => {
  const { root } = await open(
    show({
      tasks: [T("T-2", { done_criteria: "- 検査が通る\n- **件数**が合う" })],
    }),
  );
  const box = within(within(root).getByTestId("task-done-criteria"));
  expect(box.getAllByRole("listitem")).toHaveLength(2);
  expect(box.getByText("件数").tagName).toBe("STRONG");
});

it("AC-292 #810: non_goals の要素が箇条書きで出る", async () => {
  const { root } = await open(
    show({
      tasks: [T("T-2", { non_goals: ["画面は変えない", "旧基盤は止めない"] })],
    }),
  );
  const items = within(within(root).getByTestId("task-non-goals")).getAllByRole(
    "listitem",
  );
  expect(items.map((i) => i.textContent)).toEqual([
    "画面は変えない",
    "旧基盤は止めない",
  ]);
});

const waitingShow = () =>
  show({
    nodes: [N("T-2", { phase: "waiting" })],
    holds: [hold({ question: "表が既にあるときは作り直しますか" })],
  });

const CHAT_BOX = "オーケストレーターへの文";
const chatValue = () =>
  (screen.getByRole("textbox", { name: CHAT_BOX }) as HTMLTextAreaElement)
    .value;
const noCommand = (root: HTMLElement) => {
  expect(within(root).queryByLabelText("承認方法の案内")).toBeNull();
  expect(root.textContent).not.toContain("flywheel ");
  expect(root.textContent).not.toContain("ターミナル");
};

it("AC-293 #810: phase が waiting のタスクの詳細に、保留の問いの文と「対話の欄で伝える」が出て、コマンドの案内は出ない。押すと題名・タスク・問い・保留の ID の下書きが入る", async () => {
  const { root } = await open(waitingShow());
  const w = within(within(root).getByTestId("task-waiting"));
  expect(w.getByText("表が既にあるときは作り直しますか")).toBeTruthy();
  noCommand(root);
  fireEvent.click(w.getByTestId("answer-in-chat"));
  const hid = w.getByTestId("task-hold-id").textContent?.replace("保留: ", "");
  await waitFor(() =>
    expect(chatValue()).toBe(
      `「請求の集計を直す」のタスク「題名 T-2」の問い「表が既にあるときは作り直しますか」（${hid}）に答えます。\n答え: `,
    ),
  );
});

it("AC-294 #810: phase が waiting のタスクの詳細のボタンは、「対話の欄で伝える」だけ", async () => {
  const { root } = await open(waitingShow());
  const names = within(root)
    .queryAllByRole("button")
    .map((b) => b.textContent);
  expect(names).toEqual(["対話の欄で伝える"]);
});

// #814 掃除 6: 「あなたを待っているもの」は、答えていないオーナー宛ての保留があるとき出す（区分が waiting でなくても）。
it("#814: 区分が waiting でなくても、答えていないオーナー宛ての保留があれば「あなたを待っているもの」が出る", async () => {
  const { root } = await open(
    show({
      nodes: [N("T-2", { phase: "running" })],
      holds: [hold({ question: "走りながら上げた問い" })],
    }),
  );
  const w = within(within(root).getByTestId("task-waiting"));
  expect(w.getByText("走りながら上げた問い")).toBeTruthy();
});

it("#814: 区分が waiting なら、保留が見つからなくても「あなたを待っているもの」と「対話の欄で伝える」を 1 つ出す", async () => {
  const { root } = await open(
    show({ nodes: [N("T-2", { phase: "waiting" })], holds: [] }),
  );
  expect(within(root).getByTestId("task-waiting")).toBeTruthy();
  noCommand(root);
  fireEvent.click(within(root).getByTestId("task-waiting-tell"));
  await waitFor(() =>
    expect(chatValue()).toBe(
      "「請求の集計を直す」のタスク「題名 T-2」の回答待ちについて伝えます。\n内容: ",
    ),
  );
});

it("#814: 区分が waiting でなく、保留も答え済みなら「あなたを待っているもの」は出さない", async () => {
  const { root } = await open(
    show({
      nodes: [N("T-2", { phase: "running" })],
      holds: [hold({ answer: "はい" })],
    }),
  );
  expect(within(root).queryByTestId("task-waiting")).toBeNull();
});

const holdsShow = () =>
  show({
    holds: [
      hold({ question: "新しい問い", raised_at: "2026-11-01T02:00:00Z" }),
      hold({
        question: "古い問い",
        raised_at: "2026-11-01T01:00:00Z",
        answer: "そろえる",
        relay_quote: "旧基盤とそろえてほしい",
        replan: true,
      }),
      hold({ question: "別のタスクの問い", task_id: "T-9" }),
    ],
  });

it("AC-295 #810: 「問いと回答」に、そのタスクの保留の問いと回答が、古い順に出る", async () => {
  const { root } = await open(holdsShow());
  const rows = within(within(root).getByTestId("task-holds")).getAllByTestId(
    "task-hold",
  );
  expect(rows).toHaveLength(2);
  expect(rows[0]?.textContent).toContain("古い問い");
  expect(rows[0]?.textContent).toContain("そろえる");
  expect(rows[1]?.textContent).toContain("新しい問い");
});

it("#798: 保留の回答は Markdown として整えて出る（箇条書きが li になる。「回答:」の語は残る）", async () => {
  const { root } = await open(
    show({
      holds: [
        hold({
          question: "どうしますか",
          answer: "次の 2 つにする:\n\n- 案A を採る\n- **案B** は見送る",
        }),
      ],
    }),
  );
  const a = within(root).getByTestId("task-hold-answer");
  expect(a.textContent).toContain("回答:");
  expect([...a.querySelectorAll("li")].map((li) => li.textContent)).toEqual([
    "案A を採る",
    "案B は見送る",
  ]);
  expect(a.querySelector("li strong")?.textContent).toBe("案B");
});

it("AC-296 #810: 「問いと回答」に、ほかのタスクの保留は出ない", async () => {
  const { root } = await open(holdsShow());
  expect(within(root).queryByText("別のタスクの問い")).toBeNull();
});

it("AC-297 #810: 対話で受けた回答（relay_quote がある）の行に、発言の要旨が出る", async () => {
  const { root } = await open(holdsShow());
  expect(within(root).getByTestId("task-hold-quote").textContent).toContain(
    "旧基盤とそろえてほしい",
  );
});

it("AC-298 #810: 計画の作り直しへ回した回答（replan が真）の行に、その旨が出る", async () => {
  const { root } = await open(holdsShow());
  expect(within(root).getByTestId("task-hold-replan").textContent).toContain(
    "計画の作り直し",
  );
});

it("flywheel#1954: 添えた文が作業者へ届かなかった回答（note_undelivered が真）の行に、その旨が出る", async () => {
  const { root } = await open(
    show({
      holds: [
        hold({
          question: "品質ゲートが落ちた",
          answer: "rerun\n理由",
          answered_by: "alice",
          note_undelivered: true,
        }),
      ],
    }),
  );
  expect(
    within(root).getByTestId("task-hold-note-undelivered").textContent,
  ).toContain("届いていません");
});

it("AC-299 #810: 保留が 1 件も無いタスクの詳細に、「問いと回答」の区画は出ない", async () => {
  const { root } = await open(show({ holds: [hold({ task_id: "T-9" })] }));
  expect(within(root).queryByTestId("task-holds")).toBeNull();
  expect(within(root).queryByText("問いと回答")).toBeNull();
});

const runsShow = () =>
  show({
    tasks: [T("T-2")],
    runs: [
      run("R-1", {
        started_at: "2026-11-01T09:00:00Z",
        ended_at: "2026-11-01T09:30:00Z",
        result: "errored",
        cost_usd: 0.8,
      }),
      run("R-2", { started_at: "2026-11-01T10:00:00Z", cost_usd: 1.25 }),
      run("R-3", { task_id: "T-9", started_at: "2026-11-01T11:00:00Z" }),
    ],
  });

const reportBody = {
  report: {
    assumptions: ["既存のテストは変えない"],
    run_id: "R-2",
    unverified: ["本番の負荷での挙動"],
  },
};
const withReport = {
  [`${BASE}/runs/R-2/report`]: reportBody,
  [`${BASE}/runs/R-1/report`]: reportBody,
};

it("AC-300 #810: 実行の記録に、task_id がそのタスクの実行だけが、新しい順に出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const rows = within(root).getAllByTestId("task-run");
  expect(rows.map((r) => r.getAttribute("data-run-id"))).toEqual([
    "R-2",
    "R-1",
  ]);
});

it("#1482: 実行の記録に、そのタスクの変化の無かった状態確認が委譲ごとの束として時系列に入る", async () => {
  const group = (
    task_id: string,
    first_run_id: string,
    first_at: string,
    last_at: string,
  ) => ({
    contract_run_id: 1,
    count: 460,
    first_at,
    first_run_id,
    last_at,
    last_observation_run_id: "R-99",
    last_run_id: "R-99",
    task_id,
  });
  const s = runsShow();
  s.observation_groups = [
    // 最初の確認（08:30）は R-1（09:00）より前、最後の確認（09:50）は R-1 より後・R-2（10:00）より前。
    // 最後の確認の始まりの位置に出るなら R-2・束・R-1 の順。first_at で並べると落ちる。
    group("T-2", "R-50", "2026-11-01T08:30:00Z", "2026-11-01T09:50:00Z"),
    group("T-9", "R-60", "2026-11-01T09:40:00Z", "2026-11-01T09:55:00Z"),
  ];
  const { root } = await open(s, { extra: withReport });
  const list = within(root).getByTestId("task-runs");
  const items = [...list.querySelectorAll("ul.task-runs > li")].map(
    (li) => li.getAttribute("data-run-id") ?? li.getAttribute("data-testid"),
  );
  expect(items).toEqual(["R-2", "task-run-observations", "R-1"]);
  expect(
    within(list).getByTestId("task-run-observations").textContent,
  ).toContain("状態確認 460 回・変化なし");
  // 見出しの 2 つの時刻は、順に first_at と last_at（中の「中身を見る」の time は含めない）
  const headTimes = [
    ...within(list)
      .getByTestId("task-run-observations")
      .querySelectorAll(":scope > time"),
  ].map((t) => t.getAttribute("datetime"));
  expect(headTimes).toEqual(["2026-11-01T08:30:00Z", "2026-11-01T09:50:00Z"]);
});

it("AC-301 #810: 実行の記録の行に、その実行の種類が出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const kinds = within(root).getAllByTestId("run-kind");
  expect(kinds[0]?.textContent).toBe("委譲");
});

it("AC-302 #810: 実行の記録の行に、その実行の結果が出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const results = within(root).getAllByTestId("run-result");
  expect(results[0]?.textContent).toBe("実行中");
  expect(results[1]?.textContent).toBe("失敗");
});

it("AC-303 #810: 実行の記録の行に、その実行の費用が出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const costs = within(root).getAllByTestId("run-cost");
  expect(costs[0]?.textContent).toBe("1.25 USD");
  expect(costs[1]?.textContent).toBe("0.8 USD");
});

it("AC-304 #810: 実行の記録の行に、その実行の始まった時刻が出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const started = within(root).getAllByTestId("run-started");
  expect(started[0]?.getAttribute("datetime")).toBe("2026-11-01T10:00:00Z");
  expect(started[0]?.textContent).toMatch(/^\d+\/\d+ \d\d:\d\d$/);
});

it("AC-305 #810: 終わっている実行の行に、終わった時刻が出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const rows = within(root).getAllByTestId("task-run");
  const ended = within(rows[1] as HTMLElement).getByTestId("run-ended");
  expect(ended.getAttribute("datetime")).toBe("2026-11-01T09:30:00Z");
});

it("AC-306 #810: 終わっていない実行の行に、終わった時刻は出ない", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const rows = within(root).getAllByTestId("task-run");
  expect(within(rows[0] as HTMLElement).queryByTestId("run-ended")).toBeNull();
});

it("AC-307 #810: 委譲の実行が 2 件あるとき、報告の API は、新しい方の実行の ID で 1 回だけ呼ばれる", async () => {
  const { root, requests } = await open(runsShow(), { extra: withReport });
  await within(root).findByTestId("run-assumptions");
  const calls = requests.filter((r) => r.url.includes("/report"));
  expect(calls.map((c) => c.url)).toEqual([`${BASE}/runs/R-2/report`]);
});

it("#837: 報告の API の読み込みが失敗したとき（サーバのエラー）、実行の記録の区画に「報告を読み込めませんでした。」が出る", async () => {
  const { root } = await open(runsShow(), {
    extra: {
      [`${BASE}/runs/R-2/report`]: () =>
        new Response(
          JSON.stringify({ error: { code: "store_error", message: "boom" } }),
          { status: 500 },
        ),
    },
  });
  const msg = await within(root).findByTestId("run-report-error");
  expect(msg.textContent).toBe("報告を読み込めませんでした。");
  expect(
    within(within(root).getByTestId("task-runs")).getByTestId(
      "run-report-error",
    ),
  ).toBe(msg);
});

it("#837: 報告の API が通信で失敗したときも、同じ文が出る", async () => {
  const { root } = await open(runsShow(), {
    extra: {
      [`${BASE}/runs/R-2/report`]: () => {
        throw new TypeError("network");
      },
    },
  });
  const msg = await within(root).findByTestId("run-report-error");
  expect(msg.textContent).toBe("報告を読み込めませんでした。");
});

it("#837: 報告が無いとき（実行が無い not_found・報告の中身が空）は、読み込みの失敗の文を出さない", async () => {
  const notFound = await open(runsShow(), {
    extra: {
      [`${BASE}/runs/R-2/report`]: () =>
        new Response(
          JSON.stringify({ error: { code: "not_found", message: "no" } }),
          { status: 404 },
        ),
    },
  });
  await waitFor(() =>
    expect(
      notFound.requests.filter((r) => r.url.includes("/report")).length,
    ).toBe(1),
  );
  await new Promise((r) => setTimeout(r, 20));
  expect(within(notFound.root).queryByTestId("run-report-error")).toBeNull();
  cleanup();

  const empty = await open(runsShow(), {
    extra: {
      [`${BASE}/runs/R-2/report`]: {
        report: { assumptions: [], run_id: "R-2", unverified: [] },
      },
    },
  });
  await waitFor(() =>
    expect(empty.requests.filter((r) => r.url.includes("/report")).length).toBe(
      1,
    ),
  );
  await new Promise((r) => setTimeout(r, 20));
  expect(within(empty.root).queryByTestId("run-report-error")).toBeNull();
});

it("AC-308 #810: 報告に仮定があるとき、実行の記録の区画に、その仮定が出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const box = await within(root).findByTestId("run-assumptions");
  expect(box.textContent).toContain("既存のテストは変えない");
  expect(
    within(within(root).getByTestId("task-runs")).getByTestId(
      "run-assumptions",
    ),
  ).toBe(box);
});

it("AC-309 #810: 報告に確かめていないことがあるとき、実行の記録の区画に、それが出る", async () => {
  const { root } = await open(runsShow(), { extra: withReport });
  const box = await within(root).findByTestId("run-unverified");
  expect(box.textContent).toContain("本番の負荷での挙動");
});

it("AC-310 #810: source_key があるタスクの詳細に、取り込み元の子の題名（上流へのリンク）と、上流の状態が出る", async () => {
  const { root } = await open(
    show({
      tasks: [T("T-2", { source_key: "example/b#29" })],
      source_children: [
        {
          external_key: "example/b#29",
          parent_external_key: "example/b#28",
          title: "集計クエリを書き直す",
          upstream_state: "closed",
          url: "https://example.com/b/issues/29",
        },
      ],
    }),
  );
  const src = within(within(root).getByTestId("task-source"));
  const a = src.getByRole("link", { name: "集計クエリを書き直す" });
  expect(a.getAttribute("href")).toBe("https://example.com/b/issues/29");
  expect(within(root).getByTestId("task-upstream").textContent).toBe(
    "閉じている",
  );
});

it("#810: 報告を読めなくても、実行の記録は出る（報告の区画だけ出ない）", async () => {
  const { root } = await open(runsShow());
  await waitFor(() =>
    expect(within(root).getAllByTestId("task-run")).toHaveLength(2),
  );
  expect(within(root).queryByTestId("run-assumptions")).toBeNull();
});

it("#810: 前提・この後のリンクの横に、そのタスクの表示の区分が出る", async () => {
  const { root } = await open(
    show({
      tasks: [T("T-1"), T("T-2", { depends_on: ["T-1"] })],
      nodes: [N("T-1", { phase: "done" }), N("T-2")],
    }),
  );
  expect(
    within(within(root).getByTestId("task-prerequisites")).getByText("完了"),
  ).toBeTruthy();
});

// 誰が答えたかは、経路と本人確認の方式の組で決まる（対話で受けた回答は、経路が cli・方式が relayed で記録される）。
it.each([
  ["cli", "relayed", "あなた（対話）"],
  ["ui", "none", "あなた（画面のボタン）"],
  ["cli", "tty_confirm", "あなた（ターミナル）"],
  ["invoker", "none", "invoker"],
])(
  "#810: 回答の行に、誰が答えたかが出る（経路 %s・方式 %s）",
  async (channel, verification, want) => {
    const { root } = await open(
      show({
        holds: [
          hold({
            answer: "はい",
            answered_channel: channel,
            answered_verification: verification,
          }),
        ],
      }),
    );
    expect(within(root).getByTestId("task-hold-by").textContent).toContain(
      want,
    );
  },
);

// ---- 委譲先の実行・成果物・値・検証・費用の枠（#931。AC-63〜80・82〜84）----
const D = (p: Partial<NonNullable<Task["delegate"]>> = {}) => ({
  requested_kind: null,
  run_id: "R-1",
  state: "succeeded",
  summary: "要約",
  flow: null,
  definition: null,
  graph: null,
  steps: [],
  ...p,
});

it("AC-63 AC-64 AC-65 AC-79 #931: 委譲先の実行の状態の語・要約・求めていることが出る", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-2", {
          delegate: D({
            state: "waiting",
            summary: "待っています",
            requested_kind: "answer",
          }),
        }),
      ],
    }),
  );
  const sec = within(within(root).getByTestId("task-delegate"));
  expect(sec.getByTestId("delegate-state").textContent).toBe("待機中");
  expect(sec.getByTestId("delegate-summary").textContent).toBe("待っています");
  expect(sec.getByTestId("delegate-requested").textContent).toBe("回答");
});

it("AC-66 #931: delegate が null なら「委譲先の実行」の区画は出ない", async () => {
  const { root } = await open(show());
  expect(within(root).queryByTestId("task-delegate")).toBeNull();
});

it("AC-84 #931: 要約の Markdown の記法は整えず文字のまま出る", async () => {
  const text = "# 見出し\n**太字** [x](http://e.com)";
  const { root } = await open(
    show({ tasks: [T("T-2", { delegate: D({ summary: text }) })] }),
  );
  const el = within(root).getByTestId("delegate-summary");
  expect(el.textContent).toBe(text);
  expect(el.querySelector("a, h1, strong")).toBeNull();
  // 改行は保ち、長い語は途中でも折り返す（#1736）
  expect(el).toHaveClass("card-detail-multiline");
});

it("AC-67 AC-68 AC-69 AC-70 AC-80 #931: 成果物の種類（語に直す）・状態（記録のまま）・http(s) だけのリンク・統合先の語", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-2", {
          artifacts: [
            {
              kind: "pull_request",
              ref: "https://example.com/pr/1",
              role: "integration",
              state: "Merged_x",
            },
            {
              kind: "pr",
              ref: "javascript:alert(1)",
              role: null,
              state: "open",
            },
          ],
        }),
      ],
    }),
  );
  const items = within(root).getAllByTestId("task-artifact");
  expect(
    within(items[0] as HTMLElement).getByTestId("artifact-kind").textContent,
  ).toBe("成果物（pull_request）");
  expect(
    within(items[1] as HTMLElement).getByTestId("artifact-state").textContent,
  ).toBe("open");
  expect(
    within(items[0] as HTMLElement).getByTestId("artifact-state").textContent,
  ).toBe("Merged_x");
  expect(
    within(items[0] as HTMLElement)
      .getByRole("link")
      .getAttribute("href"),
  ).toBe("https://example.com/pr/1");
  expect(
    within(items[0] as HTMLElement).getByTestId("artifact-role").textContent,
  ).toBe("統合先");
  expect(
    within(items[1] as HTMLElement).getByTestId("artifact-kind").textContent,
  ).toBe("プルリクエスト");
  expect(within(items[1] as HTMLElement).queryByRole("link")).toBeNull();
  expect(
    within(items[1] as HTMLElement).getByTestId("artifact-ref").textContent,
  ).toBe("javascript:alert(1)");
  expect(
    within(items[1] as HTMLElement).queryByTestId("artifact-role"),
  ).toBeNull();
});

it("AC-71 AC-72 #931: facts の名前と値が出る。空なら区画は出ない", async () => {
  const a = await open(
    show({ tasks: [T("T-2", { facts: { self_review: "complete" } })] }),
  );
  const f = within(a.root).getByTestId("task-fact");
  expect(f.textContent).toContain("self_review");
  expect(f.textContent).toContain("complete");
  cleanup();
  const b = await open(show());
  expect(within(b.root).queryByTestId("task-facts")).toBeNull();
});

it("AC-73 AC-74 AC-75 #931: 検証の判定の語・理由・時刻が出る", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-2", {
          verification: {
            at: "2026-11-01T10:00:00Z",
            reason: "条件を確かめた",
            verdict: "met",
          },
        }),
      ],
    }),
  );
  const sec = within(within(root).getByTestId("task-verification"));
  expect(sec.getByTestId("verification-verdict").textContent).toBe("満たした");
  expect(sec.getByTestId("verification-reason").textContent).toBe(
    "条件を確かめた",
  );
  expect(sec.getByTestId("verification-at").textContent).toMatch(
    /^\d{2}\/\d{2} \d{2}:\d{2}$/,
  );
  expect(sec.getByTestId("verification-at").getAttribute("datetime")).toBe(
    "2026-11-01T10:00:00Z",
  );
});

it.each([
  ["AC-76", "verified", "検証済み"],
  ["AC-77", "sent", "統合中"],
  ["AC-78", "landed", "統合済み"],
])("%s #931: landing が %s のとき「%s」が出る", async (_ac, landing, word) => {
  const { root } = await open(show({ tasks: [T("T-2", { landing })] }));
  expect(within(root).getByTestId("task-landing").textContent).toBe(word);
});

it("AC-82 AC-83 #931: 「費用」に枠（実装とレビュー対応）と使った額が出る", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-2", {
          budget_impl_usd: 4,
          budget_review_usd: 2.5,
          spent_usd: 0.9,
        }),
      ],
      nodes: [N("T-2", { cost_usd: 1.25 })],
    }),
  );
  expect(within(root).getByTestId("task-budget-impl").textContent).toBe("4");
  expect(within(root).getByTestId("task-budget-review").textContent).toBe(
    "2.5",
  );
  expect(within(root).getByTestId("task-cost").textContent).toBe("1.25");
  // 枠に数える使った額（spent_usd）は、実行の全費用（cost_usd）とは別に、枠の欄へ並べて出す。
  expect(within(root).getByTestId("task-spent").textContent).toBe("0.9");
  expect(within(root).getByTestId("task-budget").textContent).toBe(
    "枠使った額 0.9 USD ／ 実装 4 USD ・ レビュー対応 2.5 USD",
  );
});

it("成果物の状態が空文字のとき、区切りと状態を出さない", async () => {
  const { root } = await open(
    show({
      tasks: [
        T("T-2", {
          artifacts: [
            { kind: "branch", ref: "feat/x", role: null, state: "" },
            { kind: "branch", ref: "feat/y", role: null, state: "open" },
          ],
        }),
      ],
    }),
  );
  const items = within(root).getAllByTestId("task-artifact");
  expect(
    within(items[0] as HTMLElement).queryByTestId("artifact-state"),
  ).toBeNull();
  expect(items[0]?.textContent).toBe("ブランチ ・ feat/x");
  expect(items[1]?.textContent).toBe("ブランチ ・ feat/y ・ open");
});

it("AC-129: 実行に確かめ待ちの中身（fix_pending_ref）があるタスクの詳細に、コンフリクトの解消の確かめを待っている旨が出る", async () => {
  const { root } = await open(
    show({ runs: [run("R-1", { fix_pending_ref: "abc123" })] }),
  );
  expect(within(root).getByTestId("task-fix-pending")).toHaveTextContent(
    "コンフリクトの解消の確かめを待っています",
  );
  // 区分の語は変えない
  expect(within(root).getByTestId("task-phase")).toHaveTextContent("着手済み");
});

it("AC-129: 確かめ待ちの中身が無ければ、その旨は出さない", async () => {
  const { root } = await open(show({ runs: [run("R-1")] }));
  expect(within(root).queryByTestId("task-fix-pending")).toBeNull();
});

// S4c-3（AC-127）: タスクの詳細に保留の ID が出る。課題の開いている保留が 2 つ以上のとき、案内のコマンドは --hold つきでこのタスクの保留を指す（AC-126）。
it("AC-127 S4c-3: タスクの詳細の待ちと問いと回答に、保留の ID（H-<番号>）が出る", async () => {
  const { root } = await open(
    show({
      nodes: [N("T-2", { phase: "waiting" })],
      holds: [hold({ hold_id: "H-7", scope: "task", question: "問い 7" })],
    }),
  );
  const w = within(within(root).getByTestId("task-waiting"));
  expect(w.getByTestId("task-hold-id").textContent).toContain("H-7");
  expect(
    within(within(root).getByTestId("task-holds")).getByText(/H-7/),
  ).toBeTruthy();
});

it("AC-126 S4c-3: 開いている保留が 2 つの課題のタスクの詳細は、「対話の欄で伝える」の下書きに、このタスクの保留の ID だけを含む", async () => {
  const { root } = await open(
    show({
      nodes: [N("T-2", { phase: "waiting" })],
      holds: [
        hold({ hold_id: "H-7", scope: "task", task_id: "T-2" }),
        hold({
          hold_id: "H-8",
          scope: "task",
          task_id: "T-3",
          raised_at: "2026-11-02T00:00:00Z",
        }),
      ],
    }),
  );
  const w = within(within(root).getByTestId("task-waiting"));
  noCommand(root);
  expect(w.getAllByTestId("answer-in-chat")).toHaveLength(1);
  fireEvent.click(w.getByTestId("answer-in-chat"));
  await waitFor(() => expect(chatValue()).toContain("（H-7）に答えます。"));
  expect(chatValue()).not.toContain("H-8");
});

// 画面のボタンで選ぶだけの回答（区切り S4d-2 の T5）。
const opts2 = [
  { id: "yes", label: "作り直す", description: "表を消して作る", button: true },
  { id: "no", label: "そのまま使う", description: "", button: true },
  { id: "add", label: "足す", description: "上限が上がる", button: false },
];
const answerUrl = (id: string) =>
  `POST ${BASE}/challenges/C-1/holds/${id}/answer`;
const okAnswer = (h: Hold): Response =>
  new Response(
    JSON.stringify({
      cycle: { started: true, reason: "" },
      hold: h,
      notice: operationNotice(
        "「課題」の問いに「そのまま使う」で答えました。",
        "答えを踏まえて、続きを進めます。",
      ),
    }),
    { status: 200 },
  );

it("AC-95・AC-98 #1182: 待っている問いに、ボタンで選べる選択肢の数だけボタンが出て、選べないものは案内が出る", async () => {
  const h = hold({ hold_id: "H-50", options: opts2, check: "k1" });
  const { root } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  const waiting = within(root).getByTestId("task-waiting");
  expect(within(waiting).getAllByTestId("hold-option-button")).toHaveLength(2);
  const item = waiting.querySelector('[data-option="add"]') as HTMLElement;
  expect(within(item).queryByRole("button")).toBeNull();
  expect(item.textContent).toContain("足す");
  expect(item.textContent).toContain("上限が上がる");
  expect(item.textContent).toContain("対話で伝えてください");
});

it("AC-99 #1182: 選択肢を持たない問いには、ボタンが出ず、「対話の欄で伝える」が出る", async () => {
  const { root } = await open(
    show({
      holds: [hold({ hold_id: "H-51" })],
      nodes: [N("T-2", { phase: "waiting" })],
    }),
  );
  const waiting = within(root).getByTestId("task-waiting");
  expect(within(waiting).queryByTestId("hold-option-button")).toBeNull();
  expect(within(waiting).getByTestId("answer-in-chat")).toBeTruthy();
  noCommand(root);
});

it("AC-100・AC-101 #1182: ボタンを押すと確かめが出て、確かめる前には送らず、確かめた後に保留の ID・選択肢・照合の値を送る", async () => {
  const h = hold({ hold_id: "H-52", options: opts2, check: "k52" });
  const { root, requests } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
    { extra: { [answerUrl("H-52")]: () => okAnswer(h) } },
  );
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[1] as HTMLElement,
  );
  const confirm = within(root).getByTestId("hold-confirm");
  expect(confirm.textContent).toContain("そのまま使う");
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(0);
  fireEvent.click(within(confirm).getByTestId("hold-confirm-send"));
  await waitFor(() =>
    expect(requests.filter((r) => r.method === "POST")).toHaveLength(1),
  );
  const post = requests.find((r) => r.method === "POST");
  expect(post?.url).toBe(`${BASE}/challenges/C-1/holds/H-52/answer`);
  expect(JSON.parse(post?.body ?? "{}")).toEqual({
    option: "no",
    check: "k52",
  });
  // 結果は右下の知らせに出る（タスクの詳細の中には残さない）
  expect(await screen.findByTestId("operation-text")).toHaveTextContent(
    "「課題」の問いに「そのまま使う」で答えました。答えを踏まえて、続きを進めます。",
  );
});

it("AC-100 #1182: 確かめをやめると、送らない", async () => {
  const h = hold({ hold_id: "H-53", options: opts2, check: "k" });
  const { root, requests } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-cancel"));
  expect(within(root).queryByTestId("hold-confirm")).toBeNull();
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(0);
});

it("AC-102 #1182: 確かめて送った直後から、応答が返るまで、選択肢のボタンは押せない", async () => {
  const h = hold({ hold_id: "H-54", options: opts2, check: "k" });
  const { root, requests } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
    { extra: { [answerUrl("H-54")]: () => okAnswer(h) } },
  );
  const first = () =>
    within(root).getAllByTestId("hold-option-button")[0] as HTMLButtonElement;
  fireEvent.click(first());
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  // 押した直後（応答が処理される前）に、すでに押せない
  expect(first().disabled).toBe(true);
  await waitFor(() => expect(first().disabled).toBe(false));
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
});

it("AC-103 #1182: 409 で断られたら、問いが変わった旨を出し、問いを読み直す", async () => {
  const h = hold({ hold_id: "H-55", options: opts2, check: "old" });
  const { root, requests } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
    {
      extra: {
        [answerUrl("H-55")]: () =>
          new Response(
            JSON.stringify({
              error: { code: "conflict", message: "変わった" },
            }),
            { status: 409 },
          ),
      },
    },
  );
  const gets = () =>
    requests.filter(
      (r) => r.method === "GET" && r.url === `${BASE}/challenges/C-1`,
    ).length;
  const before = gets();
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  expect(
    (await within(root).findByTestId("hold-changed")).textContent,
  ).toContain("問いか選択肢が変わっていました");
  await waitFor(() => expect(gets()).toBeGreaterThan(before));
});

it("AC-147・AC-148 #1182: スーパーバイザーが上げた問いには、調べたことと推奨が出る。関わっていない問いには出ない", async () => {
  const sv = hold({
    hold_id: "H-56",
    question: "SV の問い",
    supervisor_findings: "ログを調べた",
    supervisor_recommendation: "作り直す",
    options: opts2,
    check: "k",
  });
  const plain = hold({
    hold_id: "H-57",
    question: "ふつうの問い",
    task_id: "T-2",
  });
  const { root } = await open(
    show({ holds: [sv, plain], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  const notes = within(root).getAllByTestId("hold-supervisor");
  expect(notes).toHaveLength(1);
  expect(notes[0]?.textContent).toContain("スーパーバイザーが調べたこと");
  expect(notes[0]?.textContent).toContain("ログを調べた");
  expect(notes[0]?.textContent).toContain("推奨");
});

it("AC-d9617c78: すべての選択肢をボタンで選べる問いには「対話の欄で伝える」が出ず、1 つでも選べないものがあれば保留に 1 つ出る", async () => {
  const allButtons = opts2.map((o) => ({ ...o, button: true }));
  const h = hold({ hold_id: "H-70", options: allButtons, check: "k" });
  const { root } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  expect(within(root).queryByLabelText("承認方法の案内")).toBeNull();
  expect(within(root).getAllByTestId("hold-option-button")).toHaveLength(3);
  expect(within(root).queryByTestId("answer-in-chat")).toBeNull();
  cleanup();
  const mixed = hold({ hold_id: "H-72", options: opts2, check: "k" });
  const again = await open(
    show({ holds: [mixed], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  expect(within(again.root).getAllByTestId("answer-in-chat")).toHaveLength(1);
});

it("AC-103 #1182: 409 で断られたら、問いが変わった旨を出し、問いを読み直す", async () => {
  const h = hold({ hold_id: "H-55", options: opts2, check: "old" });
  const { root, requests } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
    {
      extra: {
        [answerUrl("H-55")]: () =>
          new Response(
            JSON.stringify({
              error: { code: "conflict", message: "変わった" },
            }),
            { status: 409 },
          ),
      },
    },
  );
  const gets = () =>
    requests.filter(
      (r) => r.method === "GET" && r.url === `${BASE}/challenges/C-1`,
    ).length;
  const before = gets();
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  expect(
    (await within(root).findByTestId("hold-changed")).textContent,
  ).toContain("問いか選択肢が変わっていました");
  await waitFor(() => expect(gets()).toBeGreaterThan(before));
});

it("AC-147・AC-148 #1182: スーパーバイザーが上げた問いには、調べたことと推奨が出る。関わっていない問いには出ない", async () => {
  const sv = hold({
    hold_id: "H-56",
    question: "SV の問い",
    supervisor_findings: "ログを調べた",
    supervisor_recommendation: "作り直す",
    options: opts2,
    check: "k",
  });
  const plain = hold({
    hold_id: "H-57",
    question: "ふつうの問い",
    task_id: "T-2",
  });
  const { root } = await open(
    show({ holds: [sv, plain], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  const notes = within(root).getAllByTestId("hold-supervisor");
  expect(notes).toHaveLength(1);
  expect(notes[0]?.textContent).toContain("スーパーバイザーが調べたこと");
  expect(notes[0]?.textContent).toContain("ログを調べた");
  expect(notes[0]?.textContent).toContain("推奨");
});

it("AC-95 #1182: すべての問いがボタンで答えられるとき、ターミナルの回答の案内は出ない", async () => {
  const h = hold({ hold_id: "H-70", options: opts2, check: "k" });
  const { root } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
  );
  expect(within(root).queryByLabelText("承認方法の案内")).toBeNull();
});

it("AC-103 #1182: 409 以外の断りは、その文を出す", async () => {
  const h = hold({ hold_id: "H-71", options: opts2, check: "k" });
  const { root } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
    {
      extra: {
        [answerUrl("H-71")]: () =>
          new Response(
            JSON.stringify({
              error: { code: "verification_rejected", message: "断られた" },
            }),
            { status: 403 },
          ),
      },
    },
  );
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  expect(
    (await within(root).findByTestId("hold-answer-error")).textContent,
  ).toContain("断られた");
});

// 意思決定の記録・足されたタスクの印（区切り S4d-2 の T8）。
const approval = (p: Partial<Approval> = {}): Approval => ({
  actor: "owner",
  channel: "ui",
  decided_at: "2026-11-01T01:00:00Z",
  decision: "approved",
  id: "AP-1",
  kind: "plan",
  merge_in_verified_head: null,
  operation_id: null,
  reason: null,
  rejected_fields: null,
  relay_quote: null,
  relay_session: null,
  superseded_at: null,
  superseded_by: null,
  superseded_reason: null,
  target_version: 3,
  verification: "none",
  ...p,
});

const sv = (p: Partial<SupervisorAction> = {}): SupervisorAction => ({
  basis: [],
  challenge_id: "C-1",
  conditions: [],
  created_at: "2026-11-01T03:00:00Z",
  cycle_id: "Y-1",
  findings: "ログを調べた",
  hand: "retry",
  hold_id: null,
  id: 1,
  note: "",
  plan_version: null,
  questions: [],
  recommendation: "",
  reject_reason: null,
  result: "executed",
  run_id: null,
  stop_kind: "",
  task_id: "T-2",
  ...p,
});

const withExtra = (
  o: Over,
  e: Partial<ShowCardResponse>,
): ShowCardResponse => ({
  ...show(o),
  ...e,
});
const decisionRows = (root: HTMLElement) =>
  within(root).queryAllByTestId("decision-row");

it("AC-149 #1185: 意思決定の記録に、計画の承認の行が、承認した人（経路の言葉つき）と時刻つきで出る", async () => {
  const { root } = await open(withExtra({}, { approvals: [approval()] }));
  const rows = decisionRows(root);
  expect(rows).toHaveLength(1);
  expect(
    within(rows[0] as HTMLElement).getByTestId("decision-who").textContent,
  ).toBe("あなた（画面）");
  expect(rows[0]?.textContent).toContain("計画を承認した");
  expect(rows[0]?.querySelector("time")?.getAttribute("datetime")).toBe(
    "2026-11-01T01:00:00Z",
  );
});

it("#1206: 計画を作り直して承認し直した課題では、計画の承認の行が、承認のたびに 1 行ずつ古い順に出る", async () => {
  const { root } = await open(
    withExtra(
      {},
      {
        approvals: [
          approval({ id: "AP-2", decided_at: "2026-11-01T03:00:00Z" }),
          approval({ id: "AP-1", decided_at: "2026-11-01T01:00:00Z" }),
        ],
      },
    ),
  );
  const rows = decisionRows(root);
  expect(rows).toHaveLength(2);
  expect(
    rows.map((r) => r.querySelector("time")?.getAttribute("datetime")),
  ).toEqual(["2026-11-01T01:00:00Z", "2026-11-01T03:00:00Z"]);
  for (const r of rows) expect(r.textContent).toContain("計画を承認した");
});

it("AC-149 #1185: 取り替えられた承認・差し戻しは出ない", async () => {
  const { root } = await open(
    withExtra(
      {},
      {
        approvals: [
          approval({ id: "AP-1", superseded_at: "2026-11-01T02:00:00Z" }),
          approval({ id: "AP-2", decision: "rejected" }),
        ],
      },
    ),
  );
  expect(within(root).queryByTestId("task-decisions")).toBeNull();
});

it("AC-150 #1185: 回答の行が、答えた人と、選んだ選択肢か答えの文つきで出る", async () => {
  const byOption = hold({
    hold_id: "H-80",
    options: opts2,
    answer: "yes",
    answer_option: "yes",
    answered_at: "2026-11-01T02:00:00Z",
    answered_channel: "ui",
  });
  const byText = hold({
    hold_id: "H-81",
    answer: "自由な答え",
    answered_at: "2026-11-01T02:30:00Z",
    answered_channel: "cli",
    answered_verification: "tty_confirm",
  });
  const { root } = await open(withExtra({}, { holds: [byOption, byText] }));
  const rows = decisionRows(root);
  expect(rows).toHaveLength(2);
  expect(rows[0]?.textContent).toContain("作り直す");
  expect(rows[0]?.textContent).toContain("あなた（画面のボタン）");
  expect(rows[1]?.textContent).toContain("自由な答え");
  expect(rows[1]?.textContent).toContain("あなた（ターミナル）");
});

it("AC-151 #1185: スーパーバイザーの手の行が、手の種類・調べたこと・結果つきで出る", async () => {
  const { root } = await open(
    withExtra({}, { supervisor_actions: [sv({ note: "急ぎ" })] }),
  );
  const row = decisionRows(root)[0] as HTMLElement;
  expect(within(row).getByTestId("decision-who").textContent).toBe(
    "スーパーバイザー",
  );
  expect(row.textContent).toContain("もう一度実行する");
  expect(row.textContent).toContain("ログを調べた");
  expect(row.textContent).toContain("急ぎ");
  expect(row.textContent).toContain("成った");
});

it("AC-152 #1185: 断られた手の行に、断られた理由が出る", async () => {
  const { root } = await open(
    withExtra(
      {},
      {
        supervisor_actions: [
          sv({ result: "rejected", reject_reason: "owner_answered" }),
        ],
      },
    ),
  );
  const row = decisionRows(root)[0] as HTMLElement;
  expect(row.textContent).toContain("断られた");
  expect(row.textContent).toContain("あなたが先に回答していた");
});

it("AC-153 #1185: 完了の検証の行が、結果と理由つきで出る", async () => {
  const t = T("T-2", {
    verification: {
      at: "2026-11-01T04:00:00Z",
      reason: "試験が通った",
      verdict: "met",
    },
  });
  const { root } = await open(show({ tasks: [t] }));
  const row = decisionRows(root)[0] as HTMLElement;
  expect(row.textContent).toContain("満たした");
  expect(within(row).getByTestId("decision-reason").textContent).toContain(
    "試験が通った",
  );
  expect(within(row).getByTestId("decision-who").textContent).toContain(
    "完了を検証する判断点",
  );
});

it("AC-154 #1185: 意思決定の記録の行は、古い順に並ぶ", async () => {
  const t = T("T-2", {
    verification: { at: "2026-11-01T04:00:00Z", reason: "ok", verdict: "met" },
  });
  const { root } = await open(
    withExtra(
      { tasks: [t] },
      {
        // 配列の並びは新しい順に入れても、画面は古い順
        supervisor_actions: [sv({ created_at: "2026-11-01T03:00:00Z" })],
        approvals: [approval({ decided_at: "2026-11-01T01:00:00Z" })],
        holds: [
          hold({
            hold_id: "H-82",
            answer: "答え",
            answered_at: "2026-11-01T02:00:00Z",
            answered_channel: "ui",
          }),
        ],
      },
    ),
  );
  const whats = decisionRows(root).map(
    (r) => within(r).getByTestId("decision-what").textContent ?? "",
  );
  expect(whats[0]).toContain("計画を承認した");
  expect(whats[1]).toContain("問いに答えた");
  expect(whats[2]).toContain("もう一度実行する");
  expect(whats[3]).toContain("完了条件を確かめた");
});

it("AC-155 #1185: ほかのタスクの回答と、ほかのタスクへのスーパーバイザーの手は出ない", async () => {
  const { root } = await open(
    withExtra(
      { tasks: [T("T-2"), T("T-3")], nodes: [N("T-2"), N("T-3")] },
      {
        holds: [
          hold({
            hold_id: "H-83",
            task_id: "T-3",
            answer: "他の答え",
            answered_channel: "ui",
          }),
        ],
        supervisor_actions: [sv({ task_id: "T-3", findings: "他の調査" })],
      },
    ),
  );
  expect(within(root).queryByTestId("task-decisions")).toBeNull();
});

it("AC-156 #1185: 同じ課題の 2 つのタスクの詳細の、どちらにも計画の承認の行が出る", async () => {
  const detail = withExtra(
    { tasks: [T("T-2"), T("T-3")], nodes: [N("T-2"), N("T-3")] },
    { approvals: [approval()] },
  );
  const a = await open(detail);
  expect(decisionRows(a.root)[0]?.textContent).toContain("計画を承認した");
  cleanup();
  const b = await open(detail, { hash: "#/a/alpha/challenges/C-1/tasks/T-3" });
  expect(decisionRows(b.root)[0]?.textContent).toContain("計画を承認した");
});

it("AC-157 #1185: 足されたタスクの意思決定の記録に、足された経緯の行が出る", async () => {
  const t = T("T-2", {
    added: {
      added_at: "2026-11-01T05:00:00Z",
      origin: "expand",
      origin_task_id: "T-1",
    },
  });
  const { root } = await open(
    show({ tasks: [t, T("T-1")], nodes: [N("T-2"), N("T-1")] }),
  );
  expect(decisionRows(root)[0]?.textContent).toContain("後から足されたタスク");
});

it("AC-158 #1185: 出す出来事が無いタスクでは、意思決定の記録の節は出ない", async () => {
  const { root } = await open(show());
  expect(within(root).queryByTestId("task-decisions")).toBeNull();
});

const addedTask = (p: Partial<NonNullable<Task["added"]>> = {}) =>
  T("T-2", {
    added: {
      added_at: "2026-11-01T05:00:00Z",
      origin: "expand",
      origin_task_id: "T-1",
      ...p,
    },
  });

it("AC-159 #1185: 足されたタスクの詳細に、「後から足したタスク」の印と、足した時刻・出どころが出る", async () => {
  const { root } = await open(
    show({ tasks: [addedTask(), T("T-1")], nodes: [N("T-2"), N("T-1")] }),
  );
  const mark = within(root).getByTestId("task-added");
  expect(within(mark).getByTestId("task-added-mark").textContent).toBe(
    "後から足したタスク",
  );
  expect(
    within(mark).getByTestId("task-added-at").getAttribute("datetime"),
  ).toBe("2026-11-01T05:00:00Z");
  expect(within(mark).getByTestId("task-added-origin").textContent).toContain(
    "完了の検証",
  );
});

it("#1669: 出どころがフォローアップの過去の足されたタスクは、出どころの語だけを出し、リンクは出さない", async () => {
  const t = addedTask({ origin: "followup", origin_task_id: null });
  const { root } = await open(show({ tasks: [t], nodes: [N("T-2")] }));
  expect(within(root).getByTestId("task-added-origin").textContent).toContain(
    "フォローアップ",
  );
  expect(within(root).queryByTestId("task-added-origin-link")).toBeNull();
});

it("AC-161 #1185: 出どころがタスクの、足されたタスクでは、そのタスクの詳細へのリンクが出る", async () => {
  const { root } = await open(
    show({ tasks: [addedTask(), T("T-1")], nodes: [N("T-2"), N("T-1")] }),
  );
  const link = within(root).getByTestId("task-added-origin-link");
  expect(link.getAttribute("href")).toBe("#/a/alpha/challenges/C-1/tasks/T-1");
});

it("AC-162 #1185: 足されていないタスクの詳細に、「後から足したタスク」の印は出ない", async () => {
  const { root } = await open(show());
  expect(within(root).queryByTestId("task-added")).toBeNull();
});

it("#1185: 最後の開いている保留が 409 の後の読み直しで消えても、問いが変わった旨は残る", async () => {
  const h = hold({ hold_id: "H-90", options: opts2, check: "old" });
  const waiting = show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] });
  const closed = show({
    holds: [{ ...h, answer: "他で答えた", closed_at: "2026-11-01T06:00:00Z" }],
    nodes: [N("T-2", { phase: "running" })],
  });
  let refused = false;
  const { root } = await open(waiting, {
    extra: {
      [answerUrl("H-90")]: () => {
        refused = true;
        return new Response(
          JSON.stringify({ error: { code: "conflict", message: "変わった" } }),
          { status: 409 },
        );
      },
      // 断られた後の読み直しからは、保留が消えた詳細を返す
      [`${BASE}/challenges/C-1`]: () =>
        new Response(JSON.stringify(refused ? closed : waiting)),
    },
  });
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  await waitFor(() =>
    expect(within(root).queryByTestId("task-waiting")).toBeNull(),
  );
  expect(within(root).getByTestId("hold-changed").textContent).toContain(
    "問いか選択肢が変わっていました",
  );
});

// ---- 委譲先の実行のステップの一覧（#1229。AC-146〜173 のうち画面の分）----
type StepRow = NonNullable<Task["delegate"]>["steps"][number];
const S = (p: Partial<StepRow> = {}): StepRow => ({
  ai: true,
  attempt: 1,
  cost_unknown: false,
  cost_usd: 1,
  effort: null,
  ended_at: "2026-01-01T00:00:10Z",
  findings_count: null,
  kind: "llm",
  model: null,
  models_used: [],
  outcome: "pass",
  started_at: "2026-01-01T00:00:00Z",
  state: "finished",
  step: "implement",
  ...p,
});
const live: Task["activity"] = {
  confirmed_at: "2026-01-01T00:02:50Z",
  cycle_running: true,
  kind: "machine_processing",
};
const openSteps = async (
  steps: StepRow[],
  flow: string | null = null,
  activity: Task["activity"] = live,
) => {
  const { root } = await open(
    show({ tasks: [T("T-2", { activity, delegate: D({ steps, flow }) })] }),
  );
  return within(within(root).getByTestId("task-delegate"));
};
const rowsOf = (sec: {
  queryAllByTestId: (id: string) => HTMLElement[];
}) =>
  sec
    .queryAllByTestId("delegate-step")
    .map((r) => Array.from(r.querySelectorAll("td")).map((c) => c.textContent));

it("AC-152 AC-153 AC-154 AC-155 AC-156 #1229: 一覧は select・gate を除き、API の並びで出す。0 件なら見出しも表も出さない", async () => {
  const sec = await openSteps([
    S({ step: "resolve", ai: false, kind: "select" }),
    S({ step: "analyze" }),
    S({ step: "quality", ai: false, kind: "gate" }),
    S({ step: "commit", ai: false, kind: "command" }),
  ]);
  expect(sec.getByText("ステップの進み")).toBeTruthy();
  expect(rowsOf(sec).map((r) => r[0])).toEqual([
    "分析 analyze",
    "コミット commit",
  ]);
  cleanup();
  const none = await openSteps([]);
  expect(none.queryByText("ステップの進み")).toBeNull();
  expect(none.queryByRole("table")).toBeNull();
  cleanup();
  const onlyHidden = await openSteps([
    S({ ai: false, kind: "select" }),
    S({ ai: false, kind: "gate" }),
  ]);
  expect(onlyHidden.queryByText("ステップの進み")).toBeNull();
  expect(onlyHidden.queryByRole("table")).toBeNull();
});

it("AC-157 AC-158 AC-159 AC-160 #1229: 名前は表にあれば「日本語名 識別子」、無ければ識別子だけ。2 回目以降は（N 回目）", async () => {
  const sec = await openSteps([
    S({ step: "implement" }),
    S({ step: "fix" }),
    S({ step: "implement", attempt: 2 }),
    S({ step: "implement", attempt: 3 }),
    S({ step: "mystery" }),
  ]);
  expect(rowsOf(sec).map((r) => r[0])).toEqual([
    "実装 implement",
    "修正 fix",
    "実装 implement（2 回目）",
    "実装 implement（3 回目）",
    "mystery",
  ]);
});

it("AC-157 #1229・フローのカスタマイズ S1: 既知の全ステップが「日本語名 識別子」で出る", async () => {
  const want = [
    "入力の確かめ resolve",
    "統合ブランチの用意 integration",
    "分析 analyze",
    "作業ツリーの用意 workspace",
    "実装 implement",
    "修正 fix",
    "コミット commit",
    "取り込み sync",
    "コンフリクトの解消 sync-resolve",
    "E2E テスト e2e",
    "品質検査 quality",
    "PR を開く open",
    "統合ブランチの片付け retire",
    "PR作成 publish",
    "CI ci",
    "CI を待つかの判定 ci-decide",
    "Linux の CI に渡す先頭の取得 ci-head",
    "指摘対応 respond",
    "PR のマージ land",
    "PR のマージ前の取り込み land-sync",
    "PR のマージ前のコンフリクトの解消 land-sync-resolve",
    "取り込みの push land-push",
    "取り込みの後の CI の起動 land-ci",
    "品質の根拠の確かめ head-check",
    "Linux の CI 待ち linux-ci",
    "Linux の CI が落ちた待ち linux-ci-failed",
    "Linux の CI を通るかの振り分け ci-route",
    "取り込みだけかの判定 merge-only",
    "マージ前の確かめ merge-review",
    "マージ merge",
    "PR のマージ前の取り込み merge-sync",
    "PR のマージ前のコンフリクトの解消 merge-sync-resolve",
    "取り込みの push merge-push",
    "片付け cleanup",
    "成果物の受け取り adopt",
    "PR の説明 describe",
    "push push",
    "作業ブランチ名の決定 branch",
    "セルフレビュー self-review",
    "レビュー指摘の懐疑確認 verify-review",
    "別系統レビュー peer-review",
    "セルフレビューの修正 self-review-fix",
    "レビュー review",
    "人の判断待ち review-human",
    "続ける待ち review-continue",
    "CI ci-pending",
    "品質ゲートの失敗の判断待ち quality-failed",
    "品質ゲートの回し直しの判断待ち quality-stalled",
    "実装の時間切れの判断待ち implement-stalled",
    "セルフレビューの修正の時間切れの判断待ち self-review-fix-stalled",
    "指摘対応の時間切れの判断待ち respond-stalled",
    "main マージ待ち human-merge",
    "統合先の振り分け integration-route",
    "E2E の振り分け e2e-route",
    "マージ先の振り分け merge-route",
    "設計の判断待ち design-deviation",
  ];
  const sec = await openSteps(
    want.map((w) => S({ step: w.slice(w.lastIndexOf(" ") + 1) })),
  );
  expect(rowsOf(sec).map((r) => r[0])).toEqual(want);
  expect(Object.keys(STEP_LABELS).length).toBe(want.length);
});

it("AC-158 #1229: Object の継承キー（constructor）は表にある識別子として扱わず、識別子だけを出す", async () => {
  const sec = await openSteps([
    S({ step: "constructor" }),
    S({ step: "constructor" }),
  ]);
  expect(rowsOf(sec).map((r) => r[0])).toEqual([
    "constructor",
    "constructor（2 回目）",
  ]);
});

it("AC-161 AC-162 AC-163 AC-164 #1229: 結果は finished なら outcome、running・interrupted・cancelled は語", async () => {
  const sec = await openSteps([
    S({ outcome: "fail" }),
    S({ state: "running", outcome: null, ended_at: null }),
    S({ state: "interrupted", outcome: null }),
    S({ state: "cancelled", outcome: null }),
  ]);
  expect(rowsOf(sec).map((r) => r[1])).toEqual([
    "fail",
    "AI 稼働中…",
    "中断",
    "取り消し",
  ]);
});

it("AC-165 #1229: 終わった行の時間は 59 秒・60 秒・119 秒で「59 秒」「1 分」「1 分」", async () => {
  const sec = await openSteps([
    S({ ended_at: "2026-01-01T00:00:59Z" }),
    S({ ended_at: "2026-01-01T00:01:00Z" }),
    S({ ended_at: "2026-01-01T00:01:59Z" }),
  ]);
  expect(rowsOf(sec).map((r) => r[2])).toEqual(["59 秒", "1 分", "1 分"]);
});

it("AC-166 #1229: 実行中の行の時間は始まりからの経過に「経過」を添える", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-01-01T00:03:00Z"));
  try {
    const sec = await openSteps([
      S({ state: "running", outcome: null, ended_at: null }),
    ]);
    expect(rowsOf(sec)[0]?.[2]).toBe("3 分経過");
  } finally {
    vi.useRealTimers();
  }
});

it("AC-167 AC-168 AC-169 #1229: 費用は小数 2 桁の USD、null は「—」、cost_unknown は（実費未確定）", async () => {
  const sec = await openSteps([
    S({ cost_usd: 1.9429 }),
    S({ cost_usd: null }),
    S({ cost_usd: 2, cost_unknown: true }),
  ]);
  expect(rowsOf(sec).map((r) => r[3])).toEqual([
    "1.94 USD",
    "—",
    "2 USD（実費未確定）",
  ]);
});

it("#1416: レビューのステップの行は、結果に指摘の数を添える（0 件も出す。指摘の数の無い行と実行中の行は添えない）", async () => {
  const sec = await openSteps([
    S({ step: "self-review", outcome: "findings", findings_count: 2 }),
    S({ step: "self-review-fix" }),
    S({ step: "self-review", outcome: "clean", findings_count: 0 }),
    S({
      step: "self-review",
      state: "running",
      outcome: null,
      ended_at: null,
      findings_count: null,
    }),
  ]);
  expect(rowsOf(sec).map((r) => r[1])).toEqual([
    "findings（指摘 2 件）",
    "pass",
    "clean（指摘 0 件）",
    "AI 稼働中…",
  ]);
});

it("#1536: Linux の CI のステップの行は、結果の値を日本語の札にする（札の無い値・ほかのステップは値のまま）", async () => {
  const sec = await openSteps([
    S({ step: "linux-ci", outcome: "unverified" }),
    S({ step: "linux-ci", outcome: "passed" }),
    S({ step: "linux-ci", outcome: "skipped_no_ci" }),
    S({ step: "linux-ci", outcome: "something_new" }),
    S({ step: "quality", outcome: "passed" }),
  ]);
  expect(rowsOf(sec).map((r) => r[1])).toEqual([
    "Linux 未確認",
    "Linux の CI は成功",
    "Linux 未確認（起動できる CI なし）",
    "something_new",
    "passed",
  ]);
});

it("AC-170 AC-171 #1229: モデルは「、」でつなぎ、空なら「—」", async () => {
  const sec = await openSteps([
    S({ models_used: ["opus", "sonnet"] }),
    S({ models_used: [] }),
  ]);
  expect(rowsOf(sec).map((r) => r[4])).toEqual(["opus、sonnet", "—"]);
});

it("AC-172 #1229: 合計は cost_usd が数の行の額の合計（null は足さない）", async () => {
  const sec = await openSteps([
    S({ cost_usd: 1.5 }),
    S({ cost_usd: null }),
    S({ cost_usd: 0.25 }),
  ]);
  expect(sec.getByTestId("delegate-steps-total").textContent).toBe(
    "合計 1.75 USD",
  );
});

it("AC-173 #1229: flow が null でなければフローの名前を出し、null なら出さない", async () => {
  const sec = await openSteps([S()], "ticket");
  expect(sec.getByTestId("delegate-flow").textContent).toBe(
    "標準の実装（ticket）",
  );
  cleanup();
  const other = await openSteps([S()], "custom");
  expect(other.getByTestId("delegate-flow").textContent).toBe("custom");
  cleanup();
  const none = await openSteps([S()], null);
  expect(none.queryByTestId("delegate-flow")).toBeNull();
});

// ---- フロー・理由・effort・branch の名前（#1263。AC-143〜155 の画面の分）----
const openTask = async (p: Partial<Task>) => {
  const { root } = await open(show({ tasks: [T("T-2", p)] }));
  return within(root);
};

it("AC-147 #1263: planned_flow が ticket のタスクに「フロー: 標準の実装（ticket）」が出る", async () => {
  const v = await openTask({ planned_flow: "ticket" });
  expect(v.getByTestId("task-planned-flow").textContent).toBe(
    "フロー標準の実装（ticket）",
  );
});

it("AC-148 #1263: flow_reason があるタスクに「フローを選んだ理由」と理由が出る", async () => {
  const v = await openTask({
    planned_flow: "ticket-light",
    flow_reason: "小さな修正のため",
  });
  const sec = within(v.getByTestId("task-flow-reason"));
  expect(sec.getByRole("heading", { name: "フローを選んだ理由" })).toBeTruthy();
  expect(sec.getByText("小さな修正のため")).toHaveClass(
    "card-detail-multiline",
  );
  expect(v.getByTestId("task-planned-flow").textContent).toContain(
    "簡略な実装（ticket-light）",
  );
});

it("AC-149 #1263: planned_flow があり flow_reason が null なら、フローの行だけを出す", async () => {
  const v = await openTask({ planned_flow: "ticket", flow_reason: null });
  expect(v.getByTestId("task-planned-flow")).toBeTruthy();
  expect(v.queryByTestId("task-flow-reason")).toBeNull();
  expect(v.queryByText("フローを選んだ理由")).toBeNull();
});

it("AC-150 #1263: planned_flow が null なら、フローと理由の行を出さない", async () => {
  const v = await openTask({ planned_flow: null, flow_reason: null });
  expect(v.queryByTestId("task-planned-flow")).toBeNull();
  expect(v.queryByTestId("task-flow-reason")).toBeNull();
});

it("AC-151 #1263: 表に無いフローの識別子は、識別子だけを出す", async () => {
  const v = await openTask({ planned_flow: "custom-flow" });
  expect(v.getByTestId("task-planned-flow").textContent).toBe(
    "フローcustom-flow",
  );
});

it("AC-152 AC-153 AC-154 #1263: モデルの欄は effort が null でなければ（effort: 値）を添える。models_used が空なら「—（effort: medium）」", async () => {
  const sec = await openSteps([
    S({ models_used: ["opus"], effort: "medium" }),
    S({ models_used: ["opus"], effort: null }),
    S({ models_used: [], effort: "medium" }),
    S({ models_used: [], effort: null }),
  ]);
  expect(rowsOf(sec).map((r) => r[4])).toEqual([
    "opus（effort: medium）",
    "opus",
    "—（effort: medium）",
    "—",
  ]);
});

it("AC-155 #1263: 識別子 branch の行は「作業ブランチ名の決定 branch」で出る", async () => {
  const sec = await openSteps([
    S({ step: "branch", ai: false, kind: "command" }),
  ]);
  expect(rowsOf(sec).map((r) => r[0])).toEqual(["作業ブランチ名の決定 branch"]);
});

it("フローのカスタマイズ S1: 委譲先の実行に、動いた定義の出どころとハッシュの先頭を出し、記録が無ければ出さない", async () => {
  const sum =
    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
  const ws = await open(
    show({
      tasks: [
        T("T-2", {
          delegate: D({
            definition: {
              source: "workspace",
              sha256: sum,
              sha256_prefix: "0123456789ab",
            },
          }),
        }),
      ],
    }),
  );
  expect(
    within(within(ws.root).getByTestId("task-delegate")).getByTestId(
      "delegate-definition",
    ).textContent,
  ).toBe("置いた定義（ハッシュ 0123456789ab）");
  cleanup();
  const builtin = await open(
    show({
      tasks: [
        T("T-2", {
          delegate: D({
            definition: {
              source: "builtin",
              sha256: sum,
              sha256_prefix: "0123456789ab",
            },
          }),
        }),
      ],
    }),
  );
  expect(
    within(within(builtin.root).getByTestId("task-delegate")).getByTestId(
      "delegate-definition",
    ).textContent,
  ).toBe("システム（ハッシュ 0123456789ab）");
  cleanup();
  const none = await open(show({ tasks: [T("T-2", { delegate: D() })] }));
  expect(
    within(within(none.root).getByTestId("task-delegate")).queryByTestId(
      "delegate-definition",
    ),
  ).toBeNull();
});

// いま実際に動いているか（activity）の表示。進捗の区分とは別の軸で、動いている区分だけが「稼働中」「処理中」「経過」を出す。
const runningStep = S({ state: "running", outcome: null, ended_at: null });

it("#1481: 確認が途絶えたタスクは、実行中のステップに「実行中…」と経過時間を出さず、最終確認の時刻を添える", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-01-01T03:00:00Z"));
  try {
    const stale: Task["activity"] = {
      confirmed_at: "2026-01-01T00:01:00Z",
      cycle_running: false,
      kind: "unconfirmed",
    };
    const { root } = await open(
      show({
        tasks: [
          T("T-2", {
            activity: stale,
            delegate: D({
              state: "running",
              steps: [runningStep],
              flow: null,
            }),
          }),
        ],
      }),
    );
    const sec = within(within(root).getByTestId("task-delegate"));
    const row = rowsOf(sec)[0] ?? [];
    expect(row[1]).toBe("確認が途絶えた（最後の確認時点で実行中）");
    expect(row[1]).not.toContain("実行中…");
    expect(row[2]).toBe("—");
    expect(sec.getByTestId("delegate-state")).toHaveTextContent(
      "最後の確認では実行中",
    );
    const badge = within(root).getByTestId("task-activity");
    expect(badge).toHaveTextContent("確認が途絶えた");
    expect(badge.getAttribute("data-activity")).toBe("unconfirmed");
    expect(within(root).getByTestId("task-activity-at").textContent).toMatch(
      /最終確認 \d\d:\d\d/,
    );
  } finally {
    vi.useRealTimers();
  }
});

it("#1481: 再開待ち・人の判断待ちのタスクは、実行中のステップを保留の語で出し、稼働中の表示をしない", async () => {
  for (const [kind, text] of [
    ["awaiting_resume", "保留（再開待ち）"],
    ["awaiting_human", "保留（人の判断待ち）"],
  ] as const) {
    const sec = await openSteps([runningStep], null, {
      confirmed_at: null,
      cycle_running: false,
      kind,
    });
    expect(rowsOf(sec)[0]?.[1]).toBe(text);
    expect(rowsOf(sec)[0]?.[2]).toBe("—");
    cleanup();
  }
});

it("#1481: AI のステップと機械の処理を区別して出し、動いているステップは区分の語で出す", async () => {
  const sec = await openSteps([
    S({ step: "implement", kind: "llm" }),
    S({
      step: "commit",
      ai: false,
      kind: "command",
      state: "running",
      outcome: null,
      ended_at: null,
    }),
  ]);
  expect(rowsOf(sec).map((r) => r[5])).toEqual([
    "AI のステップ・終了済み",
    "機械の処理・処理中",
  ]);
  expect(rowsOf(sec)[1]?.[1]).toBe("機械の処理中…");
});

it("#1481: ステップの種類は core の ai だけで決め、kind からは判定しない", async () => {
  const sec = await openSteps([
    S({ step: "a", ai: false, kind: "llm" }),
    S({
      step: "b",
      ai: true,
      kind: "command",
      state: "running",
      outcome: null,
      ended_at: null,
    }),
  ]);
  expect(rowsOf(sec).map((r) => r[5])).toEqual([
    "機械の処理・終了済み",
    "AI のステップ・処理中",
  ]);
  expect(rowsOf(sec)[1]?.[1]).toBe("AI 稼働中…");
});

it("#1481: 稼働中のタスクの詳細に、稼働の区分と最終確認の時刻が文言で出る", async () => {
  const { root } = await open(show({ tasks: [T("T-2", { activity: live })] }));
  const badge = within(root).getByTestId("task-activity");
  expect(badge).toHaveTextContent("機械の処理中");
  expect(badge.getAttribute("data-activity")).toBe("machine_processing");
  expect(within(root).getByTestId("task-activity-at").textContent).toMatch(
    /最終確認 \d\d:\d\d/,
  );
});

it("#1481: 稼働の導出が無い（着手前・終わったタスク）なら、稼働の表示を出さない", async () => {
  const { root } = await open(show({ tasks: [T("T-2", { activity: null })] }));
  expect(within(root).queryByTestId("task-activity")).toBeNull();
});

// ---- 押した場所の反応（送っています・✓・失敗。docs/features/operation-feedback.md 機能要件 2・3・6）----

const heldAnswer = () => {
  let release: (r: Response) => void = () => {};
  const p = new Promise<Response>((res) => {
    release = res;
  });
  return { respond: (() => p) as never, release };
};

it("タスクの詳細: 答えている間に読み直した内容から問いが消えても、同じ場所に残り、✓ を 2 秒見せた後に読み直した内容へ替わる。ほかの問いには続けて答えられる", async () => {
  const h1 = hold({ hold_id: "H-1", options: opts2, check: "k1" });
  const h2 = hold({ hold_id: "H-2", options: opts2, check: "k2" });
  const g = heldAnswer();
  let answered = false;
  const waiting = show({
    holds: [h1, h2],
    nodes: [N("T-2", { phase: "waiting" })],
  });
  const after = show({
    holds: [
      { ...h1, answer: "そのまま使う", closed_at: "2026-11-01T06:00:00Z" },
      h2,
    ],
    nodes: [N("T-2", { phase: "waiting" })],
  });
  const { root, requests } = await open(waiting, {
    extra: {
      [answerUrl("H-1")]: g.respond,
      [`${BASE}/challenges/C-1`]: () =>
        new Response(JSON.stringify(answered ? after : waiting)),
    },
  });
  const q = (id: string) =>
    root.querySelector(`[data-hold="${id}"]`) as HTMLElement;
  fireEvent.click(
    within(q("H-1")).getAllByTestId("hold-option-button")[1] as HTMLElement,
  );
  const send = within(q("H-1")).getByTestId("hold-confirm-send");
  fireEvent.click(send);
  fireEvent.click(send);
  expect(send).toHaveTextContent("送っています");
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  // ほかの問いには続けて答えられる
  for (const b of within(q("H-2")).getAllByTestId("hold-option-button"))
    expect(b).toBeEnabled();
  answered = true;
  vi.useFakeTimers();
  try {
    await act(async () => {
      g.release(okAnswer(h1));
      await vi.advanceTimersByTimeAsync(0);
    });
    // 読み直し（onChanged）の結果が届いても、答えた問いは ✓ のまま同じ場所に残る
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(within(q("H-1")).getByTestId("decision-accepted")).toHaveTextContent(
      "✓ 「そのまま使う」で答えました",
    );
    expect(within(q("H-2")).queryByTestId("decision-accepted")).toBeNull();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    expect(root.querySelector('[data-hold="H-1"]')).toBeNull();
    expect(q("H-2")).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});

it("課題の題名つきの失敗: 答えた直後に別の画面へ移って送信が失敗すると、「「X」の問いに答えられませんでした。（理由）」が右下に出て、閉じるまで残る", async () => {
  const h = hold({ hold_id: "H-90", options: opts2, check: "k" });
  const g = heldAnswer();
  const { root } = await open(
    show({ holds: [h], nodes: [N("T-2", { phase: "waiting" })] }),
    { extra: { [answerUrl("H-90")]: g.respond } },
  );
  fireEvent.click(
    within(root).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  window.location.hash = "#/a/alpha/other";
  await waitFor(() => expect(screen.queryByTestId("task-detail")).toBeNull());
  await act(async () => {
    g.release(
      new Response(
        JSON.stringify({ error: { code: "internal", message: "壊れた" } }),
        { status: 500 },
      ),
    );
  });
  const t = await screen.findByTestId("operation-text");
  expect(t.textContent).toMatch(
    /^「.+」の問いに答えられませんでした。（壊れた）$/,
  );
});
