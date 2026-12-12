package assets_test

import (
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 取り込みの後の品質ゲート: 6 本の ticket 系のフローは、レビュー待ちの後に宛先（統合ブランチ）の先頭を取り込んで中身が変わった
// （land-sync・merge-sync の synced。衝突を直した後の再入も synced で返る。engine の TestSyncChecksTheShapeOfTheResolvedMerge）
// とき、push の前に、品質ゲートのコマンドのステップ（quality）を必ず通る。何も変わらなかった（current）ときは通らない。

// isQualityGate は品質ゲートを機械で回すコマンドのステップか。
func isQualityGate(s *workflow.Step) bool {
	return s.Kind == "command" && s.Run == "quality-gate"
}

// reviewReachableWithoutQualityGate は、start のステップから遷移（goto・gate を含む）をたどって、品質ゲートのコマンドのステップを
// 通らずにレビュー待ち（gate: review）へ着ける道があるかを返す。品質ゲートのステップに入った道は、そこで安全とみなして打ち切る。
func reviewReachableWithoutQualityGate(wf *workflow.Workflow, start string) bool {
	seen := map[string]bool{}
	var walk func(id string) bool
	walk = func(id string) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		s := wf.Step(id)
		if s == nil || isQualityGate(s) {
			return false
		}
		for _, e := range s.On {
			t := e.T
			switch t.Kind {
			case workflow.TStep, workflow.TGoto:
				if walk(t.Target) {
					return true
				}
			case workflow.TGate:
				if t.Target == "review" {
					return true
				}
				if walk(t.Target) { // review 以外のゲート（design-deviation など）は、解決された先も同じ規則でたどる
					return true
				}
			}
		}
		return false
	}
	return walk(start)
}

func TestSyncedPathsToReviewPassTheQualityGate(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		for _, step := range []string{"land-sync", "merge-sync"} {
			s := wf.Step(step)
			if s == nil {
				t.Errorf("%s has no step %s", id, step)
				continue
			}
			synced, current := s.OnFor("synced"), s.OnFor("current")
			if synced == nil || current == nil {
				t.Errorf("%s: %s lacks synced or current", id, step)
				continue
			}
			// synced: 品質ゲートのステップ（契約が記録を読むステップの名前 quality）へ入る。通らずにレビュー待ちへ着く道は無い。
			if synced.Kind != workflow.TStep || synced.Target != "quality" {
				t.Errorf("%s: %s.synced = %+v, want the quality step", id, step, synced)
			}
			if reviewReachableWithoutQualityGate(wf, synced.Target) {
				t.Errorf("%s: a path from %s.synced reaches the review wait without the quality-gate step", id, step)
			}
			// current: 何も変わっていないので、品質ゲートを通さずに（いまと同じ push の段を経て）レビュー待ちへ戻る。
			if current.Kind != workflow.TStep || (current.Target != "land-push" && current.Target != "merge-push") {
				t.Errorf("%s: %s.current = %+v, want the push step", id, step, current)
			}
			if !reviewReachableWithoutQualityGate(wf, current.Target) {
				t.Errorf("%s: %s.current no longer returns to the review wait without the quality gate", id, step)
			}
			// 衝突は、直す段を経て同じ取り込みの段へ戻る（上限は sync_resolve のまま）。
			if c := s.OnFor("conflict"); c == nil || c.Kind != workflow.TGoto || c.Limit != "sync_resolve" || c.Exhausted == nil || c.Exhausted.Reason != "sync_conflict" {
				t.Errorf("%s: %s.conflict = %+v, want a goto limited by sync_resolve", id, step, c)
			}
		}
	}
}

// 品質ゲートの結果の行き先は、取り込みの後も同じ。落ちたら待ち（quality-failed）で止まり、直しを選ぶと fix（上限は既存の rework）、
// 宣言が無ければ quality_gate_undeclared、通ったら publish（既存の PR なので、取り込みのコミットを push して ci・linux-ci を経てレビュー待ちへ戻る）。
func TestQualityGateOutcomesAreSharedWithTheSyncPath(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		q := wf.Step("quality")
		if q == nil || !isQualityGate(q) {
			t.Fatalf("%s: quality is not the quality-gate command step: %+v", id, q)
		}
		if got := bindingText(q.With); got != "base=$steps.resolve.base" {
			t.Errorf("%s: quality with = %s", id, got)
		}
		if got := target(t, wf, "quality", "pass"); got != "publish" {
			t.Errorf("%s: quality.pass goes to %s, want publish", id, got)
		}
		if f := q.OnFor("fail"); f == nil || f.Kind != workflow.TGate || f.Target != "quality-failed" {
			t.Errorf("%s: quality.fail = %+v, want the quality-failed wait", id, f)
		}
		// 待ちから直しを選ぶと fix へ進み、上限は既存の rework を共有する。超えたら quality_gate_red で失敗する。
		var fix *workflow.Transition
		if w := wf.Step("quality-failed"); w != nil {
			fix = w.OnFor("fix")
		}
		if fix == nil || fix.Kind != workflow.TGoto || fix.Target != "fix" || fix.Limit != "rework" || fix.Exhausted == nil || fix.Exhausted.Reason != "quality_gate_red" {
			t.Errorf("%s: quality-failed.fix = %+v, want fix limited by rework, then quality_gate_red", id, fix)
		}
		if u := q.OnFor("undeclared"); u == nil || u.Kind != workflow.TFail || u.Reason != "quality_gate_undeclared" {
			t.Errorf("%s: quality.undeclared = %+v, want fail quality_gate_undeclared", id, u)
		}
		// この変更で新しい上限・数えは足さない（待ちからの回し直し・続ける回数の quality_rerun・step_continue・continue は、別の変更が足したもの）。
		for _, l := range wf.Limits {
			switch l.Name {
			case "budget_usd", "rework", "self_review", "sync_resolve", "quality_rerun", "step_continue", "continue":
			default:
				t.Errorf("%s: unexpected limit %s", id, l.Name)
			}
		}
		// 取り込みのコミットを push する publish の先頭の記録は、head-check が比べる値（head_sha）として使い続けられる。
		if got := bindingText(wf.Step("head-check").With); got != "pr=$steps.publish.pr_number,recorded=$steps.publish.head_sha" {
			t.Errorf("%s: head-check with = %s", id, got)
		}
		if tr := wf.Step("publish").OnFor("updated"); tr == nil || tr.Kind != workflow.TStep || tr.Target != "ci" {
			t.Errorf("%s: publish.updated = %+v, want ci", id, tr)
		}
	}
}
