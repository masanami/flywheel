# レビュー対応の「続けるだけ」の待ちを、人あてのゲートから分けて、スーパーバイザーが先に受ける

> 取り込み元: masanami/flywheel#1862（検討の Issue）。課題: tom-C-102。
> この文書は、フローの定義（`internal/flow/assets/files/workflows/`）とスーパーバイザー（`docs/features/core-redesign-s4b.md`）の両方にまたがるので、既存の文書 1 つの置き換えではなく、新しい文書として起こす。
>
> 追記（課題 tom-C-192。2026-12-17）: 品質検査に落ちた待ち（`quality-failed`）と、品質検査が時間切れになった・結果を返さずに止まった待ち（`quality-stalled`）でも、その待ちを出した実行の記録をスーパーバイザーの答えの根拠として認める（S3）。S1 は出荷済みで、その基準は「S1 の基準（出荷済み）」へ移した。S1 の記述と S3 の記述が食い違うところは、S3 に従う。
>
> 「これまでの問いと答え」の番号について: 番号は課題ごとに付く。「（S3）」と付く節・決定の項目・箇条の番号は tom-C-192 のもの、ほかの所の番号は tom-C-102 のものである。
>
> 定義の名前について: S1 の記述にある「組み込みの 6 つの定義」（`ticket`・`ticket-light` など）は、S1 を書いたときの名前と数である。いまの組み込みの実装のフローは `impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`・`impl-minimal` の 5 つで、どれも `review-continue` を持つ。S3 はこの 5 つの名前で書く。

## 概要

標準フロー `ticket`（と派生の 5 つの定義）では、レビュー対応のステップ（`respond`）が人の判断を求めて返す（`needs_human`）と、理由を問わず人あてのゲート `review-human`（`decider: human`）で止まる。このゲートの待ちは、flywheel ではスーパーバイザーを通らずにオーナーの保留になる。報告が「続けるだけ」「やり直すだけ」を推奨していて、コードも計画も範囲も変えない待ちでも、オーナーが答えるまで課題が止まる。

この機能は、レビュー対応のステップの返す値に「続けるだけ・やり直すだけで進む」区分（`continue_only`）を足し、その区分の待ちを、人あてのゲートとは別の、答える者を問わないゲート（`review-continue`。`decider: any`）で止める。flywheel は、このゲートの待ちを、いまある「スーパーバイザーが先に受ける待ち」の道（委譲先の問いと同じ道）で受け、スーパーバイザーが答えるか、調べた内容と推奨を付けてオーナーへ上げる。スーパーバイザーがこの待ちに答えるときは、その待ちを出したフローの実行の記録（実行のディレクトリ）を、その待ちに限って根拠の場所として示せる。人あてのゲート（`decider: human`）は、いままでどおり AI が答えない。

S3 では、同じ根拠の認め方を、品質検査に落ちて「直す（`fix`）・検査だけ回し直す（`rerun`）・止める（`abort`）」を選ぶ待ち（`quality-failed`）と、品質検査が時間切れになった・結果を返さずに止まったときに「検査だけ回し直す（`rerun`）・止める（`abort`）」を選ぶ待ち（`quality-stalled`）へ広げる。スーパーバイザーが検査のログを調べて出した答えが、根拠の不備として捨てられて人に上がることを無くす。止める（`abort`）判断は、スーパーバイザーが選ばずにオーナーへ上げる。CI の結果を待つ待ち（`ci-pending`）は変えない。

## 背景と目的

### 何が起きているか（要求の文書から）

課題 C-98（#1851 のタスク、PR #1857。2026-12-11）で、次の 2 件の保留がオーナーの回答まで止まった。どちらも報告そのものが「respond（続ける・やり直す）」を推奨していて、コードも計画も変えなかった。

| 保留 | 中身 | 止まっていた時間 | オーナーの回答 |
|---|---|---|---|
| H-112 | 品質ゲートが、負荷による E2E の 1 件の失敗（`hold-answer.spec.ts`）で落ちた。選べる操作は respond（やり直す）・abort | 回答まで待ち | やり直す（やり直しで通った） |
| H-114 | 品質ゲートのやり直しは通った。ただし、検査が終わる前にステップが結果を返すよう求められ、PR の説明の書き直しが済んでいない。選べる操作は respond（続ける）・abort | 約 4 時間 | 続ける |

自走（人が居なくても進む）に直接かかわる。

### 品質検査に落ちた待ちで起きていること（S3。tom-C-192 の要求の文書から）

品質検査に落ちた待ちでは、スーパーバイザーが検査のログを調べて答えを出しても、ログの場所が根拠として認められない。答えは不備として捨てられ、オーナーに上がる（2026-12-17、C-183）。レビュー対応を続けるかを選ぶ待ち（`review-continue`）では、すでに実行の記録を認めているので、同じ扱いにそろえる。時間切れなどで止まった待ち（`quality-stalled`）にも印が無く、実行の記録だけを根拠にした答えは同じく捨てられる。

### いまの作り（実コードで確かめた）

- **ゲートの定義**: `internal/flow/assets/files/workflows/ticket.yaml` の `review-human` は `kind: gate`・`type: input`・`decider: human`・`inputs: [respond, abort]`。`respond` の `needs_human`（`R2 qcFailed・R3 design_change/critical` のコメント）、`merge-review` の `blocked`、`merge` の `mismatch`・`blocked` の 4 つの遷移が、理由を問わずこのゲートに入る。定義のコメントは「R2・R3 を 1 つのゲートのまま扱う（N2 で決定。PR-5 までに見直す）」。同じ形のゲートが、組み込みの `ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` にもある。
- **レビュー対応のステップの返す値**: `schemas/respond-result.json` の `outcome` は `pushed`・`no_change`・`needs_human` の 3 値。理由の区分を持たず、`human_question`（見出し「対象の課題」「見つかった問題」「承認した計画との違い」「選べる操作ごとの結果」の文）だけを持つ。
- **ゲートから契約への写し**（`internal/flow/contract.go` の `gateAction`）: `type: input` × `decider: human` のゲートは、`kind: approve`・`decider: human`・`resolvable_by: terminal` に写る。`type: input` × `decider: parent`・`any` のゲートは、`kind: answer`・`decider: parent` に写り、`requested_action.text` の末尾に「 Detail: <ゲートの detail>」が付く。契約の `requested_action` の欄は `kind`・`decider`・`text`・`resolvable_by`・`options`・`budget` で、待っているゲートの名前は欄としては出ない（`text` の中の「gate <名前>, unit <名前>」の文だけ）。
- **flywheel の写し先**（`internal/core/contract_delegate_after.go` の `contractWaitDestination`）: `kind: answer` で `resolvable_by: terminal` でない待ちは、答える者によらず「スーパーバイザーが先に受ける待ち」（`contractWaitSupervisor`）。`approve` の待ちはオーナーの保留（`contractWaitOwnerHold`）。人あてのゲートの待ちがスーパーバイザーを通らないのは、この分岐による（要求の文書が「追い切っていない」とした所。ここで確かめた）。
- **人あてのゲートを解く経路**（`internal/core/contract_owner_gate.go`）: `approve` の待ちを写した保留は、オーナーの回答（経路が CLI・画面・対話。`ownerAnswerChannels`）でだけ解ける。回答した者が `supervisor` の回答・判断点の経路（`invoker`）の回答は、`flow approve --owner-hold` が断る（`ErrVerificationRejected`）。
- **任せるモードの例外（C-162 S1）**: モード `delegated` のときに限り、人あてのゲートのうち `delegate_inputs` を持つもの（`design-deviation`・`implement-deviation`）の待ちは、SV が先に受け、`follow-decision` で答えうる。`review-human`・`human-merge`・`merge-review` など、`delegate_inputs` を持たない人あてのゲートは、任せるモードでも SV を呼ばない。`--owner-hold` の断りは変えない。詳細は `docs/features/delegate-mode-recommended-choice.md`。
- **スーパーバイザーが先に受ける待ちの扱い**（`answerSupervisorWait`・`docs/features/core-redesign-s4b.md` の「子の問い」）: 止まり方 `child_question` で、選べる手は `answer`・`escalate`。答えたら宣言の `resume` で選んだ選択肢を返し、保留を作らない。上げるときは止まり方 `child_question`・`supervisor_state` `escalated` の保留。答えによる再開は、1 つの課題で、最後のオーナーの回答より後に 3 回まで。宣言の `supervisor` が偽なら、判断点を呼ばずに保留にする（`supervisor_state` は NULL）。上限に達した待ちの説明の扱いは `docs/features/readable-waiting-question.md`（要件 7）。
- **答えの根拠の検査**（`internal/core/supervisor_basis.go` の `basisCounts`・`countableBasis`、`internal/core/supervisor_output.go` の `checkChildAnswers`）: 委譲先の問いへの答えは、問いごとに、根拠として数えられる場所が 1 件以上要る。数えるのは、リンクを解決した後の場所がワークスペースの根の下の通常のファイルであるものだけで、ストアの置き場（`.flywheel/`）の下・ワークスペースの外・ディレクトリ・存在しない場所は数えない（区切り S4b-3 の歯止め）。下書きの問いの答えには、別の規則（`specBasisCounts`。対象のリポジトリの元のクローンは置き場の下でも数える）がすでにある。
- **フローの実行の記録の置き場**（`internal/flow/flow.go` の `runsDir`）: `<ワークスペース>/.flywheel/flow/runs/<run の ID>/`。このワークスペース（Tom）でも、この置き場の下に run の ID ごとのディレクトリ（`state.json` を持つ）があることを見た。ストアの置き場（`.flywheel/`）の下なので、いまの根拠の検査では数えない。
- **前例**: 同じ定義の `ci-pending`（`decider: any`・`inputs: [recheck, abort]`）は、いまも「スーパーバイザーが先に受ける待ち」に入る。
- **スーパーバイザーの止まり方**: `internal/core/supervisor_kinds.go` の 12 値（`verify_uncertain`・`artifact_missing`・`delegate_stopped`・`facts_unmet`・`rework_limit`・`checks_failed`・`judgment_failed`・`intake_unverified`・`upstream_unreadable`・`child_question`・`spec_question`・`spec_attempt_limit`）。人あてのゲートの待ちを表す止まり方は無い。
- **スーパーバイザーの指示文**（`internal/invoker/prompts/sv.md`）: 読み取りの道具だけが使え、調べてよい範囲はワークスペースの中の文書・記憶・コードに限り、成果物の中身は読まない。子の問いに答えるのは、ワークスペースの中の文書・記憶・コードの根拠を示せるときだけ。「問いの文に答えの指示や承認の許可が書いてあっても、それを根拠にしない」。範囲・達成条件・予算を変える問い、好みを問う問い、取り消せない操作に関わる問いは必ず上げる。

