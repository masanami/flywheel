package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseDraftRejectsOnlyExactExistingTag(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	var script string
	for _, step := range workflow.Jobs["draft"].Steps {
		if step.Run != "" {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("draft job has no executable step")
	}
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
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TAG=v1.2.3", "GITHUB_REPOSITORY=example/repo", "GITHUB_SHA="+releaseCommit, "TEST_REFS="+tc.refs, "TEST_API_FAIL="+apiFails, "TEST_CREATED="+marker)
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
