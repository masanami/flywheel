# システムのフローで、品質検査・CI・上げる前のゲートの宣言を利用者の home からも読む

## 概要

flywheel のシステムのフロー（タスクの実装のフローと、反映のフロー `reflect`）は、品質検査・CI の運用・上げる前の検査の宣言（`.claude-harness/quality-gate.json`・`ci.json`・`promotion-gate.json`）をリポジトリの中からだけ読んでいる。これを、リポジトリに宣言が無いときは利用者の home（`~/.claude-harness/repos/<owner>/<repo>/`）から読むようにする。claude-harness#433（masanami/claude-harness#434）で claude-harness の runtime に入れたのと同じ変更を、flywheel がシステムで持つ写しへ入れる。

取り込み元: masanami/flywheel#1786（Refs masanami/claude-harness#433）

## 背景と目的

- 自分以外のリポジトリ（他人のもの・仕事のもの）で flywheel を使うとき、ハーネスのための設定ファイルをそのリポジトリにコミットしたくない（オーナー 2026-12-09）。
- claude-harness#433（オーナー決定 2026-12-09・案 A）で、claude-harness の runtime は、宣言が PR の宛先に無ければ利用者の home から読むようになった。
- flywheel は同じスクリプトの写しをシステムで持っている（`internal/flow/assets/files/workflows/scripts/` の `quality-gate.sh`・`ci-wait-pr.sh`・`promotion-gate.sh`、`internal/flow/assets/files/workflows/schemas/quality-gate.json` など）。写しは claude-harness#434 より前の形なので、flywheel のフローでは home の宣言が読まれない。

## いまの振る舞い（確かめた事実）

この節は、対象のリポジトリ（flywheel）と、手元の claude-harness（`~/.claude/plugins/marketplaces/masanami-harness`、plugin.json の version 5.6.0）を読んで確かめたもの。

### flywheel のシステムの写し

- `quality-gate.sh`: `HARNESS_WORKSPACE_QUALITY_GATE` が在れば `workspace-quality-gate.sh quality` へ `exec` する（ワークスペースの品質検査が最優先）。無ければ `origin/<base>` を取り直し、そのコミットの `.claude-harness/quality-gate.json` だけを読む。無ければ `result: undeclared`。宣言の形はキー `lint`・`typecheck`・`test` で値は文字列だけ。記録の `declaration` は `{path, ref, commit, sha256}` で、`source` は無い。
- `schemas/quality-gate.json`: `declaration` は `required: [path, ref, commit, sha256]`・`additionalProperties: false`。
- `workspace-quality-gate.sh`: 記録の `declaration` を `{path: <.flywheel/quality-gates.yaml>, ref: "workspace:<owner>/<repo>", commit: "", sha256: <宣言のハッシュ>}` で出す（`source` は無い）。
- `ci-wait-pr.sh`: `--base` があれば `${HARNESS_SCRIPTS_DIR}/ci-trigger.sh --base <base>` を呼ぶ。読み手が非 0 で終わると、終了コードに関わらず「Warning: ci-trigger.sh failed」を出して per-push（CI を待つ）として続ける。exit 3 の区別は無い。
- `internal/flow/engine/pullrequest_actions.go` の `afterMergeCI`: マージ前のチェックの確認（`checksNotPassing`）で、`<ScriptsDir>/ci-trigger.sh --base <base>` を呼ぶ。失敗（exit 3 を含む）は「after-merge ではない」＝チェックを見る側に倒す。
- `promotion-gate.sh`: `HARNESS_WORKSPACE_QUALITY_GATE` が在れば `workspace-quality-gate.sh promotion` を回す。無ければ、検査する先頭（`$head`。反映のための切り離した作業ツリーの HEAD＝統合ブランチの先頭）の `.claude-harness/promotion-gate.json` を読む。無ければ `quality-gate.sh --base <base>` を回して、その結果で pass/fail を決める。宣言の形は `{"command": [<文字列>, ...]}`。
- `ci-trigger.sh`・`ci-wait.sh`・`quality-check-runner.sh` は flywheel には写しが無く、解決したプラグイン（`claude-harness-run --plugin-root`）の `scripts/`（`HARNESS_SCRIPTS_DIR`）から呼ぶ。対応するプラグインの版は `4.9.0 以上 6.0.0 未満`（`internal/flow/plugin.go`）。
- ステップの子の環境（`engine.childEnv`）には `HARNESS_SCRIPTS_DIR` と `HARNESS_RUN_DIR`（run ディレクトリの絶対パス）が入る。
- 切り離した runner へ明示して渡す環境変数は `HOME`・`USER`・`PATH` ほか（`internal/flow/detach.go` の `runnerPass`）。`HARNESS_HOME_DECLARATIONS_DIR` は入っていない（親プロセスの環境から引き継がれるだけ）。
- ワークスペースの品質検査（`.flywheel/quality-gates.yaml`）は、`flow.loadQualityGates`（`internal/flow/quality_gates.go`）が run の開始時に読み、`engine.StartParams.QualityGates` を通して `run_started` の `quality_gates` に固定する。対象は、定義に `quality-gate` か `promotion-gate` を走らせる command のステップがあり、origin の `<owner>/<repo>` が宣言にあるリポジトリだけ。固定した設定が在る run では、エンジン（`internal/flow/engine/command.go`）が `quality-gate`・`promotion-gate` のステップに `HARNESS_WORKSPACE_QUALITY_GATE` を渡し、両方のステップがワークスペースの品質検査で回る（宛先・home の宣言を読む道は無い）。

