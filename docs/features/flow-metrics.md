# フローごとの実績評価（タスクのフローの実績を版ごとに並べる）

> 取り込み元: masanami/flywheel#1254。範囲・指標・見せ方は、Issue の「オーナーの決定（2026-12-10・対話での壁打ち）」を正とし、それより前の決定と食い違う所は 12-10 を優先する。12-10 と食い違わない 11-30 の決定（最初の出荷はフローの版の識別・版とステップごとの実績・リポジトリと期間の絞り込み）は残す。
> S2（画面）は、masanami/flywheel#1827（「フロー」の画面）の「比較」のタブと、詳細の中の小さなタブ「実績」の中身を受け持つ。画面の枠と小さなタブの位置は `docs/features/flow-screen/flow-screen.md`（スライスの S3 の行）が持ち、タブの中身はこの文書が持つ。

## 概要

タスク単位で回る内側のフロー（`ticket`・`ticket-light` と、その Codex の版・ワークスペースの定義）について、普段の開発で走らせた実績を、**フローの版ごと**に数えて並べる。数えるのは、費用・時間（ステップごとの内訳と、人の待ち）・人が止められた回数・品質（完了の差し戻し・手戻り・残った指摘・委譲のやり直し・後からの直し）。数値を並べるだけにし、総合の点数は作らない。

数えるのはストア（と、後からの直しだけは Git）から、LLM を使わずに行う。最初の出荷（S1）はコマンドで版ごと・ステップごとの表を出すところまでで、出荷済み（`internal/core/flow_metrics.go`・`internal/view/flow_metrics.go`・`internal/cli/metrics_flows.go`）。この文書の実装対象の S2 は、同じ集計を返す API と、「フロー」の画面の「比較」のタブ（フロー間・版間の表）と、詳細の中の「実績」のタブ（そのフローだけの版ごとの数値とステップの表）を足す。後からの直し（S3）・物差しの設定（S4）は後のスライスで足す。

## 背景と目的

- 区切り 2 で、モデル・effort・Codex のレビューを使うかをフローの定義に固定し、変えたいときはフローを使い分ける形にした（方針の正本は flywheel#981 の本文の 13。`docs/features/flow-port.md` の「理由: 差し替えの口があると、…フローの単位で時間・費用・結果を比べられない」）。フローの単位で評価するための形だが、評価する仕組みが無いため、最初に置いた値（簡略なフローの effort・標準のフローのモデルなど）が測られないまま残っている。
- オーナーの発言（2026-11-29）: 「評価をきちんとする仕組みが無かったので、オーバーエンジニアリングぎみの愚鈍なフローができてしまったと思っている。フロー自体を評価する機能が要る」。
- 目的は、フローの定義を変えたとき（値の見直し・ステップの足し引き・フローの追加）に、変える前と後の版を、同じ物差しの実績で比べられるようにすること。改善の案を作る・採るのは人で、この機能は材料を出すだけにする。
- S2 の目的（オーナーの決定 2026-12-10。flywheel#1827）: フローを複製して直した後、どれが良いかを実績で見比べて選ぶ、という往復を「フロー」の画面の 1 か所で行えるようにする。いまの画面は「比較」と詳細の「実績」のタブで、まだ無いことを示す文だけを出している（`web/src/screens/flows/words.ts` の `COMPARE_NONE_TEXT`・`STATS_NONE_TEXT`）。

## 用語

| 語 | 意味 |
|---|---|
| タスクのフロー | 課題の計画のタスクを、委譲の口（`form: flow`）で `flywheel flow start` して回すフロー。ストアでは、`task_id` を持つ委譲の実行（`contract_run`）の行で、`flow` の列に名前が入る |
| 実行 | 委譲の実行 1 回（`contract_run` の 1 行）。ステップ 1 回ぶんの記録は `contract_run_step` |
| フローの版 | 実行が動いたフローの定義の中身のハッシュ（下の「フローの版の識別」）。名前が同じでも中身が違えば別の版。画面では「バージョン」と書く（オーナーの決定 12-10 の語:「版」でなく「バージョン」） |
| 定義のルート | フローの定義の YAML が置かれたディレクトリ。システムは埋め込んだ資材の `workflows/`（`internal/flow/assets/files/workflows/`）、ワークスペースは `.flywheel/flows/`。YAML は `<名前>.yaml`、指示文は `prompts/`、出力の型は `schemas/`、つなぎのスクリプトは `scripts/` の下にある |
| 対象のタスク | 期間の中に、最後の実行が終わった（`ended_at` を持つ）タスク（下の「集計の単位と対象」） |
| 人の待ち | タスクに結んだ保留（`hold.task_id`）が立ってから、答えられる（閉じる）までの時間 |
| 集計の時刻 | 集計が「いま」として使う時刻。答えも閉じもされていない保留の待ちの終わりに使う |
| フローの内部の名前 | フローの一覧・詳細の API（`GET /api/v1/workspaces/{name}/flows`・`.../flows/{flow}`）の `name`。詳細の URL（`#/a/<エージェント>/flows/<内部の名前>`）にも使う。画面に出す名前は `display_name` |

## 範囲（12-10 の決定）

- 評価するのは、タスク単位で回る所（内側のフロー）だけ。要件定義まわり（下書きづくり `spec-draft` など）は実績で測らない。判断点（計画・完了の検証・学び）の実行の費用と時間も、フローの実績に入れない。
- 学びの所（J6・J8）は範囲の外。改善の提案を学びのサイクルで自動に回すことも、この仕様の範囲に入れない。
- 指標は「費用」「時間（ステップごとの内訳。人の待ちは別に出す）」「人が止められた回数」「品質（完了の差し戻し／手戻りの回数／残った指摘／委譲のやり直し／後からの直し）」。
- 入れないもの: main の CI の落ち（Linux だけで動かない等の特殊な場合が多い）・レビューの指摘の総数・総合スコア。
- 後回し: 不具合の課題との紐づけ。
- 物差しの設定は、利用者の既定と、エージェントごとに持つ（S4）。変えられるのは後からの直しの期間（日数）だけ。
- 見せ方は、「フロー」の画面（flywheel#1827）の「比較」のタブにフロー間の表、詳細の「実績」の小さなタブにそのフローだけの数値（S2）。
- S2 の画面には、絞り込みの操作（期間・リポジトリ・フロー）を置かない。「比較」は全期間・絞り込みなし、「実績」はそのフローの名前だけで絞る。絞り込みの操作は、使ってみて要ると分かってから別の課題にする（オーナーの方針: 最小の縦切りで出して、回しながら足す）。

## 機能要件

### 1. フローの版の識別 [S1]

- いまの記録: 実行の行は、定義の出どころ（`contract_run.definition_source`＝`builtin`・`workspace`）と定義のハッシュ（`definition_sha256`）を持つ（ストアの版 46）。ただしシステムの定義のハッシュは YAML だけの sha256 で（`internal/flow/README.md` の「定義のハッシュ」）、システムの指示文（`prompts/`）・出力の型（`schemas/`）・つなぎのスクリプト（`scripts/`）を直しても変わらない。ワークスペースの定義のハッシュ（`internal/flow/definition.go` の `definitionHash`）も、システムから落ちて使う指示文を含まない。これでは「指示文だけを直した版」を前の版と区別できない。
- フローの版のハッシュ（`content_sha256`）を、**その実行が使う定義の中身の全部**から作る。対象のファイルは、定義の YAML と、定義が指す指示文・出力の型・スクリプトの各ファイル（実際に読んだもの。システムから落ちたものを含む）。出どころ（システム・ワークスペース）に依らず同じ作り方にする。flywheel のバイナリの版（コミット）はハッシュに入れない（フローの中身が同じなら、ほかの所を直したバイナリでも同じ版として数える）。
- ハッシュのバイト列の組み立て方:
  - 各ファイルのパスは、**定義のルートからのスラッシュ（`/`）区切りの相対パス**で書く（例: `ticket.yaml`・`prompts/review.md`・`schemas/head-check.json`・`scripts/head-check.sh`）。システムとワークスペースで同じ表記にし、ワークスペースの定義がシステムから落ちて使ったファイルも、同じ相対パスで書く（システムの資材の置き場のパスを書かない）。
  - 各ファイルを「パス、NUL（0x00）、中身のバイト長（10 進の ASCII）、NUL、中身」のバイト列にし、パスの昇順（バイトの順）に、区切りを挟まずに連結する。
  - 連結したバイト列の sha256 を、16 進の小文字（64 文字）で書く。
  - 既存の `definitionHash`（ワークスペースの定義のハッシュ。`workflow`・`prompt` の印を前に付ける）とは別の作りで、既存の値は変えない。
