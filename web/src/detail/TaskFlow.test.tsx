import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type {
  Task,
  TaskDelegate,
  TaskDelegateGraph,
} from "../api/types.gen.ts";
import { graphProgress, layoutGraph } from "../flow/graphLayout.ts";
import { TICKET_GRAPH, TICKET_LIGHT_GRAPH } from "../mock/flowGraphs.ts";
import { TaskTree } from "../tree/TaskTree.tsx";
import { taskFlowExpand } from "./TaskFlow.tsx";

afterEach(cleanup);

// 本物の委譲の記録の並び: 「id:結果」（結果の無い最後のステップは実行中）。待つステップ（gate）は steps に行を持たない。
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

function task(d: TaskDelegate | null, id = "T-1"): Task {
  return { id, title: `題名 ${id}`, delegate: d } as Task;
}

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

const label = (id: string) => id;

test("図の節点は定義のステップそのもので、ticket と ticket-light で形が違う", () => {
  const full = layoutGraph(TICKET_GRAPH, label).nodes.map((n) => n.id);
  const light = layoutGraph(TICKET_LIGHT_GRAPH, label).nodes.map((n) => n.id);
  expect(full).toContain("analyze");
  expect(full).toContain("e2e");
  expect(full).not.toContain("branch");
  expect(light).toContain("branch");
  expect(light).not.toContain("analyze");
  expect(light).not.toContain("e2e");
  expect(full).toHaveLength(TICKET_GRAPH.steps.length);
});

test("主な流れは 1 行目に左から右へ並び、戻る遷移は下を回す線になる", () => {
  const l = layoutGraph(TICKET_GRAPH, label);
  const at = new Map(l.nodes.map((n) => [n.id, n]));
  const main = [
    "resolve",
    "implement",
    "self-review",
    "commit",
    "quality",
    "publish",
    "ci",
    "review",
  ];
  for (const id of main) expect(at.get(id)?.row, id).toBe(0);
  for (let i = 1; i < main.length; i++)
    expect(at.get(main[i] as string)?.col ?? 0, main[i]).toBeGreaterThan(
      at.get(main[i - 1] as string)?.col ?? 0,
    );
  const back = l.edges.find((e) => e.from === "land" && e.to === "review");
  expect(back?.back).toBe(true);
  // 下を回す線は、どの箱よりも下を通る
  const bottom = Math.max(...l.nodes.map((n) => n.y + n.h));
  expect(Math.max(...(back?.points.map((p) => p[1]) ?? [0]))).toBeGreaterThan(
    bottom,
  );
  // 箱は図の中に収まり、重ならない
  for (const n of l.nodes) {
    expect(n.x + n.w).toBeLessThanOrEqual(l.width);
    expect(n.y + n.h).toBeLessThanOrEqual(l.height);
  }
  const cells = new Set(l.nodes.map((n) => `${n.col},${n.row}`));
  expect(cells.size).toBe(l.nodes.length);
});

test("同じ行き先の遷移は 1 本の線にまとめる", () => {
  const g: TaskDelegateGraph = {
    steps: [
      { id: "a", kind: "command" },
      { id: "b", kind: "command" },
    ],
    transitions: [
      { from: "a", outcome: "ok", to: "b" },
      { from: "a", outcome: "skip", to: "b" },
    ],
  };
  expect(layoutGraph(g, label).edges).toHaveLength(1);
});

test("通った線: 記録の前後をつなぎ、steps に行の無い待つステップ（レビュー）を間に挟む", () => {
  const d = delegate([
    "quality:pass",
    "publish:opened",
    "ci:green",
    "linux-ci:not_needed",
    "respond:pushed",
    "quality",
  ]);
  const p = graphProgress(d, TICKET_GRAPH);
  for (const e of [
    "quality>publish",
    "publish>ci",
    "ci>linux-ci",
    "linux-ci>review",
    "review>respond",
    "respond>quality",
  ])
    expect(p.taken.has(e), e).toBe(true);
  expect(p.visited.has("review")).toBe(true);
  expect(p.current).toBe("quality");
  expect(p.failed).toBeNull();
});

test("待っている間は、最後のステップの結果が向かう待つステップが「いま」になる", () => {
  const review = graphProgress(
    delegate(["ci:green", "linux-ci:passed"], { state: "waiting" }),
    TICKET_GRAPH,
  );
  expect(review.current).toBe("review");
  expect(review.taken.has("linux-ci>review")).toBe(true);
  const deviation = graphProgress(
    delegate(["implement:deviation"], { state: "waiting" }),
    TICKET_GRAPH,
  );
  expect(deviation.current).toBe("design-deviation");
});

test("失敗で終わった実行は、最後のステップを失敗にし、「いま」は無い", () => {
  const p = graphProgress(
    delegate(["implement:pass", "self-review:incomplete"], {
      state: "failed",
    }),
    TICKET_GRAPH,
  );
  expect(p.failed).toBe("self-review");
  expect(p.current).toBeNull();
});

