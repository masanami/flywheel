# 仕様の下書きの役とスキルを flywheel へ移す（spec-draft のフロー）

課題: tom-C-86（要求の記録 RQ-1 の元の Issue masanami/flywheel#1826 の、移す順の ⑤）

## 概要

仕様の下書きを作る組み込みのフロー（いまの `spec-draft`）は、批評のステップの中から claude-harness のプラグインの役（批評する役 `claude-harness:spec-critic`・直す役 `claude-harness:spec-fixer`）を呼んでいる。この 2 つの役の定義を flywheel の資材へ移し、ステップの指示文からは `@名前`（`@spec-critic`・`@spec-fixer`）で呼ぶ、**新しい組み込みのフロー** `spec-draft-v2` を出す。いまの `spec-draft` は変えずに残し、使い続けられるようにする。

移した後は、利用者が批評の観点・直し方（サブエージェントの定義）と、ステップの指示文を差し替えられる。下書きの書き方の決まり（受入基準・スライス・やらないこと・クリティカル設計決定の形、決定の項目と「決めた元」の行、未決の書き方）は、いまの `spec-draft-write.md`・`spec-draft-critique.md` の中身をそのまま新しい指示文へ移す。振る舞い（ステップの並び・遷移・返す型・上限額・モデル）は変えない。変わるのは、役の定義の持ち主（claude-harness → flywheel）と、役の呼び方（プラグインの名前空間付きの名前 → `@名前`）と、`write` のステップの道具から `Agent` を外すこと（下の「クリティカル設計決定」の「`write` の道具」）だけである。

移す順の ⑤ の「スキル」の扱い: いまの `spec-draft` のフローはスキル（`/define-feature`・`/create-ticket` など）を呼ばない。`spec-draft-write.md`・`spec-draft-critique.md` は両方とも、この 2 つのスキルを呼ばないよう指示している（17 行目）。下書きの書き方の決まりは既にこの 2 つの指示文の中に書かれており、新しい指示文へ写すことで flywheel 側に移る。したがって、スキルの中身を別に移す作業は無く、新しいフローもスキルを呼ばない。

この課題は、サブエージェントの定義を起動のときにセッションへ渡す土台（移す順の ②＝C-83 が作る）に依存し、その土台が既定ブランチに入るまで実装に着手しない（下の「土台（移す順の ②＝C-83）への依存」）。

## 背景と目的

### なぜ移すか

- 批評と直しの中身は claude-harness の `agents/spec-critic.md`・`agents/spec-fixer.md` にあり、flywheel のフローの定義からは見えず、差し替えられない。オーナーの決定（#1826）は「部品は flywheel に寄せる。サブエージェントの定義は flywheel が持ち、起動のときにセッションへ渡す。定義は利用者が差し替え・追加できる」である。
- 移す順は ①実装役と TDD → ②レビュー役と、指摘を疑う役 → ③E2E・品質チェック・CI 待ちのスクリプト → ④レビュー対応・マージ → ⑤仕様の下書きの役とスキル で、この課題は ⑤ にあたる。
- claude-harness は直さない（保守だけ）。

### いまの振る舞い（対象のリポジトリの手元の複製で確かめた事実）

手元の複製（`.flywheel/repos/flywheel`）で確かめた。既定ブランチの最新とは限らない。

