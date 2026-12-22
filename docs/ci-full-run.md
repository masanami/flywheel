# フルの CI と、落ちたときに原因のマージを絞る手順

## CI の範囲

CI（`.github/workflows/ci.yml`・名前 `CI`）には範囲が 2 つある。

| 範囲 | 走るとき | 中身 |
|---|---|---|
| 軽い（light） | main への push（マージの後）。手動の起動で `scope=light` | `make check-light`（`make check` から Go の全試験を除いたもの）・`make e2e`・`make e2e-real` |
| フル（full） | 手動の起動（既定） | `make check`・`make e2e`・`make e2e-real`。Go の全試験は、ジョブ `go-test-part` が 8 台に分けて回し（`internal/core` を 3 台、`internal/cli` と `internal/flow` を 2 台ずつ、ほかのパッケージを 1 台）、ジョブ `go-test` がまとめる |

フルの成功は「run が success で、ジョブ `go-test` が success」。軽い run は `go-test` が skipped なので、フルの成功に数えない。

`go-test` は、分けた台（`go-test-part`）の結果がすべて success のときだけ成功するまとめ役で、台が失敗・取り消しでも必ず走って失敗になる。台の分け方は `scripts/go-test-shard.sh`（`core <i> <n>`・`cli <i> <n>`・`flow <i> <n>`＝それぞれ `internal/core`・`internal/cli`・`internal/flow` の最上位の試験の名前を並べ替えて n 個に振り分けた i 番目、`rest`＝この 3 つのパッケージ以外の全部。`internal/flow/engine` などの配下は `rest` で回る）。台の数は `ci.yml` の `go-test-part` の matrix で決まる（`-race` と `-timeout 40m` は `make test` と同じ）。

**落ちた試験の探し方**: 失敗したのは `go-test-part (core-1-of-3)` のような台のジョブで、その台のログと要約を見る。失敗した試験の出力は、その台のジョブのログ（標準出力）にだけ出る。要約（`GITHUB_STEP_SUMMARY`）に出るのは、パッケージごとの時間・未完了の試験・遅い試験の表だけで、失敗の出力は出ない。`go test -json` の元の出力は台ごとの artifact `go-test-json-<台の名前>`。他の台は最後まで回る。

## フルを手で起動する

```sh
gh workflow run ci.yml --ref main                  # フル
gh workflow run ci.yml --ref main -f scope=light   # 軽い範囲
gh run list --workflow ci.yml --event workflow_dispatch --limit 5
```

**PR の作業ブランチでは軽い run を起動しない。** システムのフローの `linux-ci` ステップは、そのブランチの PR の先頭にある手動の run のうちいちばん新しいものが進行中か成功なら、範囲を見ずに使う。軽い run が使われると、Go の試験が skipped のまま Linux の確認が成功と記録される。PR の先頭で軽い範囲を確かめるときは、同じコミットを指す別の名前の一時のブランチで起動する。

```sh
git push origin <PR の先頭のコミット>:refs/heads/tmp/light-ci
gh workflow run ci.yml --ref tmp/light-ci -f scope=light
gh run list --workflow ci.yml --branch tmp/light-ci --limit 1
git push origin --delete tmp/light-ci   # 結果を確かめた後に消す
```

## リリースの前に

リリースの準備（`.github/workflows/release.yml`）は、対象のコミットでフルが成功していることを条件にする。main でフルを回して成功を確かめてから起動する。フルの間に main が先へ進んだときは、フルが成功したコミットを指定する（main の履歴にあるコミットの 40 桁の SHA。省くと main の先頭）。

```sh
gh workflow run release.yml --ref main -f version=vX.Y.Z -f commit=<フルが成功したコミットの SHA>
```

## フルが落ちたとき: 原因のマージを絞る

### 1. 範囲を出す

```sh
git fetch origin
scripts/find-bad-merge.sh <落ちたコミット>   # 省くと origin/main の先頭
```

出るもの: 前回フルが成功したコミット、そこから落ちたコミットまでの main のコミットの一覧と件数、中間のコミット。スクリプトは読むだけで、ブランチの作成や CI の起動はしない。前回の成功が見つからないときと `gh` が失敗したときは、理由を出して非 0 で終わる。ジョブ `go-test` を持つ run がまだ 1 つも無いコミットの範囲では、前回の成功は見つからない。

### 2. 中間のコミットで確かめる

#### 手元で落ちる試験なら: git bisect run

作業中のツリーを動かさないよう、別の worktree で回す。`<成功>` と `<失敗>` はスクリプトが出した前回の成功と落ちたコミット、試験の名前とパッケージは落ちた run のログから取る。

```sh
git worktree add --detach ../flywheel-bisect <失敗>
cd ../flywheel-bisect
git bisect start --first-parent <失敗> <成功>
git bisect run sh -c "make ui-build || exit 125; go test -race -count=1 -run '^TestName$' ./internal/core"
git bisect reset
cd - && git worktree remove --force ../flywheel-bisect
```

`git bisect run` が範囲を半分にする操作を繰り返し、最初に落ちるコミットを出す。

#### Linux だけで落ちるなら: 一時のブランチでフルを手で起動する

中間のコミットに一時のブランチを作ってフルを起動し、結果を確かめたらブランチを消す。

```sh
git push origin <中間のコミット>:refs/heads/tmp/bisect-ci
gh workflow run ci.yml --ref tmp/bisect-ci
gh run list --workflow ci.yml --branch tmp/bisect-ci --limit 1
gh run watch <run の id>
git push origin --delete tmp/bisect-ci   # 確かめた後に消す
```

### 3. 範囲を半分にして繰り返す

- 中間のコミットが**落ちた**: 原因はそこまでにある。`scripts/find-bad-merge.sh <中間のコミット>` で半分になった範囲と次の中間を出す。
- 中間のコミットが**成功した**: 原因はそれより後にある。`scripts/find-bad-merge.sh <落ちたコミット>` をもう一度回すと、いま成功したフルの run が「前回の成功」になる。

範囲が 1 コミットになったら（`midpoint: none`）、そのマージが原因。
