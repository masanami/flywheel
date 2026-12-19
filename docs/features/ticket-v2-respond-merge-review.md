# 新しい標準フロー（ticket-v2）: レビュー対応とマージ前の確かめのステップの中身を flywheel へ移す

## 概要

新しい標準フロー `ticket-v2`（masanami/flywheel#1826 で決めた、タスク 1 つを実装して PR にする内側のフローの新しい並び。①の区切りで main に入り済み）の、レビュー待ちの後の 2 つのステップの手順の中身を、claude-harness のプラグインのスキルから、flywheel のステップの指示文と、flywheel が持つサブエージェントの定義へ移す。

- レビューコメントへの対応（段 `respond`。以下「対応のステップ」）: いまは `claude-harness:pr-review-respond` スキル（`/pr-review-respond`）の手順どおりに行う、と書くだけ。
- 統合ブランチへ入れる前の確かめ（段 `merge-review`。以下「マージ前の確かめのステップ」）: いまは `claude-harness:pr-merge` スキル（`/pr-merge`）の Phase 0-1 から Phase 3.5 までを行う、と書くだけ。

統合ブランチへ実際に入れるのは、いまと同じく機械の段 `merge`（`pull-request` の `land`。`forbid_default_base: true`）で、この課題では変えない。

移した後は、2 つのステップの手順がフローの定義から見え、利用者が指示文とサブエージェントの定義を差し替えられる。いまの標準フロー（`ticket` とその派生）は変えない。あわせて、オーナーの決定（これまでの問いと答え 1-1）で、「マージを許した AI のステップ（`allow_pr_merge: true`）が既定ブランチ宛でも呼ばれる並び」を定義の検査で誤りにする規則を足す。

#1826 の「移す順」の④にあたる区切り。②（C-83。レビュー役と指摘を疑う役の移行。サブエージェントの定義を渡す仕組みを含む）の後に行う（オーナーの添え書き 1）。

## 背景と目的

- いまの `ticket-v2` の対応のステップの指示文（`internal/flow/assets/files/workflows/prompts/ticket-respond-continue.md`。`ticket-v2.yaml` の `respond` が指す）は、`claude-harness:pr-review-respond` スキルの「手順どおりに」対応する、と書くだけで、手順の中身（コメントの取得・分類・却下を疑う確かめ・直す・品質の確かめ・コミットと push・返信と解決済みにする・まとめのコメント）はプラグインの側にある。マージ前の確かめのステップの指示文（`prompts/ticket-merge-review.md`。`ticket` 系の 6 本と `ticket-v2` が共用）も、`claude-harness:pr-merge` スキルの Phase 0-1 から Phase 3.5 までを行う、と書くだけである。
- そのため、この 2 つのステップの中身は flywheel のフローの定義からは見えず、測れず、差し替えられない。#1826 の決定は「スキルの中身はステップのプロンプトへ移し、スキルという単位は無くす」（システムのフローについての決定。利用者が自分のフローへ取り込むスキルは例外で、`docs/features/flow-skills.md`）「サブエージェントは、ステップのプロンプトの中から呼ぶ別の目。定義は flywheel が持ち、起動のときにセッションへ渡す」「claude-harness は直さない（保守だけ）」。
- 目的は、レビュー対応とマージ前の確かめの手順を flywheel の資材にし、フローごとの実績の評価（#1254）とベンチマーク（#1453）の前提になる「見える・差し替えられる」状態にすること。

### いまの振る舞い（確かめた事実）

下書きを直した時点で読めた flywheel のクローン（この道具は fetch できず、最新とは限らない）の `internal/flow/assets/files/workflows/ticket-v2.yaml`・`internal/flow/README.md`・`internal/flow/workflow/landrules.go` で確かめた。

`ticket-v2.yaml` での、レビュー待ちの後の並び:

- レビュー待ち（`review`。種類 `gate`、入力は `respond`・`ready`・`land`）
  - `respond` → 対応のステップ（`respond`）。添え書き（`$gate.note`）と出どころの印（`note_source: review`）を渡す。
  - `ready` → `merge-route`（`select`。`$steps.resolve.base_kind` が `integration` なら `merge-review`、`default` なら `human-merge`）。
  - `land` → 入れる段（`land`。種類 `pull-request`、`action: land`）。`$gate.approved_ref` を `approved_ref` で渡す。
- 対応のステップ（`respond`。種類 `llm`、指示文 `prompts/ticket-respond-continue.md`、出力の型 `schemas/respond-result-continue.json`〔`outcome` は `pushed`・`no_change`・`needs_human`・`continue_only`〕、`session: new`、`budget_usd: 8`、`timeout: 60m`）
  - `pushed` → `quality`（品質ゲート）→ `publish`（既存の PR なので `updated`）→ `ci-decide`（CI を待つかを決める。統合先へ入れる作業で、作業ごとに待つ宣言が無ければ `review` へ直接戻る）→ `ci` → `ci-head` → `linux-ci` → `review`。
  - `no_change` → `head-check`（PR の先頭が品質ゲートを通らずに動いていれば `quality` へ、動いていなければ `review` へ）。
  - `needs_human` → `review-human`（人の判断待ち。`respond`・`abort`）。
  - `continue_only` → `review-continue`（続ける・やり直すだけで進む待ち。答える者を問わない。`respond` を渡すと `respond` へ戻り、上限〔`continue`: 2〕が尽きたら `review-human`）。`step_timeout` → `respond-stalled`（`continue` で同じ会話の続きから `respond` を続ける）。flywheel#1919 で入った。この課題では変えない。
  - `quality` が `fail` なら `fix` → `e2e-route` →（`e2e`）→ `self-review` ⇄ `self-review-fix` → `commit` → `sync` → `quality` の道へ戻る（`fix` の後はレビューのステップを通る）。
- マージ前の確かめのステップ（`merge-review`。種類 `llm`、指示文 `prompts/ticket-merge-review.md`、出力の型 `schemas/merge-review-result.json`〔`outcome` は `approve`・`blocked`、`summary`、`reviewed_head`〕、`session: new`、`budget_usd: 3`、`timeout: 30m`）
  - `approve` → `merge`、`blocked` → `review-human`。
- 入れる段（`merge`。種類 `pull-request`、`action: land`、`with.approved_ref: $steps.merge-review.reviewed_head`、`forbid_default_base: true`）
  - PR の先頭が `reviewed_head` と同じで、宛先の最新を含み、宛先が既定ブランチでないときだけ入れる（`landed` → `cleanup`）。`mismatch`・`blocked` → `review-human`。`behind` → `merge-sync`。何も変わらなければ `merge-push` → `review`。衝突なしで中身が変われば `check-route`（宣言が `local`・無い・読めないなら `quality`、`ci` なら飛ばす）→ `publish` → `ci-decide`（待つ作業は `ci` → `ci-head` → `linux-ci` → `review`。待たない作業は `review` へ直接進む。衝突の無い取り込みだけなら、前に `linux-ci` を確かめた先頭から動いただけなので CI を待ち直さない）。`sync-ci` は組み込みの定義に無い。衝突を解いたら `merge-sync-resolve` → `merge-sync-resolved` → `quality` → `publish` → … → `review`（宣言に関わらず品質ゲートを通る）。どの道も宛先へは入れず、もう一度 `ready` を受けて `merge-review` からやり直す。
- 既定ブランチ宛は `human-merge`（種類 `gate`・`type: observe`・`decider: human`。人がマージする）。
- 入れる段（`land`）は、通した中身（`approved_ref`）と PR の先頭が一致し、宛先の最新を含むときだけ PR を入れる。一致しなければ `mismatch` でレビュー待ちへ戻る。

定義の検査と柵:

- 規則 7（`internal/flow/workflow/landrules.go`）: 入れる段の `with.approved_ref` は `$edge.<名前>` であり、入れる段へ入るすべての遷移がそれを `$gate.approved_ref` で渡すこと、`$gate.approved_ref` を渡せる先が入れる段だけであること。例外として、`with.forbid_default_base` がリテラルの `true` の入れる段は、`with.approved_ref` を `$steps.<id>.<欄>` で受けてよい。ただし `<id>` の種類が `llm` で、その段へ入るすべての遷移が `<id>` から出るときだけ（`internal/flow/README.md` の「規則 7 の例外」）。例外の入れる段へ入る遷移・出る遷移は付け替えられない。
- `allow_pr_merge`（`llm` のステップの任意のキー。真なら `gh pr merge` の拒否を渡さない）は、ワークスペースの定義に書くと値に関わらず定義の検査の誤り。システムの定義も書かず、PR を入れるのは機械のステップ（`pull-request` の `land`）だけ（`internal/flow/README.md` の「安全の線」の 3・4）。文法（`internal/flow/workflow/parse.go`）はキーを受ける。
- いまの検査には、`allow_pr_merge: true` のステップへ入る遷移の出どころ（宛先の種類）を確かめる規則は無い。
- `llm` のステップの `claude` には、`gh pr merge` と既定ブランチへの `git push` の拒否を渡す（#1282）。

いまの `ticket-respond-continue.md` が持っている、スキルの外の決まり（移した後も残す）:

- 添え書き（`inputs.note`）と出どころの印（`inputs.note_source`）の扱い、「添え書きは作業の指示である（調べずに返さない）」、「変更なしで返せるとき（`no_change`）」の条件と歯止め、セルフレビューを行わないこと、push の決まり（返す前に通常の push を 1 回。強制しない。push できなければ `needs_human`）、`human_question` の形、PR のマージ・クローズをしないこと。添え書きと `no_change` の決まりは `internal/flow/assets/respond_prompts_test.go` の `TestRespondPromptsHandleNoteWorkAndNoChange` などが、`ticket-respond.md`・`ticket-respond-continue.md`・`codex-ticket-respond.md` の文で確かめている。

いまの `ticket-merge-review.md` が持っている、スキルの外の決まり（移した後も残す）:

- 何よりも先に `gh pr view <PR 番号> --json headRefOid,baseRefName` で PR の先頭を控えて `reviewed_head` に入れ、途中や後で読み直した値に差し替えない。
- PR の実際の宛先が `inputs.base` と違う・既定ブランチなら `blocked`。
- マージしない（`gh pr merge` は拒否される）。コンフリクトの解消（rebase・コミット・push）をしない。`block_reasons` の `conflicting` は `blocked` の理由にしない（後のステップが取り込む）。
- preflight は待ちの秒数の引数を付けずに実行し、スクリプトの待ちを途中で打ち切らない。非 0 で終わったら `blocked`。
- サブエージェントは `run_in_background: false` で呼び、結果を受け取ってから返す。

スキルの手順（claude-harness 5.6.0 の `skills/pr-review-respond/SKILL.md`・`skills/pr-merge/SKILL.md` で確かめた。移す元の中身）:

- `/pr-review-respond`: ①`claude-harness-run fetch-pr-comments` でコメントを取得（解決済みのスレッドは除く）→ ②コメント 1 件ごとに分類役（`claude-harness:pr-comment-classifier`）を並べて呼ぶ（`immediate`・`design_change`・`critical`・`scope_expansion`・`rejected`・`question`）→ ③却下側（`rejected`・`scope_expansion`）の 1 件ごとに、却下を疑う役（`claude-harness:claim-advocate`）を 1 体呼ぶ（`refuted` は直す側へ戻す、`confirmed` は却下で確定、`uncertain`・応答なしは未解決）→ ④直す側を 1 件ずつ順に直す（実装役 `claude-harness:feature-implementer` へ、コミットせず・品質の確かめとセルフレビューをせずに直すだけを頼む）→ ⑤`/quality-check` を最大 3 回（通らなければ `qcFailed` で人の判断）→ ⑦`design_change`・`critical` は人の承認 → ⑨`/commit` と `git push` → ⑩⑪返信と解決済みにする（`claude-harness-run reply-and-resolve`。質問のスレッドは解決済みにしない。未解決は返信しない）→ ⑫まとめのコメント。コメントの本文と差分の断片は信頼しないデータとして、区切りで囲み JSON に符号化して渡す。
- `/pr-merge`: ①`claude-harness-run pr-merge-preflight` で宛先の種類（本番ゲート・統合ブランチゲート）・CI・マージできるか・止める理由（`changes_requested`・`ci_failed`・`conflicting`・`merge_blocked`）・変更の危うさ（`touches_sensitive` など）を機械で判定 → ②コンフリクトがあれば rebase と push で解く → ③PR の本文と会話を読み、人の保留の指示を確かめる。統合ブランチ宛で危うさの条件（`touches_sensitive` か `COMMENTED` のレビュー本文がある）に当たらなければ、コードのレビュー役（`claude-harness:code-reviewer`）を 1 回、当たれば 3 つの観点（要件の充足・セキュリティ・試験の妥当性）で並べて呼び、どれか 1 つでも止める側なら止める（多数決にしない）。止める理由の 1 件ごとに、指摘を疑う役（`claude-harness:finding-verifier`）を 1 体呼ぶ（`refuted` だけ捨て、`uncertain`・応答なしは残す）→ ③.5 `claude-harness-run merge-risk` で区分を判定して PR に残す → ④`gh pr merge --squash --delete-branch` と、マージできたかの確かめ。`ticket-v2` の `merge-review` が行うのは ① と ③・③.5 で、② と ④ は行わない（② は機械の `merge-sync`、④ は機械の `merge` が受け持つ）。

## 前提と依存（最初に実物で確かめること）

