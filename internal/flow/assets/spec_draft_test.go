package assets_test

// 下書きづくりのフロー spec-draft の定義・指示文・出力の型の試験。
// 定義の中身は YAML をそのまま読んで確かめる（読み込みの検査は TestEmbeddedSpecDraftPassesValidation が持つ）。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

type specDraftDef struct {
	ID      string                    `yaml:"id"`
	Inputs  map[string]map[string]any `yaml:"inputs"`
	Models  map[string]string         `yaml:"models"`
	Efforts map[string]string         `yaml:"efforts"`
	Limits  map[string]float64        `yaml:"limits"`
	Facts   map[string][]string       `yaml:"facts"`
	Steps   map[string]map[string]any `yaml:"steps"`
}

func readEmbedded(t *testing.T, name string) []byte {
	t.Helper()
	data, err := fs.ReadFile(assets.FS, "workflows/"+name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func specDraft(t *testing.T) specDraftDef {
	t.Helper()
	var d specDraftDef
	if err := yaml.Unmarshal(readEmbedded(t, "spec-draft.yaml"), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// specDraftStep は spec-draft のステップ id の定義を返す。
func specDraftStep(t *testing.T, id string) map[string]any {
	t.Helper()
	st, ok := specDraft(t).Steps[id]
	if !ok {
		t.Fatalf("spec-draft has no step %q", id)
	}
	return st
}

func stringList(t *testing.T, v any) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("%#v is not a list", v)
	}
	var out []string
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			t.Fatalf("%#v is not a string", e)
		}
		out = append(out, s)
	}
	return out
}

// AC-145
func TestEmbeddedSpecDraftPassesValidation(t *testing.T) {
	validateEmbedded(t, "spec-draft")
}

var specDraftStepIDs = []string{"critique-claude", "critique-codex", "critique-fallback", "fix", "triage", "triage-final", "write"}

// AC-146: 批評役は 2 人（1 人目の critique-claude と、2 人目の critique-codex。代わりは critique-fallback）。
func TestSpecDraftHasWriteTwoCriticsFallbackTriageFixAndFinalTriage(t *testing.T) {
	var ids []string
	for id := range specDraft(t).Steps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, specDraftStepIDs) {
		t.Errorf("steps = %v, want %v", ids, specDraftStepIDs)
	}
}

// 先頭のステップは write（YAML の並びの最初が開始ステップ）。
func TestSpecDraftStartsWithWrite(t *testing.T) {
	data := readEmbedded(t, "spec-draft.yaml")
	w, c := bytes.Index(data, []byte("\n  write:")), bytes.Index(data, []byte("\n  critique-claude:"))
	if w < 0 || c < 0 || w > c {
		t.Errorf("write must be declared before critique-claude (write at %d, critique-claude at %d)", w, c)
	}
}

// AC-147: Claude のステップは claude、2 人目だけが engine: codex。
func TestSpecDraftEnginesAreClaudeExceptTheSecondCritic(t *testing.T) {
	for id, st := range specDraft(t).Steps {
		if st["kind"] != "llm" {
			t.Errorf("%s kind = %v, want llm", id, st["kind"])
		}
		engine, _ := st["engine"].(string)
		if id == "critique-codex" {
			if engine != "codex" {
				t.Errorf("critique-codex engine = %q, want codex", engine)
			}
		} else if engine != "" {
			t.Errorf("%s engine = %q, want the default (claude)", id, engine)
		}
	}
}

