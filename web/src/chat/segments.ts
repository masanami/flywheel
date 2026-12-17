import type {
  ChatActivity,
  ChatMessage,
  ChatPrompt,
  ChatQuestion,
} from "../api/types.gen.ts";

// 返事 1 つ（返事の行 1 つ）を、問いの所で区切って並べる（docs/features/chat-session.md「返事を問いの所で区切って見せる（S3）」）。
// 返事の行は分けず、区切りは画面だけが行う。位置は core が問いを記録するときに数えた値
// （問いより前の本文のコードポイントの数と、問いより前に使い始めた道具の数）。

export interface ReplyPart {
  kind: "reply";
  key: string;
  body: string;
  activity: readonly ChatActivity[];
  // 許可の確認と、返事の合間に断った問いの結果（記録の順）
  prompts: readonly ChatPrompt[];
  // 返事の終わり方の文を出すか（返事の最後の区切りだけ）
  last: boolean;
}
export interface QuestionPart {
  kind: "question";
  key: string;
  prompt: ChatPrompt;
}
export interface AnswerPart {
  kind: "answer";
  key: string;
  prompt: ChatPrompt;
}
export type Part = ReplyPart | QuestionPart | AnswerPart;

// 区切りの前後の空行（空白だけの行）を落とす。行の中の空白は残す。
export function trimBlankLines(s: string): string {
  return s.replace(/^(?:[ \t]*\r?\n)+/, "").replace(/(?:\r?\n[ \t]*)+$/, "");
}

const isPositioned = (p: ChatPrompt) =>
  p.kind === "question" && p.state !== "denied";

export function splitReply(m: ChatMessage, hasNote: boolean): Part[] {
  const questions = m.prompts
    .filter(isPositioned)
    .slice()
    .sort((a, b) => a.id - b.id);
  const real = questions.some((q) => q.position !== null);
  const chars = Array.from(m.body);
  const bodyLen = chars.length;
  // 返事の合間に断った問いは区切りにせず、返事の最後に出す
  const denied = m.prompts
    .filter((p) => p.kind === "question" && p.state === "denied")
    .slice()
    .sort((a, b) => a.id - b.id);
  const permissions = m.prompts.filter((p) => p.kind !== "question");

  const parts: Part[] = [];
  let fromBody = 0;
  let fromActivity = 0;
  let fromId = Number.NEGATIVE_INFINITY;
  let segKey = "start";

  const reply = (
    toBody: number,
    toActivity: number,
    toId: number,
    last: boolean,
  ) => {
    // 位置のある問いが無い返事は区切らない（本文の全部を最初の区切りに出す）
    const body = real
      ? trimBlankLines(chars.slice(fromBody, toBody).join(""))
      : parts.some((p) => p.kind === "reply")
        ? ""
        : m.body;
    const activity = m.activity.slice(fromActivity, toActivity);
    const prompts = [
      ...permissions.filter((p) => p.id > fromId && p.id < toId),
      ...(last ? denied : []),
    ].sort((a, b) => a.id - b.id);
    const empty = body === "" && activity.length === 0 && prompts.length === 0;
    if (empty && !(last && (hasNote || parts.length === 0))) return;
    parts.push({
      kind: "reply",
      key: `r-${segKey}`,
      body,
      activity,
      prompts,
      last,
    });
  };

  for (const q of questions) {
    // 位置が無い問い（この変更より前の問い）は、返事の全部の後ろに置く
    const toBody = q.position
      ? Math.min(q.position.body_chars, bodyLen)
      : bodyLen;
    const toActivity = q.position
      ? Math.min(q.position.activity_count, m.activity.length)
      : m.activity.length;
    const b = Math.max(toBody, fromBody);
    const a = Math.max(toActivity, fromActivity);
    reply(b, a, q.id, false);
    parts.push({ kind: "question", key: `q-${q.id}`, prompt: q });
    if (q.state === "answered" && q.answer?.answers) {
      parts.push({ kind: "answer", key: `a-${q.id}`, prompt: q });
    }
    fromBody = b;
    fromActivity = a;
    fromId = q.id;
    segKey = `after-${q.id}`;
  }
  reply(bodyLen, m.activity.length, Number.POSITIVE_INFINITY, true);
  return parts;
}

// 答えた問いの「どれを選んだか」。記録した答えの文から決める。
export interface Picked {
  options: boolean[];
  other: string | null;
}

export function pickedOf(q: ChatQuestion, answer: string): Picked {
  const options = q.options.map(() => false);
  if (!q.multi_select) {
    const i = q.options.findIndex((o) => o.label === answer);
    if (i >= 0) {
      options[i] = true;
      return { options, other: null };
    }
    return { options, other: answer === "" ? null : answer };
  }
  // 見出しの完全一致を、選択肢の順に答えの先頭から取り除く（見出しに「, 」を含んでもよい）
  let s = answer;
  q.options.forEach((o, i) => {
    if (s === o.label) {
      options[i] = true;
      s = "";
    } else if (s.startsWith(`${o.label}, `)) {
      options[i] = true;
      s = s.slice(o.label.length + 2);
    }
  });
  return { options, other: s === "" ? null : s };
}
