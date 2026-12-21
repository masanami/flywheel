# 対話の実行（`claude -p --output-format stream-json`）の出力の写し

実物の実行エンジン（claude 2.1.330）を 1 回ずつ起動して取った出力。形は実物のまま、会話に関係しない長い項目（`init` の道具・スキル・プラグインの一覧など）と環境の固有値は省いてある。

- 起動の引数: `-p --session-id <UUID> --output-format stream-json --verbose --max-turns <n> --max-budget-usd <額> --allowedTools Read Grep Glob Bash --permission-mode default`。2 通目は `--session-id` の代わりに `--resume <UUID>`。`--verbose` が無いと `stream-json` の出力は始まらない。発言の途中の断片を流す `--include-partial-messages` は付けていない。
- `chat_stream_success.jsonl`: 1 通目。道具（`Bash`）を 2 回実行し（1 回は成功、1 回は終了コード 127 で失敗）、最後に文で返す。
  - 会話の始まりの行: `type: system`・`subtype: init`（`session_id` を持つ）。
  - 発言: `type: assistant` の `message.content[]` の `type: text`。
  - コマンドの実行: `type: assistant` の `content[]` の `type: tool_use`（`name`・`input.command`・`id`）。その結果は `type: user` の `content[]` の `type: tool_result`（`tool_use_id`・`is_error`）。
  - 終わりの行: `type: result`（`subtype: success`・`is_error`・`num_turns`・`stop_reason`・`terminal_reason`・`total_cost_usd`）。
- `chat_stream_resume.jsonl`: 2 通目（`--resume`）。続きでも先頭に `system` / `init` の行が出る。
- `chat_stream_session_lost.jsonl`・`chat_stream_session_lost.stderr.txt`: 存在しない会話の識別を `--resume` したときの出力（終了コード 1）。標準出力は終わりの行 1 行だけ（`subtype: error_during_execution`・`is_error: true`・`errors` に `No conversation found with session ID: <UUID>`）、標準エラーにも同じ文言が出る。

## 会話の単位の起動（`--input-format stream-json` と `--permission-prompts host`）の出力の写し（claude 2.1.332）

対話の欄の作り替え（機能仕様 `docs/features/chat-session.md`）の土台として、実物の実行エンジンを 1 回ずつ起動して取った出力。会話の始まりの行は主な項目だけに絞り、`thinking` の中身と署名、`rate_limit_event`、`thinking_tokens` の行は省き、400 文字を超える文字列は切ってある。ホームのパス・ユーザー名・ワークスペースの名前は `/home/user`・`user`・`/work/example-workspace` に置き換えてある。取った場所は一時のワークスペース、モデルは `haiku`。

- 起動の引数（実物で受け付けられた形）: `claude -p --input-format stream-json --output-format stream-json --verbose --permission-prompts host --permission-prompt-tool stdio --model haiku --max-turns 6 (--session-id <UUID> | --resume <UUID>)`。許可の確認を実際に出すために `--setting-sources project --permission-mode default` を足した（利用者の設定で許可済みの操作は確認が出ない）。`--permission-prompts host` は `--permission-prompt-tool stdio` と併用できた。
- 標準入力の形は `chat_host_stdin.jsonl`（発言・許可・断り・問いへの答え）。発言は `{"type":"user","message":{"role":"user","content":"<文>"}}` の 1 行。確認への答えは、出力の `control_request` の `request_id` を使った `control_response`。
- `chat_host_two_replies.jsonl`: 同じプロセスの 2 回の返事（1 通目は Bash、2 通目は文だけ）。終わりの行（`type: result`）の `total_cost_usd` は 1 通目 0.00442549・2 通目 0.00477869。2 通目の増分（約 0.0004）は返事 1 回分として妥当で、累計として読める。
- `chat_host_resume_after_restart.jsonl`: 上の会話を、プロセスを終えた後に `--resume` で続けた返事。`total_cost_usd` は 0.00527537（前の累計 0.00477869 より大きい）で、`--resume` の後も累計が続く。
- `chat_host_permission_allow.jsonl`・`chat_host_permission_deny.jsonl`: 許可の確認（`type: control_request`・`request.subtype: can_use_tool`・`tool_name: Bash`・`tool_use_id`）。許可の確認の行は、対応する `tool_use` の行の後に出る。`requires_user_interaction` は付かない。断ると `tool_result` が `is_error: true`（内容は断りの文）で返る。
- `chat_host_question.jsonl`: AskUserQuestion の確認。`requires_user_interaction: true`・`input.questions[]`（`question`・`header`・`options[]`・`multiSelect`）。答えは `updatedInput.answers`（質問の文 → 選んだ選択肢の `label`）に入れて返す。
- `chat_host_plan.jsonl`: ExitPlanMode の確認。これも `requires_user_interaction: true`。AskUserQuestion 以外にも真になる確認がある。
- `chat_host_stopped.jsonl`・`chat_host_resume_after_stopped.jsonl`: 1 通目の後、2 通目の長い返事の文が出た直後にプロセスを止め（終わりの行は届かない）、`--resume` で続けた返事。`total_cost_usd` は 1 通目 0.00021242、止めた後の返事 0.00082942。増分は返事 1 回分で、止めた返事（約 1000 トークン）の費用は含まれていない。
- セッションのファイルの置き場所: `~/.claude/projects/<作業フォルダの絶対パスの / を - に替えた名前>/<セッションの識別>.jsonl`。`/private/tmp/claude-501/<名前>` で起動すると `-private-tmp-claude-501-<名前>`（macOS では実パスに解決された形）。
- 古い会話のファイルの掃除: 設定 `cleanupPeriodDays` の既定は 30 日（実物の設定の説明文）。最小は 1。

