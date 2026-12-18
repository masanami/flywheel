package flow

// ステップの skills（フォルダーの形のカスタムのフローの <フロー>/skills/<名前>/）の、検査・実行の写し・2 つのハッシュへの算入の試験。
// 各試験のコメントの AC-… は、docs/features/flow-skills.md の受入基準の識別子。実物の claude は呼ばない。

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// skillFlow は testdata の hello をフォルダーの形（<名前>/flow.yaml）で置き、2 つ目の llm ステップ（again）に extra の行を足す
// （例: "    skills: [api-review]\n"）。フォルダーを返す。
func (f *fixture) skillFlow(name, extra string) string {
	f.t.Helper()
	dir := f.folderFlow(name)
	src := filepath.Join(dir, "flow.yaml")
	yaml := readText(f.t, src)
	const anchor = "    prompt: prompts/hello.md\n"
	if !strings.Contains(yaml, anchor) {
		f.t.Fatalf("anchor missing in %s", src)
	}
	writeFile(f.t, src, strings.Replace(yaml, anchor, anchor+extra, 1), 0o644)
	return dir
}

// putSkill はフローのフォルダー dir の skills/<名前>/ にファイルを置く（rel → 中身。末尾が "*" の rel は実行権限つき）。
func putSkill(t *testing.T, dir, name string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, "*") {
			rel, mode = strings.TrimSuffix(rel, "*"), 0o755
		}
		writeFile(t, filepath.Join(dir, "skills", name, filepath.FromSlash(rel)), body, mode)
	}
}

// goodSkill は SKILL.md・参照ファイル・スクリプトを持つスキル（隠しファイルと入れ子を含む）。
func goodSkill() map[string]string {
	return map[string]string{
		"SKILL.md":            "---\nname: api-review\ndescription: API をレビューする\n---\n手順は references/steps.md\n",
		"references/steps.md": "1. 読む\n",
		"scripts/run.sh*":     "#!/bin/sh\necho run\n",
		".hidden":             "hidden\n",
	}
}

