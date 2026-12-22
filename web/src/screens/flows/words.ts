import type { FlowCheck, FlowUsage } from "../../api/types.gen.ts";

// フローの画面の文言。フローの名前と本数はここにも画面のコードにも書かない（API が返す表示名と用途と対象の AI だけで決める）。

export const FLOWS_TITLE = "フロー";
export const FLOWS_LEAD =
  "タスクを実装するフローを選び、直し、結果を見比べます。";

export const TAB_LABELS = {
  list: "一覧",
  detail: "詳細",
  compare: "実績",
  bench: "ベンチマーク",
} as const;
export type FlowTab = keyof typeof TAB_LABELS;
export const FLOW_TABS: FlowTab[] = ["list", "detail", "compare", "bench"];

export const DETAIL_EMPTY_TEXT =
  "フローを選んでいません。一覧か系統樹から、フローを選んでください。";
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
  bench: "ベンチマーク（デフォルトの組）",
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
export const PIN_NOTE = "プロンプトごと固定したいときは複製を使います。";

export const LEGEND_LABEL = "凡例";
export const BENCH_LEGEND_NOTE =
  "数値はベンチマーク（デフォルトの組）の成績です。";

// 短い成績（系統樹のノードと一覧の列）。
export const BENCH_NOT_RUN_TEXT = "ベンチマークはまだ回していません";
export const BENCH_NONE_CELL = "—";
export const BENCH_IN_PROGRESS_TEXT = "（途中）";
export const BENCH_BEFORE_CHANGE_TEXT = "定義を変える前";
export const benchPassedText = (passed: number, trials: number): string =>
  `通過 ${passed} / ${trials}`;
