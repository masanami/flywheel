import type { CARD_ACTION_CODES, StatusNeedsHuman } from "../api/types.gen.ts";
import { COMPLETION_CHECK_LABEL } from "../labels.ts";

// あなたを待っているものの種類。表示の順もこの並び。後の画面（いま進められること・すべて）が共通に使う。
export const NO_WAITING_TEXT = "あなたを待っているものはありません。";

export const WAITING_KINDS = [
  "plan_approval",
  "completion_approval",
  "operation",
  "answer",
  "discrepancy",
  "budget",
  "triage",
  "slot",
] as const;
export type WaitingKind = (typeof WAITING_KINDS)[number];

export const WAITING_LABELS: Record<WaitingKind, string> = {
  plan_approval: "計画の承認",
  completion_approval: COMPLETION_CHECK_LABEL,
  operation: "不可逆操作の承認",
  answer: "回答",
  discrepancy: "取り込み元の確認",
  budget: "予算の増額",
  triage: "トリアージ",
  slot: "スロットの片付け",
};

// 種類のまとまり。承認の 3 種（計画・完了・不可逆操作）は同じまとまりで、ほかはまとまりを持たない。
// 種類の印の属性 data-kind-group に、この値をそのまま渡す。
export type WaitingKindGroup = "approval";
const APPROVAL_KINDS: readonly WaitingKind[] = [
  "plan_approval",
  "completion_approval",
  "operation",
];
export function waitingKindGroup(
  kind: WaitingKind,
): WaitingKindGroup | undefined {
  return APPROVAL_KINDS.includes(kind) ? "approval" : undefined;
}

// 課題の next_human_actions のコード（core の値の集合）と、種類の対応。core に値が増えたら、型の検査で気付く。
type CardAction = (typeof CARD_ACTION_CODES)[number];
const ACTION_WAITING_KIND: Record<CardAction, WaitingKind> = {
  approve_plan: "plan_approval",
  approve_completion: "completion_approval",
  approve_operation: "operation",
  answer_question: "answer",
  review_discrepancy: "discrepancy",
  increase_budget: "budget",
  triage: "triage",
  clear_slot: "slot",
};

// 課題の next_human_actions から、あなたを待っているものの種類を、WAITING_KINDS の並びで返す（重複は 1 つ。
// 知らないコードは出さない）。課題の枠の見出し・課題の詳細が使う。
export function waitingKindsOfActions(
  actions: readonly string[],
): WaitingKind[] {
  const kinds = new Set<WaitingKind>();
  for (const a of actions) {
    const k = (ACTION_WAITING_KIND as Record<string, WaitingKind>)[a];
    if (k) kinds.add(k);
  }
  return WAITING_KINDS.filter((k) => kinds.has(k));
}

export type WaitingCounts = Record<WaitingKind, number>;

// 件数の数え方は、見直し前の人間待ちの帯の区分と同じ。承認待ちと回答は課題の状態で分け、
// 取り込み元の確認は同じ課題に要素が複数あっても 1 件（循環だけ・更新日時だけの要素は数えない。後者は確認用の通知）、
// 不可逆操作はいま承認できるものだけ（できないものは「対応が進行中」）、ほかは要素の数。
export function waitingCounts(nh: StatusNeedsHuman): WaitingCounts {
  const inState = (s: string) =>
    nh.challenges.filter((c) => c.status === s).length;
  return {
    plan_approval: inState("awaiting_plan_approval"),
    completion_approval: inState("awaiting_completion_approval"),
    answer: inState("awaiting_human"),
    operation: nh.operations.filter((o) => o.approvable).length,
    discrepancy: new Set(
      nh.discrepancies
        .filter((d) => d.cycle_only !== true && d.notification_only !== true)
        .map((d) => d.challenge_id),
    ).size,
    budget: nh.budget_exhausted.length,
    triage: nh.triage.length,
    slot: nh.slots.length,
  };
}

export function waitingTotal(c: WaitingCounts): number {
  return WAITING_KINDS.reduce((a, k) => a + c[k], 0);
}
