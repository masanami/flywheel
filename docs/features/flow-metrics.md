# フローごとの実績評価（タスクのフローの実績を版ごとに並べる）

> 取り込み元: masanami/flywheel#1254。範囲・指標・見せ方は、Issue の「オーナーの決定（2026-12-10・対話での壁打ち）」を正とし、それより前の決定と食い違う所は 12-10 を優先する。12-10 と食い違わない 11-30 の決定（最初の出荷はフローの版の識別・版とステップごとの実績・リポジトリと期間の絞り込み）は残す。

## 概要

タスク単位で回る内側のフロー（`ticket`・`ticket-light` と、その Codex の版・ワークスペースの定義）について、普段の開発で走らせた実績を、**フローの版ごと**に数えて並べる。数えるのは、費用・時間（ステップごとの内訳と、人の待ち）・人が止められた回数・品質（完了の差し戻し・手戻り・残った指摘・委譲のやり直し・後からの直し）。数値を並べるだけにし、総合の点数は作らない。

数えるのはストア（と、後からの直しだけは Git）から、LLM を使わずに行う。最初の出荷（S1）はコマンドで版ごと・ステップごとの表を出すところまでで、画面（「フロー」の画面の「比較」と「実績」のタブ）・後からの直し・物差しの設定は後のスライスで足す。

## 背景と目的

- 区切り 2 で、モデル・effort・Codex のレビューを使うかをフローの定義に固定し、変えたいときはフローを使い分ける形にした（方針の正本は flywheel#981 の本文の 13。`docs/features/flow-port.md` の「理由: 差し替えの口があると、…フローの単位で時間・費用・結果を比べられない」）。フローの単位で評価するための形だが、評価する仕組みが無いため、最初に置いた値（簡略なフローの effort・標準のフローのモデルなど）が測られないまま残っている。
- オーナーの発言（2026-11-29）: 「評価をきちんとする仕組みが無かったので、オーバーエンジニアリングぎみの愚鈍なフローができてしまったと思っている。フロー自体を評価する機能が要る」。
- 目的は、フローの定義を変えたとき（値の見直し・ステップの足し引き・フローの追加）に、変える前と後の版を、同じ物差しの実績で比べられるようにすること。改善の案を作る・採るのは人で、この機能は材料を出すだけにする。

## 用語

| 語 | 意味 |
|---|---|
| タスクのフロー | 課題の計画のタスクを、委譲の口（`form: flow`）で `flywheel flow start` して回すフロー。ストアでは、`task_id` を持つ委譲の実行（`contract_run`）の行で、`flow` の列に名前が入る |
| 実行 | 委譲の実行 1 回（`contract_run` の 1 行）。ステップ 1 回ぶんの記録は `contract_run_step` |
| フローの版 | 実行が動いたフローの定義の中身のハッシュ（下の「フローの版の識別」）。名前が同じでも中身が違えば別の版 |
| 定義のルート | フローの定義の YAML が置かれたディレクトリ。組み込みは埋め込んだ資材の `workflows/`（`internal/flow/assets/files/workflows/`）、ワークスペースは `.flywheel/flows/`。YAML は `<名前>.yaml`、指示文は `prompts/`、出力の型は `schemas/`、つなぎのスクリプトは `scripts/` の下にある |
| 対象のタスク | 期間の中に、最後の実行が終わった（`ended_at` を持つ）タスク（下の「集計の単位と対象」） |
| 人の待ち | タスクに結んだ保留（`hold.task_id`）が立ってから、答えられる（閉じる）までの時間 |
| 集計の時刻 | 集計が「いま」として使う時刻。答えも閉じもされていない保留の待ちの終わりに使う |

## 範囲（12-10 の決定）

- 評価するのは、タスク単位で回る所（内側のフロー）だけ。要件定義まわり（下書きづくり `spec-draft` など）は実績で測らない。判断点（計画・完了の検証・学び）の実行の費用と時間も、フローの実績に入れない。
- 学びの所（J6・J8）は範囲の外。改善の提案を学びのサイクルで自動に回すことも、この仕様の範囲に入れない。
- 指標は「費用」「時間（ステップごとの内訳。人の待ちは別に出す）」「人が止められた回数」「品質（完了の差し戻し／手戻りの回数／残った指摘／委譲のやり直し／後からの直し）」。
- 入れないもの: main の CI の落ち（Linux だけで動かない等の特殊な場合が多い）・レビューの指摘の総数・総合スコア。
- 後回し: 不具合の課題との紐づけ。
- 物差しの設定は、利用者の既定と、エージェントごとに持つ（S4）。変えられるのは後からの直しの期間（日数）だけ。
- 見せ方は、「フロー」の画面（flywheel#1827）の「比較」のタブにフロー間の表、詳細の「実績」の小さなタブにそのフローだけの数値（S2）。

## 機能要件

### 1. フローの版の識別 [S1]

- いまの記録: 実行の行は、定義の出どころ（`contract_run.definition_source`＝`builtin`・`workspace`）と定義のハッシュ（`definition_sha256`）を持つ（ストアの版 46）。ただし組み込みの定義のハッシュは YAML だけの sha256 で（`internal/flow/README.md` の「定義のハッシュ」）、組み込みの指示文（`prompts/`）・出力の型（`schemas/`）・つなぎのスクリプト（`scripts/`）を直しても変わらない。ワークスペースの定義のハッシュ（`internal/flow/definition.go` の `definitionHash`）も、組み込みから落ちて使う指示文を含まない。これでは「指示文だけを直した版」を前の版と区別できない。
- フローの版のハッシュ（`content_sha256`）を、**その実行が使う定義の中身の全部**から作る。対象のファイルは、定義の YAML と、定義が指す指示文・出力の型・スクリプトの各ファイル（実際に読んだもの。組み込みから落ちたものを含む）。出どころ（組み込み・ワークスペース）に依らず同じ作り方にする。flywheel のバイナリの版（コミット）はハッシュに入れない（フローの中身が同じなら、ほかの所を直したバイナリでも同じ版として数える）。
- ハッシュのバイト列の組み立て方:
  - 各ファイルのパスは、**定義のルートからのスラッシュ（`/`）区切りの相対パス**で書く（例: `ticket.yaml`・`prompts/review.md`・`schemas/head-check.json`・`scripts/head-check.sh`）。組み込みとワークスペースで同じ表記にし、ワークスペースの定義が組み込みから落ちて使ったファイルも、同じ相対パスで書く（組み込みの資材の置き場のパスを書かない）。
  - 各ファイルを「パス、NUL（0x00）、中身のバイト長（10 進の ASCII）、NUL、中身」のバイト列にし、パスの昇順（バイトの順）に、区切りを挟まずに連結する。
  - 連結したバイト列の sha256 を、16 進の小文字（64 文字）で書く。
  - 既存の `definitionHash`（ワークスペースの定義のハッシュ。`workflow`・`prompt` の印を前に付ける）とは別の作りで、既存の値は変えない。
