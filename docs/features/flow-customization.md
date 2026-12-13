# フローのカスタマイズ（S1: 内側のフローの上書きの口 / S5: フローのベース）

## 概要

タスクを実装するフロー（実装・レビュー・品質の検査・CI・マージ）を、ワークスペースに置いた定義で変えられるようにする。あわせて、いまは実装のステップの中で行っているセルフレビューを、フローのステップとして外に出し、レビューへ戻る回数の上限とレビュアーの構成を定義で決められるようにする。

決定の正本は GitHub Issue masanami/flywheel#981 の本文の「フローのカスタマイズ」の 1〜7。

S5（フローのベース。masanami/flywheel#1828）では、フローの組み替え（#1826）・「フロー」の画面（#1827）・実績の評価（#1254）が共通で前提にするベースを先に作る。1 つのフローを 1 つのフォルダーにまとめる置き場・内部の名前とは別の表示名・派生元の記録・定義を読み取る口・複製の口を足し、ワークスペースの定義で PR のマージを許す設定（`allow_pr_merge`）を誤りにする。システムの `ticket` 系の、LLM が統合ブランチ宛ての PR を入れるステップは、flywheel の機械のステップに置き換え、システムの定義からも `allow_pr_merge` を無くす。そのために、定義の検査の規則 7（入れてよい中身は人の承認からしか届かない）に、既定ブランチ宛てを拒む機械のステップに限った例外を足す。中身をすべて含むハッシュは実績の評価（#1254）の最初の区切りが作り、S5 は、フォルダーの形にした後も、複製したフローの指示文を直すとそのハッシュが変わることを確かめる。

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

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 内側のフローの上書きの口（ワークスペースの定義・写す口・確かめる口・壊れた定義の扱い・どの定義で動いたかの記録・外せない線）と、レビューのステップ化 | — | 「機能要件」の節の S1 の基準が通る |
| S2 | 自分たちの開発（flywheel のリポジトリ）を flywheel のフローで進める形に切り替える（Tom の宣言の切り替え。この仕様の外の作業として行う） | — | この仕様の外 |
| S3 | ~~外側のフロー（課題の進め方。オーナーの承認のタイミングなど）の上書き~~ 取り下げ（2026-12-08 オーナー。開発特化の決定で前提が無くなった。#266） | — | 取り下げ |
| S4 | 完了の検証をフローのステップにし、上書きできる形で入れる | 未見積もり | 未定 |
| S5 | フローのベース（#1828）: フローごとのフォルダーの置き場（ファイルの形との併存）・表示名・派生元の記録・系統の名前・読み取りの口（`flow list`・`flow show`）・複製の口（`flow copy`。サブエージェントの定義は控えまで）・ワークスペースの定義の `allow_pr_merge` を誤りにする安全の線・システムの `ticket` 系の統合ブランチへ入れるステップの機械のステップへの置き換え・それを通す規則 7 の例外（検査・テスト・規則の文書 `internal/flow/README.md`。claude-harness のリポジトリは触らない）・#1254 のハッシュがフォルダーの形と複製で正しく変わることの確かめ・手引き（`internal/flow/README.md`）。#1826 の①と #1827 の①の前に出す | 38 前後（`internal/flow` の定義の読み分け・検査・新しい口・エンジンの名前の切り替え、`internal/flow/workflow` の規則 7（`landrules.go`・`routes.go` とそのテスト）、`internal/flow/engine` の `land` の確かめ、システムの ticket 系の定義 6 つと指示文・出力の型、`internal/flow/runstate`、`internal/cli` の `flow` のコマンドと手引き、`internal/flow/README.md`・設計書） | 「受入基準」の節の全件が通り、既存のワークスペースの定義（ファイルの形）が、`allow_pr_merge` を書いていなければ、直さずに同じ検査の結果で通る。実績の評価（#1254）の最初の区切り（ハッシュ）が main に入っている（入っていなければ #1254 を先に入れる） |

