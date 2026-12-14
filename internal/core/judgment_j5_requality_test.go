package core

// flywheel#1975: 完了の検証（J5）は中身だけを見る。品質ゲートの記録の版が PR の先頭と違っても、J5 を呼ばずに差し戻す置き換え（#1535）はしない。
// ストアに残る過去の置き換えの出力は、今までどおり連続失敗の数えに数えない。
// intakeFixture の PR の head は prChecks の "abc123"。品質ゲートの記録の版が "0ld9999" なら、記録は先頭の版ではない。

import (
	"database/sql"
	"strings"
	"testing"
)

var staleQuality = func() ContractLaunchOutput {
	return qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), true)
}

// 記録の版が先頭と違っても、J5 を呼び、J5 の判定（満たした）のとおりに進む。core は「満たしていない」へ置き換えない。
func TestJ5Requality_StaleRecordStillCallsJ5AndIsNotSentBack(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.j5.j5.result = j5Out("met", nil, nil)
	f.readOnce(t, staleQuality())
	res, err := f.j5.verify(t, &f.cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 {
		t.Fatalf("J5 was invoked %d times, want 1", len(f.j5.j5Inputs))
	}
	if len(res.Items) != 1 || res.Items[0].Outcome != "met" || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("items = %+v, want one succeeded met", res.Items)
	}
	rs := f.j5.j5Runs(t)
	if out := rs[len(rs)-1].Output; strings.Contains(out, `"requality"`) {
		t.Fatalf("the J5 output was replaced:\n%s", out)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
}

// 過去の置き換えの出力（requality の印つき）は、連続失敗の数えを切らない（間に挟まっても、前後の失敗を続けて数える）。
func TestJ5Requality_PastReplacementsDoNotBreakTheFailureStreak(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	ctx := t.Context()
	cid := mustChallengeInternalID(t, f.cid)
	tid := f.count(t, `SELECT id FROM task`)
	version := int(f.count(t, `SELECT version FROM challenge`))
	failing := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultInvalidOutput}}
	past := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded, ReportedTotalCostUSD: float64Ptr(0),
		StructuredOutput: []byte(`{"verdict":"not_met","reason":"r","feedback":"f","requality":{"record_commit":"a","head":"b"}}`)}}
	for _, inv := range []JudgmentInvoker{failing, past, failing} {
		if _, err := f.s.RunJudgment(ctx, RunJudgmentInput{ChallengeID: f.cid, Judgment: JudgmentJ5, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv, TaskID: &tid}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.db.Read(ctx, func(tx *sql.Tx) error {
		hit, err := loadJudgmentLimitHit(ctx, tx, cid, version, JudgmentJ5, 2)
		if err != nil || hit == nil || hit.Count != 2 {
			t.Errorf("loadJudgmentLimitHit = %+v, %v, want count 2", hit, err)
		}
		hit, err = loadTaskJ5FormatLimitHit(ctx, tx, cid, tid, version, 2)
		if err != nil || hit == nil || hit.Count != 2 {
			t.Errorf("loadTaskJ5FormatLimitHit = %+v, %v, want count 2", hit, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// withHead は PR の先頭を sha にし、マージ可否を判定済み（コンフリクトなし）にする。
func withHead(pr UpstreamPullRequestChecks, sha string) UpstreamPullRequestChecks {
	pr.HeadSHA = sha
	known := true
	pr.Mergeable = &known
	return pr
}

// newRequalityFixture は、PR のマージ可否が判定済み（コンフリクトなし）の足場。
func newRequalityFixture(t *testing.T) *reviewFlowFixture {
	t.Helper()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), "abc123")
	return f
}

func ptr[T any](v T) *T { return &v }