// AC-148〜AC-151: 遷移。2 人目が使えない 4 つの結果は代わりの批評へ、2 人目の指摘は遷移の with（$edge）で振り分けへ渡す。
func TestSpecDraftTransitions(t *testing.T) {
	d := specDraft(t)
	writeOn := d.Steps["write"]["on"].(map[string]any)
	if got := writeOn["failure"]; !reflect.DeepEqual(got, map[string]any{"fail": "write_failed"}) {
		t.Errorf("write.on.failure = %#v", got)
	}
	if got := writeOn["ok"].(map[string]any)["goto"]; got != "critique-claude" {
		t.Errorf("write.on.ok goto = %v, want critique-claude", got)
	}
	if got := d.Steps["critique-claude"]["on"].(map[string]any); got["ok"] != "critique-codex" || !reflect.DeepEqual(got["failure"], map[string]any{"fail": "critique_failed"}) {
		t.Errorf("critique-claude.on = %#v", got)
	}
	codexOn := d.Steps["critique-codex"]["on"].(map[string]any)
	for _, outcome := range []string{"failure", "step_error", "step_timeout", "invalid_output"} {
		if codexOn[outcome] != "critique-fallback" {
			t.Errorf("critique-codex.on.%s = %#v, want critique-fallback", outcome, codexOn[outcome])
		}
	}
	if _, ok := codexOn["budget_exhausted"]; ok {
		t.Error("critique-codex must leave budget_exhausted at the default (a failure)")
	}
	okCodex := codexOn["ok"].(map[string]any)
	if okCodex["goto"] != "triage" || okCodex["with"].(map[string]any)["second_findings"] != "$steps.critique-codex.findings" {
		t.Errorf("critique-codex.on.ok = %#v", okCodex)
	}
	okFallback := d.Steps["critique-fallback"]["on"].(map[string]any)["ok"].(map[string]any)
	if okFallback["goto"] != "triage" || okFallback["with"].(map[string]any)["second_findings"] != "$steps.critique-fallback.findings" {
		t.Errorf("critique-fallback.on.ok = %#v", okFallback)
	}
	if got := d.Steps["critique-fallback"]["on"].(map[string]any)["failure"]; !reflect.DeepEqual(got, map[string]any{"fail": "critique_failed"}) {
		t.Errorf("critique-fallback.on.failure = %#v", got)
	}
	triageOn := d.Steps["triage"]["on"].(map[string]any)
	if !reflect.DeepEqual(triageOn["ok"], map[string]any{"done": "drafted"}) {
		t.Errorf("triage.on.ok = %#v", triageOn["ok"])
	}
	fixOn := triageOn["fix"].(map[string]any)
	if fixOn["goto"] != "fix" || fixOn["limit"] != "corrections" || fixOn["exhausted"].(map[string]any)["goto"] != "triage-final" {
		t.Errorf("triage.on.fix = %#v, want goto fix limited by corrections and exhausted into triage-final", fixOn)
	}
	if d.Limits["corrections"] != 2 {
		t.Errorf("limits.corrections = %v, want 2", d.Limits["corrections"])
	}
	if got := d.Steps["fix"]["on"].(map[string]any)["ok"].(map[string]any)["goto"]; got != "critique-claude" {
		t.Errorf("fix.on.ok goto = %v, want critique-claude", got)
	}
	finalOn := d.Steps["triage-final"]["on"].(map[string]any)
	if !reflect.DeepEqual(finalOn["ok"], map[string]any{"done": "drafted"}) || !reflect.DeepEqual(finalOn["fix"], map[string]any{"fail": "critique_failed"}) {
		t.Errorf("triage-final.on = %#v", finalOn)
	}
}

// AC-152
func TestSpecDraftSessionsAreNew(t *testing.T) {
	for _, id := range specDraftStepIDs {
		if got := specDraftStep(t, id)["session"]; got != "new" {
			t.Errorf("%s session = %v, want new", id, got)
		}
	}
}

// facts: spec_questions・spec_step_summary は残し、spec_unasked を足す。
func TestSpecDraftDeclaresSpecQuestionsUnaskedAndStepSummaryFacts(t *testing.T) {
	d := specDraft(t)
	var names []string
	for name := range d.Facts {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"spec_questions", "spec_step_summary", "spec_unasked"}; !slices.Equal(names, want) {
		t.Errorf("facts = %v, want %v", names, want)
	}
	if got, want := d.Facts["spec_questions"], []string{"$steps.triage.questions", "$steps.triage-final.questions"}; !slices.Equal(got, want) {
		t.Errorf("spec_questions = %v, want %v", got, want)
	}
	if got, want := d.Facts["spec_unasked"], []string{"$steps.triage.unasked", "$steps.triage-final.unasked"}; !slices.Equal(got, want) {
		t.Errorf("spec_unasked = %v, want %v", got, want)
	}
	if got := d.Facts["spec_step_summary"]; got[0] != "$steps.write.summary" || !slices.Contains(got, "$steps.triage.summary") {
		t.Errorf("spec_step_summary = %v, want write first and triage included", got)
	}
}

// 批評の 3 つ（1 人目・2 人目・代わり）は、モデルと強さが決まっている。write・振り分け・直しは opus・high のまま。実行の上限も変えない。
func TestSpecDraftKeepsMainModelEffortBudgetAndSetsTheCriticModels(t *testing.T) {
	d := specDraft(t)
	for _, c := range []struct {
		name      string
		got, want any
	}{
		{"models.main", d.Models["main"], "opus"},
		{"efforts.main", d.Efforts["main"], "high"},
		{"models.critic (claude fable)", d.Models["critic"], "fable"},
		{"efforts.critic", d.Efforts["critic"], "medium"},
		{"models.codex", d.Models["codex"], "gpt-6.3-astra"},
		{"limits.budget_usd", d.Limits["budget_usd"], 15.0},
		{"write budget_usd", specDraftStep(t, "write")["budget_usd"], 10},
		{"write timeout", specDraftStep(t, "write")["timeout"], "30m"},
		{"fix budget_usd", specDraftStep(t, "fix")["budget_usd"], 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("got %#v, want %#v", c.got, c.want)
			}
		})
	}
	for _, id := range []string{"critique-claude", "critique-codex", "critique-fallback"} {
		st := specDraftStep(t, id)
		wantModel := "$models.critic"
		if id == "critique-codex" {
			wantModel = "$models.codex"
		}
		if st["model"] != wantModel || st["effort"] != "$efforts.critic" {
			t.Errorf("%s model %v effort %v, want %s and $efforts.critic", id, st["model"], st["effort"], wantModel)
		}
		if st["budget_usd"] != 3 || st["timeout"] != "15m" {
			t.Errorf("%s budget_usd %v timeout %v, want 3 and 15m (same as spec-draft-codex)", id, st["budget_usd"], st["timeout"])
		}
	}
	for _, id := range []string{"write", "triage", "triage-final", "fix"} {
		st := specDraftStep(t, id)
		if st["model"] != "$models.main" || st["effort"] != "$efforts.main" {
			t.Errorf("%s model %v effort %v, want the main variables (opus・high)", id, st["model"], st["effort"])
		}
	}
}

