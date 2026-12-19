package assets_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"gopkg.in/yaml.v3"
)

// flywheel#2010（skip_ci_on_push）の範囲は標準の実装の両方の版（impl・impl-codex）と重い実装。ほかのフローの定義と、コミット・取り込みの衝突を解く指示文は変えない。
func TestSkipCIOnPushLeavesTheOtherFlowDefinitionsAndPromptsUnchanged(t *testing.T) {
	// 関門の見出しが変わっても、ほかの定義に skip_ci を渡さないことを確かめる。
	for _, name := range []string{"impl-minimal.yaml", "merge-to-default-codex.yaml", "merge-to-default.yaml"} {
		if strings.Contains(string(readEmbedded(t, name)), "skip_ci") {
			t.Errorf("%s contains skip_ci", name)
		}
	}
	for name, want := range map[string]string{
		"spec-draft-codex.yaml":    "a4a7b934a4ba787a3a28f1cbff38a42af76c83b3c8ebda6373abe1a8c10c2e84",
		"spec-draft-v2.yaml":       "f02dc5657bf6e9d45ef749b44356022d15d7eab1c53d6aa0047f9505389b1030",
		"spec-draft.yaml":          "1b118f1a472b783fe110f78b8f67bd1453c99e3fa6c9e243992b6647ace07992",
		"prompts/ticket-commit.md": "17f6f6b04503d1af6e98de45845e865acd6f63875b9d7ef3182fbc670fcae68e",
		"prompts/sync-resolve.md":  "860bdffb6bddd6fb4ce398830d38ed5c91e0da65986991df207cbb07839b603a",
	} {
		sum := sha256.Sum256(readEmbedded(t, name))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s sha256 = %s, want %s", name, got, want)
		}
	}
}

// skip_ci を渡すのは標準の実装の両方の版（impl・impl-codex）の取り込み（sync・sync-resolved・land-sync・land-sync-resolved）と land だけで、commit の後のどの道も
// check-where → skip-ci-mark → sync を通る（commit の行き先は check-where だけ。check-where の行き先は skip-ci-mark だけ。skip-ci-mark の行き先は sync だけ）。
func TestTicketLightV2PassesSkipCIToTheSyncStepsAndLandAndMarksAfterEveryCommit(t *testing.T) {
	for _, name := range []string{"impl.yaml", "impl-codex.yaml"} {
		t.Run(name, func(t *testing.T) { checkStandardImplSkipCI(t, name) })
	}
}

