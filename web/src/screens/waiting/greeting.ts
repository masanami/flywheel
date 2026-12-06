// 前に画面を開いてからの経過で変わる挨拶の見出しと、その間の要約の規則（時計は呼び出し側が渡す）。

export const GREETING_MIN_MS = 60 * 60 * 1000;
const HOUR_MS = GREETING_MIN_MS;
const DAY_MS = 24 * HOUR_MS;
const LONG_ABSENCE_DAYS = 3;

export interface Greeting {
  hello: string;
  since: string;
}

// 5〜10 時は朝・10〜18 時は昼・18〜5 時は夜。3 日以上空いたら時間帯に関わらず「おひさしぶりです」。
// 経過が 1 時間未満（読めない値・時計の逆戻りを含む）なら null（見出しごと出さない）。
export function greetingOf(now: Date, lastOpenedMs: number): Greeting | null {
  const elapsed = now.getTime() - lastOpenedMs;
  if (!Number.isFinite(elapsed) || elapsed < GREETING_MIN_MS) return null;
  const days = Math.floor(elapsed / DAY_MS);
  const since =
    days >= 1 ? `${days} 日ぶり` : `${Math.floor(elapsed / HOUR_MS)} 時間ぶり`;
  if (days >= LONG_ABSENCE_DAYS) return { hello: "おひさしぶりです", since };
  const h = now.getHours();
  const hello =
    h >= 5 && h < 10
      ? "おはようございます"
      : h >= 10 && h < 18
        ? "こんにちは"
        : "こんばんは";
  return { hello, since };
}

// 最後に開いた時刻と、そのとき見えていた待ちの行の識別。ブラウザの localStorage にエージェントごとに持つ。
export interface OpenedStamp {
  at: number;
  keys: string[];
}

const keyOf = (agent: string) => `flywheel.lastOpened.${agent}`;

// 保存が使えない・読めない・形が違うときは null（見出しも要約も出さない。画面は壊さない）。
export function readStamp(agent: string): OpenedStamp | null {
  try {
    const raw = window.localStorage.getItem(keyOf(agent));
    if (raw === null) return null;
    const v: unknown = JSON.parse(raw);
    if (typeof v !== "object" || v === null) return null;
    const { at, keys } = v as { at?: unknown; keys?: unknown };
    if (typeof at !== "number" || !Number.isFinite(at)) return null;
    if (!Array.isArray(keys) || !keys.every((k) => typeof k === "string"))
      return null;
    return { at, keys };
  } catch {
    return null;
  }
}

export function writeStamp(agent: string, stamp: OpenedStamp): void {
  try {
    window.localStorage.setItem(keyOf(agent), JSON.stringify(stamp));
  } catch {
    // 保存できなくても画面は続ける。
  }
}

// 知らせの API は新しい順に直近この件数までしか返さない（正本は internal/core/notices.go の noticeLimit）。
export const NOTICES_CAP = 20;

// 期間内の main マージの数。返された件数が上限で、いちばん古い知らせも期間内なら、期間の途中で切れている。
export function mergedSummary(
  notices: readonly { kind: string; at: string }[],
  sinceMs: number,
): { count: number; atLeast: boolean } {
  const time = (n: { at: string }) => Date.parse(n.at);
  const count = notices.filter(
    (n) => n.kind === "released" && time(n) > sinceMs,
  ).length;
  const truncated =
    notices.length >= NOTICES_CAP && notices.every((n) => time(n) > sinceMs);
  return { count, atLeast: truncated };
}
