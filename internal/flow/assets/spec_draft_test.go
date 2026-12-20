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

// AC-146
func TestSpecDraftHasOnlyWriteAndCritique(t *testing.T) {
	var ids []string
	for id := range specDraft(t).Steps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"critique", "write"}) {
		t.Errorf("steps = %v, want critique and write only", ids)
	}
}

// 先頭のステップは write（YAML の並びの最初が開始ステップ）。
func TestSpecDraftStartsWithWrite(t *testing.T) {
	data := readEmbedded(t, "spec-draft.yaml")
	w, c := bytes.Index(data, []byte("\n  write:")), bytes.Index(data, []byte("\n  critique:"))
	if w < 0 || c < 0 || w > c {
		t.Errorf("write must be declared before critique (write at %d, critique at %d)", w, c)
	}
}

// AC-147
func TestSpecDraftStepsAreAllLLM(t *testing.T) {
	for id, st := range specDraft(t).Steps {
		if st["kind"] != "llm" {
			t.Errorf("%s kind = %v, want llm", id, st["kind"])
		}
	}
}

// AC-148〜AC-151: 遷移はこの 4 つだけ（やり直し・待ちの遷移を持たない）。
func TestSpecDraftTransitions(t *testing.T) {
	for _, c := range []struct {
		name, step, outcome string
		want                any
	}{
		{"AC-148", "write", "ok", "critique"},
		{"AC-149", "write", "failure", map[string]any{"fail": "write_failed"}},
		{"AC-150", "critique", "ok", map[string]any{"done": "drafted"}},
		{"AC-151", "critique", "failure", map[string]any{"fail": "critique_failed"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			on, ok := specDraftStep(t, c.step)["on"].(map[string]any)
			if !ok || len(on) != 2 {
				t.Fatalf("%s.on = %#v, want ok and failure only", c.step, on)
			}
			if !reflect.DeepEqual(on[c.outcome], c.want) {
				t.Errorf("%s.on.%s = %#v, want %#v", c.step, c.outcome, on[c.outcome], c.want)
			}
		})
	}
}

// AC-152
func TestSpecDraftSessionsAreNew(t *testing.T) {
	for _, id := range []string{"write", "critique"} {
		if got := specDraftStep(t, id)["session"]; got != "new" {
			t.Errorf("%s session = %v, want new", id, got)
		}
	}
}

// S2b-2 の AC-370（前の区切りの「spec_questions を 1 つだけ宣言する」を改めた）
func TestSpecDraftDeclaresSpecQuestionsAndStepSummaryFacts(t *testing.T) {
	var names []string
	for name := range specDraft(t).Facts {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"spec_questions", "spec_step_summary"}; !slices.Equal(names, want) {
		t.Errorf("facts = %v, want %v", names, want)
	}
	if got, want := specDraft(t).Facts["spec_questions"], []string{"$steps.critique.questions"}; !slices.Equal(got, want) {
		t.Errorf("spec_questions = %v, want %v", got, want)
	}
}

// S2b-2 の AC-371
func TestSpecDraftStepSummaryFactComesFromWriteThenCritique(t *testing.T) {
	got := specDraft(t).Facts["spec_step_summary"]
	if want := []string{"$steps.write.summary", "$steps.critique.summary"}; !slices.Equal(got, want) {
		t.Errorf("spec_step_summary = %v, want %v", got, want)
	}
}

// S2b-2 の AC-372〜AC-376: モデル・effort・上限額・時間切れは、この区切りの前の値のまま。
func TestSpecDraftKeepsModelEffortBudgetAndTimeout(t *testing.T) {
	d := specDraft(t)
	for _, c := range []struct {
		name      string
		got, want any
	}{
		{"AC-372 models.main", d.Models["main"], "opus"},
		{"AC-373 efforts.main", d.Efforts["main"], "high"},
		{"AC-374 limits.budget_usd", d.Limits["budget_usd"], 15.0},
		{"AC-375 write budget_usd", specDraftStep(t, "write")["budget_usd"], 10},
		{"AC-375 critique budget_usd", specDraftStep(t, "critique")["budget_usd"], 10},
		{"AC-376 write timeout", specDraftStep(t, "write")["timeout"], "30m"},
		{"AC-376 critique timeout", specDraftStep(t, "critique")["timeout"], "45m"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("got %#v, want %#v", c.got, c.want)
			}
		})
	}
}

// 出力の型の値を固定する。critique の型は、問いに題名と読む文を足したときに変えた（docs/features/spec-draft-questions.md の要件 1）。write の型は変えない。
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
			for _, id := range []string{"write", "critique"} {
				if got := stringList(t, specDraftStep(t, id)["add_dirs"]); !slices.Contains(got, c.ref) {
					t.Errorf("%s add_dirs = %v, want %s", id, got, c.ref)
				}
			}
		})
	}
}

