import { expect, test } from "vitest";
import { answers, condition, conversationOf, type Drafts, enter, follow, fresh, gather, heir, inherit, type Keys, keyFor, latest, type Picks, pick, resend, sent, settled, start, topicKey, topicOf, unanswered, unborn, unsent, write } from "./conversation.ts";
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
  const id = "past:request:R-1";
  const on = { kind: "request", targetId: "R-1" };
  const s = (messages: Message[]) => ({ conversations: [c({ id: "M-7", ...on }), c({ id, ...on, past: true })], messages }) as State;
  const unrelated = [m({ ...on }), m({ id: "M-7", conversationId: "M-7", ...on }), m({ id: "M-9", conversationId: "M-9", carry: true })];
  expect(heir(s(unrelated), id)).toBe("");
  const carried = s([...unrelated, m({ id: "M-5", conversationId: "M-5", carry: true, ...on })]);
  expect([heir(carried, id), heir(carried, "M-7"), settled(carried, id)]).toEqual(["M-5", "", id]);
  // 前の相談がすべて会話に入って一覧から消えたら、開いていた画面も引き継いだ会話を開く
  expect(settled({ ...carried, conversations: [c({ id: "M-5", ...on })] }, id)).toBe("M-5");
  expect(settled({ ...carried, conversations: [] }, "M-8")).toBe("M-8");
});

test("書きかけの文章は会話ごとに残り、送った会話の、変えていない文章だけを消す", () => {
  const one = fresh({ kind: "", id: "" });
  let d: Drafts = write(write(new Map(), "M-1", "A への発言"), one, "新しい話");
  d = sent(d, "M-1", "A への発言"); // 待つ間に別の会話を書いていても、そちらは残る
  expect([d.get("M-1"), d.get(one)]).toEqual(["", "新しい話"]);
  d = sent(write(d, "M-1", "書き足した"), "M-1", "A への発言");
  expect(d.get("M-1")).toBe("書き足した");
});

test("待つ間に書き直した文章は、発言が続く会話へ移る", () => {
  const d = sent(write(write(new Map(), "new::", "書き足した"), "M-1", "前からの書きかけ"), "new::", "送った", "M-1");
  expect([d.get("new::"), d.get("M-1")]).toEqual(["", "前からの書きかけ\n書き足した"]);
  const same = write(new Map(), "M-1", "書き足した");
  expect(sent(same, "M-1", "送った", "M-1")).toBe(same);
});