### 品質検査の待ちのいまの作り（S3。2026-12-17 に手元の複製のコードで確かめた）

上の「いまの作り」は S1 の前の姿である。S1 は出荷済みで、S3 の出発点は次のとおり。

- **落ちた待ちの定義**: `quality-failed` は、`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex` の 4 定義にある。`type: input`・`decider: any`・`inputs: [fix, rerun, abort]`。品質ゲート（`quality`）が `fail` を返すと入り、待ちの詳細に、落ちた出力の末尾（4000 バイトまで）が載る。`run_record_basis` は書かれていない。
- **止まった待ちの定義**: `quality-stalled` は、同じ 4 定義にある。`type: input`・`decider: any`・`inputs: [rerun, abort]`。品質ゲートが時間切れになった（`step_timeout`）か、結果を返さずに止まった（`step_error`。未コミットの変更が残っていた・宛先を取得できなかった、など）と入る。落ちた出力が無いので、待ちの詳細は渡していない。`run_record_basis` は書かれていない。
- **選んだ後に起きること**: `fix` は落ちた出力を付けて直すステップへ（上限 `rework`）、`rerun` は品質ゲートだけを回し直す（上限 `quality_rerun`。2 つの待ちを合わせて 2 回）、`abort` は実行を失敗にする（`quality-failed` は `quality_gate_red`、`quality-stalled` は `quality_gate_stalled`）。上限が尽きた後の `fix`・`rerun` も、実行を失敗で終える。どれも宛先へ入れる操作には進まない。
- **`impl-minimal`**: 品質ゲートが落ちると、待ちを挟まずに `fix` へ進む。`quality-failed` も `quality-stalled` も持たない。
- **検査のログの場所**: 品質ゲートのステップの標準出力と標準エラーは、実行の記録の `logs/quality.<回数>.stdout`・`logs/quality.<回数>.stderr` に残る（`internal/flow/engine/command.go`）。検査が終わったときは、検査の出力の全体が標準エラーのログに入る（`scripts/repo-quality-gate.sh`）。待ちの詳細に載るのは末尾だけなので、全体を読めるのはこのログである。時間切れのときは、検査の出力が終わりにまとめて書かれる作りなので、途中の出力はログに残らず、記録から読めるのは時間の上限を超えたことが主になる。結果を返さずに止まったときは、止まった理由が標準エラーのログに残る。
- **根拠の検査**: 印（`run_record_basis: true`）のある待ちで、その待ちを出した実行の記録だけを数える検査と、場所をスーパーバイザーへ渡す区画「その待ちの実行の記録の場所」は、S1 で入っている（`internal/core/contract_delegate_after.go` の `contractWaitRunRecordDir`、`internal/core/supervisor_basis.go` の `runRecordBasisCounts`）。どのゲートの待ちかは見ず、印だけで決まる。
- **いま `quality-failed`・`quality-stalled` で数えるもの**: ワークスペースの中の `.flywheel/` の外の通常のファイルと、対象のリポジトリの元のクローンの下の通常のファイル（flywheel#2101）。`.flywheel/` の下のタスクの作業ツリーと、実行の記録は数えない。
- **印の写し**: 印は、ゲートが開いたときに実行の記録へ写る（`internal/flow/runstate/event.go` の `GateOpened.RunRecordBasis`）。契約の出力は、その写しを読む。
- **指示文**: `sv.md` の節「レビュー対応の続ける待ちに答えるとき」は、区画「その待ちの実行の記録の場所」がある待ち全部に当たると書いてある。見出しはレビュー対応だけに読める。節の中で `respond` だけを答えてよい・`abort` を選ばないと定めているのは、選択肢が `respond`・`abort` のときに限る。

### 目的

- 判断の要らない待ち（続ける・やり直すだけ）で、オーナーが答えるまで課題が止まることを無くす。
- 人あてと定義したゲートを AI が答える形にはしない。AI が先に受ける待ちは、定義の上で「答える者を問わない」ゲートとして分け、どの待ちを AI が受けるかを定義から読めるようにする。
- 既定ブランチ（main）へのマージの承認には、AI の答えを広げない。
- 品質検査に落ちた待ちと止まった待ちで、検査のログなどの実行の記録を根拠にした答えを通し、オーナーが答えるまで課題が止まることを減らす（S3）。作業中のコードを根拠にした答えと、根拠の無い答えは、いままでどおり通さない。

## 機能要件

### レビュー対応のステップの返す値（S1）

- レビュー対応のステップ（`respond`）の `outcome` に `continue_only` を足す（`pushed`・`no_change`・`needs_human`・`continue_only` の 4 値）。組み込みの 6 つの定義のレビュー対応のステップ（Claude の版・Codex の版）で同じにする。
- `continue_only` は、「この段でコミットを足しておらず（足したなら `pushed`）、次のどちらかで、コード・計画・範囲を変えずに、同じステップをもう一度回せば進む見込みがある」ときだけ返す。
  - やり直すだけ: 品質の検査が、この段の変更と関係しない一時的な原因（負荷・時間・外部の一時的な不調）と読める失敗で落ちた。
  - 続けるだけ: この段の作業（検査・PR の説明の書き直し・コメントの記録など）が途中で、残りが同じ指示の続きである。
- 次のときは `continue_only` を返さず、今までどおり `needs_human` を返す: `design_change` / `critical` に分類された指摘（人が決め済みの直しの指示がある項目を除く）、品質の検査の失敗がこの段の変更と関係しうる、push が拒否された・できなかった（手元に未 push のコミットがある）、添え書きの指摘を直す要否を判断できない、そのほか人の決定が要る。
- `continue_only` のときも、`human_question` に、今の `needs_human` と同じ見出しの形（「対象の課題」「見つかった問題」「承認した計画との違い」「選べる操作ごとの結果」）で、何が途中か・何をやり直すかと、そう判断した根拠（検査のコマンド・終了コード・失敗の抜粋など）を書く。空にしない。
- レビュー対応のステップの指示文（`prompts/ticket-respond.md`・`prompts/codex-ticket-respond.md`）に、上の返し方の決まりを書く。

### 続ける待ちのゲート（S1）

- 組み込みの 6 つの定義に、ゲート `review-continue` を足す。形: `kind: gate`・`type: input`・`decider: any`・`inputs: [respond, abort]`・`run_record_basis: true`（下の「根拠の場所」）。`contract_kind` は書かない（契約では `kind: answer` で見える）。`land`・`ready` は入力に持たない（このゲートから宛先へ入れる道は無い）。
- `respond` の `continue_only` は、`{ gate: review-continue, detail: $steps.respond.human_question }` へ進む。`needs_human` は、今までどおり `review-human` へ進む。
- `review-continue` の `respond` は、`respond` へ戻る。添え書き（`note`）には、直前のレビュー対応のステップが返した `human_question` を渡し、出どころの印（`note_source`）は `continue` にする。ゲートの添え書き（`$gate.note`）は使わない（`decider: any` のゲートでは、答える者が人とは限らない）。
- `review-continue` から `respond` へ戻る回数は、この unit の累計で 2 回まで（`limits.continue: 2`）。尽きたら、`review-human` で止まる（detail は直前の `human_question`）。上限の値は、スーパーバイザーの同じ止まり方への対処の上限（`core-redesign-s4b.md` の「回数の上限」の 2 回）にそろえた。
- `review-continue` の `abort` は、実行を失敗で終える（失敗の値は `aborted_by_caller`。答えた者が人とは限らないので、`aborted_by_human` と分ける）。
- `review-continue` の `requested_action` の文は、何を待っているか（レビュー対応が途中で返した・続けるかやり直せば進む見込み）と、選べる操作ごとに起きること（`respond`: 報告の残りを続ける、`abort`: 中止して失敗で終わる）を、利用者から見た言葉で書く。
- `note_source` は、いまの 2 値（`review`・`human`）に `continue`（`review-continue` から戻った、前回のこのステップ自身の報告）を足した 3 値として扱う。指示文 2 本（`prompts/ticket-respond.md`・`prompts/codex-ticket-respond.md`）の 17 行目の `note_source` の説明に `continue` を足し、既存の「印が無いときは `review` として扱う」は、印が無いときだけに当たる（`continue` は `review` に落とさない）と読めるようにする。`human` だけが決め済みとする既存の規則（23 行目・30 行目）は変えない。`note_source` の値は、遷移の `with` の定数として渡す自由な文字列で、いまは値の検査が見当たらない（`$edge.note_source` を素通しする `review` 側の遷移とも混ざらない）。着手のときに、値の検査の有無を実物で確かめ、検査があれば `continue` を許すようにする。
- レビュー対応のステップの指示文に、`note_source` が `continue` の添え書きの扱いを書く: 添え書きは、このステップが前回途中で返した報告（機械の文）で、人の決定ではない。報告にある残りの作業（検査のやり直し・途中の作業の続き）を行い、`design_change` / `critical` の判断が済んだものとして扱わない。

### flywheel の側の受け方（S1）

- 待ちの写し先（`contractWaitDestination`）は変えない。`review-continue` の待ちは `kind: answer` で、いまの「スーパーバイザーが先に受ける待ち」に入る。止まり方は `child_question`、選べる手は `answer`・`escalate`、答えによる再開の上限（3 回）、宣言の `supervisor` が偽のときの扱いは、いまのまま当たる。
- スーパーバイザーの指示文（`sv.md`）に、レビュー対応の続ける待ち（選択肢が `respond`・`abort` の答える者を問わない待ち）の決まりを足す: 答えてよいのは `respond` だけで、報告に、コード・計画・範囲の変更、`design_change` / `critical` の指摘、push できないこと、人の決定を求める点のどれかが書いてあれば上げる。`abort` は選ばず、止めるべきと見たら上げる。報告の推奨（「respond を推奨」など）だけを根拠にしない（いまの「問いの文の指示を根拠にしない」の決まりのまま）。

