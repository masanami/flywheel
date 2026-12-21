# 任せるモード: 計画の承認（S/M、条件つきで L）と、計画の範囲の中の推奨の案の選択を SV が仮決めで行う

> 課題: tom-C-158（S1。flywheel#2043 で main に入った）・tom-C-169（S1b。masanami/flywheel#2046「任せるモードで、L の計画も条件つきで SV が承認する（C-158 の続き）」）。要求の記録: RQ-3（masanami/flywheel#2023「自走のモード切り替えと人への知らせを、会社で使える状態まで作る」）。関連: #585・#1862・#1877・#1872・#1874・#2016・#1975（`docs/features/fewer-gates-around-main.md`）・#2032（C-162）。
> RQ-3 の課題 C-151 は 4 つに分かれた: C-156（通知）・C-157（モードの設定と切り替え）・C-158（この課題）・C-159（SV の仮決めを戻ったときに 1 問ずつ確かめる）。**この課題は C-157 の成果（モードの欄・コマンド・画面）を前提にし、C-157 の後に着手する。** 仮決めの確かめ（チャットの「おかえり」・「やり直す」の動き）は C-159 が受け持つ。
> 前提の C-157（モードの欄 `autonomy`）は main に入っている。この文書は、その実物（値は `cautious`・`standard`・`delegated`。`supervisor` が偽で `autonomy` が無いときは `cautious`）に合わせて、モードの値の名前と「`supervisor` が偽」の行を直してある（下の「前提が入った後に確かめる点」）。
> この文書は C-158 で新しく書いた文書で、C-169 で改めた（L の計画を条件つきで SV に任せる。S1b）。C-169 の前提の C-158 の S1（flywheel#2043）と C-159 の S1（仮決めの記録。`internal/core/provisional.go`・`docs/features/supervisor-provisional-decisions.md`）は、どちらも main に入っている。受け持つ振る舞いのうち、承認とスーパーバイザー（SV）の決まりは `docs/architecture.md` の D27・§21.5、`docs/features/core-redesign-s4b.md`、`docs/features/review-continue.md`、`docs/features/fewer-gates-around-main.md` の「やらないこと」（小さい課題の計画の承認を省くかは未決）、`docs/features/supervisor-provisional-decisions.md`（仮決めの種類の表）にも書かれている。この文書の決定が入ったら、それらの記述を合わせて直す（下の「文書の更新」）。
> 会社への展開は、C-169（S1b）が main に入るまで待つ（#2046）。
> C-169 の問い（これまでの問いと答え 1-1〜1-5。「仕様より狭い」の判定・起票した課題の形と優先度・S/M には起票を求めない・受け持たない受入基準の保存と古い版・起票した課題の ID の仮決めの記録への渡し方）の答えと、オーナーの添え書き 1 を、機能要件 7・受入基準・クリティカル設計決定 14〜17 に反映した（2026-12-15）。2 回目の問い（これまでの問いと答え 2-1。ほかの手の仮決めの文が変わらないことの確かめ方）の答えを、機能要件 7 の「仮決めの記録」と受入基準（手ごとの 4 行。いまのコードの文を逐語で書く）に反映した。

## 概要

自走のモード（控えめ・標準・任せる）のうち、**任せる**モードの中身を作る。任せるモードでは、オーナーが見ていない間も課題が止まらないよう、計画の承認と、計画の範囲の中にある推奨の案の選択を、スーパーバイザー（SV）がオーナーの代わりに**仮決め**で行い、人の一覧（あなた待ち）に出さない。仮決めは、C-159 が後でオーナーに 1 問ずつ確かめられる形で記録する。

SV に任せる計画は、S1（C-158）では大きさ S/M だけだった。S1b（C-169）で、大きさ L の計画も、条件つきで SV に任せる（オーナーの決定 2026-12-15。下の「決まっていること」の 8）:

- 計画が仕様で決めた範囲より狭いときは、残りを課題として起票してから承認する。起票できないときは人へ上げる。
- 見込みと上限は、大きさ L の枠の中に限る。枠を超えるときは人へ上げる。
- 戻せない操作（本番に届く切り替え・削除・外への送信。例: ストアの移行を含む実行ファイルの切り替え）は、これまでどおり、その操作を行う段で止める。計画の段では止めない。実行ファイルの切り替えは main マージとは別の操作で、人が行う切り替えの段で止まる。
- SV が承認した計画は、仮決めの記録（C-159）に残す。区分は記録だけのもの（S5）で、既定の一覧と未確認の件数には出ず、`flywheel provisional list --all` と画面の「記録だけのもの」で見える。

予算の枠を超える計画・オーナーが一度手を入れた計画・大きさを決められない計画・予算の増額・設定・削除・外への送信・本番に届く切り替えは、どのモードでも人へ上げる。

完了の承認と main マージの承認は、#1975（2026-12-14）で、完了の検証が「満たした」課題についてはモードに関わらず人の承認なしで進むようになっている（下の「いまの作り」）。この文書は、それを前提に、残っている人の関門のうち計画の承認と推奨の案の選択を扱う。

## 背景と目的

- オーナー（2026-12-14）:「会社に展開する前に、モード切り替えと通知まで着手したい」。範囲は「会社に展開できる状態にできるまで」。会社への展開はこれを待つ（要求の文書）。
- 手本は、対話のセッションで回している「就寝中の代行」のやり方: 仮決めで進める・S/M の計画と完了・PR のマージは代わりに行う・L・予算・設定・削除は聞く・戻ったときに 1 問ずつまとめて聞く（#585 の 2026-12-14 の追記）。
- オーナー（2026-12-15。問い192 の「1」。#2046）:「大事なのは、要求を受け取る所と仕様を作る所。計画は仕様と受入基準から割り出すものなので、任せるモードでは L まで SV に任せる」。L を任せる条件は、人が見なくても落ちないようにするためのもの（下の「決まっていること」の 8）。
- 目的: 任せるモードにしたワークスペースで、S/M/L の課題が、計画の承認を待って止まらずに「計画 → 実装 → 確かめ → main」まで進むこと。計画が仕様より狭いときに、残りが黙って落ちないこと。オーナーは、戻ったときに SV の仮決めのうち見てほしいものだけを、完了確認と「任せた判断」の一覧でまとめて確かめれば足りること（確かめの口は C-159。計画の承認の代行は記録だけのもので、確かめなくてよい）。

### 決まっていること（要求の文書のオーナーの決定。仕様の決定として扱う）

1. 通知は「人まで上がってきたか」の 1 つで決める。モードは、何が人まで上がるかだけを決める。通知の側はモードを見ない（#1877 の 2026-12-14 の追記）。
2. SV が答える問いは「あなた待ち」に出さない（#1862 の 2026-12-14 の追記）。
3. 止まって人を待つものはすぐ知らせ、仮決めで進んだものは戻ったとき・1 日のはじめにまとめる（#1877）。
4. 任せるモードには、①仮決めで進めて後で確かめる形 ②条件付きで任される運用の操作 ③確かめの仕事を自分で起こす ④前提を実物で確かめる、の 4 つを入れる（#585）。
5. 取り消せない操作（本番に届く切り替え・削除・外への送信）は、どのモードでも人へ上げる（#1862 の段の分け方）。C-169 の決定（8 の ③）で、人へ上げるのは、その操作を行う段（不可逆操作の承認・本番への切り替え）であり、計画の承認の段ではない、と明らかにした。
6. 任せるモードで SV が行うのは、S/M の計画の承認・完了・PR のマージ・計画の範囲の中の推奨の案の選択。L・予算・設定・削除・本番は人へ上がる（課題の説明。要求の文書の「会社で使える状態」の 2）。このうち完了と PR のマージは、#1975 で、完了の検証が満たした課題について core がモードに関わらず人の承認なしで進める（下の「いまの作り」）。この課題で SV に任せるのは、S/M の計画の承認（S1）と、計画の範囲の中の推奨の案の選択（S3）。**このうち「L は人へ上がる」は、8 で改めた（任せるモードでは、L の計画も条件つきで SV が承認する。S1b）。**
7. 止まって進めないものは、どのモードでも人へ上がる（要求の文書の「会社で使える状態」の 4。#2016）。
8. （C-169。オーナー 2026-12-15・問い192 の「1」。#2046）任せるモードでは、L の計画も SV が承認する。L を任せる条件は次のとおり。
   1. 計画が仕様で決めた範囲より狭いときは、残りの区切りを課題として起票する。起票できないときは人へ上げる。
   2. 予算は大きさごとの枠の中に限る。枠を超えるときは人へ上げる。
   3. 戻せない操作（ストアの移行を含む実行ファイルの切り替えなど）は、これまでどおり切り替えの段で止める。計画の段では止めない。
   4. SV が承認した L の計画は仮決めとして記録し、後でオーナーが確かめる（C-159 の仮決めの記録）。

## いまの作り（2026-12-14 に、対象のリポジトリのコードで確かめた。C-169 の分は 2026-12-15 に確かめた）

- **モードの設定は C-157（#2038。2026-12-15 に main へ入った）で入っている**。宣言 `agent.json` の欄 `autonomy`（`cautious`・`standard`・`delegated` の 3 値。`internal/core/agent_declaration.go` の `AutonomyMode`）があり、効いているモードは `Mode()`（`autonomy` があればそれ、無ければ `supervisor` が偽なら `cautious`・真なら `standard`、どちらも無ければ `standard`）、SV を使うかは `UsesSupervisor()`（`cautious` だけ偽）で読む。core の中の SV の振る舞いは、宣言の `supervisor` の真偽ではなく `UsesSupervisor()` を見る。`delegated` は C-157 の時点では `standard` と同じ振る舞いで、この課題が中身を入れる（`docs/features/autonomy-mode.md`）。設定の書き換えの口（`flywheel settings set --autonomy`・画面の設定）は `autonomy` も受ける。設定の読み取りの口の本文 `view.SettingsResponse` は `autonomy`（`{value, default}`）・`auto_cycle`（`{enabled, default}`）・`cycle_budget`・`max_run_budget`・`proposal_limit`・`repos`・`size_budgets`・`version` を持つ（`internal/view/settings.go`）。
- **SV は承認をしない**（`docs/architecture.md` D27・§21.5「閉じるだけで、承認はしない」）。SV の手は 9 つ（`reverify`・`send_back`・`retry`・`split_followup`・`replan`・`defer`・`escalate`・`answer`・`proceed`）で、計画の承認・完了確認・不可逆操作の承認・予算の増額・取り下げを通る手は無い（`internal/core/supervisor_kinds.go`）。止まり方（`stop_kind`）は 12 値で、`spec_question`・`spec_attempt_limit` のように、保留には渡さず判断点の入力と対処の記録にだけ使う値がある。SV が保留を閉じた記録は、回答した者 `supervisor`・経路 `invoker`・本人確認の方式 `none` で残る（`internal/core/supervisor_resolve.go`）。（C-158 の前の作り。S1 の後の作りは下の「S1 の後の作り」）
- **SV の段**（`internal/core/supervisor_stage.go` の `superviseStage`）は、スーパーバイザー待ちの保留を古い順に 1 件ずつ判断点へ渡す。枠超過・サイクルの費用の上限で起動できなかった保留は待ちのまま残し、利用上限（rate limit）に当たった保留も対処の記録を残さずに待ちのまま次のサイクルへ残す。
- **SV の出力の型**は `SVOutput`（`hand`・`findings`・`note`・`basis`・`recommendation`・`options`・`conditions`・`answers`。`internal/core/supervisor_judgment.go`）で、知らないキーは不正、`findings` はどの手でも必須、`escalate` は `recommendation` が必須（`ParseSVOutput`）。
- **SV の対処の記録**（ストアの表 `supervisor_action`）は、`flywheel show --json` の `supervisor_actions[]` に、`basis`・`challenge_id`・`conditions`・`created_at`・`cycle_id`・`findings`・`hand`・`hold_id`・`id`・`note`・`questions`（`question`・`answer`・`basis`）・`reject_reason`・`result`・`run_id`・`stop_kind`・`task_id` で出る（`internal/view/supervisor.go`）。結果は `executed`・`failed`・`rejected`、断りの理由は `state_changed`・`owner_answered`。判断できなかったときは `hand` が null。SV の推奨は、いまは対処の記録ではなく保留の `supervisor_recommendation` に残る。
- **完了と main マージは、すでに人の承認なしで進む**（#1975。`internal/core/completion_auto.go`）。完了の検証が「満たした」とした課題は、core が完了確認を承認し、その課題の main マージ（不可逆操作の種類 `release`）を検証した中身で承認済みにする。記録は経路 `invoker`・方式 `none`。検証の後に PR の中身が変わった・先頭を読めない・手で検証を回した、などのときは完了確認待ちに残り、人の承認を待つ。main マージ以外の不可逆操作（`delete`・`external_send`・`other`）は承認しない。これはモードに関わらない（`fewer-gates-around-main.md` の「やらないこと」に、元の振る舞いへ戻す口は無いとある）。
- **計画の承認は人だけ**。登録簿（`internal/core/verification.go`）で計画の承認（`actionApprovePlan`）を受けるのは `(cli, tty_confirm)`・`(cli, relayed)`・`(chat, relayed)`・`(ui, none)` で、`(invoker, none)` は保留を外した完了確認だけを受ける。公開の入口 `Verify` は経路 `invoker` を受けない。（C-158 の前の作り）
- **計画には大きさと予算と論点がある**。計画を作る判断点（J2）の出力は `size`（S・M・L か null）・見込み（`budget_impl_usd`・`budget_review_usd`）・課題の上限（`budget_limit_usd`。見込みより大きいときは理由 `budget_limit_reason`）と、論点ごとの問い（選択肢と推奨 `recommended`）を持つ（`internal/core/judgment_j2.go`）。見込みの額は「出力の額、無ければ宣言の大きさごとの枠 `size_budgets_usd` の既定」で解決する（`internal/core/budget.go` の `resolveSpecBudgets`）。計画の承認のとき、答えの無い問いには推奨の選択肢が、承認と同じ人・経路で答えとして記録される（`internal/core/plan_answer.go` の `onPlanApproved`）。
- **オーナーが計画に手を入れた跡**は、計画の却下（承認の種類 `plan`・決定 `rejected`。`internal/core/approval.go`）と、作り直しの印 `replan` を付けた保留への回答（保留の列 `replan`。`internal/core/hold_answer_write.go`）で残る。
- **人の一覧と SV の確認中は分かれている**。`flywheel status --json` の `needs_human` は計画の承認待ち・完了確認待ち・対応待ちの課題で、開いている保留がすべてスーパーバイザー待ちの課題は `supervisor_checking` に分かれ、`needs_human` に入らない（`internal/core/overview.go` の `listSupervisorCheckingIDs`。モードが `cautious` なら分けない）。いま `supervisor_checking` に入るのは対応待ち（保留）の課題だけで、計画の承認待ちの課題は入らない。（C-158 の前の作り）
- **ブラウザの通知**は、横断のあなた待ち（`needs-human`）のうち、計画の承認・完了確認・回答・main マージの承認の 4 種類が増えたときに出る（`docs/features/waiting-browser-notification.md`）。画面の知らせ（トースト。タスクの追加・main へのマージ・サイクルの終わり・スーパーバイザーからの上げ）は直近 20 件（`internal/core/notices.go`）。
- **予算**: SV は、契約の実行が予算の上限の関門で待つとき、案の額が課題の枠の残りに収まれば、オーナーに聞かずに上げられる（`internal/core/contract_budget_gate.go` の `supervisorMayRaise`）。課題の上限そのものを増やす承認（種類 `budget`・`flywheel budget`）は人だけ。
- 人まで上がらずに黙って止まる道があった（#2016。C-147 で一部を直した）。
- **実行ファイルの切り替え（ストアの移行を含む）は、flywheel のサイクルの外で人が行う操作**（文書由来。`docs/features/goal.md` 26 行・`docs/features/proposal-pass.md` 101 行に「切り替え（バイナリの入れ替えとストアの移行）」として書かれている。コードでは確かめていない）。core の不可逆操作の種類 `release` は main マージに使われており、実行ファイルの切り替えとは別の操作。

