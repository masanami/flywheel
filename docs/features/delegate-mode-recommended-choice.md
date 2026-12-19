# 任せるモード: 計画の範囲の中の推奨の案の選択を SV が仮決めで行う（C-158 の区切り S3）

> 課題: tom-C-162（masanami/flywheel#2032）。C-158（任せるモードで SV が S/M の計画を承認する）の仕様 `docs/features/delegate-mode-plan-approval.md` のスライス S3「計画の範囲の中の推奨の案の選択」を、この文書で書き足す。関連: #2023（会社で使える状態の線引き）・#585・#1862・#1877。会社への展開は、この課題が入るまで待つ（オーナー 2026-12-14）。
> この文書は新しい文書で、置き換える元は無い。前提の C-157（モードの欄 `autonomy`）・C-158 の S1（任せるモードの計画の承認）・C-159 の S1（仮決めの表と `flywheel provisional list`・`confirm`）は、2026-12-15 に対象のリポジトリで main に入っていることを確かめた（`internal/core/agent_declaration.go` の `AutonomyMode`・`Mode()`・`UsesSupervisor()`、`internal/core/supervisor_plan_approval.go`、`internal/core/internal/store/migrations/0072_provisional_decision.sql`・`internal/core/provisional.go`、`docs/features/autonomy-mode.md`・`delegate-mode-plan-approval.md`・`supervisor-provisional-decisions.md`）。この文書のモードと仮決めの名前は、その実物に合わせてある（下の「前提（入っていることを確かめたもの）」）。
> 受け持つ振る舞いのうち、人あてのゲートを SV が受けない決まりは `docs/architecture.md` の D27・§21.5（「SV が答えない待ち」）、`docs/features/review-continue.md`、フローの定義の欄の決まり（`docs/features/flow-customization.md`・`internal/flow/README.md`）、C-158 の仕様の §4 にも書かれている。この文書の決定が入ったら、それらを合わせて直す（下の「文書の更新」）。

## 概要

任せるモードで、委譲先のフローが「設計・要件・作業範囲について人の判断が必要」として止まった待ち（ゲート `design-deviation`・`implement-deviation`）を、スーパーバイザー（SV）がオーナーより先に受ける。SV は、逸脱の報告と承認済みの計画を読み、計画の範囲（範囲・完了条件・予算）を変えない案があれば、その案を指示として添えて続きを進め（仮決め）、範囲や完了条件が変わる案しか無いとき・迷うときは、調べた内容と推奨を付けてオーナーへ上げる。任せるモード以外（標準・控えめのモード）では、いまどおり SV を呼ばずにオーナーの保留になる。

あわせて、SV がいまも先に受けている待ち（子の問い・下書きの問い・`review-continue`）のうち、いま SV が上げているものを、任せるモードで推奨の案で答える（S2）。子の問い・下書きの問いは、問いを出した側の推奨と同じ答えに限り、根拠の場所が無くても答えてよくし、推奨による仮決めの印を記録する。`review-continue` は、報告の推奨だけを根拠にしない決まりを残す（これまでの問いと答え 1-1）。要求の文書の全部を満たすのは S2 まで。S1 だけを先に出す。

## 背景と目的

- 要求の文書（masanami/flywheel#2032）: 任せるモードで、SV が人へ上げようとする問い（子の問い・下書きの問い・`review-continue`）と、計画の範囲を変えない `design-deviation`・`implement-deviation` の待ちを、推奨の案で答えて仮決めにする。範囲や完了条件が変わる案は、人へ上げる。
- 目的: 任せるモードにしたワークスペースで、実装の途中の逸脱の待ちや、推奨の付いた問いで課題が止まらず、計画の範囲の中で進むこと。人の一覧に出すのは、SV が答えられない・答えてはいけないものだけにする（オーナーの 2026-12-14 の方向。#1862 の追記）。オーナーは戻ったときに、SV の仮決めを確かめれば足りること（確かめの口は C-159 の `flywheel provisional list`・`confirm`）。

### 決まっていること（要求の文書の決定。仕様の決定として扱う）

1. `design-deviation`・`implement-deviation` も、計画の範囲を変えない逸脱に限り、任せるモードの SV が受ける（2026-12-14 の C-158 の下書きの問い Q9 への回答。オーナーの 12-14 の整理 #1862 に沿った仮決め）。
2. 範囲や完了条件が変わる案は、人へ上げる。
3. 仮決めは C-159 の記録（仮決めの表）に残し、後でオーナーが確かめる。
4. 前提: C-158・C-159 の S1 が main に入っていること（2026-12-15 に入っていることを確かめた）。

### これまでの答えで決まったこと

5. 任せるモードで、子の問い（委譲の報告の問いの `recommendation`）・下書きの問い（`recommended`）は、問いを出した側の推奨と同じ答えに限り、core の根拠の件数の検査を外して SV が答えてよい。その答えには「推奨による仮決め」の印を記録し、C-159 の確かめに載せる。下書きの問いの必ず上げる種類（要件の選択・区切りの決定・重要な設計の選択）も、課題の文面の範囲を変えない限り答えてよい。`review-continue` は、報告の推奨だけを根拠にしない決まりを残す（これまでの問いと答え 1-1・オーナーの添え書き 1）。
6. 範囲・完了条件・予算を変える問い・好みを問う問い・取り消せない操作に関わる問いは、どの場合も人へ上げる（オーナーの添え書き 1）。
7. モードの設定は、C-157 の決定に合わせ、欄 `autonomy`・値 `cautious`・`standard`・`delegated` とする。任せるモードの値は `delegated`。C-157 もこの課題の前提に加える（これまでの問いと答え 1-2）。
8. SV の答えの対処の記録の結果は、core の検査を通った時点では途中の値 `pending` で書き、関門を解く口が関門を解いた後で `executed` にする。仮決めは `executed` になったときだけ記録する（C-159 の決まりのまま）。口が断ったら `rejected` にする。口が関門を解く条件は「結果が `pending`」（これまでの問いと答え 2-1）。
9. 関門を解く口は、対処の記録の「回答した者」を照らさない。対処の記録の表の行であること自体を、SV の判断の印とみなす（これまでの問いと答え 2-2）。
10. 前提の課題の名前に依る受入基準の行（C-159 の仮決めの表・モードと宣言の `supervisor` の組）は受入基準に残し、前提が main に入った後、実物の名前に書き直す（これまでの問いと答え 2-3）。前提は入っていたので、この文書では実物の名前に書き直してある。
11. S2 の「推奨と同じ答え」は、子の問いでは、前後の空白を除いた文字列の完全一致で照らす（これまでの問いと答え 2-4）。下書きの問いでは、推奨の番号と答えの番号の一致で照らす。
12. S2 の受入基準は、S2 の着手のときに、機能要件の 7 の主張から `## 受入基準` へ足す。いまの受入基準の節は、実装対象の S1 の分だけ（これまでの問いと答え 2-5）。
13. 「計画の範囲を変えない逸脱だけ SV が答え、範囲・完了条件・予算を変える案などしか無いときは上げる」の線は、SV の指示文 `sv.md` が逸脱の待ちの節を持ち、範囲・完了条件・予算を変える案・好みを問う案・取り消せない操作・`abort` は上げると書くことを、指示文の構造の検査として受入基準にする（これまでの問いと答え 2-6・オーナーの添え書き 2。実行時に使う指示文の試験は、リポジトリの試験の方針で許されている）。

## いまの作り（2026-12-15 に、対象のリポジトリのコードで確かめた）

