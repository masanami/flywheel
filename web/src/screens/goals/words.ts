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

export const GOALS_HEADING = "目標";
export const GOALS_NO_DUE = "期限なし";
export const GOALS_EMPTY_TEXT =
  "目標はまだありません。右の対話の欄で足せます。";
export const GOALS_LIST_EXAMPLE =
  "例:「目標に『依存の整理を 3 月までに』を足して」";
export const GOALS_EFFECT_NOTE =
  "目標が効くのは 2 つだけです: AI が新しい課題を提案するときの向きと、同じ優先度の中の並べ順。優先度を飛び越えて課題を先にはしません。なお、並べ順に効くようになるのは後の版です。";
export const GOALS_LIST_GUIDE =
  "目標の足し方・変え方・取り下げは、右の対話の欄で伝えてください。";

export const GOALS_ADD_LABEL = "目標を足す";
export const GOALS_SAVE_LABEL = "保存";
export const GOALS_CANCEL_LABEL = "キャンセル";
export const GOALS_WITHDRAW_LABEL = "取り下げ";
export const GOALS_WITHDRAW_CONFIRM_LABEL = "取り下げる";
export const GOALS_STATEMENT_LABEL = "目標";
export const GOALS_DUE_LABEL = "期限";
export const GOALS_DUE_PLACEHOLDER = "なくてもよい。例: 2027-03-31";
export const GOALS_STATEMENT_EMPTY_TEXT = "目標の文を入れてください。";
export const GOALS_DUE_FORMAT_TEXT =
  "期限は 2027-03-31 の形（年-月-日）で入れてください。";
export const GOALS_SAVE_FAILED =
  "保存できませんでした。文（改行なし・500 文字まで）と期限の形を確かめてください。";
export const GOALS_CONFLICT_TEXT =
  "ほかの経路で先に変わっています。上書きしていません。キャンセルして目標を開き直し、最新の内容で操作し直してください。";
// 「取り下げ」は目標を消さず取り下げる。取り下げた目標は一覧に出ないが、記録には残る。
// 理由は任意で、空のときだけこの決まった文を記録する（取り下げた目標とその理由は、対話の欄の AI が読める）
export const GOALS_WITHDRAW_REASON = "画面から取り下げた";
export const GOALS_WITHDRAW_REASON_LABEL =
  "取り下げる理由（なくてもよい。空なら「画面から取り下げた」と記録します）";
export const GOALS_WRITE_NOTE =
  "画面で変えても対話の欄で変えても、同じ記録に残ります。「取り下げ」は理由を書いて目標を取り下げます（記録には残ります）。";
