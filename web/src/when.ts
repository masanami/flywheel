// 日時を文字にする関数は、これ 1 つだけにする（画面ごとに書き方を変えない）。
// 書き方は「月/日 時:分」。ブラウザのいまの時間帯で整え、年・秒は出さない（正確な値は time の dateTime に持つ）。
// clock を付けると日付を省いて「時:分」だけ、today を渡すとその日と同じ日のときだけ日付を省く。
// 読めない値は、文字ならそのまま返す（Date なら空の文字）。
export function shortTime(
  at: string | Date,
  opts: { clock?: boolean; today?: Date } = {},
): string {
  const d = typeof at === "string" ? new Date(at) : at;
  if (Number.isNaN(d.getTime())) return typeof at === "string" ? at : "";
  const p = (n: number) => String(n).padStart(2, "0");
  const clock = `${p(d.getHours())}:${p(d.getMinutes())}`;
  if (opts.clock || opts.today?.toDateString() === d.toDateString())
    return clock;
  return `${p(d.getMonth() + 1)}/${p(d.getDate())} ${clock}`;
}
