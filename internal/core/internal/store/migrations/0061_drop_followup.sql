-- 0061_drop_followup: スキーマ版 61。
-- フォローアップの概念を外す（flywheel#1669）。開いている（open）フォローアップを、元の課題ごとの
-- 「<元の課題の題名>のフォローアップ」の課題（出どころ followup・followup_of は元の課題・優先度 P4・状態 未分類・
-- 元の課題を前提の課題として付ける）の本文へ箇条書きで移してから、表 followup を消す。
-- 同じ元の課題に、まだ計画の前（未分類・分類済）で、題名が「<元の課題の題名>のフォローアップ」のその課題が既にあれば、
-- 新しく作らずにその本文へ足す（旧 followup promote が上げた課題・進めている課題には足さない）。
-- 課題に属さない開いているフォローアップは、1 つの課題「元の課題の無いフォローアップ」（出どころ manual・P4）へ移す。
-- 済み（done）・捨てた（dropped）のフォローアップは移さない。課題・タスクへ上げて扱いが進んでいるもの（上げた先の課題が
-- 取り下げでない・上げた先のタスクが取りやめでない）も移さない（旧の未の件数の条件と同じ）。ただし、閉じていない足す依頼
-- （この移行で見送りで閉じる）を持つものは移す。元の課題の行が無いものは、課題に属さないものとして扱う。
-- 足す依頼（task_addition）から、フォローアップを指す列（followup_id）と、その枠の列（budget_impl_micros・budget_review_micros）を外す。
-- 出どころ followup の閉じていない足す依頼（pending・awaiting_owner）は、もう判断点が拾わないので見送り（declined）で閉じる。
-- 出どころ followup の閉じた過去の行は書き換えない（origin の検査は過去の行のために followup を受けたままにする）。
-- 作業ログの過去の行（entity=followup）は消さない。移した課題の作成・本文の追記・前提の付与は作業ログに残す。

PRAGMA defer_foreign_keys = ON;

-- 行を 1 つも足さない INSERT … SELECT でも、AUTOINCREMENT の採番の記録（sqlite_sequence）が作られうるので、
-- いま記録のある表を覚えておき、最後に、この移行が作っただけの空の記録を消す。
CREATE TEMP TABLE fu_seq AS SELECT name FROM sqlite_sequence WHERE name IN ('activity', 'challenge');

-- 1. 移す項目（開いているフォローアップ 1 件ごとに、本文へ足す箇条書き 1 項目）。課題に属さないものは orig_id = 0。
CREATE TEMP TABLE fu_item AS
SELECT
    CASE WHEN EXISTS (SELECT 1 FROM challenge o WHERE o.id = f.challenge_id) THEN f.challenge_id ELSE 0 END AS orig_id,
    f.id AS fid,
    '- ' || trim(f.title) ||
        CASE WHEN trim(replace(COALESCE(f.detail, ''), char(13), '')) = '' THEN ''
             ELSE char(10) || '  ' || replace(trim(replace(f.detail, char(13), ''), ' ' || char(9) || char(10)), char(10), char(10) || '  ') END AS item
FROM followup f
WHERE f.status = 'open' AND (
    (f.promoted_task_id IS NULL AND (f.promoted_challenge_id IS NULL
        OR EXISTS (SELECT 1 FROM challenge c WHERE c.id = f.promoted_challenge_id AND c.status = 'withdrawn')))
    OR (f.promoted_task_id IS NOT NULL
        AND EXISTS (SELECT 1 FROM task t WHERE t.id = f.promoted_task_id AND t.status = 'cancelled'))
    OR EXISTS (SELECT 1 FROM task_addition a WHERE a.followup_id = f.id AND a.state IN ('pending', 'awaiting_owner')));

