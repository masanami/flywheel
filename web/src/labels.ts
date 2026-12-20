// core が返す閉集合のコードを表示の文言に写す対応表。状態は UI で導かず、文言だけをここで持つ。

import {
  type ARTIFACT_KIND_CODES,
  type CHALLENGE_PROGRESS_CODES,
  type CONFLICT_FIX_TARGET_CODES,
  type DELEGATE_STATE_CODES,
  type EXPECTED_KIND_CODES,
  HOLD_KIND_CODES,
  type OPERATION_KIND_CODES,
  type OPERATION_STATE_CODES,
  type REQUESTED_KIND_CODES,
  type TASK_LANDING_CODES,
  type TASK_PROGRESS_CODES,
  type VERDICT_CODES,
} from "./api/types.gen.ts";
import type {
  CYCLE_END_REASON_CODES,
  REQUIREMENT_ORIGIN_CODES,
  SUPERVISOR_HAND_CODES,
  SUPERVISOR_REJECT_REASON_CODES,
  SUPERVISOR_RESULT_CODES,
} from "./api/types.gen.ts";

export const CARD_STATES = [
  "unclassified",
  "classified",
  "awaiting_plan_approval",
  "in_progress",
  "verifying",
  "awaiting_completion_approval",
  "done",
  "awaiting_human",
  "withdrawn",
] as const;
export type CardState = (typeof CARD_STATES)[number];

// 保留の種類。値は core の閉集合から生成した HOLD_KIND_CODES（types.gen.ts）の要素で、文字列の直書きで比べない。
export const [HOLD_KIND_HUMAN, HOLD_KIND_PARENT_DIRECT] = HOLD_KIND_CODES;

export const DISCREPANCY_KINDS = [
  "upstream_closed",
  "upstream_missing",
  "out_of_policy",
  "upstream_commented",
  "upstream_updated",
  "upstream_content_changed",
  "merged_unapproved",
  "dependency_cycle",
  "source_child_closed",
  "source_child_missing",
] as const;
export type DiscrepancyKind = (typeof DISCREPANCY_KINDS)[number];

export const STATE_LABELS: Record<CardState, string> = {
  unclassified: "未分類",
  classified: "分類済",
  awaiting_plan_approval: "計画の承認待ち",
  in_progress: "進行中",
  verifying: "検証中",
  awaiting_completion_approval: "完了確認待ち",
  done: "完了",
  awaiting_human: "対応待ち",
  withdrawn: "取り下げ",
};

export const DISCREPANCY_LABELS: Record<DiscrepancyKind, string> = {
  upstream_closed: "取り込み元の Issue が閉じられています",
  upstream_missing: "取り込み元の Issue が見つかりません",
  out_of_policy: "取り込みの方針の範囲外になっています",
  upstream_commented: "取り込み元に新しいコメントがあります",
  upstream_updated: "取り込み元が更新されました",
  upstream_content_changed: "取り込み元の題名・本文が変わりました",
  merged_unapproved: "承認される前に main へマージされました",
  dependency_cycle: "依存が循環しています",
  source_child_closed:
    "タスクに対応する取り込み元の子が上流で閉じられました（タスクは待たせています）",
  source_child_missing:
    "タスクに対応する取り込み元の子が上流で見つかりません（タスクは待たせています）",
};

type TaskProgress = (typeof TASK_PROGRESS_CODES)[number];
type ChallengeProgress = (typeof CHALLENGE_PROGRESS_CODES)[number];
type TaskLanding = (typeof TASK_LANDING_CODES)[number];
type Verdict = (typeof VERDICT_CODES)[number];
type DelegateState = (typeof DELEGATE_STATE_CODES)[number];
type OperationKind = (typeof OPERATION_KIND_CODES)[number];
type RequestedKind = (typeof REQUESTED_KIND_CODES)[number];
type ArtifactKind = (typeof ARTIFACT_KIND_CODES)[number];
type ExpectedKind = (typeof EXPECTED_KIND_CODES)[number];
type ConflictFixTarget = (typeof CONFLICT_FIX_TARGET_CODES)[number];
type OperationState = (typeof OPERATION_STATE_CODES)[number];