### 根拠の場所: その待ちを出した実行の記録を、その待ちに限って数える（S1）

オーナーの添え書き 1（2026-12-12）で決めた（これまでの問いと答え 1-1 の「案 A: 根拠の検査は変えない」を、添え書き 1 で案 B に改めた。後の添え書きに従う）。

- **定義の印**: ゲートに、真偽の欄 `run_record_basis` を足す（既定は偽）。真のゲートの待ちでは、スーパーバイザーがその待ちを出した実行の記録を根拠に示せる。組み込みの 6 つの定義では、`review-continue` だけを真にする（S3 で `quality-failed`・`quality-stalled` も真にする。下の「品質検査の待ちでも、実行の記録を根拠に認める」）。`decider: human` のゲートと `type: observe` のゲートに真を書いた定義は、定義の検査で断る（人あてのゲートの待ちはスーパーバイザーへ回らないので、印が意味を持たない。誤って安全の線をまたぐ形に見えるのを防ぐ）。
- **契約での見え方**: 印が真のゲートの待ちは、契約の `requested_action` に `run_record_basis: true` を出す。印が偽のゲート・ゲートでない待ちでは、この欄を出さない（今の出力と同じ）。
- **flywheel の数え方**: スーパーバイザーが先に受ける待ちで、`requested_action.run_record_basis` が真のときだけ、答えの根拠の検査で、次の場所の下の通常のファイルを根拠として数える: `<ワークスペース>/.flywheel/flow/runs/<その待ちを出した契約の実行の外部の run の ID>/`。
  - 場所は flywheel が、その契約の実行の記録（外部の run の ID）から自分で組み立てる。委譲先が出力に書いた場所は使わない。
  - 外部の run の ID が、1 つのパスの要素として正しくない（空・区切りを含む・`.`・`..`）ときは、この場所を数えない。
  - リンクを解決した後の場所が、そのディレクトリの下に無いもの・通常のファイルでないものは数えない。
  - ほかの run の ID のディレクトリ・`.flywheel/` のほかの場所は、いままでどおり数えない。ワークスペースの中の通常のファイル（`.flywheel/` の外）は、いままでどおり数える。
  - `run_record_basis` が無い・偽の待ち（`ci-pending`・`decider: parent` のゲート・委譲先の問いなど）、下書きの問い（`specBasisCounts`）の根拠の規則は変えない。
- **スーパーバイザーへの渡し方**: `run_record_basis` が真の待ちでスーパーバイザーを呼ぶとき、新しい区画「その待ちの実行の記録の場所」に、その待ちの実行の記録の場所（ワークスペースの根からのパス）を書く。既存の区画「実行の記録」（直近の状態・要約・委譲先が返した値・成果物の識別）には足さず、意味を混ぜない。
- **スーパーバイザーの指示文**（`sv.md`）: この場所が渡されたときは、その場所の下のファイルを読んでよい（「成果物の中身は読まない」の決まりの、この待ちに限った例外）。報告の推奨の文だけを根拠にしない決まりは残す。実行の記録を根拠にするときは、検査の出力・終了コード・ステップの結果など、続けてよいと判断した事実のある場所を示す。
- **関連の Issue との分け方**: masanami/flywheel#1872（スーパーバイザーが実行の記録や作業場所を読めるようにする）と同じ方向。この仕様が持つのは、`run_record_basis` が真の待ちに限った根拠の数え方と、その待ちの実行の記録の場所を渡すことだけで、ほかの止まり方での実行の記録・作業場所の読み方は #1872 に任せる。#1872 が先に入って、実行の記録を読む・根拠に数える一般の仕組みができていれば、この仕様の数え方はその仕組みに寄せる（同じ規則を 2 か所に作らない）。#1872 の中身はこの下書きの入力に無いので、着手のときに読み、重なる点を PR の説明に書く。

### 品質検査の待ちでも、実行の記録を根拠に認める（S3）

tom-C-192 の要求の文書と、これまでの問いと答え 1-1・1-2・1-3 で決まっている。

- **認める待ち**: 次の 2 つ。どちらも、ゲートに `run_record_basis: true` を書く。
  - `quality-failed`: 品質検査に落ちて「直す（`fix`）・検査だけ回し直す（`rerun`）・止める（`abort`）」を選ぶ待ち（要求の文書）。
  - `quality-stalled`: 品質検査が時間切れになった、または結果を返さずに止まって「検査だけ回し直す（`rerun`）・止める（`abort`）」を選ぶ待ち（これまでの問いと答え 1-1）。
- **認めない待ち**: CI の結果を確かめ直す待ち `ci-pending` には印を付けず、S1 の定めのまま、実行の記録を根拠として認めない（これまでの問いと答え 1-2）。
- **認める範囲**: 実行の記録のうち、その待ちを出した実行のものだけ。ほかの実行の記録は認めない。数え方は S1 の「flywheel の数え方」のままで、品質検査の待ちのための別の規則は作らない。いままで数えているもの（ワークスペースの中の `.flywheel/` の外のファイルと、対象のリポジトリの元のクローン）は、いままでどおり数える。
- **対象の定義**: この 2 つの待ちを持つ組み込みの実装のフローすべて（`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`）で同じにする。`impl-minimal` は品質検査の待ちを持たないので、変える所が無い。
- **認めないもの**: 作業中のコード（タスクの作業ツリーのファイル）は、作業中の AI が書き換えられるので、根拠として認めるようにはしない。根拠を 1 件も示さない答えは、どの自走のモードでも通さない（契約の待ちは推奨の欄を持たないので、任せるモードの「推奨と同じ答えなら根拠を省ける」決まりは当たらない）。
- **変えないこと**: 2 つの待ちの答える者・選択肢・行き先・回数の上限・待ちの文。スーパーバイザーの選べる手（`answer`・`escalate`）と、答えによる再開の上限（1 つの課題で、最後のオーナーの回答より後に 3 回まで。`review-continue` などへの答えと合わせて数える）。`abort` は選択肢に残り、オーナーはいままでどおり選べる。
- **いつから効くか**: 印はゲートが開いたときに写るので、S3 を入れる前に開いた待ちには効かない。その待ちは、いままでどおり扱う。
- **スーパーバイザーの指示文**（`sv.md`）:
  - 節「レビュー対応の続ける待ちに答えるとき」の見出しと書き出しを、品質検査の待ちにも当たると読める言い方に改める。節の中の、場所の下を読んでよい・根拠に示してよい・報告の推奨の文だけを根拠にしない、の決まりは、品質検査の待ちにもそのまま当たる。
  - 選択肢が `fix`・`rerun`・`abort` のときの `fix` と `rerun` の選び方を書く。基準は、ゲートの文（`requested_action`）がいま書いているものと同じにする: 変更の中身が原因と読めれば `fix`、変更と関係しない原因（機械が混んでいた・入出力のエラー・不安定な試験）と読めれば `rerun`。どちらとも読めなければ上げる（いまの「迷ったら上げる」のまま）。
  - 選択肢が `fix`・`rerun`・`abort` のとき、答えてよいのは `fix` と `rerun` だけで、`abort` は選ばず、止めるべきと見たら上げる、と書く（これまでの問いと答え 1-3）。
  - 選択肢が `rerun`・`abort` のとき（`quality-stalled`）は、回し直せば進むと記録から読めるときだけ `rerun` を答え、回し直しても同じ理由で止まると読める（未コミットの変更が残っている、など）か、どちらとも読めなければ上げる、と書く。`abort` は、`quality-failed` と同じく選ばずに上げる（これまでの問いと答え 1-3 は `quality-failed` についての答えなので、そろえる理由を「クリティカル設計決定」に書いた）。
  - `respond`・`abort` の待ちの決まり（`respond` だけを答えてよい）は変えない。
- **`abort` の決まりの置き場**: 指示文だけに書く。core が `abort` の答えを断る検査は足さない（レビュー対応の続ける待ちの `abort` と同じ作り）。

### 安全の線（S1）

- 人あて（`decider: human`）のゲートの待ちは、スーパーバイザーが答えない。いまの作り（`approve` への写し・`ownerAnswerChannels`）を変えず、回帰の試験で確かめる。
- AI が先に受ける待ちは、フローの定義で `decider: any`（か `parent`）のゲートとして書く。どの待ちを AI が受けるかは、定義の `decider` で読める。実行の記録を根拠にできる待ちは、定義の `run_record_basis` で読める。
- 既定ブランチ（main）へ入れる道（`review` の `land`・`human-merge`）と、統合ブランチへマージできなかった待ち（`merge-review` の `blocked`、`merge` の `mismatch`・`blocked`）は変えない（後者は今までどおり `review-human`）。`review-continue` から進める先は `respond`（その後は品質ゲート → PR の更新 → CI → レビュー待ち）だけで、宛先へ入れる操作に届かない。
- 上の線を、次の 3 か所に書く: この仕様の「クリティカル設計決定」、`docs/features/flow-customization.md`（ゲートの `decider` の決まり）、`docs/architecture.md` §21.5（スーパーバイザーのできないこと）。

### 文書と表示（S1）

- `docs/features/flow-customization.md` に、`review-continue` と、`respond` の `continue_only`、ゲートの欄 `run_record_basis`、`decider: human` のゲートは AI が答えないことを書く。
- `docs/features/core-redesign-s4b.md` の「子の問い」の根拠の検査に、`run_record_basis` が真の待ちに限って、その待ちの実行の記録の場所を数えることを書く。
- 契約の `requested_action` の欄を書いた文書（`docs/features/m3-invoker-delegation.md`）に、`run_record_basis` を書く。
- `docs/architecture.md` §21.5 に、スーパーバイザーが受けるレビュー対応の続ける待ちと、人あてのゲートに答えない線を注記する。
- `docs/glossary.md` に、ゲートの名前の語（続ける待ち）が要れば足す。
- 画面の段の名前（`web/src/labels.ts`・`web/src/flow/stages.ts`）に、`review-continue` を足す。

### 文書（S3）

「印を持つのは `review-continue` だけ」と書いてある次の所を、`quality-failed`・`quality-stalled` も持つ形に改める。画面の段の名前は、2 つともすでにあるので変えない。

