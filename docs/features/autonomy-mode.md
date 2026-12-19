# 自走のモード（控えめ・標準・任せる）の設定と切り替え

> 課題: tom-C-157。要求の文書: 要求の記録 RQ-3（元の Issue masanami/flywheel#2023）。関係: masanami/flywheel#585・#1862・#1877・#1872・#1874・#2016・#1975（`docs/features/fewer-gates-around-main.md`）・tom-C-73（`docs/features/waiting-browser-notification.md`）。同じ要求から分けた課題: tom-C-158（任せるモードの SV の代行）・tom-C-159（仮決めの確かめ）・tom-C-156（人まで上がったものの知らせ）。

## 概要

エージェントに「自走のモード」（控えめ・標準・任せる）の設定を持たせる。モードは「何が人（オーナー）まで上がるか」だけを決める。設定は宣言 `agent.json` の 1 つの欄に置き、`flywheel settings set` と設定の画面で切り替えられ、切り替えは作業ログに残る。

いまの宣言の真偽値 `supervisor` は、このモードに読み替える（控えめ＝`supervisor` が偽のいまの振る舞い、標準＝真のいまの振る舞い）。任せるモードは、スーパーバイザー（SV）が S・M の計画の承認や計画の範囲の中の案の選びを代わりに行い、仮決めを後で確かめられるようにするモードで、その中身は tom-C-158 が入れる。この文書（tom-C-157）では、任せるの値を受け付け、tom-C-158 が入るまでは標準と同じ振る舞いにする。

この文書の範囲は、要求の文書の「会社で使える状態」のうち、モードの設定と切り替え・作業ログへの記録・控えめと標準の振る舞いの区別（S1）だけとする。任せるモードの SV の代行は tom-C-158、仮決めの確かめは tom-C-159、人まで上がったものの知らせは tom-C-156 が受け持つ（下の「他の課題が受け持つこと」）。

## 背景と目的

- オーナー（2026-12-14）: 「会社に展開する前に、モード切り替えと通知まで着手したい」。範囲は「会社に展開できる状態にできるまで」。会社への展開はこれを待つ（要求の文書）。
- いまは、SV を使うかどうかを宣言の真偽値 `supervisor`（`internal/core/agent_declaration.go`。既定は真）で決めるだけで、モードの考え方が無い。`supervisor` は `flywheel settings set` でも設定の画面でも変えられず、`agent.json` を手で直すしかない（手で直すと作業ログに残らない）。
- 対話のセッションで回している「就寝中の代行」のやり方（仮決めで進める・S/M の計画と完了・PR のマージは代わりに行う・L・予算・設定・削除は聞く〔製品の任せるモードでは、L の計画は条件つきで SV が承認する。C-169〕・戻ったときに 1 問ずつまとめて聞く）を、製品の「任せる」モードの体験の手本にする（要求の文書。#585 の 2026-12-14 の追記）。この体験の中身は tom-C-158・tom-C-159 が作る。
- オーナーは、もとの課題（tom-C-151）を 4 つ（tom-C-157・tom-C-158・tom-C-159・tom-C-156）に分けた。この課題はモードの置き場と切り替えを先に固め、後の課題が振る舞いだけを足せるようにする。
- 目的: 人まで上がる範囲を、利用者がモードの 1 つの選択で決められ、いつ誰が変えたかを後から追えるようにする。

## 要求の文書で決まっていること（仕様の前提）

- 通知は「人まで上がってきたか」の 1 つで決める。モードは、何が人まで上がるかだけを決める。通知の側はモードを見ない（#1877）。
- SV が答える問いは「あなた待ち」に出さない（#1862）。
- 止まって人を待つものはすぐ知らせ、仮決めで進んだものは戻ったとき・1 日のはじめにまとめる（#1877）。
- 任せるモードには、仮決めで進めて後で確かめる形・条件付きで任される運用の操作・確かめの仕事を自分で起こす・前提を実物で確かめる、の 4 つを入れる（#585）。
- 取り消せない操作（本番に届く切り替え・削除・外への送信）は、どのモードでも人へ上げる（#1862）。

この文書（S1）がこのうち受け持つのは、モードの置き場と切り替え、および「取り消せない操作は、どのモードでも人へ上げる」をいまの振る舞いのまま保つことである。通知の作り直し・任せるモードの 4 つの中身・仮決めのまとめは、他の課題が受け持つ。

## いまの振る舞い（2026-12-14 にコードで確かめた事実）

### 宣言の `supervisor` が決めていること

