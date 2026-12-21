import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it } from "vitest";
import { App } from "../App.tsx";
import type {
  PlanDetail,
  ShowCardResponse,
  SpecDraft,
  SpecDraftAnswer,
} from "../api/types.gen.ts";
import { bodies, show } from "../testing/detailFixture.ts";
import { FakeEventSource, installFakes } from "../testing/fakes.ts";

// 詳細ページを決まった順に並べる節（何を・どこまで → なぜいま → 決めてほしいこと → 計画のタスク → 費用の上限、
// 畳んだ節、AI が決めたこと）の試験。

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  for (const m of document.head.querySelectorAll("meta[name=flywheel-csrf]"))
    m.remove();
  cleanup();
});

const BASE = "/api/v1/workspaces/alpha";
const approvalUrl = `${BASE}/challenges/C-1/approval`;

async function open(
  detail: ShowCardResponse,
  extra: Record<string, unknown> = {},
  hash = "#/a/alpha/challenges/C-1",
) {
  window.location.hash = hash;
  installFakes(bodies(detail, extra));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  return within(await screen.findByTestId("challenge-detail"));
}

const plan = (version: number, over: Partial<PlanDetail> = {}): PlanDetail => ({
  body: `計画の本文 v${version}`,
  brief: null,
  created_at: "2026-11-01T00:00:00Z",
  spec: null,
  tasks: [],
  topics: [],
  version,
  ...over,
});

const question = (number: number, answered: boolean) => ({
  answer: answered
    ? { choice: 1, label: "回答済み案", recommended: true, text: null }
    : null,
  number,
  options: [
    { label: "案一", example: "案一を選ぶと速い" },
    { label: "案二", example: null },
  ],
  question: `問い ${number}`,
  recommended: 1,
});

const topic = (
  title: string,
  decision: string,
  qs: ReturnType<typeof question>[],
) => ({
  title,
  decision,
  questions: qs,
});

const specAnswer = (over: Partial<SpecDraftAnswer>): SpecDraftAnswer => ({
  answer: "答え",
  attempt: 1,
  basis: [],
  by: "supervisor",
  kind: "question",
  question: "問い",
  title: null,
  choice_name: null,
  choice_effect: null,
  ...over,
});

const specDraft = (answers: SpecDraftAnswer[]): SpecDraft => ({
  answers,
  attempts: 1,
  base_path: null,
  hold_id: null,
  hold_reason: null,
  max_attempts: 3,
  path: "docs/spec.md",
  questions: [],
  reason: "",
  repo: "app",
  state: "done",
});

// 承認の要約の API の偽の応答（計画の承認の部品が読む）。
const approval = (planOver: Record<string, unknown> = {}) => ({
  [approvalUrl]: {
    approval: {
      kind: "plan",
      challenge_id: "C-1",
      title: "請求の集計を直す",
      version: 1,
      plan: {
        body: "",
        brief: null,
        budget_limit_reason: null,
        budget_limit_usd: null,
        budget_usd: null,
        has_source_binding: false,
        issue_repo: null,
        request_differences: null,
        request_summary: null,
        source_issue_scope: null,
        summary: null,
        tasks: [],
        topics: [],
        uses_integration: null,
        version: 1,
        ...planOver,
      },
      spec_draft_answers: [],
      stages: {},
      pairs: [],
      tasks: [],
    },
  },
});

const awaiting = (over: Parameters<typeof show>[0] = {}) =>
  show({
    actions: ["approve_plan"],
    challenge: { status: "awaiting_plan_approval" },
    ...over,
  });

const position = (a: HTMLElement, b: HTMLElement) =>
  a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING;

