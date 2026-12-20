import type {
  BeforeStartChange,
  BeforeStartChangeItem,
  BeforeStartSide,
} from "../../api/types.gen.ts";
import {
  BEFORE_START_KIND_LABELS,
  BEFORE_START_NO_RATIO,
  BEFORE_START_TARGET_LABELS,
} from "./words.ts";

// 前か後の件数がこれより少ないとき「件数が少なめ」と出す（API の応答には持たせず、画面が決める）。
export const MIN_SAMPLE = 10;

export const isFew = (side: BeforeStartSide): boolean =>
  side.count < MIN_SAMPLE;

// 割合は、答えた課題の数を分母にした四捨五入の整数の %。答えが 0 件なら「—」（0% と見分ける）。
export function ratio(n: number, answered: number): string {
  if (answered === 0) return BEFORE_START_NO_RATIO;
  return `${Math.round((n / answered) * 100)}%`;
}

// 何を変えたか。対象と、「flywheel の更新」か変えた文書の名前。仕様の下書きのやり方の「このエージェントで変えたもの」は文書の名前が無いので、種類をそのまま書く。
export function itemLabel(item: BeforeStartChangeItem): string {
  const target = BEFORE_START_TARGET_LABELS[item.target] ?? item.target;
  const kind =
    item.kind === "user_document"
      ? (item.path ?? BEFORE_START_KIND_LABELS.user_document)
      : (BEFORE_START_KIND_LABELS[item.kind] ?? item.kind);
  return `${target}（${kind}）`;
}

export const changeLabel = (c: BeforeStartChange): string =>
  `${c.date}　${c.items.map(itemLabel).join("・")}`;