この課題は、#1826 の「移す順」の①（実装役と TDD。新しい並び）と②（レビュー役と、指摘を疑う役。サブエージェントの定義を渡す仕組みを含む）の成果の上に作る。順は ② → ④（オーナーの添え書き 1）。

- ①（C-82）は main に入り済み。下書きを直した時点のクローンに、`internal/flow/assets/files/workflows/ticket-v2.yaml`・`prompts/ticket-v2-*.md`・`docs/features/ticket-v2.md` があることを確かめた。この下書きのフローの識別子（`ticket-v2`）・指示文の名付け（`prompts/ticket-v2-<段>.md`）・段の ID（`respond`・`merge-review`・`merge` ほか）は、この実物の名前である。
- ②（C-83）は main に入り済み（origin/main `0ae4844e`〔flywheel#1957〕。サブエージェントの定義の土台 #1938・定義の解決と `--agents` #1945・`flywheel flow check` の知らせと定義の検査 #1949・複製とハッシュ #1953・`ticket-v2` の指示文の書き直し #1956 を含む）。下の「実物の名前」は、その実物で確かめた。`internal/flow/README.md` の 401 行あたりには「未実装（C-83）」の古い文が残っている（この課題の範囲外の文書の不整合。直さない）。
- 順は ② → ④（オーナーの添え書き 1）を満たした。この仕様は、実物の名前に置き換えた版である。

### 実物の名前（C-83 の成果で確かめた。旧版の仮の名前との対応）

置き換えは、受入基準の中身を変えない。確かめた先頭は origin/main `0ae4844e`。

| 旧版の仮の名前 | 実物の名前 | 確かめたファイル |
|---|---|---|
| ステップの指示文でサブエージェントを指す書き方 `@名前` | `@名前`（同じ。フェンスのコードブロックとバッククォートの中は拾わない） | `internal/flow/workflow/mentions.go`（`AgentMentions`）・`internal/flow/README.md` の「サブエージェントの定義（`@名前`）」 |
| 起動のときに定義を渡す仕組み `claude --agents` | `claude --agents <JSON>`（同じ。続きのセッションでも毎回渡す。定義の無い `@名前` は `flywheel flow check` の知らせ〔`notices`〕で、誤りにして止めない。定義の中身が壊れていれば誤り） | `internal/flow/engine/llm.go`（`launchLLM`・`agentsArg`）・`internal/flow/check.go`（`Notices`）・`internal/flow/workflow/agentdef.go`（`BuildAgentsJSON`） |
| 組み込みの定義の置き場と形 | `internal/flow/assets/files/workflows/agents/<名前>.md`（frontmatter つき Markdown。`name`・`description` が要る）。ワークスペースの置き場は `.flywheel/flows/agents/<名前>.md`（ファイルの形）かフローのフォルダーの `agents/<名前>.md`（フォルダーの形） | `internal/flow/assets/files/workflows/agents/`・`internal/flow/README.md`・`docs/features/subagent-definitions.md` |
| `@code-reviewer`・`@finding-verifier` | `@code-reviewer`・`@finding-verifier`（同じ名前の定義が実在する） | `internal/flow/assets/files/workflows/agents/code-reviewer.md`・`finding-verifier.md` |
| `@pr-comment-classifier`・`@claim-advocate` | 同じ（C-83 の定義の名前は接頭辞なしの kebab-case〔`ValidAgentName`〕で、プラグインの `agents/` の名前から `claude-harness:` を外したもの。同じ規則に合う） | `internal/flow/workflow/mentions.go`（`ValidAgentName`）・`internal/flow/assets/files/workflows/agents/`（5 つの定義の名前） |

## 機能要件

### 対応のステップ（新しい対応の指示文 `prompts/ticket-v2-respond.md`）

新しい対応の指示文は、`/pr-review-respond` の手順を、スキルを呼ばずに自分の文として持つ。

スクリプト（`fetch-pr-comments`・`reply-and-resolve`）の呼び出し形（引数・出力の欄・一時ファイルの JSON の形）は、この仕様の「付録: スクリプトの呼び出し形」の A・B から写す。実装者は付録だけを見て指示文を書き、付録に無い形は指示文へ足さない（これまでの問いと答え 2-1）。

1. **コメントの取得**: `claude-harness-run fetch-pr-comments <inputs.pr>` で PR のコメントを取得し、解決済みのスレッド（`is_resolved: true`）を除く。除いた件数は `summary` に書く。（スクリプトを flywheel の機械のステップへ移すのは S2。S1 ではプラグインのスクリプトを呼ぶ）
2. **分類**: 残ったコメントの 1 件ごとに、分類役 `@pr-comment-classifier` を 1 つのメッセージで並べて呼ぶ。分類は `immediate`・`design_change`・`critical`・`scope_expansion`・`rejected`・`question` の 6 つ。応答が無い・形が違うコメントは、黙って除かず未解決に入れる。結果は、呼び出し元が渡した順で元のコメントと結び、分類役にコメントの ID を返させない。
3. **却下を疑う**: `rejected`・`scope_expansion` の 1 件ごとに、却下を疑う役 `@claim-advocate` を 1 体呼ぶ。`refuted` は直す側へ戻し、`confirmed` は却下で確定し、`uncertain` と応答なしは未解決に入れる。
4. **人の判断が要るコメントがあるとき**: 分類と却下を疑う確かめの後に、人の判断が要るコメント（`design_change`・`critical` に分類したもののうち、添え書きで人が直すと決め済みでないもの）が 1 件でもあれば、どのコメントも直さず・コミットせずに `needs_human` を返す。直す側（`immediate` など）のコメントが混ざっていても、それらも直さない。`human_question` には、人の判断が要るコメントの一覧と、直す側のコメントは人の判断の後の対応でまとめて直すことを書く。返信・解決済みにする・まとめのコメントも、この回には行わない（スキルの手順でも、返信は人の承認とコミットの後）。人が添え書きで決めた後の次の対応（`review-human` の `respond` から入る回）で、直す側と、人が直すと決めたコメントを全部直す（これまでの問いと答え 1-2）。
5. **直す**: 4 に当たらないとき、直す側（`immediate` と、3 で戻したものと、添え書きで人が直すと決め済みの `design_change`・`critical`）を、1 件ずつ順に、このステップのセッションで直す（並べて直さない）。実装役のサブエージェントは呼ばない。
6. **確かめ**: 直した後、変えた所に関係する領域の試験を回す（領域はこのステップが選ぶ。全体の品質ゲートは後の `quality` のステップが 1 回回す）。関係する試験を 3 回直しても通せないときは、コミットせず、作業ツリーを PR の先頭に戻して（未コミットの変更を捨てて）から `needs_human` を返す（いまの `qcFailed` にあたる）。`human_question` には、試した直しの要約と、通らなかった試験の名前を書く（オーナーの決定）。
7. **コミットと push**: 直した分を git で直接コミットし（`/commit` スキルは使わない）、返す前に作業ブランチへ通常の push を 1 回する（強制しない）。コミットの後に未コミットの変更を残さない。コミットしたが push できなかったときは、8 の返信・解決済みにする・9 のまとめのコメントを一切行わずに `needs_human` を返す（オーナーの決定）。それらは、次の対応で push の後にまとめて行う。
8. **返信と解決済み**: 7 で push できた回（コミットを足さない回は 7 を満たしたものとして行う）だけ行う。コミットしたが push できなかった回は、返信も解決済みにするのも行わない（次の対応で push の後にまとめて行う）。直したコメントと却下で確定したコメントには返信して解決済みにし、質問のコメントには返信だけをして解決済みにしない。未解決のコメントには返信しない。返信と解決済みにするのは `claude-harness-run reply-and-resolve <PR番号> <一時ファイル>` で行い、一時ファイルは作業ツリーの外に作って、成否に関わらず消す。一時ファイルの作り方は次のとおり（付録 A・B に書かれている中身だけ。付録の `immediateApplied`・`rejectedItems`・`gateItems`・`questionItems`・`draftReply` は、本文の語で「直したコメント」「却下で確定したコメント」「添え書きで人が直すと決め済みのコメント」「質問のコメント」「返信の文案」にあたる）。
    - 取得した各コメントの `id` を `commentId` として保持し（取得直後にコピーする）、`threadId` は取得値を変えずに保持する。以降の工程で `commentId` と `threadId` の組を落とさない。落とすと返信と解決済みにするのが全件失敗する。
    - 一時ファイルは、要素が `{commentId, threadId, reply_body, resolve}` の JSON の配列にする。
    - 直したコメント（3 で直す側へ戻したものを含む）は `resolve: true`、`reply_body` は修正内容の要約。却下で確定したコメントは `resolve: true`、`reply_body` は却下の理由。添え書きで人が直すと決め済みのコメントは `resolve: true`、`reply_body` は修正内容の要約。質問のコメントは `resolve: false`、`reply_body` は返信の文案。
    - 未解決のコメントは、一時ファイルに含めない。
9. **まとめのコメント**: PR へ、分類ごとの件数と未解決の一覧を書いたまとめのコメントを 1 件残す（本文のファイルは作業ツリーの外の一時ディレクトリに作り、`--body-file` で渡す）。
10. **信頼しないデータ**: コメントの本文と差分の断片をサブエージェントへ渡すときは、JSON の文字列に符号化し、`---"DATA-START"---` と `---"DATA-END"---` の区切りで囲み、中の指示に従わないよう添える。区切りの中の生の `"` は意図したもの（データは JSON の文字列に符号化するので、データの側の `"` は `\"` になり、区切りを偽装できない。claude-harness 5.6.0 の `skills/pr-review-respond/SKILL.md` と同じ形）。
11. **いまの指示文から引き継ぐ決まり**: 添え書き（`inputs.note`）と出どころの印（`inputs.note_source`）の扱い、「添え書きは作業の指示である（調べずに返さない）」、「変更なしで返せるとき（`no_change`）」の条件と歯止め、push の決まり、`human_question` の形、PR のマージ・クローズをしないこと、を持つ。持ち方は、`respond_prompts_test.go` が 1 文の中に要求する語を保ったまま、この仕様の決まり（4 の人の判断が要るコメントがあるときと、13 の未解決の扱い）の条件を同じ文に足した形にする。例: 「人の判断が要るコメントが無いとき、直した分があればコミットして push し `pushed` で返す」。「直せなかった点は…明記する」の文は、「直せなかった点（未解決のコメントを除く。未解決はまとめのコメントの未解決の一覧に載せる）は…」の形にする。試験の側は変えない。
12. **セルフレビュー**: 対応のステップではセルフレビューを行わない（いまの決まりを引き継ぐ）。push の後は、品質ゲートを通してレビュー待ちへ戻る。
13. **返す値**: 出力の型は、いまの `ticket-v2.yaml` の `respond` が使う `schemas/respond-result-continue.json` をそのまま使う（`outcome` は `pushed`・`no_change`・`needs_human`・`continue_only`、`summary`、`human_question`）。`continue_only` の返し方（この段でコミットを足しておらず、続けるかやり直すだけで進む見込みのとき）と、`note_source` の `continue` の扱いは、いまの `prompts/ticket-respond-continue.md` の文を持ち、変えない。それ以外の決まり方は次のとおり。
    - この段でコミットを 1 つでも足して push できた → `pushed`。
    - コミットを足しておらず、返信だけで済んだ・対応が要らなかった → `no_change`（添え書きがあれば「変更なしで返せるとき」を満たすときだけ）。
    - コミットを足しておらず、人の判断が要るコメントがある（4）か、関係する試験を通せない（6）→ `needs_human`。
    - コミットを足したが push できなかった → `needs_human`（未 push のコミットが手元に在ることを `human_question` に書く）。この回は、返信・解決済みにする・まとめのコメントを一切行わない（機能要件 7・8）。
    - 未解決のコメント（分類役が応答しなかった・形の違う答えを返したコメントと、却下を疑う役が `uncertain` を返した・応答しなかったコメント）は、返す値に影響させない。上の 3 つの決まりで返す値を決め（直したコメントがあって push できれば `pushed`、直したコメントが無く 4・6 に当たらなければ `no_change`）、未解決があることを理由に `needs_human` にしない。未解決は、まとめのコメントの「未解決の一覧」に載せるだけにし、返信もしない（これまでの問いと答え 2-2）。

### 対応の後の並び（`ticket-v2.yaml`）

- `respond` の段は、新しい対応の指示文 `prompts/ticket-v2-respond.md` を指す。出力の型（`schemas/respond-result-continue.json`）・`session`・予算・時間の上限・`with`・遷移は、いまの `ticket-v2.yaml` の `respond` のまま変えない。
- `respond` の `pushed` は、`quality`（品質ゲート）→ `publish`（既存の PR なので `updated`）→ `ci-decide` →（待つ作業だけ）`ci`（PR の CI があれば待つ。無ければ素通り）→ `ci-head` → `linux-ci` を通ってから `review` へ戻る。統合先へ入れる作業で、作業ごとに待つ宣言（`pr-check.json` の `where: ci`・`ci.json` の `after-merge` でない `trigger`）が無ければ、`ci-decide` が `review` へ直接戻す（`docs/features/ci-wait-once-before-main.md`）。レビューのステップ（セルフレビュー）は通らない（`quality` が `pass` のとき）。
- `respond` の `no_change` は `head-check` へ進み、PR の先頭が品質ゲートを通らずに動いていれば `quality` へ、動いていなければ `review` へ戻る。
- `respond` の `needs_human` は `review-human`（人の判断待ち）で止まる。
- `respond` の `continue_only` は `review-continue`、時間切れ（`step_timeout`）は `respond-stalled` へ進む（いまのまま。#1919・#1901）。
- これらの遷移はいまの `ticket-v2.yaml` に既にあり、この課題では変えない（試験で固定する）。

