import { expect, it } from "vitest";
import type { WaitingRow } from "../../shell/waitingRows.ts";
import {
  mergeShownOrder,
  snapshotTimes,
  sortTimeOf,
  sortWaitingRows,
} from "./order.ts";

const row = (
  key: string,
  waitStartedAt: string | null,
  kind: WaitingRow["kind"] = "plan_approval",
  raised: string[] = [],
): WaitingRow => ({
  kind,
  key,
  title: key,
  href: null,
  waitStartedAt,
  stalled: false,
  questions: raised.length
    ? raised.map((r, i) => ({
        title: "q",
        href: "",
        hold: { hold_id: `H-${i}`, raised_at: r } as never,
      }))
    : undefined,
});
const keys = (rows: WaitingRow[]) => rows.map((r) => r.key);

it("種類が混ざって、待ち始めた時刻の新しい順になる", () => {
  const rows = [
    row("a", "2026-10-01T00:00:00Z", "completion_approval"),
    row("b", "2026-10-03T00:00:00Z", "slot"),
    row("c", "2026-10-02T00:00:00Z", "plan_approval"),
  ];
  expect(keys(sortWaitingRows(rows))).toEqual(["b", "c", "a"]);
});

it("複数の問いの項目は、いちばん新しい問いの時刻で並ぶ。問いが無ければ課題の時刻", () => {
  const q = row("q", "2026-10-01T00:00:00Z", "answer", [
    "2026-10-01T00:00:00Z",
    "2026-10-05T00:00:00Z",
  ]);
  const empty = row("e", "2026-10-04T00:00:00Z", "answer");
  const plan = row("p", "2026-10-03T00:00:00Z");
  expect(sortTimeOf(q)).toBe(Date.parse("2026-10-05T00:00:00Z"));
  expect(keys(sortWaitingRows([plan, empty, q]))).toEqual(["q", "e", "p"]);
});

it("時刻の無い・読めない項目は最後。同じ時刻や時刻の無いもの同士は元の順を保つ", () => {
  const rows = [
    row("n1", null),
    row("bad", "いつか"),
    row("s1", "2026-10-02T00:00:00Z"),
    row("s2", "2026-10-02T00:00:00Z"),
    row("n2", null),
  ];
  expect(keys(sortWaitingRows(rows))).toEqual(["s1", "s2", "n1", "bad", "n2"]);
});

it("固定した時刻があれば、後から時刻が新しくなっても順を入れ替えない。新しい項目は時刻の位置へ入る", () => {
  const before = [
    row("a", "2026-10-03T00:00:00Z"),
    row("b", "2026-10-02T00:00:00Z"),
  ];
  const frozen = snapshotTimes(before);
  const after = [
    row("a", "2026-10-03T00:00:00Z"),
    row("b", "2026-10-09T00:00:00Z", "answer", ["2026-10-09T00:00:00Z"]),
    row("new", "2026-10-10T00:00:00Z"),
    row("mid", "2026-10-02T12:00:00Z"),
  ];
  expect(keys(sortWaitingRows(after))).toEqual(["new", "b", "a", "mid"]);
  expect(keys(sortWaitingRows(after, frozen))).toEqual([
    "new",
    "a",
    "mid",
    "b",
  ]);
});

it("問いの一覧が読めない問いの行は、課題の待ち始めた時刻で並ぶ（時刻なしにしない）", () => {
  const e = {
    ...row("e", null, "answer"),
    sortFallbackAt: "2026-10-04T00:00:00Z",
  };
  expect(sortTimeOf(e)).toBe(Date.parse("2026-10-04T00:00:00Z"));
  expect(keys(sortWaitingRows([row("p", "2026-10-03T00:00:00Z"), e]))).toEqual([
    "e",
    "p",
  ]);
});

it("開いている間の並びは、増えた行を時刻の位置へ入れ、既存の順と同順位の順を動かさない。消えた行は外す", () => {
  const first = mergeShownOrder(null, [
    row("a", "2026-10-03T00:00:00Z"),
    row("b", "2026-10-02T00:00:00Z"),
    row("n", null),
  ]);
  expect(keys(first.rows)).toEqual(["a", "b", "n"]);
  // 返却順が変わり、既存の行の時刻が新しくなり、行が増減しても既存の順は保つ
  const next = mergeShownOrder(first.shown, [
    row("n", null),
    row("b", "2026-10-09T00:00:00Z"),
    row("new", "2026-10-10T00:00:00Z"),
    row("mid", "2026-10-02T12:00:00Z"),
    row("none", null),
  ]);
  expect(keys(next.rows)).toEqual(["new", "mid", "b", "n", "none"]);
});
