import { expect, it } from "vitest";
import { costNote, formatUsd } from "./usd.ts";

// #1732: 金額の書き方は formatUsd の 1 つ。既定は「0.42 USD」（小数 2 桁まで・末尾の 0 を落とす）。
it("#1732: 既定は「N USD」で、小数 2 桁までにして末尾の 0 を落とす", () => {
  expect(formatUsd(0.42)).toBe("0.42 USD");
  expect(formatUsd(1.9429)).toBe("1.94 USD");
  expect(formatUsd(2)).toBe("2 USD");
  expect(formatUsd(0.4)).toBe("0.4 USD");
  expect(formatUsd(0)).toBe("0 USD");
});

it("#1732: 対話の欄の形（dollar）は「$0.42」で小数 2 桁を保つ（AC-154）", () => {
  expect(formatUsd(0.42, { dollar: true })).toBe("$0.42");
  expect(formatUsd(0.4, { dollar: true })).toBe("$0.40");
  expect(formatUsd(0, { dollar: true })).toBe("$0.00");
});

it("#1732: 額の出どころを後ろに添える（概算・実費未確定）。それ以外は添えない", () => {
  expect(formatUsd(1.5, { note: "estimated" })).toBe("1.5 USD（概算）");
  expect(formatUsd(2, { note: "unknown" })).toBe("2 USD（実費未確定）");
  expect(formatUsd(2, { note: null })).toBe("2 USD");
  expect(formatUsd(0.42, { dollar: true, note: "estimated" })).toBe(
    "$0.42（概算）",
  );
});

it("#1732: costNote は run の cost_source を添え書きの種類にする（知らない値は添えない）", () => {
  expect(costNote("estimated")).toBe("estimated");
  expect(costNote("unknown")).toBe("unknown");
  expect(costNote("actual")).toBeNull();
  expect(costNote(null)).toBeNull();
});
