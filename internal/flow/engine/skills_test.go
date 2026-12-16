package engine

// claude のステップの skills（スキルの区画・--add-dir・--disallowedTools の Skill）の試験。偽の claude を使う。
// 各試験のコメントの AC-… は docs/features/flow-skills.md の受入基準の識別子。

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

const skillsSectionTitle = "## このステップで使うスキル"

// skillFixture は、定義の写し（agentFixture の dir）の skills/ にスキル 2 つ（api-review・release-notes）を置いた定義。
// yaml の implement（と fix）ステップの prompt の行の後ろに skills の行を足す。
func newSkillFixture(t *testing.T, yaml string, withSkills map[string]string, prompts, agents map[string]string) *agentFixture {
	t.Helper()
	for step, skills := range withSkills {
		anchor := "  " + step + ":\n    kind: llm\n"
		i := strings.Index(yaml, anchor)
		if i < 0 {
			t.Fatalf("step %s not found", step)
		}
		j := i + strings.Index(yaml[i:], "    prompt: ")
		k := j + strings.Index(yaml[j:], "\n") + 1
		yaml = yaml[:k] + "    skills: " + skills + "\n" + yaml[k:]
	}
	x := newAgentFixture(t, yaml, prompts, agents)
	put := func(rel, body string) {
		p := filepath.Join(x.dir, "skills", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("api-review/SKILL.md", "---\nname: api-review\ndescription: API を\n  レビューする\n---\n手順は references/steps.md\n")
	put("api-review/references/steps.md", "1. 読む\n")
	put("release-notes/SKILL.md", "リリースノートを書く（frontmatter なし）\n")
	return x
}

func skillPrompts() map[string]string {
	return map[string]string{
		"implement.md": "実装する。スキルを呼ばない。\n",
		"fix.md":       "直す。\n",
	}
}

// valuesAfter は argv の flag の後ろの、次の -- で始まる引数までの値。
func valuesAfter(argv []string, name string) []string {
	i := indexOf(argv, name)
	if i < 0 {
		return nil
	}
	var out []string
	for _, a := range argv[i+1:] {
		if strings.HasPrefix(a, "--") {
			break
		}
		out = append(out, a)
	}
	return out
}

// addDirs は argv の --add-dir の値（出てきた順）。
func addDirs(argv []string) []string {
	var out []string
	for i, a := range argv {
		if a == "--add-dir" && i+1 < len(argv) {
			out = append(out, argv[i+1])
		}
	}
	return out
}

// skills を書いたステップの起動の標準入力には、指示文の後ろに区画（スキルごとの名前・description・実行の写しの SKILL.md の絶対パス・4 つの決まり）が付き、
// --add-dir にスキルの写しのフォルダーが 1 つずつ足される。
func TestSkillsSectionAndAddDirArePassed(t *testing.T) { // AC-71a85172・AC-88e78817
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newSkillFixture(t, twoStepYAML, map[string]string{"implement": "[api-review, release-notes]"}, skillPrompts(), nil)
	st, _, _ := x.run(t)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	stdin := f.file(1, "stdin")
	if !strings.Contains(stdin, skillsSectionTitle) {
		t.Fatalf("no skills section in the prompt:\n%s", stdin)
	}
	section := stdin[strings.Index(stdin, skillsSectionTitle):]
	root := filepath.Join(x.dir, "skills")
	api, notes := filepath.Join(root, "api-review"), filepath.Join(root, "release-notes")
	// 定義に書いた順に、名前・description（frontmatter の複数行は 1 行に詰める）・絶対パス。description の無いスキルは省く。
	want := "- `api-review`: API を レビューする\n  SKILL.md: " + filepath.Join(api, "SKILL.md") + "\n" +
		"- `release-notes`\n  SKILL.md: " + filepath.Join(notes, "SKILL.md") + "\n"
	if !strings.Contains(section, want) {
		t.Errorf("the skill list is not as expected; want it to contain:\n%s\ngot:\n%s", want, section)
	}
	for _, rule := range []string{"`SKILL.md` を読んで、手順に従う", "そのスキルのフォルダー", "「スキルを呼ばない」とあっても", "食い違うときは、指示文に従う"} {
		if !strings.Contains(section, rule) {
			t.Errorf("the section lacks the rule %q:\n%s", rule, section)
		}
	}
	// 区画は指示文（本文）の後ろにある。
	if strings.Index(stdin, "スキルを呼ばない。") > strings.Index(stdin, skillsSectionTitle) {
		t.Error("the section is not after the instruction text")
	}
	if got := addDirs(f.argv(1)); !slices.Equal(got, []string{api, notes}) {
		t.Errorf("--add-dir = %v, want %v", got, []string{api, notes})
	}
}

// 続きの起動（session: continue・時間切れの後・上限を上げた後）にも、新しい会話の起動と同じ区画と引数が付く。
func TestSkillsSectionAndArgsArePassedOnEveryContinuation(t *testing.T) { // AC-1a95d39b
	check := func(t *testing.T, f *fake, first, second int) {
		t.Helper()
		if _, ok := flag(f.argv(second), "--resume"); !ok {
			t.Fatalf("call %d is not a resume: %v", second, f.argv(second))
		}
		a, b := f.argv(first), f.argv(second)
		if !slices.Equal(addDirs(a), addDirs(b)) || len(addDirs(b)) != 2 {
			t.Errorf("--add-dir differs: %v / %v", addDirs(a), addDirs(b))
		}
		if !slices.Equal(valuesAfter(a, "--disallowedTools"), valuesAfter(b, "--disallowedTools")) || !slices.Contains(valuesAfter(b, "--disallowedTools"), "Skill") {
			t.Errorf("--disallowedTools differs or lacks Skill: %v / %v", valuesAfter(a, "--disallowedTools"), valuesAfter(b, "--disallowedTools"))
		}
		sec := func(n int) string {
			s := f.file(n, "stdin")
			i := strings.Index(s, skillsSectionTitle)
			if i < 0 {
				t.Fatalf("call %d has no skills section:\n%s", n, s)
			}
			j := strings.Index(s[i:], "\n---\n")
			if j < 0 {
				j = len(s) - i
			}
			return s[i : i+j]
		}
		if sec(first) != sec(second) {
			t.Errorf("the section differs:\n%s\n---\n%s", sec(first), sec(second))
		}
	}
	both := "[api-review, release-notes]"
	t.Run("session continue", func(t *testing.T) {
		f := newFake(t)
		f.respond(0, 0, claudeResult("pass", 0.1))
		x := newSkillFixture(t, twoStepYAML, map[string]string{"implement": both, "fix": both}, skillPrompts(), nil)
		if st, _, _ := x.run(t); st.Status != runstate.StatusSucceeded {
			t.Fatalf("status = %s (%s)", st.Status, st.Reason)
		}
		check(t, f, 1, 2)
	})
	t.Run("after a timeout", func(t *testing.T) {
		f := newFake(t)
		if err := os.WriteFile(filepath.Join(f.dir, "responses", "1.sleep"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		f.respond(2, 0, claudeResult("pass", 0.5))
		x := newSkillFixture(t, timeoutYAML, map[string]string{"implement": both}, skillPrompts(), nil)
		st, e, _ := x.run(t)
		if u := st.Unit(MainUnit); u.Gate == nil {
			t.Fatalf("status = %s (%s); want a wait", st.Status, st.Reason)
		}
		if st = mustResolve(t, e, Resolution{Input: "continue", HasInput: true}); st.Status != runstate.StatusSucceeded {
			t.Fatalf("status = %s (%s)", st.Status, st.Reason)
		}
		check(t, f, 1, 2)
	})
	t.Run("after raising the budget", func(t *testing.T) {
		f := newFake(t)
		f.respond(1, 1, overBudget(2.56))
		f.respond(2, 0, claudeResult("pass", 3.5))
		x := newSkillFixture(t, budgetYAML, map[string]string{"implement": both}, skillPrompts(), nil)
		st, e, _ := x.run(t)
		budgetGate(t, st)
		if st = mustResolve(t, e, raise("2.2")); st.Status != runstate.StatusSucceeded {
			t.Fatalf("status = %s (%s)", st.Status, st.Reason)
		}
		check(t, f, 1, 2)
	})
}

// skills を書いたステップだけ、使わせない道具に Skill が入る（既存の拒否は残る）。同じ定義の skills の無いステップには入らない。
// skills の無いステップの引数と標準入力には、区画も --add-dir も足されない。
func TestSkillToolIsDeniedOnlyOnSkillSteps(t *testing.T) { // AC-60cbae9b・AC-9eec7435
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newSkillFixture(t, twoStepYAML, map[string]string{"implement": "[api-review]"}, skillPrompts(), nil)
	if st, _, _ := x.run(t); st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	with, without := valuesAfter(f.argv(1), "--disallowedTools"), valuesAfter(f.argv(2), "--disallowedTools")
	if !slices.Contains(with, "Skill") {
		t.Errorf("the skill step does not deny Skill: %v", with)
	}
	if slices.Contains(without, "Skill") {
		t.Errorf("the step without skills denies Skill: %v", without)
	}
	// 既存の拒否は残り、足したのは Skill だけ。
	if rest := slices.DeleteFunc(slices.Clone(with), func(s string) bool { return s == "Skill" }); !slices.Equal(rest, without) {
		t.Errorf("the existing denials changed:\nwith skills: %v\nwithout: %v", with, without)
	}
	// skills の無いステップ: --add-dir も区画も無い。
	if got := addDirs(f.argv(2)); len(got) != 0 {
		t.Errorf("--add-dir on the step without skills: %v", got)
	}
	if strings.Contains(f.file(2, "stdin"), skillsSectionTitle) {
		t.Errorf("the step without skills has a skills section:\n%s", f.file(2, "stdin"))
	}
	// skills を足した定義でも、skills の無いステップの標準入力は、その部分の組み立てを足す前と同じ（本文とデータブロックだけ）。
	stdin := f.file(2, "stdin")
	if !strings.HasPrefix(stdin, "直す。\n\n---\n\n## Data attached by the harness runtime\n") || !strings.HasSuffix(stdin, "\n```\n") {
		t.Errorf("the stdin of the step without skills changed:\n%s", stdin)
	}
}

// skills を書いたステップでも、サブエージェント（--agents の値）にはスキルの区画も場所も渡らない（区画は主のステップの指示文だけにある）。
func TestSkillsDoNotReachSubAgents(t *testing.T) { // AC-8171860b
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newSkillFixture(t, twoStepYAML, map[string]string{"implement": "[api-review]"},
		map[string]string{"implement.md": "実装する。@code-reviewer を呼ぶ。\n", "fix.md": "直す。\n"},
		map[string]string{"code-reviewer.md": reviewerDef})
	if st, _, _ := x.run(t); st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	agents, ok := flag(f.argv(1), "--agents")
	if !ok {
		t.Fatalf("no --agents: %v", f.argv(1))
	}
	for _, s := range []string{skillsSectionTitle, "SKILL.md", "api-review", filepath.Join(x.dir, "skills")} {
		if strings.Contains(agents, s) {
			t.Errorf("--agents carries %q: %s", s, agents)
		}
	}
	if !strings.Contains(f.file(1, "stdin"), skillsSectionTitle) {
		t.Error("the main step lost its skills section")
	}
}

// 手で置いたスキル（記録の flow.json が無い定義の skills/<名前>/）も、ステップの skills に書けば、同じ区画と引数が渡る。
// （写しに置かれたスキルは、取り込んだものとファイルとして区別が無い。記録の有無は engine の入力でない。）
func TestHandPlacedSkillIsPassedLikeAnImportedOne(t *testing.T) { // AC-8122cac1
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newSkillFixture(t, twoStepYAML, map[string]string{"implement": "[release-notes]"}, skillPrompts(), nil)
	if _, err := os.Stat(filepath.Join(x.dir, "flow.json")); err == nil {
		t.Fatal("the fixture must not have a flow.json")
	}
	if st, _, _ := x.run(t); st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	dir := filepath.Join(x.dir, "skills", "release-notes")
	if got := addDirs(f.argv(1)); !slices.Equal(got, []string{dir}) {
		t.Errorf("--add-dir = %v, want [%s]", got, dir)
	}
	if !strings.Contains(f.file(1, "stdin"), "SKILL.md: "+filepath.Join(dir, "SKILL.md")) {
		t.Errorf("no section for the hand-placed skill:\n%s", f.file(1, "stdin"))
	}
}

// 写しの SKILL.md が読めなければ、claude を起動せず、ステップを失敗にする。
func TestMissingSkillCopyDoesNotLaunch(t *testing.T) {
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newSkillFixture(t, twoStepYAML, map[string]string{"implement": "[api-review]"}, skillPrompts(), nil)
	if err := os.Remove(filepath.Join(x.dir, "skills", "api-review", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	st, _, _ := x.run(t)
	if st.Status != runstate.StatusFailed || f.calls() != 0 {
		t.Fatalf("status = %s (%s), launches = %d; want failed without launching", st.Status, st.Reason, f.calls())
	}
}
