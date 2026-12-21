package core

import (
	"strings"
	"testing"
)

// このファイルは、課題の詳細の下書きづくりの記録（問いにしなかった点と 2 人目の批評をした AI）を確かめる。
// facts の spec_unasked の形（キーを辞書順に書いた JSON の配列の文字列）と、ステップの名前・結果は、
// internal/flow の spec-draft.yaml・spec-draft-codex.yaml が実際に出すものに合わせてある。

const srUnasked = `[{"kind":"writing","note":"表記を揃える","point":"用語のゆれ","section":"背景"},` +
	`{"kind":"implementation","note":"","point":"並びの順","section":"画面"},` +
	`{"kind":"minor","note":"任意","point":"句読点","section":"全体"}]`

func srSteps(flow string, pairs ...string) func(*ContractStatus) {
	return func(st *ContractStatus) {
		st.Flow = &flow
		st.Steps = nil
		for i := 0; i+1 < len(pairs); i += 2 {
			o := pairs[i+1]
			x := ContractStep{Seq: i/2 + 1, Step: pairs[i], Kind: "llm", Attempt: 1, State: "finished", Outcome: &o, StartedAt: "2026-01-01T00:00:00Z", Engine: srEngine(flow, pairs[i])}
			st.Steps = append(st.Steps, x)
		}
	}
}

func srFacts(unasked string) func(*ContractStatus) {
	return func(st *ContractStatus) {
		if st.Facts == nil {
			st.Facts = map[string]string{"spec_questions": "[]"}
		}
		st.Facts["spec_unasked"] = unasked
	}
}

func srRounds(t *testing.T, f *sfFixture, out ContractLaunchOutput) []SpecDraftRound {
	t.Helper()
	d := f.finish(t, out)
	if d.SpecRounds == nil {
		t.Fatal("SpecRounds is nil")
	}
	return d.SpecRounds
}

func TestSpecRounds_UnaskedPointsAndNotReplacedCritique(t *testing.T) {
	t.Parallel()
	f := sfStart(t, SpecDraft{})
	rounds := srRounds(t, f, sfOut(ContractStateSucceeded, "[]", srFacts(srUnasked),
		srSteps("spec-draft", "write", "ok", "critique-claude", "ok", "critique-codex", "ok", "triage", "ok")))
	if len(rounds) != 1 || rounds[0].Attempt != 1 {
		t.Fatalf("rounds = %+v", rounds)
	}
	r := rounds[0]
	if len(r.Unasked) != 3 || r.Unasked[0].Kind != SpecUnaskedWriting || r.Unasked[0].Section != "背景" || r.Unasked[0].Point != "用語のゆれ" || r.Unasked[0].Note != "表記を揃える" {
		t.Fatalf("unasked = %+v", r.Unasked)
	}
	if r.Unasked[1].Kind.Label() != "実装する AI に任せる点" || r.Unasked[2].Kind.Label() != "軽い指摘" || r.Unasked[0].Kind.Label() != "書き方" {
		t.Fatalf("labels = %+v", r.Unasked)
	}
	if c := r.SecondCritique; c == nil || c.Replaced != 0 || c.Rounds != 1 || c.Text != "2 人目の批評は別の会社の AI（Codex）が行った" {
		t.Fatalf("critique = %+v", c)
	}
}

