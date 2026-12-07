package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは設定の画面の API（GET …/settings）の JSON の形を持つ。宣言（connectors.json・sources.json・agent.json）の
// 構造体をそのまま写さず、出してよい欄だけをここに列挙する（リポジトリの URL・認証の部分は欄に無い）。

// SettingsRepo はリポジトリ 1 件。role は improve（改修する）か ingest_only（Issue を取り込むだけ）。
type SettingsRepo struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// SettingsAmount は金額（USD）と、それが宣言に無く既定の値かどうか。
type SettingsAmount struct {
	Default bool    `json:"default"`
	USD     float64 `json:"usd"`
}

// SettingsSizeBudget は大きさ（S・M・L）ごとの枠（実装・レビュー対応）。
type SettingsSizeBudget struct {
	Impl   SettingsAmount `json:"impl"`
	Review SettingsAmount `json:"review"`
	Size   string         `json:"size"`
}

// SettingsAutoCycle は「自動でサイクルを始めるか」と、それが宣言に無く既定の値かどうか。
type SettingsAutoCycle struct {
	Default bool `json:"default"`
	Enabled bool `json:"enabled"`
}

// SettingsProposalLimit は計画の承認待ちに同時に並べる提案の数と、それが宣言に無く既定の値かどうか。
type SettingsProposalLimit struct {
	Count   int  `json:"count"`
	Default bool `json:"default"`
}

// SettingsResponse は設定の API の成功の形。
type SettingsResponse struct {
	AutoCycle     SettingsAutoCycle     `json:"auto_cycle"`
	CycleBudget   SettingsAmount        `json:"cycle_budget"`
	MaxRunBudget  SettingsAmount        `json:"max_run_budget"`
	ProposalLimit SettingsProposalLimit `json:"proposal_limit"`
	Repos         []SettingsRepo        `json:"repos"`
	SizeBudgets   []SettingsSizeBudget  `json:"size_budgets"`
}

// FromSettings は core の設定を API の形へ写す（欄ごとに列挙して写す。空でも repos・size_budgets は `[]`）。
func FromSettings(s core.WorkspaceSettings) SettingsResponse {
	out := SettingsResponse{
		AutoCycle:     SettingsAutoCycle{Default: s.AutoCycleDefault, Enabled: s.AutoCycle},
		ProposalLimit: SettingsProposalLimit{Count: s.ProposalLimit, Default: s.ProposalLimitDefault},
		CycleBudget:   SettingsAmount{Default: s.CycleBudgetDefault, USD: s.CycleBudgetUSD},
		MaxRunBudget:  SettingsAmount{Default: s.MaxRunBudgetDefault, USD: s.MaxRunBudgetUSD},
		Repos:         make([]SettingsRepo, 0, len(s.Repos)),
		SizeBudgets:   make([]SettingsSizeBudget, 0, len(s.SizeBudgets)),
	}
	for _, r := range s.Repos {
		out.Repos = append(out.Repos, SettingsRepo{Name: r.Name, Role: string(r.Role)})
	}
	for _, b := range s.SizeBudgets {
		out.SizeBudgets = append(out.SizeBudgets, SettingsSizeBudget{
			Impl:   SettingsAmount{Default: b.ImplDefault, USD: b.ImplUSD},
			Review: SettingsAmount{Default: b.ReviewDefault, USD: b.ReviewUSD},
			Size:   b.Size,
		})
	}
	return out
}