### S1 の後の作り（C-158 の S1 が flywheel#2043 で main に入った後。2026-12-15 に確かめた）

- **計画の承認の出番**（`internal/core/supervisor_plan_approval.go`）: 任せるモードで、計画の承認待ちの課題のうち、承認を待つ版の `size` が S か M（`planApprovalSizeOK`）・見込みと上限とタスクごとの枠の合計がその大きさの枠に収まる（`planApprovalFits`）・オーナーが手を入れていない（`planApprovalOwnerHandled`）・その版の `plan_approval` の対処の記録が無い（`planApprovalJudged`）ものを、サイクルの段 `supervise` で SV の判断点へ渡す。対象の判定は `loadUnjudgedPlanApprovalTarget` の 1 か所にあり、出番の選び方（`selectPlanApprovalTargets`）と一覧の振り分け（`internal/core/overview.go` の `listPlanApprovalCheckingIDs`）が共有する。
- **承認の書き込み**（`approvePlan`）: 書く直前にモード・状態・版・大きさを照らし、人の計画の承認と同じ書き込み（`ExecuteApproval`）を、回答した者 `supervisor`・経路 `invoker`・方式 `none`（`supervisorPlanApprovalAttestation`）で行い、対処の記録（`executed`）を同じトランザクションで書く。登録簿の `(invoker, none)` の行は、計画の承認と完了の承認を受ける（`internal/core/verification.go`）。
- **止まり方と手**: 止まり方 `plan_approval`、手 `approve_plan`（`internal/core/supervisor_kinds.go`。`plan_approval` で選べるのは `approve_plan`・`escalate`）。対処の記録の列 `plan_version`・`recommendation`（マイグレーション `0071_supervisor_action_plan_version.sql`）。
- **大きさごとの枠**: 宣言の `size_budgets_usd` は S・M・L の 3 段を持ち、L の既定は実装 100 USD・レビュー対応 40 USD（`internal/core/agent_declaration.go` の `defaultSizeBudgetsUSD`）。`planApprovalFits` は大きさを引数に取り、`SizeBudgetFor` でその大きさの枠を引くので、L の枠でも同じ規則で比べられる。
- **SV の指示文**（`internal/invoker/prompts/sv.md` の節「計画の承認の出番」）は、「必ず上げる場合」に「取り消せない操作（本番に届く切り替え・削除・外への送信）をタスクに含む」を挙げている。
- **SV の判断点の入力**（`buildPlanApprovalSections`）は、止まり方・課題（本文・仕様の文書の場所・完了条件）・計画の方針・大きさと予算・タスク・計画の問い・これまでの対処の記録・選べる手を渡す。計画が受け持たない受入基準（`deferred_criteria`）と取り込み元の範囲（`source_issue_scope`）は渡していない。

### C-159 の仮決めの記録（C-159 の S1。main に入っている。2026-12-15 に確かめた）

- 仮決めの表 `provisional_decision`（マイグレーション `0072_provisional_decision.sql`。列 `kind` に値の制約は無い）に、対処の記録と同じトランザクションの中で、`recordProvisionalDecisions`（唯一の書き込み口）が行を書く（`internal/core/provisional.go`）。書くのは、結果が `executed` で、手が対象の手の表 `provisionalKindByHand`（`answer`・`proceed`・`split_followup`・`replan`）にある記録だけ。
- 対象の手の表は、`approve_plan` を「任せるモードで SV が行う操作（C-158 が受け持つ）」として入れていない。C-159 の文書（`docs/features/supervisor-provisional-decisions.md` の決定 10）は、任せるモードで SV が行う操作（S/M の計画の承認を含む）の仮決めの記録を C-158 の受入基準に入れると決めているが、C-158 の S1 には入らなかった。**いま、SV が承認した計画は、仮決めの一覧（`flywheel provisional list`）に出ない。**
- 仮決めの一覧と認める口は `flywheel provisional list`・`flywheel provisional confirm <PD-n>`。一覧の要素は `id`・`challenge_id`・`challenge_title`・`task_id`・`supervisor_action_id`・`question_index`・`kind`・`questions`・`decision`・`basis`・`recorded_at`（`--all` のときは `status` と確かめの欄も）を持つ（`internal/view/provisional.go`）。S5 で、要素に `review_class`・`summary`・`reason`・`alternatives`・`challenge_status` が足され、既定の一覧は未確認の見てほしいものだけ、`--all` は記録だけのものと確かめ済みを含む全部になった。

### 計画が仕様より狭いことの、いまの表し方（2026-12-15 に確かめた）

- 計画の出力は、この計画で受け持たない受入基準 `deferred_criteria`（要素は識別 `id` と理由 `reason`）と、取り込み元の範囲 `source_issue_scope`（`whole`・`partial`・null）を持つ（`internal/core/judgment_j2.go`・`internal/core/plan_criteria.go`）。受入基準の一覧は、core が仕様の文書の `## 受入基準` から作り、計画の記録（`task_plan.spec`）の `acceptance_criteria`（`items` の要素は `id`・`text`）に書き足す（`internal/core/spec_section.go`・`spec_document.go`）。取り込み元の対応がある課題で `deferred_criteria` が 1 件以上あるのに `source_issue_scope` が `partial` でない出力は不正。
- 計画を作る判断点の指示文（`internal/invoker/prompts/j2.md`）は、大きすぎて 1 つの計画に収まらなければ、最初の区切りまでを計画とし、残りは最後のタスクの本文の末尾に書く、としている（このときは `source_issue_scope` が `partial`）。この残りは、文で書かれるだけで、識別を持たない。
- 仕様の文書のスライスの表（`## スライス（出荷の単位）`）と `実装対象:` の行を読む core のコードは無い。受入基準の一覧は `## 受入基準` の節の行だけから作られ、実装対象のスライスの分だけを持つ。
- 計画の記録（`task_plan.spec`）は、計画を作る判断点の出力を空白を除いて詰めたもの（`json.Compact`）に、core が `acceptance_criteria` を書き足したもの（`internal/core/judgment_j2.go` の `validateJ2OutputReason`・`internal/core/plan_criteria.go` の `addAcceptanceCriteria`）。判断点が `deferred_criteria` を書いていれば、その欄も出力のまま残るが、出力の欄は省略・null が「空」と同じなので、欄が無い版は「受け持たない基準が無い」のか「書いていない」のかを記録から見分けられない。core は、検査した受け持たない基準を計画の記録へ書き足していない（検査の後は、計画の本文の節「受入基準の受け持ち」に文として書くだけ。`writePlanCoverageSection`）。`acceptance_criteria` を書き足すのは、仕様の文書の受入基準を検査した計画（`CheckCriteria` が真で一覧がある計画）だけ。
- 受入基準の識別は、空白を正規化した基準の文から作る（`AC-` に SHA-256 の先頭 4 バイトの 16 進。`internal/core/spec_document.go` の `acceptanceCriterionID`）。基準の文は 1 行。
- 「<元の課題>のフォローアップ」の課題（`internal/core/followup_challenge.go` の `appendFollowupItems`）は、項目（題名 1 行と説明）を、元の課題ごとのフォローアップの課題の本文に箇条書きで足す。足せる課題（出どころ `followup`・`followup_of` が元の課題・未分類か分類済）が無ければ、優先度 P4・状態 未分類で作り、元の課題を前提の課題として付ける。P4 の課題は、オーナーが優先度を上げるまで、分類・計画・委譲の判断点が自分では進めない。SV の手 `split_followup` と学びの判断点（J6）が使う。課題の行は `insertChallengeRow`（`internal/core/challenge.go`）で、状態 未分類・版 1 で作る。出どころ `followup` の課題は `followup_of` が必須。

## 用語

- **モード**: ワークスペースごとの、自走の度合いの設定。控えめ（`cautious`）・標準（`standard`）・任せる（`delegated`）の 3 つ。モードが決めるのは、何が人まで上がるかだけ（決まっていること 1）。欄・コマンド・画面は C-157 が作った。
- **仮決め**: 任せるモードで、オーナーの代わりに SV が行った決定（計画の承認・推奨の案の選択）。記録し、オーナーが後で確かめる（確かめの口は C-159）。確かめるまでは「未確認の仮決め」。
- **計画の範囲の中**: 承認済みの計画（またはこれから SV が承認する計画）の範囲・完了条件・予算を変えない、ということ。範囲・完了条件・予算を変える問いは、任せるモードでも人へ上げる（§21.5 の子の問いの歯止めと同じ線）。
- **オーナーが手を入れた課題**: オーナー（回答した者が `supervisor` でない者）が、その課題の計画を一度でも却下した、または作り直しの印 `replan` を付けて回答した課題。
- **仕様より狭い計画**（S1b）: 計画が、仕様で決めた範囲の一部だけを受け持つこと。計画の記録の、①受け持たない受入基準（`deferred_criteria`）が 1 件以上ある、か、②取り込み元の範囲（`source_issue_scope`）が `partial`、のどちらかに当たる計画（これまでの問いと答え 1-1）。仕様の文書のスライスの表（実装対象より後のスライス）は数えない。
- **残りの起票**（S1b）: 仕様より狭い L の計画を SV が承認するときに、計画が受け持たない受入基準ごとに、新しい課題をストアに作ること（これまでの問いと答え 1-2）。GitHub の Issue は作らない（外への送信に当たるため。下の「やらないこと」）。
- **起票できない計画**（S1b）: 仕様より狭いのに、残りを識別できない L の計画。②に当たるのに①が 1 件も無い計画・受け持たない受入基準の保存が無い古い版の計画・受け持たない基準の識別を受入基準の一覧で引けない計画（下の機能要件 7 の「起票できるかの前もった判定」）。

## 機能要件

### 1. 前提: モードの設定（C-157 が作った）

モードの欄・切り替えのコマンド・画面・設定の読み取りの口は、C-157（#2038）が作って main に入っている。この課題はそれを使うだけで、作らない。

C-157 の実物（2026-12-15 に確かめた。`internal/core/agent_declaration.go`・`internal/view/settings.go`・`docs/features/autonomy-mode.md`）:

- 欄は宣言 `agent.json` の `autonomy`。値は `cautious`（控えめ）・`standard`（標準）・`delegated`（任せる）の 3 つ。それ以外は読み込みの誤り。
- 効いているモードは、`autonomy` があればそれ、無ければ `supervisor` が偽なら `cautious`・真なら `standard`、どちらも無ければ `standard`。`autonomy` と `supervisor` が両方あれば `autonomy` が優先する。
- SV を使うかは、モードから導く（`UsesSupervisor()`。`cautious` だけ偽）。`delegated` は C-157 の時点では `standard` と同じ振る舞いで、この課題が中身を入れる。
- 設定の読み取りの口（`view.SettingsResponse`）のモードの項目は `autonomy: {value, default}`。`default` は、`autonomy` も `supervisor` も書いていないときだけ真。
- 書き換えの口は `flywheel settings set --autonomy <値>` と設定の画面（POST `…/settings`）。同じ口で、`agent.json` に `supervisor` が書いてあれば、モードと食い違わない値へ差し替える。

この課題の側で決めること:

- `standard` の振る舞いは、いまの振る舞いと同じ（この文書の変更で何も変わらない）。
- モードが `cautious` のとき（`supervisor` が偽で `autonomy` が無い宣言を含む）は、SV の判断点を呼ばず、計画の承認待ちは人の一覧に入る。`autonomy` が `delegated` なら、`supervisor` が偽と書いてあっても `autonomy` が優先してモードは `delegated` になり、SV を使う側になる。
- 計画の承認の出番は、宣言の `supervisor` の真偽を直接読まず、モード（`Mode()`・`UsesSupervisor()`）だけを見る。

### 2. 任せるモードで、S/M の計画の承認を SV が仮決めで行う（S1。出荷済み）

（S1b で、対象の大きさに L を足す。L の分の違いは下の 7。この節の「対象にしないもの」の L の行は、S1b で改める。）

- **対象**: 効いているモード（`Mode()`）が `delegated` で、計画の承認待ち（`awaiting_plan_approval`）の課題のうち、承認を待っている版の計画が次をすべて満たすもの。
  - `size` が `S` か `M`。
  - 見込み（`budget_impl_usd`＋`budget_review_usd`。無い額は `resolveSpecBudgets` と同じ規則で宣言の既定から解決する）が、宣言の `size_budgets_usd` のその大きさの `impl`＋`review` を超えない。
  - 課題の上限 `budget_limit_usd` があれば、それも同じ額（その大きさの `impl`＋`review`）を超えない。
  - その課題が、オーナーが手を入れた課題でない（前の版の計画をオーナーが却下していない・作り直しを指示していない）。
  - その版を、SV がまだ判断していない（同じ課題・同じ版の、止まり方 `plan_approval` の対処の記録が無い。下の「同じ版を 2 回判断しない」）。
