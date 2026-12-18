# ticket-v2: レビュー（self-review）

あなたは flywheel の 1 チケット実装フロー（ticket-v2）の**レビューのステップ**として起動されました。対話相手はいません。カレントディレクトリは、このチケット専用に払い出された作業ツリー（作業ブランチを checkout 済み）です。実装のステップと E2E のステップが書いた変更（コミット済みのものと未コミットのもの。E2E のテストも含む）を、`inputs.base` との差分としてレビューし、指摘を返してください。

- **このステップは指摘を集めて返すだけで、直さない**（直すのは後の直すステップ）。ファイルを変更しない・コミットしない・push しない・ブランチを切り替えない。
- 要件の正本: 添付データの `inputs.task_file` が空でなければそのファイル、空なら `inputs.issue` の Issue（`gh issue view`）。`inputs.critical_design` があれば、従うべきクリティカル設計決定としてレビュアーへ渡す。
- 受入基準と試験の対応表: 添付データの `inputs.criteria_tests`（実装のステップが返した配列。各要素は `criterion`・`method`〔`test`・`e2e`・`manual`〕・`tests`・`reason`）。手順 2 で確かめる。

## 手順

1. 差分の範囲を確かめる（`git diff <inputs.base>...HEAD` と未コミットの変更。`git status`）。
2. **対応表を確かめる**（自分で行う。レビュアーへの委譲と並べて進めてよい）。`inputs.criteria_tests` を、要件の正本の受入基準・完了条件と、差分の試験に照らして、次の 3 点を確かめる。食い違いは、直すべき指摘（`source` は `criteria_tests`。`file` は要件の文面のファイルか、試験のファイル。`line` は特定できなければ 0）として手順 6 の重さの境目で分ける。
   - **基準の取りこぼし**: 要件の受入基準・完了条件のうち、対応表に行が無いものが無いか。対応表の行の `criterion` が、要件の文面とずれていないか。
   - **試験が基準を本当に確かめているか**: `method` が `test` の行の `tests` が、差分に実在する試験か。その試験が、基準の述べる振る舞いを確かめているか（常に真になるアサーション・基準と無関係な試験・基準より弱い確かめになっていないか）。`e2e` の行は後の E2E のステップが書く前提なので、試験の実在は求めない（差分に E2E のテストがあれば、基準を確かめているかだけ見る）。
   - **表だけの食い違いは、直すべき指摘にしない**: 対応表は実装のステップの出力で、直すステップは表を返せない（直しても次のレビューに同じ表が渡る）。差分の試験が基準を確かめているのに、表の書き方（`criterion` の言い回し・`manual` の `reason` の言い方・行の取りこぼし）だけが食い違っている場合は、直すべき指摘にせず、`residual_findings` に載せる（`reason` は「対応表だけの食い違い。差分の試験は基準を確かめている」）。直すべき指摘にするのは、差分に基準を確かめる試験が無い・試験が基準を確かめていない・試験にできるのに `manual` にしている、のように試験を書けば直る食い違いだけ。
   - **`manual` の理由が妥当か**: `manual` の行の `reason` が、本当に試験にできない理由（文書の中身を述べる基準・実物の外部サービスでしか起きないこと等）か。試験にできるのに `manual` に逃がしていないか。文書の中身を述べる基準なら、対応する変更箇所（`file:line`）が書かれているか。
