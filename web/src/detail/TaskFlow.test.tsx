import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { Task, TaskDelegate } from "../api/types.gen.ts";
import { TaskTree } from "../tree/TaskTree.tsx";
import { path, EDGES, edgeGeometry, taskFlowExpand } from "./TaskFlow.tsx";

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

function task(d: TaskDelegate | null, id = "T-1"): Task {
  return { id, title: `題名 ${id}`, delegate: d } as Task;
}

// 詳細の TreeView と同じく、TaskTree に taskFlowExpand を渡して出す。
function renderTree(tasks: Task[]) {
  return render(
    <TaskTree
      tasks={tasks.map((t) => ({
        key: t.id,
        id: t.id,
        title: t.title,
        depends_on: [],
        phase: "running",
      }))}
      expand={taskFlowExpand(tasks)}
    />,
  );
}

test("CI の次にマージが来たら、steps に行の無いレビューを間に補う", () => {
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

test("指摘対応の後にマージ、マージの後に指摘対応が来ても、間にレビューを補う", () => {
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
  renderTree([task(delegate(["quality", "ci"]))]);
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
  renderTree([task(delegate(["quality", "ci"]))]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  expect(
    screen.getByTestId("task-flow-diagram").getAttribute("aria-label"),
  ).toBe("タスクのフローの図。今いるステップ: CI");
});

test("写せるステップが 0 件なら図の代わりに「まだ始まっていません」を出す", () => {
  renderTree([task(delegate(["resolve", "workspace"]))]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  expect(screen.queryByTestId("task-flow-diagram")).toBeNull();
  expect(screen.getByTestId("task-flow-body").textContent).toBe(
    "まだ始まっていません",
  );
});

test("図の節点に「完了確認」は出ず、「マージ」が出る", () => {
  renderTree([task(delegate(["quality", "ci"]))]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  const svg = screen.getByTestId("task-flow-diagram");
  expect(svg.querySelector('[data-node="マージ"]')).not.toBeNull();
  expect(svg.querySelector('[data-node="完了確認"]')).toBeNull();
  expect(svg.textContent).not.toContain("完了確認");
});

test("タスクの名前は 1 回だけ出て、開いても増えず、開けるのは 1 つだけ", () => {
  renderTree([
    task(delegate(["quality", "ci"]), "T-1"),
    task(delegate(["implement"]), "T-2"),
  ]);
  expect(screen.getAllByText("題名 T-1")).toHaveLength(1);
  const [t1, t2] = screen.getAllByTestId("task-flow-toggle") as HTMLElement[];
  fireEvent.click(t1 as HTMLElement);
  expect(screen.getAllByText("題名 T-1")).toHaveLength(1);
  expect(screen.getAllByTestId("task-flow-diagram")).toHaveLength(1);
  expect(screen.getByTestId("task-flow-body")).toHaveAttribute(
    "data-task",
    "T-1",
  );
  fireEvent.click(t2 as HTMLElement);
  expect(screen.getAllByTestId("task-flow-diagram")).toHaveLength(1);
  expect(screen.getByTestId("task-flow-body")).toHaveAttribute(
    "data-task",
    "T-2",
  );
  fireEvent.click(t2 as HTMLElement);
  expect(screen.queryByTestId("task-flow-body")).toBeNull();
});

test("委譲の記録の無い・steps が 0 件のタスクには ▶ を出さない", () => {
  renderTree([
    task(null, "T-1"),
    task(delegate([]), "T-2"),
    task(delegate(["implement"]), "T-3"),
  ]);
  const toggles = screen.getAllByTestId("task-flow-toggle");
  expect(toggles).toHaveLength(1);
  expect(toggles[0]).toHaveAttribute("data-task", "T-3");
  expect(toggles[0]).toHaveTextContent("▶");
});
