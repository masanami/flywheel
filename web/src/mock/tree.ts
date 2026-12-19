// 課題のツリーの API の偽の応答（エージェント alpha の課題の画面用）。区分・進み・費用・件数は、本物では core が決める値で、
// ここでは画面が出すだけであることを確かめられるよう、値を直に書く。開発時の mock モードだけが読み込む。

import type {
  PassedConflictFix,
  RequestDocument,
  SourceBinding,
  SourceChild,
  Task,
  TreeChallenge,
  TreeResponse,
  TreeTask,
} from "../api/types.gen.ts";
import { TICKET_GRAPH, TICKET_LIGHT_GRAPH } from "./flowGraphs.ts";

const base = (
  id: string,
  title: string,
  status: string,
  statusLabel: string,
  p: Partial<TreeChallenge>,
): TreeChallenge => ({
  activity: null,
  budget_usd: null,
  children: [],
  cost_usd: 0,
  dependencies: [],
  done_at: null,
  id,
  issue_number: null,
  next_human_actions: [],
  parent: null,
  progress: null,
  status,
  status_label: statusLabel,
  tasks: [],
  tasks_done: 0,
  tasks_total: 0,
  title,
  updated_at: "2026-11-01T00:00:00.000Z",
  uses_integration: null,
  ...p,
});

// 計画の承認の後のタスク（id を持つ）の状態。本物の core と同じく、表示の区分と食い違わない値にする
// （承認の前のタスクは id も状態も null）。あなた待ちは、着手したタスクに問いが付いた形。
const STATUS_OF_PHASE: Record<string, string> = {
  running: "in_progress",
  waiting: "in_progress",
  next: "pending",
  blocked: "pending",
  done: "done",
  cancelled: "cancelled",
};

const task = (
  key: string,
  title: string,
  phase: string,
  dependsOn: string[],
  id: string | null,
  cost = 0,
): TreeTask => ({
  activity: null,
  cost_usd: cost,
  depends_on: dependsOn,
  id,
  key,
  phase,
  progress: null,
  status: id === null ? null : (STATUS_OF_PHASE[phase] ?? null),
  title,
});

// 列が画面の幅より多いツリー（横スクロールの試験用）。8 列の直列。
const chain: TreeTask[] = Array.from({ length: 8 }, (_, i) => ({
  ...task(
    `s${i + 1}`,
    `手順 ${i + 1} を進める`,
    i < 3 ? "done" : i === 3 ? "running" : i === 4 ? "waiting" : "blocked",
    i === 0 ? [] : [`s${i}`],
    `T-${40 + i}`,
    i < 5 ? 1.5 : 0,
  ),
  activity:
    i === 3
      ? {
          confirmed_at: "2026-12-02T01:23:00Z",
          cycle_running: true,
          kind: "ai_working" as const,
        }
      : null,
}));

