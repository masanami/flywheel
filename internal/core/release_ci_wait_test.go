package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// main へ入れる前の判定（judgeReleaseUpstream の手順 8・9）の、衝突の無い取り込みだけで動いた先頭の扱い
// （docs/features/ci-wait-once-before-main.md §3-2。作業ごとには CI を待たず、main へ入れる前に 1 回だけ待つ）。

// ciWaitRun は、承認した先頭から h1 へ取り込みだけで動いた PR に対する反映の段を、時計 at で 1 回行う。
// approved は承認した先頭のチェック（commitChecksFake が返す）、approvedErr は nil でなければ、承認した先頭のチェックを読めない。
type ciWaitRun struct {
	f       *landFixture
	approve []UpstreamCheck
	err     error
	src     func(*landFixture) UpstreamCheckSource
}

func (r *ciWaitRun) item(t *testing.T, now time.Time) ReleaseExecItem {
	t.Helper()
	f := r.f
	var src UpstreamCheckSource = &commitChecksFake{fakeRelease: f.fake, checks: r.approve, err: r.err}
	if r.src != nil {
		src = r.src(f)
	}
	f.client.queue = []ContractLaunchOutput{reviewFor("h1")}
	res, err := f.s.ExecuteReleases(context.Background(), []string{"OP-1"}, ReleaseExecOptions{
		Checks: src, Compare: r.cmp(), Connectors: f.conn, Agent: &AgentDeclaration{FailureLimit: 3}, Contract: f.client, Trigger: ReleaseExecTriggerOpExec,
		Now: func() time.Time { return now },
	})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("ExecuteReleases = %+v err %v", res, err)
	}
	return res.Items[0]
}

func (r *ciWaitRun) cmp() *fakeCompare {
	c := newFakeCompare()
	r.f.movedByMergeIn(c, "h1")
	return c
}

func newCIWaitRun(t *testing.T, approved []UpstreamCheck, approvedErr error) *ciWaitRun {
	t.Helper()
	f := newLandFixture(t)
	f.sendLand(t)
	return &ciWaitRun{f: f, approve: approved, err: approvedErr}
}

func lastResumeArg(f *landFixture) string {
	if len(f.client.resumes) == 0 {
		return ""
	}
	r := f.client.resumes[len(f.client.resumes)-1]
	return r[len(r)-1]
}

// AC-fddbeb4a: 衝突の無い取り込みだけで動いた先頭は、チェックが 0 件か未完了でも、取り込む前（承認した）の中身のチェックがすべて通っているか、
// もともと 0 件なら、終わりを待たずに「入れてよい」を返す（通す中身は新しい先頭）。
func TestReleaseCIWait_MergeInOnlyHeadProceedsOnTheApprovedContentsChecks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		approved []UpstreamCheck
		moved    []UpstreamCheck
		state    string
	}{
		{"approved passed, moved none", []UpstreamCheck{checkDone}, nil, "clean"},
		{"approved passed, moved pending", []UpstreamCheck{checkDone}, []UpstreamCheck{checkDone, checkRunning}, "clean"},
		{"approved passed, moved pending, no mergeable_state", []UpstreamCheck{checkDone}, []UpstreamCheck{checkRunning}, ""},
		{"approved none, moved none", nil, nil, "clean"},
		{"approved none, moved pending", nil, []UpstreamCheck{checkRunning}, "clean"},
		// blocked でも、未完了のチェックが無ければ（0 件）、blocked を待つ根拠にしない（必要なレビューなど、チェック以外の規則でも返る）。
		{"approved passed, moved none, blocked", []UpstreamCheck{checkDone}, nil, "blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCIWaitRun(t, tc.approved, nil)
			r.f.fake.pr.Checks, r.f.fake.pr.MergeableState = tc.moved, tc.state
			before := len(r.f.client.resumes)
			item := r.item(t, r.f.s.currentTime())
			if item.Result != ExecutionResultLandSent || len(r.f.client.resumes) != before+1 || lastResumeArg(r.f) != "h1" {
				t.Fatalf("item = %+v resumes %v, want land_sent with {approved_ref} = h1", item, r.f.client.resumes)
			}
		})
	}
}

