// 誤りを画面に出す文にする（作り方はここ 1 つだけ。#1731）。
// String(e) は「ApiError: …」のように型の名前が付くので使わない。Error は本文だけ、文字列はそのまま、
// それ以外（本文の無い誤り・オブジェクトなど）は決まった文にする。
export const UNKNOWN_ERROR_TEXT =
  "誤りが起きました（詳しい内容は分かりません）";

export function errorMessage(e: unknown): string {
  if (e instanceof Error) return e.message || UNKNOWN_ERROR_TEXT;
  if (typeof e === "string" && e !== "") return e;
  return UNKNOWN_ERROR_TEXT;
}