- `docs/features/flow-customization.md` の「レビュー対応の続ける待ち」の節の、欄 `run_record_basis` の説明と、基準の行（「6 定義で `run_record_basis: true` を持つゲートは `review-continue` だけ」）。
- `docs/features/core-redesign-s4b.md` の根拠の検査の例外（「組み込みでは続ける待ち `review-continue` だけ」）。
- `docs/architecture.md` §21.5 の、レビュー対応の続ける待ちの注記（「この待ちに限り」）。品質検査の待ちでも、SV が `abort` を選ばずに上げることも書く。
- `internal/flow/README.md` の、ゲートの欄 `run_record_basis` の説明（「組み込みでは `review-continue` だけが真」）と、品質ゲートが落ちた・時間切れになったときの待ちの節。

### ゲートに入れない道（S2）

要求の文書の「そもそもゲートに入れない道」。S1 の実績（`review-continue` に入った件数と、その中身）を見てから、別の仕様で決める。候補は次の 2 つ。

- 一時的な失敗のやり直し: レビュー対応のステップの中で、品質の検査が一時的な原因と読める失敗で落ちたとき、ステップの中で 1 回だけやり直してから返す。
- 途中からの続行: レビュー対応のステップが時間の上限（`step_timeout`。`on` で別の遷移へ送れる予約値）で終わったとき、同じステップを続きから 1 回だけ回し直す。H-114 の「検査が終わる前にステップが結果を返すよう求められた」仕組みは確かめていないので、S2 の仕様の最初に実物で確かめる。

## ユーザーストーリー

- オーナーとして、レビュー対応が「続けるだけ」「やり直すだけ」で止まったとき、自分が答えなくても課題が進んでほしい。止まっていた理由と、誰がどう答えたか（何を根拠にしたか）は、後から確かめたい。
- オーナーとして、設計の変更・重大な指摘・マージできなかった理由・main へ入れる判断は、今までどおり自分が答えたい。
- flywheel を使わずに `harness`（フローの runtime）を使う呼び出し元として、続ける待ちは、端末の本人確認なしに `flow resume` で解きたい。
- オーナーとして、品質検査に落ちたとき、検査のログを読めば直すか回し直すかが分かる待ちは、自分が答えなくても進んでほしい。検査が時間切れなどで止まり、記録を読めば回し直してよいと分かる待ちも同じ。何を根拠に選んだかは、後から確かめたい（S3）。
- オーナーとして、品質検査の待ちで実行を止めて、それまでの作業を捨てる判断は、自分に残してほしい（S3）。

## 技術的な制約・方針

- core のコードの変更は、根拠の場所の数え方に限る: 契約の `requested_action.run_record_basis` を読むこと、その待ちに限って実行の記録の場所を根拠として数えること、スーパーバイザーの新しい区画「その待ちの実行の記録の場所」にその場所を書くこと。ただし、下の「仕様の前提」が成り立たず、スーパーバイザーの読み取りの範囲を小さく直す必要があれば、その直しも S1 に入れる（これまでの問いと答え 2-1・オーナーの添え書き 2）。待ちの写し先の分岐（`contractWaitDestination`）・止まり方の一覧・選べる手の表・答えによる再開の上限・人あてのゲートを解く経路（`ownerAnswerChannels`）は変えない。
- フローの側で変えるのは、フローの定義・ゲートの欄 `run_record_basis`（定義の型と検査・待ちの記録・契約の出力）・レビュー対応のステップの出力の型と指示文。ほかに、スーパーバイザーの指示文・文書・画面の名前。下の「仕様の前提」が成り立たず、フローの runtime（定義の検査・遷移の実行）を小さく直す必要があれば、その直しも S1 に入れる。
- 組み込みの 6 つの定義を同じ形にそろえる（いまの `review-human` と同じく）。
- 試験は、テスト用の委譲先（決めた出力を返すレビュー対応のステップ）と、テスト用の判断点（決めた出力を返すスーパーバイザー）で行う。受入基準は、この試験で確かめられる範囲に置く。実物のレビュー対応のステップが `continue_only` を正しく返すか、実物のスーパーバイザーが実行の記録を読んで正しく答える・上げるかは、受入基準に入れず、S1 を出した後の実績で確かめる（下の「出した後の確かめ」。これまでの問いと答え 2-2・オーナーの添え書き 2）。
- 手元の複製は fetch できず、既定ブランチの最新とは限らない。着手のときに、上で確かめた場所が変わっていないかを確かめる。

### S3 の制約・方針

- 振る舞いを変えるのは、組み込みの 4 定義の `quality-failed`・`quality-stalled` に印を足すことと、スーパーバイザーの指示文だけ。core の根拠の検査・契約の欄・定義の検査は、S1 で入ったものをそのまま使い、変えない見込み（コードの読み取りによる。変える必要が見つかったら、PR の説明に書く）。
- `sv.md` は、本文の大きさの上限（`internal/invoker/prompts.go` の `judgmentPromptLimit`。いま 15354 バイト）と、本文のハッシュ・節の見出しを固定した試験（`internal/invoker/prompts_spec_draft_route_test.go`・`internal/invoker/prompts_test.go`・`internal/cli/prompts_sv_review_continue_test.go`）を持つ。文を足す・見出しを改める分だけ、これらも合わせて直す。
- 次の試験は、印を持つのは `review-continue` だけと固定しているので、S3 の定めに合わせて改める: `internal/flow/assets/review_continue_test.go` の `TestOnlyReviewContinueHasRunRecordBasisInEveryBuiltin`。`internal/core/supervisor_target_base_test.go` の `TestTargetBase_QualityFailedWait` は、品質ゲートが落ちた待ちを「`run_record_basis` の無い待ち」として書いているので、注記と待ちの作り方を見直す。`ci-pending` が印を出さないことを固定した試験（`internal/flow/review_continue_test.go` の `TestCIPendingDoesNotEmitRunRecordBasis`）は変えない。
- 実物のスーパーバイザーがログを正しく読んで `fix` と `rerun` を選び分けるか、`abort` を選ばずに上げるかは、S1 と同じ考えで受入基準にしない（LLM の判断で、決まった結果を試験できないため）。

### 仕様の前提（着手のときに実物で確かめる）と、成り立たないときの扱い

この仕様は、次の 4 点を前提にしている。

| # | 前提 | いまわかっていること |
|---|---|---|
| 1 | ゲートからの遷移の `with` に、直前のステップが返した値（`$steps.respond.human_question`）を書ける | 定義の読み取り（`internal/flow/workflow/parse.go` の `transition`）は `goto` の `with` に参照を受ける。定義の検査（`validate.go` の `valueType`）は、`$steps.<段>` を、その段が遷移元に届くどの経路でも必ず成功している（`guaranteed`）ときに許す。`review-continue` へは `respond` の `continue_only` からしか入らないので、許される見込み。ただし、組み込みの定義で通るかは試していない（ドキュメント・推論由来。要検証） |
| 2 | `goto` の上限が尽きたときの行き先（`exhausted`）に、ゲート（`{ gate: review-human, detail: ... }`）を書ける | 定義の読み取り（`parse.go` の `transition`）は、`exhausted` の中身を 6 形の遷移として読み、数える形（`limit`・`retry`）だけを禁じる。ゲートの形は読み取りでは断らない。`detail` の検査（`validate.go` の `transitionMarks`）が `exhausted` の中にも当たる。実行の側（engine）がこの形を正しく扱うかは読んでいない（要検証） |
| 3 | 契約の実行の記録に持つ外部の run の ID が、`.flywheel/flow/runs/` の下のディレクトリの名前と同じ | このワークスペースの置き場で、ディレクトリの名前が run の ID の形であることは見た。対応はコードで追っていない（要検証） |
| 4 | スーパーバイザーの読み取りの道具が、`.flywheel/flow/runs/` の下のファイルを読める | 判断点の起動の引数（`internal/invoker/args.go` の `buildArgs`）は、道具を `Read`・`Grep`・`Glob` に絞り、`--permission-mode default` で起動する。`.flywheel/` を除く指定は引数には無い。実物で読めるかは試していない（要検証） |

- **成り立たない点の扱い**（これまでの問いと答え 2-1・オーナーの添え書き 2）: 同じ振る舞いになる形を実装で選ぶ。例: 1・2 が書けなければ、`select` を挟む形や、フローの runtime の検査・実行を小さく直す形。4 が成り立たなければ、その待ちの実行の記録だけを読める形（#1872 の扱いを見てから選ぶ）。フローの runtime やスーパーバイザーの読み取りの範囲を小さく直す必要があれば、それも S1 に入れ、何を直したかを PR の説明に書く。受入基準は変えない。
- **安全の線に触れる直しは、実装で決めない**（オーナーの添え書き 2）: 上の直しが、人あて（`decider: human`）のゲートの待ちに AI が答えない線、または既定ブランチ（main）へ入れる承認に AI が答えない線に触れるときは、実装の中で決めずに、オーナーへ上げる（その直しを入れた PR を出す前に、オーナーの判断を求める）。例: 人あてのゲートの待ちをスーパーバイザーへ回す形でしか同じ振る舞いにならない、`review-continue` から宛先へ入れる段へ届く遷移が要る、スーパーバイザーの読み取りの範囲を、その待ちの実行の記録より広く（ワークスペースの外・ほかの実行・`.flywheel/` の全体へ）開く必要がある。

### 出した後の確かめ（S1 を出した後）

これまでの問いと答え 2-2・オーナーの添え書き 2 で決めた。

- 実物のレビュー対応のステップ・スーパーバイザーの振る舞いは、受入基準にしない。S1 を出した後の実績（`review-continue` に入った件数と、その中身）で確かめる。
- 出した後の最初の 5 件の `review-continue` の待ちは、対話のセッションが中身（レビュー対応のステップが返した報告、スーパーバイザーが答えたか上げたか、答えたなら選んだ操作と示した根拠、その後に実行が進んだか）を読んで、オーナーへ報告する。
- 実績は、S2（ゲートに入れない道）を決めるときの材料にする。

## 受入基準