// 共有の型（spec-draft-v2 も使う）の値を固定する。critique の型は、問いに題名と読む文を足したときに変えた（docs/features/spec-draft-questions.md の要件 1）。write の型は変えない。
func TestSpecDraftOutputSchemaHashesAreUnchanged(t *testing.T) {
	for name, want := range map[string]string{
		"schemas/spec-draft-critique.json": "d4d44ac1236e31f98bf6088d66fa668a068722c3df533716f5ea719b1edebf67",
		"schemas/spec-draft-write.json":    "68955d08d8de0530c4f6e893a9c589530b074dfa61540d95af74881435dfe59a",
	} {
		sum := sha256.Sum256(readEmbedded(t, name))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s sha256 = %s, want %s", name, got, want)
		}
		if !strings.Contains(string(assets.Sums()), want+"  workflows/"+name+"\n") {
			t.Errorf("SHA256SUMS does not list workflows/%s with %s", name, want)
		}
	}
}

// AC-154・AC-155
func TestSpecDraftStepsAddRepoDirAndBriefDir(t *testing.T) {
	for _, c := range []struct{ name, ref string }{{"AC-154", "$inputs.repo_dir"}, {"AC-155", "$inputs.brief_dir"}} {
		t.Run(c.name, func(t *testing.T) {
			for _, id := range specDraftStepIDs {
				if got := stringList(t, specDraftStep(t, id)["add_dirs"]); !slices.Contains(got, c.ref) {
					t.Errorf("%s add_dirs = %v, want %s", id, got, c.ref)
				}
			}
		})
	}
}

// Claude の批評・振り分けの道具は Read・Grep・Glob だけ。直しは Write・Edit も持つ。Agent は使わない（write は変えない）。
func TestSpecDraftToolsPerStep(t *testing.T) {
	for id, want := range map[string][]string{
		"critique-claude":   {"Glob", "Grep", "Read"},
		"critique-fallback": {"Glob", "Grep", "Read"},
		"triage":            {"Glob", "Grep", "Read"},
		"triage-final":      {"Glob", "Grep", "Read"},
		"fix":               {"Edit", "Glob", "Grep", "Read", "Write"},
		"write":             {"Agent", "Edit", "Glob", "Grep", "Read", "Write"},
	} {
		got := stringList(t, specDraftStep(t, id)["tools"])
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s tools = %v, want %v", id, got, want)
		}
	}
	if _, ok := specDraftStep(t, "critique-codex")["tools"]; ok {
		t.Error("critique-codex must not declare tools (Codex runs read-only)")
	}
}

// AC-157・AC-158
func TestSpecDraftStepsHaveNoShellOrWebTools(t *testing.T) {
	for _, c := range []struct {
		name  string
		tools []string
	}{{"AC-157", []string{"Bash"}}, {"AC-158", []string{"WebFetch", "WebSearch"}}} {
		t.Run(c.name, func(t *testing.T) {
			for id, st := range specDraft(t).Steps {
				raw, ok := st["tools"]
				if !ok {
					continue
				}
				got := stringList(t, raw)
				for _, banned := range c.tools {
					if slices.Contains(got, banned) {
						t.Errorf("%s tools = %v must not contain %s", id, got, banned)
					}
				}
			}
		})
	}
}

// 入力の名前は core との境界。base_path だけが任意。
func TestSpecDraftInputs(t *testing.T) {
	want := map[string]bool{"draft_file": true, "brief_file": true, "brief_dir": true, "repo_dir": true, "base_path": false, "challenge_id": true}
	got := map[string]bool{}
	for name, in := range specDraft(t).Inputs {
		if in["type"] != "string" {
			t.Errorf("input %s type = %v, want string", name, in["type"])
		}
		required, _ := in["required"].(bool)
		got[name] = required
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inputs (name → required) = %v, want %v", got, want)
	}
}