- flow の側は、契約（版 1 のまま）の任意の欄 `definition` に `content_sha256`（上のハッシュ）を足し、実行を読めた `start`・`status`・`resume`・`cancel` の出力に載せる。core は実行の行の新しい列（`definition_content_sha256`）へ写す。既存の `definition_sha256` は変えない（実行の開き直しの照合などに使っている）。
- 版の表示: フローの名前・出どころ・ハッシュの先頭 12 文字と、その版の実行を最初に見た日付。
- ハッシュを持たない古い実行（この変更の前に始めた実行）は、`definition_sha256` があればそれを版のハッシュの代わりに使い、表示に「YAML だけのハッシュ」の旨を付けて別の版として並べる。どちらも無ければ、フローの名前ごとに「版不明」の 1 つの組にまとめる。版をまとめる単位（キー）は `(flow, hash_kind, ハッシュの値)`。`unknown` は `(flow, unknown)` で、フローの名前ごとに 1 つになる。
- 版のハッシュの出し方（`--json`）: `hash_kind` が `yaml_only` の版は、`content_sha256` の欄に `definition_sha256` の値を入れる。`unknown` の版の `content_sha256` は `null`。欄の値が版のハッシュか YAML だけのハッシュかは、`hash_kind` で見分ける。
- 「YAML だけのハッシュ」の旨の出し方（テキストの比較の表）: `yaml_only` の版は `hash` の欄の後ろに `*` を付ける。表の下に、`*` が「YAML だけのハッシュ」の版であることを書いた注記を 1 行出す。注記は、表に `yaml_only` の版があるときだけ出す。
- 出どころは版のキーに入れない。同じ中身の定義を、システムとワークスペースの定義（`.flywheel/flows/`）の両方から走らせた実行は、1 つの版にまとめる。「その版に属する実行」は、その版の対象のタスク（期間・リポジトリ・フローの絞り込みを通ったもの）の全部の実行を指す（`steps.runs` の母集団と同じ）。版の出どころ（`source`）は、その版に属する実行の `contract_run.definition_source` の値を、重ねずに昇順に並べた一覧にする（例: `["builtin","workspace"]`）。`definition_source` が NULL の実行（この欄より前の古い実行）は一覧に入れない。一覧が空なら、`--json` は `[]`、テキストは `-` を出す。テキストの表では、一覧をカンマでつないで 1 つの欄に出す（例: `builtin,workspace`）。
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
- S2: 同じ集計を返す API（`GET /api/v1/workspaces/{name}/flow-metrics`）と、「フロー」の画面（flywheel#1827）の「比較」のタブ（フロー間・版間の表）と、フローの詳細の「実績」のタブ（そのフローの版ごとの数値とステップの表）。画面の枠は #1827 が作り（出荷済み。`web/src/screens/flows/FlowsScreen.tsx`・`FlowDetailTab.tsx`）、この仕様はタブの中身だけを持つ。中身は下の「4-1」「4-2」「4-3」。

### 4-1. 実績の API [S2]

- 口: `GET /api/v1/workspaces/{name}/flow-metrics`。読み取りだけで、ストアを書かない。判断点も `claude` も起動しない。
- 問い合わせ（S1 の絞り込みと同じ意味。どれも省略できる）:
  - `since`・`until`: `YYYY-MM-DD`（ローカルの時刻の日付。両端の日を含む）。CLI の `--since`・`--until` と同じ読み方（`core.MetricsDateLayout` を `time.Local` で読む）。
  - `repo`: タスクの `repo` の完全一致。繰り返して複数を指定でき、どれかに一致するもの（CLI の `--repo` の繰り返しと同じ）。
  - `flow`: フローの名前（版の `flow`）。繰り返して複数を指定できる（CLI の `--flow` の繰り返しと同じ）。
  - これら以外の問い合わせのキーは読まない（既存の読み取りの API と同じ）。
- 成功（200）の本文は、`flywheel metrics flows --json` と同じ形（`view.FlowMetricsResponse`。最上位に `definitions`・`period`・`filters`・`versions`）。指標のキー・値の形・`steps` の要素のキー・版の並び順は S1 と同じ。
- 集計の時刻は、サーバーの時計（`internal/server` の設定の `now`。既存の `challenges`・`tree` の口に渡しているもの）の値を `(*Store).FlowMetrics` に渡す。問い合わせで集計の時刻は指定できない。
- 誤り（既存の誤りの本文の形。コードは `internal/server/apierror.go` の閉集合）:
  - `since`・`until` が `YYYY-MM-DD` でない: 400・`validation_failed`。
  - `since` が `until` より後: 400・`validation_failed`。
  - `repo` か `flow` の値が空（`repo=`・`flow=`）: 400・`validation_failed`（既存の `goals` の口が空の `status` を止めるのと同じ考え方。空の値を「絞り込みなし」と読み違えないため）。
  - GET でない: 404・`not_found`（既存の `getOnly` と同じ）。
  - ワークスペースの名前を借りられない（無い・ストアが無いなど）: 既存の読み取りの口（`withStore`）と同じ状態とコード。
- 型の生成: `view.FlowMetricsResponse` を、画面の型の生成の起点（`internal/view/cmd/gentypes/main.go` の `roots`）に足し、`web/src/api/types.gen.ts` に出す（いまの `internal/view/flow_metrics.go` の「types.gen.ts の根には入れない」の注記は外す）。
- 画面の呼び出し口: `web/src/api/client.ts` の読み取りの口に、実績を読む口（エージェントの名前と絞り込みを受ける）を足す。開発時の mock モードの偽の API（`web/src/mock/`）にも同じ口を足す。

### 4-2. 「比較」のタブ [S2]

- 「フロー」の画面の「比較」のタブを開くと、実績の API を問い合わせなし（全期間・絞り込みなし）で読み、版ごとに 1 行の表（以下「比較の表」）を出す。いまの「まだ無い」の文（`COMPARE_NONE_TEXT`）は出さない。
- 読むのは、タブの中身が描かれるたびに 1 回（詳細の読み取りと同じ扱い）。「比較」のタブを 1 回開くと 1 回読む。別のタブ（一覧・詳細・ベンチマーク）へ移ってから「比較」へ戻ると、もう 1 回読む（いまの画面では、タブは URL の問い合わせ `?tab=` で切り替わり、表示中のタブの中身だけを描くので、戻ると中身が描き直される。`FlowsScreen.tsx` の `FlowsPanel`）。ストアの変化の通し番号（`live.revision`）では読み直さない（一覧・詳細の読み取りと同じ扱い。`FlowsScreen.tsx` の注記）。
- 絞り込みの操作（期間・リポジトリ・フロー）は置かない。問い合わせはいつも無し（全期間・絞り込みなし）。
- 行は API の `versions` の並び（フローの名前の昇順、同じ名前の中では最初に見た時刻の昇順）のまま出す。画面で並べ替えない。
- 列は、左から次の順。見出しは日本語の語にし、各見出しには、その指標の数え方の文（API の `definitions` の `numerator`）を、指して見られる添え書き（`title`）として付ける（指標の列だけ。`フロー`〜`タスク` の列には付けない）。

  | 順 | 見出し | 中身 |
  |---|---|---|
  | 1 | フロー | フローの名前（下の「フローの欄」） |
  | 2 | 出どころ | `source` の各値を `builtin`→「flywheel の定義」、`workspace`→「このエージェントの定義」に言い換えて、`source` の並び（昇順）のまま「・」でつなぐ（例: `["builtin","workspace"]` → `flywheel の定義・このエージェントの定義`）。空なら「—」 |
  | 3 | バージョン | `content_sha256` の先頭 12 文字。`yaml_only` は後ろに `*`。`unknown` は「不明」 |
  | 4 | 最初に見た日 | `first_seen_at`（`YYYY-MM-DD` のまま） |
  | 5 | タスク | `task_count` |
  | 6 | 費用 | `cost.mean` |
  | 7 | 時間 | `duration_total.mean` |
  | 8 | 人の待ち | `human_wait.mean` |
  | 9 | 人が止めた回数 | `human_stops.mean` |
  | 10 | 完了の差し戻し | `completion_rejections.mean` |
  | 11 | 手戻り | `rework_count.mean` |
  | 12 | 残った指摘 | `residual_findings.mean` |
  | 13 | 委譲のやり直し | `redelegations.mean` |
  | 14 | 作業 | `duration_by_step.work ÷ task_count` |
  | 15 | 待ち | `duration_by_step.wait ÷ task_count` |
  | 16 | 成功 | `outcomes.succeeded` |
  | 17 | 失敗 | `outcomes.failed` |
  | 18 | 取り消し | `outcomes.cancelled` |

- 値の書き方:
  - 費用（`$` と小数 2 桁。既存の `web/src/usd.ts` の `formatUsd(n, { dollar: true })` と同じ。例: 1.2345 → `$1.23`）。
  - 時間（時間・人の待ち・作業・待ち）: 60 秒未満は「N 秒」、60 秒以上は「N 分」（どちらも切り捨て。既存の `web/src/task/TaskDetail.tsx` の `formatSeconds` と同じ）。
  - 件数の平均（人が止めた回数・完了の差し戻し・手戻り・残った指摘・委譲のやり直し）: 小数 2 桁（例: 0.5 → `0.50`）。
  - `null` の値は「—」（`words.ts` の `NO_VALUE_TEXT`）。
