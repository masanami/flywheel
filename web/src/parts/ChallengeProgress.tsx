import type { Progress } from "../api/types.gen.ts";
import {
  PROGRESS_REASON_LABELS,
  label,
  otherRunningTasksText,
  progressCategoryLabel,
  stepText,
} from "../labels.ts";
import { Tag } from "./Tag.tsx";
import { When } from "./When.tsx";

// 課題の区分は一覧・詳細とも card.progress のみから表示する。
export function ProgressCategory({
  progress,
  state,
}: { progress: Progress | null; state: string }) {
  const category = progress?.category;
  if (category != null) {
    return (
      <Tag className="status-pill" data-testid="progress-category">
        {progressCategoryLabel(category)}
      </Tag>
    );
  }
  if (progress?.planning)
    return <span data-testid="progress-category">AI が計画を作っています</span>;
  if (progress?.ai_blocked)
    return <span data-testid="progress-category">AI からは進めません</span>;
  // 完了・取り下げは活動中の区分を持たない。その他の区分欠落は推測しない。
  if (state === "done" || state === "withdrawn")
    return (
      <Tag className="status-pill">
        {state === "done" ? "完了" : "取り下げ"}
      </Tag>
    );
  return (
    <Tag className="status-pill" data-testid="progress-category">
      区分を確認できません
    </Tag>
  );
}

export function ProgressDetails({ progress }: { progress: Progress }) {
  const {
    step,
    tasks_done,
    tasks_total,
    stop_reason,
    queued_reason,
    resume_at,
    ai_handling,
  } = progress;
  return (
    <>
      {step?.id && (
        <span className="progress-step-cell">
          <Tag data-testid="progress-step">{stepText(step)}</Tag>
          {step.other_running_tasks > 0 && (
            <small className="progress-others" data-testid="progress-others">
              {otherRunningTasksText(step.other_running_tasks)}
            </small>
          )}
        </span>
      )}
      {(tasks_done != null || tasks_total != null) && (
        <span>
          タスク{" "}
          {tasks_done != null && <b data-testid="tasks-done">{tasks_done}</b>}
          {tasks_done != null && tasks_total != null && " / "}
          {tasks_total != null && (
            <b data-testid="tasks-total">{tasks_total}</b>
          )}
        </span>
      )}
      {stop_reason && <span>{label(PROGRESS_REASON_LABELS, stop_reason)}</span>}
      {queued_reason && (
        <span>{label(PROGRESS_REASON_LABELS, queued_reason)}</span>
      )}
      {resume_at && (
        <span>
          再開: <When at={resume_at} />
        </span>
      )}
      {ai_handling && <span>AI が対応中</span>}
    </>
  );
}
