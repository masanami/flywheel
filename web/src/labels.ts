// core が返す閉集合のコードを表示の文言に写す対応表。状態は UI で導かず、文言だけをここで持つ。

import {
  type ARTIFACT_KIND_CODES,
  type CHALLENGE_PROGRESS_CODES,
  type CONFLICT_FIX_TARGET_CODES,
  type DELEGATE_STATE_CODES,
  EXECUTION_RESULT_CODES,
  EXECUTION_RESULT_WORDS,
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
  CYCLE_TRIGGER_CODES,
  CycleWorkStages,
  REQUIREMENT_ORIGIN_CODES,
  SUPERVISOR_HAND_CODES,
  SUPERVISOR_REJECT_REASON_CODES,
  SUPERVISOR_RESULT_CODES,
  WATCH_STATE_CODES,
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

export const CARD_MODIFIERS = [
  "running",
  "unresponsive",
  "waiting_ci",
  "budget_exhausted",
  "discrepancy",
] as const;
export type CardModifier = (typeof CARD_MODIFIERS)[number];

export const CARD_ACTIONS = [
  "approve_plan",
  "approve_completion",
  "answer_question",
  "triage",
  "increase_budget",
  "approve_operation",
  "review_discrepancy",
  "clear_slot",
] as const;
export type CardAction = (typeof CARD_ACTIONS)[number];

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

export const MODIFIER_LABELS: Record<CardModifier, string> = {
  running: "実行中",
  unresponsive: "更新なし（実行中だが一定時間更新がない）",
  waiting_ci: "自動の確認待ち",
  budget_exhausted: "予算を使い切った",
  discrepancy: "取り込み元の確認",
};

export const ACTION_LABELS: Record<CardAction, string> = {
  approve_plan: "計画を承認する",
  approve_completion: "完了を確認する",
  answer_question: "問いに答える",
  triage: "どう進めるか判断する（トリアージ）",
  increase_budget: "予算を追加する",
  approve_operation: "不可逆操作を承認する",
  review_discrepancy: "取り込み元の記録を確認する",
  clear_slot: "スロットを片づける",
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
type ExecutionResultCode = (typeof EXECUTION_RESULT_CODES)[number];

// 反映の試行の結果（Operation.last_execution_result。core の閉集合 EXECUTION_RESULT_CODES）の語。
// 語の正本は Go の表（internal/view の ExecutionResultLabel）で、生成物の EXECUTION_RESULT_WORDS を読む
// （添字は EXECUTION_RESULT_CODES と同じ）。ここに語を直書きしない。
export const EXECUTION_RESULT_LABELS = Object.fromEntries(
  EXECUTION_RESULT_CODES.map((code, i) => [code, EXECUTION_RESULT_WORDS[i]]),
) as Record<ExecutionResultCode, string>;

// カードの面に出す区分の印（M4H23）。API の値から UI が導く（marks.ts は S2c の仕上げで外した。値の表だけ残してある）。
export const MARK_KINDS = [
  "needs_human",
  "external",
  "actionable",
  "running",
  "unresponsive",
  "approved_operation",
] as const;
export type MarkKind = (typeof MARK_KINDS)[number];

export const MARK_LABELS: Record<MarkKind, string> = {
  needs_human: "人間の操作待ち",
  external: "外部待ち",
  actionable: "システムが次に進める",
  running: "実行中",
  unresponsive: "更新なし",
  approved_operation: "承認済みの操作が未実行",
};

// 前提の課題の充足の表示。値は API の satisfied をそのまま写す（画面では導かない）。
export const DEPENDENCY_SATISFIED_LABEL = "満たされている";
// 満たされていない前提に添える語（課題の画面・課題の詳細で同じ語）。
export const DEPENDENCY_UNMET_LABEL = "未解消";

export const NO_ACTION_LABEL = "なし（エージェントが進める）";
export const NO_PRIORITY_LABEL = "優先度なし";
// 優先度（P0〜P4）の語。知らない値は値のまま出す（priorityLabel）。
export const PRIORITY_LABELS: Record<string, string> = {
  P0: "P0（最優先）",
  P1: "P1（高）",
  P2: "P2（通常）",
  P3: "P3（放置しても壊れない改善）",
  P4: "P4（アイデア・自動では進めない）",
};
export function priorityLabel(priority: string | null): string {
  if (priority === null) return NO_PRIORITY_LABEL;
  // 継承プロパティ名（toString 等）を語と取り違えないよう、自身のキーだけを引く。
  const word = Object.hasOwn(PRIORITY_LABELS, priority)
    ? PRIORITY_LABELS[priority]
    : undefined;
  return word ?? priority;
}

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
  done: "済み",
  cancelled: "取りやめ",
};

// タスクの細かい進み（ツリーのタスクの progress。phase が running のタスクだけ。値は core が決め、ここは語だけを持つ）。
export const TASK_PROGRESS_LABELS: Record<TaskProgress, string> = {
  working: "作業中",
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
// （点つきの表示の語 CYCLE_STATE_LABELS だけは screens/more/words.ts）。
export const CYCLE_STATES = ["running", "idle", "stale"] as const;
export type CycleState = (typeof CYCLE_STATES)[number];

// 読み込みの最中に出す文（枠と各画面で同じ）。
export const LOADING_TEXT = "読み込んでいます";

// 完了承認画面の反映の操作で、PR の head（head_sha）が null のとき。
export const RELEASE_HEAD_MISSING_TEXT = "取得できませんでした";
// 完了承認画面の反映の操作で、この完了確認と同時に承認されるか（approved_with_completion）の表示。
// 承認されないときは、後ろに理由（excluded_note）を続ける。
export const RELEASE_APPROVED_WITH_COMPLETION_TEXT = "同時に承認されます";
// 検証の後に既定ブランチの取り込みだけが入り、CI が通っている head を同時に承認するときの注記（merge_in）。
export const RELEASE_MERGE_IN_TEXT =
  "検証の後に既定ブランチの取り込みだけが入った head です（CI は通っています。検証の head → 今の head）: ";
export const RELEASE_NOT_APPROVED_TEXT =
  "同時には承認されません（未承認のまま残ります）: ";
// 枠に数える使った額（tasks[].spent_usd）の見出し（タスクの詳細の「枠」の欄・完了承認画面のタスクの一覧）。
export const TASK_SPENT_LABEL = "使った額";

// 書き込みの口が 403・forbidden_origin で拒否されたときの案内（計画の承認と「サイクルを回す」で同じ文）。
export const RELOAD_TEXT =
  "操作を受け付けられませんでした。ページを再読み込みしてからやり直してください（自動では再送しません）。";

// サイクルの画面・「すべて」の区分に出す、状態だけの語（上の帯の語から「サイクル: 」を除いたもの）。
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

// 最後のサイクルの結果（サイクルの API の last_result。core の閉集合）。
export const CYCLE_RESULTS = ["completed", "aborted", "interrupted"] as const;
export type CycleResult = (typeof CYCLE_RESULTS)[number];

export const CYCLE_RESULT_LABELS: Record<CycleResult, string> = {
  completed: "異常なく終わった",
  aborted: "途中でやめた",
  interrupted: "途中で止まった",
};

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

// サイクルを始めたきっかけ（running.trigger）。
export const CYCLE_TRIGGER_LABELS: Record<
  (typeof CYCLE_TRIGGER_CODES)[number],
  string
> = {
  manual: "手動",
  ui: "画面のボタン",
  approve: "承認",
  reject: "差し戻し",
  answer: "回答",
  budget: "予算の変更",
  ingest: "取り込み",
  followup_promote: "フォローアップを課題に上げた",
  continue: "続きから",
};

// 見ているタスクの様子（running.watching[].state）。
export const WATCH_STATE_LABELS: Record<
  (typeof WATCH_STATE_CODES)[number],
  string
> = {
  working: "作業中",
  verifying: "検証中",
  waiting_owner: "あなたの回答か承認待ち",
};

// スーパーバイザーの手の種類（supervisor_actions[].hand）。null は判断できなかったとき。
export const SUPERVISOR_HAND_LABELS: Record<
  (typeof SUPERVISOR_HAND_CODES)[number],
  string
> = {
  reverify: "検証し直す",
  send_back: "差し戻す",
  retry: "もう一度実行する",
  split_followup: "フォローアップに分ける",
  replan: "計画を作り直す",
  defer: "見送る",
  escalate: "あなたへ上げる",
  answer: "子の問いに答える",
};
export const SUPERVISOR_NO_HAND_TEXT = "手を決められなかった";
export const SUPERVISOR_RESULT_LABELS: Record<
  (typeof SUPERVISOR_RESULT_CODES)[number],
  string
> = {
  executed: "成った",
  failed: "失敗した",
  rejected: "断られた",
};
export const SUPERVISOR_REJECT_REASON_LABELS: Record<
  (typeof SUPERVISOR_REJECT_REASON_CODES)[number],
  string
> = {
  state_changed: "状態が変わっていた",
  owner_answered: "あなたが先に回答していた",
};
export const NO_SUPERVISOR_ACTIONS_TEXT =
  "このサイクルでは、スーパーバイザーの手はありません";

// サイクルを回すと進むものの段（状況の API の cycle_work.stages のキー）。表示の順もこの並び。
// 段の件数は core が数え、ここは語と並びだけを持つ（Record の型で、全部のキーに語があることを守る）。
export const CYCLE_WORK_STAGES = [
  "release",
  "settle",
  "classify",
  "plan",
  "run",
  "verify",
  "learn",
  "improve",
  "cleanup",
  "supervise",
] as const satisfies readonly (keyof CycleWorkStages)[];
export type CycleWorkStage = (typeof CYCLE_WORK_STAGES)[number];

export const CYCLE_WORK_STAGE_LABELS: Record<keyof CycleWorkStages, string> = {
  release: "main マージ",
  settle: "要求の片付け",
  classify: "分類",
  plan: "計画",
  run: "委譲",
  verify: "完了の検証",
  learn: "学び",
  improve: "改修の提案",
  cleanup: "片付け",
  supervise: "スーパーバイザー待ち",
};

// 課題の画面の凡例。区分の語は PHASE_LABELS と同じで、「次に実行」だけ括弧の補足を添える。
export const PHASE_LEGEND_ORDER = [
  "running",
  "waiting",
  "next",
  "blocked",
  "done",
] as const satisfies readonly TaskPhase[];

export const PHASE_LEGEND_LABELS: Record<
  (typeof PHASE_LEGEND_ORDER)[number],
  string
> = {
  running: PHASE_LABELS.running,
  waiting: PHASE_LABELS.waiting,
  next: "次に実行（前提は済み）",
  blocked: PHASE_LABELS.blocked,
  done: PHASE_LABELS.done,
};

export const LEGEND_EDGE_HINT = "線は前提です（左が終わると、右が走れます）。";

// 課題の詳細の語。値は core が決め、ここは文言だけを持つ。
export const FOLLOWUP_STATUS_LABELS: Record<string, string> = {
  open: "未",
  done: "済み",
  dropped: "捨てた",
};

// 取り込み元の状態（上流の状態）。対応の無い値は生のコードをそのまま出す。
export const UPSTREAM_STATE_LABELS: Record<string, string> = {
  open: "開いている",
  closed: "閉じている",
};

// フォローアップの出どころ。対応の無い値は生のコードをそのまま出す。
export const FOLLOWUP_SOURCE_LABELS: Record<string, string> = {
  learn: "学び",
};

// 種類が親が直接行うの保留が開いているときの表示（オーナーが答える問いではない）。
export const PARENT_DIRECT_HOLD_NOTE =
  "親のエージェントが直接行う保留（オーナーが答える問いではありません）";

// 経緯の「何が起きたか」。画面が知っている作業ログの action の値ごとの文言。知らない値は値のまま出す。
export const HISTORY_ACTION_LABELS: Record<string, string> = {
  plan: "計画を作った",
  approve: "承認した",
  "operation:approve": "不可逆操作を承認した",
  "operation:reject": "不可逆操作を差し戻した",
  approve_hold_release: "完了を承認した（main マージは保留のまま）",
  reject: "差し戻した",
  pass: "見送った",
  hold: "保留にして、問いを上げた",
  answer: "問いに答えた",
  answer_plan: "計画の問いに答えた",
  submit: "完了の検証へ出した",
  verify_met: "完了条件を満たしていると確かめた",
  verify_not_met: "完了条件を満たしていないと確かめた",
  verify_uncertain: "完了条件を満たしているか判断できなかった",
  create: "課題を作った",
  "task:create": "タスクを足した",
  "followup:create": "フォローアップを足した",
  task_status: "タスクの状態が変わった",
  task_verify: "タスクを検証した",
  contract_start: "委譲先の実行を始めた",
  contract_state_change: "委譲先の実行の状態が変わった",
  contract_cost_increase: "委譲先の実行の費用が増えた",
  contract_command_failed: "委譲先へのコマンドが失敗した",
  contract_resume: "委譲先の実行を再開した",
  contract_cancel: "委譲先の実行を取り消した",
  contract_update: "委譲先の実行の要約・成果物が変わった",
  integration_ref_set: "統合先を記録した",
  spec_draft_requested: "下書きづくりへ回した",
  slice_split_requested: "区切りに分けると決まった",
  classify: "分類した",
  withdraw: "取り下げた",
  dep_add: "前提を足した",
  dep_rm: "前提を外した",
  parent_set: "親を付けた",
  parent_clear: "親を外した",
  learn: "学びを記録した",
  followup: "フォローアップを足した",
  followup_done: "フォローアップを済みにした",
  followup_drop: "フォローアップを捨てた",
  followup_promote: "フォローアップを課題に上げた",
  op_execute: "不可逆操作を実行した",
  op_close: "不可逆操作を閉じた",
  op_add: "不可逆操作を足した",
  op_approve: "不可逆操作を承認した",
  op_reject: "不可逆操作を差し戻した",
  complete_direct: "オーケストレーターが直接行った作業を、完了として記録した",
  reopen_for_release: "main マージをやり直すため、完了から戻した",
  ingest_create: "取り込み元から課題を作った",
  ingest_auto: "AI が Issue を選んで取り込んだ",
  plan_direct: "指定を受けて提案の計画を作った",
  ingest_update: "取り込み元の変更を取り込んだ",
  bind: "取り込み元と対応付けた",
  unbind: "取り込み元との対応を外した",
  edit: "課題を書き換えた",
  improvement: "改修の提案から課題を作った",
  upstream_read: "取り込み元の更新を読んだと記録した",
  upstream_observation_change:
    "取り込み元のコメント数・更新日時の観測が変わった",
  upstream_state_change: "取り込み元の状態が変わった",
  policy_state_change: "取り込みの方針の範囲内か外かが変わった",
  supervise: "スーパーバイザーが手を打った",
  raise_step_budget: "フローのステップの予算の上限を上げて続けた",
  hold_edit: "問いを書き換えた",
  budget_limit: "課題の費用の上限を変えた",
  "task_addition:create": "タスクを足す依頼を作った",
  "task_addition:add_tasks": "計画の後にタスクを足した",
  "task_addition:state": "タスクを足す依頼の状態が変わった",
  spec_draft_cleanup_failed: "仕様の下書きを消せなかった",
  completion_brief_discarded: "完了確認の本文を使えず、捨てた",
};

// 委譲を起動しない（着手しなかった）理由（not_started[].reason）の文言。一部だけの表で、持つのは仕様の下書きの理由だけ
// （ほかの理由の語は無く、この表を表示する画面もまだ無い）。画面で理由を出すときは、全部の値の語をそろえる。
export const NOT_STARTED_REASON_LABELS: Record<string, string> = {
  spec_draft_changed: "仕様の下書きが計画の後に変わった",
  slice_split_pending: "区切りに分ける途中",
  issue_creation_pending: "Issue 作成待ち",
};

// 足す依頼の状態（additions[].state）。開いているのは pending・awaiting_owner。知らない値は値のまま出す。
export const TASK_ADDITION_STATE_LABELS: Record<string, string> = {
  pending: "仕様を待っている",
  awaiting_owner: "上限を超えるので問い中",
  applied: "足した",
  none: "足さなかった",
  declined: "足さなかった",
  superseded: "取り消した",
};

// 後から足したタスクの出どころ（added.origin）。知らない値は値のまま出す。
export const TASK_ADDED_ORIGIN_LABELS: Record<string, string> = {
  expand: "タスクの完了の検証から足した",
  followup: "フォローアップをタスクに上げた",
};
export const TASK_ADDED_ORIGIN_SUPERVISOR_LABEL =
  "スーパーバイザーのフォローアップをタスクに上げた";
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

// 経緯の「誰が」
export const WHO_ME_RELAYED = "あなた（対話）";
export const WHO_ME_UI = "あなた（画面）";
// 保留への回答を画面のボタンで受けた（経路 ui）ときの「誰が」。
export const WHO_ME_UI_BUTTON = "あなた（画面のボタン）";
export const WHO_ME_TTY = "あなた（ターミナル）";
export const WHO_AGENT_RUN = "エージェント";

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

// 計画の承認の前など、タスクがまだ始まっていない状態の語（用語集の「画面の状態の語」）。
export const NOT_STARTED_LABEL = "未実施";

// 完了確認の画面の題名と、あなた待ちの種類の語（用語集の「完了確認」）。
export const COMPLETION_CHECK_LABEL = "完了確認";

// ボタンの語（用語集の「画面の状態の語」の「ステップの名前とボタンの語」）。
export const BUTTON_LABELS = {
  completion: { approve: "承認", reject: "差し戻す" },
  plan: { approve: "承認", reject: "却下" },
} as const;

// card.progress の区分と停止・順番待ちの理由の語（一覧と詳細で共用）。
export const PROGRESS_CATEGORY_LABELS: Record<string, string> = {
  in_progress: "進行中",
  stopped: "停止",
  awaiting_human: "あなた待ち",
  queued: "順番待ち",
  unknown: "不明",
};

export const PROGRESS_REASON_LABELS: Record<string, string> = {
  rate_limited: "利用上限に達した",
  budget: "費用の上限に達した",
  unmet_dependencies: "前提の課題が未完了",
  slots_full: "同時に走らせる枠が満杯",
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
  respond: "指摘対応",
  land: "PR のマージ",
  "land-sync": "PR のマージ前の取り込み",
  "land-sync-resolve": "PR のマージ前のコンフリクトの解消",
  "land-push": "取り込みの push",
  "head-check": "品質の根拠の確かめ",
  "linux-ci": "Linux の CI 待ち",
  merge: "マージ",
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
  "ci-pending": "CI",
  "human-merge": "main マージ待ち",
};

// 図で表示する識別の判別と、一覧での未知識別の表示を分ける。
export function isKnownStep(id: string): boolean {
  return Object.hasOwn(STEP_LABELS, id);
}

export function stepLabel(id: string): string {
  return label(STEP_LABELS, id);
}

// 委譲先の実行が動いたフローの定義の出どころ（tasks[].delegate.definition.source）。表に無い値は、値だけを出す。
// 画面には「ワークスペース」の語を出さない（用語集）ので、ワークスペースに置いた定義は「置いた定義」と書く。
export const FLOW_DEFINITION_SOURCE_LABELS: Record<string, string> = {
  workspace: "置いた定義",
  builtin: "組み込み",
};

// フローの名前の表示。表に無い名前は、名前だけを出す。
export const FLOW_LABELS: Record<string, string> = {
  ticket: "標準の実装（ticket）",
  "ticket-codex": "標準の実装（ticket-codex）",
  "ticket-codex-claude-review":
    "標準の実装・Claude 別系統レビュー（ticket-codex-claude-review）",
  "ticket-light": "簡略な実装（ticket-light）",
  reflect: "統合ブランチを上げる（reflect）",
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

// 開閉・閉じるのボタンと、値が決まっていないときの語（複数の画面が使う）。
export const OPEN_LABEL = "開く";
export const CLOSE_LABEL = "閉じる";
export const BUDGET_UNSET_TEXT = "未設定";
// 提案の行で、計画の承認を呼ぶ語。
export const PROPOSAL_ACTION = "採用";
