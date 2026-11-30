# flywheel

自律エージェントの運用システム。課題の取り込み・計画・実作業の委譲・検証・学習のサイクルを、**システムが進行し、判断が要る箇所でだけ Claude を呼ぶ**形で回す。

[claude-flywheel](https://github.com/masanami/claude-flywheel)（Claude Code プラグイン）と [claude-flywheel-board](https://github.com/masanami/claude-flywheel-board)（UI）の後継となる統合システムである。

## コアコンセプト: 仕事を推し進める

flywheel のエージェントの価値は、作業をこなすことよりも、**仕事を推し進めること**にある。

人は、並列に仕事を抱えると負担に感じて、手が止まりがちになる。仕事を任された部下が、自分から結果を持ってきて次の判断を求めてくると、任せた側が手を止めていても仕事は進み続ける。flywheel のエージェントは、オーナーにとってそういう存在を目指す。

- **仕事のほうからオーナーに来る**。オーナーが進み具合を取りに行かなくても、エージェントが自分で進め、判断が要るものを推奨と一緒に持ってくる。待ちが長引いたら、どの判断がどれだけの仕事を止めているかを添えて、もう一度知らせる。
- **問いで止まらない**。オーナーの答えを待つのは、その課題だけにする。ほかの仕事は進め続ける。
- **聞くことを絞る**。答えが決まっているものや、元に戻せて影響の小さいものは、聞かずに進めて後から知らせる。どこまで任せるかは、オーナーが設定で選ぶ。
- **オーナーの判断を軽くする**。問いは、何か・なぜ要るか・いまどうなっているかと推奨を添えて、一言で答えられる形で出す。

## 状態

**稼働中（M5〔移行と切り替え〕の途中）**。M1〜M4.5 は出荷済みで、オーナーのワークスペース（Tom）は新しい flywheel だけで周を回している（M5 の S2）。

- いまは、接続ツール claude-harness の v5 への切り替え（#438）を進めている。
- その後に、旧 claude-flywheel を使う他のワークスペースの移行（M5 の S3）と、旧 2 repo のアーカイブへ進む。旧 2 repo は、それまで保守モードで残す。
- 配布は当面、オーナー自身の環境だけ（[docs/architecture.md](docs/architecture.md) の D13）。

段階計画は [docs/architecture.md](docs/architecture.md) の §17 にある。

## 画面でできること

`flywheel serve` の画面（127.0.0.1 だけで待ち受ける）は、進み具合を見るだけでなく、次の操作をボタンで行える。判定は core が行い、画面は写すだけである。範囲と受け入れた危険は [docs/architecture.md](docs/architecture.md) の §9 に書いた。

- 計画の承認と、完了の承認（反映は保留のまま。反映の承認は対話か端末）。
- 選ぶだけで答えられる問いに、選択肢のボタンで答える（課題の詳細・タスクの詳細・「いま進められること」）。文で書く答え・計画の作り直し・予算の増額・上限を超える足す依頼の「足す」は、対話か端末で伝える。
- 取り込めるものを選んで、取り込む（課題ができ、進められるものがあればサイクルが始まる）。
- 走っているサイクルを止める。
- フォローアップを、済みにする・捨てる。
- 右の対話の欄で、オーケストレーターへ文で頼む（承認・差し戻し・回答・予算の増額など）。
- 「いま進められること」の「最近起きたこと」と、対話の欄に、足したタスク・反映・サイクルの終わり・スーパーバイザーが上げたことの知らせが出る（記録から作る決まった文。既読は持たない）。

## 文書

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

- `quality` は必須の空でないリスト。標準実装（ticket / ticket-light）と直接 PR の反映時に使う。統合ブランチの反映前は `promotion` を使い、省略時は `quality` を実行する。
- コマンドは空白区切りの文字列、または引数の配列。空白を含む引数は配列で書く。シェル展開やパイプを暗黙に行わない。複雑な処理は既存の Makefile やワークスペースで管理するスクリプト等へまとめ、明示的に呼び出す。引数の先頭の `${workspace}/` はワークスペースの絶対パスに置き換える。
- フローの開始時に選択したリストと宣言のハッシュを記録し、再開・再試行でもそのリストを使う。個々の終了コード、実行時間、結果は品質ステップの記録と実行ログに残る。途中で中断した場合も完了済みコマンドの結果をログで確認できる。検査はコミット済みの作業ツリーで行い、検査が失敗したり検査対象を変更したりした場合は通過扱いにしない。
- 対象の設定がある場合はワークスペース側を優先する。ファイルがない、または対象リポジトリの設定がない場合は従来の `.claude-harness/quality-gate.json` / `.claude-harness/promotion-gate.json` に従う。不正な YAML や空の品質リストはフローを開始しない。
- ワークスペース自身の Git リポジトリで YAML を管理できる。既存の除外規則が `.flywheel/*` なら `!.flywheel/quality-gates.yaml` を追加する。対象リポジトリの CI 設定は変更しない。

## 開発

品質ゲート（整形・静的検査・lint・テスト・ビルド）をまとめて実行するには:

```sh
make check
```

ブラウザの試験（Playwright。偽の API の上で画面を操作する）は `make e2e`。タスクの PR のゲート（claude-harness の品質ゲートの宣言 `.claude-harness/quality-gate.json`）は `make gate-pr`（宛先が統合ブランチなら変えた所だけの軽い検査、ほかは `make gate`）。フルのゲートは `make gate`（`make check` の後に `make e2e`）で、統合ブランチを main へ上げる組み込みの `reflect` フローで回す（宣言 `.claude-harness/promotion-gate.json`）。ワークスペースのフロー定義で検査を省くこともできる。
初回は Playwright のブラウザを用意する。

```sh
cd web && npx playwright install chromium          # Linux で依存が足りないときは --with-deps
PLAYWRIGHT_CHANNEL=chrome make e2e                 # 落とせない環境では、手元の Google Chrome を使う
```

ブラウザが無いまま `make e2e` を流すと、上の手順を示して失敗する。

CI（GitHub Actions）は PR の push では走らない。main へのマージの後と、手動の起動（`workflow_dispatch`）だけで走る。main の保護の必須チェックは置かない。
claude-harness の ticket の流れが CI を待たないよう、`.claude-harness/ci.json` で `after-merge` を宣言している（`{"trigger": "after-merge"}`）。