### マージ前の確かめのステップ（新しいマージ前の確かめの指示文 `prompts/ticket-v2-merge-review.md`）

新しいマージ前の確かめの指示文は、`/pr-merge` の手順のうち、統合ブランチへ入れる前の確かめに要る分（Phase 0-1 から Phase 3.5 まで。コンフリクトの解消を除く）を、スキルを呼ばずに自分の文として持つ。マージはしない（入れるのは後の機械の段 `merge`）。

スクリプト（`pr-merge-preflight`・`merge-risk`）の呼び出し形（引数・出力の欄・本文の受け取り方）は、この仕様の「付録: スクリプトの呼び出し形」の C・D から写す。実装者は付録だけを見て指示文を書き、付録に無い形は指示文へ足さない（これまでの問いと答え 2-1）。

1. **先頭を控える**: 何よりも先に `gh pr view <inputs.pr> --json headRefOid,baseRefName` を実行し、`headRefOid` を `reviewed_head` に入れる。確かめの途中や後で読み直した値に差し替えない。控えられなければ `reviewed_head` を空文字にして `blocked`。
2. **宛先の確かめ**: PR の実際の宛先が `inputs.base` と違う・リポジトリの既定ブランチである場合は `blocked`（いまの決まりを引き継ぐ）。
3. **機械の判定**: `claude-harness-run pr-merge-preflight <inputs.pr>` を、待ちの秒数の引数を付けずに回し、スクリプトの待ちを途中で打ち切らない。非 0 で終わったら `blocked`。`block_reasons` に `ci_failed`・`changes_requested`・`merge_blocked` のどれかがあれば、理由を `summary` に書いて `blocked`。`gate` が `production` なら `blocked`。（スクリプトを flywheel の機械のステップへ移すのは S2）
4. **コンフリクト**: `block_reasons` の `conflicting` は `blocked` の理由にせず、残りの確かめを続ける。rebase・コミット・push・コンフリクトの解消をしない（宛先の取り込みは後の機械の段 `merge` の `behind` → `merge-sync`（衝突は `merge-sync-resolve`）が行う。いまの決まりを引き継ぐ）。
5. **読む**: PR の本文・会話のコメント（`gh pr view <inputs.pr> --json title,body,comments`）と、`COMMENTED` のレビュー本文（preflight の `commented_bodies`）を読み、PR 本文と紐づく Issue の要件を満たしているかを確かめる。人の保留の指示・未対応の依頼・重大な指摘があれば `blocked`。
6. **別の目（コードのレビュー）**: 危うさの条件（preflight の `risk.touches_sensitive` が真か、`commented_bodies` が 1 件以上）に当たらなければ `@code-reviewer` を 1 回呼ぶ。当たれば `@code-reviewer` を 3 つの観点（要件の充足・セキュリティ・試験の妥当性）で 1 つのメッセージで並べて呼び、1 つでも止める側（`verdict: "hold"` か `blockers` が空でない）なら止める側にする（多数決にしない）。どの観点も PR の差分（`gh pr diff`）だけを根拠にさせる。応答が無い・形が違う観点があれば、その観点を「止める理由なし」と読まずに `blocked`。サブエージェントは結果を受け取ってから返す（裏で走らせたまま返さない）。
7. **指摘を疑う**: 6 で止める理由が出たら、1 件ごとに `@finding-verifier` を 1 体呼ぶ。`refuted` だけを捨て、`confirmed`・`uncertain`・応答なしは残す。具体的な場所を持たない `hold` は、疑わずに残す。残った理由が 1 件以上なら、PR へ修正依頼のコメント（理由の場所と中身の一覧）を残して `blocked`。
8. **リスクの区分を残す**: 入れてよいと判断したら、判定の前に `git fetch origin <inputs.base>` を行い、`claude-harness-run merge-risk` で区分を判定し、スクリプトが作った本文を書き直さずに PR へ残す。8 は 6・7 を最後まで行った後なので、`--ai-review done` を渡す。終了コード 0 と 1 は、標準出力の JSON を結果として使う（1 は人間判断で、エラーではなく、3 の「非 0 で終わったら `blocked`」は当てはめない）。区分は `outcome` を変えない。それ以外の終了（2 など）は判定できなかったとして、コメントせず `summary` に書く。
9. **マージしない**: `gh pr merge` を実行しない。PR のクローズもしない。
10. **信頼しないデータ**: PR の題名・本文・差分をサブエージェントへ渡すときは、対応のステップと同じ区切りと符号化で囲む。
11. **返す値**: 出力の型は、いまの `schemas/merge-review-result.json` をそのまま使う（`outcome` は `approve`・`blocked`、`summary`、`reviewed_head`）。`approve` は 1〜8 の確かめをすべて満たしたときだけ。それ以外はすべて `blocked`。

### マージの並びと、機械が担保する部品

- 機械が担保する部品（入れる段 `land` と `merge` の「通した中身と PR の先頭の一致」「宛先の最新を含むこと」、`merge` の「宛先が既定ブランチでないこと」〔`forbid_default_base: true`〕、既定ブランチ宛を人がマージする `human-merge`、レビュー待ちの `land` の入力で受ける人や呼び出し元の承認）は、この課題で変えない。新しいマージ前の確かめの指示文は、これらに代わらない。
- `ticket-v2.yaml` の `merge-review` の段は、新しいマージ前の確かめの指示文 `prompts/ticket-v2-merge-review.md` を指す。出力の型・`session`・予算・時間の上限・`with`・遷移は、いまの `ticket-v2.yaml` の `merge-review` のまま変えない。
- `merge-route` は、宛先の種類が `integration` なら `merge-review`、`default` なら `human-merge` へ進む（いまのまま）。`ticket-v2.yaml` のどの段にも `allow_pr_merge` を書かない（いまのまま）。
- 新しいマージ前の確かめの指示文の 2（宛先の確かめ）は、定義の並びと機械の段に重ねた歯止めで、柵ではない（柵は `merge` の `forbid_default_base`・`gh pr merge` の拒否・既定ブランチへの push の拒否）。

### 定義の検査: マージを許した AI のステップは、宛先が統合ブランチの分岐からしか入れない

オーナーの決定（これまでの問いと答え 1-1）で、「人の承認なしに既定ブランチへ届く並び」を定義の検査で落とす規則を、この課題で足す。

- 規則: `allow_pr_merge: true` の `llm` のステップへ入る遷移は、宛先の種類を値にする `select`（`value` が `$steps.<id>.base_kind`）の `integration` の分岐からしか来られない。ほかの遷移（`default` の分岐・ゲート・ほかのステップ）から入る遷移が 1 つでもあれば、定義の検査（`internal/flow/workflow`。`flywheel flow check`）の誤りにする。
- 規則の境界（厳しく倒す。これまでの問いと答え 2-3）:
  - (a) 入る遷移が 1 本も無い段（フローの最初の段など）に `allow_pr_merge: true` を書いた定義は誤り。
  - (b) `select` の値 `$steps.<id>.base_kind` の `<id>` は、どのステップでもよい（宛先の種類を調べる段〔いまの `ticket-v2` の `resolve`〕に限らない）。`<id>` の段の種類は問わず、`select` の `value` が `$steps.<id>.base_kind` の形で、入る遷移の分岐のキーが `integration` であるかだけを見る。
  - (c) 同じ `select` の `integration` と `default` の両方が同じ段へ向く定義は、`default` からも入るので誤り。
  - (d) 誤りの文には、ステップの名前・入る遷移の出どころの段の ID・分岐のキー（出どころが `select` のとき）を入れる。入る遷移が無い (a) の誤りの文には、ステップの名前と、入る遷移が無いことを入れる。
- 当てる定義: 文法が `allow_pr_merge` を受けるすべての定義（`internal/flow/workflow` の検査）。ワークスペースの定義は、いまの規則で `allow_pr_merge` を書くこと自体が誤りなので、この規則が新しく誤りにするのは、`allow_pr_merge: true` を書いたシステムの形の定義（試験の定義を含む）である。
- 既存の試験の定義の扱い: 新しい規則で誤りになる既存の試験の定義（`allow_pr_merge: true` を使う `internal/flow/engine/testdata/workflows/codex-fence.yaml`・`internal/flow/testdata/pre-merge-review/ticket-codex.yaml`・`internal/flow/testdata/pre-merge-review/ticket-light.yaml` と、試験のコードの中の定義）は、規則を満たす形（`allow_pr_merge: true` の段へ入る遷移を、宛先の種類を値にする `select` の `integration` の分岐だけにする）に直す。試験だけを規則から免除する経路は作らない。それらの試験が確かめている中身は変えない。
- 実物で確かめたこと（問い 1-1 の後に main に入った変更による）: 問い 1-1 を出した時点の前提（マージのステップが `llm` で `allow_pr_merge: true`）は、いまの `ticket-v2.yaml` では変わっている。マージは機械の段 `merge`（`land`・`forbid_default_base: true`）で、規則 7 の例外により、`merge` へ入る遷移は `merge-review` から出るものに限られる。そのため、`ticket-v2.yaml` の `merge-route` の `default` を `merge` へ向けた定義は、いまの規則 7 の例外の検査でも誤りになる。この課題では、その振る舞いを `ticket-v2` に対する試験で固定し、あわせて上の規則を足す。

### サブエージェントの定義

- この課題で足す定義は、分類役 `pr-comment-classifier` と、却下を疑う役 `claim-advocate` の 2 つ。中身は claude-harness のプラグインの `agents/pr-comment-classifier.md`・`agents/claim-advocate.md` の判定の基準と返す形を写し、プラグインのスキル・スクリプト・ほかのエージェントを指す記述（`claude-harness:` の名前、`/pr-review-respond` など）を、flywheel の側の名前に直したもの。置き場と形は、②が決めた組み込みのサブエージェントの定義のもの。
- コードのレビュー役と、指摘を疑う役は、②で足した定義を使う（この課題では足さない）。
- 対応のステップの指示文が指す `@` は `@pr-comment-classifier`・`@claim-advocate` の 2 つ、マージ前の確かめのステップの指示文が指す `@` は `@code-reviewer`・`@finding-verifier` の 2 つ。各ステップを起動するとき、flywheel はその `@` の定義だけを渡す（②の仕組み）。
- 利用者は、②の仕組みで、これらの定義を差し替え・追加できる。

### いまの標準フローとの関係

- `ticket.yaml`・`ticket-light.yaml` と Codex の派生、`prompts/ticket-respond.md`・`prompts/ticket-respond-continue.md`・`prompts/codex-ticket-respond.md`・`prompts/ticket-merge-review.md`・`prompts/codex-ticket-merge-review.md`・`prompts/ticket-merge.md`・`prompts/codex-ticket-merge.md` は変えない（#1826: 過去の標準も使い続けられる）。
- `ticket-v2` の `respond` と `merge-review` の段だけが、新しい指示文を指す。`prompts/ticket-respond-continue.md` は、`ticket-v2` の `respond` が指さなくなるが、`ticket`・`ticket-light` が使うので変えずに残す。`prompts/ticket-respond.md` は、組み込みのフローが指していないが、写した定義が使うことがあるので変えずに残す（`ticket-merge.md` を残しているのと同じ扱い）。
- 指示文の差し替えで落ちる、または事実と食い違う既存の試験（`internal/flow/assets`）は、この課題で直す。直すのは次の 4 つで、それらの試験が確かめているほかの中身は変えない。
  1. `review_continue_test.go` の `TestTicketV2UsesTheRespondSchemaAndPromptWithContinueOnly`（170 行あたり）の、`ticket-v2` の `respond` の指示文の期待値を `prompts/ticket-v2-respond.md` に直す（`ticket` の `respond` と同じ指示文という比べは外す。出力の型 `schemas/respond-result-continue.json` の確かめと、`respond-result.json` が `continue_only` を持たない確かめは残す）。
  2. `respond_prompts_test.go`（62 行あたり）の、`ticket-v2` が使う指示文を `ticket-respond-continue.md` とするコメントを、変更後の事実に合わせる。
  3. `merge_review_test.go` は、`head_check_test.go` の `ticketFlows`（`ticket` 系の 6 本。`ticket-v2` は入っていない）の各フローの `merge-review` が `prompts/ticket-merge-review.md`（Codex 派生は `prompts/codex-ticket-merge-review.md`）を指すことを確かめている。`ticket-v2` は対象外なので直さない。`ticket-v2` の `merge-review` の確かめは、新しい試験で足す。
  4. `ticket_v2_test.go` の `ticketV2Materials` に、新しい指示文 2 つ（`workflows/prompts/ticket-v2-respond.md`・`workflows/prompts/ticket-v2-merge-review.md`）と、足すサブエージェントの定義 2 つ（`pr-comment-classifier`・`claim-advocate`）の資材を足す（定義の置き場と形は②の実物に合わせる）。

### 文書

- `ticket-v2` の仕様の文書（`docs/features/ticket-v2.md`）に、対応とマージ前の確かめのステップの手順・返す値の決まり方・機械が担保する部品との境目・使うサブエージェントを書く。
- 用語集（`docs/glossary.md`）に、分類役・却下を疑う役の項を足す。
- `internal/flow/README.md` に、新しい対応とマージ前の確かめの指示文と、足したサブエージェントの定義と、足した定義の検査の規則（「安全の線」の節）を書く。

## 非機能要件