実装対象: S5

## 機能要件

> この節の `- [ ]` の行は S1 の基準（S1 で書いたまま残す）。S5 の基準は「受入基準」の節に書く。S5 で意味が変わる行には、その旨を添える。

### 定義を置く

- [ ] ワークスペースの `.flywheel/flows/<名前>.yaml` に、フローの定義を丸ごと置ける
- [ ] 組み込みと同じ名前の定義を置くと、その名前のフローで始まる委譲は、すべて置いた定義で動く
- [ ] 組み込みに無い名前の定義は、委譲先の宣言の操作に並べたときだけ、計画を作る判断点（J2）が選べる
- [ ] 置いた定義は、組み込みと同じ検査を通ったときだけ使う
- [ ] 置いた定義の指示文は、ワークスペースの `.flywheel/flows/` の下に置ける。置いていない指示文は組み込みのものを使う（S5: これはファイルの形の定義の規則。フォルダーの形の定義は、フォルダーの中の指示文だけを使う。下の「フローの土台（S5）」）
- [ ] 出力の型とつなぎのスクリプトは、ワークスペースに置けない。定義からは組み込みのものを名前で指すだけ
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
- [ ] 委譲の記録に、ワークスペースの定義か組み込みかと、定義の中身のハッシュを残す（S5 では変えない。中身をすべて含むハッシュを実行の記録に残すのは、実績の評価〔#1254〕の最初の区切り）
- [ ] タスクの詳細の「委譲先の実行」の区画に、「ワークスペースの定義」か「組み込み」かと、ハッシュの先頭を出す（S5 では変えない）

### 外せない線

- [ ] 定義が書く予算の上限が、委譲先の宣言や課題の予算の上限より大きくても、宣言と課題の上限で止まる
- [ ] レビュー・品質の検査・CI を待つステップは、定義から外せる（外した定義も検査を通る）

既定ブランチへ入れるのは、S1 では、いまと同じく完了と反映の承認の後だけ（承認を待つのは外側の流れで、S1 では変えない）。承認を待たずに入れる形は、外側のフローの上書き（S3）で、開発者の判断で選べるようにする、としていた（決定 2026-11-28 オーナー）。S3 は 2026-12-08 に取り下げたので、この形は #1681（既定ブランチへの入れ方を設定で選ぶか）で検討する。

**有効な定義は人が決める（方針・決定 2026-11-28 オーナー）**: 将来、学習のサイクルで AI がフローを直すときも、AI は定義の案を作るまでとし、どの定義を有効にするかは人が決める。S1 では、ワークスペースに定義を置くこと（ワークスペースの Git に履歴が残る）が有効にすることにあたる。

**安全の線（S5。決定 2026-12-10 オーナー。#1828 と「追記 2」）**: **既定ブランチへ入れる経路は、人の承認の後だけ。統合ブランチへは、flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る。** flywheel が守るのは次の 4 つ。

- 既定ブランチへ入れる経路（`land` の段と反映）は、いまと同じく完了と反映の承認の後にしか通らない（core が持つ。定義からは外せない）。人の承認を経ずに先頭を受けられる `land`（規則 7 の例外）は、`forbid_default_base` が真で、既定ブランチ宛ての PR を入れない段だけ。
- 統合ブランチへ入れる経路は、確かめのステップ（`merge-review`。`llm`）が「入れてよい」と返し、機械のステップ（`merge`。`land`）が、PR の先頭がその確かめた先頭（`reviewed_head`）と一致し、宛先が既定ブランチでないことなどを確かめた後にしか通らない（下の「S5: 統合ブランチへ入れるステップ」「S5: 規則 7 の例外」）。
- ワークスペースの定義（ファイルの形・フォルダーの形のどちらも）では、`llm` のステップに `allow_pr_merge` を書くことを、値に関わらず定義の検査の誤りにする。
- システムの定義からも `allow_pr_merge` を無くし、統合ブランチへ PR を入れる操作は、flywheel の機械のステップ（`pull-request` の種類の `land`。確かめと入れる操作が 1 つの段の中にある）だけが行う。どのフローの `llm` のステップにも `gh pr merge` の拒否が渡る（S5 の前に始めた実行の移行の扱いを除く。下の「S5: 統合ブランチへ入れるステップ」）。