// 満たされていない前提に添える語。
export const DEPENDENCY_UNMET_LABEL = "未解消";

// 仕様の文書の本文を読めない訳（本文を返す口の unreadable_reason）の文。
export const SPEC_UNREADABLE_TEXTS = {
  missing: "ファイルがまだありません",
  invalid_path: "場所が正しくないため開けません",
  not_regular_file: "通常のファイルでないため開けません",
  too_large: "2 MiB を超えているため開けません",
  unreadable: "読み取れませんでした",
} as const;

// 下書きづくりの問いに答えた者（答えの by）の語。
export const SPEC_ANSWERER_LABELS = {
  supervisor: "スーパーバイザー",
  owner: "オーナー",
} as const;

// 要求の記録の出どころ（requirement.origin）の語。issue は後ろに元の Issue の URL のリンクを添える。
export const REQUIREMENT_ORIGIN_LABELS: Record<
  (typeof REQUIREMENT_ORIGIN_CODES)[number],
  string
> = {
  issue: "元の Issue:",
  chat: "チャットの欄の会話",
  manual: "手で作った",
};

// 対応の無いコードは生のコードをそのまま出す（欠けても画面は落とさない。対応の網羅はテストが守る）。
export function label<K extends string>(
  table: Record<K, string>,
  code: string,
): string {
  // 継承されたキー（constructor・toString など）は表の値ではないので、自前のキーだけを引く。
  const v = Object.hasOwn(table, code)
    ? (table as Record<string, string>)[code]
    : undefined;
  return v ?? code;
}

// タスクの表示の区分（phase）。区分は core が決め、ここは語だけを持つ。
export const TASK_PHASES = [
  "running",
  "waiting",
  "next",
  "blocked",
  "done",
  "cancelled",
] as const;
export type TaskPhase = (typeof TASK_PHASES)[number];

// running は「着手済み」の進捗で、いま動いているかを表さない（動いているかは activity の区分で別に出す）。
export const PHASE_LABELS: Record<TaskPhase, string> = {
  running: "着手済み",
  waiting: "あなた待ち",
  next: "次に実行",
  blocked: "前提待ち",
  done: "完了",
  cancelled: "取りやめ",
};

// タスクの細かい進み（ツリーのタスクの progress。phase が running のタスクだけ。値は core が決め、ここは語だけを持つ）。
export const TASK_PROGRESS_LABELS: Record<TaskProgress, string> = {
  working: "進行中",
  verifying: "検証待ち",
  verified: "検証済み",
  landing: "統合中",
};

// 課題の細かい進み（ツリーの課題の progress。統合先を使う課題だけ）。
export const CHALLENGE_PROGRESS_LABELS: Record<ChallengeProgress, string> = {
  reflecting: "main マージ中",
  checking: "全体の確認中",
};

// タスクの検証の判定（tasks[].verification.verdict）。
export const VERDICT_LABELS: Record<Verdict, string> = {
  met: "満たした",
  not_met: "満たしていない",
  uncertain: "判断できなかった",
};

// 統合先へ入れる進み（tasks[].landing）。
export const LANDING_LABELS: Record<TaskLanding, string> = {
  verified: "検証済み",
  sent: "統合中",
  landed: "統合済み",
};

// 委譲先の実行の状態（tasks[].delegate.state）。
export const DELEGATE_STATE_LABELS: Record<DelegateState, string> = {
  running: "実行中",
  waiting: "待機中",
  succeeded: "成功",
  failed: "失敗",
  cancelled: "中止",
};

// 委譲先が求めていること（tasks[].delegate.requested_kind）。語だけを出す（括弧の補足は付けない）。
// 対応の無い値は label() が生のコードで出す。
export const REQUESTED_KIND_LABELS: Record<RequestedKind, string> = {
  answer: "回答",
  approve: "承認",
  review: "レビュー",
  observe: "経過の確認",
};

