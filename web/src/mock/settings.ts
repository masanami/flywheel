// 設定（GET …/settings）の偽の応答。値は架空のもの。alpha は宣言した値（改修する 2・取り込むだけ 1）、
// それ以外は宣言が無い（リポジトリなし・全部既定）として返す。

import type { ApiClient } from "../api/client.ts";
import type { SettingsResponse } from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const amount = (usd: number, def: boolean) => ({ default: def, usd });

const DEFAULTS: SettingsResponse = {
  auto_cycle: { default: true, enabled: true },
  cycle_budget: amount(300, true),
  max_run_budget: amount(200, true),
  proposal_limit: { count: 5, default: true },
  repos: [],
  size_budgets: [
    { impl: amount(30, true), review: amount(25, true), size: "S" },
    { impl: amount(50, true), review: amount(30, true), size: "M" },
    { impl: amount(100, true), review: amount(40, true), size: "L" },
  ],
};

const ALPHA: SettingsResponse = {
  auto_cycle: { default: false, enabled: false },
  cycle_budget: amount(100, false),
  max_run_budget: amount(200, true),
  proposal_limit: { count: 3, default: false },
  repos: [
    { name: "app", role: "improve" },
    { name: "tools", role: "improve" },
    { name: "example-org/docs", role: "ingest_only" },
  ],
  size_budgets: [
    { impl: amount(20, false), review: amount(25, true), size: "S" },
    { impl: amount(50, true), review: amount(30, true), size: "M" },
    { impl: amount(100, true), review: amount(40, true), size: "L" },
  ],
};

export function settingsMock(ctx: MockContext): Pick<ApiClient, "settings"> {
  return {
    async settings(name) {
      await ctx.wait();
      ctx.wsOf(name);
      return structuredClone(name === "alpha" ? ALPHA : DEFAULTS);
    },
  };
}
