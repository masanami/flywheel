import guidance from "./guidance.json";

// 完了確認の承認の案内。コマンドの例は出さない。
export const COMPLETION_BUTTON_NOTE: string = guidance.completion_button_note;
export const COMPLETION_APPROVED_NOTE: string =
  guidance.completion_approved_note;

// 承認の後に出す、サイクルを始めたかの 1 行。cycle.reason（started・already_running・no_work・disabled・unavailable）から選ぶ。
// 知らない値は unavailable の文にする（始められたと言い切らない）。
export function cycleStartNote(reason: string): string {
  const notes: Record<string, string | undefined> = guidance.cycle_start_notes;
  return notes[reason] ?? guidance.cycle_start_notes.unavailable;
}