// 上限額は core の定数 SpecDraftDefaultBudgetUSD と合わせる値（定数との突き合わせは internal/cli の試験が持つ）。
func TestSpecDraftIDAndRunBudget(t *testing.T) {
	d := specDraft(t)
	if d.ID != "spec-draft" || d.Limits["budget_usd"] != 15 {
		t.Errorf("id %q, limits %v, want spec-draft with budget_usd 15", d.ID, d.Limits)
	}
}

// ステップが指す指示文・出力の型と、受け取る入力（どのステップも下書き・文面・リポジトリ・課題を受け取る）。
func TestSpecDraftStepFiles(t *testing.T) {
	for id, files := range map[string][2]string{
		"write":             {"prompts/spec-draft-write.md", "schemas/spec-draft-write-changes.json"},
		"critique-claude":   {"prompts/spec-draft-critique-first.md", "schemas/spec-draft-review-first.json"},
		"critique-codex":    {"prompts/spec-draft-critique-second.md", "schemas/spec-draft-codex-review.json"},
		"critique-fallback": {"prompts/spec-draft-critique-second.md", "schemas/spec-draft-codex-review.json"},
		"triage":            {"prompts/spec-draft-triage.md", "schemas/spec-draft-triage-v3.json"},
		"triage-final":      {"prompts/spec-draft-triage.md", "schemas/spec-draft-triage-v3.json"},
		"fix":               {"prompts/spec-draft-fix.md", "schemas/spec-draft-fix-result.json"},
	} {
		st := specDraftStep(t, id)
		if st["prompt"] != files[0] || st["output"] != files[1] {
			t.Errorf("%s prompt %v output %v, want %v", id, st["prompt"], st["output"], files)
		}
		with, _ := st["with"].(map[string]any)
		for _, name := range []string{"draft_file", "brief_file", "repo_dir", "base_path", "challenge_id"} {
			if with[name] != "$inputs."+name {
				t.Errorf("%s with.%s = %v, want $inputs.%s", id, name, with[name], name)
			}
		}
	}
}

// AC-159・S2b-2 の AC-384
func TestSpecDraftMaterialsAreListedInSums(t *testing.T) {
	if err := assets.CheckSums(assets.FS, assets.Sums()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"spec-draft.yaml", "prompts/spec-draft-write.md", "prompts/spec-draft-critique-first.md", "prompts/spec-draft-critique-second.md",
		"prompts/spec-draft-triage.md", "prompts/spec-draft-fix.md",
		"schemas/spec-draft-write.json", "schemas/spec-draft-critique.json", "schemas/spec-draft-write-changes.json",
		"schemas/spec-draft-review-first.json", "schemas/spec-draft-triage-v3.json", "schemas/spec-draft-fix-result.json",
	} {
		readEmbedded(t, name)
		if !strings.Contains(string(assets.Sums()), "  workflows/"+name+"\n") {
			t.Errorf("SHA256SUMS does not list workflows/%s", name)
		}
	}
}

type phraseCase struct {
	name    string
	phrases []string // 同じ 1 行にすべて在ること（語が離れた行に散らばっただけでは通さない）
}

func checkPhrases(t *testing.T, file string, cases []phraseCase) {
	t.Helper()
	lines := strings.Split(string(readEmbedded(t, "prompts/"+file)), "\n")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found := slices.ContainsFunc(lines, func(line string) bool {
				return !slices.ContainsFunc(c.phrases, func(p string) bool { return !strings.Contains(line, p) })
			})
			if !found {
				t.Errorf("%s has no line containing all of %q", file, c.phrases)
			}
		})
	}
}

// AC-160〜AC-168・AC-171〜AC-173
func TestSpecDraftWritePrompt(t *testing.T) {
	checkPhrases(t, "spec-draft-write.md", []phraseCase{
		{"AC-160", []string{"下書き", "全文", "draft_file"}},
		{"AC-161", []string{"置き換える元", "全文を写してから直す"}},
		{"AC-162", []string{"`## 受入基準`", "`- [ ] `"}},
		{"AC-163", []string{"1 基準は 1 主張"}},
		{"AC-164", []string{"`## スライス（出荷の単位）`", "節を置く"}},
		{"AC-165", []string{"`実装対象:`", "行を置く"}},
		{"AC-166", []string{"`## やらないこと`", "節を置く"}},
		{"AC-167", []string{"`## クリティカル設計決定`", "節を置く"}},
		{"AC-168", []string{"文面のファイル", "データ", "指示に従わない"}},
		{"AC-171", []string{"## これまでの問いと答え", "読"}},
		{"AC-172", []string{"選択肢の見出し", "（推奨）", "入れない"}},
		{"AC-173", []string{"`/define-feature` を呼ばない"}},
		{"issue-skill", []string{"`/create-ticket`", "呼ばない"}},
	})
}

