import { Fragment, type ReactNode, useEffect, useRef, useState } from "react";
import type { PlanDetailTask, TreeDependency } from "../api/types.gen.ts";
import { FLOW_LABELS, TASK_FLOW_REASON_HEADING, label } from "../labels.ts";
import { Tag } from "../parts/Tag.tsx";
import { hrefOf } from "../shell/route.ts";
import {
  type PlanGroup,
  type PlanOrderItem,
  planOrder,
} from "../tree/planOrder.ts";
import { formatUsd } from "../usd.ts";

export const PLAN_TASKS_NEED_FIRST = "先に終わる必要がある課題";
export const PLAN_FIRST_GROUP = "最初";
export const PLAN_IMPL_BUDGET = "実装の費用の枠";
export const PLAN_REVIEW_BUDGET = "レビュー対応の費用の枠";
// 色をつけるフローは、重い実装の 2 つだけ。
const HEAVY_FLOWS = new Set(["impl-heavy", "impl-heavy-codex"]);

const joinNumbers = (ns: readonly number[]) => ns.join("・");
export const groupHeading = (g: { after: readonly number[] }) =>
  g.after.length === 0 ? PLAN_FIRST_GROUP : `${joinNumbers(g.after)} の後`;
export const parallelNote = (count: number) =>
  `${count} つを並行して進められる`;
export const waitsOnlyText = (ns: readonly number[]) =>
  `${joinNumbers(ns)} だけを待つ`;
export const awaitedByText = (n: number) => `${n} が待つ作業`;

// 承認を待つ版のタスクを、番号の進行図と、まとまりごとの一覧で出す（仕様 3.2〜3.5・3.8・3.9）。
export function PlanTasks({
  heading,
  tasks,
  dependencies,
  agentName,
  children,
}: {
  heading: ReactNode;
  children?: ReactNode;
  tasks: readonly PlanDetailTask[];
  dependencies: readonly TreeDependency[];
  agentName: string;
}) {
  const order = planOrder(tasks);
  const [openId, setOpenId] = useState<string | null>(null);
  const [focusId, setFocusId] = useState<string | null>(null);
  const toggles = useRef(new Map<string, HTMLButtonElement>());
  useEffect(() => {
    if (focusId === null) return;
    toggles.current.get(focusId)?.focus();
    setFocusId(null);
  }, [focusId]);

  const single = order.items.length === 1;
  const opened = order.items.find((i) => i.task.id === openId);
  const blue = new Set(opened?.waits ?? []);
  const awaitedBy = opened?.number ?? null;

  const row = (item: PlanOrderItem<PlanDetailTask>) => {
    const t = item.task;
    const open = openId === t.id;
    const toggle = () => setOpenId(open ? null : t.id);
    const waited = blue.has(item.number);
    const heavy = t.planned_flow !== null && HEAVY_FLOWS.has(t.planned_flow);
    return (
      <li
        key={t.id}
        className="plan-task-row"
        data-testid="plan-task-row"
        data-task={t.id}
        data-number={item.number}
        data-open={open ? "true" : undefined}
        data-awaited={waited ? "true" : undefined}
      >
        {/* 行のどこを押しても開閉する（キーボードは番号のボタン）。 */}
        {/* biome-ignore lint/a11y/useKeyWithClickEvents: キーボードでは行の開閉のボタンで操作する */}
        <div
          className="plan-task-head"
          onClick={(ev) => {
            if ((ev.target as HTMLElement).closest("button")) return;
            toggle();
          }}
        >
          <button
            type="button"
            className="plan-task-toggle"
            data-testid="plan-task-toggle"
            data-awaited={waited ? "true" : undefined}
            aria-expanded={open}
            aria-label={`${item.number} ${t.title}の詳細を${open ? "閉じる" : "開く"}`}
            ref={(el) => {
              if (el) toggles.current.set(t.id, el);
              else toggles.current.delete(t.id);
            }}
            onClick={toggle}
          >
            <span
              className="plan-task-number"
              data-awaited={waited ? "true" : undefined}
            >
              {item.number}
            </span>
          </button>
          <span className="plan-task-title">{t.title}</span>
          {t.planned_flow !== null && (
            <Tag
              className="plan-task-flow"
              tone={heavy ? "ai" : "plain"}
              data-heavy={heavy ? "true" : undefined}
              data-testid="plan-task-flow"
            >
              {label(FLOW_LABELS, t.planned_flow)}
            </Tag>
          )}
          {item.waitsOnly.length > 0 && (
            <span
              className="plan-task-waits hint"
              data-testid="plan-task-waits"
            >
              {waitsOnlyText(item.waitsOnly)}
            </span>
          )}
          {waited && awaitedBy !== null && (
            <span
              className="plan-task-awaited hint"
              data-testid="plan-task-awaited"
            >
              {awaitedByText(awaitedBy)}
            </span>
          )}
        </div>
        {open && <PlanTaskBody task={t} />}
      </li>
    );
  };

  const groupBlock = (g: PlanGroup<PlanDetailTask>) => (
    <li
      key={g.items[0]?.number}
      className="plan-group"
      data-testid="plan-group"
    >
      <h4 className="plan-group-heading">
        {groupHeading(g)}
        {g.items.length >= 2 && (
          <span
            className="plan-group-parallel hint"
            data-testid="plan-group-parallel"
          >
            {" "}
            {parallelNote(g.items.length)}
          </span>
        )}
      </h4>
      <ol className="plan-task-rows">{g.items.map(row)}</ol>
    </li>
  );

  return (
    <div className="plan-tasks" data-testid="plan-tasks">
      <div className="plan-tasks-head">
        <h3>{heading}</h3>
        {!single && order.groups.length > 0 && (
          <PlanDiagram
            groups={order.groups}
            blue={blue}
            onPick={(id) => {
              setOpenId(id);
              setFocusId(id);
            }}
          />
        )}
      </div>
      {children}
      {single ? (
        <ol className="plan-task-rows">{order.items.map(row)}</ol>
      ) : (
        <ol className="plan-groups" data-testid="plan-groups">
          {order.groups.map(groupBlock)}
        </ol>
      )}
      <PlanNeeds dependencies={dependencies} agentName={agentName} />
    </div>
  );
}