スクリプトやエージェントが、flywheel の柵（コマンドの形で当てる拒否。`gh api`・別の形の `git push` などは抜けられる）の外で勝手に入れる抜け道は、flywheel では塞がず、GitHub のブランチ保護に任せる。当面の利用者はオーナーだけなので、この線で足りるとする。

### 昇格前の品質検査（#1434）

- システムの `reflect` は、統合ブランチを反映先へ上げる前に、その先頭のフル検査を機械のステップで行う。失敗したら上げず、検査結果をフローの記録に残す。
- 既存の `.claude-harness/promotion-gate.json` のコマンドを使う。宣言が無いリポジトリでは従来の品質検査を行う。反映先の取り込みで先頭が変わったら、検査をやり直す。検査済みの先頭と承認した先頭が異なる場合は上げない。
- ワークスペースの `reflect` 定義でこの検査を外せる。外側の core は検査の有無を強制しない。統合ブランチを使わない課題は、従来どおりタスク PR でフル検査を行う。
- 完了と反映の承認、反映先と承認したコミットの検査は従来どおり。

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
- **ゲートの欄 `run_record_basis`**: 真偽（既定は偽）。真のゲートの待ちは、契約の `requested_action` に `run_record_basis: true` を出す（偽・ゲートでない待ちでは欄を出さない）。答える側が、その待ちを出した実行の記録を根拠に示してよい印で、組み込みの 6 定義では `review-continue` だけが真。`decider: human` のゲートと `type: observe` のゲートに真を書いた定義は、定義の検査で断る（人あてのゲートの待ちは AI へ回らないので、印が意味を持たない）。
- **人あてのゲートは AI が答えない**: `review-human`・`human-merge`・`design-deviation` などの `decider: human` のゲートは、`decider`・入力を変えない。統合ブランチへマージできなかった待ち（`merge-review` の `blocked`、`merge` の `mismatch`・`blocked`）と `respond` の `needs_human` は、今までどおり `review-human` へ進む。AI が先に受ける待ちは、定義で `decider: any`（か `parent`）のゲートとして分ける。`review-continue` から進める先は `respond`（その後は品質ゲート → PR の更新 → CI → レビュー待ち）だけで、既定ブランチ・統合ブランチへ入れる操作に届かない。
- **変えないもの**: 時間切れの待ち（`respond-stalled` など。`decider: any`・`limits.step_continue`）の振る舞い、`review`・`review-human`・`respond-stalled` から `respond` へ進む既存の経路の `note_source`。

- [ ] 6 定義の `respond` の出力の型で、`outcome` の許す値は `pushed`・`no_change`・`needs_human`・`continue_only` である
- [ ] 6 定義に `review-continue`（`kind: gate`・`type: input`・`decider: any`・`inputs: [respond, abort]`）があり、入力に `land`・`ready` を持たない
- [ ] `respond` が `continue_only` を返すと `review-continue` で止まり、待ちの detail に `human_question` が載る。`needs_human`・`merge-review` の `blocked`・`merge` の `mismatch`・`blocked` は今までどおり `review-human` で止まる
- [ ] `review-continue` の待ちは、契約の `requested_action` で `kind: answer`・`resolvable_by` なし・`run_record_basis: true` で出る。`review-human`・`ci-pending` の待ちは `run_record_basis` を出さない
- [ ] `review-continue` で `respond` を渡すと、`respond` は `note` に直前の `human_question`、`note_source` に `continue` を受けて走る。レビュー待ちから `respond` へ進む既存の経路の `note_source` は `review` のまま
- [ ] `review-continue` から `respond` へ戻るのが unit で 3 回目になるときは、`respond` へ戻らず `review-human` で止まる。`abort` は `aborted_by_caller` で終わる
- [ ] 6 定義で `run_record_basis: true` を持つゲートは `review-continue` だけ。`decider: human` のゲートと `type: observe` のゲートに真を書いた定義は、定義の検査で断られる

