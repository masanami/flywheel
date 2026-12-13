package assets_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// ticket-light-v2（簡易フローの新しい定義。flywheel#1932）の資材（定義・プロンプト・出力の型）を検証する。

// ticketLightV2Materials は ticket-light-v2 が足した資材。
var ticketLightV2Materials = []string{
	"workflows/ticket-light-v2.yaml",
	"workflows/prompts/ticket-light-v2-review.md",
	"workflows/prompts/ticket-light-v2-codex-review.md",
	"workflows/prompts/ticket-light-v2-implement.md",
	"workflows/prompts/ticket-light-v2-self-review-fix.md",
	"workflows/prompts/ticket-light-v2-fix.md",
	"workflows/schemas/ticket-light-v2-review-result.json",
	"workflows/schemas/ticket-light-v2-codex-review-result.json",
}

// ticketLightV2RemovedSteps は、ticket-light にあって ticket-light-v2 に無いステップ（マージ前の確かめと、その後ろ）。
var ticketLightV2RemovedSteps = []string{"merge-route", "merge-review", "merge", "merge-sync", "merge-sync-resolve", "merge-push"}

// 埋め込んだ ticket-light-v2 の定義は、定義の検査を誤りなしで通る。
func TestEmbeddedTicketLightV2PassesValidation(t *testing.T) { validateEmbedded(t, "ticket-light-v2") }

// ticket-light-v2 の資材は埋め込まれ、ハッシュの一覧に行がある。
func TestTicketLightV2MaterialsAreEmbeddedAndListed(t *testing.T) {
	sums := string(assets.Sums())
	for _, f := range ticketLightV2Materials {
		if _, err := fs.Stat(assets.FS, f); err != nil {
			t.Errorf("%s is not embedded: %v", f, err)
		}
		if !strings.Contains(sums, "  "+f+"\n") {
			t.Errorf("SHA256SUMS has no line for %s", f)
		}
	}
}

// ステップの集合は、ticket-light から、マージ前の確かめとその後ろの 6 つを除き、Codex のレビューのステップ（codex-review）を足したもの。
func TestTicketLightV2StepIDsAreTicketLightMinusTheMergeReviewPathPlusCodexReview(t *testing.T) {
	want := []string{"codex-review"}
	for _, id := range stepIDs(parseEmbedded(t, "ticket-light")) {
		if !slices.Contains(ticketLightV2RemovedSteps, id) {
			want = append(want, id)
		}
	}
	slices.Sort(want)
	if got := stepIDs(parseEmbedded(t, "ticket-light-v2")); !slices.Equal(got, want) {
		t.Errorf("ticket-light-v2 step ids = %v, want %v", got, want)
	}
}

// 差分の表に無いステップは、種類・遷移・with が ticket-light と一致する。違うのは、実装と直すステップ（implement・self-review-fix・fix。
// 指示文と、レビューへの行き先）・レビューのステップ（self-review）・品質ゲートと CI 待ち（quality・ci。つなぎのスクリプト）・
// レビュー待ち（review。ready の行き先）・人の判断待ち（review-human。文面）・PR の実状態の待ち（human-merge。文面）だけ。
// codex-review は ticket-light に無い。limits・facts と、models・efforts の main・quick も ticket-light と同じ。
func TestTicketLightV2StepsOutsideTheTableMatchTicketLight(t *testing.T) {
	light, v2 := parseEmbedded(t, "ticket-light"), parseEmbedded(t, "ticket-light-v2")
	inTable := map[string]bool{"implement": true, "self-review": true, "self-review-fix": true, "fix": true, "quality": true, "ci": true,
		"review": true, "review-human": true, "human-merge": true}
	for _, s := range v2.Steps {
		if s.ID == "codex-review" {
			continue
		}
		ls := light.Step(s.ID)
		if ls == nil {
			t.Fatalf("step %s is not in ticket-light", s.ID)
		}
		same := stepText(ls) == stepText(s)
		if inTable[s.ID] && same {
			t.Errorf("step %s is in the table of differences but equals ticket-light's", s.ID)
		}
		if !inTable[s.ID] && !same {
			t.Errorf("step %s is not in the table of differences but differs from ticket-light:\n--- ticket-light\n%s\n--- ticket-light-v2\n%s", s.ID, stepText(ls), stepText(s))
		}
		if s.Model != ls.Model || s.Effort != ls.Effort || s.PinEffort != ls.PinEffort {
			t.Errorf("step %s: model/effort/pin_effort differ from ticket-light", s.ID)
		}
	}
	lm, le := mainVars(t, light)
	vm, ve := mainVars(t, v2)
	if lm["main"] != vm["main"] || lm["quick"] != vm["quick"] || le["main"] != ve["main"] || le["quick"] != ve["quick"] {
		t.Errorf("models/efforts differ: %v %v, want %v %v", vm, ve, lm, le)
	}
	limits := func(wf *workflow.Workflow) string {
		var parts []string
		for _, l := range wf.Limits {
			parts = append(parts, fmt.Sprintf("%s=%v", l.Name, l.Value))
		}
		slices.Sort(parts)
		return strings.Join(parts, ",")
	}
	if got, want := limits(v2), limits(light); got != want {
		t.Errorf("limits = %s, want ticket-light's %s", got, want)
	}
}