- **対象にしないもの（はじめから人へ上がる）**: `size` が `L` の計画（S1 の時点。S1b で、任せるモードでは条件つきで対象にする）。`size` が null の計画（大きさを決められない）。見込みか上限が大きさごとの枠を超える計画（S/M でも）。オーナーが手を入れた課題の計画（次の版も、その次の版も）。モードが `delegated` でないとき（`standard` はいまのまま。`cautious` は、`supervisor` が偽で `autonomy` が無い宣言を含めて、SV を使わず人へ上がる）。
- **段**: サイクルの段 `supervise` で、対象の課題を古い順に 1 件ずつ SV の判断点へ渡す。1 サイクルで渡す件数に新しい上限は足さない（サイクルの費用の上限と SV の判断点の上限額が、いまの保留と同じく効く）。SV は、計画の本文・タスク・完了条件・見込みの枠と課題の上限・論点と推奨・課題の文面（Issue の本文・仕様の文書）を読み取りで調べ、手 `approve_plan`（仮決めで承認する）か `escalate`（調べた内容と推奨を付けて人へ上げる）のどちらかを返す。
- **SV が上げなければならない場合**（判断点の指示文にだけ書く。core の検査にも受入基準にもしない）: 計画が課題の文面の範囲・完了条件から外れている。論点の問いのうち、推奨では範囲・完了条件・予算が決まらないもの・好みを問うものがある。根拠を示せない。SV の判断は LLM で結果が決まらず、テストで確かめられないため、指示文で守らせる。S1 では「取り消せない操作（本番に届く切り替え・削除・外への送信）をタスクに含む」もここに入れていたが、S1b で外す（決まっていること 8 の ③。下の 7 の「取り消せない操作は計画の段で止めない」）。削除・外への送信などの不可逆操作は、実行のときに別に人の承認が要るので、計画の承認では通らない（下の 6）。
- **承認の実行**: `approve_plan` を返したら、core が、人の計画の承認（T5）と同じ書き込みで課題を進める（承認の版の照合・タスクの作成・統合先の記録・答えの無い論点の問いへ推奨を答えとして記録、を含む）。承認の記録は、回答した者 `supervisor`・経路 `invoker`・本人確認の方式 `none` で残し、人の承認と見分けられるようにする（出どころは「クリティカル設計決定」の 2）。
- **core の検査**（SV の出力に関わらず、承認を書く直前に照らす。見るのは、モード・大きさ・版・状態だけ）: モードがまだ `delegated` か。課題がまだ計画の承認待ちで、SV が読んだ版と同じ版か。`size` が S・M か（S1b で S・M・L）。どれかが外れたら承認しない（対処の記録の結果は `rejected`・理由 `state_changed`）。判断の間にオーナーが同じ課題の計画を承認・却下していたら承認しない（理由 `owner_answered`）。
- **上げたとき**: 課題は計画の承認待ちのまま、人の一覧（`needs_human`）へ移る。SV が調べた内容と推奨は、`flywheel show` と画面の課題の詳細で読める。
- **判断できなかったとき**（判断点の失敗・不正な出力・枠超過・サイクルの費用の上限で起動できなかった・利用上限〔rate limit〕に当たった）: 承認しない。枠超過・サイクルの費用の上限・利用上限で起動できなかったときも含め、止まり方 `plan_approval`・手 null・結果 `failed` の対処の記録を残し、課題は計画の承認待ちのまま人の一覧へ移る（黙って止めない。決まっていること 7）。
  - 利用上限は、サイクルの中で先に利用上限が分かっていて判断点を呼ばなかったとき（いまの保留の道の `jc.RateLimited()`）と、判断点を呼んで利用上限で終わったとき（`call.Run.RateLimited`）の両方を指す。いまの保留の道は、どちらのときも対処の記録を残さずにスーパーバイザー待ちのまま次のサイクルへ残すが（`internal/core/supervisor_stage.go`）、計画の承認の出番では、費用の上限と同じく結果 `failed` の記録を残して `needs_human` へ入れる。その版は SV へ渡し直さないので、利用上限が解けた後もオーナーの承認を待つ（クリティカル設計決定の 10）。保留の道の利用上限の扱いは変えない。
- **同じ版を 2 回判断しない**: 上げた・判断できなかった（・断った）版の計画は、SV へ渡し直さない。計画が作り直されて新しい版になれば、対象の条件を満たす限り、また対象になる。
- **人の一覧に出さない間**: 宣言の `auto_cycle` が真で、承認を待っている版が上の対象の条件を満たし、まだ SV に判断されていない（上げた・判断できなかった記録が無い）間だけ、その課題を `flywheel status --json` の `supervisor_checking` に入れ、`needs_human` に入れない（決まっていること 2）。横断のあなた待ち（`needs-human`）にも入れない。これで、ブラウザの通知の対象にもならない（通知の側は変えない。決まっていること 1）。`auto_cycle` が偽のとき、またはサイクルの費用の上限・SV の判断点の枠超過・利用上限で判断できなかった（結果 `failed` の記録が残った）ときは、`needs_human` に入れる。
  - `auto_cycle` が偽のときも、手で回したサイクルの段 `supervise` では対象にする（`auto_cycle` が決めるのは、どちらの一覧に入れるかだけ）。その間にオーナーが先に承認・却下すれば、SV の承認は `owner_answered` で断られる。
- **費用**: SV の判断点の上限額は、いまの `judgment_budget_usd.SV` を使う。

- **利用上限（rate limit）のとき**: 費用の上限と同じに扱う。結果 `failed` の記録を残して `needs_human` へ入れ、その版は SV に渡し直さない（上限が解けた後もオーナーの承認を待つ）。利用上限が長く続いても、計画が人にも見えずに止まることが無い（決まっていること 7。クリティカル設計決定の 10）。

### 3. 仮決めの記録（S1。S1b で仮決めの表へ足す）

- SV が計画を承認した・上げた・判断できなかった・断られた、はどれも、SV の対処の記録（表 `supervisor_action`）に 1 件ずつ残す。保留を作らずに呼ぶので、記録は保留を指さない（`hold_id` は null）。止まり方は新しい値 `plan_approval`。
- 記録には、課題・計画の版・手・結果・理由（断りの理由）・調べたこと・根拠・推奨を持つ。キーの名前と型は「クリティカル設計決定」の 7 の表のとおり。
- SV の承認（手 `approve_plan`・結果 `executed` の記録）を、仮決めとして C-159 が記録できるようにする（S5 の後は区分が記録だけのもので、未確認の件数と既定の一覧には数えない。`--all` で読む）。S1 は、`flywheel show <課題> --json` で、計画の承認が SV の仮決めであること（承認の記録の回答した者 `supervisor`・経路 `invoker`）と、その対処の記録（調べたこと・根拠）が読めるところまで。確かめた／やり直す の状態・「おかえり」での提示・やり直しの動きは C-159 が受け持つ。
- **S1b**: SV の承認を、C-159 の仮決めの表 `provisional_decision` にも 1 行ずつ書く（大きさ S・M・L のどれでも。決まっていること 8 の ④ と、`supervisor-provisional-decisions.md` の決定 10）。中身は下の 7 の「仮決めの記録」。

### 4. 計画の範囲の中の推奨の案の選択（S3）

- 任せるモードで、SV が人へ上げようとする問いのうち、推奨の案があり、その案が計画の範囲の中（範囲・完了条件・予算を変えない）で、取り消せない操作に関わらないものは、SV が推奨の案で答えて進め、仮決めとして記録する（「あなた待ち」に出さない）。
- SV が受ける待ちの種類:
  - SV が先に受けている待ち（子の問い・下書きの問い・`review-continue`）のうち、いま SV が上げているもの。
  - 人あてのゲートのうち `design-deviation`・`implement-deviation`（設計・要件・作業範囲の逸脱）。ただし、計画の範囲を変えない逸脱に限る。範囲・完了条件・予算を変える逸脱は、いまのまま人へ上げる。
- `review-human`（レビュー対応で人の判断が要る）は、任せるモードでも人あてのまま（SV は受けない）。
- 範囲・完了条件・予算を変える問い、好みを問う問い、取り消せない操作に関わる問いは、いまのまま人へ上げる（§21.5 の歯止め）。
- いまの作りでは、人あてのゲート（`decider: human`）は SV を呼ばずにオーナーの保留になり、`flow approve --owner-hold` は回答した者が `supervisor` の回答を断る（§21.5）。S3 では、任せるモードのときだけ、`design-deviation`・`implement-deviation` の待ちを SV が先に受けられるよう、この 2 点を変える。どう変えるか（フローの定義の `decider` を変えるか、core の側で任せるモードのときだけ先に SV へ渡すか、`--owner-hold` の断りをどこまで緩めるか）は、S3 の着手のときに仕様へ書き足す（この文書では受入基準にしない）。
- **S3 の決定（C-162 S1 で入れた）**: 振り分けは core の側で任せるモードのときだけ先に SV へ渡す形にした。フローの定義の欄 `delegate_inputs` を持つ人あてのゲートだけが対象で、`flow approve --supervisor-action` の口を足し、`--owner-hold` の断りは変えない。決定は `docs/features/delegate-mode-recommended-choice.md` を正とし、上の「S3 の着手のときに書き足す」は、そちらに置き換わった。

### 5. 条件付きで任される運用の操作・確かめの仕事を自分で起こす・前提を実物で確かめる（S4）

- 任せるモードの残りの要素（決まっていること 4 の②③④）。中身は S3 までの実物を見てから決める（この文書では受入基準にしない）。
  - ② 条件付きで任される運用の操作: 条件を満たすときだけ SV に任される運用の操作。どの操作をどの条件で任せるかは、S3 までの実物を見てから決める。
  - ③ 確かめの仕事を自分で起こす: 仮決めで進めた課題について、確かめるためのタスク・フォローアップを SV が起こす。
  - ④ 前提を実物で確かめる: SV が仮決めの根拠にする前提（ファイル・設定・状態）を、記憶や文書ではなく実物で確かめてから決める。

### 6. どのモードでも人へ上がるもの（S1・S1b で守る線）

- 取り消せない操作: main マージ以外の不可逆操作（`delete`・`external_send`・`other`）の承認。SV は承認しない（手が無い）。main マージは #1975 のとおり。PR の main マージは「本番に届く切り替え」に含めず（#1975 のとおり進む）、本番に届く切り替え（例: ストアの移行を含む実行ファイルの切り替え）は main マージとは別の操作で、どのモードでも人へ上げる。実行ファイルの切り替えは人が行う切り替えの段で止まり、計画の承認の段では止めない。これらは、その操作を行う段（不可逆操作の承認・本番への切り替え）で止める。計画の承認の段では止めない（S1b。決まっていること 8 の ③）。
- 課題の上限を増やす承認（種類 `budget`）。
- 設定の変更（モードの切り替えを含む）。SV には設定を変える手が無い。
- 大きさを決められない計画・見込みか上限が大きさごとの枠を超える計画・オーナーが手を入れた課題の計画。L の計画は、S1 ではここに入っていたが、S1b で、任せるモードでは下の 7 の条件つきで SV に任せる（`standard`・`cautious` では、いまどおり人へ上がる）。
- 仕様より狭い L の計画で、残りを起票できないもの（S1b。下の 7 の「起票できるかの前もった判定」。SV の判断点を呼ばずに人へ上げる）と、承認のときに残りの起票が誤りで終わったもの（S1b。承認を巻き戻して人へ上げる）。

### 7. 任せるモードで、L の計画も条件つきで SV が仮決めで承認する（S1b。C-169）

S1 の出番（上の 2）をそのまま使い、対象の大きさに L を足す。L の計画には、決まっていること 8 の条件を足す。S/M の計画の扱いは、この節の「仮決めの記録」と「取り消せない操作は計画の段で止めない」のほかは変えない。残りの起票と「起票できるかの前もった判定」は L の計画だけに求め、S/M の計画は、受け持たない受入基準があっても、S1 のまま起票せずに SV が承認しうる（これまでの問いと答え 1-3）。受け持たない受入基準の保存（下の「受け持たない受入基準の保存」）は、大きさに関わらずすべての計画の記録で行う（L の判定が読むため。S/M の承認の判定は読まない）。

- **対象**: 効いているモードが `delegated` で、計画の承認待ちの課題のうち、承認を待っている版の計画が次をすべて満たすもの。
  - `size` が `L`。
  - 見込み・課題の上限・タスクごとの枠の合計が、宣言の `size_budgets_usd.L` の `impl`＋`review` を超えない（S1 の `planApprovalFits` と同じ規則を、L の枠で照らす。決まっていること 8 の ②）。
  - その課題が、オーナーが手を入れた課題でない。
  - その版を、SV がまだ判断していない。
  - 起票できない計画でない（下の「起票できるかの前もった判定」）。
- **対象にしないもの（はじめから人へ上がる）**: L の枠を超える L の計画。オーナーが手を入れた課題の L の計画。起票できない L の計画（取り込み元の範囲が `partial` なのに受け持たない受入基準が 1 件も無い・受け持たない受入基準の保存が無い古い版・受け持たない基準の識別を一覧で引けない）。モードが `delegated` でないときの L の計画（`standard`・`cautious` は、いまどおり人へ上がる）。
- **起票できるかの前もった判定**（L の計画だけ。SV の判断点を呼ぶ前に core が計画の記録から判定する。これまでの問いと答え 1-1・1-4）:
  1. 計画の記録に `acceptance_criteria` があり、根に `deferred_criteria` の欄が無い版は、受け持たない受入基準の保存が無い古い版として、起票できない。
  2. `deferred_criteria` の要素の識別が、同じ記録の `acceptance_criteria` の `items` に 1 件でも無ければ、起票できない（基準の文を引けないため）。
  3. 取り込み元の範囲 `source_issue_scope` が `partial` で、`deferred_criteria` が 1 件も無い（欄が無いか空の）計画は、残りが最後のタスクの本文の文だけで識別が無いので、起票できない。
  4. それ以外は起票できる。`deferred_criteria` が 1 件以上なら仕様より狭い計画で、承認のときにその基準を起票する。`deferred_criteria` が 0 件で `source_issue_scope` が `partial` でない計画（取り込み元の範囲が `whole`・null・省略の計画、仕様の文書を持たない計画を含む）は、仕様より狭くなく、起票は無い。
  - `acceptance_criteria` を持たない計画（仕様の文書を持たない課題の計画）は、1 には当たらない（受け持たない受入基準を持ちえない。`checkPlanCoverage` は一覧の無い計画の識別を不正にする）。
  - 起票できない計画は、対象にしないもの（はじめから人へ上がる）として扱い、SV の判断点を呼ばず、対処の記録も残さない（S1 の「大きさを決められない」「枠を超える」と同じ扱い）。判定は、出番の選び方と一覧の振り分けが共有する 1 か所（`loadUnjudgedPlanApprovalTarget` が呼ぶ候補の判定）に置き、`supervisor_checking` と `needs_human` の振り分けが出番の選び方と食い違わないようにする。
