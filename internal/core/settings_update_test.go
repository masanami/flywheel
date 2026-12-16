package core

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"
)

// 設定の 3 欄の書き換え（実ストア・実ファイル）。Git のコミットは実物の git を使う internal/cli の試験で確かめる。

const settingsAgentSrc = `{
  "version": 1,
  "position_file": "positions/p.md",
  "cycle_budget_usd": 100,
    "size_budgets_usd": {"S": {"impl": 11}},
  "auto_cycle": true
}
`

func settingsStore(t *testing.T, agent string) *Store {
	t.Helper()
	s := newFollowupStore(t)
	if agent != "" {
		if err := os.WriteFile(agentFilePath(s.Workspace()), []byte(agent), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func agentFileText(t *testing.T, s *Store) string {
	t.Helper()
	b, err := os.ReadFile(agentFilePath(s.Workspace()))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func settingsAtt(t *testing.T) Attestation {
	t.Helper()
	return relayedAttestation(t, SettingsAttestationTarget, "sess", "quote")
}

func TestUpdateSettings_ReplacesOnlyTheGivenValuesAndRecordsThem(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{
		AutoCycle: ptr(false), CycleBudgetUSD: ptr(150.5), MaxRunBudgetUSD: ptr(40.0),
	}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(settingsAgentSrc, `"cycle_budget_usd": 100`, `"cycle_budget_usd": 150.5`, 1)
	want = strings.Replace(want, "\"auto_cycle\": true\n", "\"auto_cycle\": false,\n  \"max_run_budget_usd\": 40\n", 1)
	if got := agentFileText(t, s); got != want {
		t.Errorf("agent.json =\n%s\nwant\n%s", got, want)
	}
	read, err := s.ReadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != read.Version || res.Version == "" {
		t.Errorf("version = %q, read %q", res.Version, read.Version)
	}
	if len(res.Changed) != 3 {
		t.Errorf("changed = %v", res.Changed)
	}
	acts := fuActs(t, s, "settings", ActivityActionSettingsEdit)
	if len(acts) != 1 || acts[0].EntityID != "agent.json" || acts[0].Channel != string(ChannelCLI) {
		t.Fatalf("activities = %+v", acts)
	}
	var before, after map[string]any
	if err := json.Unmarshal(acts[0].Before, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(acts[0].After, &after); err != nil {
		t.Fatal(err)
	}
	if before["cycle_budget_usd"] != 100.0 || before["auto_cycle"] != true || before["max_run_budget_usd"] != 200.0 {
		t.Errorf("before = %v", before)
	}
	if after["cycle_budget_usd"] != 150.5 || after["auto_cycle"] != false || after["max_run_budget_usd"] != 40.0 || after["relay_quote"] != "quote" {
		t.Errorf("after = %v", after)
	}
}

func TestUpdateSettings_CreatesAnAbsentFileAndHandlesEmptyAndOneLineObjects(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		"":                                "{\n  \"auto_cycle\": false\n}\n",
		"{}\n":                            "{\n  \"auto_cycle\": false\n}\n",
		`{"cycle_budget_usd": 5}`:         `{"cycle_budget_usd": 5, "auto_cycle": false}`,
		`{"auto_cycle":true,"version":1}`: `{"auto_cycle":false,"version":1}`,
	} {
		s := settingsStore(t, src)
		if src == "" {
			_ = os.Remove(agentFilePath(s.Workspace()))
		}
		before, err := s.ReadSettings()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{AutoCycle: ptr(false), ExpectedVersion: before.Version}, settingsAtt(t)); err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		if got := agentFileText(t, s); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
}

func TestUpdateSettings_RejectsWithoutWriting(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	current, err := s.ReadSettings()
	if err != nil {
		t.Fatal(err)
	}
	ui, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "a"}, "", SettingsAttestationTarget)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		in   SettingsUpdate
		att  Attestation
		want error
	}{
		"zero":          {SettingsUpdate{CycleBudgetUSD: ptr(0.0)}, settingsAtt(t), ErrValidation},
		"negative":      {SettingsUpdate{AutoCycle: ptr(false), MaxRunBudgetUSD: ptr(-1.0)}, settingsAtt(t), ErrValidation},
		"nan":           {SettingsUpdate{CycleBudgetUSD: ptr(math.NaN())}, settingsAtt(t), ErrValidation},
		"inf":           {SettingsUpdate{CycleBudgetUSD: ptr(math.Inf(1))}, settingsAtt(t), ErrValidation},
		"nothing":       {SettingsUpdate{}, settingsAtt(t), ErrValidation},
		"stale version": {SettingsUpdate{AutoCycle: ptr(false), ExpectedVersion: "old"}, settingsAtt(t), ErrConflict},
		"ui no version": {SettingsUpdate{AutoCycle: ptr(false)}, ui, ErrValidation},
		"wrong target":  {SettingsUpdate{AutoCycle: ptr(false), ExpectedVersion: current.Version}, relayedAttestation(t, "goal", "s", "q"), ErrVerificationRejected},
		"unverified":    {SettingsUpdate{AutoCycle: ptr(false)}, Attestation{}, ErrVerificationRejected},
	}
	for name, c := range cases {
		if _, err := s.UpdateSettings(context.Background(), nil, c.in, c.att); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
	if got := agentFileText(t, s); got != settingsAgentSrc {
		t.Errorf("agent.json changed:\n%s", got)
	}
	if n := len(fuActs(t, s, "settings", ActivityActionSettingsEdit)); n != 0 {
		t.Errorf("activities = %d", n)
	}
	// 画面の経路は版が合えば受ける。
	if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{CycleBudgetUSD: ptr(999.0), ExpectedVersion: current.Version}, ui); err != nil {
		t.Fatal(err)
	}
	if acts := fuActs(t, s, "settings", ActivityActionSettingsEdit); len(acts) != 1 || acts[0].Channel != string(ChannelUI) {
		t.Errorf("activities = %+v", acts)
	}
}

func TestUpdateSettings_BrokenDeclarationIsNotRewritten(t *testing.T) {
	t.Parallel()
	const broken = `{"unknown_key": 1}`
	s := settingsStore(t, broken)
	_, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{AutoCycle: ptr(false)}, settingsAtt(t))
	if !errors.Is(err, ErrConfigInvalid) {
		t.Errorf("err = %v", err)
	}
	if got := agentFileText(t, s); got != broken {
		t.Errorf("agent.json changed: %s", got)
	}
}