// resolveFolder は名前の定義を検査して返す（ハッシュと写しを読むために、実行は始めない）。呼び出し側が cleanup する。
func (f *fixture) resolveFolder(name string) *definition {
	f.t.Helper()
	env, _, _ := f.env()
	env = env.withDefaults()
	layout, err := ensureAssets(env)
	if err != nil {
		f.t.Fatal(err)
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		f.t.Fatal(err)
	}
	d, err := resolveDefinition(f.ws, name, layout.WorkflowDir, plugin.ScriptsDir, filepath.Join(f.root, "stage"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(d.cleanup)
	return d
}

// hashes は検査を通った定義の sha256 と content_sha256。
func (f *fixture) hashes(name string) (sha, content string) {
	f.t.Helper()
	d := f.resolveFolder(name)
	if !d.ok() {
		f.t.Fatalf("%s does not pass the check: %v", name, d.Problems)
	}
	return d.SHA256, d.ContentSHA256
}

// 使えない skills の指定（検証方法の表）は、flow check で誤りになり、flow start は実行のフォルダを作らずに終わる。
func TestUnusableSkillsSpecsAreCheckErrorsAndStartNothing(t *testing.T) { // AC-c473c680
	t.Parallel()
	type tc struct {
		name  string
		extra string
		setup func(t *testing.T, dir string)
		file  func(dir string) string // 誤りが指すファイル
		msg   string
		line  bool // 行番号が出る
	}
	flowYAML := func(dir string) string { return filepath.Join(dir, "flow.yaml") }
	skillMD := func(dir string) string { return filepath.Join(dir, "skills", "api-review", "SKILL.md") }
	skillDir := func(dir string) string { return filepath.Join(dir, "skills", "api-review") }
	use := "    skills: [api-review]\n"
	cases := []tc{
		{name: "missing skill", extra: use, file: skillDir, msg: "スキルのフォルダーが無い"},
		{name: "no SKILL.md", extra: use, setup: func(t *testing.T, dir string) { putSkill(t, dir, "api-review", map[string]string{"other.md": "x\n"}) },
			file: skillMD, msg: "SKILL.md が無い"},
		{name: "empty SKILL.md", extra: use, setup: func(t *testing.T, dir string) { putSkill(t, dir, "api-review", map[string]string{"SKILL.md": " \n\n"}) },
			file: skillMD, msg: "SKILL.md が空"},
		{name: "SKILL.md is not UTF-8", extra: use, setup: func(t *testing.T, dir string) {
			putSkill(t, dir, "api-review", map[string]string{"SKILL.md": "ok \xff\xfe\n"})
		},
			file: skillMD, msg: "UTF-8"},
		{name: "same name twice", extra: "    skills: [api-review, api-review]\n", setup: func(t *testing.T, dir string) { putSkill(t, dir, "api-review", goodSkill()) },
			file: flowYAML, msg: `duplicate value "api-review"`, line: true},
		{name: "path in the name", extra: "    skills: [\"../x\"]\n", file: flowYAML, msg: "must match", line: true},
		{name: "upper case name", extra: "    skills: [API-Review]\n", file: flowYAML, msg: "must match", line: true},
		{name: "on a step that is not llm", extra: "", setup: func(t *testing.T, dir string) {
			putSkill(t, dir, "api-review", goodSkill())
			p := flowYAML(dir)
			writeFile(t, p, strings.Replace(readText(t, p), "    type: input\n", "    type: input\n    skills: [api-review]\n", 1), 0o644)
		}, file: flowYAML, msg: "only allowed on an llm step", line: true},
		{name: "symlink in the skill", extra: use, setup: func(t *testing.T, dir string) {
			putSkill(t, dir, "api-review", goodSkill())
			if err := os.Symlink("/etc/hosts", filepath.Join(dir, "skills", "api-review", "references", "link.md")); err != nil {
				t.Fatal(err)
			}
		}, file: func(dir string) string { return filepath.Join(dir, "skills", "api-review", "references", "link.md") }, msg: msgSymlink},
		{name: "over 10 MiB", extra: use, setup: func(t *testing.T, dir string) {
			putSkill(t, dir, "api-review", map[string]string{"SKILL.md": "skill\n", "big.bin": strings.Repeat("x", maxSkillBytes-len("skill\n")+1)})
		}, file: skillDir, msg: "上限"},
		{name: "tools without Read", extra: use + "    tools: [Bash, Edit]\n", setup: func(t *testing.T, dir string) { putSkill(t, dir, "api-review", goodSkill()) },
			file: flowYAML, msg: "tools must include Read", line: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "5.3.0")
			dir := f.skillFlow("with-skills", c.extra)
			if c.setup != nil {
				c.setup(t, dir)
			}
			d := f.checkName("with-skills")
			if d.OK || !hasProblem(d, c.file(dir), c.msg) {
				t.Fatalf("check = ok %v, problems %s; want a problem in %s with %q", d.OK, usProblemsText(d), c.file(dir), c.msg)
			}
			if c.line {
				for _, p := range d.Problems {
					if strings.Contains(p.Message, c.msg) && p.Line == 0 {
						t.Errorf("problem %+v has no line number", p)
					}
				}
			}
			f.assertNotStarted("with-skills", c.msg)
		})
	}
}

// tools を書かないステップと、Read を含む tools のステップは通る。
func TestSkillsPassWithoutToolsOrWithRead(t *testing.T) { // AC-c473c680
	t.Parallel()
	for name, extra := range map[string]string{"no tools": "    skills: [api-review]\n", "with Read": "    skills: [api-review]\n    tools: [Read, Bash]\n"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.skillFlow("with-skills", extra)
			putSkill(t, dir, "api-review", goodSkill())
			if d := f.checkName("with-skills"); !d.OK {
				t.Errorf("check = %s", usProblemsText(d))
			}
		})
	}
}

// 1 ファイルの形のフローとシステムのフローの定義に skills を書くと、検査の誤りになる。
func TestSkillsInAFileFormOrBuiltinDefinitionAreRejected(t *testing.T) { // AC-c473c680・AC-ebfd40bd
	t.Parallel()
	t.Run("file form", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		src := f.placeFlow("hello", "hello")
		writeFile(t, src, strings.Replace(readText(t, src), "    prompt: prompts/hello.md\n", "    prompt: prompts/hello.md\n    skills: [api-review]\n", 1), 0o644)
		d := f.checkName("hello")
		if d.OK || !hasProblem(d, src, "フォルダーの形") {
			t.Fatalf("check = ok %v, %s", d.OK, usProblemsText(d))
		}
		if !strings.Contains(usProblemsText(d), "hello.yaml:") || d.Problems[0].Line == 0 {
			t.Errorf("want a line number in the original file: %s", usProblemsText(d))
		}
		f.assertNotStarted("hello", "フォルダーの形")
	})
	t.Run("builtin", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		yaml := readText(t, filepath.Join("testdata", "workspace-flows", "hello.yaml"))
		f.rewriteBuiltin("hello.yaml", strings.Replace(yaml, "    prompt: prompts/hello.md\n", "    prompt: prompts/hello.md\n    skills: [api-review]\n", 1))
		f.rewriteBuiltin("prompts/hello.md", "builtin hello\n")
		d := f.checkName("hello")
		if d.OK || d.Source != runstate.DefinitionBuiltin || !strings.Contains(usProblemsText(d), "flywheel に付いてくるフロー") {
			t.Fatalf("check = ok %v source %s, %s", d.OK, d.Source, usProblemsText(d))
		}
		f.assertNotStarted("hello", "flywheel に付いてくるフロー")
	})
}

