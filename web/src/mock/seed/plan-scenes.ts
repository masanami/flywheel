// 偽のデータ（workspace alpha）のうち、計画の承認まわりの画面の試験が使う場面の課題（場面と番号の一覧は ../scenes.ts）。
// 課題どうしの並びは seed()（../store.ts）の ALPHA_ORDER が決める。
import {
  INDIRECT_TASKS,
  LONG_TITLE,
  PARALLEL_TASKS,
  PROPOSAL_TASKS,
  REWORK_V1_TASKS,
  REWORK_V2_TASKS,
  SINGLE_TASK,
  TEN_TASKS,
  detailTasks,
  scenePlan,
} from "../scenes.ts";
import { iso, mk } from "./helpers.ts";
import type { MockChallenge } from "./helpers.ts";

export function alphaPlanScenes(): MockChallenge[] {
  return [
    // 問いなし・並行するまとまりと重い実装・本文あり・上限 122.5 USD
    mk("C-35", "検索の索引を作り直す", "awaiting_plan_approval", {
      impact: { budget_limit_usd: 122.5 },
      priority: "P1",
      headline: "検索の索引を新しい形にして、画面が使うようにする",
      version: 2,
      flags: { waitHours: 3 },
      plans: [
        scenePlan(
          "alpha/C-35",
          1,
          "1. 索引の形を決める\n2. 索引を作るバッチを書く\n3. 古い索引を移す\n4. 画面の検索に新しい索引を使う",
          iso(300),
          detailTasks(PARALLEL_TASKS),
        ),
      ],
    }),
    // タスク 1 つ・本文なし（問いなし）
    mk("C-36", "設定画面の文言を直す", "awaiting_plan_approval", {
      impact: { budget_limit_usd: 12 },
      priority: "P2",
      headline: "設定画面の言い回しをそろえる",
      version: 2,
      flags: { waitHours: 3 },
      plans: [
        scenePlan(
          "alpha/C-36",
          1,
          "設定画面の文言を直す。",
          iso(240),
          detailTasks(SINGLE_TASK),
        ),
      ],
    }),
    // 作り直し中: 承認済みの版 1（タスクの行がある）と、承認待ちの版 2（本文あり・請求書との突き合わせを足した）
    mk("C-37", "請求の丸めを直す", "awaiting_plan_approval", {
      impact: { budget_limit_usd: 60 },
      priority: "P1",
      headline: "請求の丸めを直し、請求書と全件を突き合わせる",
      version: 4,
      flags: { waitHours: 2 },
      approvals: [
        {
          actor: "masami",
          channel: "ui",
          decided_at: iso(600),
          decision: "approved",
          id: "AP-37",
          kind: "plan",
          merge_in_verified_head: null,
          operation_id: null,
          reason: null,
          rejected_fields: null,
          relay_quote: null,
          relay_session: null,
          superseded_at: null,
          superseded_by: null,
          superseded_reason: null,
          target_version: 1,
          verification: "none",
        },
      ],
      plans: [
        scenePlan(
          "alpha/C-37",
          1,
          "丸めの計算を直し、突合のコマンドを足す。",
          iso(700),
          detailTasks(
            REWORK_V1_TASKS,
            { a: "T-371", b: "T-372" },
            { a: "done", b: "in_progress" },
          ),
          { brief: null, topics: [] },
        ),
        scenePlan(
          "alpha/C-37",
          2,
          "丸めの計算を直し、突合のコマンドを足し、請求書と全件を突き合わせる。",
          iso(120),
          detailTasks(REWORK_V2_TASKS),
        ),
      ],
    }),
    // 提案（承認の本文あり）。本文なしの提案は C-112
    mk("C-38", "デプロイ手順を 1 本にまとめる", "awaiting_plan_approval", {
      source: "issue",
      proposal: true,
      priority: "P2",
      headline: "手順が 3 か所に分かれているのを 1 本にする",
      version: 2,
      flags: { waitHours: 3 },
      plans: [
        scenePlan(
          "alpha/C-38",
          1,
          "手順書を 1 本にまとめ、手作業の箇所を表にする。",
          iso(120),
          detailTasks(PROPOSAL_TASKS),
        ),
      ],
    }),
    // 前提の課題あり（終わったものと終わっていないもの。tree.ts）・段を飛ばす前提と間接の前提
    mk("C-39", "売上表を新しい表へ移す", "awaiting_plan_approval", {
      impact: { budget_limit_usd: 24 },
      priority: "P2",
      headline: "売上の表を新しい表へ移す",
      version: 2,
      flags: { waitHours: 3 },
      plans: [
        scenePlan(
          "alpha/C-39",
          1,
          "表を足し、書き込みと読み込みを新しい表へ向ける。",
          iso(180),
          detailTasks(INDIRECT_TASKS),
        ),
      ],
    }),
    // 長い題名・タスク 10 件・長い問い（問いあり）
    mk("C-40", LONG_TITLE, "awaiting_plan_approval", {
      impact: { budget_limit_usd: 150 },
      priority: "P1",
      headline: "4 つの画面を共通の部品へ移す",
      version: 2,
      flags: { waitHours: 5 },
      plans: [
        scenePlan(
          "alpha/C-40",
          1,
          "4 つの画面を共通の部品へ移し、入力の検証と読み上げを直す。",
          iso(360),
          detailTasks(TEN_TASKS),
        ),
      ],
    }),
  ];
}