- フローの欄: 画面がすでに読んでいるフローの一覧（`GET .../flows`）に、版の `flow` と同じ内部の名前（`name`）のフローがあれば、その表示名（`display_name`）を出し、押すとそのフローの詳細（`#/a/<エージェント>/flows/<内部の名前>`）へ移る。一覧に無い（消した・名前を変えた複製など）か、一覧をまだ読めていない・読めなかったときは、版の `flow` をそのまま出し、押せない。
- 表に `yaml_only` の版があるときだけ、表の下に「`*` は、YAML だけから作ったハッシュのバージョンです（プロンプト・出力の型・スクリプトの違いは見分けません）。」の注記を 1 行出す。
- 版が 1 つも無いとき（`versions` が空）は、表を出さず「終わったタスクの実績は、まだありません。」を出す。
- 読めないとき（API の誤り）は、既存の誤りの表示（`ErrorText`）を出す。読んでいる間は既存の読み込み中の表示（`Loading`）を出す。
- 「出どころ」の列の語は、定義の置き場所を言う語（「flywheel の定義」「このエージェントの定義」）にし、一覧の札の「システム」（`words.ts` の `SYSTEM_LABEL`）と混ぜない。一覧の札の決め（#1827: デフォルトのフローの札は「システム」、カスタムの欄にシステムの札は出さない）は変えない。同じ名前で共通のフローを置き換えた定義のバージョンが、置き換える前と同じ中身で走っていた場合は、「flywheel の定義・このエージェントの定義」と出る。
- 画面に「ワークスペース」の語を出さない（既存の取り決め。`words.ts` の注記の AC-443）。

絞り込みの操作は置かない（これまでの問いと答え 1-1）。期間・リポジトリ・フローで絞りたいときは、CLI の `flywheel metrics flows` か API の問い合わせで読む。画面の操作は、使ってみて要ると分かってから別の課題で足す（API はすでに絞り込みを受けるので、画面の操作を足すだけで使える）。

### 4-3. 詳細の「実績」のタブ [S2]

- フローの詳細の小さなタブ「実績」を開くと、実績の API を `flow=<そのフローの内部の名前>` だけの問い合わせ（全期間）で読む。いまの「まだ無い」の文（`STATS_NONE_TEXT`）は出さない。
- 読むのは、「実績」の中身が描かれるたびに 1 回（詳細の読み取りと同じ扱い）。「実績」を 1 回開くと 1 回読む。詳細を開いただけ（既定の「定義」のまま）では読まない。
  - 「実績」から別の小さなタブ（「定義」「ベンチマーク」）へ移ってから「実績」へ戻ると、もう 1 回読む（いまの画面では、小さなタブは表示中のものの中身だけを描く。`FlowDetailTab.tsx` の `DetailBody`）。
  - 詳細で別のフローへ移った（派生元の名前を押した・URL を変えた）ときは、移った先のフローの名前（`flow=<移った先の内部の名前>`）で読み直す。移る前のフローの実績を出さない。いまの画面では、詳細の中身はフローの内部の名前ごとに作り直され（`DetailBody` の `key`）、小さなタブは既定の「定義」に戻るので、読み直すのは移った先で「実績」を開いたとき。
  - ストアの変化の通し番号では読み直さない。
- 絞り込みの操作（期間・リポジトリ・フロー）は置かない。問い合わせはいつも `flow=<そのフローの内部の名前>` だけ（全期間）。
- 中身は、上から次の 2 つ。
  1. バージョンの表: そのフローの版ごとに 1 行。列は「比較の表」の「フロー」を除いた 17 列（出どころ〜取り消し）で、見出し・値の書き方・`title` の添え書き・`*` の注記は「比較の表」と同じ。行は API の並び（最初に見た時刻の昇順）。
  2. 版ごとのステップの表: バージョンの表の各行（版）について、見出し（「バージョン <先頭 12 文字>（最初に見た日 <日付>）」。`unknown` の版は「バージョン 不明」）と、ステップの表を 1 つずつ、バージョンの表と同じ順に出す。ステップの表の列は左から「ステップ」（`name`）・「回数」（`runs`）・「結果」（`outcomes`）・「時間（合計）」（`duration_total`）・「時間（中央値）」（`duration_median`）・「費用（合計）」（`cost_total`）・「モデル」（`models_used`）・「effort」（`effort`）。行は API の並び（ステップの名前の昇順）。
- ステップの表の値の書き方: 「結果」は `outcomes` のキーを昇順に並べ、各々を「<値> <件数>」にして「・」でつなぐ（例: `fail 1・pass 3`）。空なら「—」。「モデル」「effort」は配列の値を「・」でつなぎ、空なら「—」。時間と費用は「比較の表」と同じ書き方。
- 版が 1 つも無いときは、表を出さず「このフローで終わったタスクの実績は、まだありません。」を出す（複製したばかりのフロー・まだ選ばれていないフローなど）。
- 読めないときは `ErrorText`、読んでいる間は `Loading` を出す（「比較」と同じ）。
- 版とフローを結ぶのは名前だけ（版の `flow` ＝ フローの内部の名前）。いまの定義がどのバージョンかの印は出さない（詳細の API〔`view.FlowDetailResponse`〕は版のハッシュ〔`content_sha256`〕を返さないため。「やらないこと」）。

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
- #1827（「フロー」の画面）: 画面の枠・一覧・詳細の作りは #1827 が持つ。この仕様の S2 は「比較」のタブと「実績」のタブの中身だけを持ち、#1827 が main に入ってから始める。S1 は #1827 を待たない。#1827 の画面の枠（`flow-screen.md` の S1）は main に入っている（`web/src/screens/flows/FlowsScreen.tsx` が「比較」で `COMPARE_NONE_TEXT` を出し、`FlowDetailTab.tsx` が小さなタブ「定義 / 実績 / ベンチマーク」を持つ）。`flow-screen.md` のスライスの S3 の行（「実績」の小さなタブと「比較」のタブの中身）は、この文書の S2 で満たす。

## IF の変更（S1）

| 層 | 変更 |
|---|---|
| フローの契約（`internal/flow`） | 契約（版 1 のまま）の `definition` に任意の欄 `content_sha256` を足す。ハッシュを作る関数（定義のルートからの相対パスと中身の組を受けて、16 進の小文字を返す）を足す。実行の始まりの記録（`run_started` の `definition`）にも同じ値を残し、`resume` の後も同じ値を出す |
| ストア | `contract_run` に `definition_content_sha256 TEXT`（無ければ NULL）を足すマイグレーション。過去の行は書き換えない |
| core | 契約の出力の `definition.content_sha256` を写す。版ごとの集計（`(*Store).FlowMetrics`。集計の時刻を引数で受ける）を足す。集計はストアを書かない。タスクの検証の作業ログの行の `after` に、core が判定を置き換えた印を足す（「3. 指標の数え方」の「置き換えた回の扱い」） |
| view | `flywheel metrics flows --json` の型（指標のキーは「3. 指標の数え方」の識別子。値の形と `steps` の要素のキーも同じ節の表のとおり） |
| CLI | `flywheel metrics flows` と、その引数の検査（日付の形・`--since` が `--until` より後なら使い方の誤り）。集計の時刻には現在時刻を渡す |

## IF の変更（S2）

| 層 | 変更 |
|---|---|
| core | 変えない（`(*Store).FlowMetrics` をそのまま使う） |
| view | `view.FlowMetricsResponse` を型の生成の起点（`internal/view/cmd/gentypes/main.go` の `roots`）に足す。形は変えない |
| server | `GET /api/v1/workspaces/{name}/flow-metrics` の口（`internal/server` に 1 ファイル。`server.go` の経路に 1 行）。問い合わせの検査（日付の形・前後・空の値）と、サーバーの時計の値を集計の時刻に渡すこと |
| 画面（`web/src`） | `api/types.gen.ts`（生成物）・`api/client.ts`（実績を読む口）・`mock/`（偽の API の口）・`screens/flows/`（「比較」のタブの表・「実績」のタブの表・文言〔`words.ts`〕・試験） |
| 文書 | この文書（S2 の受入基準）と、`docs/features/flow-screen/flow-screen.md` の「まだ無い」の受入基準の 2 行と、本文の 7・63・143・451 行目の記述、スライスの S3 の行（437 行目。この文書の S2 で満たした旨を添える）（「やること」） |

## 受入基準

### S2: 実績の API と、「比較」のタブ・詳細の「実績」のタブ

#### API

- [ ] `GET /api/v1/workspaces/{name}/flow-metrics` は 200 で、最上位に `definitions`・`period`・`filters`・`versions` を持つ本文を返す
- [ ] 問い合わせなしの応答の本文は、同じストア・同じ集計の時刻で `(*Store).FlowMetrics` を絞り込みなしで呼んだ結果を `view.FromFlowMetrics` で写したものと同じ JSON になる
- [ ] 問い合わせ `since=2026-03-01&until=2026-03-31` の応答の `period` は `since`＝`2026-03-01`・`until`＝`2026-03-31` になる
- [ ] 問い合わせ `since=2026-03-01&until=2026-03-31` の応答の `versions` は、CLI の `flywheel metrics flows --since 2026-03-01 --until 2026-03-31 --json` と同じ対象のタスクで数えたものになる
- [ ] 問い合わせ `repo=a/x&repo=b/y` の応答の `filters.repos` は `["a/x","b/y"]` になる
- [ ] 問い合わせ `repo=a/x&repo=b/y` の応答は、タスクの `repo` がどちらかに完全一致するタスクだけを数える
- [ ] 問い合わせ `flow=ticket&flow=ticket-light` の応答の `filters.flows` は `["ticket","ticket-light"]` になる
- [ ] 問い合わせ `flow=ticket&flow=ticket-light` の応答は、最後の実行の `flow` がどちらかに一致するタスクだけを数える
- [ ] `since` が `YYYY-MM-DD` でない（例: `2026-3-1`）とき、400 と誤りのコード `validation_failed` を返す
- [ ] `until` が `YYYY-MM-DD` でないとき、400 と誤りのコード `validation_failed` を返す
- [ ] `since` が `until` より後の日付のとき、400 と誤りのコード `validation_failed` を返す
- [ ] `repo` の値が空（`repo=`）のとき、400 と誤りのコード `validation_failed` を返す
- [ ] `flow` の値が空（`flow=`）のとき、400 と誤りのコード `validation_failed` を返す
- [ ] GET でない要求（例: POST）には、404 と誤りのコード `not_found` を返す
- [ ] 答えも閉じもされていない人の保留を持つタスクの `human_wait` は、サーバーの時計（試験では固定の時刻）までの時間で数えられる
- [ ] 要求の前後で、ストアの内容が変わらない
- [ ] 要求で、判断点も `claude` も起動しない（偽の `claude` の起動の記録が空）
- [ ] 登録の無いワークスペースの名前への要求は、`GET /api/v1/workspaces/{name}/flows` と同じ状態とコードの誤りを返す
- [ ] `web/src/api/types.gen.ts` に、`FlowMetricsResponse` の型が生成される（生成物が `make` の生成と一致する）

