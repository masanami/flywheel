import { expect, it } from "vitest";
import { RICH_PLANS } from "./plan.ts";
import { seed } from "./store.ts";

const alpha = () => {
  const ws = seed().alpha;
  if (!ws) throw new Error("alpha が無い");
  return ws.items;
};
const find = (id: string) => {
  const m = alpha().find((i) => i.c.id === id);
  if (!m) throw new Error(`${id} が無い`);
  return m;
};

it("計画の承認まわりの場面の課題が、番号どおりに偽のデータにある", () => {
  const ids = alpha().map((m) => m.c.id);
  expect(new Set(ids).size).toBe(ids.length);
  for (const id of [
    "C-3",
    "C-4",
    "C-35",
    "C-36",
    "C-37",
    "C-38",
    "C-39",
    "C-40",
  ])
    expect(ids).toContain(id);
  for (const id of ["C-35", "C-36", "C-37", "C-38", "C-39", "C-40"])
    expect(find(id).c.status).toBe("awaiting_plan_approval");
});

it("最新の版の plans[].tasks が、承認の要約のタスクと同じ識別子・前提・フローを持つ", () => {
  for (const id of ["C-3", "C-35", "C-36", "C-37", "C-38", "C-39", "C-40"]) {
    const latest = find(id).plans.at(-1);
    const rich = RICH_PLANS[`alpha/${id}`];
    expect(
      latest?.tasks.map((t) => [t.id, t.depends_on, t.planned_flow]),
    ).toEqual(rich?.tasks.map((t) => [t.key, t.depends_on, t.planned_flow]));
    expect(latest?.brief).toEqual(rich?.brief);
  }
});

it("問いあり（C-3）は、未回答・回答済み・決定済みの論点と、example のある選択肢・空の選択肢を持つ", () => {
  const topics = RICH_PLANS["alpha/C-3"]?.topics ?? [];
  const qs = topics.flatMap((t) => t.questions);
  expect(qs.some((x) => x.answer === null)).toBe(true);
  expect(qs.some((x) => x.answer !== null)).toBe(true);
  expect(topics.some((t) => t.questions.length === 0)).toBe(true);
  const options = qs.flatMap((x) => x.options);
  expect(options.some((o) => o.example)).toBe(true);
  expect(options.some((o) => o.example === null)).toBe(true);
});

it("作り直し中（C-37）は、承認済みの版 1（タスクの ID と状態つき）と、承認待ちの版 2（本文あり）を持つ", () => {
  const m = find("C-37");
  expect(m.approvals.map((a) => [a.kind, a.decision])).toEqual([
    ["plan", "approved"],
  ]);
  const [v1, v2] = m.plans;
  expect(v1?.tasks.map((t) => [t.id, t.status])).toEqual([
    ["T-371", "done"],
    ["T-372", "in_progress"],
  ]);
  expect(v1?.tasks[1]?.depends_on).toEqual(["T-371"]);
  expect(v2?.brief?.what).toBeTruthy();
  expect(v2?.tasks.map((t) => t.id)).toEqual(["a", "b", "c"]);
});

it("提案は本文あり（C-38）と本文なし（C-112）の両方があり、長い題名（C-40）はタスク 10 件を持つ", () => {
  expect(find("C-38").c.proposal).toBe(true);
  expect(RICH_PLANS["alpha/C-38"]?.brief).not.toBeNull();
  expect(find("C-40").c.title.length).toBeGreaterThan(60);
  expect(find("C-40").plans[0]?.tasks).toHaveLength(10);
  expect(find("C-36").plans[0]?.tasks).toHaveLength(1);
});
