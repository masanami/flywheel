package flow

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// workspaceContentSHA は、ワークスペースの定義 name の版のハッシュ（実行が読む写しから作ったもの）。
func (f *fixture) workspaceContentSHA(name string) string {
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
	def, err := loadWorkspaceDefinition(f.ws, name, layout.WorkflowDir, plugin.ScriptsDir, filepath.Join(f.ws, ".flywheel", "flow"))
	if err != nil || !def.ok() {
		f.t.Fatalf("load %s: %v %+v", name, err, def)
	}
	defer def.cleanup()
	return def.ContentSHA256
}

func systemAgentFile(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/agents/"+name+".md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// AC-d6cacd79: 新しい名前に agents は使えない（prompts・schemas・scripts と同じ）。何も作らずに失敗する。
func TestFlowCopyRefusesAgentsAsTheNewName(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	before := f.flowsSnapshot()
	name := "agents"
	out, errOut, code := f.copyWith(CopyOptions{Source: "hello", Name: &name})
	if code == ExitOK || out != "" || errOut == "" {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "--name:") || !strings.Contains(errOut, "別の意味を持つ") {
		t.Errorf("stderr does not say that agents is reserved: %q", errOut)
	}
	f.assertNothingCopied(before)
}

// @名前 の定義（共有に置いたもの・システムへ落ちたもの）が、agents/ と origin/ の agents/ へバイト単位で同じに写る。
// 定義の無い @名前 は写らず、複製は失敗にならない。複製の定義を書き換えると content_sha256 が変わる。
// AC-2af1e82f
func TestFlowCopyCopiesTheMentionedAgentDefinitions(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), mentionPrompt, 0o644)
	shared := "---\nname: code-reviewer\ndescription: ws reviewer\n---\r\nWS-BODY（末尾の改行なし）"
	writeFile(t, filepath.Join(FlowsDir(f.ws), "agents", "code-reviewer.md"), shared, 0o644)
	// 共有に置いていても、どのステップも指さない定義は写らない。
	writeFile(t, filepath.Join(FlowsDir(f.ws), "agents", "unused.md"), agentDef("unused", "u", "x\n"), 0o644)

	dir := f.copyFlow("hello", "")
	want := map[string]string{
		"code-reviewer.md":   shared,
		"design-reviewer.md": systemAgentFile(t, "design-reviewer"),
	}
	if got := filesUnder(t, filepath.Join(dir, "agents")); !reflect.DeepEqual(got, want) {
		t.Errorf("agents/ = %v\nwant %v", keysOfStrings(got), keysOfStrings(want))
	}
	if got := filesUnder(t, filepath.Join(dir, "origin", "agents")); !reflect.DeepEqual(got, want) {
		t.Errorf("origin/agents/ = %v\nwant %v", keysOfStrings(got), keysOfStrings(want))
	}
	if d := f.checkName("hello-copy"); !d.OK {
		t.Errorf("flow check: %+v", d.Problems)
	}

	before := f.workspaceContentSHA("hello-copy")
	writeFile(t, filepath.Join(dir, "agents", "code-reviewer.md"), agentDef("code-reviewer", "edited", "EDITED\n"), 0o644)
	if after := f.workspaceContentSHA("hello-copy"); after == before {
		t.Error("content_sha256 did not change when the copied definition was edited")
	}
}

// AC-5c6ae8d5: @名前 と agent: が同じ名前を指すとき、agents/<名前>.md には元が @名前 で実行に使う定義が写る。
func TestFlowCopyPutsTheMentionedDefinitionOverThePluginOneOfTheSameName(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.agentFlow() // greet が agent: claude-harness:feature-implementer
	writeFile(t, filepath.Join(f.plugin, "agents", "feature-implementer.md"), agentDef("feature-implementer", "plugin", "PLUGIN\n"), 0o644)
	writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), "@feature-implementer を呼ぶ。\n", 0o644)
	ws := agentDef("feature-implementer", "workspace", "WORKSPACE\n")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "agents", "feature-implementer.md"), ws, 0o644)

	dir := f.copyFlow("agentic", "")
	want := map[string]string{"feature-implementer.md": ws}
	if got := filesUnder(t, filepath.Join(dir, "agents")); !reflect.DeepEqual(got, want) {
		t.Errorf("agents/ = %v", got)
	}
	if got := filesUnder(t, filepath.Join(dir, "origin", "agents")); !reflect.DeepEqual(got, want) {
		t.Errorf("origin/agents/ = %v", got)
	}
}

