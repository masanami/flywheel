import type { TaskDelegateGraph } from "../api/types.gen.ts";
import type { GraphProgress } from "./graphLayout.ts";

// タスクのフローの図を「段」にまとめる（#1458 の決定 9。粒度の論点は #1502）。
// フローの定義（YAML）は変えず、ステップの識別から段への対応表を画面の側に持つ。
// 段は 準備 → 実装 → 検査 → PR → レビュー → マージ の 6 つ。語は labels.ts の FLOW_STAGE_LABELS。

export const FLOW_STAGES = [
  "prepare",
  "implement",
  "check",
  "pr",
  "review",
  "merge",
] as const;
export type FlowStage = (typeof FLOW_STAGES)[number];

// システムの定義（ticket 系・reflect）のステップの識別 → 段。
export const STEP_STAGES: Record<string, FlowStage> = {
  // 準備: 入力の確かめ・ブランチと作業ツリーの用意
  resolve: "prepare",
  "integration-route": "prepare",
  integration: "prepare",
  branch: "prepare",
  analyze: "prepare",
  workspace: "prepare",
  adopt: "prepare",
  describe: "prepare",
  links: "prepare",
  // 実装: 実装・セルフレビュー・直し・コミット
  implement: "implement",
  "self-review": "implement",
  "verify-review": "implement",
  "peer-review": "implement",
  "self-review-fix": "implement",
  fix: "implement",
  commit: "implement",
  "design-deviation": "implement",
  "implement-stalled": "implement",
  "self-review-fix-stalled": "implement",
  // 検査: 取り込み・E2E・品質検査
  sync: "check",
  "sync-resolve": "check",
  "e2e-route": "check",
  e2e: "check",
  "quality-route": "check",
  quality: "check",
  "quality-failed": "check",
  "quality-stalled": "check",
  push: "check",
  // PR: PR を出して CI を待つ
  open: "pr",
  publish: "pr",
  ci: "pr",
  "ci-decide": "pr",
  "ci-head": "pr",
  "linux-ci": "pr",
  "linux-ci-failed": "pr",
  "ci-route": "pr",
  "merge-only": "pr",
  "ci-pending": "pr",
  // レビュー: レビュー待ち・指摘対応・人の判断待ち
  review: "review",
  respond: "review",
  "head-check": "review",
  "review-human": "review",
  "review-continue": "review",
  "respond-stalled": "review",
  "promotion-gate": "review",
  "promotion-failed": "review",
  "promotion-fix": "review",
  "promotion-push": "review",
  // マージ: 入れる・片付け
  land: "merge",
  "land-sync": "merge",
  "land-sync-resolve": "merge",
  "land-push": "merge",
  "land-ci": "merge",
  "merge-route": "merge",
  "merge-review": "merge",
  merge: "merge",
  "merge-sync": "merge",
  "merge-sync-resolve": "merge",
  "merge-push": "merge",
  "human-merge": "merge",
  "retire-route": "merge",
  retire: "merge",
  cleanup: "merge",
  "cleanup-kept": "merge",
};

const order = (s: FlowStage) => FLOW_STAGES.indexOf(s);

// 定義のステップごとの段。対応表に無いステップは、定義の並びで直前のステップの段に入れる
// （先頭で直前が無ければ、直後のステップの段）。対応表のステップが 1 つも無い定義は段にまとめない（null）。
export function stagesOfSteps(
  g: TaskDelegateGraph,
): Map<string, FlowStage> | null {
  const ids = g.steps.map((s) => s.id);
  if (!ids.some((id) => STEP_STAGES[id] !== undefined)) return null;
  const out = new Map<string, FlowStage>();
  let prev: FlowStage | undefined;
  for (const id of ids) {
    const s = STEP_STAGES[id] ?? prev;
    if (s !== undefined) {
      out.set(id, s);
      prev = s;
    }
  }
  const first = ids.map((id) => STEP_STAGES[id]).find((s) => s !== undefined);
  for (const id of ids) if (!out.has(id) && first) out.set(id, first);
  return out;
}

export interface StageView {
  // 段を節点にした図（kind は "stage"）。進む道はすべて、戻る道は通ったものだけ。
  graph: TaskDelegateGraph;
  // 段の単位の進み（通った段・通った道・今いる段・失敗した段）。
  progress: GraphProgress;
  // 段の中のステップ（定義の並び）。
  members: Map<FlowStage, string[]>;
}

// ステップの図と進みを、段の図と進みへまとめる。段にまとめられない定義は null。
export function stageView(
  g: TaskDelegateGraph,
  p: GraphProgress,
): StageView | null {
  const of = stagesOfSteps(g);
  if (of === null) return null;
  const members = new Map<FlowStage, string[]>();
  for (const s of g.steps) {
    const st = of.get(s.id);
    if (st === undefined) continue;
    members.set(st, [...(members.get(st) ?? []), s.id]);
  }
  const present = FLOW_STAGES.filter((s) => members.has(s));
  const taken = new Set<string>();
  for (const e of p.taken) {
    const [a = "", b = ""] = e.split(">");
    const sa = of.get(a);
    const sb = of.get(b);
    if (sa !== undefined && sb !== undefined && sa !== sb)
      taken.add(`${sa}>${sb}`);
  }
  const seen = new Set<string>();
  const transitions: TaskDelegateGraph["transitions"] = [];
  for (const t of g.transitions) {
    const sa = of.get(t.from);
    const sb = of.get(t.to);
    if (sa === undefined || sb === undefined || sa === sb) continue;
    const k = `${sa}>${sb}`;
    if (seen.has(k)) continue;
    if (order(sb) <= order(sa) && !taken.has(k)) continue;
    seen.add(k);
    transitions.push({ from: sa, outcome: "", to: sb });
  }
  const visited = new Set<string>();
  for (const id of p.visited) {
    const st = of.get(id);
    if (st !== undefined) visited.add(st);
  }
  const stageOf = (id: string | null) =>
    id === null ? null : (of.get(id) ?? null);
  return {
    graph: {
      steps: present.map((id) => ({ id, kind: "stage" })),
      transitions,
    },
    progress: {
      visited,
      taken,
      current: stageOf(p.current),
      failed: stageOf(p.failed),
    },
    members,
  };
}
