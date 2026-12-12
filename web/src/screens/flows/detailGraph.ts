import type { DetailEdge } from "./detailModel.ts";

// フローの詳細のグラフの置き場所。上から下へ流し、ステップが多くても畳まずに全部を置く（欄を縦に送って見る）。
// 並べ方: 開始（宣言の先頭）からの、戻る遷移を除いた最長の道のりを段（上からの位置）にし、同じ段のステップは横に並べる。
// 辺は、隣り合う段なら段の隙間で折る。段を飛ばす進む辺は右の通り道、戻る辺は左の通り道を回す。外部の描画ライブラリは使わない。

export type Pt = [number, number];

export const NODE_W = 162;
export const NODE_H = 40;
export const DIAMOND_H = 58;
const GAP_X = 24;
const GAP_Y = 36;
const PAD = 14;
const LANE = 6; // 通り道どうしの間
const LABEL_W = 78; // 辺の文字 1 つ分の幅
const EDGE_STUB = 9; // 箱から出た線が、横へ折れるまでの縦の長さ

export interface PlacedNode {
  id: string;
  rank: number;
  lane: number;
  x: number; // 箱の左上
  y: number;
  w: number;
  h: number;
}

export interface PlacedEdge extends DetailEdge {
  back: boolean;
  points: Pt[];
  // 「最大 N 回」などの文字を置く位置（labelEnd が真なら、位置を文字の右端にそろえる）。
  label: Pt;
  labelEnd: boolean;
}

export interface DetailLayout {
  nodes: PlacedNode[];
  edges: PlacedEdge[];
  width: number;
  height: number;
}