### claude-harness#434 の形（写す元）

- `plugin/scripts/lib/declarations.sh`: 宣言を「宛先のコミット → home」の順に読む `decl_read <名前> <宛先のコミット>`（`DECL_SOURCE`＝`base`・`home`・`none`、`DECL_CONTENT`、`DECL_SHA256`、`DECL_HOME_PATH`）。home の根は `HARNESS_HOME_DECLARATIONS_DIR`（絶対パスでなければ誤り）、無ければ `$HOME/.claude-harness/repos`。`<owner>/<repo>` は `git config --get remote.origin.url` から求め、求められない（ローカルのパス等）ときは home を見ない。
- 同じ lib の `snapshot`（`bash lib/declarations.sh snapshot`）は、`$HARNESS_RUN_DIR/declarations/home.json` に、home の 3 つの宣言の絶対パスと sha256（無ければ null）を、schema `harness.home-declarations/v1` で控える。既にあれば書き換えない。宣言のファイルが在るのに通常のファイルでない・読めないときは非 0 で終わる（中身が JSON として壊れていても、読めれば sha256 を控える）。
- home を見るたびに控えと突き合わせ（パス・在る無い・sha256）、違えば宣言を使わずに 3 を返す。控えの無い run では、最初に home を見たときに控えを作る。`HARNESS_RUN_DIR` が無いときは突き合わせない。
- claude-harness の runtime の `quality-gate.sh` は `${HARNESS_SCRIPTS_DIR}/lib/declarations.sh` を `source` し、`decl_read` が非 0 なら非 0 で終わる（step_error）。記録の `declaration` は `{source, path, ref, commit, sha256}`（home のときは `path` が絶対パス）。宣言の形に、ゲートの値 `{"cmd", "dir"}` と最上位の `dir` を受ける（claude-harness#436）。
- claude-harness の `ci-trigger.sh` は lib で `ci.json` を読み、home の宣言が変わっていたら stdout に何も出さずに exit 3。記録の `declaration` に `source`（home のときは `sha256` も）を出す。claude-harness の runtime の `ci-wait-pr.sh` は、読み手の exit 3 を per-push に倒さずに非 0 で終わる。

## 用語

- **宛先の宣言**: PR の宛先（`origin/<base>`）のコミットにある `.claude-harness/<名前>`。上げる前の検査では、反映先（`origin/<base>`）のコミットにあるもの。
- **home の宣言**: `<根>/<owner>/<repo>/<名前>`。`<根>` は `HARNESS_HOME_DECLARATIONS_DIR`、無ければ `$HOME/.claude-harness/repos`。
- **控え**: run ディレクトリの `declarations/home.json`。run を始めたときの home の 3 つの宣言の在る・無いと sha256。
- **ワークスペースの品質検査**: ワークスペースの `.flywheel/quality-gates.yaml` の宣言（run の開始時に固定したもの）。
- **ワークスペースの品質検査が対象のリポジトリの run**: run の開始時に `loadQualityGates` が設定を返し、`run_started` の `quality_gates` が在る run。この run でも、`ci.json` を読むステップ（S2）を持つ run は控えを作る。

## 機能要件

### 共通: 読む順と読み方（S1）

