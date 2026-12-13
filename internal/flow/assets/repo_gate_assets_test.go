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
// 値は S6 の前（統合先の先頭 c163f832）の SHA256SUMS の値。
func TestSHA256SumsRowsOfWhatS6DoesNotChangeAreAsBefore(t *testing.T) {
	before := map[string]string{
		"workflows/ticket.yaml":                           "4749f034cbae70d377067d4ad18dca4933d85ed293889414b9c8758a1d47d2da",
		"workflows/ticket-light.yaml":                     "07e46c29cb5cd4aa81cc0cfecbb9c216904615958a96f61721dabc74d7d1b0b7",
		"workflows/ticket-codex.yaml":                     "2800d1150d4da8f1a1dbb7bb86e590e41b15a18988d00032e338c7a242a93813",
		"workflows/ticket-codex-claude-review.yaml":       "999d3a41ba4d44aafd1f802941dd89afdc32f7075a8151fdb77a264f0f5d0176",
		"workflows/ticket-light-codex.yaml":               "8a90741ecf91a95d8846ad5eb800765610865d3fd31bdc765042c6a4b0029f10",
		"workflows/ticket-light-codex-claude-review.yaml": "3bfda38e5e8e8f65edf09cb84eb752a8e92ffc94e61e207171418d13a0e89189",
		"workflows/reflect.yaml":                          "f76581a6de212327c63db91750cfe0056de6f4e177f96051ef8e361b6b71722e",
		"workflows/reflect-codex.yaml":                    "12b96221522a1c737f230c2d948bb074ea25a0f43231b36b8dcba49e2256e393",
		"workflows/scripts/quality-gate.sh":               "cde60f28cb4264f3384a4c49da3fe773666f3427739317a78658f1977fcb8aa6",
		"workflows/scripts/ci-wait-pr.sh":                 "d3da0ac3b6a4c3a98a8e4367e6047853b8c2df08f0d40b1398306044402fa309",
		"workflows/scripts/promotion-gate.sh":             "89d52808ed3bd97961217e5478d2441185c78ad92e12d59343b5f02751bedb32",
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
