package invoker

// このファイルは #82（親要件 #77・docs/features/m3-invoker-delegation.md
// §指示文の歯止め）が定める、判断点ごとの指示文と J3 ブリーフの固定の節の
// 雛形の置き場・embed・分量の検査を持つ。
//
//   - 判断点ごとの指示文と固定の節の雛形は internal/invoker/prompts/ 配下の
//     ファイルとして置き、embed でバイナリに埋め込む（実行時にワークスペースや
//     プラグインから読まない。AC「実行時に指示文をワークスペースから読まない」）。
//   - J1・J2 の指示文の本文は #84・#85、J3〜J5・固定の節の本文は S2・S3 が書く。
//     本チケットは「検査を通る最小限の雛形」だけを置く。
//   - 分量の上限・置き場の空回り防止（想定外のファイル混入・欠落の検出）は
//     CheckPromptSizes が担う。fs.FS を受け取る形にし、本物の embed でも
//     フィクスチャ（fstest.MapFS）でも同じ関数を通す（検査関数を2つ持たない）。
//
// 【決定 2026-09-28 親（#84）】Instructions・BuildStdin を呼んで標準入力を
// 組み立てるのは internal/invoker.Launcher.InvokeJudgment 自身である
// （launch.go の buildJudgmentStdin）。core.RunJudgmentInput／
// JudgmentLaunchInput は「判断点の種類」（Judgment）と「データの区画の一覧」
// （Sections []core.JudgmentDataSection。ラベルと本文の組）だけを invoker へ
// 渡し、invoker が in.Judgment から Instructions(j) を読み、
// core.JudgmentDataSection を DataSection へ写して BuildStdin(instructions,
// sections) を呼ぶ。この形なら CLAUDE.md の import の向きの規約
// （internal/cli が internal/invoker を import してよいのは New・
// NewLauncher の組み立てと ErrClaudeNotFound の写像だけ・internal/core は
// internal/invoker を import しない）をどちらも変えずに済む。呼び出し元
// （#84 の J1・将来の J2 以降）は Sections を組み立てて RunJudgmentInput へ渡す
// だけでよい。Sections が空のとき（#81 時点の呼び出し元・テストとの互換）は
// 既存の Stdin をそのまま使う経路を残す（buildJudgmentStdin 参照）。

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/masanami/flywheel/internal/core"
)

//go:embed prompts
var promptsFS embed.FS

// promptsSubFS は promptsFS を "prompts" 配下にルートし直した fs.FS を返す
// （返り値のパスは "j1.md"・"brief/decider.md" のように prompts/ を含まない。
// CheckPromptSizes・フィクスチャの fstest.MapFS と同じ形にそろえるため）。
func promptsSubFS() (fs.FS, error) {
	return fs.Sub(promptsFS, "prompts")
}

// judgmentPromptFile は判断点ごとの指示文ファイル名（prompts/ 直下、
// promptsSubFS からの相対パス）。
var judgmentPromptFile = map[core.JudgmentPoint]string{
	core.JudgmentJ1:  "j1.md",
	core.JudgmentJ2:  "j2.md",
	core.JudgmentJ3:  "j3.md",
	core.JudgmentJ5:  "j5.md",
	core.JudgmentJ6:  "j6.md",
	core.JudgmentJ8:  "j8.md",
	core.JudgmentSV:  "sv.md",
	core.JudgmentJ10: "j10.md",
}