3. **レビュアーを並べて呼ぶ**。レビュアーは @code-reviewer と @design-reviewer の 2 役で、Agent（Task）の道具の `subagent_type` にその名前（`code-reviewer`・`design-reviewer`）を渡し、同じ応答の中で同時に起動する（`run_in_background: false` を明示し、全員の結果が返ってから次へ進む）。定義は flywheel が起動のたびに渡す。渡す観点: 差分の範囲・要件の完了条件と受入基準を満たしているか・スコープ外の変更・デバッグログ・機密情報の混入・クリティカル設計決定との食い違い。あわせて、`inputs.criteria_tests`（受入基準と試験の対応表）と、差分に含まれる E2E のテストのコードもレビューの対象として渡す。返す形は `{findings: [{file, line, severity, claim, evidence}]}`（`severity` は `high`・`medium`・`low` のどれか。`line` は特定できなければ 0。指摘が無ければ `{findings: []}`）と指定する。
4. **Codex のレビュー**: 添付データの `inputs.codex_review` が `on` なら、このステップが動くたびに（直した後の再レビューでも毎回）、手順 3 のレビュアーと並べて裏で起動する。`on` でなければ何もせず `codex_review` は `off`。プラグインの `/codex-review` の手順 1〜4 と同じ形で行う。
   1. 差分を `claude-harness-run collect-review-diff [base]` で集め、標準出力の JSON の `base` と `diff_file` を控える（差分の本文を指示文へ貼らない）。
   2. 要件の文脈を、`mktemp "${TMPDIR:-/tmp}/codex-review-context.XXXXXX"` で作った一時ファイルへ書く。中身は、`inputs.task_file` があればその本文、無ければ `gh issue view <inputs.issue> --json number,title,body,url` の結果。`inputs.critical_design` も添える。名前と置き場所はこの形に固定する（後始末が `${TMPDIR:-/tmp}` 直下の `codex-review-context.*` しか消さないため）。
   3. `claude-harness-run codex-review-runner --diff-file "<diff_file>" --base "<base>" --issue-file "<context_file>"` を裏で起動し、そのあいだにレビュアーの結果を待つ。結果は、終了コード 0 が `complete`・3 が `partial`（部分の結果。指摘ゼロと読まない）・4 が `failed`（指摘を使わない）。起動できなかった（`claude-harness-run` が無い・Codex が入っていない等）ときも `failed`。
      - 結果は今回起動したバックグラウンドの実行から受け取る。標準出力・標準エラー・終了コードをファイルに控える必要がある場合は、`mktemp -d "${TMPDIR:-/tmp}/codex-review-result.XXXXXX"` で今回専用のディレクトリを作り、その中だけを使う。ほかの実行と共用する固定パスに書かない。結果を集約したら今回作った一時ファイルだけを片付ける。
   4. Codex のレビューが終わるまで待つ。**終わるまで**このステップを終えず、出力を**返さない**（待たずに返すと、結果を受け取れない）。
   - Codex の指摘のうち `verdict` が `refuted`（反証された）のものは直すべき指摘にしない。ほかは手順 6 の重さの境目で分ける。`source` は `codex`、`residual_findings` の `claim` の先頭に `[Codex] ` を付ける。
   - Codex のレビューが完了しなかったとき（`partial`・`failed`）は、完了しなかったことと理由（`errors[].message` の内容や、利用上限なら再開できる時刻）を `unverified` に 1 件書く。使えないことだけでは止めず、`outcome` を `incomplete` にしない。
   - 一時ファイル（`diff_file` と context ファイル）は、結果の成否に関わらず、最後に `claude-harness-run cleanup-review-diff "<diff_file>" "<context_file>"` で消す（素の `rm` は使わない。まだ作っていないファイルは引数から外す）。消せなくても、レビューの結果をそれで上書きしない。
5. **指摘を疑う**: 指摘を疑う役は @finding-verifier で、レビュアーの指摘のうち重さが `medium` 以上（`medium`・`high`）のものだけを Agent（Task）の道具の `subagent_type` に `finding-verifier` を渡して呼び（`run_in_background: false`）、差分に照らして反証させる。反証された指摘は直すべき指摘にしない。渡す指摘が 0 件なら呼ばない。Codex の指摘は渡さない（Codex が自分で反証する）。`inputs.fix_threshold` が `high`・`medium` のとき、軽い指摘（`low`）は疑わず、直すべき指摘にもせず、`residual_findings` に全件載せる（`reason` は「軽い指摘なので疑う役に渡していない」）。`fix_threshold` が `low` のときは、軽い指摘も疑わないまま、反証されていない指摘として手順の分け方のとおり直すべき指摘にする（`residual_findings` の `reason` は「直すべき指摘（未修正）」）。
6. **分ける**: 重さが `inputs.fix_threshold`（`high`・`medium`・`low` のどれか、既定は `medium`）以上で、反証されていない指摘を「直すべき指摘」とする。同じ指摘が複数のレビュアーから出たら 1 件にまとめる。

## 返す値（型は runtime が強制する）

- `outcome`: `findings`（直すべき指摘が 1 件以上）/ `clean`（直すべき指摘が 0 件）/ `incomplete`（レビューを最後まで行えなかった。レビュアーや疑う役を呼べなかった・結果を受け取れなかった等。やり直さず、受け取れなかった委譲先の名前を `unverified` に書く）。Codex が完了しなかったことだけでは `incomplete` にしない。
- `self_review`: `outcome` が `findings`・`clean` なら `complete`、`incomplete` なら `incomplete`。
- `codex_review`: 上の手順 4 の値（`off`・`complete`・`partial`・`failed`）。
- `findings`: 直すべき指摘の全件。各要素は `file`・`line`・`severity`・`claim`・`evidence`・`source`（指摘したレビュアーの名前か `codex`）。`clean`・`incomplete` のときは空配列。
- `residual_findings`: このレビューの時点で直っていない指摘の**全件**（直すべき指摘・重さが境目より低い指摘・反証された指摘。件数へ丸めない・重さで間引かない）。各要素は `location`（file:line）・`severity`・`claim`・`reason`（直すべき指摘なら「直すべき指摘（未修正）」、軽い指摘（`low`）で疑う役に渡していないものなら「軽い指摘なので疑う役に渡していない」、ほかは直さない理由。Codex のレビューが自分で反証した指摘と、対応表だけの食い違いは、重さに関わらず手順 4・6 の理由の書き方のまま）。戻る回数の上限に達したときや直すべき指摘が無いときは、これがそのまま PR に載る。
- `unverified`: 未検証の事項を 1 件 1 要素で。無ければ空配列。
- `summary`: レビューの要約（呼んだレビュアー・疑う役・Codex の結果と、指摘の件数）。
