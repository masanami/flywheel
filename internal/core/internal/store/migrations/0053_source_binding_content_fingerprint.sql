-- 取り込み元の題名＋本文の指紋。content_fingerprint は上流で最後に観測した値、
-- read_content_fingerprint は「既読」にした時点の値。更新日時だけの変化と、題名・本文の変化を
-- 区別するために使う。既存の fingerprint（本文だけの指紋）の意味は変えない。
-- 既存の行は NULL（未観測）で、次に取り込みが上流を読んだときに両方が同じ値で埋まる
-- （NULL の間は題名・本文の変化として扱わない）。
ALTER TABLE source_binding ADD COLUMN content_fingerprint TEXT;
ALTER TABLE source_binding ADD COLUMN read_content_fingerprint TEXT;
