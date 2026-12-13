package flow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// flywheel flow check の @名前 の確かめ（知らせ notices と、定義の中身の誤り）。

const goodAgent = "---\nname: %s\ndescription: テスト用の役\n---\n本文\n"

func agentSrc(name string) string { return strings.Replace(goodAgent, "%s", name, 1) }

// mentionFlow はフォルダーの形の定義を置き、hello.md の指示文を body にする。agents は <フロー>/agents/<名前>.md の中身。
func (f *fixture) mentionFlow(name, body string, agents map[string]string) (dir string) {
	f.t.Helper()
	dir = f.folderFlow(name)
	writeFile(f.t, filepath.Join(dir, "prompts", "hello.md"), body, 0o644)
	for n, src := range agents {
		writeFile(f.t, filepath.Join(dir, "agents", n+".md"), src, 0o644)
	}
	return dir
}

func hasNotice(d checkDefinition, file string, line int, msgs ...string) bool {
	for _, n := range d.Notices {
		if n.File != file || (line != 0 && n.Line != line) {
			continue
		}
		all := true
		for _, m := range msgs {
			all = all && strings.Contains(n.Message, m)
		}
		if all {
			return true
		}
	}
	return false
}

// notices は出力に必ず配列で出る（知らせが無ければ空の配列）。
func TestCheckJSONHasNoticesArrayPerDefinition(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.mentionFlow("plain", "no mention\n", nil)
	env, out, _ := f.env()
	if code := Check(env, CheckOptions{Names: []string{"plain"}, JSON: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if !strings.Contains(out.String(), `"notices": []`) {
		t.Errorf("output has no empty notices array:\n%s", out)
	}
	d := f.checkName("plain")
	if !d.OK || d.Notices == nil || len(d.Notices) != 0 {
		t.Errorf("ok=%v notices=%#v", d.OK, d.Notices)
	}
}

// 定義の無い @名前 は知らせ（名前と、指示文のファイル・行）。ok は真で終了コードは 0。
func TestCheckMissingAgentIsNoticeNotProblem(t *testing.T) {
	f := newFixture(t, "5.3.0")
	dir := f.mentionFlow("missing", "first line\n\nsee @nobody here\n", nil)
	code, doc := f.checkJSON("missing")
	d := doc.Definitions[0]
	if code != ExitOK || !d.OK || len(d.Problems) != 0 {
		t.Fatalf("exit %d ok %v problems %+v", code, d.OK, d.Problems)
	}
	if !hasNotice(d, filepath.Join(dir, "prompts", "hello.md"), 3, "@nobody") {
		t.Errorf("notices = %+v", d.Notices)
	}
	env, out, _ := f.env()
	Check(env, CheckOptions{Names: []string{"missing"}})
	if !strings.Contains(out.String(), "知らせ") || !strings.Contains(out.String(), "@nobody") {
		t.Errorf("text output has no notice section:\n%s", out)
	}
}

// フォルダーの形は <フロー>/agents/ だけを見る。システムに同じ名前（code-reviewer）があっても知らせになる。
func TestCheckFolderLayoutDoesNotFallBackToSystemAgents(t *testing.T) {
	f := newFixture(t, "5.3.0")
	dir := f.mentionFlow("folderonly", "ask @code-reviewer\n", nil)
	d := f.checkName("folderonly")
	if !d.OK || !hasNotice(d, filepath.Join(dir, "prompts", "hello.md"), 1, "@code-reviewer") {
		t.Errorf("ok %v notices %+v problems %+v", d.OK, d.Notices, d.Problems)
	}
}

// 定義があれば知らせは出ない。
func TestCheckPresentAgentHasNoNotice(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.mentionFlow("present", "ask @helper\n", map[string]string{"helper": agentSrc("helper")})
	d := f.checkName("present")
	if !d.OK || len(d.Notices) != 0 || len(d.Problems) != 0 {
		t.Errorf("ok %v notices %+v problems %+v", d.OK, d.Notices, d.Problems)
	}
}

// 定義の中身の誤り（6 つ）は誤り（problems）になり、ok は偽で終了コードは 0 でない。
func TestCheckBrokenAgentDefinitionsAreProblems(t *testing.T) {
	cases := map[string]struct {
		src  func(dir string) string // 定義を置く（シンボリックリンク・ディレクトリは自分で作る）
		want string
	}{
		"yaml":      {func(string) string { return "---\nname: [\n---\n" }, "YAML"},
		"name":      {func(string) string { return "---\nname: other\ndescription: d\n---\n" }, "name"},
		"nodesc":    {func(string) string { return "---\nname: nodesc\n---\n" }, "description"},
		"emptydesc": {func(string) string { return "---\nname: emptydesc\ndescription: \"\"\n---\n" }, "description"},
		"symlink":   {func(string) string { return "" }, "シンボリックリンク"},
		"directory": {func(string) string { return "" }, "通常のファイルでない"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.mentionFlow("broken-"+name, "ask @"+name+"\n", nil)
			p := filepath.Join(dir, "agents", name+".md")
			switch name {
			case "symlink":
				target := filepath.Join(t.TempDir(), "t.md")
				writeFile(t, target, agentSrc(name), 0o644)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.MkdirAll(p, 0o755); err != nil {
					t.Fatal(err)
				}
			default:
				writeFile(t, p, tc.src(dir), 0o644)
			}
			code, doc := f.checkJSON("broken-" + name)
			d := doc.Definitions[0]
			if code != ExitFailed || d.OK || !hasProblem(d, p, tc.want) {
				t.Errorf("exit %d ok %v problems %+v", code, d.OK, d.Problems)
			}
		})
	}
}

// 1 つのステップの --agents の値が 131072 バイト以上になる定義は誤り。未満なら通る。
func TestCheckAgentsValueTooLongIsProblem(t *testing.T) {
	f := newFixture(t, "5.3.0")
	big := func(n int) string {
		return "---\nname: big\ndescription: d\n---\n" + strings.Repeat("a", n)
	}
	dir := f.mentionFlow("toolong", "ask @big\n", map[string]string{"big": big(workflow.AgentsArgMaxLen)})
	code, doc := f.checkJSON("toolong")
	d := doc.Definitions[0]
	if code != ExitFailed || d.OK || !hasProblem(d, filepath.Join(dir, "prompts", "hello.md"), "131072") {
		t.Fatalf("exit %d ok %v problems %+v", code, d.OK, d.Problems)
	}
	writeFile(t, filepath.Join(dir, "agents", "big.md"), big(1000), 0o644)
	if d := f.checkName("toolong"); !d.OK {
		t.Errorf("short definition: %+v", d.Problems)
	}
}

// 渡さない鍵（skills）は知らせ（鍵の名前と定義の名前）。ok は真で終了コードは 0。
func TestCheckUnusedFrontmatterKeyIsNotice(t *testing.T) {
	f := newFixture(t, "5.3.0")
	src := "---\nname: skilled\ndescription: d\nskills: [x]\n---\n本文\n"
	dir := f.mentionFlow("unused", "ask @skilled\n", map[string]string{"skilled": src})
	code, doc := f.checkJSON("unused")
	d := doc.Definitions[0]
	if code != ExitOK || !d.OK || !hasNotice(d, filepath.Join(dir, "agents", "skilled.md"), 0, "skills", "skilled") {
		t.Errorf("exit %d ok %v notices %+v problems %+v", code, d.OK, d.Notices, d.Problems)
	}
}

// 誤りと知らせが両方ある定義は両方載せ、ok は誤りで決まる。
func TestCheckProblemAndNoticeTogether(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.mentionFlow("both", "@ghost and @nodesc\n", map[string]string{"nodesc": "---\nname: nodesc\n---\n"})
	code, doc := f.checkJSON("both")
	d := doc.Definitions[0]
	if code != ExitFailed || d.OK || len(d.Problems) == 0 || len(d.Notices) == 0 {
		t.Errorf("exit %d ok %v problems %+v notices %+v", code, d.OK, d.Problems, d.Notices)
	}
}

// Codex を主体にするステップの指示文の @名前 には、知らせを出さない。
func TestCheckCodexStepMentionsGiveNoNotice(t *testing.T) {
	f := newFixture(t, "5.3.0")
	dir := f.mentionFlow("codexstep", "ask @ghost\n", nil)
	y := filepath.Join(dir, "flow.yaml")
	b, err := os.ReadFile(y)
	if err != nil {
		t.Fatal(err)
	}
	// hello.md を指すステップを Codex にする。
	s := strings.Replace(string(b), "prompt: prompts/hello.md\n", "prompt: prompts/hello.md\n    engine: codex\n", 1)
	if s == string(b) {
		t.Skip("fixture shape changed")
	}
	writeFile(t, y, s, 0o644)
	d := f.checkName("codexstep")
	if !d.OK || len(d.Notices) != 0 {
		t.Errorf("ok %v problems %+v notices %+v", d.OK, d.Problems, d.Notices)
	}
}

// システムのフロー（派生・Codex 版を含む）は検査を通り、notices は空。
func TestCheckSystemFlowsPassWithNoNotices(t *testing.T) {
	f := newFixture(t, "5.3.0")
	for _, name := range embeddedNames() {
		d := f.checkName(name)
		if !d.OK || len(d.Notices) != 0 {
			t.Errorf("%s: ok %v problems %+v notices %+v", name, d.OK, d.Problems, d.Notices)
		}
	}
}
