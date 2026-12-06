// ブラウザ内の偽のストア。開発時の mock モードだけが読み込む（本番のビルドには入らない）。
// 返す形は types.gen.ts と仕様の API の節に従う。状態の導出は本物では core がやるが、ここでは同じ表を写す。

import type {
  Approval,
  BudgetExhausted,
  Card,
  Challenge,
  ChallengeCard,
  CycleStatus,
  CycleWork,
  DirectCompletion,
  Hold,
  Ingestable,
  Operation,
  PlanDetail,
  Progress,
  Requirement,
  Run,
  SliceSplit,
  SpecDraft,
  StagePair,
  Stages,
  StatusResponse,
  Waiting,
  WaitingChallenge,
  Workspace,
} from "../api/types.gen.ts";
import { type DiscrepancyKind, HOLD_KIND_PARENT_DIRECT } from "../labels.ts";
import { type DepSeed, seedDeps } from "./deps.ts";
import { type LargeSpec, largeWorkspace } from "./large.ts";

export interface Flags {
  running?: boolean;
  unresponsive?: boolean;
  waitingCi?: { checks: string; pr_url: string };
  budget?: BudgetExhausted;
  discrepancy?: DiscrepancyKind[];
  triage?: { reason: string; run_id: string };
  slot?: { path: string; repo: string; slot_id: string; run_id: string };
}

// 段階の欄のサンプル（無ければ全部 null）。本物では core が持つ値を写す。
export const NO_STAGES: Stages = {
  actual: null,
  expected: null,
  figure: null,
  issues: null,
  issues_answer: null,
  non_goals: null,
};

// 予想と実物を位置で対にする（本物の core.Pairs と同じ。偽の API だけで使う）。
export function pairsOf(s: Stages): StagePair[] {
  const n = Math.max(s.expected?.length ?? 0, s.actual?.length ?? 0);
  return Array.from({ length: n }, (_, i) => ({
    expected: s.expected?.[i] ?? null,
    actual: s.actual?.[i] ?? null,
  }));
}

export interface MockChallenge {
  stages: Stages;
  c: Challenge;
  headline: string | null;
  context: string | null;
  holds: Hold[];
  // 親が直接行った完了の記録（無ければ空）
  directCompletions: DirectCompletion[];
  // 完了確認待ちの検証が「本番反映で満たされる見込み」と区分した条件（無ければ空）
  conditionsAfterRelease: string[];
  // いまの完了確認待ちが、直接行った完了（T17）で入ったものか。本物の challenge.completion_direct と同じ意味で、
  // 承認の ① が direct_completion を返すのはこれが真のときだけ（記録があっても、検証の met で入り直したときは返さない）。
  // 完了確認待ちを出る遷移で偽に戻る。
  completionDirect: boolean;
  operations: Operation[];
  plans: PlanDetail[];
  approvals: Approval[];
  runs: Run[];
  flags: Flags;
  // 下書きづくりの記録（無ければ課題の詳細の spec_draft は null）
  specDraft?: SpecDraft;
  // 仕様の文書の場所（無ければ課題の詳細の spec_path は null）と、本文を返す口が返す本文（無ければ、ファイルがまだ無い）
  specPath?: string;
  specBody?: string;
  // 要求の記録と区切りを分ける記録（無ければ課題の詳細の requirement・slice_split は null）
  requirement?: Requirement;
  sliceSplit?: SliceSplit;
}

export interface MockWorkspace {
  meta: Workspace;
  items: MockChallenge[];
  cycle: CycleStatus;
  // サイクルを回すと進むもの（状況の API の cycle_work）。無ければ 0 件。
  cycleWork?: CycleWork;
  // 課題どうしの偽の前提（依存）。課題の詳細の waiting が使う
  deps: DepSeed;
}

export const STATUS_LABEL: Record<string, string> = {
  unclassified: "未分類",
  classified: "分類済",
  awaiting_plan_approval: "計画承認待ち",
  in_progress: "着手中",
  verifying: "検証中",
  awaiting_completion_approval: "完了確認待ち",
  done: "完了",
  awaiting_human: "人間対応待ち",
  withdrawn: "取り下げ",
};

const T0 = Date.parse("2026-10-12T09:00:00Z");
const iso = (minAgo: number) => new Date(T0 - minAgo * 60_000).toISOString();