- 宣言 `agent.json` の `supervisor`（真偽値。書いていなければ真。真偽値でなければ `supervisor: must be a boolean` で読み込みの誤り）。`internal/core/agent_declaration.go` の `AgentDeclaration.Supervisor`。
- 真のとき:
  - 止まり方（`internal/core/supervisor_kinds.go` の `StopKind`）つきで作られた保留は、スーパーバイザー待ち（`supervisor_state` が `pending`）になる（`internal/core/transition_exec.go`）。
  - サイクルの「スーパーバイザー」の段が、スーパーバイザー待ちの保留を古い順に判断点 SV へ渡す（`internal/core/cycle_run.go`）。
  - 開いている保留がすべてスーパーバイザー待ちの課題は、`flywheel status` の「スーパーバイザーが確認中」（`supervisor_checking`）に分かれ、人の一覧（`needs_human`）とブラウザの通知に入らない（`internal/core/overview.go` の `listSupervisorCheckingIDs`）。
  - 委譲先からの問い（子の問い）・下書きの問いを、保留を作る前に SV が答えるか上げるかを決める（`supervisor_child_question.go`・`spec_draft_supervise.go`）。
  - release の経路（`contract_delegate.go`・`contract_delegate_after.go`・`integration_land.go`）と、差し戻しの上限の保留（`judgment_j5_task.go`。`StopKindReworkLimit`）・上流を読めない保留（`StopKindUpstreamUnreadable`）も、止まり方つきの保留としてスーパーバイザー待ちになる。
- 偽のとき:
  - 保留をスーパーバイザー待ちにせず、サイクルのスーパーバイザーの段は飛ぶ（skipped）。
  - 残っているスーパーバイザー待ちの保留も、確認中にせず、ふつうのオーナーの回答待ちとして扱う（行は書き換えない。`listSupervisorCheckingIDs`・`countSupervisorPendingHolds`）。
- SV が選べる手は `reverify`・`send_back`・`retry`・`split_followup`・`replan`・`defer`・`escalate`・`answer`・`proceed` の 9 つで、承認（計画の承認・不可逆操作の承認・予算）を行う手は無い。

### モードに関わらず決まっていること

- サイクルの完了の検証が「満たした」とした課題は、人の承認を待たずに完了になり、その課題の main マージは検証した中身で承認済みになる（`internal/core/completion_auto.go`。flywheel#1975）。これは `supervisor` の値を見ない。承認の記録の出どころは経路 `invoker`・本人確認の方式 `none` で、人の承認と見分けられる。
- main マージ以外の不可逆操作（`delete`・`external_send`・`other`）は、承認なしでは進まない。
- 計画の承認は、人の承認（端末・画面・対話の欄の `--relayed`）でしか成立しない。
- 予算の増額（`flywheel budget`）は人の承認でしか成立しない。

### 設定の書き換え

- `flywheel settings set` が書き換えられる欄は `auto_cycle`・`cycle_budget_usd`・`max_run_budget_usd`・`max_parallel_runs`・`size_budgets_usd`（S・M・L の impl・review）だけ（`internal/core/settings_update.go`）。設定の画面（POST `…/settings`）が書き換えられるのは、そのうち `auto_cycle`・`cycle_budget_usd`・`max_run_budget_usd` の 3 つ（`internal/server/settings.go`）。
- 書き換えは、`agent.json` の該当の値のバイト列だけを差し替え（ほかのキー・順・書式は保つ）、作業ログ（entity `settings`・action `settings_edit`）に前後の値を残し、そのファイルだけをワークスペースの Git にコミットする（push しない）。`--relayed` のときは作業ログに会話の識別と発言の要旨が残る。画面の経路では読んだ版（`expected_version`）が要り、違えば衝突（409）。
- 宣言は使うたびに読み直されるので、書いた値は次に読んだ時点から効く。走っているサイクルでも、次に始めるものと次の判断から効く（動いているタスクはそのまま続く。同時に動かす数は [仕様](settings-apply-to-next-start.md)、ほかの 5 つの設定は [仕様](settings-apply-to-running-cycle.md)）。
- GET `…/settings` の応答は `auto_cycle`（`enabled`・`default`）・`cycle_budget`・`max_run_budget`・`proposal_limit`・`repos`・`size_budgets`・`version` を持つ。`supervisor` は出ない。
- 設定を読むだけのコマンド（`flywheel settings` の表示）は無い。

### 知らせと「おかえり」（この課題では変えない）

- ブラウザの通知（tom-C-73）は、横断のあなた待ち（`needs-human`）のうち計画の承認・完了確認・回答・main マージの承認の 4 種類が増えたときだけ出る。スーパーバイザー待ちの保留だけの課題は `needs-human` に入らないので、通知されない。モードの切り替えは、`needs_human` に入るものを変えることを通してだけ通知に効く。
- 画面の「知らせ」のトースト（GET `…/notices`。種類はタスクの追加・main へのマージ・サイクルの終わり・スーパーバイザーからの上げ）は、新しい順に直近 20 件まで（`web/src/useNotices.ts` の `NOTICES_LIMIT`）。
- 「おかえり」に当たるものは、いま「あなた待ち」の画面の挨拶（`web/src/screens/waiting/Greeting.tsx`・`greeting.ts`）で、前に開いてから 1 時間以上たったときに、経過と、その間の main マージの数を出す。対話の欄には知らせを積まない（オーナーの決定 2026-12-08。`web/src/shell/Toasts.tsx` の注記）。
- これらの作り直しは tom-C-156（知らせ）・tom-C-159（仮決めの確かめ）が受け持つ。

## 機能要件（S1）

### 1. モードの値と宣言の欄

