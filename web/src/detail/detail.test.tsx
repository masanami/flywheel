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
  Hold,
  Progress,
  ShowCardResponse,
  SupervisorAction,
  Task,
  TaskAddition,
  TreeTask,
} from "../api/types.gen.ts";
import { type MermaidLike, setMermaidLoader } from "../parts/loadMermaid.ts";
import { bodies, show } from "../testing/detailFixture.ts";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
  operationNotice,
} from "../testing/fakes.ts";
import { shortTime } from "../when.ts";

// 課題の詳細の画面（#808）。完了条件の 1 つずつを、名前の AC-<番号> が直接確かめる。
// ブラウザの試験（AC-104・AC-105・AC-431・AC-436）は web/e2e/detail.spec.ts にある。

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.unstubAllGlobals();
  setMermaidLoader();
  for (const m of document.head.querySelectorAll("meta[name=flywheel-csrf]"))
    m.remove();
  cleanup();
  Reflect.deleteProperty(HTMLElement.prototype, "scrollHeight");
  Reflect.deleteProperty(HTMLElement.prototype, "clientHeight");
});

const BASE = "/api/v1/workspaces/alpha";
const XSS = "<script>alert(1)</script>";

const task = (p: Partial<TreeTask> & { key: string }): TreeTask => ({
  activity: null,
  cost_usd: 0,
  depends_on: [],
  id: null,
  phase: "next",
  progress: null,
  status: null,
  title: p.key,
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
  task_id: null,
  ...p,
});

async function open(
  detail: ShowCardResponse,
  opts: { hash?: string; extra?: Record<string, unknown> } = {},
) {
  window.location.hash = opts.hash ?? "#/a/alpha/challenges/C-1";
  const ctx = installFakes(bodies(detail, opts.extra));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const root = await screen.findByTestId("challenge-detail");
  return { root, ...ctx };
}

const q = (root: HTMLElement) => within(root);

// 保留の所（hold-question は、その中の保留の問いの文の要素）
const holdPlaces = (root: HTMLElement) =>
  q(root)
    .getAllByTestId("hold-question")
    .map((e) => e.closest(".detail-question") as HTMLElement);

it("#1777: 課題の詳細の画面では、上の帯のどの画面にも選んでいる印が付かない（戻り先は頭のパンくず）", async () => {
  await open(show());
  const nav = screen.getByRole("navigation", { name: "画面" });
  for (const name of ["あなた待ち", "仕事の状態", "目標と優先度", "設定"]) {
    expect(
      within(nav).getByRole("link", { name }).getAttribute("aria-current"),
    ).toBeNull();
  }
});

it("#1777: 頭はパンくず・題名・判断の箱の順。人の番は橙の箱で、パンくずは「あなた待ち ／ 課題 C-1 #<Issue の番号>」、箱に区分・影響・使った額が入る", async () => {
  const { root } = await open(
    show({
      actions: ["approve_plan"],
      tree: { issue_number: 1491, cost_usd: 62, budget_usd: 180 },
    }),
    {
      extra: {
        "/api/v1/needs-human": {
          unreadable_workspaces: [],
          workspaces: [
            {
              name: "alpha",
              needs_human: {
                ...emptyStatus.needs_human,
                challenges: [
                  {
                    id: "C-1",
                    title: "t",
                    status: "awaiting_plan_approval",
                    impact: { budget_limit_usd: 180 },
                  },
                ],
              },
            },
          ],
        },
      },
    },
  );
  const crumb = q(root).getByTestId("detail-crumb");
  expect(crumb).toHaveTextContent("あなた待ち ／ 課題 C-1 #1491");
  expect(
    within(crumb).getByRole("link", { name: "あなた待ち" }),
  ).toHaveAttribute("href", "#/a/alpha/waiting");
  const judge = q(root).getByTestId("detail-judgment");
  expect(judge).toHaveAttribute("data-turn", "human");
  expect(judge).toHaveAccessibleName("あなたの判断");
  const order = [crumb, q(root).getByTestId("detail-title"), judge];
  for (let i = 1; i < order.length; i++)
    expect(
      (order[i - 1] as Node).compareDocumentPosition(order[i] as Node),
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  // 計画の承認待ちでは、あなたを待っているものだけが判断の箱の中にあり、
  // 状態・種類・影響の札は題名の下へ、使った額は費用の上限の節へ移る。
  expect(judge).toContainElement(q(root).getByTestId("detail-waiting"));
  for (const id of ["detail-status", "detail-used", "impact"])
    expect(within(judge).queryByTestId(id)).toBeNull();
  const tags = q(root).getByTestId("detail-plan-tags");
  expect(tags).toContainElement(q(root).getByTestId("detail-status"));
  expect(await within(tags).findByTestId("impact")).toHaveTextContent(
    "費用 180 USD まで",
  );
  expect(
    (q(root).getByTestId("detail-title") as Node).compareDocumentPosition(tags),
  ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect((tags as Node).compareDocumentPosition(judge)).toBe(
    Node.DOCUMENT_POSITION_FOLLOWING,
  );
  expect(within(tags).getByText("計画の承認")).toHaveAttribute(
    "data-fill",
    "true",
  );
  expect(q(root).getByTestId("cost-used")).toHaveTextContent(
    /使った額\s*62 USD/,
  );
});

it("#1777: AI が進めている課題は紫の箱で、パンくずは「仕事の状態 ／ 課題 <課題の番号>」（Issue の番号が無い）", async () => {
  const { root } = await open(show({ actions: [] }));
  const judge = q(root).getByTestId("detail-judgment");
  expect(judge).toHaveAttribute("data-turn", "ai");
  expect(judge).toHaveAccessibleName("いまの状態");
  const crumb = q(root).getByTestId("detail-crumb");
  expect(crumb).toHaveTextContent("仕事の状態 ／ 課題 C-1");
  expect(within(crumb).queryByTestId("issue-number")).toBeNull();
  expect(within(judge).queryByTestId("impact")).toBeNull();
});

it("パンくずの #<Issue の番号> は取り込み元の URL を別のタブで開くリンクになる", async () => {
  const { root } = await open(
    show({ tree: { issue_number: 1491 }, source_binding: binding() }),
  );
  const crumb = q(root).getByTestId("detail-crumb");
  expect(crumb).toHaveTextContent("課題 C-1 #1491");
  const link = within(crumb).getByRole("link", { name: "#1491" });
  expect(link).toHaveAttribute("href", "https://example.com/issues/1");
  expect(link).toHaveAttribute("target", "_blank");
  expect(link).toHaveAttribute("rel", "noopener noreferrer");
});

it("パンくずの #<Issue の番号> は、取り込み元の URL が http(s) でないか対応が無ければ、リンクにせず文字だけを出す", async () => {
  const bad = await open(
    show({
      tree: { issue_number: 1491 },
      source_binding: binding("javascript:alert(1)"),
    }),
  );
  const crumb = q(bad.root).getByTestId("detail-crumb");
  expect(crumb).toHaveTextContent("課題 C-1 #1491");
  expect(within(crumb).queryByRole("link", { name: "#1491" })).toBeNull();
  expect(within(crumb).getByTestId("issue-number").tagName).toBe("SPAN");
});

it("パンくずに、Issue の番号が無い課題は C-xxx だけを出し、#<番号> を出さない", async () => {
  const { root } = await open(show({ actions: [] }));
  const crumb = q(root).getByTestId("detail-crumb");
  expect(crumb).toHaveTextContent("課題 C-1");
  expect(crumb.textContent).not.toMatch(/#\d/);
});

it("AC-107 #808: 課題の詳細の API が not_found なら、「見つかりません」と「あなた待ち」へのリンクが出る", async () => {
  window.location.hash = "#/a/alpha/challenges/C-9";
  installFakes({
    ...fixtures(),
    [`${BASE}/challenges/C-9`]: () =>
      new Response(
        JSON.stringify({ error: { code: "not_found", message: "" } }),
        {
          status: 404,
        },
      ),
  });
  render(<App />);
  act(() => FakeEventSource.latest.open());
  expect(await screen.findByText("見つかりません。")).toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "「あなた待ち」へ" }),
  ).toHaveAttribute("href", "#/a/alpha/waiting");
});

it("AC-110 #808: 課題の詳細の API の応答が返るまで、「見つかりません」は出ない", async () => {
  window.location.hash = "#/a/alpha/challenges/C-1";
  installFakes(bodies(show()));
  const real = globalThis.fetch;
  let release: () => void = () => {};
  const gate = new Promise<void>((r) => {
    release = r;
  });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      if (String(input) === `${BASE}/challenges/C-1`) await gate;
      return real(input, init);
    }),
  );
  render(<App />);
  act(() => FakeEventSource.latest.open());
  await screen.findByText("読み込んでいます");
  await new Promise((r) => setTimeout(r, 30));
  expect(screen.queryByText("見つかりません。")).toBeNull();
  expect(screen.getByText("読み込んでいます")).toBeInTheDocument();
  release();
  await screen.findByTestId("challenge-detail");
});

it("AC-113 #808: 課題の詳細を開いている間に、そのエージェントの変化の合図を受けると、課題の詳細の API がもう 1 回呼ばれる", async () => {
  const { requests } = await open(show());
  const calls = () =>
    requests.filter((r) => r.url === `${BASE}/challenges/C-1`).length;
  expect(calls()).toBe(1);
  // ほかのエージェントの合図では読み直さない
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "beta",
    }),
  );
  await new Promise((r) => setTimeout(r, 30));
  expect(calls()).toBe(1);
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(calls()).toBe(2));
});

it("AC-223 #808: 課題の詳細の画面に、その課題の題名と区分の正本が出る", async () => {
  const { root } = await open(
    show({
      challenge: { status_label: "進行中（ラベル）" },
      progress: progress({ category: "queued" }),
    }),
  );
  expect(
    q(root).getByRole("heading", { name: "請求の集計を直す" }),
  ).toBeInTheDocument();
  expect(q(root).getByTestId("detail-status")).toHaveTextContent("順番待ち");
});

const binding = (url = "https://example.com/issues/1") => ({
  comments_count: 0,
  created_at: "",
  external_key: "ext-1",
  fingerprint: "",
  policy_state: "in_policy",
  read_comments_count: 0,
  read_upstream_updated_at: null,
  source_id: "gh",
  updated_at: "",
  upstream_state: "open",
  upstream_updated_at: null,
  url,
});
const child = (key: string, title: string, state = "open") => ({
  external_key: key,
  parent_external_key: "ext-1",
  title,
  upstream_state: state,
  url: `https://example.com/issues/${key}`,
});

it("AC-224 #808: 取り込み元との対応がある課題の詳細に、上流へのリンクが出る", async () => {
  const { root } = await open(show({ source_binding: binding() }));
  const link = q(root).getByRole("link", { name: "上流を開く" });
  expect(link).toHaveAttribute("href", "https://example.com/issues/1");
});

