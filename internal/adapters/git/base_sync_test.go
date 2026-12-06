package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// サイクルの始めの手元の取得と早送り: 実ストア（core.Store）と実リポジトリ（origin と手元のクローン）で確かめる。

type baseSyncFixture struct {
	store  *core.Store
	conn   *core.ConnectorsDeclaration
	origin string // origin（作業ツリーのあるリポジトリ。main を進める）
	base   string // 手元（宣言の slots.base）
}

func newBaseSyncFixture(t *testing.T) *baseSyncFixture {
	t.Helper()
	ws := t.TempDir()
	origin := newClone(t, "")
	base := filepath.Join(ws, "repos", "r")
	gitIn(t, ws, "clone", "-q", origin, base)
	// 宣言のリモート（o/r）と照らせる URL にしつつ、実際の取得先は insteadOf でローカルの origin へ向ける。
	gitIn(t, base, "remote", "set-url", "origin", "https://github.com/o/r.git")
	gitIn(t, base, "config", "url."+origin+".insteadOf", "https://github.com/o/r.git")
	if err := os.MkdirAll(filepath.Join(ws, ".flywheel"), 0o755); err != nil {
		t.Fatal(err)
	}
	decl := `{"version":1,"connectors":[{"id":"direct","form":"brief","permission_mode":"auto","operations":[{"id":"brief","interactive":false,"child_may_decide":true,"artifacts":"pr"}]}],
	"repos":[{"name":"r","remote":"o/r","default_branch":"main","connector":"direct","slots":{"provider":"worktree","base":"repos/r","count":1}}]}`
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte(decl), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := core.Init(ws); err != nil {
		t.Fatal(err)
	}
	s, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	conn, err := core.LoadConnectorsDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	return &baseSyncFixture{store: s, conn: conn, origin: origin, base: base}
}

func (f *baseSyncFixture) advanceOrigin(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.origin, name), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.origin, "add", name)
	gitIn(t, f.origin, "commit", "-q", "-m", name)
}

func (f *baseSyncFixture) sync(t *testing.T) core.BaseSyncItem {
	t.Helper()
	g := New()
	items := f.store.SyncBaseClones(context.Background(), f.conn, g, g)
	if len(items) != 1 {
		t.Fatalf("items = %+v, want 1", items)
	}
	return items[0]
}

func TestSyncBaseClones_FastForwardsAStaleBaseToOrigin(t *testing.T) {
	f := newBaseSyncFixture(t)
	f.advanceOrigin(t, "new1")
	f.advanceOrigin(t, "new2")
	it := f.sync(t)
	if it.Outcome != core.BaseSyncFastForwarded || it.Behind != 2 {
		t.Fatalf("item = %+v, want fast_forwarded behind 2", it)
	}
	if got, want := gitIn(t, f.base, "rev-parse", "HEAD"), gitIn(t, f.origin, "rev-parse", "HEAD"); got != want {
		t.Errorf("base HEAD = %s, want origin's %s", got, want)
	}
	if _, err := os.Stat(filepath.Join(f.base, "new2")); err != nil {
		t.Errorf("working tree was not updated: %v", err)
	}
	if again := f.sync(t); again.Outcome != core.BaseSyncUpToDate {
		t.Errorf("second sync = %+v, want up_to_date", again)
	}
}

func TestSyncBaseClones_DirtyBaseIsNotAdvancedAndTheStalenessIsReported(t *testing.T) {
	f := newBaseSyncFixture(t)
	f.advanceOrigin(t, "new1")
	before := gitIn(t, f.base, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(f.base, "f.txt"), []byte("local edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	it := f.sync(t)
	if it.Outcome != core.BaseSyncSkipped || it.Behind != 1 || !strings.Contains(it.Detail, "uncommitted changes") || !strings.Contains(it.Detail, "1 commits behind") {
		t.Fatalf("item = %+v, want skipped (uncommitted changes, 1 behind)", it)
	}
	if got := gitIn(t, f.base, "rev-parse", "HEAD"); got != before {
		t.Errorf("HEAD moved to %s despite uncommitted changes", got)
	}
	if b, _ := os.ReadFile(filepath.Join(f.base, "f.txt")); string(b) != "local edit\n" {
		t.Errorf("the local edit was lost: %q", b)
	}
}

func TestSyncBaseClones_NotOnDefaultBranchOrDivergedIsNotForced(t *testing.T) {
	f := newBaseSyncFixture(t)
	f.advanceOrigin(t, "new1")
	gitIn(t, f.base, "checkout", "-q", "-b", "topic")
	if it := f.sync(t); it.Outcome != core.BaseSyncSkipped || !strings.Contains(it.Detail, "topic") {
		t.Fatalf("on another branch: item = %+v, want skipped", it)
	}
	gitIn(t, f.base, "checkout", "-q", "--detach")
	if it := f.sync(t); it.Outcome != core.BaseSyncSkipped || !strings.Contains(it.Detail, "detached") {
		t.Fatalf("detached: item = %+v, want skipped", it)
	}
	gitIn(t, f.base, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(f.base, "local"), []byte("l\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.base, "add", "local")
	gitIn(t, f.base, "commit", "-q", "-m", "local")
	local := gitIn(t, f.base, "rev-parse", "HEAD")
	it := f.sync(t)
	if it.Outcome != core.BaseSyncFailed {
		t.Fatalf("diverged: item = %+v, want failed", it)
	}
	if got := gitIn(t, f.base, "rev-parse", "HEAD"); got != local {
		t.Errorf("a diverged base was moved (force): HEAD = %s", got)
	}
}

func TestSyncBaseClones_MergeInProgressOnACleanTreeIsNotAdvanced(t *testing.T) {
	f := newBaseSyncFixture(t)
	f.advanceOrigin(t, "new1")
	before := gitIn(t, f.base, "rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(f.base, ".git", "rebase-apply"), 0o755); err != nil {
		t.Fatal(err)
	}
	if it := f.sync(t); it.Outcome != core.BaseSyncFailed || !strings.Contains(it.Detail, "in progress") {
		t.Fatalf("item = %+v, want failed (operation in progress)", it)
	}
	if got := gitIn(t, f.base, "rev-parse", "HEAD"); got != before {
		t.Errorf("HEAD moved during an operation in progress")
	}
}

func TestSyncBaseClones_OriginNotTheDeclaredRemoteIsSkippedWithoutFetching(t *testing.T) {
	f := newBaseSyncFixture(t)
	gitIn(t, f.base, "remote", "set-url", "origin", "https://github.com/other/elsewhere.git")
	it := f.sync(t)
	if it.Outcome != core.BaseSyncSkipped || !strings.Contains(it.Detail, "declared remote") {
		t.Fatalf("item = %+v, want skipped (remote mismatch)", it)
	}
}
