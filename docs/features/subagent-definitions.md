# サブエージェントの定義を flywheel が持って起動のときに渡す仕組みと、レビュー役・指摘を疑う役の移設（ticket-v2 の移す順の ②）

## 概要

新しい並びの標準フロー `ticket-v2`（`internal/flow/assets/files/workflows/ticket-v2.yaml`。いまの名前は `impl-heavy`）のステップが、セッションの中から呼ぶサブエージェント（別の目）の定義を、claude-harness のプラグインから flywheel の側へ移す。この区切りで次の 3 つを作る。

1. **サブエージェントの定義を flywheel が持ち、起動のときにセッションへ渡す仕組み**。定義はシステムの資材とワークスペースに置け、ワークスペースの同じ名前の定義が優先する（差し替え・追加）。渡し方は `claude --agents <JSON>` で、続きのセッション（`--resume`）でも毎回渡す。
2. **ステップの指示文（プロンプト）の中の `@名前` の指定と、その検査**。ステップで使うサブエージェントは指示文の `@名前` から決まり、flywheel はその定義だけを渡す。メールアドレスやコード例の `@` は拾わない。定義が無い `@名前` は、当面は検査の「知らせ」にし、誤りにして止めない。
3. **`ticket-v2` のレビュー役（コード・設計）・指摘を疑う役と、実装のステップが呼ぶ懐疑的な確かめの役の移設**。claude-harness のプラグインの定義（`code-reviewer`・`design-reviewer`・`finding-verifier`・`design-deviation-verifier`・`attestation-verifier`）を flywheel のシステムの定義へ写し、`ticket-v2` の指示文はプラグインの名前（`claude-harness:<名前>`）ではなく `@名前` で指す。

この区切りは、要求の文書（masanami/flywheel#1826）の「移す順」の ②（レビュー役と、指摘を疑う役）にあたる。計画のレビューを受けたオーナーの決定（2026-12-10）で、①（C-82。`docs/features/ticket-v2.md`）から、定義を渡す仕組みと `@名前` の指定・検査をこの区切りへ回した。①の仕様は、これらを「この区切りでは作らない（C-83 へ回す）」とし、区切りの表の S2 を「別の仕様で決める」としている。この文書がその仕様である。

Claude を主体にするフローだけが対象。Codex 主体・混合のフロー（`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review`）のレビュー（独立の確かめのステップ）は、いまのまま残す。

`ticket-v2` のレビューのステップが Codex のレビューを並べて呼ぶ部分（プラグインのコマンド `claude-harness-run` の 3 つ）は、この区切りでは変えず、移す順の ③（スクリプトの移設。C-84）でほかのスクリプトと一緒に移す。要求の文書の②の完了条件のうち「Codex のレビューをプラグインのコマンドに頼らない形にする」と「`claude-harness-run` への参照が無い」は、③へ回したものとして読む（オーナーの添え書き 1）。

## 背景・目的

- いまの `ticket-v2` のレビューのステップの指示文（`prompts/ticket-v2-self-review.md`）は、`inputs.reviewers`（`claude-harness:code-reviewer,claude-harness:design-reviewer`）と `inputs.verifier`（`claude-harness:finding-verifier`）の名前で、プラグインのサブエージェントを Task の道具で呼んでいる。実装のステップの指示文（`prompts/ticket-v2-implement.md`・`prompts/ticket-v2-implement-acceptance-only.md`）も、`claude-harness:design-deviation-verifier`・`claude-harness:attestation-verifier` を名前で呼んでいる。定義はプラグインの側にあるので、利用者はレビュアーの観点や疑い方を差し替えられない。
- 要求の文書の決定: 部品は flywheel に寄せる。サブエージェントは「セッションの中から呼ぶ」形のまま移し（役ごとに別のセッションにはしない）、定義は flywheel が持って起動のときにセッションへ渡す（`claude --agents`）。定義は利用者が差し替え・追加できる。プロンプトの中では `@名前` で指定し、flywheel はその定義だけを渡す。
- ベース（C-92・masanami/flywheel#1828。`docs/features/flow-customization.md`）は、複製したフローのフォルダーに `agents/<名前>.md` を「控え」として写すところまで作り、「フォルダーの定義を実行に使うのは #1826 の②」「サブエージェントの定義をハッシュ（`content_sha256`）の材料に入れるのは #1826 の②」と決めている。この区切りでそれを行う。
- いまのコードの事実（読めるクローンの main で確かめた。fetch していないので最新とは限らない）:
  - `internal/flow/engine/llm.go` の `launchLLM` は、起動のたびに引数を組み立て直す（新しい会話は `--session-id`、続き〔`session: continue:<段>`・上限を上げて続ける・時間切れの後の続き〕は `--resume <会話>`）。`--agents` は付けていない。`step.Agent` があれば `--agent` を付ける。
  - `internal/flow/workflow/validate.go` の `agent` の検査は、`agent:` に書けるのを `claude-harness:<名前>` だけにし、プラグインの `agents/<名前>.md` の実在を確かめる。
  - `internal/flow/definition.go`: ファイルの形（`.flywheel/flows/<名前>.yaml`）の指示文は共有の `.flywheel/flows/prompts/` を先に、無ければシステムを使う。フォルダーの形（`.flywheel/flows/<名前>/flow.yaml`）の指示文は `<名前>/prompts/` だけを使い、共有にもシステムにも落ちない。`<名前>/agents/`・`<名前>/origin/` は読まない・写さない。ワークスペースの置き場に `schemas`・`scripts` は置けない。
  - `internal/flow/content_hash.go` の `content_sha256` は、定義の YAML・指示文・出力の型・システムのスクリプトから作り、エージェントの定義は入れていない。
  - `flywheel flow check` の出力（`internal/flow/check.go` の `checkDefinition`）は `ok` と `problems` だけを持ち、誤りにしない知らせの欄は無い。
  - 組み込みの指示文で、コードの外に `@` で始まる語を持つものは無い（`ticket-v2-implement*.md` の `リポジトリ@ref` はインラインのコードの中）。

## ユーザーストーリー

- オーナーとして、レビュアーの観点や指摘の疑い方を、フローを複製してサブエージェントの定義を書き換えるだけで変えたい。
- オーナーとして、自分で書いたサブエージェントを、指示文に `@名前` と書くだけでステップから呼びたい。
- オーナーとして、指示文に書いた `@名前` の定義が無いことを、実行の前の検査で知りたい（ただし、当面は止めずに進めたい）。
- オーナーとして、サブエージェントの定義を書き換えたら、フローの版のハッシュが変わり、実績の比べ（#1254）で別の版として見分けたい。

## 用語

| 語 | 意味 |
|---|---|
| サブエージェントの定義 | 1 つのサブエージェントの説明・道具・モデル・指示の本文を書いた Markdown（frontmatter つき）。ファイルの名前が `<名前>.md` |
| システムの定義 | flywheel の資材の `internal/flow/assets/files/workflows/agents/<名前>.md` |
| ワークスペースの定義 | ファイルの形のフローなら共有の `.flywheel/flows/agents/<名前>.md`、フォルダーの形のフローなら `.flywheel/flows/<フロー>/agents/<名前>.md` |
| `@名前` の指定 | ステップの指示文の中で、そのステップが呼ぶサブエージェントを示す書き方。flywheel はこれを拾って、渡す定義を決める |
| 知らせ | `flywheel flow check` の結果に載るが、誤りにしない（`ok` を偽にせず、終了コードを変えない）項目 |

## 機能要件

### サブエージェントの定義の置き場

- システムの定義は `internal/flow/assets/files/workflows/agents/<名前>.md` に置き、ほかの資材と同じくバイナリへ埋め込んで `.flywheel/flow/runtime/<版>/` へ展開する。
- 名前は `[a-z0-9][a-z0-9-]*`（いまの `agent:` の名前の部分の規則と同じ）。ファイルの frontmatter の `name` はファイルの名前（`.md` を除く）と同じにする。
- ワークスペースの定義の置き場と、どの定義が使われるか（解決の順）は、フローの置き方ごとに次のとおり。指示文の探し方（`internal/flow/definition.go` の `locatePrompt`）と同じ考え方にそろえる。