#### 「比較」のタブ

- [ ] 「比較」のタブを 1 回開くと、実績の API を問い合わせなしで 1 回呼ぶ
- [ ] 「比較」のタブを開いた後、別のタブへ移ってから「比較」のタブへ戻ると、実績の API をもう 1 回呼ぶ
- [ ] 「比較」のタブを開いた後、ストアの変化の通し番号が進んでも、実績の API を呼び直さない
- [ ] 「比較」のタブは、絞り込みの操作（期間・リポジトリ・フローの入力や選び）を出さない
- [ ] 「比較」のタブは、「「比較」は、まだありません。後の区切りで足します。」の文を出さない
- [ ] 比較の表は、API の `versions` の要素ごとに 1 行を、`versions` の並びのまま出す
- [ ] 比較の表の列の見出しは、左から「フロー」「出どころ」「バージョン」「最初に見た日」「タスク」「費用」「時間」「人の待ち」「人が止めた回数」「完了の差し戻し」「手戻り」「残った指摘」「委譲のやり直し」「作業」「待ち」「成功」「失敗」「取り消し」の順に並ぶ
- [ ] 「費用」の見出しには、`definitions` の `cost` の `numerator` の文が `title` として付く
- [ ] 「時間」の見出しには、`definitions` の `duration_total` の `numerator` の文が `title` として付く
- [ ] 「人の待ち」の見出しには、`definitions` の `human_wait` の `numerator` の文が `title` として付く
- [ ] 「人が止めた回数」の見出しには、`definitions` の `human_stops` の `numerator` の文が `title` として付く
- [ ] 「完了の差し戻し」の見出しには、`definitions` の `completion_rejections` の `numerator` の文が `title` として付く
- [ ] 「手戻り」の見出しには、`definitions` の `rework_count` の `numerator` の文が `title` として付く
- [ ] 「残った指摘」の見出しには、`definitions` の `residual_findings` の `numerator` の文が `title` として付く
- [ ] 「委譲のやり直し」の見出しには、`definitions` の `redelegations` の `numerator` の文が `title` として付く
- [ ] 「作業」の見出しには、`definitions` の `duration_by_step` の `numerator` の文が `title` として付く
- [ ] 「待ち」の見出しには、`definitions` の `duration_by_step` の `numerator` の文が `title` として付く
- [ ] 「成功」の見出しには、`definitions` の `outcomes` の `numerator` の文が `title` として付く
- [ ] 「失敗」の見出しには、`definitions` の `outcomes` の `numerator` の文が `title` として付く
- [ ] 「取り消し」の見出しには、`definitions` の `outcomes` の `numerator` の文が `title` として付く
- [ ] 「費用」の列は `cost.mean` を出す
- [ ] 「時間」の列は `duration_total.mean` を出す
- [ ] 「人の待ち」の列は `human_wait.mean` を出す
- [ ] 「人が止めた回数」の列は `human_stops.mean` を出す
- [ ] 「完了の差し戻し」の列は `completion_rejections.mean` を出す
- [ ] 「手戻り」の列は `rework_count.mean` を出す
- [ ] 「残った指摘」の列は `residual_findings.mean` を出す
- [ ] 「委譲のやり直し」の列は `redelegations.mean` を出す
- [ ] 「作業」の列は `duration_by_step.work` を `task_count` で割った値を出す
- [ ] 「待ち」の列は `duration_by_step.wait` を `task_count` で割った値を出す
- [ ] 「成功」の列は `outcomes.succeeded` の件数を出す
- [ ] 「失敗」の列は `outcomes.failed` の件数を出す
- [ ] 「取り消し」の列は `outcomes.cancelled` の件数を出す
- [ ] 「費用」の欄は `$` と小数 2 桁で出す（例: 1.2345 → `$1.23`）
- [ ] 「時間」の欄は、60 秒未満なら「N 秒」、60 秒以上なら「N 分」（どちらも切り捨て）で出す（例: 59.9 → `59 秒`、125 → `2 分`）
- [ ] 「人の待ち」の欄は、60 秒未満なら「N 秒」、60 秒以上なら「N 分」（どちらも切り捨て）で出す（例: 59.9 → `59 秒`、125 → `2 分`）
- [ ] 「作業」の欄は、60 秒未満なら「N 秒」、60 秒以上なら「N 分」（どちらも切り捨て）で出す（例: 59.9 → `59 秒`、125 → `2 分`）
- [ ] 「待ち」の欄は、60 秒未満なら「N 秒」、60 秒以上なら「N 分」（どちらも切り捨て）で出す（例: 59.9 → `59 秒`、125 → `2 分`）
- [ ] 「人が止めた回数」の欄は小数 2 桁で出す（例: 0.5 → `0.50`）
- [ ] 「完了の差し戻し」の欄は小数 2 桁で出す（例: 0.5 → `0.50`）
- [ ] 「手戻り」の欄は小数 2 桁で出す（例: 0.5 → `0.50`）
- [ ] 「残った指摘」の欄は小数 2 桁で出す（例: 0.5 → `0.50`）
- [ ] 「委譲のやり直し」の欄は小数 2 桁で出す（例: 0.5 → `0.50`）
- [ ] 値が `null` の欄は「—」を出す
- [ ] 「出どころ」の欄は、`source` の `builtin` を「flywheel の定義」、`workspace` を「このエージェントの定義」に言い換えて「・」でつなぐ（例: `["builtin"]` → `flywheel の定義`、`["workspace"]` → `このエージェントの定義`、`["builtin","workspace"]` → `flywheel の定義・このエージェントの定義`）
- [ ] `source` が空の版の「出どころ」の欄は「—」を出す
- [ ] 「バージョン」の欄は、`hash_kind` が `content` の版では `content_sha256` の先頭 12 文字を出す
- [ ] `hash_kind` が `yaml_only` の版の「バージョン」の欄は、先頭 12 文字の後ろに `*` を付ける
- [ ] `hash_kind` が `unknown` の版の「バージョン」の欄は「不明」を出す
- [ ] 表に `yaml_only` の版があるときだけ、表の下に `*` の意味の注記を 1 行出す
- [ ] 「フロー」の欄は、フローの一覧に版の `flow` と同じ `name` のフローがあれば、その `display_name` を、そのフローの詳細（`#/a/<エージェント>/flows/<内部の名前>`）へのリンクとして出す
- [ ] フローの一覧に版の `flow` と同じ `name` のフローが無ければ、「フロー」の欄は版の `flow` をリンクにせずに出す
- [ ] `versions` が空のとき、表を出さず「終わったタスクの実績は、まだありません。」を出す
- [ ] 実績の API が誤りを返したとき、既存の誤りの表示（`ErrorText`）を出す

#### 詳細の「実績」のタブ