// 成果物の種類（tasks[].artifacts[].kind）。知らない値は artifactKindLabel() が「成果物（値そのまま）」と出す。
export const ARTIFACT_KIND_LABELS: Record<ArtifactKind, string> = {
  pr: "プルリクエスト",
  branch: "ブランチ",
  commit: "コミット",
};

export function artifactKindLabel(kind: string): string {
  return Object.hasOwn(ARTIFACT_KIND_LABELS, kind)
    ? ARTIFACT_KIND_LABELS[kind as ArtifactKind]
    : `成果物（${kind}）`;
}

// 不可逆操作の種類（operations[].kind）と状態（operations[].state）。
export const OPERATION_KIND_LABELS: Record<OperationKind, string> = {
  release: "main マージ",
  delete: "削除",
  external_send: "外部送信",
  other: "その他",
};

export const OPERATION_STATE_LABELS: Record<OperationState, string> = {
  pending: "承認待ち",
  approved: "承認済み",
  rejected: "差し戻し",
  executed: "実行済み",
  closed: "終了",
};

// サイクルの状態（サイクルの API の state）。値は core が決める。複数の画面が使うのでここに置く
export const CYCLE_STATES = ["running", "idle", "stale"] as const;
export type CycleState = (typeof CYCLE_STATES)[number];

// 読み込みの最中に出す文（枠と各画面で同じ）。
export const LOADING_TEXT = "読み込んでいます";

// 枠に数える使った額（tasks[].spent_usd）の見出し（タスクの詳細の「枠」の欄）。
export const TASK_SPENT_LABEL = "使った額";

// 書き込みの口が 403・forbidden_origin で拒否されたときの案内（計画の承認と「サイクルを回す」で同じ文）。
export const RELOAD_TEXT =
  "操作を受け付けられませんでした。ページを再読み込みしてからやり直してください（自動では再送しません）。";

// 「その他」の画面・「すべて」の区分に出す、状態だけの語（上の帯の語から「サイクル: 」を除いたもの）。
export const CYCLE_STATE_SHORT_LABELS: Record<CycleState, string> = {
  running: "実行中",
  idle: "走っていない",
  stale: "止まっているかもしれない",
};

export function cycleStateText(state: string): string {
  return (CYCLE_STATES as readonly string[]).includes(state)
    ? CYCLE_STATE_SHORT_LABELS[state as CycleState]
    : state;
}

// 終わった理由（サイクルの API の last_end_reason。core の閉集合）。知らない値は値のまま出す。
export const CYCLE_END_REASON_LABELS: Record<
  (typeof CYCLE_END_REASON_CODES)[number],
  string
> = {
  settled: "進められるものが無くなった",
  budget: "費用の上限に達した",
  stopped: "止めた",
  rate_limited: "利用上限に達した",
  stalled: "進まなくなった",
  error: "エラーで終わった",
  interrupted: "中断された",
};
// 終わった理由が費用の上限のときの、続け方の案内。
export const CYCLE_BUDGET_GUIDE_TEXT =
  "「サイクルを回す」を押すと、続きから進みます。費用の上限は、宣言で変えます。";

// スーパーバイザーの手の種類（supervisor_actions[].hand）。null は判断できなかったとき。
export const SUPERVISOR_HAND_LABELS: Record<
  (typeof SUPERVISOR_HAND_CODES)[number],
  string
> = {
  reverify: "検証し直す",
  send_back: "差し戻す",
  retry: "もう一度実行する",
  split_followup: "フォローアップの課題へ回す",
  replan: "計画を作り直す",
  defer: "見送る",
  escalate: "あなたへ上げる",
  answer: "子の問いに答える",
  proceed: "いまの下書きで計画へ進む",
  approve_plan: "計画を承認する",
};
export const SUPERVISOR_NO_HAND_TEXT = "手を決められなかった";
export const SUPERVISOR_RESULT_LABELS: Record<
  (typeof SUPERVISOR_RESULT_CODES)[number],
  string
