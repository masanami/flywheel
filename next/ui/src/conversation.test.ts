import { expect, test } from "vitest";
import { answers, condition, conversationOf, type Drafts, enter, follow, gather, type Keys, keyFor, latest, type Picks, pick, place, sent, successor, unanswered, write } from "./conversation.ts";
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

test("前の版の相談の続きには、それを引き継いだ会話だけを案内する", () => {
  const past = c({ id: "past:request:R-1", kind: "request", targetId: "R-1", past: true });
  const on = { kind: "request", targetId: "R-1" };
  const s = (messages: Message[]) => ({ conversations: [c({ id: "M-7", ...on }), past], messages }) as State;
  const unrelated = [m({ ...on }), m({ id: "M-7", conversationId: "M-7", ...on }), m({ id: "M-9", conversationId: "M-9", carry: true })];
  expect(successor(s(unrelated), past)).toBe("");
  const carried = [...unrelated, m({ id: "M-5", conversationId: "M-5", carry: true, ...on })];
  expect(successor(s(carried), past)).toBe("M-5");
  expect(successor(s(carried), c({ id: "M-7", ...on }))).toBe("");
});

test("書きかけの文章は会話ごとに残り、送った会話の、変えていない文章だけを消す", () => {
  const t = { kind: "", id: "" };
  const a = place("M-1", t);
  const fresh = place("", t);
  expect(new Set([a, fresh, place("", { kind: "issue", id: "I-1" })]).size).toBe(3);
  let d: Drafts = write(write(new Map(), a, "A への発言"), fresh, "新しい話");
  d = sent(d, a, "A への発言"); // 待つ間に別の会話を書いていても、そちらは残る
  expect([d.get(a), d.get(fresh)]).toEqual(["", "新しい話"]);
  d = sent(write(d, a, "書き足した"), a, "A への発言");
  expect(d.get(a)).toBe("書き足した");
});

test("待つ間に書き直した文章は、発言が続く会話へ移る", () => {
  const d = sent(write(write(new Map(), "new::", "書き足した"), "M-1", "前からの書きかけ"), "new::", "送った", "M-1");
  expect([d.get("new::"), d.get("M-1")]).toEqual(["", "前からの書きかけ\n書き足した"]);
  const same = write(new Map(), "M-1", "書き足した");
  expect(sent(same, "M-1", "送った", "M-1")).toBe(same);
});

test("引き継いだ会話ができたら、入力欄の無い旧い相談の書きかけを移し、受け付け済みの文章は消す", () => {
  const s = { conversations: [c({ id: "past::", past: true })], messages: [m({ text: "昔" })] } as State;
  const d = write(new Map(), "past::", "書き足した");
  expect(gather(d, s)).toBe(d); // まだ旧い相談に入力欄がある
  const next = { ...s, conversations: [c({ id: "M-3" }), ...s.conversations], messages: [...s.messages, m({ id: "M-3", conversationId: "M-3", carry: true, text: "続き" })] };
  const moved = gather(d, next);
  expect([moved.get("past::"), moved.get("M-3")]).toEqual(["", "書き足した"]);
  expect(gather(moved, next)).toBe(moved);
  expect(gather(write(new Map(), "past::", " 続き\n"), next).get("M-3")).toBeUndefined();
});

test("届いたか分からない発言は、別の会話で話した後でも同じ鍵で送り直す", () => {
  const keys: Keys = new Map();
  const one = keyFor(keys, "M-1", "はい");
  expect(keyFor(keys, "M-2", "はい")).not.toBe(one);
  expect(keyFor(keys, "M-1", "はい")).toBe(one);
  keyFor(keys, "M-1", "次の話"); // 違う発言を挟んだ同じ文章は、新しい発言
  expect(keyFor(keys, "M-1", "はい")).not.toBe(one);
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

test("応答を待つ間に送った発言が失敗したら、先の発言への質問・答え・応答が後ろに並んでいてもやり直せる", () => {
  const failed = m({ id: "M-2", status: "failed", cause: "session" });
  const reply = m({ id: "M-3", role: "ai", status: "" });
  expect(unanswered([m({}), failed, reply])).toBe(failed);
  const answered = [reply, m({ id: "M-4", answer: true }), m({ id: "M-5", role: "ai", status: "" })];
  expect(unanswered([m({}), failed, ...answered])).toBe(failed);
  expect(unanswered([failed, ...answered, m({ id: "M-6" })])).toBeUndefined();
});

const all = { kind: "", id: "" };
const card = { kind: "decision", id: "D-1" };
const at = (p: Picks, t = all) => p.get(place("", t))?.id;

test("相談を開き直すと、一覧の順が古くても変わっても、開いていた会話に戻る", () => {
  const s = { conversations: [c({ id: "M-3" }), c({ id: "M-1" })] } as State;
  let p = enter(new Map(), s, all);
  expect(at(p)).toBe("M-3");
  p = follow(pick(p, all, { id: "M-1", on: all }), "M-1", "M-1");
  expect(at(enter(p, s, all))).toBe("M-1");
  p = pick(p, all, { id: "", on: all, fresh: true }); // 新しい会話を選んでいたら、それも残る
  expect(at(enter(p, s, all))).toBe("");
});

test("会話が無くて空だっただけなら、後からできた会話を開く", () => {
  const p = enter(new Map(), { conversations: [] as Conversation[] } as State, all);
  expect(at(p)).toBe("");
  expect(at(enter(p, { conversations: [c({ id: "M-1" })] } as State, all))).toBe("M-1");
});

test("受け付けられた会話は、待つ間に移っていない画面だけが続ける", () => {
  const s = { conversations: [c({ id: "M-1" })] } as State;
  const p = pick(new Map(), all, { id: "", on: all, fresh: true });
  expect(at(follow(enter(p, s, all), place("", all), "M-3"))).toBe("M-3");
  expect(at(follow(pick(p, all, { id: "M-1", on: all }), place("", all), "M-3"))).toBe("M-1");
});

test("ほかの話題の会話を選んでも、判断カードからはその話題の会話を開く", () => {
  const s = { conversations: [c({ id: "M-7" }), c({ id: "M-5", kind: "decision", targetId: "D-1" }), c({ id: "M-2", kind: "decision", targetId: "D-1" })] } as State;
  const away = pick(enter(new Map(), s, card), card, { id: "M-7", on: all });
  expect([at(away, card), at(enter(away, s, card), card), at(enter(away, s, all))]).toEqual(["M-7", "M-5", "M-7"]);
  const from = pick(enter(new Map(), s, all), all, { id: "M-2", on: card }); // 全体の相談からカードの会話へ
  expect([at(enter(from, s, all)), at(enter(from, s, card), card)]).toEqual(["M-2", "M-2"]);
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