// AC-319c927e: 取り込む前の中身のチェックが未完了か読めないときは、待つ。「入れてよい」は返さず、10 分を過ぎても「始まらない」待ちに入らない。
func TestReleaseCIWait_MergeInOnlyHeadWaitsWhenTheApprovedContentIsNotFinishedOrUnreadable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		approved     []UpstreamCheck
		err          error
		unsupported  bool
		moved        []UpstreamCheck
		notResolving bool
	}{
		{"approved pending, moved none", []UpstreamCheck{checkRunning}, nil, false, nil, false},
		{"approved pending, moved pending", []UpstreamCheck{checkRunning}, nil, false, []UpstreamCheck{checkRunning}, false},
		{"approved unreadable, moved none", nil, errors.New("auth expired"), false, nil, true},
		{"approved unreadable, moved pending", nil, errors.New("auth expired"), false, []UpstreamCheck{checkRunning}, false},
		{"approved unsupported, moved none", nil, nil, true, nil, true},
		{"approved unsupported, moved pending", nil, nil, true, []UpstreamCheck{checkRunning}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCIWaitRun(t, tc.approved, tc.err)
			if tc.unsupported {
				r.src = func(f *landFixture) UpstreamCheckSource { return f.fake }
			}
			r.f.fake.pr.Checks, r.f.fake.pr.MergeableState = tc.moved, "clean"
			before := len(r.f.client.resumes)
			start := r.f.s.currentTime()
			for _, at := range []time.Time{start, start.Add(checksNotStartedLimit), start.Add(5 * checksNotStartedLimit)} {
				item := r.item(t, at)
				if item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving != tc.notResolving || len(r.f.client.resumes) != before {
					t.Fatalf("at +%v: item = %+v resumes %v, want waiting_checks (not resolving: %v) without a resume", at.Sub(start), item, r.f.client.resumes, tc.notResolving)
				}
				op, err := r.f.s.GetOperation(context.Background(), "OP-1", r.f.conn)
				if err != nil {
					t.Fatal(err)
				}
				if ReleaseChecksNotStarted(op.Operation) {
					t.Fatalf("at +%v: the wait was counted as the 10-minute not-started wait", at.Sub(start))
				}
			}
		})
	}
}

// AC-b61c0601: 衝突の無い取り込みだけで動いた先頭に失敗したチェックが見えているときは、取り込む前の中身がすべて通っていても、
// 未完了が一緒でも、「入れてよい」を返さず checks_failed。
func TestReleaseCIWait_MergeInOnlyHeadWithAFailedCheckStops(t *testing.T) {
	t.Parallel()
	for _, moved := range [][]UpstreamCheck{{checkFailed}, {checkFailed, checkRunning}} {
		r := newCIWaitRun(t, []UpstreamCheck{checkDone}, nil)
		r.f.fake.pr.Checks, r.f.fake.pr.MergeableState = moved, "blocked"
		before := len(r.f.client.resumes)
		if item := r.item(t, r.f.s.currentTime()); item.Result != ExecutionResultChecksFailed || len(r.f.client.resumes) != before {
			t.Fatalf("moved %v: item = %+v resumes %v, want checks_failed without a resume", moved, item, r.f.client.resumes)
		}
	}
}

