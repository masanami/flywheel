-- 仮決めを直した後の操作（S2。docs/features/supervisor-provisional-decisions.md の「直す（S2）」）。
-- correction_effect は replan（計画を作り直す）・new_challenge（直しの課題を作った）・none（取り下げた課題なので記録だけ）。
-- correction_challenge_id は new_challenge のときだけ値を持ち、new_challenge では必ず値を持つ。correction_effect は status が corrected の行だけが持つ。
-- 組み合わせの整合は列の CHECK で守る（core の直す口だけでなく、Import が行を直接挿す経路でも食い違う行を入れない）。
-- 直していない行と、この移行の前の行は NULL。直しの文の列 correction は 0072 で作り済み。
ALTER TABLE provisional_decision ADD COLUMN correction_effect TEXT
    CHECK (correction_effect IS NULL OR (correction_effect IN ('replan', 'new_challenge', 'none') AND status = 'corrected'));
ALTER TABLE provisional_decision ADD COLUMN correction_challenge_id INTEGER REFERENCES challenge (id)
    CHECK ((correction_challenge_id IS NULL AND IFNULL(correction_effect, '') <> 'new_challenge')
        OR (correction_challenge_id IS NOT NULL AND IFNULL(correction_effect, '') = 'new_challenge'));
