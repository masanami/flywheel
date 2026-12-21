import type { TagTone } from "../../parts/Tag.tsx";
import type { WaitingKind } from "../../shell/waiting.ts";

export const WAITING_TITLE = "あなた待ち";
export const WAITING_READ_ERROR = "判断待ちを読めませんでした。";
export const AI_TITLE = "AI が対応中";
export const AI_EMPTY = "AI が対応中の課題はありません。";
export const AI_READ_ERROR = "AI が対応中の課題を読めませんでした。";
export const PARENT_REASON = "親のエージェントの番";
export const SUPERVISOR_REASON = "スーパーバイザーが確認中";
// 見出しの下の 1 行の説明（試作 v8 の turn.html）。並びは待ち始めた時刻の新しい順なので「大きい順」とは書かない。
export const WAITING_LEAD =
  "行を押すと中身と推奨が出て、そこでだけ押せます。「止まったまま」の行は課題の詳細を開きます。";
// ブラウザの通知の許可の案内（見出しの下）。
export const NOTIFICATION_GUIDE =
  "計画の承認・完了確認・回答・main マージの承認の待ちが増えたら、OS の通知で知らせます。";
export const NOTIFICATION_ALLOW = "通知を許可する";
export const NOTIFICATION_DENIED =
  "通知が止められています。ブラウザのサイトの設定から許可に戻せます。";
export const NOTIFICATION_UNSUPPORTED = "このブラウザでは通知を出せません。";
// 開いた行の中の、課題の詳細へのリンク。
export const DETAIL_LINK = "詳細";
// 仕様の下書きに残った問いの保留の行で、回答のボタンの代わりに出す案内。問いの数が分かるときは数も添える。
export const specDraftPointerText = (n: number) =>
  `${
    n > 0
      ? `仕様の下書きに、決めないと進まない問いが ${n} 件残っています。`
      : "仕様の下書きがあります。"
  }課題の「詳細」で個別の設問と推奨を読み、保留単位で答えてください。`;
// 問いが複数ある行の見出しに添える、残りの問いの数。
export const moreQuestionsText = (n: number) => `ほか ${n} 件の問い`;

// 課題の出どころ（core の ChallengeSource）のうち、改修の提案。
const IMPROVEMENT_SOURCE = "improvement";

// 新画面の 4 区分。課題の詳細などで使う WaitingKind とは別にする。
type WaitingCategory =
  | "completion"
  | "question"
  | "proposal"
  | "plan"
  | "other";

// 計画の承認待ちのうち、状況の応答が「提案」（proposal）とするものは「提案」の種類にする。判定は core が持つ。

export function categoryOf(row: {
  kind: WaitingKind;
  proposal?: boolean;
}): WaitingCategory {
  if (row.kind === "plan_approval" && row.proposal === true) return "proposal";
  return CATEGORY_OF[row.kind];
}

// 画面から却下を出すか。計画の承認は出す。提案は、出どころが改修の提案のときだけ出す（Issue から来た提案は「採用」「見送り」だけ）。
// 出どころが分からない間は出さない。
export function rejectableOf(row: {
  kind: WaitingKind;
  proposal?: boolean;
  source?: string;
}): boolean {
  const category = categoryOf(row);
  if (category === "plan") return true;
  return category === "proposal" && row.source === IMPROVEMENT_SOURCE;
}

// 画面に却下のボタンが無い提案に「対話の欄で伝える」を出すか。出どころを読めた提案だけ（読めていない間は出さない）。
export function rejectInChatOf(row: {
  kind: WaitingKind;
  proposal?: boolean;
  source?: string | null;
}): boolean {
  return (
    categoryOf(row) === "proposal" &&
    row.source !== undefined &&
    row.source !== null &&
    row.source !== IMPROVEMENT_SOURCE
  );
}

export const CATEGORY_OF: Record<WaitingKind, WaitingCategory> = {
  completion_approval: "completion",
  answer: "question",
  plan_approval: "plan",
  operation: "other",
  operation_question: "other",
  discrepancy: "other",
  budget: "other",
  triage: "other",
  slot: "other",
  halted_cycle: "other",
  stuck: "other",
};

// 種類の札の塗りの色（12-08 の決定: 完了確認＝青み・問い＝人の番の橙・計画＝AI の紫・提案とその他＝無色寄り）。
// あなた待ちの行と課題の詳細の判断の箱が同じ色を使う。
export const CATEGORY_TONES: Record<WaitingCategory, TagTone> = {
  completion: "confirm",
  question: "human",
  proposal: "plain",
  plan: "ai",
  other: "plain",
};

export const CATEGORY_LABELS: Record<WaitingCategory, string> = {
  completion: "完了確認",
  question: "問い",
  proposal: "提案",
  plan: "計画の承認",
  other: "その他",
};

export const OTHER_LABELS: Partial<Record<WaitingKind, string>> = {
  operation: "不可逆な操作",
  operation_question: "上げる途中の問い",
  discrepancy: "取り込み元の食い違い",
  budget: "予算の増額",
  triage: "分類",
  slot: "スロットの片付け",
  halted_cycle: "止まったサイクル",
  stuck: "止まったまま",
};

export const STALLED_LABEL = "停滞中";
export const BLOCKED_TITLE = "まだ承認できない操作";
export const CI_REASON = "CI の完了待ち";
