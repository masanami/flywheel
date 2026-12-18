package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gitadapter "github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/core"
)

// このファイルは M5 S1 の cycle の最後の段 backup（docs/features/m5-tom-migration-and-switchover.md
// §書き出しと記憶のコミット・S5）を、実物の git で検証する。書き出しはコミットしない。core の分岐は internal/core/cycle_backup_test.go が持つ。

func backupGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	env := append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// backupWorkspace は Git の作業ツリーにした、position を持つワークスペースを返す。
func backupWorkspace(t *testing.T) string {
	t.Helper()
	// adapter が起動する git も identity を必要とする（CI には無い）ので、プロセスの環境に置く。
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
	} {
		t.Setenv(k, v)
	}
	ws := setupWorkspaceWithPosition(t)
	backupGit(t, ws, "init", "-q")
	backupGit(t, ws, "add", "-A")
	backupGit(t, ws, "commit", "-q", "-m", "base")
	return ws
}

func backupPhaseOf(t *testing.T, ws string) map[string]any {
	t.Helper()
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")
	createTitled(t, ws, "t") // 進められるものが無いと周は始まらない
	doc := cycleDoc(t, ws)
	phases := doc["phases"].([]any)
	last := phases[len(phases)-1].(map[string]any)
	if last["phase"] != "backup" {
		t.Fatalf("last phase = %v, want backup", last)
	}
	return last["result"].(map[string]any)
}

func TestCycle_Backup_CommitsNothingForTheExportAndLeavesOtherChangesAlone(t *testing.T) {
	ws := backupWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, "staged.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	backupGit(t, ws, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(ws, "untracked.txt"), []byte("u"), 0o644); err != nil {
		t.Fatal(err)
	}
	head0 := backupGit(t, ws, "rev-parse", "HEAD")
	// push 先を設定しても、段は push しない。
	bare := filepath.Join(t.TempDir(), "bare.git")
	backupGit(t, ws, "init", "-q", "--bare", bare)
	backupGit(t, ws, "remote", "add", "origin", bare)

	res := backupPhaseOf(t, ws)

	if res["outcome"] != "ignored" || res["commit"] != nil {
		t.Fatalf("result = %v, want ignored without a commit", res)
	}
	if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head0 {
		t.Errorf("HEAD moved to %s", got)
	}
	if st := backupGit(t, ws, "status", "--porcelain"); !strings.Contains(st, "A  staged.txt") || !strings.Contains(st, "?? untracked.txt") {
		t.Errorf("status after backup = %q, want staged.txt still staged and untracked.txt untouched", st)
	}
	if refs := backupGit(t, ws, "ls-remote", "origin"); refs != "" {
		t.Errorf("remote refs = %q, want none (backup must not push)", refs)
	}
}