- **段・承認の実行・core の検査・上げたとき・判断できなかったとき・同じ版を 2 回判断しない・人の一覧に出さない間・費用**: S1（上の 2）と同じ。承認を書く直前の core の検査の「大きさ」は S・M・L のどれかであること。`supervisor_checking` への振り分けは、L の対象（上の条件を満たし、まだ判断していない版）も同じく入れる。
- **SV の判断点の入力**: L の計画では、S1 の入力に加えて、計画が受け持たない受入基準（`deferred_criteria` の識別・理由と、受入基準の一覧から引いた基準の文）と、取り込み元の範囲（`source_issue_scope`）を区画として渡す。区画には「承認すると、これらは課題として起票される」と書く。SV は、受け持たない基準が仕様と計画の理由に照らして妥当か（後回しにしてよいものか）を、承認の根拠に含める（指示文で守らせる。受入基準にしない）。S/M の計画の入力は S1 のまま変えない（S/M では起票しないため。これまでの問いと答え 1-3）。
- **取り消せない操作は計画の段で止めない**（決まっていること 8 の ③。取り消せない操作の例: 削除・外への送信、ストアの移行を含む実行ファイルの切り替え。実行ファイルの切り替えは main マージとは別の操作で、人が行う切り替えの段で止まり、計画の承認の段では止めない）: SV の指示文の「必ず上げる場合」から、「取り消せない操作（本番に届く切り替え・削除・外への送信）をタスクに含む」を外し、「取り消せない操作は、その操作を行う段（不可逆操作の承認）で別に人の承認が要る。計画にそれを含むことだけを理由に上げない」と書く。S/M の計画にも同じ指示文が効く（指示文は大きさで分かれていない）。不可逆操作の承認（`delete`・`external_send`・`other`）を SV が通さないことは変えない（上の 6）。
- **残りの起票**（決まっていること 8 の ①）:
  - 仕様より狭い L の計画を SV が承認するときは、承認と同じトランザクションの中で、計画が受け持たない残りを課題として起票する。起票の誤りで終わったら、承認も対処の記録の `executed` も書かず（トランザクションを巻き戻す）、止まり方 `plan_approval`・手 null・結果 `failed` の対処の記録を残して（調べたことの欄に「残りを起票できなかった」と理由）、課題は計画の承認待ちのまま `needs_human` へ移る。その版は SV へ渡し直さない（S1 の「判断できなかったとき」と同じ）。
  - 起票するのは、計画の記録の `deferred_criteria` の要素（受け持たない受入基準）だけ（これまでの問いと答え 1-1）。取り込み元の範囲が `partial` で `deferred_criteria` も持つ計画では、`deferred_criteria` の基準を起票し、最後のタスクの本文に文で書かれただけの残りは起票しない（識別が無いため。下の「やらないこと」）。仕様の文書のスライスの表の、実装対象より後のスライスは起票しない。
  - **起票した課題の形**（これまでの問いと答え 1-2・オーナーの添え書き 1）: 受け持たない受入基準 1 件につき、新しい課題を 1 件作る（既存の「<元の課題>のフォローアップ」の課題へは足さない。P4 にしない）。
    - 題名: 基準の文（計画の記録の `acceptance_criteria` の `items` から識別で引いた `text`。判断点の出力から作らない）。
    - 本文: 基準の文・基準の識別・計画の理由（`deferred_criteria` の `reason`）・元の課題の ID と計画の版・仕様の文書の場所（`acceptance_criteria` の `path`）。
    - 出どころ `followup`・`followup_of` は元の課題（`insertChallengeRow` の規則のまま）。状態は未分類。
    - 優先度は、承認のときの元の課題の優先度と同じ値。
    - 元の課題を前提の課題として付ける（作業ログには課題の `create` と、前提の `dep_add` を残す。`createFollowupChallenge` と同じ残し方）。
    - 前提の課題の扱いは、いまの作りのまま使い、新しい待ちの規則は足さない。前提が待たせるのは委譲の起動だけ（`internal/core/dependency.go` の注記）なので、起票した課題は、元の課題の完了を待たずに分類・計画（L なら SV の承認）へ進みうり、委譲は元の課題が済むまで待つ。オーナーの意図は、残りも任せるモードで自分で計画まで進む（L なら、それも SV が承認しうる）ことで、P4 のフォローアップに積んで止めないこと（オーナーの添え書き 1。問い187 の「残りの区切りを別の課題として起票し、そのまま進める」）。
  - 起票した課題の ID は、仮決めの記録の「決めたこと」の文に書く（下の「仮決めの記録」）。
- **受け持たない受入基準の保存**（これまでの問いと答え 1-4）:
  - core が計画の記録（`task_plan.spec`）に `acceptance_criteria` を書き足すとき（`addAcceptanceCriteria` を呼ぶ所）に、根に `deferred_criteria`（要素は識別 `id` と理由 `reason`。検査した計画の出力の受け持たない基準。0 件なら空の配列）を、`acceptance_criteria` と並べて書く。計画の大きさに関わらず書く。
  - 判断点の出力にも同じ名前の欄 `deferred_criteria` がある（出力を詰めた計画の記録に、そのまま残りうる）。core は、根の `deferred_criteria` が 1 つだけになるように、出力の欄を検査した値で置き換える（JSON のキーを重ねない）。中身は検査した出力の値と同じ。
  - `acceptance_criteria` を書き足さない計画（仕様の文書の受入基準を検査していない計画）には、`deferred_criteria` を書き足さない。
  - 保存が無い古い版は、`acceptance_criteria` があり、根に `deferred_criteria` の欄が無い版を指す。そういう L の計画は起票できない計画として、SV の判断点を呼ばずに人へ上げる（上の「起票できるかの前もった判定」の 1）。判断点が `deferred_criteria` を書いていた古い版（欄がある版）は、保存がある版として読む。その欄は、版を作ったときに同じ記録の `acceptance_criteria` の一覧と突き合わせて検査を通った値（`checkPlanCoverage`）なので、書き足した値と同じ形と意味を持つ。
  - 古い版を書き直す移行は行わない（マイグレーションを足さない）。
- **仮決めの記録**（決まっていること 8 の ④）:
  - SV の `approve_plan` が結果 `executed` で終わったら、同じトランザクションの中で、仮決めの表 `provisional_decision` に 1 行を書く（C-159 の唯一の書き込み口 `recordProvisionalDecisions` を通す）。仮決めの種類は新しい値 `approve_plan`（対象の手の表 `provisionalKindByHand` に `approve_plan` の行を足す。列 `kind` に値の制約は無いので、マイグレーションは要らない）。
  - 起票した課題の ID と件数は、対処の記録のどの欄にも無い（対処の記録のキーと型は変えない。決定 7）。`recordProvisionalDecisions` に、起票の結果（起票した課題の ID の並びと件数）を渡す引数を足す。対処の記録（`supervisor_action`）には計画の大きさ（S/M/L）の欄も無いので、承認した計画の大きさも同じ引数に入れる（`approvePlan` の手元の承認対象の大きさを渡す）。`questions` の「大きさ <S|M|L>」はこの引数の値から作る。唯一の書き込み口は保ち、その引数を使うのは種類 `approve_plan` の行だけにする。ほかの種類の呼び出し（`applySupervisorHand`・`recordSupervisorAnswer`・`recordSpecSupervision`）は、起票の結果を渡さず、行の中身は変わらない（これまでの問いと答え 1-5）。
  - ほかの種類の行の決めたこと（`decision`）の文は、いまのコード（`internal/core/provisional.go` の定型の文と手ごとの組み立て）のまま変えない。`split_followup` は「この条件をフォローアップの課題へ回し、残りの条件で判定させた。」、`replan` は「計画を作り直す（課題を分類済へ戻した）。」、`proceed` は「いまの下書きのまま計画へ進めた。」で、どれも SV の添え書き（`note`）が空でなければ改行を挟んで足す（`withNote`）。`answer` は、SV の答えの文そのもの（問いごとに 1 行）。受入基準は、手ごとに 1 行に分け、この文を逐語で書いて確かめる（これまでの問いと答え 2-1。比べる先の文を仕様に置き、テストの期待値を決められるようにする）。
  - 大きさ S・M・L のどれでも書く。S/M の分は、C-159 の文書の決定 10 で C-158 の受け持ちと決まっていたのに S1 に入らなかったもので、S1b で入れる。
  - 1 行の中身: 課題は承認した課題、タスクは無し（`task_id` null）、`question_index` は null、何についての判断か（`questions`）は「計画の版 <n>（大きさ <S|M|L>）を承認してよいか」の 1 件、決めたこと（`decision`）は「計画の版 <n> を承認した。」に、残りを起票したときは「受け持たない受入基準 <k> 件を <C-m>・<C-p> へ起票した。」（起票した課題の ID を作った順に「・」でつなぐ。<k> は起票した件数）を続け、SV の添え書き（`note`）があれば改行を挟んで足す。根拠（`basis`）は対処の記録の根拠。
  - 上げた（`escalate`）・判断できなかった（`failed`）・断られた（`rejected`）記録からは、仮決めの行を作らない（C-159 の規則のまま）。
  - 区分は記録だけのもの（`review_class` が `record_only`。flywheel が固定する。S5・C-159 の決定 14）。要約は「計画の第 <n> 版を承認した」、理由は承認の根拠、ほかの案は空で、読むときに組み立てる。状態は `pending` のまま残る。
  - 認める口（`flywheel provisional confirm <PD-n>`）は、種類 `approve_plan` の行も、ほかの種類と同じく ID を指定すれば認める（C-159 の S1 のまま。新しい口は作らない）。「直す」（C-159 の S2）の動きは C-159 が受け持つ。

### 文書の更新

この文書の決定が入る PR で、次の記述を合わせて直す（CLAUDE.md のテスト方針により、文書の文言を検査するテストは置かない）。

- `docs/architecture.md` D27・§21.5: 「SV は承認しない」に、任せるモードでの計画の承認（仮決め）の例外を足す。S1b で、例外の大きさに L（条件つき）を足す。
- `docs/features/core-redesign-s4b.md`: SV の手の一覧と出番に、計画の承認の出番（止まり方 `plan_approval`・手 `approve_plan`）を足す。
- `docs/features/fewer-gates-around-main.md` の「やらないこと」の「小さい課題の計画の承認を省くこと（未決）」に、この文書を指す注記を足す。
- `docs/glossary.md`: 仮決め を足す（モードは C-157 が足した）。S1b で、仮決めの行の「S/M の計画の承認」を「計画の承認（L は条件つき）」に直し、仮決めの一覧に出ることを足す。
- `docs/features/supervisor-provisional-decisions.md`（S1b）: 仮決めの種類の表に `approve_plan` を足し、「前提が入った後に確かめる点」と決定 10 の、C-158 が受け持つ分が入ったことを書く。
- `docs/features/autonomy-mode.md`（S1b）: 任せるモードの説明の「L は人へ上がる」に当たる記述があれば、条件つきで SV が承認する形に直す。

## 受入基準（S1。出荷済み）

> 出荷済みのスライスの分（C-158。flywheel#2043 で main に入った）。前提は C-157 が main に入っていること。モードの欄の名前・値は C-157 の実物（`autonomy`・`delegated`・`standard`・`cautious`）に合わせて書いている。下の「前提が入った後に確かめる点」を参照。S1 の「モードが `delegated` で `size` が `L` なら SV の判断点を呼ばず `needs_human` に入る」の行は、S1b で置き換えたので外した。置き換えた後の振る舞いは、下の `## 受入基準`（S1b）にある。

