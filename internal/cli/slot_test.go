package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは #101（親要件チケット #98 §実行スロット・§プロバイダ worktree）の受入基準を、
// 実物の git リポジトリ・実ストア・実際の adapter（internal/adapters/git）を core へ渡す
// 組み立て（CLI が担う結線）を通して、`run`・`status`・`slot clear` で検証する
// （AC-228・278・283〜296）。偽の claude／git／gh は PATH の先頭に置く実行ファイルで、
// 本物の claude・gh・harness は起動しない。

func slotGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	exe, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git is required: %v", err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := combinedOutputRetrySignal(func() *exec.Cmd {
		cmd := exec.Command(exe, args...)
		cmd.Dir = dir
		cmd.Env = env
		return cmd
	})
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// slotClone は dir に main のコミットが 1 つある clean なクローン（origin = url）を作る。
func slotClone(t *testing.T, dir, url string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	slotGit(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	slotGit(t, dir, "add", "f.txt")
	slotGit(t, dir, "commit", "-q", "-m", "init")
	if url != "" {
		slotGit(t, dir, "remote", "add", "origin", url)
	}
}

// needsAttentionSlots は needs_attention のスロット（理由を含む）を core の公開の読み取りで返す。
func needsAttentionSlots(t *testing.T, ws string) []core.SlotAttention {
	t.Helper()
	s, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatalf("OpenWorkspace: %v", err)
	}
	defer func() { _ = s.Close() }()
	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatalf("GetOverviewFor: %v", err)
	}
	return ov.NeedsHumanSlots
}

// useWorktreeSlots は run のワークスペースの direct-repo の宣言を、slot-d を元のクローンにする
// worktree のスロット count 本（既定ブランチは defaultBranch）へ替える。
func useWorktreeSlots(t *testing.T, ws, defaultBranch string, count int) {
	t.Helper()
	conn := strings.Replace(runConnectorsFixture, `"remote": "o/direct", "default_branch": "main"`,
		fmt.Sprintf(`"remote": "o/direct", "default_branch": %q`, defaultBranch), 1)
	conn = strings.Replace(conn, `"slots": {"provider": "clone", "paths": ["slot-d"]}`,
		fmt.Sprintf(`"slots": {"provider": "worktree", "base": "slot-d", "count": %d}`, count), 1)
	writeConnectorsJSONForTest(t, ws, conn)
}

// requireRunSlotUnavailable は、課題を作って `run` し、使えるスロットが無いために断られることと、
// SL-1 が割り当てられずに needs_attention になることを確かめて、その理由を返す。
func requireRunSlotUnavailable(t *testing.T, ws string) string {
	t.Helper()
	id := newInProgressForRun(t, ws, nil)
	requireJSONErrorEnvelope(t, []string{"run", id, "--workspace", ws}, 1, CodeSlotUnavailable)
	slots := needsAttentionSlots(t, ws)
	if len(slots) != 1 || slots[0].SlotID != "SL-1" || slots[0].RunID != nil || slots[0].Reason == "" {
		t.Fatalf("needs_attention slots = %+v, want SL-1 with a reason and no run", slots)
	}
	return slots[0].Reason
}

// 偽の gh を PATH の先頭に置き、呼ばれたら印を残す（検査がネットワークを使わないことの確認）。
func installTripwireGH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "gh-called")
	script := "#!/bin/sh\necho called >> '" + marker + "'\nexit 1\n"
	if err := writeExecutable(filepath.Join(dir, "gh"), []byte(script)); err != nil {
		t.Fatal(err)
	}
	addToolDir(t, dir)
	return marker
}

// AC-283〜285・M3P47: origin の URL の各形（https・scp・ssh × .git の有無）を正規化し、大文字小文字を
// 無視して宣言の remote と一致とみなす。違う名前は割り当てずに needs_attention
// （未コミットの変更は TestRun_DirtySlot_NeedsAttentionAndSlotUnavailable）。
func TestSlotAssignment_OriginFormsAndPreAssignmentChecks_RealGit(t *testing.T) {
	parallelTools(t, true) // 製品側の git の起動（adapter）はやり直せず、並列の負荷で稀にシグナルで終わるため並列にしない
	marker := installTripwireGH(t)
	forms := []string{
		"https://github.com/o/DIRECT", "https://github.com/o/DIRECT.git",
		"git@github.com:O/direct", "git@github.com:o/direct.git",
		"ssh://git@github.com/O/Direct", "ssh://git@github.com/O/Direct.git",
	}
	for _, url := range forms {
		t.Run(url, func(t *testing.T) {
			ws := setupRunWorkspace(t)
			slotGit(t, filepath.Join(ws, "slot-d"), "remote", "set-url", "origin", url)
			id := newInProgressForRun(t, ws, nil)
			putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{delegateRoute("completed"), j3Route("b")}, "")
			runJSON(t, ws, "run", id)
			if runs := delegateRunsOf(t, ws); len(runs) != 1 || runs[0]["result"] != "succeeded" {
				t.Errorf("delegate runs = %v, want one succeeded run", runs)
			}
		})
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("gh was called while assigning the slot (the pre-assignment checks must not use the network)")
	}

	t.Run("origin mismatch", func(t *testing.T) {
		ws := setupRunWorkspace(t)
		slotGit(t, filepath.Join(ws, "slot-d"), "remote", "set-url", "origin", "git@github.com:o/other.git")
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{delegateRoute("completed"), j3Route("b")}, "")
		if reason := requireRunSlotUnavailable(t, ws); !strings.Contains(reason, "declared remote") {
			t.Errorf("reason = %q", reason)
		}
		doc := runJSON(t, ws, "status")
		slots := doc["needs_human"].(map[string]any)["slots"].([]any)
		if len(slots) != 1 {
			t.Fatalf("needs_human.slots = %v, want 1 entry", slots)
		}
	})
}