// judgmentPromptLimit は判断点ごとの指示文の分量の上限（バイト。UTF-8）
// 値は下の表が正で、仕様の文書には書き写さない。上げるときは、足した後の本文のバイト数に歯止めの余白 300 バイトを足した値にする。
// （J1: 4941B・J2: 13312B（13KiB）・J3: 8KiB・J5: 11717B・J6: 6KiB・J8: 6KiB・SV: 7KiB・J10: 6KiB。この並びは当時の値で、下の行が引き上げの経緯。
// J1 は要求と Issue の前半（S3a）で、4096 に、j1.md へ足した節「区切り 1 つに収まるか」の 589 バイトを足した 4685 へ引き上げた（天井は 5120）。
// J1 は flywheel#1426 で、同じ節の収まらない基準を大きさだけに直した（節は 845 バイト）ので、4096 に節のバイト数を足した 4941 へ引き上げた。
// J5 は #466 で 8KiB、#565 で 9KiB、#563 で 9.5KiB、#654 で 10.5KiB、#629 で 11354B（#654 の 10752 に、#629 で j5.md へ足した 602 バイトを足した値）へ引き上げた。
// J5 は core の見直し（区切り S3a）で、11354 に、j5.md へ足した区画「委譲先が値で返したこと」の説明の 363 バイトを足した値へ引き上げた。
// J5 は S3b のタスクの検証で、j5.md へ足した区画「対応する取り込み元」の説明とタスクの検証の扱いの 629 バイトを足した 12346 へ引き上げた。
// J5 は S3b の課題の単位の確かめで、j5.md へ足した課題の単位の確かめの扱い（692 バイト）を足した 13038 へ引き上げた。
// J5 は S3c のコンフリクトの解消の確かめで、j5.md へ足した節（746 バイト）を足した 13784 へ引き上げた。
// J5 は S3c のコンフリクトの解消の確かめの入力の区画の名前を j5.md へ足した（689 バイト）ので、14473 へ引き上げた。
// J5 は S4b-2 の条件をフォローアップへ回す手で、j5.md へ足した、タスクの検証の区分つきの条件と区画「フォローアップへ回した条件（判定から外す）」の説明（275 バイト）と余り 300 バイトを足した 15048 へ引き上げた。
// J5 は完了の検証の入力へフローの品質ゲートの記録を載せるので（#1520）、j5.md へ足した区画「照合の結果」の読み方（364 バイト）を足した 15412 へ引き上げた。
// J5 は完了の検証の入力へフローの Linux の CI の記録も載せるので（#1536）、j5.md へ足した読み方（Linux の CI の結果ごとの判断・落ちたがログが無いとき・宣言の変更を含むときの扱いを含む 1083 バイト）と余り 300 バイトを足した 16271 へ引き上げた。
// J5 は完了確認の本文を書かせるので（#1576）、j5.md へ足した節（1024 バイト）を足した 17295 へ引き上げた。
// J5 は課題の単位の確かめへ昇格前の検査の記録を載せるので（flywheel#1766）、j5.md へ読み方（252 バイト）を足した本文（17239 バイト）に、余白 300 バイトを足した 17539 にした。
// J5 は完了の検証が、計画が外した元の達成条件を判定に使わないよう、j5.md へ足した区画「達成条件」と区画「承認済みの計画の本文」の読み方（642 バイト）を足した本文（17801 バイト）に、余白 300 バイトを足した 18101 にした。
// J5 は統合先へ入れる作業で、未完了のチェックがあることだけを理由に満たしていない・判断できないを選ばないよう、j5.md へ足した箇条（365 バイト）を足した本文（18517 バイト）に、余白 300 バイトを足した 18817 にした。
// J5 は承認の後の検査の失敗の直しを確かめるので、j5.md へ足した節（994 バイト）を足した本文（19511 バイト）に、余白 300 バイトを足した 19811 にした。
// J2 は S3b の完了の差し戻しで、j2.md へ足した区画「人間の成果物の差し戻し」の説明（287 バイト）を足した 13599 へ引き上げた。
// J2 は S3b の計画の作り直しで、j2.md へ足した区画「課題の単位の確かめの指摘」「済みのタスク」の説明（区画の説明と、作り直し全体で済みのタスクをやり直さない旨の 1 文の計 579 バイト。完了の差し戻しの区画にあった同じ旨の文は、この 1 文へ整理した）を足した 14178 へ引き上げた。
// J2 は S3b の仕上げ 3 で、j2.md へ足した、統合先を使う計画のタスクのリポジトリを 1 つにそろえる旨（219 バイト）を足した 14397 へ引き上げた。
// J2 は core の見直し（区切り S2a。flywheel#749）で、12288 に、j2.md へ足した区画「問いと回答」の説明の 194 バイトを足した値へ引き上げた。
// J2 は S2b の取り込み元の子の区画と source の書き方（j2.md へ 511 バイト）で、13312（13KiB）へ引き上げた。
// J2 は S4c-1 の「足す」の形の呼び出しで、j2.md へ足した節（825 バイト）に、歯止めの余白 300 バイトを足した 15221 へ引き上げた。
// J2 は S4c-1 の仕上げで、j2.md へ足した上限と理由・expand_after の書き方・「足す」の形の規律（794 バイト）に、歯止めの余白 300 バイトを足した 16315 へ引き上げた（足した節の分だけ）。
// J2 は S4c-1 の指摘の直しで、j2.md の「足す」の形の節が読む区画の一覧へ足した「保留の記録」の説明（126 バイト）を足した 16441 へ引き上げた。
// J2 は S4c-2 で、j2.md へ足した出どころがフォローアップの足す依頼の説明（434 バイト）を足した 16875 へ引き上げた（足した節の分だけ）。
// J2 は flywheel#1210 で、j2.md へ足したタスクの文字数の上限（108 バイト）を足した 16983 へ引き上げた（足した文の分だけ）。
// J2 は計画がフローを選ぶ口（フローの形の操作の flow_reason の書き方と簡略なフローの基準）で、j2.md へ足した 730 バイトに余白 300 バイトを足した 17713 へ引き上げた（足した文の分だけ）。
// J2 は受入基準の網羅の検査で、j2.md へ足した分け方の比べ方・区画「受入基準」と covers・deferred_criteria の書き方・仕様の文書の扱い（1736 バイト）に、歯止めの余白 300 バイトを足した 19449 へ引き上げた（足した文の分だけ）。
// J2 は区画「受入基準」の済みの印で、受け持ちの確かめ方の回避策の文を済みの印の読み方へ差し替えた本文（19143 バイト）に、歯止めの余白 300 バイトを足した 19443 にした。
// J2 は仕様の下書きで、j2.md へ足した、下書きをリポジトリへ入れるタスクの決め方（715 バイト）を足した本文（19858 バイト）に、歯止めの余白 300 バイトを足した 20158 にした（天井は 20480）。
// J2 は下書きを入れた後の見分け方を、前の計画の本文から区画「受入基準」の行へ差し替えた本文（19789 バイト）に、歯止めの余白 300 バイトを足した 20089 にした。
// J2 は下書きづくりへ回す判定で、j2.md へ足した基準と出力の欄の書き方・区画の説明（1396 バイト）を足した本文（21185 バイト）に、歯止めの余白 300 バイトを足した 21485 にした（天井は 21504。20480 の天井を置き換えた）。
// S3b で旧来の取りまとめ Issue の起票手順を外した本文（20718 バイト）に余白 300 バイトを足し 21018 にした。
// J2 は計画が読んだ main の位置と古さを本文へ書く点検（flywheel#1545。j2.md へ 476 バイト。読んだ複製の位置の求め方と未確認の扱いを含む）で、本文（21195 バイト）に余白 300 バイトを足した 21495 にした。
// J2 は計画の承認の本文の書き方（flywheel#1577）を足し、行動を変えない文を削った本文（21194 バイト）に、余白 300 バイトを足した 21494 にした（天井は 21504 のまま）。
// J2 は flywheel#1669 で、出どころがフォローアップの足す依頼の節を外した本文（20790 バイト）に、余白 300 バイトを足した 21090 にした。flywheel#1690 で前提を引く規則を足した本文（20998 バイト）に余白 300 バイトを足した 21298 にした。flywheel#1212 で読めるクローンの場所の説明を足した本文（21145 バイト）に余白 300 バイトを足した 21445 にした。
// J2 は計画の点検に達成条件の担い手を決める箇条を足し、重複と冗長な言い回しを削った本文（21198 バイト）に、余白 300 バイトを足した 21498 にした（天井は 21504 のまま）。
// J2 は flywheel#1766 で、検査の条件の項へ統合先の全体の検査の書き方を足し、行動を変えない言い回しを縮めた本文（21202 バイト。#1785 の箇条を含む）に、余白 300 バイトを足した 21502 にした（天井は 21504 のまま）。
// J1 は区画「要求の文書」の読み方（j1.md へ 154 バイト）の分だけ上げた 5095 にした（天井は 5120 のまま）。
// J2 は区画「要求の文書」の読み方と、課題の説明・達成条件と食い違うときの優先（j2.md へ 1 行・215 バイト）を足した本文（21417 バイト）に、余白 300 バイトを足した 21717 にした（足した文の分だけ上げる。docs/features/request-document.md の AC-324520e6）。
// 天井は 21504 では足した文が入らず、入れるには振る舞いを変える指示を削るしかないので、21504 から 22528（22 KiB）へ上げた（TestJ2Prompt_LimitIsWithinTheCap も合わせた）。
// J2 は flywheel#1829 で、計画の点検に、終わっていない前提の課題が同じ対象を決めるときは計画を出さず人に問う箇条（684 バイト）を足した本文（22101 バイト）に、余白 300 バイトを足した 22401 にした（足した文の分だけ上げる。天井は 22528 のまま）。
// J2 は取り込み元の範囲（source_issue_scope。docs/features/partial-source-issue-scope.md）で、j2.md へ足した基準 3 つ（partial にするとき・whole にするとき・取り込み元の対応が無い課題では書かない）と、足す形の呼び出しが欄を変えない旨（962 バイト）を足した本文（23063 バイト）に、余白 300 バイトを足した 23363 にした（足した文の分だけ上げる。天井は 22528 から 23552〔23 KiB〕へ上げた。TestJ2Prompt_LimitIsWithinTheCap も合わせた）。
// J2 は「システムの」への言い換えの指摘の直しで、j2.md の「システムのフロー以外の名前のフロー」の言い回しが 9 バイト増えた本文（23072 バイト。取り込み元の範囲の基準を含む）に、余白 300 バイトを足した 23372 にした（足した文の分だけ上げる。天井は 23552 のまま）。
// J2 は、範囲の外にした達成条件の外し方（課題の達成条件の項の追記）と、統合先を使う計画で変えない資材の値を試験に固定しない規律（計画の点検の箇条 1 つ）を足した（873 バイト増。23024 → 23897 バイト）本文に、余白 300 バイトを足した 24197 にした（天井は 23552 から 24576〔24 KiB〕へ上げた。既存の文を削ると判断点の振る舞いが変わるため。TestJ2Prompt_LimitIsWithinTheCap も合わせた）。
// J2 はフローを選ぶ基準の行を書き直した（既定を簡略なフローにし、標準のフローは戻せないものに触るタスクだけにする。2026-12-13 のオーナーの決定）本文（23024 バイト）に、余白 300 バイトを足した 23324 にした（行が 48 バイト縮んだ分だけ下げる。天井は 23552 のまま）。
// J2 はフローの名前を変えた（flywheel#1867。既定を「標準の実装」、戻せないものに触るタスクだけを「重い実装」と表示名で書く）。上の 2 点の追記と合わせた本文（23879 バイト）に、余白 300 バイトを足した 24179 にした（天井は 24576 のまま）。
// J2 は計画の承認の要約が選択肢ごとに「選ぶとどうなるか」を出すので（docs/features/plan-approval-summary.md の AC-18086e97）、論点の項へ選択肢ごとに example へ 1 文で書く決まりを足した（92 バイト増。24236 → 24328 バイト）本文に、余白 300 バイトを足した 24628 にした（足した文の分だけ上げる。天井は 24576 から 25600〔25 KiB〕へ上げた。判断の規則の文は削れない。TestJ2Prompt_LimitIsWithinTheCap も合わせた）。
// J2 はフローを選ぶ 2 行を書き直し（標準の実装が選べないときは最も合うものを選ぶ・「フロー:」のある操作が 1 つだけなら flow_reason に設定で固定と書く。docs/features/plan-flow-selection.md）、本文を 24274 バイトにした（計画時点の 24236 から 38 バイト増）。余白 300 バイトを足した 24574 にした（天井は 24576 のまま）。
// SV は下書きの問いに答える節を足すので、6144 から 7168（7KiB）へ引き上げた。
// SV は flywheel#1797 で、節「回数の上限に達した下書きの問い」と、出力の不備の区画の読み方を足した本文（8718 バイト）に、余白 300 バイトを足した 9018 にした。
// SV は、節「レビュー対応の続ける待ちに答えるとき」を足した本文（9634 バイト）に、余白 300 バイトを足した 9934 にした（足した節の分だけ上げる。既存の文は、行動を変えずに縮められる所がなく〔節の言い回しを試験が固定している〕詰めなかった）。
// SV は、任せるモードの計画の承認の出番（節「計画の承認の出番」と、できないことの承認の行の言い直し。1210 バイト）を足した本文（10966 バイト）に、余白 300 バイトを足した 11266 にした（足した節の分だけ上げる。既存の文は、試験が言い回しを固定していて縮められないので詰めなかった）。
// SV は S1b（C-169）で、節「計画の承認の出番」の「必ず上げる場合」から取り消せない操作の項を外して、その操作は別の段で人の承認が要るので計画に含むことだけを理由に上げない旨と、大きさ L の入力の区画（受け持たない受入基準）を承認の根拠に含める旨を足した本文（11554 バイト）に、余白 300 バイトを足した 11854 にした（足した文の分だけ上げる。既存の文は、試験が言い回しを固定していて縮められないので詰めなかった）。
// その後、節「逸脱の待ちに答えるとき」（1246 バイト。10966 → 12212）を足し、後の区切り（S2）が節を足す余りとして 788 バイトを残した 13000 に上げた。
// その後、C-162 S2 で、節「委譲先の問いに答えるとき」「下書きの問いに答えるとき」の推奨と同じ答えの決まりと、節「読むもの」の区画「自走のモード」の行を足した本文（14466 バイト）に、余白 300 バイトを足した 14766 にした。
// その後、main の S1b（C-169）の 588 バイトと C-162 S1・S2 の追記を合わせた本文（15054 バイト）に、余白 300 バイトを足した 15354 にした。
// その後、S3（C-192）で、節を品質検査の待ち（fix・rerun・abort の待ちと rerun・abort の待ち）にも当たる形に改め、fix と rerun の選び方・rerun を答えてよいとき・abort は選ばずに上げる決まりを足した本文（15928 バイト）に、余白 300 バイトを足した 16228 にした（足した文の分だけ上げる。既存の文は、試験が言い回しを固定していて縮められないので詰めなかった）。
// その後、仮決めの区分（docs/features/supervisor-provisional-decisions.md の S5）で、節「区分・要約・理由・ほかの案」（見てほしいものと記録だけのものを分ける基準と、迷うときは見てほしいものにする決まり。1167 バイト）を足した本文（17095 バイト）に、余白 300 バイトを足した 17395 にした（足した節の分だけ上げる。既存の文は削らない）。
// その後、C-210 の S1 で、節「人へ上げる説明を書くとき」と「説明だけを書くとき」を足した本文（18269 バイト）に、余白 300 バイトを足した 18569 にした（既存の文は削らない）。
// その後、ci-wait-once-before-main（S1）で、節「レビュー対応の続ける待ち・品質検査の待ちに答えるとき」に、main に入れる前の Linux の CI が落ちた待ち（fix・rerun・abort）の答え方を足した本文（18758 バイト）に、余白 300 バイトを足した 19058 にした（既存の文は削らない）。
// その後、2 つの節（区分・要約・理由・ほかの案と、人へ上げる説明）がそろった本文（19436 バイト）に、余白 300 バイトを足した 19736 にした。
// その後、上の 2 つの系統（Linux の CI が落ちた待ちの答え方〔489 バイト〕と、区分・要約・理由・ほかの案の節〔1167 バイト〕）がそろった本文（19925 バイト）に、余白 300 バイトを足した 20225 にした（既存の文は削らない）。
// その後、計画の点検に「既存の仕組みが出す値は出す側のコードで確かめる」規律を足し、選び方の指針の「大きすぎるとき」の文を書き換えた本文（25295 バイト）に、余白 300 バイトを足した 25595 にした（天井は 25600。意味の重なる文は削っていない）。
// その後、J2 は上の 2 つの系統（選択肢ごとの「選ぶとどうなるか」の決まり〔92 バイト〕と、フローを選ぶ行・実際に届く値の確かめ・残りの登録の書き方）を合わせると本文が 25387 バイトになり、余白 300 バイトを足すと天井 25600 を超えるので、天井は上げず、意味の重なる言い回し 4 か所（93 バイト。規則は削っていない）を縮めた本文（25294 バイト）に、余白 300 バイトを足した 25594 にした。
// その後、S3（docs/features/partial-source-issue-scope.md。計画が一部だけなら分けるかをオーナーに聞く）で、J2 は「取り込み元の範囲」の項へ足した規則（partial の計画の question に残りの区切りの案を書く・分けるかの問いへの答えの読み方・元の文章の写しの印の付いたコメントを範囲として読まない・「作らない」と理由つきのものの扱い）と、選び方の指針の「大きすぎるとき」の取り込み元の対応がある課題の書き方を足した本文（26943 バイト。1649 バイト増。「Issue を閉じるかを人が決めると計画に書くとき」の例は、新しい決まりで要らなくなったので外した）に、余白 300 バイトを足した 27243 にした（天井は 25600 から 27648〔27 KiB〕へ上げた。既存の規則は削っていない）。SV は区画「受け持たない受入基準と取り込み元の範囲」の起票しない場合の説明（69 バイト）を足した本文（19994 バイト）に、余白 300 バイトを足した 20294 にした。その後、承認の後の検査の失敗の待ちにも同じ規則で答える節（319 バイト）を足した本文（20313 バイト）に、余白 300 バイトを足した 20613 にした。
// その後、J2 は依頼の要約と違う点の書き方・区画「下書きづくりの答え」の説明（docs/features/plan-approval-summary.md の 8.3・8.5。S4）を足した本文（27331 バイト）に、余白 300 バイトを足した 27631 にした（天井は 25600 から 27648〔27 KiB〕へ上げた。縮めたのは意味の重なる言い回し・説明の語（上流の区画の「説明より新しい事情がありうる」・「将来の SHAは不要」・着手の門の例 1 つ・「課題」の起票者・「ポジション定義」の「このエージェントの」など。成果の検証で同じ head を参照できるようにする旨と作り直しでやり直さない旨は残した。判断の規則は削っていない〕）。TestJ2Prompt_LimitIsWithinTheCap も合わせた。
// その後、上の 2 つの系統（分けるかの問いの規則〔1649 バイト〕と、依頼の要約と違う点の書き方〔2037 バイト〕）を合わせた J2 の本文（28980 バイト）に、余白 300 バイトを足した 29280 にした（天井は 27648 から 29696〔29 KiB〕へ上げた。オーナーの決定 2026-12-21。どちらの規則も削っていない）。TestJ2Prompt_LimitIsWithinTheCap も合わせた。
// その後、J2 は作り直しで要求の文書の決定を変えたかを書く欄（request_decision_changed。docs/features/before-start-evaluation.md の S2）の書き方の 1 行と、足す形では書かない旨（378 バイト）を足した本文（29358 バイト）に、余白 300 バイトを足した 29646 にした（天井 29696 の内。既存の規則は削っていない）。
// その後、J2 は決め直しの行から「前の版より後か判別できないものは false」を外し、入力の印「前の計画の版より後」で真・偽を書き分け、印で判別できないものは null にした本文（29346 バイト。12 バイト減）に、余白 300 バイトを足した 29646 にした（天井 29696 の内）。
// その後、J2 は決め直しの行を、対象を「オーナーの」回答・差し戻し（印の付く 5 つの区画すべて。スーパーバイザーの回答は数えない）と明記し、「印で判別できないものは null」の文を外した本文（29388 バイト。42 バイト増）に、余白 300 バイトを足した 29679 にした（天井 29696 の内）。
// その後、J2 は計画の点検へ、タスク本文の自己完結・全部を対象にする手順の対象の列挙と検索語・要求の未決の点を論点にする規律（977 バイト増）を足した本文（30356 バイト）に、余白 300 バイトを足した 30656 にした（天井は 29696 から 30720〔30 KiB〕へ上げた。既存の規則を削ると判断点の振る舞いが変わるため削っていない）。TestJ2Prompt_LimitIsWithinTheCap も合わせた。
// その後、J2 は上限の項へ、比べる合計に済みのタスクの枠が自動で足されることと作り直しでの上限の書き方を、計画の点検へ、複数タスクの計画の最後のタスクが触った文書と指示文を通して合わせる決まりを足し（Issue #2293）、意味の重なる言い回し 4 か所（要求の未決の点の項の「対象は境界の扱いではなく…」・仕様の文書の行の「直しが要るときは、直す作業を」・停止の例「例: 試験用サーバは止める。」・取り込み元の子の source の文の繰り返し）を縮めた本文（31432 バイト）に、余白 300 バイトを足した 31732 にした（天井は 30720 から 31744〔31 KiB〕へ上げた。縮めた後も 30720 に収まらず、判断の規則は削らないため）。TestJ2Prompt_LimitIsWithinTheCap も合わせた。
// j6.md は、費用 0 の実行をまとめた行と作業ログの省略の印の読み方を足した分（439 バイト。6136 → 6575）だけ 6144 から上げた 6583 にした。
// 仕様は docs/features/m3-invoker-delegation.md §指示文の歯止め）。
// 問いのタイトルと試験の共有を反映した J2・J5 は本文に 300 バイトの余白を持たせる。
var judgmentPromptLimit = map[string]int{
	"j1.md":  5095,
	"j10.md": 6144,
	"j2.md":  31732,
	"j3.md":  8192,
	"j5.md":  19811,
	"j6.md":  6583,
	"j8.md":  8192,
	"sv.md":  20613,
	// chat.md は対話の欄の実行エンジンの追加の指示（判断点ではない）。
	// flywheel#1303 で、chat.md へ足した節「コマンドの形」（586 バイト）を足した 4682 へ引き上げた（足した節の分だけ）。
	// chat.md へ足した、仕様づくりのスキルの後の案内の節「仕様づくりの後」（378 バイト）の分だけ上げた 5060 にした。
	// 節「仕様づくりの後」を下書きの形に直して足した分（459 バイト）だけ上げた 5519 にした（天井は 5632）。
	// 節「要求を区切りに分けるとき」を足した分（635 バイト）だけ上げた 6154 にした（天井は 6656）。
	// 「コマンドの形」へ、提案の見送り（flywheel#1575）と設定の変更（flywheel#1581）の行を足した分だけ上げた 6243 にした（天井は 6656）。
	// 設定の変更の行へ大きさごとの枠（flywheel#1657）を書き足した分（78 バイト）だけ上げた 6321 にした（天井は 6656）。
	// 「コマンドの形」へ、分類した後の優先度の変更（flywheel#1726）の行を足した分（94 バイト）だけ上げた 6415 にした（天井は 6656）。
	// 節「仕様づくりの後」を節「要求の文書」に置き換え、節「要求を区切りに分けるとき」の 1 つ目へ --request-file を足し、冒頭から仕様づくりを外した差（430 バイト。docs/features/request-document.md）だけ上げた 6845 にした（天井は 6912）。
	// 節「要求の文書」へ要求づくりの手順に従う行を足し、重複の言い回しを削った本文（6901 バイト）に余白 300 バイトを足すと天井を超えるので、天井の 6912 にした。
	// 入力の区画に「flywheel の文」の説明の 1 行（284 バイト。docs/features/chat-speaks-first.md S1）を足した本文（7185 バイト）が天井の 6912 を超えるので、7200 に上げた。
	// 節「仮決めの確認」（docs/features/chat-speaks-first.md S2）を足した分（616 バイト）だけ上げた。
	// 使うフローを変えたいと言われたときの案内の 1 行（300 バイト。docs/features/plan-flow-selection.md）を足した分だけ上げた 8116 にした。
	// 節「分けるかの問いで「分ける」を選ばれたとき」（2102 バイト。docs/features/partial-source-issue-scope.md）を足した分だけ上げた 10218 にした。
	"chat.md": 10218,
	// chat_requirements.md は、対話の欄の指示に chat.md の本文に続けて渡す要求づくりの手順。本文に余白 300 バイトを足した値。本文は 3707 バイトだったが、試作を対話の欄のリンクで見せる形に直して（docs/features/prototype-links.md S1）4286 バイトになったので、4586 にした。
	"chat_requirements.md": 4586,
}

