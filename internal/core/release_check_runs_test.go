package core

import (
	"reflect"
	"strings"
	"testing"
)

// PR #1983 の先頭のコミットに付いていた check run（手で起動した CI の 2 回分。1 回目の e2e-real だけ failure、2 回目は全部 success）。
func pr1983Checks() []UpstreamCheck {
	return []UpstreamCheck{
		{ID: 151251386204, Name: "e2e-real", Status: "completed", Conclusion: "failure"},
		{ID: 151251386410, Name: "go-test", Status: "completed", Conclusion: "success"},
		{ID: 151251386451, Name: "check (ubuntu-latest)", Status: "completed", Conclusion: "success"},
		{ID: 151260304487, Name: "e2e-real", Status: "completed", Conclusion: "success"},
		{ID: 151260304386, Name: "go-test", Status: "completed", Conclusion: "success"},
		{ID: 151260304224, Name: "check (ubuntu-latest)", Status: "completed", Conclusion: "success"},
	}
}

func TestRelease_NoChecksIsNotCountedAsChecksFailed(t *testing.T) {
	t.Parallel()
	for name, checks := range map[string][]UpstreamCheck{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			f := newRelFixture(t)
			f.limit = 1 // 数えられたら即 limit_reached になる
			f.fake.pr.Checks = checks
			item := f.run(t)
			if item.Result == ExecutionResultChecksFailed || item.Result == ExecutionResultLimitReached || item.Result.Counts() || item.ConsecutiveFailures != 0 {
				t.Fatalf("item = %+v, want a result that is not counted", item)
			}
		})
	}
}

func TestRelease_OldFailedRunOfTheSameCheckIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 1
	f.fake.pr.Checks = pr1983Checks()
	item := f.run(t)
	if item.Result == ExecutionResultChecksFailed || item.Result == ExecutionResultLimitReached || item.ConsecutiveFailures != 0 {
		t.Fatalf("item = %+v, want the old failed e2e-real run ignored", item)
	}
}

func TestRelease_FailureOfTheLatestRunIsStillChecksFailed(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 2
	f.fake.pr.Checks = []UpstreamCheck{
		{ID: 10, Name: "e2e-real", Status: "completed", Conclusion: "success"},
		{ID: 20, Name: "e2e-real", Status: "completed", Conclusion: "failure"},
	}
	item := f.run(t)
	if item.Result != ExecutionResultChecksFailed || item.ConsecutiveFailures != 1 {
		t.Fatalf("item = %+v, want checks_failed counted once", item)
	}
}

func TestRelease_LatestRunStillRunningWaitsEvenIfAnOldRunFailed(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 1
	f.fake.pr.Checks = []UpstreamCheck{
		{ID: 10, Name: "e2e-real", Status: "completed", Conclusion: "failure"},
		{ID: 20, Name: "e2e-real", Status: "queued"},
	}
	item := f.run(t)
	if item.Result != ExecutionResultWaitingChecks || item.ConsecutiveFailures != 0 {
		t.Fatalf("item = %+v, want waiting_checks (not counted)", item)
	}
}

func TestRelease_RunWithoutIDKeepsCountingOldFailures(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 2
	f.fake.pr.Checks = []UpstreamCheck{
		{Name: "e2e-real", Status: "completed", Conclusion: "failure"},
		{ID: 20, Name: "e2e-real", Status: "completed", Conclusion: "success"},
	}
	if item := f.run(t); item.Result != ExecutionResultChecksFailed {
		t.Fatalf("item = %+v, want checks_failed (id 0 means the newest cannot be decided)", item)
	}
}

func TestRelease_LegacyStatusFailureIsNotHiddenByASuccessfulCheckRunOfTheSameName(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 2
	f.fake.pr.Checks = []UpstreamCheck{
		{Name: "ci", Status: UpstreamCheckStatusLegacy, Conclusion: "failure"},
		{ID: 20, Name: "ci", Status: "completed", Conclusion: "success"},
	}
	if item := f.run(t); item.Result != ExecutionResultChecksFailed {
		t.Fatalf("item = %+v, want checks_failed", item)
	}
}

