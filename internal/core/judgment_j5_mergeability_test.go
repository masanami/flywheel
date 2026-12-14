package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func boolPtr(b bool) *bool { return &b }

// conflictingPR はコンフリクトしている（mergeable=false・dirty）open な PR。
func conflictingPR() UpstreamPullRequestChecks {
	pr := prChecks("open", checkDone)
	pr.Mergeable, pr.MergeableState = boolPtr(false), "dirty"
	return pr
}

// flywheel#1975: PR が宛先と衝突していても、core は J5 の判定を「満たしていない」へ置き換えない（衝突は、入れる所でフローが宛先を取り込んで解く）。
// 区画には今までどおり書き、J5 の判定（満たした・判断できない・満たしていない）のとおりに進む。
func TestVerifyAutoJ5_ConflictingPR_SectionIsWrittenAndTheVerdictIsNotOverridden(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		out    JudgmentLaunchOutput
		want   Status
		notMet string
	}{
		"met":       {j5Out("met", nil, nil), StatusAwaitingCompletionApproval, "0"},
		"uncertain": {j5Out("uncertain", nil, "QUESTION?"), StatusAwaitingHuman, "0"},
		// J5 が中身を理由に返した「満たしていない」は、衝突があっても本物の差し戻しとして数える。
		"not_met": {j5Out("not_met", "CONTENT-FEEDBACK", nil), StatusInProgress, "1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newJ5Fixture(t, "impl")
			f.delegateToVerifying(t, "C-1")
			f.checks.prs["o/r#1"] = conflictingPR()
			f.j5.result = c.out
			res, err := f.verify(t, nil)
			if err != nil || len(res.Items) != 1 {
				t.Fatal(res, err)
			}
			if it := res.Items[0]; it.Outcome != name || it.Status == nil || *it.Status != string(c.want) {
				t.Errorf("item = %+v, want %s / %s", it, name, c.want)
			}
			if got := f.detail(t, "C-1").Status; got != c.want {
				t.Fatalf("status = %s, want %s", got, c.want)
			}
			in := f.stdin(t)
			for _, want := range []string{labelPullRequestMergeability, "mergeable=CONFLICTING / mergeStateStatus=DIRTY"} {
				if !strings.Contains(in, want) {
					t.Errorf("J5 input lacks %q", want)
				}
			}
			runs := f.j5Runs(t)
			out := runs[len(runs)-1].Output
			if strings.Contains(out, "conflict_overridden_from") || strings.Contains(out, "j5_output") {
				t.Errorf("the stored J5 output was replaced: %q", out)
			}
			if got := f.queryString(t, `SELECT COUNT(*) FROM occurrence WHERE challenge_id = 1 AND kind = 'verification_not_met'`); got != c.notMet {
				t.Errorf("verification_not_met occurrences = %s, want %s", got, c.notMet)
			}
		})
	}
}

// 過去の置き換えの出力（conflict_overridden_from つきの not_met）は、今までどおり差し戻しの上限に数えない。
func TestRework_PastConflictOverrideIsNotCountedTowardTheLimit(t *testing.T) {
	t.Parallel()
	v, ok := validateJ5Output([]byte(`{"verdict":"not_met","reason":"r","feedback":"f","conflict_overridden_from":"met"}`))
	if !ok || !v.uncounted() {
		t.Fatalf("validateJ5Output = %+v ok %v, want an uncounted not_met", v, ok)
	}
}

// マージ可否の取り直しで PR を差し替えた後に CI が完了していなければ、J5 を起動せず CI を待つ。
func TestVerifyAutoJ5_RefreshedPRWithPendingChecks_WaitsForCI(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	after := prChecks("open", checkDone, checkRunning)
	after.Mergeable, after.MergeableState = boolPtr(true), "clean"
	sc := &seqChecks{nulls: 1, after: after}
	sc.firstChecks = []UpstreamCheck{checkDone}
	in := f.input(f.cycle(t, 300), nil)
	in.Checks, in.MergeableRetries, in.MergeableInterval = sc, 2, time.Millisecond
	res, err := f.s.VerifyAutoJ5(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 || len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedWaitingExternal {
		t.Fatalf("result = %+v, want waiting_external", res)
	}
	if got := f.detail(t, "C-1").Status; got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
}

// BEHIND（コンフリクトではなく base に遅れているだけ）は止めない。
func TestVerifyAutoJ5_BehindPR_IsNotTreatedAsConflict(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	pr := prChecks("open", checkDone)
	pr.Mergeable, pr.MergeableState = boolPtr(true), "behind"
	f.checks.prs["o/r#1"] = pr
	if _, err := f.verify(t, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.detail(t, "C-1").Status; got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if !strings.Contains(f.stdin(t), "mergeable=MERGEABLE / mergeStateStatus=BEHIND") {
		t.Errorf("J5 input lacks the BEHIND mergeability")
	}
	if f.approvalPreview(t, "C-1").MergeabilityUnconfirmed {
		t.Errorf("a known mergeability must not be flagged unconfirmed")
	}
}

// seqChecks は最初の n 回は mergeable=null を返し、その後に after を返す偽の取得。
type seqChecks struct {
	mu    sync.Mutex
	nulls int
	after UpstreamPullRequestChecks
	calls int
	// firstChecks が非 nil なら、mergeable=null を返す間のチェックをこれにする（取り直しでチェックが変わる場合）。
	firstChecks []UpstreamCheck
}

func (c *seqChecks) GetPullRequestChecks(context.Context, string, int) (UpstreamPullRequestChecks, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	pr := c.after
	if c.calls <= c.nulls {
		pr.Mergeable, pr.MergeableState = nil, ""
		if c.firstChecks != nil {
			pr.Checks = c.firstChecks
		}
	}
	return pr, nil
}

// UNKNOWN（計算中）は取り直す。確定した結果がコンフリクトでも、J5 の判定（満たした）のとおりに進む（flywheel#1975）。
func TestVerifyAutoJ5_UnknownMergeabilityIsRetriedAndTheSettledConflictDoesNotOverrideTheVerdict(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	sc := &seqChecks{nulls: 2, after: conflictingPR()}
	in := f.input(f.cycle(t, 300), nil)
	in.Checks, in.MergeableRetries, in.MergeableInterval = sc, 3, time.Millisecond
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if sc.calls != 3 {
		t.Errorf("GetPullRequestChecks calls = %d, want 3 (1 + 2 retries until settled)", sc.calls)
	}
	if got := f.detail(t, "C-1").Status; got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if !strings.Contains(f.stdin(t), "mergeable=CONFLICTING") {
		t.Errorf("J5 input should carry the settled mergeability")
	}
}

// なお不明のまま: 承認待ちへは進め、承認の要約に「マージ可否は未確認」と出す。
func TestVerifyAutoJ5_StillUnknownAfterRetries_AwaitsApprovalAndTheSummaryNotesItIsUnconfirmed(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	sc := &seqChecks{nulls: 100, after: prChecks("open", checkDone)}
	in := f.input(f.cycle(t, 300), nil)
	in.Checks, in.MergeableRetries, in.MergeableInterval = sc, 2, time.Millisecond
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if sc.calls != 3 {
		t.Errorf("calls = %d, want 3", sc.calls)
	}
	if got := f.detail(t, "C-1").Status; got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if !f.approvalPreview(t, "C-1").MergeabilityUnconfirmed {
		t.Errorf("MergeabilityUnconfirmed = false, want true")
	}
	if !strings.Contains(f.stdin(t), "マージ可否は未確認") {
		t.Errorf("J5 input should say the mergeability is unconfirmed")
	}
}
