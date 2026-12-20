# フローのカスタマイズ（S1: 内側のフローの上書きの口 / S5: フローのベース / S6: 機械のステップの中身を flywheel へ移し、利用者のスクリプトを呼べるようにする）

## 概要

タスクを実装するフロー（実装・レビュー・品質の検査・CI・マージ）を、ワークスペースに置いた定義で変えられるようにする。あわせて、いまは実装のステップの中で行っているセルフレビューを、フローのステップとして外に出し、レビューへ戻る回数の上限とレビュアーの構成を定義で決められるようにする。

決定の正本は GitHub Issue masanami/flywheel#981 の本文の「フローのカスタマイズ」の 1〜7。

S5（フローのベース。masanami/flywheel#1828）では、フローの組み替え（#1826）・「フロー」の画面（#1827）・実績の評価（#1254）が共通で前提にするベースを先に作る。1 つのフローを 1 つのフォルダーにまとめる置き場・内部の名前とは別の表示名・派生元の記録・定義を読み取る口・複製の口を足し、ワークスペースの定義で PR のマージを許す設定（`allow_pr_merge`）を誤りにする。システムの `ticket` 系の、LLM が統合ブランチ宛ての PR を入れるステップは、flywheel の機械のステップに置き換え、システムの定義からも `allow_pr_merge` を無くす。そのために、定義の検査の規則 7（入れてよい中身は人の承認からしか届かない）に、既定ブランチ宛てを拒む機械のステップに限った例外を足す。中身をすべて含むハッシュは実績の評価（#1254）の最初の区切りが作り、S5 は、フォルダーの形にした後も、複製したフローの指示文を直すとそのハッシュが変わることを確かめる。

S6（masanami/flywheel#1826 の移す順の③。課題 C-84）では、新しい標準のフロー `ticket-v2` の E2E のステップ・品質ゲートのステップ・CI 待ちのステップの中身を、claude-harness のプラグインのスキル・スクリプトから flywheel の側へ移す。あわせて、ワークスペースの定義から利用者のスクリプトを呼べるようにし（S1 の「つなぎのスクリプトはワークスペースに置けない」を改める）、「委譲を丸ごとプロンプトに任せる」最小のフロー `ticket-minimal` をシステムに足し、複製したフローの派生元より新しい標準が出たことを知らせる。S6 の決定の正本は #1826 の本文の「オーナーの決定（2026-12-10・対話での壁打ち）」と、#1826・#1827 の「計画のレビューを受けたオーナーの決定」の節（2026-12-10。食い違う所はこちらを優先）。土台は S5（#1828・課題 C-92）。

語の決まり（2026-12-10 オーナー）: この仕様・文書・コマンドの出力では「ハッシュ」と書き、「指紋」「印」と書かない。区別が要るところは、#1254 が作る中身をすべて含むものを「#1254 のハッシュ」、いまの定義の YAML などから作るものを「いまのハッシュ（`sha256`）」と書く。

## 背景・目的

- flywheel は claude-harness の実行の仕組みを取り込み、タスクを実装するフローを自分で進めるようになった。そのため、フローを変えられるのは flywheel だけになった。
- いまはシステムのフローしか使えない。品質の検査をいつ回すか、CI を待つか、レビュアーを何体にして何回まで回すか、をワークスペースごとに変えられない。
- セルフレビューは実装のステップの指示文の中で行っているので、レビューの回数・費用・指摘の推移が記録に残らず、上限もシステムで数えていない。
- 将来は、学習のサイクルで AI がフローを直す。そのために、定義を置いて差し替える口が先に要る。

### S5 の背景（2026-12-10 の計画のレビューで分かったこと。main 3ce46841）

- ワークスペースの指示文は全フロー共有の 1 か所（`.flywheel/flows/prompts/`）で、複製と元が同じファイルを指す。派生元を記録する場所も、表示名の欄も無い。
- いまのハッシュ（`sha256`）は、ワークスペースの定義では YAML と、ワークスペースから写した指示文だけ、システムでは YAML だけを含む（`internal/flow/definition.go` の `definitionHash`・`loadBuiltinDefinition`）。システムの指示文が変わってもハッシュが変わらず、実績の比較の単位が崩れる。中身をすべて含むハッシュは、実績の評価（#1254）の最初の区切りが作る（2026-12-10 のオーナーの決定）。2026-12-10 に手元の複製（既定ブランチの最新とは限らない）で確かめた時点では、`internal/flow` に #1254 のハッシュの実装はまだ無い。
- サーバー・core はフローのパッケージ（`internal/flow`）を import できず（CLAUDE.md の import の向き）、フローの口は `flow export` と `flow check` だけ。core は委譲の前の確かめで、同じ実行ファイルの `flow check --json <名前>` を子プロセスで呼んでいる（`internal/core/contract_flow_check.go`）。
- `allow_pr_merge: true` はワークスペースの定義のどの `llm` のステップにも書け、定義の検査は「`llm` 以外に書いた」「真偽値でない」しか見ていない（`internal/flow/workflow/parse.go`）。
- システムの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` は、統合ブランチ宛ての PR を `merge` のステップ（`llm`）が入れ、そのステップだけ `allow_pr_merge: true` で `gh pr merge` の拒否を外している（Claude の版は `prompts/ticket-merge.md` で `/pr-merge`、Codex の版は `prompts/codex-ticket-merge.md`）。`merge` へは、レビュー待ち（`review`）へ `ready` が返されたときに `merge-route` を経て進む。core が定まって返す答えは `land` と `respond`（`internal/core/contract_delegate.go`）で、統合先を使う課題のタスクは、ふだんは `land`（機械のステップ）で統合ブランチへ入る。
- エンジンの一部の振る舞いは、フローの名前（定義の `id`）で切り替わる（`internal/flow/engine/standard_review.go` の `ticket-codex`・`ticket-codex-claude-review`、`internal/flow/engine/codex.go` と `internal/flow/contract.go` の `spec-draft-codex`、`internal/flow/engine/deny.go` の移行の間の `ticket`・`ticket-light`）。名前を変えて複製すると、そのままでは振る舞いが変わる。
- 定義の検査の規則 7（`internal/flow/workflow/landrules.go`。写した元の文書は claude-harness の `docs/harness-runtime-overrides.md` §6.2）は、`land` の段の `with.approved_ref` を `$edge.<名前>` で受け、その段へ入るすべての遷移が `$gate.approved_ref`（人の待ちの解決）で渡す形しか通さない。確かめのステップ（LLM）の出力から `land` へ先頭を渡す定義は、この規則で落ちる。

**オーナーの決定（2026-12-10。#1828）**:

- このベースの区切り（S5）を、#1826 の①と #1827 の①の前に置く。
- 安全の線は、守れる言い方に改める: **flywheel が用意した「入れる経路」は、人の承認の後にしか通れない。** ワークスペースの定義では `allow_pr_merge` を誤りにする。スクリプトやエージェントが勝手に入れる抜け道は、GitHub のブランチ保護に任せると仕様に明記する（当面の利用者はオーナーだけ）。（この言い方は、下の「追記 2」で、既定ブランチと統合ブランチに書き分けた。）
- バージョンは、汎用の仕組みを作らない。いまの標準（`ticket`）と簡略（`ticket-light`）を、そのまま「過去のバージョン」として扱う。
- 既存のワークスペースの `.flywheel/flows/`（同じ名前でシステムを置き換える定義・共有の指示文の置き場）は、直さなくてもいままでどおり読めて動く。
- 複製の受入基準に「複製したフローのプロンプトを直しても、元と他のフローは変わらない」「複製した直後は、元と同じ振る舞いをする」を入れる。

**オーナーの決定（2026-12-10。仕様の下書きの問いへの答え。#1828 の「追記」）**:

- ハッシュを作る作業は、実績の評価（#1254）の側に寄せる（両方で作ると衝突するため）。S5 は、フォルダーの形にしたあともそのハッシュが正しく変わること（複製したフローのプロンプトを直すとハッシュが変わる）を確かめる。#1254 のハッシュがまだ main に無いときは、#1254 を先に入れる。（「サブエージェントの定義がハッシュに入ることを確かめる」は、「追記 2」で取り下げた。）
- 写したサブエージェントの定義は、S5 では実行に使わない。複製の口は `agents/` へ写して控えるまでにし、実行はいままでどおりプラグインの定義を使う。フォルダーの定義を実行に使うのは #1826 の②（レビュー役の移し替え）で扱う。②で `@名前` が指す定義は実行・検査・ハッシュに使うようになった（`docs/features/subagent-definitions.md`。控えとしたこの記述は S5 の時点の記録）。それまで「写しを直しても振る舞いは変わらない」と手引きに明記する。
- 統合ブランチへ入れるステップを、機械のステップに置き換える。システムの ticket 系の、LLM が `/pr-merge` で統合ブランチ宛ての PR を入れるステップを、flywheel の機械のステップ（いまの `land` と同じ種類）に置き換え、システムの定義から `allow_pr_merge` を無くす。いまのマージのステップが行っている確かめ（CI の結果・レビューの指摘の残り・宛先の確認など）を実物から書き出し、置き換えた後も 1 つも落とさない。「システムのフローの中身を変えない」は、このステップに限って外す。
- 名前で切り替わる振る舞いを複製が元と同じに受けることは、出力で比べて確かめる（同じステップの結果を入れたとき、複製したフローの実行が出すものが、元のフローの実行のものと一致する）。
- 手引きの書き先は `internal/flow/README.md`。フォルダーの形・表示名・複製の手順・読み取りの口・安全の線の節があることを、受入基準の 1 行にして完了の検証で確かめる。

**オーナーの決定（2026-12-10。#1828 の「追記 2」）**:

- 語は「ハッシュ」に統一する。「指紋」「印」と書かない。仕様・文書・コマンドの出力のどれも同じ。
- 統合ブランチへ入れる機械のステップが受け取る「入れてよい中身」: 定義の検査の規則 7 に例外を足す。既定ブランチ宛てを拒む設定（`forbid_default_base`）の機械のステップに限り、直前の LLM の確かめのステップが返した PR の先頭を受けてよい。規則の改定・その検査のテスト・§6.2 の改定を S5 の範囲に入れ、「システムの 6 つの定義が `flywheel flow check` を通る」を受入基準に足す。（§6.2 の改定は、下の「追記 3」で取り下げた。）
- 安全の線は書き分ける: **既定ブランチへ入れる経路は人の承認の後だけ。統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る。**
- サブエージェントの定義をハッシュの材料に入れる作業は、S5 でも #1254 でも行わない。レビュー役を flywheel へ移す区切り（#1826 の②）で入れる。それまでは、プラグインを上げてサブエージェントの中身が変わってもハッシュは変わらない（手引きに明記する）。S5 が確かめるのは「フォルダーの形にした後も、複製したフローのプロンプトを直すとハッシュが変わる」こと。

**オーナーの決定（2026-12-10。#1828 の「追記 3」）**:

- 定義の検査の規則 7 に足す例外は、flywheel の文書にだけ書き、claude-harness のリポジトリは触らない。例外の対象・許す形・許さない形・理由は `internal/flow/README.md` に書く。flywheel のコードのコメントが例外の説明として claude-harness の §6.2 を引く箇所は、flywheel の文書を指すように直す。

### S6 の背景（masanami/flywheel#1826 の移す順の③）

- 実装のステップの中身（設計・TDD・確かめ・レビューの呼び方）は claude-harness のスキルとエージェントの中にあり、flywheel のフローの定義からは見えず、測れず、差し替えられない。#1826 は、部品（実装役・スキル・レビュー役・スクリプト）を flywheel の側へ移すと決め、移す順を ①実装役と TDD → ②レビュー役と、指摘を疑う役 → ③E2E・品質チェック・CI 待ちのスクリプト → ④レビュー対応・マージ → ⑤仕様の下書きの役とスキル とした。S6 はこの③にあたる。①（課題 C-82）は main に入り済みで、新しい標準のフローは `ticket-v2`（`internal/flow/assets/files/workflows/ticket-v2.yaml`。指示文は `prompts/ticket-v2-*.md`。S1 の時点の定義の説明は「（開発中）」で、S6 で外した）。サブエージェントの定義を渡す仕組み（`claude --agents`・`@名前`）は①ではなく②（課題 C-83）で作る。
- `ticket-v2` の E2E のステップ（`e2e`）の指示文 `prompts/ticket-v2-e2e.md` は、`claude-harness:create-e2e` スキル（`/create-e2e`）に頼っている。`prompts/ticket-v2-e2e.md` を指す定義は `ticket-v2` だけ。
- `ticket-v2` の品質ゲートのステップ（`quality`）は `run: quality-gate`（`scripts/quality-gate.sh`）で、このスクリプトは宣言のゲートをプラグインの `quality-check-runner.sh`（`HARNESS_SCRIPTS_DIR` の下）に渡し、宣言にゲートの `dir` があるときはプラグインの版（5.6.0 以上）を確かめている。実行してよい実行系の一覧も、プラグインの `config/command-allowlist.txt` にある。ワークスペースの `.flywheel/quality-gates.yaml` に対象のリポジトリのリストがあれば、`scripts/workspace-quality-gate.sh` へ回す。
- `ticket-v2` の CI 待ちのステップ（`ci`）は `run: ci-wait-pr`（`scripts/ci-wait-pr.sh`）で、このスクリプトはプラグインの `ci-wait.sh` と `ci-trigger.sh`（`HARNESS_SCRIPTS_DIR` の下）を呼ぶ包みである。
- このため、プラグインが無いと、機械のステップ（品質ゲート・CI 待ち）が動かない。
- いまの仕様（S1。決定 2026-11-28 オーナー）は「出力の型とつなぎのスクリプトは、ワークスペースに置けない」で、S5 もフォルダーの中の `scripts/` を誤りにしている（`internal/flow/definition.go` の `forbiddenWorkspaceDirs`）。利用者は機械のステップを足せない。#1826 はこれを改め、フローから利用者のスクリプトを呼べるようにすると決めた。
- #1254 のハッシュ（`content_sha256`。`internal/flow/content_hash.go`）は、定義の YAML と、定義が指す指示文・出力の型・定義のルートの `scripts/` の下のスクリプト（と、そこから `$(dirname "$0")/<相対パス>.sh` の書き方で呼ぶ・読み込むスクリプト）から作る。プラグインのスクリプトと、`.sh` でないファイル・ほかの書き方で指したファイルは入らない。

**オーナーの決定（2026-12-10。#1826 の「オーナーの決定」のうち S6 に関わる分）**:

- E2E は独立のステップのまま。実物を動かす確かめに絞る。
- スクリプトは機械のステップの中身。フローから利用者のスクリプトを呼べるようにする（11-28 の決定を改める）。機械が担保する部品（承認した中身と同じものを入れる・宛先の最新を含む・人の承認）は差し替えられない。
- 標準のフローは安全な側に倒す（PR の CI があれば待つ。無ければ素通り）。試験の段はリポジトリの宣言で持つ。
- 「委譲を丸ごとプロンプトに任せる形」も最小のフローとして用意する。その場合も、品質ゲート・PR・レビュー待ちは機械のステップで残す。
- 利用者が複製したフローは、flywheel を上げても自動では変えない。
- claude-harness は直さない。

**オーナーの決定（2026-12-10。計画のレビュー〔Fable と Codex〕を受けた決定。上と食い違う所はこちらを優先）**:

- 利用者のスクリプトを呼ぶ口は、安全の線の新しい言い方（flywheel が用意した入れる道は、人の承認の後にしか通れない。スクリプトの抜け道は GitHub のブランチ保護に任せる）の上で作る。
- 知らせは「派生元より新しい標準が出た」だけにする（複製したフローは変えない）。
- 外せない線は PR・レビュー待ち・マージ。品質ゲートは「丸ごと任せる形」にも入れておくが、複製して外せる。

## ユーザーストーリー

- オーナーとして、システムのフローを写して直したものをワークスペースに置き、次のタスクからその定義で動かしたい。
- オーナーとして、置いた定義が正しいかを、動かす前に確かめたい。
- オーナーとして、定義を壊してしまっても、ほかの仕事が止まらず、どこが悪いかが分かるようにしたい。
- オーナーとして、タスクがどの定義で動いたかを後から確かめたい。
- オーナーとして、レビューの回数と費用を、ステップの記録で見たい。
- オーナーとして、システムやワークスペースのフローを、指示文ごと別の名前で複製し、元を変えずに直したい（S5）。
- オーナーとして、フローに分かりやすい表示名を付け、どのフローのどの中身から複製したかを後から確かめたい（S5）。
- オーナーとして、複製したフローの指示文を直したら、実績の評価（#1254）のハッシュで「別の中身」として見分けられるようにしたい（S5）。
- オーナーとして、どのフローを複製しても、LLM に PR を入れさせる場所が無いようにしたい（S5）。
- 画面（#1827）と実績の評価（#1254）の作り手として、フローの一覧と中身を、フローのパッケージを import せずに JSON で読みたい（S5）。
- オーナーとして、自分で書いたスクリプトを、写して直したフローの機械のステップとして呼びたい（S6）。
- オーナーとして、品質ゲートと CI 待ちを、claude-harness のプラグインの版に左右されずに動かしたい（S6）。
- オーナーとして、分析から実装までを 1 つのプロンプトに任せ、品質ゲート・PR・レビュー待ちだけを機械に残す最小のフローを選びたい（S6）。
- オーナーとして、複製したフローの派生元より新しい標準が flywheel の更新で出たとき、それを知りたい（自分のフローは勝手に書き換えられたくない）（S6）。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 内側のフローの上書きの口（ワークスペースの定義・写す口・確かめる口・壊れた定義の扱い・どの定義で動いたかの記録・外せない線）と、レビューのステップ化 | —（出荷済み） | 出荷済み（「機能要件」の節の S1 の基準） |
| S2 | 自分たちの開発（flywheel のリポジトリ）を flywheel のフローで進める形に切り替える（Tom の宣言の切り替え。この仕様の外の作業として行う） | — | この仕様の外 |
| S3 | ~~外側のフロー（課題の進め方。オーナーの承認のタイミングなど）の上書き~~ 取り下げ（2026-12-08 オーナー。開発特化の決定で前提が無くなった。#266） | — | 取り下げ |
| S4 | 完了の検証をフローのステップにし、上書きできる形で入れる | 未見積もり | 未定 |
| S5 | フローのベース（#1828）: フローごとのフォルダーの置き場（ファイルの形との併存）・表示名・派生元の記録・系統の名前・読み取りの口（`flow list`・`flow show`）・複製の口（`flow copy`。サブエージェントの定義は控えまで）・ワークスペースの定義の `allow_pr_merge` を誤りにする安全の線・システムの `ticket` 系の統合ブランチへ入れるステップの機械のステップへの置き換え・それを通す規則 7 の例外・#1254 のハッシュがフォルダーの形と複製で正しく変わることの確かめ・手引き（`internal/flow/README.md`） | —（出荷済み） | 出荷済み（「機能要件」の節の「フローのベース（S5）の基準」） |
| S6 | 新しい標準のフロー `ticket-v2` の E2E・品質ゲート・CI 待ちの中身を flywheel の資材に移す（プラグインに頼らない）。ワークスペースの定義から利用者のスクリプトを呼べるようにする（置き場・検査・写し・ハッシュ・複製）。最小のフロー `ticket-minimal` をシステムに足す。複製したフローの派生元より新しい標準が出たことを知らせる。文書を直す | 40〜55（資材のスクリプト・写し・指示文・定義 10〜15、`internal/flow` の Go 10〜15、`internal/cli` の手引き 1〜2、試験 15〜20、文書 4） | 「受入基準」の節の全件が通り、`make gate` が通ること |

実装対象: S6

## 機能要件

> この節の `- [ ]` の行は、出荷済みの S1・S5 の基準と、別の仕様（#1862）の基準で、受入基準としては読み取らない（受入基準は「## 受入基準」の節にある S6 の行だけ）。S5・S6 で意味が変わる行には、その旨を添える。S6 の要件は「S6: 〜」の見出しの下にある。

### 定義を置く

- [ ] ワークスペースの `.flywheel/flows/<名前>.yaml` に、フローの定義を丸ごと置ける
- [ ] 組み込みと同じ名前の定義を置くと、その名前のフローで始まる委譲は、すべて置いた定義で動く
- [ ] 組み込みに無い名前の定義は、委譲先の宣言の操作に並べたときだけ、計画を作る判断点（J2）が選べる
- [ ] 置いた定義は、組み込みと同じ検査を通ったときだけ使う
- [ ] 置いた定義の指示文は、ワークスペースの `.flywheel/flows/` の下に置ける。置いていない指示文は組み込みのものを使う（S5: これはファイルの形の定義の規則。フォルダーの形の定義は、フォルダーの中の指示文だけを使う。下の「フローの土台（S5）」）
- [ ] 出力の型とつなぎのスクリプトは、ワークスペースに置けない。定義からは組み込みのものを名前で指すだけ（S6: つなぎのスクリプトはこの決定を改め、ワークスペースの定義から利用者のスクリプトを呼べるようにする。出力の型はいまのまま置けない。決定 2026-12-10 オーナー・masanami/flywheel#1826。下の「S6: 利用者のスクリプト」）
- [ ] 組み込みとの差分だけを書く上書きは受けない

### 写す口と確かめる口

- [ ] `flywheel flow export <名前>` で、組み込みのフローの定義を `.flywheel/flows/<名前>.yaml` に書き出せる
- [ ] `flywheel flow export` は定義だけを書き出し、指示文は書き出さない（置いていない指示文は組み込みの最新を使う。決定 2026-11-28 オーナー）
- [ ] 書き出す先にファイルが既にあるときは、上書きせずに誤りで終わる
- [ ] `flywheel flow check` で、ワークスペースに置いた定義をすべて検査し、悪い所をファイルと場所（行か項目）つきで示す
- [ ] `flywheel flow check` は、すべて通れば 0、1 つでも通らなければ 0 以外で終わる
- [ ] `flywheel flow check` は、定義ごとに、組み込みの置き換えか、新しい名前かを示す

（S5: システムの定義から `allow_pr_merge` が無くなるので、`flow export` で書き出した定義もこのキーを含まず、S5 の安全の線の検査を通る。指示文ごと写すのは、新しい複製の口 `flow copy` が受け持つ。）

### 壊れた定義

- [ ] 置いた定義が検査を通らないとき、そのフローで始まる委譲は始めない
- [ ] そのとき、「あなたを待っているもの」に、どのファイルのどこが悪いかを出す
- [ ] 壊れた定義のフローを使わない委譲と、委譲以外のステップ（取り込み・計画・完了の検証など）は続ける
- [ ] 壊れた定義の代わりに、組み込みの定義で動かすことはしない
- [ ] 定義を直した後のサイクルでは、止めていた委譲を始める

### どの定義で動くか

- [ ] 走っている実行は、始めたときの定義で最後まで動く（途中で定義を置き換えても変わらない）
- [ ] まだ始まっていないタスクは、始めるときの最新の定義で動く（計画の承認は、フローの名前を認めたものとして扱う）
- [ ] 委譲の記録に、ワークスペースの定義か組み込みかと、定義の中身のハッシュを残す（S5 では変えない。中身をすべて含むハッシュを実行の記録に残すのは、実績の評価〔#1254〕の最初の区切り。S6: ワークスペースの定義が利用者のスクリプトを指すときは、そのスクリプトもいまのハッシュ〔`sha256`〕に入る）
- [ ] タスクの詳細の「委譲先の実行」の区画に、「ワークスペースの定義」か「組み込み」かと、ハッシュの先頭を出す（S5 では変えない）

### 外せない線

- [ ] 定義が書く予算の上限が、委譲先の宣言や課題の予算の上限より大きくても、宣言と課題の上限で止まる
- [ ] レビュー・品質の検査・CI を待つステップは、定義から外せる（外した定義も検査を通る）

既定ブランチへ入れるのは、S1 では、いまと同じく完了と反映の承認の後だけ（承認を待つのは外側の流れで、S1 では変えない）。承認を待たずに入れる形は、外側のフローの上書き（S3）で、開発者の判断で選べるようにする、としていた（決定 2026-11-28 オーナー）。S3 は 2026-12-08 に取り下げたので、この形は #1681（既定ブランチへの入れ方を設定で選ぶか）で検討する。

（S6: #1826 の計画のレビューを受けたオーナーの決定（2026-12-10）で、外せない線は PR・レビュー待ち・マージとした。品質ゲートは、最小のフローにも入れるが、複製して外せる。PR・レビュー待ち・マージは、システムの `ticket-v2`・`ticket-minimal`（と、それを複製した直後のフロー）が持つことで守り、定義の検査では断らない〔2026-12-13 オーナーの決定〕。上の「レビュー・品質の検査・CI を待つステップは、定義から外せる」は変えない。詳しくは下の「S6: 外せない線（PR・レビュー待ち・マージ）」。）

**有効な定義は人が決める（方針・決定 2026-11-28 オーナー）**: 将来、学習のサイクルで AI がフローを直すときも、AI は定義の案を作るまでとし、どの定義を有効にするかは人が決める。S1 では、ワークスペースに定義を置くこと（ワークスペースの Git に履歴が残る）が有効にすることにあたる。S6 で置けるようにする利用者のスクリプトも同じで、ワークスペースに置くことが有効にすることにあたる。

**安全の線（S5。決定 2026-12-10 オーナー。#1828 と「追記 2」）**: **既定ブランチへ入れる経路は、人の承認の後だけ。統合ブランチへは、flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る。** flywheel が守るのは次の 4 つ。

- 既定ブランチへ入れる経路（`land` の段と反映）は、いまと同じく完了と反映の承認の後にしか通らない（core が持つ。定義からは外せない）。人の承認を経ずに先頭を受けられる `land`（規則 7 の例外）は、`forbid_default_base` が真で、既定ブランチ宛ての PR を入れない段だけ。
- 統合ブランチへ入れる経路は、確かめのステップ（`merge-review`。`llm`）が「入れてよい」と返し、機械のステップ（`merge`。`land`）が、PR の先頭がその確かめた先頭（`reviewed_head`）と一致し、宛先が既定ブランチでないことなどを確かめた後にしか通らない（下の「S5: 統合ブランチへ入れるステップ」「S5: 規則 7 の例外」）。これは、人の承認を経ずに入れる道（レビュー待ちの `ready` から進む道）のこと。完了の検証と承認を通した先頭を添えたレビュー待ちの `land` は、どのフローでもこの確かめのステップを通らない。システムのフロー `ticket-light-v2` は `merge-review` と `merge` を持たず、統合ブランチへもレビュー待ちの `land` だけで入る（`docs/features/ticket-light-v2.md`）。
- ワークスペースの定義（ファイルの形・フォルダーの形のどちらも）では、`llm` のステップに `allow_pr_merge` を書くことを、値に関わらず定義の検査の誤りにする。
- システムの定義からも `allow_pr_merge` を無くし、統合ブランチへ PR を入れる操作は、flywheel の機械のステップ（`pull-request` の種類の `land`。確かめと入れる操作が 1 つの段の中にある）だけが行う。どのフローの `llm` のステップにも `gh pr merge` の拒否が渡る（S5 の前に始めた実行の移行の扱いを除く。下の「S5: 統合ブランチへ入れるステップ」）。

スクリプトやエージェントが、flywheel の柵（コマンドの形で当てる拒否。`gh api`・別の形の `git push` などは抜けられる）の外で勝手に入れる抜け道は、flywheel では塞がず、GitHub のブランチ保護に任せる。当面の利用者はオーナーだけなので、この線で足りるとする。（S6: 利用者のスクリプトもこの抜け道の側に入る。利用者のスクリプトの実行には柵を掛けず、後から気づける記録〔定義とスクリプトのハッシュ・ログ・ワークスペースの Git の履歴〕を残す。下の「S6: 利用者のスクリプト」と「クリティカル設計決定」の「利用者のスクリプトの実行には柵を掛けない」。）

### 昇格前の品質検査（#1434）

- システムの `reflect` は、統合ブランチを反映先へ上げる前に、その先頭のフル検査を機械のステップで行う。失敗したら上げず、検査結果をフローの記録に残す。
- 既存の `.claude-harness/promotion-gate.json` のコマンドを使う。宣言が無いリポジトリでは従来の品質検査を行う。反映先の取り込みで先頭が変わったら、検査をやり直す。検査済みの先頭と承認した先頭が異なる場合は上げない。
- ワークスペースの `reflect` 定義でこの検査を外せる。外側の core は検査の有無を強制しない。統合ブランチを使わない課題は、従来どおりタスク PR でフル検査を行う。
- 完了と反映の承認、反映先と承認したコミットの検査は従来どおり。

（S6: `reflect` の昇格前の品質検査〔`scripts/promotion-gate.sh`〕は、いまの `scripts/quality-gate.sh` を呼ぶまま変えない。プラグインに頼らない形へ移すのは、この仕様の外。）

### レビューのステップ

- [ ] 組み込みの実装のフロー（標準と簡略）では、セルフレビューを実装のステップの外の、レビューのステップとして行う（レビュー → 直す → レビュー…）
- [ ] レビューのステップは、結果を「直すべき指摘あり」「直すべき指摘なし」「レビューを最後まで行えなかった」のどれかで返す
- [ ] 結果ごとの次のステップは定義（YAML）の遷移に書く。ループするか（指摘ありを直すステップへ向けて、レビューへ戻す）、ループしないか（指摘ありをそのまま先へ進める）も、遷移の書き方で決まる
- [ ] レビューへ戻る回数の上限は定義に書き、システムが数える
- [ ] 「直すべき指摘」とみなす重さの境目（既定は中以上）は、レビューのステップの入力として定義に書ける
- [ ] 上限に達しても直すべき指摘が残るとき、またはループしない定義で指摘があるときは、残った指摘を PR に載せて先へ進む
- [ ] レビューを最後まで行えなかったときの進み方（止める・もう一度レビューする）も、定義の遷移に書く（組み込みの定義は、いまと同じく PR へ進めずに止める）
- [ ] レビュアーの構成（どのレビュアーを使うか、指摘を疑う役を置くか）は、レビューのステップの入力として定義に書く
- [ ] 標準のフローの既定は、レビュアー 2 体（コード・設計）と指摘を疑う役、レビューへ戻る回数の上限は 3（最初のレビューと合わせて最大 4 回レビューする）
- [ ] 簡略なフローの既定は、レビュアー 2 体（コード・設計）、指摘を疑う役なし、レビューへ戻る回数の上限は 1（最初のレビューと合わせて最大 2 回レビューする）
- [ ] 標準のフローの Codex のレビューは、実装のステップではなく、レビューのステップで、レビュアーと並べて行う（決定 2026-11-28 オーナー）
- [ ] Codex のレビューを使うかは、レビューのステップの入力として定義に書く（標準のフローは使う・簡略なフローは使わない）
- [ ] レビューの 1 回ごとに、ステップの記録（費用・時間・指摘の数）が残り、タスクの詳細で見える
- [ ] レビューのステップを通らずに PR へ進む実行は、レビューのステップを外した定義を使ったときだけにする（組み込みの定義では、いまと同じくレビューを省けない）

### レビュー対応の続ける待ち（`review-continue`。#1862）

仕様の全文は [レビュー対応の「続けるだけ」の待ち](review-continue.md)。ここでは、フローの定義の側（組み込みの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` の 6 つ）が持つ決まりを書く。`reflect`・`spec-draft` の定義は変えない。新しい並びの標準（`ticket-v2`）には、後から同じ形を写した（flywheel#1901 のオーナーの決定。下の「6 定義」の決まりは `ticket-v2` にも当てはまり、`ticket-v2` の `respond` も `schemas/respond-result-continue.json` と `prompts/ticket-respond-continue.md` を使う）。

