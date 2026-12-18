import type { HoldExplanation, HoldOption } from "../api/types.gen.ts";

// 説明を持つ問いの値の読み方（部品から切り出した、画面に依存しない関数）。

export const NONE_TEXT = "ありません";

type WithExplanation = { explanation?: HoldExplanation | null };

// 説明を持つ問いか。持たない問い（前からある問い・対象外の問い）は今の表示のまま。
export const hasExplanation = (h: WithExplanation): boolean =>
  h.explanation !== undefined && h.explanation !== null;

// 選択肢の識別に対応する説明の選択肢（表示名と、選ぶと何が起きるか）。無ければ識別をそのまま表示名にする。
export const explainedOption = (
  ex: HoldExplanation,
  id: string,
): { label: string; effect: string } => {
  const o = ex.options.find((x) => x.id === id);
  return o ? { label: o.label, effect: o.effect } : { label: id, effect: "" };
};

// おすすめの欄の文。表示名と理由。無ければ「ありません」。
export const recommendationText = (ex: HoldExplanation): string =>
  ex.recommendation === null
    ? NONE_TEXT
    : `${explainedOption(ex, ex.recommendation.option_id).label}。${ex.recommendation.reason}`;

// 回答に添えた文。保存される回答は、選んだ選択肢の元の値（label）に、添えた文があれば改行とその文が続く形。
// 元の値は選択肢の識別で引いて取り除く（元の値だけなら添えた文は無い）。
export const answerNote = (
  answer: string | null,
  answerOption: string | null,
  options: readonly HoldOption[],
): string | null => {
  if (answer === null) return null;
  const raw = options.find((o) => o.id === answerOption)?.label;
  let rest = answer;
  if (raw !== undefined && raw !== "" && answer.startsWith(raw))
    rest = answer.slice(raw.length);
  else if (answerOption !== null && answer === answerOption) rest = "";
  const note = rest.trim();
  return note === "" ? null : note;
};
