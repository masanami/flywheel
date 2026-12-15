-- スーパーバイザー（SV）の仮決め（オーナーに聞かずに SV が決めて先へ進めたこと）を 1 件 1 行で持つ表。
-- 仮決めは、対処の記録（supervisor_action）を書くのと同じトランザクションの中で、手が executed で終わった後に core が書く
-- （docs/features/supervisor-provisional-decisions.md）。子の問いへの答えは 1 回の対処で複数ありうるので、answer では問いごとに 1 行
-- （question_index が supervisor_action.questions の中の順番。0 始まり）。
-- 過去の対処の記録から行を作らない（INSERT … SELECT を書かない）。この移行の前に書かれた答えは、未確認の仮決めとして現れない。
-- kind に CHECK を置かない: 任せるモードで SV が行う操作（C-158）が種類を足すときに、移行を要らなくする。値の検査は core が持つ。
-- status は pending（未確認）・confirmed（認めた）・corrected（直した。S2）。correction は S2 で書く（S1 では常に NULL）。
CREATE TABLE provisional_decision (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    challenge_id         INTEGER NOT NULL REFERENCES challenge (id),
    task_id              INTEGER REFERENCES task (id),
    supervisor_action_id INTEGER NOT NULL REFERENCES supervisor_action (id),
    question_index       INTEGER CHECK (question_index IS NULL OR question_index >= 0),
    kind                 TEXT    NOT NULL,
    questions            TEXT    NOT NULL,
    decision             TEXT    NOT NULL,
    basis                TEXT    NOT NULL,
    recorded_at          TEXT    NOT NULL,
    status               TEXT    NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'confirmed', 'corrected')),
    confirmed_at         TEXT,
    confirmed_route      TEXT,
    confirmed_method     TEXT,
    confirmed_session    TEXT,
    confirmed_quote      TEXT,
    correction           TEXT
);
CREATE UNIQUE INDEX provisional_decision_action_question ON provisional_decision (supervisor_action_id, IFNULL(question_index, -1));
CREATE INDEX provisional_decision_status ON provisional_decision (status, id);