### フローのベース（S5）

基準は「受入基準」の節。ここでは利用者から見える振る舞いをまとめる。

- **フローごとの置き場**: `.flywheel/flows/<内部の名前>/` に、1 つのフローの定義（`flow.yaml`）・指示文（`prompts/`）・このフローのサブエージェントの定義の控え（`agents/<名前>.md`）・表示名と派生元（`flow.json`）・派生元の控え（`origin/`）をまとめて置ける（以下「フォルダーの形」）。いまの `.flywheel/flows/<名前>.yaml` と共有の `.flywheel/flows/prompts/`（以下「ファイルの形」）は、直さずにいままでどおり読めて動く。フォルダーの形の定義は、フォルダーの中の指示文だけを使い、共有の置き場やシステムの指示文へは落ちない（複製と元が同じ指示文のファイルを指さないため）。
- **サブエージェントの定義は控えまで**（S5 の時点。②で、指示文の `@名前` が指す定義は実行・検査・ハッシュに使うようになった。`docs/features/subagent-definitions.md`）: `agents/` の定義は、S5 では実行・検査・ハッシュに使わない。`llm` のステップの `agent` は、いままでどおりプラグインの定義（`agent: claude-harness:<名前>`）で起動する。`agents/` の写しを直しても振る舞いは変わらない（手引きに明記する）。フォルダーの定義を実行に使うのは #1826 の②（レビュー役の移し替え）。
- **内部の名前と表示名**: 内部の名前（いまの規則: 英小文字で始まり、英小文字・数字・`-` だけ）とは別に、表示名を持つ。フォルダーの形は `flow.json` の `display_name`、ファイルの形と `flow.json` の無いフォルダーの形は内部の名前、システムは flywheel が持つ表（`ticket`＝「標準」・`ticket-light`＝「簡略」・ほかは内部の名前）。
- **派生元の記録**: 複製したフローの `flow.json` に、どのフローのどの中身（#1254 のハッシュ）から、どの版の flywheel で、いつ複製したかを残す。複製した時点の元の定義と指示文とサブエージェントの定義の写しを `origin/` に残す（実行には使わない）。
- **中身をすべて含むハッシュ**: 実績の評価（#1254）の最初の区切りが作り、実行の記録に残す（定義・解決した指示文〔システムを使った分も〕・出力の型・スクリプトを含む）。S5 は作らない。S5 は、そのハッシュが、フォルダーの形の定義では `<フォルダー>/prompts/` の指示文から作られ、複製したフローの指示文を直すと変わることを確かめる。サブエージェントの定義（プラグインの定義もフォルダーの `agents/` も）は、S5 でも #1254 でもハッシュの材料に入れない。入れるのは #1826 の②（レビュー役を flywheel へ移す区切り）。それまでは、プラグインを上げてサブエージェントの中身が変わっても、#1254 のハッシュは変わらない（手引きに明記する）。
- **定義を読み取る口**: `flywheel flow list --json`（フローの一覧）と `flywheel flow show <名前> --json`（1 つのフローの中身: ステップ・種類・行き先・戻りと上限・条件・指示文の場所・検査の結果）。ストアを開かず、ファイルを変えない。画面のサーバー（#1827）は、core が `flow check` を呼ぶのと同じく、同じ実行ファイルを子プロセスで呼んで読む。
- **複製の口**: `flywheel flow copy <元の名前> [--name <内部の名前>] [--display-name <表示名>]`。システムかワークスペースのフローを、指示文とサブエージェントの定義（控え）ごと、別の名前のフォルダーの形でワークスペースへ複製する。
- **統合ブランチへ入れるステップ**: システムの `ticket` 系では、統合ブランチ宛ての PR を、LLM のステップではなく flywheel の機械のステップが入れる。LLM のステップは、いまのマージのステップが行っている確かめのうち、機械にできないもの（レビュー・指摘の意味の判断など）を行い、入れてよいかと確かめた PR の先頭を返すだけになる。機械のステップは、その先頭と PR の先頭が一致するときだけ入れる。複製したフローも同じ定義の写しなので、元と同じ振る舞いになる。
- **過去のバージョン**: 汎用の版の仕組みは作らない（オーナーの決定）。いまの `ticket`・`ticket-light` は、内部の名前を変えずにシステムとして残し、一覧にもいまの名前で出る。#1826 の新しい標準は別の内部の名前で足し、そのときに `ticket`・`ticket-light` が「過去のバージョン」にあたる。過去のバージョンであることを一覧に出すか・表示名を変えるかは #1826 と #1827 で決める（S5 では一覧の形に版の欄を足さない）。中身の違いは #1254 のハッシュで見分ける。

