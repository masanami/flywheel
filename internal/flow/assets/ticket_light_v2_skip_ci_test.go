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
// 値は、この区切りの前の SHA256SUMS の値（ticket-light-v2.yaml だけが変わる）。
func TestSkipCIOnPushLeavesTheOtherFlowDefinitionsAndPromptsUnchanged(t *testing.T) {
	for name, want := range map[string]string{
		// ticket-light ほかのフローの定義（AC-9757c9af）
		"reflect-codex.yaml":                    "50ffeeb60e41129bde1e78f8c484b2b834f1e6171303e542601a8e8e0fcaca28",
		"reflect.yaml":                          "8e332bd32d898e8155adefdc01ff86921211adee0de62f8fcc5fe76d03b492f8",
		"spec-draft-codex.yaml":                 "b1990c781dd7b056f1f3905333dfd1aebea98a008084db4f1ea24342dc157152",
		"spec-draft-v2.yaml":                    "f02dc5657bf6e9d45ef749b44356022d15d7eab1c53d6aa0047f9505389b1030",
		"spec-draft.yaml":                       "1b118f1a472b783fe110f78b8f67bd1453c99e3fa6c9e243992b6647ace07992",
		"ticket-codex-claude-review.yaml":       "82352d1a456f9ecbc28ce5910aad5dca40e905dfc4218ec8c20512f3383c7483",
		"ticket-codex.yaml":                     "b1c79367d35ba0ffeab5e1aecce570b622a29231ba7620b923399be1359d6d0d",
		"ticket-light-codex-claude-review.yaml": "0bac5ea1ffed707fc51b7f42902424930bb5e9a84ca34a8822072618f05f8ce2",
		"ticket-light-codex.yaml":               "97b53f7d8b8fb8d6ad0a9d0adc993741c31c7e8c3826f6c85486ea690e768f4d",
		"ticket-light.yaml":                     "fd04378d4d6986ea5b2624bb9963f6fdc4d5696a376326f53916a338da15c9cb",
		"ticket-minimal.yaml":                   "8b264c33165085135b8bf023c54b78e81cf7df7a1195d5bceb0433f7153ba55e",
		"ticket-v2.yaml":                        "91b6cb1cbae31c7c6fc474196cb12b98ebf3aa472222086b2cf036ff33970cd9",
		"ticket.yaml":                           "b3737854ffbf0195ac7d2d238bd984019ed0fa0886c939640dddc078bc8a8fb1",
		// 共用の指示文（AC-b13fde3e）
		"prompts/ticket-commit.md": "17f6f6b04503d1af6e98de45845e865acd6f63875b9d7ef3182fbc670fcae68e",
		"prompts/sync-resolve.md":  "4223c9176d287e1264e936545c66050aadbbe096a29efa7a6c6761a316f84b59",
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
	if err := yaml.Unmarshal(readEmbedded(t, "ticket-light-v2.yaml"), &def); err != nil {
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
