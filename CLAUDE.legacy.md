# flywheel - Claude Code プロジェクトコンテキスト

> 設計の正本は `docs/architecture.md`、M1 の機能仕様は `docs/features/m1-core.md`。受入基準・決定を変える必要に気付いたら、変えずに PR の説明へ「仕様への指摘」として書く。

## 開発規約

### ブランチ・コミット
- **方針**: 1チケット = 1ブランチ → PR → 必須ゲート通過後にマージ（GitHub Flow）
- **ブランチ**: `{type}/issue-{番号}-{説明}`（例: `feat/issue-7-store-init-workspace`）。必ず `origin/main` から切る
- **コミット**: Conventional Commits + 日本語の要約
  - type: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `chore`, `ci`
  - scope: `core`, `store`, `cli`, `settings`, `ci`（該当が無ければ省略）
- **PR**: squash マージ。本文に `Closes #<番号>` を書く

### push の注意（`.github/workflows/*` を含む場合）
- `.github/workflows/*` を含む push は、gh の OAuth トークンに `workflow` スコープが無いと **HTTPS の remote では拒否される**（環境依存）。拒否されたら **SSH の remote で push する**（例: `git push git@github.com:masanami/flywheel.git <ブランチ>`）。force-push などで迂回しない。
- ワークフローの実行（`gh workflow`）は `.claude/settings.json` の ask のまま。緩めない。

### モジュール構成の規約
モジュールは 1 つ（`github.com/masanami/flywheel`）。M1・M2・M3 S1・S2・M4 S1・フローの移植 S1 で置くパッケージは次のものだけ（`internal/core` とその配下は、これから置く構成の意図）。