### 文書

- [ ] 設計書と用語集に、ワークスペースの定義・写す口・確かめる口・外せない線・レビューのステップを書く
- [ ] フローの書き方の手引き（置き場・置ける物・写して直す手順・確かめ方）を文書に足す（S5: フォルダーの形・表示名・複製の手順・読み取りの口・安全の線を足す）
- （S5）フローの書き方の手引きの書き先は `internal/flow/README.md`（2026-12-10 オーナーの決定）。フォルダーの形・表示名・複製の手順・読み取りの口・安全の線（flywheel が守る範囲と、GitHub のブランチ保護に任せる範囲）の節を足す。複製の手順の節に「写したサブエージェントの定義（`agents/`）は実行に使わず、書き換えても振る舞いは変わらない」と「サブエージェントの定義は #1254 のハッシュに入らず、プラグインを上げてサブエージェントの中身が変わってもハッシュは変わらない（#1826 の②で入れる）」と書く。安全の線の節は「既定ブランチへ入れる経路は人の承認の後だけ。統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る」と書き分ける。基準は「受入基準」の「手引き（S5）」。
- （S5）`internal/flow/README.md` の「写した後に振る舞いを変えた点」に、規則 7 の例外（下の「S5: 規則 7 の例外」）を足す（このファイルの決まりで、写した後は flywheel の側の写しが正本）。`internal/flow/workflow/landrules.go` の先頭のコメントの規則の要約も、例外に合わせて直す。claude-harness のリポジトリは触らない。例外の対象・許す形・許さない形・理由は `internal/flow/README.md` に書く。flywheel のコードのコメントが例外の説明として claude-harness の §6.2 を引く箇所は、flywheel の文書を指すように直す。
- （S5）設計書の安全の線の記述（`docs/architecture.md` の委譲の子の拒否の節。いまは「`gh pr merge` の拒否を外すのは、フローの定義でステップに `allow_pr_merge: true` を宣言した `llm` のステップだけ」と書いてある）を、システムからもこのキーが無くなったことに合わせて直す。

## 非機能要件

- 検査はシステムと同じ規則を使い、ワークスペースの定義だけを緩くも厳しくもしない（S5: 例外は、ワークスペースの定義の `allow_pr_merge` を誤りにすることと、フォルダーの形の指示文をシステムへ落とさないこと。どちらもオーナーの決定と置き場の目的から来る。システムの定義も `allow_pr_merge` を書かないので、書かれた定義が通るのは S5 の前に始めた実行の写しだけになる。規則 7 の例外は、システムとワークスペースの定義の両方に同じく効く）
- 定義を置かないワークスペースの振る舞いは、レビューのステップ化を除いて、いまと変わらない（S5: 例外は、システムの `ticket` 系の統合ブランチへ入れるステップの置き換え）
- （S5）ファイルの形の定義だけを置いたワークスペースは、`allow_pr_merge` を書いた定義を除き、S5 の前と同じ検査の結果・同じハッシュ（`sha256`）で動く
- （S5）`flow list`・`flow show` は読むだけで、ワークスペースと `.flywheel/flow/` の下にファイルを作らない・変えない。ストアを開かない
- （S5）動作環境は macOS と Linux。`flow copy` は、途中で失敗したときに作りかけのフォルダーを残さない

