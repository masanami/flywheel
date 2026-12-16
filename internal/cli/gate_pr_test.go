package cli_test

// このファイルは、タスクの PR の品質ゲート（make gate-pr の本体 scripts/gate-pr.sh）の、宛先の判定と試す範囲の決め方を固定する。
// 一時の git のリポジトリと小さな Go のモジュールで、本物のスクリプトを偽の make・gh・go（list だけ本物へ渡す）で流す。

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type gatePRRepo struct {
	dir, bin, log, config string
	env                   []string
}

func writeGatePRFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func (r *gatePRRepo) git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = r.dir, r.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// newGatePRRepo は、a、a を import する b、b を import する c、テストだけが b を import する d、どれにも依存しない e を持つ
// モジュールを作り、origin/main を指したブランチ feature/x（上流は origin/integration/c-1）にする。
func newGatePRRepo(t *testing.T) *gatePRRepo {
	t.Helper()
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	r := &gatePRRepo{dir: t.TempDir(), bin: t.TempDir(), config: t.TempDir()}
	r.log = filepath.Join(r.bin, "calls")
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "MAKE") || name == "PATH" || name == "GOFLAGS" || name == "GOWORK" ||
			name == "FLYWHEEL_GATE_PR_LIGHT" || name == "XDG_CONFIG_HOME" || name == "HARNESS_PR_BASE" {
			continue
		}
		r.env = append(r.env, kv)
	}
	r.env = append(r.env, "PATH="+r.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"XDG_CONFIG_HOME="+r.config, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GOWORK=off", "MAKE=fakemake",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	writeGatePRFile(t, filepath.Join(r.bin, "fakemake"), "#!/bin/sh\necho \"make $*\" >>'"+r.log+"'\n", 0o755)
	writeGatePRFile(t, filepath.Join(r.bin, "go"), "#!/bin/sh\nif [ \"$1\" = test ]; then echo \"go $*\" >>'"+r.log+"'; exit 0; fi\nexec '"+realGo+"' \"$@\"\n", 0o755)
	r.setGH(t, "exit 0")

	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "gate-pr.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"scripts/gate-pr.sh":                string(script),
		"go.mod":                            "module example.com/m\n\ngo 1.22\n",
		"Makefile":                          "all:\n",
		"a/a.go":                            "package a\n",
		"a/data.txt":                        "x\n",
		"b/b.go":                            "package b\n\nimport _ \"example.com/m/a\"\n",
		"c/c.go":                            "package c\n\nimport _ \"example.com/m/b\"\n",
		"d/d.go":                            "package d\n",
		"d/d_test.go":                       "package d_test\n\nimport _ \"example.com/m/b\"\n",
		"e/e.go":                            "package e\n",
		".claude-harness/quality-gate.json": "{}\n",
		"docs/x.md":                         "x\n",
		"web/x.ts":                          "x\n",
	} {
		writeGatePRFile(t, filepath.Join(r.dir, path), content, 0o644)
	}
	r.git(t, "init", "-q", "-b", "main")
	r.git(t, "add", ".")
	r.git(t, "commit", "-qm", "init")
	r.git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	r.git(t, "update-ref", "refs/remotes/origin/integration/c-1", "HEAD")
	r.git(t, "checkout", "-q", "-b", "feature/x")
	r.upstream(t, "origin", "integration/c-1")
	return r
}

func (r *gatePRRepo) upstream(t *testing.T, remote, branch string) {
	t.Helper()
	r.git(t, "config", "branch.feature/x.remote", remote)
	r.git(t, "config", "branch.feature/x.merge", "refs/heads/"+branch)
}

func (r *gatePRRepo) setGH(t *testing.T, body string) {
	t.Helper()
	writeGatePRFile(t, filepath.Join(r.bin, "gh"), "#!/bin/sh\n"+body+"\n", 0o755)
}