it("AC-224 #808: 上流の行き先が http(s) でなければリンクにしない", async () => {
  const { root } = await open(
    show({ source_binding: binding("javascript:alert(1)") }),
  );
  expect(q(root).getByRole("link", { name: "上流を開く" })).toHaveAttribute(
    "href",
    "#",
  );
});

it("AC-225 #808: 取り込み元の子が 2 件ある課題の詳細の背景に、子の件数の 2 が出る", async () => {
  const { root } = await open(
    show({
      source_binding: binding(),
      source_children: [child("c1", "子 1"), child("c2", "子 2")],
    }),
  );
  expect(q(root).getByTestId("source-children-count")).toHaveTextContent("2");
});

it("AC-226 #808: uses_integration が偽の課題の詳細に、統合先の「使わない」が出る", async () => {
  const { root } = await open(show({ tree: { uses_integration: false } }));
  expect(q(root).getByTestId("detail-integration")).toHaveTextContent(
    "使わない",
  );
});

it("AC-231 #808: tree の uses_integration が null の課題の詳細に、統合先は出ない", async () => {
  const { root } = await open(show({ tree: { uses_integration: null } }));
  expect(q(root).queryByText("統合先")).toBeNull();
});

it("AC-227 #808: 課題の詳細に、tree の進み（tasks_done と tasks_total）が出る", async () => {
  const { root } = await open(
    show({ tree: { tasks_done: 2, tasks_total: 5 } }),
  );
  expect(q(root).getByTestId("tasks-done")).toHaveTextContent("2");
  expect(q(root).getByTestId("tasks-total")).toHaveTextContent("5");
});

it("AC-228 #808: 課題の詳細に、tree の cost_usd が出る", async () => {
  const { root } = await open(show({ tree: { cost_usd: 11.2 } }));
  expect(q(root).getByTestId("cost")).toHaveTextContent("11.2");
});

it("AC-229 #808: tree の budget_usd が 30 の課題の詳細に、予算の上限の 30 が出る", async () => {
  const { root } = await open(show({ tree: { budget_usd: 30 } }));
  expect(q(root).getByTestId("detail-used")).toHaveTextContent("／上限 30 USD");
  expect(q(root).getByTestId("budget")).toHaveTextContent("30");
});

it("AC-230 #808: tree の budget_usd が null の課題の詳細に、予算の上限は出ない", async () => {
  const { root } = await open(show({ tree: { budget_usd: null } }));
  expect(q(root).getByTestId("detail-used")).not.toHaveTextContent("上限");
  expect(q(root).queryByTestId("budget")).toBeNull();
});

it("AC-232 #808: 課題の詳細に、タスクの一覧（1 タスク 1 行。#1458 の決定 4）が出て切り替えは無い", async () => {
  const { root } = await open(
    show({
      tree: {
        tasks: [
          task({ key: "a", title: "調べる", id: "T-1", phase: "done" }),
          task({ key: "b", title: "直す", id: "T-2", depends_on: ["a"] }),
        ],
      },
    }),
  );
  const view = q(root).getByTestId("detail-tree-view");
  expect(within(view).getByRole("heading", { level: 3 })).toHaveTextContent(
    /^タスク/,
  );
  expect(q(root).queryByTestId("task-tree")).toBeNull();
  const rows = q(root).getAllByTestId("task-row");
  expect(rows).toHaveLength(2);
  expect(rows[1]).toHaveTextContent("依存: T-1");
  expect(
    within(rows[1] as HTMLElement).getByRole("link", { name: "詳細" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-1/tasks/T-2");
  expect(
    q(root).queryByRole("navigation", { name: "課題の詳細の切り替え" }),
  ).toBeNull();
});

it("AC-233・AC-51f8e944: approve_plan がある課題の詳細の判断の箱には、決めてほしいことの件数の行とボタンが出て、「計画を開いて確かめる」の開閉は無い（古い承認の画面へのリンクも出さない）", async () => {
  const { root } = await open(show({ actions: ["approve_plan"] }));
  const w = q(root).getByTestId("detail-waiting");
  expect(within(w).getByTestId("detail-plan-panel")).toBeTruthy();
  expect(within(w).queryByTestId("detail-plan-panel-toggle")).toBeNull();
  expect(within(w).queryByText("計画を開いて確かめる")).toBeNull();
  expect(
    within(w).queryByRole("link", { name: "計画の承認の画面を開く" }),
  ).toBeNull();
});

const summary = {
  approval: {
    challenge_id: "C-1",
    conditions_after_release: [],
    conditions_after_release_heading: "",
    conflict_fixes: [],
    direct_completion: null,
    done_criteria: "要約の完了条件",
    kind: "completion",
    mergeability_note: "",
    other_pending_operations: [],
    pairs: [],
    provisional_ids: [],
    plan: null,
    spec_draft_answers: [],
    spec_is_draft: false,
    spec_path: null,
    releases: [],
    tasks: [],
    stages: {
      actual: null,
      expected: null,
      figure: null,
      issues: null,
      issues_answer: null,
      non_goals: null,
    },
    title: "請求の集計を直す",
    version: 7,
  },
};

it("#1558: approve_completion がある課題の詳細の頭に、完了確認の本文と承認のボタンが出て、承認の要約を読む", async () => {
  const { root, requests } = await open(
    show({ actions: ["approve_completion"] }),
    {
      extra: { [`${BASE}/challenges/C-1/approval`]: summary },
    },
  );
  const w = q(root).getByTestId("detail-waiting");
  expect(
    within(w).queryByRole("link", { name: "完了確認の画面を開く" }),
  ).toBeNull();
  expect(await within(w).findByTestId("completion-approval")).toBeTruthy();
  expect(within(w).getByRole("button", { name: "承認" })).toBeTruthy();
  expect(within(w).getByTestId("completion-no-merge")).toHaveTextContent(
    "main マージはありません",
  );
  expect(requests.some((r) => r.url.endsWith("/approval"))).toBe(true);
});

it("AC-236 #808: answer_question がある課題の詳細に、その保留の問いの文が出る", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({ question: "どちらにしますか" }),
        hold({
          question: "答え済みの問い",
          answer: "A",
          raised_at: "2026-10-01T00:00:00Z",
        }),
      ],
    }),
  );
  const w = q(root).getByTestId("detail-waiting");
  expect(within(w).getByText("どちらにしますか")).toBeInTheDocument();
  expect(within(w).queryByText("答え済みの問い")).toBeNull();
});

it("AC-125・AC-126 S4c-3: 開いている保留が 2 つの課題の詳細の待ちに、保留ごとの ID が出て、保留ごとに 1 つの「対話の欄で伝える」が、押した保留の ID の下書きを入れる", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({ hold_id: "H-3", scope: "task", question: "a への問い" }),
        hold({
          hold_id: "H-4",
          scope: "task",
          question: "b への問い",
          raised_at: "2026-11-02T00:00:00Z",
        }),
      ],
    }),
  );
  const w = within(q(root).getByTestId("detail-waiting"));
  const ids = w.getAllByTestId("hold-id").map((e) => e.textContent);
  expect(ids.join(" ")).toContain("H-3");
  expect(ids.join(" ")).toContain("H-4");
  const places = holdPlaces(root);
  expect(places).toHaveLength(2);
  fireEvent.click(
    within(places[1] as HTMLElement).getByTestId("answer-in-chat"),
  );
  await waitFor(() =>
    expect(chatValue()).toBe(
      "「請求の集計を直す」の問い「b への問い」（H-4）に答えます。\n答え: ",
    ),
  );
  hasNoCommandGuide(root);
});

it("#808（旧詳細の移し）: 取り下げで回答なしに閉じた保留は、あなたを待っているものに出ない", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({ question: "開いた問い" }),
        hold({ question: "閉じた問い", closed_at: "2026-02-03T00:00:00Z" }),
      ],
    }),
  );
  const w = q(root).getByTestId("detail-waiting");
  expect(within(w).getByText("開いた問い")).toBeInTheDocument();
  expect(within(w).queryByText("閉じた問い")).toBeNull();
});

it("#808（旧詳細の移し）: 外部由来の文字列（題名・説明・計画の本文・保留の問い）は文字として出て、script・img 要素と onerror 属性ができない", async () => {
  const EVIL = `${XSS}<img src=x onerror=alert(1)>`;
  const { root } = await open(
    show({
      actions: ["answer_question"],
      challenge: { title: EVIL, description: EVIL },
      holds: [hold({ question: EVIL })],
      plans: [plan(1, EVIL)],
    }),
    { hash: PLAN_HASH },
  );
  await q(root).findByTestId("plan-body");
  expect(document.body.textContent).toContain("onerror=alert(1)");
  expect(document.body.querySelector("script")).toBeNull();
  expect(document.body.querySelector("img")).toBeNull();
  expect(document.body.querySelector("[onerror]")).toBeNull();
});

it("AC-237 #808: 保留がタスクに付いているとき、そのタスクの題名と、タスクの詳細へのリンクが出る", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [hold({ task_id: "T-9" })],
      tree: { tasks: [task({ key: "x", id: "T-9", title: "決済の移行" })] },
    }),
  );
  const w = q(root).getByTestId("detail-waiting");
  expect(within(w).getByRole("link", { name: "決済の移行" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-1/tasks/T-9",
  );
});

const CHAT_BOX = "オーケストレーターへの文";
const chatValue = () =>
  (screen.getByRole("textbox", { name: CHAT_BOX }) as HTMLTextAreaElement)
    .value;
const hasNoCommandGuide = (root: HTMLElement) => {
  expect(q(root).queryByLabelText("承認方法の案内")).toBeNull();
  expect(root.textContent).not.toContain("flywheel ");
  expect(root.textContent).not.toContain("ターミナル");
};

it("AC-238 #808: 選択肢の無い問いには、コマンドの案内は出ず「対話の欄で伝える」が出て、押すと題名・問い・保留の ID の入った下書きが入る。答える欄は置かない", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [hold({ hold_id: "H-12", question: "一行目の問い\n二行目" })],
    }),
  );
  hasNoCommandGuide(root);
  fireEvent.click(q(root).getByTestId("answer-in-chat"));
  await waitFor(() =>
    expect(chatValue()).toBe(
      "「請求の集計を直す」の問い「一行目の問い」（H-12）に答えます。\n答え: ",
    ),
  );
  expect(root.querySelector("textarea, input, form")).toBeNull();
});

it("AC-239 #808: increase_budget がある課題の詳細に、コマンドの案内は出ず「対話の欄で伝える」が出る", async () => {
  const { root } = await open(show({ actions: ["increase_budget"] }));
  hasNoCommandGuide(root);
  fireEvent.click(q(root).getByTestId("budget-tell"));
  await waitFor(() =>
    expect(chatValue()).toBe(
      "「請求の集計を直す」の予算の枠を増やします。\n増やす額（USD）: ",
    ),
  );
});

