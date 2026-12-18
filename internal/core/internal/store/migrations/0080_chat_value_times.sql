-- 対話の値（実行モデル・effort・コンテキスト）を項目ごとの取得時刻と一緒に残し、5 時間の枠と週の枠を
-- 実行エンジンごとに 1 行ずつ残す。usage_measured_at は実行モデルの取得時刻として使い続ける。
ALTER TABLE chat_session ADD COLUMN actual_effort_measured_at TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_session ADD COLUMN context_measured_at TEXT NOT NULL DEFAULT '';
-- 値が空の項目（effort の空・窓の大きさの 0）には取得時刻を付けない。
UPDATE chat_session SET actual_effort_measured_at = usage_measured_at WHERE actual_effort <> '';
UPDATE chat_session SET context_measured_at = usage_measured_at WHERE context_window > 0;
CREATE TABLE chat_rate_limit (
    engine       TEXT NOT NULL CHECK (engine IN ('claude', 'codex')),
    kind         TEXT NOT NULL CHECK (kind IN ('session', 'weekly_all')),
    used_percent REAL NOT NULL CHECK (used_percent >= 0 AND used_percent <= 100),
    resets_at    TEXT,
    measured_at  TEXT NOT NULL,
    PRIMARY KEY (engine, kind)
);