- `agent.json` に欄 `autonomy` を足す。値は次の 3 つの文字列のどれか（完全一致）。
  - `cautious`（控えめ）
  - `standard`（標準）
  - `delegated`（任せる）。S1 で受け付ける。振る舞いは下の「4. S1 での任せる」のとおり、tom-C-158 が入るまでは標準と同じ。
- それ以外の値・文字列でない値・`null` は、読み込みの誤り（`config_invalid`。文は `autonomy: must be one of cautious, standard, delegated` の形で、受け付ける値を並べる）。
- 画面とコマンドの出力に出す言葉は、控えめ・標準・任せる。

### 2. いまの `supervisor` からの読み替え（移行と互換）

- `autonomy` が書いてあれば、それを使う。`supervisor` が一緒に書いてあっても、`autonomy` が優先する。
- `autonomy` が無ければ、`supervisor` から読み替える: `supervisor` が偽なら控えめ、真なら標準。
- どちらも無ければ標準（いまの `supervisor` の既定の真と同じ振る舞い）。このとき、設定の読み出しでは既定の値（`default` が真）として出す。
- `supervisor` の値の検査（真偽値でなければ誤り）は、`autonomy` があるときも今のまま行う。
- モードから、いまの `supervisor` の振る舞いを決める: 控えめは `supervisor` が偽のときの振る舞い、標準と任せるは真のときの振る舞い。core の中で `supervisor` の値を見ていた所（保留をスーパーバイザー待ちにするか・スーパーバイザーの段を飛ばすか・確認中に分けるか・子の問いと下書きの問いを SV に渡すか・release の経路・やり直しの上限と上流を読めない保留）は、すべてモードから導いた値を見る。`AgentDeclaration` にモードから導いた値（いまの `supervisor` の真偽に当たる値）を返す口を 1 つ置き、宣言の `Supervisor` の直接参照をすべてそれに替える。置き換え対象（テストを除く。2026-12-14 にコードで確かめた所）:
  - `internal/core/supervisor_stop.go` の `supervisorEnabled`（`decl == nil` のとき真）と、それを使う `cycle_work.go`・`delegate_reconcile.go`・`overview.go`
  - `internal/core/cycle_run.go`（サイクルのスーパーバイザーの段）・`spec_draft_supervise.go`（下書きの問い）・`supervisor_child_question.go`（子の問い）
  - release の経路: `internal/core/contract_delegate.go`（release の元 `contractReleaseSource` の `Supervisor`。`contract_delegate_after.go` で偽にされることがある）・`contract_delegate_after.go` の `canRouteToSupervisor`・`integration_land.go`（`rs.Supervisor`。上流を読めない保留）
  - `internal/core/judgment_j5_task.go`（差し戻しの上限の保留）
- 宣言を手で書き換えていない既存のワークスペースは、移行の操作なしで、いまと同じ振る舞いになる（`agent.json` を書き換えない）。

### 3. 控えめと標準の振る舞い

- 控えめ: いまの `supervisor` が偽のときと同じ。止まり方つきの保留もスーパーバイザー待ちにせず、すぐ人の一覧（`needs_human`）に出る。サイクルのスーパーバイザーの段は飛ぶ。子の問い・下書きの問いは SV を通さない。
- 標準: いまの `supervisor` が真のときと同じ。
- 完了の検証の後の、人の承認なしの完了（flywheel#1975）は、どのモードでも今のまま行う（控えめでも完了の承認を人へ戻さない。戻す口は `docs/features/fewer-gates-around-main.md` がやらないことに挙げている）。
- 取り消せない操作（main マージ以外の不可逆操作 `delete`・`external_send`・`other`、予算の増額）は、どのモードでも人の承認を待つ（いまの振る舞いのまま。S1 で SV に承認の手を足さない）。
- モードを切り替えると、次に宣言を読んだ時点から効く。標準から控えめへ変えたとき、残っているスーパーバイザー待ちの保留は、行を書き換えずに、人の回答待ちとして人の一覧に出る（いまの `supervisor` を偽にしたときと同じ）。控えめから標準へ戻したとき、それらは再びスーパーバイザー待ちとして扱われる。

### 4. S1 での任せる

- `delegated`（任せる）は、宣言・コマンド・画面のどこでも受け付ける。
- tom-C-158 が入るまで、任せるの振る舞いは標準と同じにする（モードから導いた値は、標準と同じく SV を使う側）。SV に承認の手を足さないので、計画の承認待ち・不可逆操作の承認待ち・予算の増額は、任せるでも人の承認を待ち、人の一覧に出る。
- 設定の画面の「任せる」の横に、「SV による計画の承認の代行はまだ入っていない（いまは標準と同じ）」と出す。
- tom-C-158 が入ると、任せるの振る舞いは標準と分かれる。その時に食い違いうるこの文書の受入基準は、次のもの（tom-C-158 の仕様で置き換える）:
  - 「モードが任せるのとき、計画の承認待ちの課題は `needs_human` に出る」 — tom-C-158 で、大きさ S・M の計画の承認を SV が行うと、人の一覧に出なくなる。
  - 「設定の画面の編集で、任せるの横に『SV による計画の承認の代行はまだ入っていない（いまは標準と同じ）』と出る」 — 代行が入れば、この注記は外すか書き換える。
  - 任せるを「標準と同じ振る舞い」とする基準（スーパーバイザー待ちになる・確認中に分かれる）は、tom-C-158 の後も標準の振る舞いを含む形で残る見込みだが、tom-C-158 の仕様で確かめ直す。