it("計画の承認待ち: 判断の箱の下に、何を・なぜ → 決めてほしいこと → タスク → 費用の上限が開いたまま、続けて畳んだ節がこの順で出る", async () => {
  const root = await open(
    awaiting({
      plans: [
        plan(1, {
          brief: { what: "請求の集計を直す", why: "月次で数字がずれる" },
          topics: [
            topic("集計の方式", "日次で集計する", [question(1, false)]),
            topic("丸めの方式", "切り捨てにする", []),
          ],
        }),
      ],
      tree: { tasks: [], cost_usd: 3, budget_usd: 10 },
      budget: { estimate_usd: 8, limit_reason: "余裕を見た", limit_usd: 12 },
      stages: {
        actual: null,
        expected: null,
        figure: null,
        issues: null,
        issues_answer: null,
        non_goals: ["画面は変えない"],
      },
      tasks: [],
    }),
    approval({ issue_repo: "o/app" }),
  );
  const ids = [
    "detail-judgment",
    "detail-what",
    "detail-why",
    "detail-decide",
    "detail-cost",
    "detail-ai-decisions",
    "stages-detail",
    "detail-non-goals",
    "detail-background",
    "plan-body",
  ];
  const nodes = ids.map((id) => root.getByTestId(id));
  for (const [i, n] of nodes.slice(1).entries())
    expect(position(nodes[i] as HTMLElement, n)).toBeTruthy();
  // 開いたまま（section）と畳んだ節（details・初めは閉じている）
  for (const id of [
    "detail-what",
    "detail-why",
    "detail-decide",
    "detail-cost",
  ])
    expect(root.getByTestId(id).tagName).toBe("SECTION");
  for (const id of [
    "detail-ai-decisions",
    "stages-detail",
    "detail-non-goals",
    "plan-body",
  ])
    expect(root.getByTestId(id)).not.toHaveAttribute("open");
  // 計画があるので背景も畳む
  expect(root.getByTestId("detail-background")).not.toHaveAttribute("open");
  // 本文は文字のまま
  expect(root.getByTestId("detail-what")).toHaveTextContent("請求の集計を直す");
  expect(root.getByTestId("detail-why")).toHaveTextContent(
    "月次で数字がずれる",
  );
});

it("決めてほしいこと: 答えが要る問いが付いた論点だけを、題名・決めたこと・問い（選ぶとどうなるか付き）で出し、件数に旧い形の論点を数えない", async () => {
  const topics = [
    topic("集計の方式", "日次で集計する", [
      question(1, false),
      question(2, true),
    ]),
    topic("丸めの方式", "切り捨てにする", []),
  ];
  const root = await open(
    awaiting({
      plans: [plan(1, { topics })],
      stages: {
        actual: null,
        expected: null,
        figure: null,
        issues: [{ question: "旧い形の論点", options: [], recommended: 0 }],
        issues_answer: null,
        non_goals: null,
      },
    }),
    approval({ topics }),
  );
  const decide = root.getByTestId("detail-decide");
  const shown = within(decide).getAllByTestId("decide-topic");
  expect(shown).toHaveLength(1);
  expect(shown[0]).toHaveTextContent("集計の方式");
  expect(shown[0]).toHaveTextContent("日次で集計する");
  expect(shown[0]).toHaveTextContent("問い 1");
  expect(shown[0]).toHaveTextContent("案一を選ぶと速い");
  expect(shown[0]).not.toHaveTextContent("問い 2");
  expect(decide).not.toHaveTextContent("丸めの方式");
  // 旧い形の論点はいまと同じに出る
  expect(decide).toHaveTextContent("旧い形の論点");
  // 判断の箱の件数は、答えが要る問いの数（旧い形は数えない）
  expect(
    await root.findByTestId("plan-panel-question-count"),
  ).toHaveTextContent("1 件");
});

it("決めてほしいこと: 承認待ちで答えが要る問いが無ければ、無い旨を出す。承認待ちでなければ節を出さない", async () => {
  const none = await open(awaiting({ plans: [plan(1)] }));
  expect(none.getByTestId("detail-decide")).toHaveTextContent(
    "答えが要る問いはありません。",
  );
  cleanup();
  const other = await open(
    show({
      challenge: { status: "in_progress" },
      plans: [plan(1, { topics: [topic("t", "d", [question(1, false)])] })],
    }),
  );
  expect(other.queryByTestId("detail-decide")).toBeNull();
});