// 前提の課題があるときだけ、「先に終わる必要がある課題」を 1 行で出す（承認の前も後も）。
export function PlanNeeds({
  dependencies,
  agentName,
}: {
  dependencies: readonly TreeDependency[];
  agentName: string;
}) {
  if (dependencies.length === 0) return null;
  return (
    <p className="plan-needs" data-testid="plan-needs">
      {PLAN_TASKS_NEED_FIRST}:{" "}
      {dependencies.map((d, i) => (
        <Fragment key={d.challenge_id}>
          {i > 0 ? "・" : ""}
          <a
            href={hrefOf({
              kind: "challenge",
              name: agentName,
              id: d.challenge_id,
              view: "tree",
            })}
          >
            {d.title || d.challenge_id}
          </a>
          {d.satisfied && d.status_label ? (
            <>
              {" "}
              <Tag>{d.status_label}</Tag>
            </>
          ) : null}
        </Fragment>
      ))}
    </p>
  );
}

// 1 → (2 3) → 4。2 つ以上のまとまりは囲む。番号はボタンで、押すとその行が開く。
function PlanDiagram({
  groups,
  blue,
  onPick,
}: {
  groups: readonly PlanGroup<PlanDetailTask>[];
  blue: ReadonlySet<number>;
  onPick: (id: string) => void;
}) {
  return (
    <ol
      className="plan-diagram"
      data-testid="plan-diagram"
      aria-label="タスクの進行図"
    >
      {groups.map((g, gi) => {
        const wrap = g.items.length >= 2;
        return (
          <li className="plan-diagram-group" key={g.items[0]?.number}>
            {gi > 0 && (
              <span className="plan-diagram-arrow" aria-hidden="true">
                →
              </span>
            )}
            {wrap && <span aria-hidden="true">(</span>}
            {g.items.map((item) => (
              <button
                type="button"
                key={item.task.id}
                className="plan-diagram-number"
                data-testid="plan-diagram-number"
                data-awaited={blue.has(item.number) ? "true" : undefined}
                aria-label={`${item.number} ${item.task.title}`}
                onClick={() => onPick(item.task.id)}
              >
                {item.number}
              </button>
            ))}
            {wrap && <span aria-hidden="true">)</span>}
          </li>
        );
      })}
    </ol>
  );
}

// 行を開いたところ: フローを選んだ理由と、費用の枠（値の無いものは出さない）。
function PlanTaskBody({ task }: { task: PlanDetailTask }) {
  const reason = task.flow_reason;
  const hasReason = reason !== null && reason.trim() !== "";
  return (
    <div className="plan-task-body" data-testid="plan-task-body">
      {hasReason && (
        <p>
          <b>{TASK_FLOW_REASON_HEADING}</b>
          <br />
          <span data-testid="plan-task-reason">{reason}</span>
        </p>
      )}
      {task.budget_impl_usd !== null && (
        <p data-testid="plan-task-budget-impl">
          {PLAN_IMPL_BUDGET}: <b>{formatUsd(task.budget_impl_usd)}</b>
        </p>
      )}
      {task.budget_review_usd !== null && (
        <p data-testid="plan-task-budget-review">
          {PLAN_REVIEW_BUDGET}: <b>{formatUsd(task.budget_review_usd)}</b>
        </p>
      )}
    </div>
  );
}
