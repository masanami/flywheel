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
// ただし ticket 系 6 本（ticket・ticket-light・ticket-codex・ticket-codex-claude-review・ticket-light-codex・ticket-light-codex-claude-review）は、
// 保留への回答の添え書きを fix へ渡す変更（fix の note）で変えたので、その後の値。
func TestSHA256SumsRowsOfWhatS6DoesNotChangeAreAsBefore(t *testing.T) {
	before := map[string]string{
		"workflows/ticket.yaml":                           "5d5ddde988e4bbc8bf05555c41a04ebb1db130fc956c1e0320511980f797e5f5",
		"workflows/ticket-light.yaml":                     "aaade7ec78202224a16f9bc5e1e492143504e60e559ae59f99e919b7aeb7c025",
		"workflows/ticket-codex.yaml":                     "95dea21ed6b00bdf1a945d030a58c6ae9c78a01f90614f57a56b60c9410f3aa6",
		"workflows/ticket-codex-claude-review.yaml":       "eb09dd1fd4c77afe496551d1e278ec2c524ab34570bb21389a7b78857d9d7841",
		"workflows/ticket-light-codex.yaml":               "c55c01eb80b5c9bd64513066c9c6e9ddd38a2a1ae78f4b4abfe7763d53c14c68",
		"workflows/ticket-light-codex-claude-review.yaml": "5ba151cc9981d1f937ca8b3edaf41d49233653dca19a53f5fc1f5498c30686e3",
		"workflows/reflect.yaml":                          "8c49de33b8787ae985ceb16a2d9d9d63186a42969af3081ce48aa5e4ee5e6ffe",
		"workflows/reflect-codex.yaml":                    "dea7f1a436b079d42f1fae8e77b4b4b33337509ddbba7c2164c96a6ba76deb18",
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