it("何を・どこまで: 承認の本文の無い計画では計画の要旨（承認待ちなら承認の要約の要旨）を出し、なぜいまは出さない", async () => {
  const root = await open(
    awaiting({ plans: [plan(1, { body: "本文だけ" })] }),
    approval({ summary: "要旨の文", issue_repo: null }),
  );
  expect(await root.findByText("要旨の文")).toBeInTheDocument();
  expect(root.getByTestId("detail-what")).toHaveTextContent("要旨の文");
  expect(root.queryByTestId("detail-why")).toBeNull();
  cleanup();
  const plain = await open(show({ plans: [plan(1, { body: "本文だけ" })] }));
  expect(plain.getByTestId("detail-what")).toHaveTextContent("本文だけ");
  expect(plain.queryByTestId("detail-why")).toBeNull();
});

it("費用の上限: 作り直しの間は、承認を待つ版の上限・見込み・理由を出す（承認済みの前の版の値は出さない）。Issue の作成先と取り込み元の範囲も出る", async () => {
  const root = await open(
    awaiting({
      plans: [plan(1), plan(2)],
      // tree は承認済みの前の版の値、budget は承認を待つ版の値（core の loadChallengeDetailBudget）
      tree: { cost_usd: 62, budget_usd: 50 },
      budget: { estimate_usd: 120, limit_reason: "調査が要る", limit_usd: 150 },
      source_binding: {
        external_key: "o/app#9",
        url: "https://github.com/o/app/issues/9",
      } as ShowCardResponse["source_binding"],
      // 承認済みの前の版の範囲は全部（null）。承認を待つ版は一部だけ（承認の要約）。
      challenge: { spec_cost_usd: 0.4, source_issue_scope: null },
    }),
    approval({
      issue_repo: "o/app",
      version: 2,
      source_issue_scope: "partial",
      has_source_binding: true,
    }),
  );
  const cost = root.getByTestId("detail-cost");
  expect(within(cost).getByTestId("cost-limit")).toHaveTextContent(
    /上限\s*150 USD/,
  );
  expect(cost).not.toHaveTextContent(/(^|\D)50 USD/);
  expect(within(cost).getByTestId("cost-estimate")).toHaveTextContent(
    /費用の見込み\s*120 USD/,
  );
  expect(within(cost).getByTestId("cost-limit-reason")).toHaveTextContent(
    "調査が要る",
  );
  expect(within(cost).getByTestId("cost-used")).toHaveTextContent(
    /使った額\s*62 USD/,
  );
  expect(within(cost).getByTestId("spec-cost")).toHaveTextContent(/0\.4 USD/);
  expect(await within(cost).findByTestId("cost-issue-repo")).toHaveTextContent(
    "o/app",
  );
  expect(within(cost).getByTestId("cost-source-scope")).toHaveTextContent(
    "一部だけ",
  );
});

it("費用の上限: 値の無い行は出さず、上限が無ければ「未設定」と出す", async () => {
  const root = await open(show());
  const cost = root.getByTestId("detail-cost");
  expect(within(cost).getByTestId("cost-limit")).toHaveTextContent("未設定");
  for (const id of [
    "cost-limit-reason",
    "cost-estimate",
    "cost-issue-repo",
    "cost-source-scope",
  ])
    expect(within(cost).queryByTestId(id)).toBeNull();
});

