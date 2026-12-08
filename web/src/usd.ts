import { COST_NOTE_LABELS } from "./labels.ts";

// 費用は小数 2 桁までで、末尾の 0 を落とす（30 は「30」、11.2 は「11.2」）。
// 数だけを強調して「USD」を外に書く所（<b>{usd(n)}</b> USD）で使う。文として出すときは formatUsd を使う。
export const usd = (n: number): string => String(Number(n.toFixed(2)));

// 額の出どころ。estimated は概算、unknown は実費が未確定（上限額などで計上）。
export type CostNote = keyof typeof COST_NOTE_LABELS;

// 金額を文字にする関数は、これ 1 つだけにする（#1732）。
// 既定は「0.42 USD」（小数 2 桁まで・末尾の 0 を落とす）。dollar は対話の欄の「$0.42」（小数 2 桁を保つ。AC-154）。
// note を渡すと、額の後ろに「（概算）」「（実費未確定）」を添える。
export function formatUsd(
  n: number,
  opts: { dollar?: boolean; note?: CostNote | null } = {},
): string {
  const base = opts.dollar ? `$${n.toFixed(2)}` : `${usd(n)} USD`;
  return opts.note ? `${base}${COST_NOTE_LABELS[opts.note]}` : base;
}

// run の cost_source を添え書きの種類にする。実費（actual）・知らない値・null は添えない。
export function costNote(source: string | null): CostNote | null {
  return source === "estimated" || source === "unknown" ? source : null;
}
