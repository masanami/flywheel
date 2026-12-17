package flow

// 動かないおそれの知らせ（docs/features/flow-skills.md の機能要件 5）の試験。実物の claude は呼ばない。

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type wantNotice struct {
	kind  string
	file  string
	line  int
	match string
}

func noticeSkillFiles(files map[string]string) []skillContent {
	var out []skillContent
	for rel, body := range files {
		out = append(out, skillContent{Rel: rel, Data: []byte(body)})
	}
	return out
}

func gotNotices(ns []skillNotice) []wantNotice {
	out := []wantNotice{}
	for _, n := range ns {
		out = append(out, wantNotice{n.Kind, n.File, n.Line, n.Match})
	}
	return out
}

// 仕様の表の 4 種類の書き方を 1 つずつ。種類・ファイル・行・見つけた文字列・案内を確かめる。
func TestDetectSkillNoticesTable(t *testing.T) { // AC-b8b1e2bd AC-de9fa256 AC-bfa854a3 AC-8fd70f52
	t.Parallel()
	const (
		call = noticeCallsOtherSkill
		ask  = noticeAsksUser
		file = noticeUsesUncopiedFile
		inv  = noticeAssumesInvocation
	)
	cases := []struct {
		name  string
		files map[string]string
		want  []wantNotice
	}{
		{"slash call", map[string]string{"SKILL.md": "a\n/api-review を呼ぶ\n"}, []wantNotice{{call, "SKILL.md", 2, "/api-review"}}},
		{"slash call after paren and backtick", map[string]string{"SKILL.md": "(/a) `/b`\n（/c）\n"},
			[]wantNotice{{call, "SKILL.md", 1, "/a"}, {call, "SKILL.md", 1, "/b"}, {call, "SKILL.md", 2, "/c"}}},
		{"plugin slash call", map[string]string{"SKILL.md": "run /claude-harness:impl now\n"}, []wantNotice{{call, "SKILL.md", 1, "/claude-harness:impl"}}},
		{"plugin name in backticks", map[string]string{"SKILL.md": "use `claude-harness:impl` and claude-harness:impl\n"}, []wantNotice{{call, "SKILL.md", 1, "claude-harness:impl"}}},
		{"Skill tool", map[string]string{"SKILL.md": "`Skill` と Skill(x) と Skill tool\n"},
			[]wantNotice{{call, "SKILL.md", 1, "Skill"}, {call, "SKILL.md", 1, "Skill("}}},
		{"slash not a call", map[string]string{"SKILL.md": "/usr/bin /src.go /a_b a/b https://e.com/foo and/or\n"}, []wantNotice{}},
		{"ask phrases", map[string]string{"SKILL.md": "AskUserQuestion\nユーザーに確認する\nユーザーに質問する\nAsk the user first, then ASK THE USER\n"},
			[]wantNotice{{ask, "SKILL.md", 1, "AskUserQuestion"}, {ask, "SKILL.md", 2, "ユーザーに確認"}, {ask, "SKILL.md", 3, "ユーザーに質問"},
				{ask, "SKILL.md", 4, "Ask the user"}, {ask, "SKILL.md", 4, "ASK THE USER"}}},
		{"ask inside a fence is found", map[string]string{"SKILL.md": "```\nAskUserQuestion\n```\n"}, []wantNotice{{ask, "SKILL.md", 2, "AskUserQuestion"}}},
		{"plugin root", map[string]string{"SKILL.md": "x ${CLAUDE_PLUGIN_ROOT}/a.sh\n```\n${CLAUDE_PLUGIN_ROOT}\n```\n"},
			[]wantNotice{{file, "SKILL.md", 1, "${CLAUDE_PLUGIN_ROOT}"}, {file, "SKILL.md", 3, "${CLAUDE_PLUGIN_ROOT}"}}},
		{"uncopied references", map[string]string{"SKILL.md": "[a](/etc/x.md) [b](~/x.md) [c](../out.md) [d](nothing.md#top) `/abs/dir/f` `~/n/f` `../up/f.sh` `sub/missing.md` `./gone.md`\n"},
			[]wantNotice{{file, "SKILL.md", 1, "/etc/x.md"}, {file, "SKILL.md", 1, "~/x.md"}, {file, "SKILL.md", 1, "../out.md"}, {file, "SKILL.md", 1, "nothing.md#top"},
				{file, "SKILL.md", 1, "/abs/dir/f"}, {file, "SKILL.md", 1, "~/n/f"}, {file, "SKILL.md", 1, "../up/f.sh"}, {file, "SKILL.md", 1, "sub/missing.md"}, {file, "SKILL.md", 1, "./gone.md"}}},
		{"references that are found", map[string]string{
			"SKILL.md":        "[a](references/a.md) [b](references/a.md?x=1) `references/a.md` `./references` `references/`\n",
			"references/a.md": "[s](../SKILL.md) [t](b.md) [u](references/b.md) `b.md`\n", "references/b.md": "x\n"}, []wantNotice{}},
		{"reference found from skill root or from the file", map[string]string{"SKILL.md": "x\n", "docs/one.md": "[r](docs/two.md) [s](two.md)\n", "docs/two.md": "y\n"}, []wantNotice{}},
		{"zero: other phrases, urls, anchors, fenced and bare paths", map[string]string{"SKILL.md": strings.Join([]string{
			"利用者に聞く", "[u](https://example.com/a.md) [m](mailto:a@b.c) [h](#top) `https://example.com/a.md`",
			"```", "`../out.md` [x](../out.md) ../out.md", "```",
			"地の文の ../out.md と ~/x/y.md", "`origin/main` `package.json` `a b/c.md` `{x}/y.md`", "",
		}, "\n")}, []wantNotice{}},
		{"reference in a fence is not read, outside is", map[string]string{"SKILL.md": "~~~md\n[x](/etc/a.md)\n~~~\n[y](/etc/b.md)\n````\n```\n`../c.md`\n````\n`../d.md`\n"},
			[]wantNotice{{file, "SKILL.md", 4, "/etc/b.md"}, {file, "SKILL.md", 9, "../d.md"}}},
		{"invocation strings", map[string]string{"SKILL.md": "$ARGUMENTS ${CLAUDE_SKILL_DIR}/x !`git status` !` ` ! `no`\n"},
			[]wantNotice{{inv, "SKILL.md", 1, "$ARGUMENTS"}, {inv, "SKILL.md", 1, "${CLAUDE_SKILL_DIR}"}, {inv, "SKILL.md", 1, "!`git status`"}, {inv, "SKILL.md", 1, "!` `"}}},
		{"frontmatter keys: top level only", map[string]string{"SKILL.md": "---\nname: x\nallowed-tools: Read\nmodel: opus\neffort: high\ncontext: fork\nagent: a\nhooks:\n  model: no\n---\nmodel: body\n"},
			[]wantNotice{{inv, "SKILL.md", 3, "allowed-tools"}, {inv, "SKILL.md", 4, "model"}, {inv, "SKILL.md", 5, "effort"}, {inv, "SKILL.md", 6, "context"}, {inv, "SKILL.md", 7, "agent"}, {inv, "SKILL.md", 8, "hooks"}}},
		{"frontmatter keys only in SKILL.md", map[string]string{"SKILL.md": "x\n", "other.md": "---\nmodel: x\n---\n"}, []wantNotice{}},
		{"sorted by path then line", map[string]string{"z.md": "AskUserQuestion\n", "SKILL.md": "x\n", "a/b.md": "/foo\nAskUserQuestion\n"},
			[]wantNotice{{"calls_other_skill", "a/b.md", 1, "/foo"}, {ask, "a/b.md", 2, "AskUserQuestion"}, {ask, "z.md", 1, "AskUserQuestion"}}},
		{"non-md files are not read", map[string]string{"SKILL.md": "x\n", "run.sh": "/foo AskUserQuestion\n", "n.txt": "$ARGUMENTS\n"}, []wantNotice{}},
		{"non UTF-8 md other than SKILL.md is skipped", map[string]string{"SKILL.md": "x\n", "bad.md": "AskUserQuestion \xff\xfe\n", "ok.md": "AskUserQuestion\n"},
			[]wantNotice{{ask, "ok.md", 1, "AskUserQuestion"}}},
		{"frontmatter keys quoted or spaced", map[string]string{"SKILL.md": "---\n\"model\": opus\nallowed-tools : Read\n---\n"},
			[]wantNotice{{inv, "SKILL.md", 2, "model"}, {inv, "SKILL.md", 3, "allowed-tools"}}},
		{"link targets with spaces and parens", map[string]string{"SKILL.md": "[a](<docs/my guide.md>) [b](docs/guide(v2).md) [c](docs/x.md \"t\")\n", "docs/my guide.md": "x\n", "docs/guide(v2).md": "x\n", "docs/x.md": "x\n"}, []wantNotice{}},
		{"top-level absolute file with extension", map[string]string{"SKILL.md": "`/config.json` `/Usr`\n"}, []wantNotice{{file, "SKILL.md", 1, "/config.json"}}},
		{"CRLF", map[string]string{"SKILL.md": "---\r\nmodel: x\r\n---\r\n[a](nope.md)\r\n"}, []wantNotice{{inv, "SKILL.md", 2, "model"}, {file, "SKILL.md", 4, "nope.md"}}},
	}
	for _, tc := range cases {
		got := gotNotices(detectSkillNotices(noticeSkillFiles(tc.files)))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", tc.name, got, tc.want)
		}
	}
}

