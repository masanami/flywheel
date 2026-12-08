-- 0063_cycle_side: スキーマ版 63。
-- 周の記録に、受け持つ側（side。plan・exec）と、止まりの印（理由 halt_reason と時刻 halted_at）を足す。
-- 過去の行は NULL のまま（分ける前の周の側は推測しない）。
ALTER TABLE cycle ADD COLUMN side TEXT;
ALTER TABLE cycle ADD COLUMN halt_reason TEXT;
ALTER TABLE cycle ADD COLUMN halted_at TEXT;
