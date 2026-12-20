import { expect, it } from "vitest";
import type { ChatMessage, ChatPrompt } from "../api/types.gen.ts";
import { pickedOf, splitReply, trimBlankLines } from "./segments.ts";

const msg = (o: Partial<ChatMessage>): ChatMessage => ({
  activity: [],
  body: "",
  cost_usd: 0,
  created_at: "2026-11-25T00:00:00.000Z",
  delivery: "",
  kind: "",
  id: 2,
  prompts: [],
  role: "orchestrator",
  state: "done",
  viewing: null,
  ...o,
});
const act = (id: string) => ({ id, state: "ok", target: id, tool: "Bash" });
const q = (id: number, o: Partial<ChatPrompt> = {}): ChatPrompt => ({
  answer: {
    answers: { 質問: "案A" },
    decision: null,
    message: null,
  },
  answered_at: null,
  created_at: "2026-11-25T00:00:00.000Z",
  id,
  kind: "question",
  position: null,
  questions: [
    {
      multi_select: false,
      options: [{ label: "案A", description: "" }],
      question: "質問",
    },
  ],
  state: "answered",
  target: null,
  tool: "AskUserQuestion",
  ...o,
});
const at = (body_chars: number, activity_count: number) => ({
  body_chars,
  activity_count,
});
const shape = (m: ChatMessage, note = false) =>
  splitReply(m, note).map((p) =>
    p.kind === "reply"
      ? `reply:${p.body}|${p.activity.map((a) => a.id).join(",")}|${p.prompts.map((x) => x.id).join(",")}${p.last ? "|last" : ""}`
      : `${p.kind}:${p.prompt.id}`,
  );

it("問いの所で、文・道具・問い・回答・続きの順に区切る", () => {
  const m = msg({
    body: "文1\n\n文2",
    activity: [act("a"), act("b")],
    prompts: [q(5, { position: at(2, 1) })],
  });
  expect(shape(m)).toEqual([
    "reply:文1|a|",
    "question:5",
    "answer:5",
    "reply:文2|b||last",
  ]);
});

it("1 文字が 2 単位になる文字を含む本文でも、コードポイントで切ってずれない", () => {
  const body = "😀家族👨‍👩‍👧問い前\n\n後";
  const n = Array.from("😀家族👨‍👩‍👧問い前").length;
  const parts = splitReply(
    msg({ body, prompts: [q(5, { position: at(n, 0) })] }),
    false,
  );
  expect(parts[0]).toMatchObject({ body: "😀家族👨‍👩‍👧問い前" });
  expect(parts[3]).toMatchObject({ body: "後" });
});

it("問いが 2 回続く返事は、問いと問いの間に文も道具が無ければ空の吹き出しを出さない", () => {
  const m = msg({
    body: "前後",
    prompts: [q(5, { position: at(1, 0) }), q(6, { position: at(1, 0) })],
  });
  expect(shape(m)).toEqual([
    "reply:前||",
    "question:5",
    "answer:5",
    "question:6",
    "answer:6",
    "reply:後|||last",
  ]);
});

it("問いより前に文が無い返事・後に文が届かない返事は、空の吹き出しを出さない", () => {
  expect(
    shape(msg({ body: "", prompts: [q(5, { position: at(0, 0) })] })),
  ).toEqual(["question:5", "answer:5"]);
});

it("止めた返事は、終わりの文を出すための最後の区切りを 1 つだけ持つ", () => {
  const parts = splitReply(
    msg({
      body: "前",
      state: "stopped",
      prompts: [q(5, { position: at(1, 0) })],
    }),
    true,
  );
  expect(parts.filter((p) => p.kind === "reply" && p.last)).toHaveLength(1);
  expect(
    shape(msg({ body: "前", prompts: [q(5, { position: at(1, 0) })] }), true),
  ).toEqual(["reply:前||", "question:5", "answer:5", "reply:|||last"]);
});

it("許可の確認は記録の順で、問いの前後の区切りに入る", () => {
  const perm = (id: number): ChatPrompt => ({
    ...q(id),
    kind: "permission",
    state: "allowed",
    answer: null,
  });
  const m = msg({
    body: "前後",
    prompts: [perm(4), q(5, { position: at(1, 0) }), perm(6)],
  });
  expect(shape(m)).toEqual([
    "reply:前||4",
    "question:5",
    "answer:5",
    "reply:後||6|last",
  ]);
});

it("答えられなかった問いは回答を出さず、その後の文は下に出る。断った問いは返事の最後に出る", () => {
  const m = msg({
    body: "前後",
    prompts: [
      q(5, { position: at(1, 0), state: "expired", answer: null }),
      q(6, { state: "denied", answer: null }),
    ],
  });
  expect(shape(m)).toEqual(["reply:前||", "question:5", "reply:後||6|last"]);
});

it("位置が空の答えた問いは区切らず、文の全部・道具の一覧・問い・回答の順に出す", () => {
  const m = msg({
    body: "文1\n\n文2",
    activity: [act("a")],
    prompts: [q(5), q(6)],
  });
  expect(shape(m)).toEqual([
    "reply:文1\n\n文2|a|",
    "question:5",
    "answer:5",
    "question:6",
    "answer:6",
  ]);
  // 問いの後の許可の確認は、記録の順で後ろに出る
  const p: ChatPrompt = { ...q(7), kind: "permission", answer: null };
  expect(shape(msg({ body: "文", prompts: [q(5), p] }), true)).toEqual([
    "reply:文||",
    "question:5",
    "answer:5",
    "reply:||7|last",
  ]);
});

it("trimBlankLines は区切りの前後の空行だけを落とす", () => {
  expect(trimBlankLines("\n \n  本文\n  行2\n\n")).toBe("  本文\n  行2");
});

const opt = (label: string) => ({ label, description: "" });
it("選んだものは、1 つ選ぶ問いは完全一致か「ほかの答え」、複数は先頭から取り除いた残りが「ほかの答え」", () => {
  const one = {
    multi_select: false,
    options: [opt("案A"), opt("案B")],
    question: "q",
  };
  expect(pickedOf(one, "案B")).toEqual({ options: [false, true], other: null });
  expect(pickedOf(one, "案C")).toEqual({
    options: [false, false],
    other: "案C",
  });
  const many = {
    multi_select: true,
    options: [opt("a, b"), opt("文書"), opt("画面")],
    question: "q",
  };
  expect(pickedOf(many, "a, b, 画面, 設定")).toEqual({
    options: [true, false, true],
    other: "設定",
  });
  expect(pickedOf(many, "文書")).toEqual({
    options: [false, true, false],
    other: null,
  });
});
