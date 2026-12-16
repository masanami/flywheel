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

// trackSaveRunner は起動ごとに別の印を使う。契約の読み取りや検証で Fatal になっても、
// run ID の取得に頼らず、TempDir の削除より先にこの子の終了を待つ。
func (f *fixture) trackSaveRunner(phase string) func() {
	t := f.t
	marker := filepath.Join(f.root, phase)
	f.setRunnerEnv("FLYWHEEL_TEST_RUNNER_MARKER", marker)
	waited := false
	wait := func() {
		if waited {
			return
		}
		waited = true
		pid, err := strconv.Atoi(read(t, marker+".pid"))
		if err != nil || pid <= 0 || pid == os.Getpid() {
			t.Fatalf("%s: invalid runner pid %d (%v)", phase, pid, err)
		}
		deadline := time.NewTimer(5 * time.Minute)
		defer deadline.Stop()
		poll := time.NewTicker(100 * time.Millisecond)
		defer poll.Stop()
		for runstate.Alive(pid) {
			select {
			case <-poll.C:
			case <-deadline.C:
				t.Fatalf("%s: runner %d did not exit", phase, pid)
			}
		}
		id := read(t, marker+".done")
		if got := f.load(id).PID; got != pid {
			t.Errorf("%s: run %s recorded pid %d, want %d", phase, id, got, pid)
		}
	}
	t.Cleanup(wait)
	return wait
}