## 圧縮（`/compact`）の出力の写し（claude 2.1.351。2026-12-20）

対話の欄の `/compact`（機能仕様 `docs/features/chat-session.md` の S5）のために、実物の実行エンジンを使い捨ての会話（リポジトリの外の一時のフォルダ。モデルは `haiku`）で起動して取った出力。起動の引数は欄と同じ（`-p --session-id|--resume <UUID> --input-format stream-json --output-format stream-json --verbose --replay-user-messages --permission-prompts host --permission-prompt-tool stdio`。`--model haiku` だけ足した）。渡した文は、見出しを付けない `/compact` か `/compact <残してほしいこと>` の 1 行。会話の識別・作業フォルダは `11111111-2222-4333-8444-555555555555`・`/work/example-workspace` に置き換え、`init` の行と終わりの行は読む項目だけに絞り、要約の文は省いてある（形は実物のまま）。

- `chat_compact_success.jsonl`: 成功。行の並びは `system/status`（`status: compacting`）→ `system/status`（`status: null`・`compact_result: success`）→ `system/init`（会話の始まりの行がもう一度出る）→ `system/compact_boundary`（`compact_metadata.trigger: manual`・`pre_tokens`・`post_tokens`）→ `user`（要約の文。`isReplay: false`・`isSynthetic: true`）→ `user`（`<local-command-stdout>Compacted </local-command-stdout>`。`isReplay: true`・`local_command_run`）→ `result`（`subtype: success`・`is_error: false`・`result` は空・`num_turns: 0`・`local_command: compact`）。渡した `/compact …` の行は、`--replay-user-messages` でも出力に返らない（行は増えない）。
- `chat_compact_failed.jsonl`: 失敗（直前に圧縮済みで、要約するものが足りない）。`status`（`compacting`）→ `status`（`compact_result: failed`・`compact_error: "Not enough messages to compact."`）→ `init` → `assistant`（`model: <synthetic>`。失敗の文）→ `result`。**終わりの行は `subtype: success`・`is_error: false`** で、`compact_boundary` が無い。理由は `compact_error` に入る。失敗の後も同じプロセスで発言を続けられ（次の返事が普通に返った）、圧縮もやり直せた。
- `chat_compact_nothing.jsonl`: 発言が 1 つも無い会話での圧縮。`status` の行が出ず、`init` → `assistant`（`<synthetic>`・`Error: No messages to compact`）→ `result`（`subtype: success`・`result` に同じ文）。`compact_error` は無いので、理由は終わりの行の `result`。
- `chat_compact_resume.jsonl`: `--resume` で起動した直後の圧縮。並びは成功と同じで、`status` の後に `rate_limit_event` が混ざる。**費用の累計（`total_cost_usd`）は、続きの起動で 0 から数え直される**（この版では、前のプロセスの累計 0.0111 の後、続きの最初の圧縮は 0.00093。続きの最初の返事も 0.000335 で、前の累計より小さい）。
- `chat_compact_stopped.jsonl`・`chat_compact_resume_after_stopped.jsonl`: 圧縮の途中（`status: compacting` の行の直後）でプロセスのグループを止めた出力（終わりの行は届かない）と、その後 `--resume` で続けた返事。続けられ、同じ会話の中身（合言葉）を覚えていて、もう一度圧縮もできた。
- `chat_compact_auto_in_reply.jsonl`: 普通の返事の途中に自動の要約が混ざる出力。**実物から取ったものではなく、上の実物の行（`status`・`compact_boundary`・要約の `user` の行）の `trigger` を `auto` に変えて、道具を使う普通の返事の途中へ組み合わせたもの**（自動の要約は、手元で意図して起こせないため）。
- `chat_compact_session_file.jsonl`: 圧縮した会話の、会話のファイル（`~/.claude/projects/<名前>/<識別>.jsonl`）の写し（読む項目だけ）。圧縮の後に、`isMeta` の注意書きの行・`<command-name>/compact</command-name>`〜`<command-args>…</command-args>` で包まれた利用者の行（札の間に空白と改行が入る）・`<local-command-stdout>Compacted </local-command-stdout>` の行が入り、要約の行は `isCompactSummary: true`。失敗した圧縮は、注意書きと `/compact` の行の後に `system/local_command`（出力の文は `<local-command-stdout>` か `<local-command-stderr>`）が入る。残してほしいことに `<`・`&`・`"`・改行・`/clear` を含めても、`<command-args>` の中は書き換えられず、圧縮は動いた（別に確かめた）。最後の行は、本文に `<local-command-stdout>` と書いた普通の発言（札の文字を本文に書いても消さないことの確かめ用に足した、手書きの行）。
