// 下書きの問いの短い題名（仕様 2.4）。題名が記録に無いとき、問いの最初の文を使う。
// 最初の文は、最初の「。」「？」「?」「！」「!」か改行までとし（句点は含める）、60 字を超えたら 60 字で切って「…」を付ける。
// 数えるのは文字（サロゲートペアを 1 字に数える）。
export const FIRST_SENTENCE_MAX = 60;

export function firstSentence(question: string): string {
  const text = question.trim();
  const chars = Array.from(text);
  let end = chars.length;
  for (let i = 0; i < chars.length; i++) {
    const c = chars[i];
    if (c === "\n" || c === "\r") {
      end = i;
      break;
    }
    if ("。？?！!".includes(c as string)) {
      end = i + 1;
      break;
    }
  }
  const head = chars.slice(0, end).join("").trim();
  const headChars = Array.from(head);
  if (headChars.length > FIRST_SENTENCE_MAX)
    return `${headChars.slice(0, FIRST_SENTENCE_MAX).join("")}…`;
  return head;
}
