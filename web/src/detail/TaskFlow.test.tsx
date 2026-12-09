import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type {
  Task,
  TaskDelegate,
  TaskDelegateGraph,
} from "../api/types.gen.ts";
import { graphProgress, layoutGraph } from "../flow/graphLayout.ts";
import { TICKET_GRAPH, TICKET_LIGHT_GRAPH } from "../mock/flowGraphs.ts";
import { TaskRows } from "./TaskRows.tsx";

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
    <TaskRows
      nodes={tasks.map((t) => ({
        key: t.id,
        id: t.id,
        title: t.title,
        depends_on: [],
        phase: "running",
      }))}
      tasks={tasks}
      taskHref={(id) => `#/t/${id}`}
    />,
  );
}

// 段の図の段を押して、その段の細かいステップの図を開く。
function openStage(stage: string) {
  const g = screen
    .getByTestId("task-flow-stages")
    .querySelector(`[data-stage="${stage}"]`);
  if (g === null) throw new Error(`段 ${stage} が無い`);
  fireEvent.click(g);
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
  openStage("implement");
  const stages = screen.getByTestId("task-flow-stages");
  const svg = screen.getByTestId("task-flow-diagram");
  const legend = screen.getByTestId("task-flow-legend");
  const painted = [
    ...stages.querySelectorAll<SVGElement>("rect, polyline, text"),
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
  expect(stages.outerHTML + svg.outerHTML + legend.outerHTML).not.toMatch(
    /#[0-9a-fA-F]{3,6}\b/,
  );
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
  // 段の図: 今いる段（実装）は橙の 3px、通った段（準備）は濃い灰
  const stages = screen.getByTestId("task-flow-stages");
  const nowStage = stages.querySelector<SVGElement>(
    '[data-stage="implement"] rect',
  );
  expect(nowStage?.style.stroke).toBe("var(--flow-current-stroke)");
  expect(nowStage?.getAttribute("stroke-width")).toBe("3");
  expect(
    stages.querySelector<SVGElement>('[data-stage="prepare"] rect')?.style
      .stroke,
  ).toBe("var(--flow-visited-stroke)");
  openStage("prepare");
  const prep = screen.getByTestId("task-flow-diagram");
  const visited = prep.querySelector<SVGElement>('[data-step="analyze"] rect');
  expect(visited?.style.stroke).toBe("var(--flow-visited-stroke)");
  expect(visited?.getAttribute("stroke-width")).toBe("1.5");
  const taken = [...prep.querySelectorAll('polyline[data-taken="true"]')];
  const rest = [...prep.querySelectorAll('polyline[data-taken="false"]')];
  openStage("implement");
  const svg = screen.getByTestId("task-flow-diagram");
  const now = svg.querySelector('[data-step="implement"]');
  const rect = now?.querySelector<SVGElement>("rect");
  const text = now?.querySelector<SVGElement>("text");
  expect(rect?.style.stroke).toBe("var(--flow-current-stroke)");
  expect(rect?.getAttribute("stroke-width")).toBe("3");
  expect(text?.style.fill).toBe("var(--flow-current-text)");
  expect(text?.getAttribute("font-weight")).toBe("700");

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

// #1458 の決定 9: 図は段にまとめ、ふだんは段の図だけ。細かいステップは段を押したときだけ出す。
test("段にまとめられる定義は、開くと段の図が出て、細かいステップの図は段を押すまで出ない", () => {
  renderTree([
    task(
      delegate([
        "resolve:ok",
        "integration-route:none",
        "analyze:ok",
        "workspace:created",
        "implement:pass",
        "self-review:clean",
        "commit:committed",
        "sync:current",
        "e2e-route:no",
        "quality",
      ]),
    ),
  ]);
  fireEvent.click(screen.getByTestId("task-flow-toggle"));
  const stages = screen.getByTestId("task-flow-stages");
  expect(
    [...stages.querySelectorAll("[data-stage]")].map((n) =>
      n.getAttribute("data-node"),
    ),
  ).toEqual(["準備", "実装", "検査", "PR", "レビュー", "マージ"]);
  expect(
    stages.querySelector('[data-stage="check"]')?.getAttribute("data-current"),
  ).toBe("true");
  expect(stages.getAttribute("aria-label")).toBe(
    "タスクのフローの段の図。今いる段: 検査",
  );
  expect(screen.queryByTestId("task-flow-diagram")).toBeNull();
  openStage("check");
  const d = screen.getByTestId("task-flow-diagram");
  expect(d.getAttribute("data-stage")).toBe("check");
  expect(
    [...d.querySelectorAll("[data-step]")].map((n) =>
      n.getAttribute("data-step"),
    ),
  ).toEqual(["sync", "sync-resolve", "e2e-route", "e2e", "quality"]);
  expect(
    d.querySelector('[data-step="quality"]')?.getAttribute("data-current"),
  ).toBe("true");
  expect(
    stages.querySelector('[data-stage="check"]')?.getAttribute("aria-expanded"),
  ).toBe("true");
  // もう一度押すと閉じる
  openStage("check");
  expect(screen.queryByTestId("task-flow-diagram")).toBeNull();
});

test("タスクの行: 番号・題名・区分の札・依存先が 1 行に並び、「詳細」でタスクの詳細へ移れる", () => {
  render(
    <TaskRows
      nodes={[
        { key: "a", id: "T-1", title: "土台", depends_on: [], phase: "done" },
        {
          key: "b",
          id: "T-2",
          title: "枠の共有",
          depends_on: ["a"],
          phase: "running",
          progress: "working",
        },
        {
          key: "c",
          id: null,
          title: "まだ id の無いタスク",
          depends_on: [],
          phase: "next",
        },
      ]}
      tasks={[]}
      taskHref={(id) => `#/t/${id}`}
    />,
  );
  const rows = screen.getAllByTestId("task-row");
  expect(rows).toHaveLength(3);
  expect(rows[0]).toHaveAttribute("data-phase", "done");
  expect(rows[1]).toHaveTextContent("T-2");
  expect(rows[1]).toHaveTextContent("枠の共有");
  expect(rows[1]?.querySelector(".tag")).toHaveTextContent("着手済み");
  expect(rows[1]).toHaveTextContent("進行中");
  expect(rows[1]).toHaveTextContent("依存: T-1");
  const links = screen.getAllByTestId("task-row-link");
  expect(links).toHaveLength(2);
  expect(links[1]).toHaveAttribute("href", "#/t/T-2");
  expect(links[1]).toHaveTextContent("詳細");
  // 委譲の記録が無いタスクには ▸ を出さない
  expect(screen.queryByTestId("task-flow-toggle")).toBeNull();
});