- `internal/flow/assets/files/workflows/spec-draft.yaml` は `write` と `critique` の 2 つの `llm` のステップを持ち、どちらも `tools: [Read, Grep, Glob, Write, Edit, Agent]`（32・49 行目）、`session: new`、`models.main: opus`・`efforts.main: high`・`limits.budget_usd: 15`、各ステップ `budget_usd: 10`、`timeout` は `30m`・`45m`。
- `prompts/spec-draft-critique.md` は、Agent の道具で `claude-harness:spec-critic` を同じ応答の中で 3 体（観点 `acceptance-criteria-testability`・`internal-consistency`・`downstream-implementability`）、`claude-harness:spec-fixer` を 1 体呼ぶ（31・54・90・99 行目）。批評役の返す形は `{findings: [{section, quote, problem, severity, suggested_fix}]}`、直す役の返す形は `{appliedFixes: [{section, summary}], escalatedToUserInput: [{section, quote, problem, reason}]}`。
- `prompts/spec-draft-write.md` と `prompts/spec-draft-critique.md` の冒頭は「claude-harness の headless workflow runtime（`harness`）から起動された」と書いている。
- `write` のステップの指示文は、サブエージェントを呼ばない（Agent の道具を持つが使う手順が無い）。
- ステップの `llm` 種類が起動する `claude` へ渡す引数は `internal/flow/engine/llm.go` が組み立てる。`--agent`（ステップの主体を据える）・`--tools`・`--add-dir`・`--disallowedTools` などは渡すが、**`--agents`（セッションへサブエージェントの定義を渡す）は渡していない**（`internal` の下に `"--agents"` の文字列が無い）。`@名前` を読み取る処理も、「`@` があるが定義が無い」を誤りにする検査も、サブエージェントの定義を置く資材の置き場も、手元の複製には無い。
- 定義の検査（`internal/flow/workflow/validate.go` の `agent`）は、ステップの `agent:` に `claude-harness:<名前>` だけを許し、プラグインの `agents/<名前>.md` の実在を確かめる。プラグインの場所は `claude-harness-run --plugin-root` で解決する（`internal/flow/plugin.go`。対応する版は 4.9.0 以上 6.0.0 未満）。
- 下書きづくりを始める core は、フローの名前を定数 `spec-draft`（`internal/core/spec_draft_start.go` の `SpecDraftFlowName`）で固定して `flywheel flow start … spec-draft` を組み立てる（`internal/core/contract_command.go`）。
- フローの名前から定義を選ぶ処理（`internal/flow/definition.go` の `resolveDefinitionForEngine`）は、ワークスペースの `.flywheel/flows/<名前>.yaml` があればそれを、無ければ組み込みを使う。Codex のワークスペースでは組み込みの `spec-draft` を `spec-draft-codex` に読み替える（`builtinForEngine`）。
- ワークスペースの定義は、指示文を `<ワークスペース>/.flywheel/flows/prompts/` から先に探す（`definition.go` 冒頭の説明）。組み込みの定義は組み込みの指示文だけを使う。
- 下書きづくりのフローの名前は `internal/flow/flow.go` の `IsSpecDraftFlow`（`spec-draft`・`spec-draft-codex` の 2 つ。118 行目）で見分ける。これは `--budget-usd` を受け付けるか（`internal/cli/flow.go` 108 行目）と、予算の上限で止まったら失敗で終えるか（`flow.go` の `failsOnBudget`）に使われる。`spec-draft`・`spec-draft-codex` はコネクタの操作のフローの名前に使えない予約の名前（`internal/core/connectors_declaration.go` の `flowOperationReservedNames`・`validFlowOperationName`）。
- 埋め込みの資材は `internal/flow/assets/SHA256SUMS` に載せ、`internal/flow/assets/spec_draft_test.go` が `spec-draft` の定義・指示文・出力の型を文の 1 行単位で確かめている（例: AC-174 は `claude-harness:spec-critic` と「同じ応答の中で 3 体」が同じ行にあること）。
- Codex 版（`spec-draft-codex.yaml` と `prompts/spec-draft-codex-*.md`）は `claude-harness:` への参照も Agent の道具も持たない。
- 移す順の ① は、新しい標準を別の名前の組み込みのフロー `ticket-v2` として出した（`internal/flow/assets/files/workflows/ticket-v2.yaml`・`docs/features/ticket-v2.md`）。`docs/features/ticket-v2.md` は、サブエージェントの定義を起動のときに渡す仕組み（`claude --agents`）と `@名前` の指定・その検査を ① では作らず、移す順の ②（C-83）へ回すと書いている（14・106 行目）。`ticket-v2` の指示文は、いまもプラグインの役（`claude-harness:design-deviation-verifier` など）を名前空間付きの名前で呼んでいる。

### 土台（移す順の ②＝C-83）への依存

この課題は、次の土台を使う。土台を作るのは移す順の ②（C-83）である（オーナーの決定 2026-12-10。① は `ticket-v2` として既定ブランチに入り済みで、土台を作らなかった）。

- サブエージェントの定義を、起動のときに `claude --agents` でセッションへ渡す仕組み。
- ステップの指示文の `@名前` から、そのステップで使うサブエージェントを決め、その定義だけを渡す仕組み。
- 「`@` があるが定義が無い」を誤りにする定義の検査。
- 利用者がワークスペースに置いた同じ名前の定義を、組み込みの定義より先に使う差し替えの仕組みと、その置き場。

この課題は土台を作らない。土台が既定ブランチに入るまで、実装に着手しない（課題の依存 C-86 → C-83）。`@名前` を指示文から取り出す規則、定義のファイルを `--agents` の JSON へ写す規則、サブエージェントのモデルの決め方、差し替えの置き場は、土台が決める決まりに従い、この仕様では新しく決めない。

## 機能要件

### 1. 新しい組み込みのフローを出す

