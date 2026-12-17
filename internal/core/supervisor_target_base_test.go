package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// このファイルは、子の問いの答えの根拠に、対象のリポジトリの元のクローン（宣言の slots.base）を数えること（flywheel#2101）の試験。

// worktreeReposJSON は、元のクローンをストアの置き場の下に持つ、作業ツリーの形の 2 つのリポジトリの宣言（課題の対象は main-repo）。
func worktreeReposJSON() string {
	return strings.Replace(flowLaunchConnectorsJSON(""), flowLaunchRepos, `[
    {"name": "main-repo", "remote": "o/r", "default_branch": "main", "connector": "tool", "slots": {"provider": "worktree", "base": ".flywheel/repos/main-repo", "count": 2}},
    {"name": "other-repo", "remote": "o/s", "default_branch": "main", "connector": "tool", "slots": {"provider": "worktree", "base": ".flywheel/repos/other-repo", "count": 2}}
  ]`, 1)
}

// writeTargetBaseFiles は、対象・対象でないリポジトリの元のクローンと、そのほかの置き場のファイルを置く。
func (f *contractFixture) writeTargetBaseFiles(t *testing.T) {
	t.Helper()
	f.writeFile(t, ".flywheel/repos/main-repo/Makefile", "lint:")
	f.writeFile(t, ".flywheel/repos/main-repo/.git/config", "c")
	f.writeFile(t, ".flywheel/repos/other-repo/Makefile", "lint:")
	f.writeFile(t, ".flywheel/worktrees/main-repo/1/Makefile", "lint:")
	f.writeFile(t, ".flywheel/notes.md", "n")
	f.symlink(t, ".flywheel/repos/main-repo/link-notes.md", "../../notes.md")
	f.symlink(t, "docs/link-makefile", "../.flywheel/repos/main-repo/Makefile")
}

var targetBaseCases = []struct {
	name, basis string
	wantOK      bool
}{
	{"the target repository's base clone", ".flywheel/repos/main-repo/Makefile", true},
	{"a workspace link to a file in the base clone", "docs/link-makefile", true},
	{"a workspace file outside .flywheel/", "docs/a.md", true},
	{".git of the base clone", ".flywheel/repos/main-repo/.git/config", false},
	{"a missing file in the base clone", ".flywheel/repos/main-repo/none.go", false},
	{"the base clone directory itself", ".flywheel/repos/main-repo", false},
	{"a link in the base clone to another place of the store directory", ".flywheel/repos/main-repo/link-notes.md", false},
	{"another repository's base clone", ".flywheel/repos/other-repo/Makefile", false},
	{"a task's worktree", ".flywheel/worktrees/main-repo/1/Makefile", false},
	{"another place under .flywheel/", ".flywheel/notes.md", false},
}