- flow の側は、契約（版 1 のまま）の任意の欄 `definition` に `content_sha256`（上のハッシュ）を足し、実行を読めた `start`・`status`・`resume`・`cancel` の出力に載せる。core は実行の行の新しい列（`definition_content_sha256`）へ写す。既存の `definition_sha256` は変えない（実行の開き直しの照合などに使っている）。
- 版の表示: フローの名前・出どころ・ハッシュの先頭 12 文字と、その版の実行を最初に見た日付。
- ハッシュを持たない古い実行（この変更の前に始めた実行）は、`definition_sha256` があればそれを版のハッシュの代わりに使い、表示に「YAML だけのハッシュ」の旨を付けて別の版として並べる。どちらも無ければ、フローの名前ごとに「版不明」の 1 つの組にまとめる。版をまとめる単位（キー）は `(flow, hash_kind, ハッシュの値)`。`unknown` は `(flow, unknown)` で、フローの名前ごとに 1 つになる。
- 版のハッシュの出し方（`--json`）: `hash_kind` が `yaml_only` の版は、`content_sha256` の欄に `definition_sha256` の値を入れる。`unknown` の版の `content_sha256` は `null`。欄の値が版のハッシュか YAML だけのハッシュかは、`hash_kind` で見分ける。
- 「YAML だけのハッシュ」の旨の出し方（テキストの比較の表）: `yaml_only` の版は `hash` の欄の後ろに `*` を付ける。表の下に、`*` が「YAML だけのハッシュ」の版であることを書いた注記を 1 行出す。注記は、表に `yaml_only` の版があるときだけ出す。
- 出どころは版のキーに入れない。同じ中身の定義を、組み込みとワークスペースの定義（`.flywheel/flows/`）の両方から走らせた実行は、1 つの版にまとめる。「その版に属する実行」は、その版の対象のタスク（期間・リポジトリ・フローの絞り込みを通ったもの）の全部の実行を指す（`steps.runs` の母集団と同じ）。版の出どころ（`source`）は、その版に属する実行の `contract_run.definition_source` の値を、重ねずに昇順に並べた一覧にする（例: `["builtin","workspace"]`）。`definition_source` が NULL の実行（この欄より前の古い実行）は一覧に入れない。一覧が空なら、`--json` は `[]`、テキストは `-` を出す。テキストの表では、一覧をカンマでつないで 1 つの欄に出す（例: `builtin,workspace`）。
- 版の並び順は、フローの名前の昇順、同じ名前の中では最初に見た時刻（その版に属する実行の `started_at` の最小）の昇順。同じ時刻なら `hash_kind`・ハッシュの値の昇順にする（同じ条件で 2 回実行して同じ出力にするため）。

### 2. 集計の単位と対象 [S1]

- 集計する実行は、`contract_run.kind = 'task'`・`task_id` が NULL でない・`flow` が NULL でない行だけ。それ以外の実行はどの指標にも入れない。
- タスクの実行の並びは `started_at` の昇順、同じなら `contract_run.id` の昇順。最初の実行はその先頭、最後の実行はその末尾。
- 集計の単位はタスク。1 つのタスクの実行が複数（委譲のやり直し）あるときは、全部の実行をそのタスクに数え、タスクは**最後の実行の版**に属する。最後の実行と版が違う実行を含むタスクは、版の組の中の「版の混ざったタスクの件数」に数える（数値はタスクの全部の実行を足したもの）。
- 対象は、期間の中に最後の実行が終わったタスク。まだ終わっていない実行を持つタスクは数えない。課題の取り下げ・タスクの取り下げで終わったタスクも、最後の実行が終わっていれば数える（結果の内訳に出る）。
- 期間は `--since`・`--until`（`YYYY-MM-DD`。ローカルの時刻の日付で、両端の日を含む）。既存の `flywheel metrics` と同じ受け方にする。どちらも無ければ全期間。
- リポジトリの絞り込みは、タスクの `repo` の値の完全一致（`--repo <owner/name>`。複数回指定でき、どれかに一致するもの）。
- フローの名前の絞り込み（`--flow <名前>`。複数回指定可）。
- 集計の時刻: 集計（`(*Store).FlowMetrics`）は、集計の時刻を引数で受ける（既存の `(*Store).ChallengeTree(ctx, agent, now time.Time)` と同じ受け方）。CLI は現在時刻を渡し、テストは固定の時刻を渡す。CLI の引数は増やさない（集計の時刻を指定する引数は作らない）。

### 3. 指標の数え方 [S1。後からの直しは S3]

各指標は、版ごとに「対象のタスクの件数」と並べて出す。件数の指標（人が止められた回数・完了の差し戻し・手戻りの回数・残った指摘・委譲のやり直し）は合計（`total`）と平均（`mean`）だけを出し、中央値は出さない。時間と費用の指標（費用・時間（全体）・人の待ち）は合計・平均・中央値（`median`）を出す。総合の点数は作らない。

指標の識別子（`--json` の `definitions` と、版ごとの `metrics` のキー。S2 の API も同じ名前を使う）:

| 識別子 | 指標 | 数え方（1 タスクの値） | 出どころ |
|---|---|---|---|
| `cost` | 費用 | タスクの全部の実行の `contract_run.cost_usd` の合計。上限額で計上した（`cost_unknown` の）ステップを含む実行の件数を添える。Codex のレビューの費用はステップの費用に入っていない（`flow-port.md`）ので、入らない旨を定義の文に書く | `contract_run`・`contract_run_step` |
| `duration_total` | 時間（全体） | 最初の実行の `started_at` から、最後の実行の `ended_at` まで | `contract_run` |
| `duration_by_step` | 時間（ステップの内訳） | ステップの名前ごとに、終わったステップの行（`ended_at` を持つ）の `ended_at − started_at` の合計。種類が関門（`kind = gate`）のステップは「待ち」、ほかは「作業」として、2 つの小計を添える | `contract_run_step` |
| `human_wait` | 人の待ち | タスクに結んだ人の保留（`hold.kind = human` で `hold.task_id` がそのタスク）それぞれの、`raised_at` から `answered_at`（無ければ `closed_at`、どちらも無ければ集計の時刻。その件は「答えを待っている」として件数を添える）までの合計。ステップの内訳とは別に出し、内訳からは引かない（重なりうるため） | `hold` |
| `human_stops` | 人が止められた回数 | 上の人の保留の件数 | `hold` |
| `completion_rejections` | 完了の差し戻し | そのタスクについて、完了の検証（J5）のタスクの単位の判定が「満たしていない」（`not_met`）だった回数。core が判定を置き換えた回（コンフリクトによる置き換え・品質の検査の回し直しによる置き換え）は数えない（下の「置き換えた回の扱い」）。タスクの検証の作業ログの行（`internal/core/judgment_j5_task.go` の `applyJ5Task` が書く、`after.verdict` を持つ行）を数える。オーナーが課題の完了確認で差し戻した回数（`approval` の `kind = completion`・`decision = rejected`）は足さない（既存の `flywheel metrics` の差し戻し率で見る） | 作業ログ（`activity`） |
| `rework_count` | 手戻りの回数 | タスクの各実行の中で、同じ名前のステップが 2 回目以降に始まった回数の合計（関門のステップは数えない）。フローの定義の形（どのステップが直しか）に依らず数えられるよう、名前の繰り返しで数える | `contract_run_step` |
| `residual_findings` | 残った指摘 | タスクの最後の実行で、指摘の数（`findings_count`）を持つ終わったステップのうち、いちばん後（`seq` が最大）の行の `findings_count`。そういう行が無ければ「数えられない」とし、0 にしない。数えられないタスクは、合計にも平均の分母にも入れず（0 として足さない）、その件数を添える | `contract_run_step` |
| `redelegations` | 委譲のやり直し | タスクの実行の件数 − 1 | `contract_run` |
| `outcomes` | 結果 | 最後の実行の終わり方（`state`。成功・失敗・取り消し）ごとのタスクの件数の内訳 | `contract_run` |
| （S3 で足す） | 後からの直し | 下の「5. 後からの直し」。識別子は S3 を実装対象にするときに決める | Git |