it("AC-240 #808・#1777: next_human_actions が空の課題の詳細の判断の箱に、「あなたの判断はいまは要りません。」が出る", async () => {
  const { root } = await open(show({ actions: [] }));
  expect(
    within(q(root).getByTestId("detail-judgment")).getByText(
      "あなたの判断はいまは要りません。",
    ),
  ).toBeInTheDocument();
});

it("期限後の親の保留は詳細に問いと回答の案内を出す", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [hold({ kind: "parent_direct", question: "親が直接やる" })],
    }),
  );
  const w = within(q(root).getByTestId("detail-waiting"));
  expect(w.getByTestId("hold-question")).toHaveTextContent("親が直接やる");
  expect(w.getByTestId("hold-id")).toBeInTheDocument();
  expect(w.getByTestId("answer-in-chat")).toBeInTheDocument();
  expect(w.queryByText(/flywheel /)).toBeNull();
  expect(q(root).queryByTestId("parent-direct")).toBeNull();
});

it("AC-241 #808: parent_direct の保留で止まっている課題の詳細に、オーナーが答える問いではない旨が出る", async () => {
  const { root } = await open(
    show({
      holds: [hold({ kind: "parent_direct", question: "親が直接やる" })],
    }),
  );
  expect(q(root).getByTestId("parent-direct")).toHaveTextContent(
    "オーナーが答える問いではありません",
  );
  expect(q(root).queryByText("親が直接やる")).toBeNull();
});

it("AC-411 #808: 保留の問いの **太字** が、強調の要素になる", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [hold({ question: "これは **重要** な問い" })],
    }),
  );
  const strong = q(root).getByTestId("hold-question").querySelector("strong");
  expect(strong?.textContent).toBe("重要");
});

const withChildren = () =>
  show({
    source_binding: binding(),
    source_children: [
      child("c1", "上流の子 1", "open"),
      child("c2", "上流の子 2", "closed"),
    ],
    tasks: [
      {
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
        id: "T-1",
        non_goals: [],
        operation: "",
        plan_version: 1,
        repo: "",
        source_key: "c1",
        spent_usd: 0,
        status: "running",
        title: "子 1 を実装するタスク",
      },
    ],
  });

it("AC-246 #808: 取り込み元の子がある課題の詳細に、子の題名（上流へのリンク）と、上流の状態が出る", async () => {
  const { root } = await open(withChildren());
  const s = q(root).getByTestId("detail-source-children");
  expect(within(s).getByRole("link", { name: "上流の子 1" })).toHaveAttribute(
    "href",
    "https://example.com/issues/c1",
  );
  expect(within(s).getByText("開いている")).toBeInTheDocument();
  expect(within(s).getByText("閉じている")).toBeInTheDocument();
});

it("AC-247 #808: 取り込み元の子に対応するタスクがあるとき、その子の行に、タスクの題名が出る", async () => {
  const { root } = await open(withChildren());
  const s = q(root).getByTestId("detail-source-children");
  const rows = within(s).getAllByRole("listitem");
  expect(rows[0]).toHaveTextContent("子 1 を実装するタスク");
  expect(rows[1]).not.toHaveTextContent("タスク:");
});

it("AC-248 #808: 取り込み元の子が無い課題の詳細に、取り込み元の子の区画は出ない", async () => {
  const { root } = await open(show({ source_children: [] }));
  expect(q(root).queryByTestId("detail-source-children")).toBeNull();
});

const rel = (id: string, title: string, label = "進行中") => ({
  challenge_id: id,
  status: "in_progress",
  status_label: label,
  title,
});

it("AC-249 #808: 前提の課題がある課題の詳細の、関係の節に、前提の課題の題名と状態と未解消が出る", async () => {
  const { root } = await open(
    show({
      tree: {
        dependencies: [
          { ...rel("C-5", "ビルドの高速化", "進行中"), satisfied: false },
        ],
      },
    }),
  );
  const r = q(root).getByTestId("detail-relation");
  const link = within(r).getByRole("link", { name: "ビルドの高速化" });
  expect(link).toHaveAttribute("href", "#/a/alpha/challenges/C-5");
  expect(within(r).getByText("進行中")).toBeInTheDocument();
  expect(within(r).getByText("未解消")).toBeInTheDocument();
  expect(within(r).queryByText("未完了")).toBeNull();
});

it("AC-249b #1571: 満たされている前提には未解消を付けない", async () => {
  const { root } = await open(
    show({
      tree: {
        dependencies: [
          { ...rel("C-5", "ビルドの高速化", "完了"), satisfied: true },
        ],
      },
    }),
  );
  const r = q(root).getByTestId("detail-relation");
  expect(within(r).getByText("完了")).toBeInTheDocument();
  expect(within(r).queryByText("未解消")).toBeNull();
});