| パッケージ | 責務 |
|---|---|
| `cmd/flywheel` | バイナリの入口。引数を解釈して `internal/cli` を呼ぶだけ |
| `internal/core` | 状態機械・承認・作業ログ・課題と不可逆操作の操作・run/cycle/lock の記録と予算評価・ストアの全状態の書き出しと再構築（`Export`/`Import`）。課題が指す仕様の文書（ワークスペースの作業ツリーのファイル）から受入基準を読むこと。下書きづくり（仕様の下書きを作る委譲）の記録・起動・終わった後の扱い・保留と回答。**公開 API はここだけ** |
| `internal/core/internal/store` | SQLite の接続・PRAGMA・スキーマ・マイグレーション |
| `internal/core/coretest` | core のテスト支援専用（実ストアのフィクスチャ生成等）。`*_test.go` からだけ import し、本番バイナリの依存に含めない（`internal/cli/depcheck_test.go` が検査） |
| `internal/cli` | コマンドの定義・JSON／テキスト出力・終了コードとエラーコードの写像・端末での本人確認 |
| `internal/view` | CLI の `--json` と API が共有する JSON の形の型（`json` タグつきの構造体。フィールドはキーの辞書順）と、core の型からの変換。JSON の形を `map[string]any` で組み立てず、ここへ置く。import してよいのは `internal/core` だけ |
| `internal/view/cmd/gentypes` | `internal/view` の型から `web/src/api/types.gen.ts` を書き出す生成専用の `main`（`go generate ./internal/view`）。`internal/view` と標準ライブラリだけを import し、テストは生成物との差の検査。本番のバイナリに含めない |
| `internal/adapters/github` | `gh` の起動と応答の正規化（GitHub Issue の取得・作成・完了コメント・クローズ、ブランチ・PR・PR のチェックと `mergeable`・`merge_commit_sha`・固定したコミットの差分・2 つのコミットの比較〔compare〕の取得、承認した head＝固定したコミットのチェックの取得〔`GetCommitChecks`。チェック〔check runs と commit statuses〕が 0 件なら空の一覧をエラー無しで返し、取得に失敗したら〔片方だけの失敗を含む〕エラーを返して空の一覧を成功として返さない〕）。書き込みは S3b の Issue の作成・完了コメント・クローズに限る（PR の反映は委譲先が行う）。core の IF（`internal/core/upstream.go`）だけに依存し、取り込みの規則・CI の完了の判定規則・マージの可否の判定・「既定ブランチの取り込みだけか」の判定は持たない。ストアを import しない |
| `internal/adapters/git` | スロットの作業ツリーの検査と `git worktree add` の払い出し（`git` の起動）。下書きづくりの前後の確かめに使う、元のクローンの変わっているパス（追跡していないファイルを含む）の読み取り（`SlotGit.ChangedPaths`。fetch せず、作業ツリーを変えない。比べるのは core）も担う。core のスロットの IF（`internal/core/slot_git.go` の `SlotGit`）だけに依存し、割り当ての規則・origin の正規化は持たない。J5 が PR の head を読む一時の worktree の作成と削除も担う（core の IF は `internal/core/judgment_j5_head.go` の `HeadWorktreeGit`）。worktree のスロットの先頭の切り替え（`SwitchTree`。強制せず、fetch しない。切り替える先と可否は core が決める）も担う。ワークスペースの Git の検査（作業ツリーか・除外か・差の有無・detached HEAD や rebase・merge の途中でないか）と、パス指定のコミット（`git add -- <パス>` の後に `git commit --only -- <パス>`。push なし・`add -A` なし）も担い、core の IF（`internal/core/workspace_git.go` の `WorkspaceGit`）だけに依存する。ストアを import しない。ベンチマークの試行の題材のリポジトリを新しく作る口（core の IF は `core.BenchmarkRepoGit`。remote を登録せず、起点のコミット 1 つだけを浅く fetch する）と、その判定へ渡す差分を取る口（`core.BenchmarkPatchGit`。2 つのコミットの間だけを比べる）も担う。`GIT_DIR`・`GIT_WORK_TREE` を明示し、`clone` をしない。`fetch` をしてよいのは、この口と、J5 が head を取り出す口（`FetchHead`。origin から head の 1 コミットだけを一時の ref `refs/flywheel/j5-heads/` へ取る。どの PR をいつ取るかは core が決め、`ListHeadRefs`・`DeleteHeadRef` で後始末する）と、サイクルの始めに手元の元のクローン〔worktree のスロットの宣言の base〕を進める口（`BaseCloneSync` の実装 `FetchOrigin`・`CountBehind`・`FastForward`。origin の ref を取り、`merge --ff-only` だけで既定ブランチを進める。進めてよいか〔未コミットの変更・既定ブランチ以外なら進めない〕は core が決める）だけで、他の口は fetch しない |
| `internal/adapters/codex` | Codex App Server の標準入出力接続・セッションとターン・使用量と概算単価・道具を使う前のフックの載せ方と信頼済みの指定（確認用の app-server で `hooks/list` を読む）。標準ライブラリと既存 jsonschema/v6（出力の検証）のみ。invoker と flow/engine が共用し、core やストアの規則は持たない |
| `internal/flow` | claude-harness の runtime から写した、システムのフローの入口（`flywheel flow start\|status\|resume\|approve\|cancel` の本体・内部の入口 `__run-detached` と、Codex のステップの子のフックが呼ぶ `__codex-fence`〔`flywheel flow __codex-fence`。ストアを開かず、委譲の子の環境からも動く〕・契約〔版 1〕の JSON の出力・プラグインの場所と版〔4.9.0 以上 6.0.0 未満〕の確かめ）。直下は下の 4 つだけを import する。写した元と、写した後に変えた点は `internal/flow/README.md` |
| `internal/flow/workflow` | フローの定義（YAML）の読み取りと検査（`models` の変数と `$models.<名前>` の検査、`efforts` の変数〔値は 5 つのうちのどれか〕と、`llm` のステップの `effort` が指す `$efforts.<名前>` の検査を含む）と、サブエージェントの定義（frontmatter つき Markdown）の読み取り・確かめ、指示文の `@名前` の拾い方、`claude --agents` の値づくり。標準ライブラリ・`gopkg.in/yaml.v3`・`github.com/santhosh-tekuri/jsonschema/v6` だけを import する |
| `internal/flow/runstate` | 実行の記録の型・畳み込み・書き足しと排他（`.flywheel/flow/runs/<実行の識別>/` の追記ファイルが正本）。標準ライブラリだけを import する |
| `internal/flow/engine` | ステップの実行・待ち・中断の回収・`read_only` の `llm` ステップの前後の作業ツリーの状態の比較（`git`）・Codex のステップの子に掛ける柵の判定（シェルの構文解析器 `mvdan.cc/sh/v3/syntax` でコマンドを読む）（`claude`・`git`・`gh`・`bash`・`ps`・`pgrep`・`claude-harness-run` の起動）。`internal/flow/workflow`・`internal/flow/runstate`・標準ライブラリ・`github.com/santhosh-tekuri/jsonschema/v6`・`mvdan.cc/sh/v3/syntax` だけを import する |
| `internal/flow/assets` | 埋め込む資材（定義・指示文・型・つなぎのスクリプト・サブエージェントの定義）と、`.flywheel/flow/runtime/<版>/` への展開・ハッシュ照合。標準ライブラリだけを import する |
| `internal/server` | `flywheel serve` の HTTP サーバ（server・API・Host と Origin の検査・UI の配信・試作の配信〔`/prototypes/…`。応答に隔離のヘッダを付ける。置き場の解決は core〕）。`127.0.0.1` だけに bind する。core の公開 API だけを呼び（`internal/adapters/github` は下の import の向きの節の範囲だけ）、ストアのパッケージ・`internal/cli`・`internal/invoker` を import しない。自身の状態をストアの外に持たない（メモリ上の CSRF の値・challenge・セッションと、上流の取得の短時間の保持〔PR のチェック・取り込めるものの Issue の一覧〕を除く。もう 1 つの例外は、対話の欄の動いている Claude Code のプロセスと、その入出力の管と、休ませるための時計と、そのプロセスに `flywheel` のコマンドを見せるための一時のディレクトリ〔プロセスごとに作り、サーバの実行ファイルへのシンボリックリンクを置いて `PATH` の先頭に入れ、プロセスが終わったら消す〕だけ〔返事の進み・道具の一覧・確認はストアへ書く〕）。対話の実行は core の IF（`ChatConversationInvoker`）で受け取る |
| `web` | UI のソース（Vite・React・TypeScript・Vitest・Biome）。npm の依存はここだけに置き、ロックファイルで固定する。ビルド成果物は `internal/server/dist/ui`（git の追跡外）へ出て `go:embed` でバイナリへ入る。Node が無くても `go build` は通る（最小の `index.html` を返す） |
| `internal/invoker` | ベンチマークの判定のコンテナの `docker` のコマンドの起動（core の IF は `internal/core/benchmark_judge.go` の `BenchmarkContainers`。イメージ・条件・通過の決め方は core）と、`claude` の起動（判断の呼び出し〔`InvokeJudgment`〕・委譲〔`InvokeDelegation`〕・対話の欄の会話〔会話ごとに起動したまま続ける。新しい会話か続きで起動し、発言を送る・確認へ答える・止める。入力も出力も `stream-json` で、出力を 1 行ずつ読んで途中の分を渡す。会話の全文は Claude Code のセッションのファイルから読む。指示文は `prompts/chat.md`〕）・`form: plugin` の委譲では J3 を呼ばない（呼ぶかは core が決め、invoker は J3 の出力の区画へタスクの文面をそのまま差し込む）。`form: cli` の接続ツールの契約のコマンドの起動（`Start`・`Status`・`Resume`・`Cancel`。宣言の引数の配列をシェルを介さず起動し、標準出力の JSON を正規化するだけ。状態の振り分け・費用の重複排除は core）・結果の判別・費用の抽出（生の値）・出力の保存。判断の呼び出しの作業ディレクトリは core が渡す `WorkDir`（空ならワークスペース。J5 だけが PR の head の一時の worktree を渡す）で、core が決めた `AddDirs`・`SettingSources` は引数へ写すだけにする。委譲の標準入力は、埋め込んだ固定の節の雛形を差し込んで組み立てる（`BuildDelegationStdin`）。判断点の指示文と J3 ブリーフの固定の節の雛形は `internal/invoker/prompts/` に置き `embed` でバイナリへ埋め込む（`Instructions`・`BriefFixedSections`）。分量の上限検査（`CheckPromptSizes`）・禁止語の生成と照合（`ForbiddenTerms`・`FindForbiddenTerms`。生成元は core・cli の定義を引数で受け取る純粋関数）もここに置く。枠超過の判定規則（`IsRateLimited`）は `internal/core` に置き、invoker は抽出した自由記述をそのまま渡すだけ。core の判断の呼び出し IF（`internal/core/judgment.go` の `JudgmentInvoker`）・委譲の起動 IF（`internal/core/delegate.go` の `DelegationInvoker`）・契約のコマンドの起動 IF（`internal/core/contract_delegate.go` の `ContractClient`）・対話の実行 IF（`internal/core/chat_conversation.go` の `ChatConversationInvoker`）だけに依存し、対象の選び方・予算の評価・課題への写像といった規則は持たない。ストアを import しない |