// 品質ゲートが落ちた待ち（答える者が親。S3 で run_record_basis が真になった。AC-296f05f6 ほかは contract_quality_wait_test.go）: 対象のリポジトリの元のクローンだけを根拠にした答えは通り、
// 保留を作らずに答えを返す。置き場の下のほかの場所だけの根拠は、今までどおり不備としてオーナーの保留にする。
func TestTargetBase_QualityFailedWait(t *testing.T) {
	t.Parallel()
	for _, c := range targetBaseCases {
		t.Run(c.name, func(t *testing.T) {
			f := contractSVFixture(t, worktreeReposJSON())
			f.writeTargetBaseFiles(t)
			f.waitFor(t, ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "lint が落ちた [gate quality-failed, unit main]",
				Options: []string{"fix", "rerun", "abort"}, RunRecordBasis: true})
			f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("fix|" + c.basis))}})
			resumed, holds := len(f.client.resumes), f.count(t, `SELECT COUNT(*) FROM hold`)
			failed := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'failed' AND stop_kind = 'child_question'`)
			if c.wantOK && (resumed != 1 || holds != 0 || failed != 0) {
				t.Fatalf("resumes = %d holds = %d failed = %d, want the answer returned without a hold", resumed, holds, failed)
			}
			if !c.wantOK && (resumed != 0 || holds != 1 || failed != 1) {
				t.Fatalf("resumes = %d holds = %d failed = %d, want a rejected answer (one hold, one failed record)", resumed, holds, failed)
			}
		})
	}
}

// 任せられた人あてのゲートの答えでも、対象のリポジトリの元のクローンを根拠に数える。
func TestTargetBase_DelegatedGate(t *testing.T) {
	t.Parallel()
	for basis, wantHolds := range map[string]int64{".flywheel/repos/main-repo/Makefile": 0, ".flywheel/repos/other-repo/Makefile": 1} {
		f := contractSVFixture(t, worktreeReposJSON())
		f.writeTargetBaseFiles(t)
		f.agent.Autonomy = AutonomyDelegated
		f.waitFor(t, deviationAction("逸脱"))
		f.client.resumeFn = func([]string) ContractLaunchOutput { return gateResolvedOut(ContractStateRunning, true, nil) }
		f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "案 A で進める", basis))}})
		if holds := f.count(t, `SELECT COUNT(*) FROM hold`); holds != wantHolds {
			t.Errorf("basis %s: holds = %d, want %d", basis, holds, wantHolds)
		}
	}
}

// 委譲の報告の問いの答えでも、その委譲の対象のリポジトリの元のクローンを根拠に数える。
func TestTargetBase_DelegationReportQuestions(t *testing.T) {
	t.Parallel()
	for _, c := range targetBaseCases {
		t.Run(c.name, func(t *testing.T) {
			f := contractSVFixture(t, worktreeReposJSON())
			f.writeTargetBaseFiles(t)
			ch, err := f.s.GetChallenge(context.Background(), f.cid)
			if err != nil {
				t.Fatal(err)
			}
			dc := &delegationContext{Challenge: ch.Challenge, Repo: f.conn.Repos[0]}
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("x|" + c.basis))}}
			route, err := f.s.routeQuestionsToSupervisor(context.Background(), dc, &DelegationReport{Questions: []DelegationQuestion{{Text: "q"}}},
				&childQuestionEnv{In: DelegateInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Judgment: r, CycleID: f.cycle(t, 300)}})
			if err != nil {
				t.Fatal(err)
			}
			if route.Answered != c.wantOK {
				t.Fatalf("Answered = %v (%+v), want %v", route.Answered, route.Escalation, c.wantOK)
			}
		})
	}
}

// 作業ディレクトリから対象のリポジトリを決める: 宣言の元のクローンと同じ場所だけ。作業用クローンの形・記録の無い実行・宣言の外は無し。
func TestTargetBaseOfWorkDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	conn := &ConnectorsDeclaration{Repos: []ConnectorRepo{
		{Name: "clone", Slots: ConnectorRepoSlots{Provider: "clone", Paths: []string{"slot1"}}},
		{Name: "wt", Slots: ConnectorRepoSlots{Provider: "worktree", Base: ".flywheel/repos/wt"}},
	}}
	for workDir, want := range map[string]string{
		filepath.Join(root, ".flywheel", "repos", "wt"):        ".flywheel/repos/wt",
		filepath.Join(root, ".flywheel", "repos", "wt", "sub"): "",
		filepath.Join(root, "slot1"):                           "",
		root:                                                   "",
		"":                                                     "",
	} {
		if got := targetBaseOfWorkDir(root, conn, workDir); got != want {
			t.Errorf("targetBaseOfWorkDir(%q) = %q, want %q", workDir, got, want)
		}
	}
	if got := targetBaseOfWorkDir(root, nil, filepath.Join(root, ".flywheel", "repos", "wt")); got != "" {
		t.Errorf("without a declaration = %q, want none", got)
	}
}

// 元のクローンの中のリンクで、解決した先がワークスペースの外のものは数えない。
func TestTargetBase_LinkOutsideTheWorkspaceIsNotCounted(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), filepath.Join(t.TempDir(), "o.txt")
	base := filepath.Join(root, ".flywheel", "repos", "r")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("o"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "link.txt")); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	if targetBaseBasisCounts(root, ".flywheel/repos/r", ".flywheel/repos/r/link.txt") {
		t.Error("a link that leaves the workspace must not count")
	}

	// 絶対パスの `..` は、リンクを解決する前に畳まない。畳むと、外の場所や存在しない場所が、元のクローンの Makefile に見える。
	if err := os.WriteFile(filepath.Join(base, "Makefile"), []byte("lint:"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(base, "dir")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{base + "/dir/../Makefile", base + "/missing/../Makefile"} {
		if targetBaseBasisCounts(root, ".flywheel/repos/r", p) {
			t.Errorf("child basis %s must not count", p)
		}
		if specBasisCounts(root, specBasisScope{TargetBase: ".flywheel/repos/r"}, p) {
			t.Errorf("spec basis %s must not count", p)
		}
	}
	if !targetBaseBasisCounts(root, ".flywheel/repos/r", base+"/Makefile") {
		t.Error("the absolute path of a file in the base clone must count (the control)")
	}
}
