import type { ReactNode } from "react";

// 見た目に現れない・見た目の順を変える文字（制御文字・表示の向きを変える文字・ゼロ幅文字など）。改行とタブは除く。
const HIDDEN =
  /((?![\n\t])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}])/u;

// 見えない文字を <U+XXXX> の形の目に見える印に置き換えて描く。印は元の文と見分けられる要素にする。
export function visibleText(text: string): ReactNode[] {
  // 捕捉つきの分割なので、奇数番目が見えない文字
  return text.split(HIDDEN).map((part, i) => {
    if (i % 2 === 0) return part;
    const code = (part.codePointAt(0) ?? 0)
      .toString(16)
      .toUpperCase()
      .padStart(4, "0");
    return (
      // biome-ignore lint/suspicious/noArrayIndexKey: 同じ文を同じ順に分けるので、位置が識別になる
      <span key={i} className="chat-hidden-char">
        {`<U+${code}>`}
      </span>
    );
  });
}