it("AC-250 #808: この課題を前提にしている課題があるとき、関係の節に、その課題が出る", async () => {
  const { root } = await open(show({ challenge: { dependents: ["C-2"] } }));
  const r = q(root).getByTestId("detail-relation");
  expect(
    within(r).getByRole("link", { name: "後から続く課題" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-2");
});

it("AC-253 #808: 前提も、この課題を前提にしている課題も無いとき、関係の節は出ない。「関係する課題」の節は出さない", async () => {
  const { root } = await open(show());
  expect(q(root).queryByTestId("detail-relation")).toBeNull();
  expect(q(root).queryByTestId("detail-related")).toBeNull();
});

it("#1571: 親・子の課題があっても、「関係する課題」の節は出さない（前提と待つ課題は関係の節だけに出す）", async () => {
  const { root } = await open(
    show({
      tree: {
        parent: rel("C-8", "親の課題"),
        children: [rel("C-9", "子の課題")],
      },
    }),
  );
  expect(q(root).queryByTestId("detail-related")).toBeNull();
});

it("AC-254 #808: 不可逆操作がある課題の詳細に、その種類と状態が出る", async () => {
  const op = {
    approval_blocked_reason: null,
    approvable: true,
    approved_head: null,
    challenge_id: "C-1",
    closed_at: null,
    closed_reason: null,
    consecutive_failures: 0,
    created_at: "",
    executed_at: null,
    id: "O-1",
    kind: "release",
    last_execution_detail: null,
    last_execution_result: null,
    merge_commit: null,
    ref: null,
    state: "pending",
    summary: "main マージする",
    superseded_by: null,
    supersedes: null,
    version: 1,
    waiting_since: null,
  };
  const { root } = await open(show({ operations: [op] }));
  const o = q(root).getByTestId("detail-operations");
  expect(o).toHaveTextContent("main マージ / 承認待ち");
  expect(o).not.toHaveTextContent("release");
  expect(o).not.toHaveTextContent("pending");
  expect(o).toHaveTextContent("main マージする");
});

it("#933: 不可逆操作の状態 closed は「終了」と出て、closed は出ない", async () => {
  const { root } = await open(
    show({
      operations: [
        {
          approval_blocked_reason: null,
          approvable: true,
          approved_head: null,
          challenge_id: "C-1",
          closed_at: null,
          closed_reason: null,
          consecutive_failures: 0,
          created_at: "",
          executed_at: null,
          id: "O-2",
          kind: "delete",
          last_execution_detail: null,
          last_execution_result: null,
          merge_commit: null,
          ref: null,
          state: "closed",
          summary: "古い資料を消す",
          superseded_by: null,
          supersedes: null,
          version: 1,
          waiting_since: null,
        },
      ],
    }),
  );
  const o = q(root).getByTestId("detail-operations");
  expect(o).toHaveTextContent("削除 / 終了");
  expect(o).not.toHaveTextContent("closed");
  expect(o).toHaveTextContent("古い資料を消す");
});

it("#798: 不可逆操作の行に、参照（ref）があるときは文字で添える（リンクにしない）。無いときは出さない", async () => {
  const op = {
    approval_blocked_reason: null,
    approvable: true,
    approved_head: null,
    challenge_id: "C-1",
    closed_at: null,
    closed_reason: null,
    consecutive_failures: 0,
    created_at: "",
    executed_at: null,
    id: "O-1",
    kind: "release",
    last_execution_detail: null,
    last_execution_result: null,
    merge_commit: null,
    ref: "https://example.invalid/pull/3",
    state: "pending",
    summary: "main マージする",
    superseded_by: null,
    supersedes: null,
    version: 1,
    waiting_since: null,
  };
  const { root } = await open(
    show({ operations: [op, { ...op, id: "O-2", ref: null }] }),
  );
  const o = q(root).getByTestId("detail-operations");
  const rows = o.querySelectorAll("li");
  expect(rows).toHaveLength(2);
  expect(rows[0]).toHaveTextContent("参照: https://example.invalid/pull/3");
  expect(rows[0]?.querySelector("a")).toBeNull();
  expect(rows[1]).not.toHaveTextContent("参照");
});

it("通常 URL でも計画の本文とツリーを同時に読める", async () => {
  const { root } = await open(
    show({ plans: [plan(1, "本文")], tree: { tasks: [task({ key: "a" })] } }),
  );
  expect(q(root).getByTestId("plan-body")).toHaveTextContent("本文");
  expect(q(root).getByTestId("task-rows")).toBeInTheDocument();
});

const plan = (version: number, body: string) => ({
  body,
  brief: null,
  created_at: "2026-11-01T00:00:00Z",
  spec: null,
  tasks: [],
  topics: [],
  version,
});
const PLAN_HASH = "#/a/alpha/challenges/C-1/plan";

it("AC-274 #808: 「計画の本文」に、最新の版の計画の本文が、Markdown として整って出る（## 方針 が見出しの要素になる）", async () => {
  const { root } = await open(
    show({ plans: [plan(1, "古い本文"), plan(2, "## 方針\n\n新しい本文")] }),
    { hash: PLAN_HASH },
  );
  const p = q(root).getByTestId("plan-body");
  expect(within(p).getByRole("heading", { name: "方針" })).toBeInTheDocument();
  expect(within(p).getByText("新しい本文")).toBeInTheDocument();
  expect(within(p).queryByText("古い本文")).toBeNull();
});

it("AC-275 #808: 背景に、課題の説明が出る", async () => {
  const { root } = await open(show(), { hash: PLAN_HASH });
  expect(q(root).getByTestId("detail-description")).toHaveTextContent(
    "説明の本文",
  );
});

it("AC-276 #808: 期待する結果に、課題の完了条件が出る", async () => {
  const { root } = await open(show(), { hash: PLAN_HASH });
  expect(q(root).getByTestId("detail-done-criteria")).toHaveTextContent(
    "完了条件の本文",
  );
});

it("#814 掃除 9: 計画の本文の版の日時は shortTime の書き方で出て、正確な値は time 要素の dateTime に持つ", async () => {
  const { root } = await open(
    show({
      plans: [{ ...plan(1, "本文"), created_at: "2026-11-16T11:09:22.711Z" }],
    }),
    { hash: PLAN_HASH },
  );
  const t = within(q(root).getByTestId("plan-body")).getByText(
    shortTime("2026-11-16T11:09:22.711Z"),
  );
  expect(t.tagName).toBe("TIME");
  expect(t).toHaveAttribute("datetime", "2026-11-16T11:09:22.711Z");
  expect(q(root).getByTestId("plan-body")).not.toHaveTextContent(
    "2026-11-16T11:09:22.711Z",
  );
});

it("AC-277 #808: 計画が 2 つの版を持つとき、前の版を選ぶと、前の版の本文が出る", async () => {
  const { root } = await open(
    show({ plans: [plan(1, "古い本文"), plan(2, "新しい本文")] }),
    { hash: PLAN_HASH },
  );
  const p = q(root).getByTestId("plan-body");
  expect(within(p).getByText("新しい本文")).toBeInTheDocument();
  fireEvent.click(within(p).getByRole("button", { name: "v1" }));
  expect(within(p).getByText("古い本文")).toBeInTheDocument();
  expect(within(p).queryByText("新しい本文")).toBeNull();
});

it("AC-278 #808: 計画が無い課題の旧 plan URL で、説明と完了条件が出る", async () => {
  const { root } = await open(show({ plans: [] }), { hash: PLAN_HASH });
  expect(q(root).queryByTestId("plan-body")).toBeNull();
  expect(q(root).getByTestId("detail-description")).toHaveTextContent(
    "説明の本文",
  );
  expect(q(root).getByTestId("detail-done-criteria")).toHaveTextContent(
    "完了条件の本文",
  );
});

const stagePair = {
  expected: {
    kind: "ui",
    scene: "決済の画面",
    before: "前の見え方",
    after: "予想の見え方",
  },
  actual: { scene: "決済の画面（実物）", after: "実物の見え方" },
};
const stagesOf = () => ({
  actual: [stagePair.actual],
  expected: [stagePair.expected],
  figure: null,
  issues: null,
  issues_answer: null,
  non_goals: null,
});

it("AC-279 #808: 予想（stages.expected）がある課題の期待する結果に、予想の場面が出る", async () => {
  const { root } = await open(
    show({ stages: stagesOf(), pairs: [stagePair] }),
    {
      hash: PLAN_HASH,
    },
  );
  // 「決済の画面」は実物の場面（「決済の画面（実物）」）にも含まれるので、予想の側にだけある文字で確かめる。
  const expected = q(root)
    .getByTestId("stages-detail")
    .querySelector('[data-field="expected"]');
  expect(expected).toHaveTextContent("決済の画面");
  expect(expected).toHaveTextContent("予想の見え方");
  // #964: 種類は英語のコードのまま出さず、語で出す（#1458 V6: 場面の題の札）
  expect(expected?.querySelector(".detail-scene-kind")).toHaveTextContent(
    /^画面$/,
  );
  expect(expected).not.toHaveTextContent("ui");
});

it("AC-280 #808: 実物（stages.actual）がある課題の期待する結果に、実物の場面が出る", async () => {
  const { root } = await open(
    show({ stages: stagesOf(), pairs: [stagePair] }),
    {
      hash: PLAN_HASH,
    },
  );
  expect(q(root).getByTestId("stages-detail")).toHaveTextContent(
    "決済の画面（実物）",
  );
});

it("AC-281 #808: 課題の完了条件の **太字** が、強調の要素になる", async () => {
  const { root } = await open(
    show({ challenge: { done_criteria: "これは **大事** な条件" } }),
    {
      hash: PLAN_HASH,
    },
  );
  expect(
    q(root).getByTestId("detail-done-criteria").querySelector("strong")
      ?.textContent,
  ).toBe("大事");
});

it("AC-410 #808: 課題の説明の **太字** が、強調の要素になる。生の HTML は文字のまま出る", async () => {
  const { root } = await open(
    show({ challenge: { description: `説明は **太い** ${XSS}` } }),
    { hash: PLAN_HASH },
  );
  const d = q(root).getByTestId("detail-description");
  expect(d.querySelector("strong")?.textContent).toBe("太い");
  expect(d.querySelector("script")).toBeNull();
  expect(d.textContent).toContain(XSS);
});

it("#1554: 課題の詳細に、相談ボタンは出さない", async () => {
  const { root } = await open(show());
  expect(
    q(root).queryByRole("button", { name: "この課題について相談する" }),
  ).toBeNull();
});

it("AC-283 #808: 課題の詳細に、スーパーバイザーの記録の区画は無い", async () => {
  const { root } = await open(show());
  expect(q(root).queryByText(/スーパーバイザー/)).toBeNull();
});

it("AC-284 #808: 図（stages.figure）がある課題の背景に、図の部品が出る", async () => {
  const mermaid: MermaidLike = {
    initialize: vi.fn(),
    render: vi.fn(async () => ({ svg: "<svg></svg>" })),
  };
  setMermaidLoader(vi.fn(async () => mermaid));
  const { root } = await open(
    show({ stages: { ...stagesOf(), figure: "graph TD; A-->B" } }),
    { hash: PLAN_HASH },
  );
  await q(root).findByTestId("figure-svg");
  expect(mermaid.render).toHaveBeenCalled();
});

it("AC-413 #808: 長い計画の本文は、開いた直後は途中までが出て、「全文を開く」を押すと全部が出る", async () => {
  // jsdom は高さを持たないので、畳んだ要素が実際に切れている状態を作る
  Object.defineProperty(HTMLElement.prototype, "scrollHeight", {
    configurable: true,
    get: () => 400,
  });
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get: () => 100,
  });
  const long = Array.from({ length: 60 }, (_, i) => `- 項目 ${i}`).join("\n");
  const { root } = await open(show({ plans: [plan(1, long)] }), {
    hash: PLAN_HASH,
  });
  const p = q(root).getByTestId("plan-body");
  expect(p.querySelector('[data-clamped="true"]')).not.toBeNull();
  fireEvent.click(await within(p).findByRole("button", { name: "全文を開く" }));
  expect(p.querySelector('[data-clamped="true"]')).toBeNull();
  expect(
    within(p).getByRole("button", { name: "折りたたむ" }),
  ).toBeInTheDocument();
});

it("旧 history URL は通常詳細を開き、経緯を取得しない", async () => {
  const { root, requests } = await open(show(), {
    hash: "#/a/alpha/challenges/C-1/history",
  });
  expect(q(root).getByTestId("detail-description")).toBeInTheDocument();
  expect(q(root).queryByTestId("detail-history")).toBeNull();
  expect(requests.some((r) => r.url.includes("/log"))).toBe(false);
});

it("#808: 課題の詳細を開いても fetch は GET だけで、form 要素も入力欄も無い", async () => {
  const { root, requests } = await open(
    show({ actions: ["answer_question"], holds: [hold()] }),
  );
  expect(requests.every((r) => r.method === "GET")).toBe(true);
  expect(root.querySelector("form, input, textarea")).toBeNull();
});

it("AC-107 #932: 課題の詳細のタスクの行に、タスクの progress の語が出る", async () => {
  const { root } = await open(
    show({
      tree: {
        tasks: [
          task({
            key: "a",
            id: "T-1",
            phase: "running",
            progress: "verifying",
          }),
          task({ key: "b", id: "T-2" }),
        ],
      },
    }),
  );
  const boxes = q(root).getAllByTestId("task-row");
  expect(
    q(boxes[0] as HTMLElement).getByTestId("task-progress"),
  ).toHaveTextContent("検証待ち");
  expect(q(boxes[1] as HTMLElement).queryByTestId("task-progress")).toBeNull();
});

it.each([
  ["reflecting", "main マージ中"],
  ["checking", "全体の確認中"],
])(
  "課題の詳細のタスクの見出しに、課題の progress（%s）の語「%s」が出る",
  async (progress, word) => {
    const { root } = await open(show({ tree: { progress } }));
    expect(q(root).getByTestId("challenge-progress")).toHaveTextContent(word);
  },
);

it("課題の progress が null の課題の詳細に、課題の progress の札は出ない", async () => {
  const { root } = await open(show({ tree: { progress: null } }));
  expect(q(root).queryByTestId("challenge-progress")).toBeNull();
});

const passedFix = (over: Record<string, unknown> = {}) => ({
  at: "2026-11-20T14:12:00Z",
  files: ["runtime/internal/cli/ticket.go"],
  from_ref: "a",
  operation_id: null,
  run_id: "R-1",
  target: "integration",
  task_id: null,
  to_ref: "b",
  ...over,
});

it("コンフリクト解消の記録があっても詳細には出さない", async () => {
  const { root } = await open(show({ conflict_fixes: [passedFix()] }));
  expect(q(root).queryByTestId("conflict-fixes")).toBeNull();
});

it("AC-128: 通したコンフリクトの解消が 0 件なら、課題の詳細に区画を出さない", async () => {
  const { root } = await open(show());
  expect(q(root).queryByTestId("conflict-fixes")).toBeNull();
});

// 画面のボタンで選ぶだけの回答（区切り S4d-2 の T5）。課題の詳細の待ちの所の、保留ごとの枠。
it("保留のAI報告の提案と実際に答えられる操作を区別する", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({
          question:
            "判断に必要な報告:\n\n> 対象外の画面にも不具合がある。\n> 案A: 今回直す。\n> 案B: 別タスクにする。\n> 推奨: 案A（再発防止）。\n\nfollow-decision に具体的な指示を添える。\n\n操作の詳細: design-deviation",
          options: [
            {
              id: "o1",
              label: "follow-decision",
              description: "",
              button: true,
            },
            { id: "o2", label: "abort", description: "", button: true },
          ],
          check: "decision",
        }),
      ],
    }),
  );
  const question = q(root).getByTestId("hold-question");
  const report = question.querySelector("blockquote");
  expect(report).toHaveTextContent("案A: 今回直す。");
  expect(report).toHaveTextContent("推奨: 案A（再発防止）。");
  expect(question.textContent?.indexOf("推奨")).toBeLessThan(
    question.textContent?.indexOf("design-deviation") ?? 0,
  );
  expect(
    q(root)
      .getAllByTestId("hold-option-button")
      .map((button) => button.textContent),
  ).toEqual(["follow-decision", "abort"]);
});

const buttonOpts = [
  { id: "a", label: "案 A", description: "A の説明", button: true },
  { id: "b", label: "案 B", description: "", button: true },
];

it("AC-96・AC-105・AC-106 #1182: 開いている保留が 2 つあると、保留ごとの枠が 2 つ出て、それぞれに保留の ID・問い・範囲・選択肢が出る", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({
          hold_id: "H-61",
          question: "問い 61",
          options: buttonOpts,
          check: "c61",
        }),
        hold({
          hold_id: "H-62",
          question: "問い 62",
          options: buttonOpts,
          check: "c62",
        }),
      ],
    }),
  );
  const frames = holdPlaces(root);
  expect(frames).toHaveLength(2);
  expect(
    within(frames[0] as HTMLElement).getByTestId("hold-id").textContent,
  ).toContain("H-61");
  expect(frames[0]?.textContent).toContain("問い 61");
  expect(frames[0]?.textContent).toContain("課題全体");
  expect(
    within(frames[1] as HTMLElement).getByTestId("hold-id").textContent,
  ).toContain("H-62");
  expect(
    within(frames[0] as HTMLElement).getAllByTestId("hold-option-button"),
  ).toHaveLength(2);
});