- [ ] フローの詳細を開いただけ（小さなタブが既定の「定義」のまま）では、実績の API を呼ばない
- [ ] 詳細の小さなタブ「実績」を 1 回開くと、実績の API を `flow=<そのフローの内部の名前>` だけの問い合わせで 1 回呼ぶ
- [ ] 「実績」を開いた後、小さなタブ「定義」へ移ってから「実績」へ戻ると、実績の API をもう 1 回呼ぶ
- [ ] フロー A の詳細で「実績」を開いた後、フロー B の詳細へ移って「実績」を開くと、実績の API を `flow=<B の内部の名前>` で呼ぶ
- [ ] フロー A の詳細で「実績」を開いた後、フロー B の詳細へ移ったとき、フロー A の実績を出さない
- [ ] 「実績」を開いた後、ストアの変化の通し番号が進んでも、実績の API を呼び直さない
- [ ] 「実績」のタブは、絞り込みの操作（期間・リポジトリ・フローの入力や選び）を出さない
- [ ] 「実績」のタブは、「「実績」は、まだありません。」の文を出さない
- [ ] 「実績」のタブのバージョンの表は、API の `versions` の要素ごとに 1 行を、`versions` の並びのまま出す
- [ ] 「実績」のタブのバージョンの表の列の見出しは、比較の表の見出しから「フロー」を除いた 17 個が、同じ順に並ぶ
- [ ] 「実績」のタブのバージョンの表の「費用」の見出しには、比較の表と同じ `definitions` の `cost` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「時間」の見出しには、比較の表と同じ `definitions` の `duration_total` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「人の待ち」の見出しには、比較の表と同じ `definitions` の `human_wait` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「人が止めた回数」の見出しには、比較の表と同じ `definitions` の `human_stops` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「完了の差し戻し」の見出しには、比較の表と同じ `definitions` の `completion_rejections` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「手戻り」の見出しには、比較の表と同じ `definitions` の `rework_count` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「残った指摘」の見出しには、比較の表と同じ `definitions` の `residual_findings` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「委譲のやり直し」の見出しには、比較の表と同じ `definitions` の `redelegations` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「作業」の見出しには、比較の表と同じ `definitions` の `duration_by_step` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「待ち」の見出しには、比較の表と同じ `definitions` の `duration_by_step` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「成功」の見出しには、比較の表と同じ `definitions` の `outcomes` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「失敗」の見出しには、比較の表と同じ `definitions` の `outcomes` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「取り消し」の見出しには、比較の表と同じ `definitions` の `outcomes` の `numerator` の文が `title` として付く
- [ ] 「実績」のタブのバージョンの表の「出どころ」の欄は、比較の表の「出どころ」の欄と同じ書き方で値を出す（例: `source` が `["builtin","workspace"]` の版の「出どころ」は `flywheel の定義・このエージェントの定義`）
- [ ] 「実績」のタブのバージョンの表の「バージョン」の欄は、比較の表の「バージョン」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「最初に見た日」の欄は、比較の表の「最初に見た日」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「タスク」の欄は、比較の表の「タスク」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「費用」の欄は、比較の表の「費用」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「時間」の欄は、比較の表の「時間」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「人の待ち」の欄は、比較の表の「人の待ち」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「人が止めた回数」の欄は、比較の表の「人が止めた回数」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「完了の差し戻し」の欄は、比較の表の「完了の差し戻し」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「手戻り」の欄は、比較の表の「手戻り」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「残った指摘」の欄は、比較の表の「残った指摘」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「委譲のやり直し」の欄は、比較の表の「委譲のやり直し」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「作業」の欄は、比較の表の「作業」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「待ち」の欄は、比較の表の「待ち」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「成功」の欄は、比較の表の「成功」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「失敗」の欄は、比較の表の「失敗」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表の「取り消し」の欄は、比較の表の「取り消し」の欄と同じ書き方で値を出す
- [ ] 「実績」のタブのバージョンの表に `yaml_only` の版があるときだけ、表の下に `*` の意味の注記（比較の表と同じ文）を 1 行出す
- [ ] 「実績」のタブは、バージョンの表の各行の版ごとに、見出しとステップの表を 1 つずつ、バージョンの表と同じ順に出す
- [ ] 版ごとのステップの表の見出しは、`content` と `yaml_only` の版では「バージョン <先頭 12 文字>（最初に見た日 <first_seen_at>）」、`unknown` の版では「バージョン 不明（最初に見た日 <first_seen_at>）」になる
- [ ] ステップの表の列の見出しは、左から「ステップ」「回数」「結果」「時間（合計）」「時間（中央値）」「費用（合計）」「モデル」「effort」の順に並ぶ
- [ ] ステップの表は、版の `steps` の要素ごとに 1 行を、`steps` の並び（`name` の昇順）のまま出す
- [ ] ステップの表の「結果」の欄は、`outcomes` のキーを昇順に並べ、「<値> <件数>」を「・」でつないだ文字列になる（例: `{"pass":3,"fail":1}` → `fail 1・pass 3`）
- [ ] ステップの表の「モデル」「effort」の欄は、配列の値を「・」でつなぎ、空の配列なら「—」を出す
- [ ] `versions` が空のとき、表を出さず「このフローで終わったタスクの実績は、まだありません。」を出す
- [ ] 実績の API が誤りを返したとき、既存の誤りの表示（`ErrorText`）を出す

#### 既存の振る舞いを変えないこと

- [ ] 「ベンチマーク」のタブは、この変更の前と同じく、まだ無いことを示す文を出す
- [ ] 詳細の小さなタブ「ベンチマーク」は、この変更の前と同じく、まだ無いことを示す文を出す
- [ ] 詳細の小さなタブ「定義」の中身は、この変更の前と同じになる
- [ ] `flywheel metrics flows`（テキスト・`--json`）の出力は、この変更の前と同じになる
- [ ] 画面に出す文言（`words.ts` に足すもの）に「ワークスペース」の語を含まない

## S1 の受入基準（出荷済み）

S1 は出荷済み（`internal/core/flow_metrics.go`・`internal/view/flow_metrics.go`・`internal/cli/metrics_flows.go`）。記録のために残す。S2 の実装で変えない。

### S1: 版の識別と、版・ステップごとの実績のコマンド

