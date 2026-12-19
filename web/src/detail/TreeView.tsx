import type { ShowCardResponse } from "../api/types.gen.ts";
import {
  CHALLENGE_PROGRESS_LABELS,
  OPERATION_KIND_LABELS,
  OPERATION_STATE_LABELS,
  UPSTREAM_STATE_LABELS,
  label,
} from "../labels.ts";
import { ClampedText } from "../parts/ClampedText.tsx";
import { Tag } from "../parts/Tag.tsx";
import { safeHref } from "../safeHref.ts";
import { TREE_HEADING } from "../screens/challenge/words.ts";
import { hrefOf } from "../shell/route.ts";
import { PlanNeeds, PlanTasks } from "./PlanTasks.tsx";
import { TaskRows } from "./TaskRows.tsx";

export const PLAN_TASKS_HEADING = "計画のタスク";
export const PREVIOUS_PLAN_TASKS_HEADING = "前の計画のタスク";

// タスクの行の一覧・不可逆操作。該当が無い区画は出さない。
export function TreeView({
  show,
  agentName,
}: {
  show: ShowCardResponse;
  agentName: string;
}) {
  const id = show.challenge.id;
  const { tree, card } = show;
  // 計画の承認待ちの間は、承認を待つ最新の版のタスクを新しい形で出す（タスクの無い古い版は、いまの表示のまま）。
  const latestPlan = [...show.plans].sort((a, b) => b.version - a.version)[0];
  const planTasks =
    show.challenge.status === "awaiting_plan_approval" &&
    latestPlan !== undefined &&
    latestPlan.tasks.length > 0
      ? latestPlan.tasks
      : null;
  // 前の版は、承認済みの版があるときだけ「前の計画のタスク」として出す（tree.tasks は承認済みの版が無ければ最新の版）。
  // 承認の後にだけタスクの状態（status）が付く（承認の前の版は null）。最新より前の版に状態つきのタスクがあれば、承認済みの版がある。
  // 承認の target_version は課題の版なので、計画の版との比較には使わない。
  const hasApprovedEarlier =
    latestPlan !== undefined &&
    show.plans.some(
      (p) =>
        p.version < latestPlan.version &&
        p.tasks.some((t) => t.status !== null),
    );
  const hasTree =
    planTasks !== null ||
    tree.tasks.length > 0 ||
    tree.tasks_total > 0 ||
    tree.uses_integration !== null ||
    tree.progress !== null;
  if (!hasTree && !show.operations.length) return null;
  const extras = (
    <>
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
    </>
  );
  const taskRows = (
    <TaskRows
      nodes={show.tree.tasks.map((n) => ({
        ...n,
        // 後から足したタスクの印は、タスクの added（core が返した値）から引く
        added:
          n.id !== null && show.tasks.find((t) => t.id === n.id)?.added != null,
      }))}
      taskHref={(taskId) =>
        hrefOf({ kind: "task", name: agentName, id, taskId })
      }
      tasks={show.tasks ?? []}
    />
  );
  return (
    <div className="detail-tree" data-testid="detail-tree-view">
      {hasTree && (
        <section aria-label={planTasks ? PLAN_TASKS_HEADING : TREE_HEADING}>
          {planTasks ? (
            <PlanTasks
              heading={headingContent(PLAN_TASKS_HEADING, show.tree.progress)}
              tasks={planTasks}
              dependencies={tree.dependencies}
              agentName={agentName}
            >
              {extras}
              {tree.tasks.length > 0 && hasApprovedEarlier && (
                <details
                  className="plan-previous-tasks"
                  data-testid="plan-previous-tasks"
                >
                  <summary>{PREVIOUS_PLAN_TASKS_HEADING}</summary>
                  {taskRows}
                </details>
              )}
            </PlanTasks>
          ) : (
            <>
              <h3>{headingContent(TREE_HEADING, show.tree.progress)}</h3>
              {extras}
              {taskRows}
              <PlanNeeds
                dependencies={tree.dependencies}
                agentName={agentName}
              />
            </>
          )}
        </section>
      )}
      <Operations show={show} />
    </div>
  );
}

// 見出しの語に、課題の細かい進みの札を添える（進みの値があるときだけ）。
function headingContent(text: string, progress: string | null) {
  return (
    <>
      {text}
      {progress != null ? (
        <>
          {" "}
          <Tag className="progress-pill" data-testid="challenge-progress">
            {label(CHALLENGE_PROGRESS_LABELS, progress)}
          </Tag>
        </>
      ) : null}
    </>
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
              <Tag className="status-pill">
                {label(UPSTREAM_STATE_LABELS, c.upstream_state)}
              </Tag>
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
