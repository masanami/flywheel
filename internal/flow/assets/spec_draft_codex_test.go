package assets_test

// 下書きづくり spec-draft-codex（主が Codex）の定義・指示文・出力の型の試験。
// 批評役は会社の違う 2 人（1 人目 consistency が Codex、2 人目 implementability が Claude。代わりは Codex）。

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/masanami/flywheel/internal/flow/assets"
)

func specDraftCodex(t *testing.T) specDraftDef {
	t.Helper()
	var d specDraftDef
	if err := yaml.Unmarshal(readEmbedded(t, "spec-draft-codex.yaml"), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func specDraftCodexStep(t *testing.T, id string) map[string]any {
	t.Helper()
	st, ok := specDraftCodex(t).Steps[id]
	if !ok {
		t.Fatalf("spec-draft-codex has no step %q", id)
	}
	return st
}

// 定義の検査（読み込み・遷移の行き先・出力の型の写し）を通る。
func TestEmbeddedSpecDraftCodexPassesValidation(t *testing.T) {
	validateEmbedded(t, "spec-draft-codex")
}

// 批評役は 2 人（consistency・implementability）。代わりは implementability-fallback。testability は無い。
func TestSpecDraftCodexHasTwoCriticsAndAFallback(t *testing.T) {
	var ids []string
	for id := range specDraftCodex(t).Steps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	want := []string{"consistency", "critique", "final-questions", "fix", "implementability", "implementability-fallback", "write"}
	if !slices.Equal(ids, want) {
		t.Errorf("steps = %v, want %v", ids, want)
	}
	data := string(readEmbedded(t, "spec-draft-codex.yaml"))
	w, c := strings.Index(data, "\n  write:"), strings.Index(data, "\n  consistency:")
	if w < 0 || c < 0 || w > c {
		t.Errorf("write must be declared first (write at %d, consistency at %d)", w, c)
	}
}

// 1 人目は Codex の gpt-6.3-astra・medium、2 人目は engine: claude の fable・medium。道具は読むものだけ。代わりは 1 人目と同じ Codex。
func TestSpecDraftCodexCriticsAreFromDifferentCompaniesAndTheSecondOnlyReads(t *testing.T) {
	d := specDraftCodex(t)
	for _, c := range []struct {
		name      string
		got, want any
	}{
		{"models.main", d.Models["main"], "gpt-6.3-astra"},
		{"models.critic", d.Models["critic"], "gpt-6.3-astra"},
		{"models.second", d.Models["second"], "fable"},
		{"efforts.main", d.Efforts["main"], "xhigh"},
		{"efforts.critic", d.Efforts["critic"], "medium"},
		{"limits.budget_usd", d.Limits["budget_usd"], 15.0},
		{"limits.corrections", d.Limits["corrections"], 2.0},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %#v, want %#v", c.name, c.got, c.want)
		}
	}
	for id, want := range map[string]struct{ engine, model, effort string }{
		"write":                     {"codex", "$models.main", "$efforts.main"},
		"consistency":               {"codex", "$models.critic", "$efforts.critic"},
		"implementability":          {"claude", "$models.second", "$efforts.critic"},
		"implementability-fallback": {"codex", "$models.critic", "$efforts.critic"},
		"critique":                  {"codex", "$models.main", "$efforts.main"},
		"fix":                       {"codex", "$models.main", "$efforts.main"},
		"final-questions":           {"codex", "$models.main", "$efforts.main"},
	} {
		st := specDraftCodexStep(t, id)
		if st["kind"] != "llm" || st["engine"] != want.engine || st["model"] != want.model || st["effort"] != want.effort || st["session"] != "new" {
			t.Errorf("%s = kind %v engine %v model %v effort %v session %v, want llm %s %s %s new", id, st["kind"], st["engine"], st["model"], st["effort"], st["session"], want.engine, want.model, want.effort)
		}
	}
	// 2 人目の道具は読むものだけ（下書きや対象のリポジトリを書き換えさせない）。Codex のステップは道具を宣言しない（読み取り専用で起動される）。
	got := stringList(t, specDraftCodexStep(t, "implementability")["tools"])
	slices.Sort(got)
	if !slices.Equal(got, []string{"Glob", "Grep", "Read"}) {
		t.Errorf("implementability tools = %v, want Glob Grep Read", got)
	}
	for id, st := range specDraftCodex(t).Steps {
		if _, ok := st["tools"]; ok && id != "implementability" {
			t.Errorf("%s declares tools; only the Claude critic does", id)
		}
	}
}

// 2 人目が使えない 4 つの結果は代わりの批評へ、予算切れは既定のまま。2 人目の指摘は遷移の with（$edge）で振り分けへ渡す。直しは 2 回で、使い切ったら最後の振り分け。
func TestSpecDraftCodexTransitions(t *testing.T) {
	d := specDraftCodex(t)
	on := func(id string) map[string]any { return d.Steps[id]["on"].(map[string]any) }
	if got := on("write")["failure"]; !reflect.DeepEqual(got, map[string]any{"fail": "write_failed"}) {
		t.Errorf("write.on.failure = %#v", got)
	}
	if got := on("write")["ok"].(map[string]any)["goto"]; got != "consistency" {
		t.Errorf("write.on.ok goto = %v", got)
	}
	if got := on("consistency"); got["ok"] != "implementability" || !reflect.DeepEqual(got["failure"], map[string]any{"fail": "critique_failed"}) {
		t.Errorf("consistency.on = %#v", got)
	}
	second := on("implementability")
	for _, outcome := range []string{"failure", "step_error", "step_timeout", "invalid_output"} {
		if second[outcome] != "implementability-fallback" {
			t.Errorf("implementability.on.%s = %#v, want implementability-fallback", outcome, second[outcome])
		}
	}
	if _, ok := second["budget_exhausted"]; ok {
		t.Error("implementability must leave budget_exhausted at the default (a failure)")
	}
	okSecond := second["ok"].(map[string]any)
	if okSecond["goto"] != "critique" || okSecond["with"].(map[string]any)["second_findings"] != "$steps.implementability.findings" || okSecond["with"].(map[string]any)["second_by"] != "claude" {
		t.Errorf("implementability.on.ok = %#v", okSecond)
	}
	okFallback := on("implementability-fallback")["ok"].(map[string]any)
	if okFallback["goto"] != "critique" || okFallback["with"].(map[string]any)["second_findings"] != "$steps.implementability-fallback.findings" || okFallback["with"].(map[string]any)["second_by"] != "codex-fallback" {
		t.Errorf("implementability-fallback.on.ok = %#v", okFallback)
	}
	for _, outcome := range []string{"failure", "step_error", "step_timeout", "invalid_output"} {
		if got := on("implementability-fallback")[outcome]; !reflect.DeepEqual(got, map[string]any{"fail": "critique_failed"}) {
			t.Errorf("implementability-fallback.on.%s = %#v, want fail critique_failed", outcome, got)
		}
	}
	if !reflect.DeepEqual(on("critique")["ok"], map[string]any{"done": "drafted"}) {
		t.Errorf("critique.on.ok = %#v", on("critique")["ok"])
	}
	fix := on("critique")["fix"].(map[string]any)
	if fix["goto"] != "fix" || fix["limit"] != "corrections" || fix["exhausted"].(map[string]any)["goto"] != "final-questions" {
		t.Errorf("critique.on.fix = %#v", fix)
	}
	if got := on("fix")["ok"].(map[string]any); got["goto"] != "consistency" || got["with"].(map[string]any)["after_fix"] != "true" || got["with"].(map[string]any)["changes"] != "$steps.fix.changes" {
		t.Errorf("fix.on.ok = %#v, want back to consistency with the changes", got)
	}
	final := on("final-questions")
	if !reflect.DeepEqual(final["ok"], map[string]any{"done": "drafted"}) || !reflect.DeepEqual(final["fix"], map[string]any{"fail": "critique_failed"}) {
		t.Errorf("final-questions.on = %#v", final)
	}
}

// facts: spec_questions・spec_unasked は振り分け（critique・final-questions）から、spec_step_summary は外した testability を含まず、足した代わりを含む。
func TestSpecDraftCodexFacts(t *testing.T) {
	d := specDraftCodex(t)
	if got, want := d.Facts["spec_questions"], []string{"$steps.critique.questions", "$steps.final-questions.questions"}; !slices.Equal(got, want) {
		t.Errorf("spec_questions = %v, want %v", got, want)
	}
	if got, want := d.Facts["spec_unasked"], []string{"$steps.critique.unasked", "$steps.final-questions.unasked"}; !slices.Equal(got, want) {
		t.Errorf("spec_unasked = %v, want %v", got, want)
	}
	want := []string{"$steps.write.summary", "$steps.consistency.summary", "$steps.implementability.summary", "$steps.implementability-fallback.summary", "$steps.critique.summary", "$steps.fix.summary", "$steps.final-questions.summary"}
	if got := d.Facts["spec_step_summary"]; !slices.Equal(got, want) {
		t.Errorf("spec_step_summary = %v, want %v", got, want)
	}
}

// ステップが指す指示文と出力の型、受け取る入力。
func TestSpecDraftCodexStepFiles(t *testing.T) {
	for id, files := range map[string][2]string{
		"write":                     {"prompts/spec-draft-codex-write.md", "schemas/spec-draft-codex-write-changes.json"},
		"consistency":               {"prompts/spec-draft-codex-critique-first.md", "schemas/spec-draft-review-first.json"},
		"implementability":          {"prompts/spec-draft-codex-critique-second.md", "schemas/spec-draft-codex-review.json"},
		"implementability-fallback": {"prompts/spec-draft-codex-critique-second.md", "schemas/spec-draft-codex-review.json"},
		"critique":                  {"prompts/spec-draft-codex-triage.md", "schemas/spec-draft-triage-v3.json"},
		"final-questions":           {"prompts/spec-draft-codex-triage.md", "schemas/spec-draft-triage-v3.json"},
		"fix":                       {"prompts/spec-draft-codex-fix.md", "schemas/spec-draft-codex-fix-result.json"},
	} {
		st := specDraftCodexStep(t, id)
		if st["prompt"] != files[0] || st["output"] != files[1] {
			t.Errorf("%s prompt %v output %v, want %v", id, st["prompt"], st["output"], files)
		}
		with, _ := st["with"].(map[string]any)
		for _, name := range []string{"draft_file", "brief_file", "repo_dir", "base_path", "challenge_id"} {
			if with[name] != "$inputs."+name {
				t.Errorf("%s with.%s = %v, want $inputs.%s", id, name, with[name], name)
			}
		}
		for _, ref := range []string{"$inputs.repo_dir", "$inputs.brief_dir"} {
			if !slices.Contains(stringList(t, st["add_dirs"]), ref) {
				t.Errorf("%s add_dirs lacks %s", id, ref)
			}
		}
	}
	if err := assets.CheckSums(assets.FS, assets.Sums()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"spec-draft-codex.yaml", "prompts/spec-draft-codex-write.md", "prompts/spec-draft-codex-critique-first.md", "prompts/spec-draft-codex-critique-second.md",
		"prompts/spec-draft-codex-triage.md", "prompts/spec-draft-codex-fix.md", "schemas/spec-draft-codex-write-changes.json", "schemas/spec-draft-codex-fix-result.json",
		"schemas/spec-draft-codex-review.json",
	} {
		readEmbedded(t, name)
		if !strings.Contains(string(assets.Sums()), "  workflows/"+name+"\n") {
			t.Errorf("SHA256SUMS does not list workflows/%s", name)
		}
	}
}

// 下書きを書くステップは、書き終えるときの確認項目の自己点検を行う。直すステップも同じ。
func TestSpecDraftCodexWriteAndFixPromptsSelfCheckTheCriteria(t *testing.T) {
	checkPhrases(t, "spec-draft-codex-write.md", []phraseCase{
		{"self-check", []string{"書き終えるときの自己点検", "確認項目の決まり", "自分で見直して整える"}},
		{"self-check-items", []string{"1 行 1 主張", "「## 検証方法」に残したか", "独立に変更・撤回できる振る舞い", "合否を決められない曖昧な行"}},
		{"returns", []string{"`started_from`", "`existing`", "`new`"}},
		{"returns-changes", []string{"`changes`", "直した所の一覧", "新しく書いたとき"}},
	})
	checkPhrases(t, "spec-draft-codex-fix.md", []phraseCase{
		{"self-check", []string{"書き終えるときに", "自分で見直して整える"}},
		{"returns-changes", []string{"changes = 直した所の一覧", "section", "point"}},
		{"copies", []string{"prior_questions = 受け取った prior_questions をそのまま写す", "unasked = 受け取った prior_unasked をそのまま写す"}},
	})
}

// Codex 版の write・fix の出力の型は、runtime が保存に使う edits と、次の批評へ渡す changes などを両方持つ。
func TestSpecDraftCodexWriteAndFixSchemas(t *testing.T) {
	w := specDraftSchema(t, "spec-draft-codex-write-changes.json")
	base := func() map[string]any {
		return map[string]any{"outcome": "ok", "summary": "要約", "draft_markdown": "", "edits": []any{map[string]any{"before": "a", "after": "b"}},
			"started_from": "existing", "changes": []any{map[string]any{"section": "背景", "point": "直した"}}, "unasked": []any{}, "questions": []any{}}
	}
	if err := validateJSON(t, w, base()); err != nil {
		t.Errorf("write must accept: %v", err)
	}
	bad := base()
	bad["unasked"] = []any{map[string]any{"kind": "minor", "section": "s", "point": "p", "note": ""}}
	if validateJSON(t, w, bad) == nil {
		t.Error("write must reject a non-empty unasked")
	}
	bad = base()
	delete(bad, "started_from")
	if validateJSON(t, w, bad) == nil {
		t.Error("write must require started_from")
	}
	f := specDraftSchema(t, "spec-draft-codex-fix-result.json")
	fix := map[string]any{"outcome": "ok", "summary": "要約", "draft_markdown": "", "edits": []any{map[string]any{"before": "a", "after": "b"}},
		"changes": []any{map[string]any{"section": "背景", "point": "直した"}}, "unasked": []any{}, "prior_questions": []any{}}
	if err := validateJSON(t, f, fix); err != nil {
		t.Errorf("fix must accept: %v", err)
	}
	delete(fix, "changes")
	if validateJSON(t, f, fix) == nil {
		t.Error("fix must require changes")
	}
}
