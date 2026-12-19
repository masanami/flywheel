# 簡易フローの新しい定義（ticket-light-v2）: 使える状態を先に出す

## 概要

簡易フロー（タスク 1 つを実装して PR にする内側のフローの簡略版）を、「穴があっても使える状態を早く出し、使いながら品質を上げる」進め方へ寄せた新しい定義を、いまの簡易フロー `ticket-light` とは別の名前のシステムのフロー `ticket-light-v2` として足す（masanami/flywheel#1932。オーナーの決定 2026-12-13）。

`ticket-light` の定義・プロンプト・出力の型は変えない。`ticket-light-v2` を使うには、委譲先の宣言の操作の `flow` に並べる。

この版では、PR の宛先の宣言 `.claude-harness/pr-check.json` に項目 `skip_ci_on_push` を足し、真のとき、flywheel が作業ブランチへ push するコミットのメッセージに `[skip ci]` を付けて、プロダクトのリポジトリの GitHub Actions が PR への push で走らないようにする（masanami/flywheel#2010。オーナーの決定 2026-12-14）。宣言が無い・偽なら、いまと同じ。ここまでは実装済み（スライス S1）。

今回の区切り（スライス S2。課題 tom-C-223）では、同じ宣言を、標準の実装の Codex 版 `impl-codex` でも効かせる。動きは、Claude 版の標準の実装 `impl` と同じにする。

名前について: フローの名前の整理（masanami/flywheel#1867）で、`ticket-light-v2` は `impl`（標準の実装）に変わった。この文書の `ticket-light-v2` は、いまの `impl` を指す。`impl-codex` は、主の AI が Codex のワークスペースで `impl` を選んだときに動く版で、`impl` と同じ並びを Codex で動かす（レビューのステップ `codex-review` の代わりに、Claude の別系統のレビュー `peer-review` を持つ）。

## 背景・目的

実績（12-09 の版）では、1 タスクの時間のうち実装そのものは 3 分の 1 ほどで、残りは入れる前の確かめの往復だった。簡易フローでも、ほぼ同じ差分を、セルフレビュー・完了の検証・マージ前の確かめの 3 回、別々の会話で読んでいる。確かめの重なりを減らし、別のモデルの目を 1 回入れる。

### 会社での利用と GitHub Actions の利用枠（masanami/flywheel#2010）

flywheel を会社でも使う。会社の GitHub Actions の利用枠は、よく上限に達する。いまある宣言だけでは、PR への push で走る CI を止められない。

- `.claude-harness/pr-check.json` の `{"where": "local"}` にすると、flywheel は CI を起動せず（Linux で壊れうる変更のときの `linux-ci` を除く）、機械の検査を手元の品質ゲートで回す。
- `.claude-harness/ci.json` の `{"trigger": "after-merge"}` にすると、flywheel は PR の CI を待たない。

ただし、プロダクトのリポジトリのワークフローが「PR への push で走る」設定だと、flywheel が push するたびに GitHub の側で CI が走り、利用枠を使う。flywheel が起動しなくても止められない。GitHub は、push の先頭のコミットのメッセージに `[skip ci]` を含む push と、それによる PR の更新では、`push`・`pull_request` のきっかけのワークフローを走らせない（GitHub の文書による。flywheel の実物では未確認。本物の GitHub での確かめは、下の「検証方法」の節のとおり、会社へ展開した最初の課題でオーナーが見る）。

### Codex 版の標準の実装に残っている穴（S2）

