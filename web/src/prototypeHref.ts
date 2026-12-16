// 対話の欄の返事のリンクのうち、行き先が試作の置き場の下を指すものを、試作を配る口の URL に直す。
// 仕様: docs/features/prototype-links.md の「4. 対話の欄のリンク」。safeHref（http:・https: だけを通す判定）とは別で、
// Markdown の部品へは呼び出し側が渡す（対話の欄の返事と会話の全文の返事だけ）。
// 直せないもの（`..` の要素・置き場の外・符号化を解けないもの・置き場そのものなど）は null（書いてある文字のまま出す）。
const PLACE = ".flywheel/request-inbox/prototypes/";

export function prototypeHref(
  workspace: string,
  url: string | null | undefined,
): string | null {
  if (!url?.startsWith(PLACE)) return null;
  // 生の # と ? から後ろは、断片・問い合わせとしてそのまま残す（パスの検査と符号化の対象にしない）
  const cut = url.search(/[#?]/);
  const path = cut < 0 ? url : url.slice(0, cut);
  const tail = cut < 0 ? "" : url.slice(cut);
  const segments = path.slice(PLACE.length).split("/");
  const encoded: string[] = [];
  for (let i = 0; i < segments.length; i++) {
    const raw = segments[i] ?? "";
    // 末尾の / だけが空の要素を許す（試作の名前の要素は空にできない）
    if (raw === "") {
      if (i === segments.length - 1 && i > 0) {
        encoded.push("");
        continue;
      }
      return null;
    }
    let decoded: string;
    try {
      decoded = decodeURIComponent(raw);
    } catch {
      return null;
    }
    if (decoded === "." || decoded === ".." || /[/\\\0]/.test(decoded)) {
      return null;
    }
    encoded.push(encodeURIComponent(decoded));
  }
  return `/prototypes/${encodeURIComponent(workspace)}/${encoded.join("/")}${tail}`;
}

// 課題の詳細の「試作を開く」の行き先。名前とファイル名は、それぞれ 1 要素として符号化してから既存の prototypeHref に渡す
// （生のまま渡すと、`#`・`?` で切れ、`%` が復号されて、`100%.html` や `a#b.html` が壊れる）。直せなければ null。
export function prototypeFileHref(
  workspace: string,
  name: string,
  file: string,
): string | null {
  return prototypeHref(
    workspace,
    `${PLACE}${encodeURIComponent(name)}/${encodeURIComponent(file)}`,
  );
}
