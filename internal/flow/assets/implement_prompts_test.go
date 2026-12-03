package assets_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

func embeddedPrompt(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, path.Join("workflows/prompts", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

// 実装と直しの指示文（簡略・標準。Codex 用を除く）は、品質の検査を /quality-check で通し、ゲートのコマンドを直に実行して代えないことを求める。
func TestImplementPromptsRequireQualityCheckSkill(t *testing.T) {
	for _, name := range []string{"ticket-implement.md", "ticket-light-implement.md",
		"ticket-fix.md", "ticket-self-review-fix.md", "ticket-light-fix.md", "ticket-light-self-review-fix.md"} {
		s := embeddedPrompt(t, name)
		if !strings.Contains(s, "/quality-check") {
			t.Errorf("%s does not require /quality-check", name)
		}
		if !strings.Contains(s, "直に実行して代えない") {
			t.Errorf("%s does not forbid running gate commands directly instead of /quality-check", name)
		}
	}
}

var fixedTmpPath = regexp.MustCompile(`/tmp/[A-Za-z0-9_.-]+`)

// 実装系の指示文は、一時のファイルを実行ごとの mktemp -d のディレクトリ（TMPDIR を尊重）に置くよう決め、
// 固定の /tmp 直下の名前を使う指示を含まない（並列の実行が結果を取り違えない）。
func TestImplementPromptsUseRunScopedTempDir(t *testing.T) {
	names := []string{"ticket-implement.md", "ticket-light-implement.md", "codex-ticket-implement.md", "codex-ticket-light-implement.md"}
	for _, name := range names {
		s := embeddedPrompt(t, name)
		if !strings.Contains(s, `mktemp -d "${TMPDIR:-/tmp}/`) {
			t.Errorf("%s does not direct a per-run mktemp -d directory honoring TMPDIR", name)
		}
		// 固定名は禁止の文の中の例（`/tmp/codex-out.json` のような固定の名前）としてだけ現れてよい。
		// その文を除いた残りに /tmp 直下の固定の名前があってはならない。
		rest := strings.ReplaceAll(s, "`/tmp/codex-out.json` のような固定の名前", "")
		for _, m := range fixedTmpPath.FindAllString(rest, -1) {
			t.Errorf("%s contains a fixed /tmp path %q", name, m)
		}
	}
	// レビューのステップの Codex の結果の置き場も、固定の名前を使わず今回専用のディレクトリにする。
	rv := embeddedPrompt(t, "ticket-self-review.md")
	if !strings.Contains(rv, `mktemp -d "${TMPDIR:-/tmp}/codex-review-result.XXXXXX"`) {
		t.Errorf("ticket-self-review.md does not direct a per-run result directory")
	}
	for _, bad := range []string{"/tmp/codex-out.json", "/tmp/codex-err.txt", "/tmp/codex-rc.txt", "/tmp/ctxpath.txt"} {
		if strings.Contains(rv, bad) {
			t.Errorf("ticket-self-review.md uses fixed path %s", bad)
		}
	}
}

// 指示文の mktemp の形を同じ TMPDIR で 2 回実行すると、互いに別の、TMPDIR の下のディレクトリになる
// （並列の実行が置き場を共有しない）。
func TestImplementPromptTempDirCommandIsRunScoped(t *testing.T) {
	s := embeddedPrompt(t, "ticket-implement.md")
	m := regexp.MustCompile("`(mktemp -d \"\\$\\{TMPDIR:-/tmp\\}/[^`]+)`").FindStringSubmatch(s)
	if m == nil {
		t.Fatal("no mktemp -d command in ticket-implement.md")
	}
	tmp := t.TempDir()
	run := func() string {
		out, err := exec.Command("bash", "-c", m[1]).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	t.Setenv("TMPDIR", tmp)
	a, b := run(), run()
	if a == b {
		t.Fatalf("two runs share a directory: %s", a)
	}
	for _, d := range []string{a, b} {
		if filepath.Dir(d) != filepath.Clean(tmp) {
			t.Errorf("%s is not under TMPDIR %s", d, tmp)
		}
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			t.Errorf("%s is not a directory", d)
		}
	}
}
