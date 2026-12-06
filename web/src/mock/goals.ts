// 目標の一覧（GET …/goals）の偽の応答。alpha だけが持つ。status は本物と同じく既定が active。

import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { Goal } from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const g = (id: string, p: Partial<Goal>): Goal => ({
  created_at: "2026-11-10T01:00:00.000Z",
  due_date: null,
  id,
  statement: id,
  status: "active",
  updated_at: "2026-11-10T01:00:00.000Z",
  withdraw_reason: null,
  withdrawn_at: null,
  ...p,
});

const ALPHA_GOALS: Goal[] = [
  g("G-1", { statement: "外部の依存を減らす", due_date: "2027-03-31" }),
  g("G-2", { statement: "週次の振り返りを定着させる" }),
  g("G-3", {
    statement: "古い方針の移行",
    status: "withdrawn",
    withdraw_reason: "方針が変わった",
    withdrawn_at: "2026-11-20T01:00:00.000Z",
  }),
];

const CONFLICT_TEXT =
  "ほかの経路で先に変わっている。開き直して、最新の内容で操作し直してください";

// 本物の口（goals_write.go・core の goal.go）と同じ規則: 文は空・改行・500 文字超を断り、期限は暦にある YYYY-MM-DD だけ、
// 版（updated_at）が違う・取り下げ済みなら 409 で書かない。
const checkStatement = (s: string): string => {
  const v = s.trim();
  if (v === "" || /[\r\n]/.test(v) || [...v].length > 500)
    throw new ApiError("validation_failed", "目標の文が正しくない", 400);
  return v;
};
const checkDue = (s: string): string | null => {
  const v = s.trim();
  if (v === "") return null;
  const d = new Date(`${v}T00:00:00Z`);
  if (
    !/^\d{4}-\d{2}-\d{2}$/.test(v) ||
    Number.isNaN(d.getTime()) ||
    d.toISOString().slice(0, 10) !== v
  )
    throw new ApiError("validation_failed", "期限が正しくない", 400);
  return v;
};

export function goalsMock(
  ctx: MockContext,
): Pick<ApiClient, "goals" | "goalAdd" | "goalEdit" | "goalWithdraw"> {
  const now = () => new Date().toISOString();
  const found = (name: string, id: string): Goal => {
    const g = (name === "alpha" ? ALPHA_GOALS : []).find((x) => x.id === id);
    if (!g) throw new ApiError("not_found", "その目標はありません", 404);
    return g;
  };
  const versioned = (name: string, id: string, expected: string): Goal => {
    if (expected === "")
      throw new ApiError(
        "validation_failed",
        "expected_updated_at が必要",
        400,
      );
    const g = found(name, id);
    if (g.status !== "active" || g.updated_at !== expected)
      throw new ApiError("conflict", CONFLICT_TEXT, 409);
    return g;
  };
  return {
    async goals(name, status) {
      await ctx.wait();
      ctx.wsOf(name);
      const all = name === "alpha" ? ALPHA_GOALS : [];
      const want = status ?? "active";
      return { goals: all.filter((x) => want === "all" || x.status === want) };
    },
    async goalAdd(name, req) {
      await ctx.wait();
      ctx.wsOf(name);
      const statement = checkStatement(req.statement);
      const due = checkDue(req.due_date);
      const at = now();
      const goal = g(`G-${ALPHA_GOALS.length + 1}`, {
        statement,
        due_date: due,
        created_at: at,
        updated_at: at,
      });
      ALPHA_GOALS.push(goal);
      return { goal: { ...goal } };
    },
    async goalEdit(name, id, req) {
      await ctx.wait();
      ctx.wsOf(name);
      const statement = checkStatement(req.statement);
      const due = checkDue(req.due_date);
      const cur = versioned(name, id, req.expected_updated_at);
      cur.statement = statement;
      cur.due_date = due;
      cur.updated_at = now();
      return { goal: { ...cur } };
    },
    async goalWithdraw(name, id, req) {
      await ctx.wait();
      ctx.wsOf(name);
      if (req.reason.trim() === "")
        throw new ApiError("validation_failed", "理由が要る", 400);
      const cur = versioned(name, id, req.expected_updated_at);
      cur.status = "withdrawn";
      cur.withdraw_reason = req.reason.trim();
      cur.withdrawn_at = cur.updated_at = now();
      return { goal: { ...cur } };
    },
  };
}

// 課題の詳細の goals に載せる、alpha の目標（取り下げていないもの）。
export const alphaGoal = (id: string): Goal => {
  const found = ALPHA_GOALS.find((x) => x.id === id);
  if (!found) throw new Error(`unknown goal ${id}`);
  return found;
};
