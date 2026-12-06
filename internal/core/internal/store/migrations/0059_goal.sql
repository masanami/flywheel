-- 0059_goal: スキーマ版 59。
-- 目標（goal）の表を足す。目標はワークスペース（＝エージェント）ごとに記録し、文（statement）と任意の期限（due_date。
-- YYYY-MM-DD）を持つ。取り下げた目標は消さず、状態（status）を withdrawn にして残す（課題とのつながりが指すため）。
-- 過去の行は無い（新しい表）。
CREATE TABLE goal (
    id              INTEGER PRIMARY KEY,
    statement       TEXT NOT NULL,
    due_date        TEXT,
    status          TEXT NOT NULL CHECK (status IN ('active', 'withdrawn')),
    withdraw_reason TEXT,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    withdrawn_at    TEXT
);

CREATE INDEX goal_status ON goal (status);
