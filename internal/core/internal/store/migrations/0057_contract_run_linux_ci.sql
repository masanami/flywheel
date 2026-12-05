-- 0057_contract_run_linux_ci: スキーマ版 57。
-- 契約の実行に、フローの Linux の CI のステップの最後の記録（契約の出力の linux_ci。結果・run の URL・結論・対象のコミット）を持たせる。
-- 完了の検証（J5）が、検証する版（PR の head）で Linux の CI を回したか・結果はどうだったかを、委譲先の報告ではなく機械の記録で読むための列。
-- 契約の出力に linux_ci が無い実行・過去の行は NULL のまま（書き換えない）。
ALTER TABLE contract_run ADD COLUMN linux_ci TEXT;
