-- 0056_contract_run_quality_gate: スキーマ版 56。
-- 契約の実行に、フローの品質ゲートのステップの最後の記録（契約の出力の quality_gate。コミット・コマンド・結果）を持たせる。
-- 完了の検証（J5）が、検証する版（PR の head）で品質ゲートが通ったかを、委譲先の報告ではなく機械の記録で読むための列。
-- 契約の出力に quality_gate が無い実行・過去の行は NULL のまま（書き換えない）。
ALTER TABLE contract_run ADD COLUMN quality_gate TEXT;
