// 計画のタスクの「まとまり・番号・待つ相手」を、計画の前提（depends_on）だけから計算する（保存しない・API で返さない）。
// まとまりは、そのタスクまでのいちばん長い前提の連なりの長さで分ける。計画に無いタスクを指す前提は無視し、
// 前提が輪でも止まらず、全部のタスクを 1 回ずつ出す。

export interface PlanOrderInput {
  id: string;
  depends_on: readonly string[];
}

export interface PlanOrderItem<T extends PlanOrderInput> {
  task: T;
  number: number;
  // 計画に書かれた直接の前提の番号（計画に無いものは除く。昇順・重複なし）。行を開いたときの「待つ相手」。
  waits: number[];
  // 行に「3 だけを待つ」と書く番号。直前のまとまりの全部を待つタスクと、最初のまとまりでは空。
  waitsOnly: number[];
}

export interface PlanGroup<T extends PlanOrderInput> {
  items: PlanOrderItem<T>[];
  // 直前のまとまりの番号。最初のまとまりは空。
  after: number[];
}

export interface PlanOrder<T extends PlanOrderInput> {
  groups: PlanGroup<T>[];
  items: PlanOrderItem<T>[];
}

export function planOrder<T extends PlanOrderInput>(
  tasks: readonly T[],
): PlanOrder<T> {
  const byId = new Map<string, T>();
  for (const t of tasks) if (!byId.has(t.id)) byId.set(t.id, t);
  const known = tasks.filter((t) => byId.get(t.id) === t);
  const depsOf = (t: T): string[] => [
    ...new Set(t.depends_on.filter((d) => d !== t.id && byId.has(d))),
  ];

  const depth = new Map<string, number>();
  const visiting = new Set<string>();
  const depthOf = (t: T): number => {
    const memo = depth.get(t.id);
    if (memo !== undefined) return memo;
    if (visiting.has(t.id)) return 0;
    visiting.add(t.id);
    let d = 0;
    for (const k of depsOf(t)) {
      const p = byId.get(k);
      if (p) d = Math.max(d, depthOf(p) + 1);
    }
    visiting.delete(t.id);
    depth.set(t.id, d);
    return d;
  };
  for (const t of known) depthOf(t);

  const levels = [...new Set(known.map((t) => depth.get(t.id) ?? 0))].sort(
    (a, b) => a - b,
  );
  const ordered: T[][] = levels.map((l) =>
    known.filter((t) => (depth.get(t.id) ?? 0) === l),
  );
  const numberOf = new Map<string, number>();
  let n = 0;
  for (const g of ordered) for (const t of g) numberOf.set(t.id, ++n);

  // 前提を（間接を含めて）たどって着くタスク。輪でも止まる。
  const reach = new Map<string, Set<string>>();
  const reachOf = (id: string): Set<string> => {
    const memo = reach.get(id);
    if (memo) return memo;
    const seen = new Set<string>();
    const stack = [...depsOf(byId.get(id) as T)];
    while (stack.length > 0) {
      const k = stack.pop() as string;
      if (seen.has(k)) continue;
      seen.add(k);
      const p = byId.get(k);
      if (p) stack.push(...depsOf(p));
    }
    reach.set(id, seen);
    return seen;
  };

  const groups: PlanGroup<T>[] = [];
  const items: PlanOrderItem<T>[] = [];
  ordered.forEach((g, gi) => {
    const prev = gi > 0 ? (ordered[gi - 1] ?? []) : [];
    const groupItems = g.map((task) => {
      const direct = depsOf(task);
      const waits = direct
        .map((k) => numberOf.get(k) as number)
        .sort((a, b) => a - b);
      let waitsOnly: number[] = [];
      if (gi > 0) {
        const all = reachOf(task.id);
        const waitsAllPrev = prev.every((p) => all.has(p.id));
        if (!waitsAllPrev) {
          const kept = direct.filter(
            (k) => !direct.some((o) => o !== k && reachOf(o).has(k)),
          );
          waitsOnly = (kept.length > 0 ? kept : direct)
            .map((k) => numberOf.get(k) as number)
            .sort((a, b) => a - b);
        }
      }
      const item: PlanOrderItem<T> = {
        task,
        number: numberOf.get(task.id) as number,
        waits,
        waitsOnly,
      };
      items.push(item);
      return item;
    });
    groups.push({
      items: groupItems,
      after: prev.map((p) => numberOf.get(p.id) as number),
    });
  });
  return { groups, items };
}