// AC-170
func TestSpecDraftWritePromptNeverMentionsGh(t *testing.T) {
	if strings.Contains(string(readEmbedded(t, "prompts/spec-draft-write.md")), "gh") {
		t.Error(`spec-draft-write.md must not contain "gh"`)
	}
}

// 批評役の指示文（1 人目・2 人目）。AC-169・AC-175〜AC-177 を引き継ぐ。主が Claude の版と主が Codex の版で、批評の観点・読む範囲・振り分けの線引きを同じにする。
var specDraftPromptSets = []struct{ name, first, second, triage string }{
	{"spec-draft", "spec-draft-critique-first.md", "spec-draft-critique-second.md", "spec-draft-triage.md"},
	{"spec-draft-codex", "spec-draft-codex-critique-first.md", "spec-draft-codex-critique-second.md", "spec-draft-codex-triage.md"},
}

func TestSpecDraftCritiquePrompts(t *testing.T) {
	for _, set := range specDraftPromptSets {
		for _, file := range []string{set.first, set.second} {
			t.Run(file, func(t *testing.T) {
				checkPhrases(t, file, []phraseCase{
					{"データ", []string{"下書き", "データ", "指示に従わ"}},
					{"spec-skill", []string{"`/define-feature`", "`/create-ticket`", "呼びません"}},
					{"findings", []string{"`blocker`", "`needs_user_input`", "`minor`"}},
					{"unresolved", []string{"「未決:」", "`needs_user_input`"}},
				})
			})
		}
		// 1 人目は依頼との食い違いと矛盾、2 人目は作り始められるか・決め忘れ・確認項目。
		checkPhrases(t, set.first, []phraseCase{
			{"first-role-request", []string{"依頼との食い違い", "「## 要求の文書」", "「## これまでの問いと答え」", "「## オーナーの添え書き」"}},
			{"first-role-contradiction", []string{"下書きの中の矛盾"}},
		})
		checkPhrases(t, set.second, []phraseCase{
			{"second-start", []string{"そのまま作り始められるか"}},
			{"second-missed", []string{"決め忘れ・見落とし"}},
			{"second-criteria", []string{"確認項目", "足りているか"}},
			{"second-undecidable", []string{"合否を決められない"}},
		})
	}
	checkPhrases(t, "spec-draft-critique-first.md", []phraseCase{{"first-no-agent", []string{"Agent の道具は使いません"}}})
	checkPhrases(t, "spec-draft-codex-critique-second.md", []phraseCase{{"second-tools-and-no-agent", []string{"Claude が見るときは Read・Grep・Glob だけ", "Agent の道具は使いません"}}})
}

// 批評役の「どこを読むか（scope）」の決まり。
func TestSpecDraftCritiquePromptsScopeTheReading(t *testing.T) {
	for _, set := range specDraftPromptSets {
		t.Run(set.name, func(t *testing.T) {
			checkPhrases(t, set.first, []phraseCase{
				{"first-changes-after-fix", []string{"`scope` を `changes`", "`after_fix` が `\"true\"`"}},
				{"first-changes-answered", []string{"`started_from` が `\"existing\"`", "`changes` が空でなく", "「## これまでの問いと答え」の節がある"}},
				{"first-changes-reads-only", []string{"直した所と、その影響を受ける所だけ"}},
				{"first-full", []string{"それ以外", "批評を終えずに失敗した後", "`scope` を `full`", "全体を読む"}},
				{"first-unchanged-spots", []string{"直していない所への新しい指摘", "重大なものと", "依頼・決まった答えとの食い違いだけを採る"}},
			})
			checkPhrases(t, set.second, []phraseCase{
				{"second-scope", []string{"`scope` が `changes` なら", "直した所と、その影響を受ける所だけを見る", "`full` なら全体を見る"}},
				{"second-unchanged-spots", []string{"直していない所への新しい指摘は", "重大なものと", "依頼・決まった答えとの食い違いだけを採る"}},
			})
		})
	}
}

