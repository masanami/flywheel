package assets_test

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// 展開した資材の定義を検査する。プラグインのエージェント定義は埋め込まないので、参照するエージェントの空の写しを置く。
func validateEmbedded(t *testing.T, id string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "runtime", "test")
	l, err := assets.Ensure(assets.FS, root)
	if err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(t.TempDir(), "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(assets.FS, "workflows/"+id+".yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`agent:\s*claude-harness:([A-Za-z0-9_-]+)`).FindAllSubmatch(data, -1) {
		// 参照先は写し元（claude-harness b4d6154）のプラグインに在るエージェントに固定する。打ち間違いは落とす。
		if string(m[1]) != "feature-implementer" {
			t.Fatalf("%s.yaml refers to agent %q, which is not a known claude-harness agent", id, m[1])
		}
		if err := os.WriteFile(filepath.Join(agents, string(m[1])+".md"), []byte("---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// pr-state の観測は engine が登録する（workflow は engine に依存しない）。
	workflow.RegisterObservation("pr-state", []string{"merged", "open", "closed"})
	workflow.RegisterObservationInputs("pr-state", "pr")
	if _, err := workflow.LoadAndValidate(filepath.Join(l.WorkflowDir, id+".yaml"), workflow.Options{ScriptsDir: filepath.Join(l.WorkflowDir, "scripts"), AgentsDir: agents}); err != nil {
		t.Fatalf("%s must pass the workflow validation: %v", id, err)
	}
}

// AC-2
func TestEmbeddedImplHeavyPassesValidation(t *testing.T) { validateEmbedded(t, "impl-heavy") }

// AC-3
func TestEmbeddedMergeToDefaultPassesValidation(t *testing.T) {
	validateEmbedded(t, "merge-to-default")
}

// parseEmbedded は埋め込んだ定義を読み込む（検査は validateEmbedded が行う）。
func parseEmbedded(t *testing.T, id string) *workflow.Workflow {
	t.Helper()
	data, err := fs.ReadFile(assets.FS, "workflows/"+id+".yaml")
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.Parse(id+".yaml", data)
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

func mainVars(t *testing.T, wf *workflow.Workflow) (models, efforts map[string]string) {
	t.Helper()
	return workflow.ResolveModels(wf), workflow.ResolveEfforts(wf)
}

// AC-99・AC-100・AC-105・AC-106: merge-to-default の models は main: opus だけ、efforts は main: xhigh だけ。
// （引退した ticket の確かめは flywheel#1867 で外した。impl・impl-heavy の models・efforts はそれぞれの試験が確かめる）
func TestEmbeddedDefinitionsFixModelAndEffort(t *testing.T) {
	models, efforts := mainVars(t, parseEmbedded(t, "merge-to-default"))
	if len(models) != 1 || models["main"] != "opus" {
		t.Errorf("models = %v, want main: opus only", models)
	}
	if want := map[string]string{"main": "xhigh"}; !maps.Equal(efforts, want) {
		t.Errorf("efforts = %v, want %v", efforts, want)
	}
}

// AC-101〜AC-104・AC-107・AC-108: merge-to-default はすべての llm のステップが $models.main・$efforts.main を指す。
func TestEmbeddedLLMStepsReferenceMainModelAndEffort(t *testing.T) {
	seen := 0
	for _, st := range parseEmbedded(t, "merge-to-default").Steps {
		if st.Kind != "llm" {
			if st.Model != "" || st.Effort != "" {
				t.Errorf("%s is not an llm step but has model/effort", st.ID)
			}
			continue
		}
		seen++
		if st.Model != "main" || st.Effort != "main" {
			t.Errorf("%s model/effort variable = %q/%q, want main/main", st.ID, st.Model, st.Effort)
		}
	}
	// 取りこぼし（llm のステップの増減）に気付くための件数。describe・sync-resolve・land-sync-resolve・promotion-fix。
	if seen != 4 {
		t.Errorf("llm steps: %d (want 4)", seen)
	}
}

// 実装のステップの with には codex_review が無い（Codex はレビューのステップへ移した）。
// 戻る回数の上限は 1（2026-12-08 オーナー決定。2 回目以降の直しの実績が乏しいため）。
func TestEmbeddedSelfReviewWithDefaults(t *testing.T) {
	for _, id := range []string{"impl-heavy", "ticket-codex", "ticket-codex-claude-review"} {
		wf := parseEmbedded(t, id)
		for _, b := range wf.Step("implement").With {
			if b.Name == "codex_review" {
				t.Errorf("%s implement with still has codex_review", id)
			}
		}
		var got float64
		for _, l := range wf.Limits {
			if l.Name == "self_review" {
				got = l.Value
			}
		}
		if got != 1 {
			t.Errorf("%s limits.self_review = %v, want 1", id, got)
		}
	}
}

// レビューのステップの出力の型: outcome は 3 つ、codex_review は必須で 5 つ、指摘の一覧はファイル・行・重さ・主張・根拠を持つ。
// 実装の出力の型は self_review・codex_review・residual_findings を持たない。
func TestSelfReviewResultSchema(t *testing.T) {
	type prop struct {
		Type  string   `json:"type"`
		Enum  []string `json:"enum"`
		Items struct {
			Required []string `json:"required"`
		} `json:"items"`
	}
	read := func(name string) (req []string, props map[string]prop) {
		data, err := fs.ReadFile(assets.FS, "workflows/schemas/"+name)
		if err != nil {
			t.Fatal(err)
		}
		var sc struct {
			Required   []string        `json:"required"`
			Properties map[string]prop `json:"properties"`
		}
		if err := json.Unmarshal(data, &sc); err != nil {
			t.Fatal(err)
		}
		return sc.Required, sc.Properties
	}
	req, props := read("self-review-result.json")
	for _, f := range []string{"outcome", "self_review", "codex_review", "findings", "residual_findings", "unverified"} {
		if !slices.Contains(req, f) {
			t.Errorf("self-review-result: %s is not required", f)
		}
	}
	if got := props["outcome"].Enum; !slices.Equal(got, []string{"findings", "clean", "incomplete"}) {
		t.Errorf("outcome enum = %v", got)
	}
	if got := props["self_review"].Enum; !slices.Equal(got, []string{"complete", "incomplete"}) {
		t.Errorf("self_review enum = %v", got)
	}
	if got := props["codex_review"].Enum; !slices.Equal(got, []string{"off", "complete", "partial", "failed", "skipped"}) {
		t.Errorf("codex_review enum = %v", got)
	}
	for _, f := range []string{"file", "line", "severity", "claim", "evidence"} {
		if !slices.Contains(props["findings"].Items.Required, f) {
			t.Errorf("findings items lack %s", f)
		}
	}
	_, impl := read("implement-result.json")
	for _, f := range []string{"self_review", "codex_review", "residual_findings"} {
		if _, ok := impl[f]; ok {
			t.Errorf("implement-result still has %s", f)
		}
	}
}

// レビューのステップの出力の型は、outcome と self_review と findings の食い違った組み合わせを通さない。
func TestSelfReviewResultSchemaRejectsInconsistentCombinations(t *testing.T) {
	data, err := fs.ReadFile(assets.FS, "workflows/schemas/self-review-result.json")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := workflow.ParseOutputSchema("self-review-result.json", data)
	if err != nil {
		t.Fatal(err)
	}
	finding := `{"file":"a.go","line":1,"severity":"high","claim":"c","evidence":"e","source":"s"}`
	doc := func(outcome, selfReview, findings string) string {
		return `{"outcome":"` + outcome + `","self_review":"` + selfReview + `","codex_review":"off","summary":"s","findings":[` + findings +
			`],"residual_findings":[],"unverified":[]}`
	}
	cases := []struct {
		outcome, selfReview, findings string
		ok                            bool
	}{
		{"findings", "complete", finding, true},
		{"findings", "complete", "", false},
		{"findings", "incomplete", finding, false},
		{"clean", "complete", "", true},
		{"clean", "complete", finding, false},
		{"clean", "incomplete", "", false},
		{"incomplete", "incomplete", "", true},
		{"incomplete", "incomplete", finding, true},
		{"incomplete", "complete", "", false},
	}
	for _, c := range cases {
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(doc(c.outcome, c.selfReview, c.findings)))
		if err != nil {
			t.Fatal(err)
		}
		if err := sc.Validate(v); (err == nil) != c.ok {
			t.Errorf("outcome %s self_review %s findings %q: valid = %v, want %v (%v)", c.outcome, c.selfReview, c.findings, err == nil, c.ok, err)
		}
	}
}

func readPrompt(t *testing.T, name string) string {
	t.Helper()
	data, err := fs.ReadFile(assets.FS, "workflows/prompts/"+name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sentences は指示文を、行と文（。）の区切りに分ける。ある語どうしが 1 つの文に在るかを見るため。
func sentences(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for _, s := range strings.SplitAfter(line, "。") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// 1 つの文が、すべての語を含むか。
func hasSentenceWith(text string, terms ...string) bool {
	for _, s := range sentences(text) {
		all := true
		for _, term := range terms {
			if !strings.Contains(s, term) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// 実装・直し・レビュー対応・直すステップの指示文は、Codex を起動する語を一切持たない（Codex はレビューのステップだけが起動する）。
func TestOtherPromptsDoNotRunCodexReview(t *testing.T) {
	for _, name := range []string{"ticket-implement.md", "ticket-light-implement.md", "ticket-respond.md", "ticket-respond-continue.md"} {
		p := readPrompt(t, name)
		for _, w := range []string{"codex-review-runner", "collect-review-diff"} {
			if strings.Contains(p, w) {
				t.Errorf("%s mentions %s", name, w)
			}
		}
		if !strings.Contains(p, "レビューのステップ") {
			t.Errorf("%s does not say that the review step reviews", name)
		}
	}
	// 実装のステップは	// 標準のフローの実装のステップは、クリティカル設計の逸脱の確かめ（Step e-3）を残す。
	if !hasSentenceWith(readPrompt(t, "ticket-implement.md"), "Step e-3", "行う") {
		t.Errorf("ticket-implement.md does not keep Step e-3")
	}
}

// 資材のスクリプトは、展開すると実行できる（実行ビット）。
func TestExtractedScriptsAreExecutable(t *testing.T) {
	l, err := assets.Ensure(assets.FS, filepath.Join(t.TempDir(), "r"))
	if err != nil {
		t.Fatal(err)
	}
	scripts, _ := filepath.Glob(filepath.Join(l.WorkflowDir, "scripts", "*.sh"))
	if len(scripts) == 0 {
		t.Fatal("no scripts were extracted")
	}
	for _, s := range scripts {
		if fi, _ := os.Stat(s); fi.Mode().Perm()&0o100 == 0 {
			t.Errorf("%s is not executable", s)
		}
	}
}

// internal/flow/assets が import してよいのは標準ライブラリだけ（試験を除く）。
func TestAssetsImportOnlyStandardLibrary(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	if len(files) == 0 {
		t.Fatal("no Go files found to check")
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range af.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if first, _, _ := strings.Cut(p, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s (only the standard library is allowed)", f, p)
			}
		}
	}
}

// AC-133: 埋め込んだ impl・impl-heavy・impl-minimal・merge-to-default のどのステップも tools を持たない。
func TestEmbeddedFlowsDeclareNoTools(t *testing.T) {
	l, err := assets.Ensure(assets.FS, filepath.Join(t.TempDir(), "runtime", "test"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"impl", "impl-heavy", "impl-minimal", "merge-to-default"} {
		wf, err := workflow.Load(filepath.Join(l.WorkflowDir, id+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if len(wf.Steps) == 0 {
			t.Fatalf("%s has no steps", id)
		}
		for _, s := range wf.Steps {
			if s.Tools != nil {
				t.Errorf("%s: step %s has tools %v", id, s.ID, s.Tools)
			}
		}
	}
}
