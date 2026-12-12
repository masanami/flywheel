import type {
  FlowDetailResponse,
  FlowDetailStep,
  FlowLimitRef,
  FlowTarget,
  FlowTransition,
} from "../../api/types.gen.ts";
import type { Category } from "./words.ts";

// 詳細の材料の組み立て（API が返したステップ・遷移・上限から、グラフの辺とステップの中身の行を決める）。
// フローの名前と本数、ステップの名前は書かない（材料から取る）。外せない線・条件つき・品質ゲートは API が決めた値を使う。

// YAML の種類 → ノードの 3 つの区分。select（分岐）は、機械が行うものに入れ、形（ひし形）で見分ける。
export function categoryOf(kind: string): Category {
  if (kind === "llm") return "llm";
  if (kind === "gate") return "human";
  return "machine";
}

// 遷移の行き先が、別のステップ（グラフの辺になるもの）か。
const isStepTarget = (kind: string, to: string): boolean =>
  to !== "" && (kind === "step" || kind === "goto" || kind === "gate");

export type EdgeKind = "forward" | "exhausted";

export interface DetailEdge {
  from: string;
  to: string;
  kind: EdgeKind;
  // 結果の名前（同じ行き先へ向かう結果は 1 本にまとめる）。
  outcomes: string[];
  // 戻り（goto で limit を持つ遷移）の上限。矢印に「最大 N 回」を添える。
  limit: FlowLimitRef | null;
}

// グラフの辺。ステップごとに、結果ごとの行き先を 1 本ずつ引く。goto の上限が尽きたときの行き先（exhausted）も辺にする。
// 行き先がステップでないもの（fail・done）は辺にせず、ステップの中身に出す。
export function edgesOf(d: FlowDetailResponse): DetailEdge[] {
  const known = new Set(d.steps.map((s) => s.id));
  const out: DetailEdge[] = [];
  const add = (
    from: string,
    to: string,
    kind: EdgeKind,
    outcome: string,
    limit: FlowLimitRef | null,
  ) => {
    if (!known.has(to)) return;
    const hit = out.find(
      (e) =>
        e.from === from &&
        e.to === to &&
        e.kind === kind &&
        e.limit?.name === limit?.name,
    );
    if (hit) {
      if (!hit.outcomes.includes(outcome)) hit.outcomes.push(outcome);
      return;
    }
    out.push({ from, to, kind, outcomes: [outcome], limit });
  };
  for (const s of d.steps) {
    for (const t of s.transitions) {
      if (isStepTarget(t.to_kind, t.to))
        add(s.id, t.to, "forward", t.outcome, t.limit);
      const ex = t.exhausted;
      if (ex && isStepTarget(ex.to_kind, ex.to))
        add(s.id, ex.to, "exhausted", t.outcome, null);
    }
  }
  return out;
}

// ---- ステップの中身の行 ----

export interface LoopLimit {
  name: string;
  value: number | null;
}

// このステップから出る goto の戻りの回数の上限（名前ごとに 1 つ）。
export function loopLimitsOf(step: FlowDetailStep): LoopLimit[] {
  const seen = new Map<string, LoopLimit>();
  for (const t of step.transitions) {
    if (t.limit && !seen.has(t.limit.name))
      seen.set(t.limit.name, { name: t.limit.name, value: t.limit.value });
  }
  return [...seen.values()];
}

export interface StopRow {
  outcome: string;
  reason: string;
  // 上限が尽きたときに止まる結果。
  exhausted: boolean;
}

// 通過条件: 先へ進めずに止まる結果（fail）の名前と失敗の理由。上限が尽きたときに止まるものも並べる。
export function stopsOf(step: FlowDetailStep): StopRow[] {
  const rows: StopRow[] = [];
  for (const t of step.transitions) {
    if (t.to_kind === "fail")
      rows.push({ outcome: t.outcome, reason: t.reason, exhausted: false });
    if (t.exhausted?.to_kind === "fail")
      rows.push({
        outcome: t.outcome,
        reason: t.exhausted.reason,
        exhausted: true,
      });
  }
  return rows;
}

export interface RouteRow {
  outcome: string;
  // 進む先の文（ステップ名・戻り・待ち・終わり・再試行）。
  text: string;
  // 行き先のステップ（あれば）。
  to: string | null;
  // 上限が尽きたときの行き先の文（あれば）。
  exhausted: string | null;
}

function targetText(
  kind: string,
  to: string,
  reason: string,
  retry: number,
  limit: FlowLimitRef | null,
): string {
  switch (kind) {
    case "goto":
      return limit && limit.value !== null
        ? `${to}（戻り・最大 ${limit.value} 回）`
        : `${to}（戻り）`;
    case "gate":
      return `${to}（人を待つ）`;
    case "done":
      return reason === "" ? "終わり" : `終わり（${reason}）`;
    case "retry":
      return `再試行（${retry} 回）`;
    case "fail":
      return reason === "" ? "失敗" : `失敗（${reason}）`;
    default:
      return to;
  }
}

const targetOf = (t: FlowTransition | FlowTarget): string =>
  targetText(t.to_kind, t.to, t.reason, t.retry, t.limit);

// 行き先: 進む結果ごとの次のステップ（失敗は通過条件に出すのでここには並べない）。
export function routesOf(step: FlowDetailStep): RouteRow[] {
  const rows: RouteRow[] = [];
  for (const t of step.transitions) {
    if (t.to_kind === "fail") continue;
    const ex = t.exhausted;
    rows.push({
      outcome: t.outcome,
      text: targetOf(t),
      to: isStepTarget(t.to_kind, t.to) ? t.to : null,
      exhausted: ex && ex.to_kind !== "fail" ? targetOf(ex) : null,
    });
  }
  return rows;
}

// 「条件つき」か。API が条件の文を返したステップ。
export const isConditional = (s: FlowDetailStep): boolean =>
  s.condition !== null && s.condition !== "";
