-- 0058_slot_attention_at: スキーマ版 58。
-- slot に、needs_attention へ入れた時刻（attention_at。横断の待ちの「待ち始めた時刻」。移行前から needs_attention の行・needs_attention でない行は NULL）を足す。
-- スロットの書き込みは作業ログに載せないので、時刻を復元する手段が他に無い。
ALTER TABLE slot ADD COLUMN attention_at TEXT;
