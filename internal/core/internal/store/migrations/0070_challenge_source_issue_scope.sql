-- 0070_challenge_source_issue_scope: スキーマ版 70。
-- 課題に、計画の欄「取り込み元の範囲」（source_issue_scope）の列を足す。計画の承認のときに、承認した計画の値（'whole'・'partial'）を記録する。
-- 取り込み元の対応が無い課題と、承認の前の課題と、この列を足す前の課題は NULL のまま（NULL は 'whole' と同じ振る舞い）。
-- 過去の行は書き換えない（NULL）。
ALTER TABLE challenge ADD COLUMN source_issue_scope TEXT CHECK (source_issue_scope IN ('whole', 'partial'));