// AC-2f7ab973: GitHub の保護の規則が、新しい先頭の未完了のチェックの終わりを求めて止めている間（blocked・unknown）は、「入れてよい」を返さず
// waiting_checks のまま待つ（返しても断られ、失敗の保留になるだけ）。チェックが通れば進む。
func TestReleaseCIWait_ProtectionHoldingTheMergeForPendingChecksWaits(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"blocked", "unknown", "BLOCKED"} {
		t.Run(state, func(t *testing.T) {
			r := newCIWaitRun(t, []UpstreamCheck{checkDone}, nil)
			r.f.fake.pr.Checks, r.f.fake.pr.MergeableState = []UpstreamCheck{checkDone, checkRunning}, state
			before := len(r.f.client.resumes)
			item := r.item(t, r.f.s.currentTime())
			if item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving || len(r.f.client.resumes) != before {
				t.Fatalf("item = %+v resumes %v, want a resolving waiting_checks without a resume", item, r.f.client.resumes)
			}
			if got := r.f.opLastDetail(t); got != waitDetailProtectedByChecks {
				t.Errorf("detail = %q, want %q", got, waitDetailProtectedByChecks)
			}
			// チェックが通ると進む（land_refused 相当の保留は作らない。反映の段に保留は無い）。
			r.f.fake.pr.Checks, r.f.fake.pr.MergeableState = []UpstreamCheck{checkDone}, "clean"
			if item := r.item(t, r.f.s.currentTime()); item.Result != ExecutionResultLandSent || lastResumeArg(r.f) != "h1" {
				t.Fatalf("item = %+v, want land_sent after the checks passed", item)
			}
		})
	}
}

// 承認した先頭そのもの（動いていない先頭）に未完了のチェックがあれば、保護の状態によらず、main へ入れずに終わりを待つ。
func TestReleaseCIWait_UnmovedApprovedHeadWithPendingChecksStillWaits(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"clean", "blocked", ""} {
		f := newLandFixture(t)
		f.fake.pr.Checks, f.fake.pr.MergeableState = []UpstreamCheck{checkDone, checkRunning}, state
		f.queueReview()
		if item := f.release(t); item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 0 {
			t.Fatalf("mergeable_state %q: item = %+v resumes %v, want waiting_checks without resume", state, item, f.client.resumes)
		}
	}
}

