package core

import (
	"database/sql"
	"strings"
	"testing"
)

// #1520: 完了の検証（J5）の入力の「照合の結果」に、フローの品質ゲートの記録を、検証する版（PR の head）と照らして載せる。
// intakeFixture の PR の head は prChecks の "abc123"。

func qualityOut(flow string, gate *ContractQualityGate) ContractLaunchOutput {
	out := intakeOut(intakeOptsWithLand, intakeArtsOK, intakeFactsMet)
	if flow != "" {
		out.Status.Flow = &flow
	}
	out.Status.QualityGate = gate
	return out
}

func qualityGate(sha, result, status string, exit int) *ContractQualityGate {
	return &ContractQualityGate{Attempt: 2, Base: "main", CommitSHA: sha, Result: result,
		Commands: []ContractGateCommand{{Argv: []string{"make", "gate-pr"}, ExitCode: &exit, Status: status}}}
}

func j5InputAfter(t *testing.T, outs ...ContractLaunchOutput) string {
	t.Helper()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	for _, o := range outs {
		f.setStatus(t, StatusInProgress) // 前の読みで検証中へ進んでいても、次の読みを受けられる状態へ戻す
		f.readOnce(t, o)
	}
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	return f.j5.stdin(t)
}

func TestJ5Input_QualityGateMatchingTheHeadPassed(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", qualityGate("abc123", "pass", "pass", 0)))
	for _, want := range []string{"フローの品質ゲートの記録", "結果: pass", "abc123", "make gate-pr → pass（終了コード: 0）", "head と一致する", "品質ゲートは通った"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	// 「照合の結果」の区画の中にある。
	rec := in[strings.Index(in, "## 照合の結果\n"):]
	rec = rec[:strings.Index(rec[3:], "\n## ")+3]
	if !strings.Contains(rec, "フローの品質ゲートの記録") {
		t.Errorf("the record is not in the 照合の結果 section:\n%s", rec)
	}
}

func TestJ5Input_QualityGateOfAnotherCommitIsNotEvidenceForTheHead(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0)))
	for _, want := range []string{"0ld9999", "head（abc123）と一致しない", "走っていないものとして扱う"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "品質ゲートは通った") {
		t.Errorf("a record of another commit must not read as passed:\n%s", in)
	}
}

func TestJ5Input_QualityGateFailedOnTheHeadIsShown(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", qualityGate("abc123", "fail", "fail", 2)))
	for _, want := range []string{"結果: fail", "make gate-pr → fail（終了コード: 2）", "品質ゲートは落ちた"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
}

func TestJ5Input_QualityGateUndeclaredIsNotAPass(t *testing.T) {
	t.Parallel()
	g := &ContractQualityGate{Attempt: 1, Base: "main", CommitSHA: "abc123", Result: "undeclared", Commands: []ContractGateCommand{}}
	in := j5InputAfter(t, qualityOut("quick-build", g))
	if !strings.Contains(in, "宣言されていないか走らなかった（undeclared）") || strings.Contains(in, "品質ゲートは通った") {
		t.Errorf("undeclared must not read as passed:\n%s", in)
	}
}

func TestJ5Input_FlowWithoutAQualityRecordSaysTheGateIsNotRecorded(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", nil))
	if !strings.Contains(in, "品質ゲートのステップ（quality）の結果は、まだ記録されていない") {
		t.Errorf("input lacks the not-recorded note:\n%s", in)
	}
}

func TestJ5Input_NonFlowDelegateHasNoQualityGateRecord(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("", nil))
	if strings.Contains(in, "フローの品質ゲートの記録") {
		t.Errorf("a non-flow delegate must not get the record:\n%s", in)
	}
}

// 後の状態確認が quality_gate を返さなくても、最後に受けた記録を消さない。新しい記録が来たら置き換える。
func TestJ5Input_QualityGateRecordSurvivesAReadWithoutItAndIsReplacedByANewOne(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t,
		qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0)),
		qualityOut("quick-build", nil))
	if !strings.Contains(in, "0ld9999") {
		t.Errorf("the last record was lost:\n%s", in)
	}
	in = j5InputAfter(t,
		qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0)),
		qualityOut("quick-build", qualityGate("abc123", "pass", "pass", 0)))
	if strings.Contains(in, "0ld9999") || !strings.Contains(in, "品質ゲートは通った") {
		t.Errorf("the record was not replaced:\n%s", in)
	}
}

func TestFormatQualityGateSection_HeadMissingAndCommitMatching(t *testing.T) {
	t.Parallel()
	rec := &j5QualityRecord{Flow: "f", Gate: qualityGate("abcdef1234567890", "pass", "pass", 0)}
	if got := formatQualityGateSection(rec, nil); !strings.Contains(got, "確かめられない") {
		t.Errorf("no PR: %s", got)
	}
	// 7 桁以上の前方一致は同じ版。6 桁以下は同じとみなさない。
	if got := formatQualityGateSection(rec, []UpstreamPullRequestChecks{{HeadSHA: "ABCDEF1"}}); !strings.Contains(got, "品質ゲートは通った") {
		t.Errorf("prefix: %s", got)
	}
	if got := formatQualityGateSection(rec, []UpstreamPullRequestChecks{{HeadSHA: "abcdef"}}); !strings.Contains(got, "一致しない") {
		t.Errorf("short prefix: %s", got)
	}
	if got := formatQualityGateSection(nil, nil); got != "" {
		t.Errorf("nil record: %q", got)
	}
	if got := formatQualityGateSection(&j5QualityRecord{}, nil); got != "" {
		t.Errorf("no flow and no gate: %q", got)
	}
}

// 検証するタスクが無い課題（人が検証へ進めた課題など）でも、J5 の入力を作る読みが落ちない。
func TestLoadJ5QualityRecord_NoTaskIsNoRecord(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	err := f.s.db.Read(t.Context(), func(tx *sql.Tx) error {
		rec, err := loadJ5QualityRecord(t.Context(), tx, 1, nil, false)
		if err != nil || rec != nil {
			t.Errorf("rec = %+v, err = %v, want nil, nil", rec, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