### 5. コマンドでの切り替え

- `flywheel settings set` にフラグ `--autonomy <cautious|standard|delegated>` を足す。本人確認は他の欄と同じ（端末か `--relayed`）。対話の欄からは `--relayed --session … --quote …` で記録する（ワークスペースの決まり。flywheel#1581）。
- 値が受け付ける値でなければ、検査の誤り（`validation`）で、ファイルも作業ログも変えない。
- `--autonomy` だけでも「変える欄がありません」にならない（変える欄の 1 つに数える）。
- 書き換えは他の欄と同じ口（`UpdateSettings`）で行う: `agent.json` の `autonomy` の値だけを差し替え（無ければ足し）、作業ログに前後の値（キー `autonomy`、値は `cautious`・`standard`・`delegated`）を残し、ファイルをコミットする。前の値は、書き換える前に効いていたモード（`supervisor` から読み替えた値を含む）。
- いまと同じモードを書いていて変わらないときは、他の欄と同じく何も書かない（`changed` が空）。`autonomy` が書いてなく、読み替えたモードと同じ値を指定したときは、他の欄と同じく欄を書き足す（読み替えから明示へ移る）。
- `agent.json` に `supervisor` が書いてあるときは、同じ書き換えで `supervisor` の値もモードと食い違わない値（控えめなら偽、標準・任せるなら真）へ差し替える（手で読む人が食い違う 2 つの欄を見ないようにする。作業ログの前後の値にも `supervisor` を入れる）。`supervisor` が書いてないときは足さない。
- `--autonomy` の書き換えで変わるキーは、`autonomy` と（書いてあれば）`supervisor` だけで、ほかのキーの値・順・書式は保つ（いまの書き換えの口の決まり。`internal/core/settings_update.go` の冒頭の注記）。
- `flywheel settings set --help`（ヘルプ）に `--autonomy` と受け付ける値を出す。

### 6. 画面での切り替え

- GET `…/settings` の応答に `autonomy`（`value`: いま効いているモードの値・`default`: 宣言に `autonomy` も `supervisor` も無く既定の値か）を足す。`supervisor` から読み替えたときは `default` は偽。
- POST `…/settings` の本文に `autonomy` を足す。他の欄と同じく読んだ版（`expected_version`）が要り、違えば衝突（409）。書き換えと作業ログは、コマンドと同じ口で行う。
- 設定の画面（`web/src/screens/settings/`）に「自走のモード」の欄を足す。いまのモードを言葉（控えめ・標準・任せる）で出し、既定のときは既定の印を出す（他の欄と同じ）。編集では、3 つのモードから選んで保存できる。それぞれのモードの横に、何が人まで上がるかを 1 行で出す:
  - 控えめ: 止まったものはすべてすぐ人へ
  - 標準: SV がその場で対処でき、対処できないものだけ人へ
  - 任せる: SV による計画の承認の代行はまだ入っていない（いまは標準と同じ）
- 画面の説明の文（`words.ts` の、ここで変えられる欄の説明）に自走のモードを足す。

### 7. 作業ログ

- コマンド・画面・対話の欄（`--relayed`）のどの口で変えても、作業ログに entity `settings`・action `settings_edit` の 1 件が残り、前後の値に `autonomy` が入る。`--relayed` のときは会話の識別と発言の要旨が入る（いまの設定の書き換えと同じ）。
- `flywheel log` で、いつ・誰が・どの口でモードを変えたかを読める（いまの設定の書き換えと同じ記録）。

## 他の課題が受け持つこと

要求の文書の「会社で使える状態」の 4 つ（仮の線引き）のうち、この課題が受け持つのは 1 つ目だけである。残りは次の課題が受け持ち、その仕様はそれぞれの課題で書く。この文書では決めない。

| 要求の文書の線引き | 受け持つ課題 |
|---|---|
| 1. モードを画面とコマンドで切り替えられ、作業ログに残る | この課題（tom-C-157。S1） |
| 2. 任せるモードで、S/M の計画の承認（L は条件つき。C-169 で改めた。[任せるモードの計画の承認](delegate-mode-plan-approval.md)）・完了・PR のマージ・計画の範囲の中の推奨の案の選択を SV が行い、人の一覧に出ない。予算・設定・削除・本番は人へ上がる | tom-C-158（任せるモードの SV の代行） |
| 3. SV の仮決めは記録され、戻ったときに 1 問ずつ確かめられる | 記録の形は tom-C-158、確かめる側は tom-C-159 |
| 4. 人まで上がったものだけがブラウザの通知とチャットに出る。止まって進めないものは、どのモードでも上がる | tom-C-156（人まで上がったものの知らせ） |

これまでの問いで出て、この課題では決めないとした点（それぞれの課題へ渡す）:

- 任せるモードで SV が代わりに承認してよい「大きさ S・M」に使う値（分類の大きさ・計画の大きさ・大きいほう）: tom-C-158 が決める。推奨として「分類と計画の大きいほう」を渡す。
- 任せるモードで、完了確認が人に残る場合（検証の後に PR の先頭が動いた等。flywheel#1975 で進めないとき）を SV が扱うか: tom-C-158 が決める。
- SV の仮決めを残す記録の形: tom-C-158 が決め、tom-C-159 が確かめる側を作る。
- 仮決めを 1 問ずつ確かめる場所（要求の文書の「チャットの『おかえり』」と、対話の欄に知らせを積まない決定〔2026-12-08〕との合わせ方）: tom-C-159 が決める。
- ブラウザの通知を出す種類（いまの 4 種類との合わせ方）と、「人まで上がったものだけがチャットに出る」の中身: tom-C-156 が作り直す（人まで上がったかの 1 つで決める）。
- 任せるモードの残り（条件付きで任される運用の操作・確かめの仕事を自分で起こす・前提を実物で確かめる。#585）を「会社で使える状態」に含めるか: 会社への展開の範囲として、親の会話でオーナーに確かめる。

## 受入基準

- [ ] `agent.json` に `autonomy` も `supervisor` も無いとき、GET `…/settings` の `autonomy` は `value` が `standard`・`default` が真になる
- [ ] `agent.json` に `autonomy` が無く `supervisor` が偽のとき、GET `…/settings` の `autonomy` は `value` が `cautious`・`default` が偽になる
- [ ] `agent.json` に `autonomy` が無く `supervisor` が真のとき、GET `…/settings` の `autonomy` は `value` が `standard`・`default` が偽になる
- [ ] `agent.json` の `autonomy` が `delegated` のとき、GET `…/settings` の `autonomy` は `value` が `delegated`・`default` が偽になる
- [ ] `agent.json` の `autonomy` が `standard` で `supervisor` が偽のとき、モードは標準になる（止まり方つきの保留がスーパーバイザー待ちになる）
- [ ] `agent.json` の `autonomy` が `"bold"`・`1`・`null` のどれかのとき、宣言の読み込みは `config_invalid` の誤りになり、文に `cautious`・`standard`・`delegated` が並ぶ
- [ ] モードが控えめのとき、止まり方つきで作られた保留はスーパーバイザー待ちにならず、その課題は `flywheel status --json` の `needs_human` に出て `supervisor_checking` に出ない
- [ ] モードが控えめのとき、サイクルのスーパーバイザーの段は skipped になる
- [ ] モードが控えめのとき、委譲先からの問い（子の問い）は判断点 SV を呼ばずに保留になる
- [ ] モードが標準のとき、委譲先からの問い（子の問い）は判断点 SV に渡される
- [ ] モードが控えめのとき、下書きの問いは SV を通さない
- [ ] モードが標準のとき、下書きの問いは SV に渡される
- [ ] モードが控えめのとき、release の経路（`canRouteToSupervisor`）は SV へ渡さない
- [ ] モードが控えめのとき、release の経路で委譲先からの問いはオーナーの保留へ写る
- [ ] モードが標準のとき、release の経路（`canRouteToSupervisor`）は、判断の呼び出しが渡されていれば SV へ渡す
- [ ] モードが控えめのとき、やり直しの上限（`StopKindReworkLimit`）の保留はスーパーバイザー待ちにならない
- [ ] モードが控えめのとき、上流を読めない（`StopKindUpstreamUnreadable`）保留はスーパーバイザー待ちにならない
- [ ] モードが任せるのとき、止まり方つきで作られた保留はスーパーバイザー待ちになり、開いている保留がそれだけの課題は `supervisor_checking` に出て `needs_human` に出ない
- [ ] モードが任せるのとき、サイクルのスーパーバイザーの段は skipped にならない
- [ ] モードが任せるのとき、サイクルのスーパーバイザーの段はスーパーバイザー待ちの保留を判断点 SV へ渡す
- [ ] モードが任せるのとき、委譲先からの問い（子の問い）は判断点 SV に渡される
- [ ] モードが任せるのとき、計画の承認待ちの課題は `needs_human` に出る
- [ ] `agent.json` に `autonomy` が正しい値で書いてあっても、`supervisor` が真偽値でなければ、宣言の読み込みは `supervisor: must be a boolean` の誤りになる
- [ ] `agent.json` に `autonomy` も `supervisor` も無い既存のワークスペースは、移行の操作なしで標準と同じ振る舞いになる（止まり方つきの保留がスーパーバイザー待ちになる）
- [ ] `agent.json` に `autonomy` も `supervisor` も無い宣言を読み込んでも、`agent.json` のバイト列は変わらない
- [ ] モードが標準のとき、止まり方つきで作られた保留はスーパーバイザー待ちになり、開いている保留がそれだけの課題は `supervisor_checking` に出て `needs_human` に出ない
- [ ] スーパーバイザー待ちの保留が残っている課題は、モードを標準から控えめへ変えた後に読むと `needs_human` に出る
- [ ] モードを標準から控えめへ変えた後も、その保留の `supervisor_state` は `pending` のまま変わらない
- [ ] その後モードを控えめから標準へ戻すと、その課題は再び `supervisor_checking` に出て `needs_human` に出ない
- [ ] モードが控えめのとき、サイクルの完了の検証が「満たした」とした課題は、人の承認なしで完了になる
- [ ] モードが控えめ・標準・任せるのどれでも、種類 `delete` の不可逆操作の承認待ちは、承認しなければ実行されない
- [ ] モードが控えめ・標準・任せるのどれでも、種類 `delete` の不可逆操作の承認待ちの課題は `needs_human` に出る
- [ ] モードが控えめ・標準・任せるのどれでも、種類 `external_send` の不可逆操作の承認待ちは、承認しなければ実行されない
- [ ] モードが控えめ・標準・任せるのどれでも、種類 `other` の不可逆操作の承認待ちは、承認しなければ実行されない
- [ ] モードが控えめ・標準・任せるのどれでも、予算の増額（`flywheel budget`）は人の承認なしでは成立しない
- [ ] `flywheel settings set --autonomy cautious`（端末の本人確認つき）は、`agent.json` の `autonomy` を `cautious` にする
- [ ] `flywheel settings set --autonomy cautious`（端末の本人確認つき）は、`agent.json` の `autonomy` と（書いてあれば）`supervisor` 以外のキーの値・順・書式を変えない
- [ ] `agent.json` に `autonomy` が無いとき、`flywheel settings set --autonomy cautious` は `autonomy` の欄を足す
- [ ] `flywheel settings set --autonomy delegated`（端末の本人確認つき）は、`agent.json` の `autonomy` を `delegated` にする
- [ ] `agent.json` に `supervisor: true` が書いてあるとき、`flywheel settings set --autonomy cautious` は `supervisor` を `false` へ差し替える
- [ ] `agent.json` に `supervisor: false` が書いてあるとき、`flywheel settings set --autonomy delegated` は `supervisor` を `true` へ差し替える
- [ ] `agent.json` に `supervisor` が書いてないとき、`flywheel settings set --autonomy cautious` は `supervisor` を足さない
- [ ] `agent.json` に `supervisor: true` が書いてあるとき、`flywheel settings set --autonomy cautious` の後、作業ログの前後の値に `supervisor` の `true` から `false` が入る
- [ ] `flywheel settings set --autonomy cautious` の後、作業ログに entity `settings`・action `settings_edit` の 1 件が残り、前の値の `autonomy` が `standard`、後の値の `autonomy` が `cautious` になる
- [ ] `flywheel settings set --autonomy cautious` の後、`flywheel log` の出力にその `settings_edit` の 1 件と前後の `autonomy` が出る
- [ ] `agent.json` に `autonomy` が無く `supervisor: true` のとき、`flywheel settings set --autonomy cautious` の後の作業ログの前の値の `autonomy` は `standard` になる
- [ ] `flywheel settings set --autonomy cautious --relayed --session <識別> --quote <要旨>` の後、作業ログのその 1 件に会話の識別と発言の要旨が残る
- [ ] モードが控えめのワークスペースで `flywheel settings set --autonomy cautious` を実行し、`agent.json` に `autonomy` が既に `cautious` と書いてあるとき、`changed` は空で、`agent.json` も作業ログも変わらない
- [ ] `flywheel settings set --autonomy` に受け付けない値（例: `bold`）を渡すと、検査の誤り（`validation`）で終わり、`agent.json` も作業ログも変わらない
- [ ] `flywheel settings set` に `--autonomy` だけを渡したとき、「変える欄がありません」の誤りにならない
- [ ] `flywheel settings set --help` の出力に `--autonomy` と、受け付ける値 `cautious`・`standard`・`delegated` が出る
- [ ] POST `…/settings` に `autonomy: "cautious"` と読んだ版を送ると、`agent.json` の `autonomy` が `cautious` になる
- [ ] POST `…/settings` に `autonomy: "delegated"` と読んだ版を送ると、`agent.json` の `autonomy` が `delegated` になる
- [ ] POST `…/settings` に `autonomy: "cautious"` と読んだ版を送ると、作業ログに `settings_edit` が残る
- [ ] POST `…/settings` に `autonomy: "cautious"` と読んだ版を送った後、作業ログのその 1 件の前後の値に `autonomy` が入る
- [ ] POST `…/settings` に `autonomy` と古い版を送ると、409（衝突）になり、`agent.json` は変わらない
- [ ] POST `…/settings` に `autonomy: "bold"` を送ると、検査の誤りになり、`agent.json` は変わらない
- [ ] 設定の画面は、いまのモードを言葉（控えめ・標準・任せる）で出す
- [ ] 設定の画面は、宣言に `autonomy` も `supervisor` も無いときに既定の印を出す
- [ ] 設定の画面は、宣言に `autonomy` が無く `supervisor` があるとき（読み替えたとき）に既定の印を出さない
- [ ] 設定の画面の編集で、控えめの横に「止まったものはすべてすぐ人へ」と出る
- [ ] 設定の画面の編集で、標準の横に「SV がその場で対処でき、対処できないものだけ人へ」と出る
- [ ] 設定の画面の編集で、任せるの横に「SV による計画の承認の代行はまだ入っていない（いまは標準と同じ）」と出る
- [ ] 設定の画面の編集で控えめを選んで保存すると、POST `…/settings` の本文に `autonomy: "cautious"` が入る
- [ ] 設定の画面の編集で任せるを選んで保存すると、POST `…/settings` の本文に `autonomy: "delegated"` が入る
- [ ] モードを `agent.json` で控えめから標準に書き換えた後、新しく始めたサイクルでは、止まり方つきで作られた保留がスーパーバイザー待ちになる

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 自走のモードの欄 `autonomy`（`cautious`・`standard`・`delegated`。宣言の読み込み・`supervisor` からの読み替え）・core の `supervisor` を見ていた所をモードから導いた値へ・`flywheel settings set --autonomy`・GET/POST `…/settings` と設定の画面での切り替え・作業ログ。控えめと標準の振る舞いの区別。任せるは受け付けて標準と同じ振る舞い（画面に注記） | 14-20（`agent_declaration.go`・`supervisor_stop.go` ほか `Supervisor` を読む core の所・`settings.go`・`settings_update.go`・`internal/cli` のフラグとヘルプ・`internal/view/settings.go`・`internal/server/settings.go`・`types.gen.ts`・設定の画面の部品と言葉・各テスト） | 受入基準をすべて満たし、`make gate-pr` が通る |
| S2 | 任せるモードの SV の代行（S・M の計画の承認・計画の範囲の中の推奨の案の選び・仮決めの記録の形） | 未見積 | この文書の外。tom-C-158 が仕様を書く |
| S3 | 仮決めの確かめ（戻ったとき・1 日のはじめに 1 問ずつ） | 未見積 | この文書の外。tom-C-159 が仕様を書く |
| S4 | 人まで上がったものの知らせ（ブラウザの通知・チャット・黙って止まる道の残り〔#2016〕） | 未見積 | この文書の外。tom-C-156 が仕様を書く |