- **モードの設定**（C-157。`internal/core/agent_declaration.go`）: 宣言 `agent.json` の欄 `autonomy`（`cautious`・`standard`・`delegated`）。効いているモードは `Mode()`（`autonomy` があればそれ。無ければ `supervisor` が偽なら `cautious`・真なら `standard`。どちらも無ければ `standard`。両方あれば `autonomy` が優先）。SV を使うかは `UsesSupervisor()`（`cautious` だけ偽）。子の問いを SV へ回すかの `canRouteToSupervisor` は、判断の呼び出しがあり `UsesSupervisor()` が真のとき真（`internal/core/contract_delegate_after.go`）。任せるモードの計画の承認（C-158 の S1）は、`Mode()` が `AutonomyDelegated` かを見る（`internal/core/supervisor_plan_approval.go`）。
- **人あてのゲートの写し方**: フローの定義の `type: input`・`decider: human` のゲートは、契約の `requested_action` に `kind: approve`・`decider: human`・`resolvable_by: terminal`・`options`（ゲートの `inputs`）で出る（`internal/flow/contract.go` の `gateAction`）。契約の `requested_action` は、ゲートの名前を欄としては持たない（`text` の中の `[gate <名前>, unit <単位>; …]` の文としてだけ出る）。
- **core の振り分け**（`internal/core/contract_delegate_after.go` の `contractWaitDestination`）: `kind: answer` で `resolvable_by` が `terminal` でない待ちは、SV が先に受ける（`answerSupervisorWait`。止まり方 `child_question`・選べる手 `answer`・`escalate`）。`kind: approve` の待ちは、`decider` に依らずオーナーの保留へ写し、form: flow の委譲先では、保留の問いに `flywheel flow approve … --input <…> [--note <添え書き>] <run>` の解き方の案内を付ける（`contract_owner_gate.go` の `ownerGateQuestion`）。`contractWaitDestination` と、それを呼ぶ `waitsForSupervisor`（`afterContractRead`・`pollOne`・保留の作成が呼ぶ）は、宣言を引数に持たない。
- **人あてのゲートを解く口**: オーナーが保留に回答すると、次の周で core が契約のコマンド `flow approve --owner-hold <保留>` を呼ぶ（`contract_command.go`・`contract_owner_gate.go` の `resolveOwnerGate`）。このコマンドは入力と添え書きを引数で受けず、ストアの回答から読む（`LoadOwnerGateAnswer`）。回答の経路が `cli`・`ui`・`chat` でない・回答した者が `supervisor`・計画の作り直しの印 `replan` のとき、関門を解かずに断る。保留を立てた時刻より後に開いた関門も解かない（`internal/flow/approve.go` の `ApproveByOwnerAnswer`）。実行の記録には、経路 `owner-hold` で解いたと残る（`internal/flow/runstate/event.go` の `ChannelOwnerHold`）。
- **逸脱のゲート**: `design-deviation` は `impl.yaml`・`impl-codex.yaml`・`impl-heavy.yaml`・`impl-heavy-codex.yaml`・`impl-minimal.yaml` に、`implement-deviation` は `impl.yaml`・`impl-codex.yaml` にある（`internal/flow/assets/files/workflows/`）。どちらも `type: input`・`decider: human`・`inputs: [follow-decision, abort]`。`follow-decision` は添え書き（`$gate.note`）を指示として修正のステップ（`fix`・`implement-fix`）へ渡し、添え書きが必須（`internal/flow/engine/gate.go` の `NoteRequired`。`--owner-hold` で添え書きの無い回答には、core が固定の文を補う）。`abort` は実行を失敗（`aborted_by_human`）で終える。
- **逸脱の報告**: 実装の指示文は、上流の要件（完了条件・クリティカル設計決定）自体を変える判断が要ると分かったときに `outcome: deviation` を返させ、報告 `deviation_report` を見出し「対象の課題」「見つかった問題」「承認した計画との違い」「選べる操作ごとの結果」の順に書かせる。「選べる操作ごとの結果」には、`follow-decision` の下に取りうる案と推奨を書く（例: `internal/flow/assets/files/workflows/prompts/impl-heavy-codex-implement.md`）。報告は、契約の `requested_action.text` に引用として載る（`gateAction`）。
- **`run_record_basis`**: 定義の欄 `run_record_basis: true` は、答える者が人に限らない `type: input` のゲートにだけ書け、`decider: human` には書けない（`internal/flow/workflow/validate.go`）。書いたゲートの待ちでは、SV は、その待ちを出した実行の記録（`.flywheel/flow/runs/<外部の run の ID>/`）を根拠に示せる。場所は `contractWaitRunRecordDir` が作り、`run_record_basis` が真の待ちにだけ作る。
- **SV の答えの検査**（`internal/core/supervisor_output.go` の `checkChildAnswers`）: 答えの件数が問いの数と合う・全部に答える・選択肢がある問いの答えは選択肢の見出しのどれか・問いごとに根拠として数えられる場所が 1 件以上（`runRecordBasisCounts` で、実行の記録の場所の下も数える）。SV の出力には `note`（添える文）がある（`supervisor_judgment.go` の `SVOutput`）が、いまの契約の待ちへの答えは、選んだ選択肢だけを resume で返す（`answerSupervisorWait`）。
- **答えの記録**（`internal/core/supervisor_hand_answer.go` の `recordSupervisorAnswer`）: 子の問いへの答えは、対処の記録を結果 `executed` で書き、同じトランザクションで仮決めを書く（`recordProvisionalDecisions`）。その後で、呼び出し元が resume で委譲先へ答えを返す。
- **対処の記録の結果**（`internal/core/supervisor_kinds.go`）: 閉集合は `executed`・`failed`・`rejected` の 3 値（`supervisorActionResultValues`）。ストアの列 `supervisor_action.result` は CHECK 制約を持たず、値の検査は core が持つ（`migrations/0035_supervisor.sql`）。結果が `rejected` のときだけ断りの理由（`state_changed`・`owner_answered`）を持つ（`supervisor_action.go`）。いま、書いた対処の記録の結果を後から書き換える口は無い。
- **仮決めの記録**（C-159。`internal/core/provisional.go`・表 `provisional_decision`）: `recordProvisionalDecisions` が唯一の書き込み口で、結果が `executed` でない記録・手が無い記録・手が対象の表に無い記録では何も書かない。手 `answer` の記録では、答えた問い 1 つにつき 1 件、種類 `answer`・問い（`questions` の要素の問いの文）・決めたこと（その答え）・根拠（その答えの根拠）で書く。未確認の仮決めは `flywheel provisional list --json` に出る（各要素は `supervisor_action_id` を持つ）。
- **問いを出した側の推奨**: 委譲の報告の問いは、欄 `recommendation`（文字列か null）を持つ（`internal/core/delegate_report.go`）。下書きの問いは、欄 `recommended`（推奨する選択肢の位置。1 から数える）を持つ（`internal/core/spec_draft_record.go`）。契約の `requested_action` は、推奨の欄を持たない。
- **答えによる再開の上限**: 1 つの課題で、SV が答えて再開できるのは 3 回まで。数えるのは結果 `executed` の対処の記録（`SupervisorHandledCountQuery` の `ExecutedOnly`）。達したら、答えさせる判断点は呼ばず、問いの先頭に固定の 1 行を付けた保留にする（`supervisor_limit.go`）。答える者を限らない関門の待ちだけは、選べる手を「上げる」だけにして説明を書かせる呼び出しを 1 回する（`docs/features/readable-waiting-question.md` の要件 7。計画からの逸脱の待ちと委譲の報告に入った問いは S2 まで、判断点を呼ばない）。
- **SV を呼べなかったとき**: 子の問いの道（`routeChildQuestions`）は、サイクルの費用の上限・枠超過・利用上限（rate limit）で判断点を呼べなかったとき、理由を問いの先頭に付けた保留（スーパーバイザー待ちの印なし）にする。判断点の失敗・不正な出力では、結果 `failed` の対処の記録を残して上げる。
- **SV の指示文**（`internal/invoker/prompts/sv.md`）は、節「委譲先の問いに答えるとき」で、根拠を示せるときだけ答え、範囲・達成条件・予算を変える問い・好みを問う問い・取り消せない操作に関わる問いは必ず上げる、と定める。節「下書きの問いに答えるとき」では、要件の選択・区切りの決定・重要な設計の選択・好みを問う問い・取り消せない操作に関わる問いを必ず上げる。節「レビュー対応の続ける待ちに答えるとき」では `respond` だけを答えてよく、`abort` は選ばず、報告の推奨の文だけを根拠にしない。指示文には試験がある: 禁止語の照合（`internal/cli/prompts_sv_test.go`・`prompts_sv_review_continue_test.go`。節の見出しの在りかも照らす）、本文の sha256 と大きさの上限（`internal/invoker/prompts_spec_draft_route_test.go`。上限 11266 バイト）。

## 用語

- **モード**: ワークスペースごとの、自走の度合いの設定。欄 `autonomy`、値 `cautious`（控えめ）・`standard`（標準）・`delegated`（任せる）。効いているモードは `Mode()` で読む（C-157）。この文書の「任せるモード」は `Mode()` が `delegated` のこと。
- **仮決め**: 任せるモードで、オーナーの代わりに SV が行った決定。表 `provisional_decision` に記録し、オーナーが後で確かめる（C-159）。
- **推奨による仮決め**: S2 で、問いを出した側の推奨と同じ答えを、根拠の場所を示さずに SV が返した仮決め。ほかの仮決めと見分けられる印を付けて記録する。
- **計画の範囲の中**: 承認済みの計画の範囲・完了条件・予算と、課題の文面（Issue の本文・仕様の文書）のクリティカル設計決定を変えない、ということ（C-158 の仕様の用語と同じ線）。
- **任せられるゲート**: フローの定義で、新しい欄 `delegate_inputs` を持つ人あてのゲート。任せるモードで SV が先に受け、欄に挙げた入力だけを選べる。
- **途中の結果 `pending`**: 対処の記録の結果の新しい値。SV の答えが core の検査を通り、関門を解く口を呼ぶ前から、口が関門を解くか断るまでの間の値（決まっていること 8）。保留の `supervisor_state` の `pending`・仮決めの状態 `pending` とは別の列の値。

## 前提（入っていることを確かめたもの）

2026-12-15 に、対象のリポジトリで次が main に入っていることを確かめた。この文書の受入基準は、その実物の名前で書いている。

- **モードの設定**（C-157。`docs/features/autonomy-mode.md`）: 欄 `autonomy`・値 `cautious`・`standard`・`delegated`、`Mode()`・`UsesSupervisor()`。切り替えは `flywheel settings set --autonomy <値>` と設定の画面。
- **C-158 の S1**（`docs/features/delegate-mode-plan-approval.md`）: 任せるモードの計画の承認（止まり方 `plan_approval`・手 `approve_plan`）、対処の記録の列 `plan_version`・`recommendation`。この文書の S1 は、それらを使わない（逸脱の待ちの対処の記録の `plan_version` は null、`recommendation` は SV が上げたときの推奨）。
- **C-159 の S1**（`docs/features/supervisor-provisional-decisions.md`）: 表 `provisional_decision`、書き込み口 `recordProvisionalDecisions`、`flywheel provisional list`（`--json`・`--all`）・`flywheel provisional confirm`、`flywheel status --json` の `provisional_pending`。

## 機能要件

### 1. 任せられるゲートの印: フローの定義の欄 `delegate_inputs`（S1）

- ゲートの定義に、新しい欄 `delegate_inputs`（文字列の配列）を足す。任せるモードで、SV がそのゲートの待ちに答えてよい入力を挙げる。欄が無い・空のゲートは、いまのまま。
- 定義の検査（`internal/flow/workflow/validate.go`。`run_record_basis` の検査と同じ所。定義を読むすべての口が通る）で、次を誤りにする。
  - `type: input`・`decider: human` でないゲートに書いた（`decider: any`・`parent` のゲートは、いまでも SV が先に受けるので要らない。`observe` のゲートは答える者が居ない）。
  - ゲートの `inputs` に無い入力を挙げた。
  - 遷移が実行を失敗で終える入力（`on` の行き先が `fail`）を挙げた（SV に実行を止めさせない）。
- 同梱の定義では、`design-deviation`（5 つの定義）と `implement-deviation`（2 つの定義）に `delegate_inputs: [follow-decision]` を書く。`review-human`・`human-merge` など、ほかの人あてのゲートには書かない。
- 契約の `requested_action` に、`delegate_inputs` を持つゲートの待ちでだけ、`delegate_inputs`（配列）を出す（`run_record_basis` と同じく、無いゲートでは欄ごと出さない）。`kind`・`decider`・`resolvable_by`・`options` はいまのまま（`approve`・`human`・`terminal`）。

### 2. 振り分け: 任せるモードのときだけ、任せられるゲートの待ちを SV へ先に渡す（S1）