// Codex のレビューのステップ（codex-review）は、flywheel が Codex を直接起動する llm のステップ（engine: codex）で、実装の pass・skip の先に在る。
// 完了（reviewed）・最後まで行えなかった（incomplete）・起動や実行の失敗（step_error）・時間切れ（step_timeout）・型に合わない出力（invalid_output）の
// どれでも、実行を失敗にせずレビューのステップ（self-review）へ進み、結果（codex）と報告（codex_report）を遷移で渡す。予算切れは遷移を持たない（既定の失敗）。
func TestTicketLightV2CodexReviewStepAlwaysGoesOnToTheReviewStep(t *testing.T) {
	v2 := parseEmbedded(t, "ticket-light-v2")
	s := v2.Step("codex-review")
	if s == nil || s.Kind != "llm" || s.Engine != "codex" || s.Prompt != "prompts/ticket-light-v2-codex-review.md" || s.Output != "schemas/ticket-light-v2-codex-review-result.json" || s.Session != "new" {
		t.Fatalf("codex-review = %+v", s)
	}
	for _, outcome := range []string{"pass", "skip"} {
		if tr := v2.Step("implement").OnFor(outcome); tr == nil || tr.Target != "codex-review" {
			t.Errorf("implement.%s = %s, want codex-review", outcome, transitionText(tr))
		}
	}
	for outcome, with := range map[string]string{
		"reviewed":       `codex="complete",codex_report=$steps.codex-review.report`,
		"incomplete":     `codex="incomplete",codex_report=$steps.codex-review.report`,
		"step_error":     `codex="step_error",codex_report=""`,
		"step_timeout":   `codex="step_timeout",codex_report=""`,
		"invalid_output": `codex="invalid_output",codex_report=""`,
	} {
		tr := s.OnFor(outcome)
		if tr == nil || tr.Target != "self-review" || bindingText(tr.With) != with {
			t.Errorf("codex-review.%s = %s, want self-review with %s", outcome, transitionText(tr), with)
		}
	}
	if tr := s.OnFor("budget_exhausted"); tr != nil {
		t.Errorf("codex-review routes budget_exhausted: %s", transitionText(tr))
	}
	// Codex のレビューへ入るのは実装からだけ（直しの後に Codex をもう 1 回走らせない）。
	for _, o := range v2.Steps {
		for _, e := range o.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target == "codex-review" && o.ID != "implement" {
					t.Errorf("%s.%s enters codex-review", o.ID, e.Outcome)
				}
			}
		}
	}
}

// レビューのステップ（self-review）は Claude のステップで、Codex の結果と報告を遷移（$edge）から受ける。プラグインのレビュー役の名前（reviewers）は渡さない。
// 直すステップ（self-review-fix・fix）からは、直しの後の確かめ（codex: skipped）として戻る。
// 指摘があれば直すステップへ 1 回だけ戻り（limits.self_review は 1）、尽きたら commit へ進む。指摘が無ければ commit へ進む。
func TestTicketLightV2ReviewStep(t *testing.T) {
	light, v2 := parseEmbedded(t, "ticket-light"), parseEmbedded(t, "ticket-light-v2")
	s := v2.Step("self-review")
	if s.Kind != "llm" || s.Engine == "codex" || s.Prompt != "prompts/ticket-light-v2-review.md" || s.Output != "schemas/ticket-light-v2-review-result.json" {
		t.Fatalf("self-review = kind %s engine %q prompt %s output %s", s.Kind, s.Engine, s.Prompt, s.Output)
	}
	if got := bindingText(s.With); !strings.Contains(got, "codex=$edge.codex,codex_report=$edge.codex_report") || !strings.Contains(got, `fix_threshold="medium"`) {
		t.Errorf("self-review with = %s", got)
	}
	for _, b := range s.With {
		if b.Name == "reviewers" || b.Name == "verifier" || b.Name == "codex_review" {
			t.Errorf("self-review still passes %s", b.Name)
		}
	}
	for _, from := range []string{"self-review-fix", "fix"} {
		if tr := v2.Step(from).OnFor("pass"); tr == nil || tr.Target != "self-review" || bindingText(tr.With) != `codex="skipped",codex_report=""` {
			t.Errorf("%s.pass = %s, want self-review as the recheck", from, transitionText(tr))
		}
	}
	for _, l := range v2.Limits {
		if l.Name == "self_review" && l.Value != 1 {
			t.Errorf("limits.self_review = %v, want 1", l.Value)
		}
	}
	for _, outcome := range []string{"findings", "clean", "incomplete"} {
		if got, want := transitionText(s.OnFor(outcome)), transitionText(light.Step("self-review").OnFor(outcome)); got != want {
			t.Errorf("self-review.%s = %s, want ticket-light's %s", outcome, got, want)
		}
	}
	if tr := s.OnFor("findings"); tr.Target != "self-review-fix" || tr.Limit != "self_review" || tr.Exhausted == nil || tr.Exhausted.Target != "commit" {
		t.Errorf("self-review findings = %s", transitionText(tr))
	}
}

