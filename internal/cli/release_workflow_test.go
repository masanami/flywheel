package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type workflowStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]string `yaml:"with"`
}

type workflowFile struct {
	Jobs map[string]struct {
		Name     string            `yaml:"name"`
		If       string            `yaml:"if"`
		Needs    any               `yaml:"needs"`
		Outputs  map[string]string `yaml:"outputs"`
		Steps    []workflowStep    `yaml:"steps"`
		Strategy struct {
			FailFast *bool `yaml:"fail-fast"`
			Matrix   struct {
				Include []map[string]string `yaml:"include"`
			} `yaml:"matrix"`
		} `yaml:"strategy"`
	} `yaml:"jobs"`
}

func readWorkflow(t *testing.T, name string) workflowFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	var workflow workflowFile
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow
}

// releaseDraftScript は draft ジョブの下書きを作る run の文字列を返す。
func releaseDraftScript(t *testing.T) string {
	t.Helper()
	var script string
	for _, step := range readWorkflow(t, "release.yml").Jobs["draft"].Steps {
		if step.Run != "" {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("draft job has no executable step")
	}
	return script
}

// releaseSourceStep は build ジョブの、対象のコミットを確かめるステップを返す。
func releaseSourceStep(t *testing.T) workflowStep {
	t.Helper()
	for _, step := range readWorkflow(t, "release.yml").Jobs["build"].Steps {
		if step.Name == "Validate release source" {
			return step
		}
	}
	t.Fatal("build job has no 'Validate release source' step")
	return workflowStep{}
}

func TestReleaseSourceRequiresASuccessfulFullRun(t *testing.T) {
	t.Parallel()
	script := releaseSourceStep(t).Run
	const (
		head  = releaseCommit
		older = "89abcdef0123456789abcdef0123456789abcdef"
	)
	run := func(id string) string { return `[{"databaseId":` + id + `}]` }
	headFull := map[string]string{"list-" + head + ".json": run("11"), "view-11.json": fullRunJobs}
	olderFull := func(status string) map[string]string {
		return map[string]string{"compare.json": `{"status":"` + status + `"}`, "list-" + older + ".json": run("22"), "view-22.json": fullRunJobs}
	}
	for _, tc := range []struct {
		name      string
		input     string
		ref       string
		fixtures  map[string]string
		ghFails   string
		want      string // 通るときに build へ渡すコミット。空なら失敗する
		badFormat bool   // 指定の形の検査で、gh を呼ぶ前に失敗する
	}{
		{name: "full success on the main head", fixtures: headFull, want: head},
		{name: "full success next to a light success", fixtures: map[string]string{
			"list-" + head + ".json": `[{"databaseId":12},{"databaseId":11}]`, "view-12.json": lightRunJobs, "view-11.json": fullRunJobs,
		}, want: head},
		{name: "only a light success", fixtures: map[string]string{"list-" + head + ".json": run("12"), "view-12.json": lightRunJobs}},
		{name: "a successful run without the Go test job", fixtures: map[string]string{
			"list-" + head + ".json": run("13"), "view-13.json": `{"jobs":[{"name":"check (ubuntu-latest)","conclusion":"success"}]}`,
		}},
		{name: "no runs"},
		{name: "gh run list fails", fixtures: headFull, ghFails: "list"},
		{name: "gh run view fails", fixtures: headFull, ghFails: "view"},
		{name: "given older commit with a full success", input: older, fixtures: olderFull("ahead"), want: older},
		{name: "given commit equal to the main head", input: older, fixtures: olderFull("identical"), want: older},
		{name: "given commit ahead of main", input: older, fixtures: olderFull("behind")},
		{name: "given commit not in the history of main", input: older, fixtures: olderFull("diverged")},
		{name: "ancestry check fails", input: older, fixtures: olderFull("ahead"), ghFails: "api"},
		{name: "given commit without a full success while the head has one", input: older, fixtures: map[string]string{
			"compare.json": `{"status":"ahead"}`, "list-" + head + ".json": run("11"), "view-11.json": fullRunJobs,
			"list-" + older + ".json": run("12"), "view-12.json": lightRunJobs,
		}},
		{name: "abbreviated commit", input: older[:12], badFormat: true},
		{name: "branch name instead of a commit", input: "main", badFormat: true},
		{name: "commit followed by another line", input: older + "\nmain", badFormat: true},
		{name: "40 characters that are not all hex", input: older[:39] + "g", badFormat: true},
		{name: "not started on main", ref: "refs/heads/feature", fixtures: headFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := newFakeGH(t, tc.fixtures)
			output := filepath.Join(gh, "output")
			ref := tc.ref
			if ref == "" {
				ref = "refs/heads/main"
			}
			cmd := exec.Command("/bin/sh", "-c", script)
			cmd.Dir = gh
			cmd.Env = append(os.Environ(), "PATH="+gh+":"+os.Getenv("PATH"), "TEST_GH_DIR="+gh, "TEST_GH_FAIL="+tc.ghFails,
				"TAG=v1.2.3", "INPUT_COMMIT="+tc.input, "GITHUB_REF="+ref, "GITHUB_REPOSITORY=example/repo", "GITHUB_SHA="+head, "GITHUB_OUTPUT="+output)
			out, err := cmd.CombinedOutput()
			written, _ := os.ReadFile(output)
			if tc.want == "" {
				if err == nil || len(written) != 0 {
					t.Fatalf("release source was accepted: err=%v output=%q\n%s", err, written, out)
				}
				if calls := fakeGHCalls(t, gh); tc.badFormat && (calls != "" || !strings.Contains(string(out), "commit must be a full 40-character SHA")) {
					t.Fatalf("not rejected by the format check: output=%s\ngh calls:\n%s", out, calls)
				}
				return
			}
			if err != nil || string(written) != "commit="+tc.want+"\n" {
				t.Fatalf("release source: err=%v output=%q, want commit=%s\n%s\n%s", err, written, tc.want, out, fakeGHCalls(t, gh))
			}
			calls := fakeGHCalls(t, gh)
			if !strings.Contains(calls, "--workflow ci.yml --commit "+tc.want+" --status success") {
				t.Fatalf("runs were not narrowed to successful ci.yml runs of the commit:\n%s", calls)
			}
			if tc.input != "" && !strings.Contains(calls, "/compare/"+tc.input+"..."+head) {
				t.Fatalf("ancestry against the main head was not checked:\n%s", calls)
			}
		})
	}
}

