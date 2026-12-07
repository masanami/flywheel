import type { Approval, ApprovalSummary, Task } from "../api/types.gen.ts";
import { BUTTON_LABELS } from "../labels.ts";

export const NOT_AWAITING_COMPLETION_TEXT =
  "この課題は、完了確認待ちではありません。";
// 「完了だけ承認」の横の説明と、押した後の知らせ（main マージは承認せず、保留のまま残る）。
export const HOLD_BUTTON_NOTE =
  "「完了だけ承認」は、main マージを承認せずに完了だけを承認します。main マージは保留のまま残ります。";
export const COMPLETION_HELD_NOTE =
  "完了を承認しました。main マージは承認していないので、保留のまま残っています。";
export const NO_MERGE_TEXT = "main マージはありません";
export const HEAD_UNREADABLE_TEXT = "先頭を読めません";
export const RECOMMEND_APPROVE = BUTTON_LABELS.completion.approve;
export const RECOMMEND_CHECK = "詳細を確かめる";
// 完了の検証が書いた推奨が「確かめてから」のときの文言。
export const BRIEF_RECOMMEND_CHECK = "確かめてから";
export const BRIEF_DETAILS_LABEL = "詳しく";
// 検証の後に既定ブランチの取り込みだけが入り、CI が通っている head を同時に承認するときの注記（merge_in）。ハッシュは出さない。
export function releaseMergeInText(commitCount: number): string {
  return `検証の後にコミットが ${commitCount} 件足されました（既定ブランチの取り込みだけで、CI は通っています）`;
}
export const HEAD_MOVED_TEXT = "先頭が動いたため確かめ直しました";

// PR の参照（URL か refs/pull/<番号>/head）から PR の番号を取る。取れなければ null。
export function prNumberOf(ref: string | null): string | null {
  const m = ref?.match(/\/pull\/(\d+)/);
  return m?.[1] ?? null;
}

// 推奨は規則で作る（仮決め）。取り消したタスク（検証をしない）を除き、どのタスクの完了の検証も「満たす」なら承認、
// ほかは詳細を確かめる。
export function recommendationOf(tasks: readonly Task[]): string {
  const live = tasks.filter((t) => t.status !== "cancelled");
  return live.length > 0 && live.every((t) => t.verification?.verdict === "met")
    ? RECOMMEND_APPROVE
    : RECOMMEND_CHECK;
}

// 承認の後に先頭が動いて完了から検証中へ戻り、もう一度完了確認に出たか。
// いちばん新しく置き換えられた完了確認の理由（approval.superseded_reason）だけで見分ける（API の形は変えない）。
export function headMoved(
  approvals: readonly Approval[],
  summary: Pick<ApprovalSummary, "kind">,
): boolean {
  if (summary.kind !== "completion") return false;
  let latest: Approval | null = null;
  for (const a of approvals) {
    if (a.kind !== "completion" || a.superseded_at === null) continue;
    if (
      latest === null ||
      Date.parse(a.superseded_at) >= Date.parse(latest.superseded_at ?? "")
    )
      latest = a;
  }
  return (
    latest?.superseded_reason === "content_changed" ||
    latest?.superseded_reason === "undeterminable"
  );
}