- 宣言の読み方は、claude-harness の `plugin/scripts/lib/declarations.sh` の写しを、flywheel のシステムのスクリプトの置き場（`internal/flow/assets/files/workflows/scripts/lib/declarations.sh`）に置いて使う。読み方（読む順・home の置き場・`<owner>/<repo>` の求め方・控えの形・突き合わせ方）は写す元と同じにし、flywheel で独自に書き直さない。
- lib の場所は、控えを作るとき（エンジン）も、システムのスクリプト（`quality-gate.sh` ほか）が読むときも、システムの写し（ワークフローの置き場 `WF.Dir` の `scripts/lib/declarations.sh`。`workflow.ScriptPath` がシステムの側として探す `filepath.Join(workflowDir, "scripts")` の下）に揃える。`HARNESS_SCRIPTS_DIR`（プラグイン側）の lib は使わない（クリティカル設計決定 1 の採用案のとおり、プラグインの版に lib が在るかに左右されないため）。システムの `quality-gate.sh` は、自分のファイルの置き場からの相対（`lib/declarations.sh`）で lib を `source` する。
- システムのファイルを足す・変えるときは、`internal/flow/assets/SHA256SUMS` の該当行（`<sha256>  <files/ からのパス>`）を足す・直す（`internal/flow/assets/assets.go` の埋め込みの検査が、この一覧と突き合わせるため）。S1 では、新しい `lib/declarations.sh` の行を足し、変える `quality-gate.sh`・`workspace-quality-gate.sh`・`schemas/quality-gate.json` の行を直す。
- 品質検査の宣言を読む順は、**ワークスペースの品質検査 → 宛先の宣言 → home の宣言** とする。ワークスペースの品質検査が対象のリポジトリにあれば、宛先と home は読まない（いまの `quality-gate.sh` の先頭の分かれ道をそのまま保つ）。
- ステップが宣言を読むとき、宛先に宣言が在れば、宛先の宣言だけを使い、home の宣言は読まない（home の宣言の中身が宣言の形になっていない・壊れた JSON でも、それを理由に止まらない）。ただし、home の宣言のファイルがそもそも読めない（ディレクトリになっている等）ときは、run の始めの控えで止まる（下の「共通: run の始めの控えと照合」。オーナー決定 2026-12-09）。
- home の宣言は、宛先に無いときだけ読む。`<owner>/<repo>` を求められないリポジトリでは home を見ず、宣言が無いのと同じに扱う。
- 宛先を origin から取り直せないときは、いまと同じく非 0 で終わる（home へ落ちない。宛先に無いと分からないため）。

### 共通: run の始めの控えと照合（S1）