置き換えた回の扱い（`completion_rejections`）:

- core が判定を `not_met` に置き換えた回（PR がコンフリクトしているための置き換え・品質の検査を回し直すための置き換え）は、達成条件の未達ではないので数えない。
- 置き換えた印をタスクの検証の作業ログの行の `after` に足し、集計で除く。コンフリクトと品質の検査の回し直しのどちらの置き換えも、作業ログの行だけで見分けられるようにする（行にすでに見分けられる値があれば、それを使う）。`after` の既存の値は置き換えない。
- 印を足す前に書かれた過去の行は、置き換えた回であっても印が無ければ数えてしまう。これは受け入れる（過去の作業ログの行は書き換えない）。
- 受入基準の「`completion_rejections` は、そのタスクの検証の作業ログの行のうち `after.verdict` が `not_met` の行の件数になる」の行は、置き換えた回の行（置き換えた印で見分けられる行）を除いて読む。置き換えた回も `after.verdict` は `not_met` なので、文面どおりに全部を数えない。この行と上の扱いが食い違う所は、上の扱いを優先し、集計の試験もそれに合わせる。

添える値の名前: 費用の `cost_unknown` を含む実行の件数は `unknown_cost_runs`、人の待ちの答えを待っている保留の件数は `open_holds`、残った指摘の数えられないタスクの件数は `uncounted`。

各指標の値の形（版ごとの `metrics` の値。平らな形で、各指標は 1 つのオブジェクトにし、添える値も合計・平均・中央値と同じ階層に置く。既存の `metrics --json` の `cost_per_challenge` の `mean`・`median`・`unknown_cost_runs` と同じ持ち方）:

| 識別子 | 値の形 |
|---|---|
| `cost` | `{total, mean, median, unknown_cost_runs}` |
| `duration_total` | `{total, mean, median}` |
| `human_wait` | `{total, mean, median, open_holds}` |
| `human_stops`・`completion_rejections`・`rework_count`・`redelegations` | `{total, mean}` |
| `residual_findings` | `{total, mean, uncounted}` |
| `duration_by_step` | `{by_step: {ステップの名前: 合計の秒}, work: 合計の秒, wait: 合計の秒}` |
| `outcomes` | `{最後の実行の state の値: タスクの件数}`。キーは実行の終わりの状態 `succeeded`・`failed`・`cancelled` の 3 つで、該当が無い状態も 0 で載せる |

- 中央値は、件数が奇数なら中央の値、偶数なら中央の 2 値の平均にする（既存の `flywheel metrics` の `cost_per_challenge.median` と同じ。`internal/core/metrics.go`）。
- `mean`・`median` は、分母が 0 のとき（`residual_findings` で対象のタスクが全部「数えられない」とき）は `null` にする（既存の `metrics --json` の `mean`・`median` と同じ扱い）。そのときの `total` は 0。
- `duration_by_step.work`・`wait` の平均は `--json` に持たず、テキストの表で `合計 ÷ task_count` として出す。

版ごとの `steps` は配列で、要素はステップの名前ごとに 1 つ、名前の昇順に並べる。要素のキー:

| キー | 中身 |
|---|---|
| `name` | ステップの名前 |
| `runs` | そのステップが実行された回数（その版の対象のタスクの全部の実行の、その名前のステップの行の件数） |
| `outcomes` | ステップの結果（`contract_run_step.outcome`）の値ごとの件数（`{outcome の値: 件数}`） |
| `duration_total` | 終わったステップの行の `ended_at − started_at` の合計（秒） |
| `duration_median` | 終わったステップの行の `ended_at − started_at` の中央値（秒。終わった行が無ければ `null`） |
| `cost_total` | ステップの行の費用の合計（USD） |
| `models_used` | ステップの行の `models_used` の和集合（昇順に並べた配列） |
| `effort` | ステップの行の `effort` の値の一覧（重ねずに昇順に並べた配列。NULL の行は入れない） |

費用の列（`contract_run.cost_usd`・`contract_run_step.cost_usd`）は USD の 100 万分の 1 を単位にした整数なので、出力では USD に直す。

数え方の単位と母集団: 時間は秒、費用は USD、版の最初に見た日付（`first_seen_at`）はローカルの時刻の `YYYY-MM-DD`。ステップの時間の中央値は、終わったステップの行ごとの `ended_at − started_at` の中央値。`human_wait` の平均・中央値と `human_stops` の平均は、対象のタスク全件を分母とし、人の保留を持たないタスクは 0 として数える。

ステップごとの表（版の中の内訳）では、ステップの名前ごとに、実行された回数・結果（`outcome`）の内訳・時間の合計と中央値・費用の合計・使ったモデル（`models_used` の和集合）・effort（`effort`）を出す。品質の検査（`quality`）・CI（`ci`・`linux-ci`）・失敗は、このステップの結果の内訳で読む（11-30 の「品質検査・失敗の実績」はこの表で満たす）。

各指標の「数え方の文」（分子・分母・期間の取り方。既存の `metrics --json` の `definitions` と同じ考え方）を出力に載せる。

### 4. 出し方 [S1 はコマンド、S2 は API と画面]

