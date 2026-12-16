import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import { Markdown } from "./markdown/Markdown.tsx";
import { prototypeFileHref, prototypeHref } from "./prototypeHref.ts";

const P = ".flywheel/request-inbox/prototypes/";
const map = (url: string) => prototypeHref("tom", url);

function chat(text: string) {
  return render(<Markdown text={text} mapHref={map} />).container;
}

// 仕様 docs/features/prototype-links.md「検証方法」の「対話の欄のリンク」（AC-53a652e1）
it.each([
  [`${P}notify/`, "/prototypes/tom/notify/"],
  [`${P}notify/index.html`, "/prototypes/tom/notify/index.html"],
  [`${P}通知/v1/`, `/prototypes/tom/${encodeURIComponent("通知")}/v1/`],
  [`${P}a%20b/x%20y.html`, "/prototypes/tom/a%20b/x%20y.html"],
  [`${P}notify/#top`, "/prototypes/tom/notify/#top"],
  [`${P}notify/a.html?x=1#h`, "/prototypes/tom/notify/a.html?x=1#h"],
])("AC-53a652e1: %s は配る口の URL になる", (href, want) => {
  expect(prototypeHref("tom", href)).toBe(want);
});

it("AC-53a652e1: 日本語・空白の名前は <> で書いても二重に符号化せず、新しいタブで開く属性が付く", () => {
  const a = chat(`[試作](<${P}通知 の/index.html>)`).querySelector("a");
  expect(a?.getAttribute("href")).toBe(
    `/prototypes/tom/${encodeURIComponent("通知 の")}/index.html`,
  );
  expect(a?.getAttribute("target")).toBe("_blank");
  expect(a?.getAttribute("rel")).toBe("noopener noreferrer");
});

it("AC-53a652e1: ワークスペースの名前は会話のものが入る", () => {
  expect(prototypeHref("seed", `${P}n/`)).toBe("/prototypes/seed/n/");
});

// 「リンクにしないもの」（AC-53ecc034）
it.each([
  ".flywheel/store.db",
  ".flywheel/request-inbox/notify.md",
  `${P}../notify.md`,
  `${P}notify/../../x`,
  `${P}%2e%2e/notify.md`,
  `${P}%2E%2e/x`,
  `${P}a%2Fb/`,
  `${P}a%5Cb/`,
  `${P}a%00b/`,
  `${P}%E0%A4%A/`,
  `${P}`,
  `${P}?x=1`,
  `${P}/x`,
  "/prototypes/tom/notify/",
  "javascript:alert(1)",
])("AC-53ecc034: %s はリンクにならず文字のまま出る", (href) => {
  expect(prototypeHref("tom", href)).toBeNull();
  const c = chat(`[x](${href})`);
  expect(c.querySelector("a")).toBeNull();
  expect(c.textContent).toBe(`[x](${href})`);
});

it("AC-53a652e1: http・https のリンクは、渡した関数に関わらずそのまま", () => {
  const a = chat("[x](https://example.com/a)").querySelector("a");
  expect(a?.getAttribute("href")).toBe("https://example.com/a");
});

it("AC-53ecc034: 関数を渡さない Markdown（ほかの画面）では試作のパスがリンクにならない", () => {
  const c = render(<Markdown text={`[x](${P}notify/)`} />).container;
  expect(c.querySelector("a")).toBeNull();
  expect(c.textContent).toBe(`[x](${P}notify/)`);
});

// flywheel#2125: 課題の詳細の「試作を開く」の行き先。名前とファイル名を 1 要素ずつ符号化して、二重に符号化しない。
it.each([
  ["notify", "index.html", "/prototypes/tom/notify/index.html"],
  [
    "通知 まとめ",
    "a b.html",
    "/prototypes/tom/%E9%80%9A%E7%9F%A5%20%E3%81%BE%E3%81%A8%E3%82%81/a%20b.html",
  ],
  ["notify", "100%.html", "/prototypes/tom/notify/100%25.html"],
  ["notify", "a#b.html", "/prototypes/tom/notify/a%23b.html"],
  ["notify", "a?b.html", "/prototypes/tom/notify/a%3Fb.html"],
  ["100%", "x.html", "/prototypes/tom/100%25/x.html"],
])("prototypeFileHref(%s, %s) は %s になる", (name, file, want) => {
  expect(prototypeFileHref("tom", name, file)).toBe(want);
});

it.each([
  ["..", "x.html"],
  ["notify", ".."],
  ["a/b", "x.html"],
  ["notify", "a\\b"],
  ["", "x.html"],
])("prototypeFileHref(%j, %j) は行き先を作らず null", (name, file) => {
  expect(prototypeFileHref("tom", name, file)).toBeNull();
});