> = {
  executed: "成った",
  failed: "失敗した",
  rejected: "断られた",
  pending: "関門を解く途中",
};
export const SUPERVISOR_REJECT_REASON_LABELS: Record<
  (typeof SUPERVISOR_REJECT_REASON_CODES)[number],
  string
> = {
  state_changed: "状態が変わっていた",
  owner_answered: "あなたが先に回答していた",
};
// 取り込み元の状態（上流の状態）。対応の無い値は生のコードをそのまま出す。
export const UPSTREAM_STATE_LABELS: Record<string, string> = {
  open: "開いている",
  closed: "閉じている",
};

// 種類が親が直接行うの保留が開いているときの表示（オーナーが答える問いではない）。
export const PARENT_DIRECT_HOLD_NOTE =
  "親のエージェントが直接行う保留（オーナーが答える問いではありません）。作業が済んだら、エージェントが成果物を記録し、完了の確認に進みます。";

// 後から足したタスクの出どころ（added.origin）。知らない値は値のまま出す。いま足すのは expand だけ。followup は過去の記録の読み取りのため残す。
export const TASK_ADDED_ORIGIN_LABELS: Record<string, string> = {
  expand: "タスクの完了の検証から足した",
  followup: "フォローアップをタスクに上げた",
};
export const TASK_ADDED_MARK = "後から足したタスク";
export const TASK_ADDED_TREE_MARK = "後から足した";
export const WHO_SUPERVISOR = "スーパーバイザー";

// 実行の記録の「何の実行か」。判断点は役割の言葉で呼び、番号は括弧で添える。知らない値は値のまま出す。
export const JUDGMENT_LABELS: Record<string, string> = {
  J1: "分類する判断点（J1）",
  J2: "計画を作る判断点（J2）",
  J3: "委譲の指示文を書く判断点（J3）",
  J4: "問いを振り分ける判断点（J4）",
  J5: "完了を検証する判断点（J5）",
  J6: "学びを書く判断点（J6）",
  J8: "改修を提案する判断点（J8）",
  J10: "区切りを分ける判断点（J10）",
  SV: "スーパーバイザーの判断点（SV）",
};
export const RUN_KIND_LABELS: Record<string, string> = {
  judgment: "判断点",
  delegate: "委譲",
  contract: "委譲",
  predict: "コンフリクトの予測",
};
export const RUN_RESULT_LABELS: Record<string, string> = {
  succeeded: "成功",
  errored: "失敗",
  launch_failed: "起動に失敗",
  timed_out: "時間切れ",
  malformed: "出力が読めなかった",
  invalid_output: "出力が不正だった",
  budget_exhausted: "予算を使い切った",
  interrupted: "中断",
};
export const RUN_RUNNING_LABEL = "実行中";
// 通したコンフリクトの解消の宛先。`integration`＝統合先、`release`＝マージ先（仕組みの名前は反映先）。
export const CONFLICT_FIX_TARGET_LABELS: Record<ConflictFixTarget, string> = {
  integration: "統合先",
  release: "マージ先",
};
// 予想の例の種別（stages の expected[].kind）。完了の確かめの対の見出しに出す。
export const EXPECTED_KIND_LABELS: Record<ExpectedKind, string> = {
  ui: "画面",
  cli: "コマンド",
  behavior: "振る舞い",
};
export const CONFLICT_FIX_HEADING = "通したコンフリクトの解消";
export const CONFLICT_FIX_PENDING_TEXT =
  "コンフリクトの解消の確かめを待っています。";
// 実行の記録に費用の値が無い（null）とき。0 とは違う。
export const NO_COST_LABEL = "費用の記録なし";
// 額の後ろに添える、額の出どころ（#1732。金額の書き方は usd.ts の formatUsd）。
export const COST_NOTE_LABELS = {
  estimated: "（概算）",
  unknown: "（実費未確定）",
} as const;

