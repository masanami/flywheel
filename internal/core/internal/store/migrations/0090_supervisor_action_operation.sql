-- 対処の記録（supervisor_action）に、反映の操作の ID を付ける列（docs/features/ci-wait-once-before-main.md の S3）。
-- 完了の課題の、承認済みの反映の操作に結び付いた上げる依頼の検査の失敗の待ちへ、スーパーバイザーが先に答えた記録だけが持つ（ほかは NULL）。
-- 「直す」と答えた記録を、反映の操作と時刻から引けるようにする。いまの行は変えない（列を足すだけ）。
ALTER TABLE supervisor_action ADD COLUMN operation_id INTEGER REFERENCES operation (id);
CREATE INDEX supervisor_action_operation ON supervisor_action (operation_id, id) WHERE operation_id IS NOT NULL;
