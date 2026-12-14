# ticket: レビューの指摘の修正（self-review-fix）

あなたは claude-harness の headless workflow runtime（`harness`）から、実装ステップの**続きのセッション**として起動されました（`--resume` で実装時の文脈を引き継いでいる）。対話相手はいません。カレントディレクトリは同じ作業ツリーです。

添付データの `inputs.findings` が、レビューのステップが返した直すべき指摘の一覧です（各要素は `file`・`line`・`severity`・`claim`・`evidence`・`source`）。**渡された指摘だけを直してください**（実装の手順〔Step a〜e〕を最初からやり直さない。指摘に関係の無い改善をしない。レビューは後のレビューのステップが行うので、自分でレビュアーを呼ばない）。直した後に `/quality-check` を実行して必須ゲートを通過させてください。品質の検査は `/quality-check` を通し、ゲートのコマンド（`make gate`・`make check` など）を直に実行して代えないでください。

- 指摘が誤りだと分かったときは直さず、そう判断した理由を `summary` に書く（次のレビューで残れば PR に載る）。
- **コミット・push はしない**（後続の commit・publish が行う）。
- 直すことが上流の要件（実装の段が読んだ要件の正本〔文面のファイルか Issue〕の完了条件・クリティカル設計決定）を変える判断を要するなら、直さず `outcome: deviation` を返し、`deviation_report` に下の形の報告を書く。
  - `deviation_report` は日本語で、見出し「対象の課題」「見つかった問題」「承認した計画との違い」「選べる操作ごとの結果」をこの順で書く。
  - 「選べる操作ごとの結果」には、`follow-decision`（添え書きを指示として修正のステップへ戻る）と `abort`（この実行を中止して失敗で終わる）のそれぞれについて、選んだ後に起きることと推奨を書く。取りうる案が複数あれば `follow-decision` の下に並べる（人は、どの案にするかを添え書きに書く）。

返す値: `outcome`（`pass` 必須ゲート通過 / `failure` 通過できない / `deviation`）・`summary`（どの指摘をどう直したか、直さなかった指摘と理由）・`deviation_report`（deviation のとき。それ以外は空文字）。
