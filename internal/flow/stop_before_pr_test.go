package flow

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// withModel は偽の claude の応答に、使ったモデル（modelUsage）を足す。
func withModel(response, model string) string {
	return strings.TrimSuffix(response, "}") + fmt.Sprintf(`,"modelUsage":{%q:{}}}`, model)
}

func stepNames(d contractDoc) []string {
	var out []string
	if d.Steps != nil {
		for _, s := range *d.Steps {
			out = append(out, s.Step)
		}
	}
	return out
}

// システムの ticket を指定つきで始める（統合ブランチは使わない）と、定義で先にある integration は通らず、
// commit の後の sync に入ろうとした所で、そのステップを始めずに succeeded で終わる。そこまでのステップの記録は残る。
// 受入基準 AC-7f3803a3・AC-aecd12a7・AC-2b0655ea。
func TestStopBeforePullRequestEndsTicketBeforeSync(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.respond(1, withModel(claudeStructured(map[string]any{"outcome": "ok", "e2e_target": "no", "e2e_reason": "internal only", "branch": f.branch, "critical_design": ""}, 0.3), "model-analyze"))
	f.respond(2, withModel(claudeStructured(implementPass, 4.0), "model-implement"))
	d, errOut, code := f.startWith(StartOptions{PermissionMode: "auto", DelegatedRun: "R-start", StopBeforePullRequest: true}, "uses_integration=false")
	if code != ExitOK || d.RunID == nil || *d.RunID == "" {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	id := *d.RunID
	got := f.waitState(id, "succeeded")
	f.waitRunnerExit(id)

	st := f.load(id)
	if st.Status != "succeeded" || st.Reason != engine.ReasonStoppedBeforePullRequest {
		t.Errorf("runstate = %s (%s), want succeeded (%s)", st.Status, st.Reason, engine.ReasonStoppedBeforePullRequest)
	}
	if got.RequestedAction != nil {
		t.Errorf("requested_action = %+v, want none", got.RequestedAction)
	}
	want := []string{"resolve", "integration-route", "analyze", "workspace", "implement", "self-review", "commit"}
	if names := stepNames(got); !slices.Equal(names, want) {
		t.Fatalf("steps = %v, want %v", names, want)
	}
	byName := map[string]contractStep{}
	for _, s := range *got.Steps {
		if s.Kind == "pull-request" {
			t.Errorf("a pull-request step is in the steps: %+v", s)
		}
		if s.StartedAt == "" || s.EndedAt == nil {
			t.Errorf("step %s has no times: started %q ended %v", s.Step, s.StartedAt, s.EndedAt)
		}
		byName[s.Step] = s
	}
	for name, w := range map[string]struct {
		cost  float64
		model string
	}{"analyze": {0.3, "model-analyze"}, "implement": {4.0, "model-implement"}} {
		s := byName[name]
		if s.CostUSD == nil || *s.CostUSD != w.cost || !slices.Equal(s.ModelsUsed, []string{w.model}) {
			t.Errorf("step %s: cost %v models %v, want %v [%s]", name, s.CostUSD, s.ModelsUsed, w.cost, w.model)
		}
	}
	// PR のステップを始めていないので、作業ブランチは push されず、PR も作られない。
	if heads := git(t, f.repo, "ls-remote", "--heads", f.origin, f.branch); heads != "" {
		t.Errorf("the branch was pushed: %s", heads)
	}
	if calls, _ := os.ReadFile(filepath.Join(f.ghDir, "calls")); strings.Contains(string(calls), "pr\tcreate\t") {
		t.Errorf("gh pr create was called:\n%s", calls)
	}
}

// 指定の無い実行は、pull-request のステップ（sync・publish）に入って回り、レビュー待ちになる。受入基準 AC-e93fd611。
func TestWithoutStopBeforePullRequestTicketEntersPullRequestSteps(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	d := f.status(id)
	kinds := map[string]string{}
	for _, s := range *d.Steps {
		kinds[s.Step] = s.Kind
	}
	for _, name := range []string{"sync", "publish"} {
		if kinds[name] != "pull-request" {
			t.Errorf("step %s (kind %q) was not entered: %v", name, kinds[name], stepNames(d))
		}
	}
}

// 費用の上限を定義（ticket は 40）より小さい額に絞って渡すと、その実行の上限になり、claude へ付ける額もその残りに収まる。
func TestStartWithABudgetCapNarrowsTheRunBudget(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	d, errOut, code := f.startWith(StartOptions{PermissionMode: "auto", DelegatedRun: "R-start", StopBeforePullRequest: true, BudgetCapUSD: 10})
	if code != ExitOK || d.RunID == nil || *d.RunID == "" {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	id := *d.RunID
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	st := f.load(id)
	if st.Limits["budget_usd"] != 10 || st.Units[0].Budget.LimitUSD != 10 {
		t.Errorf("limits = %v, unit budget = %+v, want 10", st.Limits, st.Units[0].Budget)
	}
	// 2 回目（implement。ステップの上限 15）は、残り 10 - 0.3 を超えない。
	argv, err := os.ReadFile(filepath.Join(f.fdir, "calls", "2.argv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argv), "--max-budget-usd\n9.7\n") {
		t.Errorf("implement was not launched with the remaining 9.7:\n%s", argv)
	}
}

// 指定が無ければ定義の値のまま。定義と同じ額は受ける。
func TestStartBudgetCapAtOrWithoutTheDefinitionValue(t *testing.T) {
	t.Parallel()
	for name, limit := range map[string]float64{"without a cap": 0, "equal to the definition": 40} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			d, errOut, code := f.startWith(StartOptions{PermissionMode: "auto", DelegatedRun: "R-start", StopBeforePullRequest: true, BudgetCapUSD: limit})
			if code != ExitOK || d.RunID == nil || *d.RunID == "" {
				t.Fatalf("start exit %d\n%s", code, errOut)
			}
			f.waitState(*d.RunID, "succeeded")
			f.waitRunnerExit(*d.RunID)
			if got := f.load(*d.RunID).Limits["budget_usd"]; got != 40 {
				t.Errorf("budget_usd = %v, want 40", got)
			}
		})
	}
}