it("AC-107 #1182: 片方の保留にボタンで答えると、送るのは答えた保留の ID で、読み直した後、もう片方の枠が残る", async () => {
  const h1 = hold({ hold_id: "H-63", options: buttonOpts, check: "c63" });
  const h2 = hold({ hold_id: "H-64", options: buttonOpts, check: "c64" });
  let current = show({ actions: ["answer_question"], holds: [h1, h2] });
  const { root, requests } = await open(current, {
    extra: {
      [`${BASE}/challenges/C-1`]: () =>
        new Response(JSON.stringify(current), { status: 200 }),
      [`POST ${BASE}/challenges/C-1/holds/H-63/answer`]: () => {
        current = {
          ...current,
          holds: [
            { ...h1, answer: "案 A", closed_at: "2026-11-02T00:00:00Z" },
            h2,
          ],
        };
        return new Response(
          JSON.stringify({
            cycle: { started: true, reason: "" },
            hold: h1,
            notice: operationNotice(
              "「課題」の問いに「案 A」で答えました。",
              "この課題には、答えていない問いがあと 1 件あります。",
            ),
          }),
          { status: 200 },
        );
      },
    },
  });
  const first = holdPlaces(root)[0] as HTMLElement;
  fireEvent.click(
    within(first).getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(q(root).getByTestId("hold-confirm-send"));
  await waitFor(() =>
    expect(q(root).getAllByTestId("hold-question")).toHaveLength(1),
  );
  expect(q(root).getByTestId("hold-id").textContent).toContain("H-64");
  const post = requests.find((r) => r.method === "POST");
  expect(JSON.parse(post?.body ?? "{}")).toEqual({ option: "a", check: "c63" });
  // 結果は右下の知らせに出る（判断の箱の中には残さない）
  expect(await screen.findByTestId("operation-text")).toHaveTextContent(
    "「課題」の問いに「案 A」で答えました。この課題には、答えていない問いがあと 1 件あります。",
  );
  expect(q(root).queryByTestId("operation-text")).toBeNull();
});

it("AC-98・AC-99 #1182: ボタンで選べない選択肢と、選択肢の無い問いには、ボタンが出ない", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({
          hold_id: "H-65",
          options: [
            { id: "add", label: "足す", description: "", button: false },
          ],
          check: "c",
        }),
        hold({ hold_id: "H-66" }),
      ],
    }),
  );
  expect(q(root).queryByTestId("hold-option-button")).toBeNull();
  expect(q(root).getByTestId("hold-option-conversation").textContent).toContain(
    "対話で伝えてください",
  );
  hasNoCommandGuide(root);
  // 保留ごとに 1 つ。選べる選択肢が無い H-65 にも、選択肢の無い H-66 にも出る。
  const places = holdPlaces(root);
  for (const place of places) {
    expect(within(place).getAllByTestId("answer-in-chat")).toHaveLength(1);
  }
  expect(q(root).getAllByTestId("answer-in-chat")).toHaveLength(2);
  fireEvent.click(
    within(places[1] as HTMLElement).getByTestId("answer-in-chat"),
  );
  await waitFor(() =>
    expect(chatValue()).toBe(
      "「請求の集計を直す」の問い「どちらにしますか」（H-66）に答えます。\n答え: ",
    ),
  );
});

it("AC-98 #1182: ボタンの値が無い選択肢は、ボタンにしない（画面では選べると判定しない）", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({
          hold_id: "H-69",
          options: [{ id: "x", label: "案 X", description: "" }],
          check: "c",
        }),
      ],
    }),
  );
  expect(q(root).queryByTestId("hold-option-button")).toBeNull();
});

it("AC-147・AC-148 #1182: スーパーバイザーが関わった保留の枠に、調べたことと推奨が出る。関わっていない枠には出ない", async () => {
  const { root } = await open(
    show({
      actions: ["answer_question"],
      holds: [
        hold({
          hold_id: "H-67",
          supervisor_findings: "調べた内容",
          supervisor_recommendation: "推奨の内容",
        }),
        hold({ hold_id: "H-68" }),
      ],
    }),
  );
  const frames = holdPlaces(root);
  expect(
    within(frames[0] as HTMLElement).getByTestId("hold-supervisor").textContent,
  ).toContain("調べた内容");
  expect(
    within(frames[0] as HTMLElement).getByTestId("hold-supervisor").textContent,
  ).toContain("推奨の内容");
  expect(
    within(frames[1] as HTMLElement).queryByTestId("hold-supervisor"),
  ).toBeNull();
});

// 足されたタスクの印・スーパーバイザーの記録・足す依頼（区切り S4d-2 の T8）。
const fullTask = (id: string, p: Partial<Task> = {}): Task => ({
  activity: null,
  added: null,
  covers: [],
  lands_spec: false,
  taken_over: false,
  flow_reason: null,
  planned_flow: null,
  artifacts: [],
  body: "",
  budget_impl_usd: 0,
  budget_review_usd: 0,
  delegate: null,
  depends_on: [],
  done_criteria: "",
  facts: {},
  id,
  land_wait: null,
  landing: null,
  non_goals: [],
  operation: "",
  plan_version: 1,
  repo: "",
  source_key: null,
  spent_usd: 0,
  status: "in_progress",
  title: `題名 ${id}`,
  verification: null,
  ...p,
});

