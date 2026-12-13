package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// 直接の指示での委譲へ渡す入力 KeepSourceIssueOpen（固定の節「取り込み元の Issue」の「閉じない」の行を足すか）と、
// 委譲の指示文を書く判断点（J3）の入力に承認済みの計画の欄 source_issue_scope が載ることの試験
// （docs/features/partial-source-issue-scope.md の節「直接の指示での委譲」）。ストアは実物。各試験の名前に対応する
// 受入基準の識別（AC-<8 桁>）を書く。

// setScopeColumnForTest は課題の列 challenge.source_issue_scope を v にする（nil は NULL）。
func setScopeColumnForTest(t *testing.T, f *delegateFixture, id string, v *string) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		return setChallengeSourceIssueScope(context.Background(), tx, cid, v)
	})
	if err != nil {
		t.Fatalf("set source_issue_scope: %v", err)
	}
}

// launchWithScope は、取り込み元 o/r#7 の課題（タスクは 1 個。childKey が空でなければそのタスクが対応する子）を、課題の列を
// scope にして委譲し、委譲先へ渡した入力を返す。
func launchWithScope(t *testing.T, scope *string, childKey string) DelegateLaunchInput {
	t.Helper()
	f := newDelegateFixture(t)
	f.useSourceOperations(t)
	id := f.newSourceChallenge(t, "scope")
	if childKey != "" {
		f.addSourceChild(t, id, childKey, "open")
		f.pointTasksAt(t, id, childKey, TaskStatusPending)
	}
	setScopeColumnForTest(t, f, id, scope)
	f.mustRun(t, nil)
	got := f.deleg.launched()
	if len(got) != 1 {
		t.Fatalf("launched = %d, want 1", len(got))
	}
	return got[0]
}

// AC-3dbdec6b: 範囲が一部だけ（partial）で、節の番号が課題の取り込み元の番号と同じとき、core は閉じない行を足す入力を渡す。
func TestDelegateKeepOpen_AC3dbdec6b_PartialWithTheChallengesSourceKeepsItOpen(t *testing.T) {
	t.Parallel()
	in := launchWithScope(t, strPtr(SourceIssueScopePartial), "")
	if in.SourceIssueNumber != 7 || !in.KeepSourceIssueOpen {
		t.Errorf("launch = number %d keep_open %v, want number 7 and keep_open true", in.SourceIssueNumber, in.KeepSourceIssueOpen)
	}
}

// AC-8aa8e0de: 範囲が whole・NULL のとき、閉じない行を足す入力を渡さない。
func TestDelegateKeepOpen_AC8aa8e0de_WholeAndNullDoNotKeepItOpen(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scope *string
	}{{"whole", strPtr(SourceIssueScopeWhole)}, {"NULL", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := launchWithScope(t, tc.scope, "")
			if in.SourceIssueNumber != 7 || in.KeepSourceIssueOpen {
				t.Errorf("launch = number %d keep_open %v, want number 7 and keep_open false", in.SourceIssueNumber, in.KeepSourceIssueOpen)
			}
		})
	}
}

// AC-217d4e8d: 節の番号がタスクの取り込み元の子のときは、範囲が partial でも閉じない行を足す入力を渡さない。
func TestDelegateKeepOpen_AC217d4e8d_ChildOfTheTaskDoesNotKeepItOpen(t *testing.T) {
	t.Parallel()
	in := launchWithScope(t, strPtr(SourceIssueScopePartial), srcChildKey)
	if in.SourceIssueNumber != 12 || in.KeepSourceIssueOpen {
		t.Errorf("launch = number %d keep_open %v, want the child's number 12 and keep_open false", in.SourceIssueNumber, in.KeepSourceIssueOpen)
	}
}

// AC-63156acb: J3 の入力の区画「承認済みの計画の構造化した出力」に、計画の欄 source_issue_scope の値が載る。
func TestDelegateKeepOpen_AC63156acb_J3InputCarriesTheApprovedPlansSourceIssueScope(t *testing.T) {
	t.Parallel()
	for _, want := range []string{SourceIssueScopePartial, SourceIssueScopeWhole} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			f := newDelegateFixture(t)
			id := f.newInProgress(t, "t", "P1", briefSpec(func(m map[string]any) { m["source_issue_scope"] = want }))
			f.runDelegation(t, id)
			if len(f.j3Inputs) != 1 {
				t.Fatalf("J3 calls = %d, want 1", len(f.j3Inputs))
			}
			sec, ok := sectionByLabel(f.j3Inputs[0].Sections, "承認済みの計画の構造化した出力")
			if !ok {
				t.Fatalf("J3 input lacks the plan's structured output section:\n%s", sectionsText(f.j3Inputs[0].Sections))
			}
			if !strings.Contains(sec.Content, `"source_issue_scope":"`+want+`"`) {
				t.Errorf("section lacks source_issue_scope %q:\n%s", want, sec.Content)
			}
		})
	}
}
