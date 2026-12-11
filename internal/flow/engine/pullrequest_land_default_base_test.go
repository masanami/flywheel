package engine

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// land の forbid_default_base: 真なら、PR の宛先がリポジトリの既定ブランチのとき、または既定ブランチが分からないときは、
// 入れずに blocked を返す。gh は偽物（testdata/scripts/fake-gh.sh）。

// landWith は workflow の review のゲートまで進め、approved_ref を添えて land を受ける。resolved は resolve の出力の
// default_branch（空文字なら出力に無いのと同じ）。
func (p *prEnv) landWith(workflow, resolved string, forbid bool) *runstate.State {
	p.t.Helper()
	out, err := json.Marshal(map[string]any{"outcome": "back", "detail": "x", "default_branch": resolved, "forbid": forbid})
	if err != nil {
		p.t.Fatal(err)
	}
	st, e := p.tl.start(workflow, map[string]any{"json": string(out), "pr": 7, "base": "main"})
	if st.Status != runstate.StatusWaiting {
		p.t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	return mustResolve(p.t, e, Resolution{Input: "land", HasInput: true, ApprovedRef: p.head})
}

// mergeable は、確かめがすべて通れば入る PR（宛先 main）を偽の gh に置く。
func (p *prEnv) mergeable() {
	p.t.Helper()
	p.tl.write(p.tl.gh, "pr-view.json", p.openView())
	p.tl.write(p.tl.gh, "merge.then", p.view("MERGED", p.head, "main", "squashed01", false))
}

func (p *prEnv) setOriginHEAD(branch string) {
	p.t.Helper()
	rgit(p.t, p.repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+branch)
}

func assertNotLanded(t *testing.T, p *prEnv, st *runstate.State, detail string) {
	t.Helper()
	out := landOut(t, st)
	if st.Reason != "blocked" || out["outcome"] != "blocked" || !strings.Contains(fmt.Sprint(out["detail"]), detail) {
		t.Fatalf("status %s reason %s output %v, want blocked with %q", st.Status, st.Reason, out, detail)
	}
	if n := p.merges(); n != 0 {
		t.Fatalf("gh pr merge ran %d times:\n%s", n, p.ghCalls())
	}
}

func assertLanded(t *testing.T, p *prEnv, st *runstate.State) {
	t.Helper()
	if out := landOut(t, st); st.Reason != "landed" || out["outcome"] != "landed" || p.merges() != 1 {
		t.Fatalf("status %s reason %s output %v merges %d, want landed", st.Status, st.Reason, out, p.merges())
	}
}

// 宛先が既定ブランチなら入れない。既定ブランチは resolve の出力の default_branch、無ければ origin の HEAD から決める。
func TestLandForbidDefaultBaseBlocksAPRIntoTheDefaultBranch(t *testing.T) {
	for name, c := range map[string]struct{ resolved, originHEAD string }{
		"from the resolve output":                  {resolved: "main"},
		"from origin HEAD":                         {originHEAD: "main"},
		"the resolve output comes before the HEAD": {resolved: "main", originHEAD: "develop"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPREnv(t)
			p.mergeable()
			if c.originHEAD != "" {
				p.setOriginHEAD(c.originHEAD)
			}
			assertNotLanded(t, p, p.landWith("pr-land-forbid", c.resolved, true), "既定ブランチ宛て")
		})
	}
}

// 見るのは PR の実際の宛先: with.base と違う宛先に付け替えられていて、それが既定ブランチでも、blocked で入れない。
// すでに既定ブランチへ入っている PR も landed にしない。
func TestLandForbidDefaultBaseLooksAtTheBaseOfThePR(t *testing.T) {
	for name, view := range map[string]func(p *prEnv) string{
		"retargeted to the default branch": func(p *prEnv) string { return p.view("OPEN", p.head, "trunk", "", false) },
		"already merged into it":           func(p *prEnv) string { return p.view("MERGED", p.head, "trunk", "m1", false) },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPREnv(t)
			p.tl.write(p.tl.gh, "pr-view.json", view(p))
			assertNotLanded(t, p, p.landWith("pr-land-forbid", "trunk", true), "既定ブランチ宛て")
		})
	}
}

// 既定ブランチが分からなければ（resolve の出力にも origin の HEAD にも無い）入れない。
func TestLandForbidDefaultBaseBlocksWhenTheDefaultBranchIsUnknown(t *testing.T) {
	p := newPREnv(t)
	p.mergeable()
	assertNotLanded(t, p, p.landWith("pr-land-forbid", "", true), "既定ブランチが分からない")
}

// 宛先が既定ブランチでなければ、いままでどおり入れる。
func TestLandForbidDefaultBaseLandsAPRIntoAnotherBranch(t *testing.T) {
	for name, c := range map[string]struct{ resolved, originHEAD string }{
		"from the resolve output": {resolved: "trunk"},
		"from origin HEAD":        {originHEAD: "trunk"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPREnv(t)
			p.mergeable()
			if c.originHEAD != "" {
				p.setOriginHEAD(c.originHEAD)
			}
			assertLanded(t, p, p.landWith("pr-land-forbid", c.resolved, true))
		})
	}
}

// forbid_default_base を渡さない land（pr-land）と偽を渡す land は、既定ブランチ宛てでも、既定ブランチが分からなくても入れる。
func TestLandWithoutForbidDefaultBaseIsUnchanged(t *testing.T) {
	for name, originHEAD := range map[string]string{"into the default branch": "main", "the default branch is unknown": ""} {
		t.Run("not given, "+name, func(t *testing.T) {
			p := newPREnv(t)
			p.mergeable()
			if originHEAD != "" {
				p.setOriginHEAD(originHEAD)
			}
			st, _ := p.land(p.head)
			assertLanded(t, p, st)
		})
		t.Run("false, "+name, func(t *testing.T) {
			p := newPREnv(t)
			p.mergeable()
			assertLanded(t, p, p.landWith("pr-land-forbid-ref", originHEAD, false))
		})
	}
}

// 参照で真を渡しても効く。
func TestLandForbidDefaultBaseByReference(t *testing.T) {
	p := newPREnv(t)
	p.mergeable()
	assertNotLanded(t, p, p.landWith("pr-land-forbid-ref", "main", true), "既定ブランチ宛て")
}
