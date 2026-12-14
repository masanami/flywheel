// 設定の画面の語。複数の画面が使う語（読み込み中の文など）は labels.ts にある。

export const SETTINGS_TITLE = "設定";
export const SETTINGS_LEAD =
  "いま効いている設定です。費用の上限（サイクル 1 回・1 回の実行）と、自動でサイクルを始めるか、自走のモードは、ここで変えられます。";
export const SETTINGS_CHANGE_GUIDE =
  "ほかの設定は右の対話の欄で伝えてください。";
export const SETTINGS_CHANGE_EXAMPLE =
  "例:「大きさ S の実装の枠を 20 USD にして」";

export const RELOAD_LABEL = "読み直す";
export const EDIT_EFFECT_NOTE =
  "保存した値は、次に設定を読んだ時点（承認の後の判定・次のサイクル）から効きます。走っているサイクルは、前の値のまま終わります。";
export const AMOUNT_INVALID_TEXT = "上限は 0 より大きい数にしてください。";
export const CONFLICT_TEXT =
  "ほかの経路で設定が先に変わっています。読み直してから、もう一度変えてください。";
export const SAVED_TEXT = "保存しました。";
export const COMMIT_FAILED_TEXT = "保存しましたが、コミットできなかった";
export const COMMIT_IGNORED_TEXT =
  "保存しました（Git の除外の対象なので、コミットしていません）。";

export const REPOS_HEADING = "リポジトリと役割";
export const REPOS_HELP =
  "改修する: Issue を取り込み、PR を作って直す。Issue を取り込むだけ: Issue は課題の候補にするが、PR は作らない。";
export const REPO_ROLE_LABELS: Record<string, string> = {
  improve: "改修する",
  ingest_only: "Issue を取り込むだけ",
};
export const NO_REPOS_TEXT = "リポジトリは宣言されていません。";

export const COST_HEADING = "費用の上限";
export const CYCLE_BUDGET_LABEL = "サイクル 1 回の上限";
export const MAX_RUN_BUDGET_LABEL = "1 回の実行の上限";
export const SIZE_BUDGET_HEADING = "大きさごとの枠";
export const SIZE_LABELS: Record<string, string> = {
  S: "S",
  M: "M",
  L: "L",
};
export const IMPL_LABEL = "実装";
export const REVIEW_LABEL = "レビュー対応";
export const COST_NOTE =
  "月の上限は置きません。使用量は対話の欄の「使用量」で見ます。";

export const AUTO_CYCLE_HEADING = "自動でサイクルを始めるか";
export const AUTO_CYCLE_LABELS = {
  on: "始める",
  off: "始めない（手で「サイクルを回す」を押したときだけ）",
} as const;

export const AUTONOMY_HEADING = "自走のモード";
export const AUTONOMY_MODES = ["cautious", "standard", "delegated"] as const;
export type AutonomyMode = (typeof AUTONOMY_MODES)[number];
export const AUTONOMY_LABELS: Record<AutonomyMode, string> = {
  cautious: "控えめ",
  standard: "標準",
  delegated: "任せる",
};
export const AUTONOMY_DESCRIPTIONS: Record<AutonomyMode, string> = {
  cautious: "止まったものはすべてすぐ人へ",
  standard: "SV がその場で対処でき、対処できないものだけ人へ",
  delegated: "SV による計画の承認の代行はまだ入っていない（いまは標準と同じ）",
};

export const PROPOSAL_HEADING = "あなた待ちに並べる提案の数";
export const proposalLimitText = (count: number): string =>
  `同時に ${count} 件まで（超える分は分類までして待たせます）`;

export const DEFAULT_MARK = "既定";
