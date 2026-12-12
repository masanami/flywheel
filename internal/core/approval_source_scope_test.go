package core

import (
	"context"
	"testing"
)

// 計画の承認の要約（PrepareApproval）が、計画の欄 source_issue_scope の値と、課題に取り込み元の対応があるかを返す
// （docs/features/partial-source-issue-scope.md 「承認の画面での見せ方」。画面の出し分けの元）。

func prepareScopePreview(t *testing.T, s *Store, id string) *ApprovalPreview {
	t.Helper()
	p, err := s.PrepareApproval(context.Background(), id)
	if err != nil {
		t.Fatalf("PrepareApproval: %v", err)
	}
	if p.Kind != ApprovalKindPlan {
		t.Fatalf("kind = %s, want plan", p.Kind)
	}
	return p
}

func TestPrepareApproval_CarriesThePlanSourceIssueScopeForAChallengeWithASource(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scope func(m map[string]any)
		want  string // "" は nil
	}{
		{"partial", withScope("partial", false), "partial"},
		{"whole", withScope("whole", false), "whole"},
		{"null", withScope(nil, false), ""},
		{"省略", withScope(nil, true), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newScopeFix(t, tc.scope)
			p := prepareScopePreview(t, f.s, f.ch.ID)
			if !p.HasSourceBinding {
				t.Errorf("HasSourceBinding = false, want true for a challenge bound to an upstream issue")
			}
			wantScope(t, p.PlanSourceIssueScope, tc.want)
		})
	}
}

func TestPrepareApproval_ChallengeWithoutASourceHasNoSourceBinding(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "no source", "P1")
	res, err := f.run(t, succeededInvoker(j2OutputFor(false, withScope("partial", false))), idPtr(ch.ID))
	if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
		t.Fatalf("plan: %v %+v", err, res)
	}
	p := prepareScopePreview(t, f.s, ch.ID)
	if p.HasSourceBinding {
		t.Errorf("HasSourceBinding = true, want false for a challenge without a source binding")
	}
}