export function alphaTree(): TreeResponse {
  const challenges: TreeChallenge[] = [
    base(
      "C-3",
      "通知メールの再送制御",
      "awaiting_plan_approval",
      "計画の承認待ち",
      {
        budget_usd: 12,
        next_human_actions: ["approve_plan"],
        tasks_total: 4,
        tasks: [
          task("a", "誤りの種類を洗う", "next", [], null),
          task("b", "知らせ方を決める", "blocked", ["a"], null),
          task("c", "実装", "blocked", ["b"], null),
          task("d", "確かめ", "blocked", ["c"], null),
        ],
      },
    ),
    // 作り直し中（scenes.ts の C-37）。承認済みの版 1 のタスクを、既存のタスクの行（TaskRows）へ渡す。
    base(
      "C-37",
      "請求の丸めを直す",
      "awaiting_plan_approval",
      "計画の承認待ち",
      {
        budget_usd: 60,
        next_human_actions: ["approve_plan"],
        tasks_done: 1,
        tasks_total: 2,
        uses_integration: true,
        tasks: [
          task("a", "丸めの計算を直す", "done", [], "T-371", 2.4),
          task("b", "突合のコマンドを足す", "running", ["a"], "T-372", 1.1),
        ],
      },
    ),
    // 前提の課題あり（終わっていないものと終わったもの）。計画の承認まわりの場面（scenes.ts）。
    base(
      "C-39",
      "売上表を新しい表へ移す",
      "awaiting_plan_approval",
      "計画の承認待ち",
      {
        budget_usd: 24,
        dependencies: [
          {
            challenge_id: "C-5",
            satisfied: false,
            status: "in_progress",
            status_label: "進行中",
            title: "ビルドの高速化",
          },
          {
            challenge_id: "C-12",
            satisfied: true,
            status: "done",
            status_label: "完了",
            title: "古い設定の削除",
          },
        ],
        next_human_actions: ["approve_plan"],
        tasks_total: 3,
        tasks: [
          task("a", "表を足す", "next", [], null),
          task("b", "書き込みを新しい表へ向ける", "blocked", ["a"], null),
          task("c", "読み込みを新しい表へ向ける", "blocked", ["a", "b"], null),
        ],
        uses_integration: true,
      },
    ),
    base("C-11", "決済画面の改修", "in_progress", "進行中", {
      budget_usd: 30,
      cost_usd: 11.2,
      dependencies: [
        {
          challenge_id: "C-5",
          satisfied: false,
          status: "in_progress",
          status_label: "進行中",
          title: "ビルドの高速化",
        },
        {
          challenge_id: "C-12",
          satisfied: true,
          status: "done",
          status_label: "完了",
          title: "古い設定の削除",
        },
      ],
      tasks_done: 2,
      tasks_total: 5,
      uses_integration: true,
      tasks: [
        task("spec", "仕様", "done", [], "T-1", 2.1),
        task("design", "設計", "done", ["spec"], "T-2", 3.4),
        {
          ...task("input", "入力を受ける", "running", ["design"], "T-3", 4.0),
          activity: {
            confirmed_at: "2026-12-02T01:23:00Z",
            cycle_running: false,
            kind: "awaiting_resume",
          },
        },
        task("keep", "同じ成果物で続ける", "waiting", ["design"], "T-4", 1.7),
        task(
          "join",
          "結合の確かめ",
          "blocked",
          ["input", "keep", "gone"],
          "T-5",
        ),
      ],
    }),
    base(
      "C-28",
      "請求データの夜間集計を新しい基盤へ載せ替える",
      "in_progress",
      "進行中",
      {
        budget_usd: 50,
        cost_usd: 18,
        dependencies: [
          {
            challenge_id: "C-5",
            satisfied: false,
            status: "in_progress",
            status_label: "進行中",
            title: "ビルドの高速化",
          },
        ],
        tasks_done: 3,
        tasks_total: 8,
        uses_integration: false,
        tasks: chain,
      },
    ),
    base(
      "C-7",
      "料金表の計算を直す",
      "awaiting_completion_approval",
      "完了確認待ち",
      {
        cost_usd: 5.5,
        next_human_actions: ["approve_completion"],
        tasks_done: 1,
        tasks_total: 2,
        tasks: [
          task("calc", "計算を直す", "done", [], "T-20", 3),
          task("drop", "古い表の撤去", "cancelled", ["calc"], "T-21"),
        ],
      },
    ),
    base("C-20", "返金 API の上限の確認", "in_progress", "進行中", {}),
  ];
  const recent_done: TreeChallenge[] = [
    base("C-12", "古い設定の削除", "done", "完了", {
      done_at: "2026-12-04T03:00:00.000Z",
      budget_usd: 8,
      cost_usd: 6.3,
      tasks_done: 2,
      tasks_total: 2,
      tasks: [
        task("x", "設定の洗い出し", "done", [], "T-30", 3),
        task("y", "削除", "done", ["x"], "T-31", 3.3),
      ],
    }),
    base("C-22", "ログ出力の整理", "done", "完了", {
      cost_usd: 1,
      tasks_done: 1,
      tasks_total: 1,
      tasks: [task("z", "整理", "done", [], "T-32", 1)],
    }),
  ];
  return { challenges, recent_done };
}

// 課題の詳細（課題の詳細の API）で、alpha の課題に足す値。C-28 は、取り込み元の子・
// 前提にされている課題を持つ（幅 360px の画面で折り返しや横の溢れを確かめるため、長い題名・長い URL も含む）。
type Extras = {
  conflict_fixes?: PassedConflictFix[];
  // コンフリクトの解消の確かめ待ちの中身（fix_pending_ref）を持つ実行の ID（タスクの詳細に「確かめを待っている」旨が出る）。
  fix_pending_runs?: string[];
  dependents?: string[];
  request_document?: RequestDocument | null;
  source_binding?: SourceBinding | null;
  source_children?: SourceChild[];
  tasks?: Task[];
};