test("どのフローでも、定義の graph があれば図が出て、いまのステップが強調される", () => {
  const custom: TaskDelegateGraph = {
    steps: [
      { id: "prepare", kind: "command" },
      { id: "build", kind: "llm" },
      { id: "verify", kind: "command" },
    ],
    transitions: [
      { from: "prepare", outcome: "ok", to: "build" },
      { from: "build", outcome: "pass", to: "verify" },
      { from: "verify", outcome: "fail", to: "build" },
    ],
  };
  renderTree([
    task(
      delegate(["prepare:ok", "build"], { flow: "quick-build", graph: custom }),
    ),
  ]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  const svg = screen.getByTestId("task-flow-diagram");
  expect(svg.querySelectorAll("[data-step]")).toHaveLength(3);
  expect(
    svg.querySelector('[data-step="build"]')?.getAttribute("data-current"),
  ).toBe("true");
  expect(
    svg.querySelector('[data-step="prepare"]')?.getAttribute("data-state"),
  ).toBe("visited");
  expect(
    svg
      .querySelector('[data-edge="prepare>build"]')
      ?.getAttribute("data-taken"),
  ).toBe("true");
  expect(
    svg.querySelector('[data-edge="verify>build"]')?.getAttribute("data-back"),
  ).toBe("true");
  expect(svg.getAttribute("aria-label")).toBe(
    "タスクのフローの図。今いるステップ: build",
  );
  expect(screen.getByTestId("task-flow-legend")).toHaveTextContent("いま");
});

test("定義の graph が無い実行は、通ったステップが始まった順に 1 列で出る", () => {
  renderTree([
    task(delegate(["prepare:ok", "implement"], { flow: null, graph: null })),
  ]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  expect(screen.queryByTestId("task-flow-diagram")).toBeNull();
  const items = screen.getByTestId("task-flow-steps").querySelectorAll("li");
  expect([...items].map((li) => li.textContent)).toEqual(["prepare", "実装"]);
});

test("委譲の記録が無い・steps が 0 件のタスクには ▶ が出ない", () => {
  renderTree([task(null, "T-1"), task(delegate([]), "T-2")]);
  expect(screen.queryByTestId("task-flow-toggle")).toBeNull();
});

// #1735: 図の色は styles.css の変数（--flow-*）から取る。ダークの配色では変数が暗い背景に合う値へ替わる。
test("図の箱・線・文字・凡例の色は、直書きでなく --flow-* の変数を指す", () => {
  renderTree([task(delegate(["prepare:ok", "analyze:fail", "implement"]))]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  const svg = screen.getByTestId("task-flow-diagram");
  const legend = screen.getByTestId("task-flow-legend");
  const painted = [
    ...svg.querySelectorAll<SVGElement>("rect, polyline, text"),
    ...legend.querySelectorAll<HTMLElement>("[style]"),
  ];
  expect(painted.length).toBeGreaterThan(0);
  for (const el of painted) {
    const s = el.style;
    for (const v of [s.fill, s.stroke, s.color].filter((x) => x !== "")) {
      expect(v, el.outerHTML).toMatch(/^var\(--flow-[a-z-]+\)$/);
    }
    expect(s.fill || s.stroke || s.color, el.outerHTML).not.toBe("");
  }
  expect(svg.outerHTML + legend.outerHTML).not.toMatch(/#[0-9a-fA-F]{3,6}\b/);
});

// #1760: 試作（docs/features/screen-cleanup/prototype/v8.css の .v5-flow）に色を寄せる。
// 今いるステップは人の番の橙の 3px の枠、通った道は濃い灰の実線、まだの道は点線。
test("今いるステップは橙の 3px の枠と橙の太字、通った線は濃い灰の実線、まだの線は点線", () => {
  renderTree([
    task(
      delegate([
        "resolve:ok",
        "integration-route:none",
        "analyze:ok",
        "workspace:created",
        "implement",
      ]),
    ),
  ]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  const svg = screen.getByTestId("task-flow-diagram");
  const now = svg.querySelector('[data-step="implement"]');
  const rect = now?.querySelector<SVGElement>("rect");
  const text = now?.querySelector<SVGElement>("text");
  expect(rect?.style.stroke).toBe("var(--flow-current-stroke)");
  expect(rect?.getAttribute("stroke-width")).toBe("3");
  expect(text?.style.fill).toBe("var(--flow-current-text)");
  expect(text?.getAttribute("font-weight")).toBe("700");

  const visited = svg.querySelector<SVGElement>('[data-step="analyze"] rect');
  expect(visited?.style.stroke).toBe("var(--flow-visited-stroke)");
  expect(visited?.getAttribute("stroke-width")).toBe("1.5");

  const taken = [...svg.querySelectorAll('polyline[data-taken="true"]')];
  const rest = [...svg.querySelectorAll('polyline[data-taken="false"]')];
  expect(taken.length).toBeGreaterThan(0);
  expect(rest.length).toBeGreaterThan(0);
  for (const e of taken) {
    expect((e as SVGElement).style.stroke).toBe("var(--flow-visited-stroke)");
    expect(e.getAttribute("stroke-width")).toBe("2.2");
    expect(e.getAttribute("stroke-dasharray")).toBeNull();
  }
  for (const e of rest) {
    expect((e as SVGElement).style.stroke).toBe("var(--flow-idle-stroke)");
    expect(e.getAttribute("stroke-width")).toBe("1.5");
    expect(e.getAttribute("stroke-dasharray")).toBe("4 3");
  }
  expect(screen.getByTestId("task-flow-legend")).toHaveTextContent(
    "点線の線はまだ通っていない道",
  );
});
