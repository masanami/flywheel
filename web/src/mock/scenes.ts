// 計画の承認まわりの画面の試験が使う場面の偽のデータ（flywheel の「計画の承認で、あなた待ちを要約にする」S1〜S2 が共有する）。
// 課題の番号は、ここで 1 回だけ取る（後の作業は番号を新しく取らず、この一覧を使う）。
//
//   C-3   問いあり（未回答・回答済み・決定済みの論点が混ざる。example のある選択肢と空の選択肢）。既存の課題を使い回す
//   C-4   下書きで AI が答えた問い・オーナーが答えた問い（kind: answer）・オーナーの添え書き（kind: note）。既存の課題を使い回す
//   C-35  問いなし・並行するまとまり（1 →（2 3）→ 4）と重い実装・本文あり・上限 122.5 USD
//   C-36  タスク 1 つ・本文なし（問いなし）
//   C-37  作り直し中（承認済みの版 1 と承認待ちの版 2。版 2 に本文あり）
//   C-38  提案（承認の本文あり。本文なしの提案は C-112）
//   C-39  前提の課題あり（終わったものと終わっていないもの。tree.ts の dependencies）
//   C-40  長い題名・タスク 10 件・長い問い（問いあり）
//
// 課題のページの plans[]（brief・tasks・topics）と、承認の要約の plan（RICH_PLANS）は、同じ場面の定義から作り、食い違わせない。
import type {
  ApprovalPlan,
  ApprovalPlanTask,
  PlanDetail,
  PlanDetailTask,
  PlanTopic,
} from "../api/types.gen.ts";

export interface SceneTask {
  key: string;
  title: string;
  dependsOn: string[];
  flow: string | null;
  reason: string | null;
  impl?: number;
  review?: number;
}

const FLOW_REASON: Record<string, string> = {
  impl: "戻せないものに触らないので、標準の実装で足りる。",
  "impl-heavy": "本番のデータを書き換えるので、重い実装で確かめる。",
  "impl-minimal": "文言だけの変更なので、最小の実装で足りる。",
};

const t = (
  key: string,
  title: string,
  dependsOn: string[] = [],
  flow: string | null = "impl",
): SceneTask => ({
  key,
  title,
  dependsOn,
  flow,
  reason: flow ? (FLOW_REASON[flow] ?? "理由を書いた。") : null,
  impl: flow ? 8 : undefined,
  review: flow ? 4 : undefined,
});

export function approvalTasks(tasks: SceneTask[]): ApprovalPlanTask[] {
  return tasks.map((x) => ({
    budget_impl_usd: x.impl ?? null,
    budget_review_usd: x.review ?? null,
    depends_on: x.dependsOn,
    flow_reason: x.reason,
    key: x.key,
    phase: x.dependsOn.length === 0 ? "next" : "blocked",
    planned_flow: x.flow,
    source: null,
    title: x.title,
  }));
}

// 詳細の plans[].tasks。承認の前の版は id が key と同じ、承認の後の版は id がタスクの ID（"T-<n>"）で前提も ID。
export function detailTasks(
  tasks: SceneTask[],
  ids?: Record<string, string>,
  status?: Record<string, string>,
): PlanDetailTask[] {
  const idOf = (k: string) => ids?.[k] ?? k;
  return tasks.map((x) => ({
    budget_impl_usd: x.impl ?? null,
    budget_review_usd: x.review ?? null,
    depends_on: x.dependsOn.map(idOf),
    flow_reason: x.reason,
    id: idOf(x.key),
    key: x.key,
    planned_flow: x.flow,
    status: ids ? (status?.[x.key] ?? "pending") : null,
    title: x.title,
  }));
}

// 承認の要約のタスク（承認の前）から、詳細の plans[].tasks を作る（id は key と同じ）。
export function detailTasksOfApproval(
  tasks: ApprovalPlanTask[],
): PlanDetailTask[] {
  return tasks.map((x) => ({
    budget_impl_usd: x.budget_impl_usd,
    budget_review_usd: x.budget_review_usd,
    depends_on: x.depends_on,
    flow_reason: x.flow_reason,
    id: x.key,
    key: x.key,
    planned_flow: x.planned_flow,
    status: null,
    title: x.title,
  }));
}

const q = (
  number: number,
  question: string,
  options: { label: string; example: string | null }[],
  recommended: number,
  answered: number | null = null,
) => ({
  number,
  question,
  options,
  recommended,
  answer:
    answered === null
      ? null
      : {
          choice: answered,
          label: options[answered - 1]?.label ?? null,
          recommended: answered === recommended,
          text: null,
        },
});

