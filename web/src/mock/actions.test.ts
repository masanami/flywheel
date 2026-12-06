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

describe("サイクルを止める・フォローアップを済みにする／捨てる（偽）", () => {
  it("走っているサイクルを止めると、止める指示が出た旨が GET …/cycle に出る", async () => {
    expect((await api.cycle("alpha")).running?.stop_requested).toBe(false);
    expect(await api.cycleStop("alpha")).toMatchObject({ requested: true });
    expect((await api.cycle("alpha")).running?.stop_requested).toBe(true);
  });
  it("済みにする・捨てるは、1 つでも未でなければどれも変えない", async () => {
    const before = structuredClone(await api.followups("alpha", "all"));
    expect(
      await codeOf(
        api.followupsDone("alpha", { ids: ["F-1", "F-4"], note: "n" }),
      ),
    ).toBe("validation_failed");
    expect(
      await codeOf(
        api.followupsDone("alpha", { ids: ["F-1", "F-1"], note: "n" }),
      ),
    ).toBe("validation_failed");
    expect(
      await codeOf(api.followupsDone("alpha", { ids: [], note: "n" })),
    ).toBe("validation_failed");
    expect(
      await codeOf(api.followupsDrop("alpha", { ids: ["F-1"], reason: " " })),
    ).toBe("validation_failed");
    expect(await api.followups("alpha", "all")).toEqual(before);
    await api.followupsDone("alpha", { ids: ["F-1"], note: "確かめた" });
    await api.followupsDrop("alpha", { ids: ["F-2"], reason: "不要" });
    const open = await api.followups("alpha");
    expect(open.followups.map((f) => f.id)).toEqual(["F-3"]);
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
