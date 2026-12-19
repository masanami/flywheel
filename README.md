# flywheel

AI 駆動開発のためのシステム。課題の取り込み・計画・実作業の委譲・検証・学習のサイクルを、**システムが進行し、判断が要る箇所でだけ選択した AI を呼ぶ**形で回す。

[claude-flywheel](https://github.com/masanami/claude-flywheel)（Claude Code プラグイン）と [claude-flywheel-board](https://github.com/masanami/claude-flywheel-board)（UI）の後継となる統合システムである。

## コンセプト: AI が仕事を推し進める

名前のとおり、flywheel（はずみ車）は、一度回せば回り続けるものを目指す。**AI が仕事を駆動し、人が手を止めていても仕事が進み続ける**ことがコンセプトである。

- **仕事のほうから人に来る**。人が進み具合を取りに行かなくても、エージェントが自分で進め、判断が要るものを推奨と一緒に持ってくる。
- **問いで止まらない**。人の答えを待つのは、その課題だけにする。ほかの仕事は進め続ける。
- **聞くことを絞る**。答えが決まっているものや、元に戻せて影響の小さいものは、聞かずに進めて後から知らせる。どこまで任せるかは、設定で選ぶ。
- **人の判断を軽くする**。問いは、何か・なぜ要るか・いまどうなっているかと推奨を添えて、一言で答えられる形で出す。

優先は自走 → 速さ → 費用の順で、品質の水準はどのフローで進めるかで決める。

### 人に残るボトルネックを解消する 3 つの役割

AI が仕事を推し進めるほど、仕事の量と速さを決めるのは人の認知と判断になる。flywheel は、人に残るボトルネックを次の 3 つの役割でなるべく解消する。

1. **AI の仕事の可視化**: AI がしている仕事を、人が見て分かるようにする。人がシステムに責任を負うために要る認知を助ける。いまの中心はこの役割である。
2. **ワークフローを育てる**: ワークフロー（モデル・プロンプトを含む）をカスタマイズし、評価して業務に合ったものに育て、適切に選べるようにする。
3. **人を成長させる**: 業務知識・技術知識・仕事の進め方を、仕事を通して人へ教える（構想）。

方針の詳細は [docs/product-vision.md](docs/product-vision.md) にある。

### 画面は可視化のためにある（役割 1）

画面は、いまの課題の状況を可視化するためにある。ボタンは、対話の欄から入力する手間を省くためのものにすぎない。人が見ても意味の薄い情報や、AI に聞いたほうが早い情報は画面に出さない。

## 状態

**M5〔移行と切り替え〕の途中**。M1〜M4.5 は出荷済み。既存ワークスペースを新しい Flywheel へ移行し、システムの開発フローで利用を再開する段階（M5 S3）にある。

- 既定の開発主体は Claude Code。Codex 対応の簡略フローも利用できる。旧 2 repo は移行・アーカイブまで保守モードで残す。
- 配布版が用意されるまではソースからのビルドと手動更新を基本とする。配布・導入・更新の簡便化は [#1465](https://github.com/masanami/flywheel/issues/1465) で進める。

段階計画は [docs/architecture.md](docs/architecture.md) の §17 にある。

## インストール・初期設定

現在はソースから Web UI を含む単一の実行バイナリをビルドして利用する。Go・Node.js は Flywheel のビルド時に必要で、ビルド済み Flywheel バイナリ自体の起動には不要。macOS / Linux を想定している。利用する端末ごとに認証とワークスペースの設定を行う。

### 1. 前提ソフトウェア

- Git、Make、Go（[`go.mod`](go.mod) に指定された版）、Node.js 22.18.0 以上と npm。
- [GitHub CLI](https://cli.github.com/)（`gh auth login` で利用対象のリポジトリにアクセスできるようにする）。
- Claude 主体・Claude の別系統レビューには Claude Code（ログイン済み）。また、システムのフローの機械処理には [claude-harness](https://github.com/masanami/claude-harness#インストール) プラグイン。システムの開発フローは claude-harness 4.9.0 以上 6.0.0 未満に対応し、`claude-harness-run` が PATH に必要。プラグインとランチャーは claude-harness の README に従って導入する。
- Codex CLI は Codex 主体または別系統のレビューを利用する場合に導入・ログインする。Codex 主体は App Server の stdio 接続（0.172.0 で確認）を使う。claude-harness の機械的な品質ゲート・CI スクリプトへの依存は現時点では残るが、Codex の簡略フローでは Claude の推論・スキルを呼ばない。

```sh
git --version
go version
node --version
npm --version
gh auth status
claude --version
claude-harness-run --plugin-root
```

Git のコミット作成用に利用者名・メールアドレスも設定しておく。Claude Code のツール許可は各利用者の設定に従う。

### 2. Flywheel のインストール

#### ビルド済み配布版を使う場合

GitHub Releases に公開済みの安定版がある場合は、Flywheel 本体の clone・Go・Node.js なしで導入できる。対応する配布物は macOS / Linux の arm64 / amd64。GitHub CLI と必要な実行時の接続ツールは別途用意する。

```sh
installer="$(mktemp -d)" && gh release download --repo github.com/masanami/flywheel --pattern install-flywheel.sh --dir "$installer" && sh "$installer/install-flywheel.sh"
```

インストール先は既定で `~/.local/bin/flywheel`。既存のファイルを上書きしない。特定の配布版はインストーラーの `--version vX.Y.Z`、別の場所は `--bin-dir <dir>` で指定できる。配布物の SHA-256 とコミットを照合してから配置する。公開済み配布版がなければ次のソースビルド手順を使う。

#### ソースからビルドする場合

Flywheel 本体の clone は運用ワークスペースとは別のディレクトリに置く。

```sh
git clone https://github.com/masanami/flywheel.git
cd flywheel
make ui-build
make build
mkdir -p ~/.local/bin
install -m 0755 build/flywheel ~/.local/bin/flywheel
```

`~/.local/bin` が PATH に含まれていなければ、利用しているシェルの設定に追加する。

```sh
export PATH="$HOME/.local/bin:$PATH"
flywheel version
```

同じ OS・CPU アーキテクチャ用にビルドしたバイナリを別端末へコピーすることもできる。その場合、Flywheel 本体の clone、Go、Node.js は実行端末に不要だが、上記の実行時の接続ツールと対象リポジトリの開発・検査に必要なツールは導入する。

### 3. ワークスペースを用意する

ワークスペースはエージェントごとに分ける。新規作成時の推奨先は `~/Flywheel/workspaces/<名前>`。既存用途のディレクトリと衝突する場合は、別の場所を選ぶ。既存のワークスペースの Git リポジトリがあれば同じ履歴・リモートを保持した作業ツリーを用意し、新規リポジトリとして作り直さない。

以下は新規ワークスペース `Example` の例（既存の作業ディレクトリに対して `git init` を行う必要はない）。

```sh
workspace="$HOME/Flywheel/workspaces/Example"
mkdir -p "$workspace"
git -C "$workspace" init
flywheel init --workspace "$workspace"
mkdir -p "$workspace/positions" "$workspace/memory" "$workspace/.flywheel/repos"
```

`init` は `.flywheel/flywheel.db`、未作成の `.flywheel/.gitignore` と Claude Code の設定を用意する。既にある設定は上書きしない。既存ストアを開く際は新しいスキーマへ移行されることがあるため、既存環境の移行は先にバックアップする。

次のファイルをワークスペースに用意する。

初期化だけではエージェントの役割や取り込み元・委譲先は設定されない。

| ファイル | 内容 |
|---|---|
| `CLAUDE.md` | エージェントとの対話で適用するプロジェクトの規約 |
| `positions/main.md` | エージェントの守備範囲・判断方針・優先度 |
| `memory/` | 継続利用するドメイン記憶 |
| `.flywheel/agent.json` | ポジション・記憶・予算等の設定 |
| `.flywheel/sources.json` | GitHub Issue の取り込み元 |
| `.flywheel/connectors.json` | 開発対象リポジトリ、作業ツリーの払い出し、使用するフロー |
| `.flywheel/quality-gates.yaml` | 対象リポジトリの品質検査（後述） |

新規ワークスペースで1つの対象リポジトリを管理する最小の設定例を示す。以下の `example/app` は実際の GitHub リポジトリ名に置き換え、既定ブランチと検査コマンドも対象に合わせる。ポジションの文書をまず作成し、対象の clone をワークスペースの中に用意する。

```sh
git clone https://github.com/example/app.git "$workspace/.flywheel/repos/app"
```

`.flywheel/agent.json`:

```json
{
  "version": 1,
  "position_file": "positions/main.md",
  "memory_dir": "memory"
}
```

`.flywheel/sources.json`（自分に割り当てられた Issue を対象にする例）:

```json
{
  "version": 1,
  "sources": [
    {
      "id": "app-issues",
      "type": "github-issue",
      "repos": ["example/app"],
      "assignee_policy": "self-only"
    }
  ]
}
```

`.flywheel/connectors.json`:

```json
{
  "version": 1,
  "connectors": [
    {
      "id": "flywheel-flow",
      "form": "flow",
      "permission_mode": "default",
      "operations": [
        {"id": "impl", "flow": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
        {"id": "impl-heavy", "flow": "impl-heavy", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
      ],
      "required_facts": {"self_review": ["complete"]}
    }
  ],
  "repos": [
    {
      "name": "app",
      "remote": "example/app",
      "default_branch": "main",
      "connector": "flywheel-flow",
      "slots": {"provider": "worktree", "base": ".flywheel/repos/app", "count": 1}
    }
  ]
}
```

この例のとおりに始めると、標準の実装（`impl`）と重い実装（`impl-heavy`）の両方が選ばれた状態になり、計画を作るとき作業ごとに AI がどちらで進めるかを選ぶ。1 つだけ選べば固定できる。たとえば `flywheel settings set --flow impl` は、これから計画する作業をすべて標準の実装で進める。

### 開発主体を Codex に切り替える

既存の `.flywheel/agent.json` に `"primary_engine": "codex"` を追加する（既存の設定は残す）。未指定または `"claude"` は従来どおり。Codex CLI の認証と、ワークスペースの Codex 用規約（`AGENTS.md`）を確認する。

- オーケストレーターの判断点と、新しく開始する対話は Codex を使う。進行中の対話は同じ実行主体を使い、切り替えるには新しい会話を開始する。
- 通常の `impl-heavy`（重い実装）・`impl`（標準の実装）・`merge-to-default`（既定ブランチへの反映）・`spec-draft`（仕様の下書き）は Codex 用のシステム YAML（`impl-heavy-codex`・`impl-codex`・`merge-to-default-codex`・`spec-draft-codex`）を選ぶ。重い実装では、分析・差分レビューと懐疑確認・必要な E2E を行う。仕様の下書きは既存の課題から計画への流れで自動的に選ばれ、個別の委譲操作に設定しない。
- Codex 主体の `impl-codex`・`impl-heavy-codex` は、別系統のレビューに Claude を使う（使えなければ Codex が自分でレビューする）。委譲操作の `flow` を変える必要はない。
- 独自のフロー YAML では llm ステップの `engine: codex` または `engine: claude` を明示し、モデル・effort を既存の変数で指定する。Codex 主体のワークスペースでは曖昧な旧形式の YAML を暗黙に Claude で実行しない。別の主体へ既存セッションを引き継がない。
- `flywheel flow export impl-heavy` または `flywheel flow export impl` は選択したシステムの定義を出力する。Codex ではそれぞれ `impl-heavy-codex.yaml`・`impl-codex.yaml` になる。実行前に `flywheel flow check impl-heavy` または `flywheel flow check impl` を実行する。
- Codex の費用はトークン内訳と API Standard 単価の概算で、実請求額ではない。モデル単価は `.flywheel/provider-prices.json` で更新できる（[既定の形式・単価](internal/adapters/codex/prices.json)）。計算根拠を記録し、不明な費用は不明と表示する。非標準速度・混在モデルなど単純な換算ができない場合は不明になる。予算超過時の停止は概算で、通知の遅れによる超過を許容する。
- Codex の権限は利用者の設定を尊重する。判断点は read-only、無人のフローステップでは実行時の追加権限確認を自動許可しない。対話ではホストから受けた許可要求を表示する。Flywheel の反映承認・機械品質ゲートは従来どおり。

関連仕様: [開発主体の選択](docs/features/provider-selection.md)。


フローの権限モードは利用者の運用方針に合わせる。この例は `default`。自動実行に必要な許可が不足する場合は、Claude Code の設定を確認する。品質ゲートは「利用先リポジトリの品質検査」の例を参考に対象ごとに設定する。詳細は [GitHub Issue 取り込み](docs/features/m2-github-issue-ingest.md)、[委譲の宣言](docs/features/m3-invoker-delegation.md)、[システムのフロー](docs/features/flow-port.md) を参照（旧形式の記述も含むため、上記の現行形式と照合する）。

ワークスペースの設定・ポジション・記憶は自身の Git リポジトリで管理できる。DB 本体（WAL/SHM を含む）、実行ログ・作業用 clone・worktree、認証情報は Git 管理の対象にしない。既存の除外規則により必要な設定が除外されていないことを確認する。

### ストアの控え（Git の外）

サイクルの終わりの `backup` の段は、ストアの全状態を gzip で圧縮した控え（`export-<UTC の日時>-Y-<周の番号>.json.gz`）を、Git の外に作る。書き出し（`.flywheel/export.json`）は Git にコミットしない。記憶の置き場（`memory_dir`）に差があるときだけ、その差をコミットする。

- 既定の置き場は `~/.local/share/flywheel/backups/`（ホームから決め、`XDG_DATA_HOME` は読まない）の下の、ワークスペースごとのフォルダ（`<フォルダ名>-<パスの SHA-256 の先頭 8 桁>`）。新しい方から 7 世代だけ残し、控えの名前の形に合わないファイルは消さない。結果の `archive` に、作った控えの絶対パスが出る。
- 置き場は `.flywheel/agent.json` の `backup_dir`（ワークスペースの外の絶対パス）で変える。指定したフォルダは flywheel が作らず、無い・書けないときは `backup` の段が `failed` になる（ほかの場所へは書かない）。ワークスペースの中や相対パスは `config_invalid`。
- ワークスペースを別の場所へ移すと、新しいフォルダになる。前のパスの控えは自動では消えない。
- 手元のディスクの中なので、ディスクの故障には備えられない。備えるには、`backup_dir` で別のディスクを選ぶ。
- 同期フォルダを `backup_dir` に選ぶと、控えの中身（課題の本文・承認・対話の記録）が外のサービスへ送られる。選ぶのはあなたである。
- 複数の機械で同じ置き場を使わない。フォルダの名前がパスから決まるので、同じパスのワークスペースの控えが混ざる。機械ごとに違うフォルダを選ぶ。

### 4. 共通アプリへ登録して起動する

利用者設定ディレクトリの `flywheel/fleet.json` に管理するワークスペースを登録する。

- macOS: `~/Library/Application Support/flywheel/fleet.json`
- Linux: `${XDG_CONFIG_HOME:-$HOME/.config}/flywheel/fleet.json`

宣言の例（`path` は実際の絶対パスに置き換える。Windows のパスや `~`・環境変数はそのまま使わない）:

```json
{
  "version": 1,
  "workspaces": [
    {"name": "example", "path": "/Users/yourname/Flywheel/workspaces/Example"}
  ]
}
```

初回は親ディレクトリとファイルを作成する。既存の fleet がある場合は上書きせず、`workspaces` に追加する。登録後は任意の作業ディレクトリから起動できる。

```sh
flywheel status --workspace "$workspace"
flywheel serve
```

ブラウザで **http://127.0.0.1:4318** を開く。ポートは `--port` で変更できる。1つのワークスペースだけで試す場合は `flywheel serve --workspace "$workspace"`、別の fleet を使う場合は `flywheel serve --fleet <ファイル>`（実際のパスを指定）を利用する。いずれも既定の fleet を参照しない。

画面で登録先と課題の状態を確認し、取り込み元の Issue を選ぶ。既存 Issue を指定して取り込む場合は `flywheel ingest <Issueの指定> --workspace "$workspace"` を使う（具体的な書式は `flywheel ingest --help`）。取り込みやサイクル開始によって開発が進むため、最初は対象・設定・予算を確認してから操作する。

### 5. 更新する

CLI と Web サーバーはアカウントごとに1つのバイナリ（既定の `~/.local/bin/flywheel`）を共用する。別の起動パスを残す必要がある場合は、そのファイルへのシンボリックリンクにする。Web UI はバイナリに含まれる。共通のバイナリから起動できる Web サーバーは 1 つだけ（更新時に安全に止めて再起動するため）。複数のワークスペースは 1 つのサーバーの fleet にまとめる。

```sh
flywheel update --check   # 現在の版と公開済みの版だけを確認
flywheel update           # 取得・検証・保全・置換・必要なら Web サーバーの再起動
```

`flywheel update` と `flywheel migrate` は、対象のワークスペースの `.flywheel/.gitignore` に、`flywheel init` が書く行のうち足りないものを足す（既存の行は消さない）。足すのは、ストアの移行がすべて成功した後に、新しい版のバイナリが行う。この動きを持たない版からの更新では行が足されないので、更新の後にもう一度 `flywheel update` を実行する。

既定は GitHub Releases の最新安定版。明示的な版は `--version vX.Y.Z` で指定できる。古いビルドやスキーマへのダウングレードは更新操作では行わない。確認だけ、または別ディレクトリへの取得なら、運用バイナリもストアも変更しない。

```sh
candidate="$(mktemp -d)"
flywheel update --download-to "$candidate"
"$candidate/flywheel" version
```

通常の更新では、既定の fleet と共通インストールから利用したことのあるワークスペースをすべて確認する。進行中の作業や対話がある場合は更新を見送り、終了後に再実行する。Web の更新再起動では更新前の配信対象を引き継ぐ。稼働中に fleet の宣言を編集した場合、その変更は次回の通常起動で反映する。必要な DB だけ WAL を含む整合した複製を保存し、移行を複製上で試してから実行ファイルを置換する。旧バイナリは毎回保存する。リポジトリ・記憶・設定・実行ログなどは一括複製しない。未使用の旧ワークスペースがある場合は、初回の切り替えまでに fleet に含める。

ワークスペースが一時的に利用できない場合は更新を見送る。恒久的に廃止・移動した旧パスの場合だけ、fleet から外し、Web サーバーと CLI の作業をすべて止めてから `flywheel update --forget-workspace <旧パス>` で更新対象の登録を解除する。DB やディレクトリは削除しない。移動先は共通 CLI や Web で利用すると登録される。

更新結果の `backup_dir`（テキスト表示では「バックアップ」）には旧バイナリ、移行前 DB の複製（必要なものだけ）、対象を対応づけた `update.json` が残る。失敗時はエラーとこの記録を確認する。更新後の操作を行った可能性がある場合、更新前のデータを上書きせず、現状をまず別に退避する。復旧する場合はすべての Flywheel プロセスを正常に停止させた上で、記録の旧バイナリを同じインストール先へ戻し、移行済み DB に限って対応する更新前の複製へ戻す（旧 WAL・SHM を組み合わせない）。同じスキーマのためバックアップがない DB はそのまま使う。起動後に版と登録先の状態を確認する。

#### 旧版・非標準のインストールからの初回切り替え

管理された更新機構を持たない旧版は自動更新できない。実行中のサイクル・委譲・対話を終了させ、旧サーバーと旧 CLI のプロセスをすべて止め、旧バイナリと移行対象 DB を保全してから、配布版を既定のインストール先に置く。非標準の `--bin-dir` で取得したバイナリは検証用として引き続き使えるが、アカウント共通の更新対象にしない。正常に切り替えた後の更新は上記の `flywheel update` を使う。

通常の更新に fleet.json の再作成や既存ワークスペースの再初期化は不要。本体の開発・検証は試験用のワークスペースと明示的な fleet を使用し、運用用のデータと分離する。

旧 claude-flywheel からの移行は [共通移行手順（#1444）](https://github.com/masanami/flywheel/issues/1444) を参照。

### 控えからストアを戻す

ストアが壊れたときは、控え（`export-<日時>-Y-<番号>.json.gz`）から、控えを作ったときの課題・承認・作業ログへ戻せる。`flywheel import --in` は、圧縮した控えを展開せずにそのまま読む（中身の先頭が gzip かで見分けるので、拡張子は問わない）。

1. サイクルとサーバを止める。
2. 壊れたストア（`.flywheel/flywheel.db`・`.flywheel/flywheel.db-wal`・`.flywheel/flywheel.db-shm`）を別の場所へ移す（消さない）。
3. `flywheel init --workspace <ワークスペース>` で空のストアを作る。
4. `flywheel import --in <控え>.json.gz` で読み込む。
5. `flywheel status` で、課題などが戻ったことを確かめる。

途中で切れた控え・壊れた控えは、何も書かずに `validation_failed` で終わる。行のあるストアへは読み込めない。flywheel を更新してスキーマの版が上がった後は、古い控えを読めないことがある。控えを作った版のバイナリで戻すか、更新の前に控えを取り直す。

## ベンチマーク評価

選んだフローを同じ題材で回して成績を比べる仕組み（`docs/features/benchmark.md`）。題材の組は DeepSWE v1.1 の「デフォルト」（10 題材）と「フル」（30 題材。3 回ずつ）が flywheel のバイナリに入っていて、題材ごとの判定は、コンテナのイメージ（digest で固定）から起動したコンテナの中で試験を走らせて行う。そのため `docker`（または Docker 互換の CLI）が要る。ベンチマークを使わなければ要らない。イメージは `linux/amd64` だけで、初めて使うときに取得する（ネットワークとディスクの空きが要る）。

```
flywheel benchmark start --flows impl-heavy,impl --set default --budget-usd 200   # 始める（識別を返す）
flywheel benchmark status [<識別>]                                                    # 進み具合・状態・費用の累計と上限
flywheel benchmark stop <識別>                                                        # 止める
flywheel benchmark resume <識別> [--budget-usd <額>]                                  # 続きから再開する
flywheel benchmark results [--set default|full] [<識別>]                              # 成績の表（<識別> を付けると題材ごとの結果も出す）
```

- `start`・`resume` は、ターミナルで本人が確かめるか、`--relayed --session --quote` を付けた実行だけが行える。始める前に、回す試行の数（フロー × 題材 × 回数）と費用の上限を示し、コンテナを使える環境かをフローの費用を使う前に確かめる。
- 別のベンチマークの実行が動いているときは、新しく始めることも再開することもできない。費用の上限で止まった実行は、`resume` に `--budget-usd` で上げた上限を付けて再開する。
- ベンチマークの自動実行・自動採用はしない。始めるのも結果を使うのも、人の判断で行う。
- 30 題材すべてを実物で回して確かめることは、まだ終わっていない（[#1453](https://github.com/masanami/flywheel/issues/1453)）。

## 画面でできること

`flywheel serve` の画面（127.0.0.1 だけで待ち受ける）は、課題の状況を見るためのもので、次の操作はボタンでも行える（対話の欄からも頼める）。判定は core が行い、画面は写すだけである。範囲と受け入れた危険は [docs/architecture.md](docs/architecture.md) の §9 に書いた。

- 計画の承認と、完了確認（画面の完了確認のボタンは main マージも同時に承認する。main マージだけを保留したいときは対話かターミナル）。
- 選ぶだけで答えられる問いに、選択肢のボタンで答える（課題の詳細・タスクの詳細・「あなた待ち」）。文で書く答え・計画の作り直し・予算の増額・上限を超える足す依頼の「足す」は、対話かターミナルで伝える。
- 取り込めるものを選んで、取り込む（課題ができ、進められるものがあればサイクルが始まる）。
- 走っているサイクルを止める。
- フォローアップを、済みにする・捨てる。
- 右の対話の欄で、オーケストレーターへ文で頼む（承認・差し戻し・回答・予算の増額など）。
- 対話の欄に、足したタスク・反映・サイクルの終わり・スーパーバイザーが上げたことの知らせが出る（記録から作る決まった文。既読は持たない）。画面の方針に沿って、出し方を見直す予定（[#1518](https://github.com/masanami/flywheel/issues/1518)）。

## 文書

- [docs/product-vision.md](docs/product-vision.md) — 製品の方針（コンセプトと、人に残るボトルネックを解消する 3 つの役割、画面に出すもの・出さないものの基準）
- [docs/architecture.md](docs/architecture.md) — アーキテクチャ設計（確定。2026-09-21 の決定を反映）。背景・決定済み事項・構成・データモデル・サイクルの再設計・承認ゲート・未決事項・段階計画
- [docs/features/m1-core.md](docs/features/m1-core.md) — M1（core の最小形）の機能仕様（draft）

## 利用先リポジトリの品質検査

対象リポジトリに Flywheel 専用ファイルを追加せず利用するには、ワークスペースの `.flywheel/quality-gates.yaml` を作る。GitHub のリポジトリ名（`owner/name`、origin から照合）ごとに、対象の作業ツリーで順番に実行する検査を指定する。

```yaml
repositories:
  example/app:
    quality:
      - npm run lint
      - npm test
    promotion:
      - make gate
  example/another-app:
    quality:
      - [make, -f, "${workspace}/quality/Makefile", check]
```

- `quality` は必須の空でないリスト。標準実装（impl / impl-heavy）と直接 PR の反映時に使う。統合ブランチの反映前は `promotion` を使い、省略時は `quality` を実行する。
- コマンドは空白区切りの文字列、または引数の配列。空白を含む引数は配列で書く。シェル展開やパイプを暗黙に行わない。複雑な処理は既存の Makefile やワークスペースで管理するスクリプト等へまとめ、明示的に呼び出す。引数の先頭の `${workspace}/` はワークスペースの絶対パスに置き換える。
- フローの開始時に選択したリストと宣言のハッシュを記録し、再開・再試行でもそのリストを使う。個々の終了コード、実行時間、結果は品質ステップの記録と実行ログに残る。途中で中断した場合も完了済みコマンドの結果をログで確認できる。検査はコミット済みの作業ツリーで行い、検査が失敗したり検査対象を変更したりした場合は通過扱いにしない。
- 対象の設定がある場合はワークスペース側を優先する。ファイルがない、または対象リポジトリの設定がない場合は従来の `.claude-harness/quality-gate.json` / `.claude-harness/promotion-gate.json` に従う。不正な YAML や空の品質リストはフローを開始しない。
- 品質検査の宣言（`quality-gate.json`）は、次の順で最初に見つかったものを使う。①ワークスペースの `.flywheel/quality-gates.yaml`（上の設定。在れば宛先も home も読まない）②PR の宛先（`origin/<base>`）のコミットの `.claude-harness/quality-gate.json`（在れば home は読まない）③利用者の home の `<根>/<owner>/<repo>/quality-gate.json`。`<根>` は環境変数 `HARNESS_HOME_DECLARATIONS_DIR`（絶対パス。相対パスなら run を始めない）で、無ければ `$HOME/.claude-harness/repos`。`<owner>/<repo>` は origin の URL から求め、ローカルのパスの origin では home を見ない。リポジトリに設定ファイルを置かずに、宣言を home だけに置ける。
- home の宣言は Git の外にあるので、run を始めるとき（最初のステップが動く前）に、その run のフォルダ（`<ワークスペース>/.flywheel/flow/runs/<実行の識別>/declarations/home.json`）へ、home の宣言（`quality-gate.json`・`ci.json`・`promotion-gate.json`）の在る・無いと sha256 を控える。以後、品質検査のステップが home の宣言を読むたびに控えを読んで確かめ、**run の途中で home の宣言を変える・置く・消すと、そのステップは宣言を使わずに失敗する**（理由に「home の宣言が run の途中で変わった」旨が残る。変えた宣言を使うには新しい run を始める）。控えを作るのは、品質検査か上げる前の検査のステップを持つ run のうち、ワークスペースの品質検査の対象でないリポジトリの run だけ。控えを作れない（home の宣言が在るのに読めない・`HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでない）ときは、宛先に宣言が在っても run を始めず、理由（読めない宣言の絶対パスなど）を返す。切り離して進める runner へは `HARNESS_HOME_DECLARATIONS_DIR` を渡すので、控えとステップは同じ根を読む。
- 品質検査の宣言には、`rerun`（`test` と同じ形）を書ける。品質ゲートが通らずに終わった（落ちた・時間切れ）後、同じコミットで回し直すときに、`test` の代わりに回すコマンド（落ちた分・済んでいない分だけを回すもの）。コミットが変わったら `test` を回す。標準のフローでは、品質ゲートが落ちた・時間切れになったときに実行は失敗で終わらず、待ちで止まり、直すステップへ回すか、品質ゲートだけを回し直すかを選べる（`internal/flow/README.md` の「品質ゲートが落ちた・時間切れになったとき」）。
- `ci.json`・`promotion-gate.json` を home から読むのと、それらの控えは、後の段（`docs/features/home-declarations.md` の S2・S3）で入る。この版で home から読むのは `quality-gate.json` だけ。
- ワークスペース自身の Git リポジトリで YAML を管理できる。既存の除外規則が `.flywheel/*` なら `!.flywheel/quality-gates.yaml` を追加する。対象リポジトリの CI 設定は変更しない。

## 開発

品質ゲート（整形・静的検査・lint・テスト・ビルド）をまとめて実行するには:

```sh
make check
```

ブラウザの試験（Playwright。偽の API の上で画面を操作する）は `make e2e`。タスクの PR のゲート（claude-harness の品質ゲートの宣言 `.claude-harness/quality-gate.json`）は `make gate-pr`（宛先が統合ブランチなら変えた所だけの軽い検査、ほかは `make gate`）。フルのゲートは `make gate`（`make check` の後に `make e2e`）で、統合ブランチを main へ上げるシステムの `merge-to-default` フローで回す（宣言 `.claude-harness/promotion-gate.json`）。ワークスペースのフロー定義で検査を省くこともできる。
初回は Playwright のブラウザを用意する。

```sh
cd web && npx playwright install chromium          # Linux で依存が足りないときは --with-deps
PLAYWRIGHT_CHANNEL=chrome make e2e                 # 落とせない環境では、手元の Google Chrome を使う
```

ブラウザが無いまま `make e2e` を流すと、上の手順を示して失敗する。

CI（GitHub Actions）は PR の push では走らない。main へのマージの後と、手動の起動（`workflow_dispatch`）だけで走る。main の保護の必須チェックは置かない。
claude-harness の 1 チケット実装の流れが CI を待たないよう、`.claude-harness/ci.json` で `after-merge` を宣言している（`{"trigger": "after-merge"}`）。
main への push の CI は軽い範囲（`make check-light`＝`make check` から Go の全試験を除いたもの・`make e2e`・`make e2e-real`）。Go の全試験を含むフル（`make check`・`make e2e`・`make e2e-real`）は手動の起動で回す（`gh workflow run ci.yml --ref main`。軽い範囲は `-f scope=light`）。
リリースの準備（`.github/workflows/release.yml`）は、対象のコミット（入力 `commit`。省くと main の先頭）でフルが成功していることが条件。
フルの起動と、落ちたときに原因のマージを絞る手順（`scripts/find-bad-merge.sh`）は [docs/ci-full-run.md](docs/ci-full-run.md)。
