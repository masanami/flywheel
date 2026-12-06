// 「目標と優先度」の画面の語。複数の画面が使う語（読み込み中の文など）は labels.ts にある。

export const GOALS_TITLE = "目標と優先度";
export const GOALS_LEAD =
  "AI は、まず優先度で課題の順を決めます。変えたい行は「編集」から右の対話の欄で伝えます。";
export const GOALS_CHANGE_GUIDE = "当面は右の対話の欄で伝えてください。";
export const GOALS_CHANGE_EXAMPLE =
  "例:「優先度 P3 は、手が空いたときに進めるものにして」";

export const EDIT_LABEL = "編集";
// 行の先頭の優先度の識別子（P0 など）。ポジションのファイルに書かれている行だけが対象
export const priorityIdOf = (itemText: string): string | null =>
  /^[\s*_`]*(P\d+)(?![0-9A-Za-z])/.exec(itemText)?.[1] ?? null;
export const priorityEditDraft = (id: string) =>
  `${id} の説明を次のように直して: `;

export const PRIORITIES_HEADING = "優先度";
export const PRIORITIES_SOURCE = "ポジションのファイルの節: ";
export const PRIORITIES_NOTE =
  "ポジションのファイルに書かれているとおりに出しています。書かれていない優先度は出ません。";

export const NO_SECTION_TEXT =
  "ポジションのファイルに、優先度の節（見出しに「優先度」を含むもの）が見つかりません。";
export const UNREADABLE_TEXT =
  "ポジションのファイルを読めません。エージェントの宣言の position_file とファイルの場所を確かめてください。";