// 完了して、完了の検証の記録（verdict・reason）を持つ偽のタスク。
function doneTask(
  id: string,
  title: string,
  verdict: string,
  reason: string,
  spent: number,
): Task {
  return {
    activity: null,
    added: null,
    covers: [],
    lands_spec: false,
    taken_over: false,
    flow_reason: null,
    planned_flow: null,
    budget_impl_usd: 8,
    budget_review_usd: 2,
    artifacts: [],
    delegate: null,
    facts: {},
    land_wait: null,
    landing: null,
    verification: { at: "2026-11-01T04:00:00.000Z", reason, verdict },
    body: "",
    depends_on: [],
    done_criteria: "",
    id,
    non_goals: [],
    operation: "",
    plan_version: 1,
    repo: "",
    source_key: null,
    spent_usd: spent,
    status: "done",
    title,
  };
}

export function alphaDetailExtras(id: string): Extras {
  // C-7（完了確認待ち）は、反映先宛ての通したコンフリクトの解消を 1 件持つ（完了確認の区画の確認用）。
  if (id === "C-7") {
    return {
      // 完了の検証の判定と理由を持つタスク（完了確認の本文の確認用。どちらも「満たした」）。
      tasks: [
        doneTask(
          "T-71",
          "丸めの計算を直す",
          "met",
          "請求書と全件一致した",
          3.2,
        ),
        doneTask("T-72", "突合コマンドを足す", "met", "差分は 0 件だった", 1.8),
      ],
      conflict_fixes: [
        {
          at: "2026-11-02T03:00:00.000Z",
          files: ["pricing/table.csv"],
          from_ref: "eee5555",
          operation_id: "O-1",
          run_id: "R-30",
          target: "release",
          task_id: null,
          to_ref: "fff6666",
        },
      ],
    };
  }
  if (id !== "C-28") return {};
  return {
    fix_pending_runs: ["R-16"],
    // 通したコンフリクトの解消: 統合先宛て（タスクの題名を添える）と反映先宛て（操作の ID）の 2 件。
    conflict_fixes: [
      {
        at: "2026-11-02T01:00:00.000Z",
        // 3 件目は、空白の無い極端に長い名前。幅 360px の試験の結果が、字の幅の差（OS ごとのフォント）で変わらないようにする（#1066）。
        files: [
          "billing/nightly.sql",
          "billing/schema.sql",
          "internal/billing/nightly/aggregation/very_long_directory_name_without_any_spaces/migration_script_with_an_extremely_long_file_name.sql",
        ],
        from_ref: "aaa1111",
        operation_id: null,
        run_id: "R-7",
        target: "integration",
        task_id: "T-43",
        to_ref: "bbb2222",
      },
      {
        at: "2026-11-02T02:00:00.000Z",
        files: ["docs/billing.md"],
        from_ref: "ccc3333",
        operation_id: "OP-3",
        run_id: "R-8",
        target: "release",
        task_id: null,
        to_ref: "ddd4444",
      },
    ],
    dependents: ["C-20"],
    // 要求の文書の試作（index.html が無く、直下のファイルが 2 つの形）。1 つ目は URL で意味を持つ字を含む名前、
    // 2 つ目は空白の無い長い名前（幅 360px の試験で、行がはみ出さないことも同じ画面で見る）。#2125
    request_document: {
      body: "# 夜間集計の載せ替え\n\n集計の画面の見せ方を変えたい。",
      created_at: "2026-10-01T00:00:00.000Z",
      external_key: null,
      kind: "challenge",
      prototype: {
        files: [
          "案 A 100%#1.html",
          "nightly_aggregation_screen_prototype_with_an_extremely_long_file_name_without_any_spaces.html",
        ],
        name: "夜間集計",
      },
      requirement_id: null,
      sha256: "0".repeat(64),
      url: null,
    },
    source_binding: {
      comments_count: 0,
      created_at: "2026-10-01T00:00:00.000Z",
      external_key: "example/billing#28",
      fingerprint: "x",
      policy_state: "in_policy",
      read_comments_count: 0,
      read_upstream_updated_at: null,
      source_id: "example",
      updated_at: "2026-10-01T00:00:00.000Z",
      upstream_state: "open",
      upstream_updated_at: null,
      url: "https://example.com/billing/issues/28",
    },
    source_children: [
      {
        external_key: "example/billing#29",
        parent_external_key: "example/billing#28",
        title: "集計クエリを新しい基盤向けに書き直す",
        upstream_state: "open",
        url: "https://example.com/billing/issues/29/with/a/very/long/path/that/should/wrap/instead/of/overflowing/the/page",
      },
      {
        external_key: "example/billing#30",
        parent_external_key: "example/billing#28",
        title: "旧基盤の夜間ジョブを止める",
        upstream_state: "closed",
        url: "https://example.com/billing/issues/30",
      },
    ],
    tasks: Array.from({ length: 8 }, (_, i): Task => {
      const tid = `T-${40 + i}`;
      return {
        activity: null,
        added: null,
        covers: [],
        lands_spec: false,
        taken_over: false,
        flow_reason: null,
        planned_flow: null,
        budget_impl_usd: 0,
        budget_review_usd: 0,
        artifacts: [],
        delegate: mockDelegate(i),
        facts: {},
        land_wait: null,
        landing: null,
        verification: null,
        body:
          i === 3
            ? "旧基盤の集計クエリを、新基盤の表へ書き出す形に直す。\n\n- 書き出し先の表を決める\n- 列の名前を旧基盤とそろえる"
            : `手順 ${i + 1} の作業。`,
        depends_on: i === 0 ? [] : [`T-${39 + i}`],
        done_criteria:
          i === 3
            ? "- 件数が旧基盤と一致する\n- 集計が 3 日続けて成功する"
            : "- 手順が済んでいる",
        id: tid,
        non_goals:
          i === 3 ? ["旧基盤のジョブは止めない", "画面は変えない"] : [],
        operation: "",
        plan_version: 1,
        repo: "",
        source_key: i === 0 ? "example/billing#29" : null,
        spent_usd: 0,
        status: i < 3 ? "done" : i < 5 ? "in_progress" : "pending",
        title: `手順 ${i + 1} を進める`,
      };
    }),
  };
}