// AC-278: clone のパスが無いスロットは needs_attention（理由はパスが無いこと）で status に出て、
// ディレクトリは作られない。slot clear で戻せる。
func TestSlotClone_MissingPathAppearsInStatusAndClearReturnsItToIdle(t *testing.T) {
	parallelTools(t, false)
	ws := setupRunWorkspace(t)
	gone := filepath.Join(ws, "slot-d")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{delegateRoute("completed"), j3Route("b")}, "")
	if reason := requireRunSlotUnavailable(t, ws); !strings.Contains(reason, "does not exist") {
		t.Errorf("reason = %q", reason)
	}
	if _, err := os.Stat(gone); err == nil {
		t.Error("flywheel created the clone's directory")
	}

	doc := runJSON(t, ws, "status")
	slots := doc["needs_human"].(map[string]any)["slots"].([]any)
	if len(slots) != 1 {
		t.Fatalf("needs_human.slots = %v", slots)
	}
	e := slots[0].(map[string]any)
	if e["slot_id"] != "SL-1" || e["repo"] != "direct-repo" || e["path"] != gone || e["run_id"] != nil || e["stalled"] != false || e["wait_started_at"] == nil || len(e) != 6 {
		t.Errorf("slot entry = %v", e)
	}

	// slot clear: 端末でなくても成功し（runJSON の標準入力は端末でない）、作業ログを残さない。
	before := len(runJSON(t, ws, "log")["activities"].([]any))
	out := runJSON(t, ws, "slot", "clear", "SL-1")
	slot := out["slot"].(map[string]any)
	if slot["slot_id"] != "SL-1" || slot["state"] != "idle" {
		t.Errorf("slot clear output = %v", out)
	}
	doc = runJSON(t, ws, "status")
	if got := doc["needs_human"].(map[string]any)["slots"].([]any); len(got) != 0 {
		t.Errorf("needs_human.slots after clear = %v, want []", got)
	}
	if after := len(runJSON(t, ws, "log")["activities"].([]any)); after != before {
		t.Errorf("activity log has %d entries after slot clear, want %d", after, before)
	}
}

func TestSlotClear_ErrorsMapToCLIErrorCodes(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	requireJSONErrorEnvelope(t, []string{"slot", "clear", "SL-9", "--workspace", ws}, 1, CodeNotFound)
	idle := coretest.InsertSlot(t, ws, "r", "clone", filepath.Join(ws, "c"), "idle", "")
	requireJSONErrorEnvelope(t, []string{"slot", "clear", fmt.Sprintf("SL-%d", idle), "--workspace", ws}, 1, CodeInvalidTransition)
	requireJSONErrorEnvelope(t, []string{"slot", "clear", "--workspace", ws}, 2, CodeUsageError)
}

