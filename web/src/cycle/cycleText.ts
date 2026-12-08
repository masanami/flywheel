import type { CycleSideCode } from "../api/client.ts";
import { CYCLE_END_REASON_LABELS, label } from "../labels.ts";

const NO_TIME_TEXT = "まだありません";

export function cycleEndReasonText(reason: string | null): string {
  return reason === null
    ? NO_TIME_TEXT
    : label(CYCLE_END_REASON_LABELS, reason);
}

// サイクルの側の名前（用語集の「計画の側」「実行の側」「振り返りの側」）。知らない値は値のまま出す。
export const CYCLE_SIDE_LABELS: Record<CycleSideCode, string> = {
  plan: "計画の側",
  exec: "実行の側",
  retro: "振り返りの側",
};

export function cycleSideText(side: string): string {
  return label(CYCLE_SIDE_LABELS, side);
}
