-- 引き取り中のタスクの印（失敗の保留への回答「引き取る」。NULL は引き取っていない）。
ALTER TABLE task ADD COLUMN taken_over_at TEXT;
-- failed・cancelled で終わった契約の実行が残したブランチと作業ツリー（委譲し直す実行が引き継ぐ。NULL は分からない・残していない）。
ALTER TABLE contract_run ADD COLUMN left_branch TEXT;
ALTER TABLE contract_run ADD COLUMN left_work_tree TEXT;