export const PARALLEL_TASKS: SceneTask[] = [
  t("a", "検索の索引の形を決める"),
  t("b", "索引を作るバッチを書く", ["a"]),
  t("c", "古い索引を移す", ["a"], "impl-heavy"),
  t("d", "画面の検索に新しい索引を使う", ["c"]),
];
// 前提の通り道が複数ある（3 は 1 と 2 を直接待つ。1 は 2 をたどっても分かる）。
export const INDIRECT_TASKS: SceneTask[] = [
  t("a", "表を足す"),
  t("b", "書き込みを新しい表へ向ける", ["a"]),
  t("c", "読み込みを新しい表へ向ける", ["a", "b"]),
];
export const SINGLE_TASK: SceneTask[] = [
  t("a", "設定画面の文言を直す", [], "impl-minimal"),
];
export const REWORK_V1_TASKS: SceneTask[] = [
  t("a", "丸めの計算を直す"),
  t("b", "突合のコマンドを足す", ["a"]),
];
export const REWORK_V2_TASKS: SceneTask[] = [
  t("a", "丸めの計算を直す"),
  t("b", "突合のコマンドを足す", ["a"]),
  t("c", "請求書と全件を突き合わせる", ["b"], "impl-heavy"),
];
export const PROPOSAL_TASKS: SceneTask[] = [
  t("a", "手順書を 1 本にまとめる", [], "impl"),
  t("b", "手作業の箇所を表にする", ["a"], null),
];
export const LONG_TITLE =
  "古い管理画面の請求・返金・督促・分割払いの 4 つの画面を、新しい共通の部品と同じ見た目にそろえ、あわせて入力の検証と画面の読み上げも直す";
export const TEN_TASKS: SceneTask[] = [
  t("a", "現状の画面を洗い出す"),
  t("b", "共通の部品の形を決める", ["a"]),
  t("c", "請求の画面を移す", ["b"]),
  t("d", "返金の画面を移す", ["b"]),
  t("e", "督促の画面を移す", ["b"]),
  t("f", "分割払いの画面を移す", ["b"], "impl-heavy"),
  t("g", "入力の検証をそろえる", ["c", "d"]),
  t("h", "読み上げの名前を直す", ["e", "f"]),
  t("i", "古い部品を消す", ["g", "h"]),
  t("j", "通しで確かめる", ["i"], "impl-heavy"),
];

type Rich = Omit<ApprovalPlan, "version">;

const NO_BINDING = {
  has_source_binding: false,
  request_differences: null,
  request_summary: null,
  source_issue_scope: null,
};

const rich = (p: Partial<Rich> & Pick<Rich, "body" | "tasks">): Rich => ({
  brief: null,
  budget_limit_reason: null,
  budget_limit_usd: null,
  budget_usd: null,
  summary: null,
  topics: [],
  uses_integration: null,
  ...NO_BINDING,
  ...p,
});

export const SCENE_TOPICS_LONG: PlanTopic[] = [
  {
    title: "古い部品を消す時期",
    decision: "4 つの画面を移し終えてから、まとめて消す。",
    questions: [
      q(
        1,
        "古い部品を消すのは、4 つの画面を移した後でよいですか。それとも、1 画面ずつ移すたびに、その画面だけ消しますか。移す途中の画面が、新しい部品と古い部品を両方読み込む期間をどこまで許すかも合わせて決めてください。",
        [
          {
            label: "4 つの画面を移した後で、まとめて消す",
            example:
              "移し終えるまで両方の部品が残るが、消す作業は 1 回で済み、途中で戻せる。",
          },
          {
            label: "1 画面ずつ、移すたびに消す",
            example: null,
          },
        ],
        1,
      ),
    ],
  },
];

