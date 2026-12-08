// サイクルの口の偽の応答。サイクルを止める指示（POST …/cycle/stop）と、サイクルの様子に足す値（running・costs・sides・shared_budget）。
// 開発時の mock モードとブラウザの試験だけが使う。

import type { ApiClient, CycleSideCode } from "../api/client.ts";
import type {
  CycleRunning,
  CycleScreen,
  CycleSideState,
} from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

// 止める指示を出した「エージェント:側」（ブラウザ内だけの偽の状態。偽のストアごとに持つ）。
const stops = new WeakMap<object, Set<string>>();
const stopsOf = (ctx: MockContext): Set<string> => {
  let s = stops.get(ctx.store);
  if (!s) {
    s = new Set();
    stops.set(ctx.store, s);
  }
  return s;
};
const SIDES: CycleSideCode[] = ["plan", "exec", "retro"];

const at = (minutesAgo: number) =>
  new Date(Date.now() - minutesAgo * 60_000).toISOString();

/** 実行の側の、走っているサイクルの中身と、対象のサイクルの費用の内訳（分ける前の形のまま）。 */
function execExtras(
  ctx: MockContext,
  name: string,
): Pick<CycleScreen, "costs" | "running"> {
  if (name !== "alpha") {
    const w = ctx.wsOf(name);
    return {
      running:
        w.cycle.state === "running"
          ? {
              active_runs: 0,
              budget_usd: 20,
              max_parallel_runs: 3,
              rounds: 1,
              spent_usd: 0,
              started_at: at(0),
              stop_requested: false,
              trigger: "ui",
              watching: [],
            }
          : null,
      costs: [],
    };
  }
  const state = ctx.wsOf(name).cycle.state;
  return {
    running:
      state === "running"
        ? {
            active_runs: 2,
            budget_usd: 20,
            max_parallel_runs: 3,
            rounds: 4,
            spent_usd: 6.5,
            started_at: at(12),
            stop_requested: stopsOf(ctx).has(`${name}:exec`),
            trigger: "ui",
            watching: [
              {
                challenge_id: "C-11",
                run_started_at: at(8),
                spent_usd: 2.25,
                state: "working",
                task_id: "T-1",
                title: "入力の名前をそろえる",
              },
              {
                challenge_id: "C-12",
                run_started_at: at(5),
                spent_usd: 1.1,
                state: "verifying",
                task_id: null,
                title: "長い説明の切り詰め方を決める",
              },
            ],
          }
        : null,
    costs: [
      { cost_usd: 1.5, kind: "judgment", role: "J2" },
      { cost_usd: 5, kind: "delegate", role: null },
    ],
  };
}

/** alpha が走っている間だけ、計画の側と振り返りの側も走っている形にする（どの側の行にも止めるボタンを見せるため）。 */
function otherRunning(
  ctx: MockContext,
  name: string,
  side: "plan" | "retro",
): CycleRunning {
  return {
    active_runs: 0,
    budget_usd: 20,
    max_parallel_runs: 3,
    rounds: 2,
    spent_usd: side === "plan" ? 1.25 : 0.75,
    started_at: at(3),
    stop_requested: stopsOf(ctx).has(`${name}:${side}`),
    trigger: "ui",
    watching: [],
  };
}

function runningSides(ctx: MockContext, name: string): CycleSideCode[] {
  if (ctx.wsOf(name).cycle.state !== "running") return [];
  return name === "alpha" ? SIDES : ["exec"];
}

/** サイクルの様子（CycleStatus の欄）に足す値。トップの running は実行の側の値（本物と同じ）。 */
export function cycleScreenExtras(
  ctx: MockContext,
  name: string,
): Pick<CycleScreen, "costs" | "running" | "sides" | "shared_budget"> {
  const { costs, running } = execExtras(ctx, name);
  const live = runningSides(ctx, name);
  const c = ctx.wsOf(name).cycle;
  const sides: CycleSideState[] = SIDES.map((side) => {
    const r =
      side === "exec"
        ? running
        : live.includes(side)
          ? otherRunning(ctx, name, side)
          : null;
    const ended = side === "exec" && c.last_ended_at !== null;
    return {
      last_end_reason: ended ? (c.last_end_reason ?? "settled") : null,
      last_ended_at: ended ? c.last_ended_at : null,
      last_result: ended ? c.last_result : null,
      last_spent_usd: ended ? 3.2 : 0,
      last_started_at: side === "exec" ? c.last_started_at : null,
      running: r,
      side,
      state: r ? "running" : "idle",
    };
  });
  const spent = sides.reduce((a, s) => a + (s.running?.spent_usd ?? 0), 0);
  return {
    costs,
    running,
    sides,
    shared_budget: {
      halted_by: null,
      limit_usd: 300,
      reserved_usd: live.length > 0 ? 0.5 : 0,
      spent_usd: spent,
    },
  };
}

export function cycleMock(ctx: MockContext): Pick<ApiClient, "cycleStop"> {
  return {
    async cycleStop(name, side) {
      await ctx.wait();
      const targets = runningSides(ctx, name).filter(
        (s) => side === undefined || s === side,
      );
      const running = targets.length > 0;
      if (running) {
        const w = ctx.wsOf(name);
        // 振り返りの側だけを止めるときは、実行の側の状態（w.cycle）を変えない。
        if (side !== "retro" && w.cycle.scope?.selected.length) {
          w.cycle.state = "idle";
          w.cycle.last_end_reason = "stopped";
          w.cycle.last_ended_at = at(0);
          ctx.store.emit(name);
        } else for (const s of targets) stopsOf(ctx).add(`${name}:${s}`);
      }
      return { cycle_id: running ? "Y-1" : null, requested: running, running };
    },
  };
}