// 品質ゲートと CI 待ちは、プラグインのスクリプトに頼らないつなぎのスクリプト（ticket-v2 と同じ）を呼び、結果ごとの行き先は ticket-light のまま。
// レビュー対応（respond）を除き、定義とそれが指す指示文に、プラグインの名前・プラグインのスクリプトの場所・プラグインのスキルへの参照が無い。
func TestTicketLightV2DoesNotDependOnThePluginExceptRespond(t *testing.T) {
	light, v2, std := parseEmbedded(t, "ticket-light"), parseEmbedded(t, "ticket-light-v2"), parseEmbedded(t, "ticket-v2")
	for _, id := range []string{"quality", "ci"} {
		s := v2.Step(id)
		if s.Run != std.Step(id).Run || s.Run == light.Step(id).Run {
			t.Errorf("%s runs %s, want ticket-v2's %s", id, s.Run, std.Step(id).Run)
		}
		for _, e := range light.Step(id).On {
			if got, want := transitionText(s.OnFor(e.Outcome)), transitionText(e.T); got != want {
				t.Errorf("%s.%s = %s, want ticket-light's %s", id, e.Outcome, got, want)
			}
		}
	}
	for _, s := range v2.Steps {
		if s.ID == "respond" {
			continue
		}
		if s.Agent != "" {
			t.Errorf("%s names the plugin agent %s", s.ID, s.Agent)
		}
		if s.Prompt == "" {
			continue
		}
		p := readPrompt(t, strings.TrimPrefix(s.Prompt, "prompts/"))
		for _, w := range []string{"claude-harness:", "claude-harness-run", "HARNESS_SCRIPTS_DIR", "/quality-check", "/codex-review", "/pr-review-respond", "/commit` スキルを使"} {
			if s.ID == "commit" && w == "/commit` スキルを使" {
				continue // commit の指示文は「/commit スキルは使いません」と書くだけ
			}
			if strings.Contains(p, w) {
				t.Errorf("%s: %s contains %q", s.ID, s.Prompt, w)
			}
		}
	}
	for _, s := range v2.Steps {
		if strings.HasPrefix(s.Prompt, "prompts/ticket-light-v2-") && strings.Contains(readPrompt(t, strings.TrimPrefix(s.Prompt, "prompts/")), "claude-harness") {
			t.Errorf("%s: the ticket-light-v2 prompt %s mentions claude-harness", s.ID, s.Prompt)
		}
	}
}

