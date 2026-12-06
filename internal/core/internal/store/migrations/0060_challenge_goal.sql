-- 0060_challenge_goal: スキーマ版 60。
-- 課題と目標のつながり（課題 1 つに 0 個以上の目標）の表を足す。つながりは付ける・外すで行を足す・消す。
-- 目標の行は消さない設計（取り下げは status=withdrawn）なので、取り下げた目標を指すつながりは残る。
-- 過去の行は無い（新しい表）。
CREATE TABLE challenge_goal (
    challenge_id INTEGER NOT NULL REFERENCES challenge(id),
    goal_id      INTEGER NOT NULL REFERENCES goal(id),
    created_at   TEXT NOT NULL,
    PRIMARY KEY (challenge_id, goal_id)
);

CREATE INDEX challenge_goal_goal ON challenge_goal (goal_id);
