import { useId, useState } from "react";
import type {
  Task,
  TaskDelegate,
  TaskDelegateGraph,
} from "../api/types.gen.ts";
import {
  type GraphLayout,
  type GraphProgress,
  graphProgress,
  layoutGraph,
  orderedSteps,
} from "../flow/graphLayout.ts";
import { type FlowStage, type StageView, stageView } from "../flow/stages.ts";
import { stageLabel, stepLabel } from "../labels.ts";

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

// 図の 1 枚（節点と線）。ステップの図と段の図で共用する。段の図では節点を押すと段が開く（onPick）。
function GraphSvg({
  l,
  p,
  kind,
  label,
  testid,
  stage,
  picked,
  onPick,
}: {
  l: GraphLayout;
  p: GraphProgress;
  kind: "step" | "stage";
  label: (id: string) => string;
  testid: string;
  stage?: string;
  picked?: string | null;
  onPick?: (id: string) => void;
}) {
  const marker = `flow-arrow-${useId().replace(/:/g, "")}`;
  const noun = kind === "stage" ? "段" : "ステップ";
  const where =
    p.current !== null
      ? `今いる${noun}: ${label(p.current)}`
      : p.failed !== null
        ? `失敗した${noun}: ${label(p.failed)}`
        : `今いる${noun}: なし`;
  return (
    <svg
      className="task-flow-diagram"
      data-testid={testid}
      data-stage={stage}
      viewBox={`0 0 ${l.width} ${l.height}`}
      width={l.width}
      height={l.height}
      role="img"
      aria-label={`タスクのフローの${kind === "stage" ? "段の" : ""}図。${where}`}
    >
      <defs>
        <marker
          id={marker}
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
              markerEnd={`url(#${marker})`}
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
        const box = (
          <>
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
              {label(n.id)}
              {kind === "stage" ? (picked === n.id ? " ▾" : " ▸") : ""}
            </text>
          </>
        );
        const common = {
          "data-node": label(n.id),
          "data-state": state,
          "data-current": state === "current" ? "true" : "false",
          "data-visited": p.visited.has(n.id) ? "true" : "false",
        };
        if (kind === "step")
          return (
            <g key={n.id} data-step={n.id} {...common}>
              {box}
            </g>
          );
        const toggle = () => onPick?.(n.id);
        return (
          // SVG の中には button を置けないので、節点の g をボタンにする（Enter・Space でも開閉）。
          <g
            key={n.id}
            data-stage={n.id}
            data-testid="flow-stage-toggle"
            className="task-flow-stage"
            // biome-ignore lint/a11y/useSemanticElements: SVG の中に button 要素は置けない
            role="button"
            tabIndex={0}
            aria-expanded={picked === n.id}
            aria-label={`${label(n.id)}の段のステップを${picked === n.id ? "閉じる" : "開く"}`}
            onClick={toggle}
            onKeyDown={(ev) => {
              if (ev.key === "Enter" || ev.key === " ") {
                ev.preventDefault();
                toggle();
              }
            }}
            {...common}
          >
            {box}
          </g>
        );
      })}
    </svg>
  );
}

function Legend() {
  return (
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
  );
}

// 段にまとめられない定義（対応表のステップが 1 つも無い）は、ステップの図をそのまま出す。
function Diagram({ d, g }: { d: TaskDelegate; g: TaskDelegateGraph }) {
  const p = graphProgress(d, g);
  return (
    <figure className="task-flow-figure">
      <GraphSvg
        l={layoutGraph(g, stepLabel)}
        p={p}
        kind="step"
        label={stepLabel}
        testid="task-flow-diagram"
      />
      <Legend />
    </figure>
  );
}

// 段の図（#1458 の決定 9）。ふだんは段の図だけを出し、段を押すとその段の細かいステップの図を下に出す。
// 細かいステップの図は、その段のステップとその間の線だけ（段をまたぐ線は段の図が持つ）。
function StagedDiagram({
  g,
  p,
  v,
}: {
  g: TaskDelegateGraph;
  p: GraphProgress;
  v: StageView;
}) {
  const [open, setOpen] = useState<string | null>(null);
  const members = new Set(
    open === null ? [] : (v.members.get(open as FlowStage) ?? []),
  );
  const sub: TaskDelegateGraph = {
    steps: g.steps.filter((s) => members.has(s.id)),
    transitions: g.transitions.filter(
      (t) => members.has(t.from) && members.has(t.to),
    ),
  };
  return (
    <figure className="task-flow-figure">
      <GraphSvg
        l={layoutGraph(v.graph, (id) => `${stageLabel(id)} ▸`)}
        p={v.progress}
        kind="stage"
        label={stageLabel}
        testid="task-flow-stages"
        picked={open}
        onPick={(id) => setOpen(open === id ? null : id)}
      />
      {open !== null && sub.steps.length > 0 ? (
        <div className="task-flow-stage-body">
          <GraphSvg
            l={layoutGraph(sub, stepLabel)}
            p={p}
            kind="step"
            label={stepLabel}
            testid="task-flow-diagram"
            stage={open}
          />
        </div>
      ) : null}
      <Legend />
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
// 通ったステップを始まった順に 1 列で出す。タスクの行（TaskRows）の開いた行の下に出す。
export function TaskFlowBody({ d }: { d: TaskDelegate }) {
  const g = d.graph;
  if (g === null || g.steps.length === 0) return <FlatSteps d={d} />;
  const p = graphProgress(d, g);
  const v = stageView(g, p);
  return v === null ? (
    <Diagram d={d} g={g} />
  ) : (
    <StagedDiagram g={g} p={p} v={v} />
  );
}
