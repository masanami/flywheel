import type { Conversation, Message, State, Target } from "./model.ts";

// 前の版の相談は、話題だけで分かれている。
export const conversationOf = (m: Message) => m.conversationId || `past:${m.kind}:${m.targetId}`;

export const about = (c: Conversation, t: Target) => c.kind === t.kind && c.targetId === t.id;

// 話題から相談を開いたときの会話。続きがあれば最後の会話、無ければ新しい会話（空文字）。
export const latest = (s: State, t: Target) => s.conversations.find((c) => about(c, t))?.id || "";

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
export function unanswered(messages: Message[]): Message | undefined {
  const last = messages[messages.length - 1];
  return last?.role === "user" && last.status === "failed" ? last : undefined;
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
