import { CYCLE_END_REASON_LABELS, label } from "../labels.ts";

const NO_TIME_TEXT = "まだありません";

export function cycleEndReasonText(reason: string | null): string {
  return reason === null
    ? NO_TIME_TEXT
    : label(CYCLE_END_REASON_LABELS, reason);
}