- **`continue_only`**: レビュー対応のステップ（`respond`）の `outcome` は `pushed`・`no_change`・`needs_human`・`continue_only` の 4 値。`continue_only` は、この段でコミットを足しておらず、コード・計画・範囲を変えずに同じステップを回し直す（品質の検査のやり直し・途中の作業の続き）だけで進む見込みのときだけ返す。設計の変更・重大な指摘・この段の変更と関係しうる検査の失敗・push できない・人の決定が要るときは、今までどおり `needs_human`。`continue_only` のときも `human_question` は空にしない。
- **出力の型と指示文の置き場**: 6 定義は、`outcome` に `continue_only` を足した出力の型 `schemas/respond-result-continue.json` を使う。指示文は、Codex の版が `prompts/codex-ticket-respond.md` を書き換え、Claude の版（`ticket`・`ticket-light`）は `prompts/ticket-respond-continue.md`（`ticket-respond.md` の写しに `continue_only` の決まりを足したもの）を使う。続ける待ちを足す前の `schemas/respond-result.json` と `prompts/ticket-respond.md` は書き換えない（この待ちを足した時点では `ticket-v2` が共用していた。型に値を足すと、`ticket-v2` の `respond` が全部の `outcome` に遷移を持つ検査に落ちるうえ、`ticket-v2` の指示文が返せない値を勧めることになる）。
- **ゲート `review-continue`**: `kind: gate`・`type: input`・`decider: any`・`inputs: [respond, abort]`。`respond` の `continue_only` はここへ進み、待ちの detail は `respond` が返した `human_question`。`contract_kind` は書かず、契約では `kind: answer`（`resolvable_by` なし）で見える。`land`・`ready` は入力に持たない（このゲートから宛先へ入れる道は無い）。
- **戻り方**: `respond` を渡すと、`respond` へ戻る。添え書き（`note`）は直前の `human_question`、出どころの印（`note_source`）は定数 `continue`（ゲートの添え書き `$gate.note` は使わない。答える者が人とは限らない）。戻れる回数は `limits.continue: 2`（この unit の累計。時間切れの待ちの `step_continue` とは別）で、尽きたら `respond` へ戻らず `review-human` で止まる（detail は直前の `human_question`）。`abort` は失敗の値 `aborted_by_caller` で終わる（人が答えたとは限らないので `aborted_by_human` と分ける）。
- **ゲートの欄 `run_record_basis`**: 真偽（既定は偽）。真のゲートの待ちは、契約の `requested_action` に `run_record_basis: true` を出す（偽・ゲートでない待ちでは欄を出さない）。答える側が、その待ちを出した実行の記録を根拠に示してよい印で、組み込みでは、6 定義の `review-continue` と、実装のフロー 4 定義（`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`）の品質検査の待ち（`quality-failed`・`quality-stalled`。S3）が真。`ci-pending`・人あてのゲート・`review` と AI のステップの時間切れの待ちは偽。`decider: human` のゲートと `type: observe` のゲートに真を書いた定義は、定義の検査で断る（人あてのゲートの待ちは AI へ回らないので、印が意味を持たない）。
- **ゲートの欄 `delegate_inputs`**（C-162 S1）: 入力の名前の並び（既定は無し）。任せるモード（`delegated`）のとき、`decider: human` のゲートの待ちを SV が先に受けてよい入力を宣言する。組み込みでは `design-deviation`・`implement-deviation` が `[follow-decision]`。検査: `type: input` で `decider: human` のゲートにだけ書ける。各要素は `inputs` の中の名前で、`on` が `fail` で実行を終える入力（`abort` など）は書けない。契約の `requested_action.delegate_inputs` に同じ並びを出す（書かないゲート・ゲートでない待ちでは欄を出さない）。答える口は `flywheel flow approve --supervisor-action`（チャネル `supervisor`）で、契約の `requested_action` には、その待ちが開いた時刻 `gate_opened_at` も出し（SV が見た関門と同じ関門だけを解くための印。`flow approve --gate-opened-at` で渡す）、契約には任意の最上位の欄 `gate_resolved` を足し、この口が関門の解決を記録できたときだけ真にする（記録した後に続きの切り離しが失敗しても真で、終了コードは 0）。
- **人あてのゲートは AI が答えない**: `review-human`・`human-merge`・`design-deviation` などの `decider: human` のゲートは、`decider`・入力を変えない。統合ブランチへマージできなかった待ち（`merge-review` の `blocked`、`merge` の `mismatch`・`blocked`）と `respond` の `needs_human` は、今までどおり `review-human` へ進む。AI が先に受ける待ちは、定義で `decider: any`（か `parent`）のゲートとして分ける。`review-continue` から進める先は `respond`（その後は品質ゲート → PR の更新 → CI → レビュー待ち）だけで、既定ブランチ・統合ブランチへ入れる操作に届かない。
- **変えないもの**: 時間切れの待ち（`respond-stalled` など。`decider: any`・`limits.step_continue`）の振る舞い、`review`・`review-human`・`respond-stalled` から `respond` へ進む既存の経路の `note_source`。

- [ ] 6 定義の `respond` の出力の型で、`outcome` の許す値は `pushed`・`no_change`・`needs_human`・`continue_only` である
- [ ] 6 定義に `review-continue`（`kind: gate`・`type: input`・`decider: any`・`inputs: [respond, abort]`）があり、入力に `land`・`ready` を持たない
- [ ] `respond` が `continue_only` を返すと `review-continue` で止まり、待ちの detail に `human_question` が載る。`needs_human`・`merge-review` の `blocked`・`merge` の `mismatch`・`blocked` は今までどおり `review-human` で止まる
- [ ] `review-continue` の待ちは、契約の `requested_action` で `kind: answer`・`resolvable_by` なし・`run_record_basis: true` で出る。`review-human`・`ci-pending` の待ちは `run_record_basis` を出さない
- [ ] `review-continue` で `respond` を渡すと、`respond` は `note` に直前の `human_question`、`note_source` に `continue` を受けて走る。レビュー待ちから `respond` へ進む既存の経路の `note_source` は `review` のまま
- [ ] `review-continue` から `respond` へ戻るのが unit で 3 回目になるときは、`respond` へ戻らず `review-human` で止まる。`abort` は `aborted_by_caller` で終わる
- [ ] `run_record_basis: true` を持つゲートは、6 定義では `review-continue` だけ（S3 で、実装のフロー 4 定義の `quality-failed`・`quality-stalled` も持つ。`ci-pending` は持たない）。`decider: human` のゲートと `type: observe` のゲートに真を書いた定義は、定義の検査で断られる

### フローのベース（S5）

基準は下の「フローのベース（S5）の基準（出荷済み）」。ここでは利用者から見える振る舞いをまとめる。

- **フローごとの置き場**: `.flywheel/flows/<内部の名前>/` に、1 つのフローの定義（`flow.yaml`）・指示文（`prompts/`）・このフローのサブエージェントの定義の控え（`agents/<名前>.md`）・このフローだけのスキル（`skills/<名前>/`。`docs/features/flow-skills.md`）・表示名と派生元と取り込んだスキルのコピー元（`flow.json`）・派生元の控え（`origin/`）をまとめて置ける（以下「フォルダーの形」）。いまの `.flywheel/flows/<名前>.yaml` と共有の `.flywheel/flows/prompts/`（以下「ファイルの形」）は、直さずにいままでどおり読めて動く。フォルダーの形の定義は、フォルダーの中の指示文だけを使い、共有の置き場やシステムの指示文へは落ちない（複製と元が同じ指示文のファイルを指さないため）。（S6: 利用者のスクリプトも同じ規則で、フォルダーの形は `<フォルダー>/scripts/`、ファイルの形は共有の `.flywheel/flows/scripts/` に置く。下の「S6: 利用者のスクリプト」）
- **サブエージェントの定義は控えまで**（S5 の時点。②で、指示文の `@名前` が指す定義は実行・検査・ハッシュに使うようになった。`docs/features/subagent-definitions.md`）: `agents/` の定義は、S5 では実行・検査・ハッシュに使わない。`llm` のステップの `agent` は、いままでどおりプラグインの定義（`agent: claude-harness:<名前>`）で起動する。`agents/` の写しを直しても振る舞いは変わらない（手引きに明記する）。フォルダーの定義を実行に使うのは #1826 の②（レビュー役の移し替え）。
- **内部の名前と表示名**: 内部の名前（いまの規則: 英小文字で始まり、英小文字・数字・`-` だけ）とは別に、表示名を持つ。フォルダーの形は `flow.json` の `display_name`、ファイルの形と `flow.json` の無いフォルダーの形は内部の名前、システムは flywheel が持つ表（`ticket`＝「標準」・`ticket-light`＝「簡略」・ほかは内部の名前）。
- **スキルの記録**（`flow.json` の `skills`）: `flywheel flow skill-import` が、取り込んだスキルごとに、コピー元の場所（ホームの下は `~/`）・中身のハッシュ・時刻・flywheel の版を書く（記録はハッシュに入れない）。`flow copy` は元の `skills/` の全部と、この記録を新しいフローへ写す（`origin/` には入れない）。`flow show --json` は、ステップごとの `skills` と、フローが持つスキルの一覧（コピー元・取り込んだ時刻・使うか）を出す。
- **派生元の記録**: 複製したフローの `flow.json` に、どのフローのどの中身（#1254 のハッシュ）から、どの版の flywheel で、いつ複製したかを残す。複製した時点の元の定義と指示文とサブエージェントの定義の写しを `origin/` に残す（実行には使わない）。
- **中身をすべて含むハッシュ**: 実績の評価（#1254）の最初の区切りが作り、実行の記録に残す（定義・解決した指示文〔システムを使った分も〕・出力の型・スクリプトを含む）。S5 は作らない。S5 は、そのハッシュが、フォルダーの形の定義では `<フォルダー>/prompts/` の指示文から作られ、複製したフローの指示文を直すと変わることを確かめる。サブエージェントの定義（プラグインの定義もフォルダーの `agents/` も）は、S5 でも #1254 でもハッシュの材料に入れない。入れるのは #1826 の②（レビュー役を flywheel へ移す区切り）。それまでは、プラグインを上げてサブエージェントの中身が変わっても、#1254 のハッシュは変わらない（手引きに明記する）。
- **定義を読み取る口**: `flywheel flow list --json`（フローの一覧）と `flywheel flow show <名前> --json`（1 つのフローの中身: ステップ・種類・行き先・戻りと上限・条件・指示文の場所・検査の結果）。ストアを開かず、ファイルを変えない。画面のサーバー（#1827）は、core が `flow check` を呼ぶのと同じく、同じ実行ファイルを子プロセスで呼んで読む。
- **複製の口**: `flywheel flow copy <元の名前> [--name <内部の名前>] [--display-name <表示名>]`。システムかワークスペースのフローを、指示文とサブエージェントの定義（控え）ごと、別の名前のフォルダーの形でワークスペースへ複製する。（S6: 元が利用者のスクリプトを指すときは、そのスクリプトも写す。）
- **統合ブランチへ入れるステップ**: システムの `ticket` 系では、統合ブランチ宛ての PR を、LLM のステップではなく flywheel の機械のステップが入れる。LLM のステップは、いまのマージのステップが行っている確かめのうち、機械にできないもの（レビュー・指摘の意味の判断など）を行い、入れてよいかと確かめた PR の先頭を返すだけになる。機械のステップは、その先頭と PR の先頭が一致するときだけ入れる。複製したフローも同じ定義の写しなので、元と同じ振る舞いになる。
- **過去のバージョン**: 汎用の版の仕組みは作らない（オーナーの決定）。いまの `ticket`・`ticket-light` は、内部の名前を変えずにシステムとして残し、一覧にもいまの名前で出る。#1826 の新しい標準は別の内部の名前で足し、そのときに `ticket`・`ticket-light` が「過去のバージョン」にあたる。過去のバージョンであることを一覧に出すか・表示名を変えるかは #1826 と #1827 で決める（S5 では一覧の形に版の欄を足さない）。中身の違いは #1254 のハッシュで見分ける。

### フローのベース（S5）の基準（出荷済み）

> S5 の仕様で「受入基準」の節に置いていた基準。S5 は出荷済みなので、ここへ移した（中身は変えていない）。

#### フローごとの置き場（S5）

- [ ] `.flywheel/flows/<名前>/flow.yaml` に置いた定義は、`flywheel flow check <名前>` で検査され、通れば `ok` が true になる
- [ ] フォルダーの形の定義の `kind` は、組み込みと同じ名前なら `replace`、組み込みに無い名前なら `new` になる
- [ ] フォルダーの形の定義を委譲先の宣言で使うと、委譲はその定義で始まり、実行の記録の `definition.source` が `workspace` になる
- [ ] フォルダーの形の定義の `prompt` が指す指示文が `<フォルダー>/prompts/` に無いときは、共有の置き場や組み込みに同じ名前があっても、検査を通らずそのパスを示す
- [ ] フォルダーの形の定義の最上位の `id` がフォルダーの名前と違うと、検査を通らない
- [ ] 同じ名前の `.flywheel/flows/<名前>.yaml` と `.flywheel/flows/<名前>/flow.yaml` が両方あると、その名前の定義は検査を通らず、両方のパスを示す
- [ ] `.flywheel/flows/prompts/` は、中に `flow.yaml` があってもフローとして一覧・検査に出ない
- [ ] フォルダーの形の定義の中に `schemas/` か `scripts/` があると、検査を通らない（S6: `scripts/` は利用者のスクリプトの置き場として置けるように改める。`schemas/` はいまのまま）
- [ ] フォルダーの形の定義で始めた実行は、始めた後にフォルダーの `flow.yaml` や `prompts/` を書き換えても、始めたときの写しで最後まで動く
- [ ] ファイルの形の定義（`.flywheel/flows/<名前>.yaml` と共有の `.flywheel/flows/prompts/`）は、`allow_pr_merge` を書いていなければ、直さずに S5 の前と同じ検査の結果と同じ `sha256` で通る

#### 表示名（S5）

- [ ] フォルダーの形の定義の `flow.json` の `display_name` が、`flow list` と `flow show` の `display_name` に出る
- [ ] ファイルの形の定義と、`flow.json` の無いフォルダーの形の定義の表示名は、内部の名前になる
- [ ] 組み込みの表示名は、`ticket` が「標準」、`ticket-light` が「簡略」、ほかの組み込みは内部の名前になる
- [ ] `flow.json` の `display_name` が空（空白だけを含む）・改行か制御文字を含む・100 文字を超える、のどれかなら、その定義は検査を通らない
- [ ] `flow.json` に知らないキーがあるか JSON として読めないと、その定義は検査を通らない

#### #1254 のハッシュの確かめ（S5。ハッシュは #1254 の最初の区切りが作るもの）

- [ ] フォルダーの形の定義で、`<フォルダー>/prompts/` の指示文の中身だけを変えると、その定義の #1254 のハッシュが変わる
- [ ] フォルダーの形の定義の #1254 のハッシュは、共有の置き場（`.flywheel/flows/prompts/`）や組み込みにある同じ名前の指示文の中身を変えても変わらない
- [ ] 複製したフローの `prompts/` の指示文を書き換えると、複製したフローの #1254 のハッシュが変わる

#### 読み取りの口（S5）

- [ ] `flywheel flow list --json` は、組み込みとワークスペースのフローを内部の名前の昇順に返す
- [ ] `flow list` は 1 つの名前に 1 件だけを返す
- [ ] `flow list` の各件は `name`・`display_name`・`source`・`kind`・`layout`・`path`・`description`・`derived_from`・`lineage`・`ok`・`problems`・`content_sha256`・`sha256` を持つ
- [ ] `flow list` と `flow show` の `content_sha256` は、同じ定義の #1254 のハッシュの値と同じになる
- [ ] ワークスペースの定義が組み込みと同じ名前なら、`flow list` にはワークスペースの定義の 1 件だけが `kind` `replace` で出る
- [ ] 検査を通らない定義も `flow list` に出て、`ok` が false、`content_sha256` が空になる
- [ ] 検査を通らない定義があっても、`flow list` の終了コードは 0 になる
- [ ] `flywheel flow show <名前> --json` は、ステップを定義の宣言順に、`id`・`kind`・`description`・`engine`・`prompt`・`agent`・`select_value`・`transitions` を持つ要素で返す
- [ ] `flow show` の `transitions` は、ステップの `on` の宣言順に、`outcome`・`to_kind`・`to`・`reason`・`limit`（上限の名前と値）・`retry`・`exhausted` を持つ
- [ ] `flow show` の `llm` のステップの `prompt` は、定義からの相対パス・読んだファイルの絶対パス・出どころ（`folder`・`workspace_shared`・`builtin`）を持つ
- [ ] `flow show` の `llm` のステップの `agent` の `file` は、フォルダーの形の定義でも、プラグインのサブエージェントの定義の絶対パスになる
- [ ] `flow show` は検査の結果を `check`（`ok` と、ファイル・行・理由の `problems`）に持つ
- [ ] `flow show` は、検査を通らない定義でも構文が読めればステップを返して 0 で終わる
- [ ] `flow show` に、ワークスペースにも組み込みにも無い名前を渡すと、0 以外で終わり、標準出力に何も出さない
- [ ] `flow list` と `flow show` は、Codex を主にしたワークスペースでも名前を読み替えず、渡した名前（`ticket` なら `ticket`）の定義を返す
- [ ] `flow list` と `flow show` を実行しても、ワークスペースと `.flywheel/flow/` の下のファイルは作られず変わらない
- [ ] プラグインを解決できないとき、`flow list` は JSON を出して 0 で終わり、各定義の `ok` を false にして理由を `problems` に入れる
- [ ] プラグインを解決できないとき、`flow show` は JSON を出して 0 で終わり、`check.ok` を false にして理由を `check.problems` に入れる

