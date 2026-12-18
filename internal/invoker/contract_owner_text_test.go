package invoker

import (
	"reflect"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// requested_action の owner_text・prior_answers を読む。形が合わない欄は、その欄の全体だけを無いものにし、
// もう一方の欄・問い・契約の読みの成否に影響させない。

const ownerTextOK = `{"situation":"検査が落ちました。","options":{"fix":{"label":"試験を直す","effect":"直してから検査をやり直す"},"rerun":{"label":"もう一度検査する","effect":"回し直す","exhausted":"fail"},"abort":{"label":"やめる","effect":"中止する","exhausted":"gate"}}}`

func decodeRA(t *testing.T, ra string) *core.ContractRequestedAction {
	t.Helper()
	st, ok := decodeContractStatus([]byte(`{"contract_version":1,"run_id":"r","state":"waiting","summary":"s","requested_action":{"kind":"answer","decider":"any","text":"本文","options":["fix","rerun","abort"],` + ra + `}}`))
	if !ok || st.RequestedAction == nil {
		t.Fatalf("status should be read: ok=%v %+v", ok, st)
	}
	return st.RequestedAction
}

func TestDecodeOwnerTextAndPriorAnswers(t *testing.T) {
	t.Run("both valid", func(t *testing.T) {
		ra := decodeRA(t, `"owner_text":`+ownerTextOK+`,"prior_answers":{"rerun":1,"fix":2}`)
		want := &core.ContractOwnerText{Situation: "検査が落ちました。", Options: map[string]core.ContractOwnerOption{
			"fix":   {Label: "試験を直す", Effect: "直してから検査をやり直す"},
			"rerun": {Label: "もう一度検査する", Effect: "回し直す", Exhausted: "fail"},
			"abort": {Label: "やめる", Effect: "中止する", Exhausted: "gate"},
		}}
		if !reflect.DeepEqual(ra.OwnerText, want) || !reflect.DeepEqual(ra.PriorAnswers, map[string]int{"rerun": 1, "fix": 2}) {
			t.Fatalf("got %+v %+v", ra.OwnerText, ra.PriorAnswers)
		}
	})
	t.Run("absent", func(t *testing.T) {
		ra := decodeRA(t, `"gate_opened_at":"x"`)
		if ra.OwnerText != nil || ra.PriorAnswers != nil {
			t.Fatalf("got %+v %+v", ra.OwnerText, ra.PriorAnswers)
		}
	})
	badOwner := map[string]string{
		"not an object":    `"x"`,
		"no situation":     `{"options":{"fix":{"label":"a","effect":"b"}}}`,
		"empty situation":  `{"situation":" ","options":{"fix":{"label":"a","effect":"b"}}}`,
		"options is array": `{"situation":"s","options":[]}`,
		"no label":         `{"situation":"s","options":{"fix":{"effect":"b"}}}`,
		"no effect":        `{"situation":"s","options":{"fix":{"label":"a"}}}`,
		"label not string": `{"situation":"s","options":{"fix":{"label":1,"effect":"b"}}}`,
		"bad exhausted":    `{"situation":"s","options":{"fix":{"label":"a","effect":"b","exhausted":"retry"}}}`,
		"null exhausted":   `{"situation":"s","options":{"fix":{"label":"a","effect":"b","exhausted":null}}}`,
		"missing option":   `{"situation":"s","options":{"fix":{"label":"a","effect":"b"}}}`,
		"option not obj":   `{"situation":"s","options":{"fix":"x"}}`,
	}
	for name, v := range badOwner {
		t.Run("bad owner_text: "+name, func(t *testing.T) {
			ra := decodeRA(t, `"owner_text":`+v+`,"prior_answers":{"rerun":1}`)
			if ra.OwnerText != nil || !reflect.DeepEqual(ra.PriorAnswers, map[string]int{"rerun": 1}) {
				t.Fatalf("owner_text must be dropped alone: %+v %+v", ra.OwnerText, ra.PriorAnswers)
			}
			if ra.Kind != "answer" || len(ra.Options) != 3 {
				t.Fatalf("the question must stay: %+v", ra)
			}
		})
	}
	badPrior := map[string]string{
		"array":       `[1]`,
		"string":      `{"rerun":"1"}`,
		"float":       `{"rerun":1.5}`,
		"zero":        `{"rerun":0}`,
		"negative":    `{"rerun":-1}`,
		"one bad key": `{"rerun":1,"fix":0}`,
		"null":        `null`,
	}
	for name, v := range badPrior {
		t.Run("bad prior_answers: "+name, func(t *testing.T) {
			ra := decodeRA(t, `"owner_text":`+ownerTextOK+`,"prior_answers":`+v)
			if ra.PriorAnswers != nil || ra.OwnerText == nil {
				t.Fatalf("prior_answers must be dropped alone: %+v %+v", ra.OwnerText, ra.PriorAnswers)
			}
		})
	}
}