// 記録の「誰が」
export const WHO_ME_RELAYED = "あなた（対話）";
export const WHO_ME_UI = "あなた（画面）";
// 保留への回答を画面のボタンで受けた（経路 ui）ときの「誰が」。
export const WHO_ME_UI_BUTTON = "あなた（画面のボタン）";
// 保留に答えた人の記録（答えた経路）が無いときの代わりの文言（記録が無いことを知らせる側が出す）。
export const WHO_ANSWER_UNRECORDED = "答えた人は記録なし";
export const WHO_ME_TTY = "あなた（ターミナル）";

// Linux の CI のステップ（linux-ci）の結果の札。表に無い値は、結果の値をそのまま出す。
export const LINUX_CI_OUTCOME_LABELS: Record<string, string> = {
  not_needed: "Linux の確認は不要",
  passed: "Linux の CI は成功",
  failed: "Linux の CI は失敗",
  failed_no_log: "Linux の CI は失敗（ログなし）",
  unverified: "Linux 未確認",
  skipped_no_ci: "Linux 未確認（起動できる CI なし）",
  disabled: "Linux の CI は無効（宣言）",
};

// 完了確認の画面の題名と、あなた待ちの種類の語（用語集の「完了確認」）。
export const COMPLETION_CHECK_LABEL = "完了確認";

// ボタンの語（用語集の「画面の状態の語」の「ステップの名前とボタンの語」）。
export const BUTTON_LABELS = {
  completion: {
    approve: "承認",
    approveHold: "完了だけ承認",
    reject: "差し戻す",
  },
  plan: { approve: "承認", reject: "却下" },
  edit: {
    edit: "編集",
    save: "保存",
    cancel: "キャンセル",
    withdraw: "取り下げ",
  },
} as const;

// card.progress の区分の語（仕事の状態の画面・課題の詳細で共用）。並びは仕事の状態の画面の区分の順。
export const PROGRESS_CATEGORY_LABELS = {
  in_progress: "進行中",
  stopped: "停止",
  awaiting_human: "あなた待ち",
  queued: "順番待ち",
  unknown: "不明",
} as const;
export type ProgressCategoryKey = keyof typeof PROGRESS_CATEGORY_LABELS;
export const PROGRESS_CATEGORIES = Object.keys(
  PROGRESS_CATEGORY_LABELS,
) as ProgressCategoryKey[];

// 区分の値を表の区分にする。表に無い値（欠落・知らない区分）は不明。
export function progressCategoryOf(
  category: string | null | undefined,
): ProgressCategoryKey {
  return category != null && Object.hasOwn(PROGRESS_CATEGORY_LABELS, category)
    ? (category as ProgressCategoryKey)
    : "unknown";
}

export function progressCategoryLabel(category: string): string {
  return PROGRESS_CATEGORY_LABELS[progressCategoryOf(category)];
}

// 停止の理由（stop_reason）と順番待ちの理由（queued_reason）の語。語は「使用量の上限」の側にそろえる（オーナーの決定 2026-12-08・#1733）。
export const PROGRESS_REASON_LABELS: Record<string, string> = {
  rate_limited: "使用量の上限",
  budget: "予算の上限",
  unmet_dependencies: "前提の課題の完了待ち",
  slots_full: "同時に走らせる枠の空き待ち",
};

