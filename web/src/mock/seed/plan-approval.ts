// 偽のデータ（workspace alpha）のうち、計画の承認待ちの課題。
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
import { RICH_PLANS } from "../plan.ts";
import { detailTasksOfApproval } from "../scenes.ts";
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

export function alphaPlanApproval(): MockChallenge[] {
  return [
    mk("C-3", "通知メールの再送制御", "awaiting_plan_approval", {
      issue_number: 1491,
      impact: { budget_limit_usd: 180 },
      priority: "P0",
      urgency: "高",
      version: 3,
      description: "同じ通知が 2 通届く不具合。再送の冪等性を保証する。",
      done_criteria: "同一キーの再送は 1 通だけ届く。",
      headline: "通知メールの二重送信を止める",
      context: "障害 INC-42 の再発防止。送信キューの設計が前提になる。",
      stages: {
        ...NO_STAGES,
        issues: [
          {
            question: "再送の重複をどこで止めますか",
            recommended: 1,
            options: [
              {
                label: "送信側で冪等キーを持つ",
                example: "同じキーなら 2 通目は捨てる",
              },
              { label: "受信側で重複を除く", example: null },
            ],
          },
        ],
        issues_answer: "送信側で冪等キーを持つ",
        expected: [
          {
            kind: "behavior",
            scene: "同じ通知を 2 回送る",
            before: "2 通届く",
            after: "1 通だけ届く",
          },
        ],
        non_goals: ["受信側の重複除去は作らない"],
        figure:
          "graph TD\n  A[通知要求] --> B{キーあり?}\n  B -->|はい| C[1 通だけ送る]\n  B -->|いいえ| D[キーを付けて送る]",
      },
      plans: [
        {
          ...plan(
            1,
            "1. 送信に冪等キーを足す\n2. キューの再試行で同じキーを使う\n3. 重複送信のテストを足す",
          ),
          // J2 の spec に回答は無い。回答付きの要約と同じ問いを生の形で返す。
          spec: {
            topics:
              RICH_PLANS["alpha/C-3"]?.topics.map((t) => ({
                title: t.title,
                decision: t.decision,
                questions: t.questions.map((q) => ({
                  question: q.question,
                  options: q.options,
                  recommended: q.recommended,
                })),
              })) ?? [],
          },
          // 課題の詳細の API は、版ごとの承認の本文とタスクも返す（承認の要約と同じ値）。
          brief: RICH_PLANS["alpha/C-3"]?.brief ?? null,
          tasks: detailTasksOfApproval(RICH_PLANS["alpha/C-3"]?.tasks ?? []),
          // 課題の詳細の API は、回答つきの論点（承認の要約と同じ形）を plans[].topics で返す。
          topics: RICH_PLANS["alpha/C-3"]?.topics ?? [],
        },
      ],
      // 24 時間以上待っている（停滞中の印の確認に使う）
      flags: { waitHours: 30 },
    }),
    mk("C-4", "管理画面の権限チェックを直す", "awaiting_plan_approval", {
      impact: { budget_limit_usd: 45 },
      priority: "P1",
      headline: "閲覧者が編集ボタンを押せてしまう穴をふさぐ",
      version: 2,
      // 3 時間待ち（停滞中ではない）
      flags: { waitHours: 3 },
      plans: [plan(1, "権限表を一箇所にまとめ、画面ごとの判定を表から引く。")],
      // 下書きを持つ計画の承認待ち（仕様の文書を開く口と、下書きづくりの答えの一覧の画面の通しの試験が使う）
      specPath: ".flywheel/specs/c-4.md",
      specBody: "# 権限チェックの仕様\n\n閲覧者には、編集のボタンを出さない。",
      specDraft: {
        answers: [
          {
            kind: "answer",
            attempt: 1,
            question: "権限の表は、どこに置きますか",
            title: null,
            choice_name: null,
            choice_effect: null,
            answer: "いまの設定の読み込みに足す",
            by: "supervisor",
            basis: [{ path: "docs/architecture.md", locator: "設定の節" }],
          },
          {
            kind: "answer",
            attempt: 1,
            question: "断るときの文は、どこまで詳しくしますか",
            title: null,
            choice_name: null,
            choice_effect: null,
            answer: "理由を 1 行だけ添える",
            by: "owner",
            basis: [],
          },
          {
            kind: "note",
            attempt: 1,
            question: "",
            title: null,
            choice_name: null,
            choice_effect: null,
            answer: "断るときの文は、短くしてほしい",
            by: "owner",
            basis: [],
          },
        ],
        attempts: 1,
        base_path: null,
        hold_id: null,
        hold_reason: null,
        max_attempts: 3,
        path: ".flywheel/specs/c-4.md",
        questions: [],
        reason: "権限の決まりが変わる",
        repo: "app",
        state: "done",
      },
    }),
  ];
}
