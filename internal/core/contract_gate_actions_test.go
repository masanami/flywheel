package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// goldenGateActions は、組み込みのフローが答える者を限らない関門の待ちに実際に出す requested_action
// （internal/flow の TestGateActionAnyDeciderGolden が固定する internal/flow/testdata/contract-gate-actions.json）を、契約の型へ読む。
// 手で組んだ Decider: "any" の値でなく、実物の形（decider は parent）で説明の機能が働くことを確かめるための入口。
func goldenGateActions(t *testing.T) map[string]ContractRequestedAction {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "flow", "testdata", "contract-gate-actions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in map[string]struct {
		Kind           string   `json:"kind"`
		Decider        string   `json:"decider"`
		Text           string   `json:"text"`
		Options        []string `json:"options"`
		RunRecordBasis bool     `json:"run_record_basis"`
		OwnerText      *struct {
			Situation string `json:"situation"`
			Options   map[string]struct {
				Label  string `json:"label"`
				Effect string `json:"effect"`
			} `json:"options"`
		} `json:"owner_text"`
		PriorAnswers map[string]int `json:"prior_answers"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	out := map[string]ContractRequestedAction{}
	for name, a := range in {
		ra := ContractRequestedAction{Kind: a.Kind, Decider: a.Decider, Text: a.Text, Options: a.Options, RunRecordBasis: a.RunRecordBasis, PriorAnswers: a.PriorAnswers}
		if a.OwnerText != nil {
			ra.OwnerText = &ContractOwnerText{Situation: a.OwnerText.Situation, Options: map[string]ContractOwnerOption{}}
			for k, o := range a.OwnerText.Options {
				ra.OwnerText.Options[k] = ContractOwnerOption{Label: o.Label, Effect: o.Effect}
			}
		}
		out[name] = ra
	}
	for _, name := range []string{"promotion-failed", "quality-failed", "review-continue"} {
		if _, ok := out[name]; !ok {
			t.Fatalf("golden has no %q", name)
		}
	}
	return out
}

// 実物の待ち（フローの契約が出す形）で、説明の対象になる。監督役が上げたときは説明を保存し、上限に達したときは説明だけの呼び出しを 1 回し、
// 監督役を使わない設定でも用意した文が作られる。
// 条件 1（上げた待ちの説明の保存）・条件 4（上限での 1 回の呼び出し）。
func TestGateActionsFromTheFlowContract_ExplanationWorks(t *testing.T) {
	t.Parallel()
	actions := goldenGateActions(t)
	names := make([]string, 0, len(actions))
	for n := range actions {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		ra := actions[name]
		if ra.Decider == "human" {
			continue
		}
		answer := "fix|docs/a.md"
		if ra.RunRecordBasis {
			answer = ra.Options[0] + "|.flywheel/flow/runs/ext-1/events.jsonl"
		}
		explanation := svJSON(svEscalateWithExplanation(goodExplanation(func(m map[string]any) { m["recommended_option"] = ra.Options[0] })))
		setup := func(t *testing.T) *contractFixture {
			if name == "review-continue" {
				return continueFixture(t, ra)
			}
			f := contractSVFixture(t, contractConnectorsJSON)
			f.waitFor(t, ra)
			return f
		}
		t.Run(name+"/escalated-before-the-limit", func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			r := &seqRouter{seq: []JudgmentLaunchOutput{explanation}}
			f.pollSeq(t, r)
			ex := f.onlyHoldExplanation(t)
			if ex.Source != HoldExplanationSourceSupervisor || ex.Title == "" || ex.Recommendation == nil {
				t.Fatalf("explanation = %+v, want the supervisor's saved", ex)
			}
		})
		t.Run(name+"/limit-calls-once", func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			next := ra
			f.client.resumeOut = waitingOut(&next, nil)
			answers := svJSON(answerJSON(answer))
			r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, explanation}}
			for i := 0; i < 5; i++ {
				f.pollSeq(t, r)
			}
			if len(r.svSeen) != 4 || len(f.client.resumes) != 3 {
				t.Fatalf("SV calls = %d resumes = %d, want 4 (3 answers + one explain-only call) and 3", len(r.svSeen), len(f.client.resumes))
			}
			if ex := f.onlyHoldExplanation(t); ex.Source != HoldExplanationSourceSupervisor {
				t.Errorf("explanation = %+v, want the supervisor's", ex)
			}
		})
		t.Run(name+"/prepared-when-the-supervisor-is-off", func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.agent.Supervisor = false
			r := &seqRouter{seq: []JudgmentLaunchOutput{explanation}}
			f.pollSeq(t, r)
			if len(r.svSeen) != 0 {
				t.Fatalf("SV calls = %d, want 0", len(r.svSeen))
			}
			if ex := f.onlyHoldExplanation(t); ex.Source != HoldExplanationSourcePrepared {
				t.Errorf("explanation = %+v, want the prepared sentence", ex)
			}
		})
	}
}
