// 「着手まで」の前と後の比べ（GET …/before-start-metrics）の偽の応答。値は架空のもの。
// 変更は 3 つ（新しい順）。選んだ変更ごとに、前と後の件数・答えの数を持つ。件数が 10 件より少ない側も含める。
// 課題の識別は持たない（既存の偽の課題の ID と重ならない）。

import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  BeforeStartChange,
  BeforeStartMetricsResponse,
  BeforeStartReference,
  BeforeStartSide,
} from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const reference = (
  r: Partial<BeforeStartReference> = {},
): BeforeStartReference => ({
  chat_cost_usd: 0.42,
  criteria_count: 7.5,
  criteria_per_request_item: 1.2,
  decision_changes: 0.3,
  draft_and_plan_cost_usd: 1.85,
  draft_attempts: 1.4,
  draft_questions: 2.1,
  plan_rejections: 0.2,
  replans: 1.2,
  request_differences: 1.6,
  wait_hours: 5,
  ...r,
});

const side = (
  count: number,
  good: number,
  fair: number,
  poor: number,
  reasons: [number, number, number, number],
  ref: BeforeStartReference = reference(),
): BeforeStartSide => ({
  answered: good + fair + poor,
  count,
  fair,
  good,
  poor,
  reasons: {
    hard_to_use: reasons[3],
    not_enough: reasons[1],
    too_much: reasons[0],
    wrong_direction: reasons[2],
  },
  reference: ref,
});

const CHANGES: BeforeStartChange[] = [
  {
    date: "2026-12-19",
    items: [
      { kind: "flywheel_update", path: null, target: "planner" },
      { kind: "user_document", path: "CLAUDE.md", target: "chat" },
    ],
  },
  {
    date: "2026-12-12",
    items: [
      {
        kind: "user_document",
        path: "positions/harness.md",
        target: "planner",
      },
    ],
  },
  {
    date: "2026-12-03",
    items: [{ kind: "flywheel_update", path: null, target: "spec_draft" }],
  },
];

const SIDES: Record<
  string,
  { before: BeforeStartSide; after: BeforeStartSide }
> = {
  "2026-12-19": {
    before: side(24, 9, 4, 2, [3, 1, 1, 0]),
    after: side(
      8,
      5,
      1,
      0,
      [0, 1, 0, 0],
      reference({ replans: 0.8, wait_hours: 6, decision_changes: 0 }),
    ),
  },
  "2026-12-12": {
    before: side(9, 3, 1, 0, [0, 1, 0, 0]),
    after: side(24, 9, 4, 2, [3, 1, 1, 0]),
  },
  "2026-12-03": {
    before: side(
      10,
      0,
      0,
      0,
      [0, 0, 0, 0],
      reference({ decision_changes: null, chat_cost_usd: null }),
    ),
    after: side(9, 3, 1, 0, [0, 1, 0, 0]),
  },
};

export function beforeStartMock(
  ctx: MockContext,
): Pick<ApiClient, "beforeStartMetrics"> {
  return {
    async beforeStartMetrics(
      name,
      change,
    ): Promise<BeforeStartMetricsResponse> {
      await ctx.wait();
      ctx.wsOf(name);
      const date = change ?? CHANGES[0]?.date;
      const selected = CHANGES.find((c) => c.date === date);
      const sides = date === undefined ? undefined : SIDES[date];
      if (!selected || !sides)
        throw new ApiError(
          "validation_failed",
          "change は一覧にある変更の日付を指定してください",
          400,
        );
      return structuredClone({
        after: sides.after,
        before: sides.before,
        changes: CHANGES,
        selected,
      });
    },
  };
}
