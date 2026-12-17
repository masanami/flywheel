package core

import (
	"encoding/json"
	"errors"
	"strings"
)

// 設定の画面（GET …/settings）が読む、いま効いている設定の読み出し。宣言の構造体をそのまま外へ出さず、
// 出してよい欄だけをこの型へ写す（リポジトリの URL・接続ツールの起動の引数・判断点ごとの上限額などは載せない）。

// SettingsRepoRole はリポジトリの役割。「読むだけ」の役割は設けない。
type SettingsRepoRole string

const (
	// SettingsRoleImprove は改修するリポジトリ（委譲先の宣言 connectors.json の repos にあるもの）。
	SettingsRoleImprove SettingsRepoRole = "improve"
	// SettingsRoleIngestOnly は Issue を取り込むだけのリポジトリ（取り込み元 sources.json にあり、委譲先に無いもの）。
	SettingsRoleIngestOnly SettingsRepoRole = "ingest_only"
)

// SettingsRepo は画面に出すリポジトリ 1 件。Name だけを持つ（改修するものは宣言の name、取り込むだけのものは
// 取り込み元の `<owner>/<name>`）。委譲先の宣言の remote は持たない。
type SettingsRepo struct {
	Name string
	Role SettingsRepoRole
}

// SettingsSizeBudget は大きさ（S・M・L）ごとの枠。Default の付いた値は宣言に無く、既定の値を出している。
type SettingsSizeBudget struct {
	Size          string
	ImplUSD       float64
	ReviewUSD     float64
	ImplDefault   bool
	ReviewDefault bool
}

// WorkspaceSettings はいま効いている設定。
type WorkspaceSettings struct {
	Repos               []SettingsRepo
	CycleBudgetUSD      float64
	CycleBudgetDefault  bool
	MaxRunBudgetUSD     float64
	MaxRunBudgetDefault bool
	SizeBudgets         []SettingsSizeBudget
	MaxParallelRuns     int
	AutoCycle           bool
	AutoCycleDefault    bool
	// ProposalLimit は計画の承認待ちに同時に並べる提案の数。
	ProposalLimit        int
	ProposalLimitDefault bool
	// Autonomy はいま効いている自走のモード。AutonomyDefault は autonomy も supervisor も書いていない既定か
	// （supervisor から読み替えたときは偽）。
	Autonomy        AutonomyMode
	AutonomyDefault bool
	// Version は読んだときの agent.json の中身の版。書き換え（UpdateSettings）に添える。
	Version string
}

// SettingsDeclarationFile は設定の読み出しに失敗した宣言のファイル名を持つエラー。Err は errors.Is で
// ErrConfigInvalid などに辿れる。Error() の文は宣言の中身（URL など）を含めない（外へ返してよい）。
type SettingsDeclarationFile struct {
	File string
	Err  error
}

func (e *SettingsDeclarationFile) Error() string {
	return e.File + " を読めない（形が正しくない）"
}

func (e *SettingsDeclarationFile) Unwrap() error { return e.Err }

// Is は読めなかった宣言を、どの原因でも ErrConfigInvalid として扱う（API は config_invalid で返す）。
func (e *SettingsDeclarationFile) Is(target error) bool { return target == ErrConfigInvalid }

