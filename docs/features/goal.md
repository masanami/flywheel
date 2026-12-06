# 目標の記録

エージェントごとに「目標」（文と、任意の期限）を記録する。目標が効くのは、AI が新しい課題を提案するときの向きと、同じ優先度の中の並べ順の 2 つだけで、効かせるのは別の課題（#1569 の後）。この文書が決めるのは記録の仕様だけ。

- 範囲外: 目標を読む API（#1567）・画面（#1570）・編集のフォーム（#1579）。最初の版では、画面は表示だけ・変更は対話の欄（#1518 の決定 1）。
- 親: #1518。

## 決まり

- **エージェントごと**: ストアはワークスペース（＝エージェント）ごとに 1 つなので、目標の表に agent の列は持たない。
- **項目**: ID（`G-<番号>`）・文（必須。前後の空白を除いて 1〜500 文字、改行を含まない）・期限（任意。`YYYY-MM-DD`）・状態（`active`・`withdrawn`）・取り下げた理由と時刻・作成と更新の時刻。
- **足す・直す・取り下げる**は本人確認つき（端末での確認、または対話で受けたことの記録〔`--relayed --session <会話の識別> --quote <オーナーの発言の要旨>`、対話の欄では印〕）。オーナーの指示の無い記録を受けない決まりは、`followup drop` などの `--relayed` の操作と同じで、`--session`・`--quote` が空白だけなら `usage_error`、本人確認が無い経路（画面）からは書けない。
- **直す**は文と期限を直す。期限は `--clear-due` で外す。値が変わらない直しは、作業ログも更新時刻も動かさない。取り下げ済みの目標は直せない（`validation_failed`）。
- **取り下げる**は行を消さず、状態を `withdrawn` にして理由と時刻を残す（課題とのつながりが、取り下げた目標の記録も指すため）。理由は必須。
- **一覧**は番号の昇順。既定は `active` だけで、`--status withdrawn|all` で取り下げたものも見られる。
- **作業ログ**: どの操作も `entity=goal` で残す。`action` は `goal_add`（`before` は null、`after` は `statement`・`due_date`・`status`）・`goal_edit`（`before`・`after` は変わった項目だけ）・`goal_withdraw`（`before` は `status`、`after` は `status`・`reason`）。対話で受けた記録は `after` に `relay_session`・`relay_quote` も入る。
- **課題とのつながり**: 課題 1 つに 0 個以上の目標を付ける（表 `challenge_goal`。課題と目標の組は 1 行まで）。付ける・外す（`flywheel goal link|unlink <C-ID> <G-ID>`）は上の操作と同じ本人確認つきで、本人確認の対象は課題の ID。取り下げた目標は新しく付けられない（`validation_failed`）。取り下げた目標を指す既存のつながりは残り、外せる。すでに付いている・付いていないときの操作は何も書かず作業ログも残さない。作業ログは課題の ID の `entity=challenge` で `goal_attach`・`goal_detach`（`after` は `goal_id`。対話で受けた記録は `relay_session`・`relay_quote` も）。課題の目標は、`show` の `goals` と、画面の API の課題の一覧・詳細の `goals`（目標の形は `goal list` の要素と同じ）で読む。判断点が付けること・並べ順は #1569。
- **書き出しと再構築**: 表 `goal`・`challenge_goal` は `Export`・`Import` の対象で、往復で全列が同じ値になる。
- **ストアの版**: スキーマ版 59（`0059_goal`）、つながりの表でスキーマ版 60（`0060_challenge_goal`）。版が上がるので、動いているワークスペースは切り替え（バイナリの入れ替えとストアの移行）が要る。

## コマンド

[m1-core.md](m1-core.md) §IF / API の表に書いた `flywheel goal list|add|edit|withdraw|link|unlink`。
