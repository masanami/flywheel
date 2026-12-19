// 「任せた判断」の画面と、行の部品（parts/DecisionRow.tsx）の語。仕様は docs/features/supervisor-provisional-decisions.md §10・§13。

export const DECISIONS_TITLE = "任せた判断";
export const DECISIONS_LEAD =
  "監督役があなたの代わりに決めたことのうち、見てほしいものを課題ごとに並べます。急ぎではないので、時間のあるときに確かめてください。仕事は止まりません。";
export const NOTHING_TO_CHECK_TEXT = "確かめるものはありません";
export const NO_REASON_TEXT = "理由の記録はありません";
export const NO_ALTERNATIVES_TEXT = "ほかの案の記録はありません";

export const REASON_LABEL = "理由";
export const ALTERNATIVES_LABEL = "ほかの案";
export const QUESTIONS_LABEL = "問い";
export const DECISION_LABEL = "決めたこと";
export const BASIS_LABEL = "根拠";
export const NO_BASIS_TEXT = "根拠の記録はありません";

export const CORRECT_LABEL = "直す";
export const CORRECT_CANCEL_LABEL = "直すのをやめる";
export const CORRECT_TEXT_LABEL = "直しの文";
export const CORRECT_SUBMIT_LABEL = "この直しを送る";
export const CORRECT_SUBMITTING_LABEL = "送っています…";

export const confirmAllLabel = (n: number): string =>
  `残りの ${n} 件をまとめて認める`;
export const CONFIRMING_LABEL = "認めています…";
export const DRAFT_BLOCKS_CONFIRM_TEXT =
  "書きかけの直しがあるので、まとめて認められません。直しを送るか、やめてください。";
export const confirmedText = (n: number): string => `${n} 件を認めました。`;
export const CONFLICT_RELOADED_TEXT =
  "見せた後に、この課題の確かめるものが変わっていました。読み直したので、いまの内容を見てから、もう一度操作してください（何も変えていません）。";
export const STALE_RELOADED_TEXT =
  "この仮決めはすでに確かめ済みか、状態が変わっていました。読み直しました。";

export const recordOnlyText = (n: number): string => `記録だけのもの: ${n} 件`;
export const RECORD_ONLY_ONLY_HEADING =
  "見てほしいものが無い課題（記録だけのもの）";
export const recordOnlyOnlyText = (n: number): string =>
  `記録だけのもの: ${n} 件`;

export const OPEN_CHALLENGE_LABEL = "課題を開く";

export const CHALLENGE_STATUS_LABEL: Record<string, string> = {
  unclassified: "未分類",
  classified: "分類済",
  awaiting_plan_approval: "計画の承認待ち",
  in_progress: "進行中",
  verifying: "検証中",
  awaiting_completion_approval: "完了確認待ち",
  done: "完了",
  awaiting_human: "対応待ち",
  withdrawn: "取り下げ",
};
export const statusLabel = (code: string): string =>
  CHALLENGE_STATUS_LABEL[code] ?? code;

// 直した後に起きたこと（行に示す文）。
export const replanOutcome = "直しを受け付けました。計画を作り直します。";
export const newChallengeOutcome = (id: string): string =>
  `直しを受け付けました。新しい課題 ${id} を作りました。`;
export const noneOutcome =
  "直しを記録しました（取り下げた課題なので、記録だけです）。";
export const outcomeText = (
  effect: string | null,
  challengeId: string | null,
): string => {
  if (effect === "replan") return replanOutcome;
  if (effect === "new_challenge" && challengeId !== null)
    return newChallengeOutcome(challengeId);
  return noneOutcome;
};
export const REFUSED_PREFIX = "直せませんでした";