// コンフリクトの解消の確かめを通した中身から、さらに取り込みだけで動いた先頭は、起点（通した中身）のチェックを根拠にする。
// 通した先頭そのもの（動いていない）に未完了があれば、これまでどおり待つ。承認した中身にチェックがあったのに通した中身が 0 件なら、進まない（承認した中身が 0 件のときだけ進む）。
func TestReleaseCIWait_FixVerifiedContentIsTheOriginOfALaterMergeIn(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, approved []UpstreamCheck) *notStartedFixture {
		f := newNotStartedFixture(t)
		f.approved = approved
		f.conflictFixMove(f.head, "h1")
		f.setRefs(t, "", "h1", "") // h1 は確かめを通した中身
		f.mergeInMove("h1", "h2")
		f.fake.pr.Checks = nil
		return f
	}
	t.Run("origin passed: the merged-in head proceeds", func(t *testing.T) {
		f := setup(t, []UpstreamCheck{checkDone})
		if item := f.at(t, 0, "h2"); item.Result != ExecutionResultLandSent {
			t.Fatalf("item = %+v, want land_sent", item)
		}
	})
	t.Run("origin pending: the merged-in head waits", func(t *testing.T) {
		f := setup(t, []UpstreamCheck{checkRunning})
		if item := f.at(t, 0, "h2"); item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 0 {
			t.Fatalf("item = %+v, want waiting_checks", item)
		}
	})
	// 起点は通した中身。承認した中身のチェックが通っていても、通した中身が 0 件なら、衝突を直した中身が一度もチェックされていないので、進まない。
	t.Run("fix-verified origin without checks: the approved content's passing checks are not enough", func(t *testing.T) {
		for _, moved := range [][]UpstreamCheck{nil, {checkRunning}} {
			f := setup(t, nil)
			f.bySHA = map[string][]UpstreamCheck{f.head: {checkDone}}
			f.fake.pr.Checks = moved
			item := f.at(t, 0, "h2")
			if item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 0 {
				t.Fatalf("moved %v: item = %+v resumes %v, want waiting_checks", moved, item, f.client.resumes)
			}
			if item := f.at(t, 5*checksNotStartedLimit, "h2"); item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 0 {
				t.Fatalf("moved %v, later: item = %+v, want waiting_checks", moved, item)
			}
		}
	})
	// 起点（通した中身）と承認した中身で結果が違うときは、通した中身を根拠にする。
	t.Run("the fix-verified content, not the approved one, is the basis", func(t *testing.T) {
		f := setup(t, nil)
		f.bySHA = map[string][]UpstreamCheck{f.head: {checkDone, checkFailed}, "h1": {checkDone}}
		if item := f.at(t, 0, "h2"); item.Result != ExecutionResultLandSent {
			t.Fatalf("item = %+v, want land_sent on the passing fix-verified content", item)
		}
		f = setup(t, nil)
		f.bySHA = map[string][]UpstreamCheck{f.head: {checkDone}, "h1": {checkRunning}}
		if item := f.at(t, 0, "h2"); item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 0 {
			t.Fatalf("item = %+v, want waiting_checks on the pending fix-verified content", item)
		}
	})
	// 承認した中身も通した中身も 0 件なら、進む。
	t.Run("fix-verified origin and approved content both without checks proceed", func(t *testing.T) {
		f := setup(t, nil)
		f.bySHA = map[string][]UpstreamCheck{}
		if item := f.at(t, 0, "h2"); item.Result != ExecutionResultLandSent {
			t.Fatalf("item = %+v, want land_sent", item)
		}
	})
	// 通した中身のチェックが失敗していれば、承認した中身が 0 件でも、新しい先頭のチェックを待つ（0 件のまま上限を超えたら、待っても解けない
	// 待ちになる）。チェックが付いて通れば、承認し直さずに進む。
	t.Run("a failed fix-verified origin does not proceed even when the approved content has no checks", func(t *testing.T) {
		for _, origin := range [][]UpstreamCheck{{checkDone, checkFailed}, {checkFailed, checkRunning}} {
			f := setup(t, nil)
			f.bySHA = map[string][]UpstreamCheck{"h1": origin}
			if item := f.at(t, 0, "h2"); item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving || len(f.client.resumes) != 0 {
				t.Fatalf("origin %v: item = %+v resumes %v, want a resolving waiting_checks", origin, item, f.client.resumes)
			}
			if item := f.at(t, checksNotStartedLimit, "h2"); item.Result != ExecutionResultWaitingChecks || !item.WaitNotResolving || !f.notStarted(t) || len(f.client.resumes) != 0 {
				t.Fatalf("origin %v, at the limit: item = %+v resumes %v, want the not-started wait", origin, item, f.client.resumes)
			}
			f.fake.pr.Checks = []UpstreamCheck{checkRunning}
			if item := f.at(t, checksNotStartedLimit+time.Minute, "h2"); item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving || len(f.client.resumes) != 0 {
				t.Fatalf("origin %v, pending: item = %+v resumes %v, want a resolving waiting_checks", origin, item, f.client.resumes)
			}
			f.fake.pr.Checks = []UpstreamCheck{checkDone}
			if item := f.at(t, checksNotStartedLimit+2*time.Minute, "h2"); item.Result != ExecutionResultLandSent || len(f.client.resumes) != 1 {
				t.Fatalf("origin %v, passed: item = %+v resumes %v, want land_sent", origin, item, f.client.resumes)
			}
		}
	})
	t.Run("the fix-verified head itself with pending checks still waits", func(t *testing.T) {
		f := setup(t, []UpstreamCheck{checkDone})
		f.fake.pr.Checks = []UpstreamCheck{checkRunning}
		if item := f.at(t, 0, "h1"); item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 0 {
			t.Fatalf("item = %+v, want waiting_checks", item)
		}
	})
}

// 補助: 最後の試行の詳細。
func (f *landFixture) opLastDetail(t *testing.T) string {
	t.Helper()
	d, err := f.s.GetOperation(context.Background(), "OP-1", f.conn)
	if err != nil {
		t.Fatal(err)
	}
	if d.Operation.LastExecutionDetail == nil {
		return ""
	}
	return strings.TrimSpace(*d.Operation.LastExecutionDetail)
}