export function mk(
  id: string,
  title: string,
  status: string,
  p: Partial<Omit<MockChallenge, "c">> & Partial<Challenge> = {},
): MockChallenge {
  const {
    headline,
    context,
    holds,
    directCompletions,
    conditionsAfterRelease,
    completionDirect,
    operations,
    plans,
    approvals,
    runs,
    flags,
    stages,
    specDraft,
    specPath,
    specBody,
    requirement,
    sliceSplit,
    ...rest
  } = p;
  return {
    stages: stages ?? NO_STAGES,
    c: {
      context: context ?? null,
      created_at: iso(600),
      description: "",
      done_criteria: "",
      headline: headline ?? null,
      id,
      priority: null,
      reporter: "masami",
      status,
      status_label: STATUS_LABEL[status] ?? status,
      title,
      updated_at: iso(30),
      urgency: null,
      version: 1,
      ...rest,
    },
    headline: headline ?? null,
    context: context ?? null,
    holds: holds ?? [],
    directCompletions: directCompletions ?? [],
    conditionsAfterRelease: conditionsAfterRelease ?? [],
    completionDirect: completionDirect ?? false,
    operations: operations ?? [],
    plans: plans ?? [],
    approvals: approvals ?? [],
    runs: runs ?? [],
    flags: flags ?? {},
    specDraft,
    specPath,
    specBody,
    requirement,
    sliceSplit,
  };
}

const op = (
  id: string,
  challenge_id: string,
  kind: string,
  state: string,
  summary: string,
): Operation => ({
  approval_blocked_reason: null,
  approvable: state === "pending",
  approved_head: null,
  challenge_id,
  closed_at: null,
  closed_reason: null,
  consecutive_failures: 0,
  created_at: iso(120),
  executed_at: null,
  id,
  kind,
  last_execution_detail: null,
  last_execution_result: null,
  merge_commit: null,
  ref: null,
  state,
  summary,
  superseded_by: null,
  supersedes: null,
  version: 1,
  waiting_since: null,
});

const plan = (version: number, body: string): PlanDetail => ({
  body,
  created_at: iso(300),
  spec: null,
  version,
});

const run = (id: string, challenge_id: string, p: Partial<Run> = {}): Run => ({
  challenge_id,
  cost_source: "claude",
  cost_usd: 1.25,
  cycle_budget_usd: 20,
  cycle_id: "Y-1",
  ended_at: null,
  error: null,
  flywheel_version: null,
  id,
  judgment: null,
  kind: "delegate",
  max_budget_usd: 10,
  rate_limited: false,
  result: null,
  session_id: null,
  started_at: iso(45),
  task_id: null,
  ...p,
});

const taskHold = (
  task_id: string,
  raised_at: string,
  p: Partial<Hold>,
): Hold => ({
  hold_id: `H-${task_id.replace("T-", "")}`,
  scope: "task",
  answer: null,
  answer_option: null,
  answered_at: null,
  answered_by: null,
  answered_channel: null,
  answered_verification: null,
  closed_at: null,
  from_status: "in_progress",
  from_status_label: "着手中",
  kind: "human",
  options: [],
  question: "",
  raised_at,
  relay_quote: null,
  relay_session: null,
  replan: false,
  run_id: null,
  stop_kind: null,
  supervisor_findings: null,
  supervisor_recommendation: null,
  supervisor_state: null,
  task_id,
  ...p,
});

const LONG = `${"この値はカードに全文を出すと幅 320px の列で何行にも伸びる。".repeat(8)}\n2 行目: 外部の Issue 本文をそのまま取り込んだ想定の長い説明。`;

// 下書きづくりの問いの保留を持つ課題（下書きづくりの保留の画面の通しの試験が使う）。
function specQuestionChallenge(): MockChallenge {
  const holdId = "H-1";
  const option = (id: string, label: string) => ({
    id,
    label,
    description: "",
    button: true,
  });
  return mk("C-4", "予約の取り消しを足す", "awaiting_human", {
    priority: "P1",
    headline: "利用者が自分で予約を取り消せるようにする",
    specBody: "# 予約の取り消しの仕様\n\n利用者が自分で予約を取り消せる。",
    specDraft: {
      answers: [
        {
          kind: "answer",
          attempt: 1,
          question: "取り消した記録は、どの表に残しますか",
          answer: "いまの作業ログに残す",
          by: "supervisor",
          basis: [{ path: "docs/architecture.md", locator: "作業ログの節" }],
        },
      ],
      attempts: 1,
      base_path: null,
      hold_id: holdId,
      hold_reason: "spec_question",
      max_attempts: 3,
      path: ".flywheel/specs/c-4.md",
      questions: [
        {
          question: "取り消しは、実行中の処理にも効かせますか",
          options: [
            { label: "実行中にも効かせる" },
            { label: "待ちの処理だけ" },
          ],
          recommended: 1,
          reason: "課題の説明が、すぐ止めたいと書いているため",
        },
      ],
      reason: "新しい機能で、複数のタスクに分かれる",
      repo: "app",
      state: "awaiting_owner",
    },
    holds: [
      {
        hold_id: holdId,
        scope: "challenge",
        answer: null,
        answer_option: null,
        answered_at: null,
        answered_by: null,
        answered_channel: null,
        answered_verification: null,
        closed_at: null,
        relay_quote: null,
        relay_session: null,
        replan: false,
        from_status: "classified",
        from_status_label: "分類済",
        kind: "human",
        check: "seed-spec-h1",
        options: [
          option("answer", "推奨のまま進める"),
          option("proceed", "いまの下書きで計画へ進む"),
          option("skip", "仕様の文書なしで計画する"),
        ],
        question: "仕様の下書きに、決めないと進まない問いが 1 件残りました。",
        raised_at: iso(20),
        run_id: null,
        stop_kind: null,
        supervisor_findings: null,
        supervisor_recommendation: null,
        supervisor_state: null,
        task_id: null,
      },
    ],
  });
}