- [x] モードが `delegated` で、計画の承認待ちの課題の計画の `size` が `S` で、見込みと上限が `S` の枠に収まるとき、サイクルの段 `supervise` で SV の判断点が呼ばれ、SV が `approve_plan` を返すと、課題は進行中になる。
- [x] 同じ条件で SV が `approve_plan` を返すと、承認した版の計画のタスクが作られる。
- [x] モードが `delegated` で、計画の `size` が `M` で、見込みと上限が `M` の枠に収まるときも、SV が `approve_plan` を返すと、課題は進行中になる。
- [x] SV の `approve_plan` で書かれた計画の承認の記録は、種類 `plan`・決定 `approved`・回答した者 `supervisor`・経路 `invoker`・本人確認の方式 `none` を持つ。
- [x] SV の `approve_plan` で承認した計画に、答えの無い論点の問いがあれば、推奨の選択肢が答えとして、回答した者 `supervisor` で記録される。
- [x] モードが `delegated` で、計画の `size` が null のとき、SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [x] モードが `standard` のとき、`size` が `S` の計画の承認待ちの課題に SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [x] モードが `cautious`（宣言の `supervisor` が偽で `autonomy` が無い場合を含む）のとき、`size` が `S` の計画の承認待ちの課題に SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [x] モードが `delegated` で、`size` が `S` の計画の見込み（`budget_impl_usd`＋`budget_review_usd`）が、宣言の `size_budgets_usd.S` の `impl`＋`review` を超えるとき、SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [x] モードが `delegated` で、`size` が `S` の計画の見込みは枠に収まるが、`budget_limit_usd` が `size_budgets_usd.S` の `impl`＋`review` を超えるとき、SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [x] モードが `delegated` で、オーナーが前の版の計画を却下した課題の、次の版の `size` が `S` の計画は、SV の判断点へ渡されず、`needs_human` に入る。
- [x] モードが `delegated` で、オーナーが作り直しの印 `replan` を付けて保留に回答した課題の、作り直された `size` が `S` の計画は、SV の判断点へ渡されず、`needs_human` に入る。
- [x] モードが `delegated` で、宣言の `auto_cycle` が真のとき、SV がまだ判断していない `S`・`M` の対象の計画の承認待ちの課題は、`flywheel status --json` の `supervisor_checking` に入り、`needs_human` に入らない。
- [x] モードが `delegated` で、宣言の `auto_cycle` が真のとき、SV がまだ判断していない `S`・`M` の対象の計画の承認待ちの課題は、横断のあなた待ちの API（`needs-human`）の要素に入らない。
- [x] モードが `delegated` で、宣言の `auto_cycle` が偽のとき、SV がまだ判断していない `S` の対象の計画の承認待ちの課題は、`needs_human` に入り、`supervisor_checking` に入らない。
- [x] SV が `escalate` を返すと、課題は計画の承認待ちのまま `needs_human` に入る。
- [x] SV が `escalate` を返すと、`flywheel show --json` の `supervisor_actions` の要素の `findings` に、SV が調べた内容が出る。
- [x] SV が `escalate` を返すと、`flywheel show --json` の `supervisor_actions` の要素の `recommendation` に、SV の推奨が出る。
- [x] SV が `escalate` を返した版の計画は、次のサイクルの段 `supervise` で、SV の判断点へ渡し直されない。
- [x] SV の判断点が失敗・不正な出力で終わると、計画の承認は記録されず、課題は計画の承認待ちのまま `needs_human` に入る。
- [x] サイクルの費用の上限で SV の判断点を起動できなかった対象の計画の承認待ちの課題は、`needs_human` に入り、`supervisor_checking` に入らない。
- [x] 利用上限（rate limit）に当たって SV の判断点が判断できなかった対象の計画の承認待ちの課題は、`needs_human` に入り、`supervisor_checking` に入らない。
- [x] 利用上限に当たって SV の判断点が判断できなかったとき、`flywheel show --json` の `supervisor_actions` に、`stop_kind` が `plan_approval`・`hand` が null・`result` が `failed` の要素が 1 件残る。
- [x] 利用上限に当たって判断できなかった版の計画は、利用上限が解けた後のサイクルの段 `supervise` でも、SV の判断点へ渡し直されない。
- [x] SV の判断の間にオーナーが同じ課題の計画を承認・却下していたら、SV の `approve_plan` は承認を書かず、対処の記録の結果は `rejected`・理由 `owner_answered` になる。
- [x] SV の判断の間に計画の版が変わったら、SV の `approve_plan` は承認を書かず、対処の記録の結果は `rejected`・理由 `state_changed` になる。
- [x] SV の判断の間にモードが `delegated` でなくなったら、同じく承認を書かず、対処の記録の結果は `rejected`・理由 `state_changed` になる。
- [x] SV が計画を承認したとき、`flywheel show --json` の `supervisor_actions` の要素は、`stop_kind` が `plan_approval`・`hand` が `approve_plan`・`plan_version` が承認した版の番号・`result` が `executed`・`hold_id` が null を持つ。
- [x] SV が計画を上げたとき、`supervisor_actions` の要素は、`stop_kind` が `plan_approval`・`hand` が `escalate`・`plan_version` が上げた版の番号・`result` が `executed` を持つ。
- [x] SV が判断できなかったとき、`supervisor_actions` の要素は、`stop_kind` が `plan_approval`・`hand` が null・`plan_version` が対象の版の番号・`result` が `failed` を持つ。
- [x] 止まり方が `plan_approval` でない対処の記録の、`supervisor_actions` の要素の `plan_version` は null である。
- [x] 止まり方が `plan_approval` でない対処の記録の、`supervisor_actions` の要素の `recommendation` は空の文字列である。
- [x] 計画の承認の判断点の出力が、`hand` に `approve_plan`・`escalate` 以外の手を持つとき、不正な出力として扱われ、計画の承認は記録されない。
- [x] 計画の承認の判断点の出力が、`hand` が `escalate` で `recommendation` が空のとき、不正な出力として扱われる。
- [x] 計画の承認の判断点の出力が、`hand` が `approve_plan` で `note` が空のとき、不正な出力として扱われる。
- [x] 公開の入口（`flywheel approve` など、`Verify` を通る口）からは、経路 `invoker` の計画の承認を成立させられない。
- [x] モードが `delegated` のとき、サイクルの段 `supervise` の後も、承認待ちの `delete`・`external_send`・`other` の不可逆操作は承認待ちのまま残る。
- [x] モードが `delegated` のとき、サイクルの段 `supervise` の後も、種類 `budget` の承認の記録は増えない。
- [x] モードが `delegated` のとき、サイクルの段 `supervise` の後も、課題の上限を増やす承認（種類 `budget`・`flywheel budget`）を待つ課題は `needs_human` に残る。

## 受入基準

（実装対象: S1b の範囲だけ。前提は、上の受入基準（S1。出荷済み）のうち「（S1b で改める）」の付かない行が成り立っていること。S3 以降の基準は、そのスライスの着手のときに足す。「仕様より狭い」の判定（これまでの問いと答え 1-1）・起票した課題の形と優先度（1-2）・S/M には起票を求めない（1-3）・受け持たない受入基準の保存と古い版（1-4）・起票した課題の ID の渡し方（1-5）は決まったので、その中身を基準にしている。ほかの手の仮決めの文が変わらないことは、手ごとに 1 行に分け、いまのコードの文を逐語で書いた（2-1）。L の計画の例は、仕様の文書を持たず取り込み元の対応も無い課題（仕様より狭くない）か、受け持たない受入基準を 1 件以上持つ課題で作る。）

- [ ] モードが `delegated` で、計画の承認待ちの課題の計画の `size` が `L` で、見込みと上限が `L` の枠に収まり、仕様の文書も取り込み元の対応も持たない課題のとき、サイクルの段 `supervise` で SV の判断点が呼ばれ、SV が `approve_plan` を返すと、課題は進行中になる。
- [ ] 同じ条件で SV が `approve_plan` を返すと、承認した版の計画のタスクが作られる。
- [ ] SV の `approve_plan` で書かれた `size` が `L` の計画の承認の記録は、種類 `plan`・決定 `approved`・回答した者 `supervisor`・経路 `invoker`・本人確認の方式 `none` を持つ。
- [ ] モードが `delegated` で、`size` が `L` の計画の見込み（`budget_impl_usd`＋`budget_review_usd`）が、宣言の `size_budgets_usd.L` の `impl`＋`review` を超えるとき、SV の判断点は呼ばれず、課題は計画の承認待ちのまま `needs_human` に入る。
- [ ] モードが `delegated` で、`size` が `L` の計画の見込みは枠に収まるが、`budget_limit_usd` が `size_budgets_usd.L` の `impl`＋`review` を超えるとき、SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [ ] モードが `delegated` で、オーナーが前の版の計画を却下した課題の、次の版の `size` が `L` の計画は、SV の判断点へ渡されず、`needs_human` に入る。
- [ ] モードが `standard` のとき、`size` が `L` の計画の承認待ちの課題に SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [ ] モードが `cautious` のとき、`size` が `L` の計画の承認待ちの課題に SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [ ] モードが `delegated` で、宣言の `auto_cycle` が真のとき、SV がまだ判断していない `L` の対象の計画の承認待ちの課題は、`flywheel status --json` の `supervisor_checking` に入り、`needs_human` に入らない。
- [ ] SV が `size` が `L` の計画に `escalate` を返すと、課題は計画の承認待ちのまま `needs_human` に入る。
- [ ] SV の判断の間に計画の版が変わったら、`size` が `L` の計画への SV の `approve_plan` は承認を書かず、対処の記録の結果は `rejected`・理由 `state_changed` になる。
- [ ] SV が `size` が `L` の計画を承認したとき、`flywheel show --json` の `supervisor_actions` の要素は、`stop_kind` が `plan_approval`・`hand` が `approve_plan`・`plan_version` が承認した版の番号・`result` が `executed` を持つ。
- [ ] モードが `delegated` で、`size` が `L` の対象の計画が受け持たない受入基準（`deferred_criteria`）を 1 件以上持つとき、SV の判断点の入力に、それらの基準の文を載せた区画が入る。
- [ ] モードが `delegated` で、`size` が `S` の対象の計画が受け持たない受入基準を 1 件以上持つとき、SV の判断点の入力に、受け持たない受入基準の区画は入らない。
- [ ] 受け持たない受入基準を 2 件持つ `size` が `L` の計画を SV が `approve_plan` で承認すると、元の課題を `followup_of` に持つ課題が、承認の前より 2 件増える。
- [ ] 同じ条件で、増えたそれぞれの課題の題名は、受け持たない受入基準のどれか 1 件の文で、2 件の題名は互いに違う。
- [ ] 同じ条件で、増えたそれぞれの課題の出どころは `followup` である。
- [ ] 同じ条件で、増えたそれぞれの課題の状態は未分類である。
- [ ] 同じ条件で、増えたそれぞれの課題の優先度は、元の課題の優先度と同じである（元の課題の優先度が P4 でない例で確かめる）。
- [ ] 同じ条件で、増えたそれぞれの課題は、元の課題を前提の課題として持つ。
- [ ] 同じ条件で、増えたそれぞれの課題の本文に、その課題の題名の基準の文が入る。
- [ ] 同じ条件で、増えたそれぞれの課題の本文に、計画の `deferred_criteria` のその基準の理由が入る。
- [ ] 同じ条件で、元の課題の「<元の課題の題名>のフォローアップ」の題名の課題は増えない。
- [ ] 同じ条件で、元の課題の「<元の課題の題名>のフォローアップ」の題名の課題がすでにあるとき、その課題の本文は承認の前後で変わらない。
- [ ] 受け持たない受入基準を 1 件以上持つ `size` が `S` の計画を SV が `approve_plan` で承認しても、元の課題を `followup_of` に持つ課題は増えない。
- [ ] モードが `delegated` で、`size` が `L` の計画の `source_issue_scope` が `partial` で、受け持たない受入基準が 1 件も無いとき、SV の判断点は呼ばれず、課題は計画の承認待ちのまま `needs_human` に入る。
- [ ] 同じ条件で、`flywheel show --json` の `supervisor_actions` に、その課題の要素は増えない。
- [ ] モードが `delegated` で、`size` が `L` の計画の記録に `acceptance_criteria` があり、根に `deferred_criteria` の欄が無いとき、SV の判断点は呼ばれず、課題は計画の承認待ちのまま `needs_human` に入る。
- [ ] モードが `delegated` で、`size` が `L` の計画の記録の `deferred_criteria` の要素の識別が、同じ記録の `acceptance_criteria` の `items` に無いとき、SV の判断点は呼ばれず、課題は `needs_human` に入る。
- [ ] モードが `delegated` で、宣言の `auto_cycle` が真のとき、起票できない `size` が `L` の計画（`source_issue_scope` が `partial` で受け持たない受入基準が無い）の承認待ちの課題は、`supervisor_checking` に入らない。
- [ ] モードが `delegated` で、`size` が `S` の計画の記録に `acceptance_criteria` があり、根に `deferred_criteria` の欄が無いときも、ほかの S1 の条件を満たせば、SV の判断点が呼ばれる。
- [ ] 仕様の文書の受入基準を検査して作った計画の版の記録（`task_plan.spec`）は、根に `deferred_criteria` を持ち、その要素は判断点の出力の受け持たない基準の識別 `id` と理由 `reason` を持つ。
- [ ] 仕様の文書の受入基準を検査して作り、受け持たない基準が無い計画の版の記録は、根に空の配列の `deferred_criteria` を持つ。
- [ ] 判断点の出力が `deferred_criteria` を書いた計画の版の記録の根には、`deferred_criteria` のキーが 1 つだけある。
- [ ] 仕様の文書を持たない課題の計画の版の記録（`acceptance_criteria` が無い記録）は、根に core が書き足した `deferred_criteria` を持たない（判断点の出力が欄を書かなかった場合）。
- [ ] 受け持たない受入基準を 1 件以上持つ `size` が `L` の計画の承認で、残りの起票が誤りで終わると、計画の承認は記録されない。
- [ ] 同じく残りの起票が誤りで終わったとき、課題は計画の承認待ちのままである。
- [ ] 同じく残りの起票が誤りで終わったとき、課題は `needs_human` に入る。
- [ ] 同じく残りの起票が誤りで終わったとき、`flywheel show --json` の `supervisor_actions` に、`stop_kind` が `plan_approval`・`hand` が null・`result` が `failed` の要素が 1 件残り、`result` が `executed` の要素は増えない。
- [ ] 同じく残りの起票が誤りで終わったとき、元の課題を `followup_of` に持つ課題は増えない。
- [ ] SV が `size` が `L` の計画を `approve_plan` で承認すると、`flywheel provisional list --all --json` に、その課題の、`kind` が `approve_plan`・`supervisor_action_id` がその承認の対処の記録の ID の要素が 1 件出る。
- [ ] SV が `size` が `S` の計画を `approve_plan` で承認したときも、`flywheel provisional list --all --json` に、その課題の、`kind` が `approve_plan` の要素が 1 件出る。
- [ ] 種類 `approve_plan` の仮決めの要素は、`review_class` が `record_only` で、既定の `flywheel provisional list --json` と `provisional_pending` には出ない（S5。C-159 の決定 14・21）。
- [ ] 種類 `approve_plan` の仮決めの要素の `decision` は、承認した計画の版の番号を含む。
- [ ] 受け持たない受入基準を起票した承認の、種類 `approve_plan` の仮決めの要素の `decision` は、起票したすべての課題の ID を含む。
- [ ] 受け持たない受入基準を 2 件起票した承認の、種類 `approve_plan` の仮決めの要素の `decision` は、「受け持たない受入基準 2 件を」を含む。
- [ ] SV の手 `split_followup`（結果 `executed`）で書かれる仮決めの要素の `decision` は、「この条件をフォローアップの課題へ回し、残りの条件で判定させた。」に、SV の添え書き（`note`）が空でなければ改行を挟んでその添え書きを続けた文である。
- [ ] SV の手 `replan`（結果 `executed`）で書かれる仮決めの要素の `decision` は、「計画を作り直す（課題を分類済へ戻した）。」に、SV の添え書き（`note`）が空でなければ改行を挟んでその添え書きを続けた文である。
- [ ] SV の手 `proceed`（結果 `executed`）で書かれる仮決めの要素の `decision` は、「いまの下書きのまま計画へ進めた。」に、SV の添え書き（`note`）が空でなければ改行を挟んでその添え書きを続けた文である。
- [ ] SV の手 `answer`（結果 `executed`）で書かれる仮決めの要素の `decision` は、対処の記録の `questions` の、その要素の `question_index` 番目の答え（`answer`）の文そのものである。
- [ ] SV が計画の承認の出番で `escalate` を返したとき、`flywheel provisional list --all --json` の要素は増えない。
- [ ] 計画の承認の出番で SV が判断できなかった（結果 `failed`）とき、`flywheel provisional list --all --json` の要素は増えない。
- [ ] 種類 `approve_plan` の仮決めは、`flywheel provisional confirm <PD-n>` で認められ、`flywheel provisional list --all --json` のその要素の `status` が `confirmed` になる（ID を指定すれば記録だけのものも認められる）。
- [ ] モードが `delegated` のとき、`size` が `L` の計画を SV が承認した後のサイクルの段 `supervise` の後も、承認待ちの `delete`・`external_send`・`other` の不可逆操作は承認待ちのまま残る。
- [ ] モードが `delegated` で、`size` が `L` の対象の計画のタスクの本文が削除・外への送信などの取り消せない操作を含むときも、SV が `approve_plan` を返すと、core は承認を断らず、課題は進行中になる。

