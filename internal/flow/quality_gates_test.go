package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

func workspaceGateFixture(t *testing.T, f *fixture, declaration string, removeLegacy bool) {
	t.Helper()
	if removeLegacy {
		git(t, f.repo, "rm", ".claude-harness/quality-gate.json")
		git(t, f.repo, "commit", "-qm", "remove legacy declaration")
		git(t, f.repo, "push", "-q", "origin", "main")
	}
	// Identify the repository by its origin, but use only the fixture's local
	// bare repository for fetch/push.
	git(t, f.repo, "config", "url."+f.origin+".insteadOf", "https://github.com/o/r.git")
	git(t, f.repo, "remote", "set-url", "origin", "https://github.com/o/r.git")
	writeFile(t, filepath.Join(f.ws, qualityGatesPath), declaration, 0644)
}

const workspaceGateYAML = `repositories:
  o/r:
    quality:
      - [bash, "${workspace}/gate with spaces.sh", "first argument"]
      - [bash, "${workspace}/gate with spaces.sh", "second argument"]
`

func installWorkspaceGateScript(t *testing.T, f *fixture) {
	t.Helper()
	writeFile(t, filepath.Join(f.ws, "gate with spaces.sh"), `#!/bin/bash
set -eu
test -z "${FLYWHEEL_WORKSPACE:-}"
test -z "${HARNESS_WORKSPACE_QUALITY_GATE:-}"
printf '%s\n' "$1" >> "$FAKE_GH_DIR/workspace-gate-calls"
echo "checked $(git rev-parse HEAD)"
`, 0644)
}

type workspaceGateOutput struct {
	Result      string `json:"result"`
	Declaration struct {
		Ref, SHA256 string
	} `json:"declaration"`
	Gates struct {
		Commands []struct {
			Argv     []string `json:"argv"`
			Status   string   `json:"status"`
			ExitCode int      `json:"exit_code"`
			Duration *int     `json:"duration_seconds"`
		} `json:"commands"`
	} `json:"gates"`
}

func assertWorkspaceGateOutput(t *testing.T, f *fixture, id, step string, want ...string) {
	t.Helper()
	st := f.load(id)
	var out workspaceGateOutput
	if err := json.Unmarshal(st.Units[0].Outputs[step], &out); err != nil {
		t.Fatalf("%s output: %v", step, err)
	}
	if st.QualityGates == nil || out.Result != "pass" || out.Declaration.Ref != "workspace:o/r" ||
		out.Declaration.SHA256 != st.QualityGates.SHA256 || len(out.Gates.Commands) != len(want) {
		t.Fatalf("unexpected quality output: %+v", out)
	}
	for i, c := range out.Gates.Commands {
		if c.Status != "pass" || c.ExitCode != 0 || c.Duration == nil || c.Argv[len(c.Argv)-1] != want[i] {
			t.Fatalf("command %d: %+v", i, c)
		}
	}
	b, err := os.ReadFile(filepath.Join(f.ghDir, "workspace-gate-calls"))
	if err != nil || string(b) != strings.Join(want, "\n")+"\n" {
		t.Fatalf("gate calls: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(f.ghDir, "plugin-version")); !os.IsNotExist(err) {
		t.Fatalf("legacy runner should not be used: %v", err)
	}
}

func TestWorkspaceQualityGatesTicket(t *testing.T) {
	t.Parallel()
	for _, light := range []bool{false, true} {
		t.Run(fmt.Sprintf("light=%v", light), func(t *testing.T) {
			var f *fixture
			var extra []string
			if light {
				f, extra = newLightFixture(t)
			} else {
				f = newFixture(t, "5.3.0")
			}
			workspaceGateFixture(t, f, workspaceGateYAML, true)
			installWorkspaceGateScript(t, f)
			f.setRunnerEnv("FLYWHEEL_WORKSPACE", filepath.Join(f.root, "not-the-workspace"))
			// Changing the workspace declaration after the run starts must not
			// change the list checked by this run.
			writeFile(t, filepath.Join(f.fdir, "responses", "1.run"),
				fmt.Sprintf("printf invalid > %q\n", filepath.Join(f.ws, qualityGatesPath)), 0644)
			var id string
			if light {
				id = f.startLight(extra...)
				f.waitState(id, "waiting")
				f.waitRunnerExit(id)
			} else {
				id = f.runToReview()
			}
			assertWorkspaceGateOutput(t, f, id, "quality", "first argument", "second argument")
		})
	}
}

func TestWorkspaceQualityGatesInvalidAndUnmatched(t *testing.T) {
	t.Parallel()
	t.Run("invalid configuration does not start", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		workspaceGateFixture(t, f, "repositories: {o/r: {quality: []}}", false)
		d, _, code := f.start()
		if code != ExitOK || d.State != "failed" || d.RunID != nil || !strings.Contains(d.Summary, qualityGatesPath) {
			t.Fatalf("unexpected start: %+v, %d", d, code)
		}
	})
	t.Run("dangling declaration link does not fall back", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		if err := os.Symlink(filepath.Join(f.root, "missing.yaml"), filepath.Join(f.ws, qualityGatesPath)); err != nil {
			t.Fatal(err)
		}
		d, _, code := f.start()
		if code != ExitOK || d.State != "failed" || d.RunID != nil || !strings.Contains(d.Summary, qualityGatesPath) {
			t.Fatalf("unexpected start: %+v, %d", d, code)
		}
	})
	t.Run("unmatched uses legacy", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		workspaceGateFixture(t, f, "repositories: {other/r: {quality: ['false']}}", false)
		id := f.runToReview()
		if f.load(id).QualityGates != nil {
			t.Fatal("an unrelated repository's quality gate was selected")
		}
		if _, err := os.Stat(filepath.Join(f.ghDir, "plugin-version")); err != nil {
			t.Fatal("legacy runner not used", err)
		}
	})
	t.Run("local origin still uses legacy", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		writeFile(t, filepath.Join(f.ws, qualityGatesPath), workspaceGateYAML, 0644)
		id := f.runToReview()
		if f.load(id).QualityGates != nil {
			t.Fatal("a profile was selected for the unrelated local origin")
		}
		if _, err := os.Stat(filepath.Join(f.ghDir, "plugin-version")); err != nil {
			t.Fatal("legacy runner not used", err)
		}
	})
}

func TestWorkspaceQualityGatesOriginSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"multiple URLs", "included config"} {
		t.Run(tc, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			writeFile(t, filepath.Join(f.ws, qualityGatesPath), `repositories:
  primary/app:
    quality: [make strict]
  mirror/app:
    quality: [make other]
`, 0644)
			if tc == "multiple URLs" {
				git(t, f.repo, "remote", "set-url", "origin", "https://github.com/primary/app.git")
				git(t, f.repo, "config", "--add", "remote.origin.url", "https://github.com/mirror/app.git")
			} else {
				git(t, f.repo, "config", "--unset-all", "remote.origin.url")
				included := filepath.Join(f.root, "git-config")
				writeFile(t, included, "[remote \"origin\"]\n  url = git@github.com:primary/app.git\n", 0644)
				git(t, f.repo, "config", "include.path", included)
			}
			wf := &workflow.Workflow{Steps: []*workflow.Step{{Kind: "command", Run: "quality-gate"}}}
			profile, err := loadQualityGates(f.ws, f.repo, wf)
			if err != nil || profile == nil || profile.Repository != "primary/app" || profile.Quality[0][1] != "strict" {
				t.Fatalf("selected %v, %v", profile, err)
			}
		})
	}
}

func TestWorkspaceQualityGateFailureRetries(t *testing.T) {
	t.Parallel()
	f, extra := newLightFixture(t)
	// The workspace declaration takes precedence even if the old declaration
	// is present. A failed command must go through the ordinary fix loop.
	workspaceGateFixture(t, f, workspaceGateYAML, false)
	writeFile(t, filepath.Join(f.ws, "gate with spaces.sh"), `#!/bin/bash
set -eu
if [ "$1" = "first argument" ] && [ ! -e "$FAKE_GH_DIR/failed-once" ]; then
  touch "$FAKE_GH_DIR/failed-once"
  echo "quality failure that must reach fix"
  exit 1
fi
`, 0644)
	f.respond(4, claudeStructured(map[string]any{"outcome": "pass", "summary": "fixed", "deviation_report": ""}, 1.0))
	f.respond(5, claudeStructured(reviewResult("clean"), 0.5))
	f.respond(6, claudeStructured(map[string]any{"outcome": "committed", "commit_sha": "abd", "summary": "committed"}, 0.5))
	id := f.startLight(extra...)
	f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	f.reviewWait(id)
	if !strings.Contains(strings.Join(f.lightEvents(id).all, " "), "quality-failed:fix→fix") {
		t.Fatal("the failing gate did not lead to the fix step")
	}
	prompt, err := os.ReadFile(filepath.Join(f.fdir, "calls", "4.stdin"))
	if err != nil || !strings.Contains(string(prompt), "quality failure that must reach fix") {
		t.Fatalf("fix did not receive the failure: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.ghDir, "plugin-version")); !os.IsNotExist(err) {
		t.Fatalf("legacy runner should not be used: %v", err)
	}
}

func TestWorkspacePromotionGates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, promotion, wantState string
		want                       []string
	}{
		{"explicit", "    promotion: [[bash, \"${workspace}/gate with spaces.sh\", full]]\n", "waiting", []string{"full"}},
		{"fallback", "", "waiting", []string{"first argument", "second argument"}},
		{"failure", "    promotion: ['false']\n", "waiting", nil}, // 落ちても失敗で終わらず、待ち（promotion-failed）で止まる（flywheel#1952）
		{"dirty worktree", "    promotion: ['true', [touch, dirty.txt]]\n", "failed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			workspaceGateFixture(t, f, workspaceGateYAML+tc.promotion, true)
			installWorkspaceGateScript(t, f)
			f.branch = "integration/c-1"
			git(t, f.repo, "checkout", "-qb", f.branch)
			writeFile(t, filepath.Join(f.repo, "integration.txt"), "integration\n", 0644)
			git(t, f.repo, "add", ".")
			git(t, f.repo, "commit", "-qm", "integration")
			git(t, f.repo, "push", "-q", "origin", f.branch)
			head := f.originHead()
			git(t, f.repo, "checkout", "-q", "main")
			f.setPR("OPEN", head, "")
			f.ghFile("pr-list", fmt.Sprintf(`[{"number":7,"url":"https://github.com/o/r/pull/7","baseRefName":"main","headRefName":%q,"headRefOid":%q,"isCrossRepository":false,"isDraft":false}]`, f.branch, head))
			env, out, errb := f.env()
			code := Start(env, StartOptions{Name: "merge-to-default", PermissionMode: "auto", DelegatedRun: "R-1", Inputs: []string{"artifact_ref=" + f.branch}})
			d := decodeDoc(t, out.String())
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start %d: %s", code, errb)
			}
			id := *d.RunID
			f.waitState(id, tc.wantState)
			f.waitRunnerExit(id)
			if f.merges() != 0 {
				t.Fatal("merged without approval")
			}
			if tc.name == "failure" {
				if detail := f.waitGate(id, "promotion-failed"); !strings.Contains(detail, "exit 1") {
					t.Fatalf("wait detail lacks the failing command output: %q", detail)
				}
				return
			}
			if tc.want != nil {
				assertWorkspaceGateOutput(t, f, id, "promotion-gate", tc.want...)
			}
			if tc.name == "dirty worktree" {
				log, err := os.ReadFile(filepath.Join(runsDir(f.ws), id, "logs", "promotion-gate.1.stderr"))
				if err != nil || strings.Count(string(log), "workspace_gate_result: ") != 2 ||
					!strings.Contains(string(log), `"argv":["true"],"status":"pass","exit_code":0,"duration_seconds":`) {
					t.Fatalf("completed command records missing on dirty worktree: %s (%v)", log, err)
				}
			}
			if tc.name == "explicit" {
				// The recorded verified_ref must allow landing the actual
				// inspected head, not merely report a passing gate.
				f.ghFile("merge.then", `{"state":"MERGED","headRefOid":"`+head+`","baseRefName":"main","mergeCommit":{"oid":"squashed0000000000000000000000000000000000"},"isDraft":false}`)
				_, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head})
				if code != ExitOK {
					t.Fatalf("resume %d: %s", code, errOut)
				}
				f.waitState(id, "succeeded")
				f.waitRunnerExit(id)
				if f.merges() != 1 {
					t.Fatal("the verified head was not merged exactly once")
				}
			}
		})
	}
}
