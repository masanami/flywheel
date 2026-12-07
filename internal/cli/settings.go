package cli

import (
	"context"
	"fmt"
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
	if in.AutoCycle == nil && in.CycleBudgetUSD == nil && in.MaxRunBudgetUSD == nil {
		return in, NewError(CodeUsageError, "--auto-cycle・--cycle-budget-usd・--max-run-budget-usd のどれかを指定してください")
	}
	return in, nil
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
	switch r.Commit.Outcome {
	case core.BackupCommitted:
		return text + "コミットしました: " + r.Commit.Commit + "\n"
	case core.BackupFailed:
		return text + "コミットできなかった: " + escapeControl(r.Commit.Detail) + "\n"
	default:
		return text + "コミットしていません（" + string(r.Commit.Outcome) + "）。\n"
	}
}