## 基本設計

- **定義の探し方**: 委譲を始めるとき、フローの名前でワークスペースの置き場を先に探し、無ければシステムを使う。見つけた定義はその場で検査し、通ったものだけを実行に渡す。実行は、渡された定義を始めた時点の写しとして持つので、途中で置き場のファイルが変わっても影響しない。S5 からは、ワークスペースの置き場で `.flywheel/flows/<名前>.yaml`（ファイルの形）と `.flywheel/flows/<名前>/flow.yaml`（フォルダーの形）の両方を探す。両方あればその名前は検査を通らない（どちらで動くかを黙って選ばない）。片方だけならそれを使う。
- **指示文の探し方**: ワークスペースの定義が指す指示文は、ワークスペースの置き場を先に探し、無ければシステムを使う。システムの定義は、システムの指示文だけを使う。S5 からは、これはファイルの形の定義の規則で、フォルダーの形の定義は `<フォルダー>/prompts/` の下だけを探し、無ければ検査の誤りにする。
- **サブエージェントの探し方**: S5 では変えない。`llm` のステップの `agent` は、どの形の定義でもプラグインの `agents/<名前>.md` を指し、検査はその実在を確かめる。フォルダーの `agents/` は探さない。
- **外せない線の置き場**: 予算の上限は、フローを進める仕組みではなく core が持つ。定義はこれを外す口を持たない。既定ブランチへ入れる前の承認は、外側の流れ（core）が持つ（上書きの対象にする S3 は 2026-12-08 に取り下げた）。`allow_pr_merge` をワークスペースの定義で誤りにする検査と、規則 7（その例外を含む）は、定義の検査（`internal/flow`・`internal/flow/workflow`）が持つ。統合ブランチへ入れる前の機械の確かめ（宛先・既定ブランチでないこと・先頭の一致・宛先の最新を含むこと・チェック）は、エンジンの `land` の段が持つ。
- **壊れた定義の知らせ**: 委譲を始める前の検査で落ちたものは、その課題を進めずに、オーナーの対応を待つものとして出す。直されたかは次のサイクルで検査し直して判断する。フォルダーの形の定義の変更も、いまの置き場の変更の数え（`.flywheel/flows` の下の更新の日時）で拾う。
- **レビューのステップ**: 実装のステップは実装と必須ゲートまでを行い、レビューのステップがレビュアー（と指摘を疑う役・Codex）を呼んで指摘を返し、直すステップが直す。レビューへ戻る回数は定義の上限でフローを進める仕組みが数える。レビュアー自体は、いまと同じく claude-harness のプラグインのものを使う（claude-harness は変えない）。

### S5: フォルダーの形

```
.flywheel/flows/
  quick-build.yaml          # ファイルの形（いままでどおり）
  prompts/                  # ファイルの形の共有の指示文の置き場（いままでどおり。フローのフォルダーとしては扱わない）
  tom-standard/             # フォルダーの形（内部の名前 = フォルダーの名前）
    flow.yaml               # 定義。最上位の id はフォルダーの名前と同じでなければ誤り
    flow.json               # 表示名と派生元（無くてもよい）
    prompts/                # このフローだけの指示文（定義の prompt: prompts/<ファイル> が指す）
    agents/                 # このフローのサブエージェントの定義の控え（agents/<名前>.md。S5 では実行・検査・ハッシュに使わない）
    origin/                 # 派生元の控え（複製したときだけ。実行・検査・ハッシュに使わない）
      flow.yaml
      prompts/
      agents/
```