func TestSpecRounds_ReplacedCritiqueNamesTheAIAndReason(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		flow, primary, fallback, outcome, want string
	}{
		"claude 使えなかった":   {"spec-draft", "critique-codex", "critique-fallback", "step_error", "2 人目の批評は Claude で行った（Codex が使えなかったため）"},
		"claude 時間切れ":     {"spec-draft", "critique-codex", "critique-fallback", "step_timeout", "2 人目の批評は Claude で行った（Codex が時間切れになったため）"},
		"claude 出力の形":     {"spec-draft", "critique-codex", "critique-fallback", "invalid_output", "2 人目の批評は Claude で行った（Codex が出力の形が合わなかったため）"},
		"claude 終えられなかった": {"spec-draft", "critique-codex", "critique-fallback", "failure", "2 人目の批評は Claude で行った（Codex が批評を終えられなかったため）"},
		"codex 使えなかった":    {"spec-draft-codex", "implementability", "implementability-fallback", "step_error", "2 人目の批評は Codex で行った（Claude が使えなかったため）"},
		"codex 時間切れ":      {"spec-draft-codex", "implementability", "implementability-fallback", "step_timeout", "2 人目の批評は Codex で行った（Claude が時間切れになったため）"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := sfStart(t, SpecDraft{})
			rounds := srRounds(t, f, sfOut(ContractStateSucceeded, "[]", srFacts("[]"),
				srSteps(tc.flow, "write", "ok", "first", "ok", tc.primary, tc.outcome, tc.fallback, "ok", "triage", "ok")))
			if len(rounds) != 1 || rounds[0].SecondCritique == nil {
				t.Fatalf("rounds = %+v", rounds)
			}
			c := rounds[0].SecondCritique
			if c.Text != tc.want || c.Replaced != 1 || c.Rounds != 1 || len(c.Reasons) != 1 || c.Reasons[0] != tc.outcome {
				t.Fatalf("critique = %+v, want text %q", c, tc.want)
			}
		})
	}
}

func TestSpecRounds_MixedRoundsSaySomeWereReplaced(t *testing.T) {
	t.Parallel()
	f := sfStart(t, SpecDraft{})
	rounds := srRounds(t, f, sfOut(ContractStateSucceeded, "[]", srFacts("[]"),
		srSteps("spec-draft", "write", "ok", "critique-claude", "ok", "critique-codex", "step_error", "critique-fallback", "ok", "triage", "fix",
			"fix", "ok", "critique-claude", "ok", "critique-codex", "ok", "triage", "ok")))
	c := rounds[0].SecondCritique
	if c == nil || c.Rounds != 2 || c.Replaced != 1 || !strings.Contains(c.Text, "Claude で行った回があった") || !strings.Contains(c.Text, "Codex が使えなかった") {
		t.Fatalf("critique = %+v", c)
	}
}

func TestSpecRounds_UnrecordedAndBrokenRunsKeepTheDetailReadable(t *testing.T) {
	t.Parallel()
	// 古い実行（spec_unasked もステップも無い）は空。
	f := sfStart(t, SpecDraft{})
	if rounds := srRounds(t, f, sfOut(ContractStateSucceeded, "[]")); len(rounds) != 0 {
		t.Fatalf("old run rounds = %+v", rounds)
	}
	// spec-draft-v2 のようにステップがあっても批評のステップが無い実行は、2 人目の記録を持たない。
	f = sfStart(t, SpecDraft{})
	if rounds := srRounds(t, f, sfOut(ContractStateSucceeded, "[]", srFacts("[]"), srSteps("spec-draft-v2", "write", "ok"))); len(rounds) != 0 {
		t.Fatalf("v2 rounds = %+v", rounds)
	}
	// 壊れた spec_unasked は、読めなかった印だけで、下書きづくりの結果（済み）を変えない。
	for name, bad := range map[string]string{"配列でない": `{"a":1}`, "null": "null", "中身の型が違う": `[1,2]`, "JSON でない": "[{"} {
		t.Run(name, func(t *testing.T) {
			f := sfStart(t, SpecDraft{})
			d := f.finish(t, sfOut(ContractStateSucceeded, "[]", srFacts(bad)))
			if d.SpecDraft == nil || d.SpecDraft.State != SpecDraftStateDone {
				t.Fatalf("spec draft = %+v", d.SpecDraft)
			}
			if len(d.SpecRounds) != 1 || !d.SpecRounds[0].UnaskedUnreadable || len(d.SpecRounds[0].Unasked) != 0 {
				t.Fatalf("rounds = %+v", d.SpecRounds)
			}
		})
	}
}