func TestLatestCheckRuns_Table(t *testing.T) {
	t.Parallel()
	a1 := UpstreamCheck{ID: 1, Name: "a", Status: "completed", Conclusion: "failure"}
	a2 := UpstreamCheck{ID: 2, Name: "a", Status: "completed", Conclusion: "success"}
	b1 := UpstreamCheck{ID: 3, Name: "b", Status: "completed", Conclusion: "success"}
	legacy := UpstreamCheck{Name: "a", Status: UpstreamCheckStatusLegacy, Conclusion: "failure"}
	noID := UpstreamCheck{Name: "a", Status: "completed", Conclusion: "failure"}
	cases := []struct {
		name string
		in   []UpstreamCheck
		want []UpstreamCheck
	}{
		{"keeps only the largest id per name and keeps the input order", []UpstreamCheck{a2, b1, a1}, []UpstreamCheck{a2, b1}},
		{"keeps legacy statuses", []UpstreamCheck{a1, legacy, a2}, []UpstreamCheck{legacy, a2}},
		{"passes the input through when a check run has no id", []UpstreamCheck{a1, noID, a2}, []UpstreamCheck{a1, noID, a2}},
		{"legacy statuses do not count as check runs without an id", []UpstreamCheck{legacy, a1}, []UpstreamCheck{legacy, a1}},
		{"a single check run stays", []UpstreamCheck{a1}, []UpstreamCheck{a1}},
		{"empty stays empty", nil, []UpstreamCheck{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := latestCheckRuns(c.in)
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("latestCheckRuns() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestChecksAllPassed_IgnoresAnOldFailedRunOfTheSameName(t *testing.T) {
	t.Parallel()
	if !ChecksAllPassed(pr1983Checks()) {
		t.Error("ChecksAllPassed(PR #1983's checks) = false, want true")
	}
	if ChecksAllPassed(nil) {
		t.Error("ChecksAllPassed(nil) = true, want false (nothing was looked at)")
	}
	if ChecksAllPassed([]UpstreamCheck{{ID: 1, Name: "a", Status: "completed", Conclusion: "success"}, {ID: 2, Name: "a", Status: "completed", Conclusion: "failure"}}) {
		t.Error("ChecksAllPassed(latest run failed) = true, want false")
	}
}

func TestSummarizeChecks_PR1983(t *testing.T) {
	t.Parallel()
	if failed, pending := summarizeChecks(pr1983Checks()); failed || pending {
		t.Errorf("summarizeChecks() = failed %v pending %v, want neither", failed, pending)
	}
}

func TestFailedChecksDetail(t *testing.T) {
	t.Parallel()
	if got := failedChecksDetail([]UpstreamCheck{{Name: "ok", Status: "completed", Conclusion: "success"}}); got != "" {
		t.Errorf("no failure: detail = %q, want empty", got)
	}
	got := failedChecksDetail([]UpstreamCheck{
		{Name: "e2e-real", Status: "completed", Conclusion: "failure"},
		{Name: "ok", Status: "completed", Conclusion: "success"},
		{Name: "", Status: "completed", Conclusion: "cancelled"},
		{Name: "ci", Status: UpstreamCheckStatusLegacy, Conclusion: "error"},
	})
	if want := "failed checks: e2e-real (failure), (no name) (cancelled), ci (error)"; got != want {
		t.Errorf("detail = %q, want %q", got, want)
	}
	var many []UpstreamCheck
	for i := 0; i < 13; i++ {
		many = append(many, UpstreamCheck{Name: "c" + string(rune('a'+i)), Status: "completed", Conclusion: "failure"})
	}
	got = failedChecksDetail(many)
	if !strings.HasSuffix(got, ", and 3 more") || strings.Count(got, "(failure)") != maxFailedChecksInDetail {
		t.Errorf("detail = %q, want the first %d names and 'and 3 more'", got, maxFailedChecksInDetail)
	}
}

func TestRelease_ChecksFailedAttemptRecordsTheFailedCheckNames(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 3
	f.fake.pr.Checks = []UpstreamCheck{{ID: 1, Name: "e2e-real", Status: "completed", Conclusion: "failure"}}
	f.run(t)
	at := f.attempts(t)
	if len(at) != 1 || at[0].Detail != "failed checks: e2e-real (failure)" {
		t.Fatalf("attempts = %+v, want the failed check name in the detail", at)
	}
}

// 軽い範囲の CI が付ける、同じ名前の skipped の check run（何も確かめていない）は、前のフルの CI の結論（failure・success）を置き換えない。
func TestRelease_NewerSkippedRunDoesNotHideAnOlderFailure(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 2
	f.fake.pr.Checks = []UpstreamCheck{
		{ID: 10, Name: "go-test", Status: "completed", Conclusion: "failure"},
		{ID: 20, Name: "go-test", Status: "completed", Conclusion: "skipped"},
		{ID: 21, Name: "lint", Status: "completed", Conclusion: "success"},
	}
	item := f.run(t)
	if item.Result != ExecutionResultChecksFailed || item.ConsecutiveFailures != 1 {
		t.Fatalf("item = %+v, want checks_failed (the skipped run must not hide the failure)", item)
	}
	at := f.attempts(t)
	if at[0].Detail != "failed checks: go-test (failure)" {
		t.Errorf("detail = %q", at[0].Detail)
	}
}

func TestLatestCheckRuns_SkippedOrNeutralRunsDoNotReplaceAnEarlierConclusion(t *testing.T) {
	t.Parallel()
	fail := UpstreamCheck{ID: 1, Name: "go-test", Status: "completed", Conclusion: "failure"}
	ok := UpstreamCheck{ID: 2, Name: "go-test", Status: "completed", Conclusion: "success"}
	skipped := UpstreamCheck{ID: 3, Name: "go-test", Status: "completed", Conclusion: "skipped"}
	neutral := UpstreamCheck{ID: 4, Name: "go-test", Status: "completed", Conclusion: "neutral"}
	queued := UpstreamCheck{ID: 5, Name: "go-test", Status: "queued"}
	cancelled := UpstreamCheck{ID: 6, Name: "go-test", Status: "completed", Conclusion: "cancelled"}
	other := UpstreamCheck{ID: 9, Name: "other", Status: "completed", Conclusion: "skipped"}
	cases := []struct {
		name string
		in   []UpstreamCheck
		want []UpstreamCheck
	}{
		{"newer skipped keeps the earlier failure", []UpstreamCheck{fail, skipped}, []UpstreamCheck{fail}},
		{"newer neutral keeps the earlier success", []UpstreamCheck{ok, neutral}, []UpstreamCheck{ok}},
		{"skipped then neutral keeps the newest decisive run", []UpstreamCheck{fail, ok, skipped, neutral}, []UpstreamCheck{ok}},
		{"a newer queued run still wins (wait)", []UpstreamCheck{fail, skipped, queued}, []UpstreamCheck{queued}},
		{"a newer cancelled run still wins (fail)", []UpstreamCheck{ok, skipped, cancelled}, []UpstreamCheck{cancelled}},
		{"a name with only skipped runs keeps its newest one", []UpstreamCheck{other, {ID: 8, Name: "other", Status: "completed", Conclusion: "skipped"}}, []UpstreamCheck{other}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := latestCheckRuns(c.in); !reflect.DeepEqual(got, c.want) {
				t.Errorf("latestCheckRuns() = %+v, want %+v", got, c.want)
			}
		})
	}
	if ChecksAllPassed([]UpstreamCheck{fail, skipped}) {
		t.Error("ChecksAllPassed(older failure, newer skipped) = true, want false")
	}
	if !ChecksAllPassed([]UpstreamCheck{fail, ok, skipped}) {
		t.Error("ChecksAllPassed(failure, success, skipped) = false, want true (latest decisive run passed)")
	}
}
