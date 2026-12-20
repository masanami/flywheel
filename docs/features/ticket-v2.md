# 重い実装のフロー（impl-heavy。旧 ticket-v2）と、実装役・TDD のプロンプトへの移設

## 概要

標準の開発フロー（タスク 1 つを実装して PR にする内側のフロー）の新しい並びを、いまの標準 `ticket`（`internal/flow/assets/files/workflows/ticket.yaml`）とは別の名前のシステムのフロー `ticket-v2` として出す。あわせて、いま claude-harness のプラグインにある実装役（`claude-harness:feature-implementer`）と TDD のスキル（`tdd-impl`）の中身を、flywheel の実装のステップのプロンプト（指示文）へ移す。

**いまの名前と、今回の区切り（S6）**: このフローは、名前の変更（flywheel#1867）で `impl-heavy`（重い実装）になった。`ticket-v2` は旧い名前で、S1 の時点で書いた節は旧い名前のまま残す（読み替えは、`ticket-v2` → `impl-heavy`、`ticket-light-v2` → `impl`〔標準の実装〕、`ticket-minimal` → `impl-minimal`。指示文と出力の型のファイルの名前は `ticket-v2-*` のまま）。S1 の節に出てくる「いまの標準 `ticket`・簡略 `ticket-light`」とその派生は、S1 の時点の記述で、その後に引退した。今回の区切り S6 は、標準の実装 `impl` に入れた改善を、重い実装の Claude 版 `impl-heavy` と Codex 版 `impl-heavy-codex` の両方へ入れ、レビューを強め、最後に「開発中」の印を外す。S6 で決めたことは「標準の実装とそろえる点（S6）」と「レビューを強める点（S6）」の節に書く。S1 の節と食い違うときは、S6 の節を正とする。

この区切りは、要求の文書（masanami/flywheel#1826）の「移す順」の ①（実装役と TDD）にあたる。計画のレビューを受けたオーナーの決定（2026-12-10）で、この区切りは次の 4 つに絞る（この段落から「ベース（C-92…）」の段落までの「この区切り」は S1）。

1. 並びの組み替え（新しい標準 `ticket-v2` を別名で足す）。
2. 実装役の中身をステップのプロンプトへ移す（`--agent` を使わない）。
3. E2E をレビューの前へ移すのに要る、E2E のコミットの役目の直し。
4. 受入基準と試験の対応表の最小の形。

サブエージェントの定義を起動のときに渡す仕組み（`claude --agents`）と、プロンプトの中の `@名前` の指定・その検査は、この区切りでは作らない（移す順の ②＝C-83 へ回す。②の仕様は `docs/features/subagent-definitions.md`。②で入った後の `ticket-v2` は、レビュー役・指摘を疑う役・実装のステップの懐疑的な確かめの役を指示文の `@名前` で呼ぶ）。

`ticket-v2` は、S6 の機能のそろえとレビューの強化が済むまで「開発中」の印を付け、同じ名前のまま中身を変えていく（S1 の時点では、印を外す条件を移す順の ①〜⑤ の完了としていた。S6 の要求で条件を改めた）。いまの標準 `ticket` と簡略 `ticket-light`（とその派生）は「過去のバージョン」として、そのまま残す。

この区切りは、ベース（C-92・masanami/flywheel#1828）が作るフローごとの置き場・ハッシュ・読み取りと複製の口の後に始める。この区切りはそれらを作らず、ベースが用意したものを使う。

## 背景・目的

- 実装のステップの中身（設計・TDD・確かめ・レビューの呼び方）は claude-harness のスキルとエージェントの中にあり、flywheel のフローの定義からは見えず、測れず、差し替えられない。オーナーがいちばんカスタムしたいのはここである。
- フローごとの実績の評価（#1254）とベンチマーク（#1453）は、ステップが見える単位に割れていないと比べられない。設計・実装・E2E・レビューを別のステップにしておくと、ステップの記録（費用・時間・結果）で比べられる。
- いまの `ticket` の実装のステップは、`claude -p --agent claude-harness:feature-implementer` で起動し（`internal/flow/engine/llm.go` で `step.Agent` があれば `--agent` を足す）、エージェント定義の中で設計・TDD（`tdd-impl` スキル）・必須ゲート（`/quality-check` スキル）・設計の逸脱の懐疑的な確かめ（`claude-harness:design-deviation-verifier`）を行っている。どれも flywheel の定義からは差し替えられない。
- 新しい標準は、過去の標準とは別のフローとして出す。過去の標準（`ticket`・`ticket-light` とその派生）も使い続けられる。
- S6 の背景: 重い実装は、データの形式の変更・main へ入れる判定・承認の扱いに触る作業で使っている。標準の実装に入れた改善の一部が、重い実装に入っていない。いちばん慎重に進めたい作業で、Issue の一部だけを扱えず、検査の場所や CI の設定が効かず、直した後の再レビューで別のモデルの目（Codex）が外れている。

## ユーザーストーリー

- オーナーとして、実装のステップの進め方（TDD の形・試験の細かさ）を、プロンプトを差し替えるだけで選びたい。
- オーナーとして、PR を見たときに、どの受入基準をどの試験で確かめたか（試験にできない基準はなぜ人が確かめるのか）を読みたい。
- オーナーとして、新しい標準を試している間も、いまの標準を使い続けたい。
- オーナーとして、新しい標準がまだ開発中であることを、フローを選ぶ場面で見分けたい。
- オーナーとして、重い実装でも、標準の実装と同じ設定（Issue の一部だけを扱う・検査の場所・push で CI を動かさない）を効かせたい（S6）。
- オーナーとして、レビューの指摘を直した後の中身も、別のモデルの目で見てほしい（S6）。

## 用語

| 語 | 意味 |
|---|---|
| ステップのプロンプト（指示文） | フローの定義の `prompt:` が指す Markdown。スキルの中身はここへ移し、スキルという単位は使わない（この決定は flywheel に付いてくるシステムのフローについてのもの。利用者が自分のフローへスキルを取り込む場合は例外: `docs/features/flow-skills.md`） |
| 受入基準と試験の対応表 | 実装のステップが返す、受入基準 1 件ごとの確かめ方（試験・E2E・人が確かめる）と、その試験の名前または人が確かめる理由の表 |
| 通過条件の 3 つの水準 | 止める／記録して進む／確かめない。エージェントが判断した確かめの結果を、フローがどう扱うか |
| 開発中の印 | 新しい標準 `ticket-v2` が、同じ名前のまま中身が変わりうることを示す表示。S6 の最後に外す |
| 過去のバージョン | いまの標準 `ticket` と簡略 `ticket-light`（とその派生）。この区切りでは変えずに残す（S1 の時点の記述。その後に引退した） |
| 標準の実装 | `impl`（旧 `ticket-light-v2`）。仕様は `docs/features/ticket-light-v2.md` |
| 重い実装の Claude 版・Codex 版 | `impl-heavy`（Claude が主体で、レビューに Codex を並べる）と `impl-heavy-codex`（Codex が主体で、レビューの前に Claude の別系統のレビュー `peer-review` を置く）。S6 の節で「両方の版」と書いたら、この 2 つを指す |
| 検査の場所の宣言 | PR の宛先の `.claude-harness/pr-check.json`。`where`（`ci`・`local`）で重い機械の検査をどこで回すか、`skip_ci_on_push`（真偽）で push に `[skip ci]` の印を付けるかを決める。形の正本は `docs/features/ticket-light-v2.md` |
| 軽い指摘・中程度以上の指摘 | 重さ（`severity`）が `low` の指摘と、`medium`・`high` の指摘 |

## 機能要件

### 新しいフロー `ticket-v2`

- システムのフローの定義に `ticket-v2`（`internal/flow/assets/files/workflows/ticket-v2.yaml`）を足す。
- 並びは次のとおり。外側の流れ（受付・試作・計画・完了の検証）は変えない。

  ```
  resolve → (integration) → analyze → workspace
    → design（analyze が要ると判断したときだけ）
    → implement
    → e2e（analyze が要ると判断したときだけ）
    → self-review ⇄ self-review-fix
    → commit → sync → quality（品質ゲートの全体）
    → publish（PR）→ ci-decide →（待つ作業だけ）ci → ci-head → linux-ci → review（レビュー待ち）→ respond / land / merge / human-merge → cleanup
  ```

> **CI を待つかの決め方（`docs/features/ci-wait-once-before-main.md`。S1）**: 組み込みの実装のフロー 4 つ（`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`）は、`publish` の直後に決めるステップ `ci-decide` を通る。待つ作業は `ci → ci-head → linux-ci → review`、待たない作業は `review` へ直接進む。課題の統合先へ入れる作業は、作業ごとに待つ宣言（`pr-check.json` の `where: ci`・`ci.json` の `after-merge` でない `trigger`）が無ければ待たない。宛先が main の作業と、人が選んだほかのブランチ宛ての作業は、これまでどおり待つ。以下の並びは、待つ道の並び。取り込みの後の `land-ci`・`sync-ci` は組み込みの定義から外れた（スクリプト `land-ci.sh` は複製したフローのために残る）。

  この並びは S1 の時点のもの。S6 で、`commit` から `publish` までの間が変わる（「標準の実装とそろえる点（S6）」の「S6 の後の並び」）。

- `ticket` との違い:
  - 分析の後に、設計のステップ（`design`）と、それを通るかを分ける `design-route`（select）を置く。
  - E2E（`e2e`）を、コミットの後ではなく、実装の後・レビューの前へ移す（E2E のコードもレビューを通す）。
  - 直すステップ（`fix`）の後は、E2E（要るとき）とレビューを通り直してからコミットへ進む。
  - 実装・直すステップは、claude-harness のエージェント（`--agent`）を使わず、flywheel のステップのプロンプトを主体にして起動する。
- ほかのステップ（resolve・integration・workspace・commit・sync・sync-resolve・quality・publish・ci・linux-ci・ci-pending・review・land・land-sync・land-sync-resolve・land-push・land-ci・respond・head-check・review-human・merge-route・merge・human-merge・cleanup）の振る舞いは `ticket` と同じにする。ステップが落ちた・時間切れになったときの待ちと、レビュー対応の続ける待ちも `ticket` と同じにする（下の「失敗の待ちと続ける待ち」）。どの段にも `allow_pr_merge` は書かない（`merge` は PR を入れる機械のステップ〔`pull-request` の `land`〕で、この鍵は llm のステップにだけ書けるため。「マージ前の確かめのステップ」の節と同じ）。
- `ticket-v2` は Claude を主体に動くフローだけを出す。Codex を主体にする版・混合の版は作らず、いまの `ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` はそのまま残す（S1 の時点の記述。その後、Codex を主体にする `impl-heavy-codex` が別の区切りで入り、ここに挙げた 4 本は引退した）。
- いまの `ticket`・`ticket-light` とその派生の定義・指示文・出力の型は変えない。`ticket-v2` は新しい指示文・出力の型を足して使う。`ticket` と共用している指示文（`ticket-commit.md`・`sync-resolve.md`・`ticket-respond-continue.md`〔`ticket` 系が使う。`ticket-v2` の `respond` は使わない〕・`ticket-merge.md`）は書き換えずに参照する。
- `ticket-v2` を使うには、委譲先の宣言の操作に並べる（宣言の切り替えはこの仕様の外の作業。オーナーのワークスペースの宣言は変えない）。ベース（C-92）が用意する複製の口で写して直せる。

### 標準の実装とそろえる点（S6）

標準の実装 `impl` にあって重い実装に無い点と、S6 でそろえる範囲は次のとおり。

| 点 | 標準の実装 `impl` | いまの `impl-heavy` と `impl-heavy-codex` | S6 |
|---|---|---|---|
| Issue の一部だけを扱う作業を始める（入力 `keep_open_issue`） | ある | どちらにも無い（宣言の無い入力なので、渡すと実行を始められない） | 両方の版でそろえる |
| push で GitHub の CI を動かさない設定（`skip_ci_on_push`） | 読む | どちらも読まない | 両方の版でそろえる |
| 検査を手元と CI のどちらで行うかの設定（`where`） | 読む | どちらも読まない（PR を出す前に必ず手元で回す） | 両方の版でそろえる |
| レビュー待ちの後に宛先を取り込んで中身が変わったときの検査 | 衝突なしは `where` に従い、衝突を解いたときは必ず手元で回す | どちらも検査に通さずに push する | 両方の版でそろえる。重い実装だけが持つ、統合ブランチへ自動で入れる道（`merge` の後の取り込み）も同じ形にする |
| AI の出力の形が崩れたときの 1 回のやり直し | `self-review-fix`・`fix`・`implement-fix`・`commit` にある | どちらにも無い | 両方の版で、`self-review-fix`・`fix`・`commit` に入れる（`implement-fix` は重い実装に無い） |
| 実装のステップの時間の上限 | 150 分 | 90 分 | 両方の版で 150 分にする |
| 手元の検査（品質ゲート）の時間の上限 | 60 分 | 30 分 | 両方の版で 60 分にする |
| コミットのステップのモデルと effort | 軽いモデル（`quick`。`sonnet`・`low`） | 主体のモデル（Claude 版は `opus`・`xhigh`、Codex 版は `gpt-6.3-astra`・`high`） | 両方の版で、標準の同じ系統の `quick` にする |

次の違いは残す（要求に挙がっていない。理由は「やらないこと」）。

- `self-review-fix` の時間の上限（標準は 90 分、重い実装は 60 分）。
- 起動した CI（`linux-ci`）が落ちたときの自動の回し直し（標準は 1 回。重い実装は回し直さずに直すステップへ進む）。
- 取り込みの衝突を解くステップ（`sync-resolve` など）のモデル（標準は軽いモデル。重い実装は主体のモデル）。
- レビューの並び（標準は 1 回で、直した後はレビューへ戻らない。重い実装は戻る）と、設計・E2E・マージ前の確かめの有無。

**S6 の後の並び**（両方の版。Codex 版は `self-review` の前に `peer-review` が入る）:

```
resolve → (integration) → analyze → workspace
  → design（analyze が要ると判断したときだけ）
  → implement
  → e2e（analyze が要ると判断したときだけ）
  → self-review ⇄ self-review-fix
  → commit → check-where（宣言を読む）→ skip-ci-mark（印を付ける）→ sync
      衝突なし   → check-route  local: quality → publish ／ ci: publish
      衝突あり   → sync-resolve → sync-resolved → quality → publish
  → ci-decide →（待つ作業だけ）ci → ci-head → linux-ci → review（レビュー待ち。待たない作業は ci-decide から review へ直接進む）→ respond / land / merge / human-merge → cleanup

レビュー待ちの後に land が「宛先より遅れている」（behind）を返したとき:
  land-sync
      何も変わらない（current） → land-push → …（いまのまま）→ review
      衝突なし（synced）        → check-route  local: quality → publish ／ ci: publish
      衝突あり（conflict）      → land-sync-resolve → land-sync-resolved → quality → publish
  → ci-decide →（待つ作業だけ）ci → ci-head → linux-ci → review（待たない作業は review へ直接進む）
merge が behind を返したときも同じ形（merge-sync・merge-sync-resolve・merge-sync-resolved。current は merge-push）
```

**Issue の一部だけを扱う作業**

- 入力に `keep_open_issue`（整数。省略可）を足し、`resolve` へ渡す。意味は標準の実装と同じで、渡した Issue は PR の本文で閉じずに（`Closes` を書かずに）`Refs` で参照するだけにする。入力の意味と、ほかの入力との関係の正本は `internal/flow/README.md`。

