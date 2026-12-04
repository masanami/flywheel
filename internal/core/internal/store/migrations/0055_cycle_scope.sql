-- ワークスペース共通の選択。行が無い旧データは全体対象。
-- ID の消失によって選択が消えないよう、課題への外部キーは持たない。
CREATE TABLE cycle_scope (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    selected TEXT NOT NULL CHECK (json_valid(selected) AND json_type(selected) = 'array' AND json_array_length(selected) > 0)
);