// 値が同じ（宣言に書いてある値のまま）なら、書かず、作業ログも残さない。
func TestUpdateSettings_SameValueIsNoOp(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{AutoCycle: ptr(true), CycleBudgetUSD: ptr(100.0)}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 0 || res.Commit.Outcome != BackupUnchanged || agentFileText(t, s) != settingsAgentSrc {
		t.Errorf("res = %+v", res)
	}
	if n := len(fuActs(t, s, "settings", ActivityActionSettingsEdit)); n != 0 {
		t.Errorf("activities = %d", n)
	}
}

// 大きさごとの枠（size_budgets_usd の S・M・L の impl・review）の書き換え。
func TestUpdateSettings_SizeBudgetsEditNestedValuesAndRecordThem(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{SizeBudgets: []SizeBudgetEdit{
		{Size: "S", Kind: "impl", USD: 20},
		{Size: "S", Kind: "review", USD: 9.5},
		{Size: "L", Kind: "impl", USD: 120},
	}}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(settingsAgentSrc, `{"S": {"impl": 11}}`, `{"S": {"impl": 20, "review": 9.5}, "L": {"impl": 120}}`, 1)
	if got := agentFileText(t, s); got != want {
		t.Errorf("agent.json =\n%s\nwant\n%s", got, want)
	}
	if strings.Join(res.Changed, " ") != "size_budgets_usd.S.impl size_budgets_usd.S.review size_budgets_usd.L.impl" {
		t.Errorf("changed = %v", res.Changed)
	}
	read, err := s.ReadSettings()
	if err != nil {
		t.Fatal(err)
	}
	for _, sb := range read.SizeBudgets {
		switch sb.Size {
		case "S":
			if sb.ImplUSD != 20 || sb.ReviewUSD != 9.5 || sb.ImplDefault || sb.ReviewDefault {
				t.Errorf("S = %+v", sb)
			}
		case "M":
			if sb.ImplUSD != 50 || !sb.ImplDefault {
				t.Errorf("M = %+v", sb)
			}
		case "L":
			if sb.ImplUSD != 120 || sb.ImplDefault || !sb.ReviewDefault {
				t.Errorf("L = %+v", sb)
			}
		}
	}
	acts := fuActs(t, s, "settings", ActivityActionSettingsEdit)
	if len(acts) != 1 {
		t.Fatalf("activities = %+v", acts)
	}
	var before, after map[string]any
	if err := json.Unmarshal(acts[0].Before, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(acts[0].After, &after); err != nil {
		t.Fatal(err)
	}
	if before["size_budgets_usd.S.impl"] != 11.0 || before["size_budgets_usd.S.review"] != 25.0 || before["size_budgets_usd.L.impl"] != 100.0 {
		t.Errorf("before = %v", before)
	}
	if after["size_budgets_usd.S.impl"] != 20.0 || after["size_budgets_usd.L.impl"] != 120.0 {
		t.Errorf("after = %v", after)
	}
}

func TestUpdateSettings_SizeBudgetsCreateTheObjectWhenAbsent(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"", `{"auto_cycle": true}` + "\n", `{"size_budgets_usd": {}}` + "\n", `{"size_budgets_usd": {"M": {}}}` + "\n"} {
		s := settingsStore(t, src)
		if src == "" {
			_ = os.Remove(agentFilePath(s.Workspace()))
		}
		if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{SizeBudgets: []SizeBudgetEdit{{Size: "M", Kind: "review", USD: 7}}}, settingsAtt(t)); err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		read, err := s.ReadSettings()
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		if m := read.SizeBudgets[1]; m.ReviewUSD != 7 || m.ReviewDefault || !m.ImplDefault || m.ImplUSD != 50 {
			t.Errorf("%q: M = %+v\n%s", src, m, agentFileText(t, s))
		}
	}
}