func (r *gatePRRepo) change(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(r.dir, path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
}

// calls はスクリプトを流し、偽の make と go test の呼び出しを返す。
func (r *gatePRRepo) calls(t *testing.T, args ...string) []string {
	t.Helper()
	_ = os.Remove(r.log)
	cmd := exec.Command("/bin/sh", append([]string{"scripts/gate-pr.sh"}, args...)...)
	cmd.Dir, cmd.Env = r.dir, r.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gate-pr.sh: %v\n%s", err, out)
	}
	b, err := os.ReadFile(r.log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func wantCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const gatePRTest = "go test -race -count=1 -timeout 40m "

func TestGatePR_RunsTheFullGateUnlessTheDestinationIsAnIntegrationBranch(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(t *testing.T, r *gatePRRepo){
		"upstream is main":         func(t *testing.T, r *gatePRRepo) { r.upstream(t, "origin", "main") },
		"upstream is its own name": func(t *testing.T, r *gatePRRepo) { r.upstream(t, "origin", "feature/x") },
		"upstream is its own name on an integration branch": func(t *testing.T, r *gatePRRepo) {
			r.git(t, "checkout", "-q", "-b", "integration/c-1")
			r.git(t, "config", "branch.integration/c-1.remote", "origin")
			r.git(t, "config", "branch.integration/c-1.merge", "refs/heads/integration/c-1")
		},
		"upstream is not origin": func(t *testing.T, r *gatePRRepo) { r.upstream(t, ".", "integration/c-1") },
		"no upstream": func(t *testing.T, r *gatePRRepo) {
			r.git(t, "config", "--unset", "branch.feature/x.merge")
		},
		"detached HEAD": func(t *testing.T, r *gatePRRepo) { r.git(t, "checkout", "-q", "--detach") },
		"an open pull request to main wins over the upstream": func(t *testing.T, r *gatePRRepo) { r.setGH(t, "echo main") },
		"one of the open pull requests goes to main": func(t *testing.T, r *gatePRRepo) {
			r.setGH(t, "echo integration/c-1; echo main")
		},
		"gh fails and the upstream is main": func(t *testing.T, r *gatePRRepo) {
			r.setGH(t, "exit 1")
			r.upstream(t, "origin", "main")
		},
		"no merge base with the destination": func(t *testing.T, r *gatePRRepo) {
			r.git(t, "update-ref", "-d", "refs/remotes/origin/integration/c-1")
		},
		"no merge base with origin/main when there are two destinations": func(t *testing.T, r *gatePRRepo) {
			r.setGH(t, "echo integration/c-1; echo integration/c-2")
			// 2 つの宛先はどちらも在る。比べる相手が origin/main であることだけを、その有無で確かめる。
			r.git(t, "update-ref", "refs/remotes/origin/integration/c-2", "HEAD")
			r.git(t, "update-ref", "-d", "refs/remotes/origin/main")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newGatePRRepo(t)
			setup(t, r)
			wantCalls(t, r.calls(t), "make gate")
		})
	}
}

// 手元の切り替え（環境変数かファイル）が有れば、宛先が main でも軽い検査にする。
func TestGatePR_TheLocalLightSwitchMakesAPullRequestToMainLight(t *testing.T) {
	t.Parallel()
	for name, on := range map[string]func(t *testing.T, r *gatePRRepo){
		"environment variable": func(_ *testing.T, r *gatePRRepo) { r.env = append(r.env, "FLYWHEEL_GATE_PR_LIGHT=1") },
		"file": func(t *testing.T, r *gatePRRepo) {
			writeGatePRFile(t, filepath.Join(r.config, "flywheel-dev", "gate-pr-light"), "", 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newGatePRRepo(t)
			r.upstream(t, "origin", "main")
			on(t, r)
			wantCalls(t, r.calls(t), "make fmt-check vet lint", "make build")
		})
	}
}

// フローの品質ゲートのステップは PR を作る前に回る（開いた PR が無く、作業ツリーのブランチに上流の設定も無い）。
// 渡された宛先（HARNESS_PR_BASE）が統合ブランチなら軽い検査にし、main ならフルにする。PR・上流より先に読む。
func TestGatePR_TheDestinationGivenByTheFlowDecidesBeforeAPullRequestExists(t *testing.T) {
	t.Parallel()
	noUpstream := func(t *testing.T, r *gatePRRepo) { r.git(t, "config", "--unset", "branch.feature/x.merge") }
	for name, c := range map[string]struct {
		base  string
		setup func(t *testing.T, r *gatePRRepo)
		want  []string
	}{
		"an integration branch without a pull request or an upstream": {"integration/c-1", noUpstream, []string{"make fmt-check vet lint", "make build"}},
		"main without a pull request or an upstream":                  {"main", noUpstream, []string{"make gate"}},
		"it wins over an open pull request to main": {"integration/c-1", func(t *testing.T, r *gatePRRepo) { r.setGH(t, "echo main") },
			[]string{"make fmt-check vet lint", "make build"}},
		"main wins over an upstream on an integration branch": {"main", func(*testing.T, *gatePRRepo) {}, []string{"make gate"}},
		"a value that is not a branch name is ignored":        {"--upload-pack=x", noUpstream, []string{"make gate"}},
		"an empty value is ignored":                           {"", func(*testing.T, *gatePRRepo) {}, []string{"make fmt-check vet lint", "make build"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newGatePRRepo(t)
			c.setup(t, r)
			r.env = append(r.env, "HARNESS_PR_BASE="+c.base)
			wantCalls(t, r.calls(t), c.want...)
		})
	}
}

func TestGatePR_AnOpenPullRequestToAnIntegrationBranchIsLight(t *testing.T) {
	t.Parallel()
	r := newGatePRRepo(t)
	r.upstream(t, "origin", "feature/x")
	r.setGH(t, `[ "$1 $2 $3 $4" = "pr list --head feature/x" ] && echo integration/c-1`)
	wantCalls(t, r.calls(t), "make fmt-check vet lint", "make build")
}

func TestGatePR_TheLightGateTestsTheChangedPackagesAndTheirDependents(t *testing.T) {
	t.Parallel()
	const m = "example.com/m/"
	for name, c := range map[string]struct {
		changed []string
		test    string
	}{
		"dependents include test imports": {[]string{"a/a.go"}, m + "a " + m + "b " + m + "c " + m + "d"},
		"a leaf":                          {[]string{"c/c.go"}, m + "c"},
		"an untracked file":               {[]string{"e/new.go"}, m + "e"},
		"a non-Go file next to a Go change belongs to its package": {[]string{"a/data.txt", "e/e.go"},
			m + "a " + m + "b " + m + "c " + m + "d " + m + "e"},
		"no Go file":      {[]string{"a/data.txt", "docs/x.md"}, ""},
		"go.mod":          {[]string{"go.mod"}, "./..."},
		"go.sum":          {[]string{"go.sum"}, "./..."},
		"Makefile":        {[]string{"Makefile"}, "./..."},
		".golangci.yml":   {[]string{".golangci.yml"}, "./..."},
		"the gate script": {[]string{"scripts/gate-pr.sh"}, "./..."},
		"a declaration":   {[]string{".claude-harness/quality-gate.json"}, "./..."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newGatePRRepo(t)
			for _, p := range c.changed {
				if p == "go.mod" {
					r.git(t, "commit", "-q", "--allow-empty", "-m", "x")
				}
				if p == "e/new.go" { // 追跡外の新しい Go のファイル
					writeGatePRFile(t, filepath.Join(r.dir, p), "package e\n", 0o644)
					continue
				}
				r.change(t, p)
			}
			want := []string{"make fmt-check vet lint", "make build"}
			if c.test != "" {
				want = []string{want[0], gatePRTest + c.test, want[1]}
			}
			wantCalls(t, r.calls(t), want...)
		})
	}
}