### 前提が入った後に確かめる点

- C-157 は main に入っている（#2038）。上の受入基準は、その実物に合わせて、モードの欄 `autonomy`・任せるモードの値 `delegated`・標準の値 `standard`・控えめの値 `cautious` で書いてある。この文書の下書きは、任せるモードの値を `delegate`、控えめを宣言の誤り、`supervisor` が偽と任せるの組を未定と想定していた。実物との違いは次のとおりで、直した所は上の節と受入基準に反映してある。
  - 任せるモードの値は `delegate` ではなく `delegated`。「モードが `delegate`」と書いた行はすべて `delegated` に直した。
  - 控えめ `cautious` は宣言の誤りではなく、受け付ける値（`supervisor` が偽のいまの振る舞い）。
  - 「宣言の `supervisor` が偽でモードが任せる」の行は、実物では `autonomy` が優先するので、`supervisor` が偽でも `autonomy` が `delegated` ならモードは任せるになり、SV は使われる。この行は「モードが `cautious`（`supervisor` が偽で `autonomy` が無い場合を含む）」の行に直した。
  - 設定の読み取りの口の `autonomy: {value, default}` は想定どおり。
- 「判断の間にモードが `delegated` でなくなったら」の行は、C-157 のモードの切り替えの口（`flywheel settings set --autonomy <値>`）で確かめる。
- 設定の読み取りの口の `autonomy: {value, default}` と、控えめ・標準・任せるの受け付けは、C-157 の受入基準で確かめる。この課題では受入基準にしない。
- S1b の前提（C-158 の S1 と C-159 の S1）は、どちらも main に入っていることを 2026-12-15 に確かめた（`internal/core/supervisor_plan_approval.go`・`internal/core/provisional.go`）。S1b の受入基準は、その実物で確かめられる主張だけにしてある。
- 前の下書きで機能要件 7 に決めずに残していた 3 点（「仕様より狭い」の判定・起票した課題の形と優先度・S/M にも起票を求めるか）は、これまでの問いと答え 1-1〜1-3 で決まり、決まった中身を上の受入基準に足した。S1 の受入基準とは食い違わない（S1 の受入基準には、受け持たない受入基準を持つ計画の行が無く、S/M の振る舞いは変えない）。
- 起票した課題が「元の課題が済めば、自分で計画まで進む」ことは、前提の課題の扱い（いまの作り）に依り、この課題では変えないので、受入基準にしない（機能要件 7 の「起票した課題の形」）。

## スライス（出荷の単位）

実装対象: S1b

スライスの番号は、これまでの問いと答えでの呼び方に合わせて残している。前の下書きの S2（仮決めの確かめ: チャットの「おかえり」で 1 問ずつ示し、「確かめた」「やり直す」で答える口）は C-159 へ移した（これまでの問いと答え 1-8・オーナーの添え書き 1）。画面でのモードの切り替えは C-157 へ移した。S1b は C-169（#2046）で足した、S1 の続き（L の計画）。S2 の番号は C-159 へ移した分と紛れないよう使わない。

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 任せるモードで、S/M の計画の承認を SV が仮決めで行う: 対象の選び方（大きさ・予算の枠・オーナーが手を入れた課題・判断済みの版）、判断点の出番（止まり方 `plan_approval`・手 `approve_plan`・`escalate`）、core の検査、承認の記録の出どころ（`invoker`・`none`・`supervisor`）。SV の判断待ちの計画を `auto_cycle` が真の間だけ `supervisor_checking` へ分け、人の一覧と通知に出さない。仮決めの記録（対処の記録の `plan_version`・`recommendation`）と `flywheel show --json` での表示 | 20〜30（core の登録簿・SV の段と判断点・出力の型と検査・対処の記録・overview、ストアのマイグレーション、view、生成した型、SV の指示文、試験） | **出荷済み**（C-158。flywheel#2043） |
| S1b | 任せるモードで、L の計画も条件つきで SV が仮決めで承認する: 対象の大きさに L を足す（L の枠の照合は S1 の規則のまま）、計画の記録に受け持たない受入基準を保存する、起票できない L の計画（`partial` で受け持たない基準が無い・保存が無い古い版・識別を引けない）を SV を呼ばずに人へ上げる、L の計画の受け持たない受入基準を判断点の入力に渡す、承認と同じトランザクションで受け持たない基準ごとに元の課題と同じ優先度の課題を起票し、起票の誤りでは承認せずに人へ上げる、SV の指示文から「取り消せない操作を含む計画は上げる」を外す、SV の計画の承認（S/M/L）を C-159 の仮決めの表へ種類 `approve_plan` で書く（起票の結果を書き込み口へ渡す） | 12〜18（`supervisor_plan_approval.go`・`provisional.go`・`judgment_j2.go`／`plan_criteria.go`〔保存〕・課題の作成と前提の付け方〔`followup_challenge.go` の近く〕・`overview.go` の振り分け〔判定の共有のまま〕・SV の指示文・試験・文書） | C-158 の S1 と C-159 の S1 が main に入っている（確かめ済み）。上の受入基準をすべて満たし、`make gate-pr` が通る。SV の指示文を変えるので `make schema-real` を回す |
| S3 | 計画の範囲の中の推奨の案の選択: 任せるモードで、SV が上げようとする問い（子の問い・下書きの問い・`review-continue`）と、計画の範囲を変えない `design-deviation`・`implement-deviation` の待ちを、推奨で答えて仮決めにする | 15〜25（core の SV・人あてのゲートの振り分け・`--owner-hold` の断り・指示文・試験） | S1 の出荷。人あてのゲートの振り分けの変え方を仕様へ書き足してある |
| S4 | 条件付きで任される運用の操作・確かめの仕事を自分で起こす・前提を実物で確かめる（#585 の②③④） | 未見積もり | S3 の出荷。②③④の中身を決めた仕様の追記 |

## やらないこと

- モードの欄・切り替えのコマンド・画面・設定の読み取りの口を作ること。理由: C-157 が作った（これまでの問いと答え 1-2・オーナーの添え書き 1）。
- 控えめのモードの中身を作ること。理由: 中身が決まっておらず、最初の区切りでは控えめを受けない（これまでの問いと答え 1-1）。
- 仮決めの確かめ（チャットの「おかえり」で 1 問ずつ示す・「確かめた」「やり直す」の口と動き）。理由: C-159 が受け持つ（これまでの問いと答え 1-8・オーナーの添え書き 1）。この課題は、C-159 が確かめられる形で記録するところまで。S1b で、計画の承認の仮決めを C-159 の仮決めの表へ書くが、種類 `approve_plan` の仮決めを「直す」ときの動き（承認した計画を作り直すか、残りの起票を取り消すか）は C-159 の S2 が決める。
- 完了と main マージの承認を変えること。理由: #1975 で、完了の検証が「満たした」課題はモードに関わらず人の承認なしで進むようになっている。任せるモードでそれ以上に広げる所（検証の後に中身が変わった等で完了確認待ちに残るもの）は、黙って入れると検証していない中身が main に入るので、この課題では扱わない。要求の文書の「会社で使える状態」の 2 のうち、検証の後に中身が変わった等で完了確認待ちに残る分は、この課題では SV に任せない（要求の文書の仮の線引きとの差）。
- 通知の決め方を変えること（人まで上がったものだけを通知する・仮決めを 1 日のはじめにまとめる、の通知の側）。理由: 通知の側はモードを見ない決定（決まっていること 1）で、C-156 が受け持つ。この課題は、SV の判断待ちを人の一覧に入れないことで、いまの通知の作りのまま対象から外れるようにするだけにとどめる。
- 「SV が上げなければならない場合」（範囲から外れる・好みを問う・根拠を示せない）を core の機械的な検査で守ること。理由: 指示文だけで守らせる決定（これまでの問いと答え 1-6）。core の検査は、モード・大きさ・版・状態のまま（S1b で、仕様より狭い L の計画の残りを起票できるかを、core の判定に足す。これは計画の記録の欄から機械的に決まるもので、SV の判断を検査するものではない）。
- 取り消せない操作（本番に届く切り替え・削除・外への送信）を SV に任せること。理由: どのモードでも人へ上げる決定（決まっていること 5）。S1b で、人へ上げる段は、その操作を行う段であって計画の承認の段ではないと明らかにした（決まっていること 8 の ③）が、操作そのものの承認は SV に任せない。
- 課題の上限を増やす承認・設定の変更を SV に任せること。理由: 課題の説明で、人へ上がるものとされている。（S1 では L の計画もここに入れていたが、S1b で、任せるモードでは条件つきで SV に任せる。決まっていること 8）
- 大きさごとの枠を超える L の計画を SV に任せること。理由: 予算は大きさごとの枠の中に限る決定（決まっていること 8 の ②）。
- 残りを GitHub の Issue として起票すること（取り込み元の Issue を分ける・子の Issue を作る）。理由: 外への送信に当たり、どのモードでも人へ上げる決定（決まっていること 5）と食い違う。計画を作る判断点の指示文も、計画で子の Issue の起票を求めない（`internal/invoker/prompts/j2.md`）。起票は、flywheel のストアの課題に限る。
- 仕様の文書のスライスの表（実装対象より後のスライス）を読んで、残りに数える・起票すること。理由: 「仕様より狭い」は、受け持たない受入基準と取り込み元の範囲 `partial` で判定すると決めた（これまでの問いと答え 1-1）。core はスライスの表を読まず、表を読む新しい読み取りを足さない。
- 取り込み元の範囲が `partial` の計画の、最後のタスクの本文に文で書かれただけの残りを起票すること。理由: 識別が無く、core が機械的に起票できない（これまでの問いと答え 1-1）。受け持たない受入基準が 1 件も無いのに `partial` の L の計画は、SV を呼ばずに人へ上げる。
- S/M の計画の承認で、受け持たない受入基準を起票すること・起票できないことで人へ上げること。理由: 残りの起票は、L の計画を SV に任せる条件として決まった（これまでの問いと答え 1-3）。S/M の承認は S1 のまま。
- 起票した残りを「<元の課題>のフォローアップ」の課題（優先度 P4）へ足すこと。理由: 残りごとに元の課題と同じ優先度の新しい課題を作り、任せるモードで止めずに進める決定（これまでの問いと答え 1-2・オーナーの添え書き 1）。
- 受け持たない受入基準の保存が無い古い計画の版を書き直す移行。理由: 保存が無い古い版の L の計画は人へ上げる決定（これまでの問いと答え 1-4）で足り、版の記録を後から書き換えない。
- `standard`・`cautious` のモードで L の計画の扱いを変えること。理由: モードが決めるのは何が人まで上がるかだけで（決まっていること 1）、L を SV に任せる決定は任せるモードのもの（決まっていること 8）。
- `review-human` を SV に任せること。理由: S3 で SV が受けるのは `design-deviation`・`implement-deviation` の、計画の範囲を変えない逸脱だけ（これまでの問いと答え 1-9）。
- 画面の対話の欄・ターミナルの対話のセッションでの「就寝中の代行」の手順を変えること。理由: 製品の任せるモードの手本として読むだけで、対話のセッションの手順は対象のリポジトリの外。

## クリティカル設計決定

決定 1〜11 の「決めた元」の、これまでの問いと答えの番号（1-1〜2-2）は、C-158 の下書きのときの問いと答えのもの。決定 14〜17 の「決めた元」の番号（1-1〜1-5）とオーナーの添え書き 1 は、C-169 の下書きのときのもの。

### 1. モードの設定は C-157 が作り、この課題はそれを前提にする

- **採用案**: モードの欄・切り替えのコマンド・画面・設定の読み取りの口は、RQ-3 の別の課題 C-157 で先に作り（#2038 で main に入った）、この課題はその後に着手した。形は `agent.json` の欄 `autonomy`（`cautious`・`standard`・`delegated`。既定は `standard`。`autonomy` が無ければ `supervisor` から読み替える）、設定の読み取りの口は `SettingsAutoCycle` にならった `autonomy: {value, default}`。この文書は C-157 の実物に合わせてある。
- **理由**: 3 つのモードの中身と画面をまとめて決められる。控えめは中身が決まっておらず、名前だけの値を置くと、選んだオーナーが「控えめにした」と思い込む。
- **代替案**: ① この課題の S1 でモードの設定も作る（任せるモードの振る舞いと一緒に確かめられるが、3 つのモードの形を 1 つの課題で先に決めることになる）。② 控えめを受け、振る舞いは標準と同じにする（名前を先にそろえられるが、中身の無い値になる）。
- **影響範囲**: C-157 の成果（`internal/core/agent_declaration.go`・`settings.go`・`settings_update.go`・`internal/cli/settings.go`・`internal/view/settings.go`・`web/src/api/types.gen.ts`）。この課題は、それらを読むだけ。
- **決めた元**: これまでの問いと答え 1-1・これまでの問いと答え 1-2・これまでの問いと答え 1-7・オーナーの添え書き 1

### 2. SV の計画の承認の出どころを、経路 `invoker`・方式 `none`・回答した者 `supervisor` にする

- **採用案**: 本人確認の登録簿の `(invoker, none)` の行が受ける操作に、計画の承認を足す。この組で計画の承認を書けるのは、SV の計画の承認の出番（core の内部の口）だけにする。公開の入口 `Verify` は、いまどおり経路 `invoker` を受けない。回答した者は `supervisor` にし、#1975 の完了の自動の承認（回答した者はワークスペースの行為者）と見分ける。
- **理由**: SV が保留を閉じる記録・#1975 の完了の自動の承認と同じ出どころの形にそろい、人の承認（`tty_confirm`・`relayed`・`ui`）と記録で見分けられる。登録簿の不変条件（本人確認つきの行と本人確認なしの呼び出しを交えない）は、公開の入口が `invoker` を受けないことで保つ。C-159 は、この出どころで SV の仮決めを見分けられる。
- **代替案**: ① 経路 `supervisor` を新しく足す（記録の見分けは明確になるが、登録簿・作業ログ・表示の閉集合を広げる手間が増える）。② SV を通さず、core が機械的に S/M の計画を承認する（費用は掛からないが、課題の文面との食い違い・取り消せない操作を含む計画を止められない。手本の「代わりに読んで決める」にならない）。
- **影響範囲**: `internal/core/verification.go`（登録簿）・承認の書き込み（`approval.go`・遷移 T5）・作業ログの表示。D27・§21.5 の「SV は承認しない」を、任せるモードの計画の承認に限って改める（設計書の更新が要る）。S1b の L の承認も、同じ出どころで書く（登録簿は変えない）。

