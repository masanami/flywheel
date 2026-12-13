# 範囲が取り込み元の Issue の一部だけの課題で、PR が取り込み元の Issue を閉じないようにする

## 概要

計画に「この課題の範囲は、取り込み元の Issue の一部だけか」を持つ欄（取り込み元の範囲）を足す。欄が「一部だけ」の課題では、flywheel が作らせる PR の本文に取り込み元の Issue の `Closes #<番号>` を書かず、`Refs #<番号>` で参照だけにする。取り込み元の Issue を閉じるかは、人が決める。

対象は次の 3 つの経路。

1. フロー（`form: flow`）の委譲で、統合先を使わない 1 タスクの課題のタスクの PR（`ticket` 系のフローの `resolve` → `publish`）。
2. フローの委譲で、統合先を使う課題の昇格の PR（統合ブランチ → 既定ブランチ。`reflect` 系のフローの `links` → `open`）。
3. 直接の指示での委譲（指示文を標準入力で渡す委譲。固定の節「取り込み元の Issue」「最終報告の様式」と、委譲の指示文を書く判断点〔J3〕の指示文）。

あわせて、仕組みで防げない経路（外部の道具が PR を作る委譲・計画の作り直しの前に開いた PR）のために、完了の検証の判断点（J5）が、範囲が一部だけの課題の PR の本文を読んで、取り込み元の Issue を閉じる書き方が残っていないかを確かめる（S2）。

## 背景と目的

### 起きていること

範囲が取り込み元の Issue の一部だけの計画（区切り S1 だけ・残りを後の段に回す計画など）でも、PR の本文に取り込み元の Issue の `Closes` が入り、PR が既定ブランチへ入ると Issue が閉じる。閉じると、残りを追う場所が無くなる。

- 直近の発生: 2026-12-09 の C-43（統合 PR flywheel#1807 の本文が `Closes #1786`。計画は S2・S3 を後の段に残していた）と、2026-12-10 の C-68（計画は S1 だけを範囲にし「Issue を閉じるかはオーナーが決める」とタスクの本文に書いていたが、昇格の PR #1836 の本文が `Closes #1254`）。
- 記憶 `experience-sub-deliverable-pr-closes-tracking-issue` には通算 5 回の再発の記録がある。指示文（ブリーフ）や Issue 本文に「Refs にする」と書いても、フローの仕組みが `Closes` を書くので防げなかった。

### いまの振る舞い（手元のクローンの main 939b92b で確かめた。fetch できないので最新とは限らない）

- **タスクの PR**: `internal/flow/assets/files/workflows/scripts/resolve-ticket.sh` が PR の本文の Issue 参照（`closes`・`refs`）を決める。既定は `closes` が入力の `issue`。Issue 本文に `Closes: なし` の行があれば `closes` を 0 にする。`uses_integration` が `true` で `challenge_issue` があれば、その番号を `closes` でなく `refs` に入れる（閉じるのは昇格の PR）。統合先を使わない 1 タスクの課題では、core が取り込み元の番号を入力 `issue` で渡し（`internal/core/task_source.go` の `resolveTaskSourceBinding`：タスクが 1 個の計画では課題の取り込み元）、タスクの PR が `Closes` を書く。
- **昇格の PR**: `reflect.yaml` の段 `links`（`resolve-ticket.sh --links_only true`）が、取り込み元の本文が `Closes: なし` でなければ `closes` に取り込み元の番号を出し、段 `open`（`internal/flow/engine/pullrequest_open.go`）が `Closes #<番号>` の行を必ず書く。あわせて、入ったタスクの PR の本文の `Closes #N`・`Refs #N` の行を写す（`issueLinks`）。
- **core が渡す入力**: `internal/core/contract_command.go` の `flowCommandArgs` が、`ticket` 系の開始に `issue`・`uses_integration`・`challenge_id`（と統合先を使う課題だけ `challenge_issue`）を、`reflect` の開始に `artifact_ref`・`challenge_id`（と `challenge_issue`）を渡す。取り込み元の Issue が PR を作るリポジトリのものでなければ `challenge_issue` は渡さない。
- **直接の指示での委譲**: `internal/invoker/delegate.go` の `BuildDelegationStdin` が、タスクの取り込み元があれば固定の節「# 取り込み元の Issue」（番号・URL）を付ける。固定の節 `internal/invoker/prompts/brief/completion_report_style.md` の 11 行目は「プルリクエストを作るときは、本文に `Closes #<Issue 番号>` を書く（Issue 番号は、依頼の本文の「取り込み元の Issue」の節に示された番号…）」で、例外が無い。委譲の指示文を書く判断点の指示文 `internal/invoker/prompts/j3.md` は、`Closes`・`Refs` について何も言わない。
- **計画**: 計画を作る判断点（J2）の出力（`internal/core/judgment_j2.go` の `j2RawOutput`）に、範囲が取り込み元の一部だけかを表す欄は無い。統合先を使うか（`uses_integration`）は、計画の承認のときに課題の列 `challenge.uses_integration` へ記録される（`internal/core/task.go` の `setChallengeUsesIntegration`）。
- **完了の検証**: 完了の検証の判断点（J5）の入力には、成果物の PR の本文が区画「成果物の説明文」として入る（`internal/core/judgment_j5_body.go` の `fetchArtifactDescriptions`。1 件 20000 文字まで。取得に失敗したらその旨を区画に書いて続ける）。指示文 `internal/invoker/prompts/j5.md` は、この区画を「子が書いた自己申告」として、達成条件が本文の記載を求めるときの根拠に使う。取り込み元の Issue を閉じる書き方が残っているかを確かめる規則は無い。
- **人の手での回避**: 取り込み元の Issue 本文に `Closes: なし` の行を書けば、タスクの PR も昇格の PR も `Closes` を書かない（`internal/flow/README.md` の節「取り込み元の Issue を、反映先へ入るときに閉じる（flywheel#1424）」）。

