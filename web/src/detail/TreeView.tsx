import type { ShowCardResponse } from "../api/types.gen.ts";
import {
  CHALLENGE_PROGRESS_LABELS,
  OPERATION_KIND_LABELS,
  OPERATION_STATE_LABELS,
  UPSTREAM_STATE_LABELS,
  label,
} from "../labels.ts";
import { ClampedText } from "../parts/ClampedText.tsx";
import { safeHref } from "../safeHref.ts";
import { TREE_HEADING } from "../screens/challenge/words.ts";
import { hrefOf } from "../shell/route.ts";
import { TaskTree } from "../tree/TaskTree.tsx";
import { taskFlowExpand } from "./TaskFlow.tsx";

// タスクのツリー・不可逆操作。該当が無い区画は出さない。
export function TreeView({
  show,
  agentName,
}: {
  show: ShowCardResponse;
  agentName: string;
}) {
  const id = show.challenge.id;
  const { tree, card } = show;
  const hasTree =
    tree.tasks.length > 0 ||
    tree.tasks_total > 0 ||
    tree.uses_integration !== null ||
    tree.progress !== null;
  if (!hasTree && !show.operations.length) return null;
  return (
    <div className="detail-tree" data-testid="detail-tree-view">
      {hasTree && (
        <section aria-label={TREE_HEADING}>
          <h3>
            {TREE_HEADING}
            {show.tree.progress != null ? (
              <>
                {" "}
                <span
                  className="progress-pill"
                  data-testid="challenge-progress"
                >
                  {label(CHALLENGE_PROGRESS_LABELS, show.tree.progress)}
                </span>
              </>
            ) : null}
          </h3>
          {tree.uses_integration !== null && (
            <p>
              統合先:{" "}
              <b data-testid="detail-integration">
                {tree.uses_integration ? "使う" : "使わない"}
              </b>
            </p>
          )}
          {tree.tasks_total > 0 &&
            card.progress?.tasks_done == null &&
            card.progress?.tasks_total == null && (
              <p>
                タスクの進み <b data-testid="tasks-done">{tree.tasks_done}</b> /{" "}
                <b data-testid="tasks-total">{tree.tasks_total}</b>
              </p>
            )}
          <TaskTree
            tasks={show.tree.tasks.map((n) => ({
              ...n,
              // 後から足したタスクの印は、タスクの added（core が返した値）から引く
              added:
                n.id !== null &&
                show.tasks.find((t) => t.id === n.id)?.added != null,
            }))}
            taskHref={(taskId) =>
              hrefOf({ kind: "task", name: agentName, id, taskId })
            }
            expand={taskFlowExpand(show.tasks ?? [])}
          />
        </section>
      )}
      <Operations show={show} />
    </div>
  );
}

export function SourceChildren({ show }: { show: ShowCardResponse }) {
  if (show.source_children.length === 0) return null;
  return (
    <section aria-label="取り込み元の子" data-testid="detail-source-children">
      <h3>取り込み元の子</h3>
      <ul>
        {show.source_children.map((c) => {
          const task = show.tasks.find((t) => t.source_key === c.external_key);
          return (
            <li key={c.external_key}>
              <a
                href={safeHref(c.url) ?? "#"}
                target="_blank"
                rel="noopener noreferrer"
              >
                {c.title}
              </a>{" "}
              <span className="status-pill">
                {label(UPSTREAM_STATE_LABELS, c.upstream_state)}
              </span>
              {task ? (
                <span data-testid="source-child-task">
                  {" "}
                  → タスク: {task.title}
                </span>
              ) : null}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function Operations({ show }: { show: ShowCardResponse }) {
  if (show.operations.length === 0) return null;
  return (
    <section aria-label="不可逆操作" data-testid="detail-operations">
      <h3>不可逆操作</h3>
      <ul>
        {show.operations.map((o) => (
          <li key={o.id}>
            {label(OPERATION_KIND_LABELS, o.kind)} /{" "}
            {label(OPERATION_STATE_LABELS, o.state)}:{" "}
            <ClampedText text={o.summary} />
            {o.ref ? (
              <span
                className="detail-operation-ref"
                data-testid="operation-ref"
              >
                {" "}
                （参照: {o.ref}）
              </span>
            ) : null}
          </li>
        ))}
      </ul>
    </section>
  );
}
