// 偽のデータの部品。課題の種類ごとのファイル（このディレクトリの *.ts）と store.ts が使う。
import type {
  Approval,
  BudgetExhausted,
  Card,
  Challenge,
  CompletionBrief,
  CompletionSurvey,
  CycleStatus,
  CycleWork,
  DirectCompletion,
  Hold,
  Operation,
  OperationQuestion,
  PlanDetail,
  Progress,
  Requirement,
  Run,
  SliceSplit,
  Slot,
  SpecDraft,
  StagePair,
  Stages,
  Workspace,
} from "../../api/types.gen.ts";
import type { DiscrepancyKind } from "../../labels.ts";
import type { DepSeed } from "../deps.ts";

export interface Flags {
  running?: boolean;
  // 課題の仕事の状態の偽の材料（本物の区分・ステップは core が返す）。区分は mockProgress が決める。
  progress?: Partial<Progress>;
  unresponsive?: boolean;
  waitingCi?: { pr_url: string };
  budget?: BudgetExhausted;
  discrepancy?: DiscrepancyKind[];
  triage?: { reason: string; run_id: string };
  slot?: { path: string; repo: string; slot_id: string; run_id: string };
  // この課題の待ちが始まってからの時間（時間）。偽の API が待ち始めた時刻と停滞中（24 時間以上）を作る。無ければ 2 時間。
  waitHours?: number;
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
  // 完了の検証が書いた完了確認の本文（無ければ画面は規則の本文を出す）
  completionBrief?: CompletionBrief;
  // いまの完了確認待ちが、直接行った完了（T17）で入ったものか。本物の challenge.completion_direct と同じ意味で、
  // 承認の ① が direct_completion を返すのはこれが真のときだけ（記録があっても、検証の met で入り直したときは返さない）。
  // 完了確認待ちを出る遷移で偽に戻る。
  completionDirect: boolean;
  operations: Operation[];
  // 反映の操作に付いた問いと回答の履歴（上げる途中の問い。無ければ空）
  operationQuestions: OperationQuestion[];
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
  // 完了の承認のアンケートの答え（無ければ課題の詳細の survey は null）
  survey?: CompletionSurvey;
}

export interface MockWorkspace {
  meta: Workspace;
  items: MockChallenge[];
  // 課題に結び付かない片付け待ちのスロット。
  unlinkedSlots?: Slot[];
  cycle: CycleStatus;
  // サイクルを回すと進むもの（状況の API の cycle_work）。無ければ 0 件。
  cycleWork?: CycleWork;
  // 課題どうしの偽の前提（依存）。課題の詳細の waiting が使う
  deps: DepSeed;
}

export const STATUS_LABEL: Record<string, string> = {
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

export const T0 = Date.parse("2026-10-12T09:00:00Z");
export const iso = (minAgo: number) =>
  new Date(T0 - minAgo * 60_000).toISOString();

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
    completionBrief,
    completionDirect,
    operations,
    operationQuestions,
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
    survey,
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
    completionBrief,
    completionDirect: completionDirect ?? false,
    operations: operations ?? [],
    operationQuestions: operationQuestions ?? [],
    plans: plans ?? [],
    approvals: approvals ?? [],
    runs: runs ?? [],
    flags: flags ?? {},
    specDraft,
    specPath,
    specBody,
    requirement,
    sliceSplit,
    survey,
  };
}

export const op = (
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

export const plan = (version: number, body: string): PlanDetail => ({
  body,
  brief: null,
  created_at: iso(300),
  spec: null,
  tasks: [],
  topics: [],
  version,
});

export const run = (
  id: string,
  challenge_id: string,
  p: Partial<Run> = {},
): Run => ({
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

export const taskHold = (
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
  from_status_label: "進行中",
  kind: "human",
  options: [],
  question: "",
  raised_at,
  relay_quote: null,
  relay_session: null,
  replan: false,
  note_undelivered: false,
  run_id: null,
  stop_kind: null,
  supervisor_findings: null,
  supervisor_recommendation: null,
  supervisor_state: null,
  task_id,
  ...p,
});

export const LONG = `${"この値はカードに全文を出すと幅 320px の列で何行にも伸びる。".repeat(8)}\n2 行目: 外部の Issue 本文をそのまま取り込んだ想定の長い説明。`;