// Codex を主体にするステップに skills を書くと、そのステップの行番号と「Codex のステップには対応していない」ことが誤りになり、
// 実行は始まらない。claude のステップだけに書けば通る（claude と Codex のステップが混ざる定義）。
func TestSkillsOnACodexStepAreRejectedAndOnAClaudeStepPass(t *testing.T) { // AC-ee9dc51a
	t.Parallel()
	mixed := func(t *testing.T, codexSkills bool) (*fixture, string) {
		f := newFixture(t, "5.3.0")
		dir := f.skillFlow("mixed", "    skills: [api-review]\n")
		putSkill(t, dir, "api-review", goodSkill())
		src := filepath.Join(dir, "flow.yaml")
		yaml := readText(t, src)
		// greet を Codex のステップにする（skills は again の claude のステップのまま）。
		yaml = strings.Replace(yaml, "    prompt: prompts/sync-resolve.md\n", "    prompt: prompts/sync-resolve.md\n    engine: codex\n", 1)
		if codexSkills {
			yaml = strings.Replace(yaml, "    engine: codex\n", "    engine: codex\n    skills: [api-review]\n", 1)
		}
		writeFile(t, src, yaml, 0o644)
		return f, src
	}
	t.Run("codex step", func(t *testing.T) {
		f, src := mixed(t, true)
		d := f.checkName("mixed")
		if d.OK || !hasProblem(d, src, "skills is not supported by a Codex step yet") {
			t.Fatalf("check = ok %v, %s", d.OK, usProblemsText(d))
		}
		for _, p := range d.Problems {
			if strings.Contains(p.Message, "Codex step") && (p.Line == 0 || !strings.Contains(p.Message, "steps.greet")) {
				t.Errorf("problem %+v: want the step's line and id", p)
			}
		}
		f.assertNotStarted("mixed", "skills is not supported by a Codex step yet")
	})
	t.Run("claude step only", func(t *testing.T) {
		f, _ := mixed(t, false)
		if d := f.checkName("mixed"); !d.OK {
			t.Errorf("check = %s", usProblemsText(d))
		}
	})
}

// skills を持つ定義で、ちょうど 10 MiB は通り、1 バイト超えると誤りになる。.git と .DS_Store は容量に数えない。
func TestSkillSizeLimitBoundary(t *testing.T) { // AC-c473c680
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("with-skills", "    skills: [api-review]\n")
	const md = "skill\n"
	putSkill(t, dir, "api-review", map[string]string{"SKILL.md": md, "big.bin": strings.Repeat("x", maxSkillBytes-len(md))})
	putSkill(t, dir, "api-review", map[string]string{".git/objects/blob": strings.Repeat("g", 1<<20), "refs/.DS_Store": strings.Repeat("d", 1<<20)})
	if d := f.checkName("with-skills"); !d.OK {
		t.Fatalf("exactly 10 MiB (.git and .DS_Store not counted): %s", usProblemsText(d))
	}
	putSkill(t, dir, "api-review", map[string]string{"one-more": "y"})
	if d := f.checkName("with-skills"); d.OK || !hasProblem(d, filepath.Join(dir, "skills", "api-review"), "上限") {
		t.Errorf("10 MiB + 1 byte: ok %v, %s", d.OK, usProblemsText(d))
	}
}

