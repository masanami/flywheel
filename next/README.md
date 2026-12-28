# Flywheel 刷新版

仕事を任せて離れ、戻ったときに成果と必要な判断が分かる、ローカルで動く開発の管理役。

## 始める

Go（go.mod の版）、Node、Git が要る。画面の依存は `../web` の lockfile を共有し、`../web/node_modules` が無ければ `npm ci` で入れる。

```sh
make build
build/flywheel serve --dir <保存先> --repo <Git リポジトリの絶対パス> --port 0
```

標準出力に 1 行だけ出る URL を開く。`#` より後ろは接続の鍵なので、人に渡さない。

- 保存先は必ず指定する。空か、まだ無いディレクトリなら新しく作り、刷新版の保存先なら続きから開く。それ以外は何も変えずに断る。
- 実際の AI には、ログイン済みの Claude Code（`claude`）と Codex（`codex`）を使う。既定の方法は開発が Claude Code、レビューが Codex。別の場所の実行ファイルは `--claude` と `--codex` で指定する。
- `--demo` は AI の代わりに決まった動きの代役を使う。題材は `limit.py` の境界値だけ。通常の保存先とは混ぜられない。依頼の本文に `[[手戻り]]` `[[待機]]` `[[未確認]]` `[[質問]]` `[[保護]]` `[[今直す]]` `[[後で直す]]` `[[判断不能]]` `[[見解の相違]]` `[[軽微な違反]]` `[[権限の相違]]` `[[残存リスク]]` と書くと、流れの違いを試せる。相談では `[[確認]]` `[[待機]]` `[[曖昧]]` `[[頼まれていない]]` `[[着手宣言]]`、調査の依頼では `[[待機]]` `[[調査失敗]]` が使える。
- レビューの指摘を今回直すかは SV が決め、後で直すものは候補として残る（[レビューの指摘の扱い](docs/features/findings.md)）。
- 通知の順番や状態遷移の危険が大きい課題では、SV が性質テストやモデル検査を加える。今ある保存先では、開発方法に `verify: sv` を足すと次の実行から効く。代役の印 `[[性質テスト]]` `[[性質の破れ]]` `[[実施不能]]` も、足した後に使える（[検証を加える](docs/features/verification.md)）。
- 直す回数の上限に達しても軽い指摘が残ったときは、残存リスクを受け入れて完了できる（[残存リスクの受け入れ](docs/features/residual-risk.md)）。
- SV の自動提案は、判断の画面か設定で休止でき、未回答の上限（初期値 5 件）を変えられる。判断待ちはブラウザの通知でも受け取れる（[自動提案と通知](docs/features/proposals.md)）。代役の印は `[[解決済み]]` `[[重複]]` `[[観察で足りる]]` `[[根拠不足]]` `[[保留中に解決]]` `[[提案を多く]]`。
- 相談は会話ごとに続けられる。応答の後 30 分で休止し、次の発言で再開する（[会話の動き](docs/features/chat.md)）。
- 相談と同じ入力欄で「仕事の依頼」を選ぶと、開発・調査・決定事項の文書化を頼め、結果がその会話に返る。相談だけでは何も始まらない（[会話からの依頼](docs/features/orders.md)）。
- 改善の画面のベンチマークで、終わった課題を題材に、開発方法の版を同じ条件で比べられる。記録が揃えば、指定の無い課題の開発方法を SV に選ばせることもできる。改善の相談で示された変更案は、採用するまで反映されない（[ベンチマーク・方法の選択・改善](docs/features/benchmarks.md)）。代役の印は `[[方法で差]]` `[[評価不能]]` `[[選べない]]` `[[候補外]]`、改善の相談では `[[変更案 methods/demo/develop.md]]` `[[整理案 methods/demo-quick]]`。
- 実行枠は PC の中で共有する。置き場は `--fleet` で変えられる（試験モードの既定は保存先の中）。

元のリポジトリは読むだけで、成果は `<保存先>/mirror.git` に残る。手元で見るコマンドは、仕事の画面の「開始版からの差分」にある。反映と公開は利用者が行う。

同じ操作は CLI からもできる: `build/flywheel state --dir <保存先>`、`build/flywheel do --dir <保存先> '{"action":"pause"}'`。

## 構成

| 場所 | 責務 |
|---|---|
| `internal/domain` | 型と業務規則。与えられた事実だけで判断する |
| `internal/work` | 利用者の操作を記録に変える |
| `internal/engine` | 記録された状態から次の一手を決め、起動・取り込み・検証・照合・出荷候補を進める |
| `internal/attempt` `resource` `isolate` | 切り離したプロセス、PC で共有する枠、書き込み先と通信の制限 |
| `internal/talk` | 会話ごとにハーネスを起動したまま続け、休止と再開を受け持つ |
| `internal/harness` `gitx` `store` | Claude Code・Codex・代役、Git、SQLite との接続 |
| `internal/method` | 開発方法。`<保存先>/methods/` の YAML と Markdown を読み、内容から版を決める |
| `internal/view` `server`、`ui` | 集計、API、画面 |
| `internal/modelcheck` | 状態モデルの探索と、実装との照合。試験だけが使う |
| `internal/e2e` | ビルドした実物を動かす試験と、その環境・模擬AI。独立した受入テストからも使える |

## 確かめる

- `make arch`: 依存の方向（数秒）
- `go test ./internal/harness -run '^TestCodexSequences$' -v`: Codex の会話の知らせの順番や重複を変えても守る性質（数秒。[範囲と再現の方法](docs/features/chat.md#知らせの順番を変えて確かめる)）
- `make model`: 枠・着手・起動・完了の状態遷移を、広い範囲の操作の順序で確かめる（5〜11 分。小さな範囲は `make unit` に含む。[範囲と再現の方法](docs/features/model-check.md)）
- `CODEX_RECORD=<絶対パス> go test ./internal/harness -run '^TestCodexRecord$'`: 実際の codex-cli を手元の模擬モデルにつなぎ、知らせの並びを記録する（[結果と取り方](docs/features/codex-notifications.md)）
- `make check`: 整形・静的検査・全部の試験。`internal/e2e` はビルドした実物を一時ディレクトリで起動し、実際の AI は呼ばない
- 受入テストを別に書くときは、ビルド・一時環境・起動・模擬AIを `internal/e2e` から使える（[受入テストで試験環境を再利用する](docs/acceptance-tests.md)）。書き方の見本は `go test -count=1 ./internal/e2e/example -v`（数秒とビルドの時間）
