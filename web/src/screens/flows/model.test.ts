import { describe, expect, it } from "vitest";
import type { FlowListItem, FlowListResponse } from "../../api/types.gen.ts";
import { buildTree, groupFlows } from "./model.ts";

// 欄の振り分けと系統樹の組み立ては、API の値（用途・対象の AI・主の AI・カスタムか・派生元の内部の名前）だけで決まる。
// 名前は意味を持たない値（ふつうのフローの名前に似せない）にして、名前で振り分けていないことを確かめる。

const item = (p: Partial<FlowListItem> & { name: string }): FlowListItem => ({
  benchmark: null,
  check: {
    error_count: null,
    problems: [],
    status: "pass",
    unchecked_reason: null,
  },
  copyable: true,
  custom: false,
  derived: null,
  description: "",
  diff_summary: null,
  display_name: p.name,
  engine: "claude",
  purpose: "implement",
  usage: { state: "none", system_display_name: null },
  version: "1.0.0",
  ...p,
});
const derivedFrom = (name: string, found = true) => ({
  changed_since_copy: null,
  display_name: name,
  found,
  hash_short: null,
  name,
  readable: found,
  version: null,
});
const list = (flows: FlowListItem[], primary = "claude"): FlowListResponse => ({
  flow_connectors: [],
  flows,
  primary_engine: primary,
});

describe("groupFlows", () => {
  it("カスタムは用途と対象の AI に関わらずカスタムの欄、システムは用途が実装で対象の AI が主の AI に合うものだけデフォルト", () => {
    const g = groupFlows(
      list([
        item({
          name: "zz1",
          custom: true,
          purpose: "promote",
          engine: "codex",
        }),
        item({ name: "zz2" }),
        item({ name: "zz3", engine: "codex" }),
        item({ name: "zz4", purpose: "promote" }),
        item({ name: "zz5", purpose: "spec_draft" }),
        item({ name: "zz6", purpose: null, engine: null }),
      ]),
    );
    expect(g.custom.map((f) => f.name)).toEqual(["zz1"]);
    expect(g.defaults.map((f) => f.name)).toEqual(["zz2"]);
    expect(g.others.map((f) => f.name)).toEqual(["zz3", "zz4", "zz5", "zz6"]);
  });

  it("主の AI が変われば、同じ材料でも振り分けが変わる", () => {
    const flows = [item({ name: "q1" }), item({ name: "q2", engine: "codex" })];
    expect(
      groupFlows(list(flows, "codex")).defaults.map((f) => f.name),
    ).toEqual(["q2"]);
  });

  it("名前を入れ替えても、用途と対象の AI が同じなら同じ欄に出る", () => {
    const a = groupFlows(
      list([item({ name: "ticket" }), item({ name: "x", purpose: "promote" })]),
    );
    const b = groupFlows(
      list([item({ name: "x" }), item({ name: "ticket", purpose: "promote" })]),
    );
    expect(a.defaults.map((f) => f.name)).toEqual(["ticket"]);
    expect(b.defaults.map((f) => f.name)).toEqual(["x"]);
    expect(a.others.map((f) => f.name)).toEqual(["x"]);
    expect(b.others.map((f) => f.name)).toEqual(["ticket"]);
  });
});

describe("buildTree", () => {
  it("派生元の内部の名前で、派生元のノードの下に派生したノードを置く（線を持つ）", () => {
    const roots = buildTree([
      item({ name: "c2", custom: true, derived: derivedFrom("c1") }),
      item({ name: "c1", custom: true, derived: derivedFrom("s1") }),
      item({ name: "s1" }),
    ]);
    expect(roots.map((r) => r.flow.name)).toEqual(["s1"]);
    const c1 = roots[0]?.children[0];
    expect(c1?.flow.name).toBe("c1");
    expect(c1?.line).toBe(true);
    expect(c1?.children.map((c) => c.flow.name)).toEqual(["c2"]);
    expect(roots[0]?.line).toBe(false);
  });

  it("派生元の記録が無い・派生元が見つからないフローは、線の無い根になる", () => {
    const roots = buildTree([
      item({ name: "n1", custom: true }),
      item({ name: "n2", custom: true, derived: derivedFrom("gone", false) }),
      item({ name: "n3", custom: true, derived: derivedFrom("not-in-list") }),
    ]);
    expect(roots.map((r) => [r.flow.name, r.line])).toEqual([
      ["n1", false],
      ["n2", false],
      ["n3", false],
    ]);
  });

  it("記録が輪になっていても、無限に降りず、全部のフローを 1 回ずつ出す", () => {
    const roots = buildTree([
      item({ name: "a", custom: true, derived: derivedFrom("b") }),
      item({ name: "b", custom: true, derived: derivedFrom("a") }),
      item({ name: "c", custom: true, derived: derivedFrom("c") }),
    ]);
    const names: string[] = [];
    const walk = (ns: typeof roots) => {
      for (const n of ns) {
        names.push(n.flow.name);
        walk(n.children);
      }
    };
    walk(roots);
    expect(names.sort()).toEqual(["a", "b", "c"]);
  });
});
