-- 0066_request_document: スキーマ版 66。
-- 要求の文書（オーナーの文章で書いたやりたいことの文書）を持つ表。課題か要求の記録のどちらか 1 つを指し、
-- 課題・要求の記録ごとに高々 1 件。作った後に書き換えず、消さない（課題の完了・取り下げ、要求の記録の解決のあとも残る）。
-- fingerprint は本文の UTF-8 のバイト列の SHA-256 の 16 進（64 桁）。既存の課題・要求の記録は要求の文書を持たない。
CREATE TABLE request_document (
    id             INTEGER PRIMARY KEY,
    challenge_id   INTEGER UNIQUE REFERENCES challenge(id),
    requirement_id INTEGER UNIQUE REFERENCES requirement(id),
    body           TEXT NOT NULL,
    fingerprint    TEXT NOT NULL CHECK (length(fingerprint) = 64),
    created_at     TEXT NOT NULL,
    CHECK ((challenge_id IS NULL) <> (requirement_id IS NULL))
);
