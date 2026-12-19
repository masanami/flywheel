import { expect, test } from "vitest";
import { planOrder } from "./planOrder.ts";

// 「番号 ← 前提」の並びから計画を作る（id は番号の文字列。計画に書かれた順）。
const plan = (...rows: [number, ...number[]][]) =>
  rows.map(([n, ...deps]) => ({
    id: String(n),
    depends_on: deps.map(String),
  }));
const shape = (tasks: ReturnType<typeof plan>) =>
  planOrder(tasks).groups.map((g) => g.items.map((i) => i.task.id));
const only = (tasks: ReturnType<typeof plan>) =>
  planOrder(tasks).items.map((i) => [i.number, i.waitsOnly] as const);

test("仕様 3.4 の表 1: 1、2←1、3←1、4←2・3 は 1 →（2 3）→ 4 で、行に待つ相手は書かない", () => {
  const p = plan([1], [2, 1], [3, 1], [4, 2, 3]);
  expect(shape(p)).toEqual([["1"], ["2", "3"], ["4"]]);
  expect(only(p)).toEqual([
    [1, []],
    [2, []],
    [3, []],
    [4, []],
  ]);
});

test("仕様 3.4 の表 2: 4←3 だけなら 4 に「3 だけを待つ」", () => {
  const p = plan([1], [2, 1], [3, 1], [4, 3]);
  expect(shape(p)).toEqual([["1"], ["2", "3"], ["4"]]);
  expect(only(p).at(3)).toEqual([4, [3]]);
  expect(
    only(p)
      .slice(0, 3)
      .every(([, w]) => w.length === 0),
  ).toBe(true);
});

test("仕様 3.4 の表 3: （1 2）→ 3 → 4 で、3 に「1 だけを待つ」、4 は直前の 3 を待つので無し", () => {
  const p = plan([1], [2], [3, 1], [4, 2, 3]);
  expect(shape(p)).toEqual([["1", "2"], ["3"], ["4"]]);
  expect(only(p)).toEqual([
    [1, []],
    [2, []],
    [3, [1]],
    [4, []],
  ]);
  expect(planOrder(p).items.at(3)?.waits).toEqual([2, 3]);
});

test("まとまりの見出しの元になる直前のまとまりの番号と、番号の振り方（まとまりの順・計画の順）", () => {
  const p = plan([1, 2], [2], [3, 2], [4, 2]);
  const o = planOrder(p);
  expect(o.groups.map((g) => g.after)).toEqual([[], [1]]);
  // 計画の 2 番目（id 2）が最初のまとまりなので番号 1
  expect(o.items.map((i) => [i.task.id, i.number])).toEqual([
    ["2", 1],
    ["1", 2],
    ["3", 3],
    ["4", 4],
  ]);
});

test("段を飛ばす前提: 5←1・3 の 5 は直前のまとまりの 3 を待つので行に書かず、開いたときの待つ相手は 1 と 3", () => {
  const p = plan([1], [2, 1], [3, 2], [4, 1], [5, 1, 3]);
  expect(shape(p)).toEqual([["1"], ["2", "4"], ["3"], ["5"]]);
  const o = planOrder(p);
  // 番号: 1, 2(id2), 3(id4), 4(id3), 5(id5)
  const by = (id: string) => o.items.find((i) => i.task.id === id);
  expect(by("3")?.waitsOnly).toEqual([2]);
  expect(by("5")?.waitsOnly).toEqual([]);
  expect(by("5")?.waits).toEqual([1, 4]);
});

test("間接の前提: 4←1・3 で 3←1 なら、行の文は 3 だけ。開いたときの待つ相手は 1 と 3 の両方", () => {
  const p = plan([1], [2, 1], [3, 1], [4, 1, 3]);
  const four = planOrder(p).items.find((i) => i.task.id === "4");
  expect(four?.waitsOnly).toEqual([3]);
  expect(four?.waits).toEqual([1, 3]);
});

test("計画に無い前提は無視する", () => {
  const p = plan([1, 9], [2, 1, 8]);
  const o = planOrder(p);
  expect(shape(p)).toEqual([["1"], ["2"]]);
  expect(o.items.map((i) => i.waits)).toEqual([[], [1]]);
});

test("前提が輪でも止まらず、全部のタスクを 1 回ずつ出す", () => {
  const p = plan([1, 2], [2, 1], [3, 3]);
  const o = planOrder(p);
  expect(o.items.map((i) => i.task.id).sort()).toEqual(["1", "2", "3"]);
  expect(new Set(o.items.map((i) => i.number)).size).toBe(3);
});

test("タスクが無ければ、まとまりも無い", () => {
  expect(planOrder([]).groups).toEqual([]);
});
