package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// 軽い CI のターゲット check-light は、check から Go の全試験だけを除いたもの。
func TestMakeCheckLightIsCheckWithoutTheGoTests(t *testing.T) {
	t.Parallel()
	// make は子プロセスで読むため、go test のキャッシュは Makefile の変更を知らない。読んでおけば変更でキャッシュが無効になる。
	if _, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile")); err != nil {
		t.Fatal(err)
	}
	dryRun := func(target string) string {
		cmd := exec.Command("make", "-n", target)
		cmd.Dir = repoRoot(t)
		cmd.Env = append(os.Environ(), "MAKEFLAGS=", "MAKELEVEL=", "TEST_JSON=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("make -n %s: %v\n%s", target, err, out)
		}
		return string(out)
	}
	full, light := dryRun("check"), dryRun("check-light")
	const goTest = "go test -race"
	if !strings.Contains(full, goTest) || strings.Contains(light, "go test") {
		t.Fatalf("only check must run the Go tests:\ncheck:\n%s\ncheck-light:\n%s", full, light)
	}
	for _, gate := range []string{"npm run lint", "npm run test", "npm run build", "gofmt -l .", "go vet ./...", "golangci-lint run", "go build"} {
		if !strings.Contains(light, gate) {
			t.Errorf("check-light does not run %q:\n%s", gate, light)
		}
	}
}

// ci.yml では、ルートモジュールの Go の全試験は条件付きの独立のジョブ go-test だけで走る。ジョブの名前は、リリースの条件
// （release.yml）と原因のマージを絞るスクリプトが「フルの run か」を見分けるのに使う。
func TestCIRunsTheGoTestsOnlyInTheConditionalGoTestJob(t *testing.T) {
	t.Parallel()
	workflow := readWorkflow(t, "ci.yml")
	runs := map[string][]string{}
	for id, job := range workflow.Jobs {
		for _, step := range job.Steps {
			if strings.HasPrefix(step.Run, "make ") {
				runs[id] = append(runs[id], step.Run)
			}
		}
	}
	want := map[string]string{"check": "make check-light|make -C next check-ci|make e2e", "go-test-part": "make ui-build", "go-test": "", "e2e-real": "make ui-install|make e2e-real"}
	for id, commands := range want {
		if got := strings.Join(runs[id], "|"); got != commands {
			t.Errorf("job %s runs %q, want %q", id, got, commands)
		}
	}
	if len(workflow.Jobs) != len(want) {
		t.Errorf("jobs = %d, want %d", len(workflow.Jobs), len(want))
	}
	const fullOnly = "github.event_name == 'workflow_dispatch' && inputs.scope != 'light'"
	for id, job := range workflow.Jobs {
		want := ""
		switch id {
		case "go-test-part":
			want = fullOnly
		case "go-test":
			// まとめ役は、分けた台が失敗・取り消しでも必ず走る（always()）。light と push では if が偽で skipped になる。
			want = "always() && " + fullOnly
		}
		if job.If != want {
			t.Errorf("job %s: if = %q, want %q", id, job.If, want)
		}
	}
	if got := workflow.Jobs["go-test"].Name; got != "go-test" {
		t.Errorf("go-test job name = %q", got)
	}
}

