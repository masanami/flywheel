package assets_test

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// AC-d0b68fa3: 組み込みのフローの定義（impl・impl-heavy・impl-minimal・Codex 主体の形・merge-to-default・spec-draft とその派生）は、すべて定義の検査
// （flywheel flow check が使う）を通る。マージを許した AI のステップへ入る遷移の規則（internal/flow/workflow/mergeentry.go）を足しても、
// 組み込みの定義が 1 本も落ちないことを、埋め込んだ定義の全部で確かめる。
func TestEveryEmbeddedWorkflowPassesTheDefinitionCheck(t *testing.T) {
	files, err := fs.Glob(assets.FS, "workflows/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no embedded workflow definitions found")
	}
	seen := map[string]bool{}
	for _, f := range files {
		id := strings.TrimSuffix(path.Base(f), ".yaml")
		seen[id] = true
		t.Run(id, func(t *testing.T) { validateEmbedded(t, id) })
	}
	for _, id := range []string{"impl", "impl-heavy", "impl-minimal", "ticket-codex", "ticket-light-codex", "merge-to-default", "merge-to-default-codex", "spec-draft", "spec-draft-codex"} {
		if !seen[id] {
			t.Errorf("embedded definition %q is not among the checked definitions", id)
		}
	}
}
