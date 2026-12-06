// 目標の一覧（GET …/goals）の偽の応答。alpha だけが持つ。status は本物と同じく既定が active。

import type { ApiClient } from "../api/client.ts";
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

export function goalsMock(ctx: MockContext): Pick<ApiClient, "goals"> {
  return {
    async goals(name, status) {
      await ctx.wait();
      ctx.wsOf(name);
      const all = name === "alpha" ? ALPHA_GOALS : [];
      const want = status ?? "active";
      return { goals: all.filter((x) => want === "all" || x.status === want) };
    },
  };
}

// 課題の詳細の goals に載せる、alpha の目標（取り下げていないもの）。
export const alphaGoal = (id: string): Goal => {
  const found = ALPHA_GOALS.find((x) => x.id === id);
  if (!found) throw new Error(`unknown goal ${id}`);
  return found;
};