it("AI が決めたこと: 問いの無い計画の論点を先、スーパーバイザーが答えた下書きの問いを後に並べ、押すと問い・決めたこと・根拠が開く。オーナーの答えは入れない", async () => {
  const longQ = `${"あ".repeat(61)}？`;
  const root = await open(
    show({
      plans: [
        plan(1, {
          topics: [
            topic("丸めの方式", "切り捨てにする", []),
            topic("集計の方式", "日次", [question(1, true)]),
          ],
        }),
      ],
      challenge: {
        spec_draft: specDraft([
          specAnswer({
            question: "保存先はどこにしますか？詳しくは次の文",
            answer: "既定の場所",
            basis: [{ path: "docs/a.md", locator: "§2" }],
          }),
          specAnswer({
            question: "オーナーに聞いた問い。",
            by: "owner",
            answer: "オーナーの答え",
          }),
          specAnswer({ question: longQ, answer: "長い問いの答え" }),
          specAnswer({ kind: "note", question: "", answer: "添え書きの文" }),
        ]),
      },
    }),
  );
  const fold = root.getByTestId("detail-ai-decisions");
  expect(fold).not.toHaveAttribute("open");
  const titles = within(fold)
    .getAllByTestId("ai-decision-title")
    .map((e) => e.textContent);
  expect(titles).toEqual([
    "丸めの方式",
    "保存先はどこにしますか？",
    `${"あ".repeat(60)}…`,
  ]);
  // 親の節を開き、1 件を押すと（details に open が付き）問い・決めたこと・根拠が読める。押す前は閉じている
  fireEvent.click(within(fold).getByText("AI が決めたこと"));
  expect(fold).toHaveAttribute("open");
  const items = within(fold).getAllByTestId("ai-decision");
  for (const item of items) expect(item).not.toHaveAttribute("open");
  expect(items[0]).not.toHaveTextContent("問い:");
  fireEvent.click(
    within(items[1] as HTMLElement).getByTestId("ai-decision-title"),
  );
  expect(items[1]).toHaveAttribute("open");
  expect(items[0]).not.toHaveAttribute("open");
  expect(items[2]).not.toHaveAttribute("open");
  expect(items[1]).toHaveTextContent("保存先はどこにしますか？詳しくは次の文");
  expect(items[1]).toHaveTextContent("既定の場所");
  expect(items[1]).toHaveTextContent("docs/a.md（§2）");
  expect(items[2]).toHaveTextContent(longQ);
  // オーナーの答えと添え書きは AI が決めたことに入れず、決めた問いと回答に出る
  expect(fold).not.toHaveTextContent("オーナーの答え");
  expect(fold).not.toHaveTextContent("添え書きの文");
  const answers = root.getByTestId("detail-answers");
  expect(answers).toHaveTextContent("オーナーの答え");
  expect(answers).toHaveTextContent("添え書きの文");
});

it("AI が決めたこと: 問いの付いていない計画の論点だけで、下書きの答えが無いとき、論点を題名にして開くと決めたことが読める", async () => {
  const root = await open(
    show({
      plans: [
        plan(1, {
          topics: [
            topic("丸めの方式", "切り捨てにする", []),
            topic("集計の方式", "日次", [question(1, false)]),
          ],
        }),
      ],
    }),
  );
  const fold = root.getByTestId("detail-ai-decisions");
  expect(fold).not.toHaveAttribute("open");
  fireEvent.click(within(fold).getByText("AI が決めたこと"));
  expect(fold).toHaveAttribute("open");
  const items = within(fold).getAllByTestId("ai-decision");
  expect(items.map((e) => e.querySelector("summary")?.textContent)).toEqual([
    "丸めの方式",
  ]);
  const item = items[0] as HTMLElement;
  expect(item).not.toHaveAttribute("open");
  fireEvent.click(within(item).getByTestId("ai-decision-title"));
  expect(item).toHaveAttribute("open");
  expect(item).toHaveTextContent("切り捨てにする");
  expect(item).not.toHaveTextContent("問い:");
});