- [x] 印を作る関数に、定義のルートからの相対パスと中身の組 `ticket.yaml`（中身 `name: x\n`、8 バイト）と `prompts/a.md`（中身 `hi\n`、3 バイト）を渡すと、バイト列 `prompts/a.md` NUL `3` NUL `hi\n` `ticket.yaml` NUL `8` NUL `name: x\n`（この順で区切りなしに連結した 40 バイト）の sha256 を 16 進の小文字にした 64 文字を返す（テストの期待値は、このバイト列から標準の sha256 で独立に計算した値を固定で書く）
- [x] 印を作る関数に同じ組を違う順で渡しても、同じ値を返す（パスの昇順に並べてから連結する）
- [x] 組み込みのフローで始めた実行の契約の出力の `definition.content_sha256` は、その定義が使う YAML・指示文・出力の型・スクリプトの各ファイルを、定義のルートからのスラッシュ区切りの相対パスと中身の組にして、印を作る関数に渡した値になる
- [x] 組み込みのフローの同じ中身の定義で何度始めても、`definition.content_sha256` は同じ値になる
- [x] 組み込みの定義の YAML を変えずに、その定義が使う指示文の中身だけを変えて始めた実行は、変える前の実行と `content_sha256` が違う
- [x] 組み込みの定義の YAML を変えずに、その定義が使う指示文の中身だけを変えて始めた実行は、変える前の実行と `definition_sha256` が同じになる
- [x] ワークスペースの定義で始めた実行の `content_sha256` は、組み込みから落ちて使った指示文の中身も含めて作られる
- [x] ワークスペースの定義が組み込みから落ちて使った指示文は、組み込みで使ったときと同じ定義のルートからの相対パス（例: `prompts/<x>.md`）で印に入る
- [x] 同じ YAML と同じ指示文の中身を、ワークスペースの定義（`.flywheel/flows/` に置く）と組み込みの定義として始めた 2 つの実行の `content_sha256` は同じになる
- [x] ワークスペースの定義が組み込みから落ちて使う指示文の中身だけを変えて始めた実行は、変える前の実行と `content_sha256` が違う
- [x] フローの `start` の出力に `definition.content_sha256` が載る
- [x] フローの `status` の出力に `definition.content_sha256` が載る
- [x] フローの `resume` の出力に `definition.content_sha256` が載る
- [x] フローの `cancel` の出力に `definition.content_sha256` が載る
- [x] `resume` の後の出力の `definition.content_sha256` は、始めたときと同じ値になる
- [x] 契約の出力に `definition.content_sha256` があれば、core は同じ値を `contract_run.definition_content_sha256` へ写す
- [x] 契約の出力に `definition.content_sha256` が無ければ、`contract_run.definition_content_sha256` は NULL になる
- [x] 列を足すマイグレーションの前後で、既存の `contract_run` の行の値は変わらない
- [x] `flywheel metrics flows --json` は、最上位に `definitions`・`period`・`filters`・`versions` を持つ
- [x] `versions` の要素は `flow`・`source`・`content_sha256`・`hash_kind`・`first_seen_at`・`task_count`・`mixed_version_task_count`・`metrics`・`steps` を持つ
- [x] `period` は `since`・`until` を持ち、指定した `--since`・`--until` の値が入る
- [x] `filters` は `repos`・`flows` を持ち、指定した `--repo`・`--flow` の値が入る
- [x] `kind` が `task` でない実行・`task_id` が NULL の実行・`flow` が NULL の実行は、どの版の数値にも入らない
- [x] `started_at` が同じ 2 つの実行を持つタスクは、`contract_run.id` の大きい方の実行の版に数えられる
- [x] 件数が偶数のときの `median` は中央の 2 値の平均になる（例: 10 秒と 20 秒の 2 件なら 15）
- [x] 同じフローの名前で、最後の実行の `content_sha256` が違う 2 つのタスクは、`versions` の別々の要素に数えられる
- [x] `definition_content_sha256` が NULL で `definition_sha256` を持つ実行のタスクは、`hash_kind` が `yaml_only` の版に数えられる
- [x] `definition_content_sha256` と `definition_sha256` のどちらも NULL の実行のタスクは、`hash_kind` が `unknown` の、フローの名前ごとに 1 つの版に数えられる
- [x] 同じ `flow` で同じ `content_sha256` の、`definition_source` が `builtin` の実行のタスクと `workspace` の実行のタスクは、`versions` の 1 つの要素に数えられる
- [x] 上の版の `source` は `["builtin","workspace"]`（重ねずに昇順に並べた配列）になる
- [x] 版に属する実行（その版の対象のタスクの全部の実行）の `definition_source` がどれも NULL の版の `source` は `[]` になる
- [x] テキストの比較の表の `source` の欄は、出どころの一覧をカンマでつないだ文字列（例: `builtin,workspace`）になる
- [x] `versions` の要素は、`flow` の昇順、同じ `flow` の中では最初に見た時刻の昇順に並ぶ
- [x] `hash_kind` が `yaml_only` の版は、テキストの出力に「YAML だけの印」の旨が付く
- [x] 版の `first_seen_at` は、その版に属する実行（その版の対象のタスクの全部の実行）の `started_at` のうち最も早いものの日付になる
- [x] 実行を 2 件持つタスク（1 件目が失敗、2 件目が成功）は、2 件目の版に 1 タスクとして数えられる
- [x] 実行を 2 件持つタスクの `redelegations` は 1 になる
- [x] 実行を 2 件持つタスクの `cost` は、2 件の `cost_usd` の合計になる
- [x] `outcomes` は、版ごとに、対象のタスクの最後の実行の `state`（成功・失敗・取り消し）ごとのタスクの件数の内訳になる
- [x] 課題の取り下げ・タスクの取り下げで終わったタスクも、最後の実行が終わっていれば数えられる
- [x] 最後の実行と版が違う実行を含むタスクは、最後の実行の版の `mixed_version_task_count` に数えられる
- [x] 終わっていない実行を持つタスクは、どの版の `task_count` にも入らない
- [x] `--since` は、最後の実行の `ended_at` のローカルの時刻の日付がその日以後のタスクに対象を絞る（その日を含む）
- [x] `--until` は、最後の実行の `ended_at` のローカルの時刻の日付がその日以前のタスクに対象を絞る（その日を含む）
- [x] `--repo` を指定すると、タスクの `repo` がどれかに完全一致するタスクだけが数えられる
- [x] `--flow` を指定すると、最後の実行の `flow` がどれかに一致するタスクだけが数えられる
- [x] `--since` の日付が `YYYY-MM-DD` でないとき、何も出さず使い方の誤り（`usage_error`）で終わる
- [x] `--until` の日付が `YYYY-MM-DD` でないとき、何も出さず使い方の誤り（`usage_error`）で終わる
- [x] `--since` が `--until` より後のとき、何も出さず使い方の誤り（`usage_error`）で終わる
- [x] `cost` は、タスクの全部の実行の `cost_usd` の合計になる
- [x] `cost` には、`cost_unknown` のステップを含む実行の件数が `unknown_cost_runs` として添えられる
- [x] `duration_total` は、タスクの最初の実行の `started_at` から最後の実行の `ended_at` までになる
- [x] `duration_by_step` は、ステップの名前ごとの終わった行の時間の合計になる
- [x] `duration_by_step` で、`kind` が `gate` の行は `wait`、ほかは `work` の小計に入る
- [x] `human_wait` は、そのタスクの `task_id` を持つ `kind = human` の保留の `raised_at` から `answered_at`（無ければ `closed_at`）までの合計になる
- [x] `human_wait` の値は、`duration_by_step` の `work`・`wait` の小計から引かれない
- [x] 答えも閉じもされていない人の保留は、`(*Store).FlowMetrics` に渡した集計の時刻までの時間で `human_wait` に入る
- [x] 答えも閉じもされていない人の保留の件数が、`human_wait` に `open_holds` として添えられる
- [x] `flywheel metrics flows` は、集計の時刻として現在時刻を `(*Store).FlowMetrics` に渡す
- [x] `flywheel metrics flows` は、集計の時刻を指定する引数を持たない
- [x] `human_stops` は、そのタスクの `task_id` を持つ `kind = human` の保留の件数になる
- [x] `task_id` を持たない保留は、`human_stops` に数えられない
- [x] `completion_rejections` は、そのタスクの検証の作業ログの行のうち `after.verdict` が `not_met` の行の件数になる
- [x] オーナーが課題の完了確認で差し戻した記録（`approval` の `kind = completion`・`decision = rejected`）は、`completion_rejections` に数えられない
- [x] `rework_count` は、タスクの各実行の中で、関門でない同じ名前のステップが 2 回目以降に始まった行の件数の合計になる
- [x] `residual_findings` は、最後の実行の `findings_count` を持つ終わったステップのうち `seq` が最大の行の値になる
- [x] そういう行が無いタスクの `residual_findings` は、0 にせず「数えられない」になる
- [x] 「数えられない」タスクは、`residual_findings` の合計に入らない（0 として足されない）
- [x] 「数えられない」タスクは、`residual_findings` の平均の分母に入らない
- [x] 「数えられない」タスクの件数が、`residual_findings` に `uncounted` として添えられる
- [x] 版ごとの `steps` は配列で、ステップの名前ごとに 1 つの要素を、`name` の昇順に持つ
- [x] `steps` の要素のキーは、`name`・`runs`・`outcomes`・`duration_total`・`duration_median`・`cost_total`・`models_used`・`effort` の 8 個になる
- [x] `steps` の要素の `runs` は、その版の対象のタスクの全部の実行の、その名前のステップの行の件数になる
- [x] `steps` の要素の `outcomes` は、そのステップの行の `outcome` の値ごとの件数になる
- [x] `steps` の要素の `duration_total` は、終わったステップの行の `ended_at − started_at` の合計（秒）になる
- [x] `steps` の要素の `duration_median` は、終わったステップの行ごとの `ended_at − started_at` の中央値（秒）になる
- [x] `steps` の要素の `cost_total` は、そのステップの行の費用の合計（USD）になる
- [x] `steps` の要素の `models_used` は、そのステップの行の `models_used` の和集合を昇順に並べた配列になる
- [x] `steps` の要素の `effort` は、そのステップの行の NULL でない `effort` の値を、重ねずに昇順に並べた配列になる
- [x] 各版の `metrics` の `cost` は、キー `total`・`mean`・`median`・`unknown_cost_runs` を同じ階層に持つオブジェクトになる
- [x] 各版の `metrics` の `duration_total` は、キー `total`・`mean`・`median` を持つオブジェクトになる
- [x] 各版の `metrics` の `human_wait` は、キー `total`・`mean`・`median`・`open_holds` を同じ階層に持つオブジェクトになる
- [x] 各版の `metrics` の `human_stops` は、キー `total`・`mean` だけを持つオブジェクトになる
- [x] 各版の `metrics` の `completion_rejections` は、キー `total`・`mean` だけを持つオブジェクトになる
- [x] 各版の `metrics` の `rework_count` は、キー `total`・`mean` だけを持つオブジェクトになる
- [x] 各版の `metrics` の `redelegations` は、キー `total`・`mean` だけを持つオブジェクトになる
- [x] 各版の `metrics` の `residual_findings` は、キー `total`・`mean`・`uncounted` を持つオブジェクトになる
- [x] 各版の `metrics` の件数の指標（`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`）は、`median` を持たない
- [x] 各版の `metrics` の `duration_by_step` は、`by_step`（ステップの名前 → 合計の秒）・`work`（合計の秒）・`wait`（合計の秒）を持つオブジェクトになる
- [x] 各版の `metrics` の `outcomes` は、キー `succeeded`・`failed`・`cancelled` を持ち、該当するタスクが無い状態の値は 0 になる
- [x] 対象のタスクが全部「数えられない」版の `residual_findings` の `mean` は `null` になる
- [x] `human_wait` の `mean` と `median` は、対象のタスク全件を分母とし、人の保留を持たないタスクは 0 として数える
- [x] `human_stops` の `mean` は、対象のタスク全件を分母とし、人の保留を持たないタスクは 0 として数える
- [x] `duration_total` の `total`・`mean`・`median` の単位は秒になる
- [x] `duration_by_step` の `by_step` の値・`work`・`wait` の単位は秒になる
- [x] `human_wait` の `total`・`mean`・`median` の単位は秒になる
- [x] 費用の指標（`cost`）の値の単位は USD になる
- [x] 版の `first_seen_at` の日付は、ローカルの時刻の `YYYY-MM-DD` になる
- [x] `definitions` は、各指標の識別子をキーに `numerator`・`denominator`・`period`（いずれも文字列）を持つ
- [x] `definitions` のキーは、`cost`・`duration_total`・`duration_by_step`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`outcomes` の 10 個になる
- [x] 各版の `metrics` のキーは、`cost`・`duration_total`・`duration_by_step`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`outcomes` の 10 個になる
- [x] `definitions` にも各版の `metrics` にも、後からの直し（S3）のキーは無い
- [x] `flywheel metrics flows` は判断点も `claude` も起動しない（偽の `claude` の起動の記録が空）
- [x] `flywheel metrics flows` はストアを書かない（実行の前後でストアの内容が変わらない）
- [x] 同じストア・同じ条件・同じ集計の時刻で `(*Store).FlowMetrics` を 2 回呼ぶと、同じ結果を返す
- [x] `flywheel metrics flows` は、端末なし・`CLAUDECODE` ありの環境でも実行できる
- [x] テキストの出力は、版ごとに 1 行の比較の表を出す
- [x] 比較の表の列の見出しは、左から `flow`・`source`・`hash`・`first_seen`・`tasks`・`cost`・`duration_total`・`human_wait`・`human_stops`・`completion_rejections`・`rework_count`・`residual_findings`・`redelegations`・`duration_by_step.work`・`duration_by_step.wait`・`outcomes.succeeded`・`outcomes.failed`・`outcomes.cancelled` の順に並ぶ
- [x] 比較の表の `hash` の欄は、印の先頭 12 文字になる
- [x] 比較の表の `cost` から `redelegations` までの 8 列は、各指標の `mean` の値になる
- [x] 比較の表の `cost` から `redelegations` までの列は、その指標の `mean` が `null` の版では `-` になる
- [x] 比較の表の `duration_by_step.work`・`duration_by_step.wait` の列は、版の `duration_by_step` の `work`・`wait` の合計を `task_count` で割った値になる
- [x] 比較の表の `outcomes.succeeded`・`outcomes.failed`・`outcomes.cancelled` の列は、版の `outcomes` の各状態の件数になる
- [x] テキストの出力は、版ごとのステップの表を出す
- [x] ステップの表の列の見出しは、左から `name`・`runs`・`outcomes`・`duration_total`・`duration_median`・`cost_total`・`models_used`・`effort` の順に並ぶ
- [x] ステップの表の行は、ステップの名前の昇順に並ぶ
- [x] `flywheel metrics`（引数なし）の出力は、この変更の前と同じになる
- [x] `flywheel metrics --compare <C-ID>` の出力は、この変更の前と同じになる
- [x] 判断点（J1〜J6・J8）の run の費用は、どの版の数値にも入らない
- [x] 下書きづくり（`spec-draft`）の実行は、どの版の数値にも入らない

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 版の識別（契約の `content_sha256`・ストアの列）と、版・ステップごとの実績を数えるコマンド `flywheel metrics flows`（費用・時間の内訳・人の待ち・人が止められた回数・完了の差し戻し・手戻り・残った指摘・委譲のやり直し・結果。リポジトリ・期間・フローの絞り込み） | 15〜20 | S1 の受入基準を満たし、`make gate-pr` が通る。それだけで、版を変える前と後の実績をコマンドで比べられる（出荷済み） |
| S2 | 同じ集計の API（`GET /api/v1/workspaces/{name}/flow-metrics`）と、「フロー」の画面の「比較」のタブ（フロー間・版間の表）と詳細の「実績」のタブ（そのフローの版ごとの表とステップの表）。`flow-screen.md` の「まだ無い」の 2 行の直し。小さなタスクに切る目安: ① API と型の生成 ② 「比較」のタブ ③ 「実績」のタブと `flow-screen.md` の直し | 10〜15 | flywheel#1827 の画面の枠が main に入っていること（入っている）。S2 の受入基準を満たし、`make gate-pr` が通る。それだけで、複製して直したフローと元のフローの実績を画面で見比べられる |
| S3 | 後からの直し（タスクの単位の「main に入ったコミット」と時刻の記録〔統合ブランチを使う課題は昇格の PR のコミット〕・Git での数え方・期間が過ぎていないタスクの扱い） | 10〜15 | S1 が main に入っていること。受入基準は S3 を実装対象にするときに足す |
| S4 | 物差しの設定（後からの直しの期間の日数だけ。利用者の既定のファイル・エージェントごとの `agent.json` のキー・`settings set` の口・画面の設定） | 8〜12 | S1 が main に入っていること（S3 より先なら、期間の設定は S3 で効き始める）。受入基準は S4 を実装対象にするときに足す |

