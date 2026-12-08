// 偽のデータ（workspace alpha）のうち、完了確認待ちの課題。
//
// 課題の種類（状態）ごとにファイルを分け、課題どうしの並びは seed()（../store.ts）の ALPHA_ORDER が決める。
// 新しい課題はこのファイルに足し、ALPHA_ORDER へ id を足す。
import type {
  Approval,
  Card,
  DirectCompletion,
  Hold,
  Requirement,
  SliceSplit,
  SpecDraft,
} from "../../api/types.gen.ts";
import {
  LONG,
  NO_STAGES,
  iso,
  mk,
  op,
  plan,
  run,
  taskHold,
} from "./helpers.ts";
import type { MockChallenge } from "./helpers.ts";

export function alphaCompletionApproval(): MockChallenge[] {
  return [
    mk("C-7", "料金表の計算を直す", "awaiting_completion_approval", {
      issue_number: 1472,
      impact: { main_merge: true },
      priority: "P0",
      version: 4,
      description: "端数の丸めが請求書とずれる。",
      done_criteria: "請求書の金額と画面の金額が全件一致する。",
      conditionsAfterRelease: ["本番の料金表の画面で、請求書と同じ金額が出る"],
      headline: "料金表の丸めを請求書とそろえる",
      context: "月次請求の締め前に必要。経理の突合作業が減る。",
      stages: {
        ...NO_STAGES,
        expected: [
          {
            kind: "ui",
            scene: "料金表の画面",
            before: "請求書と 1 円ずれる",
            after: "請求書と同じ金額が出る",
          },
          {
            kind: "cli",
            scene: "突合コマンド",
            before: "差分が出る",
            after: "差分が 0 件",
          },
          {
            kind: "behavior",
            scene: "月次の締め処理",
            before: "手で直す",
            after: "そのまま通る",
          },
        ],
        // 実物は 2 件だけ。3 件目は「実物なし」の行になる。
        actual: [
          { scene: "料金表の画面", after: "請求書と同じ金額が出た" },
          { scene: "突合コマンド", after: "差分は 0 件だった" },
        ],
      },
      operations: [
        op("O-7", "C-7", "release", "pending", "v1.4.0 を本番へ出す"),
      ],
    }),
    // 人間の操作待ちが多い親（flywheel#464）。完了確認・トリアージ・予算・操作の承認・食い違いの 5 つを待ちながら
    // 自身も実施中で、実施中の子 C-30 を持つ（待ちが多い親の例）
    mk(
      "C-29",
      "問い合わせ窓口の一本化と旧フォームの撤去",
      "awaiting_completion_approval",
      {
        priority: "P1",
        headline: "窓口を 1 つにまとめ、古いフォームを消す",
        completionBrief: {
          changes: "問い合わせの窓口を 1 つにまとめ、古いフォームを消した。",
          verification:
            "新しい窓口から送れることを確かめた。[手順](https://example.com/steps) は文字のまま出る。",
          remaining: "# 古い通知先の削除は確かめていない。",
          recommendation: "check",
          recommendation_reason:
            "古い通知先を誰も使っていないか確かめてほしい。",
        },
        // 承認の後に PR の先頭が動いて検証中へ戻り、もう一度完了確認に出た（遷移 T18）。置き換えられた前の完了確認が残る。
        approvals: [
          {
            actor: "masami",
            channel: "ui",
            decided_at: iso(300),
            decision: "approved",
            id: "A-1",
            kind: "completion",
            merge_in_verified_head: null,
            operation_id: null,
            reason: null,
            rejected_fields: null,
            relay_quote: null,
            relay_session: null,
            superseded_at: iso(200),
            superseded_by: null,
            superseded_reason: "content_changed",
            target_version: 1,
            verification: "none",
          },
        ],
        flags: {
          running: true,
          triage: {
            reason: "子の run が旧フォームの削除で止まった。",
            run_id: "R-12",
          },
          budget: {
            challenge_id: "C-29",
            impl_remaining_usd: 0,
            plan_version: 2,
            review_remaining_usd: 1,
            task_id: null,
            stalled: false,
            wait_started_at: null,
          },
          discrepancy: ["upstream_commented"],
        },
        runs: [run("R-12", "C-29", { started_at: iso(25) })],
        operations: [
          op("O-29", "C-29", "release", "pending", "旧フォームを本番から外す"),
        ],
      },
    ),
  ];
}