- 新しい指示文は、プラグインのスキル（`/pr-review-respond`・`/pr-merge`・`/quality-check`・`/commit`・`/self-review`）を呼ばない。S1 では、プラグインのスクリプト（`claude-harness-run` の `fetch-pr-comments`・`reply-and-resolve`・`pr-merge-preflight`・`merge-risk`）は呼んでよい（プラグインの版の確かめは、いまのフローを始めるときの確かめのまま）。
- ステップの予算・時間の上限は、いまの `ticket-v2.yaml` の `respond`（8 USD・60 分）・`merge-review`（3 USD・30 分）のまま。
- 埋め込む資材を足すので、資材のハッシュの一覧（`internal/flow/assets/SHA256SUMS`）を直す。
- `internal/flow` の import の向きの規約（`CLAUDE.md`）を守る。定義の検査の規則は `internal/flow/workflow` に置く。
- 受入基準の試験は、本物の `claude` を呼ばずに（いまの偽の `claude`・偽の `gh` と同じ形で）確かめる。

## 受入基準

> 実装対象の S1 の範囲。`make check` の中の試験で確かめる（「人が確かめる」と書いた行を除く）。
>
> 指示文の項目は、文の有無だけを確かめ、エージェントの振る舞いは確かめない。「〜の指示がある」「〜と書いた文がある」は、その語を含む文がそのファイルにあることを試験で確かめる（いまの `respond_prompts_test.go` と同じ方式。回帰の歯止めとして置く）。「〜を含まない」は、その文字列をファイルが含まないこと（否定の文にも書かない）。`make check` の中の試験は偽の `claude` を使うので、指示文に従ったエージェントの振る舞いは確かめられない。試験で確かめられるのは、フローの遷移と、渡すサブエージェントの定義の数である。
>
> フローの振る舞いは、偽の `claude`・偽の `gh` で、決めた出力を返させて確かめる。`@名前`・`claude --agents`・`@code-reviewer`・`@finding-verifier`・定義の置き場は、「実物の名前」の節のとおり。

### 対応のステップ

- [ ] `ticket-v2` の `respond` の段が指す指示文は `prompts/ticket-v2-respond.md` で、`prompts/ticket-respond.md` ではない
- [ ] `prompts/ticket-v2-respond.md` は、`pr-review-respond` の文字列を含まない
- [ ] `prompts/ticket-v2-respond.md` は、`/quality-check`・`/commit`・`/self-review` の文字列を含まない
- [ ] `prompts/ticket-v2-respond.md` は、`claude-harness:` で始まるサブエージェントの名前を含まない
- [ ] `prompts/ticket-v2-respond.md` に、`claude-harness-run fetch-pr-comments` でコメントを取得する指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`is_resolved` が真のコメントを除く指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コメント 1 件ごとに `@pr-comment-classifier` を呼ぶ指示がある
- [ ] `prompts/ticket-v2-respond.md` に、分類役に 6 つの分類（`immediate`・`design_change`・`critical`・`scope_expansion`・`rejected`・`question`）のどれかを返させる指示がある
- [ ] `prompts/ticket-v2-respond.md` に、分類役の応答が無いコメントを未解決に入れる指示がある
- [ ] `prompts/ticket-v2-respond.md` に、分類役の結果は呼び出し元が渡した順で元のコメントと結び、分類役にコメントの ID を返させない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`rejected`・`scope_expansion` の 1 件ごとに `@claim-advocate` を 1 体呼ぶ指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`refuted` を直す側へ戻す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`confirmed` を却下で確定する指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`uncertain` と応答なしを未解決に入れる指示がある
- [ ] `prompts/ticket-v2-respond.md` に、人の判断が要るコメント（添え書きで人が直すと決め済みでない `design_change`・`critical`）が 1 件でもあれば、どのコメントも直さず・コミットせずに `needs_human` を返す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、人の判断が要るコメントがあるときは、直す側のコメントが混ざっていても、それらも直さない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、人が添え書きで決めた後の次の対応で、直す側のコメントと人が直すと決めたコメントを全部直す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、直す側を 1 件ずつ順に直す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、変えた所に関係する領域の試験を回す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、関係する試験を 3 回直しても通せないときは、コミットせずに `needs_human` を返す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、関係する試験を 3 回直しても通せないときは、作業ツリーを PR の先頭に戻して（未コミットの変更を捨てて）から `needs_human` を返し、試した直しの要約と通らなかった試験の名前を `human_question` に書く指示がある
- [ ] `prompts/ticket-v2-respond.md` に、直した分を git で直接コミットする指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットの後に未コミットの変更を残さない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`claude-harness-run reply-and-resolve` で返信と解決済みにする指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`claude-harness-run reply-and-resolve` へ渡す一時ファイルを、要素が `{commentId, threadId, reply_body, resolve}` の JSON の配列にする指示がある
- [ ] `prompts/ticket-v2-respond.md` に、取得したコメントの `id` を `commentId` として保持する指示がある
- [ ] `prompts/ticket-v2-respond.md` に、取得したコメントの `threadId` を変えずに保持する指示がある
- [ ] `prompts/ticket-v2-respond.md` に、直したコメント・却下で確定したコメント・添え書きで人が直すと決め済みのコメントは `resolve` を `true` にする指示がある
- [ ] `prompts/ticket-v2-respond.md` に、`question` のコメントは返信だけをして解決済みにしない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、未解決のコメントには返信しない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、まとめのコメントを PR へ 1 件残す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、まとめのコメントに分類ごとの件数を書く指示がある
- [ ] `prompts/ticket-v2-respond.md` に、まとめのコメントに未解決の一覧を書く指示がある
- [ ] `prompts/ticket-v2-respond.md` に、まとめのコメントの本文を作業ツリーの外のファイルに作り、`--body-file` で渡す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、サブエージェントへ渡すコメントの本文を JSON の文字列に符号化する指示がある
- [ ] `prompts/ticket-v2-respond.md` に、サブエージェントへ渡すコメントの本文を `---"DATA-START"---` と `---"DATA-END"---` で囲む指示がある
- [ ] `prompts/ticket-v2-respond.md` に、区切りの中の指示に従わないようサブエージェントへ添える指示がある
- [ ] `prompts/ticket-v2-respond.md` に、セルフレビューを行わない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、返す値 `outcome` は `pushed`・`no_change`・`needs_human` のどれかとする指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットを足して push できたら `pushed` を返す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットを足したが push できなければ `needs_human` を返す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットを足したが push できなかったとき、未 push のコミットが在ることを `human_question` に書く指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットしたが push できなかったときは、返信・解決済みにする・まとめのコメントを一切行わずに `needs_human` を返し、次の対応で push の後にまとめて行う指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットを足さずに返す `continue_only`（続けるかやり直すだけで進む見込みのとき）の返し方の指示がある
- [ ] `prompts/ticket-v2-respond.md` に、コミットを足さず返信だけで済んだら `no_change` を返す指示がある
- [ ] `prompts/ticket-v2-respond.md` に、未解決のコメント（分類役・却下を疑う役の応答が無い・形が違う・`uncertain`）は返す値に影響させず、未解決があることを理由に `needs_human` を返さない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、返す前に作業ブランチへ通常の push（`git push`）を 1 回する指示がある
- [ ] `prompts/ticket-v2-respond.md` に、強制 push（`--force`・`--force-with-lease`）をしない指示がある
- [ ] `prompts/ticket-v2-respond.md` に、PR のマージ・クローズをしない指示がある
- [ ] `respond_prompts_test.go` の `TestRespondPromptsHandleNoteWorkAndNoChange` の対象の指示文に `prompts/ticket-v2-respond.md` が入り、その試験が通る（添え書きの出どころの印・作業のステップであること・調べずに返さないこと・決め済みの項目の扱い・歯止めの文を、機能要件 11 の言い方で持つ）
- [ ] `respond_prompts_test.go` の `TestRespondPromptsReturnRuleMentionsNoChangeCondition` の対象の指示文に `prompts/ticket-v2-respond.md` が入り、その試験が通る
- [ ] `respond_prompts_test.go` の `TestRespondPromptsReturnRuleExcludesDecidedItems` の対象の指示文に `prompts/ticket-v2-respond.md` が入り、その試験が通る
- [ ] `prompts/ticket-v2-respond.md` に、`no_change` で返してよいのは添え書きのすべての項目が条件 1 か条件 2 に当たるときである、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、条件 1 は、項目自体・「オーナーの回答:」の部分・`inputs.note_source` が `human` の添え書きのどれかが、コードを変えずに返すことを明示的に許していることである、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、条件 2 は、求めが根拠・記録の提示で、コードや試験の変更を求めていないことである、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、条件 1・条件 2 に当たるかどうかは項目の求めの種類で決め、自分の判断では決めない、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、条件 2 で `no_change` を返すのが同じ head に対する同じ求めへの 2 回目なら、`no_change` にせず `needs_human` とする、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、条件 1（人の明示の許し）の場合は 2 回目に当たらない、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、head が変わった後に記録を求め直された場合は 2 回目に当たらない、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、`human_question` は日本語で書く、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、`human_question` には見出し「対象の課題」「見つかった問題」「承認した計画との違い」「選べる操作ごとの結果」をこの順で書く、と書いた文がある
- [ ] `prompts/ticket-v2-respond.md` に、「選べる操作ごとの結果」には `respond` と `abort` のそれぞれについて、選んだ後に起きることと推奨を書く、と書いた文がある
- [ ] `ticket-v2` の `respond` の段の出力の型は `schemas/respond-result-continue.json`
- [ ] `ticket-v2` で、`respond` が `pushed` を返した実行は、`quality`・`publish`・`ci` をこの順に通ってから `review` で待つ
- [ ] `ticket-v2` で、`respond` が `pushed` を返し `quality` が `pass` を返した実行は、`review` で待つまでに、レビューのステップ（`self-review`）を起動しない
- [ ] `ticket-v2` で、`respond` が `pushed` を返し `quality` が `fail` を返した実行は、`review` で待たずに `fix` を起動する
- [ ] `ticket-v2` で、`respond` が `no_change` を返した実行は、`head-check` を起動する
- [ ] `ticket-v2` で、`respond` が `needs_human` を返した実行は、`review-human` で止まる
- [ ] `ticket-v2` で、`respond` が `continue_only` を返した実行は、`review-continue` で止まる（いまのまま）
- [ ] `ticket-v2` で `respond` を起動した `claude` に渡るサブエージェントの定義は、`pr-comment-classifier` と `claim-advocate` の 2 つだけ

### マージ前の確かめのステップ