// 区切りを分ける保留を持つ課題（問いの保留の課題の保留を元に、問いと選択肢を変える）。
function sliceSplitChallenge(): MockChallenge {
  const option = (id: string, label: string) => ({
    id,
    label,
    description: "",
    button: true,
  });
  const slice = (title: string, depends_on: number[]) => ({
    context: "通知の機能の一部",
    depends_on,
    headline: title,
    repo: "app",
    scope: `${title}だけをやる`,
    summary: `${title}ための区切り`,
    title,
  });
  return mk("C-7", "通知をまとめて受け取れるようにする", "awaiting_human", {
    priority: "P1",
    sliceSplit: {
      evidence_path: ".flywheel/requirements/split-C-7.md",
      hold_id: "H-1",
      reason: "設定と送信は、それぞれ単独で出荷できる",
      slices: [
        slice("通知の設定を保存する", []),
        slice("通知をまとめて送る", [1]),
      ],
      state: "awaiting_owner",
    },
    holds: specQuestionChallenge().holds.map((h) => ({
      ...h,
      check: "seed-split-h1",
      question: "この課題は、区切り 1 つに収まらないと見ました。",
      options: [
        option("split", "この案で分ける"),
        option("single", "分けずに 1 つの課題で進める"),
      ],
    })),
  });
}

// 要求の記録を指す、完了した区切りの課題（同じ要求の課題が残っているので、要求は解決の前）。
function requirementChallenge(): MockChallenge {
  return mk("C-8", "書き出しの期間を指定する", "done", {
    requirement: {
      challenges: [
        { id: "C-4", status: "awaiting_human", title: "予約の取り消しを足す" },
        { id: "C-8", status: "done", title: "書き出しの期間を指定する" },
      ],
      chat_session: null,
      created_at: iso(500),
      evidence_path: ".flywheel/requirements/split-C-10.md",
      external_key: "example/app#41",
      id: "RQ-1",
      origin: "issue",
      origin_challenge_id: "C-10",
      resolved_at: null,
      title: "書き出しを使いやすくする",
      url: "https://github.com/example/app/issues/41",
    },
  });
}

// 下書きづくりの失敗の保留を持つ課題（問いの保留の課題を元に、理由・回数・選択肢を変える）。
function specFailedChallenge(): MockChallenge {
  const base = specQuestionChallenge();
  return {
    ...base,
    c: { ...base.c, id: "C-5", title: "予約の変更を足す" },
    specBody: undefined,
    specDraft: base.specDraft && {
      ...base.specDraft,
      answers: [],
      hold_reason: "spec_failed",
      path: ".flywheel/specs/c-5.md",
      questions: [],
    },
    holds: base.holds.map((h) => ({
      ...h,
      check: "seed-spec-failed",
      question: "仕様の下書きづくりが失敗しました。",
      options: [
        { id: "retry", label: "やり直す", description: "", button: true },
        ...h.options.filter((o) => o.id !== "answer"),
      ],
    })),
  };
}

// 回数の上限の保留と、下書きづくりでない保留を 1 つずつ持つ課題。
function specAttemptLimitChallenge(): MockChallenge {
  const base = specQuestionChallenge();
  const [spec] = base.holds as [Hold];
  return {
    ...base,
    c: { ...base.c, id: "C-6", title: "予約の通知を足す" },
    specDraft: base.specDraft && {
      ...base.specDraft,
      attempts: 3,
      hold_id: "H-2",
      hold_reason: "spec_attempt_limit",
      path: ".flywheel/specs/c-6.md",
    },
    holds: [
      {
        ...spec,
        check: undefined,
        options: [],
        question: "通知の送り先はどこにしますか。",
      },
      {
        ...spec,
        hold_id: "H-2",
        check: "seed-spec-limit",
        question: "仕様の下書きづくりが、回数の上限に達しました。",
        options: spec.options.filter((o) => o.id !== "answer"),
      },
    ],
  };
}

