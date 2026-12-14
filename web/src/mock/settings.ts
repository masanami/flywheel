// 設定（GET …/settings）の偽の応答。値は架空のもの。alpha は宣言した値（改修する 2・取り込むだけ 1）、
// それ以外は宣言が無い（リポジトリなし・全部既定）として返す。

import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { SettingsResponse } from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const amount = (usd: number, def: boolean) => ({ default: def, usd });

const DEFAULTS: SettingsResponse = {
  version: "v1",
  autonomy: { default: true, value: "standard" },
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
  version: "v1",
  autonomy: { default: false, value: "cautious" },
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

// 偽の API ごと（MockStore ごと）の、書き換えた後の設定。
const held = new WeakMap<object, Map<string, SettingsResponse>>();

function settingsOf(ctx: Pick<MockContext, "store">, name: string) {
  let byName = held.get(ctx.store);
  if (!byName) {
    byName = new Map();
    held.set(ctx.store, byName);
  }
  let s = byName.get(name);
  if (!s) {
    s = structuredClone(name === "alpha" ? ALPHA : DEFAULTS);
    byName.set(name, s);
  }
  return s;
}

const nextVersion = (v: string) => `v${Number(v.slice(1)) + 1}`;

// 画面の試験が「ほかの経路で先に変わった」を作るための口。`window.__mockTouchSettings` として install.ts が出す。
export function touchMockSettings(
  ctx: Pick<MockContext, "store">,
  name: string,
): void {
  const s = settingsOf(ctx, name);
  s.version = nextVersion(s.version);
}

export function settingsMock(
  ctx: MockContext,
): Pick<ApiClient, "settings" | "settingsUpdate"> {
  return {
    async settings(name) {
      await ctx.wait();
      ctx.wsOf(name);
      return structuredClone(settingsOf(ctx, name));
    },
    async settingsUpdate(name, req) {
      await ctx.wait();
      ctx.wsOf(name);
      const s = settingsOf(ctx, name);
      if (req.expected_version !== s.version)
        throw new ApiError("conflict", "設定が先に変わっている", 409);
      for (const v of [req.cycle_budget_usd, req.max_run_budget_usd]) {
        if (v != null && !(v > 0))
          throw new ApiError(
            "validation_failed",
            "上限は 0 より大きい数にしてください",
            400,
          );
      }
      const changed: string[] = [];
      if (req.auto_cycle != null) {
        s.auto_cycle = { default: false, enabled: req.auto_cycle };
        changed.push("auto_cycle");
      }
      if (req.cycle_budget_usd != null) {
        s.cycle_budget = amount(req.cycle_budget_usd, false);
        changed.push("cycle_budget_usd");
      }
      if (req.max_run_budget_usd != null) {
        s.max_run_budget = amount(req.max_run_budget_usd, false);
        changed.push("max_run_budget_usd");
      }
      s.version = nextVersion(s.version);
      return {
        changed,
        commit: { commit: "0000000", detail: null, outcome: "committed" },
        version: s.version,
      };
    },
  };
}
