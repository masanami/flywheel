package engine

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 組み込みの定義の owner_text。同じ名前の関門は、それを持つどの定義でも同じ文になる。
func ownerOpts(pairs ...string) map[string]runstate.OwnerTextOption {
	m := map[string]runstate.OwnerTextOption{}
	for i := 0; i+2 < len(pairs)+1; i += 3 {
		m[pairs[i]] = runstate.OwnerTextOption{Label: pairs[i+1], Effect: pairs[i+2]}
	}
	return m
}

var builtinOwnerText = map[string]runstate.OwnerText{
	"promotion-failed": {Situation: "main に入れる前の検査が落ちたため、取り込みを止めています。", Options: ownerOpts(
		"fix", "試験を直す", "直してから検査をやり直す", "rerun", "もう一度検査する", "直さずに回し直す", "abort", "やめる", "main に入れるのを中止する")},
	"linux-ci-failed": {Situation: "main に入れる前の Linux の CI が落ちたため、取り込みを止めています。", Options: ownerOpts(
		"fix", "試験を直す", "直してから検査と Linux の CI をやり直す", "rerun", "もう一度 CI を回す", "直さずに Linux の CI を新しく回し直す", "abort", "やめる", "main に入れるのを中止する")},
	"quality-failed": {Situation: "変更の品質検査が落ちたため、作業を止めています。", Options: ownerOpts(
		"fix", "試験を直す", "落ちた原因を直してから検査をやり直す", "rerun", "もう一度検査する", "直さずに回し直す", "abort", "やめる", "この作業を中止し、失敗として終える")},
	"quality-stalled": {Situation: "変更の品質検査が、結果を出さずに止まりました。試験の不合格とは限りません。", Options: ownerOpts(
		"rerun", "もう一度検査する", "検査だけを回し直す", "abort", "やめる", "この作業を中止し、失敗として終える")},
	"implement-stalled": {Situation: "実装が時間の上限に達して止まりました。そこまでの作業は残っています。", Options: ownerOpts(
		"continue", "続ける", "止まった所から残りの実装を進める", "abort", "やめる", "この作業を中止し、失敗として終える")},
	"self-review-fix-stalled": {Situation: "指摘の修正が時間の上限に達して止まりました。そこまでの作業は残っています。", Options: ownerOpts(
		"continue", "続ける", "止まった所から残りの修正を進める", "abort", "やめる", "この作業を中止し、失敗として終える")},
	"respond-stalled": {Situation: "レビュー対応が時間の上限に達して止まりました。そこまでの作業は残っています。", Options: ownerOpts(
		"continue", "続ける", "止まった所から残りのレビュー対応を進める", "abort", "やめる", "この作業を中止し、失敗として終える")},
	"ci-pending": {Situation: "検査の結果から、直すべき失敗を読み取れませんでした。", Options: ownerOpts(
		"recheck", "もう一度確かめる", "検査の結果を読み直す", "abort", "やめる", "この作業を中止し、失敗として終える")},
	"review-continue": {Situation: "レビュー対応が、変更を加えずに途中で止まりました。", Options: ownerOpts(
		"respond", "続ける", "レビュー対応の残りの作業を行う", "abort", "やめる", "この作業を中止し、失敗として終える")},
}

func TestBuiltinGatesCarryTheSameOwnerText(t *testing.T) {
	workflows := []string{"impl", "impl-codex", "impl-heavy", "impl-heavy-codex", "impl-minimal", "merge-to-default", "merge-to-default-codex"}
	seen := map[string]int{}
	for _, id := range workflows {
		wf, err := workflow.Load(filepath.Join("..", "assets", "files", "workflows", id+".yaml"))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for _, step := range wf.Steps {
			if step.Kind != "gate" {
				continue
			}
			rec := gateOpenedEvent(MainUnit, step, "").GateOpened.OwnerText
			want, listed := builtinOwnerText[step.ID]
			if !listed {
				if rec != nil {
					t.Errorf("%s: gate %s is not in the table but has owner_text", id, step.ID)
				}
				continue
			}
			seen[step.ID]++
			if rec == nil || !reflect.DeepEqual(*rec, want) {
				t.Errorf("%s: gate %s owner_text = %+v, want %+v", id, step.ID, rec, want)
			}
		}
	}
	for g := range builtinOwnerText {
		if seen[g] == 0 {
			t.Errorf("no built-in definition has gate %s", g)
		}
	}
	if seen["quality-failed"] != 4 || seen["promotion-failed"] != 2 || seen["review-continue"] != 5 || seen["respond-stalled"] != 5 {
		t.Errorf("gate counts = %v", seen)
	}
}

func TestInterruptedGateCarriesOwnerText(t *testing.T) {
	g := interruptedGate(MainUnit, "x").GateOpened
	want := runstate.OwnerText{Situation: "処理が途中で中断しました。", Options: ownerOpts(
		"rerun", "もう一度実行する", "中断した処理を実行し直す", "abort", "やめる", "この作業を中止し、失敗として終える")}
	if g.OwnerText == nil || !reflect.DeepEqual(*g.OwnerText, want) {
		t.Fatalf("owner_text = %+v", g.OwnerText)
	}
	for _, v := range g.Inputs {
		if _, ok := g.OwnerText.Options[v]; !ok {
			t.Errorf("input %s has no option", v)
		}
	}
}