### 3. SV の計画の承認を、保留を作らない新しい出番にする

- **採用案**: 計画の承認待ちの課題は保留ではないので、保留を作らずに、サイクルの段 `supervise` で SV の判断点を呼ぶ新しい出番にする。止まり方に `plan_approval` を足し（`spec_question` と同じく、保留には渡さず、判断点の入力と対処の記録にだけ使う）、選べる手は `approve_plan`・`escalate` の 2 つ（手の閉集合に `approve_plan` を足し、止まり方ごとに選べる手の表に `plan_approval: {approve_plan, escalate}` を足す）。対処の記録は、保留を指さない形で課題と計画の版を持つ。判断点の出力の型と指示文を足す。
- **理由**: 計画の承認待ちに保留を立てると、課題の状態が対応待ちへ移り、計画の承認の画面・遷移（T5）と食い違う。手を 2 つに絞れば、SV が承認以外の操作（範囲の変更・予算の増額）へ進む道ができない。
- **代替案**: 止まり方 `plan_approval` の保留を立て、既存の保留の道で SV に渡す（既存の道を使えるが、保留を閉じた後に承認する遷移を新しく作ることになり、承認が 2 段になる）。
- **影響範囲**: `internal/core/supervisor_kinds.go`・`supervisor_judgment.go`・`judgment_sv.go`・`supervisor_stage.go`・`supervisor_action.go`・`overview.go`（`supervisor_checking` の数え）・ストアのマイグレーション（対処の記録の列 `plan_version`・`recommendation`）・`internal/view/supervisor.go`・`internal/invoker/prompts/` の SV の指示文・出力の型。出力の型と指示文を変えるので `make schema-real` を回す。

### 4. SV に渡す計画の線: 大きさ・予算の枠・オーナーが手を入れた課題

- **採用案**: SV に渡すのは `size` が S・M の計画だけ。そのうち、見込み（`budget_impl_usd`＋`budget_review_usd`。無い額は宣言の既定から解決）か課題の上限（`budget_limit_usd`）が、宣言の `size_budgets_usd` のその大きさの `impl`＋`review` を超える計画は、S/M でも人へ上げる。オーナーが前の版の計画を却下した課題・作り直しを指示した課題は、次の版以降も人へ上げる（オーナーが一度でも計画に手を入れた課題は、次の版もオーナーが見る）。どれも SV の判断点を呼ぶ前に core が判定する。
- **理由**: 宣言の枠はオーナーが決めた「この大きさならこの額」なので、超える所が予算の判断に当たる（「予算は人へ上がる」の線）。オーナーがすでに関わっている課題で、オーナーの意図と違う計画を通す危険を避ける。
- **代替案**: ① 上限が見込みより大きい（上限の理由がある）計画だけを上げる。② 予算では上げない（課題の上限を増やす承認だけを人へ上げる、いまの線のまま）。③ オーナーが手を入れた課題の次の版も、ほかの S/M の計画と同じく SV に渡す。
- **影響範囲**: `internal/core/supervisor_stage.go`（対象の選び方）・`budget.go`（見込みの解決を使う）・`approval.go`・`hold_answer_write.go` の記録を読む問い合わせ。
- **S1b での改め**: 大きさの線（「S・M の計画だけ」）は、S1b で、任せるモードでは L の計画も条件つきで渡す形に改める（下の決定 12。オーナーの決定 2026-12-15）。予算の枠の線とオーナーが手を入れた課題の線は、L の計画にもそのまま当てる。
- **決めた元**: これまでの問いと答え 1-3・これまでの問いと答え 1-4

### 5. SV の判断待ちの計画を「スーパーバイザーが確認中」に入れる間

- **採用案**: 宣言の `auto_cycle` が真で、その版がまだ SV に判断されていない（上げた・判断できなかった記録が無い）間だけ、`supervisor_checking` に入れる。`auto_cycle` が偽のとき、またはサイクルの上限・SV の費用の上限で判断できずに残ったときは、`needs_human` に入れる。1 サイクルで SV に渡す件数に新しい上限は足さない。
- **理由**: SV が呼ばれるのはサイクルの段 `supervise` だけなので、自動のサイクルが止まっているとき・上限で判断できないときに、計画が人の一覧にも通知にも出ずに黙って止まることを防ぐ（決まっていること 7・#2016）。
- **代替案**: ① 任せるモードの対象の計画を、条件を付けずに `supervisor_checking` に入れる（黙って止まる道が残る）。② 一定の時間が経ったら `needs_human` へ移す（時刻の扱いが増え、テストが時刻に依る）。
- **影響範囲**: `internal/core/overview.go`（`listSupervisorCheckingIDs` に計画の承認待ちを足す）・横断のあなた待ちの API・`internal/core/progress.go`・`stalled.go`（`NeedsHumanChallenges` を読む所）。
- **決めた元**: これまでの問いと答え 1-5

### 6. 「SV が上げなければならない場合」は指示文だけで守らせる

- **採用案**: 計画が課題の文面の範囲から外れる・取り消せない操作をタスクに含む・好みを問う論点がある・根拠を示せない、のときに SV が上げることは、SV の判断点の指示文だけで守らせ、受入基準にしない。承認を書く直前の core の検査は、モード・大きさ・版・状態だけを見る。
- **理由**: SV の判断は LLM で結果が決まらず、テストで確かめられない。削除・外への送信などの不可逆操作は、実行のときに別に人の承認が要るので、計画の承認では通らない。
- **代替案**: core の機械的な検査でも守る（タスクの文面の語を見る・根拠の件数を数える等。偽陽性・偽陰性が出やすく、検査の線を保つ手間が増える）。
- **影響範囲**: `internal/invoker/prompts/` の SV の指示文。
- **S1b での改め**: 「取り消せない操作をタスクに含む」は、S1b で上げる場合から外す（下の決定 13。オーナーの決定 2026-12-15）。指示文だけで守らせることと、core の検査の線は変えない。
- **決めた元**: これまでの問いと答え 1-6

### 7. 対処の記録と SV の出力のキーの名前と型

- **採用案**: 既存の `supervisor_action`（`question`・`answer`・`basis`・`findings`・`note` など）と `SVOutput` の名前にならい、次の表のとおりにする。

  `flywheel show --json` の `supervisor_actions[]` の要素（既存のキーは変えず、2 つ足す。閉集合に値を足す）:

  | キー | 型 | 中身 |
  |---|---|---|
  | `stop_kind` | 文字列（既存） | 計画の承認の判断では新しい値 `plan_approval` |
  | `hand` | 文字列か null（既存） | 計画の承認の判断では `approve_plan`・`escalate`。判断できなかったときは null |
  | `result` | 文字列（既存） | `executed`・`failed`・`rejected` |
  | `reject_reason` | 文字列か null（既存） | `state_changed`・`owner_answered`。結果が `rejected` でなければ null |
  | `challenge_id` | 文字列（既存） | 課題（`C-<n>`） |
  | `hold_id`・`task_id` | null（既存） | 計画の承認の判断では保留・タスクを指さない |
  | `findings` | 文字列（既存） | SV が調べたこと |
  | `note` | 文字列（既存） | `approve_plan` のときは承認した訳 |
  | `basis` | 配列（既存。要素は `{path, locator}`） | 根拠の場所 |
  | `plan_version` | 整数か null（**新しい**） | 判断した計画の版。止まり方が `plan_approval` でなければ null |
  | `recommendation` | 文字列（**新しい**） | `escalate` のときの SV の推奨。ほかは空の文字列 |

  計画の承認の判断点の出力（`SVOutput` の形を使う。止まり方 `plan_approval` のときの規則）:

  | キー | 型 | 規則 |
  |---|---|---|
  | `hand` | 文字列 | `approve_plan` か `escalate` だけ（ほかは不正） |
  | `findings` | 文字列 | 必須（空でない。既存の規則のまま） |
  | `note` | 文字列 | `approve_plan` のとき必須（空でない） |
  | `basis` | 配列（要素は `{path, locator}`） | 根拠の場所。件数は core が数えない（決定 6） |
  | `recommendation` | 文字列 | `escalate` のとき必須（既存の規則のまま） |
  | `options`・`conditions`・`answers` | — | 使わない（省略か空。値があれば不正） |

  ストアの表 `supervisor_action` に列 `plan_version`（整数。NULL 可）・`recommendation`（文字列）を足すマイグレーションを置く。
- **理由**: 受入基準のテストのキーが実装者ごとに割れないよう、仕様で決める。既存の名前にそろえれば、C-159 と画面が既存の対処の記録と同じ読み方で読める。
- **代替案**: 計画の承認の記録を、別の新しい表・別のキー（`supervisor_plan_decisions` など）で出す（既存の記録と読み方が分かれ、C-159 が 2 か所を読むことになる）。
- **影響範囲**: `internal/core/supervisor_action.go`・`supervisor_judgment.go`（出力の検査）・`internal/view/supervisor.go`・ストアのマイグレーション・`web/src/api/types.gen.ts`（生成）・`internal/cli/json_contract_keys_test.go` が見る `show` のキー（最上位のキーは変えない）。S1b では、このキーと型は変えない（残りの起票・仮決めの記録は、対処の記録の外の表に書く）。
- **決めた元**: これまでの問いと答え 1-7

### 8. 仮決めの確かめは C-159 が受け持つ

- **採用案**: この課題は、任せるモードの SV の操作を、C-159 が確かめられる形（決定 2 の承認の出どころと、決定 7 の対処の記録）で仮決めとして記録するところまで。チャットの「おかえり」での提示・「確かめた」「やり直す」の口・やり直したときの動き（仮決めの後に課題が進んでいるときを含む）は、C-159 が受け持つ。
- **理由**: やり直しの動きは、課題の進み具合（タスクが動いている・main に入った）によって正しい戻し方が違い、この課題の S1 の価値（計画の承認で止まらない）とは別に決められる。
- **代替案**: この課題の S2 として確かめの口まで作る（やり直しの動きが決まるまで出荷できない）。
- **影響範囲**: この課題の範囲（スライスの表と「やらないこと」）。S1b で、計画の承認の仮決めを C-159 の仮決めの表へ書く（決定 14）。確かめの口と「直す」の動きは、引き続き C-159 が受け持つ。
- **決めた元**: これまでの問いと答え 1-8・オーナーの添え書き 1

### 9. S3 で SV が推奨の案で答えてよい待ちの種類

- **採用案**: SV が先に受けている待ち（子の問い・下書きの問い・`review-continue`）のうち、いま SV が上げているものに加えて、`design-deviation`・`implement-deviation` も、計画の範囲を変えない逸脱に限り、任せるモードの SV が受ける。`review-human` は人あてのまま。範囲や完了条件が変わる案は人へ上げる。
- **理由**: オーナーの 2026-12-14 の方向（#1862 の追記: 承認した計画の範囲の中で推奨の案を選ぶだけなら SV が答え、範囲や完了条件が変わる案は人へ上げる）に合わせる。逸脱の待ちで止まることを減らせる。範囲の判定を SV に任せる危険は、範囲を変える逸脱を人へ上げる線で抑える。
- **代替案**: ① 人あてのゲートは変えない（本人確認の決まりとフローの定義の `decider` を変えずに済むが、逸脱の待ちで止まる）。② `review-human` も SV が受ける（手本の「PR のマージは代わりに行う」に近づくが、`decider: human` の意味と `--owner-hold` の断りを広く変える）。
- **影響範囲**: S3 のとき: 人あてのゲートの振り分け（フローの定義の `decider`、または core の振り分け）・`flow approve --owner-hold` の断り・SV の指示文。D27・§21.5 の更新が要る。
- **決めた元**: これまでの問いと答え 1-9・オーナーの添え書き 1

### 10. 利用上限で SV が判断できなかった計画は、費用の上限と同じく人へ上げる

- **採用案**: 計画の承認の出番で、利用上限（rate limit）に当たって SV の判断点を起動できなかった・判断点が利用上限で終わったときは、費用の上限で起動できなかったときと同じに扱う。止まり方 `plan_approval`・手 null・結果 `failed` の対処の記録を残し、課題を計画の承認待ちのまま `needs_human` へ入れる。その版は SV に渡し直さないので、利用上限が解けた後もオーナーの承認を待つ。保留の道（いまの SV の出番）の利用上限の扱い（記録を残さずにスーパーバイザー待ちのまま次のサイクルへ残す）は変えない。
- **理由**: 利用上限が長く続いても、計画が人の一覧にも通知にも出ずに止まることが無い（決まっていること 7・#2016）。答え 1-5 の「上限で判断できずに残ったときは `needs_human`」と同じ線にそろう。
- **代替案**: いまの保留の道と同じく、記録を残さずに `supervisor_checking` のまま次のサイクルで呼び直す（上限が解ければ SV が仮決めで進められるが、利用上限が続く間は人の一覧にも通知にも出ない）。
- **影響範囲**: `internal/core/supervisor_stage.go`（計画の承認の出番の、`jc.RateLimited()`・`call.Run.RateLimited` のときの扱い）・`supervisor_action.go`（結果 `failed` の記録）・`overview.go`（`needs_human` への振り分け）。
- **決めた元**: これまでの問いと答え 2-2

### 11. 機密データ・外部連携

- 該当する決定は無い。SV は読み取りの道具だけを持つ（D5 の前提のまま）。外への送信・新しい外部連携は足さない。仮決めの記録はストアの中だけに置く。S1b の残りの起票も、ストアの課題を作る（足す）だけで、GitHub の Issue は作らない（外への送信を足さない）。

### 12. 任せるモードでは、L の計画も条件つきで SV に渡す（S1b）

