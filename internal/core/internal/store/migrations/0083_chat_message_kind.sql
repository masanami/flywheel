-- 対話の欄の発言（chat_message）に、種類の列 kind を足す（docs/features/chat-session.md の S5。/compact）。
-- kind は、普通の発言と返事は ''（いままでの行はすべてこれ。書き換えない）、圧縮の 2 行（オーナーが送った /compact の行と、その結果の行）は 'compact'。
ALTER TABLE chat_message ADD COLUMN kind TEXT NOT NULL DEFAULT '' CHECK (kind IN ('', 'compact'));
