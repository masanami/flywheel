import { describe, expect, it } from "vitest";
import { NO_PRIORITY_LABEL, priorityLabel } from "./labels.ts";

describe("priorityLabel", () => {
  it("P0〜P4 は語に写し、互いに異なる", () => {
    const words = ["P0", "P1", "P2", "P3", "P4"].map(priorityLabel);
    expect(new Set(words).size).toBe(5);
    for (const [i, w] of words.entries())
      expect(w.startsWith(`P${i}`)).toBe(true);
  });
  it("null は優先度なし、知らない値は値のまま出す", () => {
    expect(priorityLabel(null)).toBe(NO_PRIORITY_LABEL);
    expect(priorityLabel("P9")).toBe("P9");
    expect(priorityLabel("toString")).toBe("toString");
  });
});
