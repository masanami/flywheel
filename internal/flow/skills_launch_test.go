package flow

// スキルを使うステップの起動（実行の写しからの受け渡し）の、フローの入口からの試験。偽の claude を使う。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 実行を始めた後にフローの skills/ を書き換えても、その実行の後のステップには、始めた時点の中身（実行の写し）が渡る。
// 手で置いたスキル（flow.json が無い）でも、flow check が通り、区画と引数が渡る。
func TestLaterStepsGetTheSkillCopyTakenAtStart(t *testing.T) { // AC-8868fa89・AC-8122cac1
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("with-skills", "    skills: [api-review]\n")
	putSkill(t, dir, "api-review", goodSkill())
	if _, err := os.Stat(filepath.Join(dir, "flow.json")); err == nil {
		t.Fatal("the fixture must be a hand-placed skill without flow.json")
	}
	if d := f.checkName("with-skills"); !d.OK {
		t.Fatalf("check = %s", usProblemsText(d))
	}
	d := f.startAndWait("with-skills") // greet（skills なし）→ 待ち。ここまでが「始めた後」
	id := *d.RunID
	// 実行の途中で、フローの skills/ を書き換える（SKILL.md・参照ファイルの中身を変え、ファイルを足す）。
	putSkill(t, dir, "api-review", map[string]string{"SKILL.md": "REWRITTEN AFTER START\n", "references/steps.md": "REWRITTEN\n", "extra.md": "x\n"})

	env, out, _ := f.env()
	Resume(env, ResumeOptions{ID: id, Input: "go", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-ws"})
	if r := decodeDoc(t, out.String()); r.State == "failed" {
		t.Fatalf("resume: %+v", r)
	}
	f.waitRunnerExit(id)

	copySkill := filepath.Join(runsDir(f.ws), id, runstate.DefinitionDir, "skills", "api-review")
	stdin := readText(t, filepath.Join(f.fdir, "calls", "2.stdin"))
	if !strings.Contains(stdin, "SKILL.md: "+filepath.Join(copySkill, "SKILL.md")) {
		t.Errorf("the second step's prompt does not point at the run copy %s:\n%s", copySkill, stdin)
	}
	argv := readText(t, filepath.Join(f.fdir, "calls", "2.argv"))
	if !strings.Contains(argv, "--add-dir\n"+copySkill+"\n") {
		t.Errorf("--add-dir does not point at the run copy:\n%s", argv)
	}
	if strings.Contains(stdin+argv, filepath.Join(dir, "skills")) {
		t.Errorf("the launch points at the flow folder, not the copy")
	}
	if got := readText(t, filepath.Join(copySkill, "SKILL.md")); got != goodSkill()["SKILL.md"] {
		t.Errorf("the copy's SKILL.md = %q, want the content at the start", got)
	}
	if got := readText(t, filepath.Join(copySkill, "references", "steps.md")); got != goodSkill()["references/steps.md"] {
		t.Errorf("the copy's reference = %q, want the content at the start", got)
	}
	if _, err := os.Stat(filepath.Join(copySkill, "extra.md")); err == nil {
		t.Error("a file added after the start is in the copy")
	}
}
