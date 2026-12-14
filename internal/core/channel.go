package core

// Channel は core へ変更を要求してきた経路（docs/features/m1-core.md
// §クリティカル設計決定 1「登録簿方式」の (channel, verification) の組のうち
// channel 側）。承認（#12）で登録簿と Verification を組み合わせて使う。
type Channel string

// ChannelCLI は CLI から呼び出されたことを表す経路。
const ChannelCLI Channel = "cli"

// ChannelInvoker は判断点の出力によって core の遷移が呼ばれたことを表す経路
// （#84。docs/features/m3-invoker-delegation.md §判断点の共通の規則
// 「判断点の出力による変更の作業ログは、経路を invoker…とし」）。
// 「経路 invoker からは本人確認つきの操作（承認・差し戻し・保留への回答）を受け付けない」（同節）は、
// 公開の入口 Verify がこの経路を受けないことで満たす。登録簿（verification.go）にある (invoker, none) の組は、
// 完了の検証が「満たした」とした課題を core が自分で完了へ進めるとき（completion_auto.go。flywheel#1975）だけに使い、
// 受ける操作は保留を外した完了確認だけ。
const ChannelInvoker Channel = "invoker"

// ChannelUI は UI（flywheel serve の HTTP API）から呼び出されたことを表す経路
// （M4H20・M4P23）。登録簿では (ui, none) の組だけを持ち、受けられる操作は
// 計画の承認と本番反映を保留した完了確認に限る。
const ChannelUI Channel = "ui"

// Verification は本人確認の方式（§データモデル activity.verification /
// approval.verification）。本人確認のない操作は VerificationNone を使う
// （「本人確認のない操作は本人確認の方式を none として記録する」＝仕様）。
type Verification string

// VerificationNone は端末での本人確認の入力が無いことを表す（(ui, none) の
// 承認は Attestation を経由した本人確認つきの操作で、方式はこの値）。#9 の操作
// （create・edit）はすべて本人確認を要さないため、core 内部でこの値に固定する。
const VerificationNone Verification = "none"

// VerificationTTYConfirm は端末での本人確認の方式（#11。
// docs/features/m1-core.md §クリティカル設計決定 1）。M1 の登録簿は
// (ChannelCLI, VerificationTTYConfirm) の 1 組。M4 で (ui, none) を足した。
const VerificationTTYConfirm Verification = "tty_confirm"

// VerificationRelayed は、人間と会話しているエージェントが、会話の中で受けた
// 承認・差し戻し・回答を CLI へ中継する方式（M4H19・M4P27）。登録簿では
// (cli, relayed) の 1 組で、受けられる操作は (cli, tty_confirm) と同じ（M4H28）。
// 会話の手がかり（RelayEvidence）が空では成立しない。
const VerificationRelayed Verification = "relayed"

// ChannelChat は画面の対話の欄から起動された flywheel のコマンドが core へ変更を要求したことを表す経路
// （docs/features/core-redesign-s4d.md §欄から受ける承認・回答）。登録簿では (chat, relayed) の組だけを持ち、
// すべての操作を受ける。不可逆操作の種類の絞りは登録簿の外の core の検査（chat_approval.go）で行う。
const ChannelChat Channel = "chat"
