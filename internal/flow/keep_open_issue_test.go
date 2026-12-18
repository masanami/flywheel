package flow

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// このファイルは、範囲が取り込み元の Issue の一部だけの課題で、PR が取り込み元の Issue を閉じないための入力 keep_open_issue の試験
// （定義の宣言と受け渡し・宣言の無い定義では始めない）。

var (
	keepOpenTicketFlows  = []string{"impl", "impl-heavy", "impl-heavy-codex", "ticket-codex", "ticket-light-codex", "ticket-codex-claude-review", "ticket-light-codex-claude-review"}
	keepOpenReflectFlows = []string{"merge-to-default", "merge-to-default-codex"}
)

func withBinding(t *testing.T, wf *workflow.Workflow, step, name string) string {
	t.Helper()
	s := wf.Step(step)
	if s == nil {
		t.Fatalf("%s has no step %s", wf.ID, step)
	}
	for _, b := range s.With {
		if b.Name == name && b.Value.Ref != nil {
			return b.Value.Ref.Raw
		}
	}
	return ""
}

func loadEmbedded(t *testing.T, id string) *workflow.Workflow {
	t.Helper()
	wf, err := workflow.Load(builtinYAMLPath(id))
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

// AC-05466a7c: 組み込みの ticket 系 6 つは、省略できる整数の入力 keep_open_issue を宣言して resolve へ渡す。
func TestEmbeddedTicketDefinitionsPassTheKeepOpenIssueToResolve(t *testing.T) {
	t.Parallel()
	for _, id := range keepOpenTicketFlows {
		t.Run(id, func(t *testing.T) {
			wf := loadEmbedded(t, id)
			in := wf.Input(inputKeepOpenIssue)
			if in == nil || in.Required || in.Type.Name != "integer" {
				t.Fatalf("input %s = %+v, want an optional integer", inputKeepOpenIssue, in)
			}
			if got := withBinding(t, wf, "resolve", inputKeepOpenIssue); got != "$inputs.keep_open_issue" {
				t.Errorf("resolve.with.keep_open_issue = %q", got)
			}
		})
	}
}

// AC-f8495247: 組み込みの reflect 系 2 つは、入力 keep_open_issue を宣言して links へ（そのままの名前で）、open へ（with.keep_open で）渡す。
func TestEmbeddedReflectDefinitionsPassTheKeepOpenIssueToLinksAndOpen(t *testing.T) {
	t.Parallel()
	for _, id := range keepOpenReflectFlows {
		t.Run(id, func(t *testing.T) {
			wf := loadEmbedded(t, id)
			in := wf.Input(inputKeepOpenIssue)
			if in == nil || in.Required || in.Type.Name != "integer" {
				t.Fatalf("input %s = %+v, want an optional integer", inputKeepOpenIssue, in)
			}
			if got := withBinding(t, wf, "links", inputKeepOpenIssue); got != "$inputs.keep_open_issue" {
				t.Errorf("links.with.keep_open_issue = %q", got)
			}
			if got := withBinding(t, wf, "open", "keep_open"); got != "$inputs.keep_open_issue" {
				t.Errorf("open.with.keep_open = %q", got)
			}
		})
	}
}

// AC-4c3b7c8d: 上の 8 つの組み込みの定義は、すべて flow check を通る（Codex を主とする設定でも）。
func TestEmbeddedKeepOpenDefinitionsPassFlowCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	for _, engine := range []string{"", "codex"} {
		env, out, errb := f.env()
		env.PrimaryEngine = engine
		names := append(append([]string{}, keepOpenTicketFlows...), keepOpenReflectFlows...)
		if code := Check(env, CheckOptions{Names: names, JSON: true}); code != ExitOK {
			t.Fatalf("check (engine %q) exit %d\n%s\n%s", engine, code, out.String(), errb.String())
		}
		var doc checkDoc
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Definitions) != len(names) {
			t.Fatalf("checked %d definitions, want %d", len(doc.Definitions), len(names))
		}
		for _, d := range doc.Definitions {
			if !d.OK || d.Source != "builtin" {
				t.Errorf("definition %s: ok %v source %s problems %+v", d.Name, d.OK, d.Source, d.Problems)
			}
			declared := false
			for _, in := range d.Inputs {
				declared = declared || in == inputKeepOpenIssue
			}
			if !declared {
				t.Errorf("definition %s (%s) does not declare %s: %v", d.Name, d.Path, inputKeepOpenIssue, d.Inputs)
			}
		}
	}
}

// withoutKeepOpenIssue は、組み込みの定義 id から keep_open_issue の宣言と受け渡しを除いたもの（足す前に書き出したワークスペースの定義の形）。
func withoutKeepOpenIssue(t *testing.T, id string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/"+id+".yaml") // 試験の資材（引退した ticket を重ねたもの。retired_fixture_test.go）
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "keep_open_issue:") && strings.Contains(line, "type: integer") {
			continue
		}
		kept = append(kept, line)
	}
	s := strings.Join(kept, "\n")
	s = strings.Replace(s, ",\n            keep_open_issue: $inputs.keep_open_issue }", " }", 1)
	if strings.Contains(s, "keep_open_issue") {
		t.Fatalf("%s still mentions keep_open_issue after the removal", id)
	}
	return s
}