// 定義より大きい額・負の額・BudgetUSD との併用は受けず、実行を作らない。
func TestStartRejectsABudgetCapThatDoesNotNarrow(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		o    StartOptions
		want string
	}{
		"larger than the definition": {StartOptions{BudgetCapUSD: 40.5}, "is larger than the definition's limits.budget_usd 40"},
		"negative":                   {StartOptions{BudgetCapUSD: -1}, "must be a positive amount"},
		"not a number":               {StartOptions{BudgetCapUSD: math.NaN()}, "must be a positive amount"},
		"with BudgetUSD":             {StartOptions{BudgetCapUSD: 5, BudgetUSD: 5}, "cannot be given together"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			tc.o.PermissionMode, tc.o.DelegatedRun = "auto", "R-start"
			d, errOut, code := f.startWith(tc.o)
			if code != ExitOK || d.State != "failed" || d.RunID != nil {
				t.Fatalf("exit %d doc %+v\n%s", code, d, errOut)
			}
			if !strings.Contains(d.Summary, tc.want) {
				t.Errorf("summary = %q, want it to contain %q", d.Summary, tc.want)
			}
			if entries, _ := os.ReadDir(runsDir(f.ws)); len(entries) != 0 {
				t.Errorf("a run was created: %v", entries)
			}
		})
	}
}

// 定義に limits.budget_usd が無いフローは、絞る元が無いので上限を受けない。
func TestRunBudgetCapNeedsADefinitionBudget(t *testing.T) {
	t.Parallel()
	_, err := runBudget(&workflow.Workflow{ID: "no-budget"}, StartOptions{BudgetCapUSD: 1})
	if err == nil || !strings.Contains(err.Error(), "has no limits.budget_usd") {
		t.Errorf("err = %v", err)
	}
}
