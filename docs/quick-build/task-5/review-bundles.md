# レビューの束ね（task-5 / Issue #1472: サイクルの対象の絞り込み）

## 観点ごとのレビューの状態

| 観点 | 状態 | 残った指摘 | 外した指摘 |
|---|---|---|---|
| セキュリティ | 完了 | 0 | 1 |
| インフラ | 完了 | 1 | 3 |
| 機能 | 完了 | 3 | 3 |

## 推奨ごとの束の数

| 推奨 | 束の数 |
|---|---|
| 直す | 3 |
| 後回し | 1 |
| 捨てる | 0 |

注: 指摘のうち 2 件（B1・B2）は、回りの終わりの数え（`internal/core/cycle_work.go` の `countRoundWork`）と、その数えが決める「回りを続けるか」に関わる。直すときは、開始の数え（`CountCycleWork`）・回りの終わりの数え・範囲外の実行の扱いを、まとめて見直すことを勧める。

## B1: 範囲外の実行が観測の待ちに入ると、絞り込みの間ずっと進まない（推奨: 直す）

- 推奨の理由: 完了条件 3 の「既存実行の状態確認を維持する」に反する。絞り込みの前から走っていた実行が、解除するまで止まる。原因は `pollOne` の分岐の順で、局所的に直せる。
- 重さ: medium
- 領域: `internal/core/contract_delegate_after.go`、`internal/core/cycle_work.go`（`countRoundWork` の parked）
- 含む指摘:
  - 機能・`internal/core/contract_delegate_after.go:596` — 範囲外の実行は、`if !inScope { return rep, nil }` が、観測の待ちを進める `resumeObservation`（614 行目）より前で返る。加えて、`countRoundWork` が範囲外の待ちの実行を作業中の数から引く（`w.Active = max(0, w.Active-parked)`）ので、この実行のために回りは続かない。根拠: `resumeObservation` の注釈には「観測の待ちは、接続ツール側で resume を呼ばれて初めて進むことがある」とある。仮定 A4 が止めるのは、新しい回答・反映・レビューの自動開始だけ。仕様（`docs/features/core-redesign.md` の追記）にも「既存実行の状態確認・結果の記録と回収…はワークスペース全体で継続する」とある。

## B2: 回りの終わりの数えが変わり、接続ツールの宣言の無いワークスペースでサイクルが空回りする（推奨: 直す）

- 推奨の理由: 絞り込みを使わない従来のワークスペースに影響する。「片付いた（settled）」で終わっていたサイクルが、3 回り空回りしてから「行き詰まり（stalled）」で終わる。承認や回答の後の自動起動も、この空回りを始める。開始の数えと同じく `conn != nil` のときだけ足せば揃う。
- 重さ: low（観点はインフラ。従来の利用者への後退なので、直すに寄せた）
- 領域: `internal/core/cycle_work.go`（`countRoundWork`）、`internal/core/cycle_run.go`（`advancePhaseSkipped`）、`internal/core/cycle_start.go`（`CheckCycleStart`）
- 含む指摘:
  - インフラ・`internal/core/cycle_work.go:401` — `st.Run = len(startable) + len(stalls) + flowHolds + len(picked.Blocked)` を、接続ツールの宣言の有無を見ずに代入している。変更前は `st.Run = len(picked.Blocked)` だけだった。開始の数え（`CountCycleWork`、173 行目）は、下書きと保留を `if conn != nil { … }` の中でだけ足す。宣言が無いと委譲の段は飛ばされる（`cycle_run.go` の 585〜596 行目）ので、下書きを始める処理と保留を確かめ直す処理（`delegate.go` の 721・736 行目）が動かない。その結果、毎回り「始められる数が 1 以上・進みなし・作業中の実行なし」になり、`roundGovernor.decide` が待ち（30 秒）を挟んで `cycleStalledRounds` 回で行き詰まりを返す。
  - 関連: 機能の観点は、同じ行を「要件外の挙動の変更」として出したが、宣言のあるワークスペースでは空回りを確かめられず外した（末尾の「外した指摘」を参照）。インフラの指摘は、宣言が無い場合に限った別の経路で、こちらは成り立つ。

