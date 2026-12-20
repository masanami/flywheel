package core

// ci-wait-once-before-main（S1）: 課題の単位の確かめ（J5）は、上げる依頼（契約の実行の kind が reflect）の Linux の CI の記録も読み、
// 作業の検証と同じ規則で扱う。入力は、上げるフローが実際に出す契約の出力の形（internal/flow の contractLinuxCI の JSON）。

import (
	"encoding/json"
	"strings"
	"testing"
)

// reflectLinuxCIStatus は、上げるフローの契約の出力のうち、昇格前の検査の記録（head A で pass）と、linux_ci の JSON（フローが出す形）を読みに入れる。
func reflectLinuxCIStatus(t *testing.T, linuxCIJSON string) func(*ContractStatus) {
	t.Helper()
	return func(st *ContractStatus) {
		promoStatus(true, promoPass(promoHeadA))(st)
		if linuxCIJSON == "" {
			return
		}
		st.Steps = append(st.Steps, ContractStep{Seq: 3, Step: "linux-ci", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:02:00Z", ModelsUsed: []string{}})
		var g ContractLinuxCI
		if err := json.Unmarshal([]byte(linuxCIJSON), &g); err != nil {
			t.Fatal(err)
		}
		st.LinuxCI = &g
	}
}

func reflectLinuxCIJSON(outcome, commit, extra string) string {
	needed := "true"
	if outcome == "not_needed" {
		needed = "false"
	}
	return `{"attempt":1,"commit_sha":"` + commit + `","conclusion":"` + map[string]string{"passed": "success", "failed": "failure"}[outcome] +
		`","detail":"d-` + outcome + `","needed":` + needed + `,"outcome":"` + outcome + `","run_url":"https://github.com/o/r/actions/runs/9","workflow":"CI","workflow_changed":false,"declaration_changed":false` + extra + `}`
}

// unverified・failed_no_log・skipped_no_ci は、確かめ済みにせず、オーナーへの問いの言葉で J5 へ渡す。passed・not_needed・disabled は問いにしない。
func TestChallengeCheck_ReflectLinuxCIRecordIsReadLikeATask(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		outcome  string
		question string // 入力に含まれるべき問いの言葉（空なら問いにならないこと）
	}{
		{"unverified", "Linux 未確認のまま入れるか"},
		{"skipped_no_ci", "Linux 未確認のまま入れるか"},
		{"failed_no_log", "Linux の CI が落ちたが、ログが取れない"},
		{"failed", ""},
		{"passed", ""},
		{"not_needed", ""},
		{"disabled", ""},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			t.Parallel()
			f := newChkFixtureStatus(t, reflectLinuxCIStatus(t, reflectLinuxCIJSON(tc.outcome, promoHeadA, "")))
			f.setHead(promoHeadA)
			f.verify(t)
			in := f.lastInput(t)
			for _, want := range []string{"フローの Linux の CI の記録", "d-" + tc.outcome, promoHeadA, "検証する版との照合: 記録した版は、検証する PR の head と一致する"} {
				if !strings.Contains(in, want) {
					t.Errorf("input lacks %q:\n%s", want, in)
				}
			}
			switch tc.outcome {
			case "unverified", "skipped_no_ci", "failed_no_log":
				if !strings.Contains(in, tc.question) {
					t.Errorf("input lacks the owner question %q:\n%s", tc.question, in)
				}
			case "failed":
				if !strings.Contains(in, "Linux の CI は落ちた") {
					t.Errorf("input does not say the Linux CI failed:\n%s", in)
				}
			default:
				if strings.Contains(in, "Linux 未確認のまま入れるか") || strings.Contains(in, "ログが取れない") {
					t.Errorf("a %s record must not become a question:\n%s", tc.outcome, in)
				}
			}
		})
	}
}

// 記録が別の先頭のものなら、検証する版の根拠にしない（確かめ済みにしない）。PR の URL を受けた上げる依頼（linux-ci のステップが無い）には何も足さない。
func TestChallengeCheck_ReflectLinuxCIOfAnotherHeadIsNotEvidenceAndNoStepAddsNothing(t *testing.T) {
	t.Parallel()
	f := newChkFixtureStatus(t, reflectLinuxCIStatus(t, reflectLinuxCIJSON("passed", promoHeadB, "")))
	f.setHead(promoHeadA)
	f.verify(t)
	in := f.lastInput(t)
	for _, want := range []string{promoHeadB, "と一致しない", "Linux 未確認"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}

	g := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadA)
	g.promoRead(t, promoPass(promoHeadA))
	g.verify(t)
	if in := g.lastInput(t); strings.Contains(in, "フローの Linux の CI の記録") {
		t.Errorf("a reflect run without a linux-ci step must add nothing:\n%s", in)
	}
}
