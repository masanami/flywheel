import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Hold, HoldExplanation } from "../api/types.gen.ts";
import { AnswerBlock, ExplainedHoldHistory } from "./ExplainedHold.tsx";
import type { HoldAnswerState } from "./HoldOptions.tsx";
import { NONE_TEXT } from "./explanation.ts";

const LOG = Array.from({ length: 200 }, (_, i) => `ログ ${i + 1} 行目`).join(
  "\n",
);
const QUESTION = `main に入れる前の検査が落ちました。\n実行 R-60717 の出力: /tmp/x/out.log\n${LOG}\n操作: fix・rerun・abort から選びます。`;

const explanation = (p: Partial<HoldExplanation> = {}): HoldExplanation => ({
  version: 1,
  source: "supervisor",
  prepared_reason: "",
  title: "検査が 2 回落ちました",
  happened:
    "5 つの作業は終わっています。**太字** と [記録](docs) と https://example.com/x",
  assessment: "今回の変更が原因ではなさそうです。",
  recommendation: {
    option_id: "fix",
    reason: "一度やり直しても同じ所で落ちたためです。",
  },
  options: [
    { id: "fix", label: "試験を直す", effect: "直してから検査をやり直す" },
    {
      id: "rerun",
      label: "もう一度検査する",
      effect:
        "やり直せる回数を使い切っているため、選ぶとこの作業は失敗で終わります",
    },
    { id: "abort", label: "やめる", effect: "main に入れるのを中止する" },
  ],
  ...p,
});

const hold = (ex: HoldExplanation | null = explanation()) => ({
  hold_id: "H-9",
  check: "chk",
  question: QUESTION,
  supervisor_findings: "調べたこと: ログを読んだ。",
  supervisor_recommendation: "推奨: fix",
  explanation: ex,
  options: ["fix", "rerun", "abort"].map((id) => ({
    id,
    label: id,
    description: "",
    button: true,
  })),
});

const stateStub = (answer = vi.fn(async () => {})): HoldAnswerState => ({
  phaseOf: () => ({ kind: "idle" }),
  failureOf: () => null,
  orphanFailures: [],
  staleChecks: {},
  activeIds: [],
  present: () => () => {},
  answer,
});

const body = () => screen.getByTestId("explained-hold");

it("本文は 4 つの欄だけ。ログ・番号・場所は「詳しい記録」の外に出ず、はじめは閉じ、開くと全文を省略なしで読める", () => {
  render(<AnswerBlock hold={hold()} state={stateStub()} draft="d" />);
  const text = () => body().textContent ?? "";
  const rec = screen.getByTestId("explained-record");
  const bodyText = text().replace(rec.textContent ?? "", "");
  for (const bad of [
    "ログ 1 行目",
    "R-60717",
    "/tmp/x/out.log",
    "H-9",
    "fix・rerun",
  ])
    expect(bodyText).not.toContain(bad);
  expect(screen.queryByTestId("explained-record-body")).toBeNull();
  const toggle = screen.getByTestId("explained-record-toggle");
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(toggle);
  expect(screen.getByTestId("explained-record-question").textContent).toBe(
    QUESTION,
  );
  expect(screen.getByTestId("explained-record-id").textContent).toContain(
    "H-9",
  );
  expect(screen.getByTestId("explained-record-findings").textContent).toContain(
    "ログを読んだ",
  );
  expect(
    screen.getByTestId("explained-record-recommendation").textContent,
  ).toContain("推奨: fix");
  // 順: 何が起きたか → 見立て → おすすめ → 選択肢
  const headings = [...body().querySelectorAll("dt, h4.explained-heading")].map(
    (e) => e.textContent,
  );
  expect(headings).toEqual(["何が起きたか", "見立て", "おすすめ", "選択肢"]);
});

it("飾りの記法・リンクの記法・URL は文字のまま出て、太字やリンクの要素にならない", () => {
  render(<AnswerBlock hold={hold()} state={stateStub()} draft="d" />);
  const happened = screen.getByTestId("explained-happened");
  expect(happened.textContent).toContain(
    "**太字** と [記録](docs) と https://example.com/x",
  );
  expect(body().querySelector("strong, em, a, b > a")).toBeNull();
  expect(body().querySelectorAll("a")).toHaveLength(0);
});

