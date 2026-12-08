import type { TaskDelegate, TaskDelegateGraph } from "../api/types.gen.ts";

// タスクの委譲の実行が動いたフローの定義（delegate.graph）から、図の節点と線の置き場所を決める（#1694）。
// 並べ方は簡単なもの: 開始ステップから遷移を宣言順にたどり、戻る遷移（たどっている途中のステップへ戻るもの）を除いた
// 残りで「開始からいちばん長い道のり」の段数を列にする。いちばん長い道のりを 1 行目に置き、ほかは同じ列の下の行に置く。
// 戻る遷移は図の下を回して引く。外部の描画ライブラリは使わない。

export type Pt = [number, number];

export interface PlacedNode {
  id: string;
  kind: string;
  label: string;
  col: number;
  row: number;
  x: number; // 箱の左上
  y: number;
  w: number;
  h: number;
}

export interface PlacedEdge {
  from: string;
  to: string;
  back: boolean; // 戻る線（図の下を回す）
  points: Pt[];
}

export interface GraphLayout {
  nodes: PlacedNode[];
  edges: PlacedEdge[];
  width: number;
  height: number;
}

export const NODE_H = 30;
const ROW_GAP = 26;
const COL_GAP = 34;
const PAD = 12;
const MIN_W = 64;
const LANE = 6; // 下を回す線どうし・上を越す線どうしの間
const FONT = 12;

// 名前の幅の見積もり（等幅でない字体を測らずに、全角は 1 字、半角は 0.55 字とみなす）。
export function labelWidth(s: string): number {
  let w = 0;
  for (const ch of s)
    w += (ch.codePointAt(0) ?? 0) > 0x2e7f ? FONT : FONT * 0.55;
  return Math.max(MIN_W, Math.ceil(w) + 18);
}

// 同じ (from, to) の線は 1 本にまとめる（outcome が違っても行き先が同じなら同じ線）。
function pairs(g: TaskDelegateGraph): Array<[string, string]> {
  const seen = new Set<string>();
  const out: Array<[string, string]> = [];
  for (const t of g.transitions) {
    const k = `${t.from}>${t.to}`;
    if (seen.has(k)) continue;
    seen.add(k);
    out.push([t.from, t.to]);
  }
  return out;
}

// 戻る遷移（深さ優先でたどる途中のステップへ戻るもの・自分へ戻るもの）を見分ける。
function backEdges(ids: string[], adj: Map<string, string[]>): Set<string> {
  const back = new Set<string>();
  const state = new Map<string, 1 | 2>(); // 1: たどっている途中 2: たどり終えた
  const visit = (start: string) => {
    const stack: Array<{ id: string; i: number }> = [{ id: start, i: 0 }];
    state.set(start, 1);
    while (stack.length > 0) {
      const top = stack[stack.length - 1] as { id: string; i: number };
      const next = adj.get(top.id) ?? [];
      if (top.i >= next.length) {
        state.set(top.id, 2);
        stack.pop();
        continue;
      }
      const to = next[top.i++] as string;
      const s = state.get(to);
      if (s === 1) back.add(`${top.id}>${to}`);
      else if (s === undefined) {
        state.set(to, 1);
        stack.push({ id: to, i: 0 });
      }
    }
  };
  for (const id of ids) if (!state.has(id)) visit(id);
  return back;
}

