package view

import "github.com/masanami/flywheel/internal/core"

// ChatSettings は対話のモデルと effort の選択値。
type ChatSettings struct {
	Effort string `json:"effort"`
	Model  string `json:"model"`
}

// ChatUsage は主会話で観測した直近の実行モデルとコンテキストの情報。
type ChatUsage struct {
	ContextWindow int64  `json:"context_window"`
	Effort        string `json:"effort,omitempty"`
	InputTokens   int64  `json:"input_tokens"`
	MeasuredAt    string `json:"measured_at"`
	Model         string `json:"model"`
}

// ChatModel は実行エンジンから取得したモデルと対応 effort。
type ChatModel struct {
	Efforts []string `json:"efforts"`
	Name    string   `json:"name"`
	Value   string   `json:"value"`
}

// ChatRateLimit は契約利用枠の使用率とリセット時刻。
type ChatRateLimit struct {
	Kind        string  `json:"kind"`
	ResetsAt    *string `json:"resets_at"`
	UsedPercent float64 `json:"used_percent"`
}

// ChatRuntimeInfo は会話と別に取得したモデル一覧・契約利用枠。
type ChatRuntimeInfo struct {
	Engine     string          `json:"engine,omitempty"`
	MeasuredAt string          `json:"measured_at"`
	Models     []ChatModel     `json:"models"`
	RateLimits []ChatRateLimit `json:"rate_limits"`
}

// FromChatRuntimeInfo は実行エンジンの情報を画面用に変換する。
func FromChatRuntimeInfo(info core.ChatRuntimeInfo) ChatRuntimeInfo {
	out := ChatRuntimeInfo{
		Engine: info.Engine, MeasuredAt: FormatTimestamp(info.MeasuredAt),
		Models:     make([]ChatModel, 0, len(info.Models)),
		RateLimits: make([]ChatRateLimit, 0, len(info.RateLimits)),
	}
	for _, m := range info.Models {
		out.Models = append(out.Models, ChatModel{Efforts: m.Efforts, Name: m.Name, Value: m.Value})
	}
	for _, r := range info.RateLimits {
		var reset *string
		if !r.ResetsAt.IsZero() {
			t := FormatTimestamp(r.ResetsAt)
			reset = &t
		}
		out.RateLimits = append(out.RateLimits, ChatRateLimit{Kind: r.Kind, ResetsAt: reset, UsedPercent: r.UsedPercent})
	}
	return out
}