func TestGatePR_CommittedChangesSinceTheMergeBaseCount(t *testing.T) {
	t.Parallel()
	r := newGatePRRepo(t)
	r.change(t, "c/c.go")
	r.git(t, "commit", "-qam", "change c")
	wantCalls(t, r.calls(t), "make fmt-check vet lint", gatePRTest+"example.com/m/c", "make build")
}

// 統合ブランチに先に入った変更（別のタスクの PR で試し済み）は、軽い検査の差分に数えない。
func TestGatePR_ChangesAlreadyOnTheIntegrationBranchDoNotCount(t *testing.T) {
	t.Parallel()
	r := newGatePRRepo(t)
	r.git(t, "checkout", "-q", "-b", "integ", "main")
	r.change(t, "a/a.go")
	r.git(t, "commit", "-qam", "an earlier task")
	r.git(t, "update-ref", "refs/remotes/origin/integration/c-1", "HEAD")
	r.git(t, "checkout", "-q", "-B", "feature/x", "integ")
	r.upstream(t, "origin", "integration/c-1")
	r.change(t, "c/c.go")
	wantCalls(t, r.calls(t), "make fmt-check vet lint", gatePRTest+"example.com/m/c", "make build")
}

// 宛先が 2 つ以上なら origin/main と比べる（統合ブランチに先に入った変更も数える側に倒す）。
func TestGatePR_TwoDestinationsCompareWithMain(t *testing.T) {
	t.Parallel()
	r := newGatePRRepo(t)
	r.git(t, "checkout", "-q", "-b", "integ", "main")
	r.change(t, "a/a.go")
	r.git(t, "commit", "-qam", "an earlier task")
	r.git(t, "update-ref", "refs/remotes/origin/integration/c-1", "HEAD")
	r.git(t, "update-ref", "refs/remotes/origin/integration/c-2", "HEAD")
	r.git(t, "checkout", "-q", "-B", "feature/x", "integ")
	r.setGH(t, "echo integration/c-1; echo integration/c-2")
	r.change(t, "c/c.go")
	const m = "example.com/m/"
	wantCalls(t, r.calls(t), "make fmt-check vet lint", gatePRTest+m+"a "+m+"b "+m+"c "+m+"d", "make build")
}