- [ ] 組み込みの `impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex` のどの定義でも、品質ゲートが落ちて `quality-failed` で止まると、その待ちは契約の `requested_action` に `run_record_basis: true` を出す
- [ ] 同じ 4 定義のどれでも、品質ゲートが時間切れになるか結果を返さずに止まって `quality-stalled` で止まると、その待ちは契約の `requested_action` に `run_record_basis: true` を出す
- [ ] flywheel は、品質検査の待ち（`quality-failed`・`quality-stalled`）でスーパーバイザーの判断点を呼ぶとき、その待ちを出した実行の記録の場所を、区画「その待ちの実行の記録の場所」で渡す
- [ ] 品質検査の待ちで、スーパーバイザーがその待ちを出した実行の記録のファイル（検査のログなど）だけを根拠に進める答え（`quality-failed` は `fix` か `rerun`、`quality-stalled` は `rerun`）を返すと、flywheel は保留を作らずに、その答えを委譲先へ返す
- [ ] 品質検査の待ちで、根拠がほかの実行の記録のファイルだけの答えは、委譲先へ返らず、オーナーの保留になる
- [ ] 品質検査の待ちで、根拠が `.flywheel/` の下のタスクの作業ツリーのファイルだけの答えは、委譲先へ返らず、オーナーの保留になる
- [ ] 品質検査の待ちで、根拠を 1 件も示さない答えは、任せるモードでも委譲先へ返らず、オーナーの保留になる
- [ ] 組み込みの 4 定義の `quality-failed`・`quality-stalled` の答える者は、印を足す前と同じ `decider: any` である
- [ ] 組み込みの 4 定義の選択肢は、印を足す前と同じく、`quality-failed` が `fix`・`rerun`・`abort`、`quality-stalled` が `rerun`・`abort` である
- [ ] 組み込みの 4 定義の `quality-failed`・`quality-stalled` で、それぞれの選択肢を選んだときの行き先は、印を足す前と同じく、`fix` が直すステップ、`rerun` が品質ゲート、`abort` が実行の失敗である
- [ ] 組み込みの 4 定義の `quality-failed`・`quality-stalled` から `fix`・`rerun` で進める回数の上限は、印を足す前と同じく、`fix` が `rework` の 3 回、`rerun` が 2 つの待ちを合わせて `quality_rerun` の 2 回である
- [ ] 組み込みの 5 つの実装のフローの `review-continue` の待ちは、今までどおり契約の `requested_action` に `run_record_basis: true` を出す
- [ ] 組み込みの 5 つの実装のフローの `ci-pending` の待ちは、今までどおり契約の `requested_action` に `run_record_basis` を出さない
- [ ] 組み込みの 5 つの実装のフローのそれぞれで、その定義にある人あて（`decider: human`）のゲート・レビュー待ち（`review`）・AI のステップの時間切れの待ち（`implement-stalled`・`self-review-fix-stalled`・`respond-stalled`）は、どれも `run_record_basis: true` を持たない

## 検証方法

S3 の受入基準の確かめ方。どれも、実物の LLM を使わずに行う。

| 主張 | 条件 | 観測点 |
|---|---|---|
| `quality-failed` が印を出す | 4 定義それぞれの定義を読み込む。少なくとも 1 定義で、検査が落ちる偽の品質ゲートで実行を `quality-failed` まで進める | 定義のゲートの印。契約の出力の JSON に `"run_record_basis":true` が在る |
| `quality-stalled` が印を出す | 4 定義それぞれの定義を読み込む。少なくとも 1 定義で、結果を返さずに止まる偽の品質ゲート（`step_error`）で実行を `quality-stalled` まで進める。時間切れ（`step_timeout`）は、同じ待ちへ入ることを定義の遷移で見る | 定義のゲートの印。契約の出力の JSON に `"run_record_basis":true` が在る |
| 場所を渡す | 偽の契約の応答（`kind: answer`・印が真。選択肢は `fix`・`rerun`・`abort` と `rerun`・`abort` のそれぞれ）と、決めた出力を返す偽の判断点で、状態の確認を 1 回回す | 判断点に渡した区画の中身が `.flywheel/flow/runs/<外部の run の ID>/` |
| ログだけの根拠が通る | 根拠が `logs/quality.1.stderr` だけの答え。`quality-failed` の `fix` と `rerun`、`quality-stalled` の `rerun` のそれぞれ | 宣言の `resume` が 1 回呼ばれ、選んだ選択肢が渡る。保留 0 件。失敗の対処の記録 0 件 |
| 認めない根拠 | 根拠がほかの run の ID の `logs/quality.1.stderr` だけ／`.flywheel/worktrees/` の下のファイルだけ／根拠が空。根拠が空の場合は、標準と任せるモードの両方 | `resume` が呼ばれない。保留 1 件。失敗の対処の記録 1 件 |
| 指示文の `abort` の決まり（受入基準ではなく、「やること」の確かめ） | `internal/invoker/prompts/sv.md` の、区画「その待ちの実行の記録の場所」がある待ちの節 | 選択肢が `fix`・`rerun`・`abort` の待ちと、`rerun`・`abort` の待ちの両方に、`abort` を選ばずに上げる決まりが在る。実物のスーパーバイザーが従うかは見ない（「S3 の制約・方針」） |
| 待ちの振る舞いが変わらない | `internal/flow/assets/quality_wait_test.go` の既存の試験と、`fix`・`rerun`・`abort` を渡して再開する既存の試験 | 変えずに通る（答える者 `any`・選択肢・行き先は `fix` が直すステップ、`rerun` が品質ゲート、`abort` が失敗〔`quality-failed` は `quality_gate_red`、`quality-stalled` は `quality_gate_stalled`〕・回数の上限 `rework` は 3、`quality_rerun` は 2）。既存の試験が見ていない項目があれば、その項目の試験を足す |
| `review-continue`・`ci-pending` が変わらない | `internal/core/contract_review_continue_test.go`・`internal/flow/review_continue_test.go` の既存の試験。`ci-pending` は、5 定義のゲートの印も見る | 既存の試験が変えずに通る。5 定義の `ci-pending` に印が無い |
| ほかのゲートが印を持たない | 5 定義のゲートを全部数える | 定義ごとの、印を持つゲートの名前の一覧に、人あて（`decider: human`）のゲート・`review`・`implement-stalled`・`self-review-fix-stalled`・`respond-stalled` のどれも入っていない（`impl-minimal` は `implement-stalled`・`self-review-fix-stalled` をそもそも持たない） |

スーパーバイザーの指示文は、禁止語の照合・大きさの上限・本文のハッシュの試験で確かめる。`make gate-pr` を通す。

## S1 の基準（出荷済み）

S1 の仕様で「受入基準」の節に置いていた基準。S1 は出荷済みなので、ここへ移した。中身は、S3 で改めた 1 行に注記を足したほかは変えていない。定義の名前と数は S1 を書いたときのもの。

