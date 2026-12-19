import { describe, expect, it } from "vitest";
import { firstSentence } from "./firstSentence.ts";

describe("firstSentence（下書きの問いの題名）", () => {
  it("ちょうど 60 字の問いは切らない", () => {
    const q = "あ".repeat(60);
    expect(firstSentence(q)).toBe(q);
  });
  it("61 字の問いは 60 字で切って「…」を付ける", () => {
    expect(firstSentence("あ".repeat(61))).toBe(`${"あ".repeat(60)}…`);
  });
  it("句点の無い問いは全体（60 字以内）を使う", () => {
    expect(firstSentence("どちらの方式にするか")).toBe("どちらの方式にするか");
  });
  it("改行のある問いは最初の行だけを使う", () => {
    expect(firstSentence("最初の行\n二行目の説明")).toBe("最初の行");
  });
  it.each(["。", "？", "?", "！", "!"])(
    "最初の「%s」までを使い、後ろは捨てる",
    (p) => {
      expect(firstSentence(`前半${p}後半の文`)).toBe(`前半${p}`);
    },
  );
  it("最初の文が 60 字を超えるときは、文の途中で切る", () => {
    expect(firstSentence(`${"い".repeat(70)}。次の文`)).toBe(
      `${"い".repeat(60)}…`,
    );
  });
});