### 目的と測り方

- 範囲が一部だけの課題で、PR が取り込み元の Issue を閉じる書き方のまま入ることを、仕組みで無くす。
- 完了の差し戻しの割合（rejection_rate）は 0/33 のまま上がらないこと（維持）。この指標は今 0 で下がる余地が無く、この改修の効果を直接は測れない。
- 効果は補助の数え方で見る: 適用の後に完了した、範囲が取り込み元の Issue の一部だけの課題で、「PR の本文が取り込み元の Issue を閉じる書き方のまま入った」発生の件数が 0 件になること（適用の前は C-43・C-68 の 2 件）。

## 用語

- **取り込み元の Issue**: 課題の取り込み元の対応（source binding）が指す GitHub Issue。タスクが対応する取り込み元の子（`source_key`）は含まない。
- **取り込み元の範囲**（`source_issue_scope`）: 計画の欄。`whole`（全部。この課題が終われば取り込み元の Issue も終わる）か `partial`（一部だけ。閉じるかは人が決める）。
- **閉じない Issue**（入力 `keep_open_issue`）: フローに渡す、PR の本文で `Closes` を書かず `Refs` で参照だけにする Issue の番号。
- **Issue を閉じる書き方**: PR の本文で、GitHub が PR の取り込みのときに Issue を閉じる書き方。キーワード `close`・`closes`・`closed`・`fix`・`fixes`・`fixed`・`resolve`・`resolves`・`resolved`（大文字・小文字を問わない）の後に、`#<番号>`・`<owner>/<repo>#<番号>`・Issue の URL が続くもの。

## 機能要件

### 計画の欄（取り込み元の範囲）

- 計画を作る判断点（J2）の出力に、任意の欄 `source_issue_scope` を足す。値は `whole`・`partial`・`null`（省略と同じ）。`null`・省略は `whole` として扱う（いまと同じ振る舞い）。ほかの値は出力の全体を不正にする。
- 欄を立てるのは計画を作る判断点。指示文 `internal/invoker/prompts/j2.md` の計画の項目に、次の基準を足す。
  - `partial` にする: 計画が取り込み元の Issue の要求の一部だけを範囲にするとき。例: 最初の区切りまでを計画にし、残りを最後のタスクの本文に書いたとき／受け持たない受入基準（`deferred_criteria`）があるとき／取り込み元の Issue が追跡用で、この計画の外に残る作業があるとき／Issue を閉じるかを人が決めると計画に書くとき。
  - `whole` にする: この計画が終われば取り込み元の Issue の要求がすべて満たされるとき。
  - 取り込み元の対応が無い課題では書かない（省略か `null`）。
- 検査: 受け持たない受入基準（`deferred_criteria`）が 1 件以上ある計画で `source_issue_scope` が `whole` なら、出力の全体を不正にする（理由の文に、受け持たない基準があることを書く）。`null`・省略は、この検査では `whole` と同じに扱う。ただし取り込み元の対応が無い課題では、この検査をしない。
- 人が欄を直す口は、計画の差し戻し（理由に「一部だけにする」などと書く）と、それを受けた計画の作り直し。新しいコマンドは足さない。
- 計画を足す形の呼び出し（続きのタスクを足す）は、欄を変えない。
- 指示文 `j2.md` の基準の文は、受入基準として、ファイルの本文にあることをテストで確かめる（実行時に使う指示文のテストは、文書を照合するテストの禁止の対象外。先例は `internal/invoker/prompts_test.go` の `TestJ2Prompt_SaysWhenToChooseTheLightFlow`）。

### 記録

- 計画の承認のときに、承認した計画の値を課題の新しい列 `challenge.source_issue_scope`（`'whole'`・`'partial'`・`NULL`）へ記録する。計画の値が `null`・省略なら `'whole'` を記録する。取り込み元の対応が無い課題では `NULL` のまま。承認の前は `NULL`。
- 計画を作り直して承認したら、新しい計画の値で上書きする。
- 続きのタスクを足す計画の承認では、列を書き換えない（上書きするのは、計画の承認と作り直しの承認だけ）。
- 列を足す前の課題は `NULL` のまま。`NULL` は `whole` と同じ振る舞い（閉じない Issue を渡さない）。
- `flywheel show <課題の ID> --json` の `challenge` に `source_issue_scope`（`"whole"`・`"partial"`・`null`）を足す。
- ストアの書き出しと読み込み（`Export`・`Import`）は、この列を往復させる。

### 承認の画面での見せ方

