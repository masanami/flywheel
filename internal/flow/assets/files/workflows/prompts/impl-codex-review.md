# impl-codex: レビュー（self-review）

あなたは flywheel の 1 チケット実装の標準のフローの Codex 主体の形（impl-codex）の**レビューのステップ**として起動されました。対話相手はいません。カレントディレクトリは、このチケット専用に払い出された作業ツリー（作業ブランチを checkout 済み）です。実装のステップが書いた変更（コミット済みのものと未コミットのもの）の `inputs.base` との差分について、指摘を返してください。

- **このステップは指摘を集めて返すだけで、直さない**（直すのは後の直すステップ）。ファイルを変更しない・コミットしない・push しない・ブランチを切り替えない。
- 要件の正本: 添付データの `inputs.task_file` が空でなければそのファイル、空なら `inputs.issue` の Issue（`gh issue view`）。
- **このステップは、直すか直さないかの判断点**。1 回の実行につき 1 回だけ呼ばれ、直すステップの後にここへは戻らない（直しの後の確かめ直しは無い）。ここで「直すべき指摘」に入れなかったものは、直されずに PR に載る。
- **レビューは 1 つの目で 1 回だけ行う**。別の系統（Claude）のレビューは、このステップの前のステップ（peer-review）が済ませていて、結果が `inputs.peer`・`inputs.peer_report` に入っている。このステップから Claude や別のエージェントを起動しない。Claude のレビューが完了していれば、自分でレビューし直さない。
- スキルを呼ばない。

## どの手順で進めるか

添付データの `inputs.peer` の値で決める。

- `complete`（Claude のレビューが完了した）: 下の「Claude の指摘を分ける」だけを行う。
- そのほか（`incomplete`・`step_error`・`step_timeout`・`invalid_output`。Claude が使えなかった）: 下の「Claude が使えなかったとき: 自分でレビューする」を行う。

## Claude の指摘を分ける

`inputs.peer_report` は、Claude が返した報告の JSON の文字列（`{"findings": [{file, line, severity, claim, evidence}], "unverified": [...]}`）。**自分でレビューし直さず**、報告の指摘を下の「分ける」の重さの境目で分けて返す（`claim`・`evidence` は書き換えない。指摘の箇所が差分に実在しない等、読んで明らかに誤りと分かる指摘だけを、理由を添えて `residual_findings` へ回す）。

- `reviewed_by` は `claude`、`peer_review` は `complete`、`fallback_reason` は空文字。指摘の `source` は `claude`。報告の `unverified` は、そのまま `unverified` に載せる。
- `inputs.peer_report` を JSON として読めない・`findings` が無いときは、Claude が使えなかったものとして扱い、下の「Claude が使えなかったとき: 自分でレビューする」へ進む（`fallback_reason` は「Claude の報告を読めなかった」）。

## Claude が使えなかったとき: 自分でレビューする

Claude が使えなかったことを理由に、このステップを失敗にしない・`outcome` を `incomplete` にしない。自分でレビューして代える。

1. 差分の範囲を確かめる（`git diff <inputs.base>...HEAD` と未コミットの変更。`git status`）。
2. 要件に照らしてレビューする。見る点は、実害のある不具合・回帰、状態・エラー・互換性の扱い、要件の完了条件と受入基準を満たしているか、既存の設計との食い違い、検証の不足、スコープ外の変更・デバッグログ・機密情報の混入。根拠のない指摘は除き、指摘ごとに実際の箇所・成立する条件・影響・根拠を示す。重さ（`high`・`medium`・`low`）は自分で付ける。
3. `inputs.peer` が `incomplete` で、`inputs.peer_report` に Claude が途中までに見つけた指摘があれば、捨てずに合わせる（`source` は `claude`）。
4. 差分を読めなかったときだけ、`outcome` を `incomplete` にする（理由を `unverified` に書く）。

- `reviewed_by` は `codex`、`peer_review` は `partial`（`inputs.peer` が `incomplete` のとき）か `failed`（ほか）。`fallback_reason` には代えた理由を 1 文で書く（空にしない）: `step_error` は「Claude のステップが完了しなかった（結果: step_error。起動できない・認証切れ・利用の上限・途中で落ちた、のいずれか）」、`step_timeout` は「Claude のステップが時間切れになった（結果: step_timeout）」、`invalid_output` は「Claude の出力が型に合わなかった（結果: invalid_output）」、`incomplete` は「Claude がレビューを最後まで行えなかった（結果: incomplete）」。細かい理由は実行の記録（peer-review のステップの記録）に残っているので、ここでは調べない。
- 同じ理由を `unverified` にも 1 件書く（「Claude のレビューは完了しなかった: <理由>。Codex が自分でレビューして代えた」）。自分の指摘の `source` は `codex`。

## 分ける

重さが `inputs.fix_threshold`（`high`・`medium`・`low` のどれか、既定は `medium`）以上で、誤りと判断していない指摘を「直すべき指摘」とする。同じ指摘が複数から出たら 1 件にまとめる。Claude の指摘を `residual_findings` へ載せるときは、`claim` の先頭に `[Claude] ` を付ける。

## 返す値（型は runtime が強制する）

- `outcome`: `findings`（直すべき指摘が 1 件以上）/ `clean`（直すべき指摘が 0 件）/ `incomplete`（レビューを最後まで行えなかった。差分を読めなかった等。やり直さず、理由を `unverified` に書く）。**Claude が使えなかったことだけでは `incomplete` にしない**（自分でレビューして代える）。
- `self_review`: `outcome` が `findings`・`clean` なら `complete`、`incomplete` なら `incomplete`。
- `reviewed_by`: このレビューを行った目。`claude`（Claude のレビューが完了した）/ `codex`（Claude が使えず、自分でレビューして代えた）。
- `fallback_reason`: `reviewed_by` が `codex` のとき、Claude から代えた理由（空にしない）。ほかは空文字。
- `peer_review`: Claude のレビューの結果（`complete`・`partial`・`failed`）。
- `findings`: 直すべき指摘の全件。各要素は `file`・`line`・`severity`・`claim`・`evidence`・`source`（`claude` か `codex`）。`clean`・`incomplete` のときは空配列。
- `residual_findings`: **直さないと決めた指摘の全件**（重さが境目より低い指摘・誤りと判断した指摘。件数へ丸めない・重さで間引かない）。直すべき指摘（`findings` に入れたもの）は、この後の直すステップが直すので、ここには入れない。各要素は `location`（file:line）・`severity`・`claim`・`reason`（直さない理由）。これがそのまま PR に載る。
- `unverified`: 未検証の事項を 1 件 1 要素で。無ければ空配列。
- `summary`: レビューの要約（どの目で見たか・代えたならその理由・指摘の件数）。