## B3: 要件 §5 が求める振る舞いの試験が足りない（推奨: 直す）

- 推奨の理由: task.md の §5 は「学びと改修提案の範囲、予算・排他・承認・並列制御の維持も自動テストに固定する」と求めている。分岐を足した箇所の多くが試験の無いまま残っている。B1・B2 のような数えの食い違いも、試験があれば拾えた。
- 重さ: medium
- 領域: `internal/core/cycle_scope_test.go`（J6 の対象の選び方・反映・回りの数え・予算と並列の枠）
- 含む指摘:
  - 機能・`internal/core/cycle_scope_test.go` — 次の振る舞いに試験が無い。(a) 学びの対象を最後の回りの実効範囲に限ること（`selectJ6AutoTargets` の絞り込み・`runCyclePhases` の `lastScope`）。(b) 範囲外の反映を新しく始めず、既存の実行の監視だけを続けること（`ListExecutableReleases`・`listReleaseMonitors`・`chooseReleasePath` / `judgeRelease` の `waiting_delegate`）。(c) 範囲外の実行が待ちに入ったとき、回りを続ける理由から外れ、並列の枠の数え方（room）は変わらないこと。(d) サイクルの途中の区切り分けで生まれた子孫が、次の回りの範囲に入ること。(e) 予算・排他・並列の枠が、絞り込みの下でも保たれること。根拠: `SetCycleScope`・`cycle_scope` を使う試験は `internal/core/cycle_scope_test.go`・`export_test.go`・`internal/server/cycle_scope_test.go` の 3 ファイルだけ。

## B4: 保存済みの選択に消失した課題があると、課題を足して保存できず、理由も伝わらない（推奨: 後回し）

- 推奨の理由: 起きるのは、選んだ課題が後で消えたときに限られる。消失した課題のチェックを外せば保存できるので、回避の手段がある。保存の前に消失した ID を除くか、消失を外すよう促す文を出せば直る。
- 重さ: low
- 領域: `web/src/cycle/CycleScopePanel.tsx`
- 含む指摘:
  - 機能・`web/src/cycle/CycleScopePanel.tsx:28` — `const selection = draft ?? current?.selected ?? []` の `current.selected` に、消失した ID も入る（core の `readCycleScopeTx` は保存値のまま返す）。課題を足すと消失した ID が残ったまま送られ、`SetCycleScope` が ID ごとの `loadChallenge` で `ErrNotFound` になり、保存全体が失敗する。画面は「保存できませんでした: …。保存済みの対象は変更していません。」と出すだけで、消失した ID のラベルも「（消失）」だけ。

## 外した指摘

### セキュリティ

- `internal/server/cycle_scope.go:29`（low）— 絞り込みの設定と解除で、本人確認も作業ログへの記録もしない。理由: この口も全体の Host・Origin・CSRF の検査を通る。絞り込みは対象を狭める設定で、解除しても既定の「すべての課題」に戻るだけなので、新しい権限は生まれない。同種の `cycle/stop` も本人確認なしの書き込みの口。記録の要否は機能の観点の問題。

### インフラ

- `internal/core/cycle_status.go:113` / `web/src/cycle/CycleScopePanel.tsx:146`（low）— 保存済みの絞り込みが不正な値だと、サイクルの状態の API と画面が読めなくなり、画面から解除できない。理由: DB の CHECK 制約と `SetCycleScope` の検査があり、書き出しファイルを手で直して取り込んだときか、DB を直接いじったときにしか起きない。黙って全体対象へ戻さないのは仮定 A7 のとおり。
- `internal/core/release_tidy.go:41`（low）— 絞り込みの間は、範囲外の承認待ちの反映の片付けが止まる。理由: 片付けには検証中へ戻すという新しい処理を始める動きも含まれ、止めるかは仕様の解釈の問題。インフラの欠陥とは確かめられない。解除すれば再開する。
- `internal/core/cycle_scope.go:66`（low）— 絞り込みの設定中は、`readCycleScopeTx` のたびに区切り分けの JOIN と `evaluateDependencies` が走る。理由: 明らかな性能の劣化とは確かめられない。設定が無いときは早く戻り、`evaluateDependencies` は既存の処理でも回りごとに呼ばれている。

