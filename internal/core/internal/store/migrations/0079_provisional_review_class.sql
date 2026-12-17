-- 仮決め（provisional_decision）に、区分と、行ごとの表示の値を持たせる（docs/features/supervisor-provisional-decisions.md の S5・決定 14）。
-- review_class は見てほしいもの（review）か記録だけのもの（record_only）。記録するときに決めて書き、後から変えない。空にしない。
-- summary・reason は監督役が書いた値、alternatives は文字列の JSON 配列（flywheel が選択肢から作ったほかの案か、監督役が書いた値）。
-- 3 つは、無ければ NULL（読むときに規則で組み立てる）。この移行では埋めない。
-- 移行の前に記録された行は、種類 approve_plan だけを記録だけに、ほかを見てほしいものにする（何が混ざっているか後から確かめられないので、
-- 迷うものとして扱う）。確かめの状態・時刻・直しの列は変えない。
ALTER TABLE provisional_decision ADD COLUMN review_class TEXT NOT NULL DEFAULT 'review' CHECK (review_class IN ('review', 'record_only'));
ALTER TABLE provisional_decision ADD COLUMN summary TEXT;
ALTER TABLE provisional_decision ADD COLUMN reason TEXT;
ALTER TABLE provisional_decision ADD COLUMN alternatives TEXT;
UPDATE provisional_decision SET review_class = 'record_only' WHERE kind = 'approve_plan';
