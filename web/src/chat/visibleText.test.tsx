import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import { ActivityList } from "./ActivityList.tsx";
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

it("絵文字の後ろの ZWJ と異体字セレクタは、絵文字の一部としてそのまま出す", () => {
  const s =
    "家族 \u{1F468}\u{1F3FD}\u200D\u{1F469} \u{1F468}\u200D\u{1F469}\u200D\u{1F467} 炎 \u2764\uFE0F\u200D\u{1F525} 1\uFE0F\u20E3";
  expect(shown(s)).toBe(s);
});

it("絵文字の後ろでない ZWJ・異体字セレクタは印にする", () => {
  expect(shown("a\u200Db\uFE0F \u200D\u{1F525}")).toBe(
    "a<U+200D>b<U+FE0F> <U+200D>\u{1F525}",
  );
  // 数字の後ろ・異体字セレクタの重なり・補助の異体字セレクタも印にする
  expect(shown("file1\u200D.txt 2\uFE0F")).toBe("file1<U+200D>.txt 2<U+FE0F>");
  expect(shown("\u{1F525}\uFE0F\uFE0F\u{E0100}")).toBe(
    "\u{1F525}\uFE0F<U+FE0F><U+E0100>",
  );
  // 後ろが絵文字でない ZWJ は、絵文字の直後でも印にする（ZWJ の連続・文字・文の終わり）
  expect(shown("\u{1F468}\u200D\u200D")).toBe("\u{1F468}<U+200D><U+200D>");
  expect(shown("\u{1F468}\u200Dabc")).toBe("\u{1F468}<U+200D>abc");
  expect(shown("\u2764\uFE0F\u200D.")).toBe("\u2764\uFE0F<U+200D>.");
  expect(shown("\u{1F468}\u200D")).toBe("\u{1F468}<U+200D>");
});

it("道具の一覧の道具の名前と対象も、見えない文字を印にする", () => {
  const { container } = render(
    <ActivityList
      activity={[
        {
          id: "t1",
          state: "running",
          tool: "Ba\u200Bsh",
          target: "rm \u202Ea",
        },
      ]}
    />,
  );
  expect(container.querySelector("li b")?.textContent).toBe("Ba<U+200B>sh");
  expect(container.querySelector("li code")?.textContent).toBe("rm <U+202E>a");
});
