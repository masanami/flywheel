import { expect, it } from "vitest";
import { greetingOf, mergedSummary } from "./greeting.ts";

const H = 3600_000;
const at = (h: number, min = 0) => new Date(2026, 11, 6, h, min); // ローカル時刻

it.each([
  // [いまの時刻, 経過 ms, 期待]
  [at(9), 59 * 60_000, null],
  [at(9), 1 * H, ["おはようございます", "1 時間ぶり"]],
  [at(5), 7 * H, ["おはようございます", "7 時間ぶり"]],
  [at(4, 59), 7 * H, ["こんばんは", "7 時間ぶり"]],
  [at(10), 23 * H, ["こんにちは", "23 時間ぶり"]],
  [at(17, 59), 24 * H, ["こんにちは", "1 日ぶり"]],
  [at(18), 47 * H, ["こんばんは", "1 日ぶり"]],
  [at(12), 48 * H, ["こんにちは", "2 日ぶり"]],
  [at(8), 72 * H, ["おひさしぶりです", "3 日ぶり"]],
  [at(23), 10 * 24 * H, ["おひさしぶりです", "10 日ぶり"]],
  [at(12), -H, null],
] as const)("挨拶: %s・経過 %s ms", (now, elapsed, want) => {
  const got = greetingOf(now, now.getTime() - elapsed);
  expect(got === null ? null : [got.hello, got.since]).toEqual(want);
});

it("読めない時刻は見出しを出さない", () => {
  expect(greetingOf(new Date(), Number.NaN)).toBeNull();
});

const notice = (kind: string, at: string) => ({ kind, at });
it("main マージの数: 期間内の released だけを数え、上限の件数すべてが期間内なら「以上」", () => {
  const since = Date.parse("2026-12-06T00:00:00Z");
  expect(mergedSummary([], since)).toEqual({ count: 0, atLeast: false });
  expect(
    mergedSummary(
      [
        notice("released", "2026-12-06T05:00:00Z"),
        notice("task_added", "2026-12-06T04:00:00Z"),
        notice("released", "2026-12-05T05:00:00Z"),
      ],
      since,
    ),
  ).toEqual({ count: 1, atLeast: false });
  const twenty = Array.from({ length: 20 }, () =>
    notice("released", "2026-12-06T05:00:00Z"),
  );
  expect(mergedSummary(twenty, since)).toEqual({ count: 20, atLeast: true });
});