- S1: `flywheel metrics flows [--since <日付>] [--until <日付>] [--repo <owner/name>]... [--flow <名前>]... [--json]`。
  - テキストは、版ごとに 1 行の比較の表と、その下に版ごとのステップの表。
  - ステップの表の列の見出しは `--json` の `steps` の要素のキーと同じ識別子にし、左から `name`・`runs`・`outcomes`・`duration_total`・`duration_median`・`cost_total`・`models_used`・`effort` の順に並べる。行はステップの名前の昇順。
  - 比較の表の列の見出しは `--json` と同じ識別子にし、次の順に並べる。
    1. `flow`（フローの名前）・`source`（出どころの一覧をカンマでつないだもの）・`hash`（ハッシュの先頭 12 文字。`yaml_only` の版は後ろに `*` を付ける。`unknown` の版は `-`）・`first_seen`（最初に見た日付）・`tasks`（対象のタスクの件数）
    2. 平均の列: `cost`・`duration_total`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`（各指標の `mean`。`null` は `-`）
    3. ステップの内訳の小計の平均の 2 列: `duration_by_step.work`・`duration_by_step.wait`（小計の合計 ÷ `tasks`）
    4. 結果の件数の列: `outcomes.succeeded`・`outcomes.failed`・`outcomes.cancelled`（最後の実行の終わり方ごとのタスクの件数）
  - `yaml_only` の版があるときだけ、比較の表の下に、`*` が「YAML だけのハッシュ」の版であることを書いた注記を 1 行出す。
  - テキストの数値の桁は、既存の `flywheel metrics` に合わせる。USD（`cost`・`cost_total`）は小数 4 桁、件数の平均（`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`）は小数 3 桁、時間（`duration_total`・`human_wait`・`duration_by_step.work`・`duration_by_step.wait`・ステップの表の `duration_total`・`duration_median`）は四捨五入した整数の秒、`null` は `-` にする。
  - `--json` は最上位に `definitions`（指標の識別子 → `{numerator, denominator, period}`）・`period`（`since`・`until`）・`filters`（`repos`・`flows`）・`versions`（版の配列。各要素に `flow`・`source`〔出どころの一覧の配列〕・`content_sha256`・`hash_kind`〔`content`・`yaml_only`・`unknown`〕・`first_seen_at`・`task_count`・`mixed_version_task_count`・`metrics`・`steps`）を持つ。`metrics` の値の形と `steps` の要素のキーは「3. 指標の数え方」の表のとおり。`content_sha256` は、`hash_kind` が `yaml_only` の版では `definition_sha256` の値、`unknown` の版では `null`。形の型は `internal/view` に置く。
  - 判断点も `claude` も起動せず、ストアを書かない（同じ条件と同じ集計の時刻なら 2 回実行しても同じ出力）。端末なし・`CLAUDECODE` ありでも実行できる（既存の `metrics` と同じ読み取りの扱い）。
  - 既存の `flywheel metrics`（引数なし・`--compare`）の出力は変えない。
- S2: 同じ集計を返す API（`GET /api/v1/workspaces/{name}/flow-metrics`。問い合わせは S1 の絞り込みと同じ。指標のキーは S1 の識別子）と、「フロー」の画面（flywheel#1827）の「比較」のタブ（フロー間・版間の表）と、フローの詳細の「実績」のタブ（そのフローの版ごとの数値とステップの表）。画面の枠は #1827 が作り、この仕様はタブの中身だけを持つ。

### 5. 後からの直し [S3]

- 定義（オーナーの決定 12-10）: タスクの変更が main に入ってから一定の期間（既定 14 日。〔仮〕の値で、物差しの設定で変えられる）の間に、そのタスクが足した・変えた行が、別のコミットで直された数を Git から数える。
- いまの記録: タスクの PR が main（または統合ブランチ）に入ったコミットは、タスクの単位ではストアに残っていない。main に入った記録は、課題の単位の本番反映の操作（`operation` の `merge_commit`・`executed_at`）にだけある。統合ブランチを使う課題では、タスクの PR は統合ブランチへ squash で入り、main へは昇格の PR で入る。
- S3 では、タスクの単位で「main に入ったコミット」と「入った時刻」を記録し（新しい列）、期間が過ぎたタスクについて、そのコミットが足した行のうち、期間の終わりの main で `git blame` がそのコミットを指さなくなった行の数を数える。数えるのは対象のリポジトリの読めるクローン（ワークスペースのスロットの元のクローン）で、fetch はしない（古ければ「期間の終わりの main がまだ手元に無い」として数えない）。期間が過ぎていないタスクは「まだ数えない」として件数だけを出す。
- 統合ブランチを使わない課題は、タスクの PR が main に入れたコミットを、そのタスクの「入ったコミット」にする。
- 統合ブランチを使う課題は、昇格の PR が main に入れたコミット（既存の `operation.merge_commit`）を、その課題の全部のタスクの「入ったコミット」にする。課題の中のタスクの行は 1 つのコミットに混ざるので、その課題のタスクは、どれも同じコミットの数を値に持つ（タスクごとに行を分けない）。

### 6. 物差しの設定 [S4]

- 決まっていること（オーナーの決定 12-10）: 物差しの設定は、利用者の既定と、エージェント（ワークスペース）ごとに持つ。エージェントごとの値があればそれ、無ければ利用者の既定、それも無ければ組み込みの既定を使う。
- 変えられる項目: 後からの直しの期間（日数。組み込みの既定は 14）だけ。表に出す指標の選び・並び順・比較から外すタスクの条件は、設定にしない（指標の数え方は固定）。
- 置き場: エージェントごとは `.flywheel/agent.json` のキー（`flow_metrics`）で、変更は既存の `flywheel settings set … --relayed` の口を通す（手で直すと作業ログに残らないため。flywheel#1581）。利用者の既定は、いまは利用者の単位の設定のファイルが無い（利用者の設定の置き場にはワークスペースの一覧 `fleet.json` だけがある。`internal/core/fleet.go`）ので、同じ置き場（`os.UserConfigDir()/flywheel/`）に新しいファイルを置く。

### 7. flywheel#1826・#1827 との関係

- #1826（ステップが見える単位に割れる）: この仕様は、記録にあるステップの名前のまま数える。#1826 でステップの割り方が変われば、定義の中身が変わるので別の版になり、版ごとのステップの表は自然に分かれる。この仕様は #1826 を待たない（S1 は #1826 の前でも後でも出荷できる）。同じ名前のステップの意味が #1826 で変わる場合も、版が分かれるので混ざらない。
- #1827（「フロー」の画面）: 画面の枠・一覧・詳細の作りは #1827 が持つ。この仕様の S2 は「比較」のタブと「実績」のタブの中身だけを持ち、#1827 が main に入ってから始める。S1 は #1827 を待たない。

## IF の変更（S1）

| 層 | 変更 |
|---|---|
| フローの契約（`internal/flow`） | 契約（版 1 のまま）の `definition` に任意の欄 `content_sha256` を足す。ハッシュを作る関数（定義のルートからの相対パスと中身の組を受けて、16 進の小文字を返す）を足す。実行の始まりの記録（`run_started` の `definition`）にも同じ値を残し、`resume` の後も同じ値を出す |
| ストア | `contract_run` に `definition_content_sha256 TEXT`（無ければ NULL）を足すマイグレーション。過去の行は書き換えない |
| core | 契約の出力の `definition.content_sha256` を写す。版ごとの集計（`(*Store).FlowMetrics`。集計の時刻を引数で受ける）を足す。集計はストアを書かない。タスクの検証の作業ログの行の `after` に、core が判定を置き換えた印を足す（「3. 指標の数え方」の「置き換えた回の扱い」） |
| view | `flywheel metrics flows --json` の型（指標のキーは「3. 指標の数え方」の識別子。値の形と `steps` の要素のキーも同じ節の表のとおり） |
| CLI | `flywheel metrics flows` と、その引数の検査（日付の形・`--since` が `--until` より後なら使い方の誤り）。集計の時刻には現在時刻を渡す |

## 受入基準

### S1: 版の識別と、版・ステップごとの実績のコマンド

- [ ] ハッシュを作る関数に、定義のルートからの相対パスと中身の組 `ticket.yaml`（中身 `name: x\n`、8 バイト）と `prompts/a.md`（中身 `hi\n`、3 バイト）を渡すと、バイト列 `prompts/a.md` NUL `3` NUL `hi\n` `ticket.yaml` NUL `8` NUL `name: x\n`（この順で区切りなしに連結した 40 バイト）の sha256 を 16 進の小文字にした 64 文字を返す（テストの期待値は、このバイト列から標準の sha256 で独立に計算した値を固定で書く）
- [ ] ハッシュを作る関数に同じ組を違う順で渡しても、同じ値を返す（パスの昇順に並べてから連結する）
- [ ] 組み込みのフローで始めた実行の契約の出力の `definition.content_sha256` は、その定義が使う YAML・指示文・出力の型・スクリプトの各ファイルを、定義のルートからのスラッシュ区切りの相対パスと中身の組にして、ハッシュを作る関数に渡した値になる
- [ ] 組み込みのフローの同じ中身の定義で何度始めても、`definition.content_sha256` は同じ値になる
- [ ] 組み込みの定義の YAML を変えずに、その定義が使う指示文の中身だけを変えて始めた実行は、変える前の実行と `content_sha256` が違う
- [ ] 組み込みの定義の YAML を変えずに、その定義が使う指示文の中身だけを変えて始めた実行は、変える前の実行と `definition_sha256` が同じになる
- [ ] ワークスペースの定義で始めた実行の `content_sha256` は、組み込みから落ちて使った指示文の中身も含めて作られる
- [ ] ワークスペースの定義が組み込みから落ちて使った指示文は、組み込みで使ったときと同じ定義のルートからの相対パス（例: `prompts/<x>.md`）でハッシュに入る
- [ ] 同じ YAML と同じ指示文の中身を、ワークスペースの定義（`.flywheel/flows/` に置く）と組み込みの定義として始めた 2 つの実行の `content_sha256` は同じになる
- [ ] ワークスペースの定義が組み込みから落ちて使う指示文の中身だけを変えて始めた実行は、変える前の実行と `content_sha256` が違う
- [ ] フローの `start` の出力に `definition.content_sha256` が載る
- [ ] フローの `status` の出力に `definition.content_sha256` が載る
- [ ] フローの `resume` の出力に `definition.content_sha256` が載る
- [ ] フローの `cancel` の出力に `definition.content_sha256` が載る
- [ ] `resume` の後の出力の `definition.content_sha256` は、始めたときと同じ値になる
- [ ] 契約の出力に `definition.content_sha256` があれば、core は同じ値を `contract_run.definition_content_sha256` へ写す
- [ ] 契約の出力に `definition.content_sha256` が無ければ、`contract_run.definition_content_sha256` は NULL になる
- [ ] 列を足すマイグレーションの前後で、既存の `contract_run` の行の値は変わらない
- [ ] `flywheel metrics flows --json` は、最上位に `definitions`・`period`・`filters`・`versions` を持つ
- [ ] `versions` の要素は `flow`・`source`・`content_sha256`・`hash_kind`・`first_seen_at`・`task_count`・`mixed_version_task_count`・`metrics`・`steps` を持つ
- [ ] `period` は `since`・`until` を持ち、指定した `--since`・`--until` の値が入る
- [ ] `filters` は `repos`・`flows` を持ち、指定した `--repo`・`--flow` の値が入る
- [ ] `kind` が `task` でない実行・`task_id` が NULL の実行・`flow` が NULL の実行は、どの版の数値にも入らない
- [ ] `started_at` が同じ 2 つの実行を持つタスクは、`contract_run.id` の大きい方の実行の版に数えられる
- [ ] 件数が偶数のときの `median` は中央の 2 値の平均になる（例: 10 秒と 20 秒の 2 件なら 15）
- [ ] 同じフローの名前で、最後の実行の `content_sha256` が違う 2 つのタスクは、`versions` の別々の要素に数えられる
- [ ] `definition_content_sha256` が NULL で `definition_sha256` を持つ実行のタスクは、`hash_kind` が `yaml_only` の版に数えられる
- [ ] `definition_content_sha256` と `definition_sha256` のどちらも NULL の実行のタスクは、`hash_kind` が `unknown` の、フローの名前ごとに 1 つの版に数えられる
- [ ] 同じ `flow` で同じ `content_sha256` の、`definition_source` が `builtin` の実行のタスクと `workspace` の実行のタスクは、`versions` の 1 つの要素に数えられる
- [ ] 上の版の `source` は `["builtin","workspace"]`（重ねずに昇順に並べた配列）になる
- [ ] 版に属する実行（その版の対象のタスクの全部の実行）の `definition_source` がどれも NULL の版の `source` は `[]` になる
- [ ] テキストの比較の表の `source` の欄は、出どころの一覧をカンマでつないだ文字列（例: `builtin,workspace`）になる
- [ ] `versions` の要素は、`flow` の昇順、同じ `flow` の中では最初に見た時刻の昇順に並ぶ
- [ ] `hash_kind` が `yaml_only` の版は、テキストの出力に「YAML だけの印」の旨が付く
- [ ] 版の `first_seen_at` は、その版に属する実行（その版の対象のタスクの全部の実行）の `started_at` のうち最も早いものの日付になる
- [ ] 実行を 2 件持つタスク（1 件目が失敗、2 件目が成功）は、2 件目の版に 1 タスクとして数えられる
- [ ] 実行を 2 件持つタスクの `redelegations` は 1 になる
- [ ] 実行を 2 件持つタスクの `cost` は、2 件の `cost_usd` の合計になる
- [ ] `outcomes` は、版ごとに、対象のタスクの最後の実行の `state`（成功・失敗・取り消し）ごとのタスクの件数の内訳になる
- [ ] 課題の取り下げ・タスクの取り下げで終わったタスクも、最後の実行が終わっていれば数えられる
- [ ] 最後の実行と版が違う実行を含むタスクは、最後の実行の版の `mixed_version_task_count` に数えられる
- [ ] 終わっていない実行を持つタスクは、どの版の `task_count` にも入らない
- [ ] `--since` は、最後の実行の `ended_at` のローカルの時刻の日付がその日以後のタスクに対象を絞る（その日を含む）
- [ ] `--until` は、最後の実行の `ended_at` のローカルの時刻の日付がその日以前のタスクに対象を絞る（その日を含む）
- [ ] `--repo` を指定すると、タスクの `repo` がどれかに完全一致するタスクだけが数えられる
- [ ] `--flow` を指定すると、最後の実行の `flow` がどれかに一致するタスクだけが数えられる
- [ ] `--since` の日付が `YYYY-MM-DD` でないとき、何も出さず使い方の誤り（`usage_error`）で終わる
- [ ] `--until` の日付が `YYYY-MM-DD` でないとき、何も出さず使い方の誤り（`usage_error`）で終わる
- [ ] `--since` が `--until` より後のとき、何も出さず使い方の誤り（`usage_error`）で終わる
- [ ] `cost` は、タスクの全部の実行の `cost_usd` の合計になる
- [ ] `cost` には、`cost_unknown` のステップを含む実行の件数が `unknown_cost_runs` として添えられる
- [ ] `duration_total` は、タスクの最初の実行の `started_at` から最後の実行の `ended_at` までになる
- [ ] `duration_by_step` は、ステップの名前ごとの終わった行の時間の合計になる
- [ ] `duration_by_step` で、`kind` が `gate` の行は `wait`、ほかは `work` の小計に入る
- [ ] `human_wait` は、そのタスクの `task_id` を持つ `kind = human` の保留の `raised_at` から `answered_at`（無ければ `closed_at`）までの合計になる
- [ ] `human_wait` の値は、`duration_by_step` の `work`・`wait` の小計から引かれない
- [ ] 答えも閉じもされていない人の保留は、`(*Store).FlowMetrics` に渡した集計の時刻までの時間で `human_wait` に入る
- [ ] 答えも閉じもされていない人の保留の件数が、`human_wait` に `open_holds` として添えられる
- [ ] `flywheel metrics flows` は、集計の時刻として現在時刻を `(*Store).FlowMetrics` に渡す
- [ ] `flywheel metrics flows` は、集計の時刻を指定する引数を持たない
- [ ] `human_stops` は、そのタスクの `task_id` を持つ `kind = human` の保留の件数になる
- [ ] `task_id` を持たない保留は、`human_stops` に数えられない
- [ ] `completion_rejections` は、そのタスクの検証の作業ログの行のうち `after.verdict` が `not_met` の行の件数になる
- [ ] オーナーが課題の完了確認で差し戻した記録（`approval` の `kind = completion`・`decision = rejected`）は、`completion_rejections` に数えられない
- [ ] `rework_count` は、タスクの各実行の中で、関門でない同じ名前のステップが 2 回目以降に始まった行の件数の合計になる
- [ ] `residual_findings` は、最後の実行の `findings_count` を持つ終わったステップのうち `seq` が最大の行の値になる
- [ ] そういう行が無いタスクの `residual_findings` は、0 にせず「数えられない」になる
- [ ] 「数えられない」タスクは、`residual_findings` の合計に入らない（0 として足されない）
- [ ] 「数えられない」タスクは、`residual_findings` の平均の分母に入らない
- [ ] 「数えられない」タスクの件数が、`residual_findings` に `uncounted` として添えられる
- [ ] 版ごとの `steps` は配列で、ステップの名前ごとに 1 つの要素を、`name` の昇順に持つ
- [ ] `steps` の要素のキーは、`name`・`runs`・`outcomes`・`duration_total`・`duration_median`・`cost_total`・`models_used`・`effort` の 8 個になる
- [ ] `steps` の要素の `runs` は、その版の対象のタスクの全部の実行の、その名前のステップの行の件数になる
- [ ] `steps` の要素の `outcomes` は、そのステップの行の `outcome` の値ごとの件数になる
- [ ] `steps` の要素の `duration_total` は、終わったステップの行の `ended_at − started_at` の合計（秒）になる
- [ ] `steps` の要素の `duration_median` は、終わったステップの行ごとの `ended_at − started_at` の中央値（秒）になる
- [ ] `steps` の要素の `cost_total` は、そのステップの行の費用の合計（USD）になる
- [ ] `steps` の要素の `models_used` は、そのステップの行の `models_used` の和集合を昇順に並べた配列になる
- [ ] `steps` の要素の `effort` は、そのステップの行の NULL でない `effort` の値を、重ねずに昇順に並べた配列になる
- [ ] 各版の `metrics` の `cost` は、キー `total`・`mean`・`median`・`unknown_cost_runs` を同じ階層に持つオブジェクトになる
- [ ] 各版の `metrics` の `duration_total` は、キー `total`・`mean`・`median` を持つオブジェクトになる
- [ ] 各版の `metrics` の `human_wait` は、キー `total`・`mean`・`median`・`open_holds` を同じ階層に持つオブジェクトになる
- [ ] 各版の `metrics` の `human_stops` は、キー `total`・`mean` だけを持つオブジェクトになる
- [ ] 各版の `metrics` の `completion_rejections` は、キー `total`・`mean` だけを持つオブジェクトになる
- [ ] 各版の `metrics` の `rework_count` は、キー `total`・`mean` だけを持つオブジェクトになる
- [ ] 各版の `metrics` の `redelegations` は、キー `total`・`mean` だけを持つオブジェクトになる
- [ ] 各版の `metrics` の `residual_findings` は、キー `total`・`mean`・`uncounted` を持つオブジェクトになる
- [ ] 各版の `metrics` の件数の指標（`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`）は、`median` を持たない
- [ ] 各版の `metrics` の `duration_by_step` は、`by_step`（ステップの名前 → 合計の秒）・`work`（合計の秒）・`wait`（合計の秒）を持つオブジェクトになる
- [ ] 各版の `metrics` の `outcomes` は、キー `succeeded`・`failed`・`cancelled` を持ち、該当するタスクが無い状態の値は 0 になる
- [ ] 対象のタスクが全部「数えられない」版の `residual_findings` の `mean` は `null` になる
- [ ] `human_wait` の `mean` と `median` は、対象のタスク全件を分母とし、人の保留を持たないタスクは 0 として数える
- [ ] `human_stops` の `mean` は、対象のタスク全件を分母とし、人の保留を持たないタスクは 0 として数える
- [ ] `duration_total` の `total`・`mean`・`median` の単位は秒になる
- [ ] `duration_by_step` の `by_step` の値・`work`・`wait` の単位は秒になる
- [ ] `human_wait` の `total`・`mean`・`median` の単位は秒になる
- [ ] 費用の指標（`cost`）の値の単位は USD になる
- [ ] 版の `first_seen_at` の日付は、ローカルの時刻の `YYYY-MM-DD` になる
- [ ] `definitions` は、各指標の識別子をキーに `numerator`・`denominator`・`period`（いずれも文字列）を持つ
- [ ] `definitions` のキーは、`cost`・`duration_total`・`duration_by_step`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`outcomes` の 10 個になる
- [ ] 各版の `metrics` のキーは、`cost`・`duration_total`・`duration_by_step`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`outcomes` の 10 個になる
- [ ] `definitions` にも各版の `metrics` にも、後からの直し（S3）のキーは無い
- [ ] `flywheel metrics flows` は判断点も `claude` も起動しない（偽の `claude` の起動の記録が空）
- [ ] `flywheel metrics flows` はストアを書かない（実行の前後でストアの内容が変わらない）
- [ ] 同じストア・同じ条件・同じ集計の時刻で `(*Store).FlowMetrics` を 2 回呼ぶと、同じ結果を返す
- [ ] `flywheel metrics flows` は、端末なし・`CLAUDECODE` ありの環境でも実行できる
- [ ] テキストの出力は、版ごとに 1 行の比較の表を出す
- [ ] 比較の表の列の見出しは、左から `flow`・`source`・`hash`・`first_seen`・`tasks`・`cost`・`duration_total`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`duration_by_step.work`・`duration_by_step.wait`・`outcomes.succeeded`・`outcomes.failed`・`outcomes.cancelled` の順に並ぶ
- [ ] 比較の表の `hash` の欄は、ハッシュの先頭 12 文字になる
- [ ] 比較の表の `cost` から `redelegations` までの 8 列は、各指標の `mean` の値になる
- [ ] 比較の表の `cost` から `redelegations` までの列は、その指標の `mean` が `null` の版では `-` になる
- [ ] 比較の表の `duration_by_step.work`・`duration_by_step.wait` の列は、版の `duration_by_step` の `work`・`wait` の合計を `task_count` で割った値になる
- [ ] 比較の表の `outcomes.succeeded`・`outcomes.failed`・`outcomes.cancelled` の列は、版の `outcomes` の各状態の件数になる
- [ ] テキストの出力は、版ごとのステップの表を出す
- [ ] ステップの表の列の見出しは、左から `name`・`runs`・`outcomes`・`duration_total`・`duration_median`・`cost_total`・`models_used`・`effort` の順に並ぶ
- [ ] ステップの表の行は、ステップの名前の昇順に並ぶ
- [ ] `flywheel metrics`（引数なし）の出力は、この変更の前と同じになる
- [ ] `flywheel metrics --compare <C-ID>` の出力は、この変更の前と同じになる
- [ ] 判断点（J1〜J6・J8）の run の費用は、どの版の数値にも入らない
- [ ] 下書きづくり（`spec-draft`）の実行は、どの版の数値にも入らない

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 版の識別（契約の `content_sha256`・ストアの列）と、版・ステップごとの実績を数えるコマンド `flywheel metrics flows`（費用・時間の内訳・人の待ち・人が止められた回数・完了の差し戻し・手戻り・残った指摘・委譲のやり直し・結果。リポジトリ・期間・フローの絞り込み） | 15〜20 | S1 の受入基準を満たし、`make gate-pr` が通る。それだけで、版を変える前と後の実績をコマンドで比べられる |
| S2 | 同じ集計の API と、「フロー」の画面の「比較」のタブ（フロー間・版間の表）と詳細の「実績」のタブ | 10〜15 | flywheel#1827 の画面の枠が main に入っていること。受入基準は S2 を実装対象にするときに足す |
| S3 | 後からの直し（タスクの単位の「main に入ったコミット」と時刻の記録〔統合ブランチを使う課題は昇格の PR のコミット〕・Git での数え方・期間が過ぎていないタスクの扱い） | 10〜15 | S1 が main に入っていること。受入基準は S3 を実装対象にするときに足す |
| S4 | 物差しの設定（後からの直しの期間の日数だけ。利用者の既定のファイル・エージェントごとの `agent.json` のキー・`settings set` の口・画面の設定） | 8〜12 | S1 が main に入っていること（S3 より先なら、期間の設定は S3 で効き始める）。受入基準は S4 を実装対象にするときに足す |

実装対象: S1

## やらないこと

- 要件定義まわり（下書きづくりなど）を実績で測ること（理由: 12-10 の決定。要件定義まわりはアンケート〔悪い・普通・良い・答えない の 1 回押し〕で見る。後の区切りで扱う）
- 学びの所（J6・J8）の評価と、改善の提案を学びのサイクルで自動に回すこと（理由: 12-10 の決定で範囲の外）
- main の CI の落ちを指標に入れること（理由: Linux だけで動かない等の特殊な場合が多く、フローの良し悪しを表さない。12-10 の決定）
- レビューの指摘の総数を指標にすること（理由: 12-10 の決定。指摘の多さはフローの良し悪しと結びつかない。ステップの表にも指摘の数の合計は出さない）
- 総合スコア（理由: 12-10 の決定。数値を並べるだけにする）
- 不具合の課題との紐づけ（理由: 12-10 の決定で後回し）
- ベンチマーク（同じ題材を版どうしで回す仕組み）（理由: flywheel#1453 に分けた。11-30 の決定）
- 判断点の指示文の評価（理由: 範囲はタスクのフローだけ。判断点の run の費用も数えない）
- ワークスペース（エージェント）をまたいだ比較（理由: ストアはワークスペースごとで、12-10 の見せ方も 1 つのエージェントの画面の中のタブ）
- 同じ程度のタスクどうしを揃える補正（大きさ・種類での揃え）（理由: 12-10 で決まっておらず、数値を並べるだけの方針。絞り込みはリポジトリ・期間・フローの名前だけにする）
- オーナーの完了確認での差し戻しを、タスクの完了の差し戻しに数えること（理由: 課題の単位の記録で、どのタスクの差し戻しかを持たない。既存の `flywheel metrics` の差し戻し率で見る）
- 物差しの設定で、表に出す指標の選び・並び順・比較から外すタスクの条件を変えられるようにすること（理由: 変えられるのは後からの直しの期間だけと決まった）
- 件数の指標の中央値（理由: 件数の指標は合計と平均で足りる）

## クリティカル設計決定

### フローの版のハッシュを、定義が使うファイルの中身の全部から作る

- **採用案**: 定義の YAML と、その定義が使う指示文・出力の型・スクリプトの各ファイルについて、パス（定義のルートからのスラッシュ区切りの相対パス。組み込み・ワークスペースで同じ表記で、組み込みから落ちたものも同じ相対パス）を使い、各ファイルを「パス NUL 中身のバイト長（10 進）NUL 中身」にしてパスの昇順で連結したバイト列の sha256 を、16 進の小文字で、契約の新しい欄 `definition.content_sha256` とストアの新しい列 `contract_run.definition_content_sha256` に持つ。既存の `definition_sha256` は変えない。受入基準に固定の入力と期待値の例を 1 つ置く。
- **理由**: いまの組み込みの定義のハッシュは YAML だけで、指示文だけを直した版を区別できない。評価の目的（変える前と後を比べる）は、指示文の直しを別の版として数えられないと満たせない。パスと中身を NUL と長さで区切る作りは、既存の `definitionHash`（`internal/flow/definition.go`）と同じ考え方で、テストが期待値を独立に計算できる。相対パスを出どころに依らず同じにするので、同じ中身の定義は出どころに依らず同じハッシュになる。
- **代替案**: (a) flywheel のバイナリの版（コミット）を版にする — フローに関係ない直しのたびに版が分かれ、比べる組が細かくなりすぎる。(b) 既存の `definition_sha256` の作り方を変える — 実行の開き直しの照合に使っている値の意味が変わり、移行の間の実行が開けなくなるおそれがある。(c) 絶対パス・資材の置き場のパスを入れる — 置き場やバイナリの版が変わるだけでハッシュが変わる。
- **影響範囲**: `internal/flow`（契約・ハッシュを作る関数・実行の始まりの記録）・ストアのマイグレーション（列の追加。過去の行は NULL）・core の写し。契約の版は 1 のまま（任意の欄の追加）。
- **決めた元**: これまでの問いと答え 1-1

### 指標の識別子を固定する

- **採用案**: `--json` の `definitions` と版ごとの `metrics` のキーは、`cost`・`duration_total`・`duration_by_step`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`outcomes` の英語の識別子にする。S2 の API も同じ名前を使う。
- **理由**: 受入基準のテストが期待するキーを書け、後の画面（S2）とも名前がそろう。既存の `flywheel metrics --json`（`internal/view/metrics.go`）も英語の固定のキーを持つ。
- **代替案**: 日本語の指標の名前をキーにする — 既存の `metrics --json` の形と揃わず、画面の側でも扱いにくい。
- **影響範囲**: `internal/view` の型・core の集計の結果・S2 の API。
- **決めた元**: これまでの問いと答え 1-3

### 指標の値の形と、ステップの表の要素のキー

- **採用案**: 平らな形にする。各指標は 1 つのオブジェクトで、`cost`＝`{total, mean, median, unknown_cost_runs}`、`duration_total`＝`{total, mean, median}`、`human_wait`＝`{total, mean, median, open_holds}`、件数の指標＝`{total, mean}`（`residual_findings` は `uncounted` を足す）、`duration_by_step`＝`{by_step: {ステップの名前: 合計の秒}, work: 合計の秒, wait: 合計の秒}`、`outcomes`＝`{state の値: 件数}`。`steps` の要素は `{name, runs, outcomes, duration_total, duration_median, cost_total, models_used, effort}`。
- **理由**: 既存の `metrics --json` の `cost_per_challenge`（`internal/view/metrics.go`）が `mean`・`median`・`unknown_cost_runs` を同じ階層に平らに持ち、内訳の行を配列（`approval_count.by`）で持つ。同じ持ち方にそろえると、テストが期待する JSON を書け、S2 の API も同じ形を使える。
- **代替案**: (a) 値と添える値を分ける入れ子（`{stats: {total, mean, median}, notes: {...}}`）— 既存の形と揃わず、画面の側で読み分けが要る。(b) `steps` をステップの名前をキーにした連想配列にする — 並び順を JSON で持てない。
- **影響範囲**: `internal/view` の型・core の集計の結果・S2 の API。
- **決めた元**: これまでの問いと答え 2-1

### 同じ中身の定義を、出どころに依らず 1 つの版にまとめる

- **採用案**: 版のキーは `(flow, hash_kind, ハッシュの値)` で、出どころを入れない。組み込みとワークスペースの定義の両方から走らせた同じ中身の実行は 1 つの版にまとめ、`source` は、その版の実行の出どころを重ねずに並べた一覧（例: `["builtin","workspace"]`）にする。テキストの表では `builtin,workspace` のように並べる。
- **理由**: ハッシュは出どころに依らず中身だけで決まる。中身が同じなら同じ版として実績を足し、比べる組を細かくしない。どこから走ったかは一覧で見える。
- **代替案**: (a) 出どころをキーに入れて別々の版にする — 同じ中身の実績が 2 行に割れる。(b) 1 つの版にまとめ、`source` は最後の実行の出どころ 1 つにする — もう一方の出どころから走った事実が見えなくなる。
- **影響範囲**: core の集計（版のまとめ方）・`internal/view` の `source` の型（配列）・テキストの表。
- **決めた元**: これまでの問いと答え 2-2

### テキストの比較の表の列

- **採用案**: 列の見出しは `--json` と同じ識別子にする。並びは `flow`・`source`・`hash`（先頭 12 文字）・`first_seen`・`tasks` のあと、`cost`・`duration_total`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations` の平均。続けて `duration_by_step` の `work`・`wait` の小計の平均を 2 列、`outcomes` の終わり方ごとの件数を列にする。数値の桁は既存の `flywheel metrics` に合わせる（USD は小数 4 桁・件数の平均は小数 3 桁・時間は四捨五入した整数の秒・`null` は `-`）。YAML だけのハッシュの版は `hash` の欄の後ろに `*` を付け、そういう版があるときだけ表の下に注記を 1 行出す。
- **理由**: `--json` と見出しをそろえると、コマンドと画面（S2）と JSON を同じ名前で読める。平均を持たない 2 つの指標も、小計の平均と件数にすれば 1 行に収まる。
- **代替案**: (a) 日本語の見出しにする — `--json` と名前が別になる。(b) 平均を持たない 2 つの指標を比較の表から外し、ステップの表だけで見せる — 版どうしの作業と待ちの比べ、終わり方の比べが 1 行でできない。
- **影響範囲**: CLI のテキストの出力だけ。
- **決めた元**: これまでの問いと答え 2-3。桁と `*` の注記は、計画の前の保留へのオーナーの回答