- 計画の承認のテキスト（CLI の承認の要約。`internal/cli/approval.go`）で、取り込み元の対応がある課題には、次の 1 行を出す。
  - `partial`: 「取り込み元の Issue: 一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）」
  - `whole`（`null`・省略を含む）: 「取り込み元の Issue: 全部（PR が反映先へ入ると Issue が閉じる）」
- 取り込み元の対応が無い課題では、この行を出さない。
- 承認の JSON（`internal/view/approval.go`）に `source_issue_scope` を足す。web の計画の承認の欄（`web/src/parts/PlanApprovalPanel.tsx`）にも同じ文を出す。

### core がフローへ渡す入力

- 課題の `source_issue_scope` が `'partial'` で、取り込み元の Issue が PR を作るリポジトリのもの（`challengeIssueNumber` が番号を返す）のとき、core は `ticket` 系の開始と `reflect` の開始の両方に `--input keep_open_issue=<取り込み元の番号>` を渡す。統合先を使うか・タスクの数に依らない。
- `'whole'`・`NULL`・取り込み元が無い・取り込み元が別のリポジトリのときは渡さない（いまと同じコマンド）。
- 値を読むのは、開始のコマンドを組み立てる時点の課題の列（計画の作り直しの後は、新しい計画の値）。

### フローのタスクの PR（`resolve-ticket.sh`）

- 入力 `--keep_open_issue <番号>` を足す。値は 1 以上の整数。ほかの値は、`--challenge_issue` と同じく標準エラーに理由を出して終了コード 2 で終わる。
- 参照の決め方の最後に、次を足す: `keep_open_issue` があり、決めた `closes` がその番号なら、`closes` を 0 にし、その番号を `refs` に足す（重複は足さない）。
- 統合先を使わない実行で、`issue` と `keep_open_issue` が同じ番号なら、`issue` の本文の `Closes:` 行に依らず、その番号を `refs` に足す（`Closes: なし` で `closes` が 0 のときも足す。重複は足さない）。
- 統合先を使う実行で、`challenge_issue` と `keep_open_issue` が同じ番号なら、取り込み元の本文の `Closes:` 行に依らず、その番号を `refs` に足す（`Closes: なし` でも足す）。
- `keep_open_issue` が `closes` とも `challenge_issue` とも違う番号（タスクが対応する取り込み元の子など）なら、何も変えない。
- 入力の Issue の本文の `Refs:`・`Closes:` 行が読めないときの `links_invalid` は、いまと同じ。

### フローの昇格の PR（`reflect` の `links`・`open`）

- 段 `links`（`resolve-ticket.sh --links_only true`）に `keep_open_issue` を渡す。`challenge_issue` と `keep_open_issue` が同じ番号なら、`closes` を 0 にし、`message` に「範囲が一部だけの課題なので、昇格の PR に Closes を書かない」旨を書く。このとき取り込み元の Issue の本文は読まない（`gh` を呼ばない）。
- 段 `open`（`pullrequest_open.go`）に任意の整数 `with.keep_open` を足す（0・省略は無し）。`keep_open` が 1 以上のとき:
  - 入ったタスクの PR の本文から写す `Closes #<keep_open>` の行を、`Refs #<keep_open>` にする。
  - タスクの PR の本文に無くても、`Refs #<keep_open>` の行を書く。
  - `closes`（`links` の出力）と `keep_open` が同じ番号 N なら、`Closes #N` を書かず、`Refs #N` を 1 行だけ書く（`links` が `closes` を出したまま `open` に渡った経路でも、閉じる書き方を残さない）。
- 開いている昇格の PR を使うときは、いまと同じく本文を書き換えない。

### 組み込みのフローの定義

- 組み込みの `ticket.yaml`・`ticket-light.yaml`・`ticket-codex.yaml`・`ticket-light-codex.yaml`・`ticket-codex-claude-review.yaml`・`ticket-light-codex-claude-review.yaml` に入力 `keep_open_issue: { type: integer }` を足し、`resolve` の `with` へ渡す。
- 組み込みの `reflect.yaml`・`reflect-codex.yaml` に入力 `keep_open_issue: { type: integer }` を足し、`links` の `with` と `open` の `with.keep_open` へ渡す。

### 足す前に書き出したワークスペースの定義

- `flow start` は、入力 `keep_open_issue` を渡されたのに、使う定義（ワークスペースの定義を含む）がその入力を宣言していないとき、次のとおりに終わる。
  - 実行を作らない。
  - 契約の `failed` の JSON を返し、終了コードは 0 のまま。
  - 標準エラーに理由を 1 行で出す。理由には、定義に `keep_open_issue` を足す直し方を書く。
- `challenge_issue` は宣言が無ければ読み飛ばすが、`keep_open_issue` は読み飛ばすと Issue を閉じる PR ができるので、始めない。
- core は、この `failed` を、ほかの理由で開始が `failed` を返したときと同じに記録する（同じ種類の保留を作り、問いの本文に接続ツールの要約を入れる。いまの開始の失敗の扱い。`internal/core/contract_delegate.go` の `contractStopQuestionBody`）。

### 直接の指示での委譲（固定の節と J3）

