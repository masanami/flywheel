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

import { alphaCompletionApproval } from "./seed/completion-approval.ts";
import { alphaEnded, requirementChallenge } from "./seed/ended.ts";
import {
  type Flags,
  type MockChallenge,
  type MockWorkspace,
  NO_STAGES,
  STATUS_LABEL,
  iso,
  mk,
  op,
  pairsOf,
  plan,
} from "./seed/helpers.ts";
import {
  alphaHumanWait,
  sliceSplitChallenge,
  specAttemptLimitChallenge,
  specFailedChallenge,
  specQuestionChallenge,
} from "./seed/human-wait.ts";
import { alphaInProgress } from "./seed/in-progress.ts";
import { alphaPlanApproval } from "./seed/plan-approval.ts";
import { alphaUnstarted } from "./seed/unstarted.ts";

// 他のファイルが store.ts から読んでいる部品は、置き場を移したあともここから読める。
export { NO_STAGES, STATUS_LABEL, mk, pairsOf };
export type { Flags, MockChallenge, MockWorkspace };

const ALPHA_ORDER = [
  "C-1",
  "C-2",
  "C-3",
  "C-4",
  "C-5",
  "C-6",
  "C-7",
  "C-8",
  "C-9",
  "C-10",
  "C-11",
  "C-12",
  "C-13",
  "C-14",
  "C-15",
  "C-16",
  "C-17",
  "C-18",
  "C-19",
  "C-20",
  "C-21",
  "C-22",
  "C-23",
  "C-24",
  "C-26",
  "C-27",
  "C-25",
  "C-28",
  "C-29",
  "C-30",
  "C-31",
  "C-32",
  "C-33",
  "C-34",
];

// workspace alpha の課題。課題の種類ごとのファイル（./seed/*.ts）から集め、ALPHA_ORDER の並びにそろえる。
function alphaItems(): MockChallenge[] {
  const all = [
    ...alphaUnstarted(),
    ...alphaPlanApproval(),
    ...alphaInProgress(),
    ...alphaCompletionApproval(),
    ...alphaHumanWait(),
    ...alphaEnded(),
  ];
  const byId = new Map(all.map((m) => [m.c.id, m]));
  if (all.length !== ALPHA_ORDER.length || byId.size !== all.length)
    throw new Error(
      "alpha の課題の数が ALPHA_ORDER と合わないか、id が重複しています",
    );
  return ALPHA_ORDER.map((id) => {
    const m = byId.get(id);
    if (!m)
      throw new Error(`alpha の課題 ${id} が種類ごとのファイルにありません`);
    return m;
  });
}

export function seed(): Record<string, MockWorkspace> {
  const depSeeds = seedDeps();
  const alpha: MockChallenge[] = alphaItems();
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
        op("O-1", "C-3", "release", "pending", "監視設定をmain マージ"),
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
      cycle: withSides({
        state: "running",
        last_started_at: iso(12),
        last_ended_at: iso(90),
        last_result: "completed",
        last_end_reason: null,
        running: null,
      }),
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
      cycle: withSides({
        state: "idle",
        last_started_at: iso(2010),
        last_ended_at: iso(2000),
        last_result: "completed",
        last_end_reason: null,
        running: null,
      }),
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
      cycle: withSides({
        state: "idle",
        last_started_at: null,
        last_ended_at: null,
        last_result: null,
        last_end_reason: null,
        running: null,
      }),
      deps: { deps: [] },
    },
  };
}

