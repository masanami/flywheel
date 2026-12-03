import type { ReactNode } from "react";

// 見た目に現れない・見た目の順を変える文字（制御文字・表示の向きを変える文字・ゼロ幅文字など）。改行とタブは除く。
const HIDDEN =
  /^(?![\n\t])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]$/u;
// 絵文字の並びの基になる文字（絵文字と肌の色の修飾）。数字・#・* は含めない（キーキャップは別に扱う）。
const EMOJI = /^[\p{Extended_Pictographic}\p{Emoji_Modifier}]$/u;
const KEYCAP_BASE = /^[0-9#*]$/;
const ZWJ = 0x200d;
const KEYCAP = 0x20e3;

// 異体字セレクタのうち、絵文字の見た目を選ぶもの（U+FE0E・U+FE0F）。
function isEmojiSelector(c: number): boolean {
  return c === 0xfe0e || c === 0xfe0f;
}

// 見えない文字を <U+XXXX> の形の目に見える印に置き換えて描く。印は元の文と見分けられる要素にする。
export function visibleText(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  let plain = "";
  const chars = Array.from(text);
  // state は、絵文字の並びの中でそのまま出してよい次の文字: emoji は絵文字の直後（異体字セレクタか、
  // 後ろが絵文字の ZWJ）、selector は異体字セレクタの直後（後ろが絵文字の ZWJ だけ）、none はどちらでもない。
  let state: "none" | "emoji" | "selector" = "none";
  chars.forEach((ch, i) => {
    const c = ch.codePointAt(0) ?? 0;
    let keep = !HIDDEN.test(ch);
    let next: typeof state = keep && EMOJI.test(ch) ? "emoji" : "none";
    if (
      !keep &&
      c === ZWJ &&
      state !== "none" &&
      EMOJI.test(chars[i + 1] ?? "")
    ) {
      // ZWJ は絵文字と絵文字をつなぐときだけそのまま出す（後ろが絵文字でなければ印にする）
      keep = true;
    } else if (!keep && isEmojiSelector(c) && state === "emoji") {
      keep = true;
      next = "selector";
    } else if (
      !keep &&
      c === 0xfe0f &&
      i > 0 &&
      KEYCAP_BASE.test(chars[i - 1] ?? "") &&
      chars[i + 1]?.codePointAt(0) === KEYCAP
    ) {
      keep = true; // キーキャップ（数字・#・* と U+FE0F と U+20E3）
    }
    state = next;
    if (keep) {
      plain += ch;
      return;
    }
    if (plain !== "") out.push(plain);
    plain = "";
    const code = c.toString(16).toUpperCase().padStart(4, "0");
    // 同じ文を同じ順に分けるので、位置が識別になる
    out.push(
      <span key={out.length} className="chat-hidden-char">
        {`<U+${code}>`}
      </span>,
    );
  });
  if (plain !== "") out.push(plain);
  return out;
}