export function layoutGraph(
  g: TaskDelegateGraph,
  label: (id: string) => string,
): GraphLayout {
  const ids = g.steps.map((s) => s.id);
  const order = new Map(ids.map((id, i) => [id, i]));
  const edges = pairs(g).filter(([a, b]) => order.has(a) && order.has(b));
  const adj = new Map<string, string[]>();
  for (const [a, b] of edges) adj.set(a, [...(adj.get(a) ?? []), b]);
  const back = backEdges(ids, adj);

  // 列: 戻る遷移を除いた道のりで、開始からいちばん長い段数。
  const preds = new Map<string, string[]>();
  for (const [a, b] of edges)
    if (!back.has(`${a}>${b}`)) preds.set(b, [...(preds.get(b) ?? []), a]);
  const col = new Map<string, number>();
  const colOf = (id: string, seen: Set<string>): number => {
    const known = col.get(id);
    if (known !== undefined) return known;
    if (seen.has(id)) return 0; // 戻る遷移を除いたので巡回は無いが、念のため
    seen.add(id);
    let c = 0;
    for (const p of preds.get(id) ?? []) c = Math.max(c, colOf(p, seen) + 1);
    col.set(id, c);
    return c;
  };
  for (const id of ids) colOf(id, new Set());

  // 1 行目: いちばん右の列のステップ（宣言順で先のもの）から、1 つ左の列の前のステップをたどった道のり。
  const row = new Map<string, number>();
  let end = ids[0];
  for (const id of ids)
    if ((col.get(id) ?? 0) > (col.get(end ?? "") ?? -1)) end = id;
  for (let cur = end; cur !== undefined; ) {
    row.set(cur, 0);
    const c = col.get(cur) ?? 0;
    cur = (preds.get(cur) ?? [])
      .filter((p) => (col.get(p) ?? 0) === c - 1)
      .sort((a, b) => (order.get(a) ?? 0) - (order.get(b) ?? 0))[0];
  }
  // ほかは、列ごとに宣言順で 2 行目から積む。
  const used = new Map<number, number>();
  for (const id of ids) {
    if (row.has(id)) continue;
    const c = col.get(id) ?? 0;
    const r = (used.get(c) ?? 0) + 1;
    used.set(c, r);
    row.set(id, r);
  }

  const cols = 1 + Math.max(0, ...ids.map((id) => col.get(id) ?? 0));
  const rows = 1 + Math.max(0, ...ids.map((id) => row.get(id) ?? 0));
  const colW = Array.from({ length: cols }, () => MIN_W);
  for (const id of ids) {
    const c = col.get(id) ?? 0;
    colW[c] = Math.max(colW[c] ?? MIN_W, labelWidth(label(id)));
  }
  const colX: number[] = [];
  let x = PAD;
  for (let c = 0; c < cols; c++) {
    colX.push(x);
    x += (colW[c] ?? MIN_W) + COL_GAP;
  }

  // 同じ行で列を飛ばす進む線は、上を越して引く。その分だけ上を空ける。
  const over = edges.filter(
    ([a, b]) =>
      !back.has(`${a}>${b}`) &&
      row.get(a) === row.get(b) &&
      (col.get(b) ?? 0) - (col.get(a) ?? 0) > 1,
  ).length;
  const top = PAD + (over > 0 ? LANE * (over + 1) : 0);
  const kindOf = new Map(g.steps.map((s) => [s.id, s.kind]));
  const nodes: PlacedNode[] = ids.map((id) => {
    const c = col.get(id) ?? 0;
    const r = row.get(id) ?? 0;
    const w = labelWidth(label(id));
    return {
      id,
      kind: kindOf.get(id) ?? "",
      label: label(id),
      col: c,
      row: r,
      x: (colX[c] ?? PAD) + ((colW[c] ?? w) - w) / 2,
      y: top + r * (NODE_H + ROW_GAP),
      w,
      h: NODE_H,
    };
  });
  const at = new Map(nodes.map((n) => [n.id, n]));
  const bottom = top + rows * (NODE_H + ROW_GAP) - ROW_GAP;

  let overLane = 0;
  let underLane = 0;
  const placed: PlacedEdge[] = edges.map(([a, b]) => {
    const s = at.get(a) as PlacedNode;
    const t = at.get(b) as PlacedNode;
    const isBack = back.has(`${a}>${b}`) || t.col <= s.col;
    if (isBack) {
      // 図の下を回す: 元の箱の下から出て、下の通り道を通り、先の箱の下へ入る。
      underLane++;
      const y = bottom + LANE * underLane + 4;
      const sx = s.x + s.w / 2 + 8;
      const tx = t.x + t.w / 2 - 8;
      return {
        from: a,
        to: b,
        back: true,
        points: [
          [sx, s.y + s.h],
          [sx, y],
          [tx, y],
          [tx, t.y + t.h],
        ],
      };
    }
    const sy = s.y + s.h / 2;
    const ty = t.y + t.h / 2;
    if (s.row === t.row && t.col - s.col === 1)
      return {
        from: a,
        to: b,
        back: false,
        points: [
          [s.x + s.w, sy],
          [t.x, ty],
        ],
      };
    if (s.row === t.row) {
      // 同じ行で列を飛ばす: 箱の上を越す。
      overLane++;
      const y = s.y - LANE * overLane;
      return {
        from: a,
        to: b,
        back: false,
        points: [
          [s.x + s.w / 2, s.y],
          [s.x + s.w / 2, y],
          [t.x + t.w / 2, y],
          [t.x + t.w / 2, t.y],
        ],
      };
    }
    // 別の行へ: 元の列のすぐ右の隙間で縦に折れる。
    const gx = (colX[s.col] ?? 0) + (colW[s.col] ?? 0) + COL_GAP / 2;
    return {
      from: a,
      to: b,
      back: false,
      points: [
        [s.x + s.w, sy],
        [gx, sy],
        [gx, ty],
        [t.x, ty],
      ],
    };
  });

  return {
    nodes,
    edges: placed,
    width: x - COL_GAP + PAD,
    height: bottom + LANE * (underLane + 1) + 4 + PAD,
  };
}