func TestStatus_NeedsHumanSlotsTextShowsSlot(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	coretest.InsertSlot(t, ws, "r", "clone", filepath.Join(ws, "c"), "needs_attention", "the slot path does not exist")
	var stdout, stderr strings.Builder
	code := runWithLookPath([]string{"status", "--workspace", ws}, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
	if code != 0 {
		t.Fatalf("exit = %d (%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "SL-1") || !strings.Contains(stdout.String(), "the slot path does not exist") {
		t.Errorf("status text = %q", stdout.String())
	}
}

// AC-288〜293: worktree の払い出し（実物の git）。初回の割り当てで作成し、次の委譲は作り直さず
// 同じパスを使い回す（count 本の行と、使用中のスロットを選ばないことは core の試験）。
func TestSlotWorktree_ProvisioningAndReuse_RealGit(t *testing.T) {
	parallelTools(t, true)
	ws := setupRunWorkspace(t)
	useWorktreeSlots(t, ws, "main", 3)
	base := filepath.Join(ws, "slot-d")
	cwdLog := filepath.Join(t.TempDir(), "cwd.log")
	child := delegateRoute("completed")
	child.ShellBefore = "pwd -P >> " + shellSingleQuote(cwdLog)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{child, j3Route("b")}, "")

	runJSON(t, ws, "run", newInProgressForRun(t, ws, nil))
	runJSON(t, ws, "run", newInProgressForRun(t, ws, nil))

	wantPath, err := filepath.EvalSymlinks(filepath.Join(ws, ".flywheel", "worktrees", "direct-repo", "SL-1"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cwdLog)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(strings.TrimSpace(string(data)), "\n"); len(got) != 2 || got[0] != wantPath || got[1] != wantPath {
		t.Errorf("delegations ran in %q, want %s twice", got, wantPath)
	}
	list := slotGit(t, base, "worktree", "list", "--porcelain")
	head := slotGit(t, base, "rev-parse", "refs/heads/main")
	var block string
	for _, b := range strings.Split(list, "\n\n") {
		if strings.Contains(b, "SL-1") {
			block = b
		}
	}
	if !strings.Contains(block, "HEAD "+head) || !strings.Contains(block, "detached") {
		t.Errorf("worktree list lacks a detached SL-1 at %s:\n%s", head, list)
	}
	if n := strings.Count(list, "worktree "); n != 2 {
		t.Errorf("worktrees = %d (including the base), want 2:\n%s", n, list)
	}
}

func TestSlotWorktree_ProvisioningFailuresMarkNeedsAttention_RealGit(t *testing.T) {
	parallelTools(t, true)
	t.Run("default branch ref is missing", func(t *testing.T) {
		ws := setupRunWorkspace(t)
		useWorktreeSlots(t, ws, "trunk", 1)
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{delegateRoute("completed"), j3Route("b")}, "")
		requireRunSlotUnavailable(t, ws)
	})
	t.Run("the slot path is a file", func(t *testing.T) {
		ws := setupRunWorkspace(t)
		useWorktreeSlots(t, ws, "main", 1)
		blocker := filepath.Join(ws, ".flywheel", "worktrees", "direct-repo", "SL-1")
		if err := os.MkdirAll(filepath.Dir(blocker), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(blocker, []byte("file"), 0o644); err != nil {
			t.Fatal(err)
		}
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{delegateRoute("completed"), j3Route("b")}, "")
		requireRunSlotUnavailable(t, ws)
	})
	t.Run("the .git pointer points at another worktree", func(t *testing.T) {
		ws := setupRunWorkspace(t)
		useWorktreeSlots(t, ws, "main", 1)
		base := filepath.Join(ws, "slot-d")
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{delegateRoute("completed"), j3Route("b")}, "")
		runJSON(t, ws, "run", newInProgressForRun(t, ws, nil)) // SL-1 を払い出す
		// SL-1 のポインタを別の作業ツリーの管理ディレクトリへ向ける。
		slotGit(t, base, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "other"), "main")
		other := filepath.Join(base, ".git", "worktrees", "other")
		if _, err := os.Stat(other); err != nil {
			t.Fatalf("no admin dir for the other worktree: %v", err)
		}
		pointer := filepath.Join(ws, ".flywheel", "worktrees", "direct-repo", "SL-1", ".git")
		if err := os.WriteFile(pointer, []byte("gitdir: "+other+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if reason := requireRunSlotUnavailable(t, ws); !strings.Contains(reason, "pointer") {
			t.Errorf("reason = %q", reason)
		}
	})
}

var envLineRe = regexp.MustCompile(`^GIT_DIR=\S+ GIT_WORK_TREE=\S+ ARGS=`)

// AC-294〜296: 割り当てまでの流れで flywheel が起動する git は、GIT_DIR・GIT_WORK_TREE を持ち、
// fetch・clone を実行しない（git の包みで環境変数とサブコマンドを記録し、委譲の子が起動した時点の
// 記録を検証する）。
func TestSlotAssignment_GitCallsCarryEnvAndNeverFetchOrClone_RealGit(t *testing.T) {
	ws := setupRunWorkspace(t)
	useWorktreeSlots(t, ws, "main", 1)
	id := newInProgressForRun(t, ws, nil)
	realGit, _ := exec.LookPath("git")
	logPath := filepath.Join(t.TempDir(), "git.log")
	atLaunch := filepath.Join(t.TempDir(), "git-at-launch.log")
	wrapDir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\necho \"GIT_DIR=$GIT_DIR GIT_WORK_TREE=$GIT_WORK_TREE ARGS=$*\" >> %q\nexec %q \"$@\"\n", logPath, realGit)
	if err := os.WriteFile(filepath.Join(wrapDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	child := delegateRoute("completed")
	child.ShellBefore = "cp " + shellSingleQuote(logPath) + " " + shellSingleQuote(atLaunch)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{child, j3Route("b")}, "")
	// internal/adapters/git の New() は git を PATH から探す（差し込み口が無い）ので、t ごとの置き場（addToolDir）は使えず、
	// プロセスの PATH を書き換える。そのため t.Parallel にしない。
	t.Setenv("PATH", wrapDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	runJSON(t, ws, "run", id)

	data, err := os.ReadFile(atLaunch)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 3 {
		t.Fatalf("recorded %d git calls: %q", len(lines), lines)
	}
	for _, l := range lines {
		_, args, _ := strings.Cut(l, " ARGS=")
		if !envLineRe.MatchString(l) {
			t.Errorf("git %s ran without GIT_DIR/GIT_WORK_TREE: %s", args, l)
		}
		switch strings.Fields(args)[0] {
		case "fetch", "clone", "pull", "reset", "clean", "checkout":
			t.Errorf("forbidden subcommand: %s", l)
		}
	}
}
