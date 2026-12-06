import type { WaitingKind } from "../../shell/waiting.ts";

export const WAITING_TITLE = "あなた待ち";
export const WAITING_READ_ERROR = "判断待ちを読めませんでした。";
export const AI_TITLE = "AI が対応中";
export const AI_EMPTY = "AI が対応中の課題はありません。";
export const AI_READ_ERROR = "AI が対応中の課題を読めませんでした。";
export const PARENT_REASON = "親のエージェントの番";
export const SUPERVISOR_REASON = "スーパーバイザーが確認中";
export const SLOT_ACTION = "対話の欄で相談する";

export const DISPLAY_KINDS: readonly WaitingKind[] = [
  "completion_approval",
  "answer",
  "plan_approval",
  "operation",
  "discrepancy",
  "budget",
  "triage",
  "slot",
];

// 新画面の 4 区分。旧画面・課題の詳細で使う WaitingKind とは別にする。
type WaitingCategory =
  | "completion"
  | "question"
  | "proposal"
  | "plan"
  | "other";

// 計画の承認待ちのうち、Issue から取り込んだものは「提案」の種類にする（提案を作る仕組みができるまでの決め方）。
export const PROPOSAL_SOURCE = "issue";
export const isProposal = (kind: WaitingKind, source?: string): boolean =>
  kind === "plan_approval" && source === PROPOSAL_SOURCE;
export const PROPOSAL_ACTION = "採用";
export const OPEN_ACTION = "開く";
export const CLOSE_ACTION = "閉じる";

export function categoryOf(row: {
  kind: WaitingKind;
  source?: string;
}): WaitingCategory {
  if (isProposal(row.kind, row.source)) return "proposal";
  return CATEGORY_OF[row.kind];
}

export const CATEGORY_OF: Record<WaitingKind, WaitingCategory> = {
  completion_approval: "completion",
  answer: "question",
  plan_approval: "plan",
  operation: "other",
  discrepancy: "other",
  budget: "other",
  triage: "other",
  slot: "other",
};

export const CATEGORY_LABELS: Record<WaitingCategory, string> = {
  completion: "完了確認",
  question: "問い",
  proposal: "提案",
  plan: "計画の承認",
  other: "その他",
};

export const OTHER_LABELS: Partial<Record<WaitingKind, string>> = {
  operation: "不可逆な操作",
  discrepancy: "取り込み元の食い違い",
  budget: "予算の増額",
  triage: "分類",
  slot: "スロットの片付け",
};

export const STALLED_LABEL = "停滞中";
export const BLOCKED_TITLE = "まだ承認できない操作";
export const CI_REASON = "CI の完了待ち";
