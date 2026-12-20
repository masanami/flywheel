// 入力欄の文が /compact（圧縮）か。仕様 docs/features/chat-session.md「会話を要約して続ける（/compact。S5）」の送り方。

export const COMPACT_COMMAND = "/compact";

// 前後の空白を除いた文が /compact だけか、直後が空白（半角・全角・改行・タブ）のときだけ圧縮。
// 空白の後の文を前後の空白を除いて instructions にする。圧縮でなければ null。
export function parseCompact(text: string): { instructions: string } | null {
  const t = text.trim();
  if (!t.startsWith(COMPACT_COMMAND)) return null;
  const rest = t.slice(COMPACT_COMMAND.length);
  if (rest === "") return { instructions: "" };
  if (!/^\s/.test(rest)) return null;
  return { instructions: rest.trim() };
}
