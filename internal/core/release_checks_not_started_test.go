package core

import (
	"context"
	"testing"
	"time"
)

// flywheel#1922: main へ上げる側で、取り込みで動いた先頭のチェックが 0 件のまま（承認した先頭にはチェックがあった）のとき、
// 黙って待ち続けない。上限（checksNotStartedLimit）を超えたら、承認を保ったまま、待っても解けない待ち（WaitNotResolving）にし、
// 試行の記録の詳細に理由を残す。チェックが付いて通れば、承認し直さずに「入れてよい」を返す（変えない決まり）。

// notStartedFixture は fixCheckFixture に、承認した先頭のチェック（1 件あった）を読む口と、進められる時計を足したもの。
type notStartedFixture struct {
	*fixCheckFixture
	now time.Time
	// approved は、承認した先頭のチェック（commitChecksFake が返す）。既定は通っている 1 件。取り込む前の中身が通っていれば、新しい先頭が 0 件でも
	// 待たずに進むので、「始まらない」待ちへ届く試験は、通っていないチェックに替える。
	approved []UpstreamCheck
	// bySHA が nil でなければ、コミットごとに違うチェックを返す（承認した先頭と通した先頭で結果が違う場面）。無いコミットは 0 件。
	bySHA map[string][]UpstreamCheck
}

// shaChecksFake は GetCommitChecks が、コミットごとに違うチェックを返す偽の口。
type shaChecksFake struct {
	*fakeRelease
	bySHA map[string][]UpstreamCheck
}

func (c *shaChecksFake) GetCommitChecks(_ context.Context, _, sha string) ([]UpstreamCheck, error) {
	return c.bySHA[sha], nil
}

// checksSource は、反映の段へ渡すチェックの口。
func (f *notStartedFixture) checksSource() UpstreamCheckSource {
	if f.bySHA != nil {
		return &shaChecksFake{fakeRelease: f.fake, bySHA: f.bySHA}
	}
	return &commitChecksFake{fakeRelease: f.fake, checks: f.approved}
}

func newNotStartedFixture(t *testing.T) *notStartedFixture {
	t.Helper()
	f := &notStartedFixture{fixCheckFixture: newFixCheckFixture(t), approved: []UpstreamCheck{checkDone}}
	f.now = f.s.currentTime()
	return f
}

// at は、時計を始めから d だけ進めた時刻で反映の段を 1 回行い、試行の結果を返す。いまの先頭は head（委譲先のレビュー待ちの中身も同じ）。
func (f *notStartedFixture) at(t *testing.T, d time.Duration, head string) ReleaseExecItem {
	t.Helper()
	f.moveHeadTo(head)
	at := f.now.Add(d)
	res, err := f.s.ExecuteReleases(context.Background(), []string{"OP-1"}, ReleaseExecOptions{
		Checks:  f.checksSource(),
		Compare: f.cmp, Connectors: f.conn, Agent: &AgentDeclaration{FailureLimit: 3}, Contract: f.client, Trigger: ReleaseExecTriggerOpExec,
		Now: func() time.Time { return at },
	})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("ExecuteReleases = %+v err %v", res, err)
	}
	return res.Items[0]
}

func (f *notStartedFixture) op(t *testing.T) IrreversibleOperation {
	t.Helper()
	d, err := f.s.GetOperation(context.Background(), "OP-1", f.conn)
	if err != nil {
		t.Fatal(err)
	}
	return d.Operation
}

func (f *notStartedFixture) lastDetail(t *testing.T) string {
	t.Helper()
	if d := f.op(t).LastExecutionDetail; d != nil {
		return *d
	}
	return ""
}

func (f *notStartedFixture) notStarted(t *testing.T) bool {
	t.Helper()
	return ReleaseChecksNotStarted(f.op(t))
}

