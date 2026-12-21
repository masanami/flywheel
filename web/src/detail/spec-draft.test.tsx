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
import type { Hold, ShowCardResponse, SpecDraft } from "../api/types.gen.ts";
import { bodies, show } from "../testing/detailFixture.ts";
import { FakeEventSource, installFakes } from "../testing/fakes.ts";

// 課題の詳細の、下書きづくりの保留の所（#1357）。
// 保留の選択肢（識別と見出し）は core が組み立てて返すので、ここでは仕様の値を持つ保留を偽の応答にする。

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
const PATH = ".flywheel/specs/c-1.md";

const LABELS: Record<string, string> = {
  answer: "推奨のまま進める",
  proceed: "いまの下書きで計画へ進む",
  retry: "やり直す",
  skip: "仕様の文書なしで計画する",
};

const hold = (id: string, p: Partial<Hold> = {}): Hold => ({
  hold_id: id,
  scope: "challenge",
  answer: null,
  answer_option: null,
  answered_at: null,
  answered_by: null,
  answered_channel: null,
  answered_verification: null,
  closed_at: null,
  from_status: "classified",
  from_status_label: "分類済",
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

const specHold = (id: string, options: string[]): Hold =>
  hold(id, {
    check: `check-${id}`,
    question: "仕様の下書きの保留です。",
    options: options.map((o) => ({
      id: o,
      label: LABELS[o] ?? o,
      description: "",
      button: true,
    })),
  });

const QUESTIONS: SpecDraft["questions"] = [
  {
    question: "取り消しは、実行中の処理にも効かせるか",
    options: [{ label: "実行中にも効かせる" }, { label: "待ちの処理だけ" }],
    recommended: 1,
    reason: "Issue の本文が「すぐ止めたい」と書いているため",
    title: null,
    owner_text: null,
    owner_text_unused_reason: null,
  },
  {
    question: "取り消した記録を残すか",
    options: [
      { label: "残さない" },
      { label: "残す" },
      { label: "1 日だけ残す" },
    ],
    recommended: 2,
    reason: "後から調べられるようにするため",
    title: null,
    owner_text: null,
    owner_text_unused_reason: null,
  },
];

const draft = (p: Partial<SpecDraft> = {}): SpecDraft => ({
  answers: [],
  attempts: 1,
  base_path: null,
  hold_id: "H-1",
  hold_reason: "spec_question",
  max_attempts: 3,
  path: PATH,
  questions: QUESTIONS,
  reason: "新しい機能のため",
  repo: "app",
  state: "awaiting_owner",
  ...p,
});

const questionDetail = (
  p: Partial<SpecDraft> = {},
  holds: Hold[] = [specHold("H-1", ["answer", "proceed", "skip"])],
): ShowCardResponse =>
  show({
    actions: ["answer_question"],
    challenge: { status: "awaiting_human", spec_draft: draft(p) },
    holds,
  });

const failedDetail = () =>
  questionDetail({ hold_reason: "spec_failed", questions: [] }, [
    specHold("H-1", ["retry", "proceed", "skip"]),
  ]);

async function open(detail: ShowCardResponse, extra = {}) {
  window.location.hash = "#/a/alpha/challenges/C-1";
  const ctx = installFakes(bodies(detail, extra));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const root = await screen.findByTestId("challenge-detail");
  return { root, ...ctx };
}

// 保留の所（hold-question は、その中の保留の問いの文の要素）
const placesOf = (root: HTMLElement) =>
  within(root)
    .getAllByTestId("hold-question")
    .map((e) => e.closest(".detail-question") as HTMLElement);
const placeOf = (root: HTMLElement) => {
  const [place, ...rest] = placesOf(root);
  if (!place || rest.length > 0) throw new Error("保留の所が 1 つでない");
  return place;
};

const list = (root: HTMLElement) => within(root).getByTestId("spec-questions");
const questionsOf = (root: HTMLElement) =>
  within(list(root)).getAllByTestId("plan-question");
const buttonIds = (root: HTMLElement) =>
  within(root)
    .getAllByTestId("hold-option-button")
    .map((b) => b.closest("li")?.getAttribute("data-option"));

it("AC-374 #1357: 問いの保留では、spec-questions に残った問いの文が出る", async () => {
  const { root } = await open(questionDetail());
  const items = questionsOf(root);
  expect(items).toHaveLength(2);
  expect(items[0]?.textContent).toContain(
    "取り消しは、実行中の処理にも効かせるか",
  );
  expect(items[1]?.textContent).toContain("取り消した記録を残すか");
});

it("AC-375 #1357: spec-questions に、問いごとの選択肢の見出しが並びの順で出る", async () => {
  const { root } = await open(questionDetail());
  const labels = questionsOf(root).map((item) =>
    within(item)
      .getAllByRole("listitem")
      .map((li) => li.textContent?.replace("（推奨）", "")),
  );
  expect(labels).toEqual([
    ["実行中にも効かせる", "待ちの処理だけ"],
    ["残さない", "残す", "1 日だけ残す"],
  ]);
});

it("AC-376 #1357: 推奨の選択肢の見出しの後ろにだけ「（推奨）」が付く", async () => {
  const { root } = await open(questionDetail());
  const texts = questionsOf(root).map((item) =>
    within(item)
      .getAllByRole("listitem")
      .map((li) => li.textContent),
  );
  expect(texts).toEqual([
    ["実行中にも効かせる（推奨）", "待ちの処理だけ"],
    ["残さない", "残す（推奨）", "1 日だけ残す"],
  ]);
});

it("AC-377 #1357: spec-questions に、問いごとの推奨の理由が出る", async () => {
  const { root } = await open(questionDetail());
  const items = questionsOf(root);
  expect(items[0]?.textContent).toContain(
    "推奨の理由: Issue の本文が「すぐ止めたい」と書いているため",
  );
  expect(items[1]?.textContent).toContain(
    "推奨の理由: 後から調べられるようにするため",
  );
});

it("AC-378 #1357: spec-questions の中に、選ぶ入力（ラジオボタン・選択の欄・文の欄）が無い", async () => {
  const { root } = await open(questionDetail());
  expect(list(root).querySelectorAll("input, select, textarea")).toHaveLength(
    0,
  );
  for (const role of ["radio", "checkbox", "combobox", "listbox", "textbox"]) {
    expect(within(list(root)).queryAllByRole(role), role).toHaveLength(0);
  }
  expect(
    list(root).querySelectorAll("[contenteditable], [role=option]"),
  ).toHaveLength(0);
});

it.each([
  ["spec_question", QUESTIONS, ["answer", "proceed", "skip"]],
  ["spec_failed", [], ["retry", "proceed", "skip"]],
  ["spec_attempt_limit", QUESTIONS, ["proceed", "skip"]],
])(
  "AC-379 #1357: 下書きづくりの保留（%s）の所に、下書きの場所が出る",
  async (reason, questions, options) => {
    const { root } = await open(
      questionDetail({ hold_reason: reason, questions }, [
        specHold("H-1", options),
      ]),
    );
    expect(placeOf(root).textContent).toContain(`下書き: ${PATH}`);
  },
);

it("AC-379 #1357: 下書きづくりでない保留だけの課題では、下書きの場所を出さない", async () => {
  const { root } = await open(
    questionDetail({ hold_id: null, hold_reason: null }, [hold("H-9")]),
  );
  expect(placeOf(root).textContent).not.toContain(".flywheel/specs/");
});

it("AC-380 #1357: 問いの保留では、spec-answer-guide に「対話の欄で伝える」が出て、コマンドは出ない。押すと全部の問いの番号と推奨の選択肢の下書きが入る", async () => {
  const { root } = await open(
    questionDetail({}, [
      specHold("H-1", ["answer", "proceed", "skip"]),
      hold("H-2"),
    ]),
  );
  const guide = within(root).getByTestId("spec-answer-guide");
  expect(guide.querySelector("code")).toBeNull();
  expect(root.textContent).not.toContain("flywheel ");
  expect(root.textContent).not.toContain("ターミナル");
  // この保留の「対話の欄で伝える」は 1 つ（保留の一般の下書きは重ねない）。
  expect(
    within(root).getAllByRole("button", { name: /対話の欄で伝える/ }),
  ).toHaveLength(2);
  // 説明の無い前からある保留は、名前が変わらない
  expect(within(guide).getByTestId("spec-draft-tell").textContent).toBe(
    "対話の欄で伝える",
  );
  fireEvent.click(within(guide).getByTestId("spec-draft-tell"));
  const box = (await screen.findByRole("textbox", {
    name: "オーケストレーターへの文",
  })) as HTMLTextAreaElement;
  await waitFor(() =>
    expect(box.value).toMatch(
      /^「.+」の仕様の下書きの問い（H-1）に、次のとおり答えます。\nQ1: .+/,
    ),
  );
  const lines = box.value.split("\n");
  expect(lines).toHaveLength(1 + QUESTIONS.length);
  QUESTIONS.forEach((q, i) =>
    expect(lines[i + 1]).toBe(
      `Q${i + 1}: ${q.options[q.recommended - 1]?.label}`,
    ),
  );
});

it("AC-381 #1357: 失敗の保留では、spec-answer-guide を出さない", async () => {
  const { root } = await open(failedDetail());
  expect(within(root).getByTestId("hold-question")).toBeTruthy();
  expect(within(root).queryByTestId("spec-answer-guide")).toBeNull();
  expect(within(root).queryByTestId("spec-questions")).toBeNull();
});

it("AC-381 #1357: 回数の上限の保留では、残った問いは出すが、spec-answer-guide は出さない", async () => {
  const { root } = await open(
    questionDetail({ hold_reason: "spec_attempt_limit", attempts: 3 }, [
      specHold("H-1", ["proceed", "skip"]),
    ]),
  );
  expect(questionsOf(root)).toHaveLength(2);
  expect(within(root).queryByTestId("spec-answer-guide")).toBeNull();
});

it("AC-384 #1357: 問いの保留の answer のボタンの見出しが「推奨のまま進める」になる", async () => {
  const { root } = await open(questionDetail());
  const button = within(root)
    .getByTestId("hold-options")
    .querySelector('li[data-option="answer"] button');
  expect(button?.textContent).toBe("推奨のまま進める");
});

it("#1791: 問いが 4 問残った下書きの保留では、問いごとに番号・本文・選択肢・推奨・理由が出て、保留の選択肢の名前はボタンに 1 回だけ出る", async () => {
  const four: SpecDraft["questions"] = [
    ...QUESTIONS,
    {
      question: "知らせは誰に送るか",
      options: [{ label: "本人だけ" }, { label: "店舗にも" }],
      recommended: 2,
      reason: "店舗が空きの変わりに気付けるため",
      title: null,
      owner_text: null,
      owner_text_unused_reason: null,
    },
    {
      question: "期限はいつまでか",
      options: [{ label: "前日まで" }, { label: "期限なし" }],
      recommended: 1,
      reason: "課題の説明に期限の指定が無いため",
      title: null,
      owner_text: null,
      owner_text_unused_reason: null,
    },
  ];
  const { root } = await open(questionDetail({ questions: four }));
  const items = questionsOf(root);
  expect(items).toHaveLength(4);
  items.forEach((item, i) => {
    expect(item.textContent).toContain(`問い ${i + 1}:`);
    expect(item.textContent).toContain(`推奨の理由: ${four[i]?.reason}`);
    expect(within(item).getAllByRole("listitem")).toHaveLength(
      four[i]?.options.length ?? -1,
    );
  });
  expect(items[3]?.textContent).toContain("期限はいつまでか");
  // 回答の操作は、保留の選択肢のボタン（名前はボタンに 1 回だけ）。
  expect(buttonIds(root)).toEqual(["answer", "proceed", "skip"]);
  expect(within(root).getAllByText("推奨のまま進める")).toHaveLength(1);
  expect(
    within(root).getByTestId("hold-options").querySelector("b"),
  ).toBeNull();
});

it("AC-385 #1357: answer のボタンを押して確かめると、保留の回答の口へ option が answer の本文が送られる", async () => {
  const { root, requests } = await open(questionDetail(), {
    [`POST ${BASE}/challenges/C-1/holds/H-1/answer`]: {
      cycle: { started: true, reason: "started" },
      hold: specHold("H-1", ["answer"]),
    },
  });
  fireEvent.click(
    within(root).getByRole("button", { name: "推奨のまま進める" }),
  );
  fireEvent.click(within(root).getByTestId("hold-confirm-send"));
  await waitFor(() =>
    expect(requests.some((r) => r.method === "POST")).toBe(true),
  );
  const post = requests.find((r) => r.method === "POST");
  expect(post?.url).toBe(`${BASE}/challenges/C-1/holds/H-1/answer`);
  expect(JSON.parse(post?.body ?? "{}")).toEqual({
    check: "check-H-1",
    option: "answer",
  });
});

it("AC-386 #1357: spec_question の保留では、answer・proceed・skip のボタンが出る", async () => {
  const { root } = await open(questionDetail());
  expect(buttonIds(root)).toEqual(["answer", "proceed", "skip"]);
});

it("AC-387 #1357: attempts が 1 の spec_failed の保留では、retry・proceed・skip のボタンが出る", async () => {
  const { root } = await open(failedDetail());
  expect(buttonIds(root)).toEqual(["retry", "proceed", "skip"]);
});

it("AC-388 #1357: spec_attempt_limit の保留では、proceed・skip のボタンが出る", async () => {
  const { root } = await open(
    questionDetail({ hold_reason: "spec_attempt_limit", attempts: 3 }, [
      specHold("H-1", ["proceed", "skip"]),
    ]),
  );
  expect(buttonIds(root)).toEqual(["proceed", "skip"]);
});

it("AC-389 #1357: spec-questions は、spec_draft.hold_id と同じ ID の保留の所にだけ出る", async () => {
  const { root } = await open(
    questionDetail({ hold_id: "H-2" }, [
      hold("H-1"),
      specHold("H-2", ["answer", "proceed", "skip"]),
      hold("H-3"),
    ]),
  );
  const frames = placesOf(root);
  expect(frames).toHaveLength(3);
  expect(
    frames.map((f) => within(f).queryAllByTestId("spec-questions").length),
  ).toEqual([0, 1, 0]);
  expect(
    frames.map((f) => within(f).queryAllByTestId("spec-answer-guide").length),
  ).toEqual([0, 1, 0]);
  expect(
    frames.map((f) => f.textContent?.includes(".flywheel/specs/")),
  ).toEqual([false, true, false]);
  expect(within(root).getAllByTestId("spec-questions")).toHaveLength(1);
});

it("#1357: 下書きづくりの記録が無い課題の保留には、下書きの問いも場所も案内も出ない", async () => {
  const { root } = await open(
    show({ actions: ["answer_question"], holds: [hold("H-1")] }),
  );
  expect(within(root).getByTestId("hold-question")).toBeTruthy();
  expect(within(root).queryByTestId("spec-questions")).toBeNull();
  expect(within(root).queryByTestId("spec-answer-guide")).toBeNull();
  expect(root.textContent).not.toContain(".flywheel/specs/");
});

it("#1357: 答えの by に知らない値を持つ記録でも、画面は誤りにならない", async () => {
  const { root } = await open(
    questionDetail({
      answers: [
        {
          kind: "answer",
          attempt: 1,
          question: "前の問い",
          title: null,
          choice_name: null,
          choice_effect: null,
          answer: "前の答え",
          by: "supervisor",
          basis: [{ path: "docs/a.md", locator: "L1" }],
        },
      ],
    }),
  );
  expect(questionsOf(root)).toHaveLength(2);
});

it.each([
  ["spec_question", "H-3", "answer", "chk-3"],
  ["spec_attempt_limit", "H-4", "proceed", "chk-4"],
] as const)(
  "下書きの2問を読んで保留単位で1回だけ回答する（%s）",
  async (hold_reason, hold_id, option, check) => {
    const questions = QUESTIONS.map((q, i) => ({
      ...q,
      recommended: i === 0 ? 2 : 1,
    }));
    const h = { ...specHold(hold_id, [option]), check };
    const url = `${BASE}/challenges/C-1/holds/${hold_id}/answer`;
    const { root, requests } = await open(
      questionDetail({ hold_reason, hold_id, questions }, [h]),
      { [`POST ${url}`]: { hold: h, cycle: { started: false } } },
    );
    expect(within(list(root)).queryByRole("button")).toBeNull();
    expect(questionsOf(root)).toHaveLength(2);
    questionsOf(root).forEach((item, i) => {
      const q = questions[i];
      expect(item.textContent).toContain(q?.question);
      expect(item.textContent).toContain(q?.reason);
      expect(item.textContent).not.toContain(questions[1 - i]?.reason);
      expect(
        within(item)
          .getAllByRole("listitem")
          .map((li) => li.textContent),
      ).toEqual(
        q?.options.map(
          (o, j) => o.label + (j + 1 === q.recommended ? "（推奨）" : ""),
        ),
      );
    });
    fireEvent.click(within(root).getByRole("button", { name: LABELS[option] }));
    await act(async () => {
      fireEvent.click(within(root).getByTestId("hold-confirm-send"));
    });
    const posts = requests.filter((r) => r.method === "POST");
    expect(posts).toHaveLength(1);
    expect(posts[0]?.url).toBe(url);
    expect(JSON.parse(posts[0]?.body ?? "{}")).toEqual({ option, check });
  },
);

const explainedHold = (id: string): Hold => ({
  ...specHold(id, ["answer", "proceed", "skip"]),
  explanation: {
    version: 1,
    source: "prepared",
    prepared_reason: "用意した文を出しています",
    title: "取り消しの範囲（ほか1問）",
    happened: "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。",
    assessment: "",
    recommendation: null,
    options: [],
  },
});

it("説明を持つ下書きの問いの保留は、課題の詳細でも同じ部品で出て、ほかの保留向けの部品や古い見せ方には流れない", async () => {
  const { root } = await open(questionDetail({}, [explainedHold("H-1")]));
  const spec = within(root).getByTestId("spec-hold");
  // 見出しは保存した値をそのまま出す（問いの一覧の取得に頼らない）
  expect(within(root).getByTestId("spec-hold-heading")).toHaveTextContent(
    "取り消しの範囲（ほか1問）",
  );
  expect(spec).toHaveTextContent(
    "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。",
  );
  const items = within(spec).getAllByTestId("spec-hold-question");
  expect(items).toHaveLength(2);
  // 読む文が無い問いは全文のまま
  expect(
    within(items[0] as HTMLElement).getByTestId("spec-hold-full-question"),
  ).toHaveTextContent("取り消しは、実行中の処理にも効かせるか");
  expect(within(root).queryByTestId("explained-hold")).toBeNull();
  expect(within(root).queryByTestId("spec-questions")).toBeNull();
  // 下書きの場所と保留の番号は、はじめは閉じた「詳しい記録」の中だけ
  expect(spec.textContent).not.toContain(PATH);
  expect(within(root).queryByTestId("hold-id")).toBeNull();
  expect(within(spec).queryByTestId("explained-record-body")).toBeNull();
});

// 保存された見出しの決まり（docs/features/spec-draft-questions.md 要件 3）の 5 つの場合。課題の詳細は保存された見出しをそのまま同じ文で出す。
const FIXED_SPEC_HEADING = "仕様の下書きに残った問いにどう答えるか";
it.each([
  ["1 件", "取り消しの範囲"],
  ["複数件", "取り消しの範囲（ほか2問）"],
  ["1 件目の題名が無い", FIXED_SPEC_HEADING],
  ["全体が 60 字ちょうど", `${"あ".repeat(54)}（ほか1問）`],
  ["1 字超過", FIXED_SPEC_HEADING],
])(
  "下書きの保留の見出し（%s）は、保存された見出しがそのまま同じ文で出る",
  async (_name, heading) => {
    const h: Hold = {
      ...explainedHold("H-1"),
      explanation: {
        ...(explainedHold("H-1").explanation as NonNullable<
          Hold["explanation"]
        >),
        title: heading,
      },
    };
    const { root } = await open(questionDetail({}, [h]));
    expect(within(root).getByTestId("spec-hold-heading").textContent).toBe(
      heading,
    );
  },
);

it("課題の詳細でも、問いごとに選んで 1 回の要求で答えられる（items に全問の番号）", async () => {
  const h: Hold = { ...explainedHold("H-1"), check: "chk-1" };
  const url = `${BASE}/challenges/C-1/holds/H-1/answer`;
  const { root, requests } = await open(questionDetail({}, [h]), {
    [`POST ${url}`]: { hold: h, cycle: { started: false } },
  });
  const spec = within(root).getByTestId("spec-hold");
  // 問いごとに選べる保留のボタンの名前は「対話の欄で答える」
  expect(within(spec).getByTestId("spec-draft-tell").textContent).toBe(
    "対話の欄で答える",
  );
  expect(within(spec).queryByText("対話の欄で伝える")).toBeNull();
  const radios = () =>
    within(spec).getAllByTestId("spec-hold-choice") as HTMLInputElement[];
  // おすすめは Q1 が 1 番目・Q2 が 2 番目。Q2 を 1 番目へ選び直す。
  expect(radios().map((r) => r.checked)).toEqual([
    true,
    false,
    false,
    true,
    false,
  ]);
  fireEvent.click(radios()[2] as HTMLElement);
  fireEvent.click(within(spec).getByTestId("spec-answer-selected"));
  await act(async () => {
    fireEvent.click(within(spec).getByTestId("hold-confirm-send"));
  });
  const posts = requests.filter((r) => r.method === "POST" && r.url === url);
  expect(posts).toHaveLength(1);
  expect(JSON.parse(posts[0]?.body ?? "{}")).toEqual({
    option: "answer",
    check: "chk-1",
    items: [
      { question: 1, choice: 1 },
      { question: 2, choice: 1 },
    ],
  });
});

// 回数の上限の保留（core が保存する実際の文）。選択肢は answer・skip の 2 つ。
const LIMIT_HAPPENED =
  "下書きづくりの回数の上限に達しました。次の 2 件に答えると、いまの下書きと答えを合わせて計画へ進みます。下書きは書き直しません。";
const LIMIT_EFFECT =
  "問いに、選んだ答え（選ばなければおすすめ）のとおり答えます。下書きは書き直さず、いまの下書きと答えを合わせて計画へ進みます";
const NORMAL_EFFECT =
  "問いに、おすすめのとおり答えます。答えを入れて仕様の下書きを書き直し、計画へ進みます";
const limitHold = (happened: string, effect: string): Hold => ({
  ...specHold("H-1", ["answer", "skip"]),
  check: "chk-1",
  explanation: {
    version: 1,
    source: "prepared",
    prepared_reason: "用意した文を出しています",
    title: "取り消しの範囲（ほか1問）",
    happened,
    assessment: "",
    recommendation: null,
    options: [
      { id: "answer", label: "問いに答える", effect },
      {
        id: "skip",
        label: "仕様の文書なしで計画する",
        effect: "仕様の文書を使わずに、計画を作ります",
      },
    ],
  },
});
const ownerQuestion = (n: number): SpecDraft["questions"][number] => ({
  title: `題名 ${n}`,
  question: `全文の問い ${n}`,
  options: [{ label: `全文の案 ${n}-A` }, { label: `全文の案 ${n}-B` }],
  recommended: 1,
  reason: `全文の理由 ${n}`,
  owner_text_unused_reason: null,
  owner_text: {
    why: `なぜ ${n}`,
    now: `いま ${n}`,
    recommended_reason: `おすすめの理由 ${n}`,
    options: [
      { name: `案 ${n}-A`, effect: `結果 ${n}-A`, decision_change: null },
      { name: `案 ${n}-B`, effect: `結果 ${n}-B`, decision_change: null },
    ],
  },
});

it("回数の上限の保留（answer・skip）は課題の詳細でも、問いの中身が読め、「いまの下書きで計画へ進む」が出ず、選び直した答えが 1 回で送られる", async () => {
  const h = limitHold(LIMIT_HAPPENED, LIMIT_EFFECT);
  const url = `${BASE}/challenges/C-1/holds/H-1/answer`;
  const { root, requests } = await open(
    questionDetail(
      {
        hold_reason: "spec_attempt_limit",
        attempts: 3,
        questions: [ownerQuestion(1), ownerQuestion(2)],
      },
      [h],
    ),
    { [`POST ${url}`]: { hold: h, cycle: { started: false } } },
  );
  const spec = within(root).getByTestId("spec-hold");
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
  const radios = within(spec).getAllByTestId(
    "spec-hold-choice",
  ) as HTMLInputElement[];
  fireEvent.click(radios[3] as HTMLElement);
  fireEvent.click(within(spec).getByTestId("spec-answer-selected"));
  const send = within(spec).getByTestId("hold-confirm-send");
  await act(async () => {
    fireEvent.click(send);
  });
  const posts = requests.filter((r) => r.method === "POST" && r.url === url);
  expect(posts).toHaveLength(1);
  expect(JSON.parse(posts[0]?.body ?? "{}")).toEqual({
    option: "answer",
    check: "chk-1",
    items: [
      { question: 1, choice: 1 },
      { question: 2, choice: 2 },
    ],
  });
});

it.each([
  [
    "上限に達していない保留",
    NORMAL_EFFECT,
    "答えを入れて仕様の下書きを書き直し、計画へ進みます",
    "spec_question",
  ],
  [
    "回数の上限の保留",
    LIMIT_EFFECT,
    "下書きは書き直さず、いまの下書きと答えを合わせて計画へ進みます",
    "spec_attempt_limit",
  ],
] as const)(
  "答えるボタンの下の説明は、%s でもそのボタンの答え方とその後だけになる",
  async (_name, effect, after, reason) => {
    const { root } = await open(
      questionDetail(
        {
          hold_reason: reason,
          attempts: reason === "spec_attempt_limit" ? 3 : 1,
          questions: [ownerQuestion(1), ownerQuestion(2)],
        },
        [limitHold("何が起きたか", effect)],
      ),
    );
    const notes = within(root)
      .getByTestId("spec-answer-buttons")
      .querySelectorAll(".hold-option-note");
    expect([...notes].map((n) => n.textContent)).toEqual([
      `どの問いもおすすめで答えます。${after}`,
      `問いごとに選んだ答えで答えます。${after}`,
    ]);
  },
);
