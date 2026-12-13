# 簡易フローの新しい定義（ticket-light-v2）: 使える状態を先に出す

## 概要

簡易フロー（タスク 1 つを実装して PR にする内側のフローの簡略版）を、「穴があっても使える状態を早く出し、使いながら品質を上げる」進め方へ寄せた新しい定義を、いまの簡易フロー `ticket-light` とは別の名前のシステムのフロー `ticket-light-v2` として足す（masanami/flywheel#1932。オーナーの決定 2026-12-13）。

`ticket-light` の定義・プロンプト・出力の型は変えない。`ticket-light-v2` を使うには、委譲先の宣言の操作の `flow` に並べる。

## 背景・目的

実績（12-09 の版）では、1 タスクの時間のうち実装そのものは 3 分の 1 ほどで、残りは入れる前の確かめの往復だった。簡易フローでも、ほぼ同じ差分を、セルフレビュー・完了の検証・マージ前の確かめの 3 回、別々の会話で読んでいる。確かめの重なりを減らし、別のモデルの目を 1 回入れる。

## 決定（オーナー 2026-12-13）

- レビューと、その指摘の直しのステップは 1 回踏む。
- レビューは、別のモデルの目（Codex のレビュー）を使う。Codex が使えないとき（入っていない・認証が切れている・利用の上限・途中で落ちた・時間切れ）は、Claude のレビュー役で代える。
- レビュー待ち（完了の検証へ渡す所）は残す。
- マージ前の確かめ（`merge-review`）は外す。統合ブランチへ入れる操作の機械の確かめ（承認した中身と同じ・宛先の最新を含む）は残す。
- いまの簡易フロー（`ticket-light`）は書き換えず、新しい定義を足す。

2026-12-10 の決定「外せない線は PR・レビュー待ち・マージ」は変わらない。`ticket-light-v2` はこの 3 つを持つ。マージ前の確かめ（`merge-review`）は外せない線に入っていない。

## 並び

`resolve → (integration) → branch → workspace → implement → self-review ⇄ self-review-fix → commit → sync → quality → publish → ci → linux-ci → review → land → cleanup`

1. 作る（`implement`。実装と試験）
2. レビュー（`self-review`。Codex。使えなければ Claude のレビュー役）
3. 指摘の直し（`self-review-fix`。1 回まで。残った指摘は PR に載せて進む）
4. コミット → 品質ゲート → PR
5. レビュー待ち（`review`）→ 要ればレビュー対応（`respond`）
6. 宛先へ入れる（`land`。マージ前の確かめは無い）

失敗の待ち・続ける待ち・Linux の CI など、ほかのステップは `ticket-light` と同じ。

## `ticket-light` との違い

| 所 | `ticket-light` | `ticket-light-v2` |
|---|---|---|
| レビューのステップ（`self-review`）の 1 回目 | Claude のレビュー役 2 人を並べて呼ぶ（Codex は使わない） | Codex のレビューを 1 回。完了すれば Claude のレビュー役は呼ばない。Codex が使えないときだけ、同じ 2 人の Claude のレビュー役に代える |
| レビューのステップの 2 回目以降（直しの後） | Claude のレビュー役 2 人をもう一度呼ぶ | Codex もレビュー役も呼ばず、ステップ自身が差分を 1 回読んで、残った指摘を返す（直しの後の確かめ） |
| レビューのステップの出力 | `schemas/self-review-result.json` | `schemas/ticket-light-v2-review-result.json`（どの目で見たか `reviewed_by`〔`codex`・`claude`・`recheck`〕と、Codex から代えた理由 `fallback_reason` を足した） |
| レビュー待ちの `ready`（呼び出し元の側で反映まで済ませた） | 統合ブランチ宛てなら `merge-review` → `merge`、既定ブランチ宛てなら `human-merge` | 宛先の種類に関わらず `human-merge`（PR の実状態を確かめる待ち。flywheel は入れない） |
| マージ前の確かめとその後ろ（`merge-route`・`merge-review`・`merge`・`merge-sync`・`merge-sync-resolve`・`merge-push`） | 持つ | 持たない |
| 取り込みの後の CI の起動（`land-ci`。flywheel#1920） | — | まだ持たない（flywheel#1920 が main に入った後に足す） |

直しの回数の上限（1 回）・残った指摘を PR に載せて進むこと・レビュー待ちの `land` から先（`land`・`land-sync`・`land-sync-resolve`・`land-push`）・モデルと effort・予算は `ticket-light` と同じ。

## Codex が使えないときの扱い

- レビューのステップは Claude のステップ 1 つで、そのプロンプト（`prompts/ticket-light-v2-review.md`）の中で、プラグインの `claude-harness-run codex-review-runner` を起動して終わるまで待つ（標準の `ticket` のレビューのステップが Codex を呼ぶのと同じ部品）。
- runner が完了（終了コード 0）を返したときだけ、Codex の指摘を使う。部分の結果（終了コード 3）・失敗（終了コード 4。認証切れ・利用の上限・途中で落ちた・runner の時間切れ）・起動できない（コマンドが無い）ときは、Claude のレビュー役に代える。部分の結果の指摘は捨てずに合わせる。
- Codex が使えないことでは、実行を失敗にしない（`outcome` を `incomplete` にしない）。`incomplete`（`self_review_incomplete` で止まる）になるのは、代えた先の Claude のレビュー役の結果も受け取れなかったときだけ。
- どの目で見たか（`reviewed_by`）・Codex の結果（`codex_review`）・代えた理由（`fallback_reason`）は、ステップの出力として実行の記録に残る。代えたことは未検証の事項（`unverified`）にも書き、PR の本文に載る。

## 安全の線

- 宛先へ入れるステップは `land` の 1 つだけ。入れる先頭は、レビュー待ちの `land` の答えに添えられた承認の先頭（`$gate.approved_ref`。core が完了の検証と承認を通した先頭）だけから受ける。ステップの出力（`merge-review` の `reviewed_head` など）から先頭を受けて入れるステップは無い（規則 7 の例外を使わない）。
- `land` は、PR の先頭が承認の先頭と違えば入れずにレビュー待ちへ戻り、宛先の最新を含まなければ入れずに取り込んで push してレビュー待ちへ戻る（`ticket-light` と同じ）。
- どの `llm` のステップにも `gh pr merge` の拒否が渡る（`allow_pr_merge` を書かない）。

## 受入基準

- [ ] 新しい定義がシステムのフローとして読め、定義の検査を通る。`ticket-light` の定義・プロンプト・出力の型は変わらない。
- [ ] レビューのステップは、Codex が使えるときは Codex のレビューの指摘を返し、使えないときは Claude のレビュー役の指摘を返す。どちらで見たかが、実行の記録に残る。
- [ ] Codex が使えないことを理由に、実行が失敗で終わらない。
- [ ] レビュー待ちで land を受けた後、`merge-review` を通らずに、入れるステップへ進む。
- [ ] 承認した先頭と PR の先頭が違えば、入れない。

## やらないこと

- `ticket-light` とその派生（Codex 主体の版を含む）の変更。
- Codex 主体の版・混合の版の `ticket-light-v2`。
- レビューを Codex のステップ（`engine: codex`）に分け、失敗の結果で Claude のステップへ遷移する形。後ろのステップ（直す・PR）が参照するレビューの出力を 1 つのステップに決められないため（参照は 1 つのステップの出力しか指せない）。