### 古い実行の版の `content_sha256`

- **採用案**: `hash_kind` が `yaml_only` の版は、`--json` の `content_sha256` の欄に `definition_sha256` の値を入れる。`unknown` の版は `null`。見分けは `hash_kind` で行う。
- **理由**: 古い実行の版は `definition_sha256` を版のハッシュの代わりに使う。同じ欄に入れれば、版を見分ける値を同じ欄で読める。
- **代替案**: `yaml_only` の版の `content_sha256` を `null` にする — 同じフローの `yaml_only` の版どうしを、`--json` のハッシュの値で見分けられない。
- **影響範囲**: `internal/view` の型（`content_sha256` は `null` になりうる）・core の集計の結果・S2 の API。
- **決めた元**: 計画の前の保留へのオーナーの回答

### 完了の差し戻しは J5 のタスクの判定だけを数える

- **採用案**: `completion_rejections` は、完了の検証（J5）のタスクの単位の判定が `not_met` だった回数だけを数える。オーナーの完了確認での差し戻し（`approval` の `kind = completion`・`decision = rejected`）は足さず、既存の `flywheel metrics` の差し戻し率で見る。core が判定を置き換えた回（コンフリクトによる置き換え・品質の検査の回し直しによる置き換え）は数えない。置き換えた印を作業ログの行に足し、集計で除く。印を足す前の過去の行は数えてしまうことを受け入れる。
- **理由**: オーナーの差し戻しは課題の単位の記録で、どのタスクの差し戻しかを持たない。タスクに結べる記録だけで数え、版ごとの値に誤差を入れない。置き換えた回は、達成条件の未達ではない。
- **代替案**: (a) 課題の全部のタスクに 1 回ずつ足す — タスクが多い課題ほど重く数え、原因でないタスクにも付く。(b) タスクが 1 つの課題のときだけ足す — タスクの多い課題の差し戻しが抜ける。(c) 置き換えた回も数える — 達成条件の未達でない回が、完了の差し戻しに混ざる。
- **影響範囲**: core の集計と、タスクの検証の作業ログの行を書く所（置き換えた印の追加）。
- **決めた元**: これまでの問いと答え 1-5。置き換えた回の扱いは、計画の前の保留へのオーナーの回答

