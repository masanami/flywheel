// 画面の外枠（左の列・上の帯・本文の枠）の語。
//
// 置き方（web/src/screens/<画面>/ の形の見本。見た目は同じ場所の <画面>.css）:
// - 画面ごとに web/src/screens/<画面>/words.ts を作り、その画面だけが使う語をここへ置く。
// - 複数の画面が使う語（読み込み中の文・区分の語など）は、これまでどおり web/src/labels.ts に置く。
// - 語の中身は変えず、置き場だけを移す。いまの画面（外枠以外）は、作り直す課題が自分の分を移す。
// - 移した語を使う側（試験を含む）は、labels.ts ではなくこのファイルから import する。

import { NOTICE_BADGE } from "../../notices.ts";

// 画面の隅の知らせの一覧の呼び名（対話の欄の札と同じ語）。
export const TOAST_LIST_LABEL = NOTICE_BADGE;