export function seed(): Record<string, MockWorkspace> {
  const depSeeds = seedDeps();
  const alpha: MockChallenge[] = [
    mk("C-1", "ログイン画面の文言を直す", "unclassified", {
      description: "ボタンの文言が「送信」のままになっている。",
      urgency: "低",
    }),
    mk("C-2", "検索 API にページングを足す", "classified", {
      priority: "P1",
      urgency: "中",
      description: "一覧が 1000 件を超えると遅い。",
      done_criteria: "page と per_page を受け取り、合計件数を返す。",
      headline: "検索 API をページングで返せるようにする",
      context:
        "全体計画の「一覧の高速化」の最初の段。後の無限スクロールがこの API に乗る。",
    }),
    mk("C-3", "通知メールの再送制御", "awaiting_plan_approval", {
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
        plan(
          1,
          "1. 送信に冪等キーを足す\n2. キューの再試行で同じキーを使う\n3. 重複送信のテストを足す",
        ),
      ],
    }),
    mk("C-4", "管理画面の権限チェックを直す", "awaiting_plan_approval", {
      priority: "P1",
      headline: "閲覧者が編集ボタンを押せてしまう穴をふさぐ",
      version: 2,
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
            answer: "いまの設定の読み込みに足す",
            by: "supervisor",
            basis: [{ path: "docs/architecture.md", locator: "設定の節" }],
          },
          {
            kind: "note",
            attempt: 1,
            question: "",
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
    mk("C-5", "ビルドの高速化", "in_progress", {
      priority: "P2",
      flags: { running: true },
      runs: [run("R-7", "C-5")],
      headline: "ビルド時間を半分にする",
    }),
    mk("C-6", "古いバッチの撤去", "in_progress", {
      priority: "P2",
      headline: "夜間の集計バッチを止め、ジョブ定義を消す",
      flags: { running: true, unresponsive: true },
      runs: [run("R-8", "C-6", { started_at: iso(200) })],
    }),
    mk("C-7", "料金表の計算を直す", "awaiting_completion_approval", {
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
        op("O-1", "C-7", "release", "pending", "v1.4.0 を本番へ出す"),
      ],
    }),
    mk("C-8", "移行スクリプトの失敗調査", "awaiting_human", {
      priority: "P1",
      headline: "旧テーブルの移行が 3 割で止まる原因を突き止める",
      version: 2,
      holds: [
        {
          hold_id: "H-1",
          scope: "challenge",
          answer: null,
          answer_option: null,
          answered_at: null,
          answered_by: null,
          answered_channel: null,
          answered_verification: null,
          closed_at: null,
          relay_quote: null,
          relay_session: null,
          replan: false,
          from_status: "in_progress",
          from_status_label: "着手中",
          kind: "human",
          // 画面のボタンで答えられる選択肢（ボタンの回答の画面の通しの試験が使う）。
          check: "seed-h1",
          options: [
            {
              id: "include",
              label: "含める",
              description: "3 万件増えます",
              button: true,
            },
            {
              id: "exclude",
              label: "含めない",
              description: "",
              button: true,
            },
            {
              id: "talk",
              label: "別の方法で決める",
              description: "",
              button: false,
            },
          ],
          question:
            "旧テーブルの deleted_at が NULL の行を移行対象に含めてよいですか？ 含めると 3 万件増えます。",
          raised_at: iso(90),
          run_id: null,
          stop_kind: null,
          supervisor_findings: null,
          supervisor_recommendation: null,
          supervisor_state: null,
          task_id: null,
        },
      ],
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
      flags: { discrepancy: ["upstream_updated", "upstream_commented"] },
    }),
    mk("C-11", "決済画面の改修", "verifying", {
      priority: "P2",
      headline: "決済画面を新しいビルド基盤でビルドし直す",
      flags: {
        waitingCi: {
          checks: "ci/unit: pending, ci/e2e: pending",
          pr_url: "https://example.invalid/pr/88",
        },
      },
    }),
    mk("C-12", "古い設定の削除", "done", {
      priority: "P2",
      version: 6,
      headline: "使われていない設定キーを消す",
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
    // 人間の操作は待たない着手中の課題。
    mk("C-14", "旧基盤の撤去", "in_progress", {
      priority: "P2",
      headline: "旧バッチ基盤を止めて消す",
      context:
        "全体計画「運用費の削減」の 2 段目。旧バッチ基盤は月 40 万円の固定費があり、夜間の障害の半分を占める。ここを消すと、後の「監視の一本化」で見る対象が半分になる。設定の削除が済み、いまはバッチ本体の撤去と、移行の失敗の調査を並べて進めている。",
    }),
    mk("C-15", "ビルドと配布の改善", "classified", {
      priority: "P2",
      headline: "ビルドを速くし、配布を手順書なしで回せるようにする",
      context:
        "開発の待ち時間を減らす計画の土台。検索 API のページング（C-2）の配布もここで整えた手順に乗る。",
    }),
    mk("C-16", "依存のキャッシュ", "classified", {
      priority: "P2",
      headline: "依存の取得を毎回やり直さない",
      context: "ビルドの高速化のうち、取得の待ちを削る部分。",
    }),
    mk("C-17", "キャッシュキーの設計", "in_progress", {
      priority: "P2",
      headline: "ロックファイルの差だけでキャッシュを捨てる",
      flags: { running: true },
      runs: [run("R-10", "C-17", { started_at: iso(15) })],
    }),
    // 先行が終わるのを待つ後続（依存の後続は、先行が完了するまで分類済か計画承認待ちに留まる）
    mk("C-18", "旧テーブルの削除", "classified", {
      priority: "P2",
      headline: "移行が済んだ旧テーブルを消す",
    }),
    mk("C-19", "配布手順の更新", "classified", {
      priority: "P2",
      headline: "新しいビルドの成果物を出す手順に書き換える",
    }),
    // 自動では解けない外部待ちの例（他チームへの相談待ち）
    mk("C-20", "返金 API の上限の確認", "in_progress", {
      priority: "P1",
      headline: "決済チームに返金 API の上限を問い合わせている",
    }),
    // 取り下げた課題。動いている課題（C-18）の前提
    mk("C-21", "旧テーブルの参照元の洗い出し", "withdrawn", {
      priority: "P2",
      headline: "別の調査で済んだので取り下げた",
    }),
    // 何ともつながらない完了の課題。課題の画面では、「完了した課題を開く」を押すまで出ない
    mk("C-22", "ログ出力の整理", "done", {
      priority: "P3",
      version: 4,
      headline: "不要なログ出力を削った",
    }),
    // 分類待ち・計画待ちの課題。C-23 → C-24 は依存でつながる 2 件。優先度が P0 の C-25 は、ほかとつながらない 1 件
    mk("C-23", "エラーページの文言の見直し", "unclassified", {
      priority: "P3",
      urgency: "低",
      description: "404 と 500 のページの文言がそっけない。",
    }),
    mk("C-24", "CSV 出力の文字コードの指定", "classified", {
      priority: "P2",
      headline: "出力時に文字コードを選べるようにする",
    }),
    // 人間の操作待ちの親 C-3 の子（着手中）。親の課題の詳細の「関係する課題」に子として出る
    mk("C-26", "再送の重複テストの追加", "in_progress", {
      priority: "P2",
      headline: "冪等キーの再送が 1 通だけ届くことを確かめるテストを足す",
    }),
    // C-1 の子（C-2 から見て孫）。C-2 は実施中の C-5 から依存で 2 段先（C-5 → C-19 → C-2）。
    // 注目は推移的なので、注目に当たらない子 C-1・孫 C-27 も前に出る
    mk("C-27", "ログイン画面の文言の翻訳", "unclassified", {
      headline: "英語の文言も同じ言い回しにそろえる",
    }),
    mk("C-25", "決済 API の障害の一次対応", "unclassified", {
      priority: "P0",
      urgency: "高",
      description: "決済 API が断続的に 500 を返している。",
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
        },
        discrepancy: ["upstream_updated"],
      },
      // タスクの詳細の実行の記録（#810）。T-43 は委譲が 2 件（古い方は失敗・新しい方は実行中）、T-42 は別のタスクの実行。
      runs: [
        run("R-11", "C-28", { started_at: iso(20) }),
        // 経緯の実行の行（#809）。判断点の実行と、タスクに付いた失敗の実行。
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
        // 変化の無かった状態確認（#1482）。印付きの連続した 3 件は、経緯で 1 件に束ねる。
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
        }),
        taskHold("T-42", iso(100), {
          question: "別のタスクの問い。",
          answer: "はい",
          answered_at: iso(95),
        }),
      ],
      operations: [
        op("O-1", "C-28", "release", "pending", "集計の切り替えを本番へ反映"),
      ],
    }),
    // 人間の操作待ちが多い親（flywheel#464）。完了の承認・トリアージ・予算・操作の承認・食い違いの 5 つを待ちながら
    // 自身も実施中で、実施中の子 C-30 を持つ（待ちが多い親の例）
    mk(
      "C-29",
      "問い合わせ窓口の一本化と旧フォームの撤去",
      "awaiting_completion_approval",
      {
        priority: "P1",
        headline: "窓口を 1 つにまとめ、古いフォームを消す",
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
          },
          discrepancy: ["upstream_commented"],
        },
        runs: [run("R-12", "C-29", { started_at: iso(25) })],
        operations: [
          op("O-1", "C-29", "release", "pending", "旧フォームを本番から外す"),
        ],
      },
    ),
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
      headline:
        "配布の形式を v5 に切り替え、旧形式（v4）の読み込みと書き出しを段階的に外して、利用者の手元の移行の手順を 1 本にまとめる",
      context:
        "全体計画「配布の簡素化」の 3 段目。v4 の形式は読み込みの経路が 2 つあり、障害の調査のたびに両方を見る手間がかかっている。v5 に切り替えると経路が 1 つになり、後の「署名の必須化」と「差分配布」がこの形式に乗る。いまは新形式の書き出しを先に入れ、旧形式の読み込みは証明書の更新（C-34）が済んでから外す。移行の手順書は切り替えの最後に 1 本にまとめる。",
    }),
    mk("C-32", "旧形式の読み込みを外す", "classified", {
      priority: "P1",
      headline: "v4 の読み込みの経路を消し、v5 だけを読む",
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
    }),
  ];
  const beta: MockChallenge[] = [
    mk("C-1", "レポートの CSV 出力", "classified", {
      priority: "P2",
      headline: "月次レポートを表計算で開ける形でも出す",
    }),
    mk("C-2", "デプロイ手順の整理", "awaiting_plan_approval", {
      priority: "P1",
      headline: "手作業の残るデプロイ手順を 1 本にまとめる",
      plans: [plan(1, "手順書を 1 本にまとめ、手作業の箇所を表にする。")],
    }),
    mk("C-3", "監視のしきい値見直し", "awaiting_completion_approval", {
      priority: "P1",
      headline: "誤検知の多い警報のしきい値を上げる",
      version: 3,
      done_criteria: "誤検知が週 5 件以下になる。",
      operations: [
        op("O-1", "C-3", "release", "pending", "監視設定を本番へ反映"),
        op("O-2", "C-3", "notify", "pending", "運用チームへ変更を通知"),
      ],
    }),
    specQuestionChallenge(),
    specFailedChallenge(),
    specAttemptLimitChallenge(),
    sliceSplitChallenge(),
    requirementChallenge(),
  ];
  const ok = (name: string): Workspace => ({
    error: null,
    name,
    path: `/mock/${name}`,
    state: "ok",
  });
  return {
    alpha: {
      meta: ok("alpha"),
      items: alpha,
      cycle: {
        state: "running",
        last_started_at: iso(12),
        last_ended_at: iso(90),
        last_result: "completed",
        last_end_reason: null,
        running: null,
      },
      cycleWork: {
        stages: {
          classify: 1,
          cleanup: 0,
          improve: 0,
          learn: 0,
          plan: 1,
          release: 0,
          run: 1,
          settle: 0,
          supervise: 0,
          verify: 0,
        },
        total: 3,
      },
      deps: depSeeds.alpha,
    },
    beta: {
      meta: ok("beta"),
      items: beta,
      cycle: {
        state: "idle",
        last_started_at: iso(2010),
        last_ended_at: iso(2000),
        last_result: "completed",
        last_end_reason: null,
        running: null,
      },
      cycleWork: {
        stages: {
          classify: 0,
          cleanup: 0,
          improve: 0,
          learn: 0,
          plan: 0,
          release: 1,
          run: 0,
          settle: 0,
          supervise: 0,
          verify: 1,
        },
        total: 2,
      },
      deps: depSeeds.beta,
    },
    gamma: {
      meta: {
        error: "ストアが見つかりません",
        name: "gamma",
        path: "/mock/gamma",
        state: "store_not_found",
      },
      items: [],
      cycle: {
        state: "idle",
        last_started_at: null,
        last_ended_at: null,
        last_result: null,
        last_end_reason: null,
        running: null,
      },
      deps: { deps: [] },
    },
  };
}

