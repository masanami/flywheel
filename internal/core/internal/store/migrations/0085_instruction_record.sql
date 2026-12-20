-- 計画の AI と対話の AI への指示の変更の記録（docs/features/before-start-evaluation.md の「2. 変更の記録」）。
-- 指示を使う直前に取ったハッシュを、同じ対象（target）・同じ種類（kind）の直前の行と違うときだけ 1 行足す。
-- kind は flywheel の分（flywheel）か、利用者の文書（user_document）。
-- path は利用者の文書のワークスペースから見た相対のパス（flywheel の分は NULL）。絶対のパスは入れない。
-- content_sha256 は 16 進の sha256。利用者の文書が無いときだけ NULL（読めないときは行を足さない）。
-- 指示の文書の中身・差分は、この表のどこにも入れない。
CREATE TABLE instruction_record (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    target         TEXT NOT NULL CHECK (target IN ('planner', 'chat')),
    kind           TEXT NOT NULL CHECK (kind IN ('flywheel', 'user_document')),
    path           TEXT,
    content_sha256 TEXT CHECK (content_sha256 IS NULL OR length(content_sha256) = 64),
    recorded_at    TEXT NOT NULL,
    CHECK (kind = 'user_document' OR (path IS NULL AND content_sha256 IS NOT NULL)),
    CHECK (path IS NULL OR (path <> '' AND substr(path, 1, 1) <> '/'))
);
CREATE INDEX idx_instruction_record_group ON instruction_record (target, kind, id);
