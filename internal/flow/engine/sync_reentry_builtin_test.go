package engine

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// stepTargets は、ステップの遷移（入れ子の exhausted を含む）が指すステップの ID。
func stepTargets(s *workflow.Step) []string {
	var ids []string
	for _, e := range s.On {
		for tr := e.T; tr != nil; tr = tr.Exhausted {
			if tr.Target != "" && (tr.Kind == workflow.TStep || tr.Kind == workflow.TGoto) {
				ids = append(ids, tr.Target)
			}
		}
	}
	return ids
}

// 組み込みの定義すべてで、sync の action のステップへ入る直前のステップごとに、衝突を直すステップから直に戻ったときだけ
// 再入として扱う（それ以外は、前回の結果が conflict のままでも通常の取り込み）。衝突を解いた後の確かめを別ステップに分けた定義
// （衝突 → 解く → 確かめ → 品質ゲート落ち → 直す → コミット → 再び sync の道がある定義）は、その道の最後のステップから戻っても再入にならない。
func TestBuiltinSyncStepsTreatOnlyAReturnFromTheConflictResolverAsAReentry(t *testing.T) {
	entries, err := fs.Glob(assets.FS, "workflows/*.yaml")
	if err != nil || len(entries) == 0 {
		t.Fatalf("no embedded workflows: %v", err)
	}
	split := map[string]bool{}
	for _, path := range entries {
		data, err := fs.ReadFile(assets.FS, path)
		if err != nil {
			t.Fatal(err)
		}
		wf, err := workflow.Parse(path, data)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range wf.Steps {
			if s.Kind != "pull-request" || s.Action != workflow.PRActionSync {
				continue
			}
			c := s.OnFor("conflict")
			if c == nil || (c.Kind != workflow.TGoto && c.Kind != workflow.TStep) {
				continue
			}
			resolver := c.Target
			for _, p := range wf.Steps {
				if !slices.Contains(stepTargets(p), s.ID) || p.ID == s.ID {
					continue
				}
				u := &runstate.Unit{
					Outcomes: map[string]string{s.ID: "conflict"},
					Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{
						{Step: s.ID, Outcome: "conflict"}, {Step: resolver}, {Step: p.ID}, {Step: s.ID, Status: "running"},
					}}},
				}
				got := (&prCtx{u: u, step: s}).enteredFromConflictResolver()
				if want := p.ID == resolver; got != want {
					t.Errorf("%s: %s entered from %s: reentry = %v, want %v", path, s.ID, p.ID, got, want)
				}
				if p.ID != resolver && strings.Contains(s.ID, "sync") {
					split[path] = true
				}
			}
		}
	}
	// 分けた定義（sync-resolved を持つもの）は、衝突を解いたステップ以外から sync へ戻る道を持つ。
	for _, path := range entries {
		data, _ := fs.ReadFile(assets.FS, path)
		if strings.Contains(string(data), "sync-resolved:") && !split[path] {
			t.Errorf("%s has sync-resolved but no sync step entered from a step other than its conflict resolver", path)
		}
	}
	t.Logf("definitions checked with a split resolved-check: %d", len(split))
}
