import type {
  Task,
  TaskDelegate,
  TaskDelegateGraph,
} from "../api/types.gen.ts";
import {
  graphProgress,
  layoutGraph,
  orderedSteps,
} from "../flow/graphLayout.ts";
import { stepLabel } from "../labels.ts";
import type { TaskExpand } from "../tree/TaskTree.tsx";

// タスクのフローの図（#1694）。委譲の実行が動いたフローの定義（delegate.graph）から節点と線を並べ、
// 実行の記録（delegate.steps）の通ったステップ・いまのステップ・失敗で終わったステップを重ねる。見るだけで、編集の口は無い。

export function hasFlow(t: Task): boolean {
  return t.delegate !== null && t.delegate.steps.length > 0;
}

// 凡例の語。
export const FLOW_LEGEND = {
  current: "いま",
  visited: "通った",
  failed: "失敗",
  idle: "点線の線はまだ通っていない道",
  gate: "破線の箱は待つステップ",
} as const;

// 色は styles.css の --flow-* の変数（ライトとダークで値が替わる）。SVG の属性は var() を解さない所があるので style で渡す。
// 試作（docs/features/screen-cleanup/prototype/v8.css の .v5-flow）に合わせ、いまは橙の 3px の枠と橙の太字、
// 通ったステップと道は濃い灰の実線、まだの道は淡い灰の点線にする（#1760）。
const STYLE = {
  current: {
    fill: "var(--flow-current-fill)",
    stroke: "var(--flow-current-stroke)",
    width: 3,
    text: "var(--flow-current-text)",
  },
  failed: {
    fill: "var(--flow-failed-fill)",
    stroke: "var(--flow-failed-stroke)",
    width: 3,
    text: "var(--flow-text)",
  },
  visited: {
    fill: "var(--flow-visited-fill)",
    stroke: "var(--flow-visited-stroke)",
    width: 1.5,
    text: "var(--flow-text)",
  },
  idle: {
    fill: "var(--flow-idle-fill)",
    stroke: "var(--flow-idle-stroke)",
    width: 1.5,
    text: "var(--flow-idle-text)",
  },
} as const;

function Diagram({ d, g }: { d: TaskDelegate; g: TaskDelegateGraph }) {
  const l = layoutGraph(g, stepLabel);
  const p = graphProgress(d, g);
  const where =
    p.current !== null
      ? `今いるステップ: ${stepLabel(p.current)}`
      : p.failed !== null
        ? `失敗したステップ: ${stepLabel(p.failed)}`
        : "今いるステップ: なし";
  return (
    <figure className="task-flow-figure">
      <svg
        className="task-flow-diagram"
        data-testid="task-flow-diagram"
        viewBox={`0 0 ${l.width} ${l.height}`}
        width={l.width}
        height={l.height}
        role="img"
        aria-label={`タスクのフローの図。${where}`}
      >
        <defs>
          <marker
            id="flow-arrow"
            viewBox="0 0 8 8"
            refX="7"
            refY="4"
            markerWidth="7"
            markerHeight="7"
            markerUnits="userSpaceOnUse"
            orient="auto"
          >
            <path d="M0 0 L8 4 L0 8 z" fill="context-stroke" />
          </marker>
        </defs>
        {/* 通っていない線を先に、通った線を後に描いて上に重ねる */}
        {[...l.edges]
          .sort(
            (a, b) =>
              Number(p.taken.has(`${a.from}>${a.to}`)) -
              Number(p.taken.has(`${b.from}>${b.to}`)),
          )
          .map((e) => {
            const on = p.taken.has(`${e.from}>${e.to}`);
            return (
              <polyline
                key={`${e.from}>${e.to}`}
                data-edge={`${e.from}>${e.to}`}
                data-taken={on ? "true" : "false"}
                data-back={e.back ? "true" : "false"}
                points={e.points.map((pt) => pt.join(",")).join(" ")}
                fill="none"
                style={{
                  stroke: on ? STYLE.visited.stroke : STYLE.idle.stroke,
                }}
                strokeWidth={on ? 2.2 : 1.5}
                strokeDasharray={on ? undefined : "4 3"}
                markerEnd="url(#flow-arrow)"
              />
            );
          })}
        {l.nodes.map((n) => {
          const state =
            n.id === p.current
              ? "current"
              : n.id === p.failed
                ? "failed"
                : p.visited.has(n.id)
                  ? "visited"
                  : "idle";
          const s = STYLE[state];
          return (
            <g
              key={n.id}
              data-step={n.id}
              data-node={n.label}
              data-state={state}
              data-current={state === "current" ? "true" : "false"}
              data-visited={p.visited.has(n.id) ? "true" : "false"}
            >
              <rect
                x={n.x}
                y={n.y}
                width={n.w}
                height={n.h}
                rx={6}
                style={{ fill: s.fill, stroke: s.stroke }}
                strokeWidth={s.width}
                strokeDasharray={n.kind === "gate" ? "4 3" : undefined}
              />
              <text
                x={n.x + n.w / 2}
                y={n.y + n.h / 2 + 4}
                textAnchor="middle"
                fontSize="12"
                style={{ fill: s.text }}
                fontWeight={state === "current" ? 700 : 400}
              >
                {n.label}
              </text>
            </g>
          );
        })}
      </svg>
      <figcaption className="task-flow-legend" data-testid="task-flow-legend">
        <span data-legend="current">
          <span style={{ color: STYLE.current.stroke }}>■</span>{" "}
          {FLOW_LEGEND.current}
        </span>
        <span data-legend="visited">
          <span style={{ color: STYLE.visited.stroke }}>■</span>{" "}
          {FLOW_LEGEND.visited}
        </span>
        <span data-legend="failed">
          <span style={{ color: STYLE.failed.stroke }}>■</span>{" "}
          {FLOW_LEGEND.failed}
        </span>
        <span data-legend="idle">{FLOW_LEGEND.idle}</span>
        <span data-legend="gate">{FLOW_LEGEND.gate}</span>
      </figcaption>
    </figure>
  );
}

function FlatSteps({ d }: { d: TaskDelegate }) {
  return (
    <ol className="task-flow-steps" data-testid="task-flow-steps">
      {orderedSteps(d).map((s, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 同じ識別が何度も並ぶ
        <li key={i}>{stepLabel(s.step)}</li>
      ))}
    </ol>
  );
}

// 定義（graph）の記録がある実行は図、無い実行（この版より前に終わった実行・定義を返さない委譲先）は
// 通ったステップを始まった順に 1 列で出す。TaskTree の開いたタスクの下に出す。
export function TaskFlowBody({ d }: { d: TaskDelegate }) {
  return d.graph !== null && d.graph.steps.length > 0 ? (
    <Diagram d={d} g={d.graph} />
  ) : (
    <FlatSteps d={d} />
  );
}

// TaskTree の ▶／▼ に渡す部品。委譲の記録（steps）の無いタスクには ▶ を出さない。
export function taskFlowExpand(tasks: readonly Task[]): TaskExpand {
  const find = (id: string | null | undefined) =>
    id == null ? undefined : tasks.find((t) => t.id === id);
  return {
    has: (n) => {
      const t = find(n.id);
      return t !== undefined && hasFlow(t);
    },
    render: (n) => {
      const d = find(n.id)?.delegate;
      return d == null ? null : <TaskFlowBody d={d} />;
    },
  };
}
