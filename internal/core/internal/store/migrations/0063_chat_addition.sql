-- 0063_chat_addition: スキーマ版 63（仮の番号。先に入る移行に合わせて、マージの順で振り直す）。
-- 対話の欄で、返事が進行中の間に送った発言（追加の指示）を扱う（flywheel#1475）。
-- chat_message.delivery は、オーナーの発言がどう読まれたか: ''（返事を始めた発言。いままでの行はすべてこれ）・
-- steered（進行中の返事の途中で読まれた）・next（前の返事の後に、次の返事として読まれた）・
-- dropped（前の返事が失敗・停止で終わったので、実行エンジンへ渡さなかった）・
-- unknown（実行エンジンへ渡したが、読まれたかを確かめられないまま終わった。送り直さない）。
ALTER TABLE chat_message ADD COLUMN delivery TEXT NOT NULL DEFAULT '';

-- chat_addition は、まだ読まれていない追加の指示。queued は flywheel が持っている（取り消せる）、sent は実行エンジンへ
-- 渡した（取り消せない）。読まれる・渡さずに止める・渡したまま終わる・取り消すと、行を消す（前の 3 つは
-- chat_message の行になる）。ref は実行エンジンへ渡す識別（小文字の UUID）。
CREATE TABLE chat_addition (
    id                   INTEGER PRIMARY KEY,
    session_id           INTEGER NOT NULL REFERENCES chat_session(id),
    ref                  TEXT NOT NULL UNIQUE,
    body                 TEXT NOT NULL,
    state                TEXT NOT NULL CHECK (state IN ('queued', 'sent')),
    viewing_challenge_id TEXT,
    viewing_task_id      TEXT,
    viewing_title        TEXT,
    created_at           TEXT NOT NULL
);

CREATE INDEX chat_addition_session ON chat_addition (session_id);
