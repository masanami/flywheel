package core

// #1535: PR の先頭が品質ゲートを通らずに動いたとき、完了の検証（J5）を呼ばずに品質ゲートを回し直させ、差し戻しの上限に数えない。
// intakeFixture の PR の head は prChecks の "abc123"。品質ゲートの記録の版が "0ld9999" なら、記録は先頭の版ではない。

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"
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

// 記録の版が先頭と違えば、J5 を呼ばずに not_met で閉じ、課題を進行中へ戻し、上限にも発生にも数えない。
func TestJ5Requality_StaleRecordClosesWithoutCallingJ5AndIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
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
	f := newRequalityFixture(t)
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

// requalityRound は、respond を返したあと、記録は古いままで PR の先頭が head のレビュー待ちを読み、検証する。
func (f *reviewFlowFixture) requalityRound(t *testing.T, head string) {
	t.Helper()
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	f.readOnce(t, staleQuality())
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), head)
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
}

// replaced は、置き換えの run（J5 を呼ばずに書いた not_met）の数。
func (f *reviewFlowFixture) replaced(t *testing.T) int64 {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM run WHERE judgment = 'J5' AND output LIKE '%"requality":{%'`)
}

// 歯止め: 同じ（記録の版・PR の先頭）の組の置き換えがすでにあれば、間に数える not_met が挟まっても、置き換えずに J5 を呼ぶ。
func TestJ5Requality_SamePairAgainCallsJ5EvenWithAJ5RunInBetween(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.agent.ReworkLimit = 9
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	for round, wantJ5 := range []int{1, 2} {
		f.requalityRound(t, "abc123")
		if len(f.j5.j5Inputs) != wantJ5 || f.replaced(t) != 1 {
			t.Fatalf("round %d: J5 inputs = %d (want %d), replaced = %d (want 1)", round, len(f.j5.j5Inputs), wantJ5, f.replaced(t))
		}
	}
	if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'verification_not_met'`); n != 2 {
		t.Fatalf("verification_not_met occurrences = %d, want 2（J5 が返した 2 回は数える）", n)
	}
}

// 対照: 記録の版が同じでも、先頭だけが変われば、もう一度置き換える（組が違う）。同じ先頭がもう一度来れば J5 を呼ぶ。
func TestJ5Requality_OnlyTheHeadChangingReplacesAgain(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.agent.ReworkLimit = 9
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	f.requalityRound(t, "def4567")
	if len(f.j5.j5Inputs) != 0 || f.replaced(t) != 2 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 0 and 2", len(f.j5.j5Inputs), f.replaced(t))
	}
	f.requalityRound(t, "def4567")
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 2 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 2", len(f.j5.j5Inputs), f.replaced(t))
	}
}

// 置き換えの回数の上限: 最後に数えた J5 より後の置き換えが差し戻しの上限に達したら、置き換えずに J5 を呼ぶ。数えた J5 の後は数え直す。
func TestJ5Requality_ReplacementsAreCappedAtTheReworkLimitAndRecountAfterAJ5Run(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.agent.ReworkLimit = 2
	f.readOnce(t, staleQuality()) // 先頭 abc123
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	f.requalityRound(t, "def4567")
	if len(f.j5.j5Inputs) != 0 || f.replaced(t) != 2 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 0 and 2", len(f.j5.j5Inputs), f.replaced(t))
	}
	f.requalityRound(t, "fed8901") // 3 回目: 上限（2）に達しているので J5 を呼ぶ
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 2 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 2", len(f.j5.j5Inputs), f.replaced(t))
	}
	if got := f.status(t, f.cid); got == StatusAwaitingHuman {
		t.Fatalf("status = %s: one counted not_met must not reach the limit of 2", got)
	}
	f.requalityRound(t, "0123abc") // 数えた J5 の後は数え直す
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 3 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 3", len(f.j5.j5Inputs), f.replaced(t))
	}
}

