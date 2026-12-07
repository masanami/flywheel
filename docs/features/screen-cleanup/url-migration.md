# 画面の URL の移行（#1582）

画面の整理（[#1518](https://github.com/masanami/flywheel/issues/1518)）で置き換えた画面の URL を開くと、新しい画面へ移す。移すときは履歴を増やさない（ブラウザの「戻る」は、古い URL を開く前の画面へ戻る）。URL は `#/a/<名前>/` から後ろを書く。

## 移行表

| 古い URL | 移る先 | 保つもの |
|---|---|---|
| `now` | `waiting`（あなた待ち） | エージェント |
| `challenges` | `work`（仕事の状態） | エージェント |
| `cycle` | `other`（その他） | エージェント |
| `followups` | `other`（その他のフォローアップの節） | エージェント・`?status=`・`?challenge=` |
| `challenges/<課題>/approve-plan` | `challenges/<課題>`（課題の詳細） | 課題 ID |
| `challenges/<課題>/approve-completion` | `challenges/<課題>` | 課題 ID |
| `challenges/<課題>/history` | `challenges/<課題>` | 課題 ID |

次の URL は変えない: `#/all`（すべて）・`challenges/<課題>`・`challenges/<課題>/plan`・`challenges/<課題>/tasks/<タスク>`・`chat/<会話>`・`waiting`・`work`・`goals`・`settings`・`other`。

ここに無い URL は「見つかりません」と、あなた待ちへの行き先を出す。

## 古い画面の置き場（#1583 で消すまで）

古い画面は、次の URL で開ける。いまの画面から行けるのは「その他」の行き先（承認の画面は、古い「課題」の画面のリンク）だけにする。

- `old/now`・`old/challenges`・`old/cycle`
- `old/challenges/<課題>/approve-plan`・`old/challenges/<課題>/approve-completion`

フォローアップの画面は「その他」の節に移したので、古い画面としては残さない（`web/src/followups/` は消す対象にしない）。「すべて」（`web/src/all/`）も残す。
