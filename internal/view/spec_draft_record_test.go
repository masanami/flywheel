package view_test

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// 課題の詳細の spec_draft の JSON の形（docs/features/request-to-plan-s2b.md「記録の JSON の形」）。
func TestShowChallenge_SpecDraftShape(t *testing.T) { // AC-358〜AC-366・AC-370〜AC-373
	t.Parallel()
	base, holdID, why := "docs/features/example.md", "H-7", core.SpecDraftHoldQuestion
	got, err := json.Marshal(view.FromShowChallenge(&core.ChallengeDetail{SpecDraft: &core.SpecDraft{
		Path: ".flywheel/specs/c-1.md", BasePath: &base, Repo: "flow-wt", Reason: "why", State: core.SpecDraftStateAwaitingOwner, Attempts: 2,
		Questions: []core.SpecDraftQuestion{{Question: "Q?", Options: []core.SpecDraftOption{{Label: "a"}, {Label: "b"}}, Recommended: 2, Reason: "r"}},
		Answers:   []core.SpecDraftAnswer{{Kind: core.SpecDraftAnswerKindAnswer, Attempt: 1, Question: "P?", Answer: "yes", By: "supervisor"}},
		HoldID:    &holdID, HoldReason: &why,
	}}))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	const want = `{"answers":[{"answer":"yes","attempt":1,"basis":[],"by":"supervisor","choice_effect":null,"choice_name":null,"kind":"answer","question":"P?","title":null}],"attempts":2,` +
		`"base_path":"docs/features/example.md","hold_id":"H-7","hold_reason":"spec_question","max_attempts":3,"path":".flywheel/specs/c-1.md",` +
		`"questions":[{"owner_text":null,"options":[{"label":"a"},{"label":"b"}],"owner_text_unused_reason":null,"question":"Q?","reason":"r","recommended":2,"title":null}],"reason":"why","repo":"flow-wt","state":"awaiting_owner"}`
	if string(doc["spec_draft"]) != want {
		t.Errorf("spec_draft = %s\nwant %s", doc["spec_draft"], want)
	}
}

// 題名と読む文は、記録にあるときだけ値で出る（無ければ null）。答えの題名も同じ。
func TestShowChallengeSpecDraftCarriesTitleAndOwnerText(t *testing.T) {
	t.Parallel()
	dc := "いまの決まりを変える"
	got, err := json.Marshal(view.FromShowChallenge(&core.ChallengeDetail{SpecDraft: &core.SpecDraft{
		Questions: []core.SpecDraftQuestion{{
			Question: "Q?", Options: []core.SpecDraftOption{{Label: "a"}, {Label: "b"}}, Recommended: 1, Reason: "r", Title: "題名",
			OwnerText: &core.SpecOwnerText{Why: "w", Now: "n", RecommendedReason: "rr", Options: []core.SpecOwnerTextOption{
				{Name: "A", Effect: "ea", DecisionChange: &dc}, {Name: "B", Effect: "eb"}}},
			OwnerTextUnusedReason: "",
		}, {Question: "Q2?", Options: []core.SpecDraftOption{{Label: "a"}, {Label: "b"}}, Recommended: 1, Reason: "r", OwnerTextUnusedReason: "読む文が長すぎる"}},
		Answers: []core.SpecDraftAnswer{{Kind: core.SpecDraftAnswerKindAnswer, Question: "Q?", Answer: "a", By: "owner", Title: "題名"}},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		SpecDraft struct {
			Questions []map[string]json.RawMessage `json:"questions"`
			Answers   []map[string]json.RawMessage `json:"answers"`
		} `json:"spec_draft"`
	}
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	q := doc.SpecDraft.Questions
	const wantText = `{"now":"n","options":[{"decision_change":"いまの決まりを変える","effect":"ea","name":"A"},{"decision_change":null,"effect":"eb","name":"B"}],"recommended_reason":"rr","why":"w"}`
	if string(q[0]["title"]) != `"題名"` || string(q[0]["owner_text"]) != wantText || string(q[0]["owner_text_unused_reason"]) != "null" ||
		string(q[1]["title"]) != "null" || string(q[1]["owner_text"]) != "null" || string(q[1]["owner_text_unused_reason"]) != `"読む文が長すぎる"` ||
		string(doc.SpecDraft.Answers[0]["title"]) != `"題名"` {
		t.Fatalf("questions = %s answers = %s", got, doc.SpecDraft.Answers)
	}
}
