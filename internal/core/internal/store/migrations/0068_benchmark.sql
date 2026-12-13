-- 0068_benchmark: スキーマ版 68。
-- ベンチマーク評価（docs/features/benchmark.md「ストアの表」）の 3 つの表を足す。運用の一覧と集計に混ぜないため、
-- 課題・run・contract_run の表には行も列も足さず、3 つの表からそれらを参照しない。
-- 費用（budget_usd・spent_usd・cost_usd）は USD の 100 万分の 1 を単位にした整数。値の閉集合は core の定数と合わせる。

-- ベンチマークの実行。flows は選んだフローの名前の JSON の配列（選んだ順）。state に「中断」は書かない
-- （running・waiting_cycle で heartbeat_at が回収の時間より古い行を、読むときに「中断」と読む）。
CREATE TABLE benchmark_run (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    flows        TEXT    NOT NULL,
    set_name     TEXT    NOT NULL,
    set_version  TEXT    NOT NULL,
    repeats      INTEGER NOT NULL CHECK (repeats >= 1),
    budget_usd   INTEGER NOT NULL CHECK (budget_usd > 0),
    spent_usd    INTEGER NOT NULL DEFAULT 0 CHECK (spent_usd >= 0),
    state        TEXT    NOT NULL CHECK (state IN ('running', 'waiting_cycle', 'stopped', 'finished')),
    stop_reason  TEXT,
    heartbeat_at TEXT    NOT NULL,
    created_at   TEXT    NOT NULL
);

-- 試行。題材（case_id）× 何回目（repeat_no）× フローの行は 1 つだけで、回し直しは同じ行を置き換える。seq は回す順。
-- result が NULL の行は、まだ結果が無い。budget_narrowed は 1 試行の上限をベンチマークの実行の残りの額に絞ったか。
-- models・efforts は解決したモデルと effort の JSON のオブジェクト。ステップごとの使ったモデルは benchmark_trial_step が持つ。
CREATE TABLE benchmark_trial (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    benchmark_run_id  INTEGER NOT NULL REFERENCES benchmark_run (id),
    seq               INTEGER NOT NULL CHECK (seq >= 1),
    case_id           TEXT    NOT NULL,
    repeat_no         INTEGER NOT NULL CHECK (repeat_no >= 1),
    flow              TEXT    NOT NULL,
    set_name          TEXT    NOT NULL,
    set_version       TEXT    NOT NULL,
    definition_source TEXT    NOT NULL CHECK (definition_source IN ('workspace', 'builtin')),
    definition_sha256 TEXT    NOT NULL CHECK (length(definition_sha256) = 64),
    result            TEXT    CHECK (result IS NULL OR result IN ('passed', 'failed', 'cancelled')),
    reason            TEXT,
    cost_usd          INTEGER CHECK (cost_usd IS NULL OR cost_usd >= 0),
    duration_ms       INTEGER CHECK (duration_ms IS NULL OR duration_ms >= 0),
    rework_count      INTEGER CHECK (rework_count IS NULL OR rework_count >= 0),
    budget_narrowed   INTEGER NOT NULL DEFAULT 0 CHECK (budget_narrowed IN (0, 1)),
    models            TEXT    NOT NULL DEFAULT '{}',
    efforts           TEXT    NOT NULL DEFAULT '{}',
    plugin_version    TEXT    NOT NULL DEFAULT '',
    flywheel_version  TEXT    NOT NULL DEFAULT '',
    started_at        TEXT,
    ended_at          TEXT,
    UNIQUE (benchmark_run_id, case_id, repeat_no, flow),
    UNIQUE (benchmark_run_id, seq)
);

-- 試行のステップの記録。欄は contract_run_step と同じ形（親を指す列だけが違う）。
CREATE TABLE benchmark_trial_step (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    benchmark_trial_id INTEGER NOT NULL REFERENCES benchmark_trial (id),
    seq                INTEGER NOT NULL CHECK (seq >= 1),
    step               TEXT    NOT NULL,
    kind               TEXT    NOT NULL,
    attempt            INTEGER NOT NULL CHECK (attempt >= 1),
    state              TEXT    NOT NULL CHECK (state IN ('running', 'finished', 'cancelled', 'interrupted')),
    outcome            TEXT,
    started_at         TEXT    NOT NULL,
    ended_at           TEXT,
    cost_usd           INTEGER,
    cost_unknown       INTEGER NOT NULL DEFAULT 0 CHECK (cost_unknown IN (0, 1)),
    model              TEXT,
    models_used        TEXT    NOT NULL DEFAULT '[]',
    effort             TEXT,
    findings_count     INTEGER CHECK (findings_count IS NULL OR findings_count >= 0),
    engine             TEXT    NOT NULL DEFAULT '',
    provider_usage     TEXT    NOT NULL DEFAULT '',
    cost_estimated     INTEGER NOT NULL DEFAULT 0,
    UNIQUE (benchmark_trial_id, seq)
);
