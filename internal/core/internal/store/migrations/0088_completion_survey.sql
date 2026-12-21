-- 完了の承認のアンケート（docs/features/before-start-evaluation.md の「1. アンケート」）。課題ごとに 1 行。
-- answer は good・fair・poor。reason は too_much・not_enough・wrong_direction・hard_to_use か NULL（good のときは NULL だけ）。
-- answered_at は最初に答えた時刻、updated_at は最後に変えた時刻。自由な文は持たない。
CREATE TABLE completion_survey (
    challenge_id INTEGER PRIMARY KEY REFERENCES challenge(id),
    answer       TEXT NOT NULL CHECK (answer IN ('good', 'fair', 'poor')),
    reason       TEXT CHECK (reason IS NULL OR reason IN ('too_much', 'not_enough', 'wrong_direction', 'hard_to_use')),
    answered_at  TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    CHECK (answer <> 'good' OR reason IS NULL)
);