実装対象: S1

## やらないこと

- SV に承認の手（計画の承認・不可逆操作の承認・予算）を足すこと。任せるモードの代行は tom-C-158 が受け持ち、承認の出どころ・仮決めの記録の形・取り消しの扱いを一緒に決める必要がある。
- 任せるモードの振る舞いを標準と分けること（S1 では受け付けて標準と同じにする）。中身は tom-C-158 が入れる。
- SV の仮決めをまとめて確かめる口（「おかえり」など）を作ること。tom-C-159 が受け持つ。
- ブラウザの通知・トーストの変更。通知はモードを見ない決定（#1877）で、S1 のモードの切り替えは `needs_human` を通してだけ通知に効く。通知の作り直しは tom-C-156 が受け持つ。
- 控えめのモードで、完了の承認を人へ戻すこと。flywheel#1975 のオーナーの決定（完了の承認を省く・設定で戻す口を作らない）があり、要求の文書も控えめと標準を `supervisor` の偽・真のいまの振る舞いに対応づけている。
- `agent.json` から `supervisor` の欄を消す・書き換える移行の操作。読み替えで振る舞いが変わらず、既存のワークスペースの宣言を一斉に書き換える必要が無い（`settings set` で変えたときだけ食い違わない値へ揃える）。
- 設定を読むだけのコマンド（`flywheel settings` の表示）を足すこと。いまも無く、設定の画面と GET `…/settings` で読める。要るとわかったら別の課題にする。
- `flywheel status` の出力にモードを足すこと。`status --json` の最上位のキーは契約として固定されており、S1 で必要が無い。
- 課題ごと・リポジトリごとにモードを変えること。要求の文書はエージェントの 1 つの設定として書いている。