const svAction = (p: Partial<SupervisorAction> = {}): SupervisorAction => ({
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

const addition = (p: Partial<TaskAddition> = {}): TaskAddition => ({
  created_at: "2026-11-01T05:00:00Z",
  decided_at: null,
  id: "TA-1",
  limit_usd: 20,
  origin: "expand",
  origin_task_id: "T-1",
  state: "awaiting_owner",
  task_ids: [],
  task_titles: ["集計の検算を足す"],
  total_after_usd: 25.5,
  ...p,
});

it("AC-163 #1185: タスクの一覧の、足されたタスクに「後から足した」の印が出る。足されていないタスクには出ない", async () => {
  const added = {
    added_at: "2026-11-01T05:00:00Z",
    origin: "expand",
    origin_task_id: "T-1",
  };
  const { root } = await open({
    ...show({
      tree: {
        tasks: [
          task({ key: "k1", id: "T-1", title: "もとのタスク" }),
          task({ key: "k2", id: "T-2", title: "足したタスク" }),
        ],
      },
    }),
    tasks: [fullTask("T-1"), fullTask("T-2", { added })],
  });
  const boxes = q(root).getAllByTestId("task-row");
  const byTitle = (t: string) =>
    boxes.find((b) => b.textContent?.includes(t)) as HTMLElement;
  expect(byTitle("足したタスク").getAttribute("data-added")).toBe("true");
  expect(
    within(byTitle("足したタスク")).getByTestId("task-box-added").textContent,
  ).toBe("後から足した");
  expect(byTitle("もとのタスク").getAttribute("data-added")).toBeNull();
  expect(
    within(byTitle("もとのタスク")).queryByTestId("task-box-added"),
  ).toBeNull();
});

it("記録があってもスーパーバイザーと足す依頼の独立区画を出さない", async () => {
  const { root } = await open(
    show({ supervisor_actions: [svAction()], additions: [addition()] }),
  );
  expect(q(root).queryByTestId("sv-records")).toBeNull();
  expect(q(root).queryByTestId("additions")).toBeNull();
});

const progress = (p: Partial<Progress> = {}): Progress => ({
  ai_blocked: false,
  ai_handling: false,
  category: null,
  planning: false,
  queued_reason: null,
  resume_at: null,
  step: null,
  stop_reason: null,
  tasks_done: null,
  tasks_total: null,
  ...p,
});

it.each([
  ["approve_plan", "awaiting_human", "detail-plan-panel"],
  ["", "in_progress", ""],
  ["approve_completion", "awaiting_human", "detail-waiting"],
])(
  "試作の状態 %s で判断・背景・タスク・期待・非目標・論点・回答・計画を順に読める",
  async (action, category, link) => {
    const { root } = await open(
      show({
        actions: action ? [action] : [],
        challenge: {
          status:
            action === "approve_plan"
              ? "awaiting_plan_approval"
              : action === "approve_completion"
                ? "awaiting_completion_approval"
                : "in_progress",
        },
        progress: progress({
          category,
          tasks_done: 1,
          tasks_total: 3,
          step:
            category === "in_progress"
              ? { id: "quality", attempt: 3, other_running_tasks: 2 }
              : null,
        }),
        tree: { tasks: [task({ key: "a" })] },
        stages: {
          ...stagesOf(),
          non_goals: ["対象外"],
          issues: [
            {
              question: "未回答の論点",
              recommended: 1,
              options: [{ label: "選択肢", example: "例の内容" }],
            },
          ],
        },
        pairs: [stagePair],
        holds: [
          hold({
            question: "前の問い",
            answer: "前の回答",
            answered_at: "2026-11-02T00:00:00Z",
          }),
        ],
        plans: [plan(1, "計画本文")],
      }),
    );
    const ids = [
      "detail-judgment",
      "detail-decide",
      "detail-tree-view",
      "detail-cost",
      "stages-detail",
      "detail-non-goals",
      "detail-background",
      "plan-body",
      "detail-answers",
    ];
    const nodes = ids.map((id) => q(root).getByTestId(id));
    for (const [i, node] of nodes.slice(1).entries())
      expect(nodes[i]?.compareDocumentPosition(node)).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      );
    if (link) expect(q(root).getByTestId(link)).toBeInTheDocument();
    if (category === "in_progress") {
      expect(nodes[0]).toHaveTextContent("品質検査（3 回目）");
      expect(nodes[0]).toHaveTextContent("ほかに 2 タスクが進行中");
      // #1752: ステップの札と「ほかに n タスクが進行中」は別の要素。後者は札にせず補足の文。
      expect(q(root).getByTestId("progress-step")).toHaveTextContent(
        /^品質検査（3 回目）$/,
      );
      expect(q(root).getByTestId("progress-step")).toHaveClass("tag");
      const others = q(root).getByTestId("progress-others");
      expect(others).toHaveTextContent("ほかに 2 タスクが進行中");
      expect(others.closest(".tag")).toBeNull();
      expect(q(root).getByTestId("tasks-done")).toHaveTextContent("1");
      expect(q(root).getByTestId("tasks-total")).toHaveTextContent("3");
    }
    expect(q(root).getByTestId("detail-issues")).toHaveTextContent("推奨");
  },
);

it("空の節は隠し、未知の区分を進行中にしない", async () => {
  const { root } = await open(
    show({
      challenge: { description: "", done_criteria: "" },
      progress: progress({
        category: "new-category",
        step: { id: "new-step", attempt: 2, other_running_tasks: 1 },
      }),
      stages: {
        ...stagesOf(),
        expected: [],
        actual: [],
        non_goals: [],
        issues: [],
        figure: "",
        issues_answer: "",
      },
    }),
  );
  expect(q(root).getByTestId("detail-status")).toHaveTextContent("不明");
  expect(q(root).getByTestId("detail-status")).toHaveTextContent("new-step");
  for (const id of [
    "detail-background",
    "detail-tree-view",
    "stages-detail",
    "detail-non-goals",
    "detail-issues",
    "detail-answers",
    "plan-body",
  ])
    expect(q(root).queryByTestId(id)).toBeNull();
});

it("API の片側だけの対を保ち、決定済みの論点を再掲せず回答を時刻順に折り畳む", async () => {
  const { root } = await open(
    show({
      pairs: [
        { expected: stagePair.expected, actual: null },
        { expected: null, actual: stagePair.actual },
      ],
      stages: {
        ...stagesOf(),
        issues: [{ question: "決定済み", options: [], recommended: 0 }],
        issues_answer: "最新回答",
      },
      holds: [
        hold({ answer: "旧回答", answered_at: "2026-11-01T00:00:00Z" }),
        hold({ answer: "最新回答", answered_at: "2026-11-03T00:00:00Z" }),
        hold({ answer: "同時刻回答", answered_at: "2026-11-03T00:00:00Z" }),
        hold({ closed_at: "2026-11-04T00:00:00Z", question: "終了のみ" }),
      ],
    }),
  );
  const pairs = q(root).getByTestId("stages-detail");
  expect(pairs).toHaveTextContent("現状");
  expect(pairs).toHaveTextContent("変更後");
  expect(pairs.querySelectorAll("[data-pair]")).toHaveLength(2);
  expect(q(root).queryByTestId("detail-issues")).toBeNull();
  const answers = q(root).getByTestId("detail-answers");
  expect(answers.querySelector("details")).not.toHaveAttribute("open");
  expect(answers.querySelector("details")).toHaveTextContent("旧回答");
  expect(answers.querySelector("details")).toHaveTextContent("同時刻回答");
  const oldRows = answers.querySelectorAll("details li");
  expect(oldRows[0]).toHaveTextContent("同時刻回答");
  expect(oldRows[1]).toHaveTextContent("旧回答");
  expect(within(answers).getAllByText("最新回答")).toHaveLength(1);
  expect(answers).not.toHaveTextContent("終了のみ");
});

it.each([
  ["in_progress", "進行中"],
  ["stopped", "停止"],
  ["awaiting_human", "あなた待ち"],
  ["queued", "順番待ち"],
  ["unknown", "不明"],
  ["future-category", "不明"],
])(
  "一覧と詳細で card.progress の区分 %s が一致する",
  async (category, expected) => {
    const detail = show({
      progress: progress({ category }),
      challenge: { status_label: "別の状態" },
      tree: { status_label: "別の状態" },
    });
    window.location.hash = "#/a/alpha/work";
    installFakes(
      bodies(detail, {
        [`${BASE}/tree`]: { challenges: [detail.tree], recent_done: [] },
      }),
    );
    render(<App />);
    act(() => FakeEventSource.latest.open());
    // 「仕事の状態」の画面（#1553）では、区分ごとの節に行が並ぶ。
    const work = await screen.findByTestId("work-screen");
    const row = await waitFor(() => {
      const r = work.querySelector<HTMLAnchorElement>(
        `[data-work-id="${detail.tree.id}"]`,
      );
      if (!r) throw new Error("row not found");
      return r;
    });
    const group = row.closest("[data-work-category]");
    expect(group?.querySelector(".work-heading span")).toHaveTextContent(
      expected,
    );
    fireEvent.click(row);
    const root = await screen.findByTestId("challenge-detail");
    expect(within(root).getByTestId("progress-category")).toHaveTextContent(
      expected,
    );
  },
);

it.each([
  [progress({ planning: true }), "AI が計画を作っています"],
  [progress({ ai_blocked: true }), "AI からは進めません"],
  [
    progress({ category: "stopped", stop_reason: "budget", ai_handling: true }),
    "予算の上限",
  ],
  [
    progress({ category: "queued", queued_reason: "slots_full" }),
    "同時に走らせる枠の空き待ち",
  ],
])("core のフラグと理由だけを表示する", async (p, expected) => {
  const { root } = await open(show({ progress: p }));
  expect(q(root).getByTestId("detail-status")).toHaveTextContent(expected);
});

it.each([
  ["done", "完了"],
  ["withdrawn", "取り下げ"],
])("活動中の区分が無い %s には区分札を出さない", async (status, expected) => {
  const { root } = await open(
    show({
      progress: progress(),
      challenge: { status, status_label: "進行中" },
    }),
  );
  expect(q(root).queryByTestId("progress-category")).toBeNull();
  expect(q(root).getByTestId("detail-status")).not.toHaveTextContent("進行中");
  expect(q(root).getByTestId("detail-status")).toHaveTextContent(expected);
});

it("保留に無い論点の回答も表示し、未回答の論点を再掲しない", async () => {
  const { root } = await open(
    show({
      stages: {
        ...stagesOf(),
        issues: [{ question: "解決済み", options: [], recommended: 0 }],
        issues_answer: "単独の決定",
      },
    }),
  );
  expect(q(root).queryByTestId("detail-issues")).toBeNull();
  expect(q(root).getByTestId("detail-answers")).toHaveTextContent("単独の決定");
});

it("部分的な値を落とさず、空の plan URL は通常詳細になる", async () => {
  const { root } = await open(
    show({
      challenge: { description: "", done_criteria: "" },
      progress: progress({ category: "in_progress", tasks_done: 0 }),
      pairs: [
        {
          expected: { kind: "", scene: "", before: "", after: "変更後だけ" },
          actual: null,
        },
      ],
      stages: {
        ...stagesOf(),
        non_goals: ["", "範囲外"],
        issues: [
          {
            question: "",
            options: [{ label: "", example: "例だけ" }],
            recommended: 1,
          },
        ],
      },
      plans: [plan(1, "")],
    }),
    { hash: PLAN_HASH },
  );
  expect(q(root).queryByTestId("plan-body")).toBeNull();
  expect(q(root).queryByTestId("detail-background")).toBeNull();
  expect(q(root).getByTestId("detail-status")).toHaveTextContent("タスク 0");
  expect(q(root).queryByTestId("tasks-total")).toBeNull();
  expect(q(root).getByTestId("stages-detail")).toHaveTextContent("変更後だけ");
  expect(root.querySelector('[data-field="before"]')).toBeNull();
  expect(q(root).getByTestId("detail-non-goals")).toHaveTextContent("範囲外");
  expect(q(root).getByTestId("detail-issues")).toHaveTextContent("例だけ");
});

it("plan URL に移ると末尾を開いてスクロールし、他の課題への移動では前の計画を持ち越さない", async () => {
  const prior = Object.getOwnPropertyDescriptor(
    HTMLElement.prototype,
    "scrollIntoView",
  );
  const scroll = vi.fn();
  Object.defineProperty(HTMLElement.prototype, "scrollIntoView", {
    configurable: true,
    value: scroll,
  });
  try {
    const next = show({ challenge: { id: "C-2", title: "次の課題" } });
    const { root } = await open(show({ plans: [plan(1, "計画の本文")] }), {
      extra: { [`${BASE}/challenges/C-2`]: next },
    });
    const body = q(root).getByTestId("plan-body");
    expect(body).not.toHaveAttribute("open");
    await act(async () => {
      window.location.hash = PLAN_HASH;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(body).toHaveAttribute("open");
    expect(scroll).toHaveBeenCalledWith({ block: "start" });
    await act(async () => {
      window.location.hash = "#/a/alpha/challenges/C-2/plan";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(
      await screen.findByRole("heading", { name: "次の課題" }),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("plan-body")).toBeNull();
  } finally {
    if (prior)
      Object.defineProperty(HTMLElement.prototype, "scrollIntoView", prior);
    else Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
  }
});

const structuredQuestions = [
  {
    question: "記録済みの問い",
    options: [{ label: "回答済み案", example: null }],
    recommended: 1,
  },
  {
    question: "新しい問い",
    options: [
      { label: "案一", example: null },
      { label: "案二", example: "案二の例" },
    ],
    recommended: 2,
  },
];
const answered = {
  choice: 1,
  label: "回答済み案",
  recommended: true,
  text: null,
};
// plans[].topics は回答つきの論点（plans[].spec は J2 の出力そのままで回答を含まない）。
const topicsOf = (answers: (typeof answered | null)[]) => [
  {
    title: "設計の論点",
    decision: "方針",
    questions: structuredQuestions.map((q, i) => ({
      ...q,
      number: i + 1,
      answer: answers[i] ?? null,
    })),
  },
];
const structuredDetail = (
  status = "awaiting_plan_approval",
  answers: (typeof answered | null)[] = [answered, null],
) =>
  show({
    challenge: { status },
    actions: status === "awaiting_plan_approval" ? ["approve_plan"] : [],
    plans: [
      { ...plan(2, "最新版の計画"), topics: topicsOf(answers) },
      {
        ...plan(1, "古い計画"),
        topics: [
          {
            title: "古い論点",
            decision: "",
            questions: [
              {
                question: "古い問い",
                options: [],
                recommended: 0,
                number: 1,
                answer: null,
              },
            ],
          },
        ],
      },
    ],
  });
const approvalUrl = `${BASE}/challenges/C-1/approval`;

it("構造化された最新版の計画の未回答の問いだけを、詳細の API だけで表示する", async () => {
  const { root, requests } = await open(structuredDetail());
  await q(root).findByText("新しい問い");
  const issues = q(root).getByTestId("detail-decide");
  expect(issues).toHaveTextContent("新しい問い");
  expect(issues).toHaveTextContent("案一");
  expect(issues).toHaveTextContent("案二");
  expect(issues).toHaveTextContent("案二の例");
  expect(issues.querySelector('[data-recommended="true"]')).toHaveTextContent(
    "案二",
  );
  expect(issues).not.toHaveTextContent("記録済みの問い");
  expect(issues).not.toHaveTextContent("古い問い");
  // 問いの節は詳細の API だけで作る。承認の要約は、判断の箱が件数とボタンのために読むだけ（読むのは GET だけ）。
  expect(requests.every((r) => r.method === "GET")).toBe(true);
});

it.each(["in_progress", "awaiting_completion_approval", "classified", "done"])(
  "計画承認待ちでない %s では計画の問いを出さない",
  async (status) => {
    const { root, requests } = await open(structuredDetail(status));
    await q(root).findByTestId("detail-background");
    expect(q(root).queryByTestId("detail-decide")).toBeNull();
    expect(root).not.toHaveTextContent("新しい問い");
    expect(requests.some((r) => r.url === approvalUrl)).toBe(false);
  },
);

it("計画の未回答の問いと回答済みの保留を分け、過去の論点の決定も保持する", async () => {
  const detail = structuredDetail();
  detail.stages.issues_answer = "以前の論点の回答";
  detail.holds = [
    hold({ answer: "以前の論点の回答", answered_at: "2026-11-03T00:00:00Z" }),
  ];
  const { root } = await open(detail);
  expect(await q(root).findByText("新しい問い")).toBeInTheDocument();
  expect(q(root).getByTestId("detail-answers")).toHaveTextContent(
    "以前の論点の回答",
  );
  expect(q(root).getAllByText("以前の論点の回答")).toHaveLength(1);
});

it("一覧のカード API が失敗しても進行中に倒さず、詳細の区分欠落と同じ表示になる", async () => {
  const detail = show({
    progress: null,
    challenge: { status: "in_progress", status_label: "進行中" },
  });
  window.location.hash = "#/a/alpha/work";
  installFakes(
    bodies(detail, {
      [`${BASE}/challenges`]: () => new Response("{}", { status: 503 }),
      [`${BASE}/tree`]: { challenges: [detail.tree], recent_done: [] },
    }),
  );
  render(<App />);
  act(() => FakeEventSource.latest.open());
  // 「仕事の状態」の画面（#1553）は、課題の一覧を読めないとき誤りを出し、行を「進行中」に置かない。
  const work = await screen.findByTestId("work-screen");
  expect(await within(work).findAllByRole("alert")).not.toHaveLength(0);
  expect(work.querySelector(`[data-work-id="${detail.tree.id}"]`)).toBeNull();
  act(() => {
    window.location.hash = `#/a/alpha/challenges/${detail.tree.id}`;
  });
  const root = await screen.findByTestId("challenge-detail");
  expect(q(root).getByTestId("progress-category")).toHaveTextContent(
    "区分を確認できません",
  );
});

it("欠けた区分の値が null でも状態札を推測しない", async () => {
  const { root } = await open(
    show({
      progress: progress(),
      challenge: { status: "in_progress", status_label: "進行中" },
    }),
  );
  expect(q(root).getByTestId("progress-category")).toHaveTextContent(
    "区分を確認できません",
  );
  expect(q(root).getByTestId("detail-status")).not.toHaveTextContent("進行中");
});

it("構造化計画の全問回答済みなら、判断の節は残り「答えが要る問いはありません。」と出して、回答済みの問いは出さない", async () => {
  const { root, requests } = await open(
    structuredDetail("awaiting_plan_approval", [answered, answered]),
  );
  await q(root).findByTestId("detail-background");
  const decide = q(root).getByTestId("detail-decide");
  expect(decide).toHaveTextContent("答えが要る問いはありません。");
  expect(decide).not.toHaveTextContent("新しい問い");
  expect(decide).not.toHaveTextContent("記録済みの問い");
  expect(requests.every((r) => r.method === "GET")).toBe(true);
});

it("計画の問いへの回答が記録され課題の版が進むと、詳細の再読み込みで回答済みの問いを外す", async () => {
  let detail = structuredDetail();
  const { root } = await open(detail, {
    extra: {
      [`${BASE}/challenges/C-1`]: () => new Response(JSON.stringify(detail)),
    },
  });
  await q(root).findByText("新しい問い");
  expect(q(root).getByTestId("detail-decide")).toHaveTextContent("新しい問い");
  detail = structuredDetail("awaiting_plan_approval", [answered, answered]);
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() =>
    expect(q(root).getByTestId("detail-decide")).not.toHaveTextContent(
      "新しい問い",
    ),
  );
});

// 関係の節（#1571）。目標は見出しの横に文だけ、図は前提の課題・この課題・この課題を待つ課題。
const goal = (id: string, statement: string, status = "active") => ({
  created_at: "",
  due_date: null,
  id,
  statement,
  status,
  updated_at: "",
  withdraw_reason: null,
  withdrawn_at: null,
});
const treeDep = (id: string, title: string) => ({
  ...rel(id, title),
  satisfied: false,
});

it("#1571: 目標・前提・待つ課題があると、見出しの横に目標の文、図に前提とこの課題を待つ課題が出て、押すとその課題の詳細へ移る", async () => {
  const { root } = await open(
    show({
      goals: [goal("G-1", "外部の依存を減らす")],
      challenge: {
        dependents: ["C-2"],
      },
      tree: { dependencies: [treeDep("C-5", "ビルドの高速化")] },
    }),
  );
  const r = q(root).getByTestId("detail-relation");
  expect(within(r).getByRole("heading", { name: /関係/ })).toHaveTextContent(
    "外部の依存を減らす",
  );
  const before = within(within(r).getByTestId("relation-before"));
  expect(before.getByRole("link")).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-5",
  );
  // 前提の題名と状態の語は詳細の応答（tree.dependencies）から取り、課題の一覧に頼らない
  expect(before.getByRole("link")).toHaveTextContent("ビルドの高速化");
  expect(before.getByText("進行中")).toBeInTheDocument();
  const after = within(r).getByTestId("relation-after");
  expect(within(after).getByRole("link")).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-2",
  );
  expect(within(r).getByTestId("relation-self")).toBeInTheDocument();
});

it("#1571: 目標だけがあるとき、見出しと目標だけを出し、図は出さない", async () => {
  const { root } = await open(
    show({ goals: [goal("G-1", "外部の依存を減らす")] }),
  );
  const r = q(root).getByTestId("detail-relation");
  expect(r).toHaveTextContent("外部の依存を減らす");
  expect(within(r).queryByTestId("relation-figure")).toBeNull();
});

it("#1571: 目標が無く、前提だけがあるとき、見出しの横は空で、図は出る", async () => {
  const { root } = await open(
    show({ tree: { dependencies: [treeDep("C-5", "ビルドの高速化")] } }),
  );
  const r = q(root).getByTestId("detail-relation");
  expect(within(r).queryByTestId("relation-goal")).toBeNull();
  expect(within(r).getByTestId("relation-figure")).toBeInTheDocument();
});

it("#1662: 親の課題がある課題の詳細の関係の節に、親の課題の題名と状態が出て、押すと親の課題の詳細へ移る", async () => {
  const { root } = await open(
    show({ tree: { parent: rel("C-8", "配信の作り直し", "計画の承認待ち") } }),
  );
  const r = q(root).getByTestId("detail-relation");
  const parent = within(within(r).getByTestId("relation-parent"));
  expect(parent.getByText("親の課題")).toBeInTheDocument();
  expect(parent.getByRole("link", { name: "配信の作り直し" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-8",
  );
  expect(parent.getByText("計画の承認待ち")).toBeInTheDocument();
  // 前提も待つ課題も無ければ、前提 → この課題 → 待つ課題 の図は出さない
  expect(within(r).queryByTestId("relation-figure")).toBeNull();
  expect(within(r).queryByTestId("relation-children")).toBeNull();
});

it("#1662: 子の課題がある課題の詳細の関係の節に、子の課題がすべて出て、押すとその子の課題の詳細へ移る", async () => {
  const { root } = await open(
    show({
      tree: {
        children: [
          rel("C-9", "画面の直し", "進行中"),
          rel("C-10", "API の直し", "完了"),
        ],
      },
    }),
  );
  const r = q(root).getByTestId("detail-relation");
  const children = within(within(r).getByTestId("relation-children"));
  expect(children.getByText("子の課題")).toBeInTheDocument();
  expect(children.getByRole("link", { name: "画面の直し" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-9",
  );
  expect(children.getByRole("link", { name: "API の直し" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-10",
  );
  expect(children.getByText("進行中")).toBeInTheDocument();
  expect(children.getByText("完了")).toBeInTheDocument();
  expect(within(r).queryByTestId("relation-parent")).toBeNull();
});

it("#1662: 親子が無い課題の関係の節には、親の課題・子の課題の行を出さない", async () => {
  const { root } = await open(
    show({ tree: { dependencies: [treeDep("C-5", "ビルドの高速化")] } }),
  );
  const r = q(root).getByTestId("detail-relation");
  expect(within(r).queryByTestId("relation-parent")).toBeNull();
  expect(within(r).queryByTestId("relation-children")).toBeNull();
  expect(within(r).queryByText("親の課題")).toBeNull();
  expect(within(r).queryByText("子の課題")).toBeNull();
});

it("#1571: 取り下げた目標は出さず、目標・前提・待つ課題のどれも無ければ節を出さない", async () => {
  const { root } = await open(
    show({ goals: [goal("G-9", "古い方針", "withdrawn")] }),
  );
  expect(q(root).queryByTestId("detail-relation")).toBeNull();
});

it("回答済みの計画の問いを「決めた問いと回答」に出す（未回答の問いは出さない）", async () => {
  const { root } = await open(structuredDetail());
  await q(root).findByText("新しい問い");
  const answers = q(root).getByTestId("detail-answers");
  expect(answers).toHaveTextContent("記録済みの問い");
  expect(answers).toHaveTextContent("回答済み案");
  expect(answers).toHaveTextContent("推奨どおり");
  expect(answers).not.toHaveTextContent("新しい問い");
  expect(answers).not.toHaveTextContent("古い問い");
});

it("#1574: 課題の詳細の頭の計画の承認にも「却下」があり、理由と版を送って却下した旨が残る。提案には出ない", async () => {
  const planSummary = {
    approval: { ...summary.approval, kind: "plan", version: 4 },
  };
  const needs = (source: string) => ({
    unreadable_workspaces: [],
    workspaces: [
      {
        name: "alpha",
        needs_human: {
          ...emptyStatus.needs_human,
          challenges: [
            {
              id: "C-1",
              title: "請求の集計を直す",
              status: "awaiting_plan_approval",
              source,
              proposal: source === "issue",
            },
          ],
        },
      },
    ],
  });
  const detail = show({ actions: ["approve_plan"] });
  const extra = (source: string) => ({
    "/api/v1/needs-human": needs(source),
    [`${BASE}/challenges/C-1/approval`]: planSummary,
    [`POST ${BASE}/challenges/C-1/reject`]: {
      cycle: { reason: "started", started: true },
      running_releases: [],
      withdrawn_releases: [],
      notice: operationNotice("「請求の集計を直す」の計画を却下しました。"),
    },
  });
  const { root, requests } = await open(detail, { extra: extra("chat") });
  fireEvent.change(
    await q(root).findByRole("textbox", { name: "却下の理由" }),
    { target: { value: "別の方針にする" } },
  );
  fireEvent.click(q(root).getByRole("button", { name: "却下" }));
  expect(await screen.findByTestId("operation-text")).toHaveTextContent(
    "計画を却下しました。",
  );
  expect(
    JSON.parse(
      requests.find(
        (r) => r.method === "POST" && r.url === `${BASE}/challenges/C-1/reject`,
      )?.body ?? "",
    ),
  ).toEqual({ version: 4, reason: "別の方針にする" });

  cleanup();
  const again = await open(detail, { extra: extra("issue") });
  await q(again.root).findByRole("button", { name: "採用" });
  expect(q(again.root).queryByRole("button", { name: "却下" })).toBeNull();
});

it("#1649: 課題の詳細の頭の改修の提案には「却下」もあり、理由と版を送って却下できる。コマンドの案内は出ない", async () => {
  const needs = (source: string) => ({
    unreadable_workspaces: [],
    workspaces: [
      {
        name: "alpha",
        needs_human: {
          ...emptyStatus.needs_human,
          challenges: [
            {
              id: "C-1",
              title: "請求の集計を直す",
              status: "awaiting_plan_approval",
              source,
              proposal: true,
            },
          ],
        },
      },
    ],
  });
  const extra = (source: string) => ({
    "/api/v1/needs-human": needs(source),
    [`${BASE}/challenges/C-1/approval`]: {
      approval: { ...summary.approval, kind: "plan", version: 4 },
    },
    [`POST ${BASE}/challenges/C-1/reject`]: {
      cycle: { reason: "started", started: true },
      running_releases: [],
      withdrawn_releases: [],
      notice: operationNotice("「請求の集計を直す」の計画を却下しました。"),
    },
  });
  const detail = show({ actions: ["approve_plan"] });
  const { root, requests } = await open(detail, {
    extra: extra("improvement"),
  });
  await q(root).findByRole("button", { name: "採用" });
  expect(q(root).getByRole("button", { name: "見送り" })).toBeInTheDocument();
  fireEvent.change(
    await q(root).findByRole("textbox", { name: "却下の理由" }),
    { target: { value: "もう要らない" } },
  );
  fireEvent.click(q(root).getByRole("button", { name: "却下" }));
  expect(await screen.findByTestId("operation-text")).toHaveTextContent(
    "計画を却下しました。",
  );
  expect(
    JSON.parse(
      requests.find(
        (r) => r.method === "POST" && r.url === `${BASE}/challenges/C-1/reject`,
      )?.body ?? "",
    ),
  ).toEqual({ version: 4, reason: "もう要らない" });
  hasNoCommandGuide(root);
});

it("#1575: 課題の詳細の頭の提案には「採用」と「見送り」があり、理由と版を送って見送った旨が残る。提案でなければ「見送り」は出ない", async () => {
  const needs = (source: string) => ({
    unreadable_workspaces: [],
    workspaces: [
      {
        name: "alpha",
        needs_human: {
          ...emptyStatus.needs_human,
          challenges: [
            {
              id: "C-1",
              title: "請求の集計を直す",
              status: "awaiting_plan_approval",
              source,
              proposal: source === "issue",
            },
          ],
        },
      },
    ],
  });
  const detail = show({ actions: ["approve_plan"] });
  const extra = (source: string) => ({
    "/api/v1/needs-human": needs(source),
    [`${BASE}/challenges/C-1/approval`]: {
      approval: { ...summary.approval, kind: "plan", version: 4 },
    },
    [`POST ${BASE}/challenges/C-1/pass`]: {
      notice: operationNotice("「請求の集計を直す」の提案を見送りました。"),
    },
  });
  const { root, requests } = await open(detail, { extra: extra("issue") });
  fireEvent.change(
    await q(root).findByRole("textbox", { name: "見送りの理由（任意）" }),
    { target: { value: "いまはやらない" } },
  );
  expect(q(root).getByRole("button", { name: "採用" })).toBeEnabled();
  fireEvent.click(q(root).getByRole("button", { name: "見送り" }));
  expect(await screen.findByTestId("operation-text")).toHaveTextContent(
    "を見送りました。",
  );
  expect(
    JSON.parse(
      requests.find(
        (r) => r.method === "POST" && r.url === `${BASE}/challenges/C-1/pass`,
      )?.body ?? "",
    ),
  ).toEqual({ version: 4, reason: "いまはやらない" });

  cleanup();
  const again = await open(detail, { extra: extra("chat") });
  await q(again.root).findByRole("button", { name: "承認" });
  expect(q(again.root).queryByRole("button", { name: "見送り" })).toBeNull();
});

it("課題の詳細の頭で提案を「採用」すると、応答の知らせの文が右下の知らせに出て、判断の箱の中には結果の文が残らない", async () => {
  const detail = show({ actions: ["approve_plan"] });
  const { root, requests } = await open(detail, {
    extra: {
      "/api/v1/needs-human": {
        unreadable_workspaces: [],
        workspaces: [
          {
            name: "alpha",
            needs_human: {
              ...emptyStatus.needs_human,
              challenges: [
                {
                  id: "C-1",
                  title: "請求の集計を直す",
                  status: "awaiting_plan_approval",
                  source: "issue",
                  proposal: true,
                },
              ],
            },
          },
        ],
      },
      [`${BASE}/challenges/C-1/approval`]: {
        approval: { ...summary.approval, kind: "plan", version: 4 },
      },
      [`POST ${BASE}/challenges/C-1/approve`]: {
        cycle: { reason: "started", started: true },
        notice: operationNotice(
          "「請求の集計を直す」の提案を採用しました。",
          "実装を始めます。",
        ),
      },
    },
  });
  fireEvent.click(await q(root).findByRole("button", { name: "採用" }));
  expect(await screen.findByTestId("operation-text")).toHaveTextContent(
    "「請求の集計を直す」の提案を採用しました。実装を始めます。",
  );
  expect(q(root).queryByTestId("operation-text")).toBeNull();
  expect(
    requests.find(
      (r) => r.method === "POST" && r.url === `${BASE}/challenges/C-1/approve`,
    )?.body,
  ).toBe('{"version":4}');
});

it("#1634: 却下のボタンが無い提案（Issue から来たもの）にだけ「対話の欄で伝える」が出て、押すと提案の却下の下書きが入る。計画・完了の承認・出どころが分からない間は出ない", async () => {
  const needs = (source: string | undefined, proposal: boolean) => ({
    "/api/v1/needs-human": {
      unreadable_workspaces: [],
      workspaces: [
        {
          name: "alpha",
          needs_human: {
            ...emptyStatus.needs_human,
            challenges: [
              {
                id: "C-1",
                title: "請求の集計を直す",
                status: "awaiting_plan_approval",
                ...(source === undefined ? {} : { source }),
                proposal,
              },
            ],
          },
        },
      ],
    },
    [`${BASE}/challenges/C-1/approval`]: {
      approval: { ...summary.approval, kind: "plan", version: 4 },
    },
  });
  const tell = (root: HTMLElement) => q(root).queryByTestId("reject-in-chat");

  const plan = await open(show({ actions: ["approve_plan"] }), {
    extra: needs("chat", false),
  });
  await q(plan.root).findByRole("button", { name: "承認" });
  hasNoCommandGuide(plan.root);
  expect(tell(plan.root)).toBeNull();

  cleanup();
  const improvement = await open(show({ actions: ["approve_plan"] }), {
    extra: needs("improvement", true),
  });
  await q(improvement.root).findByRole("button", { name: "採用" });
  expect(tell(improvement.root)).toBeNull();

  cleanup();
  // 出どころをまだ読めていない間（needs-human に出どころが無い）は出さない。
  const unknown = await open(show({ actions: ["approve_plan"] }), {
    extra: needs(undefined, true),
  });
  await q(unknown.root).findByRole("button", { name: "採用" });
  expect(tell(unknown.root)).toBeNull();

  cleanup();
  const proposal = await open(show({ actions: ["approve_plan"] }), {
    extra: needs("issue", true),
  });
  await q(proposal.root).findByRole("button", { name: "採用" });
  hasNoCommandGuide(proposal.root);
  fireEvent.click(await q(proposal.root).findByTestId("reject-in-chat"));
  await waitFor(() =>
    expect(chatValue()).toBe(
      "「請求の集計を直す」の提案を却下します。\n理由: ",
    ),
  );

  cleanup();
  const done = await open(show({ actions: ["approve_completion"] }));
  hasNoCommandGuide(done.root);
  expect(
    q(done.root).queryByRole("button", { name: /対話の欄で伝える/ }),
  ).toBeNull();
});

// #1458 V6: 課題の詳細の節を試作 v8（challenge.html の .st-qa・.st-scene・.v4-tasks・.v4-map）の形に寄せる。
it("V6: 決めた問いと回答は引用の形（問いは太字、回答、答えた人と日時は補足の灰）で出る", async () => {
  const { root } = await open(
    show({
      holds: [
        hold({
          question: "列の名前はそろえますか",
          answer: "そろえる",
          answered_at: "2026-11-02T00:00:00Z",
        }),
      ],
    }),
  );
  const answers = q(root).getByTestId("detail-answers");
  const item = answers.querySelector("ol.detail-qa > li");
  expect(item?.querySelector(".detail-qa-q")).toHaveTextContent(
    "列の名前はそろえますか",
  );
  expect(item?.querySelector(".detail-qa-a")).toHaveTextContent("そろえる");
  expect(item?.querySelector("small.hint")).not.toBeNull();
});

it("V6: 期待する結果は場面ごとに「現状 → 変更後」の形で、実物は下に添える", async () => {
  const { root } = await open(show({ stages: stagesOf(), pairs: [stagePair] }));
  const pair = q(root)
    .getByTestId("stages-detail")
    .querySelector("[data-pair]");
  expect(pair?.querySelector(".detail-scene-title")).toHaveTextContent(
    "決済の画面",
  );
  const ba = pair?.querySelector(".detail-scene-ba");
  const cells = [...(ba?.children ?? [])].map((c) => c.textContent);
  expect(cells).toEqual(["現状前の見え方", "→", "変更後予想の見え方"]);
  expect(ba?.querySelector('[data-field="after"]')).toHaveClass("after");
  expect(pair?.querySelector('[data-field="actual"]')).toHaveTextContent(
    "実物の見え方",
  );
});

it("V6: 関係の節の状態は札（Tag）で、目標の文は補足の灰で出る。タスクの節の後に置く", async () => {
  const { root } = await open(
    show({
      goals: [goal("G-1", "外部の依存を減らす")],
      tree: {
        tasks: [task({ key: "a", id: "T-1" })],
        dependencies: [treeDep("C-5", "ビルドの高速化")],
      },
    }),
  );
  const r = q(root).getByTestId("detail-relation");
  expect(within(r).getByText("進行中")).toHaveClass("tag");
  expect(within(r).getByText("未解消")).toHaveClass("tag");
  expect(within(r).getByText("未解消")).toHaveAttribute("data-tone", "error");
  expect(r.querySelector(".status-pill")).toBeNull();
  expect(within(r).getByTestId("relation-goal")).toHaveClass("hint");
  expect(
    q(root).getByTestId("detail-tree-view").compareDocumentPosition(r),
  ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});