- **CLI は core の公開 API だけを呼ぶ**。遷移の可否・承認の成立条件・作業ログの記録を `internal/cli` に書かない。
- **adapter・invoker の import の向き**: `internal/cli` が `internal/adapters/github`・`internal/adapters/git`・`internal/invoker` を import してよいのは、それぞれを組み立てて core へ渡すこと（`New`・`NewLauncherWithLookPath`。invoker は後者のみ）と、起動不能のエラー（`ErrGHNotFound`・`invoker.ErrClaudeNotFound`）を CLI のエラーコードへ写すことだけ。`internal/server` が `internal/adapters/github` を import してよいのは、`waiting_external` と承認の要約（①）と完了確認（②）の release の head・比較のために組み立てて core（同時に承認する release の判定 `DecideCompletionReleases`）へ渡すこと、状況の API の取り込めるもの（`ingestable=true` の問い合わせ）のために上流の Issue を読む口（`UpstreamIssueSource`）を組み立てて core へ渡すこと（その一覧を短時間保持する鍵に、`gh` の認証の印〔`AuthIdentity`〕を読むことを含む。flywheel#1471。取り込みの口 `POST …/ingest` も、同じ口を要求ごとに組み立てて core の取り込みへ渡す。`gh` が無いときは上流を読めない誤りにする）、`ErrGHNotFound` の扱いだけ。`internal/core` は `internal/adapters`・`internal/invoker`・`internal/server` のいずれも import しない（`internal/cli/depcheck_test.go` が `go list` の依存関係で検査する）。
- **`internal/flow` の import の向き**: `internal/flow/` の配下は、`internal/core`・ストアのパッケージ・`internal/invoker`・`internal/server`・`internal/view`・`internal/adapters/*`・`internal/cli` を import しない（配下どうしは `workflow`・`runstate` ← `engine` ← 直下、`assets` ← 直下の向きだけ）。`internal/core`・`internal/invoker`・`internal/server`・`internal/view` は `internal/flow` を import しない。`internal/flow` を import してよいのは `internal/cli` だけで、`flow` コマンドの定義と、自分の実行ファイルのパスを core へ渡すこと（core が契約のコマンドの引数を組み立てる）だけを行う。外部のパッケージとの向きと依存の上限は `internal/cli/depcheck_test.go`・`depcheck_view_test.go` が `go list` の依存関係で検査する（`internal/flow/` 配下どうしの向きは試験で固定していない）。
- **`internal/view` の import の向き**: `internal/view` は `internal/core` だけを import する（ストアのパッケージ・`internal/cli`・`internal/server`・adapter・invoker は不可）。`internal/core` は `internal/view`・`internal/server` を import しない。`internal/server` は `internal/cli` を import しない（`serve` のために cli→server の向きがあり循環する。共有の型を view に置くのはこのため）。いずれも `internal/cli/depcheck_view_test.go` が `go list` の依存関係で検査する。
- **ストアを開くのは core だけ**。ストアのパッケージを import できるのは `internal/core` の配下だけ（Go の internal 規則で強制し、`go list` の依存関係でも検査する）。`internal/invoker`・`internal/adapters/*` もストアを import しない。
- **本番の依存の上限**: 標準ライブラリ・`modernc.org/sqlite`・`golang.org/x/term`・`gopkg.in/yaml.v3`・`github.com/santhosh-tekuri/jsonschema/v6`・`mvdan.cc/sh/v3`（`syntax` パッケージだけ）の 6 つに限る（引数の解析も標準ライブラリ。`yaml.v3` は `internal/flow/workflow`、`jsonschema/v6` は `internal/flow/workflow`・`internal/flow/engine`・`internal/adapters/codex`、`mvdan.cc/sh/v3/syntax` は `internal/flow/engine` の柵が使う）。テスト専用の依存（疑似端末のライブラリなど）は可。
- **動作環境は macOS と Linux**（Windows は対象外）。受入基準は両方で成り立たせる。OS 依存でテストをスキップせざるを得ないときは、その事実と理由を PR の説明に書く。
- `Makefile` は macOS の GNU Make 3.81 でも動く書き方を保つ（bash 拡張構文・GNU Make 4 以降専用の機能を使わない）。

