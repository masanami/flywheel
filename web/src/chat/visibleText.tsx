import type { ReactNode } from "react";

// 見た目に現れない・見た目の順を変える文字（制御文字・表示の向きを変える文字・ゼロ幅文字など）。改行とタブは除く。
const HIDDEN =
  /^(?![\n\t])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]$/u;
const EMOJI = /^\p{Emoji}$/u;
const ZWJ = 0x200d;

// 絵文字の並びをつなぐ文字（ZWJ）と異体字セレクタか。絵文字の後ろにあるときは、絵文字の一部として印にしない。
function isEmojiJoiner(c: number): boolean {
  return (
    c === ZWJ || (c >= 0xfe00 && c <= 0xfe0f) || (c >= 0xe0100 && c <= 0xe01ef)
  );
}

// 見えない文字を <U+XXXX> の形の目に見える印に置き換えて描く。印は元の文と見分けられる要素にする。
export function visibleText(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  let plain = "";
  // prevEmoji は、直前の文字が絵文字か、絵文字に続けてそのまま出した異体字セレクタか。
  let prevEmoji = false;
  for (const ch of text) {
    const c = ch.codePointAt(0) ?? 0;
    const joiner = isEmojiJoiner(c);
    if (!HIDDEN.test(ch) || (joiner && prevEmoji)) {
      plain += ch;
      prevEmoji = joiner ? c !== ZWJ : EMOJI.test(ch);
      continue;
    }
    prevEmoji = false;
    if (plain !== "") out.push(plain);
    plain = "";
    const code = c.toString(16).toUpperCase().padStart(4, "0");
    // 同じ文を同じ順に分けるので、位置が識別になる
    out.push(
      <span key={out.length} className="chat-hidden-char">
        {`<U+${code}>`}
      </span>,
    );
  }
  if (plain !== "") out.push(plain);
  return out;
}
