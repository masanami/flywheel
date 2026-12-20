import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { HoldExplanation, SpecDraftQuestion } from "../api/types.gen.ts";
import type { HoldAnswerState } from "./HoldOptions.tsx";
import { SpecDraftHoldBody } from "./SpecDraftHoldBody.tsx";

// 仕様の下書きに残った問いの部品（「あなた待ち」と課題の詳細が同じ部品を使う）。docs/features/spec-draft-questions.md の要件 3。

const stateStub = (): HoldAnswerState => ({
  phaseOf: () => ({ kind: "idle" }),
  failureOf: () => null,
  orphanFailures: [],
  staleChecks: {},
  activeIds: [],
  present: () => () => {},
  answer: vi.fn(async () => {}),
});

const explanation = (happened: string): HoldExplanation => ({
  version: 1,
  source: "prepared",
  prepared_reason: "用意した文を出しています",
  title: "取り消しの範囲（ほか1問）",
  happened,
  assessment: "",
  recommendation: null,
  options: [
    { id: "answer", label: "推奨のまま進める", effect: "推奨で答える" },
    {
      id: "skip",
      label: "仕様の文書なしで計画する",
      effect: "文書なしで計画する",
    },
  ],
});

const withText = (
  n: number,
  p: Partial<SpecDraftQuestion> = {},
): SpecDraftQuestion => ({
  title: `題名 ${n}`,
  question: `全文の問い ${n}（決定 15 と browse.go に関わる）`,
  options: [{ label: `全文の案 ${n}-A` }, { label: `全文の案 ${n}-B` }],
  recommended: 2,
  reason: `全文の理由 ${n}`,
  owner_text_unused_reason: null,
  owner_text: {
    why: `なぜ ${n}`,
    now: `いま ${n}`,
    recommended_reason: `おすすめの理由 ${n}`,
    options: [
      { name: `案 ${n}-A`, effect: `結果 ${n}-A`, decision_change: null },
      {
        name: `案 ${n}-B`,
        effect: `結果 ${n}-B`,
        decision_change: `取り消しは待ちだけ、から全部へ変わります ${n}`,
      },
    ],
  },
  ...p,
});

const hold = (
  happened = "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。",
) => ({
  hold_id: "H-7",
  check: "chk",
  question:
    "仕様の下書きに、決めないと進まない問いが 2 件残りました。下書き: .flywheel/specs/c-1.md",
  supervisor_findings: null,
  supervisor_recommendation: null,
  explanation: explanation(happened),
  options: ["answer", "skip"].map((id) => ({
    id,
    label: id,
    description: "",
    button: true,
  })),
});

const renderBody = (questions: SpecDraftQuestion[], happened?: string) =>
  render(
    <SpecDraftHoldBody
      hold={hold(happened)}
      questions={questions}
      state={stateStub()}
      draft="d"
    />,
  );

const root = () => screen.getByTestId("spec-hold");

it.each([1, 2, 10])(
  "問い %i 件: 何が起きたか → 問いを番号順に → 答えるボタン → 詳しい記録の順で出る",
  (n) => {
    renderBody(Array.from({ length: n }, (_, i) => withText(i + 1)));
    const items = within(root()).getAllByTestId("spec-hold-question");
    expect(items).toHaveLength(n);
    expect(items.map((li) => li.getAttribute("data-number"))).toEqual(
      Array.from({ length: n }, (_, i) => String(i + 1)),
    );
    // 全体の順
    const order = [
      "spec-hold-happened",
      "spec-hold-questions",
      "now-answer-hold",
      "explained-record",
    ].map((id) =>
      [...root().querySelectorAll("*")].indexOf(within(root()).getByTestId(id)),
    );
    expect([...order].sort((a, b) => a - b)).toEqual(order);
    // 1 件の中の順: 題名 → なぜ → いま → 選択肢 → おすすめの理由
    const first = within(items[0] as HTMLElement);
    expect(first.getByTestId("spec-hold-title")).toHaveTextContent("1. 題名 1");
    const labels = [
      ...(items[0] as HTMLElement).querySelectorAll("dt, h5"),
    ].map((e) => e.textContent);
    expect(labels).toEqual([
      "なぜ決めるか",
      "いまどうなっているか",
      "選択肢",
      "おすすめの理由",
    ]);
    expect(first.getByTestId("spec-hold-why")).toHaveTextContent("なぜ 1");
    expect(first.getByTestId("spec-hold-now")).toHaveTextContent("いま 1");
    expect(first.getByTestId("spec-hold-reason")).toHaveTextContent(
      "おすすめの理由 1",
    );
  },
);

it("選択肢には短い名前・選ぶとどうなるか・おすすめの印が付き、以前の決定を変える選択肢にだけ「以前の決定が変わります」が付く", () => {
  renderBody([withText(1)]);
  const opts = within(screen.getByTestId("spec-hold-options")).getAllByRole(
    "listitem",
  );
  expect(opts[0]).toHaveTextContent("案 1-A結果 1-A");
  expect(opts[0]).not.toHaveTextContent("おすすめ");
  expect(opts[0]).not.toHaveTextContent("以前の決定が変わります");
  expect(opts[1]).toHaveTextContent("案 1-B（おすすめ）結果 1-B");
  expect(opts[1]).toHaveTextContent(
    "以前の決定が変わります: 取り消しは待ちだけ、から全部へ変わります 1",
  );
});

