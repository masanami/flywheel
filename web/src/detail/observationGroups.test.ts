import { describe, expect, it } from "vitest";
import { contractEventDetail, observationGroupRow } from "./History.tsx";

describe("observationGroupRow", () => {
  it("サーバの束を、件数と最初・最後の時刻の 1 行にする", () => {
    const r = observationGroupRow(
      {
        contract_run_id: 3,
        count: 460,
        first_at: "2026-12-01T14:02:00Z",
        first_run_id: "R-10",
        last_at: "2026-12-01T15:40:00Z",
        last_run_id: "R-1850",
        task_id: "T-1",
      },
      (id) => `タスク ${id}`,
    );
    expect(r.what).toBe("状態確認 460 回・変化なし");
    expect(r.task).toBe("タスク T-1");
    expect(r.at).toBe("2026-12-01T15:40:00Z");
    expect(r.detail).toContain("〜");
  });
});

describe("contractEventDetail", () => {
  it("状態・費用の差・エラーを並べる", () => {
    expect(
      contractEventDetail({
        state: "waiting",
        state_before: "running",
        cost_delta_usd: 2.5,
      }),
    ).toBe("状態 running → waiting・費用 +2.5 USD");
    expect(contractEventDetail({ error: "timed out" })).toBe(
      "エラー: timed out",
    );
    expect(contractEventDetail({})).toBeNull();
  });
});