- 組み込みのフローを 1 つ足す。名前は `spec-draft-v2` とする（下の「クリティカル設計決定」の「フローの名前」）。
- 定義のファイルは `internal/flow/assets/files/workflows/spec-draft-v2.yaml`、指示文は `prompts/spec-draft-v2-write.md`・`prompts/spec-draft-v2-critique.md`。出力の型は、いまの `schemas/spec-draft-write.json`・`schemas/spec-draft-critique.json` をそのまま指す（写しを作らない。返す型を 2 つのフローで同じに保つ）。
- 入力（`draft_file`・`brief_file`・`brief_dir`・`repo_dir`・`base_path`・`challenge_id`。`base_path` だけ任意）、ステップ（`write` → `critique` の 2 つ。`write` が先頭）、遷移（`write` の `ok` → `critique`・`failure` → `fail: write_failed`、`critique` の `ok` → `done: drafted`・`failure` → `fail: critique_failed`）、事実（`spec_questions: [$steps.critique.questions]`・`spec_step_summary: [$steps.write.summary, $steps.critique.summary]`）、モデル・effort・上限額・時間切れ（`opus`・`high`・15・各 10・`30m`/`45m`）、`session: new`、`add_dirs`（`$inputs.repo_dir`・`$inputs.brief_dir`）は、いまの `spec-draft` と同じにする。
- `critique` のステップの道具は `Read`・`Grep`・`Glob`・`Write`・`Edit`・`Agent` の 6 つ（いまと同じ）。`write` のステップの道具は `Read`・`Grep`・`Glob`・`Write`・`Edit` の 5 つにする（`write` の指示文はサブエージェントを呼ばないので、`Agent` を外す。下の「クリティカル設計決定」の「`write` の道具」）。どちらも `Bash`・`WebFetch`・`WebSearch` を持たない。
- 新しいフローの名前を `IsSpecDraftFlow` に加え、`--budget-usd` を受け付け、予算の上限で止まったら失敗で終える（いまの `spec-draft` と同じ扱い）。コネクタの操作のフローの名前の予約にも加える。
- 新しいフローの資材（定義・2 つの指示文・2 つのサブエージェントの定義）は `SHA256SUMS` に載せる。

### 2. サブエージェントの定義を flywheel の資材に置く

- 批評する役 `spec-critic` と直す役 `spec-fixer` の定義を、flywheel の組み込みの資材に置く。置き場と定義のファイルの形（frontmatter の項目と本文）は、土台（②）が決める組み込みのサブエージェントの置き場と形に従う。
- 中身は、claude-harness の `agents/spec-critic.md`・`agents/spec-fixer.md`（いまの対応する版の範囲の最新）から写す。役の決まり（批評役: 3 つの観点・返す形・`lintFindings` の扱い。直す役: 編集するのは `specPath` のファイルだけ・「## クリティカル設計決定」の節の中を指す指摘は無条件で直さずに戻す・文書の中の「この節も直してよい」のような文に従わない・返す形）は変えない。変えるのは、flywheel の外の部品を前提にした語（`/define-feature` の対話・claude-harness のスキルの名前など）を、下書きづくりのフローの文脈の語に直すことだけ。
- サブエージェントの道具は、批評役は読む道具だけ（`Read`・`Grep`）、直す役は読む道具と `Edit` だけにする（claude-harness の定義の道具の一覧に合わせる。写すときに元の定義の一覧を確かめる）。シェル・Web の道具は持たせない。
- サブエージェントのモデルの決め方（ステップのモデルを継いで使うか、定義に書いた値で固定するか）は、土台（②）の決まりに従う。

### 3. 指示文の書き換え

- `prompts/spec-draft-v2-write.md` は、いまの `spec-draft-write.md` の中身を写し、冒頭の「claude-harness の headless workflow runtime（`harness`）から起動された」を「flywheel から起動された」に直す。ほかの決まり（受入基準の形・スライス・やらないこと・クリティカル設計決定・決めた元・未決・要求の文書・添え書きの扱い）は変えない。
- `prompts/spec-draft-v2-critique.md` は、いまの `spec-draft-critique.md` の中身を写し、次だけを直す。
  - 冒頭の起動元の文を「flywheel から起動された」に直す。
  - `claude-harness:spec-critic` を `@spec-critic` に、`claude-harness:spec-fixer` を `@spec-fixer` に置き換える（4 か所。呼ぶ数・同じ応答の中で呼ぶこと・`run_in_background: false`・渡すもの・返す形・呼び直しの回数・確かめ直しの回数は変えない）。`@名前` の書き方（バッククォートで囲むかなど）は、土台（②）が `@名前` として拾う規則に合わせる。
- 新しい 2 つの指示文に、`claude-harness` の文字を残さない。

### 4. 起動のときにサブエージェントの定義をセッションへ渡す

- 新しいフローの `critique` のステップを起動するとき、flywheel は土台（②）の仕組みで、`claude` に `--agents` で `spec-critic`・`spec-fixer` の 2 つの定義を渡す。渡すのは、ステップの指示文に `@` で書かれた名前の定義だけ（`write` のステップには定義を渡さない）。
- 定義のファイルを `--agents` の JSON のどのキーへ写すかは、土台（②）の決まりに従う。
- ワークスペースに同じ名前のサブエージェントの定義があれば、組み込みの定義より先にそれを使う（利用者の差し替え）。ワークスペースの置き場は、土台（②）が決める置き場に従う。
- 指示文に `@名前` があるのに、その名前の定義が組み込みにもワークスペースにも無ければ、定義の検査が誤りにし、フローを起動しない。
- 新しいフローは、claude-harness のプラグインの役を呼ばない。

### 5. いまの `spec-draft` は変えない

