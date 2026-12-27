import { expect, test } from "vitest";
import { label, measured, money, rate, span, verdict } from "./format.ts";

test("未計測・ゼロ・微小な額を区別する", () => {
  expect(money(null)).toBe("未計測");
  expect(money(0)).toBe("$0");
  expect(money(0.000004)).toBe("$0.01未満");
  expect(money(0.01)).toBe("$0.01");
});

test("一部だけ計測できた合計は、下限だと分かる", () => {
  const u = { tokens: 1200, tokensUnknown: 1, cost: 0.000004, costUnknown: 0, calls: 3 };
  expect(measured(u, "tokens")).toEqual({ text: "1,200＋", note: "3 回中 1 回は未計測" });
  expect(measured(u, "cost").note).toContain("$0.0000040");
  expect(measured({ ...u, calls: 0, tokens: null, cost: null }, "cost").text).toBe("—");
});

test("対象が無い割合と時間をゼロにしない", () => {
  expect(rate(0, 0)).toBe("—");
  expect(rate(0, 2)).toBe("0%");
  expect(span(null)).toBe("未計測");
  expect(span(61 * 60000)).toBe("1時間1分");
});

test("ごく短い所要時間を、ゼロや未計測と区別する", () => {
  expect(span(null)).toBe("未計測");
  expect(span(0)).toBe("0.0秒");
  expect(span(1)).toBe("0.1秒未満");
  expect(span(49)).toBe("0.1秒未満");
});

test.each([0.5, 1.5, 49.5])("整数でない所要時間 %d ミリ秒の表示は変えない", (ms) => {
  expect(span(ms)).toBe("0.0秒");
});

test.each([
  [50, "0.1秒"],
  [100, "0.1秒"],
  [1500, "1.5秒"],
  [10000, "10秒"],
  [60000, "1分"],
  [3600000, "1時間"],
])("0.0秒に丸まらない所要時間 %i ミリ秒は %s と表示する", (ms, text) => {
  expect(span(ms)).toBe(text);
});

test("指摘への判断を、検査の合否と同じ言葉で示さない", () => {
  expect(verdict("review", "fail")).toBeUndefined();
  expect(verdict("judge", "fail")).toBe("今回直す指摘あり");
  expect(label("found")).toBe("指摘あり");
  expect(label("kept")).toBe("後続候補");
});
