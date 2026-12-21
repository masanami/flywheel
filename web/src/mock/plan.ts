import type { ApprovalPlan } from "../api/types.gen.ts";
import { SCENE_PLANS } from "./scenes.ts";

// 計画の承認（課題の詳細とあなた待ちの行の承認の欄）の偽のデータ。タスクを持つ形の計画（キーは「エージェント/課題」）。
// ここに無い課題は、過去の形（本文だけ）の計画を返す。
export const RICH_PLANS: Record<string, Omit<ApprovalPlan, "version">> = {
  "alpha/C-3": {
    body: "1. 送信に冪等キーを足す\n2. キューの再試行で同じキーを使う",
    brief: {
      what: "通知の再送で、同じ通知が重ならないようにします。送信の部分だけを直します。",
      why: "重複した通知の問い合わせが続いているためです。",
    },
    budget_limit_reason: null,
    budget_limit_usd: 12,
    budget_usd: 12,
    has_source_binding: false,
    request_differences: null,
    request_summary: null,
    source_issue_scope: null,
    summary:
      "再送のたびに**同じ通知が重ならない**ようにする。まず誤りの種類を洗い、知らせ方を決めてから実装する。",
    uses_integration: true,
    tasks: [
      {
        budget_impl_usd: null,
        budget_review_usd: null,
        depends_on: [],
        flow_reason: null,
        planned_flow: null,
        key: "a",
        phase: "next",
        source: null,
        title: "誤りの種類を洗う",
      },
      {
        budget_impl_usd: null,
        budget_review_usd: null,
        depends_on: ["a"],
        flow_reason: null,
        planned_flow: null,
        key: "b",
        phase: "blocked",
        source: null,
        title: "知らせ方を決める",
      },
      {
        budget_impl_usd: null,
        budget_review_usd: null,
        depends_on: ["b"],
        flow_reason: null,
        planned_flow: null,
        key: "c",
        phase: "blocked",
        source: null,
        title: "実装",
      },
      {
        budget_impl_usd: null,
        budget_review_usd: null,
        depends_on: ["c"],
        flow_reason: null,
        planned_flow: null,
        key: "d",
        phase: "blocked",
        source: null,
        title: "確かめ",
      },
    ],
    topics: [
      {
        title: "再送の間隔",
        decision: "間隔は **指数的に延ばす**。上限は 1 時間にする。",
        questions: [
          {
            number: 1,
            question: "再送の回数に上限を付けますか。",
            recommended: 1,
            options: [
              {
                label: "付ける（5 回まで）",
                example: "5 回で止め、あとは失敗として一覧に残す。",
              },
              { label: "付けない", example: null },
            ],
            answer: null,
          },
          {
            number: 2,
            question: "失敗が続いたとき、あなたに知らせますか。",
            recommended: 2,
            options: [
              { label: "毎回知らせる", example: null },
              {
                label: "3 回続いたら知らせる",
                example: "一時的な失敗では知らせず、続いたときだけ届く。",
              },
            ],
            answer: {
              choice: 2,
              label: "3 回続いたら知らせる",
              recommended: true,
              text: null,
            },
          },
        ],
      },
      {
        title: "重複の判定",
        decision: "通知の **冪等キー** で判定する。",
        questions: [],
      },
    ],
  },
  ...SCENE_PLANS,
};