func checkStandardImplSkipCI(t *testing.T, name string) {
	t.Helper()
	var def struct {
		Steps map[string]struct {
			Kind   string         `yaml:"kind"`
			Action string         `yaml:"action"`
			Run    string         `yaml:"run"`
			With   map[string]any `yaml:"with"`
			On     map[string]any `yaml:"on"`
		} `yaml:"steps"`
	}
	if err := yaml.Unmarshal(readEmbedded(t, name), &def); err != nil {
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

// 重い実装（impl-heavy・impl-heavy-codex）は標準の実装（impl.yaml）と同じ形で、検査の場所（check-where）・[skip ci] の印（skip-ci-mark）・取り込みの道を持つ。
// skip_ci を渡すのは取り込み（sync・sync-resolved・land-sync・land-sync-resolved・merge-sync・merge-sync-resolved）と入れる squash（land・merge）だけ。
// レビュー待ちの後の取り込みは、中身が変わった（synced）なら check-route、衝突を解いた後は quality へ向かい、何も変わらない（current）なら land-push・merge-push のまま。
func TestImplHeavyPassesSkipCIAndRoutesByWhere(t *testing.T) {
	for _, name := range []string{"impl-heavy.yaml", "impl-heavy-codex.yaml"} {
		t.Run(name, func(t *testing.T) {
			var def struct {
				Steps map[string]struct {
					Run  string         `yaml:"run"`
					Kind string         `yaml:"kind"`
					With map[string]any `yaml:"with"`
					On   map[string]any `yaml:"on"`
				} `yaml:"steps"`
			}
			if err := yaml.Unmarshal(readEmbedded(t, name), &def); err != nil {
				t.Fatal(err)
			}
			const skip = "$steps.check-where.skip_ci"
			allowed := map[string]bool{"sync": true, "sync-resolved": true, "land-sync": true, "land-sync-resolved": true, "merge-sync": true, "merge-sync-resolved": true, "land": true, "merge": true, "skip-ci-mark": true}
			for id := range allowed {
				if got := def.Steps[id].With["skip_ci"]; got != skip {
					t.Errorf("%s: with.skip_ci = %v", id, got)
				}
			}
			for id, st := range def.Steps {
				if _, ok := st.With["skip_ci"]; ok && !allowed[id] {
					t.Errorf("%s passes skip_ci", id)
				}
				for outcome, to := range st.On {
					if s, ok := to.(string); ok && s == "sync" && id != "skip-ci-mark" {
						t.Errorf("%s:%s goes to sync without skip-ci-mark", id, outcome)
					}
				}
			}
			if got := def.Steps["commit"].On["committed"]; got != "check-where" {
				t.Errorf("commit.committed → %v", got)
			}
			if got := def.Steps["check-where"]; got.Run != "pr-check-where" || got.On["ok"] != "skip-ci-mark" {
				t.Errorf("check-where = %+v", got)
			}
			if got := def.Steps["skip-ci-mark"]; got.Run != "skip-ci-mark" || got.On["ok"] != "sync" {
				t.Errorf("skip-ci-mark = %+v", got)
			}
			if got := def.Steps["check-route"]; got.Kind != "select" || got.On["ci"] != "publish" || got.On["local"] != "quality" {
				t.Errorf("check-route = %+v", got)
			}
			for _, id := range []string{"sync"} {
				for _, o := range []string{"current", "synced"} {
					if got := def.Steps[id].On[o]; got != "check-route" {
						t.Errorf("%s.%s → %v", id, o, got)
					}
				}
			}
			for _, o := range []string{"current", "synced"} {
				if got := def.Steps["sync-resolved"].On[o]; got != "quality" {
					t.Errorf("sync-resolved.%s → %v, want quality", o, got)
				}
			}
			if got := def.Steps["sync-resolve"].On["resolved"]; got != "sync-resolved" {
				t.Errorf("sync-resolve.resolved → %v", got)
			}
			// レビュー待ちの後の取り込み: current は何も変わらないので push の段のまま、synced は検査の道（check-route）へ。
			for id, push := range map[string]string{"land-sync": "land-push", "merge-sync": "merge-push"} {
				if got := def.Steps[id].On["current"]; got != push {
					t.Errorf("%s.current → %v, want %s", id, got, push)
				}
				if got := def.Steps[id].On["synced"]; got != "check-route" {
					t.Errorf("%s.synced → %v, want check-route", id, got)
				}
			}
			// 衝突を解いた後の確かめは、宣言に関わらず品質ゲートへ。衝突は同じ解くステップへ戻し、expect_head は入れる段が確かめた先頭。
			for _, c := range []struct{ resolve, resolved, from string }{
				{"land-sync-resolve", "land-sync-resolved", "$steps.land.head_sha"},
				{"merge-sync-resolve", "merge-sync-resolved", "$steps.merge.head_sha"},
			} {
				if got := def.Steps[c.resolve].On["resolved"]; got != c.resolved {
					t.Errorf("%s.resolved → %v, want %s", c.resolve, got, c.resolved)
				}
				st := def.Steps[c.resolved]
				if st.Kind != "pull-request" || st.With["expect_head"] != c.from || st.With["base"] != "$steps.resolve.base" {
					t.Errorf("%s = %+v", c.resolved, st)
				}
				for _, o := range []string{"current", "synced"} {
					if got := st.On[o]; got != "quality" {
						t.Errorf("%s.%s → %v, want quality", c.resolved, o, got)
					}
				}
				conflict, _ := st.On["conflict"].(map[string]any)
				if conflict["goto"] != c.resolve || conflict["limit"] != "sync_resolve" {
					t.Errorf("%s.conflict = %v", c.resolved, st.On["conflict"])
				}
				if unavailable, _ := st.On["unavailable"].(map[string]any); unavailable["gate"] != "review" {
					t.Errorf("%s.unavailable = %v", c.resolved, st.On["unavailable"])
				}
			}
			if got := def.Steps["linux-ci"].With["always"]; got != "$edge.always" {
				t.Errorf("linux-ci.always = %v", got)
			}
			if !strings.Contains(string(readEmbedded(t, name)), `green: { goto: ci-head, with: { always: "false" } }`) {
				t.Error("ci.green does not pass always: \"false\"")
			}
			for _, o := range []string{"none", "skipped"} {
				want := map[string]any{"goto": "ci-head", "with": map[string]any{"always": "$steps.check-where.ci_always"}}
				if got, _ := def.Steps["ci"].On[o].(map[string]any); got["goto"] != want["goto"] || fmt.Sprint(got["with"]) != fmt.Sprint(want["with"]) {
					t.Errorf("ci.%s = %v", o, def.Steps["ci"].On[o])
				}
			}
			for _, id := range []string{"respond", "head-check"} { // respond が push するコミットに印は付けない。quality のまま
				if _, ok := def.Steps[id].With["skip_ci"]; ok {
					t.Errorf("%s passes skip_ci", id)
				}
			}
		})
	}
}