// 委譲先（flow の形）のステップの名前。識別子 → 日本語名。表に無い識別子は、画面が識別子だけを出す。
export const STEP_LABELS: Record<string, string> = {
  resolve: "入力の確かめ",
  integration: "統合ブランチの用意",
  analyze: "分析",
  workspace: "作業ツリーの用意",
  implement: "実装",
  fix: "修正",
  commit: "コミット",
  sync: "取り込み",
  "sync-resolve": "コンフリクトの解消",
  e2e: "E2E テスト",
  quality: "品質検査",
  open: "PR を開く",
  retire: "統合ブランチの片付け",
  publish: "PR作成",
  ci: "CI",
  "ci-decide": "CI を待つかの判定",
  "ci-head": "Linux の CI に渡す先頭の取得",
  respond: "指摘対応",
  land: "PR のマージ",
  "land-sync": "PR のマージ前の取り込み",
  "land-sync-resolve": "PR のマージ前のコンフリクトの解消",
  "land-push": "取り込みの push",
  "land-ci": "取り込みの後の CI の起動",
  "head-check": "品質の根拠の確かめ",
  "linux-ci": "Linux の CI 待ち",
  "linux-ci-failed": "Linux の CI が落ちた待ち",
  "ci-route": "Linux の CI を通るかの振り分け",
  "merge-only": "取り込みだけかの判定",
  "merge-review": "マージ前の確かめ",
  merge: "マージ",
  "merge-sync": "PR のマージ前の取り込み",
  "merge-sync-resolve": "PR のマージ前のコンフリクトの解消",
  "merge-push": "取り込みの push",
  cleanup: "片付け",
  adopt: "成果物の受け取り",
  describe: "PR の説明",
  push: "push",
  branch: "作業ブランチ名の決定",
  "self-review": "セルフレビュー",
  "verify-review": "レビュー指摘の懐疑確認",
  "peer-review": "別系統レビュー",
  "self-review-fix": "セルフレビューの修正",
  review: "レビュー",
  "review-human": "人の判断待ち",
  "review-continue": "続ける待ち",
  "ci-pending": "CI",
  "quality-failed": "品質ゲートの失敗の判断待ち",
  "quality-stalled": "品質ゲートの回し直しの判断待ち",
  "implement-stalled": "実装の時間切れの判断待ち",
  "self-review-fix-stalled": "セルフレビューの修正の時間切れの判断待ち",
  "respond-stalled": "指摘対応の時間切れの判断待ち",
  "human-merge": "main マージ待ち",
  // フローの図（#1694）に出る、振り分けと待つステップ
  "integration-route": "統合先の振り分け",
  "e2e-route": "E2E の振り分け",
  "merge-route": "マージ先の振り分け",
  "design-deviation": "設計の判断待ち",
};

// タスクのフローの図の段（flow/stages.ts の FLOW_STAGES。#1458 の決定 9）。
export const FLOW_STAGE_LABELS: Record<string, string> = {
  prepare: "準備",
  implement: "実装",
  check: "検査",
  pr: "PR",
  review: "レビュー",
  merge: "マージ",
};

export function stageLabel(id: string): string {
  return label(FLOW_STAGE_LABELS, id);
}

export function stepLabel(id: string): string {
  return label(STEP_LABELS, id);
}

// いまのステップの書き方（仕事の状態の画面・課題の詳細で共用）。試行は 2 回目から添える。
export function stepText(step: { id: string; attempt: number }): string {
  const name = stepLabel(step.id);
  return step.attempt > 1 ? `${name}（${step.attempt} 回目）` : name;
}

// 同じ課題でほかに動いているタスクの数の書き方（用語集の「進行中」）。
export function otherRunningTasksText(count: number): string {
  return `ほかに ${count} タスクが進行中`;
}

// 委譲先の実行が動いたフローの定義の出どころ（tasks[].delegate.definition.source）。表に無い値は、値だけを出す。
// 画面には「ワークスペース」の語を出さない（用語集）ので、ワークスペースに置いた定義は「置いた定義」と書く。
export const FLOW_DEFINITION_SOURCE_LABELS: Record<string, string> = {
  workspace: "置いた定義",
  builtin: "システム",
};

// フローの名前の表示。表に無い名前は、名前だけを出す。名前を変える前の名前（flywheel#1867）は、過去のタスクの表示のために残す。
export const FLOW_LABELS: Record<string, string> = {
  impl: "標準の実装（impl）",
  "impl-codex": "標準の実装・Codex 主体（impl-codex）",
  "impl-heavy": "重い実装（impl-heavy）",
  "impl-heavy-codex": "重い実装・Codex 主体（impl-heavy-codex）",
  "impl-minimal": "最小の実装（impl-minimal）",
  "merge-to-default": "統合ブランチを既定ブランチへ入れる（merge-to-default）",
  ticket: "標準の実装（ticket）",
  "ticket-codex": "標準の実装（ticket-codex）",
  "ticket-codex-claude-review":
    "標準の実装・Claude 別系統レビュー（ticket-codex-claude-review）",
  "ticket-light": "簡略な実装（ticket-light）",
  reflect: "統合ブランチを上げる（reflect）",
};

