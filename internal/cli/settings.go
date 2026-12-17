package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは `flywheel settings set` の実装。検査・書き込み・コミット・作業ログは core（UpdateSettings）が持つ。

func runSettingsSet(a Args) (any, error) {
	in, err := settingsUpdateFromArgs(a)
	if err != nil {
		return nil, err
	}
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	if err := core.PrepareSettingsUpdate(in); err != nil {
		return nil, mapCoreErr(err)
	}
	cur, err := a.Store.ReadSettings()
	if err != nil {
		return nil, mapCoreErr(err)
	}
	// 要約を見せた後に宣言が変わっていれば書かない。
	in.ExpectedVersion = cur.Version
	var b strings.Builder
	b.WriteString("次の設定を .flywheel/agent.json に書きます。\n")
	if v := in.AutoCycle; v != nil {
		fmt.Fprintf(&b, "  自動でサイクルを始めるか: %s → %s\n", onOff(cur.AutoCycle), onOff(*v))
	}
	if v := in.CycleBudgetUSD; v != nil {
		fmt.Fprintf(&b, "  サイクル 1 回の上限（USD）: %v → %v\n", cur.CycleBudgetUSD, *v)
	}
	if v := in.MaxRunBudgetUSD; v != nil {
		fmt.Fprintf(&b, "  1 回の実行の上限（USD）: %v → %v\n", cur.MaxRunBudgetUSD, *v)
	}
	if v := in.MaxParallelRuns; v != nil {
		fmt.Fprintf(&b, "  同時に動かす数: %d → %d\n", cur.MaxParallelRuns, *v)
	}
	if v := in.Autonomy; v != nil {
		fmt.Fprintf(&b, "  自走のモード: %s → %s\n", autonomyWord(cur.Autonomy), autonomyWord(*v))
	}
	for _, e := range in.SizeBudgets {
		old := sizeBudgetCurrent(cur, e.Size, e.Kind)
		fmt.Fprintf(&b, "  大きさ %s の%sの枠（USD）: %v → %v\n", e.Size, sizeKindWord(e.Kind), old, e.USD)
	}
	att, err := core.Verify(channelFor(a), verifier, b.String(), core.SettingsAttestationTarget)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	res, err := a.Store.UpdateSettings(context.Background(), git.NewWorkspace(), in, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromSettingsUpdate(*res), text: settingsUpdateText(*res)}, nil
}

// settingsUpdateFromArgs は引数を書き換えの入力にする。欄の指定が無ければ使い方の誤り、値の形の誤りは validation_failed。
func settingsUpdateFromArgs(a Args) (core.SettingsUpdate, error) {
	var in core.SettingsUpdate
	if v, ok := a.Values["auto-cycle"]; ok {
		if v != "on" && v != "off" {
			return in, NewError(CodeValidationFailed, "--auto-cycle は on か off で指定してください")
		}
		b := v == "on"
		in.AutoCycle = &b
	}
	for _, f := range []struct {
		name string
		dst  **float64
	}{{"cycle-budget-usd", &in.CycleBudgetUSD}, {"max-run-budget-usd", &in.MaxRunBudgetUSD}} {
		v, ok := a.Values[f.name]
		if !ok {
			continue
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return in, NewError(CodeValidationFailed, "--"+f.name+" は数で指定してください")
		}
		*f.dst = &n
	}
	if v, ok := a.Values["max-parallel-runs"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return in, NewError(CodeValidationFailed, "--max-parallel-runs は 1 以上の整数で指定してください")
		}
		in.MaxParallelRuns = &n
	}
	for _, v := range a.Multi["size-budget"] {
		e, err := parseSizeBudget(v)
		if err != nil {
			return in, err
		}
		in.SizeBudgets = append(in.SizeBudgets, e)
	}
	if v, ok := a.Values["autonomy"]; ok {
		if !core.ValidAutonomyMode(v) {
			return in, NewError(CodeValidationFailed, "--autonomy は cautious・standard・delegated のどれかで指定してください")
		}
		m := core.AutonomyMode(v)
		in.Autonomy = &m
	}
	if in.AutoCycle == nil && in.CycleBudgetUSD == nil && in.MaxRunBudgetUSD == nil && in.MaxParallelRuns == nil && in.Autonomy == nil && len(in.SizeBudgets) == 0 {
		return in, NewError(CodeUsageError, "--auto-cycle・--cycle-budget-usd・--max-run-budget-usd・--max-parallel-runs・--size-budget・--autonomy のどれかを指定してください")
	}
	return in, nil
}

// parseSizeBudget は --size-budget の値 `<大きさ>.<impl|review>=<USD>`（例: S.impl=20）を読む。
func parseSizeBudget(v string) (core.SizeBudgetEdit, error) {
	bad := NewError(CodeValidationFailed, "--size-budget は <大きさ>.<impl|review>=<USD>（例: S.impl=20）で指定してください")
	name, val, ok := strings.Cut(v, "=")
	if !ok {
		return core.SizeBudgetEdit{}, bad
	}
	size, kind, ok := strings.Cut(name, ".")
	if !ok {
		return core.SizeBudgetEdit{}, bad
	}
	if !slices.Contains(core.SettingsSizeKeys, size) {
		return core.SizeBudgetEdit{}, NewError(CodeValidationFailed, "--size-budget の大きさは S・M・L のどれかにしてください")
	}
	if !slices.Contains(core.SettingsSizeBudgetKinds, kind) {
		return core.SizeBudgetEdit{}, NewError(CodeValidationFailed, "--size-budget の種類は impl か review にしてください")
	}
	n, err := strconv.ParseFloat(val, 64)
	if err != nil {
		return core.SizeBudgetEdit{}, NewError(CodeValidationFailed, "--size-budget の値は数で指定してください")
	}
	return core.SizeBudgetEdit{Size: size, Kind: kind, USD: n}, nil
}

func sizeKindWord(kind string) string {
	if kind == "review" {
		return "レビュー"
	}
	return "実装"
}

func sizeBudgetCurrent(cur core.WorkspaceSettings, size, kind string) float64 {
	for _, sb := range cur.SizeBudgets {
		if sb.Size == size {
			if kind == "review" {
				return sb.ReviewUSD
			}
			return sb.ImplUSD
		}
	}
	return 0
}

func autonomyWord(m core.AutonomyMode) string {
	switch m {
	case core.AutonomyCautious:
		return "控えめ（cautious）"
	case core.AutonomyDelegated:
		return "任せる（delegated）"
	}
	return "標準（standard）"
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func settingsUpdateText(r core.SettingsUpdateResult) string {
	if len(r.Changed) == 0 {
		return "変更はありません。\n"
	}
	text := "書き換えました: " + strings.Join(r.Changed, " ") + "\n"
	return text + commitResultText(r.Commit)
}