func TestSpecRounds_ReadableWhileWaitingForAnswersAndAfterFailure(t *testing.T) {
	t.Parallel()
	// 問いが残って答え待ちのとき。
	f := sfStart(t, SpecDraft{})
	d := f.finish(t, sfOut(ContractStateSucceeded, sfValid(1), srFacts(srUnasked), srSteps("spec-draft", "critique-codex", "ok")))
	if d.SpecDraft.State != SpecDraftStateAwaitingOwner || len(d.SpecRounds) != 1 || len(d.SpecRounds[0].Unasked) != 3 {
		t.Fatalf("state = %s rounds = %+v", d.SpecDraft.State, d.SpecRounds)
	}
	// 失敗で終わった後（下書きが使えない）。
	f = sfStart(t, SpecDraft{})
	d = f.finish(t, sfOut(ContractStateFailed, "[]", srFacts(srUnasked), srSteps("spec-draft", "critique-codex", "step_error", "critique-fallback", "ok", "triage", "failure")))
	f.failed(t)
	if len(d.SpecRounds) != 1 || len(d.SpecRounds[0].Unasked) != 3 || d.SpecRounds[0].SecondCritique == nil || d.SpecRounds[0].SecondCritique.Replaced != 1 {
		t.Fatalf("rounds = %+v", d.SpecRounds)
	}
}

func TestSpecRounds_DoNotChangeTheOwnerWaitCount(t *testing.T) {
	t.Parallel()
	f := sfStart(t, SpecDraft{})
	before := f.finish(t, sfOut(ContractStateSucceeded, "[]", srFacts("[]")))
	if len(before.SpecRounds) != 0 {
		t.Fatalf("rounds = %+v", before.SpecRounds)
	}
	g := sfStart(t, SpecDraft{})
	g.finish(t, sfOut(ContractStateSucceeded, "[]", srFacts(srUnasked)))
	holds := func(f *sfFixture) int {
		return f.count(t, `SELECT COUNT(*) FROM hold WHERE answered_at IS NULL AND closed_at IS NULL`)
	}
	if a, b := holds(f), holds(g); a != b || b != 0 {
		t.Fatalf("open holds = %d / %d, want 0 / 0", a, b)
	}
}

// srEngine は、フローの定義（spec-draft.yaml・spec-draft-codex.yaml）が各ステップに指定する engine。
func srEngine(flow, step string) string {
	switch step {
	case "critique-codex", "critique-fallback", "implementability-fallback":
		if step == "critique-fallback" {
			return "claude"
		}
		return "codex"
	case "implementability", "critique-claude":
		return "claude"
	}
	if flow == "spec-draft-codex" {
		return "codex"
	}
	return "claude"
}

func TestSpecRounds_IncompleteCritiqueIsNotCountedAndOldCodexFlowIsIgnored(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		flow  string
		steps []string
		nil   bool
	}{
		"2 人目が実行中":                  {"spec-draft", []string{"write", "ok", "critique-claude", "ok", "critique-codex", ""}, true},
		"代えた先も終えられなかった":             {"spec-draft", []string{"critique-codex", "step_error", "critique-fallback", "failure"}, true},
		"2 人目が失敗で代えた先が無い":           {"spec-draft", []string{"critique-codex", "failure"}, true},
		"Codex 版の古い実行（2 人目も Codex）": {"spec-draft-codex", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			steps := []specStepRow{}
			for i := 0; i+1 < len(tc.steps); i += 2 {
				steps = append(steps, specStepRow{step: tc.steps[i], outcome: tc.steps[i+1], engine: srEngine(tc.flow, tc.steps[i])})
			}
			if tc.flow == "spec-draft-codex" {
				steps = []specStepRow{{step: "implementability", outcome: "ok", engine: "codex"}}
			}
			if got := specSecondCritiqueOf(tc.flow, steps); got != nil {
				t.Fatalf("critique = %+v, want nil", got)
			}
		})
	}
}

func TestParseSpecUnasked_RejectsBrokenElements(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{`[null]`, `[{}]`, `[{"kind":"writing","section":"a","point":"b"}]`, `[{"kind":"other","note":"","point":"b","section":"a"}]`} {
		if _, ok := parseSpecUnasked(map[string]string{"spec_unasked": bad}); ok {
			t.Errorf("%s was accepted", bad)
		}
	}
	if pts, ok := parseSpecUnasked(map[string]string{"spec_unasked": srUnasked}); !ok || len(pts) != 3 {
		t.Errorf("valid: %v %v", pts, ok)
	}
}