- 固定の節「# 取り込み元の Issue」（`BuildDelegationStdin`）: 課題の `source_issue_scope` が `'partial'` で、節に出す番号が課題の取り込み元の Issue の番号と同じとき、節に「閉じない: PR の本文には `Refs #<番号>` だけを書き、`Closes`・`Fixes`・`Resolves` を書かない（範囲が取り込み元の Issue の一部だけの課題）」の行を足す。それ以外（`whole`・`NULL`・節の番号がタスクの取り込み元の子）は、いまと同じ節。
- 固定の節「最終報告の様式」（`completion_report_style.md` の 11 行目）: `Closes` の規則に例外を足す。「「取り込み元の Issue」の節に「閉じない」の行があれば、`Closes #<Issue 番号>` を書かず `Refs #<Issue 番号>` を書く」。
- 委譲の指示文を書く判断点の指示文（`j3.md`）: 「書いてはいけないこと」に、PR の本文の Issue 参照（`Closes`・`Refs`）の指定を足す（固定の節が持つので二重に書かない）。あわせて「守ること」に、承認済みの計画の `source_issue_scope` が `partial` のときは、brief の「範囲」に「PR の本文で取り込み元の Issue を閉じない」とだけ書き、`Closes` を書かせる文を書かない、を足す。
- 委譲の指示文を書く判断点の入力の、承認済みの計画の構造化した出力に、`source_issue_scope` が載る（いまの計画の区画に欄を足す）。
- 指示文 `j3.md` の規則の文は、受入基準として、ファイルの本文にあることをテストで確かめる（直接の指示での委譲の経路の要なので、出荷の判定に入れる）。

### `Closes: なし`（Issue 本文の行）との関係

- どちらも「閉じない」側にだけ効く。片方でも立っていれば、取り込み元の Issue の `Closes` は書かない。
- 両方が立っているときは、取り込み元の範囲（`partial`）の規則が加わり、`Refs #<番号>` を書く（`Closes: なし` だけのときは、いまと同じく参照を足さない）。
- `Closes:` 行の値が読めない（「なし」でない）ときの扱いは、いまと同じ。
- 取り込み元の範囲は `Closes` を足す向きには効かない（`whole` でも、`Closes: なし` の Issue を閉じる PR は作らない）。

### 計画の作り直しで欄が変わったとき

- 各フローの開始（タスクの開始・反映の依頼の開始）は、その時点で課題に記録された値（最後に承認した計画の値）を使う。
- 既に作られて開いている PR の本文は、仕組みでは書き換えない（タスクの PR の `publish` も、昇格の PR の `open` も、既存の PR の本文を書き換えないいまの振る舞いのまま）。作り直しで `whole` から `partial` に変わったとき、作り直しの後に作る PR だけが「閉じない」に従う。先に開いた PR（統合先を使わない 1 タスクの課題のタスクの PR）の本文には `Closes` が残りうる。
- 残った `Closes` は、S2 の完了の検証（下の節）が PR の本文を読んで見つけ、「満たしていない」にして作業へ戻す。直すのは作業へ戻された側（PR の本文を書き直す）で、flywheel の仕組みは書き換えない。

### 取り込み元の Issue と対応しない課題

- 取り込み元の対応が無い課題（チャットや手で作った課題）: 欄は記録せず（`NULL`）、承認の画面にも出さず、フローへ `keep_open_issue` を渡さない。
- 取り込み元の Issue が PR を作るリポジトリのものでない課題: `keep_open_issue` を渡さない（`challenge_issue` と同じ条件）。
- タスクが対応する取り込み元の子の Issue は、この欄の対象でない（その子の `Closes` はいまと同じ）。

### 完了の検証（J5）が、範囲が一部だけの課題の PR の本文を読んで確かめる（S2）

この節は S2 の範囲で、S1 の受入基準には入れない。

- 目的: S1 の仕組み（フローと固定の節）で防げない経路を、PR が入る前に止める。防げない経路は、外部の道具が PR を作る委譲（`form: cli`）と、計画の作り直しの前に開いた PR。
- 確かめる場面: 課題の `source_issue_scope` が `'partial'` で、取り込み元の Issue がある課題の、次の検証。
  - 統合先を使わない課題のタスクの検証（タスクの PR が既定ブランチへ入る）。
  - 統合先を使う課題の、課題の単位の検証（昇格の PR が既定ブランチへ入る）。
  - 統合先を使う課題のタスクの検証では確かめない（タスクの PR は統合ブランチへ入り、Issue を閉じない。昇格の PR の本文は S1 の `open` が `Refs` にする）。
