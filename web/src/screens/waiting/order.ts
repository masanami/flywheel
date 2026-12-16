import type { WaitingRow } from "../../shell/waitingRows.ts";

function parse(value: string | null | undefined): number | null {
  if (!value) return null;
  const t = Date.parse(value);
  return Number.isNaN(t) ? null : t;
}

// 並べるための時刻（ミリ秒）。問いの行は持っている問いのうちいちばん新しい raised_at、
// 読めるものが無ければ課題の待ち始めた時刻。表示用の waitStartedAt（最初の問い）とは別。
export function sortTimeOf(row: WaitingRow): number | null {
  if (row.kind === "answer") {
    const times = (row.questions ?? [])
      .map((q) => parse(q.hold.raised_at))
      .filter((t): t is number => t !== null);
    if (times.length > 0) return Math.max(...times);
    return parse(row.sortFallbackAt) ?? parse(row.waitStartedAt);
  }
  return parse(row.waitStartedAt);
}

// 待ち始めた時刻の新しい順。時刻の無い行は最後。同じ時刻・時刻の無いもの同士は入力の順を保つ。
// frozen があるときは、そこにある行は固定した時刻で比べる（開いている間、表示済みの順を動かさない）。
export function sortWaitingRows(
  rows: readonly WaitingRow[],
  frozen?: ReadonlyMap<string, number | null> | null,
): WaitingRow[] {
  return rows
    .map((row, index) => ({
      row,
      index,
      time: frozen?.has(row.key)
        ? (frozen.get(row.key) ?? null)
        : sortTimeOf(row),
    }))
    .sort((a, b) => {
      if (a.time === null || b.time === null) {
        if (a.time === b.time) return a.index - b.index;
        return a.time === null ? 1 : -1;
      }
      return b.time - a.time || a.index - b.index;
    })
    .map((x) => x.row);
}

export function snapshotTimes(rows: readonly WaitingRow[]) {
  return new Map(rows.map((row) => [row.key, sortTimeOf(row)]));
}

export interface ShownOrder {
  keys: string[];
  times: Map<string, number | null>;
}

// 開いている間の並び。表示済みの行は前回の順と固定した時刻のまま動かさず、消えた行は外す。
// 増えた行だけを、自分の時刻に合う位置（固定した時刻の新しい順で、同時刻なら既存の後ろ）へ入れる。
export function mergeShownOrder(
  prev: ShownOrder | null,
  rows: readonly WaitingRow[],
): { rows: WaitingRow[]; shown: ShownOrder } {
  if (!prev) {
    const sorted = sortWaitingRows(rows);
    return {
      rows: sorted,
      shown: { keys: sorted.map((r) => r.key), times: snapshotTimes(rows) },
    };
  }
  const byKey = new Map(rows.map((r) => [r.key, r]));
  const keys = prev.keys.filter((k) => byKey.has(k));
  const times = new Map<string, number | null>();
  for (const k of keys) times.set(k, prev.times.get(k) ?? null);
  const known = new Set(keys);
  const added = sortWaitingRows(rows.filter((r) => !known.has(r.key)));
  for (const row of added) {
    const t = sortTimeOf(row);
    times.set(row.key, t);
    const at = keys.findIndex((k) => {
      const o = times.get(k) ?? null;
      if (t === null) return false;
      return o === null || o < t;
    });
    keys.splice(at < 0 ? keys.length : at, 0, row.key);
  }
  return {
    rows: keys.map((k) => byKey.get(k) as WaitingRow),
    shown: { keys, times },
  };
}
