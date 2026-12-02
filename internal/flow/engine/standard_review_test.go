package engine

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func standardReviewStep(t *testing.T) *workflow.Step {
	t.Helper()
	schema, err := workflow.LoadOutputSchema(filepath.Join(bundledWorkflowDir(t), "schemas", "standard-review-verification.json"))
	if err != nil {
		t.Fatal(err)
	}
	schema.OutcomeEnum = []string{"findings", "clean", "incomplete", "deviation"}
	return &workflow.Step{ID: "verify-review", Kind: "llm", OutputSchema: schema}
}

func cleanStandardReview() standardReview {
	return standardReview{Outcome: "clean", SelfReview: "complete", CodexReview: "off",
		Findings: []reviewFinding{}, ResidualFindings: []reviewResidual{}, Unverified: []string{}, Resolutions: []reviewResolution{}}
}

func reviewJSON(t *testing.T, r standardReview) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func reviewHistory(t *testing.T, r standardReview) *runstate.Unit {
	t.Helper()
	return &runstate.Unit{Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{{
		Step: "peer-review", Status: "finished", Outcome: r.Outcome, Output: reviewJSON(t, r),
	}}}}}
}

func TestStandardReviewKeepsUnresolvedFindingsAndEvidence(t *testing.T) {
	step := standardReviewStep(t)
	old := cleanStandardReview()
	old.Outcome = "findings"
	old.Findings = []reviewFinding{{File: "a.go", Line: 7, Severity: "high", Claim: "condition missing", Evidence: "test A fails", Source: "claude"}}
	old.ResidualFindings = []reviewResidual{{Location: "b.go:2", Severity: "low", Claim: "minor", Reason: "not in scope"}}
	old.Unverified = []string{"integration test unavailable"}
	u := reviewHistory(t, old)
	current := cleanStandardReview()
	// Merely reporting the same item as a residual with weaker severity is
	// not evidence of a fix. Retain the active finding and its actual basis.
	current.ResidualFindings = []reviewResidual{{Location: "a.go:7", Severity: "low", Claim: "condition missing", Reason: "looks fine"}}
	b, outcome, err := reconcileStandardReview(u, step, reviewJSON(t, current))
	if err != nil || outcome != "findings" {
		t.Fatalf("old finding silently cleared: %s, %v", outcome, err)
	}
	var got standardReview
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Findings) != 1 || got.Findings[0] != old.Findings[0] || len(got.ResidualFindings) != 2 ||
		got.ResidualFindings[1] != old.ResidualFindings[0] || len(got.Unverified) != 1 || got.Unverified[0] != old.Unverified[0] {
		t.Fatalf("lost or duplicated evidence: %+v", got)
	}

	pending, err := carriedReview(u, step)
	if err != nil || len(pending) != 3 {
		t.Fatalf("carried items: %+v, %v", pending, err)
	}
	// All decisions are explicitly bound to identities in the actual
	// preceding output and retain rebuttals as residuals.
	current.ResidualFindings = []reviewResidual{}
	current.Resolutions = []reviewResolution{
		{ID: pending[0].ID, Status: "fixed", Evidence: "test A now passes after change to a.go:7"},
		{ID: pending[1].ID, Status: "refuted", Evidence: "b.go:2 is outside the target"},
		{ID: pending[2].ID, Status: "verified", Evidence: "integration command passed"},
	}
	b, outcome, err = reconcileStandardReview(u, step, reviewJSON(t, current))
	if err != nil || outcome != "clean" {
		t.Fatalf("evidence-backed resolutions rejected: %s %v", outcome, err)
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Findings) != 0 || len(got.Unverified) != 0 || len(got.ResidualFindings) != 1 ||
		got.ResidualFindings[0].Claim != "minor" || got.ResidualFindings[0].Reason != "反証: b.go:2 is outside the target" ||
		len(got.Resolutions) != 3 {
		t.Fatalf("resolution result was not retained accurately: %+v", got)
	}
	// A later round reads the latest completed review, not the union of all
	// past outputs that would resurrect already resolved items.
	u.Rounds = append(u.Rounds, &runstate.Round{Steps: []*runstate.StepExecution{{Step: "verify-review", Status: "finished", Outcome: "clean", Output: b}}})
	pending, err = carriedReview(u, step)
	if err != nil || len(pending) != 1 || pending[0].Residual == nil || pending[0].Residual.Claim != "minor" {
		t.Fatalf("old cleared items resurrected: %+v %v", pending, err)
	}
}

func TestStandardReviewRejectsInvalidResolution(t *testing.T) {
	step := standardReviewStep(t)
	old := cleanStandardReview()
	old.Outcome = "findings"
	old.Findings = []reviewFinding{{File: "a.go", Line: 7, Severity: "medium", Claim: "missing result", Evidence: "test fails"}}
	u := reviewHistory(t, old)
	pending, err := carriedReview(u, step)
	if err != nil || len(pending) != 1 {
		t.Fatalf("carried items: %+v, %v", pending, err)
	}
	id := pending[0].ID
	valid := reviewResolution{ID: id, Status: "fixed", Evidence: "test A passes"}
	for _, tc := range []struct {
		name        string
		resolutions []reviewResolution
		conflict    bool
	}{
		{name: "unknown", resolutions: []reviewResolution{{ID: "fabricated", Status: "fixed", Evidence: "test A passes"}}},
		{name: "duplicate", resolutions: []reviewResolution{valid, valid}},
		{name: "blank evidence", resolutions: []reviewResolution{{ID: id, Status: "fixed", Evidence: " \n "}}},
		{name: "wrong status", resolutions: []reviewResolution{{ID: id, Status: "verified", Evidence: "test A passes"}}},
		{name: "still outstanding", resolutions: []reviewResolution{valid}, conflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := cleanStandardReview()
			r.Resolutions = tc.resolutions
			if tc.conflict {
				r.Outcome, r.Findings = "findings", old.Findings
			}
			if _, _, err := reconcileStandardReview(u, step, reviewJSON(t, r)); err == nil {
				t.Fatal("invalid resolution allowed to clear prior review")
			}
		})
	}
}

