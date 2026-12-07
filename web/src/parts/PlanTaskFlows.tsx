import type { ApprovalSummary } from "../api/types.gen.ts";
import {
  FLOW_LABELS,
  PLAN_TASK_FLOWS_HEADING,
  PLAN_TASK_FLOW_REASON_LABEL,
  TASK_FLOW_LABEL,
  label,
} from "../labels.ts";

type PlanTask = NonNullable<ApprovalSummary["plan"]>["tasks"][number];

// 計画のタスクごとのフローと理由。フローを持つタスクが無ければ区画ごと出さない。
export function PlanTaskFlows({
  tasks,
  heading: Heading = "h3",
}: {
  tasks: PlanTask[];
  heading?: "h3" | "h4";
}) {
  const withFlow = tasks.filter((t) => t.planned_flow !== null);
  if (withFlow.length === 0) return null;
  return (
    <section aria-label={PLAN_TASK_FLOWS_HEADING} data-testid="plan-task-flows">
      <Heading>{PLAN_TASK_FLOWS_HEADING}</Heading>
      <ul>
        {withFlow.map((t) => (
          <li key={t.key} data-testid="plan-task-flow">
            <b>{t.title}</b>
            <div data-testid="plan-task-flow-name">
              {TASK_FLOW_LABEL}: {label(FLOW_LABELS, t.planned_flow ?? "")}
            </div>
            {t.flow_reason !== null ? (
              <div
                data-testid="plan-task-flow-reason"
                style={{ whiteSpace: "pre-wrap" }}
              >
                {PLAN_TASK_FLOW_REASON_LABEL}: {t.flow_reason}
              </div>
            ) : null}
          </li>
        ))}
      </ul>
    </section>
  );
}
