import { expect, it } from "vitest";
import type { FlowDetailResponse } from "../../api/types.gen.ts";
import ticketDetail from "../../mock/fixtures/flow-detail-impl-heavy.json" with {
  type: "json",
};
import { layoutDetail } from "./detailGraph.ts";
import { edgesOf } from "./detailModel.ts";

// グラフの置き場所。ステップの名前は決め打ちにせず、実物の定義の材料から取る。

const real = ticketDetail as unknown as FlowDetailResponse;
const place = (d: FlowDetailResponse) => {
  const kinds = new Map(d.steps.map((s) => [s.id, s.kind]));
  return layoutDetail(
    d.steps.map((s) => s.id),
    (id) => kinds.get(id) ?? "",
    edgesOf(d),
  );
};

it("すべてのステップを 1 つずつ、図の中に置く（畳まない）", () => {
  const l = place(real);
  expect(l.nodes.map((n) => n.id).sort()).toEqual(
    real.steps.map((s) => s.id).sort(),
  );
  for (const n of l.nodes) {
    expect(n.x).toBeGreaterThanOrEqual(0);
    expect(n.y).toBeGreaterThanOrEqual(0);
    expect(n.x + n.w).toBeLessThanOrEqual(l.width);
    expect(n.y + n.h).toBeLessThanOrEqual(l.height);
  }
});

it("ノードどうしは重ならない", () => {
  const l = place(real);
  for (const [i, a] of l.nodes.entries())
    for (const b of l.nodes.slice(i + 1)) {
      const apart =
        a.x + a.w <= b.x ||
        b.x + b.w <= a.x ||
        a.y + a.h <= b.y ||
        b.y + b.h <= a.y;
      expect(apart, `${a.id} と ${b.id}`).toBe(true);
    }
});

it("進む矢印は上から下へ、戻る矢印は下から上へ向かい、線はすべて図の中を通る", () => {
  const l = place(real);
  const at = new Map(l.nodes.map((n) => [n.id, n]));
  for (const e of l.edges) {
    const a = at.get(e.from);
    const b = at.get(e.to);
    expect(a && b).toBeTruthy();
    if (e.from !== e.to && a && b) expect(e.back).toBe(b.rank <= a.rank);
    for (const [x, y] of e.points) {
      expect(x).toBeGreaterThanOrEqual(0);
      expect(x).toBeLessThanOrEqual(l.width);
      expect(y).toBeGreaterThanOrEqual(0);
      expect(y).toBeLessThanOrEqual(l.height);
    }
  }
});

it("ステップの数が増えると、図は縦に伸びる（欄の中で縦に送る）", () => {
  const l = place(real);
  const few = place({ ...real, steps: real.steps.slice(0, 3) });
  expect(l.height).toBeGreaterThan(few.height);
  expect(l.height).toBeGreaterThan(1000);
});

it("行き先が goto の上限つきの遷移は、上限を持つ辺になり、上限が尽きたときの行き先は別の種類の辺になる", () => {
  const edges = edgesOf(real);
  const loops = edges.filter((e) => e.limit !== null);
  expect(loops.length).toBeGreaterThan(0);
  const limits = new Map(real.limits.map((l) => [l.name, l.value]));
  for (const e of loops)
    expect(e.limit?.value).toBe(limits.get(e.limit?.name ?? ""));
  expect(edges.some((e) => e.kind === "exhausted")).toBe(true);
  // 失敗・終わりへの遷移は辺にしない
  const ids = new Set(real.steps.map((s) => s.id));
  for (const e of edges) {
    expect(ids.has(e.from)).toBe(true);
    expect(ids.has(e.to)).toBe(true);
  }
});
