// 待ち始めた時刻から、「n 時間待ち」（1 時間未満は「n 分待ち」）の文を作る。停滞中かの判定は core の値で、ここは表示だけ。
// 時刻が無い行は null（何も出さない）。未来の時刻・1 分未満は「1 分待ち」にそろえる。
export function formatWaited(
  waitStartedAt: string | null,
  now: number,
): string | null {
  if (waitStartedAt === null) return null;
  const started = Date.parse(waitStartedAt);
  if (Number.isNaN(started)) return null;
  const minutes = Math.max(1, Math.floor((now - started) / 60_000));
  if (minutes < 60) return `${minutes} 分待ち`;
  return `${Math.floor(minutes / 60)} 時間待ち`;
}
