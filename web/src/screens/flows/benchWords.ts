// 「ベンチマーク」のタブの文言。題材の数・回数・フローの名前はここにも画面のコードにも書かない（API の値で決める）。

export const BENCH_LEAD_1 =
  "同じ題材を、選んだフローで回して成績を出します。フローを選ぶ目安にします。";
export const BENCH_LEAD_2 = "実装とレビューの往復までを回し、PR は出しません。";

export const BENCH_SECTION_RUN = "実行する";
export const BENCH_SECTION_PROGRESS = "進み具合";
export const BENCH_SECTION_RESULTS = "成績";

// 題材の組の名前（API の内部の名前 → 表示名）。知らない名前はそのまま出す。
const SET_LABELS: Record<string, string> = {
  default: "デフォルト",
  full: "フル",
};
export const SET_NAMES = ["default", "full"] as const;
export const setLabel = (name: string): string => SET_LABELS[name] ?? name;
export const setSizeText = (cases: number, repeats: number): string =>
  `${cases} 題材・${repeats} 回ずつ`;
export const SET_CHOICE_LABEL = "題材の組";

export const PROGRESS_NONE_TEXT = "回しているベンチマークはありません。";
export const STATE_LABELS: Record<string, string> = {
  running: "実行中",
  waiting_cycle: "サイクル待ち",
  stopped: "止めてある",
  interrupted: "中断",
};
export const SHOWN_STATES = Object.keys(STATE_LABELS);
export const STOP_REASON_LABELS: Record<string, string> = {
  manual: "手で止めた",
  budget: "費用の上限",
};
export const WAIT_REASON_LABELS: Record<string, string> = {
  cycle_running: "開発のサイクルが動いている",
};
export const progressHeading = (id: string, set: string): string =>
  `${id}・${setLabel(set)}`;
export const flowProgressText = (finished: number, total: number): string =>
  `終わった試行 ${finished} / ${total}`;

export const RESULTS_NONE_TEXT = "この組の成績は、まだありません。";
export const tableHeading = (set: string, version: string): string =>
  `${setLabel(set)}（版 ${version}）`;
export const RESULT_HEADS = {
  flow: "フロー",
  date: "回した日",
  passed: "通過",
  cost: "1 試行あたりの費用",
  duration: "1 試行あたりの時間",
  rework: "1 試行あたりの手戻り",
  durationPerPassed: "通過 1 試行あたりの時間",
  costPerPassed: "通過 1 試行あたりの費用",
  condition: "条件",
  cases: "題材ごと",
} as const;
export const UNFINISHED_TEXT = "（途中）";
export const RANGE_LABEL = "幅";
export const missingText = (n: number): string => `（記録なし ${n} 試行）`;
export const CONDITION_LABELS = {
  model: "モデル",
  effort: "effort",
  source: "定義の出どころ",
  hash: "ハッシュ",
} as const;
export const CASES_BUTTON_OPEN = "題材ごと";
export const CASES_BUTTON_CLOSE = "題材ごとを閉じる";
export const CASES_LOADING_TEXT = "読み込んでいます…";
export const CASES_NONE_TEXT = "題材ごとの結果は、まだありません。";
export const RESULT_WORDS: Record<string, string> = {
  passed: "通過",
  failed: "未通過",
  cancelled: "取り消し",
};
export const NO_RESULT_TEXT = "結果なし";
export const RANGE_NOTE = "幅は、もう一度回したときに入りそうな範囲です。";
export const PER_PASSED_NOTE =
  "通過 1 試行あたりは、時間と費用の合計を、通過した試行の数で割った値です。";
