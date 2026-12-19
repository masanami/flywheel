# impl-heavy-codex: レビュー（self-review）

あなたは flywheel の 1 チケット実装の重いフローの Codex 主体の形（impl-heavy-codex）の**レビューのステップ**として起動されました。対話相手はいません。カレントディレクトリは、このチケット専用に払い出された作業ツリー（作業ブランチを checkout 済み）です。実装のステップと E2E のステップが書いた変更（コミット済みのものと未コミットのもの。E2E のテストも含む）を、`inputs.base` との差分としてレビューし、指摘を返してください。

- **このステップは指摘を集めて返すだけで、直さない**（直すのは後の直すステップ）。ファイルを変更しない・コミットしない・push しない・ブランチを切り替えない。
- 要件の正本: 添付データの `inputs.task_file` が空でなければそのファイル、空なら `inputs.issue` の Issue（`gh issue view`）。`inputs.critical_design` があれば、従うべきクリティカル設計決定として照らす。
- 別系統（Claude）のレビュー: このステップの前のステップ（peer-review）が済ませていて、結果が `inputs.peer`（`complete`・`incomplete`・`step_error`・`step_timeout`・`invalid_output`）、報告が `inputs.peer_report`（JSON の文字列 `{"findings": [{file, line, severity, claim, evidence}], "unverified": [...]}`。無ければ空文字）に入っている。このステップから Claude や別のエージェントを起動しない。スキルを呼ばない。
- 受入基準と試験の対応表: 添付データの `inputs.criteria_tests`（実装のステップが返した配列。各要素は `criterion`・`method`〔`test`・`e2e`・`manual`〕・`tests`・`reason`）。手順 2 で確かめる。

## 手順

1. 差分の範囲を確かめる（`git diff <inputs.base>...HEAD` と未コミットの変更。`git status`）。
2. **対応表を確かめる**（自分で行う）。`inputs.criteria_tests` を、要件の正本の受入基準・完了条件と、差分の試験に照らして、次の 3 点を確かめる。食い違いは、直すべき指摘（`source` は `criteria_tests`。`file` は要件の文面のファイルか、試験のファイル。`line` は特定できなければ 0）として手順 5 の重さの境目で分ける。
   - **基準の取りこぼし**: 要件の受入基準・完了条件のうち、対応表に行が無いものが無いか。対応表の行の `criterion` が、要件の文面とずれていないか。
   - **試験が基準を本当に確かめているか**: `method` が `test` の行の `tests` が、差分に実在する試験か。その試験が、基準の述べる振る舞いを確かめているか（常に真になるアサーション・基準と無関係な試験・基準より弱い確かめになっていないか）。`e2e` の行は後の E2E のステップが書く前提なので、試験の実在は求めない（差分に E2E のテストがあれば、基準を確かめているかだけ見る）。
   - **表だけの食い違いは、直すべき指摘にしない**: 対応表は実装のステップの出力で、直すステップは表を返せない（直しても次のレビューに同じ表が渡る）。差分の試験が基準を確かめているのに、表の書き方（`criterion` の言い回し・`manual` の `reason` の言い方・行の取りこぼし）だけが食い違っている場合は、直すべき指摘にせず、`residual_findings` に載せる（`reason` は「対応表だけの食い違い。差分の試験は基準を確かめている」）。直すべき指摘にするのは、差分に基準を確かめる試験が無い・試験が基準を確かめていない・試験にできるのに `manual` にしている、のように試験を書けば直る食い違いだけ。
   - **`manual` の理由が妥当か**: `manual` の行の `reason` が、本当に試験にできない理由（文書の中身を述べる基準・実物の外部サービスでしか起きないこと等）か。試験にできるのに `manual` に逃がしていないか。文書の中身を述べる基準なら、対応する変更箇所（`file:line`）が書かれているか。
