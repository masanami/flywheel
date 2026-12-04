package core

// #1535: PR の先頭が品質ゲートを通らずに動いたとき、完了の検証（J5）を呼ばずに品質ゲートを回し直させ、差し戻しの上限に数えない。
// intakeFixture の PR の head は prChecks の "abc123"。品質ゲートの記録の版が "0ld9999" なら、記録は先頭の版ではない。

import (
	"reflect"
	"strings"
	"testing"
)

var (
	staleQuality = func() ContractLaunchOutput {
		return qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), true)
	}
	freshQuality = func() ContractLaunchOutput {
		return qualityOut("quick-build", qualityGate("abc123", "pass", "pass", 0), true)
	}
)

// requalityOutputOfLastJ5 は、最後の J5 の run の結果と出力。
func requalityOutputOfLastJ5(t *testing.T, f *reviewFlowFixture) (result, output string) {
	t.Helper()
	rs := f.j5.j5Runs(t)
	if len(rs) == 0 {
		t.Fatal("no J5 run")
	}
	r := rs[len(rs)-1]
	return string(r.Result), r.Output
}

// 記録の版が先頭と違えば、J5 を呼ばずに not_met で閉じ、課題を着手中へ戻し、上限にも発生にも数えない。
func TestJ5Requality_StaleRecordClosesWithoutCallingJ5AndIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	f.agent.ReworkLimit = 1 // 数えるなら、1 回で上限の保留になる
	f.readOnce(t, staleQuality())
	res, err := f.j5.verify(t, &f.cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 0 {
		t.Fatalf("J5 was invoked %d times, want 0", len(f.j5.j5Inputs))
	}
	if len(res.Items) != 1 || res.Items[0].Outcome != "not_met" || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("items = %+v, want one succeeded not_met", res.Items)
	}
	result, out := requalityOutputOfLastJ5(t, f)
	for _, want := range []string{`"requality"`, `"record_commit":"0ld9999"`, `"head":"abc123"`, "品質ゲートを回し直す"} {
		if result != "succeeded" || !strings.Contains(out, want) {
			t.Errorf("result %q, output lacks %q:\n%s", result, want, out)
		}
	}
	if got := f.status(t, f.cid); got != StatusInProgress {
		t.Fatalf("status = %s, want in_progress", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'verification_not_met'`); n != 0 {
		t.Fatalf("verification_not_met occurrences = %d, want 0", n)
	}
	if n := f.count(t, `SELECT COALESCE(SUM(cost_usd), 0) FROM run WHERE judgment = 'J5'`); n != 0 {
		t.Fatalf("J5 cost = %d, want 0", n)
	}
	// 上限が 1 でも保留にならず、同じ run へ respond（差し戻しの指摘つき）を返す。
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	if got := f.status(t, f.cid); got == StatusAwaitingHuman {
		t.Fatalf("status = %s: the requality send-back was counted toward the rework limit", got)
	}
	r := f.lastResume(t)
	if !reflect.DeepEqual(r[:6], []string{"tool", "resume", "ext-1", "--choice", "respond", "--note"}) {
		t.Fatalf("resume = %v", r)
	}
	for _, want := range []string{"abc123", "0ld9999", "品質ゲート"} {
		if !strings.Contains(f.lastNote(t), want) {
			t.Errorf("note lacks %q: %s", want, f.lastNote(t))
		}
	}
}

// 品質ゲートが回って記録が先頭の版になれば、J5 を呼び、その not_met は数える。
func TestJ5Requality_AfterTheGateRanOnTheHeadJ5IsCalledAndCounts(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	f.agent.ReworkLimit = 5
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	f.readOnce(t, freshQuality()) // respond → head-check → quality → publish → ci → review
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 || !strings.Contains(f.j5.stdin(t), "品質ゲートは通った") {
		t.Fatalf("J5 inputs = %d, want one with the passed record", len(f.j5.j5Inputs))
	}
	if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'verification_not_met'`); n != 1 {
		t.Fatalf("verification_not_met occurrences = %d, want 1（J5 が返した not_met は数える）", n)
	}
}

