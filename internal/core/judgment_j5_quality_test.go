package core

import (
	"database/sql"
	"strings"
	"testing"
)

// #1520: 完了の検証（J5）の入力の「照合の結果」に、フローの品質ゲートの記録を、検証する版（PR の head）と突き合わせて載せる。
// intakeFixture の PR の head は prChecks の "abc123"。

// qualityOut は、フロー flow（空なら外部の委譲先）の契約の出力。steps に品質ゲートのステップ（quality）があるのは withStep のとき。
func qualityOut(flow string, gate *ContractQualityGate, withStep bool) ContractLaunchOutput {
	out := intakeOut(intakeOptsWithLand, intakeArtsOK, intakeFactsMet)
	if flow != "" {
		out.Status.Flow = &flow
		out.Status.Steps = []ContractStep{{Seq: 1, Step: "implement", Kind: "llm", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:00:00Z", ModelsUsed: []string{}}}
		if withStep {
			out.Status.Steps = append(out.Status.Steps, ContractStep{Seq: 2, Step: "quality", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:01:00Z", ModelsUsed: []string{}})
		}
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

// j5InputAfterRequality は、品質ゲートの記録が古い版のまま検証を 1 回受け（J5 は「満たしていない」を返す）、差し戻しの後にもう一度読んだ記録での、
// 2 回目の検証の J5 の入力。記録が古くても J5 を呼ぶ（flywheel#1975。前は core が J5 を呼ばずに差し戻していた）。
func j5InputAfterRequality(t *testing.T, stale, again ContractLaunchOutput) string {
	t.Helper()
	f := newRequalityFixture(t)
	f.agent.ReworkLimit = 3
	f.readOnce(t, stale)
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 1 {
		t.Fatalf("J5 was invoked %d times on the first stale verification, want 1", len(f.j5.j5Inputs))
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t) // 差し戻し（respond）を返す
	f.readOnce(t, again)
	if _, err := f.j5.verify(t, &f.cid); err != nil {
		t.Fatal(err)
	}
	return f.j5.stdin(t)
}

func TestJ5Input_QualityGateMatchingTheHeadPassed(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", qualityGate("abc123", "pass", "pass", 0), true))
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
	in := j5InputAfterRequality(t, qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), true), qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), true))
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
	in := j5InputAfter(t, qualityOut("quick-build", qualityGate("abc123", "fail", "fail", 2), true))
	for _, want := range []string{"結果: fail", "make gate-pr → fail（終了コード: 2）", "品質ゲートは落ちた"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
}

func TestJ5Input_QualityGateUndeclaredIsNotAPass(t *testing.T) {
	t.Parallel()
	g := &ContractQualityGate{Attempt: 1, Base: "main", CommitSHA: "abc123", Result: "undeclared", Commands: []ContractGateCommand{}}
	in := j5InputAfter(t, qualityOut("quick-build", g, true))
	if !strings.Contains(in, "宣言されていないか走らなかった（undeclared）") || strings.Contains(in, "品質ゲートは通った") {
		t.Errorf("undeclared must not read as passed:\n%s", in)
	}
}

func TestJ5Input_QualityStepWithoutARecordSaysTheGateIsNotRecorded(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", nil, true))
	for _, want := range []string{"結果はまだ記録されていない", "走っていないものとして扱う"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
}

// quality を回さない作りのフロー（省いた・別の名前・まだそこへ進んでいない）は、区画に何も足さない（満たす道を塞がない）。
func TestJ5Input_FlowWithoutAQualityStepAddsNothing(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("quick-build", nil, false))
	if strings.Contains(in, "フローの品質ゲートの記録") || strings.Contains(in, "走っていないものとして扱う") {
		t.Errorf("a flow without the quality step must add nothing:\n%s", in)
	}
}

// 課題の単位の確かめ（上げる依頼）では、タスクの品質ゲートの記録も、上げる依頼の記録も区画に載せない。
func TestChallengeCheck_NoQualityGateSection(t *testing.T) {
	t.Parallel()
	f := newChkFixture(t)
	f.sqlExec(t, `UPDATE contract_run SET quality_gate = '{"attempt":1,"base":"main","checks":[],"commands":[],"commit_sha":"abc123","result":"pass"}'`)
	f.sqlExec(t, `INSERT INTO contract_run_step (contract_run_id, seq, step, kind, attempt, state, started_at, models_used) SELECT id, 1, 'quality', 'command', 1, 'finished', '2026-12-01T00:00:00Z', '[]' FROM contract_run`)
	f.verify(t)
	if in := f.lastInput(t); !strings.Contains(in, j5ChallengeCheckNote) || strings.Contains(in, "フローの品質ゲートの記録") {
		t.Errorf("the challenge-level check must not carry the record:\n%s", in)
	}
}

func TestJ5Input_NonFlowDelegateHasNoQualityGateRecord(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, qualityOut("", nil, false))
	if strings.Contains(in, "フローの品質ゲートの記録") {
		t.Errorf("a non-flow delegate must not get the record:\n%s", in)
	}
}

// 後の状態確認が quality_gate を返さなくても、最後に受けた記録を消さない。新しい記録が来たら置き換える。
func TestJ5Input_QualityGateRecordSurvivesAReadWithoutItAndIsReplacedByANewOne(t *testing.T) {
	t.Parallel()
	in := j5InputAfterRequality(t, qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), true), qualityOut("quick-build", nil, true))
	if !strings.Contains(in, "0ld9999") {
		t.Errorf("the last record was lost:\n%s", in)
	}
	in = j5InputAfter(t,
		qualityOut("quick-build", qualityGate("0ld9999", "pass", "pass", 0), true),
		qualityOut("quick-build", qualityGate("abc123", "pass", "pass", 0), true))
	if strings.Contains(in, "0ld9999") || !strings.Contains(in, "品質ゲートは通った") {
		t.Errorf("the record was not replaced:\n%s", in)
	}
}

