package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// pinnedFlowYAML はファイルの形の定義の固定の中身（allow_pr_merge を書かない）。greet はシステムの指示文、again は共有の置き場の指示文を使う。
// この中身と pinnedFlowPrompt を変えると、下の固定値も変わる。
const pinnedFlowYAML = `schema: harness.workflow/v1
id: pinned
description: 直す前の値を固定する定義
limits:
  budget_usd: 5
steps:
  greet:
    kind: llm
    prompt: prompts/sync-resolve.md
    session: new
    output: schemas/sync-resolve-result.json
    budget_usd: 1
    timeout: 5m
    on: { resolved: again, failure: { fail: greet_failed } }
  again:
    kind: llm
    prompt: prompts/hello.md
    session: new
    output: schemas/sync-resolve-result.json
    budget_usd: 1
    timeout: 5m
    on: { resolved: { done: greeted }, failure: { fail: again_failed } }
`

const pinnedFlowPrompt = "PINNED-PROMPT\n"

// pinnedFlowSHA256 は、フォルダーの形を足す前のコードが上の定義に出した sha256。
const pinnedFlowSHA256 = "defcc372950ff7e9950b85decaa3c9f055c6feb2c0aa208e2d2831ed5507df0a"

// checkJSON は flow check --json を呼び、終了コードと出力を返す。
func (f *fixture) checkJSON(names ...string) (int, checkDoc) {
	f.t.Helper()
	env, out, errb := f.env()
	code := Check(env, CheckOptions{Names: names, JSON: true})
	var doc checkDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		f.t.Fatalf("not JSON: %v\n%s\n%s", err, out, errb)
	}
	return code, doc
}

// ファイルの形の定義は、フォルダーの形を足す前と同じ検査の結果と同じ sha256 になる（期待値は足す前のコードの出力）。
func TestFileLayoutCheckResultAndSHA256AreUnchanged(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	src := filepath.Join(FlowsDir(f.ws), "pinned.yaml")
	prompt := filepath.Join(FlowsDir(f.ws), "prompts", "hello.md")
	writeFile(t, src, pinnedFlowYAML, 0o644)
	writeFile(t, prompt, pinnedFlowPrompt, 0o644)

	check := func() (int, checkDefinition) {
		t.Helper()
		code, doc := f.checkJSON()
		if len(doc.Definitions) != 1 {
			t.Fatalf("definitions = %+v", doc.Definitions)
		}
		return code, doc.Definitions[0]
	}
	passed := checkDefinition{Name: "pinned", Source: "workspace", Kind: "new", Path: src, SHA256: pinnedFlowSHA256, OK: true,
		Problems: []checkProblem{}, Notices: []checkProblem{}, Description: "直す前の値を固定する定義", Inputs: []string{}, BudgetUSD: 5}
	if code, got := check(); code != ExitOK || !reflect.DeepEqual(got, passed) {
		t.Errorf("exit %d\n got %+v\nwant %+v", code, got, passed)
	}

	failed := func(line int, msg string) checkDefinition {
		return checkDefinition{Name: "pinned", Source: "workspace", Kind: "new", Path: src,
			Problems: []checkProblem{{File: src, Line: line, Message: msg}}, Notices: []checkProblem{}, Inputs: []string{}}
	}
	writeFile(t, src, strings.Replace(pinnedFlowYAML, "{ done: greeted }", "{ goto: nowhere }", 1), 0o644)
	want := failed(22, `steps.again.on.resolved: step "nowhere" does not exist`)
	if code, got := check(); code != ExitFailed || !reflect.DeepEqual(got, want) {
		t.Errorf("exit %d\n got %+v\nwant %+v", code, got, want)
	}

	writeFile(t, src, pinnedFlowYAML, 0o644)
	if err := os.Remove(prompt); err != nil {
		t.Fatal(err)
	}
	want = failed(15, `steps.again: prompt "prompts/hello.md" does not exist`)
	if code, got := check(); code != ExitFailed || !reflect.DeepEqual(got, want) {
		t.Errorf("exit %d\n got %+v\nwant %+v", code, got, want)
	}
}
