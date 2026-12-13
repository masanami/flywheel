package assets_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// ticket-v2 の品質ゲート・CI 待ちをプラグインに頼らない形にした（S6）資材の置き場と、変えないものの確かめ。

// AC-2a5631c4・AC-06e00f6e: プラグインからの写し（実行器・実行系の許可の一覧・CI 待ち・CI の運用の宣言の読み手と、それらが読む隣のファイル）は
// システムの資材の scripts/lib/ の下にあり、scripts/ の直下には無い。新しいスクリプト repo-quality-gate・pr-ci-wait は scripts/ の直下にある。
func TestPluginCopiesAreUnderScriptsLibAndNotDirectlyUnderScripts(t *testing.T) {
	for _, name := range []string{"quality-check-runner.sh", "command-allowlist.sh", "ci-wait.sh", "ci-trigger.sh", "command-spec.sh", "harness-common.sh"} {
		if _, err := fs.Stat(assets.FS, "workflows/scripts/lib/"+name); err != nil {
			t.Errorf("workflows/scripts/lib/%s is not embedded: %v", name, err)
		}
		if _, err := fs.Stat(assets.FS, "workflows/scripts/"+name); err == nil {
			t.Errorf("workflows/scripts/%s must not exist (the copies live under scripts/lib/)", name)
		}
		if !strings.Contains(string(assets.Sums()), "  workflows/scripts/lib/"+name+"\n") {
			t.Errorf("SHA256SUMS has no line for workflows/scripts/lib/%s", name)
		}
	}
	for _, name := range []string{"repo-quality-gate.sh", "pr-ci-wait.sh"} {
		if _, err := fs.Stat(assets.FS, "workflows/scripts/"+name); err != nil {
			t.Errorf("workflows/scripts/%s is not embedded: %v", name, err)
		}
		if !strings.Contains(string(assets.Sums()), "  workflows/scripts/"+name+"\n") {
			t.Errorf("SHA256SUMS has no line for workflows/scripts/%s", name)
		}
	}
}

// AC-4d1119ec・AC-a87b1496: 過去の標準（ticket・ticket-light とその派生）と reflect の定義、既存のスクリプト（quality-gate.sh・ci-wait-pr.sh・
// promotion-gate.sh・workspace-quality-gate.sh・lib/declarations.sh）と E2E の指示文（prompts/ticket-e2e.md）の SHA256SUMS の行は、S6 の前と同じ。
// 値は、S6 の変更を含まない main（4ed29932）の SHA256SUMS の値。S6 を作っている間に main の側で変わった定義（ticket 系と reflect 系の 8 本。
// 取り込みの後の CI の起動 land-ci ほか）は、main の値に合わせる（S6 の差分がこれらを変えていないことの確かめ）。
func TestSHA256SumsRowsOfWhatS6DoesNotChangeAreAsBefore(t *testing.T) {
	before := map[string]string{
		"workflows/ticket.yaml":                           "1eeb45e5dc9182c267624ee28c58e8a49ad9548b8f204384ec30ffdb7f061f7d",
		"workflows/ticket-light.yaml":                     "d7a6631a1cf665522141300eecc17f67ff972decd82af3c29727f2c4c146f596",
		"workflows/ticket-codex.yaml":                     "cedcaaa3ebda99f7c49a9bd2e1e12e5e3ad2a86a4d07c588262cded26544e699",
		"workflows/ticket-codex-claude-review.yaml":       "1ebca0369f42035c0af6ea5efb6afd6b513d4fde378fcd5b829402f288f9483b",
		"workflows/ticket-light-codex.yaml":               "34163262b3b3fa1ff96c68921e847b2c5a0a6bb2f8785b0ec80f9e8947735d35",
		"workflows/ticket-light-codex-claude-review.yaml": "efd604f5201e021c75d8a6036bb4a0a4ae091d0758539e7ffbdc92ee394df9c2",
		"workflows/reflect.yaml":                          "8e332bd32d898e8155adefdc01ff86921211adee0de62f8fcc5fe76d03b492f8",
		"workflows/reflect-codex.yaml":                    "50ffeeb60e41129bde1e78f8c484b2b834f1e6171303e542601a8e8e0fcaca28",
		"workflows/scripts/quality-gate.sh":               "cde60f28cb4264f3384a4c49da3fe773666f3427739317a78658f1977fcb8aa6",
		"workflows/scripts/ci-wait-pr.sh":                 "d3da0ac3b6a4c3a98a8e4367e6047853b8c2df08f0d40b1398306044402fa309",
		"workflows/scripts/promotion-gate.sh":             "39ea3e2cdb21fb2d2ab118204fd13ea8bb0b45d9bfd1a8c5cbd7dc12e821a0c4",
		"workflows/scripts/workspace-quality-gate.sh":     "f3c29a89b7562711c2952f7b0d0f45946cc5b9175df94ee8eb7caeb99142cf6a",
		"workflows/scripts/lib/declarations.sh":           "c37d2b9c97a7e8d70b52333e59e46c96922b86db2907c3d9dcac9c13a013b1d8",
		"workflows/prompts/ticket-e2e.md":                 "c752d58b55b1f79e256a9f00a651ea6a9bc607baa997e6686a52c8ad9dd4ffc5",
	}
	sums := string(assets.Sums())
	for name, want := range before {
		if !strings.Contains(sums, want+"  "+name+"\n") {
			t.Errorf("SHA256SUMS does not list %s with %s (it must be as before S6)", name, want)
		}
	}
}
