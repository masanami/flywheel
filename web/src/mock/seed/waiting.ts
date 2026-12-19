// 「あなた待ち」専用の種。既定の件数・課題の並びは変えない。
import { HOLD_KIND_PARENT_DIRECT } from "../../labels.ts";
import { alphaCompletionApproval } from "./completion-approval.ts";
import { type MockWorkspace, iso, mk, op, taskHold } from "./helpers.ts";
import { sliceSplitChallenge, specQuestionChallenge } from "./human-wait.ts";
import { alphaInProgress } from "./in-progress.ts";
import { alphaPlanApproval } from "./plan-approval.ts";

const challengeHold = (question: string, minutes: number) =>
  taskHold("T-1", iso(minutes), {
    scope: "challenge",
    task_id: null,
    question,
  });

export function waitingSeed(
  ws: Record<string, MockWorkspace>,
): Record<string, MockWorkspace> {
  const alpha = ws.alpha;
  const beta = ws.beta;
  const plan = alphaPlanApproval().find((m) => m.c.id === "C-3");
  const completion = alphaCompletionApproval().find((m) => m.c.id === "C-7");
  const answer = alphaInProgress().find((m) => m.c.id === "C-28");
  if (!alpha || !beta || !plan || !completion || !answer)
    throw new Error("あなた待ちの種がありません");
  completion.operations = [];
  answer.c.status = "awaiting_human";
  answer.c.status_label = "対応待ち";
  answer.flags = {};
  answer.operations = [];
  answer.holds = [
    taskHold("T-44", iso(120), {
      question: "書き出し先の表を作り直しますか。",
    }),
    { ...challengeHold("集計の結果を残しますか。", 30), hold_id: "H-45" },
  ];
  const proposal = mk(
    "C-112",
    "取り込んだ Issue の計画",
    "awaiting_plan_approval",
    {
      source: "issue",
      proposal: true,
      headline: "Issue から取り込んだ計画",
      // 承認の本文を持たない計画（代わりの表示を確かめる）
      plans: [
        {
          version: 1,
          body: "取り込んだ Issue の手順を一つにまとめる。",
          brief: null,
          created_at: iso(120),
          spec: null,
          tasks: [],
          topics: [],
        },
      ],
    },
  );
  alpha.items = [
    plan,
    proposal,
    answer,
    completion,
    mk("C-101", "操作の課題", "in_progress", {
      operations: [op("O-101", "C-101", "notify", "pending", "変更を通知する")],
    }),
    mk("C-102", "食い違いの課題", "in_progress", {
      flags: { discrepancy: ["upstream_commented"] },
    }),
    mk("C-103", "予算の課題", "in_progress", {
      flags: {
        budget: {
          challenge_id: "C-103",
          impl_remaining_usd: 0,
          review_remaining_usd: 0,
          plan_version: 1,
          task_id: null,
          stalled: false,
          wait_started_at: null,
        },
      },
    }),
    mk("C-104", "分類の課題", "in_progress", {
      flags: { triage: { reason: "検査が続けて失敗した。", run_id: "R-104" } },
    }),
    mk("C-105", "スロットの課題", "in_progress", {
      flags: {
        slot: {
          path: "/mock/slot",
          repo: "example/repo",
          slot_id: "S-1",
          run_id: "R-105",
        },
      },
    }),
    mk("C-106", "親が調べている課題", "awaiting_human", {
      holds: [
        {
          ...challengeHold("親が直接調べる", 10),
          kind: HOLD_KIND_PARENT_DIRECT,
        },
      ],
    }),
    mk("C-107", "スーパーバイザー確認中の課題", "awaiting_human", {
      holds: [
        {
          ...challengeHold("確認中の問い", 60),
          supervisor_state: "pending",
          stop_kind: "delegate_stopped",
        },
      ],
    }),
    mk("C-108", "循環だけ", "in_progress", {
      flags: { discrepancy: ["dependency_cycle"] },
    }),
    mk("C-109", "更新日時だけ", "in_progress", {
      flags: { discrepancy: ["upstream_updated"] },
    }),
    mk("C-110", "承認できない操作の課題", "in_progress", {
      operations: [
        {
          ...op("O-110", "C-110", "release", "pending", "承認できない操作"),
          approvable: false,
          approval_blocked_reason: "before_completion",
        },
      ],
    }),
  ];
  beta.items = [
    sliceSplitChallenge(),
    specQuestionChallenge(),
    mk("C-111", "追加の課題", "awaiting_human", {
      holds: [
        {
          ...challengeHold(
            "足すと上限を超えるので、足してよいかを決めてください。\n足すタスク: 集計の検査",
            45,
          ),
          options: [
            {
              id: "add",
              label: "足す",
              description: "上限を上げて、タスクを足す",
            },
            {
              id: "skip",
              label: "足さずに進める",
              description: "いまの計画のまま進める",
            },
            {
              id: "replan",
              label: "計画を作り直す",
              description: "動いている作業が終わるまで選べない",
            },
          ],
        },
      ],
    }),
    mk("C-28", "別の課題", "awaiting_human", {
      holds: [challengeHold("beta の問い", 60)],
    }),
  ];
  // 既定の課題同士の依存関係を持ち込まない。
  alpha.deps = { deps: [] };
  beta.deps = { deps: [] };
  return ws;
}