it.each([
  ["計画がまだ無い", []],
  [
    "該当する論点が無い（論点は問い付きだけ）",
    [plan(1, { topics: [topic("t", "d", [question(1, false)])] })],
  ],
])(
  "AI が決めたこと: スーパーバイザーが答えた下書きの問いだけのとき（%s）、問い・決めたこと・根拠を開いて読める",
  async (_name, plans) => {
    const root = await open(
      show({
        plans,
        challenge: {
          spec_draft: specDraft([
            specAnswer({
              question: "保存先はどこにしますか？詳しくは次の文",
              answer: "既定の場所",
              basis: [{ path: "docs/a.md", locator: "§2" }],
            }),
            specAnswer({ question: "二つ目の問い？", answer: "二つ目の答え" }),
          ]),
        },
      }),
    );
    const fold = root.getByTestId("detail-ai-decisions");
    expect(fold).not.toHaveAttribute("open");
    fireEvent.click(within(fold).getByText("AI が決めたこと"));
    expect(fold).toHaveAttribute("open");
    const items = within(fold).getAllByTestId("ai-decision");
    expect(
      within(fold)
        .getAllByTestId("ai-decision-title")
        .map((e) => e.textContent),
    ).toEqual(["保存先はどこにしますか？", "二つ目の問い？"]);
    for (const item of items) expect(item).not.toHaveAttribute("open");
    fireEvent.click(
      within(items[0] as HTMLElement).getByTestId("ai-decision-title"),
    );
    expect(items[0]).toHaveAttribute("open");
    expect(items[1]).not.toHaveAttribute("open");
    expect(items[0]).toHaveTextContent(
      "保存先はどこにしますか？詳しくは次の文",
    );
    expect(items[0]).toHaveTextContent("既定の場所");
    expect(items[0]).toHaveTextContent("docs/a.md（§2）");
  },
);

it.each(["in_progress", "done"])(
  "詳細ページの並び: 状態 %s でも、節が決まった順に並び、畳んだ節は初めは閉じている",
  async (status) => {
    const root = await open(
      show({
        challenge: { status },
        plans: [
          plan(1, { topics: [topic("丸めの方式", "切り捨てにする", [])] }),
        ],
        stages: {
          actual: null,
          expected: [{ after: "後", before: "前", kind: "ui", scene: "場面" }],
          figure: null,
          issues: null,
          issues_answer: null,
          non_goals: ["画面は変えない"],
        },
      }),
    );
    const ids = [
      "detail-judgment",
      "detail-ai-decisions",
      "stages-detail",
      "detail-non-goals",
      "detail-background",
      "plan-body",
    ];
    const nodes = ids.map((id) => root.getByTestId(id));
    for (const [i, n] of nodes.slice(1).entries())
      expect(position(nodes[i] as HTMLElement, n)).toBeTruthy();
    for (const id of ids.slice(1))
      expect(root.getByTestId(id)).not.toHaveAttribute("open");
    expect(root.queryByTestId("detail-decide")).toBeNull();
  },
);

it("AI が決めたこと: 該当が 1 件も無ければ節ごと出さない", async () => {
  const root = await open(
    show({
      plans: [plan(1, { topics: [topic("t", "d", [question(1, false)])] })],
    }),
  );
  expect(root.queryByTestId("detail-ai-decisions")).toBeNull();
});

it("背景: 計画が無い課題では初めから開き、取り込み元・子・Issue の状況は背景の外に出る", async () => {
  const root = await open(
    show({
      source_binding: {
        external_key: "o/app#9",
        url: "https://github.com/o/app/issues/9",
      } as ShowCardResponse["source_binding"],
    }),
  );
  const bg = root.getByTestId("detail-background");
  expect(bg).toHaveAttribute("open");
  expect(bg).toHaveTextContent("説明の本文");
  expect(within(bg).queryByText("上流を開く")).toBeNull();
  expect(root.getByTestId("detail-source")).toHaveTextContent("上流を開く");
});

it("view=plan で来たときは計画の本文を開く", async () => {
  const root = await open(
    show({ plans: [plan(1)] }),
    {},
    "#/a/alpha/challenges/C-1/plan",
  );
  expect(root.getByTestId("plan-body")).toHaveAttribute("open");
});

