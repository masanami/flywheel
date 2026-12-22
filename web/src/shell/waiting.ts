import type {
  CARD_ACTION_CODES,
  StatusNeedsHuman,
  Stuck,
} from "../api/types.gen.ts";
import { COMPLETION_CHECK_LABEL } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";

// あなたを待っているものの種類。表示の順もこの並び。画面（あなた待ち・すべて）が共通に使う。
export const NO_WAITING_TEXT = "あなたを待っているものはありません。";

export const WAITING_KINDS = [
  "plan_approval",
  "completion_approval",
  "operation",
  "operation_question",
  "answer",
  "discrepancy",
  "budget",
  "triage",
  "slot",
  "halted_cycle",
  "stuck",
] as const;
export type WaitingKind = (typeof WAITING_KINDS)[number];

export const WAITING_LABELS: Record<WaitingKind, string> = {
  plan_approval: "計画の承認",
  completion_approval: COMPLETION_CHECK_LABEL,
  operation: "不可逆操作の承認",
  operation_question: "上げる途中の問い",
  answer: "回答",
  discrepancy: "取り込み元の確認",
  budget: "予算の増額",
  triage: "トリアージ",
  slot: "スロットの片付け",
  halted_cycle: "止まったサイクル",
  stuck: "止まったまま",
};

// 行と通知は同じ対象を指す。循環の ID は core が数値昇順に並べて返す。
export function stuckTarget(agent: string, entry: Stuck) {
  const cycle =
    entry.reason === "dependency_cycle" ? entry.challenge_ids : undefined;
  const id =
    entry.reason === "release_checks"
      ? entry.operation_id
      : (cycle ?? entry.challenge_id);
  return {
    key: JSON.stringify([agent, "stuck", entry.reason, id]),
    challengeId: cycle?.[0] ?? entry.challenge_id,
    title: cycle?.join("、") || entry.challenge_title,
  };
}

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
export function waitingEntries(nh: StatusNeedsHuman) {
  const inState = (s: string) => nh.challenges.filter((c) => c.status === s);
  const seen = new Set<string>();
  return {
    plan_approval: inState("awaiting_plan_approval"),
    completion_approval: inState("awaiting_completion_approval"),
    answer: inState("awaiting_human"),
    operation: nh.operations.filter((o) => o.approvable),
    // 承認済みの反映の操作に付いた問い。承認の行（operation）とは別の種類で、同じ操作を二重に数えない。
    operation_question: (nh.operation_questions ?? []).filter(
      (q) => q.answer === null && q.closed_at === null,
    ),
    discrepancy: nh.discrepancies.filter((d) => {
      if (d.cycle_only || d.notification_only || seen.has(d.challenge_id))
        return false;
      seen.add(d.challenge_id);
      return true;
    }),
    budget: nh.budget_exhausted,
    triage: nh.triage,
    slot: nh.slots,
    // 予算の増額（budget）とは別。サイクルの終わった理由が budget・stalled・error のとき core が 1 件返す。
    halted_cycle: nh.halted_cycles,
    stuck: nh.stuck ?? [],
  };
}

export function waitingCounts(nh: StatusNeedsHuman): WaitingCounts {
  const entries = waitingEntries(nh);
  return {
    plan_approval: entries.plan_approval.length,
    completion_approval: entries.completion_approval.length,
    answer: entries.answer.length,
    operation: entries.operation.length,
    operation_question: entries.operation_question.length,
    discrepancy: entries.discrepancy.length,
    budget: entries.budget.length,
    triage: entries.triage.length,
    slot: entries.slot.length,
    halted_cycle: entries.halted_cycle.length,
    stuck: entries.stuck.length,
  };
}

export function waitingTotal(c: WaitingCounts): number {
  return WAITING_KINDS.reduce((a, k) => a + c[k], 0);
}

// 横断の取得結果を正本にする。取得失敗や欠落を 0 件とは扱わない。
export function fleetWaiting(
  live: Pick<LiveState, "needsHuman" | "fleetError">,
  name: string,
) {
  if (live.fleetError || live.needsHuman?.unreadable_workspaces.includes(name))
    return { state: "error" } as const;
  if (!live.needsHuman) return { state: "loading" } as const;
  const nh = live.needsHuman.workspaces.find((w) => w.name === name);
  return nh
    ? ({ state: "ready", needsHuman: nh.needs_human } as const)
    : ({ state: "error" } as const);
}

// 左の列と上の帯が出す待ちの件数（#1759）。読めない・読み込み中は null（0 件とは扱わない）。
export function fleetWaitingCount(
  live: LiveState,
  name: string,
): number | null {
  const waiting = fleetWaiting(live, name);
  return waiting.state === "ready"
    ? waitingTotal(waitingCounts(waiting.needsHuman))
    : null;
}
