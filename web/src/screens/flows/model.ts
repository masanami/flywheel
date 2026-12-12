import type { FlowListItem, FlowListResponse } from "../../api/types.gen.ts";

// 欄の振り分けと系統樹の組み立て。材料は API が返す用途（purpose）・対象の AI（engine）・主の AI・カスタムかシステムか・派生元の内部の名前だけ。
// フローの名前と本数はここに書かない（名前が変わっても作りを変えない）。

// API が返す用途の値のうち、「タスクを実装するフロー」を指すもの（internal/flow/purpose.go の PurposeImplement）。
export const PURPOSE_IMPLEMENT = "implement";

export type FlowGroups = {
  custom: FlowListItem[];
  defaults: FlowListItem[];
  others: FlowListItem[];
};

export function groupFlows(list: FlowListResponse): FlowGroups {
  const groups: FlowGroups = { custom: [], defaults: [], others: [] };
  for (const f of list.flows) {
    if (f.custom) groups.custom.push(f);
    else if (
      f.purpose === PURPOSE_IMPLEMENT &&
      f.engine !== null &&
      f.engine === list.primary_engine
    )
      groups.defaults.push(f);
    else groups.others.push(f);
  }
  return groups;
}

export const flowKey = (f: FlowListItem): string =>
  `${f.custom ? "custom" : "system"}:${f.name}`;

export type TreeNode = {
  flow: FlowListItem;
  // 派生元のノードから引く線を持つか（派生元の記録があり、そのフローが一覧にあるとき）。
  line: boolean;
  children: TreeNode[];
};

// 派生元の内部の名前（derived.name）で、派生元のノードから派生したノードへ線を引く。
// 記録が無い・派生元が見つからないフローは線の無いノード（根）にする。
export function buildTree(flows: FlowListItem[]): TreeNode[] {
  const parentOf = flows.map((f) => {
    const d = f.derived;
    if (!d || !d.found) return -1;
    return flows.findIndex((p) => p !== f && p.name === d.name);
  });
  // 記録がたがいを指して輪になっていても、輪を切って根にする。
  for (let i = 0; i < flows.length; i++) {
    let at = parentOf[i] ?? -1;
    for (let step = 0; at >= 0 && step <= flows.length; step++) {
      if (at === i) {
        parentOf[i] = -1;
        break;
      }
      at = parentOf[at] ?? -1;
    }
  }
  const nodes: TreeNode[] = flows.map((flow, i) => ({
    flow,
    line: (parentOf[i] ?? -1) >= 0,
    children: [],
  }));
  const roots: TreeNode[] = [];
  nodes.forEach((n, i) => {
    const p = parentOf[i] ?? -1;
    const parent = p >= 0 ? nodes[p] : undefined;
    if (parent) parent.children.push(n);
    else roots.push(n);
  });
  return roots;
}
