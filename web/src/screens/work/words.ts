// 仕事の状態の画面の語。区分の語・並び・停止と順番待ちの理由の語は labels.ts にある（課題の詳細と共用）。
import type { ProgressCategoryKey } from "../../labels.ts";

export const WORK_HELP: Partial<Record<ProgressCategoryKey, string>> = {
  stopped:
    "使用量の上限や予算などで止まっているもの。上限回復の時刻が分かれば添えますが、自動再開はしません。",
  queued: "先に終わるべき課題や、同時に走らせる枠が空くのを待っているもの。",
};

export const WORK_UNKNOWN = "状態を読めません";