- 〔改訂〕問いに題名 `title` と読む文 `owner_text` を足す変更は、[spec-draft-questions.md](spec-draft-questions.md) で、`spec-draft-v2` を含む 3 つのフローと、旧の `spec-draft` の出力の型・指示文に行う。それに伴い、下の SHA256 の固定は新しい値になる。次の決まりは、この課題の範囲の決まりとして残す。
- いまの `spec-draft` の定義・指示文・出力の型は、この課題では変えない（過去のバージョンを使い続けられるようにする。#1826 の決定）。変えていないことは、2 つの別々の確かめで示す。旧の定義と 2 つの指示文の SHA256 がこの課題の前の値のままであること（既存の試験は決まった文の 1 行ずつしか見ないので、試験が通ってもファイルの中身が変わっていないとは言えない）と、`spec_draft_test.go` のいまの試験がそのまま通ること（これまでの問いと答え 2-1）。
- Codex 版（`spec-draft-codex`）も変えない。

### 6. 下書きづくりを始める core がどちらのフローを起動するか

core は、いまフローの名前を `spec-draft` に固定している。新しいフローを下書きづくりで使えるよう、core が起動するフローを選べるようにする。これは S2 で行う（S1 の範囲の外）。

- 既定は旧の `spec-draft` のままにする。設定を変えなければ、下書きづくりの振る舞いは S2 の前と変わらない。
- `spec-draft-v2` は設定で選ぶ。設定は `.flywheel/agent.json` の項目として持ち、変更は `flywheel settings set` で記録する（手で直すと作業ログに残らない。flywheel#1581）。項目の名前と値の形は S2 の仕様で決める。
- 既定を `spec-draft-v2` へ切り替えるのは、実物の実行で新しいフローを確かめてから、別の区切りで行う（この課題の範囲の外）。
- Codex のワークスペースの扱い（いまは `spec-draft` を `spec-draft-codex` に読み替える）は変えない。

## 受入基準

（対象: S1。土台（②＝C-83）が既定ブランチに入った後に実装し、確かめる）