func TestUpdateSettings_SizeBudgetsSameValueIsNoOpAndRejectsInvalid(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{SizeBudgets: []SizeBudgetEdit{{Size: "S", Kind: "impl", USD: 11}}}, settingsAtt(t))
	if err != nil || len(res.Changed) != 0 || agentFileText(t, s) != settingsAgentSrc {
		t.Errorf("same value: res=%+v err=%v", res, err)
	}
	for name, e := range map[string]SizeBudgetEdit{
		"unknown size": {Size: "XL", Kind: "impl", USD: 5},
		"lower size":   {Size: "s", Kind: "impl", USD: 5},
		"unknown kind": {Size: "S", Kind: "plan", USD: 5},
		"negative":     {Size: "S", Kind: "impl", USD: -1},
		"zero":         {Size: "S", Kind: "impl", USD: 0},
		"nan":          {Size: "S", Kind: "impl", USD: math.NaN()},
		"inf":          {Size: "S", Kind: "impl", USD: math.Inf(1)},
	} {
		if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{SizeBudgets: []SizeBudgetEdit{e}}, settingsAtt(t)); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	dup := []SizeBudgetEdit{{Size: "S", Kind: "impl", USD: 5}, {Size: "S", Kind: "impl", USD: 6}}
	if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{SizeBudgets: dup}, settingsAtt(t)); !errors.Is(err, ErrValidation) {
		t.Errorf("duplicate: err = %v", err)
	}
	if got := agentFileText(t, s); got != settingsAgentSrc {
		t.Errorf("agent.json changed: %q", got)
	}
}