// 1 試行あたりの時間（秒）。1 分に満たなければ秒、1 時間に満たなければ分、それ以上は時間と分。
export function benchDurationText(seconds: number): string {
  if (seconds < 60) return `${Math.round(seconds)} 秒`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} 分`;
  const m = minutes % 60;
  return m === 0
    ? `${Math.floor(minutes / 60)} 時間`
    : `${Math.floor(minutes / 60)} 時間 ${m} 分`;
}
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

// ---- 詳細（グラフ・ステップの中身・外せない線・検査の結果） ----

export const BACK_TO_LIST_TEXT = "← 一覧へ戻る";
export const SYSTEM_READONLY_TEXT =
  "システムのフローは書き換えられません。複製して直します。";
export const DERIVED_LABEL = "派生元";
export const DETAIL_LOAD_FAILED_TEXT = "このフローの詳細を読めません。";

export const DETAIL_TABS = ["def", "stats", "bench"] as const;
export type DetailTab = (typeof DETAIL_TABS)[number];
export const DETAIL_TAB_LABELS: Record<DetailTab, string> = {
  def: "定義",
  stats: "実績",
  bench: "ベンチマーク",
};
export const DETAIL_BENCH_NO_RESULTS_TEXT =
  "このフローのベンチマークは、まだ回していません。";
export const DETAIL_BENCH_NOT_RUNNABLE_TEXT =
  "このフローは、ベンチマークで回せません（タスクを実装するフローだけを回せます）。";
// ベンチマークで回せるフローの用途（API の purpose）。
export const DETAIL_BENCH_PURPOSE = "implement";

// ノードの区分（YAML の種類 → 見分ける 3 つ）。
export const CATEGORIES = ["llm", "machine", "human"] as const;
export type Category = (typeof CATEGORIES)[number];
export const CATEGORY_LABELS: Record<Category, string> = {
  llm: "エージェントに頼む",
  machine: "機械が行う",
  human: "人を待つ",
};
export const CONDITIONAL_LABEL = "条件つき";
export const LOCKED_LABEL = "外せない線";
export const LOCK_MARK = "🔒";
export const LEGEND_TITLE = "凡例";
export const REARRANGE_NOTE = "並びを変えるときは、対話で頼みます。";
export const GRAPH_LABEL = "フローのグラフ";
export const loopLabel = (n: number | null, name: string): string =>
  n === null ? `最大 ?回（${name}）` : `最大 ${n} 回`;
export const EXHAUSTED_LABEL = "上限が尽きたとき";

export const STEP_HINT = "ステップを押すと、中身が出ます。";
export const STEP_LOCKED_TEXT = "中身はシステムのもので差し替えられません。";
export const PROMPT_ORIGIN_LABELS: Record<string, string> = {
  builtin: "システム",
  folder: "複製",
  workspace_shared: "このエージェントに置いたもの",
};
export const promptOriginText = (origin: string): string =>
  PROMPT_ORIGIN_LABELS[origin] ?? origin;
export const PROMPT_UNREADABLE_TEXT = "プロンプトを読めません。";
export const SUBAGENT_SOURCE_TEXT = "システム（プラグイン）";
export const SUBAGENT_COPY_TEXT = "控えは実行に使われません";
export const SUBAGENT_NOTE =
  "サブエージェントは claude-harness のプラグインの定義が使われます。名指したサブエージェントの中から呼ばれるサブエージェントやスキルも同じで、claude-harness のバージョンに従います（上げると変わりえます）。";
export const NO_SUBAGENT_TEXT = "—";
export const BUDGET_NOTE =
  "予算は課題と委譲先の宣言の上限で止まります。定義の値はそれを超えられません。";
export const NO_VALUE_TEXT = "—";
export const budgetText = (usd: number | null): string =>
  usd === null ? NO_VALUE_TEXT : `$${usd}`;
export const GATE_NONE_TEXT = "—";
export const GATE_SUFFIX_EXHAUSTED = "（上限が尽きたとき）";

export const STEP_ROWS = {
  kind: "種類",
  prompt: "プロンプト",
  subagents: "サブエージェント",
  limits: "上限",
  gate: "通過条件",
  routes: "行き先",
} as const;
export const LIMIT_ROWS = {
  budget: "予算",
  timeout: "時間",
  loops: "戻りの回数",
} as const;

export const LOCKED_EXPLAIN_TITLE = "外せない線";
export const LOCKED_EXPLAIN_LINES = [
  "PR・レビュー待ち・マージの中身はシステムのもので、差し替えられません。",
  "既定ブランチへ入るのは、完了と反映の承認の後だけです。",
  "予算は、課題と委譲先の宣言の上限で止まります。",
] as const;

export const CHECK_TITLE = "定義の検査の結果";
export const CHECK_FAILED_TEXT = "直すまで使われません。";
export const CHECK_ROUTE_TEXT = "用意した入れる道は、人の承認の後だけ。";
export const CHECK_UNREADABLE_TEXT =
  "構文として読めないので、グラフは出せません。";
export const problemWhere = (file: string, line: number | null): string =>
  line === null ? file : `${file}:${line}`;

// ---- 複製・選べるようにする道の案内 ----

export const COPY_BUTTON_LABEL = "複製";
export const COPYING_LABEL = "複製しています…";
export const COPY_FAILED_TEXT = "複製できませんでした";
export const NOT_SELECTED_TEXT =
  "新しい名前の複製は、そのままではタスクで選ばれません。選べるようにするには、対話の欄で伝えます。";
export const COPY_COMMIT_FAILED_TEXT =
  "複製はできましたが、コミットできませんでした。";
export const COPY_COMMIT_IGNORED_TEXT =
  "複製はできましたが、Git の除外の対象なので、コミットしていません。";
export const COPY_COMMIT_NOT_GIT_TEXT =
  "複製はできましたが、Git の作業ツリーではないので、コミットしていません。";
export const copyPlacedText = (agentName: string): string =>
  `置き場所: カスタム（${agentName}）`;

// ---- 詳細での編集（プロンプトと上限） ----
export const DIRTY_MARK = "●";
export const EDIT_TOGGLE_LABEL = "編集";
export const EDIT_DONE_LABEL = "編集をやめる";
export const SAVE_LABEL = "保存";
export const SAVING_LABEL = "保存しています…";
export const SAVE_CONFIRM_TITLE = "この内容で保存しますか";
export const SAVE_CONFIRM_OK = "保存する";
export const SAVE_CONFIRM_CANCEL = "戻る";
export const SAVE_EFFECT_TEXT =
  "この後に始める委譲から効く。走っている実行は始めたときの定義のまま。";
export const SAVE_PROMPT_CHANGED_TEXT = "プロンプトを直した";
export const SAVE_REJECTED_TEXT =
  "検査を通らないため保存しませんでした。手元の直しは残してあります。";
export const SAVE_CONFLICT_TEXT =
  "ほかの経路で定義が先に変わっています。読み直して、最新の内容で操作し直してください。";
export const SAVE_FAILED_TEXT = "保存できませんでした";
export const SAVE_UNCHANGED_TEXT = "変わらないので、何も書きませんでした。";
export const SAVE_COMMIT_FAILED_TEXT =
  "ファイルは保存しましたが、コミットできませんでした";
export const SAVE_COMMIT_IGNORED_TEXT =
  "ファイルは保存しましたが、Git の除外の対象なので、コミットしていません";
export const SAVE_COMMIT_NOT_GIT_TEXT =
  "ファイルは保存しましたが、Git の作業ツリーではないので、コミットしていません";
export const DIRTY_STEP_TEXT = "保存していない直しがあります";
export const DISCARD_CONFIRM_TEXT =
  "保存していない直しがあります。捨てて移りますか。";
export const PROMPT_EDIT_LABEL = "プロンプトの本文";
export const SHARED_PROMPT_TEXT = "このプロンプトを使うステップ";
export const SHARED_LIMIT_TEXT = "この上限を使うステップ";
export const COPY_TO_EDIT_LABEL = "複製して直す";
export const COPY_TO_EDIT_BUSY_LABEL = "複製しています…";
export const SINGLE_FILE_TEXT =
  "このフローは共有のプロンプトを使うため、画面では直せません。複製すると、プロンプトごとこのフロー専用のコピーができ、直せます。";
export const LOOP_UNIT = "回";
export const savedText = (commit: string): string =>
  `保存しました（コミット ${commit}）。`;
export const SAVED_NO_COMMIT_TEXT = "保存しました。";
export const UNWRITTEN_TEXT =
  "定義に書いていないので、画面では足せません（flow.yaml に書くと直せます）。";
export const DRAFT_DROPPED_TEXT =
  "読み直した定義でプロンプトの指す先が変わっていたため、次のステップのプロンプトの直しは外しました:";
export const RELOAD_FAILED_TEXT =
  "最新の定義を読めませんでした。手元の直しは残してあります。";

// 実績の表（上の「実績」のタブ。詳細の「実績」のタブも同じ列・値の書き方を使う）。
export const METRICS_NONE_TEXT = "終わったタスクの実績は、まだありません。";
export const METRICS_NO_CURRENT_FLOW_TEXT =
  "いまあるフローで終わったタスクの実績は、まだありません。";
export const METRICS_YAML_ONLY_NOTE =
  "* は、YAML だけから作ったハッシュのバージョンです（プロンプト・出力の型・スクリプトの違いは見分けません）。";
export const METRICS_VERSION_UNKNOWN_TEXT = "不明";
export const METRICS_SOURCE_LABELS: Record<string, string> = {
  builtin: "flywheel の定義",
  workspace: "このエージェントの定義",
};
export const METRICS_FLOW_HEAD = "フロー";

// 詳細の「実績」のタブ。
export const STATS_NONE_FLOW_TEXT =
  "このフローで終わったタスクの実績は、まだありません。";
export const STATS_VERSION_UNKNOWN_HEAD = "不明";
export const STEP_TABLE_HEADS = [
  "ステップ",
  "回数",
  "結果",
  "時間（合計）",
  "時間（中央値）",
  "費用（合計）",
  "モデル",
  "effort",
] as const;

// 上のタブ「実績」の中の切り替え（「着手まで」「実装」の順。はじめは「実装」）。URL の問い合わせのキーは EVAL_QUERY_KEY（sub・view・tab と重ならない）。
export const EVAL_QUERY_KEY = "eval";
export type EvalKind = "before-start" | "implement";
export const EVAL_KINDS: EvalKind[] = ["before-start", "implement"];
export const EVAL_LABELS: Record<EvalKind, string> = {
  "before-start": "着手まで",
  implement: "実装",
};

// 「着手まで」の画面。
export const BEFORE_START_HEADING = "この変更の前と後を比べる";
export const BEFORE_START_SELECT_LABEL = "比べる変更";
export const BEFORE_START_NONE_TEXT = "比べられる変更は、まだありません。";
export const BEFORE_START_FEW_NOTE = "件数が少なめ";
export const BEFORE_START_SIDES = { before: "前", after: "後" } as const;
export const BEFORE_START_ANSWERED_LABEL = "答えた課題";
export const BEFORE_START_NO_RATIO = "—";
export const BEFORE_START_RATINGS = [
  ["good", "良い"],
  ["fair", "普通"],
  ["poor", "悪い"],
] as const;
export const BEFORE_START_REASONS = [
  ["too_much", "やりすぎ"],
  ["not_enough", "足りない"],
  ["wrong_direction", "方向が違う"],
  ["hard_to_use", "使いにくい"],
] as const;
export const BEFORE_START_TARGET_LABELS: Record<string, string> = {
  spec_draft: "仕様の下書きのやり方",
  planner: "計画の AI への指示",
  chat: "対話の AI への指示",
};
export const BEFORE_START_KIND_LABELS: Record<string, string> = {
  flywheel_update: "flywheel の更新",
  agent_customized: "このエージェントで変えたもの",
  user_document: "利用者の文書",
};

// 参考の数字（docs/features/before-start-evaluation.md の「6. 参考の数字」）。
export const BEFORE_START_REFERENCE_HEADING = "参考の数字";
export const BEFORE_START_REFERENCE_NOTE =
  "課題の難しさでも変わるので、良し悪しはアンケートと合わせて見てください";
export const BEFORE_START_REFERENCE_WAIT_NOTE =
  "オーナーの返事を待った時間や、PC が止まっていた時間も含みます";
export const BEFORE_START_REFERENCE_CHANGE_HEADING = "変化";
export const BEFORE_START_NO_CHANGE = "変化なし";
export const BEFORE_START_UP_LABEL = "増えた";
export const BEFORE_START_DOWN_LABEL = "減った";
