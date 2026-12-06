import {
  CYCLE_END_REASON_LABELS,
  CYCLE_RESULTS,
  CYCLE_RESULT_LABELS,
  type CycleResult,
  label,
} from "../labels.ts";

export const NO_TIME_TEXT = "まだありません";

export function cycleResultText(result: string | null): string {
  if (result === null) return NO_TIME_TEXT;
  return CYCLE_RESULTS.some((r) => r === result)
    ? CYCLE_RESULT_LABELS[result as CycleResult]
    : result;
}

export function cycleEndReasonText(reason: string | null): string {
  return reason === null
    ? NO_TIME_TEXT
    : label(CYCLE_END_REASON_LABELS, reason);
}