- flywheel のエンジンは、run を始めるとき（最初のステップの子が動く前）に、システムの `lib/declarations.sh snapshot` を、run を始めたディレクトリ（`StartParams.Cwd`）で、`HARNESS_RUN_DIR` に run ディレクトリの絶対パスを入れて呼び（lib は上の「共通: 読む順と読み方」のとおりシステムの写しを使う）、`declarations/home.json` を作る。claude-harness の `engine.Start` が同じ lib の `snapshot` を呼ぶのに合わせる（Go で書き直さない）。
- 控えを作るのは、定義に、宣言を読むステップがある run だけにする。S1 で宣言を読むステップは、`run` が `quality-gate` か `promotion-gate` の command のステップ（`promotion-gate.sh` は、`promotion-gate.json` が無いときに `quality-gate.sh` を呼び、S1 の時点で home の `quality-gate.json` を読みうるため、`promotion-gate` も S1 の対象に入れる）。それ以外の run（仕様の下書き等）では控えを作らない（home の宣言が壊れていても、宣言を使わない仕事を止めない）。
- ワークスペースの品質検査が対象のリポジトリの run（`StartParams.QualityGates` が在る run）では、S1 の宣言を読むステップ（`quality-gate`・`promotion-gate`）があっても控えを作らない。その run の `quality-gate`・`promotion-gate` のステップはワークスペースの品質検査で回り、home を読む道が無いため（オーナー決定 2026-12-09）。この判定は run の開始時に固定されるので、run の始めに決まる。ただし、`ci.json` を読むステップ（S2 で足す）を持つ run は、ワークスペースの品質検査の対象のリポジトリでも控えを作る（`ci.json` はワークスペースの品質検査で置き換わらず、home を読む道があるため。下の S2 の節・クリティカル設計決定の 3）。S1 の実装範囲では、この例外は入らない。
- 上の 2 つに当たらない run（宣言を読むステップがあり、ワークスペースの品質検査の対象でない run。S2 以降は、`ci.json` を読むステップを持つ run も含む）で控えを作れない（home の宣言が在るのに読めない・`HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでない・書けない）ときは、run を始めずに誤りで終わり、理由（lib の stderr）を残す。宛先に宣言があるかどうかは run の途中で宛先が進むと変わりうるので、宛先に宣言があっても、この扱いは変えない（オーナー決定 2026-12-09）。
- 控えの後、ステップが home の宣言を読むたびに控えと突き合わせ、パス・在る無い・sha256 のどれかが違えば、その宣言を使わずにステップを止める（fail-closed）。止まったステップは step_error になり、理由に「run の途中で home の宣言が変わった。変えた宣言を使うには新しい run を始める」旨が残る。
- 控えの無い run（この変更より前の版で始めて、この版で再開した run）では、lib の決まりどおり、最初に home を見たときに控えを作る。
- 控えを作るときと、ステップが宣言を読むときとで、home の根を同じにする。切り離した runner へ渡す環境変数（`internal/flow/detach.go` の `runnerPass`）に `HARNESS_HOME_DECLARATIONS_DIR` を足す。

### 品質検査（quality-gate.sh・S1）

- システムの `quality-gate.sh` は、ワークスペースの品質検査が無いとき、`decl_read quality-gate.json <宛先のコミット>` で宣言を読む。`decl_read` が非 0（読めない・home の宣言が控えと違う）なら非 0 で終わる。
- 宛先にも home にも無ければ `result: undeclared` を返す。`message` には、宛先にも home にも無いこと、home の置き場（求められたときは絶対パス）と、「リポジトリにコミットしたくなければ home に置いて新しい run を始める」旨を書く。
- home の宣言が宣言の形になっていない・ゲートが 1 つも走らない・コマンドが拒否されたときの扱いは、宛先の宣言と同じ（`undeclared`）。`message` の場所の書き方は「home の `<絶対パス>`（宛先に宣言が無いため）」にする。
- 宣言の形は、いまの写しと同じ（キー `lint`・`typecheck`・`test` で値は文字列）。ゲートの値 `{"cmd", "dir"}` と最上位の `dir`（claude-harness#436）はこの課題では受けない（「やらないこと」）。
- 記録（ステップの出力）の `declaration` に `source` を足す。
  - 宛先から読んだ: `source: "base"`、`path` はリポジトリの中のパス（`.claude-harness/quality-gate.json`）。
  - home から読んだ: `source: "home"`、`path` は home の宣言の絶対パス、`sha256` は home の宣言の sha256。
  - どちらにも無い: `source: "none"`、`path` はリポジトリの中のパス、`sha256` は空文字。
  - ワークスペースの品質検査で回した: `source: "workspace"`（flywheel だけの値。`workspace-quality-gate.sh` が出す）。`path`・`ref`・`commit`・`sha256` はいまと同じ。
- `schemas/quality-gate.json` の `declaration` は `source` を必須にし、値を `base`・`home`・`none`・`workspace` に限る。`ref`・`commit` は宣言を探した宛先の版のまま（home から読んだときも宛先の版を残す）。

### CI の運用の宣言（ci.json・S2）

- `ci.json` の読み手 `ci-trigger.sh` を flywheel のシステムに写し（`internal/flow/assets/files/workflows/scripts/ci-trigger.sh`。システムの `lib/declarations.sh` を使う）、システムの `ci-wait-pr.sh` と、エンジンの `afterMergeCI` は、プラグインのものではなくシステムの写しを呼ぶ。
- `ci-wait-pr.sh` は、読み手が exit 3（home の宣言が控えと違う）で終わったら、per-push に倒さずに非 0 で終わる（step_error）。exit 3 以外の失敗は、いまどおり per-push として CI を待つ。
- `afterMergeCI`（マージ前のチェックの確認）は、読み手が exit 3 で終わったら、チェックを見る側に倒さずにそのステップを止める（step_error）。
- 控えを作る対象（S1 の「共通: run の始めの控えと照合」）に、`run` が `ci-wait-pr` の command のステップと、マージ前にチェックを確かめる pull-request の種類のステップ（`ci.json` を読む）を足す。`ci.json` はワークスペースの品質検査では置き換わらないので、これらのステップを持つ run は、ワークスペースの品質検査の対象のリポジトリでも控えを作る。その控えを作れなければ（home の宣言が在るのに読めない等）、S1 と同じく、宛先に宣言があっても run を始めずに誤りで終わる。
- 読む順は品質検査と同じく 宛先 → home。`ci.json` にはワークスペースの品質検査に当たるものは無い。

### 上げる前の検査（promotion-gate.json・S3）

- システムの `promotion-gate.sh` も lib の読み方を使う。`promotion-gate.json` は、反映先（`origin/<base>`。品質検査・CI と同じ「宛先」）を origin から取り直したコミットで探し、そこに無ければ home を見る（オーナー決定 2026-12-09）。検査する先頭（統合ブランチの先頭 `$head`）の `promotion-gate.json` は読まない。
- 読む順は **ワークスペースの品質検査 → 反映先の宣言 → home の宣言 → （どれにも無ければ）従来の品質検査（`quality-gate.sh --base <base>`。それ自身が 宛先 → home の順に読む）**。
- この決定の理由: 3 つの宣言の読み方がそろい、検査される側（統合ブランチへ入れたタスクの PR）の変更で上げる前の検査を弱められない（品質検査が宛先から読む理由と同じ）。
- 振る舞いの変化: いま統合ブランチの先頭にだけ `promotion-gate.json` を置いて効かせているリポジトリでは、その宣言が反映先へ入るまで効かず、その間は（home にも無ければ）従来の品質検査で回る。宣言の追加・変更が上げる前の検査に効くのは、その変更が反映先へ入った後の反映からになる。
- 反映先を origin から取り直せないときは非 0 で終わる（home へ落ちない）。
- home の宣言が控えと違えば止まる（非 0。step_error）。
- 控えを作る対象には、`run` が `promotion-gate` の command のステップを持つ run が S1 で既に入っている（S1 の「共通: run の始めの控えと照合」）。S3 で足すのは、`promotion-gate.sh` 自身が `promotion-gate.json` を lib で読むことだけ。
- 記録に `declaration`（`source`・`path`・`sha256` ほか）を足す。いまの `schemas/promotion-gate.json` は `declaration` を任意の object として受けるので、形を決めて書く。

既存の仕様 `docs/features/flow-customization.md` の「昇格前の品質検査（#1434）」の 2 行目（83 行目。「既存の `.claude-harness/promotion-gate.json` のコマンドを使う。宣言が無いリポジトリでは従来の品質検査を行う。…」）は、S3 で、宣言を探す版（反映先）と home の扱いをこの文書へ参照する形に書き換える。この文書の S1・S2 は flow-customization.md の受け持ちを変えない。

## 既存の文書との整合

- `docs/features/flow-customization.md` の 83 行目（上げる前の検査の宣言の読み方）は、S3 で書き換える（上の「上げる前の検査」）。S1・S2 では変えない。
- 宣言の置き場（宛先 → home）と控えの仕組みは、利用者向けの文書（品質検査・CI の運用の宣言を説明している所）にも書く。S1 で品質検査、S2 で CI、S3 で上げる前の検査の分を足す。

## スライス（出荷の単位）

| スライス | 内容 | 触るファイル数（概算） | 出荷条件 |
|---|---|---|---|
| S1 | 品質検査の宣言を home からも読む。`lib/declarations.sh` の写し、エンジンの run の始めの控え（ワークスペースの品質検査の対象の run は除く）、`quality-gate.sh` の 宛先 → home の読み方と照合、記録の `source`（`workspace-quality-gate.sh` とスキーマを含む）、runner へ `HARNESS_HOME_DECLARATIONS_DIR` を渡す、文書 | 12〜15（スクリプト 3・スキーマ 1・SHA256SUMS 1・エンジン 2〜3・detach 1・試験 3〜4・文書 1〜2） | リポジトリに `.claude-harness/` が無くても、home の `quality-gate.json` で品質検査が pass/fail を返し、run の途中で home の宣言を変えると品質検査のステップが止まる |
| S2 | CI の運用の宣言を home からも読む。`ci-trigger.sh` の写し、`ci-wait-pr.sh` と `afterMergeCI` の exit 3 の扱い、控えの対象の追加（`ci.json` を読むステップを持つ run は、ワークスペースの品質検査の対象のリポジトリでも控える） | 5〜7 | home の `ci.json` の after-merge で CI の待ちを飛ばし、run の途中で変えると CI を待つステップとマージ前の確認が止まる |
| S3 | 上げる前の検査の宣言を 反映先 → home の順に読む。`promotion-gate.sh`、`schemas/promotion-gate.json` の `declaration` の形、flow-customization.md の書き換え | 4〜6 | home の `promotion-gate.json` で上げる前の検査が回り、統合ブランチの先頭にだけ在る宣言は使われない |

実装対象: S1

## 受入基準

- [ ] ワークスペースの品質検査の宣言が無く、PR の宛先に `.claude-harness/quality-gate.json` が無いリポジトリで、`HARNESS_HOME_DECLARATIONS_DIR/<owner>/<repo>/quality-gate.json` に通るゲートを置くと、組み込みの品質検査のステップは `result: pass` を返す
- [ ] 同じ条件で、home の宣言のゲートが落ちると、品質検査のステップは `result: fail` を返し、`failure_excerpt` に落ちたゲートの出力が載る
- [ ] `HARNESS_HOME_DECLARATIONS_DIR` が無いとき、home の宣言は `$HOME/.claude-harness/repos/<owner>/<repo>/quality-gate.json` から読まれる
- [ ] `<owner>/<repo>` は origin の URL から求められ、https の形（`https://github.com/o/r.git`）と scp の形（`git@github.com:o/r.git`）のどちらでも同じ home の宣言が読まれる
- [ ] origin がローカルのパスのリポジトリでは home を見ず、宛先に宣言が無ければ `result: undeclared` を返す
- [ ] 宛先と home の両方に宣言があると、宛先の宣言が使われ、記録の `declaration.source` が `base` になる
- [ ] 宛先に宣言があり、home の宣言が壊れた JSON のとき、品質検査は宛先の宣言で回り、home の宣言を理由に止まらない
- [ ] 宛先にも home にも宣言が無いと、品質検査は `result: undeclared` を返し、`message` に home の置き場と「home に置いて新しい run を始める」旨が書かれる
- [ ] home から読んだとき、記録の `declaration` は `source: "home"`・`path` に home の宣言の絶対パス・`sha256` に home の宣言の sha256 を持つ
- [ ] 宛先にも home にも無いとき、記録の `declaration.source` は `none` で、`sha256` は空文字になる
- [ ] ワークスペースの品質検査（`.flywheel/quality-gates.yaml`）が対象のリポジトリにあると、宛先と home に宣言があってもワークスペースの品質検査で回り、記録の `declaration.source` が `workspace` になる
- [ ] `schemas/quality-gate.json` は、`declaration` に `source` が無い出力を拒む
- [ ] `schemas/quality-gate.json` は、`declaration.source` が `base`・`home`・`none`・`workspace` 以外の値の出力を拒む
- [ ] ワークスペースの品質検査の対象でないリポジトリで、定義に品質検査のステップを持つ run を始めると、最初のステップが動く前に、run ディレクトリに `declarations/home.json`（schema `harness.home-declarations/v1`、3 つの宣言の絶対パスと sha256。無い宣言は null）ができる
- [ ] ワークスペースの品質検査の対象でないリポジトリで、定義に品質検査のステップが無く、上げる前の検査（promotion-gate）のステップを持つ run を始めると、最初のステップが動く前に、run ディレクトリに `declarations/home.json` ができる
- [ ] 品質検査も上げる前の検査のステップも持たない定義の run では、`declarations/home.json` が作られない
- [ ] ワークスペースの品質検査が対象のリポジトリで、品質検査のステップを持つ run を始めると、`declarations/home.json` が作られない
- [ ] ワークスペースの品質検査が対象のリポジトリでは、home に読めない宣言（ディレクトリになっている等）があっても、品質検査のステップを持つ run は始まる
- [ ] ワークスペースの品質検査の対象でないリポジトリで、home に読めない宣言（ディレクトリになっている等）があると、品質検査のステップを持つ run は始まらずに誤りで終わる
- [ ] ワークスペースの品質検査の対象でないリポジトリで、home に読めない宣言（ディレクトリになっている等）があると、上げる前の検査のステップを持つ run も始まらずに誤りで終わる
- [ ] home に読めない宣言があって run が始まらないとき、その誤りの理由に、その home の宣言の絶対パスが含まれる
- [ ] `HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでないと、ワークスペースの品質検査の対象でないリポジトリで、品質検査のステップを持つ run は始まらずに誤りで終わる
- [ ] `HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでないと、ワークスペースの品質検査の対象でないリポジトリで、上げる前の検査のステップを持つ run も始まらずに誤りで終わる
- [ ] `HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでなくて run が始まらないとき、その誤りの理由に、`HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでないことが含まれる
- [ ] run を始めた後に home の `quality-gate.json` の中身を変えると、次の品質検査のステップは宣言を使わずに step_error で止まり、理由に「run の途中で home の宣言が変わった」旨が残る
- [ ] run を始めたときに home に無かった `quality-gate.json` を run の途中で置くと、次の品質検査のステップは step_error で止まる
- [ ] run を始めたときに home に在った `quality-gate.json` を run の途中で消すと、次の品質検査のステップは step_error で止まる
- [ ] `declarations/home.json` の無い run（前の版で始めた run）を再開すると、最初に home を見た品質検査のステップが控えを作り、そのステップは home の宣言で回る
- [ ] 切り離した runner で動く run でも、`HARNESS_HOME_DECLARATIONS_DIR` を設定した flywheel から始めると、控えと品質検査のステップが同じ根の home の宣言を読む
- [ ] 組み込みの `lib/declarations.sh` は、宛先に宣言が在るとき home を見ずに宛先の宣言を返す点で、claude-harness の `plugin/scripts/lib/declarations.sh`（写した版）と同じ結果を返す
- [ ] 組み込みの `lib/declarations.sh` は、宛先に宣言が無いとき home の宣言へ落ちる点で、claude-harness の `plugin/scripts/lib/declarations.sh`（写した版）と同じ結果を返す
- [ ] 組み込みの `lib/declarations.sh` は、home の宣言が控えと違うとき 3 を返す点で、claude-harness の `plugin/scripts/lib/declarations.sh`（写した版）と同じ結果を返す
- [ ] 組み込みの `lib/declarations.sh` は、控えの無い run で最初に home を見たとき控えを作る点で、claude-harness の `plugin/scripts/lib/declarations.sh`（写した版）と同じ結果を返す

