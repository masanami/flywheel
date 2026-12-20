-- 一覧・状況・あなた待ちの読み取りが、終わった実行・済んだ作業ログの件数に比例して重くならないように、索引だけを足す
-- （docs/features/screen-refresh.md の「記録が増えても遅くなり続けないようにする」）。表と列は変えず、過去の行も書き換えない。

-- 取り下げの作業ログ（loadJ8WithdrawCuts）を、課題ごとの最後の 1 件だけ読む。
CREATE INDEX idx_activity_entity_action ON activity (entity, entity_id, action);

-- 終わっていない実行の心拍（課題のカード）を、終わった実行を読まずに引く。
CREATE INDEX idx_run_open_started ON run (challenge_id, started_at) WHERE ended_at IS NULL;

-- スロットごとの直近の実行（課題のカード）を、スロットの最後の 1 件から引く。
CREATE INDEX idx_run_slot_started ON run (slot_id, started_at) WHERE slot_id IS NOT NULL;

-- 課題・タスクの費用の合計（予算の判定）を、実行の行の本体に触れず、索引だけで求める。
CREATE INDEX idx_run_spend_challenge ON run (challenge_id, budget_bucket, plan_version, cost_usd) WHERE reflect = 0;
CREATE INDEX idx_run_spend_task ON run (task_id, budget_bucket, cost_usd) WHERE reflect = 0;

-- 計画の版・枠ごとに最後に終わった実行（実装枠の打ち切りの判定）を、並べ替えずに最後の 1 件から引く。
CREATE INDEX idx_run_last_ended ON run (challenge_id, plan_version, budget_bucket, COALESCE(observation_last_run_id, id)) WHERE ended_at IS NOT NULL AND reflect = 0;

-- タスクの最後に終わった実装枠の実行（実装枠の打ち切りの判定）を、並べ替えずに最後の 1 件から引く。
CREATE INDEX idx_run_task_last_ended ON run (task_id, budget_bucket, COALESCE(observation_last_run_id, id)) WHERE ended_at IS NOT NULL AND reflect = 0;

-- 課題の最新の PR（検証中で待ちが長い課題）を、実行ごとに成果物の行を読まずに引く。
CREATE INDEX idx_run_artifact_run_kind ON run_artifact (run_id, kind);

-- 失敗の上限の数え（失敗した契約の start の run）を、課題の実行をすべて読まずに引く。
CREATE INDEX idx_run_contract_failed ON run (challenge_id) WHERE kind = 'contract' AND result IS NOT NULL AND result <> 'succeeded';
CREATE INDEX idx_contract_run_start_run ON contract_run (start_run_id);
CREATE INDEX idx_contract_run_challenge ON contract_run (challenge_id);
CREATE INDEX idx_hold_run ON hold (run_id) WHERE run_id IS NOT NULL;