実装対象: S2

## やること

- `flow-screen.md` との分担（S2）: 画面の枠（タブ「一覧 / 詳細 / 比較 / ベンチマーク」・小さなタブ「定義 / 実績 / ベンチマーク」の位置と既定）は `docs/features/flow-screen/flow-screen.md` が持ち、この S2 では変えない。
- `flow-screen.md` の S1 の受入基準のうち、「「比較」と「ベンチマーク」のタブを開くと、中身の代わりに、まだ無いことを示す文を出す」と「詳細の小さなタブの「実績」と「ベンチマーク」は、まだ無いことを出す」は、この S2 の出荷で「比較」「実績」について成り立たなくなる。S2 のタスクで、`flow-screen.md` のこの 2 行を「ベンチマーク」だけの文に直し、「比較」「実績」の中身はこの文書（`flow-metrics.md`）が持つ旨を書く。同じ文書の本文にも S2 の出荷後に成り立たない記述があるので、あわせて直す（行番号は目安。引用した文で指す）。
  - 7 行目「比較・ベンチマーク・実績は、枠だけを置いて、まだ無いことを示す。」、63 行目「「比較」（中身は #1254）と「ベンチマーク」（中身は #1453）は、この区切りでは中身を持たず、まだ無いことと、後の区切りで足すことを示す文を出す。」、143 行目「「実績」（S3）と「ベンチマーク」（S4）は、まだ無いことを出す。」: 「まだ無い」を示すのは「ベンチマーク」だけにし、「比較」「実績」の中身は `flow-metrics.md` が持つ旨に直す。
  - 451 行目（やらないこと）「比較・ベンチマーク・実績の中身と、系統樹のノードのベンチマークの成績。#1254・#1453 の後の S3・S4 で行う。」: 「比較」「実績」についての「後で行う」の記述を外し、「ベンチマーク」の中身と系統樹のノードのベンチマークの成績だけを後で行うことにする（「比較」「実績」の中身は `flow-metrics.md` が持つ旨を添える）。
  - 437 行目（スライスの S3 の行）「「実績」の小さなタブと「比較」のタブの中身（#1254 の後）」: この文書の S2 で満たした旨を添える（7 節の「S3 の行は、この文書の S2 で満たす」と揃える）。対応する画面の試験（`web/src/screens/flows/flows.test.tsx`・`flowDetail.test.tsx` の「まだ無い」の確かめ）も、「ベンチマーク」だけに直す。

## やらないこと

- 要件定義まわり（下書きづくりなど）を実績で測ること（理由: 12-10 の決定。要件定義まわりはアンケート〔悪い・普通・良い・答えない の 1 回押し〕で見る。後の区切りで扱う）
- 学びの所（J6・J8）の評価と、改善の提案を学びのサイクルで自動に回すこと（理由: 12-10 の決定で範囲の外）
- main の CI の落ちを指標に入れること（理由: Linux だけで動かない等の特殊な場合が多く、フローの良し悪しを表さない。12-10 の決定）
- レビューの指摘の総数を指標にすること（理由: 12-10 の決定。指摘の多さはフローの良し悪しと結びつかない。ステップの表にも指摘の数の合計は出さない）
- 総合スコア（理由: 12-10 の決定。数値を並べるだけにする）
- 不具合の課題との紐づけ（理由: 12-10 の決定で後回し）
- ベンチマーク（同じ題材を版どうしで回す仕組み）（理由: flywheel#1453 に分けた。11-30 の決定。画面の「ベンチマーク」のタブも、この S2 では「まだ無い」のまま）
- 判断点の指示文の評価（理由: 範囲はタスクのフローだけ。判断点の run の費用も数えない）
- ワークスペース（エージェント）をまたいだ比較（理由: ストアはワークスペースごとで、12-10 の見せ方も 1 つのエージェントの画面の中のタブ）
- 同じ程度のタスクどうしを揃える補正（大きさ・種類での揃え）（理由: 12-10 で決まっておらず、数値を並べるだけの方針。絞り込みはリポジトリ・期間・フローの名前だけにする）
- オーナーの完了確認での差し戻しを、タスクの完了の差し戻しに数えること（理由: 課題の単位の記録で、どのタスクの差し戻しかを持たない。既存の `flywheel metrics` の差し戻し率で見る）
- 物差しの設定で、表に出す指標の選び・並び順・比較から外すタスクの条件を変えられるようにすること（理由: 変えられるのは後からの直しの期間だけと決まった）
- 件数の指標の中央値（理由: 件数の指標は合計と平均で足りる）
- 画面の表の並べ替え・列の選び（理由: 行の並びは API の並び〔S1 で決めた版の並び〕で足り、表に出す指標の選び・並び順は設定にしないと決まっている〔12-10〕）
- 画面の表に、合計（`total`）・中央値（`median`）と、添える値（`unknown_cost_runs`・`open_holds`・`uncounted`）・版の混ざったタスクの件数（`mixed_version_task_count`）を出すこと（理由: CLI の比較の表と同じく平均と件数で 1 行に収める。必要なら API・`--json` で読める）
- 詳細の「実績」のタブで、いまの定義がどのバージョンかの印を出すこと（理由: 詳細の API〔`view.FlowDetailResponse`〕は版のハッシュを返さず、出すには `flow show` の出力に版のハッシュを足す変更が要る。名前でそのフローの全バージョンを並べれば、S2 の目的〔複製したフローと元の実績を見比べる〕は満たせる）
- 複製したフローの実績に、派生元の実績を合わせて出すこと（理由: 版は中身のハッシュで分かれ、名前の違うフローは別に並べる。派生元との見比べは「比較」のタブで行う）
- グラフ（折れ線・棒）で見せること（理由: 12-10 の決定は「実績の表」。数値を並べるだけの方針）
- 幅の狭い画面への対応（理由: flywheel#1827 の範囲外の決定と同じ。試作でも見ていない）
- 「比較」と「実績」のタブの絞り込みの操作（期間・リポジトリ・フロー）と、絞り込みを URL に持って読み直しでも残すこと（理由: オーナーの答え〔これまでの問いと答え 1-1〕。最小の縦切りで出し、使ってみて要ると分かってから別の課題にする。絞りたいときは CLI か API の問い合わせで読める）
- ストアの変化に合わせて、開いている「比較」「実績」の表を読み直すこと（理由: オーナーの答え〔これまでの問いと答え 1-2〕。詳細の読み取りと同じく、タブの中身が描かれたときだけ読む）

