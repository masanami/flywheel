import type { FlowListItem } from "../../api/types.gen.ts";
import { TreeBench } from "./BenchShort.tsx";
import { type TreeNode, buildTree, flowKey } from "./model.ts";
import { DerivedText, SystemBadge, UsageText, flowHref } from "./parts.tsx";
import {
  BENCH_LEGEND_NOTE,
  CUSTOM_LABEL,
  DIFF_PREFIX,
  DIFF_UNREADABLE_TEXT,
  LEGEND_LABEL,
  SYSTEM_LABEL,
  TREE_HINT,
  errorsText,
} from "./words.ts";

// 系統樹。派生元のノードから派生したフローのノードへ線を引く（左が元、右が派生。入れ子の ul と CSS の線）。
// 派生元の記録が無い・見つからないカスタムは線の無いノード。ベンチマーク（デフォルトの組）の短い成績を出す。
export function FlowTree({
  flows,
  agentName,
}: {
  flows: FlowListItem[];
  agentName: string;
}) {
  const roots = buildTree(flows);
  return (
    <div data-testid="flow-tree">
      <p className="flow-legend" data-testid="flow-legend">
        <span className="flow-legend-label">{LEGEND_LABEL}</span>
        <span className="flow-legend-sys">{SYSTEM_LABEL}</span>
        <span className="flow-legend-custom">
          {CUSTOM_LABEL}（{agentName}）
        </span>
        <span className="hint">{TREE_HINT}</span>
        <span className="hint" data-testid="flow-legend-bench">
          {BENCH_LEGEND_NOTE}
        </span>
      </p>
      <div className="flow-tree">
        <TreeList nodes={roots} agentName={agentName} />
      </div>
    </div>
  );
}

function TreeList({
  nodes,
  agentName,
}: {
  nodes: TreeNode[];
  agentName: string;
}) {
  return (
    <ul>
      {nodes.map((n) => (
        <li
          key={flowKey(n.flow)}
          data-testid="flow-tree-item"
          data-flow={n.flow.name}
          data-line={n.line ? "true" : "false"}
        >
          <TreeNodeView flow={n.flow} agentName={agentName} />
          {n.children.length > 0 ? (
            <TreeList nodes={n.children} agentName={agentName} />
          ) : null}
        </li>
      ))}
    </ul>
  );
}

function diffLine(f: FlowListItem): string | null {
  const d = f.derived;
  if (!f.custom || d === null) return null;
  // 見つからない派生元は、差を作れない
  if (!d.found || f.diff_summary === DIFF_UNREADABLE_TEXT)
    return DIFF_UNREADABLE_TEXT;
  return f.diff_summary === null ? null : `${DIFF_PREFIX}${f.diff_summary}`;
}

function TreeNodeView({
  flow,
  agentName,
}: {
  flow: FlowListItem;
  agentName: string;
}) {
  const diff = diffLine(flow);
  return (
    <a
      href={flowHref(agentName, flow.name)}
      className={`flow-tnode ${flow.custom ? "custom" : "sys"}`}
      data-testid="flow-tree-node"
      data-flow={flow.name}
    >
      <span className="flow-tname">
        {flow.display_name}
        {flow.custom ? null : (
          <>
            {" "}
            <SystemBadge />
          </>
        )}
      </span>
      <span className="flow-tline" data-testid="flow-tree-usage">
        <UsageText usage={flow.usage} whenNone={null} />
      </span>
      {flow.custom && flow.derived !== null ? (
        <span className="flow-tline" data-testid="flow-tree-derived">
          派生元:{" "}
          <DerivedText
            derived={flow.derived}
            agentName={agentName}
            linked={false}
          />
        </span>
      ) : null}
      {diff === null ? null : (
        <span className="flow-tdiff" data-testid="flow-tree-diff">
          {diff}
        </span>
      )}
      <TreeBench flow={flow} />
      {flow.check.status === "errors" ? (
        <span className="flow-ng" data-testid="flow-tree-errors">
          {errorsText(flow.check)}
        </span>
      ) : null}
    </a>
  );
}