## やらないこと

- claude-harness のリポジトリの変更（写す元は claude-harness#434 で入っている。flywheel のシステムの写しだけを変える）。
- 作業ブランチ（PR の head）の宣言を読むこと（実装した子が同じ PR で宣言を書き換えてゲートを弱められないようにする、いまの決まりを保つ）。上げる前の検査でも、検査する先頭（統合ブランチの先頭）の宣言は読まない（S3。オーナー決定 2026-12-09）。
- ゲートごとの実行ディレクトリ（claude-harness#436。品質検査の宣言でゲートの値を `{"cmd": <コマンド>, "dir": <ディレクトリ>}` の形で書け、最上位にも `dir` を書ける機能）の受け入れ。home から読むこととは独立に入れたり取り下げたりできるので、別の課題に分ける（オーナー決定 2026-12-09）。それまでは、`dir` を含む宣言は flywheel では形の誤り（`undeclared`）になり、同じ home の宣言を claude-harness と flywheel の両方では使えない。
- home の宣言の置き場を flywheel のワークスペース（`.flywheel/`）へ移すこと・ワークスペースの品質検査（`.flywheel/quality-gates.yaml`）を home の宣言で置き換えること（ワークスペースの品質検査は別の仕組みとして残し、home より優先するだけ）。
- run の途中で変えた home の宣言を、その run の中で使い直す口（変えた宣言を使うには新しい run を始める。claude-harness#433 と同じ）。
- home の宣言を書く・作るコマンド（置くのは利用者が手で行う。claude-harness#433 にも無い）。
- S2・S3 の受入基準（この下書きの実装対象は S1。S2 以降は後のスライスで受入基準を書く）。

