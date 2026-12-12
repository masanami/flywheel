package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func builtinSet(t *testing.T, name string) BenchmarkSet {
	t.Helper()
	set, ok := BuiltinBenchmarkSets().BenchmarkSet(name)
	if !ok {
		_, err := loadBuiltinBenchmarkSets()
		t.Fatalf("the built-in set %q is missing: %v", name, err)
	}
	return set
}

func caseIDs(set BenchmarkSet) []string {
	var ids []string
	for _, c := range set.Cases {
		ids = append(ids, c.ID)
	}
	return ids
}

// 仕様の「題材の選び方」の番号の順。
var wantFullCaseIDs = []string{
	"etree-xml-diff-patch", "numba-stencil-boundary-modes", "clack-async-autocomplete-options",
	"oxvg-structural-selector-preservation", "task-task-graph-export", "fastapi-deprecation-response-headers",
	"obsidian-linter-auto-table-of-contents", "opa-template-string-reconstruction", "kombu-single-active-consumer-priority",
	"claude-code-by-agents-recursive-delegation", "pebble-durability-wait-apis", "psd-tools-blend-range-api",
	"vitest-duration-sharding", "testem-bail-on-test-failure", "goreleaser-retry-publish-auditing",
	"aiomonitor-task-snapshots-diff", "eicrud-keyset-pagination-cursor", "wasmi-trap-coredumps", "ytt-jsonpath-query-api",
	"mashumaro-flattened-dataclass-fields", "happy-dom-abort-pending-body-reads", "anko-default-function-arguments",
	"mobly-grouped-test-barriers", "drizzle-orm-window-function-builders", "arcane-drift-detection-baselines",
	"mnamer-daemon-watch-lifecycle", "ink-grid-box-layout", "tengo-destructuring-bindings",
	"cattrs-partial-structuring-recovery", "cliffy-config-file-parsing",
}

func TestBuiltinBenchmarkSets_DefaultIs10CasesOnceAndFullIs30CasesThreeTimes(t *testing.T) {
	t.Parallel()
	def, full := builtinSet(t, "default"), builtinSet(t, "full")
	if len(def.Cases) != 10 || def.Repeats != 1 {
		t.Errorf("default = %d cases × %d, want 10 × 1", len(def.Cases), def.Repeats)
	}
	if len(full.Cases) != 30 || full.Repeats != 3 {
		t.Errorf("full = %d cases × %d, want 30 × 3", len(full.Cases), full.Repeats)
	}
	if got := caseIDs(full); !slices.Equal(got, wantFullCaseIDs) {
		t.Errorf("full cases = %v", got)
	}
	if got := caseIDs(def); !slices.Equal(got, wantFullCaseIDs[:10]) {
		t.Errorf("default cases = %v", got)
	}
	if _, ok := BuiltinBenchmarkSets().BenchmarkSet("other"); ok {
		t.Error("an unknown set was found")
	}
}

func TestBuiltinBenchmarkSets_EveryDefaultCaseIsInTheFullSet(t *testing.T) {
	t.Parallel()
	full := map[string]BenchmarkCase{}
	for _, c := range builtinSet(t, "full").Cases {
		full[c.ID] = c
	}
	for _, c := range builtinSet(t, "default").Cases {
		got, ok := full[c.ID]
		if !ok || got.BaseCommit != c.BaseCommit || got.ImageDigest != c.ImageDigest || got.Prompt != c.Prompt {
			t.Errorf("%s of the default set is not the same case in the full set", c.ID)
		}
	}
}

func TestBuiltinBenchmarkSets_EveryCaseHasItsFields(t *testing.T) {
	t.Parallel()
	set := builtinSet(t, "full")
	if set.SourceURL != "https://github.com/datacurve-ai/deep-swe" || set.SourceCommit != "0b9fabbb63b9104d678fe965e1632f2dd9eaa2ea" {
		t.Errorf("source = %s %s", set.SourceURL, set.SourceCommit)
	}
	commit, digest := regexp.MustCompile(`^[0-9a-f]{40}$`), regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	for _, c := range set.Cases {
		if c.Language == "" || !strings.HasPrefix(c.Repo, "https://") || !commit.MatchString(c.BaseCommit) {
			t.Errorf("%s: language %q, repo %q, base commit %q", c.ID, c.Language, c.Repo, c.BaseCommit)
		}
		if c.Image == "" || !digest.MatchString(c.ImageDigest) || c.Platform != "linux/amd64" {
			t.Errorf("%s: image %q %q %q", c.ID, c.Image, c.ImageDigest, c.Platform)
		}
		if c.JudgeCommand != "bash /tests/test.sh" || c.PassRule != "deepswe_reward" || c.TimeoutSec != 1800 ||
			c.Network != "none" || c.CPUs != 2 || c.MemoryMB != 8192 {
			t.Errorf("%s: judge fields %q %q %d %q %d %d", c.ID, c.JudgeCommand, c.PassRule, c.TimeoutSec, c.Network, c.CPUs, c.MemoryMB)
		}
		if strings.TrimSpace(c.Prompt) == "" || strings.Contains(c.Prompt, "work on this in a new branch from main") {
			t.Errorf("%s: the instruction is empty or still asks for a new branch", c.ID)
		}
		var names []string
		for _, f := range c.Tests {
			names = append(names, f.Path)
			if len(f.Content) == 0 {
				t.Errorf("%s: %s is empty", c.ID, f.Path)
			}
			// 配布元の判定のスクリプトは、起点のコミットを config.json から読む。
			if f.Path == "config.json" {
				var config struct {
					BaseCommit string `json:"base_commit"`
				}
				if err := json.Unmarshal(f.Content, &config); err != nil || config.BaseCommit == "" || !strings.HasPrefix(c.BaseCommit, config.BaseCommit) {
					t.Errorf("%s: config.json is of %q, not of the base commit %s (%v)", c.ID, config.BaseCommit, c.BaseCommit, err)
				}
			}
		}
		if !slices.Equal(names, []string{"config.json", "grader.py", "test.patch", "test.sh"}) {
			t.Errorf("%s: judge files = %v", c.ID, names)
		}
		if !strings.Contains(strings.ToLower(c.UpstreamLicense), "copyright") {
			t.Errorf("%s: the upstream license has no copyright notice", c.ID)
		}
	}
}