// collectSkillFiles は、どの深さでも .git と .DS_Store を除き、隠しファイルを含め、実行権限を読み、シンボリックリンクと通常でないファイルを
// 場所を示して誤りにする。
func TestCollectSkillFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	skill := filepath.Join(dir, "skills", "s")
	putSkill(t, dir, "s", goodSkill())
	putSkill(t, dir, "s", map[string]string{".DS_Store": "x", "a/.DS_Store": "x", "a/.git/HEAD": "x", ".git/HEAD": "x", "a/b/.hidden2": "h"})
	files, ps := collectSkillFiles(skill)
	if len(ps) != 0 {
		t.Fatal(ps)
	}
	var got []string
	for _, f := range files {
		got = append(got, fmt.Sprintf("%s:%v", f.Rel, f.Exec))
	}
	want := ".hidden:false,SKILL.md:false,a/b/.hidden2:false,references/steps.md:false,scripts/run.sh:true"
	if strings.Join(got, ",") != want {
		t.Errorf("files = %v, want %s", got, want)
	}

	if err := syscall.Mkfifo(filepath.Join(skill, "pipe"), 0o644); err != nil {
		t.Skipf("cannot make a named pipe: %v", err)
	}
	if _, ps := collectSkillFiles(skill); len(ps) != 1 || ps[0].File != filepath.Join(skill, "pipe") {
		t.Errorf("named pipe: problems = %v", ps)
	}
}

// 実行の写しのスキルは、実行権限のあるファイルが 0555、ほかは 0444。どのステップも指していないスキルは、写しに入らない。
func TestRunCopiesOnlyTheUsedSkillsAsReadOnly(t *testing.T) { // AC-3888f640・AC-1becc70e
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("with-skills", "    skills: [api-review]\n")
	putSkill(t, dir, "api-review", goodSkill())
	putSkill(t, dir, "api-review", map[string]string{".DS_Store": "junk", ".git/HEAD": "ref"})
	putSkill(t, dir, "unused", map[string]string{"SKILL.md": "unused\n"})
	d := f.startAndWait("with-skills")
	copyDir := filepath.Join(runsDir(f.ws), *d.RunID, runstate.DefinitionDir, "skills")

	modes := map[string]os.FileMode{}
	_ = filepath.WalkDir(copyDir, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			rel, _ := filepath.Rel(copyDir, p)
			fi, _ := os.Lstat(p)
			modes[filepath.ToSlash(rel)] = fi.Mode().Perm()
		}
		return nil
	})
	want := map[string]os.FileMode{
		"api-review/.hidden":             0o444,
		"api-review/SKILL.md":            0o444,
		"api-review/references/steps.md": 0o444,
		"api-review/scripts/run.sh":      0o555,
	}
	if fmt.Sprint(modes) != fmt.Sprint(want) {
		t.Errorf("copy = %v, want %v (no unused skill, no .git, no .DS_Store)", modes, want)
	}
	st := f.load(*d.RunID)
	if got := strings.Join(st.Definition.WorkspaceSkills, ","); got != "skills/api-review/.hidden,skills/api-review/SKILL.md,skills/api-review/references/steps.md,skills/api-review/scripts/run.sh" {
		t.Errorf("record = %s", got)
	}
	if err := verifyDefinitionCopy(st); err != nil {
		t.Errorf("verifyDefinitionCopy of an untouched copy = %v", err)
	}
}

