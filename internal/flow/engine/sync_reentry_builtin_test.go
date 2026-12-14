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

// 組み込みの定義すべてで、衝突を出した sync のステップ S の conflict の行き先（衝突を直すステップ）から resolved の先へ進む
// 確かめのステップ（land-sync-resolved・sync-resolved）は、S → 直す → 確かめ の道で S を衝突を出したステップとして読み、
// 直しのコミットを挟んで戻ったときは再入にしない。
func TestBuiltinResolvedSyncStepsReadTheConflictSourceStep(t *testing.T) {
	entries, err := fs.Glob(assets.FS, "workflows/*.yaml")
	if err != nil || len(entries) == 0 {
		t.Fatalf("no embedded workflows: %v", err)
	}
	checked := 0
	for _, path := range entries {
		data, err := fs.ReadFile(assets.FS, path)
		if err != nil {
			t.Fatal(err)
		}
		wf, err := workflow.Parse(path, data)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]*workflow.Step{}
		for _, s := range wf.Steps {
			byID[s.ID] = s
		}
		for _, s := range wf.Steps {
			if s.Kind != "pull-request" || s.Action != workflow.PRActionSync || !strings.HasSuffix(s.ID, "-resolved") {
				continue
			}
			checked++
			resolver := s.OnFor("conflict").Target
			// 衝突を直すステップの resolved の先がこのステップで、その resolver へ conflict で goto する別の sync のステップがある。
			var sources []string
			for _, o := range wf.Steps {
				if o.Kind == "pull-request" && o.Action == workflow.PRActionSync && o.ID != s.ID {
					if c := o.OnFor("conflict"); c != nil && c.Target == resolver {
						sources = append(sources, o.ID)
					}
				}
			}
			if len(sources) != 1 {
				t.Errorf("%s: %s: conflict sources = %v, want exactly one other sync step", path, s.ID, sources)
				continue
			}
			src := sources[0]
			u := &runstate.Unit{Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{
				{Step: src, Outcome: "conflict"}, {Step: resolver}, {Step: s.ID, Status: "running"},
			}}}}
			if got := (&prCtx{e: &Engine{WF: wf}, u: u, step: s}).conflictSourceStep(); got != src {
				t.Errorf("%s: %s: conflict source = %q, want %q", path, s.ID, got, src)
			}
			// 確かめの後に別のステップ（直しのコミット等）を挟んで戻ったときは、再入ではない。
			u = &runstate.Unit{Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{
				{Step: src, Outcome: "conflict"}, {Step: resolver}, {Step: s.ID, Outcome: "synced"}, {Step: "fixup"}, {Step: s.ID, Status: "running"},
			}}}}
			if got := (&prCtx{e: &Engine{WF: wf}, u: u, step: s}).conflictSourceStep(); got != "" {
				t.Errorf("%s: %s: conflict source after an unrelated step = %q, want none", path, s.ID, got)
			}
		}
	}
	// 確かめを別ステップに分けているのは impl・impl-codex（それぞれ sync-resolved と land-sync-resolved）。ほかの定義は、衝突を直した後に
	// 同じ sync のステップへ戻るので、上の再入の試験が見る。
	if checked < 4 {
		t.Errorf("resolved sync steps checked = %d, want at least 4", checked)
	}
}

// 取り込み以外のステップ（command 等）が返した conflict は、衝突を直すステップを経ても、取り込みの衝突の出どころにしない。
func TestConflictSourceStepIgnoresANonSyncStepThatReturnedConflict(t *testing.T) {
	data, err := fs.ReadFile(assets.FS, "workflows/impl.yaml")
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.Parse("workflows/impl.yaml", data)
	if err != nil {
		t.Fatal(err)
	}
	s := wf.Step("land-sync-resolved")
	resolver := s.OnFor("conflict").Target
	u := &runstate.Unit{Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{
		{Step: "quality", Outcome: "conflict"}, {Step: resolver}, {Step: s.ID, Status: "running"},
	}}}}
	if got := (&prCtx{e: &Engine{WF: wf}, u: u, step: s}).conflictSourceStep(); got != "" {
		t.Errorf("conflict source = %q, want none", got)
	}
}