-- 2. 元の課題ごとの束（箇条書きは ID の昇順）と、足す先にする閉じていない既存の課題。
CREATE TEMP TABLE fu_group AS
SELECT
    g.orig_id AS orig_id,
    CASE WHEN g.orig_id = 0 THEN NULL ELSE (
        SELECT MAX(c.id) FROM challenge c
        WHERE c.origin = 'followup' AND c.followup_of = 'C-' || g.orig_id AND c.status IN ('unclassified', 'classified')
          AND c.title = (SELECT o.title FROM challenge o WHERE o.id = g.orig_id) || 'のフォローアップ'
    ) END AS existing_id,
    (SELECT group_concat(item, char(10)) FROM (SELECT item FROM fu_item i WHERE i.orig_id = g.orig_id ORDER BY i.fid)) AS bullets,
    CAST(NULL AS INTEGER) AS new_id
FROM (SELECT DISTINCT orig_id FROM fu_item) g;

-- 3. 新しく作る課題の ID を、いまの最大の ID（採番の記録を含む）の後ろに、元の課題の ID の順で振る。
UPDATE fu_group SET new_id = (
    SELECT base.n + ranked.rn
    FROM (SELECT MAX(COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'challenge'), 0), COALESCE((SELECT MAX(id) FROM challenge), 0)) AS n) base,
         (SELECT orig_id, ROW_NUMBER() OVER (ORDER BY orig_id) AS rn FROM fu_group WHERE existing_id IS NULL) ranked
    WHERE ranked.orig_id = fu_group.orig_id
)
WHERE existing_id IS NULL;

CREATE TEMP TABLE fu_now AS SELECT strftime('%Y-%m-%dT%H:%M:%fZ', 'now') AS at;

-- 4. 新しい課題を作る（優先度 P4・状態 未分類・版 1）。
INSERT INTO challenge (id, title, description, done_criteria, urgency, priority, status, version, reporter, created_at, updated_at, origin, followup_of)
SELECT
    g.new_id,
    CASE WHEN g.orig_id = 0 THEN '元の課題の無いフォローアップ' ELSE o.title || 'のフォローアップ' END,
    g.bullets, '', NULL, 'P4', 'unclassified', 1, 'flywheel', n.at, n.at,
    CASE WHEN g.orig_id = 0 THEN 'manual' ELSE 'followup' END,
    CASE WHEN g.orig_id = 0 THEN NULL ELSE 'C-' || g.orig_id END
FROM fu_group g
LEFT JOIN challenge o ON o.id = g.orig_id
CROSS JOIN fu_now n
WHERE g.existing_id IS NULL
ORDER BY g.new_id;

INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after)
SELECT n.at, 'flywheel', 'cli', 'none', 'challenge', c.id, 'create', NULL,
    json_object('title', c.title, 'description', c.description, 'done_criteria', '', 'urgency', NULL, 'status', 'unclassified',
        'reporter', 'flywheel', 'origin', c.origin, 'followup_of', c.followup_of, 'priority', 'P4', 'migration', '0061')
FROM fu_group g
JOIN challenge c ON c.id = g.new_id
CROSS JOIN fu_now n
WHERE g.existing_id IS NULL
ORDER BY c.id;

-- 5. 新しい課題に、元の課題を前提の課題として付ける。
INSERT OR IGNORE INTO challenge_dependency (challenge_id, depends_on_id, created_at)
SELECT g.new_id, g.orig_id, n.at
FROM fu_group g CROSS JOIN fu_now n
WHERE g.existing_id IS NULL AND g.orig_id <> 0;

INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after)
SELECT n.at, 'flywheel', 'cli', 'none', 'challenge', g.new_id, 'dep_add', NULL,
    json_object('depends_on', json_array('C-' || g.orig_id), 'version', 1, 'migration', '0061')
FROM fu_group g CROSS JOIN fu_now n
WHERE g.existing_id IS NULL AND g.orig_id <> 0
ORDER BY g.new_id;