| フローの置き方 | 解決の順 |
|---|---|
| システムの定義（組み込みのフロー） | システムの定義だけ。ワークスペースの `agents/` は見ない |
| ファイルの形（`.flywheel/flows/<フロー>.yaml`） | 共有の `.flywheel/flows/agents/<名前>.md` を先に、無ければシステムの定義 |
| フォルダーの形（`.flywheel/flows/<フロー>/flow.yaml`） | `<フロー>/agents/<名前>.md` だけ。共有にもシステムにも落ちない（複製と元が同じ定義のファイルを指さないため） |

- ワークスペースの同じ名前の定義があれば、それがシステムの定義に優先する（差し替え）。システムに無い名前の定義をワークスペースに置けば、それも使える（追加）。
- 共有の `.flywheel/flows/agents/` は、ワークスペースの置き場に置けるディレクトリにする（いまの `schemas`・`scripts` のように禁じない）。シンボリックリンクの扱いは、いまの `prompts/` と同じ検査にかける（`internal/flow/definition.go` の `forbiddenDirProblems` に、`prompts/` と並べて `agents/` を足す）。
  - 共有の `.flywheel/flows/agents/` がシンボリックリンクのとき、`flywheel flow check` は、ファイルの形の各定義の `problems` に、その置き場（`.flywheel/flows/agents`）がシンボリックリンクである旨（いまの `msgSymlink` と同じ文）を載せ、`ok` を偽にし、終了コードを 0 でない値（`ExitFailed`）にする。
  - 同じとき、そのワークスペースの定義で実行を始めようとすると失敗し、実行は作られない（`claude` も呼ばない。いまの `prompts/` がシンボリックリンクのときと同じ）。
- `flywheel flow copy` の新しい名前に `agents` は使えない（いまの `prompts`・`schemas`・`scripts` と同じ）。
- 実行を始めるとき、ステップの `@名前` が指す定義を、指示文と同じく実行のフォルダの定義の写し（`definition/agents/<名前>.md`）へ写し、実行はその写しから定義を読む。実行の途中でワークスペースの定義を書き換えても、その実行には効かない（指示文と同じ扱い）。

### `@名前` の拾い方

