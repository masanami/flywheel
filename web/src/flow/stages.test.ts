import { expect, test } from "vitest";
import type { TaskDelegate, TaskDelegateGraph } from "../api/types.gen.ts";
import { TICKET_GRAPH, TICKET_LIGHT_GRAPH } from "../mock/flowGraphs.ts";
import { graphProgress } from "./graphLayout.ts";
import { FLOW_STAGES, stageView, stagesOfSteps } from "./stages.ts";

// 本物の委譲の記録の並び: 「id:結果」（結果の無い最後のステップは実行中）。
function delegate(
  recs: string[],
  over: Partial<TaskDelegate> = {},
): TaskDelegate {
  return {
    definition: null,
    flow: "ticket",
    graph: TICKET_GRAPH,
    requested_kind: null,
    run_id: "R-1",
    state: "running",
    summary: "",
    steps: recs.map((r, n) => {
      const [step = "", outcome] = r.split(":");
      return {
        ai: false,
        attempt: 1,
        cost_unknown: false,
        cost_usd: null,
        effort: null,
        ended_at: null,
        findings_count: null,
        kind: "command",
        model: null,
        models_used: [],
        outcome: outcome ?? null,
        started_at: `2026-12-01T00:${String(n).padStart(2, "0")}:00.000Z`,
        state: outcome === undefined ? "running" : "finished",
        step,
      };
    }),
    ...over,
  };
}

test("段は 準備 → 実装 → 検査 → PR → レビュー → マージ の 6 つ", () => {
  expect([...FLOW_STAGES]).toEqual([
    "prepare",
    "implement",
    "check",
    "pr",
    "review",
    "merge",
  ]);
});

test("組み込みの ticket・ticket-light のステップは、どれも対応表のどこかの段に入る", () => {
  for (const g of [TICKET_GRAPH, TICKET_LIGHT_GRAPH]) {
    const s = stagesOfSteps(g);
    expect(s).not.toBeNull();
    for (const step of g.steps) expect(s?.get(step.id), step.id).toBeDefined();
  }
  const s = stagesOfSteps(TICKET_GRAPH);
  expect(s?.get("workspace")).toBe("prepare");
  expect(s?.get("self-review")).toBe("implement");
  expect(s?.get("quality")).toBe("check");
  expect(s?.get("ci")).toBe("pr");
  expect(s?.get("respond")).toBe("review");
  expect(s?.get("land")).toBe("merge");
  // 続ける待ち（review-continue）は、レビューの段（人の判断待ち review-human と同じ）に入る。
  expect(s?.get("review-continue")).toBe("review");
  expect(s?.get("review-human")).toBe("review");
});

test("対応表に無いステップは、定義の並びで直前のステップの段に入る（先頭なら直後のステップの段）", () => {
  const g: TaskDelegateGraph = {
    steps: [
      { id: "custom-start", kind: "command" },
      { id: "implement", kind: "llm" },
      { id: "security-scan", kind: "command" },
      { id: "quality", kind: "command" },
    ],
    transitions: [],
  };
  const s = stagesOfSteps(g);
  expect(s?.get("custom-start")).toBe("implement");
  expect(s?.get("security-scan")).toBe("implement");
  expect(s?.get("quality")).toBe("check");
});

test("対応表のステップが 1 つも無い定義は、段にまとめない", () => {
  const g: TaskDelegateGraph = {
    steps: [
      { id: "prepare", kind: "command" },
      { id: "build", kind: "llm" },
    ],
    transitions: [{ from: "prepare", outcome: "ok", to: "build" }],
  };
  expect(stagesOfSteps(g)).toBeNull();
  expect(stageView(g, graphProgress(delegate(["prepare:ok"]), g))).toBeNull();
});

test("段の図: 通った段・今いる段・通った道（戻った道を含む）を段の単位で出し、通っていない戻りの道は出さない", () => {
  const d = delegate([
    "resolve:ok",
    "integration-route:none",
    "analyze:ok",
    "workspace:created",
    "implement:pass",
    "self-review:clean",
    "commit:committed",
    "sync:current",
    "e2e-route:no",
    "quality:fail",
    "fix:pass",
    "self-review:clean",
    "commit:committed",
    "sync:current",
    "e2e-route:no",
    "quality",
  ]);
  const v = stageView(TICKET_GRAPH, graphProgress(d, TICKET_GRAPH));
  expect(v).not.toBeNull();
  if (v === null) return;
  expect(v.graph.steps.map((s) => s.id)).toEqual([...FLOW_STAGES]);
  expect(v.progress.current).toBe("check");
  expect([...v.progress.visited].sort()).toEqual(
    ["check", "implement", "prepare"].sort(),
  );
  for (const e of ["prepare>implement", "implement>check", "check>implement"])
    expect(v.progress.taken.has(e), e).toBe(true);
  const edges = v.graph.transitions.map((t) => `${t.from}>${t.to}`);
  // 進む道は通っていなくても出す
  for (const e of ["check>pr", "pr>review", "review>merge"])
    expect(edges, e).toContain(e);
  // 戻る道は通ったものだけ
  expect(edges).toContain("check>implement");
  expect(edges).not.toContain("pr>implement");
  expect(edges).not.toContain("merge>review");
  // 同じ組は 1 本
  expect(new Set(edges).size).toBe(edges.length);
  // 段の中のステップ（定義の並び）
  expect(v.members.get("check")).toEqual([
    "sync",
    "sync-resolve",
    "e2e-route",
    "e2e",
    "quality",
  ]);
});

test("失敗で終わった実行は、失敗したステップの段が失敗の段になる", () => {
  const d = delegate(["implement:pass", "self-review:incomplete"], {
    state: "failed",
  });
  const v = stageView(TICKET_GRAPH, graphProgress(d, TICKET_GRAPH));
  expect(v?.progress.failed).toBe("implement");
  expect(v?.progress.current).toBeNull();
});
