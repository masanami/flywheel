import type { FlowCheck, FlowUsage } from "../../api/types.gen.ts";

// フローの画面の文言。フローの名前と本数はここにも画面のコードにも書かない（API が返す表示名と用途と対象の AI だけで決める）。

export const FLOWS_TITLE = "フロー";
export const FLOWS_LEAD =
  "タスクを実装するフローを選び、直し、結果を見比べます。";

export const TAB_LABELS = {
  list: "一覧",
  detail: "詳細",
  compare: "比較",
  bench: "ベンチマーク",
} as const;
export type FlowTab = keyof typeof TAB_LABELS;
export const FLOW_TABS: FlowTab[] = ["list", "detail", "compare", "bench"];

export const DETAIL_EMPTY_TEXT =
  "フローを選んでいません。一覧か系統樹から、フローを選んでください。";
export const COMPARE_NONE_TEXT =
  "「比較」は、まだありません。後の区切りで足します。";
export const BENCH_NONE_TEXT =
  "「ベンチマーク」は、まだありません。後の区切りで足します。";
export const DETAIL_NOT_FOUND_TEXT = "このフローは見つかりません。";

export const VIEW_LABELS = { table: "一覧", tree: "系統樹" } as const;
export type FlowView = keyof typeof VIEW_LABELS;

export const CUSTOM_HEADING = "カスタム";
export const DEFAULT_HEADING = "デフォルト";
// 画面には「ワークスペース」の語を出さない（エージェントと書く。build.test.ts の AC-443）。
export const DEFAULT_SUB = "すべてのエージェントで共通のフロー";
export const OTHERS_HEADING = "そのほかのフロー";
export const customSub = (agentName: string) =>
  `このエージェント（${agentName}）のフロー`;
export const DEFAULT_NOTE_TAIL = " は書き換えられません。複製して直します。";
export const SYSTEM_LABEL = "システム";
export const CUSTOM_LABEL = "カスタム";
export const EMPTY_GROUP_TEXT = "該当するフローはありません。";

export const COLUMN = {
  name: "名前",
  derived: "派生元",
  version: "バージョン",
  usage: "使われ方",
  check: "定義の検査",
  operation: "操作",
} as const;

export const NO_DERIVED_TEXT = "—";
export const DERIVED_NOT_FOUND_TEXT =
  "見つかりません（消されたか、名前が変わりました）";
export const DERIVED_CHANGED_TEXT = "派生元は複製の後に変わっています";
export const DIFF_PREFIX = "派生元との差: ";
export const DIFF_UNREADABLE_TEXT = "派生元を読めません";

export const LIST_NOTE =
  "タスクがどのフローで動くかは、計画が大きさで選びます。走っている実行は、始めたときの定義で最後まで動きます。";
export const PIN_NOTE =
  "プロンプトごと固定したいときは複製を使います。「flywheel flow export」は定義だけを書き出し、プロンプトはシステムの最新を使うので、書き出したフローのプロンプトは flywheel を上げると変わります。";

export const LEGEND_LABEL = "凡例";
export const TREE_HINT = "左が元、右が派生。";

// v0.2.0 のように数字で始まる版は v を付ける。
export const versionText = (v: string): string => (/^\d/.test(v) ? `v${v}` : v);

export const USAGE_IN_USE = "使用中";
export const USAGE_SELECTABLE = "計画で選べる";
export const USAGE_UNUSABLE = "使えない";
export const USAGE_UNREADABLE = "宣言を読めません";

// 使われ方の印（無いときは null）。
export function usageMark(u: FlowUsage): string | null {
  switch (u.state) {
    case "in_use":
      return USAGE_IN_USE;
    case "selectable":
      return USAGE_SELECTABLE;
    case "unusable":
      return USAGE_UNUSABLE;
    case "declaration_unreadable":
      return USAGE_UNREADABLE;
    default:
      return null;
  }
}

export const checkErrorCount = (c: FlowCheck): number =>
  c.error_count ?? c.problems.length;
export const errorsText = (c: FlowCheck): string =>
  `誤り ${checkErrorCount(c)} 件`;
export const CHECK_PASS_TEXT = "通過";
export const uncheckedText = (c: FlowCheck): string =>
  `検査できません${c.unchecked_reason ? `（${c.unchecked_reason}）` : ""}`;