// 確かめたコミットが、checkout・ビルド・下書きのリリースまで同じ値で渡る。
func TestReleaseWorkflowPassesTheCheckedCommitThrough(t *testing.T) {
	t.Parallel()
	workflow := readWorkflow(t, "release.yml")
	source := releaseSourceStep(t)
	if got := source.Env["INPUT_COMMIT"]; got != "${{ inputs.commit }}" {
		t.Fatalf("INPUT_COMMIT = %q", got)
	}
	if got, want := workflow.Jobs["build"].Outputs["commit"], "${{ steps."+source.ID+".outputs.commit }}"; source.ID == "" || got != want {
		t.Fatalf("build output commit = %q, want %q", got, want)
	}
	var checkoutRef string
	for _, step := range workflow.Jobs["build"].Steps {
		if strings.HasPrefix(step.Uses, "actions/checkout@") {
			checkoutRef = step.With["ref"]
		}
	}
	if want := "${{ steps." + source.ID + ".outputs.commit }}"; checkoutRef != want {
		t.Fatalf("checkout ref = %q, want %q", checkoutRef, want)
	}
	var draftCommit string
	for _, step := range workflow.Jobs["draft"].Steps {
		if step.Run != "" {
			draftCommit = step.Env["COMMIT"]
		}
	}
	if draftCommit != "${{ needs.build.outputs.commit }}" {
		t.Fatalf("draft COMMIT = %q", draftCommit)
	}
}

func TestReleaseDraftTargetsTheCheckedCommit(t *testing.T) {
	t.Parallel()
	const checked = "89abcdef0123456789abcdef0123456789abcdef"
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	body := `#!/bin/sh
case "$1" in
api) exit 0;;
release) printf '%s\n' "$*" > "$TEST_ARGS";;
*) exit 1;;
esac
`
	if err := writeExecutable(filepath.Join(dir, "gh"), []byte(body)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", releaseDraftScript(t))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TAG=v1.2.3", "GITHUB_REPOSITORY=example/repo", "GITHUB_SHA="+releaseCommit, "COMMIT="+checked, "TEST_ARGS="+args)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("draft creation: %v %s", err, out)
	}
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--target " + checked + " ", "--notes Source commit: " + checked} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("gh release create %q does not contain %q", got, want)
		}
	}
	if strings.Contains(string(got), releaseCommit) {
		t.Fatalf("draft still refers to the main head: %q", got)
	}
}

func TestReleaseDraftRejectsOnlyExactExistingTag(t *testing.T) {
	t.Parallel()
	script := releaseDraftScript(t)
	for _, tc := range []struct {
		name, refs           string
		apiFails, wantCreate bool
	}{
		{name: "no existing tag", wantCreate: true},
		{name: "only longer tag", refs: "refs/tags/v1.2.30\n", wantCreate: true},
		{name: "exact existing tag", refs: "refs/tags/v1.2.30\nrefs/tags/v1.2.3\n"},
		{name: "API failure", apiFails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tool := filepath.Join(dir, "gh")
			body := `#!/bin/sh
case "$1" in
api)
  if [ "$TEST_API_FAIL" = true ]; then exit 1; fi
  printf '%s' "$TEST_REFS";;
release)
  [ "$2" = create ] || exit 1
  : > "$TEST_CREATED";;
*) exit 1;;
esac
`
			if err := writeExecutable(tool, []byte(body)); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(dir, "created")
			apiFails := "false"
			if tc.apiFails {
				apiFails = "true"
			}
			cmd := exec.Command("/bin/sh", "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TAG=v1.2.3", "GITHUB_REPOSITORY=example/repo", "GITHUB_SHA="+releaseCommit, "COMMIT="+releaseCommit, "TEST_REFS="+tc.refs, "TEST_API_FAIL="+apiFails, "TEST_CREATED="+marker)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.wantCreate {
				t.Fatalf("draft creation: %v %s", err, out)
			}
			_, statErr := os.Stat(marker)
			if (statErr == nil) != tc.wantCreate {
				t.Fatalf("gh release create marker: %v", statErr)
			}
		})
	}
}
