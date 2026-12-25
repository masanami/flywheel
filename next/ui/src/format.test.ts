import { expect, test } from "vitest";
import { measured, money, rate, span } from "./format.ts";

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