#### 複製の口（S5）

- [ ] `flywheel flow copy <元の名前>` が成功すると、0 で終わり、`.flywheel/flows/<新しい名前>/flow.yaml` ができる
- [ ] `flywheel flow copy <元の名前>` が成功すると、`.flywheel/flows/<新しい名前>/prompts/` ができる
- [ ] `llm` のステップに `agent` を持つフローを `flywheel flow copy` で複製すると、`.flywheel/flows/<新しい名前>/agents/` ができる
- [ ] `flywheel flow copy <元の名前>` が成功すると、`.flywheel/flows/<新しい名前>/flow.json` ができる
- [ ] `flywheel flow copy <元の名前>` が成功すると、`.flywheel/flows/<新しい名前>/origin/` ができる
- [ ] `flywheel flow copy` が成功すると、標準出力に新しいフォルダーの絶対パスを 1 行出す
- [ ] `llm` のステップに `agent` を持つフローを複製すると、`agent` が指すサブエージェントの定義が新しいフォルダーの `agents/<名前>.md` に、元が実行に使うプラグインの定義とバイト単位で同じに写る
- [ ] 複製したフローの `llm` のステップは、`agents/` に同じ名前の定義があっても、元と同じくプラグインのサブエージェント（`agent` に書いた `claude-harness:<名前>`）で起動する
- [ ] 複製したフローの `agents/` の定義を書き換えても、そのフローの検査の結果と、そのフローで始めた実行の起動の引数は変わらない
- [ ] 組み込みのフローを複製すると、元の `llm` のステップが指す組み込みの指示文がすべて、同じ相対パスで新しいフォルダーの `prompts/` に写る
- [ ] ファイルの形のワークスペースのフローを複製すると、共有の置き場から読んでいた指示文も、組み込みから読んでいた指示文も、新しいフォルダーの `prompts/` に写る
- [ ] `--name` を渡さなければ、新しい内部の名前は `<元の名前>-copy` になり、それが使われていれば `-copy-2`・`-copy-3` と、組み込みとワークスペースのどのフローとも重ならない最初のものになる
- [ ] `--display-name` を渡さなければ、新しい表示名は「<元の表示名> のコピー」になり、それがほかのフローの表示名と重なれば「<元の表示名> のコピー 2」「<元の表示名> のコピー 3」と重ならない最初のものになる
- [ ] `--name` に、使われている名前・名前の規則に合わない名前・`prompts` を渡すと、何も作らずに 0 以外で終わる
- [ ] `--display-name` に、表示名の規則に合わない値か、ほかのフローの表示名と同じ値を渡すと、何も作らずに 0 以外で終わる
- [ ] 元の定義が検査を通らなければ、何も作らずに 0 以外で終わる
- [ ] 複製した `flow.yaml` の最上位の `id` は新しい内部の名前になる
- [ ] 複製した直後のフローは、`flow check` を通る
- [ ] 複製した直後のフローの `flow show` の `steps` は、元の `flow show` の `steps` と、`prompt` の読んだファイルの絶対パスと出どころを除いて同じになる
- [ ] 複製した直後のフローの `prompts/` の各指示文は、元が読んでいた指示文とバイト単位で同じになる
- [ ] 複製した直後のフローで始めた実行は、実行の記録（`run_started` の `definition.lineage`）に元と同じ系統の名前を残す
- [ ] 同じステップの結果（レビューの結果など）を入れたとき、`ticket-codex` を複製したフローの実行が出す標準のレビューの指摘のまとめ（ステップの出力と outcome）は、`ticket-codex` の実行が出すものと一致する
- [ ] 同じステップの結果を入れたとき、`ticket-codex-claude-review` を複製したフローの実行が出す標準のレビューの指摘のまとめ（ステップの出力と outcome）は、`ticket-codex-claude-review` の実行が出すものと一致する
- [ ] 同じステップの結果を入れたとき、`spec-draft-codex` を複製したフローの実行の契約の出力は、`spec-draft-codex` の実行の契約の出力と、実行ごとに違う欄（実行の識別・時刻・定義の名前と出どころ・`sha256`・#1254 のハッシュ）を除いて一致する
- [ ] 複製した直後のフローで始めた実行は、同じ入力（同じステップの結果の並び）に対して、元のフローで始めた実行と同じステップを同じ順にたどる
- [ ] 組み込みの `ticket` 系を複製したフローで、統合ブランチ宛ての実行がレビュー待ちから `ready` で進むと、元のフローと同じく `merge-review` と `merge`（`pull-request` の `land`）を通って統合ブランチへ入る
- [ ] 組み込みの `ticket` 系を複製したフローの実行では、どの `llm` のステップにも `gh pr merge` の拒否が渡る
- [ ] 複製したフローの `prompts/` の指示文を書き換えても、元のフロー（組み込み・ワークスペース）とほかのフローの `flow show` の指示文の中身と #1254 のハッシュは変わらない
- [ ] 複製したフローの `flow.json` の `derived_from` に、元の `name`・`display_name`・`source`・`layout`・`content_sha256`（#1254 のハッシュ）・`lineage` と、複製した flywheel の版・時刻が残る
- [ ] 複製したフローの `origin/` に、複製した時点の元の定義の YAML と写した指示文（とサブエージェントの定義）が残る
- [ ] 複製したフローの `origin/` の中身を変えても、そのフローの検査の結果と #1254 のハッシュは変わらない
- [ ] 複製が途中で失敗したとき、`.flywheel/flows/` の下に新しいフォルダーも作りかけのフォルダーも残らない

#### 統合ブランチへ入れるステップ（S5）

