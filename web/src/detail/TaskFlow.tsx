import { useState } from "react";
import type { Task, TaskDelegate } from "../api/types.gen.ts";
import {
  DIAGRAM_FLOWS,
  DIAGRAM_STEPS,
  type DiagramStep as FlowNode,
  nodeName,
  stepName,
  stepNode,
} from "../flow/stepNames.ts";

// 図の固定の形。節点の位置（列・行）と、引ける線。フローの定義（YAML）から自動では描かない。
const POS: Record<FlowNode, [number, number]> = {
  implement: [0, 0],
  quality: [1, 0],
  publish: [2, 0],
  ci: [3, 0],
  review: [4, 0],
  land: [5, 0],
  fix: [2, 1],
  respond: [4, 1],
};
const EDGES: ReadonlyArray<readonly [FlowNode, FlowNode]> = [
  ["implement", "quality"],
  ["quality", "publish"],
  ["publish", "ci"],
  ["ci", "review"],
  ["review", "land"],
  ["quality", "fix"],
  ["ci", "fix"],
  ["fix", "implement"],
  ["fix", "quality"],
  ["fix", "ci"],
  ["review", "respond"],
  ["respond", "review"],
];
const W = 92;
const H = 34;
const GX = 104;
const GY = 70;
const center = (n: FlowNode): [number, number] => {
  const [c, r] = POS[n];
  return [10 + c * GX + W / 2, 10 + r * GY + H / 2];
};

// 始まった順に並べた steps。
function ordered(d: TaskDelegate) {
  return d.steps
    .map((s, i) => ({ s, i }))
    .sort(
      (a, b) =>
        (Date.parse(a.s.started_at) || 0) - (Date.parse(b.s.started_at) || 0) ||
        a.i - b.i,
    )
    .map((x) => x.s);
}

// 写せたステップの並び（続けて同じ名前になるものは 1 つにまとめる）。
export function path(d: TaskDelegate): FlowNode[] {
  const out: FlowNode[] = [];
  for (const s of ordered(d)) {
    const n = stepNode(s.step);
    if (n !== null && out[out.length - 1] !== n) out.push(n);
  }
  return out;
}

export function hasFlow(t: Task): boolean {
  return t.delegate !== null && t.delegate.steps.length > 0;
}

function Diagram({ nodes }: { nodes: FlowNode[] }) {
  const current = nodes[nodes.length - 1];
  const visited = new Set<FlowNode>(nodes);
  const taken = new Set<string>();
  for (let i = 1; i < nodes.length; i++)
    taken.add(`${nodes[i - 1]}>${nodes[i]}`);
  return (
    <svg
      className="task-flow-diagram"
      data-testid="task-flow-diagram"
      viewBox="0 0 620 120"
      width={620}
      height={120}
      role="img"
      aria-label="タスクのフローの図"
    >
      <defs>
        <marker
          id="flow-arrow"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="6"
          markerHeight="6"
          orient="auto"
        >
          <path d="M0 0 L8 4 L0 8 z" fill="context-stroke" />
        </marker>
      </defs>
      {EDGES.map(([a, b]) => {
        const [x1, y1] = center(a);
        const [x2, y2] = center(b);
        const on = taken.has(`${a}>${b}`);
        // 往復する線（レビュー⇄指摘対応）は少しずらす
        const dx =
          a === "respond" || (a === "fix" && b === "implement") ? 6 : 0;
        const t = (v: number, o: number) => v + o;
        return (
          <line
            key={`${a}>${b}`}
            data-edge={`${nodeName(a)}>${nodeName(b)}`}
            data-taken={on ? "true" : "false"}
            x1={t(x1, dx)}
            y1={y1}
            x2={t(x2, dx)}
            y2={y2}
            stroke={on ? "#1d4ed8" : "#cbd5e1"}
            strokeWidth={on ? 3 : 1}
            markerEnd="url(#flow-arrow)"
          />
        );
      })}
      {DIAGRAM_STEPS.map((n) => {
        const [cx, cy] = center(n);
        const isCurrent = n === current;
        return (
          <g
            key={n}
            data-node={nodeName(n)}
            data-current={isCurrent ? "true" : "false"}
            data-visited={visited.has(n) ? "true" : "false"}
          >
            <rect
              x={cx - W / 2}
              y={cy - H / 2}
              width={W}
              height={H}
              rx={6}
              fill={isCurrent ? "#dbeafe" : "#fff"}
              stroke={isCurrent ? "#1d4ed8" : "#94a3b8"}
              strokeWidth={isCurrent ? 3 : 1}
            />
            <text
              x={cx}
              y={cy + 4}
              textAnchor="middle"
              fontSize="13"
              fontWeight={isCurrent ? 700 : 400}
            >
              {nodeName(n)}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

function FlatSteps({ d }: { d: TaskDelegate }) {
  return (
    <ol className="task-flow-steps" data-testid="task-flow-steps">
      {ordered(d).map((s, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 同じ識別が何度も並ぶ
        <li key={i}>{stepName(s.step) ?? s.step}</li>
      ))}
    </ol>
  );
}

// タスクの行（▼ の開閉つき）。開いているのは 1 つだけで、その状態はこの一覧が持つ。
export function TaskFlowList({ tasks }: { tasks: readonly Task[] }) {
  const [open, setOpen] = useState<string | null>(null);
  if (tasks.length === 0) return null;
  return (
    <ul className="task-flow-list" data-testid="task-flow-list">
      {tasks.map((t) => {
        const d = t.delegate;
        const expandable = hasFlow(t) && d !== null;
        const isOpen = expandable && open === t.id;
        return (
          <li key={t.id} data-testid="task-flow-row" data-task={t.id}>
            {expandable ? (
              <button
                type="button"
                className="task-flow-toggle"
                data-testid="task-flow-toggle"
                aria-expanded={isOpen}
                aria-label={`${t.title}のフローを${isOpen ? "閉じる" : "開く"}`}
                onClick={() => setOpen(isOpen ? null : t.id)}
              >
                {isOpen ? "▼" : "▶"}
              </button>
            ) : (
              <span className="task-flow-toggle-space" aria-hidden="true" />
            )}{" "}
            <span>{t.title}</span>
            {isOpen && d !== null ? (
              <div className="task-flow-body" data-testid="task-flow-body">
                {d.flow !== null && DIAGRAM_FLOWS.includes(d.flow) ? (
                  <Diagram nodes={path(d)} />
                ) : (
                  <FlatSteps d={d} />
                )}
              </div>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}