// --- 導出（本物では core が決定的に導く値を、ここでは仕様の表のとおりに写す） ---

const HUMAN_STATES = [
  "awaiting_plan_approval",
  "awaiting_completion_approval",
  "awaiting_human",
];

// 区分の型（labels.ts の DiscrepancyKind）から引く。型の無い文字列で書かない。
const CYCLE_KIND: DiscrepancyKind = "dependency_cycle";
// 更新日時だけの変化（確認用の通知）。印と review_discrepancy に数えない（core の NotificationOnly と同じ）。
const NOTIFICATION_KIND: DiscrepancyKind = "upstream_updated";

// 人間対応待ちで、いま開いている保留の種類が親が直接行う（core の listParentAgentChallenges と同じ規則）。
export function isParentAgent(m: MockChallenge): boolean {
  if (m.c.status !== "awaiting_human") return false;
  const open = m.holds.filter((h) => h.answer === null && h.closed_at === null);
  return open[open.length - 1]?.kind === HOLD_KIND_PARENT_DIRECT;
}

export function cardOf(m: MockChallenge): Card {
  const f = m.flags;
  // 種類が dependency_cycle だけの食い違いは印と review_discrepancy に数えない（M45H19。core と同じ）。
  const disc =
    f.discrepancy !== undefined &&
    (f.discrepancy.length === 0 ||
      f.discrepancy.some((k) => k !== CYCLE_KIND && k !== NOTIFICATION_KIND));
  const modifiers: string[] = [];
  if (f.running) modifiers.push("running");
  if (f.unresponsive) modifiers.push("unresponsive");
  if (f.waitingCi) modifiers.push("waiting_ci");
  if (f.budget) modifiers.push("budget_exhausted");
  if (disc) modifiers.push("discrepancy");
  const actions: string[] = [];
  const s = m.c.status;
  if (s === "awaiting_plan_approval") actions.push("approve_plan");
  if (s === "awaiting_completion_approval") actions.push("approve_completion");
  if (s === "awaiting_human" && !isParentAgent(m))
    actions.push("answer_question");
  if (f.triage) actions.push("triage");
  if (f.budget) actions.push("increase_budget");
  if (m.operations.some((o) => o.state === "pending"))
    actions.push("approve_operation");
  if (disc) actions.push("review_discrepancy");
  if (f.slot) actions.push("clear_slot");
  return {
    activity: null,
    context: m.context,
    headline: m.headline,
    modifiers,
    next_human_actions: actions,
    progress: mockProgress(s, f, actions),
    slot_ids: f.slot ? [f.slot.slot_id] : [],
    state: s,
  };
}