- [ ] いまのマージのステップが行っている確かめ（CI の結果・レビューの指摘の残り・宛先の確認など）は、この仕様の「統合ブランチへ入れる確かめの一覧」に、実物（`ticket-merge.md`・`codex-ticket-merge.md`・claude-harness の `pr-merge`）から書き出してある
- [ ] 「統合ブランチへ入れる確かめの一覧」の各項目に、置き換えた後に行うステップがあり、置き換えた後のフローでそのステップがその確かめを行う（1 つも落ちていない）
- [ ] PR の実際の宛先が `merge` に渡した `base` と違うと、`merge` は入れずに `base_changed`（失敗）を返す
- [ ] PR のチェックに失敗・取り消しのものがある・チェックを読めないと、`merge` は入れずに `blocked` を返す。未完了のチェックだけでは `blocked` を返さず入れ、未完了だったチェックの名前を結果の詳細に残す（待つかは「入れてよい」を返す core が決め終えている。[ci-wait-once-before-main.md](ci-wait-once-before-main.md)）
- [ ] PR が宛先の最新を含まないと、`merge` は入れずに `behind` を返す
- [ ] GitHub が入れる命令を拒むと、`merge` は `blocked` を返す
- [ ] 入れた後に PR の状態・宛先・先頭を読み直して入っていなければ、`merge` は `not_confirmed`（失敗）を返す
- [ ] 一覧のうち Claude の版の `merge-review` が受け持つ項目は、すべて `prompts/ticket-merge-review.md` に書いてある
- [ ] 一覧のうち Codex の版の `merge-review` が受け持つ項目は、すべて `prompts/codex-ticket-merge-review.md` に書いてある
- [ ] `merge-review` が `blocked` を返すと、`merge` へ進まずに `review-human` で止まる
- [ ] 組み込みの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` の定義の `merge` のステップの種類は `pull-request`（action `land`）である
- [ ] 組み込みの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` の定義のどのステップにも `allow_pr_merge` が無い
- [ ] ワークスペースに定義を置かずに、`flywheel flow check` へ組み込みの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` の名前を 1 つずつ渡すと、どれも通って 0 で終わる
- [ ] `forbid_default_base` が真の `land` は、PR の宛先がリポジトリの既定ブランチなら入れずに `blocked` を返す
- [ ] `forbid_default_base` が真の `land` は、既定ブランチが分からなければ入れずに `blocked` を返す
- [ ] `forbid_default_base` を渡さない `land`（レビュー待ちからの `land`・`reflect`）の結果は、S5 の前と変わらない
- [ ] PR の先頭が `merge-review` の `reviewed_head` と違えば、`merge` は入れずに `mismatch` を返す
- [ ] `merge` が `behind` を返すと、`merge-sync` が宛先の最新をマージのコミットで取り込んで push する
- [ ] `merge-sync` は、宛先の最新を取り込むときに rebase も強制 push もしない
- [ ] `merge-sync` の取り込みを push した後、実行はレビュー待ち（`review`）へ戻る
- [ ] S5 の前に始めた実行（記録した定義の `merge` が `llm` で `allow_pr_merge: true`）を S5 の後に再開すると、`merge` のステップは始めたときの定義のまま、`gh pr merge` の拒否を渡されずに動く

#### 規則 7 の例外（S5）

- [ ] `forbid_default_base: true` の `land` の `with.approved_ref` が `$steps.<id>.<欄>` で、`<id>` が `llm` のステップで、その `land` へ入るすべての遷移が `<id>` から出る定義は、定義の検査を通る
- [ ] `forbid_default_base` を書かない `land` が `with.approved_ref` を `$steps.<id>.<欄>` で受ける定義は、規則 7 の誤りで検査を通らない
- [ ] `forbid_default_base: false` の `land` が `with.approved_ref` を `$steps.<id>.<欄>` で受ける定義は、規則 7 の誤りで検査を通らない
- [ ] `forbid_default_base` をリテラルの `true` ではなく参照（`$inputs.…`・`$steps.…`）で渡した `land` が `with.approved_ref` を `$steps.<id>.<欄>` で受ける定義は、規則 7 の誤りで検査を通らない
- [ ] `forbid_default_base: true` の `land` が `with.approved_ref` を `llm` でないステップ（`script`・`pull-request` など）の出力で受ける定義は、規則 7 の誤りで検査を通らない
- [ ] `forbid_default_base: true` の `land` へ、`approved_ref` を出す `llm` のステップ以外から入る遷移が 1 つでもある定義は、規則 7 の誤りで検査を通らない
- [ ] `forbid_default_base: true` の `land` が `with.approved_ref` をリテラルか `$inputs.…` で受ける定義は、規則 7 の誤りで検査を通らない
- [ ] `forbid_default_base: true` の `land` へ入る遷移（例: `merge-review.approve`）を `overridable.routes` に宣言した定義は、規則 7 の誤りで検査を通らない
- [ ] `with.approved_ref` を `$edge.<名前>` で受け、入る遷移がすべて `$gate.approved_ref` で渡す `land`（いまのレビュー待ちからの `land`・`reflect`）の定義の検査の結果は、S5 の前と変わらない
- [ ] `internal/flow/README.md` の「写した後に振る舞いを変えた点」に、規則 7 の例外の対象（`forbid_default_base` が真の `land`）・許す形（直前の `llm` のステップの出力）・許さない形・理由が書いてある

#### 安全の線（S5）

- [ ] ワークスペースの定義（ファイルの形・フォルダーの形）の `llm` のステップに `allow_pr_merge` を書くと、値が true でも false でも検査を通らず、ファイルと行を示す
- [ ] S5 の後に始めた実行では、組み込みとワークスペースのどのフローの `llm` のステップにも、`gh pr merge` の拒否が渡る
- [ ] `flywheel flow export` で書き出した組み込みの定義は、`allow_pr_merge` のキーを含まない
- [ ] `flywheel flow export` で書き出した直後の定義は `flow check` を通る

#### 手引き（S5）

- [ ] `internal/flow/README.md` に、フォルダーの形・表示名・複製の手順・読み取りの口・安全の線（flywheel が守る範囲と、GitHub のブランチ保護に任せる範囲）の節がある
- [ ] `internal/flow/README.md` の複製の手順の節に、写したサブエージェントの定義（`agents/`）は実行に使わず書き換えても振る舞いは変わらないことと、プラグインを上げてサブエージェントの中身が変わっても #1254 のハッシュは変わらないことが書いてある
- [ ] `internal/flow/README.md` の安全の線の節に、「既定ブランチへ入れる道は人の承認の後だけ」と「統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る」が分けて書いてある

### 文書

- [ ] 設計書と用語集に、ワークスペースの定義・写す口・確かめる口・外せない線・レビューのステップを書く
- [ ] フローの書き方の手引き（置き場・置ける物・写して直す手順・確かめ方）を文書に足す（S5: フォルダーの形・表示名・複製の手順・読み取りの口・安全の線を足す）
- （S5）フローの書き方の手引きの書き先は `internal/flow/README.md`（2026-12-10 オーナーの決定）。フォルダーの形・表示名・複製の手順・読み取りの口・安全の線（flywheel が守る範囲と、GitHub のブランチ保護に任せる範囲）の節を足す。複製の手順の節に「写したサブエージェントの定義（`agents/`）は実行に使わず、書き換えても振る舞いは変わらない」と「サブエージェントの定義は #1254 のハッシュに入らず、プラグインを上げてサブエージェントの中身が変わってもハッシュは変わらない（#1826 の②で入れる）」と書く。安全の線の節は「既定ブランチへ入れる経路は人の承認の後だけ。統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る」と書き分ける。基準は上の「手引き（S5）」。
- （S5）`internal/flow/README.md` の「写した後に振る舞いを変えた点」に、規則 7 の例外（下の「S5: 規則 7 の例外」）を足す（このファイルの決まりで、写した後は flywheel の側の写しが正本）。`internal/flow/workflow/landrules.go` の先頭のコメントの規則の要約も、例外に合わせて直す。claude-harness のリポジトリは触らない。例外の対象・許す形・許さない形・理由は `internal/flow/README.md` に書く。flywheel のコードのコメントが例外の説明として claude-harness の §6.2 を引く箇所は、flywheel の文書を指すように直す。
- （S5）設計書の安全の線の記述（`docs/architecture.md` の委譲の子の拒否の節。いまは「`gh pr merge` の拒否を外すのは、フローの定義でステップに `allow_pr_merge: true` を宣言した `llm` のステップだけ」と書いてある）を、システムからもこのキーが無くなったことに合わせて直す。
- （S6）S6 の文書の直しは、下の「S6: 文書」。

### S6: 前提と言葉

- **新しい標準のフロー**: #1826 の移す順の①（課題 C-82）でシステムに足した `ticket-v2`（`internal/flow/assets/files/workflows/ticket-v2.yaml`）。並びは resolve →（統合先を使う実行だけ integration）→ analyze → workspace → design-route →（design）→ implement → e2e-route →（e2e）→ self-review ⇄ self-review-fix → commit → sync → quality → publish → ci → linux-ci → review（レビュー待ち）→ …。S6 は、この並びとステップの id を変えず、次の 3 つのステップの中身（指示文とスクリプト）を差し替える。
  - E2E のステップ: id `e2e`（`kind: llm`。指示文 `prompts/ticket-v2-e2e.md`。出力 `schemas/e2e-result.json`）
  - 品質ゲートのステップ: id `quality`（`kind: command`。いまは `run: quality-gate`。出力 `schemas/quality-gate.json`・`outcome_field: result`）
  - CI 待ちのステップ: id `ci`（`kind: command`。いまは `run: ci-wait-pr`。出力 `schemas/ci-wait.json`・`outcome_field: ci`）
- **レビュー待ちから後のステップ（`ticket-v2`）**: `review`・`land`・`land-sync`・`land-sync-resolve`・`land-push`・`land-ci`・`respond`・`respond-stalled`・`head-check`・`review-human`・`review-continue`・`merge-route`・`merge-review`・`merge`・`merge-sync`・`merge-sync-resolve`・`merge-push`・`human-merge`・`cleanup`（と、CI 待ちの人の待ち `ci-pending`）。最小のフロー `ticket-minimal` はこれらを同じ id・同じ中身で持つ（ただし `respond` と `merge-review` の指示文は除く。`ticket-v2` は `prompts/ticket-v2-respond.md`・`prompts/ticket-v2-merge-review.md`、`ticket-minimal` は従来の `prompts/ticket-respond-continue.md`・`prompts/ticket-merge-review.md` のまま。ほかの欄・遷移は同じ）。
- **`ticket-v2` は直接直す**: `ticket-v2` は（S1 の時点で）定義の説明が「（開発中）」の新しい標準で、S6 は名前を変えずにその定義と指示文を直す（新しい名前のフローを足さない）。S6 の前に始めた `ticket-v2` の実行は、始めたときの定義の写しで最後まで動く（S1 の決まり）。
- **過去の標準**: `ticket`・`ticket-light` とその派生の `ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review`。別のフローとして使い続けられるよう、S6 では定義・指示文・スクリプトを変えない（#1826「バージョンの扱い」）。`reflect`（`scripts/promotion-gate.sh` から `scripts/quality-gate.sh` を呼ぶ）も変えない。
- **機械が担保する部品**: 承認した中身と同じものを入れる・宛先の最新を含む（どちらもフローを進める仕組みの `pull-request` の種類の `land`）、人の承認（`gate` の種類の関門と、外側の流れの承認）。#1826 の決定で、これらは利用者のスクリプトで差し替えられない。
- **リポジトリの宣言**: 対象のリポジトリの `.claude-harness/` の下の `quality-gate.json`・`ci.json`（と、宛先に無いときに読む利用者の home の宣言、ワークスペースの `.flywheel/quality-gates.yaml`）。試験の段はリポジトリの宣言で持つ（#1826「待ちと試験」）。S6 は宣言の形と読み方を変えない。

### S6: 品質ゲートのステップの中身を flywheel へ移す

- `ticket-v2` の品質ゲートのステップ（id `quality`）は、システムの新しいスクリプト `repo-quality-gate`（`scripts/repo-quality-gate.sh`）を呼ぶ。遷移（`pass`・`fail`・`undeclared`）と出力の型は変えない。
- `repo-quality-gate` は、いまの `scripts/quality-gate.sh` と同じ規則で宣言を読み（PR の宛先 `origin/<base>` の `.claude-harness/quality-gate.json` → 利用者の home の宣言の順。読み方はシステムの `scripts/lib/declarations.sh`。ワークスペースの `.flywheel/quality-gates.yaml` に対象のリポジトリのリストがあれば、いまと同じく `scripts/workspace-quality-gate.sh` で回す）、宣言の lint・typecheck・test を実行する。
- ゲートの実行は、プラグインの `quality-check-runner.sh` ではなく、flywheel の資材に持つ写し（claude-harness の特定のコミットの `plugin/scripts/quality-check-runner.sh` と、それが読む実行系の許可の一覧 `config/command-allowlist.txt` などの写し）で行う。写しは `scripts/lib/` の下に置き、定義の `run` から直接は指せない（`run` の名前の形 `^[a-z0-9][a-z0-9-]*$` に `/` が入らないため）。写した元のコミットは `internal/flow/README.md` に書く。
- 写しは #1254 のハッシュ（`content_sha256`）に入る形で持つ。`repo-quality-gate.sh` からは `$(dirname "$0")/lib/<相対パス>.sh` の書き方で呼ぶ・読み込み（`internal/flow/content_hash.go` が辿る書き方）、許可の一覧も `.sh` のファイル（たとえば一覧を値に持つ `lib/command-allowlist.sh`）として持つ。こうすると、写しや許可の一覧を変えたとき `ticket-v2` のハッシュが変わる。
- プラグインの版を読まないので、ゲートごとの `dir`・最上位の `dir` は、プラグインの版によらず受ける（写しは `dir` に対応した版から取る）。
- 出力は `schemas/quality-gate.json` の形のまま。ステップの id は `quality` のままなので、契約の `quality_gate` に写り、完了の検証（J5）が品質の根拠として読める（いまと同じ）。
- 実行を始めたときの home の宣言の控え（`declarations/home.json`）と、ワークスペースの品質検査のリストの受け渡し（環境変数 `HARNESS_WORKSPACE_QUALITY_GATE`）は、`run` が `repo-quality-gate` のステップにも行う（いまは `quality-gate`・`promotion-gate` だけ）。

### S6: CI 待ちのステップの中身を flywheel へ移す

- `ticket-v2` の CI 待ちのステップ（id `ci`）は、システムの新しいスクリプト `pr-ci-wait`（`scripts/pr-ci-wait.sh`）を呼ぶ。遷移と出力の型は変えない（`green`・`none`・`skipped` は `linux-ci` へ、`red` は `fix` へ、`red_no_log` は `ci-pending` へ、`timeout` は 1 回待ち直して尽きたら `ci-pending` へ）。
- `pr-ci-wait` は、いまの `scripts/ci-wait-pr.sh` と同じ入力（`--pr`・`--base`・`--timeout`・`--interval`）・同じ出力（`schemas/ci-wait.json`）・同じ結果（`green`・`red`・`red_no_log`・`timeout`・`none`・`skipped`）を返す。待ち方と宣言の読み方は、プラグインの `ci-wait.sh`・`ci-trigger.sh` の写し（`scripts/lib/` の下。`$(dirname "$0")/lib/<相対パス>.sh` の書き方で呼ぶ。写した元のコミットは `internal/flow/README.md`）で行う。
- 標準のフローは安全な側に倒す（#1826「待ちと試験」）: PR の CI（チェック）があれば終わるまで待つ。チェックが 1 つも無ければ（いまの `ci-wait.sh` と同じ、チェックが現れないことを確かめる待ちの後）`none` を返し、フローは止めずに次へ進む（素通り）。宛先の `.claude-harness/ci.json` が `{"trigger": "after-merge"}` なら待たずに `skipped`。PR が見つからないときは `none` にせず、ステップの誤りで止める（いまと同じ fail-closed）。
- Linux の CI のステップ（`linux-ci`。`scripts/linux-ci.sh`）は、もともとプラグインに頼らないので変えない。外したいときは、Tom のように複製して外す（#1826「待ちと試験」）。
- 簡易フローの新しい定義（`ticket-light-v2`）と重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`）は、重い機械の検査を「手元で回すか、PR の先頭の CI で回すか」を、宛先の宣言 `.claude-harness/pr-check.json`（`{"where": "ci" | "local"}`。無ければ `local`）で選ぶ（masanami/flywheel#1974。`docs/features/ticket-light-v2.md`）。`ci` のとき、手元の品質ゲートは、衝突の無い取り込みでは省き、衝突を解いた後（`where` に関わらず）などだけ回り、`linux-ci` は規則に関わらず PR の先頭で CI を 1 回起動する（`scripts/linux-ci.sh` の `--always true`）。`quality-gate.json`・`ci.json`・`linux-ci.json` の形と読み方は変えていない。標準の実装の Codex 版 `impl-codex` も、標準の `impl` と同じ読み方で、この宣言を読む。この宣言を読まないフローは、最小の実装 `impl-minimal` など（手元の品質ゲートの場所を選ばない）。なお、4 つの実装のフロー（`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`）は、決めるステップ `ci-decide`（`scripts/ci-wait-decide.sh`）で、課題の統合先へ入れる作業ごとに CI（`ci`・`linux-ci`）を待つかを決めるために、重いフローも含めて `pr-check.json`（宛先だけ）と `ci.json`（宛先に無いときだけ利用者の home）を読む。`where: ci`・`ci.json` の `after-merge` でない `trigger`・宣言を読めないときは待つ。重いフローの手元の品質ゲートは、上の `where` の説明のとおり（`where: ci` で衝突が無ければ省き、衝突を解いたときは必ず回す。この動きは変えない）。統合先でない宛先（main・人が選んだほかのブランチ）の作業は、宣言によらず待つ。複製したフローは自動では書き換えない（`ci`・`linux-ci` を通るなら、作業ごとの待ちが残る）。重い実装の取り込みの付け替えの書き直し方は、下の「重い実装の付け替えの書き直し」に書いた。
  - **PR の push で CI を走らせない項目 `skip_ci_on_push`**（masanami/flywheel#2010）: `pr-check.json` は `{"where": "ci" | "local", "skip_ci_on_push": true | false}` の形で、どちらの項目も省ける（無い・`false` はいまと同じ）。真のとき、flywheel が作業ブランチへ push しうるコミット（`commit` の後の `skip-ci-mark` が付ける先頭と、宛先の取り込みのマージのコミット）のメッセージに `[skip ci]` を付け、プロダクトのリポジトリのワークフローが PR への push で走らないようにする（GitHub の挙動）。宛先へ入れる squash のコミットには付けない（宛先の CI は運用に任せる）。`where: local`（機械の検査は手元の品質ゲートで 1 回）と組にするのが前提の使い方。宣言の形でない（知らない項目・`skip_ci_on_push` が真偽値でない）ときは、`where` を `local`、`skip_ci_on_push` を偽として読む（CI を止める側へは倒さない）。宣言は宛先から読む。読むのは `ticket-light-v2`（`impl`）と、標準の実装の Codex 版（`impl-codex`。`impl` と同じ並びで、`check-where → skip-ci-mark → sync` を通り、取り込みの段と `land` へ `skip_ci` を渡す。`respond` が push するコミットには付けない。`docs/features/ticket-light-v2.md` の S2）と、重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`。`respond` が push するコミットには付けない）。読まないフローは、最小の実装（`impl-minimal`）だけ。宣言を既に真にしているリポジトリでは、S2 を含む版へ上げると、設定を変えなくても `impl-codex` の push に印が付き始める（始めてある実行と、複製したフローは変わらない）。
  - **重い実装の付け替えの書き直し**: 重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`）は、`sync` の `current`・`synced` が `check-route`（宣言の `where` が `ci` なら `publish`、`local` なら `quality`）へ進み、衝突を解いた後は新しいステップ `sync-resolved`（`sync` と同じ action）の `current`・`synced` が `quality` へ進む。このため、付け替えの宣言（`overridable.routes`）の `sync.current`・`sync.synced` はなくなった。**これを付け替えている上書き（`steps.sync.on.current`・`steps.sync.on.synced` を `publish` へ向けたもの）は、宣言が無いので定義の検査で誤りになる。互換の道は作らない。** 手元の品質ゲートを省くには、次の書き直しをする。`steps.sync.on.current`・`steps.sync.on.synced` の行を、`steps.check-route.on.local: publish` と、`steps.sync-resolved.on.current: publish`・`steps.sync-resolved.on.synced: publish` に置き換える（候補はどれも `quality` と `publish`）。レビュー待ちの後の取り込みも同じ形で検査に通すので、`steps.land-sync-resolved.on.current: publish`・`steps.land-sync-resolved.on.synced: publish`・`steps.merge-sync-resolved.on.current: publish`・`steps.merge-sync-resolved.on.synced: publish` も足す（候補は同じく `quality` と `publish`。`land-sync`・`merge-sync` の `synced` は `check-route` へ向かうので、`check-route.local` の付け替えがそのまま効く）。`respond.pushed`・`head-check.moved` の候補と、`overridable.skips` は変わらない。定義を複製して `quality` を外したものも同じで、`check-route` の `local` と `sync-resolved`・`land-sync-resolved`・`merge-sync-resolved` の `current`・`synced` を、外した先のステップへつなぎ直す。始めてある実行と、写してある定義は、元の中身のまま動く。
  - **GitHub Actions を使わずに回す 3 つの宣言の組**: `.claude-harness/pr-check.json` の `{"where": "local", "skip_ci_on_push": true}`（機械の検査は手元の品質ゲート・push では CI が走らない）、`.claude-harness/ci.json` の `{"trigger": "after-merge"}`（PR の CI を待たない）、`.claude-harness/linux-ci.json` の `{"enabled": false}`（flywheel が手動で起動する CI〔`linux-ci`・`land-ci`・`sync-ci`〕を起動しない）。`skip_ci_on_push` は手動の起動を止めないので、後ろの 2 つは別に置く。
  - **必須のチェックがあるリポジトリでは宣言しない**: 宛先（main・統合ブランチ）の保護で「必須のチェック」を置いているリポジトリで `skip_ci_on_push` を宣言すると、印を付けた先頭にチェックが付かず、GitHub が入れる操作を拒む（`land` は `blocked` でレビュー待ちへ戻り、そのままでは入らない）。flywheel は保護の設定を読まないので、宣言する者が守る。

### S6: E2E のステップの中身を flywheel へ移す

- `ticket-v2` の E2E のステップ（id `e2e`）の指示文 `prompts/ticket-v2-e2e.md` を書き換え、claude-harness のスキル（`/create-e2e`）・エージェントを使わずに、指示文だけで E2E の試験を作って回せるようにする。ステップの種類・`session: continue:implement`・入力（`task_file`）・遷移（`pass` は `self-review` へ、`fail` は `fix` へ）は変えない。
- E2E のステップは、実物を動かす確かめに絞る（#1826「新しい標準の並び」）: 要件の正本（文面のファイルがあればそれ、無ければ Issue）の受入基準のうち、作ったものを実際に起動しないと確かめられないもの（画面の操作・コマンドの実行・プロセスをまたぐ振る舞い・認証や権限の流れなど）を対象に、作ったものを起動し、利用者が使う入口（CLI・HTTP・画面など）から操作する試験を書いて実行する。細かい試験（単体・結合）は実装のステップの受け持ちで、E2E のステップでは書かない。
- 指示文は、`/create-e2e` が行っていたことのうち、実物を動かす確かめに要る手順（対象の受入基準の選び方・リポジトリにある E2E の仕組みと実行のコマンドの探し方・シナリオの組み方・実行と結果の読み方・受入基準とシナリオの対応表の書き方）を、flywheel の言葉で直接書く。
- 書いた試験はコミットしない（後の `commit` のステップが実装の変更と一緒にコミットする。いまの `ticket-v2` と同じ）。push・ブランチの切り替えもしない。試験が落ちても実装は直さず、`fail` と、直すのに要る情報（どのシナリオが・どう落ちたか・関係するファイル）を返す（いまと同じ）。
- 出力は `schemas/e2e-result.json` の形のまま（`outcome`・`failure_summary`・`scenarios`・`traceability`）。
- ステップが E2E を要るときだけ走ること（`e2e-route`）、レビューの前に置くことは、①で決まった並びのまま。

### S6: 利用者のスクリプト

- **置き場**: 指示文と同じ規則で、置き場の形で分ける。
  - ファイルの形の定義（`.flywheel/flows/<名前>.yaml`）: 共有の `.flywheel/flows/scripts/`。
  - フォルダーの形の定義（`.flywheel/flows/<名前>/flow.yaml`）: そのフォルダーの `scripts/` だけ（共有の `.flywheel/flows/scripts/` は見ない。複製と元が同じスクリプトのファイルを指さないため）。
  - どちらも、`run: <名前>` で呼ぶスクリプトは `<置き場>/<名前>.sh`（名前は `run` の形 `^[a-z0-9][a-z0-9-]*$`）。呼ばれるスクリプトから `$(dirname "$0")/<相対パス>.sh` の書き方で呼ぶ・読み込むスクリプトは、置き場の下のサブディレクトリにも置ける。
  - S1・S5 で誤りにしていた `.flywheel/flows/scripts/` と `<フォルダー>/scripts/` を置けるようにする。`.flywheel/flows/schemas/` と `<フォルダー>/schemas/` は、いまと同じく置けない。`scripts` はいまと同じくフローの名前に使えない。
- **呼べる定義**: ワークスペースの定義だけ。ワークスペースの定義の `kind: command` のステップの `run: <名前>` が、システムのスクリプト（`scripts/<名前>.sh`）・プラグインのスクリプト・その定義の置き場のスクリプトのうち、ちょうど 1 つに当たること（いまの「名前は一意」の規則を 3 か所に広げる）。システムの定義は、ワークスペースのスクリプトを見ない（指示文と同じ）。
- **写すスクリプト**: 定義の `run` が指す置き場のスクリプトと、そこから `$(dirname "$0")/<相対パス>.sh` の書き方で呼ぶ・読み込む置き場のスクリプト（#1254 のハッシュと同じ辿り方）を、検査と実行のための写しの `scripts/` へ、置き場からの相対パスのまま写す。指していないスクリプトは写さない。
- **名前の重なり**: 写す利用者のスクリプトの相対パスが、システムのスクリプト（`scripts/` の下。`lib/` の下を含む）と同じなら、その定義は検査を通らず、2 つのファイルのパスを理由に出す（どちらが走るかが読み手に分からないため。いまの `ScriptPath` の規則と同じ考え方）。`run` の名前がプラグインのスクリプトと同じときも、いまの `ScriptPath` の規則で検査を通らない。システムのスクリプトを同じ名前で置き換えることはできず、変えたいときは別の名前で置いて定義の `run` を書き換える。
- **起動の形**: システムのスクリプトと同じ。`bash <スクリプト>` で、カレントディレクトリは作業ツリー、`with` の値は `--<名前> <値>` の引数で渡し、環境はほかの command のステップと同じ（`HARNESS_RUN_DIR` など。ワークスペースの品質検査のリスト `HARNESS_WORKSPACE_QUALITY_GATE` は渡さない）。標準出力・標準エラーは実行の記録のログに残る。時間の上限は定義の `timeout`。
- **結果の返し方**: いまの command のステップと同じ 2 通り。`exit`（終了コード → 結果の表。出力の JSON は要らない）か、システムの出力の型（`output: schemas/<名前>.json` と `outcome_field`）。出力の型はワークスペースに置けない（いまのまま）。
- **ハッシュ**: ワークスペースの定義のいまのハッシュ（`sha256`）に、写した利用者のスクリプト（相対パスと中身）を足す。利用者のスクリプトを指さない定義の `sha256` は S6 の前と同じ。#1254 のハッシュ（`content_sha256`）にも、写した利用者のスクリプトが入る。開き直す前の照合（`verifyDefinitionCopy`）で、写したスクリプトも始めたときのハッシュのままかを確かめる。どちらのハッシュも、いまと同じく委譲の記録とタスクの詳細に残るので、どのスクリプトの中身で動いたかを後から確かめられる。
- **リンクと形**: 置き場の `scripts/` とその中のファイルがシンボリックリンクか、通常のディレクトリ・ファイルでなければ、置き場の外を読まずに `start` も `check` も誤りにする（指示文と同じ規則）。
- **複製**: `flywheel flow copy` は、元のワークスペースの定義が利用者のスクリプトを指すとき、写すスクリプト（上の辿り方で集めたもの）を、新しいフォルダーの `scripts/` と `origin/scripts/` へ同じ相対パスで写す。システムのスクリプトは写さない（いまと同じく名前で指す）。
- **機械が担保する部品**: 利用者のスクリプトは `kind: command` のステップの中身にだけなる。`land`（承認した中身と同じものを入れる・宛先の最新を含む）は `pull-request` の種類の、人の承認は `gate` の種類のステップで、どちらも中身をスクリプトで書けない（種類と `action` はフローを進める仕組みが持つ）。
- **実行の守り**: 利用者のスクリプトの実行には柵（`gh pr merge` の拒否・既定ブランチへの push の拒否）を掛けない。ワークスペースに置くこと（ワークスペースの Git に履歴が残る）を、オーナーがそのスクリプトを有効にしたことと見なす。手引きに「スクリプトの中でマージ・既定ブランチへの push をしない」と書く。スクリプトの中から勝手に入れる抜け道は、GitHub のブランチ保護に任せる（S5 の安全の線と同じ）。

### S6: 外せない線（PR・レビュー待ち・マージ）

- 外せない線は PR・レビュー待ち・マージ（#1826 の計画のレビューを受けたオーナーの決定 2026-12-10）。品質ゲートは、最小のフロー `ticket-minimal` にも入れるが、複製して外せる。
- システムの `ticket-v2` と `ticket-minimal` は、PR を作るステップ（`publish`）・レビュー待ち（`review`。`contract_kind: review`）・入れるステップ（`land`・`merge`。と、既定ブランチ宛ての人のマージ `human-merge`）を持つ。いまの規則で、PR を作る段（規則 8）・入れる段（規則 7）・人の待ちは、`overridable` の付け替え・省略で外せない。
- **定義の検査では断らない**（2026-12-13 オーナーの決定）: 外せない線（PR・レビュー待ち・マージ）は、システムの `ticket-v2`・`ticket-minimal` と、それを `flow copy` で複製した直後のフロー（複製は元と同じ定義の写し）が持つことで守る。ワークスペースの定義（ファイルの形・フォルダーの形）で、PR を作るステップ（`publish`）・レビュー待ち（`contract_kind: review` の関門）・入れるステップ（`land`・`merge`・`human-merge`）を外した定義も、定義の検査（`flow check`・`flow start`・委譲の前の確かめ）では断らない。S1 の「レビュー・品質の検査・CI を待つステップは、定義から外せる（外した定義も検査を通る）」も変えない。S6 では、このための検査の規則を足さない。
- **理由**: 製品の考え方に関わる点で、機械でルールを厳しくしすぎると、AI 開発の速さに取り残される。GitHub フローも開発の足かせになりつつあり、GitHub がいつまで事実上の標準でいられるかも分からない。将来の直接 push などの形に向けて、口を閉じない（オーナー 2026-12-13）。利用者のスクリプトに柵を掛けない決定と同じく、置く人を信頼する線になる。
- **手引きに書くこと**: 手引き（`internal/flow/README.md`）には、禁止の文ではなく事実として「PR・レビュー待ち・マージを外すと、いまの core では完了の検証と入れる操作の受け渡しが働かない」と書く。core は、委譲の実行が契約のレビュー待ち（`requested_action.kind` が `review`）で止まったことを手がかりに、成果物を完了の検証へ回し、入れる操作（`land`）を渡している（`internal/core/contract_delegate_after.go`）。
- 既定ブランチ（main）へ入れるのは、どの定義でも、いまと同じく完了と反映の承認の後だけ（core が持ち、定義からは外せない）。

### S6: 最小のフロー `ticket-minimal`

「委譲を丸ごとプロンプトに任せる形」（#1826「汎用性の線」）のシステムのフロー。分析・設計・実装・試験・自分での見直し・コミットを、1 つの `llm` のステップ（委譲のステップ）の指示文に任せ、品質ゲート・PR・CI 待ち・レビュー待ち・マージは機械のステップで残す。

- **入力**: `ticket-v2`（`impl-heavy`）と、`keep_open_issue` を除いて同じ名前と型（`issue`・`base`・`worktree`・`task_file`・`task_id`・`uses_integration`・`challenge_id`・`challenge_issue`・`previous_branch`。`keep_open_issue` は `impl-heavy` の側にだけある）。core は `keep_open_issue` を渡さない限り `ticket-v2` と同じ形で始められる。
- **並び**: `resolve` →（統合先を使う実行だけ `integration`）→ ブランチの名前を決める機械のステップ（`branch`。新しいスクリプト `ticket-minimal-branch`。`ticket-light` の `branch` と同じく resolve の鍵から `feature/<鍵>-minimal` を返す）→ 作業場所の払い出し（`workspace`）→ 委譲のステップ（`delegate`）→ 宛先の取り込み（`sync`。衝突は `sync-resolve`）→ 品質ゲート（`quality`。`run: repo-quality-gate`）→ PR（`publish`）→ CI 待ち（`ci`。`run: pr-ci-wait`）→ レビュー待ち（`review`。`contract_kind: review` の関門）→ …。分析（`analyze`）・設計・E2E・レビューのステップ・`commit`・`linux-ci` は持たない。
- **委譲のステップ（`delegate`）**: `kind: llm`・`session: new`・`agent` を書かない（`ticket-v2` の `implement` と同じく、`model`・`effort`・`pin_effort` で起動する）。出力の型は `schemas/ticket-v2-implement-result.json`（`pass`・`failure`・`deviation` と、PR に載せる欄・受入基準と試験の対応表）。`pass` は `sync` へ、`failure` は失敗で終わり、`deviation` は `design-deviation`（人の待ち。`follow-decision` は直すステップへ）で止まる。
- **委譲のステップの指示文**（`prompts/ticket-minimal-delegate.md`）: flywheel の資材に持ち、claude-harness のスキル・エージェントを指さない。受入基準の試験は必須で、試験にできない基準は理由を付けて「人が確かめる」に回せる（#1826「新しい標準の並び」と同じ線）。受入基準と試験の対応表を返す。実装の中で回す試験は関係する領域だけ（full は品質ゲートのステップで 1 回）。コミットまで行い、push とブランチの切り替えはしない。
- **`ticket-v2` との対応**（`ticket-v2.yaml` の `publish`・`facts`・`limits`・`sync-resolve` を読んで決めた）: `publish.with` の `title`・`summary`・`behaviors`・`quality`（`$steps.delegate.outcome`）・`unverified`・`cross_repo`・`criteria_tests` は、`ticket-v2` が `$steps.implement.<欄>` から受けている欄を、同じ名前の `$steps.delegate.<欄>` から受ける。`base`・`closes`・`refs` は `ticket-v2` と同じく `$steps.resolve.*` から受ける。`residual_findings`・`review_unverified` は、`publish` の入力で渡さなくてよい欄（渡さなければ残指摘・レビューの未検証の節は作られない）で、`ticket-minimal` にはレビューのステップが無いため `publish.with` に書かない。`facts.self_review` と `limits.self_review` は、`self-review` が無いので持たない（`internal/flow/assets/embedded_test.go` の `facts.self_review`・`publish` の `residual_findings` の確かめは `ticket`・`ticket-light` だけを見ており、`ticket-minimal` には求めない）。取り込みの衝突を直すステップ（`sync-resolve`）は `ticket-v2` と同じ指示文・出力の型・上限で、`session` は `continue:delegate`（`ticket-v2` の `continue:implement` に当たる）。
- **直すステップ（`fix`）**: `kind: llm`・`session: continue:delegate`・指示文は `prompts/ticket-minimal-fix.md`（flywheel の資材に持ち、claude-harness のスキル・エージェントを指さない）・出力の型は `schemas/fix-result.json`。渡された失敗だけを直してコミットし、`pass` は `sync` へ戻る。
- **品質ゲートの戻り**: `pass` は `publish` へ。`fail` は失敗の抜粋を `fix` へ渡し、上限 `limits.rework` まで繰り返す。尽きたら失敗（`quality_gate_red`）で終わる。`undeclared` は失敗（`quality_gate_undeclared`）で終わる（`ticket-v2` と同じ）。
- **CI 待ちの戻り**: `green`・`none`・`skipped` はレビュー待ち（`review`）へ。`red` は失敗ログの抜粋を `fix` へ渡し、上限 `limits.rework` まで繰り返す。尽きたら失敗（`ci_red`）で終わる。`red_no_log`（失敗したが失敗ログが無い）は、直すステップへ送らず、人を待つ関門 `ci-pending` で止める。`timeout`（時間内に終わらない）は 1 回待ち直し、それでも終わらなければ同じ関門 `ci-pending` で止める（どちらも `ticket` と `ticket-v2` と同じ）。
- **上限**: `limits.rework` は 3（`ticket` と `ticket-v2` と同じ）。`limits.sync_resolve` も `ticket-v2` と同じ 3。
- **レビュー待ちから後**: `review` から後のステップ（上の「S6: 前提と言葉」の一覧）と `ci-pending`・`design-deviation` は、`ticket-v2` の同じ id のステップと、種類・指示文・遷移が同じ（`merge-review` の指示文だけは除く。`ticket-minimal` は従来の指示文のまま。`respond` の `pushed` と `head-check` の `moved` は `quality` へ戻る）。
- **付け替え**: 最上位の `overridable` は `ticket-v2` と同じ（統合ブランチ宛ても人のマージにできる・品質ゲートの省略）。品質ゲートは、このほかに複製して定義から外せる。
- **選び方**: ほかのシステムのフローと同じく、委譲先の宣言の操作の `flow` に並べたとき、計画を作る判断点（J2）が選べる。

### S6: 派生元より新しい標準が出た知らせ

利用者が複製したフローは、flywheel を上げても自動では変えない。知らせは「派生元より新しい標準が出た」だけにする（#1826 の計画のレビューを受けたオーナーの決定 2026-12-10）。

- **比べるもの**: S5 の複製の口が書く `flow.json` の `derived_from`（`source`・`name`・`content_sha256`）を使い、新しい印を足さない。`derived_from.source` が `builtin` で、`derived_from.name` のシステムのフローがいまもあり、その #1254 のハッシュ（`content_sha256`）が `derived_from.content_sha256` と違うとき、「派生元より新しい標準が出た」とする。
- **知らせないもの**: `flow.json` か `derived_from` の無い定義（ファイルの形・手で作ったフォルダーの形）、`derived_from.source` が `workspace` の定義（複製を複製したもの）、`derived_from.name` のシステムのフローがもう無い定義、`derived_from.content_sha256` が空の定義。
- **知らせる場所**: `flywheel flow check` のテキストの、その定義の行に「派生元より新しい標準が出た（<元の名前>）」と出す。`flow list --json` の各件と `flow show --json` に、真偽の欄 `upstream_newer` を足す（知らせないものは false）。画面（#1827）は、この欄を読める。
- **扱い**: 知らせは、検査の通る・通らない・終了コードを変えない。flywheel は置いた定義のファイル（`flow.yaml`・`flow.json`・`prompts/`・`scripts/`・`origin/`）を書き換えない。委譲の記録・タスクの詳細・「あなたを待っているもの」には出さない。

### S6: 文書

- `docs/architecture.md` の「フローのカスタマイズの区切り S1（2026-11-28 の決定）— ワークスペースの定義」の段の「置いていない指示文と、出力の型・つなぎのスクリプトはシステムのものを使う」を、S6 の決定（利用者のスクリプトを置き場の `scripts/` に置ける・出力の型はシステムだけ）に直す。
- `internal/flow/README.md` の「ワークスペースの定義（フローのカスタマイズ S1）」の「指示文」の項（いまは「`.flywheel/flows/schemas/`・`.flywheel/flows/scripts/` があれば `start` も `check` も誤りにする」）と、フォルダーの形の「置けない物」の項（いまは「`schemas/`・`scripts/`」）を直し、S6 の節（写した元のコミット・新しいスクリプト・利用者のスクリプト・外せない線・最小のフロー・派生元より新しい標準が出た知らせ）を足す。
- `internal/flow/definition.go` の、`scripts/` を置けないとする誤りの文（「出力の型とつなぎのスクリプトはシステムのものを名前で指す」）を、`schemas/` だけの文に直す。
- フローの書き方の手引き（`internal/flow/README.md`）に、利用者のスクリプトの置き場・入力の渡し方・結果の返し方・名前の重なりの規則・「スクリプトの中でマージ・既定ブランチへの push をしない」・最小のフロー・派生元より新しい標準が出た知らせの読み方を足す。
- 手引き（`internal/flow/README.md`）の外せない線の記述に、「外せない線（PR・レビュー待ち・マージ）は、システムの `ticket-v2`・`ticket-minimal` が持つことで守り、定義の検査では断らない」と、事実として「PR・レビュー待ち・マージを外すと、いまの core では完了の検証と入れる操作の受け渡しが働かない」を書く（禁止の文にしない。上の「S6: 外せない線（PR・レビュー待ち・マージ）」）。
- S6 の文書の直しは、S5 と同じく受入基準（下の「文書（S6）」）に残し、完了の検証で文書に書かれたかを確かめる（2026-12-13 の答え）。

### 重いステップを順番に通す枠（flywheel#1968）

- フローのステップに名前つきの枠を宣言でき、同じ枠のステップは、機械の全体（ワークスペースをまたぐ）で、プロダクトが宣言した本数までしか同時に動かない。埋まっていれば、先に待ち始めたものから順に始まる。
- どのステップがどの枠か・同時に何本かは、プロダクトが決める（定義のステップの `slot` と、リポジトリの `.claude-harness/slots.json`）。宣言が無ければ、動きは変わらない。flywheel は「重いステップ」を決めず、負荷を見て自動で絞ることもしない。
- 待っている時間は、ステップの時間の上限に数えない。待っていることは、実行の状況で分かる。
- 枠を持っていた実行が落ちた・取り消された・機械が再起動したときに、枠が埋まったままにならない。
- AI のエージェントがステップの中で自分で回すコマンドは、枠で縛らない。
- 書き方と作りは `internal/flow/README.md` の「重いステップを順番に通す枠」「重いステップを順番に通す（枠）」。

## 非機能要件

- 検査はシステムと同じ規則を使い、ワークスペースの定義だけを緩くも厳しくもしない（S5: 例外は、ワークスペースの定義の `allow_pr_merge` を誤りにすることと、フォルダーの形の指示文をシステムへ落とさないこと。どちらもオーナーの決定と置き場の目的から来る。システムの定義も `allow_pr_merge` を書かないので、書かれた定義が通るのは S5 の前に始めた実行の写しだけになる。規則 7 の例外は、システムとワークスペースの定義の両方に同じく効く。S6: 利用者のスクリプトの置き場と名前の重なりの規則は、ワークスペースの定義だけに効く。システムの定義はワークスペースのスクリプトを見ないため）
- 定義を置かないワークスペースの振る舞いは、レビューのステップ化を除いて、いまと変わらない（S5: 例外は、システムの `ticket` 系の統合ブランチへ入れるステップの置き換え。S6: 例外は、`ticket-v2` の E2E・品質ゲート・CI 待ちの中身の差し替えと、`ticket-minimal` を足すこと）
- （S5）ファイルの形の定義だけを置いたワークスペースは、`allow_pr_merge` を書いた定義を除き、S5 の前と同じ検査の結果・同じハッシュ（`sha256`）で動く
- （S5）`flow list`・`flow show` は読むだけで、ワークスペースと `.flywheel/flow/` の下にファイルを作らない・変えない。ストアを開かない
- （S5）動作環境は macOS と Linux。`flow copy` は、途中で失敗したときに作りかけのフォルダーを残さない
- （S6）利用者のスクリプトを指さないワークスペースの定義は、S6 の前と同じ検査の結果・同じハッシュ（`sha256`）で動く
- （S6）新しいスクリプト（`repo-quality-gate`・`pr-ci-wait`・`ticket-minimal-branch`）と写しは、macOS と Linux の両方で動く（`realpath`・`readlink -f` に頼らない。いまの `quality-gate.sh` と同じ）
- （S6）利用者のスクリプトの起動に、シェルの式の組み立て（`eval`・`sh -c`）を使わない（引数は配列のまま渡す）
- （S6）本番の依存（Go のモジュール）を増やさない。`jq`・`git`・`gh`・`bash` は、いまのシステムのスクリプトと同じく PATH のものを使う

## 基本設計

- **定義の探し方**: 委譲を始めるとき、フローの名前でワークスペースの置き場を先に探し、無ければシステムを使う。見つけた定義はその場で検査し、通ったものだけを実行に渡す。実行は、渡された定義を始めた時点の写しとして持つので、途中で置き場のファイルが変わっても影響しない。S5 からは、ワークスペースの置き場で `.flywheel/flows/<名前>.yaml`（ファイルの形）と `.flywheel/flows/<名前>/flow.yaml`（フォルダーの形）の両方を探す。両方あればその名前は検査を通らない（どちらで動くかを黙って選ばない）。片方だけならそれを使う。
- **指示文の探し方**: ワークスペースの定義が指す指示文は、ワークスペースの置き場を先に探し、無ければシステムを使う。システムの定義は、システムの指示文だけを使う。S5 からは、これはファイルの形の定義の規則で、フォルダーの形の定義は `<フォルダー>/prompts/` の下だけを探し、無ければ検査の誤りにする。
- **サブエージェントの探し方**: S5 では変えない。`llm` のステップの `agent` は、どの形の定義でもプラグインの `agents/<名前>.md` を指し、検査はその実在を確かめる。フォルダーの `agents/` は探さない。
- **スクリプトの探し方（S6）**: `run: <名前>` は、写しのディレクトリの `scripts/<名前>.sh`（システムのスクリプトと、写した利用者のスクリプト）とプラグインの `scripts/<名前>.sh` を見て、ちょうど 1 つに当たることを求める（いまの `workflow.ScriptPath` の規則のまま）。ワークスペースの定義の写しを作るときに、利用者のスクリプトを置き場（ファイルの形は `.flywheel/flows/scripts/`、フォルダーの形は `<フォルダー>/scripts/`）から写しの `scripts/` へ写し、相対パスがシステムのスクリプトと重なれば、写す前に検査で落とす。システムの定義の写しには、ワークスペースのスクリプトを入れない。利用者のスクリプトが写しの `scripts/` に入るので、#1254 のハッシュ（`definitionFiles` が写しの `scripts/` から集める）にもそのまま入る。
- **外せない線の置き場**: 予算の上限は、フローを進める仕組みではなく core が持つ。定義はこれを外す口を持たない。既定ブランチへ入れる前の承認は、外側の流れ（core）が持つ（上書きの対象にする S3 は 2026-12-08 に取り下げた）。`allow_pr_merge` をワークスペースの定義で誤りにする検査と、規則 7（その例外を含む）は、定義の検査（`internal/flow`・`internal/flow/workflow`）が持つ。統合ブランチへ入れる前の機械の確かめ（宛先・既定ブランチでないこと・先頭の一致・宛先の最新を含むこと・チェック）は、エンジンの `land` の段が持つ。
- **壊れた定義の知らせ**: 委譲を始める前の検査で落ちたものは、その課題を進めずに、オーナーの対応を待つものとして出す。直されたかは次のサイクルで検査し直して判断する。フォルダーの形の定義の変更も、いまの置き場の変更の数え（`.flywheel/flows` の下の更新の日時）で拾う。（S6: 利用者のスクリプトの変更も、`.flywheel/flows` の下なので同じ数えで拾う。）
- **レビューのステップ**: 実装のステップは実装と必須ゲートまでを行い、レビューのステップがレビュアー（と指摘を疑う役・Codex）を呼んで指摘を返し、直すステップが直す。レビューへ戻る回数は定義の上限でフローを進める仕組みが数える。レビュアー自体は、いまと同じく claude-harness のプラグインのものを使う（claude-harness は変えない）。

### S5: フォルダーの形

```
.flywheel/flows/
  quick-build.yaml          # ファイルの形（いままでどおり）
  prompts/                  # ファイルの形の共有の指示文の置き場（いままでどおり。フローのフォルダーとしては扱わない）
  tom-standard/             # フォルダーの形（内部の名前 = フォルダーの名前）
    flow.yaml               # 定義。最上位の id はフォルダーの名前と同じでなければ誤り
    flow.json               # 表示名・派生元・スキルのコピー元の記録（無くてもよい）
    prompts/                # このフローだけの指示文（定義の prompt: prompts/<ファイル> が指す）
    skills/<名前>/          # このフローが使うスキル（`flow skill-import` が置く。実行に使う。仕様は flow-skills.md）
    agents/                 # このフローのサブエージェントの定義の控え（agents/<名前>.md。S5 では実行・検査・ハッシュに使わない）
    origin/                 # 派生元の控え（複製したときだけ。実行・検査・ハッシュに使わない）
      flow.yaml
      prompts/
      agents/
