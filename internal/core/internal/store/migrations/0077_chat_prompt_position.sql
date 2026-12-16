-- 問いが返事のどこで出たかを、確認の行に持つ（docs/features/chat-session.md の S3）。
-- position_body_chars は問いより前に出た返事の本文の文字数（Unicode のコードポイントの数）、
-- position_activity_count は問いより前に使い始めた道具の数（activity の要素の数。状態は問わない）。
-- 2 つはそろって値を持つか、そろって NULL かのどちらか（列の CHECK で守る。Import が行を直接挿す経路でも効く）。
-- NULL になる行: 許可の確認、返事の合間に断った確認（問いを含む）、この移行より前の行。過去の行へは書き足さない。
ALTER TABLE chat_prompt ADD COLUMN position_body_chars INTEGER
    CHECK (position_body_chars >= 0);
ALTER TABLE chat_prompt ADD COLUMN position_activity_count INTEGER
    CHECK (position_activity_count >= 0 AND (position_body_chars IS NULL) = (position_activity_count IS NULL));