// 偽の API の課題の区分。core の判定表（状態を読めない → あなた待ち → 進行中 …）を、偽の材料で見える範囲だけ写した簡易版。
function mockProgress(
  status: string,
  f: Flags,
  actions: string[],
): Progress | null {
  const base: Progress = {
    ai_handling: false,
    category: null,
    planning: false,
    queued_reason: null,
    resume_at: null,
    step: null,
    stop_reason: null,
    tasks_done: null,
    tasks_total: null,
  };
  if (status === "done" || status === "withdrawn") return base;
  if (f.unresponsive) return { ...base, category: "unknown" };
  if (actions.length > 0 || status === "awaiting_plan_approval")
    return { ...base, category: "awaiting_human" };
  if (f.running || f.waitingCi || status === "verifying")
    return { ...base, category: "in_progress" };
  if (status === "unclassified" || status === "classified")
    return { ...base, planning: true };
  return { ...base, category: "in_progress" };
}

// 課題 id が待っている理由（`GET …/challenges/{id}` の waiting）。まだ終わっていない前提の課題。id 自身が終わっていれば空。
export function waitingOf(w: MockWorkspace, id: string): Waiting {
  const byId = new Map(w.items.map((m) => [m.c.id, m]));
  const idNum = (x: string) => Number(x.replace(/^\D+/, ""));
  const ended = (x: string) => {
    const st = byId.get(x)?.c.status;
    return st === "done" || st === "withdrawn";
  };
  const pick = (other: string): WaitingChallenge => ({
    challenge_id: other,
    status: byId.get(other)?.c.status ?? "",
    title: byId.get(other)?.c.title ?? "",
  });
  if (ended(id)) return { prerequisites: [] };
  const sorted = (xs: string[]) => [...xs].sort((a, b) => idNum(a) - idNum(b));
  const deps = w.deps.deps;
  return {
    prerequisites: sorted(
      deps
        .filter(
          (d) =>
            d.kind === "prerequisite" &&
            d.to === id &&
            byId.get(d.from)?.c.status !== "done",
        )
        .map((d) => d.from),
    ).map(pick),
  };
}