## クリティカル設計決定

DB スキーマの変更は無い（モードは宣言のファイルだけに持ち、ストアに上書きの値を持たない。いまの設定の書き換えと同じ）。外部連携の変更も無い。

### 1. モードの置き場と値: `agent.json` の `autonomy`（文字列の 3 値）

- 採用案: 宣言 `agent.json` に欄 `autonomy` を足し、値を `cautious`・`standard`・`delegated` の文字列にする。画面と出力の言葉は控えめ・標準・任せる。
- 理由: 設定の正本は `agent.json` の 1 つ（`settings_update.go` の方針）で、既存の書き換えの口・作業ログ・Git のコミットをそのまま使える。真偽値を 2 つ重ねるより、3 つの段を 1 つの値で表すほうが、食い違う組み合わせが生まれない。
- 代替案: `supervisor` を文字列に変える — 既存の宣言の真偽値を誤りにするか、型の混ざった欄になる。ストアにモードを持つ — 正本が 2 つになり、`agent.json` と食い違う。
- 影響範囲: `agent.json` の許可するキーの一覧（`agent_declaration.go`）・宣言の検査・設定の読み出しと書き換え・GET/POST `…/settings` の型（`internal/view`・`types.gen.ts`）。

### 2. `supervisor` との互換: `autonomy` を優先し、無ければ読み替える