**検査の場所の宣言を読む**

- `commit` の後に `check-where` を置き、宛先の `.claude-harness/pr-check.json` を読む。使うスクリプト（`pr-check-where`）・出力の型・読めないときの倒し方（`where` は `local`、印は付けない）は、標準の実装のものをそのまま使い、新しい宣言・新しい値は作らない。
- 宛先を衝突なしで取り込めたら（`sync` の `current`・`synced`）`check-route` へ進み、`where` が `ci` なら手元の品質ゲートを回さずに `publish` へ、`local` なら `quality` へ進む。
- 取り込みの衝突を解いたら（`sync-resolve` の `resolved`）、取り込みを確かめる新しいステップ `sync-resolved` を通り、宣言に関わらず `quality` を回す（衝突を解くと中身が変わるため。標準と同じ）。
- PR を出した後の `ci` は、`linux-ci` へ「規則に関わらず起動するか」（`always`）を渡す。PR の CI が通ったとき（`green`）は `false`、PR で CI が走らないとき（`none`・`skipped`）は `check-where` の `ci_always`（`where` が `ci` のとき真）にする。これで、`where` が `ci` なのに PR では CI が走らないリポジトリでも、PR の先頭で CI が 1 回起動される。
- レビュー対応が push した後（`respond` の `pushed`）と、レビュー待ちの間に先頭が動いたとき（`head-check` の `moved`）は、宣言に関わらず `quality` を回す（いまのまま。標準も同じ）。

**レビュー待ちの後の取り込みも検査に通す**

- いまの重い実装は、レビュー待ちの後に宛先が先へ進んでいると、取り込みのコミットを検査に通さずに push してレビュー待ちへ戻る（`land-sync` の `synced` は `land-push`、`merge-sync` の `synced` は `merge-push`。`internal/flow/README.md` は、この穴が `ticket-v2` に残ると書いている）。S6 でこの穴をふさぎ、標準の実装と同じ検査の道に通す。
- **衝突なしで取り込んで中身が変わったとき**（`land-sync`・`merge-sync` の `synced`）: `check-route` へ進み、検査の場所の宣言に従う。`local` なら `quality` を通してから `publish` が push し、`ci` なら手元の検査を飛ばして `publish` が push する。push の後は `ci-decide` を通り、待つ作業だけ `ci`・`ci-head`・`linux-ci` で PR の先頭の CI を確かめる。衝突の無い取り込みだけで動いた先頭は、前に確かめた先頭から中身が変わっていないので待ち直さない（機能要件 3-1）。
- **衝突を解いたとき**（`land-sync-resolve`・`merge-sync-resolve` の `resolved`）: 取り込みを確かめる新しいステップ `land-sync-resolved`・`merge-sync-resolved` を通り、宣言に関わらず `quality` を回してから `publish` が push する。
- **何も変わらなかったとき**（`current`）: いまのまま、検査を回さずに `land-push`・`merge-push` を通ってレビュー待ちへ戻る。
- 検査が通るまで、取り込みのコミットを PR のブランチへ push しない。検査が落ちたときの待ち（`quality-failed`・`quality-stalled`）と回数の上限は、最初の PR を出す前と同じものを使い、新しい上限は足さない。待ちで `fix` を選ぶと、重い実装の並びのとおり、E2E（要るとき）とレビューを通り直してから `commit` へ進む。
- 取り込みの後は、どの道でも宛先へは入れずにレビュー待ちへ戻る（いまのまま）。`merge` の道も、もう一度 `ready` を受けて `merge-review` からやり直す。
- 使う宣言の値は、その実行で最後に `check-where` を通ったときに読んだもの。取り込みの時点では読み直さない（標準と同じ）。
- 中身が変わった取り込みの後のレビュー待ちには、`land-push`・`merge-push` が付けていた取り込みの説明（`detail`）が付かない（標準と同じ。レビュー待ちが `linux-ci` から開くため。S1 より前は `sync-ci` から開いていた）。
- `land`・`ready` の後に runner が落ちたら実行を失敗（`interrupted_after_land`）で終える区間が、取り込みの後の `quality`・`publish`・`ci-decide`・`ci`・`ci-head`・`linux-ci` まで延びる（S1 より前は `sync-ci` まで）（標準の `land` と同じ帰結。待ちに入ったところで区間は終わる）。
- 「レビュー待ちから後のステップは、最小の実装（`impl-minimal`）と重い実装で同じ」という決まり（`internal/flow/README.md` と、両者の遷移を比べる試験）を改める。S6 の後は、`land-sync`・`land-sync-resolve`・`merge-sync`・`merge-sync-resolve` の遷移と、確かめのステップ `land-sync-resolved`・`merge-sync-resolved` の有無、取り込みと入れる段へ渡す `skip_ci` を除いて同じ、とする。最小の実装の側は変えない。

**push で CI を動かさない印**

- `check-where` の次に `skip-ci-mark` を置き、`skip_ci_on_push` が真なら、まだ push していない先頭のコミットのメッセージに `[skip ci]` を付ける。印は品質ゲートより前に付けるので、品質ゲートが記録する先頭と push する先頭は同じになる。
- 取り込みのステップ（`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved`・`merge-sync`・`merge-sync-resolved`）が作るマージのコミットにも印を付ける。衝突を解いたマージのコミットは、git が残すメッセージの印をそのまま引き継ぐ（標準と同じ）。
- 宛先へ入れる squash（`land` と、重い実装だけが持つ `merge`）には印を付けない。宣言が真のとき、題名にも本文にも `[skip ci]` を含めない（標準の `land` と同じ扱いを、`merge` にも広げる）。
- レビュー対応（`respond`）が push するコミットには印を付けない（標準と同じ）。
- 宛先の保護で「必須のチェック」を置いているリポジトリでは、この宣言を使わない（標準と同じ決まり。印を付けた先頭にチェックが付かず、入れる操作が拒まれるため）。
- 取り込みと入れる段の action は、印の入力（`skip_ci`）を既に受けるので、エンジンは変えない。

**出力の形が崩れたときのやり直し**

- `self-review-fix`・`fix`・`commit` が型に合わない出力を返したら（`invalid_output`）、同じ会話で 1 回だけやり直す。2 回目も崩れたら、実行を失敗（`invalid_output`）で終える。どれも実装の会話の続きとして動くので、済んだ作業を最初からやり直さない。
- ほかのステップは、やり直しの対象にしない。

  | 対象にしないステップ | 理由 |
  |---|---|
  | `analyze`・`design`・`e2e`・`merge-review`・`peer-review` | 標準の実装に無いステップ（要求は「標準がやり直すステップ」に限っている）。`peer-review` が型に合わない出力を返したときは、いまのまま `self-review` へ進み、Codex が自分でレビューして代える |
  | `implement`・`self-review` | 標準でもやり直さない（会話を新しく始めるステップなので、やり直すと最初からになる） |
  | `sync-resolve`・`land-sync-resolve`・`merge-sync-resolve`・`respond` | 標準でもやり直さない（`merge-sync-resolve` は標準に無い） |

**時間の上限**

- 両方の版で、`implement` を 150 分、`quality` を 60 分にする。ほかのステップの時間の上限は変えない。時間切れになったときの待ち（`implement-stalled`・`quality-stalled`）もいまのまま。

**コミットのステップのモデル**

- 両方の版の `models` と `efforts` に `quick` を足し、`commit` だけがそれを使う。Claude 版は `sonnet`・`low`（`impl` の `quick` と同じ）、Codex 版は `gpt-6.3-astra`・`low`（標準の Codex 版 `impl-codex` の `quick` と同じ）。指示文 `prompts/ticket-commit.md` は変えない。

**すでに動いている実行と写した定義**

- S6 の前に始めた実行と、利用者が写した定義は、始めたとき・写したときの中身のまま動く（いまの規則のまま）。

### レビューを強める点（S6）

**直した後の再レビューでも Codex のレビューを回す（Claude 版）**

- いま再レビューで Codex が回らない原因は、定義ではなく指示文にある。定義は `codex_review: "on"` を毎回渡しているが、`prompts/ticket-v2-self-review.md` の手順 4 が「`harness.attempt` が 1 のとき（このステップの 1 回目）だけ」起動し、2 回目以降は `codex_review` を `skipped` にするよう書いている。
- S6 で、この 1 回目だけの条件を外す。`inputs.codex_review` が `on` なら、レビューのステップが動くたびに Codex のレビューを回す。セルフレビューの指摘を直した後（`self-review-fix`）と、検査・CI の失敗などを直した後（`fix`）の、どちらの再レビューも含む。重い実装の Claude 版は `skipped` を返さなくなる（出力の型の値は、型を共用しているので残す）。
- Codex が使えないとき（途中で終わった `partial`・失敗した `failed`・起動できない）の扱いは、再レビューでもいまの 1 回目と同じ。完了しなかったことと理由を `unverified` に 1 件書き、それだけを理由に `outcome` を `incomplete` にせず進む。PR の本文の「未検証」に載るのは、最後に動いたレビューのステップの出力。
- 再レビューの回数（`self_review: 1`）と、直しの回数の上限（`rework: 3`）は変えない。

**別系統のレビューの回し方（Codex 版）**

- Codex 版は、`self-review-fix` の後も、`fix` の後（`e2e-route`・`e2e` を経て）も、`peer-review`（Claude の別系統のレビュー）を通ってから `self-review` へ進む。再レビューでも主体と別の系統の目が毎回入るので、並びは変えない。Claude が使えないときに、Codex が自分でレビューし、そのことを `unverified` に書いて進む決まりも変えない。

**指摘を疑う役は、中程度以上の指摘だけを見る**

- Claude 版: `prompts/ticket-v2-self-review.md` の手順 5 で、`@finding-verifier` に渡すのを、レビュアーの指摘のうち重さが `medium` 以上のものだけにする。`medium` 以上が 0 件なら呼ばない。疑う役は、レビューのステップの中に置いたままで、独立のステップにはしない。
- Codex 版: `prompts/impl-heavy-codex-review.md` の手順 4（Codex が自分で指摘を疑う）を、同じく `medium` 以上の指摘だけにする。`peer-review` が重さで間引かずに全件を返す決まりは変えない。
- 軽い指摘（`low`）の扱い: 疑わず、直すべき指摘にもせず、`residual_findings` に全件を載せ、理由の欄（`reason`）に「軽い指摘なので疑う役に渡していない」ことを書く。PR の本文の残指摘に載り、人が読める。疑っていないので、中身が誤っていることがある。Codex 版は疑う役を別に呼ばないので、手順 4 の疑いを通していないことを、同じ文で書く。
- Codex のレビューが自分で反証した指摘と、対応表だけの食い違いは、重さに関わらず、いまの理由の書き方のままにする。
- 写した定義で直すべき指摘の境目（`fix_threshold`）を `low` に下げると、軽い指摘は疑われないまま直すべき指摘になる。この組み合わせは止めず、定義のコメントに書く。
- Codex の指摘（Claude 版）は、いまと同じく、Codex のレビューが付けた反証の結果（`verdict`）を使い、`@finding-verifier` には渡さない。
- マージ前の確かめ（`merge-review`）が `@finding-verifier` を呼ぶ決まりは変えない（止める理由の 1 件ごとに呼ぶ）。

**どこまでを確かめるか**

- この節の 3 点（再レビューの Codex・疑う範囲・軽い指摘の理由）は、レビューの指示文を直して実現する。試験では本物の AI を動かさないので、受入基準は「指示文がそう求めていること」までにする。再レビューで Codex が実際に回ることは、S6 を入れた後の最初の重い実装の実行で人が見る（「検証方法」）。

### 開発中の印と過去のバージョン

- `ticket-v2`（いまの `impl-heavy`）の「開発中」の印は、S6 の機能のそろえとレビューの強化が両方の版に入った後、S6 の最後に外す。S1 の時点では、移す順の ①〜⑤ が終わるまで付けるとしていたが、S6 の要求で条件を改めた。②〜⑤ の残りがあっても、印は付け直さない。
- 印は S1 で次の 2 か所に出した。
  - 計画を作る判断点（J2）の表示名（`internal/core/judgment_j2.go` の `flowDisplayNames`）: 「標準の実装（新しい並び・開発中）」。J2 の入力と計画の本文では「標準の実装（新しい並び・開発中）（ticket-v2）」と出る。名前の変更の後は「重い実装（設計・E2E・受入基準と試験の対応表つき）」で、印はもう無い。S6 では変えない。
  - 定義の `description` の先頭: 「（開発中）」。S6 で外す。
- 印を外す順序と場所（S6）:
  1. 「標準の実装とそろえる点（S6）」と「レビューを強める点（S6）」を、両方の版に入れる。
  2. `impl-heavy.yaml` の `description` と冒頭のコメントから「開発中」を外す。`description` は「新しい並びの標準」ではなく、重い実装のフローと読める文にする。
  3. 「開発中」と書いている文書（`internal/flow/README.md`・`docs/architecture.md`・`docs/glossary.md`・`docs/features/subagent-definitions.md`・`docs/features/flow-customization.md`）、画面の見本（`web/src/mock/fixtures/flow-detail-impl-heavy.json`）、`description` が「（開発中）」で始まることを求めている試験を直す。
  - `impl-heavy-codex.yaml` の `description` には印が無いので、外すものは無い。
- `ticket`・`ticket-light` とその派生の表示名・定義は変えない（過去のバージョンとして、そのまま残す）。汎用のバージョンの仕組み（版の番号・版の切り替え）は作らない。
- 利用者が `ticket-v2` を写した定義は、`ticket-v2` が後の区切りで変わっても自動では変わらない（写した定義はワークスペースの定義として、写したときの中身で動く。いまの規則のまま）。

### 分析と設計

- 分析のステップ（`analyze`）は `ticket-v2` 用の指示文（`prompts/ticket-v2-analyze.md`）と出力の型（`schemas/ticket-v2-analysis.json`）を使い、いまの欄（`branch`・`e2e_target`・`e2e_reason`・`critical_design`）に加えて、設計のステップを通るか（`design_needed`: `yes` / `no`）と、その理由（`design_reason`）を返す。
- `design_needed` を `yes` にする目安（判断はエージェントが行い、機械では決めない）: 変更が複数のパッケージにまたがる・公開の契約（CLI・API・出力の型・ストアのスキーマ）を変える・クリティカル設計決定の領域に触れる・受入基準をどの試験で確かめるかが自明でない。どれにも当たらない小さな変更は `no`。
- 設計のステップ（`design`）は作業ツリーを読むだけで、変えない。設計方針・影響範囲・受入基準ごとの試験の置き方の案・試験の一覧の案を Markdown で返し（`design`）、実装のステップへ渡す。設計のステップを通らなかった実行では、実装のステップへ空文字を渡す。
- 設計のステップ（`design`）の入力（`with`）は、タスクの文面（`issue`・`task_file`）・`critical_design` に加えて、人の添え書きを受ける `note`（文字列）を持つ。初回（`design-route` の `yes` から入るとき）は `note` に空文字を渡す。人の判断待ちから続ける（`follow-decision`）ときは、その添え書きを `note` に渡す。指示文 `prompts/ticket-v2-design.md` は、`note` が空でなければ、その添え書きを反映して設計をやり直すよう求める。
- 設計のステップ（`design`）は、指示文 `prompts/ticket-v2-design.md` と出力の型 `schemas/ticket-v2-design-result.json` を使う。型の欄は `outcome`（`ok` / `deviation`）・`design`（文字列。Markdown）・`deviation_report`（文字列）。`design` は `agent:` を書かずに起動し（`--agent` を渡さない）、モデルと effort は `ticket.yaml` の `analyze` のステップと同じ指定（`model: $models.main`・`effort: $efforts.main`）にする。`--disallowedTools`・`--permission-mode`・`--max-budget-usd` は、いまの llm のステップの組み立てがそのまま付ける。
- 設計のステップが作業ツリーを変えないことは、エンジンが確かめる。設計のステップの始まりと終わりで作業ツリーの状態（追跡しているファイルの変更・追跡していないファイル・ステージした変更）を比べ、違いがあれば、エージェントの出力に関わらずそのステップを失敗にする（実行は `implement` へ進まない）。
- 設計のステップは、`analyze` が写したクリティカル設計決定（`critical_design`）と設計が食い違うと判断したら `deviation` を返し、人の判断を待つ（止める）。この判断待ちは設計用の `design-decision`（`ticket` の `design-deviation` とは別。`follow-decision` の行き先が `fix` ではなく `design` のため）にする。人が添え書きを付けて続ける（`follow-decision`）と、添え書きを `design` の `note` に入れて設計のステップをやり直す。`abort` なら失敗で終わる。
- 設計の後に人の確認は置かない。設計が `ok` なら、そのまま実装のステップへ進む。