```

- フォルダーの名前は内部の名前の規則に従う。`prompts` は共有の指示文の置き場なので、フォルダーの形のフローとして扱わない。`schemas`・`scripts` はいまと同じく置き場に置けない（検査の誤り）。（S6: `scripts` はファイルの形の利用者のスクリプトの置き場として置けるように改める。フローの名前には使えないまま。下の「S6: 利用者のスクリプトの置き場」）
- フォルダーの中にも `schemas/`・`scripts/` は置けない（出力の型とつなぎのスクリプトはシステムのものを名前で指す。S1 の規則のまま）。シンボリックリンクはいまと同じく誤り。（S6: フォルダーの中の `scripts/` は、そのフローの利用者のスクリプトの置き場として置けるように改める。`schemas/` はいまのまま置けない）
- 検査と実行のための写しは、いまのファイルの形と同じ手順で作る（定義・指示文・システムの `schemas/`・`scripts/` を 1 つのディレクトリに並べ、システムと同じ読み込みと検査にかける）。写しの中では定義を `<内部の名前>.yaml` として置き、`id` とファイルの名前が同じという、いまの検査の規則をそのまま使う。`agents/` と `origin/` は写しに入れない。
- システムと同じ名前のフォルダーは、ファイルの形と同じくシステムの置き換え（`kind` は `replace`）。システムに無い名前は新しい名前（`new`）で、委譲先の宣言の操作に並べたときだけ計画を作る判断点（J2）が選べる（S1 と同じ）。

`flow.json` の形（キーは閉じた集合。知らないキーは検査の誤り）:

```json
{
  "display_name": "Tom 用の標準 のコピー",
  "derived_from": {
    "name": "tom-standard",
    "display_name": "Tom 用の標準",
    "source": "workspace",
    "layout": "folder",
    "content_sha256": "<#1254 のハッシュ>",
    "lineage": "ticket",
    "flywheel_version": "<複製した flywheel の版>",
    "copied_at": "2026-12-10T01:02:03Z"
  },
  "skills": {
    "api-review": {
      "source": "~/skills/api-review",
      "content_sha256": "<取り込んだ時点の中身のハッシュ>",
      "imported_at": "2026-12-16T01:02:03Z",
      "flywheel_version": "<取り込んだ flywheel の版>"
    }
  }
}
```

- `display_name`: 前後の空白を除いて空でない・改行と制御文字を含まない・100 文字以下。省けば内部の名前を表示名にする。
- `derived_from`: 複製の口が書く。省けば派生元なし。`source` は `builtin` か `workspace`、`layout` は `builtin`・`file`・`folder` のどれか。`content_sha256` は #1254 のハッシュの、複製した時点の元の値。`lineage` は下の「系統の名前」。
- `skills`: 任意。スキルの名前から、コピー元の記録（`source`・`content_sha256`・`imported_at`・`flywheel_version`）への対応。取り込みの口（`flywheel flow skill-import`）が書く。知らないキー・型の違いは検査の誤り。ハッシュには入れない（記録だけが変わっても、フローの `sha256` と `content_sha256` は変わらない）。仕様は `docs/features/flow-skills.md`。

### S5: 系統の名前（名前で切り替わる振る舞いを複製に引き継ぐ）

- エンジンと契約の出力のいくつかの振る舞いは、フローの名前で切り替わる（`ticket-codex`・`ticket-codex-claude-review` の標準のレビューの指摘のまとめ方、`spec-draft-codex` の扱い）。名前を変えて複製しても元と同じ振る舞いにするため、「系統の名前」を足す。
- 系統の名前は、システムでは自分の名前、ファイルの形と `flow.json` の無いフォルダーの形では内部の名前、複製したフォルダーの形では `flow.json` の `derived_from.lineage`（複製の口が、元の系統の名前を写す）。
- 実行の始めに系統の名前を実行の記録（`run_started` の `definition`）に残し、名前で切り替わる振る舞いは、フローの名前か系統の名前で判断する（どちらかが当たれば、名前で切り替わる制限・特別な扱いを掛ける。システムと同じ名前のフォルダーで系統の名前だけを書き換えても、制限は外れない）。記録の無い古い実行は、いまと同じくフローの名前で判断する。
- 元と同じに受けているかは、出力で比べて確かめる（2026-12-10 の答え）。同じステップの結果（レビューの結果など）を入れたとき、複製したフローの実行が出すもの（`ticket-codex` 系は標準のレビューの指摘のまとめ、`spec-draft-codex` は契約の出力）が、元のフローの実行のものと一致する。名前で切り替える判定（`usesStandardReview` など）は外に出ない内部の関数なので、判定の関数そのものではなく、公開の出力で確かめる。
- `gh pr merge` の拒否を外す判断（`internal/flow/engine/deny.go` の移行の間の扱い）には系統の名前を使わない（`flow.json` を手で書き換えて許しを得る道を作らない）。S5 の後は、システムの ticket 系の統合ブランチへ入れるステップが機械のステップになるので、複製したフローにも `gh pr merge` を要る `llm` のステップは無い（下の「S5: 統合ブランチへ入れるステップ」）。

### S5: #1254 のハッシュ（作らずに確かめる）

- 中身をすべて含むハッシュは、実績の評価（#1254）の最初の区切りが作り、実行の記録に残す。中身の範囲（定義・解決した指示文〔システムを使った分も〕・出力の型・スクリプト）・作り方・記録の場所・欄の名前は #1254 が決める。S5 は、ハッシュを作る処理・記録の欄・委譲の記録の列・タスクの詳細の表示を足さない。
- #1254 のハッシュの値の欄の名前は、#1254 の実装に合わせて `content_sha256`。
- サブエージェントの定義は、S5 でも #1254 でもハッシュの材料に入れない（2026-12-10 オーナーの決定。#1828 の「追記 2」）。入れるのは、レビュー役を flywheel へ移す区切り（#1826 の②）。それまでは、プラグインを上げてサブエージェントの中身が変わっても、#1254 のハッシュは変わらない。このことを手引きに明記する。S5 では、#1254 のハッシュにサブエージェントの定義が入っているかを確かめない・足さない。
- S5 が受け持つのは次の 2 つ。
  - フォルダーの形の定義のハッシュが、`<フォルダー>/prompts/` から読んだ指示文の中身から作られること（共有の置き場やシステムの同じ名前の指示文から作らない）。これで、複製したフローの指示文を直すとハッシュが変わる。検査と実行のための写しをいまのファイルの形と同じ手順で作るので、#1254 が写しからハッシュを作る形なら、そのままでそうなる。そうでなければ S5 で合わせる。
  - フォルダーの `origin/` がハッシュに入らないこと（写しに入れないので、#1254 が写しから作る形なら、そのままでそうなる）。なお `agents/` は写しに入れない（サブエージェントの定義はハッシュの材料に入れず、入っているかも確かめない）。
- `flow list`・`flow show` の JSON と `flow.json` の `derived_from` に、#1254 のハッシュの値を出す（下の「S5: 読み取りの口」「S5: 複製の口」）。
- いまのハッシュ（`sha256`）は意味を変えずに残す（走っている実行の写しの照合 `verifyDefinitionCopy` と、記録済みの委譲の記録がこれを使う）。

### S5: 読み取りの口

- どちらも `--workspace`（いまの `flow check` と同じ）を受け、次の形の JSON を標準出力に出す（出力は JSON だけで、`--json` の有無で変わらない）。フローの名前は字面のまま扱う（Codex を主にしたワークスペースでの `ticket` → `ticket-codex` のような読み替えをしない。一覧には `ticket-codex` などもシステムとしてそのまま並ぶ）。
- 検査の結果は `flow check` と同じ検査（プラグインのエージェントの実在の確かめを含む）。プラグインを解決できないときも JSON は出し、各定義の `ok` を false にして、その理由を `problems`（`flow show` では `check.problems`）に入れる。
- 終了コード: JSON を出せたら 0（検査を通らない定義があっても 0）。`flow show` で名前がワークスペースにもシステムにも無い・名前の規則に合わない、またはワークスペースを読めないときは 0 以外で、標準出力に JSON を出さない。
- JSON の型は、いまの `flow check --json` と同じく `internal/flow` に置く（`internal/flow` は `internal/view` を import できないため）。#1827 のサーバーで画面へ渡す形は #1827 で `internal/view` に置く。
- （S6）`flow list` の各件と `flow show` に、真偽の欄 `upstream_newer`（派生元より新しい標準が出たか）を足す。下の「S6: 派生元より新しい標準が出た知らせ」。

`flywheel flow list --json`:

```json
{
  "flows": [
    {
      "name": "ticket",
      "display_name": "標準",
      "source": "builtin",
      "kind": "builtin",
      "layout": "builtin",
      "path": "",
      "description": "…",
      "derived_from": null,
      "lineage": "ticket",
      "ok": true,
      "problems": [],
      "content_sha256": "…",
      "sha256": "…"
    }
  ]
}
```

- 1 つの名前に 1 件。ワークスペースの定義がシステムと同じ名前なら、ワークスペースの定義の 1 件だけ（`kind` は `replace`）を出す（委譲で使われるほう）。
- 並びは内部の名前の昇順。`source` は `builtin`・`workspace`、`kind` は `builtin`・`replace`・`new`、`layout` は `builtin`・`file`・`folder`。`path` はワークスペースの定義のファイル（フォルダーの形は `flow.yaml`）の絶対パスで、システムは空。
- `content_sha256` は #1254 のハッシュの値。`problems` は `flow show` の `check.problems` と同じ形（ファイル・行・理由の並び。通れば空の並び）。
- 検査を通らない定義も出し、`ok` を false、`content_sha256`・`sha256`・`description` を空にする。`derived_from` は `flow.json` のもの（無ければ null）。

`flywheel flow show <名前> --json`:

```json
{
  "name": "tom-standard",
  "display_name": "Tom 用の標準",
  "source": "workspace",
  "kind": "new",
  "layout": "folder",
  "path": "/…/.flywheel/flows/tom-standard/flow.yaml",
  "description": "…",
  "derived_from": { "…": "…" },
  "lineage": "ticket",
  "content_sha256": "…",
  "sha256": "…",
  "check": { "ok": true, "problems": [ { "file": "…", "line": 12, "message": "…" } ] },
  "limits": [ { "name": "self_review", "value": 3 } ],
  "steps": [
    {
      "id": "self-review",
      "kind": "llm",
      "description": "…",
      "engine": "claude",
      "prompt": { "path": "prompts/ticket-self-review.md", "file": "/…/prompts/ticket-self-review.md", "origin": "folder" },
      "agent": null,
      "select_value": "",
      "transitions": [
        {
          "outcome": "findings",
          "to_kind": "goto",
          "to": "self-review-fix",
          "reason": "",
          "limit": { "name": "self_review", "value": 3 },
          "retry": 0,
          "exhausted": { "to_kind": "step", "to": "commit", "reason": "", "limit": null, "retry": 0, "exhausted": null }
        }
      ]
    }
  ]
}
```

- `steps` は定義の宣言順（先頭が開始ステップ）。`transitions` はステップの `on` の宣言順で、`outcome` が「条件」（そのステップがその結果を返したら）にあたる。`to_kind` は `step`・`goto`・`gate`・`fail`・`done`・`retry` のどれか。`fail`・`done` は `to` が空で `reason` に理由。`limit` は戻りの上限の名前と、定義の `limits` の値。`exhausted` は上限が尽きたときの遷移（同じ形。無ければ null）。
- `select` のステップは、振り分けに使う参照を `select_value` に出す（ほかの種類は空）。
- `prompt` は `llm` のステップだけ（ほかは null）。`origin` は `folder`（フォルダーの形の `prompts/`）・`workspace_shared`（共有の `.flywheel/flows/prompts/`）・`builtin`（システム）のどれか。指示文が見つからなければ `file` を空にする。システムの指示文は、利用者のキャッシュの置き場（ワークスペースの外）へ書き出してそのパスを返し、置き場がワークスペースの内側なら書き出さず `file` を空にする。`agent` は `{ "name": "claude-harness:…", "file": "<解決した先>" }` か null（解決した先は、フォルダーの形でもプラグインの定義。実行に使うもの）。
- 構文が読めない定義は `steps`・`limits` を空の並びにし、`check` に理由を入れる。
- 中身の口は、`allow_pr_merge`・モデル・effort・予算・時間の上限を出さない（#1827 の①の範囲で要れば #1827 で足す）。

### S5: 複製の口

- `flywheel flow copy <元の名前> [--name <内部の名前>] [--display-name <表示名>] [--workspace <場所>]`。元の名前は委譲と同じ探し方（ワークスペースが先、無ければシステム。主の AI が Codex のワークスペースでは、システムの `ticket` などは Codex の版に読み替える）で解決する。元が検査を通らなければ複製しない（0 以外）。ワークスペースの定義で `allow_pr_merge` を書いたものは検査を通らないので、複製の元にならない。
- 新しい内部の名前: `--name` があればそれ。無ければ `<元の名前>-copy`、それが使われていれば `<元の名前>-copy-2`・`-copy-3`… と、システム・ワークスペース（ファイルの形・フォルダーの形）のどれとも重ならない最初のもの。`--name` の名前が使われている・規則に合わない・`prompts`・`schemas`・`scripts` のときは、何も作らずに 0 以外で終わる（上書きしない）。
- 新しい表示名: `--display-name` があればそれ（表示名の規則に合わなければ 0 以外）。無ければ「<元の表示名> のコピー」、それがほかのフローの表示名と重なれば「<元の表示名> のコピー 2」「… のコピー 3」… と重ならない最初のもの。`--display-name` で渡した表示名がほかのフローと重なるときは 0 以外。
- 作るもの: `.flywheel/flows/<新しい名前>/` に
  - `flow.yaml`: 元の定義の YAML の最上位の `id` の値を新しい名前に書き換えたもの。ほかの行は元のまま。
  - `prompts/`: 元の `llm` のステップが指す指示文のすべてを、解決した先（元のフォルダー・共有の置き場・システム）から、同じ相対パスで写したもの。
  - `agents/`: 元の `llm` のステップの `agent` が指すサブエージェントの定義のすべてを、元が実行に使う定義（プラグインの `agents/<名前>.md`）から `agents/<名前>.md` として写したもの。控えで、実行・検査・ハッシュには使わない（2026-12-10 の答え）。`agent` を持つステップが無ければ `agents/` は作らない。
  - `flow.json`: `display_name` と `derived_from`（元の `name`・`display_name`・`source`・`layout`・#1254 のハッシュ・`lineage`、複製した flywheel の版、時刻）。元の `flow.json` に `skills` の記録があれば、それも写す。
  - `skills/`: 元の `skills/` の全部（ステップが使わないものを含む。実行権限ごと）。`origin/` には入れない。
  - `origin/`: 複製した時点の元の定義の YAML と、写した指示文・写したサブエージェントの定義の写し。
  - （S6）`scripts/`: 元のワークスペースの定義が利用者のスクリプトを指すときだけ、写すスクリプト（「S6: 利用者のスクリプト」の辿り方で集めたもの）を、元の置き場から同じ相対パスで写したもの。`origin/scripts/` にも同じものを写す。システムのスクリプトは写さない。
- 一時のフォルダーに作り終えてから置き場へ移す。途中で失敗したら何も残さない。作ったら新しいフォルダーの絶対パスを標準出力へ 1 行出す。
- 複製したフローは、置いた時点で「ワークスペースの定義を置いた」ことになる（S1 の方針どおり、有効にするのは人が置くこと）。複製の口はワークスペースの Git へコミットしない。

### S5: 統合ブランチへ入れるステップ（機械のステップへの置き換え）

対象は、システムの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` の 6 つ。いまの `merge`（`llm`・`allow_pr_merge: true`）を、確かめるステップ（`merge-review`・`llm`）と、入れるステップ（`merge`・`pull-request` の `land`）の 2 つに分ける。入る道（レビュー待ちへ `ready` → `merge-route` の `integration`）は変えない。

```yaml
  merge-route:
    kind: select
    value: $steps.resolve.base_kind
    on: { integration: merge-review, default: human-merge }

  merge-review:                                     # いまの merge が行っている確かめのうち、機械にできないものを行い、入れてよいかを返す（入れない）
    kind: llm
    prompt: prompts/ticket-merge-review.md          # Codex の版は prompts/codex-ticket-merge-review.md（engine: codex）
    model: $models.main
    effort: $efforts.main
    session: new
    with: { pr: $steps.publish.pr_number, base: $steps.resolve.base }
    output: schemas/merge-review-result.json        # outcome（approve / blocked）・summary・reviewed_head（確かめた PR の先頭のコミット）
    budget_usd: 3
    timeout: 30m
    on: { approve: merge, blocked: { gate: review-human, detail: $steps.merge-review.summary } }

  merge:                                            # 機械のステップ。land の確かめに「宛先が既定ブランチでない」を足して入れる
    kind: pull-request
    action: land
    with: { pr: $steps.publish.pr_number, base: $steps.resolve.base,
            approved_ref: $steps.merge-review.reviewed_head, forbid_default_base: true }   # 規則 7 の例外（下の「S5: 規則 7 の例外」）
    on:
      landed:   cleanup
      behind:   merge-sync
      mismatch: { gate: review-human, detail: $steps.merge.detail }
      blocked:  { gate: review-human, detail: $steps.merge.detail }
      closed:       { fail: pr_closed }
      merged_other: { fail: merged_unapproved }
      base_changed: { fail: pr_base_changed }
      not_confirmed: { fail: merge_not_confirmed }
```

