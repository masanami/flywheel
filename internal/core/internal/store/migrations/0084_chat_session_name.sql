-- 対話の欄の会話に、オーナーが付けた名前を持たせる（docs/features/chat-session.md の S6「DB スキーマ: 会話の名前を、会話の行に持つ」）。
-- 空の文字列が「名前が無い」。いまの行は書き換えず、空の文字列になる。
ALTER TABLE chat_session ADD COLUMN name TEXT NOT NULL DEFAULT '';