- 次をすべて満たす契約の待ちは、オーナーの保留を作る前に SV の判断点へ渡す（いまの子の問いの道 `answerSupervisorWait`・`routeChildQuestions` を使う。止まり方は `child_question`、選べる手は `answer`・`escalate`）。
  - 委譲先の形が form: flow で、待ちが `kind: approve`・`resolvable_by: terminal`・`delegate_inputs` が 1 件以上。
  - 宣言の効いているモード（`Mode()`）が `delegated`。`delegated` は `UsesSupervisor()` が真なので、`autonomy: delegated` と `supervisor: false` が両方書いてある宣言でも、モードは `delegated` として扱う（C-157 の決まり: `autonomy` が優先）。
  - 判断点の呼び出しがある（いまの `canRouteToSupervisor` と同じ条件）。
  - そのタスクを進めてよい・答えによる再開の上限に達していない（いまの子の問いの道と同じ）。
- `contractWaitDestination`・`waitsForSupervisor` は宣言を持たないので、モードに依る振り分けは、宣言を持つ呼び出し側（`afterContractRead` からオーナーの保留へ写す手前）で判定する。モードに依らない写し先の判定（`kind: approve` はオーナーの保留）は変えない。
- 上のどれかを満たさない待ちは、いまのまま、SV を呼ばずにオーナーの保留（`flow approve --owner-hold` の案内つき）にする。モードが `standard`・`cautious` のとき（`autonomy` が無く `supervisor` が偽の宣言を含む）・`delegate_inputs` を持たない人あてのゲート（`review-human` など）は、ここに当たる。
- 答えによる再開の上限（1 課題に 3 回）は、子の問い・`review-continue` への答えと合わせて数える。数えるのは、いまどおり結果 `executed` の記録（結果 `pending` のまま残った記録・`rejected` になった記録は数えない）。達したときは、いまの子の問いと同じく、判断点を呼ばずに、問いの先頭に固定の 1 行を付けたオーナーの保留にする。

### 3. SV の判断（S1）

- SV は、逸脱の報告（`requested_action.text` の引用）・承認済みの計画・課題の文面（Issue の本文・仕様の文書）・その待ちを出した実行の記録を読み取りで調べ、手 `answer`（任せられた入力を選び、指示を添える）か `escalate`（調べた内容と推奨を付けて上げる）を返す。
- **SV が `answer` を選んでよいのは**（判断点の指示文に書く）: 報告の「選べる操作ごとの結果」の案のうち、承認済みの計画の範囲・完了条件・予算と、課題の文面のクリティカル設計決定を変えずに進められる案があり、その案を根拠の場所で示せるとき。添える文（`note`）には、選んだ案と、委譲先がそのまま従える具体的な指示と、範囲を変えない訳を書く。
- **SV が上げなければならないのは**（判断点の指示文に書く）: どの案も範囲・完了条件・予算・クリティカル設計決定のどれかを変える。案が好みを問う。取り消せない操作（本番に届く切り替え・削除・外への送信）に関わる。止めるべきと考える（`abort` は選ばない）。報告が無い・読めない。根拠を示せない。迷う。実装の指示文は「上流の要件自体を変える判断が要るとき」に逸脱を返させるので、多くの逸脱は上げる側に当たる。SV は、報告の推奨の文だけを根拠にしない。
- **指示文の節**: `internal/invoker/prompts/sv.md` に、節「## 逸脱の待ちに答えるとき」を足し、上の 2 つ（答えてよいとき・上げなければならないとき）を書く。範囲・完了条件・予算を変える案・好みを問う案・取り消せない操作・`abort` は上げる、をこの節に書くことは、指示文の構造の検査で確かめる（決まっていること 13）。SV の判断そのもの（ある報告で答えるか上げるか）は LLM で結果が決まらないので、受入基準にしない（クリティカル設計決定の 4）。足した本文は、いまの禁止語の照合を通す。sv.md の sha256 を固定した試験の値と、大きさの上限（11266 バイト）は、足した本文に合わせて書き換える（上限を超えるなら上限を見直す）。
- 逸脱の待ちには、S2 の「推奨と同じ答えなら根拠の検査を外す」決まりを当てない。逸脱の報告の推奨は文の中にあり、契約の待ちは推奨の欄を持たない（「いまの作り」）ので、core が「推奨と同じ答え」を機械で照らせない。
- **SV に渡す問いの組み立て**（いまの `answerSupervisorWait` の組み立てのまま）: 問いは 1 件。本文は `requested_action.text`（空なら契約の要約 `summary`）。選択肢は待ちの `options` の全部（`follow-decision`・`abort`。`abort` を選ばせないのは、SV の指示文と下の core の検査による）。答えの値は SV の出力の `answers[0].answer`（選んだ選択肢の見出し）、添える文は SV の出力の `note` から取る（答えの中には `note` の欄は無い）。
- **core の検査**（SV の出力に関わらず、関門を解く前に照らす）:
  - 手が `answer` のとき、答えは 1 件で、その値が待ちの `delegate_inputs` のどれか（`abort` など、挙げていない入力は不正な出力）。
  - 手が `answer` のとき、`note` が空でない（`follow-decision` は添え書きを指示として次のステップへ渡すので、指示の無い答えは不正な出力）。
  - 根拠として数えられる場所が 1 件以上（いまの `checkChildAnswers` の決まり）。この待ちでは、その待ちを出した実行の記録の場所の下の通常のファイルも根拠に数える（逸脱の報告は実行の記録にある）。場所は、いまの `contractWaitRunRecordDir`（内部で `runRecordLocation(外部の run の ID)` を呼ぶ）で作り、根拠に数えるかは `runRecordBasisCounts` で照らす。いまの `contractWaitRunRecordDir` は `run_record_basis` が真の待ちにだけ場所を作り、逸脱のゲートは `decider: human` で `run_record_basis` を書けない（定義の検査）ので、場所を作る条件を「`run_record_basis` が真、または `delegate_inputs` が 1 件以上」に広げる。場所（`.flywheel/flow/runs/<外部の run の ID>/`）はワークスペースの根の下で、`review-continue` の待ちが同じ場所を根拠にしている既存の道と同じ読み取りの範囲に入る。
  - 不正な出力は、いまの子の問いと同じく、結果 `failed` の対処の記録を残してオーナーへ上げる。

### 4. 関門を解く: 新しい口 `flow approve --supervisor-action`（S1）

- 対処の記録の結果に、途中の値 `pending` を足す（閉集合は `executed`・`failed`・`rejected`・`pending`。ストアの列は CHECK 制約を持たないので、移行は要らない）。`pending` の記録は断りの理由を持たない。
- SV が `answer` を返し、core の検査を通ったら、core は、まず対処の記録を手 `answer`・止まり方 `child_question`・結果 `pending` で書く（答えた問いは `questions` の 1 件。添え書きは `note`）。この時点では仮決めを書かない（`recordProvisionalDecisions` は結果が `executed` でない記録では何も書かない）。そのタスクを進めてよくなくなっていたら、いまの `recordSupervisorAnswer` と同じく、`rejected`・`state_changed` で書き、口を呼ばない。
- 続けて core は、契約のコマンド `flow approve --supervisor-action <対処の記録の ID> <run>` を呼んで関門を解く（いまの `--owner-hold` と同じく、入力と添え書きは引数で受けず、ストアの対処の記録から読む）。保留は作らない。
- `--supervisor-action` の口が関門を解くのは、次をすべて満たすときだけ。どれかが外れたら関門を解かず、状態を変えずに理由を契約の JSON の要約に入れて終わる（`--owner-hold` の断りと同じ形）。
  - 対処の記録が在り、手が `answer`・結果が `pending` で、その契約の run の待ちに結び付いている。対処の記録の表の行であること自体を SV の判断の印とみなし、「回答した者」は照らさない（対処の記録の型 `SupervisorAction` はその欄を持たない。決まっていること 9）。読み方は `LoadOwnerGateAnswer` と同じ形の新しい読み取り（例: `LoadSupervisorGateAnswer(ctx, 対処の記録の ID, 外部の run の ID)`）で、ストアの `supervisor_action` の行を `contract_run` の行へ結ぶ。結び付きは、その行の課題・タスクが、`external_run_id` が引数の run で `state = 'waiting'` かつ終わっていない（`ended_at IS NULL`）`contract_run` の課題・タスクと同じこと。答えは `questions` の 1 件目の答え、添え書きは `note`、記録を書いた時刻は `created_at` から読む。ゲートが開いた時刻は、実行の記録の出来事 `gate_opened`（`runstate.EvGateOpened`）の時刻（`engine.PickUnit` が返す unit の `Gate.OpenedAt`。`ApproveByOwnerAnswer` が使うものと同じ）。
  - 宣言の効いているモード（`Mode()`）がまだ `delegated`。
  - 待っているゲートが `delegate_inputs` を持ち、記録の答えがその中にある。
  - ゲートが開いたのは、対処の記録を書いた時刻より前（SV が見ていない関門を解かない）。
- 解いた関門は、実行の記録に、新しい経路 `supervisor` で残す。オーナーの経路（`tty`・`owner-hold`）と見分けられる。
- `--owner-hold` の口は変えない。回答した者が `supervisor` の保留の回答は、いまどおり断る。
- **口が関門を解いたとき**: core は、コマンドが返した契約の JSON の状態で解けたことを確かめてから、1 つのトランザクションで対処の記録の結果を `pending` から `executed` へ書き換え、同じトランザクションで `recordProvisionalDecisions` を呼んで仮決めを書く（決まっていること 8）。書き換えは、結果がまだ `pending` の行だけを対象にする（ほかの結果の行は書き換えない）。
- **口が関門を解かなかったとき**: core は、コマンドが返した契約の JSON の状態で扱いを分ける（`--owner-hold` の断りの後の `resolveOwnerGate` と同じく、解けたかは返った状態で見る。断りの理由は返った要約に入る）。対処の記録の結果は `pending` から `rejected`・理由 `state_changed` に書き換える。仮決めは書かない。
  - 返った状態がまだ人あてのゲートの待ち（`requested_action` が `kind: approve`・`resolvable_by: terminal`）のとき（モードが変わった・開き直した など）: その待ちを、いまの人あてのゲートと同じオーナーの保留（`--owner-hold` の案内つき）にする（黙って止めない）。要約の理由を問いの先頭に付ける。
  - 返った状態が待ちでない（関門が先に解かれて run が進んだ・終わった）とき: 保留は作らない（すでに解けた関門への保留は、オーナーが回答しても解けない）。
