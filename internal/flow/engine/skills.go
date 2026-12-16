package engine

// ステップの skills（フォルダーの形のカスタムのフローのスキル）を claude の起動へ渡す。設計は docs/features/flow-skills.md の機能要件 3。
//
// スキルは、実行の写し（e.WF.Dir/skills/<名前>/）から読む。元のフローのフォルダーは読まない（始めた後に書き換えられても、
// その実行は始めた時点の中身で動く）。skills の無いステップには何も足さない。サブエージェント（--agents）には区画を渡さない。

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// skillsDir は実行の写しの中のスキルの置き場の名前。
const skillsDir = "skills"

// skillsLaunch は skills のあるステップの起動に足すもの。skills の無いステップでは零の値（何も足さない）。
type skillsLaunch struct {
	Section []byte   // 指示文の後ろへ足す区画
	Dirs    []string // --add-dir へ足す、スキルの写しのフォルダー（定義に書いた順）
}

// skillsLaunchFor は step のスキルの区画と --add-dir の値を、実行の写しから作る。写しの SKILL.md が読めなければ起動しない理由を返す。
func (e *Engine) skillsLaunchFor(step *workflow.Step) (skillsLaunch, error) {
	if len(step.Skills) == 0 || step.Provider() == "codex" {
		return skillsLaunch{}, nil
	}
	root, err := filepath.Abs(filepath.Join(e.WF.Dir, skillsDir))
	if err != nil {
		return skillsLaunch{}, err
	}
	var buf bytes.Buffer
	buf.WriteString("\n\n---\n\n## このステップで使うスキル\n\n")
	buf.WriteString("このステップでは、次のスキルを使える。各スキルは、フォルダーに置いたファイルとして読む（`Skill` の道具では呼べない）。\n\n")
	var dirs []string
	for _, name := range step.Skills {
		dir := filepath.Join(root, name)
		md := filepath.Join(dir, "SKILL.md")
		data, err := os.ReadFile(md)
		if err != nil {
			return skillsLaunch{}, fmt.Errorf("cannot read the copy of skill %q (%s): %w", name, md, err)
		}
		fmt.Fprintf(&buf, "- `%s`", name)
		if d := workflow.SkillDescription(data); d != "" {
			fmt.Fprintf(&buf, ": %s", strings.Join(strings.Fields(d), " "))
		}
		fmt.Fprintf(&buf, "\n  SKILL.md: %s\n", md)
		dirs = append(dirs, dir)
	}
	buf.WriteString("\n決まり:\n")
	buf.WriteString("- スキルの手順が必要になったら、その `SKILL.md` を読んで、手順に従う。\n")
	buf.WriteString("- スキルの中の相対パスは、そのスキルのフォルダー（`SKILL.md` のあるフォルダー）から読む。\n")
	buf.WriteString("- 上の指示文に「スキルを呼ばない」とあっても、ここに並べたスキルを読んで従うことは妨げない。\n")
	buf.WriteString("- 上の指示文とスキルの内容が食い違うときは、指示文に従う。\n")
	return skillsLaunch{Section: buf.Bytes(), Dirs: dirs}, nil
}