- 入力: 上の場面で、完了の検証の入力に区画「取り込み元の Issue の範囲」を足す。中身は、取り込み元の Issue の番号・URL と、範囲が一部だけ（閉じるかは人が決める）であること。`'whole'`・`NULL`・取り込み元が無い課題では、この区画を足さない（いまと同じ入力）。PR の本文は、いまの区画「成果物の説明文」をそのまま使う（新しく取りに行かない）。
- 指示文 `j5.md` に規則を足す: 区画「取り込み元の Issue の範囲」があるとき、区画「成果物の説明文」に、その Issue を閉じる書き方（用語の節）が残っていれば、満たしていないを選ぶ。差し戻しの指摘には、PR の本文の該当の行を `Refs #<番号>` に書き換えることを書く。
- 説明文が読めなかったときは、いまの「成果物の説明文」の取得の失敗の扱いのまま（区画に失敗を書き、読めていない前提で判断する）。
- 費用: 区画 1 つ分だけ入力が増える。
- S2 の受入基準（S2 を実装対象にするときに `## 受入基準` へ移す。いまは S1 の出荷の判定に入らない）:
  - 課題の `source_issue_scope` が `'partial'` で取り込み元の Issue があるとき、統合先を使わない課題のタスクの検証の入力に、区画「取り込み元の Issue の範囲」（番号と URL）が入る。
  - 課題の `source_issue_scope` が `'partial'` で取り込み元の Issue があるとき、統合先を使う課題の、課題の単位の検証の入力に、区画「取り込み元の Issue の範囲」が入る。
  - 統合先を使う課題のタスクの検証の入力には、区画「取り込み元の Issue の範囲」が入らない。
  - 課題の `source_issue_scope` が `'whole'`・`NULL` のとき、または取り込み元の Issue が無いとき、検証の入力に区画「取り込み元の Issue の範囲」が入らない。
  - 指示文 `internal/invoker/prompts/j5.md` の本文に、区画「取り込み元の Issue の範囲」があって「成果物の説明文」にその Issue を閉じる書き方が残っていれば満たしていないを選ぶ、の規則が入る。
  - 指示文 `internal/invoker/prompts/j5.md` の本文に、その差し戻しの指摘に PR の本文の行を `Refs #<番号>` に書き換えることを書く、の規則が入る。

### つなぎの運用（受入基準の外）

- この仕組みが入るまでの間は、範囲が一部だけの計画を承認したら、対話のセッションが取り込み元の Issue 本文に `Closes: なし` の行を書く。人の手順なので、この文書の受入基準には入れない。仕組みが入った後も、`Closes: なし` の行の効き目は変わらない。

### 文書

- `internal/flow/README.md` の節「取り込み元の Issue を、反映先へ入るときに閉じる（flywheel#1424）」に、`keep_open_issue` の経路（core が渡す条件・`resolve`・`links`・`open` の扱い・宣言の無い定義で始めないこと・`Closes: なし` との関係）を足す。

## 非機能要件

- 動作環境は macOS と Linux。受入基準は両方で成り立たせる。
- `keep_open_issue` を渡さない実行（`whole`・`NULL`・取り込み元が無い課題）のコマンド・PR の本文・出力は、いまと同じ。
- `resolve-ticket.sh` が取り込み元の本文を読むのは、いまの 1 か所のまま（`links` は `keep_open_issue` が同じ番号なら読まない）。

## クリティカル設計決定

### 欄を立てるのは計画を作る判断点で、人は計画の差し戻しで直す

- 採用案: J2 の出力に `source_issue_scope` を足し、判断点が基準に沿って立てる。人は承認の画面で見て、違えば計画を差し戻す。
- 理由: 範囲が一部かどうかは計画の中身（区切り・受け持たない基準）から決まり、計画を作る判断点が一番よく知っている。承認の画面に出すので、人は承認の時点で確かめられる。
- 代替案: 人だけが立てる（新しいコマンドか承認の選択肢）。毎回の人の手順が増え、つなぎの運用と同じく忘れると防げない。
- 影響範囲: `judgment_j2.go`（出力の型と検査）・`j2.md`・承認の表示（`cli`・`view`・`web`）。

### 受け持たない受入基準がある計画では `whole` を不正にする

- 採用案: `deferred_criteria` が 1 件以上で `source_issue_scope` が `whole`（`null`・省略を含む）なら、取り込み元の対応がある課題では出力を不正にする。
- 理由: C-68 は区切り S1 だけの計画だった。判断点が欄を書き忘れても、機械の検査で止まる。
- 代替案: 検査しない（判断点の基準だけに任せる）。書き忘れが再発の形のまま残る。
- 影響範囲: J2 の出力の検査。いまの計画の出力で `deferred_criteria` を持つものは、欄を書かないと不正になる（判断点の指示文の更新と同時に入れる）。

### 欄は課題の新しい列に記録する（DB スキーマの変更）

- 採用案: 計画の承認のときに `challenge.source_issue_scope`（TEXT。`'whole'`・`'partial'`・`NULL`）へ記録する。ストアの版を 1 つ上げる移行を足し、既存の行は `NULL`。
- 理由: 統合先を使うか（`challenge.uses_integration`）と同じ形にそろえ、開始のコマンドの組み立て・反映の依頼・固定の節・`show`・完了の検証の入力が、同じ 1 つの値を読む。
- 代替案: 承認済みの計画の構造化した出力を、使うたびに読む（列を足さない）。移行は要らないが、読む所ごとに最新の承認済みの計画を探す処理が要り、`show` の課題の欄にも出しにくい。
- 影響範囲: 移行・`task.go` 相当の読み書き・計画の承認の書き込み・書き出しと読み込み・`show --json`（JSON の契約の鍵の一覧のテストを含む）。

### フローへは「閉じない Issue の番号」を渡し、宣言の無い定義では始めない