// 同時に動かす数（max_parallel_runs）の書き換え。
// AC-9d830996（4 にする）・AC-899d8021（ほかのキーの値・順・書式は不変）・AC-a3d5e145（作業ログの前後の値）・
// AC-c09f3503（会話の識別と発言の要旨）を 1 つの操作で確かめる。
func TestUpdateSettings_MaxParallelRunsReplacesOnlyThatValueAndRecordsIt(t *testing.T) {
	t.Parallel()
	src := strings.Replace(settingsAgentSrc, "  \"auto_cycle\": true\n", "  \"max_parallel_runs\":   8,\n  \"auto_cycle\": true\n", 1)
	s := settingsStore(t, src)
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{MaxParallelRuns: ptr(4)}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(src, "8,", "4,", 1); agentFileText(t, s) != want {
		t.Errorf("agent.json =\n%s\nwant\n%s", agentFileText(t, s), want)
	}
	if len(res.Changed) != 1 || res.Changed[0] != "max_parallel_runs" {
		t.Errorf("changed = %v", res.Changed)
	}
	acts := fuActs(t, s, "settings", ActivityActionSettingsEdit)
	if len(acts) != 1 {
		t.Fatalf("activities = %+v", acts)
	}
	var before, after map[string]any
	if err := json.Unmarshal(acts[0].Before, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(acts[0].After, &after); err != nil {
		t.Fatal(err)
	}
	if before["max_parallel_runs"] != 8.0 || after["max_parallel_runs"] != 4.0 || after["relay_session"] != "sess" || after["relay_quote"] != "quote" {
		t.Errorf("before = %v, after = %v", before, after)
	}
	cur, err := s.ReadSettings()
	if err != nil || cur.MaxParallelRuns != 4 {
		t.Errorf("ReadSettings = %+v, %v", cur, err)
	}
}

// AC-d249018a（欄が無いときは既定値と同じ 2 でも足し、前後とも 2 を残す）と AC-8f46d3fc（同じ値が書いてあれば何も変えない）。
func TestUpdateSettings_MaxParallelRunsAbsentFieldIsWrittenEvenWithTheDefaultThenSameValueIsNoOp(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{MaxParallelRuns: ptr(2)}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(settingsAgentSrc, "\"auto_cycle\": true\n", "\"auto_cycle\": true,\n  \"max_parallel_runs\": 2\n", 1)
	if got := agentFileText(t, s); got != want || len(res.Changed) != 1 || res.Changed[0] != "max_parallel_runs" {
		t.Errorf("agent.json = %q, changed = %v", got, res.Changed)
	}
	acts := fuActs(t, s, "settings", ActivityActionSettingsEdit)
	if len(acts) != 1 {
		t.Fatalf("activities = %+v", acts)
	}
	var before, after map[string]any
	_ = json.Unmarshal(acts[0].Before, &before)
	_ = json.Unmarshal(acts[0].After, &after)
	if before["max_parallel_runs"] != 2.0 || after["max_parallel_runs"] != 2.0 {
		t.Errorf("before = %v, after = %v", before, after)
	}
	res, err = s.UpdateSettings(context.Background(), nil, SettingsUpdate{MaxParallelRuns: ptr(2)}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 0 || agentFileText(t, s) != want || len(fuActs(t, s, "settings", ActivityActionSettingsEdit)) != 1 {
		t.Errorf("second run changed something: %+v", res)
	}
}

// AC-9784e8ad: 1 未満は validation で、一緒に指定した欄も含めて何も書かない。壊れた宣言は config_invalid で何も書かない。
func TestUpdateSettings_MaxParallelRunsRejectsWithoutWriting(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	for _, n := range []int{0, -1} {
		_, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{CycleBudgetUSD: ptr(150.0), MaxParallelRuns: ptr(n)}, settingsAtt(t))
		if !errors.Is(err, ErrValidation) {
			t.Errorf("n=%d: err = %v", n, err)
		}
	}
	if agentFileText(t, s) != settingsAgentSrc || len(fuActs(t, s, "settings", ActivityActionSettingsEdit)) != 0 {
		t.Error("something was written")
	}
	const broken = `{"unknown_key": 1}`
	b := settingsStore(t, broken)
	if _, err := b.UpdateSettings(context.Background(), nil, SettingsUpdate{MaxParallelRuns: ptr(3)}, settingsAtt(t)); !errors.Is(err, ErrConfigInvalid) || agentFileText(t, b) != broken {
		t.Errorf("err = %v", err)
	}
}