// 手順 4〜8（T-43〜T-47）にだけ委譲の記録を持たせる（フローの図の試験用）。
// 本物の記録の並びにそろえる: ステップは「id:結果」（実行中の最後のステップは結果なし）、待つステップ（gate）は steps に行を持たない
// （待ちは delegate の state が waiting）。graph はシステムの定義から写したもの（表に無いフローは graph なし）。
const STEP_KIND: Record<string, string> = Object.fromEntries(
  [...TICKET_GRAPH.steps, ...TICKET_LIGHT_GRAPH.steps].map((s) => [
    s.id,
    s.kind,
  ]),
);

function mockDelegate(i: number): Task["delegate"] {
  const seq: Record<
    number,
    {
      flow: string;
      steps: string;
      state?: string;
      requested_kind?: string;
    }
  > = {
    // 品質検査から修正へ戻った回あり。今は CI の最中
    3: {
      flow: "ticket-light",
      steps:
        "resolve:ok integration-route:none branch:ok workspace:created implement:pass self-review:clean commit:committed sync:current quality:fail fix:pass self-review:clean commit:committed sync:current quality:pass publish:opened ci",
    },
    // CI の後にレビューを通って指摘対応へ、直して戻り、今はレビュー待ち
    4: {
      flow: "ticket",
      steps:
        "resolve:ok integration-route:none analyze:ok workspace:created implement:pass self-review:clean commit:committed sync:current e2e-route:no quality:pass publish:opened ci:green linux-ci:not_needed respond:pushed quality:pass publish:updated ci:green linux-ci:not_needed",
      state: "waiting",
      requested_kind: "review",
    },
    5: { flow: "custom-flow", steps: "prepare:ok implement:pass verify" },
    6: { flow: "ticket-light", steps: "" },
    // 準備の最中（作業ツリーの用意）
    7: {
      flow: "ticket",
      steps: "resolve:ok integration-route:none analyze:ok workspace",
    },
  };
  const d = seq[i];
  if (!d) return null;
  const recs = d.steps === "" ? [] : d.steps.split(" ");
  return {
    definition: null,
    flow: d.flow,
    graph:
      d.flow === "ticket"
        ? TICKET_GRAPH
        : d.flow === "ticket-light"
          ? TICKET_LIGHT_GRAPH
          : null,
    requested_kind: d.requested_kind ?? null,
    run_id: `R-${100 + i}`,
    state: d.state ?? "running",
    summary: "",
    steps: recs.map((r, n) => {
      const [step = "", outcome] = r.split(":");
      const running = outcome === undefined;
      return {
        ai: STEP_KIND[step] === "llm",
        attempt: 1,
        cost_unknown: false,
        cost_usd: null,
        effort: null,
        ended_at: running
          ? null
          : `2026-12-01T00:${String(n).padStart(2, "0")}:30.000Z`,
        findings_count: null,
        kind: STEP_KIND[step] ?? "command",
        model: null,
        models_used: [],
        outcome: outcome ?? null,
        started_at: `2026-12-01T00:${String(n).padStart(2, "0")}:00.000Z`,
        state: running ? "running" : "finished",
        step,
      };
    }),
  };
}
