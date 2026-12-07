// 「その他」の画面の語。複数の画面が使う語（状態の語・終わった理由の語など）は labels.ts にある。

import type { CycleState } from "../../labels.ts";

export const MORE_TITLE = "その他";
export const MORE_LEAD =
  "日常では使わない画面です。AI が自分で回しているので、ふだんはここを開かなくても仕事は進みます。";

export const CYCLE_HEADING = "サイクル";
export const CYCLE_STATE_LABEL = "状態";
export const CYCLE_SPENT_LABEL = "使った額";
export const CYCLE_END_REASON_LABEL = "最後に終わった理由";
export const CYCLE_UNREADABLE_TEXT = "サイクルの状態を読めませんでした。";

export const LINKS_HEADING = "ほかの画面";
export const OLD_SCREEN_LINKS = [
  { screen: "now", label: "いま進められること" },
  { screen: "challenges", label: "課題" },
  { screen: "followups", label: "フォローアップ" },
  { screen: "cycle", label: "サイクル" },
] as const;
export const ALL_LINK_LABEL = "すべて";

// サイクルの状態の表示の語。状態の型と並びは複数の画面が使うので labels.ts にある。
export const CYCLE_STATE_LABELS: Record<CycleState, string> = {
  running: "サイクル: 実行中",
  idle: "サイクル: 走っていない",
  stale: "サイクル: 止まっているかもしれない",
};
