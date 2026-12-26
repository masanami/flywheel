import type { Conversation, Message, State, Target } from "./model.ts";

// 前の版の相談は、話題だけで分かれている。
export const conversationOf = (m: Message) => m.conversationId || `past:${m.kind}:${m.targetId}`;

export const about = (c: Conversation, t: Target) => c.kind === t.kind && c.targetId === t.id;

// 話題から相談を開いたときの会話。続きがあれば最後の会話、無ければ新しい会話（空文字）。
export const latest = (s: State, t: Target) => s.conversations.find((c) => about(c, t))?.id || "";

// 話題ごとの、最後に発言を受け付けられた会話。状態を読み直せないうちは一覧に無いことがあるので、別に覚えておく。
export type Begun = Map<string, string>;

// 相談を開いたときに続ける会話。受け付けられたのに一覧に無い会話があれば、それを続ける。
export function resume(s: State, t: Target, begun: Begun): string {
  const id = begun.get(place("", t));
  return id && !s.conversations.some((c) => c.id === id) ? id : latest(s, t);
}

// 会話を分ける前の相談を引き継いだ会話。無ければ空文字。同じ話題でも、引き継いでいない会話は案内しない。
export const successor = (s: State, c: Conversation) => (c.past && s.messages.find((m) => m.carry && about(c, { kind: m.kind, id: m.targetId }))?.conversationId) || "";

// ---- 書きかけの内容 ----
// 会話ごとに持つ。会話を切り替えても、送った内容の受け付けを待つ間も、別の会話のものと混ぜない。

export type Drafts = ReadonlyMap<string, string>;
export type Form = { picked: Map<string, string[]>; other: Map<string, string> };

// 書きかけの置き場所。始めていない会話は、話題ごとに 1 つ。
export const place = (chosen: string, t: Target) => chosen || `new:${t.kind}:${t.id}`;

export const write = (d: Drafts, at: string, text: string): Drafts => new Map(d).set(at, text);

// 書きかけを別の置き場所へ移す。移した先の書きかけも残す。
const move = (d: Drafts, from: string, to: string): Drafts => write(write(d, to, [d.get(to), d.get(from)].filter(Boolean).join("\n")), from, "");

// 送った文章が受け付けられたら消す。待つ間に書き直していれば残し、発言が別の会話 to で続くなら、そこへ移す。
export function sent(d: Drafts, at: string, text: string, to = at): Drafts {
  if (d.get(at) === text) return write(d, at, "");
  return to !== at && d.get(at) ? move(d, at, to) : d;
}

// 引き継いだ会話のある前の版の相談には、入力欄が無い。そこに残った書きかけを、引き継いだ会話へ移す。
// 引き継いだ最初の発言と同じ文章は、もう受け付けられたものなので消す。
export function gather(d: Drafts, s: State): Drafts {
  for (const c of s.conversations) {
    const text = d.get(c.id);
    const to = successor(s, c);
    if (!text || !to) continue;
    d = s.messages.find((m) => m.id === to)?.text === text.trim() ? write(d, c.id, "") : move(d, c.id, to);
  }
  return d;
}

export type Keys = Map<string, { body: string; key: string }>;

// 届いたか分からずに送り直しても、同じ操作は 1 度だけ効くように、置き場所ごとに、最後に送った内容の鍵を使い続ける。
// 間に違う内容を送っていれば、同じ文章でも新しい発言として扱う。
export function keyFor(keys: Keys, at: string, body: string): string {
  const last = keys.get(at);
  if (last?.body === body) return last.key;
  const key = crypto.randomUUID();
  keys.set(at, { body, key });
  return key;
}

export function topic(s: State, t: Target): string {
  if (t.kind === "decision") return s.decisions.find((d) => d.id === t.id)?.question || "判断";
  if (t.kind === "request") return s.requests.find((r) => r.id === t.id)?.title || "仕事";
  return t.kind === "improve" ? "開発方法の改善" : "ワークスペース全体";
}

export function condition(c: Conversation): { value: string; text: string } {
  if (c.past) return { value: "", text: "前の版の相談" };
  if (c.ask) return { value: "waiting", text: "あなたの答え待ち" };
  if (c.pending) return { value: "running", text: "応答中" };
  if (c.lost) return { value: "failed", text: "再開できません" };
  return c.alive ? { value: "", text: "すぐ続けられます" } : { value: "", text: "休止中" };
}

// 最後の発言に応答が無ければ、その発言。やり直すかは利用者が決める。
// 応答を待つ間にも次を話せるので、その後ろに、先の発言への質問・答え・応答が並ぶことがある。
export function unanswered(messages: Message[]): Message | undefined {
  const last = messages.filter((m) => m.role === "user" && !m.answer).at(-1);
  return last?.status === "failed" ? last : undefined;
}

// 選んだ項目と自由な答えを、質問ごとの 1 つの答えにまとめる。答えの無い質問があれば undefined。
// 質問の鍵はハーネスが決めるので、constructor や __proto__ のような名前でも扱えるようにする。
export function answers(questions: { key: string }[], picked: Map<string, string[]>, other: Map<string, string>): Record<string, string> | undefined {
  const out: [string, string][] = [];
  for (const q of questions) {
    const v = [...(picked.get(q.key) || []), (other.get(q.key) || "").trim()].filter(Boolean).join(", ");
    if (!v) return;
    out.push([q.key, v]);
  }
  return Object.fromEntries(out);
}