// 入力なしの手動の起動はフル（システムのフローの linux-ci は入力なしで起動する）。push の run は run ごとに別の
// group で取り消されず、手動の run は同じブランチ・同じ範囲の後の起動だけが取り消す。
func TestCIManualRunDefaultsToFullAndOnlyTheSameScopeCancelsIt(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On struct {
			WorkflowDispatch struct {
				Inputs map[string]struct {
					Type    string   `yaml:"type"`
					Options []string `yaml:"options"`
					Default string   `yaml:"default"`
				} `yaml:"inputs"`
			} `yaml:"workflow_dispatch"`
		} `yaml:"on"`
		Concurrency struct {
			Group            string `yaml:"group"`
			CancelInProgress string `yaml:"cancel-in-progress"`
		} `yaml:"concurrency"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	scope := workflow.On.WorkflowDispatch.Inputs["scope"]
	if scope.Type != "choice" || scope.Default != "full" || strings.Join(scope.Options, ",") != "full,light" {
		t.Errorf("scope input = %+v, want a choice of full,light that defaults to full", scope)
	}
	const group = "ci-${{ github.workflow }}-${{ github.ref }}-${{ github.event_name == 'push' && github.run_id || inputs.scope || 'full' }}"
	if got := workflow.Concurrency.Group; got != group {
		t.Errorf("concurrency group = %q, want %q", got, group)
	}
	if got, want := workflow.Concurrency.CancelInProgress, "${{ github.event_name != 'push' }}"; got != want {
		t.Errorf("cancel-in-progress = %q, want %q", got, want)
	}
}

// 分けたジョブ go-test-part は、internal/core の 3 台・internal/cli と internal/flow の 2 台ずつ・残りの 1 台を
// fail-fast なしで並べ、台ごとの artifact に go test -json の出力を失敗しても残す。
func TestCIGoTestPartShardsSlowPackagesAndRunsTheRestOnOne(t *testing.T) {
	t.Parallel()
	job := readWorkflow(t, "ci.yml").Jobs["go-test-part"]
	if job.Strategy.FailFast == nil || *job.Strategy.FailFast {
		t.Error("go-test-part must set fail-fast: false")
	}
	var args []string
	names := map[string]bool{}
	for _, row := range job.Strategy.Matrix.Include {
		args = append(args, row["args"])
		names[row["name"]] = true
	}
	if got, want := strings.Join(args, "|"), "core 1 3|core 2 3|core 3 3|cli 1 2|cli 2 2|flow 1 2|flow 2 2|rest"; got != want {
		t.Errorf("matrix args = %q, want %q", got, want)
	}
	if len(names) != len(args) {
		t.Errorf("matrix names must be unique: %v", names)
	}
	var testJSON string
	var upload workflowStep
	var shardRun bool
	for _, step := range job.Steps {
		if strings.HasPrefix(step.Run, "scripts/go-test-shard.sh ") {
			shardRun = step.Run == "scripts/go-test-shard.sh ${{ matrix.args }}"
			testJSON = step.Env["TEST_JSON"]
		}
		if step.Name == "Upload go test JSON" {
			upload = step
		}
	}
	if !shardRun {
		t.Error("go-test-part must run scripts/go-test-shard.sh ${{ matrix.args }}")
	}
	if testJSON != "${{ runner.temp }}/go-test-${{ matrix.name }}.json" {
		t.Errorf("TEST_JSON = %q", testJSON)
	}
	if upload.If != "always()" || !strings.HasPrefix(upload.Uses, "actions/upload-artifact@") ||
		upload.With["name"] != "go-test-json-${{ matrix.name }}" || upload.With["path"] != testJSON {
		t.Errorf("upload step = %+v, want it to always upload %q under a per-shard name", upload, testJSON)
	}
}

// 名前 go-test のジョブは、分けた台に needs を取るまとめ役。success 以外（失敗・取り消し・skipped）なら失敗する。
func TestCIGoTestJobAggregatesTheShards(t *testing.T) {
	t.Parallel()
	job := readWorkflow(t, "ci.yml").Jobs["go-test"]
	if job.Needs != "go-test-part" {
		t.Errorf("needs = %v, want go-test-part", job.Needs)
	}
	if len(job.Steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(job.Steps))
	}
	step := job.Steps[0]
	if step.Env["PART_RESULT"] != "${{ needs.go-test-part.result }}" || !strings.Contains(step.Run, `test "$PART_RESULT" = "success"`) {
		t.Errorf("aggregate step = %+v", step)
	}
}

// 分けた台が、go list ./... の全パッケージのどれかで回ることを確かめる。rest が実際のパッケージの一覧から除く
// ものは、matrix に 1 から n までの台が欠けず重ならず揃っていなければならない。
func TestCIEveryPackageRunsInSomeShard(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "go-test-shard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "-race -timeout 40m") {
		t.Error("go-test-shard.sh lacks -race -timeout 40m")
	}

	list := exec.Command("go", "list", "./...")
	list.Dir = repoRoot(t)
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	all := strings.Fields(string(out))
	ran := restPackages(t, string(out))
	const prefix = "github.com/masanami/flywheel/internal/"
	var excluded []string
	for _, p := range all {
		if !ran[p] {
			excluded = append(excluded, strings.TrimPrefix(p, prefix))
		}
	}
	sort.Strings(excluded)
	if got := strings.Join(excluded, ","); got != "cli,core,flow" {
		t.Fatalf("rest excludes %q, want exactly cli,core,flow", got)
	}

	shards := map[string][]string{}
	for _, row := range readWorkflow(t, "ci.yml").Jobs["go-test-part"].Strategy.Matrix.Include {
		if f := strings.Fields(row["args"]); len(f) == 3 {
			shards[f[0]] = append(shards[f[0]], f[1]+"/"+f[2])
		} else if row["args"] != "rest" {
			t.Errorf("unexpected matrix args %q", row["args"])
		}
	}
	for _, name := range excluded {
		var want []string
		for i := 1; i <= len(shards[name]); i++ {
			want = append(want, fmt.Sprintf("%d/%d", i, len(shards[name])))
		}
		got := append([]string(nil), shards[name]...)
		sort.Strings(got)
		if len(want) == 0 || strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("shards of %s = %v, want 1..n without gaps or duplicates", name, got)
		}
	}
	if len(shards) != len(excluded) {
		t.Errorf("matrix splits %v, want exactly the packages excluded from rest %v", shards, excluded)
	}
}