// briefFixedSectionsTotalLimit は J3 ブリーフの固定の節の雛形の合計の上限
// （バイト。§指示文の歯止め「ブリーフの固定の節の雛形の合計: 12 KiB」）。
const briefFixedSectionsTotalLimit = 12288

// briefSectionOrder は J3 が固定の節を差し込む順序（§J3「固定の節（意思決定者と
// 該当した行・意思決定者ごとの規律・完了報告の様式・禁止する操作と代替手段・
// 報告の形）を…組み立てる」）。ID は英字の識別子（表示用の日本語見出しは、
// 実際にブリーフへ差し込む文言の二重管理を避けるため、本チケットでは持たない。
// 差し込みの組み立ては S2 の J3 実装チケットが行う）。
var briefSectionOrder = []struct {
	ID   string
	File string
}{
	{ID: "decider", File: "brief/decider.md"},
	{ID: "decider_discipline", File: "brief/decider_discipline.md"},
	{ID: "completion_report_style", File: "brief/completion_report_style.md"},
	{ID: "forbidden_operations", File: "brief/forbidden_operations.md"},
	{ID: "delegation_output_shape", File: "brief/delegation_output_shape.md"},
}

// resumePromptFile は `--resume` の再開で渡す固定の文面の雛形（種類ごと）。
// 分量の上限は resumePromptLimit（バイト）。
var resumePromptFile = map[core.ResumeKind]string{
	core.ResumeKindAnswer:      "resume/answer.md",
	core.ResumeKindInterrupted: "resume/interrupted.md",
	core.ResumeKindBudget:      "resume/budget.md",
	core.ResumeKindRework:      "resume/rework.md",
}