### 新規ファイルの置き場
- 状態・遷移・承認の規則は `internal/core`、SQL とマイグレーションは `internal/core/internal/store`、表示と引数は `internal/cli`、GitHub からの取得と、S3b が本体で管理する Issue の作成・完了コメント・クローズは `internal/adapters/github`、スロットの作業ツリーの検査・払い出しは `internal/adapters/git`、`claude` の起動は `internal/invoker`、HTTP の待ち受けと API は `internal/server`、システムのフローの定義の読み取り・記録・実行・資材は `internal/flow` の配下。上の表のパッケージ以外を新設しない（M1・M2・M3 S1・S2・M4 S1・フローの移植 S1 の範囲）。

> #1456 の依存の補足: invoker と flow/engine は Codex の接続に限って internal/adapters/codex を import してよい。core への逆依存・ストアへの依存は禁止のまま。

## テスト方針

- 仕様書・設計書・用語集・README の Markdown を直接読み、章立て・文言・表とコードの一致を検査するテストは置かない。公開 CLI/API の契約や正常・異常時の振る舞いは仕様書の記述形式から独立したテストで確認する。実行時に使う指示文・設定・フロー資材や、製品自体が文書を読み取る機能のテストは対象外。
- Go 標準の `testing`。core のテストは**実ストア**（`t.TempDir()` の SQLite）で行う
- 試験で時計の時間（眠る時間・経過時間の比較・時間の比）に頼って順番・速さを判定しない。待ち合わせ（印のファイル・チャネル等）か手数の数えで見る。時間の比は FLYWHEEL_TEST_TIMING=1 のときだけ測る
- Mock対象: なし（端末の有無は、疑似端末を割り当てた子プロセス／標準入力をパイプにした子プロセスとして CLI を起動して作る）
- Mockしない: ストア（SQLite）。core のテストでストアをモック・フェイクに差し替えない

