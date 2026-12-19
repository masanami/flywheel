package flow

import (
	"slices"
	"strings"
	"testing"
)

// ticket-v2 の merge-review（新しい指示文）と、機械が担保する部品（入れる段の確かめ）の道を、偽の claude・gh・git で確かめる。
// 偽の claude の 5 回目の応答が merge-review（1〜4 回目は analyze・implement・self-review・commit）。

func v2MergeReviewRun(t *testing.T) (f *fixture, id, head string) {
	t.Helper()
	f = newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	id = f.startV2("uses_integration=true", "challenge_id=C-1")
	f.reviewWait(id)
	head = f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	return f, id, head
}

func (f *fixture) reviewMergeV2(outcome, reviewedHead string) {
	f.t.Helper()
	f.respond(5, claudeStructured(map[string]any{"outcome": outcome, "summary": "確かめの結果: " + outcome, "reviewed_head": reviewedHead}, 0.5))
}

// AC-75514d53: merge-review を起動した claude に渡るサブエージェントの定義は、code-reviewer と finding-verifier の 2 つだけ。
// AC-2edba173: merge-review が blocked を返した実行は、review-human で止まり、入れない。
// AC-c34403f2
func TestTicketV2MergeReviewBlockedStopsAtReviewHumanWithTwoAgents(t *testing.T) {
	t.Parallel()
	f, id, head := v2MergeReviewRun(t)
	f.reviewMergeV2("blocked", head)
	f.ready(id)
	if detail := f.waitGate(id, "review-human"); !strings.Contains(detail, "確かめの結果: blocked") {
		t.Errorf("detail = %q, want the summary of merge-review", detail)
	}
	f.assertPath(id, "merge-route:integration→merge-review", "merge-review:blocked→review-human")
	checkGateTitle(t, f, id, f.status(id).RequestedAction, "レビューへの対応をどう進めるか")
	if got := f.load(id).Unit(mainUnit).Attempts("merge"); got != 0 {
		t.Errorf("merge ran %d times", got)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times", n)
	}
	var names []string
	for name := range agentsOf(t, f.claudeArgvForStep(id, "merge-review")) {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"code-reviewer", "finding-verifier"}; !slices.Equal(names, want) {
		t.Errorf("--agents of merge-review = %v, want %v", names, want)
	}
}

// AC-293cd947: merge-review が approve を返しても、reviewed_head が PR の先頭と違えば、PR を入れずに review-human で止まる。
func TestTicketV2MergeReviewApproveWithAMovedHeadDoesNotLand(t *testing.T) {
	t.Parallel()
	f, id, _ := v2MergeReviewRun(t)
	f.reviewMergeV2("approve", strings.Repeat("a", 40))
	f.ready(id)
	f.waitGate(id, "review-human")
	f.assertPath(id, "merge-review:approve→merge", "merge:mismatch→review-human")
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times though the reviewed head differs from the PR head", n)
	}
}

// 写した ticket-v2 に edit を当てた定義を flow check にかけると、誤りになり、誤りの文に wants のすべてが入る。
func (f *fixture) assertCopyRejected(edit func(yaml string) string, wants ...string) {
	f.t.Helper()
	name, _ := f.editCopy(edit)
	d := f.checkName(name)
	if d.OK {
		f.t.Fatalf("flow check accepted the edited definition")
	}
	var all []string
	for _, p := range d.Problems {
		all = append(all, p.Message)
	}
	joined := strings.Join(all, "\n")
	for _, w := range wants {
		if !strings.Contains(joined, w) {
			f.t.Errorf("no problem mentions %q:\n%s", w, joined)
		}
	}
}

// AC-416ef527: merge-route の default を merge へ向けた定義は、flow check で誤りになる（merge へ入れるのは merge-review だけ）。
func TestTicketV2CopyRoutingDefaultToMergeIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.assertCopyRejected(func(y string) string {
		return replaceOnce(t, y, "on: { integration: merge-review, default: human-merge }", "on: { integration: merge-review, default: merge }")
	}, "steps.merge-route.on.default", `the transition into "merge"`, `does not leave step "merge-review"`)
}

// AC-cf496a53: land の with.approved_ref を文字列の値にした定義は、flow check で誤りになる。
func TestTicketV2CopyLandWithAFixedApprovedRefIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.assertCopyRejected(func(y string) string {
		return replaceOnce(t, y, "approved_ref: $edge.approved_ref, skip_ci:", `approved_ref: "0000000000000000000000000000000000000000", skip_ci:`)
	}, "steps.land.with.approved_ref", "must read it as $edge.<name>", "(§6.2 rule 7)")
}

// AC-dd9f2b03: review 以外のゲートでない段から land へ入る遷移を足した定義は、flow check で誤りになる。
func TestTicketV2CopyEnteringLandFromAnotherStepIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.assertCopyRejected(func(y string) string {
		return replaceOnce(t, y, "on: { resolved: merge-sync-resolved, failure: { fail: sync_conflict } }", "on: { resolved: merge-sync-resolved, failure: land }")
	}, "steps.merge-sync-resolve.on.failure", `the transition into "land"`, "must pass approved_ref as $gate.approved_ref")
}

// AC-d0b68fa3・AC-beb278aa: 組み込みの定義（ticket-v2 を含む）は flow check を通り、@名前 に定義が無いという知らせも出ない。
func TestCheckPassesForTicketV2WithoutUndefinedAgents(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for _, name := range []string{"impl-heavy", "impl-minimal", "merge-to-default", "spec-draft"} {
		d := f.checkName(name)
		if !d.OK || len(d.Problems) != 0 {
			t.Errorf("flow check %s: ok %v problems %+v", name, d.OK, d.Problems)
		}
		if len(d.Notices) != 0 {
			t.Errorf("flow check %s has notices %+v", name, d.Notices)
		}
	}
}