// コンフリクトしている PR は置き換えず、J5 を呼ぶ（コンフリクトによる差し戻しの置き換えが働く。requality の印は付かない）。
func TestJ5Requality_ConflictingPullRequestIsNotReplaced(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.readOnce(t, staleQuality())
	conflicting := false
	pr := withHead(prChecks("open", checkDone), "abc123")
	pr.Mergeable = &conflicting
	f.j5.checks.prs["o/r#1"] = pr
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 0 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 0", len(f.j5.j5Inputs), f.replaced(t))
	}
	_, out := requalityOutputOfLastJ5(t, f)
	if !strings.Contains(out, "conflict_overridden_from") || strings.Contains(out, `"requality"`) {
		t.Fatalf("output = %s, want the conflict override without the requality mark", out)
	}
}

// 作業ログの after に、置き換えの印（検証していない差し戻し）が残る。
func TestJ5Requality_ActivityRecordsTheMark(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND action = '`+string(OpVerifyNotMet)+`' AND after LIKE '%"requality":{"head":"abc123","record_commit":"0ld9999"}%'`); n != 1 {
		t.Fatalf("activities with the requality mark = %d, want 1", n)
	}
}

// 置き換えの run は、判断点の連続失敗の数えに入らず、連続も切らない（課題の単位・タスクの単位の形式不備の数え）。
func TestJ5Requality_ReplacementsDoNotBreakTheFailureStreak(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	ctx := t.Context()
	cid := mustChallengeInternalID(t, f.cid)
	tid := f.count(t, `SELECT id FROM task`)
	version := int(f.count(t, `SELECT version FROM challenge`))
	failing := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultInvalidOutput}}
	out, err := requalityOutput(J5Requality{RecordCommit: "a", Head: "b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, inv := range []JudgmentInvoker{failing, requalityInvoker{output: out}, failing} {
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

// newRequalityFixture は、PR のマージ可否が判定済み（コンフリクトなし）の足場。未判定（mergeable が null）の PR は置き換えない。
func newRequalityFixture(t *testing.T) *reviewFlowFixture {
	t.Helper()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), "abc123")
	return f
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
			f := newRequalityFixture(t)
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
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), "abc123")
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
		t.Fatalf("in_progress tasks = %d, want 1（進行中へ戻す）", n)
	}
	if n := f.count(t, `SELECT verify_not_met_streak FROM task`); n != 0 {
		t.Fatalf("verify_not_met_streak = %d, want 0", n)
	}
	// タスクの単位の作業ログにも、置き換えの印が残る。
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE entity = 'task' AND action = '`+ActivityActionTaskVerify+`' AND after LIKE '%"requality":{"head":"abc123","record_commit":"0ld9999"}%'`); n != 1 {
		t.Fatalf("task_verify activities with the requality mark = %d, want 1", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'verification_not_met'`); n != 0 {
		t.Fatalf("verification_not_met occurrences = %d, want 0", n)
	}
}

// タスクの単位の検証にも歯止めが効く: 同じ組の 2 回目は J5 を呼ぶ（連続の数えに数える）。
func TestJ5Requality_TaskVerificationGuardCallsJ5OnTheSamePair(t *testing.T) {
	t.Parallel()
	f := newIntegrationFixture(t)
	f.setPR(1, reviewPRURL, "open", integBranch)
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), "abc123")
	out := func() ContractLaunchOutput {
		o := intakeOut(integOptsWithLd, append([]ContractArtifact{{Kind: "pr", Ref: reviewPRURL}}, integArtsOK...), nil)
		o.Status.Flow = ptr("quick-build")
		o.Status.Steps = []ContractStep{{Seq: 1, Step: "quality", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:01:00Z", ModelsUsed: []string{}}}
		o.Status.QualityGate = qualityGate("0ld9999", "pass", "pass", 0)
		return o
	}
	f.setVerdict("not_met")
	f.readOnce(t, out())
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	f.readOnce(t, out())
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 1 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 1", len(f.j5.j5Inputs), f.replaced(t))
	}
	if n := f.count(t, `SELECT verify_not_met_streak FROM task`); n != 1 {
		t.Fatalf("verify_not_met_streak = %d, want 1（J5 が返した not_met だけ数える）", n)
	}
}

func ptr[T any](v T) *T { return &v }

// マージ可否が未判定（mergeable が null）の PR は、コンフリクトでないと言い切れないので、置き換えない（J5 の経路に任せる）。
func TestJ5Requality_UnknownMergeabilityIsNotReplaced(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.readOnce(t, staleQuality())
	pr := prChecks("open", checkDone) // Mergeable は nil（未判定）
	f.j5.checks.prs["o/r#1"] = pr
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 0 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 0", len(f.j5.j5Inputs), f.replaced(t))
	}
}

// 古い記録の候補で未判定なら、置き換えるかを決める前に取り直し、判定済み（コンフリクトなし）なら置き換える。
type unknownThenKnownChecks struct {
	calls int
	pr    UpstreamPullRequestChecks
}

func (u *unknownThenKnownChecks) GetPullRequestChecks(context.Context, string, int) (UpstreamPullRequestChecks, error) {
	u.calls++
	pr := u.pr
	if u.calls == 1 {
		pr.Mergeable = nil
	}
	return pr, nil
}

func TestJ5Requality_UnknownMergeabilityIsRefreshedBeforeDeciding(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.readOnce(t, staleQuality())
	checks := &unknownThenKnownChecks{pr: withHead(prChecks("open", checkDone), "abc123")}
	in := f.j5.input(f.cycle(t, 300), &f.cid)
	in.Checks, in.MergeableRetries, in.MergeableInterval = checks, 1, time.Millisecond
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 0 || f.replaced(t) != 1 || checks.calls != 2 {
		t.Fatalf("J5 inputs = %d, replaced = %d, fetches = %d, want 0, 1 and 2", len(f.j5.j5Inputs), f.replaced(t), checks.calls)
	}
}

// 組の比較は前方一致（sameCommit）: 記録の版も先頭も、完全な版と短い版が入れ替わっても同じ組として扱い、2 回目は置き換えない。
func TestJ5Requality_PairsComparedByPrefixNotEquality(t *testing.T) {
	t.Parallel()
	const record = "1234567890abcdef1234567890abcdef12345678"
	const head = "abcdef1234567890abcdef1234567890abcdef12"
	f := newRequalityFixture(t)
	f.agent.ReworkLimit = 9
	f.readOnce(t, qualityOut("quick-build", qualityGate(record, "pass", "pass", 0), true))
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), head)
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if f.replaced(t) != 1 {
		t.Fatalf("replaced = %d, want 1", f.replaced(t))
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	f.readOnce(t, qualityOut("quick-build", qualityGate(record[:7], "pass", "pass", 0), true)) // 記録の版が短い表記
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), head[:7])                 // 先頭も短い表記
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 || f.replaced(t) != 1 {
		t.Fatalf("J5 inputs = %d, replaced = %d, want 1 and 1（同じ組なので置き換えない）", len(f.j5.j5Inputs), f.replaced(t))
	}
}

// 回答済みの保留より後は、置き換えの回数を数え直す（上限に達していても、保留に回答した後はもう一度置き換える）。
func TestJ5Requality_AnsweredHoldRestartsTheReplacementCount(t *testing.T) {
	t.Parallel()
	f := newRequalityFixture(t)
	f.agent.ReworkLimit = 2
	f.readOnce(t, staleQuality())
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	f.requalityRound(t, "def4567")
	if f.replaced(t) != 2 {
		t.Fatalf("replaced = %d, want 2", f.replaced(t))
	}
	cid := mustChallengeInternalID(t, f.cid)
	tid := f.count(t, `SELECT id FROM task`)
	history := func() *requalityHistory {
		var h *requalityHistory
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
			var err error
			h, err = loadRequalityHistory(context.Background(), tx, cid, tid)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	if h := history(); h.SinceCounted != 2 || len(h.Pairs) != 2 {
		t.Fatalf("history = %+v, want 2 since counted and 2 pairs", h)
	}
	time.Sleep(1100 * time.Millisecond) // 保留の回答の時刻が、置き換えの run の開始より後になるように
	f.holdByTheRealPath(t)
	f.answerByTheRealPath(t)
	if h := history(); h.SinceCounted != 0 || len(h.Pairs) != 2 {
		t.Fatalf("history after the answer = %+v, want 0 since counted and the pairs kept", h)
	}
}