export const toCard = (m: MockChallenge): ChallengeCard => ({
  ...m.c,
  card: cardOf(m),
});

// 取り込めるものの偽のデータ（`ingestable=true` を付けた問い合わせにだけ返す。alpha だけが持つ）。
// 子のある親・既存の課題の下に入る子・単独の 3 件。
// 画面のボタンで取り込んだ指定（偽の取り込みの口が足す）。取り込めるものの一覧から外す。
export const INGESTED_KEYS = new Set<string>();

export function ingestableOf(name: string): Ingestable {
  if (name !== "alpha") return { error: null, items: [] };
  const url = (n: number) => `https://example.invalid/issues/${n}`;
  const ext = (n: number) => `example/repo#${n}`;
  const all: Ingestable = {
    error: null,
    items: [
      {
        children: [
          {
            external_key: ext(902),
            number: 902,
            parent_external_key: ext(901),
            title: "取り込める例: 書き出しの期間の指定を足す",
            url: url(902),
          },
          {
            external_key: ext(903),
            number: 903,
            parent_external_key: ext(901),
            title: "取り込める例: 書き出しの形式を選べるようにする",
            url: url(903),
          },
        ],
        external_key: ext(901),
        number: 901,
        parent_challenge_id: null,
        parent_external_key: null,
        repo: "example/repo",
        title: "取り込める例: 記録の書き出しを期間で絞れるようにする",
        url: url(901),
      },
      {
        children: [],
        external_key: ext(904),
        number: 904,
        parent_challenge_id: "C-2",
        parent_external_key: null,
        repo: "example/repo",
        title: "取り込める例: 検索の並びを選べるようにする",
        url: url(904),
      },
    ],
  };
  return {
    error: all.error,
    items: all.items.filter((it) => !INGESTED_KEYS.has(it.external_key)),
  };
}

// サイクルを回すと進むものの偽の数え方（本物は core が数える）。分類待ち・計画待ち・検証待ちの課題を段ごとに数える。
function cycleWorkOf(items: MockChallenge[]): CycleWork {
  const n = (s: string) => items.filter((m) => m.c.status === s).length;
  const stages = {
    classify: n("unclassified"),
    cleanup: 0,
    improve: 0,
    learn: 0,
    plan: n("classified"),
    release: 0,
    run: 0,
    settle: 0,
    supervise: 0,
    verify: n("verifying"),
  };
  return { stages, total: Object.values(stages).reduce((a, b) => a + b, 0) };
}