- 採用案: 真偽でなく番号の入力 `keep_open_issue` を渡す。`resolve` は、その番号が `closes` に決まったときだけ `refs` へ移す。`flow start` は、宣言していない定義では始めない。
- 理由: 番号で渡すと、タスクが対応する取り込み元の子の `Closes` を巻き込まない。読み飛ばして始めると、閉じる PR ができてこの改修の目的に反する。
- 代替案: 真偽の入力 `partial` を渡す（どの番号を外すかを `resolve` が推し量る必要がある）／宣言の無い定義では読み飛ばす（`challenge_issue` と同じ。閉じる PR ができうる）。
- 影響範囲: 組み込みの `ticket` 系 6 つと `reflect` 系 2 つの定義・`resolve-ticket.sh`・`schemas/resolve-ticket.json`・`schemas/source-issue-links.json`（`message` の説明）・`pullrequest_open.go`・`flow start` の入力の検査・書き出し済みのワークスペースの定義（宣言を足すまで、`partial` の課題の委譲が始まらない）。

### 外部連携（GitHub）への書き込みは増やさない

- 採用案: 取り込み元の Issue の本文・状態・コメントを、この改修では書き換えない。PR の本文の参照の行を変えるだけにする。
- 理由: Issue を閉じるかは人が決める。flywheel が作った課題の Issue を閉じる仕組み（`docs/features/request-to-plan-s3.md` の S3b）は、取り込んだ Issue を対象にしていない。
- 代替案: 完了の後に flywheel が取り込み元の Issue へ「範囲の一部が入った」とコメントする。書き込みが増え、この課題の範囲を超える。
- 影響範囲: 無し（書き込みの経路を足さない）。

### 計画の作り直しの前に開いた PR の本文は、仕組みでは書き換えない

- 採用案: 何もしない。作り直しで `whole` から `partial` に変わっても、既に開いている PR の本文は書き換えず、作り直しの後に作る PR だけが「閉じない」に従う。開いている PR に `Closes` が残りうることを「やらないこと」に書く。
- 理由: 既存の PR の本文を書き換える経路が無く、足すと `publish` の振る舞いが全部の課題で変わる（GitHub への書き込みも増える）。作り直しで範囲が狭まる例は少ない。残った `Closes` は、S2 の完了の検証が見つけて作業へ戻す。
- 代替案: `publish` が既存の PR を使うときに、本文の Issue 参照の行をいまの `closes`・`refs` に合わせて書き直す（作り直しの後も仕組みで閉じないことを保てるが、publish の変更が全部の課題に及ぶ）。
- 影響範囲: 無し（`publish`・`open` は変えない）。S2 が入るまでは、作り直しの前に開いた PR が入ると取り込み元の Issue が閉じうる。
- **決めた元**: これまでの問いと答え 1-4・オーナーの添え書き 1

### 完了の検証が、範囲が一部だけの課題の PR の本文を読み、閉じる書き方が残っていれば作業へ戻す

- 採用案: 完了の検証の判断点（J5）が、`partial` の課題で既定ブランチへ入る PR の本文（いまの区画「成果物の説明文」）を読み、取り込み元の Issue を閉じる書き方（`Closes`・`Fixes`・`Resolves` など）が残っていれば「満たしていない」にして作業へ戻す。検証の入力に区画「取り込み元の Issue の範囲」を足す（S2）。
- 理由: S1 の仕組みで防げない経路（外部の道具が PR を作る委譲・作り直しの前に開いた PR）も、PR が入る前に止まる。人に確かめを求める形（`check`）にとどめると、C-43 のように理由が解消されないまま承認されうる。
- 代替案: 確かめない（仕組みの外の経路が残る）／確かめて、残っていれば人に確認する（`check`）にとどめる（止めずに知らせるだけで、防ぐ力が弱い）。
- 影響範囲: 完了の検証の入力の組み立て（`internal/core/judgment_j5*.go`）・指示文 `j5.md`。外部連携は、いまの PR の本文の読み取りをそのまま使い、GitHub への読み書きの回数は増やさない。検証の費用は区画 1 つ分だけ増える。
- **決めた元**: これまでの問いと答え 1-5・オーナーの添え書き 1

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 計画の欄（出力・検査・指示文）・課題の列への記録と表示（CLI・JSON・web）・core がフローへ `keep_open_issue` を渡す・`resolve`・`links`・`open` の扱い・組み込みの定義・宣言の無い定義で始めない・直接の指示での委譲の固定の節と J3 の指示文・README | 30〜40 | 受入基準がすべて満たされ、`go test ./...` と web のテストが macOS と Linux で通る |
| S2 | 完了の検証（J5）が、範囲が一部だけの課題で既定ブランチへ入る PR の本文を読み、取り込み元の Issue を閉じる書き方が残っていれば満たしていないにする（検証の入力に区画「取り込み元の Issue の範囲」を足し、指示文 `j5.md` に規則を足す） | 5〜10 | 機能要件の節「完了の検証（J5）が、範囲が一部だけの課題の PR の本文を読んで確かめる（S2）」の S2 の受入基準がすべて満たされ、`go test ./...` が macOS と Linux で通る |

実装対象: S1

## やらないこと