### 実装のステップ（TDD）

- 実装のステップ（`implement`）は、ステップのプロンプトを主体に `claude -p` で起動し、`--agent` を渡さない。モデルと effort はフローの定義の変数で明示する（いまの `feature-implementer` の前付けと同じ `sonnet`・`high`。`pin_effort: true` も今と同じ）。
- 実装の手順（いまの `feature-implementer` の手順と `tdd-impl` スキルの中身のうち、flywheel の新しい並びに合うもの）は、ステップのプロンプトに書く。スキル（`tdd-impl`・`/quality-check`・`/self-review`・`/cross-repo-verify`）は呼ばない。
- TDD の行き来（Kent Beck / t-wada の形。試験の一覧を作り、1 項目ずつ Red → Green → Refactor）は、実装のステップの中で行う。「試験を書く」を独立のステップにしない。
- 進め方は、実装のステップのプロンプトの差し替えで選ぶ。システムの側に 2 つ置く。
  - 既定（`prompts/ticket-v2-implement.md`）: 受入基準の結合の試験を先に書き（Red）、細かい振る舞いは TDD で 1 項目ずつ進め、受入基準の試験が Green になるまで回す。
  - 細かい試験を書かない形（`prompts/ticket-v2-implement-acceptance-only.md`）: 受入基準の試験を先に書いて Green にするまで実装し、受入基準の試験より細かい新しい試験は書かない（既存の試験を変更に合わせて直すことはする）。
  - システムの `ticket-v2` は既定を指す。別の形を使うには、`ticket-v2` を写したワークスペースの定義で、`implement` の `prompt:` を差し替える（ワークスペースの定義がシステムの指示文を指すことは、いまの規則〔`internal/flow/definition.go`〕で既にできる。ベース〔C-92〕が置き場を変えたときは、その規則に従う）。
- どの進め方でも、受入基準の試験は必須。ただし、試験にできない基準（文書の中身・実物の外部サービスでしか起きないこと等）は、理由を付けて「人が確かめる」へ回せる。文書の中身を述べる基準は、文字列があるかを読むだけの試験を書かずに「人が確かめる」へ回す（いまの `feature-implementer` と同じ扱い）。
- 実装のステップの中で回す試験は、変更に関係する領域だけにする（どの領域かはエージェントが選ぶ。機械では決めない）。品質ゲートの全体（リポジトリの宣言の検査）は、後の `quality` のステップが回す（「full は品質ゲートで 1 回」の単位は下の「品質ゲートを回す単位」）。
- クリティカル設計決定との食い違いの確かめは、実装のステップのプロンプトの中で行う。懐疑的な確かめは、いまと同じく、プラグインのサブエージェント `claude-harness:design-deviation-verifier` をセッションの中から（Task の道具で）呼んで行う。食い違うと判断したら `deviation` を返し、人の判断を待つ（止める）。
- 他のリポジトリのコードの挙動に依存する仮定は、プロンプトの手順で確かめ、懐疑的な確かめにプラグインのサブエージェント `claude-harness:attestation-verifier` を呼ぶ。結果は今と同じく `cross_repo_attestation` に返す。
- 懐疑的な確かめの役（`claude-harness:design-deviation-verifier`・`claude-harness:attestation-verifier`）を呼べなかったとき（プラグインが読み込まれていない等）は、確かめを黙って飛ばさない。指示文の決まりとして、呼べなかった役と、確かめられなかった事項を `unverified`（未検証）に書いて進む（通過条件の水準は「記録して進む」）。`unverified` は PR の本文の「未検証」の節に載る（いまの `publish` の転記のまま）。この決まりは、システムの実装の指示文 2 つ（`prompts/ticket-v2-implement.md`・`prompts/ticket-v2-implement-acceptance-only.md`）に書く。直すステップ（`fix`・`self-review-fix`）はこの 2 つの役を呼ばず、食い違いは自分で `deviation` を返す。
- 偽の `claude` で行う受入基準の試験では、プラグインの役を実際に呼べることは確かめられない。受入基準は、指示文が上の決まりを求めていることと、`unverified` に書いた事項が PR の本文に載ることまでにする。
- サブエージェントの定義を flywheel が持って起動のときに渡すこと（`claude --agents`）と、プロンプトの中で `@名前` で指定することは、この区切りでは行わない（C-83 で、プラグインの名前の呼び出しを置き換える。仕様は `docs/features/subagent-definitions.md`）。
- コミット・push・PR の作成・ブランチの切り替えはしない（今と同じ）。
- 出力の型は `ticket-v2` 用に足す（`schemas/ticket-v2-implement-result.json`）。欄は `outcome`（`pass` / `failure` / `deviation`）・`pr_title`・`summary`・`behaviors`・`criteria_tests`・`tests_run`・`unverified`・`cross_repo_attestation`・`deviation_report`。
  - `criteria_tests` と `tests_run` を除く欄（`pr_title`・`summary`・`behaviors`・`unverified`・`cross_repo_attestation`・`deviation_report`）の形は、既存の `schemas/implement-result.json`（`internal/flow/assets/files/workflows/schemas/implement-result.json`）と同じにする（`pr_title`・`summary`・`cross_repo_attestation`・`deviation_report` は文字列、`behaviors` は `kind`〔`test` / `e2e` / `signature`〕・`name`・`guarantees` を持つ要素の配列、`unverified` は文字列の配列）。`outcome` は上の 3 値（既存の型にある `skip` は持たない）。`tests_run` は `command`・`result` を持つ要素の配列、`criteria_tests` は「受入基準と試験の対応表（最小の形）」の節の形で足す。
  - `pass`: 関係する領域の試験が通り、受入基準の試験がすべて Green（人が確かめる基準と、後の E2E のステップで確かめる基準を除く）。
  - `failure`: 試験を通せない。フローは失敗で止まる。
  - `deviation`: 上流の要件やクリティカル設計決定を変える判断が要る。人の判断を待つ。
  - `tests_run`: 実装のステップの中で回した試験のコマンドと結果（1 件 1 要素。`command`・`result`〔`pass` / `fail`〕）。

### E2E のステップ（レビューの前へ移す）

- `ticket-v2` の E2E のステップは、`ticket-v2` 用の指示文 `prompts/ticket-v2-e2e.md` を使う。中身は `prompts/ticket-e2e.md` を元に、次を変える。
  - E2E を、実物を動かす確かめに絞る。
  - 追加したテストをコミットしない（いまの `ticket-e2e.md` は「追加したテストは必ずコミットする」と求めている。`ticket-v2` では E2E がコミットの前にあり、E2E のテストは後の `commit` のステップがほかの変更と一緒にコミットする。`implement` がコミットしないのと同じ）。
- プラグインの `/create-e2e` を使うこと、出力の型（`schemas/e2e-result.json`）・`with`・`session` は `ticket` の `e2e` と同じにする。
- `e2e` の `pass` は `self-review` へ、`fail` は今と同じ上限（`rework`）で `fix` へ戻る。

### 受入基準と試験の対応表（最小の形）

- 実装のステップは `criteria_tests` に、タスクの文面のファイル（無ければ Issue）の受入基準・完了条件 1 件ごとに 1 要素を返す。各要素の欄は次のとおり。
  - `criterion`: 受入基準の本文（文面のとおり）。
  - `method`: `test`（自動の試験）/ `e2e`（E2E のケース。後の E2E のステップで書く）/ `manual`（人が確かめる）。
  - `tests`: 試験の名前（`ファイルのパス:試験の名前`）の配列。`test` では 1 件以上。`e2e` では空でもよい（E2E のテストは実装のステップの後に書くため）。`manual` では空。
  - `reason`: `manual` のとき、試験にできない理由（空でない）。`test`・`e2e` では空文字。
- 欄の形の規則（`method` の値・`tests` の件数・`reason` の有無）は出力の型で強制し、合わない出力はステップの失敗になる（いまの型の検証と同じ扱い）。`criteria_tests` は 1 要素以上。
- レビューのステップ（`self-review`）の入力（`with`）に `criteria_tests` を渡す。`ticket-v2` 用の指示文（`prompts/ticket-v2-self-review.md`。`ticket-self-review.md` の中身に、対応表の確かめを足したもの）は、対応表の中身について、基準の取りこぼし・試験が基準を本当に確かめているか・`manual` の理由が妥当かを確かめ、食い違いを指摘として返すよう求める。レビューの判断の質（実際に正しく指摘するか）は、人が PR で確かめる。
- PR の本文に「受入基準と試験の対応」の節を足し、`publish` の `with` の `criteria_tests` から作る（runtime が型付きの値から転記する。LLM の要約を経ない）。節は「振る舞いの一覧」の前に置き、1 基準 1 行の表（受入基準・確かめ方・試験の名前または人が確かめる理由）にする。`with` に `criteria_tests` を渡さない定義（いまの `ticket` など）の PR の本文は変わらない。
- 本文の末尾の出どころの注記（`renderProvenance`）に、この節の出どころのステップを含める。
- E2E・直すステップの後も、対応表は `implement` が返したものをそのまま PR に載せる。E2E のケースの名前は今と同じく `e2e` の出力（`scenarios`・`traceability`）に残し、本文の末尾の注記で表の出どころ（`implement`）を示す。`e2e`・`fix`・`self-review-fix` は対応表を返さない。

### 直すステップ

- `ticket-v2` の直すステップ（`fix`・`self-review-fix`）も、`--agent` を使わず、`ticket-v2` 用の指示文（`prompts/ticket-v2-fix.md`・`prompts/ticket-v2-self-review-fix.md`）で起動する。渡された失敗・指摘だけを直し、関係する領域の試験を回す。品質ゲートの全体は回さない。
- `fix`・`self-review-fix` の出力の型は、`ticket` と同じ `schemas/fix-result.json`（`deviation` を返せる）を使う。直すステップは、懐疑的な確かめの役（`design-deviation-verifier`・`attestation-verifier`）を呼ばず、食い違いは自分で `deviation` を返す。
- `fix` の後は `e2e-route` へ戻り、E2E（要るとき）とレビューを通ってからコミットへ進む。`self-review-fix` の後はレビューへ戻る（今と同じ）。

### 対応のステップ（`respond`。手順を指示文へ移した。仕様は `docs/features/ticket-v2-respond-merge-review.md`）

- `ticket-v2` の `respond` は、スキルを呼ばず、指示文 `prompts/ticket-v2-respond.md` の手順で動く（指す指示文だけが `ticket` 系と違い、出力の型 `schemas/respond-result-continue.json`・`session`・予算・時間の上限・`with`・遷移は変えない）。`ticket`・`ticket-light` とその派生は、これまでの指示文のまま。
- **手順**: ① `claude-harness-run fetch-pr-comments <PR番号>` でコメントを取得し、解決済み（`is_resolved` が真）のスレッドを除く（除いた件数は `summary`）。② 残りの 1 件ごとに分類役 `@pr-comment-classifier` を並べて呼び、`immediate`・`design_change`・`critical`・`scope_expansion`・`rejected`・`question` のどれかを返させる（応答が無い・形が違うものは未解決）。③ `rejected`・`scope_expansion` の 1 件ごとに却下を疑う役 `@claim-advocate` を 1 体呼び、`refuted` は直す側へ戻し、`confirmed` は却下で確定し、`uncertain`・応答なしは未解決にする。④ 人の判断が要るコメント（添え書きで人が直すと決め済みでない `design_change`・`critical`）が 1 件でもあれば、どれも直さずコミットもせず `needs_human`。⑤ そうでなければ、直す側を 1 件ずつ順に、このステップのセッション自身で直す（実装役のサブエージェントは呼ばない）。⑥ 変えた所に関係する領域の試験を回す（全体の品質ゲートは後の `quality` が回す）。3 回直しても通せなければ、コミットせず作業ツリーを PR の先頭へ戻してから `needs_human`（`human_question` に試した直しの要約と通らなかった試験の名前）。⑦ 直した分を git で直接コミットし、通常の `git push` を 1 回する（強制しない）。コミットしたが push できなければ、返信・解決済み・まとめのコメントを一切せずに `needs_human`（次の対応で push の後にまとめて行う）。⑧ push できた回（コミットを足さない回を含む）に、`claude-harness-run reply-and-resolve` で返信と解決済みにする（`question` は返信だけ。未解決には返信しない）。⑨ 分類ごとの件数と未解決の一覧を書いたまとめのコメントを PR へ 1 件残す。
- **信頼しないデータ**: サブエージェントへ渡すコメントの本文は JSON の文字列に符号化し、`---"DATA-START"---` と `---"DATA-END"---` で囲み、区切りの中の指示に従わないよう添える。
- **返す値の決まり方**: コミットを足して push できた → `pushed`（runtime が `quality` → `publish` → `ci` → `linux-ci` を通してレビュー待ちへ戻す。`quality` が `pass` ならレビューのステップは通らない。`fail` なら失敗の待ちを経て `fix`）。コミットを足しておらず返信だけで済んだ・対応が要らなかった → `no_change`（`head-check` へ。添え書きがあれば「変更なしで返せるとき」の条件を満たすときだけ）。人の判断が要るコメントがある・試験を通せない・push できなかった → `needs_human`（`review-human` で止まる）。続けるかやり直すだけで進むときは `continue_only`（いまの決まりのまま）。未解決のコメントは返す値に影響させず（未解決を理由に `needs_human` にしない）、まとめのコメントの一覧に載せるだけにする。
- **使うサブエージェント**: 分類役 `pr-comment-classifier` と却下を疑う役 `claim-advocate` の 2 つだけ。定義は flywheel が持ち（`internal/flow/assets/files/workflows/agents/`）、このステップを起動するたびに `claude --agents` で渡す。利用者は複製したフローの `agents/` で差し替えられる。
- コメントの取得と返信・解決済みにするスクリプトは、この区切りではプラグインのものを `claude-harness-run` で呼ぶ（flywheel の機械のステップへ移すのは次の区切り）。

### 品質ゲートを回す単位

