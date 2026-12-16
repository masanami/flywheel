-- 知らせ済みの待ちは会話をまたいで保持する。同じ発言で複数の待ちを知らせられる。
CREATE TABLE chat_waiting_notified (
    waiting_key TEXT NOT NULL PRIMARY KEY,
    message_id  INTEGER NOT NULL REFERENCES chat_message(id),
    notified_at TEXT NOT NULL
);

-- 仮決めを聞いた発言の印は、待ちが解消しても残す。
CREATE TABLE chat_provisional_prompt (
    message_id INTEGER PRIMARY KEY REFERENCES chat_message(id)
);
