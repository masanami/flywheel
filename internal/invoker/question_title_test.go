package invoker

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// AC-3289cff3、AC-25fd38e0、AC-98264ab5、AC-3200fb45、AC-1dfd7e73
func TestQuestionTitleInstructions(t *testing.T) {
	for _, j := range []core.JudgmentPoint{core.JudgmentJ1, core.JudgmentJ2, core.JudgmentJ5} {
		s, err := Instructions(j)
		if err != nil || !strings.Contains(s, "question_title を書く（1〜60文字") || !strings.Contains(s, "判断内容を表す") || !strings.Contains(s, "判断できず人に問うとき") || j == core.JudgmentJ2 && !strings.Contains(s, "ask") {
			t.Error(j, err)
		}
	}
	b, err := BuildDelegationStdin(DelegationBrief{})
	if err != nil || !strings.Contains(string(b), "各問いの text とは別に、判断内容を表す短い question_title") {
		t.Error("delegation", err)
	}
}

// AC-1d4975d3、AC-c2ef0367、AC-ebffccda
func TestDecodeContractQuestionTitle(t *testing.T) {
	for input, want := range map[string]string{`"作業を再開するか"`: "作業を再開するか", "null": "", "123": "", `["案"]`: ""} {
		s, ok := decodeContractStatus([]byte(`{"requested_action":{"question_title":` + input + `,"text":"本文","options":["A","B"]}}`))
		if !ok || s.RequestedAction.QuestionTitle != want || s.RequestedAction.Text != "本文" || strings.Join(s.RequestedAction.Options, ",") != "A,B" {
			t.Error(input)
		}
	}
	if _, ok := decodeContractStatus([]byte(`{"requested_action":{"question_title":123,"options":123}}`)); ok {
		t.Fatal("accepted invalid options")
	}
}
