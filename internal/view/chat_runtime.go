package view

import "github.com/masanami/flywheel/internal/core"

// ChatSettings は対話のモデルと effort の選択値。
type ChatSettings struct {
	Effort string `json:"effort"`
	Model  string `json:"model"`
}

// ChatUsage は会話に残した実行モデル・effort・コンテキストの値。項目ごとに値と取得時刻が組で、取れていない項目は
// 値も取得時刻も null。
type ChatUsage struct {
	ContextMeasuredAt *string `json:"context_measured_at"`
	ContextWindow     *int64  `json:"context_window"`
	Effort            *string `json:"effort"`
	EffortMeasuredAt  *string `json:"effort_measured_at"`
	InputTokens       *int64  `json:"input_tokens"`
	Model             *string `json:"model"`
	ModelMeasuredAt   *string `json:"model_measured_at"`
}

// ChatModel は実行エンジンから取得したモデルと対応 effort。
type ChatModel struct {
	Efforts []string `json:"efforts"`
	Name    string   `json:"name"`
	Value   string   `json:"value"`
}

// ChatRateLimit は契約利用枠の使用率とリセット時刻と取得時刻。
type ChatRateLimit struct {
	Kind        string  `json:"kind"`
	MeasuredAt  string  `json:"measured_at"`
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
	out.RateLimits = fromChatRateLimits(info.RateLimits)
	return out
}

// fromChatRateLimits は枠の値を画面用に変換する（GET …/chat と GET …/chat/runtime で要素の形を同じにする）。無ければ空のスライス。
func fromChatRateLimits(limits []core.ChatRateLimit) []ChatRateLimit {
	out := make([]ChatRateLimit, 0, len(limits))
	for _, r := range limits {
		var reset *string
		if !r.ResetsAt.IsZero() {
			t := FormatTimestamp(r.ResetsAt)
			reset = &t
		}
		out = append(out, ChatRateLimit{Kind: r.Kind, MeasuredAt: FormatTimestamp(r.MeasuredAt), ResetsAt: reset, UsedPercent: r.UsedPercent})
	}
	return out
}

// fromChatSessionUsage は会話に残した値を画面用に変換する。
func fromChatSessionUsage(u *core.ChatSessionUsage) *ChatUsage {
	out := &ChatUsage{}
	if m := u.Model; m != nil {
		v, at := m.Value, FormatTimestamp(m.MeasuredAt)
		out.Model, out.ModelMeasuredAt = &v, &at
	}
	if e := u.Effort; e != nil {
		v, at := e.Value, FormatTimestamp(e.MeasuredAt)
		out.Effort, out.EffortMeasuredAt = &v, &at
	}
	if c := u.Context; c != nil {
		tokens, window, at := c.InputTokens, c.ContextWindow, FormatTimestamp(c.MeasuredAt)
		out.InputTokens, out.ContextWindow, out.ContextMeasuredAt = &tokens, &window, &at
	}
	return out
}
