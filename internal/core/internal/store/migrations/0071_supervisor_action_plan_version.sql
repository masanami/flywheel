-- 任せるモードの計画の承認の出番（止まり方 plan_approval）の対処の記録に、課題の計画の版と、オーナーへ上げるときの推奨を持たせる。
-- plan_version は plan_approval の記録だけが持つ（ほかは NULL）。recommendation は plan_approval の escalate の記録だけが書く（ほかは空文字。
-- 保留の道の推奨は、保留の supervisor_recommendation に残す）。既存の行は、plan_version が NULL・recommendation が空文字になる。
ALTER TABLE supervisor_action ADD COLUMN plan_version INTEGER;
ALTER TABLE supervisor_action ADD COLUMN recommendation TEXT NOT NULL DEFAULT '';
