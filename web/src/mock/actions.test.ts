import { beforeEach, describe, expect, it } from "vitest";
import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import { createMockApi } from "./api.ts";
import { MockStore } from "./store.ts";

let api: ApiClient;
beforeEach(() => {
  api = createMockApi(new MockStore(), { latencyMs: 0 });
});

const codeOf = async (p: Promise<unknown>) => {
  try {
    await p;
  } catch (e) {
    if (e instanceof ApiError) return e.code;
    throw e;
  }
  return "ok";
};

describe("サイクルを止める（偽）", () => {
  it("走っているサイクルを止めると、止める指示が出た旨が GET …/cycle に出る", async () => {
    expect((await api.cycle("alpha")).running?.stop_requested).toBe(false);
    expect(await api.cycleStop("alpha")).toMatchObject({ requested: true });
    expect((await api.cycle("alpha")).running?.stop_requested).toBe(true);
  });

  it("側を指定すると、その側だけに止める指示が出る（S4e-2）", async () => {
    const stopOf = async (side: string) =>
      (await api.cycle("alpha")).sides.find((s) => s.side === side)?.running
        ?.stop_requested;
    expect(await stopOf("plan")).toBe(false);
    expect(await api.cycleStop("alpha", "plan")).toMatchObject({
      requested: true,
    });
    expect(await stopOf("plan")).toBe(true);
    expect(await stopOf("exec")).toBe(false);
  });

  it("振り返りの側を指定して止めると、対象を絞り込んでいても、ほかの側は止まらない", async () => {
    await api.setCycleScope("alpha", ["C-18"], false);
    expect(await api.cycleStop("alpha", "retro")).toMatchObject({
      requested: true,
    });
    expect(
      (await api.cycle("alpha")).sides.map((s) => [
        s.side,
        s.state,
        s.running?.stop_requested,
      ]),
    ).toEqual([
      ["plan", "running", false],
      ["exec", "running", false],
      ["retro", "running", true],
    ]);
  });
});

describe("目標を足す・直す・取り下げる（偽）", () => {
  it("足す・直すは一覧に出て、版が違う・取り下げ済みは conflict で書かず、誤りの入力は validation_failed", async () => {
    const { goal } = await api.goalAdd("alpha", {
      statement: "新しい目標",
      due_date: "2027-05-01",
    });
    expect((await api.goals("alpha")).goals.map((g) => g.id)).toContain(
      goal.id,
    );
    expect(
      await codeOf(api.goalAdd("alpha", { statement: " ", due_date: "" })),
    ).toBe("validation_failed");
    expect(
      await codeOf(
        api.goalAdd("alpha", { statement: "x", due_date: "2027-02-30" }),
      ),
    ).toBe("validation_failed");
    expect(
      await codeOf(
        api.goalEdit("alpha", goal.id, {
          statement: "上書き",
          due_date: "",
          expected_updated_at: "2000-01-01T00:00:00.000Z",
        }),
      ),
    ).toBe("conflict");
    const edited = await api.goalEdit("alpha", goal.id, {
      statement: "直した",
      due_date: "",
      expected_updated_at: goal.updated_at,
    });
    expect(edited.goal).toMatchObject({ statement: "直した", due_date: null });
    await api.goalWithdraw("alpha", goal.id, {
      reason: "不要",
      expected_updated_at: edited.goal.updated_at,
    });
    expect((await api.goals("alpha")).goals.map((g) => g.id)).not.toContain(
      goal.id,
    );
    expect(
      await codeOf(
        api.goalEdit("alpha", goal.id, {
          statement: "x",
          due_date: "",
          expected_updated_at: edited.goal.updated_at,
        }),
      ),
    ).toBe("conflict");
  });
});