// 取り込みだけで動いた先頭: 上限の手前は、始まりかけのチェックを待つ（これまでどおり）。上限で、待っても解けない待ちになり、詳細に理由が残る。
// 承認は取り消されない。その後にチェックが付いて通れば、承認し直さずに、新しい先頭で「入れてよい」を返す。
func TestReleaseChecksNotStarted_MergeInOnlyHeadStopsWaitingSilentlyAtTheLimit(t *testing.T) {
	t.Parallel()
	f := newNotStartedFixture(t)
	f.approved = []UpstreamCheck{checkDone, checkFailed} // 承認した先頭のチェックは通っていなかった（通っていたら、待たずに進む）
	f.mergeInMove(f.head, "h1")
	f.fake.pr.Checks = nil

	for _, d := range []time.Duration{0, checksNotStartedLimit - time.Second} {
		item := f.at(t, d, "h1")
		if item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving {
			t.Fatalf("at %v: item = %+v, want a resolving waiting_checks below the limit", d, item)
		}
		if got := f.lastDetail(t); got != waitDetailNoChecksYet || f.notStarted(t) {
			t.Fatalf("at %v: detail = %q, want %q", d, got, waitDetailNoChecksYet)
		}
	}
	for _, d := range []time.Duration{checksNotStartedLimit, 3 * checksNotStartedLimit} {
		item := f.at(t, d, "h1")
		if item.Result != ExecutionResultWaitingChecks || !item.WaitNotResolving || item.ObservedHead != "h1" {
			t.Fatalf("at %v: item = %+v, want waiting_checks that does not resolve by waiting", d, item)
		}
		if got := f.lastDetail(t); got != waitDetailChecksNotStarted || !f.notStarted(t) {
			t.Fatalf("at %v: detail = %q, want the not-started notice", d, got)
		}
	}
	// 知らせた後も、承認は保ち、課題は完了のまま、「入れてよい」は返していない。
	if got := f.opState(t); got != "approved" {
		t.Fatalf("operation = %s, want approved (the approval is kept)", got)
	}
	if got := f.challengeStatus(t); got != "done" {
		t.Fatalf("challenge = %s, want done", got)
	}
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want none while the head has no checks", f.client.resumes)
	}
	// 回りの終わりの数えは、この待ちをチェック待ちに数えない（サイクルが、進んでいるものとして待ち続けない）。
	round := []CyclePhaseResult{{Phase: CyclePhaseRelease, ReleaseItems: []ReleaseExecItem{f.at(t, 4*checksNotStartedLimit, "h1")}}}
	if roundWaitsForChecks(round) {
		t.Fatal("the not-started wait is counted as a wait for checks")
	}

	// 人が CI を起動した: 走っている間はチェックの完了を待ち（解ける待ち）、通れば承認し直さずに進む。
	f.fake.pr.Checks = []UpstreamCheck{checkRunning}
	if item := f.at(t, 5*checksNotStartedLimit, "h1"); item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving || f.notStarted(t) {
		t.Fatalf("running checks: item = %+v, want a resolving waiting_checks", item)
	}
	f.fake.pr.Checks = []UpstreamCheck{checkDone}
	item := f.at(t, 6*checksNotStartedLimit, "h1")
	if item.Result != ExecutionResultLandSent || len(f.client.resumes) != 1 {
		t.Fatalf("passed checks: item = %+v resumes %v, want land_sent without a new approval", item, f.client.resumes)
	}
	if got := f.client.resumes[0][len(f.client.resumes[0])-1]; got != "h1" {
		t.Errorf("{approved_ref} = %q, want h1", got)
	}
}

// 待ち始めは、先頭ごとに数える: もう一度取り込みで先頭が動いたら、新しい先頭を初めて見た時刻から数え直す。
func TestReleaseChecksNotStarted_TheLimitIsCountedPerHead(t *testing.T) {
	t.Parallel()
	f := newNotStartedFixture(t)
	f.approved = []UpstreamCheck{checkDone, checkFailed}
	f.mergeInMove(f.head, "h1")
	f.mergeInMove(f.head, "h2")
	f.fake.pr.Checks = nil
	f.at(t, 0, "h1")
	if item := f.at(t, checksNotStartedLimit, "h1"); !item.WaitNotResolving {
		t.Fatalf("item = %+v, want the not-started wait for h1", item)
	}
	if item := f.at(t, checksNotStartedLimit+time.Minute, "h2"); item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving {
		t.Fatalf("item = %+v, want a fresh wait for h2", item)
	}
	if item := f.at(t, 2*checksNotStartedLimit+time.Minute, "h2"); !item.WaitNotResolving || !f.notStarted(t) {
		t.Fatalf("item = %+v, want the not-started wait for h2", item)
	}
}