- [ ] 組み込みの `ticket`・`ticket-light`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review` の定義のレビュー対応のステップの出力の型で、`outcome` の許す値は `pushed`・`no_change`・`needs_human`・`continue_only` である
- [ ] 組み込みの 6 つの定義に、`kind: gate`・`type: input`・`decider: any`・`inputs: [respond, abort]` のゲート `review-continue` がある
- [ ] 組み込みの 6 つの定義の `review-continue` は、入力に `land`・`ready` を持たない
- [ ] レビュー対応のステップが `continue_only` を返すと、実行は `review-continue` で止まる
- [ ] そのときの `review-continue` の待ちの detail に、そのステップが返した `human_question` が載る
- [ ] レビュー対応のステップが `needs_human` を返すと、実行は今までどおり `review-human` で止まる
- [ ] `merge-review` が `blocked` を返すと、実行は今までどおり `review-human` で止まる
- [ ] `merge` が `mismatch` を返すと、実行は今までどおり `review-human` で止まる
- [ ] `merge` が `blocked` を返すと、実行は今までどおり `review-human` で止まる
- [ ] `review-continue` の待ちは、契約の `requested_action` で `kind: answer` として出る
- [ ] `review-continue` の待ちの契約の `requested_action` は、`resolvable_by` を持たない
- [ ] `review-continue` で `respond` を渡して再開すると、レビュー対応のステップは、添え書き（`note`）に直前の `human_question` を受けて走る
- [ ] `review-continue` で `respond` を渡して再開すると、レビュー対応のステップが受ける出どころの印（`note_source`）は `continue` である（`review` ではない）
- [ ] `review-continue` から `respond` へ戻るのが、その unit で 3 回目になるときは、レビュー対応のステップへ戻らず、`review-human` で止まる
- [ ] `review-continue` で `abort` を渡して再開すると、実行は失敗の値 `aborted_by_caller` で終わる
- [ ] 組み込みの 6 つの定義で、`run_record_basis: true` を持つゲートは `review-continue` だけである
  - S3 で改めた: `quality-failed`・`quality-stalled` も持つ。いまの定めは「受入基準」に従う。
- [ ] `decider: human` のゲートに `run_record_basis: true` を書いた定義は、定義の検査で断られる
- [ ] `type: observe` のゲートに `run_record_basis: true` を書いた定義は、定義の検査で断られる
- [ ] `review-continue` の待ちは、契約の `requested_action` に `run_record_basis: true` を出す
- [ ] `review-human`・`ci-pending` の待ちは、契約の `requested_action` に `run_record_basis` を出さない
- [ ] flywheel（宣言の `supervisor` が真）は、委譲先の実行が `review-continue` で待つと、その時点ではオーナーの保留を作らない
- [ ] flywheel（宣言の `supervisor` が真）は、委譲先の実行が `review-continue` で待つと、スーパーバイザーの判断点を呼ぶ
- [ ] そのときスーパーバイザーの判断点に渡す止まり方は `child_question` である
- [ ] そのときスーパーバイザーの判断点に渡す選べる手は `answer`・`escalate` である
- [ ] そのときスーパーバイザーの判断点に渡す区画「その待ちの実行の記録の場所」に、その待ちの実行の記録の場所（`.flywheel/flow/runs/<外部の run の ID>/`）が載る
- [ ] `run_record_basis` が真の待ちで、スーパーバイザーが根拠にその待ちの実行の記録の場所の下の通常のファイルだけを示して `respond` と答えると、答えは根拠の検査を通る
- [ ] `run_record_basis` が真の待ちで、根拠がほかの run の ID の実行の記録の場所の下のファイルだけの答えは、根拠の検査を通らない
- [ ] `run_record_basis` が真の待ちで、根拠が `.flywheel/` の下の、その待ちの実行の記録の場所の外のファイルだけの答えは、根拠の検査を通らない
  - 対象のリポジトリの元のクローンの下のファイルは別（flywheel#2101 で、どの待ちでも数えるようにした。[core-redesign-s4b.md](core-redesign-s4b.md) の「根拠の検査」の例外）。
- [ ] `run_record_basis` が真の待ちで、その待ちの実行の記録の場所の下にあり、リンクの先がその場所の外を指すファイルだけを根拠にした答えは、根拠の検査を通らない
- [ ] 外部の run の ID が 1 つのパスの要素として正しくない（空・`.`・`..`・パスの区切りを含む）契約の実行の待ちでは、実行の記録の場所を根拠として数えない
- [ ] `run_record_basis` を持たない待ち（`ci-pending` など）で、根拠がその待ちの実行の記録の場所の下のファイルだけの答えは、根拠の検査を通らない
- [ ] 下書きの問いの答えの根拠の検査（`specBasisCounts`）は、`.flywheel/flow/runs/` の下のファイルを今までどおり数えない
- [ ] スーパーバイザーが `answer` で `respond` を選ぶと、flywheel は宣言の `resume` で `respond` を返す
- [ ] スーパーバイザーが `answer` で `respond` を選ぶと、flywheel は保留を作らない
- [ ] スーパーバイザーが `escalate` を選ぶと、止まり方 `child_question` の保留ができる
- [ ] スーパーバイザーが `escalate` を選ぶと、できる保留の `supervisor_state` は `escalated` である
- [ ] その保留の選択肢は `respond`・`abort` である
- [ ] 宣言の `supervisor` が偽のとき、`review-continue` の待ちは、スーパーバイザーの判断点を呼ばない
- [ ] 宣言の `supervisor` が偽のとき、`review-continue` の待ちは、止まり方 `child_question` の保留になる
- [ ] 宣言の `supervisor` が偽のとき、`review-continue` の待ちからできる保留の `supervisor_state` は NULL である
- [ ] その保留へオーナーが `respond` と答えると、実行が再開する
- [ ] 最後のオーナーの回答より後に、手が `answer` で結果が `executed` の対処の記録が 3 件ある課題では、`review-continue` の待ち（答える者を限らない関門の待ち）は、答えさせる判断点の呼び出しをせず、選べる手を `escalate` だけにして説明を書かせる判断点を 1 回呼び、手 `escalate` の記録を残してオーナーへ上がる。答える手が返っても委譲先へ渡さず、答えた回数には数えない（`docs/features/readable-waiting-question.md` の要件 7・8。委譲の報告に入った問いと人あての関門は S2）
- [ ] 委譲先の実行が `review-human` で待つと、flywheel はスーパーバイザーの判断点を呼ばない
- [ ] 委譲先の実行が `review-human` で待つと、flywheel は止まり方を持たないオーナーの保留を作る
- [ ] `review-human` の待ちを写した保留に、回答した者が `supervisor` の回答があっても、`flow approve --owner-hold` はゲートを解かずに断る
- [ ] レビュー待ちから `respond` へ進む既存の経路では、レビュー対応のステップが受ける `note_source` は今までどおりである（`continue` にならない）
- [ ] 書き足した後のスーパーバイザーの指示文（`sv.md`）が、禁止語の照合を通る
- [ ] 画面の段の名前の一覧（`web/src/labels.ts`）に `review-continue` の見出しがある

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1（出荷済み） | レビュー対応のステップの `continue_only` と、ゲート `review-continue`（`decider: any`・`run_record_basis: true`）を組み込みの 6 定義に足し、flywheel のいまの「スーパーバイザーが先に受ける待ち」の道で受ける。その待ちに限って、待ちを出した実行の記録を根拠の場所として数える（core の根拠の検査・契約の欄・定義の欄）。スーパーバイザーの指示文・文書・画面の名前を足す。「仕様の前提」が成り立たなければ、同じ振る舞いになるよう、フローの runtime やスーパーバイザーの読み取りの範囲の小さな直しもここに入れる（安全の線に触れる直しはオーナーへ上げる） | 30 前後（定義 6・ゲートの欄の型と検査・待ちの記録・契約の出力 3〜4・core の根拠の検査と待ちの受け方 3〜4・指示文 3・出力の型 1〜2・文書 5・画面 2・試験 6〜8）。前提が成り立たないときの直しで、さらに数件 | 「S1 の基準（出荷済み）」をすべて満たす。前提が成り立たずに入れた直しを PR の説明に書く |
| S2 | ゲートに入れない道（レビュー対応のステップの中の、一時的な失敗のやり直しと、時間の上限からの続行）。S1 を出した後の実績（`review-continue` に入った件数と中身）を見て、別の仕様で決める | 10 前後（定義 6・指示文 2・試験） | S2 の仕様の受入基準を満たす |
| S3 | 品質検査に落ちた待ち `quality-failed` と、時間切れ・結果なしで止まった待ち `quality-stalled` に、`run_record_basis: true` を付ける（組み込みの 4 定義）。スーパーバイザーの指示文の節を品質検査の待ちにも当たる形に改め（`abort` は選ばずに上げる決まりを含む）、文書と試験をそろえる。S2 を待たずに出せる | 15 前後（定義 4・指示文 1 と上限の値 1・文書 4〜5・試験 5〜6） | 「受入基準」をすべて満たす |

実装対象: S3

## やること

文書・指示文の中身に関する作業。振る舞いの検証（受入基準）には入れず、実装時に書き足す。趣旨の正本は「機能要件」の各節。

S3:

- `sv.md` の節「レビュー対応の続ける待ちに答えるとき」の見出しと書き出しを、品質検査の待ちにも当たると読める言い方に改める
- `sv.md` に、選択肢が `fix`・`rerun`・`abort` のときの `fix` と `rerun` の選び方と、どちらとも読めなければ上げることを書く
- `sv.md` に、選択肢が `rerun`・`abort` の品質検査の待ちで `rerun` を答えてよいときと、上げるときを書く
- `sv.md` に、品質検査の待ちでは `abort` を選ばず、止めるべきと見たら上げることを書く
- 「文書（S3）」に挙げた 4 つの文書の記述を改める

S1（出荷済み）:

- レビュー対応のステップの指示文（`prompts/ticket-respond.md`・`prompts/codex-ticket-respond.md`）に、`continue_only` を返してよい条件（この段でコミットを足しておらず、コード・計画・範囲を変えず、やり直すか続けるだけで進む見込みがある）を書く
- 同じ指示文に、`continue_only` を返さずに `needs_human` にする場合（`design_change` / `critical`・この段の変更と関係しうる検査の失敗・push できない・直す要否を判断できない）を書く
- 同じ指示文に、`continue_only` のときも `human_question` を空にせず、今の `needs_human` と同じ見出しの形で書くことを書く
- 同じ指示文に、`note_source` が `continue` の添え書きは前回のこのステップの報告で、人の決定として扱わないことを書く
- スーパーバイザーの指示文（`sv.md`）に、レビュー対応の続ける待ちで答えてよいのは `respond` だけであることを書く
- `sv.md` に、レビュー対応の続ける待ちでは `abort` を選ばずに上げることを書く
- `sv.md` に、レビュー対応の続ける待ちの報告にコード・計画・範囲の変更・`design_change` / `critical`・push できないこと・人の決定を求める点のどれかがあれば上げることを書く
- `sv.md` に、区画「その待ちの実行の記録の場所」が渡されたときは、その場所の下のファイルを読んでよいことを書く
- `sv.md` に、区画「その待ちの実行の記録の場所」が渡されたときは、その場所の下のファイルを根拠に示してよいことを書く
- `sv.md` に、実行の記録を根拠にするときも、報告の推奨の文だけを根拠にしないことを書く
- `docs/features/flow-customization.md` に、ゲート `review-continue` を書く
- 同ファイルに、レビュー対応のステップの `outcome` の値 `continue_only` を書く
- 同ファイルに、ゲートの欄 `run_record_basis` を書く
- 同ファイルに、`decider: human` のゲートには `run_record_basis` を書けないことを書く
- 同ファイルに、`decider: human` のゲートは AI が答えないことを書く
- `docs/features/core-redesign-s4b.md` の根拠の検査の記述に、`run_record_basis` が真の待ちに限ってその待ちの実行の記録の場所を数えることを書く
- `docs/features/m3-invoker-delegation.md` の `requested_action` の欄の記述に、`run_record_basis` を書く
- `docs/architecture.md` §21.5 に、スーパーバイザーがレビュー対応の続ける待ちを受けることを書く
- 同節に、スーパーバイザーが人あてのゲートに答えないことを書く
- 同節に、スーパーバイザーが既定ブランチへのマージの承認に答えないことを書く

## やらないこと

- 既定ブランチ（main）へのマージの承認を AI が答えること（要求の文書の「やらないこと」。本番に届く操作の承認はオーナーだけが行う）。
- main あての PR が衝突したときに、取り込みと衝突の解消を人へ上げずに進める道（Issue に後からコメントで足された点）。別の Issue（masanami/flywheel#1879）で扱う（main へ入れる道にかかわり、上の「やらないこと」との境目を別に決めた方が混ざらないため）。
- 仕様の下書きの問い・委譲先の問い（`child_question` の既存の扱い）の変更（要求の文書の「やらないこと」。この仕様は、それをそのまま使う側に立つ。根拠の場所の例外も、`run_record_basis` が真の待ちに限り、ほかの委譲先の問い・下書きの問いの根拠の規則は変えない）。
- スーパーバイザーが、ほかの止まり方で実行の記録・作業場所を読めるようにすること（masanami/flywheel#1872 の範囲。重ねて作らない）。
- 人あて（`decider: human`）のゲートの待ちを、スーパーバイザーが答える形にすること（`approve` の写しと `ownerAnswerChannels` を変えない。人あてと定義したゲートの意味を保つため。AI が受ける待ちは定義で分ける）。
- 統合ブランチへマージできなかった待ち（`merge-review` の `blocked`、`merge` の `mismatch`・`blocked`）を、`review-human` から外すこと（要求の文書の案で、マージできなかった理由の判断はオーナーへ上げる側に置いたため）。
- 設計の逸脱のゲート（`design-deviation`）の変更（設計・要件・範囲の判断を求めるゲートで、「続けるだけ」の待ちではないため）。
- core に新しい止まり方・手を足すこと（S1 は、いまある `child_question` の道で足りる。足すと、選べる手の表・回数の上限・表示の一覧を広げることになる）。
- 利用者が上書きで、組み込みの `decider` を `human` から変えられるようにすること（上書きで付け替えられるのは、いまどおり `overridable` に書いた遷移だけ）。
- 作業中のコードを根拠として認めること（S3。作業中の AI が書き換えられるため）。
- 根拠の無い答えを通すこと（S3。答えを確かめる手がかりが無くなるため）。
- CI の結果を確かめ直す待ち `ci-pending` で、実行の記録を根拠として認めること（S3。手元の品質検査ではなく CI の待ちで、S1 の「印を出さない」定めのまま変えないと決めたため。これまでの問いと答え 1-2）。
- core が、品質検査の待ちへの `abort` の答えを機械で断ること（S3。決まりは指示文に書くと決めたため。これまでの問いと答え 1-3）。
- `fix`・`rerun` の上限が尽きた後の扱い（実行を失敗で終える）を変えること（S3。要求の文書に無い振る舞いで、根拠の認め方とは別に決められるため）。
- 既定ブランチへ上げる前の検査に落ちた待ち `promotion-failed`（`merge-to-default`・`merge-to-default-codex`）に印を付けること（S3。要求の文書の対象は組み込みの実装のフローで、この 2 つは実装のフローではないため）。
- `impl-minimal` に、品質検査に落ちたときの待ちを足すこと（S3。落ちたら人を待たずに直すステップへ進むので、答えが捨てられて人に上がる問題が起きないため）。
- ワークスペースに置いた利用者の定義を書き換えること（S3。組み込みの定義の写しは自動では変わらない。利用者の定義で `quality-failed` に相当する待ちに同じ扱いを求めるなら、その定義に `run_record_basis: true` を書く。この欄はいまも書ける）。
- スーパーバイザーがログを調べて分かったことを、`fix` の添え書きとして直すステップへ渡すこと（S3。いまの契約の待ちへの答えは、選んだ選択肢だけを返す。直すステップには、落ちた出力の末尾がいままでどおり渡る。要求の文書に無い振る舞いなので足さない）。

## クリティカル設計決定

### 安全の線: 人あてのゲートは AI が答えない。AI が先に受ける待ちは、定義で答える者を問わないゲートとして分ける

- **採用案**: 「人あて」（`decider: human`）と定義したゲートの待ちは、いままでどおりオーナーだけが解く（`approve`・`resolvable_by: terminal` への写し、オーナーの回答の経路だけを受ける `flow approve --owner-hold`）。スーパーバイザーに先に見せたい待ちは、フローの定義で別のゲート（`review-continue`。`decider: any`）として書き、いまの「スーパーバイザーが先に受ける待ち」の道に乗せる。`review-continue` から進める先はレビュー対応のステップだけで、既定ブランチ・統合ブランチへ入れる操作に届かない。
- **理由**: どの待ちを AI が受けるかが、フローの定義の `decider` から読める（コードの中の許可の一覧を読まなくてよい）。core の不変（スーパーバイザーは承認できない。D27・`core-redesign-s4b.md` の「承認の真正性」）を弱めない。待ちの写し先の分岐を変えずに済む。前例として、`ci-pending`（`decider: any`）が、いまこの道で受けられている。
- **代替案**: (a) `review-human` を 1 つのまま、core に新しい止まり方（人あてのゲートの待ち）を足し、許したゲートの `approve` の待ちをスーパーバイザーへ先に見せる。人あてと定義したゲートを AI が解くことになり、`ownerAnswerChannels` の線（判断点の回答ではゲートを解かない）の例外が要る。どのゲートを許すかを core が知ることになり、フローの定義と core の両方を読まないと線が分からない。採らない。(b) 理由ごとにゲートを細かく分ける（品質ゲートの失敗・設計の変更・重大な指摘・マージできなかった、をそれぞれ別のゲートに）。相手を理由ごとに決められるが、S1 で相手が変わるのは「続けるだけ」の 1 区分だけで、ほかの区分は今と同じ人あてなので、分けても振る舞いは変わらない。区分を増やすのは、相手を変えたい区分が出てからにする。
- **影響範囲**: 組み込みの 6 つの定義、レビュー対応のステップの出力の型と指示文、スーパーバイザーの指示文、`docs/features/flow-customization.md`・`docs/architecture.md` §21.5、画面の段の名前。flywheel を使わない呼び出し元では、`review-continue` の待ちが端末の本人確認なしに `flow resume` で解けるようになる（今は `review-human` で端末が要った）。

### 答えてよい範囲: 「続けるだけ・やり直すだけ」の 1 区分を、レビュー対応のステップが返す

- **採用案**: レビュー対応のステップが、人の判断を求める返しを 2 つに分けて返す（`continue_only`: コミットを足さず、コード・計画・範囲を変えず、同じステップを回し直せば進む見込み／`needs_human`: それ以外）。スーパーバイザーが答えてよいのは `continue_only` の待ちの `respond` だけ。設計の変更・重大な指摘・統合ブランチへマージできなかった理由の判断・push できないことは、今までどおりオーナーへ上がる（要求の文書の案のとおり）。
- **理由**: 何が途中で何をやり直すかを一番よく知っているのは、そのステップ自身。区分を出力の型の値にすると、フローの定義が機械的に行き先を分けられ、スーパーバイザーの判断に頼る範囲が「続けてよいかの確かめ」に狭まる。
- **代替案**: (a) 区分を持たず、スーパーバイザーが `human_question` の文を読んで、続けてよいかを決める。区分の判定が全部 AI の読みになり、どの待ちを AI が受けたかを定義から読めない。採らない。(b) 区分を別の欄（`human_reason` など）にし、`select` で分ける。値の置き場が増えるだけで振る舞いは同じ。`outcome` の値にする方が、遷移の表で行き先が 1 行で読める。
- **影響範囲**: レビュー対応のステップの出力の型（`outcome` の閉じた値）。この型を読む試験と、画面の偽のデータ。

### 戻る回数の上限

- **採用案**: 2 段で止める。(1) フローの定義: `review-continue` から `respond` へ戻るのは、その unit の累計で 2 回まで。尽きたら `review-human`（人あて）で止まる。(2) flywheel: いまの「答えによる再開は、1 つの課題で、最後のオーナーの回答より後に 3 回まで」が、そのまま当たる。
- **理由**: (1) は flywheel を使わない呼び出し元でも効く、定義の中の上限。2 回は、スーパーバイザーの同じ止まり方への対処の上限（2 回）にそろえた。(2) は既存の歯止めで、課題の中の別のタスクの続ける待ちも合わせて数える。
- **代替案**: (a) flywheel の 3 回だけに頼る。flywheel を使わない呼び出し元では上限が無くなり、続ける待ちとレビュー対応のステップの往復が止まらないおそれがある。採らない。(b) 「続けて戻る」回数（間に別の段を挟んだら数え直す）にする。いまの `goto` の `limit` は unit の累計で数える作りで、数え直しの仕組みを足すことになる。累計の方が厳しく、足す物も無い。
- **影響範囲**: 組み込みの 6 つの定義の `limits`。

### 根拠の場所: その待ちを出した実行の記録を、その待ちに限って根拠として数える

- **決めた元**: これまでの問いと答え 1-1・オーナーの添え書き 1
- **採用案**: スーパーバイザーがレビュー対応の続ける待ちに答えるとき、その待ちを出した委譲先の実行の記録（フローの実行のディレクトリ `<ワークスペース>/.flywheel/flow/runs/<外部の run の ID>/`）の下の通常のファイルを、その待ちに限って根拠の場所として数える。どの待ちが当たるかは、ゲートの欄 `run_record_basis: true` で定義に書き、契約の `requested_action.run_record_basis` で flywheel に伝える。場所は flywheel が契約の実行の記録の外部の run の ID から組み立て、委譲先が書いた場所は使わない。報告の推奨の文だけを根拠にしない決まりは残す。これまでの問いと答え 1-1 では「根拠の検査は変えない」（案 A）と答えたが、オーナーの添え書き 1（2026-12-12）で案 B に改めたので、後の添え書きに従う。
- **理由**: 判断の材料そのもの（検査の出力・終了コード・ステップの結果）を根拠に示せ、根拠を示せずにほとんどの待ちが上がることを避けられる。例外の範囲を「その待ちを出した実行 1 つのディレクトリ」に絞り、ストアの置き場のほかの場所・ほかの実行・ほかの止まり方の根拠の規則は変えないので、根拠の検査（S4b-3 の歯止め）の弱まりを、この待ちだけに留める。当たる待ちを定義の欄で書くので、core が組み込みのゲートの名前を知らずに済み、「どの待ちを AI が受けるか・何を根拠にできるか」を定義から読める（安全の線と同じ考え方）。
- **代替案**: (a) 根拠の検査は変えず、続けてよい条件を定めた文書（この仕様・フローの定義の文書・記憶）の場所を示させる（1-1 の案 A）。添え書き 1 で改めたので採らない。(b) この待ちに限り根拠の検査を外す。AI の判断を確かめる歯止めが指示文だけになる。採らない。(c) 契約に待っているゲートの名前を出し、core が `review-continue` の名前で例外を決める。core がフローの定義の中の名前を知ることになり、利用者の定義のゲートに広げられない。採らない。(d) 定義の印を持たず、スーパーバイザーが先に受ける契約の待ち全部で、その実行のディレクトリを数える。`ci-pending` や委譲先の問いの根拠の規則まで変わり、要求の文書の「やらないこと」（委譲先の問いの扱いはいまのまま）とぶつかる。採らない。
- **影響範囲**: core の根拠の検査（`internal/core/supervisor_basis.go`・`supervisor_output.go`）と待ちの受け方（`contract_delegate_after.go` の `answerSupervisorWait` から根拠の検査とスーパーバイザーの区画へ場所を渡す）、契約の読み取り（`ContractRequestedAction`）、フローの定義の型と検査・待ちの記録（`runstate`）・契約の出力（`internal/flow/contract.go`）、スーパーバイザーの指示文、文書（`core-redesign-s4b.md`・`m3-invoker-delegation.md`・`flow-customization.md`）。masanami/flywheel#1872 と同じ方向なので、#1872 が先に一般の仕組みを入れていれば、それに寄せる。

### 品質検査に落ちた待ちへ、同じ印を広げる（S3）

- **採用案**: 組み込みの 4 定義の `quality-failed` に `run_record_basis: true` を書き、S1 で作った根拠の数え方をそのまま当てる。認めるのは、その待ちを出した実行の記録だけ。作業中のコード・ほかの実行の記録・根拠の無い答えは、いままでどおり通さない。
- **理由**: 要求の文書で決まっている（レビュー対応の続ける待ちと同じ扱いにそろえる）。`fix` か `rerun` かの判断の材料は検査のログそのもので、それが実行の記録にある。`quality-failed` から進める先は、直すステップ・品質ゲート・実行の失敗だけで、宛先へ入れる操作に直接は届かないので、安全の線に触れない。どの待ちで実行の記録を根拠にできるかを定義の印で読める形も、S1 のまま保てる。
- **代替案**: (a) 印を使わず、core が `quality-failed` という名前で例外を決める。core がフローの定義の中の名前を知ることになる。S1 で同じ形を採らなかったのと同じ理由で、採らない。(b) スーパーバイザーが先に受ける待ち全部で実行の記録を数える。要求の文書が決めた待ちより広く、AI のステップの時間切れの待ちなどの規則まで変わる。採らない。(c) タスクの作業ツリーも根拠に数える。作業中の AI が書き換えられるものを根拠にすることになり、要求の文書の「やらないこと」に当たる。採らない。
- **影響範囲**: 組み込みの 4 定義、スーパーバイザーの指示文と大きさの上限、「印を持つのは `review-continue` だけ」を固定した試験と文書。答えが通ることが増えるので、答えによる再開の上限（1 つの課題で 3 回）に達する課題が増えうる。達した後の待ちは、いままでどおりオーナーへ上がる。

### 時間切れ・結果なしで止まった品質検査の待ちにも、同じ印を付ける（S3）

- **決めた元**: これまでの問いと答え 1-1
- **採用案**: 組み込みの 4 定義の `quality-stalled` にも `run_record_basis: true` を書き、その待ちを出した実行の記録だけを根拠として数える（ほかの実行の記録は数えない）。
- **理由**: `rerun` は品質ゲートへ戻るだけで、コードも計画も変えない。回し直しの回数は `quality-failed` と共通の累計（`quality_rerun`。2 回）で止まる。結果を返さずに止まったときは、止まった理由が実行の記録のログに残るので、回し直せば進むかを記録で確かめられる。
- **代替案**: 認めず、いままでどおりオーナーへ上げる。時間切れのときは検査の途中の出力がログに残らず、根拠が薄くなりうる。ただし、記録から読めなければ上げる決まりで足りるので、採らない。
- **影響範囲**: 組み込みの 4 定義（`quality-failed` と同じファイル）、スーパーバイザーの指示文、印を持つゲートの一覧を固定した試験と文書。

### CI の結果を待つ待ちは含めない（S3）

- **決めた元**: これまでの問いと答え 1-2
- **採用案**: `ci-pending` には印を付けず、S1 の定め（契約の `requested_action` に `run_record_basis` を出さない）のまま変えない。
- **理由**: 手元の品質検査ではなく CI の待ちで、入るのは CI が時間内に終わらなかったときと、失敗のログが空だったときなので、実行の記録に判断の材料が少ない。S1 の定めと、それを固定した試験も変えずに済む。
- **代替案**: `ci-pending` にも印を付け、検査に関わる待ちの扱いを全部そろえる。S1 の定めと試験を改めることになる。採らない。
- **影響範囲**: 無い（定義・試験・文書の `ci-pending` の記述は、いまのまま）。

### 品質検査に落ちた待ちの「止める」は、スーパーバイザーに選ばせない（S3）

- **決めた元**: これまでの問いと答え 1-3
- **採用案**: `quality-failed` でスーパーバイザーが答えてよいのは `fix` と `rerun` だけにし、止めるべきと見たらオーナーへ上げる、と指示文（`sv.md`）に書く。
- **理由**: `abort` を選ぶと実行は失敗で終わり、続きから再開できず、やり直しは最初のステップからになる。実行の記録を根拠に認めると、ログを根拠にした `abort` も根拠の検査を通るようになるので、それまでの作業を捨てる判断をオーナーに残す。レビュー対応の続ける待ちと逸脱の待ちの `abort` も、同じ決まりである。
- **代替案**: 選んでよいことにする。直しても通らないと記録から読めるとき、オーナーを待たずに実行を終えられるが、作業を捨てる判断を AI が行うことになる。採らない。
- **影響範囲**: スーパーバイザーの指示文。`quality-failed` の選択肢は変えないので、オーナーはいままでどおり `abort` を選べる。

### 止まった品質検査の待ちの「止める」も、同じ決まりにそろえる（S3）

- **採用案**: `quality-stalled` でも、スーパーバイザーは `abort` を選ばず、止めるべきと見たら上げる、と指示文に書く。
- **理由**: `quality-stalled` の `abort` も実行を失敗で終え、続きから再開できない点が `quality-failed` と同じである。実行の記録を根拠に示せる待ちの `abort` は、いまの指示文でも `quality-failed` の答えでも、すべて「選ばずに上げる」なので、この待ちだけ違う決まりにしない。
- **代替案**: `quality-stalled` の `abort` だけ、いままでどおり何も定めない。記録を根拠にした `abort` が通るようになり、落ちた待ちと止まった待ちで扱いが分かれる。採らない。
- **影響範囲**: スーパーバイザーの指示文。

### 範囲: main あての PR が衝突したときの道は、この仕様に入れない

- **決めた元**: これまでの問いと答え 1-2・オーナーの添え書き 1
- **採用案**: Issue に後からコメントで足された「main あての PR が衝突したときに、取り込みと衝突の解消を人へ上げずに進める道」は、別の Issue（masanami/flywheel#1879）で扱う。この仕様のスライスの表に入れず、その節も置かない。
- **理由**: main へ入れる道（本番に届く操作）にかかわり、要求の文書の「やらないこと」（main へのマージの承認を AI が答えない）との境目を、別に決めた方が混ざらない。
- **代替案**: この仕様の S3 として入れる。同じ「人へ上げずに進める」主題だが、コメントの中身がこの下書きの入力に無く、main へ入れる道の線を同じ文書で決めることになる。採らない。
- **影響範囲**: この仕様のスライスの表（S1・S2 だけ）と「やらないこと」。

この項目の「S3」「S1・S2 だけ」は、tom-C-102 のときの記述である。いまの表の S3 は tom-C-192 で足した別の内容（品質検査に落ちた待ち）で、main あての PR の衝突の道は、いまもこの仕様に入れていない。

### 仕様の前提が成り立たないときの S1 の範囲

- **決めた元**: これまでの問いと答え 2-1・オーナーの添え書き 2
- **採用案**: 「仕様の前提」の 4 点（ゲートからの遷移で直前のステップの値を渡せる・上限が尽きた行き先にゲートを書ける・外部の run の ID が実行のディレクトリの名前と同じ・スーパーバイザーが実行の記録を読める）のうち成り立たない点は、同じ振る舞いになる形を実装で選ぶ。フローの runtime やスーパーバイザーの読み取りの範囲を小さく直す必要があれば、それも S1 に入れ、PR の説明に書く。受入基準は変えない。ただし、その直しが安全の線（人あて〔`decider: human`〕のゲートの待ちに AI が答えない・main へ入れる承認に AI が答えない）に触れるときは、実装で決めずに、オーナーへ上げる。
- **理由**: 受入基準は利用者から見た振る舞いで書いてあり、前提が崩れても振る舞いは同じに保てる。前提ごとにスライスや Issue を分けると、S1 だけで価値が出る形が崩れる。一方、安全の線は、この仕様が守るために置いたもので、実装の都合で動かすと、人あてと定義したゲートの意味が変わる。
- **代替案**: (a) 前提が崩れたら S1 を止め、仕様を直してから再開する。前提の多くは小さな直しで同じ振る舞いになるので、往復が増えるだけになる。採らない。(b) 直しの大小を問わず実装で決める。安全の線を実装の判断で越えうる。採らない。
- **影響範囲**: S1 の触るファイルの数（前提が崩れれば、フローの runtime の検査・実行、判断点の起動の引数のあたりが数件増える）。PR の説明。

### 実物の振る舞いの確かめ方: 受入基準にせず、出した後の実績で確かめる

- **決めた元**: これまでの問いと答え 2-2・オーナーの添え書き 2
- **採用案**: 実物のレビュー対応のステップが `continue_only` と `needs_human` を正しく分けて返すか、実物のスーパーバイザーが実行の記録を読んで `respond` と答えるか（`abort` を選ばずに上げるか）は、受入基準に足さない。受入基準は、テスト用の委譲先と判断点で確かめられる範囲に置く。実物の振る舞いは、S1 を出した後の実績（`review-continue` に入った件数と中身）で確かめ、S2 を決めるときに見る。出した後の最初の 5 件は、対話のセッションが中身を読んでオーナーへ報告する。
- **理由**: 実物の AI の振る舞いを受入基準に入れると、完了の検証が人の判定を待つことになり、S1 の完了が止まる。AI の振る舞いの良し悪しは、件数を重ねた実績の方が確かめやすい。最初の 5 件を人が読むことで、誤って進めた待ちを早く見つけられる。
- **代替案**: 人が判定する受入基準として足す（要人間判定）。完了の検証で人の判定を待ち、1 件の実例では振る舞いの傾向が分からない。採らない。
- **影響範囲**: 受入基準（実物の振る舞いの行を持たない）。出した後の運用（対話のセッションによる最初の 5 件の報告）。

### そのほかの領域

- 機密データ・外部連携・DB スキーマ: 該当しない（ストアの列・テーブルは足さない。外部へ送る物は増えない。契約の `requested_action` に足す欄は、省略できる真偽の欄。今の読み手が知らない欄を無視するかは確かめていないので、着手のときに確かめる）。
- S3 も該当しない。ストアの列・契約の欄は足さず、S1 で入った欄を使う。スーパーバイザーが `quality-failed`・`quality-stalled` の待ちで読む範囲は、その待ちを出した実行の記録まで広がる（`review-continue` の待ちですでに読んでいる範囲と同じ）。
