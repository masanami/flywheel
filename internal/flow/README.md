# internal/flow

claude-harness の「フロー（YAML）と、それを進める仕組み」を flywheel へ写したもの。

## 写した元

- リポジトリ: [masanami/claude-harness](https://github.com/masanami/claude-harness)
- コミット: `b4d6154`（main）
- 範囲: そのコミットの `runtime/`
- 別の写し: `assets/files/workflows/scripts/lib/declarations.sh` は、同じリポジトリの `plugin/scripts/lib/declarations.sh`（`runtime/` の外）の写し。写したコミットは `32e5d6f02ff59dc201ac3c67478c8c526171964f`（#433・#434。取得した main は `63b1033e240d815162148d7c8d13acdd30e5f435`）。先頭に写した元を書いた 3 行を足した以外は同一。
- 別の写し（サブエージェントの定義）: `assets/files/workflows/agents/` の `code-reviewer.md`・`design-reviewer.md`・`finding-verifier.md`・`design-deviation-verifier.md`・`attestation-verifier.md` は、同じリポジトリの `plugin/agents/<名前>.md` の写し。写した版は 5.6.0（`plugin/.claude-plugin/plugin.json` の `version`）、写したコミットは `63b1033e240d815162148d7c8d13acdd30e5f435`（`chore: 5.6.0 (#438)`。タグ `runtime/v5.6.0` と同じ）。次を直した（直した点の一覧）。
  - 共通: claude-harness のスキル（`/self-review`・`/pr-merge`・`/promote-verify`・`/cross-repo-verify`・`/quality-check`・`/code-review`）・プラグインの名前（`claude-harness:<名前>`）・プラグインのスクリプト（`extract-hunk.sh`）・プラグインの実装役（`feature-implementer`）に頼る文を、外すか、flywheel の呼ばれ方（`ticket-v2` のステップの指示文から `@名前` で呼ばれ、Agent〔Task〕の道具の `subagent_type` にその名前を渡される）に書き換えた。`claude-harness` の文字列は残していない（frontmatter のコメントを含む）。
  - 共通: frontmatter の `skills` を外し、`tools` から `Skill` を外した（`code-reviewer` だけが持っていた。スキルという単位は使わない決定）。`model`・`effort`・`tools`（`Skill` を除く）・`description` の値は写した元のまま。
  - `code-reviewer`: `skills` で先に読み込んでいた汎用の観点（バグ・正確性、品質・セキュリティ、簡潔化・再利用・効率）を、本文の Step 1 に書いた。観点F（他リポジトリの依存の仮定）が頼っていた `/cross-repo-verify` を、本文の手順（`gh api` で依存先の実コードを SHA 固定で取り、`リポジトリ@ref/ファイル:行` の形で根拠を確かめ、確かめられなければ「未確証の仮定」として指摘する）に置き換えた。観点H（呼び出し元が `criteria_tests` を渡したときの、基準を本当に確かめる試験か・試験にできるのに人が確かめるへ回していないか）と観点I（差分の E2E のテストのコード。実物を動かす確かめか・作ったものを片付けているか）を足した。`/pr-merge`（judge panel）からの呼び出しの経路と、`verdict` を必ず付ける決まりを外した（`verdict` は呼び出し元が求めたときだけ）。観点G の出典のコメントを外した。
  - `design-reviewer`: 観点5（`criteria_tests`）・観点6（差分の E2E のテストのコード）を足した。`verdict` は呼び出し元が求めたときだけにした。
  - `finding-verifier`: 呼び出し元の説明（`/self-review`・`/pr-merge`・`/promote-verify`）を、レビューのステップが `@finding-verifier` で呼ぶ説明に替えた。`extract-hunk.sh` が切り出した hunk という記述を、hunk が同梱されることがあるという記述に替えた。
  - `design-deviation-verifier`: 呼び出し元を `feature-implementer` から実装のステップ（`@design-deviation-verifier` で呼ぶ）に替えた。
  - `attestation-verifier`: `/cross-repo-verify` の段階の名前（SHA 解決のフェーズ）に頼る説明を、根拠の SHA が確証した側で固定済みであるという説明に替えた。
  - 写した後は、flywheel の側の写しが正本で、claude-harness の側の直しは、要るものを選んで手で取り込む（自動では追わない）。
- 別の写し（S6。品質ゲートと CI 待ちをプラグインに頼らない形にするためのもの）: `assets/files/workflows/scripts/lib/` の下の次の 6 つは、同じリポジトリの `plugin/scripts/` の下の写し。写した元のコミットは `63b1033e240d815162148d7c8d13acdd30e5f435`（claude-harness 5.6.0。`chore: 5.6.0 (#438)`）。claude-harness のリポジトリは変えていない。各ファイルの先頭に、写した元のパス・コミット・ファイルの blob・写した後に変えた点を書いてある。

  | 資材の写し（`scripts/lib/`） | 写した元（`plugin/scripts/`） | 元のファイルの blob |
  |---|---|---|
  | `quality-check-runner.sh` | `quality-check-runner.sh` | `bd6b177c8ce3f306d7175e26afdf96b8fe7709a1` |
  | `command-allowlist.sh` | `config/command-allowlist.txt`（実行系の許可の一覧） | `c403488af0cfdf3d6c7fffe8117aef0472f4ff57` |
  | `ci-wait.sh` | `ci-wait.sh` | `bf076535472c9943b2d1fd18c98a334b77a0e0bf` |
  | `ci-trigger.sh` | `ci-trigger.sh` | `2ea1925f0d840c106fa582ce910b059263293011` |
  | `command-spec.sh` | `lib/command-spec.sh`（`quality-check-runner.sh` が読む。許可の一覧の照合） | `888677cfed283b05416b04b72755ddb30400c0d4` |
  | `harness-common.sh` | `lib/common.sh`（`quality-check-runner.sh`・`ci-wait.sh` が読む） | `ad95c478a5081e20cd839b7e79b88565eeafabf9` |

  取り込み直すときは、プラグインのリポジトリの該当ファイルを写し直し、上の「写した後に振る舞いを変えた点」の節の直しを当てて、この表のコミットと blob を更新する（`internal/flow` の試験 `TestBundledAllowlistIsTheSameAsThePluginsList` が、許可の一覧の写しと手元のプラグインの一覧の食い違いを知らせる）。

## assets/

`runtime/workflows/` の `ticket.yaml`・`reflect.yaml` と、その 2 つが使う `prompts/`・`schemas/`・`scripts/` のファイルを `assets/files/workflows/` へ写して `go:embed` したもの。`conflict-predict-issue.yaml`・`list-tests.yaml` とその 2 つだけが使うファイルは写していない。プラグインのスクリプトは埋め込まない。エージェント定義は、上の「別の写し（サブエージェントの定義）」の 5 つだけを `assets/files/workflows/agents/` に埋め込む（宣言を読む `lib/declarations.sh` だけは、`quality-gate.sh` が自分の置き場からの相対で読むために写した。上の「別の写し」）。文書の `prompts/README.md` も写していない。写した後に変えた点は、下の「写した後に振る舞いを変えた点」にある。なお `spec-draft.yaml`・`prompts/spec-draft-write.md`・`prompts/spec-draft-critique-first.md`・`prompts/spec-draft-critique-second.md`・`prompts/spec-draft-triage.md`・`prompts/spec-draft-fix.md`・`schemas/spec-draft-write-changes.json`・`schemas/spec-draft-review-first.json`・`schemas/spec-draft-codex-review.json`・`schemas/spec-draft-triage-v3.json`・`schemas/spec-draft-fix-result.json`、Codex 版の `spec-draft-codex.yaml`・`prompts/spec-draft-codex-{write,critique-first,critique-second,triage,fix}.md`・`schemas/spec-draft-codex-write-changes.json`・`schemas/spec-draft-codex-fix-result.json` は写した元の無い flywheel 独自の資材（`docs/features/flow-port.md` の「下書きづくりのフロー `spec-draft` と、そのための直し」）。また `ticket-light.yaml`・`prompts/ticket-light-*.md`・`scripts/ticket-light-branch.sh`・`schemas/ticket-light-branch.json` は写した元の無い flywheel 独自の資材で、`ticket.yaml` との差分は `docs/features/flow-port.md` の「簡略なフローの定義」の表のとおり。

- `assets/SHA256SUMS`: 写した元のファイルごとの SHA-256（`assets/files/` からのパス）。試験が埋め込んだ資材と過不足なく突き合わせる。資材のファイルを足す・消す・直すときは、この一覧も更新する。
- 展開先は `<ワークスペース>/.flywheel/flow/runtime/<版>/`（版は flywheel のバイナリのコミット。版を得られない・未コミットの変更つきのビルドでは、中身のハッシュの 12 文字を版に足す）。置き場は `--workspace` の値だけから決め、環境変数は読まない。中身のハッシュ（`.bundle-sha256`）で確かめ、違えば上書きしない。

## 入口（flow.go・contract.go・detach.go・plugin.go）

`flywheel flow start|status|resume|cancel` の本体と、切り離して進める `__run-detached`、接続契約（版 1）の JSON の組み立て。写した元は `runtime/internal/cli` の `cli.go`・`contract.go`・`detach.go`・`version.go`。

- 置き場は `--workspace` から直接決める: 実行のフォルダは `<ws>/.flywheel/flow/runs/<実行の識別>/`、資材は `<ws>/.flywheel/flow/runtime/<版>/`。`HARNESS_STATE_DIR`・`HARNESS_DATA_DIR`・`XDG_STATE_HOME`・`XDG_DATA_HOME` は読まない。
- 定義の上書き（`.claude-harness/overrides/`）は読まない。定義は、ワークスペースの `.flywheel/flows/<名前>.yaml` があればそれ、無ければ埋め込んだものを読む（下の「ワークスペースの定義」）。
- `claude-harness-run --plugin-root` でプラグインの場所を解決し、`plugin.json` の版が `4.9.0` 以上 `6.0.0` 未満でなければ、実行のフォルダを作らずに始めない。
- 写さなかったもの: 上書きの読み込み・`graph`・`predict-conflicts`・`setup`・端末の判定・人向けの引数の解釈と使い方・`approve`・`runs`。契約の `flow`・`steps` は任意の欄で、契約の版は 1 のまま（下の「ステップの一覧の出力」）。
- 写した元から変えた振る舞い: 契約の呼び出しはいつも `review` を受け付ける（`--accept-kind` を持たない）。切り離した runner の引き継ぎに失敗した `start`・`resume` は 0 でない終了コード。プラグインの場所・版を確かめられない `start` は、標準出力に何も出さず 0 でない終了コード。契約の `requested_action.text` のコマンドの案内は `flywheel flow resume …`。この版の flywheel と run を始めた版の定義の食い違い（写した元の終了コード 5 の仕組み）は持たない（記録した定義を開き直せなければ誤り）。

## 写した後に振る舞いを変えた点

写した元（`b4d6154`）から flywheel の側で振る舞いを変えた点を、次の見出しで列挙する。ここに無い直しは、lint と整形に合わせたものだけで、振る舞いは写した元のまま。写した後は、flywheel の側の写しが正本で、claude-harness の側の直しは、要るものを選んで手で取り込む（自動では追わない）。

### claude へ渡す出力の型の最上位の合成（#1633）

claude の API は `--json-schema` の最上位の `allOf`・`anyOf`・`oneOf` を 400 で断るので、claude の `llm` ステップへ渡すときはこの 3 つを落とす（`standard-review-verification.json` の `peer-review` が該当した）。出力は元のスキーマで確かめ直すので、受け入れの条件は変わらない。Codex へ渡す側は落とさない（接続の側が写す）。

### ワークスペースの品質ゲート（#1452）

ワークスペースの `.flywheel/quality-gates.yaml` で対象リポジトリ（origin の owner/name）の検査コマンドリストを指定できる。対応する定義がある場合は、システムの quality / promotion-gate ステップがそのリストを使用する。開始時の宣言ハッシュ・解決済みのリストを run_started に残し、再開でも使う。検査結果・コード・所要時間はステップの出力に残す。対象の設定がない場合は従来のリポジトリ内宣言とプラグインの品質検査を維持する。使い方はルート README の「利用先リポジトリの品質検査」を参照。

### 品質検査の宣言を宛先 → home の順に読む（`docs/features/home-declarations.md` の S1 のうちスクリプトの層）

- `scripts/quality-gate.sh` は、ワークスペースの品質検査が無いとき、宣言を PR の宛先（`origin/<base>`）のコミット → 利用者の home（`HARNESS_HOME_DECLARATIONS_DIR`、無ければ `$HOME/.claude-harness/repos` の `<owner>/<repo>/quality-gate.json`）の順に読む。読み方はシステムの `scripts/lib/declarations.sh`（写し。`HARNESS_SCRIPTS_DIR` のプラグイン側の lib は使わない）。宛先に在れば home は読まない。`decl_read` が非 0（読めない・home の宣言が run の始めの控えと違う）なら非 0 で終わる。どちらにも無ければ `undeclared`（`message` に home の置き場と「home に置いて新しい run を始める」旨）。ゲートの `{cmd,dir}`・最上位の `dir`（claude-harness#436）を受けることは、下の「品質検査の宣言のゲートごとの `dir`・最上位の `dir`」の節。
- 記録の `declaration` に `source`（`base`・`home`・`none`・`workspace`）を足した（`schemas/quality-gate.json` で必須）。`workspace-quality-gate.sh` は `source: "workspace"` を足しただけ。
- run の始めの控え（engine）: `engine.Start` が、最初のステップの子が動く前に、システムの `scripts/lib/declarations.sh snapshot` を、`StartParams.Cwd` で `HARNESS_RUN_DIR`（run ディレクトリの絶対パス）つきで呼び、`declarations/home.json` を作る（`internal/flow/engine/home_declarations.go`。読み方は Go で書き直さない）。対象は、定義に `run` が `quality-gate`・`promotion-gate` の command のステップがあり、`StartParams.QualityGates` が無い run だけ。snapshot が非 0 なら run ディレクトリを消して `*engine.HomeDeclarationsError`（理由は lib の標準エラー）を返し、`flow.Start` は `notStarted` で契約の failed に理由を載せる。照合はステップ側（`quality-gate.sh` と lib）が行う。切り離した runner へ `HARNESS_HOME_DECLARATIONS_DIR` を渡す（`detach.go` の `runnerPass`）。
- ci.json・promotion-gate.json の読み方と、`ci.json` を読むステップによる控えの対象の追加は、この時点では変えていない（後の段）。

### 品質ゲートと CI 待ちをプラグインに頼らない形にした（S6。`docs/features/flow-customization.md` の「S6: 品質ゲートのステップの中身を flywheel へ移す」「S6: CI 待ちのステップの中身を flywheel へ移す」）

- `ticket-v2` の `quality` は `run: repo-quality-gate`（`scripts/repo-quality-gate.sh`）、`ci` は `run: pr-ci-wait`（`scripts/pr-ci-wait.sh`）。ステップの id・遷移・出力の型（`schemas/quality-gate.json`・`schemas/ci-wait.json`）・契約の `quality_gate` への写しは変えない。過去の標準（`ticket`・`ticket-light` とその派生）と `reflect` が使う `quality-gate.sh`・`ci-wait-pr.sh`・`promotion-gate.sh` は、そのまま残す（新しい名前のスクリプトを足した）。
- `repo-quality-gate.sh` は `quality-gate.sh` から、プラグインを読む所だけを変えた: 実行器と許可の一覧は `HARNESS_SCRIPTS_DIR` ではなく自分の隣の `lib/quality-check-runner.sh`・`lib/command-allowlist.sh`（上の「別の写し」）から読み、プラグインの版（`HARNESS_PLUGIN_VERSION`・`plugin.json`）を読まない。ゲートごとの `dir`・最上位の `dir` は、版を問わず受ける（写しの実行器が `dir` に対応した版のため）。宣言を読む順（宛先 → home）・ワークスペースの品質検査のリスト・回し直し（`rerun`）・出力の形は `quality-gate.sh` と同じ。`undeclared` の `message` の直し方の文言だけ、プラグインの案内を除いた。
- `pr-ci-wait.sh` は `ci-wait-pr.sh` から、プラグインを読む所だけを変えた: `ci-wait.sh`・`ci-trigger.sh` は自分の隣の `lib/` の写しを呼ぶ。入力（`--pr`・`--base`・`--timeout`・`--interval`）・出力・結果（`green`・`red`・`red_no_log`・`timeout`・`none`・`skipped`）・PR が見つからないときの非 0 での終了・`after-merge` のときの `skipped` は `ci-wait-pr.sh` と同じ。PR にチェックが 1 つも現れないとき `none` を返すのは、`ci-wait.sh` が 120 秒分（`--interval` ごとの取得を数えて）チェックが現れないことを確かめた後。
- 写しを #1254 のハッシュ（`content_sha256`）に入れるため、新しいスクリプトと写しは、呼ぶ・読み込む相手を `$(dirname "$0")/<相対パス>.sh` の書き方で書く。写しのこの書き方への直しと、許可の一覧を `.sh`（値 `CMDSPEC_ALLOWLIST` を持つ here-document）にした以外は、元と同じ:
  - `quality-check-runner.sh`: 隣の `lib/common.sh`・`lib/command-spec.sh` を `BASH_SOURCE` の位置から読んでいたのを、同じディレクトリの `harness-common.sh`・`command-spec.sh` を `$(dirname "$0")` の書き方で読む。
  - `command-spec.sh`: 許可の一覧を `../config/command-allowlist.txt` から 1 行ずつ読んでいたのを、隣の `command-allowlist.sh` を読み込んで値 `CMDSPEC_ALLOWLIST` を 1 行ずつ読む。一覧を読めない・空なら何も実行させない（fail-closed）。一覧の場所は環境変数・引数で変えられない（元と同じ）。
  - `command-allowlist.sh`: 元の `command-allowlist.txt` の中身を 1 バイトも変えずに値として入れた（先頭にコメントを足した）。
  - `ci-wait.sh`: `lib/common.sh` を読み込んでいたのを、同じディレクトリの `harness-common.sh` を読み込む。
  - `ci-trigger.sh`: `lib/declarations.sh` を `BASH_SOURCE` の位置から読んでいたのを、同じディレクトリの `declarations.sh`（上の「別の写し」の、flywheel の資材のもの）を読み込む。
  - `harness-common.sh`: 元の `lib/common.sh` を名前だけ変えて写した（ワークスペースの利用者のスクリプトが `lib/common.sh` を置いても、システムの写しの名前と重ならないようにするため）。
- `run` が `repo-quality-gate` のステップは、`quality-gate`・`promotion-gate` と同じく、run の始めに home の宣言の控え（`declarations/home.json`）を作り（`engine.RunsQualityGateScript`。ワークスペースの品質検査が対象の run は作らない）、ワークスペースの品質検査のリストを環境変数 `HARNESS_WORKSPACE_QUALITY_GATE` で渡し、`loadQualityGates` がリストを固定する対象になる。
- 試験は、`gh`・`git` を偽の実行ファイルにして実物の GitHub を呼ばない（`pr_ci_wait_script_test.go`・`repo_quality_gate_script_test.go`）。`quality-gate.sh`・`ci-wait-pr.sh` との比べ方は、手元に 5.6.0 以上のプラグインがあればそれで、無ければ写しを 1 つのディレクトリに並べた置き場で行う。

### 品質検査の宣言のゲートごとの `dir`・最上位の `dir`（claude-harness 5.6.0 の #436・#437 を写した）

- `scripts/quality-gate.sh` は、ゲート（`lint`・`typecheck`・`test`）の値として文字列と `{"cmd": <文字列>, "dir": <文字列>}` の両方を、最上位に `"dir"` を受ける（キーの集合は claude-harness と同じで、知らないキーは `undeclared`）。ゲートの `dir` が最上位の `dir` に優先し、どちらも無ければルート。文字列だけの宣言は今までどおり（形は残し、オブジェクトの形を足した）。
- `dir` は fail-closed に検査する（`quality-check-runner.sh` の `resolve_gate_dir` と同じ規則）: 相対パスだけで、絶対パス・`~` で始まるもの・`..` の成分・実在しないもの・ディレクトリでないもの・リンクを解決した先がリポジトリのルートの外のもの、は理由を `message` に書いた `undeclared`。最上位とゲートごとの全部を、どのゲートも走らせる前に検査し、1 つでも外れたら 1 つも走らせない。リンクの解決は `cd -P` と `pwd -P`（macOS と Linux のどちらにもある）。
- 実行は、`dir` のある宣言のとき、実行するゲートすべてに `--<ゲート>-dir <相対パス>`（`dir` の無いゲートは `.`）を runner へ渡す。runner も実行の前に同じ検査をし、違反は exit 4（`undeclared`）。シェルを通さない・許された実行系だけを通す制限（#223）と、実行の前後の作業ツリーの比較（`tree_state`）は変えていない。記録の `gates.gates.<名前>.dir` は runner が出す（実行したディレクトリ。`dir` のある宣言で、どちらにも無いゲートは `.`、走らせないゲートは `null`）。`schemas/quality-gate.json` の `gates` はその形を受ける。
- プラグインの版: `dir` を含む宣言（ゲートか最上位のどちらか 1 つにでもあるもの）のときだけ、claude-harness プラグイン 5.6.0 以上を求める。足りなければ「`dir` には 5.6.0 以上が要る」旨と今の版を `message` に書いた `undeclared`（ゲートは走らない）。版は、runtime が渡す `HARNESS_PLUGIN_VERSION`、無ければ `HARNESS_SCRIPTS_DIR` の隣の `.claude-plugin/plugin.json`（`plugin.go` の `ResolvePlugin` と同じ置き場）から読み、読めなければ `undeclared`。`PluginMin`（4.9.0）は上げない: 上げると、`dir` を使わない利用者も、5.6.0 より前のプラグインでは全フローが起動しなくなるため。`dir` の無い宣言には `--<ゲート>-dir` も渡さない（5.6.0 より前の runner が知らない引数のため）。
- 写した元との違い: 元は `dir` の検査を runner だけが行い、版を問わず常に `--<ゲート>-dir .` を渡す。こちらはスクリプトでも検査して（runner が古くて検査しない版でも、`dir` を含む宣言は上の版の規則で止まる）、`dir` が無いときは渡さない。
- ci.json・promotion-gate.json・`workspace-quality-gate.sh` の `dir` は、この時点では変えていない。

### 置き場

- 実行の記録は `<ワークスペース>/.flywheel/flow/runs/<実行の識別>/`、展開した資材は `<ワークスペース>/.flywheel/flow/runtime/<版>/`（版は flywheel のバイナリのコミット。版を得られない・未コミットの変更つきのビルドでは、中身のハッシュの 12 文字を版に足す）。どちらも `--workspace` の値から直接決める。
- 写した元が読んでいた `HARNESS_STATE_DIR`・`HARNESS_DATA_DIR`・`XDG_STATE_HOME`・`XDG_DATA_HOME` は読まない。
- `.flywheel/flow/` は Git で追跡しない。`flywheel init` が `.flywheel/.gitignore` に `flow/` を入れ、`flywheel flow start` は、`.flywheel/.gitignore` が在って `flow/` の行が無ければ足す（無いファイルは作らない）。
- 記録の正本はこのフォルダの追記ファイルで、ストア（版 39 の `contract_run_step` と `contract_run.flow`）は、状態を読むたびに写した写し。

### 引数の受け方

- 呼び出しは `flywheel flow start|status|resume|cancel`（内部向け）。切り離して進める入口は `flywheel flow __run-detached <実行の識別>` で、コマンドの一覧に出さない。人向けの引数の解釈と使い方は写していない。
- すべてのコマンドが `--workspace <ワークスペース>` を受ける（写した元は作業ディレクトリと環境変数から決めていた）。
- `start`・`resume` は `--permission-mode <default|acceptEdits|auto>` と `--delegated-run <run の ID>` が必須。どちらかが無い・権限モードが 3 つの値の外なら、使い方の誤り。`status`・`cancel` は受けない。
- `llm` のステップの `claude` には `--disallowedTools` で `gh pr merge` と既定ブランチへの `git push` の拒否を渡す（#1282）。守る既定ブランチは `main` と、`resolve` の出力の `default_branch`（取れる run では）か、無ければ `origin/HEAD` の指すブランチ。どちらも分からなければ `main` と `master`（plugin 形態の委譲〔`internal/invoker`〕と同じ規則。両側の一致は `internal/cli/deny_rules_test.go` が確かめる）。名前は `main`・`+main`・`refs/heads/main`・`<src>:main` の形と、それぞれを引用符（`'…'`・`"…"`）で囲んだ形を当て、`--all`・`--branches`・`--mirror` も拒否する。`gh pr merge` の拒否を外すのは、ステップの宣言 `allow_pr_merge: true` を書いたステップだけ（システムの定義には無い。下の「統合ブランチへ入れるステップ」）。ワークスペースの定義に書くと、値が true でも false でも定義の検査の誤り（ファイルと行を出す。#1828。実行の写しの読み込みには掛けない）。移行の間だけ、宣言を書いた定義の写しで始めた run はその宣言のまま動き、宣言の無い定義で始めた run と出どころの記録が無い古い run は、出どころがシステムか記録無しで、フローが `ticket`・`ticket-light`、ステップが `merge` なら許す。コマンドの形で当てる柵で、`gh api`・`git -C`・`git -c`・`command git`・`env git`・引数の無い `git push`・名前の一部だけを引用符で囲む形（`"ma"in`）などは抜けられる。
- Codex のステップ（`engine: codex` の `llm`）には、同じ拒否を「道具を使う前のフック」で掛ける（#1512）。Codex には起動ごとにコマンドを拒む規則を渡す口が無いので（`-c` の rules 系の鍵は未知として拒否され、規則は `$CODEX_HOME/rules/` か信頼済みのプロジェクトの `.codex/rules/` から読むだけ）、`-c hooks.PreToolUse=[…]` でフックを載せる。載せただけのフックは信頼されず実行されないので、起動のたびに、先に同じフックだけを載せた確認用の app-server（stderr はステップの stderr のログへ流す）で `hooks/list` を読んで key と hash を取り、本番の app-server に `-c hooks.state={…trusted_hash=…}` を付けて起動し（この指定は起動の引数の層にだけ載り、ユーザーの `config.toml` で信頼済みにしたフックとユーザーのフックはそのまま残る。点で区切った 1 つの鍵の形 `hooks.state."<key>".trusted_hash=…` は Codex が「認識できない設定」として無視するので使わない。codex-cli 0.172.0 で確かめた）、記録する起動の引数にもこれらの `-c` を含め、`thread/start` の前にもう一度 `hooks/list` で「1 件だけ載っている・有効・`trusted`・hash が同じ」を確かめる。確かめられなければステップは `step_error` で失敗する（柵なしでは起動しない。flywheel 自身の実行ファイルが分からないときも同じ）。`-c features.hooks=true` も付けるので、ユーザーの設定で hooks が切られていても有効になる（`~/.codex` は読まず変えない）。フックの command は `flywheel flow __codex-fence [--allow-merge] [--default-branch <名前>]`（内部向け。ストアも宣言も開かず、委譲の子の環境からも動く）で、コマンドを実行しない道具（`apply_patch`・`view_image` など、除外の一覧に挙げたもの）を除く道具（codex-cli 0.172.0 はシェルの道具を `Bash` の名前で渡す。`tool_name` が無い・未知の名前も調べる）のコマンドの文字列を、Claude の子と同じ規則（`denyPRMerge`・`PushDenyRules`）に当てる。当てる前にコマンドをシェルの構文解析器（`mvdan.cc/sh/v3/syntax`。#1541）で木として読み（bash 5.2 の読み方に加えて、`$(…)` の終わりを括弧の数で決める macOS の bash 3.2 の読み方・zsh・POSIX〔dash〕の読み方でも読み、どれかで当たれば止める。bash の構文として読めないコマンドと、zsh・POSIX で引用符・ヒアドキュメントが閉じないコマンドと、zsh が glob の修飾子として実行しうる括弧つきの glob は止める。中括弧の展開〔`{main,}`〕は展開した形のそれぞれを規則に当て、xargs が引数を足す `git push`・`gh pr` は止める）、引用符を外し、`git -C`・`git -c`・`gh -R`（`gh pr -R … merge` も）などの全体のオプション、`command`・`env`・`sudo`・`nice`・`exec`・`timeout`・`xargs` などの前置き（値を取るオプションは前置きごとに持つ）、語に密着したリダイレクト（`main>/dev/null`）を畳み、`bash -c '…'`（`--login`・`-o <値>` などを読み飛ばす）・`eval` の中身と、シェル（`sh`・`bash`・`zsh` など）と `. /dev/stdin`・`source /dev/stdin` が受けるヒアドキュメントの本文（パイプでシェルへ渡す `cat <<EOF | bash`〔パイプの先は `cat <<EOF | tee x | bash` のように最後までたどり、`( … ) | bash`・`{ …; } | bash` のグループの後ろの `|` もグループの中からつながる〕、シェルがプロセス置換の出力を読む `sh <(cat <<EOF …)`〔効くのはそのプロセス置換の中だけ〕、`bash <<< '…'` の文字列を含む）は入れ子のスクリプトとして調べる。置換・サブシェル・関数の本体・算術式・条件式の中のコマンドも調べる。置換の出力がコマンドやスクリプトになる形（コマンドの名前の置換 `$(…) push …`・`bash -c "$(cat <<'EOF' … EOF)"`・`eval "$(…)"`・`bash <<< "$(…)"`・`echo "$(…)" | bash`）と、パイプでシェルへ渡す前の段（`echo '…' | bash` の引数も含む）は、出力の見込み（中のコマンドの引数〔`printf` は書式を埋めた形〕と、受けるヒアドキュメント・`<<<` の本文）をスクリプトとして調べる。規則にも、置換を出力の見込みに置き換えた形（`git push origin $(echo main)`）でも当てる。置換の外でほかのコマンドが受ける本文は `-c`・`eval` の中でもデータのまま。`.`・`source` は、引数が標準入力（`/dev/stdin` など）かプロセス置換のときだけ本文を受けるシェルとして扱う。ほかのコマンドが受ける本文でも、終わりの語を引用符で囲まない（`<<EOF`）ときは本文の中のコマンド置換（`$(…)`・バッククォート）を調べる。算術式（`$((1<<2))`・`(( … ))`）の `<<` はヒアドキュメントとして扱わない。ほかのコマンドが受けるヒアドキュメントの本文（`git commit -F - <<'EOF'`・`gh pr create --body-file -`・`cat > notes.md <<'EOF'` の本文）と、語の頭の `#` から行末（注釈）は飛ばす。`apply_patch` の道具と、`tool_name` が無いときのパッチの全体（`*** Begin Patch` で始まり `*** End Patch` で終わる入力）は調べない（`Bash` などの `tool_name` があればパッチの形でも調べる）（シェルから `apply_patch <<'PATCH'` で呼ぶ形は、本文を飛ばすので止まらない。codex-cli 0.172.0 ではこの形にもフックが `Bash` の名前で掛かることを確かめた）。`--allow-merge` は `allow_pr_merge: true` のステップだけに付く（`gh pr merge` の判定だけを外す。既定ブランチへの push は拒否のまま）。Codex はフックが終了コード 2 以外で失敗したときと時間切れのときは止めない（fail-open）ので、command は `<呼び出し>; [ $? -eq 0 ] || exit 2` の形にして、起動できない・内部の誤りも止める側に倒す。それでも `gh api`・追跡先が既定ブランチの引数の無い `git push`・別のスクリプトの中での実行（ファイルに書いてから実行する形 `cat > p.sh <<'EOF' … EOF; bash p.sh` を含む）・変数を介した組み立てなどは抜けられる（壁ではない）。補助として、Codex のステップの指示文の末尾にも同じ禁止を足す（`allow_pr_merge: true` のステップは `gh pr merge` の行を省く。強制力は無い）。
- `start`・`resume` は `--model`・`--effort` を受けない（使い方の誤り。実行のフォルダを作らない）。モデルと effort は埋め込んだフローの定義だけで決まる。
- 契約の呼び出しはいつも `review` を受け付ける（`--accept-kind` を持たない）。
- 切り離した進める側の引き継ぎに失敗した `start`・`resume` は 0 でない終了コード。引き継ぎは 30 秒待つ。

### 上書き

- 写した元の定義の上書き（`.claude-harness/overrides/`）は読まない。システムとの差分だけを書く上書きは受けず、変えたいときは定義を丸ごとワークスペースに置く（下の「ワークスペースの定義」）。
- 写した元の `graph`・`predict-conflicts`・`setup`・`approve`・`runs` も写していない。

### プラグインの場所と版

- 作業ツリーの作成と片付け・CI 待ち・CI の起動・品質の検査のスクリプトと、エージェントの定義は、入っている claude-harness のプラグインのものを使う。場所は `claude-harness-run --plugin-root` で解決し、スクリプトはその下の `scripts`、エージェントは `agents`。
- `<場所>/.claude-plugin/plugin.json` の版が `4.9.0` 以上 `6.0.0` 未満でなければ、実行のフォルダを作らずに始めない（版と範囲を書いた誤り）。範囲は `plugin.go` の定数。
- 場所・版を確かめられない `start` は、標準出力に何も出さず、0 でない終了コード。
- 前提: claude-harness のプラグインと `claude-harness-run` が入っていること。
- `HARNESS_*` の環境変数名は変えない。

### モデルの変数

- フローの YAML の最上位に `models`（変数の名前 → 既定の値。値は空でない文字列）を置け、`llm` のステップの任意のキー `model` に `$models.<名前>` だけを書ける。モデルの名前を直に書く・定義していない変数を指す・`llm` 以外に書く・`models` の値が空か文字列でない、は定義の検査の誤り。
- 変数の値は定義の値だけで決まり、`flow start` の引数では差し替えない。
- 解決した値（定義の値）は、実行の始まりの記録に持ち、`resume` の後も同じ値を使う。変数を指したステップは、その値を `--model <値>` に付けて claude を起動する。指さないステップは、いまと同じ（指定しない）。
- 使ったモデルは、claude の結果の `modelUsage` の名前を、ステップが終わったときに記録する。
- 写した 2 つのフロー（`ticket`・`reflect`）の定義は、`models` に `main: opus`、`efforts` に `main: xhigh` を持つ。`ticket` の実装と直し（`implement`・`self-review-fix`・`fix`）は `model` を指さず、`ticket` に追加した `efforts.implementer: high` を指して起動時の effort を明示する（#1279）。ほかの `llm` ステップと `reflect` のすべての `llm` ステップが `$models.main`・`$efforts.main` を指す。Codex のレビューは下の「標準のフロー ticket の値と Codex のレビュー・efforts・`--model`（S2）」。`ticket-fix.md`・`ticket-respond.md` は Codex を起動しない。

### effort の変数

- フローの YAML の最上位に `efforts`（変数の名前 → effort。値は `low`・`medium`・`high`・`xhigh`・`max` の 5 つの文字列だけ）を置け、`llm` のステップの任意のキー `effort` に `$efforts.<名前>` だけを書ける。値を直に書く・定義していない変数を指す・`llm` 以外に書く・`efforts` の値が 5 つの外か文字列でない、は定義の検査の誤り。`llm` のステップの任意のキー `pin_effort`（真偽値。#1279）を `effort` を指さないステップ・Codex のステップ・`llm` 以外のステップに書く、値が真偽値でない、も定義の検査の誤り。 `llm` のステップの任意のキー `allow_pr_merge`（真偽値。#1282）を `llm` 以外のステップに書く、値が真偽値でない、も定義の検査の誤り。
- 解決した値は、実行の始まりの記録に持ち、`resume` の後も同じ値を使う。変数を指したステップは、その値を `--effort <値>` に付けて claude を起動する。指さない `llm` のステップには付けない。
- 契約の出力（版は 1 のまま）の `steps` の要素に `effort` を持つ。変数を指したステップは解決した値、指さないステップは `null`。

### 下書きづくりのフロー spec-draft に合わせた直し（要求から計画まで S2b-1）

- **`facts` に配列の欄を載せる**: 写した元の `facts` は、出力の型が文字列の欄だけ。配列の欄も宣言できるようにし、値は `encoding/json` の既定の直列化（空白なし・要素とキーは出力の順）の文字列にして載せる。配列を宣言した欄が `null`・欠けている・配列でないときは値なしにする（前の値も残さない）。オブジェクト・数値・真偽の欄は、定義の読み込みで誤り。契約の JSON の形（名前 → 文字列）と版は変えない。
- **`llm` のステップのキー `tools`**: 道具の名前の並び（1 件以上）。書いたステップだけ、claude の起動の引数に `--tools <名前をカンマでつないだもの>` を足す。
- **`flow start --budget-usd <額>`**: 正の数。フロー `spec-draft` のときだけ受け付け（ほかのフローでは使い方の誤り）、渡した額をその実行の `limits.budget_usd` にする。
- **Codex のステップの読み取り専用**: `engine/codex.go` は、読み取り専用の起動（`codex.ReadOnlyThreadParams`）を、系統が `spec-draft-codex` のフローに加えて `spec-draft` の `engine: codex` のステップ（2 人目の批評 `critique-codex`）にも使う。下書きの版の照合と書き出し（`SpecDraftVersion`・`draftSnapshot`）は `spec-draft-codex` だけで、`spec-draft` の Codex のステップは下書きを読むだけで書き換えない。`spec-draft-codex` は、1 人目（`consistency`）と代わりの批評（`implementability-fallback`）が Codex、2 人目（`implementability`）が `engine: claude` の `fable`・medium（道具は Read・Grep・Glob だけ）。Claude のステップは下書きの版を読み書きしないので、挟んでも照合は通り、Claude のステップの間に下書きや元の文書が変わると次の Codex のステップが `step_error` で止まる。2 人目の指摘は `spec-draft` と同じく遷移の `with` で振り分けへ渡す。`spec-draft` は、2 人目が使えないとき（`step_error`・`step_timeout`・`invalid_output`・`failure`）に代わりの批評（`critique-fallback`）へ進み、2 人目の指摘は遷移の `with`（`$edge`）で振り分けへ渡す。

### ステップの一覧の出力

- 契約（版 1）の出力に、任意の欄 `flow`（文字列）と `steps`（配列）を足した。版は 1 のまま。
- `steps` の要素は、`seq`（ステップが始まった記録の通し番号。1 以上）・`step`・`kind`・`attempt`・`state`（`running`・`finished`・`cancelled`・`interrupted`）・`outcome`・始まりと終わりの時刻・`cost_usd`・`cost_unknown`・`model`（変数を指したステップの解決値）・`models_used` など。対象は、実行のただ 1 つの単位（`main`）の、全部の回りのステップ。
- `cost_usd` は、ステップが終わった記録の「実行の累計へ加えた額」（終わっていない・claude を呼ばないステップは `null`）。合計は、契約の `cost_usd` と一致する。`cost_unknown` は、実費を確定できず保守的に計上したとき（報告が無い・不整合・非 0 終了、付与した上限額以上で計上）。
- 読む側（core）は、`steps` が無い・配列でない・要素のどれか 1 つでも形が合わないときは、`steps` の全体を「無い」として扱い、出力の全体は不正にしない。

### 標準のフロー ticket の値と Codex のレビュー・efforts・`--model`（S2）

- `ticket` の定義の実装のステップ（`implement`）の `with` に `codex_review: "on"` を書く。実装の指示文（`prompts/ticket-implement.md`）は、`on` のとき、実装が済んだら `claude-harness-run codex-review-runner` を `/self-review` と並べて裏で起動し、終わるまで出力を返さない。直さなかった Codex の指摘は `claim` の先頭に `[Codex] ` を付けて `residual_findings` へ載せ、完了しなかったときは `unverified` に書く（これだけでは `failure` にしない。Codex が使えなくても止めない）。出力の型（`schemas/implement-result.json`）に `codex_review`（`off`・`complete`・`partial`・`failed`・`skipped`）を足した。フローを進める仕組みに並列のステップは足していない。Codex の費用は、ステップの費用・予算に数えない。
- モデルと effort の値は、フローの定義に書いて固定する（`ticket`・`reflect`・`ticket-light`）。標準のフローで `feature-implementer` を用いるステップは、`model` を書かず、`effort: $efforts.implementer`（high）を明示する（#1279）。スキルの実行で effort が下がったまま残る問題は flywheel の側で直す（2026-12-03 オーナーの決定・#1279）。仕組み: `llm` のステップに任意の属性 `pin_effort: true` を書いたステップにだけ、claude の子の環境の `CLAUDE_CODE_EFFORT_LEVEL` に定義の effort の値を入れる（オプトイン）。印を付けるのは `ticket`・`ticket-light` の `implement`・`self-review-fix`・`fix` だけ。Claude Code はこの環境変数を `--effort`・スキルとエージェントの定義の effort より先に読むので、`/quality-check`（low）の後のターンも、ステップの中で起動するサブエージェントやスキル（`design-deviation-verifier` など）も定義の値で走る。印の無いステップ（セルフレビュー・`merge`・`respond`・`critique`・`analyze`・`commit` など）には入れず、その中で起動するレビュアーはエージェントの定義の effort で走る。`pin_effort` は `effort` を指す Claude のステップにだけ書ける（定義の検査）。親の環境の `CLAUDE_CODE_EFFORT_LEVEL`・`CLAUDE_CODE_SUBAGENT_EFFORT` はどのステップ（Codex のステップを含む）の子の環境からも外す。優先の順の実物での確かめは [#1279 のコメント](https://github.com/masanami/flywheel/issues/1279#issuecomment-7363229995)。
- `efforts` の変数（上の「effort の変数」）を足した。
- `flow start` の `--model` と、宣言の `models` を外した（上の「引数の受け方」）。フローの定義の中の変数 `models`・`efforts` は残す。

### 子の目印

- core は `flow start`・`resume` に `--delegated-run <run の ID>` を付ける。進める側へは、権限モードを `HARNESS_CLAUDE_PERMISSION_MODE`、run の ID を内部の環境変数（`FLYWHEEL_FLOW_DELEGATED_RUN`）で引き継ぐ。
- 進める側は、claude を起動するときだけ、子の環境に `FLYWHEEL_DELEGATED_RUN=<run の ID>` を足す。進める側のプロセス自身の環境と、つなぎのスクリプト・プラグインのスクリプトの環境には、目印を置かない（置くと、進める側が自分の起動で拒否される）。
- `flywheel flow` も、ほかのコマンドと同じに、目印のある環境からは実行できない。claude の子から `flywheel flow resume` を呼んで、自分のレビュー待ちに答えることはできない。

### レビューのステップ（フローのカスタマイズ S1）

- `ticket`・`ticket-light` のセルフレビューを、実装のステップの指示文から外し、レビューのステップ `self-review`（指示文 `prompts/ticket-self-review.md`・出力の型 `schemas/self-review-result.json`）と直すステップ `self-review-fix` にした。`self-review` の結果は `findings`（直すべき指摘あり。`self-review-fix` へ戻り、回数は `limits.self_review` で数える。尽きたら残った指摘を PR に載せて `commit` へ）・`clean`（直すべき指摘なし。`commit` へ）・`incomplete`（最後まで行えなかった。`self_review_incomplete` で止まる）。`self-review-route` と、実装の出力の `review_incomplete`・`self_review`・`codex_review`・`residual_findings`、直し・レビュー対応の出力の `self_review` を外した。直し（`fix`）の後も `self-review` を通る。
- レビュアーの構成・境目・Codex は `self-review` の `with` に書く（`reviewers`・`verifier`・`fix_threshold`・`codex_review`）。`ticket` はレビュアー 2 体と `claude-harness:finding-verifier`・上限 1（2026-12-08 に 3 から下げた）・Codex を使う、`ticket-light` はレビュアー 2 体・疑う役なし（`none`）・上限 1・Codex を使わない。Codex のレビューは 1 回目の `self-review` だけが起動する（上の「標準のフロー ticket の値と Codex のレビュー」の実装のステップの手順を移した）。
- `self-review-result.json` は `if`/`then` で組み合わせを縛る: `outcome` が `findings` なら `findings` は 1 件以上で `self_review` は `complete`、`clean` なら `findings` は 0 件で `complete`、`incomplete` なら `self_review` も `incomplete`。食い違った出力は型に合わない出力（`invalid_output`）になる。
- 契約の `steps` の要素に `findings_count` を足した: 終わったステップの出力が最上位に配列 `findings` を持てばその件数（レビューのステップの指摘の数）、持たなければ `null`。core はステップの記録に写し、タスクの詳細（`show` のテキスト・`--json`・画面のステップの一覧）に出す。
- `facts.self_review` は `$steps.self-review.self_review` から出す。PR の残指摘は `$steps.self-review.residual_findings`、レビューの未検証は pull-request の新しい `with` の `review_unverified`（実装の `unverified` の後ろに並べて載せる）から渡す。

### ワークスペースの定義（フローのカスタマイズ S1）

仕様は `docs/features/flow-customization.md`。実装は `definition.go`（探し方・検査・写し）と `check.go`（写す口・確かめる口）。

- **置き場**: ワークスペースの `.flywheel/flows/<名前>.yaml` に、定義を丸ごと置ける（名前は `^[a-z][a-z0-9-]*$`）。`flow start <名前>` は、置いてあればそれで始め（システムと同じ名前なら置き換え、無い名前なら新しいフロー）、無ければシステムで始める。
- **指示文**: ワークスペースの定義が指す `prompts/<x>.md` は、`.flywheel/flows/prompts/<x>.md` があればそれ、無ければシステムのもの。出力の型（`schemas/`）はシステムだけで、`.flywheel/flows/schemas/` があれば `start` も `check` も誤りにする（`.flywheel/flows/scripts/` は利用者のスクリプトの置き場。下の「利用者のスクリプトと最小のフロー（S6）」）。システムの定義はシステムの指示文だけを使う（ワークスペースの `prompts/` を見ない）。定義の YAML・指示文・`.flywheel/flows`・`prompts/` がシンボリックリンクか通常のファイル（ディレクトリ）でなければ、置き場の外を読まずに `start` も `check` も誤りにする（指示文はシステムへも落ちない）。
- **検査**: 定義の YAML・使う指示文・システムの `schemas/` と `scripts/` を 1 つのディレクトリ（写し）に並べ、システムと同じ読み込みと検査（`workflow.LoadWithOverrides`。上書きは重ねない）にかける。通らなければ実行を始めず、契約の `failed` を返す（理由は元のファイルのパスと行）。システムの定義へ落として動かすことはしない。定義が無い・検査を通らない・入力が合わないために実行を作らない `start` は、契約の `failed` の JSON と終了コード 0 のまま、同じ理由を標準エラーへ 1 行で出す（複数行の理由は `; ` でつなぐ）。
- **実行の写し**: 検査を通った写しを、実行のフォルダの `definition/` へ移し、その写しを定義の場所（`workflow.path`・`workflow_dir`）として始める。`resume`・`__run-detached` は写しを読むので、始めた後にワークスペースのファイルを変えても実行は変わらない。開き直すときは、YAML の sha256 の照合（いまと同じ）に加えて、写しの YAML とワークスペースから写した指示文が、始めたときの定義のハッシュのままかを確かめる。ワークスペースの定義で始めた実行は `embedded` を偽にする。システムの定義の実行は、いまと同じ（展開した資材を直に読む）。写した指示文は所有者が書ける権限（0644）で作る。定義の YAML・`schemas/`・`scripts/` の写しと展開した元（`runtime/<版>/`）は読み取り専用。再開の前の照合が見るのは写しの YAML とワークスペースから写した指示文だけで、システムから写した指示文の書き換えは見ない。
- **定義のハッシュ**: ワークスペースの定義は、YAML の中身と、ワークスペースから写した指示文（パスと中身。パスの昇順）をまとめた sha256（`definitionHash`）。システムは YAML の sha256（`workflow.hash` と同じ）。
- **版のハッシュ**（`content_sha256`。`content_hash.go`）: 実行が使う定義の中身の全部（定義の YAML と、定義が指す指示文・出力の型・`scripts/` のスクリプト）の sha256。各ファイルを「定義のルートからのスラッシュ区切りの相対パス NUL 中身のバイト長（10 進）NUL 中身」にして、パスの昇順に区切りなしで連結する。出どころに依らず同じ作り方で、ワークスペースの定義がシステムから落ちて使ったファイルも同じ相対パスで入る。プラグインのスクリプトとエージェント、flywheel のバイナリの版は入れない。定義のハッシュとは別の値で、開き直しの照合には使わない。スクリプトが呼ぶ・読み込むスクリプトは `"$(dirname "$0")/<相対パス>.sh"` と書く（この書き方で指したものだけがハッシュに入る）。
- **記録と契約**: 実行の始まりの記録（`run_started`）に `definition`（`source`＝`workspace`・`builtin`、`sha256`、ワークスペースの定義では元のパスと写した指示文の一覧）を残す。契約（版 1 のまま）の JSON に任意の欄 `definition`（`source`・`sha256`・`content_sha256`）を足し、実行を読めた `start`・`status`・`resume`・`cancel` の出力に必ず載せる。記録の無い（この版より前に始めた）実行は `builtin` と YAML の sha256 を出す。`content_sha256`（版のハッシュ）は始まりの記録にも残し、記録に無い実行では出さない（後から作り直さない）。core は `contract_run.definition_content_sha256` へ写す。
- **写す口**: `flywheel flow export <名前>` は、システムの定義の YAML だけを `.flywheel/flows/<名前>.yaml` へ書き出し、その絶対パスを標準出力へ出す（指示文は書き出さない）。書き出す先か同じ名前のフォルダーの形の定義が既にあれば上書きせず、システムに無い名前と合わせて 0 でない終了コード。指示文ごと別の名前で写すのは `flow copy`（下の「複製の手順」）。`.flywheel/flows/` が無ければ作る。
- **確かめる口**: `flywheel flow check [--json] [<名前>...]` は、名前が無ければ `.flywheel/flows/*.yaml` と `*/flow.yaml`（下の「フォルダーの形」）をすべて、あればその名前だけを検査する（置いていない名前はシステムを検査し、システムにも無ければ通らない）。すべて通れば 0、1 つでも通らなければ 1。テキストは定義ごとに 1 行（名前・種別・通ったか・ハッシュの先頭 12 文字）と「ファイル:行: 理由」。`--json` は `{"definitions":[{"name","source","kind"（replace・new・builtin）,"path","sha256","ok","problems":[{"file","line","message"}],"description","inputs","budget_usd"}]}`（`budget_usd` は通った定義の `limits.budget_usd`。通らないか置いていなければ 0。core が、ベンチマークの試行の費用の上限を絞るかを決める）（`description` は通った定義の説明。通らなければ空。`inputs` は通った定義が宣言している入力の名前の配列で、通らなければ空の配列。core は、ベンチマークで回せるフローか〔`task_file`・`task_id`・`worktree` をすべて宣言しているか〕をこれで決める）。定義の `description` は 500 文字以内で、超えると検査を通らない（システムにも同じ検査）。core は、システムのフロー以外の名前のワークスペースの定義では、この説明を計画を作る判断点の入力の操作の行に目安として添える。検査はプラグインのスクリプトとエージェントの実在も確かめるので、`start` と同じくプラグインの場所を解決できないと検査できない（0 でない終了コード）。

### 利用者のスクリプトと最小のフロー（S6。`docs/features/flow-customization.md` の「S6: 利用者のスクリプト」「S6: 外せない線（PR・レビュー待ち・マージ）」「S6: 最小のフロー `ticket-minimal`」「S6: 派生元より新しい標準が出た知らせ」）

実装は `user_scripts.go`（検査と写し）・`definition.go`・`copy.go`（複製）・`upstream_newer.go`（知らせ）。

- **置き場**: ワークスペースの定義だけが利用者のスクリプトを呼べる（システムの定義はワークスペースのスクリプトを見ない）。置き場は定義の形で分かれる。
  - ファイルの形（`.flywheel/flows/<名前>.yaml`）: 共有の `.flywheel/flows/scripts/`。
  - フォルダーの形（`.flywheel/flows/<名前>/flow.yaml`）: そのフォルダーの `scripts/` だけ（共有の `.flywheel/flows/scripts/` は見ない。複製と元が同じファイルを指さないため）。
  - どちらも `run: <名前>` で呼ぶのは `<置き場>/<名前>.sh`（名前は `^[a-z0-9][a-z0-9-]*$`）。呼ばれるスクリプトが `"$(dirname "$0")/<相対パス>.sh"` の書き方で呼ぶ・読み込むスクリプトは、置き場の下のサブディレクトリ（`lib/` など）にも置ける。この書き方で指したものだけが写され、ハッシュに入る。
  - `schemas/` は置けないまま。`scripts` はフローの名前に使えない。置き場の `scripts/` とその中のファイルがシンボリックリンクか、通常のディレクトリ・ファイルでなければ、置き場の外を読まずに `start` も `check` も誤りにする。
  - 定義が指す利用者のスクリプトだけを、検査と実行のための写しの `scripts/` へ、置き場からの相対パスのまま写す（指していないものは写さない）。`flow copy` は、元のワークスペースの定義が利用者のスクリプトを指すとき、写すスクリプトを新しいフォルダーの `scripts/` と `origin/scripts/` へ写す（システムのスクリプトは写さず、名前で指す）。
- **入力の渡し方**: システムのスクリプトと同じ。`bash <スクリプト>` で起動し、カレントディレクトリは作業ツリー、ステップの `with` の値は `--<名前> <値>` の引数で渡す。環境はほかの `kind: command` のステップと同じ（`HARNESS_RUN_DIR` など。`HARNESS_WORKSPACE_QUALITY_GATE` は渡さない）。起動に `eval`・`sh -c` は使わず、引数は配列のまま渡す。標準出力・標準エラーは実行の記録のログに残り、時間の上限は定義の `timeout`。
- **結果の返し方**: ほかの `kind: command` のステップと同じ 2 通り。
  - `exit` の表（終了コードの数字 0〜255 → 結果）。出力の JSON は要らない。
  - システムの出力の型（`output: schemas/<名前>.json` と `outcome_field`）。出力の型はワークスペースに置けない（システムのものだけ）。
- **名前の重なりの規則**: `run: <名前>` は、システムのスクリプト（`scripts/<名前>.sh`）・プラグインのスクリプト・その定義の置き場のスクリプトのうち、ちょうど 1 つに当たること。写す利用者のスクリプトの相対パスが、システムのスクリプト（`scripts/` の下。`lib/` の下を含む）と同じなら、その定義は検査を通らない。理由には利用者のスクリプトとシステムのスクリプトの 2 つのパスを出す（どちらが走るか分からないため）。システムのスクリプトを同じ名前で置き換えることはできず、変えたいときは別の名前で置いて定義の `run` を書き換える。システムの `scripts/` の下の名前は、flywheel の更新で増えうる。置いたスクリプトが後の更新で重なって検査が通らなくなったら、別の名前に直す。
- **ハッシュ**: 写した利用者のスクリプト（相対パスと中身）は、定義のハッシュ（`sha256`）と版のハッシュ（`content_sha256`）の両方に入る。利用者のスクリプトを指さない定義の `sha256` は変わらない。開き直す前の照合（`verifyDefinitionCopy`）で、写したスクリプトも始めたときのハッシュのままかを確かめる。
- **スクリプトの中でマージ・既定ブランチへの push をしない**: 利用者のスクリプトの実行には柵（`gh pr merge` の拒否・既定ブランチへの push の拒否）を掛けない。ワークスペースに置くこと（ワークスペースの Git に履歴が残る）が、そのスクリプトを有効にしたことにあたる。だから、スクリプトの中でマージ・既定ブランチへの push をしない。入れるのは `land`（`pull-request` の種類）・人の承認（`gate` の種類）のステップだけで、どちらも中身をスクリプトで書けない。スクリプトの中から勝手に入れる抜け道は、flywheel では塞がず、GitHub のブランチ保護に任せる（上の「安全の線」と同じ）。後から気づける記録（定義とスクリプトのハッシュ・ログ・ワークスペースの Git の履歴）が残る。
- **外せない線（PR・レビュー待ち・マージ）**: システムの `ticket-v2`・`ticket-minimal`（と、`flow copy` で複製した直後のフロー。複製は元と同じ定義の写し）は、PR を作るステップ（`publish`）・レビュー待ち（`contract_kind: review` の関門 `review`）・入れるステップ（`land`・`merge`・`human-merge`）を持つ。外せない線は、これらをシステムのフローが持つことで守り、定義の検査では断らない。ワークスペースの定義でこれらを外した定義も、`flow check`・`flow start`・委譲の前の確かめを通る（S1 の「レビュー・品質の検査・CI を待つステップは、定義から外せる」も同じ）。そのための検査の規則は無い。外すと、いまの core では、完了の検証と入れる操作の受け渡しが働かない。core は、委譲の実行が契約のレビュー待ち（`requested_action.kind` が `review`）で止まったことを手がかりに、成果物を完了の検証へ回し、入れる操作（`land`）を渡している（`internal/core/contract_delegate_after.go`）。既定ブランチへ入れるのは、どの定義でも、完了と反映の承認の後だけ（core が持ち、定義からは外せない）。
- **最小のフロー `ticket-minimal`**（`assets/files/workflows/ticket-minimal.yaml`。システムのフロー。委譲先の宣言の操作の `flow` に並べたときに選べる）: 分析・設計・実装・試験・自分での見直し・コミットを 1 つの `llm` のステップ（`delegate`。`agent` を書かず、`model`・`effort`・`pin_effort` で起動する）の指示文（`prompts/ticket-minimal-delegate.md`）に任せ、品質ゲート・PR・CI 待ち・レビュー待ち・マージは機械のステップで残す。入力は `ticket-v2`（`impl-heavy`）と、`keep_open_issue` を除いて同じ（`impl-minimal` は `keep_open_issue` を受けない）。
  - 並び: `resolve → (integration) → branch → workspace → delegate → sync → quality → publish → ci → review → …`。`branch`（`run: ticket-minimal-branch`）が作業ブランチ `feature/<鍵>-minimal` を決める。`analyze`・設計・E2E・レビューのステップ・`commit`・`linux-ci` は持たない。`quality`（`run: repo-quality-gate`）・`ci`（`run: pr-ci-wait`）は、上の「品質ゲートと CI 待ちをプラグインに頼らない形にした（S6）」のスクリプト。
  - `quality` の `fail`・`ci` の `red` は、直すステップ `fix`（`session: continue:delegate`。指示文 `prompts/ticket-minimal-fix.md`）へ渡し、上限 `limits.rework`（3）まで繰り返す。尽きたら失敗（`quality_gate_red`・`ci_red`）。`delegate` の `deviation` は `design-deviation`（人の待ち）で止まる。`review` から後と `ci-pending`・`design-deviation` は、`ticket-v2` の同じ id のステップと同じ（ただし `merge-review` の指示文は除く。`ticket-v2` は `prompts/ticket-v2-merge-review.md`、`ticket-minimal` は従来の `prompts/ticket-merge-review.md` のまま。ほかの欄・遷移は同じ）。もう 1 つの違いは、レビュー待ちの後の取り込みを検査に通す道（S6）。重い実装（`impl-heavy`・`impl-heavy-codex`）だけが、`land-sync`・`merge-sync` の `synced` を `check-route` へ、`land-sync-resolve`・`merge-sync-resolve` の `resolved` を確かめのステップ `land-sync-resolved`・`merge-sync-resolved`（`quality` へ進む。`skip_ci` も渡す）へ向ける。`impl-minimal` は従来のまま `land-push`・`merge-push`・`land-sync`・`merge-sync` へ向かい、取り込みのコミットが検査を通らずに push される穴が残る（直さない。`internal/flow/ticket_minimal_test.go` が、この 4 つの遷移と確かめの 2 ステップの有無だけを違ってよいものとして固定する）。
  - 品質ゲートは複製して定義から外せる。PR・レビュー待ち・マージは、外せない線（上）。
- **派生元より新しい標準が出た知らせ**: 利用者が複製したフローは、flywheel を上げても自動では変えない。知らせるのは「派生元より新しい標準が出た」だけ。`flow.json` の `derived_from`（`source`・`name`・`content_sha256`）を使い、`derived_from.source` が `builtin` で、`derived_from.name` のシステムのフローがいまもあり、そのいまのハッシュ（`content_sha256`。`flow list` が出す値）が `derived_from.content_sha256` と違うとき、知らせる。
  - 出る場所: `flywheel flow check` のテキストの、その定義の行に「派生元より新しい標準が出た（<元の名前>）」。`flow list --json` の各件と `flow show --json` の真偽の欄 `upstream_newer`。
  - 知らせない（`upstream_newer` は false）もの: `flow.json` か `derived_from` の無い定義（ファイルの形・手で作ったフォルダーの形）、`derived_from.source` が `workspace` の定義（複製の複製）、`derived_from.name` のシステムのフローがもう無い定義・検査を通らずハッシュが求まらない定義、`derived_from.content_sha256` が空の定義。
  - 扱い: 検査の通る・通らない・終了コードを変えず、`flow.yaml`・`flow.json`・`prompts/`・`scripts/`・`origin/` を書き換えない。実行の記録・契約・委譲の記録・タスクの詳細・「あなたを待っているもの」には出さない。

### 取り込み元の Issue を、反映先へ入るときに閉じる（flywheel#1424）

GitHub は、既定ブランチへ入ったときにだけ Issue を閉じる。統合ブランチを使う課題では、閉じる行は昇格の PR（統合ブランチ → 既定ブランチ）が持つ。

- **番号の経路**: core が、課題の取り込み元の Issue の番号を、入力 `challenge_issue` で渡す（`ticket`・`ticket-light` の開始は統合先を使う課題だけ。`reflect` の開始は統合先を使う課題だけ）。タスクの開始には、反映の依頼の口の委譲先が `form: flow` のときだけ渡す（`form: cli` の口と、口の無いリポジトリには番号が届かないので、タスクの PR の参照は足す前のままにする）。タスクの数や、タスクが対応する取り込み元の子には依らない。取り込み元が無いときと、取り込み元の Issue が PR を作るリポジトリのものでないときは渡さない。`issue` の入力の決め方は変えない。
- **タスクの PR**: `resolve`（`resolve-ticket.sh`）は、`uses_integration` が `true` で `challenge_issue` があれば、その番号を `closes` でなく `refs` に入れる。タスクが対応する子の `Closes` は変えない。統合先を使わない 1 タスクの課題は、`issue` の入力のとおり `Closes` を書く。
- **昇格の PR**: `reflect` に段 `links`（`resolve-ticket.sh --links_only true`。出力の型は `schemas/source-issue-links.json`）を `describe` と `open` の間に足した。`open` は `with.closes`（任意の整数）の番号の `Closes` の行を、タスクの PR の本文に依らず書く。同じ番号は `Closes` だけにする。Issue の参照の行のほかの本文は変えない。
- **`Closes: なし`**: 取り込み元の本文にあれば、タスクの PR も昇格の PR も、足す前と同じ。`Closes:` の行の値が読めない（「なし」でない）ときに `links_invalid` で止めるのは、取り込み元がその実行の入力の Issue（`issue`）のときだけ。入力でない取り込み元は、`resolve` では参照を足さず、`links` では `Closes` を書かずに（理由は出力の `message`）、止めずに進める。`resolve` は、入力でない取り込み元を `gh` で読めなかったときも同じ。`links` は読めなければ失敗で終わる（`Closes` の無い昇格の PR を作らない）。本文を読むのは `resolve-ticket.sh` の 1 か所。 `Closes: なし` が効くのは PR の本文に `Closes` を書くかどうかだけで、課題が完了した後の flywheel 本体による取り込んだ Issue のコメントとクローズ（`source_issue_close`）は、この行を読まず、行があっても閉じる。
- **開いている昇格の PR**: `open` が既存の PR を使うときは、本文を書き換えない。
- **足す前に書き出したワークスペースの定義**: 入力 `challenge_issue` を宣言していない定義は、渡されても読み飛ばして始める（足す前と同じ動き）。ワークスペースの `reflect` が宣言していない（か読めない）ときは、タスクのフローにも渡さない（タスクの PR の参照は足す前と同じになり、`Closes` を持つタスクの PR の行は昇格の PR へ写る）。どちらの場合も `flow start` は理由を標準エラーに出す。昇格の PR に取り込み元の `Closes` を必ず書くには、`reflect` の定義にも、入力 `challenge_issue`・段 `links`・`open` の `closes` を足す。

#### 範囲が一部だけの課題は、取り込み元の Issue を閉じない（入力 `keep_open_issue`）

課題の範囲が取り込み元の Issue の一部だけのとき、PR は取り込み元の Issue を `Closes` でなく `Refs` で参照するだけにする。この節の対象は、S3（docs/features/partial-source-issue-scope.md）より前の計画で一部だけと記録された課題（列 `challenge.source_issue_scope` が `partial`）に限られる。S3 の後、取り込み元の Issue がある課題の一部だけの計画は承認へ進まず、オーナーに分けるかを聞く（分けた後の計画は全部になる）ので、新しく `partial` と記録される課題は増えない。入力 `keep_open_issue`（1 以上の整数）が、その Issue の番号を運ぶ。

- **渡る条件**: core が、課題の取り込み元の範囲が一部だけで、取り込み元の Issue が PR を作るリポジトリのものであるときに、`ticket` 系（`impl`・`impl-heavy`・`impl-heavy-codex` を含む）の開始と `reflect` の開始へ `--input keep_open_issue=<番号>` を渡す（統合先を使うか・タスクの数には依らない）。渡さない実行のコマンド・本文・出力は、足す前と同じ。
- **`resolve`**（`resolve-ticket.sh --keep_open_issue <番号>`）: 1 以上の整数でなければ、標準エラーに理由を出して終了コード 2。参照の決め方の最後に、決めた `closes` がその番号なら `closes` を 0 にして `refs` に足す（重複は足さない）。統合先を使わない実行で `issue` が、統合先を使う実行で `challenge_issue` がその番号なら、本文の `Closes:` 行（`Closes: なし` を含む）に依らず `refs` に足す。`closes` とも `challenge_issue` とも違う番号（タスクが対応する取り込み元の子など）なら何も変えない。`links_invalid` の扱いは変えない。
- **`links`**（`--links_only true`）: `challenge_issue` と `keep_open_issue` が同じ番号なら、取り込み元の本文を読まず（`gh` を呼ばず）`closes` を 0 にし、`message` にその理由を書く。
- **`open`**（`pullrequest_open.go`）: 任意の整数 `with.keep_open`（0・省略は無し）が 1 以上のとき、その番号の `Closes` は書かず、`Refs #<番号>` の行を 1 行だけ書く。入ったタスクの PR の本文の `Closes #<番号>` の行は `Refs` にして写し、タスクの PR の本文に参照が無くても書く。`links` の出力の `closes` が同じ番号で渡っても `Closes` を残さない。開いている昇格の PR を使うときは、いまと同じく本文を書き換えない。
- **宣言の無い定義では始めない**: `challenge_issue` は宣言が無ければ読み飛ばすが、`keep_open_issue` は読み飛ばすと取り込み元の Issue を閉じる PR ができるので、始めない。値のある `--input keep_open_issue=<番号>` を渡されたのに、使う定義（ワークスペースの定義を含む）がその入力を宣言していないとき、`flow start` は実行を作らず、契約の `failed` の JSON を終了コード 0 で返し、標準エラーに直し方（定義へ `keep_open_issue: { type: integer }` を足し、`ticket` 系は `resolve` へ、`reflect` 系は `links` と `open`〔`with.keep_open`〕へ渡す）を含む理由を 1 行で出す。値が空（`keep_open_issue=`）は「無い」入力として読み飛ばす。
- **`Closes: なし` との関係**: どちらも「閉じない」側にだけ効く。片方でも立っていれば `Closes` は書かない。両方が立っているときは `keep_open_issue` の規則が加わり、`Refs #<番号>` を書く（`Closes: なし` だけのときは、いまと同じく参照を足さない）。`Closes:` 行の値が読めないときの扱いは変えない。`keep_open_issue` は `Closes` を足す向きには効かない。

### レビュー待ちの間に head が品質ゲートを通らずに動いたとき、品質ゲートを回し直す（flywheel#1528）

完了の検証は、PR の head と一致する `quality` ステップの記録だけを品質の根拠にする（#1527）。head が `quality` を通らずに動く経路は、レビュー待ちの間に人が PR のブランチへ push した（`refresh: pr-head` が先頭を取り直す）ときである（統合の取り込み〔`land-sync`・`merge-sync`〕で中身が変わったときは、下の「取り込みの後の品質ゲート」の節のとおり、push の前に `quality` を通すので、この経路ではなくなった）。検証が差し戻しても `respond` に直すものが無ければ `no_change` でレビュー待ちへ戻り、`quality` が回り直さない。

6 本のフロー（`ticket`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light`・`ticket-light-codex`・`ticket-light-codex-claude-review`）に、同じ形のステップ `head-check`（`scripts/head-check.sh`・出力の型は `schemas/head-check.json`）を足した。

- **入口**: `respond` の `no_change` は、レビュー待ちへ直接戻らず `head-check` を通る。`respond` の `pushed`（すでに `quality` へ進む）は変えない。`land-push` は、取り込みで中身が変わらなかった（`land-sync` の `current`）ときの経路で、変えない（`pushed`・`unchanged` とも、取り込みの説明を添えてレビュー待ちへ戻る。flywheel#1915 より後は、`pushed` だけ、CI を起動するだけのステップ `land-ci` を通ってから、同じ説明を添えてレビュー待ちへ戻る。下の節）。中身が変わった取り込み（`synced`）は `land-push`・`land-ci` を通らず、`quality` → `publish` → `ci` → `linux-ci` → レビュー待ちへ進むので、`publish` の `head_sha`（`head-check` が比べる値）は取り込んだ先頭に更新され、取り込みの後の `respond` が変更なしで返しても `head-check` は `current` になる。`land` の goto の `interrupted: { fail: interrupted_after_land }` の印が効く区間（`land` から始まるラウンド）は、`current` の道では `land-push`（と `land-ci`）の後のレビュー待ちで終わり、`synced` の道では取り込みの後の `quality`・`publish`・`ci`・`linux-ci` を含んでレビュー待ちで終わる。`quality` が落ちる（`quality-failed`）か時間切れ・結果なしになる（`quality-stalled`）と、そこで待ちに入ってラウンドが終わる（`fix` は待ちを解いた後の新しいラウンドで動く）。区間に入る `fix` は、`ci`・`linux-ci` が落ちて直接 `fix` へ進む道だけ（下の「取り込みの後の品質ゲート」の節）。完了の検証の側は、品質ゲートの記録が PR の head の版でないと分かれば J5 を呼ばずに、品質ゲートを回し直させる差し戻し（差し戻しの上限に数えない）を `respond` へ返す（#1535。`docs/features/m3-invoker-delegation.md`）ので、head が動いたときの `quality` の回し直しは、完了の検証の差し戻しの上限を減らさず、J5 が古い記録を見て 1 回むだに呼ばれることもない。この経路もエンジンは変えていない。
- **比べるもの**: PR のいまの head と、最後に PR へ出した head（`publish` の `head_sha`。`quality` を通したコミットを push したもの）。PR の head は、origin の作業ブランチの先頭を正本にする（`gh pr view` の `headRefOid` は、push の直後に古い先頭を返すことがあるので、origin の先頭と一致するまで 3 回まで読み直す。一致しなければ origin の先頭で続け、`detail` に書く）。同じなら `current` でレビュー待ちへ戻り（余計に `quality` を回さない）、違えば `moved` で `quality` へ進む（`quality` → `publish`（既存の PR なので `updated`）→ `ci` → `review`）。
- **作業ツリー**: `quality` は作業ツリーの HEAD を検査して記録するので、HEAD が PR の head と違えば、origin の作業ブランチを取って早送りしてから比べる。未コミットの変更・detached HEAD・手元にだけあるコミット・枝分かれのときは、強制せず、ステップの誤りで止まる（品質の根拠を黙って省かない）。
- **届かないとき**: origin の取得・`gh` の読み取りが 3 回試しても通らなければ、何も変えず `unavailable` で、理由を添えてレビュー待ちへ戻る（`land-sync` の `unavailable` と同じ。ステップの誤りにしない）。次にレビュー待ちを `respond` で再開したときに、もう一度確かめる。
- **上書き**: 品質ゲートを省く上書きを許す 3 本（`ticket`・`ticket-codex`・`ticket-codex-claude-review`）は、`head-check.moved` の候補 `quality`・`publish` を足した。`quality` を省くには、`e2e-route.no`・`e2e.pass`・`respond.pushed` に加えて、`head-check.moved` を `publish` へ、`land-sync.synced` を `land-push` へ、`merge-sync.synced` を `merge-push` へ付け替える（6 行そろえる）。**`head-check.moved` の行が無い 3 行だけの上書きでは、`head-check` の経路が `quality` を残すので、レビュー待ちの間に head が動いたとき（`moved`）に `quality` が走る。取り込みの後の 2 行（`land-sync.synced`・`merge-sync.synced`）が無い上書きでも、取り込みで中身が変わったときに `quality` が走る。品質ゲートの宣言（`.claude-harness/quality-gate.json`・ワークスペースの `quality-gates.yaml`）が無いリポジトリでは、`quality` が `undeclared` を返し、`quality_gate_undeclared` で実行が失敗で止まる。** 簡略な 3 本は `overridable` を持たない（今までどおり）。
- **ワークスペースの定義**: 出力の型はシステムのものを名前で指し（`schemas/` は置けない）、スクリプトもシステムのものを名前で指せる（利用者のスクリプトも置ける）ので、ワークスペースの `ticket` 系の定義には、`head-check` ステップ（`run: head-check`・`output: schemas/head-check.json`）と、`respond.no_change` の行き先の変更だけを足せばよい。

### 取り込みの後の品質ゲート（flywheel#1854）

タスクの統合と既定ブランチへの取り込みでは、共通の衝突解消ステップが Git の未解消パスを起点にする。そこだけでは両方の変更を保てない場合に限り、直接必要な関連ファイルも同じマージで修正し、パスと根拠を結果に残す（#2083）。たとえば別名の移行ファイルで版番号が重なる場合、宛先の履歴を維持し、作業側で追加した未配布分の番号と対応する参照・互換処理・試験を揃える。仕様判断が必要な場合は理由を示して止まる。Git が衝突を報告しない取り込みではこのステップは起動せず、従来どおり品質検査で不整合を検出する。

解消後も両親の照合、品質検査、解消の差分に対する判断（J5）を省かない。既定ブランチへの反映では統合ブランチの更新後に昇格検査が走る場合がある。更新だけでは反映完了にならない。

レビュー待ちの後に宛先（統合ブランチ）の先頭を取り込む（`land`・`merge` の `behind` → `land-sync`・`merge-sync`）と、取り込んだマージのコミット（衝突を直したコミットを含む）が品質ゲートを通らないまま push され、統合ブランチへ入りえた。6 本のフローで、取り込みで PR の中身が変わったとき（`synced`）は、push の前に品質ゲート（`quality`）を通す。

- **作り方**: 専用のステップは足さず、`land-sync`・`merge-sync` の `synced` の行き先を既存の `quality` へ向けた。`quality` の `pass` は `publish`（既存の PR なので `updated`。作業ブランチを強制せず push する）→ `ci` → `linux-ci` → レビュー待ちで、取り込みのコミットを push するのは `publish` だけになる。専用のステップにしなかったのは、契約が品質ゲートの記録を読むステップが `quality` という名前で決め打ちだから（`internal/flow/contract.go` の `qualityStepID`。別の名前のステップの記録は完了の検証が読まない）。`quality` の遷移（`fail` は待ち `quality-failed` で止まり、そこから `fix` を選ぶと直しへ進む。上限は既存の `rework`・超えたら `quality_gate_red`。宣言が無ければ `quality_gate_undeclared`。時間切れ・結果なしは `quality-stalled`）はそのまま共有し、この変更では新しい上限も数えも足していない（`sync_resolve`・`rework` ほか各ステップの予算と時間の値も変えていない）。
- **`current`**: 何も変わらなかったときは、いまと同じ（品質ゲートを回さず、`land-push`・`merge-push` を通って、取り込みの説明を添えてレビュー待ちへ戻る。`pushed` なら、S1 より前は続けて `land-ci` を通った。組み込みの実装のフロー 4 つでは `ci-decide` へ進む）。
- **衝突を直した後の再入は `synced`**: `pull-request` の `sync` は、衝突を直す段の後の再入で、HEAD が取り込む前の先頭と宛先の先頭をちょうど親に持つマージのコミットだと確かめたあと、いままで `current`（「すでに宛先の先頭を含んでいる」）を返していた。このマージのコミットは PR の中身を変えているので、`synced` を返すようにした（`internal/flow/engine/pullrequest_actions.go`）。`current` のままだと、衝突を直したコミットだけが品質ゲートを通らない（#1854 の実例）。`reflect`・`reflect-codex` と、ワークスペースの定義の多くは `current` と `synced` を同じ行き先にしているので、そこでは動きが変わらない。
- **レビュー待ちの添え書き**: `synced` の後はレビュー待ちが `linux-ci` から開くので、`land-push` が付けていた添え書き（`detail`。「取り込んだ・宛先へは入れていない」）は付かない（`respond` の後と同じ）。`publish` の `head_sha`（`head-check` が比べる値）は取り込んだ先頭になる。
- **`interrupted_after_land`**: `land`・`ready` で始まるラウンドは、取り込みの後の `quality`・`publish`・`ci`・`linux-ci` まで含み、レビュー待ちで終わるまで続く。`quality` が落ちる（`quality-failed`）か時間切れ・結果なしになる（`quality-stalled`）と、そこで待ちに入ってラウンドが終わる。`fix`・回し直しは、待ちを解いた後の新しいラウンドで動き、印は付かない。印の区間に入る `fix` は、`ci`・`linux-ci` が落ちて直接 `fix` へ進む道だけ。この間に runner が居なくなったら、`interrupted_after_land` で失敗にする（前は `land-push` の後で終わる短い区間だった）。
- **上書き**: 品質ゲートを省く上書きを許す 3 本（`ticket`・`ticket-codex`・`ticket-codex-claude-review`）は、`land-sync.synced` の候補 `quality`・`land-push` と `merge-sync.synced` の候補 `quality`・`merge-push` を足した。省くには上の「レビュー待ちの間に head が…」の節のとおり、6 行そろえる。簡略な 3 本は `overridable` を持たない（今までどおり）。

### 仕様への指摘（取り込みの後の品質ゲートで、決めた規則から外れる点）

受入基準・決定は変えていない。ただし次の点は、これまでの決定から外れるので、人が確かめられるように書く。

- **「land の後は、入れ終えるか review へ戻るまで、ほかの待ちへ移らない」（overrides §6.2 の規則 7・定義の冒頭の注記）**: 中身が変わった取り込みの道（`synced` → `quality` → `publish` → `ci` → `linux-ci`）には、`quality-failed`（品質ゲートが落ちた）・`quality-stalled`（品質ゲートが時間切れ・結果なし）・`ci-pending`（CI が終わらない・ログが読めない）・`design-deviation`（`fix` が逸脱を返したとき）・予算の関門がある。この道では、それらの待ちへ移りうる（最も起きやすいのは `quality-failed`）。規則 7（`workflow/landrules.go`）は入れるステップの先頭の出どころだけを検査し、この「ほかの待ちへ移らない」という性質は検査しないので、定義の検査では弾かれない。
- **`interrupted_after_land` の区間が延びた（#1528 で決めた「この区間に `head-check`・`quality` を入れない」から外れる）**: 取り込みの後の `quality`（上限 60 分）・`ci`（20 分）・`linux-ci`（75 分）まで含む（`quality` が落ちた・止まったときの待ちで区間は終わる。`ci`・`linux-ci` が落ちて直接進む `fix` だけが区間に入る）。この間に runner が居なくなると、やり直せる待ち（`interrupted`）を開かず、実行がまるごと失敗で終わる。`land` が `behind` を返した時点では何も入れていない（入れる前に取り込んで戻る）ので、区間を延ばしても入れる操作の二重実行を防ぐ得は無い。延びたのは、既存の `quality` へ遷移を向ける作り方の帰結。区間を取り込みの時点で閉じるには、エンジンの印の扱い（`engine/gate.go`）を変える必要があり、この課題の範囲の外（core・上限の値を変えない）にしている。
- **`pull-request` の `sync` の返り値（設計 §5.6.2 の sync の 6）**: 衝突を直した後の再入（HEAD が、取り込む前の先頭と宛先の先頭を親に持つマージのコミット）は、設計では「すでに宛先の先頭を含んでいる → `current`」だが、`synced` を返すようにした。エンジンは全定義で共有するので、`current` と `synced` を別の行き先にしているワークスペースの定義は、衝突を直した後の道が変わる（`reflect`・`reflect-codex`・組み込みの `ticket` 系の最初の `sync` は、同じ行き先にしているので変わらない）。
- **`ticket-v2` は対象の外で、取り込みの後の品質ゲートが入っていない**: 計画の時点（main `3e174d7`）に無かった 7 本目のシステムの ticket 系フロー `ticket-v2`（#1903）にも `land-sync`・`merge-sync` があり、`synced` は今も `land-push`・`merge-push` へ進む。つまり #1854 の穴（品質ゲートを通らない取り込みのコミットを push する）は `ticket-v2` に残る。対象は決めた 6 本なので、範囲は広げていない。これに伴い、次の記述は成り立たなくなった: 下の「新しい並びの標準 ticket-v2」の「`publish` 以降は `ticket` と同じ」、`ticket-v2.yaml` の冒頭の「publish 以降は ticket と同じ」、`docs/features/ticket-v2.md` の同旨の記述（`land` の取り込みの道は `ticket` と違う）。また同節の「`ticket`・`ticket-light` とその派生は過去のバージョンとして、定義を変えない」という決定にも、この変更が当たる（6 本の定義を変えた。理由は、運用中のフローに #1854 の穴が実在するため）。ticket-v2 へ同じ変更を入れる別の課題を立てる（この PR の説明にも同じ文を書く）。**その後（S6）**: `ticket-v2` は `impl-heavy` に名前が変わり、重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`）には同じ道を入れた（`land-sync`・`merge-sync` の `synced` → `check-route`〔宣言が `local`・無い・読めないなら `quality`、`ci` なら飛ばす〕→ `publish` → `ci` → `linux-ci` → `sync-ci` → レビュー待ち。S1 より前の道。S1 以降は `publish` → `ci-decide` →〔待つ作業だけ `ci` → `ci-head` → `linux-ci`〕→ レビュー待ちで、`sync-ci` は無い。衝突を解いた後は `land-sync-resolved`・`merge-sync-resolved` → `quality`）。標準の実装（`impl`・`impl-codex`）は先に同じ形で入っていた。穴が残るのは `impl-minimal` だけ。
- **`publish` が push する（`land-push`・`merge-push` との違い）**: 取り込みの push が `pull-request` の `action: publish` になった。(1) PR は元の番号に縛られず、作業ブランチで開いている PR を探す。品質ゲートや直しの間に元の PR が閉じられると、新しい PR を開き、`opened` で `ci` へ進む（`head-check.moved` → `publish` も同じ）。(2) origin へ届かないときは、`retryTimes`（3）回まで試し直す。拒否された（外から push された）ときは試し直さない。どちらも、失敗は名前付きの `push_rejected`・`push_failed` ではなくステップの誤り（`step_error`）で返る。取り込みから push までに `quality`（と `fix`）が入るので、その間に人が push して拒否される確率は上がる。

### Linux だけで壊れうる変更は、レビュー待ちの前に Linux の CI を回して記録を残す（flywheel#1536）

Linux だけで壊れうる変更（画面の見た目・疑似端末・子のプロセス・シグナル・時間）は、macOS のローカルの品質ゲートでは拾えず、このリポジトリの CI は PR の push では走らない（main への push と手動の起動だけ）。これまでは、リード（人か対話のセッション）が PR の先頭のコミットで手動で CI を起動していた。6 本の ticket 系フローに、同じ形のステップ `linux-ci`（`scripts/linux-ci.sh`・出力の型は `schemas/linux-ci.json`）を足し、フローが自分でこれを行う。flywheel の core は CI を待たない。待つのは委譲先（このステップ）だけ。

- **入口**: `ci` の `green`・`none`・`skipped` は、レビュー待ちへ直接進まず `linux-ci` を通る。`respond` が push したときと、`head-check` が head の動きを見つけたときも、`quality` → `publish` → `ci` の後に `linux-ci` を通るので、新しい先頭で回し直す。
- **見分ける規則**（決定的。モデルの判断を使わない。CI があるか・宣言で外してあるかを調べる前に行う）: 変わったパスが `paths` に当たる、追加した行（Markdown を除く）が `diff_patterns` に当たる、または追加した行（Markdown と `*_test.go` を除く）が `diff_patterns_non_test` に当たれば「Linux で壊れうる」。当たらなければ CI を起動せず `not_needed`。既定は、`paths` が `web/e2e/`・`web/e2e-real/`・`web/*.css`（画面の見た目をブラウザで測る試験とスタイル）・`.github/workflows/`・`.claude-harness/linux-ci.json`・`scripts/`・`*.sh`・`Makefile`・`Dockerfile`。`diff_patterns` が `os/signal`・`signal.Notify`・`Setpgid`・`Setsid`・`SysProcAttr`・`syscall.Kill`・`pty`・`openpty`・`/proc/`、`diff_patterns_non_test` が `exec.Command`・`syscall.`・`time.Sleep` など待ちを作る呼び出し・`runtime.GOOS`（スクリプトの冒頭の `default_paths`・`default_patterns`・`default_patterns_non_test`）。`t.Parallel(` は試験にしか現れず、ほとんどの PR が当たるので、既定に入れない。直近の main の 60 件のコミット（ほとんどが大きな PR の squash）に当てると、半分（30 件）が当たる。`web/` 全体と `exec.Command` を試験にも広げた最初の案では 78%（40 件中 31 件）だった。
- **宣言で上書き**: PR の宛先（`origin/<base>`）の `.claude-harness/linux-ci.json`（`{"enabled": 真偽, "workflow": "<名前かファイル名>", "paths": [...], "diff_patterns": [...], "diff_patterns_non_test": [...], "timeout_minutes": 1 以上の数}`。どれも省略可。書いたキーが既定を置き換える。`[]` でその規則だけを外せ、`enabled: false` で起動しない。`timeout_minutes` は整数に切り捨て、60 を超える値は 60 にする。宣言で短くはできるが、既定より長くはできない）。宣言は宛先から読むので、実装した子が同じ PR の中で宣言を書き換えても、その PR の判定は変わらない（品質ゲートの宣言と同じ）。宣言を変える PR は、宣言ファイル自身の変更として（`paths` を上書きしていても）当たるので、Linux の CI が回る。そのときは `declaration_changed: true` と `detail` に残す（成功しても、完了の検証は「宣言の変更を含む。人に確かめる」として判断できないにする）。名前の変更も、変更前の名前の削除として見る（宣言ファイルを別の名前へ移す PR も当たる）。宛先の宣言が `enabled: false` なら、宣言を変える PR も回らない（宣言を外す PR を入れる前に、人が確かめる）。宣言が宣言の形でないときは、既定の規則で続け、`detail` に書く。ワークスペースが別の規則にしたいときは、フローの定義ごと置き換える。
- **起動と待ち**: 当たったときは、まず起動できるかを見る。宣言が `enabled: false` なら `disabled`、宛先に起動対象のワークフロー（名前かファイル名が `workflow` に一致するもの）の `workflow_dispatch` が無ければ `skipped_no_ci`（どちらも `needed: true` のまま。Linux では確かめていない）。起動できるときは、PR の先頭（`publish` の `head_sha`）に対する `workflow_dispatch` の run のうちいちばん新しいものが進行中か success で既にあればそれを使い、無ければ `gh workflow run <workflow> --ref <作業ブランチ>` で起動して、新しい run を探す。失敗・取り消し等の run は使い回さない（不安定な失敗を、同じ先頭で拾い直し続けて `rework` を使い切らないため）。同じ先頭で先に落ちた run があったことは、`passed` の `detail` に残す。`gh run list` は 1 回だけ読み直す。起動した run の先頭が PR の先頭でなければ（起動の間に PR の先頭が動いた）別のコミットの結果は使わず `unverified`。run が終わるまで待つ（上限は `timeout_minutes`、既定 60 分、最大 60 分。上限は、このステップの開始からの経過で数えるので、判定・起動・run の探索の時間も含む。ステップの時間切れは 75 分。CI は 30〜40 分かかる）。起動できるかの判定では、ワークフローのコメントの行の `workflow_dispatch` は数えない。
- **PR が `.github/workflows/` を変えているとき**: 起動した run は、宛先の定義ではなく PR が変えたワークフローの定義で走る。`workflow_changed: true` と `detail` に残す（`passed` のままだが、完了の検証は成功の根拠にしない。問いは「Linux 未確認のまま入れるか」）。
- **結果**（`outcome`）: `not_needed`（当たらない）・`disabled`・`skipped_no_ci`・`passed`（success）・`failed`（failure。失敗ログの末尾を `failure_log_excerpt` に載せ、`fix` へ渡す。上限は `rework`。尽きたら `linux_ci_red` で失敗）・`failed_no_log`（failure だが失敗ログが空。直す入力が無いので `fix` へは送らず、記録を残してレビュー待ちへ。完了の検証は判断できないにして、問いを「Linux の CI が落ちたが、ログが取れない。このまま入れるか、回し直すか」にする。差し戻しても、`head-check` が同じ版を確かめ済みとして `linux-ci` を通らないので、差し戻しでは直らない）・`unverified`（Linux 未確認: 起動できない・結果が取れない・待ちきれない・success でも failure でもない終わり方〔取り消し・`startup_failure` など〕・先頭が動いた・判定できない）。`unverified`・`disabled`・`skipped_no_ci` は実行を失敗にせず、記録を残してレビュー待ちへ進み、入れるかは人が決める。画面は、このステップの結果を日本語の札（「Linux 未確認」など）で出す。
- **記録**: 契約の出力の任意の欄 `linux_ci`（`outcome`・`commit_sha`・`run_url`・`conclusion`・`workflow`・`workflow_changed`・`declaration_changed`・`needed`・`detail`・`attempt`）に、このステップが最後に出力を返した実行の記録を写す（`quality_gate` と同じ作り。`contract.go`・`contract_linux_ci.go`）。core は `contract_run.linux_ci`（ストアの版 57）へ残し、完了の検証（J5）の入力の「照合の結果」に、検証する PR の head と突き合わせて載せる。J5 は、`failed` を「満たしていない」、確かめていないもの（`unverified`・`skipped_no_ci`・PR が変えたワークフローで走った成功・別の版）を「判断できない」（問いは「Linux 未確認のまま入れるか」）、`failed_no_log` と宣言の変更を含むもの（どの結果でも）も「判断できない」（問いはそれぞれ上のとおり）として読む。
- **上書き**: 経路の付け替え（`overridable`）は足さない。外すには、宛先の宣言を `enabled: false` にする。

### 取り込みで動いた先頭の CI を、フローが起動する（flywheel#1915）

> **S1（`docs/features/ci-wait-once-before-main.md`）以降、組み込みの実装のフロー 4 つ（`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`）は、`land-ci`・`sync-ci` のステップを持たない。** 取り込んだ先頭を push した道（`land-push` の `pushed`）と `publish` の後は、決めるステップ `ci-decide`（`scripts/ci-wait-decide.sh`）を通る。待つ作業は `ci → ci-head → linux-ci → review`（`ci-head`〔`scripts/ci-head.sh`〕は、`linux-ci` に渡す先頭を作業ツリーの HEAD から読む。`publish` の `head_sha` が、取り込みの push の後で古いため）、待たない作業は `review` へ直接進む。判定は、(a) 同じ実行で最後に終わった `linux-ci` の先頭から、衝突の無い取り込みだけで動いた先頭（`scripts/merge-only-check.sh`。前の結果が `failed`・`unverified`・`failed_no_log`・`skipped_no_ci` のとき・記録が無いとき・見分けられないときは待つ）なら待たない、(b) 課題の統合先（`uses_integration` が真）でなければ待つ、(c) 統合先なら宣言を読み（`pr-check.json` の `where: ci`・`ci.json` の `after-merge` でない `trigger`・読めない宣言なら待つ）、無ければ待たない。スクリプトの時間切れ・誤り・型に合わない出力は `ci`（待つ側）へ進む。待たなかった理由は `ci-decide` の出力の `detail` に残る。スクリプト `land-ci.sh` は、複製したフローのために残す（以下は、複製したフローと `impl-minimal`・reflect 系が持つ `land-ci`・`sync-ci` の説明）。

入れる操作（`land`）が「宛先より遅れている」を返すと、フローは宛先を取り込んで push し（`land-sync`・`land-push`。取り込みで中身が変わった〔`synced`〕ときは、`quality` を通して `publish` が push し、`ci`・`linux-ci` を経て、`sync-ci` が同じ規則で CI を起動する。下の「取り込みで中身が変わった道」）、PR の先頭が動く。flywheel の core は、取り込みだけで動いた新しい先頭を検証した中身として、そのチェックを読む。新しい先頭のチェックが 0 件か未完了でも、取り込む前の先頭のチェックがすべて通っているか、もともと 0 件なら待たずに進む（取り込む前の先頭のチェックが未完了か読めないときは待つ。ただし統合先へ入れる作業は、新しい先頭のチェックが未完了なら、その終わりを待たずに進む。`docs/features/ci-wait-once-before-main.md`）。取り込む前の先頭のチェックが通っていなかった（失敗していた）ときは、宛先によらず、新しい先頭のチェックが始まって終わるのを待つ。CI が手動の起動（`workflow_dispatch`）でしか走らないリポジトリ（このリポジトリを含む）では、新しい先頭のチェックは誰かが起動するまで始まらず、タスクが黙って止まっていた（実例は 7 時間）。7 本の ticket 系フロー（上の 6 本と `ticket-v2`）に、同じ形のステップ `land-ci`（`scripts/land-ci.sh`・出力の型は `schemas/land-ci.json`）を足し、フローが新しい先頭の CI を起動する。

- **入口**: `land-push` の `pushed` だけが `land-ci` を通る。`unchanged`（先頭が動いていない）は、これまでどおりレビュー待ちへ戻る。`land-ci` は、どの結果でも、`land-push` の取り込みの説明を添えてレビュー待ちへ戻る（実行を失敗にしない。ほかの待ちへ移らない）。スクリプトの結果だけでなく、予約の結果（時間切れ `step_timeout`・0 以外の終了 `step_error`・型に合わない出力 `invalid_output`）も同じ行き先にしてある（push まで済んだ実行を失敗で終えると、core は検証した中身を消してタスクを進行中へ戻すので、失うものが大きい）。
- **起動する条件**: 取り込む前の先頭（`land` の `head_sha`）に、作業ブランチで手動で起動した run（`gh run list --workflow <workflow> --branch <作業ブランチ> --event workflow_dispatch`。`linux-ci` が起動したもの・人が起動したもの。結論は問わない）が 1 件でもあれば、取り込みの後の先頭（`land-push` の `head_sha`）でも `gh workflow run <workflow> --ref <作業ブランチ>` で起動する。無ければ起動しない（`not_needed`）。`linux-ci` の「Linux で壊れうる変更か」の規則は使わない。起動するかは、前の先頭に手動で起動した run があったかだけで決める。core が新しい先頭のチェックを待つのは、前の先頭のチェックが失敗していたとき（規則に当たらない変更でも、人が前の先頭で起動した CI が失敗していれば当たる）で、そのとき誰も起動しないと待ちが解けないため。前の先頭のチェックがすべて通っているか、もともと 0 件なら、core は新しい先頭のチェックを待たずに進む（前の先頭のチェックが未完了か読めないときの扱いは上の段落）。前の先頭の結論は問わずに起動するので、待ちを解くのに要らない起動もありうる。取り込みの後の先頭の run が、進行中か成功で既にあれば起動し直さない（`started`・`reused: true`）。
- **取り込みで中身が変わった道（synced）でも起動する（flywheel#1995）**: `land-sync`（`synced`）・`land-sync-resolved` から入った道は `land-push` を通らず、`check-route`・`quality` → `publish` → `ci` → `linux-ci` を経てレビュー待ちへ戻る。ここで新しい先頭の CI を誰も起動しないと、core が新しい先頭のチェックを待ち続け、10 分後に保留になっていた（`linux-ci` は「Linux で壊れうる変更か」の規則に当たらなければ `not_needed`。flywheel の CI の宣言は `after-merge` なので `ci` は `skipped`）。9 本の ticket 系フローすべてに、`linux-ci`（`ticket-minimal` は `ci`）とレビュー待ちの間のステップ `sync-ci`（`run: land-ci`・`from_merge: "true"`）を足し、これらの結果はいったん `sync-ci` を通ってレビュー待ちへ戻る。取り込みの印を辺の `with` で `quality` 〜 `linux-ci` の全部へ運ぶ代わりに、スクリプトが先頭の形で判定する: `--from_merge true --published <publish の結果>` は、`publish` が更新（`updated`）のときだけ動く（最初の `publish`〔`opened`〕では起動しない）。先頭の祖先のコミットで手動の run があるもののうち、いちばん近いものを取り込む前の先頭（`--prev`）にし、そこから先頭までの第 1 親の鎖に、宛先を取り込んだマージのコミット（第 2 親が `origin/<宛先>` に含まれる）があるときだけ、上の規則で起動する（取り込みの後に `fix` のコミットが増えていても起動する）。鎖にマージが無い・祖先に手動の run が無いときは `not_needed`。新しい先頭に run が既にあれば（`linux-ci` が起動して失敗した run を含む）、この道では起動し直さない（`not_needed`）。`sync-ci` の結果も待たず、どの結果でもレビュー待ちへ戻り、契約の出力の `linux_ci` には写さない。当時の限界: `land-sync-resolved` を持つ `ticket-light-v2` の衝突解消の道は、`land-sync-resolved` が `head_moved` で終わる既存の挙動があり、`sync-ci` に届かなかった。その後 `land-sync-resolved` が `synced` を返して `quality` → `publish` → `ci` → `linux-ci` → `sync-ci` に届くようになった（S1 より前。`internal/flow/engine/sync_land_builtin_test.go` が確かめる）。S1 以降の組み込みの 4 つの定義に `sync-ci` は無く、`publish` → `ci-decide` を通る（上の S1 の注記）。`sync-ci` が残るのは複製したフローなど。重い実装の `merge-sync-resolved` も同じ。起動されなかったときは、取り込む前の先頭のチェックが失敗していた場合に限り、core の保留（10 分）が最後の手になる。
- **待たない**: 起動した run が現れるのを確かめたら（`gh run list` を読み直す。上限は `linux-ci` と同じ 180 秒）、結果を待たずに `started` で返す。待つかどうかは core が決める（失敗なら止める。取り込みだけで動いた先頭は、取り込む前の中身のチェックを根拠に、新しい先頭のチェックの終わりを待たずに進む。`land` も未完了だけでは `blocked` を返さず、未完了だったチェックの名前を詳細に残す）。このステップは `land` から始まるラウンドの中で走るので、長く待たない（ステップの時間切れは 5 分。`gh`・`git fetch` の呼び出しごとの上限はスクリプトに置かず、止まったときはこの時間切れで止めてレビュー待ちへ戻る）。
- **宣言**: `workflow` の名前と `enabled` は、`linux-ci` と同じ宛先の宣言（`.claude-harness/linux-ci.json`）から読む。`enabled: false` なら起動しない（`disabled`）。ワークフローの名前が `-` で始まる宣言は、宣言の形でないものとして使わない（既定のまま。`gh workflow run` の引数として読まれないように）。作業ツリーのブランチが宛先と同じときは、起動しない（`unverified`）。
- **結果**（`outcome`）: `started`・`not_needed`・`disabled`・`unverified`（起動できない・run の一覧が読めない・起動した run が見つからない・起動の間に先頭が動いた）。契約の出力の `linux_ci` には写さない（`linux-ci` の記録だけを写す。取り込みだけで動いた先頭は、完了の検証をやり直さない）。
- **起動されなかったとき**: `unverified`・`disabled` のときや、手動で起動する別のワークフロー・外の仕組みが付けるチェックのように、このステップが起動しないチェックが前の先頭にあったときは、新しい先頭のチェックは始まらない。取り込む前の先頭のチェックが通っていなかった（失敗していた）場合に限り、core は 10 分待っても 0 件のままなら、理由と選択肢（チェックを確かめ直す・チェック無しで進める）つきの保留にする（`docs/features/core-redesign.md`）。
- **ワークスペースの定義**: システムのフローを写したワークスペースの定義は、自動では変わらない。`land-ci` ステップ（`run: land-ci`・`output: schemas/land-ci.json`）と、`land-push.pushed` の行き先の変更を足す。足さなくても、core の保留で気づける。

### main へ上げる側でも、取り込みで動いた先頭の CI を、フローが起動する（flywheel#1922）

既定ブランチへ上げるとき（反映の操作の実行）も、同じ形で止まっていた。入れる操作（`land`）が「宛先より遅れている」を返すと、フローは既定ブランチを取り込んで push し、PR の先頭が動く。core は、承認した先頭にチェックがあったのに新しい先頭に 1 件も無いとき、承認した先頭のチェックがすべて通っているなら待たずに進み、未完了か読めないなら「入れてよい」を返さずに待つ（`waiting_checks`）。通っていなかったときだけ、始まるのを待つ。

- **ticket 系のフロー**（統合先を使わない課題のタスクの PR を、既定ブランチへ入れる道）は、上の節の `land-ci` がそのまま当たる（`land-push` の後に通るステップは、宛先が統合ブランチでも既定ブランチでも同じ）。
- **reflect 系の 2 本のフロー**（`reflect`・`reflect-codex`）に、同じステップ `land-ci`（同じスクリプト・同じ出力の型）を足した（**S1〔`docs/features/ci-wait-once-before-main.md`〕以降、組み込みのこの 2 本は `land-ci` を持たない。`land-push` の `pushed` も昇格前の検査へ直接進み、新しい先頭の CI は、下の節「main に入れる前の Linux の CI」の `ci-route` 以降が扱う。スクリプト `land-ci.sh` は複製したフローのために残す。以下は、複製したフローが持つ `land-ci` の説明）**。`land-push` の `pushed` だけが `land-ci` を通り、どの結果でも、取り込みの説明を添えて昇格前の検査（`promotion-gate`）へ進む（`unchanged` は、これまでどおり昇格前の検査へ直接進む）。CI を先に起動してから昇格前の検査を回すので、2 つは並んで進む。
- **起動する先**: reflect 系は作業ツリーをブランチの上に置かない（detached）ので、`scripts/land-ci.sh` に、起動する先を受け取る引数 `--branch` を足し、受けた PR のブランチ（`adopt` の `branch`）を渡す。省いたときは、作業ツリーのいまのブランチ（ticket 系。これまでどおり）。起動する条件・待たないこと・宣言・結果は、上の節と同じ。
- **起動されなかったとき**: core は、承認した先頭か、コンフリクトの解消の確かめを通した先頭のチェックが通っていなかった場合などの、新しい先頭のチェックを待つとき（条件は `docs/features/core-redesign.md` の「反映の段」）に限り、新しい先頭を見て待ち始めてから 10 分たっても 0 件のままなら、反映の承認を保ったまま、反映の試行の記録の詳細と状態の表示（「最後の試行」）で、チェックが始まっていないことを知らせ、サイクルの回りの終わりの数えでチェック待ちに数えない（`docs/features/core-redesign.md` の「反映の段」）。完了の課題は保留にできないので、統合先へ入れる側の保留とは形が違う。
- **ワークスペースの定義**: システムの `reflect` を写したワークスペースの定義は、自動では変わらない。`land-ci` ステップ（`with` に `branch: $steps.adopt.branch` を足したもの）と、`land-push.pushed` の行き先の変更を足す。足さなくても、core の知らせで気づける。

### 昇格前の検査の記録を、課題の単位の確かめへ渡す（flywheel#1766）

契約の出力の任意の欄 `promotion_gate`（`result`・`commit_sha`〔検査のステップの `verified_ref`〕・`detail`・`attempt`）に、`promotion-gate` が最後に出力を返した実行の記録を写す（`contract.go`・`contract_promotion_gate.go`。フローの定義は変えていない）。core は `contract_run.promotion_gate`（ストアの版 65）へ残し、完了の検証（J5）の課題の単位の確かめで、PR の head と突き合わせて区画「昇格前の検査の記録」に載せる。head で通った記録が無い間は、J5 を起動せず保留も立てない。その間だけ、検証中の課題のレビュー待ちの上げる依頼を読み直す（新しい記録と、依頼の終わりを受け取るため）。`reflect` はレビュー待ちの間に外から動いた head を検査し直さないので、その場合は上げる依頼の実行を取り消すと、これまでどおりの終わりの扱い（保留 → 回答 → 始め直し）になる。

### 昇格前の検査が落ちたときの待ちと直すステップ（flywheel#1952）

`reflect`・`reflect-codex` の `promotion-gate` が落ちたとき（`fail`）は、実行を `promotion_gate_red` で失敗にせず、答える者を問わない待ち `promotion-failed`（`inputs: [fix, rerun, abort]`。ticket 系の `quality-failed` と同じ形）で止める。待ちの詳細に、検査の落ちた出力の末尾（4000 バイトまで）を載せる。そのために `scripts/promotion-gate.sh` の出力と `schemas/promotion-gate.json` に任意の欄 `failure_excerpt`（落ちたとき以外は空文字）を足した（既存の必須欄は変えない。契約の `promotion_gate` の欄も変えない）。

- `fix`: 落ちた出力を付けて、直すステップ `promotion-fix`（`llm`。指示文 `prompts/promotion-fix.md`・型 `schemas/promotion-fix-result.json`。2 本で同じ指示文。予算 4 USD・30 分）へ回す。統合ブランチの作業ツリー（detached）で原因を直してコミットし、push はしない。直したら `promotion-gate` をもう一度回す。上限 `promotion_fix`（2）。尽きたら `promotion_gate_red` で失敗。
- `rerun`: `promotion-gate` だけを回し直す（コミットは変えない）。上限 `promotion_rerun`（2）。尽きたら `promotion_gate_rerun_exhausted` で失敗。
- `abort`・直すステップの失敗: これまでと同じ `promotion_gate_red` で失敗。
- 上限はどちらも 1 回の実行の累計（レビュー待ちの前の検査と、`land` の後の取り込みの後の検査〔`land-push` → `promotion-gate`〕を合わせて数える）。`land` の後の道で落ちたときも同じ待ちへ入る。
- **push の順序**: 最初の検査（`push` → `promotion-gate`）は変えない。検査が通ったら新しいステップ `promotion-push`（`pull-request` の `push`）を通って `ci-route` へ進む（統合ブランチの名前を受けた依頼は `merge-only`・`linux-ci` を経てレビュー待ちへ、PR の URL を受けた依頼だけがそのままレビュー待ちへ進む。下の「main に入れる前の Linux の CI」の節）。最初の道では、すでに push 済みなので `unchanged` で `ci-route` へ進む。直した後の道では、検査が通った先頭だけをここで初めて push する（通らない先頭は push しない）。拒まれたとき・届かないときは、`push` と同じ失敗（`push_rejected`・`push_failed`）。`land` が読む `verified_ref` と契約の `promotion_gate` の記録は、最後に検査が通った先頭（直したコミットを含む）になる。
- 直すステップの push の歯止め: 指示文の「push しない」に加え、engine が `promotion-fix` の `claude` に `git push` を拒否する指定（`Bash(git push)`・`Bash(git push *)`）を渡す（`engine/deny.go` の `mustNotPush`）。`reflect-codex`（Codex のステップ）の柵のフックにも同じ規則を `--deny-push` で渡す（`engine/fence.go`・`__codex-fence --deny-push`）。検査していない先頭が origin に届くのを防ぐ。判定はステップ名 `promotion-fix` で行うので、名前を変えると外れる（同梱の定義にこの名前のステップがあることは `assets/promotion_wait_test.go` が確かめる）。
- 仕様への指摘（この PR で直していないこと）:
  - `land` の後の道（`land-push` → `promotion-gate`）で落ちて入る待ち `promotion-failed` は、フローの中では fix・rerun・abort を受けるが、core の反映の依頼の読み取り（`internal/core/release_contract.go` の `ra.Kind != contractRequestedKindReview || !hasOption(ra.Options, contractChoiceLand)`）が、`land` の選択肢を持たない待ちを `unsupported` として実行を取り消す（分類は `ExecutionClassCancel`）。この道では fix・rerun に届かず、従来の `promotion_gate_red`（保留 → 回答 → 始め直し）とも終わり方が変わる（実行の取り消し）。この道の待ちを core が答える待ちとして扱うには core の変更が要る（課題の状態・実行の選び方に触れるので、この PR の範囲を超える）。→ 後の区切りで解消した: core は、完了の課題の承認済みの反映の操作に結び付いた上げる依頼が、`fix`・`rerun` を選べる待ちに居るとき、実行を取り消さず、操作の問い（表 `operation_question`。`docs/features/core-redesign.md` の「検査の失敗の待ちと、操作の問い」）として出し、`flywheel answer <OP-ID> --option fix|rerun|abort` の回答を `flow resume`（選択と `--note`）で返す。レビュー待ちの前の検査（検査中の課題の実行を `pollOne` が読む道）の待ちには、この問題は無い。
  - （S1 より前の記述。S1 以降は、直した後の道は `promotion-push` → `ci-route` 以降を通り、前の先頭から衝突の無い取り込みだけではないので `linux-ci` を回す）直した後の道（`promotion-fix` → `promotion-gate` → `promotion-push` → `review`）は、`land-ci`（取り込みの先頭の CI の手動起動。`land-push` の先頭専用）を通らない。CI が手動の起動（`workflow_dispatch`）でしか走らないリポジトリで、`land` の後の道の直しを push したときは、新しい先頭の CI を人が起動するまで、core が入れずに待つ（直しのコミットを含む先頭は、衝突の無い取り込みだけで動いた先頭ではないので、取り込む前の中身のチェックを根拠に待たずに進める扱いは受けない）。
- フロー全体の `budget_usd` は 10 から 20 へ上げた（直すステップを 2 回まで動かすため）。
- 足さないもの: 検査の時間切れ・結果を返さずに止まったとき（`step_timeout`・`step_error`）の待ち。PR の URL を受けた道の `quality` への直す道。
- ワークスペースの定義: システムの `reflect` を写した定義は自動では変わらない。`promotion-gate` の `fail`・`pass` の行き先の変更と、ステップ `promotion-failed`・`promotion-fix`・`promotion-push`・`limits` の `promotion_fix`・`promotion_rerun` を足す。

### 上げる途中の直しへ、オーナーの回答・添え書きを渡す・失敗の理由を返す（`docs/features/resume-after-promotion-stop.md` S1 の、フローの受け口）

`reflect`・`reflect-codex`（`merge-to-default` の 2 本）の直すステップへ、人の文を渡す口と、失敗で終わった理由を core へ返す口を足した。回数の上限（`promotion_fix` 2・`promotion_rerun` 2・`linux_ci_rerun` 2・`sync_resolve` 3）と、数える場所（実行の記録）は変えない。

- **`owner_note`（入力。省略できる）**: 上げ直すときに core が渡す、この課題の上げる途中の問いとオーナーの回答の組（古い順）。`sync-resolve`・`land-sync-resolve`・`promotion-fix` の `with.owner_note` へ渡る。省略したときは `with` にキーごと無く（任意の入力は渡さない）、いまと同じに動く。改行・引用符・長い文も、`--input` の値が引数の配列で渡るのでシェルを通らず、壊れない。指示文（`sync-resolve.md`・`promotion-fix.md`）は、これを「オーナーの指示」の区画として読む。回答があっても、試験を消す・飛ばす、検査を弱める、push する、範囲の外を変えることはしない。決められない点が残れば `failure` を返し、残った点を書く。`sync-resolve.md` は実装のフローも使う共通の指示文で、`owner_note` が無ければ振る舞いは変わらない（固定の値は `assets/ticket_light_v2_skip_ci_test.go` と `assets/SHA256SUMS`）。
- **`note`・`note_source`（`promotion-failed`・`linux-ci-failed` の `fix` → `promotion-fix`）**: `fix` は `note: optional` で、待ちの「直す」に添えた文（`$gate.note`。無ければ空文字）と、それを答えた経路（`$gate.channel`）を `promotion-fix` の `note`・`note_source` へ渡す（形は実装のフローの `quality-failed` の `fix` と同じ。`promotion-fix` へ入る道はこの 2 つだけ）。経路は `tty`（端末で本人確認した答え。この 2 つの待ちは `decider: any` なので、`flow approve` は端末の待ちではないとして断る）・`owner-hold`（flywheel の保留へのオーナーの回答）・`supervisor`（スーパーバイザーの答え）・`non-tty`（そのほか）のどれか。`flow resume` の経路の記録（`gate_resolved.channel`）は常に `non-tty` のままだが、呼び出し元（core）が、保留への回答の記録（`answered_by`・`answered_channel`・`answered_verification`）に基づいて `flow resume --answered-by owner-hold|supervisor` を渡すと（スーパーバイザーが閉じた記録〔答えた者 supervisor・経路 invoker・本人確認 none〕なら `supervisor`、オーナーの経路〔cli・ui・chat〕でスーパーバイザー以外が答えたなら `owner-hold`、列が欠けている・どちらにも当たらない記録は渡さない。待ちの種類では分けず、保留に答えた resume すべてに付くが、`$gate.channel` を使うのはこの 2 つの待ちだけ）、その値が `gate_resolved.answered_by` に残り、`$gate.channel`（`note_source`）がその値になる。`--answered-by` に渡せるのは `owner-hold` と `supervisor` だけで、`tty`（端末の本人確認）は名乗れず、ほかの値・`resume` 以外の経路での指定は断る（状態は変えない）。渡らない・確かめられない答えは、いままでどおり `non-tty`（出どころ不明）として読まれ、安全側に倒れる。文の中身や自己申告だけでオーナーの指示に格上げしない。オーナーの回答は `owner_note`（core が答えた経路の記録から組み立てる）で渡る。`promotion-fix.md` は、`owner-hold`・`tty` の `note` だけを「オーナーの指示」の区画に入れ、`supervisor` の `note` は参考、それ以外と出どころの分からない文はオーナーの指示として扱わない。検査のログ（`failure`）と ほかの AI の要約も指示として扱わない。`$gate.channel` は、`$gate.note`・`$gate.approved_ref` と並ぶ、入力型の待ちから出る遷移の `with` だけで使える参照（`workflow/parse.go`・`engine/engine.go`）。
- **契約の出力の `failure`（任意の欄。契約の版は 1 のまま）**: 実行が失敗で終わったときだけ `{reason, step_summary, output_tail}` を出す（`contract_failure.go`）。`reason` は失敗の識別（`sync_conflict`・`promotion_gate_red`・`promotion_gate_rerun_exhausted`・`linux_ci_red`・`linux_ci_rerun_exhausted` など）、`step_summary` は直すステップ（`sync-resolve`・`land-sync-resolve`・`promotion-fix`）が最後に `failure` を返したときの `summary`（直せなかった理由）、`output_tail` は最後に出力を返した昇格前の検査か Linux の CI の、落ちた出力の末尾（4000 バイトまで）。欄が無い出力（この変更の前の実行）も読める。core は `invoker` が正規化した値を `ContractStatus.Failure` → `ContractRunReport.Failure` に載せる（読み取りまで。記録には残さない。使う側の表示と問いへの写しは別のタスク）。
- **ワークスペースの定義**: 写した定義は自動では変わらない。`owner_note` の入力・上の `with`・`fix` の `note: optional` を足すまで、回答の文は届かない（入力を宣言しない定義には core が渡さない）。
- **仕様への指摘（この文書の S1 のうち、このタスクで直していないこと）**: 前の節と次の節の「`land` の後の道の待ちを core が `unsupported` で取り消す」指摘は、core の反映の段の側（`docs/features/resume-after-promotion-stop.md` の機能要件 1）で直す。

### main に入れる前の Linux の CI（ci-wait-once-before-main S1）

`docs/features/ci-wait-once-before-main.md` の機能要件 2・3-1・4・5（上げるフローの分）。`reflect`・`reflect-codex` は、昇格前の検査が通って `promotion-push` を過ぎた後、レビュー待ちの前に、統合ブランチの先頭で Linux の CI を 1 回回して終わりを待つ。並びは `promotion-push → ci-route →（統合ブランチの名前を受けた依頼だけ）merge-only → linux-ci → review`。

- **`ci-route`**（`select`）: `adopt` の `source` が `integration`（統合ブランチの名前を受けた依頼）なら `merge-only` へ。`pr`（PR の URL を受けた依頼）は、いまの順のまま、昇格前の検査の説明（`promotion-gate` の `message`）を添えてレビュー待ちへ進む（`linux-ci` を通らない）。
- **`merge-only`**（`command`。`scripts/merge-only-check.sh`。実装のフローの `ci-decide` と同じ判定。git だけ）: 同じ実行で最後に終わった `linux-ci` の先頭から、衝突の無い取り込みだけで動いた先頭（前の結果が `failed`・`unverified`・`failed_no_log`・`skipped_no_ci` でない）なら、`linux-ci` を通らずレビュー待ちへ。取り込み以外・見分けられない・時間切れ・誤り・型に合わない出力は `linux-ci` へ。渡す `head` は `promotion-push` の `head_sha`（必ず成功したステップの出力）。
- **`linux-ci`**（`command`。`scripts/linux-ci.sh --branch <統合ブランチ>`。時間の上限 75 分。実装のフローと同じ）: 渡す先頭は `promotion-push` の後の先頭、`base` は既定ブランチ、`branch` は統合ブランチ（作業ツリーが detached でも起動する先を決めるため、`linux-ci.sh` に任意の引数 `--branch` を足した。渡さない呼び出しの結果は変わらない）。差分は累積（`origin/<既定ブランチ>...<先頭>`）。規則・workflow・無効の宣言は宛先の `.claude-harness/linux-ci.json` を読み、実装のフローと同じに効く。上げる PR の先頭で進行中か成功の run があれば使い回す。`not_needed`・`disabled`・`skipped_no_ci`・`passed`・`unverified`・`failed_no_log` はレビュー待ちへ（記録は契約の `linux_ci` に出る）。`failed` は機械で回し直さず、待ち `linux-ci-failed` へ。
- **`linux-ci-failed`**（答える者を問わない待ち。`decider: any`・`run_record_basis: true`・`inputs: [fix, rerun, abort]`。`owner_text` は `promotion-failed` と同じ形）: 待ちの詳細に run の URL と失敗したログの末尾（`failure_log_excerpt`）を載せる。`fix` は失敗したログを付けて既存の `promotion-fix` へ（上限は `promotion_fix` の 2 回。昇格前の検査の直しと合計）。直した後は `promotion-gate → promotion-push → ci-route →…→ linux-ci`（直したコミットを含むので `merge-only` は `linux-ci` へ回す）。`rerun` は `linux-ci` を回し直す（新しい上限 `linux_ci_rerun`、2 回。落ちた run を使い回さず新しく起動する）。上限が尽きた後の `fix` と `abort` は `linux_ci_red`、`rerun` は `linux_ci_rerun_exhausted` で、main へ入れずに失敗で終わる。
- **`land-ci` を外した**: 2 本の定義から `land-ci` のステップを外し、`land-push` の `pushed` は取り込みの説明を添えて `promotion-gate` へ進む。取り込みの後は、昇格前の検査 → `promotion-push` → `ci-route` → `merge-only` を通り、衝突の無い取り込みだけなら `linux-ci` を回さずレビュー待ちへ、そうでなければ `linux-ci` を 1 回回す。スクリプト `land-ci.sh` と型 `land-ci.json` は、複製したフロー（`ticket` 系など）のために残す。変更前の `reflect` を複製した定義は、書き換えずに読み込め、`land-ci` を変更前と同じ順に通る（`assets/testdata/prior-builtin/`）。
- **課題の単位の確かめ**: core の完了の検証（J5）は、課題の単位の確かめで、上げる依頼（契約の実行の種類 `reflect`）の最後の 1 件の `linux_ci` も、タスクの検証と同じ規則で読む（`internal/core/judgment_j5_linux_ci.go`。PR の URL を受けた依頼は `linux-ci` のステップが無いので何も足さない）。昇格前の検査の記録を待つ仕組み（`judgment_j5_promotion_gate.go`）は、検査の後に続く Linux の CI の待ち（実行は動いている・`linux-ci-failed` の待ちは `answer`）を「届かない」と取り違えない（`judgment_j5_promotion_gate_test.go` の試験で確かめた。変更は要らなかった）。スーパーバイザーの指示文（`sv.md`）は、`linux-ci-failed` を実行の記録を根拠に答える待ちに足した。
- **仕様への指摘（この PR で直していないこと）**: `linux-ci-failed` の待ちは、`promotion-failed` と同じく、「入れてよい」を返した後（`land` の後の道）に入っても core の反映の依頼の読み取りが `land` の選択肢を持たない待ちとして実行を取り消す（上の節の指摘と同じ。S2 の範囲）。
- ワークスペースの定義: システムの `reflect` を写した定義は自動では変わらない。写した定義は `land-ci` を通り続け、Linux の CI のステップは持たない。

### 品質ゲートが落ちた・時間切れになったとき、実行を失敗で終わらせず、待ちで止める（flywheel#1901）

対象は、標準のフロー 6 本（`ticket`・`ticket-codex`・`ticket-codex-claude-review`・`ticket-light`・`ticket-light-codex`・`ticket-light-codex-claude-review`）と、新しい並びの標準（`ticket-v2`）の品質ゲートのステップ（`quality`）。

- **落ちた（`fail`）**: 直すステップ（`fix`）へすぐには送らず、待ち `quality-failed`（答える者は問わない）で止まる。落ちた出力の末尾は、待ちの詳細に載る。答えは 3 つ。
  - `fix`: 落ちた出力を付けて、直すステップへ回す（いままでの動き。差し戻しの上限 `rework` で数える）。回答に添えた文（`--note`。任意）は、落ちた出力とともに直すステップの入力 `note` になり、指示文が読む（flywheel#1954）。直すステップへ入るほかの道は、空文字の `note` を渡す。
  - `rerun`: 品質ゲートだけを回し直す（前のステップは通り直さない）。
  - `abort`: 実行を失敗（`quality_gate_red`）で終える。
  - 文を受け取らない選択肢（`rerun`・`abort`）に `--note` が付いても、断らずに選択肢を受け付ける。`flow resume` の契約の出力に `note_delivered`（添え書きが付いた resume だけ。選んだ入力の遷移が `$gate.note` を渡すなら true、渡さないなら false）を出し、flywheel の core は false のとき文を作業ログ（保留の `answer_note_undelivered`）に残して、課題の表示のその保留の行に「作業者へ届いていない」と出す。
  - 契約の `requested_action` に、入力型の関門の待ちの選択肢のうち、選ぶと添え書きが次のステップへ渡るもの（`note_options`。`options` の部分集合。省略できる欄で、1 つも無い・定義を読めない待ちでは出さない）を出す。flywheel の core は、反映の操作の問いで、`fix` が入っていない待ちには文つきの「直す」を答えさせない（`note_delivered` と同じ判定: `engine.PassesNote`）。
- **時間切れ（`step_timeout`）・結果を返さずに止まった（`step_error`）**: 実行を失敗で終わらせず、待ち `quality-stalled`（答える者は問わない）で止まる。答えは `rerun` と `abort`（失敗の理由は `quality_gate_stalled`）。
- **回し直しの上限**: `rerun` は、上限 `quality_rerun`（2。この unit の累計）で数える。尽きたら、実行を失敗（`quality_gate_rerun_exhausted`）で終える。人あての待ちにはしていない（品質ゲートを省く上書きで人あての待ちに届かなくなる定義は、定義の検査が通さないため）。
- **答える者**: 待ちは、ほかの「答える者は問わない」待ちと同じ道を通る。flywheel の課題から始めた実行では、スーパーバイザーが先に受けて、答えるか、オーナーへ上げる。
- **実行の記録を根拠に示せる（印 `run_record_basis: true`。`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex` の 2 つの待ち。`impl-minimal` は待ちを持たない。docs/features/review-continue.md の S3）**: 答える側は、その待ちを出した実行の記録（検査のログ `logs/quality.<回数>.stdout`・`.stderr` など）を根拠に示せる。ほかの実行の記録・作業ツリーのファイルは数えない。スーパーバイザーは、`quality-failed` では `fix`・`rerun` だけを答え、`quality-stalled` では回せば進むと読めるときだけ `rerun` を答える。`abort` は選ばずにオーナーへ上げる（core は断らず、指示文で決める）。印はゲートが開いたときに記録へ写るので、入れる前に開いた待ちには効かない。
- **品質ゲートを省く上書き**: `quality` を省くと、2 つの待ちにも届かなくなる（`skipped_steps` に 3 つ出る）。

**回し直しで何を回すか**は、機械が決まりで決める（答える者は指定できない）。`scripts/quality-gate.sh` が次のように決める。

- 宣言に `rerun`（`test` と同じ形。落ちた分・済んでいない分だけを回すコマンド）があり、この作業ツリーで前に回した品質ゲートが通らずに終わっていて（落ちた・時間切れ・途中で止まった）、そのときと `HEAD` が同じなら、`test` の代わりに `rerun` を回す。`lint`・`typecheck` は宣言のまま回す。
- `HEAD` が違う（直しが入った）・前の実行が通っていた・宣言に `rerun` が無いなら、`test` を回す。
- 前に回した `HEAD` は、git の置き場（`git rev-parse --absolute-git-dir` の下の `flywheel-quality-gate-last`）に控え、通ったら消す。作業ツリーの中には何も書かない。
- 前の結果が古くないこと・前の結果が足りないときに全部を回すことは、`rerun` のコマンドの責任。
- 記録の `mode` は、`test` を回したら `full`、`rerun` を回したら `rerun`。
- ワークスペースの品質検査（`.flywheel/quality-gates.yaml`）で回す実行には、この決まりはまだ無い（いつも全部を回す）。

厳密な 1 回は、既定ブランチへ上げる前の検査（`promotion-gate`）が担う。そこには `rerun` は効かない。

### AI のステップが時間切れになったとき、実行を失敗で終わらせず、待ちで止めて同じ会話の続きから進める（flywheel#1901）

対象は、標準のフロー 6 本と `ticket-v2` の、実装（`implement`）・セルフレビューの指摘を直す（`self-review-fix`）・レビュー対応（`respond`）。

- 時間切れ（`step_timeout`）は、待ち `implement-stalled`・`self-review-fix-stalled`・`respond-stalled`（答える者は問わない）で止まる。答えは `continue` と `abort`（失敗の理由は `implement_timeout`・`self_review_fix_timeout`・`respond_timeout`）。
- `continue` は、同じステップへ戻る。回数は上限 `step_continue`（2。この unit の累計）で数え、尽きたら実行を失敗で終える。
- **会話の引き継ぎ（エンジン）**: 待ちの解決で始まったラウンドの最初の実行が、前のラウンドの最後の実行と同じステップで、その実行が時間切れ（`step_timeout`）で終わっていたら、`session` の指定に依らず、その実行の会話を `--resume` で引き継ぐ。指示文の先頭に、続きの実行であること（済んだ作業をやり直さない）を 1 段落足す。起動していない実行（会話が無い）と、時間切れ以外の戻りには効かない。定義に依らない規則なので、ワークスペースの定義で `step_timeout` を待ちへ送って同じステップへ戻しても同じに動く。Codex のステップ（`kind: codex`）にはまだ無い。
- レビュー対応の `continue` は、添え書き（`note`）を空で渡す（待ちからの遷移では、もとの添え書きを参照できないため）。もとの添え書きは、引き継いだ会話の中に残っている。
- `ticket-v2` の実装の `continue` は、設計（`design`）を空で渡す（待ちからの遷移では、もとの設計を参照できないため。レビュー対応の添え書きと同じ扱い）。もとの設計は、引き継いだ会話の中に残っている。実装の指示文（`prompts/ticket-v2-implement.md`・`prompts/ticket-v2-implement-acceptance-only.md`）は、続きの実行では前の依頼の設計に引き続き従うよう求める。
- 直すステップ（`fix`）の時間切れは、対象にしていない（落ちた出力を、待ちからの遷移で渡し直せないため）。
- `ticket-v2` にだけある設計（`design`）と、分析（`analyze`）・E2E（`e2e`）・レビュー（`self-review`）・コミット（`commit`）の時間切れは、標準のフロー 6 本と同じく対象にしていない（時間切れは実行の失敗で終わる）。

### レビュー対応の「続けるだけ」の待ち（`review-continue`。flywheel#1862）

対象は、標準のフロー 6 本と `ticket-v2`。`respond` が `continue_only`（コミットを足さず、コード・計画・範囲を変えずに、回し直すか続ければ進む）を返すと、人あての `review-human` ではなく、答える者を問わない `review-continue`（`decider: any`・`inputs: [respond, abort]`）で止まる。

- 出力の型は `schemas/respond-result-continue.json`（`outcome` に `continue_only` を足した版）、Claude の版の指示文は `prompts/ticket-respond-continue.md`（`ticket-v2` は出力の型だけ同じで、指示文は `prompts/ticket-v2-respond.md`）。続ける待ちを足す前の `schemas/respond-result.json`・`prompts/ticket-respond.md` は、中身を変えずに残している（システムの定義からは指していない）。
- `respond` は `respond` へ戻り、添え書きは直前の `human_question`、`note_source` は `continue`。戻れるのは上限 `continue`（2。この unit の累計。`step_continue` とは別）まで。尽きたら `review-human`（detail は直前の `human_question`）で止まる。`abort` は `aborted_by_caller` で終わる。
- `needs_human`・`merge-review` の `blocked`・`merge` の `mismatch`・`blocked` は `review-human`（人あて）のまま。`review-continue` から宛先へ入れる操作（`land`・`ready`）には届かない。
- ゲートの欄 `run_record_basis: true` を持つ待ちは、契約の `requested_action` に `run_record_basis: true` を出す（偽・ゲートでない待ちでは欄を出さない）。`decider: human` のゲートと `type: observe` のゲートには書けない（定義の検査が断る）。組み込みでは `review-continue` と、実装のフロー 4 定義（`impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`）の `quality-failed`・`quality-stalled` が真、上げるフロー 2 定義（`merge-to-default`・`merge-to-default-codex`）の `linux-ci-failed` も真（ci-wait-once-before-main S1。スーパーバイザーは `fix`・`rerun` だけを答え、`abort` は選ばずオーナーへ上げる）（`ci-pending`・人あてのゲート・`review`・AI のステップの時間切れの待ちは偽）。
- ゲートの欄 `delegate_inputs`（C-162 S1）: `type: input`・`decider: human` のゲートにだけ書ける入力の名前の並び。要素は `inputs` の中にあり、`on` が `fail` で終える入力は書けない（定義の検査が断る）。契約の `requested_action.delegate_inputs` に出す。`gate_opened` の記録にも写し、`flow approve --supervisor-action <対処の記録の ID>`（チャネル `supervisor`）は、この並びにある入力だけ通す。`requested_action.gate_opened_at`（その待ちが開いた時刻）を出し、口の `--gate-opened-at` が空でなければ、いま待っている関門の開いた時刻と同じときだけ解く。解決を記録できたときは契約の最上位に `gate_resolved: true` を出す（続きの切り離しが失敗しても真で、終了コードは 0）。組み込みでは `design-deviation`（5 定義）・`implement-deviation`（`impl`・`impl-codex`）の `follow-decision`。

### 関門の説明の欄 `owner_text` と契約の `prior_answers`（`docs/features/readable-waiting-question.md` の S1 のうちフローの契約）

- **定義の欄 `owner_text`**（任意）: `type: input` の関門にだけ書ける（`observe` の関門と、関門でないステップに書いた定義は検査が断る）。形は `situation`（止まった所の文）と `options`（`inputs` の値 → `label`〔表示名〕・`effect`〔選ぶと何が起きるか〕）。書くなら `situation` と、`inputs` のすべての値の `label`・`effect` が要る。`inputs` に無い値・足りない値・空の文・改行を含む文・1 つの関門の中で重なる `label`・長さの超過（`situation` 120・`label` 30・`effect` 80。コードポイントで数える）は定義の検査が断る。上書き（overrides）を重ねた定義も同じ検査を通る。行き先（失敗で終わるか別の関門へ進むか）は定義に書かない。
- **運び方**: `question_title` と同じ道で、関門の開いた記録（`gate_opened.owner_text`）→ 契約の `requested_action.owner_text` へ運ぶ。契約の版は 1 のまま。欄の無い古い記録や型の合わない記録（`situation` が無い・型が違う等）は、欄が無いものとして読む（問いと他の欄は変えない）。予算の関門・観測の待ち・端末で解く待ちには足さない。処理の中断の関門（`interrupted`）は runtime が同じ欄を入れる（`engine.interruptedOwnerText`）。
- **`exhausted`**: `requested_action.owner_text.options.<値>.exhausted` は、選べる回数を使い切った選択肢にだけ入る。行き先は、関門の `on.<値>` の `limit`・`exhausted` と、その実行の unit が使った回数から求める。`fail`（失敗で終わる）か `gate`（別の関門へ進む）。使った回数の数えは遷移の判定と同じ `runstate.State.LimitExhausted` を共有する（同じ `limit` の名前を複数の関門・選択肢が共有しても、遷移の判定と同じ結果になる）。
- **`prior_answers`**: `requested_action.prior_answers` は `{ "<渡す値>": 回数 }`。同じ実行・同じ unit・同じ関門の `gate_resolved` を渡す値ごとに数える（監督役の答えも人の答えも区別しない。`runstate.Unit.ResolvedCounts`）。別の関門への答えは数えず、0 件なら欄を出さない。中断の関門は、同じ中断の関門への答えだけを数える。
- **組み込み**: `impl`・`impl-codex`・`impl-heavy`・`impl-heavy-codex`・`impl-minimal`・`merge-to-default`・`merge-to-default-codex` の `promotion-failed`・`quality-failed`・`quality-stalled`・`implement-stalled`・`self-review-fix-stalled`・`respond-stalled`・`ci-pending`・`review-continue` に書く（同じ名前の関門はどの定義でも同じ文）。人あての関門と予算の関門には書かない。`promotion-failed` の `question_title` は「main に入れる前の検査の失敗を直すか、やり直すか」。

### 予算の上限の関門（flywheel#1429）

llm のステップがステップの上限（claude の結果の subtype `error_max_budget_usd`）か実行全体の上限（残りが起動の最小額に満たない）に当たったら、実行を失敗にせず、組み込みのゲート `budget` で待たせる（`engine/budget.go`）。定義が `on.budget_exhausted` を書いているステップは、関門で待たせない（起動しなかったときはその遷移に従い、claude が上限に当たったときは足す前と同じ `step_error`）。`spec-draft` と `reflect` は、呼び出し元が失敗の結果を受けて扱うので、足す前のまま失敗で終える（直下の `flow` が `Engine.FailOnBudget` を立てる）。ステップの id と組み込みのゲートの名前が重ならないよう、`budget` はステップの id に使えない。

- **受け付ける値**: `raise`（`--note` はそのステップの新しい上限〔USD〕。無ければ案の額）と `abort`（理由 `budget_exhausted` で失敗）。
- **続け方**: `raise` は記録 `budget_raised` を書き、同じステップを新しいラウンドで実行する。止まった実行が会話を持っていれば `--resume` で引き継ぐ。新しい上限は、その実行の間ずっと定義の `budget_usd` の代わりになる。実行全体の上限は、累計と新しいステップの上限の和に足りない分だけ上げる。
- **案の額**: ステップの上限に当たったら、上限と使った額の大きい方の 2 倍（1 USD 単位に切り上げ）。実行全体の残りで止まったら、ステップのいまの上限（使った額が上限以上なら、使った額の 2 倍）。
- **契約**: `requested_action` は kind `answer`・decider `parent`・options `raise`・`abort` で、任意の欄 `budget`（`step`・`spent_usd`・`limit_usd`・`suggested_usd`・`run_spent_usd`・`run_limit_usd`・`step_capped`）を持つ。core は `budget` を持つ待ちを専用の問いにする（`internal/core/contract_budget_gate.go`）。
- **上限の値**: `ticket` と `ticket-light` の `commit` は 5 USD。

### 人が決める関門を解く口 `flow approve`（flywheel#1435）

人がターミナルで答える関門（`input` 型・`decider: human`）を解く口は `approve.go`。engine の approve の役で解き、本人確認の 2 通りを記録の経路で区別する。

- **ターミナル**: `flywheel flow approve [--unit <u>] --input <選んだもの> [--note <文>] <実行の識別>`。本人確認は CLI の端末の確認（標準入力が端末・制御端末を開ける・`CLAUDECODE` が無い・実行の識別の入力）で、通らなければ何も記録しない。経路は `tty`。この口は `--permission-mode` を求めないので、`start`・`resume` が受けた権限モードと委譲の子の目印を実行のフォルダの `launch.json` に残し、続きを同じ値で進める。記録の無い実行は `--permission-mode` を指定する（指定が無ければ断る）。目印の記録が無ければ実行の識別を目印にする。
- **保留へのオーナーの回答**: core が `flow approve --owner-hold <H-n> --permission-mode <値> --delegated-run <id> <実行の識別>` を契約のコマンドとして呼ぶ。入力と添え書きは引数で受けず、`internal/cli` がストアの回答を読んで渡す（回答がオーナーの経路で、関門の選択肢を選んだものに限る）。経路は `owner-hold`。解くのは人が決める関門だけで、保留を立てた時刻より後に開いた関門は解かない。次の段が添え書きを要り、回答に添え書きが無いときは、保留の ID と選んだものを書いた添え書きを入れる。解けないときは状態を変えず、理由を `summary` に入れた契約の JSON を出して 0 で終わる。
- `resume` は、どちらの関門も解かない。

### PR のステップに入る前で止める指定と、費用の上限を絞る指定（flywheel のベンチマーク評価の S1）

`flow.Start` の指定（`StartOptions`）で、写した元には無い。`flywheel flow start` の引数は `StopBeforePullRequest` が `--stop-before-pull-request`、`BudgetCapUSD` が `--budget-cap-usd <額>`（どちらもベンチマークの試行が付ける。`--budget-cap-usd` は、ベンチマークの実行の残りが定義の上限より少ないときだけ）。どちらも指定しない実行は、足す前と同じ。

- **`StopBeforePullRequest`**: 実行の順（遷移で実際に入ろうとした順。定義の並びの順ではない）で最初に種類が `pull-request` のステップに入ろうとした所で、そのステップを始めずに実行を終える。状態は `succeeded`（契約の `state` も同じ）、理由は `stopped_before_pull_request`。そこまでのステップの記録は残り、止めた `pull-request` のステップの行は無い。システムの `ticket` を `uses_integration=false` で始めると、`integration` は通らず、`commit` の後の `sync` に入ろうとした所で止まる。`pull-request` のステップに一度も入ろうとしない実行は、定義の終わりまで回る。指定は記録 `run_started` の `stop_before_pull_request` に残り、再開した実行にも効く（確かめるのは `engine.Loop` がステップを始める直前）。
- **`BudgetCapUSD`**: その実行の `limits.budget_usd` を、定義の値以下の額に絞る（0 なら定義の値）。定義の値より大きい額・正でない額・`limits.budget_usd` の無いフロー・`BudgetUSD`（下書きづくりが使う、定義より大きい額も渡せる指定）との併用は、実行を作らずに契約の `failed` を返す。始めた後に予算の上限の関門へ `raise` と答えれば、上限は上げられる。
- **`run_conditions`**: `StopBeforePullRequest` の実行だけ、契約の JSON に `{"efforts": {…}, "elapsed_ms": <n|null>, "interrupted": <bool>, "models": {…}, "plugin_version": "…", "rework_count": <n>}` を足す。解決した effort とモデルの変数、始めたときのプラグインの版（記録 `run_started` の `plugin_version`）、定義の `limits` を数える遷移を通った回数の合計。`elapsed_ms` は実行を始めてから、最後のステップが終わるか開いている関門が開くまでの時間（記録の時刻から。読めなければ null）。`interrupted` は、開いている関門が実行の中断（`interrupted`）であること。
- **remote の無いリポジトリ**: `resolve-ticket.sh` は、`--issue` が無く `--base` があり、リポジトリに remote が 1 つも無いとき、`gh` を呼ばずに `base` を既定ブランチとして扱う（ベンチマークの試行の題材のリポジトリには remote が無い）。

### 統合ブランチへ入れるステップ

- システムの `ticket` 系の 6 本は、統合ブランチ宛ての PR を 2 つのステップで入れる。`merge-review`（`llm`。指示文 `prompts/ticket-merge-review.md`・Codex の版は `prompts/codex-ticket-merge-review.md`・出力の型 `schemas/merge-review-result.json`）が入れてよいかを確かめ、確かめた PR の先頭を `reviewed_head` で返す。`merge`（`pull-request` の `land`。`forbid_default_base: true`）は、PR の先頭がそれと同じときだけ入れる。どの `llm` のステップにも `gh pr merge` の拒否が渡る。
- `merge` が `behind` なら `merge-sync`・`merge-sync-resolve` が取り込み、中身が変わったとき（`synced`）は品質ゲート（`quality`）を通してから `publish` が push してレビュー待ちへ戻る。何も変わらなかったとき（`current`）は `merge-push` を通ってレビュー待ちへ戻る（`land-sync` 系と同じ。上限は `sync_resolve`）。レビュー待ちの `ready` で始まるラウンドの間に runner が居なくなったら、`interrupted_after_land` で失敗にする。予算の関門を `raise` で抜けて続けるラウンドは、直前のラウンドのこの印を引き継ぐ（`land-sync-resolve` が予算で止まった場合も同じ）。
- `prompts/ticket-merge.md`・`prompts/codex-ticket-merge.md`・`schemas/merge-result.json` は、`merge` が `llm`（`allow_pr_merge: true`）の定義の写しで始めた run が使うので残す。

### 規則 7 の例外: 既定ブランチ宛てを拒む `land` は、直前の確かめのステップの出力から先頭を受けてよい

**`land` の PR の先頭の取得と照合**: 入れる前の確かめの 1 つとして、PR の先頭のコミットを origin から取り、`gh pr view` が返す `headRefOid` と照合する。同じリポジトリの PR は PR のブランチ（`refs/heads/<headRefName>`）から取る（GitHub が `refs/pull/<番号>/head` を作らないことがあるため）。別のリポジトリからの PR は、origin の同名の別ブランチを取り違えないよう、ブランチを試さず `refs/pull/<番号>/head` から取る。ブランチ名が読めない・ブランチを取れないときも `refs/pull/<番号>/head` を使う。両方取れなければ `blocked`（理由に両方の失敗を書く）。どちらから取っても、取ったコミットが `headRefOid` と違えば `gh pr merge` を呼ばずに `mismatch` で返し、取得元・取ったコミット・`headRefOid` を理由に書く（`refs/pull` へ切り替えて入れることはしない）。入れる命令の失敗の後の確かめ直しも同じ道を通る。

写した元の規則 7（`workflow/landrules.go`）は、入れるステップ（`pull-request` の `action: land`）の `with.approved_ref` を `$edge.<名前>` に限り、そのステップへ入るすべての遷移が `$gate.approved_ref`（人の待ちの解決）で渡す形だけを通す。flywheel は、これに次の例外を足す（claude-harness の runtime の規則 7 には無い）。

- **`land` の任意の入力 `forbid_default_base`（真偽値）**: 真なら、PR の宛先がリポジトリの既定ブランチのとき、入れずに `blocked` を返す（`detail` に「既定ブランチ宛て」と書く。すでに入っている PR も `landed` にしない）。既定ブランチは `resolve` の出力の `default_branch`、無ければ origin の HEAD から決め、分からなければ `blocked` にする。渡さない `land` の振る舞いは変わらない。定義の `with` に真偽値のリテラルを書けるのは、この入力だけ。
- **例外の対象**: `with.forbid_default_base` がリテラルの `true` の `land` だけ。参照（`$inputs.…`・`$steps.…`）で渡す・`false`・書かない `land` は対象外で、元の規則のまま。
- **許す形**: `with.approved_ref` を `$steps.<id>.<欄>` で受けてよい。ただし `<id>` の種類が `llm` で、その `land` へ入るすべての遷移が `<id>` から出るときだけ（直前のステップがいつもその確かめのステップ）。
- **許さない形**（どれも規則 7 の誤り）: `approved_ref` にリテラル・`$inputs.…`・`llm` でないステップ（`command`・`pull-request` など）の出力を渡す形。`<id>` 以外（ゲート・別のステップ・`land` 自身）から入る遷移が 1 つでもある形。`$gate.approved_ref` を入れるステップ以外へ渡す形。
- **付け替え**: 例外の `land` から出る遷移と、そこへ入る遷移は `overridable.routes` に宣言できない。例外の `land` は `overridable.routes` の候補にも `overridable.skips` にも挙げられない。`with`（`forbid_default_base` を含む）は上書きで書き換えられない。
- **理由**: 例外の `land` は既定ブランチ宛ての PR を入れないので、既定ブランチへ入れる経路は、人の承認から先頭を受ける `land` だけのまま。統合ブランチへは、確かめのステップと、`land` の先頭の一致（確かめた中身だけが入る）の後に入る。

### 重い実装 impl-heavy（旧名 ticket-v2。`docs/features/ticket-v2.md`）

- システムのフロー `ticket-v2`（`assets/files/workflows/ticket-v2.yaml`）は、Claude 主体だけの新しい並び（いまの名前は `impl-heavy`〔重い実装〕）。S1 の時点では移す順の ①〜⑤（#1826）が終わるまで「開発中」の印を付けていたが、S6 で両方の版（`impl-heavy`・`impl-heavy-codex`）の機能のそろえとレビューの強化が済み、印は外した（定義の `description` に印は無い）。同じ名前のまま中身を変える。`ticket`・`ticket-light` とその派生は「過去のバージョン」としてそのまま残り、定義・指示文・出力の型・表示名を変えない。汎用のバージョンの仕組みは無い。写した定義は、`ticket-v2` が後で変わっても自動では変わらない。使うには、委譲先の宣言の操作の `flow` に並べる。
- 並び: `resolve → (integration) → analyze → workspace → design-route → (design) → implement → e2e-route → (e2e) → self-review ⇄ self-review-fix → commit → sync → quality → publish → ci → linux-ci → review → …`（`publish` 以降は `ticket` と同じ。S1 より前の道。S1 以降の組み込みの定義は `publish → ci-decide →〔待つ作業だけ `ci → ci-head → linux-ci`〕→ review`）。`ticket` との違いは、`analyze` の後の設計のステップ（`analyze` が要ると判断したときだけ）・E2E をレビューの前へ移したこと（`fix` の後は `e2e-route` へ戻る）・`quality` を `commit`・`sync` の後に置いたこと。ステップが落ちた・時間切れになったときの待ち（`quality-failed`・`quality-stalled`・`implement-stalled`・`self-review-fix-stalled`・`respond-stalled`）と、レビュー対応の続ける待ち（`review-continue`）は `ticket` と同じ（上の flywheel#1901・flywheel#1862 の節）。`quality`・`ci` は S6 でプラグインに頼らないスクリプト（`repo-quality-gate`・`pr-ci-wait`）に付け替えた（上の「品質ゲートと CI 待ちをプラグインに頼らない形にした（S6）」）。
- `implement`・`fix`・`self-review-fix`・`design` は `agent:` を書かず（`--agent` を渡さず）、flywheel の指示文（`prompts/ticket-v2-*.md`）を主体に `claude -p` で起動する。実装役（`feature-implementer`）と TDD（`tdd-impl`）の中身は `implement` の指示文へ移した。サブエージェントの定義を起動時に渡す仕組みと `@名前` の指定は未実装（C-83）。懐疑的な確かめの役は、プラグインのサブエージェントを呼び、呼べなかったときは `unverified` に書いて進む。`fix`・`self-review-fix` はこの 2 つの役を呼ばず、食い違いは自分で `deviation` を返す（出力の型は `fix-result.json` のまま）。
- **設計のステップが作業ツリーを変えないことの確かめ（`read_only`）**: `llm` のステップのキー `read_only: true`（`llm` だけに書ける）。エンジン（`engine/llm.go` の `executeReadOnly`）が、起動の前と出力を受けた後で作業ツリーの状態（追跡しているファイルの変更・追跡していないファイル・ステージした変更）を比べ、違いがあれば、エージェントの出力（`outcome`）に関わらずステップを `step_error` で失敗にし、変わったパスを理由に入れる。`design` が付けている。予約値で終わった実行（タイムアウト・出力の不正など）でも後の状態を比べ、予算の停止で続ける道は外す（変えたツリーが次の実行の基準にならない）。
- **受入基準と試験の対応表**: `implement` が `criteria_tests`（受入基準 1 件ごとに `criterion`・`method`〔`test`・`e2e`・`manual`〕・`tests`・`reason`）を返し、`self-review` が内容を確かめ、`publish` の `with` の `criteria_tests` から PR の本文に「受入基準と試験の対応」の節（1 基準 1 行の表。`manual` は人が確かめる理由）を「振る舞いの一覧」の前へ載せる。表は **`implement` が返したものをそのまま** 載せる（`e2e`・`fix`・`self-review-fix` は表を返さない）。E2E のケースの名前は `e2e` の出力（`scenarios`・`traceability`）に残り、本文の末尾の出どころの注記（`renderProvenance`）が節の出どころ（`implement`）を示す。`criteria_tests` を渡さない定義の PR の本文は変わらない。
- **通過条件の 3 つの水準**: 止める（`outcome` を `deviation`・`failure` にし、遷移を人の判断待ち〔gate〕か失敗〔fail〕へ）／記録して進む（`unverified`・`criteria_tests` の `manual`・レビューの残指摘の欄に書き、`outcome` は先へ進む値のまま。PR の本文に載る）／確かめない（出力にも遷移にも出さない）。新しい条件式の言語は作らない。
- **品質ゲートを回す単位**: 全体（full）は `quality` だけが回し、実装・直す・E2E のステップの中では回さない。「1 回」は PR へ出す先頭のコミットごと（最初の `publish` の前・レビュー対応〔`respond`〕の push の後・レビュー待ちの間に先頭が動いたとき〔`head-check` の `moved`〕）。`e2e` の失敗と `quality` の失敗から `fix` へ戻る回数は、`ticket` と同じ `rework` の上限 1 つで数える。

### 簡易フローの新しい定義 ticket-light-v2（flywheel#1932。`docs/features/ticket-light-v2.md`）

- システムのフロー `ticket-light-v2`（`assets/files/workflows/ticket-light-v2.yaml`）は、簡易フロー `ticket-light` を「使える状態を先に出す」形へ寄せた別名の定義（オーナーの決定 2026-12-13）。`ticket-light` の定義・プロンプト・出力の型は変えない。使うには、委譲先の宣言の操作の `flow` に並べる。計画を作る判断点（J2）の表示名は「簡略な実装（Codex のレビュー・マージ前の確かめなし）」。
- 並び（通常の道。宣言が「CI で回す」のとき）: `resolve → (integration) → branch → workspace → implement → codex-review → self-review → commit → check-where → skip-ci-mark → sync → check-route → publish → ci-decide →（待つ作業だけ）ci → ci-head → linux-ci → review → land → cleanup`（待たない作業は `ci-decide` から `review` へ直接進む。S1 より前は `publish → ci → linux-ci → review`）。`ticket-light` との違いは、レビュー（Codex のレビューのステップとレビューのステップ）・プラグインに頼らないこと（実装と直すステップの指示文・`quality`・`ci`）・マージ前の確かめを持たないこと・絞った形（下。flywheel#1974）の 4 つ。失敗の待ち・続ける待ち・`head-check` などは同じ（`land-ci` は S1 より前の道。組み込みの定義には無い）。
- **絞った形（flywheel#1974。オーナーの決定 2026-12-14）**: 通常の道は、AI の呼び出し 4 回（`implement`・`codex-review`・`self-review`・`commit`）と、重い機械の検査 1 回。
  - **どこで回すかの宣言**: `commit` の後の `check-where`（`scripts/pr-check-where.sh`・出力の型 `schemas/pr-check-where.json`）が、PR の宛先（`origin/<base>`）の `.claude-harness/pr-check.json`（`{"where": "ci" | "local", "skip_ci_on_push": true | false}`。どちらの項目も省ける）を読む。無い・読めない・知らない値は `local`（検査を省く側へは倒さない）。home の宣言は読まない。`commit` の後は `check-where → skip-ci-mark → sync` を、どの道（通常・`self-review-fix` の後・`fix` の後）でも通る。`sync` の `current`・`synced` は `check-route`（`select`）へ進み、`ci` なら `publish`、`local` なら `quality` へ進む。
  - **衝突を解いたとき**: `sync-resolve` の `resolved` は、`sync` へ戻らず `sync-resolved`（同じ `sync` の action）へ進み、その `current`・`synced` は宣言に関わらず `quality` へ進む。入れる側も同じ形（`land-sync` の `synced` は `check-route`、`land-sync-resolve` の `resolved` は `land-sync-resolved` → `quality`）。
  - **PR の push で CI を走らせない宣言（`skip_ci_on_push`。flywheel#2010）**: 真（`check-where` の出力 `skip_ci` が `"true"`）のとき、flywheel が作業ブランチへ push しうる先頭に `[skip ci]` を付ける（GitHub は push の先頭のコミットのメッセージを見て、PR の push で走るワークフローを走らせない）。付ける所は 2 つ。(1) `skip-ci-mark`（`scripts/skip-ci-mark.sh`・出力の型 `schemas/skip-ci-mark.json`。AI を呼ばない `command` のステップ）が、まだ push していない・親が 1 つ・メッセージに `[skip ci]` が無い先頭だけを、メッセージの末尾に行を足して書き換える（中身のツリーは変えない。当たらなければ変えずに進み、理由を出力に残す。強制の push はしない）。(2) 取り込みの action（`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved`）が `with.skip_ci` の真で、マージのコミットの本文に `[skip ci]` の行を足す（題名は変えない。衝突を解いたマージは、git が残したメッセージを `git commit --no-edit` が引き継ぐ）。印は品質ゲートより前に付けるので、品質ゲートが記録する先頭と push する先頭は同じ。`land` は `with.skip_ci` が真のとき、squash の本文を明示して渡し、題名にも本文にも `[skip ci]` を含めない（宛先の CI は運用に任せる）。`skip_ci` を渡さない・偽のとき、`gh pr merge` の引数と取り込みのメッセージはいまと同じ。`prompts/ticket-commit.md`・`prompts/sync-resolve.md` は変えない。読むのは標準の実装（`ticket-light-v2`＝`impl`）と、標準の実装の Codex 版（`impl-codex`）と、重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`。`check-where → skip-ci-mark → sync` と、`sync`・`sync-resolved`・`land-sync`・`merge-sync`・`land`・`merge` への `skip_ci` の渡し方は標準の実装と同じ。`respond` が push するコミットには付けない）。標準の実装の Codex 版（`impl-codex`）も同じに読む（`impl` と同じ `check-where → skip-ci-mark → sync` の並びで、`sync`・`sync-resolved`・`land-sync`・`land-sync-resolved`・`land` へ `skip_ci` を渡す。`respond` が push するコミットには付けない。S2）。読まないのは最小の実装（`impl-minimal`）だけ。`where: local` と組にするのが前提で、`skip_ci_on_push` は flywheel が手動で起動する CI（`linux-ci`・`land-ci`・`sync-ci`）を止めない。GitHub Actions を使わずに回す 3 つの宣言の組は、`pr-check.json` の `{"where": "local", "skip_ci_on_push": true}`・`ci.json` の `{"trigger": "after-merge"}`・`linux-ci.json` の `{"enabled": false}`。**宛先の保護で「必須のチェック」を置いているリポジトリでは宣言しない**（印を付けた先頭にチェックが付かず、`land` が `blocked` でレビュー待ちへ戻って入らない。flywheel は保護の設定を読まない）。
  - **重い実装（`impl-heavy`・`impl-heavy-codex`）の付け替えの宣言**: 上の道を重い実装にもそろえたので、`overridable.routes` の `sync.current`・`sync.synced` を、`check-route.local` と `sync-resolved.current`・`sync-resolved.synced`（候補はどれも `quality` と `publish`）に置き換えた。`respond.pushed`・`head-check.moved`・`merge-route.integration` と `overridable.skips` は変えない。`sync.current`・`sync.synced` を付け替えていた上書きは宣言が無いので誤りになる（互換の道は作らない。書き直し方は `docs/features/flow-customization.md`）。レビュー待ちの後の取り込みは次の区切り（S6）で変えた: `land-sync`・`merge-sync` の `synced` を `check-route` へ（`current` は `land-push`・`merge-push` のまま）、`land-sync-resolve`・`merge-sync-resolve` の `resolved` を新しい `land-sync-resolved`・`merge-sync-resolved`（形は標準の実装の `land-sync-resolved` と同じ。`expect_head` は `$steps.land.head_sha`・`$steps.merge.head_sha`、`current`・`synced` は `quality`、`conflict` は解くステップへ戻し、`skip_ci` を渡す）へ向けた。付け替えの宣言には `land-sync-resolved.current`・`land-sync-resolved.synced`・`merge-sync-resolved.current`・`merge-sync-resolved.synced`（候補はどれも `quality` と `publish`）を足した。検査が落ちたときの待ち（`quality-failed`・`quality-stalled`）と回数の上限（`rework`・`quality_rerun`・`sync_resolve`）は最初の PR の前と同じで、新しい上限は足さない。宣言（`where` 等）は取り込みの時点で読み直さず、最初に読んだ値（`check-where`）を使う。取り込みの後は、どの道も宛先へは入れずにレビュー待ちへ戻る。`sync.current`・`sync.synced` を付け替えていた上書きと同様、`quality` を外した写しは、新しい 2 ステップの `current`・`synced` も `publish` へつなぎ直す。始めてある実行と写してある定義は元の中身のまま動く。
  - **CI を 1 回**: `ci` から `linux-ci` への遷移が `always` を渡す。PR の CI が通った（`green`）なら `false`（今までどおり規則で決める）、PR では CI が走らない・無い（`skipped`・`none`）なら宣言の値（`check-where` の `ci_always`。宣言が `ci` なら `true`）。`scripts/linux-ci.sh` は `--always true` を受けると、規則に当たらなくても当たったものとして起動する（`needed: true`。理由に「呼び出し元の指定」と残す。`enabled: false`・起動できる CI が無いときの扱いは同じ）。ほかのフローは `--always` を渡さないので変わらない。
  - **CI の回し直し**: `linux-ci` の `failed` は `retry: 1`（同じステップをもう一度。スクリプトは落ちた run を使い回さず起動し直す）。尽きたら `linux-ci-red`（`select`）が失敗ログを付けて `fix` へ回す（上限は `rework`。尽きたら `linux_ci_red`）。`retry` の `exhausted` には `limit` を書けないので、数える遷移を `select` のステップに分けてある。PR の push で走った CI（`ci` の `red`）は、機械から回し直す口が無いので、今までどおりすぐ `fix` へ進む。
  - **直しの後**: `self-review-fix`・`fix` の `pass` は `commit` へ進む（レビューへ戻らない。確かめ直しは、いったん外した。試してから決める）。`self-review` へ入るのは `codex-review` からだけで、`limits.self_review` は持たない。実装の途中の逸脱（`implement` の `deviation`）は、レビューの前なので、別の待ち `implement-deviation` → `implement-fix`（`fix` と同じ形）→ `codex-review` へ進む（`fix` → `commit` の道へ入れると、レビューを通らずに PR へ進んでしまう）。
  - **決まった形で返さなかったとき**: `commit`・`self-review-fix`・`fix`・`implement-fix`（どれも `session: continue:implement`）は `invalid_output: { retry: 1, … }`。同じ会話の続きで起動し直すので、もう一度返させる形になる。`implement`・`self-review`（`session: new`）には書いていない（やり直すと最初からになる。`self-review` は、後ろのステップがその出力を参照するので、定義の検査も通らない）。重い実装の両方の版（`impl-heavy`・`impl-heavy-codex`。S6）も、`self-review-fix`・`fix`・`commit` だけに同じ形で書く（`implement-fix` は無い）。`analyze`・`design`・`implement`・`e2e`・`self-review`・`sync-resolve` の 3 つ・`respond`・`merge-review`・`peer-review`（Codex 版）には書かない。`peer-review` が崩れても、やり直さずに `self-review` へ進む。
  - **本体の側に残ること**（flywheel#1975）: 承認なしで入れること・レビュー待ちを無くすこと・品質ゲートを回さなかった実行の完了の検証の読み方。`docs/features/ticket-light-v2.md` の「定義だけではできなかったこと」。
- **Codex のレビューのステップ（`codex-review`）**: `engine: codex` の `llm` のステップ（プロンプト `prompts/ticket-light-v2-codex-review.md`・出力の型 `schemas/ticket-light-v2-codex-review-result.json`・モデル `$models.codex`）。flywheel が Codex を直接起動し、プラグインのスクリプトを通さない。`implement` の `pass`・`skip` の先に在り、1 回の実行につき 1 回だけ走る。結果（`reviewed`・`incomplete`）と予約の結果（`step_error`・`step_timeout`・`invalid_output`）のどれでも `self-review` へ進み、遷移の `with` で結果の名前（`codex`）と報告（`codex_report`。JSON の文字列）を渡す。`budget_exhausted` は遷移を書かない（失敗）。
- **レビューのステップ（`self-review`）**: Claude のステップ（プロンプト `prompts/ticket-light-v2-review.md`・出力の型 `schemas/ticket-light-v2-review-result.json`）。`$edge.codex` が `complete` なら、Codex の指摘を重さの境目で分けて返すだけ（Claude のレビュー役は呼ばない）。`incomplete`・`step_error`・`step_timeout`・`invalid_output` なら、指示文の `@code-reviewer`・`@design-reviewer`（flywheel が持つ定義。起動のたびに flywheel が渡す）に代える。Codex が使えないことでは `incomplete` にせず、実行を失敗にしない。直すか直さないかの判断点で、1 回の実行につき 1 回だけ動く（直すステップから戻らない）。
- **どの目で見たかの記録**: 出力の `reviewed_by`（`codex`・`claude`）・`codex_review`（`complete`・`partial`・`failed`）・`fallback_reason`（Codex から代えた理由）が、ステップの出力として実行の記録（`step_finished` の `output`）に残る。代えたことは `unverified` にも書き、PR の本文に載る。
- **形の選び方**: 後ろのステップ（`self-review-fix` の `findings`・`publish` の残指摘と未検証・`facts`）は 1 つのステップの出力しか参照できないので、参照されるのは `self-review` だけにし、Codex の結果は遷移（`$edge`）で `self-review` へ渡す。遷移の `with` に書けるのは文字列と整数とステップの出力への参照だけなので、Codex の報告は JSON の文字列 1 つにまとめる。失敗したステップのエラーの文面は遷移で渡せないので、代えた理由には結果の名前だけが入る（細かい理由は実行の記録の `codex-review` のステップに残る）。
- **プラグインに頼らない**: `respond`（仮置き。masanami/flywheel#1962）を除き、定義と指示文はプラグインのスクリプト・スキル・エージェントの定義を使わない。実装と直すステップの指示文は `ticket-light-v2` 専用（`prompts/ticket-light-v2-implement.md`・`-self-review-fix.md`・`-fix.md`）で、関係する領域の試験だけを回す。`quality` は `repo-quality-gate`、`ci` は `pr-ci-wait`（`ticket-v2` と同じつなぎ。結果ごとの行き先は `ticket-light` と同じ）。実行の開始がプラグインの場所の解決を通ること（どのフローにも共通）は変えていない。
- **直しは 1 回**: レビューが直すと決めた指摘（`findings`）は `self-review-fix` が 1 回直し、`commit` へ進む。レビューが直さないと決めた指摘（`residual_findings`）は、そのまま PR に載る。
- **マージ前の確かめを持たない**: `merge-route`・`merge-review`・`merge`・`merge-sync`・`merge-sync-resolve`・`merge-push` が無い。宛先へ入れるステップは `land` だけで、入れる先頭はレビュー待ちの `land` の答えに添えられた承認の先頭（`$gate.approved_ref`）だけから受ける（規則 7 の例外を使わない。`reviewed_head` を返すステップも受けるステップも無い）。先頭が違えば入れず（`mismatch` でレビュー待ちへ戻る）、宛先の最新を含まなければ取り込んで push してレビュー待ちへ戻る。レビュー待ちの `ready` は、宛先の種類に関わらず `human-merge`（PR の実状態を確かめる待ち）へ進み、flywheel は入れない。下の「安全の線」の「レビュー待ちから `ready` で進む道」は、このフローには無い。

### システムのフローの名前の変更（flywheel#1867）

- 名前: `ticket-light-v2` → `impl`（標準・既定）、`ticket-v2` → `impl-heavy`（重い。戻せないものに触るときだけ）、`ticket-minimal` → `impl-minimal`、`reflect` → `merge-to-default`、`reflect-codex` → `merge-to-default-codex`。`ticket`・`ticket-light` は引退し、システムのフローの一覧から消した（専用の指示文も消した）。指示文・出力の型・スクリプトのファイルの名前は変えていない（`prompts/ticket-light-v2-*.md` などのまま）。この節より上の節は、書いた時点の名前のまま残す。
- 古い名前の読み替え: 古い名前 → いまの名前の対応は `names.go` の表だけに持つ（`ticket` → `impl-heavy`・`ticket-light` → `impl` を含む）。ワークスペースに同じ名前の定義が無いとき、`flow start`・`flow check`（古い名前だという知らせを出す）・`flow show`・`flow list` の `runs_as`・`flow export`・`flow copy` の元・用途（系統の名前）・派生元（`derived_from.name`）で、いまの名前へ読み替える。委譲先の宣言（`connectors.json` の `flow`）と、計画の承認で記録したフロー（`planned_flow`）が古い名前でも、そのまま動く。
- 読み替えないもの: 動いている実行の再開は、記録した定義のパスとハッシュで開き直す（古い版の資材の写し `.flywheel/flow/runtime/<版>/` を読む）ので、古い名前の実行はそのまま再開できる。名前で切り替わる engine の振る舞い（`deny.go` の `ticket`・`ticket-light` の `merge`、`standard_review.go` の `ticket-codex` 系）は、古い実行のために古い名前のまま残す。実績の集計（`flywheel metrics flows`）は、core が記録したフローの名前と版のハッシュで数えるので、古い名前の実行は古い名前の版として出る。
- 主の AI は `flow start`・`flow check` が宣言から読む。core は、サイクルの始めに読んだ主の AI を `--primary-engine <claude|codex>` で渡す（タスクの委譲・仕様の下書き・反映の依頼の `flow start` と、始める前の `flow check`）。子のコマンドは、宣言を読めない（`config_invalid`）ときだけ渡された値を使い、読めるときは宣言の値を使う。引数が無い呼び出し（人が直接打つとき）は、宣言を読めなければ `config_invalid` のまま。`claude`・`codex` 以外の値は使い方の誤り。
- 主の AI が codex のワークスペース: `impl` は `impl-codex`、`impl-heavy` は `impl-heavy-codex`、`merge-to-default` は `merge-to-default-codex` へ読み替える。
- Codex 主体の 4 本（`ticket-codex`・`ticket-codex-claude-review`・`ticket-light-codex`・`ticket-light-codex-claude-review`）は引退させ、専用の指示文と一緒にシステムのフローの一覧から消した。古い名前は、主の AI に関わらず Codex 主体の形へ読み替える（`ticket-codex` 系 → `impl-heavy-codex`、`ticket-light-codex` 系 → `impl-codex`）。この 4 本と ticket・ticket-light の定義は、フローの仕組みの試験の題材として `testdata/retired/` に残す（試験の間だけ資材に重ねる。`retired_fixture_test.go`）。
- `impl-codex` は `impl` と同じステップの並びで、`llm` のステップを Codex で動かす。Codex のレビュー（`codex-review`）の代わりに、Claude の別系統のレビュー（`peer-review`。指示文 `prompts/impl-codex-peer-review.md`）を 1 回だけ行い、その結果と報告をレビューのステップ（`self-review`。Codex。指示文 `prompts/impl-codex-review.md`・出力の型 `schemas/impl-codex-review-result.json`）へ渡す。レビューのステップは、Claude のレビューが完了していればその指摘を重さの境目で分けるだけ、使えなければ自分でレビューして代える（`reviewed_by`・`peer_review`・`fallback_reason` に残す）。
- `impl-heavy-codex` は `impl-heavy` と同じ並びで、`llm` のステップを Codex で動かす。レビューのステップ（`self-review`）の前に Claude の別系統のレビュー（`peer-review`。指示文 `prompts/impl-heavy-codex-peer-review.md`）を置き、直した後もそこを通る。レビューのステップ（Codex。指示文 `prompts/impl-heavy-codex-review.md`・出力の型 `schemas/impl-heavy-codex-review-result.json`）は、受入基準と試験の対応表を確かめ、Claude の指摘を自分で疑ってから分ける（使えなければ自分でレビューして代える）。Codex のステップにはサブエージェントを渡す口が無いので、実装・レビュー対応・マージ前の確かめは Codex 用の指示文（`prompts/impl-heavy-codex-implement.md`・`prompts/codex-ticket-respond.md`・`prompts/codex-ticket-merge-review.md`）を使う。
- core が既定ブランチへ入れる依頼で始めるフローは `merge-to-default`。ワークスペースに置いた `reflect` の定義は、もう使われない（置いているなら `merge-to-default` へ名前を変える）。委譲先の宣言の操作の `flow` には、`merge-to-default`・`merge-to-default-codex`・`reflect`・`reflect-codex` のどれも書けない。
- 表示名: `impl` は「標準」、`impl-heavy` は「重い」。

### 重いステップを順番に通す枠（`slot`。flywheel#1968）

同じ名前の枠のステップを、機械の全体（ワークスペースをまたぐ）で、宣言された本数までしか同時に動かさない。枠が埋まっていれば、空くまで先着順に待ってからステップを始める。品質ゲートを何本も並べると機械が詰まって時間切れになるので、重いステップだけを順番に通し、AI のステップは並べたままにするためのもの。写した元（claude-harness の runtime）には無い。

- **どのステップがどの枠か・同時に何本かは、プロダクトが決める**。flywheel は「重いステップ」を決めない。
  - フローの定義: `command` と `llm` のステップに `slot: <名前>`（小文字の英数字とハイフン）。
  - ステップを動かす作業ツリーの `.claude-harness/slots.json`: `{"slots": {"<名前>": <同時の本数>}, "commands": {"<run の名前>": "<名前>"}}`。`commands` は、`slot` を書いていない `command` のステップに、`run`（スクリプトの名前）で枠を割り当てる（システムのフローを複製せずに、`quality-gate`・`repo-quality-gate`・`promotion-gate` などへ枠を掛けるため）。
  - 宣言が無い・その枠の本数が無い（0 以下）ステップは、制限しない（今までどおり）。宣言が読めない（JSON でない・枠の置き場を作れない）ときも、知らせを標準エラーへ出して、制限せずに進める（品質の関門ではないので、止めない）。
- **数え方**: 枠ごとのディレクトリ（`$FLYWHEEL_SLOTS_DIR/<名前>/`。無ければ `$HOME/.flywheel/slots/<名前>/`）の `state.json` に、持ち主と待ちの列（プロセスの番号と開始時刻・実行の識別・ワークスペース・ステップ・時刻）を置き、同じディレクトリの `lock` への `flock` で読み書きを直列にする。持ち主・待ちのプロセス（実行を進めるプロセス）が居なくなっていれば、次に読んだ者が取り除く（落ちた・取り消された・機械を再起動した後に、枠が埋まったままにならない）。ストアは使わない。
- **待ちはステップの `timeout` に数えない**。枠を取ってからステップを始める（`step_started` の前）ので、時計は待ちが明けてから回る。待ちの間も取り消し（`flow cancel`）は効き、列から抜ける。
- **待ちの見え方**: 待ち始めに `slot_waiting`、明けたときに `slot_acquired` を実行の記録に残す（すぐ取れたときは残さない）。待っている間は、状態の単位に `slot_wait`（ステップ・枠の名前・本数・待ち始めた時刻）が入り、契約の `summary` が `queued for slot <名前> before step <ステップ>` を含む（`flow status` と、それを写す課題の状況に出る）。契約の欄は足していない。
- 枠を持つのは、ステップを 1 回実行する間だけ（回し直し・ゲートで待っている間は持たない）。
- flywheel のリポジトリ自身は、`quality-gate`・`repo-quality-gate`・`promotion-gate` を枠 `heavy-check`（同時に 1 本）に宣言している。

## フローのベースの手引き

ワークスペースに自分のフローを置く・複製する・読むための手引き（flywheel#1828）。仕様は `docs/features/flow-customization.md`。ファイルの形の定義（`.flywheel/flows/<名前>.yaml`）の指示文の探し方・検査・実行の写しは、上の「ワークスペースの定義（フローのカスタマイズ S1）」にある。この節の「ハッシュ」は、`content_sha256`（定義・指示文・出力の型・スクリプトのすべてを含む。上の節の「版のハッシュ」。#1254）と `sha256`（上の節の「定義のハッシュ」）の 2 つ。

### フォルダーの形

1 つのフローを 1 つのフォルダーにまとめて置ける。内部の名前はフォルダーの名前。

```
.flywheel/flows/
  quick-build.yaml          # ファイルの形（内部の名前 = quick-build）
  prompts/                  # ファイルの形の定義が共有する指示文（フローのフォルダーではない）
  my-standard/              # フォルダーの形（内部の名前 = my-standard）
    flow.yaml               # 定義（必須）。最上位の id はフォルダーの名前と同じにする
    flow.json               # 表示名と派生元（無くてもよい）
    prompts/                # このフローだけの指示文
    scripts/                # このフローだけの利用者のスクリプト（共有の scripts/ へは落ちない）
    skills/                 # このフローだけのスキル（skills/<名前>/SKILL.md。ステップの skills が指したものだけを使う）
    agents/                 # サブエージェントの定義の控え（実行・検査・ハッシュに使わない）
    origin/                 # 複製した時点の元の控え（実行・検査・ハッシュに使わない）
```

- **置ける物**: `flow.yaml`・`flow.json`・`prompts/`・`scripts/`（このフローだけの利用者のスクリプト）・`skills/`（このフローだけのスキル。下の「スキル」）・`agents/`・`origin/`。
- **置けない物**: `schemas/`（置き場の直下にも、フォルダーの中にも置けない。出力の型はシステムのものを名前で指す）。フォルダー・`flow.yaml`・`flow.json`・`prompts/` と指示文のシンボリックリンク。どちらも検査の誤り。
- **名前**: `^[a-z][a-z0-9-]*$`。`prompts` は共有の指示文の置き場なので、中に `flow.yaml` があってもフローとして扱わない。システムと同じ名前ならシステムの置き換え（`kind` は `replace`）、無い名前なら新しいフロー（`new`）。新しいフローは、委譲先の宣言の操作の `flow` に並べたときだけタスクで選べる。
- **ファイルの形との併存**: ファイルの形の定義は、直さずにそのまま使える。
- **同じ名前が両方にあるとき**: `<名前>.yaml` と `<名前>/flow.yaml` の両方があると、その名前は検査を通らず、両方のパスを示す。どちらか片方を選んで動くことも、システムへ落ちることもしない。
- **指示文はフォルダーの中だけを読む**: `flow.yaml` の `prompt` は `prompts/` の下を指す。フォルダーの `prompts/` に無い指示文は、共有の置き場（`.flywheel/flows/prompts/`）やシステムに同じ名前があっても使わず、検査の誤りになる。

### スキル（ステップの `skills`。`docs/features/flow-skills.md`）

フォルダーの形のカスタムのフローは、`<フォルダー>/skills/<名前>/`（直下に `SKILL.md` を持つフォルダー）を置け、`llm` のステップに `skills: [<名前>, …]` と書いて使える。スキルのファイルを集める関数は `skills.go` の `collectSkillFiles` の 1 つで、検査・実行の写し・2 つのハッシュが同じ規則で読む。

- **指定**: `skills` は名前の並び（1 件以上・重複なし。名前の規則はフローの名前と同じ `^[a-z][a-z0-9-]*$`）。名前はそのフローのフォルダーの `skills/<名前>/` だけを指し、共有の置き場・システム・利用者の環境のスキルには落ちない。書けるのは `claude` を主体にする `llm` のステップだけ。
- **検査の誤り**（`flow check` と `flow start` が同じ検査で出す。誤りの場所は写しでなく元のファイル。YAML の誤りには行番号が付く。`flow start` は実行のフォルダを作らずに終わる）: 指したスキルが無い・`SKILL.md` が無いか空か UTF-8 のテキストでない・名前の形が違う・同じ名前を 2 回書いた・`llm` でないステップに `skills` がある・Codex を主体にするステップ（`engine: codex`）に `skills` がある（Codex のステップにはまだ対応していない）・スキルのフォルダーにシンボリックリンクか通常でないファイルがある・スキル 1 つの合計が 10 MiB（`maxSkillBytes`。ちょうどは通す）を超える・ステップに `tools` があって `Read` を含まない・1 ファイルの形のフローかシステムのフローの定義に `skills` がある。
- **`.git` と `.DS_Store`**: どの深さでも、写し・ハッシュ・容量の計算から除く（Finder が `.DS_Store` を作っただけで別のバージョンにならないようにする）。隠しファイルは含める。
- **実行の写し**: 実行を始めるとき、ステップが指すスキルだけを `definition/skills/<名前>/` へ写す（実行権限のあるファイルは 0555、ほかは 0444）。どのステップも指していないスキルは、検査・写し・ハッシュのどれにも入れない。写したファイルの一覧は実行の記録の `definition.workspace_skills` に残り、開き直しの照合（`verifyDefinitionCopy`）が、中身の変更・欠け・足されたファイルを断る。この欄の無い過去の実行は、いまと同じに扱う。
- **ハッシュ**: `sha256` は `definitionHashWithSkills` が、スクリプトの後に `skills/<名前>/<相対パス>` と中身を足す。`content_sha256` は `definitionFiles` が同じパスで足す。複数のステップが同じスキルを指しても材料は 1 回だけで、実行権限は入れない。スキルを使わない定義の値は変わらない。
- **claude のステップへの受け渡し**（`engine/skills.go`・`engine/llm.go`）: `skills` を書いた `claude` のステップの起動に、新しい会話でも会話の続き（`session: continue`・時間切れの後・上限を上げた後）でも毎回同じ、次の 3 つを足す。(1) 指示文の後ろに「このステップで使うスキル」の区画（スキルごとの名前・`description`〔無ければ省く〕・実行の写しの `SKILL.md` の絶対パスを定義に書いた順で。「必要になったら読んで従う」「相対パスはそのスキルのフォルダーから」「指示文に『スキルを呼ばない』とあってもここのスキルを読んで従うことは妨げない」「食い違えば指示文に従う」の 4 つの決まりつき）。(2) 指したスキルの写しのフォルダーを 1 つずつ `--add-dir` へ追記（既存の `add_dirs` は置き換えない）。(3) `--disallowedTools` に `Skill` を足す（既存の拒否は残す）。読むのは実行の写し（`definition/skills/`）だけで、元のフローの `skills/` は読まないので、実行を始めた後に元を書き換えても、その実行は始めた時点の中身で動く。`skills` の無いステップの引数と標準入力は変えない。サブエージェント（`--agents` の値）には区画も場所も渡さない。
- **`skills` を書いたステップでは、環境のスキルを呼べなくなる**: `Skill` の道具を使わせないので、利用者の環境のスキルやプラグインのスキル（`/pr-review-respond` など）はそのステップで動かない。たとえば `impl` の `respond` のステップはプラグインの `/pr-review-respond` に頼るので、その複製のステップに `skills` を足すと、対応の手順が動かなくなりうる。環境のスキルに頼るステップには `skills` を書かない。
- **フロー固有の指示はステップの指示文に書く**: スキルは手順の部品で、区画は指示文の後ろに足されるだけ。指示文とスキルが食い違えば指示文に従う。フローの狙いや制約は取り込んだスキルを書き換えず、ステップの指示文（`prompts/`）に書く。
- **スキルのスクリプトは、そのステップの権限モードのまま動く**: スクリプトは実行の写しのフォルダーにあり、作業ディレクトリの外なので、モードによっては動かせない。実物の `claude`（2.1.348）で `make skills-real` を回した結果（写しの `scripts/run.sh` を `bash <絶対パス>` で動かす）: `auto` は動かせた。**`default` と `acceptEdits` は動かせなかった**（Bash の実行が許可されず、`permission_denials` に入る。スキルの読み取りは通る）。この 2 つのモードのステップでは、スクリプトを呼ぶスキルを使わない（読むだけの手順にする）か、`auto` のステップで使う。許可を足して動かす手当ては、いまはしていない。
- **実物の確かめ**: `make skills-real`（`engine/skills_real_test.go`。認証と費用が要るので `make check`・`make gate` には入れない）。区画と引数は製品のコードが作ったものを使う。区画や引数の作り方を変えたら回し直す。

#### 動かないおそれの知らせ（`skill_notices.go`）

取り込むとき（`flow skill-import` のテキストと `--json` に同じ内容）と、`flow check` の `notices`（ステップが指すスキルの分だけ。複数のステップが同じスキルを指しても 1 回。指さないスキルは出ない。誤りの場所は写しでなくフローのフォルダーの `skills/<名前>/` の元のファイルと行。`ok` と終了コードは変えない）に、スキルが**そのままでは動かないおそれ**を知らせる。`SKILL.md` とスキルの中の `.md`（`SKILL.md` 以外が UTF-8 でなければそのファイルは飛ばす）を読み、次の表の書き方だけを見つける。**文字列からの推定なので、見落としと誤った知らせがありうる**（結果に 1 行添える）。表に無い書き方は足さない。1 件ごとに種類・ファイルと行・見つけた文字列・案内を持ち、並びはファイルのパス、行の順。

| 種類（`kind`） | 見つける書き方 | 案内 |
|---|---|---|
| `calls_other_skill`（ほかのスキルを呼ぶ） | `/<名前>`・`/<プラグイン>:<名前>`・バッククォートで囲んだ `<プラグイン>:<名前>` と `Skill`・`Skill(` | 呼ばれるスキルも取り込んでステップの `skills` に並べるか、その手順をステップの指示文に書く |
| `asks_user`（途中で人に質問する） | `AskUserQuestion`・「ユーザーに確認」・「ユーザーに質問」・「ask the user」（大文字小文字を区別しない）の 4 つだけ | フローのステップの中では人が答えない。質問の代わりの決め方を指示文に書くか、フローの人の関門で聞く |
| `uses_uncopied_file`（コピーに含まれないファイルを使う） | `${CLAUDE_PLUGIN_ROOT}` と、ファイルへの参照のうち絶対パス・`~/`・フォルダーの外を指すもの・フォルダーの中に無いもの | そのファイルが要るかを確かめ、要るならスキルのフォルダーに含めてから取り込む |
| `assumes_skill_invocation`（スキルとして呼ばれる前提） | `$ARGUMENTS`・`${CLAUDE_SKILL_DIR}`・`` !`コマンド` ``・`SKILL.md` の frontmatter の最上位の `allowed-tools`・`model`・`effort`・`context`・`agent`・`hooks` | flywheel はスキルをファイルとして読ませるので、展開も適用もされない。必要な値は指示文かステップの設定に書く |

- ファイルへの参照は、Markdown のリンク先とバッククォートで囲んだパスだけ。**フェンスのコードブロックの中は、この参照だけ見ない**（ほかの種類は内外を問わず見つける）。`https:` などのスキームと `#` だけのリンクは参照でない。リンク先の `#`・`?` から後ろは除く。バッククォートの中は、空白と `<`・`>`・`{`・`}`・`*`・`$` が無く、`./`・`../`・`~/` で始まる、`/` で始まりもう 1 つ `/` を含む、`/` を含み最後の要素に拡張子がある、のどれかのときだけパスとみなす（`package.json`・`origin/main` はパスでない）。
- 相対の参照は、書いてあるファイルのフォルダーとスキルの直下の両方を起点に、スキルのフォルダーの中だけで探す。`..` で外へ出る参照は、実物があっても見つからなかったものとする。除いて写さないファイル（`.git`・`.DS_Store`）への参照も同じ。

#### 取り込みの手順（`flow skill-import`）

```bash
flywheel flow skill-import <フローの名前> <スキルのフォルダー> [--name <スキルの名前>] [--json]
```

1. 取り込む先は、フォルダーの形のカスタムのフローだけ（システムのフローと 1 ファイルの形は断り、`flow copy` で複製してから取り込むよう案内する）。スキルのフォルダーは、直下に `SKILL.md` を持つこと。名前は省けばコピー元のフォルダーの名前で、フローの名前と同じ規則（`^[a-z][a-z0-9-]*$`）に合わなければ `--name` で付ける。
2. 隠しファイルも含めて全ファイルを、相対パス・中身・実行権限を保って `<フロー>/skills/<名前>/` へコピーする（除くのは `.git` と `.DS_Store` だけ）。シンボリックリンク・通常でないファイル・合計が 10 MiB を超えるスキル・同じ名前のスキルが既にある場合は断る（上書きしない。中身を入れ替えるには、`skills/<名前>/` と `flow.json` の記録を消して取り込み直す）。断ったときは、フローのフォルダーを変えず、理由を標準エラーへ出して 1 で終わる。
3. 結果（テキストと `--json` は同じ内容）: 取り込んだ場所・コピーしたファイルの一覧・知らせ・ステップに書く 1 行（`skills: [<名前>]`）・心得。知らせは `kind`・`message`・`guide`（動かないおそれの知らせは、さらに `file`・`line`・`match`）を持つ。種類は「更新を知らせられない場所」（コピー元の絶対パスの要素に、`5.6.0`・`v1.2`・`tool-5.6.0` のようなバージョンらしいものがあるときに出る。バージョンを含まない置き場かリポジトリのクローンから取り込む案内が付く）と、下の「動かないおそれの知らせ」の 4 種類。知らせがあっても取り込みは成功する（終了コード 0）。
4. `flow.json` の `skills` に、スキルの名前ごとの記録（`source`＝コピー元の絶対パス〔ホームの下は `~/` で始める〕・`content_sha256`＝`contentHash` と同じ作りの中身のハッシュ・`imported_at`・`flywheel_version`）を足す。`flow.json` が無いフローには新しく作る（`skills` だけ。表示名は内部の名前のまま）。あれば表示名・派生元・ほかのスキルの記録を残す。フォルダーの無い記録だけが残る名前は、取り込みを認めて記録を置き換える。記録はハッシュに入らない（記録だけを変えても、`sha256` と `content_sha256` は変わらない）。
5. 書く間は、`flow save` と同じ鍵（`lockSave`）を空くまで待って取る（待つ時間の上限は無い）。同じ名前の確かめと `flow.json` の読み取りは鍵を取った後に行う。作りかけは `.flywheel/flow/` の下へそろえて `rename` で置き、`flow.json` の置き換えに失敗したら、置いたフォルダー（と新しく作った `skills/`）を消す。`flow.yaml`・`prompts/` は書き換えず、Git へコミットせず、中のスクリプトは動かさない。取り込む先の `flow.yaml` が検査に落ちていても、`flow.json` が読めれば断らない。

**信頼できるスキルだけを取り込む。** 取り込みはファイルをコピーするだけで、中の手順とスクリプトには flywheel 独自の柵を掛けない（ステップの権限モード・使わせない道具・既定ブランチへ入れる前の人の承認・GitHub のブランチ保護の線のまま）。**スキルの中の秘密の値（隠しファイルを含む）もワークスペースに写り**、フローのフォルダーが Git に入るとコミットに入るおそれがある。結果の一覧で、写したファイルを確かめる。**フロー固有の指示は、取り込んだスキルでなくステップの指示文に書く**（スキルを直すと、コピー元との差分が読みにくくなる）。

`flow copy` は、元の `skills/` の全部（どのステップも使わないものを含む）を実行権限ごと写し、`flow.json` の `skills` の記録も写す。置けないもの（シンボリックリンクなど）があれば、複製を断って何も残さない。`origin/` の控えにスキルは入れない（派生元との差は、スキルの無い `origin/` でも壊れない）。`flow show --json` は、ステップごとの `skills`（指すスキルの名前。無ければ `[]`）と、最上位の `skills`（実物のフォルダーがある `name`・`source`〔記録が無ければ「記録なし」〕・`imported_at`〔記録が無ければ `null`〕・`used`。名前の昇順。無ければ `[]`）を足す。

### 表示名

内部の名前とは別に、人が読む表示名を持つ。フォルダーの形では `flow.json` の `display_name` に書く。

```json
{ "display_name": "自分用の標準" }
```

- `display_name` の規則: 文字列で、空（空白だけを含む）でない・改行と制御文字を含まない・100 文字以下。
- `flow.json` のキーは `display_name`・`derived_from`（派生元。複製の口が書く。`null` は派生元なし）・`skills`（取り込んだスキルのコピー元の記録。取り込みの口が書く。上の「スキル」）の 3 つだけ。`derived_from` のキーは `name`・`display_name`・`source`（`builtin`・`workspace`）・`layout`（`builtin`・`file`・`folder`）・`content_sha256`・`lineage`・`flywheel_version`・`copied_at` で、値はすべて文字列。知らないキー・JSON のオブジェクトとして読めない・規則に合わない値は、その定義の検査の誤り。
- **表示名が無いとき**（ファイルの形・`flow.json` の無いフォルダーの形・`display_name` を省いた `flow.json`）: 内部の名前が表示名になる。
- **システムの表示名**: `impl` は「標準」、`impl-heavy` は「重い」（flywheel#1867 の前は `ticket` が「標準」、`ticket-light` が「簡略」）。ほかのシステムは、読み取りの口では内部の名前のまま。
- **系統の名前**（`lineage`）: `derived_from.lineage` があればその値、無ければ内部の名前。名前で切り替わる振る舞い（`ticket-codex` 系のレビューの指摘のまとめ方など）は、フローの名前か系統の名前のどちらかが当たれば掛かる。`gh pr merge` を許すかの判断には使わない。

### 複製の手順

```bash
flywheel flow copy [--name <内部の名前>] [--display-name <表示名>] [--json] <元のフローの名前>
```

1. `flywheel flow copy ticket` のように、元の名前を渡す。元は委譲と同じ探し方で決まる（ワークスペースが先、無ければシステム。主の AI が Codex のワークスペースでは、システムの `ticket` などは Codex の版を複製する）。成功すると、新しいフォルダーの絶対パスが標準出力に 1 行出る。`--json` を付けると、1 行の代わりに複製の結果の JSON 1 つ（`name`＝新しい内部の名前・`display_name`・`path`＝絶対パス・`prompts_copied`＝写した指示文の本数。サブエージェントの控えは数えない・`source_name`＝実際に複製した元の内部の名前。主の AI が Codex のとき、頼んだ `ticket` は `ticket-codex` になる）を出す。複製できなかったときは、何も書かず、標準出力に何も出さずに理由を標準エラーへ出す。終了コードは、元が無ければ 3・元が複製できない（名前が規則に合わない・検査に落ちる）なら 4・そのほかは 1。
2. できたフォルダーの `prompts/` や `flow.yaml` を直し、`flywheel flow check <新しい名前>` で確かめる。複製の指示文を直しても、元とほかのフローは変わらない。直した複製は `content_sha256` が変わる。
3. タスクで使うには、委譲先の宣言の操作の `flow` に新しい名前を並べる。**複製しただけではタスクで選ばれない。**

作られる物（`.flywheel/flows/<新しい名前>/`）:

| 物 | 中身 |
|---|---|
| `flow.yaml` | 元の定義の、最上位の `id` だけを新しい名前にしたもの |
| `prompts/` | 定義が指すすべての指示文（元が実際に読むもの。同じ相対パス） |
| `agents/` | `agent` が指すサブエージェントの定義（プラグインのもの）の控え。`agent` を持つステップがあるときだけ |
| `flow.json` | 表示名と派生元 |
| `origin/` | 複製した時点の元の定義・指示文・サブエージェントの定義の控え |

名前の付き方:

- **内部の名前**: `--name` が無ければ `<元の名前>-copy`、使われていれば `<元の名前>-copy-2`・`-copy-3`… の、システムともワークスペースとも重ならない最初のもの。
- **表示名**: `--display-name` が無ければ「<元の表示名> のコピー」、重なれば「<元の表示名> のコピー 2」「… のコピー 3」…（例: `ticket` の複製は「標準 のコピー」）。
- **複製しないとき**（何も作らずに 1 で終わる）: 元が検査を通らない。`--name` が使われている・名前の規則に合わない・`prompts`・`schemas`・`scripts`。`--display-name` が表示名の規則に合わない・ほかのフローの表示名と同じ。プラグインを解決できず検査できない。
- 途中で失敗しても、置き場に作りかけは残らない。置いたファイルは Git へコミットしない。

知っておくこと:

- **`agents/` の定義のうち、指示文の `@名前` が指すものは実行に使われる。** 書き換えると、その複製の実行の起動の引数（`--agents`）に効く（下の「サブエージェントの定義」）。`agent:` が指すプラグインの定義の写しは、いままでどおり実行に使わない。
- **`@名前` が指す定義は `content_sha256` の材料に入る**（`agents/<名前>.md` の相対パスで入る）ので、書き換えるとハッシュが変わる。`agent:` が指すプラグインの定義は入らない。

### 保存の口（`flow save`。`docs/features/flow-screen/flow-edit.md` の S1）

```bash
flywheel flow save <フローの名前>      # 標準入力に JSON 1 つ: {"version": "...", "steps": {"<ステップ>": {"prompt": "...", "budget_usd": 2, "timeout": "10m"}}, "limits": {"<名前>": 4}}
```

フォルダーの形のワークスペースの定義の、ステップの指示文（`prompt:` が指す `prompts/` のファイルの全文）と、`flow.yaml` の `budget_usd`・`timeout`・`limits` の値だけを直す口。core が同じ実行ファイルのサブコマンドとして起動する（Git のコミット・作業ログは core が持つ）。

- **書く先**: そのフォルダーの `flow.yaml` と、ステップの `prompt:` が指す `prompts/` のファイルだけ。`prompt:` の値・`origin/`・`agents/`・`flow.json`・ほかのフロー・共有の置き場・システムの指示文には書かず、新しいファイルも作らない。`@名前` はそのまま保存する。
- **YAML**: 値の部分だけを置き換える（`workflow.SetScalars`）。コメント・引用符・キーの並び・ほかのステップは同じバイトのまま。書いていない上限（例: `timeout` の無いステップ）は足さず、断る。
- **検査**: 保存後の中身を `.flywheel/flow/.save-<名前>-*`（置き場の外）にフォルダーの形で並べ、`flow check` と同じ規則（定義の検査＋`@名前` の確かめ）にかける。通ったときだけ、元のファイルを同じディレクトリの一時ファイルからの置き換えで書く（途中で失敗したら戻す）。誤りのファイルは元の `flow.yaml`・`prompts/` のパスにして返す。いまの定義が検査を通らなくても、保存後が通れば保存できる。
- **バージョン**: `flow show` の `definition_version`（`flow.yaml` と `prompts/` の全ファイルのパスと中身のハッシュ。検査を通らなくても返る。フォルダーの形のワークスペースの定義だけで、ほかは null）。保存は、フォルダーに掛けた flock の中で、送られた `version` と照らす。
- **`flow show` の足した欄**: `definition_version`、`limits[].used_by`（その上限を遷移が数えるステップ）、`steps[].prompt.used_by`（同じ指示文のファイルを指すステップ）。定義の形は既存の `layout`（`folder`／`file`／`builtin`）。
- **終了コードと出力**: 0＝保存した、または中身が変わらない（標準出力に `unchanged`・`version`・`changes`〔`item`・`path`・`before`・`after`。指示文は中身の sha256〕・`files`）。4＝本文・対象が規則に合わない（並びの変更・`null` のステップ・受け付ける欄の外・種類が持たない上限・システム・1 ファイルの定義・シンボリックリンクを含む道筋）。5＝保存後の定義が検査を通らない（標準出力に `problems`）。6＝バージョンが違う。1＝内部の誤り。4・5・6 では何も書かない。

### サブエージェントの定義（`@名前`）

ステップの指示文に `@名前` と書くと、flywheel がその名前の定義を選び、そのステップを起動するたびに `claude --agents` で渡す（続きの会話でも毎回渡す）。仕様は `docs/features/subagent-definitions.md`。

- **定義の置き方**: `<名前>.md`（名前は `[a-z0-9][a-z0-9-]*`）。frontmatter に `name`（ファイルの名前と同じ）・`description`・必要なら `tools`・`disallowedTools`・`model`・`effort`、本文がサブエージェントへの指示になる。ほかの鍵（`skills` など）は渡らず、`flywheel flow check` が知らせる。組み込みのフローは、システムの 7 つの定義（`code-reviewer`・`design-reviewer`・`finding-verifier`・`design-deviation-verifier`・`attestation-verifier`・`pr-comment-classifier`・`claim-advocate`）だけを使う。
- **どれが使われるか**: ファイルの形は共有の `.flywheel/flows/agents/<名前>.md` を先に、無ければシステムの定義。フォルダーの形は、フローのフォルダーの `agents/<名前>.md` だけ（共有にもシステムにも落ちない。`flywheel flow copy` が、元が使う定義を `agents/` と `origin/agents/` へ写す）。
- **`@名前` の書き方**: 本文に `@code-reviewer` のように書く。フェンスのコードブロックとバッククォートで囲んだ中は拾わない（`` `@名前` `` と書けば説明だけにできる）。呼ぶ指示は指示文に自分で書く（例: Agent〔Task〕の道具の `subagent_type` にその名前を渡す）。定義の無い `@名前` は誤りではなく `flywheel flow check` の知らせ（`notices`）になり、ステップは起動する。定義の中身が壊れている（YAML が読めない・`name` の食い違い・`description` なし等）と誤りになり、実行ではそのステップが止まる。
- **差し替えと追加**: 複製したフローの `agents/<名前>.md` を書き換える（差し替え）。新しい役は、`agents/<新しい名前>.md` を足し、指示文に `@新しい名前` と書く（追加）。直したら `flywheel flow check <名前>` で確かめる。
- **レビュアーの構成の変え方**: `ticket-v2` の `self-review` の構成は指示文 `prompts/ticket-v2-self-review.md` の `@名前` で決まる（`with` の `reviewers`・`verifier` は無い）。役を外す・足すときは、指示文の `@名前` と呼ぶ文と、`agents/` の定義を合わせて直す。
- **対応のステップの指示文と定義（`ticket-v2`）**: `respond` は `prompts/ticket-v2-respond.md` を指す（出力の型 `schemas/respond-result-continue.json`・遷移は `ticket` と同じ）。コメントの取得・分類・却下を疑う確かめ・直す・試験・コミットと push・返信と解決済み・まとめのコメントの手順を指示文が持ち、スキルは呼ばない。`@pr-comment-classifier`（分類役）と `@claim-advocate`（却下を疑う役）を呼び、起動のたびにこの 2 つの定義だけが渡る。2 つの定義は、プラグイン 5.6.0 の `agents/pr-comment-classifier.md`・`agents/claim-advocate.md` の判定の基準を写し、プラグインのスキル・スクリプト・ほかのエージェントへの参照を外し、返す形（`classification`・`rejectionReason`／`verdict`・`reason`）を足したもの。`ticket`・`ticket-light` 系の `prompts/ticket-respond*.md` は変えない。足した定義の検査の規則（マージを許した AI のステップは、宛先が統合ブランチの分岐からしか入れない）は、別のタスクが「安全の線」の節に書く。
- **定義に秘密を書かない**: 定義の本文は起動の引数として claude へ渡り、実行の記録にも残る。トークン・パスワードなどは書かない。

### マージ前の確かめの指示文（ticket-v2）

`ticket-v2` の `merge-review` は、指示文 `prompts/ticket-v2-merge-review.md`（出力の型は `schemas/merge-review-result.json`。`ticket` 系の `prompts/ticket-merge-review.md` は変えない）を指す。プラグインのスキルを呼ばず、先頭を控える・宛先を確かめる・`claude-harness-run pr-merge-preflight` を待ちの引数なしで回す・PR の本文と会話を読む・`@code-reviewer`（危うさの条件で 1 回か 3 つの観点）と `@finding-verifier`（止める理由の 1 件ごと）を呼ぶ・`claude-harness-run merge-risk --ai-review done` の本文を書き直さずに PR へ残す、までを自分の文で持つ。呼ぶサブエージェントは `agents/code-reviewer.md`・`agents/finding-verifier.md` の 2 つだけで、`@名前` は指示文の本文にバッククォートなしで書く（バッククォートの中は拾わない）。入れる段（`land`・`merge`）の確かめ（先頭の一致・宛先の最新を含むこと・`forbid_default_base`）と `human-merge` は変えず、指示文はそれらに代わらない。どの段にも `allow_pr_merge` を書かない。手順と境目は `docs/features/ticket-v2.md` の「マージ前の確かめのステップ」。

### 実装のステップの指示文の差し替え（ticket-v2）

`ticket-v2` の実装の進め方は、`implement` の `prompt:` を差し替えて選ぶ。組み込みに 2 つある。

| 指示文 | 進め方 |
|---|---|
| `prompts/ticket-v2-implement.md`（システムの `ticket-v2` が指す既定） | 受入基準の結合の試験を先に書き（Red）、細かい振る舞いは TDD で 1 項目ずつ進め、受入基準の試験が Green になるまで回す |
| `prompts/ticket-v2-implement-acceptance-only.md` | 受入基準の試験を先に書いて Green にするまで実装し、受入基準の試験より細かい新しい試験は書かない（既存の試験を変更に合わせて直すことはする） |

手順（写した定義で差し替える）:

1. `flywheel flow copy ticket-v2` で複製する（上の「複製の手順」）。
2. 複製の `prompts/` には、元の定義が指す指示文（既定の `ticket-v2-implement.md`）だけが入る。差し替え先の指示文は、リポジトリの `internal/flow/assets/files/workflows/prompts/ticket-v2-implement-acceptance-only.md` を、複製の `prompts/` へ同じ名前で置く（フォルダーの形は、指示文をフォルダーの `prompts/` の中だけから読み、システムの定義へ落ちない）。そのうえで、できた `flow.yaml` の `implement` ステップの `prompt: prompts/ticket-v2-implement.md` を `prompt: prompts/ticket-v2-implement-acceptance-only.md` に書き換える。
3. `flywheel flow check <新しい名前>` で確かめ、委譲先の宣言の操作の `flow` に新しい名前を並べる。

どちらの指示文でも、受入基準の試験は必須（試験にできない基準は理由を付けて「人が確かめる」へ回せる）で、`criteria_tests`・`unverified` を返す決まりは同じ。写した定義は複製したときの中身で動き、システムの `ticket-v2` が後で変わっても自動では変わらない。

### 読み取りの口

```bash
flywheel flow list --json            # フローの一覧
flywheel flow show --json <名前>     # 1 つのフローの中身
```

どちらも**読むだけ**で、ストアを開かず、ワークスペース（`.flywheel/flow/` を含む）にファイルを作らない・変えない。出力は JSON だけ。名前は字面のまま扱い、主の AI による読み替えをしない（Codex のワークスペースでも `ticket` は `ticket`）。

`flow list` は、システムとワークスペースのフローを内部の名前の昇順に、1 つの名前につき 1 件返す（ワークスペースがシステムを置き換えていれば、ワークスペースの 1 件）。

```json
{
  "flows": [
    {
      "name": "ticket", "display_name": "標準", "source": "builtin", "kind": "builtin", "layout": "builtin",
      "path": "", "description": "…", "derived_from": null, "lineage": "ticket",
      "ok": true, "problems": [], "content_sha256": "…", "sha256": "…"
    }
  ]
}
```

- `source` は `builtin`・`workspace`、`kind` は `builtin`・`replace`・`new`、`layout` は `builtin`・`file`・`folder`。`path` はワークスペースの定義のファイル（フォルダーの形は `flow.yaml`）の絶対パスで、システムは空。
- `problems` は `{"file", "line", "message"}` の並び（`flow list`・`flow show` では、行が無い誤りの `line` は `null`。`flow check --json` は行が無いとき `0` のまま）。システムのファイルを指す `file` は、システムの中の相対パス。
- 検査を通らない定義も出し、`ok` が `false`、`description`・`content_sha256`・`sha256` が空。

`flow show` は、一覧の欄のうち `ok`・`problems` の代わりに `check`（`{"ok", "problems"}`）を持ち、`limits` と `steps` を足す。

```json
{
  "name": "my-standard", "display_name": "自分用の標準", "source": "workspace", "kind": "new", "layout": "folder",
  "path": "/…/.flywheel/flows/my-standard/flow.yaml", "description": "…", "derived_from": null, "lineage": "my-standard",
  "content_sha256": "…", "sha256": "…",
  "check": { "ok": true, "problems": [] },
  "limits": [ { "name": "self_review", "value": 1 } ],
  "steps": [
    {
      "id": "self-review", "kind": "llm", "description": "…", "engine": "claude",
      "prompt": { "path": "prompts/ticket-self-review.md", "file": "/…/prompts/ticket-self-review.md", "origin": "folder" },
      "agent": null, "select_value": "",
      "transitions": [
        {
          "outcome": "findings", "to_kind": "goto", "to": "self-review-fix", "reason": "",
          "limit": { "name": "self_review", "value": 1 }, "retry": 0,
          "exhausted": { "to_kind": "step", "to": "commit", "reason": "", "limit": null, "retry": 0, "exhausted": null }
        }
      ]
    }
  ]
}
```

- `steps` は定義の宣言順（先頭が開始ステップ）、`transitions` はステップの `on` の宣言順。`to_kind` は `step`・`goto`・`gate`・`fail`・`done`・`retry`。
- `engine`・`prompt`・`agent` は `llm` のステップの欄（ほかは `engine` が空、`prompt`・`agent` が `null`）。`select_value` は `select` のステップだけ。
- `prompt.origin` は `folder`・`workspace_shared`・`builtin`。指示文が見つからなければ `file` は空。システムの指示文は、利用者のキャッシュの置き場（macOS は `~/Library/Caches/flywheel/flow-builtin/`、Linux は `$XDG_CACHE_HOME` か `~/.cache` の下の `flywheel/flow-builtin/`）へ書き出してそのパスを返す。置き場がワークスペースの内側なら書き出さず、`file` は空。
- `agent` は `{"name", "file"}`。`file` は実行に使うプラグインの定義の絶対パス（フォルダーの `agents/` ではない。解決できなければ空）。
- ステップごとに、定義に書いてあれば値を、書いていなければ `null` を返す欄: `budget_usd`（ステップの予算の上限。USD）・`timeout`（時間の上限。Go の書き方で `30m0s`）と `timeout_seconds`（同じ値の秒数）・`contract_kind`（gate の `review`）・`observe`（gate の観測の名前。例 `pr-state`）・`run`（command の `run`。例 `quality-gate`）・`allow_pr_merge`（llm のステップだけ。キーを書いたときの真偽）。外せない線を見分ける材料は `kind`（`pull-request`）とこの 4 欄で、どのステップに錠を出すかは出力でなく画面が決める。unit 全体の予算の上限（最上位の `limits.budget_usd`）・モデル・effort は出さない。
- `subagents` は、ステップの `agent:` と、入力（`with`）の文字列に書いた `claude-harness:<名前>`（カンマ区切りで複数書ける）の並び（`agent:` が先。同じ名前は 1 つ）。各要素は `name`・`via`（`agent`・`with`）・`with_key`（`with` の入力の名前。`agent` は `null`）・`file`（プラグインの定義の絶対パス。無ければ `null`）・`copy_file`（フォルダーの形の `agents/` にある控えの絶対パス。`via` が `agent` で控えがあるときだけ。無ければ `null`）。
- `prompt.text` は指示文の全文（読めなければ `null`）。遷移の `limit` は `{"name", "value"}` で、宣言の無い上限（検査の誤り）は `value` が `null`。
- `check.problems`（一覧の `problems` も）の `line` は、行が無い誤りでは `null`（ファイルだけ）。
- 一覧と詳細の共通の欄 `version`（システムのフローだけ、動いている flywheel の版。カスタムは `null`）と `purpose`（`implement`＝タスクを実装する・`promote`＝既定ブランチへ入れる・`spec_draft`＝仕様の下書き。系統の名前が組み込みの表〔`internal/flow/purpose.go`〕に無ければ `null`）と `engine`（対象の AI。llm ステップの AI の多いほう、同数なら最初のもの。llm ステップが無い・定義を読めなければ `null`）。
- 一覧は、検査の結果として `problem_count`（誤りの件数）・`unchecked_reason`（検査を行えなかった理由。行えたなら `null`。理由は誤りの件数に数えず、そのとき `problem_count` は `null`）・`readable`（定義の構文を読めたか。`false` なら中身は読めない）も持つ。
- 一覧は、派生元の欄も持つ（`internal/flow/read_diff.go`）。`system_display_name`（同じ名前のシステムのフローの表示名。システムのフローと、システムを置き換える定義だけ。ほかは `null`）・`derived_state`（派生元の記録 `derived_from` が指すフローのいまの状態。`found`・`unreadable`〔あるが構文を読めない〕・`not_found`。記録が無ければ `null`）・`derived_changed`（複製の後に派生元が変わったか。記録の `derived_from.content_sha256` といまの派生元の `content_sha256` の比較。記録にハッシュが無い・いまの派生元の版の印を取れないときは `null`）・`diff`（派生元との差。記録が無い・この定義自身の構文を読めないときは `null`。`state` は `same`・`changed`・`unreadable`〔派生元が無い・読めない〕で、`changed` のとき `removed`・`added`・`changed` にステップの id を宣言の順に並べる）。差は、複製した時点の控え（フォルダーの `origin/` の定義と指示文）といまの定義を、ステップ 1 つの中身と、そのステップが指す指示文の中身で比べる。いまの派生元とは比べないので、flywheel を上げて派生元が変わっても、手を入れていない複製は `same` のまま（`origin/` が読めないときだけ、いまの派生元と比べる）。サブエージェントの控え（`agents/`）は比べない。`origin/` の定義が指す指示文の控えが 1 つでも無いときも、`origin/` を読めないものとして、いまの派生元と比べる。`runs_as` は、その名前で始めるときに実際に動く定義の内部の名前（ワークスペースに同じ名前の定義があればその名前、無ければ主の AI に合わせて読み替えた組み込みの名前〔`flow start`・`flow check` と同じ規則〕。一覧の `name` は字面のまま）。
- 検査を通らない定義でも、構文が読めればステップを返す。読めなければ `steps`・`limits` は空の並び。

終了コード:

| 場合 | 終了コード |
|---|---|
| JSON を出せた（検査を通らない定義がある場合・プラグインを解決できず `ok` が `false` の場合を含む） | 0 |
| `flow show` の名前がワークスペースにもシステムにも無い・名前の規則に合わない | 0 以外（標準出力に何も出さない） |
| ワークスペースの定義の置き場を読めない | 0 以外（標準出力に JSON を出さない） |

### 重いステップを順番に通す（枠）

試験やビルドのような重いステップを何本も並べると機械が詰まる、というプロダクトは、枠を宣言する。リポジトリに `.claude-harness/slots.json` を置く。

```json
{
  "slots": { "heavy-check": 1 },
  "commands": { "quality-gate": "heavy-check", "repo-quality-gate": "heavy-check", "promotion-gate": "heavy-check" }
}
```

- `slots` は、枠の名前と、機械の全体で同時に動かす本数。`commands` は、システムのフローのステップが呼ぶスクリプトの名前（定義の `run`）に、枠を割り当てる。上の例では、品質ゲートと昇格前の検査が、同じ機械のどのワークスペースの実行とも合わせて 1 本ずつ順に動く。
- 複製したフローでは、ステップに `slot: <名前>` を書いてもよい（`command` と `llm` のステップ。AI のステップにも書ける）。本数は同じく `slots` で決める。
- 宣言を置かなければ、何も変わらない。順番を待っている実行は、状況に「queued for slot …」と出る。待ちはステップの時間の上限に数えない。
- 枠は名前と数だけで、試験に限らない（ビルド・コンテナの起動・外部の利用枠にも使える）。AI のエージェントがステップの中で自分で回すコマンドは、枠の外。

### 安全の線

次の 2 つは別の道で、守り方が違う。

- **既定ブランチへ入れる経路は人の承認の後だけ。**
- **統合ブランチへは flywheel の確かめ（LLM の確かめと、PR の先頭の一致）の後に入る。** 人の承認は挟まない。

**flywheel が守る範囲**:

1. 既定ブランチへ入れる経路（既定ブランチ宛ての PR を入れる `land` と反映）は、完了と反映の承認の後にしか通らない（core が持ち、定義からは外せない）。定義の検査では、ゲートの解決（`$gate.approved_ref`）を経ず、ステップの出力から先頭を受けられる `land` は、`forbid_default_base: true` で既定ブランチ宛ての PR を入れないステップだけ。
2. 統合ブランチへ入れる経路は 2 つあり、どちらも人の承認は挟まず、`land` が PR の先頭の一致を確かめて入れる。
   - **ふだんの道（統合先を使う課題のタスク）**: LLM の確かめは core の完了の検証。core がチェックを確かめてから、レビュー待ちへ `land` と検証した先頭（`approved_ref`。検証の後に宛先の取り込みだけで先頭が動いたときは、その先頭）を返し、レビュー待ちからの `land` ステップが入れる。`merge-review`・`merge` は通らないので、複製の `merge-review` の指示文を直してもこの道には効かない。
   - **レビュー待ちから `ready` で進む道**: LLM の確かめは確かめのステップ（`merge-review`。`llm`）。`approve` を返した後、機械のステップ（`merge`。`land`）が、PR の先頭が確かめた先頭（`reviewed_head`）と一致し、宛先が既定ブランチでないことなどを確かめて入れる（上の「統合ブランチへ入れるステップ」）。
3. ワークスペースの定義（ファイルの形・フォルダーの形）に `allow_pr_merge` を書くと、値が true でも false でも定義の検査の誤り。
4. システムの定義も `allow_pr_merge` を書かず、PR を入れるのは機械のステップ（`pull-request` の `land`）だけ。どのフローの `llm` のステップにも `gh pr merge` の拒否が渡る（`merge` が `llm` だった定義の写しで始めた実行を除く。上の「引数の受け方」）。
5. **マージを許した AI のステップへは、宛先が統合ブランチの分岐からしか入れない**（定義の検査。`workflow/mergeentry.go`）。`allow_pr_merge: true` の `llm` のステップへ入る遷移は、`value` が `$steps.<id>.base_kind` の `select` の `integration` の分岐からだけ許す。`default` の分岐・ゲート・ほかのステップから入る遷移が 1 本でもあれば誤り。境界は厳しく倒す。
   - 入る遷移が 1 本も無い段に書いたら誤り。フローの最初の段は、実行を始めるだけで（遷移なしで）入るので、integration の分岐から戻る遷移があっても誤り。
   - `<id>` はどのステップでもよい（宛先の種類を調べる `resolve` に限らない）。段の種類は問わず、`select` の `value` がその形で、入る分岐のキーが `integration` かだけを見る。
   - 同じ `select` の `integration` と `default` の両方が同じ段へ向く定義は、`default` からも入るので誤り。
   - 分岐の書き方は、ステップへの遷移（`integration: merge`）でも goto（`integration: { goto: merge }`）でもよい（見るのは値の形と分岐のキーだけ）。上書きの付け替えで到達できなくなったステップ（`skipped_steps`）には当てない（入る遷移が無いのは付け替えの結果で、到達の検査と同じ扱い）。
   - 誤りの文には、ステップの名前・入る遷移の出どころの段の ID・分岐のキー（出どころが `select` のとき。例: `default`）を入れる。入る遷移が無い誤りの文には、ステップの名前と、入る遷移が無いことを入れる。
   - `allow_pr_merge` が偽・無しの段には当てない。3 の規則（ワークスペースの定義に `allow_pr_merge` を書くこと自体が誤り）は残り、これは足した規則。入れる段（`land`・`merge`）と規則 7・その例外は変えない。文法が `allow_pr_merge` を受けるすべての定義に当たり、試験の定義も免除しない（`allow_pr_merge: true` の試験の定義は、その段へ入る遷移を `select` の `integration` の分岐だけにしてある。ワークスペースの定義に足した `allow_pr_merge` の写しを読み込む試験は、`testdata/workspace-flows/hello-route.yaml` を使う）。
   - 理由: 人の承認なしに既定ブランチへ届く並び（マージを許した AI のステップが既定ブランチ宛てでも呼ばれる）を、指示文の宛先の確かめだけに頼らず、定義の検査で書けなくするため。

**GitHub のブランチ保護に任せる範囲**: `llm` のステップに渡す拒否は、コマンドの形で当てる柵で壁ではない（`gh api`・別の形の `git push` などは抜けられる。上の「引数の受け方」）。柵の外で、スクリプトやエージェントが勝手に PR を入れる・既定ブランチへ push する抜け道は、flywheel では塞がない。塞ぎたいときは、GitHub のブランチ保護を設定する。

定義の検査の規則 7（入れるステップが受け取る先頭の出どころ）に足した例外の対象・許す形・許さない形・理由は、上の「写した後に振る舞いを変えた点」の中の「規則 7 の例外: 既定ブランチ宛てを拒む `land` は、直前の確かめのステップの出力から先頭を受けてよい」にある。