- 品質ゲートの全体（full）は、`quality` のステップだけが回す。実装・直す・E2E のステップの中では回さない。
- 「1 回」は、PR へ出す先頭のコミットごとに 1 回とする。最初の `publish` の前に 1 回、レビュー対応（`respond`）の push の後と、レビュー待ちの間に先頭が動いたとき（`head-check` の `moved`）に、その先頭で 1 回ずつ回す（`ticket` と同じ道）。`quality` が失敗して `fix` へ戻ったときは、直した後の先頭で回し直す（`fix` へ戻るのは、失敗の待ち `quality-failed` で `fix` を渡したとき。下の「失敗の待ちと続ける待ち」）。
- S6 の後は、レビュー待ちの後に宛先を取り込んで中身が変わったとき（`land-sync`・`merge-sync` と、その衝突を解いた後）も、その先頭で 1 回回す。
- S6 の後は、検査の場所の宣言の `where` が `ci` で、宛先を衝突なしで取り込めたとき（最初の `publish` の前と、レビュー待ちの後の取り込み）に限り、`publish` の前の `quality` を回さず、PR の先頭の CI を代わりの検査にする（「標準の実装とそろえる点（S6）」）。宣言が `local`・無い・読めないときは、`quality` を回す。

### 失敗の待ちと続ける待ち（`ticket` と同じ。flywheel#1901・flywheel#1862）

`ticket` とその派生に入れた待ちを、同じ形で `ticket-v2` に写す（flywheel#1901 のオーナーの決定 2026-12-12）。決まりの全文は `internal/flow/README.md` の該当の節と、[レビュー対応の「続けるだけ」の待ち](review-continue.md)。

- **品質ゲートが落ちた（`fail`）**: `fix` へすぐには送らず、答える者を問わない待ち `quality-failed` で止まる（落ちた出力の末尾は待ちの詳細）。答えは `fix`（落ちた出力を付けて直すステップへ。上限 `rework`）・`rerun`（品質ゲートだけを回し直す）・`abort`（失敗 `quality_gate_red`）。
- **品質ゲートが時間切れになった・結果を返さずに止まった**: 答える者を問わない待ち `quality-stalled` で止まる。答えは `rerun`・`abort`（失敗 `quality_gate_stalled`）。
- **回し直しの上限**: `rerun` は上限 `quality_rerun`（2）で数え、尽きたら実行を失敗（`quality_gate_rerun_exhausted`）で終える。
- **実装・セルフレビューの指摘の直し・レビュー対応の時間切れ**: 答える者を問わない待ち `implement-stalled`・`self-review-fix-stalled`・`respond-stalled` で止まる。答えは `continue`（同じステップへ戻り、時間切れになった実行の会話を引き継ぐ。上限 `step_continue`〔2〕。尽きたら失敗）・`abort`。
- **`ticket` と違う点**: `ticket-v2` の実装は設計を遷移で受けるので、`implement-stalled` の `continue` は設計を空で渡す（待ちからの遷移では、もとの設計を参照できない。レビュー対応の添え書きと同じ扱い）。もとの設計は引き継いだ会話の中に残っており、実装の指示文が、続きの実行では前の依頼の設計に引き続き従うよう求める。
- **レビュー対応の続ける待ち**: `respond` が `continue_only` を返すと、答える者を問わない待ち `review-continue` で止まる。`respond` を渡すと直前の報告を添え書きにしてレビュー対応へ戻り（上限 `continue`〔2〕）、尽きたら人あての `review-human` で止まる。`respond` の出力の型は `ticket` と同じ `schemas/respond-result-continue.json`、指示文は `prompts/ticket-v2-respond.md`。
- **対象にしていないもの**: 直すステップ（`fix`）の時間切れ（`ticket` と同じ）。分析・E2E・レビュー・コミットの時間切れ（`ticket` でも対象にしていない）。`ticket-v2` にだけある設計（`design`。上限 30 分）の時間切れも、待ちを置かず、いまの動きのままにする（S6 で決めた。「やらないこと」）。
- **型に合わない出力**: 待ちでは止めず、`self-review-fix`・`fix`・`commit` だけが 1 回やり直す（S6。「標準の実装とそろえる点（S6）」の「出力の形が崩れたときのやり直し」）。

### 通過条件の 3 つの水準

`ticket-v2` では、エージェントが判断した確かめの結果を、次の 3 つの水準のどれかで扱う。水準は、ステップの型つきの出力（`outcome` と欄）と、定義の遷移の行き先で表す（新しい条件式の言語は作らない）。

| 水準 | 表し方 | `ticket-v2` で当たるもの |
|---|---|---|
| 止める | `outcome` を `deviation`・`failure` にし、遷移を人の判断待ち（gate）か失敗（fail）へ向ける | 品質ゲート（`quality`）の失敗が直しきれないとき・重要な設計との食い違い（`design`・`implement`・`fix`・`self-review-fix` の `deviation`） |
| 記録して進む | 欄（`unverified`・`criteria_tests` の `manual`・レビューの残指摘）に書き、`outcome` は先へ進む値にする。PR の本文に載る | 試験にできない受入基準・回せなかった試験・確かめられなかった前提・呼べなかった懐疑的な確かめの役（`design-deviation-verifier`・`attestation-verifier`）・上限まで直しきれなかったレビューの指摘・完了しなかった Codex のレビュー（再レビューを含む）・疑う役に渡していない軽い指摘 |
| 確かめない | 出力にも遷移にも出さない | 上の 2 つに当たらないもの |

### 外せない線と品質ゲート

- 安全の線は「flywheel が用意した入れる道は、人の承認の後にしか通れない」。`ticket-v2` は、PR（`publish`）・レビュー待ち（`review`）・マージ（`land`・`merge`・`human-merge`）を `ticket` と同じ形で持つ。
- 品質ゲート（`quality`）は `ticket-v2` に入れるが、写した定義から外せる（`ticket` と同じく `overridable` の `skips` に `quality` を宣言し、写した定義で `quality` を外しても検査を通る）。S6 で `quality` へ入る遷移が変わっても、この性質は両方の版で保つ。

### マージ前の確かめのステップ（`merge-review`。指示文 `prompts/ticket-v2-merge-review.md`）

統合ブランチ宛ての PR をレビュー待ちの `ready` から入れる前に、`merge-route` の `integration` から入る確かめのステップ。`ticket` の指示文（`prompts/ticket-merge-review.md`）がプラグインのスキルを呼ぶのと違い、`ticket-v2` の指示文は手順を自分の文として持つ。仕様は `docs/features/ticket-v2-respond-merge-review.md`。

**手順**

1. 何よりも先に `gh pr view` で PR の先頭（`headRefOid`）を控えて `reviewed_head` に入れる。後で読み直した値に差し替えない。PR の宛先が `inputs.base` と違う・リポジトリの既定ブランチなら `blocked`。
2. `claude-harness-run pr-merge-preflight` を待ちの秒数の引数なしで回す。非 0 で終わる・`block_reasons` に `ci_failed`・`changes_requested`・`merge_blocked` がある・`gate` が `production` なら `blocked`。`conflicting` は理由にしない（宛先の取り込みは後の機械の段が行う）。rebase・コミット・push・コンフリクトの解消はしない。
3. PR の本文・会話・`commented_bodies` を読み、人の保留の指示・未対応の依頼・重大な指摘があれば `blocked`。
4. コードのレビュー。危うさの条件（`risk.touches_sensitive` が真、または `commented_bodies` が 1 件以上）に当たらなければ `@code-reviewer` を 1 回、当たれば 3 つの観点（要件の充足・セキュリティ・試験の妥当性）で 1 つのメッセージに並べて呼ぶ。1 つでも止める側なら止める側（多数決にしない）。応答が無い・形が違う観点があれば `blocked`。
5. 止める理由は、1 件ごとに `@finding-verifier` を 1 体呼び、`refuted` だけを捨てる（`confirmed`・`uncertain`・応答なしは残す）。残った理由が 1 件以上なら、場所と中身の一覧を書いた修正依頼のコメントを PR へ残して `blocked`。
6. 入れてよいと判断したら、`git fetch origin <inputs.base>` の後に `claude-harness-run merge-risk --ai-review done` へ preflight の出力を標準入力で渡し、`comment_markdown` を書き直さずに PR へ残す。終了コード 0 と 1 は標準出力の JSON を結果として使い（1 は `blocked` の理由にしない）、それ以外（2 など）はコメントせず `summary` に書く。区分は `outcome` を変えない。
7. `gh pr merge` を実行しない。PR の題名・本文・差分をサブエージェントへ渡すときは、JSON の文字列に符号化して `---"DATA-START"---` と `---"DATA-END"---` で囲む。

**返す値の決まり方**: 出力の型は `schemas/merge-review-result.json`（`outcome`・`summary`・`reviewed_head`）のまま。`approve` は手順 1〜6 の確かめをすべて満たしたときだけで、それ以外はすべて `blocked`。`blocked` は `review-human` で人の判断待ちになり、`summary` が添え書き（`detail`）に載る。`approve` は `merge` へ進む。

**機械が担保する部品との境目**: 指示文は、次の機械の部品に代わらない。入れる段（`land`・`merge`）の「通した中身と PR の先頭の一致」（`approved_ref`＝`reviewed_head`）と「宛先の最新を含むこと」、`merge` の `forbid_default_base: true`、既定ブランチ宛を人がマージする `human-merge`。`approve` を返しても `reviewed_head` が PR の先頭と違えば `merge` は入れずに `review-human` で止まり、レビュー待ちの `land` を PR の先頭と違う `approved_ref` で再開しても入れずに `review` で待つ。指示文の宛先の確かめ（手順 1）は、定義の並びと機械の段に重ねた歯止めで、柵ではない。どの段にも `allow_pr_merge` は書かない。`merge-route` の `default` を `merge` へ向けた定義、`land` の `with.approved_ref` を文字列にした定義、`review` 以外のゲートでない段から `land` へ入る遷移を足した定義は、`flywheel flow check` で誤りになる。

**使うサブエージェント**: `code-reviewer`・`finding-verifier` の 2 つだけ（組み込みの定義 `workflows/agents/`。flywheel が `claude --agents` で渡す）。起動に渡る定義は、指示文の `@名前` で決まる。

## 受入基準

この節は今回の区切り S6 の受入基準。「両方の版」は `impl-heavy` と `impl-heavy-codex` を指す。個別の条件と観測点は「検証方法」に書く。

- [ ] 両方の版で、`keep_open_issue` に Issue の番号を渡して実行を始められる
- [ ] 両方の版で、`keep_open_issue` に Issue の番号を渡した実行が作る PR の本文は、その Issue を `Closes` で閉じずに `Refs` で参照する
- [ ] 両方の版で、宛先の宣言の `skip_ci_on_push` が真のとき、最初の `publish` と、レビュー待ちの後に宛先を取り込んだ後の push が出す先頭のコミットのメッセージに `[skip ci]` がある
- [ ] 両方の版で、宛先の宣言の `skip_ci_on_push` が偽のとき、または宣言が無い・読めないとき、flywheel はコミットのメッセージに `[skip ci]` を付けない
- [ ] 両方の版で、宛先の宣言の `skip_ci_on_push` が真のとき、宛先へ入れる squash（レビュー待ちの `land` と、統合ブランチへ入れる `merge`）の題名と本文に `[skip ci]` が無い
- [ ] 両方の版で、宛先の宣言の `where` が `ci` のとき、宛先を衝突なしで取り込めれば、手元の品質ゲートを回さずに PR を出す
- [ ] 両方の版で、宛先の宣言の `where` が `local` のとき、または宣言が無い・読めないとき、PR を出す前に手元の品質ゲートを回す
- [ ] 両方の版で、PR を出す前の取り込みで衝突を解いたときは、`where` の値に関わらず、PR を出す前に手元の品質ゲートを回す
- [ ] 両方の版で、レビュー待ちの後（`land` の道と、統合ブランチへ入れる `merge` の道）に宛先を衝突なしで取り込んで中身が変わったとき、`where` が `local` か、宣言が無い・読めないなら、取り込んだコミットは手元の品質ゲートを通るまで PR のブランチへ push されない
- [ ] 両方の版で、レビュー待ちの後（`land` の道と `merge` の道）に宛先を衝突なしで取り込んで中身が変わったとき、`where` が `ci` なら、手元の品質ゲートを回さずに push し、`ci`・`linux-ci` を通ってからレビュー待ちへ戻る
- [ ] 両方の版で、レビュー待ちの後（`land` の道と `merge` の道）の取り込みで衝突を解いたときは、`where` の値に関わらず、解いたコミットは手元の品質ゲートを通るまで PR のブランチへ push されない
- [ ] 両方の版で、`where` が `ci` なのに PR で CI が走らないとき、Linux で壊れうる変更かどうかに関わらず、`linux-ci` が PR の先頭で CI を起動する
- [ ] 両方の版で、`self-review-fix`・`fix`・`commit` は、型に合わない出力を返すと同じ会話で 1 回やり直し、やり直した出力が型に合えば先へ進む
- [ ] 両方の版で、`self-review-fix`・`fix`・`commit` は、やり直した出力も型に合わなければ、2 回目のやり直しをせずに実行を失敗（`invalid_output`）で終える
- [ ] 両方の版で、標準の実装がやり直さない AI のステップ（`analyze`・`design`・`implement`・`e2e`・`self-review`・`sync-resolve`・`land-sync-resolve`・`merge-sync-resolve`・`respond`・`merge-review` と、`impl-heavy-codex` だけにある `peer-review`）は、型に合わない出力を返してもやり直さない
- [ ] 両方の版で、実装のステップ（`implement`）の時間の上限は 150 分である
- [ ] 両方の版で、手元の品質ゲート（`quality`）の時間の上限は 60 分である
- [ ] `impl-heavy` のレビューの指示文は、直した後の再レビューでも、1 回目と同じく Codex のレビューを回すよう求めている
- [ ] `impl-heavy` の再レビューで Codex のレビューが完了しなかったとき、それだけを理由に実行は止まらずに進む
- [ ] `impl-heavy` の再レビューで Codex のレビューが完了しなかったとき、完了しなかったことが PR の本文の「未検証」に載る
- [ ] `impl-heavy-codex` は、指摘や失敗を直した後の再レビューでも、`self-review` の前に Claude の別系統のレビュー（`peer-review`）を回す
- [ ] 両方の版のレビューの指示文は、指摘を疑う対象を、重さが中程度以上（`medium`・`high`）の指摘だけにするよう求めている
- [ ] 両方の版のレビューの指示文は、軽い指摘（`low`）を残った指摘（`residual_findings`）に全件載せ、軽い指摘なので疑う役に渡していないことを理由の欄（`reason`）に書くよう求めている
- [ ] 両方の版のコミットのステップは、標準の実装の同じ系統の版と同じ軽いモデルと effort（`impl-heavy` は `sonnet`・`low`、`impl-heavy-codex` は `gpt-6.3-astra`・`low`）で起動する
- [ ] 両方の版の定義の `description` に「開発中」の語が無い
- [ ] 両方の版の組み込みの定義と、それを何も変えずに写した定義が `flywheel flow check` を通る
- [ ] 両方の版を写した定義から手元の品質ゲート（`quality`）を外し、`quality` へ入っていた遷移を先へつなぎ直した定義が `flywheel flow check` を通る
- [ ] S6 の変更の後も、標準の実装と最小の実装の組み込みの定義（`impl`・`impl-codex`・`impl-minimal`）の中身は、変更の前と同じである

## 検証方法

試験は、本物の `claude`・`codex`・`gh` を呼ばずに、いまの偽の実行ファイルと、実際の `git`（bare の `origin`）で行う。「両方の版」の基準は、`impl-heavy` と `impl-heavy-codex` のそれぞれで同じ条件を確かめる。

