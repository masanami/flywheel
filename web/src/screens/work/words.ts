export const WORK_CATEGORIES = [
  ["in_progress", "進行中"],
  ["stopped", "停止"],
  ["awaiting_human", "あなた待ち"],
  ["queued", "順番待ち"],
  ["unknown", "不明"],
] as const;
export type WorkCategory = (typeof WORK_CATEGORIES)[number][0];

export const WORK_HELP: Partial<Record<WorkCategory, string>> = {
  stopped:
    "使用量の上限や予算などで止まっているもの。上限回復の時刻が分かれば添えますが、自動再開はしません。",
  queued: "先に終わるべき課題や、同時に走らせる枠が空くのを待っているもの。",
};

export const STOP_REASONS: Record<string, string> = {
  rate_limited: "使用量の上限",
  budget: "予算の上限",
};
export const QUEUED_REASONS: Record<string, string> = {
  unmet_dependencies: "前提の課題の完了待ち",
  slots_full: "同時に走らせる枠の空き待ち",
};

export const WORK_UNKNOWN = "状態を読めません";