- `merge-sync`・`merge-sync-resolve`・`merge-push` は、いまの `land-sync`・`land-sync-resolve`・`land-push` と同じ action・指示文・上限（`sync_resolve`）で、`expect_head` に `$steps.merge.head_sha` を渡す。取り込みはマージのコミットで行い、rebase・強制 push はしない。push した後はレビュー待ち（`review`）へ戻る（いまの `land-push` と同じ）。
- `land` の新しい任意の入力 `forbid_default_base`（真偽値）: 真なら、PR の宛先がリポジトリの既定ブランチのとき入れずに `blocked`（`detail` に既定ブランチ宛てと書く）を返す。新しい outcome は足さない（`reflect` などの `land` の遷移を変えない）。既定ブランチは、`deny.go` の `defaultBranch` と同じく resolve の出力の `default_branch`、無ければ origin の HEAD から決め、分からなければ `blocked` にする。
- `merge-review` に入ってから `merge` が入れ終えるかレビュー待ちへ戻るまでの間に runner が落ちたときは、いまのレビュー待ちからの `land` と同じく、別の待ちへ移らずに失敗で終える。
- 最上位の `overridable` の `merge-route.integration: [merge, human-merge]` は `[merge-review, human-merge]` に直す（統合ブランチ宛ても人のマージにできる、は変えない）。
- システムの定義には `allow_pr_merge` を書かない。定義の文法はこのキーを受けたまま残す（S5 の前に始めた実行の写しを読むため）。ワークスペースの定義の検査では誤りにする（下の「安全の線」）。
- 移行: S5 の前に始めた実行は、始めたときの定義の写し（`merge` が `llm` で `allow_pr_merge: true`）で最後まで動き、`merge` のステップには `gh pr merge` の拒否を渡さない（いまの `mayMergePR` の扱いのまま）。
- `prompts/ticket-merge.md`・`prompts/codex-ticket-merge.md`・`schemas/merge-result.json` は、S5 の前に始めた実行の写しが使うので、移行の間は消さない（システムの定義からは指さない）。

**統合ブランチへ入れる確かめの一覧**（いまの `merge` が行っている確かめ。2026-12-10 に実物から書き出した。出どころ: `internal/flow/assets/files/workflows/prompts/ticket-merge.md`・`prompts/codex-ticket-merge.md`、手元に導入済みの claude-harness 5.6.0 の `skills/pr-merge/SKILL.md`）

| # | いまの確かめ | 出どころ | 置き換えた後に行うステップ |
|---|---|---|---|
| 1 | PR の実際の宛先が `inputs.base` と同じ（違えば入れない） | ticket-merge.md・codex-ticket-merge.md | `merge`（`land` の確かめ: 違えば `base_changed` で失敗） |
| 2 | PR の宛先がリポジトリの既定ブランチでない（既定ブランチ宛てなら入れない。pr-merge では本番ゲートとして人の承認を求める） | ticket-merge.md・codex-ticket-merge.md・pr-merge の Phase 0-1（preflight のゲート判定） | `merge`（`forbid_default_base`: 既定ブランチ宛てなら `blocked`） |
| 3 | CI のチェックが失敗していない（`ci_failed`） | pr-merge の Phase 0-1（preflight）・codex-ticket-merge.md（チェック結果） | `merge`（`land` の確かめ: 失敗・取り消しのチェックがある・チェックを読めないときは `blocked`。未完了だけでは止めず、名前を結果の詳細に残す。宛先の CI の宣言が after-merge なら見ない）と `merge-review`（preflight を実行し、`blocking` なら `blocked`） |
| 4 | 宛先と衝突していない（`conflicting`。いまは Phase 2 で LLM が rebase して push する） | pr-merge の Phase 0-1・Phase 2 | `merge`（`land` の確かめ: 宛先の最新を含まなければ `behind` → `merge-sync` でマージのコミットで取り込み、衝突は `merge-sync-resolve` が直し、push してレビュー待ちへ戻る） |
| 5 | 変更を求めるレビュー（`CHANGES_REQUESTED`）が無い | pr-merge の Phase 0-1（preflight） | `merge-review`（preflight の `blocking`） |
| 6 | GitHub がマージを止めていない（`merge_blocked`。ブランチ保護など） | pr-merge の Phase 0-1（preflight）・codex-ticket-merge.md（マージ可否） | `merge-review`（preflight の `blocking`）と `merge`（GitHub が入れる命令を拒めば `blocked`） |
| 7 | 外部のレビューの投稿を待つ（既定で 60 秒間隔・最大 10 回） | pr-merge の Phase 0-1（preflight） | `merge-review`（preflight をそのまま実行） |
| 8 | 状態が `COMMENTED` のレビューの本文に、重大な指摘が無い | pr-merge の Phase 0-1 の手順 4 | `merge-review` |
| 9 | PR 本文と紐づく Issue の要件を満たす。会話に人の保留の指示・未対応の依頼が無い | pr-merge の Phase 3 の手順 1 | `merge-review` |
| 10 | コードレビュー（統合ブランチ宛て: リスクゲートに当たらなければ code-reviewer 1 体、当たれば〔sensitive なパスへの変更・`COMMENTED` の本文あり〕要件・セキュリティ・テストの 3 つの観点の並列のレビューと、指摘ごとの finding-verifier の反証。1 つでも残れば入れない） | pr-merge の Phase 3 の分岐 B・C | `merge-review`（Claude の版。Codex の版は、いまの codex-ticket-merge.md と同じく行わない） |
| 11 | マージのリスクの区分を判定し、根拠を PR にコメントで残す（区分は入れるかどうかを変えない） | pr-merge の Phase 3.5 | `merge-review`（Claude の版） |
| 12 | 人の判断が要る・ブロッカーが残るなら入れずに止める | ticket-merge.md・codex-ticket-merge.md | `merge-review` の `blocked` → `review-human` |
| 13 | 入れた後に、PR が入ったことを確かめる | pr-merge の Phase 4 の手順 3 | `merge`（`land` の確かめ: 入れた後に状態・宛先・先頭を読み直し、違えば `not_confirmed` で失敗） |
| 14 | PR の実際の先頭を確かめる（確かめた中身を入れる） | codex-ticket-merge.md | `merge-review`（確かめる前の先頭を `reviewed_head` で返す。Claude の版も同じ）と `merge`（PR の先頭が違えば `mismatch`） |

- 置き換えで足す確かめ（いまは無い）: PR の先頭が `merge-review` の確かめた先頭（`reviewed_head`）と同じ（違えば `mismatch`）・下書きの PR を入れない（`land` の確かめ）。
- 確かめではない振る舞いの違い: 入れ方は、いまと同じく squash。いまの `/pr-merge` は `--delete-branch` で GitHub の作業ブランチを消すが、`land` は消さない（「やらないこと」）。
- `merge-review` の指示文は、Claude の版は `/pr-merge` の Phase 0-1 から Phase 3.5 までを行い、Phase 4（マージ）を行わずに、確かめた PR の先頭を `reviewed_head` に入れて `approve` か `blocked` を返す。Codex の版は、いまの codex-ticket-merge.md の確かめ（先頭・宛先・チェック結果・マージ可否）を行い、同じ形で返す。どちらの版も `gh pr merge` の拒否を渡される。

### S5: 規則 7 の例外（既定ブランチ宛てを拒む `land` は、直前の確かめのステップの出力から先頭を受けてよい）

いまの規則 7（`internal/flow/workflow/landrules.go`）は、入れる段（`pull-request` の `action: land`）の `with.approved_ref` を `$edge.<名前>` に限り、その段へ入るすべての遷移が `$gate.approved_ref`（人の待ちの解決）で渡す形しか通さない。上の `merge` は確かめのステップ（`merge-review`）の出力から先頭を受けるので、例外を足す（2026-12-10 オーナーの決定）。

- **例外の対象**: `with.forbid_default_base` がリテラルの `true` の入れる段だけ（参照・`false`・書かないときは対象外で、いまの規則のまま）。
- **例外で許す形**: その段の `with.approved_ref` を `$steps.<確かめのステップ>.<欄>` で受けてよい。ただし次をすべて満たすときだけ。
  - `<確かめのステップ>` の種類が `llm`。
  - その入れる段へ入るすべての遷移が、`<確かめのステップ>` から出る（直前のステップがいつもその確かめのステップ。別のステップから入る遷移があれば誤り）。
- **例外でも許さない形**: `approved_ref` にリテラル・`$inputs`・`llm` でないステップの出力を渡す形。`$gate.approved_ref` を入れる段以外へ渡す形（いまのまま）。
- **付け替えの規則（§6.2 の規則 7 の付け替えの扱い）は、例外の段にも同じく効く**: 例外の段の遷移と、例外の段へ入る遷移（`merge-review.approve`）は `overridable.routes` に宣言できない。例外の段は `overridable.routes` の候補にも `overridable.skips` にも挙げられない。`with`（`forbid_default_base` を含む）は上書きで書き換えられない（いまの閉じたキーのまま）。
- **人の待ちを経ない理由と、守るもの**: 例外の段は既定ブランチ宛ての PR を入れない（`forbid_default_base`。実行の時にエンジンが確かめる）ので、既定ブランチへ入れる経路は、いままでどおり人の承認から先頭を受ける `land` だけになる。統合ブランチへは、`merge-review` の確かめと、`land` の先頭の一致（確かめた中身だけが入る）の後に入る。
- **規則の文書**: claude-harness のリポジトリは触らない。例外の対象・許す形・許さない形・理由は、flywheel の正本の `internal/flow/README.md` の「写した後に振る舞いを変えた点」に書き、`landrules.go` の先頭のコメントの要約を直す。flywheel のコードのコメントが例外の説明として claude-harness の §6.2 を引く箇所は、flywheel の文書を指すように直す（claude-harness の runtime の規則 7 にはこの例外を入れない）。

### S6: 利用者のスクリプトの置き場

```
.flywheel/flows/
  quick-build.yaml          # ファイルの形。run: <名前> は scripts/<名前>.sh（共有）を見る
  prompts/                  # ファイルの形の共有の指示文の置き場（いままでどおり）
  scripts/                  # ファイルの形の共有の利用者のスクリプトの置き場（S6 で置けるようにする）
    notify-slack.sh
  tom-standard/             # フォルダーの形
    flow.yaml
    prompts/
    scripts/                # このフローだけの利用者のスクリプト（S6 で置けるようにする。共有の scripts/ へは落ちない）
      check-docs.sh
      lib/
        common.sh           # check-docs.sh から "$(dirname "$0")/lib/common.sh" で読み込むもの
    origin/
      scripts/              # 複製したときの元の利用者のスクリプトの控え
```

- 写しの `scripts/` には、システムのスクリプトの全部と、定義が指す利用者のスクリプト（と、そこから辿れるもの）だけを並べる。同じ相対パスがあれば、並べる前に検査で落とす。
- 検査の誤りの文は、ファイルの形・フォルダーの形のどちらでも、利用者のスクリプトのパスとシステムのスクリプトのパスの両方を出す。

### S6: `repo-quality-gate` と `pr-ci-wait` の中身

```
internal/flow/assets/files/workflows/scripts/
  repo-quality-gate.sh      # 新しい。quality-gate.sh と同じ宣言の読み方で、lib/ の写しの実行器で回す
  pr-ci-wait.sh             # 新しい。ci-wait-pr.sh と同じ入力・出力で、lib/ の写しで待つ
  ticket-minimal-branch.sh  # 新しい。resolve の鍵から feature/<鍵>-minimal を返す
  quality-gate.sh           # 変えない（過去の標準・reflect が使う）
  ci-wait-pr.sh             # 変えない（過去の標準が使う）
  lib/
    declarations.sh         # いまのまま（宣言を読む）
    quality-check-runner.sh # 新しい。claude-harness の写し（写した元のコミットは internal/flow/README.md）
    command-allowlist.sh    # 新しい。実行系の許可の一覧の写し（#1254 のハッシュに入るよう .sh で持つ）
    ci-wait.sh              # 新しい。claude-harness の写し
    ci-trigger.sh           # 新しい。claude-harness の写し
```

- 写しは、写した元のコミットからの直しを最小にする（置き場のパス・許可の一覧の読み方・`$(dirname "$0")` の書き方に合わせる直しだけ）。直した点は `internal/flow/README.md` の「写した後に振る舞いを変えた点」に書く。
- `assets/SHA256SUMS` に新しいファイルを足す。過去の標準のスクリプト（`quality-gate.sh`・`ci-wait-pr.sh`）の行は変えない。

### S6: 派生元より新しい標準が出た知らせの決め方

- `flow check`・`flow list`・`flow show` は、ワークスペースのフォルダーの形の定義ごとに `flow.json` を読み、`derived_from.source` が `builtin` なら、`derived_from.name` のシステムのフローの #1254 のハッシュ（`flow list` が出すものと同じ値）を求めて、`derived_from.content_sha256` と比べる。
- システムのフローが無い・その定義が検査を通らずハッシュが空・`derived_from.content_sha256` が空なら、比べずに知らせない（`upstream_newer` は false）。
- 比べた結果は表示にだけ使い、実行の記録・契約・委譲の記録には残さない。

## 受入基準

### 品質ゲート（S6）

- [ ] `ticket-v2` の品質ゲートのステップ（id `quality`）は `run: repo-quality-gate` である
- [ ] `HARNESS_SCRIPTS_DIR` を存在しないディレクトリにしても、`repo-quality-gate` は宣言のゲートを実行し、ゲートがすべて通れば `pass` を返す
- [ ] 宣言が宛先にも home にも無いとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] 宣言の形が違うとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] `dir` が拒否されるとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] 許可の一覧に無い実行系があるとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] ゲートが 1 つも無いとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] ゲートが落ちるとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] ゲートがすべて通るとき、`repo-quality-gate` は、同じ宣言・同じ作業ツリーに対して、いまの `scripts/quality-gate.sh`（5.6.0 以上のプラグインで動かしたもの）と同じ `result` を返す
- [ ] `repo-quality-gate` は、ゲートの `dir` か最上位の `dir` を含む宣言を、プラグインの版を読まずに実行する（`HARNESS_PLUGIN_VERSION` が 5.6.0 未満でも `undeclared` にしない）
- [ ] `repo-quality-gate` が実行を許す実行系の一覧は、flywheel の資材の写しから読む（プラグインの `config/command-allowlist.txt` を消しても結果が変わらない）
- [ ] ワークスペースの `.flywheel/quality-gates.yaml` に対象のリポジトリのリストがあるとき、`repo-quality-gate` のステップはそのリストで検査し、記録の `declaration.source` は `workspace` になる
- [ ] `run` が `repo-quality-gate` のステップを持つ定義の実行は、最初のステップの前に home の宣言の控え（実行のフォルダの `declarations/home.json`）を作る
- [ ] `ticket-v2` の `quality` のステップの出力は `schemas/quality-gate.json` の形である
- [ ] `ticket-v2` の `quality` のステップの出力は、契約の出力の `quality_gate` に写る
- [ ] `ticket-v2` の `quality` のステップは、`pass` で `publish` へ進む（S6 の前と同じ）
- [ ] `ticket-v2` の `quality` のステップは、`fail` で `fix` へ進む（S6 の前と同じ）
- [ ] `ticket-v2` の `quality` のステップは、`undeclared` で失敗で終わる（S6 の前と同じ）
- [ ] `quality-check-runner.sh` と実行系の許可の一覧の写しはシステムの資材の `scripts/lib/` の下にあり、`scripts/` の直下には無い
- [ ] `scripts/lib/` の下の `quality-check-runner.sh` の写しを 1 バイト変えると、`ticket-v2` の #1254 のハッシュ（`content_sha256`）が変わる
- [ ] `scripts/lib/` の下の実行系の許可の一覧の写しを 1 バイト変えると、`ticket-v2` の #1254 のハッシュ（`content_sha256`）が変わる

### CI 待ち（S6）

- [ ] `ticket-v2` の CI 待ちのステップ（id `ci`）は `run: pr-ci-wait` である
- [ ] `HARNESS_SCRIPTS_DIR` を存在しないディレクトリにしても、`pr-ci-wait` はチェックが成功した PR で `green` を返す
- [ ] すべてのチェックが成功した PR で、`pr-ci-wait` はいまの `scripts/ci-wait-pr.sh` と同じく `green` を返す
- [ ] チェックに失敗があり失敗ログがあるとき、`pr-ci-wait` はいまの `scripts/ci-wait-pr.sh` と同じく `red` を返す
- [ ] チェックに失敗があり失敗ログが空のとき、`pr-ci-wait` はいまの `scripts/ci-wait-pr.sh` と同じく `red_no_log` を返す
- [ ] 上限の時間内にチェックが終わらないとき、`pr-ci-wait` はいまの `scripts/ci-wait-pr.sh` と同じく `timeout` を返す
- [ ] PR にチェックが 1 つも現れないとき（いまの `ci-wait-pr.sh` が呼ぶ `ci-wait.sh` と同じ、チェックが現れないことを確かめる待ちの後に、チェックが 0 件のとき）、`pr-ci-wait` は `none` を返す
- [ ] `ticket-v2` の `ci` が `none` を返すと、失敗にせず次のステップ（`linux-ci`）へ進む
- [ ] 宛先の `.claude-harness/ci.json` が `{"trigger": "after-merge"}` のとき、`pr-ci-wait` はチェックを待たずに `skipped` を返す
- [ ] 宛先の `.claude-harness/ci.json` が無い・`per-push`・宣言の形でないとき、`pr-ci-wait` はチェックを待つ
- [ ] PR が見つからないとき、`pr-ci-wait` は `none` を返さず、0 でない終了コードで終わる（ステップの誤りになる）
- [ ] `ticket-v2` の `ci` のステップの遷移は S6 の前と同じ
- [ ] `ci-wait.sh`・`ci-trigger.sh` の写しはシステムの資材の `scripts/lib/` の下にあり、`scripts/` の直下には無い
- [ ] `scripts/lib/` の下の `ci-wait.sh` の写しを 1 バイト変えると、`ticket-v2` の #1254 のハッシュ（`content_sha256`）が変わる

### E2E（S6）

- [ ] `prompts/ticket-v2-e2e.md` は、`claude-harness:` で始まる名前・`/create-e2e`・`/explain-e2e` を含まない
- [ ] `ticket-v2` の `e2e` のステップは、`agent` に `claude-harness:` の名前を書かない
- [ ] `prompts/ticket-v2-e2e.md` は、要件の正本の受入基準のうち実物を起動しないと確かめられないものを対象に、作ったものを起動して利用者が使う入口（CLI・HTTP・画面など）から操作する試験を書いて実行するよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、単体・結合の試験を書くことを求めない
- [ ] `prompts/ticket-v2-e2e.md` は、リポジトリにある E2E の仕組みと実行のコマンドを探して使うよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、受入基準とシナリオの対応表を `traceability` に書くよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、書いた試験をコミットせず作業ツリーに残すよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、push をしないよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、ブランチの切り替えをしないよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、試験が落ちたとき実装を直さないよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、試験が落ちたとき `fail` を返すよう指示する
- [ ] `prompts/ticket-v2-e2e.md` は、試験が落ちたとき、どのシナリオが・どう落ちたか・関係するファイルを書いた `failure_summary` を返すよう指示する
- [ ] `ticket-v2` の `e2e` のステップの種類は S6 の前と同じ
- [ ] `ticket-v2` の `e2e` のステップの `session` は S6 の前と同じ
- [ ] `ticket-v2` の `e2e` のステップの `with` は S6 の前と同じ
- [ ] `ticket-v2` の `e2e` のステップの出力の型（`schemas/e2e-result.json`）は S6 の前と同じ
- [ ] `ticket-v2` の `e2e` のステップの遷移は S6 の前と同じ

### 利用者のスクリプト（S6）

- [ ] ワークスペースに `.flywheel/flows/scripts/<名前>.sh` があっても、`flywheel flow check` と `flywheel flow start` は、それだけを理由に誤りにしない
- [ ] フォルダーの形の定義の中に `scripts/<名前>.sh` があっても、`flow check` と `flow start` は、それだけを理由に誤りにしない
- [ ] ファイルの形の定義の `kind: command` のステップに `run: <名前>` と書くと、`.flywheel/flows/scripts/<名前>.sh` が実行される
- [ ] フォルダーの形の定義の `kind: command` のステップに `run: <名前>` と書くと、`<フォルダー>/scripts/<名前>.sh` が実行される
- [ ] フォルダーの形の定義の `run: <名前>` は、共有の `.flywheel/flows/scripts/<名前>.sh` にだけあるスクリプトを使わず、検査を通らない
- [ ] システムの定義の `run: <名前>` は、`.flywheel/flows/scripts/<名前>.sh` があっても、それを実行しない
- [ ] 利用者のスクリプトから `"$(dirname "$0")/lib/<名前>.sh"` の書き方で読み込む置き場のスクリプトは、実行の時にその書き方で読み込める
- [ ] 利用者のスクリプトの名前がシステムのスクリプトと同じとき、その名前を `run` に書いた定義は検査を通らない
- [ ] 利用者のスクリプトの名前がシステムのスクリプトと同じとき、`flow check` は、2 つのファイルのパスを理由に出す
- [ ] 利用者のスクリプトから辿る置き場のスクリプトの相対パスがシステムのスクリプト（`lib/declarations.sh` など）と同じとき、その定義は検査を通らない
- [ ] 利用者のスクリプトの名前がプラグインのスクリプトと同じとき、その名前を `run` に書いた定義は検査を通らない
- [ ] ワークスペースの定義の `run` が、システム・プラグイン・その定義の置き場のどこにも無い名前なら、定義は検査を通らない
- [ ] 置き場の `scripts/` かその中のファイルがシンボリックリンクのとき、`flow check` は誤りにする
- [ ] 置き場の `scripts/` かその中のファイルがシンボリックリンクのとき、`flow start` は誤りにする
- [ ] 置き場の `scripts/` かその中のファイルが通常のディレクトリ・ファイルでないとき、`flow check` は誤りにする
- [ ] 置き場の `scripts/` かその中のファイルが通常のディレクトリ・ファイルでないとき、`flow start` は誤りにする
- [ ] `.flywheel/flows/schemas/` があるとき、`flow check` は、いまと同じく誤りにする
- [ ] `.flywheel/flows/schemas/` があるとき、`flow start` は、いまと同じく誤りにする
- [ ] `<フォルダー>/schemas/` があるとき、`flow check` は、いまと同じく誤りにする
- [ ] `<フォルダー>/schemas/` があるとき、`flow start` は、いまと同じく誤りにする
- [ ] `kind: command` 以外のステップに `run` を書いた定義は検査を通らない（利用者のスクリプトは `kind: command` のステップからだけ実行される）
- [ ] 利用者のスクリプトを指すワークスペースの定義で始めた委譲の記録のハッシュ（`sha256`）は、スクリプトの中身を 1 バイト変えて始め直すと変わる
- [ ] 利用者のスクリプトを指すワークスペースの定義で始めた委譲の記録のハッシュ（`sha256`）が変わるとき、タスクの詳細の「委譲先の実行」の区画に出るハッシュの先頭も変わる
- [ ] 利用者のスクリプトは、カレントディレクトリを作業ツリーにして起動される
- [ ] 利用者のスクリプトは、`with` の値を `--<名前> <値>` の引数で受け取る
- [ ] 利用者のスクリプトの環境に `HARNESS_WORKSPACE_QUALITY_GATE` は無い
- [ ] `exit` の表を書いた利用者のスクリプトのステップは、終了コードに対応する結果で次へ進む（出力の JSON が無くてもよい）
- [ ] `output` にシステムの出力の型を書いた利用者のスクリプトのステップは、標準出力の JSON をその型で確かめ、合わなければ型に合わない出力として扱う
- [ ] 利用者のスクリプトのステップの標準出力と標準エラーは、実行の記録のログ（`logs/<ステップ>.<回>.stdout`・`.stderr`）に残る
- [ ] ワークスペースの定義のいまのハッシュ（`sha256`）は、定義が指す利用者のスクリプトの中身を 1 バイト変えると変わる
- [ ] ワークスペースの定義の #1254 のハッシュ（`content_sha256`）は、定義が指す利用者のスクリプトの中身を 1 バイト変えると変わる
- [ ] 利用者のスクリプトを指さないワークスペースの定義の `sha256` は、S6 の前と同じ
- [ ] 実行を始めた後に利用者のスクリプトを書き換えても、その実行は始めたときのスクリプトの写しを実行する
- [ ] 実行のフォルダの写しの利用者のスクリプトが始めたときから変わっていれば、`resume` は実行を開き直さず、結果の状態（`state`）を `waiting` にし、`summary` に「changed since the run started」を含める（いまの写しの定義が変わったときの `resume` と同じ）
- [ ] 利用者のスクリプトを指すワークスペースのフローを `flywheel flow copy` で複製すると、写すスクリプトが新しいフォルダーの `scripts/` に、元とバイト単位で同じに写る
- [ ] 利用者のスクリプトを指すワークスペースのフローを `flywheel flow copy` で複製すると、写すスクリプトが新しいフォルダーの `origin/scripts/` に、元とバイト単位で同じに写る
- [ ] 利用者のスクリプトを指すワークスペースのフローを複製した直後のフローは、`flow check` を通る
- [ ] システムのフローを `flywheel flow copy` で複製しても、新しいフォルダーに `scripts/` はできない