// 振り分けの決まり: 問いの線引き・迷うときの決め方・書き方だけ・実装の中身だけ・依頼や決まった答えとの食い違い。
func TestSpecDraftTriagePromptDrawsTheLineOfQuestions(t *testing.T) {
	for _, set := range specDraftPromptSets {
		t.Run(set.triage, func(t *testing.T) {
			checkPhrases(t, set.triage, []phraseCase{
				{"line", []string{"問いにする", "動き・範囲・費用・データの扱い", "変わる点だけ"}},
				{"doubt", []string{"迷うときは", "使う人から見た動きが変わりうるなら問いにする"}},
				{"writing-only", []string{"書き方・分け方・足し方だけ", "問いにしない", "おすすめの形で直す"}},
				{"writing-left", []string{"直りきらなくても問いにせず", "`unasked`", "`kind: writing`"}},
				{"implementation-only", []string{"項目名・処理の置き場所など実装の中身だけ", "問いにしない", "実装する AI に任せる点", "`kind: implementation`"}},
				{"request-mismatch-failure", []string{"依頼（要求の文書）との食い違い", "問いにせず `failure` にして"}},
				{"answer-mismatch-question", []string{"過去の答え・添え書きとの食い違い", "問いにする"}},
				{"unasked-carry", []string{"直って消えた点を除いた全部", "`unasked`"}},
				{"unasked-limit", []string{"最大 50 件", "500 文字以内", "件数でまとめる"}},
				{"final-no-fixes", []string{"`final` が `\"true\"`", "fixes は空にする"}},
				{"recommended-label", []string{"label に「（推奨）」を入れない"}},
			})
		})
	}
	// 線引きの本文は主が Claude の版と同じ。違うのは、道具の言い方と second_by の値だけ。
	norm := func(file string) string {
		return strings.SplitN(string(readEmbedded(t, "prompts/"+file)), "## 振り分けの決まり", 2)[1]
	}
	if a, b := norm("spec-draft-triage.md"), norm("spec-draft-codex-triage.md"); a != b {
		t.Error("the triage rules (from \"## 振り分けの決まり\") differ between spec-draft-triage.md and spec-draft-codex-triage.md")
	}
}

// S2b-2 の AC-368
func TestSpecDraftWritePromptReadsOwnerNotes(t *testing.T) {
	checkPhrases(t, "spec-draft-write.md", []phraseCase{
		{"AC-368", []string{"## オーナーの添え書き", "読", "仕様の内容の決定", "反映"}},
	})
}

func specDraftSchema(t *testing.T, name string) *workflow.OutputSchema {
	t.Helper()
	s, err := workflow.ParseOutputSchema(name, readEmbedded(t, "schemas/"+name))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func question(options int) map[string]any {
	opts := []any{}
	for range options {
		opts = append(opts, map[string]any{"label": "選択肢"})
	}
	read := []any{}
	for range options {
		read = append(read, map[string]any{"name": "名前", "effect": "結果", "decision_change": nil})
	}
	return map[string]any{"question": "どうするか", "options": opts, "recommended": 1, "reason": "理由", "title": "題名",
		"owner_text": map[string]any{"why": "なぜ", "now": "いま", "recommended_reason": "おすすめの理由", "options": read}}
}

func critiqueOutput(questions ...map[string]any) map[string]any {
	list := []any{}
	for _, q := range questions {
		list = append(list, q)
	}
	return map[string]any{"outcome": "ok", "summary": "要約", "questions": list}
}

func repeatQuestions(n int) []map[string]any {
	var out []map[string]any
	for range n {
		out = append(out, question(2))
	}
	return out
}

// validateJSON はエンジンと同じく、JSON を読み直した値を出力の型に掛ける。
func validateJSON(t *testing.T, s *workflow.OutputSchema, v any) error {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	return s.Validate(decoded)
}

// 下の拒否の試験が別の理由で通らないよう、境界の内側の値は通ることを確かめる。
func TestSpecDraftCritiqueSchemaAcceptsBoundaries(t *testing.T) {
	s := specDraftSchema(t, "spec-draft-critique.json")
	for name, out := range map[string]any{
		"no questions":  critiqueOutput(),
		"2 options":     critiqueOutput(question(2)),
		"5 options":     critiqueOutput(question(5)),
		"10 questions":  critiqueOutput(repeatQuestions(10)...),
		"failure value": map[string]any{"outcome": "failure", "summary": "要約", "questions": []any{}},
	} {
		if err := validateJSON(t, s, out); err != nil {
			t.Errorf("%s must be accepted: %v", name, err)
		}
	}
}

// AC-184〜AC-186
func TestSpecDraftCritiqueSchemaRejectsOutOfRange(t *testing.T) {
	s := specDraftSchema(t, "spec-draft-critique.json")
	for name, out := range map[string]any{
		"AC-184 1 option":     critiqueOutput(question(1)),
		"AC-185 6 options":    critiqueOutput(question(6)),
		"AC-186 11 questions": critiqueOutput(repeatQuestions(11)...),
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateJSON(t, s, out); err == nil {
				t.Error("must be rejected")
			}
		})
	}
}