it("名前や番号を含む全文・下書きの場所・保留の番号は、はじめは閉じた「詳しい記録」にだけ出て、開くと読める", () => {
  renderBody([withText(1), withText(2)]);
  const rec = screen.getByTestId("explained-record");
  const bodyText = (root().textContent ?? "").replace(
    rec.textContent ?? "",
    "",
  );
  for (const bad of [
    "決定 15",
    "browse.go",
    ".flywheel/specs/c-1.md",
    "H-7",
    "全文の案 1-A",
    "全文の理由 1",
  ])
    expect(bodyText).not.toContain(bad);
  expect(screen.queryByTestId("explained-record-body")).toBeNull();
  const toggle = screen.getByTestId("explained-record-toggle");
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(toggle);
  const recText = screen.getByTestId("explained-record-body").textContent ?? "";
  for (const good of [
    "H-7",
    ".flywheel/specs/c-1.md",
    "全文の問い 1（決定 15 と browse.go に関わる）",
    "全文の案 1-A",
    "全文の理由 1",
  ])
    expect(recText).toContain(good);
});

it("読む文が合わない問いだけ、全文を省略なしで改行を保って出し、ほかの問いは変わらない。題名は使う", () => {
  const full = withText(2, {
    owner_text: null,
    owner_text_unused_reason: "なぜ決めるかが長すぎる（250 字）",
    question: "1 行目の全文\n  2 行目の全文 `code`",
    options: [{ label: "案 X\n詳しく" }, { label: "案 Y" }],
    reason: "理由の全文\n続き",
  });
  renderBody([withText(1), full, withText(3)]);
  const items = within(root()).getAllByTestId("spec-hold-question");
  const fullItem = within(items[1] as HTMLElement);
  expect(fullItem.getByTestId("spec-hold-title")).toHaveTextContent(
    "2. 題名 2",
  );
  expect(fullItem.getByTestId("spec-hold-full-question").textContent).toBe(
    "1 行目の全文\n  2 行目の全文 `code`",
  );
  const optionTexts = within(fullItem.getByTestId("spec-hold-options"))
    .getAllByRole("listitem")
    .map((li) => li.textContent);
  expect(optionTexts).toEqual(["案 X\n詳しく", "案 Y（おすすめ）"]);
  expect(fullItem.getByTestId("spec-hold-full-reason").textContent).toBe(
    "理由の全文\n続き",
  );
  expect(fullItem.queryByTestId("spec-hold-why")).toBeNull();
  // ほかの問いは読む文の見せ方のまま
  expect(
    within(items[0] as HTMLElement).getByTestId("spec-hold-why"),
  ).toHaveTextContent("なぜ 1");
  expect(
    within(items[2] as HTMLElement).getByTestId("spec-hold-why"),
  ).toHaveTextContent("なぜ 3");
  // 全文で出す問いは詳しい記録に全文を繰り返さず、使わなかった理由を入れる
  fireEvent.click(screen.getByTestId("explained-record-toggle"));
  const records = screen.getAllByTestId("spec-hold-record-question");
  expect(records[1]).toHaveTextContent("なぜ決めるかが長すぎる（250 字）");
  expect(records[1]).not.toHaveTextContent("1 行目の全文");
});

it("全部が全文で出す問いでも、番号順に出て、ボタンで答えられる", () => {
  const f = (n: number) => withText(n, { owner_text: null, title: null });
  renderBody([f(1), f(2)]);
  const items = within(root()).getAllByTestId("spec-hold-question");
  expect(
    items.map((li) => within(li).getByTestId("spec-hold-title").textContent),
  ).toEqual(["問い 1", "問い 2"]);
  expect(screen.getAllByTestId("hold-option-button")).toHaveLength(2);
});

it("題名だけが合わない問いは「問い 1」のように番号で呼ばれ、読む文はそのまま出る", () => {
  renderBody([withText(1, { title: null })]);
  expect(screen.getByTestId("spec-hold-title")).toHaveTextContent("問い 1");
  expect(screen.getByTestId("spec-hold-why")).toHaveTextContent("なぜ 1");
});

it("AI が一部に答えた後は、残った問いだけが 1 からの番号で並び、AI が決めた件数と読める場所が出る", () => {
  renderBody(
    [withText(3), withText(4)],
    "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。ほかの 3 件は AI が決めました。課題の詳細の「AI が決めたこと」で読めます。",
  );
  expect(screen.getByTestId("spec-hold-happened")).toHaveTextContent(
    "ほかの 3 件は AI が決めました。課題の詳細の「AI が決めたこと」で読めます。",
  );
  expect(
    within(root())
      .getAllByTestId("spec-hold-question")
      .map((li) => li.getAttribute("data-number")),
  ).toEqual(["1", "2"]);
});

it("Markdown やタグの書き方は解釈せず、ふつうの文字のまま出る", () => {
  const md = "<b>太字</b> と [x](y) と **強調**";
  renderBody(
    [
      withText(1, {
        title: md,
        owner_text: {
          why: md,
          now: md,
          recommended_reason: md,
          options: [
            { name: md, effect: md, decision_change: md },
            { name: "B", effect: "e", decision_change: null },
          ],
        },
      }),
    ],
    md,
  );
  expect(root().querySelector("b")?.textContent).not.toBe("太字");
  expect(root().querySelectorAll("a")).toHaveLength(0);
  expect(screen.getByTestId("spec-hold-why").textContent).toBe(md);
  expect(screen.getByTestId("spec-hold-happened").textContent).toBe(md);
  expect(screen.getByTestId("spec-hold-title").textContent).toBe(`1. ${md}`);
});