const resumePromptLimit = 2048

// ResumePrompt は kind の再開の固定の文面を、embed から読んで返す。
func ResumePrompt(kind core.ResumeKind) (string, error) {
	file, ok := resumePromptFile[kind]
	if !ok {
		return "", fmt.Errorf("invoker: unknown resume kind %q", kind)
	}
	fsys, err := promptsSubFS()
	if err != nil {
		return "", fmt.Errorf("invoker: prompts fs: %w", err)
	}
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return "", fmt.Errorf("invoker: read resume prompt %s: %w", kind, err)
	}
	return string(b), nil
}

// Instructions は j の指示文の本文を、embed から読んで返す
// （ワークスペースからは一切読まない）。後続チケット（J1: #84、J2: #85、
// J3〜J5: S2・S3）は、この関数の戻り値を invoker.BuildStdin の instructions
// 引数へそのまま渡す入口として使う想定。
func Instructions(j core.JudgmentPoint) (string, error) {
	file, ok := judgmentPromptFile[j]
	if !ok {
		return "", fmt.Errorf("invoker: unknown judgment point %q", j)
	}
	fsys, err := promptsSubFS()
	if err != nil {
		return "", fmt.Errorf("invoker: prompts fs: %w", err)
	}
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return "", fmt.Errorf("invoker: read instructions for %s: %w", j, err)
	}
	return string(b), nil
}