func runDirEntries(t *testing.T, ws string) []string {
	t.Helper()
	entries, err := os.ReadDir(runsDir(ws))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// AC-f8039ac2・AC-f83fb7b5・AC-b661ce11: --input keep_open_issue=N を渡されたのに、使う定義（ワークスペースの定義）がその入力を宣言していないとき、
// 実行を作らず、契約の failed の JSON を返して終了コード 0 で終わり、標準エラーに直し方を含む理由を 1 行出す。
func TestStartRefusesKeepOpenIssueForADefinitionThatDoesNotDeclareIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "ticket.yaml"), withoutKeepOpenIssue(t, "ticket"), 0o644)
	before := runDirEntries(t, f.ws)

	env, out, errb := f.env()
	code := Start(env, StartOptions{Name: "ticket", PermissionMode: "auto", DelegatedRun: "R-keep", Inputs: []string{"issue=42", "keep_open_issue=42"}})

	// AC-f8039ac2: 実行を作らない（run の記録も、claude の起動も無い）。
	if after := runDirEntries(t, f.ws); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Errorf("runs before %v, after %v", before, after)
	}
	if n := f.claudeCalls(); n != 0 {
		t.Errorf("claude was started %d times", n)
	}
	// AC-f83fb7b5: 契約の failed の JSON・終了コード 0。
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.ContractVersion != ContractVersion || d.State != "failed" || d.RunID != nil {
		t.Fatalf("exit %d: %+v\n%s", code, d, out.String())
	}
	if !strings.Contains(d.Summary, inputKeepOpenIssue) {
		t.Errorf("summary = %q", d.Summary)
	}
	// AC-b661ce11: 標準エラーに、直し方を含む理由を 1 行。
	stderr := strings.TrimSuffix(errb.String(), "\n")
	if strings.Count(stderr, "\n") != 0 || !strings.Contains(stderr, inputKeepOpenIssue+": { type: integer }") || !strings.Contains(stderr, "resolve") {
		t.Errorf("stderr = %q, want one line that says how to add %s", errb.String(), inputKeepOpenIssue)
	}
}

// 宣言のある定義（組み込み）は、keep_open_issue を渡されて始まり、run の入力に残る。渡さない実行は、いままでどおり始まり、入力を持たない。
// 値が空（keep_open_issue=）は「無い」入力で、宣言の無い定義でも始まる。challenge_issue の読み飛ばしは変わらない。
func TestStartPassesKeepOpenIssueToADefinitionThatDeclaresIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	d, errOut, code := f.start("keep_open_issue=42")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d: %+v\n%s", code, d, errOut)
	}
	if got := string(f.load(*d.RunID).Inputs[inputKeepOpenIssue]); got != "42" {
		t.Errorf("run input keep_open_issue = %q", got)
	}
	cenv, _, _ := f.env()
	_ = Cancel(cenv, *d.RunID)

	d, errOut, code = f.start()
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d: %+v\n%s", code, d, errOut)
	}
	if _, ok := f.load(*d.RunID).Inputs[inputKeepOpenIssue]; ok {
		t.Error("a run started without keep_open_issue has the input")
	}
	_ = Cancel(cenv, *d.RunID)
}

func TestKeepOpenIssueInputsOfAnUndeclaringDefinition(t *testing.T) {
	t.Parallel()
	old := &workflow.Workflow{ID: "old"}
	// 空の値は読み飛ばして、ほかの入力は残す。
	rest, why := keepOpenIssueInputs(old, "old", []string{"issue=42", "keep_open_issue="})
	if why != "" || strings.Join(rest, ",") != "issue=42" {
		t.Errorf("rest %v why %q", rest, why)
	}
	// 値があれば始めない。
	if _, why := keepOpenIssueInputs(old, "old", []string{"keep_open_issue=0"}); why == "" {
		t.Error("a value was accepted by a definition that does not declare the input")
	}
	// 渡されていなければ、何も変えない。
	in := []string{"issue=42", "challenge_issue=7"}
	if rest, why := keepOpenIssueInputs(old, "old", in); why != "" || strings.Join(rest, ",") != strings.Join(in, ",") {
		t.Errorf("rest %v why %q", rest, why)
	}
	// 宣言していれば、渡されたものをそのまま通す。
	declared := &workflow.Workflow{ID: "new", Inputs: []*workflow.Input{{Name: inputKeepOpenIssue}}}
	if rest, why := keepOpenIssueInputs(declared, "new", []string{"keep_open_issue=42"}); why != "" || strings.Join(rest, ",") != "keep_open_issue=42" {
		t.Errorf("rest %v why %q", rest, why)
	}
}