`skip_ci_on_push` は、標準の実装の Claude 版（`impl`）と、重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`）で効く。標準の実装の Codex 版（`impl-codex`）だけは効かない。会社では Codex を主に使う予定なので、このままだと、宣言を真にしても push のたびに CI が動き、利用枠を使う。

いまの `impl-codex` の定義で確かめたこと:

- `check-where` のステップは既に在り、`where` の値で手元の品質ゲートを回すかを選んでいる。`check-where` の出力には、印を付けるかの値（`skip_ci`）も既に入っている。
- 印を付けるステップ `skip-ci-mark` が無く、`check-where` の次は `sync` である。
- 取り込みの段（`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved`）と入れる段（`land`）に、`skip_ci` を渡していない。
- 宣言を読むスクリプト・印を付けるスクリプト・取り込みと入れる段の action は、どのフローからも使える形で実装済みである。

### 順番

フローの名前の整理（masanami/flywheel#1867）の後、会社へ展開する前に入れる。#1867 で `ticket-light-v2` の名前が変わったときは、この仕様は名前を変えた後のフローに当てる（宣言のファイルの名前・項目の名前は、名前の整理とは関係なく変えない）。

S2 の実装は、masanami/flywheel#2194 が main に入ってから始める（オーナーの決定。#2194 も同じフローを変えるため）。S2 が main に入ったら、元の Issue の masanami/flywheel#2010 を閉じる。

この文書を書いた時点で、#2194 の変更は対象のリポジトリの中に見当たらず、その中身は確かめていない。S2 の仕様は、#2194 の前の `impl-codex` を読んで書いた。実装を始める前に、#2194 が main に入ったことを確かめ、変更後の `impl-codex` で次の点を見直す。

| 見直す点 | 食い違いうる理由 | 関係する受入基準 |
|---|---|---|
| `commit` から `publish` までのステップの並び | 印は `commit` の後・品質ゲートの前に付ける。#2194 がこの間の並びを変えると、`skip-ci-mark` を置く所が変わりうる | コミットのステップのコミットに印を付ける基準・品質ゲートの先頭と push する先頭が同じ基準 |
| 取り込みの段と入れる段の数と名前 | #2194 が段を足す・分けると、`skip_ci` を渡す所が増えうる | 取り込みのマージのコミットに印を付ける基準・squash に印を含めない基準 |
| レビュー対応（`respond`）の push の仕方 | #2194 がレビュー対応の push を flywheel の側へ移すと、「レビュー対応のステップが自分で push する」という前提が変わる | レビュー対応のコミットを書き換えない基準 |
| `impl` と `impl-codex` の違い | #2194 が片方だけを変えると、「`impl` と同じ」の中身が変わる | `flywheel flow check` の基準のほかは、すべて `impl` の振る舞いにそろえた基準 |

食い違いが見つかったら、黙って読み替えず、仕様への指摘として PR の説明に書く。

## 決定（オーナー 2026-12-13）

- レビューと、その指摘の直しのステップは 1 回踏む。
- レビューは、別のモデルの目（Codex のレビュー）を使う。Codex が使えないとき（入っていない・認証が切れている・利用の上限・途中で落ちた・時間切れ）は、Claude のレビュー役で代える。
- レビュー待ち（完了の検証へ渡す所）は残す。
- マージ前の確かめ（`merge-review`）は外す。統合ブランチへ入れる操作の機械の確かめ（承認した中身と同じ・宛先の最新を含む）は残す。
- いまの簡易フロー（`ticket-light`）は書き換えず、新しい定義を足す。

### 絞った形（オーナー 2026-12-14。masanami/flywheel#1974）

`ticket-light-v2` そのものを、次の形へ絞った（新しいフローは足していない。`ticket-light` は変えていない）。実績（12-14）では、小さな直しでも 1 件に 38〜163 分かかり、時間の大半は確かめと待ちだった（重い機械の検査が 3 回前後）。

- 手元の品質ゲートの全体（`quality`）は、宛先の取り込みで衝突を解いたときだけ回す。
- 重い機械の検査は、通常の道で 1 回。どこで回すか（手元か、PR の先頭の CI か）は、プロダクトの宣言で選ぶ。
- CI が落ちたら、機械が 1 回は自分で回し直す。それでも落ちたときだけ、直すステップ（AI）へ進む。
- 直しの後の確かめ直しは、**いったん外す。試してから決める**（本物で流した実績を見て、戻すかを決める）。レビューのステップ（`self-review`）は「直すか直さないかの判断点」として残す。
- コミットのステップ（`commit`）は、実装とは別のステップのまま残す。
- PR に付くレビューを待つこと・完了の承認は省く。完了の検証は形を変えて残す（本体の側の変更。masanami/flywheel#1975）。レビュー待ち（`review`）のステップは、本体が完了の検証を掛けて「入れてよい」を返す接点なので、定義には残している。

2026-12-10 の決定「外せない線は PR・レビュー待ち・マージ」は変わらない。`ticket-light-v2` はこの 3 つを持つ。マージ前の確かめ（`merge-review`）は外せない線に入っていない。

### PR の push で CI を走らせない宣言（オーナー 2026-12-14。masanami/flywheel#2010・問い 182 の「1」）

- 宣言で選べるようにする。`.claude-harness/pr-check.json` に項目を足す。宣言が無い・偽なら、いまと同じ。
- 真のとき、flywheel が作業ブランチへ push するコミットのメッセージに `[skip ci]` を付ける。
- 機械の検査は、手元の品質ゲートで回す（`where: local` と組にする前提）。
- main の保護で「必須のチェック」があるリポジトリでは、チェックが付かずに入れられなくなる。そうしたリポジトリでは宣言を付けない（文書に書く）。

### 標準の実装の Codex 版にも効かせる（オーナー。課題 tom-C-223 の要求の文書）

- `impl-codex` でも、`skip_ci_on_push` を効かせる。動きは、Claude 版の標準の実装 `impl` と同じにする。
- 設定が無いとき、または無効のときは、いまの動きを変えない。
- 「Codex 版の標準の実装には効かない」と書いてある文書を直す。
- main に入れるときのコミットで CI を止めること・最小の実装（`impl-minimal`）への対応・利用者がすでに複製したフローの書き換えは、やらない。
- masanami/flywheel#2194 が main に入ってから始める。

## 並び

通常の道（宣言が「CI で回す」のとき）:

`resolve → (integration) → branch → workspace → implement → codex-review → self-review → commit → check-where → skip-ci-mark → sync → check-route → publish → ci-decide → ci → ci-head → linux-ci → review → land → cleanup`

`ci-decide`（CI を待つかを決めるステップ。仕様は `docs/features/ci-wait-once-before-main.md`）は、PR を出した（`publish` の `opened`・`updated`）直後と、取り込んだ先頭を push した（`land-push` の `pushed`）直後に通る。行き先は 2 つだけ: 待つ作業は `ci`、待たない作業はレビュー待ち。スクリプトの時間切れ・誤り・型に合わない出力は `ci`（待つ側）へ進む。`ci-head` は `linux-ci` に渡す今の先頭（作業ツリーの HEAD）を読むだけのステップで、`publish` の先頭は取り込みの push の後で古くなるため、どの道から来ても同じ先頭で `linux-ci` を回すために挟む。

AI の呼び出しは 4 回（`implement`・`codex-review`・`self-review`・`commit`）、重い機械の検査は 1 回（`linux-ci` が PR の先頭で起動する CI）。上の並びは、宛先が main の作業と、作業ごとに待つ宣言を持つ製品の作業の道。課題の統合先（`uses_integration` が真の実行の宛先 `integration/…`）へ入れる作業は、作業ごとに待つ宣言（`pr-check.json` の `where: ci`・`ci.json` の `after-merge` でない `trigger`）が無ければ、`ci-decide` からレビュー待ちへ直接進み、`ci`・`linux-ci` を通らない（CI を起動も待ちもしない。main に入れる前に、上げるフローが累積の差分で Linux の CI を回して確かめる）。待たなかった理由は、`ci-decide` の出力の `detail` に残る（「main の前にまとめて確かめる」）。人が `base` の入力か Issue の `Base:` の行で選んだ、main でも統合先でもないブランチ宛ては、宣言によらず `ci`・`linux-ci` を通る。宣言を読めないときは待つ。前に `linux-ci` を確かめた先頭から、衝突の無い取り込みだけで動いた先頭も待たない（`scripts/merge-only-check.sh` が git の事実で見分け、前の記録が無い・結果が `failed`・`unverified`・`failed_no_log`・`skipped_no_ci`・手の変更が混ざるときは待つ）。`skip-ci-mark` は AI を呼ばないステップで、宣言の `skip_ci_on_push` が偽のときは何も変えない。

標準の実装の Codex 版（`impl-codex`）も同じ並びで、`codex-review` が `peer-review`（Claude の別系統のレビュー）に替わる。S2 で `skip-ci-mark` を `check-where` と `sync` の間に足し、`commit` から後の並びを `impl` と同じにする。

1. 作る（`implement`。実装と、関係する領域の試験）
2. Codex のレビュー（`codex-review`。flywheel が Codex を直接起動する。1 回の実行につき 1 回だけ）
3. レビュー（`self-review`。直すか直さないかの判断点。Codex の指摘を分けて返す。Codex が使えなかったときは Claude のレビュー役に代える。1 回の実行につき 1 回だけ）
4. コミット（`commit`）
5. 重い機械の検査をどこで回すか・push で CI を走らせないかを読む（`check-where`）→ コミットに `[skip ci]` の印を付ける（`skip-ci-mark`。宣言が真のときだけ）→ 宛先の取り込み（`sync`）→ 振り分け（`check-route`）→ PR（`publish`）
6. 機械の検査（`ci`・`linux-ci`）
7. レビュー待ち（`review`。本体が完了の検証を掛ける接点）→ 宛先へ入れる（`land`。マージ前の確かめは無い）

分かれ道:

| きっかけ | 進み方 |
|---|---|
| レビューが「直す」と決めた指摘がある | `self-review → self-review-fix → commit`（直しは 1 回。直した後はレビューへ戻らない。`commit` の後は通常の道と同じく `check-where → skip-ci-mark → sync` を通る） |
| 宣言が「手元で回す」（既定。宣言が無いときも） | `check-route → quality → publish`（手元の品質ゲートを PR の前に 1 回回す。CI は、いままでどおり PR の CI を待ち、Linux で壊れうる変更のときだけ起動する） |
| 宛先の取り込みで衝突した | `sync → sync-resolve → sync-resolved → quality → publish`（衝突を解いた先頭は、宣言に関わらず手元の品質ゲートを通す） |
| CI が落ちた（`linux-ci` が起動した run） | 1 回目は機械が自分で回し直す（同じステップをもう一度。AI は呼ばない）。それでも落ちたら `linux-ci-red → fix → commit → check-where → skip-ci-mark → sync → check-route → publish → ci → linux-ci`（直しの回数の上限は `rework`） |
| PR の push で走った CI が落ちた（`ci` の `red`） | すぐ `fix` へ（機械から回し直す口が無いので、いままでどおり） |
| 手元の品質ゲートが落ちた | 待ち（`quality-failed`）で止まる（いままでどおり。答える者が、回し直すか直しへ回すかを選ぶ） |
| 決まった形で返さなかった（`commit`・`self-review-fix`・`fix`・`implement-fix`） | 同じステップを 1 回だけやり直す（実装の会話の続きで、もう一度返させる）。それでも駄目なら失敗（重い実装の両方の版 `impl-heavy`・`impl-heavy-codex` も、`self-review-fix`・`fix`・`commit` に同じ形を持つ。`implement-fix` は無い） |
| 実装の途中で設計・要件の逸脱を見つけた | 待ち（`implement-deviation`）→ 人の指示で続きを実装（`implement-fix`）→ `codex-review`（レビューを通らずに PR へは進まない） |
| レビュー待ちで差し戻された（`respond`） | `respond → quality → publish → ci-decide → (ci → ci-head → linux-ci →) review`（通常の道では通らない。統合先へ入れる作業では、`ci-decide` がレビュー待ちへ直接戻す） |
| 入れる操作が「宛先より遅れている」を返した | `land-sync` で取り込む。衝突なしなら宣言で振り分け（`check-route`）、衝突を解いたら手元の品質ゲート（`land-sync-resolved → quality`） |

## 重い機械の検査をどこで回すか（プロダクトの宣言）

PR の宛先（`origin/<base>`）の `.claude-harness/pr-check.json` に書く。`check-where`（`scripts/pr-check-where.sh`）が読む。

```json
{"where": "ci"}
```

```json
{"where": "local", "skip_ci_on_push": true}
```

| 値 | 動き |
|---|---|
| `local`（既定。宣言が無い・読めない・知らない値のときも） | 手元の品質ゲート（`quality`）を PR の前に回す。CI を持たないプロダクトでは、これが唯一の機械の検査。CI まわりは絞る前と同じ（PR の CI があれば待ち、Linux で壊れうる変更のときだけ `linux-ci` が起動する） |
| `ci` | 手元の品質ゲートを通常は回さない。PR の先頭で CI を 1 回回して待つ。PR の push で CI が走るプロダクトでは、`ci` がその CI を待つ。PR では CI が走らない（`ci.json` が `after-merge`）・PR にチェックが無いプロダクトでは、`linux-ci` が「Linux で壊れうる変更か」の規則に関わらず CI を起動して待つ（`scripts/linux-ci.sh` の `--always true`） |

| 項目 `skip_ci_on_push` の値 | 動き |
|---|---|
| 無い・`false`（既定） | いまと同じ。flywheel が push するコミットに印を付けない |
| `true` | flywheel が作業ブランチへ push するコミットのメッセージに `[skip ci]` を付ける（付ける所は「PR の push で CI を走らせない」の節）。宛先へ入れる squash のコミットには付けない |

- 宣言は、作業ブランチではなく宛先から読む（品質ゲートの宣言と同じ。実装した子が同じ PR の中で書き換えても、その PR の判定は変わらない）。
- 宣言が宣言の形でないとき・宛先を取り直せないときは、検査を省く側へは倒さず `local` にする。宣言の形は「オブジェクトで、項目は `where` と `skip_ci_on_push` だけ。`skip_ci_on_push` があれば真偽値」。形でないとき（知らない項目がある・`skip_ci_on_push` が真偽値でない、を含む）は、`where` を `local`、`skip_ci_on_push` を偽として読む（CI を止める側へも倒さない）。
- `where` の値が知らない値のときは、宣言の形でないものとして、`where` を `local`、`skip_ci_on_push` を偽として読む（`where` の入力ミスで、CI を止める設定だけが効かないようにする）。
- 宣言が `ci` でも、起動できる CI が宛先に無い（`skipped_no_ci`）・`linux-ci.json` で外してある（`disabled`）ときは、機械の検査が 1 回も回らないままレビュー待ちへ進む。記録（`linux_ci`）には「確かめていない」と残り、完了の検証は「判断できない」にする。CI を持たないプロダクトは `ci` を宣言しない。
- flywheel 自身は `{"where": "local"}` を宣言する。統合ブランチ宛てでは手元の `make gate-pr` で差分を検査する。通常の PR チェックは `after-merge` で待たず、Linux 固有の問題が起きうる変更だけ `linux-ci` で確認する。宣言は PR の宛先から読む。PR への push で CI が走らないため `skip_ci_on_push` は指定しない。
- この版より前の flywheel は、`skip_ci_on_push` を知らない項目として読み、宣言全体を形でないものとして `local` にする（`where: ci` を書いていても `local` になる）。宣言を足すのは、この版の flywheel を使う所だけにする。
- 宣言の形・読み方・読めないときの倒し方は、S2 でも変えない。`impl-codex` は、`impl` と同じスクリプトで同じ宣言を読む。

### 宣言を読むフロー

| フロー | `where` | `skip_ci_on_push` |
|---|---|---|
| 標準の実装の Claude 版（`impl`。旧名 `ticket-light-v2`） | 読む | 読む（S1） |
| 標準の実装の Codex 版（`impl-codex`） | 読む | 読む（S2。S2 の前は読まなかった） |
| 重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`） | 読む | 読む（`docs/features/ticket-v2.md` の S6） |
| 最小の実装（`impl-minimal`） | 読まない | 読まない |