### 外せない線（S6）

- [ ] `ticket-v2` と `ticket-minimal` は、どちらも PR を作るステップ（`publish`）を持つ
- [ ] `ticket-v2` と `ticket-minimal` は、どちらも `contract_kind: review` のレビュー待ち（`review`）を持つ
- [ ] `ticket-v2` と `ticket-minimal` は、どちらも入れるステップ（`land` と `merge`）を持つ
- [ ] `ticket-v2` と `ticket-minimal` は、どちらも既定ブランチ宛ての人のマージ（`human-merge`）を持つ
- [ ] `ticket-minimal` を `flywheel flow copy` で複製した直後のフローは、`publish`・`review`（`contract_kind: review`）・`land`・`merge`・`human-merge` のステップを持つ
- [ ] `publish`・`review`・`land`・`merge`・`human-merge` のステップを持たないワークスペースの定義も、ほかに誤りが無ければ `flywheel flow check` を通って 0 で終わる

### 最小のフロー（S6）

- [ ] システムに `ticket-minimal` があり、ワークスペースに定義を置かずに `flywheel flow check ticket-minimal` を実行すると 0 で終わる
- [ ] `ticket-minimal` の入力の名前と型は、`keep_open_issue` を除いて `ticket-v2` と同じ
- [ ] `ticket-minimal` は、`analyze`・`design`・`e2e`・`self-review`・`commit`・`linux-ci` のステップを持たない
- [ ] `ticket-minimal` の `llm` のステップのうち、レビュー待ちより前にあるのは、委譲のステップ（`delegate`）と、直すステップ（`fix`）と、取り込みの衝突を直すステップ（`sync-resolve`）だけ
- [ ] `ticket-minimal` の作業ブランチの名前は `feature/<鍵>-minimal` になる
- [ ] `ticket-minimal` の `delegate` と `fix` の指示文は、`claude-harness:` で始まる名前とスキルの呼び出し（`/` で始まるスキル名）を含まない
- [ ] `ticket-minimal` の `delegate` と `fix` のステップは、`agent` を書かない
- [ ] `ticket-minimal` の `delegate` の指示文は、受入基準の試験を必須とするよう指示する
- [ ] `ticket-minimal` の `delegate` の指示文は、試験にできない基準は理由を付けて「人が確かめる」に回すよう指示する
- [ ] `ticket-minimal` の `delegate` の指示文は、コミットまで行うよう指示する
- [ ] `ticket-minimal` の `delegate` の指示文は、push をしないよう指示する
- [ ] `ticket-minimal` の `delegate` の指示文は、ブランチの切り替えをしないよう指示する
- [ ] 委譲先の宣言の操作の `flow` に `ticket-minimal` を並べると、計画を作る判断点（J2）が `ticket-minimal` を選べる
- [ ] `ticket-minimal` では、`delegate` の後、品質ゲート（`quality`。`run: repo-quality-gate`）を通らずに PR を作るステップ（`publish`）へ着く遷移が無い
- [ ] `ticket-minimal` では、PR を作った後、CI 待ち（`ci`。`run: pr-ci-wait`）を通ってから、`contract_kind: review` のレビュー待ちの関門（`review`）へ着く
- [ ] `ticket-minimal` の品質ゲートが `fail` を返すと、失敗の抜粋を `fix` へ渡す
- [ ] `ticket-minimal` の品質ゲートが `fail` を返し続けて `limits.rework` を使い切ったら、失敗で終わる
- [ ] `ticket-minimal` の品質ゲートが `undeclared` を返すと、失敗で終わる
- [ ] `ticket-minimal` の CI 待ちが `red` を返すと、失敗ログの抜粋を `fix` へ渡す
- [ ] `ticket-minimal` の CI 待ちが `red` を返し続けて `limits.rework` を使い切ったら、失敗で終わる
- [ ] `ticket-minimal` の CI 待ちが `red_no_log` を返すと、`fix` へ進まずに人を待つ関門 `ci-pending` で止まる
- [ ] `ticket-minimal` の CI 待ちが `timeout` を返すと、CI 待ちを 1 回だけやり直す
- [ ] `ticket-minimal` の CI 待ちがやり直しでも `timeout` を返すと、人を待つ関門 `ci-pending` で止まる
- [ ] `ticket-minimal` の CI 待ちが `none` を返すと、止まらずにレビュー待ち（`review`）へ進む
- [ ] `ticket-minimal` の `limits.rework` は 3
- [ ] `ticket-minimal` のレビュー待ちから後のステップと `ci-pending`・`design-deviation` は、`ticket-v2` の同じ id のステップと、種類が同じ
- [ ] `ticket-minimal` のレビュー待ちから後のステップと `ci-pending`・`design-deviation` は、`ticket-v2` の同じ id のステップと、指示文が同じ
- [ ] `ticket-minimal` のレビュー待ちから後のステップと `ci-pending`・`design-deviation` は、`ticket-v2` の同じ id のステップと、遷移が同じ

### 派生元より新しい標準が出た知らせ（S6）

- [ ] フォルダーの形の定義の `flow.json` の `derived_from` が `source: builtin` で、`derived_from.content_sha256` が `derived_from.name` のシステムのフローのいまの #1254 のハッシュと違うとき、`flow check` のテキストのその定義の行に「派生元より新しい標準が出た（<元の名前>）」と出る
- [ ] 同じとき、`flow list --json` のその件の `upstream_newer` は true になる
- [ ] 同じとき、`flow show --json` の `upstream_newer` は true になる
- [ ] `derived_from.content_sha256` がシステムのフローのいまの #1254 のハッシュと同じとき、`upstream_newer` は false で、`flow check` に知らせが出ない
- [ ] `flow.json` か `derived_from` の無い定義では、`upstream_newer` は false で、`flow check` に知らせが出ない
- [ ] `derived_from.source` が `workspace` の定義では、`upstream_newer` は false で、`flow check` に知らせが出ない
- [ ] `derived_from.name` のシステムのフローが無い定義では、`upstream_newer` は false である
- [ ] `derived_from.name` のシステムのフローが無い定義では、`flow check` に知らせが出ない
- [ ] `derived_from.name` のシステムのフローが無い定義では、検査は通る
- [ ] 派生元より新しい標準が出ていることは、`flow check` の検査の結果と終了コードを変えない
- [ ] 派生元より新しい標準が出ていても、`flow check`・`flow list`・`flow show` は `.flywheel/flows/` の下のファイルを書き換えない

### いまの標準を変えない（S6）

- [ ] `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review`・`reflect` の定義の `assets/SHA256SUMS` の行は、S6 の前と同じ
- [ ] `scripts/quality-gate.sh`・`scripts/ci-wait-pr.sh`・`scripts/promotion-gate.sh`・`scripts/workspace-quality-gate.sh`・`scripts/lib/declarations.sh`・`prompts/ticket-e2e.md` の `assets/SHA256SUMS` の行は、S6 の前と同じ
- [ ] 対象のリポジトリの宣言（`.claude-harness/quality-gate.json`・`ci.json`）の形と読む順は、S6 の前と同じ（S6 の前に通った宣言は、`repo-quality-gate`・`pr-ci-wait` でも同じ結果になる）

### 文書（S6）

- [ ] `docs/architecture.md` のワークスペースの定義の段に、利用者のスクリプトを置き場の `scripts/`（ファイルの形は `.flywheel/flows/scripts/`、フォルダーの形は `<フォルダー>/scripts/`）に置けることが書かれている
- [ ] `docs/architecture.md` のワークスペースの定義の段に、出力の型はシステムだけであることが書かれている
- [ ] `docs/architecture.md` に「出力の型・つなぎのスクリプトはシステムのものを使う」の記述が無い
- [ ] `internal/flow/README.md` に、`scripts/lib/` の下の写しの写した元（claude-harness のコミット）が書かれている
- [ ] `internal/flow/README.md` に、`.flywheel/flows/scripts/` があれば `start` も `check` も誤りにするという記述が無い
- [ ] `internal/flow/README.md` に、利用者のスクリプトの置き場が書かれている
- [ ] `internal/flow/README.md` に、利用者のスクリプトへの入力の渡し方が書かれている
- [ ] `internal/flow/README.md` に、利用者のスクリプトの結果の返し方が書かれている
- [ ] `internal/flow/README.md` に、利用者のスクリプトの名前の重なりの規則が書かれている
- [ ] `internal/flow/README.md` に、最小のフロー（`ticket-minimal`）が書かれている
- [ ] `internal/flow/README.md` に、派生元より新しい標準が出た知らせが書かれている
- [ ] `internal/flow/README.md` に、「スクリプトの中でマージ・既定ブランチへの push をしない」が書かれている
- [ ] `internal/flow/README.md` に、スクリプトの中から勝手に入れる抜け道は GitHub のブランチ保護に任せることが書かれている
- [ ] `internal/flow/README.md` に、外せない線（PR・レビュー待ち・マージ）はシステムの `ticket-v2`・`ticket-minimal` が持つことで守り、定義の検査では断らないことが書かれている
- [ ] `internal/flow/README.md` に、PR・レビュー待ち・マージを外すと、いまの core では完了の検証と入れる操作の受け渡しが働かないことが書かれている

## クリティカル設計決定

> この節の「決めた元」の行のうち、S5 の項目のものは S5（#1828）の下書きのときの問いと答え・添え書きを指す。S6 の項目のものは、この下書き（課題 C-84）の問いと答え・添え書きを指す。

### ファイルの形とフォルダーの形を併存させ、フォルダーの形は自分の中だけを読む

- **採用案**: `.flywheel/flows/<名前>.yaml`（ファイルの形）はいままでどおり読み、`.flywheel/flows/<名前>/flow.yaml`（フォルダーの形）を足す。同じ名前で両方あれば検査の誤り。フォルダーの形の指示文は `<フォルダー>/prompts/` だけから読み、システムへ落ちない。
- **理由**: オーナーの決定で、既存の `.flywheel/flows/` は直さずに動く必要がある。複製と元が同じ指示文のファイルを指さないこと（#1828 の 1）を、置き場の規則で保証するには、フォルダーの形から外へ落ちる道を無くすのが確か。両方あるときに片方を黙って選ぶと、どちらで動いたかが分からなくなる。
- **代替案**: (a) 既存のファイルの形をフォルダーの形へ自動で移す — オーナーの「直さなくても動く」に反し、ワークスペースの Git の差分を勝手に作る。(b) フォルダーの形でも置いていない指示文はシステムへ落とす（S1 の export の決定と同じ）— 複製したフローが flywheel を上げたときに黙って変わり、元と同じファイルを指す道が残る。
- **影響範囲**: `internal/flow` の定義の探し方・検査・一覧（`check` の名前の集め方を含む）、壊れた定義の確かめ直し（置き場の更新の数え）、手引き。

### ハッシュは実績の評価（#1254）が作り、S5 は確かめるだけにする（DB スキーマ）

- **採用案**: 中身をすべて含むハッシュを作って実行の記録に残す作業は、実績の評価（#1254）の最初の区切りが行う。S5 はハッシュを作る処理・記録の欄・委譲の記録の列（DB のマイグレーション）・タスクの詳細の表示を足さない。S5 は、フォルダーの形にした後も、複製したフローの指示文を直すとそのハッシュが変わることを確かめる。サブエージェントの定義をハッシュの材料に入れる作業は、S5 でも #1254 でも行わず、#1826 の②（レビュー役を flywheel へ移す区切り）で行う。それまでプラグインを上げてサブエージェントの中身が変わってもハッシュが変わらないことを、手引きに明記する。#1254 のハッシュがまだ main に無ければ、#1254 を先に入れる（サブエージェントの定義の扱いを理由にした出す順の条件は置かない）。いまの `sha256` は意味を変えずに残す。
- **理由**: 両方でハッシュを作ると、作り方・欄・列が衝突する（オーナーの決定）。サブエージェントの定義を実行に使う形を決めるのは #1826 の②なので、ハッシュに入れる範囲もそこで決めるのが筋になる。`sha256` は走っている実行の写しの照合（`verifyDefinitionCopy`）と記録済みの委譲の記録が使っており、意味を変えると、上げる前に始めた実行の再開が「写しが変わった」と誤って止まる。
- **代替案**: (a) S5 でハッシュを作り、#1254 はそれを使う — #1254 の最初の区切りの範囲と重なり、衝突する。(b) `sha256` の作り方を変える — 上の照合が壊れ、記録済みの値と比べられなくなる。(c) サブエージェントの定義（プラグインの定義）を #1254 のハッシュに入れ、S5 で確かめる — 実行に使う定義の置き場が #1826 の②で変わるので、入れ方を 2 度決めることになる。
- **影響範囲**: S5 と #1254 の出す順（#1254 の最初の区切りが先）。`internal/flow`（フォルダーの形の写しからハッシュを作ること）、手引き。S5 では DB スキーマを変えない。
- **決めた元**: オーナーの添え書き 1
- **決めた元**: これまでの問いと答え 2-2・オーナーの添え書き 2

### 読み取りの口を CLI のコマンドにし、サーバーは子プロセスで呼ぶ（外部連携）

- **採用案**: `flywheel flow list --json`・`flywheel flow show <名前> --json` を `internal/flow` に置き、JSON の型も `internal/flow` に置く。#1827 のサーバーは、core が `flow check` を呼ぶのと同じく同じ実行ファイルを子プロセスで呼ぶ。口は読むだけで、ストアを開かない。
- **理由**: `internal/server`・`internal/core` は `internal/flow` を import できない決まり（CLAUDE.md）。いまの定義の検査の呼び方と同じ形にすれば、import の向きを変えずに済む。
- **代替案**: (a) 定義の読み取りを `internal/core` へ写す — フローの文法の規則が 2 か所に分かれ、食い違う。(b) サーバーから `internal/flow` を import できるよう決まりを変える — import の向きの検査（`depcheck_test.go`）と設計の前提を崩す。
- **影響範囲**: `internal/flow`（新しい口）、`internal/cli`（コマンドの定義と手引き）。#1827 と #1254 はこの JSON の形に依存する。

### 複製の名前と派生元の記録

- **採用案**: 内部の名前は `<元>-copy`・`-copy-2`…、表示名は「<元の表示名> のコピー」・「… のコピー 2」…。派生元は `flow.json` の `derived_from`（元の名前・表示名・出どころ・置き場の形・#1254 のハッシュ・系統の名前・flywheel の版・時刻）と、`origin/` の控え。複製は一時のフォルダーに作ってから移す。
- **理由**: 内部の名前は規則（英小文字・数字・`-`）に収める必要があり、表示名だけが人の読む言葉になる。ハッシュを残せば「どの中身から」を後から照合でき、控えがあれば元が後で変わっても差分を見られる。
- **代替案**: (a) 内部の名前に連番だけを使う（`flow-1` など）— 元との関係が名前から読めない。(b) 派生元を実行の記録だけに残す — 実行する前の画面で派生元を出せない。
- **影響範囲**: `internal/flow`（複製の口・`flow.json` の検査）、手引き。

### サブエージェントの定義は、フォルダーへ写して控えるまでにし、実行はプラグインの定義を使う

- **採用案**: 複製の口は、`llm` のステップの `agent` が指すサブエージェントの定義を、元が実行に使うプラグインの定義から `agents/<名前>.md` へ写して控える。S5 では、`agents/` を実行・検査・ハッシュに使わず、実行はいままでどおりプラグインの定義（`agent: claude-harness:<名前>`）で起動する。サブエージェントの定義は、プラグインの定義も `agents/` の写しも、#1254 のハッシュの材料に入れない（#1826 の②で入れる）。写しを直しても振る舞いが変わらないことと、プラグインを上げてサブエージェントの中身が変わってもハッシュが変わらないことを、手引き（`internal/flow/README.md`）に明記する。フォルダーの定義を実行に使うのは #1826 の②（レビュー役の移し替え）。
- **理由**: flywheel には、ワークスペースに置いたエージェントの定義を claude へ渡す口が無い。実行に使うと、エンジンの起動の引数・検査・ハッシュの元が変わり、S5 が大きくなって #1826・#1827 の①を遅らせる。
- **代替案**: (a) フォルダーの `agents/<名前>.md` を実行に使う — 要求の文書の「フォルダーにサブエージェントの定義を置く」に沿うが、claude へ定義を渡す方法を実物で確かめる必要があり、触る範囲が広がる。(b) `agents/` を写さない — 要求の文書（#1828 の 1・6）の「サブエージェントの定義ごと写す」に反し、#1826 の②で写し直しが要る。
- **影響範囲**: `internal/flow`（複製の口・フォルダーの形の検査で `agents/` を写しに入れない）、`flow show` の `agent` の出力、手引き。
- **決めた元**: これまでの問いと答え 1-2・オーナーの添え書き 1
- **決めた元**: オーナーの添え書き 2

### 名前で切り替わる振る舞いを「フローの名前か系統の名前」で判断する

- **採用案**: 系統の名前（システムは自分の名前、複製は元の系統の名前）を実行の記録に残し、エンジンと契約の出力の、フローの名前で切り替わる振る舞いは、フローの名前か系統の名前で判断する（どちらかが当たれば制限・特別な扱いを掛ける）。`gh pr merge` の拒否を外す判断には使わない。
- **理由**: 「複製した直後は、元と同じ振る舞いをする」（オーナーの要求）を、システムの定義と文法を変えずに満たせる。マージの許しに使わず、フローの名前でも判断するので、`flow.json` を手で書き換えても安全の線は弱まらず、名前で切り替わる制限も外れない（2026-12-11 のオーナーの決定・案 A）。
- **代替案**: (a) 名前で切り替わる振る舞いを、定義の YAML の宣言（新しいキー）へ移す — システムの定義と文法が変わり、#1826 と範囲が重なる。(b) 何もしない — 複製した `ticket-codex` が標準のレビューの指摘のまとめ方を失い、元と違う振る舞いになる。
- **影響範囲**: `internal/flow/engine`（`standard_review.go`・`codex.go`）、`internal/flow/contract.go`、`internal/flow/runstate`。

### 統合ブランチへ入れる操作を、LLM のステップから機械のステップへ置き換える（セキュリティ）

- **採用案**: システムの ticket 系 6 つの `merge`（`llm`・`allow_pr_merge: true`）を、確かめるステップ `merge-review`（`llm`。`gh pr merge` の拒否を渡す。入れてよいかと確かめた先頭を返すだけ）と、入れるステップ `merge`（`pull-request` の `land`。新しい入力 `forbid_default_base` で既定ブランチ宛てを拒む）に分け、システムの定義から `allow_pr_merge` を無くす。いまの `merge` の確かめを実物から一覧に書き出し（「統合ブランチへ入れる確かめの一覧」）、置き換えた後も 1 つも落とさない。「システムのフローの中身を変えない」は、このステップに限って外す。
- **理由**: ワークスペースの定義では `allow_pr_merge` を誤りにするので、`merge` を `llm` のまま複製すると `gh pr merge` を拒まれ、「複製した直後は、元と同じ振る舞いをする」と食い違う。入れる操作を機械のステップにすれば、複製しても同じ振る舞いになり、LLM に `gh pr merge` を許す場所が無くなる。`land` は確かめと入れる操作が 1 つの段の中にあり、先頭の一致（`--match-head-commit`）で、確かめた中身だけを入れられる。
- **代替案**: (a) 食い違いを例外として受け入れる — 要求の文書の「複製した直後は、元と同じ振る舞いをする」に反する。(b) キーは書けないままにし、統合ブランチ宛ての実行の `merge` に限って flywheel が拒否を外す — 拒否はコマンドの形で当てる柵なので宛先を統合ブランチに限れず、ワークスペースの定義の LLM に `gh pr merge` を許す形が残る。
- **影響範囲**: システムの ticket 系 6 つの定義・新しい指示文 2 つ（`ticket-merge-review.md`・`codex-ticket-merge-review.md`）・新しい出力の型（`merge-review-result.json`）、`internal/flow/engine` の `land`（`forbid_default_base`）、`overridable` の `merge-route.integration`、`deny.go` の移行の扱い（S5 の前に始めた実行）、定義の検査の規則 7（下の決定）。#1826 の新しい標準は、置き換えた後の形をベースにする。
- **決めた元**: これまでの問いと答え 1-3・オーナーの添え書き 1

### 規則 7 に例外を足し、既定ブランチ宛てを拒む `land` に限って、直前の確かめのステップの出力から先頭を受けてよくする（セキュリティ）

- **採用案**: 規則 7（入れてよい中身は人の待ちの解決からしか入れる段へ届かない）に例外を足す。`with.forbid_default_base` がリテラルの `true` の `land` に限り、`with.approved_ref` を直前の `llm` のステップの出力（システムの ticket 系では `$steps.merge-review.reviewed_head`）から受けてよい。その段へ入るすべての遷移はその `llm` のステップから出なければならず、付け替え・省略・上書きの禁止はいまの規則 7 のまま効く。規則の改定・その検査のテスト・規則の文書の改定を S5 の範囲に入れ、「システムの 6 つの定義が `flywheel flow check` を通る」を受入基準にする。安全の線は「既定ブランチへ入れる経路は人の承認の後だけ。統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る」と書き分ける。
- **理由**: 置き換えた `merge` は `merge-review` の確かめた先頭を受けるので、いまの規則 7 のままでは、システムの 6 つの定義が自分の検査で落ちる。いまも統合ブランチ宛ての PR は人の承認なしに LLM が `/pr-merge` で入れているので、人の承認を新たに求めずに、先頭の一致の確かめを足す形で守りを強める。例外を既定ブランチ宛てを拒む段に限るので、既定ブランチへ入れる経路の守り（人の承認）は弱まらない。
- **代替案**: (a) 統合ブランチ宛ても人の待ちを経て `land` する（いまの規則 7 のまま）— 統合ブランチへ入れるたびに人の承認が要り、いまの振る舞い（人の承認なしに入る）と変わる。(b) 規則 7 を緩め、どの `land` も LLM の出力から先頭を受けてよくする — 既定ブランチへ入れる経路も人の承認を経ずに通れるようになる。
- **影響範囲**: `internal/flow/workflow` の規則 7 の検査（`landrules.go`）と付け替えの検査（`routes.go`）、そのテスト（`landrules_test.go`・`routes_test.go`）、`internal/flow/engine` の `land`（`forbid_default_base` の実行の時の確かめ）、規則の文書（`internal/flow/README.md` の「写した後に振る舞いを変えた点」。claude-harness のリポジトリは触らない）、flywheel のコードのコメントのうち例外の説明として claude-harness の §6.2 を引く箇所（flywheel の文書を指すように直す）、手引きの安全の線の節。
- **決めた元**: これまでの問いと答え 2-1・オーナーの添え書き 2

### ワークスペースの定義の `allow_pr_merge` を誤りにする（セキュリティ）

