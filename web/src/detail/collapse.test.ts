import { describe, expect, it } from "vitest";
import { collapseUnchangedObservations } from "./History.tsx";

const row = (
  key: string,
  at: string,
  unchanged: boolean,
  task: string | null = "T",
) => ({
  key,
  at,
  kind: "run" as const,
  task,
  who: "w",
  quote: null,
  what: "委譲",
  detail: "成功",
  unchanged,
});

describe("collapseUnchangedObservations", () => {
  it("束ねる: 同じタスクの連続した変化なしの確認を 1 件にする", () => {
    const out = collapseUnchangedObservations([
      row("a", "2026-12-01T15:40:00Z", true),
      row("b", "2026-12-01T15:00:00Z", true),
      row("c", "2026-12-01T14:02:00Z", true),
    ]);
    expect(out).toHaveLength(1);
    expect(out[0]?.what).toContain("状態確認 3 回・変化なし");
    expect(out[0]?.members).toHaveLength(3);
  });

  it("間に別の出来事があれば切る", () => {
    const out = collapseUnchangedObservations([
      row("a", "3", true),
      row("x", "2", false),
      row("b", "1", true),
    ]);
    expect(out.map((r) => r.key)).toEqual(["a", "x", "b"]);
  });

  it("別のタスクの確認は束ねない", () => {
    const out = collapseUnchangedObservations([
      row("a", "2", true, "T1"),
      row("b", "1", true, "T2"),
    ]);
    expect(out).toHaveLength(2);
  });
});
