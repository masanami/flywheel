import type {
  BeforeStartChange,
  BeforeStartChangeItem,
  BeforeStartReference,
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

// 参考の数字の行。まとまりは要求・仕様の下書き・計画・全体の順で、値の並びも仕様の表の順。
export type ReferenceUnit = "times" | "items" | "usd" | "hours";
export interface ReferenceRow {
  key: keyof BeforeStartReference;
  label: string;
  unit: ReferenceUnit;
}
export const REFERENCE_GROUPS: { label: string; rows: ReferenceRow[] }[] = [
  {
    label: "要求",
    rows: [
      {
        key: "decision_changes",
        label: "課題にした後の決め直しの回数",
        unit: "times",
      },
      { key: "chat_cost_usd", label: "対話の費用", unit: "usd" },
    ],
  },
  {
    label: "仕様の下書き",
    rows: [
      { key: "criteria_count", label: "完成の確認項目の数", unit: "items" },
      {
        key: "criteria_per_request_item",
        label: "依頼 1 項目あたりの確認項目の数",
        unit: "items",
      },
      { key: "draft_attempts", label: "下書きを書いた回数", unit: "times" },
      { key: "draft_questions", label: "出た問いの数", unit: "items" },
    ],
  },
  {
    label: "計画",
    rows: [
      { key: "request_differences", label: "依頼と違う点の数", unit: "items" },
      { key: "replans", label: "計画の作り直しの回数", unit: "times" },
      {
        key: "plan_rejections",
        label: "オーナーの差し戻しの回数",
        unit: "times",
      },
    ],
  },
  {
    label: "全体",
    rows: [
      {
        key: "draft_and_plan_cost_usd",
        label: "下書きと計画の費用",
        unit: "usd",
      },
      { key: "wait_hours", label: "待機時間（中央値）", unit: "hours" },
    ],
  },
];

// 値の出し方。記録のある課題が無い値（null）は「—」で、0 と見分ける。
export function formatReference(v: number | null, unit: ReferenceUnit): string {
  if (v === null) return BEFORE_START_NO_RATIO;
  switch (unit) {
    case "times":
      return `${v.toFixed(1)} 回`;
    case "items":
      return `${v.toFixed(1)} 件`;
    case "hours":
      return `${v.toFixed(1)} 時間`;
    case "usd":
      return `$${v.toFixed(2)}`;
  }
}

// 変化の割合: （後 − 前）÷ 前を、四捨五入した整数の % と上下の矢印で示す。
// どちらかが null のときと、前が 0 で後が 0 でないときは「—」。前と後が同じなら「変化なし」。
export type ReferenceChange =
  | { kind: "none" }
  | { kind: "same" }
  | { kind: "up" | "down"; percent: number };
export function referenceChange(
  before: number | null,
  after: number | null,
): ReferenceChange {
  if (before === null || after === null) return { kind: "none" };
  if (before === after) return { kind: "same" };
  if (before === 0) return { kind: "none" };
  // 浮動小数の誤差（12.4999…）で四捨五入が外れないよう、桁を丸めてから整数にする。
  const percent = Math.round(
    Number(((Math.abs(after - before) / before) * 100).toFixed(6)),
  );
  return { kind: after > before ? "up" : "down", percent };
}