## 品質方針

```
タスクの PR の入口は make gate-pr（claude-harness の宣言 .claude-harness/quality-gate.json が呼ぶ。本体は scripts/gate-pr.sh）。
宛先が統合ブランチ（integration/…）なら軽い検査: gofmt・vet・golangci-lint・build は全体、go test -race -count=1 は PR の宛先との
merge-base からの差分があるパッケージとその逆依存だけ（Go の差分が無ければ飛ばし、go.mod・go.sum・Makefile・.golangci.yml・scripts/gate-pr.sh・.claude-harness/ の宣言の差分があれば全部）、
UI のゲートと make e2e は web/ の差分があるときだけ。宛先は、フローの品質ゲートのステップが渡す値（環境変数 HARNESS_PR_BASE。PR を作る前に回るため）→ 開いた PR → ブランチの上流の順に読む。宛先が main・判定できないときはフルの make gate（手元で FLYWHEEL_GATE_PR_LIGHT=1 か ~/.config/flywheel-dev/gate-pr-light があれば、作業者を並べて負荷が高い間だけ main 宛ても軽い検査にする。拾えないものは main で手動で回すフルの CI で拾う）。
軽い検査で拾えないもの（差分の外のパッケージのテストが読むファイル・Go の差分が無い変更・web/ の差分が無いときの E2E）は、フルの検査で拾う。
統合ブランチを main へ上げる前に sh scripts/gate-pr.sh --promotion で origin/main からの累積差分を検査する（.claude-harness/promotion-gate.json）。DB 移行、依存・ビルド設定の変更、Go ファイルの削除、比較先や影響範囲が不明な場合はフルの make gate（make check の後に make e2e）を回す。検査を通らなければ上げない。承認した先頭が検査済みの先頭と異なれば入れない。ワークスペースの定義で検査のステップを省くことはできる。make check は UI の lint（Biome）・テスト（Vitest）・ビルドを先に実行し、続けて次の 5 つを順に実行し、1 つでも失敗すれば非 0 で終わる。
CI（ubuntu-latest だけ。macOS はローカルの make check で確かめる）は PR の push では走らず、main への push（マージの後）と手動の起動（`workflow_dispatch`）だけで走る。main の保護の必須チェックは置かない。
main への push は軽い範囲（make check-light＝make check から Go の全試験 make test を除いたもの・make e2e・make e2e-real）。フル（make check・make e2e・make e2e-real）は手動の起動の既定（gh workflow run ci.yml --ref <ブランチ>。軽い範囲は -f scope=light）。
軽い run は PR の作業ブランチで起動せず、同じコミットを指す別のブランチで起動する（linux-ci は作業ブランチの先頭の手動の run を範囲を見ずに使うので、Go の試験なしの run が Linux の確認の成功になる）。
フルの Go の全試験は、ジョブ go-test-part が 8 台（internal/core を 3 台・internal/cli と internal/flow を 2 台ずつ・ほかを 1 台。scripts/go-test-shard.sh）に分けて回し、名前 go-test のジョブがまとめる（落ちた試験は落ちた台のログを見る）。
リリースの準備（release.yml）は、対象のコミットでフルが成功している（ジョブ go-test が success の run がある）ことが条件。フルが落ちたときの原因のマージの絞り方は docs/ci-full-run.md。
Linux だけで壊れうる変更（画面の見た目・疑似端末・子のプロセス・シグナル・時間）は、システムの impl 系フローの `linux-ci` ステップが、レビュー待ちの前に PR の先頭で CI を手動起動して結果を記録に残す（規則は `internal/flow/README.md`。宛先の `.claude-harness/linux-ci.json` で上書き）。
出力の型の実物の確かめは make schema-real（claude・Codex の認証と費用が要るので、make check・make gate には入れない）。出力の型（core の OutputSchemas() とフローの schemas/）・
判断点の指示文・型を渡す口（internal/invoker・internal/flow/engine の型の写し方と internal/adapters/codex の schema.go）を変えた PR と、claude の CLI の版を上げたときに回す。
claude-harness の ticket の流れが CI を待たないよう、.claude-harness/ci.json で after-merge を宣言している（{"trigger": "after-merge"}）。

1. 整形      gofmt -l .                              出力が空
2. 静的検査  go vet ./...                            終了コード 0
3. lint      golangci-lint run                       終了コード 0（設定は .golangci.yml。
             インストール済みの版が Makefile の GOLANGCI_LINT_VERSION と一致しなければ失敗）
4. テスト    go test -race -timeout 40m ./...        終了コード 0
5. ビルド    CGO_ENABLED=0 go build ./cmd/flywheel   終了コード 0（成果物は build/flywheel）
```

