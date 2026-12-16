package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 保存の前に始めた実行は、保存の後も、始めたときの定義のハッシュのままで、定義の写しの照合（verifyDefinitionCopy）で止まらない。
// 保存の後に始めた実行（委譲）の記録には、保存した後の定義のハッシュが残る（flow check の sha256 と同じ）。
// AC-80778090・AC-29c6e0b5・AC-b040aa7c
func TestSaveDoesNotTouchARunningRunAndLaterRunsGetTheNewHash(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("hello")
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.2))
	f.respond(3, syncResolved(0.2))

	waitA := f.trackSaveRunner("before")
	a, errOut, code := f.startFlow("hello")
	if code != ExitOK || a.RunID == nil || a.Definition == nil {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	idA := *a.RunID
	f.waitState(idA, "waiting")
	waitA()
	hashA := a.Definition.SHA256
	if got := f.checkName("hello").SHA256; got != hashA {
		t.Fatalf("flow check sha256 %s != the run's %s before the save", got, hashA)
	}

	f.mustSave("hello", map[string]any{
		"version": f.version("hello"),
		"steps":   map[string]any{"again": map[string]any{"prompt": "SAVED-PROMPT\n", "budget_usd": 2}},
	})

	if err := verifyDefinitionCopy(f.load(idA)); err != nil {
		t.Errorf("verifyDefinitionCopy after the save = %v", err)
	}
	if got := f.status(idA).Definition; got == nil || got.SHA256 != hashA {
		t.Errorf("the running run's definition = %+v, want sha256 %s", got, hashA)
	}
	newHash := f.checkName("hello").SHA256
	if newHash == "" || newHash == hashA {
		t.Fatalf("the saved definition's sha256 = %q (before %s)", newHash, hashA)
	}
	waitB := f.trackSaveRunner("after")
	b, errOut, code := f.startFlow("hello")
	if code != ExitOK || b.RunID == nil || b.Definition == nil {
		t.Fatalf("start after the save: exit %d\n%s", code, errOut)
	}
	if b.Definition.SHA256 != newHash {
		t.Errorf("the run started after the save has sha256 %s, want %s", b.Definition.SHA256, newHash)
	}
	f.waitState(*b.RunID, "waiting")
	waitB()
	if p := filepath.Join(runsDir(f.ws), *b.RunID); !strings.Contains(read(t, filepath.Join(p, "definition", "prompts", "hello.md")), "SAVED-PROMPT") {
		t.Errorf("the run started after the save did not copy the saved prompt")
	}
	// 再開した runner が書き終えてから、TempDir が消える前に結果を確かめる。
	t.Cleanup(func() {
		if got := read(t, filepath.Join(f.root, "resume.done")); got != idA {
			t.Errorf("finished run = %q, want %s", got, idA)
		}
		if st := f.load(idA); st.Status != "succeeded" {
			t.Errorf("resumed run %s ended as %s, want succeeded", idA, st.Status)
		}
		if got := f.callStdin(3); !strings.Contains(got, "FOLDER-HELLO-PROMPT") || strings.Contains(got, "SAVED-PROMPT") {
			t.Errorf("resumed run did not use the original prompt:\n%s", got)
		}
	})
	f.trackSaveRunner("resume") // Cleanup は逆順なので、上の検証より先に待つ。
	if got := f.resumeGo(idA); got.Definition == nil || got.Definition.SHA256 != hashA {
		t.Errorf("resume: definition = %+v, want sha256 %s", got.Definition, hashA)
	}
}

// writeRunnerMarker は試験の子で、引き継ぎ前と RunDetached の最終出力・ロック解放後に呼ぶ。
func writeRunnerMarker(path, value string) {
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// PID が再利用されても別のプロセスを止めないよう、起動ごとの印で子自身に停止を頼む。
func watchSaveRunnerStop(marker string) {
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for range poll.C {
		if _, err := os.Stat(marker + ".stop"); err == nil {
			os.Exit(1)
		}
	}
}

// trackSaveRunner は起動ごとに別の印を使う。契約の読み取りや検証で Fatal になっても、
// run ID の取得に頼らず、TempDir の削除より先にこの子の終了を待つ。
func (f *fixture) trackSaveRunner(phase string) func() {
	wait := f.saveRunnerWait(phase, 5*time.Minute)
	return func() {
		if err := wait(); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) saveRunnerWait(phase string, timeout time.Duration) func() error {
	t := f.t
	marker := filepath.Join(f.root, phase)
	f.setRunnerEnv("FLYWHEEL_TEST_RUNNER_MARKER", marker)
	exited := false
	wait := func() error {
		if exited {
			return nil
		}
		raw, err := os.ReadFile(marker + ".pid")
		if err != nil {
			if os.IsNotExist(err) && t.Failed() {
				return nil // 起動前の失敗では子がいない。
			}
			return err
		}
		pid, err := strconv.Atoi(string(raw))
		if err != nil {
			return fmt.Errorf("%s: invalid runner pid: %w", phase, err)
		}
		if pid <= 0 || pid == os.Getpid() {
			return fmt.Errorf("%s: invalid runner pid %d", phase, pid)
		}
		deadline := time.NewTimer(timeout)
		defer deadline.Stop()
		poll := time.NewTicker(100 * time.Millisecond)
		defer poll.Stop()
		// 期限切れでも detach の cmd.Wait が子を回収するまで待ち続ける。
		var timeoutErr error
		for runstate.Alive(pid) {
			select {
			case <-poll.C:
			case <-deadline.C:
				if err := os.WriteFile(marker+".stop", nil, 0o600); err != nil {
					t.Errorf("%s: stopping runner %d: %v", phase, pid, err)
				}
				timeoutErr = fmt.Errorf("%s: runner %d did not exit before deadline", phase, pid)
			}
		}
		exited = true
		if timeoutErr != nil {
			return timeoutErr
		}
		id := read(t, marker+".done")
		if got := f.load(id).PID; got != pid {
			t.Errorf("%s: run %s recorded pid %d, want %d", phase, id, got, pid)
		}
		return nil
	}
	t.Cleanup(func() {
		if err := wait(); err != nil {
			t.Fatal(err)
		}
	})
	return wait
}

func TestSaveRunnerTimeoutReapsBeforeTempDirCleanup(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("hello")
	f.respond(1, syncResolved(0.2))
	f.setRunnerEnv("FLYWHEEL_TEST_HOLD_RUNNER", "1")
	var pid int
	// 逆順で待機の Cleanup の後、TempDir の削除の前に確認する。
	t.Cleanup(func() {
		if runstate.Alive(pid) {
			t.Errorf("runner %d still alive before TempDir cleanup", pid)
		}
	})
	wait := f.saveRunnerWait("held", 0)
	a, errOut, code := f.startFlow("hello")
	if code != ExitOK || a.RunID == nil {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	waitFile(t, f, *a.RunID, filepath.Join(f.root, "held.done"))
	pid = f.load(*a.RunID).PID
	if !runstate.Alive(pid) {
		t.Fatalf("runner %d exited before the forced timeout", pid)
	}
	if err := wait(); err == nil || !strings.Contains(err.Error(), "did not exit before deadline") {
		t.Fatalf("wait = %v, want timeout", err)
	}
	if runstate.Alive(pid) {
		t.Errorf("wait returned before runner %d was reaped", pid)
	}
}