func TestGatePR_TheUIGateAndE2ERunOnlyWhenWebChanges(t *testing.T) {
	t.Parallel()
	r := newGatePRRepo(t)
	r.change(t, "web/x.ts")
	wantCalls(t, r.calls(t), "make ui-check", "make fmt-check vet lint", "make build", "make e2e")
}

// タスク用の入口と、昇格時に実際に実行される宣言を確かめる。
func TestGateDeclarationsCallTheTaskAndPromotionGates(t *testing.T) {
	t.Parallel()
	read := func(name string, dst any) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", ".claude-harness", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatal(err)
		}
	}
	var quality struct{ Test, Rerun string }
	read("quality-gate.json", &quality)
	if quality.Test != "make gate-pr" || quality.Rerun != "make gate-pr-rerun" {
		t.Fatalf("unexpected quality gate: %+v", quality)
	}
	var promotion struct{ Command []string }
	read("promotion-gate.json", &promotion)
	if len(promotion.Command) < 2 || promotion.Command[0] != "sh" || promotion.Command[1] != "scripts/gate-pr.sh" {
		t.Fatalf("unexpected promotion gate: %v", promotion.Command)
	}
	r := newGatePRRepo(t)
	r.change(t, "c/c.go")
	r.git(t, "commit", "-qam", "integration")
	r.git(t, "checkout", "-q", "--detach")
	wantCalls(t, r.calls(t, promotion.Command[2:]...), "make fmt-check vet lint", gatePRTest+"example.com/m/c", "make build")
}

// ---- 回し直し（make gate-pr-rerun。flywheel#1901） ----

// rerunCalls は、go test が failing に挙げたパッケージで落ちる（ほかは ok を出す）ようにしてスクリプトを流し、
// 偽の make と go test の呼び出しと、スクリプトが成功で終わったかを返す。rerun が true なら回し直し（GATE_PR_RERUN=1）。
func (r *gatePRRepo) rerunCalls(t *testing.T, rerun bool, failing ...string) ([]string, bool) {
	t.Helper()
	_ = os.Remove(r.log)
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	// 偽の go test: 引数のパッケージごとに、failing にあれば FAIL、無ければ ok の行を出す（本物の go test の出力の形）。
	body := "#!/bin/sh\nif [ \"$1\" = test ]; then echo \"go $*\" >>'" + r.log + "'; rc=0\n" +
		"for a in \"$@\"; do case \"$a\" in example.com/*) case \" " + strings.Join(failing, " ") + " \" in *\" $a \"*) echo \"FAIL\t$a\t0.1s\"; rc=1 ;; *) echo \"ok  \t$a\t0.1s\" ;; esac ;; esac; done\n" +
		"exit $rc; fi\nexec '" + realGo + "' \"$@\"\n"
	writeGatePRFile(t, filepath.Join(r.bin, "go"), body, 0o755)
	cmd := exec.Command("/bin/sh", "scripts/gate-pr.sh")
	cmd.Dir, cmd.Env = r.dir, r.env
	if rerun {
		cmd.Env = append(append([]string{}, r.env...), "GATE_PR_RERUN=1")
	}
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			t.Fatalf("gate-pr.sh: %v\n%s", runErr, out)
		}
	}
	b, err := os.ReadFile(r.log)
	if err != nil {
		return nil, runErr == nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n"), runErr == nil
}

// 回し直しは、同じ中身に対して前に通った分（静的な検査と、ok を出したパッケージ）を飛ばし、落ちたパッケージだけを試す。
func TestGatePR_TheRerunTestsOnlyThePackagesThatDidNotPass(t *testing.T) {
	t.Parallel()
	const m = "example.com/m/"
	r := newGatePRRepo(t)
	r.change(t, "a/a.go")
	first, ok := r.rerunCalls(t, false, m+"c")
	if ok {
		t.Fatal("the first run must fail (package c fails)")
	}
	wantCalls(t, first, "make fmt-check vet lint", "go test -race -count=1 -timeout 40m "+m+"a "+m+"b "+m+"c "+m+"d")
	second, ok := r.rerunCalls(t, true)
	if !ok {
		t.Fatal("the rerun must pass once package c passes")
	}
	wantCalls(t, second, "go test -race -count=1 -timeout 40m "+m+"c", "make build")
	// 全部通った後の回し直しは、何も回さない。
	third, ok := r.rerunCalls(t, true)
	if !ok || len(third) != 0 {
		t.Fatalf("a rerun after everything passed ran %v (ok %v)", third, ok)
	}
}