// サイクルの状態に、側ごとの値（sides）と共有の費用の上限（shared_budget）を足す。分ける前の値は実行の側のものとして置く。
function withSides(
  c: Omit<CycleStatus, "shared_budget" | "sides">,
): CycleStatus {
  const idle = {
    state: "idle",
    last_started_at: null,
    last_ended_at: null,
    last_result: null,
    last_end_reason: null,
    running: null,
  };
  return {
    ...c,
    shared_budget: {
      halted_by: null,
      limit_usd: 300,
      reserved_usd: 0,
      spent_usd: 0,
    },
    sides: [
      { ...idle, side: "plan" },
      { ...c, side: "exec" },
    ],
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

// 対応待ちで、いま開いている保留の種類が親が直接行う（core の listParentAgentChallenges と同じ規則）。
export function isParentAgent(m: MockChallenge): boolean {
  if (m.c.status !== "awaiting_human") return false;
  const open = m.holds.filter((h) => h.answer === null && h.closed_at === null);
  return open[open.length - 1]?.kind === HOLD_KIND_PARENT_DIRECT;
}

// スーパーバイザーが有効な偽の環境では、開いた保留がすべて pending の課題は AI の番。
function isSupervisorChecking(m: MockChallenge): boolean {
  const open = m.holds.filter((h) => h.answer === null && h.closed_at === null);
  return (
    m.c.status === "awaiting_human" &&
    !isParentAgent(m) &&
    open.length > 0 &&
    open.every((h) => h.supervisor_state === "pending")
  );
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
  if (s === "awaiting_human" && !isParentAgent(m) && !isSupervisorChecking(m))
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
    progress: mockProgress(m, actions),
    slot_ids: f.slot ? [f.slot.slot_id] : [],
    state: s,
  };
}

// 偽の API の課題の区分。core の判定表（状態を読めない → あなた待ち → 進行中 …）を、偽の材料で見える範囲だけ写した簡易版。
function mockProgress(m: MockChallenge, actions: string[]): Progress {
  const {
    flags: f,
    c: { status, priority },
  } = m;
  const base: Progress = {
    ai_blocked: false,
    ai_handling: false,
    category: null,
    planning: false,
    queued_reason: null,
    resume_at: null,
    step: null,
    stop_reason: null,
    tasks_done: null,
    tasks_total: null,
    ...f.progress,
  };
  if (status === "done" || status === "withdrawn") return base;
  // 種や試験が区分まで決めたときは、そのまま返す（本物の区分は core が返す）。
  if (f.progress?.category !== undefined) return base;
  if (f.unresponsive) return { ...base, category: "unknown" };
  if (
    actions.length > 0 ||
    (HUMAN_STATES.includes(status) && !isParentAgent(m))
  )
    return { ...base, category: "awaiting_human" };
  if (isParentAgent(m))
    return { ...base, category: "in_progress", ai_handling: true };
  if (base.stop_reason) return { ...base, category: "stopped" };
  if (f.running || f.waitingCi || status === "verifying")
    return { ...base, category: "in_progress" };
  if (priority === "P4") return { ...base, ai_blocked: true };
  if (status === "unclassified" || status === "classified")
    return { ...base, planning: true };
  if (base.queued_reason) return { ...base, category: "queued" };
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
  // 偽のデータは課題に目標を付けない（本物は付いた目標を目標の番号の昇順で返す）。
  goals: [],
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

// 偽の待ち時間（時間）から、待ち始めた時刻と停滞中の判定を作る。本物は core が決める（境は 24 時間）。
const MOCK_STALLED_HOURS = 24;
function waitOf(hours: number | undefined): {
  stalled: boolean;
  wait_started_at: string;
} {
  const h = hours ?? 2;
  return {
    stalled: h >= MOCK_STALLED_HOURS,
    wait_started_at: new Date(Date.now() - h * 3_600_000).toISOString(),
  };
}

export function statusOf(w: MockWorkspace): StatusResponse {
  const items = w.items;
  const parentAgent = items.filter(isParentAgent);
  const supervisorChecking = items.filter(isSupervisorChecking);
  const nhChallenges = items.filter(
    (m) =>
      HUMAN_STATES.includes(m.c.status) &&
      !isParentAgent(m) &&
      !isSupervisorChecking(m),
  );
  const ops = (state: string) =>
    items.flatMap((m) => m.operations.filter((o) => o.state === state));
  return {
    approved: { operations: ops("approved") },
    binary_commit: "unknown",
    cycle_work: w.cycle.scope?.selected.length
      ? cycleWorkOf(
          items.filter((m) => w.cycle.scope?.selected.includes(m.c.id)),
        )
      : (w.cycleWork ?? cycleWorkOf(items)),
    ingestable: null,
    needs_human: {
      // 予算の枠切れは枠が尽きた時刻の記録が無いので、時刻なし（停滞中にしない）。
      budget_exhausted: items.flatMap((m) =>
        m.flags.budget
          ? [{ ...m.flags.budget, stalled: false, wait_started_at: null }]
          : [],
      ),
      challenges: nhChallenges.map((m) => ({
        ...m.c,
        source: m.c.source ?? "manual",
        ...waitOf(m.flags.waitHours),
      })),
      discrepancies: items.flatMap((m) =>
        m.flags.discrepancy
          ? [
              {
                challenge_id: m.c.id,
                kinds: m.flags.discrepancy,
                // 上流の食い違いは見つけた時刻の記録が無いので、時刻なし。
                stalled: false,
                wait_started_at: null,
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
      operations: items.flatMap((m) =>
        m.operations
          .filter((o) => o.state === "pending")
          .map((o) => ({ ...o, ...waitOf(m.flags.waitHours) })),
      ),
      slots: [
        ...items.flatMap((m) =>
          m.flags.slot
            ? [{ ...m.flags.slot, ...waitOf(m.flags.waitHours) }]
            : [],
        ),
        ...(w.unlinkedSlots ?? []),
      ],
      triage: items.flatMap((m) =>
        m.flags.triage
          ? [
              {
                challenge_id: m.c.id,
                ...m.flags.triage,
                ...waitOf(m.flags.waitHours),
              },
            ]
          : [],
      ),
    },
    parent_agent: { challenges: parentAgent.map((m) => m.c) },
    supervisor_checking: {
      challenges: supervisorChecking.map((m) => m.c),
      count: supervisorChecking.length,
    },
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
// 例を足さない）。seed() の課題 C-8（対応待ち）の開いている保留を、種類が親が直接行うにする。
export function seedParentDirect(): Record<string, MockWorkspace> {
  const ws = seed();
  const m = ws.alpha?.items.find((i) => i.c.id === "C-8");
  if (!m) throw new Error("seed に C-8 が無い");
  for (const h of m.holds) h.kind = HOLD_KIND_PARENT_DIRECT;
  return ws;
}

// 仕事の状態とあなた待ちの集合比較専用。既定の待ち件数を変えない。
export function seedWorkSlots(): Record<string, MockWorkspace> {
  const ws = seed();
  const alpha = ws.alpha;
  const linked = alpha?.items.find((m) => m.c.id === "C-26");
  if (!alpha || !linked) throw new Error("seed に C-26 が無い");
  // この課題はスロットの片付けだけを待つ。ほかに判断待ちの行は無い。
  linked.flags.slot = {
    slot_id: "SL-1",
    repo: "example/app",
    path: "/mock/slot-1",
    run_id: "R-26",
  };
  alpha.unlinkedSlots = [
    {
      slot_id: "SL-2",
      repo: "example/app",
      path: "/mock/slot-2",
      run_id: null,
      stalled: false,
      wait_started_at: null,
    },
  ];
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
        ? [op(`O-${s.id.slice(2)}`, s.id, "release", "pending", "main マージ")]
        : [],
    });
  const base = {
    cycle: withSides({
      state: "running",
      last_started_at: iso(12),
      last_ended_at: iso(90),
      last_result: "completed",
      last_end_reason: null,
      running: null,
    }),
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