- **コマンド自体が失敗したとき**（契約のコマンドの実行の結果が成功でない）: 対処の記録の結果を `pending` から `failed` に書き換え、いまの resume の失敗と同じ扱い（`holdReclaimedContractStart` のオーナーの保留）にする。仮決めは書かない。
- 書き換える前に処理が止まり、結果 `pending` のまま残った記録は、仮決めにも答えによる再開の数えにも入らない。その関門の待ちは、次の周で新しい待ちとして読み直され、上の振り分けをもう一度通る。

### 5. 上げたとき・判断できなかったとき（S1）

- SV が `escalate` を返したら、いまの子の問いと同じく、調べた内容と推奨を付けたオーナーの保留にする（止まり方 `child_question`・印 `escalated`）。保留の問いには、いまの人あてのゲートと同じ解き方の案内（`flywheel flow approve … --input <follow-decision|abort> …`）を付け、選択肢は待ちの `options`（`follow-decision`・`abort`）にする。オーナーの回答は、いまどおり `--owner-hold` で関門を解く。
- 判断点を呼べなかった（サイクルの費用の上限・枠超過・利用上限）・判断点が失敗した・不正な出力だったときも、同じ案内つきのオーナーの保留にする（呼べなかった理由・失敗の理由は、いまの子の問いと同じく問いの先頭に付ける）。どれも、オーナーの回答は `--owner-hold` で関門を解く。
- 上げた待ち・判断できなかった待ちを、同じ関門の待ちのうちに SV へ渡し直さない（保留ができた後は、オーナーの回答を待つ）。

### 6. 仮決めの記録（S1）

- SV が任せられたゲートに答えて関門を解いたら（対処の記録の結果が `executed` になったら）、その答えを仮決めとして C-159 の表 `provisional_decision` に残す（決まっていること 3・8）。対処の記録は手 `answer`・止まり方 `child_question` なので、C-159 の書き込み口 `recordProvisionalDecisions` の決まり（手 `answer` の記録では、答えた問い 1 件につき 1 件、種類 `answer`）で、1 件記録される。
- 仮決めの区分・要約・理由・ほかの案（S5。C-159 の決定 14）: SV の出力の答えの要素に、任意の `review_class`・`summary`・`reason`・`alternatives`（文字列の並び）を書ける。この答えの仮決めは、品質検査の待ちでない人あての待ち（選択肢が `follow-decision`・`abort` など）なので、flywheel が固定する区分は当たらず、SV の申告に従う（`record_only` と書いたときだけ記録だけ。無い・読めない・知らない値は見てほしいもの）。人あてのゲートへの答えは、関門を解いた結果が決まってから仮決めを書くので、答えたときの申告は対処の記録の `questions` の要素（同じ 4 つのキー）に持たせて引き継ぐ。ほかの案は、選択肢のある問いでは選ばなかった選択肢の見出し（ここでは `abort` など）。確かめの場所は、完了確認と「任せた判断」の一覧（見てほしいものだけ）で、記録だけのものは `flywheel provisional list --all` で読む。
- 仮決めの中身は C-159 の決まりのまま: 「問い」は逸脱の報告の文（対処の記録の `questions` の問いの文）、「決めたこと」は選んだ入力（`follow-decision`）、「根拠」はその答えの根拠。SV が添えた指示（`note`）は、仮決めの `supervisor_action_id` が指す対処の記録の `note` で読める（`flywheel show --json` の `supervisor_actions`）。C-159 の書き込み口は変えない。
- 結果が `rejected`・`failed` になった答え、`pending` のまま残った答えからは、仮決めは記録されない。

### 7. いま SV が上げている子の問い・下書きの問いを、推奨と同じ答えに限り答える（S2）

要求の文書は、任せるモードで、SV が人へ上げようとする問い（子の問い・下書きの問い・`review-continue`）を推奨の案で答えて仮決めにするとしている。どこまで答えるかは、これまでの問いと答え 1-1・オーナーの添え書き 1 で次のとおり決まった（下の「クリティカル設計決定」の 5）。

- **子の問い**（委譲の報告の問い）: 任せるモードで、SV の答えが、その問いの `recommendation`（問いを出した側の推奨）と同じなら、core は、その問いについて根拠の場所の件数（1 件以上）を検査しない。「同じ」は、答えと `recommendation` のそれぞれの前後の空白を除いた文字列の完全一致で照らす（クリティカル設計決定の 9）。推奨と違う答え・推奨が null や空の問いは、いまどおり根拠の場所が 1 件以上要る。
- **下書きの問い**: 任せるモードで、SV の答えの選択肢の番号が、その問いの `recommended` と同じなら、core は、その問いについて根拠の場所の件数を検査しない。推奨と違う答えは、いまどおり根拠の場所が 1 件以上要る。
- **下書きの問いの必ず上げる種類**: 任せるモードの SV の指示文では、要件の選択・区切りの決定・重要な設計の選択を、課題の文面（Issue の本文・要求の文書）の範囲を変えない限り、推奨と同じ答えで答えてよいとする。範囲を変えるものは上げる。
- **どの場合も人へ上げる問い**（任せるモードでも変えない。SV の指示文で守らせる）: 範囲・完了条件・予算を変える問い・好みを問う問い・取り消せない操作に関わる問い（決まっていること 6）。委譲の報告の問いのうち、種類が `product_policy`・`scope`・`safety_tradeoff`、または宣言の「人に聞く種類」に当たるものは、いまどおり SV を呼ばずに上げる。
- **`review-continue`**: 変えない。報告の推奨の文だけを根拠にしない決まり（`sv.md`）と、根拠の場所 1 件以上の検査を残す。
- **契約の待ちの `kind: answer` の問い**（委譲先のフローの `decider: any`・`parent` のゲート）: 契約の `requested_action` は推奨の欄を持たないので、推奨と同じ答えの決まりは当たらず、いまのまま。
- **推奨による仮決めの印**: 根拠の検査を外して受けた答えは、C-159 の表 `provisional_decision` に、推奨による仮決めと分かる印を付けて記録し、オーナーの確かめ（C-159）に載せる。
  - 決定（オーナーの回答。選択肢 (b)）: 表 `provisional_decision` に真偽値の列 `by_recommendation` を足し（ストアの移行 1 つ。既存の行は偽）、`flywheel provisional list --json` の各要素にキー `by_recommendation` を 1 つ足す。種類 `kind` は `answer` のまま変えない。根拠の件数の検査を外して受けた答えの仮決めは真、それ以外は偽。
- **任せるモード以外**（`standard`・`cautious`）: いまのまま。根拠の場所 1 件以上の検査と、下書きの問いの必ず上げる種類を変えない。

S2 の受入基準は、S2 の着手のときに `## 受入基準` へ足した（決まっていること 12）。足した基準の元にした主張は次のとおり。

- 任せるモードで、子の問いへの SV の答えが `recommendation` と同じで根拠の場所が 0 件のとき、不正な出力にならず、委譲先へ答えが返り、推奨による仮決めの印つきの仮決めが 1 件記録される。
- 任せるモードで、子の問いへの SV の答えが、`recommendation` と前後の空白だけが違うとき、推奨と同じ答えとして扱われる。
- 任せるモードで、子の問いへの SV の答えが `recommendation` と違い（前後の空白を除いても一致しない。大文字・小文字や中の空白の違いを含む）、根拠の場所が 0 件のとき、いまどおり不正な出力になる。
- 任せるモードで、下書きの問いへの SV の答えの番号が `recommended` と同じで根拠の場所が 0 件のとき、不正な出力にならず、推奨による仮決めの印つきの仮決めが記録される。
- 任せるモードで、下書きの問いへの SV の答えの番号が `recommended` と違い、根拠の場所が 0 件のとき、いまどおり不正な出力になる。
- 標準のモードで、子の問い・下書きの問いへの SV の答えが推奨と同じでも、根拠の場所が 0 件なら、いまどおり不正な出力になる。
- 任せるモードでも、`review-continue` の待ちへの SV の答えは、根拠の場所が 0 件なら不正な出力になる。
- 任せるモードでも、種類が `scope` の委譲の報告の問いは、SV を呼ばずにオーナーの保留になる。

### 8. どのモードでも人へ上がるもの（S1 で守る線）

- `delegate_inputs` を持たない人あてのゲート（`review-human`・`human-merge` など）の待ち。
- 逸脱の待ちで、実行を止める入力（`abort`）を選ぶこと。SV は選べない（定義の検査と core の検査の両方で止める）。
- 範囲・完了条件・予算・クリティカル設計決定を変える案しか無い逸脱（SV の指示文で上げさせる。指示文にその節があることは構造の検査で確かめる）。
- 既定ブランチ（main）へのマージの承認・取り消せない操作の承認・課題の上限を増やす承認・設定の変更（この文書は変えない）。

### 文書の更新

この文書の決定が入る PR で、次の記述を合わせて直す（CLAUDE.md のテスト方針により、文書の文言を検査するテストは置かない）。

- `docs/architecture.md` §21.5 の「SV が答えない待ち」: 任せるモードで、`delegate_inputs` を持つ人あてのゲートは SV が先に受けること、`flow approve --supervisor-action` の口を足し、`--owner-hold` の断りは変えないこと、対処の記録の結果に途中の値 `pending` を足すことを書く（S1）。任せるモードで、推奨と同じ答えに限り根拠の検査を外すことを書く（S2）。
- `docs/features/flow-customization.md`・`internal/flow/README.md`: ゲートの欄 `delegate_inputs` と、その検査の決まりを足す。契約の `requested_action.delegate_inputs` を足す（S1）。
- `docs/features/review-continue.md`: 「人あてのゲートは SV を呼ばない」の記述に、任せるモードの例外を足す（S1）。
- `docs/features/delegate-mode-plan-approval.md`（C-158 の仕様）の §4（S3）: この文書を指し、「どう変えるかは S3 の着手のときに書き足す」の記述を、この文書の決定に置き換える。
- `docs/features/supervisor-provisional-decisions.md`（C-159 の仕様）: 任せるモードの逸脱の待ちへの答えが、種類 `answer` の仮決めとして入ることを、「前提が入った後に確かめる点」の記述に足す（S1）。