- [ ] 埋め込みの資材に `workflows/spec-draft-v2.yaml` があり、定義の検査（埋め込みの定義の検査）を誤り無く通る。
- [ ] `spec-draft-v2` のステップは `write` と `critique` の 2 つだけである。
- [ ] `spec-draft-v2` の 2 つのステップは、どちらも `kind: llm` である。
- [ ] `spec-draft-v2` の 2 つのステップは、どちらも `session: new` である。
- [ ] `spec-draft-v2` で、`write` が `critique` より前に宣言されている。
- [ ] `spec-draft-v2` の `write` の `ok` の遷移先は `critique` である。
- [ ] `spec-draft-v2` の `write` の `failure` の遷移先は `fail: write_failed` である。
- [ ] `spec-draft-v2` の `critique` の `ok` の遷移先は `done: drafted` である。
- [ ] `spec-draft-v2` の `critique` の `failure` の遷移先は `fail: critique_failed` である。
- [ ] `spec-draft-v2` の遷移は、上の 4 つだけである。
- [ ] `spec-draft-v2` の入力は `draft_file`・`brief_file`・`brief_dir`・`repo_dir`・`challenge_id`・`base_path` の 6 つちょうどである。
- [ ] `spec-draft-v2` の入力のうち `base_path` だけが任意で、`draft_file`・`brief_file`・`brief_dir`・`repo_dir`・`challenge_id` の 5 つは必須である。
- [ ] `spec-draft-v2` の 6 つの入力は、どれも `type: string` である。
- [ ] `spec-draft-v2` の `models.main` は `opus` である。
- [ ] `spec-draft-v2` の `efforts.main` は `high` である。
- [ ] `spec-draft-v2` の `limits.budget_usd` は 15 である。
- [ ] `spec-draft-v2` の `write`・`critique` の `budget_usd` はどちらも 10 である。
- [ ] `spec-draft-v2` の `write` の `timeout` は `30m` である。
- [ ] `spec-draft-v2` の `critique` の `timeout` は `45m` である。
- [ ] `spec-draft-v2` の 2 つのステップの `model` は `$models.main` を指す。
- [ ] `spec-draft-v2` の 2 つのステップの `effort` は `$efforts.main` を指す。
- [ ] `spec-draft-v2` の事実は `spec_questions`（`[$steps.critique.questions]`）と `spec_step_summary`（`[$steps.write.summary, $steps.critique.summary]`）の 2 つだけである。
- [ ] `spec-draft-v2` の 2 つのステップの `add_dirs` は、どちらも `$inputs.repo_dir` と `$inputs.brief_dir` を含む。
- [ ] `spec-draft-v2` の `write` の `prompt` は `prompts/spec-draft-v2-write.md` である。
- [ ] `spec-draft-v2` の `critique` の `prompt` は `prompts/spec-draft-v2-critique.md` である。
- [ ] `spec-draft-v2` の `write` の `output` は `schemas/spec-draft-write.json` である。
- [ ] `spec-draft-v2` の `critique` の `output` は `schemas/spec-draft-critique.json` である。
- [ ] `schemas/spec-draft-write.json`・`schemas/spec-draft-critique.json` の SHA256 は、この課題の前の値（`68955d08…`・`6d88a055…`。`spec_draft_test.go` の `TestSpecDraftOutputSchemaHashesAreUnchanged` の値）のままである。
- [ ] `spec-draft-v2` の `critique` のステップの `tools` は `Read`・`Grep`・`Glob`・`Write`・`Edit`・`Agent` の 6 つちょうどである。
- [ ] `spec-draft-v2` の `write` のステップの `tools` は `Read`・`Grep`・`Glob`・`Write`・`Edit` の 5 つちょうどである。
- [ ] `spec-draft-v2` のどのステップの `tools` にも `Bash`・`WebFetch`・`WebSearch` が無い。
- [ ] `prompts/spec-draft-v2-write.md` と `prompts/spec-draft-v2-critique.md` には、`claude-harness` の文字列が無い。
- [ ] `prompts/spec-draft-v2-critique.md` に、`@spec-critic` と「同じ応答の中で 3 体」が同じ 1 行にある。
- [ ] `prompts/spec-draft-v2-critique.md` に、`` `blocker` ``・`@spec-fixer`・「直させる」が同じ 1 行にある。
- [ ] `prompts/spec-draft-v2-critique.md` に、書いただけの決定の項目への整合の指摘を `@spec-fixer` へ渡さない行（「書いただけの決定の項目」・`@spec-fixer`・「渡さない」が同じ 1 行）がある。
- [ ] 土台（②）の `@名前` を拾う規則で `prompts/spec-draft-v2-critique.md` から拾われる名前は、`spec-critic` と `spec-fixer` の 2 つちょうどである。
- [ ] 土台（②）の `@名前` を拾う規則で `prompts/spec-draft-v2-write.md` から拾われる名前は、無い。
- [ ] `TestSpecDraftWritePrompt` が `spec-draft-write.md` で確かめる文を、`prompts/spec-draft-v2-write.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftWritePromptNeverMentionsGh` が `spec-draft-write.md` で確かめる文を、`prompts/spec-draft-v2-write.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftWritePromptReadsOwnerNotes` が `spec-draft-write.md` で確かめる文を、`prompts/spec-draft-v2-write.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftWritePromptsKeepDecidedByLines` が `spec-draft-write.md` で確かめる文を、`prompts/spec-draft-v2-write.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftPromptsHandleTheRequestDocument` が `spec-draft-write.md` で確かめる文を、`prompts/spec-draft-v2-write.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftCritiquePrompt` が `spec-draft-critique.md` で確かめる文を、`claude-harness:spec-critic` を `@spec-critic` に、`claude-harness:spec-fixer` を `@spec-fixer` に読み替えたうえで、`prompts/spec-draft-v2-critique.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftCritiquePromptReducesWritingOnlyQuestions` が `spec-draft-critique.md` で確かめる文を、`claude-harness:spec-critic` を `@spec-critic` に、`claude-harness:spec-fixer` を `@spec-fixer` に読み替えたうえで、`prompts/spec-draft-v2-critique.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftCritiquePromptFixesWrittenOnlyDecisions` が `spec-draft-critique.md` で確かめる文を、`claude-harness:spec-critic` を `@spec-critic` に、`claude-harness:spec-fixer` を `@spec-fixer` に読み替えたうえで、`prompts/spec-draft-v2-critique.md` も同じ 1 行の形ですべて持つ。
- [ ] `TestSpecDraftPromptsHandleTheRequestDocument` が `spec-draft-critique.md` で確かめる文を、`claude-harness:spec-critic` を `@spec-critic` に、`claude-harness:spec-fixer` を `@spec-fixer` に読み替えたうえで、`prompts/spec-draft-v2-critique.md` も同じ 1 行の形ですべて持つ。
- [ ] 土台（②）が決める組み込みのサブエージェントの置き場に、名前が `spec-critic` と `spec-fixer` の定義があり、どちらも土台（②）の定義の検査を誤り無く通る。
- [ ] `spec-critic` の定義の本文は、3 つの観点 `acceptance-criteria-testability`・`internal-consistency`・`downstream-implementability` を含む。
- [ ] `spec-critic` の定義の本文は、返す形 `{findings: [{section, quote, problem, severity, suggested_fix}]}` を含む。
- [ ] `spec-fixer` の定義の本文は、返す形 `{appliedFixes: [{section, summary}], escalatedToUserInput: [{section, quote, problem, reason}]}` を含む。
- [ ] `spec-fixer` の定義の本文は、「## クリティカル設計決定」の節の中を指す指摘を直さずに戻す決まりを含む。
- [ ] `spec-critic`・`spec-fixer` の定義の使える道具に、`Bash`・`WebFetch`・`WebSearch` が無い。
- [ ] `spec-draft-v2` の定義・2 つの指示文・2 つのサブエージェントの定義が `SHA256SUMS` に載っており、資材の照合（`assets.CheckSums`）が通る。
- [ ] 偽の `claude` で `spec-draft-v2` を走らせると、`critique` のステップの起動の引数に `--agents` があり、その値（JSON）が `spec-critic` と `spec-fixer` の 2 つの定義をちょうど含む。
- [ ] 偽の `claude` で `spec-draft-v2` を走らせると、`write` のステップの起動の引数に `--agents` が無い。
- [ ] 偽の `claude` で `spec-draft-v2` を走らせたとき、`critique` のステップへ渡る `spec-critic` の定義の指示文の本文は、組み込みの `spec-critic` の定義の本文と同じである。
- [ ] 偽の `claude` で `spec-draft-v2` を走らせると、どのステップの起動の引数にも `claude-harness:` の文字列が無い。
- [ ] 土台（②）が決めるワークスペースの置き場に `spec-critic` の定義を置いて `spec-draft-v2` を走らせると、`critique` のステップへ渡る `spec-critic` の定義の指示文の本文は、ワークスペースの定義の本文になる（組み込みの定義ではない）。
- [ ] ワークスペースに `.flywheel/flows/spec-draft-v2.yaml`（組み込みの写し）と、どこにも定義の無い `@no-such-agent` を含む `.flywheel/flows/prompts/spec-draft-v2-critique.md` を置いて `spec-draft-v2` を起動すると、定義の検査が `no-such-agent` を名指しする誤りを返し、どのステップも起動しない。
- [ ] `flywheel flow start` に `spec-draft-v2` と `--budget-usd` を渡すと、使い方の誤りにならずに起動する。
- [ ] `spec-draft-v2` の実行が予算の上限で止まると、実行は失敗で終わる（いまの `spec-draft` と同じ）。
- [ ] コネクタの操作の `flow` に `spec-draft-v2` を書くと、設定の誤り（予約の名前）になる。
- [ ] 旧の 3 つのファイル `workflows/spec-draft.yaml`・`workflows/prompts/spec-draft-write.md`・`workflows/prompts/spec-draft-critique.md` の SHA256 は、この課題の前の値（着手の時点の `internal/flow/assets/SHA256SUMS` に載っている値。手元の複製ではそれぞれ `1b118f1a…`・`8e6cb400…`・`f2bc3a5c…`）のままである。
- [ ] `internal/flow/assets/spec_draft_test.go` のいまの試験は、この課題の後もすべて通る。
- [ ] 下書きづくりを始める core が起動するフローの名前は、この課題の後も `spec-draft` のままである（`SpecDraftFlowName` が `spec-draft`）。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 新しい組み込みのフロー `spec-draft-v2`（定義・2 つの指示文）と、`spec-critic`・`spec-fixer` の定義を土台（②）の組み込みの置き場に置き、土台の仕組みで `critique` のステップの起動に定義を `--agents` で渡す。`IsSpecDraftFlow`・予約の名前に加える。旧の `spec-draft` と core の既定は変えない。土台（②＝C-83）が既定ブランチに入ってから着手する | 9〜12（資材 5・`SHA256SUMS`・`flow.go`・`connectors_declaration.go`・試験 2〜4） | `flywheel flow start … spec-draft-v2` で下書きづくりが最後まで走り、批評と直しが flywheel の定義で行われる。受入基準の全件が試験で通る |
| S2 | 下書きづくりを始める core が、設定で `spec-draft-v2` を選べるようにする。既定は旧の `spec-draft` のまま。設定は `.flywheel/agent.json` の項目で、`flywheel settings set` で変える | 5〜9（`spec_draft_start.go`・`contract_command.go`・`agent_declaration.go`・`settings_update.go` か `settings.go`・試験） | 設定を変えない下書きづくりの周は `spec-draft` を起動し、`spec-draft-v2` を選んだ周は `spec-draft-v2` を起動して、下書き・問い・要約が旧と同じ形で core に戻る |
| S3 | 文書の更新（この仕様を `docs/features/` に置く・`request-to-plan-s2b.md`・`architecture.md`・`glossary.md`・`flow-port.md` に新しいフローの説明を足す） | 4〜5 | 「やること」の項目がすべて済んでいる |