// 実行の記録のステップを図へ重ねた結果。
export interface GraphProgress {
  visited: Set<string>; // 通ったステップ
  taken: Set<string>; // 通った線（"from>to"）
  current: string | null; // いまのステップ
  failed: string | null; // 失敗で終わったステップ
}

// 始まった順に並べた steps。
export function orderedSteps(d: TaskDelegate): TaskDelegate["steps"] {
  return d.steps
    .map((s, i) => ({ s, i }))
    .sort(
      (a, b) =>
        (Date.parse(a.s.started_at) || 0) - (Date.parse(b.s.started_at) || 0) ||
        a.i - b.i,
    )
    .map((x) => x.s);
}

// 実行の記録（steps）を定義の図へ重ねる。待つステップ（gate）は steps に行を持たないので、
// 前後のステップの間に 1 つだけ待つステップを挟めるならそれを通ったとみなす。
// 待っている間（state が waiting）は、最後のステップがその結果で向かう待つステップを「いま」にする。
export function graphProgress(
  d: TaskDelegate,
  g: TaskDelegateGraph,
): GraphProgress {
  const kind = new Map(g.steps.map((s) => [s.id, s.kind]));
  const has = (a: string, b: string) =>
    g.transitions.some((t) => t.from === a && t.to === b);
  const visited = new Set<string>();
  const taken = new Set<string>();
  const recs = orderedSteps(d).filter((s) => kind.has(s.step));
  let prev: string | undefined;
  for (const s of recs) {
    visited.add(s.step);
    if (prev !== undefined && prev !== s.step) {
      if (has(prev, s.step)) taken.add(`${prev}>${s.step}`);
      else {
        const p = prev;
        const gate = g.steps.find(
          (x) => x.kind === "gate" && has(p, x.id) && has(x.id, s.step),
        );
        if (gate !== undefined) {
          visited.add(gate.id);
          taken.add(`${p}>${gate.id}`);
          taken.add(`${gate.id}>${s.step}`);
        }
      }
    }
    prev = s.step;
  }
  const last = recs[recs.length - 1];
  let current: string | null = null;
  let failed: string | null = null;
  if (d.state === "running") current = last?.step ?? null;
  else if (d.state === "failed") failed = last?.step ?? null;
  else if (d.state === "waiting" && last !== undefined) {
    const gate = g.transitions.find(
      (t) =>
        t.from === last.step &&
        t.outcome === last.outcome &&
        kind.get(t.to) === "gate",
    )?.to;
    if (gate !== undefined) {
      visited.add(gate);
      taken.add(`${last.step}>${gate}`);
      current = gate;
    } else current = last.step;
  }
  return { visited, taken, current, failed };
}
