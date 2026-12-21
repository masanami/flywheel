-- 取り込んだ Issue（課題の取り込み元の対応）を、課題の完了と必要な反映の後に flywheel が閉じるための記録
-- （docs/features/partial-source-issue-scope.md の「課題が main に入ったら、取り込んだ Issue を必ず閉じる」）。
-- 1 つの課題に 1 行。完了への遷移のときに作る（取り込み元の対応がある・flywheel が作った Issue でない・計画の範囲が partial でない課題）。
-- 既存の課題には行を作らない（この移行の前に完了していた課題の Issue は閉じない）。
-- challenge_issue には行を足さない（flywheel が作った Issue かをその表で見分けているため）。
CREATE TABLE source_issue_close (
    challenge_id INTEGER PRIMARY KEY REFERENCES challenge(id),
    -- 完了のときの取り込み元の対応。完了の後に付け替えられたら、別の Issue を閉じない。
    external_key TEXT NOT NULL,
    marker TEXT NOT NULL UNIQUE,
    close_state TEXT NOT NULL DEFAULT 'pending',
    close_failures INTEGER NOT NULL DEFAULT 0,
    close_error TEXT NOT NULL DEFAULT ''
);