- 取り込み元の Issue を、flywheel が閉じる・開き直す・コメントする（閉じるかは人が決めるため。外部への書き込みを増やさない）。
- `form: cli` の契約の委譲先（`commands.start`・`commands.reflect` を外部の道具が実行する形）へ、閉じない Issue を伝える（PR の本文を作るのが外部の道具で、flywheel から差し込む口が無い。S2 の完了の検証が PR の本文を読んで止める。S2 が入るまでは `Closes: なし` のつなぎの運用で防ぐ）。
- 計画の作り直しの前に開いた PR の本文の書き直し（作り直しで `whole` から `partial` に変わったとき、作り直しの後に作る PR だけが従い、開いている PR の本文には `Closes` が残りうる。既存の PR の本文を書き換えると `publish` の振る舞いが全部の課題で変わるため。残った `Closes` は S2 の完了の検証が見つけて作業へ戻す）。
- 人が欄を直接変えるコマンドや承認の選択肢を足す（計画の差し戻しで直せるため）。
- 完了の後に「取り込み元の Issue が開いたまま」を人に知らせる仕組み（S1 の範囲を超える。必要なら別の課題にする）。
- Issue 本文の `Refs:`・`Closes:`・`Base:` 行の読み方を変える（いまの決まりのまま使う）。
- 完了の検証（J5）の変更を S1 に入れる（S2 で扱う。S1 は仕組みで書かせない側だけを出荷する）。
- 対話のセッションが `Closes: なし` を書くつなぎの運用を、仕組みや受入基準にする（人の手順なので記すだけにする）。

## 受入基準

