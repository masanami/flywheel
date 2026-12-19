package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// 統合先へ入れる前の確かめ（checkVerifiedContent）の、衝突の無い取り込みだけで動いた中身の扱い
// （docs/features/ci-wait-once-before-main.md §3-2。作業ごとには CI を待たず、main へ入れる前に 1 回だけ待つ）。

// 取り込む前の中身のチェックがすべて通っているか、もともと 0 件なら、新しい中身のチェックが 0 件でも未完了でも、待たずに land を返す。
func TestLandVerified_MergeInOnlyProceedsOnTheEarlierContentsChecks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		earlier []UpstreamCheck
		later   []UpstreamCheck
	}{
		{"earlier passed, later none", igPassingChecks, nil},
		{"earlier passed, later pending", igPassingChecks, []UpstreamCheck{checkRunning}},
		{"earlier none, later pending", nil, []UpstreamCheck{checkRunning}},
		{"earlier none, later none", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIgLandFixture(t)
			c := f.clock()
			f.setMergeInOnly()
			f.checks.commits[landContent] = tc.earlier
			f.checks.commits[newContent] = tc.later
			f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
			if len(f.client.resumes) != 1 || !strings.Contains(strings.Join(f.lastResume(t), " "), "--approved "+newContent) {
				t.Fatalf("resumes = %v, want one land for the new content", f.client.resumes)
			}
			c.at = c.at.Add(checksNotStartedLimit)
			if f.openHolds(t) != 0 {
				t.Fatalf("open holds = %d", f.openHolds(t))
			}
		})
	}
}

// 取り込む前の中身のチェックが未完了か読めないときは、待つ。10 分を過ぎても「チェックが始まらない」保留にはしない。
func TestLandVerified_MergeInOnlyWaitsWhenTheEarlierContentIsNotFinishedOrUnreadable(t *testing.T) {
	t.Parallel()
	t.Run("earlier pending", func(t *testing.T) {
		f := newIgLandFixture(t)
		c := f.clock()
		f.setMergeInOnly()
		f.checks.commits[landContent] = []UpstreamCheck{checkRunning}
		for i := 0; i < 2; i++ {
			f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
			c.at = c.at.Add(checksNotStartedLimit + time.Minute)
		}
		if len(f.client.resumes) != 0 || f.openHolds(t) != 0 {
			t.Fatalf("resumes = %d, open holds = %d, want a silent wait", len(f.client.resumes), f.openHolds(t))
		}
	})
	t.Run("earlier unreadable", func(t *testing.T) {
		f := newIgLandFixture(t)
		c := f.clock()
		f.setMergeInOnly()
		f.checks.onCommitChecks = nil
		// 前の中身のチェックだけ読めない。新しい中身は 0 件。
		f.checks.errFor = map[string]error{landContent: errors.New("boom")}
		f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
		c.at = c.at.Add(checksNotStartedLimit + time.Minute)
		f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
		if len(f.client.resumes) != 0 || f.openHolds(t) != 0 {
			t.Fatalf("resumes = %d, open holds = %d, want a silent wait", len(f.client.resumes), f.openHolds(t))
		}
	})
}