func TestFormatQualityGateSection_HeadMissingAndCommitMatching(t *testing.T) {
	t.Parallel()
	rec := &j5QualityRecord{HasStep: true, Gate: qualityGate("abcdef1234567890", "pass", "pass", 0)}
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
	if got := formatQualityGateSection(&j5QualityRecord{HasStep: false}, nil); got != "" {
		t.Errorf("no flow and no gate: %q", got)
	}
}

// 検証するタスクが無い課題（人が検証へ進めた課題など）でも、J5 の入力を作る読みが落ちない。
func TestLoadJ5QualityRecord_NoTaskIsNoRecord(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, requiredSelfReviewJSON)
	err := f.s.db.Read(t.Context(), func(tx *sql.Tx) error {
		rec, err := loadJ5QualityRecord(t.Context(), tx, 1, nil)
		if err != nil || rec != nil {
			t.Errorf("rec = %+v, err = %v, want nil, nil", rec, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// 一致した PR が複数の PR のうちのどれかを、区画に書く。ゲートごとの結果（runner の形）と、コマンドの内訳が無いときの書き方。
func TestFormatQualityGateSection_MatchedPRAndChecks(t *testing.T) {
	t.Parallel()
	g := &ContractQualityGate{Result: "pass", CommitSHA: "abcdef1234567890", Commands: []ContractGateCommand{},
		Checks: []ContractGateCheck{{Name: "lint", Status: "pass"}, {Name: "test", Status: "pass"}}}
	got := formatQualityGateSection(&j5QualityRecord{HasStep: true, Gate: g}, []UpstreamPullRequestChecks{
		{URL: "https://example.test/pr/1", HeadSHA: "1111111"}, {URL: "https://example.test/pr/2", HeadSHA: "abcdef1234567890"}})
	for _, want := range []string{"（https://example.test/pr/2）", "ゲートごとの結果: lint: pass、test: pass"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "コマンドの内訳") {
		t.Errorf("checks present, so no 'no breakdown' note:\n%s", got)
	}
	g.Checks = []ContractGateCheck{}
	if got := formatQualityGateSection(&j5QualityRecord{HasStep: true, Gate: g}, nil); !strings.Contains(got, "コマンドの内訳: この記録には無い") {
		t.Errorf("no breakdown note:\n%s", got)
	}
}