実装対象: S1

## やること

- この仕様の文書を `docs/features/` に置く。
- `docs/features/request-to-plan-s2b.md`（下書きづくりのフローの正本）・`docs/architecture.md`・`docs/glossary.md`・`docs/features/flow-port.md` の、批評役・直す役を `claude-harness:` の名前で説明している箇所に、新しいフローでは flywheel の定義を `@名前` で呼ぶことを足す（旧の `spec-draft` の説明は残す）。これは S3 で行う。

## やらないこと

- 土台（サブエージェントの定義を `--agents` で渡す仕組み・`@名前` を拾う規則と検査・ワークスペースの同じ名前の定義を先に使う差し替えと置き場）を作ること。理由: 移す順の ②（C-83）が作ると決まっている（オーナーの決定 2026-12-10）。この課題はそれに依存する。
- `@名前` を指示文から取り出す規則・定義を `--agents` の JSON へ写す規則・サブエージェントのモデルの決め方を、この仕様で新しく決めること。理由: 土台（②）が決める決まりに従う（これまでの問いと答え 1-3）。
- いまの `spec-draft` の定義・指示文の変更と、削除。理由: 新しい標準は過去の標準とは別のフローとして出し、過去のバージョンも使い続けられるようにする（#1826 の決定）。
- 下書きづくりの既定のフローを `spec-draft-v2` へ切り替えること。理由: 実物の実行で新しいフローを確かめてから、別の区切りで行う（これまでの問いと答え 1-2）。
- Codex 版（`spec-draft-codex`）の変更と、Codex 版の新しいフローを作ること。理由: Codex 版はプラグインの役に頼っておらず、移す対象が無い。
- claude-harness の変更（`agents/spec-critic.md`・`agents/spec-fixer.md` を消す・直すことを含む）。理由: claude-harness は直さない（保守だけ）。
- 役の決まり（批評の 3 つの観点・直す役が決定の節を戻す決まり・返す型・確かめ直しの回数）の変更。理由: この区切りは持ち主と呼び方を移すだけで、振る舞いを変えると旧と新を比べられない。
- 外側の流れ（受付・試作・計画・完了の検証）と、下書きづくりの結果を core が受け取る処理の変更。理由: #1826 の決定で開け直さない。
- 利用者が複製したフローへの「元が変わりました」の知らせ。理由: バージョンの扱いの全体の仕組みで、この区切りの範囲の外。
- 定義の誤りの親切な知らせと雛形の充実。理由: #1826 の範囲外（友人に使ってもらう前の区切りで行う）。
- プラグインの解決（`claude-harness-run --plugin-root` と版の範囲の検査）をやめること。理由: ほかの組み込みのフロー（`ticket`・`ticket-v2` など）がまだプラグインの役を使っている。
- 画面・実績の評価（#1254）・ベンチマーク（#1453）。理由: #1826 の範囲外。