## クリティカル設計決定

> 「決めた元」の番号の読み方: [S2] の印の無い項目の「決めた元」は、この文書が main に入ったとき（S1）からある行で、その番号は S1 を下書きしたときの問いと答えの番号を指す。[S2] の印の付いた項目の「決めた元」は、S2 を下書きしたとき（課題 tom-C-89）の問いと答えの番号を指す。同じ「1-1」でも別の問いである。

### フローの版のハッシュを、定義が使うファイルの中身の全部から作る

- **採用案**: 定義の YAML と、その定義が使う指示文・出力の型・スクリプトの各ファイルについて、パス（定義のルートからのスラッシュ区切りの相対パス。システム・ワークスペースで同じ表記で、システムから落ちたものも同じ相対パス）を使い、各ファイルを「パス NUL 中身のバイト長（10 進）NUL 中身」にしてパスの昇順で連結したバイト列の sha256 を、16 進の小文字で、契約の新しい欄 `definition.content_sha256` とストアの新しい列 `contract_run.definition_content_sha256` に持つ。既存の `definition_sha256` は変えない。受入基準に固定の入力と期待値の例を 1 つ置く。
- **理由**: いまのシステムの定義のハッシュは YAML だけで、指示文だけを直した版を区別できない。評価の目的（変える前と後を比べる）は、指示文の直しを別の版として数えられないと満たせない。パスと中身を NUL と長さで区切る作りは、既存の `definitionHash`（`internal/flow/definition.go`）と同じ考え方で、テストが期待値を独立に計算できる。相対パスを出どころに依らず同じにするので、同じ中身の定義は出どころに依らず同じハッシュになる。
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

- **採用案**: 版のキーは `(flow, hash_kind, ハッシュの値)` で、出どころを入れない。システムとワークスペースの定義の両方から走らせた同じ中身の実行は 1 つの版にまとめ、`source` は、その版の実行の出どころを重ねずに並べた一覧（例: `["builtin","workspace"]`）にする。テキストの表では `builtin,workspace` のように並べる。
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

### 実績の API は、CLI の `--json` と同じ形・同じ絞り込みを返す [S2]

- **採用案**: `GET /api/v1/workspaces/{name}/flow-metrics` は、`flywheel metrics flows --json` と同じ本文（`view.FlowMetricsResponse`）を返す。問い合わせは `since`・`until`・`repo`（繰り返し可）・`flow`（繰り返し可）で、CLI の引数と同じ意味。集計の時刻はサーバーの時計。日付の形の誤り・`since` が `until` より後・`repo`／`flow` の空の値は 400・`validation_failed`。
- **理由**: 集計の規則は core が持ち（`(*Store).FlowMetrics`）、CLI と画面で同じ数値を出せる。既存の画面の API も CLI の `--json` と同じ形を返す（`goals` の口は `goal list --json` と同じ形）。空の値を止めるのは、既存の `goals` の口と同じく、絞り込みなしと読み違えないため。
- **代替案**: (a) 画面向けに、表の 1 行ずつに整えた別の形を返す — CLI と画面で形が 2 つになり、型の生成と試験が増える。(b) 空の値を無視する — 画面の不具合で空の値を送ったとき、全部のフローの実績を黙って返す。
- **影響範囲**: `internal/server`（口 1 つ）・`internal/view/cmd/gentypes`（起点の追加）・`web/src/api`。ストアを書かない読み取りだけで、外部（GitHub・Claude）に連絡しない。

### 画面の表の見出しは日本語の語にし、識別子は数え方の文で補う [S2]

- **採用案**: 「比較」と「実績」のタブの表の見出しは、日本語の語（「費用」「時間」「人の待ち」…）にする。列の並びは CLI の比較の表と同じにし、各指標の見出しに `definitions` の `numerator` を `title` として付ける。値の書き方は画面の既存の書き方（費用は `formatUsd` の `$` と小数 2 桁、時間は `formatSeconds` の「N 秒」「N 分」、`null` は「—」）に合わせ、件数の平均は小数 2 桁にする。
- **理由**: 画面のほかの表の見出しは日本語（`words.ts` の `COLUMN`）で、画面には識別子を出していない。列の並びを CLI と同じにすれば、コマンドと画面を同じ順で読み比べられる。数え方の文を添えれば、短い見出しでも何を数えたかが分かる。
- **代替案**: (a) CLI と同じ識別子（`cost`・`duration_total` …）を見出しにする — CLI・JSON と名前がそろうが、画面のほかの所と言葉が揃わない。(b) 秒・USD の 4 桁を CLI と同じ書き方で出す — 長い時間が読みにくく、画面のほかの所と揃わない。
- **影響範囲**: `web/src/screens/flows/`（表と文言）だけ。

### 画面に絞り込みの操作を置かない [S2]

- **採用案**: 「比較」と「実績」のタブに、絞り込みの操作（期間・リポジトリ・フロー）を置かない。「比較」は実績の API を問い合わせなし（全期間・絞り込みなし）で読み、「実績」は `flow=<そのフローの内部の名前>` だけで読む。絞り込みの操作は、使ってみて要ると分かってから別の課題にする。
- **理由**: オーナーの方針（最小の縦切りで出して、回しながら足す）。操作を置くと、日付の入力の部品・絞り込みを URL に持つかの決め・受入基準の追加が要り、タスクが増える。API は CLI と同じ絞り込みをすでに受けるので、後から画面の操作を足すだけで使える。
- **代替案**: (a) 期間（`since`・`until`）だけを置く — 定義を直した前後の期間だけを比べられるが、日付の入力の部品と URL の扱いの決めが要る。(b) 期間・リポジトリ・フローを全部置く — CLI と同じことが画面でできるが、作る物が最も大きく、タスクが 1 つ増える。
- **影響範囲**: `web/src/screens/flows/`（「比較」「実績」のタブ）だけ。API の問い合わせの受け方（4-1）は変えない。
- **決めた元**: これまでの問いと答え 1-1

### 実績を読み直す時機 [S2]

- **採用案**: 「比較」「実績」のタブは、タブの中身が描かれるたびに実績の API を 1 回読む（詳細の読み取りと同じ扱い）。別のタブへ移って戻ったとき・詳細で別のフローへ移ったときは読み直す（別のフローへ移ったときは、移った先のフローの名前で読む）。ストアの変化の通し番号（`live.revision`）では読み直さない。受入基準の「1 回呼ぶ」は「タブを 1 回開いたときに 1 回」の意味にする。
- **理由**: いまの画面の一覧・詳細の読み取りと同じ扱いにそろえる（`FlowsScreen.tsx`・`FlowDetailTab.tsx` は、中身が描かれたときに読み、ストアの変化では読み直さない）。戻ったときに読み直せば、別のタブにいる間に終わったタスクの実績も見える。
- **代替案**: (a) 画面を開いている間に 1 回だけ読み、タブを行き来しても前の結果を使う — 読む回数は減るが、別のフローへ移ったときの読み分けと、結果を持つ場所が要る。(b) ストアの変化の通し番号でも読み直す — 実績は最新になるが、集計は重い読み取りで、読み取りが更新の間隔より長いと読み込み中のままになるおそれがある（`FlowsScreen.tsx` の注記と同じ理由）。
- **影響範囲**: `web/src/screens/flows/`（読み取りの呼び方）と、その試験の期待値（呼んだ回数）。
- **決めた元**: これまでの問いと答え 1-2

### 「出どころ」の列の語は、定義の置き場所を言う語にする [S2]

- **採用案**: 「比較」と「実績」の表の「出どころ」の列は、API の `source` の `builtin` を「flywheel の定義」、`workspace` を「このエージェントの定義」と出し、両方で走ったバージョンは 2 つを「・」でつなぐ。一覧の札（「システム」。#1827 の決め）は変えない。
- **理由**: 「システム」は一覧の中で共通のフローに付ける札で、#1827 で「カスタムの欄にシステムの札は出さない」と決まっている。列に「システム」「カスタム」を使うと、同じ名前で共通のフローを置き換えた定義（一覧ではカスタムの行）のバージョンに「システム・カスタム」と出て、「システム」の語が札と置き場所の 2 つの意味を持つ。置き場所を言う語にすれば混ざらない。「ワークスペース」の語を画面に出さない取り決め（AC-443）にも合う。
- **代替案**: (a) 「システム」「カスタム」と出す — 一覧の札と同じ語で短いが、札の意味と混ざる。(b) API の値（`builtin`・`workspace`）をそのまま出す — 画面に識別子を出さない取り決めと揃わない。
- **影響範囲**: `web/src/screens/flows/`（列の値の書き方と `words.ts` の文言）だけ。API の `source` の値は変えない。
- **決めた元**: これまでの問いと答え 1-3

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
- S2 の API は、既存の画面の API と同じ守り（ルーティングの前の Host・Origin の検査）の下に置く読み取りの口で、新しい認証や書き込みの口を足さない。
