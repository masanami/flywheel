import { useState } from "react";
import { ActivityBadge } from "../activity.tsx";
import type { Task, TreeTask } from "../api/types.gen.ts";
import {
  PHASE_LABELS,
  TASK_ADDED_TREE_MARK,
  TASK_PROGRESS_LABELS,
  label,
} from "../labels.ts";
import { Tag } from "../parts/Tag.tsx";
import { TaskFlowBody, hasFlow } from "./TaskFlow.tsx";

export const NO_TASKS_TEXT = "タスクはまだありません。";

// 行の部品が使う項目だけの型。計画のタスク（id・費用を持たない）も、そのまま渡せる。
export type TreeNode = Pick<
  TreeTask,
  "key" | "title" | "depends_on" | "phase"
> & {
  id?: string | null;
  progress?: string | null;
  added?: boolean;
  activity?: TreeTask["activity"];
};

export const TASK_DETAIL_LINK = "詳細";
export const DEPENDS_LABEL = "依存";
export const TASK_ROWS_HINT =
  "▸ を押すと、そのタスクのフローの図が開きます。段を押すと、その段の細かいステップが出ます。";

// 課題の詳細のタスク（試作 v8 の challenge.html の .v4-tasks・.v5-task。#1458 の決定 4）。
// 1 タスク 1 行で、番号・題名・区分の札・細かい進み・依存先を並べる。委譲の記録のあるタスクだけ左に ▸ を出し、
// 押すとその行の下にフローの図が開く（開けるのは同時に 1 つだけ）。タスクの詳細の画面へは右の「詳細」で移る。
export function TaskRows({
  nodes,
  tasks,
  taskHref,
}: {
  nodes: readonly TreeNode[];
  tasks: readonly Task[];
  taskHref?: (taskId: string) => string;
}) {
  const [openKey, setOpenKey] = useState<string | null>(null);
  if (nodes.length === 0) return <p className="tree-empty">{NO_TASKS_TEXT}</p>;
  // 依存先はタスクの番号で書く。番号がまだ無い（計画のタスク）なら題名。
  const nameOf = new Map(nodes.map((n) => [n.key, n.id ?? n.title]));
  const find = (id: string | null | undefined) =>
    id == null ? undefined : tasks.find((t) => t.id === id);
  const anyFlow = nodes.some((n) => {
    const t = find(n.id);
    return t !== undefined && hasFlow(t);
  });
  return (
    <>
      <ol className="task-rows" data-testid="task-rows">
        {nodes.map((n) => {
          const t = find(n.id);
          const d = t !== undefined && hasFlow(t) ? t.delegate : null;
          const open = d !== null && openKey === n.key;
          const toggle = () => setOpenKey(open ? null : n.key);
          const deps = n.depends_on.map((k) => nameOf.get(k) ?? k);
          return (
            <li
              key={n.key}
              className="task-row"
              data-testid="task-row"
              data-task={n.id ?? n.key}
              data-phase={n.phase}
              data-activity={n.activity?.kind}
              data-added={n.added === true ? "true" : undefined}
              data-open={open ? "true" : undefined}
            >
              {/* 行のどこを押しても開閉する（キーボードは ▸ のボタン）。「詳細」のリンクは開閉しない。 */}
              {/* biome-ignore lint/a11y/useKeyWithClickEvents: キーボードでは行の頭の ▸ のボタンで開閉する */}
              <div
                className="task-row-head"
                data-expandable={d !== null ? "true" : undefined}
                onClick={(ev) => {
                  if (d === null) return;
                  if ((ev.target as HTMLElement).closest("a, button")) return;
                  toggle();
                }}
              >
                {d !== null ? (
                  <button
                    type="button"
                    className="task-row-toggle"
                    data-testid="task-flow-toggle"
                    data-task={n.id ?? n.key}
                    aria-expanded={open}
                    aria-label={`${n.title}のフローを${open ? "閉じる" : "開く"}`}
                    onClick={toggle}
                  >
                    {open ? "▾" : "▸"}
                  </button>
                ) : (
                  <span className="task-row-toggle" aria-hidden="true" />
                )}
                {n.id != null && <span className="task-row-id">{n.id}</span>}
                <span className="task-row-title">{n.title}</span>
                <Tag className="task-row-phase">
                  {label(PHASE_LABELS, n.phase)}
                </Tag>
                {n.progress != null && (
                  <span className="task-row-now" data-testid="task-progress">
                    {label(TASK_PROGRESS_LABELS, n.progress)}
                  </span>
                )}
                {n.activity != null && (
                  <ActivityBadge
                    activity={n.activity}
                    testid="task-box-activity"
                  />
                )}
                {n.added === true && (
                  <span
                    className="task-row-added hint"
                    data-testid="task-box-added"
                  >
                    {TASK_ADDED_TREE_MARK}
                  </span>
                )}
                {deps.length > 0 && (
                  <span className="task-row-dep hint">
                    {DEPENDS_LABEL}: {deps.join("・")}
                  </span>
                )}
                {n.id != null && taskHref && (
                  <a
                    className="task-row-link"
                    data-testid="task-row-link"
                    href={taskHref(n.id)}
                  >
                    {TASK_DETAIL_LINK}
                  </a>
                )}
              </div>
              {open && d !== null ? (
                <section
                  className="task-flow-body"
                  data-testid="task-flow-body"
                  data-task={n.id ?? n.key}
                  aria-label={`${n.title}のフロー`}
                >
                  <TaskFlowBody d={d} />
                </section>
              ) : null}
            </li>
          );
        })}
      </ol>
      {anyFlow && <p className="hint">{TASK_ROWS_HINT}</p>}
    </>
  );
}