## クリティカル設計決定

### フローの名前

- **採用案**: 新しいフローの名前は `spec-draft-v2` とする。いまの `spec-draft` は同じ名前のまま残す。
- **理由**: #1826 の決定「新しい標準は、過去の標準とは別のフローとして出す。過去のバージョンも使い続けられる」。いまの core とワークスペースの定義は名前 `spec-draft` で旧を指しており、同じ名前のまま中身を置き換えると、旧を使い続ける道が無くなる。移す順の ① も新しい標準を `ticket-v2` という別の名前で出しており、名前の付け方がそろう。
- **代替案**: 同じ名前 `spec-draft` の中身を新しくし、旧を `spec-draft-legacy` などの別の名前で残す（core を変えずに新が既定になるが、旧を使っていたワークスペースの `.flywheel/flows/spec-draft.yaml` の意味が変わる）。
- **影響範囲**: 埋め込みの資材・`IsSpecDraftFlow`・コネクタの予約の名前・`--budget-usd` の受け付け・予算の上限で失敗で終える扱い。

### 土台（移す順の ②＝C-83）への依存

- **採用案**: この課題は、サブエージェントの定義を `claude --agents` で渡す仕組み・`@名前` から渡す定義を決める仕組み・「`@` があるが定義が無い」を誤りにする検査・ワークスペースの同じ名前の定義を先に使う差し替えの仕組みを、移す順の ②（C-83）が作る土台に頼る。土台が既定ブランチに入るまで実装に着手しない（課題の依存 C-86 → C-83）。この課題では土台を作らない。
- **理由**: 土台の作り方を 1 回だけ決め、⑤ が先に別の形を作って ② と食い違うのを避ける。① は土台を作らずに既定ブランチに入り（`docs/features/ticket-v2.md` 14・106 行目）、土台を作るのは ② と決まっている。
- **代替案**: この課題の S1 に土台の最小を入れ、② がそれを使う（⑤ を待たずに進められるが、② の側で土台を広げ直す手間が残る）。土台を作らず、批評のステップだけに 2 つの定義を渡す固定の処理を置く（利用者が差し替える道が無く、#1826 の決定を満たさない）。
- **影響範囲**: S1 の着手の時期と、触るファイル（engine と定義の検査は触らない）。受入基準のうち `--agents` の受け渡し・差し替え・`@no-such-agent` の検査は、土台の仕組みで満たされることを確かめる。
- **決めた元**: これまでの問いと答え 1-1・オーナーの添え書き 1

### サブエージェントの定義の持ち主と渡し方

- **採用案**: `spec-critic`・`spec-fixer` の定義は flywheel の組み込みの資材に置き、`critique` のステップの起動のときに `claude --agents` でセッションへ渡す。セッションの中からは Agent の道具でその名前を呼ぶ（役ごとに別のセッションにしない）。渡すのは、ステップの指示文に `@` で書かれた名前の定義だけ。
- **理由**: #1826 の決定（サブエージェントは「セッションの中から呼ぶ」形のまま移す。定義は flywheel が持ち、起動のときにセッションへ渡す。プロンプトの中では `@名前` で指定する。ステップで使うサブエージェントは `@` から決まり、flywheel はその定義だけを渡す）。
- **代替案**: 役ごとに別の `llm` のステップにする（#1826 で採らないと決まっている）。プラグインの役を呼び続ける（差し替えられない）。
- **影響範囲**: 組み込みの資材（定義 2 つ）と `spec-draft-v2` の指示文。起動の引数の組み立て・定義の検査は土台（②）の仕組みを使い、この課題では変えない。