// 歯止め: 置き換えのあと、記録も先頭も変わらないまま戻ってきたら、置き換えずに J5 を呼ぶ（数える）。
func TestJ5Requality_SameRecordAndHeadAgainCallsJ5(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	f.agent.ReworkLimit = 5
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 {
		t.Fatalf("J5 inputs = %d, want 1", len(f.j5.j5Inputs))
	}
	if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'verification_not_met'`); n != 1 {
		t.Fatalf("verification_not_met occurrences = %d, want 1", n)
	}
	// 先頭がさらに動けば（記録の版は同じでも先頭が違えば）、もう一度置き換える。
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	f.readOnce(t, staleQuality())
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), "def4567")
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 {
		t.Fatalf("J5 inputs = %d, want still 1（先頭が動いたので置き換える）", len(f.j5.j5Inputs))
	}
}

func withHead(pr UpstreamPullRequestChecks, sha string) UpstreamPullRequestChecks {
	pr.HeadSHA = sha
	return pr
}

// 品質ゲートのステップを持たない実行（記録だけがある）・記録が無い実行は、置き換えない。
func TestJ5Requality_OnlyRunsWithAQualityStepAndARecordAreReplaced(t *testing.T) {
	t.Parallel()
	for name, out := range map[string]ContractLaunchOutput{
		"record without the quality step": qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), false),
		"step without a record":           qualityOut("quick-build", nil, true),
		"not a flow":                      qualityOut("", nil, false),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newIntakeFixture(t, requiredSelfReviewJSON)
			f.readOnce(t, out)
			if _, err := f.j5.verify(t, &f.cid); err != nil {
				t.Fatal(err)
			}
			if len(f.j5.j5Inputs) != 1 {
				t.Fatalf("J5 inputs = %d, want 1", len(f.j5.j5Inputs))
			}
		})
	}
}

func TestStaleQualityHead(t *testing.T) {
	t.Parallel()
	rec := &j5QualityRecord{HasStep: true, Gate: qualityGate("abcdef1234567890", "pass", "pass", 0)}
	open := func(sha string) UpstreamPullRequestChecks {
		return UpstreamPullRequestChecks{State: "open", HeadSHA: sha}
	}
	cases := []struct {
		name  string
		rec   *j5QualityRecord
		prs   []UpstreamPullRequestChecks
		stale bool
	}{
		{"another commit", rec, []UpstreamPullRequestChecks{open("1111111")}, true},
		{"same commit", rec, []UpstreamPullRequestChecks{open("abcdef1234567890")}, false},
		{"prefix of the same commit", rec, []UpstreamPullRequestChecks{open("abcdef1")}, false},
		{"no pull request", rec, nil, false},
		{"head not read", rec, []UpstreamPullRequestChecks{open("")}, false},
		{"merged pull request only", rec, []UpstreamPullRequestChecks{{State: "merged", HeadSHA: "1111111"}}, false},
		{"two open heads", rec, []UpstreamPullRequestChecks{open("1111111"), open("2222222")}, false},
		{"no step", &j5QualityRecord{Gate: rec.Gate}, []UpstreamPullRequestChecks{open("1111111")}, false},
		{"no record", &j5QualityRecord{HasStep: true}, []UpstreamPullRequestChecks{open("1111111")}, false},
		{"nil", nil, []UpstreamPullRequestChecks{open("1111111")}, false},
	}
	for _, c := range cases {
		q, ok := staleQualityHead(c.rec, c.prs)
		if ok != c.stale || (ok && (q.RecordCommit != "abcdef1234567890" || q.Head == "")) {
			t.Errorf("%s: stale = %v (%+v), want %v", c.name, ok, q, c.stale)
		}
	}
}

// 統合先を使う課題のタスクの検証も、置き換え（J5 を呼ばない）で、連続の「満たしていない」の数えと発生に数えない。
func TestJ5Requality_TaskVerificationIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newIntegrationFixture(t)
	f.setPR(1, reviewPRURL, "open", integBranch) // 統合先（作業ブランチ）宛ての PR
	out := intakeOut(integOptsWithLd, append([]ContractArtifact{{Kind: "pr", Ref: reviewPRURL}}, integArtsOK...), nil)
	out.Status.Flow = ptr("quick-build")
	out.Status.Steps = []ContractStep{{Seq: 1, Step: "quality", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:01:00Z", ModelsUsed: []string{}}}
	out.Status.QualityGate = qualityGate("0ld9999", "pass", "pass", 0)
	f.readOnce(t, out)
	f.setVerdict("not_met")
	res, err := f.verifyTasks(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || len(f.j5.j5Inputs) != 0 {
		t.Fatalf("items = %+v, J5 inputs = %d, want one item and no J5 call", res.Items, len(f.j5.j5Inputs))
	}
	if n := f.count(t, `SELECT COUNT(*) FROM task WHERE status = 'in_progress'`); n != 1 {
		t.Fatalf("in_progress tasks = %d, want 1（着手中へ戻す）", n)
	}
	if n := f.count(t, `SELECT verify_not_met_streak FROM task`); n != 0 {
		t.Fatalf("verify_not_met_streak = %d, want 0", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'verification_not_met'`); n != 0 {
		t.Fatalf("verification_not_met occurrences = %d, want 0", n)
	}
}

func ptr[T any](v T) *T { return &v }