it("ボタン・確かめ・知らせは表示名で出て、送る値は選択肢の識別のまま。使い切った選択肢も選べる", async () => {
  const answer = vi.fn(async () => {});
  render(<AnswerBlock hold={hold()} state={stateStub(answer)} draft="d" />);
  const buttons = screen.getAllByTestId("hold-option-button");
  expect(buttons.map((b) => b.textContent)).toEqual([
    "試験を直す",
    "もう一度検査する",
    "やめる",
  ]);
  expect(screen.getAllByTestId("hold-option-effect")[1]?.textContent).toContain(
    "使い切っている",
  );
  const rerun = buttons[1] as HTMLButtonElement;
  expect(rerun.disabled).toBe(false);
  fireEvent.click(rerun);
  expect(screen.getByTestId("hold-confirm").textContent).toContain(
    "「もう一度検査する」で答えます",
  );
  fireEvent.click(screen.getByTestId("hold-confirm-send"));
  expect(answer).toHaveBeenCalledWith(
    "H-9",
    "rerun",
    "chk",
    "もう一度検査する",
  );
});

it("おすすめと見立ての欄: 表示名と理由で出し、無ければ「ありません」", () => {
  const { unmount } = render(
    <AnswerBlock hold={hold()} state={stateStub()} draft="d" />,
  );
  expect(screen.getByTestId("explained-recommendation").textContent).toBe(
    "試験を直す。一度やり直しても同じ所で落ちたためです。",
  );
  unmount();
  render(
    <AnswerBlock
      hold={hold(explanation({ assessment: "", recommendation: null }))}
      state={stateStub()}
      draft="d"
    />,
  );
  expect(screen.getByTestId("explained-assessment").textContent).toBe(
    NONE_TEXT,
  );
  expect(screen.getByTestId("explained-recommendation").textContent).toBe(
    NONE_TEXT,
  );
});

it("表示名の無い関門: ボタンとおすすめに元の値、動きに「説明はありません」", () => {
  const ex = explanation({
    source: "prepared",
    prepared_reason: "監督役を使わない設定のため、用意した文を出しています",
    recommendation: { option_id: "fix", reason: "理由" },
    options: ["fix", "rerun", "abort"].map((id) => ({
      id,
      label: id,
      effect: "説明はありません",
    })),
  });
  render(<AnswerBlock hold={hold(ex)} state={stateStub()} draft="d" />);
  expect(
    screen.getAllByTestId("hold-option-button").map((b) => b.textContent),
  ).toEqual(["fix", "rerun", "abort"]);
  expect(
    screen.getAllByTestId("hold-option-effect").map((e) => e.textContent),
  ).toEqual(Array(3).fill("説明はありません"));
  expect(screen.getByTestId("explained-recommendation").textContent).toBe(
    "fix。理由",
  );
  fireEvent.click(screen.getByTestId("explained-record-toggle"));
  expect(screen.getByTestId("explained-record-reason").textContent).toContain(
    "監督役を使わない設定",
  );
});

it("説明の無い問いは今の表示のまま（元の値のボタン・説明の欄なし）", () => {
  render(<AnswerBlock hold={hold(null)} state={stateStub()} draft="d" />);
  expect(screen.queryByTestId("explained-hold")).toBeNull();
  expect(
    screen.getAllByTestId("hold-option-button").map((b) => b.textContent),
  ).toEqual(["fix", "rerun", "abort"]);
  expect(screen.queryByTestId("hold-option-effect")).toBeNull();
});

it("履歴: 答える前と同じ 3 つの欄の文で、選んだ表示名と添えた文を出し、記録した値は「詳しい記録」で読める", () => {
  const { unmount } = render(
    <AnswerBlock hold={hold()} state={stateStub()} draft="d" />,
  );
  const fieldsOf = () =>
    [
      "explained-happened",
      "explained-assessment",
      "explained-recommendation",
    ].map((t) => screen.getByTestId(t).textContent);
  const before = fieldsOf();
  unmount();
  const h = {
    ...hold(),
    answer: "ログを見て決めた",
    answer_option: "fix",
  } as unknown as Pick<
    Hold,
    | "hold_id"
    | "question"
    | "supervisor_findings"
    | "supervisor_recommendation"
    | "answer"
    | "answer_option"
  > & { explanation: HoldExplanation };
  render(<ExplainedHoldHistory hold={h} />);
  expect(fieldsOf()).toEqual(before);
  expect(screen.getByTestId("explained-answer").textContent).toBe(
    "回答: 試験を直す（ログを見て決めた）",
  );
  expect(screen.queryByTestId("explained-record-body")).toBeNull();
  fireEvent.click(screen.getByTestId("explained-record-toggle"));
  const rec = within(screen.getByTestId("explained-record-body"));
  expect(rec.getByTestId("explained-record-value").textContent).toContain(
    "fix",
  );
  expect(rec.getByTestId("explained-record-question").textContent).toBe(
    QUESTION,
  );
});