// ステップが使うスキルのどのファイルの中身を変えても・ファイルを足す・消す・名前を変えても、sha256 と content_sha256 がどちらも変わる。
// どのステップも指していないスキルの変更・.DS_Store や .git の追加・実行権限の変更では、どちらも変わらない。
func TestSkillFilesEnterBothHashes(t *testing.T) { // AC-f667d3b1・AC-ff20905c
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("with-skills", "    skills: [api-review]\n")
	putSkill(t, dir, "api-review", goodSkill())
	putSkill(t, dir, "unused", map[string]string{"SKILL.md": "unused\n"})
	sha, content := f.hashes("with-skills")
	skill := filepath.Join(dir, "skills", "api-review")

	changes := []struct {
		name  string
		apply func()
		undo  func()
	}{
		{"SKILL.md", func() { writeFile(t, filepath.Join(skill, "SKILL.md"), "changed\n", 0o644) }, func() { putSkill(t, dir, "api-review", map[string]string{"SKILL.md": goodSkill()["SKILL.md"]}) }},
		{"a reference", func() { writeFile(t, filepath.Join(skill, "references", "steps.md"), "2. 書く\n", 0o644) }, func() { putSkill(t, dir, "api-review", map[string]string{"references/steps.md": "1. 読む\n"}) }},
		{"a script", func() { writeFile(t, filepath.Join(skill, "scripts", "run.sh"), "#!/bin/sh\necho changed\n", 0o755) }, func() { putSkill(t, dir, "api-review", map[string]string{"scripts/run.sh*": "#!/bin/sh\necho run\n"}) }},
		{"a hidden file", func() { writeFile(t, filepath.Join(skill, ".hidden"), "x\n", 0o644) }, func() { putSkill(t, dir, "api-review", map[string]string{".hidden": "hidden\n"}) }},
		{"an added file", func() { writeFile(t, filepath.Join(skill, "extra.md"), "x\n", 0o644) }, func() { _ = os.Remove(filepath.Join(skill, "extra.md")) }},
		{"a removed file", func() { _ = os.Remove(filepath.Join(skill, "references", "steps.md")) }, func() { putSkill(t, dir, "api-review", map[string]string{"references/steps.md": "1. 読む\n"}) }},
		{"a renamed file", func() {
			_ = os.Rename(filepath.Join(skill, "references", "steps.md"), filepath.Join(skill, "references", "steps2.md"))
		}, func() {
			_ = os.Rename(filepath.Join(skill, "references", "steps2.md"), filepath.Join(skill, "references", "steps.md"))
		}},
	}
	for _, c := range changes {
		c.apply()
		if s, ct := f.hashes("with-skills"); s == sha || ct == content {
			t.Errorf("%s: sha256 changed %v, content_sha256 changed %v; want both changed", c.name, s != sha, ct != content)
		}
		c.undo()
		if s, ct := f.hashes("with-skills"); s != sha || ct != content {
			t.Fatalf("%s: undo did not restore the hashes", c.name)
		}
	}

	same := []struct {
		name  string
		apply func()
	}{
		{"an unused skill's content", func() { writeFile(t, filepath.Join(dir, "skills", "unused", "SKILL.md"), "changed\n", 0o644) }},
		{"an unused skill added", func() { putSkill(t, dir, "never-used", map[string]string{"SKILL.md": "x\n"}) }},
		{"an invalid unused skill", func() { putSkill(t, dir, "broken", map[string]string{"other": "x"}) }},
		{".DS_Store", func() {
			putSkill(t, dir, "api-review", map[string]string{".DS_Store": "finder", "references/.DS_Store": "finder"})
		}},
		{".git", func() { putSkill(t, dir, "api-review", map[string]string{".git/HEAD": "ref"}) }},
		{"the execute bit", func() { _ = os.Chmod(filepath.Join(skill, "scripts", "run.sh"), 0o644) }},
	}
	for _, c := range same {
		c.apply()
		if s, ct := f.hashes("with-skills"); s != sha || ct != content {
			t.Errorf("%s: sha256 %s→%s, content_sha256 %s→%s; want both unchanged", c.name, sha, s, content, ct)
		}
	}
}

// 複数のステップが同じスキルを指しても、スキルのファイルの材料は 1 回だけ。材料は sha256 には definitionHashWithSkills の
// skills/<名前>/<相対パス>、content_sha256 には contentHash の同じパスで入る。
func TestSharedSkillIsCountedOnce(t *testing.T) { // AC-f667d3b1
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("with-skills", "    skills: [api-review]\n")
	putSkill(t, dir, "api-review", map[string]string{"SKILL.md": "skill\n", "ref.md": "ref\n"})
	one, oneContent := f.hashes("with-skills")
	// greet のステップも同じスキルを指す。
	src := filepath.Join(dir, "flow.yaml")
	writeFile(t, src, strings.Replace(readText(t, src), "    prompt: prompts/sync-resolve.md\n", "    prompt: prompts/sync-resolve.md\n    skills: [api-review]\n", 1), 0o644)
	// YAML が変わるので、期待値は定義の組み立て直しで作る。
	yaml := []byte(readText(t, src))
	want := definitionHashWithSkills(yaml, map[string][]byte{"prompts/sync-resolve.md": []byte("FOLDER-SYNC-PROMPT\n"), "prompts/hello.md": []byte("FOLDER-HELLO-PROMPT\n")}, nil,
		map[string][]byte{"skills/api-review/SKILL.md": []byte("skill\n"), "skills/api-review/ref.md": []byte("ref\n")})
	two, twoContent := f.hashes("with-skills")
	if two != want {
		t.Errorf("sha256 = %s, want %s (each skill file once)", two, want)
	}
	d := f.resolveFolder("with-skills")
	files, err := definitionFiles(d.WF, "")
	if err != nil {
		t.Fatal(err)
	}
	var skillPaths []string
	for _, cf := range files {
		if strings.HasPrefix(cf.Path, "skills/") {
			skillPaths = append(skillPaths, cf.Path)
		}
	}
	if strings.Join(skillPaths, ",") != "skills/api-review/SKILL.md,skills/api-review/ref.md" && strings.Join(skillPaths, ",") != "skills/api-review/ref.md,skills/api-review/SKILL.md" {
		t.Errorf("skill materials = %v, want each file once", skillPaths)
	}
	if one == two || oneContent == twoContent {
		t.Errorf("hashes did not change with the YAML: %s %s", one, two)
	}
	// スキルを使わない定義のハッシュ関数は、skills が無ければ前と同じバイト列になる。
	if definitionHashWithSkills(yaml, nil, nil, nil) != definitionHashWithScripts(yaml, nil, nil) {
		t.Error("definitionHashWithSkills without skills differs from definitionHashWithScripts")
	}
}