// 衝突を直した先頭: コンフリクトの解消の確かめを通すまでは確かめ待ち（変えない決まり）。確かめを通した後、チェックが 0 件のままなら、
// 取り込みだけのときと同じに、上限で知らせる。チェックが通れば、承認し直さずに進む。
func TestReleaseChecksNotStarted_ConflictFixHeadWaitsForTheFixCheckThenForChecks(t *testing.T) {
	t.Parallel()
	f := newNotStartedFixture(t)
	f.conflictFixMove(f.head, "h1")
	f.fake.pr.Checks = nil

	// 確かめを通すまでは、どれだけ時間がたっても確かめ待ちのまま（チェックの待ちへ進まず、「入れてよい」も返さない）。
	for _, d := range []time.Duration{0, 2 * checksNotStartedLimit} {
		res := f.fixWait(t, d, "h1")
		if !res {
			t.Fatalf("at %v: want the wait for the conflict-fix check", d)
		}
	}
	if got := f.refs(t); got.Pending != "h1" || got.Verified != "" {
		t.Fatalf("fix refs = %+v, want h1 pending", got)
	}
	// 確かめが通った（J5 の書き込みの口と同じ形）。
	f.setRefs(t, "", "h1", "")
	base := 2 * checksNotStartedLimit
	if item := f.at(t, base+time.Minute, "h1"); item.Result != ExecutionResultWaitingChecks || item.WaitNotResolving {
		t.Fatalf("item = %+v, want a resolving waiting_checks right after the fix check", item)
	}
	if item := f.at(t, base+time.Minute+checksNotStartedLimit, "h1"); item.Result != ExecutionResultWaitingChecks || !item.WaitNotResolving || !f.notStarted(t) {
		t.Fatalf("item = %+v, want the not-started wait", item)
	}
	if got := f.opState(t); got != "approved" || len(f.client.resumes) != 0 {
		t.Fatalf("operation = %s resumes = %v, want approved and no land", got, f.client.resumes)
	}
	f.fake.pr.Checks = []UpstreamCheck{checkDone}
	if item := f.at(t, base+2*checksNotStartedLimit, "h1"); item.Result != ExecutionResultLandSent {
		t.Fatalf("item = %+v, want land_sent after the checks passed", item)
	}
}

// fixWait は at と同じに反映の段を 1 回行い、コンフリクトの解消の確かめを待っている（試行の結果か、試行を増やさない待ち）かを返す。
func (f *notStartedFixture) fixWait(t *testing.T, d time.Duration, head string) bool {
	t.Helper()
	f.moveHeadTo(head)
	at := f.now.Add(d)
	res, err := f.s.ExecuteReleases(context.Background(), []string{"OP-1"}, ReleaseExecOptions{
		Checks:  f.checksSource(),
		Compare: f.cmp, Connectors: f.conn, Agent: &AgentDeclaration{FailureLimit: 3}, Contract: f.client, Trigger: ReleaseExecTriggerOpExec,
		Now: func() time.Time { return at },
	})
	if err != nil {
		t.Fatalf("ExecuteReleases: %v", err)
	}
	if len(res.Items) == 1 {
		return res.Items[0].Result == ExecutionResultWaitingFixCheck
	}
	return len(res.NotStarted) == 1 && res.NotStarted[0].Detail == string(ExecutionResultWaitingFixCheck)
}

// 関係のない変更が足された先頭は、チェックの待ちに入らず、承認を取り消す（変えない決まり）。
func TestReleaseChecksNotStarted_UnrelatedChangeStillCancelsTheApproval(t *testing.T) {
	t.Parallel()
	f := newNotStartedFixture(t)
	f.contentMove(f.head, "h1")
	f.fake.pr.Checks = nil
	if item := f.at(t, 2*checksNotStartedLimit, "h1"); item.Result != ExecutionResultHeadChanged {
		t.Fatalf("item = %+v, want head_changed", item)
	}
	if got := f.opState(t); got != "pending" {
		t.Fatalf("operation = %s, want pending (the approval is cancelled)", got)
	}
}
