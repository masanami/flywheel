-- 0054_hold_closed_reason: スキーマ版 54。
--
-- 完了・取り下げになった課題に、回答済みのまま閉じられずに残った保留を閉じる。
-- 保留を閉じた理由（hold.closed_reason）を足し、完了・取り下げの課題の閉じていない保留（回答済みを含む）へ
-- 閉じた時刻と理由を付ける。閉じた時刻は課題の更新時刻と回答の時刻の遅い方（回答より前に閉じたことにしない）。
-- 回答・回答者・回答の時刻・回答の経路は変えない。回答なしで閉じてあった保留（closed_at が非 NULL）には触れない。
--
-- 周の記録（cycle）に、周を始めたプロセス（pid・host）を足す。終わりの記録が無いまま止まった周を中断で閉じるときに、
-- プロセスの生死で判定する。この版より前の周は NULL のまま（生死が分からないので、経過時間などの代わりの条件で判定する）。

ALTER TABLE hold ADD COLUMN closed_reason TEXT;

UPDATE hold
   SET closed_at = (SELECT MAX(c.updated_at, COALESCE(hold.answered_at, c.updated_at))
                      FROM challenge c WHERE c.id = hold.challenge_id),
       closed_reason = '課題が完了・取り下げになったため'
 WHERE closed_at IS NULL
   AND challenge_id IN (SELECT id FROM challenge WHERE status IN ('done', 'withdrawn'));

ALTER TABLE cycle ADD COLUMN pid INTEGER;
ALTER TABLE cycle ADD COLUMN host TEXT;
