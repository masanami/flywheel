-- 計画の承認と Issue 作成先を結び付ける。旧計画では NULL（作成しない）。
ALTER TABLE task_plan ADD COLUMN issue_repo TEXT;

-- 外部への書き込みとストアへの記録の間で中断しても、同じ印で照合する。
CREATE TABLE challenge_issue (
    challenge_id INTEGER PRIMARY KEY REFERENCES challenge(id),
    plan_version INTEGER NOT NULL,
    repo TEXT NOT NULL,
    marker TEXT NOT NULL UNIQUE,
    external_key TEXT,
    create_state TEXT NOT NULL DEFAULT 'pending',
    create_failures INTEGER NOT NULL DEFAULT 0,
    create_error TEXT NOT NULL DEFAULT '',
    hold_id INTEGER REFERENCES hold(id),
    close_state TEXT NOT NULL DEFAULT 'pending',
    close_failures INTEGER NOT NULL DEFAULT 0,
    close_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE requirement_issue (
    requirement_id INTEGER PRIMARY KEY REFERENCES requirement(id),
    marker TEXT NOT NULL UNIQUE,
    close_state TEXT NOT NULL DEFAULT 'pending',
    close_failures INTEGER NOT NULL DEFAULT 0,
    close_error TEXT NOT NULL DEFAULT ''
);