- 拾う対象は、Claude を主体にする（`provider` が Codex でない）`llm` のステップの指示文のファイルの本文だけ。`with` の値・実行が添えるデータの区画は見ない。Codex のステップの指示文の `@` は拾わない（`--agents` を渡す口が無いため。知らせも出さない）。
- 次の部分の中の `@` は拾わない。
  - フェンスのコードブロック（行頭の ```` ``` ```` または `~~~` で始まり、同じ印で閉じる範囲）。
  - インラインのコード（バッククォートで囲んだ範囲）。
- 拾うのは、`@` の直前が行頭か、ASCII の英数字・`.`・`_`・`%`・`+`・`-`・`/`・`@` のどれでもない文字で、`@` の直後が名前の規則（`[a-z0-9][a-z0-9-]*`）に合う語。語は、名前の規則に合う最長の並びで切る（末尾の `-` は語に含めない）。語の直後が ASCII の英数字・`_`・`@` なら拾わない。語の直後が `.` で、その次が ASCII の英数字なら拾わない（`@example.com` の形）。
  - 拾う例: 行頭の `@code-reviewer`、`、@finding-verifier を呼ぶ`、`（@design-reviewer）`、`@code-reviewer.`（文の終わり）。
  - 拾わない例: `user@example.com`（直前が英数字）、`` `@code-reviewer` ``（インラインのコード）、フェンスの中の `@code-reviewer`、`` `リポジトリ@ref/ファイル:行` ``（インラインのコード）。
- 1 つのステップの中で同じ名前を何度書いても、1 つとして扱う。
- 拾い方は `internal/flow/workflow` に置く（指示文の読み取りと検査の場所。標準ライブラリだけで書く）。

### 起動のときに定義を渡す（`claude --agents`）

- `@名前` を 1 つ以上拾い、そのうち定義のあるものが 1 つ以上あるステップでは、エンジンが起動の引数に `--agents <JSON>` を足す。拾わなかった・定義のあるものが 1 つも無いステップには `--agents` を付けない（いまの引数と同じ）。
- `<JSON>` は 1 つのオブジェクトで、鍵は定義のある `@名前`、値はその定義から作るオブジェクト。値の欄は次のとおり。
  - `description`: frontmatter の `description`。
  - `prompt`: 定義のファイルの frontmatter を除いた本文。
  - frontmatter に `tools`・`disallowedTools`・`model`・`effort` があれば、その値を同じ名前の欄に写す（`tools`・`disallowedTools` がカンマ区切りの文字列なら、要素ごとの配列にする）。
  - これら以外の frontmatter の鍵（`skills` など）は渡さない。
- `--agents` は、新しい会話の起動にも、続きの起動（`--resume` を付ける 3 つの道: `session: continue:<段>`・上限を上げて続ける・時間切れの後の続き）にも、毎回同じ作り方で付ける。続きの会話に前の起動の定義が残っていることに頼らない。
- 定義の写し（実行のフォルダの `definition/agents/`）を読めないときは、ステップを起動せずに失敗（`step_error`。起動していない記録）にする。
- 検査（`flywheel flow check`）で誤りになる定義は、実行でも止まる。`@名前` が指す定義が、frontmatter が YAML として読めない・frontmatter の `name` がファイルの名前と違う・`description` が無いか空・普通のファイルでない（シンボリックリンク・ディレクトリ）のどれかに当たると、そのステップを起動せずに失敗（`step_error`）にし、理由に定義の名前と当たった条件を書く。確かめは、検査と同じ関数で行う。
  - 実行を始めるときの写しづくりでは、壊れた定義を理由に実行の開始を止めない（止まるのは、その定義を `@名前` で指すステップの起動のとき）。普通のファイルでない定義は中身を写さず、名前と当たった条件を写しの側に残し、ステップの起動のときにそれを読んで `step_error` にする（定義の無い `@名前` の知らせと取り違えない）。
  - その定義を指さないステップは、いつもどおり起動する。
- `--agents` の値の長さが 131072 バイト（Linux で 1 つの引数に渡せる長さの上限）以上になるときは、起動せずに失敗（`step_error`）にし、理由に長さと名前を書く。
- 定義の無い `@名前` があっても、ステップは起動する。`--agents` にはその名前を入れない。実行の標準エラーに、ステップと名前を書いた知らせを 1 行出す（`harness: warning: …` の形。いまの知らせと同じ口）。
- プラグインの `--agent`（`agent:` の鍵）の扱いは変えない。`agent:` と `@名前` を同じステップに書いてもよい。
- 指示文の中の `@名前` は flywheel が読む印で、claude へは指示文の文字のまま渡す。指示文は、`@名前` のサブエージェントを Agent（Task）の道具の `subagent_type` にその名前を渡して呼ぶ、と自分で書く。

### 検査（`flywheel flow check`）

- `flywheel flow check` は、定義ごとに `notices`（知らせ）の配列を出す。各要素は `file`・`line`・`message`（`problems` の要素と同じ形）。テキストの出力にも、誤りとは別の見出しで出す。
- 定義の無い `@名前` は知らせにする（誤りにしない）。`message` には名前と、探した置き場を書く。知らせだけなら `ok` は真で、終了コードは 0。
- `@名前` が指す定義が次のどれかなら、誤り（`problems`）にする。定義を渡せないため。
  - frontmatter が YAML として読めない。
  - frontmatter の `name` がファイルの名前と違う。
  - `description` が無い・空。
  - 定義のファイルが普通のファイルでない（シンボリックリンク・ディレクトリ）。
- 1 つのステップの `@名前` の定義から作る `--agents` の値が 131072 バイト以上になるときは、誤りにする。
- 上の誤りになる定義は、検査を通さずに実行したときも、そのステップが `step_error` で止まる（「起動のときに定義を渡す」の節）。
- frontmatter に渡さない鍵（上の「起動のときに定義を渡す」の 4 つの欄と `name`・`description` 以外）があるときは、知らせにする（渡さないことを利用者が知るため）。`message` には、その鍵の名前と定義の名前を書く。
- 知らせは誤りにしない。知らせだけの定義は、`ok` が真で、終了コードは 0（終了コードは、いまと同じく全定義の `ok` から決まる）。
- `@名前` の拾い方は、検査と起動で同じ関数を使う（拾った名前が食い違わない）。
- 定義の誤りの親切な知らせ（直し方の案内）と、定義の無い `@名前` を誤りへ上げることは、この区切りでは行わない（やらないこと）。

### 複製の口（`flywheel flow copy`）

- いまの `agent:` の控えに加えて、元のフローの各ステップの `@名前` が指す定義のうち、元が実行に使うもの（上の解決の順で決まるもの）を、新しいフォルダーの `agents/<名前>.md` と `origin/agents/<名前>.md` へ、バイト単位で同じに写す。定義の無い `@名前` は写さず、複製は失敗にしない。
- 複製したフローの `agents/` の定義は、`@名前` から実行に使う（「控え」ではなくなる）。`agent:` が指すプラグインの定義の写しは、いまと同じく実行に使わない（`agent:` はプラグインで起動する）。
- `@名前` と `agent:` が同じ名前の定義を指すときは、`@名前` の写し（元が `@名前` で実行に使う定義）を `agents/<名前>.md` に置く。

### フローの版のハッシュ（`content_sha256`）

- `content_sha256` の材料に、ステップの `@名前` が指して実行に使う定義（実行のフォルダの写しに入るもの）を、`agents/<名前>.md` の相対パスで入れる。ファイルの形でシステムへ落ちた定義も、同じ相対パスで入れる（指示文がシステムへ落ちたときと同じ扱い）。
- `@名前` を持たないフローの `content_sha256` は、この変更の前と同じ値のまま（材料が増えない）。
- `agent:` が指すプラグインの定義は、いまと同じく材料に入れない（いまの標準 `ticket` などの値を変えない。プラグインは flywheel の外の部品のため）。
- 走っている実行の写しの照合に使う `sha256`（`definitionHash`）の意味は変えない。

### 移す定義（システムの定義の中身）

- システムの定義として次の 5 つを置く。中身は claude-harness のプラグイン（5.6.0）の `agents/<名前>.md` を写し、次を直す。
  - `code-reviewer`・`design-reviewer`（レビュー役）・`finding-verifier`（指摘を疑う役）・`design-deviation-verifier`・`attestation-verifier`（実装のステップが呼ぶ懐疑的な確かめの役）。
- 直すこと:
  - claude-harness のスキル（`/cross-repo-verify`・`/self-review`・`/quality-check`・`/pr-merge`・`/promote-verify` など）と、プラグインの名前（`claude-harness:<名前>`）に頼る文を外すか、flywheel の呼ばれ方（`ticket-v2` のステップの指示文から `@名前` で呼ばれる）に書き換える。claude-harness の文字列を残さない。
  - frontmatter の `skills` を外し、`tools` から `Skill` を外す（flywheel に付いてくるフローとそのサブエージェントの定義はスキルという単位を使わない決定のため。利用者が自分のフローへ取り込むスキルは、この決定の例外で、ステップの主役だけが使う: `docs/features/flow-skills.md`）。`code-reviewer` が `skills` で先に読み込んでいた汎用の観点（バグ・正確性、品質・セキュリティ、簡潔化・再利用・効率）は、本文の手順に書く。`/cross-repo-verify` に頼っていた他リポジトリの仮定の確かめは、本文に手順（依存先の実コードを `gh api` などで取り、`リポジトリ@ref/ファイル:行` の形で根拠を確かめる。確かめられなければ「未確証の仮定」として指摘する）を書く。
  - レビュー役（`code-reviewer`・`design-reviewer`）の本文に、呼び出し元が受入基準と試験の対応表（`criteria_tests`）を渡したときの観点（基準を本当に確かめる試験か・試験にできるのに人が確かめるへ回していないか）と、差分に含まれる E2E のテストのコードもレビューの対象にすること（実物を動かす確かめになっているか・作ったものを片付けているか）を足す。
  - `model`・`effort`・`tools`（`Skill` を除く）・`description` の値は、写した元のまま。
- 写した元の版と、直した点の一覧は `internal/flow/README.md` に書く（いまの「写した元」の節と同じ扱い）。

### `ticket-v2` の指示文と定義の直し

- **レビューのステップ（`self-review`）**:
  - レビュアーの構成は、指示文の `@名前` で決める。`ticket-v2.yaml` の `self-review` の `with` から `reviewers`・`verifier` を外す。`fix_threshold`・`codex_review`・`criteria_tests` ほかの `with` と、出力の型（`schemas/self-review-result.json`）は変えない。
  - `prompts/ticket-v2-self-review.md` は、レビュアーとして `@code-reviewer`・`@design-reviewer` を、指摘を疑う役として `@finding-verifier` を、インラインのコードの外に書き、Agent（Task）の道具の `subagent_type` にその名前を渡して呼ぶよう求める。`inputs.reviewers`・`inputs.verifier` を読む手順は外す。
  - レビュアーへ渡す観点に、受入基準と試験の対応表（`inputs.criteria_tests`）と、差分に含まれる E2E のテストのコード（`ticket-v2` では E2E がレビューの前にあり、E2E のテストも差分に入る）を足す。対応表の 3 点の確かめ（いまの手順 2）は、いまと同じくレビューのステップ自身が行う。
  - 疑う役を置かない構成・レビュアーを替える構成は、フローを複製して指示文の `@名前` を書き換えるか、`agents/` の定義を差し替えて作る（手引きに書く）。
- **実装のステップ（`implement`）**: `prompts/ticket-v2-implement.md`・`prompts/ticket-v2-implement-acceptance-only.md` の `claude-harness:design-deviation-verifier`・`claude-harness:attestation-verifier` を、インラインのコードの外の `@design-deviation-verifier`・`@attestation-verifier` に替える。「役を呼べなかったときは、呼べなかった役と確かめられなかった事項を `unverified` に書いて進む」決まりは残す（役の名前は `@名前` の書き方にする）。
- **直すステップ（`fix`・`self-review-fix`）**: `prompts/ticket-v2-fix.md`・`prompts/ticket-v2-self-review-fix.md` は、いまも claude-harness のスキル・エージェントの名前を持たない（計画の時点の測定で 0 件）。この区切りでも、`claude-harness` の文字列と `@名前` を持たない形を保つ（懐疑的な確かめのサブエージェントを呼ばない決まりは変えない）。
- **E2E のステップ（`e2e`）**: `prompts/ticket-v2-e2e.md` の `claude-harness:create-e2e`（`/create-e2e`）は、移す順の ③ で扱うので、この区切りでは変えない。
- `ticket-v2` の並び・遷移は変えない（この区切りの時点では開発中の印も変えなかった。印は後の S6 で外した）。

### Codex のレビューを並べて呼ぶ部分

いまの `prompts/ticket-v2-self-review.md` の手順 4 は、Codex のレビューを、プラグインのコマンド `claude-harness-run`（`collect-review-diff`・`codex-review-runner`・`cleanup-review-diff`）で裏に起動し、レビュアーと並べて走らせている。Claude 主体のフローだけが対象で、Codex 主体・混合のフローの独立の確かめのステップは、いまのまま残す。

- この区切りでは、Codex のレビューを並べて呼ぶ部分（手順 4 と、`codex_review` の値の決まり）は `claude-harness-run` のまま残す。移す順の ③（スクリプトの移設。C-84。待ちを解いて並べて進めている）で、ほかのスクリプトと一緒に flywheel のシステムのスクリプトへ移す。
- `claude-harness-run` を呼べないとき（コマンドが無い・Codex が入っていない等）は、いまと同じく `codex_review` を `failed` にし、完了しなかったことと理由を `unverified` に 1 件書いて進む（`outcome` を `incomplete` にしない）。
- 指示文の直し（`@名前` への書き換え・観点の追加）で、手順 4 の中身を変えない。
- この部分のための後続の区切りは置かない（③ で扱う）。

## 受入基準

### 定義の置き場と解決

- [ ] システムの資材の `agents/` に `code-reviewer`・`design-reviewer`・`finding-verifier`・`design-deviation-verifier`・`attestation-verifier` の 5 つの定義がある
- [ ] `flywheel flow check ticket-v2` が終了コード 0 で通る
- [ ] システムの資材の `agents/` の 5 つの定義のファイルに、`claude-harness` の文字列が無い
- [ ] システムの資材の `agents/` の 5 つの定義の frontmatter に `skills` の鍵が無く、`tools` に `Skill` が無い
- [ ] ファイルの形のワークスペースの定義で、共有の `.flywheel/flows/agents/<名前>.md` があると、そのステップの `--agents` の `<名前>` の値は、システムの同じ名前の定義ではなく、ワークスペースの定義から作られる
- [ ] ファイルの形のワークスペースの定義で、共有の `.flywheel/flows/agents/` に無い名前の `@名前` には、システムの同じ名前の定義が渡る
- [ ] ファイルの形のワークスペースの定義で、システムに無い名前の定義を共有の `.flywheel/flows/agents/` に置いて `@名前` で指すと、その定義が渡る
- [ ] フォルダーの形のワークスペースの定義で、`<フロー>/agents/<名前>.md` の定義が `@名前` に渡る
- [ ] フォルダーの形のワークスペースの定義で、`<フロー>/agents/` に無い名前の `@名前` は、システムに同じ名前の定義があっても `--agents` に渡らない
- [ ] フォルダーの形のワークスペースの定義で、`<フロー>/agents/` に無い名前の `@名前` は、システムに同じ名前の定義があっても、定義の無い `@名前` の知らせになる
- [ ] 組み込みのフローの実行では、ワークスペースの `.flywheel/flows/agents/` に同じ名前の定義があっても、システムの定義が渡る
- [ ] 実行を始めた後にワークスペースの定義を書き換えても、その実行の後のステップ（続きの起動を含む）に渡る定義は、実行を始めたときの中身である
- [ ] `flywheel flow copy` の新しい名前に `agents` を渡すと、何も作らずに失敗する
- [ ] 共有の `.flywheel/flows/agents/` がシンボリックリンクだと、`flywheel flow check --json` の出力で、ファイルの形の各定義の `problems` に、その置き場のパスとシンボリックリンクである旨が載る
- [ ] 共有の `.flywheel/flows/agents/` がシンボリックリンクだと、`flywheel flow check` の出力で、ファイルの形の各定義の `ok` は偽で、終了コードは 0 でない
- [ ] 共有の `.flywheel/flows/agents/` がシンボリックリンクだと、ファイルの形のワークスペースの定義で実行を始めようとしても失敗し、実行は作られない

### `@名前` の拾い方

- [ ] 指示文の行頭の `@code-reviewer`・読点の後の `@finding-verifier`・全角の括弧の中の `（@design-reviewer）`・文の終わりの `@code-reviewer.` は、それぞれ名前として拾われる
- [ ] 指示文の `user@example.com` からは名前を拾わない
- [ ] 指示文の `see @example.com` の `@example` は拾わない
- [ ] 指示文のインラインのコード（バッククォートの中）の `@code-reviewer` は拾わない
- [ ] 指示文のフェンスのコードブロックの中の `@code-reviewer` は拾わない
- [ ] 同じ指示文に同じ `@名前` を 2 回書いても、`--agents` の鍵は 1 つである
- [ ] Codex を主体にするステップの指示文に `@名前` があっても、そのステップの起動に定義は渡らない
- [ ] Codex を主体にするステップの指示文に `@名前` があっても、検査の知らせは出ない

### 起動のときに定義を渡す

- [ ] 定義のある `@名前` を持つ Claude のステップの起動の引数に `--agents` があり、その値は JSON のオブジェクトで、鍵は指示文の定義のある `@名前` と同じ集まりである
- [ ] `--agents` の値の各要素は、定義の frontmatter の `description` を `description` の欄に持つ
- [ ] `--agents` の値の各要素は、定義の frontmatter を除いた本文を `prompt` の欄に持つ
- [ ] 定義の frontmatter に `tools` があると、`--agents` の値の `tools` の欄に写る
- [ ] 定義の frontmatter に `model` があると、`--agents` の値の `model` の欄に写る
- [ ] 定義の frontmatter に `effort` があると、`--agents` の値の `effort` の欄に写る
- [ ] 定義の frontmatter のカンマ区切りの文字列の `tools` は、`--agents` の値で要素ごとの配列になる
- [ ] 定義の frontmatter に `disallowedTools` があると、`--agents` の値の `disallowedTools` の欄に写る
- [ ] 定義の frontmatter のカンマ区切りの文字列の `disallowedTools` は、`--agents` の値で要素ごとの配列になる
- [ ] 定義の frontmatter の `skills` は `--agents` の値に入らない
- [ ] `session: continue:<段>` で `--resume` を付けて起動するステップでも、`--agents` が付き、その値は新しい会話で起動したときと同じ作り方の値である
- [ ] 上限を上げて続ける実行（`--resume` で止まった会話を引き継ぐ実行）でも、`--agents` が付く
- [ ] 時間切れの後の待ちから同じステップへ戻った実行（`--resume` で時間切れの会話を引き継ぐ実行）でも、`--agents` が付く
- [ ] 指示文に `@名前` が無い Claude のステップの起動の引数に `--agents` が無い
- [ ] 定義の無い `@名前` を持つステップは起動する
- [ ] 定義の無い `@名前` を持つステップの `--agents` に、その名前の鍵が無い
- [ ] 定義の無い `@名前` を持つステップを起動すると、実行の標準エラーに、そのステップとその名前を書いた知らせが出る
- [ ] 1 つのステップの `--agents` の値が 131072 バイト以上になる定義を実行で使うと、そのステップは起動せずに失敗（`step_error`）になる
- [ ] frontmatter が YAML として読めない定義を `@名前` で指すステップを実行すると、そのステップは起動せずに失敗（`step_error`）になる
- [ ] frontmatter の `name` がファイルの名前と違う定義を `@名前` で指すステップを実行すると、そのステップは起動せずに失敗（`step_error`）になる
- [ ] frontmatter の `description` が無いか空の定義を `@名前` で指すステップを実行すると、そのステップは起動せずに失敗（`step_error`）になる
- [ ] 普通のファイルでない（シンボリックリンク）定義を `@名前` で指すステップを実行すると、そのステップは起動せずに失敗（`step_error`）になる
- [ ] 実行のフォルダの `definition/agents/` の定義の写しを読めないと、そのステップは起動せずに失敗（`step_error`）になる
- [ ] `@名前` が指す定義が壊れていても、実行は開始される
- [ ] `agent:` と `@名前` を同じステップに書くと、そのステップの起動の引数に `--agent` と `--agents` の両方が付く
- [ ] 壊れた定義で `step_error` になったステップの失敗の理由に、その定義の名前と当たった条件が書かれる
- [ ] 壊れた定義がワークスペースにあっても、その定義を `@名前` で指さないステップは起動する
- [ ] この変更の後も、組み込みの `ticket`・`ticket-light`・その派生（Codex 主体・混合を含む）・`reflect`・`spec-draft` とその派生の、各ステップの起動の引数に `--agents` が無い

### 検査

- [ ] `flywheel flow check --json` の出力の定義ごとに `notices` の配列がある
- [ ] 定義の無い `@名前` を持つ定義を `flywheel flow check --json` にかけると、その定義の `notices` に、その名前と、`@名前` を書いた指示文のファイル・行が載る
- [ ] 定義の無い `@名前` のほかに誤りの無い定義を `flywheel flow check` にかけると、その定義の `ok` は真で、終了コードは 0 である
- [ ] 定義の無い `@名前` が無い定義の `notices` は空の配列である
- [ ] `@名前` が指す定義の frontmatter が YAML として読めないと、`flywheel flow check` は誤りになる
- [ ] `@名前` が指す定義の frontmatter の `name` がファイルの名前と違うと、`flywheel flow check` は誤りになる
- [ ] `@名前` が指す定義の frontmatter に `description` が無いと、`flywheel flow check` は誤りになる
- [ ] `@名前` が指す定義の frontmatter の `description` が空だと、`flywheel flow check` は誤りになる
- [ ] `@名前` が指す定義のファイルがシンボリックリンクだと、`flywheel flow check` は誤りになる
- [ ] `@名前` が指す定義のファイルがディレクトリだと、`flywheel flow check` は誤りになる
- [ ] 1 つのステップの `@名前` の定義から作る `--agents` の値が 131072 バイト以上になる定義は、`flywheel flow check` で誤りになる
- [ ] `@名前` が指す定義の frontmatter に渡さない鍵（例: `skills`）があると、`flywheel flow check --json` の出力の `notices` に、その鍵の名前と定義の名前が載る
- [ ] `@名前` が指す定義の frontmatter に渡さない鍵（例: `skills`）があるほかに誤りの無い定義を `flywheel flow check` にかけると、その定義の `ok` は真で、終了コードは 0 である
- [ ] この変更の後も、いまの組み込みのフローの定義（`ticket`・`ticket-light`・その派生・`reflect`・`spec-draft` とその派生・`ticket-v2`）は `flywheel flow check` を通り、`notices` は空である

### 複製とハッシュ

- [ ] `flywheel flow copy ticket-v2` で複製すると、新しいフォルダーの `agents/` に、`ticket-v2` の指示文の `@名前` が指す 5 つの定義が、元が実行に使うシステムの定義とバイト単位で同じに写る
- [ ] `flywheel flow copy ticket-v2` で複製すると、新しいフォルダーの `origin/agents/` にも同じ 5 つの定義が写る
- [ ] 定義の無い `@名前` を持つフローを `flywheel flow copy` で複製しても成功し、その名前の定義は新しいフォルダーの `agents/` に写らない
- [ ] `@名前` と `agent:` が同じ名前の定義を指すフローを `flywheel flow copy` で複製すると、新しいフォルダーの `agents/<名前>.md` には、元が `@名前` で実行に使う定義が写る
- [ ] `ticket-v2` の複製を何も変えずに `flywheel flow check` にかけると通り、`notices` は空である
- [ ] `ticket-v2` の複製の `agents/code-reviewer.md` を書き換えると、その複製で始めた実行の `self-review` の `--agents` の `code-reviewer` の値が、書き換えた中身から作られる
- [ ] `ticket-v2` の複製の `agents/` の、`@名前` で指す定義を書き換えると、その複製の `content_sha256` が変わる
- [ ] ファイルの形のワークスペースの定義で `@名前` がシステムの定義へ落ちたとき、`content_sha256` は、同じ中身の定義を共有の `.flywheel/flows/agents/` に置いたときと同じ値である
- [ ] `@名前` を持たない定義（`ticket` など）の `content_sha256` は、この変更の前と同じ値である

### `ticket-v2` の指示文と定義

- [ ] 組み込みの `ticket-v2` の `self-review` の `with` に `reviewers`・`verifier` が無い
- [ ] `prompts/ticket-v2-self-review.md` から拾う `@名前` は `code-reviewer`・`design-reviewer`・`finding-verifier` の 3 つである
- [ ] `prompts/ticket-v2-self-review.md` に `claude-harness:` で始まるサブエージェントの名前が無い
- [ ] `ticket-v2` の実行の `self-review` の起動の `--agents` の鍵は `code-reviewer`・`design-reviewer`・`finding-verifier` の 3 つである
- [ ] `prompts/ticket-v2-implement.md` と `prompts/ticket-v2-implement-acceptance-only.md` から拾う `@名前` は、どちらも `design-deviation-verifier`・`attestation-verifier` の 2 つである
- [ ] `prompts/ticket-v2-implement.md` と `prompts/ticket-v2-implement-acceptance-only.md` のどちらにも、`claude-harness:` で始まるサブエージェントの名前が無い
- [ ] `ticket-v2` の実行の `implement` の起動の `--agents` の鍵は `design-deviation-verifier`・`attestation-verifier` の 2 つである
- [ ] `prompts/ticket-v2-fix.md` と `prompts/ticket-v2-self-review-fix.md` に、`claude-harness` の文字列が無い
- [ ] `prompts/ticket-v2-fix.md` と `prompts/ticket-v2-self-review-fix.md` から拾う `@名前` が無い
- [ ] この変更の後も、`ticket`・`ticket-light` とその派生（Codex 主体・混合を含む）の組み込みの定義・指示文・出力の型の中身は、変更の前と同じである

## やること

- システムの資材に `internal/flow/assets/files/workflows/agents/` を足し、5 つの定義を置く（埋め込みと展開・ハッシュ照合の対象にする）。
- `internal/flow/workflow` に、指示文の `@名前` の拾い方と、サブエージェントの定義（frontmatter）の読み取りと検査を足す。
- `internal/flow`（定義の解決・実行のフォルダの写し・複製の口・`content_sha256`・`flow check` の `notices`）を直す。
- `internal/flow/engine` の `launchLLM` に `--agents` の組み立てを足す（新しい会話・続きの起動の両方）。
- `ticket-v2.yaml` の `self-review` の `with` と、`ticket-v2` の指示文（`self-review`・`implement` の 2 つ）を直す。
- 実物の `claude` で確かめる口を足す（`make agents-real`。`make schema-real` と同じく、認証と費用が要るので `make check`・`make gate` に入れない）。確かめること: (1) `claude -p --agents <JSON>` で渡したサブエージェントを、指示文から `subagent_type` の名前で呼べる。(2) 同じ会話を `--resume <会話> --agents <JSON>` で続けたときも呼べる。(3) 指示文の `@名前` が claude の側でファイルの参照などに置き換わらず、文字のまま届く。(4) `tools`・`model`・`effort` の欄を持つ `--agents` の値で claude が起動を拒まない。
  - オーナーの実測（2026-12-13・Claude Code 2.1.337）で、(1)・(2) と、(4) のうち `tools`・`model` は通った。`--resume` で `--agents` を渡さないと続きの会話でサブエージェントを呼べなかった（定義は会話に残らない）ことも測った。未確認は (3) と (4) の `effort` の欄。`make agents-real` は、この 2 点を含めて 4 点を確かめる。
  - 実装の中で、実装エージェントが `make agents-real` を 1 回実行してよい（認証と費用を許す）。
  - 通らなかったときは、実装を進めずに、その結果を添えてオーナーへ上げ、設計を決め直す。
- 指示文と定義の文面に、次の手順を述べる文を書く。これらは受入基準に置かない（文があることと、それが効くことは別のため。PR のレビューと `make agents-real` で見る）。一方、プラグインへの参照（`claude-harness` の文字列・`skills`・`Skill`）が無いことは、この区切りの目的そのもので機械で確かめられるので、受入基準に置く。
  - `prompts/ticket-v2-self-review.md` の本文に、レビュアーへ受入基準と試験の対応表（`inputs.criteria_tests`）を渡す手順を述べる文を書く。
  - `prompts/ticket-v2-self-review.md` の本文に、差分に含まれる E2E のテストのコードもレビューの対象としてレビュアーへ渡す手順を述べる文を書く。
  - `prompts/ticket-v2-implement.md` と `prompts/ticket-v2-implement-acceptance-only.md` の本文に、`@design-deviation-verifier` か `@attestation-verifier` を呼べなかったとき、呼べなかった役と確かめられなかった事項を `unverified` に書いて進む手順を述べる文を残す。
  - `prompts/ticket-v2-self-review.md` の本文に、Codex のレビューを `claude-harness-run` で起動できなかったとき、`codex_review` を `failed` にし、`unverified` に 1 件書いて進む（`outcome` を `incomplete` にしない）手順を述べる文を残す。
  - システムの資材の `code-reviewer`・`design-reviewer` の定義の本文に、呼び出し元が渡した受入基準と試験の対応表を確かめる手順を述べる文を書く。
  - システムの資材の `code-reviewer`・`design-reviewer` の定義の本文に、差分の E2E のテストのコードをレビューする手順を述べる文を書く。
- 文書を直す。
  - 設計書（`docs/architecture.md`）に、サブエージェントの定義の置き場と解決の順・`@名前` の拾い方・`--agents` での渡し方（続きの起動でも渡す）・検査の知らせ・ハッシュの材料を書く。
  - 用語集（`docs/glossary.md`）に、「サブエージェントの定義」「`@名前` の指定」「知らせ（検査）」を足す。
  - `docs/features/ticket-v2.md` の、「C-83 へ回す」とした箇所（概要・実装のステップ・やらないこと・クリティカル設計決定「この区切りの範囲」）と区切りの表の S2 の行に、この仕様（`docs/features/` に置くこの文書）への参照を足し、S2 の出荷条件の「別の仕様で決める」をこの仕様の受入基準へ差し替える。①の受入基準の行（プラグインの名前で書いた行）は、①の時点の記録として変えずに残し、②で名前が変わったことを注記する。
  - `docs/features/flow-customization.md` の、`agents/` を「控え」「実行・検査・ハッシュに使わない（#1826 の②で扱う）」とした箇所に、この仕様で実行・検査・ハッシュに使うようになったことを注記する。
  - `internal/flow/README.md`（フローの書き方の手引き）の「複製の手順」の「知っておくこと」の 2 行（`agents/` は実行に使わない・ハッシュに入らない）を、この仕様の振る舞いに書き換え、サブエージェントの定義の置き方・`@名前` の書き方・差し替えと追加の手順・レビュアーの構成の変え方の節を足す。

## 非機能要件

- `@名前` を持たないフロー（いまの組み込みのフローのすべてと、`@名前` を書いていないワークスペースの定義）の起動の引数・`content_sha256`・検査の結果は変わらない。
- 本番の依存を増やさない（frontmatter の YAML の読み取りは、`gopkg.in/yaml.v3` を使ってよい `internal/flow/workflow` に置く）。
- `internal/flow` の import の向きの規約（`CLAUDE.md`）を守る。拾い方と定義の読み取りは `internal/flow/workflow`、起動の引数は `internal/flow/engine`、資材は `internal/flow/assets`、解決・写し・複製・ハッシュ・検査の出力は `internal/flow` の直下。
- macOS と Linux の両方で受入基準が成り立つ（`--agents` の長さの上限は、より厳しい Linux の 1 引数の上限に合わせる）。
- 受入基準の試験は、本物の `claude` を呼ばずに（いまの偽の `claude` と同じ形で、起動の引数を記録して）確かめる。実物の `claude` で確かめることは `make agents-real` で行い、S1 の出荷条件にする（実装の中で 1 回実行してよい。通らなければオーナーへ上げる）。

## 基本設計

- **定義の型**: `internal/flow/workflow` に、サブエージェントの定義（`Name`・`Description`・`Prompt`・`Tools`・`DisallowedTools`・`Model`・`Effort`・渡さない鍵の一覧）の読み取りを置く。frontmatter は `---` の行で囲んだ先頭の YAML。
- **拾い方**: `internal/flow/workflow` に、指示文の本文から `@名前` の集まり（名前と行）を返す関数を置く。フェンスとインラインのコードを除いてから、機能要件の規則で拾う。検査（`validate`）と、実行のフォルダの写しを作るとき（`internal/flow/definition.go` の `stageDefinition`）・エンジンの起動のときに、同じ関数を使う。読み込んだ `llm` のステップに、拾った名前の一覧を持たせる（Codex のステップは空）。
- **解決と写し**: `internal/flow/definition.go` に、指示文の `locatePrompt` と同じ形の定義の探し方（置き方ごとの解決の順）を足し、写し（`definition/agents/<名前>.md`）に入れる。システムの定義の実行も、システムの `agents/` から写しへ入れる。走っている実行の写しの照合（`verifyDefinitionCopy`）の範囲は変えない。
- **起動**: `internal/flow/engine/llm.go` の `launchLLM` で、`--session-id`／`--resume` の後に `--agents <JSON>` を足す（拾った名前のうち写しに定義のあるもの。名前の昇順でキーを並べ、同じ定義からは同じバイト列を作る）。起動の記録（`StepStarted.Argv`）には、いまと同じく引数がそのまま残る。起動の前に、渡す定義を検査と同じ関数で確かめ、壊れた定義（写しづくりで残した「普通のファイルでない」の条件を含む）があれば起動せずに `step_error` にする。
- **検査の出力**: `checkDefinition` に `Notices []checkProblem`（`json:"notices"`）を足す。`flow show` の `check` には足さない（読み取りの口の形は変えない）。
- **ハッシュ**: `internal/flow/content_hash.go` の `definitionFiles` で、ステップの拾った名前のうち写しに定義のあるものを `agents/<名前>.md` で足す。
- **`ticket-v2.yaml`**: `self-review` の `with` から `reviewers`・`verifier` を外す。ほかは変えない。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | サブエージェントの定義の置き場と解決の順・`@名前` の拾い方・`claude --agents` で渡す仕組み（続きの起動でも渡す）・検査の知らせと誤り・壊れた定義での `step_error`・複製の口とハッシュ・5 つの定義の移設・`ticket-v2` のレビューと実装のステップの指示文の直し・文書 | 30 | この仕様の受入基準をすべて満たし、`make gate` が通る。`make agents-real` の 4 つの確かめが通る（実装の中で実装エージェントが 1 回実行する。通らなければ結果を添えてオーナーへ上げ、設計を決め直す） |
| S2 | 定義の誤りの親切な知らせ（直し方の案内）と、定義の無い `@名前` を誤りへ上げること | 5 | 友人に使ってもらう前の区切りで、別の仕様で決める |

Codex のレビューを並べて呼ぶ部分を、プラグインのコマンドに頼らない形へ移すことは、この仕様の区切りに置かない（移す順の ③＝C-84 で扱う）。

実装対象: S1

## やらないこと

- Codex 主体・混合のフロー（`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review`）のレビュー（独立の確かめのステップ）の変更。オーナーの決定で、いまのまま残すため。Codex のステップの指示文の `@名前` も拾わない（Codex へ定義を渡す口が無いため）。
- いまの標準（`ticket`・`ticket-light` とその派生）のレビューのステップと、`agent:`（`--agent`）でプラグインのエージェントを起動する仕組みの変更。過去のバージョンとして、そのまま残す決定のため。
- 定義の無い `@名前` を誤りにして止めること。計画のレビューの後のオーナーの決定（2026-12-10）で、当面は知らせにするため（要求の文書の「誤りにする」より新しい決定）。
- 定義の誤りの親切な知らせ（直し方の案内）と雛形の充実。当面の利用者はオーナーだけで、友人に使ってもらう前の区切りで行う決定のため。
- E2E のステップの中身（`claude-harness:create-e2e` の呼び出し）・品質チェックと CI 待ちのスクリプトの移設。移す順の ③ で行うため。
- `ticket-v2` のレビューのステップが Codex のレビューを並べて呼ぶ部分（`claude-harness-run` の `collect-review-diff`・`codex-review-runner`・`cleanup-review-diff`）を、プラグインのコマンドに頼らない形へ移すこと。スクリプトの移設として、移す順の ③（C-84）でほかのスクリプトと一緒に移す決定のため。`prompts/ticket-v2-self-review.md` の `claude-harness-run` への参照は、この区切りでは残る。
- レビュー対応（`respond`）・マージの移設。移す順の ④ で行うため。
- 仕様の下書きの役とスキルの移設。移す順の ⑤ で行うため。
- 戻る回数の上限と、レビューの結果の値（`findings`・`clean`・`incomplete`）の仕組みの作り直し。この区切りは定義の渡し方と役の移設に絞るため。
- サブエージェントを役ごとに別のセッションで起動すること。オーナーの決定で、セッションの中から呼ぶ形のまま移すため。
- `flow show`（読み取りの口）の出力に `@名前` の定義を足すこと。この区切りでは検査と実行に絞り、読み取りの口の形を変えないため。
- 外側の流れ（受付・試作・計画・完了の検証）・画面・実績の評価（#1254）・ベンチマーク（#1453）。範囲外の決定のため。
- claude-harness の変更。保守だけにする決定のため。

## クリティカル設計決定

### サブエージェントの定義の置き場と、差し替え・追加の決まり

- **採用案**: システムの定義は `internal/flow/assets/files/workflows/agents/<名前>.md`。ワークスペースは、ファイルの形のフローなら共有の `.flywheel/flows/agents/` を先にシステムへ落ち、フォルダーの形のフローなら `<フロー>/agents/` だけを使い、システムへ落ちない。組み込みのフローはシステムの定義だけを使う。ワークスペースの同じ名前の定義がシステムの定義に優先し、システムに無い名前も置ける。
- **理由**: 要求の文書の「定義は flywheel が持ち、利用者が差し替え・追加できる」を満たす。指示文の探し方（`locatePrompt`）と同じ順にそろえると、利用者が覚える決まりが 1 つで済む。フォルダーの形で落ちないのは、ベース（C-92）が指示文で決めた「複製と元が同じファイルを指さない」と同じ理由。ベースは複製のフォルダーへ `agents/` を写す口を既に作っており、それを実行に使うのは #1826 の②と決めている。
- **代替案**: (1) フォルダーの形でもシステムへ落ちる — 複製した後にシステムの定義が変わると、複製の振る舞いが黙って変わる（「複製は自動では変わらない」決定に反する）。(2) 定義の置き場をフローごとにせず、ワークスペースに 1 か所だけ置く — フローごとに観点を変えられない。
- **影響範囲**: `internal/flow/assets`・`internal/flow/definition.go`・`internal/flow/copy.go`・ワークスペースの置き場の検査。

### 共有の `agents/` がシンボリックリンクなら、`prompts/` と同じく誤りにする

- **採用案**: 共有の `.flywheel/flows/agents/` がシンボリックリンクのとき、`flywheel flow check` は、ファイルの形の各定義の `problems` にその置き場がシンボリックリンクである旨を載せ、`ok` を偽に、終了コードを 0 でない値にする。そのワークスペースの定義で実行を始めようとしても失敗し、実行は作られない。いまの `prompts/` がシンボリックリンクのときと同じ（`forbiddenDirProblems` に `agents/` を足す）。
- **理由**: サブエージェントの定義は、指示文と同じく起動のときにセッションへ渡る中身で、置き場の外のファイルを指せると、Git の履歴に残らない中身で動いてしまう（`msgSymlink` の理由と同じ）。`prompts/` と同じ扱いにすると、利用者が覚える決まりが 1 つで済み、検査の口と期待の結果が試験で確かめられる。
- **代替案**: (1) シンボリックリンクの先を読む — 置き場の外のファイルが定義になり、ハッシュの材料と実際の中身の出どころが分からなくなる。(2) 知らせにとどめて進む — 定義が置き場の外から来ることを止められない。
- **影響範囲**: `internal/flow/definition.go`（`forbiddenDirProblems`）・`internal/flow/check.go`（出力は既存の `problems`・`ok` のまま）。
- **決めた元**: これまでの問いと答え 2-2

### 定義の渡し方: 起動のたびに `claude --agents` で渡す

- **採用案**: エンジンが、ステップを起動するたびに（新しい会話も `--resume` の続きも）、実行のフォルダの写しの定義から `--agents <JSON>` を作って渡す。続きの会話に前の起動の定義が残ることに頼らない。値の長さが 131072 バイト以上なら起動しない。
- **理由**: オーナーの決定で、定義は起動のときにセッションへ渡す（`claude --agents`）。続きのセッションで定義が渡るかを確かめる決定があり、毎回渡せば、続きの会話の中で定義が残るかどうか（claude の内部の振る舞い）に頼らずに済む。いまの `launchLLM` は起動のたびに引数を組み立て直すので、同じ所に足せる。写しから読むので、実行の途中のワークスペースの書き換えは効かない（指示文と同じ）。131072 バイトは Linux の 1 つの引数の上限で、超えると起動そのものが失敗するため、先に分かる形で止める。
- **代替案**: (1) 作業ツリーの `.claude/agents/` に定義を書き出す — 作業ツリーを変え、PR に混ざるおそれがある（`read_only` の確かめとも衝突する）。(2) 新しい会話のときだけ渡す — 続きの会話で定義が残るかが claude の内部の振る舞いに頼ることになる。
- **影響範囲**: `internal/flow/engine/llm.go`（外部連携: claude の CLI）。起動の記録（`StepStarted.Argv`）に定義の JSON が載る。定義は秘密情報を含まない前提（利用者が書く定義に秘密を書かないことを手引きに書く）。
- **確証**: オーナーの実測（2026-12-13・Claude Code 2.1.337・対話のセッション）で、`claude -p --agents` で渡したサブエージェントを呼べること、`--resume` と `--agents` を一緒に渡すと続きの会話でも呼べること、`--resume` で `--agents` を渡さないと呼べないこと（定義は会話に残らず、毎回渡す設計が要る）、`tools`・`model` の欄が拒まれないことを確かめた。指示文の `@名前` が文字のまま届くことと、`effort` の欄は未確認で、`make agents-real` で確かめる。
- **決めた元**: オーナーの添え書き 1

### 渡す欄を決まった一覧に絞る

- **採用案**: `--agents` の値へ写すのは `description`・`prompt`（本文）・`tools`・`disallowedTools`・`model`・`effort` だけ。ほかの frontmatter の鍵（`skills` など）は渡さず、検査の知らせに出す。
- **理由**: 利用者が書いた未知の鍵をそのまま渡すと、claude の CLI がその鍵をどう扱うか（拒むか・黙って捨てるか）に振る舞いが頼る。サブエージェントの定義にはスキルという単位を使わない決定なので、`skills` は渡さない（スキルを渡すのはステップの主役だけ。`docs/features/flow-skills.md`）。渡さないことは知らせで利用者に見える。
- **代替案**: frontmatter の鍵を全部そのまま渡す — claude の CLI の版によって起動が拒まれるおそれがあり、検査で前もって分からない。
- **影響範囲**: `internal/flow/workflow`（定義の読み取り）・`internal/flow/engine`。

### `@名前` の拾い方

- **採用案**: Claude のステップの指示文のファイルの本文だけから拾う。フェンスのコードブロックとインラインのコードの中は拾わない。`@` の直前が行頭か、ASCII の英数字・`.`・`_`・`%`・`+`・`-`・`/`・`@` 以外の文字で、直後が名前の規則に合う語だけを拾い、語の直後が英数字・`_`・`@`、または `.` と英数字なら拾わない。検査と実行で同じ関数を使う。
- **理由**: オーナーの決定で、メールアドレスやコード例を拾わない形にする。メールアドレスは `@` の直前が英数字か `.` などになる。コード例・コマンドの例（`リポジトリ@ref` など）は、組み込みの指示文ではインラインのコードかフェンスの中に書いている。拾う範囲を指示文の本文に限ると、実行のデータ（`with` の値）に偶然 `@` が入っても渡す定義が変わらない。
- **代替案**: (1) `@agent-名前` のように前置きを付ける — 書き方が長くなり、オーナーの決めた「`@名前`」と違う。(2) 定義を `with` や定義の YAML の鍵（`agents: [...]`）で並べる — 「ステップで使うサブエージェントは @ から決まる」決定に反する。
- **影響範囲**: `internal/flow/workflow`。

### 定義の無い `@名前` は知らせにして止めない

- **採用案**: 定義の無い `@名前` は、`flywheel flow check` の `notices` に出し、`ok` と終了コードを変えない。実行ではステップを起動し、その名前を `--agents` に入れず、標準エラーに知らせを出す。定義の中身の誤り（frontmatter が読めない・`name` がファイル名と違う・`description` が無い・長さの上限を超える）は、定義を渡せないので誤りにする。
- **理由**: 計画のレビューの後のオーナーの決定（2026-12-10）で、定義が無い `@` は当面「知らせ」とし、誤りにして止めない（要求の文書の「誤りにする」より新しい決定）。拾い方の誤検出（文中の `@` を名前と読んでしまう）があっても、フローが止まらない。
- **代替案**: 誤りにして止める — 要求の文書の元の形。オーナーの新しい決定に反するので、後の区切り（S2）に回す。
- **影響範囲**: `internal/flow/check.go`（`flywheel flow check --json` の出力に `notices` の欄が増える。core が検査の出力を読む口は `ok`・`problems` を使っており、欄の追加は後方互換）・`internal/flow/engine`。

### 壊れた定義は、実行でもそのステップを起動せずに止める

- **採用案**: `@名前` が指す定義が、frontmatter が YAML として読めない・`name` がファイルの名前と違う・`description` が無いか空・普通のファイルでない、のどれかに当たると、検査を通さずに始めた実行でも、そのステップを起動せずに失敗（`step_error`）にし、理由に定義の名前と当たった条件を書く。検査で誤りになるものは、実行でも止まる。実行の開始（写しづくり）は止めず、その定義を指すステップの起動のときに止める。
- **理由**: 壊れた定義は `--agents` の値を作れない。定義を落として起動すると、指示文が呼ぶサブエージェントが無いまま進み、レビューや確かめの役が黙って抜ける。検査と実行の振る舞いをそろえると、実装者によって振る舞いが変わらない。
- **代替案**: (1) 壊れた定義を `--agents` から外して起動し、知らせだけ出す（定義の無い `@名前` と同じ扱い） — 役が黙って抜ける。(2) 実行の開始（写しづくり）で止める（指示文の誤りと同じ扱い） — 定義を指さないステップまで動かなくなる。
- **影響範囲**: `internal/flow/definition.go`（写しづくりで壊れた定義の条件を残す）・`internal/flow/engine/llm.go`（起動の前の確かめと `step_error` の理由）・`internal/flow/workflow`（検査と共有の確かめの関数）。
- **決めた元**: これまでの問いと答え 1-2

### 実物の claude での確かめ（`make agents-real`）を出荷条件にする

- **採用案**: `make agents-real` の 4 つの確かめ（`--agents` で渡したサブエージェントを呼べる・`--resume` の続きでも呼べる・指示文の `@名前` が文字のまま届く・`tools`・`model`・`effort` の欄で起動が拒まれない）が通ることを S1 の出荷条件に残す。認証と費用が要るので `make check`・`make gate` には入れない。実装の中で、実装エージェントが 1 回実行してよい（認証と費用を許す）。通らなかったときは、その結果を添えてオーナーへ上げ、設計を決め直す。
- **理由**: 渡し方の前提（受ける欄・続きの会話での振る舞い）は claude の CLI の外部の振る舞いで、偽の `claude` の試験では確かめられない。オーナーの実測で 2 点が未確認（`@名前` が文字のまま届くか・`effort` の欄）のまま残っている。
- **代替案**: (1) 出荷条件から外し、オーナーが後で確かめる — 前提が外れたまま出荷するおそれがある。(2) `make gate` に入れる — 認証と費用が毎回要る。
- **影響範囲**: `Makefile`（`agents-real` の口）・実物の claude で確かめる試験のファイル。
- **決めた元**: これまでの問いと答え 1-3・オーナーの添え書き 1

### レビュアーの構成は、指示文の `@名前` で決める

- **採用案**: `ticket-v2` の `self-review` の `with` から `reviewers`・`verifier` を外し、レビュアーと疑う役は指示文の `@code-reviewer`・`@design-reviewer`・`@finding-verifier` で決める。構成を変えるには、複製して指示文の `@名前` を書き換えるか、`agents/` の定義を差し替える。
- **理由**: 「ステップで使うサブエージェントは @ から決まり、flywheel はその定義だけを渡す」決定に合わせる。`with` に名前を残すと、`with` の名前と指示文の `@` が食い違ったとき、渡っていない定義を呼ぶ指示になる。
- **代替案**: (1) `with` の文字列の値の `@名前` も拾う — 拾う範囲が実行のデータへ広がり、検査の時点で値が決まらない（`$steps` の参照など）。(2) `with` の名前を残し、指示文はそれを読むだけ — `@` の決定と食い違う。
- **影響範囲**: `ticket-v2.yaml`・`prompts/ticket-v2-self-review.md`。いまの `ticket` などの `reviewers`・`verifier` は変えない。

### 実装のステップが呼ぶ懐疑的な確かめの役も、この区切りで移す

- **採用案**: `design-deviation-verifier`・`attestation-verifier` も、レビュー役と一緒にシステムの定義へ移し、`ticket-v2-implement*.md` から `@名前` で呼ぶ。
- **理由**: ①の仕様（`docs/features/ticket-v2.md`）が「C-83 で、プラグインの名前の呼び出しを置き換える」としている。仕組みを作る区切りで一緒に置き換えると、`ticket-v2` の Claude のステップからプラグインのサブエージェントの名前が無くなり、プラグインが読み込まれていない環境でも確かめの役を呼べる。
- **代替案**: レビュー役だけを移し、2 つは後の区切りへ回す — 同じ仕組みで済む作業を分けることになり、①の仕様の記述とも食い違う。
- **影響範囲**: `prompts/ticket-v2-implement.md`・`prompts/ticket-v2-implement-acceptance-only.md`・システムの `agents/`。

### ハッシュに入れる範囲

- **採用案**: `content_sha256` に、`@名前` で指して実行に使う定義を `agents/<名前>.md` で入れる。`agent:` が指すプラグインの定義は入れない。`@名前` を持たないフローの値は変わらない。
- **理由**: ベース（C-92）の決定で、サブエージェントの定義をハッシュに入れるのは #1826 の②。flywheel が持って渡す定義は、フローの版の中身なので入れる。プラグインの定義を入れると、いまの標準 `ticket` などのハッシュが変わり、実績の比べ（#1254）で過去の実行と別の版に見える。
- **代替案**: プラグインの定義も入れる — 過去の実行のハッシュとつながらなくなる。
- **影響範囲**: `internal/flow/content_hash.go`。

### Codex のレビューを並べて呼ぶ部分の移し方

- **採用案**: この区切りでは、`ticket-v2` のレビューのステップが Codex のレビューを並べて呼ぶ部分を `claude-harness-run`（`collect-review-diff`・`codex-review-runner`・`cleanup-review-diff`）のまま残す。移す順の ③（スクリプトの移設。C-84）で、ほかのスクリプトと一緒に flywheel のシステムのスクリプトへ移す。呼べないときは、いまと同じく `codex_review: failed` と `unverified` に記録して進む。このための後続の区切りは置かない。要求の文書の②の完了条件のうち「Codex のレビューをプラグインのコマンドに頼らない形にする」と「`claude-harness-run` への参照が無い」は、③へ回したものとして読む。
- **理由**: 要求の文書がスクリプトの移設を ③ にまとめている。この区切りを、サブエージェントの定義と `@名前` に絞れる。③（C-84）は待ちを解いて並べて進めている。
- **代替案**: (1) Codex のレビューを `ticket-v2` の独立した Codex のステップに切り出す — 並べて走らなくなり、並びと遷移が変わる。(2) 3 つのコマンドの中身をこの区切りでシステムのスクリプトへ写す — ③ の一部を先に行うことになり、触るファイルが増える。
- **影響範囲**: `prompts/ticket-v2-self-review.md` の手順 4（この区切りでは変えない）。外部連携（Codex の CLI・claude-harness のプラグインのコマンド）は、いまのまま。
- **決めた元**: これまでの問いと答え 1-1・オーナーの添え書き 1

### DB スキーマ・実行の記録・秘密情報

- ストア（SQLite）のスキーマは変えない。実行の記録（`.flywheel/flow/runs/<実行の識別>/` の追記ファイル）の形も変えない（定義は実行のフォルダの定義の写しに入り、起動の引数の記録に `--agents` の値が載るだけ）。
- サブエージェントの定義は、指示文と同じく秘密情報を持たない前提で、起動の引数（プロセスの一覧から見える）と実行の記録に載る。秘密を定義に書かないことを手引きに書く。
