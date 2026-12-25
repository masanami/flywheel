# Flywheel の開発

従来版の変更には [従来版の開発規約](CLAUDE.legacy.md) を適用する。以下の指針は `next/` の刷新版に限る。

新しい製品は `next/` に実装する。リポジトリ直下の既存製品と運用データは維持する。今回の刷新では開発の進め方、分担、コード構成を担当者が選ぶ。従来版のタスク別の手順を引き継がない。

- 製品のねらいは [PRODUCT](next/docs/PRODUCT.md)、画面の判断基準は [DESIGN](next/docs/DESIGN.md)。
- 権限と隔離は [SECURITY](next/docs/SECURITY.md)、責務と検査は [ARCHITECTURE](next/docs/ARCHITECTURE.md)。
- 今回の到達点は [初回の受入条件](next/docs/features/initial.md)。実装の選択に迷ったら [決定の背景](next/docs/decisions/001-delegation.md) を参照する。

試験は専用の空の作業場所とローカルの試験用リポジトリで行う。保存先は明示し、運用先や親ディレクトリから推測しない。外部への書き込み、公開、本番切り替えは委譲されていない。変更した挙動を実際に確かめ、確認した版と未検証の範囲を区別する。
