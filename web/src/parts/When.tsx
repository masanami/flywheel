import { shortTime } from "../when.ts";

// 時刻の表示は、この部品 1 つで出す（#1732）。正確な値は time の dateTime に持ち、
// 文字は shortTime の書き方（「月/日 時:分」。clock・today は shortTime と同じ）。読めない値は dateTime を付けない。
export function When({
  at,
  clock,
  today,
  className,
  "data-testid": testId,
}: {
  at: string | Date;
  clock?: boolean;
  today?: Date;
  className?: string;
  "data-testid"?: string;
}) {
  const d = typeof at === "string" ? new Date(at) : at;
  const dateTime = Number.isNaN(d.getTime())
    ? undefined
    : typeof at === "string"
      ? at
      : at.toISOString();
  return (
    <time className={className} data-testid={testId} dateTime={dateTime}>
      {shortTime(at, { clock, today })}
    </time>
  );
}
