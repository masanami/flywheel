import { type ReactNode, useState } from "react";
import { ActivityBadge } from "../activity.tsx";
import {
  PHASE_LABELS,
  TASK_ADDED_TREE_MARK,
  TASK_PROGRESS_LABELS,
  label,
} from "../labels.ts";
import {
  BOX_H,
  BOX_W,
  type PlacedTask,
  type TreeNode,
  layoutTree,
} from "./layout.ts";

export const NO_TASKS_TEXT = "タスクはまだありません。";

// ▶／▼ の開閉（任意）。has が真のタスクにだけ ▶ を出し、開いたら render の中身をツリーの下に出す。
// 開けるのは同時に 1 つだけ。
export interface TaskExpand {
  has: (task: TreeNode) => boolean;
  render: (task: TreeNode) => ReactNode;
}

// タスクのツリー。画面から独立した部品。
// 箱の区分（phase）は core が決めた値をそのまま属性と文字で出す。id があるときだけリンクにする。
export function TaskTree({
  tasks,
  taskHref,
  expand,
}: {
  tasks: readonly TreeNode[];
  // タスクの id からその詳細への href を作る（id が null の箱はリンクにしない）。
  taskHref?: (taskId: string) => string;
  expand?: TaskExpand;
}) {
  const [openKey, setOpenKey] = useState<string | null>(null);
  if (tasks.length === 0) {
    return <p className="tree-empty">{NO_TASKS_TEXT}</p>;
  }
  const lay = layoutTree(tasks);
  const opened = expand
    ? lay.boxes.find((b) => b.task.key === openKey && expand.has(b.task))
    : undefined;
  return (
    <>
      <div className="tree-scroll" data-testid="task-tree">
        <div
          className="tree-canvas"
          style={{ width: lay.width, height: lay.height }}
        >
          <svg
            className="tree-edges"
            width={lay.width}
            height={lay.height}
            aria-hidden="true"
          >
            {lay.edges.map((e, i) => (
              <path
                // 同じ組が重複して書かれても線は 1 つずつ出す
                key={`${e.from}>${e.to}#${i}`}
                d={e.d}
                data-edge={`${e.from}>${e.to}`}
              />
            ))}
          </svg>
          {lay.boxes.map((b) => (
            <TaskBox
              key={b.task.key}
              box={b}
              href={b.task.id != null && taskHref ? taskHref(b.task.id) : null}
              toggle={
                expand?.has(b.task)
                  ? {
                      open: opened === b,
                      onClick: () =>
                        setOpenKey(opened === b ? null : b.task.key),
                    }
                  : null
              }
            />
          ))}
        </div>
      </div>
      {opened !== undefined && expand ? (
        <section
          className="task-flow-body"
          data-testid="task-flow-body"
          data-task={opened.task.id ?? opened.task.key}
          aria-label={`${opened.task.title}のフロー`}
        >
          {expand.render(opened.task)}
        </section>
      ) : null}
    </>
  );
}

function TaskBox({
  box,
  href,
  toggle,
}: {
  box: PlacedTask;
  href: string | null;
  toggle: { open: boolean; onClick: () => void } | null;
}) {
  const { task } = box;
  const common = {
    className: "task-box",
    "data-testid": "task-box",
    "data-phase": task.phase,
    "data-activity": task.activity?.kind,
    "data-added": task.added === true ? "true" : undefined,
    "data-expandable": toggle !== null ? "true" : undefined,
    "data-col": box.col + 1,
    style: { left: box.x, top: box.y, width: BOX_W, height: BOX_H },
  };
  const inner = (
    <>
      <span className="task-title">{task.title}</span>
      <small className="task-phase">
        {label(PHASE_LABELS, task.phase)}
        {task.progress != null ? (
          <>
            {" ・ "}
            <span className="task-progress" data-testid="task-progress">
              {label(TASK_PROGRESS_LABELS, task.progress)}
            </span>
          </>
        ) : null}
        {task.activity != null ? (
          <>
            {" ・ "}
            <ActivityBadge
              activity={task.activity}
              testid="task-box-activity"
            />
          </>
        ) : null}
        {task.added === true ? (
          <>
            {" ・ "}
            <span className="task-added-mark" data-testid="task-box-added">
              {TASK_ADDED_TREE_MARK}
            </span>
          </>
        ) : null}
      </small>
    </>
  );
  const body =
    href !== null ? (
      <a {...common} href={href}>
        {inner}
      </a>
    ) : (
      <div {...common}>{inner}</div>
    );
  if (toggle === null) return body;
  // ボタンはリンクの中に入れられないので、箱の左上に重ねて置く
  return (
    <>
      {body}
      <button
        type="button"
        className="task-flow-toggle"
        data-testid="task-flow-toggle"
        data-task={task.id ?? task.key}
        aria-expanded={toggle.open}
        aria-label={`${task.title}のフローを${toggle.open ? "閉じる" : "開く"}`}
        style={{ left: box.x + 4, top: box.y + BOX_H / 2 - 12 }}
        onClick={toggle.onClick}
      >
        {toggle.open ? "▼" : "▶"}
      </button>
    </>
  );
}