// 中身が変わったら（直しが入ったら）、回し直しでも全部を回す。
func TestGatePR_TheRerunRunsEverythingWhenTheTreeChanged(t *testing.T) {
	t.Parallel()
	const m = "example.com/m/"
	r := newGatePRRepo(t)
	r.change(t, "a/a.go")
	if _, ok := r.rerunCalls(t, false, m+"c"); ok {
		t.Fatal("the first run must fail")
	}
	r.change(t, "a/a.go")
	got, ok := r.rerunCalls(t, true)
	if !ok {
		t.Fatal("the rerun must pass")
	}
	wantCalls(t, got, "make fmt-check vet lint", "go test -race -count=1 -timeout 40m "+m+"a "+m+"b "+m+"c "+m+"d", "make build")
}

// 回し直しでない実行は、前に通った分を使わない（いつも全部を回す）。前の結果が無い回し直しも、全部を回す。
func TestGatePR_OnlyARerunSkipsAndOnlyWithARecord(t *testing.T) {
	t.Parallel()
	const m = "example.com/m/"
	r := newGatePRRepo(t)
	r.change(t, "c/c.go")
	all := []string{"make fmt-check vet lint", "go test -race -count=1 -timeout 40m " + m + "c", "make build"}
	got, ok := r.rerunCalls(t, true)
	if !ok {
		t.Fatal("a rerun without a record must run and pass")
	}
	wantCalls(t, got, all...)
	got, ok = r.rerunCalls(t, false)
	if !ok {
		t.Fatal("the plain run must pass")
	}
	wantCalls(t, got, all...)
}

// 全パッケージを試す差分（go.mod など）の回し直しは、./... をパッケージの名前へ開いてから、通った分を外す。
func TestGatePR_TheRerunOfAllPackagesExpandsThePattern(t *testing.T) {
	t.Parallel()
	const m = "example.com/m/"
	r := newGatePRRepo(t)
	r.change(t, "go.mod")
	// 最初の実行は ./... のまま呼ぶので、偽の go test は ok の行を出さない。b だけを通った分として控えに足す。
	if _, ok := r.rerunCalls(t, false); !ok {
		t.Fatal("the first run must pass")
	}
	state := filepath.Join(r.dir, ".git", "gate-pr-state", "passed")
	writeGatePRFile(t, state, "stage:static\npkg:"+m+"b\n", 0o644)
	got, ok := r.rerunCalls(t, true)
	if !ok {
		t.Fatal("the rerun must pass")
	}
	wantCalls(t, got, "go test -race -count=1 -timeout 40m "+m+"a "+m+"c "+m+"d "+m+"e", "make build")
}

func TestGatePR_PromotionIncludesAllTasksSinceMain(t *testing.T) {
	t.Parallel()
	r := newGatePRRepo(t)
	r.change(t, "c/c.go")
	r.git(t, "commit", "-qam", "task one")
	r.git(t, "update-ref", "refs/remotes/origin/integration/c-1", "HEAD")
	r.change(t, "e/e.go")
	r.git(t, "commit", "-qam", "task two")
	r.git(t, "checkout", "-q", "--detach")
	wantCalls(t, r.calls(t, "--promotion"), "make fmt-check vet lint", gatePRTest+"example.com/m/c example.com/m/e", "make build")
}

func TestGatePR_PromotionUsesFullGateForRiskyOrUnknownChanges(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"internal/core/internal/store/migrations/0075_example.sql", "go.mod", "web/package-lock.json", "Makefile", "scripts/build.sh", "unknown/input.dat", "missing-main", "behind-main", "deleted-package"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			r := newGatePRRepo(t)
			switch path {
			case "missing-main":
				r.git(t, "update-ref", "-d", "refs/remotes/origin/main")
			case "behind-main":
				r.git(t, "commit", "--allow-empty", "-qm", "new main")
				r.git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
				r.git(t, "checkout", "-q", "--detach", "HEAD^")
			case "deleted-package":
				r.git(t, "rm", "e/e.go")
			default:
				writeGatePRFile(t, filepath.Join(r.dir, path), "changed\n", 0o644)
			}
			wantCalls(t, r.calls(t, "--promotion"), "make gate")
		})
	}
}