## よく使うコマンド

```bash
make check                          # 下の 5 つのゲート（ブラウザの試験は含まない）
make schema-real                    # 出力の型を本物の claude・Codex の API に通す（認証と費用が要る。回す条件は品質方針）
make e2e                            # ブラウザの試験（Playwright）。初回は cd web && npx playwright install chromium（落とせなければ PLAYWRIGHT_CHANNEL=chrome）。無いと手順を示して失敗する
make gate-pr                        # タスクの PR の前に必ず通す（宛先が統合ブランチなら軽い検査、ほかは make gate）
make gate-pr-rerun                  # gate-pr の回し直し。同じ中身に対して前に通った分を飛ばす（軽い検査だけ。無ければ全部）
make gate                           # フルのゲート（make check の後に make e2e。main へ上げる前にシステムの merge-to-default が回す）
make test                           # ゲートを個別に実行（fmt-check / vet / lint / test / build）
make print-golangci-lint-version    # 固定している golangci-lint の版を表示
go test -race ./internal/core/...   # パッケージを絞ってテスト
```

> このファイルは 200 行未満に保つ。肥大したらセッション内 `/doctor`（Claude Code v2.1.206 以降）の trim 提案に従い、コードベースから導ける内容（ディレクトリ構成・依存一覧・アーキテクチャ概要）を削る。