export function statusOf(w: MockWorkspace): StatusResponse {
  const items = w.items;
  const parentAgent = items.filter(isParentAgent);
  const nhChallenges = items.filter(
    (m) => HUMAN_STATES.includes(m.c.status) && !isParentAgent(m),
  );
  const humanIds = new Set(
    [...nhChallenges, ...parentAgent].map((m) => m.c.id),
  );
  const actionable = items.filter(
    (m) =>
      m.c.status !== "done" &&
      !humanIds.has(m.c.id) &&
      cardOf(m).next_human_actions.length === 0,
  );
  const ops = (state: string) =>
    items.flatMap((m) => m.operations.filter((o) => o.state === state));
  return {
    actionable: {
      challenges: actionable.map((m) => ({ ...m.c, unmet_dependencies: [] })),
    },
    approved: { operations: ops("approved") },
    binary_commit: "unknown",
    cycle_work: w.cycle.scope?.selected.length
      ? cycleWorkOf(
          items.filter((m) => w.cycle.scope?.selected.includes(m.c.id)),
        )
      : (w.cycleWork ?? cycleWorkOf(items)),
    followups: { open: 0 },
    ingestable: null,
    needs_human: {
      budget_exhausted: items.flatMap((m) =>
        m.flags.budget ? [m.flags.budget] : [],
      ),
      challenges: nhChallenges.map((m) => m.c),
      discrepancies: items.flatMap((m) =>
        m.flags.discrepancy
          ? [
              {
                challenge_id: m.c.id,
                kinds: m.flags.discrepancy,
                ...(m.flags.discrepancy.length > 0 &&
                m.flags.discrepancy.every((k) => k === CYCLE_KIND)
                  ? { cycle_only: true }
                  : {}),
                ...(m.flags.discrepancy.length > 0 &&
                m.flags.discrepancy.every((k) => k === NOTIFICATION_KIND)
                  ? { notification_only: true }
                  : {}),
              },
            ]
          : [],
      ),
      operations: ops("pending"),
      slots: items.flatMap((m) =>
        m.flags.slot ? [{ ...m.flags.slot }].map((s) => ({ ...s })) : [],
      ),
      triage: items.flatMap((m) =>
        m.flags.triage ? [{ challenge_id: m.c.id, ...m.flags.triage }] : [],
      ),
    },
    parent_agent: { challenges: parentAgent.map((m) => m.c) },
    supervisor_checking: { challenges: [], count: 0 },
    waiting_external: {
      challenges: items.flatMap((m) =>
        m.flags.waitingCi
          ? [{ challenge_id: m.c.id, ...m.flags.waitingCi }]
          : [],
      ),
    },
  };
}

// 「親が直接行う」保留の例を入れた偽のデータ（`?mock=parent-direct`のときだけ。既定の seed() は件数を使う試験が多いので
// 例を足さない）。seed() の課題 C-8（人間対応待ち）の開いている保留を、種類が親が直接行うにする。
export function seedParentDirect(): Record<string, MockWorkspace> {
  const ws = seed();
  const m = ws.alpha?.items.find((i) => i.c.id === "C-8");
  if (!m) throw new Error("seed に C-8 が無い");
  for (const h of m.holds) h.kind = HOLD_KIND_PARENT_DIRECT;
  return ws;
}

// 大きなまとまりの偽のデータ（flywheel#470。`?mock=large` のときだけ）。large は課題 100 件がほぼ 1 つにつながる形、
// large-flat は同じ 100 件から線をすべて抜いた形（描画の速さの比べ先）。
export function seedLarge(): Record<string, MockWorkspace> {
  const build = (s: LargeSpec): MockChallenge =>
    mk(s.id, s.title, s.status, {
      priority: s.priority,
      flags: { running: s.running, unresponsive: s.unresponsive },
      operations: s.operation
        ? [op(`O-${s.id.slice(2)}`, s.id, "release", "pending", "本番へ反映")]
        : [],
    });
  const base = {
    cycle: {
      state: "running",
      last_started_at: iso(12),
      last_ended_at: iso(90),
      last_result: "completed",
      last_end_reason: null,
      running: null,
    },
  };
  return {
    large: largeWorkspace("large", true, build, base),
    "large-flat": largeWorkspace("large-flat", false, build, base),
  };
}

// --- ストア本体 ---

export class MockStore {
  workspaces: Record<string, MockWorkspace>;
  constructor(workspaces: Record<string, MockWorkspace> = seed()) {
    this.workspaces = workspaces;
    INGESTED_KEYS.clear();
  }
  private listeners = new Set<(ws: string) => void>();

  subscribe(fn: (ws: string) => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }
  emit(ws: string): void {
    for (const fn of this.listeners) fn(ws);
  }
}