it("「詳しい記録」の開閉は、同じ問いを読み直して描き直しても変わらない", () => {
  const { rerender } = render(
    <AnswerBlock hold={hold()} state={stateStub()} draft="d" />,
  );
  fireEvent.click(screen.getByTestId("explained-record-toggle"));
  rerender(<AnswerBlock hold={hold()} state={stateStub()} draft="d2" />);
  expect(screen.getByTestId("explained-record-body")).toBeTruthy();
});

it("履歴: 実際の保存の形（識別 o1・元の値 fix、添えた文は改行の後）でも、元の値は出さず添えた文だけを括弧に出す", () => {
  const mk = (answer: string) =>
    ({
      ...hold(
        explanation({
          options: [
            { id: "o1", label: "試験を直す", effect: "e" },
            { id: "o2", label: "やめる", effect: "e" },
          ],
        }),
      ),
      options: [
        { id: "o1", label: "fix", description: "", button: true },
        { id: "o2", label: "abort", description: "", button: true },
      ],
      answer,
      answer_option: "o1",
    }) as never;
  const { unmount } = render(<ExplainedHoldHistory hold={mk("fix")} />);
  expect(screen.getByTestId("explained-answer").textContent).toBe(
    "回答: 試験を直す",
  );
  unmount();
  render(<ExplainedHoldHistory hold={mk("fix\nログを見て決めた")} />);
  expect(screen.getByTestId("explained-answer").textContent).toBe(
    "回答: 試験を直す（ログを見て決めた）",
  );
});

// 下書きの問いへの回答の履歴（完了条件 6・AC-c46dee37）。
// 回答の文が「問いに答えた（推奨と違う答え: …）」で始まるときは、表示名の代わりに違う答えにした問いの番号を出す。
describe("履歴: 下書きの問いへの、おすすめと違う答え", () => {
  const mkChanged = (answer: string, answerOption = "answer") =>
    ({
      ...hold(
        explanation({
          options: [
            { id: "o1", label: "推奨のまま進める", effect: "e" },
            { id: "o2", label: "やめる", effect: "e" },
          ],
        }),
      ),
      options: [
        { id: "o1", label: "answer", description: "", button: true },
        { id: "o2", label: "abort", description: "", button: true },
      ],
      answer,
      answer_option: answerOption,
    }) as never;

  it("見出しだけなら「おすすめと違う答え（Q1・Q3）」。表示名や「すべておすすめで進める」は出さない", () => {
    render(
      <ExplainedHoldHistory
        hold={mkChanged("問いに答えた（推奨と違う答え: Q1・Q3）", "o1")}
      />,
    );
    const t = screen.getByTestId("explained-answer").textContent;
    expect(t).toBe("回答: おすすめと違う答え（Q1・Q3）");
    expect(t).not.toContain("すべておすすめで進める");
    expect(t).not.toContain("推奨のまま進める");
  });

  it("見出しの後ろに添え書きが続くときは、括弧に添え書きを出す", () => {
    render(
      <ExplainedHoldHistory
        hold={mkChanged(
          "問いに答えた（推奨と違う答え: Q1・Q3）\n短くする",
          "o1",
        )}
      />,
    );
    const t = screen.getByTestId("explained-answer").textContent;
    expect(t).toBe("回答: おすすめと違う答え（Q1・Q3）（短くする）");
    expect(t).not.toContain("推奨のまま進める");
  });

  it("すべておすすめのとき（見出しで始まらない）は、いまの表示のまま", () => {
    render(<ExplainedHoldHistory hold={mkChanged("answer", "o1")} />);
    expect(screen.getByTestId("explained-answer").textContent).toBe(
      "回答: 推奨のまま進める",
    );
  });
});