- 採用案: `autonomy` があればそれを使い、無ければ `supervisor` の偽を控えめ・真を標準へ読み替え、どちらも無ければ標準。`settings set` で `autonomy` を書くとき、`supervisor` が書いてあれば食い違わない値（控えめなら偽、標準・任せるなら真）へ差し替える。このため `--autonomy` の書き換えで変わるキーは `autonomy` と（書いてあれば）`supervisor` の 2 つで、ほかのキーの値・順・書式は保つ。
- 理由: 既存のワークスペースの振る舞いを変えず、移行の操作を要らなくする。両方が書いてある宣言で、どちらが効くかを 1 つに決める。手で読む人が食い違う 2 つの欄を見ないようにする。
- 代替案: 両方が書いてあって食い違えば読み込みの誤りにする — 手で直した宣言でサイクルが止まる。`settings set` のときに `supervisor` を消す — いまの書き換えの口はキーの値の差し替えと足ししかできず、消す口を足す必要がある。`settings set` で `supervisor` を変えない — 宣言に食い違う 2 つの欄が残る。
- 影響範囲: core の中で `AgentDeclaration.Supervisor` を読む所（保留の作成・サイクルの段・確認中の分け方・子の問い・下書きの問い・release の経路）。`settings set` の「変えないキー」の受入基準は、`autonomy` と `supervisor` を除いたキーで書く。
- **決めた元**: これまでの問いと答え 1-1

### 3. 画面からの切り替えの権限: 他の設定と同じ口（経路 ui・本人確認なし）

- 採用案: モードの書き換えを、画面からは他の設定の欄と同じく経路 `ui`・本人確認なし（読んだ版の照合つき）で受ける。コマンドは端末の本人確認か `--relayed`。
- 理由: いまの設定の画面は `127.0.0.1` だけで待ち受け、Host・Origin・CSRF を検査している。費用の上限と自動のサイクルも同じ口で変えられ、モードだけを別の扱いにする理由が S1 には無い（S1 の控えめ・標準・任せるの切り替えは、いまの `supervisor` の切り替えと同じ効果で、SV に承認の手を足さない。控えめへ変えると人まで上がる範囲は広がり、標準・任せるへ戻すと元に戻る）。
- 代替案: モードの変更だけ端末の本人確認を要る — 画面から変えられず、要求の文書の「画面とコマンドで切り替えられる」を満たさない。
- 影響範囲: 任せるモードの代行（tom-C-158）は人の承認の一部を SV へ渡すので、tom-C-158 の仕様で、画面からの任せるへの切り替えに追加の確かめが要るかを改めて決める。

### 4. 取り消せない操作は、どのモードでも人へ

- 採用案: S1 では SV に承認の手を足さず、main マージ以外の不可逆操作・予算の増額は、どのモードでも人の承認を待つ（いまの振る舞いのまま）。main マージは flywheel#1975 のとおり、検証が「満たした」ときだけ人の承認なしで進む（モードを見ない）。
- 理由: 要求の文書の決定（取り消せない操作は、どのモードでも人へ上げる）。S1 はモードの置き場と切り替えだけを入れ、人まで上がる範囲を狭める変更を含めない。
- 代替案: S1 で任せるの承認の代行まで入れる — オーナーが課題を分け、代行は tom-C-158 が受け持つ。
- 影響範囲: 無し（いまの承認の口を変えない）。tom-C-158 で SV に承認の手を足すときは、承認できる種類を閉じた一覧で持ち、不可逆操作・予算・設定を含めないことが、要求の文書の決定から求められる。

### 5. S1 での任せる: 受け付け、tom-C-158 が入るまで標準と同じ振る舞いにする

- 採用案: S1 で `delegated`（任せる）を宣言・`flywheel settings set --autonomy`・GET/POST `…/settings`・設定の画面のどこでも受け付け、tom-C-158 が入るまでは標準と同じ振る舞いにする。設定の画面の「任せる」の横に「SV による計画の承認の代行はまだ入っていない（いまは標準と同じ）」と出す。この文書の範囲は S1 だけで、SV の代行（tom-C-158）・仮決めの確かめ（tom-C-159）・知らせ（tom-C-156）はそれぞれの課題を指す注記にとどめる。
- 理由: 宣言とコマンドと画面の形が S1 で固まり、tom-C-158 では振る舞いだけを足せる。会社へ展開する前に、試すワークスペースで先に選んでおける。画面の注記で、選べるのに中身がまだ無いことを利用者に示し、「任せた」と思って人の承認が残る食い違いを避ける。
- 代替案: S1 では `delegated` を受け付けず、tom-C-158 と一緒に足す — 選べるのに効かない状態は作らないが、宣言・コマンド・画面の形を後の課題でもう一度触る。S1 と任せるの代行を 1 つの出荷にまとめる — 任せるを選んだ時点から中身が効くが、出荷が大きくなり、控えめ・標準の切り替えだけを先に使えない。
- 影響範囲: 受け付ける値の並び・誤りの文・コマンドのフラグとヘルプ・画面の選択肢と注記。tom-C-158 が入るとき、任せるの振る舞いと画面の注記、および「4. S1 での任せる」に挙げた受入基準を、tom-C-158 の仕様で置き換える。
- **決めた元**: これまでの問いと答え 1-2・オーナーの添え書き 1
