# M1: core の最小形（ストア・課題・状態機械・承認・作業ログ・CLI）

- 状態: **draft（完了承認待ち）**。データモデル（§データモデル）と前版の未決事項 16 件は 2026-09-21 に決定した（§決定事項の記録）。起草者の解釈 2 点（A1・A2）と、再批評で生じた問い PD7 も 2026-09-21 に決定した（A2 は Linux を含める変更）
- 設計の正本: [docs/architecture.md](../architecture.md)（§6 データモデル・§7 操作・§9 承認ゲート・§15 技術スタック・§17 段階計画）
- 経緯: [claude-flywheel#99](https://github.com/masanami/claude-flywheel/issues/99)
- 確度の表記: **【決定】** オーナーまたは親が決めた事項（日付と決めた人を併記）／**【仮定】** 起草者の推奨として置いたもの

## 概要

flywheel の core を、LLM を一切使わない最小の形で作る。SQLite のストアに課題を持ち、状態機械が遷移を検証し、承認は人間の直接操作だけが成立させ、すべての変更を作業ログに残す。入口は CLI だけで、**CLI だけで課題を起票し、承認し、状態を完了まで進められる**ことを完了の目安とする（設計書 §17）。

## 背景・目的

- 設計書 §1.1 の課題 1（Claude を要しない処理まで Claude が実行している）を解く土台である。M2〜M4 の取り込み adapter・invoker・UI は、いずれもここで作る core を通して状態を変える（設計書 §3 P2）。
- 状態機械と承認は、後から変えると手戻りが大きい。そのため M1 の着手前に次の 2 点が決まっている:
  - **完了確認と本番反映の承認は 1 回の操作で両方を承認し、作業ログには別々に残す**（D12【決定 2026-09-21】）
  - **承認は、経路（channel）と本人確認の方式を後から足せる作りにする**（D15 からの入力【決定 2026-09-21】。M4 でモバイルからの経路を足すときに作り直さない）
- 現行の bash / ruby スクリプトのテストが固定している振る舞い（冪等性・fail-closed・語彙の一致）は、移植先の要件として引き継ぐ（設計書 §15。対応は §現行から引き継ぐ振る舞い）。

## ユーザーストーリー

- **オーナー（人間）**として、端末の CLI だけで課題を起票し、状態を進め、計画と完了を承認したい。承認が Claude に代行されないことを信頼したい。
- **対話セッションの Claude**（将来の薄いスキル）として、CLI の JSON 出力と終了コードで状態を読み、承認以外の操作を行いたい。承認は案内だけする（設計書 §9）。
- **M2 以降の開発者**（adapter・invoker・server の実装者）として、core の API だけを通して状態を変えたい。ストアを直接開けない構造であってほしい。

## 機能要件

用語: **課題**＝設計書 §6 の `challenge`。**不可逆操作**＝FR-22 の承認対象になる操作。種類は `release`（本番反映＝既定ブランチへの昇格マージ・本番デプロイ）・`delete`（削除）・`external_send`（外部送信）・`other` の閉集合。**本人確認つきの操作**＝承認・差し戻し・保留への回答（§クリティカル設計決定 1）。

### ワークスペースとストア

- [ ] `flywheel init` は、`--workspace <dir>` → 環境変数 `FLYWHEEL_WORKSPACE` → カレントディレクトリの順で対象のディレクトリを決め、そこに `.flywheel/flywheel.db` を作る。親ディレクトリへの遡り探索はしない【決定 2026-09-21 PD6（親）】
- [ ] 対象のディレクトリに既にストアがあれば、`init` は何も変えずに成功する（冪等）
- [ ] ストアを Git で追跡させないため（D10）、`init` は `.flywheel/.gitignore` に、ストアとその付随ファイル（`-wal`・`-shm`）を除外する行を置く【仮定】
- [ ] `init` 以外のコマンドは、`--workspace <dir>` → 環境変数 `FLYWHEEL_WORKSPACE` → カレントディレクトリから親へ遡って最初に見つかる `.flywheel/flywheel.db` の順でワークスペースを決める【仮定】。見つからなくてもストアを作らない（fail-closed）
- [ ] 環境固有のパスをコードへ埋め込まない（D13）
- [ ] ストアのスキーマ版がバイナリの知る版より新しければ、`init` と読み取りを含むすべてのコマンドを `store_too_new` で拒否する（§クリティカル設計決定 2）
- [ ] ストアのスキーマ版がバイナリの知る版より古ければ、移行のコマンド（`flywheel update`・`flywheel migrate`）を除き、既存のストアを開くすべてのコマンド（読み取りと、既存のストアへの `init` を含む）は、ストアのファイルを変えずに `store_too_old` で拒否する。前方のマイグレーションを順に適用するのは、`flywheel update`・`flywheel migrate --workspace <dir>`・新しいストアを作る `init` だけ（§クリティカル設計決定 2。オーナーの決定 2026-12-03・#1496）

### 課題の起票・参照・編集

- [ ] `create` は課題を状態 `未分類` で作り、ID を返す。ID は `C-<正の整数>` で、ストアの中で作成順に単調増加する【仮定】
- [ ] `create` は起票者（`reporter`）に、actor と同じ規則で OS のログインユーザー名を自動で設定する。CLI に起票者を指定するフラグは持たない【仮定】
- [ ] 人間記入欄として、タイトル・説明・完了条件・緊急度を持つ
- [ ] タイトルは必須
- [ ] 緊急度は任意で、`高 | 中 | 低` の閉集合（現行台帳と同じ）
- [ ] `show` は課題の全フィールド・現在の状態・計画（全版）・承認と差し戻しの記録・保留の記録・不可逆操作を示す
- [ ] `list` は課題の一覧を示す。状態で絞り込める
- [ ] `edit` は人間記入欄を変更する。`完了` の課題は変更できない
- [ ] 課題の削除・取り下げは M1 S1 に持たない（§決定事項の記録 H6）

### 状態機械

状態語彙は現行（claude-flywheel `contracts/ledger-status-vocabulary.tsv`）の 8 値を引き継ぐ（設計書 §6）。ストアとJSON 出力では安定した英字のコードを使い、人間向けの表示に日本語の名前を使う【決定 2026-09-21 H3（オーナー）】。

| コード | 表示名 | 経路 |
|---|---|---|
| `unclassified` | 未分類 | 主経路 1 |
| `classified` | 分類済 | 主経路 2 |
| `awaiting_plan_approval` | 計画の承認待ち | 主経路 3 |
| `in_progress` | 進行中 | 主経路 4 |
| `verifying` | 検証中 | 主経路 5 |
| `awaiting_completion_approval` | 完了確認待ち | 主経路 6 |
| `done` | 完了 | 主経路 7（終端） |
| `awaiting_human` | 対応待ち | 側道 |

M1 の遷移表（**この表に無い遷移はすべて拒否する**）。M1 には LLM が無いため、設計書 §6 で「Claude の判断」「core」が起こす遷移も CLI の操作として提供する。M3 で invoker が同じ操作を呼ぶ。

| # | 遷移元 | 操作 | 遷移先 | 本人確認 |
|---|---|---|---|---|
| T1 | （なし） | `create` | 未分類 | — |
| T2 | 未分類 | `classify --priority <P0\|P1\|P2\|P3\|P4>` | 分類済 | — |
| T3 | 分類済 | `plan`（計画の本文を登録） | 計画の承認待ち | — |
| T4 | 計画の承認待ち | `plan`（計画の改訂。版が 1 増える） | 計画の承認待ち | — |
| T5 | 計画の承認待ち | `approve` | 進行中 | 要 |
| T6 | 計画の承認待ち | `reject --reason` | 分類済 | 要 |
| T7 | 進行中 | `submit` | 検証中 | — |
| T8 | 検証中 | `verify --result met` | 完了確認待ち | — |
| T9 | 検証中 | `verify --result not_met` | 進行中 | — |
| T10 | 検証中 | `verify --result uncertain --question` | 対応待ち | — |
| T11 | 未分類・分類済・計画の承認待ち・進行中・検証中 | `hold --question` | 対応待ち | 計画の承認待ちからは `--kind parent_direct` の保留だけ（人の対応を待つ保留は `invalid_transition`）。承認待ちの計画は残り、回答で計画の承認待ちへ戻る。完了確認待ちからは入れない【決定 #519 のオーナーの決定 Q1〜Q4（2026-11-10）】 |
| T12 | 対応待ち | `answer --answer` | 保留に入る直前の状態（T15 が親が直接した完了の差し戻しで立てた保留は、その完了が閉じた保留の直前の状態。#481） | 要【決定 2026-09-21 H8（オーナー）】。回答に `--replan`（範囲が変わる印）を付けたときの戻り先は §範囲が変わる回答 |
| T13 | 完了確認待ち | `approve` | 完了（＋未承認の本番反映を承認） | 要。人の承認は、その課題の未確認の見てほしいもの（仮決め）を同じ書き込みで認める（§承認）。計画にまだ入っていない直し（§承認）が残っていれば `invalid_transition` で断る。経路 `invoker` の承認（自動の完了）は仮決めに触れない【参照: [supervisor-provisional-decisions.md](supervisor-provisional-decisions.md) §14 の決定 15〜17・22】 |
| T14 | 完了確認待ち | `approve --hold-release` | 完了（本番反映は未承認のまま。端末・対話の経路と、画面の承認のうち宣言 `chat_approvable_operations` が `release` を含まないとき。含むときの画面の承認は T13） | 要。仮決めを認めること・直しが残っていれば断ることは T13 と同じ |
| T15 | 完了確認待ち | `reject --reason` | 進行中。ただし、その完了確認待ちが T17 で入ったもの（`challenge.completion_direct` が真）なら対応待ち（「親が直接やる」保留を新しく立てて戻す）【決定 2026-11 オーナー（#481 の Q1〜Q4）】。区切り S3b から、通常の完了（T8 で入ったもの）の差し戻しで、課題が統合先を使う（`challenge.uses_integration` が真）なら、進行中ではなく分類済（計画を作り直す道。済みのタスクは残る）へ戻す。**計画にまだ入っていない直し（§承認）が 1 件以上ある課題は、ほかの条件に優先して、どの道でも分類済へ戻し、新しい保留を立てない**（作業ログの `after` に `replan`＝`true`。差し戻しの理由は計画を作る判断点へ渡る）。差し戻しは仮決めを認めたことにしない | 要 |
| T17 | 対応待ち（開いている保留の種類が `parent_direct`） | `complete-direct --artifact`（親が直接行った作業を成果物の参照つきで記録する） | 完了確認待ち | —【決定 2026-11-05 オーナー（#452 の Q1=1）。T16 は取り下げ（M4.5）】 |
| T18 | 完了 | （CLI のコマンドは無い。検証の後に中身が変わった release を立て直す core の書き込みだけが起こす） | 検証中 | —【決定 2026-11-07 オーナー（#485 の Q3）。M4.5 §本番反映の立て直し。区切り S3a で、戻す理由を「検証の後に中身が、取り込みだけではない形で変わった」に改めた（「マージできなくなった」は外した）。戻り先は core の見直し S3a で進行中から検証中に改めた（過去の作業ログの戻り先が進行中の行はそのまま読める）】 |
| T19 | 計画の承認待ち | `answer --choice`／`--text`（操作の種類は `answer_plan`。計画の問いへ、推奨と違う選択肢か、文で答える。答えを記録して分類済へ戻す） | 分類済 | 要（保留への回答と同じ本人確認。端末での本人確認か、対話で受けた記録 `--relayed`。画面・本人確認なしの組は受けない）【core の見直し S2a の決定。参照: [core-redesign.md](core-redesign.md) §承認の真正性: 問いへの答えの記録と、計画の作り直し】 |
| T20 | 対応待ち（開いている保留の `supervisor_state` が `pending`） | （CLI のコマンドは無い。操作の種類は `supervisor_resolve`。スーパーバイザーの段が、手 `reverify`・`send_back`・`retry`・`split_followup`・`replan` で保留を閉じるときだけ起こす） | 保留に入る直前の状態（手 `replan` は T12 の `--replan` と同じ、分類済） | —（本人確認は要らない。承認ではないため。T12 の本人確認と、本人確認の登録簿は変えない）【区切り S4b-2 で追加。参照: [core-redesign-s4b.md](core-redesign-s4b.md) §承認の真正性】 |
| T21 | 対応待ち（開いている下書きづくりの保留がある） | （専用のコマンドは無い。操作の種類は `spec_draft_unhold`。下書きづくりの途中の課題に仕様の文書の場所を付ける `edit --spec` が、保留を回答なしで閉じるときだけ起こす） | 分類済 | —（本人確認は要らない。回答でも承認でもないため。T21 は制限つきの行で、通常の操作には現れない）【参照: [request-to-plan-s2b.md](request-to-plan-s2b.md) §下書きづくりの途中で、オーナーが仕様の文書の場所を付けたとき】 |
| T22 | 対応待ち（開いている、フローの定義が委譲の前の確かめを通らなかった保留がある） | （コマンドは無い。操作の種類は `flow_definition_unhold`。委譲の段が、定義を確かめ直して通ったときに、保留を回答なしで閉じるときだけ起こす） | 保留に入る直前の状態（ほかの開いている保留が残れば対応待ちのまま） | —（本人確認は要らない。回答でも承認でもないため。T22 は制限つきの行で、通常の操作には現れない）【参照: [flow-customization.md](flow-customization.md) §壊れた定義】 |
| T23 | 計画の承認待ち（提案。判定は [proposal.md](proposal.md)） | `pass [--reason]`（提案の見送り。同じ書き込みで優先度を P4 にする） | 分類済 | 要。提案でなければ `validation_failed`【仮決め flywheel#1575。参照: [proposal-pass.md](proposal-pass.md)】 |
| T24 | 計画の承認待ち・進行中・検証中・完了確認待ち（完了していない課題の SV の仮決めを直したとき） | （コマンドは無い。操作の種類は `provisional_correct`。`flywheel provisional correct` の書き込みだけが起こす。遷移元ごとに 1 行。分類済・未分類の課題は遷移させず、仮決めの記録だけ変える） | 分類済 | —（本人確認は要らない。直す口が仮決めの ID で受けるため。T24 は制限つきの行で、通常の操作には現れない。待っている計画の承認・完了の確認は差し戻しの記録を作らずに閉じ、未実行の release は `challenge_rejected` で閉じる。作業ログの `after` は `status`・`version`・`provisional_decision`・`replan`（`true`。`answer --replan` と同じ作り直しの印）と、release を取り下げたときの `withdrawn_releases`・`running_releases`。作業している契約の実行があるときは `validation_failed`、対応待ち〔開いている保留がある〕ときは `invalid_transition`）【参照: [supervisor-provisional-decisions.md](supervisor-provisional-decisions.md) §S2 の決定 3・4・7】 |

T19 は、推奨と違う答え（か文の答え）が 1 件でも記録されたときの遷移で、次の計画の段（計画を作る判断点〔J2〕）に計画を作り直させる（T6 の差し戻しと同じ「分類済へ戻して作り直す」経路）。推奨のとおりの答えだけを記録する操作は、状態を変えない（計画の承認待ちのまま）。T5 の承認は、答えが記録されていない問いに推奨の選択肢を、その承認と同じ人・経路・本人確認で記録する。

T20 は**制限つきの行**で、通常の操作（`Lookup`・`OutgoingFrom`・`IsTerminal`）には現れない（`LookupRestricted` が引く）。本人確認の要らない行だが、人の入口（T12）を通さず、人でない行為者が本人確認つきの操作を起こすことにはならない。起こせるのはスーパーバイザーの段の手の実行だけで、対象は `supervisor_state` が `pending` の保留だけである。CLI のコマンドとサーバーの経路には、この操作を起こす口を作らない。作業ログの操作の種類（`action`）は `supervisor_resolve`（`entity=challenge`）。

T18 は**制限つきの行**で、通常の操作（`Lookup`・`OutgoingFrom`・`IsTerminal`）には現れない。完了は T18 を除いて、引き続きどの通常の操作からも出られない終端である。T18 を起こせるのは M4.5 の「本番反映の立て直し」の書き込み（`ReopenChallengeForRelease`）だけで、戻す理由は「検証の後に既定ブランチの取り込み以外の変更が入った」ことに限る（区切り S3a で、見直し前の「本番反映の段で PR が既定ブランチへマージできなくなった」「連続の上限に達した」は外した。過去の記録は読める）。完了した課題をほかの理由で戻す口は作らない。

- [ ] 遷移表に無い操作は拒否し、状態と作業ログを変えない
- [ ] `verify --result` の値は `met | not_met | uncertain` の閉集合（設計書 §8.2 の写像）。それ以外は拒否する（fail-closed）
- [ ] `--question` は `verify --result uncertain` と `hold` にだけ指定できる。`--result met`・`not_met` と同時に指定すると `usage_error` で拒否する（fail-closed）【仮定】
- [ ] T10・T11 は問いの文を必須とする。`--question` の省略は空の問いとして扱い、`usage_error` ではなく `validation_failed` にする
- [ ] 対応待ちに入ると、問いと入る直前の状態を記録する【決定 2026-09-21 H4（オーナー）】
- [ ] T12 の回答は、その時点の保留に対して記録する。新しい保留に古い保留の回答は効かない
- [ ] 計画は版つきで保持し、改訂しても以前の版を残す
- [ ] 同じ課題への変更が並行しても、変更は 1 つずつ順に適用され、失われない。後から適用される変更は、先の変更を反映した最新の状態に対して遷移表と入力規則で検査される（先の変更で遷移元の状態でなくなっていれば `invalid_transition`）【決定 2026-09-21 PD7（親）】
- [ ] `conflict` は本人確認つきの操作だけが返す。要約を表示した時点の版と、確認後に書き込む時点の版が違うときである（§クリティカル設計決定 2）【決定 2026-09-21 PD7（親）】
- [ ] 優先度の値は `P0 | P1 | P2 | P3 | P4` の閉集合（P2＝放置すると半年以内に困る・P3＝放置しても壊れない改善で手が空いたときに進める・P4＝アイデアで AI からは進めない。#1518 の決定 5）。入力（`classify --priority`・分類の判断点の出力）は `P0 | P1 | P2 | P3 | P4` を受理し、ほかの値は `validation_failed` で拒む（受ける値は core の `acceptedPriorityValues` の一か所が正。#1573）。ポジションのファイル（`positions/harness.md`）は flywheel のリポジトリの外にあるので、優先度の節へ P3・P4 の判定規則を書き足す作業はワークスペース側で別に行う。ストアの優先度の列は検査のない TEXT なので、移行も API の形・ストアの版の変更も要らない。知らない値を読んでも読み取りは失敗せず、並びでは最後に置く
- [ ] 並び順（サイクルの各段・`--auto` の個別の操作・委譲の候補）は P0 → P1 → P2 → 優先度なし → P3 → P4、同じ優先度では ID の昇順。優先度なしは P2 と P3 の間に置く（優先度を付けていない課題を、放置しても壊れない P3 以下より先に見る）
- [ ] P4 の課題は、サイクルの計画の段（区切りを分ける判断・下書きづくり・計画・計画後のタスクの追加）と委譲の段、および ID を省いた個別の自動の操作（`plan --auto`・`run`）の対象から外す（`not_started` にも出さない）。計画の承認済みの課題が後から P4 になったときも、委譲の対象から外れる。ID を指定した操作（`plan --auto <C-ID>`・`run <C-ID>`。オーナーの直接の指示）は P4 でも進める。P4 から P3 以上へ上げた課題は、次のラウンドの対象に選び直される。すでに走っている実行・検証・学びは止めない
- [ ] 未分類で、すでに優先度 P4 を持つ課題（「<元の課題>のフォローアップ」の課題。flywheel#1669）は、分類の判断点（J1）の自動の対象（サイクルの分類の段・ID を省いた `classify --auto`）から外す。オーナーが `classify <C-ID> --priority <P0|P1|P2|P3>` で上げると分類済になり、次のラウンドで計画を作る判断点（J2）の対象になる。ID を指定した `classify --auto <C-ID>` は P4 でも進める
- [ ] P4 の課題は「仕事の状態」（#1550）の判定表の 8 行目のとおり、順番待ちに入れず「AI からは進めないもの」の件数に数える（課題の一覧の API の `progress.ai_blocked` が真・`category` は null）。判定は、走っている実行・CI の結果待ち・検証中（5 まで）の後、未分類・分類済（6）と順番待ち（7）より前に当てる。すでに走っているものは進行中のまま数え、P4 の課題を「AI が計画を作っている」や順番待ちには入れない

#### 範囲が変わる回答（`answer --replan`。flywheel#558）

保留への回答で、方針・範囲・達成条件が変わることがある。承認済みの計画を残したまま委譲を再開すると、計画と回答が食い違い、完了の検証（J5）が古い達成条件と成果物の食い違いで判定できなくなる。回答に「範囲が変わる」印（`flywheel answer <ID> --answer <a> --replan`。`--relayed` と併用できる）を付けると、委譲を再開せず、計画を作り直す。

- [ ] 印の付いた回答は、遷移表の T12 の行（行は 1 つのまま）の別の戻り先 `IfReplan`（T15 の `IfCompletionDirect` と同じ書き方）で、保留に入る直前の状態ではなく**分類済**へ戻す。成立するのは、保留に入る直前の状態が進行中・検証中（承認済みの計画に基づく作業の途中）のときだけ。それ以外は `validation_failed`（CLI は端末を開く前に `validation_failed`）で、何も書かない
- [ ] 印は保留の `replan` 列（スキーマ版 22。回答のあった保留に 1、既存の行と印の無い回答は 0）と、作業ログの `answer` の `after.replan`（`true`）に残る
- [ ] 分類済へ戻った課題は、計画を作る判断点（J2）の対象になる（M3 §J2 計画）。J2 の入力に、印の付いた回答の問いと文・前の計画の本文が入る（回答より後に作られた計画がある＝作り直した計画を差し戻された後は入らない）。作り直した計画は、初回の計画と同じく**いつも計画の承認待ちへ進み**、自動では承認しない
- [ ] 作り直した計画の承認の後の委譲は、前の計画の委譲が作った接続先の成果物（変更の提案・作業ブランチ。`run_artifact`）を引き継ぎ、同じ成果物を新しい計画の達成条件に合わせて直す（M3 §J3 ブリーフと委譲の起動）。使った費用は計画の版をまたいで積み上がり、新しい計画の予算から引く（リセットしない）。J2 の入力の区画「計画の作り直し」には、前の計画の版までに使った枠ごとの費用（積み上げの対象の額）と、新しい計画の予算はこの額を含む上限として書く旨が入る
- [ ] 契約の run（form: cli）が終わっていない・保留の間の成功が未処理の課題には、印を付けられない（`validation_failed`。前の計画の run が回答で再開される・検証中へ進むのを防ぐ）
- [ ] 印の無い回答の動き（保留に入る直前の状態へ戻り、委譲は保留の原因の run のセッションを再開する）は変えない
- 保留が進行中・検証中の外の状態から出たもの（未分類・分類済）に印は付けられない。分類済へ戻る回答は、もともと次の J2 が保留の記録を読むため、印を要さない

#### 親が直接行った作業の完了（T17。#452）

委譲に向かない課題（周を回して観察する・CLI を手で叩いて仕様を読んで確かめる等）を、対話のセッションの親が直接行うことがある。その課題は自動の計画（J2）・委譲から外すため保留に置くが、対応待ちから出る遷移は回答（T12）と取り下げ（T16）だけで、親が直接行った作業を完了として記録できなかった。この道は、その記録だけを足す。

- 判断点 J2 が判定 `parent_direct` を返したときも、同じ種類の保留が立つ（T11。理由が問い・親の達成条件は課題の達成条件の後ろへ見出しを付けて書き足す〔元の達成条件は残す〕。M3 §J2）。その保留を回答（T12）で解くと保留の前の状態（分類済）へ戻り、次の周で J2 が計画し直す【決定 2026-11-14 オーナー #536】
- 保留に**種類**（`hold.kind`）を持つ。値は `human`（人の対応を待つ。従来のすべての保留。既存の行はこの値）と `parent_direct`（親が直接行う）の閉集合。`flywheel hold <C-ID> --question <q> [--kind <human|parent_direct>]` で指定でき、省略は `human`。閉集合外は `validation_failed`【決定 Q4=2。フラグの名前は実装の仮定】
- T17 は、**状態が対応待ちで、いま開いている保留の種類が `parent_direct`** の課題だけに使える。別の種類の保留・ほかの状態（分類済・計画済を含む）・完了は拒否する（`invalid_transition`、完了は `terminal_state`）【決定 Q4=2・Q1=1】
- 成果物の参照（URL・PR・Issue コメント等）を **1 件以上必須**、短い説明は任意。参照は run を介さない新しい表（`direct_completion`・`direct_completion_artifact`）に持ち、run の成果物（`run_artifact`）は流用しない。0 件・空の参照・改行を含む参照は拒否する【決定 Q3=1】
- T17 は開いている保留を回答なしで閉じ（`closed_at`）、課題を完了確認待ちへ進める。**完了の検証（J5）は起動しない**。完了確認は従来どおりオーナーが `approve`（UI の承認を含む）で行い、同じ口で承認まで受けて完了にはしない。承認の要約（CLI と UI）と詳細は、成果物の参照を完了条件と並べて示す【決定 Q1=1・Q2=1・Q3=1】
- 本人確認は要さない（`submit`・`hold` と同じ、エージェントの記録。経路 `cli`・方式 `none`）。承認は T13・T14 のとおり本人確認つき
- 承認後は普段の完了で、`metrics` の完了の件数に数え、J6 の入力にも渡す。`direct_completion` の行が 1 件以上あることが「親が直接行った」印で、完了の後も残る。J6 には run の代わりに、この印と成果物の参照・説明を区画「親が直接行った記録」として渡す【決定 Q5=1】
- 状態は対応待ちのまま、新しい状態は作らない。`status` は種類が `parent_direct` の保留にある課題を `needs_human` から外し、別の区分 `parent_agent`（「親のエージェントが動く番」）に出す。課題カードは `answer_question` を出さず、関係グラフの `category` は `parent_agent`（人間の操作待ちが別にあれば `human` が先）。オーナーが答える問いではないので、未回答の問いの一覧にも出さない【決定 Q6=1】
- **差し戻し（T15）の戻り先は、完了確認待ちへ入った道で分かれる**【決定 #481 のオーナーの決定 Q1〜Q4（2026-11）】。親が直接した完了（T17 で入ったもの）の差し戻しは、進行中ではなく**「親が直接やる」保留（対応待ち・開いている保留の種類が `parent_direct`）へ戻す**（進行中へ戻すと、承認済みの計画を持つ課題が周の委譲の対象になってしまうため）。通常の完了（T8 で入ったもの）の差し戻しは、区切り S3b から、課題が統合先を使うなら分類済へ戻し（計画を作り直す道。済みのタスクは残り、差し戻しの理由は次の計画を作る判断点へ渡る。保留は立てない）、統合先を使わない課題は従来どおり進行中へ戻し、保留は立てない。`hold --kind parent_direct` を立てられる元の状態は T11 の 5 状態（未分類・分類済・計画の承認待ち・進行中・検証中）で、完了確認待ちからは立てられない。計画の承認待ちから立てた保留の完了の差し戻しも、親が直接やる保留へ戻る（戻り先は計画の承認待ち。#519）。**ただし、計画にまだ入っていない直し（仮決めの直しのうち、効果が計画の作り直しで、直した時刻が最新の計画の作成時刻より後のもの。計画が無ければ全部）が残る課題の差し戻しは、これらのどの道にも優先して分類済へ戻し（計画を作り直す道。済みのタスクは残る）、保留を立てない**。残っていない課題の行き先は上のとおり変わらない
  - 課題の記録 `challenge.completion_direct`（0 か 1）が「いまの完了確認待ちが T17 で入ったものか」を持つ。**T17 で 1、ほかのすべての遷移で 0**（T8 で入るときも 0。完了確認待ちを出る T13・T14・T15・T16 で 0 に戻る）。遷移のたびに core が書き、`edit` など遷移でない書き込みは値を変えない。承認の要約が直接行った記録を見せるかの判定（`direct_completion` が非 null か）も、以前の作業ログからの判定をやめ、この値で行う。マイグレーション 0017（スキーマ版 17）で足し、既存の行は「状態が完了確認待ちで、作業ログの最後の `complete_direct` と `verify_met` のうち最後が `complete_direct`」の課題だけを 1 で埋める（従来の判定と結果が変わらない）。書き出しと再構築で保たれる
  - 戻した保留は新しい行で、`kind=parent_direct`・**問い（`question`）は差し戻しの理由（`reject --reason` の文）そのまま**（`status`・`show` の `holds` で読める）・`from_status` は**その完了の記録（最新の `direct_completion`）が閉じた保留の `from_status`**（回答すると保留の前の状態へ戻れる。元の保留と同じ状態に戻る）。差し戻しの承認の記録（`approval`）・`rejected_fields`・本人確認の扱いは従来どおり。作業ログの `reject` の `after` は、保留へ戻したときだけ `hold_kind`（`parent_direct`）と `question`（差し戻しの理由。保留を作る `hold` の作業ログと同じキー）を含む
  - 戻した後は、親が作業をやり直して再び `complete-direct`（T17）で完了確認待ちへ進める（承認の要約には新しい記録が出る）。回答（T12）で保留の前の状態へ戻せば、通常の経路（進行中なら検証 T8）を通れる。周の委譲・自動の計画（J2）の対象の選び方は変えず、対応待ちは対象外のまま
- 作業ログの `action` は `complete_direct`（`entity=challenge`）。`after` は `status`・`version` に加えて `artifacts`（成果物の参照の配列）・`note`（あれば）を含む。保留を作る `hold` の `after` は、種類が `human` 以外のときだけ `hold_kind` を含む

- [ ] 遷移表に「対応待ち（種類が `parent_direct` の保留）→ 完了確認待ち」（T17）があり、別の種類の保留・ほかの状態・成果物 0 件は拒否して、状態・保留・作業ログを変えない
- [ ] `complete-direct` は成果物の参照（1 件以上必須）と説明（任意）を記録して完了確認待ちへ進め、完了の検証を起動しない（run が 1 件も作られない）
- [ ] `complete-direct` は、成果物の参照に PR の URL（`https://github.com/<owner>/<repo>/pull/<番号>`）があれば状態を読み、開いたままの PR と、状態を読めない PR を `validation_failed` で断る。課題・保留・作業ログは変えない。閉じている PR（マージ済み・マージせずに閉じた）と、URL の形でない参照は、そのまま受け付ける【決定 2026-12-16 オーナー（flywheel#1916。開いた PR のまま完了に見え、変更が入らないことを防ぐ）】
- [ ] `show` は、開いている「親が直接行う」保留に、閉じ方（`complete-direct` のコマンドと、`answer` では完了にならないこと）を出す
- [ ] 保留の中の課題と、T17 で完了確認待ちへ進んだ課題は、自動の計画（J2）・委譲・完了の検証（J5）の対象にならない
- [ ] 親が直接した完了（T17 で入った完了確認待ち）の差し戻し（T15）は、元の保留を立てた状態によらず、課題を対応待ちへ戻し、種類が `parent_direct` の保留を新しく立てる（`status` の `parent_agent` 区分に出て、周の委譲・自動の計画の対象にならない）。保留の問いは差し戻しの理由で、`from_status` は元の保留の `from_status`。通常の完了（T8 で入った完了確認待ち）の差し戻しは従来どおり進行中へ戻り、保留は立たない。ただし計画にまだ入っていない直しが残る課題の差し戻しは、親が直接行った完了でも分類済へ戻り、保留は立たない【決定 #481 のオーナーの決定 Q1〜Q4。直しの規則は supervisor-provisional-decisions.md §14 の決定 16】
- [ ] `challenge.completion_direct` は T17 で 1、ほかのすべての遷移で 0 になり、完了確認待ちを出る遷移（T13・T14・T15・T16）で消える。T17 の後に差し戻され、回答で戻って T8 で完了確認待ちへ入ったとき、承認の要約に古い直接行った記録を出さない。マイグレーション 0017 で、既存の行は作業ログの最後が `complete_direct` の完了確認待ちの課題だけ 1 で埋まる【決定 #481 のオーナーの決定 Q3】
- [ ] 承認後は普段の完了として完了の件数に数え、J6 の入力に直接行った印と成果物の参照を渡し、記録に「親が直接行った」印が残る
- [ ] マイグレーションで `hold.kind` が足され、既存の行は `human` で埋まり、問い・回答・回答の記録は変わらない。新しい表を含め、書き出しと再構築で保たれる
- [ ] `status` と関係グラフが、種類が `parent_direct` の保留にある課題を「親のエージェントが動く番」の区分で出し、状態は対応待ちのまま

> **外した（core の見直しの区切り S2c・#813）**: 関係グラフの画面と API（`GET /api/v1/workspaces/{name}/graph`）は外した。この節の「関係グラフの `category`」と、上の受入基準の「関係グラフが」の部分は当時の決定の記録で、現行の振る舞いではない（`status` の `parent_agent` の区分と、課題カードが `answer_question` を出さないことは変わらない）。参照: [core の見直し](core-redesign.md)。

### 承認（計画・完了・本番反映）

- [ ] `approve <課題 ID>` は、課題の状態から承認の種類を決める（計画の承認待ち→計画の承認、完了確認待ち→完了確認）
- [ ] 承認・差し戻し・保留への回答は、本人確認つきの操作としてだけ成立する（§クリティカル設計決定 1）
- [ ] 本人確認では、対象の要約を表示してから、**対象の ID の入力**を求める【決定 2026-09-21 H9（オーナー）】
- [ ] 計画の承認の要約は、課題の ID・タイトル・承認の種類と、計画の本文と版を含む
- [ ] 完了確認の要約は、課題の ID・タイトル・承認の種類と、完了条件・同時に承認される `release`・同時には承認されない不可逆操作の一覧を含む
- [ ] 差し戻しの要約は、対応する承認の要約と同じ内容に、入力された理由を加えたものである【仮定】。ただし差し戻しは `release` を承認しない（D12 の一括承認は完了確認にだけ伴う）ため、完了確認の要約にある不可逆操作の振り分け（同時に承認される `release`／同時には承認されない不可逆操作）は今回の操作の結果に従い、未承認の不可逆操作はすべて「同時には承認されない」側に示される【決定 2026-09-23（オーナー）。#40】。ただし完了確認待ちの課題への差し戻しで取り消す未実行の `release`（§不可逆操作と D12）は「同時には承認されない」側に並べず、「未実行の本番反映 OP-<n> を取り消す」の行と、実行中で止めない `release` の「実行中のため…マージされうる」の行で示す【決定 2026-11-16（オーナー）。#657】
- [ ] 保留への回答の要約は、課題の ID・タイトルと、問い・入力された回答を含む【仮定】
- [ ] 不可逆操作の単独の承認・差し戻しの要約は、操作の ID・種類・要約・参照と、課題の ID・タイトル・状態を含む（差し戻しでは入力された理由も含む）【仮定】
- [ ] 要約を表示してから確認が入力されるまでの間に、対象（課題のフィールド・状態・計画の版・その課題の未承認の不可逆操作の集合）が変わっていれば、承認を成立させない
- [ ] 差し戻しは理由を必須とする
- [ ] 不可逆操作の承認と差し戻しは、操作の種類にかかわらず種類「本番反映」として記録し、対象の不可逆操作の ID を添える【決定 2026-09-21 H2・H5（オーナー）】
- [ ] 承認と差し戻しは、種類（計画・完了・本番反映）・決定・actor・経路・本人確認の方式・対象の版・日時・理由を記録する
- [ ] **不可逆操作**を課題に登録できる（`op add`）。種類は `release`（本番反映）・`delete`・`external_send`・`other` の閉集合【仮定】。それ以外は拒否する
- [ ] `op add` の要約は必須、参照（PR の URL など）は任意
- [ ] 不可逆操作の ID は `OP-<正の整数>` で、ストアの中で（課題をまたいで）作成順に単調増加する【仮定】
- [ ] 完了した課題への `op add` は拒否する
- [ ] **完了確認は、その課題の未承認の `release` を同じ操作で承認する**（D12）
- [ ] 完了確認と `release` ごとの承認は、別々の記録として残す（D12）
- [ ] 完了確認は、`release` 以外の未承認の不可逆操作（`delete`・`external_send`・`other`）を承認しない【決定 2026-09-21 A1（オーナー）。`delete`・`external_send`・`other` は個別に承認する】
- [ ] `approve --hold-release` は完了だけを承認し、`release` を未承認のまま残す（D12）
- [ ] `--hold-release` は完了確認待ちの課題への `approve` にだけ指定できる。それ以外（計画の承認待ちの課題・不可逆操作の ID）に指定すると `usage_error` で拒否する（fail-closed）【仮定】
- [ ] **人の完了の承認（T13・T14。端末・`--relayed`・対話の欄・画面。`--hold-release` と「完了だけ承認」を含む）は、その課題の未確認の見てほしいもの（仮決めの区分 `review`）を、承認と同じ書き込みですべて認める**。確かめた時刻・経路・方式・会話の識別・発言の要旨は完了の承認の記録と同じ値。作業ログは 1 件ごとに `entity=provisional_decision`・`action=provisional_confirm` の 1 行で、`after` の `completion_approval` に、まとめて認めた完了の承認の ID（`AP-<n>`）を持つ。記録だけのもの（`record_only`）と、ほかの課題の仮決めは変えない。完了の差し戻しは仮決めを認めたことにしない【supervisor-provisional-decisions.md §14 の決定 15】
- [ ] 完了の承認の要約（`GET …/approval` の `provisional_ids`・端末の要約）は、未確認の見てほしいものの ID（`PD-<n>`）の組だけを載せる（行の中身は載せない。無ければ空の配列）。承認の要求（`POST …/approve` の `provisional_ids`・コマンドが同じ呼び出しの中で要約から渡す組）の組が、書き込みの時点の組と（順序を問わず）違えば `conflict` で断り、完了も仮決めも変えない。組の無い要求は未確認の見てほしいものが無い課題でだけ受ける。記録だけのものが増えても組は変わらない。照らし合わせは計画の承認・差し戻し・経路 `invoker` には当てない【決定 15・22】
- [ ] 端末の完了の承認の要約は、未確認の見てほしいものが N 件（1 件以上）あるとき、「この課題で代わりに決めたこと: N 件」と 1 件ごとの要約の行と「完了を承認すると、上の N 件も認めたことになります。」を出す（0 件なら出さない。差し戻しの要約には出さない）
- [ ] 経路 `invoker` の完了の承認（flywheel が自動で完了させる場合を含む）は、仮決めの状態を変えない。見てほしいものは未確認のまま「任せた判断」の一覧に残り、あることを理由に自動の完了・委譲・検証・main マージを止めない【決定 17】
- [ ] **計画にまだ入っていない直し**（仮決めの直しのうち、効果が計画の作り直し〔`correction_effect` が `replan`〕で、直した時刻が最新の計画の作成時刻より後のもの。計画が無ければ全部。効果が `new_challenge`・`none` の直しは数えない）が 1 件以上ある課題の完了は、人の承認（T13・T14）も自動の完了も成立させない。人の承認は `invalid_transition` で、文面に件数と、差し戻せば計画を作り直せることを書き（端末は確認を求める前に断る）、課題と仮決めは変えない。自動の完了は完了確認待ちに残す。この判定は、計画を作る判断点の区画「仮決めの直し」に入れる規則と同じ関数を使う【決定 16】
- [ ] 未承認の不可逆操作は `approve <OP-ID>` / `reject <OP-ID> --reason` で単独に承認・差し戻しできる。課題が完了した後でも行える（保留した本番反映のため）
- [ ] 承認済みの不可逆操作を**実行する**機能は持たない（M3 以降）。M1 は承認の記録と可視化まで

#### 承認の操作手順（利用者向け）

1. **Claude Code の外の端末**（ターミナルの別のウィンドウやタブ）を開く。
2. 承認は `flywheel approve <ID>`、差し戻しは `flywheel reject <ID> --reason <理由>`、保留への回答は `flywheel answer <ID> --answer <回答>` を実行する。
3. 表示された要約を読み、確認として対象の ID（`C-12`・`OP-3` など）を入力する。

**Claude Code の `!`（シェルモード）や Bash ツールから実行すると、`tty_required` で拒否される**（環境変数 `CLAUDECODE` が設定されるため＝H10。オーナーが承知のうえで決めた帰結）。Claude Code の対話で受けられるのは、承認待ちの一覧と、この手順の案内までである（設計書 §9）。

> 2026-10-12 追記: M4 の S3 で、オーナーが対話で伝えた承認・差し戻し・回答を LLM が記録する別の口（`--relayed`。本人確認の方式 `relayed`）を足すと決めた（[M4 の機能仕様](m4-ui-server.md) M4H21・設計書 D5 の改訂）。この手順（端末の `tty_confirm`）と H10 は人間用の口としてそのまま残り、M1 の受入基準は変わらない。

### 作業ログ

- [ ] 状態・フィールド・計画・承認・保留・不可逆操作を変える操作は、成功するたびに、日時・actor・経路・本人確認の方式・対象・操作・変更前・変更後を持つエントリを作業ログへ記録する
- [ ] 変更と作業ログへの記録は同じトランザクションで行い、片方だけが残ることはない
- [ ] 拒否・失敗した操作と、値が変わらない操作は作業ログを残さない
- [ ] `log [<課題 ID>]` は作業ログを古い順に示す
- [ ] 作業ログを変更・削除する操作は持たない
- [ ] actor は OS のログインユーザー名とする。取得は Go の `os/user.Current()` の `Username` を使い、取得できないとき（`CGO_ENABLED=0` の Linux で、ユーザーが `/etc/passwd` に無い場合など）は環境変数 `USER`、次に `LOGNAME` を使う。どれも得られなければ変更せずに `internal_error` で終わる【仮定】。本人確認のない操作は本人確認の方式を `none` として記録する（誰が実行したかは申告であり、検証していないことを記録から読めるようにする）【仮定】

### 状況の表示

- [ ] `status` は「人間の操作を待っているもの」（計画の承認待ち・完了確認待ち・対応待ちの課題と、未承認の不可逆操作）と「承認済みの不可逆操作」を分けて示す（設計書 §7・§12.3 の迷い 1〜3 への対応。「システムが次に進められるもの」の区分〔`actionable`〕は、画面が読まないので 2026-12-07 に外した。#1659）

### CLI 共通

- [ ] すべてのコマンドが `--json` を持つ。成功時は標準出力に JSON 1 文書、失敗時は標準エラーに `{"error":{"code":"…","message":"…"}}` を出す
- [ ] 終了コードは 4 値に限る（`0`〜`2` は現行スクリプトの規約を引き継ぎ、`3` はオーナーの決定で足した）: `0` 成功／`1` 規則による拒否（要求は理解したが受け付けない。状態は変わらない）／`2` 実行できなかった（使い方の誤り・ストアの不在や破損・入出力の失敗）／`3` 途中終了（利用上限で終わったサイクルの結果を標準出力に出したうえで終わる。標準エラーに `error` は出さない。いまは `flywheel cycle` だけが返す）（オーナーの決定 2026-12-03・#1398）
- [ ] エラーコードは次の閉集合に限る

| エラーコード | 終了コード | 意味 |
|---|---|---|
| `usage_error` | 2 | 引数・フラグの誤り |
| `store_not_found` | 2 | ストアが見つからない |
| `store_too_new` | 2 | ストアのスキーマ版がバイナリより新しい |
| `store_too_old` | 2 | ストアのスキーマ版がバイナリより古く、移行が要る（インストール済みの flywheel なら `flywheel update` で移行する） |
| `store_busy` | 2 | 他のプロセスの書き込みを待つ上限を超えた |
| `store_error` | 2 | ストアを開けない・読めない・書けない |
| `internal_error` | 2 | 想定外の失敗 |
| `not_found` | 1 | 指定した ID が無い |
| `validation_failed` | 1 | 入力が規則に反する（必須値の欠落・閉集合外の値） |
| `invalid_transition` | 1 | 現在の状態から許されない操作 |
| `terminal_state` | 1 | 完了した課題を変えようとした |
| `conflict` | 1 | 本人確認つきの操作で、要約の表示後・確認の書き込みまでの間に対象が変わった |
| `tty_required` | 1 | 本人確認つきの操作を端末なしで実行した |
| `confirmation_mismatch` | 1 | 確認の入力が一致しない、または入力が中断された |
| `verification_rejected` | 1 | 許可していない経路と本人確認の方式の組み合わせ（core の API へ直接要求された場合）。M3H13 以降は、委譲の目印（`FLYWHEEL_DELEGATED_RUN`）のある環境からの `help` 以外のコマンドの実行も含む |
| `config_not_found` | 2 | 取り込み元の宣言ファイル（`.flywheel/sources.json`）が無い（#54。docs/features/m2-github-issue-ingest.md §エラーコードの追加） |
| `config_invalid` | 2 | 取り込み元の宣言が規則に反する（解釈できない JSON を含む。#54。同上） |
| `upstream_unavailable` | 2 | 上流へ接続する手段（`gh`）が PATH に無い（#59。同上）。`bind` が上流から Issue を取得できなかった場合（404・410・移管を除く）も同じコード（終了コード 2。docs/features/m2-github-issue-ingest.md §課題と Issue の紐づけ）。終了コードは経路で決まる（表の値は `gh` が無い経路）: `gh` が無い経路は 2、承認の ① の経路は 1（docs/features/m4.5-learning-and-self-improvement.md §エラーコードの追加） |
| `invoker_unavailable` | 2 | 判断の呼び出し・委譲を行う手段（`claude`）が PATH に無い（#84。docs/features/m3-invoker-delegation.md §IF / API「エラーコードの追加」） |
| `locked` | 1 | 生きている別の `cycle` がサイクルの排他を保持している（#86。同上） |
| `run_in_progress` | 1 | 指定した課題の、起動するタスクに終了していない run がある（#84。同上）。終わっていない実行の一意の制約は、区切り S3b からタスクの単位（同じタスクの終わっていない実行は 1 本まで。タスクに結び付かない実行は、従来どおり課題ごとに 1 本。タスクに結び付く実行と結び付かない実行は、同じ課題で同時に終わっていない状態にならない〔索引では止まらないので、実行を作る前の確かめで止める〕。契約のコマンドの実行〔run の行〕と委譲の実行・判断点の実行は同じ制約に載る。契約の実行の記録〔contract_run〕は同じ形の別の制約） |
| `budget_exceeded` | 1 | 周の上限、または計画の版の枠の残りのため起動できない（#84。同上） |
| `slot_unavailable` | 1 | 指定した課題のリポジトリに使えるスロットが無い（#102。同上） |
| `serialized` | 1 | **外した**（2026-11-17・core の見直しの区切り S1。直列化グループを無くしたため出ない。参照: [core の見直し](core-redesign.md)）。当時は、指定した課題が、終了していない委譲の run を持つ課題と同じ直列化グループに入り、委譲を起動できない場合（#106。同上） |

#### 成功時の JSON 出力の規約【決定 2026-09-21 #5（実装チケットの意思決定者）】

- **包み（envelope）は持たない**。成功は終了コード 0 と標準出力、失敗は非 0 と標準エラーの `error` で判別できるため `ok`・`data` の包みは冗長。途中終了（終了コード 3）は、成功と同じ形の出力を標準出力に出し、標準エラーに `error` を出さない（オーナーの決定 2026-12-03・#1398）。最上位は**必ずオブジェクト**（配列・スカラーを最上位にしない）。一覧は複数形の名前つきキーの配列で返す（例 `{"challenges":[…]}`）。単一のエンティティは、そのエンティティ名のキーの下に置く（例 `{"challenge":{…}}`）— 後から付随情報を足しても壊れないようにするため。例外は `flywheel provisional list --json` で、未確認の仮決めの配列（無ければ空の配列）を最上位に返す（受入基準の定め。`docs/features/supervisor-provisional-decisions.md`）。
- **命名**: キーは snake_case の英字。§データモデルの属性名と同じ名前を使う（`done_criteria`・`created_at` など）。
- **ID**: 表示形の文字列（`"C-12"`・`"OP-3"`）。エンティティ自身の ID は `id`、参照は `<エンティティ>_id`（`challenge_id`・`operation_id`）。内部の整数は出さない。
- **状態**: `status` に語彙のコード（`awaiting_plan_approval`）、`status_label` に表示名（`計画の承認待ち`）を**常に両方**出す（H3）。機械はコードだけを読む。
- **閉集合の値**: CLI が入力として受け付ける綴りをそのまま文字列で出す（`priority`: `P0|P1|P2|P3|P4`、`urgency`: `高|中|低`、`kind`・`state`・`decision`・`result` は英字のコード。承認の記録の `decision` は `approved`・`rejected`・`passed`〔`passed` は提案の見送り。種類 `plan` だけ。flywheel#1575〕）。緊急度は現行台帳と同じ日本語の値が正であり、別のコードを設けない。
- **未設定と空**: キーは省略しない。未設定の任意値は `null`、空の一覧は `[]`。
- **日時**: RFC 3339・UTC・ミリ秒固定（`2026-09-21T08:30:00.123Z`）。文字列の辞書順が時刻順に一致する。
- **版**: `version` は整数。
- **文字**: UTF-8・非 ASCII をエスケープしない・HTML エスケープしない・末尾に改行 1 つ。
- `--json` なしの出力は人間向けで、形式の安定を保証しない。機械は `--json` を使う。
  - ただし `show` の `--json` なしの出力も、計画の全版の本文と保留への回答を含める（受入基準 17〔`show` が計画の全版・保留の記録を出力する〕と 35〔以前の版の本文も `show` で読める〕はテキスト出力にも適用する【決定 2026-09-23（オーナー）】。#31）。
- 各コマンド固有のフィールドは、この規約に従って後続チケットが追記する。本チケット（#5）が追加した成功出力は無い（スタブのみ。`--help` はテキスト）。
- 以下の小見出しは §IF / API の全コマンドを覆う。小見出しの形（最上位のキーと、`challenge`・`plan`・`approval`・`hold`・`operation`・`activity` の要素のキー）と実際の `--json` の出力の一致は、`internal/cli/jsondoc_test.go` のテストが全コマンドの成功経路で照合する（#15）。形を変えるときは、この節と実装を同じ変更で直す。

##### `init`（#7 で追加）

| フィールド | 型 | 内容 |
|---|---|---|
| `workspace` | string | ワークスペースの絶対パス（`--workspace` → `FLYWHEEL_WORKSPACE` → カレントディレクトリの順で決めた対象のディレクトリ） |
| `store_path` | string | ストアファイル（`<workspace>/.flywheel/flywheel.db`）の絶対パス |
| `created` | bool | この呼び出しでストアを新規作成したか（`false` は冪等な再実行） |

##### `create`・`edit`（#9 で追加）

`{"challenge": {…}}`。`show`・`list` も同じ課題の形を使う（下記 `challenge` オブジェクトの表）。

| フィールド | 型 | 内容 |
|---|---|---|
| `id` | string | `"C-<n>"` |
| `title` | string | タイトル |
| `description` | string | 説明 |
| `done_criteria` | string | 完了条件 |
| `urgency` | string \| null | `高\|中\|低`。未設定は `null` |
| `priority` | string \| null | `P0\|P1\|P2\|P3\|P4`。`classify` が設定し、分類した後は `priority` で変える（flywheel#1726）。未設定は `null` |
| `status` | string | 状態コード |
| `status_label` | string | 状態の表示名 |
| `version` | integer | 版 |
| `reporter` | string | 起票者（OS のログインユーザー名） |
| `created_at` | string | RFC3339・UTC・ミリ秒固定 |
| `updated_at` | string | RFC3339・UTC・ミリ秒固定 |

##### `show`

`{"challenge": {…}, "plans": [...], "approvals": [...], "holds": [...], "direct_completions": [...], "goals": [...], "operations": [...], "source_binding": {…}, "source_children": [...]}`。`challenge` は上表と同じ形。`source_binding` は下表と同じ形（一覧ではなく単一のオブジェクト。対応の無い課題は `null`。#56 で追加）。

| 一覧 | 要素の形 |
|---|---|
| `plans` | `{"version", "body", "brief", "created_at", "spec", "tasks", "topics"}`（`brief` は計画の承認の本文 `{"what", "why"}` で、core の検査を通ったものだけ。書かれていない・検査に外れた・構造化していない計画では `null`。`tasks` は版ごとの計画のタスク `[{"id", "key", "title", "depends_on", "planned_flow", "flow_reason", "budget_impl_usd", "budget_review_usd", "status"}]`（計画に書かれた順。無ければ `[]`。`id` と `depends_on` の要素は同じ種類の値で、承認の前の版は計画の中の識別子〔`key` と同じ〕、承認の後の版はタスクの ID `"T-<n>"`。`planned_flow`・`flow_reason`・枠・`status` は無ければ `null`。`status` は承認の後の版だけ）。`spec` は J2 の構造化した出力で無ければ `null`。`topics` は計画の論点と論点ごとの回答で `[{"title", "decision", "questions": [{"number", "question", "options", "recommended", "answer"}]}]`、無ければ `[]`〔PR #1613〕） |
| `approvals` | `{"id", "kind", "decision", "operation_id", "target_version", "actor", "channel", "verification", "reason", "decided_at", "merge_in_verified_head", "superseded_at", "superseded_reason", "superseded_by"}`（`operation_id`・`reason` は `null` 可。`id` は承認の行の ID `"AP-<n>"`。`merge_in_verified_head` は release を「検証の head から既定ブランチを取り込んだだけ」と判定して承認したときの検証の head、`superseded_at`・`superseded_reason`・`superseded_by` は完了確認が本番反映のやり直しで置き換えられた日時・理由・置き換えた次の完了確認の ID。有効な承認と、これらに当てはまらない承認は `null`。M4.5 §本番反映の立て直し・#485） |
| `holds` | `{"question", "from_status", "from_status_label", "kind", "raised_at", "answer", "answered_at", "answered_by", "closed_at", "replan"}`（`answer`・`answered_at`・`answered_by` は未回答なら `null`。`closed_at` は保留を回答なしで閉じた時刻〔課題の取り下げ〔M4.5〕と、親が直接行った作業の完了の記録〔T17。#452〕〕で、閉じていなければ `null`。`kind` は保留の種類 `human`\|`parent_direct`。`replan` は回答に「範囲が変わる」印〔`answer --replan`。§範囲が変わる回答〕が付いたかの真偽で、未回答と印の無い回答は `false`） |
| `direct_completions` | `{"artifacts", "note", "created_at"}`（親が直接行った完了の記録。古い順で、無ければ `[]`。`artifacts` は成果物の参照の文字列の配列〔1 件以上〕、`note` は短い説明で無ければ `null`。1 件以上あることが「親が直接行った」印。#452） |
| `goals` | `goal list` の要素と同じ形（その課題に付いた目標を、目標の番号の昇順で。取り下げた目標も含む。無ければ `[]`。付ける・外すは `goal link`・`goal unlink`。画面の API の課題の一覧の各要素にも同じ `goals` が付く） |
| `operations` | `{"id", "challenge_id", "kind", "summary", "ref", "state", "version", "created_at"}`（`id`・`challenge_id` は `"OP-<n>"`・`"C-<n>"`。`ref` は `null` 可） |
| `source_binding` | `{"source_id", "external_key", "url", "fingerprint", "upstream_state", "policy_state", "comments_count", "upstream_updated_at", "read_comments_count", "read_upstream_updated_at", "created_at", "updated_at"}`（対応の無い課題では `source_binding` 自体が `null`。`comments_count`・`upstream_updated_at`・`read_comments_count`・`read_upstream_updated_at` は #72（上流の更新の観測と既読）が追加。`upstream_updated_at`・`read_upstream_updated_at` は未設定なら `null`） |
| `source_children` | `{"external_key", "title", "url", "upstream_state", "parent_external_key"}`（その課題の取り込み元の子を、記録した順に全部。無ければ `[]`。`upstream_state` は `open`\|`closed`\|`missing`、`parent_external_key` は直の親の識別。タスクとの対応は、`tasks[]` の `source_key`〔対応する子の `external_key` か `null`〕で読む。S2b。決まりの正は [core-redesign.md](core-redesign.md)） |

#9 は `plans`・`approvals`・`holds`・`operations` への書き込み操作を持たないため、これらは常に読み取り専用だった（#10 で `plans`・`holds` への書き込みが入った。#12 で `approvals` への書き込みと `holds` の `answer`・`answered_at`・`answered_by` の記録が入った。#13 で `operations` への書き込み（`op add`）と、完了確認による `release` の一括承認（D12）が入った）。`source_binding` は #56（M2）が GitHub Issue から取り込んだ課題に対して作る（`create` で作った課題・スキーマ版 1 から上げたストアの既存の課題は `null`）。

##### `goal list`

`{"goals": [{…}, ...]}`。要素は `{"id", "statement", "due_date", "status", "created_at", "updated_at", "withdraw_reason", "withdrawn_at"}`（`id` は `"G-<n>"`、`due_date` は `YYYY-MM-DD` か `null`、`status` は `active`\|`withdrawn`、`withdraw_reason`・`withdrawn_at` は取り下げていなければ `null`）。`--status`（既定は `active`）は状態で絞る。

##### `goal add`・`goal edit`・`goal withdraw`

`{"goal": {…}}`。要素は `goal list` の要素と同じ形で、変えた後の状態。

##### `settings set`

`{"changed": [...], "commit": {"outcome", "commit", "detail"}, "version"}`。`changed` は書き換えた `.flywheel/agent.json` のキー（`auto_cycle`・`cycle_budget_usd`・`max_run_budget_usd`・`max_parallel_runs`・大きさごとの枠 `size_budgets_usd.<S|M|L>.<impl|review>`。値が同じなら `[]` で、何も書かない）。`commit.outcome` は `committed`\|`unchanged`\|`not_git`\|`ignored`\|`failed`（`failed` でも書き換えは残る）、`commit.commit`・`commit.detail` は無ければ `null`。`version` は書いた後の中身の版。画面の `POST …/settings` も同じ形を返す。

##### `settings set --flow`（計画で使うフローの選択。[plan-flow-selection.md](plan-flow-selection.md)）

`{"after": [...], "before": [...], "changed": [...], "commit": {"outcome", "commit", "detail"}, "notices": [...], "version"}`。`before`・`after` は変更の前後の選択（フローの内部の名前の配列。標準の実装・重い実装・自作・宣言の操作が指すフローの順）、`changed` は書き換えたときだけ `["connectors.json"]`（選択が変わらなければ `[]` で、何も書かず作業ログも残さない）、`notices` は選ぶ時点の知らせ（1 つだけ選ぶ・重い実装を外す・いつから効くか・選択中の壊れたフロー・委譲先ごとの食い違い）、`version` は書いた後の `.flywheel/connectors.json` の版。`commit` は `settings set` と同じ形。

##### `connectors add-flow-operation`

`{"commit": {"outcome", "commit", "detail"}, "connector", "flow", "operation", "version"}`。`connector`・`operation`・`flow` は足した操作の委譲先の ID・操作の ID・フローの内部の名前、`version` は書いた後の宣言の版。`commit` は `settings set` と同じ形（`failed` でも書いた宣言は残る）。

##### 宣言の操作のキー `plan`（計画で使うフローの選択。[plan-flow-selection.md](plan-flow-selection.md)）

`connectors.json` の操作に、任意の真偽値 `plan` を書ける。省略は `true`（計画の候補）。`false` は「新しい計画の候補にしない」で、操作は宣言に残るので、承認済みの計画・未着手のタスク・個別の付け替え（`flywheel task set-flow`）はこの操作で始められる。`form: flow` の委譲先の操作だけが書け、真偽値以外と、`form: flow` 以外の委譲先の `plan` は宣言の誤り（`config_invalid`）。`form: flow` の委譲先が操作を持つのに全部 `plan: false` のときも `config_invalid`（操作が 0 件の宣言はこれまでどおり読める）。計画を作る判断（J2）の入力は `plan: false` の操作を出さず、新しい出力（計画・作り直し・タスクの追加）がその操作を書いたときは、宣言に無い操作と同じく不正な出力にする。承認済みの計画の検査し直しと、回答待ちのタスクの追加の検査し直しは、宣言に操作が在ることだけを見る。

##### `goal link`・`goal unlink`

`{"attached": true|false, "challenge_id": "C-<n>", "goal_id": "G-<n>"}`（付けたら `true`、外したら `false`）。課題の目標は `show` の `goals`（`goal list` の要素と同じ形。目標の番号の昇順。取り下げた目標も含む。無ければ `[]`）で読む。

##### `list`

`{"challenges": [{…}, ...]}`。要素は `challenge`（上表）と同じ形。

##### `classify`・`submit`・`verify`・`hold`（#10 で追加）

`{"challenge": {…}}`。`challenge` は上表（`create`・`edit`）と同じ形。

##### `complete-direct`（#452 で追加）

`{"challenge": {…}, "direct_completion": {"artifacts", "note", "created_at"}}`。`challenge` は上表と同じ形、`direct_completion` は `show` の `direct_completions` の要素と同じ形。

##### `task mark-done`

`{"task": {…}}`。`task` は `show` の `tasks` の要素と同じ形。

##### `plan`（#10 で追加）

`{"challenge": {…}, "plan": {"version", "body", "created_at"}}`。`challenge` は上表と同じ形、`plan` は `{"version", "body", "created_at"}` の 3 つだけ（`show` の `plans` の要素が持つ `spec`・`topics` は持たない）。

##### `log`

`{"activities": [{…}, ...]}`。

| フィールド | 型 | 内容 |
|---|---|---|
| `at` | string | RFC3339・UTC・ミリ秒固定 |
| `actor` | string | 実行した OS のログインユーザー名 |
| `channel` | string | 経路（`cli`） |
| `verification` | string | 本人確認の方式（本人確認の無い操作は `none`） |
| `entity` | string | `challenge`\|`operation`\|`cycle`\|`task`\|`followup`\|`task_addition`\|`goal`\|`settings`（`settings` は設定の変更の記録で、`action` は `settings_edit`、`entity_id` は `"agent.json"`、`before`・`after` は書き換えたキーと値）（`connectors` は宣言 `connectors.json` への操作の追記の記録で、`action` は `connector_operation_add`、`entity_id` は `"connectors.json"`、`before` は null、`after` は `connector`・`operation`・`flow`（`--relayed` のときは `relay_session`・`relay_quote` も））（`flow` は画面の複製の API が行うフローの複製の記録で、`action` は `flow_copy`、`entity_id` は `".flywheel/flows"`、`before` は null、`after` は `from`（実際に複製した元の内部の名前。主の AI が codex のとき、頼んだ `ticket` は `ticket-codex`）・`to`（新しい内部の名前）・`display_name`・`prompts_copied`、`from` が頼んだ名前と違うときだけ `requested`（頼んだ名前）。経路は `ui`）（`goal` は目標の足す・直す・取り下げるの記録で、`action` は `goal_add`・`goal_edit`・`goal_withdraw`。課題に目標を付ける・外すは `entity=challenge` で `goal_attach`・`goal_detach`（`before` は null、`after` は `goal_id`）。`after` の形は [目標の記録](goal.md)）（`followup` は core の見直し S2b で追加。フォローアップの作成・済み・捨てた・課題に上げた記録。flywheel#1669 でフォローアップを外したので、いまは書かず、過去の記録にだけ残る。`action` は `create`・`followup_done`・`followup_drop`・`followup_promote`。タスクとして上げたときの `followup_promote` の `after` は `task_addition_id`・`challenge_id`。足したときの `followup_promote` の `after` は `promoted_task_id`・`task_addition_id`（`promoted_challenge_id` は変えない）。そのとき `task_addition` の `create` の `after` は、`challenge_id`・`origin`・`state` に `followup_id`・`budget_impl_usd`・`budget_review_usd` が付き、出どころのタスクがあれば `origin_task_id` も付く）（`task` は core の見直し S2a で追加。タスクの作成と状態の変化のエントリで、`action` は `create` と `task_status`。[core-redesign.md](core-redesign.md)）（`operation` は #13 で追加。不可逆操作の登録・単独の承認・差し戻し・D12 の一括承認のエントリ。`cycle` は M5 S1 で追加。`cycle` の `backup` の段の結果のエントリで、`action` は `backup` だけ。`after` は `outcome`・`commit`・`archive`〔ストアの控えの絶対パス。作らなかったときは null。M5 S5〕・`detail`）（`task_addition` は区切り S4c-1 で追加した。足す依頼の作成・状態の変化・足したタスクの記録で、`action` は `create`・`state`・`add_tasks`） |
| `entity_id` | string | `entity` が `challenge` なら `"C-<n>"`、`operation` なら `"OP-<n>"`、`task_addition` なら `"TA-<n>"`、`cycle` なら `"Y-<n>"`、`task` なら `"T-<n>"`、`followup` なら `"F-<n>"`、`goal` なら `"G-<n>"` |
| `action` | string | `create`\|`edit`\|`classify`\|`plan`\|`submit`\|`verify_met`\|`verify_not_met`\|`verify_uncertain`\|`hold`\|`complete_direct`\|`approve`\|`approve_hold_release`\|`reject`\|`pass`\|`priority`\|`answer`\|`op_add`\|`op_approve`\|`op_reject`\|`op_close`\|`reopen_for_release`\|`answer_plan`\|`supervisor_resolve`\|`task_status`\|`task_flow`\|`integration_ref_set`\|`conflict_fix_passed`\|`backup`\|`supervise`\|`followup_done`\|`followup_drop`\|`followup_promote`\|`goal_add`\|`goal_edit`\|`goal_withdraw`\|`budget_limit`\|`state`\|`add_tasks`\|`spec_draft_cleanup_failed`\|`spec_draft_requested`\|`spec_draft_done`\|`spec_draft_skipped`\|`spec_draft_unhold`\|`flow_definition_unhold`\|`provisional_correct`\|`slice_split_requested`\|`task_complete`\|`completion_brief_discarded`\|`hold_edit`\|`survey`（`survey` は `entity=challenge` のときだけで、完了の承認のアンケートの答えを足した・変えた記録〔[before-start-evaluation.md](before-start-evaluation.md)「1. アンケート」〕。`before` は変える前の `answer`・`reason`〔初めて答えたときは無し〕、`after` は `answer`・`reason`で、課題の版は含めない。前と同じ組を送り直したときは記録しない）（`hold_edit` は `entity=challenge` のときだけで、開いている保留の問いの文・選択肢の説明を書き換えた記録。`before` は書き換えた項目の前の値〔`question`・`option_descriptions`〕、`after` は書き換えた項目の後の値と、保留の識別 `hold_id`〔`H-<番号>`〕に、`version`〔課題の版を進める遷移から呼ぶため〕・`reissued_on_answer`〔上限を超える足す依頼の保留への回答で、問いを出し直したとき `true`〕が付く。対話で受けた記録は `relay_session`・`relay_quote` も）（`priority` は `entity=challenge` のときだけで、分類した後の課題の優先度を変えた記録〔flywheel#1726〕。`before` は `priority`〔前の値。無ければ null〕、`after` は `priority`・`version`〔対話で受けた記録は `relay_session`・`relay_quote` も〕）（`completion_brief_discarded` は `entity=challenge` のときだけで、完了の検証が書いた完了確認の本文を使えず捨てた記録。`after` は `reason`。[達成の確認の出力](m3-invoker-delegation.md)）（`task_complete` は `entity=task` のときだけで、引き取り中のタスクを成果物の PR つきで済みにした記録。`after` は `pr`。あわせて、失敗の保留への回答（`entity=challenge` の `answer`）は、やめたタスクを `cancelled_task`、引き取ったタスクを `taken_over_task` として `after` に載せ、最後のタスクを済みにして課題を検証へ進めた `submit` は `completed_task` を `after` に載せる（flywheel#1430））（`followup_*` は core の見直し S2b で追加し、`entity=followup` のときだけ使う。`after` は `followup_done` が `status`・`note`、`followup_drop` が `status`・`reason`〔対話で受けた記録は `relay_session`・`relay_quote` も〕、`followup_promote` が上げた先の課題 `promoted_challenge_id`（タスクとして上げたときは `task_addition_id`・`challenge_id`。上げた足す依頼でタスクを足したときは、`before` が `promoted_task_id`〔null か前の値〕、`after` が `promoted_task_id`・`task_addition_id`）〔対話で受けた記録は `relay_session`・`relay_quote` も〕。`entity=followup` の `create` はフォローアップを書いた記録）（`answer_plan`・`task_status` は core の見直し S2a で追加した。`answer_plan` は `entity=challenge` のときだけで、計画の問いへの答えの記録〔T19 を含む。`after` は `version` と、答えた問いの番号と答え〔`answers`〕、分類済へ戻るときは `status`〕。`task_status` は `entity=task` のときだけで、タスクの状態の変化の記録〔`after` は `status`〕。`entity=task` の `create` はタスクの作成の記録）（`integration_ref_set` は区切り S3b の #905 で追加した。`entity=challenge` のときだけで、統合先を使う課題の、統合先の識別〔`challenge.integration_ref`〕を初めて記録した記録。`after` は `integration_ref`、`before` は null。課題の版は上げない）（`conflict_fix_passed` は区切り S3c で追加した。宛先（統合先か反映先）が動いてコンフリクトを直した中身を、J5 が差分で確かめて通した記録。`entity` は、統合先宛てならタスク、反映先宛てなら反映の操作。`before` は `{"ref": 通す前の中身}`、`after` は `{"ref": 通した中身, "files": 直したファイルの名前の配列, "run_id": 確かめの実行の ID}` で、`version` を含まない。通した履歴は表を足さず、この記録から読む）（`supervise` は区切り S4b-2 で追加した。`entity=challenge` のときだけで、スーパーバイザーの対処（想定外の止まりへの手）の記録〔経路は `invoker`〕。`after` は対処の ID〔`action_id`〕・止まり方〔`stop_kind`〕・結果〔`result`〕と、手〔`hand`。判断できなかったときは無い〕・保留の ID〔`hold_id`。保留に対する対処のとき〕・断った理由〔`reject_reason`。結果が断ったとき〕で、`version` を含まない）（`budget_limit`・`state`・`add_tasks` は区切り S4c-1 で追加した。`budget_limit` は `entity=challenge` のときだけで、課題の上限を書いた記録。`before` は `{"limit_usd": 前の額}`、`after` は `limit_usd`（後の額）と、本人確認の方式 `verification`〔見込みが上限を超えて上限を見込みまで上げたとき、`--limit`、足す依頼の保留への回答で上限を上げたとき〕で、`version` を含まない。`state` は `entity=task_addition` のときだけで、足す依頼の状態の変化の記録〔`before` は `{"state": 前の状態}`、`after` は `{"state": 後の状態}`。計画の作り直しの承認で開いている足す依頼を取り替え〔`superseded`〕にしたときも同じ形〕。`add_tasks` は `entity=task_addition` のときだけで、足す依頼でタスクを足した記録〔`before` は null、`after` は `task_addition_id`・`task_ids`・`total_after_usd`・`limit_usd`〕。`entity=task_addition` の `create` は足す依頼の作成の記録〔`before` は null、`after` は `challenge_id`・`origin`・`state`・`origin_task_id`〕で、足す依頼は版を持たないため `after` に `version` を含まない。足す依頼の保留への回答で上限を上げたときと `--limit` の承認は、`entity=challenge` の `approve` も記録する〔`before` は `{"limit_usd": 前の額}`、`after` は `approval_kind`〔`budget`〕・`decision`・`target_version`・`limit_usd`〔対話で受けた記録は `relay_session`・`relay_quote` も〕で、`version` を含まない〕）（`backup` は M5 S1 で追加し、`entity=cycle` のときだけ使う。`op_add`・`approve_hold_release` は #13 で追加。`op_approve`・`op_reject` は #39 で追加。`op_add` は `entity=operation`（不可逆操作自身の登録）と `entity=challenge`（`op add` が課題の版を1つ上げたことの記録。#39）の両方で使う。`op_approve`・`op_reject` は `entity=challenge` のときだけ（`<OP-ID>` への approve／reject が課題の版を1つ上げたことの記録。#39。同じ `entity=challenge` の `approve`／`reject`〔課題そのものの承認・差し戻し。`approval_kind` を持つ〕と紛れないための別語彙）。`action` の意味と `after` の形は `entity` との組で決まり、同じ `entity` の中で 1 つの `action` に 2 つの意味を持たせない（#39）。`approve_hold_release` は `entity=challenge` のときだけ〔`approve <C-ID> --hold-release`＝T14〕。`approve`・`reject` は `entity=challenge`・`entity=operation` の両方で使う。`op_close`・`reopen_for_release` は #485 で追加した。`op_close` は `entity=operation`〔不可逆操作を `closed` にした記録。`after` は `state`・`version`・`closed_reason`〕と `entity=challenge`〔承認待ちの release を閉じて課題の版を 1 つ上げた記録〕で使う。`reopen_for_release` は `entity=challenge` のときだけ〔T18。`after` は `status`・`version`・`reason`・`operation_id`・`new_operation_id`〕）（`spec_draft_cleanup_failed` は [要求から計画まで](request-to-plan.md) の S2a で追加した。`entity=challenge` のときだけで、終わった課題の仕様の下書きを消せなかった記録。`before` は null、`after` は下書きの場所 `path` と訳 `reason` で、`version` を含まない。課題の版は上げない。同じ区切りで足した `spec_draft_changed` は、委譲を起動しなかった理由〔`not_started[].reason`〕で、作業ログの `action` ではない）（`spec_draft_requested`・`spec_draft_done`・`spec_draft_skipped` は [委譲で仕様の下書きを作る](request-to-plan-s2b.md) の S2b-1 で追加した。いずれも `entity=challenge` のときだけで、`before` は null、`after` は `version` を含まない。`spec_draft_requested` は下書きづくりへ回すと決まった記録で、`after` は `path`・`base_path`・`repo`・`reason`。`spec_draft_done` は下書きづくりが済んだ記録で、`after` は `detail`〔フローで済んだ `flow`・オーナーが `proceed` で進めた `owner`〕・`spec_path`・`spec_base_path`〔持つときだけ〕。`spec_draft_skipped` は省いた記録で、`after` は `detail`〔`skip` の回答 `answer`・仕様の文書の場所を付けた `edit`〕）（`slice_split_requested` は [要求から計画まで](request-to-plan-s3.md) の S3a で追加した。`entity=challenge` のときだけで、分類の判断点が区切り 1 つに収まらないと見た課題の区切りを分けると決まった記録〔経路は `invoker`〕。`before` は null、`after` は `state`（`pending`）で、`version` を含まない）（`spec_draft_unhold` も S2b-1 で追加した。`entity=challenge` のときだけで、T21 の記録〔仕様の文書の場所を付けた `edit --spec` が、開いている下書きづくりの保留を回答なしで閉じた〕。`after` は `status`・`version` と、閉じた保留の `closed_holds`）（`flow_definition_unhold` はフローのカスタマイズ S1 で追加した。`entity=challenge` のときだけで、T22 の記録。`after` は `version`〔戻るときは `status`〕・閉じた保留の `closed_holds`・`closed_holds_reason`・`task_id`・`flow`・`definition_source`・`definition_sha256`） |
| `before` | object \| null | 変わった項目だけの JSON オブジェクト。`create`、`entity=operation` の `op_add`、`entity=challenge` の `op_add`・`op_approve`・`op_reject`（#39）、`entity=cycle`、`supervise` は常に `null`。**`before` には `version` を載せない**（H7 の「変わった項目」に版も含まれるが、変更前の版は `after` の `version` − 1 として求まるため。#39）。課題から一意に引ける単一の値（課題の列、現在の計画の版、現在の保留への回答）が未設定から値を得た場合（`classify` の `priority`、`edit` の `urgency`、`plan` の初回〔T3〕の `plan_version`、`answer` の `answer`）は、その項目のキーを `null` で載せる（#39。`priority`・`urgency` は元からこの形、`plan_version`・`answer` は #39 でそろえた）。一方、履歴として新しく積まれる行の内容（保留の `question`、承認の `approval_kind`・`decision`・`target_version`・`reason`、不可逆操作の登録内容）はこの規則の対象外（キー自体を持たない） |
| `after` | object \| null | 変わった項目だけの JSON オブジェクト。`create`・`op_add`（`entity=operation`）・`entity=cycle`・`entity=task`・`entity=followup`・`entity=goal`・`integration_ref_set`・`conflict_fix_passed`・`supervise` 以外は常に `version` を含む（`entity=followup`・`entity=goal` の `after` は版を持たない）（**例外: `conflict_fix_passed` の `after` は `ref`・`files`・`run_id` で、版〔`version`〕を含まない〔区切り S3c〕**）（**例外: `supervise` の `after` は上の `action` の欄に書いた項目で、版〔`version`〕を含まない〔区切り S4b-2〕**）（**例外: 区切り S4c-1 で追加した `entity=task_addition` の記録と、`entity=challenge` の `budget_limit`、上限を上げたときの `approve`〔`approval_kind=budget`〕の `after` は、版〔`version`〕を含まない**）（**例外: `integration_ref_set` の `after` は `integration_ref` だけで、版〔`version`〕を含まない。課題の版を上げない記録だから**）（**例外: `entity=task` の `after` は状態〔`status`〕を含み、版〔`version`〕を含まない。タスクは版を持たない**。core の見直し S2a）（`entity=cycle` の `after` は `version` を持たず、`outcome`・`commit`・`detail` を持つ）（`entity=operation` の `version` は不可逆操作自身の版）。状態が変わる遷移では `status`（T4 のように状態が変わらない遷移では含まない）、`classify`・`priority` は `priority`、`plan` は `plan_version`、保留に入る操作（`verify_uncertain`・`hold`）は `question` を含む、`entity=challenge` の `approve`・`approve_hold_release`・`reject` は `approval_kind`・`decision`・`target_version`（`reject` はさらに `reason`）を含む、`answer` は `answer` を含む、`entity=challenge` の `pass` は `priority`（`before` にも持つ）・`approval_kind`（`plan`）・`decision`（`passed`）・`target_version`・`reason`（無ければ null）・`upstream_updated_at`（見送った時点の取り込み元の Issue の更新日時。観測が無ければ null）を含む（対話で受けた記録は `relay_session`・`relay_quote` も）、`answer_plan` は `answers`（と、分類済へ戻るときは `status`）を含む、`entity=operation` の `op_add` は `operation_id`・`kind`・`summary`・`ref`・`state` を含む、`entity=operation` の `approve`・`reject` は `state`（`reject` はさらに `reason`）を含む、`entity=challenge` の `op_add`・`op_approve`・`op_reject`（#39）は `version` と、原因になった不可逆操作への参照 `operation_id` を含む |

`log [<C-ID>]` は、`<C-ID>` を指定した場合、その課題自身のエントリ（`entity=challenge`）に加え、その課題が持つ不可逆操作のエントリ（`entity=operation`。`operation.challenge_id` で従属する行）も古い順に含める（#13）。その課題のタスクのエントリ（`entity=task`。`task.challenge_id` で従属する行。core の見直し S2a）も、不可逆操作のエントリと同じ扱いで含める。その課題のフォローアップの過去のエントリ（`entity=followup`。core の見直し S2b で足し、flywheel#1669 で書かなくなった。表 `followup` を消したので、課題の指定では引けない）は含めない。その課題の足す依頼のエントリ（`entity=task_addition`。`task_addition.challenge_id` で従属する行。区切り S4c-1）も同じ扱いで含める。`<C-ID>` を省略した場合は全エンティティを対象にする。

`op add`（`entity=operation` の `op_add`）と `<OP-ID>` への単独の approve／reject（`entity=operation` の `approve`／`reject`）は、同じ操作で対象の課題の版も1つ上げる（親要件チケット #4 §アーキテクチャ決定）。この版の変化を作業ログに残すため、`entity=operation` のエントリと同じトランザクションで `entity=challenge` のエントリ（`action` は順に `op_add`・`op_approve`・`op_reject`）も記録する（#39。これが無いと `log <C-ID>` で課題のエントリの `version` が飛んで見え、仕様冒頭の「すべての変更を作業ログに残す」と食い違う）。一方、D12（完了確認〔T13〕による release の一括承認）で `entity=operation` に記録される `approve` は、その完了確認自身の `entity=challenge` の `approve` エントリが既に版の変化を記録しているため、release ごとの `entity=challenge` エントリは追加しない（二重記録の回避）。

##### `approve`・`reject`（#12 で追加。#13 で `<OP-ID>` を拡張）

`<C-ID>` を対象にした場合: `{"challenge": {…}, "approval": {…}}`。`challenge` は上表と同じ形、`approval` は `show` の `approvals` の要素と同じ形。完了確認（D12。`<C-ID>` が完了確認待ちの課題）は、同じ呼び出しで未承認の `release` を一括承認するが、この成功出力の `approval` は完了確認そのもの（`kind=completion`）だけを表す。一括承認された `release` ごとの承認は `show <C-ID>` の `approvals`（`kind=release`・`operation_id` つき）、または `log <C-ID>`（`entity=operation`・`action=approve`）で確認する。

`<OP-ID>` を対象にした場合（#13）: `{"operation": {…}, "approval": {…}}`。`operation` は `show` の `operations` の要素と同じ形、`approval` は `show` の `approvals` の要素と同じ形（`kind` は常に `release`）。`--hold-release` は `<OP-ID>` には指定できない（`usage_error`）。

##### `answer`（#12 で追加）

`{"challenge": {…}, "hold": {…}}`。`challenge` は上表と同じ形、`hold` は `show` の `holds` の要素と同じ形。

##### `op add`（#13 で追加）

`{"operation": {…}}`。`operation` は `show` の `operations` の要素と同じ形（`state` は常に `"pending"`・`version` は常に `1`）。

##### `status`（#14 で追加。`discrepancies` は #58 で追加）

`{"needs_human": {"challenges": [...], "operations": [...], "discrepancies": [...]}, "approved": {"operations": [...]}, "waiting_external": {"challenges": [...]}, "parent_agent": {"challenges": [...]}, "binary_commit": "...", "cycle_work": {"total": 0, "stages": {...}}, "ingestable": {"items": [...], "error": null}}`【仮定】。区分を最上位のキーで分け（#5 の規約。`waiting_external` は M3 が、`parent_agent` は #452 が、区分ではない `binary_commit`〔動いているバイナリのコミット〕は #593 が足した）、各区分の下に一覧を複数形の名前つきキーで置く（「人間の操作を待っているもの」は課題・不可逆操作・食い違いの 3 種類を含むため）。区分のキーに `awaiting_human` を使わないのは、状態のコード `awaiting_human`（対応待ち。この区分に入る 3 状態の 1 つ）と紛れるため。

| フィールド | 型 | 内容 |
|---|---|---|
| `needs_human.challenges` | array | 人間の操作を待っているもの: 計画の承認待ち・完了確認待ち・対応待ちの課題（対応待ちのうち、いま開いている保留の種類が `parent_direct` の課題は `parent_agent.challenges` へ分け、ここには含めない）。要素は `challenge`（上表と同じ形）に、出どころ `source` を足したもの（2026-12-07・#1552・PR #1623。`flywheel status --json` と画面の API の両方に出る。ほかの口の `challenge` には無い）。値は下の「待ちの行の出どころ `source`」 |
| `parent_agent.challenges` | array | 親のエージェントが動く番: 状態が対応待ちのまま、いま開いている保留の種類が `parent_direct` の課題（#452。オーナーが答える問いではない）。要素は `challenge`（上表と同じ形）。無ければ `[]` |
| `needs_human.operations` | array | 人間の操作を待っているもの: 未承認（`state=pending`）の不可逆操作。要素は `show` の `operations` の要素と同じ形 |
| `needs_human.discrepancies` | array | 完了していない課題のうち、上流の close・消失（`upstream_state` が `closed`／`missing`）、取り込み元のポリシーに合わなくなった（`policy_state` が `out_of_policy`）、または未読の更新がある（docs/features/m2-github-issue-ingest.md §上流の更新の観測と既読）もの。要素は下表と同じ形。`challenge_id` 昇順。食い違いの無いワークスペースでは `[]` |
| `approved.operations` | array | 承認済みの不可逆操作（`state=approved`）。要素は `show` の `operations` の要素と同じ形 |

| 一覧 | 要素の形 |
|---|---|
| `ingestable_item`（`ingestable.items` の要素＝取り込めるものの根） | `{"external_key", "number", "repo", "title", "url", "parent_external_key", "parent_challenge_id", "children"}`（`parent_external_key` は親が無ければ `null`、`parent_challenge_id` は親がすでに課題になっているときの課題の ID で、無ければ `null`） |
| `ingestable_child`（`ingestable.items[].children` の要素） | `{"external_key", "number", "title", "url", "parent_external_key"}` |
| `discrepancy`（`needs_human.discrepancies` の要素。1 列目は照合テストが読む要素の名前） | `{"challenge_id", "kinds", "stalled", "wait_started_at"}`（`stalled`・`wait_started_at` は下の「待ち始めた時刻と停滞中」。`kinds` は `upstream_closed`・`upstream_missing`・`out_of_policy`・`upstream_commented`・`upstream_updated` の空でない部分集合。この列挙の順。`upstream_commented`・`upstream_updated` は #72〔上流の更新の観測と既読〕が追加） |

#### 待ちの行の出どころ `source`（`needs_human.challenges` の各行。flywheel#1552）

`source` は `issue`（Issue から取り込んだ）・`chat`（対話の欄で頼んだ）・`followup`（「<元の課題>のフォローアップ」の課題。flywheel#1669 から。それまでは学びの判断点が起票した課題とフォローアップから上げた課題）・`improvement`（改修の提案から作った）・`split`（区切りを分ける回答で作った）・`manual`（このどれでもない）の 6 つの値の 1 つ。ストアには持たず、core の `DeriveChallengeSource` が、課題の出どころ・取り込み元の結び付き・要求の記録の出どころから、次の順で最初に当たるものに決める: 課題の出どころが取り込みなら `issue`、フォローアップ（`origin = followup`）なら `followup`、要求の記録の出どころが対話なら `chat`（後から Issue が結び付いても `chat`）、課題の出どころが改修の提案なら `improvement`、区切りの分けなら `split`、取り込み元の結び付きがあるか要求の記録の出どころが Issue なら `issue`、どれでもなければ `manual`。

#### 待ち始めた時刻と停滞中（`needs_human` の各行。flywheel#1556）

`needs_human` の各行（課題・不可逆な操作・食い違い・予算・分類・スロット）は、待ち始めた時刻 `wait_started_at`（ミリ秒・UTC の時刻、または `null`）と、停滞中か `stalled`（真偽）を持つ（課題・不可逆な操作の要素は共有の形に、値のあるときだけ足す〔`stalled` が偽なら省く〕）。**停滞中**は、あなた待ちが 24 時間以上続いていること（`StalledAfter`。境は core の 1 か所〔`internal/core/stalled.go`〕にあり、画面は表示だけ。ちょうど 24 時間は停滞中、23 時間 59 分は違う）。`wait_started_at` が `null` の行は停滞中にしない（`stalled` は偽）。「停止」とは別の語。件数・並びは変えない。

| 行の種類 | `wait_started_at` の出どころ |
|---|---|
| 課題（計画の承認待ち・完了確認待ち・対応待ち） | 作業ログ（`activity`、entity が課題）の状態の変化のうち、いまの状態へ入った最後の記録の `at`（差し戻し・保留が重なっても、最後に入った時刻）。記録の無い古い課題は課題の `updated_at` |
| 不可逆な操作（未承認） | 操作の `created_at` |
| 分類（`triage`） | 課題の作業ログの最後の記録の `at`（無ければ課題の `updated_at`。近似） |
| スロット（`needs_attention`） | `slot.attention_at`（`needs_attention` に入れるときに記録。移行 0058 より前から `needs_attention` の行は `null`） |
| 食い違い（`merged_unapproved`） | 対応する release の操作の `created_at` |
| 食い違い（上流の変更・閉じ・消え・ポリシー外・依存の輪など） | `null`。読むたびに取り込み元の情報から導いており、見つけた時刻の記録が無いため（記録するなら別の移行が要る） |
| 予算の枠切れ（`budget_exhausted`） | `null`。使った額から読むたびに導いており、枠が尽きた時刻の記録が無いため |

完了（`done`）の課題と差し戻し済み（`state=rejected`）の不可逆操作はどの一覧にも含めない。各一覧は `id` 昇順（`discrepancies` は `challenge_id` の昇順）。

最上位の `ingestable`（object）は取り込めるもの（S2b）で、`items`（array。要素は上表の `ingestable_item`）と `error`（string \| null）を持つ。`flywheel status` は常に読む。API の `GET …/status` は問い合わせに `ingestable=true` が付いたときだけ上流を読んで同じ形を返し、付いていないときは `null` で、上流の Issue の一覧を読まない（`cycle_work` は常に出る）。判定（開いている・取り込み元の方針に合う・課題になっていない・どの課題の子でもない）は `flywheel ingest <指定>` と同じ 1 つの関数で行う。親子は開いている Issue の一覧の親の識別だけで組み立て、直の親が取り込めるものに無い Issue（親の無いものを含む）を根に並べ、親が取り込めるものにある Issue はいちばん上の親の `children` に深さを問わず平らに入れる（取り込みが子として記録する範囲と同じ。16 段で打ち切り、親の記録の輪の中の Issue と 16 段たどっても根に着かない Issue は、どれも根に並べて互いを子孫にしない）。上流を読めなかった（一覧の取得の失敗・`self_assignees` を解決できない取り込み元・`gh` が無い）ときは `error` に理由を入れ、終了コードは 0 のまま（解決できない取り込み元の Issue は `items` に入れない）。`sources.json` が無いワークスペースでは `items` は `[]`・`error` は `null`。

##### `version`（#593 で追加）

ビルド情報が無いとき（`runtime/debug.ReadBuildInfo` が失敗する・vcs の設定が無い）の `commit`・`time` は文字列 `"unknown"`（`modified` は `false`）。

版の出どころ（2026-11-21 に改めた。#961）: `make build` は、flywheel 自身のリポジトリのコミット・時刻・未コミットの変更の有無をバイナリに刻み（`-ldflags -X`）、Go が自動で入れる VCS の情報は切る（`-buildvcs=false`）。刻印があればそれを使い、無いビルド（`make build` を通さない `go build`・`go install`）は `runtime/debug.ReadBuildInfo` の VCS の情報を使う。理由: 別のリポジトリの下に置いた作業ツリー（`.git` がファイル）では、Go の自動の VCS の情報が外側のリポジトリのコミットになる。`make build` が flywheel 自身のリポジトリの root で動いていないとき（展開した配布物など）は刻まず、`commit`・`time` は `"unknown"` になる。

| フィールド | 型 | 内容 |
|---|---|---|
| `commit` | string | ビルドのコミット。無ければ `"unknown"` |
| `time` | string | コミットの時刻。無ければ `"unknown"` |
| `modified` | boolean | 未コミットの変更つきのビルドか |
| `schema_version` | number | ストアのスキーマの版 |

テキスト表示は `commit:`（未コミットの変更つきは `+dirty` を付ける）・`time:`・`modified:`（`true` / `false`）・`schema_version:` の 4 行。

`status --json` の最上位にも `binary_commit`（string。動いているバイナリのコミットで、テキスト表示の先頭の行と同じ値＝未コミットの変更つきは `+dirty` 付き。ビルド情報が無ければ `"unknown"`）を置く（#593。API の `GET …/status` も同じ形）。

最上位の `cycle_work`（object）は、サイクルを回すと進むものの数え（API の `GET …/status` も同じで、取り込めるものの有無に関わらず出る）。`total`（number。`stages` の値の合計）と `stages`（`release`・`classify`・`plan`・`run`・`verify`・`learn`・`improve`・`cleanup` の件数。number）を持つ。LLM を呼ばず、上流を読まず、状態を変えない。各段が対象を選ぶ関数と同じ関数で数え、迷うときは多めに数える。`run` は、委譲の対象のうち起動しないと決まるもの（`plan_unavailable`・`no_tasks`・`integration_unavailable`・`upstream_closed`・`upstream_missing`・`out_of_policy`・`dependency`・`run_budget`）を除いた件数と、終わっていない契約の実行の本数（終わりを記録済みで、課題が分類済へ戻るまで取り込めない下書きづくりの実行は除く。[request-to-plan-s2b.md](request-to-plan-s2b.md)「実行が終わった後」）の合計（連続の失敗の上限 `failure_limit`・やり直しの上限 `rework_limit` に達した課題は数える。委譲の段が、その課題を保留にするため）。`improve` は判断点を呼ぶ条件を満たせば 1、満たさなければ 0。`cleanup` はサイクルの始めの片付けが閉じる対象の run の数。connectors.json が無ければ `release`・`plan`・`run`・`verify` は 0。

##### `ingest`（#54 で追加。取得・作成・更新の結線は #59）

`{"sources": [...]}`。docs/features/m2-github-issue-ingest.md §IF / API「`ingest` の JSON 出力」の形。

| 一覧 | 要素の形 |
|---|---|
| `sources`（`ingest` の最上位の一覧。要素の名前は `source`） | `{"id", "self_assignees_resolved", "repos"}` |
| `repos`（`source` の一覧。要素の名前は `repo`） | `{"repo", "error", "items", "excluded"}` |
| `items`（`repo` の一覧。要素の名前は `item`） | `{"external_key", "challenge_id", "result", "upstream_state", "policy_state", "comments_count", "upstream_updated_at", "unread", "error"}`（`comments_count`・`upstream_updated_at`・`unread` は #72〔上流の更新の観測と既読〕が追加） |

- `result` は `created`\|`updated`\|`unchanged`\|`skipped_done`\|`fingerprint_unknown_version`\|`failed` の閉集合（`core.IngestOutcomeValues()` と同じ順）。
- `items` は課題を作った・対応のある Issue を並べる（ほかに入るのは、追従の書き込みに失敗した取り込み元の子の `failed` の要素だけ。下の `error`（`item` の要素）の項。S2b）。ポリシーに合わない新しい Issue は `excluded` の件数だけに数える。
- `error`（`repo` の要素）は一覧の取得の失敗の要約。成功なら `null`。一覧の取得に失敗したリポジトリの `items` は `[]`・`excluded` は `0`。
- `error`（`item` の要素）は、その要素の反映が失敗した（`result` が `failed`）ことの要約。一覧の取得後・1件の取得（close の確かめ）・書き込みの反映のいずれの失敗も含みうる。成功なら `null`。 記録した取り込み元の子（S2b。`show` の `source_children`）の追従で、ストアへの書き込みに失敗したときも、その子の `external_key` を持つ `failed` の要素が `items` に入る（課題の要素ではないので `challenge_id`・`upstream_state`・`policy_state` は `null`。`error` は「取り込み元の子の追従に失敗: 」で始まるので、課題の対応の失敗と見分けられる）。うまく追従できた子は `items` に入れない。
- `challenge_id`・`upstream_state`・`policy_state` は、(1) 新規作成の反映が失敗した場合、(2) 対応（`source_binding`）のある Issue の冪等な更新の反映自体が失敗した場合、(3) close の確かめ（1 件の取得）自体は成功したが、その後の反映（書き込みトランザクションでの読み直し・更新）が失敗した場合、のいずれでも `null` になる（既知の対応の情報を積まずに `failed` を返す実装になっている）。`null` にならないのは、close の確かめの **1 件の取得**（`GetIssue`）自体が失敗した場合だけで、この場合は読み直した対応の値をそのまま出力する。
- `comments_count`・`upstream_updated_at`・`unread`（docs/features/m2-github-issue-ingest.md §上流の更新の観測と既読）は反映後の観測値・未読の更新の種類。上の3つ（`challenge_id`・`upstream_state`・`policy_state`）が `null` になる場合（対応の情報を積まずに `failed` を返す実装）は、`comments_count`・`upstream_updated_at` も同じく「不明」を表すため `null` になる（#5 の規約「未設定の任意値は `null`」。実装チケットの仮定）。`unread` はこの場合も「空の一覧は `[]`」の規則どおり `[]` のまま（他の一覧フィールドと同じ扱い）。`upstream_updated_at` は、上記以外にも `0003` の前に作られ、まだ観測していない対応では `null`。`unread` は `upstream_commented`\|`upstream_updated` の部分集合（`status` の `kinds` と同じ判定。無ければ `[]`）。

##### `mark-read`（#72で追加）

docs/features/m2-github-issue-ingest.md §IF / API「`mark-read` の `--json`」の形。

| フィールド | 型 | 内容 |
|---|---|---|
| `challenge_id` | string | `"C-<n>"` |
| `changed` | bool | 読んだ時点の値を変えたか（読んだ時点の値が観測値とすべて同じなら `false`。コメントの削除で件数が減っただけの課題も値をそろえて `true`） |
| `source_binding` | object | 操作後の `show` の `source_binding` と同じ形 |

## 非機能要件

- **配布**: `CGO_ENABLED=0` でビルドできる単一バイナリ（D14）。動作環境は **macOS と Linux**【決定 2026-09-21 A2（オーナー）】。受入基準はどちらの OS でも同じく成り立たなければならない。Windows は対象外。
- **セキュリティ**: Claude Code の Bash ツールから、通常の道具立てで承認・差し戻し・回答に到達できない（設計書 §9）。同じユーザーのプロセスによる意図的な回避（疑似端末の作成など）は防御の対象外とし、その限界を仕様と作業ログの両方から読めるようにする（§クリティカル設計決定 1）。
- **LLM とネットワーク**: M1 は LLM を呼ばず、ネットワークへ接続しない。
- **並行性**: 人間の CLI・対話セッションの Claude が実行する CLI・将来の server が同じストアを同時に開いても、ストアが壊れず、変更が失われない。ストアはローカルのファイルシステムに置く（ネットワークファイルシステムは非対応）。

## 技術的な制約・方針

- 使用技術: Go（core・CLI）【決定 D14】。SQLite は C コンパイラ不要の実装（`modernc.org/sqlite`【決定 2026-09-21 PD1（親）・§クリティカル設計決定 2】）。
- 変更対象: 新規（リポジトリにコードは無い）。`CLAUDE.md` は S1 の最初のチケットの後に `/init-project` で生成する（本仕様の範囲外）。
- 既存コードとの関係: 旧 2 repo のコードは持ち込まない（設計書 §15）。claude-harness の runtime ともコードを共有しない（D14）。

### Go のモジュール構成【仮定】

CLI は本体の公開機能を呼び、遷移の可否・承認・作業ログは本体が管理する（P2・P4）。配布の容易さと依存の少なさを維持する。具体的なパッケージ構成は実装に委ねる。

### 品質ゲート【仮定】

| ゲート | コマンド | 通過条件 |
|---|---|---|
| 整形 | `gofmt -l .` | 出力が空 |
| 静的検査 | `go vet ./...` | 終了コード 0 |
| lint | `golangci-lint run`（設定ファイル `.golangci.yml` をリポジトリに置き、版を固定する） | 終了コード 0 |
| テスト | `go test -race ./...` | 終了コード 0 |
| ビルド | `CGO_ENABLED=0 go build ./cmd/flywheel` | 終了コード 0 |

- 5 つをまとめて実行する入口を 1 つ置く（例: `make check`）。`/init-project` で生成する `CLAUDE.md` にこの入口を書く。
- **core のテストは実ストア（`t.TempDir()` の SQLite）で行い、ストアをモックしない**（設計書 §15）。
- 本人確認のテストは、疑似端末を割り当てた子プロセスとして CLI を起動して行う（端末がある場合）と、標準入力をパイプにして起動して行う（端末がない場合）。
- **PR ごとの CI（GitHub Actions で上の品質ゲートを実行）を S1 の最初のチケットで入れる**【決定 2026-09-21 PD3（親）】。品質ゲートは macOS と Linux の両方で回す（A2）。ランナーの構成は実装チケットで決める【仮定】。ワークフローの実行（`gh workflow`）はリポジトリの ask 設定のまま。
  - 注記: `.github/workflows/*` を含む push は、gh の OAuth トークンに `workflow` スコープが無いと HTTPS で拒否される（親の運用実績・2026-07 時点・環境依存）。実装チケットには、代替手段として **SSH の remote で push する**ことを書く。

### 現行から引き継ぐ振る舞い

現行スクリプトのテスト（claude-flywheel 0.29.0＝`75bf13f`）が固定している振る舞いのうち、M1 に関係するものの対応。

| 現行（テスト） | 固定している振る舞い | M1 での扱い |
|---|---|---|
| `validate-artifact`（#151） | 状態名は前後の空白だけを除いて語彙と完全一致させる。`計画の承認待ち（未分類 → … → 完了）` や `レビュー待ち` は拒否 | 状態名の指定（`list --status` など）は語彙のコードか表示名と完全一致だけを受け付ける |
| `validate-artifact` | 語彙ファイルの欠落・空・重複は fail-closed（exit 2） | 語彙は実装に埋め込むため該当する失敗は起きない。代わりに語彙と遷移表の閉包をテストで検査する（受入基準） |
| `ledger-index` T7・T10 | 語彙と他の列挙（遷移列・スキーマの enum）を双方向で照合 | 語彙の正本をコードの 1 箇所に置き、遷移表・表示名・エラーコードとの閉包をテストで検査する |
| `pause-for-set-approval` | 語彙に `昇格`・`一時停止` を足さない | 本番反映は状態を足さず、不可逆操作として別に持つ（§決定事項の記録 H2） |
| `migrate-workspace` | 2 回目の適用はバイト一致・失敗時に途中状態を残さない | `init` の冪等・マイグレーションの原子性 |
| `migrate-workspace` | 機械は承認（`[x]`）を書かない・消さない | 承認を作るのは本人確認つきの操作だけ。`init`・マイグレーションは承認を作らない |
| `cycle-commit` | 変更が無ければ空のコミットを作らない | 値が変わらない操作は作業ログを残さない |
| `log-run-event` | 呼び出し側の誤り（不正な名前・値の欠落）は何も書かずに exit 2 | 使い方の誤りは何も書かずに終了コード 2（`usage_error`） |
| `noop-check` ほか | 判定できないときは安全側に倒す | ストアを読めない・版が新しいときは変更せずに終了コード 2 |
| 承認の無効化（台帳の規約） | 差し戻し後に書き換えた計画の `[x]` はリセット。保留に入ると回答を消す | 承認は対象の版に束ねる。改訂された計画に古い承認は効かない。新しい保留に古い回答は効かない |
| 各スクリプトの終了コード | 0 成功／1 違反／2 判定不能 | 0／1／2 の 3 値（上記 CLI 共通。CLI 共通の 3 = 途中終了は利用上限で終わったサイクルだけのもので、スクリプトの判定には使わない〔オーナーの決定 2026-12-03・#1398〕） |
| `ledger-deps` | 存在しない ID・自己参照・循環は着手不可（fail-closed） | S2（依存関係） |
| `log-run-event check` | 未終了の `*_start` の検出 | 対象外（実行記録は M3） |

## クリティカル設計決定

> 2026-09-21 に確定した。安全性のトレードオフを含む項目（1 の H8〜H10）はオーナーが決めた。後続の実装はここに従い、独自に逸脱しない。

### 1. 承認の本人確認と、経路の拡張性（セキュリティ）

- **採用案**【決定 2026-09-21: 登録簿方式と成立条件 1〜2・確認の読み取り方は親、H9・H10 はオーナー】:
  - core は承認を「**要求（対象・期待する版・決定・理由）**」と「**経路（channel）**」「**本人確認の方式（verification）**」の組で受け取る。core は**許可した（経路, 方式）の組の登録簿**を持ち、登録簿に無い組の要求を `verification_rejected` で拒否する。M1 の登録簿は `(cli, tty_confirm)` の 1 組だけ（M4 の `(ui, none)` の行は、計画の承認と保留を外した完了確認〔T13。未承認の `release` を同時に承認する〕・本番反映の保留つきの完了確認〔T14〕・課題の差し戻し〔計画の却下 T6 と完了の差し戻し T15。2026-12-07・flywheel#1574・PR #1631〕・選ぶだけの回答・目標を足す／直す／取り下げる操作〔2026-12-07・#1579・PR #1622〕だけを受ける。T13 は宣言 `chat_approvable_operations` が `release` を含むときだけ受け、不可逆操作の単独の承認と差し戻しなどは受けない）。M4 でパスキーつきのブラウザ経路などを足すときは、方式の実装と登録を足すだけで core の遷移規則は変えない。
  - 本人確認の方式は Verifier として実装し、core は Verifier が返した結果（本人確認済みの actor・方式）だけを信用する。呼び出し側が「確認済み」と申告する経路は持たない。
  - `tty_confirm` の成立条件（すべてを満たさなければ `tty_required`）:
    1. 標準入力が端末である
    2. 制御端末（`/dev/tty`）を開ける
    3. 環境変数 `CLAUDECODE` が設定されていない【決定 2026-09-21 H10（オーナー）。補助の歯止めであり、設定されていないことを本人確認の根拠にはしない】
  - 要約の表示と確認の読み取りは `/dev/tty` に対して行い、標準入力からは読まない（パイプで流し込んだ入力を確認として使わせない）。確認の入力は対象の ID（`C-12`・`OP-3`）の完全一致とし、`y` では成立させない。
  - 確認が成立したら、表示時点の対象の版を条件にして、承認と遷移と作業ログを 1 つの書き込みトランザクションで行う（版が変わっていれば `conflict`）。
- **理由**: D5 は「Claude が承認を実行できない」を経路を持たないことで担保する。Claude Code の Bash ツールには端末が接続されない（2026-09-21、headless の `claude -p` で `stdin`・`stdout`・`stderr` が非端末、`/dev/tty` が開けないことを実測）。登録簿方式は D15 の「経路と本人確認の方式を後から足せる」を core の変更なしで満たす唯一の案である。
- **代替案**:
  - B: 承認を型付きのコマンドとし、証跡を自由形式で受け取り、経路ごとの分岐を core の中に書く — M1 は単純になるが、経路を足すたびに core の分岐が増え、D15 の要件に反する。
  - C: 呼び出し側の「確認済み」の申告を信用する — core を呼べる経路（Claude が実行する CLI を含む）すべてが承認できてしまい、D5 を崩す。
  - 確認を `y/N` にする — うっかりの承認を防げない。ID の入力は意図的な疑似端末の回避には効かないが、誤操作と自動化の事故には効く（H9）。
- **既知の限界**: `script` などで疑似端末を割り当てれば、同じユーザーのプロセスは 1〜3 を満たせる（設計書 §9 が受容済みの限界）。M3 で invoker が起動する Claude セッションには、承認コマンドを deny する権限設定を渡す（設計書 §9 の補助策。M1 の範囲外）。**Claude Code を対話モードで使うときの Bash ツールで 1〜2 がどうなるかは未検証**であり、受入基準の要人間判定に置く。
- **影響範囲**: `internal/core`（登録簿・承認の成立条件）、`internal/cli`（`tty_confirm` の Verifier）。M4 の server は同じ登録簿へ方式を足す。

### 2. ストアの実装方式（DB スキーマの扱い）

- SQLite を使用し、C コンパイラ不要の単一バイナリとして配布できる構成にする（PD1・PD2）。
- 並行する読み書きで状態の整合性を保つ。待ちの上限に達した場合は `store_busy` を返す。承認は人が見た版に束ね、変更済みの内容への承認は拒否する。本人確認のない単発操作は最新の状態で再検査し、`conflict` は返さない（PD7）。
- ストアを開く操作は黙って移行しない。スキーマ版が古いストアは、ファイルを変えずに `store_too_old` で拒否する。前方のマイグレーションを当てるのは、`flywheel update`（更新の排他を持ったまま移行し、1 件でも失敗したら全部を巻き戻す）・`flywheel migrate --workspace <dir>`・新しいストアを作る `init` だけ（オーナーの決定 2026-12-03・#1496）。各版の変更は原子的に適用し、失敗した場合は適用前の版とデータを保つ。バイナリが知っている版より新しいストアは `store_too_new` で拒否する。
- 具体的な SQL、接続設定、ロック取得方式、マイグレーション実行器は実装に委ねる。

## 機能全体の設計

### アーキテクチャ決定

- **core の公開 API が、状態を変える唯一の入口**である（P2）。CLI は引数の解釈と出力の整形だけを持つ。M2 の adapter・M3 の invoker・M4 の server も同じ API を呼ぶ。
- **遷移表はデータとして持つ**（コード中の分岐に散らさない）。許可された遷移の検査、本人確認の要否、作業ログへの記録を 1 か所で行う。
- **本人確認つきの操作は 2 段階の API** にする: ① 対象の要約と版を得る（読み取り）② 版と本人確認の結果を添えて実行する（書き込み）。CLI は ① の結果を `/dev/tty` に表示し、確認を得てから ② を呼ぶ。① と ② の間に対象が変われば ② が `conflict` を返す。M4 の UI も同じ 2 段階を使う。
- M1 では、課題の変更（フィールド・状態・計画の登録・保留・回答）と、その課題の不可逆操作の登録・承認・差し戻しで課題の版を 1 増やす【仮定】。これにより「確認の途中で未承認の不可逆操作の集合が変わった」ことも課題の版の比較で検出できる。

### IF / API

CLI のコマンド（引数名は【仮定】。コマンドの集合と遷移の対応は上の遷移表が正）。

| コマンド | 内容 | 本人確認 |
|---|---|---|
| `flywheel init [--workspace <dir>]` | ストアを作る（冪等） | — |
| `flywheel create --title <t> [--description <d>] [--done-criteria <c>] [--urgency 高\|中\|低]` | 起票（T1） | — |
| `flywheel show <C-ID>` | 課題の詳細 | — |
| `flywheel list [--status <状態>]` | 課題の一覧 | — |
| `flywheel edit <C-ID> [--title …] [--description …] [--done-criteria …] [--urgency …]` | 人間記入欄の変更 | — |
| `flywheel classify <C-ID> --priority <P0\|P1\|P2\|P3\|P4>` | T2 | — |
| `flywheel plan <C-ID> (--file <path> \| --stdin)` | T3・T4 | — |
| `flywheel submit <C-ID>` | T7 | — |
| `flywheel verify <C-ID> --result <met\|not_met\|uncertain> [--question <q>]` | T8〜T10 | — |
| `flywheel hold <C-ID> --question <q> [--kind <human\|parent_direct>]` | T11 | — |
| `flywheel complete-direct <C-ID> --artifact <参照>... [--note <s>]` | T17 | — |
| `flywheel task mark-done <T-ID> --pr <URL>` | 引き取ったタスクを成果物の PR つきで済みにする（flywheel#1430） | — |
| `flywheel task set-flow <T-ID> --operation <操作の id> --reason <理由> [--relayed --session <s> --quote <q>]` | 計画を承認した後に、未着手（pending）のタスクの操作とフローを付け替える（タスクの記録の `operation`・`planned_flow`・`flow_reason` をそろえて書き換える。フローは、そのタスクのリポジトリの委譲先の宣言の、その操作の `flow`）。計画の承認・計画の版の中身・課題の状態と版・タスクの枠は変えない。作業中・検証中・済み・取りやめ・引き取り中のタスクは `invalid_transition`、宣言に無い操作・`flow` の形でない委譲先・空の理由は `validation_failed`、無いタスクは `not_found`、要約の表示の後に操作かフローが変わっていれば `conflict`。同じ操作・同じフローなら何も書かず成功する。本人確認で打ち込む対象はタスクの ID。画面の経路からは受けない。サイクルは始めない。作業ログは `entity=task`・`action=task_flow` で、`before`・`after` は `operation`・`planned_flow`・`flow_reason`（対話で受けたときは `after` に会話の手がかり） | 要 |
| `flywheel answer <C-ID> --answer <a> [--replan]` | T12 | 要 |
| `flywheel approve <C-ID> [--hold-release]` | T5・T13・T14 | 要 |
| `flywheel reject <C-ID> --reason <r>` | T6・T15 | 要 |
| `flywheel pass <C-ID> [--reason <理由>]` | T23（提案の見送り。理由は任意。サイクルは始めない） | 要 |
| `flywheel priority <C-ID> <P0\|P1\|P2\|P3\|P4> [--relayed --session <s> --quote <q>]` | 分類した後の課題の優先度を変える（状態は変えない。版を 1 進める。flywheel#1726）。対象は未分類・完了・取り下げ以外の課題。未分類は `invalid_transition`（`classify` で付ける）、完了・取り下げは `terminal_state`、閉集合外の値は `validation_failed`、要約の表示の後に版が変われば `conflict`。同じ値なら何も書かず成功する。画面の経路からは受けない。サイクルは始めない（走っているサイクルは次のラウンドで読み直す） | 要 |
| `flywheel op add <C-ID> --kind <release\|delete\|external_send\|other> --summary <s> [--ref <r>]` | 不可逆操作の登録 | — |
| `flywheel approve <OP-ID>` / `flywheel reject <OP-ID> --reason <r>` | 不可逆操作の単独の承認・差し戻し | 要 |
| `flywheel settings set [--auto-cycle <on\|off>] [--cycle-budget-usd <n>] [--max-run-budget-usd <n>] [--max-parallel-runs <n>] [--size-budget <S\|M\|L>.<impl\|review>=<n>]... [--flow <フローの内部の名前>]... [--relayed --session <s> --quote <q>]` | `.flywheel/agent.json` の指定した欄だけを書き換える（ほかのキーと順はそのまま）。本人確認は 1 回で、打ち込む対象は `settings`。`--max-parallel-runs` は同時に動かす数（`max_parallel_runs`。1 以上の整数。欄が無ければ足し、既定値の 2 と同じ値の指定でも足す）を変える。`--size-budget` は大きさ S・M・L ごとの実装（impl）・レビュー（review）の枠（USD）を変え、何回でも指定できる（同じ枠を 2 回は不可。`size_budgets_usd` の無い大きさ・種類は足す）。欄の指定が無ければ `usage_error`、値の誤り（0 以下の上限・1 以上の整数でない同時に動かす数・知らない大きさや種類・数でない値など）は `validation_failed`、確認の間に宣言が変わっていれば `conflict` で、どれも書かない。ワークスペースが Git の作業ツリーなら `agent.json` だけをコミットし、push しない。作業ログに欄と前後の値が残る。走っているサイクルでも、次に始めるものと次の判断から効き、動いているタスクはそのまま続く（同時に動かす数は [仕様](settings-apply-to-next-start.md)、ほかの 5 つの設定は [仕様](settings-apply-to-running-cycle.md)）。`--flow` は繰り返せるフラグで、計画で使うフローの選択（渡した一覧が選択の全体。古い名前も受け、いまの名前として扱う）を `.flywheel/connectors.json` の `form: flow` の委譲先のすべてに書く。選べるのは標準の実装・重い実装・検査を通る自作の実装用のフロー・宣言の操作がすでに指しているフロー（`merge-to-default` と仕様の下書き用は選べない）。選ばないフローの操作は消さず `"plan": false` を付け、新しく選ぶフローの操作があれば `plan` を外し、無ければ末尾へ足す。`--flow` は `agent.json` の欄のフラグと同じ実行では使えず（`usage_error`）、0 個（値が空を含む）・候補に無い名前・新しく選ぶフローの定義が検査を通らない（検査できない）・`form: flow` の委譲先が無い・書いた後の宣言が検査を通らない場合は `validation_failed`、確認の間に宣言が変わっていれば `conflict` で、どれも宣言・作業ログ・コミットを変えない。本人確認は 1 回で、打ち込む対象は `settings`（画面の経路には広げない）。確認の要約に、いまの選択・新しい選択・選べるフロー・知らせ（1 つだけ選ぶと「これから計画する作業は、すべて『〈表示名〉』で進みます。」、重い実装を外すと「データの形式の変更や承認の扱いに触る作業も、重い実装では進みません。」に続けて標準の実装が残れば「標準の実装で進みます。」・残らなければ「選んだフローで進みます。」〔もともと選択に無ければ出さない〕、「次に作る計画から効きます。」、選択中の壊れたフロー）・委譲先ごとの食い違いを示す。ワークスペースが Git の作業ツリーなら `connectors.json` だけをコミットし、push しない（コミットできなくても書き換えは残る）。作業ログ（`connectors`・`plan_flows_edit`）に前後の選択・誰が・経路（`--relayed` のときは session・quote も）が残る | 要 |
| `flywheel connectors add-flow-operation --connector <委譲先の ID> --flow <フローの内部の名前> [--operation <操作の ID>] [--relayed --session <s> --quote <q>]` | `.flywheel/connectors.json` の `form: flow` の委譲先の `operations` の末尾へ、`flow` だけを持つ操作を 1 つ足す（ほかのバイトはそのまま）。`--operation` を省くと操作の ID はフローの内部の名前。本人確認は 1 回で、打ち込む対象は `connectors`（書く前に、足す委譲先・操作・フローの要約を示す）。無い委譲先は `not_found`、`form: flow` でない委譲先・ワークスペースにも組み込みにも無いフロー・`flow check` を通らないフロー・同じ ID か同じフローの操作がすでにある（同じフローの操作が `plan: false` で外れているときは、`flywheel settings set --flow …` で選び直すことを案内する）・書いた後の宣言が検査を通らない場合は `validation_failed`、確認の間に宣言が変わっていれば `conflict` で、どれも書かない。ワークスペースが Git の作業ツリーなら `connectors.json` だけをコミットし、push しない（コミットできなくても書いた宣言は残り、結果の `commit` に出る）。作業ログに委譲先・操作・フローの名前（`--relayed` のときは session・quote も）が残る | 要 |
| `flywheel goal list [--status <active\|withdrawn\|all>]` | 目標の一覧（読み取りだけ）。既定は active。状態の閉集合外は `usage_error`。番号の昇順 | — |
| `flywheel goal add --statement <文> [--due <YYYY-MM-DD>] [--relayed --session <s> --quote <q>]` | 目標を足す（仕様は [目標の記録](goal.md)）。本人確認は 1 回で、打ち込む対象は `goal`。文が空・改行を含む・500 文字超、期限が暦に無い日付なら `validation_failed`。端末も `--relayed` も無ければ `tty_required` | 要 |
| `flywheel goal edit <G-ID> [--statement <文>] [--due <YYYY-MM-DD> \| --clear-due] [--relayed --session <s> --quote <q>]` | 目標の文・期限を直す。本人確認の対象は目標の ID。直す項目が 1 つも無い・`--due` と `--clear-due` を同時に指定したら `usage_error`。存在しなければ `not_found`、取り下げ済み・値の誤りは `validation_failed` | 要 |
| `flywheel goal withdraw <G-ID> --reason <理由> [--relayed --session <s> --quote <q>]` | 目標を取り下げる（行は消さず記録を残す）。本人確認の対象は目標の ID。理由が空・取り下げ済みは `validation_failed`、存在しなければ `not_found` | 要 |
| `flywheel goal link <C-ID> <G-ID> [--relayed --session <s> --quote <q>]` | 課題に目標を付ける（仕様は [目標の記録](goal.md)）。本人確認の対象は課題の ID。取り下げた目標は `validation_failed`、課題か目標が無ければ `not_found`。すでに付いていれば何も書かず成功する | 要 |
| `flywheel goal unlink <C-ID> <G-ID> [--relayed --session <s> --quote <q>]` | 課題から目標を外す（取り下げた目標も外せる）。本人確認の対象は課題の ID。付いていなければ何も書かず成功する | 要 |
| `flywheel status` | 見出し「いま進められること」の下に、あなたの承認を待っているもの・あなたの回答を待っているもの・そのほかの、あなたの操作を待っているもの（あるときだけ）・取り込めるもの・サイクルを回すと進むもの・オーケストレーターの番・外を待っているもの・承認済みの不可逆操作を出す。あなたを待っているもの・取り込めるもの・サイクルを回すと進むものが無いときは、その旨を出す。テキスト表示の先頭に、動いているバイナリのコミットを 1 行出す（`--json` では `binary_commit`）。テキスト表示は、下書きづくりが実行待ち・実行中の終わっていない課題を 1 課題 1 行で「下書きづくり」に出し（無ければ区画を出さない。終わりを記録済みで取り込み待ちの実行は「実行中」でなく「終わった（取り込み待ち）」と出し、課題が分類済でない行には「（分類済へ戻ると進む）」を添える。下書きづくりだけでは、画面と同じく「いま進められるものはありません」と出す）、保留には問いの文の 1 行目（120 文字まで）を添える（`--json` には出さない） | — |
| `flywheel version` | 動いているバイナリのビルドのコミット（`make build` の刻印。無ければ `vcs.revision`・`vcs.time`・`vcs.modified`）と、そのバイナリが扱うストアのスキーマの版。読み取りだけで、ストアを開かず（`store_too_new` でも動く）、ネットワークにも Git にも触れない。未コミットの変更つきのビルドは commit の表示に `+dirty` を付ける | — |
| `flywheel log [<C-ID>]` | 作業ログ | — |
| `flywheel ingest [<指定>...] [--source <id>]` | 取り込み元の宣言の検証・`--source` の絞り込み（#54）・`gh` による取得・上流の close の検出（#59）。引数なしは取り込み済みの追従だけ（新しい課題は作らない）、`<指定>...`（`<owner>/<repo>#<番号>` か番号）は選んだ Issue だけを課題にする（S2b） | — |
| `flywheel mark-read <C-ID>` | 上流を読んだ記録を付ける（読んだ時点の値を現在の観測値で上書きする。上流は取り直さない。docs/features/m2-github-issue-ingest.md §上流の更新の観測と既読） | — |

共通フラグ: `--workspace <dir>`・`--json`。

### データモデル（決定 2026-09-21・オーナー。設計書 Q10）

オーナーの決定 H1〜H7 に従い、以下を独立した概念として保持する。

- 課題（題名、説明、達成条件、緊急度、優先度、状態、版、起票者、日時）。
- 計画（課題と計画版、内容、作成日時）。
- 承認（対象となる課題・計画・操作の版、承認または差し戻し、主体・経路・本人確認方式、理由・日時）。不可逆操作の承認も含む。
- 保留（課題、問い、止める前の状態、回答・回答者・日時）。
- 不可逆操作（種類、要約、参照先、状態、版、日時）。
- 作業ログ（対象、操作、主体・経路・本人確認、変わった項目の前後、日時）。
- サイクルの記録（周。表 `cycle`。後続の区切りで追加）。受け持つ側 `side`（`plan`・`exec`。分ける前の周と、側を持たない個別の操作の周は NULL）と、止まりの印の理由 `halt_reason`（`budget`・`rate_limited`）・時刻 `halted_at`（上限に当たっていなければ NULL）を持つ。規則は [core の見直し](core-redesign.md) の「計画の側と実行の側」。

後続の区切りで追加するタスク、依存、実行・サイクル、取り込み、反映の立て直し等はそれぞれの機能仕様を参照する。公開 JSON と状態の契約は機能要件・IF / API に従う。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1（最小） | ストア・課題の起票と参照と編集・状態機械（遷移表 T1〜T15）・本人確認つきの承認（計画・完了）・不可逆操作の登録・D12 の一括承認・不可逆操作の単独の承認と差し戻し・作業ログ・`status`・CLI 共通（JSON・終了コード・エラーコード）。**M1 の完了の目安「CLI だけで起票し、承認し、完了まで進められる」を満たす** | 30-45 | これだけで価値が出る |
| S2 | 課題の依存関係（存在しない ID・自己参照・循環を fail-closed で拒否＝現行 `ledger-deps` の振る舞い）・関連リンク（repo / issue / pr）・不可逆操作の実行結果の記録と取り下げ・課題の取り下げ（H6 の決定次第） | 10-20 | S1 がマージされてから |
| S3 | `flywheel export` / `import`（D10。往復で状態が一致することをテストで固定） | 5-10 | S1 がマージされてから（実運用＝M5 より前に必須） |

実装対象: S1

## やらないこと

- LLM の呼び出し・判断点 J1〜J7（理由: M3。M1 は LLM を使わない＝設計書 §17）
- 外部ソースからの取り込み（理由: M2）
- server・UI・複数ストアの束ね（理由: M4）
- モバイル・端末の外からの承認の経路と本人確認（理由: M4 の設計課題・Q9。M1 は経路を足せる作りにするだけ）
- `flywheel cycle`・サイクルの排他ロック・予算・スロット・委譲（理由: M3。M1 の並行制御はストアのトランザクションで足りる）
- 承認済みの不可逆操作の実行（マージ・デプロイ・削除など）（理由: 実行の担い手は M3 以降で設計する＝設計書 §9）
- 既存の台帳・アーカイブ・実行ログの移行（理由: D6・M5）
- 外部への書き戻し（理由: Q4）
- 本人確認のない操作の actor の検証（理由: M1 は申告を記録するだけ。M3 で invoker が actor を設定する）
- パッケージの公開（理由: D13）
- Windows 対応（理由: 動作環境は macOS と Linux＝A2）
- `CLAUDE.md` の生成と Issue の起票（理由: 本仕様の承認後に `/init-project`・`/create-ticket` で行う）

## 受入基準

> 実装対象 S1 の範囲。遷移表 T1〜T15 と、エラーコードの表を参照する。「端末あり」は疑似端末を割り当てた起動、「端末なし」は標準入力をパイプにした起動を指す。

### ワークスペースとストア

- [ ] `flywheel init` を実行すると、ワークスペースに `.flywheel/flywheel.db` が作られ、終了コード 0 で終わる
- [ ] 課題が 1 件あるワークスペースで `flywheel init` を再実行すると、終了コード 0 で終わり、その課題が変わらずに残っている
- [ ] `init` の後、ワークスペースの Git で `git status --porcelain` を実行しても、`.flywheel/flywheel.db`・`-wal`・`-shm` が現れない
- [ ] ストアが見つからない場所で `init` 以外のコマンドを実行すると、終了コード 2・エラーコード `store_not_found` で終わり、ストアが作られない
- [ ] ワークスペースの下位ディレクトリで実行した `init` 以外のコマンドは、上位の `.flywheel/flywheel.db` を使う
- [ ] 親ディレクトリにストアがあるサブディレクトリで `init` を実行すると、そのサブディレクトリに新しいストアが作られ、親のストアは変わらない
- [ ] `--workspace <dir>` を指定したコマンドは、カレントディレクトリに関係なく `<dir>/.flywheel/flywheel.db` を使う
- [ ] スキーマ版がバイナリの知る最新版より大きいストアに対しては、`init`・`list` を含むすべてのコマンドが終了コード 2・`store_too_new` で終わり、ストアのファイルが変わらない（§IF / API の全コマンドを列挙して検証する）
- [ ] マイグレーションの 1 つの版の適用が途中で失敗すると、ストアのスキーマ版と内容は適用前のまま残る
- [ ] スキーマ版がバイナリの知る最新版より小さいストアに対しては、移行のコマンド（`flywheel update`・`flywheel migrate`）を除き、`init`・`list` を含む、ストアを開くすべてのコマンドが終了コード 2・`store_too_old` で終わり、ストアのファイルが変わらない（オーナーの決定 2026-12-03・#1496）
- [ ] スキーマ版がバイナリの知る最新版より小さいストアを `flywheel migrate --workspace <dir>` で移行すると、スキーマ版が最新版になり、既存の課題が保持される（オーナーの決定 2026-12-03・#1496）

### 課題の起票・参照・編集

- [ ] `flywheel create --title <t>` は、状態が `未分類` の課題を作り、その ID を出力する
- [ ] `create` で作った課題の起票者は、実行した OS のログインユーザー名である
- [ ] 続けて作った課題の ID は `C-<正の整数>` 形式で、作成順に番号が大きくなる
- [ ] タイトルが空、または空白だけの `create` は、終了コード 1・`validation_failed` で終わり、課題が作られない
- [ ] 緊急度に `高 | 中 | 低` 以外を指定した `create` は、終了コード 1・`validation_failed` で終わり、課題が作られない
- [ ] 緊急度に `高 | 中 | 低` 以外を指定した `edit` は、終了コード 1・`validation_failed` で終わり、課題が変わらない
- [ ] `flywheel show <C-ID>` は、課題の人間記入欄・状態・計画の全版・承認と差し戻しの記録・保留の記録・不可逆操作を出力する（計画の複数の版・承認と差し戻しの記録・保留の記録・不可逆操作をすべて持つ課題で検証する）
- [ ] 存在しない ID を指定したコマンドは、終了コード 1・`not_found` で終わる（§IF / API のうち ID を引数に取る全コマンドを、課題の ID と不可逆操作の ID のそれぞれについて列挙して検証する）
- [ ] `flywheel list --status <状態>` は、指定した状態の課題だけを出力する
- [ ] `list --status` の値は、状態のコードか表示名と（前後の空白を除いて）完全一致したときだけ受け付けられ、それ以外（例: `計画の承認待ち（未分類 → … → 完了）`・`レビュー待ち`）は終了コード 1・`validation_failed` で終わる
- [ ] `flywheel edit` は、`完了` 以外の課題の人間記入欄を変更する
- [ ] `完了` の課題への `edit` は、終了コード 1・`terminal_state` で終わり、課題が変わらない

### 状態機械

- [ ] 遷移表 T1〜T15・T17 のそれぞれについて、遷移元の状態にある課題へ操作を行うと、課題の状態が遷移先になる（全行を列挙して検証する。本人確認が要る行は端末ありで確認を成立させる）
- [ ] （状態, 操作）の組のうち遷移表に無いものはすべて、終了コード 1・`invalid_transition`（完了の課題に対しては `terminal_state`）で終わり、課題の状態と作業ログが変わらない（全組を列挙して検証する）。ただし、引数の検証で遷移表の検査より先に `usage_error` になる組（計画の承認待ちの課題への `approve --hold-release` など）は対象から除き、`usage_error` を定める受入基準に従う
- [ ] 遷移表が参照する状態はすべて語彙にある
- [ ] 語彙の状態はすべて T1 から遷移表をたどって到達できる
- [ ] 遷移表に `完了` から出る遷移は無い（テストで検査する）。ただし T18（制限つきの行。本番反映の立て直しの書き込みだけが使う）は除く。通常の操作から見た完了は終端のままで、`terminal_state` の判定は変わらない【#485 で T18 を追加】
- [ ] `classify --priority` に `P0 | P1 | P2 | P3 | P4` 以外を指定すると、終了コード 1・`validation_failed` で終わり、状態が変わらない
- [ ] `verify --result` に `met | not_met | uncertain` 以外を指定すると、終了コード 1・`validation_failed` で終わり、状態が変わらない
- [ ] `verify --result met`（または `not_met`）に `--question` を添えると、終了コード 2・`usage_error` で終わり、状態が変わらない
- [ ] 問いの文が空の `hold` は、終了コード 1・`validation_failed` で終わり、状態が変わらない
- [ ] 問いの文が空の `verify --result uncertain` は、終了コード 1・`validation_failed` で終わり、状態が変わらない
- [ ] 検証中から保留に入った課題に `answer` を行うと、状態が検証中に戻る（T12 の戻り先が「保留に入る直前の状態」であることの検証。進行中・未分類・分類済から入った場合も同様に列挙する）
- [ ] 進行中の保留に `answer --replan` を行うと、状態が分類済になり、保留の `replan` が真になる。`--replan` の無い `answer` は進行中に戻る。保留が分類済から入ったものへの `answer --replan` は、終了コード 1・`validation_failed` で終わり、状態と作業ログが変わらない（`flywheel help` の `answer` に `--replan` の使い方が載る）
- [ ] 回答済みの保留の後に同じ課題が再び対応待ちに入ると、`show` が示す現在の保留は未回答であり、以前の回答は以前の保留の記録にだけ残る
- [ ] 計画の承認待ちの課題に `plan` を再度行うと、計画の版が 1 増え、以前の版の本文も `show` で読める
- [ ] 検証中の同じ課題に `verify --result met` と `hold --question <q>` を並行して実行すると、一方だけが成功し、他方は終了コード 1・`invalid_transition` で終わり、課題には成功した側の結果だけが反映される（両方の実行順を検証する）【決定 2026-09-22 H11（オーナー）】

### 承認

- [ ] 端末なしで `approve`・`reject`・`answer` を実行すると、終了コード 1・`tty_required` で終わり、状態・承認の記録・作業ログが変わらない
- [ ] 端末ありでも環境変数 `CLAUDECODE` が設定されていると、`approve` は終了コード 1・`tty_required` で終わる
- [ ] 端末ありの `approve <C-ID>` は、確認の入力を求める前に、課題の ID・タイトル・承認の種類と、計画の承認なら計画の本文と版を表示する
- [ ] 端末ありの完了の `approve <C-ID>` は、確認の入力を求める前に、完了条件・同時に承認される `release`・同時には承認されない不可逆操作を表示する
- [ ] 端末ありの `reject <C-ID> --reason <r>` は、確認の入力を求める前に、対応する承認と同じ要約と入力された理由を表示する。ただし差し戻しは `release` を承認しない（D12 の一括承認は完了確認にだけ伴う）ため、完了確認の要約にある不可逆操作の振り分け（同時に承認される `release`／同時には承認されない不可逆操作）は今回の操作の結果に従い、未承認の不可逆操作はすべて「同時には承認されない」側に示される【決定 2026-09-23（オーナー）。#40】。ただし完了確認待ちの課題への差し戻しで取り消す未実行の `release`（§不可逆操作と D12）は「同時には承認されない」側に並べず、「未実行の本番反映 OP-<n> を取り消す」の行と、実行中で止めない `release` の「実行中のため…マージされうる」の行で示す【決定 2026-11-16（オーナー）。#657】
- [ ] 端末ありの `answer <C-ID> --answer <a>` は、確認の入力を求める前に、問いと入力された回答を表示する
- [ ] 端末ありの `approve <OP-ID>` は、確認の入力を求める前に、操作の ID・種類・要約・参照と、課題の ID・タイトル・状態を表示する
- [ ] 確認の入力として対象の ID 以外（空行・`y`・別の ID・入力の終端）を与えると、終了コード 1・`confirmation_mismatch` で終わり、状態・承認の記録・作業ログが変わらない
- [ ] パイプから標準入力へ対象の ID を流し込んでも、確認は成立しない（確認は `/dev/tty` から読む）
- [ ] 要約の表示後、確認の入力前に、別のプロセスが対象の課題を変更すると、確認を入力しても終了コード 1・`conflict` で終わり、承認が成立しない（変更の例として、`edit` で完了条件を変える場合・`op add` で不可逆操作を足す場合・`approve <OP-ID>` で対象の `release` を先に承認する場合のそれぞれを検証する）
- [ ] 承認が成立すると、種類・決定・actor（OS のログインユーザー名）・経路 `cli`・本人確認の方式 `tty_confirm`・対象の版・日時を持つ承認の記録が残る
- [ ] 理由が空の `reject` は、終了コード 1・`validation_failed` で終わる
- [ ] 差し戻しが成立すると、理由を含む差し戻しの記録が残る
- [ ] 人が完了を承認すると、その課題の未確認の見てほしいものが、承認と同じ経路・方式・時刻ですべて認めた状態になり、仮決め 1 件ごとに `provisional_confirm` の作業ログが 1 行残る。記録だけのものとほかの課題の仮決めは変わらない。差し戻しでは認めない
- [ ] 見せた後に未確認の見てほしいものの組が変わっていた完了の承認、組の無い要求（見てほしいものがある課題）は、`conflict` で断られ、課題・仮決め・承認の記録・作業ログが変わらない。途中の書き込みが失敗したときも全部が巻き戻る
- [ ] 経路 `invoker` の完了の承認では仮決めの状態が変わらず、未確認の見てほしいものがあっても自動の完了が成立する
- [ ] 計画にまだ入っていない直しが残る課題は、人の承認（保留つき・経路を問わず）が `invalid_transition` で断られ、自動の完了も成立しない。その課題の差し戻しは、親が直接行った完了でも統合先を使う課題でも分類済へ戻り、新しい保留を立てない
- [ ] core の API へ、登録簿に無い（経路, 本人確認の方式）の組で承認を要求すると、`verification_rejected` で拒否され、状態が変わらない

### 不可逆操作と D12

- [ ] `op add` は、種類・要約・参照を持つ不可逆操作を未承認の状態で登録し、`OP-<正の整数>` の ID を出力する
- [ ] 続けて登録した不可逆操作の ID は `OP-<正の整数>` 形式で、課題をまたいで作成順に番号が大きくなる
- [ ] `op add` の種類に `release | delete | external_send | other` 以外を指定すると、終了コード 1・`validation_failed` で終わる
- [ ] `完了` の課題への `op add` は、終了コード 1・`terminal_state` で終わる
- [ ] 未承認の `release` を持つ完了確認待ちの課題に、端末ありで `approve <C-ID>` を 1 回行うと、課題が完了になり、その `release` が承認済みになる
- [ ] 上の操作の後、作業ログには、完了確認と、`release` ごとの承認が別々のエントリとして（それぞれ actor・経路・本人確認の方式つきで）残る
- [ ] 完了確認は、同じ課題の未承認の `delete`・`external_send`・`other` を承認しない
- [ ] `approve <C-ID> --hold-release` を行うと、課題が完了になり、`release` は未承認のまま残る
- [ ] 計画の承認待ちの課題への `approve --hold-release` は、終了コード 2・`usage_error` で終わり、状態が変わらない
- [ ] `approve <OP-ID> --hold-release` は、終了コード 2・`usage_error` で終わり、不可逆操作の状態が変わらない
- [ ] 完了した課題に残った未承認の `release` は、端末ありの `approve <OP-ID>` で単独に承認できる
- [ ] 未承認の不可逆操作に `reject <OP-ID> --reason <r>` を行うと、差し戻しの状態になり、理由が記録される
- [ ] 完了確認待ちの課題の差し戻し（`reject <C-ID>`）は、同じトランザクションで、その課題の未実行の `release`（承認待ち・承認済み）を `closed`（`closed_reason=challenge_rejected`）にし、`release` ごとに作業ログ（`entity=operation`・`action=op_close`）へ理由を残す。差し戻しのエントリの `after` には、取り消した ID（`withdrawn_releases`）と、実行中のため止めなかった ID（`running_releases`）を載せる。これで差し戻した中身が、後の周の本番反映の段や `op exec` でマージされない【決定 2026-11-16（オーナー）。#657】
- [ ] 差し戻しの時点で試行が終わっていない（マージを依頼している最中の）`release` は止めず、差し戻しも拒まない。その `release` は承認済みのまま残り、マージされうる。確認前の要約と結果の出力（テキストと `--json` の `running_releases`）でそれを伝える。止まった試行（M4.5 の §本番反映の実行の「止まっている」の判定）しかない `release` は実行中に数えず、その試行を `interrupted` で閉じてから取り消す。直前の試行が `merged_unapproved` の `release` は本番反映の片付けに任せて触らない【決定 2026-11-16（オーナー）。#657】
- [ ] 実行中で残した `release` が、その試行でマージせずに終わると、承認済みのまま残り後の周で実行されうる。この扱いは #657 の範囲外（オーナーの決定は「実行中の本番反映は止めない」まで）【範囲外。#657】
- [ ] 取り消した `release` の行は履歴として残し、承認済みへ戻して使い直さない。差し戻した課題を直した後、委譲の照合が同じ PR の `release` を改めて登録すると（重複の判定は `challenge_rejected` で閉じた行を数えない）、新しい承認待ちの `release` が立ち、次の完了確認で D12 により同時に承認され、通常どおり実行される【決定 2026-11-16（オーナー）。#657】
- [ ] 完了の差し戻しの `--json` の出力は、取り消した `release` の ID（`withdrawn_releases`）と実行中のため止めなかった ID（`running_releases`）を、それぞれあるときだけ持つ【#657】

### 作業ログ

- [ ] 状態・人間記入欄・計画・保留・承認・不可逆操作を変える操作が成功するたびに、日時・actor・経路・本人確認の方式・対象・操作・変更前・変更後を持つエントリが作業ログに追加される
- [ ] 本人確認のない操作のエントリは、本人確認の方式が `none` である
- [ ] 拒否・失敗した操作は、作業ログにエントリを追加しない
- [ ] 値を変えない `edit`（現在と同じ値の指定）は、終了コード 0 で終わり、作業ログにエントリを追加しない
- [ ] `flywheel log <C-ID>` は、その課題の作業ログを古い順に出力する
- [ ] 作業ログへの書き込みを失敗させると（テストで失敗を注入する）、対象の変更も残らない

### 状況の表示

- [ ] `flywheel status` は、計画の承認待ち・完了確認待ち・対応待ちの課題と未承認の不可逆操作を「人間の操作を待っているもの」に出力する
- [ ] `flywheel status` は、承認済みの不可逆操作を「承認済みの不可逆操作」に出力する

### CLI 共通

- [ ] `--json` を付けて成功したコマンドは、標準出力に JSON として解釈できる文書を 1 つだけ出力する
- [ ] `--json` を付けて失敗したコマンドは、標準エラーに `error.code` と `error.message` を持つ JSON を出力する
- [ ] 各エラーコードは、エラーコードの表に書いた終了コードで終わる（表の全行を検証する）
- [ ] 別のプロセスが書き込みトランザクションを保持し続けている間に書き込む操作を実行すると、待ちの上限を超えた時点で終了コード 2・`store_busy` で終わる
- [ ] 実装が出しうるエラーコードの集合は、エラーコードの表の集合と一致する
- [ ] 未知のフラグ・必須引数の欠落は、終了コード 2・`usage_error` で終わり、ストアを変更しない

### 構造

- [ ] `CGO_ENABLED=0 go build ./cmd/flywheel` が成功する
- [ ] ストアに直接アクセスする責務は本体に限る。
- [ ] テストを除く Go のコードに、環境固有の絶対パス（`/Users/`・`/home/` で始まる文字列）が含まれない

### 要人間判定（テストで固定できないもの）

- [ ] Claude Code を対話モードで使うときの Bash ツールから `flywheel approve <C-ID>` を実行すると、承認が成立しない（オーナーが実機で確認する。headless の `claude -p` での非端末は 2026-09-21 に macOS で実測済み。Linux では未実測）

## 決定事項の記録

前版（PR #3 の初版）で上げた問い 16 件は、2026-09-21 にすべて案 A で決まった。`H` はオーナー（人間）が決めた問い、`PD` は親が決めた問い（本文中の「P2」などの表記は設計書 §3 の設計原則を指し、これとは別物）。H10 の帰結（Claude Code の `!` からは承認できない）はオーナーが承知のうえで決めた。

| # | 決めた人・日付 | 論点 | 選択肢 | 採った案（理由） |
|---|---|---|---|---|
| H1 | オーナー・2026-09-21 | M1 で作るエンティティの範囲 | A: M1 に要るものだけ（§データモデル）。他は各段階でマイグレーションとして足す／B: 設計書 §6 の全エンティティを最初から作る | **A**。使わないテーブルは検証されず、M3 で形が変わる見込みが高い（`run`・`slot` は委譲の設計に依存） |
| H2 | オーナー・2026-09-21 | 本番反映・不可逆操作の持ち方 | A: 独立したエンティティ `operation`（未承認／承認済／差し戻し）として持ち、状態語彙は変えない／B: 課題の状態に「本番反映待ち」を足す／C: 承認の記録だけで持ち、操作の実体を持たない | **A**。語彙を変えず（現行テストの「`昇格` を語彙に足さない」を引き継ぐ）、「完了したが本番反映は保留」を課題の状態と矛盾なく表せる。C は「未承認の本番反映」を列挙できない |
| H3 | オーナー・2026-09-21 | 状態語彙の保存形 | A: 英字のコードで保存し、日本語の表示名を対応させる／B: 日本語の表示名をそのまま保存する | **A**。表示名を変えてもデータを書き換えずに済み、M4 の UI の型生成と API で扱いやすい |
| H4 | オーナー・2026-09-21 | 対応待ちの入り方と戻り先 | A: 側道の状態のまま、入れる状態を未分類・分類済・進行中・検証中に広げ、回答で入る直前の状態へ戻す／B: 現行の図どおり進行中 ⇄ 対応待ちだけ／C: 保留を状態ではなく課題の属性（フラグ）にする | **A**。M3 の J1 分類・J5 検証の `uncertain` はそれぞれ未分類・検証中から人間へ上がる（設計書 §7・§8.2）。C は語彙と board の表示を変える |
| H5 | オーナー・2026-09-21 | 承認と作業ログの持ち方 | A: 承認の表（対象の版・経路・本人確認の方式を持つ）と、全変更を自動で記録する作業ログの両方を持つ／B: 作業ログだけを持ち、承認はその操作種別として表す | **A**。承認は「成立しているか」を問い合わせる状態であり、ログの走査で導出すると判定が散る。D12 の「別々の記録」はどちらでも満たせる |
| H6 | オーナー・2026-09-21 | 課題の取り下げ | A: 終端の側道の状態「取り下げ」を足す（S2）／B: 未分類に限って物理削除する／C: 持たない | **A**。誤った起票と M3 の J1 `not_mine` の行き先になる。削除は作業ログの意味を壊す |
| H7 | オーナー・2026-09-21 | 作業ログの変更前・変更後の粒度 | A: 変わった項目だけを JSON で持つ／B: 対象全体のスナップショットを持つ | **A**。読みやすく、ストアが肥大しない |
| H8 | オーナー（安全性）・2026-09-21 | 保留への回答（`answer`）を本人確認つきの操作に限るか | A: 限る／B: 誰でも回答できる | **A**。人間へ上げた問いに Claude が答えられると、保留の意味が無くなる（現行の運用規約「人間へ上げた問いは親も代わりに決めない」をコードで担保する）。M3 で J4 が親として答える問いは、そもそも保留に入れない |
| H9 | オーナー（安全性）・2026-09-21 | 確認の入力の形 | A: 対象の ID を入力させる／B: `y/N` | **A**。誤操作と自動化の事故を防ぐ。意図的な疑似端末の回避にはどちらも効かない |
| H10 | オーナー（安全性）・2026-09-21 | 環境変数 `CLAUDECODE` が設定されていたら本人確認つきの操作を拒否するか | A: 拒否する（補助の歯止め）／B: 拒否しない | **A**。安価で、Claude Code の中から誤って到達する経路を 1 つ減らす。回避できるため根拠にはしない（設計書 §9 の「環境変数の検査は完全ではない」とは、これを唯一の担保にしない点で両立する）。人間が Claude Code の `!` から承認する使い方はできなくなる |
| PD1 | 親・2026-09-21 | SQLite のドライバ | A: `modernc.org/sqlite`／B: `github.com/ncruces/go-sqlite3` | **A**（§クリティカル設計決定 2） |
| PD2 | 親・2026-09-21 | マイグレーションの適用契機 | A: 開くときに自動で適用する／B: 明示コマンド（`flywheel migrate`） | **B に改めた**（オーナーの決定 2026-12-03・#1496。当初は A）: 開く操作は移行せず `store_too_old` で拒否し、`flywheel update`・`flywheel migrate --workspace <dir>`・新しいストアを作る `init` だけが移行する（§クリティカル設計決定 2） |
| PD3 | 親・2026-09-21 | PR ごとの CI（GitHub Actions で品質ゲートを実行）を S1 の最初のチケットで入れるか | A: 入れる／B: 入れない（手元の品質ゲートだけ） | **A**。委譲した実装の品質ゲートを人手で確かめる手間が減る。ワークフローの実行（`gh workflow`）は ask 設定のまま |
| PD4 | 親・2026-09-21 | 不可逆操作と D12 を S1 に含めるか | A: 含める／B: S2 へ回す | **A**。D12 は「後から変えると手戻りが大きい」ため M1 の前に決めた事項であり、状態機械と同時に作る |
| PD5 | 親・2026-09-21 | `export` / `import`（D10）を M1 の S3 に置くか | A: M1 の S3／B: M5 の直前 | **A**。実運用の前に往復の一致を固定しておく。ただし M2 着手の前提ではない |
| PD6 | 親・2026-09-21 | `init` も親ディレクトリへ遡ってストアを探すか | A: 遡らない（`--workspace` → `FLYWHEEL_WORKSPACE` → カレントディレクトリに作る）／B: 遡り、見つかれば既存のストアとみなして何もしない | **A**。`init` は「ここにストアを作る」操作であり、B だと入れ子のワークスペースを作れず、どのストアを見たかが利用者から見えない。仕様の批評で指摘された曖昧さへの対応 |
| PD7 | 親・2026-09-21 | 本人確認のない単発の操作（`classify`・`edit`・`submit` など）が並行したとき、後から適用される側が返すエラー | A: 書き込みを直列化し、後発は最新の状態で検査する（遷移元でなくなっていれば `invalid_transition`）。`conflict` は本人確認つきの操作（要約の表示と書き込みの間に時間がある）に限る／B: 単発の操作もトランザクションの外で版を読み、書き込み時に版が違えば `conflict` にする | **A**。`BEGIN IMMEDIATE` で直列化すると後発は必ず最新の版を読むため、B の衝突は「読んでから書くまでの数ミリ秒」の競合だけを人工的にエラーにする。変更が失われないことは A でも保たれる。B は「人が見た版」を持たない操作に版の比較を持ち込む |
| H11 | オーナー・2026-09-22 | 受入基準 AC-36（並行する 2 操作で一方だけが成功する性質）に使う操作の組 | A: 検証中の課題への `verify --result met` × `hold --question`／B: 進行中の課題への `submit` × `hold --question`（前版の文） | **A**。T11（H4）の遷移元に検証中が含まれるため、B は `submit` 先勝ちの順で後発の `hold` が「検証中 → 対応待ち」として成功し、性質を検証できない。A は両順で後発が `invalid_transition` になる（#23。実装・テストは変更しない） |
| H12 | オーナー・2026-09-23 | 受入基準 AC-24（遷移表に無い組はすべて `invalid_transition`）と AC-59（計画の承認待ちの課題への `approve --hold-release` は `usage_error`）の矛盾をどちらで解くか | A: 59 を採り、24 の対象から、引数の検証で遷移表の検査より先に `usage_error` になる組を除く／B: 24 を採り、この組を `invalid_transition` にする（59 を変える） | **A**。CLI は遷移表の検査（本人確認と実行）の前にこの組を `usage_error` で止めており、テストも 59 を採って 24 の CLI の列挙からこの組を外している。core の層ではこの組は `invalid_transition` のまま（#32・PR #34。実装・テストは変えない） |
| H13 | オーナー・2026-09-23 | 受入基準 AC-17・AC-35 の「`show` で読める」を `--json` なしのテキスト出力にも求めるか | A: 求める（テキスト出力にも計画の全版の本文と保留への回答を出す）／B: 求めない（決定前の実装どおり、計画の本文と保留への回答は `--json` でだけ読める） | **A**。受入基準 17・35 の「`show` で読める」をテキスト出力にも適用する。§成功時の JSON 出力の規約に 1 行を足し、`--json` なしの `show` に計画の全版の本文と保留への回答を出すようにした（#31・PR #38） |
| H14 | オーナー・2026-09-23 | 作業ログの `before` に版（`version`）を載せるか | A: 載せない（変更前の版は `after` の `version` − 1 として求める）／B: 載せる（版も H7 の「変わった項目」として `before` に入れる） | **A**。版は操作のたびに必ず 1 つ上がるため、変更前の版は `after` から一意に求まる。H7「変わった項目だけ」の例外として `log` の出力の表（`before`）に明記した（#39・PR #44。挙動は変えない） |
| H15 | オーナー・2026-09-23 | `op add` と `<OP-ID>` への approve／reject で課題の版が上がるとき、課題のエントリも作業ログに残すか | A: 残す（`entity=operation` のエントリと同じトランザクションで、`entity=challenge` の `op_add`・`op_approve`・`op_reject` を記録し、`after` に `version` と原因の `operation_id` を載せる）／B: 残さない（`entity=operation` のエントリだけ） | **A**。B では `log <C-ID>` で課題のエントリの版が飛んで見え、「すべての変更を作業ログに残す」と食い違う。D12 の一括承認は完了確認の `approve` エントリが既に版の変化を記録しているため、エントリを足さない（#39・PR #44） |
| H16 | オーナー・2026-09-23 | 未設定から値を得た項目を、作業ログの `before` にどう載せるか | A: そのキーを `null` で載せる／B: キーを載せない | **A**。課題から一意に引ける単一の値（`priority`・`urgency`・`plan_version`・`answer`）で形をそろえ、「未設定から設定された」ことを `before` から読めるようにする。履歴として新しく積まれる行の内容（保留の `question`・承認の内容・不可逆操作の登録内容）は対象外（#39・PR #44） |
| H17 | オーナー・2026-09-23 | 受入基準 AC-41（差し戻しの要約は対応する承認の要約と同じ）と、`release` がある完了確認への差し戻しで要約の不可逆操作の振り分けが承認と異なることの食い違いをどう解くか | A: 仕様に明記する（振り分けは今回の操作の結果に従う）／B: 表示をそろえる（差し戻しの要約も承認と同じ振り分けで出す） | **A**。差し戻しは `release` を承認しない（D12 の一括承認は完了確認にだけ伴う）ため、未承認の不可逆操作はすべて「同時には承認されない」側に出るのが事実に合う。受入基準 41 と §承認（計画・完了・本番反映）の本文に例外を明記した（#40・PR #43。実装は変えない） |

### 起草者の仮定から決定へ移したもの（オーナー・2026-09-21）

| # | 内容 | 決定 |
|---|---|---|
| A1 | D12 の一括承認の対象 | **解釈どおり**。完了確認と同時に承認されるのは種類 `release`（本番反映＝既定ブランチへの昇格マージ・本番デプロイ）だけ。`delete`・`external_send`・`other` は個別に承認する |
| A2 | M1 の動作環境 | **変更**。macOS だけでなく **macOS と Linux**。受入基準は両方で成り立たせる。Windows は対象外 |

### Linux での未検証事項（A2 により発生。文書だけでは確かめられない）

- `/dev/tty` の判定（本人確認の成立条件 1〜2）と、Claude Code の Bash ツールに端末が見えないこと: 実測は macOS の headless `claude -p` だけ
- `CGO_ENABLED=0` の `os/user.Current()`: Linux では `/etc/passwd` だけを読むため、LDAP などのユーザーでは取得できない（上記の環境変数への退避で扱う）
- `modernc.org/sqlite` の WAL・`busy_timeout`・`BEGIN IMMEDIATE` の挙動の同一性（どちらもローカルのファイルシステム前提）
- テスト専用の疑似端末ライブラリの挙動の同一性
