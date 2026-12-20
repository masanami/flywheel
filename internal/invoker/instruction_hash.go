package invoker

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは、計画の AI と対話の AI へ渡す、埋め込みの指示のハッシュを core へ返す（指示の変更の記録の flywheel の分。
// docs/features/before-start-evaluation.md の「2. 変更の記録」）。core は指示文の中身を知らないままにし、ハッシュだけを受け取る。

var (
	_ core.JudgmentInstructionHasher = (*Launcher)(nil)
	_ core.ChatInstructionHasher     = (*Launcher)(nil)
)

// JudgmentInstructionSHA256 は判断点 j の指示文の本文（Instructions の返り値）の sha256（16 進）。
func (l *Launcher) JudgmentInstructionSHA256(j core.JudgmentPoint) (string, error) {
	text, err := Instructions(j)
	if err != nil {
		return "", err
	}
	return sha256Hex(text), nil
}

// ChatInstructionSHA256 は対話の欄の実行エンジンへ渡す指示の全体（chatSystemPrompt の返り値。chat.md と
// chat_requirements.md をつないだもの）の sha256（16 進）。
func (l *Launcher) ChatInstructionSHA256() (string, error) {
	text, err := chatSystemPrompt()
	if err != nil {
		return "", err
	}
	return sha256Hex(text), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