// 宛先へ入れるステップ（pull-request の land）は land の 1 つだけで、入れる先頭はレビュー待ちの land の答えに添えられた
// 承認の先頭（$gate.approved_ref）だけから受ける。ステップの出力（reviewed_head など）から先頭を受ける land は無い。
// llm のステップに PR を入れる許し（allow_pr_merge）は無く、マージ前の確かめのプロンプト・型を指すステップも無い。
func TestTicketLightV2LandsOnlyTheHeadApprovedAtTheReviewGate(t *testing.T) {
	v2 := parseEmbedded(t, "ticket-light-v2")
	var lands []string
	for _, s := range v2.Steps {
		if s.Kind == "pull-request" && s.Action == workflow.PRActionLand {
			lands = append(lands, s.ID)
			for _, b := range s.With {
				if b.Name == "approved_ref" && (b.Value.Ref == nil || b.Value.Ref.Kind != workflow.RefEdge) {
					t.Errorf("%s takes approved_ref from %v, want $edge.approved_ref", s.ID, b.Value)
				}
				if b.Name == "forbid_default_base" {
					t.Errorf("%s uses the forbid_default_base exception", s.ID)
				}
			}
		}
		if s.AllowPRMerge {
			t.Errorf("%s allows gh pr merge", s.ID)
		}
		if strings.Contains(s.Prompt, "merge-review") || strings.Contains(s.Output, "merge-review") || strings.Contains(s.Prompt, "ticket-merge") {
			t.Errorf("%s points at the merge review materials (%s / %s)", s.ID, s.Prompt, s.Output)
		}
		for _, e := range s.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target != "land" {
					continue
				}
				if s.ID != "review" || e.Outcome != "land" || bindingText(tr.With) != "approved_ref=$gate.approved_ref" {
					t.Errorf("%s.%s enters land with %q; only review.land with $gate.approved_ref may", s.ID, e.Outcome, bindingText(tr.With))
				}
			}
		}
	}
	if !slices.Equal(lands, []string{"land"}) {
		t.Errorf("land steps = %v, want only land", lands)
	}
	// レビュー待ちの land は ticket-light と同じ遷移。ready は宛先へ入れるステップへ進まず、PR の実状態の待ちへ進む。
	light := parseEmbedded(t, "ticket-light")
	if got, want := transitionText(v2.Step("review").OnFor("land")), transitionText(light.Step("review").OnFor("land")); got != want {
		t.Errorf("review.land = %s, want ticket-light's %s", got, want)
	}
	if tr := v2.Step("review").OnFor("ready"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "human-merge" {
		t.Errorf("review.ready = %s, want the human-merge gate", transitionText(tr))
	}
	if got, want := stepText(v2.Step("land")), stepText(light.Step("land")); got != want {
		t.Errorf("land differs from ticket-light:\n%s\n---\n%s", got, want)
	}
}

// レビューのプロンプトは、前のステップの Codex の結果（inputs.codex）で手順を分ける。Codex が完了していれば指摘を分けるだけで、
// Claude のレビュー役を呼ばない。使えなかったときだけ flywheel の定義のレビュー役（@名前）に代え、使えないことでは失敗にしない。
// 直しの後は確かめだけ。どの目で見たかと代えた理由を返させる。このステップから Codex を起動しない。
func TestTicketLightV2ReviewPromptFallsBackToClaudeReviewers(t *testing.T) {
	p := readPrompt(t, "ticket-light-v2-review.md")
	for _, terms := range [][]string{
		{"`inputs.codex`", "`inputs.codex_report`"},
		{"このステップから Codex を起動しない"},
		{"`complete`", "「Codex の指摘を分ける」だけ"},
		{"自分でレビューし直さない", "Claude のレビュー役は呼ばず"},
		{"`reviewed_by` は `codex`", "`fallback_reason` は空文字"},
		{"そのほか", "`incomplete`", "`step_error`", "`step_timeout`", "`invalid_output`"},
		{"失敗にしない", "`incomplete` にしない"},
		{"`reviewed_by` は `claude`", "`codex_review` は `partial`", "`failed`"},
		{"`fallback_reason`", "代えた理由", "空にしない"},
		{"@code-reviewer", "@design-reviewer", "`subagent_type`", "同時に起動", "`run_in_background: false`"},
		{"`skipped`", "「直しの後の確かめ」だけ", "Claude のレビュー役は呼ばない"},
		{"`reviewed_by` は `recheck`", "`codex_review` は `skipped`"},
		{"ファイルを変更しない", "コミットしない", "push しない"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-light-v2-review.md has all of %q", terms)
		}
	}
	for _, w := range []string{"finding-verifier", "inputs.verifier", "inputs.codex_review", "inputs.reviewers", "harness.attempt", "gh pr merge", "claude-harness"} {
		if strings.Contains(p, w) {
			t.Errorf("ticket-light-v2-review.md contains %q", w)
		}
	}
}

