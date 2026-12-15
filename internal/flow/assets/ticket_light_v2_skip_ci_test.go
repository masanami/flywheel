package assets_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"gopkg.in/yaml.v3"
)

// flywheel#2010（skip_ci_on_push）の範囲は ticket-light-v2 だけ。ほかのフローの定義と、コミット・取り込みの衝突を解く指示文は変えない。
// 値は、impl 系の 5 つの逸脱のゲートに delegate_inputs を足した（C-162 S1）後の SHA256SUMS の値（ticket-light-v2.yaml だけが skip_ci の区切りで変わる）。
func TestSkipCIOnPushLeavesTheOtherFlowDefinitionsAndPromptsUnchanged(t *testing.T) {
	for name, want := range map[string]string{
		"impl-codex.yaml":             "63bf971fd29ede7e237f40203330a029484e4ad8f5b754a1f7ec9fbf0e3c0169",
		"impl-heavy-codex.yaml":       "5535942f81bd8a48930b9c72d947aa1ea3c1f5de8d9690f79b323091eb3d8baa",
		"impl-heavy.yaml":             "94e964f7f9f31b8279277afa8e481bd39246ee7c97f490e2c39d3c084422f35a",
		"impl-minimal.yaml":           "d7740ab0d957b5334fbf90190cab21f113c6d1327e418b5feb8d6158184da249",
		"merge-to-default-codex.yaml": "63f3c5a33177522c3d6cd1822f13caa0297943806d0994a30b304da8021e5b73",
		"merge-to-default.yaml":       "4c133dcd0fe28ef5d441636a0de52731dbaaf4d98520de40824e6857b275d2a0",
		"spec-draft-codex.yaml":       "b1990c781dd7b056f1f3905333dfd1aebea98a008084db4f1ea24342dc157152",
		"spec-draft-v2.yaml":          "f02dc5657bf6e9d45ef749b44356022d15d7eab1c53d6aa0047f9505389b1030",
		"spec-draft.yaml":             "1b118f1a472b783fe110f78b8f67bd1453c99e3fa6c9e243992b6647ace07992",
		"prompts/ticket-commit.md":    "17f6f6b04503d1af6e98de45845e865acd6f63875b9d7ef3182fbc670fcae68e",
		"prompts/sync-resolve.md":     "4223c9176d287e1264e936545c66050aadbbe096a29efa7a6c6761a316f84b59",
	} {
		sum := sha256.Sum256(readEmbedded(t, name))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s sha256 = %s, want %s", name, got, want)
		}
	}
}

// skip_ci を渡すのは ticket-light-v2 の取り込み（sync・sync-resolved・land-sync・land-sync-resolved）と land だけで、commit の後のどの道も
// check-where → skip-ci-mark → sync を通る（commit の行き先は check-where だけ。check-where の行き先は skip-ci-mark だけ。skip-ci-mark の行き先は sync だけ）。
func TestTicketLightV2PassesSkipCIToTheSyncStepsAndLandAndMarksAfterEveryCommit(t *testing.T) {
	var def struct {
		Steps map[string]struct {
			Kind   string         `yaml:"kind"`
			Action string         `yaml:"action"`
			Run    string         `yaml:"run"`
			With   map[string]any `yaml:"with"`
			On     map[string]any `yaml:"on"`
		} `yaml:"steps"`
	}
	if err := yaml.Unmarshal(readEmbedded(t, "impl.yaml"), &def); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"sync", "sync-resolved", "land-sync", "land-sync-resolved", "land"} {
		if got := def.Steps[id].With["skip_ci"]; got != "$steps.check-where.skip_ci" {
			t.Errorf("%s: with.skip_ci = %v", id, got)
		}
	}
	for id, st := range def.Steps {
		if _, ok := st.With["skip_ci"]; ok && id != "sync" && id != "sync-resolved" && id != "land-sync" && id != "land-sync-resolved" && id != "land" && id != "skip-ci-mark" {
			t.Errorf("%s passes skip_ci", id)
		}
	}
	if got := def.Steps["commit"].On["committed"]; got != "check-where" {
		t.Errorf("commit.committed → %v", got)
	}
	if got := def.Steps["check-where"].On["ok"]; got != "skip-ci-mark" {
		t.Errorf("check-where.ok → %v", got)
	}
	if got := def.Steps["skip-ci-mark"]; got.Run != "skip-ci-mark" || got.With["skip_ci"] != "$steps.check-where.skip_ci" || got.On["ok"] != "sync" {
		t.Errorf("skip-ci-mark = %+v", got)
	}
	for id, st := range def.Steps { // commit へ戻る道（self-review の clean・self-review-fix・fix）以外が、check-where・skip-ci-mark を飛ばして sync へ入らない
		for outcome, to := range st.On {
			if s, ok := to.(string); ok && s == "sync" && id != "skip-ci-mark" {
				t.Errorf("%s:%s goes to sync without skip-ci-mark", id, outcome)
			}
		}
	}
	if !strings.Contains(string(assets.Sums()), "workflows/scripts/skip-ci-mark.sh\n") || !strings.Contains(string(assets.Sums()), "workflows/schemas/skip-ci-mark.json\n") {
		t.Error("SHA256SUMS does not list the skip-ci-mark script and schema")
	}
}