export const SCENE_PLANS: Record<string, Rich> = {
  "alpha/C-35": rich({
    request_summary:
      "検索の索引を作り直し、画面の検索が新しい索引を使うようにする。古い索引は移してから退ける。",
    request_differences: [
      { kind: "missing", text: "古い索引を使う外部連携の書き換えは入らない" },
      {
        kind: "added",
        text: "索引を移す間だけ使う、一時の突き合わせの作業が増えた",
      },
      {
        kind: "ai_decided",
        text: "日本語の分かち書きに、既存の辞書を使うことにした",
      },
      { kind: "hard_to_undo", text: "古い索引の表を、移し終えた後に削除する" },
    ],
    body: "1. 索引の形を決める\n2. 索引を作るバッチを書く\n3. 古い索引を移す\n4. 画面の検索に新しい索引を使う",
    brief: {
      what: "検索の索引を新しい形に作り直し、画面の検索がそれを使うようにします。古い索引は移してから退けます。",
      why: "古い索引では、日本語の検索が遅く、結果が抜ける問い合わせが続いているためです。",
    },
    budget_limit_usd: 122.5,
    budget_usd: 96,
    budget_limit_reason: "移す作業が長引いたときの余裕を足した。",
    summary: "検索の索引を作り直して、画面が新しい索引を使うようにする。",
    tasks: approvalTasks(PARALLEL_TASKS),
    topics: [
      {
        title: "索引の持ち方",
        decision: "既存の表へ列を足す。",
        questions: [],
      },
    ],
    uses_integration: true,
  }),
  "alpha/C-36": rich({
    request_summary: "設定画面の文言を直す。",
    request_differences: [],
    body: "設定画面の文言を直す。",
    budget_limit_usd: 12,
    budget_usd: 12,
    tasks: approvalTasks(SINGLE_TASK),
    uses_integration: false,
  }),
  "alpha/C-37": rich({
    request_summary:
      "丸めの計算を直し、直したことを請求書との全件の突き合わせで確かめる。回答どおり、小数第 2 位で丸める。",
    request_differences: [
      {
        kind: "added",
        text: "突き合わせの結果を残すファイルの置き場を決める作業が増えた",
      },
    ],
    body: "丸めの計算を直し、突合のコマンドを足し、請求書と全件を突き合わせる。",
    brief: {
      what: "前の計画に、請求書との全件の突き合わせを足します。丸めの計算と突合のコマンドは前のとおりです。",
      why: "前の計画では、直したことを請求書で確かめる手順が無かったためです。",
    },
    budget_limit_usd: 60,
    budget_usd: 48,
    tasks: approvalTasks(REWORK_V2_TASKS),
    uses_integration: true,
  }),
  "alpha/C-38": rich({
    request_summary: "デプロイの手順書を 1 本にまとめる。",
    request_differences: [
      { kind: "added", text: "手作業の箇所を表にする作業が増えた" },
    ],
    body: "手順書を 1 本にまとめ、手作業の箇所を表にする。",
    brief: {
      what: "手作業の残るデプロイの手順を、手順書 1 本にまとめます。手作業の箇所は表にします。",
      why: "手順が 3 か所に分かれていて、直すたびに食い違いが出ているためです。",
    },
    budget_limit_usd: 20,
    budget_usd: 20,
    tasks: approvalTasks(PROPOSAL_TASKS),
    uses_integration: true,
  }),
  "alpha/C-39": rich({
    body: "表を足し、書き込みと読み込みを新しい表へ向ける。",
    budget_limit_usd: 24,
    budget_usd: 24,
    tasks: approvalTasks(INDIRECT_TASKS),
    uses_integration: true,
  }),
  "alpha/C-40": rich({
    // 完了条件の境界の長さ: 要約は 200 字、違う点の文は 120 字を 20 件（切れ目の無い語を含む）。
    request_summary:
      `請求・返金・督促・分割払いの 4 つの画面を新しい共通の部品へ移し、入力の検証と読み上げもそろえる。**記号**や <b>タグ</b> も文字のまま出る。${"あ".repeat(200)}`.slice(
        0,
        200,
      ),
    request_differences: [
      "missing",
      "added",
      "ai_decided",
      "hard_to_undo",
    ].flatMap((kind, k) =>
      [0, 1, 2, 3, 4].map((n) => ({
        kind,
        text: `${k * 5 + n + 1} 件目の違う点。長い文でも折り返して読める。${"い".repeat(30)} ${"x".repeat(120)}`.slice(
          0,
          120,
        ),
      })),
    ),
    body: "4 つの画面を共通の部品へ移し、入力の検証と読み上げを直す。",
    brief: {
      what: "請求・返金・督促・分割払いの 4 つの画面を、新しい共通の部品へ移します。あわせて、入力の検証と画面の読み上げも直します。",
      why: "画面ごとに見た目と検証が違い、直す場所が増え続けているためです。",
    },
    budget_limit_usd: 150,
    budget_usd: 120,
    budget_limit_reason: "画面の移し替えが長引いたときの余裕を足した。",
    tasks: approvalTasks(TEN_TASKS),
    topics: SCENE_TOPICS_LONG,
    uses_integration: true,
  }),
};

// 課題のページの plans[] の 1 版。承認の要約と同じ場面の値（本文・論点）に、版のタスクを足して作る。
export function scenePlan(
  key: string,
  version: number,
  body: string,
  createdAt: string,
  tasks: PlanDetailTask[],
  opts: { brief?: PlanDetail["brief"]; topics?: PlanTopic[] } = {},
): PlanDetail {
  const r = SCENE_PLANS[key];
  return {
    body,
    brief: opts.brief === undefined ? (r?.brief ?? null) : opts.brief,
    created_at: createdAt,
    spec: null,
    tasks,
    topics: opts.topics ?? r?.topics ?? [],
    version,
  };
}