// 計画の承認の要約（あなた待ち）の 1 行の文で、フローを「標準」「重い」に数える名前（FLOW_LABELS の表と食い違わない）。
// 表に無い名前（最小の実装など）は、どちらでもない。
export const STANDARD_FLOW_NAMES: readonly string[] = [
  "impl",
  "impl-codex",
  "ticket",
  "ticket-codex",
];
export const HEAVY_FLOW_NAMES: readonly string[] = [
  "impl-heavy",
  "impl-heavy-codex",
];

// 計画の承認で答えが要る問いがあるときのボタンの言葉と、おすすめと違う答えの案内。
export const PLAN_APPROVE_RECOMMENDED_LABEL = "おすすめのまま承認";
export const PLAN_ANSWER_IN_CHAT_LABEL = "対話の欄で答える";
export const PLAN_ANSWER_REPLAN_NOTE =
  "おすすめと違う答えにすると、計画を作り直してから、もう一度承認をお願いします。";
export const NO_OPEN_QUESTIONS_TEXT = "答えが要る問いはありません。";
export const OPEN_QUESTIONS_HEADING = "決めてほしいこと";

// 計画の承認の行の「依頼どおりか、違う点があるか」の囲み（仕様 1.7）。
export const REQUEST_AS_ASKED_TEXT = "依頼どおりの計画です";
export const REQUEST_UNCHECKED_TEXT =
  "依頼との違いは確かめられていません。詳細ページを見てください。";
export const requestDifferencesHeading = (n: number): string =>
  `依頼と違う点が ${n} 件あります`;
// 違う点の札（core の閉集合のコード → 言葉）。
export const REQUEST_DIFFERENCE_KIND_LABELS: Record<string, string> = {
  missing: "入らない",
  added: "増えた",
  ai_decided: "AI が決めた",
  hard_to_undo: "戻しにくい",
};

// タスクにフローを出す行の見出しと、理由の見出し・行頭。
export const TASK_FLOW_LABEL = "フロー";
export const TASK_FLOW_REASON_HEADING = "フローを選んだ理由";
export const PLAN_TASK_FLOW_REASON_LABEL = "理由";
export const PLAN_TASK_FLOWS_HEADING = "タスクのフロー";

export const STEP_STATE_LABELS: Record<string, string> = {
  running: "実行中…",
  interrupted: "中断",
  cancelled: "取り消し",
};

// 対話の欄の送信の案内。OS によらず同じ文を出す（キーの判定は OS ごと。#1759）。
export const SEND_HINT = "⌘+Enter で送信・Windows と Linux は Ctrl+Enter";
// 対話の欄の 1 行に出す「ctx N%」の説明（#1759）。
export const CONTEXT_USED_TITLE = "会話のコンテキストを使った割合";
// 上の帯の「あなた待ち」の件数の丸に添える説明（#1759）。
export const WAITING_COUNT_TITLE = "あなたの判断を待っているもの";
// 上の帯の「任せた判断」の件数の説明（急ぎではない・あなた待ちとは別）。
export const DECISIONS_COUNT_TITLE =
  "代わりに決めたことのうち、確かめていない見てほしいもの（急ぎではありません）";

// 開閉・閉じるのボタンと、値が決まっていないときの語（複数の画面が使う）。
export const OPEN_LABEL = "開く";
export const CLOSE_LABEL = "閉じる";
export const BUDGET_UNSET_TEXT = "未設定";
// 提案の行で、計画の承認を呼ぶ語。
export const PROPOSAL_ACTION = "採用";

// 一覧の行に添える札（#1777）。承認したときの影響と、取り込み元の Issue の番号。
export const IMPACT_MAIN_MERGE_LABEL = "main マージ";
export const IMPACT_MAIN_MERGE_TITLE = "承認すると main へマージする";
