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
// 本物のフロー（ticket.yaml・ticket-light.yaml）にある遷移だけを引く。
export const EDGES: ReadonlyArray<readonly [FlowNode, FlowNode]> = [
  ["implement", "quality"],
  ["quality", "publish"],
  ["publish", "ci"],
  ["ci", "review"],
  ["review", "land"],
  ["land", "review"], // 入れられなかった（merge blocked・land-push の後）ときの戻り
  ["quality", "fix"],
  ["fix", "quality"],
  ["ci", "fix"],
  ["implement", "fix"], // 設計の逸脱（design-deviation）で follow-decision を選んだとき
  ["review", "respond"],
  ["respond", "review"],
  ["respond", "quality"], // 指摘対応が push した後は品質検査から通し直す
];
const W = 92;
const H = 34;
const GX = 116;
const GY = 70;
const PAD = 10;
const COLS = 1 + Math.max(...Object.values(POS).map(([c]) => c));
const ROWS = 1 + Math.max(...Object.values(POS).map(([, r]) => r));
// 右端の節点の外側まで取る。下は respond→quality の折れ線が通る分を足す。
const VIEW_W = PAD * 2 + (COLS - 1) * GX + W;
const VIEW_H = PAD * 2 + (ROWS - 1) * GY + H + 22;
const PAIR_GAP = 6;
const center = (n: FlowNode): [number, number] => {
  const [c, r] = POS[n];
  return [PAD + c * GX + W / 2, PAD + r * GY + H / 2];
};

type Pt = [number, number];

// 点 p から向き (dx, dy) へ進んで、中心 c・幅 W・高さ H の箱の縁に出るまでの長さ（比）。
function exitRatio(p: Pt, c: Pt, dx: number, dy: number): number {
  const tx =
    dx > 0
      ? (c[0] + W / 2 - p[0]) / dx
      : dx < 0
        ? (c[0] - W / 2 - p[0]) / dx
        : Number.POSITIVE_INFINITY;
  const ty =
    dy > 0
      ? (c[1] + H / 2 - p[1]) / dy
      : dy < 0
        ? (c[1] - H / 2 - p[1]) / dy
        : Number.POSITIVE_INFINITY;
  return Math.min(tx, ty);
}

const hasReverse = (a: FlowNode, b: FlowNode) =>
  EDGES.some(([x, y]) => x === b && y === a);

// 線の折れ点の並び。端は箱の縁で止める。往復の組は、進む向きに対して垂直にずらして重ねない。
export function edgeGeometry(a: FlowNode, b: FlowNode): { points: Pt[] } {
  const [ax, ay] = center(a);
  const [bx, by] = center(b);
  const key = `${a}>${b}`;
  if (key === "implement>fix") {
    // 実装の下へ出て、修正の左縁へ入る
    return {
      points: [
        [ax, ay + H / 2],
        [ax, by],
        [bx - W / 2, by],
      ],
    };
  }
  if (key === "respond>quality") {
    // 指摘対応の下へ出て、修正の箱の下をくぐり、品質検査の下へ入る
    const low = ay + H / 2 + 16;
    const x = bx - 20;
    return {
      points: [
        [ax, ay + H / 2],
        [ax, low],
        [x, low],
        [x, by + H / 2],
      ],
    };
  }
  let dx = bx - ax;
  let dy = by - ay;
  const len = Math.hypot(dx, dy);
  let ox = 0;
  let oy = 0;
  if (hasReverse(a, b)) {
    ox = (-dy / len) * PAIR_GAP;
    oy = (dx / len) * PAIR_GAP;
  }
  const p1: Pt = [ax + ox, ay + oy];
  const p2: Pt = [bx + ox, by + oy];
  dx = p2[0] - p1[0];
  dy = p2[1] - p1[1];
  const t1 = exitRatio(p1, [ax, ay], dx, dy);
  const t2 = exitRatio(p2, [bx, by], -dx, -dy);
  return {
    points: [
      [p1[0] + dx * t1, p1[1] + dy * t1],
      [p2[0] - dx * t2, p2[1] - dy * t2],
    ],
  };
}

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

// レビューは待ちのステップ（gate）で、実行の記録の steps に行を持たない。
// CI・完了確認・指摘対応の次に、レビューの待ちを通らずに完了確認か指摘対応へ進むことは無いので、間に補う。
const BEFORE_REVIEW: ReadonlySet<FlowNode> = new Set(["ci", "land", "respond"]);
const AFTER_REVIEW: ReadonlySet<FlowNode> = new Set(["land", "respond"]);

// 写せたステップの並び（続けて同じ名前になるものは 1 つにまとめる）。
// レビュー待ち（waiting で求めているのが review）の間は、レビューが今いるステップになる。
export function path(d: TaskDelegate): FlowNode[] {
  const out: FlowNode[] = [];
  for (const s of ordered(d)) {
    const n = stepNode(s.step);
    if (n === null) continue;
    const prev = out[out.length - 1];
    if (prev === n) continue;
    if (prev !== undefined && BEFORE_REVIEW.has(prev) && AFTER_REVIEW.has(n))
      out.push("review");
    out.push(n);
  }
  if (
    d.state === "waiting" &&
    d.requested_kind === "review" &&
    out.length > 0 &&
    out[out.length - 1] !== "review"
  )
    out.push("review");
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
      viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
      width={VIEW_W}
      height={VIEW_H}
      role="img"
      aria-label={`タスクのフローの図。今いるステップ: ${current === undefined ? "なし" : nodeName(current)}`}
    >
      <defs>
        <marker
          id="flow-arrow"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="8"
          markerHeight="8"
          markerUnits="userSpaceOnUse"
          orient="auto"
        >
          <path d="M0 0 L8 4 L0 8 z" fill="context-stroke" />
        </marker>
      </defs>
      {EDGES.map(([a, b]) => {
        const on = taken.has(`${a}>${b}`);
        return (
          <polyline
            key={`${a}>${b}`}
            data-edge={`${nodeName(a)}>${nodeName(b)}`}
            data-taken={on ? "true" : "false"}
            points={edgeGeometry(a, b)
              .points.map((p) => p.join(","))
              .join(" ")}
            fill="none"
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

// 図を出すフロー。写せるステップがまだ 0 件なら、図でなく「まだ始まっていません」を出す。
function FlowDiagram({ d }: { d: TaskDelegate }) {
  const nodes = path(d);
  return nodes.length === 0 ? (
    <p data-testid="task-flow-empty">まだ始まっていません</p>
  ) : (
    <Diagram nodes={nodes} />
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
                  <FlowDiagram d={d} />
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
