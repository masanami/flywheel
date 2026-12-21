-- 反映の操作に付く問い（操作の問い）の表（docs/features/core-redesign.md の反映の段・docs/features/ci-wait-once-before-main.md の S2）。
-- 完了の課題の、承認済みの反映の操作に結び付いた上げる依頼（契約の実行の種類が reflect）が、検査の失敗の待ち（選択肢に fix か rerun があるもの）に
-- 居るとき、保留（hold）は完了の課題に作れないので、この表へ問いを 1 行立てる。いまの行は変えない（表を足すだけ）。
-- 開いている問い（closed_at が空）は 1 つの操作に 1 つまで。回答を記録した後も、上げる依頼へ送り終える（handed_at）まで開いたままにする。
CREATE TABLE operation_question (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    operation_id INTEGER NOT NULL REFERENCES operation(id),
    contract_run_id INTEGER NOT NULL REFERENCES contract_run(id),
    -- 止まった理由（何の検査が落ちたか・落ちた出力の末尾）。
    reason TEXT NOT NULL,
    -- 選択肢の JSON 配列（[{"id","label","effect"}]。fix・rerun・abort のうち待ちが持つもの）。
    options TEXT NOT NULL,
    raised_at TEXT NOT NULL,
    -- 待ちの見分け（待ちの文・選択肢・前に答えた回数のハッシュ）。同じ実行の中で別の待ちに替わったら、別の問いにする。
    wait_key TEXT NOT NULL DEFAULT '',
    -- 回答（選んだ選択肢・添えた文・答えた者・経路・本人確認の方式・会話の手がかり・時刻）。未回答は answer_option が空。
    answer_option TEXT,
    answer_text TEXT,
    answered_at TEXT,
    answered_by TEXT,
    answered_channel TEXT,
    answered_verification TEXT,
    relay_session TEXT,
    relay_quote TEXT,
    -- 上げる依頼へ回答を送り終えた時刻（再開の成功）。空は未送信。
    handed_at TEXT,
    -- 閉じた時刻と理由（handed・advanced・approval_gone・challenge_reopened・withdrawn・aborted）。
    closed_at TEXT,
    closed_reason TEXT,
    -- 送った文が上げるフローのどのステップにも届かなかった（note_delivered が偽）。
    note_undelivered INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_operation_question_open ON operation_question (operation_id) WHERE closed_at IS NULL;
CREATE INDEX idx_operation_question_operation ON operation_question (operation_id);