| 対象 | 条件 | 見るもの |
|---|---|---|
| Issue の一部だけを扱う作業 | `keep_open_issue` を渡して始める。渡さずに始める | 渡したときは実行が始まり、PR の本文に `Refs #<番号>` があって `Closes #<番号>` が無い。渡さないときの本文は変更の前と同じ。`keep_open_issue` を受ける定義の一覧を見る既存の試験に、両方の版を足す |
| `[skip ci]` の印 | `skip_ci_on_push` が真・偽・鍵なし・宣言のファイルなし・JSON として壊れている。宛先が進んでいない（`sync` の `current`）・進んでいて衝突しない（`synced`）・衝突を解いた。レビュー待ちの後の `land-sync`・`merge-sync` の `synced` と、その衝突を解いた後も同じ | `publish` が push した先頭のコミットのメッセージ。`synced` と衝突を解いたときは、取り込みのマージのコミットのメッセージ。重い実装が `skip_ci` を持たないことを固定している既存の試験は、持つことを確かめる形へ改める |
| squash の題名と本文 | `skip_ci_on_push` が真で、レビュー待ちに `land` を渡す。統合ブランチ宛ての PR で `ready` を渡し、`merge-review` が `approve` を返す | 偽の `gh` が受けた `gh pr merge` の引数の題名と本文 |
| 検査の場所 | `where` が `ci`・`local`・知らない値・宣言なし。`sync` が `current`・`synced`・`conflict` | 実行の記録のステップの並び。`ci` で衝突なしなら `check-route` の次が `publish`。`local` などと、衝突を解いたときは `quality` の次が `publish` |
| レビュー待ちの後の取り込み（衝突なし） | 宛先が衝突しない形で進んだ後に、レビュー待ちへ `land` を渡す。統合ブランチ宛ての PR で `ready` を渡し、`merge-review` が `approve` を返す。`where` は `ci`・`local`・宣言なし。`local` では品質ゲートが通る・落ちる | 実行の記録で、`land-sync`・`merge-sync` の `synced` の次が `check-route` で、`local` などは `quality` → `publish`、`ci` は `publish` → `ci-decide` →（待つ作業だけ `ci` → `ci-head` → `linux-ci`）→ `review`（衝突の無い取り込みだけなら `ci-decide` から `review` へ直接進む）。`sync-ci` は通らない。品質ゲートが落ちて `quality-failed` で止まっている間、`origin` の PR のブランチは取り込む前の先頭のまま。`land-push`・`merge-push` を通らない。`gh pr merge` は呼ばれない。`synced` の次が `land-push` であることを求めている既存の試験（`internal/flow/ticket_v2_paths_test.go`）は、新しい道へ改める |
| レビュー待ちの後の取り込み（衝突を解いた） | 宛先が衝突する形で進んだ後に、上と同じ 2 つの入り方。`where` は `ci`・`local`。品質ゲートが通る・落ちる | 実行の記録で、`land-sync-resolve` の次が `land-sync-resolved`（`merge` の道は `merge-sync-resolve` の次が `merge-sync-resolved`）、その `synced` の次が `quality`。落ちている間、`origin` の PR のブランチは取り込む前の先頭のまま |
| レビュー待ちの後の取り込み（変わらない） | 取り込みのステップが `current` を返す | 定義の遷移が、いまの `land-push`・`merge-push` のまま |
| PR の CI が走らないとき | `where` が `ci` で、`ci` の結果が `none`・`skipped`・`green`。変更は Linux で壊れうる変更の規則に当たらないもの。`where` が `local` でも同じ 3 つ | `linux-ci` が受けた `always` と、CI を起動したか。起動するのは、`where` が `ci` で `none`・`skipped` のときだけ |
| 出力の形のやり直し | `self-review-fix`・`fix`・`commit` のそれぞれで、1 回目だけ崩れた出力・2 回とも崩れた出力。`analyze`・`design`・`implement`・`e2e`・`self-review`・`sync-resolve`・`land-sync-resolve`・`merge-sync-resolve`・`respond`・`merge-review` が崩れた出力を 1 回返す | ステップの実行の回数、やり直しが同じ会話を引き継いだか、終わりの理由（`invalid_output`）。Codex 版の `peer-review` が崩れた出力を返したときは、やり直さずに `self-review` へ進む |
| 時間の上限 | 定義を読む | `implement` と `quality` の `timeout` |
| 再レビューの Codex | `prompts/ticket-v2-self-review.md` を読む | 1 回目だけ起動する条件（`harness.attempt`）と、2 回目以降を `skipped` にする決まりが無く、`inputs.codex_review` が `on` なら毎回起動するよう求めている。偽の `claude` では、Codex が実際に回ることは確かめられないので、試験は指示文の決まりまでにする。本物で回ることは、S6 の後の最初の重い実装の実行で、2 回目の `self-review` の出力の `codex_review` が `complete` か、使えなかった値（`partial`・`failed`）と未検証の記録になっているかを、人が見る |
| Codex が使えない再レビュー | 1 回目の `self-review` が `findings`、直した後の 2 回目が `codex_review: failed` と `unverified` 1 件を返す | 実行が `commit` へ進み、PR の本文の「未検証」にその 1 件が載る |
| Codex 版の再レビュー | `self-review-fix` の後・`fix` の後（E2E あり・なし） | 実行の記録で、`self-review` の前に毎回 `peer-review` がある（既存の試験が続けて通る） |
| 疑う範囲と軽い指摘 | 両方の版のレビューの指示文を読む | 疑う対象が `medium` 以上で、0 件なら疑う役を呼ばないこと（Claude 版）。軽い指摘を `residual_findings` に全件載せ、`reason` に「軽い指摘なので疑う役に渡していない」ことを書くよう求めていること。本物の AI がそのとおりに動くかは、試験では確かめない。`self-review` が `residual_findings` に返した指摘が PR の本文に載ることは、いまの転記のまま |
| コミットのモデル | `commit` まで進める | 偽の `claude`・`codex` が受けたモデルと effort の引数。`commit` 以外のステップのモデルと effort は変更の前と同じ |
| 開発中の印 | 定義を読む | 両方の版の `description`。「（開発中）」で始まることを求めている既存の試験は、印が無いことを確かめる形へ改める |
| 定義の検査 | 組み込みの定義・そのまま写した定義・`quality` を外して、`check-route` の `local` と `sync-resolved`・`land-sync-resolved`・`merge-sync-resolved` の `current`・`synced` を `publish` へ、`respond` と `head-check` の先を `quality` を通らない先へつないだ定義 | `flywheel flow check` の終了コード。付け替えの宣言の一覧を固定している既存の試験（`internal/flow/workflow/routes_test.go`）は、新しい一覧へ改める |
| 変えない定義 | 変更の前後を比べる | `impl.yaml`・`impl-codex.yaml`・`impl-minimal.yaml` に差分が無い |

- `impl-heavy` と `impl-heavy-codex` のステップと遷移が（`peer-review` を除いて）同じであることを固定している既存の試験は、そのまま残す。両方の版を同じ変更の中で直す。
- レビュー待ちから後のステップが `impl-heavy` と `impl-minimal` で同じであることを固定している既存の試験（`internal/flow/ticket_minimal_test.go`）は、違ってよい遷移を `land-sync` と `merge-sync` の `synced`、`land-sync-resolve` と `merge-sync-resolve` の `resolved` の 4 つだけに絞って改める。ほかのステップの比べは残す。
- 文書の「開発中」の記述を外したことは、文字列を読むだけの試験を書かず、人が PR で確かめる。
- GitHub が `[skip ci]` の付いた push で CI を走らせないことは、本物の GitHub でしか確かめられないので、S6 の出荷条件にしない（標準の実装の仕様と同じ扱い）。

## これまでの区切りの受入基準（S1）

この節は S6 の受入基準ではない。S1 の受入基準を、文のまま残す（`ticket-v2` は `impl-heavy` と読み替える）。次のものは、S1 の後の区切りか S6 で置き換わったので、いまの実物には当てはまらない。

- `ticket`・`ticket-light` とその派生が組み込みに在ることを前提にした基準: 後の区切りで引退した。
- J2 の表示名が「標準の実装（新しい並び・開発中）（ticket-v2）」である基準: 名前の変更で「重い実装（設計・E2E・受入基準と試験の対応表つき）」に変わった。
- `description` が「（開発中）」で始まる基準: S6 で印を外す。
- 「直すべき指摘なし」の後に `commit` → `sync` → `quality` → `publish` の順に進む基準: S6 で `commit` → `check-where` → `skip-ci-mark` → `sync` → `check-route` → （`where` が `local` なら `quality`）→ `publish` になる。
- 「`ticket` と同じ」ことを比べる基準: 比べる相手の `ticket` が引退した。`land` で宛先の最新を含まないときに PR を入れないことは変わらず、S6 では、その後の取り込みの道だけが変わる。
- プラグインの役の名前を述べる基準: 文の中に注記のとおり、② で `@名前` に変わった。

- [ ] 組み込みのフローに `ticket-v2` があり、`flywheel flow check ticket-v2` が終了コード 0 で、組み込みとして通る
- [ ] 土台（C-92）が用意する複製の口で `ticket-v2` をワークスペースへ写し、写した定義を何も変えずに `flywheel flow check` にかけると通る
- [ ] この変更の後も、`ticket`・`ticket-light` とその派生（Codex 主体・混合を含む）の組み込みの定義・指示文・出力の型の中身は、変更の前と同じである
- [ ] この変更の後も、いまの組み込みのフローの定義（`ticket`・`ticket-light`・その派生・`reflect`・`spec-draft` とその派生）は `flywheel flow check` を通る
- [ ] 計画を作る判断点（J2）の入力と計画の本文で、`ticket-v2` は「標準の実装（新しい並び・開発中）（ticket-v2）」と表示される
- [ ] 組み込みの `ticket-v2` の定義の `description` は「（開発中）」で始まる
- [ ] 計画を作る判断点（J2）の入力と計画の本文で、`ticket` と `ticket-light` の表示は変更の前と同じである
- [ ] `ticket-v2` の実行で、`analyze` が `design_needed: yes` を返すと `design` を実行してから `implement` へ進む
- [ ] `ticket-v2` の実行で、`analyze` が `design_needed: no` を返すと `design` を実行せずに `implement` へ進み、`implement` の `design` の入力は空文字になる
- [ ] `ticket-v2` の `design` が `ok` を返すと、人の判断を待たずに `implement` へ進む
- [ ] `ticket-v2` の `design` のステップの終わりに、作業ツリーにステップの始まりからの差分（変更・追跡していないファイルの追加・ステージした変更のどれか）があると、出力の `outcome` が `ok` でも `design` のステップは失敗になり、`implement` へ進まない
- [ ] `ticket-v2` の `design` のステップの終わりに、作業ツリーにステップの始まりからの差分が無ければ、`design` のステップは差分の確かめで失敗にならない
- [ ] `ticket-v2` の `design` が `deviation` を返すと、人の判断待ちで止まる
- [ ] `ticket-v2` の `analyze` が `design_needed: yes` を返して `design` を初めて実行するとき、`design` の入力の `note` は空文字である
- [ ] `ticket-v2` の `design` の `deviation` による人の判断待ちを、添え書きを付けて `follow-decision` で続けると、`design` をやり直し、その `design` の入力の `note` は渡した添え書きと同じである
- [ ] `prompts/ticket-v2-design.md` は、入力の `note` が空でなければ、その添え書きを反映して設計をやり直すよう求めている
- [ ] `ticket-v2` の `design` の `deviation` による人の判断待ちを `abort` にすると、失敗で終わる
- [ ] `ticket-v2` の `implement` が `deviation` を返すと、`design-deviation` の人の判断待ちで止まる
- [ ] `ticket-v2` の `fix` が `deviation` を返すと、`design-deviation` の人の判断待ちで止まる
- [ ] `ticket-v2` の `self-review-fix` が `deviation` を返すと、`design-deviation` の人の判断待ちで止まる
- [ ] `ticket-v2` の `implement` が `failure` を返すと、フローは失敗で終わる
- [ ] `ticket-v2` の `implement` が `pass` を返すと、`e2e_target: yes` なら `e2e` へ、`no` なら `self-review` へ進む
- [ ] `ticket-v2` の `e2e` が `pass` を返すと `self-review` へ進む
- [ ] `ticket-v2` の `e2e` が `fail` を返すと `fix` へ戻る
- [ ] `ticket-v2` の `e2e` が `fail` を返し、`rework` の上限を使い切っていると、フローは失敗（`e2e`）で終わる
- [ ] `ticket-v2` の `self-review` が「直すべき指摘なし」を返すと、`commit` → `sync` → `quality` → `publish` の順に進む
- [ ] `ticket-v2` の `self-review` が「直すべき指摘あり」を返すと `self-review-fix` へ進む
- [ ] `ticket-v2` の `self-review-fix` が `pass` を返すと `self-review` へ戻る
- [ ] `ticket-v2` の `fix` が `pass` を返すと、`e2e_target` に従って `e2e` か `self-review` へ戻り、`commit` へ直接は進まない
- [ ] `ticket-v2` の `quality` が失敗し、直す上限（`rework`）まで直しても通らないと、フローは失敗（`quality_gate_red`）で終わる（`quality` の失敗のたびに待ち `quality-failed` で止まり、`fix` を渡して進めた場合）
- [ ] `ticket-v2` の `quality` が失敗すると、待ち `quality-failed`（答える者を問わない）で止まり、`rerun` を渡すと、直すステップも前のステップも通らずに `quality` だけを回し直す
- [ ] `ticket-v2` の `quality-failed` で `rerun` を 2 回使った後の `rerun` は、`quality` を回さずに実行を失敗（`quality_gate_rerun_exhausted`）で終える。`abort` は失敗（`quality_gate_red`）で終える
- [ ] `ticket-v2` の `quality` が結果を返さずに止まると、待ち `quality-stalled` で止まり、`abort` は失敗（`quality_gate_stalled`）で終える
- [ ] `ticket-v2` の `implement` が時間切れになると、待ち `implement-stalled` で止まり、`continue` を渡すと、分析・設計を通り直さずに、時間切れになった実行の会話を引き継いで `implement` を続ける
- [ ] `ticket-v2` の `respond` が時間切れになると、待ち `respond-stalled` で止まり、`continue` を渡すと、同じ会話の続きから `respond` を続ける
- [ ] `ticket-v2` の `respond` が `continue_only` を返すと、待ち `review-continue` で止まり、`respond` へ戻るのが 3 回目になるときは人あての `review-human` で止まる。`abort` は `aborted_by_caller` で終わる
- [ ] `ticket-v2` の実行が、`publish` → `ci` → `linux-ci` → `review` の順に進み、レビュー待ちで止まる
- [ ] `ticket-v2` のレビュー待ちで `land` を渡したとき、通した中身と PR の先頭が一致しないと、PR を宛先へ入れない（`ticket` と同じ確かめ）
- [ ] `ticket-v2` のレビュー待ちで `land` を渡したとき、宛先の最新を含まないと、PR を宛先へ入れない（`ticket` と同じ確かめ）
- [ ] `ticket-v2` のレビュー待ちで `land` を渡し、確かめが通ると、PR を宛先へ入れて `cleanup` で終わる
- [ ] `ticket-v2` のレビュー待ちで `respond` を渡し、`respond` が push すると、`quality` → `publish` → `ci` を通ってレビュー待ちへ戻る
- [ ] `ticket-v2` の実行を人の判断待ち（`design-deviation`）で止めた後に再開すると、止まったステップの続きから進む（`ticket` と同じ再開の道）
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に `--agent` が無い
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に `--agent` が無い
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に `--agent` が無い
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に `--model sonnet` がある
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に `--effort high` がある
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に `--model sonnet` がある
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に `--effort high` がある
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に `--model sonnet` がある
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に `--effort high` がある
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に、`ticket` の同じステップと同じ `gh pr merge` の拒否（`--disallowedTools` の `Bash(gh pr merge:*)`）がある
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に、`ticket` の同じステップと同じ `gh pr merge` の拒否（`--disallowedTools` の `Bash(gh pr merge:*)`）がある
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に、`ticket` の同じステップと同じ `gh pr merge` の拒否（`--disallowedTools` の `Bash(gh pr merge:*)`）がある
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に、`ticket` の同じステップと同じ既定ブランチへの `git push` の拒否（`--disallowedTools` の `Bash(git push …)`）がある
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に、`ticket` の同じステップと同じ既定ブランチへの `git push` の拒否（`--disallowedTools` の `Bash(git push …)`）がある
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に、`ticket` の同じステップと同じ既定ブランチへの `git push` の拒否（`--disallowedTools` の `Bash(git push …)`）がある
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に、`ticket` の同じステップと同じ `--permission-mode` がある
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に、`ticket` の同じステップと同じ `--permission-mode` がある
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に、`ticket` の同じステップと同じ `--permission-mode` がある
- [ ] `ticket-v2` の `implement` の `claude` の起動の引数に、予算の上限（`--max-budget-usd`）がある
- [ ] `ticket-v2` の `fix` の `claude` の起動の引数に、予算の上限（`--max-budget-usd`）がある
- [ ] `ticket-v2` の `self-review-fix` の `claude` の起動の引数に、予算の上限（`--max-budget-usd`）がある
- [ ] `ticket-v2` の `merge` のステップの起動の引数には `gh pr merge` の拒否が無い
- [ ] `ticket-v2` の `merge` 以外の llm のステップの起動の引数には `gh pr merge` の拒否がある
- [ ] 組み込みの `ticket-v2` の `implement` が `prompts/ticket-v2-implement.md` を指し、`flywheel flow check ticket-v2` が通る
- [ ] `ticket-v2` を写したワークスペースの定義で `implement` の `prompt:` を `prompts/ticket-v2-implement-acceptance-only.md` に替えると、`flywheel flow check` を通る
- [ ] `ticket-v2` を写したワークスペースの定義で `implement` の `prompt:` を `prompts/ticket-v2-implement-acceptance-only.md` に替えた定義で始めた実行の `implement` は、その指示文で起動する
- [ ] 組み込みの `ticket-v2` の `e2e` は `prompts/ticket-v2-e2e.md` を指す
- [ ] `ticket-v2` の `e2e` が `pass` で終わった時点でコミットされていない E2E のテストは、後の `commit` のステップでコミットされる
- [ ] `ticket-v2` の `e2e` が `pass` で終わった時点でコミットされていない E2E のテストがあっても、`commit` の後の `quality` は未コミットの変更を理由に止まらない
- [ ] `ticket-v2` を写したワークスペースの定義から `quality` を外し、`sync` の後を `publish` へつなぐと、`flywheel flow check` を通る
- [ ] `implement` の出力の `criteria_tests` の要素の `method` は `test`・`e2e`・`manual` のどれかで、ほかの値の出力はステップの失敗になる
- [ ] `implement` の出力の `criteria_tests` で、`method` が `test` なのに `tests` が空の要素があると、ステップの失敗になる
- [ ] `implement` の出力の `criteria_tests` で、`method` が `e2e` で `tests` が空の要素は、ステップの失敗にならない
- [ ] `implement` の出力の `criteria_tests` で、`method` が `manual` なのに `reason` が空の要素があると、ステップの失敗になる
- [ ] `implement` の出力の `criteria_tests` が空の配列だと、ステップの失敗になる
- [ ] `ticket-v2` の `self-review` の入力に、`implement` の `criteria_tests` が渡る
- [ ] `prompts/ticket-v2-self-review.md` は、対応表について、基準の取りこぼし・試験が基準を本当に確かめているか・`manual` の理由が妥当かの 3 点を確かめ、食い違いを指摘として返すよう求めている
- [ ] `publish` の `with` に `criteria_tests` を渡すと、PR の本文に「受入基準と試験の対応」の節が「振る舞いの一覧」の節の前にできる
- [ ] `publish` の `with` に `criteria_tests` を渡すと、「受入基準と試験の対応」の節は 1 基準 1 行で、受入基準・確かめ方・試験の名前が載る
- [ ] `publish` の `with` の `criteria_tests` に `method` が `manual` の要素があると、その行の確かめ方は「人が確かめる」で、理由が載る
- [ ] 組み込みの `ticket-v2` の定義の `publish` の `with` に `criteria_tests` があり、`ticket-v2` の実行で作る PR の本文に「受入基準と試験の対応」の節ができる
- [ ] `publish` の `with` に `criteria_tests` を渡さない定義では、PR の本文に「受入基準と試験の対応」の節ができない
- [ ] `implement` が `unverified` に事項を返して `pass` で終わっても、フローは止まらずに進む
- [ ] `implement` が `unverified` に返した事項は、PR の本文の「未検証」の節に載る
- [ ] `prompts/ticket-v2-implement.md` は、`claude-harness:design-deviation-verifier` か `claude-harness:attestation-verifier` を呼べなかったとき、呼べなかった役と確かめられなかった事項を `unverified` に書いて進むよう求めている（①の時点の記録。名前は②で `@design-deviation-verifier`・`@attestation-verifier` に変わった。`docs/features/subagent-definitions.md`）
- [ ] `prompts/ticket-v2-implement-acceptance-only.md` は、`claude-harness:design-deviation-verifier` か `claude-harness:attestation-verifier` を呼べなかったとき、呼べなかった役と確かめられなかった事項を `unverified` に書いて進むよう求めている（①の時点の記録。名前は②で `@design-deviation-verifier`・`@attestation-verifier` に変わった。`docs/features/subagent-definitions.md`）
- [ ] `read_only` を llm 以外のステップに書いた定義は `flywheel flow check` で誤りになる
- [ ] `read_only` の値が真偽値でない定義は `flywheel flow check` で誤りになる