func TestBuiltinBenchmarkSets_EmbedsTheLicenseAndTheNoticeOfTheChange(t *testing.T) {
	t.Parallel()
	license, err := fs.ReadFile(benchmarkData, "benchmarkdata/LICENSE")
	if err != nil || !bytes.Contains(license, []byte("Apache License")) {
		t.Errorf("LICENSE: %v", err)
	}
	notice, err := fs.ReadFile(benchmarkData, "benchmarkdata/NOTICE.md")
	if err != nil || !bytes.Contains(notice, []byte("IMPORTANT: Please work on this in a new branch")) {
		t.Errorf("NOTICE.md: %v", err)
	}
}

// 版は、version を除く欄の表の JSON（キーのバイト順・HTML の置き換えなし・改行なし）の SHA-256 の先頭 12 桁。
func TestBenchmarkSetVersion_HashesTheCanonicalJSON(t *testing.T) {
	t.Parallel()
	set := BenchmarkSet{Name: "default", SourceURL: "u", SourceCommit: "c", Repeats: 1, Cases: []BenchmarkCase{{
		ID: "a", Language: "go", Repo: "r", BaseCommit: "b", Prompt: "<&>", Image: "i", ImageDigest: "d", Platform: "p",
		Tests: []BenchmarkFile{{Path: "test.sh", Content: []byte("x")}}, JudgeCommand: "j", PassRule: "q",
		TimeoutSec: 1800, Network: "none", CPUs: 2, MemoryMB: 8192, UpstreamLicense: "l",
	}}}
	const canonical = `{"name":"default","source_commit":"c","source_url":"u","tasks":[{"base_commit":"b","cpus":2,"id":"a",` +
		`"image":"i","image_digest":"d","instruction":"<&>","judge_command":"j","judge_files":{"test.sh":"eA=="},"language":"go",` +
		`"memory_mb":8192,"network":"none","pass_rule":"q","platform":"p","repo_url":"r","timeout_sec":1800,"upstream_license":"l"}]}`
	sum := sha256.Sum256([]byte(canonical))
	want := hex.EncodeToString(sum[:])[:12]
	got, err := benchmarkSetVersion(set)
	if err != nil || got != want {
		t.Errorf("version = %q, %v, want %q", got, err, want)
	}
	set.Repeats, set.Version = 3, "ignored"
	if again, err := benchmarkSetVersion(set); err != nil || again != got {
		t.Errorf("version changed with repeats or version: %q", again)
	}
	set.Cases[0].TimeoutSec = 1
	if changed, err := benchmarkSetVersion(set); err != nil || changed == got {
		t.Errorf("version did not change with the timeout: %q", changed)
	}
}

func TestBuiltinBenchmarkSets_VersionIsTheHashOfTheContents(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"default", "full"} {
		set := builtinSet(t, name)
		want, err := benchmarkSetVersion(set)
		if err != nil || set.Version != want || len(set.Version) != 12 {
			t.Errorf("%s version = %q, want %q (%v)", name, set.Version, want, err)
		}
	}
}

// AC-ba5975c3・AC-6dfa138e: システムの組で作る実行は、デフォルトが 10 題材を 1 回ずつ、フルが 30 題材を 3 回ずつ回す。
func TestBenchmarkRun_WithTheBuiltInSets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		set            string
		cases, repeats int
	}{{"default", 10, 1}, {"full", 30, 3}} {
		f := newBenchmarkFixture(t)
		run, err := f.s.CreateBenchmarkRun(context.Background(), BuiltinBenchmarkSets(), f.flows,
			CreateBenchmarkRunInput{Flows: []string{"ticket"}, SetName: tc.set, BudgetUSD: 200})
		if err != nil {
			t.Fatalf("%s: %v", tc.set, err)
		}
		perCase := map[string]int{}
		for _, tr := range run.Trials {
			perCase[tr.CaseID]++
		}
		if run.ID == "" || run.Repeats != tc.repeats || len(perCase) != tc.cases || len(run.Trials) != tc.cases*tc.repeats {
			t.Errorf("%s: %s repeats %d, %d cases, %d trials", tc.set, run.ID, run.Repeats, len(perCase), len(run.Trials))
		}
		for id, n := range perCase {
			if n != tc.repeats {
				t.Errorf("%s: %s has %d trials", tc.set, id, n)
			}
		}
	}
}
