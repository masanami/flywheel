import type { Conversation, Draft, Message, Request, State, Target } from "./model.ts";

// 前の版の相談は、話題だけで分かれている。
export const conversationOf = (m: Message) => m.conversationId || `past:${m.kind}:${m.targetId}`;

export const about = (c: Conversation, t: Target) => c.kind === t.kind && c.targetId === t.id;

// その話題の最後の会話。無ければ空文字。
export const latest = (s: State, t: Target) => s.conversations.find((c) => about(c, t))?.id || "";

// ---- まだ始めていない会話 ----
// 1 つごとに違う仮の ID を付ける。受け付けを待つ間に別の会話を始めても、先の会話と取り違えない。

export const topicKey = (t: Target) => `${t.kind}:${t.id}`;

export const fresh = (t: Target) => `new:${topicKey(t)}:${crypto.randomUUID()}`;

export const unborn = (id: string) => id.startsWith("new:");

export const topicOf = (id: string): Target => {
  const [, kind = "", ...rest] = id.split(":");
  return { kind, id: rest.slice(0, -1).join(":") };
};

// 書きかけのある、まだ始めていない会話。新しい順。
export const unsent = (d: Drafts) => [...d].filter(([id, text]) => unborn(id) && text.trim()).map(([id]) => id).reverse();

// 「新しい会話」で開く会話。書きかけがあればそれに戻る。受け付けを待っている会話 flight は、もう始まったものとして避ける。
export const start = (d: Drafts, t: Target, flight: string) => unsent(d).find((id) => id !== flight && topicKey(topicOf(id)) === topicKey(t)) || fresh(t);

// ---- いまの会話 ----
// 相談を開いた話題ごとに覚える。相談の画面を閉じても、一覧が古くても、発言の受け付けを待つ間でも、続きの送り先を変えない。

// chosen は、利用者が選んだか発言したもの。会話が無くて空の会話を開いただけのときと見分ける。
export type Current = { id: string; on: Target; chosen?: boolean };
export type Picks = ReadonlyMap<string, Current>;

// 話題から相談を開く。その話題で前に開いていた会話があれば戻り、無ければその話題の最後の会話、それも無ければ新しい会話 id にする。
// 全体の相談では、ほかの話題の会話を選んでいても、そこへ戻る。
export function enter(p: Picks, s: State, t: Target, id: string): Picks {
  const last = p.get(topicKey(t));
  if (last && (last.chosen || !unborn(last.id)) && (!t.kind || topicKey(last.on) === topicKey(t))) return p;
  return new Map(p).set(topicKey(t), { id: latest(s, t) || id, on: t });
}

// t から開いた画面で会話を選ぶか、発言する。会話の話題から開いたときも、同じ会話になる。
export const pick = (p: Picks, t: Target, id: string, on: Target): Picks => {
  const v = { id, on, chosen: true };
  return new Map(p).set(topicKey(on), v).set(topicKey(t), v);
};

// 会話 at への発言が受け付けられ、会話 id で続くことになった。待つ間に別の会話へ移った画面は、そのままにする。
export const follow = (p: Picks, at: string, id: string): Picks => new Map([...p].map(([k, v]) => [k, v.id === at ? { ...v, id } : v]));

// 会話を分ける前の相談 id を引き継いだ会話。無ければ空文字。同じ話題でも、引き継いでいない会話は案内しない。
// 前の相談がすべて会話に入ると、前の版の相談は一覧から消える。それでも見つけられるように、一覧ではなく発言から探す。
export const heir = (s: State, id: string) => (id.startsWith("past:") && s.messages.find((m) => m.carry && conversationOf({ ...m, conversationId: "" }) === id)?.conversationId) || "";

// 開く会話。一覧から消えた前の版の相談なら、それを引き継いだ会話。
export const settled = (s: State, id: string) => (s.conversations.some((c) => c.id === id) ? id : heir(s, id) || id);

// ---- 書きかけの内容 ----
// 会話ごとに持つ。会話を切り替えても、送った内容の受け付けを待つ間も、別の会話のものと混ぜない。

export type Drafts = ReadonlyMap<string, string>;
export type Form = { picked: Map<string, string[]>; other: Map<string, string> };

export const write = (d: Drafts, at: string, text: string): Drafts => new Map(d).set(at, text);