## クリティカル設計決定

### 1. 読み方を写しの lib に寄せる（外部連携・機密データ）

- **採用案**: claude-harness の `plugin/scripts/lib/declarations.sh` を flywheel のシステムのスクリプトの置き場へ写し、`quality-gate.sh`（S1）・`ci-trigger.sh` の写し（S2）・`promotion-gate.sh`（S3）とエンジンの控えが、すべてこの写しを使う。
- **理由**: 取り込み元の Issue が「共通の読み方を写しに入れる」としている。プラグインの版（いまの対応範囲は 4.9.0 以上 6.0.0 未満）に lib が在るかに左右されず、同じ run の中で品質検査と CI が同じ読み方・同じ控えの形を使う。読み方を Go で書き直さない（写す元と食い違う実装を増やさない）。
- **代替案**: claude-harness の runtime と同じく `${HARNESS_SCRIPTS_DIR}/lib/declarations.sh`（プラグインの lib）を `source` する。写しは減るが、lib を持つプラグインの版へ `PluginMin` を上げる必要があり、古いプラグインでは品質検査が止まる。
- **影響範囲**: `internal/flow/assets/files/workflows/scripts/`（lib の追加・`quality-gate.sh`）、エンジンの開始（控え）。写しと写す元が離れないように、写す元の版を lib の先頭に書き、写す元の試験と同じ観点の試験を flywheel に置く。