- **採用案**: ワークスペースの定義（ファイルの形・フォルダーの形）の `llm` のステップに `allow_pr_merge` を書くことを、値に関わらず定義の検査の誤りにする。システムの定義もこのキーを書かない（上の決定）ので、`flow export` と `flow copy` が作る定義にもこのキーは出ない。定義の文法はこのキーを受けたまま残し、S5 の前に始めた実行の写しだけがこのキーで `gh pr merge` の拒否を外す。flywheel が守るのは「既定ブランチへ入れる経路は人の承認の後だけ。統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る」こと（上の規則 7 の例外の決定）で、柵の外の抜け道は GitHub のブランチ保護に任せると仕様に明記する。
- **理由**: オーナーの決定（2026-12-10）。いまは `allow_pr_merge: true` をワークスペースの定義のどの `llm` のステップにも書け、`gh pr merge` の拒否が外れた LLM は既定ブランチ宛ての PR も入れられる。`gh pr merge` の拒否はコマンドの形で当てる柵なので、宛先で絞れない。
- **代替案**: (a) `true` だけを誤りにし `false` は許す — 意味の無いキーが残り、書き換え 1 つで許しに変わる。(b) 宛先が統合ブランチの実行だけ許す — 柵が宛先を見られないので守れない。
- **影響範囲**: `internal/flow/workflow` か `internal/flow` の定義の検査（ワークスペースの定義を読む口: 委譲の前・`flow check`・`flow list`・`flow show`・`flow copy`。走っている実行の写しの読み込みには掛けない）、設計書の安全の線の記述（`docs/architecture.md` の委譲の子の拒否の節）、手引き。既存のワークスペースの定義のうち `allow_pr_merge` を書いたものは、直すまで委譲が止まる（オーナーの決定による、「直さなくても動く」の例外）。

### 新しい標準のフローを `ticket-v2` とし、その E2E・品質ゲート・CI 待ちの中身を直接差し替える（S6）

- **採用案**: S6 が中身を差し替える新しい標準のフローは、①（課題 C-82）でシステムに入った `ticket-v2`（`internal/flow/assets/files/workflows/ticket-v2.yaml`。指示文は `prompts/ticket-v2-*.md`）。名前を変えずにその定義と指示文を直し、差し替えるステップの id は E2E が `e2e`、品質ゲートが `quality`、CI 待ちが `ci`。最小のフローがそろえるレビュー待ちから後のステップの id は、`ticket-v2` の定義から写した（「S6: 前提と言葉」）。
- **理由**: ①は main に入り済みで、フローの名前とステップの id をいま仕様へ写してよい（オーナーの添え書き 2026-12-13）。（決定の時点では）`ticket-v2` は定義の説明が「（開発中）」で、新しい標準として使い続ける形がまだ固まっていないので、別の名前で足すより、同じ名前のまま中身を差し替えるほうが、新しい標準が 2 本並ばない。S6 の前に始めた実行は、始めたときの写しで最後まで動く（S1 の決まり）。
- **代替案**: (a) 新しい名前（`ticket-v3` など）で足す — 新しい標準が 2 本並び、どちらを選ぶかの判断が要る。(b) 名前と id を書かずに、S6 に着手する前に写す（これまでの問いと答え 1-3 の当初の答え）— ①が main に入った後なので、待つ理由が無くなった。
- **影響範囲**: `ticket-v2.yaml`（`quality`・`ci` の `run`）、`prompts/ticket-v2-e2e.md`、`ticket-minimal` の定義（レビュー待ちから後を `ticket-v2` とそろえる）、試験。
- **決めた元**: これまでの問いと答え 1-3・オーナーの添え書き 1

### 利用者のスクリプトの置き場と名前の重なり（S6）

- **採用案**: 利用者のスクリプトは、ファイルの形の定義は共有の `.flywheel/flows/scripts/`、フォルダーの形の定義はそのフォルダーの `scripts/` だけに置き、ワークスペースの定義の `kind: command` のステップからだけ呼べる。定義が指すスクリプト（と、そこから `$(dirname "$0")/<相対パス>.sh` で辿れるもの）を、検査と実行のための写しの `scripts/` へ写す。写すスクリプトの相対パスがシステムのスクリプトと重なれば、その定義は検査を通らない。`run` の名前がプラグインのスクリプトと重なれば、いまの `ScriptPath` の規則で検査を通らない。
- **理由**: 指示文の置き場（ファイルの形は共有の `prompts/`、フォルダーの形は自分の `prompts/` だけ）と同じ形で、利用者が覚えることが少なく、S5 の「複製と元が同じファイルを指さない」をスクリプトでも保てる。写しの `scripts/` に入れるので、いまの `ScriptPath` と #1254 のハッシュ（`definitionFiles`）がそのまま効く。重なりを誤りにするのは、どのスクリプトが走るかを定義から一意に読めるようにするため。
- **代替案**: (a) 利用者のスクリプトが同じ名前のシステムのスクリプトを置き換える — 読み手にはシステムのスクリプトが走るように見えるうえ、flywheel を上げてシステムのスクリプトが変わっても気付けない。(b) スクリプトの場所を定義に絶対パスで書く — ワークスペースの外を読むことになり、写しとハッシュで実行を固定できない。(c) フォルダーの形でも共有の `.flywheel/flows/scripts/` を見る — 複製と元が同じスクリプトのファイルを指し、片方を直すともう片方も変わる。
- **影響範囲**: `internal/flow/definition.go`（置けないディレクトリ・写し・`sha256`）、`internal/flow/workflow`（`ScriptPath`・検査）、`internal/flow/copy.go`（複製で `scripts/` を写す）、`flow check` の出力、手引き。

### 利用者のスクリプトの実行には柵を掛けない（機械が担保する部品を差し替えられないこと。S6・セキュリティ）

- **採用案**: 利用者のスクリプトは `kind: command` のステップの中身にだけなり、`pull-request` の種類（`land` など）と `gate` の種類のステップの中身にはなれない。種類と `action` の振る舞いはフローを進める仕組みが持ち、定義からもスクリプトからも変えられない。外側の流れの承認（既定ブランチへ入れる前の承認）は core が持つ（いまと同じ）。利用者のスクリプトの実行には、`llm` のステップと同じ柵（`gh pr merge` の拒否・既定ブランチへの push の拒否）を掛けない。ワークスペースに置くこと（ワークスペースの Git に履歴が残る）を、オーナーがそのスクリプトを有効にしたことと見なして信頼し、手引きに「スクリプトの中でマージ・既定ブランチへの push をしない」と書く。
- **理由**: 利用者が置く分は止めなくてよい（オーナー 2026-12-13）。スクリプトは `kind: command` のステップでだけ走り、マージは別の種類のステップが受け持つ。後から気づければ足りる: 定義とスクリプトのハッシュが委譲の記録とタスクの詳細に残り、実行のログが残り、ワークスペースの Git に履歴が残る。「有効な定義は人が決める」（決定 2026-11-28）と同じ線で、仕組みが小さい。柵はコマンドの形で当てるので、絶対パスの `gh` や `gh api` で抜けられ、掛けても悪意への守りにはならない。柵の外の抜け道は、S5 の安全の線のとおり GitHub のブランチ保護に任せる。
- **代替案**: (a) 柵を掛ける（利用者のスクリプトのステップだけ、`PATH` の先頭に `gh`・`git` の包みを置き、マージと既定ブランチへの push を断る）— うっかり書いたマージ・push を機械で止められるが、包みと試験の分だけ S6 が大きくなり、すり抜けは残る。(b) スクリプトの中身を検査の時に読み、`gh pr merge` などの語を拒む — 書き方を変えれば通り、誤った安心を与える。
- **影響範囲**: 手引き（`internal/flow/README.md`）だけ。`internal/flow/engine` の command のステップの起動の環境は変えない。
- **決めた元**: これまでの問いと答え 1-2・オーナーの添え書き 1

### 外せない線（PR・レビュー待ち・マージ）は定義の検査で断らず、システムの定義が持つことで守る（S6・セキュリティ）

- **採用案**: PR を作るステップ（`publish`）・レビュー待ち（`contract_kind: review` の関門）・入れるステップ（`land`・`merge`・`human-merge`）を外したワークスペースの定義を、定義の検査（`flow check`・`flow start`・委譲の前の確かめ）で断らない。外せない線は、システムの `ticket-v2`・`ticket-minimal` と、それを複製した直後のフローが持つことで守る。手引き（`internal/flow/README.md`）には、禁止の文ではなく事実として「外すと、いまの core では完了の検証と入れる操作の受け渡しが働かない」と書き、受入基準にその記述の行を置く。既定ブランチへ入れるのは、どの定義でも、いまと同じく完了と反映の承認の後だけ（core が持つ）。
- **理由**: 製品の考え方に関わる点で、機械でルールを厳しくしすぎると AI 開発の速さに取り残される。GitHub フローも開発の足かせになりつつあり、GitHub がいつまで事実上の標準でいられるかも分からないので、将来の直接 push などの形に向けて口を閉じない（オーナー 2026-12-13）。既定ブランチへ入れる前の人の承認は core が持ち、定義を変えても外れないので、本番へ届く道は増えない。
- **代替案**: (a) 定義の検査で断る（委譲に使う定義が PR を作る段・レビュー待ち・入れる段を持つことを規則にする）— 外せない線を機械で守れるが、委譲に使う定義を見分ける規則と検査と試験の分だけ S6 が大きくなり、直接 push などの形を将来足すときに規則を外す必要がある。(b) 手引きに「外さない」と禁止の文で書く — オーナーの「禁止の文にしない」に反する。
- **影響範囲**: システムの定義（`ticket-v2.yaml`・`ticket-minimal.yaml`）、手引き（`internal/flow/README.md`）。定義の検査（`internal/flow/workflow`）は変えない。
- **決めた元**: これまでの問いと答え 2-2・オーナーの添え書き 2

### プラグインのスクリプトの写し（外部連携: claude-harness。S6）

- **採用案**: 品質ゲートの実行器（`quality-check-runner.sh`）と実行系の許可の一覧、CI 待ち（`ci-wait.sh`）と CI の運用の宣言の読み手（`ci-trigger.sh`）を、claude-harness の特定のコミットから flywheel の資材の `scripts/lib/` の下へ写し、新しいスクリプト `repo-quality-gate`・`pr-ci-wait` から `$(dirname "$0")/lib/<相対パス>.sh` の書き方で呼ぶ。許可の一覧は `.sh` のファイルで持つ。claude-harness は変えない。過去の標準が使う `quality-gate.sh`・`ci-wait-pr.sh` は残す。
- **理由**: #1826 の「flywheel に寄せる。claude-harness は直さない（保守だけ）」。写すと、プラグインが無くても・版が違っても、機械のステップが同じ規則で動く。許可の一覧を写すので、シェルを介さず許された実行系だけを走らせる守り（いまの品質ゲートの守り）を保てる。`$(dirname "$0")` の書き方と `.sh` の形にすると、写しと許可の一覧が #1254 のハッシュ（`content_sha256`）に入り、写しを直したことを実績の評価で見分けられる。
- **代替案**: (a) 品質ゲートの実行を flywheel で書き直す（Go か新しい bash）— 宣言の読み方を変えないことの確かめが大きくなる。(b) いまの `quality-gate.sh`・`ci-wait-pr.sh` を直してプラグインを読まなくする — 過去の標準（`ticket` 系）の振る舞いが変わり、「過去の標準も使い続けられる」（#1826）に反する。(c) 許可の一覧を `.txt` のまま写す — #1254 のハッシュに入らず、一覧を変えても `ticket-v2` のハッシュが変わらない。
- **影響範囲**: `internal/flow/assets/files/workflows/scripts/`（新しいスクリプトと `lib/` の写し）、`assets/SHA256SUMS`、`internal/flow/README.md`、`internal/flow` の `run` の受け渡し（home の宣言の控え・ワークスペースの品質検査のリストを `repo-quality-gate` にも渡す）。過去の標準の定義とスクリプトは変えない。

### 最小のフロー `ticket-minimal` の CI 待ちの行き先と上限（S6）

- **採用案**: `ticket-minimal` の CI 待ちは、いまの標準（`ticket`）と同じ行き先にする。`red_no_log`（失敗したが失敗ログが無い）は直すステップへ送らず、人を待つ関門 `ci-pending` で止める。`timeout`（時間内に終わらない）は 1 回待ち直し、尽きたら同じ関門 `ci-pending` で止める。直しに戻る回数の上限 `limits.rework` は 3。品質ゲートの `undeclared` は失敗で終わる。
- **理由**: 失敗ログの無い red は、直すステップへ渡す入力が無い（`ticket.yaml` の `red_no_log: { gate: ci-pending }`）。待ちきれない CI は失敗にせず区切る（`timeout: { retry: 1, exhausted: { gate: ci-pending } }`）。`ticket`（`limits.rework: 3`）と新しい並びの `ticket-v2`（`rework: 3`・同じ行き先）とそろえると、フローを替えても止まり方が変わらない。
- **代替案**: (a) `red_no_log`・`timeout` を失敗で終える — 最小のフローだけ、CI の一時的な不調で実行が終わる。(b) `red_no_log` も直すステップへ送る — 何を直すかの入力が無く、直しの回数を無駄に使う。
- **影響範囲**: `ticket-minimal.yaml` の `ci` の遷移と `limits`、`ci-pending` の関門、試験。
- **決めた元**: これまでの問いと答え 1-1

### 派生元より新しい標準が出た知らせは、`flow.json` の派生元と比べて表示するだけにする（DB スキーマを変えない。S6）

- **採用案**: S5 の `flow.json` の `derived_from`（`source`・`name`・`content_sha256`）を、派生元のシステムのフローのいまの #1254 のハッシュと比べ、違えば「派生元より新しい標準が出た」を `flow check` のテキストと `flow list`・`flow show` の `upstream_newer` に出す。新しい印・実行の記録の欄・委譲の記録の列（DB のマイグレーション）・タスクの詳細の表示を足さない。置いた定義のファイルは書き換えない。
- **理由**: 知らせは「派生元より新しい標準が出た」だけにする（#1826 の計画のレビューを受けたオーナーの決定 2026-12-10）。派生元と、そのときの中身のハッシュは S5 の複製の口が既に残しているので、比べるだけで足りる。画面（#1827）は `flow list`・`flow show` を読むので、同じ欄で出せる。
- **代替案**: (a) `flow export` が書く定義の YAML に派生元の印を足し、実行の記録・委譲の記録（DB の新しい列）・タスクの詳細にも出す — 決定の「だけにする」より広く、S5 の `flow.json` と印が 2 か所になる。(b) 複製したフローを自動で上げる・差分を取り込む — オーナーの決定（複製したフローは変えない）に反する。
- **影響範囲**: `internal/flow`（`flow check`・`flow list`・`flow show` の出力）、`internal/cli` の手引き、`internal/flow/README.md`。DB スキーマは変えない。

### 機密データ・セキュリティのそのほか（S6）

- **採用案**: 利用者のスクリプトに渡す環境は、システムのスクリプトと同じ（新しい秘密を渡さない）。ワークスペースの品質検査のリスト（`HARNESS_WORKSPACE_QUALITY_GATE`）は、いまと同じく `quality-gate`・`promotion-gate` と、新しい `repo-quality-gate` のステップにだけ渡し、利用者のスクリプトには渡さない。利用者のスクリプトの起動に `eval`・`sh -c` を使わない。
- **理由**: 利用者のスクリプトを足しても、flywheel が子へ渡す情報の範囲を広げないため。
- **代替案**: 利用者のスクリプトにも品質検査のリストを渡す — 使い道が決まっておらず、渡す範囲だけが広がる。
- **影響範囲**: `internal/flow/engine`（command のステップの起動の環境）。

## やらないこと

- 外側のフロー（課題の進め方）の上書き（S3。2026-12-08 に取り下げ。承認を待たずに既定ブランチへ入れる形は #1681 で検討）
- 完了の検証のステップ化（S4）
- 部品の Go への書き直し
- 学習のサイクルでのフローの最適化
- 出力の型をワークスペースに置くこと（つなぎのスクリプトは S6 で置けるようにした。出力の型は #1826 の決定に無く、利用者のスクリプトは `exit` の表かシステムの型で結果を返せるので、変えない）
- システムとの差分だけを書く上書き
- claude-harness のリポジトリの変更（コード・プラグイン・文書のどれも。`merge-review` の指示文は、いまの `/pr-merge` の手順を Phase 4 の手前まで使う。claude-harness の runtime の規則 7 には例外を入れない。例外は flywheel の `internal/flow/README.md` に書く。「S5: 規則 7 の例外」の「規則の文書」。S6 も、写すだけで claude-harness は直さない）
- 画面そのもの（#1827）と、画面からの編集・書き込みの口（#1827 の②）— S5 は画面が読む口までを作る
- 新しい標準フロー（#1826）— S5 は複製と記録のベースまでで、システムのフローの中身を変えない。例外は、システムの ticket 系の統合ブランチへ入れるステップの置き換え（オーナーの決定 2026-12-10）
- 全ワークスペースへ上げる口（#1418）— 複製はワークスペース 1 つの中で行う
- 汎用の版の仕組み（版の欄・版ごとの切り替え）— オーナーの決定で作らない。`ticket`・`ticket-light` をそのまま過去のバージョンとして扱う
- 既存のファイルの形の定義をフォルダーの形へ移す口 — 直さなくても動くことを優先し、移したいときは `flow copy` で写す
- システムを置き換えるワークスペースの定義がある名前で、システムのほうを複製する指定 — 複製の元は委譲と同じ探し方で決める。システムを写したいときは置き換えの定義を一時外す
- 中身をすべて含むハッシュを作ること・実行の記録・委譲の記録・タスクの詳細へ残すこと — 実績の評価（#1254）の最初の区切りが行う（両方で作ると衝突する。オーナーの決定）
- サブエージェントの定義（プラグインの定義・フォルダーの `agents/` のどちらも）をハッシュの材料に入れること・入っているかを確かめること — S5 でも #1254 でも行わず、#1826 の②（レビュー役を flywheel へ移す区切り）で行う（オーナーの決定 2026-12-10）
- フォルダーの `agents/` のサブエージェントの定義を実行・検査に使うこと — #1826 の②（レビュー役の移し替え）で扱う（オーナーの決定）
- エージェントの中から呼ぶ孫のサブエージェント（レビュアーなど）を、フォルダーで差し替えること — 定義の YAML から辿れず、claude-harness のプラグインの中で決まる
- `flow show` へのモデル・effort・予算・時間の上限・`allow_pr_merge` の出力 — #1827 の①で要れば #1827 で足す
- 複製したフォルダーのワークスペースの Git へのコミット — いまの `flow export` と同じく、置くまでを行う
- 統合ブランチへ入れた後に、GitHub の作業ブランチを消すこと（いまの `/pr-merge` の `--delete-branch`）— 確かめではなく、いまの `land`（レビュー待ちからの入れ方）と同じく消さない。作業ツリーは、いまと同じく `cleanup` が片付ける
- S5 の前に始めた実行の写しの `merge`（`llm`）を、機械のステップへ切り替えること — 走っている実行は始めたときの定義で最後まで動く（S1 の決まり）
- 規則 7 の例外を、既定ブランチ宛てを拒まない `land` へ広げること — 既定ブランチへ入れる経路は人の承認の後だけ（オーナーの決定 2026-12-10）
- S6: 過去の標準（`ticket`・`ticket-light` とその派生 4 本）と `reflect` の定義・指示文・スクリプトの変更（理由: 過去のバージョンの標準も使い続けられる、#1826「バージョンの扱い」）
- S6: `ticket-v2` の並びの変更・実装役と TDD・レビュー役と指摘を疑う役・サブエージェントの定義の渡し方（`claude --agents`・`@名前`）（理由: #1826 の移す順の①②の区切り。サブエージェントの定義を渡す仕組みは②〔課題 C-83〕で作る）
- S6: レビュー対応とマージの指示文の移設（理由: #1826 の移す順の④。最小のフローもレビュー待ちから後は `ticket-v2` のものを使う）
- S6: 仕様の下書きの役とスキルの移設（理由: #1826 の移す順の⑤）
- S6: プラグインが無い環境で `flow start`・`flow check` を通すこと（プラグインの場所と版の確かめを外すこと）（理由: ④⑤の後もプラグインのエージェントとスキルを使うステップが残るため。全部を移した後の区切りで行う）
- S6: `reflect` の昇格前の品質検査（`promotion-gate.sh`）をプラグインに頼らない形へ移すこと（理由: #1826 の③は新しい標準のフローの E2E・品質ゲート・CI 待ちが対象。`reflect` は外側の流れの側で、S6 では変えない）
- S6: E2E の解説（`/explain-e2e` にあたるもの）と、E2E の試験が不具合を見つけられるかを確かめる不具合の注入（理由: E2E は実物を動かす確かめに絞る、#1826。要るなら利用者が E2E のステップの指示文を差し替えて足す）
- S6: 最小のフローへの分析・設計・E2E・レビューのステップと Linux の CI のステップ（`linux-ci`）（理由: 最小のフローは、委譲を丸ごと 1 つのプロンプトに任せ、品質ゲート・PR・CI 待ち・レビュー待ち・マージだけを機械に残す形。要るなら複製して足す）
- S6: 最小のフローの Codex の版（理由: #1826 の決定に無い。Codex を主にしたワークスペースでの読み替えの対象は、いまの `ticket` 系のまま）
- S6: リポジトリの宣言（`.claude-harness/` の下）の形・読む順の変更（理由: 試験の段はリポジトリの宣言で持つ、#1826。いまの宣言を持つリポジトリがそのまま動くこと）
- S6: 利用者のスクリプトの実行に柵（`gh pr merge` の拒否・既定ブランチへの push の拒否）を掛けること（理由: オーナーの決定 2026-12-13。置く人を信頼し、後から気づける記録と GitHub のブランチ保護に任せる）
- S6: PR・レビュー待ち・マージのステップを外したワークスペースの定義を、定義の検査で断ること（理由: オーナーの決定 2026-12-13。ルールを機械で厳しくしすぎず、将来の直接 push などの形に向けて口を閉じない。外せない線はシステムの `ticket-v2`・`ticket-minimal` が持つことで守る）
- S6: 派生元より新しい標準が出たときの差分の表示・取り込みの手助け・複製したフローの自動の更新と、委譲の記録・タスクの詳細・「あなたを待っているもの」への知らせ（理由: 知らせは「派生元より新しい標準が出た」だけにする、#1826 の計画のレビューを受けたオーナーの決定。定義の誤りの親切な知らせと雛形の充実も範囲外、#1826）
- S6: 複製を複製したフロー（`derived_from.source` が `workspace`）への知らせ（理由: 派生元が標準〔システムのフロー〕でないため。元の標準まで辿る仕組みは作らない）
- S6: GitHub フロー・git フロー・直接 push のマージの雛形（理由: 雛形は安定の後の区切り、#1826「マージ」）

## 自作のフローを計画で使う（計画で使うフローの選択。[plan-flow-selection.md](plan-flow-selection.md)）

自作の実装用のフロー（`flow copy` で複製して直したものなど）を、計画を作る判断点（J2）が選べるようにする手順は、宣言を手で直さずに `flywheel settings set --flow` で行う。

1. `flywheel flow check <名前>` で、定義が検査を通ることを確かめる（通らないフローは新しく選べない）。
2. `flywheel settings set --flow impl --flow <名前>` のように、使うフローの全体を渡す（差分の足し引きではない。標準の実装は `impl`、重い実装は `impl-heavy`）。本人確認は端末の確認か `--relayed`。確認の要約に、いまの選択・新しい選択・選べるフロー・知らせが出る。
3. 宣言にそのフローを指す操作が無ければ、`form: flow` の委譲先のすべてに操作が末尾へ足される（操作の ID はフローの内部の名前。重なれば `-2`・`-3`…）。あれば `"plan": false` の印が外れるだけで、操作は増えない。
4. 1 つだけ選ぶと固定になり、その後に計画する作業はすべてそのフローになる。外したフローの操作は消えず `"plan": false` が付くので、承認済みの計画・未着手のタスクはその操作で始まり、個別の付け替え（`flywheel task set-flow`）もできる。効くのは次に作る計画から。

`flywheel connectors add-flow-operation` は、選択を変えずに操作だけを足す低水準の口として残る。同じフローの操作が `plan: false` で外れているために足せないときは、`settings set --flow` を案内する。