// 対話の欄の実行エンジンへ渡す指示文のファイル名。要求づくりの手順（要求づくりと試作の進め方）は、
// chat.md の分量の天井に入らないので、別のファイルにする。
const (
	chatPromptFile             = "chat.md"
	chatRequirementsPromptFile = "chat_requirements.md"
)

// ChatInstructions は対話の欄の指示文（chat.md）を、embed から読んで返す。
func ChatInstructions() (string, error) {
	return readEmbeddedPrompt(chatPromptFile)
}

// ChatRequirementsInstructions は要求づくりの手順の本文を、embed から読んで返す。
func ChatRequirementsInstructions() (string, error) {
	return readEmbeddedPrompt(chatRequirementsPromptFile)
}

// chatSystemPrompt は対話の欄の実行エンジンへ渡す指示の全体（chat.md の本文に続けて要求づくりの手順の本文）。
// どの実行エンジンも、新しい会話でも続きでも、これを渡す。
func chatSystemPrompt() (string, error) {
	chat, err := ChatInstructions()
	if err != nil {
		return "", err
	}
	requirements, err := ChatRequirementsInstructions()
	if err != nil {
		return "", err
	}
	return chat + "\n" + requirements, nil
}

func readEmbeddedPrompt(file string) (string, error) {
	fsys, err := promptsSubFS()
	if err != nil {
		return "", fmt.Errorf("invoker: prompts fs: %w", err)
	}
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return "", fmt.Errorf("invoker: read %s: %w", file, err)
	}
	return string(b), nil
}

