package flow

import (
	"path/filepath"
	"strings"
	"testing"
)

// 保存の前に始めた実行は、保存の後も、始めたときの定義のハッシュのままで、定義の写しの照合（verifyDefinitionCopy）で止まらない。
// 保存の後に始めた実行（委譲）の記録には、保存した後の定義のハッシュが残る（flow check の sha256 と同じ）。
// AC-80778090・AC-29c6e0b5・AC-b040aa7c
func TestSaveDoesNotTouchARunningRunAndLaterRunsGetTheNewHash(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("hello")
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.2))

	a, errOut, code := f.startFlow("hello")
	if code != ExitOK || a.RunID == nil || a.Definition == nil {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	idA := *a.RunID
	f.waitState(idA, "waiting")
	f.waitRunnerExit(idA)
	hashA := a.Definition.SHA256
	if got := f.checkName("hello").SHA256; got != hashA {
		t.Fatalf("flow check sha256 %s != the run's %s before the save", got, hashA)
	}

	f.mustSave("hello", map[string]any{
		"version": f.version("hello"),
		"steps":   map[string]any{"again": map[string]any{"prompt": "SAVED-PROMPT\n", "budget_usd": 2}},
	})

	if err := verifyDefinitionCopy(f.load(idA)); err != nil {
		t.Errorf("verifyDefinitionCopy after the save = %v", err)
	}
	if got := f.status(idA).Definition; got == nil || got.SHA256 != hashA {
		t.Errorf("the running run's definition = %+v, want sha256 %s", got, hashA)
	}
	newHash := f.checkName("hello").SHA256
	if newHash == "" || newHash == hashA {
		t.Fatalf("the saved definition's sha256 = %q (before %s)", newHash, hashA)
	}
	b, errOut, code := f.startFlow("hello")
	if code != ExitOK || b.RunID == nil || b.Definition == nil {
		t.Fatalf("start after the save: exit %d\n%s", code, errOut)
	}
	if b.Definition.SHA256 != newHash {
		t.Errorf("the run started after the save has sha256 %s, want %s", b.Definition.SHA256, newHash)
	}
	f.waitState(*b.RunID, "waiting")
	f.waitRunnerExit(*b.RunID)
	if p := filepath.Join(runsDir(f.ws), *b.RunID); !strings.Contains(read(t, filepath.Join(p, "definition", "prompts", "hello.md")), "SAVED-PROMPT") {
		t.Errorf("the run started after the save did not copy the saved prompt")
	}
	// 前の実行は、保存の後も続けられる（写しは始めたときの中身のまま）。
	if got := f.resumeGo(idA); got.State == "waiting" && strings.Contains(got.Summary, "changed since the run started") {
		t.Errorf("the earlier run was stopped by the copy check: %+v", got)
	}
	// 再開した実行の runner（別のプロセス）が終わるまで待つ。待たずに試験を終えると、一時ディレクトリの掃除と runner の書き込みが競合する。
	f.waitRunnerExit(idA)
}