test("引き継いだ会話ができたら、入力欄の無い旧い相談の書きかけと、最後に送った操作を移す", () => {
  const s = { conversations: [c({ id: "past::", past: true })], messages: [m({ text: "昔" })] } as State;
  const d = write(new Map(), "past::", "書き足した");
  expect(gather(d, s, "")).toBe(d); // まだ旧い相談に入力欄がある
  const next = { ...s, conversations: [c({ id: "M-3" })], messages: [m({ id: "M-3", conversationId: "M-3", carry: true, text: "待っていた" }), m({ id: "M-4", conversationId: "M-3", text: "続き" })] };
  const moved = gather(d, next, "");
  expect([moved.get("past::"), moved.get("M-3")]).toEqual(["", "書き足した"]);
  expect(gather(moved, next, "")).toBe(moved);
  expect(gather(d, next, "past::")).toBe(d); // 受け付けを待つ間は、結果に任せる
  const same = write(new Map(), "past::", " 続き\n");
  expect(gather(same, next, "").get("M-3")).toBe(" 続き\n"); // 同じ文章の発言があっても、受け付けられたとは限らない
  const what = { conversationId: "past::", text: "続き" };
  const keys: Keys = new Map([["past::", { body: JSON.stringify(what), key: "k" }]]);
  inherit(keys, next, "past::");
  expect(keys.has("M-3")).toBe(false);
  inherit(keys, next, "");
  const again = resend(keys, "M-3", { conversationId: "M-3", text: "続き" });
  expect([again, keyFor(keys, "M-3", JSON.stringify(again))]).toEqual([what, "k"]); // 送り直しても同じ操作
  const other = resend(keys, "M-3", { conversationId: "M-3", text: "別の話" });
  expect([other.conversationId, keyFor(keys, "M-3", JSON.stringify(other)) === "k"]).toEqual(["M-3", false]);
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
const at = (p: Picks, t = all) => p.get(topicKey(t))?.id;

test("相談を開き直すと、一覧の順が古くても変わっても、開いていた会話に戻る", () => {
  const s = { conversations: [c({ id: "M-3" }), c({ id: "M-1" })] } as State;
  let p = enter(new Map(), s, all, fresh(all));
  expect(at(p)).toBe("M-3");
  p = follow(pick(p, all, "M-1", all), "M-1", "M-1");
  expect(at(enter(p, s, all, fresh(all)))).toBe("M-1");
  const one = fresh(all);
  p = pick(p, all, one, all); // 新しい会話を選んでいたら、それも残る
  expect(at(enter(p, s, all, fresh(all)))).toBe(one);
});

test("会話が無くて空だっただけなら、後からできた会話を開く", () => {
  const p = enter(new Map(), { conversations: [] as Conversation[] } as State, all, fresh(all));
  expect(unborn(at(p) || "")).toBe(true);
  expect(at(enter(p, { conversations: [c({ id: "M-1" })] } as State, all, fresh(all)))).toBe("M-1");
});

test("受け付けられた会話は、待つ間に移っていない画面だけが続ける", () => {
  const s = { conversations: [c({ id: "M-1" })] } as State;
  const one = fresh(all);
  const p = pick(new Map(), all, one, all);
  expect(at(follow(enter(p, s, all, fresh(all)), one, "M-3"))).toBe("M-3");
  expect(at(follow(pick(p, all, "M-1", all), one, "M-3"))).toBe("M-1");
});

test("受け付けを待つ間に始めた新しい会話は、先の会話と取り違えない", () => {
  const one = fresh(card);
  let d = write(new Map(), one, "甲の話");
  const two = start(d, card, one); // 甲を送っている間に「新しい会話」を押す
  expect(two).not.toBe(one);
  d = write(d, two, "乙の話");
  const p = follow(pick(pick(new Map(), card, one, card), card, two, card), one, "M-1");
  d = sent(d, one, "甲の話", "M-1");
  expect([at(p, card), d.get(two), d.get("M-1")]).toEqual([two, "乙の話", undefined]);
  expect(d.get(one)).toBe("");
});

test("「新しい会話」は、同じ話題の書きかけに戻る", () => {
  const [one, other] = [fresh(card), fresh(all)];
  const d = write(write(write(new Map(), one, "書きかけ"), other, "全体の話"), "M-1", "続き");
  expect(start(d, card, "")).toBe(one);
  expect(unsent(d)).toEqual([other, one]);
  expect([topicOf(one), topicOf(other), topicOf(start(new Map(), card, ""))]).toEqual([card, all, card]);
});

test("ほかの話題の会話を選んでも、判断カードからはその話題の会話を開く", () => {
  const s = { conversations: [c({ id: "M-7" }), c({ id: "M-5", kind: "decision", targetId: "D-1" }), c({ id: "M-2", kind: "decision", targetId: "D-1" })] } as State;
  const go = (p: Picks, t: typeof all) => enter(p, s, t, fresh(t));
  const away = pick(go(new Map(), card), card, "M-7", all);
  expect([at(away, card), at(go(away, card), card), at(go(away, all))]).toEqual(["M-7", "M-5", "M-7"]);
  const from = pick(go(new Map(), all), all, "M-2", card); // 全体の相談からカードの会話へ
  expect([at(go(from, all)), at(go(from, card), card)]).toEqual(["M-2", "M-2"]);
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