### 2. 宛先 → home の順と、宛先優先（セキュリティ）

- **採用案**: ワークスペースの品質検査 → 宛先 → home。宛先に在れば home は見ない。作業ブランチは読まない。上げる前の検査も、検査する先頭ではなく反映先（`origin/<base>`）を宛先として同じ順に読む（S3）。
- **理由**: 宣言をリポジトリに置いているリポジトリの振る舞いを変えない。実装した子が触れる作業ツリーの中の宣言でゲートを弱められない、いまの決まりを保つ。home は子の作業ツリーの外にある。上げる前の検査を反映先から読むのは、3 つの宣言の読み方をそろえ、検査される側の変更で検査を弱められないようにするため（オーナー決定 2026-12-09）。
- **代替案**: home を宛先より優先する（利用者の手元の設定で上書きできるが、リポジトリが決めたゲートを手元で弱められる）。上げる前の検査だけ、いまどおり検査する先頭で探す（振る舞いの変化は最小だが、統合ブランチへ入れたタスクの PR が宣言を書き換えて検査を弱められる余地が残る）。
- **影響範囲**: `quality-gate.sh`（S1）・`promotion-gate.sh`（S3）。ワークスペースの品質検査の分かれ道はいまの位置のまま。S3 では、統合ブランチの先頭にだけ在る `promotion-gate.json` は反映先へ入るまで効かなくなる。