### 指標はストアの既存の記録から数え、残指摘の本文は持たない

- **採用案**: 残った指摘は、ステップの記録の `findings_count`（ストアの版 46）から数える。委譲の報告の `residual_findings` の本文はストアに写さない。
- **理由**: 残指摘の本文は PR の本文と実行の出力のファイルにだけあり、ストアに無い。件数だけなら既存の列で足りる。
- **代替案**: 残指摘の本文をストアに写す — 表の追加と写しの規則が要り、12-10 の指標（数）には要らない。
- **影響範囲**: core の集計だけ。

### 統合ブランチを使う課題の、後からの直しの追い方 [S3]

- **採用案**: 統合ブランチを使う課題では、昇格の PR が main に入れたコミット（既存の `operation.merge_commit`）を、その課題の全部のタスクの「main に入ったコミット」にする。課題の中のタスクの行は 1 つのコミットに混ざることを受け入れる。
- **理由**: 記録がすでにあり、実装が小さい。課題の中のタスクが同じ版なら、版ごとの値への影響は小さい。
- **代替案**: (a) タスクの PR の足した行を記録し、main の上で行の中身とパスで当てて追う — タスクごとの値になるが、squash で出どころが変わり、当て方の規則の手間と誤差がある。(b) 統合ブランチを使う課題のタスクは数えない — 大きな課題ほど抜ける。
- **影響範囲**: S3 のストアの記録（タスクの単位の「入ったコミット」と時刻）と、Git での数え方。
- **決めた元**: これまでの問いと答え 1-6

