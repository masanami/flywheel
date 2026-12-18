-- 変化の無い確認を 1 行で複数回分表せるようにする列を run に足す（docs/features/m3-invoker-delegation.md の S5・クリティカル設計決定 8）。
-- observation_count はこの行が表す確認の件数（既定 1）。observation_last_run_id・observation_last_started_at は最後に寄せた確認の
-- run の ID と始まり。NULL は「まだ寄せていない」で、行自身の id・started_at を使う。
-- 列を足すだけで、既存の行の値は書き換えない・まとめない・消さない（クリティカル設計決定 10）。
ALTER TABLE run ADD COLUMN observation_count INTEGER NOT NULL DEFAULT 1;
ALTER TABLE run ADD COLUMN observation_last_run_id INTEGER;
ALTER TABLE run ADD COLUMN observation_last_started_at TEXT;