## 受入基準

（実装対象: S1 の範囲だけ。モードと仮決めの名前は、2026-12-15 に main に入っていることを確かめた C-157・C-159 の実物で書いている。）

逸脱の待ちの構造試験では、仕様上の「完了条件」に対応する指示文の表記「達成条件」を照合する。

- [ ] フローの定義で、`type: input`・`decider: human` のゲートに、そのゲートの `inputs` に在り、遷移が `fail` でない入力を挙げた `delegate_inputs` を書くと、定義の検査を通る。
- [ ] `decider: any` のゲートに `delegate_inputs` を書いた定義は、定義の検査で誤りになる。
- [ ] `type: observe` のゲートに `delegate_inputs` を書いた定義は、定義の検査で誤りになる。
- [ ] ゲートの `inputs` に無い入力を `delegate_inputs` に挙げた定義は、定義の検査で誤りになる。
- [ ] 遷移の行き先が `fail` の入力（例: `abort`）を `delegate_inputs` に挙げた定義は、定義の検査で誤りになる。
- [ ] 同梱の定義の `design-deviation`・`implement-deviation` のゲートは、すべて `delegate_inputs: [follow-decision]` を持つ。
- [ ] 同梱の定義の `review-human` のゲートは、`delegate_inputs` を持たない。
- [ ] `design-deviation` で待っている run の契約の JSON の `requested_action` は、`delegate_inputs` に `["follow-decision"]` を持つ。
- [ ] `design-deviation` で待っている run の契約の JSON の `requested_action` は、`kind` が `approve`・`resolvable_by` が `terminal` のまま。
- [ ] `review-human` で待っている run の契約の JSON の `requested_action` は、`delegate_inputs` の欄を持たない。
- [ ] モードが `delegated` のとき、form: flow の委譲先が `design-deviation` で待つと、オーナーの保留を作る前に SV の判断点が呼ばれる。
- [ ] モードが `delegated` のとき、form: flow の委譲先が `implement-deviation` で待つと、オーナーの保留を作る前に SV の判断点が呼ばれる。
- [ ] モードが `standard` のとき、`design-deviation` の待ちに SV の判断点は呼ばれない。
- [ ] モードが `standard` のとき、`design-deviation` の待ちに、いまと同じオーナーの保留（`flywheel flow approve` の案内つき）ができる。
- [ ] モードが `cautious` のとき、`design-deviation` の待ちに SV の判断点は呼ばれない。
- [ ] モードが `cautious` のとき、`design-deviation` の待ちに、いまと同じオーナーの保留（`flywheel flow approve` の案内つき）ができる。
- [ ] `agent.json` に `autonomy` が無く `supervisor` が偽（モード `cautious`）のとき、`design-deviation` の待ちに SV の判断点は呼ばれない。
- [ ] `agent.json` に `autonomy` が無く `supervisor` が偽（モード `cautious`）のとき、`design-deviation` の待ちにオーナーの保留ができる。
- [ ] `agent.json` に `autonomy: delegated` と `supervisor: false` が両方書いてあるとき、`design-deviation` の待ちに SV の判断点が呼ばれる（`autonomy` が優先してモードは `delegated`）。
- [ ] モードが `delegated` のとき、`review-human` の待ちに SV の判断点は呼ばれない。
- [ ] モードが `delegated` のとき、`review-human` の待ちにオーナーの保留ができる。
- [ ] モードが `delegated` で、その課題の SV の答えによる再開がすでに 3 回あるとき、`design-deviation` の待ちに SV の判断点は呼ばれない。
- [ ] モードが `delegated` で、その課題の SV の答えによる再開がすでに 3 回あるとき、`design-deviation` の待ちに、問いの先頭に再開の上限の 1 行を付けたオーナーの保留ができる。
- [ ] SV が `design-deviation` の待ちに、答え `follow-decision` と空でない `note` を返すと、core が `flow approve --supervisor-action` を呼ぶ。
- [ ] SV が `design-deviation` の待ちに、答え `follow-decision` と空でない `note` を返すと、関門が解けて、run は修正のステップ（`fix`）へ進む。
- [ ] その修正のステップへ渡る添え書き（`$gate.note`）は、SV が返した `note` の文になる。
- [ ] SV が `implement-deviation` の待ちに `follow-decision` と空でない `note` を返すと、run は実装の続きのステップ（`implement-fix`）へ進む。
- [ ] SV が答えて関門を解いたとき、保留は作られない。
- [ ] SV が答えて関門を解いたとき、課題は `flywheel status --json` の `needs_human` に入らない。
- [ ] SV が答えて関門を解いたとき、run の実行の記録の、その関門を解いた出来事の経路（`channel`）は `supervisor` になる。
- [ ] SV が答えて関門を解いたとき、`flywheel show --json` の `supervisor_actions` に、止まり方 `child_question`・手 `answer`・結果 `executed` で、`questions` の答えが `follow-decision`、`note` が SV の添えた文の要素が 1 件残る。
- [ ] 対処の記録の結果の閉集合（`SupervisorActionResultValues()`）は、`executed`・`failed`・`rejected`・`pending` である。
- [ ] SV の答えが core の検査を通り、`flow approve --supervisor-action` を呼ぶ時点で、その対処の記録の結果は `pending` で、その記録からの仮決めは表 `provisional_decision` に無い。
- [ ] SV が `design-deviation` の待ちに答え `abort` を返すと、不正な出力として扱われ、関門は解かれない。
- [ ] SV が `design-deviation` の待ちに答え `abort` を返すと、結果 `failed` の対処の記録が残る。
- [ ] SV が `design-deviation` の待ちに答え `abort` を返すと、オーナーの保留ができる。
- [ ] SV が `design-deviation` の待ちに答え `follow-decision` と空の `note` を返すと、不正な出力として扱われ、関門は解かれない。
- [ ] SV が `design-deviation` の待ちに答え `follow-decision` と空の `note` を返すと、オーナーの保留ができる。
- [ ] SV の答えに、根拠として数えられる場所が 1 件も無いとき、不正な出力として扱われ、関門は解かれない。
- [ ] SV の答えに、根拠として数えられる場所が 1 件も無いとき、オーナーの保留ができる。
- [ ] SV の判断点が失敗した `design-deviation` の待ちは、関門を解かない。
- [ ] SV の判断点が失敗した `design-deviation` の待ちは、オーナーの保留になる。
- [ ] SV の判断点が失敗した `design-deviation` の待ちの保留の問いの先頭に、失敗の理由が付く。
- [ ] 手 `answer` の答えが 0 件または 2 件以上のとき、不正な出力として扱われ、関門は解かれない。
- [ ] SV の答えの根拠が、その待ちを出した実行の記録の場所（`.flywheel/flow/runs/<外部の run の ID>/`）の下の通常のファイルだけのとき、根拠として数えられる。
- [ ] SV の答えの根拠が、その待ちを出した実行の記録の場所（`.flywheel/flow/runs/<外部の run の ID>/`）の下の通常のファイルだけのとき、関門が解かれる。
- [ ] SV が `escalate` を返すと、関門は解かれない。
- [ ] SV が `escalate` を返すと、止まり方 `child_question`・印 `escalated` のオーナーの保留ができる。
- [ ] SV が `escalate` を返してできた保留の問いに、`flywheel flow approve` の解き方の案内が入る。
- [ ] SV が `escalate` を返してできた保留が残っている間、同じ関門の待ちに SV の判断点は呼ばれない。
- [ ] SV が `escalate` を返してできた保留の選択肢は、`follow-decision`・`abort` の 2 つである。
- [ ] SV が `escalate` を返してできた保留にオーナーが `follow-decision` と添え書きで回答すると、次の周で `flow approve --owner-hold` が関門を解く。
- [ ] SV が `escalate` を返してできた保留にオーナーが `follow-decision` と添え書きで回答すると、その添え書きが修正のステップへ渡る。
- [ ] サイクルの費用の上限で SV の判断点を起動できなかった `design-deviation` の待ちは、関門を解かず、オーナーの保留になる。
- [ ] サイクルの費用の上限で SV の判断点を起動できなかった `design-deviation` の待ちの保留の問いの先頭に、その理由が付く。
- [ ] サイクルの費用の上限で SV の判断点を起動できなかった `design-deviation` の待ちの課題は、`needs_human` に入る。
- [ ] 利用上限（rate limit）に当たって SV の判断点が判断できなかった `design-deviation` の待ちは、関門を解かず、オーナーの保留になる。
- [ ] 利用上限（rate limit）に当たって SV の判断点が判断できなかった `design-deviation` の待ちの課題は、`needs_human` に入る。
- [ ] SV の判断の後、関門を解く前にモードが `delegated` でなくなったら（`flywheel settings set --autonomy standard`）、`flow approve --supervisor-action` は関門を解かない。
- [ ] SV の判断の後、関門を解く前にモードが `delegated` でなくなったら、対処の記録の結果は `rejected`・理由 `state_changed` になる。
- [ ] SV の判断の後、関門を解く前にモードが `delegated` でなくなったら、オーナーの保留ができる。
- [ ] SV の判断の後、関門を解く前に、その関門が別の口で先に解かれて run が進んでいたら、`flow approve --supervisor-action` は関門を解かず、保留は作られない。
- [ ] SV の判断の後、関門を解く前に、その関門が別の口で先に解かれて run が進んでいたら、対処の記録の結果は `rejected`・理由 `state_changed` になる。
- [ ] 契約のコマンド `flow approve --supervisor-action` の実行が失敗すると、対処の記録の結果は `failed` になる。
- [ ] 契約のコマンド `flow approve --supervisor-action` の実行が失敗すると、オーナーの保留ができる。
- [ ] 子の問いへの SV の答えで再開が 2 回済んでいる課題で、`design-deviation` の待ちに SV が答えて関門を解くと、次の待ちでは判断点を呼ばない。
- [ ] 子の問いへの SV の答えで再開が 2 回済んでいる課題で、`design-deviation` の待ちに SV が答えて関門を解くと、次の待ちでは再開の上限の 1 行を付けたオーナーの保留ができる。
- [ ] 結果が `pending` のまま残った対処の記録は、答えによる再開の上限の数えに入らない。
- [ ] `flow approve --supervisor-action` は、記録の答えが待っているゲートの `delegate_inputs` に無いとき、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、その契約の run の待ちに結び付かない対処の記録を指すと、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、関門が先に解かれていたとき、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、手が `answer` でない対処の記録を指すと、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、結果が `pending` でない（`executed`・`failed`・`rejected`）対処の記録を指すと、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、在らない対処の記録の ID を指すと、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、待っているゲートが `delegate_inputs` を持たない（例: `review-human`）とき、関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --supervisor-action` は、対処の記録を書いた時刻より後に開いた関門を解かずに終わり、run の状態は変わらない。
- [ ] `flow approve --owner-hold` は、いまどおり、回答した者が `supervisor` の保留の回答では関門を解かない。
- [ ] SV が任せられたゲートに答えて関門を解くと、表 `provisional_decision` に、その対処の記録を指す（`supervisor_action_id`）種類 `answer`・状態 `pending` の仮決めが 1 件記録される。
- [ ] SV が任せられたゲートに答えて関門を解くと、その仮決めは `flywheel provisional list --all --json` に、`kind` が `answer`・`decision` が `follow-decision` で出る（SV が `record_only` と申告しなければ見てほしいものなので、既定の `flywheel provisional list --json` にも出る）。
- [ ] `flow approve --supervisor-action` が関門を解かず、対処の記録の結果が `rejected` になった答えからは、仮決めは記録されない。
- [ ] 契約のコマンドが失敗して対処の記録の結果が `failed` になった答えからは、仮決めは記録されない。
- [ ] SV の指示文 `sv.md` は、節「## 逸脱の待ちに答えるとき」を持つ。
- [ ] `sv.md` の節「## 逸脱の待ちに答えるとき」は、範囲・完了条件・予算を変える案は上げると書いている（試験は、節の本文に「範囲」「完了条件」「予算」「上げる」の語があることで照らす）。
- [ ] `sv.md` の節「## 逸脱の待ちに答えるとき」は、好みを問う案は上げると書いている（試験は、節の本文に「好み」「上げる」の語があることで照らす）。
- [ ] `sv.md` の節「## 逸脱の待ちに答えるとき」は、取り消せない操作に関わる案は上げると書いている（試験は、節の本文に「取り消せない操作」「上げる」の語があることで照らす）。
- [ ] `sv.md` の節「## 逸脱の待ちに答えるとき」は、`abort` を選ばず上げると書いている（試験は、節の本文に「`abort`」「上げる」の語があることで照らす）。
- [ ] 節「## 逸脱の待ちに答えるとき」を足した `sv.md` は、禁止語の照合を通る。
- [ ] 任せるモードで、子の問いへの SV の答えが、その問いの `recommendation` と同じで根拠の場所が 0 件のとき、不正な出力にならず、委譲先へ答えが返り、`by_recommendation` が真の仮決めが 1 件記録される。
- [ ] 任せるモードで、子の問いへの SV の答えが、`recommendation` と前後の空白だけが違うとき、推奨と同じ答えとして扱われる。
- [ ] 任せるモードで、子の問いへの SV の答えが `recommendation` と違い（大文字・小文字や中の空白の違いを含む）、根拠の場所が 0 件のとき、いまどおり不正な出力になる。
- [ ] 任せるモードで、`recommendation` が null か空の子の問いへの SV の答えは、根拠の場所が 0 件なら、いまどおり不正な出力になる。
- [ ] 任せるモードで、下書きの問いへの SV の答えの番号が `recommended` と同じで根拠の場所が 0 件のとき、不正な出力にならず、`by_recommendation` が真の仮決めが記録される。
- [ ] 任せるモードで、下書きの問いへの SV の答えの番号が `recommended` と違い、根拠の場所が 0 件のとき、いまどおり不正な出力になる。
- [ ] 標準のモードで、子の問い・下書きの問いへの SV の答えが推奨と同じでも、根拠の場所が 0 件なら、いまどおり不正な出力になる。
- [ ] 任せるモードでも、`review-continue` の待ちへの SV の答えは、根拠の場所が 0 件なら不正な出力になる。
- [ ] 任せるモードでも、種類が `scope` の委譲の報告の問いは、SV を呼ばずにオーナーの保留になる。
- [ ] `flywheel provisional list --json` の各要素（`--all` を含む）は、真偽値のキー `by_recommendation` を持つ。
- [ ] 根拠の件数の検査を外して受けた答え（任せるモードで推奨と同じ答え）の仮決めは `by_recommendation` が真で、それ以外の仮決め（推奨と違う答え・標準のモードの答え・逸脱の待ちへの答え・`proceed`・`split_followup`・`replan`）は偽である。
- [ ] ストアの移行の前にあった仮決めは、移行の後に `by_recommendation` が偽になる。
- [ ] `sv.md` の節「## 委譲先の問いに答えるとき」「## 下書きの問いに答えるとき」は、任せるモードで推奨と同じ答えで答えてよいことと、範囲・達成条件・予算を変える問い・好みを問う問い・取り消せない操作に関わる問いはどのモードでも上げることを書いている（試験は、節の本文の語で照らす）。
- [ ] 節を直した `sv.md` は、禁止語の照合を通る。

## 前提が入った後に確かめる点

前提の C-157・C-158 の S1・C-159 の S1 は、2026-12-15 に main に入っていることを確かめた。下書きの前の版は、前提が入る前の想定の名前で書いていた。実物と照らした結果は次のとおりで、直した所は上の節と受入基準に反映してある。

- モードの欄 `autonomy`・値 `cautious`・`standard`・`delegated` は、想定どおり（`internal/core/agent_declaration.go`）。
- 「モードが `delegated` で宣言の `supervisor` が偽のとき、SV を呼ばない」と書いていた行は、実物では `autonomy` が優先し、`supervisor` が偽でも `autonomy` が `delegated` ならモードは `delegated` で SV を使うので、そのままでは成り立たない。C-158 の仕様と同じく、「`autonomy` が無く `supervisor` が偽（モード `cautious`）なら呼ばない」の行と、「`autonomy: delegated` と `supervisor: false` が両方あれば呼ぶ」の行に直した（これまでの問いと答え 2-3）。
- C-159 の仮決めの表 `provisional_decision`・種類 `answer`・`flywheel provisional list` は、想定どおり。仮決めの「決めたこと」は、C-159 の書き込み口の決まり（手 `answer` の記録では答えの文）に合わせて `follow-decision` にし、SV が添えた指示は `supervisor_action_id` から対処の記録で読む形に直した（機能要件の 6）。
- 「SV が答えて関門を解いたとき、課題は `needs_human` に入らない」の行は、C-159 が未確認の仮決めをあなた待ちに数えないこと（`flywheel status --json` の `provisional_pending` に別に数える）を確かめたので、そのまま残した。
- 「関門を解く前にモードが `delegated` でなくなったら」の行は、C-157 の切り替えの口 `flywheel settings set --autonomy <値>` で確かめる。

## スライス（出荷の単位）

実装対象: S1

この課題（tom-C-162）の完了は S2 の出荷。S1 の出荷だけでは完了にしない。

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 任せるモードで、逸脱のゲート（`design-deviation`・`implement-deviation`）の待ちを SV が先に受け、計画の範囲の中の案なら指示を添えて関門を解く: 定義の欄 `delegate_inputs` と検査・同梱の定義 5 つ・契約の `requested_action.delegate_inputs`、core の振り分け（モード・印）、SV の答えの検査（任せられた入力だけ・`note` 必須・実行の記録を根拠に数える）、対処の記録の結果 `pending` と、関門を解いた後の `executed`・断ったときの `rejected`・失敗したときの `failed` への書き換え、関門を解く口 `flow approve --supervisor-action`（実行の記録の経路 `supervisor`）、上げた・判断できなかった・断ったときのオーナーの保留、`executed` になった答えを C-159 の仮決めの表へ記録すること（機能要件 6）、SV の指示文の節「逸脱の待ちに答えるとき」とその構造の検査 | 22〜32（`internal/flow/workflow` の欄と検査・`internal/flow/assets` の定義と `SHA256SUMS`・`internal/flow/contract.go`・`internal/flow/approve.go`・`runstate`・`internal/cli/flow.go`・`internal/core` の振り分けと答えの検査と結果の値（`supervisor_kinds.go`）と結果の書き換え（`supervisor_action.go`）と関門を解く口と実行の記録の場所を作る条件（`contractWaitRunRecordDir`）・`internal/view/supervisor.go` と生成した型・`internal/invoker/prompts/sv.md` と sha256・大きさの上限の試験（`internal/invoker/prompts_spec_draft_route_test.go`）・指示文の構造の試験（`internal/cli/prompts_sv_*_test.go`）・文書・試験） | C-157 と C-158・C-159 の S1 が main に入っている（2026-12-15 に確かめた）。上の受入基準をすべて満たし、`make gate-pr` が通る。定義の同梱物と SV の指示文を変えるので `make schema-real` を回す |
| S2 | 任せるモードで、子の問い・下書きの問いへの SV の答えが、問いを出した側の推奨（`recommendation`・`recommended`）と同じなら根拠の件数の検査を外し、推奨による仮決めの印を付けて記録する。子の問いの「同じ」は前後の空白を除いた文字列の完全一致。下書きの問いの必ず上げる種類（要件の選択・区切りの決定・重要な設計の選択）を、課題の文面の範囲を変えない限り答えてよくする（指示文）。`review-continue` は変えない（機能要件の 7） | 10〜15（`internal/core/supervisor_output.go` の答えの検査・子の問いと下書きの問いの SV の道・仮決めの印の記録（`internal/core/provisional.go` と、印の置き場によっては表 `provisional_decision` の移行・`internal/view` の一覧の型）・`internal/invoker/prompts/sv.md`・`docs/architecture.md` §21.5・試験） | S1 の出荷。推奨による仮決めの印の置き場を決め、機能要件の 7 の主張を元に、S2 の受入基準を書き足してある。`make gate-pr` が通り、SV の指示文を変えるので `make schema-real` を回す |

## やらないこと

- モードの欄・切り替えの口・画面を作ること。理由: C-157 が作った（main に入っている）。
- 仮決めの表・一覧・確かめの口を作ること。理由: C-159 が作った（決まっていること 3）。この課題は、SV の答えを対処の記録に残し、`executed` になったときに C-159 の書き込み口で表へ入れるところまで（S2 の推奨による仮決めの印も、C-159 の表へ載せる側だけを作る）。
- C-159 の仮決めの書き込み口 `recordProvisionalDecisions` の、手 `answer` の「決めたこと」の作り方を変えること（添え書きを足すなど）。理由: 書き込み口は C-159 の唯一の口で、子の問い・下書きの問いの答えと同じ決まりで記録すれば足りる。SV が添えた指示は `supervisor_action_id` から読める。
- `review-human` を SV に任せること。理由: 要求の文書の決定は `design-deviation`・`implement-deviation` の、計画の範囲を変えない逸脱に限っている（決まっていること 1）。`review-human` はレビュー対応での人の判断（設計の変更・重大な指摘）で、範囲の判定と切り離せない。
- 逸脱の待ちで、SV に `abort`（実行を止める）を選ばせること。理由: 実行を止めるのは取り消しの効きにくい判断で、止めるべきならオーナーへ上げる（`review-continue` で `abort` を選ばない決まりと同じ線）。
- 「計画の範囲の中か」を core の機械的な検査で判定すること。理由: 逸脱の報告と計画の範囲の照合は文の読み取りで、機械の検査では偽陽性・偽陰性が出やすい。C-158 の仕様の「SV が上げなければならない場合は指示文だけで守らせる」と同じ線で、core の検査は、モード・ゲートの印・選んだ入力・添え書き・根拠の件数・時刻・記録の結果だけを見る。指示文にその線が書いてあることは、指示文の構造の検査で確かめる（決まっていること 13）。
- `flow approve --owner-hold` の断り（回答した者が `supervisor` の回答を断る）を緩めること。理由: SV の答えは別の口（`--supervisor-action`）で解き、オーナーの回答の口の不変条件を弱めない（下の「クリティカル設計決定」の 2）。
- フローの定義の `decider` を変えること。理由: `decider: any` にすると、標準のモードでも SV が先に受けるようになり、モードで振る舞いを分けられない（下の「クリティカル設計決定」の 1）。
- 任せるモード以外（`standard`・`cautious`）の振る舞いを変えること。理由: 要求の文書は任せるモードだけを対象にし、標準は、いまの振る舞いのまま（C-158 の仕様の決定）。
- `review-continue` の答えの決まりを、推奨と同じ答えで緩めること。理由: 報告の推奨だけを根拠にしない決まりを残す（これまでの問いと答え 1-1）。
- 逸脱の待ちに、推奨と同じ答えなら根拠の検査を外す決まりを当てること。理由: 契約の待ちは推奨の欄を持たず、core が推奨と同じ答えかを機械で照らせない（機能要件の 3）。
- 子の問い・`review-continue` への答え（resume で返す道）の対処の記録を、結果 `pending` で書くこと。理由: `pending` は、関門を解く口が対処の記録をストアから読むために要る値で（決まっていること 8）、resume で答えを返す道は、いまどおり `executed` で書いてから返す。
- S1 の範囲では、子の問い・下書きの問い・`review-continue` の扱いを変えない。理由: S1 を、逸脱の待ちだけの最小の縦切りにするため。子の問い・下書きの問いは同じ課題の S2 で扱う（機能要件の 7）。

## クリティカル設計決定

### 1. 任せられるゲートを、フローの定義の欄 `delegate_inputs` で印し、core が任せるモードのときだけ SV へ先に渡す

- **採用案**: 人あてのゲートの定義に欄 `delegate_inputs`（SV が選んでよい入力の並び）を足し、契約の `requested_action.delegate_inputs` に出す。`decider: human`・契約の `kind: approve`・`resolvable_by: terminal` は変えない。core は、宣言の効いているモード（`Mode()`）が `delegated`・`delegate_inputs` が 1 件以上の待ちだけを、オーナーの保留を作る前に SV へ渡す。任せるモード以外では、印があっても、いまどおりオーナーの保留にする。
- **理由**: どのゲートを任せてよいかはフローの定義の側の知識で、core はゲートの名前を欄として受け取らない（`text` の文の中にしか無い）。印を定義に置けば、core はゲートの名前を文から読み取らずに済み、利用者が作った定義でも同じ決まりで任せられる。`decider` を変えないので、標準のモードと端末からの `flow approve` の振る舞いはそのまま残る。入力の並びにすれば、SV に選ばせない入力（`abort`）を定義の検査で外せる。
- **代替案**: ① 定義の `decider` を `any` に変える（core の振り分けを変えずに SV が受けられるが、標準のモードでも SV が先に受けるようになり、`decider: any` のゲートは `flow resume` で誰でも解けるようになる）。② 定義は変えず、core が `requested_action.text` の `[gate design-deviation, …]` の文からゲートの名前を読んで振り分ける（定義の変更が要らないが、文の形に依り、利用者の定義のゲートの名前とぶつかる）。③ 真偽値の印（`delegable: true`）にし、選べる入力は core が `abort` 以外と決める（欄は単純になるが、入力の名前の意味を core が知ることになる）。
- **影響範囲**: `internal/flow/workflow`（欄の解釈と検査）・`internal/flow/assets/files/workflows/` の同梱の定義 5 つと `SHA256SUMS`・`internal/flow/contract.go`（`gateAction`）・`internal/core/contract_delegate_after.go`（`afterContractRead` からオーナーの保留へ写す手前の判定。`contractWaitDestination`・`waitsForSupervisor` のモードに依らない判定は変えない）・契約の `requested_action` の型（core の `ContractRequestedAction`）・`docs/features/flow-customization.md`・`internal/flow/README.md`。

### 2. SV の答えで関門を解く口を、`--owner-hold` と分けて `flow approve --supervisor-action` にする

- **採用案**: 契約のコマンドに、SV の対処の記録の ID を受ける `flow approve --supervisor-action <ID> <run>` を足す。入力と添え書きは引数で受けず、ストアの対処の記録から読む。解くのは、記録が手 `answer`・結果 `pending`・その run の待ちに結び付く・モードがまだ `delegated`・ゲートが `delegate_inputs` を持ち答えがその中にある・ゲートが記録より前に開いた、をすべて満たすときだけ。「回答した者」は照らさず、対処の記録の表の行であること自体を SV の判断の印とみなす。実行の記録には経路 `supervisor` で残す。`--owner-hold` は変えず、回答した者が `supervisor` の回答をいまどおり断る。
- **理由**: `--owner-hold` の断りは「SV がオーナーになりすまして人あての関門を解かない」不変条件で、緩めると、標準のモードや印の無いゲートでも SV の回答で解ける道ができうる。口を分ければ、SV が解ける関門は `delegate_inputs` の印と任せるモードで絞られ、実行の記録でもオーナーの解決（`tty`・`owner-hold`）と SV の解決（`supervisor`）を見分けられる。保留を作らないので、任せるモードで「あなた待ち」に出ない（C-158 の決まっていること「SV が答える問いはあなた待ちに出さない」）。対処の記録の表はどの行も SV の判断の記録で、型 `SupervisorAction` は「回答した者」の欄を持たないので、照らす欄を新しく足さない。
- **代替案**: ① SV の答えで保留を作って SV が閉じ、`--owner-hold` の断りを「任せるモードで印のあるゲートなら回答した者 `supervisor` も受ける」に緩める（既存の口を使えるが、保留が一度立つので人の一覧と通知に一瞬出うる。断りの条件にモードと印の照合が入り、オーナーの口が複雑になる）。② 契約の `resume` で SV の答えを返す（いまの子の問いと同じ道だが、`decider: human` のゲートは `flow resume` では解けないので、エンジンの決まりを変えることになる）。③ 対処の記録に「回答した者」の欄を足して照らす（照らす条件は明示になるが、表のどの行も SV なので値が 1 つに決まり、検査の意味が無い）。
- **影響範囲**: `internal/cli/flow.go`（`runFlowApprove`）・`internal/flow/approve.go`（SV の答えで解く関数）・`internal/flow/runstate/event.go`（経路 `supervisor`）・`internal/core/contract_command.go`（契約のコマンドの引数）・`internal/core/contract_owner_gate.go` の並びに、対処の記録を読む関数・`docs/architecture.md` §21.5。本人確認の登録簿（`internal/core/verification.go`）は変えない（関門を解くのは flywheel の承認ではなく、委譲先のフローの中の操作）。
- **決めた元**: これまでの問いと答え 2-2

### 3. 逸脱の待ちは、子の問いの道（止まり方 `child_question`・手 `answer`・`escalate`）で SV に渡す

- **採用案**: 新しい止まり方は足さず、`review-continue` と同じく、委譲先の問いと同じ「SV が先に受ける待ち」の道（`answerSupervisorWait`・`routeChildQuestions`）で受ける。答えによる再開の上限（1 課題に 3 回）も同じに数える。違いは、答えの検査（任せられた入力だけ・`note` 必須）と、答えを返す口（resume ではなく `flow approve --supervisor-action`）と、対処の記録の結果を `pending` で書いてから口の結果で書き換えること（クリティカル設計決定の 8）だけ。
- **理由**: `review-continue` を SV が受けるときの決定（§21.5。止まり方 `child_question`・待ちの写し先の分岐は変えない）にそろい、対処の記録・保留・上限・判断できなかったときの扱いを新しく作らずに済む。C-159 の仮決めの表も、手 `answer` の対処から記録する決まりのまま受けられる。
- **代替案**: 止まり方 `deviation_gate` を新しく足す（記録で逸脱の待ちを見分けやすく、上限を別に数えられるが、止まり方の閉集合・選べる手の表・C-159 の記録の経路を広げる手間が増える）。
- **影響範囲**: `internal/core/contract_delegate_after.go`（`answerSupervisorWait`）・`supervisor_child_question.go`・`supervisor_output.go`（答えの検査）・`supervisor_hand_answer.go`（結果 `pending` で書く記録）・`contractWaitRunRecordDir`（実行の記録の場所を作る条件に `delegate_inputs` が 1 件以上を足す）・`internal/invoker/prompts/sv.md`（逸脱の待ちの節）。

### 4. 「計画の範囲の中か」の判定は SV の指示文で守らせ、指示文にその線があることを構造の検査で確かめる。core は機械的に確かめられることだけを見る

- **採用案**: どの逸脱が計画の範囲を変えないかの判定と、範囲・完了条件・予算・クリティカル設計決定を変える案しか無いときに上げることは、SV の判断点の指示文で守らせる。SV の判断そのもの（ある報告に答えるか上げるか）は受入基準にしない。そのかわり、`sv.md` が節「## 逸脱の待ちに答えるとき」を持ち、範囲・完了条件・予算を変える案・好みを問う案・取り消せない操作・`abort` は上げると書くことを、指示文の構造の検査として受入基準にする。core の検査は、モード・ゲートの印・選んだ入力が `delegate_inputs` の中か・`note` が空でないか・根拠の件数・ゲートが開いた時刻・対処の記録の結果だけを見る。
- **理由**: SV の判断は LLM で結果が決まらず、テストで確かめられない。一方で、指示文に節が無くても受入基準が全部通ってしまうと、要求の文書の中心の線（範囲や完了条件が変わる案は人へ上げる）が確かめられない。指示文の構造の検査なら、決まった結果で確かめられ、実行時に使う指示文の試験はリポジトリの試験の方針で許されている（既存の `prompts_sv_test.go` が節「できないこと」の語を照らしているのと同じ形）。実行を止める入力と、印の無いゲートは、core と定義の検査で機械的に止める。
- **代替案**: ① 指示文だけで守らせ、受入基準にしない（指示文に節を書かなくても受入基準が全部通る）。② 逸脱の報告の「承認した計画との違い」の節が空か「なし」のときだけ SV に答えさせる、と core が文で判定する（機械で絞れるが、報告の書き方に依り、節の書き方の揺れで偽陽性・偽陰性が出る）。
- **影響範囲**: `internal/invoker/prompts/sv.md`・指示文の試験（`internal/cli/prompts_sv_*_test.go` に節と語の照合を足す。`internal/invoker/prompts_spec_draft_route_test.go` の sha256 と大きさの上限を書き換える）。
- **決めた元**: これまでの問いと答え 2-6・オーナーの添え書き 2

### 5. 任せるモードで、子の問い・下書きの問いは、問いを出した側の推奨と同じ答えに限り、根拠の件数の検査を外して答えてよくする（S2）

- **採用案**: 任せるモード（`autonomy: delegated`）で、子の問いへの SV の答えがその問いの `recommendation` と同じとき、下書きの問いへの SV の答えの番号がその問いの `recommended` と同じときに限り、core の「問いごとに根拠の場所 1 件以上」の検査を、その問いについて外す。そう受けた答えには「推奨による仮決め」の印を記録し、C-159 の確かめに載せる。下書きの問いの必ず上げる種類（要件の選択・区切りの決定・重要な設計の選択）も、課題の文面の範囲を変えない限り答えてよいと SV の指示文に書く。範囲・完了条件・予算を変える問い・好みを問う問い・取り消せない操作に関わる問いは、どの場合も人へ上げる。`review-continue` は、報告の推奨だけを根拠にしない決まりと根拠の検査を残す。
- **理由**: オーナーの 2026-12-14 の方向（人の一覧に出すのは SV が答えられない・答えてはいけないものだけ。#1862 の追記）に合わせる。いま SV がこれらを上げる主な理由は、根拠の場所の検査と、下書きの問いの必ず上げる種類の決まりで、推奨と同じ答えに限れば、問いを出した側の判断を仮決めとして進め、後で確かめられる。外す条件が「推奨と同じ答え」なので、core が機械で照らせる。`review-continue` は、報告の推奨がレビュー対応の結果の自己申告で、それだけで続けると誤った続行を止められないので、残す。
- **代替案**: core の検査は変えず、任せるモードのときだけ指示文の「迷ったら上げる」を「計画の範囲の中なら推奨で答える」に変える。下書きの問いの必ず上げる種類は変えない（根拠の無い答えが入らず、仮決めの中身を後から確かめやすいが、増える答えは少なく、止まる所はあまり減らない）。
- **影響範囲**: `internal/core/supervisor_output.go`（`checkChildAnswers` と下書きの問いの答えの検査）・子の問いと下書きの問いの SV の道（`internal/core/supervisor_child_question.go`・下書きの問いの SV の道）・仮決めの印の記録（C-159 の表の側）・`internal/invoker/prompts/sv.md`（委譲先の問い・下書きの問いの節）・`docs/architecture.md` §21.5。
- **決めた元**: これまでの問いと答え 1-1・オーナーの添え書き 1

### 6. モードの設定の欄と値を、C-157 の計画の決定に合わせて `autonomy`・`cautious`・`standard`・`delegated` とする

- **採用案**: この文書の振り分け・関門を解く口の条件・受入基準は、宣言の欄 `autonomy` の値 `delegated` を任せるモードとして書く。`standard`・`cautious` では、この文書の振る舞いはどれも起きない（いまのまま）。C-157 をこの課題の前提に加え、Issue 本文にも写す。
- **理由**: モードの設定は C-157 が作り、C-157 は欄 `autonomy`・値 `cautious`・`standard`・`delegated` で実装中。別の名前で書くと、C-157 が入ったときに受入基準が全部食い違う。
- **代替案**: C-158 の仕様の想定（値 `delegate`・`standard`）のまま書き、C-157 が入った後に直す（C-157 の決定と既に食い違っており、直しが必ず要る）。
- **影響範囲**: この文書の機能要件の 2・4・7、受入基準のモードに触れる行、`internal/core` の振り分けと関門を解く口のモードの読み取り。C-157 は 2026-12-15 に main に入っており、実物の欄と値はこの採用案のとおり（効いているモードは `Mode()` で読む）。
- **決めた元**: これまでの問いと答え 1-2

### 7. 機密データ・外部連携・DB スキーマ

- 該当する決定は無い。SV は読み取りの道具だけを持つ（D5 の前提のまま）。外への送信・新しい外部連携は足さない。ストアの表・列は足さない（S1）。SV の答えは既存の対処の記録（`supervisor_action`）と仮決めの表（`provisional_decision`）に残す。対処の記録の結果の閉集合に値 `pending` を足すが、列 `result` は CHECK 制約を持たないので、移行は要らない（クリティカル設計決定の 8）。フローの実行の記録に、解決の経路の値 `supervisor` を 1 つ足す。S2 では表 `provisional_decision` に列 `by_recommendation` を足す（移行 1 つ。既存の行は偽。機能要件の 7）。

### 8. 対処の記録の結果を途中の値 `pending` で書き、関門を解いた後で `executed` にする

- **採用案**: 対処の記録の結果の閉集合に `pending` を足す。逸脱の待ちへの SV の答えが core の検査を通ったら、対処の記録を結果 `pending` で書き、関門を解く口 `flow approve --supervisor-action` を呼ぶ。口が解く条件は「結果が `pending`」。口が関門を解いたら、1 つのトランザクションで結果を `executed` に書き換え、同じトランザクションで C-159 の書き込み口 `recordProvisionalDecisions` を呼んで仮決めを書く。口が断ったら `rejected`・理由 `state_changed` に、コマンドが失敗したら `failed` に書き換え、仮決めは書かない。書き換えは、結果がまだ `pending` の行だけを対象にする。
- **理由**: 口は対処の記録を引数ではなくストアから読むので、関門を解く前に記録の行が要る。先に `executed` で書くと、C-159 の決まり（`executed` の `answer` の記録から仮決めを書く）で仮決めが記録され、後で口が断ったときに、進まなかった答えの仮決めが残る。途中の値で書けば、仮決めは関門が実際に解けた答えにだけ付く。C-159 の書き込み口の決まりは変えずに済む。
- **代替案**: ① 先に `executed` で書き、口が断ったら `rejected` に書き換えて仮決めの行も消す（書き換えが 2 つの表にまたがり、仮決めの行を消す口を C-159 の表に足すことになる）。② 口を呼んだ後に初めて対処の記録を書く（口が読む記録が無いので、入力と添え書きを引数で渡すことになり、`--owner-hold` と同じ「ストアから読む」形と、記録より前に開いた関門を解かない照合が崩れる）。
- **影響範囲**: `internal/core/supervisor_kinds.go`（結果の閉集合。`SupervisorActionResultValues` の試験）・`internal/core/supervisor_action.go`（結果の書き換えの口。いまは書き換える口が無い）・`supervisor_hand_answer.go`・`internal/view/supervisor.go` と生成した型（`result` の値）・`docs/architecture.md` §21.5。答えによる再開の上限の数え（`ExecutedOnly`）は変えず、`pending` のまま残った記録は数えない。
- **決めた元**: これまでの問いと答え 2-1

### 9. S2 の「推奨と同じ答え」は、前後の空白を除いた文字列の完全一致で照らす（S2）

- **採用案**: 子の問いでは、SV の答えと、その問いの `recommendation` のそれぞれから前後の空白を除き、文字列として完全に一致するときだけ「推奨と同じ答え」とする（大文字・小文字・中の空白・句読点の違いは別の答え）。下書きの問いでは、答えの選択肢の番号と `recommended` の一致で照らす。
- **理由**: 根拠の検査を外す答えの範囲を、機械で決まった結果で照らせる最小の幅に絞る。推奨と言い回しだけが違う答えまで外すと、どこまでを同じとみなすかが判定の揺れになり、根拠の無い答えが広く入る。
- **代替案**: ① 前後の空白も除かない完全一致（改行の付き方だけで外れ、推奨どおりの答えが根拠の検査に掛かる）。② 大文字・小文字や中の空白を正規化してから照らす（推奨どおりの答えを取りこぼしにくいが、同じとみなす幅が広がり、規則が増える）。③ 子の問いに選択肢があるときは選択肢の見出しの一致で照らす（選択肢の無い問いの規則が別に要る）。
- **影響範囲**: `internal/core/supervisor_output.go`（`checkChildAnswers` の S2 の分岐）。
- **決めた元**: これまでの問いと答え 2-4