// 取り込みが 2 回続き、直前の中身は 0 件、その前の中身は通っているなら、待たずに進む。直前が未完了なら待つ。
func TestLandVerified_TwoMergeInsLookPastAnEmptyContent(t *testing.T) {
	t.Parallel()
	const third = "cccccccc"
	setup := func(t *testing.T) *igLandFixture {
		f := newIgLandFixture(t)
		f.setMergeInOnly()
		f.read(t, intakeOut(integOptsWithLd, movedArts, nil)) // 2 つ目の中身（0 件）を読んで記録する
		merge2 := commit(third, "Merge branch 'feat/integration-1'", newContent, "m2")
		merge1 := commit(newContent, "Merge branch 'feat/integration-1'", landContent, "m1")
		f.compare.set(newContent, third, ahead(commit("m2", "main change 2", "m1"), merge2))
		f.compare.set(landContent, third, ahead(commit("m1", "main change", "m0"), merge1, commit("m2", "main change 2", "m1"), merge2))
		f.compare.set(integBranch, third, ahead(commit("p0", "feat", "m0"), commit(landContent, "fix", "p0"), merge1, merge2))
		f.compare.set("m2", third, UpstreamComparison{Status: UpstreamCompareAhead, TotalCommits: 2, Commits: []UpstreamCommit{commit(landContent, "fix", "p0"), merge1}})
		return f
	}
	thirdArts := []ContractArtifact{{Kind: "commit", Ref: third}, integBranchArt, integCommitArt}
	t.Run("the first content passed", func(t *testing.T) {
		f := setup(t)
		f.checks.commits[landContent] = igPassingChecks
		before := len(f.client.resumes)
		f.read(t, intakeOut(integOptsWithLd, thirdArts, nil))
		if len(f.client.resumes) != before+1 || !strings.Contains(strings.Join(f.lastResume(t), " "), "--approved "+third) {
			t.Fatalf("resumes = %v", f.client.resumes)
		}
	})
	t.Run("the first content is still pending", func(t *testing.T) {
		f := setup(t)
		f.checks.commits[landContent] = []UpstreamCheck{checkRunning}
		before := len(f.client.resumes)
		f.read(t, intakeOut(integOptsWithLd, thirdArts, nil))
		if len(f.client.resumes) != before {
			t.Fatalf("resumes = %v, want a wait", f.client.resumes)
		}
	})
}

// 新しい中身に失敗があれば、前の中身がすべて通っていても、止める（失敗の保留）。
func TestLandVerified_MergeInOnlyWithAFailedCheckHolds(t *testing.T) {
	t.Parallel()
	f := newIgLandFixture(t)
	f.setMergeInOnly()
	f.checks.commits[landContent] = igPassingChecks
	f.checks.commits[newContent] = []UpstreamCheck{checkRunning, checkFailed}
	f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
	if len(f.client.resumes) != 0 || f.lastHoldReason(t) != string(holdReasonChecksFailed) {
		t.Fatalf("resumes = %d, hold reason = %q", len(f.client.resumes), f.lastHoldReason(t))
	}
}

// 新しい中身のチェックが未完了のとき、取り込む前の中身を見る: 失敗していれば進めず（新しい中身のチェックの結果を待つ）、通っている・0 件・未完了・
// 読めないときは、統合先は未完了の終わりを待たないので進む。さらに前の中身が失敗していても、直前の中身が通っていれば進む。
func TestLandVerified_MergeInOnlyWithPendingChecksLooksAtTheEarlierContent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		earlier []UpstreamCheck
		errFor  map[string]error
		resumes int
	}{
		{"earlier failed", []UpstreamCheck{checkDone, checkFailed}, nil, 0},
		{"earlier failed and pending", []UpstreamCheck{checkFailed, checkRunning}, nil, 0},
		{"earlier passed", igPassingChecks, nil, 1},
		{"earlier none", nil, nil, 1},
		{"earlier pending", []UpstreamCheck{checkRunning}, nil, 1},
		{"earlier unreadable", nil, map[string]error{landContent: errors.New("boom")}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIgLandFixture(t)
			c := f.clock()
			f.setMergeInOnly()
			f.checks.commits[landContent] = tc.earlier
			f.checks.errFor = tc.errFor
			f.checks.commits[newContent] = []UpstreamCheck{checkRunning}
			f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
			if len(f.client.resumes) != tc.resumes || f.openHolds(t) != 0 {
				t.Fatalf("resumes = %d (want %d), open holds = %d", len(f.client.resumes), tc.resumes, f.openHolds(t))
			}
			if tc.resumes == 0 {
				// 失敗が前の中身にあるだけでは保留にせず、新しい中身のチェックの結果で決まる（通れば進み、失敗すれば止まる）。
				c.at = c.at.Add(2 * checksNotStartedLimit)
				f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
				if len(f.client.resumes) != 0 || f.openHolds(t) != 0 {
					t.Fatalf("later: resumes = %d, open holds = %d, want a silent wait", len(f.client.resumes), f.openHolds(t))
				}
				f.checks.commits[newContent] = igPassingChecks
				f.read(t, intakeOut(integOptsWithLd, movedArts, nil))
				if len(f.client.resumes) != 1 {
					t.Fatalf("resumes = %d after the new content's checks passed, want 1", len(f.client.resumes))
				}
			}
		})
	}
}