func TestStandardCodexE2EPassRequiresEvidenceInEveryField(t *testing.T) {
	schema, err := workflow.LoadOutputSchema(filepath.Join(bundledWorkflowDir(t), "schemas", "codex-ticket-e2e-result.json"))
	if err != nil {
		t.Fatal(err)
	}
	schema.OutcomeEnum = []string{"pass", "fail"}
	step := &workflow.Step{OutputSchema: schema}
	for _, tc := range []struct {
		name, outcome    string
		scenarios        []string
		trace, execution string
		wantOK           bool
	}{
		{"valid", "pass", []string{"save"}, "AC ↔ save", "make e2e: save passed", true},
		{"empty scenarios", "pass", []string{}, "AC ↔ save", "save passed", false},
		{"blank scenario", "pass", []string{"save", " \n "}, "AC ↔ save", "save passed", false},
		{"blank trace", "pass", []string{"save"}, " \t ", "save passed", false},
		{"blank execution result", "pass", []string{"save"}, "AC ↔ save", " \n ", false},
		{"fullwidth space", "pass", []string{"　"}, "AC ↔ save", "save passed", false},
		{"failure with no evidence", "fail", []string{}, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			summary := ""
			if tc.outcome == "fail" {
				summary = "cannot start test"
			}
			raw, err := json.Marshal(map[string]any{"outcome": tc.outcome, "failure_summary": summary,
				"scenarios": tc.scenarios, "traceability": tc.trace, "execution_result": tc.execution})
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = validateOutput(step, raw)
			if (err == nil) != tc.wantOK {
				t.Fatalf("E2E output validity = %v, want %v", err, tc.wantOK)
			}
		})
	}
}

func TestStandardReviewOnlyOptsInNewStandardVerification(t *testing.T) {
	step := standardReviewStep(t)
	st := &runstate.State{Workflow: runstate.WorkflowRef{ID: "ticket-codex"}}
	if !usesStandardReview(st, step) {
		t.Fatal("new standard verification not enabled")
	}
	st.Workflow.ID = "ticket-codex-claude-review"
	step.ID = "peer-review"
	if !usesStandardReview(st, step) {
		t.Fatal("new peer review not enabled")
	}
	st.Workflow.ID = "ticket-light-codex"
	if usesStandardReview(st, step) {
		t.Fatal("other workflows unexpectedly use standard reconciliation")
	}
	st.Workflow.ID = "ticket-codex"
	step.Kind = "command"
	if usesStandardReview(st, step) {
		t.Fatal("non-LLM step unexpectedly uses review reconciliation")
	}
	step.Kind = "llm"
	oldSchema, err := workflow.LoadOutputSchema(filepath.Join(bundledWorkflowDir(t), "schemas", "self-review-result.json"))
	if err != nil {
		t.Fatal(err)
	}
	step.OutputSchema = oldSchema
	if usesStandardReview(st, step) {
		t.Fatal("old schema unexpectedly uses the new reconciliation")
	}
}

func TestStandardReviewPreservesSuccessiveDeviationReportsUntilResolved(t *testing.T) {
	step := standardReviewStep(t)
	u := &runstate.Unit{Outputs: map[string]json.RawMessage{}}
	appendReview := func(raw json.RawMessage, outcome string) {
		u.Rounds = append(u.Rounds, &runstate.Round{Steps: []*runstate.StepExecution{{
			Step: "verify-review", Status: "finished", Outcome: outcome, Output: raw,
		}}})
	}
	for i, item := range []string{"first deviation unverified", "second deviation unverified"} {
		// Even before any completed review, an initial and a reopened
		// deviation may have collected observations worth preserving.
		candidate := cleanStandardReview()
		if i == 0 {
			candidate.Unverified = []string{"candidate unverified"}
		}
		u.Outputs["self-review"] = reviewJSON(t, candidate)
		r := cleanStandardReview()
		r.Outcome, r.SelfReview = "deviation", "incomplete"
		r.DeviationReport = "owner decision needed"
		r.Unverified = []string{item}
		raw, outcome, err := reconcileStandardReview(u, step, reviewJSON(t, r))
		if err != nil || outcome != "deviation" {
			t.Fatalf("deviation did not keep the gate: %s %v", outcome, err)
		}
		appendReview(raw, outcome)
	}
	items, err := carriedReview(u, step)
	if err != nil || len(items) != 3 {
		t.Fatalf("deviation history lost observations: %+v %v", items, err)
	}
	r := cleanStandardReview()
	for _, item := range items {
		r.Resolutions = append(r.Resolutions, reviewResolution{ID: item.ID, Status: "verified", Evidence: "all missing test executions observed"})
	}
	raw, outcome, err := reconcileStandardReview(u, step, reviewJSON(t, r))
	if err != nil || outcome != "clean" {
		t.Fatalf("explicit resolution rejected: %s %v", outcome, err)
	}
	appendReview(raw, outcome)
	items, err = carriedReview(u, step)
	if err != nil || len(items) != 0 {
		t.Fatalf("resolved deviation observations resurfaced: %+v %v", items, err)
	}
}