func TestCycle_Backup_CommitsOnlyTheDeclaredMemoryDir(t *testing.T) {
	ws := backupWorkspace(t)
	writeAgentJSONForTest(t, ws, `{"position_file": "position.md", "memory_dir": "mem"}`)
	if err := os.MkdirAll(filepath.Join(ws, "mem"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "mem", "a.md"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := backupPhaseOf(t, ws)

	head := backupGit(t, ws, "rev-parse", "HEAD")
	if res["outcome"] != "ignored" || res["commit"] != head {
		t.Fatalf("result = %v, want ignored with commit HEAD %s", res, head)
	}
	files := strings.Fields(backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"))
	if len(files) != 1 || files[0] != "mem/a.md" {
		t.Errorf("committed files = %v, want only mem/a.md", files)
	}
	if subj := backupGit(t, ws, "log", "-1", "--format=%s"); subj != "chore(flywheel): backup Y-1" {
		t.Errorf("subject = %q", subj)
	}
}

func TestCycle_Backup_IgnoredExportIsNotCommitted(t *testing.T) {
	ws := backupWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte(".flywheel/export.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backupGit(t, ws, "add", ".gitignore")
	backupGit(t, ws, "commit", "-q", "-m", "ignore export")
	head := backupGit(t, ws, "rev-parse", "HEAD")

	res := backupPhaseOf(t, ws)

	if res["outcome"] != "ignored" || res["commit"] != nil || res["detail"] == nil {
		t.Errorf("result = %v, want ignored, no commit, with detail", res)
	}
	if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
}

func TestCycle_Backup_FailingHookIsFailedAndTheCycleStillSucceeds(t *testing.T) {
	ws := backupWorkspace(t)
	// コミットするのは記憶の置き場の差だけなので、差を作る。
	writeAgentJSONForTest(t, ws, `{"position_file": "position.md", "memory_dir": "mem"}`)
	backupGit(t, ws, "add", "-A")
	backupGit(t, ws, "commit", "-q", "-m", "agent")
	if err := os.MkdirAll(filepath.Join(ws, "mem"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "mem", "a.md"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(ws, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho nope >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	res := backupPhaseOf(t, ws) // cycleDoc は終了コード 0 でなければ失敗する

	if d, _ := res["detail"].(string); res["outcome"] != "failed" || d == "" {
		t.Errorf("result = %v, want failed with a non-empty detail", res)
	}
}

func TestCycle_Backup_SecondCycleStillCommitsNothingBecauseTheExportIsNotCommitted(t *testing.T) {
	ws := backupWorkspace(t)
	first := backupPhaseOf(t, ws)
	second := backupPhaseOf(t, ws)
	if first["outcome"] != "ignored" || second["outcome"] != "ignored" || first["commit"] != nil || second["commit"] != nil {
		t.Errorf("first = %v, second = %v, want ignored without a commit both times", first, second)
	}
}

// ストアと記憶が変わらない 2 回目の段はコミットを作らない（実物の git）。
func TestBackup_UnchangedAgainstRealGit(t *testing.T) {
	ws := backupWorkspace(t)
	backupPhaseOf(t, ws) // 1 回目: ignored
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	// cycle が backup の後に足した作業ログの行を含めて、まず書き出してコミットし直す。
	st.BackupWorkspace(context.Background(), gitadapter.NewWorkspace(), &core.AgentDeclaration{}, "Y-8")
	res := st.BackupWorkspace(context.Background(), gitadapter.NewWorkspace(), &core.AgentDeclaration{}, "Y-9")
	if res.Outcome != core.BackupIgnored || res.Commit != "" {
		t.Errorf("second backup = %+v, want ignored without a commit", res)
	}
}

// AC-25: 書き出しに差が無く memory_dir だけに差があるとき、記憶だけをコミットする（実物の git）。
func TestBackup_CommitsOnlyTheMemoryDirAgainstRealGit(t *testing.T) {
	ws := backupWorkspace(t)
	backupPhaseOf(t, ws)
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	// cycle が backup の後に足した作業ログの行を含めて書き出しを確定させる。
	st.BackupWorkspace(context.Background(), gitadapter.NewWorkspace(), &core.AgentDeclaration{}, "Y-8")
	st.BackupWorkspace(context.Background(), gitadapter.NewWorkspace(), &core.AgentDeclaration{}, "Y-9")
	if err := os.MkdirAll(filepath.Join(ws, "mem"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "mem", "a.md"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := st.BackupWorkspace(context.Background(), gitadapter.NewWorkspace(), &core.AgentDeclaration{MemoryDir: "mem", MemoryDirDeclared: true}, "Y-10")
	if res.Outcome != core.BackupIgnored || res.Commit == "" {
		t.Fatalf("result = %+v, want ignored with the memory commit", res)
	}
	if files := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); files != "mem/a.md" {
		t.Errorf("committed files = %q, want only mem/a.md", files)
	}
}

// 記憶だけのコミットを cycle を通して確かめる。書き出しは周ごとに作業ログの行が増えて必ず変わるため、
// 書き出しを .gitignore で除外して記憶だけに差がある周を作る（outcome は ignored で commit を持つ）。
func TestCycle_Backup_CommitsOnlyTheMemoryDirWhenTheExportIsIgnored(t *testing.T) {
	ws := backupWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte(".flywheel/export.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backupGit(t, ws, "add", ".gitignore")
	backupGit(t, ws, "commit", "-q", "-m", "ignore export")
	writeAgentJSONForTest(t, ws, `{"position_file": "position.md", "memory_dir": "mem"}`)
	backupGit(t, ws, "add", "-A")
	backupGit(t, ws, "commit", "-q", "-m", "agent")
	if err := os.MkdirAll(filepath.Join(ws, "mem"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "mem", "a.md"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := backupPhaseOf(t, ws)

	head := backupGit(t, ws, "rev-parse", "HEAD")
	if res["outcome"] != "ignored" || res["commit"] != head || res["detail"] == nil {
		t.Fatalf("result = %v, want ignored with commit HEAD %s and a detail", res, head)
	}
	if files := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); files != "mem/a.md" {
		t.Errorf("committed files = %q, want only mem/a.md", files)
	}
}

// AC-37: .flywheel/export.json の場所にディレクトリがあると書き出しに失敗し、backup は failed で
// detail を持つ。cycle の終了コードは 0 のまま。
func TestCycle_Backup_ExportPathIsADirectoryIsFailed(t *testing.T) {
	ws := backupWorkspace(t)
	if err := os.MkdirAll(filepath.Join(ws, ".flywheel", "export.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	head := backupGit(t, ws, "rev-parse", "HEAD")

	res := backupPhaseOf(t, ws) // cycleDoc は終了コード 0 でなければ失敗する

	if d, _ := res["detail"].(string); res["outcome"] != "failed" || d == "" || res["commit"] != nil {
		t.Errorf("result = %v, want failed with a non-empty detail and no commit", res)
	}
	if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
}

// --- 書き出しを Git に入れない（S5・flywheel#2103）-------------------------------------------------

func readFileForBackupTest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// exportCommitCount は、書き出しに触れたコミット（全ブランチ）の数。
func exportCommitCount(t *testing.T, ws string) int {
	t.Helper()
	return len(strings.Fields(backupGit(t, ws, "log", "--all", "--format=%H", "--", ".flywheel/export.json")))
}

// 新しく作ったワークスペースでは、書き出しが Git の除外の対象で、cycle を続けて 2 回回しても書き出しをコミットしない。
// 段は .flywheel/.gitignore を書き換えない。
func TestCycle_Backup_NewWorkspaceIgnoresAndNeverCommitsTheExport(t *testing.T) {
	ws := backupWorkspace(t)
	if got := backupGit(t, ws, "check-ignore", ".flywheel/export.json"); got != ".flywheel/export.json" {
		t.Fatalf("check-ignore = %q, want a match", got)
	}
	ignorePath := filepath.Join(ws, ".flywheel", ".gitignore")
	ignoreBefore := readFileForBackupTest(t, ignorePath)
	head := backupGit(t, ws, "rev-parse", "HEAD")
	for i := 0; i < 2; i++ {
		res := backupPhaseOf(t, ws)
		if res["outcome"] != "ignored" || res["commit"] != nil {
			t.Fatalf("cycle %d: result = %v, want ignored without a commit", i+1, res)
		}
		if _, err := os.Stat(filepath.Join(ws, ".flywheel", "export.json")); err != nil {
			t.Fatalf("cycle %d: export file: %v", i+1, err)
		}
	}
	if n := exportCommitCount(t, ws); n != 0 {
		t.Errorf("commits touching the export = %d, want 0", n)
	}
	if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
	if got := readFileForBackupTest(t, ignorePath); got != ignoreBefore {
		t.Errorf(".flywheel/.gitignore changed: %q -> %q", ignoreBefore, got)
	}
}

type exportGitState struct {
	name string
	// setup は、書き出しをその状態にする（コミットまで行う）。
	setup func(t *testing.T, ws string)
	// tracked は、書き出しを追跡しているか。
	tracked bool
}

// exportGitStates は、書き出しが「追跡している（除外の行なし）」「追跡している（除外の行あり）」
// 「追跡していないが除外の対象でもない（!export.json）」の 3 つの状態にあるワークスペースを作る。
func exportGitStates() []exportGitState {
	const rel = ".flywheel/export.json"
	ignoreRel := filepath.Join(".flywheel", ".gitignore")
	dropExportLine := func(t *testing.T, ws string) {
		t.Helper()
		p := filepath.Join(ws, ignoreRel)
		var keep []string
		for _, l := range strings.Split(readFileForBackupTest(t, p), "\n") {
			if l != "export.json" {
				keep = append(keep, l)
			}
		}
		if err := os.WriteFile(p, []byte(strings.Join(keep, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	trackExport := func(t *testing.T, ws string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ws, rel), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		backupGit(t, ws, "add", "-f", ".flywheel/.gitignore", rel)
		backupGit(t, ws, "commit", "-q", "-m", "track export")
	}
	return []exportGitState{
		{name: "tracked_without_ignore_line", tracked: true, setup: func(t *testing.T, ws string) {
			dropExportLine(t, ws)
			trackExport(t, ws)
		}},
		{name: "tracked_with_ignore_line", tracked: true, setup: func(t *testing.T, ws string) {
			dropExportLine(t, ws)
			trackExport(t, ws)
			p := filepath.Join(ws, ignoreRel)
			if err := os.WriteFile(p, []byte(readFileForBackupTest(t, p)+"export.json\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			backupGit(t, ws, "commit", "-q", "-am", "add ignore line")
		}},
		{name: "untracked_and_not_ignored", tracked: false, setup: func(t *testing.T, ws string) {
			p := filepath.Join(ws, ignoreRel)
			if err := os.WriteFile(p, []byte(readFileForBackupTest(t, p)+"!export.json\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			backupGit(t, ws, "commit", "-q", "-am", "unignore export")
		}},
	}
}

// 追跡している・除外されている・どちらでもない、のどの状態でも、cycle は書き出しをコミットせず（outcome は ignored）、
// 追跡から外さず、既存のコミットを書き換えず、.flywheel/.gitignore を変えない。memory_dir の差だけはコミットする。
func TestCycle_Backup_NeverCommitsTheExportWhetherTrackedIgnoredOrNeither(t *testing.T) {
	for _, st := range exportGitStates() {
		t.Run(st.name, func(t *testing.T) {
			ws := backupWorkspace(t)
			writeAgentJSONForTest(t, ws, `{"position_file": "position.md", "memory_dir": "mem"}`)
			st.setup(t, ws)
			backupGit(t, ws, "add", "-A")
			backupGit(t, ws, "commit", "-q", "--allow-empty", "-m", "agent")
			ignorePath := filepath.Join(ws, ".flywheel", ".gitignore")
			ignoreBefore := readFileForBackupTest(t, ignorePath)
			head := backupGit(t, ws, "rev-parse", "HEAD")
			commitsBefore := exportCommitCount(t, ws)

			// 差が無い周: 2 回続けても書き出しのコミットは増えない。
			for i := 0; i < 2; i++ {
				res := backupPhaseOf(t, ws)
				if res["outcome"] != "ignored" || res["commit"] != nil {
					t.Fatalf("cycle %d: result = %v, want ignored without a commit", i+1, res)
				}
			}
			if got := backupGit(t, ws, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved to %s", got)
			}
			if n := exportCommitCount(t, ws); n != commitsBefore {
				t.Errorf("commits touching the export: %d -> %d", commitsBefore, n)
			}

			// memory_dir に差がある周: その下のパスだけのコミットが 1 つできる（追跡している書き出しの差は含めない）。
			if err := os.MkdirAll(filepath.Join(ws, "mem"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ws, "mem", "a.md"), []byte("m"), 0o644); err != nil {
				t.Fatal(err)
			}
			res := backupPhaseOf(t, ws)
			newHead := backupGit(t, ws, "rev-parse", "HEAD")
			if res["outcome"] != "ignored" || res["commit"] != newHead {
				t.Fatalf("result = %v, want ignored with commit HEAD %s", res, newHead)
			}
			if files := backupGit(t, ws, "show", "--name-only", "--format=", "HEAD"); files != "mem/a.md" {
				t.Errorf("committed files = %q, want only mem/a.md", files)
			}
			if n := backupGit(t, ws, "rev-list", "--count", head+"..HEAD"); n != "1" {
				t.Errorf("new commits = %s, want 1", n)
			}
			if got := readFileForBackupTest(t, ignorePath); got != ignoreBefore {
				t.Errorf(".flywheel/.gitignore changed: %q -> %q", ignoreBefore, got)
			}
			if st.tracked && !strings.Contains(backupGit(t, ws, "ls-files"), ".flywheel/export.json") {
				t.Error("the export is no longer tracked")
			}
		})
	}
}

// cycle・update（の .gitignore を足す段）・migrate のそれぞれの後に、書き出しは追跡されたままで、前の HEAD が後の HEAD の祖先か同じである。
// update と migrate は、打ち消した行が無ければ export.json の行を足す。
func TestCycleUpdateMigrate_NeverUntrackTheExportNorRewriteHistory(t *testing.T) {
	for _, st := range exportGitStates() {
		if !st.tracked {
			continue
		}
		t.Run(st.name, func(t *testing.T) {
			ws := backupWorkspace(t)
			st.setup(t, ws)
			check := func(op string) {
				t.Helper()
				before := backupGit(t, ws, "rev-parse", "HEAD")
				switch op {
				case "cycle":
					backupPhaseOf(t, ws)
				case "update":
					for _, r := range core.AddFleetGitignoreLines(context.Background(), []core.FleetWorkspace{{Path: ws}}) {
						if r.Err != nil {
							t.Fatal(r.Err)
						}
					}
				case "migrate":
					if code, _, stderr := runCLIForMigrateTest(t, "migrate", "--workspace", ws, "--json"); code != 0 {
						t.Fatalf("migrate exit = %d: %s", code, stderr)
					}
				}
				if !slices.Contains(strings.Fields(backupGit(t, ws, "ls-files")), ".flywheel/export.json") {
					t.Errorf("%s: the export is no longer tracked", op)
				}
				after := backupGit(t, ws, "rev-parse", "HEAD")
				if before != after {
					backupGit(t, ws, "merge-base", "--is-ancestor", before, after) // 祖先でなければ失敗する
				}
			}
			check("cycle")
			check("update")
			check("migrate")
			check("cycle")
			if !strings.Contains(readFileForBackupTest(t, filepath.Join(ws, ".flywheel", ".gitignore")), "export.json\n") {
				t.Error("update/migrate did not add the export.json line")
			}
		})
	}
}
