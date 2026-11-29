-- 0047_contract_run_budget: スキーマ版 47。
-- 委譲の実行（contract_run）に、最後に読んだ求められた操作の budget（requested_budget。予算の上限の関門で待っているときの、
-- 止まったステップ・使った額・上限・上げる額の案の JSON）を足す。ほかの待ち・過去の行は NULL。

ALTER TABLE contract_run ADD COLUMN requested_budget TEXT;