## PR の push で CI を走らせない（`skip_ci_on_push`）

宣言が真のとき、flywheel が作業ブランチへ push しうる先頭のコミットに、`[skip ci]` の印を付ける。GitHub は push の先頭のコミットのメッセージを見るので、印は「push のときに先頭になりうるコミット」に、作ったときに付ける。品質ゲート（`quality`）が結果を記録した先頭と、push する先頭を同じに保つため、印は品質ゲートより前に付け、push の直前には付けない。

この節の決まりは、標準の実装の両方の版（`impl`・`impl-codex`）に同じに当てる。

### 印を付ける所

| コミット | 作る者 | 印の付け方 |
|---|---|---|
| コミットのステップ（`commit`）のコミット（直しのステップ `self-review-fix`・`fix` の直しも、`commit` を通ってコミットされる） | Claude（`impl-codex` では Codex。指示文はどちらも `prompts/ticket-commit.md`） | 次の `skip-ci-mark` が、機械で付ける（指示文は変えない。`ticket-commit.md` はほかのフローと共用） |
| 宛先の取り込みのマージのコミット（`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved` の action `sync` が作る） | flywheel（`internal/flow/engine` の取り込み） | `with` の `skip_ci` が真なら、マージのコミットのメッセージの本文に `[skip ci]` の行を足す（題名 `Merge remote-tracking branch 'origin/<base>'` は変えない） |
| 衝突を解いたマージのコミット（`sync-resolve`・`land-sync-resolve`） | Claude（`impl-codex` では Codex。指示文はどちらも `prompts/sync-resolve.md`。`git commit --no-edit` でマージを終える） | 取り込みが衝突したときに git が残すマージのメッセージに、上の印が入っているので、そのまま引き継ぐ（指示文は変えない） |

- `skip-ci-mark`（`scripts/skip-ci-mark.sh`。AI を呼ばない `command` のステップ）は、`check-where` の後・`sync` の前に置く。`commit` の後はどの道（通常・`self-review-fix` の後・`fix` の後）でも `check-where → skip-ci-mark → sync` を通る。宣言が偽なら何もしない。真なら、作業ツリーの先頭（`HEAD`）が次のすべてに当たるときだけ、メッセージだけを書き換えて（中身のツリーは変えない）本文の最後に `[skip ci]` の行を足す。
  - メッセージにまだ `[skip ci]` が無い。
  - まだ origin の作業ブランチに無い（push していない）。push 済みのコミットは書き換えない。
  - マージのコミットでない（親が 1 つ）。
- 上に当たらず付けなかったとき（push 済み・マージのコミット・リポジトリのフックに拒まれた）は、実行を止めずに `sync` へ進み、付けなかった理由をステップの出力に残す。その push では CI が走りうる。
- 何もコミットしなかった（`commit` が前の先頭をそのまま返した）ときは、先頭は push 済みなので書き換えない。このときは新しい push が無いので、CI も走らない。

### 宛先へ入れる squash のコミットには付けない

