import { describe, expect, it } from "vitest";
import { formatWaited } from "./waited.ts";

const NOW = Date.parse("2026-12-06T12:00:00.000Z");
const ago = (ms: number) => new Date(NOW - ms).toISOString();
const MIN = 60_000;
const HOUR = 60 * MIN;

describe("formatWaited", () => {
  it("時刻が無い行は何も出さない", () => {
    expect(formatWaited(null, NOW)).toBeNull();
  });
  it("1 時間未満は「n 分待ち」", () => {
    expect(formatWaited(ago(30 * MIN), NOW)).toBe("30 分待ち");
    expect(formatWaited(ago(59 * MIN + 59_000), NOW)).toBe("59 分待ち");
  });
  it("1 分未満（と未来の時刻）は「1 分待ち」", () => {
    expect(formatWaited(ago(10_000), NOW)).toBe("1 分待ち");
    expect(formatWaited(ago(-5 * MIN), NOW)).toBe("1 分待ち");
  });
  it("1 時間以上は「n 時間待ち」（切り捨て。24 時間を超えても時間のまま）", () => {
    expect(formatWaited(ago(HOUR), NOW)).toBe("1 時間待ち");
    expect(formatWaited(ago(5 * HOUR + 59 * MIN), NOW)).toBe("5 時間待ち");
    expect(formatWaited(ago(30 * HOUR), NOW)).toBe("30 時間待ち");
  });
});
