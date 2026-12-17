import { expect, it } from "vitest";
import type { ProvisionalDecisionWithStatus } from "../../api/types.gen.ts";
import { groupDecisions } from "./groups.ts";

const d = (
  id: string,
  challenge: string,
  at: string,
  status = "pending",
): ProvisionalDecisionWithStatus =>
  ({
    id,
    challenge_id: challenge,
    challenge_title: challenge,
    challenge_status: "in_progress",
    recorded_at: at,
    review_class: "review",
    status,
  }) as ProvisionalDecisionWithStatus;

it("直した行は未確認の並びの鍵に入らず、直した行だけの課題は未確認のある課題の後ろに並ぶ", () => {
  const list = [
    d("PD-1", "C-1", "2026-12-01", "corrected"),
    d("PD-2", "C-1", "2026-12-03"),
    d("PD-3", "C-2", "2026-12-02"),
    d("PD-4", "C-3", "2026-12-01", "corrected"),
  ];
  const { review } = groupDecisions(list, new Set(["PD-1", "PD-4"]));
  expect(review.map((g) => g.id)).toEqual(["C-2", "C-1", "C-3"]);
  expect(review[2]?.review).toHaveLength(0);
});