- フォルダーの名前は内部の名前の規則に従う。`prompts` は共有の指示文の置き場なので、フォルダーの形のフローとして扱わない。`schemas`・`scripts` はいまと同じく置き場に置けない（検査の誤り）。
- フォルダーの中にも `schemas/`・`scripts/` は置けない（出力の型とつなぎのスクリプトはシステムのものを名前で指す。S1 の規則のまま）。シンボリックリンクはいまと同じく誤り。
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
  }
}
```

- `display_name`: 前後の空白を除いて空でない・改行と制御文字を含まない・100 文字以下。省けば内部の名前を表示名にする。
- `derived_from`: 複製の口が書く。省けば派生元なし。`source` は `builtin` か `workspace`、`layout` は `builtin`・`file`・`folder` のどれか。`content_sha256` は #1254 のハッシュの、複製した時点の元の値。`lineage` は下の「系統の名前」。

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
  - `flow.json`: `display_name` と `derived_from`（元の `name`・`display_name`・`source`・`layout`・#1254 のハッシュ・`lineage`、複製した flywheel の版、時刻）。
  - `origin/`: 複製した時点の元の定義の YAML と、写した指示文・写したサブエージェントの定義の写し。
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
| 3 | CI のチェックが失敗していない（`ci_failed`） | pr-merge の Phase 0-1（preflight）・codex-ticket-merge.md（チェック結果） | `merge`（`land` の確かめ: 失敗・取り消し・未完了のチェックがあれば `blocked`。宛先の CI の宣言が after-merge なら見ない）と `merge-review`（preflight を実行し、`blocking` なら `blocked`） |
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

## 受入基準

### フローごとの置き場（S5）

- [ ] `.flywheel/flows/<名前>/flow.yaml` に置いた定義は、`flywheel flow check <名前>` で検査され、通れば `ok` が true になる
- [ ] フォルダーの形の定義の `kind` は、組み込みと同じ名前なら `replace`、組み込みに無い名前なら `new` になる
- [ ] フォルダーの形の定義を委譲先の宣言で使うと、委譲はその定義で始まり、実行の記録の `definition.source` が `workspace` になる
- [ ] フォルダーの形の定義の `prompt` が指す指示文が `<フォルダー>/prompts/` に無いときは、共有の置き場や組み込みに同じ名前があっても、検査を通らずそのパスを示す
- [ ] フォルダーの形の定義の最上位の `id` がフォルダーの名前と違うと、検査を通らない
- [ ] 同じ名前の `.flywheel/flows/<名前>.yaml` と `.flywheel/flows/<名前>/flow.yaml` が両方あると、その名前の定義は検査を通らず、両方のパスを示す
- [ ] `.flywheel/flows/prompts/` は、中に `flow.yaml` があってもフローとして一覧・検査に出ない
- [ ] フォルダーの形の定義の中に `schemas/` か `scripts/` があると、検査を通らない
- [ ] フォルダーの形の定義で始めた実行は、始めた後にフォルダーの `flow.yaml` や `prompts/` を書き換えても、始めたときの写しで最後まで動く
- [ ] ファイルの形の定義（`.flywheel/flows/<名前>.yaml` と共有の `.flywheel/flows/prompts/`）は、`allow_pr_merge` を書いていなければ、直さずに S5 の前と同じ検査の結果と同じ `sha256` で通る

### 表示名（S5）

- [ ] フォルダーの形の定義の `flow.json` の `display_name` が、`flow list` と `flow show` の `display_name` に出る
- [ ] ファイルの形の定義と、`flow.json` の無いフォルダーの形の定義の表示名は、内部の名前になる
- [ ] 組み込みの表示名は、`ticket` が「標準」、`ticket-light` が「簡略」、ほかの組み込みは内部の名前になる
- [ ] `flow.json` の `display_name` が空（空白だけを含む）・改行か制御文字を含む・100 文字を超える、のどれかなら、その定義は検査を通らない
- [ ] `flow.json` に知らないキーがあるか JSON として読めないと、その定義は検査を通らない

### #1254 のハッシュの確かめ（S5。ハッシュは #1254 の最初の区切りが作るもの）

- [ ] フォルダーの形の定義で、`<フォルダー>/prompts/` の指示文の中身だけを変えると、その定義の #1254 のハッシュが変わる
- [ ] フォルダーの形の定義の #1254 のハッシュは、共有の置き場（`.flywheel/flows/prompts/`）や組み込みにある同じ名前の指示文の中身を変えても変わらない
- [ ] 複製したフローの `prompts/` の指示文を書き換えると、複製したフローの #1254 のハッシュが変わる

### 読み取りの口（S5）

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

### 複製の口（S5）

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

### 統合ブランチへ入れるステップ（S5）

- [ ] いまのマージのステップが行っている確かめ（CI の結果・レビューの指摘の残り・宛先の確認など）は、この仕様の「統合ブランチへ入れる確かめの一覧」に、実物（`ticket-merge.md`・`codex-ticket-merge.md`・claude-harness の `pr-merge`）から書き出してある
- [ ] 「統合ブランチへ入れる確かめの一覧」の各項目に、置き換えた後に行うステップがあり、置き換えた後のフローでそのステップがその確かめを行う（1 つも落ちていない）
- [ ] PR の実際の宛先が `merge` に渡した `base` と違うと、`merge` は入れずに `base_changed`（失敗）を返す
- [ ] PR のチェックに失敗・取り消し・未完了のものがあると、`merge` は入れずに `blocked` を返す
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

### 規則 7 の例外（S5）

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

### 安全の線（S5）

- [ ] ワークスペースの定義（ファイルの形・フォルダーの形）の `llm` のステップに `allow_pr_merge` を書くと、値が true でも false でも検査を通らず、ファイルと行を示す
- [ ] S5 の後に始めた実行では、組み込みとワークスペースのどのフローの `llm` のステップにも、`gh pr merge` の拒否が渡る
- [ ] `flywheel flow export` で書き出した組み込みの定義は、`allow_pr_merge` のキーを含まない
- [ ] `flywheel flow export` で書き出した直後の定義は `flow check` を通る

### 手引き（S5）

- [ ] `internal/flow/README.md` に、フォルダーの形・表示名・複製の手順・読み取りの口・安全の線（flywheel が守る範囲と、GitHub のブランチ保護に任せる範囲）の節がある
- [ ] `internal/flow/README.md` の複製の手順の節に、写したサブエージェントの定義（`agents/`）は実行に使わず書き換えても振る舞いは変わらないことと、プラグインを上げてサブエージェントの中身が変わっても #1254 のハッシュは変わらないことが書いてある
- [ ] `internal/flow/README.md` の安全の線の節に、「既定ブランチへ入れる道は人の承認の後だけ」と「統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る」が分けて書いてある

## クリティカル設計決定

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

## やらないこと

- 外側のフロー（課題の進め方）の上書き（S3。2026-12-08 に取り下げ。承認を待たずに既定ブランチへ入れる形は #1681 で検討）
- 完了の検証のステップ化（S4）
- 部品の Go への書き直し
- 学習のサイクルでのフローの最適化
- 出力の型とつなぎのスクリプトをワークスペースに置くこと
- システムとの差分だけを書く上書き
- claude-harness のリポジトリの変更（コード・プラグイン・文書のどれも。`merge-review` の指示文は、いまの `/pr-merge` の手順を Phase 4 の手前まで使う。claude-harness の runtime の規則 7 には例外を入れない。例外は flywheel の `internal/flow/README.md` に書く。「S5: 規則 7 の例外」の「規則の文書」）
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
