import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { Task, TaskDelegate } from "../api/types.gen.ts";
import { path, EDGES, TaskFlowList, edgeGeometry } from "./TaskFlow.tsx";

afterEach(cleanup);

// 本物の委譲の記録の並び: ステップの state は running / finished、待ちのステップ（review など）は steps に行を持たない。
function delegate(
  steps: string[],
  over: Partial<TaskDelegate> = {},
): TaskDelegate {
  return {
    definition: null,
    flow: "ticket",
    requested_kind: null,
    run_id: "R-1",
    state: "running",
    summary: "",
    steps: steps.map((step, n) => ({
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
      outcome: null,
      started_at: `2026-12-01T00:${String(n).padStart(2, "0")}:00.000Z`,
      state: "finished",
      step,
    })),
    ...over,
  };
}

function task(d: TaskDelegate): Task {
  return { id: "T-1", title: "題名", delegate: d } as Task;
}

test("CI の次に完了確認が来たら、steps に行の無いレビューを間に補う", () => {
  expect(path(delegate(["quality", "publish", "ci", "land"]))).toEqual([
    "quality",
    "publish",
    "ci",
    "review",
    "land",
  ]);
});

test("CI の次に指摘対応が来たら、間にレビューを補う", () => {
  expect(path(delegate(["publish", "ci", "respond"]))).toEqual([
    "publish",
    "ci",
    "review",
    "respond",
  ]);
});

test("指摘対応の後に完了確認、完了確認の後に指摘対応が来ても、間にレビューを補う", () => {
  expect(path(delegate(["ci", "respond", "land", "respond"]))).toEqual([
    "ci",
    "review",
    "respond",
    "review",
    "land",
    "review",
    "respond",
  ]);
});

test("レビュー待ち（waiting と requested_kind review）の間は、レビューが今いるステップになる", () => {
  const d = delegate(["publish", "ci"], {
    state: "waiting",
    requested_kind: "review",
  });
  expect(path(d)).toEqual(["publish", "ci", "review"]);
});

test("指摘対応の後にレビュー待ちになったら、末尾にレビューが付く", () => {
  const d = delegate(["ci", "respond"], {
    state: "waiting",
    requested_kind: "review",
  });
  expect(path(d)).toEqual(["ci", "review", "respond", "review"]);
});

test("実行中・別の待ちなら、レビューは補わない", () => {
  expect(path(delegate(["publish", "ci"]))).toEqual(["publish", "ci"]);
  expect(
    path(
      delegate(["publish", "ci"], {
        state: "waiting",
        requested_kind: "answer",
      }),
    ),
  ).toEqual(["publish", "ci"]);
});

test("線の表は本物の遷移にそろう", () => {
  const has = (a: string, b: string) =>
    EDGES.some(([x, y]) => x === a && y === b);
  for (const [a, b] of [
    ["respond", "quality"],
    ["land", "review"],
    ["implement", "fix"],
  ] as const)
    expect(has(a, b), `${a}>${b}`).toBe(true);
  for (const [a, b] of [
    ["fix", "implement"],
    ["fix", "ci"],
  ] as const)
    expect(has(a, b), `${a}>${b}`).toBe(false);
});

test("線は箱の縁で止まり、往復の組は別の座標を通る", () => {
  const g = edgeGeometry("quality", "publish");
  // 品質検査の箱の右縁・PR作成の箱の左縁（箱の幅 92）
  expect(g.points[0]?.[0]).toBeCloseTo(10 + 116 + 92, 5);
  expect(g.points[g.points.length - 1]?.[0]).toBeCloseTo(10 + 232, 5);

  const go = edgeGeometry("review", "respond");
  const back = edgeGeometry("respond", "review");
  expect(go.points[0]?.[0]).not.toBeCloseTo(back.points[1]?.[0] ?? 0, 5);
  expect(go.points[0]?.[0]).not.toBeCloseTo(back.points[0]?.[0] ?? 0, 5);
  const gl = edgeGeometry("review", "land");
  const lb = edgeGeometry("land", "review");
  expect(gl.points[0]?.[1]).not.toBeCloseTo(lb.points[0]?.[1] ?? 0, 5);
});

test("右端の節点が viewBox の内に収まる", () => {
  render(<TaskFlowList tasks={[task(delegate(["quality", "ci"]))]} />);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  const svg = screen.getByTestId("task-flow-diagram");
  const w = Number(svg.getAttribute("viewBox")?.split(" ")[2]);
  const rects = [...svg.querySelectorAll("rect")];
  const maxRight = Math.max(
    ...rects.map(
      (r) => Number(r.getAttribute("x")) + Number(r.getAttribute("width")),
    ),
  );
  expect(maxRight).toBeLessThanOrEqual(w);
});

test("aria-label に今いるステップが入る", () => {
  render(<TaskFlowList tasks={[task(delegate(["quality", "ci"]))]} />);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  expect(
    screen.getByTestId("task-flow-diagram").getAttribute("aria-label"),
  ).toBe("タスクのフローの図。今いるステップ: CI");
});

test("写せるステップが 0 件なら図の代わりに「まだ始まっていません」を出す", () => {
  render(<TaskFlowList tasks={[task(delegate(["resolve", "workspace"]))]} />);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  expect(screen.queryByTestId("task-flow-diagram")).toBeNull();
  expect(screen.getByTestId("task-flow-body").textContent).toBe(
    "まだ始まっていません",
  );
});
