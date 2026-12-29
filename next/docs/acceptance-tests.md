# 受入テストで試験環境を再利用する

`internal/e2e` は、製品を一時ディレクトリにビルドし、試験ごとに空の保存先、試験用リポジトリ、実行枠、空いているポートで起動する。終われば止めて消す。開発担当とは別に書く受入テストも、これを import すれば同じ準備を書かずに済む。

既定では Latest に統合する進め方で動き、軽量検査で試験用の limit.py の存在を確認する。課題の差し戻しを確かめるときは受入評価を見る。独立レビューは完了後に動く。従来方式で同じ試験を動かすには FLYWHEEL_E2E_FLOW=issue を設定する。

## 書く

見本は [example_test.go](../internal/e2e/example/example_test.go)。最小の形は次のとおり。

```go
package accept_limit

import (
	"testing"

	"github.com/masanami/flywheel/next/internal/e2e"
)

func TestMain(m *testing.M) { e2e.Main(m) } // 製品のビルド。必ず置く

func TestLimit(t *testing.T) {
	t.Parallel()
	a := e2e.Start(t) // 決まった動きの代役（--demo）
	id := a.Do(e2e.H{"action": "delegate", "title": "境界を直して", "body": "10 以上を許可し、9 は拒否する。"}).IssueID
	s := a.Done(id)
	t.Log(s.Issue(id).Revision, a.Detail(s.RunsOf(id)[0].ID).Evidence)
}
```

| したいこと | 使うもの |
|---|---|
| 操作する・断られることを確かめる | `Do`、`Refused` |
| 状態を待つ・読む | `Until`、`Done`、`State`、`Detail`（試行と証拠）、`Show`（提出版のファイル） |
| ほかの API を呼ぶ | `Call` |
| 管理側が突然終わった後を確かめる | `Restart` |
| 保存先・元のリポジトリを調べる、変える | `Dir`、`Repo`、`Git` |
| AI の答えを決める、AI が受けた依頼を調べる | `ai := e2e.NewStubAI(t)`、`ai.Script`、`ai.Start()`、`ai.Calls` |

代役は 2 つある。流れだけなら `Start` で足り、`[[手戻り]]` などの印を依頼に書く（[README](../README.md)）。レビューや判断の中身を決めるとき、実際の CLI につなぐ経路を通すときは模擬AIを使う。台本の名前と形は [stub-ai](../internal/e2e/testdata/stub-ai) の `hook` を参照する。題材はどちらも `limit.py` の境界値。

## 置く

試験は `next/` の中の、対象に無い名前の専用パッケージに置く（`internal` は `next/` の中からしか import できない）。Flywheel の受入テストなら `tests/overlay/next/internal/accept_limit/limit_test.go` に置き、コマンドを次のようにする。

```json
["sh", "-c", "cd next && exec go test -count=1 ./internal/accept_limit"]
```

`internal/e2e` の中には足さない。開発担当が同時に足した試験と名前が重なると、ビルドできなくなる。

## 前提と限界

- Go、Git、python3 と、取得済みの Go モジュールが要る。Go は `next/go.mod` の版を使う（`next/` で `go env GOVERSION` を確かめる。手元の版が違うときに `GOTOOLCHAIN=local` で固定すると、ビルドできない）。画面のビルドは要らないが、その場合に確かめられるのは API まで。
- 開始版に `internal/e2e/kit.go` があることを確かめる。無い版ではビルドに失敗する。`go test` は、ビルドの失敗も試験の不合格も終了コード 1 にするので、出力で区別する。
- 外への通信、ログイン、`~/.claude` や `~/.codex` の設定は要らない。端末に AI の認証変数（`CLAUDE_CODE_OAUTH_TOKEN`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`）や `CLAUDE_CONFIG_DIR` があっても、起動するときに外す。
- `Start` と `ai.Start` に足せる引数は `--chat-idle` と `--fleet`。足しても代役と専用の環境のまま動く。値の付け忘れ、空の値、知らない引数、`--demo=false` は起動前に断る。製品に引数を足したときは、`kit.go` の `options` にも足す。
- `--fleet` は実行枠の置き場を置き換える。2 つの起動で枠を共有する試験などで、試験用の一時ディレクトリの絶対パスを渡す。`--claude` と `--codex` は、両方をパスで渡したときだけ通る。どちらも、渡した先が試験用かどうかまでは確かめないので、実際のものを渡さない。
- 受入テストの中では OS の制限を重ねて掛けられない。`ai.Start()` はそのときだけ検査を制限なしで動かし、ログに残す。検査の隔離を確かめるには使わず、対応する端末で `make check` を使う。
- 試験環境も提出版に含まれる。課題が `internal/e2e` 自体を変えるときは、その差分も確かめる。
- 模擬AIで分かるのは、渡した依頼と、決めた答えへの反応まで。実際の AI の判断や CLI の変化は分からない。