// AC-66ed0c52: システムの定義へ落ちた @名前 の content_sha256 は、同じ中身を共有の agents/ に置いたときと同じ。
func TestContentHashOfAFallenBackAgentEqualsTheSharedOneOfTheSameContent(t *testing.T) {
	setup := func() *fixture {
		f := newFixture(t, "5.3.0")
		f.placeFlow("hello", "hello")
		writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), "@design-reviewer を呼ぶ。\n", 0o644)
		return f
	}
	fallen := setup()
	shared := setup()
	writeFile(t, filepath.Join(FlowsDir(shared.ws), "agents", "design-reviewer.md"), systemAgentFile(t, "design-reviewer"), 0o644)

	a, b := fallen.workspaceContentSHA("hello"), shared.workspaceContentSHA("hello")
	if a != b {
		t.Errorf("content_sha256: fallen back %s, shared %s", a, b)
	}
	// 定義が材料に入っている: 指示文は同じで、共有の定義の中身だけが違うフローは別の値になる。
	other := setup()
	writeFile(t, filepath.Join(FlowsDir(other.ws), "agents", "design-reviewer.md"), agentDef("design-reviewer", "d", "OTHER\n"), 0o644)
	if c := other.workspaceContentSHA("hello"); c == a {
		t.Error("the agent definition is not part of content_sha256")
	}
	// 共有の定義を書き換えると変わる。
	writeFile(t, filepath.Join(FlowsDir(shared.ws), "agents", "design-reviewer.md"), agentDef("design-reviewer", "d", "CHANGED\n"), 0o644)
	if c := shared.workspaceContentSHA("hello"); c == b {
		t.Error("content_sha256 did not change when the shared definition changed")
	}
}

// AC-2235ea7c: @名前 を持たないシステムの定義の content_sha256 は、この変更の前と同じ値。
// 値は、定義が指す資材（スクリプトを含む）が変わると変わる。flywheel#1974 で、6 本が共有する scripts/linux-ci.sh に任意の引数 --always を
// 足したので、その時点の値へ置き換えた（6 本の定義・指示文は変えていない。--always を渡すのは ticket-light-v2 だけ）。
// #2083 で同じ 6 本が参照する共通の競合解消の指示文を変更したため、再計算した。
// resume-after-promotion-stop S1 で、6 本が共有する取り込みの衝突の指示文（prompts/sync-resolve.md）に、オーナーの回答（with.owner_note。渡っているときだけ）の節を足したため、再計算した（6 本の定義は変えていない。回答が渡らなければ振る舞いは変わらない）。
// ci-wait-once-before-main（S1）で、scripts/linux-ci.sh に任意の引数 --branch を足したため（6 本の定義・指示文は変えていない。渡さない呼び出しの結果は変わらない）、再計算した。
func TestContentHashOfDefinitionsWithoutMentionsIsUnchanged(t *testing.T) {
	want := map[string]string{
		"ticket":                           "a423dde998ff757a0a9f5fe5111393da1c76de9b4c851df934ae3a5454e0b086",
		"ticket-light":                     "4dc796670e351ac93593bc3d7f7041a6861601ff13349a02c0bd7ae82ba74cf6",
		"ticket-codex":                     "20f64c40f1700871eec0ad7ffd2efdae07c9ad99b22d92a0c1b31c6f49b04e1c",
		"ticket-codex-claude-review":       "3b0721835a76cc0553e3777dcfc0c7e7f0f8ae6f5727d7482ee3f5fe8967bcb7",
		"ticket-light-codex":               "e9abee70acf42362cf8291fd27fa92c3b0bfde0899accabce4940c49fd7413e2",
		"ticket-light-codex-claude-review": "f22645620bd6545363966b8b586268836e4099069d5636fbdfac1bc72f386ebc",
	}
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	env = env.withDefaults()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, sha := range want {
		d := loadBuiltinDefinition(name, layout.WorkflowDir, plugin.ScriptsDir)
		if !d.ok() || d.ContentSHA256 != sha {
			t.Errorf("%s: content_sha256 = %s (problems %v), want %s", name, d.ContentSHA256, d.Problems, sha)
		}
	}
}

// @名前 と agent: が同じ名前を指し、@名前 の定義がどこにも無いとき、agent: の控え（プラグインの定義）は agents/ に残らない。
// AC-2af1e82f
func TestFlowCopyDoesNotLeaveThePluginCopyWhenTheMentionedDefinitionIsMissing(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.agentFlow()
	writeFile(t, filepath.Join(f.plugin, "agents", "feature-implementer.md"), agentDef("feature-implementer", "plugin", "PLUGIN\n"), 0o644)
	writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), "@feature-implementer を呼ぶ。\n", 0o644)

	dir := f.copyFlow("agentic", "")
	for _, d := range []string{"agents", "origin/agents"} {
		if got := filesUnder(t, filepath.Join(dir, filepath.FromSlash(d))); len(got) != 0 {
			t.Errorf("%s/ = %v, want empty", d, keysOfStrings(got))
		}
	}
}
