-- 対話に選んだ設定と、最後の返事で実測したコンテキスト。
ALTER TABLE chat_session ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_session ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_session ADD COLUMN actual_model TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_session ADD COLUMN actual_effort TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_session ADD COLUMN context_input_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chat_session ADD COLUMN context_window INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chat_session ADD COLUMN usage_measured_at TEXT NOT NULL DEFAULT '';