### 機能

- `internal/core/cycle_work.go:393`（low）— `countRoundWork` に、下書き・行き詰まり・フロー定義の保留が絞り込みの有無によらず足された。理由: 反証された。開始の数えと揃える変更で、空回りや不具合が起きる条件は確かめられなかった（ただし、宣言が無い場合の空回りはインフラの観点が B2 で確かめた）。
- `web/src/mock/api.ts:497`（low）— モックでは、選択があるときだけ実行中へ移るので、E2E は選んだ課題だけが進むことを確かめていない。理由: 好みの問題。E2E に求められる操作の流れは確かめており、選んだ課題だけが進むことは core の試験（`TestCycleScopeRoundSnapshotAndAutomaticStart`）が持つ。
- `web/src/cycle/CycleScopePanel.tsx:25`（low）— 保存の直後に、保存前の値の読み直しが届くと、保存前の範囲が一瞬表示されうる。理由: 確かめられない。起きても次の読み直しで直る一時の表示で、要件には反しない。

## オーナーの添え書きへの対応（run 20261203-131433-648511）

- B1（対応）: 範囲外でも観測待ちの再読・回答なしの resume を続ける。回りの数えでは観測待ちを除外せず、開始の数えにも含める。回答・レビューの自動開始は範囲内に限る。回帰試験を追加。
- B2（既存実装で解消済み）: 現在の countRoundWork は conn == nil で早期 return しており、下書き・行き詰まり・フロー定義の保留の加算には到達しない。重複修正はせず、下書き待ちが存在しても宣言なしで settled になる回帰試験を追加。
- B3（試験追加）: 学びの対象選択、範囲外の反映の監視対象選択、回答待ちの回りの数えと共有並列枠、区切り分けの前後の範囲スナップショット、課題の予算、サイクルの排他を実ストアで確認。
- B4（対応）: 消失 ID を保存値から除外し、除外の予告と保存結果を表示する。対象が空になる保存は無効にし、明示的な解除と区別する。
- B5（対応）: 完了・取り下げの課題を選択候補から外し、状態札は課題一覧と共通の status_label を用いる。保存済みの対象外課題は別に表示し、保存時に除外する。B4 と合わせて UI 回帰試験を追加。

追加検証: 実際のサイクルの最終回りでの J6 対象、範囲外の反映の status の読み取りと land の抑止、サイクル総予算による停止も試験に固定した。Go の関連回帰試験、UI の cycle 配下 30 件、TypeScript 型検査、変更 UI の Biome 検査は通過。全体の品質ゲートはフローの次段で実行する。

## オーナーの追加指示 F1〜F3 への対応（run 20261203-131433-648511）

- F1（対応）: B5 の保存時除外を訂正した。区切り分けの元の取り下げ課題は、保存された選択から子孫を辿る起点であり、完了課題も依存・反映待ちに関わるため、自動除外しない。新規選択候補からは完了・取り下げを外し、保存済みのものは状態付きで残す。保存時に除くのは current.missing または課題一覧に存在しない ID だけ。空の保存は不可、解除は明示的に空配列と clear=true を送る。UI 試験で選択維持、消失のみの除外、空保存の禁止、解除を確認。
- F2（対応）: 題名が取得できないとき ID を題名として重ねない。UI 試験で消失表示の ID が一度だけ現れることを確認。
- F3（試験追加）: resumeObservation の範囲外分岐は既に実装済み。観測の resume が回答待ちを返す場合と、統合先への反映結果を読めない場合の双方を実ストアで試験し、オーナーの保留になりスーパーバイザー待ちにならないことを固定した。

検証: Go の TestCycleScope・TestUpstreamUnreadable・TestPollContractRuns_Observe、UI cycle 配下 31 件、TypeScript 型検査、変更 UI の Biome 検査。全体ゲートは次段で実行する。
