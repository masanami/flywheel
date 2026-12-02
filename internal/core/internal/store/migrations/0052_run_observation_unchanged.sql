-- 変化の無かった状態確認の印（1 = 費用の差 0・状態・要求・要約が前回と同じ・成果物の追加なし・成功の状態確認）。過去の行は 0 のまま。
ALTER TABLE run ADD COLUMN observation_unchanged INTEGER NOT NULL DEFAULT 0;
-- 最後に読んだ成果物の一覧の指紋（成果物の追加の有無を、前回と比べて決めるため）。過去の行は NULL（初回の比較は変化ありとして扱う）。
ALTER TABLE contract_run ADD COLUMN artifact_fp TEXT;
-- 契約のコマンドの run が結び付く契約の実行（委譲）。開始の run は契約の実行を作った後に、既存の実行へのコマンドの run は呼んだ時に入れる。
-- 変化の無かった確認を委譲ごとに束ねるため。過去の行は NULL（開始の run は contract_run.start_run_id から埋める）。
ALTER TABLE run ADD COLUMN contract_run_id INTEGER;
UPDATE run SET contract_run_id = (SELECT cr.id FROM contract_run cr WHERE cr.start_run_id = run.id) WHERE kind = 'contract';