-- 6. 既にある課題の本文の末尾へ足す（本文が空でなければ改行 1 つで続ける）。版を 1 つ上げる。
INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after)
SELECT n.at, 'flywheel', 'cli', 'none', 'challenge', c.id, 'edit',
    json_object('description', c.description),
    json_object('description',
        CASE WHEN trim(c.description) = '' THEN g.bullets ELSE rtrim(c.description, char(10)) || char(10) || g.bullets END,
        'version', c.version + 1, 'migration', '0061')
FROM fu_group g
JOIN challenge c ON c.id = g.existing_id
CROSS JOIN fu_now n
ORDER BY c.id;

UPDATE challenge SET
    description = CASE WHEN trim(description) = '' THEN (SELECT bullets FROM fu_group g WHERE g.existing_id = challenge.id)
                       ELSE rtrim(description, char(10)) || char(10) || (SELECT bullets FROM fu_group g WHERE g.existing_id = challenge.id) END,
    version = version + 1,
    updated_at = (SELECT at FROM fu_now)
WHERE id IN (SELECT existing_id FROM fu_group WHERE existing_id IS NOT NULL);

DROP TABLE fu_item;
DROP TABLE fu_group;

-- 7. 出どころ followup の閉じていない足す依頼を、見送り（declined）で閉じる。
INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after)
SELECT n.at, 'flywheel', 'cli', 'none', 'task_addition', a.id, 'state',
    json_object('state', a.state), json_object('state', 'declined', 'migration', '0061')
FROM task_addition a CROSS JOIN fu_now n
WHERE a.origin = 'followup' AND a.state IN ('pending', 'awaiting_owner')
ORDER BY a.id;

UPDATE task_addition SET state = 'declined', decided_at = (SELECT at FROM fu_now)
WHERE origin = 'followup' AND state IN ('pending', 'awaiting_owner');

DROP TABLE fu_now;

DELETE FROM sqlite_sequence WHERE name IN ('activity', 'challenge') AND seq = 0 AND name NOT IN (SELECT name FROM fu_seq);
DROP TABLE fu_seq;

-- 8. 足す依頼の表を、フォローアップの列を外して作り直す（行は同じ id で戻す。0037 と同じ手順）。
CREATE TEMP TABLE task_addition_backup AS SELECT * FROM task_addition;
CREATE TEMP TABLE task_addition_seq_backup AS SELECT seq FROM sqlite_sequence WHERE name = 'task_addition';

DROP TABLE task_addition;

CREATE TABLE task_addition (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    challenge_id       INTEGER NOT NULL REFERENCES challenge(id),
    -- いま作るのは expand だけ。followup は flywheel#1669 より前の行のためだけに受ける。
    origin             TEXT NOT NULL CHECK (origin IN ('expand', 'followup')),
    origin_task_id     INTEGER REFERENCES task(id),
    state              TEXT NOT NULL CHECK (state IN ('pending', 'awaiting_owner', 'applied', 'none', 'declined', 'superseded')),
    spec               TEXT,
    total_after_micros INTEGER,
    limit_micros       INTEGER,
    hold_id            INTEGER REFERENCES hold(id),
    created_at         TEXT NOT NULL,
    decided_at         TEXT
);

INSERT INTO task_addition (id, challenge_id, origin, origin_task_id, state, spec, total_after_micros, limit_micros, hold_id, created_at, decided_at)
SELECT id, challenge_id, origin, origin_task_id, state, spec, total_after_micros, limit_micros, hold_id, created_at, decided_at FROM task_addition_backup;

DROP TABLE task_addition_backup;

DELETE FROM sqlite_sequence WHERE name = 'task_addition';
INSERT INTO sqlite_sequence (name, seq) SELECT 'task_addition', seq FROM task_addition_seq_backup;
DROP TABLE task_addition_seq_backup;

CREATE UNIQUE INDEX task_addition_expand_origin ON task_addition (origin_task_id) WHERE origin = 'expand';
CREATE INDEX task_addition_challenge ON task_addition (challenge_id);
CREATE INDEX task_addition_hold ON task_addition (hold_id) WHERE hold_id IS NOT NULL;

-- 9. フォローアップの表を消す。
DROP TABLE followup;
