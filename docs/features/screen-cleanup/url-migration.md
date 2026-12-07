# 画面の URL の移行（#1582）

画面の整理（[#1518](https://github.com/masanami/flywheel/issues/1518)）で置き換えた画面の URL を開くと、新しい画面へ移す。移すときは履歴を増やさない（ブラウザの「戻る」は、古い URL を開く前の画面へ戻る）。URL は `#/a/<名前>/` から後ろを書く。

## 移行表

| 古い URL | 移る先 | 保つもの |
|---|---|---|
| `now` | `waiting`（あなた待ち） | エージェント |
| `challenges` | `work`（仕事の状態） | エージェント |
| `cycle` | `other`（その他） | エージェント |
| `followups` | `other`（「その他」の画面。フォローアップの節は flywheel#1669 で外した） | エージェント |
| `challenges/<課題>/approve-plan` | `challenges/<課題>`（課題の詳細） | 課題 ID |
| `challenges/<課題>/approve-completion` | `challenges/<課題>` | 課題 ID |
| `challenges/<課題>/history` | `challenges/<課題>` | 課題 ID |

次の URL は変えない: `#/all`（すべて）・`challenges/<課題>`・`challenges/<課題>/plan`・`challenges/<課題>/tasks/<タスク>`・`chat/<会話>`・`waiting`・`work`・`goals`・`settings`・`other`。

ここに無い URL は「見つかりません」と、あなた待ちへの行き先を出す。

## 古い画面（#1583 で削除済み）

置き換えた古い画面と、その置き場の URL（`old/…`）は削除した。`old/…` を開くと「見つかりません」になる。移行表の古い URL は、引き続き新しい画面へ移す。

「すべて」（`web/src/all/`）は残している。「その他」のフォローアップの節に使っていた `web/src/followups/` は、flywheel#1669 でフォローアップの概念ごと外した。