- [ ] 計画を作る判断点の出力の `source_issue_scope` は `"whole"`・`"partial"`・`null`・省略を受け付け、ほかの値（例: `"some"`・`true`）は出力の全体を不正にする。
- [ ] 取り込み元の対応がある課題で、`deferred_criteria` が 1 件以上あり `source_issue_scope` が `"whole"`・`null`・省略の計画の出力は不正になり、理由の文に受け持たない基準があることが書かれる。
- [ ] 取り込み元の対応が無い課題では、`deferred_criteria` が 1 件以上あっても `source_issue_scope` が省略の計画の出力は、この検査で不正にならない。
- [ ] 取り込み元の対応がある課題で `source_issue_scope` が `"partial"` の計画を承認すると、課題の `source_issue_scope` の列が `'partial'` になる。
- [ ] 取り込み元の対応がある課題で `source_issue_scope` が `"whole"`・`null`・省略の計画を承認すると、課題の `source_issue_scope` の列が `'whole'` になる。
- [ ] 取り込み元の対応がある課題で、計画の承認の前は、課題の `source_issue_scope` の列が `NULL` のまま。
- [ ] 取り込み元の対応が無い課題の計画を承認しても、課題の `source_issue_scope` の列は `NULL` のまま。
- [ ] 計画を作り直して承認すると、課題の `source_issue_scope` の列が新しい計画の値で上書きされる。
- [ ] 課題の `source_issue_scope` の列が `'partial'` のとき、続きのタスクを足す計画を承認しても、列は `'partial'` のまま。
- [ ] ストアの移行の後、移行の前からある課題の `source_issue_scope` の列は `NULL` になる。
- [ ] `flywheel show <課題の ID> --json` の `challenge` に `source_issue_scope` があり、列の値に応じて `"partial"`・`"whole"`・`null` を出す。
- [ ] ストアの書き出しと読み込みの往復で、課題の `source_issue_scope` の値が変わらない。
- [ ] 計画の承認のテキストは、取り込み元の対応がある課題で `partial` の計画なら「取り込み元の Issue: 一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）」を 1 行出す。
- [ ] 計画の承認のテキストは、取り込み元の対応がある課題で `whole`・`null`・省略の計画なら「取り込み元の Issue: 全部（PR が反映先へ入ると Issue が閉じる）」を 1 行出す。
- [ ] 計画の承認のテキストは、取り込み元の対応が無い課題では「取り込み元の Issue:」の行を出さない。
- [ ] 計画の承認の JSON に `source_issue_scope` があり、計画の値（`"partial"`・`"whole"`・`null`）を出す。
- [ ] web の計画の承認の欄は、偽のデータで `source_issue_scope` が `"partial"` の計画を表示したとき「一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）」の文を出す。
- [ ] 課題の `source_issue_scope` が `'partial'` で、取り込み元の Issue が PR を作るリポジトリのものなら、統合先を使わない 1 タスクの課題のタスクの開始のコマンドに `--input keep_open_issue=<取り込み元の番号>` が入る。
- [ ] 課題の `source_issue_scope` が `'partial'` で、取り込み元の Issue が PR を作るリポジトリのものなら、統合先を使う課題のタスクの開始のコマンドすべてに `--input keep_open_issue=<取り込み元の番号>` が入る。
- [ ] 課題の `source_issue_scope` が `'partial'` で、取り込み元の Issue が PR を作るリポジトリのものなら、統合先を使う課題の反映の依頼の開始のコマンドに `--input keep_open_issue=<取り込み元の番号>` が入る。
- [ ] 課題の `source_issue_scope` が `'whole'`・`NULL` のときは、開始のコマンドに `keep_open_issue` の入力が入らない。
- [ ] 取り込み元の対応が無い課題では、開始のコマンドに `keep_open_issue` の入力が入らない。
- [ ] 取り込み元の Issue が PR を作るリポジトリのものでない課題では、開始のコマンドに `keep_open_issue` の入力が入らない。
- [ ] `resolve-ticket.sh` に `--issue N --keep_open_issue N`（統合先を使わない）を渡し、Issue N の本文に `Closes:` 行が無いとき、出力の `closes` は 0 で、`refs` に N が入る。
- [ ] `resolve-ticket.sh` に `--issue N --keep_open_issue N` を渡し、Issue N の本文に `Closes: なし` の行があるとき、出力の `closes` は 0 で、`refs` に N が入る。
- [ ] `resolve-ticket.sh` に `--uses_integration true --challenge_id <ID> --challenge_issue N --keep_open_issue N` を渡すと、取り込み元 N の本文に `Closes: なし` の行があっても、出力の `closes` は N でなく、`refs` に N が入る。
- [ ] `resolve-ticket.sh` に `--issue M --keep_open_issue N`（M と N が違う）を渡すと、出力の `closes` と `refs` は `--keep_open_issue` を渡さないときと同じになる。
- [ ] `resolve-ticket.sh` の `--keep_open_issue` が 1 以上の整数でない（例: `0`・`abc`）と、標準エラーに理由を出して終了コード 2 で終わる。
- [ ] `resolve-ticket.sh --links_only true --challenge_issue N --keep_open_issue N` は、`gh` を呼ばずに `closes` が 0 で、`message` が空でない出力を返す。
- [ ] 昇格の PR の本文を作る処理は、`keep_open` が N のとき、入ったタスクの PR の本文の `Closes #N` の行を `Refs #N` にして書き、`Closes #N` を書かない。
- [ ] 昇格の PR の本文を作る処理は、`keep_open` が N のとき、入ったタスクの PR の本文に N の参照が無くても `Refs #N` の行を書く。
- [ ] 昇格の PR の本文を作る処理は、`closes`（`links` の出力）と `keep_open` がともに N のとき、本文に `Closes #N` を書かず、`Refs #N` を 1 行だけ書く。
- [ ] 昇格の PR の本文を作る処理は、`keep_open` が 0・省略のとき、いまと同じ本文を作る。
- [ ] 組み込みの `ticket`・`ticket-light`・`ticket-codex`・`ticket-light-codex`・`ticket-codex-claude-review`・`ticket-light-codex-claude-review` の各定義は、入力 `keep_open_issue` を宣言して `resolve` へ渡す。
- [ ] 組み込みの `reflect`・`reflect-codex` の各定義は、入力 `keep_open_issue` を宣言して `links` と `open` へ渡す。
- [ ] 上の 8 つの組み込みの定義は、すべて `flow check` を通る。
- [ ] `flow start` に `--input keep_open_issue=N` を渡し、使う定義がその入力を宣言していないと、実行を作らない。
- [ ] `flow start` に `--input keep_open_issue=N` を渡し、使う定義がその入力を宣言していないと、契約の `failed` の JSON を返し、終了コード 0 で終わる。
- [ ] `flow start` に `--input keep_open_issue=N` を渡し、使う定義がその入力を宣言していないと、標準エラーに、定義へ `keep_open_issue` を足す直し方を含む理由を 1 行出す。
- [ ] core は、`keep_open_issue` の宣言が無いことで開始のコマンドが契約の `failed` を返したとき、ほかの理由で開始が `failed` を返したときと同じ記録（同じ種類の保留と、接続ツールの要約を含む問いの本文）を作る。
- [ ] 直接の指示での委譲で、課題の `source_issue_scope` が `'partial'` で固定の節「# 取り込み元の Issue」の番号が課題の取り込み元の番号と同じとき、節に「閉じない」の行（`Refs #<番号>` だけを書き、`Closes`・`Fixes`・`Resolves` を書かない旨）が入る。
- [ ] 直接の指示での委譲で、課題の `source_issue_scope` が `'whole'`・`NULL` のとき、固定の節「# 取り込み元の Issue」はいまと同じ（番号と URL だけ）。
- [ ] 直接の指示での委譲で、節の番号がタスクの取り込み元の子のとき、固定の節「# 取り込み元の Issue」はいまと同じ（番号と URL だけ）。
- [ ] 直接の指示での委譲で組み立てた標準入力（`BuildDelegationStdin` の出力）の固定の節「最終報告の様式」に、「取り込み元の Issue」の節に「閉じない」の行があれば `Closes #<Issue 番号>` を書かず `Refs #<Issue 番号>` を書く、の規則が入る。
- [ ] 委譲の指示文を書く判断点の入力の、承認済みの計画の構造化した出力に `source_issue_scope` の値が載る。
- [ ] 委譲の指示文を書く判断点の指示文 `internal/invoker/prompts/j3.md` の本文に、PR の本文の Issue 参照（`Closes`・`Refs`）を brief に書かないことが入る。
- [ ] 委譲の指示文を書く判断点の指示文 `internal/invoker/prompts/j3.md` の本文に、`source_issue_scope` が `partial` の計画では brief の「範囲」に「PR の本文で取り込み元の Issue を閉じない」と書くことが入る。
- [ ] 計画を作る判断点の指示文 `internal/invoker/prompts/j2.md` の本文に、`source_issue_scope` を `partial` にする基準（計画が取り込み元の Issue の要求の一部だけを範囲にするとき）が入る。
- [ ] 計画を作る判断点の指示文 `internal/invoker/prompts/j2.md` の本文に、`source_issue_scope` を `whole` にする基準（この計画が終われば取り込み元の Issue の要求がすべて満たされるとき）が入る。