## やること

- `ticket-v2` の `implement`・`fix`・`self-review-fix` の指示文は、`/quality-check`・`/tdd-impl`・`/self-review`・`/cross-repo-verify` のスキルを呼ばせない書き方にする。
- システムの資材に、設計のステップの指示文 `prompts/ticket-v2-design.md` と出力の型 `schemas/ticket-v2-design-result.json` を置く。
- `prompts/ticket-v2-e2e.md` は、追加したテストのコミットを求めない書き方にする。
- システムの資材に `prompts/ticket-v2-implement-acceptance-only.md` を置く（`implement` の `prompt:` をこれに替えると `flywheel flow check` を通ることは、受入基準で確かめる）。
- `docs/features/` にこの仕様を置き、設計書（`docs/architecture.md`）・用語集（`docs/glossary.md`）・`internal/flow/README.md` に、`ticket-v2` の並び・開発中の印と過去のバージョン・設計のステップが作業ツリーを変えないことの確かめ・受入基準と試験の対応表・通過条件の 3 つの水準・品質ゲートを回す単位を書く。
- フローの書き方の手引き（`docs/features/flow-customization.md` が求めた手引き）に、実装のステップのプロンプトの差し替え方を足す。

S6 でやること（上の項目は S1）:

- 両方の版の定義（`impl-heavy.yaml`・`impl-heavy-codex.yaml`）と、レビューの指示文（`prompts/ticket-v2-self-review.md`・`prompts/impl-heavy-codex-review.md`）を、「標準の実装とそろえる点（S6）」と「レビューを強める点（S6）」のとおりに直す。資材の照合の値（`internal/flow/assets/SHA256SUMS`）を更新する。
- 検査の場所の宣言・`skip_ci_on_push`・`keep_open_issue`・形の崩れのやり直しを「標準の実装だけが読む・持つ」と書いている文書（`internal/flow/README.md`・`docs/features/flow-customization.md`・`docs/features/ticket-light-v2.md`）を、重い実装の両方の版も読む・持つと直す。標準の Codex 版 `impl-codex` が `skip_ci_on_push` をまだ読まないことは、そのまま書いておく。（後の追記: `impl-codex` は、標準の実装の仕様 `docs/features/ticket-light-v2.md` の S2 で `skip_ci_on_push` を読むようにした。）
- 「`ticket-minimal`（いまの `impl-minimal`）の入力は `ticket-v2` と同じ」という決まりを、「`keep_open_issue` を除いて同じ」に直す（文書と、入力を比べる試験）。
- 「レビュー待ちから後のステップは、最小の実装と重い実装で同じ」という決まりを、「レビュー待ちの後の取り込みも検査に通す」に書いた違いを除いて同じ、に直す（`internal/flow/README.md` と、遷移を比べる試験）。
- 取り込みの後の検査が重い実装に無いと書いている文書（`internal/flow/README.md` の「仕様への指摘（取り込みの後の品質ゲートで、決めた規則から外れる点）」）と、`merge` の後の取り込みの道を `merge-sync` → `merge-push` → `review` と書いている文書（`docs/features/ticket-v2-respond-merge-review.md`）を、新しい道へ直す。
- 最後に、「開発中の印と過去のバージョン」の順序のとおりに印を外す。

## 非機能要件

- `ticket-v2` を委譲先の宣言に並べないワークスペースの振る舞いは、変わらない。
- 本番の依存を増やさない。
- `internal/flow` の import の向きの規約（`CLAUDE.md` の「`internal/flow` の import の向き」）を守る。設計のステップの作業ツリーの確かめは `internal/flow/engine`、資材は `internal/flow/assets` に置く。
- macOS と Linux の両方で受入基準が成り立つ。
- 受入基準の試験は、本物の `claude` を呼ばずに（いまの偽の `claude` と同じ形で）確かめる。
- 宛先に `.claude-harness/pr-check.json` が無いリポジトリでは、S6 の後も、重い実装は手元の品質ゲートを PR の前に回し、コミットに印を付けない（いまの振る舞いのまま）。変わるのは、レビュー待ちの後に宛先を取り込んで中身が変わったときで、手元の品質ゲートを通してから push するようになる。
- 取り込みの後に検査（`local` なら手元の品質ゲート、`ci` なら PR の先頭の CI）が入るので、宛先がよく動く間は、入れ直しのレビュー待ちへ戻るまでの時間が延びる。
- 再レビューのたびに Codex のレビューが走るので、直しのあった実行では、レビューの時間と Codex の利用が増える。レビューのステップの予算（8 USD）と時間の上限（60 分）は変えない。
- `where` が `ci` で手元の品質ゲートを一度も回さなかった実行の、完了の検証での読まれ方は、標準の実装と同じになる（`docs/features/ticket-light-v2.md` の「絞った形で、定義だけではできなかったこと」に書いてある制約も同じく当てはまる。本体の側は S6 では変えない）。

## 基本設計

- **フローの定義**: `ticket-v2.yaml` は `ticket.yaml` を元にし、`models` に `implementer: sonnet` を足す。`workspace` の次に `design-route`（select。値は `$steps.analyze.design_needed`）を置き、`yes` → `design`、`no` → `implement`。`implement.pass` → `e2e-route`、`e2e-route` の `yes` → `e2e`・`no` → `self-review`、`e2e.pass` → `self-review`、`self-review.clean` → `commit`、`commit.committed` → `sync`、`sync` の `current`・`synced` → `quality`、`fix.pass` → `e2e-route`。`design` の `deviation` は設計用の人の判断待ち（`design-decision`。入力は `follow-decision`・`abort`）へ向ける。`design-route` の `yes` は `{ goto: design, with: { note: "" } }`、`design-decision` の `follow-decision` は `{ goto: design, with: { note: $gate.note } }`、`abort` は `{ fail: aborted_by_human }` にする。`design` の `with` の `note` は `$edge.note` を読む（`ticket` の `fix` が `failure: $edge.failure`、`respond` が `note: $edge.note` で添え書きを受ける作りと同じ。定義の検査〔`internal/flow/workflow/validate.go`〕は、`$edge` の値を読む段へ入るすべての遷移がその名前を同じ型で渡すことを求めるので、`design` へ入る 2 つの遷移の両方で `note` を渡す）。`implement`・`fix`・`self-review-fix` の `deviation` は今と同じ `design-deviation` へ向ける。`overridable` は `ticket` と同じ考え方で、`quality` を省ける付け替え（`sync.current`・`sync.synced`・`respond.pushed`・`head-check.moved`）と `skips: [quality]` を宣言する。
- **設計のステップの作業ツリーの確かめ**: llm のステップに、作業ツリーを変えないことを宣言する鍵 `read_only`（真偽値）を足す。定義の検査は既存の `pin_effort`・`allow_pr_merge` と同じ扱いにする（`internal/flow/workflow/parse.go` で、`model`・`effort`・`pin_effort`・`allow_pr_merge` を llm 以外のステップに書くと誤りにし、値は `p.boolean` で読む）。`read_only` を llm 以外のステップに書いた定義、値が真偽値でない定義は、`flywheel flow check` の誤りにする。`read_only: true` のステップでは、エンジンがステップを起動する前と、出力を受けた後に、作業ツリーの状態（`git status --porcelain` に相当する、追跡しているファイルの変更・追跡していないファイル・ステージした変更）を取り、違えばステップを失敗にする（失敗の理由は、変わったパスを含める）。鍵の無いステップの振る舞いは変えない。`ticket-v2` では `design` だけに付ける。
- **レビューのステップ（`self-review`）と PR の定義**: `self-review` は指示文だけを `prompts/ticket-v2-self-review.md` に替え、`with.reviewers`（`claude-harness:code-reviewer,claude-harness:design-reviewer`）・`verifier`・`fix_threshold`・`codex_review` と出力の型（`schemas/self-review-result.json`）は `ticket.yaml` の `self-review` と同じにする（①の時点。②で `with` の `reviewers`・`verifier` は外し、指示文の `@名前` で決める。`docs/features/subagent-definitions.md`）。`with` に `criteria_tests: $steps.implement.criteria_tests` を足す。`publish` の `with` にも `criteria_tests` を渡す（出どころは、対応表の更新の形を計画で決めた結果に従う）。
- **設計の入力の受け渡し**: `implement` の `with` の `design` は `$edge.design` を指す。実行していない段の欄を `$steps.<段>.<欄>` で参照すると、実行の中では誤りになり（`internal/flow/engine/engine.go` の `value`: 「step … has no successful output」）、定義の検査（`internal/flow/workflow/validate.go`）も、すべての道で成功したとは限らない段への参照を誤りにする。そのため空文字にはならず、遷移で値を渡す形に 1 つに決める。`design-route` の `no` は `implement` へ `with: { design: "" }`（空文字の文字列）を渡し、`design` の `ok` は `implement` へ `with: { design: $steps.design.design }` を渡す。
- **実装のステップの起動**: `implement`・`fix`・`self-review-fix` は `agent:` を書かず、`model: $models.implementer`・`effort: $efforts.implementer`・`pin_effort: true` を書く。`--disallowedTools`・`--permission-mode`・`--max-budget-usd` は、いまの llm のステップの組み立て（`internal/flow/engine/llm.go`・`deny.go`）がそのまま付ける。
- **PR の本文**: `prSections` に「受入基準と試験の対応」（鍵 `criteria_tests`）を「振る舞いの一覧」の前に足し、`prInputFrom` で配列として読む。
- **J2 の表示名**: `flowDisplayNames` に `ticket-v2`（「標準の実装（新しい並び・開発中）」）を足す。
- **ベースとの関係**: フローごとの置き場・ハッシュ・読み取りと複製の口はベース（C-92）のものを使う。`ticket-v2` の資材（定義・指示文・出力の型）は、ベースが決めた置き場の規則に従って置く。