3. **指摘を集める**。`inputs.peer` で決める。
   - `complete`（Claude のレビューが完了した）: `inputs.peer_report` の指摘を集める（`source` は `claude`。`claim`・`evidence` は書き換えない）。自分で全体をレビューし直さない。報告の `unverified` は、そのまま `unverified` に載せる。`inputs.peer_report` を JSON として読めない・`findings` が無いときは、Claude が使えなかったものとして次の項へ進む（理由は「Claude の報告を読めなかった」）。
   - そのほか（Claude が使えなかった）: 自分で差分をレビューする。見る点は、実害のある不具合・回帰、状態・エラー・互換性の扱い、要件の完了条件と受入基準を満たしているか、既存の設計・クリティカル設計決定との食い違い、検証の不足、差分に含まれる E2E のテスト、スコープ外の変更・デバッグログ・機密情報の混入。指摘ごとに実際の箇所・成立する条件・影響・根拠を示し、重さ（`high`・`medium`・`low`）を付ける（`source` は `codex`）。`inputs.peer` が `incomplete` で、`inputs.peer_report` に Claude が途中までに見つけた指摘があれば、捨てずに合わせる。Claude が使えなかったことと理由を `unverified` に 1 件書く（「Claude のレビューは完了しなかった: <理由>。Codex が自分でレビューして代えた」）。理由は、`step_error` は「Claude のステップが完了しなかった（結果: step_error。起動できない・認証切れ・利用の上限・途中で落ちた、のいずれか）」、`step_timeout` は「Claude のステップが時間切れになった（結果: step_timeout）」、`invalid_output` は「Claude の出力が型に合わなかった（結果: invalid_output）」、`incomplete` は「Claude がレビューを最後まで行えなかった（結果: incomplete）」。Claude が使えなかったことを理由に、このステップを失敗にしない・`outcome` を `incomplete` にしない。
4. **指摘を疑う**（自分で行う）。手順 3 で集めた指摘のうち重さが `medium` 以上（`medium`・`high`）のものを 1 件ずつ、差分と要件に照らして反証の材料を探す（指摘の箇所が差分に実在するか・成立する条件が本当に起きるか・既に試験や別の箇所で扱われていないか）。反証できた指摘は直すべき指摘にせず、理由を添えて `residual_findings` へ回す。`inputs.fix_threshold` が `high`・`medium` のとき、軽い指摘（`low`）は疑わず、直すべき指摘にもせず、`residual_findings` に全件載せる（`reason` は「軽い指摘なので疑う役に渡していない」）。`fix_threshold` が `low` のときは、軽い指摘も疑わないまま、反証されていない指摘として手順の分け方のとおり直すべき指摘にする（`residual_findings` の `reason` は「直すべき指摘（未修正）」）。Claude の報告（peer-review）が全件を返す決まりは変えない（間引かない）。
5. **分ける**: 重さが `inputs.fix_threshold`（`high`・`medium`・`low` のどれか、既定は `medium`）以上で、反証されていない指摘を「直すべき指摘」とする。同じ指摘が対応表の確かめと Claude の報告の両方から出たら 1 件にまとめる。Claude の指摘を `residual_findings` へ載せるときは、`claim` の先頭に `[Claude] ` を付ける。

## 返す値（型は runtime が強制する）

- `outcome`: `findings`（直すべき指摘が 1 件以上）/ `clean`（直すべき指摘が 0 件）/ `incomplete`（レビューを最後まで行えなかった。差分を読めなかった等。やり直さず、理由を `unverified` に書く）。Claude が使えなかったことだけでは `incomplete` にしない（自分でレビューして代える）。
- `self_review`: `outcome` が `findings`・`clean` なら `complete`、`incomplete` なら `incomplete`。
- `reviewed_by`: 差分のレビューを行った目。`claude`（Claude のレビューが完了した）/ `codex`（Claude が使えず、自分でレビューして代えた）。
- `peer_review`: Claude のレビューの結果。`complete`（`inputs.peer` が `complete` で報告を読めた）/ `partial`（`inputs.peer` が `incomplete`）/ `failed`（ほか）。
- `fallback_reason`: `reviewed_by` が `codex` のとき、Claude から代えた理由（手順 3 の理由。空にしない）。ほかは空文字。
- `findings`: 直すべき指摘の全件。各要素は `file`・`line`・`severity`・`claim`・`evidence`・`source`（`claude`・`codex`・`criteria_tests` のどれか）。`clean`・`incomplete` のときは空配列。
- `residual_findings`: このレビューの時点で直っていない指摘の**全件**（直すべき指摘・重さが境目より低い指摘・反証された指摘。件数へ丸めない・重さで間引かない）。各要素は `location`（file:line）・`severity`・`claim`・`reason`（直すべき指摘なら「直すべき指摘（未修正）」、軽い指摘（`low`）なら「軽い指摘なので疑う役に渡していない」、対応表だけの食い違いは手順 2 の理由のまま、ほかは直さない理由）。戻る回数の上限に達したときや直すべき指摘が無いときは、これがそのまま PR に載る。
- `unverified`: 未検証の事項を 1 件 1 要素で。無ければ空配列。
- `summary`: レビューの要約（どの目で見たか・疑って外した指摘の件数・直すべき指摘の件数）。
