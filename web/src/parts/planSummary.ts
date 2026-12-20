import type { ApprovalPlan, PlanQuestion } from "../api/types.gen.ts";
import { HEAVY_FLOW_NAMES, STANDARD_FLOW_NAMES } from "../labels.ts";
import { usd } from "../usd.ts";

// 計画の承認の要約（あなた待ち）で「何が始まるか」を言う 1 行の文（仕様 1.2・1.5）。
// 件数・フローの内訳・費用の上限だけで作る。提案は「採用すると」で始める。
type PlanScale = Pick<ApprovalPlan, "tasks" | "budget_limit_usd">;

// フローの内訳（「すべて標準の実装」など。出さないときは空文字）。startLine と規模の 1 行で共用する。
function flowBreakdown(tasks: PlanScale["tasks"]): string {
  const n = tasks.length;
  const flows = tasks.map((t) => t.planned_flow);
  const heavy = flows.filter(
    (f) => f !== null && HEAVY_FLOW_NAMES.includes(f),
  ).length;
  const standard = flows.filter(
    (f) => f !== null && STANDARD_FLOW_NAMES.includes(f),
  ).length;
  if (n === 0) return "";
  if (heavy === n) return n === 1 ? "重い実装" : "すべて重い実装";
  if (standard === n) return n === 1 ? "標準の実装" : "すべて標準の実装";
  if (heavy > 0) return `うち ${heavy} 件は重い実装`;
  return "";
}

// 計画の承認の要約（あなた待ち）で「何が始まるか」を言う 1 行の文（仕様 1.2・1.5）。
// 提案の行だけが使う。提案は「採用すると」で始める。
export function startLine(plan: PlanScale | null, proposal: boolean): string {
  const tasks = plan?.tasks ?? [];
  const limit = plan?.budget_limit_usd ?? null;
  const head = proposal ? "採用すると、" : "承認すると、";
  const n = tasks.length;
  const inner = flowBreakdown(tasks);
  const what =
    n === 0
      ? "作業"
      : inner === ""
        ? `${n} 件の作業`
        : `${n} 件の作業（${inner}）`;
  if (limit === null)
    return `${head}${what}を始めます。費用の上限は未設定です。`;
  return `${head}${what}を、上限 ${usd(limit)} USD で始めます。`;
}

// 提案でない計画の承認の行の規模の 1 行（仕様 1.8）。計画の版が 2 以上なら、残りの件数と、済んだ分を含む上限として書く。
export function scaleLine(
  plan: (PlanScale & Pick<ApprovalPlan, "version">) | null,
): string {
  const tasks = plan?.tasks ?? [];
  const limit = plan?.budget_limit_usd ?? null;
  const rework = (plan?.version ?? 1) >= 2;
  const n = tasks.length;
  const parts: string[] = [];
  if (n > 0) {
    parts.push(`${rework ? "残り " : ""}${n} 件の作業`);
    const inner = flowBreakdown(tasks);
    if (inner !== "") parts.push(inner);
  }
  parts.push(
    limit === null
      ? "費用の上限は未設定"
      : `上限 ${usd(limit)} USD${rework ? "（済んだ分を含む）" : ""}`,
  );
  return parts.join("・");
}

export interface OpenQuestion {
  topicTitle: string;
  q: PlanQuestion;
}

// 答えがまだ記録されていない問い（計画の論点の並びのまま）。
export function openQuestionsOf(
  plan: Pick<ApprovalPlan, "topics"> | null,
): OpenQuestion[] {
  const out: OpenQuestion[] = [];
  for (const t of plan?.topics ?? [])
    for (const q of t.questions)
      if (q.answer === null) out.push({ topicTitle: t.title, q });
  return out;
}