it("計画の承認待ちの題名の下に、状態の札と種類・影響の札が出る（判断の箱の中には出ない）", async () => {
  const root = await open(awaiting({ plans: [plan(1)] }));
  const tags = root.getByTestId("detail-plan-tags");
  expect(tags).toHaveTextContent("計画の承認");
  expect(
    within(root.getByTestId("detail-judgment")).queryByText("計画の承認"),
  ).toBeNull();
});

it("費用の上限: 承認の要約の版が詳細の最新版と違うときは、その要約の作成先・範囲を出さない", async () => {
  const root = await open(
    awaiting({ plans: [plan(1), plan(2)] }),
    approval({ issue_repo: "o/old", version: 1 }),
  );
  await root.findByTestId("plan-panel-question-count");
  expect(root.getByTestId("detail-cost")).not.toHaveTextContent("o/old");
});

it("費用の上限: 承認待ちでない課題にも、使った額と仕様づくりの額が出る", async () => {
  const root = await open(
    show({ tree: { cost_usd: 7 }, challenge: { spec_cost_usd: 0.4 } }),
  );
  const cost = root.getByTestId("detail-cost");
  expect(within(cost).getByTestId("cost-used")).toHaveTextContent(
    /使った額\s*7 USD/,
  );
  expect(within(cost).getByTestId("spec-cost-section")).toHaveTextContent(
    /0\.4 USD/,
  );
});

it("AI が決めたこと: 題名が記録された下書きの問いはその題名で出て、題名の無い問いは問いの最初の文で出る", async () => {
  const root = await open(
    show({
      plans: [],
      challenge: {
        spec_draft: specDraft([
          specAnswer({
            question: "保存先はどこにしますか？詳しくは次の文",
            title: "保存先の決め方",
            answer: "既定の場所",
          }),
          specAnswer({ question: "二つ目の問い？詳しくは次", answer: "答え" }),
        ]),
      },
    }),
  );
  const fold = root.getByTestId("detail-ai-decisions");
  fireEvent.click(within(fold).getByText("AI が決めたこと"));
  expect(
    within(fold)
      .getAllByTestId("ai-decision-title")
      .map((e) => e.textContent),
  ).toEqual(["保存先の決め方", "二つ目の問い？"]);
  const first = within(fold).getAllByTestId("ai-decision")[0] as HTMLElement;
  fireEvent.click(within(first).getByTestId("ai-decision-title"));
  expect(first).toHaveTextContent("保存先はどこにしますか？詳しくは次の文");
});

// AC-51f8e944: 依頼の要約・違う点の囲み・規模の 1 行は「あなた待ち」の計画の承認の行だけ。詳細ページの判断の箱にも、ページのどこにも出ない。
it("AC-51f8e944: 承認の要約に依頼の要約と違う点があっても、詳細ページには要約・違う点の囲み・規模の 1 行が出ない", async () => {
  const root = await open(
    awaiting({
      plans: [
        plan(1, {
          brief: { what: "請求の集計を直す", why: "月次で数字がずれる" },
          topics: [topic("集計の方式", "日次で集計する", [question(1, false)])],
        }),
      ],
    }),
    approval({
      request_summary: "依頼の要約の文",
      request_differences: [
        { kind: "added", text: "設定の移行が増えた" },
        { kind: "ai_decided", text: "再送は 5 回までにした" },
      ],
      topics: [topic("集計の方式", "日次で集計する", [question(1, false)])],
    }),
  );
  // 承認の要約の読み込みが終わってから見る（箱の件数の行が出る）。
  await root.findByTestId("plan-panel-question-count");
  expect(root.queryByTestId("plan-panel-request-summary")).toBeNull();
  expect(root.queryByTestId("plan-panel-differences")).toBeNull();
  expect(root.queryByTestId("plan-panel-scale-line")).toBeNull();
  const page = screen.getByTestId("challenge-detail");
  expect(page).not.toHaveTextContent("依頼の要約の文");
  expect(page).not.toHaveTextContent("依頼と違う点が");
  expect(page).not.toHaveTextContent("設定の移行が増えた");
});