- `land` が入れる squash のコミットのメッセージ（題名と本文の両方）に、`[skip ci]` を含めない。宛先（main など）への push の CI は、会社の運用に任せる。
- GitHub の squash の既定の本文は、リポジトリの設定によっては PR のコミットのメッセージを並べるので、何もしなければ印が本文に写りうる（GitHub の文書による。未確認）。宣言が真のとき、`land` は squash の本文を明示して渡し、その本文に `[skip ci]` を含めない（本文の中身は実装で決める）。題名はいまと同じ「PR の題名 (#番号)」。
- `impl-codex` では、印を付けることと、`land` へ `skip_ci` を渡すことを、必ず一緒に入れる。印だけを先に入れると、上のとおり印が squash に写り、宛先の CI まで止まりうる。

### `where` との組み合わせ

- `where: local` と組にするのが前提の使い方（機械の検査は手元の品質ゲートで回す）。
- `where: ci` と組にしても止めない。PR の push では CI が走らないので、`ci` のステップはチェックが現れないことを確かめた後に `none`（`ci.json` が `after-merge` なら `skipped`）を返し、`linux-ci` が規則に関わらず PR の先頭で CI を 1 回起動する（`workflow_dispatch` の起動は `[skip ci]` で止まらない）。重い機械の検査は 1 回のままで、利用枠は push ごとではなく 1 回分になる。
- `ci.json` が `after-merge` でないときは、`ci` のステップが「チェックが 1 つも無い」と確かめるまで約 2 分待ってから進む（いまの `ci-wait.sh` の決まり）。この待ちを省きたいプロダクトは、`ci.json` を `{"trigger": "after-merge"}` にする。

### flywheel が起動する CI は、この宣言では止めない

- `[skip ci]` が止めるのは、PR への push と PR の更新をきっかけに走るワークフローだけ。flywheel が手動で起動する CI（`linux-ci`。複製したフローが持つ取り込みの後の `land-ci`・`sync-ci` を含む）は、この宣言では止めない。止めたいプロダクトは、いまある宣言 `.claude-harness/linux-ci.json` の `{"enabled": false}` を使う（`linux-ci`・`land-ci`・`sync-ci` は `disabled` を返して起動しない）。GitHub Actions をまったく使わずに回すときの組は、`pr-check.json` の `{"where": "local", "skip_ci_on_push": true}`・`ci.json` の `{"trigger": "after-merge"}`・`linux-ci.json` の `{"enabled": false}` の 3 つ。

### 入れる操作が、チェックの付かない先頭で待ち続けないこと（masanami/flywheel#1995 との関係）

- 印を付けた先頭には、PR の push で走るチェックが付かない。`land` のチェックの確かめ（`checksNotPassing`）は、チェックが 0 件の PR を通すので、チェックが無いことでは止まらない（いまの決まり。この仕様では変えない）。
- `ci` のステップは、チェックが 0 件のまま約 2 分続けば `none` で進む（いまの決まり）。待ち続けない。
- 組み込みの定義は、取り込みの後に `land-ci`・`sync-ci` で CI を起動しない（取り込んだ先頭は `ci-decide` を通る。待つ作業は `ci`・`linux-ci` で Linux の CI を確かめ直し、衝突の無い取り込みだけなら待たない）。スクリプト `land-ci.sh` は、複製したフローのために残してある。複製したフローで `land-ci`・`sync-ci` が起動した先頭は、その run のチェックが終わっていなくても、`land` は未完了だけを理由に `blocked` を返さない（待つかは「入れてよい」を返す core が決める。衝突の無い取り込みだけなら、取り込む前の中身のチェックを根拠に待たずに入れる。[ci-wait-once-before-main.md](ci-wait-once-before-main.md)）。失敗・取り消しがあれば `blocked` を返してレビュー待ちへ戻る。この run は `[skip ci]` では止まらない。

### 必須のチェックがあるリポジトリでは宣言しない

- 宛先（main・統合ブランチ）の保護で「必須のチェック」を置いているリポジトリでは、印を付けた先頭にチェックが付かず、GitHub が入れる操作を拒む（`land` は `blocked` でレビュー待ちへ戻り、そのままでは入らない）。そうしたリポジトリでは `skip_ci_on_push` を宣言しない。flywheel は保護の設定を読まない（`check-where` は git だけを使う）ので、宣言した者がこれを守る。
- このことを、この文書と `docs/features/flow-customization.md` の宣言の説明に書く。
- S2 の後は、主の AI が Codex のワークスペースにも同じ注意が当てはまる。S2 の前は、宣言を真にしていても `impl-codex` の push には印が付かなかったので、必須のチェックがあるリポジトリで誤って宣言していても表に出ていない。

### 印を付けない push

- レビュー対応（`respond`）が push するコミットには、印は付かない。標準の実装の両方の版で同じ扱いにする。
  - `impl` では、プラグインのスキル（`/pr-review-respond`）が自分でコミットして push するので、flywheel の側から付けられない。レビュー対応の中身を flywheel へ移すとき（masanami/flywheel#1962）に、印を付けるかを決める。
  - `impl-codex` では、プラグインのスキルを呼ばず、flywheel が持つ指示文（`prompts/codex-ticket-respond.md`）で Codex がコミットして push する。指示文を変えれば付けさせることはできるが、S2 では付けない。要求は Claude 版と同じ動きにすることで、Claude 版は付けていないため。
  - このため、宣言が真でも、レビュー対応が push したときは、その push で CI が 1 回走りうる。レビュー対応は通常の道では通らない。
- 人が作業ブランチへ push したコミットには、flywheel は印を付けない。

### 標準の実装の Codex 版への当て方（S2）

`impl-codex` の定義を、次のとおり直す。ステップの形は `impl` の同じ名前のステップに合わせる。

- `check-where` の行き先を `sync` から `skip-ci-mark` へ変え、`skip-ci-mark`（`run: skip-ci-mark`）を足して `sync` へつなぐ。`skip-ci-mark` へは、`check-where` が返した `skip_ci` を渡す。
- 取り込みの段（`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved`）と入れる段（`land`）に、`check-where` が返した `skip_ci` を渡す。どの段へ入る道も `check-where` を通っている。
- レビュー対応（`respond`）・手元の品質ゲート（`quality`）・CI まわり（`ci`・`linux-ci`・`land-ci`・`sync-ci`）のステップと、モデル・effort・予算・時間の上限は変えない。
- 指示文（`prompts/ticket-commit.md`・`prompts/sync-resolve.md`・`prompts/codex-ticket-respond.md`）・スクリプト・出力の型・エンジンは変えない。

宣言が無い・偽のとき、`skip-ci-mark` のステップは実行の記録に現れるが、コミットを変えない。push する中身・コミットのメッセージ・入れる操作の引数は、S2 の前と同じになる（`impl` と同じ扱い）。

効き始める時期:

- S2 を含む版の flywheel で新しく始めた実行から効く。始めてある実行は、始めたときに写した定義のまま動く。
- 宣言を既に真にしているリポジトリでは、版を上げると、設定を変えなくても `impl-codex` の push に印が付き始める。
- 利用者が `impl-codex` を複製したフローは、書き換えない。複製では、これまでどおり印は付かない。複製に取り込みたい利用者は、複製し直すか、上と同じ直しを自分で入れる。派生元より新しい標準が出たことは、いまの知らせ（`flywheel flow check` など）で分かる。

### 直す文書（S2）

「`impl-codex` には効かない（まだ読まない）」と書いてある次の文書を、S2 の後の振る舞いに直す。

| 文書 | 直す所 |
|---|---|
| この文書 | この下書きで直している |
| `docs/features/flow-customization.md` | `skip_ci_on_push` の説明の「標準の実装の Codex 版（`impl-codex`）などはまだ読まない（後回し）」。すぐ上の `where` の説明が、`impl-codex` を「この宣言を読まない」フローに挙げている所も直す（いまの `impl-codex` は `where` を既に読んでいるので、実物と合っていない） |
| `internal/flow/README.md` | `skip_ci_on_push` の説明の「標準の実装の Codex 版（`impl-codex`）はまだ読まない」 |
| `docs/features/ticket-v2.md` | 「S6 でやること」と「やらないこと」で、`impl-codex` がまだ読まない・後の区切りとして受け持つと書いている 2 か所に、この文書の S2 で読むようにしたことを添える。S6 の時点の記述と受入基準の文は変えない |

読まないフローとして書き残すのは、最小の実装（`impl-minimal`）だけになる。試験の注記にある「S2 として後回し」も、試験を直すときに一緒に直す。

直した後は、上の表の文書に、`impl-codex` には `skip_ci_on_push` が効かないと読める、いまの振る舞いとしての記述が無い状態にする（人が PR で確かめる）。

## `ticket-light` との違い

| 所 | `ticket-light` | `ticket-light-v2` |
|---|---|---|
| Codex のレビューのステップ（`codex-review`） | 無い | 実装の後に 1 回。`engine: codex` のステップで、flywheel が Codex を直接起動する（プラグインのスクリプトを通さない）。指摘を返すだけで、直さない |
| レビューのステップ（`self-review`）の 1 回目 | Claude のレビュー役 2 人を並べて呼ぶ（Codex は使わない） | Codex のレビューが完了していれば、その指摘を重さの境目で分けて返すだけ（Claude のレビュー役は呼ばない）。Codex が使えなかったときだけ、Claude のレビュー役 2 人（`code-reviewer`・`design-reviewer`。flywheel が持つ定義）に代える |
| 直しの後 | レビューのステップへ戻り、Claude のレビュー役 2 人をもう一度呼ぶ | レビューへ戻らず、コミット（`commit`）へ進む（確かめ直しは、いったん外した。試してから決める） |
| レビューのステップの出力 | `schemas/self-review-result.json` | `schemas/ticket-light-v2-review-result.json`（どの目で見たか `reviewed_by`〔`codex`・`claude`〕と、Codex から代えた理由 `fallback_reason` を足した）。`residual_findings` は「直さないと決めた指摘」だけ（直すと決めた指摘は、直すステップが直すので入れない） |
| 手元の品質ゲート（`quality`） | PR の前に必ず回す | 宣言が `local` のときと、衝突を解いた後・レビュー対応の push の後・人の push で先頭が動いた後だけ |
| CI が落ちたとき（`linux-ci` の `failed`） | すぐ直すステップ（`fix`）へ | 機械が 1 回は自分で回し直し、それでも落ちたら `fix` へ |
| 実装・直すステップの中の品質の検査 | プラグインのスキル（`/quality-check`）で必須ゲートを通す | 関係する領域の試験だけを自分で回す（スキルを呼ばない）。品質ゲートの全体は `quality` のステップが回す |
| 品質ゲート（`quality`）と CI 待ち（`ci`） | プラグインのスクリプトを呼ぶつなぎ（`quality-gate`・`ci-wait-pr`） | プラグインに頼らないつなぎ（`repo-quality-gate`・`pr-ci-wait`。標準のフロー `ticket-v2` と同じ）。結果ごとの行き先は同じ |
| レビュー待ちの `ready`（呼び出し元の側で反映まで済ませた） | 統合ブランチ宛てなら `merge-review` → `merge`、既定ブランチ宛てなら `human-merge` | 宛先の種類に関わらず `human-merge`（PR の実状態を確かめる待ち。flywheel は入れない） |
| マージ前の確かめとその後ろ（`merge-route`・`merge-review`・`merge`・`merge-sync`・`merge-sync-resolve`・`merge-push`） | 持つ | 持たない |
| PR の push で CI を走らせない宣言（`pr-check.json` の `skip_ci_on_push`） | 読まない | 読む。真なら、push しうるコミットに `[skip ci]` を付ける（`skip-ci-mark`・取り込みのマージのコミット）。squash には付けない |

レビュー待ちの `land` から先（`land`・`land-push`）・Claude のステップのモデルと effort・予算は `ticket-light` と同じ（`land`・取り込みの action へ `skip_ci` を渡すことを除く）。レビューの指摘の直しは 1 回（レビューへ戻らないので、回数の上限 `limits.self_review` は持たない）。Codex のレビューのステップのモデルは `gpt-6.2-sol`、effort は `medium`。

## プラグインに頼らない

`ticket-light-v2` の定義と、それが指す指示文・スクリプトは、レビュー対応（`respond`）を除いて、プラグイン（claude-harness）のスクリプト・スキル・エージェントの定義を使わない。

- Codex は、flywheel が `engine: codex` のステップとして直接起動する。
- Claude のレビュー役は、指示文の `@code-reviewer`・`@design-reviewer` が指す flywheel の定義を、起動のたびに flywheel が渡す。
- 品質ゲートと CI 待ちは、flywheel が持つスクリプトを呼ぶ。
- 印を付けるステップ（`skip-ci-mark`）も、flywheel が持つスクリプトを呼ぶ。
- レビュー対応（`respond`）は、まだプラグインのスキル（`/pr-review-respond`）を呼ぶ（仮置き。レビュー対応の中身を flywheel へ移した後に差し替える。masanami/flywheel#1962）。
- 実行の開始は、いまはどのフローでもプラグインの場所の解決を通る（フローの定義とは別の、開始の共通の処理）。プラグインが入っていない環境で始められるようにするのは、この区切りの範囲の外。

## Codex が使えないときの扱い

- Codex のレビューのステップ（`codex-review`）は、どの結果でもレビューのステップ（`self-review`）へ進み、結果の名前と報告を遷移で渡す。
  - 完了（`reviewed`）→ `codex: complete` と報告（指摘と、確認できなかった点の JSON の文字列）。
  - 最後まで行えなかった（`incomplete`）→ `codex: incomplete` と、そこまでの報告。
  - 起動できない・認証切れ・利用の上限・途中で落ちた（`step_error`）、時間切れ（`step_timeout`）、型に合わない出力（`invalid_output`）→ その結果の名前と、空の報告。
  - 予算切れ（`budget_exhausted`）だけは、ほかのステップと同じく実行を失敗で終える。
- レビューのステップは、`codex` が `complete` のときだけ Codex の指摘を使う。ほかは Claude のレビュー役に代える（`incomplete` の報告にある指摘は捨てずに合わせる）。
- 遷移で渡せるのは結果の名前までで、失敗の細かい理由（エラーの文面）は渡らない。代えた理由（`fallback_reason`）は「Codex のステップが完了しなかった（結果: step_error）」の形になる。細かい理由は、実行の記録の `codex-review` のステップに残る。
- 直すステップ（`self-review-fix`・`fix`）はレビューのステップへ戻らない。Codex のレビューもレビューのステップも、1 回の実行につき 1 回だけ。
- Codex が使えないことでは、実行を失敗にしない（`outcome` を `incomplete` にしない）。`incomplete`（`self_review_incomplete` で止まる）になるのは、代えた先の Claude のレビュー役の結果も受け取れなかったときだけ。
- どの目で見たか（`reviewed_by`）・Codex の結果（`codex_review`）・代えた理由（`fallback_reason`）は、ステップの出力として実行の記録に残る。代えたことは未検証の事項（`unverified`）にも書き、PR の本文に載る。

## 安全の線

- 宛先へ入れるステップは `land` の 1 つだけ。入れる先頭は、レビュー待ちの `land` の答えに添えられた承認の先頭（`$gate.approved_ref`。core が完了の検証と承認を通した先頭）だけから受ける。ステップの出力（`merge-review` の `reviewed_head` など）から先頭を受けて入れるステップは無い（規則 7 の例外を使わない）。
- `land` は、PR の先頭が承認の先頭と違えば入れずにレビュー待ちへ戻り、宛先の最新を含まなければ入れずに取り込んで push してレビュー待ちへ戻る（`ticket-light` と同じ）。
- どの `llm` のステップにも `gh pr merge` の拒否が渡る（`allow_pr_merge` を書かない）。
- 印を付けるステップ（`skip-ci-mark`）が書き換えるのは、まだ push していない先頭のコミットのメッセージだけ。中身（ツリー）・ほかのコミット・push 済みのコミットは変えない。強制の push はしない（push はいままでどおり `publish`・`land-push` が強制せずに行う）。`impl-codex` でも同じ。

## 絞った形で、定義だけではできなかったこと（本体・実行の仕組みの側）

- **承認なしで宛先へ入れること・PR のレビュー待ちを無くすこと**: `land` は、レビュー待ち（`review`）の答えに添えられた承認の先頭だけを入れる。その答えを返すのは本体（完了の検証と承認を通した後）なので、定義からレビュー待ちを外すと、本体が検証を掛ける所と、入れてよい先頭を渡す口が無くなる。定義は変えず、通常の道がレビュー対応（`respond`）を通らないことだけを確かめてある。本体の側の変更は masanami/flywheel#1975。
- **手元の品質ゲートを回さなかった実行の、完了の検証の読み方**: 本体は、品質ゲートのステップが 1 回も動かなかった実行を「ゲートを回さないフロー」として扱う（検証の入力に記録を足さない）。衝突を解いて品質ゲートを 1 回回した後、衝突なしの取り込みで先頭が動くと、本体は「検査の記録が先頭と合わない」と見て差し戻す（検査のやり直し）。この組み合わせは本体の側の見直しが要る（masanami/flywheel#1975）。
- **実装のステップ（`implement`）の、決まった形で返さなかったときのやり直し**: 定義の `retry` は同じステップを同じ入力で起動し直す。会話を引き継ぐのは `session: continue:<ステップ>` のステップだけなので、会話を新しく始める `implement`・`self-review` に書くと、最初からやり直してしまう。同じ会話でもう一度返させるには、実行の仕組みの側の変更が要る（masanami/flywheel#1917）。
- **設計の逸脱の待ち（`design-deviation`）を止めない形にすること**: 逸脱は、作業の途中で止まった状態で返る（人の指示が無いと続きを決められない）。知らせて進む形にするには、指示文と結果の意味の見直しが要るので、そのまま残した。

## 受入基準

この節は今回の区切り S2 の受入基準。個別の条件と観測点は「検証方法」に書く。「変更の前」は、S2 の変更を入れる直前（masanami/flywheel#2194 が main に入った後）を指す。

- [ ] `impl-codex` で、宛先の宣言の `skip_ci_on_push` が真のとき、コミットのステップが作ったコミットを先頭にして `publish` が push すると（最初の push と、直しのステップの後の push のどちらでも）、そのコミットのメッセージに `[skip ci]` がある
- [ ] `impl-codex` で、宛先の宣言の `skip_ci_on_push` が真のとき、宛先の取り込みで作ったマージのコミットを先頭にして push すると（PR を出す前と、レビュー待ちの後のどちらでも、衝突の有無に関わらず）、そのコミットのメッセージに `[skip ci]` がある
- [ ] `impl-codex` で、宛先の宣言の `skip_ci_on_push` が真のとき、宛先へ入れる squash の題名と本文に `[skip ci]` が無い
- [ ] `impl-codex` で、宛先の宣言の `skip_ci_on_push` が偽のとき、または宣言が無い・読めないとき、push するコミットのメッセージと、宛先へ入れる squash に渡す引数は、変更の前と同じである
- [ ] `impl-codex` で、宛先の宣言が `skip_ci_on_push` は真・`where` は `local` のとき、手元の品質ゲートが記録した先頭と `publish` が push する先頭は同じである
- [ ] `impl-codex` で、宛先の宣言の `skip_ci_on_push` が真でも、レビュー対応（`respond`）のステップが push したコミットに、flywheel は `[skip ci]` を付けない
- [ ] `impl-codex` の組み込みの定義と、それを何も変えずに写した定義が `flywheel flow check` を通る
- [ ] `impl-codex` 以外の組み込みのフローの定義（`internal/flow/assets/files/workflows/` の `impl-codex.yaml` 以外のすべてのファイル）の中身は、変更の前と同じである

## 検証方法

- 試験は、偽の `gh` と偽の `claude`・`codex`、実際の `git`（bare の `origin`）で、印がコミットのメッセージに入ること（`skip-ci-mark` が付けた先頭・取り込みのマージのコミット・`land` が `gh pr merge` へ渡す引数）までを確かめる。本物の GitHub は呼ばない。
- GitHub の挙動（`[skip ci]` を含む push では PR のワークフローが走らないこと、squash の後の宛先への push では走ること）は、この区切りの出荷条件にしない。本物での確かめは、会社へ展開した最初の課題で、オーナーが見る（PR への push で走るワークフローを持つリポジトリで、flywheel が push した後に Actions の実行が増えないことと、main へ入った後の push では実行が走ることを見る）。S2 でも同じ扱いにし、会社で Codex を主の AI にして流した最初の課題で見る。

S2 の条件と観測点（どれも、主の AI が Codex のワークスペースで `impl` を始め、`impl-codex` が動く形で確かめる）:

| 対象 | 条件 | 見るもの |
|---|---|---|
| コミットのステップのコミットの印 | 宣言が `{"where": "local", "skip_ci_on_push": true}` と `{"where": "ci", "skip_ci_on_push": true}`。レビューが指摘なし・指摘あり（`self-review-fix` を通る）・CI が落ちて `fix` を通る。宛先は進んでいない | `origin` の作業ブランチの先頭のメッセージが、コミットのステップが書いた題名と本文のまま、末尾に `[skip ci]` の行を持つ。`fix` の後の 2 回目の push では、1 回目に push した先頭が書き換わらずに親として残る。実行の記録で、どの道も `commit` → `check-where` → `skip-ci-mark` → `sync` と進む |
| 取り込みのマージのコミットの印 | 宣言が真。PR を出す前に宛先が衝突しない形で進む・衝突する形で進む。レビュー待ちの後に、同じ 2 通りで進む | `origin` の作業ブランチの先頭が、取り込む前の先頭と宛先の先頭を親に持つマージのコミットで、本文に `[skip ci]` がある。衝突しないときの題名は `Merge remote-tracking branch 'origin/<base>'` のまま |
| レビュー待ちの後の取り込みで何も変わらないとき | 宣言が真。`land` が遅れを見た後、取り込みが `current` を返す | `origin` の作業ブランチの先頭が変わらず、付いていた印も残る |
| squash の題名と本文 | 宣言が真で、レビュー待ちへ `land` を渡す。PR の題名に `[skip ci]` がある場合も見る | 偽の `gh` が受けた `gh pr merge` の引数に本文が明示され、題名にも本文にも `[skip ci]` が無い |
| 宣言が無い・偽・読めない | 宣言のファイルなし・鍵なし・`false`・真偽値でない値・知らない項目・JSON として壊れている | `origin` の作業ブランチの先頭のメッセージが、コミットのステップが書いたまま。宛先が進んだときは、取り込みのマージのコミットのメッセージが変更の前と同じ。`gh pr merge` の引数が変更の前と同じ |
| 品質ゲートの記録との一致 | 宣言が真で `where` が `local`。宛先が進んでいない・進んだ | 品質ゲートの記録のコミットの SHA と、`origin` の作業ブランチの先頭の SHA |
| レビュー対応の push | 宣言が真で、レビュー待ちへ `respond` を渡し、偽の `codex` がコミットして push し `pushed` を返す。宛先は進んでいない | `origin` の作業ブランチの先頭が、`respond` が push したコミットの SHA のまま（`quality` → `publish` を通っても変わらない） |
| 定義の検査 | 組み込みの `impl-codex`・それを写した定義 | `flywheel flow check` の終了コード |
| 変えない定義 | 変更の前後を比べる | `impl-codex.yaml` のほかの組み込みの定義に差分が無い |
| 文書 | 「直す文書（S2）」の表の文書を読む | 文字列を読むだけの試験は書かず、人が PR で確かめる |

- `impl-codex` に `skip-ci-mark` が無いこと・`skip_ci` を渡さないことを前提にしている既存の試験は、`impl` と同じに持つことを確かめる形へ改める。いま見つかっているのは次の 3 つ。
  - `internal/flow/assets/impl_codex_test.go`: `impl` とステップの集合を比べるときに `skip-ci-mark` を除いている。除かずに比べる。
  - `internal/flow/assets/ticket_light_v2_skip_ci_test.go`: `impl-codex.yaml` に `skip_ci` の語が無いことを求めている。この一覧から外し、`impl` と同じく、渡す段と `commit` の後の並びを確かめる側へ入れる。
  - `internal/flow/assets/ticket_light_v2_test.go`: `impl` の `land` から `skip_ci` を除いたものが `impl-codex` の `land` と同じことを求めている。除かずに同じことを確かめる。
- 宣言を読むスクリプト・印を付けるスクリプト・取り込みと入れる段の action の試験は、S1 のものがそのまま通る。

## これまでの区切りの受入基準（S1・実装済み。masanami/flywheel#2010）

今回の区切り（S2）の受入基準ではない。S1 の受入基準を、文のまま残す（S2 の実装でも成り立ち続けること）。「`ticket-light` ほかのフローの定義は変わらない」は S1 の時点の基準で、S2 では `impl-codex` の定義を変える。

- [x] 宛先の `pr-check.json` が `{"where": "local", "skip_ci_on_push": true}` のとき、`check-where` は `where` を `local`、印を付けるかを真として返す。
- [x] 宛先の `pr-check.json` が `{"where": "ci", "skip_ci_on_push": true}` のとき、`check-where` は `where` を `ci`、印を付けるかを真として返す（`where: local` との組でなくても止めない）。
- [x] 宛先の `pr-check.json` が無い・`skip_ci_on_push` が無い・`skip_ci_on_push` が `false` のとき、`check-where` は印を付けるかを偽として返し、`where` はいまと同じ値を返す。
- [x] 宛先の `pr-check.json` の `skip_ci_on_push` が真偽値でない（例: `"true"`・`1`）、または `where`・`skip_ci_on_push` のほかの項目があるとき、`check-where` は `where` を `local`、印を付けるかを偽として返す。
- [x] 印を付けるかが真で、作業ツリーの先頭が push していない・親が 1 つ・メッセージに `[skip ci]` が無いコミットのとき、`skip-ci-mark` の後の先頭のメッセージは `[skip ci]` を含み、題名と中身のツリーは前と同じである。
- [x] 印を付けるかが偽のとき、`skip-ci-mark` は先頭のコミットを変えない。
- [x] 印を付けるかが真でも、先頭がすでに origin の作業ブランチに在るとき、`skip-ci-mark` は先頭のコミットを変えず、付けなかった理由を出力に残して次のステップへ進む。
- [x] 印を付けるかが真でも、先頭がマージのコミットのとき、`skip-ci-mark` は先頭のコミットを変えずに次のステップへ進む。
- [x] 取り込みの action（`sync`）に `skip_ci` の真を渡して衝突なしで取り込んだとき、できたマージのコミットのメッセージは、題名がいまと同じで、`[skip ci]` を含む。
- [x] 取り込みの action に `skip_ci` の真を渡して衝突し、衝突を解いて `git commit --no-edit` でマージを終えたとき、そのマージのコミットのメッセージは `[skip ci]` を含む。
- [x] 取り込みの action に `skip_ci` を渡さない・偽を渡したとき、マージのコミットのメッセージはいまと同じで、`[skip ci]` を含まない。
- [x] `land` に `skip_ci` の真を渡して入れるとき、`gh pr merge` へ渡す題名と本文のどちらにも `[skip ci]` が無い。
- [x] `land` に `skip_ci` の真を渡して入れるとき、`gh pr merge` へ本文が明示して渡される。
- [x] `land` に `skip_ci` を渡さない・偽を渡したとき、`gh pr merge` へ渡す引数はいまと同じである。
- [x] 宣言が真で通常の道を通った実行で、`publish` が push する先頭のコミットのメッセージは `[skip ci]` を含む。
- [x] 宣言が真で `where` が `local` の実行で、手元の品質ゲートが記録した先頭と `publish` が push する先頭は同じである。
- [x] 宣言が真で、直しのステップ（`self-review-fix`・`fix`）の後に `commit` を通った実行でも、`publish` が push する先頭のコミットのメッセージは `[skip ci]` を含む。
- [x] 宣言が真で `land-sync` が衝突なしで取り込み、中身が変わった（`synced`）とき、`publish` が push する先頭のコミットのメッセージは `[skip ci]` を含む。
- [x] 宣言が真で `land-sync` が取り込んで何も変わらなかった（`current`）とき、`land-push` が push する先頭のコミットのメッセージは `[skip ci]` を含む。
- [x] `ticket-light-v2` の定義が定義の検査を通る。
- [x] `ticket-light` ほかのフローの定義は変わらない。
- [x] `prompts/ticket-commit.md`・`prompts/sync-resolve.md` は変わらない。
- [x] 宣言が真で、PR の先頭にチェックが 1 つも付かないとき、`land` はチェックが無いことを理由に `blocked` を返さない。

## これまでの区切りの受入基準（実装済み。masanami/flywheel#1932・#1974）

今回の区切り（S2）の受入基準でも、S1（masanami/flywheel#2010）の受入基準でもない。元の文書の受入基準を、文のまま残す（S1・S2 の実装でも成り立ち続けること）。

- [x] 新しい定義がシステムのフローとして読め、定義の検査を通る。`ticket-light` の定義・プロンプト・出力の型は変わらない。
- [x] レビューのステップは、Codex が使えるときは Codex のレビューの指摘を返し、使えないときは Claude のレビュー役の指摘を返す。どちらで見たかが、実行の記録に残る。
- [x] Codex が使えないことを理由に、実行が失敗で終わらない。
- [x] Codex のレビューは 1 回の実行につき 1 回だけ起動され、直しの後には起動されない。
- [x] 通常の道（宣言が `ci`）は、AI の呼び出しが 4 回、重い機械の検査が 1 回で、手元の品質ゲートとレビュー対応を通らない。
- [x] 手元の品質ゲートは、宣言が `ci` のとき、取り込みで衝突を解いた後に回る。宣言が無いときは、PR の前に 1 回回る。
- [x] CI が落ちたら 1 回は機械が回し直し、それでも落ちたら失敗ログを直すステップへ渡す。直した後はレビューへ戻らない。
- [x] レビュー対応（`respond`）を除き、定義とそれが指す指示文に、プラグインのスクリプト・スキル・エージェントの名前への参照が無い。
- [x] レビュー待ちで land を受けた後、`merge-review` を通らずに、入れるステップへ進む。
- [x] 承認した先頭と PR の先頭が違えば、入れない。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | （実装済み）`ticket-light-v2` が `pr-check.json` の `skip_ci_on_push` を読み、`skip-ci-mark` と取り込みのマージのコミットで `[skip ci]` を付け、`land` の squash には付けない。宣言の説明（この文書・`docs/features/flow-customization.md`・`internal/flow/README.md`）に、組み合わせと「必須のチェックがあるリポジトリでは宣言しない」を書く | 14 前後（`scripts/pr-check-where.sh`・`schemas/pr-check-where.json`・新しい `scripts/skip-ci-mark.sh` と出力の型・`ticket-light-v2.yaml`・`engine/pullrequest_actions.go`・`workflow/builtin.go`・それぞれの試験・文書 3 つ） | 「これまでの区切りの受入基準（S1）」をすべて満たし、`make gate-pr` が通る |
| S2 | 標準の実装の Codex 版（`impl-codex`）が同じ宣言を読み、`impl` と同じ所に印を付け、`land` の squash には付けない。「`impl-codex` には効かない」と書いてある文書を直す | 10 前後（`impl-codex.yaml`・`SHA256SUMS`・既存の試験 3 つ・`impl-codex` の通しの試験 1 つ・文書 4 つ） | masanami/flywheel#2194 が main に入った後に始める。「受入基準」の節をすべて満たし、「直す文書（S2）」の文書を直し、`make gate-pr` が通る |

実装対象: S2

S2 は 1 つの変更として出す。印を付けることと、`land` に `skip_ci` を渡すことを分けて出さない（理由は「宛先へ入れる squash のコミットには付けない」）。

決定: 宣言を読むフローの範囲は、S1 では選択肢 A（`ticket-light-v2`。フローの名前の整理〔masanami/flywheel#1867〕の後の名前を含む）だけにした（オーナーの回答 2026-12-14）。重いフロー・標準のフロー（`ticket-v2` など）は S2 として後回しにし、S1 では触らなかった。この決定の時点で `pr-check.json` を読むのは `ticket-light-v2` だけだった（`docs/features/flow-customization.md` の S5 の節）。会社では簡易フローで回すので、この時点ではこれで足りた。触る所が少なく、ほかのフローの決まり（品質ゲートを必ず回す等）を変えない。

その後、重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`）は、`docs/features/ticket-v2.md` の S6 で読むようになった。会社では Codex を主に使う予定になったので、残っていた `impl-codex` を、この文書の S2 として読むようにする（課題 tom-C-223 の要求の文書）。最小の実装（`impl-minimal`）は読まないままにする。

- 選択肢 A（S1 で採った）: `ticket-light-v2`（#1867 の後の名前を含む）だけ。
- 選択肢 B（S1 では後回しにした）: 標準のフロー（`ticket-v2`）など、ほかの実装のフローも読む。重い実装の両方の版は `docs/features/ticket-v2.md` の S6 で実装済み。`impl-codex` は今回の S2 で行う。`impl-codex` には `check-where` が既に在るので、宣言を読む段を新しく足す必要は無い。

## やらないこと

S2 の範囲外:

- 宛先（main など）へ入れるときのコミットで CI を止めること。Claude 版の標準の実装も止めておらず、宛先の CI まで止めるとマージの後の検査が無くなるため。
- 最小の実装（`impl-minimal`）で `skip_ci_on_push` を読むこと。オーナーの決定で対象を `impl-codex` に絞ったため。
- 利用者がすでに複製したフローの書き換え。複製は利用者のもので、flywheel を上げても自動では変えない決まりのため。
- `impl-codex` のレビュー対応（`respond`）が push するコミットに印を付けること。Claude 版の標準の実装も付けておらず、要求は Claude 版と同じ動きにすることのため。指示文 `prompts/codex-ticket-respond.md` は重い実装の Codex 版（`impl-heavy-codex`）と共用なので、変えるとそちらの動きも変わる。
- 宣言の形・既定・読めないときの倒し方を変えること。`impl` と同じ宣言をそのまま効かせる区切りのため。
- masanami/flywheel#2194 の変更の中身。別の課題が受け持つため。

S1 の範囲外（S1 の時点の記述。文のまま残す。`impl-codex` については、その後に変わった。「宣言を読むフロー」の表を参照）:

- `ticket-light` とその派生（Codex 主体の版を含む）の変更。
- Codex 主体の版・混合の版の `ticket-light-v2`。
- レビュー対応（`respond`）をプラグインに頼らない形にすること（masanami/flywheel#1962）。
- レビュー対応（`respond`）が push するコミットに印を付けること。プラグインのスキルが自分でコミットと push をするので、flywheel の側から付けられない。レビュー対応の中身を flywheel へ移すとき（masanami/flywheel#1962）に決める。
- 宛先へ入れる squash のコミットに印を付けること。宛先への push の CI は会社の運用に任せる（宛先の CI まで止めると、マージの後の検査が無くなる）。
- 宛先の保護の「必須のチェック」を読んで、宣言を拒む・知らせること。`check-where` は git だけを使う決まりで、保護の設定を読むには `gh` と権限が要る。文書に「宣言しない」と書くことで代える。
- flywheel が手動で起動する CI（`linux-ci`。複製したフローの `land-ci`・`sync-ci`）を、この宣言で止めること。止めるのは、いまある `linux-ci.json` の `enabled: false` の役目で、1 つの宣言に 2 つの意味を持たせない。
- `[skip ci]` 以外の印（`[ci skip]`・`[no ci]`・`skip-checks: true` など）を選べるようにすること。オーナーの決定は `[skip ci]` で、選べる必要が文面に無い。
- 人が作業ブランチへ push したコミットに印を付けること。flywheel が作ったコミットではない。

## クリティカル設計決定

### 標準の実装の Codex 版への当て方（外部連携: GitHub Actions）

- **採用案**: `impl-codex` の定義だけを直し、`impl` と同じステップ（`skip-ci-mark`）を同じ所に置き、取り込みの段と `land` に同じ値（`check-where` の `skip_ci`）を渡す。宣言・スクリプト・エンジン・指示文は変えず、`impl` と共用する。
- **理由**: 要求は Claude 版と同じ動きにすること。印を付ける仕組みはエンジンとスクリプトの側に在り、重い実装の Codex 版（`impl-heavy-codex`）が同じ形で既に使っている。仕組みを共用すれば、2 つの版の動きが後で離れにくい。
- **代替案**: (a) Codex のコミットの指示文に印を付けさせる。付け忘れを機械で防げず、共用の指示文を変えることになるので採らない。(b) Codex 版だけの別の宣言の項目を作る。主の AI を替えるたびに宣言を書き換えることになり、要求にも無いので採らない。
- **影響範囲**: `impl-codex.yaml` と資材の照合の値（`SHA256SUMS`）・試験・文書。宣言を既に真にしているリポジトリでは、版を上げた後に始めた `impl-codex` の実行から印が付く。始めてある実行と、利用者が複製したフローは変わらない。

### Codex 版のレビュー対応の push に付けない（外部連携: GitHub Actions）

- **採用案**: `impl-codex` のレビュー対応（`respond`）が push するコミットには、宣言が真でも印を付けない。
- **理由**: 要求は Claude 版と同じ動きにすることで、Claude 版（と、重い実装の両方の版）は付けていない。push 済みのコミットは書き換えない決まりなので、後から機械で付けることもできない。
- **代替案**: 指示文 `prompts/codex-ticket-respond.md` に、宣言が真なら印を付けてコミットするよう書く。レビュー対応の push でも利用枠を使わなくなるが、標準の実装の 2 つの版で動きが違ってしまい、指示文を共用している `impl-heavy-codex` の動きも変わるので、S2 では採らない。
- **影響範囲**: 差し戻しのあった課題では、レビュー対応の push のたびに、プロダクトのリポジトリの CI が走りうる。この限界を、この文書の「印を付けない push」に書く。

### 宣言の形と、読めないときの倒し方（外部の設定の読み取り）

- **採用案**: `.claude-harness/pr-check.json` の項目を `where` と `skip_ci_on_push`（真偽値）の 2 つにする。PR の宛先（`origin/<base>`）から読む。形でないとき（知らない項目・真偽値でない値）は、`where` を `local`、`skip_ci_on_push` を偽として読む。項目の名前は、要求の文書の例 `skip_ci_on_push` をそのまま使う。
- **理由**: 宣言を宛先から読むのは、実装した子が同じ PR の中で宣言を書き換えて CI を止められないようにするため（品質ゲートの宣言と同じ）。読めないときに偽へ倒すのは、CI を止める・検査を省く側へ倒さないため。
- **代替案**: 別のファイル（`.claude-harness/ci.json` に足す）にする。`ci.json` はプラグインの ticket の流れも読む宣言で、知らない項目への振る舞いが flywheel の外で決まるので採らない。
- **影響範囲**: `scripts/pr-check-where.sh`・`schemas/pr-check-where.json`・`ticket-light-v2.yaml`。この版より前の flywheel は、新しい項目を含む宣言を形でないものとして `local` に読む。

### 印を付ける所と、品質ゲートの記録との一致（git の履歴の書き換え）

- **採用案**: 印は、コミットを作った直後（`commit` の後の `skip-ci-mark`・取り込みの action がマージのコミットを作るとき）に付け、品質ゲートより前に置く。`skip-ci-mark` が書き換えるのは、push していない・マージでない先頭のメッセージだけ。push しうる先頭になるコミットのすべてに付ける（先頭だけを狙わない）。
- **理由**: GitHub は push の先頭のコミットを見るが、どのコミットが push の先頭になるかは道（取り込みの有無・衝突・直し）で変わるので、先頭になりうるものすべてに付けるほうが漏れない。push の直前に付けると先頭の SHA が変わり、品質ゲートが記録した先頭と合わなくなって、完了の検証が差し戻す。コミットの指示文（`ticket-commit.md`）で Claude に付けさせる形は、共用の指示文を変えることになり、付け忘れを機械で防げない。
- **代替案**: (a) push の直前に、印だけの空のコミットを足す。先頭の SHA が品質ゲートの記録と合わなくなるので採らない。(b) コミットの指示文に印を付けさせる。上の理由で採らない。
- **影響範囲**: `ticket-light-v2.yaml`（`skip-ci-mark` を足し、`sync` 系の action と `land` に `skip_ci` を渡す）・新しい `scripts/skip-ci-mark.sh`・`internal/flow/engine/pullrequest_actions.go`（取り込みのマージのメッセージ）・`internal/flow/workflow/builtin.go`（action の `with` の名前と型）。

### 宛先へ入れる squash には付けない（宛先の CI）

- **採用案**: `land` は、宣言が真のとき squash の本文を明示して渡し、題名と本文に `[skip ci]` を含めない。宛先への push の CI は会社の運用に任せる。
- **理由**: 要求の文書の「いまの考え」に合わせる。宛先の CI まで止めると、マージの後の検査が無くなる。GitHub の squash の既定の本文は PR のコミットのメッセージを並べうるので、何もしないと印が写って宛先の CI も止まりうる。
- **代替案**: squash にも付ける（宛先の CI も走らない）。利用枠はさらに減るが、マージの後に誰も検査しないリポジトリができるので採らない。
- **影響範囲**: `internal/flow/engine/pullrequest_actions.go` の `land`・`internal/flow/workflow/builtin.go`。`land` はほかのフローと共用だが、`skip_ci` を渡さないフローの引数は変わらない。

### 必須のチェックがあるリポジトリ（外部連携: GitHub の保護の設定）

- **採用案**: flywheel は保護の設定を読まず、文書に「必須のチェックがあるリポジトリでは宣言しない」と書く。宣言してしまったときは、`land` が `blocked` でレビュー待ちへ戻る（入れない側に倒れる）。
- **理由**: 要求の文書の決定どおり。`check-where` は git だけを使う決まりで、保護の設定を読むには `gh` と管理の権限が要る。宣言を誤っても、入れない側に倒れるので、検査を省いて入れることにはならない。
- **代替案**: `check-where` で `gh api` から保護の設定を読み、必須のチェックがあれば宣言を偽に読む。権限の無い利用者では読めず、読めないときの倒し方がもう 1 つ増えるので採らない。
- **影響範囲**: 文書だけ（この文書・`docs/features/flow-customization.md`）。

### 機密データ・DB スキーマ

該当なし。ストア（SQLite）のスキーマ・秘密情報の扱いは変えない。印は公開のコミットのメッセージに入る固定の文字列で、機密を含まない。S2 でも同じ。
