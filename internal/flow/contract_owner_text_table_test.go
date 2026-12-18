package flow

import (
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 仕様（docs/features/readable-waiting-question.md の要件 3・要件 9）の表。定義から読んだ値とは比べず、ここに文を持つ。
type wantOpt struct{ label, effect string }

type wantOwnerText struct {
	situation string
	options   map[string]wantOpt
}

const (
	abortLabel   = "やめる"
	abortEffect  = "この作業を中止し、失敗として終える"
	continueText = "続ける"
)

var specOwnerText = map[string]wantOwnerText{
	"promotion-failed": {"main に入れる前の検査が落ちたため、取り込みを止めています。", map[string]wantOpt{
		"fix": {"試験を直す", "直してから検査をやり直す"}, "rerun": {"もう一度検査する", "直さずに回し直す"}, "abort": {abortLabel, "main に入れるのを中止する"}}},
	"quality-failed": {"変更の品質検査が落ちたため、作業を止めています。", map[string]wantOpt{
		"fix": {"試験を直す", "落ちた原因を直してから検査をやり直す"}, "rerun": {"もう一度検査する", "直さずに回し直す"}, "abort": {abortLabel, abortEffect}}},
	"quality-stalled": {"変更の品質検査が、結果を出さずに止まりました。試験の不合格とは限りません。", map[string]wantOpt{
		"rerun": {"もう一度検査する", "検査だけを回し直す"}, "abort": {abortLabel, abortEffect}}},
	"implement-stalled": {"実装が時間の上限に達して止まりました。そこまでの作業は残っています。", map[string]wantOpt{
		"continue": {continueText, "止まった所から残りの実装を進める"}, "abort": {abortLabel, abortEffect}}},
	"self-review-fix-stalled": {"指摘の修正が時間の上限に達して止まりました。そこまでの作業は残っています。", map[string]wantOpt{
		"continue": {continueText, "止まった所から残りの修正を進める"}, "abort": {abortLabel, abortEffect}}},
	"respond-stalled": {"レビュー対応が時間の上限に達して止まりました。そこまでの作業は残っています。", map[string]wantOpt{
		"continue": {continueText, "止まった所から残りのレビュー対応を進める"}, "abort": {abortLabel, abortEffect}}},
	"ci-pending": {"検査の結果から、直すべき失敗を読み取れませんでした。", map[string]wantOpt{
		"recheck": {"もう一度確かめる", "検査の結果を読み直す"}, "abort": {abortLabel, abortEffect}}},
	"review-continue": {"レビュー対応が、変更を加えずに途中で止まりました。", map[string]wantOpt{
		"respond": {continueText, "レビュー対応の残りの作業を行う"}, "abort": {abortLabel, abortEffect}}},
}

var specInterrupted = wantOwnerText{"処理が途中で中断しました。", map[string]wantOpt{
	"rerun": {"もう一度実行する", "中断した処理を実行し直す"}, "abort": {abortLabel, abortEffect}}}

var builtinWorkflowIDs = []string{"impl", "impl-codex", "impl-heavy", "impl-heavy-codex", "impl-minimal", "merge-to-default", "merge-to-default-codex"}

func checkContractOwnerText(t *testing.T, name string, a *requestedAction, want wantOwnerText) {
	t.Helper()
	if a == nil || a.OwnerText == nil {
		t.Errorf("%s: no owner_text in the contract: %+v", name, a)
		return
	}
	if a.OwnerText.Situation != want.situation {
		t.Errorf("%s: situation = %q, want %q", name, a.OwnerText.Situation, want.situation)
	}
	got := map[string]wantOpt{}
	for k, o := range a.OwnerText.Options {
		got[k] = wantOpt{o.Label, o.Effect}
		if o.Exhausted != "" {
			t.Errorf("%s: option %s is marked exhausted before any use: %q", name, k, o.Exhausted)
		}
	}
	if !reflect.DeepEqual(got, want.options) {
		t.Errorf("%s: options = %+v, want %+v", name, got, want.options)
	}
}

// plentyOfLimits は、どの回数の上限も使い切っていない状態（表の文が出る）にする。
func plentyOfLimits() map[string]float64 {
	m := map[string]float64{}
	for _, n := range []string{"continue", "corrections", "open_pr", "promotion_fix", "promotion_rerun", "quality_rerun", "rework", "self_review", "step_continue", "sync_resolve"} {
		m[n] = 100
	}
	return m
}

// 組み込みの 7 定義を実際に読み、表の関門のそれぞれを、engine が作る開いた記録で待ちにして、契約の owner_text が表の文になる。
func TestBuiltinGatesReachTheContractWithTheSpecText(t *testing.T) {
	seen := map[string]int{}
	for _, id := range builtinWorkflowIDs {
		path, err := filepath.Abs(builtinYAMLPath(id))
		if err != nil {
			t.Fatal(err)
		}
		wf, err := workflow.Load(path)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for _, step := range wf.Steps {
			want, listed := specOwnerText[step.ID]
			if step.Kind != "gate" || !listed {
				continue
			}
			seen[step.ID]++
			l := newEvlogFor(t, id, step.ID, plentyOfLimits())
			l.add(engine.GateOpenedEvent(mainUnit, step))
			checkContractOwnerText(t, id+"/"+step.ID, l.doc().RequestedAction, want)
		}
	}
	var missing []string
	for g := range specOwnerText {
		if seen[g] == 0 {
			missing = append(missing, g)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("no built-in definition has the gates %v", missing)
	}
}

// 処理の中断の関門は、runtime が実際に作る記録から契約まで通して、表の文になる。
func TestInterruptedGateReachesTheContractWithTheSpecText(t *testing.T) {
	l := newEvlogFor(t, "impl", "quality-failed", plentyOfLimits())
	l.add(engine.InterruptedGateEvent(mainUnit, "x"))
	if g := l.ev[len(l.ev)-1].GateOpened; g.Gate != workflow.InterruptedGate {
		t.Fatalf("gate = %s", g.Gate)
	}
	checkContractOwnerText(t, "interrupted", l.doc().RequestedAction, specInterrupted)
}
