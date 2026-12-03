import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import { visibleText } from "./visibleText.tsx";

const shown = (s: string) =>
  render(<pre>{visibleText(s)}</pre>).container.textContent;

it("表示の向きを変える文字とゼロ幅文字を、目に見える形にする", () => {
  expect(shown("rm \u202Egpj.exe a\u200Bb\uFEFF\u2066c\r")).toBe(
    "rm <U+202E>gpj.exe a<U+200B>b<U+FEFF><U+2066>c<U+000D>",
  );
});

it("改行・タブ・ふつうの文字はそのまま出す", () => {
  const s = "ls -la\n\t日本語 <U+202E> 👍";
  expect(shown(s)).toBe(s);
});

it("置き換えた印は、元の文に書かれた同じ文字列と要素で見分けられる", () => {
  const { container } = render(<pre>{visibleText("<U+200B>\u200B")}</pre>);
  expect(container.querySelectorAll(".chat-hidden-char")).toHaveLength(1);
});
