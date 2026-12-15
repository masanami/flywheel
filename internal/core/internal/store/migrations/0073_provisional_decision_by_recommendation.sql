-- 仮決め（provisional_decision）に、推奨による仮決めの印を持たせる（C-162 S2）。
-- by_recommendation は、任せるモードで推奨と同じ答えとして、根拠の件数の検査を外して受けた答えの仮決めだけが 1 になる（ほかは 0）。
-- 既存の行は 0（偽）になる。過去の仮決めから、真の行を作らない（推奨と同じだったかを、この移行では判定しない）。
ALTER TABLE provisional_decision ADD COLUMN by_recommendation INTEGER NOT NULL DEFAULT 0 CHECK (by_recommendation IN (0, 1));