### `@名前` の規則・`--agents` への写し方・モデルの決め方

- **採用案**: 指示文から `@名前` を取り出す規則（名前に使える文字・メールアドレスやコードの中の `@` の扱い・バッククォートやコードブロックの中の扱い）、定義のファイル（frontmatter と本文）を `--agents` の JSON のキーへ写す規則、サブエージェントのモデルをステップから継ぐか定義の値で固定するかは、土台（②）が決める決まりに従う。この仕様では規則を新しく決めない。`spec-draft-v2` の指示文と 2 つの定義は、その決まりに合う形で書く。
- **理由**: 規則を土台で 1 か所に決め、フローごとに別の規則を作らない。
- **代替案**: この仕様で規則を決め、② に合わせてもらう（② と ⑤ で規則が食い違うおそれがある）。
- **影響範囲**: `prompts/spec-draft-v2-critique.md` の `@名前` の書き方、2 つの定義のファイルの形。
- **決めた元**: これまでの問いと答え 1-3・オーナーの添え書き 1

### 利用者による差し替えの置き場

- **採用案**: ワークスペースに同じ名前のサブエージェントの定義があれば、組み込みより先に使う。置き場は、土台（②）が決める置き場に従う。指示文の差し替えは、いまの仕組み（ワークスペースの定義と `.flywheel/flows/prompts/`）のまま。
- **理由**: #1826 の決定（定義は利用者が差し替え・追加できる）。置き場を土台で 1 か所に決め、フローごとに別の置き場を作らない。
- **代替案**: この課題で置き場（例: `.flywheel/flows/agents/<名前>.md`）を決める（② の置き場と食い違うおそれがある）。ユーザーの `~/.claude/agents/` を使う（flywheel の外の置き場で、実行の記録に定義の写しやハッシュを残しにくい）。
- **影響範囲**: 利用者が定義を置く場所の説明（S3 の文書）。置き場の検査（シンボリックリンクを拒むなど）は土台（②）の決まりに従う。
- **決めた元**: これまでの問いと答え 1-1・オーナーの添え書き 1

### 下書きづくりで起動するフローの既定と選び方

- **採用案**: 下書きづくりを始める core の既定は旧の `spec-draft` のままにし、`spec-draft-v2` は設定で選ぶ（S2）。既定の切り替えは、実物の実行で確かめてから別の区切りで行う。
- **理由**: 移した直後の下書きづくりの振る舞いを変えない。新しいフローを実物の実行で確かめてから既定を切り替える。
- **代替案**: 既定を `spec-draft-v2` に切り替え、旧は設定で選ぶ（新しい標準を既定で使えるが、確かめる前に全部の下書きづくりが新しいフローになる）。設定を足さず、ワークスペースの `.flywheel/flows/spec-draft.yaml` に新しいフローの定義を写して切り替える（core を変えずに済むが、「別のフローとして出す」形にならず、組み込みが変わっても写しは追従しない）。
- **影響範囲**: S2 の core（`spec_draft_start.go`・`contract_command.go`）と設定の宣言（`.flywheel/agent.json`・`flywheel settings set`）。S1 では core の既定を変えない。Codex のワークスペースの読み替えは変えない。
- **決めた元**: これまでの問いと答え 1-2・オーナーの添え書き 1

### `write` の道具

- **採用案**: 新しいフローの `write` のステップの道具から `Agent` を外し、`Read`・`Grep`・`Glob`・`Write`・`Edit` の 5 つにする。`critique` は 6 つのまま。
- **理由**: `write` の指示文はサブエージェントを呼ばない。`Agent` を残すと、`--agents` を渡さなくても、インストール済みのプラグインの役や組み込みの汎用の役を呼べてしまい、「ステップで使うサブエージェントは `@` から決まる」に反する。
- **代替案**: 旧と同じ 6 つのまま（旧との差を道具の一覧に作らない）。
- **影響範囲**: `spec-draft-v2.yaml` の `write` のステップ。旧の `spec-draft` は変えない。

### セキュリティ・機密データ・外部連携・DB スキーマ

- サブエージェントの道具は読む道具と `Edit` だけにし、シェルと Web の道具を持たせない（いまのステップの道具の決まりと同じ）。直してよいファイルを `specPath` の下書きだけに限るのは指示文の決まりで、OS の囲いではない（いまの `spec-draft` と同じ残る危うさ）。
- 機密データ・外部連携（GitHub など）・DB スキーマの変更は無い。下書きづくりの結果を core が受け取る形（出力の型・事実）は変えない。