// BriefFixedSection は J3 ブリーフの固定の節1件（雛形）。
type BriefFixedSection struct {
	ID   string
	Body string
}

// BriefFixedSections は J3 ブリーフの固定の節の雛形を、差し込む順序のまま
// 返す（§J3「固定の節を…雛形から差し込んで、ブリーフを組み立てる」）。
// 本チケットは雛形の中身と置き場だけを用意し、実際の見出しの組み立て・
// 差し込みは後続チケット（S2 の J3 実装）が行う。
func BriefFixedSections() ([]BriefFixedSection, error) {
	fsys, err := promptsSubFS()
	if err != nil {
		return nil, fmt.Errorf("invoker: prompts fs: %w", err)
	}
	sections := make([]BriefFixedSection, 0, len(briefSectionOrder))
	for _, s := range briefSectionOrder {
		b, err := fs.ReadFile(fsys, s.File)
		if err != nil {
			return nil, fmt.Errorf("invoker: read brief fixed section %s: %w", s.ID, err)
		}
		sections = append(sections, BriefFixedSection{ID: s.ID, Body: string(b)})
	}
	return sections, nil
}

// CheckPromptSizes は fsys（prompts/ 直下をルートとする fs.FS。本物の embed
// （promptsSubFS）でもフィクスチャ（fstest.MapFS）でも同じ関数を通す）が、
// 判断点ごとの指示文とブリーフの固定の節の雛形の分量の上限
// （§指示文の歯止め）を守っているかを検査する。
//
// 次のいずれでもエラーを返す（fail-closed。空回り防止）:
//   - 判断点ごとの指示文が上限を超える
//   - ブリーフの固定の節の雛形の合計が上限を超える
//   - 上限表にある判断点ファイル・固定の節ファイルが1つでも欠けている
//   - 上限表・固定の節の一覧に無いファイルが混入している
func CheckPromptSizes(fsys fs.FS) error {
	expectedBrief := make(map[string]bool, len(briefSectionOrder))
	for _, s := range briefSectionOrder {
		expectedBrief[s.File] = true
	}

	expectedResume := map[string]bool{}
	for _, f := range resumePromptFile {
		expectedResume[f] = true
	}
	seenResume := map[string]bool{}
	seenJudgment := map[string]bool{}
	seenBrief := map[string]bool{}
	var briefTotal int64

	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case judgmentPromptLimit[path] > 0:
			seenJudgment[path] = true
			if info.Size() > int64(judgmentPromptLimit[path]) {
				return fmt.Errorf("invoker: %s is %d bytes, exceeds the limit of %d bytes", path, info.Size(), judgmentPromptLimit[path])
			}
		case expectedBrief[path]:
			seenBrief[path] = true
			briefTotal += info.Size()
		case expectedResume[path]:
			seenResume[path] = true
			if info.Size() > resumePromptLimit {
				return fmt.Errorf("invoker: %s is %d bytes, exceeds the limit of %d bytes", path, info.Size(), resumePromptLimit)
			}
		default:
			return fmt.Errorf("invoker: unexpected prompt file %q (not in the size limit table)", path)
		}
		return nil
	})
	if err != nil {
		return err
	}

	var missing []string
	for f := range judgmentPromptLimit {
		if !seenJudgment[f] {
			missing = append(missing, f)
		}
	}
	for f := range expectedBrief {
		if !seenBrief[f] {
			missing = append(missing, f)
		}
	}
	for f := range expectedResume {
		if !seenResume[f] {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		// self-review 指摘（round1, code-reviewer CONFIRMED）: judgmentPromptLimit・
		// expectedBrief はマップであり、range の順序は実行のたびに変わる。
		// エラーメッセージの再現性のためソートする（検査結果そのものには
		// 影響しないが、CI ログの diff が意味なく変わるのを防ぐ）。
		sort.Strings(missing)
		return fmt.Errorf("invoker: missing expected prompt file(s): %s", strings.Join(missing, ", "))
	}

	if briefTotal > briefFixedSectionsTotalLimit {
		return fmt.Errorf("invoker: brief fixed sections total %d bytes, exceeds the limit of %d bytes", briefTotal, briefFixedSectionsTotalLimit)
	}
	return nil
}
