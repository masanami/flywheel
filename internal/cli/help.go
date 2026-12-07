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
  create --title <t> [--description <d>] [--done-criteria <c>] [--urgency <高|中|低>] [--spec <パス>] [--spec-base <パス>] [--requirement <RQ-ID>]
            （--spec＝仕様の文書の場所。ワークスペースから見た相対のパス。ファイルはまだ無くてもよい）
            （--spec-base＝仕様の下書き〔.flywheel/specs/ の下〕が置き換える元の文書の場所。リポジトリの中の相対のパス）
            （--requirement＝作る課題が指す要求の記録。無い記録と解決済みの記録は指せない）
  requirement create --title <t>   （要求の記録を作り、ID と証跡の場所を返す。題名は 200 文字以内。証跡のファイルは作らない。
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
  complete-direct <ID> --artifact <参照>... [--note <s>]   （親が直接行った作業を成果物の参照つきで記録し、完了確認待ちへ進める）
  task mark-done <T-ID> --pr <PR の URL>   （引き取り中のタスク 1 つを成果物の PR つきで済みにする。課題の完了の検証はいつもどおり走る）
  answer <ID> ((--answer <a> [--replan] | --option <識別> [--answer <a>]) [--hold <H-ID>] | (--choice <Q番号>=<選択肢の番号> | --text <Q番号>=<文>)...) [--relayed --session <s> --quote <q>]
            （--hold＝回答する保留の ID。開いている保留が 2 つ以上の課題では必須。ID は flywheel show・status に出る）
            （--option＝選択肢つきの問いの、選ぶ選択肢の識別。選んだ見出しが回答の文になる（--answer も付けると、見出しの後に改行してその文が続く）。--replan とは併用できない）
            （--choice・--text＝計画の承認待ちの問いへの答え。推奨と違う選択肢か文の答えがあれば、課題を分類済へ戻して計画を作り直す）
            （下書きの問いの保留へは --option answer。推奨と違う答えは --choice・--text を付ける: --option answer [--choice <Q番号>=<選択肢の番号>]... [--text <Q番号>=<文>]... [--hold <H-ID>]。付けない問いは推奨を答える）
            （下書きの問いの保留への --option answer では、--choice・--text と --answer（添え書き）を一緒に渡せる。
              下書きづくりの保留の answer・retry の添え書き（2000 文字まで）は、次の下書きづくりの実行へ渡る。proceed・skip の添え書きは回答の文にだけ残る）
            （--replan＝範囲・方針・達成条件が変わる回答の印。委譲を再開せず、計画を作り直して計画の承認待ちへ戻す。進行中・検証中の保留だけ）
  approve <ID> [--hold-release | --reopen] [--relayed --session <s> --quote <q>]
            （--reopen＝OP-ID だけ。検証の後に動いた head が取り込みだけとも中身の変更とも確かめられず人間待ちの release について、
              承認せず課題を完了から検証中へ戻して検証し直す）
  reject <ID> --reason <r> [--field <issues|expected|non_goals|figure>]... [--relayed --session <s> --quote <q>]
  pass <C-ID> [--reason <r>] [--relayed --session <s> --quote <q>]   （提案を見送る。分類済へ戻して P4 にする。サイクルは始めない）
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
  followup list [--status <open|done|dropped|all>] [--challenge <C-ID>]   （フォローアップの一覧。既定は未だけ）
  followup done <F-ID>... --note <確かめた結果>   （済みにする。本人確認は要らない）
  followup drop <F-ID>... --reason <理由> [--relayed --session <s> --quote <q>]   （捨てる）
  followup promote <F-ID> [--preview] [--new-challenge] [--budget-impl-usd <額>] [--budget-review-usd <額>] [--raise-limit <額>] [--relayed --session <s> --quote <q>]   （元の課題のタスクか新しい課題に上げる。1 回に 1 件）
  settings set [--auto-cycle <on|off>] [--cycle-budget-usd <n>] [--max-run-budget-usd <n>] [--size-budget <S|M|L>.<impl|review>=<n>]... [--relayed --session <s> --quote <q>]
            （自動でサイクルを始めるか・サイクル 1 回の上限・1 回の実行の上限・大きさごとの実装・レビューの枠を .flywheel/agent.json に書き、そのファイルだけをコミットする。push しない）
  goal list [--status <active|withdrawn|all>]   （目標の一覧。既定は active）
  goal add --statement <文> [--due <YYYY-MM-DD>] [--relayed --session <s> --quote <q>]   （目標を足す）
  goal edit <G-ID> [--statement <文>] [--due <YYYY-MM-DD> | --clear-due] [--relayed --session <s> --quote <q>]   （目標の文・期限を直す）
  goal withdraw <G-ID> --reason <理由> [--relayed --session <s> --quote <q>]   （目標を取り下げる。記録は残る）
  goal link <C-ID> <G-ID> [--relayed --session <s> --quote <q>]   （課題に目標を付ける。取り下げた目標は付けられない）
  goal unlink <C-ID> <G-ID> [--relayed --session <s> --quote <q>]   （課題から目標を外す）
  status
  version   （動いているバイナリのコミットとストアのスキーマの版）
  update [--check | --download-to <dir>] [--version <vX.Y.Z>] | update --forget-workspace <dir>   （共通インストールの更新・配布版の確認・別ディレクトリへの取得）
  log [<ID>]
  ingest [<指定>...] [--source <id>]   （<指定> は <owner>/<repo>#<番号> か番号。選んだ Issue だけを課題にする）
  mark-read <C-ID>
  runs [<C-ID>] [--open]
  metrics [--since <YYYY-MM-DD>] [--until <YYYY-MM-DD>] [--compare <C-ID>]
  cycle [--trigger <t>] [--detach]   （--detach＝サイクルを切り離して始め、始まったらすぐ戻る）
  cycle status   （走っているサイクルの様子。走っていなければ最後のサイクルの終わり方）
  cycle stop   （走っているサイクルに止める指示を残す。本人確認は要らない。委譲先の実行は取り消さない）
  run [<C-ID>]
  slot clear <SL-ID>
  export --out <path>
  import --in <path>
  serve [--port <n>] [--fleet <path>]
  flow start --permission-mode <default|acceptEdits|auto> --delegated-run <id> [--input <名前>=<値>]... [--budget-usd <額>] <フローの名前>   （内部向け。フローを始める。ワークスペースの .flywheel/flows/<名前>.yaml があればそれ、無ければ組み込み。--budget-usd は仕様の下書きフローだけ。標準出力は接続契約（版 1）の JSON）
  flow status <実行の識別>   （内部向け）
  flow resume [--unit <u>] [--input <選んだもの>] [--note <文>] [--approved-ref <コミット>] --permission-mode <default|acceptEdits|auto> --delegated-run <id> <実行の識別>   （内部向け）
  flow approve [--unit <u>] --input <選んだもの> [--note <文>] [--permission-mode <default|acceptEdits|auto>] <実行の識別>   （内部向け。フローの実行の、人がターミナルで答える関門を解く。自分のターミナルから実行し、確認に実行の識別を入力する。端末が無ければ断る。--permission-mode は、実行に記録が無いときに指定する。保留への回答で解くときは flywheel が --owner-hold <H-n> --permission-mode <値> --delegated-run <id> で呼び、値はその保留へのオーナーの回答から読む）
  flow cancel <実行の識別>   （内部向け）
  flow export <フローの名前>   （組み込みのフローの定義〔YAML だけ。指示文は書き出さない〕を .flywheel/flows/<名前>.yaml へ書き出す。既にあれば上書きせず誤り）
  flow check [<フローの名前>...]   （定義を組み込みと同じ検査にかける。名前が無ければ .flywheel/flows/*.yaml をすべて。
            ワークスペースに置いていない名前は組み込みを検査する。すべて通れば 0、1 つでも通らなければ 1。--json で定義ごとの結果を JSON にする）

approve・reject・answer・budget・ingest <指定>・followup promote は、成立した後に、いま始められるものがあればサイクルを 1 回始める
（--no-cycle か宣言の auto_cycle が偽なら始めない。結果は --json のキー cycle の started と reason）。
approve は、宣言の auto_cycle が偽でも、承認した課題に承認済みで未実行の release があれば、サイクルは始めずにその課題の release だけを流す
（取り込み・分類・計画・委譲は動かさず、他の課題にも触れない。--no-cycle なら流さない。結果は --json のキー cycle.release_only）。

--relayed は、人間と会話しているエージェントが会話で受けた操作を記録する口（端末での確認は行わない。
--session は会話の識別、--quote は発言の要旨で、どちらも必須）。
選択肢つきの問いへの回答（answer --option）は、オーナーの発言を、選択肢の識別に直して記録する。どの選択肢か決められないときは、記録せずに確かめる。

詳細は docs/features/m1-core.md・docs/features/m3-invoker-delegation.md・docs/features/m4.5-learning-and-self-improvement.md を参照。
`
