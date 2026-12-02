import type { TASK_ACTIVITY_CODES, TaskActivity } from "./api/types.gen.ts";
import { label } from "./labels.ts";

// 「いま実際に動いているか」の表示。進捗（着手済み・検証待ちなど）とは別の軸で、区分は core が導いた値をそのまま出す。
// 「実行中」の文言・緑の表示・動きのある印は、実際に動いている区分（ai_working・machine_processing）だけに使う。
type ActivityKind = (typeof TASK_ACTIVITY_CODES)[number];

export const ACTIVITY_LABELS: Record<ActivityKind, string> = {
  ai_working: "AI 稼働中",
  machine_processing: "機械の処理中",
  awaiting_human: "人の判断待ち",
  awaiting_resume: "再開待ち",
  unconfirmed: "確認が途絶えた",
};

// 区分の意味を一言で（文言だけで状態を区別できるように、色や動きに頼らない補足）。
export const ACTIVITY_HINTS: Record<ActivityKind, string> = {
  ai_working: "AI が作業しています",
  machine_processing: "AI を使わない処理を実行しています",
  awaiting_human: "あなたの回答・承認を待っています（動いていません）",
  awaiting_resume: "動いていません。サイクルが動けば続きます",
  unconfirmed: "最後の情報しかなく、いま動いているか確かめられません",
};

export const LIVE_ACTIVITIES: readonly string[] = [
  "ai_working",
  "machine_processing",
];

export function isLive(a: TaskActivity | null | undefined): boolean {
  return a != null && LIVE_ACTIVITIES.includes(a.kind);
}

function hhmm(iso: string): string | null {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return null;
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}`;
}

// 「最終確認 HH:MM」。確認した時刻が無ければ null。
export function confirmedText(a: TaskActivity): string | null {
  if (a.confirmed_at === null) return null;
  const t = hhmm(a.confirmed_at);
  return t === null ? null : `最終確認 ${t}`;
}

export function ActivityBadge({
  activity,
  testid = "activity",
}: {
  activity: TaskActivity | null | undefined;
  testid?: string;
}) {
  if (activity == null) return null;
  const confirmed = confirmedText(activity);
  const showConfirmed =
    confirmed !== null && (activity.kind === "unconfirmed" || isLive(activity));
  return (
    <span
      className="activity-badge"
      data-activity={activity.kind}
      data-testid={testid}
      title={label(ACTIVITY_HINTS, activity.kind)}
    >
      <span className="activity-dot" aria-hidden="true" />
      {label(ACTIVITY_LABELS, activity.kind)}
      {activity.kind === "awaiting_resume" && !activity.cycle_running
        ? "（サイクル停止中）"
        : ""}
      {showConfirmed ? (
        <small className="activity-confirmed" data-testid={`${testid}-at`}>
          {" "}
          {confirmed}
        </small>
      ) : null}
    </span>
  );
}