// 書きかけを別の会話へ移す。移した先の書きかけも残す。
const move = (d: Drafts, from: string, to: string): Drafts => write(write(d, to, [d.get(to), d.get(from)].filter(Boolean).join("\n")), from, "");

// 送った文章が受け付けられたら消す。待つ間に書き直していれば残し、発言が別の会話 to で続くなら、そこへ移す。
export function sent(d: Drafts, at: string, text: string, to = at): Drafts {
  if (d.get(at) === text) return write(d, at, "");
  return to !== at && d.get(at) ? move(d, at, to) : d;
}

// ---- 送り方 ----
// 入力欄の文章を、相談と仕事の依頼のどちらで送るか。会話ごとに覚える。無ければ相談で、依頼した後も相談に戻す。

export type Way = { order: boolean; kind: string; place: string };
export type Ways = ReadonlyMap<string, Way>;
export const wayOf = (w: Ways, at: string): Way => w.get(at) || { order: false, kind: "develop", place: "" };

// 会話 id への発言か依頼の宛先。始めていない会話なら、話題を指定して始める。
export const address = (id: string, on: Target) => (unborn(id) ? { kind: on.kind, targetId: on.id, new: true } : { conversationId: id });

// 編集して依頼する内容と、その宛先。from は元にした下書きの発言、text は入力欄から来たときの、その文章。
export type Editing = { draft: Draft; at: string; on: Target; from?: string; text?: string };

export type Keys = Map<string, { body: string; key: string }>;

// 引き継いだ会話のある前の版の相談には、入力欄が無い。そこに残った書きかけを、引き継いだ会話へ移す。
// 同じ文章の発言があっても、この書きかけが受け付けられたとは限らないので、消さない。受け付けを待っている flight には触れない。
export function gather(d: Drafts, s: State, flight: string): Drafts {
  let out = d;
  for (const [id, text] of d) {
    const to = heir(s, id);
    if (text && to && id !== flight) out = move(out, id, to);
  }
  return out;
}

// 書きかけと一緒に、最後に送った操作も移す。実は受け付けられていた文章を移った先で送り直しても、同じ操作になり、1 度だけ効く。
export function inherit(keys: Keys, s: State, flight: string) {
  for (const [id, last] of [...keys]) {
    const to = heir(s, id);
    if (!to || id === flight) continue;
    keys.delete(id);
    if (!keys.has(to)) keys.set(to, last);
  }
}

// 会話 at から文章を送る操作の内容。最後に送ったのと同じ操作と文章なら、送ったときの内容（宛先）を使う。
export function resend<T extends object>(keys: Keys, at: string, what: T): T {
  const last = keys.get(at);
  const same = last && (JSON.parse(last.body) as T);
  const said = (v: T) => JSON.stringify({ ...v, conversationId: "", kind: "", targetId: "", new: false }, (_, x) => (x && typeof x === "object" ? Object.fromEntries(Object.entries(x).sort()) : x));
  return same && said(same) === said(what) ? same : what;
}

// 届いたか分からずに送り直しても、同じ操作は 1 度だけ効くように、会話ごとに、最後に送った内容の鍵を使い続ける。
// 間に違う内容を送っていれば、同じ文章でも新しい発言として扱う。
export function keyFor(keys: Keys, at: string, body: string): string {
  const last = keys.get(at);
  if (last?.body === body) return last.key;
  const key = crypto.randomUUID();
  keys.set(at, { body, key });
  return key;
}

// 話題が属する仕事。判断や課題の話題でも、サーバはその仕事の委譲に従う。
export function workOf(s: State, t: Target): Request | undefined {
  const id = t.kind === "request" ? t.id : t.kind === "decision" ? s.decisions.find((d) => d.id === t.id)?.requestId : t.kind === "issue" ? s.issues.find((i) => i.id === t.id)?.requestId : "";
  return s.requests.find((r) => r.id === id);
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

// 最後の発言に応答が無ければ、その発言。依頼への返事は結果として別に届くので、数えない。やり直すかは利用者が決める。
// 応答を待つ間にも次を話せるので、その後ろに、先の発言への質問・答え・応答が並ぶことがある。
export function unanswered(messages: Message[]): Message | undefined {
  const last = messages.filter((m) => m.role === "user" && !m.answer && !m.order).at(-1);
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