S6 の設計（上の項目は S1。`commit` から `publish` までの遷移は、次の形に置き換わる）:

- **定義の差分（両方の版に同じ形で入れる）**:
  - `inputs` に `keep_open_issue: { type: integer }` を足し、`resolve` の `with` へ渡す。
  - `models`・`efforts` に `quick` を足し、`commit` の `model`・`effort` をそれに替える。
  - `commit` の `committed` を `check-where` へ向け、`check-where`（`run: pr-check-where`）→ `skip-ci-mark`（`run: skip-ci-mark`）→ `sync` とつなぐ。`sync` の `current`・`synced` は `check-route`（select。値は `$steps.check-where.where`。`ci: publish`・`local: quality`）へ、`sync-resolve` の `resolved` は新しい `sync-resolved`（`sync` と同じ action。`current`・`synced` は `quality`）へ向ける。ステップの形は `impl.yaml` の同じ名前のものに合わせる。
  - `land-sync` の `synced` を `check-route` へ、`land-sync-resolve` の `resolved` を新しい `land-sync-resolved`（`land-sync` と同じ action と `expect_head`。`current`・`synced` は `quality`、`conflict` は `land-sync-resolve`、`unavailable` は `review`）へ向ける。形は `impl.yaml` の同じ名前のものに合わせる。
  - `merge-sync` の `synced` を `check-route` へ、`merge-sync-resolve` の `resolved` を新しい `merge-sync-resolved` へ向ける。形は `land-sync-resolved` と同じで、`expect_head` は `$steps.merge.head_sha`、`conflict` は `merge-sync-resolve`。`land-sync`・`merge-sync` の `current` は変えない。
  - 取り込みと入れる段（`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved`・`merge-sync`・`merge-sync-resolved`・`land`・`merge`）の `with` に `skip_ci: $steps.check-where.skip_ci` を足す。どの段へ入る道も `check-where` を通っているので、値は必ずある。
  - `ci` の `green`・`none`・`skipped` から `linux-ci` へ `always` を渡し、`linux-ci` の `with` に `always: $edge.always` を足す。
  - `self-review-fix`・`fix`・`commit` の `on` に `invalid_output: { retry: 1, exhausted: { fail: invalid_output } }` を足す。
  - `implement` の `timeout` を `150m`、`quality` の `timeout` を `60m` にする。
