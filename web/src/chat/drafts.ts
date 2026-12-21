// 「対話の欄で伝える」が入力欄へ入れる下書きの文面を作る（文面はここだけで作る）。
// 下書きは送らない。承認するか・答え・額は画面が決めて書かず、人が書き足す。コマンドは入れない。
// 文面の表は docs/features/no-command-guidance.md の「対話の欄に入れる下書き」。

// 題名や要約の中の改行は空白にする（下書きの 1 行が崩れないように）。
export const oneLine = (text: string): string =>
  text.replace(/\s*[\r\n]+\s*/g, " ").trim();

// 題名（要約）を読めないときは、代わりに ID を入れる。
export const nameOrId = (name: string | null | undefined, id: string): string =>
  oneLine(name ?? "") || id;

// 複製したフロー・計画で選べないカスタムのフローを、計画で選べるようにして、と頼む。
export const flowSelectableDraft = (
  displayName: string | null | undefined,
  flowName: string,
): string => `「${nameOrId(displayName, flowName)}」を計画で選べるようにして`;

const QUESTION_LIMIT = 60;

// 下書きに入れる問いの呼び名。見出しを読めていれば見出し、無ければ問いの文の最初の行。
// 60 字を超えたら 60 字で切って「…」を付ける。
export function questionLabel(
  heading: string | null | undefined,
  question: string,
): string {
  const h = oneLine(heading ?? "");
  const firstLine =
    question
      .split(/\r?\n/)
      .map((l) => l.trim())
      .find((l) => l !== "") ?? "";
  const text = h || firstLine;
  const chars = [...text];
  return chars.length > QUESTION_LIMIT
    ? `${chars.slice(0, QUESTION_LIMIT).join("")}…`
    : text;
}

// 課題の問い。
export const holdQuestionDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
  holdId: string,
  heading: string | null | undefined,
  question: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」の問い「${questionLabel(heading, question)}」（${holdId}）に答えます。\n答え: `;

// タスクの問い。
export const taskHoldQuestionDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
  taskTitle: string | null | undefined,
  taskId: string,
  holdId: string,
  heading: string | null | undefined,
  question: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」のタスク「${nameOrId(taskTitle, taskId)}」の問い「${questionLabel(heading, question)}」（${holdId}）に答えます。\n答え: `;

// 開いている保留が読めない回答待ちのタスク。
export const taskWaitingDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
  taskTitle: string | null | undefined,
  taskId: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」のタスク「${nameOrId(taskTitle, taskId)}」の回答待ちについて伝えます。\n内容: `;

// 計画の論点の問い。
export const planQuestionDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」の計画の問いに答えます。\n答え: `;

// 提案の却下。
export const proposalRejectDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」の提案を却下します。\n理由: `;

// 予算の増額。
export const budgetDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」の予算の枠を増やします。\n増やす額（USD）: `;

// 不可逆操作。承認するかは空けておく。
export const operationDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
  summary: string | null | undefined,
  operationId: string,
): string =>
  `「${nameOrId(challengeTitle, challengeId)}」の操作「${nameOrId(summary, operationId)}」（${operationId}）について答えます。\n承認するか: `;

// 仕様の下書きの問い。selected を渡さないとき（説明の無い前からある保留）は、いまの形「Q<番号>: <推奨の選択肢の見出し>」のまま。
// selected（問いごとの選択肢の番号。1 始まり。範囲外の問いはおすすめ）を渡したとき（問いごとに選べる保留）だけ、
// 「Q<番号> <題名>: 選択肢 <番号> <選択肢の短い名前>」の形で、いま選んでいる答えを入れる。題名の無い問いは「Q<番号>: …」。
// 短い名前は読む文の選択肢の名前で、読む文が無い問い（全文で出す問い）は選択肢の見出し。送信はしない。
export const specDraftQuestionsDraft = (
  challengeTitle: string | null | undefined,
  challengeId: string,
  holdId: string,
  questions: readonly {
    options: readonly { label: string }[];
    recommended: number;
    title?: string | null;
    owner_text?: { options: readonly { name: string }[] } | null;
  }[],
  selected?: readonly number[],
): string =>
  [
    `「${nameOrId(challengeTitle, challengeId)}」の仕様の下書きの問い（${holdId}）に、次のとおり答えます。`,
    ...questions.map((q, i) => {
      if (selected === undefined)
        return `Q${i + 1}: ${oneLine(q.options[q.recommended - 1]?.label ?? "")}`;
      const n = selected[i];
      const choice =
        n !== undefined && n >= 1 && n <= q.options.length ? n : q.recommended;
      const name = oneLine(
        q.owner_text?.options[choice - 1]?.name ??
          q.options[choice - 1]?.label ??
          "",
      );
      const title = oneLine(q.title ?? "");
      return `Q${i + 1}${title === "" ? "" : ` ${title}`}: 選択肢 ${choice} ${name}`.trimEnd();
    }),
  ].join("\n");

// スロットの片付け。
export const slotDraft = (rowTitle: string): string =>
  `「${oneLine(rowTitle)}」の作業場所の片付けについて伝えます。\n内容: `;

// 取得済みの問いの一覧（横断の questions）から、同じエージェント・課題・保留の見出しを引く。無ければ null。
export const questionTitleOf = (
  questions:
    | {
        questions: readonly {
          workspace?: string;
          challenge_id: string;
          hold_id: string;
          question_title: string | null;
        }[];
      }
    | null
    | undefined,
  agentName: string,
  challengeId: string,
  holdId: string,
): string | null =>
  questions?.questions.find(
    (q) =>
      q.workspace === agentName &&
      q.challenge_id === challengeId &&
      q.hold_id === holdId,
  )?.question_title ?? null;
