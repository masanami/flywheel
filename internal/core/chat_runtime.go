package core

import (
	"context"
	"strings"
	"time"
	"unicode"
)

// ChatSettings は次の発言へ適用する会話固有の設定。空は実行エンジンの既定。
type ChatSettings struct {
	Model  string
	Effort string
}

func (s ChatSettings) validForEngine(engine string) bool {
	if len(s.Model) > 256 || strings.HasPrefix(s.Model, "-") || strings.ContainsFunc(s.Model, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return false
	}
	if engine == "codex" {
		// Codex advertises model-specific effort strings rather than a
		// stable closed enumeration. Reject whitespace/control/oversize.
		return len(s.Effort) <= 32 && !strings.HasPrefix(s.Effort, "-") && !strings.ContainsFunc(s.Effort, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
	}
	switch s.Effort {
	case "", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

// ChatUsage は最後の主会話の API 呼び出しから得た値。ContextWindow が 0 なら残量は不明。
type ChatUsage struct {
	Model         string
	Effort        string
	InputTokens   int64
	ContextWindow int64
	MeasuredAt    time.Time
}

// ChatModel は実行エンジンが報告する選択肢。
type ChatModel struct {
	Value, Name string
	Efforts     []string
}

// ChatRateLimit はアカウントの利用枠。UsedPercent は使用済みの割合。
type ChatRateLimit struct {
	Kind        string
	UsedPercent float64
	ResetsAt    time.Time
}

// ChatRuntimeInfo は会話の外で取得した、実行エンジンのモデル一覧と契約利用枠。
type ChatRuntimeInfo struct {
	Engine     string
	Models     []ChatModel
	RateLimits []ChatRateLimit
	MeasuredAt time.Time
}

// ChatRuntimeProvider は会話に発言を追加せず、情報だけを取得する実行エンジンの追加機能。
type ChatRuntimeProvider interface {
	ChatRuntimeInfo(ctx context.Context, workDir string) (ChatRuntimeInfo, error)
}