// 1 件ごとに種類の案内と、種類・ファイルと行・見つけた文字列を含む message を持つ。
func TestDetectSkillNoticesCarryGuideAndMessage(t *testing.T) { // AC-b8b1e2bd AC-de9fa256 AC-bfa854a3 AC-8fd70f52
	t.Parallel()
	ns := detectSkillNotices(noticeSkillFiles(map[string]string{"SKILL.md": "/foo\nAskUserQuestion\n`../x.md`\n$ARGUMENTS\n"}))
	if len(ns) != 4 {
		t.Fatalf("notices = %+v", ns)
	}
	for i, k := range []string{"ほかのスキルを呼ぶ", "途中で人に質問する", "コピーに含まれないファイル", "スキルとして呼ばれる前提"} {
		n := ns[i]
		if !strings.Contains(n.Message, k) || !strings.Contains(n.Message, fmt.Sprintf("SKILL.md:%d", i+1)) || !strings.Contains(n.Message, n.Match) || n.Guide == "" {
			t.Errorf("notice %d = %+v", i, n)
		}
	}
}

// 4 種類を持つスキルを取り込んでも成功し（終了コード 0・コピーと記録がある）、--json とテキストに同じ知らせと推定の 1 行が出る。
func TestSkillImportBreakageNoticesTextAndJSON(t *testing.T) { // AC-2a929711 AC-b8b1e2bd AC-de9fa256 AC-bfa854a3 AC-8fd70f52 AC-8aacd265
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("mine-json")
	f.folderFlow("mine-text")
	body := map[string]string{
		"SKILL.md":        "---\nname: x\ndescription: d\nmodel: opus\n---\n/other を呼ぶ\n",
		"references/a.md": "AskUserQuestion\n`../outside.md`\n",
	}
	srcJSON := writeSkillTree(t, filepath.Join(f.root, "j", "x"), body)
	srcText := writeSkillTree(t, filepath.Join(f.root, "t", "x"), body)

	doc := f.mustImport(f.root, "mine-json", srcJSON, "")
	if len(doc.Notices) != 4 {
		t.Fatalf("notices = %+v", doc.Notices)
	}
	got := gotNotices(doc.Notices)
	want := []wantNotice{
		{noticeCallsOtherSkill, "SKILL.md", 6, "/other"}, {noticeAssumesInvocation, "SKILL.md", 4, "model"},
		{noticeAsksUser, "references/a.md", 1, "AskUserQuestion"}, {noticeUsesUncopiedFile, "references/a.md", 2, "../outside.md"},
	}
	// ファイルはパスの昇順（SKILL.md が references/a.md より前）、同じファイルの中は行の順。
	want = []wantNotice{want[1], want[0], want[2], want[3]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("notices\n got  %+v\n want %+v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "x", "SKILL.md")); err != nil {
		t.Errorf("not imported: %v", err)
	}
	if rec, _ := flowJSONDoc(t, dir); rec.Skills["x"].Source == "" {
		t.Errorf("record missing: %+v", rec.Skills)
	}
	estimates := 0
	for _, c := range doc.Cautions {
		if strings.Contains(c, "推定") {
			estimates++
		}
	}
	if estimates != 1 {
		t.Errorf("cautions = %q", doc.Cautions)
	}

	text, _, code := f.importWith(f.root, SkillImportOptions{Flow: "mine-text", Dir: srcText})
	if code != ExitOK {
		t.Fatalf("text import exit %d", code)
	}
	for _, n := range doc.Notices {
		for _, s := range []string{n.Kind, n.Message, n.Guide} {
			if !strings.Contains(text, s) {
				t.Errorf("text lacks %q:\n%s", s, text)
			}
		}
	}
	for _, c := range doc.Cautions {
		if !strings.Contains(text, c) {
			t.Errorf("text lacks caution %q", c)
		}
	}
}

// 表に無い書き方だけのスキルは、知らせなしで取り込まれ、推定の 1 行も出ない。
func TestSkillImportWithoutBreakageHasNoNotice(t *testing.T) { // AC-56f03e36
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("mine")
	src := writeSkillTree(t, filepath.Join(f.root, "src", "plain"), map[string]string{
		"SKILL.md": "---\nname: plain\n---\n利用者に聞く。https://example.com/a.md [h](#x) `origin/main` `package.json` references/steps.md\n```\n`../o.md`\n```\n",
	})
	doc := f.mustImport(f.root, "mine", src, "")
	if len(doc.Notices) != 0 {
		t.Errorf("notices = %+v", doc.Notices)
	}
	for _, c := range doc.Cautions {
		if strings.Contains(c, "推定") {
			t.Errorf("cautions = %q", doc.Cautions)
		}
	}
}

// flow check: 使うスキルと使わないスキルに同じ書き方を置くと、使う分だけが 1 回ずつ出る。ok・終了コードは変わらず、場所はフローのフォルダーの元のファイル。
func TestCheckSkillNoticesOnlyForUsedSkills(t *testing.T) { // AC-68884fde AC-cf9f9084 AC-e92ac43f
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("withskills", "    skills: [used]\n")
	// 同じスキルを 2 つのステップが指しても 1 回だけ。
	yaml := filepath.Join(dir, "flow.yaml")
	writeFile(t, yaml, strings.Replace(readText(t, yaml), "    prompt: prompts/sync-resolve.md\n", "    prompt: prompts/sync-resolve.md\n    skills: [used]\n", 1), 0o644)
	same := map[string]string{"SKILL.md": "x\n/other\n", "references/r.md": "AskUserQuestion\n"}
	putSkill(t, dir, "used", same)
	putSkill(t, dir, "unused", same)

	before := f.checkName("withskills")
	if !before.OK {
		t.Fatalf("problems = %+v", before.Problems)
	}
	var files []string
	for _, n := range before.Notices {
		if n.Line == 0 || !strings.Contains(n.Message, "推定") {
			t.Errorf("notice = %+v", n)
		}
		files = append(files, fmt.Sprintf("%s:%d", n.File, n.Line))
	}
	wantFiles := []string{filepath.Join(dir, "skills", "used", "SKILL.md") + ":2", filepath.Join(dir, "skills", "used", "references", "r.md") + ":1"}
	// スキルのファイルはパスの昇順（SKILL.md より references/ が後ろの並びでなく、"SKILL.md" < "references/r.md"）。
	if !reflect.DeepEqual(files, wantFiles) {
		t.Errorf("notice places = %v, want %v", files, wantFiles)
	}
	code, doc := f.checkJSON("withskills")
	if code != ExitOK || !doc.Definitions[0].OK || len(doc.Definitions[0].Problems) != 0 {
		t.Errorf("exit %d ok %v problems %+v", code, doc.Definitions[0].OK, doc.Definitions[0].Problems)
	}
	// 知らせはハッシュを変えない（スキルの中身は同じ）。使わないスキルの中身を変えても知らせは増えない。
	putSkill(t, dir, "unused", map[string]string{"SKILL.md": "AskUserQuestion\n$ARGUMENTS\n"})
	after := f.checkName("withskills")
	if len(after.Notices) != len(before.Notices) || after.SHA256 != before.SHA256 {
		t.Errorf("notices %d -> %d, sha %s -> %s", len(before.Notices), len(after.Notices), before.SHA256, after.SHA256)
	}
}

// スキルを使わない定義と、知らせが出ないスキルを使う定義は、notices が空のまま。
func TestCheckSkillNoticesEmptyWhenNothingToReport(t *testing.T) { // AC-cf9f9084
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.skillFlow("clean", "    skills: [used]\n")
	dir := filepath.Join(FlowsDir(f.ws), "clean")
	putSkill(t, dir, "used", goodSkill())
	putSkill(t, dir, "unused", map[string]string{"SKILL.md": "/other\n"})
	if d := f.checkName("clean"); !d.OK || len(d.Notices) != 0 {
		t.Errorf("ok %v notices %+v problems %+v", d.OK, d.Notices, d.Problems)
	}
}
