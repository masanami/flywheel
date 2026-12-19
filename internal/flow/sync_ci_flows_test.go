package flow

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// flywheel#1995: land-sync と land-ci を持つ ticket 系のフローは、すべて同じ形の sync-ci（取り込みで中身が変わった道の最後で、新しい先頭の CI を
// land-ci と同じ規則で起動する）を持ち、linux-ci（impl-minimal は ci）の結果がレビュー待ちへ直接戻らず sync-ci を通る。

func ticketFlowsWithLandCI(t *testing.T) []string {
	t.Helper()
	// flywheel#1867 で ticket・ticket-light を引退させ、ticket-light-v2・ticket-v2・ticket-minimal を impl・impl-heavy・impl-minimal へ名前を変えた。
	var paths []string
	for _, pat := range []string{"ticket*.yaml", "impl*.yaml"} {
		ps, err := filepath.Glob(abs(t, "assets/files/workflows/"+pat))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, ps...)
	}
	var ids []string
	for _, p := range paths {
		id := strings.TrimSuffix(filepath.Base(p), ".yaml")
		if stepByID(loadSystemFlow(t, id), "land-ci") != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	// ci-wait-once-before-main S1: 実装のフロー 4 つは land-ci・sync-ci を外した（スクリプト land-ci.sh は複製したフローのために残る）。残るのは impl-minimal だけ。
	if len(ids) != 1 || ids[0] != "impl-minimal" {
		t.Fatalf("flows with land-ci = %v, want only impl-minimal", ids)
	}
	for _, id := range []string{"impl", "impl-codex", "impl-heavy", "impl-heavy-codex"} {
		wf := loadSystemFlow(t, id)
		if stepByID(wf, "land-ci") != nil || stepByID(wf, "sync-ci") != nil {
			t.Errorf("%s still has land-ci or sync-ci", id)
		}
	}
	return ids
}

func TestEveryTicketFlowRunsSyncCIBeforeReview(t *testing.T) {
	t.Parallel()
	for _, id := range ticketFlowsWithLandCI(t) {
		t.Run(id, func(t *testing.T) {
			wf := loadSystemFlow(t, id)
			sc := stepByID(wf, "sync-ci")
			if sc == nil || sc.Kind != "command" || sc.Run != "land-ci" {
				t.Fatalf("sync-ci = %+v, want a command step running land-ci", sc)
			}
			withs := map[string]string{}
			for _, b := range sc.With {
				if b.Value.Ref != nil {
					withs[b.Name] = b.Value.Ref.Raw
				} else {
					withs[b.Name] = "literal"
				}
			}
			if withs["from_merge"] != "literal" || withs["head"] != "$steps.publish.head_sha" || withs["base"] != "$steps.resolve.base" || withs["prev"] != "" || withs["published"] != "$steps.publish.outcome" {
				t.Errorf("sync-ci with = %v", withs)
			}
			if len(sc.On) == 0 {
				t.Fatal("sync-ci has no transitions")
			}
			for _, e := range sc.On {
				if e.T.Kind != workflow.TStep || e.T.Target != "review" {
					t.Errorf("sync-ci %s → %+v, want review (never stop the run)", e.Outcome, e.T)
				}
			}
			// 最初の publish の道（ci までの道）から sync-ci へ入らない: sync-ci へ行くのは linux-ci・linux-ci-red（impl-minimal は ci）だけ。
			from := map[string]bool{}
			for _, s := range wf.Steps {
				for _, e := range s.On {
					if e.T != nil && e.T.Target == "sync-ci" {
						from[s.ID] = true
					}
				}
			}
			want := map[string]bool{"linux-ci": true, "linux-ci-red": true}
			if id == "impl-minimal" {
				want = map[string]bool{"ci": true}
			}
			for k := range from {
				if !want[k] {
					t.Errorf("sync-ci is entered from %s", k)
				}
			}
			// 取り込みでない道で、linux-ci・ci から review へ直接戻る行が残っていない。
			for _, sid := range []string{"linux-ci", "linux-ci-red", "ci"} {
				s := stepByID(wf, sid)
				if s == nil || (sid == "ci" && id != "impl-minimal") {
					continue
				}
				for _, e := range s.On {
					if e.T != nil && e.T.Target == "review" {
						t.Errorf("%s %s goes to review directly, want sync-ci", sid, e.Outcome)
					}
				}
			}
		})
	}
}