- **採用案**: 計画の承認の出番の対象の大きさに L を足す。L の計画には、S/M と同じ線（大きさごとの枠・オーナーが手を入れた課題・判断済みの版）を L の枠で当て、加えて「起票できない計画でない」こと（判定の中身は決定 15・17）を、SV の判断点を呼ぶ前に core が判定する。判定は、対象の選び方と一覧の振り分けが共有している 1 か所（`loadUnjudgedPlanApprovalTarget` が呼ぶ候補の判定）に足し、`supervisor_checking` と `needs_human` の振り分けが出番の選び方と食い違わないようにする。承認を書く直前の core の検査の「大きさ」は S・M・L にする。モードが `delegated` でないときの L の扱いは変えない。
- **理由**: オーナーの決定（決まっていること 8）。計画は仕様と受入基準から割り出すもので、任せるモードで大事な関門は要求を受け取る所と仕様を作る所にある。予算の枠とオーナーが手を入れた課題の線は、L でも「人が見なくても落ちない」ための歯止めとして残す。判定を 1 か所に置くのは、S1 で、出番の選び方と一覧の振り分けを同じ判定にそろえた形（`supervisor_plan_approval.go` の注記）を崩さないため。
- **代替案**: ① L 専用の出番（別の止まり方・別の手）を作る（L の条件を分けて書けるが、対処の記録・仮決め・一覧の振り分けが 2 つに分かれ、C-159 が 2 種類を読むことになる）。② L は SV の判断点を呼ばずに core が機械的に承認する（費用は掛からないが、計画が課題の文面から外れていても止められない）。③ L は S/M の枠で照らす（L の計画のほとんどが枠を超えて人へ上がり、決定の目的に合わない）。
- **影響範囲**: `internal/core/supervisor_plan_approval.go`（`planApprovalSizeOK`・候補の判定・承認の書き込み）・`internal/core/overview.go`（判定の共有のまま。コードの変更は要らない見込み）・試験。D27・§21.5・`docs/glossary.md` の更新。

### 13. 取り消せない操作は、計画の承認の段では止めない（S1b）

- **採用案**: SV の指示文（`internal/invoker/prompts/sv.md` の節「計画の承認の出番」）の「必ず上げる場合」から、「取り消せない操作（本番に届く切り替え・削除・外への送信）をタスクに含む」を外し、「取り消せない操作は、その操作を行う段で別に人の承認が要る。計画にそれを含むことだけを理由に上げない」と書く。大きさで分けず、S/M/L のすべての計画の承認に効かせる。不可逆操作の承認（`delete`・`external_send`・`other`）を SV が通さないこと（手が無い）と、本番への切り替え（ストアの移行を含む実行ファイルの切り替えなど。要求の文書の「戻せない操作」）を人が行い、その切り替えの段で止めることは変えない。
- **理由**: オーナーの決定（決まっていること 8 の ③「計画の段では止めない」）。不可逆操作は実行の段で人の承認を通るので、計画の段で止めると、同じ操作に 2 回人の関門が立ち、任せるモードの計画が L に限らず止まる。指示文は大きさで分かれていないので、L だけに効かせると、S/M のほうが厳しい規則になり、決定の訳と逆になる。
- **代替案**: ① L の計画だけ、取り消せない操作を理由に上げない（S1 の S/M の振る舞いを変えないが、指示文に大きさの分岐が要り、S/M のほうが厳しくなる）。② いまのまま上げる（計画の段で止まり、決定と食い違う）。
- **影響範囲**: `internal/invoker/prompts/sv.md`（指示文の文字数の上限の定数があれば、その更新を含む。`internal/invoker/prompts.go`）。`make schema-real`。受入基準にはしない（決定 6 と同じく、SV の判断は LLM で決まらない）。

### 14. SV の計画の承認を、C-159 の仮決めの表に種類 `approve_plan` で書く（S1b）

- **採用案**: C-159 の仮決めの対象の手の表 `provisionalKindByHand` に `approve_plan`（仮決めの種類 `approve_plan`）を足し、`approvePlan` が対処の記録（`executed`）を書いた直後に、同じトランザクションの中で `recordProvisionalDecisions` を呼ぶ。大きさ S・M・L のどれでも書く。1 行の中身は機能要件 7 の「仮決めの記録」のとおり。新しい表・列・マイグレーションは足さない。起票した課題の ID と件数は、`recordProvisionalDecisions` に足す引数（起票の結果）で渡す。唯一の書き込み口は保ち、その引数を使うのは種類 `approve_plan` の行だけにする。対処の記録のキーと型は変えない（決定 7）。
- **理由**: オーナーの決定（決まっていること 8 の ④）が L の分を求め、C-159 の文書の決定 10（オーナーの決定）が S/M の分を C-158 の受け持ちとしていた。C-159 の唯一の書き込み口と、対処の記録と同じトランザクションで書く決まり（対処だけが残って仮決めが抜けることが無い）をそのまま使える。仮決めの表に書けば、オーナーは戻ったときに、ほかの仮決めと同じ口（`flywheel provisional list --all`。S5 の後は、記録だけのものとして既定の一覧には出ない）で読める。
- **代替案**: ① L の承認だけを仮決めの表に書く（決定の文面に最も狭く合わせられるが、S/M の承認は C-159 の決定 10 に反して一覧に出ないまま残る）。② 仮決めの表に書かず、承認の記録の回答した者 `supervisor` で見分ける（S1 のまま。C-159 の一覧と認める口に出ず、確かめの口が分かれる）。起票の結果の渡し方の代替案: ③ 対処の記録に起票の結果の欄を足す（決定 7 のキーと型を変える）。④ `approve_plan` の行だけ、`recordProvisionalDecisions` を通さずに書く（書き込み口が 2 つになる）。
- **影響範囲**: `internal/core/provisional.go`（対象の手の表・種類の値・決めたことの文・`recordProvisionalDecisions` の引数）・`recordProvisionalDecisions` を呼ぶほかの 3 か所（`applySupervisorHand`・`recordSupervisorAnswer`・`recordSpecSupervision`。起票の結果を渡さないだけで、行の中身は変えない）・`internal/core/supervisor_plan_approval.go`（呼び出し）・`docs/features/supervisor-provisional-decisions.md`（種類の表）。C-159 の S2（「直す」の動き）が、種類 `approve_plan` の直し方を決める必要がある。
- **決めた元**: これまでの問いと答え 1-5

### 15. 残りは、承認と同じトランザクションで、ストアの課題として起票する（S1b）

- **採用案**: 「仕様より狭い」は、計画の記録の①受け持たない受入基準（`deferred_criteria`）が 1 件以上ある、か、②取り込み元の範囲 `source_issue_scope` が `partial`、で判定する。仕様の文書のスライスの表は数えない。②に当たるのに①が 1 件も無い計画は、残りを識別できないので「起票できない」として、SV の判断点を呼ばずに人へ上げる（対処の記録は残さない）。①の識別を同じ記録の `acceptance_criteria` で引けない計画も、起票できない。起票するのは①の基準だけで、SV の `approve_plan` を書く同じトランザクションの中で、ストアの課題として起票する。基準の文は計画の記録の `acceptance_criteria` から識別で引く。起票が誤りで終われば、承認ごと巻き戻し、判断できなかった記録（`failed`）を残して人へ上げる。残りの起票と起票できるかの判定は、L の計画だけに求め、S/M の計画の承認は S1 のまま変えない。起票した課題の形と優先度は決定 16、受け持たない受入基準の保存は決定 17。
- **理由**: オーナーの決定（決まっていること 8 の ①「起票できないときは人へ上げる」）と、これまでの問いと答え 1-1・1-3。①は識別があり、基準の文を一覧から引けるので、core が機械的に起票できる。②で①が無い計画を SV に通すと、取り込み元の Issue の残りが識別されないまま承認され、黙って落ちうる。③のスライスの表を読む新しい読み取りは足さない。S/M に求めないのは、オーナーの決定が L を任せる条件として書かれているため。承認と起票を 1 つのトランザクションにすれば、承認だけが残って残りが落ちること・起票だけが残って承認されないことが無い。基準の文を判断点の出力から作らず一覧から引くのは、受け持ちの検査（`checkPlanCoverage`）と同じく、core が読んだ仕様の文書を正にするため。GitHub の Issue にしないのは、外への送信に当たり、どのモードでも人へ上げる線（決まっていること 5）と食い違うため。
- **代替案**: 判定の代替案: ① ①だけで判定する（起票できない場合がほぼ無いが、②の文だけの残りが黙って落ちうる）。② ①②に加えて、仕様の文書のスライスの表の、実装対象より後のスライスも残りに数え、行ごとに起票する（「残りの区切り」に最も近いが、core がスライスの表を読む新しい読み取りが要り、同じ課題で実装対象を付け替えて続ける運用と重なる）。③ S/M にも同じく起票を求める（S/M の後回しの基準も課題として残るが、S1 の振る舞いを変える）。書き込みの代替案: ④ 承認の後、別の書き込みで起票する（承認の書き込みを変えずに済むが、起票に失敗したときに承認だけが残り、残りが落ちる）。⑤ SV の出力に残りの一覧の欄を足し、SV に起票の中身を書かせる（文だけの残りも起票できるが、出力の型が広がり、SV の書いた文が仕様の文書と食い違いうる）。⑥ 残りを取り込み元の GitHub の Issue の子として起票する（外への送信。人の承認が要る）。
- **影響範囲**: `internal/core/supervisor_plan_approval.go`（候補の判定〔`loadUnjudgedPlanApprovalTarget` が呼ぶ 1 か所〕・`approvePlan` の書き込みの中）・課題の作成と前提の付け方（決定 16）・作業ログ（課題の作成・前提の追加）・`internal/core/overview.go`（判定の共有のまま）。最後のタスクの本文に書くだけの残りの扱い（`internal/invoker/prompts/j2.md`）は変えないので、`partial` で受け持たない基準の無い L の計画は人へ上がる。
- **追記（partial-source-issue-scope S3）**: 取り込み元の対応がある課題では、②（`partial`）の計画は承認へ進まない。計画を登録せず、オーナーに「分けますか」と聞く保留（理由 `plan_split`。止まり方を渡さないので SV に渡らない）になる。オーナーが「分ける」と答えれば、対話の欄の AI が残りの課題を作り、計画を作り直した `whole` の計画だけが承認へ進む。取り込み元の対応がある課題の `whole` の計画は、受け持たない受入基準があっても、SV の承認のときに課題を起票しない（残りの課題はすでに作ってあり、起票すると同じ中身の課題が二重にできる）。判断点の入力の区画「受け持たない受入基準と取り込み元の範囲」にも、起票しないことを書く。取り込み元の対応が無い課題と、S3 より前から承認待ちだった `partial` の計画は、いまのまま起票する。
- **決めた元**: これまでの問いと答え 1-1・これまでの問いと答え 1-3

### 16. 起票した残りは、基準ごとに、元の課題と同じ優先度の新しい課題にする（S1b）

- **採用案**: 受け持たない受入基準 1 件につき、新しい課題を 1 件作る。題名は基準の文、本文は基準の文・識別・計画の理由・元の課題と計画の版・仕様の文書の場所。出どころ `followup`・`followup_of` は元の課題・状態は未分類で作り、優先度は承認のときの元の課題と同じ値にし、元の課題を前提の課題として付ける。既存の「<元の課題>のフォローアップ」の課題（`appendFollowupItems`。優先度 P4）には足さない。作業ログには、課題の `create` と前提の `dep_add` を残す（`createFollowupChallenge` と同じ残し方）。前提の課題の扱いは、いまの作りのまま使う。
- **理由**: オーナーの決定（これまでの問いと答え 1-2・オーナーの添え書き 1）。任せるモードは、オーナーが不在の間も止めずに進める体験が手本で、オーナーは L の計画が仕様の最初の区切りだけだったとき「残りの区切りを別の課題として起票し、そのまま進める」を選んでいる（問い187）。P4 のフォローアップに積むと、オーナーが優先度を上げるまで残りが進まない。元の課題を前提に付ければ、残りの委譲は元の課題が済むまで待つ（分類・計画・SV の承認は元の課題を待たずに進みうる。前提が待たせるのは委譲の起動だけ）。出どころ `followup` と `followup_of` で、元の課題から起票された課題だと見分けられる（新しい出どころ・列を足さない）。
- **代替案**: ① 既存の「<元の課題>のフォローアップ」の課題（P4・未分類）へ箇条書きで足す（既存の仕組みのままだが、オーナーが見るまで残りは進まない）。② 残りをまとめて 1 件の新しい課題にする（課題の数は増えないが、残りの基準ごとに大きさ・計画が分けられない）。
- **影響範囲**: 課題の作成（`insertChallengeRow`・優先度の書き込み・`writeDependencyEdges`。`internal/core/followup_challenge.go` の `createFollowupChallenge` にならう新しい関数）・作業ログ。オーナーの見ていない間に、仕様の残りが計画・承認されうる（L の計画なら、それも SV が承認しうる。承認は仮決めの一覧に出る）。
- **決めた元**: これまでの問いと答え 1-2・オーナーの添え書き 1
- **追記（partial-source-issue-scope S3）**: 決定 15 の追記のとおり、取り込み元の対応がある課題の `whole` の計画では、この起票自体を行わない。起票する課題の形・優先度は、起票する場合のままである。

### 17. 受け持たない受入基準を計画の記録に保存し、保存が無い古い版の L の計画は人へ上げる（S1b）

- **採用案**: core が計画の記録（`task_plan.spec`）に `acceptance_criteria` を書き足すとき、根に `deferred_criteria`（識別・理由。0 件は空の配列）を並べて書く。判断点の出力の同じ名前の欄は、検査した値で置き換え、根のキーを 1 つにする。`acceptance_criteria` があり、根に `deferred_criteria` の欄が無い版（保存の仕組みより前に作られた版）の L の計画は、「起票できない」として、SV の判断点を呼ばずに人へ上げる。判断点が欄を書いていた古い版は、作ったときに同じ一覧で検査を通った値なので、保存がある版として読む。古い版を書き直す移行はしない。
- **理由**: オーナーの決定（これまでの問いと答え 1-4）。起票・SV への入力・起票できるかの前もった判定は、どれも受け持たない受入基準を読む。いまは、判断点の出力の欄が省略・null でも「空」と同じに扱われるので、欄の無い記録からは「受け持たない基準が無い」のか「書いていない」のかを見分けられない。core が必ず書けば、新しい版では欄の有無で見分けられる。古い版を人へ上げれば、残りが読めないまま SV に通ることが無い。
- **代替案**: ① 新しい表・列に保存する（記録の形がはっきりするが、マイグレーションが要り、計画の記録と別に読むことになる）。② 古い版も、計画の本文の節「受入基準の受け持ち」の文から読み直す（古い版も SV に渡せるが、文の形に依る読み取りになる）。
- **影響範囲**: `internal/core/judgment_j2.go`（`validateJ2OutputReason` の書き足し）・`internal/core/plan_criteria.go`（書き足しの関数）・`internal/core/supervisor_plan_approval.go`（候補の判定）。計画の記録を読むほかの所（`loadPlanAcceptanceCriteria` など）は、根の `deferred_criteria` を読まないので変わらない見込み。
- **決めた元**: これまでの問いと答え 1-4