// Codex のレビューのプロンプトは、変更を書かず、指摘を重さで間引かずに、報告を JSON の文字列で返させる。
// 出力の型は、outcome・summary・report の 3 つを必須にし、ほかの欄を許さない。
func TestTicketLightV2CodexReviewPromptAndSchema(t *testing.T) {
	p := readPrompt(t, "ticket-light-v2-codex-review.md")
	for _, terms := range [][]string{
		{"変更を書かず", "コミット・push・マージをしません"},
		{"別のエージェントやレビュー用の CLI を呼びません"},
		{"重さで間引かずに全件"},
		{"`report`", "JSON の文字列"},
		{`"findings"`, `"unverified"`},
		{"`outcome`", "`reviewed`"},
		{"`incomplete`", "最後まで行えなかった"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-light-v2-codex-review.md has all of %q", terms)
		}
	}
	sch := compileSchema(t, "ticket-light-v2-codex-review-result.json")
	ok := map[string]any{"outcome": "reviewed", "summary": "s", "report": `{"findings":[],"unverified":[]}`}
	if err := sch.Validate(jsonValue(t, ok)); err != nil {
		t.Errorf("rejected: %v", err)
	}
	for name, doc := range map[string]map[string]any{
		"no report":       {"outcome": "reviewed", "summary": "s"},
		"unknown outcome": {"outcome": "clean", "summary": "s", "report": ""},
		"extra field":     {"outcome": "reviewed", "summary": "s", "report": "", "findings": []any{}},
	} {
		if err := sch.Validate(jsonValue(t, doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func lightV2Review(reviewedBy, reason, codex, outcome string) map[string]any {
	findings := []any{}
	if outcome == "findings" {
		findings = []any{map[string]any{"file": "a.go", "line": 1, "severity": "high", "claim": "c", "evidence": "e", "source": "codex"}}
	}
	selfReview := "complete"
	if outcome == "incomplete" {
		selfReview = "incomplete"
	}
	return map[string]any{"outcome": outcome, "self_review": selfReview, "reviewed_by": reviewedBy, "fallback_reason": reason, "codex_review": codex,
		"summary": "s", "findings": findings, "residual_findings": []any{}, "unverified": []any{}}
}

// jsonValue は v を JSON にして読み直す（型の検査へ渡す形にする）。
func jsonValue(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// 出力の型は、どの目で見たか（reviewed_by）と代えた理由（fallback_reason）を必須にする。outcome と findings・self_review の
// 組み合わせの縛りは self-review-result.json と同じ。最上位に allOf・anyOf・oneOf を持たない（claude の API が断る。#1633）。
func TestTicketLightV2ReviewResultSchema(t *testing.T) {
	sch := compileSchema(t, "ticket-light-v2-review-result.json")
	for name, doc := range map[string]map[string]any{
		"codex findings":  lightV2Review("codex", "", "complete", "findings"),
		"codex clean":     lightV2Review("codex", "", "complete", "clean"),
		"claude fallback": lightV2Review("claude", "codex_usage_limit: 利用の上限", "failed", "clean"),
		"claude partial":  lightV2Review("claude", "部分の結果", "partial", "findings"),
		"recheck":         lightV2Review("recheck", "", "skipped", "clean"),
		"incomplete":      lightV2Review("claude", "codex が無い", "failed", "incomplete"),
	} {
		if err := sch.Validate(jsonValue(t, doc)); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
	bad := map[string]func(map[string]any){
		"no reviewed_by":       func(d map[string]any) { delete(d, "reviewed_by") },
		"no fallback_reason":   func(d map[string]any) { delete(d, "fallback_reason") },
		"unknown reviewed_by":  func(d map[string]any) { d["reviewed_by"] = "both" },
		"codex_review off":     func(d map[string]any) { d["codex_review"] = "off" },
		"findings but empty":   func(d map[string]any) { d["outcome"] = "findings" },
		"clean but incomplete": func(d map[string]any) { d["self_review"] = "incomplete" },
		"extra field":          func(d map[string]any) { d["verifier"] = "none" },
	}
	for name, mutate := range bad {
		d := lightV2Review("codex", "", "complete", "clean")
		mutate(d)
		if err := sch.Validate(jsonValue(t, d)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	raw, err := fs.ReadFile(assets.FS, "workflows/schemas/ticket-light-v2-review-result.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"allOf"`, `"anyOf"`, `"oneOf"`} {
		if strings.Contains(string(raw), k) {
			t.Errorf("the schema uses %s", k)
		}
	}
}

// ticket-light の定義・プロンプト・出力の型は、ticket-light-v2 を足しても変えていない（ticket-light は新しい資材を指さない）。
func TestTicketLightDoesNotPointAtTheV2Materials(t *testing.T) {
	for _, id := range []string{"ticket-light", "ticket-light-codex", "ticket-light-codex-claude-review", "ticket", "ticket-v2"} {
		for _, s := range parseEmbedded(t, id).Steps {
			if strings.Contains(s.Prompt, "ticket-light-v2") || strings.Contains(s.Output, "ticket-light-v2") {
				t.Errorf("%s.%s points at %s / %s", id, s.ID, s.Prompt, s.Output)
			}
		}
	}
}
