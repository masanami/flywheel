-- プロバイダーと使用量の記録（Claude の既存記録はそのまま）。
ALTER TABLE run ADD COLUMN engine TEXT NOT NULL DEFAULT '';
ALTER TABLE run ADD COLUMN provider_usage TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_session ADD COLUMN engine TEXT NOT NULL DEFAULT 'claude';
ALTER TABLE chat_session ADD COLUMN cost_unknown INTEGER NOT NULL DEFAULT 0;
ALTER TABLE contract_run_step ADD COLUMN engine TEXT NOT NULL DEFAULT '';
ALTER TABLE contract_run_step ADD COLUMN provider_usage TEXT NOT NULL DEFAULT '';
ALTER TABLE contract_run_step ADD COLUMN cost_estimated INTEGER NOT NULL DEFAULT 0;
