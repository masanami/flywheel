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

// SettingsAutonomy はいま効いている自走のモード（cautious・standard・delegated）と、それが宣言に無く既定の値かどうか
// （autonomy も supervisor も無いときだけ真。supervisor から読み替えたときは偽）。
type SettingsAutonomy struct {
	Default bool   `json:"default"`
	Value   string `json:"value"`
}

// SettingsProposalLimit は計画の承認待ちに同時に並べる提案の数と、それが宣言に無く既定の値かどうか。
type SettingsProposalLimit struct {
	Count   int  `json:"count"`
	Default bool `json:"default"`
}

// SettingsResponse は設定の API の成功の形。
type SettingsResponse struct {
	Autonomy      SettingsAutonomy      `json:"autonomy"`
	AutoCycle     SettingsAutoCycle     `json:"auto_cycle"`
	CycleBudget   SettingsAmount        `json:"cycle_budget"`
	MaxRunBudget  SettingsAmount        `json:"max_run_budget"`
	ProposalLimit SettingsProposalLimit `json:"proposal_limit"`
	Repos         []SettingsRepo        `json:"repos"`
	SizeBudgets   []SettingsSizeBudget  `json:"size_budgets"`
	Version       string                `json:"version"`
}

// SettingsUpdateRequest は `POST …/settings` の本文。null（省略）の欄は変えない。expected_version は読んだ
// SettingsResponse の version（必須）。
type SettingsUpdateRequest struct {
	Autonomy        *string  `json:"autonomy,omitempty"`
	AutoCycle       *bool    `json:"auto_cycle,omitempty"`
	CycleBudgetUSD  *float64 `json:"cycle_budget_usd,omitempty"`
	ExpectedVersion string   `json:"expected_version"`
	MaxRunBudgetUSD *float64 `json:"max_run_budget_usd,omitempty"`
}

// SettingsCommit は書き換えた宣言のコミットの結果。outcome は committed・unchanged・not_git・ignored・failed。
// failed でも書き換えは残る。
type SettingsCommit struct {
	Commit  *string `json:"commit"`
	Detail  *string `json:"detail"`
	Outcome string  `json:"outcome"`
}

// SettingsUpdateResponse は `POST …/settings` と `flywheel settings set` の成功の形。changed は書き換えた
// agent.json のキー（無ければ `[]`）。
type SettingsUpdateResponse struct {
	Changed []string       `json:"changed"`
	Commit  SettingsCommit `json:"commit"`
	Version string         `json:"version"`
}

// FromSettingsUpdate は core の書き換えの結果を API の形へ写す。
func FromSettingsUpdate(r core.SettingsUpdateResult) SettingsUpdateResponse {
	optional := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return SettingsUpdateResponse{
		Changed: append([]string{}, r.Changed...),
		Commit: SettingsCommit{
			Commit:  optional(r.Commit.Commit),
			Detail:  optional(r.Commit.Detail),
			Outcome: string(r.Commit.Outcome),
		},
		Version: r.Version,
	}
}

// FromSettings は core の設定を API の形へ写す（欄ごとに列挙して写す。空でも repos・size_budgets は `[]`）。
func FromSettings(s core.WorkspaceSettings) SettingsResponse {
	out := SettingsResponse{
		Autonomy:      SettingsAutonomy{Default: s.AutonomyDefault, Value: string(s.Autonomy)},
		AutoCycle:     SettingsAutoCycle{Default: s.AutoCycleDefault, Enabled: s.AutoCycle},
		ProposalLimit: SettingsProposalLimit{Count: s.ProposalLimit, Default: s.ProposalLimitDefault},
		CycleBudget:   SettingsAmount{Default: s.CycleBudgetDefault, USD: s.CycleBudgetUSD},
		MaxRunBudget:  SettingsAmount{Default: s.MaxRunBudgetDefault, USD: s.MaxRunBudgetUSD},
		Repos:         make([]SettingsRepo, 0, len(s.Repos)),
		SizeBudgets:   make([]SettingsSizeBudget, 0, len(s.SizeBudgets)),
		Version:       s.Version,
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
