import { expect, it } from "vitest";
import {
  budgetDraft,
  flowSelectableDraft,
  holdQuestionDraft,
  nameOrId,
  oneLine,
  operationDraft,
  planQuestionDraft,
  proposalRejectDraft,
  questionLabel,
  slotDraft,
  specDraftQuestionsDraft,
  taskHoldQuestionDraft,
  taskWaitingDraft,
} from "./drafts.ts";

it("題名や要約の中の改行は空白にする", () => {
  expect(oneLine("一行目\n二行目\r\n三行目")).toBe("一行目 二行目 三行目");
  expect(oneLine("  前後の空白  ")).toBe("前後の空白");
});

it("題名を読めないときは ID を入れる", () => {
  expect(nameOrId("題名", "C-1")).toBe("題名");
  expect(nameOrId(null, "C-1")).toBe("C-1");
  expect(nameOrId(undefined, "C-1")).toBe("C-1");
  expect(nameOrId(" \n ", "C-1")).toBe("C-1");
});

it("フローを計画で選べるようにする下書きは、表示名（読めなければ内部の名前）を入れる。コマンドは入れない", () => {
  expect(flowSelectableDraft("重い のコピー", "impl-heavy-copy")).toBe(
    "「重い のコピー」を計画で選べるようにして",
  );
  expect(flowSelectableDraft("", "impl-heavy-copy")).toBe(
    "「impl-heavy-copy」を計画で選べるようにして",
  );
  expect(flowSelectableDraft("改行\nあり", "x")).not.toMatch(/\n|flywheel /);
});

const chars = (n: number) => "あ".repeat(n);

it("問いの呼び名は、見出しがあれば見出し、無ければ問いの文の最初の行。60 字までは切らず、61 字は 60 字で切って「…」を付ける", () => {
  expect(questionLabel("見出し", "本文の一行目\n二行目")).toBe("見出し");
  expect(questionLabel(null, "本文の一行目\n二行目")).toBe("本文の一行目");
  expect(questionLabel("  ", "\n\n最初の空でない行\n次")).toBe(
    "最初の空でない行",
  );
  expect(questionLabel(null, chars(60))).toBe(chars(60));
  expect(questionLabel(null, chars(61))).toBe(`${chars(60)}…`);
  expect(questionLabel(chars(61), "本文")).toBe(`${chars(60)}…`);
});

it("課題の問いの下書きは、題名・問い・保留の ID を入れ、答えは空けておく。題名を読めなければ課題の ID、題名の改行は空白", () => {
  expect(
    holdQuestionDraft("集計を直す", "C-1", "H-3", null, "どちらにする\n詳細"),
  ).toBe("「集計を直す」の問い「どちらにする」（H-3）に答えます。\n答え: ");
  expect(holdQuestionDraft(null, "C-1", "H-3", "見出し", "本文")).toBe(
    "「C-1」の問い「見出し」（H-3）に答えます。\n答え: ",
  );
  expect(holdQuestionDraft("一行目\n二行目", "C-1", "H-3", null, "問い")).toBe(
    "「一行目 二行目」の問い「問い」（H-3）に答えます。\n答え: ",
  );
});

it("保留が 2 件あるとき、下書きには押した行の保留の ID が入る", () => {
  const draftOf = (holdId: string) =>
    taskHoldQuestionDraft("題", "C-1", "タスク", "T-2", holdId, null, "問い");
  expect(draftOf("H-7")).toBe(
    "「題」のタスク「タスク」の問い「問い」（H-7）に答えます。\n答え: ",
  );
  expect(draftOf("H-8")).toContain("（H-8）");
  expect(draftOf("H-8")).not.toContain("H-7");
  expect(
    taskHoldQuestionDraft("題", "C-1", "", "T-2", "H-1", null, "問い"),
  ).toContain("のタスク「T-2」の問い");
});

it("そのほかの下書きは、表の文面のとおり。承認するか・答え・額・理由・内容は空けておき、コマンドは入れない", () => {
  expect(taskWaitingDraft("題", "C-1", "タスク", "T-2")).toBe(
    "「題」のタスク「タスク」の回答待ちについて伝えます。\n内容: ",
  );
  expect(planQuestionDraft("題", "C-1")).toBe(
    "「題」の計画の問いに答えます。\n答え: ",
  );
  expect(proposalRejectDraft("題", "C-1")).toBe(
    "「題」の提案を却下します。\n理由: ",
  );
  expect(budgetDraft("題", "C-1")).toBe(
    "「題」の予算の枠を増やします。\n増やす額（USD）: ",
  );
  expect(operationDraft("題", "C-1", "古いデータの\n削除", "O-7")).toBe(
    "「題」の操作「古いデータの 削除」（O-7）について答えます。\n承認するか: ",
  );
  expect(operationDraft("題", "C-1", "", "O-7")).toContain(
    "の操作「O-7」（O-7）",
  );
  expect(slotDraft("作業場所 S-2")).toBe(
    "「作業場所 S-2」の作業場所の片付けについて伝えます。\n内容: ",
  );
  for (const d of [
    budgetDraft("題", "C-1"),
    operationDraft("題", "C-1", "要約", "O-1"),
    slotDraft("x"),
  ])
    expect(d).not.toContain("flywheel ");
});

it("仕様の下書きの問いの下書きは、すべての問いの題名といま選んでいる答え（番号と短い名前）を並べる。題名の無い問いは番号だけ", () => {
  const qs = [
    {
      title: "取り消しの範囲",
      options: [{ label: "A" }, { label: "B" }],
      recommended: 2,
      owner_text: { options: [{ name: "待ちだけ" }, { name: "全部" }] },
    },
    {
      options: [{ label: "甲\n詳しく" }, { label: "乙" }, { label: "丙" }],
      recommended: 1,
    },
  ];
  // selected を渡さない（前からある保留）ときは、いまの形のまま
  expect(specDraftQuestionsDraft("題", "C-1", "H-5", qs)).toBe(
    "「題」の仕様の下書きの問い（H-5）に、次のとおり答えます。\nQ1: B\nQ2: 甲 詳しく",
  );
  // 範囲外・足りない問いは、おすすめ
  expect(specDraftQuestionsDraft("題", "C-1", "H-5", qs, [9])).toBe(
    "「題」の仕様の下書きの問い（H-5）に、次のとおり答えます。\nQ1 取り消しの範囲: 選択肢 2 全部\nQ2: 選択肢 1 甲 詳しく",
  );
  // 選んでいる答え
  expect(specDraftQuestionsDraft("題", "C-1", "H-5", qs, [1, 3])).toBe(
    "「題」の仕様の下書きの問い（H-5）に、次のとおり答えます。\nQ1 取り消しの範囲: 選択肢 1 待ちだけ\nQ2: 選択肢 3 丙",
  );
});