// 戻る辺（深さ優先でたどる途中のステップへ戻るもの・自分へ戻るもの）を見分ける。
function backKeys(ids: string[], adj: Map<string, string[]>): Set<string> {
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

export function layoutDetail(
  ids: string[],
  kindOf: (id: string) => string,
  edges: DetailEdge[],
): DetailLayout {
  const order = new Map(ids.map((id, i) => [id, i]));
  const valid = edges.filter((e) => order.has(e.from) && order.has(e.to));
  const adj = new Map<string, string[]>();
  for (const e of valid) {
    const list = adj.get(e.from) ?? [];
    if (!list.includes(e.to)) list.push(e.to);
    adj.set(e.from, list);
  }
  const back = backKeys(ids, adj);

  // 段: 戻る辺を除いた道のりで、開始からいちばん長い段数。
  const preds = new Map<string, string[]>();
  for (const e of valid)
    if (e.from !== e.to && !back.has(`${e.from}>${e.to}`))
      preds.set(e.to, [...(preds.get(e.to) ?? []), e.from]);
  const rankOf = new Map<string, number>();
  const rank = (id: string): number => {
    const known = rankOf.get(id);
    if (known !== undefined) return known;
    rankOf.set(id, 0); // 戻る辺を除いたので巡回は無いが、念のため
    let r = 0;
    for (const p of preds.get(id) ?? []) r = Math.max(r, rank(p) + 1);
    rankOf.set(id, r);
    return r;
  };
  // 再帰が深くならないよう、宣言の順（多くは道のりの順）に確かめていく。
  for (const id of ids) rank(id);

  const ranks = 1 + Math.max(0, ...ids.map((id) => rankOf.get(id) ?? 0));
  const byRank: string[][] = Array.from({ length: ranks }, () => []);
  for (const id of ids) byRank[rankOf.get(id) ?? 0]?.push(id);
  const lanes = Math.max(1, ...byRank.map((r) => r.length));

  // 通り道の数（段を飛ばす進む辺は右、戻る辺は左）。
  const isBack = (e: DetailEdge) =>
    e.from !== e.to &&
    (back.has(`${e.from}>${e.to}`) ||
      (rankOf.get(e.to) ?? 0) <= (rankOf.get(e.from) ?? 0));
  const isSkip = (e: DetailEdge) =>
    e.from !== e.to &&
    !isBack(e) &&
    (rankOf.get(e.to) ?? 0) - (rankOf.get(e.from) ?? 0) > 1;
  const backCount = valid.filter(isBack).length;
  const skipCount = valid.filter(isSkip).length;
  // 辺の文字（戻りの回数・上限が尽きたとき）を通り道の脇へ置くので、その分の幅を空ける。
  const labelled = (e: DetailEdge) =>
    e.limit !== null || e.kind === "exhausted";
  const backLabel = valid.some((e) => isBack(e) && labelled(e)) ? LABEL_W : 0;
  const skipLabel = valid.some((e) => isSkip(e) && labelled(e)) ? LABEL_W : 0;
  const left = PAD + LANE * (backCount + 1) + backLabel;
  const gridW = lanes * NODE_W + (lanes - 1) * GAP_X;
  const rightStart = left + gridW + 10;
  const width = rightStart + LANE * (skipCount + 1) + 18 + PAD + skipLabel;

  // 段ごとの高さ（ひし形を含む段は少し高い）。
  const rankH = byRank.map((r) =>
    Math.max(
      NODE_H,
      ...r.map((id) => (kindOf(id) === "select" ? DIAMOND_H : NODE_H)),
    ),
  );
  const rankY: number[] = [];
  let y = PAD + 14;
  for (let r = 0; r < ranks; r++) {
    rankY.push(y);
    y += (rankH[r] ?? NODE_H) + GAP_Y;
  }
  const height = y - GAP_Y + PAD + 14;

  const nodes: PlacedNode[] = [];
  for (let r = 0; r < ranks; r++) {
    const row = byRank[r] ?? [];
    // 少ない段は、中央に寄せる。
    const rowW = row.length * NODE_W + (row.length - 1) * GAP_X;
    const x0 = left + (gridW - rowW) / 2;
    row.forEach((id, lane) => {
      const h = kindOf(id) === "select" ? DIAMOND_H : NODE_H;
      nodes.push({
        id,
        rank: r,
        lane,
        x: x0 + lane * (NODE_W + GAP_X),
        y: (rankY[r] ?? 0) + ((rankH[r] ?? NODE_H) - h) / 2,
        w: NODE_W,
        h,
      });
    });
  }
  const at = new Map(nodes.map((n) => [n.id, n]));

  let backLane = 0;
  let skipLane = 0;
  const placed: PlacedEdge[] = valid.map((e) => {
    const s = at.get(e.from) as PlacedNode;
    const t = at.get(e.to) as PlacedNode;
    const sx = s.x + s.w / 2;
    const tx = t.x + t.w / 2;
    if (e.from === e.to) {
      const r = s.x + s.w;
      const cy = s.y + s.h / 2;
      return {
        ...e,
        back: true,
        points: [
          [r, cy - 5],
          [r + 12, cy - 5],
          [r + 12, cy + 5],
          [r, cy + 5],
        ],
        label: [r + 14, cy],
        labelEnd: false,
      };
    }
    if (isBack(e)) {
      // 戻る辺: 元の箱の下から出て、左の通り道を上へ回り、先の箱の上へ入る。
      backLane++;
      const gx = left - LANE * backLane;
      const ya = s.y + s.h + EDGE_STUB - (backLane % 3) * 2;
      const yb = t.y - EDGE_STUB + (backLane % 3) * 2;
      return {
        ...e,
        back: true,
        points: [
          [sx, s.y + s.h],
          [sx, ya],
          [gx, ya],
          [gx, yb],
          [tx, yb],
          [tx, t.y],
        ],
        label: [gx - 3, (ya + yb) / 2],
        labelEnd: true,
      };
    }
    if (isSkip(e)) {
      // 段を飛ばす進む辺: 右の通り道を下へ回る。
      skipLane++;
      const gx = rightStart + LANE * skipLane;
      const ya = s.y + s.h + EDGE_STUB + (skipLane % 3) * 2;
      const yb = t.y - EDGE_STUB - (skipLane % 3) * 2;
      return {
        ...e,
        back: false,
        points: [
          [sx, s.y + s.h],
          [sx, ya],
          [gx, ya],
          [gx, yb],
          [tx, yb],
          [tx, t.y],
        ],
        label: [gx + 3, (ya + yb) / 2],
        labelEnd: false,
      };
    }
    // 隣り合う段: 段の隙間で折る。
    const ya = s.y + s.h;
    const yb = t.y;
    const mid = (ya + yb) / 2;
    return {
      ...e,
      back: false,
      points:
        Math.abs(sx - tx) < 1
          ? [
              [sx, ya],
              [tx, yb],
            ]
          : [
              [sx, ya],
              [sx, mid],
              [tx, mid],
              [tx, yb],
            ],
      label: [Math.abs(sx - tx) < 1 ? sx + 4 : (sx + tx) / 2, mid - 2],
      labelEnd: false,
    };
  });

  return { nodes, edges: placed, width, height };
}