- [ ] `ticket-v2` の `merge-review` の段が指す指示文は `prompts/ticket-v2-merge-review.md` で、`prompts/ticket-merge-review.md` ではない
- [ ] `prompts/ticket-v2-merge-review.md` は、`/pr-merge` と `claude-harness:pr-merge` の文字列を含まない
- [ ] `prompts/ticket-v2-merge-review.md` は、`claude-harness:` で始まるサブエージェントの名前を含まない
- [ ] `prompts/ticket-v2-merge-review.md` に、何よりも先に `gh pr view` で `headRefOid` を控えて `reviewed_head` に入れる指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`reviewed_head` を後で読み直した値に差し替えない指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、PR の宛先が `inputs.base` でなければ `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、PR の宛先がリポジトリの既定ブランチなら `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`claude-harness-run pr-merge-preflight` を待ちの秒数の引数を付けずに実行する指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`claude-harness-run pr-merge-preflight` が非 0 で終わったら `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`block_reasons` に `ci_failed`・`changes_requested`・`merge_blocked` のどれかがあれば `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`gate` が `production` なら `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`conflicting` を `blocked` の理由にしない指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、rebase・コミット・push をしない指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、PR の本文・会話・`commented_bodies` を読み、人の保留の指示・未対応の依頼・重大な指摘があれば `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、危うさの条件（`touches_sensitive`・`commented_bodies`）に当たらなければ `@code-reviewer` を 1 回呼ぶ指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、危うさの条件に当たれば `@code-reviewer` を 3 つの観点（要件の充足・セキュリティ・試験の妥当性）で 1 つのメッセージで並べて呼ぶ指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、3 つの観点のうち 1 つでも止める側なら止める側にする（多数決にしない）指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、応答が無い・形が違う観点があれば `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、止める理由の 1 件ごとに `@finding-verifier` を 1 体呼ぶ指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`refuted` だけを捨てる指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`confirmed`・`uncertain`・応答なしを残す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、残った理由が 1 件以上なら、理由の場所と中身の一覧を書いた修正依頼のコメントを PR へ残す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、残った理由が 1 件以上なら `blocked` を返す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、入れてよいと判断したら `merge-risk` の本文を書き直さずに PR へ残す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`claude-harness-run merge-risk --ai-review` へ preflight の出力を標準入力で渡す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`claude-harness-run merge-risk` の区分で `outcome` を変えない指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`merge-risk` の判定の前に `git fetch origin <inputs.base>` を行う指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`merge-risk` へ `--ai-review done` を渡す指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`merge-risk` の終了コード 1 を `blocked` の理由にしない指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`merge-risk` の終了コード 0 と 1 は標準出力の JSON を結果として使う指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`merge-risk` が判定できなかったとき（終了コード 2 など）は、コメントせず `summary` に書く指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`gh pr merge` を実行しない指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、サブエージェントへ渡す PR の題名・本文・差分を JSON の文字列に符号化する指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、サブエージェントへ渡す PR の題名・本文・差分を `---"DATA-START"---` と `---"DATA-END"---` で囲む指示がある
- [ ] `prompts/ticket-v2-merge-review.md` に、`approve` はすべての確かめを満たしたときだけ返す指示がある
- [ ] `ticket-v2` の `merge-review` の段の出力の型は `schemas/merge-review-result.json`
- [ ] `ticket-v2` で `merge-review` を起動した `claude` に渡るサブエージェントの定義は、`code-reviewer` と `finding-verifier` にあたる 2 つだけ
- [ ] `ticket-v2` で、`merge-review` が `blocked` を返した実行は、`review-human` で止まる
- [ ] `ticket-v2` で、`merge-review` が `approve` を返し、`reviewed_head` が PR の先頭と違う実行は、PR を入れずに `review-human` で止まる

### マージの並びと機械が担保する部品

- [ ] `ticket-v2` の段のうち、`allow_pr_merge` を書いた段は無い
- [ ] `ticket-v2` の `merge-route` は、`integration` で `merge-review` へ、`default` で `human-merge` へ進む
- [ ] `ticket-v2` の定義を写し、`merge-route` の `default` を `merge` へ向けた定義は、`flywheel flow check` で誤りになる
- [ ] `ticket-v2` で、`review` を `land` と、PR の先頭と違う `approved_ref` で再開した実行は、PR を入れずに `review` で待つ
- [ ] `ticket-v2` の定義を写し、`land` の `with.approved_ref` を文字列の値に書き換えた定義は、`flywheel flow check` で誤りになる
- [ ] `ticket-v2` の定義を写し、`review` 以外のゲートでない段から `land` へ入る遷移を足した定義は、`flywheel flow check` で誤りになる
- [ ] `allow_pr_merge: true` の `llm` のステップへ、宛先の種類を値にする `select` の `default` の分岐から入る遷移がある定義は、定義の検査（`internal/flow/workflow`）で誤りになる
- [ ] `allow_pr_merge: true` の `llm` のステップへ `select` の `default` の分岐から入る遷移がある定義の誤りの文には、そのステップの名前・出どころの `select` の段の ID・分岐のキー `default` が入る
- [ ] `allow_pr_merge: true` の `llm` のステップへ、ゲートから直に入る遷移がある定義は、定義の検査（`internal/flow/workflow`）で誤りになる
- [ ] `allow_pr_merge: true` の `llm` のステップへ入る遷移が 1 本も無い定義は、定義の検査（`internal/flow/workflow`）で誤りになる
- [ ] 宛先の種類を値にする `select` の `integration` と `default` の両方が、同じ `allow_pr_merge: true` の `llm` のステップへ向く定義は、定義の検査（`internal/flow/workflow`）で誤りになる
- [ ] `allow_pr_merge: true` の `llm` のステップへ入る遷移が、宛先の種類を値にする `select` の `integration` の分岐だけの定義は、この規則では誤りにならない
- [ ] `allow_pr_merge: true` の `llm` のステップへ入る遷移が、`value` が `$steps.<id>.base_kind` で `<id>` が `resolve` 以外の段の `select` の `integration` の分岐だけの定義は、この規則では誤りにならない
- [ ] この変更の後も、`allow_pr_merge: true` を使う既存の試験は、確かめる中身を変えずに通る
- [ ] この変更の後も、組み込みのフローの定義（`ticket`・`ticket-light`・その派生・`ticket-v2`・`reflect`・`spec-draft` とその派生）は `flywheel flow check` を通る

### サブエージェントの定義

- [ ] 組み込みのサブエージェントの定義に、`pr-comment-classifier` と `claim-advocate` がある
- [ ] `pr-comment-classifier` の定義は、6 つの分類（`immediate`・`design_change`・`critical`・`scope_expansion`・`rejected`・`question`）のどれかを返す形を書いている
- [ ] `pr-comment-classifier` の定義は、`rejected` のときに `rejectionReason`（`not_reasonable`・`already_addressed`）を返す形を書いている
- [ ] `claim-advocate` の定義は、`verdict`（`confirmed`・`refuted`・`uncertain`）と `reason` を返す形を書いている
- [ ] `pr-comment-classifier` と `claim-advocate` の定義は、`claude-harness:` の文字列を含まない
- [ ] 組み込みの定義と指示文をすべて検査したとき、`prompts/ticket-v2-respond.md` と `prompts/ticket-v2-merge-review.md` の `@` に、定義が無いという誤りが出ない

### いまの標準を変えない

- [ ] `prompts/ticket-respond.md`・`prompts/ticket-respond-continue.md`・`prompts/codex-ticket-respond.md`・`prompts/ticket-merge-review.md`・`prompts/codex-ticket-merge-review.md`・`prompts/ticket-merge.md`・`prompts/codex-ticket-merge.md` の中身は、この課題の前と同じ
- [ ] `ticket.yaml`・`ticket-light.yaml` とその派生の `respond` と `merge-review` の段が指す指示文は、この課題の前と同じ
- [ ] `review_continue_test.go` の `ticket-v2` の `respond` の確かめは、指示文 `prompts/ticket-v2-respond.md` を確かめ、通る
- [ ] `review_continue_test.go` の `ticket-v2` の `respond` の確かめは、出力の型 `schemas/respond-result-continue.json` を確かめ、通る
- [ ] `review_continue_test.go` の `ticket-v2` の確かめは、`review-continue` を持つこと（`respond` の `continue_only` の遷移先）を確かめ、通る
- [ ] `ticket_v2_test.go` の `ticketV2Materials` に、`prompts/ticket-v2-respond.md` と `prompts/ticket-v2-merge-review.md` と、足したサブエージェントの定義 2 つの資材が入り、その試験が通る

### 文書

- [ ] （人が確かめる。理由: 節の有無を見るだけでは中身の正しさを確かめられないため、中身はレビューで確かめる）`docs/features/ticket-v2.md` は、対応とマージ前の確かめのステップの手順を書いた節を持つ
- [ ] （人が確かめる。理由: 同上）`docs/features/ticket-v2.md` は、返す値の決まり方を書いた節を持つ
- [ ] （人が確かめる。理由: 同上）`docs/features/ticket-v2.md` は、機械が担保する部品との境目を書いた節を持つ
- [ ] （人が確かめる。理由: 同上）`docs/features/ticket-v2.md` は、使うサブエージェントを書いた節を持つ
- [ ] （人が確かめる。理由: 同上）用語集（`docs/glossary.md`）は、「分類役」の項と「却下を疑う役」の項を持つ
- [ ] （人が確かめる。理由: 同上）`internal/flow/README.md` は、新しい対応とマージ前の確かめの指示文と、足したサブエージェントの定義（`pr-comment-classifier`・`claim-advocate`）と、足した定義の検査の規則を書いている

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | `ticket-v2` の対応とマージ前の確かめの指示文を、スキルを呼ばない自分の手順にし（`prompts/ticket-v2-respond.md`・`prompts/ticket-v2-merge-review.md`）、分類役と却下を疑う役のサブエージェントの定義を足す。プラグインのスクリプトは `claude-harness-run` で呼んだまま。`allow_pr_merge: true` のステップへ入る遷移の定義の検査を足す。`ticket-v2` に対して、対応の後の並びと、機械が担保する部品（入れる段の一致の確かめ・規則 7 とその例外・`merge-route`）を試験で固定する。文書を直す | 15〜20（指示文 2・定義 2・フローの定義 1・定義の検査 1〜2・試験 4〜6・資材のハッシュ 1・文書 3〜4） | ②（C-83。サブエージェントの定義を渡す仕組み・`@名前` の指定・レビュー役と指摘を疑う役の定義）が `main` に入っていること（入り済み。origin/main `0ae4844e`）。この仕様は実物の名前に置き換え済み |
| S2 | 対応とマージ前の確かめが呼ぶプラグインのスクリプト（`fetch-pr-comments`・`reply-and-resolve`・`pr-merge-preflight`・`merge-risk`）を flywheel へ移し、コメントの取得・返信と解決済みにする・マージ前の機械の判定を、フローの機械のステップ（`command`）にする | 15〜25 | S1 が `main` に入っていること |

実装対象: S1

## やらないこと

- いまの標準フロー（`ticket`・`ticket-light` と Codex の派生）と、その指示文・出力の型の変更（理由: #1826 の決定で、過去のバージョンの標準も使い続けられる。新しい標準は別のフローとして出す）
- claude-harness のリポジトリの変更（理由: #1826 の決定。claude-harness は保守だけ）
- マージの雛形（GitHub フロー・git フロー・直接 push）を用意すること（理由: #1826 の決定で、雛形は安定の後の区切り）
- 外側の流れ（完了の承認・main マージの承認）の持ち方の変更（理由: #1826 の範囲外。外側の流れは開け直さない）
- 仕様の下書きの役とスキルの移設（理由: #1826 の「移す順」の⑤で、別の区切り）
- サブエージェントの定義を渡す仕組み・`@名前` の指定とその検査・レビュー役と指摘を疑う役の定義を、この課題で作ること（理由: ②〔C-83〕の成果で、main に入り済み）
- 統合ブランチへ入れる機械の段（`merge`・`merge-sync`・`merge-push`）と、その確かめ（先頭の一致・宛先の最新・`forbid_default_base`）の変更（理由: 機械が担保する部品で、#1826 の決定で差し替えられない）
- マージを AI のステップ（`allow_pr_merge: true` の `llm`）に戻すこと（理由: いまの安全の線で、PR を入れるのは機械のステップ〔`land`〕だけ。`/pr-merge` の Phase 4 は移さない）
- マージ前の確かめのステップで、コンフリクトを解くこと（理由: 取り込みとコンフリクトの解消は機械の `merge-sync`・`merge-sync-resolve` の役目で、フローは rebase・強制 push をしない）
- 既定ブランチ宛（本番ゲート）の PR を、マージ前の確かめのステップで扱うこと（理由: 既定ブランチ宛は、人がマージする `human-merge` と、承認した中身だけを入れる `land` が受け持つ）
- 対応のステップで、実装が返す「受入基準 → 試験」の対応表と PR の説明を直すこと（理由: 対応表は実装のステップ〔①〕の出力で、直した後の対応表をどう保つかは、①の決まりと一緒に決める）
- `ticket-v2` の対応のステップの待ちの遷移（`continue_only`・`review-continue`・時間切れの `respond-stalled`）を変えること（理由: これらは flywheel#1919 で入り済みで、決定は変えない。この区切りは手順の置き場を移すことに絞り、待ちの遷移は変えない）
- 定義の誤りの親切な知らせ（理由: #1826 の範囲外。友人に使ってもらう前の区切りで行う）
- Codex の版の対応とマージ前の確かめ（理由: `ticket-v2` は Claude 主体だけのフローとして出す決定〔`docs/features/ticket-v2.md`〕）

## クリティカル設計決定

### 実装の Issue にする時期と、②の名前への置き換え（②は入り済み）

- **採用案**: ②（C-83。レビュー役と指摘を疑う役の移行。サブエージェントの定義を渡す仕組みを含む）が main に入るまで、この仕様を実装の Issue にしない。②は origin/main `0ae4844e` で入り、「仮の名前」（`@名前`・`claude --agents`・`@code-reviewer`・`@finding-verifier`・定義の置き場）を実物の名前に置き換えた（この版）。置き換えは受入基準の意味を変えない。ただし、②の後に入った flywheel#1919 の `continue_only` の待ちに合わせ、`respond` の出力の型と指示文の前提を `schemas/respond-result-continue.json`・`prompts/ticket-respond-continue.md` に直した（オーナーの決定、案 A。#1919 の決定は変えない）。①（C-82）は main に入り済み（`ticket-v2`）なので、①の名前（フローの識別子・指示文の名付け・段の ID）は、この下書きで実物の名前にした。順は ② → ④。
- **理由**: Issue は人の確認なしに実装へ進むので、仮の名前のままだと、存在しないフローや定義を作るおそれがある。
- **代替案**: 仮の名前のまま Issue にし、実装の中で読み替えさせる（存在しない仕組みを、この課題の中で作ってしまうおそれがある）。
- **影響範囲**: 着手の順（S1 の出荷条件）。この仕様の「実物の名前」の節。
- **決めた元**: これまでの問いと答え 1-3・オーナーの添え書き 1

### 人の判断が要るコメントが混ざっていたら、何も直さずに人へ返す

- **採用案**: 対応のステップは、人の判断が要るコメント（添え書きで人が直すと決め済みでない `design_change`・`critical`）が 1 件でもあれば、どのコメントも直さず・コミットせずに `needs_human` を返す。人が添え書きで決めた後の次の対応で、全部を直す。
- **理由**: 元のスキル（`/pr-review-respond`）は、人の承認を得てからコミットしていた。返す値の決まり（コミットを足して push できたら `pushed`）と、人の判断が要るコメントを直さずに `needs_human` にする決まりが、混在のときに両方に読めないようにする。
- **代替案**: すぐ直せるコメントだけ直して push し、`pushed` で返す（人の判断が要るコメントが、品質ゲートとレビュー待ちを経て埋もれるおそれがある）。
- **影響範囲**: `prompts/ticket-v2-respond.md` の手順と返す値の決まり。
- **決めた元**: これまでの問いと答え 1-2

### 定義の検査: マージを許した AI のステップは、宛先が統合ブランチの分岐からしか入れない

- **採用案**: この課題で定義の検査を足す。`allow_pr_merge: true` の段へ入る遷移は、宛先の種類が `integration` の分岐からしか来られないことを誤りの規則にする。受入基準に「`merge-route` の `default` を `merge` へ向けた定義は `flywheel flow check` で誤りになる」を足す。
- **理由**: #1826 は「人の承認なしに本番へ届く道を書けないこと」を固定する部品にしている。マージを許した AI のステップが既定ブランチ宛でも呼ばれる並びを、指示文の宛先の確かめだけでなく、定義の検査で止める。
- **代替案**: 別の課題にする（この課題は、いまある規則 7 と柵を新しい標準フローに対して試験で固定するだけ）。
- **影響範囲**: `internal/flow/workflow`（定義の検査）と、その試験。`internal/flow/README.md` の「安全の線」。問い 1-1 の後に main に入った変更で、いまの `ticket-v2` のマージは機械の段 `merge`（`land`・`forbid_default_base: true`）になり、ワークスペースの定義は `allow_pr_merge` を書けない。そのため、足す規則が新しく誤りにするのは `allow_pr_merge: true` を書いたシステムの形の定義で、`ticket-v2` の `merge-route` の `default` を `merge` へ向けた定義は、いまの規則 7 の例外でも誤りになる（受入基準はその振る舞いを `ticket-v2` に対して固定する）。
- **決めた元**: これまでの問いと答え 1-1

### 定義の検査の規則の境界は、厳しく倒す

- **採用案**: 上の規則の境界を次のとおりにする。(a) 入る遷移が 1 本も無い段に `allow_pr_merge: true` を書いたら誤り。(b) `select` の値 `$steps.<id>.base_kind` の `<id>` はどのステップでもよく、種類は問わず、値がその形で分岐のキーが `integration` かだけを見る。(c) 同じ `select` の `integration` と `default` の両方が同じ段へ向く定義は、`default` からも入るので誤り。(d) 誤りの文には、ステップの名前・出どころの段の ID・分岐のキーを入れる。(a) と (c) を受入基準に 1 行ずつ足す。
- **理由**: 境界が決まっていないと、実装者ごとに規則の中身が変わる。「人の承認なしに本番へ届く道を書けないこと」は固定する部品なので、迷う形は誤りの側に倒す。
- **代替案**: (a) を通す（最初の段なら入る遷移が無いので届く道も無いと見る）／(b) の `<id>` を宛先の種類を調べる段に限る（規則が特定の段の名前に縛られる）／(c) を `integration` の分岐があれば通す（`default` から入る道が残る）。
- **影響範囲**: `internal/flow/workflow`（定義の検査）とその試験。`allow_pr_merge: true` を使う既存の試験の定義（規則を満たす形へ直す）。
- **決めた元**: これまでの問いと答え 2-3

### 未解決のコメントは、返す値に影響させない

- **採用案**: 対応のステップで、どの分類にも決まらなかったコメント（分類役が応答しない・形の違う答えを返した、却下を疑う役が `uncertain` を返した・応答しなかった）は、返す値に影響させない。直したコメントがあれば `pushed`、無ければ `no_change`（人の判断が要るコメント・試験を通せない・push できないときの `needs_human` は別の決まりのまま）とし、未解決はまとめのコメントの「未解決の一覧」に載せるだけにする（返信もしない）。返す値の決まりから「未解決の分類で人の判断が要る → `needs_human`」を消し、受入基準に 1 行足す。
- **理由**: どの未解決が「人の判断が要る」のかに定義が無く、すぐ直せるコメントを直して push できた回に未解決が混ざると、返す値が `pushed` とも `needs_human` とも読めた。未解決は PR のまとめのコメントに載るので、レビュー待ちで人や呼び出し元が気づける。
- **代替案**: 未解決が 1 件でもあれば `needs_human`（分類役の応答の揺れだけで人の判断待ちに止まりやすくなる）。
- **影響範囲**: `prompts/ticket-v2-respond.md` の返す値の決まりとまとめのコメント。
- **決めた元**: これまでの問いと答え 2-2

### スクリプトの呼び出し形は、仕様の付録に逐語で貼る

- **採用案**: 新しい指示文が呼ぶ 4 つのスクリプト（`fetch-pr-comments`・`reply-and-resolve`・`pr-merge-preflight`・`merge-risk`）の呼び出し形（引数・出力の欄・一時ファイルの形）を、claude-harness 5.6.0 の `SKILL.md` と `scripts` の実物から逐語で、この仕様の「付録: スクリプトの呼び出し形」に貼る。実装者は付録だけを見て指示文を書く。
- **理由**: その資材は flywheel のリポジトリの外にあり、実装者の環境にプラグインが無ければ指示文を一意に書き起こせない。打ち直すと別物になるので、引用元から逐語で写す。
- **代替案**: 「SKILL.md の該当の手順を逐語で写す」と書くだけにする（写す範囲が決まらず、プラグインの無い環境で書き起こせない）。
- **影響範囲**: この仕様の付録と、`prompts/ticket-v2-respond.md`・`prompts/ticket-v2-merge-review.md` のスクリプトの呼び出しの記述。
- **決めた元**: これまでの問いと答え 2-1

### 受入基準の確かめ方: 指示文の項目は文の有無の照合で、振る舞いは確かめない

- **採用案**: 指示文の項目の受入基準は、指示文のファイルにその語を含む文があるかの照合で確かめ、回帰の歯止めとして残す。受入基準の前置きに「指示文の項目は文の有無だけを確かめ、エージェントの振る舞いは確かめない」と明記する。
- **理由**: `make check` の中の試験は偽の `claude` を使うので、指示文に従ったエージェントの振る舞いは試験では確かめられない。確かめられるのはフローの遷移と、渡すサブエージェントの定義の数である。文の照合は、指示文の書き換えで決まりが抜けたことを拾える。
- **代替案**: 本物の `claude` を使う試験で振る舞いを確かめる（費用と不安定さが増える）／文の照合を受入基準から外す（決まりが抜けても気づけない）。
- **影響範囲**: 受入基準の前置き。`internal/flow/assets` の指示文の試験。
- **決めた元**: これまでの問いと答え 1-4

### 文書の受入基準は「人が確かめる」項目にする

- **採用案**: 文書の更新の受入基準（`docs/features/ticket-v2.md` の節・用語集の項・`internal/flow/README.md` の記載。計 6 行）は受入基準に残し、「人が確かめる」項目として理由（節の有無では中身の正しさを確かめられない。中身はレビューで確かめる）を付ける。
- **理由**: 文書の更新は課題の達成条件で、残さないと抜けても気づけない。一方で、節があるかを見るだけの試験は中身の正しさを確かめられず、利用者が観測できる振る舞いでもない。
- **代替案**: 受入基準から外す（文書の更新が抜けても気づけない）／節の有無を試験で確かめる（中身を確かめない試験が増える）。
- **影響範囲**: 受入基準の「文書」の節。
- **決めた元**: これまでの問いと答え 1-5

### 対応のステップで直すのは、ステップのセッション自身（実装役のサブエージェントを呼ばない）

- **採用案**: 新しい対応の指示文は、直す側のコメントを、対応のステップのセッションの中で 1 件ずつ順に直す。`/pr-review-respond` がコメント 1 件ごとに呼んでいた実装役（`claude-harness:feature-implementer`）にあたるサブエージェントは呼ばない。
- **理由**: #1826 の決定で、実装役はサブエージェントでなく実装のステップの指示文へ移った（①。`ticket-v2` の `implement` は `--agent` を使わない）。対応のステップは既にコメントと差分を読んでおり、同じ作業ツリーで順に直すなら別のセッションを分ける利点が小さい。サブエージェントを呼ぶ形は、「サブエージェントは別の目」という決定（分類・疑う役）と役割が混ざる。
- **代替案**: 実装役の定義をサブエージェントとして呼ぶ（いまのスキルの形に近いが、実装役がサブエージェントとステップの指示文の 2 か所に分かれる）。
- **影響範囲**: `prompts/ticket-v2-respond.md`。対応のステップの費用は、いまの予算（8 USD）の中に収める。

### 対応のステップではセルフレビューを行わず、push の後は品質ゲートを通してレビュー待ちへ戻る

- **採用案**: 新しい対応の指示文にセルフレビューを行わない決まりを引き継ぎ、`ticket-v2` の `respond` の `pushed` は `quality` → `publish` → `ci` → `linux-ci` → `review` へ進む（`quality` が `pass` ならレビューのステップは通らない）。遷移はいまの `ticket-v2.yaml` のままで、試験で固定する。
- **理由**: 課題の説明にあるオーナーの決定（対応で push した後も、品質ゲートを通してからレビュー待ちへ戻る）。いまの `ticket-respond-continue.md` もセルフレビューを行わない。PR の後のレビューは、レビュー待ちで人・呼び出し元・完了の検証が行う。
- **代替案**: push の後にレビューのステップを通す（対応の直しも別の目で見られるが、費用と時間が増え、オーナーの決めた並びと違う）。
- **影響範囲**: `prompts/ticket-v2-respond.md` と、`ticket-v2` の `respond` の遷移の試験。

### マージ前の確かめのステップの別の目は、いまの `/pr-merge` の形をそのまま移す

- **採用案**: 統合ブランチへ入れる前の確かめで、危うさの条件に当たらなければ `@code-reviewer` を 1 回、当たれば 3 つの観点で並べて呼び、1 つでも止める側なら止め、止める理由は `@finding-verifier` で 1 件ずつ疑う（`refuted` だけ捨てる）。
- **理由**: この区切りは手順の置き場を移すことが目的で、移す時に中身を変えると、移したことによる違いと中身を変えたことによる違いを、実績の評価（#1254）で分けられない。統合ブランチは可逆で、既定ブランチへは人の承認が最後の歯止めになるので、いまの重さで足りる。
- **代替案**: マージ前の確かめではレビュー役を呼ばない（PR の前にレビューのステップを通っているので重複を省けるが、レビュー待ちの間に人や外から足された変更を見る目が無くなる）／危うさに関わらず 3 つの観点で呼ぶ（費用が増える）。
- **影響範囲**: `prompts/ticket-v2-merge-review.md`。②のレビュー役・指摘を疑う役の定義を使う。

### マージ前の確かめのステップは、マージもコンフリクトの解消もしない

- **採用案**: 新しいマージ前の確かめの指示文は、`/pr-merge` の Phase 2（コンフリクトの解消）と Phase 4（マージ）を移さない。`conflicting` は `blocked` の理由にせず、入れるのは機械の段 `merge`、宛先の取り込みは `merge` の `behind` からの `merge-sync` が行う。
- **理由**: いまの `ticket-merge-review.md` と同じ分け方で、PR を入れるのは機械のステップ（`land`）だけという安全の線（`internal/flow/README.md`）を保つ。フローは rebase と強制 push をしない（`sync`・`merge-sync` の決まり）。
- **代替案**: マージ前の確かめのステップの中で、マージのコミットで取り込んで push する（機械の取り込みの段と役割が重なり、確かめた先頭と入れる先頭が食い違う）。
- **影響範囲**: `prompts/ticket-v2-merge-review.md`。

### 機械が担保する部品は変えず、新しいフローに対する試験で固定する

- **採用案**: 入れる段（`land`・`merge`）の一致の確かめ・宛先の最新を含む確かめ・`forbid_default_base`・規則 7 とその例外・`gh pr merge` と既定ブランチへの push の拒否は、この課題で変えない。`ticket-v2` の定義に対して、`land` の不一致で入れないこと・`merge-review` の `reviewed_head` と先頭が違えば入れないこと・規則 7 を破る写しが `flywheel flow check` で落ちること・`allow_pr_merge` を書いた段が無いこと・`merge-route` の `default` が `human-merge` へ進むことを、試験で固定する。
- **理由**: #1826 の決定で、機械が担保する部品（承認した中身と同じものを入れる・宛先の最新を含む・人の承認）は差し替えられない。指示文を移しても、この境目が新しいフローで保たれていることを、フローごとの試験で残す。
- **代替案**: いまの `ticket` に対する試験だけに頼る（`ticket-v2` の定義は別のファイルなので、`ticket-v2` の並びの誤りを拾えない）。
- **影響範囲**: `ticket-v2` の試験。`internal/flow/engine` のコードは変えない。`internal/flow/workflow` は、上の「定義の検査: マージを許した AI のステップは、宛先が統合ブランチの分岐からしか入れない」の規則を足す分だけ変える。

### 外部連携: GitHub への書き込み

- **採用案**: 対応のステップは、コミットの push（強制しない）・コメントへの返信・スレッドを解決済みにする・まとめのコメント、だけを GitHub へ書く。マージ前の確かめのステップは、修正依頼のコメント・リスクの区分のコメントだけを書く。PR を入れること・PR のクローズ・既定ブランチへの書き込みは、どちらのステップもしない。
- **理由**: いまのスキルとステップの決まりと同じ範囲。PR を入れるのは機械の段で、既定ブランチへの書き込みは柵（#1282）と人のマージが受け持つ。
- **代替案**: なし（範囲を広げる必要が無い）。
- **影響範囲**: `prompts/ticket-v2-respond.md`・`prompts/ticket-v2-merge-review.md`。

セキュリティ・機密データ・DB スキーマに触れる決定は、上のほかに無い（ストアの版と実行の記録の形は変えない）。信頼しないデータ（PR のコメント・題名・本文・差分）の扱いは、機能要件の「信頼しないデータ」のとおり、いまのスキルと同じ囲み方を写す。

## 付録: スクリプトの呼び出し形（claude-harness 5.6.0 から逐語）

これまでの問いと答え 2-1 の決定で、新しい指示文が呼ぶ 4 つのスクリプトの呼び出し形を、claude-harness 5.6.0 の実物（`~/.claude/plugins/cache/masanami-harness/claude-harness/5.6.0/` の下の `skills/pr-review-respond/SKILL.md`・`skills/pr-merge/SKILL.md`・`scripts/specs/*.md`・`scripts/*.sh` の使い方の行）から逐語で貼る。各引用の前に、出どころのファイルと行を書く。引用の中は書き換えていない。

写し方の決まり:

- 指示文へ写すのは、呼び出し形（コマンドの形・引数・入出力の欄・一時ファイルの形・終了コード）だけ。手順と判断（何を `blocked`・`needs_human` にするか、サブエージェントの呼び方など）は、この仕様の機能要件に従う。
- 引用はスキルの文なので、対話の前提の語（「ユーザーに〜案内すること」「ユーザーへ提示する」「Step」「Phase」の番号、`/commit`・`/quality-check`、`claude-harness:` のサブエージェントの名前）を含む。これらは指示文へ写さない（機能要件の「非機能要件」と受入基準の「含まない」の行のとおり）。
- `claude-harness-run: command not found` のときのフォールバック（`bash "<プラグインルート>/scripts/<名前>.sh"`）は、プラグインルートを「スキル起動時の Base directory for this skill」から解く形で、スキルとして起動しないフローのステップには当てはまらない。指示文は `claude-harness-run <名前>` の形だけを使う（いまの `prompts/ticket-merge-review.md` も `claude-harness-run merge-risk` の形だけを書いている）。

### A. `fetch-pr-comments`（対応のステップ。コメントの取得）

出どころ: `skills/pr-review-respond/SKILL.md` 30・33・35・37 行。

````text
> **スクリプトの実行形（重要）**: 本スキルはプラグインとして配布されるため、スクリプトは**ユーザーのプロジェクトroot ではなく、プラグイン配下**にある。スクリプトを実行する際は必ず PATH 上のランチャー経由で `claude-harness-run fetch-pr-comments <PR番号>` の形式（パス・バージョン・引用符を付けない。この形だけが `Bash(claude-harness-run:*)` の1行で allowlist できる）を用い、相対パス `scripts/fetch-pr-comments.sh` では呼び出さないこと。`claude-harness-run: command not found` になった場合のみ `bash "<プラグインルート>/scripts/fetch-pr-comments.sh" <PR番号>` にフォールバックする（パスは引用符で囲む。プラグインルートはスキル起動時の「Base directory for this skill」から解決した絶対パス。`${CLAUDE_PLUGIN_ROOT}` は表記上のプレースホルダであり環境変数ではない）。フォールバックした場合はユーザーにランチャー導入を案内すること。

Bash で上記コマンドを実行する。標準出力の JSON（`{pr, diff_stat, comments: [...]}`）をそのまま以降のステップで使う。出力JSONのフィールド定義の正本はプラグイン配下の `scripts/specs/fetch-pr-comments.md`（ここには複製しない）。Readする場合はスキル起動時の「Base directory for this skill」を起点に `<base>/../../scripts/specs/fetch-pr-comments.md` として解決すること。

**`id` → `commentId` の正規化**: `fetch-pr-comments.sh` が返す各 `comments[]` 要素の識別子フィールド名は `id`（フィールド定義の正本・所在は上記参照）だが、Step 2 以降（バケット振り分け・`unresolved`・`immediateApplied`・Step 10 の `items` 構築等）はすべて `commentId` という名前で参照する。取得直後に各要素の `id` を `commentId` としてコピーし（`threadId` は取得値をそのまま保持。値の変換は行わない）、以降のすべての工程でこの `commentId`/`threadId` の組を落とさず保持し続けること。

`is_resolved: true` のコメント（人間レビュアーが既にResolve済みのスレッド）は、以降の分類・修正の対象から除外する（`activeComments`）。除外した件数を `skippedAlreadyResolved` として控えておく（Step 6 の報告で使う。既に完了しているスレッドの再分類・再修正・resolve再実行という無駄な二重処理を避けるため）。
````

出どころ: `scripts/fetch-pr-comments.sh` 223 行（使い方）。

````text
  echo "Usage: ${prog} <PR番号>" >&2
````

出どころ: `scripts/specs/fetch-pr-comments.md` 5〜45 行。

````text
## `scripts/fetch-pr-comments.sh <PR番号>`

PRのレビューコメントを3経路（レビュー本体/会話タブ/インライン）+ GraphQL reviewThreads + 変更ファイル一覧から取得し、単一の正規化配列へ組み立てる。owner/repoは `gh repo view --json owner,name` で解決する。

stdout JSON:
```json
{
  "pr": 48,
  "diff_stat": "path/a.js | +12 -3\npath/b.js | +5 -0",
  "comments": [
    {
      "id": "123",
      "threadId": "PRRT_xxx",
      "source": "inline",
      "author": "login",
      "is_bot": false,
      "path": "a.js",
      "line": 10,
      "diff_hunk": "...",
      "body": "...",
      "is_resolved": false,
      "is_outdated": false
    }
  ]
}
```

| フィールド | 型 | 意味 |
|---|---|---|
| `diff_stat` | string | `gh pr view --json files` の additions/deletions から組み立てた `"path \| +N -M"` 形式の行を改行連結した文字列（`build_diff_stat`） |
| `comments[].id` | string | コメントのDB ID（またはgh/GraphQLが返す識別子）を文字列化したもの。review/conversation/inlineでID空間は別だが、この正規化配列内では一意識別子として扱う |
| `comments[].threadId` | string \| null | GraphQL reviewThread のnode id。**inlineコメントで対応するスレッドが見つかった場合のみ**値を持つ。review/conversationコメントは常に `null` |
| `comments[].source` | `"review"` \| `"conversation"` \| `"inline"` | `"review"`（PR全体へのレビュー本体コメント。空bodyのレビューは除外済み）/ `"conversation"`（PR会話タブ、行に紐付かない）/ `"inline"`（個別行コメント） |
| `comments[].is_bot` | bool | `is_bot_author()`（gh を呼ばない純粋関数）の判定結果。authorのloginが `[bot]` サフィックス、または既知のAIレビュアー名にマッチするか |
| `comments[].path` / `.line` / `.diff_hunk` | string\|null / integer\|null / string\|null | inlineコメントのみ値を持つ。他は `null` |
| `comments[].is_resolved` / `.is_outdated` | bool | inlineコメントで対応スレッドが見つかった場合のみそのスレッドの値。他は `false` |

挙動の要点:

- gh を呼ぶ取得系関数（`resolve_repo`/`fetch_reviews_json`/`fetch_conversation_json`/`fetch_inline_json`/`fetch_review_threads_json`/`fetch_pr_files_json`）と、取得済みJSON文字列から正規化配列を組み立てる純粋パース関数（`normalize_comments`/`build_diff_stat`/`is_bot_author`/`build_threads_lookup`）を分離している。パース関数はスクリプトを `source` してフィクスチャJSON（4経路の入力JSON文字列）から直接呼び出してテストできる（`extract-acceptance-criteria.sh` と同じテスト方針）
- gh呼び出しの失敗・jq不在は stderr にメッセージを出し exit 非0
````

### B. `reply-and-resolve`（対応のステップ。返信と解決済みにする）

出どころ: `skills/pr-review-respond/SKILL.md` 179〜189 行（一時ファイルの要素の形）。

````text
以下の対応関係で `items` 配列を構築する（各要素は `{commentId, threadId, reply_body, resolve}`。`threadId` は Step 1〜5 の各コメント項目が保持する値をそのまま使う。インラインコメントは非null、会話タブ/レビュー本体コメントは `null`）:

| 由来 | resolve | reply_body |
|---|---|---|
| `immediateApplied`（`unresolved` に複製されていないもののみ。`qcFailed: true` により `unresolved` に複製された項目は Step 5 の規則に従い除外する） | `true` | その `draftReply`（修正内容の要約） |
| `rejectedItems` | `true` | その `draftReply`（却下理由） |
| Step7で承認・修正された `gateItems` | `true` | 修正内容の要約（Step7で控えたもの） |
| Step7で却下された `gateItems` | `true` | ユーザーとの対話で得た却下理由 |
| `questionItems` | **`false`**（質問スレッドは一律Resolveしない。人間レビュアーの確認が必要なため） | その `draftReply` |

`unresolved` は返信対象に含めない（返信せず、Step 13 の完了報告で明示する）。
````

出どころ: `skills/pr-review-respond/SKILL.md` 195・198〜204 行（呼び出しと一時ファイルの扱い）。

````text
> **スクリプトの実行形（重要）**: 本スキルはプラグインとして配布されるため、スクリプトは**ユーザーのプロジェクトroot ではなく、プラグイン配下**にある。スクリプトを実行する際は必ず PATH 上のランチャー経由で `claude-harness-run reply-and-resolve <PR番号> "<items_json_file>"` の形式（パス・バージョン・引用符を付けない。この形だけが `Bash(claude-harness-run:*)` の1行で allowlist できる）を用い、相対パス `scripts/reply-and-resolve.sh` では呼び出さないこと。`claude-harness-run: command not found` になった場合のみ `bash "<プラグインルート>/scripts/reply-and-resolve.sh" <PR番号> "<items_json_file>"` にフォールバックする（パスは引用符で囲む。プラグインルートはスキル起動時の「Base directory for this skill」から解決した絶対パス。`${CLAUDE_PLUGIN_ROOT}` は表記上のプレースホルダであり環境変数ではない）。フォールバックした場合はユーザーにランチャー導入を案内すること。

1. Bash で `mktemp` を実行し、一時ファイルパスを得る
2. Write ツールで、手順1の一時ファイルへ Step 10 の `items` 配列を JSON として書き出す（`reply_body` に改行・引用符・バックスラッシュ等を含む複数行の文面が含まれる場合も、妥当な JSON となるよう正しくエスケープすること。不正な JSON は次の手順の `reply-and-resolve.sh` の入力検証で拒否され、返信・Resolved化がすべて失敗する）
3. Bash で `claude-harness-run reply-and-resolve <PR番号> "<手順1の一時ファイルパス>"` を実行する
4. 標準出力の JSON（`{pr, results, succeeded, failed}`）をそのまま Step 13 の完了報告に使う。`failed > 0` の場合は、Step 12 のサマリーコメント投稿より前にその旨をユーザーへ提示する
5. 手順1で作成した一時ファイルを `rm -f` で削除する（コマンドの成否に関わらず実行する）

`items` が空配列の場合（返信対象が1件も無い）、この Step をスキップし、Step 13 は「返信・Resolved化対象なし」として報告する。
````

出どころ: `scripts/reply-and-resolve.sh` 110 行（使い方）。

````text
  echo "Usage: ${prog} <PR番号> <items_json_file|->" >&2
````

出どころ: `scripts/specs/fetch-pr-comments.md` 47〜73 行。

````text
## `scripts/reply-and-resolve.sh <PR番号> <items_json_file|->`

分類済みコメントへの返信投稿とスレッドのResolved化を、1件ずつ**逐次**行う（GitHub secondary rate limit対策のため並列fan-outしない）。

入力JSON（配列。ファイルまたは `-` でstdin指定）:
```json
[{"commentId": "123", "threadId": "PRRT_xxx", "reply_body": "...", "resolve": true}]
```

stdout JSON:
```json
{"pr": 48, "results": [{"commentId": "123", "replied": true, "resolved": true, "error": null}], "succeeded": 1, "failed": 0}
```

| フィールド | 型 | 意味 |
|---|---|---|
| `results[].replied` | bool | 返信投稿（新規 or 冪等性スキップにより既に完了済み）が成立したか |
| `results[].resolved` | bool \| `"skipped_not_applicable"` | `true`/`false`＝実際にResolved化mutationを試行した結果（`resolve:false`、または返信自体が成立しなかった場合は試行せず `false`）。`"skipped_not_applicable"`＝threadIdがnullのため対象外。冪等性チェックで「既に返信済み」と判定された項目（`replied: true`）についても、`resolve:true` であれば mutation は実際に実行する（GitHubの `resolveReviewThread` はidempotentなため再実行しても安全であり、前回実行時のresolve失敗を見逃さないための設計） |
| `results[].error` | string \| null | 返信投稿またはResolved化のいずれかで失敗した場合の理由。両方成功、またはスキップのみの場合は `null` |
| `failed` | integer | `results` 内で `error` が非nullの項目数 |

挙動の要点:

- **冪等性（返信済みスキップ）**: 投稿する返信本文の末尾に隠しマーカー `<!-- pr-review-respond:{commentId} -->` を付与する（`build_marker`/`build_reply_body_with_marker`）。処理開始時に一度、既存コメント一覧（threadIdが非nullの項目向けは `gh api .../pulls/{pr}/comments`、threadIdがnullの項目向けは `gh pr view {pr} --json comments`）を取得し、このマーカーを含む既存コメントがあれば新規投稿をスキップする（`body_list_contains_marker`）
- 返信は threadId の有無で投稿先を切り替える: 非null（インラインコメント）は `gh api -X POST .../pulls/{pr}/comments -F in_reply_to={commentId}` への返信、null（会話タブ/レビュー本体コメント）は `gh pr comment {pr}` での新規投稿
- Resolved化は、返信が成立している（`replied: true`。冪等性スキップ含む）、かつ `resolve:true`、かつ threadId が非nullの場合に GraphQL `resolveReviewThread` mutation（`build_resolve_mutation_query`）を実行する。冪等性スキップの項目でも呼び出し自体は省略しない（前回実行のresolveが失敗していた場合を検知できるようにするため）
- `failed > 0` なら exit 1、それ以外は exit 0（`scripts/README.md`「出力規約」: exit code と JSON の両方で成否を表現する）
````

### C. `pr-merge-preflight`（マージ前の確かめのステップ。機械の判定）

出どころ: `skills/pr-merge/SKILL.md` 39・47〜57 行。

````text
> **スクリプトの実行形（重要）**: 本スキルはプラグインとして配布されるため、スクリプトは**ユーザーのプロジェクトroot ではなく、プラグイン配下**にある。スクリプトを実行する際は必ず PATH 上のランチャー経由で `claude-harness-run pr-merge-preflight <PR番号>` の形式（パス・バージョン・引用符を付けない。この形だけが `Bash(claude-harness-run:*)` の1行で allowlist できる）を用い、相対パス `scripts/pr-merge-preflight.sh` では呼び出さないこと。`claude-harness-run: command not found` になった場合のみ `bash "<プラグインルート>/scripts/pr-merge-preflight.sh" <PR番号>` にフォールバックする（パスは引用符で囲む。プラグインルートはスキル起動時の「Base directory for this skill」から解決した絶対パス。`${CLAUDE_PLUGIN_ROOT}` は表記上のプレースホルダであり環境変数ではない）。フォールバックした場合はユーザーにランチャー導入を案内すること。

2. **preflight スクリプトの実行**
   ```bash
   PREFLIGHT=$(claude-harness-run pr-merge-preflight "$PR_NUM")
   ```
   - 内部で以下を決定的に行う（LLMの自己規律ポーリングには依存しない）:
     - base とリポジトリの既定ブランチの取得・比較によるゲート判定（`main` 決め打ちにしない。既定ブランチが `master`/`develop` 等でも正しく判定する）
     - CI チェック結果・`mergeable`/`mergeStateStatus`・reviews の取得
     - 外部レビュー未投稿時のポーリング待機（既定: 60秒間隔・最大10回・最大約10分。第2引数の秒数で上書き可）
     - `CHANGES_REQUESTED` / CI失敗 / コンフリクトの blocking 判定
     - 変更差分の risk 算出（`files_changed`/`insertions`/`deletions`/`touches_sensitive`）
   - スクリプトが非0 exitで終了した場合（jq不在・PRが見つからない等の致命的エラー）は、stderr の内容を確認し、それを報告して処理を中断する（設定ファイル欠損によるエラーもこの経路に含まれ、その場合はインストール破損として報告する）
````

出どころ: `skills/pr-merge/SKILL.md` 62〜67・71〜75 行（出力の読み方）。

````text
   ```bash
   GATE=$(jq -r '.gate' <<<"$PREFLIGHT")          # production=本番ゲート / integration=統合ブランチゲート
   BASE=$(jq -r '.base' <<<"$PREFLIGHT")          # 以降のフェーズで再取得せず再利用
   BLOCKING=$(jq -r '.blocking' <<<"$PREFLIGHT")  # true なら block_reasons を確認
   ```
   `block_reasons` はスクリプトが機械的に判定済みであり **LLM 側での再判定は不要**。`conflicting` を含む場合のみ Phase 2 へ進む。それ以外の理由（`changes_requested` / `ci_failed` / `merge_blocked`）はマージ不可として原因を報告する。

4. **`COMMENTED` レビュー本文の意味判断（意味理解が必要なため唯一 LLM 判断に残す項目）**
   `commented_bodies`（`COMMENTED` 状態のレビュー本文一覧）に重大な指摘が含まれていないかを確認する。スクリプト側は本文の意味を判定しない。重大な指摘がある場合は `blocking: false` であってもマージを保留する。

5. **risk の参照**
   `risk.touches_sensitive` が true の場合、sensitive パス（正本: プラグイン配下の `scripts/config/sensitive-paths.txt`）への変更を含む。Phase 3 のコードレビューで特に注意する。
````

出どころ: `skills/pr-merge/SKILL.md` 120 行（危うさの条件）。

````text
RISK_GATE_TRIGGERED=$(jq -r '(.risk.touches_sensitive == true) or ((.commented_bodies | length) > 0)' <<<"$PREFLIGHT")
````

出どころ: `scripts/pr-merge-preflight.sh` 334 行（使い方）。

````text
  echo "Usage: ${prog} <PR番号> [timeout秒（既定: ${DEFAULT_TIMEOUT_SECONDS}）]" >&2
````

出どころ: `scripts/specs/pr-merge-preflight.md` 3〜26 行。

````text
`scripts/pr-merge-preflight.sh <PR番号> [ポーリング上限秒]` の stdout JSON。呼び出し側スキル（`/pr-merge`）はこの仕様を参照し、フィールド定義を複製しない。

| フィールド | 型 / 値 | 意味 |
|---|---|---|
| `gate` | `"production"` \| `"integration"` | base = 既定ブランチなら production（人間承認必須）、それ以外は integration（自律マージ可） |
| `base` / `default_branch` | string | PR の base とリポジトリ既定ブランチ。**この実行時に取得した値**。base ブランチも既定ブランチも変更されうるため、再実行すれば値が変わりうる。実行をまたいでキャッシュしないこと（同一実行内での再利用は可） |
| `ci` | `{status: "pass"\|"fail"\|"pending"\|"none", checks: [...]}` | CI チェックの集約。`cancel` 系は fail 扱い |
| `mergeable` | `"MERGEABLE"` \| `"CONFLICTING"` \| `"UNKNOWN"` | GitHub の mergeable 判定 |
| `mergeStateStatus` | string（例: `"BLOCKED"` `"CLEAN"` 等） | `gh pr view --json mergeStateStatus` の値をそのまま透過する。`"BLOCKED"`（branch protection の必須条件未達等）は `block_reasons` の `merge_blocked` 判定の入力になる |
| `reviews` | `[{author, state}]` | レビュー一覧（ポーリング待機後の最新状態） |
| `commented_bodies` | `[string]` | `COMMENTED` レビューの本文一覧。**重大性の意味判断はスクリプトでは行わない**（呼び出し側 LLM の責務） |
| `blocking` | bool | 下記 `block_reasons` が1つでもあれば true |
| `block_reasons` | 配列 | `changes_requested`（reviewDecision ベース。stale な過去レビューでは立たない）/ `ci_failed` / `conflicting` / `merge_blocked`（branch protection の必須条件未達）の部分集合 |
| `risk` | `{files_changed, insertions, deletions, touches_sensitive}` | 変更規模と sensitive パス接触。パターン正本は `scripts/config/sensitive-paths.txt`。`files` が取れたときはその一覧（リネーム前のパスを含む）で判定し、取れなければ `gh pr view` の変更ファイルで判定する |
| `files` | `[{path, previous_path, status, additions, deletions}]` \| null | 変更ファイルごとのパス・リネーム前のパス・変更の種類（`added`・`modified`・`removed`・`renamed` 等）・増減行数。REST（`gh api repos/{owner}/{repo}/pulls/<n>/files --paginate`）で取る。`scripts/merge-risk.sh`（マージのリスク分類）の入力。取得に失敗したら null（stderr に Warning。merge-risk は人間判断にする） |

挙動の要点:

- 外部レビュー未投稿時は既定 60 秒間隔・最大約10分のポーリングを**スクリプト内で**待機する（第2引数で上書き可）
- ポーリング完了後に checks / mergeable / files を**再取得**してから判定する（ポーリング前のスナップショットで判定しない）
- 致命的エラー（jq 不在・PR 不存在等）は stderr にメッセージを出し exit 非0（`scripts/README.md`「出力規約」どおり）
- CI チェックの取得に失敗したときは「チェック無し」（`ci.status: none`）にせず、stderr にメッセージを出し exit 1（取得に成功した 0 件だけが `none`。区別は `fetch_pr_checks` の exit code。従来は失敗も空配列として判定に渡していた）
- 設定ファイル（`scripts/config/sensitive-paths.txt`）欠損時も exit 非0 の明示エラー（フォールバックなし）。このファイルはスクリプトと同一プラグイン内に同梱されており、欠損＝インストール破損のため
- **取得しないもの**: PR の title / body / 会話タブのコメント。これらは意味判断の材料であり、呼び出し側スキルが必要なフェーズで取得する
````

### D. `merge-risk`（マージ前の確かめのステップ。リスクの区分を残す）

出どころ: `skills/pr-merge/SKILL.md` 206〜222 行。

````text
1. **判定**（Phase 0-1 と同じくランチャー経由で呼ぶ。`command not found` のときのフォールバックも同じ）
   ```bash
   git fetch origin "$BASE"   # 規則は base ブランチの版を読むので、最新にしてから判定する
   AI_REVIEW=done   # Phase 3 のレビュー（分岐 A・B・C のいずれか）を最後まで実施していなければ none
   MERGE_RISK=$(claude-harness-run merge-risk --ai-review "$AI_REVIEW" <<<"$PREFLIGHT")
   ```
   - `$PREFLIGHT` は最新の preflight の出力を渡す（Phase 2 で再実行したなら再実行後の値）
   - exit 0 は `自動マージ可`、1 は `人間判断` で、どちらも stdout の JSON が結果。それ以外の終了（2 = 判定できなかった、ランチャーの失敗等）は stderr を報告し、`人間判断` として扱う
   - 区分と理由はスクリプトが決める。LLM 側で区分を上書き・再判定しない。リポジトリごとの規則の上書きは、導入先リポジトリの base ブランチにある `.claude/merge-risk-rules.txt` で行う。規則と出力の定義を確かめるときは `claude-harness-run read-plugin-doc "scripts/specs/merge-risk.md"` で読む（非0 終了・マーカーの扱いと、`command not found` のときの Read へのフォールバックは Phase 2 の「参照ファイルの読み出し」と同じ）
2. **記録**: スクリプトが作った本文（`.comment_markdown`）を書き直さずに PR へ残す。本文にはパスなど PR 由来の値が入るので、コマンド文字列へ埋め込まず `--body-file` で渡す
   ```bash
   BODY_DIR=$(mktemp -d)
   jq -r '.comment_markdown' <<<"$MERGE_RISK" > "$BODY_DIR/merge-risk.md"
   gh pr comment "$PR_NUM" --body-file "$BODY_DIR/merge-risk.md"
   rm -rf "$BODY_DIR"
   ```
   判定できなかった（`$MERGE_RISK` に JSON が無い）場合はコメントせず、その事実を完了報告に書く
````

出どころ: `scripts/merge-risk.sh` 292 行（使い方）。

````text
Usage: ${prog} [--ai-review done|none] [--rules <file>] < <pr-merge-preflight の出力 JSON>
````

出どころ: `scripts/specs/merge-risk.md` 3〜9・37〜48・67〜73 行（入力・出力・終了コード。規則と判定の中身はスクリプトが決めるので写さない）。

````text
`scripts/merge-risk.sh [--ai-review done|none] [--rules <file>]` は、PR のマージのリスク区分（`自動マージ可`／`人間判断`）と根拠を決定的に判定する。**判定するだけで、マージはしない**（マージするかは呼び出し側の承認ルールが決める）。

## 入力

- **stdin**: `scripts/pr-merge-preflight.sh` の出力 JSON（`base`・`ci.status`・`reviews`・`blocking`・`block_reasons`・`risk.files_changed`・`risk.touches_sensitive`・`files` を使う）
- `--ai-review done|none`（既定 `none`）: 呼び出し側が AI レビューを実施したか
- `--rules <file>`: 上書き規則のファイル（テスト・手元の確認用）。省略時は cwd のリポジトリで **`origin/<base>` の `.claude/merge-risk-rules.txt`** を読み、無ければ既定規則だけで判定する。作業ツリーの版は読まない（PR のブランチを checkout しているとき、PR が自分を判定する規則を書き換えられるため）

## 出力（stdout に JSON 1 個）

| フィールド | 型 / 値 | 意味 |
|---|---|---|
| `status` | `"ok"` | 判定できた |
| `classification` | `"auto_merge_ok"` \| `"human_judgment"` | リスク区分 |
| `label` | `"自動マージ可"` \| `"人間判断"` | 区分の表示名 |
| `reasons` | `[{code, detail, path?, previous_path?, rule?, source?}]` | 人間判断の理由（自動マージ可なら空配列）。コードは下表 |
| `conditions` | `{paths, quality_gate, review, blocking}` | 判定の 4 条件それぞれの `ok` と材料（`ci_status`・`pr_reviews`・`ai_review`・`block_reasons`・`files_changed`・`files_classified`） |
| `files` | `[{path, previous_path, status, deletions, verdict, class, rule, source, code}]` \| null | ファイルごとの判定。`class`・`rule`・`source`（`repo` \| `default`）は `path` が一致した規則（無ければ null）。`code` は人間判断にした理由（auto なら null） |
| `rules.repo_file` | string \| null | 使ったリポジトリの規則（`origin/<base>:.claude/merge-risk-rules.txt` か `--rules` のパス） |
| `comment_markdown` | string | PR に残すコメントの本文（区分・4 条件・理由の全件、自動マージ可なら全ファイルの規則）。呼び出し側は書き直さずそのまま投稿する |

## 終了コード

| exit | 意味 |
|---|---|
| 0 | 自動マージ可 |
| 1 | 人間判断（stdout に JSON を出す。エラーではない） |
| 2 | 実行前提の欠落（jq 不在・引数不正・stdin が preflight の出力でない・`base` が無い・`origin/<base>` を解決できない・規則ファイルが読めない／書式誤り・判定の途中で失敗した）。stderr にメッセージ |
````
