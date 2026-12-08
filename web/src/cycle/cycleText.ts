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

// サイクルの側が受け持つもの（試作 v8 の more.html の「受け持つもの」の列。用語集の各側の説明の要約）。
export const CYCLE_SIDE_DUTIES: Record<CycleSideCode, string> = {
  plan: "取り込み・分類・計画",
  exec: "委譲・完了の検証・main へのマージ",
  retro: "学び・改修の提案",
};

// サイクルの表の列の見出し。
export const CYCLE_TABLE_HEADERS = {
  side: "側",
  state: "状態",
  duties: "受け持つもの",
  spent: "使った額",
  endReason: "最後に終わった理由",
  stop: "止める",
} as const;
