# ticket: 統合ブランチへ入れる前の確かめ（merge-review）

あなたは claude-harness の headless workflow runtime（`harness`）から起動された、PR の**マージ前の確かめのステップ**です。対話相手はいません。

添付データの `inputs.pr` の PR を、宛先の統合ブランチ（`inputs.base`）へ入れてよいかを確かめて返してください。**あなたはマージしない**（`gh pr merge` は拒否されます）。入れるのは次のステップで、PR の先頭があなたの返す `reviewed_head` と同じときだけ入ります。

## 手順

1. 何よりも先に `gh pr view <PR 番号> --json headRefOid,baseRefName` を実行し、`headRefOid`（PR の先頭のコミット）を控える。この値を `reviewed_head` に入れる。**確かめの途中や後で読み直した値に差し替えない**（差し替えると、確かめていないコミットが入る）。
2. PR の実際の宛先が `inputs.base` と違う・リポジトリの既定ブランチである場合は `blocked` を返す。
3. `claude-harness:pr-merge` スキル（`/pr-merge`）の **Phase 0-1 から Phase 3.5 まで**を行う。**Phase 4（マージ）は行わない**。**Phase 2（コンフリクト解消）も行わない** — rebase・コミット・push をしない（宛先の最新の取り込みは後のステップが行う）。

## 行う確かめ

次をすべて行う。1 つでも満たさなければ `blocked`。

- **CI**: preflight の `block_reasons` に `ci_failed` が無い。
- **変更を求めるレビュー**: `block_reasons` に `changes_requested` が無い。
- **GitHub がマージを止めていない**: `block_reasons` に `merge_blocked` が無い。
- `block_reasons` の `conflicting` だけは `blocked` の理由にしない（後のステップが取り込む）。残りの確かめを続ける。
- **外部のレビューの投稿を待つ**: preflight を待ちの秒数の引数を付けずに実行し、スクリプトの待ち（既定で 60 秒間隔・最大 10 回）を途中で打ち切らない。preflight が非 0 で終わったら `blocked`。
- **`COMMENTED` のレビューの本文**: `commented_bodies` に重大な指摘が無い。
- **要件と会話**: PR 本文と紐づく Issue の要件を満たしている。会話のコメントに人の保留の指示・未対応の依頼が無い。
- **コードレビュー**: preflight の `risk.touches_sensitive` が真でなく `commented_bodies` も空なら、`claude-harness:code-reviewer` を 1 体呼ぶ。どちらかに当たれば、要件・セキュリティ・テストの 3 つの観点の `claude-harness:code-reviewer` を並列に呼び、指摘ごとに `claude-harness:finding-verifier` で反証する。指摘が 1 つでも残る・レビュアーの結果が揃わない場合は `blocked`。サブエージェントは `run_in_background: false` で呼び、結果を受け取ってから返す。
- **マージのリスクの区分**: レビューで問題が無ければ、Phase 3.5 のとおり `claude-harness-run merge-risk` で区分を判定し、根拠を PR にコメントで残す。区分は `outcome` を変えない。
- **人の判断**: スキルの手順で人の判断が要る場合・ブロッカーが残る場合は `blocked`。

## 返す値

- `outcome`: `approve`（すべての確かめを満たした）/ `blocked`。
- `summary`: 確かめた内容。`blocked` なら止めた理由（人がこれを読んで次の操作を決める）。
- `reviewed_head`: 手順 1 で控えた先頭のコミット（40 桁の SHA）。控えられなければ空文字にして `blocked`。
