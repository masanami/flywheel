-- 0063_contract_run_definition_graph: スキーマ版 63。
-- 契約の実行に、その実行が動いたフローの定義のステップと遷移（契約の出力の graph。JSON）を持たせる（flywheel#1694）。
-- 課題の詳細のタスクのフローの図を、固定の形でなく、定義から描くための材料。
-- 契約の出力に graph が無い実行・過去の行は NULL のまま（書き換えない）。
ALTER TABLE contract_run ADD COLUMN definition_graph TEXT;