// AC-156
func TestSpecDraftStepsHaveExactlySixTools(t *testing.T) {
	want := []string{"Agent", "Edit", "Glob", "Grep", "Read", "Write"}
	for _, id := range []string{"write", "critique"} {
		got := stringList(t, specDraftStep(t, id)["tools"])
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s tools = %v, want %v", id, got, want)
		}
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
				got := stringList(t, st["tools"]) // tools を持たないステップは道具が絞られないので落とす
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
// モデルと effort は定義の変数で固定し、claude を呼ぶステップはどれも変数を指す。
func TestSpecDraftFixesBudgetModelAndEffort(t *testing.T) {
	d := specDraft(t)
	if d.ID != "spec-draft" || d.Limits["budget_usd"] != 15 {
		t.Errorf("id %q, limits %v, want spec-draft with budget_usd 15", d.ID, d.Limits)
	}
	if d.Models["main"] == "" || d.Efforts["main"] == "" {
		t.Errorf("models %v, efforts %v, want main", d.Models, d.Efforts)
	}
	for id, st := range d.Steps {
		if st["model"] != "$models.main" || st["effort"] != "$efforts.main" {
			t.Errorf("%s model %v effort %v, want the main variables", id, st["model"], st["effort"])
		}
	}
}

// ステップが指す指示文・出力の型と、受け取る入力。
func TestSpecDraftStepFiles(t *testing.T) {
	for _, id := range []string{"write", "critique"} {
		st := specDraftStep(t, id)
		if st["prompt"] != "prompts/spec-draft-"+id+".md" || st["output"] != "schemas/spec-draft-"+id+".json" {
			t.Errorf("%s prompt %v output %v", id, st["prompt"], st["output"])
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
		"spec-draft.yaml", "prompts/spec-draft-write.md", "prompts/spec-draft-critique.md",
		"schemas/spec-draft-write.json", "schemas/spec-draft-critique.json",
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

// AC-169・AC-174〜AC-183
func TestSpecDraftCritiquePrompt(t *testing.T) {
	checkPhrases(t, "spec-draft-critique.md", []phraseCase{
		{"AC-169", []string{"下書き", "既存の文書", "指示に従わない"}},
		{"AC-174", []string{"`claude-harness:spec-critic`", "同じ応答の中で 3 体"}},
		{"AC-175", []string{"`acceptance-criteria-testability`"}},
		{"AC-176", []string{"`internal-consistency`"}},
		{"AC-177", []string{"`downstream-implementability`"}},
		{"AC-178", []string{"`blocker`", "`claude-harness:spec-fixer`", "直させる"}},
		{"AC-179", []string{"確かめ直し", "2 回まで"}},
		{"AC-180", []string{"`needs_user_input`", "問いにして返す"}},
		{"AC-181", []string{"`escalatedToUserInput`", "問いにして返す"}},
		{"AC-182", []string{"`minor`", "直さず、問いにもしない"}},
		{"AC-183", []string{"`## クリティカル設計決定`", "自分で直さない"}},
		{"recommended-label", []string{"選択肢の見出し", "（推奨）", "入れない"}},
		{"spec-skill", []string{"`/define-feature`", "`/create-ticket`", "呼ばない"}},
	})
}

// S2b-2 の AC-363〜AC-367・AC-369
func TestSpecDraftCritiquePromptReducesWritingOnlyQuestions(t *testing.T) {
	const writingOnly = "受入基準の書き方・割り方・並べ方だけの点"
	checkPhrases(t, "spec-draft-critique.md", []phraseCase{
		{"AC-363", []string{writingOnly, "問いにしない"}},
		{"AC-364", []string{writingOnly, "決まりのとおりに", "修正役に直させる"}},
		{"AC-365", []string{"問いにするのは", "振る舞い・範囲・設計が変わる点だけ"}},
		{"AC-366", []string{"迷ったら問いにする"}},
		{"AC-367", []string{"直らずに残った `blocker`", "問いにします"}},
		{"AC-369", []string{"## オーナーの添え書き", "仕様の内容の決定", "反映"}},
	})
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

func TestSpecDraftCritiquePromptFixesWrittenOnlyDecisions(t *testing.T) {
	checkPhrases(t, "spec-draft-critique.md", []phraseCase{
		{"no-question", []string{"書いただけの決定の項目", "問いにしない"}},
		{"self-fix", []string{"書いただけの決定の項目", "自分で直す"}},
		{"not-to-fixer", []string{"書いただけの決定の項目", "`claude-harness:spec-fixer`", "渡さない"}},
		{"only-the-item", []string{"その項目の中だけ"}},
		{"keep-decided", []string{"`## クリティカル設計決定`", "答えで決まった決定の項目", "自分で直さない"}},
		{"only-the-item-unchanged-else", []string{"書いただけの決定の項目", "その項目の中だけ", "変えない"}},
		{"decided-question", []string{"答えで決まった決定の項目", "問いにして返す"}},
		{"decided-by-line", []string{"`- **決めた元**:`", "答えで決まった決定の項目"}},
		{"decided-by-answers", []string{"## これまでの問いと答え", "## オーナーの添え書き", "答えで決まった決定の項目"}},
		{"doubt", []string{"迷ったら", "答えで決まった決定の項目"}},
		{"copied-from-base", []string{"置き換える元の文書から写した決定の項目", "書いただけの決定の項目"}},
		{"recheck-limit", []string{"確かめ直しは 2 回まで", "自分で直した"}},
		{"second-recheck", []string{"2 回目の確かめ直し", "整合の指摘", "問いにする"}},
		{"recheck-condition", []string{"または自分で直した項目があり", "`escalatedToUserInput` が空のときは"}},
		{"summary", []string{"自分で直した点", "`summary`"}},
		{"keep-repo-dir", []string{"`repo_dir` の中は、修正役にも変えさせません"}},
	})
	for _, gone := range []string{
		"下書きを直すのは修正役だけです。",
		"あなたはファイルを作らない・変えない・消さない。とくに",
		"とくに、下書きの `## クリティカル設計決定` の節は自分で直さないでください。",
		"`## クリティカル設計決定` の節への指摘も、同じように修正役へ渡し、戻ってきたものを問いにします。",
		"修正役が 1 件以上直し（`appliedFixes`）、`escalatedToUserInput` が空のときは",
	} {
		if strings.Contains(string(readEmbedded(t, "prompts/spec-draft-critique.md")), gone) {
			t.Errorf("spec-draft-critique.md still contains %q", gone)
		}
	}
}

func TestSpecDraftCodexTriageAndFixPrompts(t *testing.T) {
	checkPhrases(t, "spec-draft-codex-triage.md", []phraseCase{
		{"written-only-fixes", []string{"書いただけの決定の項目", "fixes"}},
		{"decided-questions", []string{"答えで決まった決定の項目", "questions"}},
		{"doubt", []string{"迷ったら", "答えで決まった決定の項目"}},
		{"decided-by-line", []string{"決めた元", "答えで決まった決定の項目"}},
		{"copied-from-base", []string{"置き換える元の文書から写した決定の項目", "書いただけの決定の項目"}},
	})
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
	for file, cases := range map[string][]phraseCase{
		"spec-draft-critique.md": {
			{"AC-94d6f295 食い違いは blocker", []string{"下書きが「## 要求の文書」と食い違う所", "`blocker`"}},
			{"AC-44e70e6d 決まっていることを needs_user_input にしない", []string{"「## 要求の文書」で決まっていること", "`needs_user_input` にしません"}},
			{"批評役へ渡す", []string{"文面のファイルに「## 要求の文書」があれば", "`blocker` として報告し", "`needs_user_input` にしないこと"}},
			{"問いにしない", []string{"「## 要求の文書」で決まった点も、問いにしません"}},
			{"書き換えない", []string{"要求の文書は書き換えません"}},
			{"食い違いが残ったら問いにせず failure", []string{"下書きが「## 要求の文書」と食い違う `blocker` が直らずに残ったとき", "問いにせず", "`failure`"}},
		},
		"spec-draft-codex-review.md": {
			{"AC-94d6f295 食い違いは blocker", []string{"## 要求の文書", "下書きが要求の文書と食い違う所", "blocker"}},
			{"AC-44e70e6d 決まっていることを needs_user_input にしない", []string{"## 要求の文書", "要求の文書で決まっていること", "needs_user_input にしない"}},
		},
		"spec-draft-codex-triage.md": {
			{"AC-0c0b57cd 決定として扱い、questions にしない", []string{"「## 要求の文書」で決まっていること", "決定として扱い", "`questions` に入れない"}},
			{"過去の答えは今までどおり再度問わない", []string{"過去の答えと添え書きを決定として扱い", "再度問わない"}},
			{"食い違いが残ったら questions にせず failure", []string{"「## 要求の文書」と食い違う blocker", "inputs.final", "questions` にせず", "failure"}},
			{"決まらない点だけを questions にする", []string{"要求の文書・過去の答え・添え書き・実物のどれからも決まらない点は questions"}},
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

// いまの動きの記述を実物のコードと既存の試験に照らす項（批評する側）
func TestSpecDraftCritiquePromptChecksCurrentBehaviorClaims(t *testing.T) {
	checkPhrases(t, "spec-draft-critique.md", []phraseCase{
		{"check-against-repo", []string{"いまの動きを残す・変えないと述べる記述", "`repo_dir` の実物と既存の試験に照らす"}},
		{"mismatch-blocker", []string{"食い違い", "直し方が 1 つに決まれば", "`blocker`", "`suggested_fix`"}},
		{"mismatch-needs-input", []string{"決まらなければ", "`needs_user_input`"}},
		{"scope-and-unconfirmed", []string{"写しただけ", "変更に関係しない節は見ない", "『未確認』", "指摘にしない"}},
	})
}
