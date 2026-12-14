import { useMemo } from "react";
import type { FlowDetailResponse } from "../../api/types.gen.ts";
import { DIAMOND_H, type PlacedEdge, layoutDetail } from "./detailGraph.ts";
import { categoryOf, edgesOf, isConditional } from "./detailModel.ts";
import {
  CATEGORIES,
  CATEGORY_LABELS,
  CONDITIONAL_LABEL,
  DIRTY_MARK,
  EXHAUSTED_LABEL,
  GRAPH_LABEL,
  LEGEND_TITLE,
  LOCKED_LABEL,
  LOCK_MARK,
  REARRANGE_NOTE,
  loopLabel,
} from "./words.ts";

const pathOf = (e: PlacedEdge): string =>
  e.points.map(([x, y], i) => `${i === 0 ? "M" : "L"}${x},${y}`).join(" ");

// 辺の文字。戻りは「最大 N 回」（N は定義の limits の値）、上限が尽きたときの行き先は「上限が尽きたとき」。
function edgeLabel(e: PlacedEdge): string | null {
  if (e.kind === "exhausted") return EXHAUSTED_LABEL;
  if (e.limit) return loopLabel(e.limit.value, e.limit.name);
  return null;
}

// グラフの凡例（3 つの区分と「条件つき」）と、並びを変える操作は対話で頼むことの文。
export function GraphLegend() {
  return (
    <div className="flow-legend-bar">
      <div
        className="flow-graph-legend"
        data-testid="flow-graph-legend"
        aria-label={LEGEND_TITLE}
      >
        {CATEGORIES.map((c) => (
          <span key={c} className={`flow-lg ${c}`} data-category={c}>
            {CATEGORY_LABELS[c]}
          </span>
        ))}
        <span className="flow-lg cond" data-category="conditional">
          {CONDITIONAL_LABEL}
        </span>
      </div>
      <span className="flow-graph-note" data-testid="flow-graph-note">
        {REARRANGE_NOTE}
      </span>
    </div>
  );
}

// 定義のすべてのステップを、畳まずにノードにして出す（見るだけ。外す・足す・行き先を変える操作は無い）。
// 欄に収まらないときは、欄の中で縦に送って見る（flows.css の .flow-graph）。
export function FlowGraph({
  detail,
  selected,
  onSelect,
  dirty,
}: {
  detail: FlowDetailResponse;
  selected: string | null;
  onSelect: (id: string) => void;
  // 保存していない直しがあるステップ（ノードに印を出す）。
  dirty?: ReadonlySet<string>;
}) {
  const layout = useMemo(() => {
    const kinds = new Map(detail.steps.map((s) => [s.id, s.kind]));
    return layoutDetail(
      detail.steps.map((s) => s.id),
      (id) => kinds.get(id) ?? "",
      edgesOf(detail),
    );
  }, [detail]);
  const stepOf = new Map(detail.steps.map((s) => [s.id, s]));
  return (
    <div
      className="flow-graph"
      data-testid="flow-graph"
      // 縦に送れる欄は、キーボードで届くようにする。
      // biome-ignore lint/a11y/noNoninteractiveTabindex: スクロールできる欄をキーボードで送れるようにする
      tabIndex={0}
      // biome-ignore lint/a11y/useSemanticElements: 欄そのものを名前つきの領域にする（section だと余白の規則が付く）
      role="region"
      aria-label={GRAPH_LABEL}
    >
      <svg
        width={layout.width}
        height={layout.height}
        viewBox={`0 0 ${layout.width} ${layout.height}`}
      >
        <title>{GRAPH_LABEL}</title>
        <defs>
          <marker
            id="flow-arrow"
            viewBox="0 0 8 8"
            refX="7"
            refY="4"
            markerWidth="7"
            markerHeight="7"
            orient="auto"
          >
            <path d="M0,0 L8,4 L0,8 z" className="flow-arrow-head" />
          </marker>
        </defs>
        {layout.edges.map((e) => {
          const label = edgeLabel(e);
          return (
            <g
              key={`${e.from}>${e.to}>${e.kind}>${e.limit?.name ?? ""}`}
              className={`flow-edge${e.back ? " back" : ""}${e.kind === "exhausted" ? " exhausted" : ""}`}
              data-testid="flow-edge"
              data-from={e.from}
              data-to={e.to}
              data-kind={e.kind}
              data-limit={e.limit?.name}
              data-limit-value={e.limit?.value ?? undefined}
            >
              <path d={pathOf(e)} markerEnd="url(#flow-arrow)" />
              {label ? (
                <text
                  x={e.label[0]}
                  y={e.label[1]}
                  textAnchor={e.labelEnd ? "end" : "start"}
                  className="flow-edge-text"
                  data-testid="flow-edge-label"
                >
                  {label}
                </text>
              ) : null}
            </g>
          );
        })}
        {layout.nodes.map((n) => {
          const step = stepOf.get(n.id);
          if (!step) return null;
          const category = categoryOf(step.kind);
          const conditional = isConditional(step);
          const cx = n.x + n.w / 2;
          const cy = n.y + n.h / 2;
          const caption = [
            step.locked ? `${LOCK_MARK} ${LOCKED_LABEL}` : null,
            conditional ? CONDITIONAL_LABEL : null,
          ]
            .filter((c) => c !== null)
            .join("　");
          return (
            <g
              key={n.id}
              className={`flow-node ${category}${conditional ? " cond" : ""}${step.locked ? " locked" : ""}`}
              data-testid="flow-node"
              data-step={n.id}
              data-kind={step.kind}
              data-category={category}
              data-conditional={conditional ? "true" : "false"}
              data-locked={step.locked ? "true" : "false"}
              data-dirty={dirty?.has(n.id) ? "true" : "false"}
              // biome-ignore lint/a11y/useSemanticElements: SVG の g は button 要素にできない
              role="button"
              tabIndex={0}
              aria-pressed={selected === n.id}
              aria-label={`${n.id}（${step.kind}）`}
              onClick={() => onSelect(n.id)}
              onKeyDown={(ev) => {
                if (ev.key === "Enter" || ev.key === " ") {
                  ev.preventDefault();
                  onSelect(n.id);
                }
              }}
            >
              {step.kind === "select" ? (
                <polygon
                  points={`${cx},${n.y} ${n.x + n.w},${cy} ${cx},${n.y + DIAMOND_H} ${n.x},${cy}`}
                  data-testid="flow-node-diamond"
                />
              ) : (
                <rect x={n.x} y={n.y} width={n.w} height={n.h} rx="6" />
              )}
              <text
                x={cx}
                y={caption ? cy - 3 : cy + 4}
                textAnchor="middle"
                className="flow-node-id"
              >
                {n.id}
                {dirty?.has(n.id) ? (
                  <tspan
                    className="flow-dirty-mark"
                    data-testid="flow-node-dirty"
                  >
                    {` ${DIRTY_MARK}`}
                  </tspan>
                ) : null}
              </text>
              {caption ? (
                <text
                  x={cx}
                  y={cy + 10}
                  textAnchor="middle"
                  className="flow-node-cap"
                  data-testid="flow-node-caption"
                >
                  {caption}
                </text>
              ) : null}
            </g>
          );
        })}
      </svg>
    </div>
  );
}
