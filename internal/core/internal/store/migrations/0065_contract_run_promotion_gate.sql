-- 0065_contract_run_promotion_gate: スキーマ版 65。
-- 契約の実行に、フローの昇格前の検査（ステップ promotion-gate）の最後の記録（契約の出力の promotion_gate。結果・検査したコミット・説明）を持たせる。
-- 課題の単位の確かめが、PR の head の検査の結果を読むための材料。
-- 契約の出力に promotion_gate が無い実行・過去の行は NULL のまま（書き換えない）。
ALTER TABLE contract_run ADD COLUMN promotion_gate TEXT;
-- 課題の単位の確かめが、この上げる依頼の昇格前の検査の記録を待っている印（1 = 待っている）。検証中の課題の、レビュー待ちの上げる依頼は
-- ふだん読み直さないので、この印がある間だけ読み直して、新しい記録と、依頼の終わり（取り消し・失敗）を受け取る。
ALTER TABLE contract_run ADD COLUMN promotion_awaited INTEGER NOT NULL DEFAULT 0;
