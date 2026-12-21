package cli

// usageText は `flywheel --help` / `-h` / `help` が標準出力へ出す使い方の説明。
// コマンドと共通フラグの一覧は docs/features/m1-core.md の §IF / API を正本とする。
const usageText = `flywheel - flywheel の core を操作する CLI

使い方:
  flywheel <コマンド> [引数] [フラグ]

共通フラグ:
  --workspace <dir>   ワークスペースのディレクトリ（既定: FLYWHEEL_WORKSPACE → カレントディレクトリ）
  --json              出力を JSON にする
  共通フラグはコマンドの後ろに置く（例: flywheel init --workspace <dir>）

コマンド:
  init
  create --title <t> [--description <d>] [--done-criteria <c>] [--urgency <高|中|低>] [--spec <パス>] [--spec-base <パス>] [--requirement <RQ-ID>] [--request-file <パス>]
            （--spec＝仕様の文書の場所。ワークスペースから見た相対のパス。ファイルはまだ無くてもよい）
            （--spec-base＝仕様の下書き〔.flywheel/specs/ の下〕が置き換える元の文書の場所。リポジトリの中の相対のパス）
            （--requirement＝作る課題が指す要求の記録。無い記録と解決済みの記録は指せない）
            （--request-file＝要求の文書にするファイル。ワークスペースから見た相対か絶対のパス。読めない・通常のファイルでない・
            空か空白だけ・UTF-8 でない・NUL を含む・60,000 文字超は validation_failed。--requirement とは同時に指定できない）
  requirement create --title <t>   （要求の記録を作り、ID と証跡の場所を返す。--request-file <パス> を付けると、そのファイルの本文を要求の文書として持たせる（検査は create と同じ）。題名は 200 文字以内。証跡のファイルは作らない。
            対話の欄から実行すると会話を持つ記録になる）
  close-issue <C-ID|RQ-ID>   （条件を満たした Issue のクローズを再試行する）
  show <ID> [--plan]   （<ID>＝課題の ID〔C-<n>〕と操作の ID〔OP-<n>〕の両方を受ける。--plan は課題の ID だけで使える）
            （操作の ID では、操作の種類・どの課題のものか・マージの対象〔リポジトリ・マージ先のブランチ・PR〕・いまの状態を出す）
            （--plan＝最新の計画の方針・問いと推奨・タスクのツリー・予算の見込み・統合先を使うかを出す）
  list [--status <状態>]
  edit <ID> [--title <t>] [--description <d>] [--done-criteria <c>] [--urgency <高|中|低>]
            [--headline <h>] [--context <c>] [--expected <json>] [--actual <json>]
            [--non-goals <json>] [--figure <mermaid>]   （上の 6 つは空文字を渡すとその欄を NULL にする）
            [--spec <パス>]   （仕様の文書の場所。空文字を渡すと消す）
            [--spec-base <パス>]   （置き換える元の文書の場所。空文字を渡すと消す）
  classify (<ID> --priority <P0|P1|P2|P3|P4> | --auto [<C-ID>])
  plan (<ID> (--file <path> | --stdin) | --auto [<C-ID>])
  submit <ID>
  verify (<ID> --result <met|not_met|uncertain> [--question <q>] | --auto [<C-ID>])
  hold <ID> [--question <q>] [--kind <human|parent_direct>]   （parent_direct＝対話のセッションの親が直接行う課題の保留）
  complete-direct <ID> --artifact <参照>... [--note <s>]   （親が直接行った作業を成果物の参照つきで記録し、完了確認待ちへ進める。PR は URL で渡し、先にマージしておく）
  task mark-done <T-ID> --pr <PR の URL>   （引き取り中のタスク 1 つを成果物の PR つきで済みにする。課題の完了の検証はいつもどおり走る）
  task set-flow <T-ID> --operation <操作の id> --reason <理由> [--relayed --session <s> --quote <q>]   （未着手のタスクの操作とフローを付け替える。計画の承認と枠は変えない。作業中・済みのタスクは不可。サイクルは始めない）
  answer <ID> ((--answer <a> [--replan] | --option <識別> [--answer <a>]) [--hold <H-ID>] | (--choice <Q番号>=<選択肢の番号> | --text <Q番号>=<文>)...) [--relayed --session <s> --quote <q>]
  answer <OP-ID> --option <fix|rerun|abort> [--answer <文>] [--relayed --session <s> --quote <q>]   （完了の課題の、承認済みの反映の操作に付いた問いへの回答。上げる依頼が検査の失敗で止まったときの「直す・やり直す・やめる」。選択肢は status に出る。fix・rerun は選択と文を上げる依頼へ返し、abort は上げる依頼を取り消して承認待ちへ戻す。本人確認は保留への回答と同じ）
            （--hold＝回答する保留の ID。開いている保留が 2 つ以上の課題では必須。ID は flywheel show・status に出る）
            （--option＝選択肢つきの問いの、選ぶ選択肢の識別。選んだ見出しが回答の文になる（--answer も付けると、見出しの後に改行してその文が続く）。--replan とは併用できない）
            （--choice・--text＝計画の承認待ちの問いへの答え。推奨と違う選択肢か文の答えがあれば、課題を分類済へ戻して計画を作り直す）
            （下書きの問いの保留と、回数の上限に達した後の問いの保留へは --option answer。上限の後の保留では下書きを書き直さず、答えを合わせて計画へ進む。推奨と違う答えは --choice・--text を付ける: --option answer [--choice <Q番号>=<選択肢の番号>]... [--text <Q番号>=<文>]... [--hold <H-ID>]。付けない問いは推奨を答える）
            （下書きの問いの保留への --option answer では、--choice・--text と --answer（添え書き）を一緒に渡せる。
              下書きづくりの保留の answer・retry の添え書き（2000 文字まで）は、次の下書きづくりの実行へ渡る。proceed・skip の添え書きは回答の文にだけ残る。回数の上限の後の answer の添え書きは、書き直さずに計画を作る AI へ渡る）
            （--replan＝範囲・方針・達成条件が変わる回答の印。委譲を再開せず、計画を作り直して計画の承認待ちへ戻す。進行中・検証中の保留だけ）
  approve <ID> [--hold-release | --reopen] [--relayed --session <s> --quote <q>]
            （--reopen＝OP-ID だけ。検証の後に動いた head が取り込みだけとも中身の変更とも確かめられず人間待ちの release について、
              承認せず課題を完了から検証中へ戻して検証し直す）
  reject <ID> --reason <r> [--field <issues|expected|non_goals|figure>]... [--relayed --session <s> --quote <q>]
  pass <C-ID> [--reason <r>] [--relayed --session <s> --quote <q>]   （提案を見送る。分類済へ戻して P4 にする。サイクルは始めない）
  priority <C-ID> <P0|P1|P2|P3|P4> [--relayed --session <s> --quote <q>]   （分類した後の課題の優先度を変える。状態は変えない。未分類は classify。サイクルは始めない）
  withdraw <C-ID> --reason <r> [--relayed --session <s> --quote <q>]
  budget <C-ID> --impl-usd <額> [--review-usd <額>] [--relayed --session <s> --quote <q>]
  budget <C-ID> --limit <額> [--relayed --session <s> --quote <q>]
  learn [<C-ID>]
  improve
  op add <C-ID> --kind <release|delete|external_send|other> --summary <s> [--ref <r>]
  op exec [<OP-ID> | --challenge <C-ID>]   （--challenge はその課題の承認済みの release だけを実行し、他の課題の承認待ちの release を片付けない）
  dep add <C-ID> <依存先の C-ID>...
  dep rm <C-ID> <依存先の C-ID>...
  bind <C-ID> <owner/repo#番号>   （取り込み元の Issue の無い課題を、open の GitHub Issue に紐づける。宣言の取り込み元のリポジトリだけ）
  unbind <C-ID>   （紐づけを外す）
  settings set [--auto-cycle <on|off>] [--cycle-budget-usd <n>] [--max-run-budget-usd <n>] [--max-parallel-runs <n>] [--size-budget <S|M|L>.<impl|review>=<n>]... [--autonomy <cautious|standard|delegated>] [--flow <フローの内部の名前>]... [--relayed --session <s> --quote <q>]
            （自動でサイクルを始めるか・サイクル 1 回の上限・1 回の実行の上限・大きさごとの実装・レビューの枠・自走のモード（控えめ・標準・任せる。supervisor が書いてあれば揃えて差し替える）を .flywheel/agent.json に書き、そのファイルだけをコミットする。push しない）
            （--flow は計画で使うフローの選択を .flywheel/connectors.json に書く。繰り返せて、渡した一覧が選択の全体。古い名前も受ける。1 つだけ選ぶと、その後に計画する作業はすべてそのフローになる。
              選べるのは標準の実装・重い実装・検査を通る自作の実装用のフロー・宣言の操作がすでに指すフロー。外したフローの操作は消さず "plan": false の印を付ける。
              agent.json の欄と同じ実行には使えない。次に作る計画から効き、承認待ち・承認済みの計画と動いている作業は変わらない）
  connectors add-flow-operation --connector <委譲先の ID> --flow <フローの内部の名前> [--operation <操作の ID>] [--relayed --session <s> --quote <q>]
            （form: flow の委譲先の操作の末尾に、そのフローを動かす操作を 1 つ .flywheel/connectors.json へ足し、そのファイルだけをコミットする。push しない。
              --flow はワークスペースか組み込みにあり flow check を通るもの。--operation を省くと操作の ID はフローの内部の名前。同じ ID・同じフローの操作がすでにあれば足さない）
  goal list [--status <active|withdrawn|all>]   （目標の一覧。既定は active）
  goal add --statement <文> [--due <YYYY-MM-DD>] [--relayed --session <s> --quote <q>]   （目標を足す）
  goal edit <G-ID> [--statement <文>] [--due <YYYY-MM-DD> | --clear-due] [--relayed --session <s> --quote <q>]   （目標の文・期限を直す）
  goal withdraw <G-ID> --reason <理由> [--relayed --session <s> --quote <q>]   （目標を取り下げる。記録は残る）
  goal link <C-ID> <G-ID> [--relayed --session <s> --quote <q>]   （課題に目標を付ける。取り下げた目標は付けられない）
  goal unlink <C-ID> <G-ID> [--relayed --session <s> --quote <q>]   （課題から目標を外す）
  provisional list [--all]   （SV の仮決めのうち、確かめていない見てほしいものを記録した順に並べる。--all は記録だけのものと確かめ済みも含む全部で、区分で見分ける。読み取りだけ）
  provisional confirm <PD-ID> [--relayed --session <s> --quote <q>]   （仮決めを 1 件認める。本人確認は answer と同じ。仕事の状態は変わらない）
  provisional correct <PD-ID> --text <直しの文> [--relayed --session <s> --quote <q>]   （仮決めを 1 件直す。本人確認は answer と同じ。完了した課題は直しの課題を作り、取り下げた課題は記録だけ）
  status
  version   （動いているバイナリのコミットとストアのスキーマの版）
  update [--check | --download-to <dir>] [--version <vX.Y.Z>] | update --forget-workspace <dir>   （共通インストールの更新・配布版の確認・別ディレクトリへの取得）
  log [<ID>]
  ingest [<指定>...] [--source <id>]   （<指定> は <owner>/<repo>#<番号> か番号。選んだ Issue だけを課題にする）
  mark-read <C-ID>
  runs [<C-ID>] [--open]
  metrics [--since <YYYY-MM-DD>] [--until <YYYY-MM-DD>] [--compare <C-ID>]
  metrics flows [--since <YYYY-MM-DD>] [--until <YYYY-MM-DD>] [--repo <owner/name>]... [--flow <名前>]...   （タスクのフローの実績を、版ごと・ステップごとに並べる。--repo・--flow は複数回指定でき、どれかに一致するもの）
  benchmark results [--set default|full] [<識別>]   （ベンチマークの成績を、題材の組と版ごとの表で、実行 × フロー ごとに並べる。<識別> を指定すると題材ごとの結果も出す。読み取りだけ）
  cycle [--trigger <t>] [--side plan|exec|retro] [--detach]   （--side＝その側だけ。無ければ進むものがある側を並べて回す。--detach＝サイクルを切り離して始め、始まったらすぐ戻る）
  cycle status   （計画の側・実行の側・振り返りの側の様子と、走っているサイクルの様子。走っていなければ最後のサイクルの終わり方）
  cycle stop [--side plan|exec|retro]   （走っているサイクルに止める指示を残す。--side が無ければ走っているすべての側。本人確認は要らない。委譲先の実行は取り消さない）
  run [<C-ID>]
  slot clear <SL-ID>
  benchmark start --flows <名前,…> --set default|full --budget-usd <額> [--relayed --session <s> --quote <q>]   （選んだフローを同じ題材で回して比べる実行を始め、識別を返す。端末か --relayed が要る）
  benchmark status [<識別>]   （フローごとの終わった試行の数・状態・止めた理由・いま回している題材・費用の累計と上限）
  benchmark stop <識別>   （走っている試行を取り消して止める。終わった試行の結果は残る）
  benchmark resume <識別> [--budget-usd <額>] [--relayed --session <s> --quote <q>]   （止めた・中断した実行を続きから回す。端末か --relayed が要る。費用の上限で止めた実行は --budget-usd が要る）
  export --out <path>
  import --in <path>
  serve [--port <n>] [--fleet <path>]
  flow start --permission-mode <default|acceptEdits|auto> --delegated-run <id> [--input <名前>=<値>]... [--budget-usd <額>] [--stop-before-pull-request] <フローの名前>   （内部向け。フローを始める。ワークスペースの .flywheel/flows/<名前>.yaml か <名前>/flow.yaml があればそれ、無ければシステム。--budget-usd は仕様の下書きフローだけ。--stop-before-pull-request は最初の pull-request のステップに入る前で終える。標準出力は接続契約（版 1）の JSON）
  flow status <実行の識別>   （内部向け）
  flow resume [--unit <u>] [--input <選んだもの>] [--note <文>] [--approved-ref <コミット>] --permission-mode <default|acceptEdits|auto> --delegated-run <id> <実行の識別>   （内部向け）
  flow approve [--unit <u>] --input <選んだもの> [--note <文>] [--permission-mode <default|acceptEdits|auto>] <実行の識別>   （内部向け。フローの実行の、人がターミナルで答える関門を解く。自分のターミナルから実行し、確認に実行の識別を入力する。端末が無ければ断る。--permission-mode は、実行に記録が無いときに指定する。保留への回答で解くときは flywheel が --owner-hold <H-n> --permission-mode <値> --delegated-run <id> で呼び、値はその保留へのオーナーの回答から読む）
  flow cancel <実行の識別>   （内部向け）
  flow export <フローの名前>   （システムのフローの定義〔YAML だけ。指示文は書き出さない〕を .flywheel/flows/<名前>.yaml へ書き出す。そのファイルか <名前>/flow.yaml が既にあれば上書きせず誤り）
  flow copy [--name <内部の名前>] [--display-name <表示名>] [--json] <元のフローの名前>   （システムかワークスペースのフローを、指示文とサブエージェントの定義の控えごと .flywheel/flows/<新しい名前>/ へ複製して、その絶対パスを出す。--json なら、新しい内部の名前・表示名・絶対パス・写した指示文の本数を JSON で出す。
            元の名前は委譲と同じ探し方で、ワークスペースが先、無ければシステム。名前を省くと <元の名前>-copy・-copy-2…、表示名を省くと「<元の表示名> のコピー」・「<元の表示名> のコピー 2」…。
            元が検査を通らない・名前か表示名が使えないときは、何も作らずに 1。使っている名前は上書きしない。agents/ と origin/ は控えで、実行・検査・ハッシュに使わない。Git へはコミットしない）
  flow skill-import [--name <スキルの名前>] [--json] <フローの名前> <スキルのフォルダー>   （組織のスキル〔直下に SKILL.md を持つフォルダー〕を、フォルダーの形のカスタムのフローの .flywheel/flows/<フロー>/skills/<名前>/ へコピーし、flow.json の skills にコピー元の場所・中身のハッシュ・時刻・flywheel の版を記録する。
            名前は省けばコピー元のフォルダーの名前〔英小文字で始まり、英小文字・数字・- だけ。合わなければ --name〕。隠しファイルも写し、除くのは .git と .DS_Store だけ。相対パス・中身・実行権限を保つ。
            結果に、取り込んだ場所・コピーしたファイルの一覧・知らせ・ステップに書く 1 行〔skills: [<名前>]〕を出す〔--json は同じ内容を JSON 1 つで〕。コピー元の場所にバージョンらしい要素〔5.6.0・v1.2 など〕があれば「更新を知らせられない場所」と知らせる〔取り込みは成功する〕。
            システムのフロー・1 ファイルの形・無いフロー・コピー元が無い／SKILL.md が無い／シンボリックリンクを含む／合計が 10 MiB を超える・同じ名前のスキルが既にある・flow.json が壊れているときは、何も変えずに 1。画面の保存と同じ鍵が取られていれば、空くまで待つ。
            flow.json が無いフローには新しく作る〔skills の記録だけ。表示名は内部の名前のまま〕。flow.yaml・prompts/ は書き換えず、Git へコミットせず、中のスクリプトは動かさない。信頼できるスキルだけを取り込む。中身を入れ替えるには skills/<名前>/ と flow.json の記録を消して取り込み直す）
  flow save <フローの名前>   （内部向け。画面の保存の口。標準入力の JSON 1 つ〔version・steps・limits〕で、フォルダーの形のワークスペースの定義 .flywheel/flows/<名前>/ の、ステップの prompt が指す prompts/ のファイルと、flow.yaml の budget_usd・timeout・limits の値だけを直す。
            保存後の定義をシステムと同じ検査にかけ、通ったときだけ書く。並びの変更・システムのフロー・1 ファイルの定義・シンボリックリンクを含む道筋・違う version は何も書かずに断る〔終了コード 4・5・6〕。Git へはコミットしない）
  flow check [<フローの名前>...]   （定義をシステムと同じ検査にかける。名前が無ければ .flywheel/flows/*.yaml と */flow.yaml をすべて。
            ワークスペースに置いていない名前はシステムを検査する。すべて通れば 0、1 つでも通らなければ 1。--json で定義ごとの結果を JSON にする。
            複製したフローの派生元より新しい標準が出ていれば、テキストのその定義の行に「派生元より新しい標準が出た（<元の名前>）」と添える。知らせは結果と終了コードを変えず、複製は書き換えない）
  flow list --json   （システムとワークスペースのフローの一覧を JSON で出す。表示名・出どころ・置き場の形・派生元・用途・対象の AI・検査の結果・ハッシュを返す。
            各件の upstream_newer は、複製の派生元より新しい標準が出ていれば true〔出ていない・比べられないときは false〕。
            読むだけで、ワークスペースに何も書かない。検査を通らない定義があっても 0）
  flow show --json <フローの名前>   （フロー 1 つのステップ（予算・時間の上限・外せない線の材料・サブエージェントを含む）・行き先・戻りの上限・指示文の場所と全文・検査の結果・ハッシュを JSON で出す。名前は読み替えない。
            読むだけ。検査を通らなくても 0。名前がワークスペースにもシステムにも無ければ、何も出さずに 1。
            システムの指示文は、利用者のキャッシュの置き場へ書き出して、そのパスを返す。置き場がワークスペースの内側なら書き出さず、パスは空。
            upstream_newer は flow list と同じ）

approve・reject・answer・budget・ingest <指定> は、成立した後に、いま始められるものがあればサイクルを 1 回始める
（--no-cycle か宣言の auto_cycle が偽なら始めない。結果は --json のキー cycle の started と reason）。
approve は、宣言の auto_cycle が偽でも、承認した課題に承認済みで未実行の release があれば、サイクルは始めずにその課題の release だけを流す
（取り込み・分類・計画・委譲は動かさず、他の課題にも触れない。--no-cycle なら流さない。結果は --json のキー cycle.release_only）。

--relayed は、人間と会話しているエージェントが会話で受けた操作を記録する口（端末での確認は行わない。
--session は会話の識別、--quote は発言の要旨で、どちらも必須）。
選択肢つきの問いへの回答（answer --option）は、オーナーの発言を、選択肢の識別に直して記録する。どの選択肢か決められないときは、記録せずに確かめる。

詳細は docs/features/m1-core.md・docs/features/m3-invoker-delegation.md・docs/features/m4.5-learning-and-self-improvement.md を参照。
`
