// 偽のデータ（workspace alpha）のうち、進行中（検証中を含む）の課題。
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

export function alphaInProgress(): MockChallenge[] {
  return [
    mk("C-5", "ビルドの高速化", "in_progress", {
      issue_number: 1534,
      priority: "P2",
      flags: {
        running: true,
        progress: {
          step: { id: "quality", attempt: 3, other_running_tasks: 1 },
          tasks_done: 2,
          tasks_total: 3,
        },
      },
      runs: [run("R-7", "C-5")],
      headline: "ビルド時間を半分にする",
    }),
    mk("C-6", "古いバッチの撤去", "in_progress", {
      priority: "P2",
      headline: "夜間の集計バッチを止め、ジョブ定義を消す",
      flags: { running: true, unresponsive: true },
      runs: [run("R-8", "C-6", { started_at: iso(200) })],
    }),
    mk("C-9", "画像変換のコスト超過", "in_progress", {
      priority: "P1",
      headline: "検索結果のサムネイル生成を安い方式へ替える",
      flags: {
        budget: {
          challenge_id: "C-9",
          impl_remaining_usd: 0,
          plan_version: 1,
          review_remaining_usd: 3.5,
          task_id: null,
          stalled: false,
          wait_started_at: null,
        },
      },
    }),
    mk("C-10", "外部 Issue 由来の課題", "in_progress", {
      priority: "P2",
      title:
        "<img src=x onerror=alert(1)> 外部 Issue のタイトルをそのまま取り込んだ",
      description: LONG,
      done_criteria: LONG,
      context: LONG,
      // 切り詰めた長い文章に「全文を開く」が出ることを実ブラウザで確かめるための、長い「やらないこと」
      stages: { ...NO_STAGES, non_goals: [LONG] },
      flags: {
        unresponsive: true,
        discrepancy: ["upstream_updated", "upstream_commented"],
      },
    }),
    mk("C-11", "決済画面の改修", "in_progress", {
      priority: "P2",
      headline: "決済画面を新しいビルド基盤でビルドし直す",
      flags: {
        progress: {
          ai_blocked: false,
          ai_handling: false,
          category: "in_progress",
          planning: false,
          queued_reason: null,
          resume_at: null,
          step: { id: "quality", attempt: 3, other_running_tasks: 1 },
          stop_reason: null,
          tasks_done: 2,
          tasks_total: 5,
        },
        waitingCi: {
          pr_url: "https://example.invalid/pr/88",
        },
      },
    }),
    mk("C-13", "トリアージ待ちの run", "in_progress", {
      priority: "P1",
      headline: "旧バッチを呼ぶ API の残りを洗い出す",
      flags: {
        triage: {
          reason: "run が 3 回連続で同じテストで落ちた。仕様の食い違いの疑い。",
          run_id: "R-9",
        },
      },
    }),
    // 人間の操作は待たない進行中の課題。
    mk("C-14", "旧基盤の撤去", "in_progress", {
      priority: "P2",
      headline: "旧バッチ基盤を止めて消す",
      flags: { progress: { stop_reason: "budget" } },
      context:
        "全体計画「運用費の削減」の 2 段目。旧バッチ基盤は月 40 万円の固定費があり、夜間の障害の半分を占める。ここを消すと、後の「監視の一本化」で見る対象が半分になる。設定の削除が済み、いまはバッチ本体の撤去と、移行の失敗の調査を並べて進めている。",
    }),
    mk("C-17", "キャッシュキーの設計", "in_progress", {
      priority: "P2",
      headline: "ロックファイルの差だけでキャッシュを捨てる",
      flags: {
        running: true,
        progress: {
          step: { id: "custom-check", attempt: 1, other_running_tasks: 0 },
        },
      },
      runs: [run("R-10", "C-17", { started_at: iso(15) })],
    }),
    // 自動では解けない外部待ちの例（他チームへの相談待ち）
    mk("C-20", "返金 API の上限の確認", "in_progress", {
      priority: "P1",
      headline: "決済チームに返金 API の上限を問い合わせている",
    }),
    // 人間の操作待ちの親 C-3 の子（進行中）。親の課題の子
    mk("C-26", "再送の重複テストの追加", "in_progress", {
      priority: "P2",
      headline: "冪等キーの再送が 1 通だけ届くことを確かめるテストを足す",
    }),
    // 人間の操作待ちが多い課題（flywheel#464）。実施中のまま、トリアージ・予算・操作の承認・食い違いの
    // 4 つを待つ（待ちが多い課題の例）
    mk("C-28", "請求データの夜間集計を新しい基盤へ載せ替える", "in_progress", {
      priority: "P1",
      description:
        "夜間の集計を新しい基盤へ載せ替える。**旧基盤の負荷**を下げるのが目的。",
      done_criteria:
        "- 新基盤で夜間集計が **3 日続けて** 成功する\n- 旧基盤のジョブを止めても請求が崩れない",
      plans: [
        plan(
          1,
          "## 方針\n\n旧基盤の集計を、新基盤の同じ表へ書き出す形に置き換える。\n\n| 手順 | 担当 | 確かめ方 | 備考 |\n| --- | --- | --- | --- |\n| 1. 書き出し先の表を作る | 基盤 | 表がある | 列の名前は旧基盤とそろえる。長い説明が続いても枠の中で横にスクロールできる |\n| 2. 集計クエリを移す | 請求 | 件数が一致する | 夜間の 3 時に走らせる |\n\n```sql\nSELECT customer_id, SUM(amount) AS total FROM invoices WHERE closed_at >= now() - interval '1 day' GROUP BY customer_id ORDER BY total DESC;\n```",
        ),
      ],
      headline: "夜間集計を新基盤で回し、旧基盤の負荷を下げる",
      flags: {
        running: true,
        progress: {
          step: { id: "implement", attempt: 1, other_running_tasks: 1 },
          tasks_done: 3,
          tasks_total: 8,
        },
        triage: {
          reason: "run が 2 回続けて同じ集計の検査で落ちた。",
          run_id: "R-11",
        },
        budget: {
          challenge_id: "C-28",
          impl_remaining_usd: 0,
          plan_version: 1,
          review_remaining_usd: 2,
          task_id: null,
          stalled: false,
          wait_started_at: null,
        },
        discrepancy: ["upstream_updated"],
      },
      // タスクの詳細の実行の記録（#810）。T-43 は委譲が 2 件（古い方は失敗・新しい方は実行中）、T-42 は別のタスクの実行。
      runs: [
        run("R-11", "C-28", { started_at: iso(20) }),
        // 実行の記録（#809）。判断点の実行と、タスクに付いた失敗の実行。
        run("R-14", "C-28", {
          kind: "judgment",
          judgment: "J2",
          started_at: iso(310),
          result: "succeeded",
          cost_usd: 0.42,
        }),
        run("R-18", "C-28", {
          kind: "delegate",
          task_id: "T-40",
          started_at: iso(70),
          result: "errored",
          cost_usd: 3.1,
        }),
        run("R-15", "C-28", {
          kind: "delegate",
          task_id: "T-43",
          started_at: iso(60),
          ended_at: iso(50),
          result: "errored",
          cost_usd: 0.8,
        }),
        run("R-16", "C-28", {
          kind: "delegate",
          task_id: "T-43",
          started_at: iso(30),
          cost_usd: 1.25,
        }),
        // 変化の無かった状態確認（#1482）。印付きの連続した 3 件は、委譲ごとの束（observation_groups）で 1 件にまとめる。
        ...[0, 1, 2].map((i) =>
          run(`R-2${i}`, "C-28", {
            kind: "contract",
            started_at: iso(400 - i * 5),
            ended_at: iso(400 - i * 5),
            result: "succeeded",
            cost_usd: 0,
            contract_run_id: 1,
            observation_unchanged: true,
          }),
        ),
        run("R-17", "C-28", {
          kind: "delegate",
          task_id: "T-42",
          started_at: iso(90),
          ended_at: iso(80),
          result: "succeeded",
        }),
      ],
      // タスクの詳細の問いと回答（#810）。T-44 は答え待ち、T-43 は対話で答えて計画の作り直しへ回した回答、T-42 は別のタスクの問い。
      holds: [
        taskHold("T-44", iso(15), {
          question: "書き出し先の表が既にあるときは、作り直しますか。",
        }),
        taskHold("T-43", iso(70), {
          question: "列の名前は旧基盤とそろえますか。",
          answer: "そろえる",
          answered_at: iso(65),
          relay_quote: "旧基盤とそろえてほしい",
          replan: true,
          note_undelivered: false,
        }),
        taskHold("T-42", iso(100), {
          question: "別のタスクの問い。",
          answer: "はい",
          answered_at: iso(95),
        }),
      ],
      operations: [
        op("O-28", "C-28", "release", "pending", "集計の切り替えをmain マージ"),
      ],
    }),
    mk("C-30", "旧フォームの送信先の付け替え", "in_progress", {
      priority: "P2",
      headline: "旧フォームの送信を新しい窓口へ流す",
      flags: { running: true },
      runs: [run("R-13", "C-30", { started_at: iso(10) })],
    }),
    // 一言でと位置づけが長い親（flywheel#482）。長い文は折り返し、畳むと末尾に「続き」が出る。
    // 別の課題 C-34 が子 C-32 を前提にしている形を作る
    mk("C-31", "配布形式 v5 への切り替え", "in_progress", {
      priority: "P1",
      flags: { progress: { queued_reason: "unmet_dependencies" } },
      headline:
        "配布の形式を v5 に切り替え、旧形式（v4）の読み込みと書き出しを段階的に外して、利用者の手元の移行の手順を 1 本にまとめる",
      context:
        "全体計画「配布の簡素化」の 3 段目。v4 の形式は読み込みの経路が 2 つあり、障害の調査のたびに両方を見る手間がかかっている。v5 に切り替えると経路が 1 つになり、後の「署名の必須化」と「差分配布」がこの形式に乗る。いまは新形式の書き出しを先に入れ、旧形式の読み込みは証明書の更新（C-34）が済んでから外す。移行の手順書は切り替えの最後に 1 本にまとめる。",
    }),
    mk("C-33", "新形式の書き出しを足す", "in_progress", {
      priority: "P1",
      headline: "v5 の形式で成果物を書き出す",
      flags: { running: true },
      runs: [run("R-14", "C-33", { started_at: iso(25) })],
    }),
    mk("C-34", "配布サーバの証明書の更新", "in_progress", {
      priority: "P1",
      headline: "期限の近い証明書を新しい鍵で取り直す",
      flags: {
        progress: {
          stop_reason: "rate_limited",
          resume_at: "2026-12-06T04:00:00Z",
        },
      },
    }),
  ];
}