- **品質ゲートを外せる性質**: `overridable.routes` の候補は、元の遷移先を含まなければならない（`internal/flow/workflow/routes.go`）。`sync.current`・`sync.synced` の行き先が `quality` から `check-route` へ変わるので、この 2 行を、`quality` へ入る新しい遷移（`check-route.local` と、`sync-resolved`・`land-sync-resolved`・`merge-sync-resolved` のそれぞれの `current`・`synced` → `[quality, publish]`）の宣言に置き換える。`respond.pushed`・`head-check.moved`・`merge-route.integration` と `skips: [quality]` は変えない。この形が定義の検査を通ることは、まだ確かめていない（受入基準の `flywheel flow check` で確かめる）。遷移の付け替えで `sync.current`・`sync.synced` を書いている上書きは、宣言が無くなるので誤りになる。新しい宣言の名前へ書き直す必要があることを、文書に書く。
- **エンジン**: 取り込み（`sync`）と入れる段（`land`）の action が `skip_ci` を受けること、衝突を解いた後の確かめを別のステップに分けた形を読めること（`internal/flow/engine/pullrequest_actions.go`。衝突を出したステップを、ステップの名前によらず実行の記録から引く）、`pr-check-where`・`skip-ci-mark` のスクリプトと出力の型は、標準の実装で既に入っているので変えない。`internal/flow/README.md` には、`land-sync-resolved` が `head_moved` で終わる限界が書かれているが、いまのエンジンと組み込みの定義の試験（`internal/flow/engine/sync_land_builtin_test.go`）では `synced` で `quality` へ進む。この記述も直す。
- **レビュー**: 定義の `self-review` の `with`（`fix_threshold: medium`・`codex_review: "on"`）と遷移は変えず、指示文だけを直す。`codex_review` の `skipped` は、出力の型を共用しているので型からは消さない。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 移す順の ①: 新しい並びの `ticket-v2`（開発中の印つき。分析・設計・実装・E2E・レビュー ⇄ 直す・コミット・品質ゲート・PR 以降）、設計のステップが作業ツリーを変えないことのエンジンの確かめ、実装と直すステップの指示文（既定と細かい試験を書かない形）、E2E のコミットの役目の直し、受入基準と試験の対応表の最小の形と PR の本文の節、文書 | 25 | 「これまでの区切りの受入基準（S1）」をすべて満たし、`make gate` が通る。ベース（C-92）が入った後に始める |
| S2 | 移す順の ②（C-83）: サブエージェントの定義を flywheel が持って起動のときに渡す仕組み（`claude --agents`）、プロンプトの `@名前` の指定とその検査、レビュー役と指摘を疑う役の移設（仕様は `docs/features/subagent-definitions.md`） | 30 | `docs/features/subagent-definitions.md` の受入基準をすべて満たし、`make gate` が通る（`make agents-real` の確かめを含む） |
| S3 | 移す順の ③: E2E・品質チェック・CI 待ちのスクリプトを flywheel へ移す | 15 | 別の仕様で決める |
| S4 | 移す順の ④: レビュー対応・マージを flywheel の指示文とサブエージェントへ移す | 10 | 別の仕様で決める |
| S5 | 移す順の ⑤: 仕様の下書きの役とスキルを移す（`ticket-v2` の開発中の印は、⑤ を待たずに S6 で外す） | 10 | 別の仕様で決める |
| S6 | 重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`）を標準の実装と同じ機能にそろえ（`keep_open_issue`・検査の場所の宣言・レビュー待ちの後の取り込みの検査・`skip_ci_on_push`・形の崩れの 1 回のやり直し・時間の上限・コミットの軽いモデル）、レビューを強め（再レビューの Codex・疑う範囲を中程度以上に）、最後に開発中の印を外す。文書・画面の見本・試験を含む | 25 | 「受入基準」の節をすべて満たし、`make gate-pr` が通る。印を外す変更は、ほかの変更が両方の版に入った後に出す |

実装対象: S6

S6 は計画で複数のタスクに分けてよい。両方の版のステップと遷移が同じことを固定している試験があるので、定義の遷移を変えるタスクは、両方の版を一緒に直す。印を外すのは最後のタスクにする。

## やらないこと

S6 の範囲外:

- 設計のステップと再レビューをなくすこと。重い実装は慎重に進めたい作業に使うので、標準の実装のように絞らない決定のため。
- 直しの回数の上限（`self_review: 1`・`rework: 3`）を増やすこと。オーナーの決定のため。
- 重い実装に回す作業の決まり（計画でどの作業を `impl-heavy` に割り当てるか）を変えること。オーナーの決定のため。
- CI を待つかどうかの既定（`where` の既定の `local` など）を変えること。別の課題で扱う決定のため。
- 設計のステップ（`design`）が時間切れ（上限 30 分）になったときに、失敗にせず続けられる待ちを置くこと。いまの動きのままにする決定のため。
- 設計・E2E・レビューなど、標準の実装がやり直さないステップへ、形の崩れのやり直しを広げること。要求は標準がやり直すステップに限っており、会話を新しく始めるステップはやり直すと最初からになるため。
- 要求に挙がっていない標準との違い（`self-review-fix` の 90 分の上限・`linux-ci` が落ちたときの自動の回し直し・取り込みの衝突を解くステップの軽いモデル）をそろえること。決めた範囲を広げないため。
- レビュー対応（`respond`）が push するコミットに `[skip ci]` の印を付けること。標準の実装も付けておらず、要求は標準と同じにすることのため。
- 標準の Codex 版 `impl-codex` に `skip_ci_on_push` を読ませること。今回の対象は重い実装の 2 つの版で、`impl-codex` は標準の実装の仕様（`docs/features/ticket-light-v2.md`）が後の区切りとして受け持っているため。（後の追記: その S2 で、`impl-codex` も `skip_ci_on_push` を読むようにした。この節の記述は S6 の時点のまま残す。）
- 標準の実装 `impl` と最小の実装 `impl-minimal` の定義の変更。今回は重い実装の側だけをそろえるため。`impl-minimal` にも、レビュー待ちの後の取り込みのコミットが検査を通らない同じ穴があるが、S6 では残る。
- レビューの指示文のとおりに本物の AI が動くこと（再レビューの Codex・疑う範囲・軽い指摘の理由）を、試験で確かめること。受入基準は指示文が求めていることまでにする決定のため。
- Codex 版の `peer-review` が返す指摘を重さで間引くこと。疑う範囲を絞るだけで、軽い指摘も PR に残すため。

S1 の範囲外（S1 の時点の記述。文のまま残す。「この区切り」は S1。印を付けることと Codex を主体にする版については、その後に変わった。「開発中の印と過去のバージョン」の節と「概要」を参照）:

- サブエージェントの定義を起動のときに渡す仕組み（`claude --agents`）・プロンプトの `@名前` の指定・その検査・サブエージェントの定義のワークスペースでの差し替えと追加。計画のレビューを受けたオーナーの決定で、この区切りを絞り、②（C-83）へ回したため。この区切りの実装のステップは、いまと同じくプラグインのサブエージェントを名前で呼ぶ（②で `@名前` に替わった。仕様は `docs/features/subagent-definitions.md`）。
- 移す順の ②〜⑤（レビュー役・指摘を疑う役・E2E・品質チェック・CI 待ちのスクリプト・レビュー対応・マージ・仕様の下書きの役の移設）。①の後に、別の区切りで行う。`ticket-v2` のレビュー・E2E・レビュー対応・マージのステップは、この区切りでは今と同じく claude-harness のプラグインのものを呼ぶ（E2E は指示文を `ticket-v2-e2e.md` にしてコミットの役目を外すが、プラグインの `/create-e2e` を呼ぶことは今と同じ。`ticket-v2-self-review.md` で足すのは対応表の確かめだけ）。
- フローごとの置き場・ハッシュ・読み取りと複製の口。ベース（C-92・masanami/flywheel#1828）が作るため。
- いまの `ticket`・`ticket-light` とその派生の変更（表示名を含む）。過去のバージョンとしてそのまま残す決定のため。
- 汎用のバージョンの仕組み（版の番号・版の切り替え）。`ticket-v2` は同じ名前のまま中身を変え、開発中の印で示す決定のため。
- `ticket-v2` の Codex を主体にする版・混合の版。新しい標準は Claude 主体だけにする決定のため。
- 写した定義から PR・レビュー待ち・マージを外せないようにする検査の追加。この区切りは並びの組み替えと実装役の移設に絞る決定のため。`ticket-v2` 自身はこれらを持ち、入れる道の機械の確かめ（`land` の通した中身の一致・`human-merge`）は今のまま使う。
- 外側の流れ（受付・試作・計画・完了の検証）の変更。開け直さない決定のため。
- claude-harness の変更。保守だけにする決定のため。
- 委譲先の宣言を `ticket-v2` へ切り替えること（オーナーのワークスペースの宣言の変更）。宣言の変更はこの仕様の外の作業として、オーナーが行う。
- 利用者が複製したフローに「元が変わりました」と知らせること。この区切りの範囲（並び・実装役の移設）とは独立に出せるため、別の区切りで行う。
- 利用者のスクリプトをフローから呼べるようにすること（11-28 の決定を改める件）。機械のステップの部品を移す ③ と合わせて決めるため。
- 定義の誤りの親切な知らせと雛形の充実。当面の利用者はオーナーだけで、友人に使ってもらう前の区切りで行う決定のため。
- レビューのステップの判断の質（実際に対応表の食い違いを正しく指摘するか）を、本物の `claude` を使う試験で確かめること。人が PR で確かめる決定のため。
- 画面（別の Issue）・実績の評価（#1254）・ベンチマーク（#1453）。

## クリティカル設計決定

出どころの番号は、その項目を決めた区切りの中の番号。「重い実装でも検査の場所の宣言を読む」より前の項目は S1 の問いと答え・添え書きの番号、それより後の項目は S6 の問いと答えの番号を指す。

### この区切りの範囲: サブエージェントの定義の渡し方を作らず、実装役の中身はプロンプトへ移す

- **採用案**: サブエージェントの定義を起動のときに渡す仕組み（`claude --agents`）・`@名前` の指定・その検査は、この区切りでは作らない（C-83 へ回す）。実装役（`claude-harness:feature-implementer`）はいまセッションの主役として起動しているので、その中身はステップのプロンプトへ移す。実装のステップの中から呼ぶ懐疑的な確かめの役（`design-deviation-verifier`・`attestation-verifier`）は、いまと同じくプラグインの名前で呼ぶ（②で `@名前` に替わった。`docs/features/subagent-definitions.md`）。
- **理由**: 計画のレビュー（Fable と Codex）を受けて、この区切りを並びの組み替えと実装役の移設に絞る決定のため。主役の中身を移すだけなら、定義を渡す仕組みは要らない。
- **代替案**: 実装役が呼ぶ 2 体を flywheel のサブエージェントの定義として移し、`--agents` で渡す（前の下書きの形）。外部連携（claude の CLI の `--agents`）・定義の置き場・検査がこの区切りに入り、範囲が広がるので採らない。
- **影響範囲**: `ticket-v2.yaml`・`ticket-v2` の指示文。`internal/flow/engine/llm.go` の起動の組み立ては変えない（`agent:` を書かないステップは、いまも `--agent` を付けない）。
- **決めた元**: オーナーの添え書き 1

### 新しい標準の形: Claude 主体だけ・開発中の印・過去のバージョンを残す

- **採用案**: 新しい標準 `ticket-v2` は Claude 主体だけで出す。移す順の ①〜⑤ が終わるまで「開発中」の印（J2 の表示名・定義の `description`）を付け、同じ名前のまま中身を変える。いまの標準 `ticket` と簡略 `ticket-light`（とその派生）は過去のバージョンとして、そのまま残す。汎用のバージョンの仕組みは作らない。
- **理由**: 新しい標準を過去の標準とは別のフローとして出し、過去の標準も使い続けられるようにする決定と、計画のレビューを受けて範囲を絞る決定のため。
- **代替案**: (1) 区切りごとに別の名前（`ticket-v2`・`ticket-v3` …）で出す — 写した定義や宣言の書き換えが区切りごとに要るので採らない。(2) Codex 主体の版も同時に出す — 範囲が広がるので採らない。
- **影響範囲**: `internal/flow/assets/files/workflows/ticket-v2.yaml`・`internal/core/judgment_j2.go` の `flowDisplayNames`。
- **決めた元**: オーナーの添え書き 1

### ベース（C-92）の後に始める

- **採用案**: フローごとの置き場・ハッシュ・読み取りと複製の口はベース（C-92・masanami/flywheel#1828）が作り、この区切りはその後に始める。この区切りは、ベースが決めた置き場・複製の口に従って `ticket-v2` の資材を置く。
- **理由**: 置き場とハッシュの規則を 2 つの区切りで別々に決めると食い違うため。
- **代替案**: この区切りで置き場の規則も決める。ベースと二重に作ることになるので採らない。
- **影響範囲**: 着手の順（S1 の出荷条件）。`internal/flow/definition.go` などの置き場の規則は、この区切りでは変えない。
- **決めた元**: オーナーの添え書き 1

### 外せない線と品質ゲート

- **採用案**: 安全の線は「flywheel が用意した入れる道は、人の承認の後にしか通れない」。外せない線は PR・レビュー待ち・マージで、`ticket-v2` はこれらを `ticket` と同じ形で持つ。品質ゲート（`quality`）は `ticket-v2` に入れるが、写した定義から外せる。
- **理由**: 本番へ届く道は人の承認で担保し、試験の段はリポジトリと利用者が絞れるようにする決定のため（Tom は写した定義で絞る）。
- **代替案**: 品質ゲートも外せない線にする。リポジトリの宣言や pre-commit で同じゲートが回る利用者が絞れなくなるので採らない。
- **影響範囲**: `ticket-v2.yaml` の `overridable`。写した定義から PR・レビュー待ち・マージを外せないようにする検査は、この区切りでは足さない（やらないこと）。
- **決めた元**: オーナーの添え書き 1

### 設計のステップが作業ツリーを変えないことの担保

- **採用案**: 設計のステップ（`design`）の始まりと終わりの作業ツリーの状態をエンジンが比べ、差分があれば、エージェントの出力に関わらずそのステップを失敗にする。受入基準は「差分があると失敗になる」にする。
- **理由**: 設計のステップを動かすのは LLM で、指示文に「変えない」と書くだけでは機械が止められず、受入基準を試験で落とせる形にできないため。
- **代替案**: (1) 設計のステップに書き込みの道具（Edit・Write）を渡さない — Bash からの書き込みを止められない。(2) 指示文で求めるだけにし、確かめない — 試験で確かめられない。
- **影響範囲**: `internal/flow/engine`（llm のステップの前後の確かめ）・`internal/flow/workflow`（作業ツリーを変えないことを宣言する鍵）。鍵の無いステップの振る舞いは変えない。
- **決めた元**: これまでの問いと答え 1-1

### レビューが対応表を確かめることの、受入基準の範囲

- **採用案**: 受入基準は、対応表（`criteria_tests`）がレビューのステップの入力に渡ることと、レビューの指示文が対応表の 3 点（基準の取りこぼし・試験が基準を本当に確かめているか・`manual` の理由の妥当さ）を確かめるよう求めていることまでにする。レビューの判断の質は人が PR で確かめる。
- **理由**: レビューが実際に正しく指摘するかは LLM の判断で、決まった結果を求める試験にしにくいため。
- **代替案**: 本物の `claude` を使う試験で、食い違いのある対応表を渡して指摘が返ることを確かめる。費用と不安定さが増えるので採らない。
- **影響範囲**: `prompts/ticket-v2-self-review.md`・`ticket-v2.yaml` の `self-review` の `with`。
- **決めた元**: これまでの問いと答え 1-2

### 設計の食い違いの判断待ちから、添え書きを設計のステップへ渡す形

- **採用案**: `design` の入力に `note` 欄を足す。初回は `design-route` の `yes` から `note: ""` を渡す。`design-decision` の `follow-decision` は `{ goto: design, with: { note: $gate.note } }` で戻る。指示文 `prompts/ticket-v2-design.md` は、`note` があれば反映してやり直す。
- **理由**: いまの `ticket` は、人の判断待ちの添え書きを決まった欄で遷移に載せて渡している（`design-deviation` の `follow-decision: { goto: fix, with: { failure: $gate.note } }` と `fix` の `with: { failure: $edge.failure }`、`review` の `respond: { goto: respond, with: { note: $gate.note, … } }` と `respond` の `note: $edge.note`）。同じ作りにそろえると、新しい仕組みが要らない。
- **代替案**: (1) `design` の `failure` 欄で渡す（`fix` と同じ名前）— 設計のステップは失敗を直す段ではないので、欄の意味が合わない。(2) 添え書きを `$steps` から読む — 判断待ちの添え書きは段の出力ではないので読めない。
- **影響範囲**: `ticket-v2.yaml` の `design-route`・`design`・`design-decision`・`prompts/ticket-v2-design.md`。エンジンと定義の検査は変えない。
- **決めた元**: これまでの問いと答え 2-2

### 実装のステップから懐疑的な確かめの役を呼べなかったときの扱い

- **採用案**: 実装のステップの中から、プラグインのサブエージェント（`claude-harness:design-deviation-verifier`・`claude-harness:attestation-verifier`）を呼べなかったら、指示文の決まりで、そのことを `unverified`（未検証）に書いて進む。`unverified` は PR の本文の「未検証」の節に載る（記録して進む）。
- **理由**: この区切りでは、サブエージェントの定義を flywheel から渡さない（C-83 へ回す）ので、プラグインが読み込まれていない環境では呼べないおそれがある。止めると、プラグインの無い環境で `ticket-v2` が進めない。黙って飛ばすと誰も気づかない。記録して PR に載せれば、人がレビュー待ちで気づける。
- **代替案**: (1) 呼べなかったら `failure` で止める — プラグインの無い環境で使えなくなる。(2) 何もしない — 確かめを飛ばしたことが見えない。
- **影響範囲**: `prompts/ticket-v2-implement.md`・`prompts/ticket-v2-implement-acceptance-only.md`。`publish` の `unverified` の転記は今のまま。外部連携（claude-harness のプラグイン）は呼ぶだけで変えない。
- **決めた元**: これまでの問いと答え 2-3

### 実装のステップの柵とモデル

- **採用案**: 実装・直すステップは、`--agent` を使わずに起動しても、今と同じ柵（`gh pr merge` の拒否・既定ブランチへの push の拒否・`--permission-mode`・予算の上限）を起動の引数で掛ける。モデルと effort は今の `feature-implementer` の前付けと同じ `sonnet`・`high` をフローの定義の変数で明示する。
- **理由**: 主体をエージェント定義からステップのプロンプトへ移しても、本番へ届く道と上限は機械が担保する（固定する線の決定）。モデルを変えないことで、`ticket` と `ticket-v2` の比べ（#1254・#1453）で、並びの違いとモデルの違いが混ざらない。
- **代替案**: 主体のモデルを `opus` にする。比べに別の変数が混ざるので、この区切りでは採らない（定義の変数なので、写したワークスペースの定義で替えられる）。
- **影響範囲**: `ticket-v2.yaml`・`internal/flow/engine/llm.go`・`internal/flow/engine/deny.go`。

### 重い実装でも検査の場所の宣言を読む（外部連携: GitHub の CI）

- **採用案**: S6 で、両方の版が、標準の実装と同じ宣言（宛先の `.claude-harness/pr-check.json`）を同じスクリプトで読む。`where` が `ci` なら、衝突なしの取り込みの後の手元の品質ゲートを省いて PR の先頭の CI に代え、衝突を解いたときは必ず手元で回す。`skip_ci_on_push` が真なら、`commit` のステップが作る先頭と取り込みのマージのコミットに印を付け、宛先へ入れる squash（`land`・`merge`）には付けない。
- **理由**: 要求の文書の決定（標準の実装と同じにする）。宣言はリポジトリの運用を表すもので、フローごとに効いたり効かなかったりすると、同じリポジトリで CI の利用枠と検査の場所が作業ごとに変わる。squash に印が写ると、宛先の CI まで止まる。
- **代替案**: (1) 重い実装は慎重な作業に使うので、宣言に関わらず手元の品質ゲートを必ず回す — 要求が「設定が効く」と決めているので採らない。(2) 重い実装専用の宣言を作る — 宣言が増え、標準と食い違うので採らない。
- **影響範囲**: `impl-heavy.yaml`・`impl-heavy-codex.yaml`。スクリプト・出力の型・エンジンは変えない。宣言の無いリポジトリでは、PR を出すまでの振る舞いは変わらない。レビュー待ちの後の取り込みは、次の項目で決める。

### レビュー待ちの後の取り込みのコミットも、標準の実装と同じ検査の道に通す

- **採用案**: S6 に含める。両方の版で、レビュー待ちの後に宛先を取り込んで中身が変わったとき、衝突なしなら検査の場所の宣言に従い、衝突を解いたときは必ず手元の品質ゲートで検査する。重い実装だけが持つ、統合ブランチへ自動で入れる道（`merge` の後の `merge-sync`）の取り込みも同じ形にする。「レビュー待ちから後のステップは、最小の実装と重い実装で同じ」という文書と試験の決まりを改め、この動きを確かめる受入基準を足す。
- **理由**: 重い実装は main へ入れる判定などに触る作業で使うので、入れる直前の取り込みで検査が抜けないようにする。標準の実装は既にこの道を持っている。
- **代替案**: S6 は最初の PR を出すまでの道だけにし、取り込みの後の検査は別の課題にする。変更は小さいが、取り込みのコミットが検査を通らない穴が残るので採らない。
- **影響範囲**: 両方の版の `land-sync`・`land-sync-resolve`・`merge-sync`・`merge-sync-resolve` の遷移と、新しい `land-sync-resolved`・`merge-sync-resolved`、`overridable` の宣言。宣言の無いリポジトリでも、取り込みの後に手元の品質ゲートが回るようになる。`interrupted_after_land` で失敗になる区間が延びる。エンジンと `impl-minimal` は変えない。
- **決めた元**: これまでの問いと答え 1-1

### 設計のステップの時間切れには、待ちを置かない

- **採用案**: 設計のステップ（`design`）の時間切れの扱いは、S6 では変えない。続けるかを選ぶ待ちを置かず、いまの動きのままにする。これまで決まっていないと書いていた記述を消し、「やらないこと」に書く。
- **理由**: 要求の文書に挙がっていないため。決めないまま残すと、実装する人が待ちを足すべきか判断できない。
- **代替案**: 実装・指摘の直し・レビュー対応と同じ、続けられる待ちを置く。要求の範囲を広げるので採らない。
- **影響範囲**: この文書だけ。`impl-heavy.yaml`・`impl-heavy-codex.yaml` の `design` は変えない。
- **決めた元**: これまでの問いと答え 1-2

### レビューの指示文で実現する 3 点の、受入基準の範囲

- **採用案**: 再レビューでも Codex を回すこと・疑う役は中程度以上の指摘だけを見ること・軽い指摘の理由の書き方の 3 つとも受入基準に残し、「指示文が求めていること」までを確かめる。軽い指摘の基準は「軽い指摘なので疑う役に渡していないことを理由の欄に書くよう求めている」と具体的に書く。再レビューで Codex が実際に動くことは、S6 を入れた後の最初の重い実装の実行で人が見る。
- **理由**: 試験では本物の AI を動かさないので、実際にそのとおり動くかは試験では分からない。対応表の確かめの受入基準（「レビューが対応表を確かめることの、受入基準の範囲」）と同じ分け方にする。
- **代替案**: 受入基準から外し、人の確かめだけにする。指示文の決まりが後で消えても気づけないので採らない。
- **影響範囲**: 「受入基準」と「検証方法」の節。
- **決めた元**: これまでの問いと答え 1-3

### 再レビューでも Codex を回し、使えないときは記録して進む（外部連携: Codex）

- **採用案**: S6 で、Claude 版のレビューの指示文から、1 回目だけ Codex を回す条件を外し、レビューのステップが動くたびに回す。使えないときは、1 回目と同じく `unverified` に書いて進む。Codex 版は、直した後も毎回 Claude の `peer-review` を通る並びが既にあるので変えない。
- **理由**: 要求の文書の決定。直した後の中身は、1 回目の Codex のレビューが見ていない。使えないことで止めると、Codex の利用の上限のたびに重い実装が進まなくなる。
- **代替案**: (1) 標準の実装のように、Codex のレビューを独立のステップにして flywheel が直接起動する — レビューの並びと出力の型が変わり、今回の要求（再レビューでも回す）より範囲が広いので採らない。(2) 再レビューで Codex が使えなければ人の判断を待つ — 要求が「いまと同じく進む」と決めているので採らない。
- **影響範囲**: `prompts/ticket-v2-self-review.md`。直しのあった実行で、レビューの時間と Codex の利用が増える。出力の型・定義の遷移・回数の上限は変えない。

### 指摘を疑う範囲を中程度以上にし、軽い指摘は疑わずに PR に残す

- **採用案**: S6 で、疑う役（Claude 版は `@finding-verifier`、Codex 版は Codex が自分で行う手順）の対象を、重さが `medium` 以上の指摘だけにする。軽い指摘は疑わず、直すべき指摘にもせず、軽い指摘なので疑う役に渡していないことを理由の欄に書いて `residual_findings` に全件載せる。疑う役はレビューのステップの中に置いたままにする。
- **理由**: 要求の文書の決定。直すべき指摘の境目（`fix_threshold`）は `medium` なので、軽い指摘は疑っても疑わなくても直しの対象にならず、結果が変わらない所に手間をかけている。黙って捨てると、人が気づく機会が無くなる。
- **代替案**: (1) 軽い指摘を PR に載せない — 人が読めなくなるので採らない。(2) 対象を `fix_threshold` に合わせて動かす — 要求は「中程度以上」と固定で決めており、写した定義で境目を `high` に上げたときに中程度の指摘が疑われずに PR に残るので採らない。
- **影響範囲**: `prompts/ticket-v2-self-review.md`・`prompts/impl-heavy-codex-review.md`。`agents/finding-verifier.md`・`merge-review` での使い方・出力の型は変えない。

### コミットのステップは標準の実装と同じ軽いモデルで動かす

- **採用案**: S6 で、両方の版に `quick` のモデルと effort を足し、`commit` だけが使う。Claude 版は `sonnet`・`low`、Codex 版は `gpt-6.3-astra`・`low`。
- **理由**: 要求の文書の決定。コミットは、済んだ変更をまとめて記録するだけで、設計やレビューの判断をしない。
- **代替案**: 取り込みの衝突を解くステップも軽いモデルにする（標準の実装はそうしている）。要求はコミットのステップだけを挙げており、衝突の解消は中身を変えるので、重い実装では主体のモデルのままにする。
- **影響範囲**: `impl-heavy.yaml`・`impl-heavy-codex.yaml` の `models`・`efforts`・`commit`。

### 開発中の印を外す条件（S1 の条件を改める）

- **採用案**: 開発中の印は、S6 の機能のそろえとレビューの強化が両方の版に入った後に外す。移す順の ②〜⑤ の残りは、印を外す条件にしない。
- **理由**: 要求の文書の決定（1〜4 が済んだら外す）。S1 の決定「新しい標準の形: Claude 主体だけ・開発中の印・過去のバージョンを残す」のうち、印を外す条件だけを置き換える。その項目は S1 の時点の決定の記録として残す。Claude 主体だけで出すとした点も、後の区切りで `impl-heavy-codex` が入ったので、いまの実物とは違う。
- **代替案**: S1 のとおり ⑤ の完了まで付けておく。既に大事な作業で使っているのに開発中と表示され続け、フローを選ぶ人が迷うので採らない。
- **影響範囲**: `impl-heavy.yaml` の `description` と冒頭のコメント・印に触れている文書・画面の見本・試験。J2 の表示名と `impl-heavy-codex.yaml` には印が無いので変えない。

### DB スキーマ・実行の記録

- ストア（SQLite）のスキーマは変えない。実行の記録（`.flywheel/flow/runs/<実行の識別>/` の追記ファイル）の形も変えない（設計のステップの作業ツリーの確かめの失敗は、いまのステップの失敗の記録に理由を入れて残す）。S6 でも、どちらも変えない。
