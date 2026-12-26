import { expect, test } from "vitest";
import { answers, condition, conversationOf, latest, unanswered } from "./conversation.ts";
import type { Conversation, Message, State } from "./model.ts";

const c = (v: Partial<Conversation>) => ({ id: "M-1", kind: "", targetId: "", pending: false, past: false, alive: false, lost: "", ask: null, ...v }) as Conversation;
const m = (v: Partial<Message>) => ({ id: "M-1", kind: "", targetId: "", role: "user", text: "", status: "answered", ...v }) as Message;

test("話題から開くと、その話題の最後の会話を選び、別の話題にはつながない", () => {
  const s = { conversations: [c({ id: "M-9", kind: "decision", targetId: "D-1" }), c({ id: "M-5" }), c({ id: "M-1" })] } as State;
  expect(latest(s, { kind: "", id: "" })).toBe("M-5");
  expect(latest(s, { kind: "decision", id: "D-1" })).toBe("M-9");
  expect(latest(s, { kind: "decision", id: "D-2" })).toBe("");
});

test("前の版の相談を、いまの会話に混ぜない", () => {
  expect(conversationOf(m({}))).toBe("past::");
  expect(conversationOf(m({ conversationId: "M-3" }))).toBe("M-3");
});

test("会話の状態を文字で区別する", () => {
  const ask = { id: "q", questions: [] };
  expect([c({}), c({ alive: true }), c({ alive: true, pending: true }), c({ alive: true, pending: true, ask }), c({ lost: "x" }), c({ past: true })].map((x) => condition(x).text)).toEqual([
    "休止中",
    "すぐ続けられます",
    "応答中",
    "あなたの答え待ち",
    "再開できません",
    "前の版の相談",
  ]);
});

test("やり直せるのは、応答の無い最後の発言だけ", () => {
  const failed = m({ id: "M-2", status: "failed" });
  expect(unanswered([m({}), failed])).toBe(failed);
  expect(unanswered([failed, m({ id: "M-3", status: "pending" })])).toBeUndefined();
  expect(unanswered([])).toBeUndefined();
});

test("質問には、全部に答えてから送る", () => {
  const q = [{ key: "a" }, { key: "b" }];
  expect(answers(q, new Map([["a", ["甲"]]]), new Map([["b", " "]]))).toBeUndefined();
  expect(answers(q, new Map([["a", ["甲", "乙"]]]), new Map([["a", "ほか"], ["b", " 自由 "]]))).toEqual({ a: "甲, 乙, ほか", b: "自由" });
});

test.each(["constructor", "toString", "__proto__"])("質問の鍵が %s でも、答えを失わない", (key) => {
  expect(answers([{ key }], new Map(), new Map())).toBeUndefined();
  expect(JSON.stringify(answers([{ key }], new Map([[key, ["甲"]]]), new Map()))).toBe(`{"${key}":"甲"}`);
});