### 物差しの設定で変えられる項目 [S4]

- **採用案**: 物差しの設定で変えられるのは、後からの直しの期間（日数。組み込みの既定は 14）だけにする。ほかの指標の数え方・表に出す指標・並び順・比較から外すタスクの条件は設定にしない。
- **理由**: 12-10 で〔仮〕とされた値はこれだけで、ほかの数え方は固定でよい。設定によって同じ版の数値が変わることを避ける。
- **代替案**: (a) 表に出す指標の選びと並び順も変えられるようにする — 見やすくできるが、作る物が増える。(b) さらに比較から外すタスクの条件も変えられるようにする — 設定によって同じ版の数値が変わる。
- **影響範囲**: S4 の設定の読み書き（1 項目）と、S3 の数え方が読む期間。
- **決めた元**: これまでの問いと答え 1-7

### 物差しの設定の置き場 [S4]

- **採用案**: エージェントごとは `.flywheel/agent.json` のキーで、`flywheel settings set … --relayed` を通して変える。利用者の既定は `os.UserConfigDir()/flywheel/` に新しいファイルを置く。
- **理由**: 12-10 で「利用者の既定と、エージェントごと」と決まった。エージェントの設定はすでに `agent.json` にあり、変更を作業ログに残す口（flywheel#1581）もある。利用者の単位の設定ファイルはまだ無く、同じ置き場にワークスペースの一覧（`fleet.json`）がある。
- **代替案**: 利用者の既定を持たず、エージェントごとだけにする — 12-10 の決定と食い違う。
- **影響範囲**: core の設定の読み書き・CLI の `settings set`・画面の設定。秘密情報は置かない。

### 外部連携・秘密情報

- S1・S2・S4 は外部（GitHub・Claude）に連絡しない。S3 は対象のリポジトリの読めるクローンで `git blame`・`git log` を読むだけで、fetch・push をしない（`internal/adapters/git` の口として足し、ストアを import しない）。秘密情報を新しく扱わない。