// ReadSettings はワークスペースの宣言（connectors.json・sources.json・agent.json）を読み、いま効いている設定を返す。
// connectors.json・sources.json が無いときはその分を空にする。形が正しくない宣言は *SettingsDeclarationFile
// （中身を含まない文）で返す。ストアには書かない。
func (s *Store) ReadSettings() (WorkspaceSettings, error) {
	base := s.Workspace()
	var out WorkspaceSettings

	conns, err := LoadConnectorsDeclaration(base)
	if err != nil && !errors.Is(err, ErrConfigNotFound) {
		return out, &SettingsDeclarationFile{File: "connectors.json", Err: err}
	}
	srcs, err := LoadSourcesDeclaration(base)
	if err != nil && !errors.Is(err, ErrConfigNotFound) {
		return out, &SettingsDeclarationFile{File: "sources.json", Err: err}
	}
	data, exists, agent, err := readAgentFile(base)
	if err != nil {
		return out, &SettingsDeclarationFile{File: "agent.json", Err: err}
	}
	declared, err := agentDeclaredKeys(data, exists)
	if err != nil {
		return out, &SettingsDeclarationFile{File: "agent.json", Err: err}
	}
	out.Version = settingsVersion(data, exists)

	out.Repos = settingsRepos(conns, srcs)

	out.CycleBudgetUSD, out.CycleBudgetDefault = agent.CycleBudgetUSD, !declared.top["cycle_budget_usd"]
	out.MaxRunBudgetUSD, out.MaxRunBudgetDefault = agent.MaxRunBudgetUSD, !declared.top["max_run_budget_usd"]
	out.MaxParallelRuns = agent.MaxParallelRuns
	out.AutoCycle, out.AutoCycleDefault = agent.AutoCycle, !declared.top["auto_cycle"]
	out.Autonomy, out.AutonomyDefault = agent.Mode(), agent.AutonomyIsDefault()
	out.ProposalLimit, out.ProposalLimitDefault = agent.ProposalLimit, !declared.top["proposal_limit"]
	for _, sz := range []struct {
		name string
		pair SizeBudgetPair
	}{{"S", agent.SizeBudgetsUSD.S}, {"M", agent.SizeBudgetsUSD.M}, {"L", agent.SizeBudgetsUSD.L}} {
		keys := declared.sizes[sz.name]
		out.SizeBudgets = append(out.SizeBudgets, SettingsSizeBudget{
			Size: sz.name, ImplUSD: sz.pair.Impl, ReviewUSD: sz.pair.Review,
			ImplDefault: !keys["impl"], ReviewDefault: !keys["review"],
		})
	}
	return out, nil
}

// settingsRepos は役割つきのリポジトリの一覧を作る。改修するもの（委譲先の宣言の順）、続けて取り込むだけのもの
// （取り込み元の宣言の順）。取り込み元のリポジトリが委譲先の remote に（大文字小文字を無視して）
// 一致すれば、改修するほうに数える。
func settingsRepos(conns *ConnectorsDeclaration, srcs *SourcesDeclaration) []SettingsRepo {
	repos := []SettingsRepo{}
	improve := map[string]bool{}
	if conns != nil {
		for _, r := range conns.Repos {
			repos = append(repos, SettingsRepo{Name: r.Name, Role: SettingsRoleImprove})
			improve[strings.ToLower(r.Remote)] = true
		}
	}
	if srcs != nil {
		for _, e := range srcs.Sources {
			for _, r := range e.Repos {
				if improve[strings.ToLower(r)] {
					continue
				}
				repos = append(repos, SettingsRepo{Name: r, Role: SettingsRoleIngestOnly})
			}
		}
	}
	return repos
}

type agentKeys struct {
	top   map[string]bool
	sizes map[string]map[string]bool
}

// agentDeclaredKeys は agent.json の中身 data が書いているキー（最上位と、size_budgets_usd の大きさごとの impl・review）
// を返す。書いていない値は「既定」と表示するために使う。ファイルが無ければ全部書いていない。読み込みの検証は
// readAgentFile が済ませているので、ここでは形の確認だけをする。
func agentDeclaredKeys(data []byte, exists bool) (agentKeys, error) {
	keys := agentKeys{top: map[string]bool{}, sizes: map[string]map[string]bool{}}
	if !exists {
		return keys, nil
	}
	raw, err := decodeStrictJSONObject(data)
	if err != nil {
		return keys, err
	}
	for k := range raw {
		keys.top[k] = true
	}
	var sizes map[string]map[string]json.RawMessage
	if v, ok := raw["size_budgets_usd"]; ok {
		if err := json.Unmarshal(v, &sizes); err != nil {
			return keys, err
		}
	}
	for size, m := range sizes {
		keys.sizes[size] = map[string]bool{}
		for k := range m {
			keys.sizes[size][k] = true
		}
	}
	return keys, nil
}