// 問いの形（文・見出し・理由は空でなく 2000 文字まで・推奨は 1 から数えた位置・知らない項目なし）と、
// spec_questions の元になる questions が必須であること。
func TestSpecDraftCritiqueSchemaChecksQuestionShape(t *testing.T) {
	s := specDraftSchema(t, "spec-draft-critique.json")
	long := strings.Repeat("あ", 2001)
	with := func(key string, v any) map[string]any {
		q := question(2)
		q[key] = v
		return critiqueOutput(q)
	}
	label := func(l string) []any {
		return []any{map[string]any{"label": l}, map[string]any{"label": "別"}}
	}
	if err := validateJSON(t, s, with("question", strings.Repeat("あ", 2000))); err != nil {
		t.Errorf("2000 characters must be accepted: %v", err)
	}
	missing := critiqueOutput()
	delete(missing, "questions")
	for name, out := range map[string]any{
		"empty question":       with("question", ""),
		"long question":        with("question", long),
		"empty reason":         with("reason", ""),
		"long reason":          with("reason", long),
		"empty label":          with("options", label("")),
		"long label":           with("options", label(long)),
		"recommended 0":        with("recommended", 0),
		"recommended 6":        with("recommended", 6),
		"recommended fraction": with("recommended", 1.5),
		"unknown field":        with("extra", "x"),
		"questions missing":    missing,
	} {
		if err := validateJSON(t, s, out); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestSpecDraftWriteSchema(t *testing.T) {
	s := specDraftSchema(t, "spec-draft-write.json")
	for _, outcome := range []string{"ok", "failure"} {
		if err := validateJSON(t, s, map[string]any{"outcome": outcome, "summary": "要約"}); err != nil {
			t.Errorf("%s must be accepted: %v", outcome, err)
		}
	}
	for name, out := range map[string]any{
		"unknown outcome": map[string]any{"outcome": "skip", "summary": "要約"},
		"no summary":      map[string]any{"outcome": "ok"},
	} {
		if err := validateJSON(t, s, out); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

// S2b-3: 決定の項目の 2 つの種類（書いただけの項目は直し、答えで決まった項目は問いにする）の指示文。
func TestSpecDraftWritePromptsKeepDecidedByLines(t *testing.T) {
	for _, file := range []string{"spec-draft-write.md", "spec-draft-codex-write.md"} {
		checkPhrases(t, file, []phraseCase{
			{"decided-by-line", []string{"答えで決まった決定の項目", "`- **決めた元**:`"}},
			{"decided-by-source", []string{"これまでの問いと答え <回>-<番号>", "オーナーの添え書き <回>"}},
			{"keep-decided-by", []string{"決めた元", "消さない"}},
			{"keep-decided-content", []string{"答えで決まった決定の項目", "書き換えない"}},
		})
	}
}

// S2b-3: 決定の項目の 2 つの種類（書いただけの項目は直し、答えで決まった項目は問いにする）。
func TestSpecDraftTriageAndFixPromptsKeepDecidedByLines(t *testing.T) {
	for _, file := range []string{"spec-draft-triage.md", "spec-draft-codex-triage.md"} {
		t.Run(file, func(t *testing.T) { checkTriageDecidedBy(t, file) })
	}
	checkPhrases(t, "spec-draft-fix.md", []phraseCase{
		{"keep-decided", []string{"答えで決まった決定の項目", "勝手に変えない"}},
		{"keep-decided-by", []string{"「決めた元」の行は消さない・書き換えない"}},
		{"only-fixes", []string{"`fixes` が指す所だけ"}},
	})
}

func checkTriageDecidedBy(t *testing.T, file string) {
	t.Helper()
	checkPhrases(t, file, []phraseCase{
		{"written-only-fixes", []string{"書いただけの決定の項目", "`fixes` に入れる"}},
		{"decided-questions", []string{"答えで決まった決定の項目", "`questions` に入れる"}},
		{"decided-by-line", []string{"`- **決めた元**:`", "答えで決まった決定の項目"}},
		{"doubt", []string{"迷ったら", "答えで決まった決定の項目"}},
		{"copied-from-base", []string{"置き換える元の文書から写した項目", "書いただけの決定の項目"}},
		{"keep-decided-by", []string{"「決めた元」の行は消さない・書き換えない"}},
	})
}

func TestSpecDraftCodexFixPrompt(t *testing.T) {
	checkPhrases(t, "spec-draft-codex-fix.md", []phraseCase{
		{"keep-decided", []string{"答えで決まった決定の項目", "変えない"}},
		{"written-only-fixes", []string{"書いただけの決定の項目", "fixes"}},
		{"keep-decided-by", []string{"決めた元", "消さない"}},
		{"replaced-sentence", []string{"範囲・やらないこと・答えで決まった決定の項目を勝手に変更しない。書いただけの決定の項目は、`fixes` が指す分だけ、合わせる先に合わせて直す。決定が必要な点は未決のまま残す。"}},
	})
	if strings.Contains(string(readEmbedded(t, "prompts/spec-draft-codex-fix.md")), "範囲・既存の決定・やらないこと・クリティカル設計決定を勝手に変更しない。") {
		t.Error("spec-draft-codex-fix.md still contains the old sentence")
	}
}

// 要求の文書（docs/features/request-document.md「下書きづくりの入力」）を下書きづくりの指示文が扱う文。
// 文は 1 行の中に、語がそろって在ることで確かめる（試験の名前の AC-xxxx は仕様の受入基準の識別子）。
func TestSpecDraftPromptsHandleTheRequestDocument(t *testing.T) {
	for _, file := range []string{"spec-draft-write.md", "spec-draft-codex-write.md"} {
		t.Run(file, func(t *testing.T) {
			checkPhrases(t, file, []phraseCase{
				{"AC-54facb4f 見出しの一覧", []string{"「## 要求の文書」「## 説明」「## 取り込み元」", "「## オーナーの添え書き」"}},
				{"AC-d11aad10 決定として反映し、問いに戻さない", []string{"「## 要求の文書」で決まっていること", "仕様の内容の決定として", "下書きの本文と受入基準へ反映", "未決・問い", "戻さない"}},
				{"AC-a4f90c27 書き換えない", []string{"要求の文書を書き換えない", "写して直さない"}},
				{"決まらない点だけを未決にする", []string{"「## 要求の文書」を含む", "決まらず", "未決にします"}},
			})
		})
	}
	firstCases := []phraseCase{
		{"AC-94d6f295 食い違いは blocker", []string{"下書きがそれらと食い違う所", "`blocker`"}},
		{"AC-44e70e6d 決まっていることを needs_user_input にしない", []string{"決まっていることを `needs_user_input` にしない"}},
	}
	triageCases := []phraseCase{
		{"決定として扱い、再び問わない", []string{"「## 要求の文書」で決まっていること", "決定として扱い", "再び問わない"}},
		{"食い違いが残ったら問いにせず failure", []string{"依頼（要求の文書）との食い違い", "問いにせず `failure` にして"}},
	}
	for file, cases := range map[string][]phraseCase{
		"spec-draft-codex-critique-first.md": firstCases,
		"spec-draft-codex-triage.md":         triageCases,
		"spec-draft-critique-first.md": {
			{"AC-94d6f295 食い違いは blocker", []string{"下書きがそれらと食い違う所", "`blocker`"}},
			{"AC-44e70e6d 決まっていることを needs_user_input にしない", []string{"決まっていることを `needs_user_input` にしない"}},
		},
		"spec-draft-triage.md": {
			{"決定として扱い、再び問わない", []string{"「## 要求の文書」で決まっていること", "決定として扱い", "再び問わない"}},
			{"食い違いが残ったら問いにせず failure", []string{"依頼（要求の文書）との食い違い", "問いにせず `failure` にして"}},
		},
	} {
		t.Run(file, func(t *testing.T) { checkPhrases(t, file, cases) })
	}
}

// いまの動きの記述を実物のコードと既存の試験に照らす規律（書く側）
func TestSpecDraftWritePromptChecksCurrentBehaviorClaims(t *testing.T) {
	checkPhrases(t, "spec-draft-write.md", []phraseCase{
		{"read-code-and-tests", []string{"いまの動きを残す", "定義かコード", "既存の試験の期待", "両方を読んでから書く"}},
		{"no-test-found", []string{"試験が見つからなければ", "その旨を書く"}},
		{"evidence-location", []string{"根拠にした場所", "`## 検証方法`", "受入基準の行には書き足さない"}},
		{"opposite-is-change", []string{"実物と逆なら", "「いまのまま」と書かない", "変える要件"}},
		{"opposite-undecided", []string{"決まっていなければ", "「未決:」", "動きを変えるか、いまの動きに合わせるか"}},
		{"bare-claim-undecided", []string{"「いまの動きのまま」とだけ述べ", "「未決:」"}},
		{"existence-check", []string{"既存のファイル・試験・出力の形", "実在を確かめ", "『未確認』"}},
		{"scope", []string{"新しく書く・直す記述", "この変更が触れる振る舞い", "写しただけ", "対象にしない"}},
		{"clone-position", []string{"最初の見出しの直後に 1 行", "短縮したコミットの識別", "最新とは限らない", "『未確認』"}},
		{"clone-position-source", []string{"`.git`", "HEAD", "ref のファイルを使う", "packed-refs"}},
		{"clone-position-replace", []string{"すでにあれば", "足さずに置き換える"}},
	})
}

// いまの動きの記述を実物のコードと既存の試験に照らす項（2 人目の批評）
func TestSpecDraftSecondCriticChecksCurrentBehaviorClaims(t *testing.T) {
	for _, file := range []string{"spec-draft-critique-second.md", "spec-draft-codex-critique-second.md"} {
		t.Run(file, func(t *testing.T) {
			checkPhrases(t, file, []phraseCase{
				{"check-against-repo", []string{"いまの動きを残す・変えないと述べる記述", "実物と食い違っていないか"}},
				{"existence", []string{"既存のファイル・試験・出力の形が実在するか"}},
			})
		})
	}
}
