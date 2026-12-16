package flow

import (
	"path/filepath"
	"testing"
)

// スキルを使わない定義の 2 つのハッシュは、この機能を入れる前に作った固定の値のまま（過去の実績とつながったままにする）。
// 値は、skills を入れる前のコードで、下の小さな定義（試験の中に書いたもの）から作った。
func TestDefinitionWithoutSkillsKeepsBothHashesPinned(t *testing.T) { // AC-c516481f
	t.Parallel()
	const (
		pinnedSHA256  = "ad92bba0b394ffae7eb737e2ec3f69c065021a00d2262407dfe8dd6b5f52375a"
		pinnedContent = "55dd2eb4dccd7bab043a71df9015aa4ff3d02e2557605c299d2dc107a5e28134"
	)
	f := newFixture(t, "5.3.0")
	_, scripts := f.usPutFlow(layoutFolder, "pin-skills", usFlowYAML("pin-skills", "notify"))
	writeFile(t, filepath.Join(scripts, "notify.sh"), "#!/bin/bash\necho pinned\n", 0o755)
	// 指していないスキルがフォルダーにあっても、値は変わらない。
	writeFile(t, filepath.Join(FlowsDir(f.ws), "pin-skills", "skills", "unused", "SKILL.md"), "unused\n", 0o644)
	d, code := f.usStart("pin-skills", f.usWorktree())
	if code != ExitOK || d.Definition == nil {
		t.Fatalf("start exit %d (%+v)", code, d)
	}
	f.waitRunnerExit(*d.RunID)
	if d.Definition.SHA256 != pinnedSHA256 || d.Definition.ContentSHA256 != pinnedContent {
		t.Errorf("sha256 = %s, content_sha256 = %s; want %s and %s", d.Definition.SHA256, d.Definition.ContentSHA256, pinnedSHA256, pinnedContent)
	}
}
