package assets_test

import (
	"encoding/json"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 続ける待ち（review-continue）を持つシステムの 9 定義（標準のフロー 6 本と、新しい並びの標準 ticket-v2 と、レビュー待ちから後が ticket-v2 の写しの
// 最小のフロー ticket-minimal、簡易フローの新しい定義 ticket-light-v2。reflect・spec-draft は対象外）。
var reviewContinueFlows = []string{"impl-codex", "impl-heavy-codex", "impl-heavy", "impl-minimal", "impl"}

// AC-22788a52: respond の出力の型で、outcome の許す値は pushed・no_change・needs_human・continue_only の 4 つ。
// 9 定義の respond はどれもこの型を使い、4 つの値のどれにも遷移がある（定義の検査が網羅を要求する）。
func TestRespondOutcomeAllowsContinueOnlyInEveryBuiltin(t *testing.T) {
	data, err := fs.ReadFile(assets.FS, "workflows/schemas/respond-result-continue.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			Outcome struct {
				Enum []string `json:"enum"`
			} `json:"outcome"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	want := []string{"pushed", "no_change", "needs_human", "continue_only"}
	if !slices.Equal(schema.Properties.Outcome.Enum, want) {
		t.Errorf("respond-result-continue.json outcome enum = %v, want %v", schema.Properties.Outcome.Enum, want)
	}
	for _, id := range reviewContinueFlows {
		wf := parseEmbedded(t, id)
		respond := wf.Step("respond")
		if respond == nil || respond.Output != "schemas/respond-result-continue.json" {
			t.Fatalf("%s: respond output = %+v", id, respond)
		}
		for _, o := range want {
			if respond.OnFor(o) == nil {
				t.Errorf("%s: respond has no transition for %s", id, o)
			}
		}
		validateEmbedded(t, id) // on が enum を網羅していなければここで落ちる
	}
}

// AC-043fa002・AC-d62c640f: review-continue は kind gate・type input・decider any・inputs [respond, abort]。
// 契約の kind は answer のまま（contract_kind を書かない）。land・ready は入力に持たない。
func TestReviewContinueGateShapeInEveryBuiltin(t *testing.T) {
	for _, id := range reviewContinueFlows {
		g := parseEmbedded(t, id).Step("review-continue")
		if g == nil {
			t.Errorf("%s has no review-continue", id)
			continue
		}
		if g.Kind != "gate" || g.GateType != workflow.GateInput || g.Decider != workflow.DeciderAny {
			t.Errorf("%s: review-continue = kind %s type %s decider %s, want gate / input / any", id, g.Kind, g.GateType, g.Decider)
		}
		if !slices.Equal(g.GateInputs, []string{"respond", "abort"}) {
			t.Errorf("%s: review-continue inputs = %v, want [respond abort]", id, g.GateInputs)
		}
		for _, banned := range []string{"land", "ready"} {
			if slices.Contains(g.GateInputs, banned) {
				t.Errorf("%s: review-continue accepts %s (a way into the base branch)", id, banned)
			}
		}
		if g.ContractKind != "" {
			t.Errorf("%s: review-continue declares contract_kind %q", id, g.ContractKind)
		}
	}
}

// review-continue と respond の遷移: continue_only は review-continue へ（detail は respond の human_question）、
// review-continue の respond は note（直前の human_question）と note_source continue を渡して respond へ戻る
// （$gate.note は使わない）。戻れるのは limits.continue（2）の分だけで、尽きたら review-human（detail は同じ human_question）。
// abort は aborted_by_caller で失敗。needs_human・merge-review の blocked・merge の mismatch / blocked は review-human のまま。
func TestReviewContinueTransitionsInEveryBuiltin(t *testing.T) {
	isHumanQuestion := func(r *workflow.Ref) bool {
		return r != nil && r.Kind == workflow.RefSteps && r.Step == "respond" && slices.Equal(r.Path, []string{"human_question"})
	}
	for _, id := range reviewContinueFlows {
		wf := parseEmbedded(t, id)

		co := wf.Step("respond").OnFor("continue_only")
		if co == nil || co.Kind != workflow.TGate || co.Target != "review-continue" || !isHumanQuestion(co.Detail) {
			t.Errorf("%s: respond.continue_only = %+v, want { gate: review-continue, detail: $steps.respond.human_question }", id, co)
		}
		nh := wf.Step("respond").OnFor("needs_human")
		if nh == nil || nh.Kind != workflow.TGate || nh.Target != "review-human" || !isHumanQuestion(nh.Detail) {
			t.Errorf("%s: respond.needs_human = %+v, want { gate: review-human, detail: $steps.respond.human_question }", id, nh)
		}

		rc := wf.Step("review-continue")
		back := rc.OnFor("respond")
		if back == nil || back.Kind != workflow.TGoto || back.Target != "respond" || back.Limit != "continue" || back.NoteOptional {
			t.Fatalf("%s: review-continue.respond = %+v, want a goto to respond counted by limit continue", id, back)
		}
		sent := map[string]*workflow.Binding{}
		for _, b := range back.With {
			sent[b.Name] = b
		}
		if len(sent) != 2 || sent["note"] == nil || !isHumanQuestion(sent["note"].Value.Ref) {
			t.Errorf("%s: review-continue.respond note = %+v, want $steps.respond.human_question (never $gate.note)", id, sent["note"])
		}
		if b := sent["note_source"]; b == nil || b.Value.Literal != "continue" {
			t.Errorf("%s: review-continue.respond note_source = %+v, want the literal continue", id, b)
		}
		ex := back.Exhausted
		if ex == nil || ex.Kind != workflow.TGate || ex.Target != "review-human" || !isHumanQuestion(ex.Detail) {
			t.Errorf("%s: review-continue.respond exhausted = %+v, want { gate: review-human, detail: $steps.respond.human_question }", id, ex)
		}
		if l := wf.Limit("continue"); l == nil || l.Value != 2 || !l.Integer {
			t.Errorf("%s: limits.continue = %+v, want the integer 2", id, l)
		}
		if l := wf.Limit("step_continue"); l == nil || l.Value != 2 {
			t.Errorf("%s: limits.step_continue = %+v, want it kept as it was (2)", id, l)
		}
		if ab := rc.OnFor("abort"); ab == nil || ab.Kind != workflow.TFail || ab.Reason != "aborted_by_caller" {
			t.Errorf("%s: review-continue.abort = %+v, want fail aborted_by_caller", id, ab)
		}
	}
}

// 統合ブランチへマージできなかった待ち（merge-review の blocked・merge の mismatch / blocked）は review-human のまま。
// review-human は人あて（decider human）で、入力・失敗の値も変えない。
// AC-936fb5cb・AC-296a1b35・AC-fa7ab12e（実行の上での確かめは merge_review_test.go の TestMergeReviewBlockedStopsAtTheHumanGateWithoutLanding・TestMergeStepDoesNotLandWhenACheckFails）。
func TestHumanGatesAreUnchangedInEveryBuiltin(t *testing.T) {
	for _, id := range reviewContinueFlows {
		wf := parseEmbedded(t, id)
		for _, c := range [][2]string{{"merge-review", "blocked"}, {"merge", "mismatch"}, {"merge", "blocked"}} {
			if id == "impl" || id == "impl-codex" {
				continue // マージ前の確かめ（merge-review・merge）を持たない（flywheel#1932）。持たないことは ticket_light_v2_test.go が確かめる
			}
			tr := wf.Step(c[0]).OnFor(c[1])
			if tr == nil || tr.Kind != workflow.TGate || tr.Target != "review-human" {
				t.Errorf("%s: %s.%s = %+v, want a gate to review-human", id, c[0], c[1], tr)
			}
		}
		rh := wf.Step("review-human")
		if rh.Decider != workflow.DeciderHuman || rh.GateType != workflow.GateInput || !slices.Equal(rh.GateInputs, []string{"respond", "abort"}) || rh.RunRecordBasis {
			t.Errorf("%s: review-human = decider %s type %s inputs %v run_record_basis %v, want human / input / [respond abort] / false", id, rh.Decider, rh.GateType, rh.GateInputs, rh.RunRecordBasis)
		}
		if ab := rh.OnFor("abort"); ab == nil || ab.Kind != workflow.TFail || ab.Reason != "aborted_by_human" {
			t.Errorf("%s: review-human.abort = %+v, want fail aborted_by_human", id, ab)
		}
		hm := wf.Step("human-merge")
		if hm == nil || hm.Decider != workflow.DeciderHuman || hm.RunRecordBasis {
			t.Errorf("%s: human-merge = %+v, want a human gate without run_record_basis", id, hm)
		}
	}
}

// AC-eba4c0f0（S3 で改めた）・AC-820c727e・AC-71800752・AC-ce88bd98・AC-cf8e9557・AC-fcf3a7d4: 5 定義で run_record_basis: true を持つゲートの一覧は、
// impl・impl-codex・impl-heavy・impl-heavy-codex が review-continue・quality-failed・quality-stalled、impl-minimal が review-continue だけ。
// ci-pending・人あて（decider human）のゲート・review・implement-stalled・self-review-fix-stalled・respond-stalled・observe のゲートは持たない（一覧に入らないことで見る）。
func TestRunRecordBasisGatesInEveryBuiltin(t *testing.T) {
	want := map[string][]string{
		"impl":             {"review-continue", "quality-failed", "quality-stalled"},
		"impl-codex":       {"review-continue", "quality-failed", "quality-stalled"},
		"impl-heavy":       {"review-continue", "quality-failed", "quality-stalled"},
		"impl-heavy-codex": {"review-continue", "quality-failed", "quality-stalled"},
		"impl-minimal":     {"review-continue"},
	}
	for _, id := range reviewContinueFlows {
		var marked []string
		for _, s := range parseEmbedded(t, id).Steps {
			if s.RunRecordBasis {
				marked = append(marked, s.ID)
				if s.Kind != "gate" || s.GateType != workflow.GateInput || s.Decider == workflow.DeciderHuman {
					t.Errorf("%s: %s carries run_record_basis but is not an input gate that someone other than a human may answer", id, s.ID)
				}
			}
		}
		slices.Sort(marked)
		w := slices.Clone(want[id])
		slices.Sort(w)
		if !slices.Equal(marked, w) {
			t.Errorf("%s: gates with run_record_basis = %v, want %v", id, marked, w)
		}
	}
}

// ticket-v2 のレビュー対応は、続ける待ちを持つ版の出力の型（ticket と同じもの）と、ticket-v2 専用の指示文 prompts/ticket-v2-respond.md を使う。
// 続ける待ちを足す前の型と指示文（respond-result.json・ticket-respond.md）は、中身を変えずに残す（前に作った定義が指していることがある）。
func TestTicketV2UsesTheRespondSchemaAndPromptWithContinueOnly(t *testing.T) {
	v2, ticket := parseEmbedded(t, "impl-heavy").Step("respond"), parseEmbedded(t, "impl-heavy-codex").Step("respond")
	if v2 == nil || v2.Output != "schemas/respond-result-continue.json" || v2.Prompt != "prompts/ticket-v2-respond.md" {
		t.Fatalf("ticket-v2 respond = %+v, want the schema and prompt with continue_only", v2)
	}
	if v2.Output != ticket.Output {
		t.Errorf("ticket-v2 respond uses %s, want the same output schema as impl-heavy-codex (%s)", v2.Output, ticket.Output)
	}
	data, err := fs.ReadFile(assets.FS, "workflows/schemas/respond-result.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "continue_only") {
		t.Errorf("respond-result.json (the schema before the continue wait) must not list continue_only")
	}
}
