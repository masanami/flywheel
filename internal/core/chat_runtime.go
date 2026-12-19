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

// ChatUsage は返事 1 回の終わりに実行エンジンから得た観測（invoker から core への入力）。取れなかった項目は
// Model・Effort が空、ContextWindow が 0。会話に残す値は ChatSessionUsage（項目ごとの取得時刻つき）。
type ChatUsage struct {
	Model         string
	Effort        string
	InputTokens   int64
	ContextWindow int64
	MeasuredAt    time.Time
}

// ChatMeasuredText は取得時刻つきの文字列の値。
type ChatMeasuredText struct {
	Value      string
	MeasuredAt time.Time
}

// ChatMeasuredContext は取得時刻つきのコンテキストの値。入力の量と窓の大きさは 1 組で置き換える。
type ChatMeasuredContext struct {
	InputTokens, ContextWindow int64
	MeasuredAt                 time.Time
}

// ChatSessionUsage は会話に残した値。取れていない項目は nil（値も取得時刻も無い）。
type ChatSessionUsage struct {
	Model, Effort *ChatMeasuredText
	Context       *ChatMeasuredContext
}

// ChatModel は実行エンジンが報告する選択肢。
type ChatModel struct {
	Value, Name string
	Efforts     []string
}

// ChatRateLimit はアカウントの利用枠。UsedPercent は使用済みの割合。ResetsAt がゼロなら返らなかった。
type ChatRateLimit struct {
	Kind        string
	UsedPercent float64
	ResetsAt    time.Time
	MeasuredAt  time.Time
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