// 実行を始めた後に、元のスキルとフローの skills/ を書き換えても、その実行は始めた時点の写しで動き、開き直しの照合も通る。
// 写しのスキルが変わっていれば（中身の変更・欠け・足されたファイル）、開き直しは断られる。
func TestResumeRefusesATamperedSkillCopy(t *testing.T) { // AC-5c637a70
	t.Parallel()
	for _, tamper := range []string{"rewrite", "remove", "add"} {
		t.Run(tamper, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.skillFlow("with-skills", "    skills: [api-review]\n")
			putSkill(t, dir, "api-review", goodSkill())
			d := f.startAndWait("with-skills")
			id := *d.RunID
			if err := verifyDefinitionCopy(f.load(id)); err != nil {
				t.Fatalf("an untouched copy: %v", err)
			}
			// フローの skills/ を書き換えても、写しの照合は通る。
			writeFile(t, filepath.Join(dir, "skills", "api-review", "SKILL.md"), "changed in the flow folder\n", 0o644)
			if err := verifyDefinitionCopy(f.load(id)); err != nil {
				t.Fatalf("after changing the flow's skills/: %v", err)
			}

			copyDir := filepath.Join(runsDir(f.ws), id, runstate.DefinitionDir, "skills", "api-review")
			want := "changed since the run started"
			switch tamper {
			case "rewrite":
				p := filepath.Join(copyDir, "references", "steps.md")
				if err := os.Chmod(p, 0o644); err != nil {
					t.Fatal(err)
				}
				writeFile(t, p, "tampered\n", 0o644)
			case "remove":
				want = "cannot read the copy of the workspace skill file skills/api-review/references/steps.md"
				if err := os.Remove(filepath.Join(copyDir, "references", "steps.md")); err != nil {
					t.Fatal(err)
				}
			case "add":
				writeFile(t, filepath.Join(copyDir, "added.md"), "added\n", 0o644)
			}
			if err := verifyDefinitionCopy(f.load(id)); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("verifyDefinitionCopy = %v, want %q", err, want)
			}
			env, out, _ := f.env()
			Resume(env, ResumeOptions{ID: id, Input: "go", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-ws"})
			if r := decodeDoc(t, out.String()); r.State != "waiting" || !strings.Contains(r.Summary, want) {
				t.Errorf("resume with a tampered skill copy: %+v", r)
			}
		})
	}
}

// スキルの欄の無い過去の実行の記録（workspace_skills の無い run_started）は、開き直せる。スキルを使う定義でも、欄が無ければ照合しない。
func TestARunRecordWithoutTheSkillsFieldIsReopened(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	d := f.startAndWait("hello")
	st := f.load(*d.RunID)
	if st.Definition == nil || len(st.Definition.WorkspaceSkills) != 0 {
		t.Fatalf("definition = %+v, want no skills record", st.Definition)
	}
	raw, err := os.ReadFile(filepath.Join(runsDir(f.ws), *d.RunID, "events.jsonl"))
	if err != nil {
		entries, _ := os.ReadDir(filepath.Join(runsDir(f.ws), *d.RunID))
		t.Fatalf("%v (%v)", err, entries)
	}
	if bytes.Contains(raw, []byte("workspace_skills")) {
		t.Errorf("a definition without skills wrote workspace_skills into the record")
	}
	if err := verifyDefinitionCopy(st); err != nil {
		t.Errorf("verifyDefinitionCopy = %v", err)
	}
	env, out, _ := f.env()
	if code := Resume(env, ResumeOptions{ID: *d.RunID, Input: "go", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-ws"}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, out)
	}
	// 再開した runner が書き終えるのを待つ（待たないと、一時ディレクトリの片付けと重なって落ちる）。
	f.waitState(*d.RunID, "succeeded")
	f.waitRunnerExit(*d.RunID)
}