### 3. home の宣言を run の始めに固定する（セキュリティ）

- **採用案**: 宣言を読むステップを持つ run の開始時に、home の 3 つの宣言の sha256 を run ディレクトリへ控え、読むたびに突き合わせて、違えば止める。宣言を読むステップは、`run` が `quality-gate`・`promotion-gate` の command のステップ（S1）と、`run` が `ci-wait-pr` の command のステップ・マージ前にチェックを確かめる pull-request の種類のステップ（`ci.json` を読む。S2）。ただし、ワークスペースの品質検査の対象の run で、読むのが `quality-gate`・`promotion-gate` だけの run は除く（`ci.json` を読むステップを持つ run は、ワークスペースの品質検査の対象のリポジトリでも控える）。控えを作れなければ（home の宣言が在るのに読めない・`HARNESS_HOME_DECLARATIONS_DIR` が絶対パスでない・書けない）、宛先に宣言があっても run を始めない（オーナー決定 2026-12-09）。
- **理由**: home の宣言は Git の外にあり、宛先の宣言のようにコミットで版が決まらない。run の途中で（子のプロセスを含めて）書き換えてゲートを弱められないようにする。claude-harness#433 と同じ守り方にして、同じ home の宣言の扱いを 2 つのハーネスでそろえる。宛先に宣言があるかどうかは run の途中で宛先が進むと変わりうるので、run の始めに控えを取れない run は始めない。例外の理由: ワークスペースの品質検査の対象の run では、`quality-gate`・`promotion-gate` のステップがワークスペースの品質検査で回り、home を読む道が無いので、それらのステップのためには控えを作らない（home を読まない run を home の読めなさで止めない。対象かどうかは run の開始時に固定されるので、run の始めに決まる）。一方、`ci.json` はワークスペースの品質検査では置き換わらず、対象のリポジトリでも home の `ci.json` を読む道があるので、`ci.json` を読むステップを持つ run は控える（オーナー決定 2026-12-09）。
- **代替案**: 控えを取らず、読むたびの中身をそのまま使う（変えられても気づけない）。run の始めに中身ごと run ディレクトリへ写して以後は写しだけを読む（途中で変えても止まらずに始めの版で続くが、写す元の lib と形が変わる）。ワークスペースの品質検査の対象の run でも、読むのが `quality-gate`・`promotion-gate` だけの run を含めて常に控えを作る（home を読まない run が home の読めなさで止まる）。ワークスペースの品質検査の対象の run では、`ci.json` を読むステップがあっても控えを作らない（home の `ci.json` を読む run が控え無しで回り、run の途中で home の `ci.json` を書き換えて CI の待ちやマージ前のチェックの確認を飛ばせる）。
- **影響範囲**: `internal/flow/engine` の開始（`engine.Start` か、それを呼ぶ `flow.go`）、`internal/flow/detach.go` の `runnerPass`、run ディレクトリの中身（`declarations/home.json` が増える）。控えを作れない run は始まらない。S1 で入るのは `quality-gate`・`promotion-gate` による判定と、ワークスペースの品質検査の対象の run を除く扱いまで。`ci.json` を読むステップによる控えの対象の追加（ワークスペースの品質検査の対象のリポジトリでも控える例外を含む）は S2 で入り、S2 以降は、ワークスペースの品質検査の対象のリポジトリでも、CI を待つステップかマージ前にチェックを確かめるステップを持つ run が、home の宣言の読めなさで始まらないことがある。

### 4. 記録の `source` に flywheel だけの値 `workspace` を足す（記録の形）

- **採用案**: `schemas/quality-gate.json` の `declaration.source` を必須にし、値を `base`・`home`・`none`・`workspace` にする。
- **理由**: flywheel にはワークスペースの品質検査という 4 つ目の読み元があり、記録だけで、どの宣言で検査したかを見分けられるようにする。必須にすると、`source` を出し忘れた出力をスキーマの検査で落とせる。
- **代替案**: `source` を任意にし、ワークスペースの品質検査では出さない（`ref` の `workspace:` の前置きで見分ける）。claude-harness の値の集合とはそろうが、見分け方が 2 通りになる。
- **影響範囲**: `schemas/quality-gate.json`・`quality-gate.sh`・`workspace-quality-gate.sh`。`promotion-gate.sh` は `workspace-quality-gate.sh` の `declaration` をそのまま写しているので、ワークスペースの品質検査で回したときは `source: "workspace"` が載る。契約の出力の `quality_gate`（`docs/features/flow-port.md`）は `declaration` を写していないので変わらない。

DB スキーマの変更は無い（run の記録の置き場はファイルで、増えるのは run ディレクトリの `declarations/home.json` とステップの出力の欄だけ）。
